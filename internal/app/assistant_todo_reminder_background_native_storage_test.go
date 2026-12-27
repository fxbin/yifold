//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func backgroundStorageNeed(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func backgroundStorageProof(t *testing.T, g nativeTodoReminderWaitGrant) string {
	t.Helper()
	p, e := nativeTodoReminderBackgroundReviewDigest(g)
	if e != nil || p == g.ReviewDigest {
		t.Fatal("outer proof unavailable", e)
	}
	return p
}
func backgroundStorageReserve(t *testing.T, f nativeTodoReminderWaitStorageFixture) nativeTodoReminderBackgroundLaunch {
	t.Helper()
	p := backgroundStorageProof(t, f.Grant)
	l, e := reserveNativeTodoReminderBackgroundLaunch(t.Context(), f.State, f.Grant, p, time.Now)
	if e != nil || l.ReviewDigest != p || !reflect.DeepEqual(l.Grant, f.Grant) || !nativeTodoReminderBackgroundLaunchValid(l) {
		t.Fatal("launch", e)
	}
	return l
}
func backgroundStorageConsume(t *testing.T, f nativeTodoReminderWaitStorageFixture, l nativeTodoReminderBackgroundLaunch) *nativeTodoReminderBackgroundLaunchHandle {
	t.Helper()
	g := f.Grant
	h, e := consumeNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, g.WaitID, l.ReviewDigest, l.LaunchDigest, time.Now)
	if e != nil || h == nil || !reflect.DeepEqual(h.launch, l) {
		t.Fatal("consume", e)
	}
	return h
}
func backgroundStorageCold(t *testing.T, f nativeTodoReminderWaitStorageFixture, l nativeTodoReminderBackgroundLaunch, consumed bool) {
	t.Helper()
	g := f.Grant
	got, found, used, e := readNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, g.WaitID)
	if e != nil || !found || used != consumed || !reflect.DeepEqual(got, l) {
		t.Fatal("cold durable fact", found, used, e)
	}
}
func backgroundStorageRefuseLaunch(t *testing.T, f nativeTodoReminderWaitStorageFixture) {
	t.Helper()
	if l, e := reserveNativeTodoReminderBackgroundLaunch(t.Context(), f.State, f.Grant, backgroundStorageProof(t, f.Grant), time.Now); e == nil || l.LaunchDigest != "" {
		t.Fatal("background repeated")
	}
}
func backgroundStorageRefuseForeground(t *testing.T, f nativeTodoReminderWaitStorageFixture) {
	t.Helper()
	if e := nativeTodoReminderWaitCheckAvailable(t.Context(), f.State, f.Grant.MandateID, f.Grant.Revision); e == nil {
		t.Fatal("foreground preview reopened consumed background revision")
	}
	if h, e := f.reserve(t.Context()); e == nil || h != nil {
		if h != nil {
			_ = h.Close()
		}
		t.Fatal("foreground reserve bypassed background slot")
	}
}

func TestNativeTodoReminderBackgroundStorageExclusiveLaunchConsumeAndOldCheck(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	g := f.Grant
	path := f.path(t)
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	if _, found, consumed, e := readNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, g.WaitID); e != nil || found || consumed {
		t.Fatal(found, consumed, e)
	}
	nativePersonalDayJourneyNoWrite(t, f.State, before)
	l := backgroundStorageReserve(t, f)
	after := todoReminderHistoryAcceptanceTree(t, f.State)
	name, e := filepath.Rel(f.State, filepath.Join(path, nativeTodoReminderBackgroundLaunchName(g.MandateID, g.Revision)))
	backgroundStorageNeed(t, e)
	if before[name] != "" || after[name] == "" {
		t.Fatal("launch claim absent")
	}
	delete(after, name)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("parent launch touched original state/owner/old wait")
	}
	frozen := todoReminderHistoryAcceptanceTree(t, f.State)
	backgroundStorageCold(t, f, l, false)
	backgroundStorageRefuseLaunch(t, f)
	backgroundStorageRefuseLaunch(t, f.fresh(t))
	backgroundStorageRefuseForeground(t, f)
	backgroundStorageRefuseForeground(t, f.fresh(t))
	for _, bad := range []struct {
		id, wait, proof, digest string
		rev                     uint64
	}{
		{g.MandateID, g.WaitID, g.ReviewDigest, l.LaunchDigest, g.Revision},
		{g.MandateID, g.WaitID, l.ReviewDigest, "sha256:" + strings.Repeat("f", 64), g.Revision},
		{g.MandateID, f.fresh(t).Grant.WaitID, l.ReviewDigest, l.LaunchDigest, g.Revision},
		{g.MandateID, g.WaitID, l.ReviewDigest, l.LaunchDigest, g.Revision + 1},
	} {
		if h, e := consumeNativeTodoReminderBackgroundLaunch(t.Context(), f.State, bad.id, bad.rev, bad.wait, bad.proof, bad.digest, time.Now); e == nil || h != nil {
			t.Fatal("wrong child identity")
		}
	}
	nativePersonalDayJourneyNoWrite(t, f.State, frozen)
	child := backgroundStorageConsume(t, f, l)
	defer child.Close()
	backgroundStorageCold(t, f, l, true)
	if h, e := consumeNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, g.WaitID, l.ReviewDigest, l.LaunchDigest, time.Now); e == nil || h != nil {
		t.Fatal("child repeated")
	}
	backgroundStorageNeed(t, nativeTodoReminderBackgroundWaitCheckAvailable(t.Context(), f.State, g.MandateID, g.Revision, child))
	h, e := reserveNativeTodoReminderBackgroundWait(t.Context(), f.State, g, time.Now, child)
	backgroundStorageNeed(t, e)
	defer h.Close()
	normal := h.grant
	normal.StartedAt = time.Time{}
	if !reflect.DeepEqual(normal, g) {
		t.Fatal("inner original B30 grant changed")
	}
	is, e := nativeTodoReminderWaitIsBackground(t.Context(), f.State, h.grant)
	if e != nil || !is {
		t.Fatal("background inner proof not classified", is, e)
	}
	backgroundStorageNeed(t, h.ClaimCheck(time.Now))
	if e = h.ClaimCheck(time.Now); e == nil {
		t.Fatal("same original check intent reused")
	}
	result, e := (Service{}).checkNativeTodoReminderGuarded(t.Context(), f.State, NativeTodoReminderCheckRequest{MandateID: g.MandateID, Revision: g.Revision, AllowLocalReminder: true}, time.Now, h.VerifyAgainst)
	if e != nil || result.State != "created" || result.Revision != g.Revision+2 || result.ReminderID != g.ReminderID {
		t.Fatal(result, e)
	}
	final := nativeTodoReminderWaitFinal{WaitID: g.WaitID, ReviewDigest: g.ReviewDigest, EndedAt: time.Now().UTC(), Reason: "created", CheckAttempted: true, Result: &result}
	backgroundStorageNeed(t, h.Finish(final))
	backgroundStorageNeed(t, h.Close())
	backgroundStorageNeed(t, child.Close())
	frozen = todoReminderHistoryAcceptanceTree(t, f.State)
	backgroundStorageCold(t, f, l, true)
	inner, intent, terminal, found, e := f.cold(t.Context())
	if e != nil || !found || intent == nil || terminal == nil || !reflect.DeepEqual(*terminal, final) {
		t.Fatal("old B30 actual terminal not settled", found, e)
	}
	is, e = nativeTodoReminderWaitIsBackground(t.Context(), f.State, inner)
	if e != nil || !is {
		t.Fatal("historical background origin lost after mandate rev advanced", is, e)
	}
	backgroundStorageRefuseLaunch(t, f.fresh(t))
	nativePersonalDayJourneyNoWrite(t, f.State, frozen)
	t.Log("one immutable original-revision launch, one child consume, one existing B30 check intent and actual created terminal; old proof not background permission")
}

func TestNativeTodoReminderBackgroundStorageForegroundOwnerAndHistory(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	h, e := f.reserve(t.Context())
	backgroundStorageNeed(t, e)
	fresh := f.fresh(t)
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	backgroundStorageRefuseLaunch(t, fresh)
	nativePersonalDayJourneyNoWrite(t, f.State, before)
	backgroundStorageNeed(t, nativeTodoReminderWaitStorageStop(h))
	backgroundStorageNeed(t, h.Close())
	fg, _, _, found, e := f.cold(t.Context())
	if e != nil || !found {
		t.Fatal(found, e)
	}
	l := backgroundStorageReserve(t, fresh)
	backgroundStorageCold(t, fresh, l, false)
	is, e := nativeTodoReminderWaitIsBackground(t.Context(), f.State, fg)
	if e != nil || is {
		t.Fatal("valid unrelated background slot hid historical foreground", is, e)
	}
	backgroundStorageRefuseForeground(t, f.fresh(t))
}

func TestNativeTodoReminderBackgroundStorageCurrentRevisionAndManualCheck(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	g := f.Grant
	l := backgroundStorageReserve(t, f)
	// Existing manual check remains the user's original explicit authority.
	r, e := (Service{}).CheckNativeTodoReminder(t.Context(), f.State, NativeTodoReminderCheckRequest{MandateID: g.MandateID, Revision: g.Revision, AllowLocalReminder: true})
	if e != nil || r.State != "created" || r.Revision != g.Revision+2 {
		t.Fatal("manual control changed", r, e)
	}
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	if child, e := consumeNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, g.WaitID, l.ReviewDigest, l.LaunchDigest, time.Now); e == nil || child != nil {
		t.Fatal("stale old revision child consumed")
	}
	backgroundStorageCold(t, f, l, false)
	nativePersonalDayJourneyNoWrite(t, f.State, before)
	// A different actual revision's explicit foreground is allowed after
	// original control changes, despite an old immutable background slot.
	other := nativeTodoReminderWaitStorageSetup(t)
	_ = backgroundStorageReserve(t, other)
	paused, e := withNativeTodoReminderMutation(t.Context(), other.State, other.Grant.MandateID, other.Grant.Revision, time.Now, nativeTodoReminderStorageControl("paused"))
	backgroundStorageNeed(t, e)
	resumed, e := withNativeTodoReminderMutation(t.Context(), other.State, paused.MandateID, paused.Revision, time.Now, nativeTodoReminderStorageControl("armed"))
	backgroundStorageNeed(t, e)
	fresh := other.fresh(t)
	fresh.Grant.Revision = resumed.Revision
	fresh.Grant.CheckpointDigest, e = nativeTodoReminderWaitCheckpointDigest(resumed)
	backgroundStorageNeed(t, e)
	fresh.Grant.CreatedAt = time.Now().UTC()
	fresh.Grant.Until = fresh.Grant.CreatedAt.Add(30 * time.Minute)
	fresh.Grant.ValidUntil = fresh.Grant.CreatedAt.Add(5 * time.Minute)
	fresh.Grant.ReviewDigest, e = nativeTodoReminderWaitReviewDigest(fresh.Grant)
	backgroundStorageNeed(t, e)
	h, e := fresh.reserve(t.Context())
	backgroundStorageNeed(t, e)
	defer h.Close()
	backgroundStorageNeed(t, nativeTodoReminderWaitStorageStop(h))
}

func TestNativeTodoReminderBackgroundStorageContention(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	type result struct {
		f nativeTodoReminderWaitStorageFixture
		l nativeTodoReminderBackgroundLaunch
		e error
	}
	start := make(chan struct{})
	out := make(chan result, 12)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		x := f.fresh(t)
		p := backgroundStorageProof(t, x.Grant)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			l, e := reserveNativeTodoReminderBackgroundLaunch(t.Context(), x.State, x.Grant, p, time.Now)
			out <- result{x, l, e}
		}()
	}
	close(start)
	wg.Wait()
	close(out)
	var winner result
	n := 0
	for x := range out {
		if x.e == nil {
			n++
			winner = x
		}
	}
	if n != 1 {
		t.Fatal("different wait IDs launched same rev", n)
	}
	g := winner.f.Grant
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	backgroundStorageCold(t, winner.f, winner.l, false)
	nativePersonalDayJourneyNoWrite(t, f.State, before)
	childStart := make(chan struct{})
	children := make(chan *nativeTodoReminderBackgroundLaunchHandle, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-childStart
			h, _ := consumeNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, g.WaitID, winner.l.ReviewDigest, winner.l.LaunchDigest, time.Now)
			children <- h
		}()
	}
	close(childStart)
	wg.Wait()
	close(children)
	n = 0
	for h := range children {
		if h != nil {
			n++
			backgroundStorageNeed(t, h.Close())
		}
	}
	if n != 1 {
		t.Fatal("duplicate child consume", n)
	}
	backgroundStorageCold(t, winner.f, winner.l, true)
	if _, _, _, found, e := winner.f.cold(t.Context()); e != nil || found {
		t.Fatal("child merely consumed yet old wait invented", found, e)
	}
	t.Log("12 different proof contenders only one durable launch, 12 same child contenders only one consume")
}

func TestNativeTodoReminderBackgroundStorageMalformedAndPhysicalDrift(t *testing.T) {
	for _, mode := range []string{"orphan-consume", "bad-launch", "fifo-launch", "hardlink-launch", "wrong-wait", "root-copy-samebytes", "launch-samebytes-after-consume", "consume-samebytes-after-reserve", "expired-child", "regressed-child", "one-use-failed-reserve"} {
		t.Run(mode, func(t *testing.T) {
			f := nativeTodoReminderWaitStorageSetup(t)
			g := f.Grant
			path := f.path(t)
			launchPath := filepath.Join(path, nativeTodoReminderBackgroundLaunchName(g.MandateID, g.Revision))
			consumePath := filepath.Join(path, nativeTodoReminderBackgroundConsumeName(g.MandateID, g.Revision))
			if mode == "orphan-consume" || mode == "bad-launch" || mode == "fifo-launch" {
				p := launchPath
				if mode == "orphan-consume" {
					p = consumePath
				}
				if mode == "fifo-launch" {
					backgroundStorageNeed(t, syscall.Mkfifo(p, 0600))
				} else {
					backgroundStorageNeed(t, os.WriteFile(p, []byte("{partial"), 0600))
				}
				if _, _, _, e := readNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, g.WaitID); e == nil {
					t.Fatal("malformed slot treated as absent")
				}
				backgroundStorageRefuseLaunch(t, f)
				backgroundStorageRefuseForeground(t, f)
				return
			}
			l := backgroundStorageReserve(t, f)
			switch mode {
			case "hardlink-launch":
				backgroundStorageNeed(t, os.Link(launchPath, filepath.Join(t.TempDir(), "alias")))
			case "wrong-wait":
				if _, _, _, e := readNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, f.fresh(t).Grant.WaitID); e == nil {
					t.Fatal("other wait ID inferred")
				}
				return
			case "root-copy-samebytes":
				old := path + ".old"
				backgroundStorageNeed(t, os.Rename(path, old))
				backgroundStorageNeed(t, os.Mkdir(path, 0700))
				entries, e := os.ReadDir(old)
				backgroundStorageNeed(t, e)
				for _, ent := range entries {
					if ent.IsDir() {
						t.Fatal("fixture unexpected dir")
					}
					raw, e := os.ReadFile(filepath.Join(old, ent.Name()))
					backgroundStorageNeed(t, e)
					backgroundStorageNeed(t, os.WriteFile(filepath.Join(path, ent.Name()), raw, 0600))
				}
			case "expired-child", "regressed-child":
				at := g.ValidUntil
				if mode == "regressed-child" {
					at = l.LaunchedAt.Add(-time.Nanosecond)
				}
				before := todoReminderHistoryAcceptanceTree(t, f.State)
				if h, e := consumeNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, g.WaitID, l.ReviewDigest, l.LaunchDigest, func() time.Time { return at }); e == nil || h != nil {
					t.Fatal("child time not fenced")
				}
				nativePersonalDayJourneyNoWrite(t, f.State, before)
				return
			case "launch-samebytes-after-consume", "consume-samebytes-after-reserve", "one-use-failed-reserve":
				child := backgroundStorageConsume(t, f, l)
				defer child.Close()
				p := launchPath
				if mode == "consume-samebytes-after-reserve" {
					h, e := reserveNativeTodoReminderBackgroundWait(t.Context(), f.State, g, time.Now, child)
					backgroundStorageNeed(t, e)
					defer h.Close()
					p = consumePath
					raw, e := os.ReadFile(p)
					backgroundStorageNeed(t, e)
					backgroundStorageNeed(t, os.Rename(p, p+".old"))
					backgroundStorageNeed(t, os.WriteFile(p, raw, 0600))
					if e = h.ClaimCheck(time.Now); e == nil {
						t.Fatal("background replaced child claim still executed")
					}
					if _, e = os.Lstat(filepath.Join(path, nativeTodoReminderWaitCheckName(g.MandateID, g.Revision))); !errors.Is(e, os.ErrNotExist) {
						t.Fatal("check slot created", e)
					}
					return
				}
				if mode == "one-use-failed-reserve" {
					ctx, cancel := context.WithCancel(t.Context())
					cancel()
					if h, e := reserveNativeTodoReminderBackgroundWait(ctx, f.State, g, time.Now, child); e == nil || h != nil {
						t.Fatal("cancelled reserve")
					}
					if h, e := reserveNativeTodoReminderBackgroundWait(t.Context(), f.State, g, time.Now, child); e == nil || h != nil {
						t.Fatal("consumed handle retried")
					}
					return
				}
				raw, e := os.ReadFile(p)
				backgroundStorageNeed(t, e)
				backgroundStorageNeed(t, os.Rename(p, p+".old"))
				backgroundStorageNeed(t, os.WriteFile(p, raw, 0600))
				if h, e := reserveNativeTodoReminderBackgroundWait(t.Context(), f.State, g, time.Now, child); e == nil || h != nil {
					t.Fatal("background replaced launch still reserved")
				}
				return
			}
			before := todoReminderHistoryAcceptanceTree(t, f.State)
			if _, _, _, e := readNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, g.WaitID); e == nil {
				t.Fatal("unsafe original slot treated as known")
			}
			if h, e := consumeNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, g.WaitID, l.ReviewDigest, l.LaunchDigest, time.Now); e == nil || h != nil {
				t.Fatal("unsafe child consume")
			}
			nativePersonalDayJourneyNoWrite(t, f.State, before)
		})
	}
}

func TestNativeTodoReminderBackgroundStorageRealProcessUnknownSlots(t *testing.T) {
	const key = "YIFOLD_BACKGROUND_SLOT_SYNTHETIC_CHILD"
	type payload struct {
		Fixture nativeTodoReminderWaitStorageFixture
		Mode    string
		Launch  nativeTodoReminderBackgroundLaunch
		Proof   string
	}
	if raw := os.Getenv(key); raw != "" {
		var p payload
		if json.Unmarshal([]byte(raw), &p) != nil {
			os.Exit(85)
		}
		g := p.Fixture.Grant
		switch p.Mode {
		case "parent-claim":
			l, e := reserveNativeTodoReminderBackgroundLaunch(context.Background(), p.Fixture.State, g, p.Proof, time.Now)
			if e != nil || l.LaunchDigest == "" {
				os.Exit(86)
			}
		case "child-consume":
			h, e := consumeNativeTodoReminderBackgroundLaunch(context.Background(), p.Fixture.State, g.MandateID, g.Revision, g.WaitID, p.Launch.ReviewDigest, p.Launch.LaunchDigest, time.Now)
			if e != nil || h == nil {
				os.Exit(86)
			}
		default:
			os.Exit(87)
		}
		// True process exit after exact durable claim/consume, before any
		// old B30 owner/start. Never recover it as an available launch.
		os.Exit(79)
	}
	for _, mode := range []string{"parent-claim", "child-consume"} {
		t.Run(mode, func(t *testing.T) {
			f := nativeTodoReminderWaitStorageSetup(t)
			g := f.Grant
			p := payload{Fixture: f, Mode: mode, Proof: backgroundStorageProof(t, g)}
			if mode == "child-consume" {
				p.Launch = backgroundStorageReserve(t, f)
			}
			raw, e := json.Marshal(p)
			backgroundStorageNeed(t, e)
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNativeTodoReminderBackgroundStorageRealProcessUnknownSlots$")
			cmd.Env = append(os.Environ(), key+"="+string(raw))
			out, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 79 {
				t.Fatal("child actual exit", e, string(out))
			}
			l, found, used, e := readNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, g.WaitID)
			if e != nil || !found || used != (mode == "child-consume") || !nativeTodoReminderBackgroundLaunchValid(l) {
				t.Fatal("cold claim not exact", e, found, used)
			}
			before := todoReminderHistoryAcceptanceTree(t, f.State)
			backgroundStorageRefuseLaunch(t, f.fresh(t))
			backgroundStorageRefuseForeground(t, f.fresh(t))
			if used {
				if h, e := consumeNativeTodoReminderBackgroundLaunch(t.Context(), f.State, g.MandateID, g.Revision, g.WaitID, l.ReviewDigest, l.LaunchDigest, time.Now); e == nil || h != nil {
					t.Fatal("child reconsumed unknown slot")
				}
			}
			if _, _, _, found, e := f.cold(t.Context()); e != nil || found {
				t.Fatal("no old wait created", e, found)
			}
			nativePersonalDayJourneyNoWrite(t, f.State, before)
			t.Log("actual exit79 after", mode, "no old wait created and same revision not reopenable")
		})
	}
}
