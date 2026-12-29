// [INPUT]: 已核验的角色定义、宿主环境和已授权的个人快照。
// [OUTPUT]: 按状态目录绑定普通模型发送回执，提供统一 Boot 和同实例的授权、历史及资源所有权。
// [POS]: 唯一组合根；钩子校验先于运行资源创建。

// Package app 装配面向 CLI 的 YiFold 运行、恢复与诊断用例。
package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/adapters/mcpclient"
	"github.com/fxbin/yifold/internal/capabilities/hooks"
	mcpcapability "github.com/fxbin/yifold/internal/capabilities/mcp"
	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/policy"
	"github.com/fxbin/yifold/internal/runtime/processowner"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// assembledToolRegistry 是应用装配、子工具收窄与冻结身份共用的工具视图。
// Core 仅消费其中的 ToolRegistry，能力端口由组合根显式选取。
type assembledToolRegistry interface {
	agent.ToolRegistry
	Names() []string
	Fingerprint() (string, error)
	RequiresRequestScope() bool
}

// Boot 是唯一的 Composition Root：按确定顺序装配一次执行所需的全部组件，
// 并持有 Journal 与工作区锁的唯一资源所有权。Run、Resume 与 Reconcile 共享
// 同一条装配路径；不引入容器、注册表或生命周期事件总线。
type Boot struct {
	Config                    config.Config
	Workspace                 tools.Workspace
	WorkspaceHash             string
	ExecTool                  tools.ExecCommand
	Journal                   *sqlite.Journal
	workspaceLock             *lock.Lock
	legacyFamilyPinnedJournal *sqlite.LegacyFamilyPinnedJournalV1
	Artifacts                 *artifact.Store
	Provider                  ports.Provider
	ProviderCard              contract.ProviderCapabilityCard
	Registry                  assembledToolRegistry
	// Skill 由唯一组合根创建，同一实例同时服务执行、历史接纳和上下文。
	Skill        *skills.Skill
	MCP          mcpcapability.Catalog
	Gate         *policy.Gate
	Verification []agent.VerificationCommand
	Loop         agent.Loop
	closeJournal func() error
	releaseLock  func() error
	closed       bool
}

// resolveProviderCard 解析版本化 Provider 能力卡并对照预算：仅显式配置声明
// 产出卡，未声明一律失败关闭。解析是纯函数，装配在创建任何
// 资源之前执行，保证能力未知时绝不启动。
func resolveProviderCard(configuration config.Config) (contract.ProviderCapabilityCard, error) {
	return resolveProviderCardForBudget(configuration, false)
}

func resolveRunProviderCard(configuration config.Config) (contract.ProviderCapabilityCard, error) {
	return resolveProviderCardForBudget(configuration, true)
}

func resolveProviderCardForBudget(configuration config.Config, cumulative bool) (contract.ProviderCapabilityCard, error) {
	var declared *contract.ProviderCapabilityDeclaration
	if capability := configuration.Provider.Capability; capability != nil {
		declared = &contract.ProviderCapabilityDeclaration{
			ToolCalls: capability.ToolCalls, StreamingUsage: capability.StreamingUsage,
			ContextWindowTokens: capability.ContextWindowTokens, MaxOutputTokens: capability.MaxOutputTokens,
			StopReasons: capability.StopReasons,
		}
	}
	protocol := configuration.Provider.Protocol
	if protocol == "" {
		protocol = config.ProtocolOpenAIChatCompletions
	}
	card, err := resolveProviderCardForProtocol(protocol, configuration.Provider.Model, declared)
	if err != nil {
		return contract.ProviderCapabilityCard{}, err
	}
	if cumulative {
		err = validateBootProviderBudgetB163(card, configuration)
	} else {
		err = card.ValidateBudget(configuration.Context.MaxPromptTokens, configuration.Budget.MaxOutputTokens)
	}
	if err != nil {
		return contract.ProviderCapabilityCard{}, err
	}
	return card, nil
}

// assembleBoot 按固定顺序装配：workspace → execTool → journal → 工作区锁 →
// 命令主目录 → provider → artifacts → 工具注册表 → 策略门 → 验证命令 → Loop。任一步
// 失败都会关闭已完成初始化的资源并合并关闭错误（Journal 关闭期间继续持有工作区锁），
// 不留下孤儿 Journal、锁或命令主目录；装配只做纯构造，不产生事件。
func (service Service) assembleBoot(workspacePath, stateDir string, cfg config.Config, onEvent EventSink) (*Boot, error) {
	return service.assembleBootWithLock(workspacePath, stateDir, cfg, onEvent, false)
}

// assembleBootWithLock 装配 Boot；allowSharedLock 为 true 时允许在锁已被
// 家族持有（ErrHeld）的情况下不占第二把排他锁，依赖 Journal CAS 与家族
// 单写入约定。仅子运行（ParentRunID）路径使用。
func (service Service) assembleBootWithLock(workspacePath, stateDir string, cfg config.Config, onEvent EventSink, allowSharedLock bool) (*Boot, error) {
	return service.assembleBootWithWaveScope(workspacePath, stateDir, cfg, onEvent, allowSharedLock, nil)
}

// parallelBootScope 仅现有私有前台波持有者能借用已经取得的真实工作区排他锁。
type parallelBootScope interface {
	checkScope(workspace, state, hash string, cfg config.Config) error
}

// assembleBootWithWaveScope 共用实际 Boot 装配；V2 私有波次独立核验锁与范围，绝不借普通家族豁免。
func (service Service) assembleBootWithWaveScope(workspacePath, stateDir string, cfg config.Config, onEvent EventSink, allowSharedLock bool, parallel parallelBootScope) (*Boot, error) {
	if parallel != nil && allowSharedLock {
		return nil, errors.New("parallel wave cannot borrow a family lease")
	}
	if err := config.Validate(cfg); err != nil {
		return nil, err
	}
	if cfg.Tools.FileEditOnly && (service.resourceStageRun || allowSharedLock || service.legacyChildRole || parallel != nil) {
		return nil, errors.New("file-edit-only worker requires an ordinary isolated run")
	}
	hookRules := hooksFromConfig(cfg.Hooks)
	hookConstraint, err := hooks.NewConstraint(hookRules)
	if err != nil {
		return nil, fmt.Errorf("hooks: %w", err)
	}
	boot := &Boot{Config: cfg}
	// 能力卡解析先于任何资源创建：未知能力失败关闭，不留孤儿 Journal 或锁。
	card, err := resolveRunProviderCard(cfg)
	if err != nil {
		return nil, err
	}
	boot.ProviderCard = card
	workspace, hash, err := workspaceFor(workspacePath, cfg)
	if err != nil {
		return nil, err
	}
	boot.Workspace, boot.WorkspaceHash = workspace, hash
	if parallel != nil {
		if err := parallel.checkScope(workspace.Root, stateDir, hash, cfg); err != nil {
			return nil, err
		}
	}
	if !config.IsolatedPreset(cfg.Preset) {
		boot.ExecTool, err = execToolFor(workspace, cfg)
		if err != nil {
			return nil, err
		}
	}
	if !service.resourceStageResumeOwner.current(workspace.Root, hash, stateDir) {
		return nil, errResourceStagingScope
	}
	// Exclusive original Journal owners are private to their exact native paths.
	var originalOwner interface {
		openBootJournal(string, string, string, config.Config) (*sqlite.Journal, *lock.Lock, error)
	}
	if service.goalDAGProgramBoot != nil {
		originalOwner = service.goalDAGProgramBoot
	}
	if service.goalDAGProgramApprovalBoot != nil {
		if originalOwner != nil {
			return nil, ErrWorkflowRunControlled
		}
		originalOwner = service.goalDAGProgramApprovalBoot
	}
	if owner := service.legacyResidentWorkflowOwner; owner != nil {
		if originalOwner != nil || parallel != nil || allowSharedLock || service.legacyFamilyRoot || service.legacyFamilyChild != nil || service.resourceStageRun || service.resourceStageResumeOwner != nil {
			return nil, ErrWorkflowRunControlled
		}
		if e := owner.openBoot(boot, stateDir, cfg); e != nil {
			return nil, e
		}
	} else if family := service.legacyFamilyChild; family != nil {
		if originalOwner != nil || parallel != nil || allowSharedLock || service.legacyFamilyRoot || cfg.Tools.FileEditOnly || family.origin == nil || !family.used.Load() {
			return nil, ErrWorkflowRunControlled
		}
		o := family.origin
		root, e := canonicalLegacyStateRootV1(stateDir)
		if e != nil || workspace.Root != o.workspace || hash != o.hash || root != o.stateRoot || cfg.Fingerprint() != family.configFingerprint {
			return nil, errors.Join(ErrWorkflowRunControlled, e)
		}
		if e = o.current(); e != nil {
			return nil, e
		}
		// This child intentionally owns neither a Journal close nor workspace
		// lock release. The root owns the sole physical connection and lease.
		boot.Journal = o.journal
		boot.closeJournal = func() error { return nil }
	} else if service.legacyFamilyRoot {
		if originalOwner != nil || parallel != nil || allowSharedLock || service.resourceStageRun || service.resourceStageResumeOwner != nil {
			return nil, ErrWorkflowRunControlled
		}
		root, e := canonicalLegacyStateRootV1(stateDir)
		if e != nil {
			return nil, e
		}
		lease, e := acquireWorkspaceLock(root, hash)
		if e != nil {
			return nil, e
		}
		boot.workspaceLock = lease
		boot.releaseLock = lease.Release
		// Root may just have been created by the original workspace-lock operation.
		root, e = canonicalLegacyStateRootV1(root)
		if e != nil {
			return nil, bootAssemblyFailure(boot, e)
		}
		lockPath := workspaceLockPath(root, hash)
		lp, e := os.Lstat(lockPath)
		if e != nil {
			return nil, bootAssemblyFailure(boot, e)
		}
		if e = lease.RequireExistingPinned(lockPath, lp); e != nil {
			return nil, bootAssemblyFailure(boot, e)
		}
		pinned, e := sqlite.OpenLegacyFamilyPinnedJournalV1(filepath.Join(filepath.Dir(lockPath), "runs.db"))
		if e != nil {
			return nil, bootAssemblyFailure(boot, e)
		}
		boot.legacyFamilyPinnedJournal = pinned
		boot.Journal = pinned.JournalV1()
		boot.closeJournal = pinned.Close
		if e = lease.RequireExistingPinned(lockPath, lp); e != nil {
			return nil, bootAssemblyFailure(boot, e)
		}
	} else if owner := originalOwner; owner != nil {
		if allowSharedLock || parallel != nil || service.resourceStageRun || service.resourceStageResumeOwner != nil {
			return nil, ErrWorkflowRunControlled
		}
		journal, workspaceLock, e := owner.openBootJournal(workspace.Root, stateDir, hash, cfg)
		if e != nil {
			return nil, e
		}
		boot.Journal = journal
		boot.closeJournal = journal.Close
		boot.workspaceLock = workspaceLock
		boot.releaseLock = workspaceLock.Release
	} else {
		journal, err := openJournal(stateDir, hash)
		if err != nil {
			return nil, err
		}
		boot.Journal = journal
		boot.closeJournal = journal.Close
		if parallel == nil {
			var workspaceLock *lock.Lock
			var lockErr error
			if owner := service.resourceStageResumeOwner; owner != nil {
				workspaceLock, lockErr = lock.AcquireExistingPinned(workspaceLockPath(stateDir, hash), owner.lockInfo)
			} else {
				workspaceLock, lockErr = acquireWorkspaceLock(stateDir, hash)
			}
			// 家族共享锁：仅同进程子运行（ParentRunID 且父 Boot 持锁）允许在 ErrHeld
			// 下不占第二把排他锁，依赖 Journal CAS 与家族单写入约定。ErrHeld 不携带
			// 持有者身份，本分支的安全性来自调用约定——allowSharedLock 只由委派回调
			// 内的子 Run 设置，父持锁期间无关进程无法通过同一判定获得豁免；跨进程
			// 启动子运行必须走严格路径。共享路径不持有自有锁，Boot 关闭时不重复释放。
			if lockErr == nil {
				boot.workspaceLock = workspaceLock
				boot.releaseLock = workspaceLock.Release
			} else if !allowSharedLock || !errors.Is(lockErr, lock.ErrHeld) {
				return nil, bootAssemblyFailure(boot, lockErr)
			}
		} else if err := parallel.checkScope(workspace.Root, stateDir, hash, cfg); err != nil {
			return nil, bootAssemblyFailure(boot, err)
		}

	}
	if !service.resourceStageResumeOwner.current(workspace.Root, hash, stateDir) {
		return nil, bootAssemblyFailure(boot, errResourceStagingScope)
	}

	// 命令主目录是本次装配拥有的资源：这里只选定位置，目录在第一条命令启动时才创建，
	// 从不启动命令的装配不创建目录。普通命令与诊断共用此 Home。MCP
	// 拿到此前复制的 execTool 值。
	execTool := boot.ExecTool
	if !config.IsolatedPreset(cfg.Preset) {
		boot.ExecTool.Home = tools.NewCommandHome(workspace.Root)
	}
	provider, err := service.withModelState(stateDir).provider(cfg, workspace.Root)
	if err != nil {
		return nil, bootAssemblyFailure(boot, err)
	}
	boot.Provider = provider
	if !service.resourceStageResumeOwner.current(workspace.Root, hash, stateDir) {
		return nil, bootAssemblyFailure(boot, errResourceStagingScope)
	}
	artifacts, err := openArtifactStore(stateDir, hash, cfg.Output)
	if err != nil {
		return nil, bootAssemblyFailure(boot, err)
	}
	boot.Artifacts = artifacts
	if config.IsolatedPreset(cfg.Preset) {
		// 只有独立助手入口可以绑定本轮个人快照。其余隔离运行沿用空目录。
		if len(cfg.AssistantAccess) > 0 {
			if service.personalRegistry == nil {
				return nil, bootAssemblyFailure(boot, errors.New("missing personal access snapshot"))
			}
			boot.Registry = service.personalRegistry
		} else {
			boot.Registry, err = tools.NewRegistry()
			if err != nil {
				return nil, bootAssemblyFailure(boot, err)
			}
		}
		boot.Loop = configuredLoop(boot.Journal, provider, boot.Registry, nil, nil, artifacts, cfg, onEvent, tools.Workspace{}, nil)
		boot.bindProviderLimits()
		return boot, nil
	}
	var catalog mcpcapability.Catalog
	if cfg.MCP != nil && hasEnabledMCP(cfg.MCP) {
		authDirectory, err := mcpclient.CredentialDirectory()
		if err != nil {
			return nil, bootAssemblyFailure(boot, errors.New("resolve MCP credential directory failed"))
		}
		catalog, err = mcpclient.New(*cfg.MCP, workspace, execTool, authDirectory)
		if err != nil {
			return nil, bootAssemblyFailure(boot, err)
		}
		boot.MCP = catalog
	}
	available := service.bootTools(boot, stateDir)
	if allowSharedLock || service.legacyChildRole {
		// 子运行工具面不注册委派工具：与 Loop 侧 Delegator 只绑根运行一致，
		// 子不嵌套委派，规格也不暴露给子模型，避免可达的 not_wired 失败提议。
		available = withoutDelegateTool(available)
	}
	skillTool, err := service.configuredSkillTool(workspace.Root, cfg)
	if err != nil {
		return nil, bootAssemblyFailure(boot, err)
	}
	boot.Skill = skillTool
	if skillTool != nil {
		available = append(available, skillTool)
		if skillTool.DeferredDiscovery {
			available = append(available, skills.NewSkillSearch(skillTool))
		}
	}
	patchTool := &tools.ApplyPatch{Workspace: workspace}
	if service.resourceStageRun {
		available = withoutDelegateTool(available)
		resolver, e := service.skillStageResolver(workspace.Root, cfg, skillTool)
		if e != nil || catalog != nil || allowSharedLock || parallel != nil {
			return nil, bootAssemblyFailure(boot, errResourceStagingScope)
		}
		patchTool.SkillStage = resolver
		found := false
		for i, t := range available {
			if t.Spec().Name == "apply_patch" {
				available[i] = patchTool
				found = true
			}
		}
		if !found {
			return nil, bootAssemblyFailure(boot, errResourceStagingScope)
		}
	}
	static, err := tools.NewRegistry(available...)
	if err != nil {
		return nil, bootAssemblyFailure(boot, err)
	}
	var registry assembledToolRegistry = static
	if service.resourceStageRun {
		bound, e := tools.NewSkillStageRegistry(static, patchTool)
		if e != nil {
			return nil, bootAssemblyFailure(boot, e)
		}
		registry = bound
	}

	var mcpRegistry *mcpcapability.Registry
	if catalog != nil {
		mcpRegistry, err = mcpcapability.NewRegistry(static, catalog)
		if err != nil {
			return nil, bootAssemblyFailure(boot, err)
		}
		registry = mcpRegistry
	}
	if cfg.Tools.FileEditOnly && (catalog != nil || skillTool != nil || !slices.Equal(registry.Names(), fileEditOnlyToolNames())) {
		return nil, bootAssemblyFailure(boot, errors.New("file-edit-only worker registry does not match the frozen surface"))
	}
	boot.Registry = registry
	gate, err := policy.New(cfg.Policy.Write, cfg.Policy.Exec, cfg.Policy.ProtectedPaths, patchTool)
	if err != nil {
		return nil, bootAssemblyFailure(boot, err)
	}
	gate.CommandPresenceEnabled = cfg.Preset == config.PresetCoding && cfg.Tools.CommandPresence
	gate.SkillResourceStageEnabled = service.resourceStageRun
	gate.SkillSearchEnabled = skillTool != nil && skillTool.DeferredDiscovery && cfg.Preset == config.PresetCoding
	for _, name := range static.Names() {
		if name == "web_fetch" {
			gate.WebFetchApprovalTarget = tools.WebFetchApprovalTarget
		}
	}
	boot.Gate = gate
	if catalog != nil {
		operationPolicy, err := mcpcapability.NewOperationPolicy(mcpRegistry, gate, cfg.Policy.Exec)
		if err != nil {
			return nil, bootAssemblyFailure(boot, err)
		}
		gate.ToolRules = []policy.ToolRule{operationPolicy}
	}
	if hookConstraint != nil {
		gate.ToolConstraints = []policy.ToolConstraint{hookConstraint}
	}
	if cfg.Tools.FileEditOnly {
		gate.ToolConstraints = append(gate.ToolConstraints, fileEditOnlyConstraint{})
	}
	verification, err := verificationCommands(cfg.Verification)
	if err != nil {
		return nil, bootAssemblyFailure(boot, err)
	}
	boot.Verification = verification
	var authorizer agent.Authorizer = gate
	if catalog != nil {
		scopedAuthorizer, err := mcpcapability.NewRequestAuthorizer(gate, mcpRegistry)
		if err != nil {
			return nil, bootAssemblyFailure(boot, err)
		}
		authorizer = scopedAuthorizer
	}
	boot.Loop = configuredLoop(boot.Journal, provider, registry, authorizer, verification, artifacts, cfg, onEvent, workspace, skillTool)
	if boot.ExecTool.Backend != tools.ExecBackendDocker {
		if scope := processowner.Scope(); scope != "" {
			boot.Loop.ProcessOwner = domain.OperationProcessOwner{PID: os.Getpid(), Scope: scope}
		}
	}
	if service.liveness != nil {
		boot.Loop.ObserveProcessStart = func(anchor ports.OperationStart) func() {
			return service.liveness.begin(stateDir, workspacePath, anchor)
		}
	}
	boot.Loop.Hooks = agentHookRules(hookRules)
	boot.bindProviderLimits()
	return boot, nil
}

// fileEditOnlyToolNames 是冻结 Worker 面的精确名称与顺序。
func fileEditOnlyToolNames() []string {
	return []string{"list_files", "read_file", "search_text", "apply_patch"}
}

// 即使模型提交未公布的工具名，门禁也不产生额外审批或调用。
type fileEditOnlyConstraint struct{}

func (fileEditOnlyConstraint) ConstrainTool(name string, _ contract.AuthorizationEffect) (contract.AuthorizationConstraint, error) {
	if slices.Contains(fileEditOnlyToolNames(), name) {
		return contract.AuthorizationConstraint{}, nil
	}
	return contract.AuthorizationConstraint{Effect: contract.AuthorizationDeny, RuleID: "file_edit_only", Summary: "worker capability profile forbids this tool"}, nil
}

// bindProviderLimits 确保无工具和文件环境都遵从相同准入卡。
func (boot *Boot) bindProviderLimits() {
	boot.Loop.RequireProviderUsage = boot.ProviderCard.StreamingUsage
	boot.Loop.AllowedProviderStopReasons = append([]string(nil), boot.ProviderCard.StopReasons...)
}

// assembleRecoveryBoot 只装配确定性恢复控制面需要的工作区、Journal 与排他锁；
// 它不解析能力卡、不构造 Provider、工具或 Loop，供 abort_run 与显式 Abort 在
// Provider 不可用时仍能依据既有事件安全收尾。
func assembleRecoveryBoot(workspacePath, stateDir string, cfg config.Config) (*Boot, error) {
	if err := config.Validate(cfg); err != nil {
		return nil, err
	}
	boot := &Boot{Config: cfg}
	workspace, hash, err := workspaceFor(workspacePath, cfg)
	if err != nil {
		return nil, err
	}
	boot.Workspace, boot.WorkspaceHash = workspace, hash
	journal, err := openJournal(stateDir, hash)
	if err != nil {
		return nil, err
	}
	boot.Journal = journal
	boot.closeJournal = journal.Close
	workspaceLock, err := acquireWorkspaceLock(stateDir, hash)
	if err != nil {
		return nil, bootAssemblyFailure(boot, err)
	}
	boot.workspaceLock = workspaceLock
	boot.releaseLock = workspaceLock.Release
	return boot, nil
}

// bootAssemblyFailure 在装配失败后尝试关闭已取得的资源，并保留原始失败与全部
// 清理失败；调用方据此既能看到装配根因，也不会丢失可能影响后续恢复的关闭错误。
func bootAssemblyFailure(boot *Boot, cause error) error {
	return errors.Join(cause, boot.Close())
}

// Close 依次回收命令主目录、MCP、Journal，最后释放工作区锁，并返回关闭错误；
// Loop、Provider、Registry 与 Gate 无常驻句柄，Artifacts 无需显式回收。Close 幂等，重复
// 调用安全；单个组件的关闭错误不阻止其余资源释放，全部错误合并返回供调用方上报。
func (boot *Boot) Close() error {
	if boot == nil || boot.closed {
		return nil
	}
	boot.closed = true
	var closeErrors []error
	if err := boot.ExecTool.Home.Release(); err != nil {
		closeErrors = append(closeErrors, fmt.Errorf("release command home: %w", err))
	}
	if boot.MCP != nil {
		if err := boot.MCP.Close(); err != nil {
			closeErrors = append(closeErrors, fmt.Errorf("close MCP: %w", err))
		}
	}
	closeJournal := boot.closeJournal
	if closeJournal == nil && boot.Journal != nil {
		closeJournal = boot.Journal.Close
	}
	if closeJournal != nil {
		if err := closeJournal(); err != nil {
			closeErrors = append(closeErrors, fmt.Errorf("close journal: %w", err))
		}
	}
	releaseLock := boot.releaseLock
	if releaseLock == nil && boot.workspaceLock != nil {
		releaseLock = boot.workspaceLock.Release
	}
	if releaseLock != nil {
		if err := releaseLock(); err != nil {
			closeErrors = append(closeErrors, fmt.Errorf("release workspace lock: %w", err))
		}
	}
	return errors.Join(closeErrors...)
}

// ToolCapability 描述固定注册表中一件工具的非敏感能力事实：名称与其保守
// 副作用分类；只读工具为 none，apply_patch 为 workspace，exec_command 为 process。
type ToolCapability struct {
	Name       string `json:"name"`
	SideEffect string `json:"side_effect"`
}

// BudgetView 展开进入执行语义的全部预算字段，与配置指纹的预算视图一一对应。
type BudgetView struct {
	MaxTurns        int     `json:"max_turns"`
	MaxToolCalls    int     `json:"max_tool_calls"`
	MaxInputTokens  int     `json:"max_input_tokens"`
	MaxOutputTokens int     `json:"max_output_tokens"`
	MaxWallTime     string  `json:"max_wall_time"`
	MaxCostUSD      float64 `json:"max_cost_usd,omitempty"`
}

// SandboxView 展开执行后端与任务镜像；镜像仅在 Docker 后端下非空。
type SandboxView struct {
	Backend     string `json:"backend"`
	DockerImage string `json:"docker_image,omitempty"`
}

// PolicyView 展开写入与命令执行策略及防篡改路径模式；全部为非敏感配置事实。
type PolicyView struct {
	Write          string   `json:"write"`
	Exec           string   `json:"exec"`
	ProtectedPaths []string `json:"protected_paths,omitempty"`
}

// VerificationView 展开冻结验证命令数量与其稳定摘要；摘要算法与运行期
// 验证计划（createVerificationPlan）一致，保证 manifest 与事件证据可对账。
type VerificationView struct {
	Commands    int    `json:"commands"`
	Fingerprint string `json:"fingerprint"`
}

// ExtensionDeclarations 汇总统一扩展清单的配置事实。计数不是活性、准入或权限；
// 不含名称、连接参数、目录、钩子内容或凭据，也不加载任何扩展。
type ExtensionDeclarations struct {
	ModelConfigured bool `json:"model_configured"`
	SkillsEnabled   bool `json:"skills_enabled_in_config"`
	MCPDeclared     int  `json:"mcp_servers_declared"`
	MCPDisabled     int  `json:"mcp_servers_disabled_in_config"`
	HookRules       int  `json:"hook_rules_declared"`
}

// extensionDeclarations 从已解析配置提取可独立展示的最小声明，不检查运行时。
func extensionDeclarations(configuration config.Config) ExtensionDeclarations {
	view := ExtensionDeclarations{
		ModelConfigured: configuration.Provider.Model != "" && configuration.Provider.BaseURL != "",
		SkillsEnabled:   configuration.Skills != nil && configuration.Skills.Enabled,
		HookRules:       len(configuration.Hooks),
	}
	if configuration.MCP != nil {
		view.MCPDeclared = len(configuration.MCP.Servers)
		for _, server := range configuration.MCP.Servers {
			if server.Disabled {
				view.MCPDisabled++
			}
		}
	}
	return view
}

// CapabilityManifest 是对当前装配能力的只读、可追溯描述：Preset 的工具、
// Policy、Verifier、Sandbox、预算与 Provider 能力卡完整展开，供诊断与测试
// 对账配置指纹。
type CapabilityManifest struct {
	Preset            string                           `json:"preset"`
	Profile           string                           `json:"profile"`
	Provider          string                           `json:"provider"`
	Model             string                           `json:"model"`
	ProviderCard      *contract.ProviderCapabilityCard `json:"provider_card,omitempty"`
	Sandbox           SandboxView                      `json:"sandbox"`
	Policy            PolicyView                       `json:"policy"`
	Budget            BudgetView                       `json:"budget"`
	Tools             []ToolCapability                 `json:"tools"`
	Verification      VerificationView                 `json:"verification"`
	ConfigFingerprint string                           `json:"config_fingerprint"`
	MCP               []MCPDeclaration                 `json:"mcp,omitempty"`
	Skills            *config.SkillsConfig             `json:"skills,omitempty"`
	Extensions        ExtensionDeclarations            `json:"extension_declarations"`
}

// Manifest 返回当前装配的非敏感能力清单；由装配后的注册表与冻结验证命令构建。
func (boot *Boot) Manifest() CapabilityManifest {
	tools := make([]ToolCapability, 0, len(boot.Registry.Specs()))
	for _, spec := range boot.Registry.Specs() {
		tools = append(tools, ToolCapability{Name: spec.Name, SideEffect: string(boot.Registry.SideEffect(spec.Name))})
	}
	if boot.ProviderCard.SchemaVersion == 0 {
		return buildCapabilityManifest(boot.Config, tools, boot.Verification, nil)
	}
	card := boot.ProviderCard
	return buildCapabilityManifest(boot.Config, tools, boot.Verification, &card)
}

// buildCapabilityManifest 由配置、工具能力与冻结验证命令构建唯一投影；
// Boot.Manifest 与 doctor 共用本函数，保证两个视图不矛盾。
// 未解析（nil）时 manifest 省略卡字段，避免把零值卡误读为空卡合同。
func buildCapabilityManifest(configuration config.Config, tools []ToolCapability, verification []agent.VerificationCommand, card *contract.ProviderCapabilityCard) CapabilityManifest {
	fingerprint, err := agent.FingerprintVerificationCommands(verification)
	if err != nil {
		fingerprint = ""
	}
	return CapabilityManifest{
		Preset:            configuration.Preset,
		Profile:           configuration.Profile,
		Provider:          configuration.Provider.BaseURL,
		Model:             configuration.Provider.Model,
		ProviderCard:      card,
		Sandbox:           SandboxView{Backend: configuration.Sandbox.Backend, DockerImage: configuration.Sandbox.DockerImage},
		Policy:            PolicyView{Write: configuration.Policy.Write, Exec: configuration.Policy.Exec, ProtectedPaths: append([]string(nil), configuration.Policy.ProtectedPaths...)},
		Budget:            BudgetView{MaxTurns: configuration.Budget.MaxTurns, MaxToolCalls: configuration.Budget.MaxToolCalls, MaxInputTokens: configuration.Budget.MaxInputTokens, MaxOutputTokens: configuration.Budget.MaxOutputTokens, MaxWallTime: configuration.Budget.MaxWallTime, MaxCostUSD: configuration.Budget.MaxCostUSD},
		Tools:             tools,
		Verification:      VerificationView{Commands: len(verification), Fingerprint: fingerprint},
		ConfigFingerprint: configuration.Fingerprint(),
		MCP:               mcpDeclarations(configuration.MCP),
		Skills:            configuration.Skills,
		Extensions:        extensionDeclarations(configuration),
	}
}
