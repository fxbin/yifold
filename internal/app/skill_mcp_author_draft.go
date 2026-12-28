package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"reflect"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// 新类型只接受MCP历史观察，不让原CLI CommandDigest/argv合同出现歧义。
type SkillMCPAuthorDraftQuery struct {
	Learning          SkillLearningQuery `json:"learning"`
	ObservationDigest string             `json:"observation_digest"`
	CandidateName     string             `json:"candidate_name"`
	CheckID           string             `json:"check_id"`
	MaxModelRequests  uint64             `json:"max_model_requests"`
}

func (q SkillMCPAuthorDraftQuery) Valid() bool {
	return q.Learning.Valid() && contract.ValidEvidenceDigest(q.ObservationDigest) && ValidReviewedWorkspaceSkillName(q.CandidateName) && skillCandidateSourceIdentifier(q.CheckID) && q.MaxModelRequests > 0 && q.MaxModelRequests <= maxSkillAuthorRequests
}

type SkillMCPAuthorDraft struct {
	ReviewOnly                       bool                        `json:"review_only"`
	CandidateCreated                 bool                        `json:"candidate_created"`
	TaskCreated                      bool                        `json:"task_created"`
	CurrentCapabilityNotVerified     bool                        `json:"current_capability_not_verified"`
	ReuseAuthority                   bool                        `json:"reuse_authority"`
	FreshDiscoveryRequired           bool                        `json:"fresh_discovery_required"`
	SeparateBusinessApprovalRequired bool                        `json:"separate_business_approval_required"`
	ValidationScope                  string                      `json:"validation_scope"`
	ReviewDigest                     string                      `json:"review_digest"`
	CandidatePath                    string                      `json:"candidate_path"`
	ConfigFingerprint                string                      `json:"config_fingerprint"`
	MaxModelRequests                 uint64                      `json:"max_model_requests"`
	Definition                       TaskDefinition              `json:"task_definition"`
	Original                         SkillMCPLearningObservation `json:"original"`
	SourceRunID                      domain.RunID                `json:"source_run_id"`
	Source                           *AcceptedTaskCriterion      `json:"source,omitempty"`
	SourceScopeDigest                string                      `json:"source_scope_digest"`
	TargetScopeDigest                string                      `json:"target_scope_digest"`
}

// 三个物理目录均须不相交；保守折叠祖先路径，以免大小写不敏感卷的
// 不同拼写绕过 filepath.Rel 的字面包含判断。
func independentMCPAuthorScopes(workspace, source, state string) bool {
	for _, pair := range [][2]string{{workspace, source}, {workspace, state}, {source, state}} {
		if skillAuthorFoldedContains(pair[0], pair[1]) || skillAuthorFoldedContains(pair[1], pair[0]) {
			return false
		}
	}
	return true
}

// ReviewSkillMCPAuthorDraft 只返回待人审阅的候选作者任务；不复活目录、旧审批、
// Task创建请求、旧作者计划，或允许显式选定技能与MCP合在同一个Run。
func (service Service) ReviewSkillMCPAuthorDraft(ctx context.Context, sourceState string, target TaskScope, q SkillMCPAuthorDraftQuery) (SkillMCPAuthorDraft, error) {
	var z SkillMCPAuthorDraft
	if ctx == nil || ctx.Err() != nil || !q.Valid() || target.Config.Preset != config.PresetCoding || target.Config.Skills == nil || !target.Config.Skills.Enabled || target.Config.MCP != nil || target.Config.Tools.Web || target.Config.Tools.Browser || target.Config.Tools.ExecSession || target.Config.Tools.DelegateAsync || len(target.Config.Hooks) != 0 || config.Validate(target.Config) != nil || target.Config.Policy.Write != "ask" || target.Config.Policy.Exec != "ask" {
		return z, ErrTaskUnverified
	}
	workspace, wi, e := reviewedSkillPhysicalDirectory(target.Workspace)
	if e != nil || workspace != target.Workspace {
		return z, ErrTaskUnverified
	}
	source, si, e := reviewedSkillPhysicalDirectory(sourceState)
	if e != nil || source != sourceState {
		return z, ErrTaskUnverified
	}
	state, ti, e := reviewedSkillPhysicalDirectory(target.StateDir)
	if e != nil || state != target.StateDir || os.SameFile(wi, si) || os.SameFile(wi, ti) || os.SameFile(si, ti) || !independentMCPAuthorScopes(workspace, source, state) {
		return z, ErrTaskUnverified
	}
	scope, hash, e := taskMemoryScope(target)
	if e != nil || scope.Workspace != workspace || scope.StateDir != state || hash != q.Learning.WorkspaceHash {
		return z, ErrTaskUnverified
	}
	// 本批作者阶段只明确一项既有固定程序，验证候选程序说明而非外部业务效果。
	if len(scope.Config.Verification.Commands) != 1 {
		return z, ErrTaskUnverified
	}
	c := scope.Config.Verification.Commands[0]
	id := c.ID
	if id == "" {
		id = "verification-1"
	}
	if id != q.CheckID || len(c.Argv) == 0 {
		return z, ErrTaskUnverified
	}
	initial, e := observeSkillAuthorDestination(workspace, q.CandidateName, scope.Config)
	if e != nil {
		return z, e
	}
	sourceScope := TaskScope{Workspace: workspace, StateDir: source, Config: config.Defaults()}
	observed, e := service.ReadSkillLearningOpportunitiesIncludingMCP(ctx, sourceScope, q.Learning)
	if e != nil || observed.MCPLearning == nil || observed.MCPLearning.Status != "observed_needs_independent_review" || observed.MCPLearning.Coverage != "complete" || !observed.MCPLearning.CurrentCapabilityNotVerified || observed.MCPLearning.ReuseAuthority {
		return z, ErrTaskUnverified
	}
	var selected SkillMCPLearningObservation
	count := 0
	for _, o := range observed.MCPLearning.Observations {
		if o.ObservationDigest == q.ObservationDigest {
			selected = o
			count++
		}
	}
	digest, e := mcpLearningObservationDigest(q.Learning.RunID, hash, selected)
	if e != nil || count != 1 || digest != q.ObservationDigest {
		return z, ErrTaskUnverified
	}
	again, e := service.ReadSkillLearningOpportunitiesIncludingMCP(ctx, sourceScope, q.Learning)
	if e != nil || !reflect.DeepEqual(observed, again) || ctx.Err() != nil || !reviewedSkillSameDirectory(workspace, wi) || !reviewedSkillSameDirectory(source, si) || !reviewedSkillSameDirectory(state, ti) {
		return z, ErrTaskUnverified
	}
	final, e := observeSkillAuthorDestination(workspace, q.CandidateName, scope.Config)
	if e != nil || !sameSkillAuthorDestination(initial, final) {
		return z, ErrTaskUnverified
	}
	path := "candidate-skill/" + q.CandidateName + "/SKILL.md"
	goal := fmt.Sprintf("依据原MCP历史观察编写待人工独立验证、未安装的候选技能，只能在 %s 创建单一非可执行 SKILL.md；不安装、不启用、不启动其他任务。\n原Run %s，观察摘要 %s。历史导航：server=%s；alias=%s；catalog=%s；definition=%s。原未观察/发现/搜索/业务制品摘要分别 %s、%s、%s、%s，仅作事实定位，不包含或授权读取旧正文。\n候选正文仅保留server/alias/catalog/definition四项导航字段及通用方法；原Run、观察摘要、原制品摘要只定位审查证据，不写入候选正文。独立新Run必须从空目录开始，重新确认当前配置并获明确连接审批，实际发现后以当前目录/定义确认别名；纯搜索不证明未观察目录无匹配；业务调用需另一次独立的明确审批，使用新输入，不重放旧审批、参数、schema、返回正文或凭据；发生漂移、拒绝、未知或错误即停止，不自动重试。当前能力、独立业务正确性与实际效果均未确认。\n使用明确选定的独立固定程序检查 %s 验证候选说明的精确导航字段、必需审批与停止规则和错误输入拒绝；这只核候选说明，不代表实际外部业务通过。", path, q.Learning.RunID, selected.ObservationDigest, selected.Server, selected.Alias, selected.CatalogDigest, selected.ToolDigest, selected.UnobservedSearch.ResultSHA256, selected.Discovery.ResultSHA256, selected.ExposureSearch.ResultSHA256, selected.Business.ResultSHA256, q.CheckID)
	criterion := contract.AcceptanceCriterion{ID: q.CheckID, Statement: "候选说明由同一独立固定程序核对精确历史导航、重新发现及独立业务审批与失败停止边界，并拒绝错误输入；未安装或启用，不代表外部业务通过", Required: true, Checks: []string{q.CheckID}}
	ac, e := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{criterion})
	if e != nil {
		return z, ErrTaskUnverified
	}
	scopeDigest := func(p string) string {
		return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-skill-mcp-author-scope-v1\x00"+hash+"\x00"+p)))
	}
	out := SkillMCPAuthorDraft{ReviewOnly: true, CurrentCapabilityNotVerified: true, FreshDiscoveryRequired: true, SeparateBusinessApprovalRequired: true, ValidationScope: "candidate_procedure_only", CandidatePath: path, ConfigFingerprint: scope.Config.Fingerprint(), MaxModelRequests: q.MaxModelRequests, Definition: TaskDefinition{Goal: goal, Acceptance: []string{criterion.Statement}, Criteria: ac.Criteria, AcceptanceDigest: ac.Digest}, Original: selected, SourceRunID: q.Learning.RunID, Source: observed.Source, SourceScopeDigest: scopeDigest(source), TargetScopeDigest: scopeDigest(state)}
	out.ReviewDigest, e = canonicaljson.Fingerprint("yifold.skill-mcp-author-draft.review.v1", out)
	if e != nil || ctx.Err() != nil {
		return z, ErrTaskUnverified
	}
	return out, nil
}
