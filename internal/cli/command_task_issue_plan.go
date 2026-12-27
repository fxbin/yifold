// [INPUT]: 独立提供的任务与模板修订、审阅摘要、完整 Issue 来源和显式本地范围。
// [OUTPUT]: 仅报告元数据与已保存计划一致、已过期或无法核对；不回显来源或路径。
// [POS]: 只读复核，不改变 plan-ready、执行准入或人工验收。

// 本文件提供已保存计划的离线 Issue 来源复核入口。
package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/fxbin/yifold/internal/app"
)

// taskIssuePlanCheck 仅在所有审阅锚点和范围均明确时请求应用层核对，不从当前任务回填。
func (command Command) taskIssuePlanCheck(ctx context.Context, args []string) int {
	const label = "task issue-plan-check"
	const usage = "<task-id> --offline --workspace <path> --state-dir <path> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --issue-repository <namespace/repo> --issue-repository-id <repository-id> --issue <n> --issue-id <id> --issue-revision <sha256:...> [--config <path>] [--json]"
	flags := command.appFlags(label, usage)
	flags.SetOutput(io.Discard)
	offline := flags.Bool("offline", false, "compare local declarations only")
	var sourceFlags taskCreateSourceFlags
	sourceFlags.register(flags)
	task := flags.String("task-revision", "", "reviewed task revision")
	definition := flags.String("definition-revision", "", "saved definition revision")
	digest := flags.String("plan-digest", "", "reviewed plan digest")
	if !flags.parse(args, 1) || !*offline || !uniqueSnapshotFlags(args, flags) {
		fmt.Fprintln(command.Stderr, "Usage: yifold "+label+" "+usage)
		return ExitUsage
	}
	revision := func(raw string) uint64 {
		n, err := strconv.ParseUint(raw, 10, 63)
		if err != nil || strconv.FormatUint(n, 10) != raw {
			return 0
		}
		return n
	}
	plan := app.TaskPlanReviewAnchor{TaskRevision: revision(*task), DefinitionRevision: revision(*definition), Digest: *digest}
	source, err := sourceFlags.source()
	if err != nil || source == nil || plan.TaskRevision == 0 || plan.DefinitionRevision == 0 ||
		!validCheckoutWorkflowDigest(plan.Digest) || strings.TrimSpace(flags.workspace) == "" || strings.TrimSpace(flags.stateDir) == "" {
		fmt.Fprintln(command.Stderr, "Usage: yifold "+label+" "+usage)
		return ExitUsage
	}
	scope, err := command.taskScope(flags)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": configuration unavailable")
		return ExitUsage
	}
	anchor := app.TaskIssuePlanAnchor{Plan: plan, Source: *source}
	status := command.Service.CheckTaskIssuePlan(ctx, scope, app.TaskID(flags.Arg(0)), anchor)
	if flags.jsonOutput {
		result := struct {
			Status app.TaskIssuePlanStatus `json:"status"`
		}{Status: status}
		if exit := command.writeJSONOutput(label, result); exit != ExitOK {
			return exit
		}
	} else {
		fmt.Fprintln(command.Stdout, status, "(offline declarations only, no remote check, execution or approval)")
	}
	if status != app.TaskIssuePlanMatched {
		return ExitFailed
	}
	return ExitOK
}
