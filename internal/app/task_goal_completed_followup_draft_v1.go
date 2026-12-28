package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// CompletedGoalFollowupQueryV1 只指定旧已验收事实与新候选范围，不包含任何执行授权。
type CompletedGoalFollowupQueryV1 struct {
	SourceParentTaskID         TaskID
	ResultRevision             uint64
	ReviewDigest               string
	DecisionDigest             string
	CriterionIDs               []string
	Purpose                    string
	ProposedMaxModelRequests   uint64
	ProposedTotalModelRequests uint64
}

// CompletedGoalFollowupDraftItemV1 仅返回所选历史标准的独立审查证据与新建议。
type CompletedGoalFollowupDraftItemV1 struct {
	Source                   AcceptedTaskCriterion        `json:"source"`
	Goal                     string                       `json:"goal"`
	Deliverable              string                       `json:"deliverable"`
	StopCondition            string                       `json:"stop_condition"`
	Criterion                contract.AcceptanceCriterion `json:"criterion"`
	ProposedMaxModelRequests uint64                       `json:"proposed_max_model_requests"`
	MissingChecks            []string                     `json:"missing_checks,omitempty"`
}

// CompletedGoalFollowupDraftV1 是确定性只读候选；Digest 仅是本次候选身份，不是可消费授权。
type CompletedGoalFollowupDraftV1 struct {
	Version                    int                                `json:"version"`
	ReviewOnly                 bool                               `json:"review_only"`
	Status                     string                             `json:"status"`
	SourceParentTaskID         TaskID                             `json:"source_parent_task_id"`
	SourceResultRevision       uint64                             `json:"source_result_revision"`
	SourceReviewDigest         string                             `json:"source_review_digest"`
	SourceDecisionDigest       string                             `json:"source_decision_digest"`
	SourceAcceptanceDigest     string                             `json:"source_acceptance_digest"`
	WorkspaceHash              string                             `json:"workspace_hash"`
	ScopeDigest                string                             `json:"scope_digest"`
	CurrentConfigFingerprint   string                             `json:"current_config_fingerprint"`
	Purpose                    string                             `json:"purpose"`
	ProposedMaxModelRequests   uint64                             `json:"proposed_max_model_requests"`
	ProposedTotalModelRequests uint64                             `json:"proposed_total_model_requests"`
	CandidateGoal              string                             `json:"candidate_goal"`
	CandidateAcceptance        contract.AcceptanceContract        `json:"candidate_acceptance"`
	Items                      []CompletedGoalFollowupDraftItemV1 `json:"items"`
	Digest                     string                             `json:"digest"`
}

func completedGoalFollowupQueryValidV1(q CompletedGoalFollowupQueryV1) bool {
	if q.SourceParentTaskID == "" || q.ResultRevision != 2 || !contract.ValidEvidenceDigest(q.ReviewDigest) || !contract.ValidEvidenceDigest(q.DecisionDigest) ||
		len(q.CriterionIDs) == 0 || len(q.CriterionIDs) > GoalAggregateMaxChildrenV1 || q.ProposedMaxModelRequests == 0 || q.ProposedMaxModelRequests > 64 ||
		q.ProposedTotalModelRequests != uint64(len(q.CriterionIDs))*q.ProposedMaxModelRequests || !utf8.ValidString(q.Purpose) ||
		strings.TrimSpace(q.Purpose) != q.Purpose || !taskPlannerTextAllowed(q.Purpose) {
		return false
	}
	seen := map[string]bool{}
	for _, id := range q.CriterionIDs {
		if !contract.ValidAcceptanceIdentifier(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// ReviewCompletedGoalFollowupDraftV1 从已核验的原父目标选择新回归复核候选。
// 历史证据经原专用 cold reader 核验；当前配置仅用于列出已配置检查，不用于推断新验收。
// 不写任务、授权、制品、或运行记录。
func (service Service) ReviewCompletedGoalFollowupDraftV1(ctx context.Context, input TaskScope, q CompletedGoalFollowupQueryV1) (CompletedGoalFollowupDraftV1, error) {
	var zero CompletedGoalFollowupDraftV1
	if ctx == nil || ctx.Err() != nil || !completedGoalFollowupQueryValidV1(q) || input.Config.Preset != config.PresetCoding {
		return zero, ErrTaskConflict
	}
	// 直接 App 调用也必须提交可校验的当前配置，避免无效数值在指纹序列化时 panic。
	if _, err := json.Marshal(input.Config); err != nil || config.Validate(input.Config) != nil {
		return zero, ErrTaskConflict
	}
	scope, control, physical, e := goalContinuationScopeV1(input)
	if e != nil {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	fingerprint := scope.Config.Fingerprint()
	if !contract.ValidEvidenceDigest(fingerprint) {
		return zero, ErrTaskConflict
	}
	commands, e := verificationCommands(scope.Config.Verification)
	if e != nil {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	known := map[string]bool{}
	for _, c := range commands {
		if !contract.ValidAcceptanceIdentifier(c.ID) || known[c.ID] {
			return zero, ErrTaskConflict
		}
		known[c.ID] = true
	}
	readParent := func() (Task, error) {
		row, assigned, err := tasksqlite.ReadColdTask(ctx, scope.databasePath(hash), q.SourceParentTaskID)
		if err != nil || len(assigned) != 0 || row.ID != q.SourceParentTaskID || row.Revision != q.ResultRevision || row.WorkspaceHash != hash ||
			row.GoalAggregateAcceptance == nil || row.GoalAggregateAcceptance.ReviewDigest != q.ReviewDigest || row.GoalAggregateAcceptance.DecisionDigest != q.DecisionDigest {
			return Task{}, errors.Join(ErrTaskConflict, err)
		}
		return row, nil
	}
	parent, e := readParent()
	if e != nil {
		return zero, e
	}
	prior, e := task.GoalAggregatePriorTaskV1(parent)
	if e != nil {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	receipt, e := service.ReadGoalAggregateAcceptanceV1(ctx, scope, q.SourceParentTaskID, q.ResultRevision, q.ReviewDigest, q.DecisionDigest)
	if e != nil {
		return zero, e
	}
	parentDigest, e := task.GoalAggregateTaskDigestV1(prior)
	if e != nil || receipt.Review.ParentTaskDigest != parentDigest || receipt.Review.ScopeDigest != physical || receipt.Review.WorkspaceHash != hash {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	frozen, structured, e := prior.Definition.Contract()
	if e != nil || !structured {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	result, e := projectCompletedGoalFollowupDraftV1(q, frozen, receipt, fingerprint, known)
	if e != nil {
		return zero, e
	}
	// 第二次独立冷读重验原证据；中间或末尾读取不一致时不输出候选。
	again, e := service.ReadGoalAggregateAcceptanceV1(ctx, scope, q.SourceParentTaskID, q.ResultRevision, q.ReviewDigest, q.DecisionDigest)
	if e != nil || !reflect.DeepEqual(again, receipt) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	latest, e := readParent()
	if e != nil || !reflect.DeepEqual(latest, parent) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if live, err := goalContinuationPhysicalScopeV1(control); err != nil || live != physical {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	if _, _, live, err := goalContinuationScopeV1(input); err != nil || live != physical || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, err, ctx.Err())
	}
	return result, nil
}

func projectCompletedGoalFollowupDraftV1(q CompletedGoalFollowupQueryV1, frozen contract.AcceptanceContract, receipt GoalAggregateAcceptanceReceiptV1, fingerprint string, known map[string]bool) (CompletedGoalFollowupDraftV1, error) {
	var zero CompletedGoalFollowupDraftV1
	r := receipt.Review
	if !completedGoalFollowupQueryValidV1(q) || frozen.Validate() != nil || r.ParentTaskID != q.SourceParentTaskID || r.ParentTaskRevision != 1 ||
		r.Digest != q.ReviewDigest || receipt.DecisionDigest != q.DecisionDigest || r.ParentAcceptanceDigest != frozen.Digest ||
		len(r.Children) != len(frozen.Criteria) || len(r.Children) > GoalAggregateMaxChildrenV1 || !contract.ValidEvidenceDigest(r.WorkspaceHash) ||
		!contract.ValidEvidenceDigest(r.ScopeDigest) || !contract.ValidEvidenceDigest(fingerprint) {
		return zero, ErrTaskConflict
	}
	selected := map[string]bool{}
	for _, id := range q.CriterionIDs {
		selected[id] = true
	}
	result := CompletedGoalFollowupDraftV1{Version: 1, ReviewOnly: true, Status: "drafted",
		SourceParentTaskID: q.SourceParentTaskID, SourceResultRevision: q.ResultRevision, SourceReviewDigest: q.ReviewDigest,
		SourceDecisionDigest: q.DecisionDigest, SourceAcceptanceDigest: frozen.Digest, WorkspaceHash: r.WorkspaceHash, ScopeDigest: r.ScopeDigest,
		CurrentConfigFingerprint: fingerprint, Purpose: q.Purpose, CandidateGoal: "独立复核已验收标准（新的工作范围）：" + q.Purpose,
		ProposedMaxModelRequests: q.ProposedMaxModelRequests, ProposedTotalModelRequests: q.ProposedTotalModelRequests,
		Items: make([]CompletedGoalFollowupDraftItemV1, 0, len(selected))}
	var criteria []contract.AcceptanceCriterion
	for i, criterion := range contract.CloneAcceptanceCriteria(frozen.Criteria) {
		if !selected[criterion.ID] {
			continue
		}
		c := r.Children[i]
		s := c.AcceptedCriterion
		if !criterion.Required || c.Position != i+1 || c.Pin.CriterionID != criterion.ID || !contract.ValidAcceptanceIdentifier(s.CriterionID) ||
			s.WorkspaceHash != r.WorkspaceHash || s.TaskID != c.Pin.TaskID || s.TaskRevision != c.Pin.TaskRevision ||
			s.TaskID == "" || s.TaskRevision <= 1 || s.ReviewRunID == "" || s.ReviewRunID != string(c.Review.RunID) || s.ReviewSequence == 0 || s.ReviewSequence != c.Review.Terminal.Sequence || s.ReviewEventHash != c.Review.Terminal.EventHash ||
			!contract.ValidEvidenceDigest("sha256:"+s.ReviewEventHash) ||
			!contract.ValidEvidenceDigest(s.EvidenceSHA256) || !contract.ValidEvidenceDigest(s.AcceptanceDigest) {
			return zero, ErrTaskConflict
		}
		item := CompletedGoalFollowupDraftItemV1{Source: s, Criterion: criterion, ProposedMaxModelRequests: q.ProposedMaxModelRequests,
			Goal:          fmt.Sprintf("独立复核标准 %s：%s", criterion.ID, q.Purpose),
			Deliverable:   "以本次实际检查提供独立证据；旧通过结论不是本次验证结果。",
			StopCondition: "检查缺失、失败、需扩大范围或增加权限时停止并交人工判断；须独立验收，未授予执行权限。"}
		for _, id := range criterion.Checks {
			if !known[id] {
				item.MissingChecks = append(item.MissingChecks, id)
				result.Status = "checks_missing"
			}
		}
		result.Items = append(result.Items, item)
		criteria = append(criteria, criterion)
	}
	if len(criteria) != len(selected) {
		return zero, ErrTaskConflict
	}
	var e error
	result.CandidateAcceptance, e = contract.NewAcceptanceContract(criteria)
	if e != nil {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	result.Digest, e = canonicaljson.Fingerprint("yifold.goal.completed-followup-draft.v1", result)
	raw, rawErr := canonicaljson.Marshal(result)
	if e != nil || rawErr != nil || !workflowReceiptJSONEqual(raw, contract.RedactJSON(raw)) {
		return zero, errors.Join(ErrTaskConflict, e, rawErr)
	}
	return result, nil
}
