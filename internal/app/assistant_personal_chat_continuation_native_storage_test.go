package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type nativeContinuationStorageFixture struct {
	State, Mode string
	First       nativePersonalChatClaim
	Next        nativePersonalChatContinuationClaim
}

func nativeContinuationStorageSetup(t *testing.T) (nativeContinuationStorageFixture, config.Config) {
	t.Helper()
	state, c, cfg := nativeChatStorageFixture(t)
	h, e := claimNativePersonalChat(t.Context(), state, c)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	path, _ := assistantRoot(state)
	dir, _, e := assistantStorage(path, c.ChatID)
	if e != nil {
		t.Fatal(e)
	}
	recorder := new(assistantRecorder)
	s := Service{NewProvider: func(config.Config) (ports.Provider, error) { return recorder, nil }}
	res, e := s.run(t.Context(), RunOptions{Task: nativeChatFixtureQuestion, Config: cfg, Workspace: path, StateDir: dir, SessionID: c.ChatID, PreassignedRunID: c.RunID, DisableUserInstructions: true, sideAdmissionStateDir: &path}, func(*Boot, *domain.EventDraft) error { return h.Verify() })
	if e != nil || res.ID != c.RunID || len(recorder.requests) != 1 {
		t.Fatal(res, e)
	}
	c = h.claim
	next := c
	now := time.Now().UTC()
	next.CreatedAt = now
	next.ValidUntil = now.Add(5 * time.Minute)
	next.RunID = domain.NewRunID()
	digest := func(s string) string {
		d, e := canonicaljson.Fingerprint("continuation-fixture-v1", s)
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	next.QuestionDigest = digest("new question")
	next.ReviewDigest = digest("continuation review")
	claim := nativePersonalChatContinuationClaim{nativePersonalChatClaim: next, PreviousRunID: c.RunID, HistoryDigest: digest("qr"), PriorContextDigest: digest("exact prior"), FirstReviewDigest: c.ReviewDigest}
	return nativeContinuationStorageFixture{State: state, First: c, Next: claim}, cfg
}
func nativeContinuationStorageVerify(ctx context.Context, fx nativeContinuationStorageFixture) error {
	turns, e := (Service{}).AssistantHistory(ctx, fx.State, fx.Next.ChatID)
	if e != nil || len(turns) != 1 || turns[0].RunID != fx.Next.PreviousRunID || turns[0].State != domain.RunCompleted {
		return ErrStateCorrupt
	}
	return nil
}
func TestNativeContinuationStorageProcessExit(t *testing.T) {
	const key = "YIFOLD_NATIVE_CHAT_CONTINUATION_STORAGE_CHILD"
	if raw := os.Getenv(key); raw != "" {
		var fx nativeContinuationStorageFixture
		if json.Unmarshal([]byte(raw), &fx) != nil {
			os.Exit(85)
		}
		ctx := context.Background()
		if fx.Mode == "partial" {
			path, _ := assistantRoot(fx.State)
			root, e := os.OpenRoot(filepath.Join(path, fx.Next.ChatID))
			if e != nil {
				os.Exit(86)
			}
			if e = writeResidentReceipt(root, nativeContinuationName(fx.Next.PreviousRunID), []byte("{")); e != nil {
				os.Exit(87)
			}
			os.Exit(79)
		}
		h, e := claimNativePersonalChatContinuation(ctx, fx.State, fx.Next, func() error { return nativeContinuationStorageVerify(ctx, fx) })
		if e != nil || h.Verify() != nil {
			os.Exit(88)
		}
		if fx.Mode == "claim" {
			os.Exit(79)
		}
		d, e := nativePersonalChatRole(fx.Next.Role)
		if e != nil {
			os.Exit(90)
		}
		cfg, e := AssistantConfig(withTestProvider(config.Defaults()), d)
		if e != nil || cfg.Fingerprint() != fx.Next.ConfigFingerprint {
			os.Exit(91)
		}
		path, _ := assistantRoot(fx.State)
		dir, _, e := assistantStorage(path, fx.Next.ChatID)
		if e != nil {
			os.Exit(92)
		}
		svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
			if fx.Mode == "pending" {
				return nativeChatCrashProvider{}, nil
			}
			return new(assistantRecorder), nil
		}}
		result, e := svc.run(ctx, RunOptions{Task: "synthetic followup question", Config: cfg, Workspace: path, StateDir: dir, SessionID: fx.Next.ChatID, PrevRunID: fx.Next.PreviousRunID, RequireSessionTail: true, PreassignedRunID: fx.Next.RunID, PriorContext: "fixture reviewed prior", sideAdmissionStateDir: &path, DisableUserInstructions: true}, func(*Boot, *domain.EventDraft) error { return h.Verify() })
		if e != nil || result.ID != fx.Next.RunID || fx.Mode == "pending" {
			os.Exit(93)
		}
		os.Exit(79)
	}
	for _, mode := range []string{"partial", "claim", "pending", "terminal"} {
		t.Run(mode, func(t *testing.T) {
			fx, _ := nativeContinuationStorageSetup(t)
			fx.Mode = mode
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			raw, e := json.Marshal(fx)
			if e != nil {
				t.Fatal(e)
			}
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeContinuationStorageProcessExit$")
			cmd.Env = append(os.Environ(), key+"="+string(raw))
			output, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 79 {
				t.Fatalf("%v %s", e, output)
			}
			available, e := nativePersonalChatContinuationAvailable(ctx, fx.State, fx.Next.ChatID, fx.Next.PreviousRunID)
			if e != nil || available {
				t.Fatal("consumed slot reported available", available, e)
			}
			got, found, e := readNativePersonalChatContinuationForPrevious(ctx, fx.State, fx.Next.ChatID, fx.Next.PreviousRunID)
			if !found || (e == nil) != (mode != "partial") {
				t.Fatal(found, e)
			}
			if mode != "partial" && !reflect.DeepEqual(got, fx.Next) {
				t.Fatal("claim differs")
			}
			calls := 0
			found, e = withNativePersonalChatContinuationRead(ctx, fx.State, fx.Next.ChatID, fx.Next.RunID, func(c nativePersonalChatContinuationClaim, verify func() error) error {
				calls++
				if !reflect.DeepEqual(c, fx.Next) {
					t.Fatal("wrong target")
				}
				return verify()
			})
			if !found || (e == nil) != (mode != "partial") || calls != map[bool]int{true: 1, false: 0}[mode != "partial"] {
				t.Fatal(found, e, calls)
			}
			if _, e = claimNativePersonalChatContinuation(ctx, fx.State, fx.Next, func() error { return nil }); e == nil {
				t.Fatal("claim replay")
			}
			turns, e := (Service{}).AssistantHistory(ctx, fx.State, fx.Next.ChatID)
			want := 1
			if mode == "pending" || mode == "terminal" {
				want = 2
			}
			if e != nil || len(turns) != want || turns[0].RunID != fx.First.RunID {
				t.Fatal(turns, e)
			}
			if want == 2 {
				status := domain.RunRunning
				if mode == "terminal" {
					status = domain.RunCompleted
				}
				if turns[1].RunID != fx.Next.RunID || turns[1].State != status {
					t.Fatal(turns)
				}
			}
		})
	}
}
func TestNativeContinuationStorageContention(t *testing.T) {
	fx, _ := nativeContinuationStorageSetup(t)
	start := make(chan struct{})
	results := make(chan bool, 12)
	for range 12 {
		c := fx.Next
		c.RunID = domain.NewRunID()
		go func() {
			<-start
			h, e := claimNativePersonalChatContinuation(t.Context(), fx.State, c, func() error { return nativeContinuationStorageVerify(t.Context(), fx) })
			if e == nil {
				_ = h.Close()
			}
			results <- e == nil
		}()
	}
	close(start)
	wins := 0
	for range 12 {
		if <-results {
			wins++
		}
	}
	if wins != 1 {
		t.Fatal("same tail contenders", wins)
	}
}
func TestNativeContinuationStorageRejectsAndCLI(t *testing.T) {
	for _, mode := range []string{"wrong-tail", "wrong-role", "wrong-config", "wrong-first", "wrong-context-proof", "expired", "old-lock", "old-cli-before", "old-cli-after", "slot-swap", "first-swap", "lookup-absent", "untrusted-callback"} {
		t.Run(mode, func(t *testing.T) {
			fx, cfg := nativeContinuationStorageSetup(t)
			ctx := t.Context()
			path, _ := assistantRoot(fx.State)
			dir, hash, e := assistantStorage(path, fx.Next.ChatID)
			if e != nil {
				t.Fatal(e)
			}
			scope := AssistantScope{StateDir: fx.State, Config: cfg}
			rec := new(assistantRecorder)
			service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return rec, nil }}
			legacy := func() {
				if _, e := service.AskAssistant(ctx, scope, AssistantMessage{SessionID: fx.Next.ChatID, Previous: fx.First.RunID, Text: "legacy synthetic continuation"}); e != nil {
					t.Fatal(e)
				}
			}
			verify := func() error { return nativeContinuationStorageVerify(ctx, fx) }
			switch mode {
			case "wrong-tail":
				fx.Next.PreviousRunID = domain.NewRunID()
			case "wrong-role":
				fx.Next.Role = "explorer"
			case "wrong-config":
				fx.Next.ConfigFingerprint = fx.Next.QuestionDigest
			case "wrong-first":
				fx.Next.FirstReviewDigest = fx.Next.QuestionDigest
			case "wrong-context-proof":
				fx.Next.PriorContextDigest = "bad"
			case "expired":
				fx.Next.CreatedAt = fx.Next.CreatedAt.Add(-10 * time.Minute)
				fx.Next.ValidUntil = fx.Next.CreatedAt.Add(5 * time.Minute)
			case "old-lock":
				lease, e := lock.Acquire(workspaceLockPath(dir, hash))
				if e != nil {
					t.Fatal(e)
				}
				defer lease.Release()
			case "old-cli-before":
				legacy()
			case "untrusted-callback":
				verify = func() error { return ErrStateCorrupt }
			case "lookup-absent":
				available, e := nativePersonalChatContinuationAvailable(ctx, fx.State, fx.Next.ChatID, fx.Next.PreviousRunID)
				if e != nil || !available {
					t.Fatal(available, e)
				}
				found, e := withNativePersonalChatContinuationRead(ctx, fx.State, fx.Next.ChatID, fx.Next.RunID, func(nativePersonalChatContinuationClaim, func() error) error {
					t.Fatal("missing run visited")
					return nil
				})
				if e != nil || found {
					t.Fatal(found, e)
				}
				return
			case "old-cli-after", "slot-swap", "first-swap":
				h, e := claimNativePersonalChatContinuation(ctx, fx.State, fx.Next, verify)
				if e != nil {
					t.Fatal(e)
				}
				defer h.Close()
				if mode == "old-cli-after" {
					// Ordinary continuation wins after native slot is consumed; Run's exact
					// session-tail contract blocks the stale native preassigned ID.
					legacy()
					_, e = service.run(ctx, RunOptions{Task: "synthetic stale", Config: cfg, Workspace: path, StateDir: dir, SessionID: fx.Next.ChatID, PrevRunID: fx.Next.PreviousRunID, RequireSessionTail: true, PreassignedRunID: fx.Next.RunID, sideAdmissionStateDir: &path, DisableUserInstructions: true}, func(*Boot, *domain.EventDraft) error { return h.Verify() })
					if e == nil || len(rec.requests) != 1 {
						t.Fatal("stale native run dispatched", e)
					}
					return
				}
				name := nativeContinuationName(fx.Next.PreviousRunID)
				if mode == "first-swap" {
					name = nativePersonalChatClaimName
				}
				found, e := withNativePersonalChatContinuationRead(ctx, fx.State, fx.Next.ChatID, fx.Next.RunID, func(c nativePersonalChatContinuationClaim, verify func() error) error {
					p := filepath.Join(dir, name)
					raw, e := os.ReadFile(p)
					if e != nil {
						return e
					}
					if e = os.WriteFile(p+".fixture", raw, 0600); e != nil {
						return e
					}
					if e = os.Rename(p+".fixture", p); e != nil {
						return e
					}
					return verify()
				})
				if e == nil || !found || h.Verify() == nil {
					t.Fatal("same bytes different inode accepted", e)
				}
				return
			}
			if _, e = claimNativePersonalChatContinuation(ctx, fx.State, fx.Next, verify); e == nil {
				t.Fatal("invalid continuation accepted")
			}
			if _, e = os.Lstat(filepath.Join(dir, nativeContinuationName(fx.Next.PreviousRunID))); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("rejected preflight consumed slot", e)
			}
		})
	}
}
