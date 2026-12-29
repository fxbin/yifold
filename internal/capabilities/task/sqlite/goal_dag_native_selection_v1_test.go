package sqlite

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func TestGoalDAGNativeSelectionB229OldStaticTagCannotCommitSelectedRoster(t *testing.T) {
	path, pin, prior, draft, b := b215StoredChild(t)
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	d := b.GoalDAGClaim
	a := d.NativeParent
	a.RosterDigest = b193Digest(5000)
	a.Worker.ToolManifestDigest = b193Digest(5001)
	subject := contract.ScopedPermissionSubjectV1{WorkspaceHash: d.ChildWorkspaceHash, TaskID: string(d.ChildTaskID), TaskRevision: d.ChildTaskRevision + 2, SessionID: a.Worker.SessionID, RunID: a.Worker.RunID, Role: contract.SharedModelOutputWorkerV1, ConfigFingerprint: a.Worker.ConfigFingerprint, ToolManifestDigest: a.Worker.ToolManifestDigest}
	a.NativeCoordinateDigest, e = canonicaljson.Fingerprint("yifold.goal-dag.parent-native-coordinate.v1", struct {
		Subject                                                              contract.ScopedPermissionSubjectV1
		CreationEventID, NodeDigest, PhysicalScopeDigest, ReviewedPlanDigest string
		MaxModelRequests                                                     uint64
	}{subject, a.Worker.CreationEventID, d.NodeDigest, d.ChildPhysicalScopeDigest, d.PlanDigest, a.Worker.MaxModelRequests})
	if e != nil {
		t.Fatal(e)
	}
	draft.WorkflowBinding = &b
	result, e := CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft)
	if e == nil || result.Confirmed || result.AttemptedRevision != 0 {
		t.Errorf("actual original DB accepted static-looking selected roster: confirmed=%v attempted=%d", result.Confirmed, result.AttemptedRevision)
	}
	after, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("rejected native selection attempt changed original child DB", e)
	}
	row, assign, e := ReadColdTask(t.Context(), path, prior.ID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(row, prior) {
		t.Fatal("original row changed", e)
	}
}

// Construct the exact typed original parent chain independently from the
// original synthetic child. Only that child's actual SQLite row is written.
func b229ScopedDraft(t *testing.T, original task.Task) task.Task {
	t.Helper()
	now := time.Now().UTC()
	a := original.Definition.Criteria[0]
	a.ID = "a"
	b := contract.AcceptanceCriterion{ID: "b", Statement: "independent B", Required: true, Checks: []string{"b-check"}}
	parent, e := task.New(b193Digest(6000), task.Definition{Goal: "synthetic selected parent", Criteria: []contract.AcceptanceCriterion{a, b}}, now.Add(-4*time.Second))
	if e != nil {
		t.Fatal(e)
	}
	second, e := task.New(b193Digest(6001), task.Definition{Goal: "synthetic other child", Criteria: []contract.AcceptanceCriterion{b}}, now.Add(-3*time.Second))
	if e != nil {
		t.Fatal(e)
	}
	pd, e := task.GoalDAGChildTaskDigestV1(parent)
	if e != nil {
		t.Fatal(e)
	}
	g := task.GoalDAGPlanV1{Version: 1, GoalID: parent.ID, GoalRevision: parent.Revision, ParentScopeDigest: b193Digest(6010), ParentTaskDigest: pd, AcceptanceDigest: parent.Definition.AcceptanceDigest, MaxParallel: 2, TotalMaxModelRequests: 8}
	for j, c := range []task.Task{original, second} {
		d, e := task.GoalDAGChildTaskDigestV1(c)
		if e != nil {
			t.Fatal(e)
		}
		g.Nodes = append(g.Nodes, task.GoalDAGNodeV1{TaskID: c.ID, GoalCriterionID: []string{"a", "b"}[j], ChildCriterionID: c.Definition.Criteria[0].ID, Plan: task.ReviewAnchor{TaskRevision: c.Revision, DefinitionRevision: 2, Digest: b193Digest(6100 + j)}, Definition: task.GoalDAGDefinitionRefV1{ID: "wfl_task_plan_" + string(c.ID), Revision: 2, Artifact: contract.Ref{SHA256: b193Digest(6200 + j), Bytes: 100, MediaType: "application/json"}}, WorkspaceHash: c.WorkspaceHash, StateScopeHash: b193Digest(6300 + j), PhysicalScopeDigest: b193Digest(6400 + j), ConfigFingerprint: b193Digest(6500 + j), TaskDigest: d, MaxModelRequests: 4, DependsOn: []task.ID{}})
	}
	m, e := task.NewGoalDAGParentCapacityMandateV1(g, "synthetic_operator", b193Digest(6600), now.Add(-2*time.Second), now.Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	p, e := task.ActivateGoalDAGParentCapacityV1(parent, m, now.Add(-time.Second))
	if e != nil {
		t.Fatal(e)
	}
	var members []task.GoalDAGParentNativeMemberV1
	var coords task.GoalDAGNativeWorkerCoordinatesV1
	for j, n := range m.Graph.Nodes {
		nd, e := n.Digest()
		if e != nil {
			t.Fatal(e)
		}
		x := task.GoalDAGNativeWorkerCoordinatesV1{RunID: string(domain.NewRunID()), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), ConfigFingerprint: b193Digest(6700 + j), ToolManifestDigest: b193Digest(6800 + j), MaxModelRequests: 4}
		member := task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: x.SessionID, RunID: x.RunID, Role: "worker", ConfigFingerprint: x.ConfigFingerprint, ToolManifestDigest: x.ToolManifestDigest}, CreationEventID: x.CreationEventID, NodeDigest: nd, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: x.MaxModelRequests, PatchLeaf: &task.GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}}
		members = append(members, member)
		if n.TaskID == original.ID {
			coords = x
		}
	}
	r, e := task.NewGoalDAGParentNativeRosterV1(m, members)
	if e != nil {
		t.Fatal(e)
	}
	anchor, e := r.ScopeAnchorDigest(m)
	if e != nil {
		t.Fatal(e)
	}
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: "goal", ScopeID: string(m.Graph.GoalID), ScopeRevision: m.Graph.GoalRevision, ScopeAnchorDigest: anchor, IssuedAt: now, ExpiresAt: now.Add(time.Minute), Budget: contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}}
	for _, member := range r.Members {
		review.Subjects = append(review.Subjects, member.Subject)
		review.PatchRoots = append(review.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: member.Subject.RunID, Path: member.PatchLeaf.Path})
	}
	rd, e := review.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	grant := contract.ScopedPermissionGrantV1{Version: 1, GrantID: domain.NewID("grant"), OwnerScopeDigest: m.Graph.ParentScopeDigest, PrincipalDigest: b193Digest(6900), Review: review, ReviewDigest: rd, ConsentID: domain.NewID("consent"), ConsentProofDigest: b193Digest(6901), ApprovedAt: now}
	head, e := contract.ScopedPermissionGenesisHeadV1(grant)
	if e != nil {
		t.Fatal(e)
	}
	key, e := grant.ScopeKey()
	if e != nil {
		t.Fatal(e)
	}
	pin := task.GoalDAGParentScopedPermissionPinV1{Device: 1, Inode: 2, DirectoryDevice: 1, DirectoryInode: 3, ScopeKey: key, GrantDigest: head.Hash}
	for _, step := range []struct {
		k  string
		ev task.GoalDAGParentScopedPermissionEvidenceV1
	}{
		{task.GoalDAGParentNativeRosterDeclaredV1, task.GoalDAGParentScopedPermissionEvidenceV1{Selection: &task.GoalDAGParentNativeSelectionV1{Roster: r, ScopedPermission: true}}},
		{task.GoalDAGParentScopedPermissionIssueV1, task.GoalDAGParentScopedPermissionEvidenceV1{Principal: m.Principal, Grant: &grant}},
		{task.GoalDAGParentScopedPermissionBindV1, task.GoalDAGParentScopedPermissionEvidenceV1{Pin: &pin, Head: &head}},
	} {
		p, e = task.AdvanceGoalDAGParentScopedPermissionV1(p, b193View(t, p).HeadDigest, step.k, step.ev, now)
		if e != nil {
			t.Fatal(step.k, e)
		}
	}
	for _, n := range m.Graph.Nodes {
		p, e = task.AdvanceGoalDAGParentCapacityV1(p, b193View(t, p).HeadDigest, task.GoalDAGParentCapacityClaimV1, n.TaskID, nil, now)
		if e != nil {
			t.Fatal(e)
		}
	}
	binding, e := task.NewGoalDAGNativeClaimBindingV1(p, b193View(t, p).HeadDigest, original, coords, &r, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	out := original
	if e = out.PrepareGoalDAGNativeClaimV1(binding); e != nil {
		t.Fatal(e)
	}
	return out
}

func TestGoalDAGNativeSelectionB229ExactSelectedStorage(t *testing.T) {
	path, pin, prior, _, _ := b215StoredChild(t)
	draft := b229ScopedDraft(t, prior)
	result, e := CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft)
	if e != nil || !result.Confirmed || result.Current.WorkflowBinding.PlanMode != task.GoalDAGNativeSelectedClaimBindingModeV1 || result.Current.WorkflowBinding.GoalDAGClaim.NativeParent.SelectedMode != task.GoalDAGNativeScopedOnlyV1 {
		t.Fatal("actual selected child CAS", e)
	}
	row, assign, e := ReadColdTask(t.Context(), path, prior.ID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(row, result.Current) {
		t.Fatal("original selected row cold mismatch", e)
	}
	if _, e = CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft); e == nil {
		t.Fatal("selected CAS replay")
	}
}

func TestGoalDAGNativeSelectionB229SelectedStorageNoWriteOnDrift(t *testing.T) {
	for _, kind := range []string{"outer", "mode", "scope digest", "selection digest", "missing roster"} {
		t.Run(kind, func(t *testing.T) {
			path, pin, prior, _, _ := b215StoredChild(t)
			draft := b229ScopedDraft(t, prior)
			b := draft.WorkflowBinding
			a := b.GoalDAGClaim.NativeParent
			switch kind {
			case "outer":
				b.PlanMode = task.GoalDAGNativeClaimBindingModeV1
			case "mode":
				a.SelectedMode = task.GoalDAGNativeSharedOutputOnlyV1
			case "scope digest":
				a.ScopedGrantDigest = b193Digest(9999)
			case "selection digest":
				a.SelectionDigest = b193Digest(9999)
			case "missing roster":
				a.RosterDigest = ""
			}
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			res, e := CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft)
			if e == nil || res.Confirmed || res.AttemptedRevision != 0 {
				t.Fatal("invalid selected candidate executed CAS", e)
			}
			after, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("invalid selected candidate wrote child DB", e)
			}
		})
	}
}

func TestGoalDAGNativeSelectionB229ColdRawModeAndAlias(t *testing.T) {
	for _, kind := range []string{"old static mode", "strip selected mode", "hidden selected mode alias"} {
		t.Run(kind, func(t *testing.T) {
			path, pin, prior, _, _ := b215StoredChild(t)
			row := prior
			if kind != "hidden selected mode alias" {
				draft := b229ScopedDraft(t, prior)
				res, e := CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft)
				if e != nil || !res.Confirmed {
					t.Fatal(e)
				}
				row = res.Current
				if kind == "old static mode" {
					row.WorkflowBinding.PlanMode = task.GoalDAGNativeClaimBindingModeV1
				} else {
					row.WorkflowBinding.GoalDAGClaim.NativeParent.SelectedMode = ""
				}
			}
			raw, e := json.Marshal(row)
			if e != nil {
				t.Fatal(e)
			}
			if kind == "hidden selected mode alias" {
				raw = append(raw[:len(raw)-1], []byte(`,"WORKFLOW_BINDING":{"PLAN_MODE":"goal-dag-native-selected-claim-v1","plan_mode":""},"workflow_binding":null}`)...)
			}
			store, e := OpenExistingPinned(t.Context(), path, pin)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = store.db.ExecContext(t.Context(), "UPDATE tasks SET body=? WHERE id=?", raw, prior.ID); e != nil {
				store.Close()
				t.Fatal(e)
			}
			if e = store.Close(); e != nil {
				t.Fatal(e)
			}
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if _, _, e = ReadColdTask(t.Context(), path, prior.ID); e == nil {
				t.Fatal("raw selected marker downgrade/alias admitted")
			}
			after, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("cold mode rejection changed DB", e)
			}
		})
	}
}
