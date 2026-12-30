//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Factual boundary only. The Task stays reserved, no attachment or target
// Run is produced. A consumed or unconfirmed attempt cannot be replayed.
type verifiedProcedureAssistCreatedOutcomeV1 struct {
	Selection                                                        verifiedProcedureAssistSelectionOutcomeV1
	WorkflowLockAttempted, WorkflowLockCreated, WorkflowLockAcquired bool
	MaterialAttempted, MaterialConfirmed                             bool
	MaterialRef                                                      contract.Ref
	WorkflowAttempted, WorkflowCreated, SourceReadbackConfirmed      bool
	Created                                                          workflow.Event
}

// Private same invocation selected create request. The original workflow-lock
// directory is held open prior to review, but no lease crosses human review.
type verifiedProcedureAssistCreateRequestV1 struct {
	self                        *verifiedProcedureAssistCreateRequestV1
	selection                   *verifiedProcedurePreparedSelectionV1
	outcome                     verifiedProcedureAssistCreatedOutcomeV1
	workflowID                  workflow.ID
	dirPath, lockPath, lockName string
	dirPin, lockPin             os.FileInfo
	root                        *os.Root
	wfLease                     *lock.Lock
}

func (r *verifiedProcedureAssistCreateRequestV1) rootCurrent() bool {
	if r == nil || r.self != r || r.selection == nil || r.root == nil {
		return false
	}
	info, e := projectVerificationPairPrivateDir(r.dirPath)
	fd, fe := r.root.Stat(".")
	return e == nil && fe == nil && verifiedProcedureSourceSameV1(r.dirPin, info, false) && verifiedProcedureSourceSameV1(r.dirPin, fd, false)
}
func (r *verifiedProcedureAssistCreateRequestV1) captureRoot(c *verifiedProcedurePreparedSelectionV1, pins *verifiedProcedureSourcePinsV1, held *lock.Lock, id workflow.ID) error {
	if r == nil || r.self != r || r.selection != c || r.root != nil || pins == nil || pins.selection != c || held == nil || held.RequireExistingPinned(pins.lockPath, pins.lockPin) != nil {
		return ErrRunExperiencePreviewV1
	}
	path := workflowInstanceLockPath(c.scope.StateDir, c.source.Scope.WorkspaceHash, id)
	dir := filepath.Dir(path)
	prior, ok := pins.objects[filepath.Dir(dir)]
	if !ok || prior.kind != "dir" || !verifiedProcedureMaterialDirCurrentV1(filepath.Dir(dir), prior.info, nil) {
		return ErrRunExperiencePreviewV1
	}
	info, e := projectVerificationPairPrivateDir(dir)
	if e != nil {
		return ErrRunExperiencePreviewV1
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return ErrRunExperiencePreviewV1
	}
	r.workflowID = id
	r.dirPath = dir
	r.lockPath = path
	r.lockName = filepath.Base(path)
	r.dirPin = info
	r.root = root
	if !r.rootCurrent() {
		return ErrRunExperiencePreviewV1
	}
	return nil
}
func (r *verifiedProcedureAssistCreateRequestV1) close() error {
	if r != nil && r.root != nil {
		return r.root.Close()
	}
	return nil
}
func (r *verifiedProcedureAssistCreateRequestV1) acquireWorkflow(ctx context.Context, deadline time.Time) (*lock.Lock, error) {
	fail := func() (*lock.Lock, error) { return nil, ErrRunExperiencePreviewV1 }
	if ctx == nil || ctx.Err() != nil || !r.rootCurrent() || r.wfLease != nil || !time.Now().UTC().Before(deadline) {
		return fail()
	}
	info, e := r.root.Lstat(r.lockName)
	if errors.Is(e, os.ErrNotExist) {
		r.outcome.WorkflowLockAttempted = true
		f, openErr := r.root.OpenFile(r.lockName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if openErr != nil {
			return fail()
		}
		original, ie := f.Stat()
		se, ce := f.Sync(), f.Close()
		if ie != nil || se != nil || ce != nil || !verifiedProcedureMaterialFileInfoV1(original, 1) || original.Size() != 0 || syncAssistantProbeDir(r.root) != nil {
			return fail()
		}
		info, e = r.root.Lstat(r.lockName)
		if e != nil || !verifiedProcedureSourceSameV1(original, info, true) {
			return fail()
		}
		r.outcome.WorkflowLockCreated = true
	}
	if e != nil || !verifiedProcedureMaterialFileInfoV1(info, 1) || info.Size() != 0 || !r.rootCurrent() {
		return fail()
	}
	lease, e := lock.AcquireExistingPinned(r.lockPath, info)
	if e != nil {
		return nil, e
	}
	r.lockPin = info
	r.wfLease = lease
	if !r.workflowCurrent(ctx, deadline) {
		_ = lease.Release()
		return fail()
	}
	r.outcome.WorkflowLockAcquired = true
	return lease, nil
}
func (r *verifiedProcedureAssistCreateRequestV1) workflowCurrent(ctx context.Context, deadline time.Time) bool {
	return ctx != nil && ctx.Err() == nil && r.rootCurrent() && r.wfLease != nil && r.wfLease.RequireExistingPinned(r.lockPath, r.lockPin) == nil && time.Now().UTC().Before(deadline)
}

// Private actual same-invocation create route. No public constructor/CLI,
// target Run, Provider, acceptance or cold recovery permit.
func (service Service) reserveAndCreateVerifiedProcedureAssistV1(ctx context.Context, c *verifiedProcedurePreparedSelectionV1, review verifiedProcedureAssistReviewV1) (out verifiedProcedureAssistCreatedOutcomeV1, err error) {
	r := &verifiedProcedureAssistCreateRequestV1{selection: c}
	r.self = r
	defer func() {
		if releaseErr := r.close(); releaseErr != nil {
			out.SourceReadbackConfirmed = false
			out.Selection.Reserved = false
			out.Selection.SourcePinDigest = ""
			out.Selection.Task = task.Task{}
			err = errors.Join(err, ErrRunExperiencePreviewV1, releaseErr)
		}
	}()
	selected, e := service.reserveVerifiedProcedureAssistWithCreateV1(ctx, c, review, r)
	out = r.outcome
	out.Selection = selected
	return out, e
}

// The explicit create path requires existing private original storage; no chmod.
func verifiedProcedureCreateWorkflowPrivateV1(path string, expected os.FileInfo) bool {
	if !verifiedProcedureMaterialFileInfoV1(expected, 1) || expected.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return false
	}
	dir, e := projectVerificationPairPrivateDir(filepath.Dir(path))
	if e != nil || dir.Mode().Perm() != 0700 || dir.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || !experienceFileUnchangedV1(path, expected) {
		return false
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(path + suffix); !os.IsNotExist(e) {
			return false
		}
	}
	return true
}
func verifiedProcedureCreateDefinitionBytesV1(c *verifiedProcedurePreparedSelectionV1, pins *verifiedProcedureSourcePinsV1, actual task.Task) ([]byte, error) {
	fail := func() ([]byte, error) { return nil, ErrRunExperiencePreviewV1 }
	if actual.WorkflowBinding == nil || actual.WorkflowBinding.DefinitionArtifact != c.definition.Artifact {
		return fail()
	}
	ref := c.definition.Artifact
	if ref.Bytes < 1 || ref.Bytes > workflow.MaxDefinitionArtifactBytes {
		return fail()
	}
	path, e := experienceWorkflowRefPathV1(manifestArtifactRoot(c.scope.StateDir, actual.WorkspaceHash), ref.SHA256)
	if e != nil {
		return fail()
	}
	original, ok := pins.objects[path]
	if !ok || original.kind != "artifact" || original.fd == nil || original.info.Size() != ref.Bytes || !experienceArtifactHashV1(path, original.info) {
		return fail()
	}
	opened, e := original.fd.Stat()
	if e != nil || !verifiedProcedureSourceSameV1(original.info, opened, true) {
		return fail()
	}
	raw := make([]byte, int(ref.Bytes))
	n, e := original.fd.ReadAt(raw, 0)
	if e != nil || n != len(raw) || !experienceArtifactHashV1(path, original.info) {
		return fail()
	}
	after, e := original.fd.Stat()
	if e != nil || !verifiedProcedureSourceSameV1(original.info, after, true) {
		return fail()
	}
	return raw, nil
}
func verifiedProcedureCreateDraftV1(c *verifiedProcedurePreparedSelectionV1, pins *verifiedProcedureSourcePinsV1, actual task.Task, reviewed verifiedProcedurePreparedReceiptV1, material *verifiedProcedureAssistMaterialV1, body []byte) (workflow.EventDraft, error) {
	var zero workflow.EventDraft
	if actual.WorkflowBinding == nil || actual.WorkflowBinding.VerifiedProcedureAssist == nil || actual.ValidateSchema() != nil || material == nil {
		return zero, ErrRunExperiencePreviewV1
	}
	b := actual.WorkflowBinding
	i := b.VerifiedProcedureAssist
	var def WorkflowDefinition
	if json.Unmarshal(body, &def) != nil || len(def.Nodes) != 4 || def.Validate() != nil {
		return zero, ErrRunExperiencePreviewV1
	}
	cfg, e := workflowConfiguredNode(c.scope.Config, &def, def.Nodes[0])
	if e != nil || !cfg.Tools.FileEditOnly || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "deny" {
		return zero, ErrRunExperiencePreviewV1
	}
	ad, bd, e := verifiedProcedureReservedDigestsV1(actual)
	if e != nil {
		return zero, e
	}
	digest, e := i.Digest()
	if e != nil {
		return zero, e
	}
	m := &workflow.VerifiedProcedureAssistIntentV1{Version: 1, ApprovalMode: workflow.VerifiedProcedureAssistManualAskV1, TaskID: string(actual.ID), OriginalRevision: reviewed.OriginalRevision, PreparedRevision: reviewed.PreparedRevision, ReservedRevision: actual.Revision, PreparedReviewDigest: reviewed.Digest, SelectionIntentDigest: digest, ReservedTaskDigest: ad, ReservedBindingDigest: bd, SourcePinDigest: pins.digest, ScopeDigest: i.ScopeDigest, ReviewedPlanDigest: b.ReviewedPlanDigest, AcceptanceDigest: actual.Definition.AcceptanceDigest, MaterialRef: material.ref, SelectedAt: i.SelectedAt, ExpiresAt: i.ExpiresAt, MaxModelRequests: b.MaxModelRequests, WorkerRunID: string(domain.NewRunID()), WorkerCreationEventID: domain.NewID("evt"), WorkerConfigFingerprint: cfg.Fingerprint()}
	ref := c.definition
	steps := workflowStepSpecs(def)
	p := workflow.RunCreatedPayload{Steps: steps, PlanSHA256: workflow.GoalDAGClaimPlanSHA256V1(steps, ref.Artifact.SHA256, b.ConfigFingerprint), ConfigFingerprint: b.ConfigFingerprint, AuthorizationSource: workflow.TaskWorkflowAuthorization, Definition: &ref, SessionID: domain.NewID("session"), TaskID: string(actual.ID), VerifiedProcedureAssistIntent: m}
	payload, e := contract.EncodeRedactedJSON(p)
	if e != nil {
		return zero, e
	}
	draft := workflow.EventDraft{WorkflowID: workflow.ID(b.WorkflowID), WorkspaceHash: actual.WorkspaceHash, Type: workflow.EventRunCreated, Payload: payload, OccurredAt: time.Now().UTC()}
	// Validate shape with a synthetic unpersisted event. Actual EventID is
	// allocated by the dedicated SQLite creation call only.
	check, e := workflow.NewEvent(draft, 1, workflow.GenesisHash)
	if e != nil || workflow.ValidateVerifiedProcedureAssistDefinitionV1(check, body) != nil || workflow.ValidateVerifiedProcedureAssistMaterialV1(check, material.raw) != nil {
		return zero, ErrRunExperiencePreviewV1
	}
	return draft, nil
}
func verifiedProcedureCreateBirthAbsentV1(ctx context.Context, c *verifiedProcedurePreparedSelectionV1, pins *verifiedProcedureSourcePinsV1, payload workflow.RunCreatedPayload) error {
	if payload.VerifiedProcedureAssistIntent == nil {
		return ErrRunExperiencePreviewV1
	}
	hash := c.source.Scope.WorkspaceHash
	path := filepath.Join(filepath.Dir(c.scope.databasePath(hash)), "runs.db")
	original, ok := pins.objects[path]
	if !ok || original.kind != "db" || !experienceFileUnchangedV1(path, original.info) {
		return ErrRunExperiencePreviewV1
	}
	m := payload.VerifiedProcedureAssistIntent
	if e := journalsqlite.RequireColdVerifiedProcedureBirthAbsenceV1(ctx, path, original.info, hash, domain.RunID(m.WorkerRunID), m.WorkerCreationEventID); e != nil || !experienceFileUnchangedV1(path, original.info) {
		return ErrRunExperiencePreviewV1
	}
	return nil
}
func (service Service) createVerifiedProcedureAssistHeldV1(ctx context.Context, r *verifiedProcedureAssistCreateRequestV1, c *verifiedProcedurePreparedSelectionV1, pins *verifiedProcedureSourcePinsV1, held *lock.Lock, actual task.Task, postTask, priorWorkflow os.FileInfo, reviewed verifiedProcedurePreparedReceiptV1, material string) error {
	fail := func(e error) error { return errors.Join(ErrRunExperiencePreviewV1, e) }
	if r == nil || r.self != r || r.selection != c || r.workflowID != reviewed.WorkflowID || actual.WorkflowBinding == nil || actual.WorkflowBinding.VerifiedProcedureAssist == nil || pins == nil || pins.selection != c {
		return fail(nil)
	}
	i := actual.WorkflowBinding.VerifiedProcedureAssist
	current := func() bool {
		return r.workflowCurrent(ctx, i.ExpiresAt) && held.RequireExistingPinned(pins.lockPath, pins.lockPin) == nil && pins.current(ctx, held, postTask)
	}
	if !current() {
		return fail(nil)
	}
	r.outcome.MaterialAttempted = true
	artifact, e := service.publishVerifiedProcedureAssistMaterialV1(ctx, c, pins, held, actual, postTask, reviewed, []byte(material))
	if e != nil || artifact == nil || !artifact.physicalCurrent(ctx, held) {
		return fail(e)
	}
	r.outcome.MaterialConfirmed = true
	r.outcome.MaterialRef = artifact.ref
	raw, e := verifiedProcedureCreateDefinitionBytesV1(c, pins, actual)
	if e != nil {
		return fail(e)
	}
	wpath := workflowDBPath(c.scope.StateDir, actual.WorkspaceHash)
	if !experienceFileUnchangedV1(wpath, priorWorkflow) {
		return fail(nil)
	}
	anchor, e := verifiedProcedureSelectedSourceAnchorV1(ctx, c, pins, priorWorkflow)
	if e != nil {
		return fail(e)
	}
	draft, e := verifiedProcedureCreateDraftV1(c, pins, actual, reviewed, artifact, raw)
	if e != nil {
		return fail(e)
	}
	var payload workflow.RunCreatedPayload
	if json.Unmarshal(draft.Payload, &payload) != nil || verifiedProcedureCreateBirthAbsentV1(ctx, c, pins, payload) != nil || !current() || !artifact.sourceCurrent(ctx, service) || !artifact.physicalCurrent(ctx, held) {
		return fail(nil)
	}
	r.outcome.WorkflowAttempted = true
	created, e := workflowsqlite.AppendVerifiedProcedureAssistCreatedV1(ctx, wpath, priorWorkflow, draft, anchor, raw, artifact.raw)
	r.outcome.Created = created
	if e != nil {
		return fail(e)
	}
	r.outcome.WorkflowCreated = true
	postWorkflow, e := experienceColdFileV1(wpath)
	if e != nil || !verifiedProcedureSourceSameV1(priorWorkflow, postWorkflow, false) || !r.workflowCurrent(ctx, i.ExpiresAt) || !artifact.physicalCurrent(ctx, held) {
		return fail(e)
	}
	owner, e := newVerifiedProcedureSelectedSourceV1(ctx, c, pins, held, actual, postTask, postWorkflow, created, raw, artifact.raw)
	if e != nil {
		return fail(e)
	}
	proof, readback, e := service.readVerifiedProcedurePreparedHeldWithSelectedV1(ctx, c, held, &actual, nil, owner)
	if e != nil || proof != reviewed || !bytes.Equal([]byte(readback), artifact.raw) || !artifact.physicalCurrent(ctx, held) || !r.workflowCurrent(ctx, i.ExpiresAt) || verifiedProcedureCreateBirthAbsentV1(ctx, c, pins, payload) != nil {
		return fail(e)
	}
	row, assignments, e := tasksqlite.ReadColdTask(ctx, c.scope.databasePath(actual.WorkspaceHash), actual.ID)
	if e != nil || len(assignments) != 0 || !reflect.DeepEqual(row, actual) || owner.require(ctx, c.scope, c.source, postWorkflow) != nil || !artifact.physicalCurrent(ctx, held) || !r.workflowCurrent(ctx, i.ExpiresAt) {
		return fail(e)
	}
	r.outcome.SourceReadbackConfirmed = true
	return nil
}
