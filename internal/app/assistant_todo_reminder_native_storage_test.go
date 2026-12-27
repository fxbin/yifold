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

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type nativeTodoReminderStorageFixture struct {
	State string
	Seed  personalFile
	Todo  PersonalRecord
	C     nativeTodoReminderCheckpoint
}

func nativeTodoReminderStorageSetup(t *testing.T) nativeTodoReminderStorageFixture {
	t.Helper()
	f := nativeTodoStorageSetup(t)
	due := f.Record.Created.Add(-time.Minute)
	f.Record.At = &due
	_, r, base, e := nativeTodoStorageApply(t.Context(), f)
	if e != nil {
		t.Fatal(e)
	}
	path, e := assistantRoot(f.State)
	if e != nil {
		t.Fatal(e)
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	rootDigest, e := nativeTodoReminderRootDigest(canonical)
	if e != nil {
		t.Fatal(e)
	}
	rd, e := nativeTodoReminderRecordDigest(r)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	c := nativeTodoReminderCheckpoint{MandateID: nativeTodoReminderMandateID(r.ID), RecordID: r.ID, BaseDigest: base, RecordDigest: rd, RoleDigest: f.Seed.Agent, RootDigest: rootDigest, ReviewDigest: "", ReminderID: domain.NewID("item"), DueAt: due,
		CreatedAt: now, UpdatedAt: now, Until: now.Add(time.Hour), ValidUntil: now.Add(5 * time.Minute), Revision: 1, State: "armed"}
	c.ReviewDigest, e = nativeTodoReminderReviewDigest(c)
	if e != nil || !nativeTodoReminderCheckpointValid(c) {
		t.Fatal("fixture checkpoint invalid", c)
	}
	return nativeTodoReminderStorageFixture{State: f.State, Seed: f.Seed, Todo: r, C: c}
}
func (f nativeTodoReminderStorageFixture) register(ctx context.Context) (nativeTodoReminderCheckpoint, error) {
	return registerNativeTodoReminder(ctx, f.State, f.C, f.C.BaseDigest, time.Now)
}
func (f nativeTodoReminderStorageFixture) cold(ctx context.Context) (nativeTodoReminderCheckpoint, bool, error) {
	return readNativeTodoReminder(ctx, f.State, f.C.MandateID)
}
func (f nativeTodoReminderStorageFixture) mutate(ctx context.Context, revision uint64, run func(nativeTodoReminderCheckpoint, func(nativeTodoReminderCheckpoint) error, func() error, *os.Root, string) error) (nativeTodoReminderCheckpoint, error) {
	return withNativeTodoReminderMutation(ctx, f.State, f.C.MandateID, revision, time.Now, run)
}
func (f nativeTodoReminderStorageFixture) path(t *testing.T) string {
	t.Helper()
	p, e := assistantRoot(f.State)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func nativeTodoReminderStorageNext(c nativeTodoReminderCheckpoint, state string) nativeTodoReminderCheckpoint {
	c.State = state
	c.UpdatedAt = time.Now().UTC()
	c.Revision++
	if state == "pending" {
		at := c.UpdatedAt
		c.ReminderCreatedAt = &at
	}
	return c
}
func nativeTodoReminderStorageControl(state string) func(nativeTodoReminderCheckpoint, func(nativeTodoReminderCheckpoint) error, func() error, *os.Root, string) error {
	return func(c nativeTodoReminderCheckpoint, save func(nativeTodoReminderCheckpoint) error, verify func() error, _ *os.Root, _ string) error {
		if e := verify(); e != nil {
			return e
		}
		return save(nativeTodoReminderStorageNext(c, state))
	}
}
func TestNativeTodoReminderStorageRegisterColdAndNamespace(t *testing.T) {
	f := nativeTodoReminderStorageSetup(t)
	path := f.path(t)
	before, e := os.ReadFile(filepath.Join(path, f.Seed.name()))
	if e != nil {
		t.Fatal(e)
	}
	names, e := os.ReadDir(path)
	if e != nil {
		t.Fatal(e)
	}
	_, found, e := f.cold(t.Context())
	if e != nil || found {
		t.Fatal(found, e)
	}
	afterRead, e := os.ReadDir(path)
	if e != nil || len(afterRead) != len(names) {
		t.Fatal("cold created files", e)
	}
	c, e := f.register(t.Context())
	if e != nil || !reflect.DeepEqual(c, f.C) {
		t.Fatal(c, e)
	}
	cold, found, e := f.cold(t.Context())
	if e != nil || !found || !reflect.DeepEqual(cold, c) {
		t.Fatal(cold, found, e)
	}
	raw, e := os.ReadFile(filepath.Join(path, nativeTodoReminderName(c.MandateID)))
	if e != nil || bytes.Contains(raw, []byte(f.Todo.Text)) {
		t.Fatal("todo body leaked", e)
	}
	after, e := os.ReadFile(filepath.Join(path, f.Seed.name()))
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("todo bytes changed", e)
	}
	rows, e := (Service{}).ListMandates(t.Context(), f.State)
	if e != nil || len(rows) != 0 {
		t.Fatal("legacy namespace leaked", rows, e)
	}
	entries, e := os.ReadDir(path)
	if e != nil || len(entries) != len(names)+2 {
		t.Fatal("unexpected file created", entries, e)
	}
	if _, e = f.register(t.Context()); e == nil {
		t.Fatal("duplicate consumed slot")
	}
}
func TestNativeTodoReminderStorageConcurrentRegistration(t *testing.T) {
	f := nativeTodoReminderStorageSetup(t)
	start := make(chan struct{})
	result := make(chan bool, 12)
	for range 12 {
		go func() {
			local := f
			local.C.ReminderID = domain.NewID("item")
			local.C.ReviewDigest, _ = nativeTodoReminderReviewDigest(local.C)
			<-start
			_, e := local.register(t.Context())
			result <- e == nil
		}()
	}
	close(start)
	wins := 0
	for range 12 {
		if <-result {
			wins++
		}
	}
	cold, found, e := f.cold(t.Context())
	if wins != 1 || e != nil || !found || cold.RecordID != f.Todo.ID || cold.Revision != 1 {
		t.Fatal("contention", wins, cold, found, e)
	}
}
func TestNativeTodoReminderStorageRejectedPreflight(t *testing.T) {
	for _, mode := range []string{"bad-base", "bad-role", "bad-root", "wrong-due", "bad-record-digest", "wrong-id", "expired-review", "closed-todo", "legacy-active", "legacy-revoked", "legacy-malformed", "missing-todo-lock"} {
		t.Run(mode, func(t *testing.T) {
			f := nativeTodoReminderStorageSetup(t)
			path := f.path(t)
			originalID := f.C.MandateID
			switch mode {
			case "bad-base":
				f.C.BaseDigest = f.C.RecordDigest
			case "bad-role":
				f.C.RoleDigest = f.C.RecordDigest
			case "bad-root":
				f.C.RootDigest = f.C.RecordDigest
			case "wrong-due":
				f.C.DueAt = f.C.DueAt.Add(time.Second)
			case "bad-record-digest":
				f.C.RecordDigest = f.C.BaseDigest
			case "wrong-id":
				f.C.MandateID = domain.NewID("mandate")
			case "expired-review":
				f.C.CreatedAt = f.C.CreatedAt.Add(-10 * time.Minute)
				f.C.UpdatedAt = f.C.CreatedAt
				f.C.ValidUntil = f.C.CreatedAt.Add(5 * time.Minute)
			case "closed-todo":
				_, _, _, e := applyNativeTodoChange(t.Context(), f.State, f.Seed, f.C.BaseDigest, "complete", f.Todo, time.Now().Add(5*time.Minute))
				if e != nil {
					t.Fatal(e)
				}
			case "legacy-active", "legacy-revoked":
				m, e := personal.NewMandate(personal.MandateSpec{Title: "isolated legacy", Sources: []contract.AgentCapability{contract.CapabilityTodo}, RemindTodo: f.Todo.ID, Until: f.C.Until, Every: time.Minute, Checks: 2}, f.C.RoleDigest, f.C.CreatedAt)
				if e != nil {
					t.Fatal(e)
				}
				if mode == "legacy-revoked" {
					if e = m.Change("revoke", m.Revision, time.Now()); e != nil {
						t.Fatal(e)
					}
				}
				if _, e = storeMandate(t.Context(), f.State, m); e != nil {
					t.Fatal(e)
				}
			case "legacy-malformed":
				if e := os.WriteFile(filepath.Join(path, domain.NewID("mandate")+".json"), []byte("malformed"), 0600); e != nil {
					t.Fatal(e)
				}
			case "missing-todo-lock":
				if e := os.Remove(filepath.Join(path, f.Seed.name()+".lock")); e != nil {
					t.Fatal(e)
				}
			}
			f.C.ReviewDigest, _ = nativeTodoReminderReviewDigest(f.C)
			if _, e := f.register(t.Context()); e == nil {
				t.Fatal("invalid registration accepted")
			}
			for _, id := range []string{originalID, f.C.MandateID} {
				for _, suffix := range []string{"", ".lock"} {
					if _, e := os.Lstat(filepath.Join(path, nativeTodoReminderName(id)+suffix)); !errors.Is(e, os.ErrNotExist) {
						t.Fatal("preflight consumed slot", e)
					}
				}
			}
		})
	}
}
func TestNativeTodoReminderStorageTombstoneAndLock(t *testing.T) {
	for _, mode := range []string{"tombstone", "bad-record", "missing-native-lock", "todo-lock-held", "native-lock-held", "root-missing"} {
		t.Run(mode, func(t *testing.T) {
			f := nativeTodoReminderStorageSetup(t)
			path := f.path(t)
			name := nativeTodoReminderName(f.C.MandateID)
			p := filepath.Join(path, name)
			switch mode {
			case "tombstone":
				if e := os.WriteFile(p+".lock", nil, 0600); e != nil {
					t.Fatal(e)
				}
			case "bad-record", "missing-native-lock", "native-lock-held":
				if _, e := f.register(t.Context()); e != nil {
					t.Fatal(e)
				}
				if mode == "bad-record" {
					if e := os.WriteFile(p, []byte("corrupt"), 0600); e != nil {
						t.Fatal(e)
					}
				}
				if mode == "missing-native-lock" {
					if e := os.Remove(p + ".lock"); e != nil {
						t.Fatal(e)
					}
				}
				if mode == "native-lock-held" {
					lease, e := lock.Acquire(p + ".lock")
					if e != nil {
						t.Fatal(e)
					}
					defer lease.Release()
					if _, e = f.mutate(t.Context(), 1, nativeTodoReminderStorageControl("revoked")); e == nil {
						t.Fatal("held lock mutation accepted")
					}
					return
				}
			case "todo-lock-held":
				lease, e := lock.Acquire(filepath.Join(path, f.Seed.name()+".lock"))
				if e != nil {
					t.Fatal(e)
				}
				if _, e = f.register(t.Context()); e == nil {
					t.Fatal("held todo lock bypassed")
				}
				if e = lease.Release(); e != nil {
					t.Fatal(e)
				}
			case "root-missing":
				if e := os.Rename(path, path+".saved"); e != nil {
					t.Fatal(e)
				}
				if _, found, e := f.cold(t.Context()); found || e != nil {
					t.Fatal("missing root", found, e)
				}
				if _, e := f.register(t.Context()); e == nil {
					t.Fatal("recreated missing root")
				}
				if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("root created", e)
				}
				return
			}
			_, found, e := f.cold(t.Context())
			if !found || e == nil {
				t.Fatal("unknown collapsed", found, e)
			}
			if _, e = f.register(t.Context()); e == nil {
				t.Fatal("unknown reclaimed")
			}
			if _, e = f.mutate(t.Context(), 1, nativeTodoReminderStorageControl("revoked")); e == nil {
				t.Fatal("unknown mutated")
			}
		})
	}
}
func TestNativeTodoReminderStorageControlTransitions(t *testing.T) {
	f := nativeTodoReminderStorageSetup(t)
	if _, e := f.register(t.Context()); e != nil {
		t.Fatal(e)
	}
	for i, state := range []string{"paused", "armed", "revoked"} {
		c, e := f.mutate(t.Context(), uint64(i+1), nativeTodoReminderStorageControl(state))
		if e != nil || c.State != state || c.Revision != uint64(i+2) {
			t.Fatal(c, e)
		}
		cold, found, e := f.cold(t.Context())
		if e != nil || !found || !reflect.DeepEqual(c, cold) {
			t.Fatal("cold transition", cold, found, e)
		}
		if _, e = f.mutate(t.Context(), uint64(i+1), nativeTodoReminderStorageControl(state)); e == nil {
			t.Fatal("stale transition accepted")
		}
	}
	if _, e := f.mutate(t.Context(), 4, nativeTodoReminderStorageControl("armed")); e == nil {
		t.Fatal("revoked resumed")
	}
}
func TestNativeTodoReminderStorageMutationBound(t *testing.T) {
	for _, mode := range []string{"immutability", "two-controls", "created-alone", "pending-created", "pending-mutate", "pending-bad-id", "pending-bad-time", "root-replaced", "checkpoint-replaced", "cancel-before"} {
		t.Run(mode, func(t *testing.T) {
			f := nativeTodoReminderStorageSetup(t)
			if _, e := f.register(t.Context()); e != nil {
				t.Fatal(e)
			}
			invoked := false
			ctx := t.Context()
			var cancel context.CancelFunc
			if mode == "cancel-before" {
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
			}
			c, e := f.mutate(ctx, 1, func(c nativeTodoReminderCheckpoint, save func(nativeTodoReminderCheckpoint) error, verify func() error, root *os.Root, _ string) error {
				invoked = true
				switch mode {
				case "immutability":
					next := nativeTodoReminderStorageNext(c, "paused")
					next.ReminderID = domain.NewID("item")
					return save(next)
				case "created-alone":
					next := nativeTodoReminderStorageNext(c, "created")
					at := next.UpdatedAt
					next.ReminderCreatedAt = &at
					return save(next)
				case "two-controls":
					next := nativeTodoReminderStorageNext(c, "paused")
					if e := save(next); e != nil {
						return e
					}
					return save(nativeTodoReminderStorageNext(next, "armed"))
				case "pending-created", "pending-mutate", "pending-bad-id", "pending-bad-time":
					next := nativeTodoReminderStorageNext(c, "pending")
					if e := save(next); e != nil {
						return e
					}
					if e := verify(); e != nil {
						return e
					}
					terminal := nativeTodoReminderStorageNext(next, "created")
					if mode == "pending-mutate" {
						terminal.State = "revoked"
					}
					if mode == "pending-bad-id" {
						terminal.ReminderID = domain.NewID("item")
					}
					if mode == "pending-bad-time" {
						at := terminal.UpdatedAt.Add(time.Second)
						terminal.ReminderCreatedAt = &at
					}
					return save(terminal)
				case "root-replaced":
					path := f.path(t)
					if e := os.Rename(path, path+".saved"); e != nil {
						t.Fatal(e)
					}
					return save(nativeTodoReminderStorageNext(c, "paused"))
				case "checkpoint-replaced":
					name := nativeTodoReminderName(c.MandateID)
					raw, e := readAssistantData(root, name)
					if e != nil {
						return e
					}
					if e = writeAssistantData(root, name, raw); e != nil {
						return e
					}
					return save(nativeTodoReminderStorageNext(c, "paused"))
				case "cancel-before":
					cancel()
					return save(nativeTodoReminderStorageNext(c, "revoked"))
				}
				return nil
			})
			if !invoked || (e == nil) != (mode == "pending-created") {
				t.Fatal("mutation bound", c, e, invoked)
			}
			if mode == "root-replaced" {
				return
			}
			got, found, e := f.cold(t.Context())
			if e != nil || !found {
				t.Fatal(got, found, e)
			}
			switch mode {
			case "pending-created":
				if got.State != "created" || got.Revision != 3 {
					t.Fatal(got)
				}
			case "pending-mutate", "pending-bad-id", "pending-bad-time":
				if got.State != "pending" || got.Revision != 2 {
					t.Fatal(got)
				}
				called := false
				if _, e = f.mutate(t.Context(), got.Revision, func(nativeTodoReminderCheckpoint, func(nativeTodoReminderCheckpoint) error, func() error, *os.Root, string) error {
					called = true
					return nil
				}); e == nil || called {
					t.Fatal("cold pending was reentered")
				}
			case "two-controls":
				if got.State != "paused" || got.Revision != 2 {
					t.Fatal(got)
				}
			default:
				if got.State != "armed" || got.Revision != 1 {
					t.Fatal(got)
				}
			}
		})
	}
}
func TestNativeTodoReminderStorageProcessRecovery(t *testing.T) {
	const key = "YIFOLD_NATIVE_TODO_REMINDER_STORAGE_CHILD"
	if raw := os.Getenv(key); raw != "" {
		var fx nativeTodoReminderStorageFixture
		if json.Unmarshal([]byte(raw), &fx) != nil {
			os.Exit(85)
		}
		if _, e := fx.register(context.Background()); e != nil {
			os.Exit(86)
		}
		_, _ = fx.mutate(context.Background(), 1, func(c nativeTodoReminderCheckpoint, save func(nativeTodoReminderCheckpoint) error, verify func() error, _ *os.Root, _ string) error {
			if e := save(nativeTodoReminderStorageNext(c, "pending")); e != nil {
				os.Exit(87)
			}
			if verify() != nil {
				os.Exit(88)
			}
			os.Exit(79)
			return nil
		})
		os.Exit(89)
	}
	f := nativeTodoReminderStorageSetup(t)
	raw, e := json.Marshal(f)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeTodoReminderStorageProcessRecovery$")
	cmd.Env = append(os.Environ(), key+"="+string(raw))
	out, e := cmd.CombinedOutput()
	var ex *exec.ExitError
	if !errors.As(e, &ex) || ex.ExitCode() != 79 {
		t.Fatal("child", e, string(out))
	}
	c, found, e := f.cold(ctx)
	if e != nil || !found || c.State != "pending" || c.Revision != 2 || c.ReminderCreatedAt == nil || c.ReminderID != f.C.ReminderID {
		t.Fatal(c, found, e)
	}
	if _, e = f.register(ctx); e == nil {
		t.Fatal("reclaimed consumed mandate")
	}
	if _, e = f.mutate(ctx, c.Revision, nativeTodoReminderStorageControl("created")); e == nil {
		t.Fatal("replayed pending")
	}
	entries, e := os.ReadDir(f.path(t))
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), string(contract.CapabilityReminder)) && !strings.HasPrefix(entry.Name(), "native-todo-") {
			t.Fatal("storage unexpectedly created reminder", entry.Name())
		}
	}
}
func TestNativeTodoReminderStorageLegacyScanBound(t *testing.T) {
	f := nativeTodoReminderStorageSetup(t)
	root, _, e := openAssistantProbeRoot(f.path(t))
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	for range nativeTrackMaxCheckpoints + 1 {
		m, e := personal.NewMandate(personal.MandateSpec{Title: "pure legacy fixture", Sources: []contract.AgentCapability{contract.CapabilityTodo}, Until: f.C.Until, Every: time.Minute, Checks: 1}, f.C.RoleDigest, f.C.CreatedAt)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = writeAssistantProbeRecord(root, m.ID+".json", m); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = findLegacyTodoReminder(t.Context(), root, f.Todo.ID); e == nil {
		t.Fatal("scan beyond bound accepted")
	}
}
