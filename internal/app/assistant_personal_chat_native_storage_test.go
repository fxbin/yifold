package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const nativeChatFixtureQuestion = "synthetic question only"

type nativeChatCrashProvider struct{}

func (nativeChatCrashProvider) Stream(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error {
	os.Exit(79)
	return nil
}

func nativeChatStorageFixture(t *testing.T) (string, nativePersonalChatClaim, config.Config) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	state := filepath.Join(t.TempDir(), "initially-absent")
	d, e := nativePersonalChatRole("organizer")
	if e != nil {
		t.Fatal(e)
	}
	cfg, e := AssistantConfig(withTestProvider(config.Defaults()), d)
	if e != nil {
		t.Fatal(e)
	}
	digest := func(s string) string {
		v, e := canonicaljson.Fingerprint("native-chat-fixture", s)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	now := time.Now().UTC()
	c := nativePersonalChatClaim{ChatID: domain.NewID("chat"), RunID: domain.NewRunID(), Role: "organizer", QuestionDigest: digest(nativeChatFixtureQuestion), ReviewDigest: digest("review"),
		ConfigFingerprint: cfg.Fingerprint(), AgentDigest: cfg.Agent.Fingerprint(), ProfileFingerprint: digest("profile"), EndpointDigest: digest("endpoint"), AdmissionMode: config.ProviderAdmissionOptional, AdmissionState: "admitted", AdmissionDecisionDigest: digest("admission"),
		ProviderID: "fixture", Model: "fixture-model", Protocol: config.ProtocolOpenAIChatCompletions, CreatedAt: now, ValidUntil: now.Add(5 * time.Minute), MaxRequests: 1, MaxInputTokens: 4096, MaxPromptTokens: 2048, MaxOutputTokens: 1024, MaxWallSeconds: 60, MaxCostUSD: 0, Synthetic: true}
	return state, c, cfg
}

func TestNativePersonalChatStorageProcessExit(t *testing.T) {
	const key = "YIFOLD_NATIVE_CHAT_STORAGE_CHILD"
	type fixture struct {
		State, Mode string
		Claim       nativePersonalChatClaim
	}
	if raw := os.Getenv(key); raw != "" {
		var f fixture
		if json.Unmarshal([]byte(raw), &f) != nil {
			os.Exit(85)
		}
		if f.Mode == "directory-only" {
			rootPath, e := assistantRoot(f.State)
			if e != nil || ensureAssistantProbeDirectory(rootPath) != nil {
				os.Exit(86)
			}
			root, _, e := openAssistantProbeRoot(rootPath)
			if e != nil || root.Mkdir(f.Claim.ChatID, 0700) != nil || syncAssistantProbeDir(root) != nil {
				os.Exit(87)
			}
		} else {
			h, e := claimNativePersonalChat(context.Background(), f.State, f.Claim)
			if e != nil || h.Verify() != nil {
				os.Exit(88)
			}
			if f.Mode == "pending-run" || f.Mode == "terminal-run" {
				d, e := nativePersonalChatRole("organizer")
				if e != nil {
					os.Exit(90)
				}
				cfg, e := AssistantConfig(withTestProvider(config.Defaults()), d)
				if e != nil || cfg.Fingerprint() != f.Claim.ConfigFingerprint {
					os.Exit(91)
				}
				path, e := assistantRoot(f.State)
				if e != nil {
					os.Exit(92)
				}
				dir, _, e := assistantStorage(path, f.Claim.ChatID)
				if e != nil {
					os.Exit(93)
				}
				svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
					if f.Mode == "pending-run" {
						return nativeChatCrashProvider{}, nil
					}
					return new(assistantRecorder), nil
				}}
				prior, e := (AssistantScope{StateDir: f.State, Config: cfg}).assistantContext(nil, time.Now())
				if e != nil {
					os.Exit(94)
				}
				result, e := svc.run(context.Background(), RunOptions{Task: nativeChatFixtureQuestion, Config: cfg, Workspace: path, StateDir: dir, SessionID: f.Claim.ChatID, PreassignedRunID: f.Claim.RunID, PriorContext: prior, sideAdmissionStateDir: &path, DisableUserInstructions: true}, func(*Boot, *domain.EventDraft) error { return h.Verify() })
				if e != nil || result.ID != f.Claim.RunID || result.SessionID != f.Claim.ChatID || f.Mode == "pending-run" {
					os.Exit(95)
				}
			}
		}
		os.Exit(79)
	}
	for _, mode := range []string{"directory-only", "durable-claim", "pending-run", "terminal-run"} {
		t.Run(mode, func(t *testing.T) {
			state, c, cfg := nativeChatStorageFixture(t)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			raw, e := json.Marshal(fixture{state, mode, c})
			if e != nil {
				t.Fatal(e)
			}
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativePersonalChatStorageProcessExit$")
			cmd.Env = append(os.Environ(), key+"="+string(raw))
			output, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 79 {
				t.Fatalf("%v %s", e, output)
			}
			got, found, e := readNativePersonalChatClaim(ctx, state, c.ChatID)
			if !found || (e == nil) != (mode != "directory-only") {
				t.Fatal(found, e)
			}
			if mode != "directory-only" {
				got.RootDigest = ""
				if !reflect.DeepEqual(got, c) {
					t.Fatal("cold claim changed")
				}
				path, _ := assistantRoot(state)
				raw, e = os.ReadFile(filepath.Join(path, c.ChatID, nativePersonalChatClaimName))
				if e != nil || bytes.Contains(raw, []byte(nativeChatFixtureQuestion)) {
					t.Fatal("question leaked", e)
				}
			}
			if _, e = claimNativePersonalChat(ctx, state, c); e == nil {
				t.Fatal("consumed ID reused")
			}
			recorder := new(assistantRecorder)
			service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return recorder, nil }}
			if mode == "pending-run" || mode == "terminal-run" {
				turns, e := service.AssistantHistory(ctx, state, c.ChatID)
				if e != nil || len(turns) != 1 || turns[0].RunID != c.RunID || turns[0].SessionID != c.ChatID {
					t.Fatal(turns, e)
				}
				want := domain.RunRunning
				if mode == "terminal-run" {
					want = domain.RunCompleted
				}
				if turns[0].State != want {
					t.Fatal("unexpected cold lifecycle", turns[0].State)
				}
				if mode == "terminal-run" {
					return
				}
			}
			if _, e = service.AskAssistant(ctx, AssistantScope{StateDir: state, Config: cfg}, AssistantMessage{SessionID: c.ChatID, Text: "must not continue empty native slot"}); e == nil || len(recorder.requests) != 0 {
				t.Fatal("legacy empty-session continuation dispatched", e)
			}
		})
	}
}

func TestNativePersonalChatStorageActualJournal(t *testing.T) {
	state, c, cfg := nativeChatStorageFixture(t)
	ctx := t.Context()
	h, e := claimNativePersonalChat(ctx, state, c)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	path, _ := assistantRoot(state)
	dir, _, e := assistantStorage(path, c.ChatID)
	if e != nil {
		t.Fatal(e)
	}
	rec := new(assistantRecorder)
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return rec, nil }}
	scope := AssistantScope{StateDir: state, Config: cfg}
	prior, e := scope.assistantContext(nil, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	options := RunOptions{Task: nativeChatFixtureQuestion, Config: cfg, Workspace: path, StateDir: dir, SessionID: c.ChatID, PreassignedRunID: c.RunID,
		PriorContext: prior, sideAdmissionStateDir: &path, DisableUserInstructions: true}
	result, e := service.run(ctx, options, func(_ *Boot, _ *domain.EventDraft) error { return h.Verify() })
	if e != nil || result.ID != c.RunID || result.SessionID != c.ChatID || len(rec.requests) != 1 {
		t.Fatal(result, e)
	}
	found, e := withNativePersonalChatClaimRead(ctx, state, c.ChatID, func(claim nativePersonalChatClaim, verify func() error) error {
		turns, e := service.AssistantHistory(ctx, state, c.ChatID)
		if e != nil || len(turns) != 1 || turns[0].RunID != claim.RunID || turns[0].SessionID != claim.ChatID || turns[0].Question != nativeChatFixtureQuestion || turns[0].State != domain.RunCompleted {
			t.Fatal(turns, e)
		}
		return verify()
	})
	if e != nil || !found {
		t.Fatal(found, e)
	}
	// Caller cannot start a second root on the same old CLI session.
	if _, e = service.run(ctx, options, func(_ *Boot, _ *domain.EventDraft) error { return h.Verify() }); e == nil || len(rec.requests) != 1 {
		t.Fatal("second root dispatched", e)
	}
	// The ordinary CLI still sees the terminal session and can continue it.
	if _, e = service.AskAssistant(ctx, scope, AssistantMessage{SessionID: c.ChatID, Previous: c.RunID, Text: "synthetic continuation"}); e != nil || len(rec.requests) != 2 {
		t.Fatal("legacy continuation broken", e)
	}
	turns, e := service.AssistantHistory(ctx, state, c.ChatID)
	if e != nil || len(turns) != 2 || turns[0].RunID != c.RunID {
		t.Fatal(turns, e)
	}
}

func TestNativePersonalChatStorageContention(t *testing.T) {
	state, c, _ := nativeChatStorageFixture(t)
	start := make(chan struct{})
	results := make(chan bool, 12)
	for range 12 {
		go func() {
			<-start
			h, e := claimNativePersonalChat(t.Context(), state, c)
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
		t.Fatal("claim winners", wins)
	}
	if _, found, e := readNativePersonalChatClaim(t.Context(), state, c.ChatID); e != nil || !found {
		t.Fatal(found, e)
	}
}

func TestNativePersonalChatStorageInvalidAndPinning(t *testing.T) {
	for _, mode := range []string{"bad-chat", "bad-run", "bad-role", "bad-role-digest", "bad-admission", "bad-budget", "expired", "bad-digest", "root-missing", "existing-legacy", "partial", "claim-swap", "session-swap", "cross-root"} {
		t.Run(mode, func(t *testing.T) {
			state, c, _ := nativeChatStorageFixture(t)
			ctx := t.Context()
			switch mode {
			case "bad-chat":
				c.ChatID = "../private"
			case "bad-run":
				c.RunID = "run_not_preallocated"
			case "bad-role":
				c.Role = "personal-assistant"
			case "bad-role-digest":
				c.AgentDigest = c.QuestionDigest
			case "bad-admission":
				c.AdmissionState = "unknown"
			case "bad-budget":
				c.MaxRequests = 2
			case "expired":
				c.CreatedAt = c.CreatedAt.Add(-10 * time.Minute)
				c.ValidUntil = c.CreatedAt.Add(5 * time.Minute)
			case "bad-digest":
				c.QuestionDigest = strings.Repeat("a", 64)
			case "root-missing":
				if _, found, e := readNativePersonalChatClaim(ctx, state, c.ChatID); e != nil || found {
					t.Fatal(found, e)
				}
			case "existing-legacy", "partial":
				path, _ := assistantRoot(state)
				if e := ensureAssistantProbeDirectory(path); e != nil {
					t.Fatal(e)
				}
				dir := filepath.Join(path, c.ChatID)
				if e := os.Mkdir(dir, 0700); e != nil {
					t.Fatal(e)
				}
				if mode == "partial" {
					if e := os.WriteFile(filepath.Join(dir, nativePersonalChatClaimName), []byte("{"), 0600); e != nil {
						t.Fatal(e)
					}
				}
				if _, found, e := readNativePersonalChatClaim(ctx, state, c.ChatID); e == nil || !found {
					t.Fatal("partial reported absent", found, e)
				}
				if _, e := claimNativePersonalChat(ctx, state, c); e == nil {
					t.Fatal("occupied session overwritten")
				}
				return
			case "claim-swap", "session-swap", "cross-root":
				h, e := claimNativePersonalChat(ctx, state, c)
				if e != nil {
					t.Fatal(e)
				}
				defer h.Close()
				path, _ := assistantRoot(state)
				dir := filepath.Join(path, c.ChatID)
				p := filepath.Join(dir, nativePersonalChatClaimName)
				before, e := os.ReadFile(p)
				if e != nil {
					t.Fatal(e)
				}
				if mode == "cross-root" {
					other := t.TempDir()
					otherRoot, _ := assistantRoot(other)
					if e = ensureAssistantProbeDirectory(otherRoot); e != nil {
						t.Fatal(e)
					}
					nd := filepath.Join(otherRoot, c.ChatID)
					if e = os.Mkdir(nd, 0700); e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(filepath.Join(nd, nativePersonalChatClaimName), before, 0600); e != nil {
						t.Fatal(e)
					}
					if _, found, e := readNativePersonalChatClaim(ctx, other, c.ChatID); e == nil || !found {
						t.Fatal("copied claim accepted", e)
					}
					return
				}
				// Same bytes in a different inode are rejected both by the live guard
				// and by an active cold reader holding the old observation.
				found, e := withNativePersonalChatClaimRead(ctx, state, c.ChatID, func(_ nativePersonalChatClaim, verify func() error) error {
					if mode == "claim-swap" {
						if e = os.WriteFile(p+".fixture", before, 0600); e != nil {
							return e
						}
						if e = os.Rename(p+".fixture", p); e != nil {
							return e
						}
					} else {
						if e = os.Rename(dir, dir+"-fixture"); e != nil {
							return e
						}
						if e = os.Mkdir(dir, 0700); e != nil {
							return e
						}
						if e = os.WriteFile(p, before, 0600); e != nil {
							return e
						}
					}
					return verify()
				})
				if e == nil || !found || h.Verify() == nil {
					t.Fatal("replaced inode accepted", e)
				}
				return
			}
			if mode != "root-missing" {
				if _, e := claimNativePersonalChat(ctx, state, c); e == nil {
					t.Fatal("invalid claim accepted")
				}
			}
			if _, e := os.Lstat(state); !os.IsNotExist(e) {
				t.Fatal("invalid/readonly created state", e)
			}
		})
	}
}

func TestNativePersonalChatStorageDecimalRoundtrip(t *testing.T) {
	state, c, _ := nativeChatStorageFixture(t)
	c.MaxCostUSD = 0.0123456789012345
	h, e := claimNativePersonalChat(t.Context(), state, c)
	if e != nil {
		t.Fatal(e)
	}
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	got, found, e := readNativePersonalChatClaim(t.Context(), state, c.ChatID)
	if e != nil || !found || got.MaxCostUSD != c.MaxCostUSD {
		t.Fatal("exact decimal changed", e)
	}
	// Reject noncanonical strings even if the parsed number is unchanged.
	for _, value := range []string{"1.0", "NaN", "Inf", "-1", "01", "1e0"} {
		r := nativePersonalChatRecord(got)
		r.MaxCostUSD = value
		if _, e = r.claim(); e == nil {
			t.Fatal("accepted noncanonical or invalid decimal", value)
		}
	}
}
