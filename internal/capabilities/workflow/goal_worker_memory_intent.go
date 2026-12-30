// [INPUT]: 普通审阅 Goal 子任务 Workflow 的原始创建事件及有限历史参考意图。
// [OUTPUT]: 独立 schema8 创建锚的精确形状、身份和事件版本核验。
// [POS]: 保留普通 schema1 和其它专属世代；本层不证明材料正文、实际模型发送或执行授权。
package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

// GoalWorkerMemoryIntentEventSchemaV1 is reserved solely for the initial ordinary
// workflow creation carrying an exact goal_worker_memory_intent_v1 marker.
// The rest of the ordinary workflow event chain keeps SchemaVersion = 1.
const GoalWorkerMemoryIntentEventSchemaV1 uint32 = 8

// MaxGoalWorkerMemoryIntentPayloadBytes bounds the new small metadata creation event.
const MaxGoalWorkerMemoryIntentPayloadBytes = 16 * 1024

// GoalWorkerMemoryIntentV1 commits the reviewed reference at workflow creation,
// before the owning task can attach. It contains no historical material or credential.
type GoalWorkerMemoryIntentV1 struct {
	PreparedRevision   uint64 `json:"prepared_revision"`
	GoalSequenceDigest string `json:"goal_sequence_digest"`
	ReferenceDigest    string `json:"reference_digest"`
	MaterialSHA256     string `json:"material_sha256"`
	MaterialBytes      int64  `json:"material_bytes"`
}

const goalWorkerMemoryIntentFieldV1 = "goal_worker_memory_intent_v1"

var goalMemoryTaskID = regexp.MustCompile(`^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var goalMemorySessionID = regexp.MustCompile(`^session_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var goalMemoryOrdinaryWorkflowID = regexp.MustCompile(`^wf_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

func goalMemoryWorkflowIDOK(id ID) bool {
	const limitedPrefix = "wf_reviewed_limit_"
	s := string(id)
	return goalMemoryOrdinaryWorkflowID.MatchString(s) ||
		(strings.HasPrefix(s, limitedPrefix) && contract.ValidEvidenceDigest("sha256:"+strings.TrimPrefix(s, limitedPrefix)))
}

// goalWorkerMemoryIntentVersion detects the new reserved marker in all ordinary
// event types, including null/case aliases that JSON struct decoding might ignore.
// Only the new marked path requires exact typed JSON; old unmarked bytes retain
// their existing payload and compatibility contract.
func goalWorkerMemoryIntentVersion(draft EventDraft, seq uint64, prevHash string) (uint32, error) {
	bad := errors.New("invalid goal worker memory intent creation")
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(draft.Payload, &fields); err != nil {
		return 0, err
	}
	hasMarker := false
	for name := range fields {
		if strings.EqualFold(name, goalWorkerMemoryIntentFieldV1) {
			if name != goalWorkerMemoryIntentFieldV1 {
				return 0, bad
			}
			hasMarker = true
		}
	}
	if !hasMarker {
		return SchemaVersion, nil
	}
	if draft.Type != EventRunCreated || seq != 1 || prevHash != GenesisHash ||
		len(draft.Payload) > MaxGoalWorkerMemoryIntentPayloadBytes || !utf8.Valid(draft.Payload) ||
		!goalMemoryWorkflowIDOK(draft.WorkflowID) || !contract.ValidEvidenceDigest(draft.WorkspaceHash) {
		return 0, bad
	}
	normalized, err := canonicaljson.NormalizeObjectMembers(draft.Payload)
	var created RunCreatedPayload
	if err != nil || json.Unmarshal(normalized, &created) != nil || created.GoalWorkerMemoryIntent == nil {
		return 0, bad
	}
	typed, err := canonicaljson.Marshal(created)
	if err != nil || !bytes.Equal(normalized, typed) {
		return 0, bad
	}
	mark := created.GoalWorkerMemoryIntent
	if mark.PreparedRevision < 2 || mark.PreparedRevision > 1<<53-1 ||
		!contract.ValidEvidenceDigest(mark.GoalSequenceDigest) || !contract.ValidEvidenceDigest(mark.ReferenceDigest) ||
		!contract.ValidEvidenceDigest(mark.MaterialSHA256) || mark.MaterialBytes <= 0 ||
		mark.MaterialBytes > MaxGoalWorkerMemoryIntentPayloadBytes ||
		created.AuthorizationSource != TaskWorkflowAuthorization || !goalMemoryTaskID.MatchString(created.TaskID) ||
		!validDefinitionID(created.TaskID) || !goalMemorySessionID.MatchString(created.SessionID) ||
		!validDefinitionID(created.SessionID) || created.HostLaunch != nil || created.Task != (StepIO{}) ||
		created.Definition == nil || created.Definition.Validate() != nil ||
		created.Definition.ID != DefinitionID("wfl_task_plan_"+created.TaskID) ||
		!contract.ValidEvidenceDigest(created.Definition.Artifact.SHA256) ||
		!contract.ValidEvidenceDigest(created.PlanSHA256) || !contract.ValidEvidenceDigest(created.ConfigFingerprint) {
		return 0, bad
	}
	ids := [...]string{"worker", "program", "review", "accept"}
	kinds := [...]string{StepKindExecute, StepKindVerify, StepKindReview, StepKindAccept}
	if len(created.Steps) != len(ids) {
		return 0, bad
	}
	for i, step := range created.Steps {
		if step.ID != ids[i] || step.Kind != kinds[i] || step.Index != i ||
			step.MaxAttempts != 1 || step.RetryFrom != "" {
			return 0, bad
		}
	}
	return GoalWorkerMemoryIntentEventSchemaV1, nil
}

// ValidateOrdinaryEventSchema distinguishes the new creation-only schema from
// ordinary legacy event rows. It does not project state or prove authorization.
func ValidateOrdinaryEventSchema(event Event) error {
	draft := EventDraft{WorkflowID: event.WorkflowID, WorkspaceHash: event.WorkspaceHash, Type: event.Type, Payload: event.Payload, OccurredAt: event.OccurredAt}
	version, err := ordinaryCreationIntentVersion(draft, event.Seq, event.PrevHash)
	if err != nil {
		return err
	}
	if IsOrdinaryCreationIntentSchema(version) {
		if event.SchemaVersion != version {
			if version == GoalWorkerMemoryIntentEventSchemaV1 {
				return errors.New("goal worker memory intent requires its creation event schema")
			}
			if version == VerifiedProcedureAssistIntentEventSchemaV1 {
				return errors.New("verified procedure assist intent requires schema13 creation")
			}
			return errors.New("manual skill start intent requires its creation event schema")
		}
		return nil
	}
	// Window worker evidence never uses legacy schema0.
	if event.SchemaVersion != SchemaVersion && nativeWindowWorkerBindingPresentV2(event.Payload) {
		return ErrConflict
	}
	// Preserve the prior acceptance of unmarked legacy rows at/below schema1.
	// The special parallel 2–7 and unknown later versions are not ordinary events.
	if event.SchemaVersion > SchemaVersion {
		return errors.New("unsupported ordinary workflow event schema")
	}
	return nil
}
