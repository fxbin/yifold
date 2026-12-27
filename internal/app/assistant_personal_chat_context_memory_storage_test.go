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
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

const nativeChatContextMemoryText = "隔离测试 & \"选材\""
const nativeChatContextMemorySource = "isolated-source-never-send"
const nativeChatContextMemoryOther = "other-record-never-send"

type nativeChatContextMemoryFixture struct {
	state, role, path, base, name string
	record                        PersonalRecord
}

func nativeChatContextMemorySeed(t *testing.T, state, role, kind, text string, now time.Time, ttl time.Duration) nativeChatContextMemoryFixture {
	t.Helper()
	_, seed, e := nativePersonalMemoryScope(state, role)
	if e != nil {
		t.Fatal(e)
	}
	var record PersonalRecord
	e = withAssistantState(state, seed.name(), true, func(root *os.Root) error {
		if e := seed.read(root); e != nil {
			return e
		}
		_, r, e := personal.Add(nil, contract.CapabilityMemory, PersonalEntry{Kind: kind, Text: text, Source: nativeChatContextMemorySource}, ttl, now)
		if e != nil {
			return e
		}
		_, other, e := personal.Add(nil, contract.CapabilityMemory, PersonalEntry{Kind: "intent", Text: nativeChatContextMemoryOther}, time.Hour, now)
		if e != nil {
			return e
		}
		record = r
		seed.Records = append(seed.Records, r, other)
		return seed.write(root)
	})
	if e != nil {
		t.Fatal(e)
	}
	_, base, e := readNativePersonalFile(state, personalFile{Version: personalFormat, Agent: seed.Agent, Category: seed.Category, Records: []PersonalRecord{}})
	if e != nil {
		t.Fatal(e)
	}
	path, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	return nativeChatContextMemoryFixture{state, role, path, base, seed.name(), record}
}
func nativeChatContextMemoryNew(t *testing.T) nativeChatContextMemoryFixture {
	t.Helper()
	return nativeChatContextMemorySeed(t, filepath.Join(t.TempDir(), "state"), "organizer", "preference", nativeChatContextMemoryText, time.Now().UTC(), time.Hour)
}
func (f nativeChatContextMemoryFixture) read(ctx context.Context) (PersonalRecord, nativePersonalChatMemoryBinding, string, error) {
	return readNativePersonalChatMemorySelection(ctx, f.state, f.role, f.base, f.record.ID)
}
func (f nativeChatContextMemoryFixture) verify(ctx context.Context, b nativePersonalChatMemoryBinding) error {
	return verifyNativePersonalChatMemorySelection(ctx, f.state, f.role, b)
}
func TestNativeChatContextMemoryStorageExactSelection(t *testing.T) {
	f := nativeChatContextMemoryNew(t)
	// Another partition must never influence or block this explicit read.
	_, other, e := nativePersonalMemoryScope(f.state, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.path, other.name()), []byte("malformed other role"), 0600); e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(filepath.Join(f.path, f.name))
	if e != nil {
		t.Fatal(e)
	}
	names, e := os.ReadDir(f.path)
	if e != nil {
		t.Fatal(e)
	}
	r, b, raw, e := f.read(t.Context())
	const want = `{"kind":"preference","text":"隔离测试 \u0026 \"选材\""}`
	if e != nil || !reflect.DeepEqual(f.record, r) || b.RecordID != r.ID || b.BaseDigest != f.base || !b.ExpiresAt.Equal(*r.Expires) || raw != want ||
		strings.Contains(raw, r.Source) || strings.Contains(raw, r.ID) || strings.Contains(raw, nativeChatContextMemoryOther) {
		t.Fatal("exact selection", r, b, raw, e)
	}
	if d, e := nativePersonalChatMemoryContextDigest(raw); e != nil || d != b.ContextDigest {
		t.Fatal("context digest", d, e)
	}
	if e = f.verify(t.Context(), b); e != nil {
		t.Fatal(e)
	}
	after, e := os.ReadFile(filepath.Join(f.path, f.name))
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("changed memory", e)
	}
	afterNames, e := os.ReadDir(f.path)
	if e != nil || len(names) != len(afterNames) {
		t.Fatal("changed directory", e)
	}
	for i, n := range names {
		if n.Name() != afterNames[i].Name() {
			t.Fatal("changed directory entries")
		}
	}
}
func TestNativeChatContextMemoryStorageShape(t *testing.T) {
	f := nativeChatContextMemoryNew(t)
	_, b, _, e := f.read(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	for _, mode := range []string{"role", "base", "id", "record-digest", "context-digest", "expiry", "expired", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			local := b
			role := f.role
			ctx := t.Context()
			switch mode {
			case "role":
				role = "explorer"
			case "base":
				local.BaseDigest = local.RecordDigest
			case "id":
				local.RecordID = domain.NewID("item")
			case "record-digest":
				local.RecordDigest = local.BaseDigest
			case "context-digest":
				local.ContextDigest = local.BaseDigest
			case "expiry":
				local.ExpiresAt = local.ExpiresAt.Add(time.Second)
			case "expired":
				local.ExpiresAt = time.Now().Add(-time.Second)
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if e := verifyNativePersonalChatMemorySelection(ctx, f.state, role, local); e == nil {
				t.Fatal("accepted invalid selection")
			}
		})
	}
	for _, raw := range []string{
		`{"kind":"preference","text":"t","source":"not-authorized"}`, `{"text":"t","kind":"preference"}`, `{"kind":"preference","text":"t","text":"t"}`,
		`{"kind":"case","text":"t"}`, `{"kind":"preference","text":" t"}`, `{"kind":"preference","text":"t\t"}`, `{"kind":"preference","text":"abc\nabc"}`, `{}`,
	} {
		if _, e := nativePersonalChatMemoryContextDigest(raw); e == nil {
			t.Fatal("noncanonical context accepted", raw)
		}
	}
}
func TestNativeChatContextMemoryStorageInvalidRecord(t *testing.T) {
	for _, mode := range []string{"expired", "future", "unsafe", "background", "missing-id", "bad-base", "wrong-role"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Now().UTC()
			ttl := time.Hour
			kind, text := "preference", "synthetic"
			switch mode {
			case "expired":
				now = now.Add(-2 * time.Hour)
			case "future":
				now = now.Add(time.Hour)
			case "unsafe":
				text = "legitimate legacy tab\tinside"
			case "background":
				kind = "background"
			}
			f := nativeChatContextMemorySeed(t, filepath.Join(t.TempDir(), "state"), "organizer", kind, text, now, ttl)
			switch mode {
			case "missing-id":
				f.record.ID = domain.NewID("item")
			case "bad-base":
				f.base = "invalid"
			case "wrong-role":
				f.role = "explorer"
			}
			r, b, raw, e := f.read(t.Context())
			if e == nil || r.ID != "" || b.RecordID != "" || raw != "" {
				t.Fatal("invalid record leaks", r, b, raw, e)
			}
		})
	}
}
func TestNativeChatContextMemoryStorageDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := nativeChatContextMemorySeed(t, filepath.Join(t.TempDir(), "state"), "organizer", "intent", "deadline fixture", time.Now().UTC(), time.Second)
		_, b, _, e := f.read(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		if e = f.verify(t.Context(), b); e != nil {
			t.Fatal(e)
		}
		time.Sleep(time.Second)
		if e = f.verify(t.Context(), b); e == nil {
			t.Fatal("exact expiry accepted")
		}
		if _, _, _, e = f.read(t.Context()); e == nil {
			t.Fatal("expired selection disclosed")
		}
	})
}
func TestNativeChatContextMemoryStorageMutationAndLock(t *testing.T) {
	for _, mode := range []string{"withdraw", "correct", "unrelated", "lock-held", "lock-missing", "lock-symlink", "lock-mode", "lock-fifo", "record-fifo", "root-symlink", "root-missing", "record-symlink"} {
		t.Run(mode, func(t *testing.T) {
			if (strings.Contains(mode, "symlink") || strings.Contains(mode, "fifo") || mode == "lock-mode") && runtime.GOOS == "windows" {
				t.Skip("Unix private path fixture")
			}
			f := nativeChatContextMemoryNew(t)
			_, b, _, e := f.read(t.Context())
			if e != nil {
				t.Fatal(e)
			}
			lp := filepath.Join(f.path, f.name+".lock")
			rp := filepath.Join(f.path, f.name)
			switch mode {
			case "withdraw", "correct", "unrelated":
				q := PersonalMemoryChangeRequest{Role: f.role, BaseDigest: f.base, Action: mode, ID: f.record.ID}
				if mode == "correct" {
					q.Text = "changed exact selected text"
				}
				if mode == "unrelated" {
					q.Action = "add"
					q.ID = ""
					q.Kind = "preference"
					q.Text = "new unrelated text"
					q.TTLHours = 1
				}
				p, e := (Service{}).PreviewPersonalMemoryChange(t.Context(), f.state, q)
				if e != nil {
					t.Fatal(e)
				}
				receipt, e := (Service{}).ConfirmPersonalMemoryChange(t.Context(), f.state, q, p.ReviewDigest)
				if e != nil || receipt.State != "applied" {
					t.Fatal(receipt, e)
				}
			case "lock-held":
				lease, e := lock.Acquire(lp)
				if e != nil {
					t.Fatal(e)
				}
				defer lease.Release()
			case "lock-missing":
				if e = os.Remove(lp); e != nil {
					t.Fatal(e)
				}
			case "lock-symlink", "record-symlink", "lock-fifo", "record-fifo":
				p := lp
				if strings.HasPrefix(mode, "record") {
					p = rp
				}
				saved := p + ".original"
				if e = os.Rename(p, saved); e != nil {
					t.Fatal(e)
				}
				if strings.Contains(mode, "symlink") {
					e = os.Symlink(saved, p)
				} else {
					e = exec.Command("mkfifo", "-m", "600", p).Run()
				}
				if e != nil {
					t.Fatal(e)
				}
			case "lock-mode":
				if e = os.Chmod(lp, 0644); e != nil {
					t.Fatal(e)
				}
			case "root-symlink", "root-missing":
				saved := f.path + ".saved"
				if e = os.Rename(f.path, saved); e != nil {
					t.Fatal(e)
				}
				if mode == "root-symlink" {
					if e = os.Symlink(saved, f.path); e != nil {
						t.Fatal(e)
					}
				}
			}
			if e = f.verify(t.Context(), b); e == nil {
				t.Fatal("stale/unavailable selection authorized")
			}
			if mode == "lock-missing" {
				if _, e = os.Lstat(lp); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("missing lock created", e)
				}
			}
			if mode == "root-missing" {
				if _, e = os.Lstat(f.path); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("missing root created", e)
				}
			}
		})
	}
}
func TestNativeChatContextMemoryStorageMissingRoot(t *testing.T) {
	state := filepath.Join(t.TempDir(), "absent")
	_, seed, e := nativePersonalMemoryScope(state, "organizer")
	if e != nil {
		t.Fatal(e)
	}
	_, base, e := readNativePersonalFile(state, seed)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = readNativePersonalChatMemorySelection(t.Context(), state, "organizer", base, domain.NewID("item")); e == nil {
		t.Fatal("absent memory authorized")
	}
	if _, e = os.Lstat(state); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("absent state created", e)
	}
}

// The old compiled field layout is intentionally mirrored, not aliased, to
// prove the optional Memory field preserves already-published checkpoint bytes.
type legacyNativeChatContextClaimRecord struct {
	ChatID, Role, QuestionDigest, ReviewDigest, ConfigFingerprint, AgentDigest, ProfileFingerprint, EndpointDigest, AdmissionMode, AdmissionState, AdmissionDecisionDigest, ProviderID, Model, Protocol, RootDigest string
	RunID                                                                                                                                                                                                           domain.RunID
	CreatedAt, ValidUntil                                                                                                                                                                                           time.Time
	MaxRequests, MaxInputTokens, MaxPromptTokens, MaxOutputTokens, MaxWallSeconds                                                                                                                                   int
	MaxCostUSD                                                                                                                                                                                                      string
	Synthetic                                                                                                                                                                                                       bool
}

func TestNativeChatContextMemoryStorageLegacyClaimCanonical(t *testing.T) {
	state, c, _ := nativeChatStorageFixture(t)
	path, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	c.RootDigest, e = nativePersonalChatRootDigest(canonical)
	if e != nil {
		t.Fatal(e)
	}
	fresh := nativePersonalChatRecord(c)
	raw, e := json.Marshal(fresh)
	if e != nil {
		t.Fatal(e)
	}
	var legacy legacyNativeChatContextClaimRecord
	if e = json.Unmarshal(raw, &legacy); e != nil {
		t.Fatal(e)
	}
	expected, e := checkpointBytes(nativePersonalChatClaimName, legacy)
	if e != nil {
		t.Fatal(e)
	}
	actual, e := checkpointBytes(nativePersonalChatClaimName, fresh)
	if e != nil || !bytes.Equal(expected, actual) || bytes.Contains(actual, []byte("Memory")) {
		t.Fatal("legacy checkpoint changed", e)
	}
	if e = ensureAssistantProbeDirectory(path); e != nil {
		t.Fatal(e)
	}
	root, _, e := openAssistantProbeRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	if e = root.Mkdir(c.ChatID, 0700); e != nil {
		t.Fatal(e)
	}
	child, _, e := openAssistantProbeChild(root, c.ChatID)
	if e != nil {
		t.Fatal(e)
	}
	written, e := writeAssistantProbeRecord(child, nativePersonalChatClaimName, legacy)
	child.Close()
	if e != nil || !bytes.Equal(written, expected) {
		t.Fatal("legacy fixture write", e)
	}
	got, found, e := readNativePersonalChatClaim(t.Context(), state, c.ChatID)
	if e != nil || !found || !reflect.DeepEqual(got, c) || got.Memory != nil {
		t.Fatal("legacy cold read", got, found, e)
	}
}
func TestNativeChatContextMemoryStorageSelectedClaimCold(t *testing.T) {
	state, c, _ := nativeChatStorageFixture(t)
	f := nativeChatContextMemorySeed(t, state, "organizer", "preference", nativeChatContextMemoryText, time.Now().UTC(), time.Hour)
	_, b, _, e := f.read(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	c.Memory = &b
	h, e := claimNativePersonalChat(t.Context(), state, c)
	if e != nil {
		t.Fatal(e)
	}
	original := b
	b.ContextDigest = b.BaseDigest
	if e = h.Verify(); e != nil {
		t.Fatal("claim shares caller pointer", e)
	}
	h.claim.Memory.ContextDigest = b.ContextDigest
	if e = h.Verify(); e == nil {
		t.Fatal("mutated handle accepted")
	}
	h.claim.Memory = &original
	if e = h.Verify(); e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(h.raw, []byte(nativeChatContextMemorySource)) || bytes.Contains(h.raw, []byte("隔离测试")) || !bytes.Contains(h.raw, []byte(original.ContextDigest)) {
		t.Fatal("claim contains personal body or missing binding")
	}
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	c.Memory = &original
	got, found, e := readNativePersonalChatClaim(t.Context(), state, c.ChatID)
	got.RootDigest = ""
	if e != nil || !found || !reflect.DeepEqual(got, c) {
		t.Fatal("cold binding", got, e)
	}
	if _, e = claimNativePersonalChat(t.Context(), state, c); e == nil {
		t.Fatal("reclaimed original selected send")
	}
	bad := c
	bad.ChatID = domain.NewID("chat")
	bad.Memory = &nativePersonalChatMemoryBinding{RecordID: original.RecordID}
	if _, e = claimNativePersonalChat(t.Context(), state, bad); e == nil {
		t.Fatal("malformed claim accepted")
	}
}
