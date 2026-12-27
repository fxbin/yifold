package app

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

func TestNativeSignalWatchTwoVirtualSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state, v := nativeActionFixture(t)
		ctx := t.Context()
		s := Service{}
		before := followupStateSnapshot(t, state)
		q := NativeSignalWatchRequest{MandateID: v.MandateID, Revision: v.Revision, DurationMinutes: 45, MaxChecks: 2}
		p, e := s.PreviewNativeSignalWatch(ctx, state, q)
		if e != nil || p.Status != "reviewable" || p.SourceURL != v.SourceURL || p.Match != v.Match || p.MaxChecks != 2 || p.ChecksPerformed != 0 || !p.Until.After(p.NextAt) {
			t.Fatal(p, e)
		}
		p2, e := s.PreviewNativeSignalWatch(ctx, state, q)
		if e != nil || p2.WatchID != p.WatchID || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
			t.Fatal(p2, e)
		}
		start := NativeSignalWatchStartRequest{NativeSignalWatchRequest: q, WatchID: p.WatchID, CreatedAt: p.CreatedAt, Until: p.Until, ValidUntil: p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowPublicRead: true}
		n := 0
		read := func(_ context.Context, url string) ([]byte, error) {
			n++
			if url != v.SourceURL {
				t.Fatal(url)
			}
			return []byte("notice January"), nil
		}
		bad := start
		bad.AllowPublicRead = false
		if _, e = watchNativeSignalTrack(ctx, state, bad, time.Now, waitNativeSignalWatch, read); e == nil || n != 0 {
			t.Fatal("missing consent")
		}
		result, e := watchNativeSignalTrack(ctx, state, start, time.Now, waitNativeSignalWatch, read)
		if e != nil || result.Status != "ended" || result.Reason != "budget" || result.ChecksAttempted == nil || *result.ChecksAttempted != 2 || result.ChecksConfirmed == nil || *result.ChecksConfirmed != 2 || n != 2 || result.LastResult != personal.SignalSame || result.LastRevision != v.Revision+2 {
			t.Fatal(result, e, n)
		}
		cold, e := s.ReadNativeSignalWatchStatus(ctx, state, start.WatchID)
		if e != nil || !reflect.DeepEqual(result, cold) {
			t.Fatal(result, cold, e)
		}
		if _, e = watchNativeSignalTrack(ctx, state, start, time.Now, waitNativeSignalWatch, read); e == nil || n != 2 {
			t.Fatal("replayed watch")
		}
		tracked, e := s.ReadNativeSignalTrackStatus(ctx, state, v.MandateID)
		if e != nil || tracked.Revision != v.Revision+2 || *tracked.ChecksPerformed != 2 {
			t.Fatal(tracked, e)
		}
	})
}

func nativeWatchStartFixture(t *testing.T, state string, v NativeSignalTrackView, mins, checks int) (NativeSignalWatchPreview, NativeSignalWatchStartRequest) {
	t.Helper()
	q := NativeSignalWatchRequest{MandateID: v.MandateID, Revision: v.Revision, DurationMinutes: mins, MaxChecks: checks}
	p, e := (Service{}).PreviewNativeSignalWatch(t.Context(), state, q)
	if e != nil {
		t.Fatal(e)
	}
	return p, NativeSignalWatchStartRequest{NativeSignalWatchRequest: q, WatchID: p.WatchID, CreatedAt: p.CreatedAt, Until: p.Until, ValidUntil: p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowPublicRead: true}
}

func TestNativeSignalWatchStopsAtFirstNonSame(t *testing.T) {
	for _, mode := range []string{"changed", "unavailable", "cancel_inflight"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				state, v := nativeActionFixture(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				s := Service{}
				_, start := nativeWatchStartFixture(t, state, v, 60, 2)
				n := 0
				read := func(context.Context, string) ([]byte, error) {
					n++
					switch mode {
					case "unavailable":
						return nil, errors.New("synthetic source unavailable")
					case "cancel_inflight":
						cancel()
					}
					return []byte("notice February"), nil
				}
				r, e := watchNativeSignalTrack(ctx, state, start, time.Now, waitNativeSignalWatch, read)
				if e != nil || n != 1 || r.ChecksAttempted == nil || *r.ChecksAttempted != 1 {
					t.Fatal(r, e, n)
				}
				cold, e := s.ReadNativeSignalWatchStatus(t.Context(), state, start.WatchID)
				if e != nil || !reflect.DeepEqual(r, cold) {
					t.Fatal(r, cold, e)
				}
				m, e := s.ReadNativeSignalTrackStatus(t.Context(), state, v.MandateID)
				if e != nil || m.Revision != v.Revision+1 || *m.ChecksPerformed != 1 {
					t.Fatal(m, e)
				}
				if mode == "cancel_inflight" {
					if r.Status != "unconfirmed" || r.Reason != "unknown" || *r.ChecksConfirmed != 0 || m.LastCheck.Result != personal.SignalPending || *m.TickAllowed {
						t.Fatal(r, m)
					}
				} else if r.Status != "ended" || r.Reason != mode || *r.ChecksConfirmed != 1 || m.LastCheck.Result != mode {
					t.Fatal(r, m)
				}
				if _, e = watchNativeSignalTrack(t.Context(), state, start, time.Now, waitNativeSignalWatch, read); e == nil || n != 1 {
					t.Fatal("replay")
				}
			})
		})
	}
}

func TestNativeSignalWatchWaitingStopControlsAndDeadline(t *testing.T) {
	for _, mode := range []string{"cancelled", "control_changed", "source_lost", "elapsed"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				state, v := nativeActionFixture(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				s := Service{}
				minutes := 60
				if mode == "elapsed" {
					minutes = 1
				}
				_, start := nativeWatchStartFixture(t, state, v, minutes, 2)
				n := 0
				waits := 0
				read := func(context.Context, string) ([]byte, error) {
					n++
					if n != 1 {
						t.Fatal("unexpected next round")
					}
					return []byte("notice January"), nil
				}
				wait := func(ctx context.Context, d time.Duration) error {
					waits++
					if waits == 1 {
						switch mode {
						case "cancelled":
							cancel()
							return ctx.Err()
						case "control_changed":
							r, e := s.ControlNativeSignalTrack(ctx, state, NativeSignalTrackControlRequest{v.MandateID, v.Revision + 1, "pause"})
							if e != nil || r.Status != "applied" {
								t.Fatal(r, e)
							}
						case "source_lost":
							l, e := s.ListPersonalMemory(ctx, state, "explorer")
							if e != nil {
								t.Fatal(e)
							}
							q := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: l.BaseDigest, Action: "withdraw", ID: v.RecordID}
							p, e := s.PreviewPersonalMemoryChange(ctx, state, q)
							if e != nil {
								t.Fatal(e)
							}
							if _, e = s.ConfirmPersonalMemoryChange(ctx, state, q, p.ReviewDigest); e != nil {
								t.Fatal(e)
							}
						}
					}
					return waitNativeSignalWatch(ctx, d)
				}
				result, e := watchNativeSignalTrack(ctx, state, start, time.Now, wait, read)
				if e != nil || result.Status != "ended" || result.Reason != mode || n != 1 || *result.ChecksAttempted != 1 || *result.ChecksConfirmed != 1 {
					t.Fatal(result, e, n)
				}
				cold, e := s.ReadNativeSignalWatchStatus(t.Context(), state, start.WatchID)
				if e != nil || !reflect.DeepEqual(result, cold) {
					t.Fatal(result, cold, e)
				}
			})
		})
	}
}

func TestNativeSignalWatchPreviewBoundsAndCrashClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state, v := nativeActionFixture(t)
		s := Service{}
		ctx := t.Context()
		qs := []NativeSignalWatchRequest{{v.MandateID, v.Revision, 1441, 1}, {v.MandateID, v.Revision, 1, 4}, {v.MandateID, v.Revision, 1, 9}, {v.MandateID, v.Revision + 1, 1, 1}}
		for _, q := range qs {
			if _, e := s.PreviewNativeSignalWatch(ctx, state, q); e == nil {
				t.Fatal("unsafe budget", q)
			}
		}
		tick, e := checkNativeSignalTrack(ctx, state, NativeSignalTrackCheckRequest{v.MandateID, v.Revision, true}, time.Now, func(context.Context, string) ([]byte, error) { return []byte("notice January"), nil })
		if e != nil || tick.Status != "applied" || tick.View == nil {
			t.Fatal(tick, e)
		}
		if _, e = s.PreviewNativeSignalWatch(ctx, state, NativeSignalWatchRequest{v.MandateID, tick.NewRevision, 15, 1}); e == nil {
			t.Fatal("no due within interval")
		}
		p, start := nativeWatchStartFixture(t, state, *tick.View, 1440, 1)
		if !p.Until.Equal(*v.Until) {
			t.Fatal("unclipped", p)
		}
		bad := start
		bad.Until = bad.Until.Add(time.Minute)
		noRead := func(context.Context, string) ([]byte, error) { t.Fatal("unapproved read"); return nil, nil }
		if _, e = watchNativeSignalTrack(ctx, state, bad, time.Now, waitNativeSignalWatch, noRead); e == nil {
			t.Fatal("modified deadline accepted")
		}
		h, e := claimNativeSignalWatch(ctx, state, p)
		if e != nil {
			t.Fatal(e)
		}
		if e = h.Close(); e != nil {
			t.Fatal(e)
		}
		cold, e := s.ReadNativeSignalWatchStatus(ctx, state, p.WatchID)
		if e != nil || cold.Status != "unconfirmed" {
			t.Fatal(cold, e)
		}
		if _, e = s.PreviewNativeSignalWatch(ctx, state, start.NativeSignalWatchRequest); e == nil {
			t.Fatal("new preview of consumed slot")
		}
		if _, e = watchNativeSignalTrack(ctx, state, start, time.Now, waitNativeSignalWatch, noRead); e == nil {
			t.Fatal("crash claim resumed")
		}
	})
}

func TestNativeSignalWatchConcurrentSameRevision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state, v := nativeActionFixture(t)
		ctx := t.Context()
		_, start := nativeWatchStartFixture(t, state, v, 15, 1)
		entered := make(chan struct{})
		release := make(chan struct{})
		done := make(chan NativeSignalWatchView, 1)
		errs := make(chan error, 1)
		go func() {
			r, e := watchNativeSignalTrack(ctx, state, start, time.Now, waitNativeSignalWatch, func(context.Context, string) ([]byte, error) {
				close(entered)
				<-release
				return []byte("notice January"), nil
			})
			done <- r
			errs <- e
		}()
		<-entered
		_, e := watchNativeSignalTrack(ctx, state, start, time.Now, waitNativeSignalWatch, func(context.Context, string) ([]byte, error) { t.Error("duplicate actual dispatch"); return nil, nil })
		close(release)
		r, firstErr := <-done, <-errs
		if e == nil || firstErr != nil || r.Status != "ended" || *r.ChecksConfirmed != 1 {
			t.Fatal(e, r, firstErr)
		}
	})
}

func TestNativeSignalWatchDoesNotCatchUpMissedSlotsOrRestartZeroCheckStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		s := Service{}
		state, v, _ := nativePastActionFixture(t)
		_, start := nativeWatchStartFixture(t, state, v, 1, 2)
		n := 0
		read := func(context.Context, string) ([]byte, error) { n++; return []byte("notice January"), nil }
		r, e := watchNativeSignalTrack(ctx, state, start, time.Now, waitNativeSignalWatch, read)
		if e != nil || r.Reason != "elapsed" || r.Status != "ended" || n != 1 || *r.ChecksAttempted != 1 {
			t.Fatal(r, e, n)
		}
		cold, e := s.ReadNativeSignalTrackStatus(ctx, state, v.MandateID)
		if e != nil || cold.LastCheck == nil || cold.Revision != v.Revision+1 || cold.LastCheck.At.Before(*r.StartedAt) {
			t.Fatal(cold, e)
		}
		if cold.Phase != "waiting" {
			t.Fatal("expected no catch-up", cold)
		}
		_, second := nativeWatchStartFixture(t, state, cold, 60, 1)
		child, cancel := context.WithCancel(ctx)
		defer cancel()
		stop, e := watchNativeSignalTrack(child, state, second, time.Now, func(ctx context.Context, _ time.Duration) error { cancel(); return ctx.Err() }, read)
		if e != nil || stop.Status != "ended" || stop.Reason != "cancelled" || *stop.ChecksAttempted != 0 || *stop.ChecksConfirmed != 0 || n != 1 {
			t.Fatal(stop, e, n)
		}
		if _, e = s.PreviewNativeSignalWatch(ctx, state, second.NativeSignalWatchRequest); e == nil {
			t.Fatal("zero-check consumed slot restarted")
		}
		if _, e = watchNativeSignalTrack(ctx, state, second, time.Now, waitNativeSignalWatch, read); e == nil || n != 1 {
			t.Fatal("zero-check replay")
		}
	})
}
