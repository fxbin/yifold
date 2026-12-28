//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

func backgroundSignalWatchTestRequest(t *testing.T, state string, v NativeSignalTrackView, minutes int) (NativeSignalBackgroundWatchPreview, NativeSignalBackgroundWatchStartRequest) {
	t.Helper()
	q := NativeSignalWatchRequest{MandateID: v.MandateID, Revision: v.Revision, DurationMinutes: minutes, MaxChecks: 1}
	p, e := (Service{}).PreviewNativeSignalBackgroundWatch(t.Context(), state, q)
	if e != nil || p.Status != "reviewable" || p.Mode != "background" || p.MaxChecks != 1 || p.WatchID == "" || p.MandateID != v.MandateID || p.Revision != v.Revision {
		t.Fatal(p, e)
	}
	return p, NativeSignalBackgroundWatchStartRequest{NativeSignalWatchRequest: q, WatchID: p.WatchID, CreatedAt: p.CreatedAt, Until: p.Until, ValidUntil: p.ValidUntil, ReviewDigest: p.ReviewDigest, Mode: p.Mode, AllowBackgroundPublicRead: true}
}

func coldBackgroundSignalWatchTest(t *testing.T, state string, q NativeSignalBackgroundWatchStartRequest) NativeSignalBackgroundWatchView {
	t.Helper()
	v, e := (Service{}).ReadNativeSignalBackgroundWatchStatus(t.Context(), state, NativeSignalBackgroundWatchStatusRequest{MandateID: q.MandateID, Revision: q.Revision, WatchID: q.WatchID})
	if e != nil || v.MandateID != q.MandateID || v.Revision != q.Revision || v.WatchID != q.WatchID {
		t.Fatal(v, e)
	}
	return v
}

func TestNativeSignalBackgroundWatchExactSingleCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Service{}
		state, track := nativeActionFixture(t)
		before := followupStateSnapshot(t, state)
		p, q := backgroundSignalWatchTestRequest(t, state, track, 45)
		front, frontQ := nativeWatchStartFixture(t, state, track, 45, 1)
		if p.WatchID != front.WatchID || p.ReviewDigest == front.ReviewDigest || p.SourceURL != track.SourceURL || p.Match != track.Match ||
			!reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
			t.Fatal("preview wrote or reused the foreground proof", p, front)
		}
		if v := coldBackgroundSignalWatchTest(t, state, q); v.Status != "not_found" || v.ReviewDigest != "" || v.MaxChecks != nil {
			t.Fatal(v)
		}
		for _, mutate := range []func(*NativeSignalBackgroundWatchStartRequest){
			func(q *NativeSignalBackgroundWatchStartRequest) { q.AllowBackgroundPublicRead = false },
			func(q *NativeSignalBackgroundWatchStartRequest) { q.Mode = "foreground" },
			func(q *NativeSignalBackgroundWatchStartRequest) { q.ReviewDigest = front.ReviewDigest },
			func(q *NativeSignalBackgroundWatchStartRequest) { q.MaxChecks = 2 },
			func(q *NativeSignalBackgroundWatchStartRequest) { q.Until = q.Until.Add(-time.Nanosecond) },
		} {
			bad := q
			mutate(&bad)
			if _, e := s.claimNativeSignalBackgroundWatch(t.Context(), state, bad, time.Now); e == nil {
				t.Fatal("invalid confirmation accepted")
			}
		}
		badQ := q.NativeSignalWatchRequest
		badQ.MaxChecks = 2
		if _, e := s.PreviewNativeSignalBackgroundWatch(t.Context(), state, badQ); e == nil {
			t.Fatal("background multiple checks accepted")
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
			t.Fatal("invalid confirmation modified state")
		}
		l, e := s.claimNativeSignalBackgroundWatch(t.Context(), state, q, time.Now)
		if e != nil || l.ReviewDigest != q.ReviewDigest || l.Grant.ReviewDigest != front.ReviewDigest || l.Grant.MaxChecks != 1 {
			t.Fatal(l, e)
		}
		launch := coldBackgroundSignalWatchTest(t, state, q)
		if launch.Status != "launch_reserved" || launch.ReviewDigest != q.ReviewDigest || launch.StartedAt != nil ||
			launch.ChecksAttempted != nil || launch.MaxChecks == nil || *launch.MaxChecks != 1 {
			t.Fatal(launch)
		}
		if old, e := s.ReadNativeSignalWatchStatus(t.Context(), state, q.WatchID); e != nil || !reflect.DeepEqual(old, NativeSignalWatchView{WatchID: q.WatchID, Status: "unconfirmed"}) {
			t.Fatal("foreground cold exposed a background claim", old, e)
		}
		claimed := followupStateSnapshot(t, state)
		if _, e := s.claimNativeSignalBackgroundWatch(t.Context(), state, q, time.Now); e == nil {
			t.Fatal("background replay")
		}
		if _, e := s.PreviewNativeSignalWatch(t.Context(), state, q.NativeSignalWatchRequest); e == nil {
			t.Fatal("foreground preview reused original revision")
		}
		calls := 0
		read := func(ctx context.Context, url string) ([]byte, error) {
			calls++
			m, e := s.ReadNativeSignalTrackStatus(ctx, state, track.MandateID)
			if e != nil || url != track.SourceURL || m.LastCheck == nil || m.LastCheck.Result != personal.SignalPending || m.Revision != q.Revision+1 {
				t.Fatal("missing original pending proof at read", m, url, e)
			}
			return []byte("notice January"), nil
		}
		if _, e := watchNativeSignalTrack(t.Context(), state, frontQ, time.Now, waitNativeSignalWatch, read); e == nil || calls != 0 {
			t.Fatal("foreground start converted background grant", e, calls)
		}
		if _, e := s.serveNativeSignalBackgroundWatch(t.Context(), state, q.MandateID, q.Revision, q.WatchID, q.ReviewDigest, front.ReviewDigest, time.Now, waitNativeSignalWatch, read); e == nil || calls != 0 {
			t.Fatal("wrong original launch digest consumed", e, calls)
		}
		if !reflect.DeepEqual(claimed, followupStateSnapshot(t, state)) {
			t.Fatal("rejected dispatch modified state")
		}
		r, e := s.serveNativeSignalBackgroundWatch(t.Context(), state, q.MandateID, q.Revision, q.WatchID, q.ReviewDigest, l.LaunchDigest, time.Now, waitNativeSignalWatch, read)
		if e != nil || calls != 1 || r.Status != "ended" || r.Reason != "budget" || r.ReviewDigest != q.ReviewDigest || r.LastRevision != q.Revision+1 {
			t.Fatal(r, e, calls)
		}
		finalBytes := followupStateSnapshot(t, state)
		v := coldBackgroundSignalWatchTest(t, state, q)
		if v.Status != "ended" || v.Mode != "background" || v.ReviewDigest != q.ReviewDigest || v.LastRevision != q.Revision+1 ||
			v.ChecksAttempted == nil || *v.ChecksAttempted != 1 || v.ChecksConfirmed == nil || *v.ChecksConfirmed != 1 || v.LastResult != personal.SignalSame {
			t.Fatal(v)
		}
		b, e := json.Marshal(v)
		if e != nil || bytes.Contains(b, []byte(front.ReviewDigest)) || bytes.Contains(b, []byte(track.SourceURL)) || bytes.Contains(b, []byte(track.Match)) {
			t.Fatal("cold exposed inner proof or source", string(b), e)
		}
		if old, e := s.ReadNativeSignalWatchStatus(t.Context(), state, q.WatchID); e != nil || !reflect.DeepEqual(old, NativeSignalWatchView{WatchID: q.WatchID, Status: "unconfirmed"}) {
			t.Fatal(old, e)
		}
		if _, e := s.serveNativeSignalBackgroundWatch(t.Context(), state, q.MandateID, q.Revision, q.WatchID, q.ReviewDigest, l.LaunchDigest, time.Now, waitNativeSignalWatch, read); e == nil || calls != 1 {
			t.Fatal("actual one-check launch replayed", e, calls)
		}
		if !reflect.DeepEqual(finalBytes, followupStateSnapshot(t, state)) {
			t.Fatal("cold read/replay modified original final")
		}
	})
}

func TestNativeSignalBackgroundWatchConsumedWithoutInnerNoRepeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Service{}
		state, track := nativeActionFixture(t)
		_, q := backgroundSignalWatchTestRequest(t, state, track, 45)
		l, e := s.claimNativeSignalBackgroundWatch(t.Context(), state, q, time.Now)
		if e != nil {
			t.Fatal(e)
		}
		h, e := consumeNativeSignalBackgroundWatchLaunch(t.Context(), state, q.MandateID, q.Revision, q.WatchID, q.ReviewDigest, l.LaunchDigest, time.Now)
		if e != nil {
			t.Fatal(e)
		}
		if e = h.Close(); e != nil {
			t.Fatal(e)
		}
		v := coldBackgroundSignalWatchTest(t, state, q)
		if v.Status != "child_claimed" || v.StartedAt != nil || v.ChecksAttempted != nil {
			t.Fatal(v)
		}
		calls := 0
		read := func(context.Context, string) ([]byte, error) { calls++; return []byte("notice February"), nil }
		if _, e = s.serveNativeSignalBackgroundWatch(t.Context(), state, q.MandateID, q.Revision, q.WatchID, q.ReviewDigest, l.LaunchDigest, time.Now, waitNativeSignalWatch, read); e == nil || calls != 0 {
			t.Fatal("lost child was repeated", e, calls)
		}
		// 原显式手工一次检查仍是独立用户权限；不能被解释为后台写入。
		r, e := checkNativeSignalTrack(t.Context(), state, NativeSignalTrackCheckRequest{MandateID: q.MandateID, Revision: q.Revision, AllowPublicRead: true}, time.Now, read)
		if e != nil || r.Status != "applied" || r.NewRevision != q.Revision+1 || calls != 1 {
			t.Fatal(r, e, calls)
		}
		if after := coldBackgroundSignalWatchTest(t, state, q); !reflect.DeepEqual(v, after) {
			t.Fatal("manual check was falsely attributed to background", v, after)
		}
	})
}

func TestNativeSignalBackgroundWatchOriginalControlStopsFutureCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Service{}
		state, track := nativeActionFixture(t)
		// 实际旧机制一次同值检查后进入等待，勿缩短原15分钟间隔。
		initial, e := checkNativeSignalTrack(t.Context(), state, NativeSignalTrackCheckRequest{MandateID: track.MandateID, Revision: track.Revision, AllowPublicRead: true}, time.Now,
			func(context.Context, string) ([]byte, error) { return []byte("notice January"), nil })
		if e != nil || initial.View == nil || initial.View.Phase != "waiting" {
			t.Fatal(initial, e)
		}
		_, q := backgroundSignalWatchTestRequest(t, state, *initial.View, 45)
		l, e := s.claimNativeSignalBackgroundWatch(t.Context(), state, q, time.Now)
		if e != nil {
			t.Fatal(e)
		}
		calls, waits := 0, 0
		wait := func(ctx context.Context, d time.Duration) error {
			waits++
			if waits != 1 || d <= 0 || d > 10*time.Second {
				t.Fatal("unexpected wait", d, waits)
			}
			r, e := s.ControlNativeSignalTrack(ctx, state, NativeSignalTrackControlRequest{MandateID: q.MandateID, Revision: q.Revision, Action: "pause"})
			if e != nil || r.Status != "applied" || r.NewRevision != q.Revision+1 {
				t.Fatal(r, e)
			}
			return nil
		}
		r, e := s.serveNativeSignalBackgroundWatch(t.Context(), state, q.MandateID, q.Revision, q.WatchID, q.ReviewDigest, l.LaunchDigest, time.Now, wait,
			func(context.Context, string) ([]byte, error) { calls++; return nil, nil })
		if e != nil || r.Status != "ended" || r.Reason != "control_changed" || calls != 0 || waits != 1 {
			t.Fatal(r, e, calls, waits)
		}
		v := coldBackgroundSignalWatchTest(t, state, q)
		if v.Status != "ended" || v.ChecksAttempted == nil || *v.ChecksAttempted != 0 || v.ChecksConfirmed == nil || *v.ChecksConfirmed != 0 || v.LastRevision != q.Revision {
			t.Fatal(v)
		}
	})
}

// 原后台作用域守卫收到实际借用目录，而不是调用者传入的路径字符串。
func TestNativeSignalBackgroundWatchCheckRejectsForeignBorrowedRoot(t *testing.T) {
	original, _ := nativeActionFixture(t)
	foreign, v := nativeActionFixture(t)
	path, e := assistantRoot(original)
	if e != nil {
		t.Fatal(e)
	}
	identity, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	before, originalBefore := followupStateSnapshot(t, foreign), followupStateSnapshot(t, original)
	guards, calls := 0, 0
	guard := func(root *os.Root, _ string) error {
		guards++
		info, e := root.Stat(".")
		if e != nil || !os.SameFile(identity, info) {
			return ErrStateCorrupt
		}
		return nil
	}
	q := NativeSignalTrackCheckRequest{MandateID: v.MandateID, Revision: v.Revision, AllowPublicRead: true}
	read := func(context.Context, string) ([]byte, error) { calls++; return []byte("notice January"), nil }
	if _, e = checkNativeSignalTrackWithRootGuard(t.Context(), foreign, q, time.Now, read, guard); e == nil || guards == 0 || calls != 0 {
		t.Fatal("foreign actual borrowed root accepted", e, guards, calls)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, foreign)) || !reflect.DeepEqual(originalBefore, followupStateSnapshot(t, original)) {
		t.Fatal("root refusal changed fixture")
	}
	// 独立旧手工明确授权的检查仍保持其原语义。
	r, e := checkNativeSignalTrack(t.Context(), foreign, q, time.Now, read)
	if e != nil || r.Status != "applied" || r.NewRevision != q.Revision+1 || calls != 1 {
		t.Fatal(r, e, calls)
	}
}
