//go:build darwin || linux

// [INPUT]: independently selected original scoped owner and Task/plan facts.
// [OUTPUT]: exact in-memory native selected Workflow marker and attachment
// candidate receipt. Neither is a live mutation/dispatch permit.
// [POS]: read physical original sources only; actual App attach must separately
// hold the original live cohort owner and child/workflow leases and prove the
// persisted original Created event.
package app

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
)

type goalDAGNativeSelectedMatchParentV1 struct {
	view      task.GoalDAGParentCapacityViewV1
	pinDigest string
}

// Factual current original parent and actual bound B169 genesis proof only.
// Does not mint or recover a B224 cohort pointer or authorize any mutation.
func goalDAGNativeSelectedMatchParentFactsV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, row task.Task, head string) (goalDAGNativeSelectedMatchParentV1, error) {
	var zero goalDAGNativeSelectedMatchParentV1
	if ctx == nil || ctx.Err() != nil || o == nil || o.self != o || o.held.Load() || !o.claimUsed.Load() {
		return zero, ErrTaskConflict
	}
	deadline, e := o.cohortDeadlineV1()
	if e != nil || !time.Now().Before(deadline) {
		return zero, ErrTaskConflict
	}
	i, a := o.intent, o.intent.activation
	if a.pristineExternal(ctx) != nil || goalDAGParentClaimScopePinsV1(a) != nil || !goalDAGSelectedLockCurrentV1(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker) {
		return zero, ErrTaskConflict
	}
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	n := len(i.review.Roster.Members)
	if e != nil || n < 2 || v.HeadDigest != head || v.Sequence != uint64(3+n) || len(v.Claims) != n || v.ActiveSlots != n ||
		v.NativeScope == nil || v.SharedOutput != nil || v.NativeScope.Pending != nil || v.NativeScope.Grant == nil || v.NativeScope.Pin == nil || v.NativeScope.Snapshot == nil ||
		!v.NativeScope.Selection.ScopedPermission || v.NativeScope.Selection.SharedOutput || !reflect.DeepEqual(v.NativeScope.Selection.Roster, i.review.Roster) || !reflect.DeepEqual(*v.NativeScope.Grant, o.grant) ||
		v.NativeScope.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) || v.NativeScope.Snapshot.Head != o.head || o.head.Sequence != 0 {
		return zero, ErrTaskConflict
	}
	expectedPin := task.GoalDAGParentScopedPermissionPinV1{Device: o.pin.Device, Inode: o.pin.Inode, DirectoryDevice: o.pin.DirectoryDevice, DirectoryInode: o.pin.DirectoryInode, ScopeKey: o.pin.ScopeKey, GrantDigest: o.pin.GrantDigest}
	if *v.NativeScope.Pin != expectedPin {
		return zero, ErrTaskConflict
	}
	pinDigest, e := task.GoalDAGNativeScopedPermissionPinDigestV1(*v.NativeScope.Pin, *v.NativeScope.Grant)
	if e != nil {
		return zero, e
	}
	for j, m := range i.review.Roster.Members {
		claim, ce := i.review.Roster.CurrentWorkerClaim(row, m.Subject)
		event := row.GoalDAGParentAuthority.Events[j+3]
		if ce != nil || m.Subject.Role != "worker" || claim.Parked || claim.LastAsk != nil || claim.TaskID != task.ID(m.Subject.TaskID) || claim.NodeDigest != m.NodeDigest || claim.PhysicalScopeDigest != m.PhysicalScopeDigest || event.Kind != task.GoalDAGParentCapacityClaimV1 || event.TaskID != claim.TaskID || event.ClaimDigest != claim.ClaimDigest {
			return zero, ErrTaskConflict
		}
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(ctx, i.parentPin, row.ID, row.Revision, head)
	if e != nil || !reflect.DeepEqual(cold, row) || goalDAGParentClaimOriginV1(a, i.genesis, cold) != nil || goalDAGParentUnselectedLedgerAbsentV1(ctx, a, v.NativeScope.Selection) != nil || !i.ledgerExact(ctx, o.grant, o.pin, o.head) ||
		a.pristineExternal(ctx) != nil || o.held.Load() || ctx.Err() != nil || !time.Now().Before(deadline) {
		return zero, ErrTaskConflict
	}
	return goalDAGNativeSelectedMatchParentV1{view: v, pinDigest: pinDigest}, nil
}

// Build the exact shape from the original prepared row, original reviewed
// definition and current actual selected parent/ledger. No ID is minted;
// sibling prepared/attached proof, write leases and one use live phase are
// the separate future owner bridge's responsibility.
func (s Service) goalDAGNativeSelectedPreparedWorkflowPayloadV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, parent, prepared task.Task, definitionJSON []byte) (workflow.RunCreatedPayload, error) {
	var zero workflow.RunCreatedPayload
	b := prepared.WorkflowBinding
	if ctx == nil || ctx.Err() != nil || b == nil || b.GoalDAGClaim == nil || b.GoalDAGClaim.NativeParent == nil || b.Attached || b.PlanMode != task.GoalDAGNativeSelectedClaimBindingModeV1 || prepared.ValidateSchema() != nil {
		return zero, ErrTaskConflict
	}
	d, n := b.GoalDAGClaim, b.GoalDAGClaim.NativeParent
	if n.SelectedMode != task.GoalDAGNativeScopedOnlyV1 || parent.Revision != n.ObservedParentRevision || !time.Now().Before(n.ExpiresAt) {
		return zero, ErrTaskConflict
	}
	facts, e := goalDAGNativeSelectedMatchParentFactsV1(ctx, o, parent, n.ObservedParentHead)
	if e != nil || facts.view.Sequence != n.ObservedParentSequence || n.ScopedGrantDigest != facts.view.NativeScope.Pin.GrantDigest || n.RosterDigest != facts.view.NativeScope.Selection.Roster.Digest {
		return zero, ErrTaskConflict
	}
	roster := facts.view.NativeScope.Selection.Roster
	i, a := o.intent, o.intent.activation
	var child goalDAGObservedScopeV1
	found := false
	for j, item := range a.items {
		if item.TaskID == prepared.ID {
			child = a.children[j]
			found = true
			break
		}
	}
	if !found || child.recheck() != nil || rejectResidentMiniMaxReservedMutationV1(child.scope.StateDir) != nil || goalDAGAttachmentNoJournalV1(child) != nil {
		return zero, ErrTaskConflict
	}
	node, ok := goalDAGFindNodeV1(a.review.Graph, prepared.ID)
	if !ok {
		return zero, ErrTaskConflict
	}
	var member task.GoalDAGParentNativeMemberV1
	for _, m := range roster.Members {
		if m.Subject.TaskID == string(prepared.ID) && m.Subject.Role == "worker" {
			member = m
			break
		}
	}
	if member.PatchLeaf == nil {
		return zero, ErrTaskConflict
	}
	coords := task.GoalDAGNativeWorkerCoordinatesV1{RunID: member.Subject.RunID, CreationEventID: member.CreationEventID, SessionID: member.Subject.SessionID, ConfigFingerprint: member.Subject.ConfigFingerprint, ToolManifestDigest: member.Subject.ToolManifestDigest, MaxModelRequests: member.MaxModelRequests}
	if coords != n.Worker {
		return zero, ErrTaskConflict
	}
	original := prepared
	original.SchemaVersion = task.SchemaVersion
	original.WorkflowBinding = nil
	original.Revision = d.ChildTaskRevision
	original.UpdatedAt = d.ChildUpdatedAt
	expected, e := task.NewGoalDAGNativeClaimBindingV1(parent, n.ObservedParentHead, original, coords, &roster, n.PreparedAt)
	if e != nil || !reflect.DeepEqual(expected, *b) {
		return zero, ErrTaskConflict
	}
	reconstructed := original
	if e = reconstructed.PrepareGoalDAGNativeClaimV1(expected); e != nil {
		return zero, e
	}
	reconstructed.Revision++
	if !reflect.DeepEqual(reconstructed, prepared) {
		return zero, ErrTaskConflict
	}
	read, assign, e := tasksqlite.ReadColdTask(ctx, child.scope.databasePath(child.hash), prepared.ID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(read, prepared) {
		return zero, ErrTaskConflict
	}
	exactRaw, e := goalDAGAttachmentDefinitionBytesV1(child, prepared)
	if e != nil || !bytes.Equal(exactRaw, definitionJSON) {
		return zero, ErrTaskConflict
	}
	def, fp, e := goalDAGPreparedDefinitionV1(prepared, exactRaw, child.scope.Config)
	if e != nil || fp != coords.ConfigFingerprint {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	actualFP, cap, fe := goalDAGNativeChildWorkerFactsV1(ctx, child, node, original)
	registryFP, manifest, me := goalDAGParentScopedWorkerCoordinatesV1(ctx, child, node)
	if fe != nil || me != nil || actualFP != fp || registryFP != fp || manifest != coords.ToolManifestDigest || cap != coords.MaxModelRequests {
		return zero, ErrTaskConflict
	}
	leaf, e := goalDAGParentScopedLeafV1(ctx, child, *member.PatchLeaf)
	before, ok := i.leaves[prepared.ID]
	if e != nil || !ok || !goalDAGParentScopedSameLeafV1(before, leaf) {
		return zero, ErrTaskConflict
	}
	td, te := task.GoalDAGPreparedTaskDigestV1(prepared)
	bd, be := task.GoalDAGPreparedBindingDigestV1(*b)
	if te != nil || be != nil {
		return zero, ErrTaskConflict
	}
	marker := &workflow.GoalDAGClaimIntentV1{
		Version: 1, GoalID: string(d.GoalID), GoalRevision: d.GoalRevision, ParentScopeDigest: d.ParentScopeDigest, GraphDigest: d.GraphDigest, GrantDigest: d.GrantDigest, NodeDigest: d.NodeDigest, ClaimDigest: d.ClaimDigest,
		GoalCriterionID: d.GoalCriterionID, ChildCriterionID: d.ChildCriterionID, ChildTaskID: string(d.ChildTaskID), ChildTaskRevision: d.ChildTaskRevision, PreparedRevision: prepared.Revision, PreparedTaskDigest: td, BindingDigest: bd,
		ChildPhysicalScopeDigest: d.ChildPhysicalScopeDigest, ReviewedPlanDigest: d.PlanDigest, MaxModelRequests: d.MaxModelRequests, WorkerRunID: coords.RunID, WorkerCreationEventID: coords.CreationEventID, WorkerConfigFingerprint: coords.ConfigFingerprint,
		GoalDAGNativeSelectedClaimV1: workflow.GoalDAGNativeSelectedClaimV1{
			BindingMode: workflow.GoalDAGNativeSelectedBindingModeV1, SelectedMode: workflow.GoalDAGNativeScopedOnlyModeV1, SelectionDigest: n.SelectionDigest, ParentMandateDigest: n.MandateDigest,
			ClaimSequence: n.ClaimSequence, ClaimPreviousHash: n.ClaimPreviousHash, ClaimEventHash: n.ClaimEventHash, ClaimedAt: n.ClaimedAt.Format(time.RFC3339Nano), ObservedParentSequence: n.ObservedParentSequence, ObservedParentRevision: n.ObservedParentRevision, ObservedParentHead: n.ObservedParentHead, ObservedParentUpdatedAt: n.ObservedParentUpdatedAt.Format(time.RFC3339Nano),
			PreparedAt: n.PreparedAt.Format(time.RFC3339Nano), ExpiresAt: n.ExpiresAt.Format(time.RFC3339Nano), RosterDigest: n.RosterDigest, NativeCoordinateDigest: n.NativeCoordinateDigest, ScopedGrantDigest: n.ScopedGrantDigest, ScopedPermissionPinDigest: facts.pinDigest, WorkerRole: "worker", WorkerToolManifestDigest: coords.ToolManifestDigest, WorkerMaxModelRequests: coords.MaxModelRequests,
		},
	}
	ref := taskWorkflowDefinitionRef(*b)
	steps := workflowStepSpecs(def)
	// Repeat original sources around the factual observation. Actual App apply
	// separately uses the original live owner and held child/workflow leases.
	after, e := goalDAGNativeSelectedMatchParentFactsV1(ctx, o, parent, n.ObservedParentHead)
	latest, assigned, le := tasksqlite.ReadColdTask(ctx, child.scope.databasePath(child.hash), prepared.ID)
	rawAfter, re := goalDAGAttachmentDefinitionBytesV1(child, prepared)
	leafAfter, pe := goalDAGParentScopedLeafV1(ctx, child, *member.PatchLeaf)
	if e != nil || le != nil || re != nil || pe != nil || after.pinDigest != facts.pinDigest || len(assigned) != 0 || !reflect.DeepEqual(latest, prepared) || !bytes.Equal(rawAfter, exactRaw) || !goalDAGParentScopedSameLeafV1(before, leafAfter) || child.recheck() != nil || goalDAGAttachmentNoJournalV1(child) != nil {
		return zero, ErrTaskConflict
	}
	return workflow.RunCreatedPayload{Steps: steps, PlanSHA256: workflow.GoalDAGClaimPlanSHA256V1(steps, ref.Artifact.SHA256, child.scope.Config.Fingerprint()), ConfigFingerprint: child.scope.Config.Fingerprint(), AuthorizationSource: workflow.TaskWorkflowAuthorization, Definition: &ref, SessionID: coords.SessionID, TaskID: string(prepared.ID), GoalDAGClaimIntent: marker}, nil
}

// In-memory event validation, not proof of a persisted event. The future live
// bridge must use actual pinned B240 append/readback and pass that exact event
// before creating an original Task attachment.
func (s Service) goalDAGNativeSelectedAttachmentCandidateV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, parent, prepared task.Task, created workflow.Event, definitionJSON []byte) (task.GoalDAGClaimAttachmentV1, error) {
	var zero task.GoalDAGClaimAttachmentV1
	want, e := s.goalDAGNativeSelectedPreparedWorkflowPayloadV1(ctx, o, parent, prepared, definitionJSON)
	if e != nil {
		return zero, e
	}
	n := prepared.WorkflowBinding.GoalDAGClaim.NativeParent
	if created.SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 || created.Type != workflow.EventRunCreated || created.Seq != 1 || created.PrevHash != workflow.GenesisHash || created.WorkflowID != workflow.ID(prepared.WorkflowBinding.WorkflowID) || created.WorkspaceHash != prepared.WorkspaceHash ||
		created.OccurredAt.IsZero() || created.OccurredAt.Location() != time.UTC || created.OccurredAt.Before(n.PreparedAt) || !created.OccurredAt.Before(n.ExpiresAt) || created.OccurredAt.After(time.Now().UTC()) || workflow.ValidateGoalDAGClaimDefinitionV1(created, definitionJSON) != nil {
		return zero, ErrTaskConflict
	}
	canonical, e := canonicaljson.NormalizeObjectMembers(created.Payload)
	expected, ee := canonicaljson.Marshal(want)
	if e != nil || ee != nil || !bytes.Equal(canonical, expected) {
		return zero, ErrTaskConflict
	}
	snapshot, e := workflow.Project([]workflow.Event{created})
	if e != nil || snapshot == nil || snapshot.GoalDAGClaimIntent == nil || !reflect.DeepEqual(*snapshot.GoalDAGClaimIntent, *want.GoalDAGClaimIntent) || snapshot.LastSeq != 1 || snapshot.TaskID != string(prepared.ID) || snapshot.SessionID != want.SessionID || len(snapshot.Attempts) != 0 {
		return zero, ErrTaskConflict
	}
	m := snapshot.GoalDAGClaimIntent
	markerDigest, e := canonicaljson.Fingerprint("yifold.goal-dag.workflow-created-marker.v1", *m)
	if e != nil {
		return zero, e
	}
	a := task.GoalDAGClaimAttachmentV1{Version: 1, PreparedRevision: prepared.Revision, PreparedUpdatedAt: prepared.UpdatedAt, PreparedTaskDigest: m.PreparedTaskDigest, BindingDigest: m.BindingDigest, CreatedSequence: created.Seq, CreatedEventID: created.EventID, CreatedAt: created.OccurredAt, CreatedEventHash: created.EventHash, CreatedMarkerDigest: markerDigest, SessionID: snapshot.SessionID, WorkerRunID: m.WorkerRunID, WorkerCreationEventID: m.WorkerCreationEventID, WorkerConfigFingerprint: m.WorkerConfigFingerprint, NativeSelectedMode: n.SelectedMode, NativeSelectionDigest: m.SelectionDigest, NativeWorkerCoordinateDigest: m.NativeCoordinateDigest, NativeScopedPermissionPinDigest: m.ScopedPermissionPinDigest, NativeWorkerRole: m.WorkerRole}
	// Prove only the pure exact next row shape; do not open a write store.
	candidate := prepared
	if e = candidate.AttachGoalDAGNativeSelectedClaimV1(a); e != nil {
		return zero, e
	}
	candidate.Revision++
	if candidate.ValidateSchema() != nil {
		return zero, ErrTaskConflict
	}
	return a, nil
}
