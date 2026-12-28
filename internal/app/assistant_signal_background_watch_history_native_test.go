package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// 纯投影夹具不声称真实启动30个后台子进程。
func signalBackgroundHistoryProjectionFixture(t *testing.T, mandateIndex int, revision uint64, at time.Time) nativeSignalBackgroundWatchLaunch {
	t.Helper()
	id := fmt.Sprintf("mandate_1_%022d", mandateIndex)
	watchID, e := nativeSignalWatchID("/synthetic-root", id, revision)
	if e != nil {
		t.Fatal(e)
	}
	created := at.Add(-2 * time.Second)
	g := nativeSignalBackgroundWatchGrant{WatchID: watchID, MandateID: id, Revision: revision, DurationMinutes: 45, MaxChecks: 1,
		CreatedAt: created, Until: created.Add(45 * time.Minute), ValidUntil: created.Add(5 * time.Minute), ReviewDigest: "sha256:" + strings.Repeat("a", 64)}
	l := nativeSignalBackgroundWatchLaunch{Grant: g, Mode: nativeSignalBackgroundWatchMode, LaunchedAt: at, RootIdentity: "sha256:" + strings.Repeat("b", 64)}
	return sealSignalBackgroundHistoryFixture(t, l)
}

func sealSignalBackgroundHistoryFixture(t *testing.T, l nativeSignalBackgroundWatchLaunch) nativeSignalBackgroundWatchLaunch {
	t.Helper()
	var e error
	l.ReviewDigest, e = nativeSignalBackgroundWatchReviewDigest(l.Grant)
	if e != nil {
		t.Fatal(e)
	}
	l.LaunchDigest, e = nativeSignalBackgroundWatchLaunchDigest(l)
	if e != nil || !nativeSignalBackgroundWatchLaunchValid(l) {
		t.Fatal(l, e)
	}
	return l
}

func TestNativeSignalBackgroundWatchHistoryProjection(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 34, 56, 123456789, time.FixedZone("fixture", 8*60*60))
	rows := []nativeSignalBackgroundWatchLaunch{}
	for i := 30; i > 0; i-- {
		// 两个原委托可具有相同修订；相同时间用原 watch_id 消除歧义。
		rows = append(rows, signalBackgroundHistoryProjectionFixture(t, i%2+1, uint64((i+1)/2), now.Add(-time.Duration(i/2)*time.Second)))
	}
	expected := append([]nativeSignalBackgroundWatchLaunch{}, rows...)
	sort.Slice(expected, func(i, j int) bool {
		a, b := expected[i], expected[j]
		if a.LaunchedAt.Equal(b.LaunchedAt) {
			return a.Grant.WatchID < b.Grant.WatchID
		}
		return a.LaunchedAt.After(b.LaunchedAt)
	})
	v := projectNativeSignalBackgroundWatchHistory(rows, "partial", []string{"candidate_limit", "candidate_limit"})
	if v.Coverage != "partial" || len(v.Items) != 24 || !reflect.DeepEqual(v.Gaps, []string{"candidate_limit", "output_limit"}) {
		t.Fatal(v)
	}
	for i, row := range v.Items {
		l := expected[i]
		if row.MandateID != l.Grant.MandateID || row.Revision != l.Grant.Revision || row.WatchID != l.Grant.WatchID || row.Status != "launch_reserved" ||
			row.LaunchedAt.Location() != time.UTC || !row.LaunchedAt.Equal(l.LaunchedAt) || row.Until.Location() != time.UTC || !row.Until.Equal(l.Grant.Until) {
			t.Fatal(i, row)
		}
	}
	nativeTodoReminderHistoryAssertWire(t, v, []string{"coverage", "items", "gaps"}, []string{"mandate_id", "revision", "watch_id", "launched_at", "until", "status"})
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	for _, l := range rows {
		for _, forbidden := range []string{l.Grant.ReviewDigest, l.ReviewDigest, l.LaunchDigest, l.RootIdentity} {
			if strings.Contains(string(raw), forbidden) {
				t.Fatal("索引泄漏不应返回的摘要")
			}
		}
	}
	empty := projectNativeSignalBackgroundWatchHistory(nil, "complete", nil)
	if empty.Coverage != "complete" || empty.Items == nil || empty.Gaps == nil || len(empty.Items) != 0 || len(empty.Gaps) != 0 {
		t.Fatal(empty)
	}
}

func TestNativeSignalBackgroundWatchHistoryProjectionFailsClosed(t *testing.T) {
	now := time.Now().UTC()
	l := signalBackgroundHistoryProjectionFixture(t, 1, 1, now)
	sameOriginal := l
	sameOriginal.Grant.WatchID = "watch_" + strings.Repeat("c", 64)
	sameOriginal = sealSignalBackgroundHistoryFixture(t, sameOriginal)
	sameWatch := l
	sameWatch.Grant.MandateID = "mandate_2_" + strings.Repeat("b", 22)
	sameWatch = sealSignalBackgroundHistoryFixture(t, sameWatch)
	bad := l
	bad.LaunchDigest = l.ReviewDigest
	for name, tc := range map[string]struct {
		rows     []nativeSignalBackgroundWatchLaunch
		coverage string
		gaps     []string
	}{
		"duplicate":          {[]nativeSignalBackgroundWatchLaunch{l, l}, "complete", nil},
		"duplicate-original": {[]nativeSignalBackgroundWatchLaunch{l, sameOriginal}, "complete", nil},
		"duplicate-watch":    {[]nativeSignalBackgroundWatchLaunch{l, sameWatch}, "complete", nil},
		"invalid-proof":      {[]nativeSignalBackgroundWatchLaunch{bad}, "complete", nil},
		"unavailable-rows":   {[]nativeSignalBackgroundWatchLaunch{l}, "unavailable", []string{"root_unavailable"}},
		"bad-coverage":       {nil, "guess", nil},
		"bad-gap":            {nil, "partial", []string{"arbitrary"}},
		"partial-no-gap":     {nil, "partial", nil},
		"complete-gap":       {nil, "complete", []string{"changed"}},
		"unbounded":          {make([]nativeSignalBackgroundWatchLaunch, 129), "partial", []string{"candidate_limit"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := projectNativeSignalBackgroundWatchHistory(tc.rows, tc.coverage, tc.gaps)
			if !reflect.DeepEqual(got, unavailableNativeSignalBackgroundWatchHistory()) {
				t.Fatal(got)
			}
		})
	}
}

func signalBackgroundHistoryActualClaim(t *testing.T, state string, track NativeSignalTrackView) (NativeSignalBackgroundWatchStartRequest, nativeSignalBackgroundWatchLaunch) {
	t.Helper()
	s := Service{}
	q := NativeSignalWatchRequest{MandateID: track.MandateID, Revision: track.Revision, DurationMinutes: 45, MaxChecks: 1}
	p, e := s.PreviewNativeSignalBackgroundWatch(t.Context(), state, q)
	if e != nil {
		t.Fatal(e)
	}
	start := NativeSignalBackgroundWatchStartRequest{NativeSignalWatchRequest: q, WatchID: p.WatchID, CreatedAt: p.CreatedAt, Until: p.Until, ValidUntil: p.ValidUntil,
		ReviewDigest: p.ReviewDigest, Mode: p.Mode, AllowBackgroundPublicRead: true}
	l, e := s.claimNativeSignalBackgroundWatch(t.Context(), state, start, time.Now)
	if e != nil {
		t.Fatal(e)
	}
	return start, l
}

func TestNativeSignalBackgroundWatchHistoryActualLaunchOnlyAcrossOriginals(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("physical background history unavailable")
	}
	synctest.Test(t, func(t *testing.T) {
		s := Service{}
		state, track := nativeActionFixture(t)
		initial := followupStateSnapshot(t, state)
		empty, e := s.ListNativeSignalBackgroundWatchHistory(t.Context(), state)
		if e != nil || empty.Coverage != "complete" || len(empty.Items) != 0 || len(empty.Gaps) != 0 ||
			!reflect.DeepEqual(initial, followupStateSnapshot(t, state)) {
			t.Fatal(empty, e)
		}
		q1, l1 := signalBackgroundHistoryActualClaim(t, state, track) // 真实原号父领取，未进子。
		time.Sleep(time.Nanosecond)
		pause, e := s.ControlNativeSignalTrack(t.Context(), state, NativeSignalTrackControlRequest{MandateID: track.MandateID, Revision: track.Revision, Action: "pause"})
		if e != nil || pause.View == nil {
			t.Fatal(pause, e)
		}
		resume, e := s.ControlNativeSignalTrack(t.Context(), state, NativeSignalTrackControlRequest{MandateID: track.MandateID, Revision: pause.NewRevision, Action: "resume"})
		if e != nil || resume.View == nil {
			t.Fatal(resume, e)
		}
		q2, l2 := signalBackgroundHistoryActualClaim(t, state, *resume.View)
		calls := 0
		r, e := s.serveNativeSignalBackgroundWatch(t.Context(), state, q2.MandateID, q2.Revision, q2.WatchID, q2.ReviewDigest, l2.LaunchDigest, time.Now, waitNativeSignalWatch,
			func(_ context.Context, url string) ([]byte, error) {
				calls++
				if url != track.SourceURL {
					t.Fatal(url)
				}
				return []byte("notice January"), nil
			})
		if e != nil || calls != 1 || r.Status != "ended" {
			t.Fatal(r, e, calls)
		}
		time.Sleep(time.Nanosecond)
		// 同一物理根内另一个真正登记的合成公开来源与原委托。
		source := NativePublicSourceRequest{URL: "https://example.org/other-notices", Match: "notice", Kind: "signal", AllowPublicRead: true}
		seedCalls := 0
		reader := func(_ context.Context, url string) ([]byte, error) {
			seedCalls++
			if url != source.URL {
				t.Fatal(url)
			}
			return []byte("notice other fixture"), nil
		}
		sp, e := previewNativePublicSource(t.Context(), state, source, reader)
		if e != nil {
			t.Fatal(e)
		}
		sr, e := confirmNativePublicSource(t.Context(), state, NativePublicSourceConfirmRequest{source, sp.BaseDigest, sp.SourceDigest, sp.ReviewDigest}, reader)
		if e != nil || seedCalls != 2 {
			t.Fatal(sr, e, seedCalls)
		}
		trq := NativeSignalTrackRequest{BaseDigest: sr.NewDigest, RecordID: sr.RecordID, Title: "other fixture", Match: "notice", EveryMinutes: 15, DurationHours: 3, Checks: 3}
		tp, e := s.PreviewNativeSignalTrack(t.Context(), state, trq)
		if e != nil {
			t.Fatal(e)
		}
		other, e := s.ConfirmNativeSignalTrack(t.Context(), state, NativeSignalTrackConfirmRequest{trq, tp.MandateID, *tp.CreatedAt, *tp.Until, *tp.ValidUntil, tp.ReviewDigest})
		if e != nil || other.MandateID == track.MandateID {
			t.Fatal(other, e)
		}
		q3, l3 := signalBackgroundHistoryActualClaim(t, state, other)
		h, e := consumeNativeSignalBackgroundWatchLaunch(t.Context(), state, q3.MandateID, q3.Revision, q3.WatchID, q3.ReviewDigest, l3.LaunchDigest, time.Now)
		if e != nil {
			t.Fatal(e)
		}
		if e = h.Close(); e != nil {
			t.Fatal(e)
		}
		frozen := followupStateSnapshot(t, state)
		v, e := s.ListNativeSignalBackgroundWatchHistory(t.Context(), state)
		if e != nil || v.Coverage != "complete" || len(v.Items) != 3 || len(v.Gaps) != 0 {
			t.Fatal(v, e)
		}
		for i, l := range []nativeSignalBackgroundWatchLaunch{l3, l2, l1} {
			q := v.Items[i]
			if q.MandateID != l.Grant.MandateID || q.Revision != l.Grant.Revision || q.WatchID != l.Grant.WatchID || q.Status != "launch_reserved" || !q.LaunchedAt.Equal(l.LaunchedAt) || !q.Until.Equal(l.Grant.Until) {
				t.Fatal(i, q)
			}
		}
		for i, q := range []NativeSignalBackgroundWatchStartRequest{q1, q2, q3} {
			status, e := s.ReadNativeSignalBackgroundWatchStatus(t.Context(), state, NativeSignalBackgroundWatchStatusRequest{MandateID: q.MandateID, Revision: q.Revision, WatchID: q.WatchID})
			want := []string{"launch_reserved", "ended", "child_claimed"}[i]
			if e != nil || status.Status != want {
				t.Fatal(status, e, want)
			}
		}
		raw, e := json.Marshal(v)
		if e != nil || strings.Contains(string(raw), track.SourceURL) || strings.Contains(string(raw), source.URL) ||
			strings.Contains(string(raw), q1.ReviewDigest) || strings.Contains(string(raw), q2.ReviewDigest) || strings.Contains(string(raw), l3.Grant.ReviewDigest) {
			t.Fatal("索引泄漏原来源或证明", e)
		}
		if calls != 1 || seedCalls != 2 || !reflect.DeepEqual(frozen, followupStateSnapshot(t, state)) {
			t.Fatal("list/cold wrote state or dispatched extra source")
		}
	})
}
