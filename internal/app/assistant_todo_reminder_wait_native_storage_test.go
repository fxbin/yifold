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
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type nativeTodoReminderWaitStorageFixture struct {
	State string
	Grant nativeTodoReminderWaitGrant
}

func nativeTodoReminderWaitStorageSetup(t *testing.T) nativeTodoReminderWaitStorageFixture {
	t.Helper()
	f := nativeTodoReminderStorageSetup(t)
	c, e := f.register(t.Context())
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
	rootDigest, e := nativeTodoReminderWaitRootDigest(canonical)
	if e != nil {
		t.Fatal(e)
	}
	cd, e := nativeTodoReminderWaitCheckpointDigest(c)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	g := nativeTodoReminderWaitGrant{WaitID: domain.NewID("wait"), MandateID: c.MandateID, RecordID: c.RecordID, ReminderID: c.ReminderID, RootDigest: rootDigest, CheckpointDigest: cd, Revision: c.Revision, DurationMinutes: 30, DueAt: c.DueAt, MandateUntil: c.Until, CreatedAt: now, Until: now.Add(30 * time.Minute), ValidUntil: now.Add(5 * time.Minute)}
	g.ReviewDigest, e = nativeTodoReminderWaitReviewDigest(g)
	if e != nil || !nativeTodoReminderWaitGrantValid(g, false) {
		t.Fatal("fixture invalid", g, e)
	}
	return nativeTodoReminderWaitStorageFixture{f.State, g}
}
func (f nativeTodoReminderWaitStorageFixture) reserve(ctx context.Context) (*nativeTodoReminderWaitHandle, error) {
	return reserveNativeTodoReminderWait(ctx, f.State, f.Grant, time.Now)
}
func (f nativeTodoReminderWaitStorageFixture) cold(ctx context.Context) (nativeTodoReminderWaitGrant, *nativeTodoReminderWaitIntent, *nativeTodoReminderWaitFinal, bool, error) {
	return readNativeTodoReminderWait(ctx, f.State, f.Grant.WaitID)
}
func (f nativeTodoReminderWaitStorageFixture) path(t *testing.T) string {
	t.Helper()
	p, e := assistantRoot(f.State)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func (f nativeTodoReminderWaitStorageFixture) fresh(t *testing.T) nativeTodoReminderWaitStorageFixture {
	t.Helper()
	f.Grant.WaitID = domain.NewID("wait")
	var e error
	f.Grant.ReviewDigest, e = nativeTodoReminderWaitReviewDigest(f.Grant)
	if e != nil {
		t.Fatal(e)
	}
	return f
}
func nativeTodoReminderWaitStorageStop(h *nativeTodoReminderWaitHandle) error {
	return h.Finish(nativeTodoReminderWaitFinal{WaitID: h.grant.WaitID, ReviewDigest: h.grant.ReviewDigest, EndedAt: time.Now().UTC(), Reason: "stopped"})
}
func TestNativeTodoReminderWaitStorageStopFreshAndGlobal(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	path := f.path(t)
	names, e := os.ReadDir(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, _, found, e := f.cold(t.Context()); e != nil || found {
		t.Fatal(found, e)
	}
	if e = nativeTodoReminderWaitCheckAvailable(t.Context(), f.State, f.Grant.MandateID, f.Grant.Revision); e != nil {
		t.Fatal(e)
	}
	same, e := os.ReadDir(path)
	if e != nil || len(same) != len(names) {
		t.Fatal("preview created files", e)
	}
	before, e := os.ReadFile(filepath.Join(path, nativeTodoReminderName(f.Grant.MandateID)))
	if e != nil {
		t.Fatal(e)
	}
	h, e := f.reserve(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	if h.Verify() != nil || h.grant.StartedAt.IsZero() {
		t.Fatal("grant verify")
	}
	if _, e = f.reserve(t.Context()); e == nil {
		t.Fatal("same live grant replay")
	}
	fresh := f.fresh(t)
	if _, e = fresh.reserve(t.Context()); e == nil {
		t.Fatal("other simultaneous owner")
	}
	// Waiting does not hold the original checkpoint lock or mutate it.
	lp := filepath.Join(path, nativeTodoReminderName(f.Grant.MandateID)+".lock")
	lease, e := lock.Acquire(lp)
	if e != nil {
		t.Fatal("waiting held original lock", e)
	}
	lease.Release()
	if e = nativeTodoReminderWaitStorageStop(h); e != nil {
		t.Fatal(e)
	}
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = f.reserve(t.Context()); e == nil {
		t.Fatal("stopped grant replay")
	}
	g, i, end, found, e := f.cold(t.Context())
	if e != nil || !found || i != nil || end == nil || end.CheckAttempted || end.Reason != "stopped" || g.WaitID != f.Grant.WaitID {
		t.Fatal(g, i, end, found, e)
	}
	after, e := os.ReadFile(filepath.Join(path, nativeTodoReminderName(f.Grant.MandateID)))
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("stop mutated original authorization", e)
	}
	h2, e := fresh.reserve(t.Context())
	if e != nil {
		t.Fatal("fresh grant same rev", e)
	}
	if e = h2.ClaimCheck(time.Now); e != nil {
		t.Fatal(e)
	}
	if e = h2.VerifyAgainst(h2.root, h2.canonical); e != nil {
		t.Fatal(e)
	}
	if e = h2.ClaimCheck(time.Now); e == nil {
		t.Fatal("same check intent duplicated")
	}
	if e = nativeTodoReminderWaitStorageStop(h2); e == nil {
		t.Fatal("attempt falsely stopped/no attempt")
	}
	if e = h2.Close(); e != nil {
		t.Fatal(e)
	}
	if e = nativeTodoReminderWaitCheckAvailable(t.Context(), f.State, f.Grant.MandateID, f.Grant.Revision); e == nil {
		t.Fatal("global slot reusable")
	}
	if _, e = f.fresh(t).reserve(t.Context()); e == nil {
		t.Fatal("unknown attempted same rev new wait")
	}
	_, i, end, found, e = fresh.cold(t.Context())
	if e != nil || !found || i == nil || end != nil || i.WaitID != fresh.Grant.WaitID {
		t.Fatal(i, end, found, e)
	}
	// A later explicit attempt must not be attributed to the earlier stopped grant.
	_, i, end, found, e = f.cold(t.Context())
	if e != nil || !found || i != nil || end == nil || end.Reason != "stopped" {
		t.Fatal(i, end, found, e)
	}
}
func TestNativeTodoReminderWaitStorageTerminal(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	h, e := f.reserve(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	if e = h.ClaimCheck(time.Now); e != nil {
		t.Fatal(e)
	}
	c, found, e := readNativeTodoReminder(t.Context(), f.State, h.grant.MandateID)
	if e != nil || !found {
		t.Fatal(c, found, e)
	}
	fake := nativeTodoReminderStorageNext(c, "invalidated")
	result := nativeTodoReminderView(fake, time.Now().UTC())
	final := nativeTodoReminderWaitFinal{WaitID: h.grant.WaitID, ReviewDigest: h.grant.ReviewDigest, EndedAt: time.Now().UTC(), Reason: "invalidated", CheckAttempted: true, Result: &result}
	if e = h.Finish(final); e == nil {
		t.Fatal("unexecuted result accepted")
	}
	actual, e := withNativeTodoReminderMutation(t.Context(), f.State, c.MandateID, c.Revision, time.Now, nativeTodoReminderStorageControl("invalidated"))
	if e != nil {
		t.Fatal(e)
	}
	result = nativeTodoReminderView(actual, time.Now().UTC())
	final.Result = &result
	final.EndedAt = time.Now().UTC()
	if e = h.Finish(final); e != nil {
		t.Fatal(e)
	}
	if e = h.Finish(final); e == nil {
		t.Fatal("terminal repeated")
	}
	_, i, end, found, e := f.cold(t.Context())
	if e != nil || !found || i == nil || end == nil || !reflect.DeepEqual(*end, final) {
		t.Fatal(i, end, found, e)
	}
}
func TestNativeTodoReminderWaitStorageOwnerContention(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	start := make(chan struct{})
	res := make(chan *nativeTodoReminderWaitHandle, 12)
	grants := make([]nativeTodoReminderWaitStorageFixture, 12)
	for i := range grants {
		grants[i] = f.fresh(t)
	}
	for _, g := range grants {
		go func() { <-start; h, _ := g.reserve(t.Context()); res <- h }()
	}
	close(start)
	wins := 0
	for range grants {
		if h := <-res; h != nil {
			wins++
			defer h.Close()
		}
	}
	if wins != 1 {
		t.Fatal("exclusive owner winners", wins)
	}
}
func TestNativeTodoReminderWaitStorageMalformedAndPinning(t *testing.T) {
	for _, mode := range []string{"partial-start", "bad-start", "start-fifo", "start-replaced", "owner-replaced", "child-replaced", "root-replaced", "bad-global", "global-fifo", "global-replaced", "final-bad"} {
		t.Run(mode, func(t *testing.T) {
			if runtime.GOOS == "windows" && (mode == "start-fifo" || mode == "global-fifo") {
				t.Skip("Unix FIFO fixture")
			}
			f := nativeTodoReminderWaitStorageSetup(t)
			path := f.path(t)
			name := nativeTodoReminderWaitDirectory(f.Grant.WaitID)
			child := filepath.Join(path, name)
			global := filepath.Join(path, nativeTodoReminderWaitCheckName(f.Grant.MandateID, f.Grant.Revision))
			if mode == "partial-start" {
				if e := os.Mkdir(child, 0700); e != nil {
					t.Fatal(e)
				}
				if _, _, _, found, e := f.cold(t.Context()); !found || e == nil {
					t.Fatal(found, e)
				}
				if _, e := f.reserve(t.Context()); e == nil {
					t.Fatal("partial reclaimed")
				}
				return
			}
			if mode == "bad-global" || mode == "global-fifo" {
				var e error
				if mode == "bad-global" {
					e = os.WriteFile(global, []byte("bad"), 0600)
				} else {
					e = exec.Command("mkfifo", "-m", "600", global).Run()
				}
				if e != nil {
					t.Fatal(e)
				}
				if e = nativeTodoReminderWaitCheckAvailable(t.Context(), f.State, f.Grant.MandateID, f.Grant.Revision); e == nil {
					t.Fatal("malformed available")
				}
				if _, e = f.reserve(t.Context()); e == nil {
					t.Fatal("bad global grant accepted")
				}
				return
			}
			h, e := f.reserve(t.Context())
			if e != nil {
				t.Fatal(e)
			}
			defer h.Close()
			switch mode {
			case "bad-start":
				e = os.WriteFile(filepath.Join(child, "start.json"), []byte("bad"), 0600)
			case "start-fifo":
				p := filepath.Join(child, "start.json")
				if e = os.Remove(p); e == nil {
					e = exec.Command("mkfifo", "-m", "600", p).Run()
				}
			case "start-replaced":
				raw, e := os.ReadFile(filepath.Join(child, "start.json"))
				if e != nil {
					t.Fatal(e)
				}
				if e = writeAssistantData(h.dir, "start.json", raw); e != nil {
					t.Fatal(e)
				}
			case "owner-replaced":
				p := filepath.Join(path, nativeTodoReminderWaitOwnerName(f.Grant.MandateID))
				if e = os.Rename(p, p+".saved"); e == nil {
					e = os.WriteFile(p, nil, 0600)
				}
			case "child-replaced":
				if e = os.Rename(child, child+".saved"); e == nil {
					e = os.Mkdir(child, 0700)
				}
			case "root-replaced":
				if e = os.Rename(path, path+".saved"); e == nil {
					e = os.Mkdir(path, 0700)
				}
			case "global-replaced":
				if e = h.ClaimCheck(time.Now); e != nil {
					t.Fatal(e)
				}
				raw, e := os.ReadFile(global)
				if e != nil {
					t.Fatal(e)
				}
				if e = writeAssistantData(h.root, filepath.Base(global), raw); e != nil {
					t.Fatal(e)
				}
			case "final-bad":
				e = os.WriteFile(filepath.Join(child, "final.json"), []byte("bad"), 0600)
			}
			if e != nil {
				t.Fatal(e)
			}
			if e = h.Verify(); e == nil {
				t.Fatal("changed pinned identity accepted")
			}
			if e = h.ClaimCheck(time.Now); e == nil {
				t.Fatal("changed grant dispatched")
			}
			if e = nativeTodoReminderWaitStorageStop(h); e == nil {
				t.Fatal("changed grant falsely finalized")
			}
			switch mode {
			case "bad-start", "start-fifo", "child-replaced", "final-bad":
				if _, _, _, found, e := f.cold(t.Context()); !found || e == nil {
					t.Fatal("malformed cold", found, e)
				}
			}
		})
	}
}
func TestNativeTodoReminderWaitStorageOriginalChange(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	h, e := f.reserve(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	if _, e = withNativeTodoReminderMutation(t.Context(), f.State, f.Grant.MandateID, f.Grant.Revision, time.Now, nativeTodoReminderStorageControl("paused")); e != nil {
		t.Fatal(e)
	}
	if e = h.ClaimCheck(time.Now); e == nil {
		t.Fatal("old revision check allowed")
	}
	if e = nativeTodoReminderWaitCheckAvailable(t.Context(), f.State, f.Grant.MandateID, f.Grant.Revision); e != nil {
		t.Fatal("stale grant consumed check", e)
	}
	final := nativeTodoReminderWaitFinal{WaitID: h.grant.WaitID, ReviewDigest: h.grant.ReviewDigest, EndedAt: time.Now().UTC(), Reason: "mandate_changed"}
	if e = h.Finish(final); e != nil {
		t.Fatal(e)
	}
	if _, e = f.fresh(t).reserve(t.Context()); e == nil {
		t.Fatal("stale new grant")
	}
}
func TestNativeTodoReminderWaitStorageProcessExit(t *testing.T) {
	const key = "YIFOLD_NATIVE_TODO_REMINDER_WAIT_STORAGE_CHILD"
	type childFixture struct {
		F     nativeTodoReminderWaitStorageFixture
		Claim bool
	}
	if raw := os.Getenv(key); raw != "" {
		var c childFixture
		if json.Unmarshal([]byte(raw), &c) != nil {
			os.Exit(85)
		}
		h, e := c.F.reserve(context.Background())
		if e != nil || h.Verify() != nil {
			os.Exit(86)
		}
		if c.Claim && h.ClaimCheck(time.Now) != nil {
			os.Exit(87)
		}
		os.Exit(79)
	}
	for _, claim := range []bool{false, true} {
		name := "grant-only"
		if claim {
			name = "intent"
		}
		t.Run(name, func(t *testing.T) {
			f := nativeTodoReminderWaitStorageSetup(t)
			raw, e := json.Marshal(childFixture{f, claim})
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeTodoReminderWaitStorageProcessExit$")
			cmd.Env = append(os.Environ(), key+"="+string(raw))
			out, e := cmd.CombinedOutput()
			var ex *exec.ExitError
			if !errors.As(e, &ex) || ex.ExitCode() != 79 {
				t.Fatal(e, string(out))
			}
			g, i, end, found, e := f.cold(t.Context())
			if e != nil || !found || g.StartedAt.IsZero() || end != nil || (i != nil) != claim {
				t.Fatal(g, i, end, found, e)
			}
			if _, e = f.reserve(t.Context()); e == nil {
				t.Fatal("crashed old grant replay")
			}
			fresh := f.fresh(t)
			h, e := fresh.reserve(t.Context())
			if (e == nil) == claim {
				t.Fatal("fresh grant availability diverged", claim, e)
			}
			if h != nil {
				defer h.Close()
			}
		})
	}
}

func TestNativeTodoReminderWaitStorageAbsoluteWindowAndBorrowedRoot(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	path := f.path(t)
	// A forged expired preview must not create a receipt or owner.
	if _, e := reserveNativeTodoReminderWait(t.Context(), f.State, f.Grant, func() time.Time { return f.Grant.ValidUntil }); e == nil {
		t.Fatal("confirmation at deadline")
	}
	if _, e := os.Lstat(filepath.Join(path, nativeTodoReminderWaitOwnerName(f.Grant.MandateID))); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("expired grant owner created", e)
	}
	h, e := f.reserve(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	if e = h.ClaimCheck(func() time.Time { return h.grant.Until }); e == nil {
		t.Fatal("check at expired deadline")
	}
	if e = h.ClaimCheck(func() time.Time { return h.grant.CreatedAt.Add(-time.Second) }); e == nil {
		t.Fatal("clock regression accepted")
	}
	if e = nativeTodoReminderWaitCheckAvailable(t.Context(), f.State, f.Grant.MandateID, f.Grant.Revision); e != nil {
		t.Fatal("invalid time consumed check slot", e)
	}
	if e = h.ClaimCheck(time.Now); e != nil {
		t.Fatal(e)
	}
	other, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	if e = h.VerifyAgainst(other, h.canonical); e == nil {
		t.Fatal("different actual root accepted")
	}
	if e = h.VerifyAgainst(h.root, h.canonical+".other"); e == nil {
		t.Fatal("different canonical root accepted")
	}
	if e = h.VerifyAgainst(h.root, h.canonical); e != nil {
		t.Fatal(e)
	}
}
