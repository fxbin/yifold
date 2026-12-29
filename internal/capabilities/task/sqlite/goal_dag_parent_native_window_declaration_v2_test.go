package sqlite

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// Actual original persisted schema10 parent, two-node dependency graph, cap1.
// Policy is a synthetic reviewed *shape*, never actual user consent.
func b341Stored(t *testing.T) (string, GoalDAGParentCapacityPinV1, task.Task, task.GoalDAGNativeWindowPolicyV2, []task.ID) {
	t.Helper()
	return b341StoredReviewAge(t, 0)
}
func b341StoredReviewAge(t *testing.T, age time.Duration) (string, GoalDAGParentCapacityPinV1, task.Task, task.GoalDAGNativeWindowPolicyV2, []task.ID) {
	t.Helper()
	var path string
	var pin GoalDAGParentCapacityPinV1
	var original, old task.Task
	var ids []task.ID
	var activateAt, approvedAt time.Time
	if age == 0 {
		path, pin, original, old, ids = b193Stored(t)
		activateAt = old.UpdatedAt
		approvedAt = old.GoalDAGParentAuthority.Mandate.ApprovedAt
	} else {
		original, old, ids = b193Fixture(t)
		approvedAt = time.Now().UTC().Add(-age)
		activateAt = approvedAt.Add(time.Second)
		original.CreatedAt = approvedAt.Add(-2 * time.Second)
		original.UpdatedAt = original.CreatedAt
		dir, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		dir = filepath.Join(dir, "private")
		if e = os.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
		path = filepath.Join(dir, "tasks.db")
		store, e := Open(t.Context(), path, false)
		if e != nil {
			t.Fatal(e)
		}
		if e = store.Create(t.Context(), original); e != nil {
			t.Fatal(e)
		}
		if e = store.Close(); e != nil {
			t.Fatal(e)
		}
		info, e := os.Lstat(path)
		if e != nil {
			t.Fatal(e)
		}
		pin, e = ObserveGoalDAGParentCapacityPinV1(path, info)
		if runtime.GOOS == "windows" {
			if e == nil {
				t.Fatal("unsupported native parent pin accepted")
			}
			t.Skip("existing unsupported Windows native parent")
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	m := old.GoalDAGParentAuthority.Mandate
	g, e := m.Graph.Normalize()
	if e != nil {
		t.Fatal(e)
	}
	for i := range g.Nodes {
		if g.Nodes[i].TaskID == ids[1] {
			g.Nodes[i].DependsOn = []task.ID{ids[0]}
		}
	}
	if age != 0 {
		g.ParentTaskDigest, e = task.GoalDAGChildTaskDigestV1(original)
		if e != nil {
			t.Fatal(e)
		}
	}
	m, e = task.NewGoalDAGParentCapacityMandateV1(g, m.Principal, m.ApprovalReceiptDigest, approvedAt, m.ExpiresAt)
	if e != nil {
		t.Fatal(e)
	}
	parent, e := task.ActivateGoalDAGParentCapacityV1(original, m, activateAt)
	if e != nil {
		t.Fatal(e)
	}
	parent = b193Commit(t, pin, original, parent)
	var members []task.GoalDAGParentNativeMemberV1
	for i, n := range m.Graph.Nodes {
		nd, e := n.Digest()
		if e != nil {
			t.Fatal(e)
		}
		for j, role := range []string{"worker", "reviewer"} {
			var leaf *task.GoalDAGReviewedPatchLeafV1
			if j == 0 {
				leaf = &task.GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
			}
			members = append(members, task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: role, ConfigFingerprint: b193Digest(1100 + i*2 + j), ToolManifestDigest: b193Digest(1200 + i*2 + j)}, CreationEventID: domain.NewID("evt"), NodeDigest: nd, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: 2, PatchLeaf: leaf})
		}
	}
	now := time.Now().UTC()
	policyApprovedAt := now
	if age != 0 {
		policyApprovedAt = approvedAt.Add(2 * time.Second)
	}
	p, e := task.NewGoalDAGNativeWindowPolicyV2(m, b193Digest(1300), m.Principal, policyApprovedAt, now.Add(20*time.Minute), 2, 20, members)
	if e != nil {
		t.Fatal(e)
	}
	first, e := task.PreviewGoalDAGNativeWindowV2(parent, p, nil, now)
	if e != nil || len(first.Nodes) != 1 || first.Nodes[0].TaskID != ids[0] {
		t.Fatal("actual original prospective policy invalid", e)
	}
	return path, pin, parent, p, ids
}

func TestB341WindowDeclarationActualCAS(t *testing.T) {
	path, pin, parent, p, ids := b341Stored(t)
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	next, e := task.DeclareGoalDAGNativeWindowV2(parent, b193View(t, parent).HeadDigest, p, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	if out, e := CommitGoalDAGParentCapacityV1(t.Context(), pin, parent, next); e == nil || out.Confirmed {
		t.Fatal("old CAS accepted native window")
	}
	if b, e := os.ReadFile(path); e != nil || !bytes.Equal(b, before) {
		t.Fatal("old denial modified DB", e)
	}
	out, e := CommitGoalDAGNativeWindowDeclarationV2(t.Context(), pin, parent, next)
	if e != nil || !out.Confirmed || !reflect.DeepEqual(out.Current, next) {
		t.Fatal("actual declaration CAS", e)
	}
	v := b193View(t, next)
	if v.WindowV2 == nil || v.WindowV2.Digest != p.Digest || !v.ReviewOnly || v.Sequence != 1 || v.ActiveSlots != 0 || v.ClaimedModelRequests != 0 || len(v.Claims) != 0 || v.NativeScope != nil || v.SharedOutput != nil || out.AttemptedHead != v.HeadDigest || out.AttemptedRevision != next.Revision {
		t.Fatal("native mode altered authority")
	}
	cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, next) {
		t.Fatal("cold exact", e)
	}
	persisted, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = CommitGoalDAGNativeWindowDeclarationV2(t.Context(), pin, parent, next); e == nil {
		t.Fatal("replay")
	}
	if _, e = task.AdvanceGoalDAGParentCapacityV1(cold, v.HeadDigest, task.GoalDAGParentCapacityClaimV1, ids[0], nil, time.Now().UTC()); e == nil {
		t.Fatal("old root after declaration")
	}
	if _, e = task.AdvanceGoalDAGParentCapacityV1(cold, v.HeadDigest, task.GoalDAGParentCapacityClaimV1, ids[1], nil, time.Now().UTC()); e == nil {
		t.Fatal("dependent claim")
	}
	if after, e := os.ReadFile(path); e != nil || !bytes.Equal(after, persisted) {
		t.Fatal("read/denials modified actual row", e)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e = os.Lstat(path + suffix); !os.IsNotExist(e) {
			t.Fatal("sidecar")
		}
	}
	t.Logf("actual native mode CAS seq=%d rev=%d occupied=%d; no claim/release/ledger", v.Sequence, next.Revision, v.ActiveSlots)
}

func TestB341WindowDeclarationCASUnknownAndConcurrency(t *testing.T) {
	t.Run("ack lost", func(t *testing.T) {
		path, pin, parent, p, _ := b341Stored(t)
		next, e := task.DeclareGoalDAGNativeWindowV2(parent, b193View(t, parent).HeadDigest, p, time.Now().UTC())
		if e != nil {
			t.Fatal(e)
		}
		out, e := commitGoalDAGNativeWindowDeclarationObservedV2(t.Context(), pin, parent, next, func() error { return errors.New("synthetic acknowledgment loss") })
		if !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != next.Revision {
			t.Fatal("unknown commit not preserved", e)
		}
		observed, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, b193View(t, next).HeadDigest)
		if e != nil || !reflect.DeepEqual(observed, next) {
			t.Fatal("original actual committed mode unavailable", e)
		}
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = CommitGoalDAGNativeWindowDeclarationV2(t.Context(), pin, parent, next); e == nil {
			t.Fatal("unknown replay")
		}
		if n, e := os.ReadFile(path); e != nil || !bytes.Equal(n, b) {
			t.Fatal("replay modified original")
		}
	})
	t.Run("concurrent CAS", func(t *testing.T) {
		_, pin, parent, p, _ := b341Stored(t)
		next, e := task.DeclareGoalDAGNativeWindowV2(parent, b193View(t, parent).HeadDigest, p, time.Now().UTC())
		if e != nil {
			t.Fatal(e)
		}
		var wg sync.WaitGroup
		results := make(chan bool, 2)
		start := make(chan struct{})
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				v, e := CommitGoalDAGNativeWindowDeclarationV2(context.Background(), pin, parent, next)
				results <- e == nil && v.Confirmed
			}()
		}
		close(start)
		wg.Wait()
		close(results)
		confirmed := 0
		for ok := range results {
			if ok {
				confirmed++
			}
		}
		if confirmed != 1 {
			t.Fatal("wrong CAS confirmation count", confirmed)
		}
		cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, b193View(t, next).HeadDigest)
		if e != nil || !reflect.DeepEqual(cold, next) {
			t.Fatal("actual unique native declaration", e)
		}
	})
}

func TestB341OldNativeParentUnchanged(t *testing.T) {
	path, pin, parent, p, ids := b341Stored(t)
	// Old original mode remains usable absent new declaration; dependency still denied.
	v := b193View(t, parent)
	if _, e := task.AdvanceGoalDAGParentCapacityV1(parent, v.HeadDigest, task.GoalDAGParentCapacityClaimV1, ids[1], nil, time.Now().UTC()); e == nil {
		t.Fatal("old dependent claim")
	}
	old, e := task.AdvanceGoalDAGParentCapacityV1(parent, v.HeadDigest, task.GoalDAGParentCapacityClaimV1, ids[0], nil, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	old = b193Commit(t, pin, parent, old)
	ov := b193View(t, old)
	if ov.WindowV2 != nil || ov.ActiveSlots != 1 || ov.ClaimedModelRequests != 4 {
		t.Fatal("old capacity changed")
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = task.DeclareGoalDAGNativeWindowV2(old, ov.HeadDigest, p, time.Now().UTC()); e == nil {
		t.Fatal("retrofit active row")
	}
	if b, e := os.ReadFile(path); e != nil || !bytes.Equal(b, before) {
		t.Fatal("old row modified")
	}
}

func TestB341WindowPolicyFreshnessAcrossCAS(t *testing.T) {
	t.Run("expired before transaction", func(t *testing.T) {
		path, pin, parent, p, _ := b341Stored(t)
		p.ExpiresAt = time.Now().UTC().Add(500 * time.Millisecond)
		p.Digest, _ = p.ExpectedDigest()
		next, e := task.DeclareGoalDAGNativeWindowV2(parent, b193View(t, parent).HeadDigest, p, time.Now().UTC())
		if e != nil {
			t.Fatal("fixture shorter reviewed policy", e)
		}
		before, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if d := time.Until(p.ExpiresAt); d > 0 {
			time.Sleep(d + 20*time.Millisecond)
		}
		if !time.Now().Before(parent.GoalDAGParentAuthority.Mandate.ExpiresAt) || time.Now().Before(p.ExpiresAt) {
			t.Fatal("fixture time boundary")
		}
		result, e := CommitGoalDAGNativeWindowDeclarationV2(t.Context(), pin, parent, next)
		after, re := os.ReadFile(path)
		if e == nil || result.Confirmed || result.AttemptedRevision != 0 || re != nil || !bytes.Equal(before, after) {
			t.Fatalf("expired policy admitted before CAS: confirmed=%t attempted=%d", result.Confirmed, result.AttemptedRevision)
		}
	})
	t.Run("expired after commit before readback", func(t *testing.T) {
		path, pin, parent, p, _ := b341Stored(t)
		// Allow actual durable commit, then cross the narrower deadline independently
		// while the original parent mandate and transaction freshness remain valid.
		p.ExpiresAt = time.Now().UTC().Add(8 * time.Second)
		p.Digest, _ = p.ExpectedDigest()
		next, e := task.DeclareGoalDAGNativeWindowV2(parent, b193View(t, parent).HeadDigest, p, time.Now().UTC())
		if e != nil {
			t.Fatal("fixture shorter reviewed policy", e)
		}
		called := false
		out, e := commitGoalDAGNativeWindowDeclarationObservedV2(t.Context(), pin, parent, next, func() error {
			called = true
			if !time.Now().Before(p.ExpiresAt) {
				return errors.New("fixture too slow before original committed callback")
			}
			if d := time.Until(p.ExpiresAt); d > 0 {
				time.Sleep(d + 20*time.Millisecond)
			}
			return nil
		})
		if !called || time.Now().Before(p.ExpiresAt) || !time.Now().Before(parent.GoalDAGParentAuthority.Mandate.ExpiresAt) {
			t.Fatal("fixture did not cross narrower postcommit policy expiry")
		}
		if !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != next.Revision || out.AttemptedHead != b193View(t, next).HeadDigest {
			t.Fatalf("expired policy reported confirmed after commit: confirmed=%t attempted=%d err=%v", out.Confirmed, out.AttemptedRevision, e)
		}
		cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, out.AttemptedHead)
		if e != nil || !reflect.DeepEqual(cold, next) {
			t.Fatal("original expired committed fact unavailable", e)
		}
		before, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = CommitGoalDAGNativeWindowDeclarationV2(t.Context(), pin, parent, next); e == nil {
			t.Fatal("expired unknown replay")
		}
		if after, e := os.ReadFile(path); e != nil || !bytes.Equal(before, after) {
			t.Fatal("expired unknown replay changed evidence", e)
		}
	})
}

func TestB341WindowPolicyReviewAgeAcrossCAS(t *testing.T) {
	for _, post := range []bool{false, true} {
		name := "expired_review_age_before_transaction"
		if post {
			name = "expired_review_age_after_commit_before_readback"
		}
		t.Run(name, func(t *testing.T) {
			path, pin, parent, p, _ := b341StoredReviewAge(t, task.GoalDAGParentCapacityMaxActivationDelayV1-12*time.Second)
			next, e := task.DeclareGoalDAGNativeWindowV2(parent, b193View(t, parent).HeadDigest, p, time.Now().UTC())
			if e != nil {
				t.Fatal("fixture native declaration within original review age", e)
			}
			ageDeadline := p.ApprovedAt.Add(task.GoalDAGParentCapacityMaxActivationDelayV1)
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			cross := func() {
				if d := time.Until(ageDeadline); d > 0 {
					time.Sleep(d + 20*time.Millisecond)
				}
			}
			if !post {
				cross()
				if time.Now().Before(ageDeadline) || !time.Now().Before(p.ExpiresAt) || !time.Now().Before(parent.GoalDAGParentAuthority.Mandate.ExpiresAt) {
					t.Fatal("review age fixture boundary")
				}
				out, e := CommitGoalDAGNativeWindowDeclarationV2(t.Context(), pin, parent, next)
				after, re := os.ReadFile(path)
				if e == nil || out.Confirmed || out.AttemptedRevision != 0 || re != nil || !bytes.Equal(before, after) {
					t.Fatalf("over-age review admitted before CAS: confirmed=%t attempted=%d", out.Confirmed, out.AttemptedRevision)
				}
				return
			}
			called := false
			out, e := commitGoalDAGNativeWindowDeclarationObservedV2(t.Context(), pin, parent, next, func() error {
				called = true
				if !time.Now().Before(ageDeadline) {
					return errors.New("fixture too slow before original committed callback")
				}
				cross()
				return nil
			})
			if !called || time.Now().Before(ageDeadline) || !time.Now().Before(p.ExpiresAt) || !time.Now().Before(parent.GoalDAGParentAuthority.Mandate.ExpiresAt) {
				t.Fatal("review age fixture failed to cross actual postcommit boundary")
			}
			if !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != next.Revision || out.AttemptedHead != b193View(t, next).HeadDigest {
				t.Fatalf("over-age review reported confirmed after commit: confirmed=%t attempted=%d err=%v", out.Confirmed, out.AttemptedRevision, e)
			}
			cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, next.ID, next.Revision, out.AttemptedHead)
			if e != nil || !reflect.DeepEqual(cold, next) {
				t.Fatal("actual committed historical declaration unavailable", e)
			}
			b, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = CommitGoalDAGNativeWindowDeclarationV2(t.Context(), pin, parent, next); e == nil {
				t.Fatal("over-age unknown replay")
			}
			if a, e := os.ReadFile(path); e != nil || !bytes.Equal(a, b) {
				t.Fatal("over-age replay modified evidence")
			}
		})
	}
}
