package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type nativeStatementAdoptionFixture struct {
	State, Role, Base, ChatID, RunID, RecordID string
	Entry                                      PersonalEntry
	ReviewedAt, ValidUntil                     time.Time
}

func nativeStatementStorageFixture(t *testing.T) nativeStatementAdoptionFixture {
	t.Helper()
	state := filepath.Join(t.TempDir(), "absent")
	_, seed, e := nativePersonalMemoryScope(state, "organizer")
	if e != nil {
		t.Fatal(e)
	}
	_, base, e := readNativePersonalFile(state, seed)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	chatID, runID := domain.NewID("chat"), string(domain.NewRunID())
	return nativeStatementAdoptionFixture{State: state, Role: "organizer", Base: base, ChatID: chatID, RunID: runID, RecordID: domain.NewID("item"),
		Entry: PersonalEntry{Kind: "preference", Text: "我偏好隔离测试", Source: fmt.Sprintf("用户自述 %s / %s", chatID, runID)}, ReviewedAt: now, ValidUntil: now.Add(5 * time.Minute)}
}
func nativeStatementStorageApply(ctx context.Context, fx nativeStatementAdoptionFixture, verify func(time.Time) error) (personalFile, PersonalRecord, string, error) {
	return withNativeStatementAdoption(ctx, fx.State, fx.Role, fx.Base, fx.ChatID, fx.RunID, fx.RecordID, fx.Entry, fx.ReviewedAt, fx.ValidUntil, verify)
}
func nativeStatementStorageProof(time.Time) error { return nil }
func nativeStatementStorageRead(t *testing.T, fx nativeStatementAdoptionFixture) (personalFile, string) {
	t.Helper()
	_, seed, e := nativePersonalMemoryScope(fx.State, fx.Role)
	if e != nil {
		t.Fatal(e)
	}
	f, d, e := readNativePersonalFile(fx.State, seed)
	if e != nil {
		t.Fatal(e)
	}
	return f, d
}
func nativeStatementStorageSeed(t *testing.T, fx *nativeStatementAdoptionFixture, edit func(*personalFile)) {
	t.Helper()
	_, seed, e := nativePersonalMemoryScope(fx.State, fx.Role)
	if e != nil {
		t.Fatal(e)
	}
	e = withAssistantState(fx.State, seed.name(), true, func(root *os.Root) error {
		if e := seed.read(root); e != nil {
			return e
		}
		edit(&seed)
		return seed.write(root)
	})
	if e != nil {
		t.Fatal(e)
	}
	_, fx.Base = nativeStatementStorageRead(t, *fx)
}
func TestNativeStatementAdoptionStorageProcessRecovery(t *testing.T) {
	const key = "YIFOLD_NATIVE_STATEMENT_STORAGE_CHILD"
	if raw := os.Getenv(key); raw != "" {
		var fx nativeStatementAdoptionFixture
		if json.Unmarshal([]byte(raw), &fx) != nil {
			os.Exit(85)
		}
		calls := 0
		f, r, base, e := nativeStatementStorageApply(context.Background(), fx, func(time.Time) error { calls++; return nil })
		if e != nil || calls != 2 || r.ID != fx.RecordID || len(f.Records) != 1 || len(f.Reviewed) != 1 || f.Reviewed[0] != turnKey(fx.Entry.Source) || base == fx.Base {
			os.Exit(86)
		}
		os.Exit(79)
	}
	fx := nativeStatementStorageFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	raw, e := json.Marshal(fx)
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeStatementAdoptionStorageProcessRecovery$")
	cmd.Env = append(os.Environ(), key+"="+string(raw))
	output, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 79 {
		t.Fatalf("child %v %s", e, output)
	}
	f, base := nativeStatementStorageRead(t, fx)
	if base == fx.Base || len(f.Records) != 1 || len(f.Reviewed) != 1 || f.Reviewed[0] != turnKey(fx.Entry.Source) {
		t.Fatal("missing atomic fact", f)
	}
	r := f.Records[0]
	if r.ID != fx.RecordID || r.Entry != fx.Entry || r.Expires == nil || !r.Expires.Equal(r.Created.Add(personal.DefaultTTL)) || r.Created.Before(fx.ReviewedAt) {
		t.Fatal("actual timestamp/ID mismatch", r)
	}
	if _, _, _, e = nativeStatementStorageApply(ctx, fx, nativeStatementStorageProof); e == nil {
		t.Fatal("stale base accepted")
	}
	// Native withdrawal preserves the provenance tombstone, preventing a fresh
	// preview with a new record ID from offering the original statement again.
	req := PersonalMemoryChangeRequest{Role: fx.Role, Action: "withdraw", ID: r.ID, BaseDigest: base}
	p, e := (Service{}).PreviewPersonalMemoryChange(ctx, fx.State, req)
	if e != nil {
		t.Fatal(e)
	}
	deleted, e := (Service{}).ConfirmPersonalMemoryChange(ctx, fx.State, req, p.ReviewDigest)
	if e != nil {
		t.Fatal(e)
	}
	after, newBase := nativeStatementStorageRead(t, fx)
	if newBase != deleted.NewDigest || len(after.Records) != 0 || !reflect.DeepEqual(after.Reviewed, f.Reviewed) {
		t.Fatal("withdraw lost reviewed marker")
	}
	fx.Base = newBase
	fx.RecordID = domain.NewID("item")
	if _, _, _, e = nativeStatementStorageApply(ctx, fx, nativeStatementStorageProof); e == nil {
		t.Fatal("withdrawn candidate revived")
	}
}
func TestNativeStatementAdoptionStorageContention(t *testing.T) {
	for _, mode := range []string{"same-id", "different-id"} {
		t.Run(mode, func(t *testing.T) {
			fx := nativeStatementStorageFixture(t)
			start := make(chan struct{})
			results := make(chan bool, 12)
			for range 12 {
				local := fx
				if mode == "different-id" {
					local.RecordID = domain.NewID("item")
				}
				go func() {
					<-start
					_, _, _, e := nativeStatementStorageApply(t.Context(), local, nativeStatementStorageProof)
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
			f, base := nativeStatementStorageRead(t, fx)
			if wins != 1 || base == fx.Base || len(f.Records) != 1 || len(f.Reviewed) != 1 || f.Reviewed[0] != turnKey(fx.Entry.Source) {
				t.Fatal("winning record/marker count", wins, f)
			}
		})
	}
}

func TestNativeStatementAdoptionStorageCLIAndOtherRecords(t *testing.T) {
	fx := nativeStatementStorageFixture(t)
	// A legacy expired unrelated entry must not be pruned by the new adoption.
	nativeStatementStorageSeed(t, &fx, func(f *personalFile) {
		now := time.Now().UTC().Add(-2 * time.Hour)
		_, old, e := personal.Add(nil, contract.CapabilityMemory, PersonalEntry{Kind: "intent", Text: "unrelated expired fixture"}, time.Hour, now)
		if e != nil {
			t.Fatal(e)
		}
		f.Records = append(f.Records, old)
		f.markReviewed(turnKey("prior source"))
	})
	old, base := nativeStatementStorageRead(t, fx)
	path, _ := assistantRoot(fx.State)
	_, seed, e := nativePersonalMemoryScope(fx.State, fx.Role)
	if e != nil {
		t.Fatal(e)
	}
	lockPath := filepath.Join(path, seed.name()+".lock")
	lease, e := lock.Acquire(lockPath)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = nativeStatementStorageApply(t.Context(), fx, nativeStatementStorageProof); e == nil {
		t.Fatal("legacy CLI lock bypassed")
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	calls := 0
	f, r, newBase, e := nativeStatementStorageApply(t.Context(), fx, func(time.Time) error {
		calls++
		held, e := lock.Acquire(lockPath)
		if e == nil {
			held.Release()
			t.Fatal("proof invoked outside actual memory lock")
		}
		return nil
	})
	if e != nil || calls != 2 || newBase == base || len(f.Records) != 2 || !reflect.DeepEqual(f.Records[0], old.Records[0]) || !reflect.DeepEqual(f.Reviewed, append(slices.Clone(old.Reviewed), turnKey(fx.Entry.Source))) || r.ID != fx.RecordID {
		t.Fatal("locked add/marker", calls, e)
	}
	fake := PersonalMemoryChangeRequest{Role: fx.Role, Action: "add", BaseDigest: newBase, Kind: "preference", Text: fx.Entry.Text, Source: fx.Entry.Source, TTLHours: 720}
	if _, e = (Service{}).PreviewPersonalMemoryChange(t.Context(), fx.State, fake); e == nil {
		t.Fatal("manual source impersonation")
	}
	// Existing ordinary memory helper must still reject direct callback editing of Reviewed.
	if _, _, _, e = withNativePersonalMutation(fx.State, seed, newBase, func(next *personalFile, now time.Time) (PersonalRecord, error) {
		next.markReviewed(turnKey("forged"))
		return nativePersonalStorageAdd("ordinary candidate")(next, now)
	}); e == nil {
		t.Fatal("ordinary callback appended Reviewed")
	}
	after, current := nativeStatementStorageRead(t, fx)
	if current != newBase || !reflect.DeepEqual(after, f) {
		t.Fatal("old memory mutation changed partition despite denial")
	}
}
func TestNativeStatementAdoptionStorageRejects(t *testing.T) {
	for _, mode := range []string{"bad-base", "cross-role", "bad-chat", "bad-run", "bad-id", "bad-source", "bad-kind", "bad-text", "mismatch-kind", "not-statement", "bad-at", "bad-ttl", "expired-review", "future-review", "nil-proof", "reviewed", "active-source", "expired-source", "future-source", "duplicate-record-id", "review-cap", "record-cap", "proof-first", "proof-second"} {
		t.Run(mode, func(t *testing.T) {
			fx := nativeStatementStorageFixture(t)
			verify := nativeStatementStorageProof
			switch mode {
			case "bad-base":
				fx.Base = "bad"
			case "cross-role":
				fx.Role = "explorer"
			case "bad-chat":
				fx.ChatID = "bad"
			case "bad-run":
				fx.RunID = "bad"
			case "bad-id":
				fx.RecordID = "bad"
			case "bad-source":
				fx.Entry.Source += " forged"
			case "bad-kind":
				fx.Entry.Kind = "signal"
			case "bad-text":
				fx.Entry.Text = "我偏好\t控制字"
			case "mismatch-kind":
				fx.Entry.Kind = "intent"
			case "not-statement":
				fx.Entry.Text = "普通话语"
			case "bad-at":
				fx.Entry.At = &fx.ReviewedAt
			case "bad-ttl":
				fx.ValidUntil = fx.ReviewedAt.Add(time.Hour)
			case "expired-review":
				fx.ReviewedAt = fx.ReviewedAt.Add(-10 * time.Minute)
				fx.ValidUntil = fx.ReviewedAt.Add(5 * time.Minute)
			case "future-review":
				fx.ReviewedAt = fx.ReviewedAt.Add(time.Minute)
				fx.ValidUntil = fx.ReviewedAt.Add(5 * time.Minute)
			case "nil-proof":
				verify = nil
			case "proof-first", "proof-second":
				// An existing partition lets the test compare the complete bytes without
				// counting initial lock setup as the candidate write.
				nativeStatementStorageSeed(t, &fx, func(*personalFile) {})
				calls := 0
				verify = func(time.Time) error {
					calls++
					if mode == "proof-first" || calls == 2 {
						return ErrTaskConflict
					}
					return nil
				}
			default:
				nativeStatementStorageSeed(t, &fx, func(f *personalFile) {
					switch mode {
					case "reviewed":
						f.markReviewed(turnKey(fx.Entry.Source))
					case "review-cap":
						for i := 0; i < maxReviewedTurns; i++ {
							f.markReviewed(turnKey(fmt.Sprint("fixture", i)))
						}
					case "active-source", "expired-source", "future-source", "duplicate-record-id":
						now := time.Now().UTC()
						ttl := time.Hour
						if mode == "expired-source" {
							now = now.Add(-2 * time.Hour)
						}
						if mode == "future-source" {
							now = now.Add(time.Hour)
						}
						entry := fx.Entry
						if mode == "duplicate-record-id" {
							entry.Source = "different"
						}
						_, r, e := personal.Add(nil, contract.CapabilityMemory, entry, ttl, now)
						if e != nil {
							t.Fatal(e)
						}
						if mode == "duplicate-record-id" {
							r.ID = fx.RecordID
						}
						f.Records = append(f.Records, r)
					case "record-cap":
						for i := 0; i < personal.MaxRecords; i++ {
							_, r, e := personal.Add(nil, contract.CapabilityMemory, PersonalEntry{Kind: "intent", Text: fmt.Sprint("fixture", i)}, time.Hour, time.Now())
							if e != nil {
								t.Fatal(e)
							}
							f.Records = append(f.Records, r)
						}
					}
				})
			}
			path, _ := assistantRoot(fx.State)
			_, seed, e := nativePersonalMemoryScope(fx.State, fx.Role)
			if e != nil {
				t.Fatal(e)
			}
			before, be := os.ReadFile(filepath.Join(path, seed.name()))
			if _, _, _, e = nativeStatementStorageApply(t.Context(), fx, verify); e == nil {
				t.Fatal("invalid candidate write accepted")
			}
			if errors.Is(be, os.ErrNotExist) {
				if _, e = os.Lstat(fx.State); !os.IsNotExist(e) {
					t.Fatal("rejected preflight created state", e)
				}
			} else if be == nil {
				after, e := os.ReadFile(filepath.Join(path, seed.name()))
				if e != nil || !reflect.DeepEqual(before, after) {
					t.Fatal("rejected action wrote bytes", e)
				}
			} else {
				t.Fatal(be)
			}
		})
	}
}

func TestNativeStatementAdoptionStorageDeadlineDuringProof(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fx := nativeStatementStorageFixture(t)
		nativeStatementStorageSeed(t, &fx, func(*personalFile) {})
		old, base := nativeStatementStorageRead(t, fx)
		fx.ReviewedAt = time.Now().UTC().Add(-4*time.Minute - 59*time.Second)
		fx.ValidUntil = fx.ReviewedAt.Add(5 * time.Minute)
		calls := 0
		_, _, _, e := nativeStatementStorageApply(t.Context(), fx, func(time.Time) error {
			calls++
			if calls == 2 {
				time.Sleep(time.Second)
			}
			return nil
		})
		if e == nil || calls != 2 {
			t.Fatal("proof expired at exact deadline", calls, e)
		}
		after, d := nativeStatementStorageRead(t, fx)
		if d != base || !reflect.DeepEqual(old, after) {
			t.Fatal("deadline changed persistent facts")
		}
	})
}
