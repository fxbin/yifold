// [INPUT]: 同次原 B120 领取及 B125 prepared live witness、原保存定义与作用域。
// [OUTPUT]: 仅实际 schema12 WorkflowCreated seq1 和原 schema9 Task attached CAS。
// [POS]: 私有一次性 attach；任何错误/崩溃只能保留事实 HOLD，不创建 Run、派发、批准或验收。
package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

type goalDAGRootAttachmentV1 struct {
	ClaimRecorded, Prepared, WorkflowCreated, Attached bool
	ClaimDigest                                        string
	Task                                               task.Task
	Created                                            workflow.Event
}

// Private in-memory token only. Never reconstruct from persisted scope/record.
// B135 pure matcher still observes Prepared during creation and readback; the
// separate attachOnce is consumed before any side effect or coordinate mint.
type goalDAGAttachTokenV1 struct {
	self               *goalDAGAttachTokenV1
	used               atomic.Bool
	witness            *goalDAGLiveWitnessV1
	coords             goalDAGFirstWorkerCoordinatesV1
	coordsDigest       string
	attachedTaskDigest string
	attachedRevision   uint64
	createdHead        workflowsqlite.ColdWorkflowHeadV1
}

func goalDAGAttachCoordinatesDigestV1(w *goalDAGLiveWitnessV1, c goalDAGFirstWorkerCoordinatesV1) (string, error) {
	if w == nil || !c.valid() {
		return "", ErrTaskConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.attach-token-coordinates.v1", struct {
		PreparedTaskDigest, BindingDigest, WorkflowID string
		Coordinates                                   goalDAGFirstWorkerCoordinatesV1
	}{w.preparedTaskDigest, w.preparedBindingDigest, w.preparedWorkflowID, c})
}
func newGoalDAGAttachTokenV1(current task.Task, w *goalDAGLiveWitnessV1) (*goalDAGAttachTokenV1, error) {
	if w == nil || w.self != w || w.phase.Load() != goalDAGLivePreparedV1 || !w.attachOnce.CompareAndSwap(false, true) {
		return nil, ErrTaskConflict
	}
	if !goalDAGPreparedWitnessMatchesV1(current, w) {
		w.phase.CompareAndSwap(goalDAGLivePreparedV1, goalDAGLiveFailedV1)
		return nil, ErrTaskConflict
	}
	coords := goalDAGFirstWorkerCoordinatesV1{RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session")}
	digest, e := goalDAGAttachCoordinatesDigestV1(w, coords)
	if e != nil {
		w.phase.CompareAndSwap(goalDAGLivePreparedV1, goalDAGLiveFailedV1)
		return nil, e
	}
	t := &goalDAGAttachTokenV1{witness: w, coords: coords, coordsDigest: digest}
	t.self = t
	return t, nil
}
func (t *goalDAGAttachTokenV1) begin() bool {
	return t != nil && t.self == t && t.witness != nil && t.witness.self == t.witness && t.witness.attachOnce.Load() && t.witness.phase.Load() == goalDAGLivePreparedV1 && t.used.CompareAndSwap(false, true)
}
func (t *goalDAGAttachTokenV1) fail() {
	if t != nil && t.self == t && t.witness != nil {
		t.witness.phase.CompareAndSwap(goalDAGLivePreparedV1, goalDAGLiveFailedV1)
	}
}
func (t *goalDAGAttachTokenV1) coordinatesValid() bool {
	if t == nil || t.self != t || !t.used.Load() {
		return false
	}
	got, e := goalDAGAttachCoordinatesDigestV1(t.witness, t.coords)
	return e == nil && got == t.coordsDigest
}

func goalDAGLiveParentPinV1(w *goalDAGLiveWitnessV1) goalDAGPreparationParentPinV1 {
	return goalDAGPreparationParentPinV1{parent: w.parent, grant: w.grant, claim: w.record, grantPin: w.grantPin, claimPin: w.claimPin, baseInfo: w.baseInfo, criterion: w.criterion}
}

// P0 only accepts a fresh child with no existing Journal/sidecars. This is
// conservative before the future independent historical Run identity check.
func goalDAGAttachmentNoJournalV1(child goalDAGObservedScopeV1) error {
	path := filepath.Join(child.scope.StateDir, "workspaces", safeWorkspaceDir(child.hash), "runs.db")
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(path + suffix); !errors.Is(e, os.ErrNotExist) {
			return errors.Join(ErrTaskConflict, e)
		}
	}
	return child.recheck()
}

// P0 uses a fresh original child Workflow scope: saved definitions are
// admissible, but any pre-existing event (including unrelated/orphan history)
// is ambiguous. Only before creation; after Created use exact seq1 readback.
func goalDAGAttachmentChildHistoryClearV1(ctx context.Context, child goalDAGObservedScopeV1) error {
	if len(child.databaseFiles) != 2 {
		return ErrTaskConflict
	}
	if e := child.recheck(); e != nil {
		return e
	}
	if e := workflowsqlite.RequireColdGoalDAGParentWorkflowHistoryClearV1(ctx, workflowDBPath(child.scope.StateDir, child.hash), child.databaseFiles[1], child.hash); e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	return child.recheck()
}

func goalDAGAttachmentDefinitionBytesV1(child goalDAGObservedScopeV1, current task.Task) ([]byte, error) {
	if current.WorkflowBinding == nil {
		return nil, ErrTaskConflict
	}
	ref := taskWorkflowDefinitionRef(*current.WorkflowBinding)
	if e := ref.Validate(); e != nil {
		return nil, e
	}
	digest := strings.TrimPrefix(ref.Artifact.SHA256, "sha256:")
	if len(digest) != 64 || !validResidentDigest(ref.Artifact.SHA256) {
		return nil, ErrTaskConflict
	}
	root := manifestArtifactRoot(child.scope.StateDir, child.hash)
	path := filepath.Join(root, "sha256", digest[:2], digest)
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil || resolved != path {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	b, e := (&artifact.Store{Root: root}).OpenBounded(ref.Artifact, workflow.MaxDefinitionArtifactBytes)
	if e != nil || int64(len(b)) != ref.Artifact.Bytes {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	return b, nil
}

// An exact post-append physical DB pin may have a new size/mtime, never a new
// inode. Typed cold read must return exactly the actual Created chain head.
func goalDAGAttachmentReadCreatedV1(ctx context.Context, child goalDAGObservedScopeV1, created workflow.Event) (workflow.Event, error) {
	var zero workflow.Event
	if len(child.databaseFiles) != 2 || created.Seq != 1 || created.Type != workflow.EventRunCreated || created.SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 {
		return zero, ErrTaskConflict
	}
	path := workflowDBPath(child.scope.StateDir, child.hash)
	info, e := os.Lstat(path)
	if e != nil || !os.SameFile(info, child.databaseFiles[1]) || info.Mode() != child.databaseFiles[1].Mode() {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, path, info, child.hash, created.WorkflowID, &workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: created.EventHash})
	if e != nil || len(chain.Events) != 1 || !reflect.DeepEqual(chain.Events[0], created) || chain.Snapshot == nil || chain.Snapshot.GoalDAGClaimIntent == nil || chain.Snapshot.LastSeq != 1 || chain.Snapshot.ResumeIndex != 0 || len(chain.Snapshot.Attempts) != 0 {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return chain.Events[0], nil
}
func goalDAGAttachmentReceiptV1(prepared task.Task, created workflow.Event, token *goalDAGAttachTokenV1) (task.GoalDAGClaimAttachmentV1, error) {
	var zero task.GoalDAGClaimAttachmentV1
	snapshot, e := workflow.Project([]workflow.Event{created})
	if e != nil || snapshot.GoalDAGClaimIntent == nil || snapshot.LastSeq != 1 || !token.coordinatesValid() {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	m := snapshot.GoalDAGClaimIntent
	digest, e := canonicaljson.Fingerprint("yifold.goal-dag.workflow-created-marker.v1", *m)
	if e != nil || m.WorkerRunID != string(token.coords.RunID) || m.WorkerCreationEventID != token.coords.CreationEventID || snapshot.SessionID != token.coords.SessionID || m.PreparedTaskDigest != token.witness.preparedTaskDigest || m.BindingDigest != token.witness.preparedBindingDigest {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return task.GoalDAGClaimAttachmentV1{Version: 1, PreparedRevision: prepared.Revision, PreparedUpdatedAt: prepared.UpdatedAt, PreparedTaskDigest: m.PreparedTaskDigest, BindingDigest: m.BindingDigest, CreatedSequence: created.Seq, CreatedEventID: created.EventID, CreatedAt: created.OccurredAt, CreatedEventHash: created.EventHash, CreatedMarkerDigest: digest, SessionID: snapshot.SessionID, WorkerRunID: m.WorkerRunID, WorkerCreationEventID: m.WorkerCreationEventID, WorkerConfigFingerprint: m.WorkerConfigFingerprint}, nil
}

// Validate actual parent, prepared child, saved definition and no Journal
// under the live workflow→child workspace lock order. The parent is reread
// cold only, never locked while holding child resources.
func (service Service) recheckGoalDAGAttachmentPreparedV1(ctx context.Context, child goalDAGObservedScopeV1, plan GoalDAGPlanV1, node GoalDAGNodeV1, pin goalDAGPreparationParentPinV1, prepared task.Task, definitionJSON []byte, token *goalDAGAttachTokenV1) error {
	if !token.coordinatesValid() || !goalDAGPreparedWitnessMatchesV1(prepared, token.witness) {
		return ErrTaskConflict
	}
	if e := service.verifyGoalDAGPreparationParentV1(ctx, pin, plan, node, true); e != nil {
		return e
	}
	if e := child.recheck(); e != nil {
		return e
	}
	current, a, e := tasksqlite.ReadColdTask(ctx, child.scope.databasePath(child.hash), node.TaskID)
	if e != nil || len(a) != 0 || !reflect.DeepEqual(current, prepared) {
		return errors.Join(ErrTaskConflict, e)
	}
	original := prepared
	original.SchemaVersion = task.SchemaVersion
	original.Revision = prepared.WorkflowBinding.GoalDAGClaim.ChildTaskRevision
	original.UpdatedAt = prepared.WorkflowBinding.GoalDAGClaim.ChildUpdatedAt
	original.WorkflowBinding = nil
	if e = goalDAGPreparationCheckPlanV1(ctx, child, node, original); e != nil {
		return e
	}
	raw, e := goalDAGAttachmentDefinitionBytesV1(child, prepared)
	if e != nil || !bytes.Equal(raw, definitionJSON) {
		return errors.Join(ErrTaskConflict, e)
	}
	return goalDAGAttachmentNoJournalV1(child)
}

// reservePrepareAndAttachGoalDAGRootV1 keeps all live authority in the same
// uninterrupted invocation; on failure no old claim or marker is redeemed.
func (service Service) reservePrepareAndAttachGoalDAGRootV1(ctx context.Context, parent TaskScope, plan GoalDAGPlanV1, grantDigest string, item GoalDAGPreviewItemV1) (goalDAGRootAttachmentV1, error) {
	var zero goalDAGRootAttachmentV1
	if ctx == nil || ctx.Err() != nil {
		return zero, ErrTaskConflict
	}
	normalized, e := plan.Normalize()
	if e != nil {
		return zero, e
	}
	plan = normalized
	node, found := goalDAGFindNodeV1(plan, item.TaskID)
	if !found || len(node.DependsOn) != 0 || item.Plan != node.Plan || item.GoalCriterionID != node.GoalCriterionID {
		return zero, ErrTaskConflict
	}
	attempt, e := service.reserveGoalDAGRootWithWitnessV1(ctx, parent, plan, grantDigest, item)
	if e != nil {
		return zero, e
	}
	out := goalDAGRootAttachmentV1{ClaimRecorded: true, ClaimDigest: attempt.Record.ClaimDigest}
	prepared, e := service.prepareGoalDAGRootFromLiveWitnessV1(ctx, parent, plan, item, attempt.Witness)
	if e != nil || !prepared.Prepared {
		return out, errors.Join(ErrTaskConflict, e)
	}
	out.Prepared = true
	out.Task = prepared.Task
	token, e := newGoalDAGAttachTokenV1(prepared.Task, attempt.Witness)
	if e != nil {
		return out, e
	}
	return service.attachGoalDAGRootFromLiveTokenV1(ctx, parent, plan, item, token)
}

// No generic or historical attach path. The token is consumed before locking or
// append; any subsequent failure preserves whatever durable boundary succeeded.
func (service Service) attachGoalDAGRootFromLiveTokenV1(ctx context.Context, parentInput TaskScope, plan GoalDAGPlanV1, item GoalDAGPreviewItemV1, token *goalDAGAttachTokenV1) (goalDAGRootAttachmentV1, error) {
	var zero goalDAGRootAttachmentV1
	if !token.begin() {
		return zero, ErrTaskConflict
	}
	defer token.fail()
	w := token.witness
	hold := goalDAGRootAttachmentV1{ClaimRecorded: true, Prepared: true, ClaimDigest: w.record.ClaimDigest}
	if ctx == nil || ctx.Err() != nil || !token.coordinatesValid() {
		return hold, ErrTaskConflict
	}
	normalized, e := plan.Normalize()
	if e != nil {
		return hold, e
	}
	plan = normalized
	n, found := goalDAGFindNodeV1(plan, item.TaskID)
	nd, de := n.Digest()
	gd, ge := plan.Digest()
	if !found || de != nil || ge != nil || len(n.DependsOn) != 0 || item.Plan != n.Plan || item.GoalCriterionID != n.GoalCriterionID || w.record.TaskID != n.TaskID || w.record.NodeDigest != nd || w.record.GraphDigest != gd {
		return hold, errors.Join(ErrTaskConflict, de, ge)
	}
	parent, e := observeGoalDAGScopeV1(parentInput)
	if e != nil {
		return hold, e
	}
	if e = parent.pinDatabases(false); e != nil {
		return hold, e
	}
	if !sameGoalDAGLiveScopeV1(parent, w.parent) {
		return hold, ErrTaskConflict
	}
	child, e := goalDAGPreparationObserveChildV1(item.Scope, parent, n)
	if e != nil {
		return hold, e
	}
	if !sameGoalDAGLiveScopeV1(child, w.child) {
		return hold, ErrTaskConflict
	}
	// Existing execution lock order: workflow lock then original child workspace
	// lock. Never hold the parent workspace lock across either operation.
	wfLock, e := lockWorkflowInstance(child.scope.StateDir, child.hash, workflow.ID(w.preparedWorkflowID))
	if e != nil {
		return hold, e
	}
	defer wfLock.Release()
	childLock, e := acquireWorkspaceLock(child.scope.StateDir, child.hash)
	if e != nil {
		return hold, e
	}
	defer childLock.Release()
	if e = rejectResidentMiniMaxReservedMutationV1(child.scope.StateDir); e != nil {
		return hold, e
	}
	pin := goalDAGLiveParentPinV1(w)
	if e = service.verifyGoalDAGPreparationParentV1(ctx, pin, plan, n, true); e != nil {
		return hold, e
	}
	status, e := goalDAGPreparationChildStatusV1(ctx, child, plan, n, pin)
	if e != nil || !status.Prepared || !goalDAGPreparedWitnessMatchesV1(status.Task, w) {
		return hold, errors.Join(ErrTaskConflict, e)
	}
	prepared := status.Task
	hold.Task = prepared
	if e = goalDAGAttachmentChildHistoryClearV1(ctx, child); e != nil {
		return hold, e
	}
	raw, e := goalDAGAttachmentDefinitionBytesV1(child, prepared)
	if e != nil {
		return hold, e
	}
	payload, e := goalDAGPreparedWorkflowPayloadV1(prepared, raw, child.scope.Config, w, token.coords)
	if e != nil {
		return hold, e
	}
	body, e := canonicaljson.Marshal(payload)
	if e != nil {
		return hold, e
	}
	if e = service.recheckGoalDAGAttachmentPreparedV1(ctx, child, plan, n, pin, prepared, raw, token); e != nil {
		return hold, e
	}
	if e = goalDAGPreparationNoWorkflowV1(ctx, child, w.preparedWorkflowID); e != nil {
		return hold, e
	}
	if e = goalDAGAttachmentChildHistoryClearV1(ctx, child); e != nil {
		return hold, e
	}
	now := time.Now().UTC()
	if now.Before(prepared.UpdatedAt) || !w.grant.active(now) {
		return hold, ErrTaskConflict
	}
	created, e := workflowsqlite.AppendGoalDAGClaimCreatedV1(ctx, workflowDBPath(child.scope.StateDir, child.hash), child.databaseFiles[1], workflow.EventDraft{WorkflowID: workflow.ID(w.preparedWorkflowID), WorkspaceHash: child.hash, Type: workflow.EventRunCreated, Payload: body, OccurredAt: now}, raw)
	if e != nil {
		return hold, e
	} // even an unconfirmed commit cannot be replayed.
	actual, e := goalDAGAttachmentReadCreatedV1(ctx, child, created)
	if e != nil {
		return hold, e
	}
	if e = validateGoalDAGPreparedWorkflowCreationV1(prepared, actual, raw, child.scope.Config, w, token.coords); e != nil {
		return hold, e
	}
	hold.WorkflowCreated = true
	hold.Created = actual
	if e = service.recheckGoalDAGAttachmentPreparedV1(ctx, child, plan, n, pin, prepared, raw, token); e != nil {
		return hold, e
	}
	a, e := goalDAGAttachmentReceiptV1(prepared, actual, token)
	if e != nil {
		return hold, e
	}
	// Exact child row CAS uses the original pinned existing-only TaskDB; B138
	// rechecks strict schema, canonical prior prepared row and zero assignments.
	store, e := openGoalDAGPreparationChildV1(ctx, child)
	if e != nil {
		return hold, e
	}
	current, assign, e := store.Read(ctx, n.TaskID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(current, prepared) {
		return hold, errors.Join(ErrTaskConflict, e, store.Close())
	}
	if e = current.AttachGoalDAGClaimV1(a); e != nil {
		return hold, errors.Join(e, store.Close())
	}
	current.UpdatedAt = time.Now().UTC()
	if current.UpdatedAt.Before(actual.OccurredAt) || !w.grant.active(current.UpdatedAt) {
		return hold, errors.Join(ErrTaskConflict, store.Close())
	}
	if e = service.recheckGoalDAGAttachmentPreparedV1(ctx, child, plan, n, pin, prepared, raw, token); e != nil {
		return hold, errors.Join(e, store.Close())
	}
	if _, e = goalDAGAttachmentReadCreatedV1(ctx, child, actual); e != nil {
		return hold, errors.Join(e, store.Close())
	}
	if e = store.CommitGoalDAGClaimAttachmentV1(ctx, current); e != nil {
		return hold, errors.Join(e, store.Close())
	}
	if e = store.Close(); e != nil {
		return hold, e
	}
	attached, assign, e := tasksqlite.ReadColdTask(ctx, child.scope.databasePath(child.hash), n.TaskID)
	expected := current
	expected.Revision++
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(attached, expected) || attached.ValidateSchema() != nil {
		return hold, errors.Join(ErrTaskConflict, e)
	}
	if _, e = goalDAGAttachmentReadCreatedV1(ctx, child, actual); e != nil {
		return hold, e
	}
	if e = validateGoalDAGPreparedWorkflowCreationV1(prepared, actual, raw, child.scope.Config, w, token.coords); e != nil {
		return hold, e
	}
	original := prepared
	original.SchemaVersion = task.SchemaVersion
	original.Revision = prepared.WorkflowBinding.GoalDAGClaim.ChildTaskRevision
	original.UpdatedAt = prepared.WorkflowBinding.GoalDAGClaim.ChildUpdatedAt
	original.WorkflowBinding = nil
	if e = goalDAGPreparationCheckPlanV1(ctx, child, n, original); e != nil {
		return hold, e
	}
	rawAfter, e := goalDAGAttachmentDefinitionBytesV1(child, prepared)
	if e != nil || !bytes.Equal(rawAfter, raw) {
		return hold, errors.Join(ErrTaskConflict, e)
	}
	if e = goalDAGAttachmentNoJournalV1(child); e != nil {
		return hold, e
	}
	if e = service.verifyGoalDAGPreparationParentV1(ctx, pin, plan, n, true); e != nil {
		return hold, e
	}
	digest, e := canonicaljson.Fingerprint("yifold.goal-dag.attached-task.v1", attached)
	if e != nil {
		return hold, e
	}
	token.attachedTaskDigest = digest
	token.attachedRevision = attached.Revision
	token.createdHead = workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: actual.EventHash}
	if !w.phase.CompareAndSwap(goalDAGLivePreparedV1, goalDAGLiveAttachedV1) {
		return hold, ErrTaskConflict
	}
	hold.Attached = true
	hold.Task = attached
	return hold, nil
}
