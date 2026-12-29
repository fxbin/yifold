//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	projectVerificationSingleLabel = "workflow project-verify-single"
	projectVerificationSingleMode  = "offline-project-verification-local-single-v1"
)

// 每个阶段独立选择，无默认配置、任务创建或任意参数的执行入口。
type projectVerificationSingleEnvelope struct {
	Version           int                                         `json:"version"`
	Phase             string                                      `json:"phase"`
	Workspace         string                                      `json:"workspace"`
	StateDir          string                                      `json:"state_dir"`
	ConfigFingerprint string                                      `json:"config_fingerprint"`
	Config            config.Config                               `json:"configuration"`
	Request           *app.ProjectVerificationSingleRequest       `json:"request,omitempty"`
	Approval          *app.ProjectVerificationSingleApproval      `json:"approval,omitempty"`
	Review            *app.ProjectVerificationSingleReviewRequest `json:"review,omitempty"`
	Status            *app.ProjectVerificationSingleReviewRequest `json:"status,omitempty"`
}

func projectVerificationSinglePhase(phase string) bool {
	return phase == "preview" || phase == "run" || phase == "review" || phase == "status"
}

func projectVerificationSingleText(s string) bool {
	return projectVerificationText(s) && !strings.ContainsRune(s, unicode.ReplacementChar) &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.In(r, unicode.Cf) })
}

func projectVerificationSinglePath(s string) bool {
	return projectVerificationPath(s) && projectVerificationSingleText(s)
}

func projectVerificationSingleIdentifier(s string) bool {
	return projectVerificationSingleText(s) && contract.ValidAcceptanceIdentifier(s)
}

// 领取标识与工作流定义词元一致，不用宽松文本作为历史回执选择器。
func projectVerificationSingleLaunch(s string) bool {
	if !projectVerificationSingleText(s) || len(s) > 128 {
		return false
	}
	for i, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || i > 0 && (r == '_' || r == '-') {
			continue
		}
		return false
	}
	return true
}

// 校验完整原配置而不是把配置裁剪为一个命令后生成新的指纹。原计划身份由 App 核对。
func projectVerificationSingleConfig(cfg config.Config, expected string) bool {
	if cfg.Profile != config.ProfileDefault && cfg.Profile != config.ProfileComplex ||
		cfg.Preset != config.PresetCoding && cfg.Preset != config.PresetBenchmark ||
		cfg.ActiveMode != "" || cfg.Modes != nil || cfg.Resolution != nil ||
		cfg.Prompt != (config.PromptConfig{}) || cfg.Provider.Use != "" || cfg.Provider.Presets != nil ||
		cfg.Provider.Capability != nil || cfg.Provider.Generation != nil ||
		cfg.Guard != nil || cfg.Context.TaskHandoff != nil || cfg.Context.DecisionCheckpoint != nil ||
		cfg.Context.AdaptiveProtectedPrefix || cfg.Tools != (config.ToolsConfig{}) ||
		cfg.MCP != nil || cfg.Skills != nil || cfg.Telemetry.Enabled || len(cfg.Hooks) != 0 ||
		cfg.Policy.Exec != "ask" || cfg.Policy.Write != "ask" && cfg.Policy.Write != "deny" ||
		cfg.Policy.Mode != "" && cfg.Policy.Mode != config.PermissionReview || len(cfg.Policy.EnvAllow) != 0 ||
		cfg.Sandbox.Backend != "docker" || !validCheckoutWorkflowDigest(cfg.Sandbox.DockerImage) ||
		cfg.Verification.AutoAfterPatch || len(cfg.Verification.VolatilePaths) != 0 || len(cfg.Verification.Commands) == 0 || len(cfg.Verification.Commands) > 32 ||
		!projectVerificationSingleText(cfg.Provider.BaseURL) || !projectVerificationSingleText(cfg.Provider.Model) ||
		!projectVerificationSingleText(cfg.Provider.APIKeyEnv) || !projectVerificationSingleText(cfg.Provider.ID) {
		return false
	}
	switch cfg.Provider.Protocol {
	case config.ProtocolOpenAIChatCompletions, config.ProtocolAnthropicMessages, config.ProtocolOpenAIResponses, config.ProtocolGeminiGenerate:
	default:
		return false
	}
	if _, err := contract.BaseURLIdentityDigest(cfg.Provider.BaseURL); err != nil || config.Validate(cfg) != nil {
		return false
	}
	for _, list := range [][]string{cfg.Workspace.Ignore, cfg.Policy.ProtectedPaths} {
		for _, item := range list {
			if !projectVerificationSingleText(item) {
				return false
			}
		}
	}
	seen := make(map[string]bool, len(cfg.Verification.Commands))
	for _, item := range cfg.Verification.Commands {
		timeout, err := time.ParseDuration(item.Timeout)
		if !projectVerificationSingleIdentifier(item.ID) || seen[item.ID] || item.CWD != "." || item.Env != nil ||
			len(item.Argv) == 0 || !projectVerificationSinglePath(item.Argv[0]) ||
			err != nil || timeout.Milliseconds() <= 0 || timeout > projectVerificationCommandMaxTime ||
			item.MaxOutputBytes < 1 || item.MaxOutputBytes > projectVerificationCommandMaxOutput {
			return false
		}
		seen[item.ID] = true
		for _, arg := range item.Argv {
			if !projectVerificationSingleText(arg) {
				return false
			}
			flag, _, _ := strings.Cut(arg, "=")
			if strings.HasPrefix(flag, "-") && contract.SensitiveKey(strings.TrimLeft(flag, "-")) {
				return false
			}
		}
	}
	return validCheckoutWorkflowDigest(expected) && cfg.Fingerprint() == expected
}

func projectVerificationSingleSelected(cfg config.Config, id string) (config.VerificationCommand, bool) {
	for _, item := range cfg.Verification.Commands {
		if item.ID == id {
			return item, true
		}
	}
	return config.VerificationCommand{}, false
}

func projectVerificationSingleLocator(r *app.ProjectVerificationSingleReviewRequest, cfg config.Config) bool {
	if r == nil || !projectVerificationSingleLaunch(r.LaunchID) || !validCheckoutWorkflowDigest(r.ExpectedPlanDigest) ||
		!projectVerificationSingleIdentifier(r.CriterionID) || !projectVerificationSingleIdentifier(r.CheckID) {
		return false
	}
	_, ok := projectVerificationSingleSelected(cfg, r.CheckID)
	return ok
}

func projectVerificationSingleRequestShape(e projectVerificationSingleEnvelope) bool {
	switch e.Phase {
	case "status":
		return e.Request == nil && e.Approval == nil && e.Review == nil && projectVerificationSingleLocator(e.Status, e.Config)
	case "review":
		return e.Request == nil && e.Approval == nil && e.Status == nil && projectVerificationSingleLocator(e.Review, e.Config)
	case "preview", "run":
		// 下方核对唯一原计划、标准和命令；不接收任何 argv 或运行时回退覆盖。
	default:
		return false
	}
	r := e.Request
	if r == nil || e.Review != nil || e.Status != nil || app.ValidateProjectVerificationPairFilePaths(r.FilePaths) != nil ||
		!projectVerificationSingleLaunch(string(r.TaskID)) || !strings.HasPrefix(string(r.TaskID), "task_") || len(r.TaskID) <= len("task_") ||
		!projectVerificationSingleLaunch(r.LaunchID) || !projectVerificationSingleIdentifier(r.CriterionID) || !projectVerificationSingleIdentifier(r.CheckID) ||
		!projectVerificationLocalBase(r.LocalBase) || r.Anchor.TaskRevision == 0 || r.Anchor.TaskRevision > 1<<63-1 || r.Anchor.DefinitionRevision == 0 || r.Anchor.DefinitionRevision > 1<<63-1 ||
		!validCheckoutWorkflowDigest(r.Anchor.Digest) || r.Program.ImageID != e.Config.Sandbox.DockerImage ||
		r.Program.MaxPIDs != e.Config.Sandbox.MaxPIDs || r.Program.UID == 0 || r.Program.GID == 0 ||
		!projectVerificationSinglePath(r.Program.DockerBinaryPath) || !projectVerificationSinglePath(r.Program.DockerSocketPath) ||
		r.Program.DockerBinaryPath == r.Program.DockerSocketPath || !validCheckoutWorkflowDigest(r.Program.DockerBinarySHA256) ||
		!projectVerificationSingleText(r.Program.DockerDaemonID) || r.Program.DockerSocketDevice == 0 || r.Program.DockerSocketInode == 0 {
		return false
	}
	if _, ok := projectVerificationSingleSelected(e.Config, r.CheckID); !ok {
		return false
	}
	for _, file := range r.FilePaths {
		if !projectVerificationSingleText(file) {
			return false
		}
	}
	if e.Phase == "preview" {
		return e.Approval == nil
	}
	a := e.Approval
	return a != nil && validCheckoutWorkflowDigest(a.ReviewDigest) && validCheckoutWorkflowDigest(a.PlanDigest) && validCheckoutWorkflowDigest(a.Fingerprint)
}

// 完整紧凑 typed JSON（可有一个终止 LF），字节相等排除未知、重复、大小写别名、缺字段和多对象。
func readProjectVerificationSingleEnvelope(phase string, reader io.Reader) (projectVerificationSingleEnvelope, error) {
	var zero, e projectVerificationSingleEnvelope
	bad := errors.New("invalid explicit single project verification request")
	if !projectVerificationSinglePhase(phase) || reader == nil {
		return zero, bad
	}
	raw, err := io.ReadAll(io.LimitReader(reader, projectVerificationInputLimit+1))
	if err != nil || len(raw) == 0 || len(raw) > projectVerificationInputLimit {
		return zero, bad
	}
	raw = bytes.TrimSuffix(raw, []byte{'\n'})
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return zero, bad
	}
	canonical, err := json.Marshal(e)
	if err != nil || !bytes.Equal(canonical, raw) || e.Version != 1 || e.Phase != phase ||
		!projectVerificationSinglePath(e.Workspace) || !projectVerificationSinglePath(e.StateDir) || !projectVerificationDisjoint(e.Workspace, e.StateDir) ||
		!projectVerificationSingleConfig(e.Config, e.ConfigFingerprint) || !projectVerificationSingleRequestShape(e) {
		return zero, bad
	}
	return e, nil
}

func projectVerificationSingleArtifactRef(r contract.Ref, media string, allowEmpty bool) bool {
	return validCheckoutWorkflowDigest(r.SHA256) && r.MediaType == media && r.TruncatedPreview == "" &&
		(r.Bytes > 0 || allowEmpty && r.Bytes == 0) && r.Bytes <= projectVerificationCommandMaxOutput
}

// 预览只回传与本次原计划、选定标准、单个完整配置检查和审批一致的审阅。
func validProjectVerificationSinglePreview(e projectVerificationSingleEnvelope, v app.ProjectVerificationSinglePreview) bool {
	r := e.Request
	p := v.Plan
	if r == nil || v.Version != 1 || !v.ReviewOnly || p.Mode != projectVerificationSingleMode || p.Version != 1 ||
		p.LaunchID != r.LaunchID || p.TaskID != string(r.TaskID) || p.TaskRevision != r.Anchor.TaskRevision ||
		p.CriterionID != r.CriterionID || p.Command.ID != r.CheckID || p.MaxCommands != 1 || p.Program != r.Program ||
		p.Baseline.ConfigFingerprint != e.ConfigFingerprint || p.Baseline.Base != r.LocalBase || v.Anchor != r.Anchor ||
		!validCheckoutWorkflowDigest(v.ReviewDigest) || !validCheckoutWorkflowDigest(v.SlotDigest) || !validCheckoutWorkflowDigest(v.PlanDigest) ||
		v.Approval.CommandID != r.CheckID || !validCheckoutWorkflowDigest(v.Approval.Fingerprint) || v.Approval.Effect != "ask" || v.Approval.RuleID != "verification_process_execution" ||
		v.Definition.Revision != r.Anchor.DefinitionRevision || v.Definition.Validate() != nil {
		return false
	}
	if d, err := p.Digest(); err != nil || d != v.PlanDigest || len(p.Files) != len(r.FilePaths) {
		return false
	}
	for i, f := range p.Files {
		if f.Path != r.FilePaths[i] {
			return false
		}
	}
	selected, ok := projectVerificationSingleSelected(e.Config, r.CheckID)
	a, err := contract.ParseExecArguments(p.Command.Arguments)
	d, durationErr := time.ParseDuration(selected.Timeout)
	return ok && err == nil && durationErr == nil && slices.Equal(a.Argv, selected.Argv) && a.CWD == selected.CWD &&
		a.TimeoutMS == int(d.Milliseconds()) && a.MaxOutputBytes == selected.MaxOutputBytes && len(a.Env) == 0 && len(a.EnvRefs) == 0
}

func validProjectVerificationSingleClaim(e projectVerificationSingleEnvelope, v app.ProjectVerificationSingleRun) bool {
	r, a, c := e.Request, e.Approval, v.Claim
	return r != nil && a != nil && c.Version == 1 && c.Mode == projectVerificationSingleMode && c.LaunchID == r.LaunchID &&
		c.TaskID == string(r.TaskID) && c.TaskRevision == r.Anchor.TaskRevision && c.Anchor == r.Anchor &&
		c.CriterionID == r.CriterionID && c.CheckID == r.CheckID && c.PlanDigest == a.PlanDigest && c.ReviewDigest == a.ReviewDigest &&
		c.Approval.CommandID == r.CheckID && c.Approval.Fingerprint == a.Fingerprint && c.Approval.Effect == "ask" && c.Approval.RuleID == "verification_process_execution" &&
		c.Definition.Revision == r.Anchor.DefinitionRevision && c.Definition.Validate() == nil && !c.StartedAt.IsZero() &&
		validCheckoutWorkflowDigest(c.SlotDigest) && validCheckoutWorkflowDigest(c.WorkspaceHash) && validCheckoutWorkflowDigest(c.StateScopeHash) &&
		validCheckoutWorkflowDigest(c.AcceptanceDigest) && validCheckoutWorkflowDigest(v.ClaimDigest) && projectVerificationSingleArtifactRef(v.ClaimRef, "application/json", false) &&
		projectVerificationSingleArtifactRef(c.PlanRef, "application/json", false)
}

func validProjectVerificationSingleTerminal(v *app.ProjectVerificationSingleTerminal, launch, plan, criterion, check, claimDigest string, claimRef contract.Ref) bool {
	return v != nil && v.Version == 1 && v.Mode == projectVerificationSingleMode && v.LaunchID == launch &&
		v.PlanDigest == plan && v.CriterionID == criterion && v.CheckID == check && v.ClaimDigest == claimDigest && v.ClaimRef == claimRef &&
		validCheckoutWorkflowDigest(v.SlotDigest) && validCheckoutWorkflowDigest(v.WorkspaceHash) && validCheckoutWorkflowDigest(v.StateScopeHash) &&
		projectVerificationSingleArtifactRef(v.ResultRef, "application/json", false) && v.State == "results_recorded" && v.CleanupConfirmed &&
		(v.Outcome == "check_passed" || v.Outcome == "check_failed") && !v.StartedAt.IsZero() && !v.FinishedAt.Before(v.StartedAt)
}

func validProjectVerificationSingleReview(r app.ProjectVerificationSingleReviewRequest, v app.ProjectVerificationSingleReview) bool {
	if v.Version != 1 || v.LaunchID != r.LaunchID || v.PlanDigest != r.ExpectedPlanDigest || v.CriterionID != r.CriterionID || v.CheckID != r.CheckID ||
		!v.ReviewOnly || v.AcceptanceGranted || v.ExecutionAuthority || v.TaskCompletionAuthorized || v.MemoryWriteAuthorized ||
		!validCheckoutWorkflowDigest(v.SlotDigest) || !validCheckoutWorkflowDigest(v.ClaimDigest) || !projectVerificationSingleArtifactRef(v.ClaimRef, "application/json", false) ||
		!projectVerificationSingleLaunch(v.TaskID) || !strings.HasPrefix(v.TaskID, "task_") || len(v.TaskID) <= len("task_") || v.TaskRevision == 0 || !validCheckoutWorkflowDigest(v.AcceptanceDigest) ||
		v.Check.CommandID != r.CheckID || v.Check.CommandIndex != 0 || !validCheckoutWorkflowDigest(v.Check.ArgumentsSHA256) ||
		!validCheckoutWorkflowDigest("sha256:"+v.Check.ContainerID) || v.Check.OutputSHA256 != v.Check.OutputRef.SHA256 || v.Check.OutputBytes != v.Check.OutputRef.Bytes ||
		!projectVerificationSingleArtifactRef(v.Check.ResultRef, "application/json", false) || !projectVerificationSingleArtifactRef(v.Check.OutputRef, "application/octet-stream", true) {
		return false
	}
	return v.CheckPassed && v.Status == "check_passed" && v.Check.Outcome == "completed" && v.Check.ExitCode == 0 ||
		!v.CheckPassed && v.Status == "check_failed" && v.Check.Outcome == "failed" && v.Check.ExitCode > 0
}

func validProjectVerificationSingleStatus(r app.ProjectVerificationSingleReviewRequest, v app.ProjectVerificationSingleStatus, observedErr error) bool {
	if v.Version != 1 || v.LaunchID != r.LaunchID || v.ExpectedPlanDigest != r.ExpectedPlanDigest || v.CriterionID != r.CriterionID || v.CheckID != r.CheckID ||
		!v.ReadOnly || !v.HistoricalOnly || v.CurrentTaskVerified || v.CurrentWorkspaceVerified || v.DispatchAuthorized || v.RecoveryAuthorized ||
		v.AcceptanceGranted || v.TaskCompletionAuthorized || v.MemoryWriteAuthorized || v.HostLiveness != "not_observed" || v.ContainerLiveness != "not_observed" {
		return false
	}
	noClaim := v.ClaimDigest == "" && v.ClaimRef == nil && v.Terminal == nil
	validClaim := validCheckoutWorkflowDigest(v.ClaimDigest) && v.ClaimRef != nil && projectVerificationSingleArtifactRef(*v.ClaimRef, "application/json", false)
	complete := observedErr == nil && v.ObservationComplete && validCheckoutWorkflowDigest(v.WorkspaceHash) && validCheckoutWorkflowDigest(v.StateScopeHash)
	switch v.Status {
	case "unavailable":
		return observedErr != nil && !v.ObservationComplete && !v.IndexObserved && v.WorkspaceHash == "" && v.StateScopeHash == "" && noClaim
	case "not_observed":
		return complete && noClaim
	case "claim_recorded":
		return complete && v.IndexObserved && validClaim && v.Terminal == nil
	case "results_recorded":
		return complete && v.IndexObserved && validClaim &&
			validProjectVerificationSingleTerminal(v.Terminal, r.LaunchID, r.ExpectedPlanDigest, r.CriterionID, r.CheckID, v.ClaimDigest, *v.ClaimRef) &&
			v.Terminal.WorkspaceHash == v.WorkspaceHash && v.Terminal.StateScopeHash == v.StateScopeHash
	default:
		return false
	}
}

func (command Command) workflowProjectVerifySingle(ctx context.Context, args []string) int {
	return command.workflowProjectVerifySingleInput(ctx, args, os.Stdin)
}

func (command Command) workflowProjectVerifySingleInput(ctx context.Context, args []string, reader io.Reader) int {
	if len(args) != 2 || !projectVerificationSinglePhase(args[0]) || args[1] != "--stdin" {
		fmt.Fprintln(command.Stderr, "usage: yifold workflow project-verify-single <preview|run|review|status> --stdin")
		fmt.Fprintln(command.Stderr, "Version 1 compact typed JSON: explicit workspace, disjoint state_dir, complete frozen configuration, config_fingerprint and matching phase. Preview/run require request with original task_id/anchor, launch_id, local_base, criterion_id, check_id, pinned local Docker program and 1..64 sorted file_paths (evidence pins, not a read ACL; full visible projection); run requires exact singular approval. Review/status require only their own historical launch_id, expected_plan_digest, criterion_id and check_id selector and original scope/configuration. No config files, credentials, Task creation, acceptance, memory writes, fallback or automatic retry.")
		fmt.Fprintln(command.Stderr, "Preprovision private canonical state_dir, state_dir/workspaces and state_dir/workspaces/sha256:<lowercase hex SHA-256 of exact canonical absolute workspace path bytes>. Owned mode 0700, no symlinks or default scope. Run exit 0 means a durable terminal receipt, not a passed check; review check_failed exits 4; status is historical observation, not current task/workspace or host/container liveness.")
		return ExitUsage
	}
	e, err := readProjectVerificationSingleEnvelope(args[0], reader)
	if err != nil {
		fmt.Fprintln(command.Stderr, projectVerificationSingleLabel+": invalid explicit request")
		return ExitUsage
	}
	scope := app.TaskScope{Workspace: e.Workspace, StateDir: e.StateDir, Config: e.Config}
	switch e.Phase {
	case "preview":
		v, err := command.Service.PreviewWorkflowProjectVerificationSingle(ctx, scope, *e.Request)
		if err != nil {
			return command.projectVerificationSingleFailure(err)
		}
		if !validProjectVerificationSinglePreview(e, v) {
			return command.projectVerificationSingleFailure(app.ErrStateCorrupt)
		}
		return command.writeProjectVerificationSingleResult(v)
	case "run":
		v, err := command.Service.RunWorkflowProjectVerificationSingle(ctx, scope, *e.Request, *e.Approval)
		return command.writeVerifiedProjectVerificationSingleRun(e, v, err)
	case "review":
		v, err := command.Service.ReviewWorkflowProjectVerificationSingle(ctx, scope, *e.Review)
		return command.writeVerifiedProjectVerificationSingleReview(*e.Review, v, err)
	case "status":
		v, err := command.Service.InspectWorkflowProjectVerificationSingleStatus(ctx, scope, *e.Status)
		return command.writeVerifiedProjectVerificationSingleStatus(*e.Status, v, err)
	}
	return ExitUsage
}

func (command Command) writeVerifiedProjectVerificationSingleRun(e projectVerificationSingleEnvelope, v app.ProjectVerificationSingleRun, err error) int {
	if err != nil {
		// 不把未知/取消后的终态观察视为成功；只输出已核对的原领取供冷查。
		if v.Claim.LaunchID != "" {
			if !validProjectVerificationSingleClaim(e, v) {
				return command.projectVerificationSingleFailure(app.ErrStateCorrupt)
			}
			v.Terminal = nil
			if code := command.writeProjectVerificationSingleResult(v); code != ExitOK {
				return code
			}
		}
		return command.projectVerificationSingleFailure(err)
	}
	if !validProjectVerificationSingleClaim(e, v) || !validProjectVerificationSingleTerminal(v.Terminal, v.Claim.LaunchID, v.Claim.PlanDigest, v.Claim.CriterionID, v.Claim.CheckID, v.ClaimDigest, v.ClaimRef) ||
		v.Terminal.SlotDigest != v.Claim.SlotDigest || v.Terminal.WorkspaceHash != v.Claim.WorkspaceHash || v.Terminal.StateScopeHash != v.Claim.StateScopeHash || !v.Terminal.StartedAt.Equal(v.Claim.StartedAt) {
		return command.projectVerificationSingleFailure(app.ErrStateCorrupt)
	}
	return command.writeProjectVerificationSingleResult(v)
}

func (command Command) writeVerifiedProjectVerificationSingleReview(r app.ProjectVerificationSingleReviewRequest, v app.ProjectVerificationSingleReview, err error) int {
	if err != nil {
		return command.projectVerificationSingleFailure(err)
	}
	if !validProjectVerificationSingleReview(r, v) {
		return command.projectVerificationSingleFailure(app.ErrStateCorrupt)
	}
	if code := command.writeProjectVerificationSingleResult(v); code != ExitOK {
		return code
	}
	if !v.CheckPassed {
		return ExitFailed
	}
	return ExitOK
}

func (command Command) writeVerifiedProjectVerificationSingleStatus(r app.ProjectVerificationSingleReviewRequest, v app.ProjectVerificationSingleStatus, err error) int {
	if !validProjectVerificationSingleStatus(r, v, err) {
		return command.projectVerificationSingleFailure(app.ErrStateCorrupt)
	}
	if code := command.writeProjectVerificationSingleResult(v); code != ExitOK {
		return code
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, projectVerificationSingleLabel+": historical status unavailable; no recovery or retry authorized")
		return exitFor(err)
	}
	return ExitOK
}

func (command Command) projectVerificationSingleFailure(err error) int {
	fmt.Fprintln(command.Stderr, projectVerificationSingleLabel+": verification rejected or unconfirmed; do not retry without inspecting the original claim")
	return exitFor(err)
}

func (command Command) writeProjectVerificationSingleResult(value any) int {
	if err := writeJSONChecked(command.Stdout, value); err != nil {
		markOutputErrorReported(command.Stdout)
		fmt.Fprintln(command.Stderr, projectVerificationSingleLabel+": result output failed; inspect the original claim before retrying")
		return ExitFailed
	}
	return ExitOK
}
