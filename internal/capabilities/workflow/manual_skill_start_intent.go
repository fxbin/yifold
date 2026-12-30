// [INPUT]: 普通有限审阅任务不可变创建事件及明确选择的一个本机技能摘要。
// [OUTPUT]: 单独 schema9 创建锚和规范身份核验。
// [POS]: 不读取技能正文、不授予权限、不扩展旧流程或已分离的专用世代。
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

// ManualSkillStartIntentEventSchemaV1 仅保留给显式普通有限审阅任务的第一次创建事件。
const ManualSkillStartIntentEventSchemaV1 uint32 = 9

// ManualSkillReferenceStartIntentEventSchemaV1 is a separate exact two-document creation.
const ManualSkillReferenceStartIntentEventSchemaV1 uint32 = 11

// MaxManualSkillStartIntentPayloadBytes 限制只承载摘要及身份的原创建锚。
const MaxManualSkillStartIntentPayloadBytes = 16 * 1024

// ManualSkillStartIntentV1 是既有单文档创建标记与独立双文档标记的共同内存投影。旧 schema9 严格禁止引用字段；新 schema11 只以独立 JSON 字段持久化选定的相对引用身份，不保存正文、主机路径或授权凭据。
type ManualSkillStartIntentV1 struct {
	PreparedRevision uint64 `json:"prepared_revision"`
	ReviewDigest     string `json:"review_digest"`
	Name             string `json:"name"`
	PackageDigest    string `json:"package_digest"`
	SkillSHA256      string `json:"skill_sha256"`
	ContentDigest    string `json:"content_digest"`
	SourceDigest     string `json:"source_digest"`
	ReferencePath    string `json:"reference_path,omitempty"`
	ReferenceSHA256  string `json:"reference_sha256,omitempty"`
	ReferenceBytes   int64  `json:"reference_bytes,omitempty"`
}

const manualSkillStartIntentFieldV1 = "manual_skill_start_intent_v1"
const manualSkillReferenceStartIntentFieldV1 = "manual_skill_reference_start_intent_v1"

var manualReferencePath = regexp.MustCompile(`^references/[a-z0-9][a-z0-9-]{0,63}\.md$`)

// HasReference distinguishes the in-memory common projection of the two
// separate serialized identities. Schema9 forbids these optional fields.
func (mark ManualSkillStartIntentV1) HasReference() bool {
	return mark.ReferencePath != "" || mark.ReferenceSHA256 != "" || mark.ReferenceBytes != 0
}
func (mark ManualSkillStartIntentV1) validReference() bool {
	return manualReferencePath.MatchString(mark.ReferencePath) && contract.ValidEvidenceDigest(mark.ReferenceSHA256) && mark.ReferenceBytes > 0 && mark.ReferenceBytes <= 64*1024
}

var manualSkillIntentName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ordinaryCreationIntentVersion 保留普通旧事件原有 decoding，并且只将互斥的精确
// 创建标记交给各自版本校验；别名、null、同时存在或重复字段不能降级为旧普通事件。
func ordinaryCreationIntentVersion(draft EventDraft, seq uint64, prevHash string) (uint32, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(draft.Payload, &fields); err != nil {
		return 0, err
	}
	goal, manual, reference, dag, assist, accept, windowWorker := false, false, false, false, false, false, false
	for name := range fields {
		switch {
		case strings.EqualFold(name, nativeWindowWorkerBindingFieldV2):
			if name != nativeWindowWorkerBindingFieldV2 {
				return 0, ErrConflict
			}
			windowWorker = true
		case strings.EqualFold(name, goalDAGAcceptanceGateFieldV1):
			if name != goalDAGAcceptanceGateFieldV1 {
				return 0, errors.New("invalid Goal DAG acceptance marker alias")
			}
			accept = true
		case strings.EqualFold(name, verifiedProcedureAssistIntentFieldV1):
			if name != verifiedProcedureAssistIntentFieldV1 {
				return 0, errors.New("invalid verified procedure assist creation")
			}
			assist = true
		case strings.EqualFold(name, goalDAGClaimIntentFieldV1):
			if name != goalDAGClaimIntentFieldV1 {
				return 0, errors.New("invalid Goal DAG claim creation")
			}
			dag = true
		case strings.EqualFold(name, goalWorkerMemoryIntentFieldV1):
			if name != goalWorkerMemoryIntentFieldV1 {
				return 0, errors.New("invalid goal worker memory intent creation")
			}
			goal = true
		case strings.EqualFold(name, manualSkillStartIntentFieldV1):
			if name != manualSkillStartIntentFieldV1 {
				return 0, errors.New("invalid manual skill intent creation")
			}
			manual = true
		case strings.EqualFold(name, manualSkillReferenceStartIntentFieldV1):
			if name != manualSkillReferenceStartIntentFieldV1 {
				return 0, errors.New("invalid manual reference skill intent creation")
			}
			reference = true
		}
	}
	if windowWorker {
		if accept || assist || dag || goal || manual || reference {
			return 0, ErrConflict
		}
		return nativeWindowWorkerBindingEventVersionV2(draft, seq, prevHash)
	}
	if accept {
		if assist || dag || goal || manual || reference {
			return 0, errors.New("Goal DAG acceptance marker cannot mix with creation intents")
		}
		return validateGoalDAGAcceptanceGateEventNamespaceV1(draft, seq, prevHash)
	}
	if assist && (dag || goal || manual || reference) || dag && (goal || manual || reference) || goal && (manual || reference) || manual && reference {
		return 0, errors.New("ordinary workflow creation intents are mutually exclusive")
	}
	if assist {
		return verifiedProcedureAssistIntentVersionV1(draft, seq, prevHash)
	}
	if dag {
		return goalDAGClaimIntentVersionV1(draft, seq, prevHash)
	}
	if IsGoalDAGClaimWorkflowIDV1(draft.WorkflowID) {
		if !validGoalDAGClaimWorkflowIDV1(draft.WorkflowID) || seq <= 1 || draft.Type == EventRunCreated || goal || manual || reference {
			return 0, errors.New("reserved Goal DAG Workflow requires exact schema12 creation")
		}
	}
	if goal {
		return goalWorkerMemoryIntentVersion(draft, seq, prevHash)
	}
	if manual {
		return manualSkillStartIntentVersion(draft, seq, prevHash, false)
	}
	if reference {
		return manualSkillStartIntentVersion(draft, seq, prevHash, true)
	}
	return SchemaVersion, nil
}

func manualSkillLimitedWorkflowID(id ID) bool {
	const prefix = "wf_reviewed_limit_"
	s := string(id)
	return strings.HasPrefix(s, prefix) && contract.ValidEvidenceDigest("sha256:"+strings.TrimPrefix(s, prefix))
}

func manualSkillStartIntentVersion(draft EventDraft, seq uint64, prevHash string, reference bool) (uint32, error) {
	bad := errors.New("invalid manual skill start intent creation")
	if draft.Type != EventRunCreated || seq != 1 || prevHash != GenesisHash ||
		len(draft.Payload) > MaxManualSkillStartIntentPayloadBytes || !utf8.Valid(draft.Payload) ||
		!manualSkillLimitedWorkflowID(draft.WorkflowID) || !contract.ValidEvidenceDigest(draft.WorkspaceHash) {
		return 0, bad
	}
	normalized, err := canonicaljson.NormalizeObjectMembers(draft.Payload)
	var created RunCreatedPayload
	if err != nil || json.Unmarshal(normalized, &created) != nil {
		return 0, bad
	}
	typed, err := canonicaljson.Marshal(created)
	if err != nil || !bytes.Equal(normalized, typed) {
		return 0, bad
	}
	mark := created.ManualSkillStartIntent
	if reference {
		if mark != nil || created.ManualSkillReferenceStartIntent == nil || !created.ManualSkillReferenceStartIntent.validReference() {
			return 0, bad
		}
		mark = created.ManualSkillReferenceStartIntent
	} else if mark == nil || mark.HasReference() || created.ManualSkillReferenceStartIntent != nil {
		return 0, bad
	}
	if mark.PreparedRevision < 2 || mark.PreparedRevision > 1<<53-1 ||
		len(mark.Name) > 64 || !manualSkillIntentName.MatchString(mark.Name) || string(contract.Redact([]byte(mark.Name))) != mark.Name ||
		!contract.ValidEvidenceDigest(mark.ReviewDigest) || !contract.ValidEvidenceDigest(mark.PackageDigest) ||
		!contract.ValidEvidenceDigest(mark.SkillSHA256) || !contract.ValidEvidenceDigest(mark.ContentDigest) ||
		!contract.ValidEvidenceDigest(mark.SourceDigest) ||
		created.AuthorizationSource != TaskWorkflowAuthorization || !goalMemoryTaskID.MatchString(created.TaskID) ||
		!validDefinitionID(created.TaskID) || !goalMemorySessionID.MatchString(created.SessionID) ||
		!validDefinitionID(created.SessionID) || created.HostLaunch != nil || created.GoalWorkerMemoryIntent != nil ||
		created.Task != (StepIO{}) || created.Definition == nil || created.Definition.Validate() != nil ||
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
	if reference {
		return ManualSkillReferenceStartIntentEventSchemaV1, nil
	}
	return ManualSkillStartIntentEventSchemaV1, nil
}

// IsOrdinaryCreationIntentSchema 只标识独立普通创建标记世代；专属保留世代不属于此集合。
func IsOrdinaryCreationIntentSchema(version uint32) bool {
	return version == GoalWorkerMemoryIntentEventSchemaV1 || version == ManualSkillStartIntentEventSchemaV1 || version == ManualSkillReferenceStartIntentEventSchemaV1 || version == GoalDAGClaimIntentEventSchemaV1 || version == VerifiedProcedureAssistIntentEventSchemaV1
}
