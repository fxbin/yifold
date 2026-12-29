//go:build darwin || linux

package app

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	goalplan "github.com/fxbin/yifold/internal/app/internal/goal"
)

func TestGoalDAGClaimFoundationV1(t *testing.T) {
	f := goalDAGPreviewFixture(t, 3)
	f.items[2].DependsOn = []TaskID{f.items[0].TaskID}
	preview, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 1)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	decision := goalDAGGrantDecisionV1{GraphDigest: preview.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)}
	grant, err := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, preview, f.items, decision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, preview, f.items, decision); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("duplicate grant accepted", err)
	}
	_, control, _, err := goalContinuationScopeV1(f.parent)
	if err != nil {
		t.Fatal(err)
	}
	base, err := control.OpenRuntimeHostControlBase(false)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	grantName, _ := goalDeferredNamesForGoalV1(f.goal.ID, f.goal.Revision)
	if _, err = base.Lstat(grantName); err != nil {
		t.Fatal("legacy grant namespace not consumed", err)
	}
	dependent := f.items[2]
	if _, err = f.svc.reserveGoalDAGRootV1(t.Context(), f.parent, preview.Plan, grant.GrantDigest, dependent); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("dependent granted without verified attribution", err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := f.svc.reserveGoalDAGRootV1(t.Context(), f.parent, preview.Plan, grant.GrantDigest, f.items[0])
			results <- e
		}()
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatal("expected exactly one durable claim", successes)
	}
	name := goalContinuationClaimNameForCriterionV1(f.goal.ID, f.goal.Revision, f.items[0].GoalCriterionID)
	if _, err = base.Lstat(name); err != nil {
		t.Fatal("legacy criterion namespace not consumed", err)
	}
	if _, err = f.svc.reserveGoalDAGRootV1(t.Context(), f.parent, preview.Plan, grant.GrantDigest, f.items[1]); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("unconfirmed claim illegally released slot", err)
	}
	if _, err = f.svc.reserveGoalDAGRootV1(t.Context(), f.parent, preview.Plan, grant.GrantDigest, f.items[0]); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("same claim replay", err)
	}
	for _, item := range f.items {
		view, e := f.svc.GetTask(t.Context(), item.Scope, item.TaskID)
		if e != nil || view.WorkflowBinding != nil {
			t.Fatal("claim foundation changed child", e)
		}
	}
}

func TestGoalDAGClaimLegacyCollisionV1(t *testing.T) {
	f := goalDAGPreviewFixture(t, 2)
	preview, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if err != nil {
		t.Fatal(err)
	}
	_, control, _, err := goalContinuationScopeV1(f.parent)
	if err != nil {
		t.Fatal(err)
	}
	base, err := control.OpenRuntimeHostControlBase(true)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	name := goalContinuationClaimNameForCriterionV1(f.goal.ID, f.goal.Revision, f.items[0].GoalCriterionID)
	if err = writeResidentReceipt(base, name, []byte("legacy unknown")); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	d := goalDAGGrantDecisionV1{GraphDigest: preview.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)}
	if _, err = f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, preview, f.items, d); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("legacy claim ignored", err)
	}
	g, _ := goalDeferredNamesForGoalV1(f.goal.ID, f.goal.Revision)
	if _, err = base.Lstat(g); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("grant created despite collision", err)
	}
}

func TestGoalDAGClaimContractV1(t *testing.T) {
	f := goalDAGPreviewFixture(t, 3)
	f.items[2].DependsOn = []TaskID{f.items[0].TaskID, f.items[1].TaskID}
	preview, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if err != nil {
		t.Fatal(err)
	}
	plan := preview.Plan
	at := time.Now().UTC()
	d := goalDAGGrantDecisionV1{GraphDigest: preview.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)}
	grant, err := newGoalDAGGrantV1(plan, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"wrong_graph", "bad_principal", "missing_approval", "expiry_too_long", "empty_window", "non_utc"} {
		t.Run(name, func(t *testing.T) {
			bad := d
			switch name {
			case "wrong_graph":
				bad.GraphDigest = bad.ApprovalReceiptDigest
			case "bad_principal":
				bad.Principal = ""
			case "missing_approval":
				bad.ApprovalReceiptDigest = ""
			case "expiry_too_long":
				bad.ExpiresAt = at.Add(25 * time.Hour)
			case "empty_window":
				bad.ExpiresAt = at
			case "non_utc":
				bad.AcceptedAt = at.In(time.FixedZone("other", 0))
			}
			if _, e := newGoalDAGGrantV1(plan, bad); !errors.Is(e, ErrTaskConflict) {
				t.Fatal("accepted invalid approval", e)
			}
		})
	}
	if _, e := newGoalDAGClaimV1(plan, grant, f.items[0].TaskID, nil, d.ExpiresAt); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("expiry accepted", e)
	}
	if _, e := newGoalDAGClaimV1(plan, grant, f.items[0].TaskID, nil, at.Add(-time.Second)); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("future grant accepted", e)
	}
	prereq := make([]goalDAGPrerequisiteV1, 2)
	for i := range prereq {
		n, ok := goalDAGFindNodeV1(plan, f.items[i].TaskID)
		if !ok {
			t.Fatal("missing fixture")
		}
		claim, e := newGoalDAGClaimV1(plan, grant, n.TaskID, nil, at)
		if e != nil {
			t.Fatal(e)
		}
		prereq[i] = goalDAGPrerequisiteV1{TaskID: n.TaskID, NodeDigest: claim.NodeDigest, ClaimDigest: claim.ClaimDigest, Accepted: goalplan.GoalDAGAcceptedProofV1{TaskRevision: n.Plan.TaskRevision + 3, CriterionID: n.ChildCriterionID, ProofDigest: "sha256:" + strings.Repeat(string(rune('a'+i)), 64)}}
	}
	id := f.items[2].TaskID
	q, e := newGoalDAGClaimV1(plan, grant, id, prereq, at)
	reversed, e2 := newGoalDAGClaimV1(plan, grant, id, []goalDAGPrerequisiteV1{prereq[1], prereq[0]}, at)
	if e != nil || e2 != nil || q.ClaimDigest != reversed.ClaimDigest {
		t.Fatal("canonical prerequisite order", e, e2)
	}
	for _, name := range []string{"missing", "foreign_node", "wrong_criterion", "wrong_prior_revision", "duplicate_claim", "duplicate_proof"} {
		t.Run(name, func(t *testing.T) {
			bad := append([]goalDAGPrerequisiteV1(nil), prereq...)
			switch name {
			case "missing":
				bad = bad[:1]
			case "foreign_node":
				bad[0].NodeDigest = bad[1].NodeDigest
			case "wrong_criterion":
				bad[0].Accepted.CriterionID = bad[1].Accepted.CriterionID
			case "wrong_prior_revision":
				bad[0].Accepted.TaskRevision = f.items[0].Plan.TaskRevision
			case "duplicate_claim":
				bad[0].ClaimDigest = bad[1].ClaimDigest
			case "duplicate_proof":
				bad[0].Accepted.ProofDigest = bad[1].Accepted.ProofDigest
			}
			if _, e := newGoalDAGClaimV1(plan, grant, id, bad, at); !errors.Is(e, ErrTaskConflict) {
				t.Fatal("incoherent dependency accepted", e)
			}
		})
	}
}

func TestGoalDAGClaimParentChildDriftV1(t *testing.T) {
	for _, mode := range []string{"parent", "child", "graph", "legacy_post_grant"} {
		t.Run(mode, func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			preview, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
			if err != nil {
				t.Fatal(err)
			}
			at := time.Now().UTC()
			d := goalDAGGrantDecisionV1{GraphDigest: preview.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)}
			grant, err := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, preview, f.items, d)
			if err != nil {
				t.Fatal(err)
			}
			item := f.items[0]
			plan := preview.Plan
			_, control, _, err := goalContinuationScopeV1(f.parent)
			if err != nil {
				t.Fatal(err)
			}
			base, err := control.OpenRuntimeHostControlBase(false)
			if err != nil {
				t.Fatal(err)
			}
			defer base.Close()
			switch mode {
			case "parent":
				_, err = f.svc.PauseTask(t.Context(), f.parent, f.goal.ID, f.goal.Revision)
			case "child":
				_, err = f.svc.PauseTask(t.Context(), item.Scope, item.TaskID, item.Plan.TaskRevision)
			case "graph":
				plan.MaxParallel = 1
			case "legacy_post_grant":
				err = writeResidentReceipt(base, goalContinuationClaimNameForCriterionV1(f.goal.ID, f.goal.Revision, f.items[1].GoalCriterionID), []byte("unknown legacy receipt"))
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, e := f.svc.reserveGoalDAGRootV1(t.Context(), f.parent, plan, grant.GrantDigest, item); e == nil {
				t.Fatal("drift admitted")
			}
			name := goalContinuationClaimNameForCriterionV1(f.goal.ID, f.goal.Revision, item.GoalCriterionID)
			if _, e := base.Lstat(name); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("claim created after drift", e)
			}
		})
	}
}

// Recheck the exact original state after a real durable reservation, without
// manufacturing an attributed child execution. A consumed file must remain HOLD.
func TestGoalDAGClaimPostWriteRecheckV1(t *testing.T) {
	for _, mode := range []string{"task", "plan", "expiry"} {
		t.Run(mode, func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			preview, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
			if err != nil {
				t.Fatal(err)
			}
			at := time.Now().UTC()
			d := goalDAGGrantDecisionV1{GraphDigest: preview.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)}
			grant, err := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, preview, f.items, d)
			if err != nil {
				t.Fatal(err)
			}
			item := f.items[0]
			plan := preview.Plan
			claim, err := f.svc.reserveGoalDAGRootV1(t.Context(), f.parent, plan, grant.GrantDigest, item)
			if err != nil {
				t.Fatal(err)
			}
			parent, err := observeGoalDAGScopeV1(f.parent)
			if err != nil {
				t.Fatal(err)
			}
			if err = parent.pinDatabases(false); err != nil {
				t.Fatal(err)
			}
			child, err := observeGoalDAGScopeV1(item.Scope)
			if err != nil {
				t.Fatal(err)
			}
			if err = child.pinDatabases(true); err != nil {
				t.Fatal(err)
			}
			node, ok := goalDAGFindNodeV1(plan, item.TaskID)
			if !ok {
				t.Fatal("fixture node missing")
			}
			criterion := f.goal.Definition.Criteria[0]
			if err = f.svc.finalGoalDAGClaimCheckV1(t.Context(), parent, child, plan, item, criterion, node, grant); err != nil {
				t.Fatal("fresh recheck", err)
			}
			switch mode {
			case "task":
				_, err = f.svc.PauseTask(t.Context(), item.Scope, item.TaskID, item.Plan.TaskRevision)
			case "plan":
				p, e := f.svc.PreviewTaskPlanWithWorkerProfile(t.Context(), item.Scope, item.TaskID, item.Plan.DefinitionRevision, 9, WorkerCapabilityProfileFileEditOnly)
				if e != nil {
					t.Fatal(e)
				}
				_, err = f.svc.SaveTaskPlanWithWorkerProfile(t.Context(), item.Scope, item.TaskID, item.Plan.TaskRevision, item.Plan.DefinitionRevision, p.Digest, 9, WorkerCapabilityProfileFileEditOnly)
			case "expiry":
				d.AcceptedAt = at.Add(-2 * time.Hour)
				d.ExpiresAt = at.Add(-time.Hour)
			}
			if err != nil {
				t.Fatal(err)
			}
			finalGrant := grant
			if mode == "expiry" {
				finalGrant, err = newGoalDAGGrantV1(plan, d)
				if err != nil {
					t.Fatal(err)
				}
			} // pure historically expired grant, not a modified persisted receipt
			if err = f.svc.finalGoalDAGClaimCheckV1(t.Context(), parent, child, plan, item, criterion, node, finalGrant); err == nil {
				t.Fatal("stale or expired claim returned current")
			}
			_, control, _, err := goalContinuationScopeV1(f.parent)
			if err != nil {
				t.Fatal(err)
			}
			base, err := control.OpenRuntimeHostControlBase(false)
			if err != nil {
				t.Fatal(err)
			}
			defer base.Close()
			actual, _, err := readGoalDAGClaimV1(base, plan, grant, node)
			if err != nil || actual.ClaimDigest != claim.ClaimDigest {
				t.Fatal("consumed claim changed", err)
			}
		})
	}
}
