//go:build darwin || linux

package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestNativeWatchForegroundHistoryExcludesActualBackground(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Service{}
		state, track := nativeActionFixture(t)
		// 真实旧前台回执与实际后台一次公开检查并存，不能混作前台历史。
		old, _ := nativeWatchStartFixture(t, state, track, 45, 1)
		h, e := claimNativeSignalWatch(t.Context(), state, old)
		if e != nil {
			t.Fatal(e)
		}
		front, e := h.Finish("cancelled")
		if e != nil {
			t.Fatal(e)
		}
		if e = h.Close(); e != nil {
			t.Fatal(e)
		}
		paused, e := s.ControlNativeSignalTrack(t.Context(), state, NativeSignalTrackControlRequest{MandateID: track.MandateID, Revision: track.Revision, Action: "pause"})
		if e != nil || paused.View == nil {
			t.Fatal(paused, e)
		}
		resumed, e := s.ControlNativeSignalTrack(t.Context(), state, NativeSignalTrackControlRequest{MandateID: track.MandateID, Revision: paused.NewRevision, Action: "resume"})
		if e != nil || resumed.View == nil {
			t.Fatal(resumed, e)
		}
		_, q := backgroundSignalWatchTestRequest(t, state, *resumed.View, 45)
		l, e := s.claimNativeSignalBackgroundWatch(t.Context(), state, q, time.Now)
		if e != nil {
			t.Fatal(e)
		}
		calls := 0
		v, e := s.serveNativeSignalBackgroundWatch(t.Context(), state, q.MandateID, q.Revision, q.WatchID, q.ReviewDigest, l.LaunchDigest, time.Now, waitNativeSignalWatch,
			func(_ context.Context, url string) ([]byte, error) {
				calls++
				if url != track.SourceURL {
					t.Fatal("unexpected source", url)
				}
				return []byte("notice January"), nil
			})
		if e != nil || v.Status != "ended" || calls != 1 {
			t.Fatal(v, e, calls)
		}
		if cold := coldBackgroundSignalWatchTest(t, state, q); cold.Status != "ended" {
			t.Fatal(cold)
		}
		verify := func(wantCoverage string) {
			t.Helper()
			before := followupStateSnapshot(t, state)
			rows, n, coverage, gaps, e := listNativeSignalWatchHistory(t.Context(), state)
			if e != nil || n == nil || *n != 1 || coverage != wantCoverage || len(rows) != 1 || !reflect.DeepEqual(rows[0], front) ||
				wantCoverage == "complete" && len(gaps) != 0 || wantCoverage == "partial" && len(gaps) == 0 {
				t.Fatal("background returned as foreground or lost true foreground", rows, n, coverage, gaps, e)
			}
			projected, e := s.ListNativeSignalWatchHistory(t.Context(), state)
			if e != nil || projected.Coverage != wantCoverage || len(projected.Ended) != 1 || projected.Ended[0].WatchID != front.WatchID || len(projected.Unconfirmed) != 0 {
				t.Fatal(projected, e)
			}
			if calls != 1 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("foreground history modified state or dispatched")
			}
		}
		verify("complete")
		path, e := assistantRoot(state)
		if e != nil {
			t.Fatal(e)
		}
		launchPath := filepath.Join(path, nativeSignalBackgroundWatchLaunchName(q.WatchID))
		original, e := os.ReadFile(launchPath)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(launchPath, []byte("invalid fixture launch"), 0600); e != nil {
			t.Fatal(e)
		}
		verify("partial")
		if e = os.WriteFile(launchPath, original, 0600); e != nil {
			t.Fatal(e)
		}
		verify("complete")
		// 实际大小写别名：先移出原名，再改成大写，兼容大小写不敏感的隔离目录。
		tmp := launchPath + ".fixture"
		if e = os.Rename(launchPath, tmp); e != nil {
			t.Fatal(e)
		}
		alias := filepath.Join(path, strings.ToUpper(filepath.Base(launchPath)))
		if e = os.Rename(tmp, alias); e != nil {
			t.Fatal(e)
		}
		verify("partial")
		if e = os.Remove(alias); e != nil {
			t.Fatal(e)
		}
		verify("partial") // 仅 consume，不可解释成前台。
		if e = os.Remove(filepath.Join(path, nativeSignalBackgroundWatchConsumeName(q.WatchID))); e != nil {
			t.Fatal(e)
		}
		// 即使两个后台兄弟历史文件被外部删掉，原后台内层身份仍不得冒充前台。
		verify("partial")
		if old, e := s.ReadNativeSignalWatchStatus(t.Context(), state, q.WatchID); e != nil || !reflect.DeepEqual(old, NativeSignalWatchView{WatchID: q.WatchID, Status: "unconfirmed"}) {
			t.Fatal("old single cold misclassified background", old, e)
		}
		if orphan := coldBackgroundSignalWatchTest(t, state, q); orphan.Status != "unconfirmed" || orphan.ReviewDigest != "" {
			t.Fatal("orphan inner was treated as absent or exposed proof", orphan)
		}
	})
}
func TestNativeWatchForegroundHistoryBackgroundMarkerWithoutInner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Service{}
		state, track := nativeActionFixture(t)
		_, q := backgroundSignalWatchTestRequest(t, state, track, 45)
		l, e := s.claimNativeSignalBackgroundWatch(t.Context(), state, q, time.Now)
		if e != nil {
			t.Fatal(e)
		}
		verify := func(want string) {
			t.Helper()
			before := followupStateSnapshot(t, state)
			rows, n, coverage, gaps, e := listNativeSignalWatchHistory(t.Context(), state)
			if e != nil || n == nil || *n != 0 || coverage != want || len(rows) != 0 ||
				want == "complete" && len(gaps) != 0 || want == "partial" && len(gaps) == 0 {
				t.Fatal(rows, n, coverage, gaps, e)
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("history wrote state")
			}
		}
		verify("complete") // 合法父领取未进入子进程，不是前台候选。
		path, e := assistantRoot(state)
		if e != nil {
			t.Fatal(e)
		}
		launch := filepath.Join(path, nativeSignalBackgroundWatchLaunchName(q.WatchID))
		tmp := launch + ".fixture"
		alias := filepath.Join(path, strings.ToUpper(filepath.Base(launch)))
		if e = os.Rename(launch, tmp); e != nil {
			t.Fatal(e)
		}
		if e = os.Rename(tmp, alias); e != nil {
			t.Fatal(e)
		}
		verify("partial")
		if e = os.Rename(alias, tmp); e != nil {
			t.Fatal(e)
		}
		if e = os.Rename(tmp, launch); e != nil {
			t.Fatal(e)
		}
		h, e := consumeNativeSignalBackgroundWatchLaunch(t.Context(), state, q.MandateID, q.Revision, q.WatchID, q.ReviewDigest, l.LaunchDigest, time.Now)
		if e != nil {
			t.Fatal(e)
		}
		if e = h.Close(); e != nil {
			t.Fatal(e)
		}
		verify("complete")
		if e = os.Remove(launch); e != nil {
			t.Fatal(e)
		}
		verify("partial") // 孤立 consume 不意味着完整前台覆盖。
	})
}
