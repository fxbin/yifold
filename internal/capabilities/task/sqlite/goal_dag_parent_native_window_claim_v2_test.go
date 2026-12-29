package sqlite

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
)

func b356PersistSelected(t *testing.T, pin GoalDAGParentCapacityPinV1, parent task.Task, p task.GoalDAGNativeWindowPolicyV2) task.Task {
	t.Helper()
	declared := b347Declare(t, pin, parent, p, time.Now().UTC())
	selected, _ := b347Candidate(t, declared, time.Now().UTC())
	out, e := CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, declared, selected)
	if e != nil || !out.Confirmed {
		t.Fatal("actual selected", e)
	}
	return out.Current
}
func b356Claim(t *testing.T, p task.Task) task.Task {
	t.Helper()
	v := b193View(t, p)
	at := time.Now().UTC()
	c, e := task.PreviewGoalDAGNativeWindowClaimV2(p, v.HeadDigest, v.WindowSelectionV2.Nodes[len(v.WindowClaimsV2)].TaskID, at)
	if e != nil {
		t.Fatal(e)
	}
	n, e := task.ClaimGoalDAGNativeWindowMemberV2(p, v.HeadDigest, c, at)
	if e != nil {
		t.Fatal(e)
	}
	return n
}

func TestB356ActualNativeWindowReservations(t *testing.T) {
	path, pin, parent, p, ids := b347FourOriginal(t)
	row := b356PersistSelected(t, pin, parent, p)
	for i := range 2 {
		before, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		next := b356Claim(t, row)
		for _, op := range []func() error{
			func() error { _, e := CommitGoalDAGParentCapacityV1(t.Context(), pin, row, next); return e },
			func() error {
				_, e := CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, row, next)
				return e
			},
			func() error { _, e := CommitGoalDAGNativeWindowDeclarationV2(t.Context(), pin, row, next); return e },
		} {
			if op() == nil {
				t.Fatal("old CAS adopted native claim")
			}
		}
		if after, e := os.ReadFile(path); e != nil || !bytes.Equal(before, after) {
			t.Fatal("old denial changed parent")
		}
		out, e := CommitGoalDAGNativeWindowClaimV2(t.Context(), pin, row, next)
		if e != nil || !out.Confirmed || !reflect.DeepEqual(out.Current, next) {
			t.Fatal("actual native reservation CAS", e)
		}
		v := b193View(t, next)
		if v.Sequence != uint64(3+i) || v.ActiveSlots != i+1 || v.ClaimedModelRequests != uint64(4*(i+1)) || len(v.WindowClaimsV2) != i+1 || len(v.Claims) != 0 || v.NativeScope != nil || v.SharedOutput != nil {
			t.Fatal("reservation-only actual native view")
		}
		cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, v.HeadDigest)
		if e != nil || !reflect.DeepEqual(cold, next) {
			t.Fatal("exact cold original claim", e)
		}
		saved, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = CommitGoalDAGNativeWindowClaimV2(t.Context(), pin, row, next); e == nil {
			t.Fatal("replay")
		}
		if after, e := os.ReadFile(path); e != nil || !bytes.Equal(saved, after) {
			t.Fatal("replay changed parent")
		}
		row = cold
	}
	v := b193View(t, row)
	for _, id := range ids[2:] {
		if _, e := task.PreviewGoalDAGNativeWindowClaimV2(row, v.HeadDigest, id, time.Now().UTC()); e == nil {
			t.Fatal("dependent claimed")
		}
	}
	entries, e := os.ReadDir(filepath.Dir(path))
	if e != nil || len(entries) != 1 || entries[0].Name() != "tasks.db" {
		t.Fatal("child/ledger file or sidecars")
	}
	t.Logf("actual parent native seq4, 2 original root reservations, reserved slots=%d max-model-reservation=%d; no child/ledger", v.ActiveSlots, v.ClaimedModelRequests)
}

func TestB356NativeWindowClaimLossAndConcurrency(t *testing.T) {
	t.Run("one slot original lost ack", func(t *testing.T) {
		path, pin, parent, p, _ := b341Stored(t)
		selected := b356PersistSelected(t, pin, parent, p)
		next := b356Claim(t, selected)
		out, e := commitGoalDAGNativeWindowClaimObservedV2(t.Context(), pin, selected, next, func() error { return errors.New("synthetic lost ack") })
		if !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != next.Revision {
			t.Fatal("actual unknown outcome", e)
		}
		cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, out.AttemptedHead)
		if e != nil || !reflect.DeepEqual(cold, next) {
			t.Fatal("historical retained original", e)
		}
		v := b193View(t, cold)
		if len(v.WindowClaimsV2) != 1 || v.ActiveSlots != 1 || v.WindowClaimsV2[0].Claim.RemainingOwedEvents != 2 {
			t.Fatal("cap1 claim facts")
		}
		before, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = CommitGoalDAGNativeWindowClaimV2(t.Context(), pin, selected, next); e == nil {
			t.Fatal("unknown replay")
		}
		if after, e := os.ReadFile(path); e != nil || !bytes.Equal(before, after) {
			t.Fatal("replay changed historical row")
		}
	})
	t.Run("concurrent one original exact CAS", func(t *testing.T) {
		_, pin, parent, p, _ := b341Stored(t)
		selected := b356PersistSelected(t, pin, parent, p)
		next := b356Claim(t, selected)
		var wg sync.WaitGroup
		start := make(chan struct{})
		rs := make(chan bool, 2)
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				out, e := CommitGoalDAGNativeWindowClaimV2(context.Background(), pin, selected, next)
				rs <- e == nil && out.Confirmed
			}()
		}
		close(start)
		wg.Wait()
		close(rs)
		count := 0
		for v := range rs {
			if v {
				count++
			}
		}
		if count != 1 {
			t.Fatal("not exactly one confirmed", count)
		}
		cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, b193View(t, next).HeadDigest)
		if e != nil || !reflect.DeepEqual(cold, next) {
			t.Fatal("original actual concurrent row", e)
		}
	})
}

func TestB356NativeWindowClaimExpiry(t *testing.T) {
	for _, post := range []bool{false, true} {
		name := "before"
		if post {
			name = "after"
		}
		t.Run(name, func(t *testing.T) {
			path, pin, parent, p, _ := b341Stored(t)
			p.ExpiresAt = time.Now().UTC().Add(7 * time.Second)
			p.Digest, _ = p.ExpectedDigest()
			selected := b356PersistSelected(t, pin, parent, p)
			next := b356Claim(t, selected)
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			cross := func() {
				if d := time.Until(p.ExpiresAt); d > 0 {
					time.Sleep(d + 20*time.Millisecond)
				}
			}
			if !post {
				cross()
				out, e := CommitGoalDAGNativeWindowClaimV2(t.Context(), pin, selected, next)
				if after, re := os.ReadFile(path); e == nil || out.Confirmed || out.AttemptedRevision != 0 || re != nil || !bytes.Equal(before, after) {
					t.Fatal("expired precommit claim")
				}
				return
			}
			called := false
			out, e := commitGoalDAGNativeWindowClaimObservedV2(t.Context(), pin, selected, next, func() error {
				called = true
				if !time.Now().Before(p.ExpiresAt) {
					return errors.New("late fixture")
				}
				cross()
				return nil
			})
			if !called || time.Now().Before(p.ExpiresAt) || !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != next.Revision {
				t.Fatal("expired committed claim confirmed", e)
			}
			cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, out.AttemptedHead)
			if e != nil || !reflect.DeepEqual(cold, next) {
				t.Fatal("historical original claim unavailable", e)
			}
			b, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = CommitGoalDAGNativeWindowClaimV2(t.Context(), pin, selected, next); e == nil {
				t.Fatal("expired replay")
			}
			if a, e := os.ReadFile(path); e != nil || !bytes.Equal(a, b) {
				t.Fatal("expired replay changed row")
			}
		})
	}
}

func TestB356ClaimEventFreshnessUnderStillLivePolicy(t *testing.T) {
	path, pin, parent, p, _ := b341StoredReviewAge(t, task.GoalDAGParentCapacityMaxActivationDelayV1-12*time.Second)
	declared := b347Declare(t, pin, parent, p, p.ApprovedAt.Add(time.Second))
	selected, _ := b347Candidate(t, declared, p.ApprovedAt.Add(2*time.Second))
	a, e := CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, declared, selected)
	if e != nil || !a.Confirmed {
		t.Fatal("actual historical selection", e)
	}
	v := b193View(t, selected)
	at := p.ApprovedAt.Add(3 * time.Second)
	c, e := task.PreviewGoalDAGNativeWindowClaimV2(selected, v.HeadDigest, v.WindowSelectionV2.Nodes[0].TaskID, at)
	if e != nil {
		t.Fatal(e)
	}
	stale, e := task.ClaimGoalDAGNativeWindowMemberV2(selected, v.HeadDigest, c, at)
	if e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if d := time.Until(at.Add(task.GoalDAGParentCapacityMaxActivationDelayV1)); d > 0 {
		time.Sleep(d + 20*time.Millisecond)
	}
	if !time.Now().Before(p.ExpiresAt) {
		t.Fatal("fixture policy expired")
	}
	out, e := CommitGoalDAGNativeWindowClaimV2(t.Context(), pin, selected, stale)
	if after, re := os.ReadFile(path); e == nil || out.Confirmed || out.AttemptedRevision != 0 || re != nil || !bytes.Equal(before, after) {
		t.Fatal("stale claim native CAS")
	}
	fresh := b356Claim(t, selected)
	out, e = CommitGoalDAGNativeWindowClaimV2(t.Context(), pin, selected, fresh)
	if e != nil || !out.Confirmed || !reflect.DeepEqual(out.Current, fresh) {
		t.Fatal("fresh claim under already valid declared policy", e)
	}
}
