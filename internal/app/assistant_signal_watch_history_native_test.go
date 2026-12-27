package app

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestNativeSignalWatchHistoryReadOnlyProjection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Service{}
		ctx := t.Context()
		empty, e := s.ListNativeSignalWatchHistory(ctx, filepath.Join(t.TempDir(), "missing"))
		if e != nil || empty.Coverage != "complete" || empty.ObservedCount == nil || *empty.ObservedCount != 0 || empty.Unconfirmed == nil || empty.Ended == nil || empty.Gaps == nil {
			t.Fatal(empty, e)
		}
		state, v := nativeActionFixture(t)
		_, start := nativeWatchStartFixture(t, state, v, 60, 1)
		r, e := watchNativeSignalTrack(ctx, state, start, time.Now, waitNativeSignalWatch, func(context.Context, string) ([]byte, error) { return []byte("notice January"), nil })
		if e != nil || r.Status != "ended" {
			t.Fatal(r, e)
		}
		cold, e := s.ReadNativeSignalTrackStatus(ctx, state, v.MandateID)
		if e != nil {
			t.Fatal(e)
		}
		p, _ := nativeWatchStartFixture(t, state, cold, 60, 1)
		h, e := claimNativeSignalWatch(ctx, state, p)
		if e != nil {
			t.Fatal(e)
		}
		if e = h.Close(); e != nil {
			t.Fatal(e)
		}
		before := followupStateSnapshot(t, state)
		history, e := s.ListNativeSignalWatchHistory(ctx, state)
		if e != nil || history.Coverage != "complete" || *history.ObservedCount != 2 || *history.ScannedCount != 2 || *history.UnconfirmedCount != 1 || *history.EndedCount != 1 || len(history.Ended) != 1 || len(history.Unconfirmed) != 1 || history.Ended[0].WatchID != start.WatchID || history.Unconfirmed[0].WatchID != p.WatchID || history.Unconfirmed[0].Status != "unconfirmed" {
			t.Fatal(history, e)
		}
		b, e := json.Marshal(history)
		if e != nil || strings.Contains(string(b), "review_digest") || strings.Contains(string(b), p.ReviewDigest) || strings.Contains(string(b), v.SourceURL) || strings.Contains(string(b), v.Match) || strings.Contains(string(b), state) {
			t.Fatal("history leaked private proof/source/path")
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
			t.Fatal("list mutated state")
		}
	})
}

func TestNativeSignalWatchHistoryTruncatedAndUnavailable(t *testing.T) {
	var views []NativeSignalWatchView
	for i := 1; i <= 30; i++ {
		views = append(views, NativeSignalWatchView{WatchID: fmt.Sprintf("watch_%064x", i), Status: "unconfirmed"})
	}
	observed := 30
	h := projectNativeSignalWatchHistory(views, &observed, "complete", nil)
	if h.Coverage != "partial" || *h.ObservedCount != 30 || *h.ScannedCount != 30 || *h.UnconfirmedCount != 30 || *h.EndedCount != 0 || len(h.Unconfirmed) != 24 || len(h.Gaps) == 0 {
		t.Fatal(h)
	}
	if h.Unconfirmed[0].WatchID != views[0].WatchID || h.Unconfirmed[23].WatchID != views[23].WatchID {
		t.Fatal("non-deterministic ordering", h)
	}
	unavailable := projectNativeSignalWatchHistory(views, &observed, "unavailable", []string{"bad private "})
	if unavailable.Coverage != "unavailable" || unavailable.ObservedCount != nil || unavailable.ScannedCount != nil || unavailable.UnconfirmedCount != nil || unavailable.EndedCount != nil || len(unavailable.Unconfirmed) != 0 || len(unavailable.Ended) != 0 || strings.Contains(strings.Join(unavailable.Gaps, " "), "private") {
		t.Fatal(unavailable)
	}
	duplicate := projectNativeSignalWatchHistory(append(views, views[0]), &observed, "partial", nil)
	if duplicate.Coverage != "unavailable" || len(duplicate.Unconfirmed) != 0 {
		t.Fatal(duplicate)
	}
}

func TestNativeSignalWatchHistoryActualBoundedScan(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()
	path, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.MkdirAll(path, 0700); e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC().Add(-time.Hour)
	// 129真实候选的最近修改顺序确定；有效ID但缺领取只得未知，不能伪造结束。
	for i := 1; i <= 129; i++ {
		name := filepath.Join(path, fmt.Sprintf("watch_%064x", i))
		if e = os.Mkdir(name, 0700); e != nil {
			t.Fatal(e)
		}
		stamp := now.Add(time.Duration(i) * time.Second)
		if e = os.Chtimes(name, stamp, stamp); e != nil {
			t.Fatal(e)
		}
	}
	before := followupStateSnapshot(t, state)
	h, e := (Service{}).ListNativeSignalWatchHistory(ctx, state)
	if e != nil || h.Coverage != "partial" || *h.ObservedCount != 129 || *h.ScannedCount != 128 || *h.UnconfirmedCount != 128 || *h.EndedCount != 0 || len(h.Unconfirmed) != 24 || len(h.Gaps) < 2 {
		t.Fatal(h, e)
	}
	if h.Unconfirmed[0].WatchID != fmt.Sprintf("watch_%064x", 2) {
		t.Fatal("oldest unexpectedly scanned", h.Unconfirmed[0])
	}
	for _, r := range h.Unconfirmed {
		if r.MandateID != "" || r.ChecksAttempted != nil || r.ChecksConfirmed != nil || r.LastRevision != 0 || r.Status != "unconfirmed" {
			t.Fatal("guessed detail", r)
		}
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("bounded scan wrote files")
	}
}
func TestNativeSignalWatchHistorySortAndSeparateLimits(t *testing.T) {
	base := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	mandate := "mandate_123456_AAAAAAAAAAAAAAAAAAAAAA"
	var rows []NativeSignalWatchView
	for i := 1; i <= 26; i++ {
		started := base.Add(time.Duration(i) * time.Minute)
		until := started.Add(time.Hour)
		max, a, b := 1, 1, 1
		rows = append(rows, NativeSignalWatchView{WatchID: fmt.Sprintf("watch_%064x", i), MandateID: mandate, BaseRevision: 1, LastRevision: 2, Status: "ended", ReviewDigest: "sensitive test proof", StartedAt: &started, Until: &until, MaxChecks: &max, ChecksAttempted: &a, ChecksConfirmed: &b, Reason: "budget", LastResult: personal.SignalSame})
		rows = append(rows, NativeSignalWatchView{WatchID: fmt.Sprintf("watch_%064x", i+100), MandateID: mandate, BaseRevision: 1, LastRevision: 2, Status: "unconfirmed", ReviewDigest: "sensitive test proof", StartedAt: &started, Until: &until, MaxChecks: &max, ChecksAttempted: &a, ChecksConfirmed: &b, Reason: "unknown", LastResult: personal.SignalSame})
	}
	rows = append(rows, NativeSignalWatchView{WatchID: fmt.Sprintf("watch_%064x", 999), Status: "unconfirmed"})
	n := len(rows)
	h := projectNativeSignalWatchHistory(rows, &n, "complete", nil)
	if h.Coverage != "partial" || *h.ScannedCount != 53 || *h.UnconfirmedCount != 27 || *h.EndedCount != 26 || len(h.Unconfirmed) != 24 || len(h.Ended) != 24 || h.Unconfirmed[0].WatchID != rows[len(rows)-1].WatchID || h.Ended[0].WatchID != fmt.Sprintf("watch_%064x", 26) || h.Unconfirmed[1].WatchID != fmt.Sprintf("watch_%064x", 126) {
		t.Fatal(h)
	}
	raw, e := json.Marshal(h)
	if e != nil || strings.Contains(string(raw), "sensitive test proof") || strings.Contains(string(raw), "review_digest") {
		t.Fatal("leaked proof")
	}
	rows[0].Reason = "private hidden malformed reason"
	h = projectNativeSignalWatchHistory(rows, &n, "complete", []string{"malformed /private/path"})
	raw, e = json.Marshal(h)
	if e != nil || strings.Contains(string(raw), "private") || *h.UnconfirmedCount != 28 || *h.EndedCount != 25 || h.Coverage != "partial" {
		t.Fatal(h, e)
	}
}
