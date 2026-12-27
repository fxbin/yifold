//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
)

func backgroundHistoryMust(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func backgroundHistoryList(t *testing.T, state, id string) ([]nativeTodoReminderBackgroundLaunch, string, []string) {
	t.Helper()
	rows, coverage, gaps, e := listNativeTodoReminderBackgroundWaitHistory(t.Context(), state, id)
	backgroundHistoryMust(t, e)
	return rows, coverage, gaps
}
func backgroundHistoryHas(rows []nativeTodoReminderBackgroundLaunch, l nativeTodoReminderBackgroundLaunch) bool {
	return slices.ContainsFunc(rows, func(x nativeTodoReminderBackgroundLaunch) bool { return reflect.DeepEqual(x, l) })
}
func backgroundHistoryActualOther(t *testing.T, state string) nativeTodoReminderBackgroundLaunch {
	t.Helper()
	s := Service{}
	due := time.Now().UTC().Add(-time.Minute)
	todo := nativeTodoReminderTestAdd(t, s, state, "SYNTHETIC_OTHER_BACKGROUND", &due)
	p := nativeTodoReminderTestPreview(t, s, state, todo.ID, time.Now)
	v, e := s.ConfirmNativeTodoReminder(t.Context(), state, nativeTodoReminderTestConfirm(p))
	backgroundHistoryMust(t, e)
	now := time.Now().UTC()
	plan, e := prepareNativeTodoReminderWait(t.Context(), state, NativeTodoReminderWaitRequest{MandateID: v.MandateID, Revision: v.Revision, DurationMinutes: 30}, domain.NewID("wait"), now, now)
	backgroundHistoryMust(t, e)
	return backgroundStorageReserve(t, nativeTodoReminderWaitStorageFixture{State: state, Grant: plan.grant})
}
func backgroundHistoryNextActual(t *testing.T, f nativeTodoReminderWaitStorageFixture) nativeTodoReminderWaitStorageFixture {
	t.Helper()
	paused, e := withNativeTodoReminderMutation(t.Context(), f.State, f.Grant.MandateID, f.Grant.Revision, time.Now, nativeTodoReminderStorageControl("paused"))
	backgroundHistoryMust(t, e)
	resumed, e := withNativeTodoReminderMutation(t.Context(), f.State, paused.MandateID, paused.Revision, time.Now, nativeTodoReminderStorageControl("armed"))
	backgroundHistoryMust(t, e)
	now := time.Now().UTC()
	plan, e := prepareNativeTodoReminderWait(t.Context(), f.State, NativeTodoReminderWaitRequest{MandateID: resumed.MandateID, Revision: resumed.Revision, DurationMinutes: 30}, domain.NewID("wait"), now, now)
	backgroundHistoryMust(t, e)
	return nativeTodoReminderWaitStorageFixture{State: f.State, Grant: plan.grant}
}

// Synthetic canonical *history* rows for bounds/corruption tests only.
// This does not authorize a new wait or claim actual prior execution.
func backgroundHistorySynthetic(t *testing.T, l nativeTodoReminderBackgroundLaunch, rev uint64, waitID string) nativeTodoReminderBackgroundLaunch {
	t.Helper()
	l.Grant.Revision = rev
	l.Grant.WaitID = waitID
	var e error
	l.Grant.ReviewDigest, e = nativeTodoReminderWaitReviewDigest(l.Grant)
	backgroundHistoryMust(t, e)
	l.ReviewDigest, e = nativeTodoReminderBackgroundReviewDigest(l.Grant)
	backgroundHistoryMust(t, e)
	l.LaunchDigest, e = nativeTodoReminderBackgroundLaunchDigest(l)
	backgroundHistoryMust(t, e)
	if !nativeTodoReminderBackgroundLaunchValid(l) {
		t.Fatal("invalid synthetic history")
	}
	return l
}
func backgroundHistoryWrite(t *testing.T, path string, l nativeTodoReminderBackgroundLaunch) {
	t.Helper()
	name := nativeTodoReminderBackgroundLaunchName(l.Grant.MandateID, l.Grant.Revision)
	raw, e := checkpointBytes(name, l)
	backgroundHistoryMust(t, e)
	f, e := os.OpenFile(filepath.Join(path, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	backgroundHistoryMust(t, e)
	_, e = f.Write(raw)
	backgroundHistoryMust(t, e)
	backgroundHistoryMust(t, f.Close())
}

func TestNativeTodoReminderBackgroundHistoryStorageLaunchOnlyAndScope(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent")
	rows, coverage, gaps := backgroundHistoryList(t, missing, domain.NewID("mandate"))
	if len(rows) != 0 || coverage != "complete" || len(gaps) != 0 {
		t.Fatal(rows, coverage, gaps)
	}
	if _, e := os.Lstat(missing); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("absent state created", e)
	}
	f := nativeTodoReminderWaitStorageSetup(t)
	old := backgroundStorageReserve(t, f)
	next := backgroundHistoryNextActual(t, f)
	current := backgroundStorageReserve(t, next)
	child := backgroundStorageConsume(t, next, current)
	backgroundHistoryMust(t, child.Close())
	other := backgroundHistoryActualOther(t, f.State)
	// The older launch has no child consume/inner B30 directory at all.
	// A malformed inner start for later launch is deliberately irrelevant
	// to this locator index, not a claim of successful inner wait.
	path := f.path(t)
	if _, e := os.Lstat(filepath.Join(path, nativeTodoReminderWaitDirectory(f.Grant.WaitID))); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("launch-only fixture not launch-only")
	}
	badInner := filepath.Join(path, nativeTodoReminderWaitDirectory(next.Grant.WaitID))
	backgroundHistoryMust(t, os.Mkdir(badInner, 0700))
	backgroundHistoryMust(t, os.WriteFile(filepath.Join(badInner, "start.json"), []byte("{synthetic malformed inner"), 0600))
	// Other mandate corruption cannot be materialized in selected scope.
	poisonID := domain.NewID("mandate")
	poison := filepath.Join(path, nativeTodoReminderBackgroundLaunchName(poisonID, 1))
	backgroundHistoryMust(t, syscall.Mkfifo(poison, 0600))
	rows, coverage, gaps = backgroundHistoryList(t, f.State, f.Grant.MandateID)
	if coverage != "complete" || len(gaps) != 0 || len(rows) != 2 || !backgroundHistoryHas(rows, old) || !backgroundHistoryHas(rows, current) || backgroundHistoryHas(rows, other) {
		t.Fatal("selected historical exactness", len(rows), coverage, gaps)
	}
	pi, e := os.Lstat(poison)
	if e != nil || pi.Mode()&os.ModeNamedPipe == 0 {
		t.Fatal("unrelated FIFO altered", e)
	}
	backgroundHistoryMust(t, os.Remove(poison))
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	rows, coverage, gaps = backgroundHistoryList(t, f.State, other.Grant.MandateID)
	if coverage != "complete" || len(gaps) != 0 || !reflect.DeepEqual(rows, []nativeTodoReminderBackgroundLaunch{other}) {
		t.Fatal("other selected scope", len(rows), coverage, gaps)
	}
	rows, coverage, gaps = backgroundHistoryList(t, f.State, f.Grant.MandateID)
	if coverage != "complete" || len(gaps) != 0 || len(rows) != 2 || !backgroundHistoryHas(rows, old) || !backgroundHistoryHas(rows, current) {
		t.Fatal("selected advanced revision history disappeared", len(rows), coverage, gaps)
	}
	nativePersonalDayJourneyNoWrite(t, f.State, before)
	t.Log("actual original revision launch-only survives actual later revision and consumed launch, inner corrupt ignored; exact other mandate separate")
}

func TestNativeTodoReminderBackgroundHistoryStorageMalformedAndAliases(t *testing.T) {
	for _, mode := range []string{"bad-launch", "orphan-consume", "bad-consume", "consume-foreign-proof", "symlink-launch", "hardlink-launch", "fifo-launch", "case-launch", "noncanonical-revision", "cross-mandate-body", "duplicate-wait-id"} {
		t.Run(mode, func(t *testing.T) {
			f := nativeTodoReminderWaitStorageSetup(t)
			l := backgroundStorageReserve(t, f)
			path := f.path(t)
			g := l.Grant
			launch := filepath.Join(path, nativeTodoReminderBackgroundLaunchName(g.MandateID, g.Revision))
			consume := filepath.Join(path, nativeTodoReminderBackgroundConsumeName(g.MandateID, g.Revision))
			wantRows := 0
			switch mode {
			case "bad-launch":
				backgroundHistoryMust(t, os.WriteFile(launch, []byte("{bad"), 0600))
			case "orphan-consume":
				h := backgroundStorageConsume(t, f, l)
				backgroundHistoryMust(t, h.Close())
				backgroundHistoryMust(t, os.Remove(launch))
			case "bad-consume":
				backgroundHistoryMust(t, os.WriteFile(consume, []byte("{bad"), 0600))
			case "consume-foreign-proof":
				h := backgroundStorageConsume(t, f, l)
				c := h.consume
				backgroundHistoryMust(t, h.Close())
				c.WaitID = domain.NewID("wait")
				raw, e := checkpointBytes(filepath.Base(consume), c)
				backgroundHistoryMust(t, e)
				backgroundHistoryMust(t, os.WriteFile(consume, raw, 0600))
			case "symlink-launch":
				foreign := filepath.Join(t.TempDir(), "held")
				backgroundHistoryMust(t, os.Rename(launch, foreign))
				backgroundHistoryMust(t, os.Symlink(foreign, launch))
			case "hardlink-launch":
				backgroundHistoryMust(t, os.Link(launch, filepath.Join(t.TempDir(), "alias")))
			case "fifo-launch":
				backgroundHistoryMust(t, os.Remove(launch))
				backgroundHistoryMust(t, syscall.Mkfifo(launch, 0600))
			case "case-launch":
				alias := filepath.Join(path, "Native"+filepath.Base(launch)[6:])
				backgroundHistoryMust(t, os.Rename(launch, alias))
			case "noncanonical-revision":
				backgroundHistoryMust(t, os.Rename(launch, filepath.Join(path, fmt.Sprintf("native-todo-reminder-background-launch-%s-r0%d.json", g.MandateID, g.Revision))))
			case "cross-mandate-body":
				other := backgroundHistoryActualOther(t, f.State)
				raw, e := checkpointBytes(filepath.Base(launch), other)
				backgroundHistoryMust(t, e)
				backgroundHistoryMust(t, os.WriteFile(launch, raw, 0600))
			case "duplicate-wait-id":
				duplicate := backgroundHistorySynthetic(t, l, g.Revision+2, g.WaitID)
				backgroundHistoryWrite(t, path, duplicate)
			}
			if mode == "fifo-launch" {
				rows, cov, gaps := backgroundHistoryList(t, f.State, g.MandateID)
				if len(rows) != wantRows || cov != "partial" || !slices.Contains(gaps, nativeTodoReminderHistoryGapCandidate) {
					t.Fatal(len(rows), cov, gaps)
				}
				return
			}
			before := todoReminderHistoryAcceptanceTree(t, f.State)
			rows, cov, gaps := backgroundHistoryList(t, f.State, g.MandateID)
			if len(rows) != wantRows || cov != "partial" || !slices.Contains(gaps, nativeTodoReminderHistoryGapCandidate) {
				t.Fatal("unsafe slot indexed", len(rows), cov, gaps)
			}
			nativePersonalDayJourneyNoWrite(t, f.State, before)
		})
	}
}

func TestNativeTodoReminderBackgroundHistoryStorageCandidateAndRootLimits(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	path := f.path(t)
	l := backgroundStorageReserve(t, f)
	old := time.Now().Add(-time.Hour)
	backgroundHistoryMust(t, os.Chtimes(filepath.Join(path, nativeTodoReminderBackgroundLaunchName(l.Grant.MandateID, l.Grant.Revision)), old, old))
	for i := 0; i < nativeTodoReminderHistoryCandidateLimit; i++ {
		next := backgroundHistorySynthetic(t, l, l.Grant.Revision+uint64(i+1), domain.NewID("wait"))
		backgroundHistoryWrite(t, path, next)
	}
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	rows, cov, gaps := backgroundHistoryList(t, f.State, l.Grant.MandateID)
	if len(rows) != nativeTodoReminderHistoryCandidateLimit || cov != "partial" || !slices.Contains(gaps, nativeTodoReminderHistoryGapCandidateLimit) || backgroundHistoryHas(rows, l) {
		t.Fatal("candidate cap/selection", len(rows), cov, gaps)
	}
	nativePersonalDayJourneyNoWrite(t, f.State, before)
	// Only launch candidate cap is selected scope, root cap counts every entry.
	rows, cov, gaps = backgroundHistoryList(t, f.State, domain.NewID("mandate"))
	if len(rows) != 0 || cov != "complete" || len(gaps) != 0 {
		t.Fatal("unrelated cap contaminated selected scope", len(rows), cov, gaps)
	}
	for i := 0; i < nativeTodoReminderHistoryRootLimit+1; i++ {
		backgroundHistoryMust(t, os.WriteFile(filepath.Join(path, fmt.Sprintf("unrelated-%04d", i)), nil, 0600))
	}
	rows, cov, gaps = backgroundHistoryList(t, f.State, l.Grant.MandateID)
	if len(rows) != 0 || cov != "unavailable" || !slices.Contains(gaps, nativeTodoReminderHistoryGapRootLimit) {
		t.Fatal("root overlimit misrepresented", len(rows), cov, gaps)
	}
}

func TestNativeTodoReminderBackgroundHistoryStoragePinnedDrift(t *testing.T) {
	for _, mode := range []string{"same-bytes-launch", "same-bytes-consume", "root", "new-selected", "consume-appears", "case-rename"} {
		t.Run(mode, func(t *testing.T) {
			f := nativeTodoReminderWaitStorageSetup(t)
			l := backgroundStorageReserve(t, f)
			g := l.Grant
			path := f.path(t)
			if mode == "same-bytes-consume" {
				h := backgroundStorageConsume(t, f, l)
				backgroundHistoryMust(t, h.Close())
			}
			altered := false
			rows, cov, gaps, e := listNativeTodoReminderBackgroundWaitHistoryIndex(t.Context(), f.State, g.MandateID, func(a *nativeTodoReminderBackgroundAnchor, id string, c nativeTodoReminderBackgroundHistoryCandidate) (nativeTodoReminderBackgroundHistoryObservation, string) {
				ob, gap := observeNativeTodoReminderBackgroundHistory(a, id, c)
				if gap != "" || altered {
					return ob, gap
				}
				altered = true
				switch mode {
				case "same-bytes-launch", "same-bytes-consume":
					p := c.launchName
					if mode == "same-bytes-consume" {
						p = c.consumeName
					}
					raw, e := os.ReadFile(filepath.Join(path, p))
					backgroundHistoryMust(t, e)
					backgroundHistoryMust(t, writeAssistantData(a.root, p, raw))
				case "root":
					backgroundHistoryMust(t, os.Rename(path, path+".saved"))
					backgroundHistoryMust(t, os.Mkdir(path, 0700))
				case "new-selected":
					next := backgroundHistorySynthetic(t, l, g.Revision+2, domain.NewID("wait"))
					backgroundHistoryWrite(t, path, next)
				case "consume-appears":
					child := backgroundStorageConsume(t, f, l)
					backgroundHistoryMust(t, child.Close())
				case "case-rename":
					alias := "Native" + c.launchName[6:]
					backgroundHistoryMust(t, os.Rename(filepath.Join(path, c.launchName), filepath.Join(path, alias)))
				}
				return ob, gap
			})
			if e != nil || !altered {
				t.Fatal("fixture not changed", e, altered)
			}
			if mode == "root" {
				if len(rows) != 0 || cov != "unavailable" || !slices.Contains(gaps, nativeTodoReminderHistoryGapRoot) {
					t.Fatal(len(rows), cov, gaps)
				}
			} else if mode == "new-selected" {
				if len(rows) != 1 || !backgroundHistoryHas(rows, l) || cov != "partial" || !slices.Contains(gaps, nativeTodoReminderHistoryGapChanged) {
					t.Fatal(len(rows), cov, gaps)
				}
			} else if len(rows) != 0 || cov != "partial" || !slices.Contains(gaps, nativeTodoReminderHistoryGapChanged) {
				t.Fatal("changed exact candidate inferred", len(rows), cov, gaps)
			}
		})
	}
}

func TestNativeTodoReminderBackgroundHistoryStorageCanceled(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	_ = backgroundStorageReserve(t, f)
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, _, e := listNativeTodoReminderBackgroundWaitHistory(ctx, f.State, f.Grant.MandateID); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, _, _, e := listNativeTodoReminderBackgroundWaitHistory(t.Context(), f.State, "../wrong"); e == nil {
		t.Fatal("invalid scope")
	}
	nativePersonalDayJourneyNoWrite(t, f.State, before)
}
