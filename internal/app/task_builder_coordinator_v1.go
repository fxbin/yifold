// 原普通 Task 的明确选材仅产生一次可审阅的只读 Coordinator 候选。
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

const taskCoordinatorModeV1 = "task_bound_readonly_coordinator_v1"
const taskCoordinatorInstructionsV1 = builderAgentDraftInstructions + "\n仅将用户选定的任务目标和完整标准作为数据。只生成恰好四节点：两个不同独立 analyse（无依赖），一个 summarize 按原顺序依赖两根，最后 human 只依赖 summarize。不设置间隔，不读取资料、不执行检查、不代表用户接受，也不能由原目标推导额外权限。"

var ErrTaskBuilderCoordinatorUnconfirmedV1 = errors.New("original task coordinator attempt consumed or unconfirmed; do not retry")
var taskCoordinatorAttemptIDV1 = regexp.MustCompile(`^attempt_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

type TaskBuilderCoordinatorBudgetV1 struct {
	MaxRequests     int    `json:"max_requests"`
	MaxInputTokens  int    `json:"max_input_tokens"`
	MaxPromptTokens int    `json:"max_prompt_tokens"`
	MaxOutputTokens int    `json:"max_output_tokens"`
	MaxWallSeconds  int    `json:"max_wall_seconds"`
	MaxCostUSD      string `json:"max_cost_usd"`
}

// TaskBuilderCoordinatorReviewV1 冻结本机选择和实际可发送的数据，未授权执行任何 Worker。
type TaskBuilderCoordinatorReviewV1 struct {
	Mode              string                         `json:"mode"`
	Workspace         string                         `json:"workspace"`
	WorkspaceHash     string                         `json:"workspace_hash"`
	ScopeDigest       string                         `json:"scope_digest"`
	TaskID            TaskID                         `json:"task_id"`
	TaskRevision      uint64                         `json:"task_revision"`
	TaskDigest        string                         `json:"task_digest"`
	AcceptanceDigest  string                         `json:"acceptance_digest"`
	Goal              string                         `json:"goal"`
	Criteria          []contract.AcceptanceCriterion `json:"criteria"`
	Intent            string                         `json:"intent"`
	IntentDigest      string                         `json:"intent_digest"`
	Instructions      string                         `json:"instructions"`
	ConfigFingerprint string                         `json:"config_fingerprint"`
	AdmissionDigest   string                         `json:"admission_digest"`
	Preset            string                         `json:"preset"`
	Destination       string                         `json:"destination"`
	Model             string                         `json:"model"`
	Protocol          string                         `json:"protocol"`
	Budget            TaskBuilderCoordinatorBudgetV1 `json:"budget"`
	AttemptID         domain.AttemptID               `json:"attempt_id"`
	ReviewedAt        string                         `json:"reviewed_at"`
	ValidUntil        string                         `json:"valid_until"`
	DataScope         string                         `json:"data_scope"`
	ReviewDigest      string                         `json:"review_digest"`
}

// TaskBuilderCoordinatorCandidateV1 只证明原一次尝试产生的规范候选身份，不是任务进展或接受。
type TaskBuilderCoordinatorCandidateV1 struct {
	Source          TaskBuilderCoordinatorReviewV1 `json:"source"`
	Candidate       BuilderAgentDraftCandidate     `json:"candidate"`
	Usage           ports.Usage                    `json:"usage"`
	CandidateDigest string                         `json:"candidate_digest"`
}

func taskCoordinatorReviewDigestV1(v TaskBuilderCoordinatorReviewV1) (string, error) {
	if !taskCoordinatorTextV1(v.Preset) || !taskCoordinatorTextV1(v.Model) || !taskCoordinatorDestinationV1(v.Destination) {
		return "", ErrTaskConflict
	}
	v.ReviewDigest = ""
	return canonicaljson.Fingerprint("yifold.task-builder-coordinator.review.v1", v)
}
func taskCoordinatorCandidateDigestV1(v TaskBuilderCoordinatorCandidateV1) (string, error) {
	v.CandidateDigest = ""
	return canonicaljson.Fingerprint("yifold.task-builder-coordinator.candidate.v1", v)
}
func taskCoordinatorSHA256V1(raw []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) }
func taskCoordinatorTimeV1(v TaskBuilderCoordinatorReviewV1, now time.Time) bool {
	r, e := time.Parse(time.RFC3339Nano, v.ReviewedAt)
	u, ue := time.Parse(time.RFC3339Nano, v.ValidUntil)
	return e == nil && ue == nil && !r.IsZero() && v.ReviewedAt == r.UTC().Format(time.RFC3339Nano) && v.ValidUntil == u.UTC().Format(time.RFC3339Nano) && u.Equal(r.Add(5*time.Minute)) && !now.Before(r) && now.Before(u)
}
func taskCoordinatorTextV1(v string) bool {
	return v != "" && strings.TrimSpace(v) == v && utf8.ValidString(v) && string(contract.Redact([]byte(v))) == v && strings.IndexFunc(v, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf) || r == '\u2028' || r == '\u2029'
	}) < 0
}

// 只检查新审阅可见的 HTTPS 地址；解码一层路径再核识别到的凭据，
// 残余 % 表示可能二次编码，保守拒绝。原通用提供方合同不变。
func taskCoordinatorDestinationV1(raw string) bool {
	if !taskCoordinatorTextV1(raw) {
		return false
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return false
	}
	return !strings.Contains(u.Path, "%") && (u.Path == "" || taskCoordinatorTextV1(u.Path))
}
func taskCoordinatorIntentV1(goal string, criteria []contract.AcceptanceCriterion) (string, error) {
	if !taskCoordinatorTextV1(goal) || len(criteria) < 1 || len(criteria) > 8 {
		return "", ErrTaskConflict
	}
	for _, c := range criteria {
		if !taskCoordinatorTextV1(c.ID) || !taskCoordinatorTextV1(c.Statement) {
			return "", ErrTaskConflict
		}
		for _, check := range c.Checks {
			if !taskCoordinatorTextV1(check) {
				return "", ErrTaskConflict
			}
		}
	}
	raw, e := canonicaljson.Marshal(struct {
		Goal     string                         `json:"goal"`
		Criteria []contract.AcceptanceCriterion `json:"criteria"`
	}{goal, criteria})
	if e != nil {
		return "", e
	}
	intent, e := workflow.ValidateBuilderIntent(string(raw))
	if e != nil || intent != string(raw) {
		return "", ErrTaskConflict
	}
	return intent, nil
}

func taskCoordinatorScopeV1(scope TaskScope) (builderParallelScopeV1, TaskScope, error) {
	s, e := resolveBuilderParallelScopeV1(WorkflowScope{Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config})
	if e != nil {
		return s, scope, e
	}
	w, e := acceptedJoinLiteralDirectoryV1(s.scope.Workspace)
	if e != nil || !os.SameFile(w, s.workspaceInfo) {
		return s, scope, ErrTaskConflict
	}
	st, e := acceptedJoinLiteralDirectoryV1(s.scope.StateDir)
	if e != nil || !os.SameFile(st, s.stateInfo) || !detachedObservationDirectoryInfo(st) {
		return s, scope, ErrTaskConflict
	}
	locked, h, e := scope.resolve()
	if e != nil || h != s.hash || locked.Workspace != s.scope.Workspace || locked.StateDir != s.scope.StateDir {
		return s, scope, ErrTaskConflict
	}
	return s, locked, nil
}
func taskCoordinatorReadTaskV1(ctx context.Context, s builderParallelScopeV1, scope TaskScope, id TaskID, rev uint64) (Task, error) {
	current, e := taskCoordinatorReadLocalTaskV1(ctx, s, scope, id, rev)
	if e != nil {
		return Task{}, e
	}
	if e = acceptedJoinChecksV1(current, scope.Config); e != nil {
		return Task{}, e
	}
	return current, nil
}

func taskCoordinatorReadLocalTaskV1(ctx context.Context, s builderParallelScopeV1, scope TaskScope, id TaskID, rev uint64) (Task, error) {
	var zero Task
	if ctx == nil || ctx.Err() != nil || !acceptedJoinTaskIDV1.MatchString(string(id)) || rev < 1 || rev > 1<<53-1 || !s.unchanged() {
		return zero, ErrTaskConflict
	}
	path := scope.databasePath(s.hash)
	parent, e := acceptedJoinLiteralDirectoryV1(filepath.Dir(path))
	if e != nil || !detachedObservationDirectoryInfo(parent) {
		return zero, ErrTaskConflict
	}
	info, e := os.Lstat(path)
	if e != nil || !detachedObservationFileInfo(info) {
		return zero, ErrTaskConflict
	}
	current, e := tasksqlite.ReadColdOrdinaryUnassignedTaskV1(ctx, path, id, s.hash, rev)
	after, ae := os.Lstat(path)
	if e != nil || ae != nil || !detachedObservationFileInfo(after) || !os.SameFile(info, after) || !s.unchanged() || current.ID != id || current.WorkspaceHash != s.hash || current.Revision != rev || current.State != task.Active || current.SchemaVersion != task.SchemaVersion || current.ValidateSchema() != nil || current.Definition.IssueSource != nil || current.WorkflowBinding != nil || current.Completion != nil || current.GoalAggregateAcceptance != nil || current.WorkerDecisionThroughReviewAcceptance != nil {
		return zero, ErrTaskConflict
	}
	return current, nil
}

func taskCoordinatorBudgetV1(cfg config.Config) (TaskBuilderCoordinatorBudgetV1, error) {
	var z TaskBuilderCoordinatorBudgetV1
	if config.Validate(cfg) != nil || cfg.Budget.MaxTurns < 1 || cfg.Budget.MaxInputTokens < 1 || cfg.Budget.MaxOutputTokens < 1 || cfg.Context.MaxPromptTokens < 1 || !finiteNonnegative(cfg.Budget.MaxCostUSD) || !finiteNonnegative(cfg.Pricing.InputTokenUSD) || !finiteNonnegative(cfg.Pricing.OutputTokenUSD) {
		return z, ErrTaskConflict
	}
	card, e := resolveProviderCard(cfg)
	if e != nil || !card.StreamingUsage {
		return z, ErrTaskConflict
	}
	input := min(cfg.Budget.MaxInputTokens, 24000)
	prompt := min(cfg.Context.MaxPromptTokens, input)
	output := min(cfg.Budget.MaxOutputTokens, 4000)
	if card.MaxOutputTokens > 0 {
		output = min(output, card.MaxOutputTokens)
	}
	if g := cfg.Provider.Generation; g != nil {
		if g.ToolChoice != "" && g.ToolChoice != "none" && g.ToolChoice != "auto" {
			return z, ErrTaskConflict
		}
		if g.MaxOutputTokens != nil {
			output = min(output, *g.MaxOutputTokens)
		}
	}
	wall, e := cfg.WallTime()
	timeout, te := cfg.RequestTimeout()
	seconds := int(min(wall, timeout, builderDraftTimeout) / time.Second)
	if e != nil || te != nil || seconds < 1 || output < 1 || prompt < 1 || card.ValidateBudget(prompt, output) != nil {
		return z, ErrTaskConflict
	}
	if cfg.Budget.MaxCostUSD > 0 && (cfg.Pricing.InputTokenUSD <= 0 || cfg.Pricing.OutputTokenUSD <= 0 || !decimalProbeCostFits(input, output, cfg.Pricing.InputTokenUSD, cfg.Pricing.OutputTokenUSD, cfg.Budget.MaxCostUSD)) {
		return z, ErrTaskConflict
	}
	return TaskBuilderCoordinatorBudgetV1{1, input, prompt, output, seconds, strconv.FormatFloat(cfg.Budget.MaxCostUSD, 'f', -1, 64)}, nil
}

func (service Service) prepareTaskBuilderCoordinatorV1(ctx context.Context, input TaskScope, id TaskID, rev uint64, preset string, prior *TaskBuilderCoordinatorReviewV1) (out TaskBuilderCoordinatorReviewV1, s builderParallelScopeV1, scope TaskScope, err error) {
	if ctx == nil || ctx.Err() != nil {
		return out, s, scope, ErrTaskConflict
	}
	s, scope, err = taskCoordinatorScopeV1(input)
	if err != nil {
		return
	}
	cfg := scope.Config
	if cfg.Provider.Admission != config.ProviderAdmissionRequired || cfg.Provider.Protocol != config.ProtocolOpenAIChatCompletions {
		return out, s, scope, ErrTaskConflict
	}
	if _, err = builderAgentConfig(cfg); err != nil {
		return
	}
	current, err := taskCoordinatorReadTaskV1(ctx, s, scope, id, rev)
	if err != nil {
		return out, s, scope, err
	}
	acceptance, found, e := current.Definition.Contract()
	if e != nil || !found || acceptance.Digest != current.Definition.AcceptanceDigest {
		return out, s, scope, ErrTaskConflict
	}
	intent, e := taskCoordinatorIntentV1(current.Definition.Goal, acceptance.Criteria)
	if e != nil {
		return out, s, scope, e
	}
	row, e := canonicaljson.Fingerprint("yifold.task.coordinator-source.v1", current)
	if e != nil {
		return out, s, scope, e
	}
	budget, e := taskCoordinatorBudgetV1(cfg)
	if e != nil {
		return out, s, scope, e
	}
	// Deliberately conservative bytes+fixed overhead; actual provider usage is checked independently.
	if len(intent)+len(taskCoordinatorInstructionsV1)+256 > budget.MaxPromptTokens {
		return out, s, scope, ErrTaskConflict
	}
	source, e := service.InspectWorkflowBuilderNamedSource(s.scope, preset)
	if e != nil || !taskCoordinatorTextV1(source.Preset) || !taskCoordinatorTextV1(source.Model) || !taskCoordinatorDestinationV1(source.Destination) {
		return out, s, scope, ErrTaskConflict
	}
	admitted, seal, e := checkAdmissionGateSnapshot(s.scope.StateDir, s.hash, cfg)
	if e != nil || !admitted.Admitted {
		return out, s, scope, ErrTaskConflict
	}
	admission, e := canonicaljson.Fingerprint("yifold.task-builder-coordinator.admission.v1", seal)
	if e != nil {
		return out, s, scope, e
	}
	now := time.Now().UTC()
	out = TaskBuilderCoordinatorReviewV1{Mode: taskCoordinatorModeV1, Workspace: s.scope.Workspace, WorkspaceHash: s.hash, ScopeDigest: s.digest, TaskID: id, TaskRevision: rev, TaskDigest: row, AcceptanceDigest: acceptance.Digest, Goal: current.Definition.Goal, Criteria: acceptance.Criteria, Intent: intent, IntentDigest: taskCoordinatorSHA256V1([]byte(intent)), Instructions: taskCoordinatorInstructionsV1, ConfigFingerprint: cfg.Fingerprint(), AdmissionDigest: admission, Preset: source.Preset, Destination: source.Destination, Model: source.Model, Protocol: cfg.Provider.Protocol, Budget: budget, AttemptID: domain.NewAttemptID(), ReviewedAt: now.Format(time.RFC3339Nano), ValidUntil: now.Add(5 * time.Minute).Format(time.RFC3339Nano), DataScope: "只发送明确选中的原目标和完整验收标准（检查名称而非命令内容）、固定无工具草案规则；一次有界模型请求，不发送原任务编号、进度、文件、历史或凭据，不保存、不启动、不验收。"}
	if prior != nil {
		out.AttemptID, out.ReviewedAt, out.ValidUntil = prior.AttemptID, prior.ReviewedAt, prior.ValidUntil
	}
	if !taskCoordinatorAttemptIDV1.MatchString(string(out.AttemptID)) || !taskCoordinatorTimeV1(out, time.Now().UTC()) || !s.unchanged() || ctx.Err() != nil {
		return TaskBuilderCoordinatorReviewV1{}, s, scope, ErrTaskConflict
	}
	out.ReviewDigest, err = taskCoordinatorReviewDigestV1(out)
	return
}

// PreviewTaskBuilderCoordinatorV1 只读当前原任务和准入；不保存、不请求模型。
func (service Service) PreviewTaskBuilderCoordinatorV1(ctx context.Context, scope TaskScope, id TaskID, revision uint64, preset string) (TaskBuilderCoordinatorReviewV1, error) {
	v, _, _, e := service.prepareTaskBuilderCoordinatorV1(ctx, scope, id, revision, preset, nil)
	return v, e
}

// ReadTaskBuilderCoordinatorReviewFileV1 使用既有严格物理文件及规范 DTO 读取边界。
func ReadTaskBuilderCoordinatorReviewFileV1(path, expected string) (TaskBuilderCoordinatorReviewV1, error) {
	return readBuilderParallelReviewFileV1(path, expected, 32*1024, func(v TaskBuilderCoordinatorReviewV1) string { return v.ReviewDigest })
}
func taskCoordinatorGraphV1(d workflow.BuilderDraft) bool {
	n := d.Nodes
	return len(n) == 4 && d.SuggestedIntervalMinutes == 0 && n[0].Kind == "analyse" && n[1].Kind == "analyse" && n[0].Goal != n[1].Goal && len(n[0].DependsOn) == 0 && len(n[1].DependsOn) == 0 && n[2].Kind == "summarize" && slices.Equal(n[2].DependsOn, []string{n[0].ID, n[1].ID}) && n[3].Kind == "human" && slices.Equal(n[3].DependsOn, []string{n[2].ID})
}

type taskCoordinatorProviderV1 struct {
	next   ports.Provider
	review TaskBuilderCoordinatorReviewV1
	guard  func(context.Context) error
	used   atomic.Bool
	usage  *ports.Usage
}

func (p *taskCoordinatorProviderV1) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	r := p.review
	a, ok := ports.CurrentModelAttempt(ctx)
	if !ok || a.RunID != "" || a.ID != r.AttemptID || a.RemainingOutput != r.Budget.MaxOutputTokens || !p.used.CompareAndSwap(false, true) || p.next == nil || p.guard(ctx) != nil || req.Model != r.Model || len(req.Tools) != 0 || len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[0].Content != r.Instructions || req.Messages[1].Role != "user" || req.Messages[1].Content != r.Intent {
		return ErrTaskConflict
	}
	for _, m := range req.Messages {
		if m.ToolCallID != "" || len(m.ToolCalls) != 0 || len(m.ProtocolBlocks) != 0 {
			return ErrTaskConflict
		}
	}
	var bad bool
	e := p.next.Stream(ctx, req, func(ev ports.ModelEvent) error {
		if bad || len(ev.ProtocolBlocks) != 0 || ev.Kind == ports.ToolCallEvent || ev.ToolCall != nil {
			bad = true
			return ErrTaskConflict
		}
		if ev.Kind == ports.UsageEvent {
			u := ev.Usage
			if p.usage != nil || u == nil || u.PromptTokens < 1 || u.PromptTokens > r.Budget.MaxInputTokens || u.PromptTokens > r.Budget.MaxPromptTokens || u.CompletionTokens < 1 || u.CompletionTokens > r.Budget.MaxOutputTokens || u.TotalTokens != u.PromptTokens+u.CompletionTokens {
				bad = true
				return ErrTaskConflict
			}
			copy := *u
			p.usage = &copy
		}
		return emit(ev)
	})
	if e != nil || bad || p.usage == nil {
		return ErrTaskConflict
	}
	return nil
}

// GenerateTaskBuilderCoordinatorV1 消耗原一次审阅，不创建 Task/Run/草案版本或派发 Worker。
func (service Service) GenerateTaskBuilderCoordinatorV1(ctx context.Context, input TaskScope, requested TaskBuilderCoordinatorReviewV1, expected string) (out TaskBuilderCoordinatorCandidateV1, retErr error) {
	if ctx == nil || requested.Mode != taskCoordinatorModeV1 || expected == "" || expected != requested.ReviewDigest {
		return out, ErrTaskConflict
	}
	current, s, scope, e := service.prepareTaskBuilderCoordinatorV1(ctx, input, requested.TaskID, requested.TaskRevision, requested.Preset, &requested)
	if e != nil || !reflect.DeepEqual(current, requested) {
		return out, ErrTaskConflict
	}
	lockPath := workspaceLockPath(s.scope.StateDir, s.hash)
	info, e := os.Lstat(lockPath)
	if e != nil {
		return out, e
	}
	lease, e := lock.AcquireExistingPinned(lockPath, info)
	if e != nil {
		return out, e
	}
	defer func() { retErr = errors.Join(retErr, lease.Release()) }()
	check := func(c context.Context) error {
		st, se := os.Lstat(lockPath)
		if c == nil || c.Err() != nil || se != nil || !os.SameFile(info, st) || !s.unchanged() || rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir) != nil {
			return ErrTaskConflict
		}
		again, ss, _, er := service.prepareTaskBuilderCoordinatorV1(c, input, requested.TaskID, requested.TaskRevision, requested.Preset, &requested)
		if er != nil || ss.digest != s.digest || !reflect.DeepEqual(again, requested) || !taskCoordinatorTimeV1(requested, time.Now().UTC()) {
			return ErrTaskConflict
		}
		return nil
	}
	if e = check(ctx); e != nil {
		return out, e
	}
	h, e := openTaskCoordinatorSendRootV1(s)
	if e != nil {
		return out, e
	}
	defer func() { retErr = errors.Join(retErr, h.close()) }()
	if e = check(ctx); e != nil {
		return out, e
	}
	if e = h.consume(ctx, requested); e != nil {
		return out, e
	}
	guard := func(c context.Context) error {
		if h.verifyClaim(c) != nil || check(c) != nil || h.verifyClaim(c) != nil {
			return ErrTaskConflict
		}
		return nil
	}
	if guard(ctx) != nil {
		return out, ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	// Both the explicit reviewed wall bound and original review expiry limit this call.
	until, _ := time.Parse(time.RFC3339Nano, requested.ValidUntil)
	deadline := time.Now().Add(time.Duration(requested.Budget.MaxWallSeconds) * time.Second)
	if until.Before(deadline) {
		deadline = until
	}
	runCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	runCtx = ports.WithModelAttempt(runCtx, ports.ModelAttempt{ID: requested.AttemptID, RemainingOutput: requested.Budget.MaxOutputTokens})
	svc := (Service{NewProvider: service.NewProvider}).withModelState(s.scope.StateDir)
	var provider ports.Provider
	if service.NewProvider == nil {
		provider, e = svc.providerWithReviewedRequestPolicy(scope.Config, s.scope.Workspace, refuseBuilderRedirect, true, false, nil, modelSendTransport{stateDir: s.scope.StateDir, protocol: requested.Protocol, pinnedRoot: h.sends, guard: guard}, "")
	} else {
		provider, e = svc.providerWithSendPolicy(scope.Config, s.scope.Workspace, refuseBuilderRedirect, true)
	}
	if e != nil {
		return out, ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	p := &taskCoordinatorProviderV1{next: provider, review: requested, guard: guard}
	raw, e := (providerBuilderDrafter{provider: p, model: requested.Model, instructions: requested.Instructions}).DraftWorkflow(runCtx, requested.Intent)
	if e != nil || p.usage == nil || guard(runCtx) != nil {
		return out, ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	review, e := service.PreviewWorkflowBuilder(runCtx, s.scope, requested.Intent, raw)
	if e != nil || !taskCoordinatorGraphV1(review.Draft) {
		return out, ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	candidate, e := service.sealBuilderAgentDraft(runCtx, s.scope, requested.Intent, review)
	if e != nil || !json.Valid(candidate.Proposal) || candidate.Review.IntentDigest != requested.IntentDigest || guard(runCtx) != nil {
		return out, ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	v := TaskBuilderCoordinatorCandidateV1{Source: requested, Candidate: candidate, Usage: *p.usage}
	v.CandidateDigest, e = taskCoordinatorCandidateDigestV1(v)
	if e != nil || h.record(runCtx, v) != nil || guard(runCtx) != nil {
		return out, ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	return v, nil
}
