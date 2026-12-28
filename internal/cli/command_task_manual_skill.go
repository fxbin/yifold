// [INPUT]: 操作者选定的已准备任务、原工作流身份、同一技能包摘要与显式工作区。
// [OUTPUT]: 只读首启审阅，或精确确认后的原任务执行回执。
// [POS]: 不回退普通启动；参数和错误不解释外部文本或透露原始输入。

package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

const preparedSkillCLIExactInteger = uint64(1<<53 - 1)

var preparedSkillCLITaskID = regexp.MustCompile(`^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var preparedSkillCLIWorkflowID = regexp.MustCompile(`^wf_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

type preparedSkillCLIArgs struct {
	taskID                             app.TaskID
	options                            app.PreparedTaskFirstStartOptions
	skill, packageDigest, reviewDigest string
	workspace, stateDir, configPath    string
	json                               bool
}

// parsePreparedSkillCLIArgs 只接受两条命令明示的单值旗标。不能把旧目标/状态范围或重复证明带入首启。
func parsePreparedSkillCLIArgs(args []string, start bool) (preparedSkillCLIArgs, bool) {
	var result preparedSkillCLIArgs
	values := make(map[string]string)
	for index := 0; index < len(args); index++ {
		flag := args[index]
		if flag == "--json" {
			if result.json {
				return preparedSkillCLIArgs{}, false
			}
			result.json = true
			continue
		}
		switch flag {
		case "--prepared-revision", "--workflow-id", "--definition-revision", "--skill",
			"--expect-package-digest", "--workspace", "--state-dir", "--config", "--expect-review-digest":
			if flag == "--expect-review-digest" && !start || index+1 >= len(args) || values[flag] != "" {
				return preparedSkillCLIArgs{}, false
			}
			value := args[index+1]
			index++
			if value == "" || strings.HasPrefix(value, "-") {
				return preparedSkillCLIArgs{}, false
			}
			values[flag] = value
		default:
			if result.taskID != "" || !preparedSkillCLITaskID.MatchString(flag) {
				return preparedSkillCLIArgs{}, false
			}
			result.taskID = app.TaskID(flag)
		}
	}

	revision, revisionOK := preparedSkillCLIRevision(values["--prepared-revision"])
	definition, definitionOK := preparedSkillCLIRevision(values["--definition-revision"])
	workflowID := values["--workflow-id"]
	const limitedPrefix = "wf_reviewed_limit_"
	validWorkflow := preparedSkillCLIWorkflowID.MatchString(workflowID) ||
		(strings.HasPrefix(workflowID, limitedPrefix) && contract.ValidEvidenceDigest("sha256:"+strings.TrimPrefix(workflowID, limitedPrefix)))
	if result.taskID == "" || !revisionOK || revision < 2 || !definitionOK || !validWorkflow ||
		!app.ValidReviewedWorkspaceSkillName(values["--skill"]) ||
		!contract.ValidEvidenceDigest(values["--expect-package-digest"]) ||
		(start && !contract.ValidEvidenceDigest(values["--expect-review-digest"])) ||
		!reviewedSkillAbsolutePath(values["--workspace"]) || !reviewedSkillAbsolutePath(values["--state-dir"]) ||
		(values["--config"] != "" && !reviewedSkillAbsolutePath(values["--config"])) {
		return preparedSkillCLIArgs{}, false
	}
	result.options = app.PreparedTaskFirstStartOptions{Revision: revision, WorkflowID: app.WorkflowID(workflowID), DefinitionRevision: definition}
	result.skill = values["--skill"]
	result.packageDigest = values["--expect-package-digest"]
	result.reviewDigest = values["--expect-review-digest"]
	result.workspace, result.stateDir, result.configPath = values["--workspace"], values["--state-dir"], values["--config"]
	return result, true
}

func preparedSkillCLIRevision(raw string) (uint64, bool) {
	number, err := strconv.ParseUint(raw, 10, 64)
	return number, err == nil && number > 0 && number <= preparedSkillCLIExactInteger && strconv.FormatUint(number, 10) == raw
}

func preparedSkillCLIConfigFile(path string) bool {
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func (command Command) taskPreparedManualSkill(ctx context.Context, action string, args []string) int {
	label := "task " + action
	reference := action == "review-prepared-reference-skill" || action == "start-prepared-with-reference-skill"
	start := action == "start-prepared-with-skill" || action == "start-prepared-with-reference-skill"
	usage := "Usage: yifold " + label + " <task-id> --prepared-revision <n> --workflow-id <id> --definition-revision <n> --skill <name> --expect-package-digest <sha256> --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]"
	if start {
		usage += " --expect-review-digest <sha256>"
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usage)
		return ExitOK
	}
	parsed, valid := parsePreparedSkillCLIArgs(args, start)
	if !valid {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if !reviewedSkillDirectory(parsed.workspace) || !reviewedSkillDirectory(parsed.stateDir) {
		fmt.Fprintln(command.Stderr, "prepared skill task requires the original existing canonical workspace and state directories")
		return ExitFailed
	}
	if parsed.configPath != "" && !preparedSkillCLIConfigFile(parsed.configPath) {
		fmt.Fprintln(command.Stderr, "prepared skill task requires an available canonical configuration file")
		return ExitFailed
	}
	cfg, err := command.loadConfig(parsed.workspace, parsed.configPath, config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "prepared skill task configuration is unavailable or invalid")
		return ExitUsage
	}
	scope := app.TaskScope{Workspace: parsed.workspace, StateDir: parsed.stateDir, Config: cfg}
	if !start {
		reviewFn := command.Service.ReviewPreparedTaskSkillStart
		if reference {
			reviewFn = command.Service.ReviewPreparedTaskReferenceSkillStart
		}
		review, err := reviewFn(ctx, scope, parsed.taskID, parsed.options, parsed.skill, parsed.packageDigest)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+" failed:", preparedSkillCLIError{cause: err, message: "prepared skill review not confirmed"})
			return exitFor(err)
		}
		if !review.ReviewOnly || !contract.ValidEvidenceDigest(review.ReviewDigest) ||
			review.TaskID != parsed.taskID || review.PreparedRevision != parsed.options.Revision ||
			review.WorkflowID != parsed.options.WorkflowID || review.DefinitionRevision != parsed.options.DefinitionRevision ||
			review.Name != parsed.skill || review.PackageDigest != parsed.packageDigest || reference && (review.PackageFiles != 2 || review.ReferencePath == "" || !contract.ValidEvidenceDigest(review.ReferenceSHA256) || review.ReferenceBytes <= 0) || !reference && (review.PackageFiles != 1 || review.ReferencePath != "" || review.ReferenceSHA256 != "" || review.ReferenceBytes != 0) {
			fmt.Fprintln(command.Stderr, "prepared skill review did not match the original selection")
			return ExitFailed
		}
		if parsed.json {
			return command.writeJSONOutput(label, review)
		}
		fmt.Fprintf(command.Stdout, "任务 %s · 准备修订 %d · 工作流 %s · 定义修订 %d\n", review.TaskID, review.PreparedRevision, review.WorkflowID, review.DefinitionRevision)
		fmt.Fprintf(command.Stdout, "原任务审阅修订 %d · 工作区指纹 %s\n计划 %s · 定义 %s\n配置 %s · 验收 %s\n", review.ReviewedTaskRevision, review.WorkspaceHash, review.ReviewedPlanDigest, review.DefinitionSHA256, review.ConfigFingerprint, review.AcceptanceDigest)
		fmt.Fprintf(command.Stdout, "所选技能 %s · %d 个文件 · %d 字节\n包摘要 %s\n说明摘要 %s · 内容摘要 %s · 来源摘要 %s\n", review.Name, review.PackageFiles, review.PackageBytes, review.PackageDigest, review.SkillSHA256, review.ContentDigest, review.SourceDigest)
		if reference {
			fmt.Fprintf(command.Stdout, "引用 %s · %d 字节 · %s\n", review.ReferencePath, review.ReferenceBytes, review.ReferenceSHA256)
		}
		fmt.Fprintf(command.Stdout, "模型 %q · 协议 %q · 来源 %q · 准入 %q/%q\n逻辑请求上限 %d · 输入 token %d · 输出 token %d · 时限 %q\n",
			review.ProviderModel, review.ProviderProtocol, review.ProviderOrigin, review.ProviderAdmission, review.ProviderAdmissionStatus, review.MaxModelRequests, review.MaxInputTokens, review.MaxOutputTokens, review.MaxWallTime)
		fmt.Fprintf(command.Stdout, "首启审阅摘要 %s\n只读审阅；未启动任务、未请求模型，不代表验收或额外权限。\n", review.ReviewDigest)
		return ExitOK
	}
	startFn := command.Service.StartPreparedTaskWithReviewedSkill
	if reference {
		startFn = command.Service.StartPreparedTaskWithReviewedReferenceSkill
	}
	view, err := startFn(ctx, scope, parsed.taskID, parsed.options, parsed.skill, parsed.packageDigest, parsed.reviewDigest)
	if (view.ID != "" && view.ID != parsed.taskID) || (view.WorkflowBinding != nil && view.WorkflowBinding.WorkflowID != string(parsed.options.WorkflowID)) ||
		(view.Workflow != nil && view.Workflow.WorkflowID != string(parsed.options.WorkflowID)) || (view.ID == "" && err == nil) {
		fmt.Fprintln(command.Stderr, "prepared skill start identity did not match; inspect the original task and do not start again")
		return ExitFailed
	}
	if err != nil {
		err = preparedSkillCLIStartError(err)
	}
	return command.reportTaskExecution(label, parsed.json, view, err)
}

// 保留原退出码与可核实 TaskView，错误展示不回显底层路径、配置、外部响应。
type preparedSkillCLIError struct {
	cause   error
	message string
}

func (err preparedSkillCLIError) Error() string { return err.message }
func (err preparedSkillCLIError) Unwrap() error { return err.cause }

func preparedSkillCLIStartError(err error) error {
	message := "prepared skill start not confirmed; inspect the original task and workflow; do not retry or fall back to an ordinary start"
	var waiting *ports.WaitingApprovalError
	switch {
	case errors.Is(err, app.ErrManualSkillFirstDispatchUnconfirmed):
		message = "reviewed manual skill first dispatch is unconfirmed; inspect the original task and workflow; do not start again"
	case errors.As(err, &waiting):
		message = "original task waiting for exact tool approval"
	case errors.Is(err, app.ErrWaitingReconcile):
		message = "original task has an unresolved operation; inspect and reconcile the original operation"
	case errors.Is(err, context.Canceled):
		message = "original task start cancelled; inspect original state before any further action"
	}
	return preparedSkillCLIError{cause: err, message: message}
}
