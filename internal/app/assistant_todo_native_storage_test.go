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

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type nativeTodoStorageFixture struct {
	State, Base, Action string
	Seed                personalFile
	Record              PersonalRecord
	ValidUntil          time.Time
}

func nativeTodoStorageSetup(t *testing.T) nativeTodoStorageFixture {
	t.Helper()
	state := filepath.Join(t.TempDir(), "absent")
	seed, e := nativeTodoSeed(state)
	if e != nil {
		t.Fatal(e)
	}
	_, base, absent, e := readNativeTodoFile(state, seed)
	if e != nil || !absent {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	due := now.Add(time.Hour)
	r := PersonalRecord{ID: domain.NewID("item"), Category: contract.CapabilityTodo, Entry: PersonalEntry{Text: "隔离待办", At: &due}, Created: now}
	return nativeTodoStorageFixture{State: state, Base: base, Action: "add", Seed: seed, Record: r, ValidUntil: now.Add(5 * time.Minute)}
}

func nativeTodoStorageApply(ctx context.Context, f nativeTodoStorageFixture) (personalFile, PersonalRecord, string, error) {
	return applyNativeTodoChange(ctx, f.State, f.Seed, f.Base, f.Action, f.Record, f.ValidUntil)
}
func TestNativeTodoStorageProcessRecovery(t *testing.T) {
	const key = "YIFOLD_NATIVE_TODO_STORAGE_CHILD"
	if raw := os.Getenv(key); raw != "" {
		var f nativeTodoStorageFixture
		if json.Unmarshal([]byte(raw), &f) != nil {
			os.Exit(85)
		}
		out, r, base, e := nativeTodoStorageApply(context.Background(), f)
		if e != nil || r.ID != f.Record.ID || len(out.Records) != 1 || base == f.Base || (r.Closed != nil) != (f.Action == "complete") {
			os.Exit(86)
		}
		os.Exit(79)
	}
	fx := nativeTodoStorageSetup(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	runChild := func(f nativeTodoStorageFixture) {
		b, e := json.Marshal(f)
		if e != nil {
			t.Fatal(e)
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeTodoStorageProcessRecovery$")
		cmd.Env = append(os.Environ(), key+"="+string(b))
		msg, e := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(e, &exit) || exit.ExitCode() != 79 {
			t.Fatalf("child %v %s", e, msg)
		}
	}
	if _, e := os.Lstat(fx.State); !os.IsNotExist(e) {
		t.Fatal("preview created path", e)
	}
	runChild(fx)
	f, base, absent, e := readNativeTodoFile(fx.State, fx.Seed)
	if e != nil || absent || base == fx.Base || len(f.Records) != 1 || f.Revision == "" || !reflect.DeepEqual(f.Records[0], fx.Record) {
		t.Fatal(f, e)
	}
	if _, _, _, e = nativeTodoStorageApply(ctx, fx); e == nil {
		t.Fatal("old add reused")
	}
	original := f.Records[0]
	closedFx := fx
	closedFx.Base = base
	closedFx.Action = "complete"
	closedFx.Record = original
	closedFx.ValidUntil = time.Now().Add(5 * time.Minute)
	runChild(closedFx)
	cold, newBase, absent, e := readNativeTodoFile(fx.State, fx.Seed)
	if e != nil || absent || newBase == base || len(cold.Records) != 1 || cold.Revision == f.Revision || cold.Records[0].Closed == nil {
		t.Fatal(cold, e)
	}
	want := original
	want.Closed = cold.Records[0].Closed
	if !reflect.DeepEqual(want, cold.Records[0]) || want.Closed.Before(original.Created) {
		t.Fatal("completion changed unrelated fields")
	}
	if _, _, _, e = nativeTodoStorageApply(ctx, closedFx); e == nil {
		t.Fatal("complete replay")
	}
}

func TestNativeTodoStorageContention(t *testing.T) {
	for _, mode := range []string{"same-id", "different-id", "complete"} {
		t.Run(mode, func(t *testing.T) {
			fx := nativeTodoStorageSetup(t)
			if mode == "complete" {
				_, r, base, e := nativeTodoStorageApply(t.Context(), fx)
				if e != nil {
					t.Fatal(e)
				}
				fx.Action = "complete"
				fx.Record = r
				fx.Base = base
				fx.ValidUntil = time.Now().Add(5 * time.Minute)
			}
			start := make(chan struct{})
			result := make(chan error, 12)
			for i := range 12 {
				f := fx
				if mode == "different-id" {
					f.Record.ID = domain.NewID("item")
					f.Record.Text += string(rune('甲' + i))
				}
				go func() { <-start; _, _, _, e := nativeTodoStorageApply(t.Context(), f); result <- e }()
			}
			close(start)
			wins := 0
			for range 12 {
				if <-result == nil {
					wins++
				}
			}
			f, base, absent, e := readNativeTodoFile(fx.State, fx.Seed)
			if wins != 1 || e != nil || absent || base == fx.Base || len(f.Records) != 1 || (f.Records[0].Closed != nil) != (mode == "complete") {
				t.Fatal(wins, f, e)
			}
		})
	}
}

func TestNativeTodoStorageIsolationAndCLI(t *testing.T) {
	fx := nativeTodoStorageSetup(t)
	// Existing organizer calendar and memory are visible to their own scope only.
	org, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	c := PersonalScope{StateDir: fx.State, Agent: org, Category: contract.CapabilityCalendar}
	now := time.Now()
	until := now.Add(time.Hour)
	_, e = c.Add(PersonalEntry{Text: "独立日程", At: &now, Until: &until}, 0)
	if e != nil {
		t.Fatal(e)
	}
	mem := PersonalScope{StateDir: fx.State, Agent: org, Category: contract.CapabilityMemory}
	_, e = mem.Add(PersonalEntry{Kind: "intent", Text: "独立记忆"}, time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	path, _ := assistantRoot(fx.State)
	_, cs, e := c.locate()
	if e != nil {
		t.Fatal(e)
	}
	_, ms, e := mem.locate()
	if e != nil {
		t.Fatal(e)
	}
	calPath, memPath := filepath.Join(path, cs.name()), filepath.Join(path, ms.name())
	calBytes, e := os.ReadFile(calPath)
	if e != nil {
		t.Fatal(e)
	}
	memBytes, e := os.ReadFile(memPath)
	if e != nil {
		t.Fatal(e)
	}
	// The old CLI lock exists even when its todo partition has not been created.
	lease, e := lock.Acquire(filepath.Join(path, fx.Seed.name()+".lock"))
	if e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = nativeTodoStorageApply(t.Context(), fx); e == nil {
		t.Fatal("old CLI lock bypassed")
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	_, r, base, e := nativeTodoStorageApply(t.Context(), fx)
	if e != nil {
		t.Fatal(e)
	}
	// A second native append retains original and uses a different candidate.
	second := fx
	second.Base = base
	second.Record.ID = domain.NewID("item")
	second.Record.Text = "第二项"
	_, _, base, e = nativeTodoStorageApply(t.Context(), second)
	if e != nil {
		t.Fatal(e)
	}
	cli := PersonalScope{StateDir: fx.State, Agent: org, Category: contract.CapabilityTodo}
	rows, e := cli.All()
	if e != nil || len(rows) != 2 {
		t.Fatal(rows, e)
	}
	done := fx
	done.Action = "complete"
	done.Base = base
	done.Record = r
	done.ValidUntil = time.Now().Add(5 * time.Minute)
	_, closed, after, e := nativeTodoStorageApply(t.Context(), done)
	if e != nil {
		t.Fatal(e)
	}
	f, actual, _, e := readNativeTodoFile(fx.State, fx.Seed)
	if e != nil || actual != after || len(f.Records) != 2 || !reflect.DeepEqual(f.Records[0], closed) || !reflect.DeepEqual(f.Records[1], rows[1]) {
		t.Fatal(f, e)
	}
	if visible, e := cli.List(false); e != nil || len(visible) != 1 || visible[0].ID != rows[1].ID {
		t.Fatal(visible, e)
	}
	// Deleting the native row through the historical CLI cannot resurrect the
	// original native CAS token, because that write uses a persistent revision.
	if _, e = cli.Close(r.ID, true); e != nil {
		t.Fatal(e)
	}
	_, actual, _, e = readNativeTodoFile(fx.State, fx.Seed)
	if e != nil || actual == fx.Base {
		t.Fatal("original base resurfaced", e)
	}
	got, e := os.ReadFile(calPath)
	if e != nil || !reflect.DeepEqual(got, calBytes) {
		t.Fatal("calendar changed")
	}
	got, e = os.ReadFile(memPath)
	if e != nil || !reflect.DeepEqual(got, memBytes) {
		t.Fatal("memory changed")
	}
}

func TestNativeTodoStorageRejectsWithoutWrite(t *testing.T) {
	for _, mode := range []string{"wrong-base", "wrong-seed", "wrong-category", "closed", "forged-time", "expired", "invalid-id", "bad-text", "missing-complete", "duplicate", "foreign-complete", "corrupt", "missing-lock"} {
		t.Run(mode, func(t *testing.T) {
			fx := nativeTodoStorageSetup(t)
			var expected []byte
			switch mode {
			case "wrong-base":
				fx.Base = "bad"
			case "wrong-seed":
				_, seed := nativePersonalStorageSeed(t, fx.State, "organizer")
				fx.Seed = seed
			case "wrong-category":
				fx.Record.Category = contract.CapabilityMemory
			case "closed":
				now := fx.Record.Created
				fx.Record.Closed = &now
			case "forged-time":
				fx.ValidUntil = fx.Record.Created.Add(time.Hour)
			case "expired":
				fx.Record.Created = fx.Record.Created.Add(-10 * time.Minute)
				fx.ValidUntil = fx.Record.Created.Add(5 * time.Minute)
			case "invalid-id":
				fx.Record.ID = "bad"
			case "bad-text":
				fx.Record.Text = "bad\ntext"
			case "missing-complete":
				fx.Action = "complete"
			case "duplicate", "foreign-complete", "corrupt", "missing-lock":
				f, r, base, e := nativeTodoStorageApply(t.Context(), fx)
				if e != nil {
					t.Fatal(e)
				}
				_ = f
				fx.Base = base
				path, _ := assistantRoot(fx.State)
				p := filepath.Join(path, fx.Seed.name())
				switch mode {
				case "duplicate":
					fx.Record.ID = domain.NewID("item")
				case "foreign-complete":
					fx.Action = "complete"
					fx.Record = r
					fx.Record.Text += " forged"
				case "corrupt":
					if e = os.WriteFile(p, []byte("{"), 0600); e != nil {
						t.Fatal(e)
					}
				case "missing-lock":
					if e = os.Remove(p + ".lock"); e != nil {
						t.Fatal(e)
					}
					fx.Action = "complete"
					fx.Record = r
				}
				expected, e = os.ReadFile(p)
				if e != nil {
					t.Fatal(e)
				}
			}
			if _, _, _, e := nativeTodoStorageApply(t.Context(), fx); e == nil {
				t.Fatal("invalid write")
			}
			if expected == nil {
				if _, e := os.Lstat(fx.State); !os.IsNotExist(e) {
					t.Fatal("rejected action created root", e)
				}
			}
			if expected != nil {
				path, _ := assistantRoot(fx.State)
				got, e := os.ReadFile(filepath.Join(path, fx.Seed.name()))
				if e != nil || !reflect.DeepEqual(got, expected) {
					t.Fatal("rejected change rewrote file", e)
				}
			}
		})
	}
}

func TestNativeTodoStorageQuota(t *testing.T) {
	fx := nativeTodoStorageSetup(t)
	org, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	scope := PersonalScope{StateDir: fx.State, Agent: org, Category: contract.CapabilityTodo}
	_, e = scope.update(func(_ []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) {
		rows := make([]PersonalRecord, 0, personal.MaxRecords)
		for range personal.MaxRecords {
			r := fx.Record
			r.ID = domain.NewID("item")
			rows = append(rows, r)
		}
		return rows, rows[0], nil
	})
	if e != nil {
		t.Fatal(e)
	}
	_, base, _, e := readNativeTodoFile(fx.State, fx.Seed)
	if e != nil {
		t.Fatal(e)
	}
	fx.Base = base
	fx.Record.Text = "超过上限"
	if _, _, _, e = nativeTodoStorageApply(t.Context(), fx); e == nil {
		t.Fatal("quota exceeded")
	}
}

func TestNativeTodoStorageLegacyMetadataCompletion(t *testing.T) {
	fx := nativeTodoStorageSetup(t)
	org, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	scope := PersonalScope{StateDir: fx.State, Agent: org, Category: contract.CapabilityTodo}
	r, e := scope.Add(PersonalEntry{Text: "旧\t待办"}, 0)
	if e != nil {
		t.Fatal(e)
	}
	_, base, _, e := readNativeTodoFile(fx.State, fx.Seed)
	if e != nil {
		t.Fatal(e)
	}
	fx.Base = base
	// The same legacy text must still be rejected as newly authored content.
	fx.Record.Text = r.Text
	if _, _, _, e = nativeTodoStorageApply(t.Context(), fx); e == nil {
		t.Fatal("unsafe text accepted for a new todo")
	}
	fx.Record = r
	fx.Action = "complete"
	fx.ValidUntil = time.Now().Add(5 * time.Minute)
	_, closed, _, e := nativeTodoStorageApply(t.Context(), fx)
	if e != nil || closed.Closed == nil {
		t.Fatal("valid opaque legacy todo cannot complete", e)
	}
	r.Closed = closed.Closed
	if !reflect.DeepEqual(r, closed) {
		t.Fatal("legacy record content changed")
	}
}
