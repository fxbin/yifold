package app

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// 独立投影测试只构造合法的合成历史形状，不声称真实启动三十个进程。
func backgroundWaitHistoryProjectionFixture(t *testing.T, i int, c nativeTodoReminderCheckpoint, at time.Time) nativeTodoReminderBackgroundLaunch {
	t.Helper()
	c.Revision = uint64(i*2 + 1)
	c.UpdatedAt = c.CreatedAt.Add(time.Second)
	g := nativeTodoReminderWaitHistoryFixture(t, i, c, at)
	g.StartedAt = time.Time{}
	outer, e := nativeTodoReminderBackgroundReviewDigest(g)
	if e != nil {
		t.Fatal(e)
	}
	l := nativeTodoReminderBackgroundLaunch{Grant: g, Mode: nativeTodoReminderBackgroundMode, ReviewDigest: outer, LaunchedAt: at, RootIdentity: "sha256:" + strings.Repeat("e", 64)}
	l.LaunchDigest, e = nativeTodoReminderBackgroundLaunchDigest(l)
	if e != nil || !nativeTodoReminderBackgroundLaunchValid(l) {
		t.Fatal(l, e)
	}
	return l
}

func TestNativeTodoReminderBackgroundWaitHistoryProjection(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 34, 56, 123456789, time.FixedZone("test", 8*60*60))
	c := nativeTodoReminderHistoryFixture(t, 1, now.Add(-2*time.Minute))
	rows := []nativeTodoReminderBackgroundLaunch{}
	for i := 30; i > 0; i-- {
		rows = append(rows, backgroundWaitHistoryProjectionFixture(t, i, c, now.Add(-time.Duration(i/2)*time.Second)))
	}
	out := projectNativeTodoReminderBackgroundWaitHistory(c.MandateID, rows, "partial", []string{"candidate_limit", "candidate_limit"})
	if out.MandateID != c.MandateID || out.Coverage != "partial" || len(out.Items) != 24 || !reflect.DeepEqual(out.Gaps, []string{"candidate_limit", "output_limit"}) {
		t.Fatal(out)
	}
	for i, row := range out.Items {
		l := backgroundWaitHistoryProjectionFixture(t, i+1, c, now.Add(-time.Duration((i+1)/2)*time.Second))
		if row.WaitID != l.Grant.WaitID || row.Revision != l.Grant.Revision || row.Status != "launch_reserved" || row.LaunchedAt.Location() != time.UTC || !row.LaunchedAt.Equal(l.LaunchedAt) || row.Until.Location() != time.UTC || !row.Until.Equal(l.Grant.Until) {
			t.Fatal(i, row)
		}
	}
	nativeTodoReminderHistoryAssertWire(t, out, []string{"mandate_id", "coverage", "items", "gaps"}, []string{"revision", "wait_id", "launched_at", "until", "status"})
	raw, e := json.Marshal(out)
	if e != nil {
		t.Fatal(e)
	}
	for _, l := range rows {
		for _, forbidden := range []string{l.ReviewDigest, l.Grant.ReviewDigest, l.LaunchDigest, l.Grant.RootDigest, l.RootIdentity, l.Grant.RecordID, l.Grant.ReminderID} {
			if strings.Contains(string(raw), forbidden) {
				t.Fatal("索引泄漏非展示字段")
			}
		}
	}
	empty := projectNativeTodoReminderBackgroundWaitHistory(c.MandateID, nil, "complete", nil)
	if empty.Coverage != "complete" || empty.Items == nil || empty.Gaps == nil || len(empty.Items) != 0 || len(empty.Gaps) != 0 {
		t.Fatal(empty)
	}
}

func TestNativeTodoReminderBackgroundWaitHistoryProjectionFailsClosed(t *testing.T) {
	now := time.Now().UTC()
	c := nativeTodoReminderHistoryFixture(t, 1, now.Add(-2*time.Minute))
	l := backgroundWaitHistoryProjectionFixture(t, 1, c, now)
	other := backgroundWaitHistoryProjectionFixture(t, 2, nativeTodoReminderHistoryFixture(t, 2, c.CreatedAt), now)
	sameRev := backgroundWaitHistoryProjectionFixture(t, 2, c, now)
	sameRev.Grant.Revision = l.Grant.Revision
	var e error
	sameRev.Grant.ReviewDigest, e = nativeTodoReminderWaitReviewDigest(sameRev.Grant)
	if e != nil {
		t.Fatal(e)
	}
	sameRev.ReviewDigest, e = nativeTodoReminderBackgroundReviewDigest(sameRev.Grant)
	if e != nil {
		t.Fatal(e)
	}
	sameRev.LaunchDigest, e = nativeTodoReminderBackgroundLaunchDigest(sameRev)
	if e != nil || !nativeTodoReminderBackgroundLaunchValid(sameRev) {
		t.Fatal(e)
	}
	for name, tc := range map[string]struct {
		rows     []nativeTodoReminderBackgroundLaunch
		coverage string
		gaps     []string
	}{
		"wrong-mandate":      {[]nativeTodoReminderBackgroundLaunch{other}, "complete", nil},
		"duplicate":          {[]nativeTodoReminderBackgroundLaunch{l, l}, "complete", nil},
		"duplicate-revision": {[]nativeTodoReminderBackgroundLaunch{l, sameRev}, "complete", nil},
		"unavailable-rows":   {[]nativeTodoReminderBackgroundLaunch{l}, "unavailable", []string{"root_unavailable"}},
		"bad-coverage":       {nil, "guess", nil},
		"bad-gap":            {nil, "partial", []string{"arbitrary"}},
		"partial-no-gap":     {nil, "partial", nil},
		"complete-gap":       {nil, "complete", []string{"changed"}},
	} {
		t.Run(name, func(t *testing.T) {
			v := projectNativeTodoReminderBackgroundWaitHistory(c.MandateID, tc.rows, tc.coverage, tc.gaps)
			if v.Coverage != "unavailable" || len(v.Items) != 0 || !reflect.DeepEqual(v.Gaps, []string{"root_unavailable"}) {
				t.Fatal(v)
			}
		})
	}
	bad := l
	bad.LaunchDigest = l.ReviewDigest
	out := projectNativeTodoReminderBackgroundWaitHistory(c.MandateID, []nativeTodoReminderBackgroundLaunch{bad}, "complete", nil)
	if out.Coverage != "unavailable" || len(out.Items) != 0 {
		t.Fatal(out)
	}
}

func TestNativeTodoReminderBackgroundWaitHistoryActualLaunchOnlyAndOriginalRevision(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("physical background history unavailable")
	}
	s, state, armed, _ := nativeTodoReminderWaitTestFixture(t)
	ctx := t.Context()
	now := *armed.CreatedAt
	clock := func() time.Time { return now }
	p, c := backgroundWaitTestPreview(t, s, state, armed, clock)
	initial := followupStateSnapshot(t, state)
	empty, e := s.ListNativeTodoReminderBackgroundWaitHistory(ctx, state, armed.MandateID)
	if e != nil || empty.Coverage != "complete" || len(empty.Items) != 0 || len(empty.Gaps) != 0 || !reflect.DeepEqual(initial, followupStateSnapshot(t, state)) {
		t.Fatal(empty, e)
	}
	l, e := s.claimNativeTodoReminderBackgroundWait(ctx, state, c, clock)
	if e != nil {
		t.Fatal(e)
	}
	// 实际 durable launch-only；没有启动 child，也没有伪造结算。
	frozen := followupStateSnapshot(t, state)
	first, e := s.ListNativeTodoReminderBackgroundWaitHistory(ctx, state, armed.MandateID)
	if e != nil || first.Coverage != "complete" || len(first.Items) != 1 || first.Items[0].WaitID != p.WaitID || first.Items[0].Revision != p.Revision || !first.Items[0].LaunchedAt.Equal(l.LaunchedAt) || !first.Items[0].Until.Equal(*p.Until) || first.Items[0].Status != "launch_reserved" || !reflect.DeepEqual(frozen, followupStateSnapshot(t, state)) {
		t.Fatal(first, e)
	}
	backgroundWaitTestRead(t, s, state, p, "launch_reserved")
	oldIndex, e := s.ListNativeTodoReminderWaitHistory(ctx, state, armed.MandateID)
	if e != nil || len(oldIndex.Items) != 0 {
		t.Fatal("后台领取未实际进入前台记录", oldIndex, e)
	}
	// 独立明确控制修改授权修订，原后台领取仍可找回。
	now = now.Add(time.Nanosecond)
	pause, e := s.controlNativeTodoReminder(ctx, state, NativeTodoReminderControlRequest{MandateID: armed.MandateID, Revision: armed.Revision, Action: "pause"}, clock)
	if e != nil || pause.State != "paused" {
		t.Fatal(pause, e)
	}
	now = now.Add(time.Nanosecond)
	resume, e := s.controlNativeTodoReminder(ctx, state, NativeTodoReminderControlRequest{MandateID: armed.MandateID, Revision: pause.Revision, Action: "resume"}, clock)
	if e != nil || resume.State != "armed" || resume.Revision == armed.Revision {
		t.Fatal(resume, e)
	}
	p2, c2 := backgroundWaitTestPreview(t, s, state, resume, clock)
	if _, e = s.claimNativeTodoReminderBackgroundWait(ctx, state, c2, clock); e != nil {
		t.Fatal(e)
	}
	// 一个同一根的其他真实委托不能出现在所选原授权索引。
	otherDue := time.Now().UTC().Add(3 * time.Second)
	otherTodo := nativeTodoReminderTestAdd(t, s, state, "另一条不应出现的合成待办", &otherDue)
	otherP := nativeTodoReminderTestPreview(t, s, state, otherTodo.ID, time.Now)
	other, e := s.ConfirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(otherP))
	if e != nil {
		t.Fatal(e)
	}
	otherClock := func() time.Time { return *other.CreatedAt }
	otherLaunch, otherConfirm := backgroundWaitTestPreview(t, s, state, other, otherClock)
	if _, e = s.claimNativeTodoReminderBackgroundWait(ctx, state, otherConfirm, otherClock); e != nil {
		t.Fatal(e)
	}
	frozen = followupStateSnapshot(t, state)
	list, e := s.ListNativeTodoReminderBackgroundWaitHistory(ctx, state, armed.MandateID)
	if e != nil || list.Coverage != "complete" || len(list.Items) != 2 || list.Items[0].WaitID != p2.WaitID || list.Items[0].Revision != p2.Revision || list.Items[1].WaitID != p.WaitID || !reflect.DeepEqual(frozen, followupStateSnapshot(t, state)) {
		t.Fatal(list, e)
	}
	raw, e := json.Marshal(list)
	if e != nil || strings.Contains(string(raw), otherLaunch.WaitID) || strings.Contains(string(raw), p.ReviewDigest) || strings.Contains(string(raw), p2.ReviewDigest) || strings.Contains(string(raw), l.Grant.ReviewDigest) {
		t.Fatal("索引泄漏非选择字段")
	}
	backgroundWaitTestRead(t, s, state, p, "launch_reserved")
	backgroundWaitTestRead(t, s, state, p2, "launch_reserved")
	if !reflect.DeepEqual(frozen, followupStateSnapshot(t, state)) {
		t.Fatal("冷读改变任何原后台领取")
	}
}
