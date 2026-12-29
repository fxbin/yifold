//go:build darwin || linux

// [INPUT]: the same original prospectively reviewed parent and all-bound cohort.
// [OUTPUT]: factual in-memory expected RunCreated/Started drafts and artifact bytes.
// [POS]: no artifact write, Journal, Boot, Provider, permission or detached live owner.
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// These are predicted facts, not actual persisted references or admission.
// The later live birth must retain original owner and independently verify
// actual rooted artifact files and journal commits, never consume this result.
type goalDAGScopedBirthDraftFactV1 struct {
	TaskID               task.ID
	Route                domain.GoalDAGPermissionRouteV1
	Drafts               [2]domain.EventDraft
	Events               [2]domain.Event
	ConfigRef, TaskRef   contract.Ref
	ConfigJSON, TaskJSON []byte
}
type goalDAGScopedBirthDraftResultV1 struct {
	ReviewOnly, Complete bool
	Binding              goalDAGScopedNativeBindingV1
	Children             []goalDAGScopedBirthDraftFactV1
}
type goalDAGScopedBirthDraftRequestV1 struct {
	out         *goalDAGScopedBirthDraftResultV1
	beforeDraft func() error
	artifact    *goalDAGScopedBirthArtifactRequestV1
}

func (s Service) claimPrepareAttachBindDraftNativeScopedCohortV1(ctx context.Context, o *goalDAGParentScopedOwnerV1) (goalDAGScopedBirthDraftResultV1, error) {
	return s.claimPrepareAttachBindDraftNativeScopedCohortObservedV1(ctx, o, nil)
}
func (s Service) claimPrepareAttachBindDraftNativeScopedCohortObservedV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, beforeDraft func() error) (out goalDAGScopedBirthDraftResultV1, err error) {
	out.ReviewOnly = true
	out.Binding.ReviewOnly = true
	out.Binding.Attachment.ReviewOnly = true
	req := &goalDAGScopedNativeAttachRequestV1{out: &out.Binding.Attachment, binding: &goalDAGScopedNativeBindRequestV1{out: &out.Binding, draft: &goalDAGScopedBirthDraftRequestV1{out: &out, beforeDraft: beforeDraft}}}
	out.Binding.Attachment.Preparation, err = s.claimPrepareNativeScopedCohortInlineV1(ctx, o, nil, nil, req)
	return out, err
}

func goalDAGScopedBirthExpectedRefV1(raw []byte, media string) contract.Ref {
	return contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), Bytes: int64(len(raw)), MediaType: media}
}

// Only actual current original parent/child facts may construct a candidate.
// Caller invokes full original parent+all-child bound check before and after.
func goalDAGScopedBirthRouteV1(p *goalDAGNativeSelectedChildrenV1, c *goalDAGNativeSelectedChildFactsV1, st *goalDAGScopedNativeAttachedChildFactsV1, parent task.Task) (domain.GoalDAGPermissionRouteV1, error) {
	var zero domain.GoalDAGPermissionRouteV1
	if p == nil || p.scopedOwner == nil || c == nil || st == nil || st.attached.WorkflowBinding == nil || st.attached.WorkflowBinding.GoalDAGClaim == nil || st.attached.WorkflowBinding.GoalDAGClaim.NativeParent == nil || st.started.Seq != 2 || st.created.Seq != 1 || parent.GoalDAGParentAuthority == nil || len(parent.GoalDAGParentAuthority.Events) < 5 {
		return zero, ErrTaskConflict
	}
	o := p.scopedOwner
	a := st.attached.WorkflowBinding.GoalDAGClaim
	n := a.NativeParent
	m := parent.GoalDAGParentAuthority.Mandate
	v, e := task.ReadGoalDAGParentCapacityV1(parent)
	if e != nil || v.NativeScope == nil || v.NativeScope.Grant == nil || v.NativeScope.Pin == nil || v.NativeScope.Snapshot == nil || v.NativeScope.Birth != nil || !v.NativeScope.Selection.CohortBirthRequired || n.SelectedMode != task.GoalDAGNativeScopedOnlyV1 || st.attached.Revision != c.member.Subject.TaskRevision || st.attached.ID != c.original.ID || st.attached.WorkspaceHash != c.child.hash || n.ObservedParentHead != v.HeadDigest || n.ObservedParentSequence != v.Sequence || n.ObservedParentRevision != parent.Revision || n.ScopedGrantDigest != o.pin.GrantDigest || c.member.PatchLeaf == nil {
		return zero, ErrTaskConflict
	}
	g := *v.NativeScope.Grant
	key, ke := g.ScopeKey()
	gd, ge := g.Digest()
	pin, pinErr := task.GoalDAGNativeScopedPermissionPinDigestV1(*v.NativeScope.Pin, g)
	attachedDigest, de := task.GoalDAGNativeSelectedAttachedTaskDigestV1(st.attached)
	if ke != nil || ge != nil || pinErr != nil || de != nil || key != o.pin.ScopeKey || gd != o.pin.GrantDigest || attachedDigest != st.attachedDigest || pin != st.receipt.NativeScopedPermissionPinDigest || !reflect.DeepEqual(g, o.grant) || o.head != v.NativeScope.Snapshot.Head {
		return zero, ErrTaskConflict
	}
	declaration, issue, bound := parent.GoalDAGParentAuthority.Events[0], parent.GoalDAGParentAuthority.Events[1], parent.GoalDAGParentAuthority.Events[2]
	if declaration.Kind != task.GoalDAGParentNativeRosterDeclaredV1 || issue.Kind != task.GoalDAGParentScopedPermissionIssueV1 || bound.Kind != task.GoalDAGParentScopedPermissionBindV1 {
		return zero, ErrTaskConflict
	}
	leaf := c.member.PatchLeaf
	grant := domain.GoalDAGPermissionScopedGrantV1{GrantID: g.GrantID, ScopeKeyDigest: key, GrantDigest: gd, ReviewDigest: g.ReviewDigest, ScopeAnchorDigest: g.Review.ScopeAnchorDigest, ConsentID: g.ConsentID, ConsentProofDigest: g.ConsentProofDigest, OwnerScopeDigest: g.OwnerScopeDigest, PrincipalDigest: g.PrincipalDigest, GenesisHeadSequence: o.head.Sequence, GenesisHeadHash: o.head.Hash, ApprovedAt: g.ApprovedAt, ExpiresAt: g.Review.ExpiresAt}
	selected := &domain.GoalDAGNativeSelectedScopeV1{Version: 1, SelectedMode: domain.GoalDAGNativeSelectedScopeOnlyV1, SelectionDigest: n.SelectionDigest, ClaimSequence: n.ClaimSequence, ClaimPreviousHash: n.ClaimPreviousHash, ClaimEventHash: n.ClaimEventHash, ClaimedAt: n.ClaimedAt, ObservedParentSequence: n.ObservedParentSequence, ObservedParentRevision: n.ObservedParentRevision, ObservedParentHead: n.ObservedParentHead, ObservedParentUpdatedAt: n.ObservedParentUpdatedAt, PreparedAt: n.PreparedAt, ExpiresAt: n.ExpiresAt, RosterDigest: n.RosterDigest, NativeCoordinateDigest: n.NativeCoordinateDigest, ChildPhysicalScopeDigest: a.ChildPhysicalScopeDigest, MaxModelRequests: n.Worker.MaxModelRequests, DeclarationSequence: declaration.Sequence, DeclarationEventHash: declaration.EventHash, DeclaredAt: declaration.At, IssueSequence: issue.Sequence, IssueEventHash: issue.EventHash, IssuedAt: issue.At, BindSequence: bound.Sequence, BindEventHash: bound.EventHash, BoundAt: bound.At, ScopePinDigest: pin, Grant: grant, LiteralPath: leaf.Path, LiteralMode: leaf.Mode, InitialPreimage: leaf.InitialPreimage, MaxFootprintBytes: leaf.MaxFootprintBytes}
	r := domain.GoalDAGPermissionRouteV1{Version: 1, Mode: string(g.Review.Mode), Execution: domain.GoalDAGPermissionPatchV1, GoalID: string(m.Graph.GoalID), GoalRevision: m.Graph.GoalRevision, ParentScopeDigest: m.Graph.ParentScopeDigest, ParentTaskDigest: m.Graph.ParentTaskDigest, AcceptanceDigest: m.Graph.AcceptanceDigest, GraphDigest: m.GraphDigest, ParentGrantDigest: m.MandateDigest, ParentApprovalReceiptDigest: m.ApprovalReceiptDigest, ParentMandateDigest: m.MandateDigest, ParentAcceptedAt: m.ApprovedAt, ParentExpiresAt: m.ExpiresAt, NodeDigest: a.NodeDigest, ClaimDigest: a.ClaimDigest, AttachedTaskDigest: attachedDigest, ReviewedPlanDigest: a.PlanDigest, WorkflowID: string(st.created.WorkflowID), WorkflowCreatedHash: "sha256:" + st.created.EventHash, WorkerStartedHash: "sha256:" + st.started.EventHash, TaskID: string(st.attached.ID), TaskRevision: st.attached.Revision, WorkerRunID: domain.RunID(n.Worker.RunID), WorkerCreationEventID: n.Worker.CreationEventID, SessionID: n.Worker.SessionID, WorkspaceHash: c.child.hash, ConfigFingerprint: n.Worker.ConfigFingerprint, ToolManifestDigest: n.Worker.ToolManifestDigest, OwnerScopeDigest: g.OwnerScopeDigest, PrincipalDigest: g.PrincipalDigest, NativeSelectedScope: selected}
	if r.Validate() != nil {
		return zero, ErrTaskConflict
	}
	return r, nil
}

type goalDAGScopedBirthCreatedBodyV1 struct {
	domain.RunCreatedPayload
	ConfigRef                contract.Ref `json:"config_ref"`
	TaskRef                  contract.Ref `json:"task_ref"`
	WorkflowMaxModelRequests uint64       `json:"workflow_max_model_requests"`
}
type goalDAGScopedBirthStartedBodyV1 struct {
	Invocation string                              `json:"invocation"`
	Admission  domain.GoalDAGPermissionAdmissionV1 `json:"goal_dag_permission_admission_v1"`
}

func goalDAGScopedBirthDraftsV1(p *goalDAGNativeSelectedChildrenV1, c *goalDAGNativeSelectedChildFactsV1, st *goalDAGScopedNativeAttachedChildFactsV1, parent task.Task, createdAt, startedAt time.Time, startID string) (f goalDAGScopedBirthDraftFactV1, e error) {
	r, e := goalDAGScopedBirthRouteV1(p, c, st, parent)
	if e != nil || startID == "" || startID == r.WorkerCreationEventID || createdAt.Before(st.started.OccurredAt) || !createdAt.Before(r.NativeSelectedScope.ExpiresAt) || startedAt.Before(createdAt) || !startedAt.Before(r.NativeSelectedScope.ExpiresAt) || startedAt.After(time.Now().UTC()) {
		return f, ErrTaskConflict
	}
	def, fp, e := goalDAGPreparedDefinitionV1(c.prepared, st.definitionJSON, c.child.scope.Config)
	if e != nil || fp != r.ConfigFingerprint {
		return f, ErrTaskConflict
	}
	cfg, e := workflowConfiguredNode(c.child.scope.Config, &def, def.Nodes[0])
	if e != nil || cfg.Fingerprint() != fp || !cfg.Tools.FileEditOnly {
		return f, ErrTaskConflict
	}
	raw, e := marshalFrozenRunConfig(cfg, fp)
	if e != nil {
		return f, e
	}
	configJSON := contract.RedactJSON(raw)
	linkJSON, e := contract.EncodeRedactedJSON(workflowRunLink{WorkflowID: r.WorkflowID, StepID: taskWorkerStepID, MaxModelRequests: r.NativeSelectedScope.MaxModelRequests})
	if e != nil {
		return f, e
	}
	// Same application/json redacted byte address as the existing store.
	linkJSON = contract.RedactJSON(linkJSON)
	cr, tr := goalDAGScopedBirthExpectedRefV1(configJSON, "application/json"), goalDAGScopedBirthExpectedRefV1(linkJSON, workflowRunLinkMediaType)
	build, e := currentBuildIdentity()
	if e != nil {
		return f, e
	}
	payload, e := contract.EncodeRedactedJSON(goalDAGScopedBirthCreatedBodyV1{RunCreatedPayload: domain.RunCreatedPayload{Task: workflowAgentPrompt(def.Nodes[0].Prompt, nil, nil), Workspace: c.child.scope.Workspace, ConfigFingerprint: fp, Build: build, SessionID: r.SessionID, GoalDAGPermissionRouteV1: &r}, ConfigRef: cr, TaskRef: tr, WorkflowMaxModelRequests: r.NativeSelectedScope.MaxModelRequests})
	if e != nil {
		return f, e
	}
	firstDraft := domain.EventDraft{EventID: r.WorkerCreationEventID, RunID: r.WorkerRunID, WorkspaceHash: r.WorkspaceHash, OccurredAt: createdAt, Type: domain.EventRunCreated, Payload: payload}
	first, e := domain.NewEvent(firstDraft, 1, domain.GenesisHash)
	if e != nil {
		return f, e
	}
	digest, e := r.Digest()
	if e != nil {
		return f, e
	}
	n := r.NativeSelectedScope
	admission := domain.GoalDAGPermissionAdmissionV1{Version: 1, RouteDigest: digest, CreationSequence: 1, CreationEventHash: "sha256:" + first.EventHash, ScopedGrant: &n.Grant, NativeSelectedScope: &domain.GoalDAGNativeSelectedScopeAdmissionV1{Version: 1, SelectionDigest: n.SelectionDigest, ParentSequence: n.ObservedParentSequence, ParentRevision: n.ObservedParentRevision, ParentHead: n.ObservedParentHead, ScopePinDigest: n.ScopePinDigest, GrantDigest: n.Grant.GrantDigest, GenesisHeadSequence: n.Grant.GenesisHeadSequence, GenesisHeadHash: n.Grant.GenesisHeadHash}}
	payload, e = contract.EncodeRedactedJSON(goalDAGScopedBirthStartedBodyV1{Invocation: "goal-dag-native-scoped", Admission: admission})
	if e != nil {
		return f, e
	}
	secondDraft := domain.EventDraft{EventID: startID, RunID: r.WorkerRunID, WorkspaceHash: r.WorkspaceHash, OccurredAt: startedAt, Type: domain.EventRunStarted, Payload: payload}
	second, e := domain.NewEvent(secondDraft, 2, first.EventHash)
	if e != nil {
		return f, e
	}
	f = goalDAGScopedBirthDraftFactV1{TaskID: st.attached.ID, Route: r, Drafts: [2]domain.EventDraft{firstDraft, secondDraft}, Events: [2]domain.Event{first, second}, ConfigRef: cr, TaskRef: tr, ConfigJSON: configJSON, TaskJSON: linkJSON}
	if e = validateGoalDAGScopedBirthDraftFactsV1(f); e != nil {
		return goalDAGScopedBirthDraftFactV1{}, e
	}
	return f, nil
}

// Factual internal integrity only. A copied valid result is NOT an owner or
// reusable authorization. Actual birth must independently match live sources.
func validateGoalDAGScopedBirthDraftFactsV1(f goalDAGScopedBirthDraftFactV1) error {
	if f.Route.Validate() != nil || f.Route.NativeSelectedScope == nil || f.Route.TaskID != string(f.TaskID) || f.ConfigRef != goalDAGScopedBirthExpectedRefV1(f.ConfigJSON, "application/json") || f.TaskRef != goalDAGScopedBirthExpectedRefV1(f.TaskJSON, workflowRunLinkMediaType) || len(f.ConfigJSON) == 0 || len(f.TaskJSON) == 0 {
		return ErrTaskConflict
	}
	var link workflowRunLink
	expected, e := contract.EncodeRedactedJSON(workflowRunLink{WorkflowID: f.Route.WorkflowID, StepID: taskWorkerStepID, MaxModelRequests: f.Route.NativeSelectedScope.MaxModelRequests})
	if e != nil || json.Unmarshal(f.TaskJSON, &link) != nil || !bytes.Equal(f.TaskJSON, contract.RedactJSON(expected)) {
		return ErrTaskConflict
	}
	prev := domain.GenesisHash
	for j, d := range f.Drafts {
		q, e := domain.NewEvent(d, uint64(j+1), prev)
		if e != nil || !reflect.DeepEqual(q, f.Events[j]) {
			return ErrTaskConflict
		}
		prev = q.EventHash
	}
	var first goalDAGScopedBirthCreatedBodyV1
	var second goalDAGScopedBirthStartedBodyV1
	if json.Unmarshal(f.Events[0].Payload, &first) != nil || json.Unmarshal(f.Events[1].Payload, &second) != nil || first.GoalDAGPermissionRouteV1 == nil || !reflect.DeepEqual(*first.GoalDAGPermissionRouteV1, f.Route) || first.ConfigRef != f.ConfigRef || first.TaskRef != f.TaskRef || first.WorkflowMaxModelRequests != f.Route.NativeSelectedScope.MaxModelRequests || first.PrevRunID != "" || first.ParentRunID != "" || first.ForkSource != nil || len(first.PriorContextRef) != 0 || len(first.ProjectInstructionsRef) != 0 || second.Invocation != "goal-dag-native-scoped" {
		return ErrTaskConflict
	}
	firstCanonical, fe := canonicaljson.NormalizeObjectMembers(f.Events[0].Payload)
	firstTyped, fte := canonicaljson.Marshal(struct {
		PayloadVersion uint64 `json:"payload_version"`
		goalDAGScopedBirthCreatedBodyV1
	}{1, first})
	secondCanonical, se := canonicaljson.NormalizeObjectMembers(f.Events[1].Payload)
	secondTyped, ste := canonicaljson.Marshal(struct {
		PayloadVersion uint64 `json:"payload_version"`
		goalDAGScopedBirthStartedBodyV1
	}{1, second})
	if fe != nil || fte != nil || se != nil || ste != nil || !bytes.Equal(firstCanonical, firstTyped) || !bytes.Equal(secondCanonical, secondTyped) {
		return ErrTaskConflict
	}
	proj, e := domain.Replay(f.Events[:])
	if e != nil {
		return e
	}
	r, a, ok := proj.GoalDAGPermissionFactsV1()
	if !ok || !reflect.DeepEqual(r, f.Route) || !reflect.DeepEqual(a, second.Admission) || proj.LastSeq != 2 || proj.State != domain.RunRunning || proj.CurrentTurn != nil || proj.PendingApproval != nil || proj.PendingOperation != nil || contract.ValidateFrozenRunConfig(f.Events[:], f.ConfigJSON) != nil {
		return ErrTaskConflict
	}
	return nil
}

func (s Service) buildNativeScopedBoundBirthDraftsV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, req *goalDAGScopedNativeAttachRequestV1) error {
	if req == nil || req.binding == nil || req.binding.draft == nil || req.binding.draft.out == nil || !req.out.AllAttached || !req.binding.out.AllBound || req.binding.draft.out.Complete || len(req.binding.draft.out.Children) != 0 {
		return ErrTaskConflict
	}
	parent, _, _, n, e := goalDAGScopedNativeAttachParentV1(ctx, p)
	if e != nil || len(req.states) != n {
		return ErrTaskConflict
	}
	checkAll := func() error { return s.recheckNativeScopedAttachmentChildrenV1(ctx, p, req.states) }
	if e = checkAll(); e != nil {
		return e
	}
	if req.binding.draft.beforeDraft != nil {
		if e = req.binding.draft.beforeDraft(); e != nil {
			return e
		}
	}
	if e = checkAll(); e != nil {
		return e
	}
	for j := 0; j < n; j++ {
		c, st := p.child(j), &req.states[j]
		if st.started.Seq != 2 {
			return ErrTaskConflict
		}
		// No persistent identity allocated: only the candidate RunStarted ID,
		// distinct from preexisting reviewed Worker/creation/session coordinates.
		at := time.Now().UTC()
		candidate, e := goalDAGScopedBirthDraftsV1(p, c, st, parent, at, at, domain.NewID("evt"))
		if e != nil {
			return e
		}
		if e = checkAll(); e != nil {
			return e
		}
		again, e := goalDAGScopedBirthDraftsV1(p, c, st, parent, at, at, candidate.Drafts[1].EventID)
		if e != nil || !reflect.DeepEqual(candidate, again) {
			return ErrTaskConflict
		}
		req.binding.draft.out.Children = append(req.binding.draft.out.Children, candidate)
	}
	if e = checkAll(); e != nil {
		return e
	}
	req.binding.draft.out.Complete = true
	if req.binding.draft.artifact != nil {
		return s.publishNativeScopedBirthArtifactsV1(ctx, p, req)
	}
	return nil
}
