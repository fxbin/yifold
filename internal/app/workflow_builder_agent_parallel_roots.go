// 独立已审阅Builder双只读根：同原工作区排他租约、真实原Run创建屏障、原号冷查。
// 不允许通用借锁或下游派发。
package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

const builderParallelRootMediaV1 = "application/vnd.yifold.builder-parallel-root-v1+json"

type BuilderAgentParallelRootsReviewV1 struct {
	Workspace   string                                    `json:"workspace"`
	Destination string                                    `json:"destination"`
	Model       string                                    `json:"model"`
	DataScope   string                                    `json:"data_scope"`
	Claim       workflow.BuilderAgentParallelRootsClaimV1 `json:"claim"`
}

// ReadBuilderAgentParallelRootsReviewFileV1 只读明确选择的本机原审阅文件。
// 相邻路径/成员大小写别名、链接、特殊文件或不稳定身份不能代替原记录。
func ReadBuilderAgentParallelRootsReviewFileV1(path, expected string) (BuilderAgentParallelRootsReviewV1, error) {
	return readBuilderParallelReviewFileV1(path, expected, 32*1024, func(v BuilderAgentParallelRootsReviewV1) string { return v.Claim.ReviewDigest })
}
func ReadBuilderAgentParallelJoinReviewFileV1(path, expected string) (BuilderAgentParallelJoinReviewV1, error) {
	return readBuilderParallelReviewFileV1(path, expected, 256*1024, func(v BuilderAgentParallelJoinReviewV1) string { return v.Claim.ReviewDigest })
}
func ReadBuilderAgentParallelHumanReviewFileV1(path, expected string) (BuilderAgentParallelHumanReviewV1, error) {
	return readBuilderParallelReviewFileV1(path, expected, 256*1024, func(v BuilderAgentParallelHumanReviewV1) string { return v.Decision.ReviewDigest })
}
func readBuilderParallelReviewFileV1[T any](path, expected string, maxBytes int64, digest func(T) string) (T, error) {
	var zero T
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !contract.ValidEvidenceDigest(expected) {
		return zero, workflow.ErrConflict
	}
	parent, parentInfo, e := reviewedSkillPhysicalDirectory(filepath.Dir(path))
	if e != nil || parent != filepath.Dir(path) {
		return zero, workflow.ErrConflict
	}
	root, e := os.OpenRoot(parent)
	if e != nil {
		return zero, e
	}
	defer root.Close()
	actual, e := root.Stat(".")
	if e != nil || !os.SameFile(parentInfo, actual) {
		return zero, workflow.ErrConflict
	}
	name := filepath.Base(path)
	before, e := root.Lstat(name)
	if e != nil || !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > maxBytes {
		return zero, workflow.ErrConflict
	}
	f, e := hostctrl.OpenReceipt(root, name)
	if e != nil {
		return zero, e
	}
	opened, e := f.Stat()
	if e != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		_ = f.Close()
		return zero, workflow.ErrConflict
	}
	raw, e := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if e = errors.Join(e, f.Close()); e != nil || int64(len(raw)) != before.Size() || !utf8.Valid(raw) {
		return zero, workflow.ErrConflict
	}
	after, e := root.Lstat(name)
	if e != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) ||
		!reviewedSkillSameDirectory(parent, parentInfo) {
		return zero, workflow.ErrConflict
	}
	normalized, e := canonicaljson.Marshal(json.RawMessage(raw))
	if e != nil {
		return zero, workflow.ErrConflict
	}
	var out T
	if json.Unmarshal(normalized, &out) != nil || digest(out) != expected {
		return zero, workflow.ErrConflict
	}
	canonical, e := canonicaljson.Marshal(out)
	if e != nil || !bytes.Equal(canonical, normalized) {
		return zero, workflow.ErrConflict
	}
	return out, nil
}

type BuilderAgentParallelRootViewV1 struct {
	StepID         string       `json:"step_id"`
	RunID          domain.RunID `json:"run_id"`
	Status         string       `json:"status"`
	Sequence       uint64       `json:"sequence,omitempty"`
	EventHash      string       `json:"event_hash,omitempty"`
	ModelAttempts  int          `json:"model_attempts"`
	Reads          int          `json:"reads"`
	ResponseDigest string       `json:"response_digest,omitempty"`
}

type BuilderAgentParallelRootsViewV1 struct {
	WorkflowID    workflow.ID                       `json:"workflow_id"`
	WorkspaceHash string                            `json:"workspace_hash"`
	ReviewDigest  string                            `json:"review_digest"`
	Status        string                            `json:"status"`
	Roots         [2]BuilderAgentParallelRootViewV1 `json:"roots"`
}

type builderParallelScopeV1 struct {
	scope                    WorkflowScope
	hash, digest             string
	workspaceInfo, stateInfo os.FileInfo
}

func resolveBuilderParallelScopeV1(input WorkflowScope) (builderParallelScopeV1, error) {
	var out builderParallelScopeV1
	w, wi, e := reviewedSkillPhysicalDirectory(input.Workspace)
	if e != nil || w != input.Workspace {
		return out, workflow.ErrConflict
	}
	s, si, e := reviewedSkillPhysicalDirectory(input.StateDir)
	if e != nil || s != input.StateDir {
		return out, workflow.ErrConflict
	}
	scope, hash, e := input.resolve()
	if e != nil || scope.Workspace != w || scope.StateDir != s || requireStateOutsideWorkspace(w, s, "parallel Builder requires separate state") != nil {
		return out, workflow.ErrConflict
	}
	wp, e := builderParallelPhysicalIdentityV1(wi)
	if e != nil {
		return out, e
	}
	sp, e := builderParallelPhysicalIdentityV1(si)
	if e != nil {
		return out, e
	}
	dg, e := canonicaljson.Fingerprint("yifold.builder-parallel-scope.v1", struct{ Workspace, State, Hash, WorkspaceIdentity, StateIdentity string }{w, s, hash, wp, sp})
	if e != nil {
		return out, e
	}
	return builderParallelScopeV1{scope, hash, dg, wi, si}, nil
}
func (s builderParallelScopeV1) unchanged() bool {
	return reviewedSkillSameDirectory(s.scope.Workspace, s.workspaceInfo) && reviewedSkillSameDirectory(s.scope.StateDir, s.stateInfo)
}

func builderParallelConfigV1(base config.Config) (config.Config, error) {
	return builderParallelConfigWithBudgetV1(base, nil)
}

func builderParallelConfigWithBudgetV1(base config.Config, budget *workflow.BuilderAgentParallelBudgetV1) (config.Config, error) {
	cfg, e := builderAgentConfig(base)
	if e != nil || base.Provider.Admission != config.ProviderAdmissionRequired {
		return config.Config{}, workflow.ErrConflict
	}
	// Tighten, never increase an already smaller cap.
	if cfg.Budget.MaxTurns <= 0 || cfg.Budget.MaxToolCalls <= 0 {
		return config.Config{}, workflow.ErrConflict
	}
	if budget == nil {
		cfg.Budget.MaxTurns = min(cfg.Budget.MaxTurns, 2)
		cfg.Budget.MaxToolCalls = min(cfg.Budget.MaxToolCalls, 2)
	} else {
		// 本次完整预留须落在明确总上限内，并且不得抬高原配置的限额。
		if budget.RootMaxTurns < 1 || budget.RootMaxTurns > 4 || budget.RootMaxToolCalls < 1 || budget.RootMaxToolCalls > 6 ||
			budget.TotalMaxModelRequests < uint64(2*budget.RootMaxTurns+1) || budget.TotalMaxModelRequests > 9 || budget.CueVersion < 0 || budget.CueVersion > 1 ||
			budget.RootMaxTurns > base.Budget.MaxTurns || budget.RootMaxToolCalls > base.Budget.MaxToolCalls ||
			budget.RootMaxTurns > cfg.Budget.MaxTurns || budget.RootMaxToolCalls > cfg.Budget.MaxToolCalls {
			return config.Config{}, workflow.ErrConflict
		}
		cfg.Budget.MaxTurns = budget.RootMaxTurns
		cfg.Budget.MaxToolCalls = budget.RootMaxToolCalls
	}
	wall, e := cfg.WallTime()
	if e != nil || wall < time.Second {
		return config.Config{}, workflow.ErrConflict
	}
	cfg.Budget.MaxWallTime = (min(wall, 180*time.Second) / time.Second * time.Second).String()
	cfg.Context.AutoCompact = false
	return cfg, config.Validate(cfg)
}
func builderParallelAdmissionV1(s builderParallelScopeV1, worker config.Config) (string, error) {
	a, base, e := checkAdmissionGateSnapshot(s.scope.StateDir, s.hash, s.scope.Config)
	if e != nil || !a.Admitted {
		return "", workflow.ErrConflict
	}
	b, derived, e := checkAdmissionGateSnapshot(s.scope.StateDir, s.hash, worker)
	if e != nil || !b.Admitted {
		return "", workflow.ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.builder-parallel-admission.v1", struct{ Base, Worker admissionCheckSeal }{base, derived})
}
func (service Service) prepareBuilderParallelRootsV1(ctx context.Context, input WorkflowScope, sel BuilderAgentSelection, prior *workflow.BuilderAgentParallelRootsClaimV1, auto bool) (BuilderAgentParallelRootsReviewV1, builderParallelScopeV1, config.Config, error) {
	var z BuilderAgentParallelRootsReviewV1
	if ctx == nil || !auto && sel.ParallelBudget != nil || prior != nil && ((prior.AutoJoin != nil) != auto || !reflect.DeepEqual(prior.Budget, sel.ParallelBudget)) {
		return z, builderParallelScopeV1{}, config.Config{}, workflow.ErrConflict
	}
	s, e := resolveBuilderParallelScopeV1(input)
	if e != nil {
		return z, s, config.Config{}, e
	}
	// 仅专用自动汇合入口解释限额；通用图审阅维持原合同。
	graphSelection := sel
	graphSelection.ParallelBudget = nil
	_, _, _, e = service.prepareBuilderAgent(ctx, s.scope, graphSelection)
	if e != nil {
		return z, s, config.Config{}, e
	}
	source, e := service.InspectWorkflowBuilderNamedSource(s.scope, sel.Preset)
	if e != nil {
		return z, s, config.Config{}, e
	}
	version, e := service.ReadWorkflowBuilderVersion(ctx, s.scope, sel.DraftID, sel.Revision)
	if e != nil {
		return z, s, config.Config{}, e
	}
	cfg, e := builderParallelConfigWithBudgetV1(s.scope.Config, sel.ParallelBudget)
	if e != nil {
		return z, s, cfg, e
	}
	ad, e := builderParallelAdmissionV1(s, cfg)
	if e != nil {
		return z, s, cfg, e
	}
	wall, _ := cfg.WallTime()
	now := time.Now().UTC()
	c := workflow.BuilderAgentParallelRootsClaimV1{LaunchID: sel.LaunchID, DraftID: sel.DraftID, DraftRevision: sel.Revision, DraftDigest: version.Review.Digest, IntentDigest: version.Review.IntentDigest, Draft: version.Review.Draft, ScopeDigest: s.digest, ConfigFingerprint: s.scope.Config.Fingerprint(), WorkerConfigFingerprint: cfg.Fingerprint(), AdmissionDigest: ad, ProviderPreset: source.Preset, ReviewedAt: now.Format(time.RFC3339Nano), ValidUntil: now.Add(5 * time.Minute).Format(time.RFC3339Nano), MaxWallSeconds: int(wall / time.Second)}
	if sel.ParallelBudget != nil {
		budget := *sel.ParallelBudget
		c.Budget = &budget
	}
	if len(c.Draft.Nodes) != 4 {
		return z, s, cfg, workflow.ErrConflict
	}
	if prior != nil {
		c.ReviewedAt, c.ValidUntil = prior.ReviewedAt, prior.ValidUntil
	}
	for i := range c.Claims {
		n := c.Draft.Nodes[i]
		root := workflow.BuilderAgentParallelRootClaimV1{StepID: n.ID, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), GoalDigest: workflow.BuilderAgentParallelGoalDigestV1(n.Goal), Allowance: uint64(cfg.Budget.MaxTurns)}
		if prior != nil {
			root.RunID, root.CreationEventID, root.SessionID = prior.Claims[i].RunID, prior.Claims[i].CreationEventID, prior.Claims[i].SessionID
		}
		c.Claims[i] = root
	}
	// 旧手工预览不把已保留的自动授权当作新手工领取。
	if prior == nil {
		st, err := openWorkflowStoreReadOnly(s.scope.StateDir, s.hash)
		if err != nil {
			// 保存的 Builder 草案与实例使用独立数据库；首个预览可以确实没有实例库。
			// 不把悬空别名或其它读取错误误当作可用槽。
			_, le := os.Lstat(workflowDBPath(s.scope.StateDir, s.hash))
			if !errors.Is(err, ErrWorkflowNotFound) || !errors.Is(le, os.ErrNotExist) {
				return z, s, cfg, err
			}
		} else {
			existing, err := st.ReadBuilderAgentParallelRootsV1(ctx, s.hash, c.LaunchID)
			closeErr := st.Close()
			if closeErr != nil || err == nil && existing.Claim.AutoJoin != nil || auto && !errors.Is(err, sql.ErrNoRows) {
				return z, s, cfg, workflow.ErrConflict
			}
		}
	}
	dataScope := "仅原工作区只读文件与两个独立目标可发送；每根最多2次逻辑请求，不写/执行/委派，不自动派发后续节点。"
	if auto {
		reviewed, err := time.Parse(time.RFC3339Nano, c.ReviewedAt)
		if err != nil {
			return z, s, cfg, workflow.ErrConflict
		}
		node := c.Draft.Nodes[2]
		join := workflow.BuilderAgentParallelRootClaimV1{StepID: node.ID, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), GoalDigest: workflow.BuilderAgentParallelGoalDigestV1(node.Goal), Allowance: 1}
		if prior != nil {
			join.RunID, join.CreationEventID, join.SessionID = prior.AutoJoin.Join.RunID, prior.AutoJoin.Join.CreationEventID, prior.AutoJoin.Join.SessionID
		}
		c.AutoJoin = &workflow.BuilderAgentParallelAutoJoinPermitV1{
			Mode: workflow.BuilderAgentParallelAutoJoinModeV1, AllowOriginalRootAnswers: true,
			Deadline:              reviewed.Add(time.Duration(c.MaxWallSeconds) * time.Second).UTC().Format(time.RFC3339Nano),
			TotalMaxModelRequests: c.Claims[0].Allowance + c.Claims[1].Allowance + 1, Join: join,
		}
		dataScope = "仅原工作区只读文件与两个独立目标可发送；本次明确同意在原截止时间内，把两根实际成功且已核验的有界结果（不可信数据）及原汇合目标自动发送至同一审阅模型一次；总逻辑请求不超过审阅额度，失败、未知或过期即停，不写/执行/委派、不自动接受或创建任务。"
		if c.Budget != nil {
			dataScope += fmt.Sprintf("每根最多%d轮、%d次工具调用；总请求上限%d次，本次完整预留%d次（含一次禁止工具执行的汇合）。", c.Budget.RootMaxTurns, c.Budget.RootMaxToolCalls, c.Budget.TotalMaxModelRequests, c.AutoJoin.TotalMaxModelRequests)
			if builderParallelBudgetCueEnabledV1(c) {
				dataScope += "每轮请求附加宿主剩余额度提示，仍以原硬上限和只读权限为准；最后一轮建议直接回答。"
			}
		}
	}
	c.ReviewDigest, e = workflow.BuilderAgentParallelReviewDigestV1(s.hash, c)
	if e != nil {
		return z, s, cfg, e
	}
	if _, e = workflow.NewBuilderAgentParallelRootsEventV1(s.hash, c, now); e != nil || !s.unchanged() || ctx.Err() != nil {
		return z, s, cfg, workflow.ErrConflict
	}
	return BuilderAgentParallelRootsReviewV1{s.scope.Workspace, source.Destination, source.Model, dataScope, c}, s, cfg, nil
}
func (service Service) PreviewBuilderAgentParallelRootsV1(ctx context.Context, scope WorkflowScope, sel BuilderAgentSelection) (BuilderAgentParallelRootsReviewV1, error) {
	v, _, _, e := service.prepareBuilderParallelRootsV1(ctx, scope, sel, nil, false)
	return v, e
}

type builderParallelRootLinkV1 struct {
	WorkflowID   workflow.ID                              `json:"workflow_id"`
	ClaimHash    string                                   `json:"claim_hash"`
	ReviewDigest string                                   `json:"review_digest"`
	Root         workflow.BuilderAgentParallelRootClaimV1 `json:"root"`
}

func builderParallelLink(r workflow.BuilderAgentParallelRootsReservationV1, i int) builderParallelRootLinkV1 {
	return builderParallelRootLinkV1{r.WorkflowID, r.Event.EventHash, r.Claim.ReviewDigest, r.Claim.Claims[i]}
}

// 原 Journal 是唯一 Run 事实源。不存在不代表未发送；只允许保守 reserved。
func validateBuilderParallelRootV1(s builderParallelScopeV1, r workflow.BuilderAgentParallelRootsReservationV1, i int, events []domain.Event) (BuilderAgentParallelRootViewV1, domain.RunProjection, error) {
	root := r.Claim.Claims[i]
	out := BuilderAgentParallelRootViewV1{StepID: root.StepID, RunID: root.RunID, Status: "reserved_unconfirmed"}
	if len(events) == 0 {
		return out, domain.RunProjection{}, nil
	}
	bad := func() (BuilderAgentParallelRootViewV1, domain.RunProjection, error) {
		return out, domain.RunProjection{}, ErrStateCorrupt
	}
	p, e := domain.Replay(events)
	first := events[0]
	if e != nil || first.Type != domain.EventRunCreated || first.EventID != root.CreationEventID || p.ID != root.RunID || p.WorkspaceHash != s.hash || p.Workspace != s.scope.Workspace || p.SessionID != root.SessionID || p.ParentRunID != "" || p.PrevRunID != "" || p.ForkSource != nil || p.ConfigFingerprint != r.Claim.WorkerConfigFingerprint || p.Task != r.Claim.Draft.Nodes[i].Goal || p.LastMutationSeq != 0 || len(p.Children) != 0 {
		return bad()
	}
	var c struct {
		TaskRef *contract.Ref   `json:"task_ref"`
		Limit   uint64          `json:"workflow_max_model_requests"`
		Prior   json.RawMessage `json:"prior_context_ref"`
	}
	if json.Unmarshal(first.Payload, &c) != nil || c.TaskRef == nil || c.TaskRef.MediaType != builderParallelRootMediaV1 || c.Limit != root.Allowance || len(c.Prior) != 0 {
		return bad()
	}
	raw, e := (&artifact.Store{Root: manifestArtifactRoot(s.scope.StateDir, s.hash)}).OpenBounded(*c.TaskRef, 8192)
	expected, ee := canonicaljson.Marshal(builderParallelLink(r, i))
	if e != nil || ee != nil || int64(len(raw)) != c.TaskRef.Bytes || !bytes.Equal(raw, expected) || checkFrozenRunContract(events, s.scope.StateDir, s.hash) != nil {
		return bad()
	}
	startedTools, openedTurns := 0, 0
	for _, ev := range events {
		switch ev.Type {
		case domain.EventTurnOpened:
			openedTurns++
		case domain.EventModelRequestStarted:
			out.ModelAttempts++
		case domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventOperationReconciled:
			return bad()
		case domain.EventOperationStarted, domain.EventOperationSucceeded:
			var body struct {
				ToolName        string `json:"tool_name"`
				SideEffectClass string `json:"side_effect_class"`
			}
			if json.Unmarshal(ev.Payload, &body) != nil || !builderParallelToolV1(body.ToolName) || (ev.Type == domain.EventOperationStarted && body.SideEffectClass != "none") {
				return bad()
			}
			if ev.Type == domain.EventOperationStarted {
				startedTools++
			} else {
				out.Reads++
			}
		}
	}
	if uint64(out.ModelAttempts) > root.Allowance || r.Claim.Budget != nil && (openedTurns > r.Claim.Budget.RootMaxTurns || startedTools > r.Claim.Budget.RootMaxToolCalls || out.Reads > r.Claim.Budget.RootMaxToolCalls) {
		return bad()
	}
	last := events[len(events)-1]
	out.Sequence, out.EventHash = last.Seq, last.EventHash
	switch p.State {
	case domain.RunCompleted:
		if last.Type != domain.EventRunCompleted || p.LastAssistantMessage == "" || len(p.LastAssistantMessage) > 32*1024 || p.PendingApproval != nil || p.PendingOperation != nil || checkRunArtifactReferences(events, s.scope.StateDir, s.hash) != nil {
			return bad()
		}
		out.Status, out.ResponseDigest = "succeeded", workflow.BuilderAgentParallelGoalDigestV1(p.LastAssistantMessage)
	case domain.RunFailed:
		out.Status = "failed"
	case domain.RunCancelled:
		out.Status = "cancelled"
	default:
		out.Status = "run_unconfirmed"
	}
	return out, p, nil
}
func builderParallelToolV1(n string) bool {
	return n == "read_file" || n == "list_files" || n == "search_text"
}

func (service Service) ReadBuilderAgentParallelRootsV1(ctx context.Context, input WorkflowScope, launch string) (BuilderAgentParallelRootsViewV1, error) {
	var out BuilderAgentParallelRootsViewV1
	s, e := resolveBuilderParallelScopeV1(input)
	if e != nil {
		return out, e
	}
	store, e := openWorkflowStoreReadOnly(s.scope.StateDir, s.hash)
	if e != nil {
		return out, e
	}
	defer store.Close()
	r, e := store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, launch)
	if e != nil || r.Claim.ScopeDigest != s.digest {
		return out, workflow.ErrConflict
	}
	out.WorkflowID, out.WorkspaceHash, out.ReviewDigest, out.Status = r.WorkflowID, s.hash, r.Claim.ReviewDigest, "unconfirmed"
	j, e := openReadOnlyJournalContext(ctx, s.scope.StateDir, s.hash)
	for i, root := range r.Claim.Claims {
		out.Roots[i] = BuilderAgentParallelRootViewV1{StepID: root.StepID, RunID: root.RunID, Status: "reserved_unconfirmed"}
	}
	if e == nil {
		defer j.Close()
		for i, root := range r.Claim.Claims {
			events, err := j.Load(ctx, root.RunID)
			if err != nil {
				return out, err
			}
			v, _, err := validateBuilderParallelRootV1(s, r, i, events)
			if err != nil {
				return out, err
			}
			out.Roots[i] = v
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return out, e
	}
	again, e := store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, launch)
	if e != nil || again.Event.EventHash != r.Event.EventHash || !s.unchanged() || ctx.Err() != nil {
		return BuilderAgentParallelRootsViewV1{}, workflow.ErrConflict
	}
	if out.Roots[0].Status == "succeeded" && out.Roots[1].Status == "succeeded" {
		out.Status = "roots_succeeded"
	} else if slices.Contains([]string{"failed", "cancelled"}, out.Roots[0].Status) && slices.Contains([]string{"failed", "cancelled", "succeeded"}, out.Roots[1].Status) || slices.Contains([]string{"failed", "cancelled"}, out.Roots[1].Status) && out.Roots[0].Status == "succeeded" {
		out.Status = "roots_stopped"
	}
	return out, nil
}

// The following permit is private to a single exact two-member live call.
type builderParallelWaveV1 struct {
	s                       builderParallelScopeV1
	cfg                     config.Config
	reservation             workflow.BuilderAgentParallelRootsReservationV1
	store                   *workflowsqlite.Store
	lease                   *lock.Lock
	lockInfo                os.FileInfo
	host                    *builderAutoJoinHostWitnessV1
	mu, assemblyMu          sync.Mutex
	active                  bool
	members                 [2]*builderParallelMemberV1
	booted, bound           [2]bool
	bootsReady, boundsReady chan struct{}
}
type builderParallelMemberV1 struct {
	wave  *builderParallelWaveV1
	index int
}

func (w *builderParallelWaveV1) verify(ctx context.Context) error {
	w.mu.Lock()
	active := w.active && w.lease != nil
	w.mu.Unlock()
	st, e := os.Lstat(workspaceLockPath(w.s.scope.StateDir, w.s.hash))
	if !active || e != nil || !os.SameFile(w.lockInfo, st) || !w.s.unchanged() || ctx.Err() != nil || !builderParallelAutoGrantLiveV1(ctx, w.reservation.Claim) {
		return workflow.ErrConflict
	}
	r, e := w.store.ReadBuilderAgentParallelRootsV1(ctx, w.s.hash, w.reservation.Claim.LaunchID)
	if e != nil || r.Event.EventHash != w.reservation.Event.EventHash || r.Join != nil {
		return workflow.ErrConflict
	}
	ad, e := builderParallelAdmissionV1(w.s, w.cfg)
	if e != nil || ad != r.Claim.AdmissionDigest {
		return workflow.ErrConflict
	}
	if r.Claim.AutoJoin != nil && (!builderParallelAutoSavedDraftV1(ctx, w.s, r.Claim) || !builderParallelAutoAnchorLiveV1(ctx, w.s, w.lockInfo, r.Claim)) {
		return workflow.ErrConflict
	}
	return builderAutoJoinHostAllowedV1(ctx, w.s, r.Claim, w.host)
}

// 只对原审阅中明确选择版本化宿主剩余额度提示的自动汇合根生效。
func builderParallelBudgetCueEnabledV1(c workflow.BuilderAgentParallelRootsClaimV1) bool {
	return c.AutoJoin != nil && c.Budget != nil && c.Budget.CueVersion == 1
}

func (p *builderParallelMemberV1) budgetCueEnabled() bool {
	return builderParallelBudgetCueEnabledV1(p.wave.reservation.Claim)
}

func (p *builderParallelMemberV1) claim() workflow.BuilderAgentParallelRootClaimV1 {
	return p.wave.reservation.Claim.Claims[p.index]
}
func (p *builderParallelMemberV1) checkScope(workspace, state, hash string, cfg config.Config) error {
	w := p.wave
	if p.index < 0 || p.index > 1 || w.members[p.index] != p || workspace != w.s.scope.Workspace || state != w.s.scope.StateDir || hash != w.s.hash || cfg.Fingerprint() != w.cfg.Fingerprint() {
		return workflow.ErrConflict
	}
	return w.verify(context.Background())
}
func (p *builderParallelMemberV1) validateOptions(o RunOptions) error {
	w, c := p.wave, p.claim()
	if o.Task != w.reservation.Claim.Draft.Nodes[p.index].Goal || o.PreassignedRunID != c.RunID || o.SessionID != c.SessionID || o.ParentRunID != "" || o.PrevRunID != "" || len(o.ParentTools) != 0 || o.RequireSessionTail || o.ForkSource != nil || o.PriorContext != "" || o.PriorContextRef != nil || o.personalMemoryContext || o.Steering != nil || o.Acceptance != nil || o.workflowScript != nil || o.workflowLink != nil || o.taskParallelV2 != nil || o.sideAdmissionStateDir != nil || !o.DisableUserInstructions {
		return workflow.ErrConflict
	}
	return p.checkScope(o.Workspace, o.StateDir, w.s.hash, o.Config)
}
func (p *builderParallelMemberV1) assembleBoot(s Service, o RunOptions) (*Boot, error) {
	w := p.wave
	w.assemblyMu.Lock()
	defer w.assemblyMu.Unlock()
	return s.assembleBootWithWaveScope(o.Workspace, o.StateDir, o.Config, o.OnEvent, false, p)
}
func (p *builderParallelMemberV1) barrier(ctx context.Context, bound bool) error {
	w := p.wave
	w.mu.Lock()
	arr, ch := &w.booted, w.bootsReady
	if bound {
		arr, ch = &w.bound, w.boundsReady
	}
	if arr[p.index] {
		w.mu.Unlock()
		return workflow.ErrConflict
	}
	arr[p.index] = true
	if arr[0] && arr[1] {
		close(ch)
	}
	w.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-ch:
		return w.verify(ctx)
	}
}
func (p *builderParallelMemberV1) validateActive(ctx context.Context, b *Boot, active []domain.RunProjection) error {
	w := p.wave
	for _, projection := range active {
		i := 1 - p.index
		if projection.ID != w.reservation.Claim.Claims[i].RunID {
			return ErrActiveRun
		}
		events, e := b.Journal.Load(ctx, projection.ID)
		if e != nil {
			return e
		}
		v, _, e := validateBuilderParallelRootV1(w.s, w.reservation, i, events)
		if e != nil || v.Sequence == 0 {
			return ErrActiveRun
		}
	}
	return nil
}
func (p *builderParallelMemberV1) storeLink(ctx context.Context, b *Boot) (contract.Ref, error) {
	if e := p.wave.verify(ctx); e != nil {
		return contract.Ref{}, e
	}
	raw, e := canonicaljson.Marshal(builderParallelLink(p.wave.reservation, p.index))
	if e != nil {
		return contract.Ref{}, e
	}
	ref, err := b.Artifacts.Put(raw, builderParallelRootMediaV1)
	ref.TruncatedPreview = ""
	return ref, err
}
func (p *builderParallelMemberV1) bindCreated(ctx context.Context, b *Boot, first domain.Event) error {
	w := p.wave
	events, e := b.Journal.Load(ctx, first.RunID)
	if e != nil || len(events) != 1 || events[0].EventHash != first.EventHash {
		return workflow.ErrConflict
	}
	v, _, e := validateBuilderParallelRootV1(w.s, w.reservation, p.index, events)
	if e != nil || v.Sequence != 1 {
		return workflow.ErrConflict
	}
	return p.barrier(ctx, true)
}

type builderParallelProviderV1 struct {
	member *builderParallelMemberV1
	next   ports.Provider
}

func (p builderParallelProviderV1) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	w := p.member.wave
	w.mu.Lock()
	bound := w.bound[0] && w.bound[1]
	w.mu.Unlock()
	if !bound || req.Model != w.cfg.Provider.Model || len(req.Tools) != 3 || p.next == nil || w.verify(ctx) != nil {
		return workflow.ErrConflict
	}
	seen := map[string]bool{}
	for _, tool := range req.Tools {
		if !builderParallelToolV1(tool.Name) || seen[tool.Name] {
			return workflow.ErrConflict
		}
		seen[tool.Name] = true
	}
	return p.next.Stream(ctx, req, emit)
}

func (service Service) StartBuilderAgentParallelRootsV1(ctx context.Context, input WorkflowScope, requested BuilderAgentParallelRootsReviewV1, expected string, sink EventSink) (BuilderAgentParallelRootsViewV1, error) {
	return service.startBuilderParallelRootsV1(ctx, input, requested, expected, sink, nil, nil)
}

// after is an in-process continuation on this very lease and original claim.
// It is never supplied by a public caller or reconstructed from storage.
func (service Service) startBuilderParallelRootsV1(ctx context.Context, input WorkflowScope, requested BuilderAgentParallelRootsReviewV1, expected string, sink EventSink, host *builderAutoJoinHostWitnessV1, after func(context.Context, *builderParallelWaveV1, EventSink) error) (out BuilderAgentParallelRootsViewV1, retErr error) {
	c := requested.Claim
	auto := after != nil
	if ctx == nil || (c.AutoJoin != nil) != auto || host != nil && !auto {
		return out, workflow.ErrConflict
	}
	if expected == "" || expected != c.ReviewDigest {
		return out, workflow.ErrConflict
	}
	sel := BuilderAgentSelection{DraftID: c.DraftID, Revision: c.DraftRevision, Preset: c.ProviderPreset, LaunchID: c.LaunchID, ParallelBudget: c.Budget}
	review, s, cfg, e := service.prepareBuilderParallelRootsV1(ctx, input, sel, &c, auto)
	if e != nil || !reflect.DeepEqual(review, requested) {
		return out, workflow.ErrConflict
	}
	if e = rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir); e != nil {
		return out, e
	}
	path := workspaceLockPath(s.scope.StateDir, s.hash)
	info, e := os.Lstat(path)
	if e != nil {
		return out, e
	}
	lease, e := lock.AcquireExistingPinned(path, info)
	if e != nil {
		return out, e
	}
	defer func() { retErr = errors.Join(retErr, lease.Release()) }()
	// A detached slot reserves this exact launch before any foreground
	// root claim. The original workspace lease serializes reservation and
	// consumption with both the manual and automatic foreground entries.
	if e = builderAutoJoinHostAllowedV1(ctx, s, c, host); e != nil {
		return out, e
	}
	// No existing active run or reserved identity may be borrowed by this wave.
	if j, e := openReadOnlyJournalContext(ctx, s.scope.StateDir, s.hash); e == nil {
		active, aerr := j.NonTerminalRuns(ctx, s.hash)
		ids := append([]workflow.BuilderAgentParallelRootClaimV1(nil), c.Claims[:]...)
		if auto {
			ids = append(ids, c.AutoJoin.Join)
		}
		for _, root := range ids {
			events, err := j.Load(ctx, root.RunID)
			if err != nil || len(events) != 0 {
				aerr = workflow.ErrConflict
			}
		}
		closeErr := j.Close()
		if aerr != nil || closeErr != nil || len(active) != 0 {
			return out, errors.Join(ErrActiveRun, aerr, closeErr)
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return out, e
	}
	review, again, _, e := service.prepareBuilderParallelRootsV1(ctx, input, sel, &c, auto)
	if e != nil || !reflect.DeepEqual(review, requested) || again.digest != s.digest || !s.unchanged() {
		return out, workflow.ErrConflict
	}
	currentLock, lockErr := os.Lstat(path)
	if lockErr != nil || !os.SameFile(info, currentLock) || !s.unchanged() || rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir) != nil {
		return out, workflow.ErrConflict
	}
	store, e := workflowsqlite.Open(workflowDBPath(s.scope.StateDir, s.hash))
	if e != nil {
		return out, e
	}
	defer store.Close()
	if e = builderAutoJoinHostAllowedV1(ctx, s, c, host); e != nil {
		return out, e
	}
	receipt, e := store.ClaimBuilderAgentParallelRootsV1(ctx, s.hash, c, expected)
	if e != nil || !receipt.Confirmed {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	r, e := store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, c.LaunchID)
	if e != nil || r.Event.EventHash != receipt.Attempted.EventHash {
		return out, workflow.ErrConflict
	}
	w := &builderParallelWaveV1{s: s, cfg: cfg, reservation: r, store: store, lease: lease, lockInfo: info, host: host, active: true, bootsReady: make(chan struct{}), boundsReady: make(chan struct{})}
	for i := range w.members {
		w.members[i] = &builderParallelMemberV1{wave: w, index: i}
	}
	validUntil, _ := time.Parse(time.RFC3339Nano, c.ValidUntil)
	deadline := r.Event.OccurredAt.Add(time.Duration(c.MaxWallSeconds) * time.Second)
	if validUntil.Before(deadline) {
		deadline = validUntil
	}
	if auto {
		deadline, e = workflow.BuilderAgentParallelAutoJoinDeadlineV1(c)
		if e != nil {
			return out, e
		}
	}
	runCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if e = builderAutoJoinHostAllowedV1(runCtx, s, c, host); e != nil {
		return out, e
	}
	var wg sync.WaitGroup
	var errs [2]error
	var sinkMu sync.Mutex
	if sink != nil {
		original := sink
		sink = func(ev domain.Event) { sinkMu.Lock(); defer sinkMu.Unlock(); original(ev) }
	}
	for i, p := range w.members {
		wg.Add(1)
		go func(i int, p *builderParallelMemberV1) {
			defer wg.Done()
			runner := Service{NewProvider: func(actual config.Config) (ports.Provider, error) {
				if actual.Fingerprint() != cfg.Fingerprint() || w.verify(runCtx) != nil {
					return nil, workflow.ErrConflict
				}
				providerService := (Service{NewProvider: service.NewProvider}).withModelState(s.scope.StateDir)
				var next ports.Provider
				var e error
				if service.NewProvider == nil {
					// Existing actual send adapter records its one-time wire intent,
					// then rechecks the original claim, lease and admission at RoundTrip.
					transport := modelSendTransport{stateDir: s.scope.StateDir, protocol: actual.Provider.Protocol, guard: w.verify}
					next, e = providerService.providerWithReviewedRequestPolicy(actual, s.scope.Workspace, refuseBuilderRedirect, true, false, nil, transport, "")
				} else {
					// Trusted fixture substitute: only Stream-edge guard is proven by
					// the injected transport acceptance, not production wire adapter.
					next, e = providerService.providerWithSendPolicy(actual, s.scope.Workspace, refuseBuilderRedirect, true)
				}
				if e != nil {
					return nil, e
				}
				return builderParallelProviderV1{p, next}, nil
			}}
			root := p.claim()
			_, errs[i] = runner.run(runCtx, RunOptions{Task: c.Draft.Nodes[i].Goal, Workspace: s.scope.Workspace, StateDir: s.scope.StateDir, Config: cfg, OnEvent: sink, DisableUserInstructions: true, PreassignedRunID: root.RunID, SessionID: root.SessionID, builderParallelRoot: p}, nil)
			if errs[i] != nil {
				cancel()
			}
		}(i, p)
	}
	wg.Wait()
	w.mu.Lock()
	w.active = false
	w.mu.Unlock()
	var afterErr error
	if auto && errs[0] == nil && errs[1] == nil {
		if !builderParallelAutoGrantLiveV1(runCtx, c) {
			afterErr = workflow.ErrConflict
		} else {
			afterErr = after(runCtx, w, sink)
		}
	}
	readCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer stop()
	out, e = service.ReadBuilderAgentParallelRootsV1(readCtx, input, c.LaunchID)
	return out, errors.Join(errs[0], errs[1], afterErr, e)
}

// Cancellation uses only original existing Run and exact head; no model or retry.
func (service Service) CancelBuilderAgentParallelRootV1(ctx context.Context, input WorkflowScope, launch string, run domain.RunID, seq uint64, head, reason string) (BuilderAgentParallelRootsViewV1, error) {
	var out BuilderAgentParallelRootsViewV1
	if seq == 0 || head == "" || reason == "" {
		return out, workflow.ErrConflict
	}
	s, e := resolveBuilderParallelScopeV1(input)
	if e != nil {
		return out, e
	}
	store, e := openWorkflowStoreReadOnly(s.scope.StateDir, s.hash)
	if e != nil {
		return out, e
	}
	defer store.Close()
	r, e := store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, launch)
	if e != nil || r.Claim.ScopeDigest != s.digest || r.Claim.ConfigFingerprint != s.scope.Config.Fingerprint() {
		return out, workflow.ErrConflict
	}
	cfg, e := builderParallelConfigWithBudgetV1(s.scope.Config, r.Claim.Budget)
	if e != nil || cfg.Fingerprint() != r.Claim.WorkerConfigFingerprint {
		return out, workflow.ErrConflict
	}
	i := -1
	for n, root := range r.Claim.Claims {
		if root.RunID == run {
			i = n
		}
	}
	if i < 0 {
		return out, workflow.ErrConflict
	}
	guard := func(checkCtx context.Context, events []domain.Event, p domain.RunProjection) error {
		again, e := store.ReadBuilderAgentParallelRootsV1(checkCtx, s.hash, launch)
		if e != nil || again.Event.EventHash != r.Event.EventHash || !s.unchanged() {
			return workflow.ErrConflict
		}
		v, actual, e := validateBuilderParallelRootV1(s, r, i, events)
		if e != nil || actual.ID != p.ID || v.Sequence != seq || v.EventHash != head || p.PendingOperation != nil || len(p.Children) != 0 {
			return workflow.ErrConflict
		}
		return nil
	}
	_, e = service.Abort(ctx, AbortOptions{RunID: run, Reason: reason, Workspace: s.scope.Workspace, StateDir: s.scope.StateDir, Config: cfg, builderParallelAbortGuard: guard})
	if e != nil {
		return out, e
	}
	return service.ReadBuilderAgentParallelRootsV1(ctx, input, launch)
}
