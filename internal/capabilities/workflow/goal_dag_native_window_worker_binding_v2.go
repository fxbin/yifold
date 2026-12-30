package workflow

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const nativeWindowWorkerBindingFieldV2 = "native_window_worker_binding_v2"

// GoalDAGNativeWindowWorkerBindingV2 records the exact supplied attached
// child facts beside the original Created1 marker. The attachment digests
// are facts supplied by a future independently observing App, not permission.
type GoalDAGNativeWindowWorkerBindingV2 struct {
	Version                      int       `json:"version"`
	CreatedEventID               string    `json:"created_event_id"`
	CreatedEventHash             string    `json:"created_event_hash"`
	CreatedAt                    time.Time `json:"created_at"`
	WindowMarkerDigest           string    `json:"window_marker_digest"`
	ChildTaskID                  string    `json:"child_task_id"`
	WorkspaceHash                string    `json:"workspace_hash"`
	ChildPhysicalScopeDigest     string    `json:"child_physical_scope_digest"`
	ReviewedPlanDigest           string    `json:"reviewed_plan_digest"`
	PreparedRevision             uint64    `json:"prepared_revision"`
	PreparedTaskDigest           string    `json:"prepared_task_digest"`
	PreparedBindingDigest        string    `json:"prepared_binding_digest"`
	AttachedRevision             uint64    `json:"attached_revision"`
	AttachedTaskDigest           string    `json:"attached_task_digest"`
	AttachedBindingDigest        string    `json:"attached_binding_digest"`
	AttachedAt                   time.Time `json:"attached_at"`
	ParentRevision               uint64    `json:"parent_revision"`
	ParentSequence               uint64    `json:"parent_sequence"`
	ParentHead                   string    `json:"parent_head"`
	ParentMandateDigest          string    `json:"parent_mandate_digest"`
	ClaimSequence                uint64    `json:"claim_sequence"`
	ClaimEventHash               string    `json:"claim_event_hash"`
	ClaimDigest                  string    `json:"claim_digest"`
	WindowSelectionDigest        string    `json:"window_selection_digest"`
	WindowSelectionEventHash     string    `json:"window_selection_event_hash"`
	ChildPreparedSelectionDigest string    `json:"child_prepared_selection_digest"`
	RosterDigest                 string    `json:"roster_digest"`
	ScopeBindDigest              string    `json:"scope_bind_digest"`
	ScopeBindEventHash           string    `json:"scope_bind_event_hash"`
	GrantDigest                  string    `json:"grant_digest"`
	ScopePinDigest               string    `json:"scope_pin_digest"`
	WorkerCoordinateDigest       string    `json:"worker_coordinate_digest"`
	ReviewerCoordinateDigest     string    `json:"reviewer_coordinate_digest"`
	WorkerRunID                  string    `json:"worker_run_id"`
	WorkerCreationEventID        string    `json:"worker_creation_event_id"`
	WorkerSessionID              string    `json:"worker_session_id"`
	WorkerConfigFingerprint      string    `json:"worker_config_fingerprint"`
	Digest                       string    `json:"digest"`
}

func (w GoalDAGNativeWindowWorkerBindingV2) ExpectedDigestV2() (string, error) {
	w.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-worker-binding.v2", w)
}

// NewGoalDAGNativeWindowWorkerBindingV2 derives all shared facts from the
// verified original Created1. It does not authenticate the supplied actual
// attached Task digests; the owning App must verify those independently.
func NewGoalDAGNativeWindowWorkerBindingV2(created Event, attachedTaskDigest, attachedBindingDigest string) (GoalDAGNativeWindowWorkerBindingV2, error) {
	if err := VerifyChain([]Event{created}); err != nil {
		return GoalDAGNativeWindowWorkerBindingV2{}, err
	}
	return deriveNativeWindowWorkerBindingV2(created, attachedTaskDigest, attachedBindingDigest)
}

func deriveNativeWindowWorkerBindingV2(created Event, td, bd string) (GoalDAGNativeWindowWorkerBindingV2, error) {
	var p RunCreatedPayload
	if created.Type != EventRunCreated || created.Seq != 1 || created.SchemaVersion != GoalDAGClaimIntentEventSchemaV1 || !builderParallelEventID.MatchString(created.EventID) ||
		json.Unmarshal(created.Payload, &p) != nil || p.GoalDAGClaimIntent == nil || p.GoalDAGClaimIntent.SelectedMode != GoalDAGNativeWindowScopedModeV2 ||
		!validGoalDAGClaimIntentV1(created.WorkflowID, created.WorkspaceHash, p) || !p.GoalDAGClaimIntent.nativeWindowAtV2(created.OccurredAt) ||
		!contract.ValidEvidenceDigest("sha256:"+created.EventHash) || !contract.ValidEvidenceDigest(td) || !contract.ValidEvidenceDigest(bd) || td == bd {
		return GoalDAGNativeWindowWorkerBindingV2{}, ErrConflict
	}
	m := p.GoalDAGClaimIntent
	if td == m.PreparedTaskDigest || bd == m.BindingDigest {
		return GoalDAGNativeWindowWorkerBindingV2{}, ErrConflict
	}
	w := GoalDAGNativeWindowWorkerBindingV2{Version: 2, CreatedEventID: created.EventID, CreatedEventHash: created.EventHash, CreatedAt: created.OccurredAt, WindowMarkerDigest: m.WindowMarkerDigest,
		ChildTaskID: m.ChildTaskID, WorkspaceHash: created.WorkspaceHash, ChildPhysicalScopeDigest: m.ChildPhysicalScopeDigest, ReviewedPlanDigest: m.ReviewedPlanDigest,
		PreparedRevision: m.PreparedRevision, PreparedTaskDigest: m.PreparedTaskDigest, PreparedBindingDigest: m.BindingDigest,
		AttachedRevision: m.PreparedRevision + 1, AttachedTaskDigest: td, AttachedBindingDigest: bd, AttachedAt: created.OccurredAt,
		ParentRevision: m.ObservedParentRevision, ParentSequence: m.ObservedParentSequence, ParentHead: m.ObservedParentHead, ParentMandateDigest: m.ParentMandateDigest,
		ClaimSequence: m.ClaimSequence, ClaimEventHash: m.ClaimEventHash, ClaimDigest: m.ClaimDigest, WindowSelectionDigest: m.WindowSelectionDigest, WindowSelectionEventHash: m.WindowSelectionEventHash,
		ChildPreparedSelectionDigest: m.SelectionDigest, RosterDigest: m.RosterDigest, ScopeBindDigest: m.WindowScopeBindDigest, ScopeBindEventHash: m.WindowScopeBindEventHash, GrantDigest: m.ScopedGrantDigest, ScopePinDigest: m.ScopedPermissionPinDigest,
		WorkerCoordinateDigest: m.NativeCoordinateDigest, ReviewerCoordinateDigest: m.ReviewerCoordinateDigest, WorkerRunID: m.WorkerRunID, WorkerCreationEventID: m.WorkerCreationEventID, WorkerSessionID: p.SessionID, WorkerConfigFingerprint: m.WorkerConfigFingerprint}
	var e error
	w.Digest, e = w.ExpectedDigestV2()
	return w, e
}

func nativeWindowWorkerBindingPresentV2(raw []byte) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return false
	}
	_, ok := fields[nativeWindowWorkerBindingFieldV2]
	return ok
}

func nativeWindowWorkerBindingEventVersionV2(d EventDraft, seq uint64, prev string) (uint32, error) {
	if seq != 2 || d.Type != EventStepStarted || !validGoalDAGClaimWorkflowIDV1(d.WorkflowID) ||
		!contract.ValidEvidenceDigest(d.WorkspaceHash) || !contract.ValidEvidenceDigest("sha256:"+prev) || len(d.Payload) > MaxGoalDAGClaimIntentPayloadBytesV1 {
		return 0, ErrConflict
	}
	norm, e := canonicaljson.NormalizeObjectMembers(d.Payload)
	var p StepStartedPayload
	if e != nil || json.Unmarshal(norm, &p) != nil || p.NativeWindowWorkerBindingV2 == nil {
		return 0, ErrConflict
	}
	typed, e := canonicaljson.Marshal(p)
	if e != nil || !bytes.Equal(norm, typed) {
		return 0, ErrConflict
	}
	w := p.NativeWindowWorkerBindingV2
	digest, e := w.ExpectedDigestV2()
	if e != nil || w.Version != 2 || w.Digest != digest || w.WorkspaceHash != d.WorkspaceHash || w.CreatedEventHash != prev ||
		GoalDAGClaimWorkflowIDV1(w.ClaimDigest) != d.WorkflowID || p.StepID != "worker" || p.Attempt != 1 || p.RunID != w.WorkerRunID || p.CreationEventID != w.WorkerCreationEventID || p.ConfigFingerprint != w.WorkerConfigFingerprint ||
		p.Input != (StepIO{}) || p.AuthorizationSource != "" || len(p.Dependencies) != 0 {
		return 0, ErrConflict
	}
	return SchemaVersion, nil
}

// Called after both events' raw schema, payload and hash checks. Ordinary
// historical chains have no marker; Window seq2 requires the exact typed pair.
func validateNativeWindowWorkerBoundPairV2(created, event Event) error {
	has := nativeWindowWorkerBindingPresentV2(event.Payload)
	if created.SchemaVersion != GoalDAGClaimIntentEventSchemaV1 {
		if has {
			return ErrConflict
		}
		return nil
	}
	var p RunCreatedPayload
	if json.Unmarshal(created.Payload, &p) != nil {
		return ErrConflict
	}
	isWindow := p.GoalDAGClaimIntent != nil && p.GoalDAGClaimIntent.SelectedMode == GoalDAGNativeWindowScopedModeV2
	if !isWindow && !has {
		return nil
	}
	if !isWindow || !has || event.Type != EventStepStarted || event.WorkflowID != created.WorkflowID || event.WorkspaceHash != created.WorkspaceHash || event.OccurredAt.Before(created.OccurredAt) || !p.GoalDAGClaimIntent.nativeWindowAtV2(event.OccurredAt) {
		return ErrConflict
	}
	var started StepStartedPayload
	if json.Unmarshal(event.Payload, &started) != nil || started.NativeWindowWorkerBindingV2 == nil {
		return ErrConflict
	}
	w := started.NativeWindowWorkerBindingV2
	expected, e := deriveNativeWindowWorkerBindingV2(created, w.AttachedTaskDigest, w.AttachedBindingDigest)
	if e != nil || *w != expected {
		return ErrConflict
	}
	return nil
}
