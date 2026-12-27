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

// MaxManualSkillStartIntentPayloadBytes 限制只承载摘要及身份的原创建锚。
const MaxManualSkillStartIntentPayloadBytes = 16 * 1024

// ManualSkillStartIntentV1 记录明确选择的原手工技能及冻结内容身份，不保存正文、路径或授权凭据。
type ManualSkillStartIntentV1 struct {
	PreparedRevision uint64 `json:"prepared_revision"`
	ReviewDigest     string `json:"review_digest"`
	Name             string `json:"name"`
	PackageDigest    string `json:"package_digest"`
	SkillSHA256      string `json:"skill_sha256"`
	ContentDigest    string `json:"content_digest"`
	SourceDigest     string `json:"source_digest"`
}

const manualSkillStartIntentFieldV1 = "manual_skill_start_intent_v1"

var manualSkillIntentName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ordinaryCreationIntentVersion 保留普通旧事件原有 decoding，并且只将两个互斥的精确
// 创建标记交给各自版本校验；别名、null、同时存在或重复字段不能降级为旧普通事件。
func ordinaryCreationIntentVersion(draft EventDraft, seq uint64, prevHash string) (uint32, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(draft.Payload, &fields); err != nil {
		return 0, err
	}
	goal, manual := false, false
	for name := range fields {
		switch {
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
		}
	}
	if goal && manual {
		return 0, errors.New("ordinary workflow creation intents are mutually exclusive")
	}
	if goal {
		return goalWorkerMemoryIntentVersion(draft, seq, prevHash)
	}
	if manual {
		return manualSkillStartIntentVersion(draft, seq, prevHash)
	}
	return SchemaVersion, nil
}

func manualSkillLimitedWorkflowID(id ID) bool {
	const prefix = "wf_reviewed_limit_"
	s := string(id)
	return strings.HasPrefix(s, prefix) && contract.ValidEvidenceDigest("sha256:"+strings.TrimPrefix(s, prefix))
}

func manualSkillStartIntentVersion(draft EventDraft, seq uint64, prevHash string) (uint32, error) {
	bad := errors.New("invalid manual skill start intent creation")
	if draft.Type != EventRunCreated || seq != 1 || prevHash != GenesisHash ||
		len(draft.Payload) > MaxManualSkillStartIntentPayloadBytes || !utf8.Valid(draft.Payload) ||
		!manualSkillLimitedWorkflowID(draft.WorkflowID) || !contract.ValidEvidenceDigest(draft.WorkspaceHash) {
		return 0, bad
	}
	normalized, err := canonicaljson.NormalizeObjectMembers(draft.Payload)
	var created RunCreatedPayload
	if err != nil || json.Unmarshal(normalized, &created) != nil || created.ManualSkillStartIntent == nil {
		return 0, bad
	}
	typed, err := canonicaljson.Marshal(created)
	if err != nil || !bytes.Equal(normalized, typed) {
		return 0, bad
	}
	mark := created.ManualSkillStartIntent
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
	return ManualSkillStartIntentEventSchemaV1, nil
}

// IsOrdinaryCreationIntentSchema 只标识两个普通创建标记世代；2–7 专属世代不属于此集合。
func IsOrdinaryCreationIntentSchema(version uint32) bool {
	return version == GoalWorkerMemoryIntentEventSchemaV1 || version == ManualSkillStartIntentEventSchemaV1
}
