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
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func b373Claimed(t *testing.T, pin GoalDAGParentCapacityPinV1, parent task.Task, policy task.GoalDAGNativeWindowPolicyV2) task.Task {
	t.Helper()
	row := b356PersistSelected(t, pin, parent, policy)
	n := len(b193View(t, row).WindowSelectionV2.Nodes)
	for range n {
		next := b356Claim(t, row)
		out, e := CommitGoalDAGNativeWindowClaimV2(t.Context(), pin, row, next)
		if e != nil || !out.Confirmed {
			t.Fatal("actual original claim", e)
		}
		row = out.Current
	}
	return row
}
func b373SyntheticGrant(t *testing.T, row task.Task, issued, approved, expires time.Time) contract.ScopedPermissionGrantV1 {
	t.Helper()
	v := b193View(t, row)
	r, e := task.PreviewGoalDAGNativeWindowSelectedRosterV2(row, v.HeadDigest, issued)
	if e != nil {
		t.Fatal(e)
	}
	n := uint64(len(v.WindowClaimsV2))
	f, e := task.PreviewGoalDAGNativeWindowScopeFeasibilityV2(row, v.HeadDigest, r, contract.ScopedPermissionBudgetV1{MaxActions: n, MaxPatchBytes: 64 * n, MaxSinglePatchBytes: 64}, issued, expires)
	if e != nil {
		t.Fatal(e)
	}
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: f.ScopeKind, ScopeID: f.ScopeID, ScopeRevision: f.ScopeRevision, ScopeAnchorDigest: f.ScopeAnchorDigest, IssuedAt: f.IssuedAt, ExpiresAt: f.ExpiresAt, Subjects: f.Subjects, PatchRoots: f.PatchRoots, Budget: f.Budget}
	d, e := review.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	g := contract.ScopedPermissionGrantV1{Version: 1, GrantID: domain.NewID("grant"), OwnerScopeDigest: b193Digest(9301), PrincipalDigest: b193Digest(9302), Review: review, ReviewDigest: d, ConsentID: domain.NewID("consent"), ConsentProofDigest: b193Digest(9303), ApprovedAt: approved}
	if g.Validate() != nil {
		t.Fatal("synthetic grant contract invalid")
	}
	return g
}
func b373Issue(t *testing.T, row task.Task, g contract.ScopedPermissionGrantV1, at time.Time) task.Task {
	t.Helper()
	v := b193View(t, row)
	issue, e := task.PreviewGoalDAGNativeWindowScopeIssueV2(row, v.HeadDigest, g, at)
	if e != nil {
		t.Fatal(e)
	}
	next, e := task.RecordGoalDAGNativeWindowScopeIssueIntentV2(row, v.HeadDigest, issue, at)
	if e != nil {
		t.Fatal(e)
	}
	return next
}

func TestB373ActualNativeWindowScopeIssueOnly(t *testing.T) {
	path, pin, parent, policy, _ := b347FourOriginal(t)
	row := b373Claimed(t, pin, parent, policy)
	at := time.Now().UTC()
	g := b373SyntheticGrant(t, row, at, at, at.Add(time.Minute))
	next := b373Issue(t, row, g, at)
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	for _, op := range []func() error{
		func() error { _, e := CommitGoalDAGParentCapacityV1(t.Context(), pin, row, next); return e },
		func() error { _, e := CommitGoalDAGNativeWindowClaimV2(t.Context(), pin, row, next); return e },
		func() error {
			_, e := CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, row, next)
			return e
		},
	} {
		if op() == nil {
			t.Fatal("old CAS adopted issue intent")
		}
	}
	if after, e := os.ReadFile(path); e != nil || !bytes.Equal(before, after) {
		t.Fatal("old denial changed parent")
	}
	out, e := CommitGoalDAGNativeWindowScopeIssueIntentV2(t.Context(), pin, row, next)
	if e != nil || !out.Confirmed || !reflect.DeepEqual(out.Current, next) {
		t.Fatal("actual exact selected native issue CAS", e)
	}
	v := b193View(t, next)
	prev := b193View(t, row)
	if v.Sequence != 5 || v.WindowScopeIssueV2 == nil || v.WindowScopeIssueV2.EventHash != v.HeadDigest || v.ActiveSlots != prev.ActiveSlots || v.ClaimedModelRequests != prev.ClaimedModelRequests || !reflect.DeepEqual(v.WindowClaimsV2, prev.WindowClaimsV2) || v.NativeScope != nil || v.SharedOutput != nil || !v.ReviewOnly {
		t.Fatal("actual factual-only intent")
	}
	cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, next) {
		t.Fatal("cold exact factual intent", e)
	}
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = CommitGoalDAGNativeWindowScopeIssueIntentV2(t.Context(), pin, row, next); e == nil {
		t.Fatal("duplicate")
	}
	if after, e := os.ReadFile(path); e != nil || !bytes.Equal(b, after) {
		t.Fatal("duplicate changed parent")
	}
	entries, e := os.ReadDir(filepath.Dir(path))
	if e != nil || len(entries) != 1 || entries[0].Name() != "tasks.db" {
		t.Fatal("physical ledger/child/sidecar created")
	}
	t.Log("actual original native seq4→5 factual synthetic intent, no ledger/child/effect")
}

func TestB373ActualIssueUnknownAndConcurrency(t *testing.T) {
	t.Run("ack lost", func(t *testing.T) {
		path, pin, parent, policy, _ := b347FourOriginal(t)
		row := b373Claimed(t, pin, parent, policy)
		at := time.Now().UTC()
		next := b373Issue(t, row, b373SyntheticGrant(t, row, at, at, at.Add(time.Minute)), at)
		out, e := commitGoalDAGNativeWindowScopeIssueObservedV2(t.Context(), pin, row, next, func() error { return errors.New("synthetic ack loss") })
		if !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != next.Revision {
			t.Fatal("unknown issue", e)
		}
		cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, out.AttemptedHead)
		if e != nil || !reflect.DeepEqual(cold, next) {
			t.Fatal("historical original intent unavailable", e)
		}
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = CommitGoalDAGNativeWindowScopeIssueIntentV2(t.Context(), pin, row, next); e == nil {
			t.Fatal("unknown replay")
		}
		if a, e := os.ReadFile(path); e != nil || !bytes.Equal(a, b) {
			t.Fatal("unknown replay mutated")
		}
		entries, e := os.ReadDir(filepath.Dir(path))
		if e != nil || len(entries) != 1 || entries[0].Name() != "tasks.db" {
			t.Fatal("unknown physical side effect")
		}
	})
	t.Run("concurrent exact source", func(t *testing.T) {
		_, pin, parent, policy, _ := b347FourOriginal(t)
		row := b373Claimed(t, pin, parent, policy)
		at := time.Now().UTC()
		next := b373Issue(t, row, b373SyntheticGrant(t, row, at, at, at.Add(time.Minute)), at)
		var wg sync.WaitGroup
		start := make(chan struct{})
		res := make(chan bool, 2)
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				out, e := CommitGoalDAGNativeWindowScopeIssueIntentV2(context.Background(), pin, row, next)
				res <- out.Confirmed && e == nil
			}()
		}
		close(start)
		wg.Wait()
		close(res)
		n := 0
		for v := range res {
			if v {
				n++
			}
		}
		if n != 1 {
			t.Fatal("not exactly one confirmed", n)
		}
		cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, b193View(t, next).HeadDigest)
		if e != nil || !reflect.DeepEqual(cold, next) {
			t.Fatal("exact original concurrent row", e)
		}
	})
}
func TestB373ActualGrantTTLBeforeAfterCommit(t *testing.T) {
	for _, post := range []bool{false, true} {
		name := "before"
		if post {
			name = "after"
		}
		t.Run(name, func(t *testing.T) {
			path, pin, parent, policy, _ := b347FourOriginal(t)
			row := b373Claimed(t, pin, parent, policy)
			at := time.Now().UTC()
			ttl := 7 * time.Second
			if post {
				ttl = 45 * time.Second
			}
			expires := at.Add(ttl)
			next := b373Issue(t, row, b373SyntheticGrant(t, row, at, at, expires), at)
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			cross := func() {
				if d := time.Until(expires); d > 0 {
					time.Sleep(d + 20*time.Millisecond)
				}
			}
			if !post {
				cross()
				out, e := CommitGoalDAGNativeWindowScopeIssueIntentV2(t.Context(), pin, row, next)
				if a, re := os.ReadFile(path); e == nil || out.Confirmed || out.AttemptedRevision != 0 || re != nil || !bytes.Equal(before, a) {
					t.Fatal("expired grant precommit admitted")
				}
				return
			}
			called, coldExact := false, false
			var entered time.Time
			expectedHead := b193View(t, next).HeadDigest
			out, e := commitGoalDAGNativeWindowScopeIssueObservedV2(t.Context(), pin, row, next, func() error {
				called = true
				entered = time.Now().UTC()
				if !entered.Before(expires) {
					return errors.New("fixture late before callback")
				}
				observed, oe := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, expectedHead)
				coldExact = oe == nil && reflect.DeepEqual(observed, next)
				if !coldExact {
					return errors.New("fixture postcommit exact cold row unavailable")
				}
				t.Logf("actual postcommit callback entered at elapsed=%s TTL=%s exact committed row=true", entered.Sub(at), ttl)
				cross()
				return nil
			})
			finished := time.Now().UTC()
			if !called || !coldExact || entered.IsZero() || !entered.Before(expires) || finished.Before(expires) || !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != next.Revision || out.AttemptedHead != expectedHead {
				// Independent forensic observation inside this disposable fresh fixture;
				// no retry or write even if the native outcome was precommit/unknown.
				original, oe := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, row.ID, row.Revision, b193View(t, row).HeadDigest)
				attempted, ae := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, expectedHead)
				currentBytes, re := os.ReadFile(path)
				t.Fatalf("postcommit expiry not observed: called=%t coldExact=%t elapsed=%s TTL=%s expired=%t attemptedRevision=%d confirmed=%t originalExact=%t nextExact=%t beforeBytesExact=%t err=%v", called, coldExact, finished.Sub(at), ttl, !finished.Before(expires), out.AttemptedRevision, out.Confirmed, oe == nil && reflect.DeepEqual(original, row), ae == nil && reflect.DeepEqual(attempted, next), re == nil && bytes.Equal(currentBytes, before), e)
			}
			t.Logf("actual postcommit TTL crossed elapsed=%s; exact original attempt retained unconfirmed", finished.Sub(at))
			cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, out.AttemptedHead)
			if e != nil || !reflect.DeepEqual(cold, next) {
				t.Fatal("historical exact intent", e)
			}
			b, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = CommitGoalDAGNativeWindowScopeIssueIntentV2(t.Context(), pin, row, next); e == nil {
				t.Fatal("expired replay")
			}
			if a, e := os.ReadFile(path); e != nil || !bytes.Equal(a, b) {
				t.Fatal("expired replay mutation")
			}
		})
	}
}

// Actual native CAS crosses original scope-review age while grant expiry,
// original mandate, policy, approval age and fresh intent age remain live.
func TestB373ActualScopeReviewAgeNotApprovalAge(t *testing.T) {
	path, pin, parent, policy, _ := b341StoredReviewAge(t, task.GoalDAGParentCapacityMaxActivationDelayV1-15*time.Second)
	declared := b347Declare(t, pin, parent, policy, policy.ApprovedAt.Add(time.Second))
	selected, _ := b347Candidate(t, declared, policy.ApprovedAt.Add(2*time.Second))
	out, e := CommitGoalDAGNativeWindowInitialSelectionV2(t.Context(), pin, declared, selected)
	if e != nil || !out.Confirmed {
		t.Fatal("historical selection", e)
	}
	v := b193View(t, selected)
	at := policy.ApprovedAt.Add(3 * time.Second)
	c, e := task.PreviewGoalDAGNativeWindowClaimV2(selected, v.HeadDigest, v.WindowSelectionV2.Nodes[0].TaskID, at)
	if e != nil {
		t.Fatal(e)
	}
	row, e := task.ClaimGoalDAGNativeWindowMemberV2(selected, v.HeadDigest, c, at)
	if e != nil {
		t.Fatal(e)
	}
	out, e = CommitGoalDAGNativeWindowClaimV2(t.Context(), pin, selected, row)
	if e != nil || !out.Confirmed {
		t.Fatal("historical claim", e)
	}
	issued := policy.ApprovedAt.Add(4 * time.Second)
	approved := issued.Add(5 * time.Second)
	issueAt := approved.Add(time.Second)
	g := b373SyntheticGrant(t, row, issued, approved, time.Now().UTC().Add(5*time.Minute))
	next := b373Issue(t, row, g, issueAt)
	called := false
	out, e = commitGoalDAGNativeWindowScopeIssueObservedV2(t.Context(), pin, row, next, func() error {
		called = true
		boundary := issued.Add(task.GoalDAGParentCapacityMaxActivationDelayV1)
		if !time.Now().Before(boundary) {
			return errors.New("fixture review already old")
		}
		time.Sleep(time.Until(boundary) + 20*time.Millisecond)
		now := time.Now().UTC()
		if now.Sub(issued) <= task.GoalDAGParentCapacityMaxActivationDelayV1 || now.Sub(approved) > task.GoalDAGParentCapacityMaxActivationDelayV1 || now.Sub(issueAt) > task.GoalDAGParentCapacityMaxActivationDelayV1 || !g.Review.ActiveAt(now) || !now.Before(policy.ExpiresAt) {
			return errors.New("fixture crossed unrelated bound")
		}
		return nil
	})
	now := time.Now().UTC()
	if !called || now.Sub(issued) <= task.GoalDAGParentCapacityMaxActivationDelayV1 || now.Sub(approved) > task.GoalDAGParentCapacityMaxActivationDelayV1 || !g.Review.ActiveAt(now) || !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != next.Revision {
		t.Fatal("scope review age not independently enforced", e)
	}
	cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, out.AttemptedHead)
	if e != nil || !reflect.DeepEqual(cold, next) {
		t.Fatal("historical issue lost", e)
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = CommitGoalDAGNativeWindowScopeIssueIntentV2(t.Context(), pin, row, next); e == nil {
		t.Fatal("old issue replay")
	}
	if after, e := os.ReadFile(path); e != nil || !bytes.Equal(before, after) {
		t.Fatal("old issue replay changed bytes")
	}
}
