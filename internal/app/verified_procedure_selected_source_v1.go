//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Private current selected read witness, never a start/permission token.
// A persisted Created marker cannot mint this: the same original captured
// open descriptors, consumed selection, exact committed schema11 Task and
// active original lock are required. It does not publish material or create
// a Workflow. Actual native creation/attachment/dispatch are separate.
type verifiedProcedureSelectedSourceV1 struct {
	self                     *verifiedProcedureSelectedSourceV1
	selection                *verifiedProcedurePreparedSelectionV1
	pins                     *verifiedProcedureSourcePinsV1
	held                     *lock.Lock
	actual                   task.Task
	taskPin, workflowPin     os.FileInfo
	source                   workflowsqlite.VerifiedProcedureAcceptedSourceAnchorV1
	selected                 workflowsqlite.VerifiedProcedureSelectedCreatedAnchorV1
	event                    workflow.Event
	definitionJSON, material []byte
	expires                  time.Time
}

func verifiedProcedureReservedDigestsV1(row task.Task) (string, string, error) {
	if row.WorkflowBinding == nil || row.SchemaVersion != task.VerifiedProcedureAssistSchemaVersionV1 || row.ValidateSchema() != nil {
		return "", "", ErrRunExperiencePreviewV1
	}
	a, e := canonicaljson.Fingerprint("yifold.verified-procedure.reserved-task.v1", row)
	if e != nil {
		return "", "", e
	}
	b, e := canonicaljson.Fingerprint("yifold.verified-procedure.reserved-binding.v1", *row.WorkflowBinding)
	return a, b, e
}
func verifiedProcedureSelectedSourceAnchorV1(ctx context.Context, c *verifiedProcedurePreparedSelectionV1, pins *verifiedProcedureSourcePinsV1, workflowPin os.FileInfo) (workflowsqlite.VerifiedProcedureAcceptedSourceAnchorV1, error) {
	var zero workflowsqlite.VerifiedProcedureAcceptedSourceAnchorV1
	if ctx == nil || ctx.Err() != nil || c == nil || c.self != c || pins == nil || pins.selection != c || workflowPin == nil {
		return zero, ErrRunExperiencePreviewV1
	}
	q := c.source
	h := q.Scope.WorkspaceHash
	source := workflowsqlite.VerifiedProcedureAcceptedSourceAnchorV1{WorkflowID: workflow.ID(q.Workflow.WorkflowID), TaskID: string(q.TaskID), SourcePinDigest: pins.digest, Head: workflowsqlite.ColdWorkflowHeadV1{Sequence: q.Workflow.Sequence, EventHash: strings.TrimPrefix(q.Workflow.EventHash, "sha256:")}, RunIDs: [3]domain.RunID{q.WorkerRunID, q.ProgramRunID, q.RunID}}
	path := workflowDBPath(c.scope.StateDir, h)
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, path, workflowPin, h, source.WorkflowID, &source.Head)
	if e != nil || chain.Snapshot == nil || chain.Snapshot.Definition == nil {
		return zero, ErrRunExperiencePreviewV1
	}
	source.Definition = *chain.Snapshot.Definition
	ref := source.Definition.Artifact
	originalPath, e := experienceWorkflowRefPathV1(manifestArtifactRoot(c.scope.StateDir, h), ref.SHA256)
	if e != nil || ref.Bytes < 1 || ref.Bytes > workflow.MaxDefinitionArtifactBytes {
		return zero, ErrRunExperiencePreviewV1
	}
	original, ok := pins.objects[originalPath]
	if !ok || original.kind != "artifact" || original.fd == nil || original.info.Size() != ref.Bytes || !experienceArtifactHashV1(originalPath, original.info) {
		return zero, ErrRunExperiencePreviewV1
	}
	// Read from the original retained read-only descriptor, not a reopened
	// caller path. This private source definition is never a material payload.
	opened, e := original.fd.Stat()
	if e != nil || !verifiedProcedureSourceSameV1(original.info, opened, true) {
		return zero, ErrRunExperiencePreviewV1
	}
	body := make([]byte, int(ref.Bytes))
	n, e := original.fd.ReadAt(body, 0)
	if e != nil || n != len(body) || !experienceArtifactHashV1(originalPath, original.info) {
		return zero, ErrRunExperiencePreviewV1
	}
	opened, e = original.fd.Stat()
	if e != nil || !verifiedProcedureSourceSameV1(original.info, opened, true) {
		return zero, ErrRunExperiencePreviewV1
	}
	source.DefinitionJSON = body
	return source, nil
}

func (p *verifiedProcedureSelectedSourceV1) exactMarker() bool {
	if p == nil || p.self != p || p.selection == nil || p.selection.self != p.selection || !p.selection.used.Load() || p.pins == nil || !contract.ValidEvidenceDigest(p.pins.digest) || p.pins.selection != p.selection || !p.pins.selectedUsed.Load() || p.pins.selectedOwner.Load() != p || p.actual.WorkflowBinding == nil || p.actual.WorkflowBinding.VerifiedProcedureAssist == nil || p.actual.ValidateSchema() != nil || p.actual.ID != p.selection.target || p.actual.ID == p.selection.source.TaskID || p.actual.WorkspaceHash != p.selection.source.Scope.WorkspaceHash {
		return false
	}
	c := p.selection
	currentDigest, e := p.pins.fingerprint(c.reference.ScopeDigest)
	if e != nil || currentDigest != p.pins.digest {
		return false
	}
	b := p.actual.WorkflowBinding
	i := b.VerifiedProcedureAssist
	if p.actual.Revision != i.Receipt.PreparedRevision+1 || i.Receipt.TaskID != p.actual.ID || i.Receipt.OriginalRevision != c.original.Revision || i.Receipt.WorkflowID != b.WorkflowID || i.Receipt.PlanDigest != c.anchor.Digest || i.Receipt.ReferenceDigest != c.reference.Digest || i.Receipt.ProcedureDigest != c.procedure.Digest || i.Receipt.ChoiceArtifactDigest != c.choice.Artifact.SHA256 || i.ScopeDigest != c.reference.ScopeDigest || !p.expires.Equal(i.ExpiresAt) || p.event.WorkflowID != workflow.ID(b.WorkflowID) || p.event.WorkspaceHash != p.actual.WorkspaceHash || p.event.Seq != 1 || p.event.SchemaVersion != workflow.VerifiedProcedureAssistIntentEventSchemaV1 {
		return false
	}
	if workflow.ValidateVerifiedProcedureAssistDefinitionV1(p.event, p.definitionJSON) != nil || workflow.ValidateVerifiedProcedureAssistMaterialV1(p.event, p.material) != nil {
		return false
	}
	var created workflow.RunCreatedPayload
	if json.Unmarshal(p.event.Payload, &created) != nil || created.Definition == nil || *created.Definition != c.definition || created.Definition.ID != workflow.DefinitionID(b.DefinitionID) || created.Definition.Revision != b.DefinitionRevision || created.Definition.Artifact != b.DefinitionArtifact || created.ConfigFingerprint != b.ConfigFingerprint || created.ConfigFingerprint != c.scope.Config.Fingerprint() || created.VerifiedProcedureAssistIntent == nil {
		return false
	}
	m := created.VerifiedProcedureAssistIntent
	ad, bd, e := verifiedProcedureReservedDigestsV1(p.actual)
	if e != nil {
		return false
	}
	intentDigest, e := i.Digest()
	if e != nil {
		return false
	}
	if m.TaskID != string(p.actual.ID) || m.OriginalRevision != i.Receipt.OriginalRevision || m.PreparedRevision != i.Receipt.PreparedRevision || m.ReservedRevision != p.actual.Revision || m.PreparedReviewDigest != i.Receipt.Digest || m.SelectionIntentDigest != intentDigest || m.ReservedTaskDigest != ad || m.ReservedBindingDigest != bd || m.SourcePinDigest != p.pins.digest || m.ScopeDigest != i.ScopeDigest || m.ReviewedPlanDigest != b.ReviewedPlanDigest || m.AcceptanceDigest != p.actual.Definition.AcceptanceDigest || m.MaterialRef.SHA256 != i.Receipt.MaterialSHA256 || m.MaterialRef.Bytes != i.Receipt.MaterialBytes || m.MaxModelRequests != b.MaxModelRequests || !m.SelectedAt.Equal(i.SelectedAt) || !m.ExpiresAt.Equal(i.ExpiresAt) {
		return false
	}
	// Actual ordinary worker settings are derived from the pinned definition;
	// this selected context deliberately retains explicit manual Ask.
	var def WorkflowDefinition
	if json.Unmarshal(p.definitionJSON, &def) != nil || len(def.Nodes) != 4 {
		return false
	}
	cfg, e := workflowConfiguredNode(c.scope.Config, &def, def.Nodes[0])
	if e != nil || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "deny" || !cfg.Tools.FileEditOnly || cfg.Fingerprint() != m.WorkerConfigFingerprint {
		return false
	}
	digest, e := workflow.VerifiedProcedureAssistWorkflowMarkerDigestV1(*m)
	if e != nil || p.selected != (workflowsqlite.VerifiedProcedureSelectedCreatedAnchorV1{WorkflowID: p.event.WorkflowID, CreatedEventID: p.event.EventID, Head: workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: p.event.EventHash}, MarkerDigest: digest}) || p.source.WorkflowID != workflow.ID(c.source.Workflow.WorkflowID) || p.source.TaskID != string(c.source.TaskID) || p.source.SourcePinDigest != p.pins.digest {
		return false
	}
	raw, e := canonicaljson.Marshal(verifiedProcedurePreparedMaterialV1{Kind: "verified_procedure_reference", Boundary: "Historical verified checklist only; revalidate current target; no authority or acceptance.", Procedure: c.procedure})
	return e == nil && bytes.Equal(raw, p.material)
}

func (p *verifiedProcedureSelectedSourceV1) require(ctx context.Context, scope TaskScope, q AcceptedRunExperienceSelectionV1, workflowPin os.FileInfo) error {
	if ctx == nil || ctx.Err() != nil || p == nil || !p.exactMarker() || p.held == nil || !reflect.DeepEqual(scope, p.selection.scope) || !reflect.DeepEqual(q, p.selection.source) || !time.Now().UTC().Before(p.expires) || !verifiedProcedureSourceSameV1(p.workflowPin, workflowPin, true) || !p.pins.currentWithSelectedWorkflowV1(ctx, p.held, p.taskPin, p) {
		return ErrRunExperiencePreviewV1
	}
	tpath, wpath := scope.databasePath(p.actual.WorkspaceHash), workflowDBPath(scope.StateDir, p.actual.WorkspaceHash)
	row, assignments, e := tasksqlite.ReadColdTask(ctx, tpath, p.actual.ID)
	if e != nil || len(assignments) != 0 || !reflect.DeepEqual(row, p.actual) {
		return ErrRunExperiencePreviewV1
	}
	freshSource, e := verifiedProcedureSelectedSourceAnchorV1(ctx, p.selection, p.pins, p.workflowPin)
	if e != nil || !reflect.DeepEqual(freshSource, p.source) {
		return ErrRunExperiencePreviewV1
	}
	if e = workflowsqlite.RequireColdSelectedVerifiedProcedureSourceV1(ctx, wpath, p.workflowPin, p.actual.WorkspaceHash, p.source, p.selected, p.definitionJSON, p.material); e != nil {
		return ErrRunExperiencePreviewV1
	}
	if !p.pins.currentWithSelectedWorkflowV1(ctx, p.held, p.taskPin, p) || !time.Now().UTC().Before(p.expires) {
		return ErrRunExperiencePreviewV1
	}
	return nil
}

// Construct only while the exact original captured open descriptors and
// held lease remain live, after independently observed original Task CAS and
// exact selected append. A failed attempt burns this original pin set.
func newVerifiedProcedureSelectedSourceV1(ctx context.Context, c *verifiedProcedurePreparedSelectionV1, pins *verifiedProcedureSourcePinsV1, held *lock.Lock, actual task.Task, postTask, postWorkflow os.FileInfo, created workflow.Event, definitionJSON, material []byte) (*verifiedProcedureSelectedSourceV1, error) {
	fail := func() (*verifiedProcedureSelectedSourceV1, error) { return nil, ErrRunExperiencePreviewV1 }
	if ctx == nil || ctx.Err() != nil || c == nil || c.self != c || !c.used.Load() || pins == nil || pins.selection != c || !pins.selectedUsed.CompareAndSwap(false, true) || held == nil || held.RequireExistingPinned(pins.lockPath, pins.lockPin) != nil || postTask == nil || postWorkflow == nil || actual.WorkflowBinding == nil || actual.WorkflowBinding.VerifiedProcedureAssist == nil {
		return fail()
	}
	var payload workflow.RunCreatedPayload
	if json.Unmarshal(created.Payload, &payload) != nil || payload.VerifiedProcedureAssistIntent == nil {
		return fail()
	}
	digest, e := workflow.VerifiedProcedureAssistWorkflowMarkerDigestV1(*payload.VerifiedProcedureAssistIntent)
	if e != nil {
		return fail()
	}
	source, e := verifiedProcedureSelectedSourceAnchorV1(ctx, c, pins, postWorkflow)
	if e != nil {
		return fail()
	}
	created.Payload = append([]byte(nil), created.Payload...)
	p := &verifiedProcedureSelectedSourceV1{selection: c, pins: pins, held: held, actual: actual, taskPin: postTask, workflowPin: postWorkflow, source: source, selected: workflowsqlite.VerifiedProcedureSelectedCreatedAnchorV1{WorkflowID: created.WorkflowID, CreatedEventID: created.EventID, Head: workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: created.EventHash}, MarkerDigest: digest}, event: created, definitionJSON: append([]byte(nil), definitionJSON...), material: append([]byte(nil), material...), expires: actual.WorkflowBinding.VerifiedProcedureAssist.ExpiresAt}
	p.self = p
	pins.selectedOwner.Store(p)
	if e = p.require(ctx, c.scope, c.source, postWorkflow); e != nil {
		return fail()
	}
	return p, nil
}

func verifiedProcedureWorkflowObservationV1(ctx context.Context, scope TaskScope, hash string, id workflow.ID, pin os.FileInfo, c *verifiedProcedurePreparedSelectionV1, held *lock.Lock, selected *verifiedProcedureSelectedSourceV1) bool {
	if selected == nil {
		return requireColdPreparedWorkflowAbsentV1(ctx, workflowDBPath(scope.StateDir, hash), pin, hash, id)
	}
	return selected.selection == c && selected.held == held && selected.selected.WorkflowID == id && selected.require(ctx, scope, c.source, pin) == nil
}
