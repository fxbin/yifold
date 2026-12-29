package memory

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/domain"
)

const (
	RunExperienceVersionV1 = 1

	RunExperienceProjectScopeV1 = "project"
	RunExperienceTaskScopeV1    = "task"
	RunExperienceTeamScopeV1    = "team"

	RunExperienceObservationV1 = "observation"
	RunExperienceAcceptedV1    = "accepted_evidence"
	RunExperienceUnknownV1     = "unknown"

	RunExperienceMaxAttemptsV1     = 256
	RunExperienceMaxEvidenceRefsV1 = 1024
	RunExperienceMaxBytesV1        = 256 << 10
	runExperienceMaxNumberV1       = (1 << 53) - 1
	runExperienceMaxTokenCountV1   = 1 << 40
)

var ErrRunExperienceV1 = errors.New("invalid run experience metadata or source binding")

// RunExperienceTaskRefV1 精确定位任务修订，不包含目标、标准正文或用户身份文本。
type RunExperienceTaskRefV1 struct {
	TaskID       string `json:"task_id"`
	TaskRevision uint64 `json:"task_revision"`
}

// RunExperienceWorkflowRefV1 锚定原工作流，而非新的运行或验收授权。
type RunExperienceWorkflowRefV1 struct {
	WorkflowID string `json:"workflow_id"`
	Sequence   uint64 `json:"sequence"`
	EventHash  string `json:"event_hash"`
}

// RunExperienceScopeV1 必须由宿主从已选项目、主体及物理状态目录解析。
// 摘要相等只表示作用域匹配，不证明认证、成员资格、召回或共享权限。
// 个人记忆不进入本合同；跨任务或跨团队的分享须有独立的宿主授权。
type RunExperienceScopeV1 struct {
	Kind           string                  `json:"kind"`
	WorkspaceHash  string                  `json:"workspace_hash"`
	StateScopeHash string                  `json:"state_scope_hash"`
	ProjectDigest  string                  `json:"project_digest"`
	OwnerDigest    string                  `json:"owner_digest"`
	Task           *RunExperienceTaskRefV1 `json:"task,omitempty"`
	TeamDigest     string                  `json:"team_digest,omitempty"`
}

// RunExperienceSourceV1 仅记录事实定位与精确来源锚点，不复制 Journal、任务提示词或工具参数。
type RunExperienceSourceV1 struct {
	RunID                string                      `json:"run_id"`
	Task                 *RunExperienceTaskRefV1     `json:"task,omitempty"`
	Workflow             *RunExperienceWorkflowRefV1 `json:"workflow,omitempty"`
	TeamMembershipDigest string                      `json:"team_membership_digest,omitempty"`
	Created              EventEvidenceRef            `json:"created"`
	Head                 EventEvidenceRef            `json:"head"`
}

// RunExperienceAcceptedEvidenceV1 仅引用已经由应用层独立读取的原任务验收。
// P0 只支持其精确原 Review 终态。自身校验不是 Journal 或 Task 验收证明。
type RunExperienceAcceptedEvidenceV1 struct {
	WorkspaceHash    string                     `json:"workspace_hash"`
	Task             RunExperienceTaskRefV1     `json:"task"`
	Workflow         RunExperienceWorkflowRefV1 `json:"workflow"`
	ReviewHead       EventEvidenceRef           `json:"review_head"`
	CriterionDigest  string                     `json:"criterion_digest"`
	AcceptanceDigest string                     `json:"acceptance_digest"`
	EvidenceSHA256   string                     `json:"evidence_sha256"`
}

// RunExperienceReportedUsageV1 只保留 Journal 已记录的提供方报告字段（可能经过适配器归一）；nil 是缺失而不是零。
// 不将 token 数量换算为账单、价格或实际传输次数。
type RunExperienceReportedUsageV1 struct {
	PromptTokens     *uint64 `json:"prompt_tokens,omitempty"`
	CompletionTokens *uint64 `json:"completion_tokens,omitempty"`
	TotalTokens      *uint64 `json:"total_tokens,omitempty"`
}

// RunExperienceHTTPReceiptV1 记录原传输观测。Status=0 表示已观察到未确认结果，
// 并不证明没有发出请求或没有计费；缺失 receipt 仍是未知。
type RunExperienceHTTPReceiptV1 struct {
	ReceiptSHA256 string `json:"receipt_sha256"`
	Status        uint16 `json:"http_status"`
}

// RunExperienceTransportV1 发送意图发生在物理出网之前，不能当作已发送事实。
// 应用层必须按 AttemptID/RunID 与原私有 receipt 核对；这里只校验元数据。
type RunExperienceTransportV1 struct {
	IntentSHA256 string                      `json:"intent_sha256"`
	BodySHA256   string                      `json:"body_sha256"`
	HTTP         *RunExperienceHTTPReceiptV1 `json:"http,omitempty"`
}

// RunExperienceAttemptV1 分开保存逻辑尝试、提供方报告的用量与传输观察。
type RunExperienceAttemptV1 struct {
	AttemptID string                        `json:"attempt_id"`
	Started   EventEvidenceRef              `json:"started"`
	Finished  *EventEvidenceRef             `json:"finished,omitempty"`
	Usage     *RunExperienceReportedUsageV1 `json:"provider_reported_usage,omitempty"`
	Transport *RunExperienceTransportV1     `json:"transport,omitempty"`
}

// RunExperienceV1 是不可变、无正文的版本化元数据；不是存储模型、权限、
// 推断效果或自动学习入口。未知来源只可表示当时的观察；没有终态候选。
// ID 绑定作用域和原 Run head，Digest 还绑定全部元数据供冷读取交叉核对。
type RunExperienceV1 struct {
	Version             int                              `json:"version"`
	ID                  string                           `json:"id"`
	Scope               RunExperienceScopeV1             `json:"scope"`
	ScopeDigest         string                           `json:"scope_digest"`
	Source              RunExperienceSourceV1            `json:"source"`
	Kind                string                           `json:"kind"`
	CandidateID         string                           `json:"candidate_id,omitempty"`
	Outcome             string                           `json:"outcome,omitempty"`
	FailureClass        string                           `json:"failure_class,omitempty"`
	TrustedVerification bool                             `json:"trusted_verification,omitempty"`
	Accepted            *RunExperienceAcceptedEvidenceV1 `json:"accepted,omitempty"`
	Attempts            []RunExperienceAttemptV1         `json:"attempts"`
	Digest              string                           `json:"digest"`
}

// RunExperienceCountsV1 的物理观测字段仅计数已存在的元数据，不推断实际出网或账单。
// 未确认传输包含无意图、无响应头及 Status=0 的尝试。
type RunExperienceCountsV1 struct {
	LogicalStarted int `json:"logical_started"`
	// 已关闭尝试分别含响应完成与显式请求失败；未关闭尝试仍未知。
	LogicalFinished      int `json:"logical_finished"`
	LogicalResponses     int `json:"logical_responses"`
	LogicalFailed        int `json:"logical_failed"`
	ReportedUsage        int `json:"reported_usage_attempts"`
	SendIntentsObserved  int `json:"send_intents_observed"`
	HTTPHeadersObserved  int `json:"http_headers_observed"`
	TransportUnconfirmed int `json:"transport_unconfirmed"`
}

// NewRunExperienceV1 只接受独立查验后传入的原 Candidate 和验收引用；构造器
// 自身不能读取真实证据，也不能授权捕获。未知 head 必须传入 nil Candidate。
// 已有 Candidate 的生命周期、TTL 和撤销由原所有者维护，不复制其正文或 TTL。
func NewRunExperienceV1(scope RunExperienceScopeV1, source RunExperienceSourceV1, candidate *Candidate, accepted *RunExperienceAcceptedEvidenceV1, attempts []RunExperienceAttemptV1) (RunExperienceV1, error) {
	var zero RunExperienceV1
	if len(attempts) > RunExperienceMaxAttemptsV1 {
		return zero, ErrRunExperienceV1
	}
	x := RunExperienceV1{
		Version: RunExperienceVersionV1, Scope: scope, Source: source,
		Kind: RunExperienceUnknownV1, Accepted: accepted, Attempts: append([]RunExperienceAttemptV1{}, attempts...),
	}
	if candidate != nil {
		x.Kind = RunExperienceObservationV1
		if accepted != nil {
			x.Kind = RunExperienceAcceptedV1
		}
		x.CandidateID, x.Outcome = candidate.ID, candidate.Outcome
		x.FailureClass, x.TrustedVerification = candidate.FailureClass, candidate.TrustedVerification
	}
	if err := x.validateShape(); err != nil {
		return zero, err
	}
	var err error
	x.ScopeDigest, err = scope.fingerprint()
	if err != nil {
		return zero, err
	}
	x.ID, err = x.identity()
	if err != nil {
		return zero, err
	}
	x.Digest, err = x.fingerprint()
	if err != nil {
		return zero, err
	}
	if err := x.ValidateSources(candidate, accepted); err != nil {
		return zero, err
	}
	// 复制所有可选指针及尝试列表，防止调用方后来改写构造后的冻结元数据。
	body, err := canonicaljson.Marshal(x)
	if err != nil {
		return zero, err
	}
	return DecodeRunExperienceV1(body)
}

// DecodeRunExperienceV1 严格解码唯一的有界类型化表示，拒绝未知字段、重复键、
// 额外文档、非规范字段别名和不一致摘要。不会自行校验真实事实源。
func DecodeRunExperienceV1(raw []byte) (RunExperienceV1, error) {
	var zero, x RunExperienceV1
	if len(raw) == 0 || len(raw) > RunExperienceMaxBytesV1 || !utf8.Valid(raw) {
		return zero, ErrRunExperienceV1
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil || json.Unmarshal(canonical, &x) != nil {
		return zero, ErrRunExperienceV1
	}
	typed, err := canonicaljson.Marshal(x)
	if err != nil || !bytes.Equal(canonical, typed) || x.Validate() != nil {
		return zero, ErrRunExperienceV1
	}
	return x, nil
}

// Validate 检查结构、作用域和确定性摘要；这是纯合同检查而不是事实验证。
func (x RunExperienceV1) Validate() error {
	if err := x.validateShape(); err != nil {
		return err
	}
	scopeDigest, err := x.Scope.fingerprint()
	if err != nil || x.ScopeDigest != scopeDigest {
		return ErrRunExperienceV1
	}
	id, err := x.identity()
	if err != nil || x.ID != id {
		return ErrRunExperienceV1
	}
	digest, err := x.fingerprint()
	if err != nil || x.Digest != digest {
		return ErrRunExperienceV1
	}
	return nil
}

// MatchesScopeV1 仅做经过校验的完整作用域相等检查；不能把结果当作授权。
// 项目范围不隐式包含任务/团队范围，也不能借项目名相同跨工作区或物理状态目录。
func (x RunExperienceV1) MatchesScopeV1(scope RunExperienceScopeV1) bool {
	if x.Validate() != nil {
		return false
	}
	digest, err := scope.fingerprint()
	return err == nil && x.ScopeDigest == digest
}

// ValidateSources 比较独立读取的、当前有效原 Candidate 和原验收引用。
// App 必须先核验 Journal/Task/Team、物理作用域、TTL 与撤销，以及各尝试的真实回执；
// 不能将记录自身反作其来源，结构相等也不代表证据真实或可自动使用。
func (x RunExperienceV1) ValidateSources(candidate *Candidate, accepted *RunExperienceAcceptedEvidenceV1) error {
	if x.Validate() != nil || !reflect.DeepEqual(x.Accepted, accepted) {
		return ErrRunExperienceV1
	}
	if x.Kind == RunExperienceUnknownV1 {
		if candidate != nil {
			return ErrRunExperienceV1
		}
		return nil
	}
	if candidate == nil || candidate.Status != StatusActive || len(candidate.Evidence) == 0 ||
		len(candidate.Evidence) > RunExperienceMaxEvidenceRefsV1 || candidate.Validate() != nil ||
		candidate.ID != x.CandidateID || candidate.WorkspaceHash != x.Scope.WorkspaceHash ||
		candidate.RunID != x.Source.RunID || candidate.Outcome != x.Outcome ||
		candidate.FailureClass != x.FailureClass || candidate.TrustedVerification != x.TrustedVerification ||
		candidate.Evidence[0] != x.Source.Head {
		return ErrRunExperienceV1
	}
	seen := map[EventEvidenceRef]bool{}
	events := map[uint64]EventEvidenceRef{}
	for _, ref := range candidate.Evidence {
		if ref.EventSeq > x.Source.Head.EventSeq || !experienceDigest(ref.EventHash) ||
			(ref.ArtifactSHA256 != "" && !experienceDigest(ref.ArtifactSHA256)) || seen[ref] {
			return ErrRunExperienceV1
		}
		seen[ref] = true
		coordinate := ref
		coordinate.ArtifactSHA256 = ""
		if prev, ok := events[ref.EventSeq]; ok && prev != coordinate {
			return ErrRunExperienceV1
		}
		events[ref.EventSeq] = coordinate
	}
	for _, ref := range x.eventAnchors() {
		if previous, ok := events[ref.EventSeq]; ok && previous != ref {
			return ErrRunExperienceV1
		}
	}
	return nil
}

// CountsV1 返回独立计数而不把发送意图或未知用量解释为已出网/费用。
func (x RunExperienceV1) CountsV1() (RunExperienceCountsV1, error) {
	var c RunExperienceCountsV1
	if x.Validate() != nil {
		return c, ErrRunExperienceV1
	}
	for _, a := range x.Attempts {
		c.LogicalStarted++
		if a.Finished != nil {
			c.LogicalFinished++
			if a.Finished.EventType == string(domain.EventModelResponseFinished) {
				c.LogicalResponses++
			} else {
				c.LogicalFailed++
			}
		}
		if a.Usage != nil {
			c.ReportedUsage++
		}
		if a.Transport != nil {
			c.SendIntentsObserved++
			if a.Transport.HTTP != nil && a.Transport.HTTP.Status != 0 {
				c.HTTPHeadersObserved++
				continue
			}
		}
		c.TransportUnconfirmed++
	}
	return c, nil
}

func (s RunExperienceScopeV1) fingerprint() (string, error) {
	if !experienceDigest(s.WorkspaceHash) || !experienceDigest(s.StateScopeHash) || !experienceDigest(s.ProjectDigest) || !experienceDigest(s.OwnerDigest) {
		return "", ErrRunExperienceV1
	}
	switch s.Kind {
	case RunExperienceProjectScopeV1:
		if s.Task != nil || s.TeamDigest != "" {
			return "", ErrRunExperienceV1
		}
	case RunExperienceTaskScopeV1:
		if s.Task == nil || !s.Task.valid() || s.TeamDigest != "" {
			return "", ErrRunExperienceV1
		}
	case RunExperienceTeamScopeV1:
		if s.Task != nil || !experienceDigest(s.TeamDigest) {
			return "", ErrRunExperienceV1
		}
	default:
		return "", ErrRunExperienceV1
	}
	return canonicaljson.Fingerprint("yifold-run-experience-scope-v1", s)
}

func (x RunExperienceV1) identity() (string, error) {
	return canonicaljson.Fingerprint("yifold-run-experience-id-v1", struct {
		ScopeDigest string           `json:"scope_digest"`
		Head        EventEvidenceRef `json:"head"`
	}{x.ScopeDigest, x.Source.Head})
}

func (x RunExperienceV1) fingerprint() (string, error) {
	x.Digest = ""
	return canonicaljson.Fingerprint("yifold-run-experience-v1", x)
}

func (x RunExperienceV1) validateShape() error {
	if x.Version != RunExperienceVersionV1 || x.Attempts == nil || len(x.Attempts) > RunExperienceMaxAttemptsV1 ||
		!experienceNativeID(x.Source.RunID, "run") {
		return ErrRunExperienceV1
	}
	if _, err := x.Scope.fingerprint(); err != nil {
		return err
	}
	s := x.Source
	if (s.Task != nil && !s.Task.valid()) || (s.Workflow != nil && !s.Workflow.valid()) ||
		(x.Scope.Task != nil && !reflect.DeepEqual(x.Scope.Task, s.Task)) ||
		(x.Scope.Kind == RunExperienceTeamScopeV1 && (s.Workflow == nil || !experienceDigest(s.TeamMembershipDigest))) ||
		(x.Scope.Kind != RunExperienceTeamScopeV1 && s.TeamMembershipDigest != "") {
		return ErrRunExperienceV1
	}
	if !experienceEvent(s.Created, s.RunID) || s.Created.EventSeq != 1 || s.Created.EventType != string(domain.EventRunCreated) ||
		!experienceEvent(s.Head, s.RunID) || s.Head.EventSeq < s.Created.EventSeq ||
		(s.Head.EventSeq == s.Created.EventSeq && s.Head != s.Created) {
		return ErrRunExperienceV1
	}
	terminal := experienceTerminalOutcome(s.Head.EventType)
	switch x.Kind {
	case RunExperienceUnknownV1:
		if terminal != "" || !experienceUnknownHead(s.Head.EventType) || x.CandidateID != "" || x.Outcome != "" ||
			x.FailureClass != "" || x.TrustedVerification || x.Accepted != nil {
			return ErrRunExperienceV1
		}
	case RunExperienceObservationV1, RunExperienceAcceptedV1:
		if terminal == "" || x.Outcome != terminal || x.CandidateID != CandidateID(x.Scope.WorkspaceHash, s.RunID) ||
			(terminal == "completed" && x.FailureClass != "") || (terminal != "completed" && !validFailureClass(x.FailureClass)) ||
			(terminal == "cancelled" && x.FailureClass != "cancelled") ||
			(terminal == "failed" && x.FailureClass == "cancelled") {
			return ErrRunExperienceV1
		}
		if x.Kind == RunExperienceObservationV1 && x.Accepted != nil {
			return ErrRunExperienceV1
		}
		if x.Kind == RunExperienceAcceptedV1 {
			a := x.Accepted
			if terminal != "completed" || a == nil || s.Task == nil || s.Workflow == nil ||
				a.WorkspaceHash != x.Scope.WorkspaceHash || a.Task != *s.Task || a.Workflow != *s.Workflow ||
				a.ReviewHead != s.Head || !experienceDigest(a.CriterionDigest) || !experienceDigest(a.AcceptanceDigest) ||
				!experienceDigest(a.EvidenceSHA256) {
				return ErrRunExperienceV1
			}
		}
	default:
		return ErrRunExperienceV1
	}
	return x.validateAttempts()
}

func (x RunExperienceV1) validateAttempts() error {
	ids := map[string]bool{}
	events := map[uint64]EventEvidenceRef{x.Source.Created.EventSeq: x.Source.Created}
	if prev, ok := events[x.Source.Head.EventSeq]; ok && prev != x.Source.Head {
		return ErrRunExperienceV1
	}
	events[x.Source.Head.EventSeq] = x.Source.Head
	usedReceipts := map[string]bool{}
	usedAttemptsEvents := map[uint64]bool{}
	add := func(ref EventEvidenceRef) bool {
		if !experienceEvent(ref, x.Source.RunID) || ref.EventSeq <= x.Source.Created.EventSeq || ref.EventSeq > x.Source.Head.EventSeq || usedAttemptsEvents[ref.EventSeq] {
			return false
		}
		usedAttemptsEvents[ref.EventSeq] = true
		if prev, ok := events[ref.EventSeq]; ok {
			return ref == x.Source.Head && prev == ref
		}
		events[ref.EventSeq] = ref
		return true
	}
	receipts := func(digest string) bool {
		if !experienceDigest(digest) || usedReceipts[digest] {
			return false
		}
		usedReceipts[digest] = true
		return true
	}
	var previousStart uint64
	for _, a := range x.Attempts {
		if !experienceNativeID(a.AttemptID, "attempt") || ids[a.AttemptID] ||
			a.Started.EventType != string(domain.EventModelRequestStarted) || a.Started.EventSeq <= previousStart || !add(a.Started) {
			return ErrRunExperienceV1
		}
		ids[a.AttemptID] = true
		previousStart = a.Started.EventSeq
		if a.Finished != nil && (!experienceAttemptClosed(a.Finished.EventType) || a.Finished.EventSeq <= a.Started.EventSeq || !add(*a.Finished)) {
			return ErrRunExperienceV1
		}
		if a.Usage != nil {
			if a.Finished == nil || a.Finished.EventType != string(domain.EventModelResponseFinished) || !a.Usage.valid() {
				return ErrRunExperienceV1
			}
		}
		if t := a.Transport; t != nil {
			if !receipts(t.IntentSHA256) || !experienceDigest(t.BodySHA256) {
				return ErrRunExperienceV1
			}
			if h := t.HTTP; h != nil && (!receipts(h.ReceiptSHA256) || (h.Status != 0 && (h.Status < 100 || h.Status > 599))) {
				return ErrRunExperienceV1
			}
		}
	}
	if (x.Source.Head.EventType == string(domain.EventModelRequestStarted) || experienceAttemptClosed(x.Source.Head.EventType)) && !usedAttemptsEvents[x.Source.Head.EventSeq] {
		return ErrRunExperienceV1
	}
	return nil
}

func (x RunExperienceV1) eventAnchors() []EventEvidenceRef {
	out := []EventEvidenceRef{x.Source.Created, x.Source.Head}
	for _, a := range x.Attempts {
		out = append(out, a.Started)
		if a.Finished != nil {
			out = append(out, *a.Finished)
		}
	}
	return out
}

func (u RunExperienceReportedUsageV1) valid() bool {
	if u.PromptTokens == nil && u.CompletionTokens == nil && u.TotalTokens == nil {
		return false
	}
	for _, count := range []*uint64{u.PromptTokens, u.CompletionTokens, u.TotalTokens} {
		if count != nil && *count > runExperienceMaxTokenCountV1 {
			return false
		}
	}
	if u.TotalTokens == nil {
		return true
	}
	if u.PromptTokens != nil && *u.PromptTokens > *u.TotalTokens ||
		u.CompletionTokens != nil && *u.CompletionTokens > *u.TotalTokens {
		return false
	}
	return u.PromptTokens == nil || u.CompletionTokens == nil ||
		*u.PromptTokens+*u.CompletionTokens == *u.TotalTokens
}

func (t RunExperienceTaskRefV1) valid() bool {
	return experienceNativeID(t.TaskID, "task") && experienceNumber(t.TaskRevision)
}

func (w RunExperienceWorkflowRefV1) valid() bool {
	return experienceWorkflowID(w.WorkflowID) && experienceNumber(w.Sequence) && experienceDigest(w.EventHash)
}

func experienceNumber(value uint64) bool {
	return value > 0 && value <= runExperienceMaxNumberV1
}

func experienceDigest(value string) bool {
	return validDigest(value) && value == strings.ToLower(value)
}

// 仅本机 Run/Task/Attempt 原格式，不接受调用方自由提供的名称、路径或模型文本。
func experienceNativeID(id, prefix string) bool {
	raw, ok := strings.CutPrefix(id, prefix+"_")
	if !ok {
		return false
	}
	stamp, entropy, ok := strings.Cut(raw, "_")
	n, err := strconv.ParseInt(stamp, 10, 64)
	if !ok || err != nil || n <= 0 || strconv.FormatInt(n, 10) != stamp {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(entropy)
	return err == nil && len(entropy) == 22 && len(b) == 16
}

func experienceWorkflowID(id string) bool {
	if experienceNativeID(id, "wf") {
		return true
	}
	for _, prefix := range []string{
		"wf_reviewed_limit_", "wf_schedule_", "wf_recurring_host_", "wf_recurring_slot_",
		"wf_task_parallel_v2_", "wf_task_parallel_v2_batch_v1_", "wf_task_parallel_v2_batch_second_v2_",
		"wf_task_parallel_v2_decision_v1_", "wf_task_parallel_v2_decision_through_review_v2_",
		"wf_task_parallel_v2_decision_through_review_bounded_v3_",
	} {
		if raw, ok := strings.CutPrefix(id, prefix); ok && experienceDigest("sha256:"+raw) {
			return true
		}
	}
	return false
}

func experienceEvent(ref EventEvidenceRef, runID string) bool {
	// 这些锚仅定位 Event 本身，Artifact 引用另由已有 Candidate 或验收证据核查。
	return ref.Validate(runID) == nil && experienceNumber(ref.EventSeq) &&
		experienceDigest(ref.EventHash) && ref.ArtifactSHA256 == ""
}

func experienceTerminalOutcome(kind string) string {
	switch domain.EventType(kind) {
	case domain.EventRunCompleted:
		return "completed"
	case domain.EventRunFailed:
		return "failed"
	case domain.EventRunCancelled:
		return "cancelled"
	default:
		return ""
	}
}

func experienceAttemptClosed(kind string) bool {
	return kind == string(domain.EventModelResponseFinished) || kind == string(domain.EventModelRequestFailed)
}

func experienceUnknownHead(kind string) bool {
	switch domain.EventType(kind) {
	case domain.EventRunCreated, domain.EventRunStarted, domain.EventRunResumed,
		domain.EventModelRequestStarted, domain.EventModelResponseFinished, domain.EventModelRequestFailed,
		domain.EventToolCallProposed, domain.EventPolicyDecided, domain.EventOperationStarted,
		domain.EventApprovalRequested, domain.EventVerificationCommandProposed,
		domain.EventRunCancelRequested:
		return true
	default:
		return false
	}
}

// String 不回显原身份或任何源字段；诊断错误也保持固定结构。
func (c RunExperienceCountsV1) String() string {
	return fmt.Sprintf("logical=%d/%d reported_usage=%d send_intents=%d http_headers=%d unconfirmed=%d",
		c.LogicalFinished, c.LogicalStarted, c.ReportedUsage, c.SendIntentsObserved,
		c.HTTPHeadersObserved, c.TransportUnconfirmed)
}
