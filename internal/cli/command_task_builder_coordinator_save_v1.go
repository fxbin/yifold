// 原一次 Coordinator 的候选，仅经独立本机审阅保存草案。
package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const taskCoordinatorSavePreviewV1 = "builder-coordinator-save-preview"
const taskCoordinatorSaveV1 = "builder-coordinator-save"
const taskCoordinatorSaveStatusV1 = "builder-coordinator-save-status"
const taskCoordinatorSavePreviewUsageV1 = "yifold task " + taskCoordinatorSavePreviewV1 + " <candidate.json> --candidate-digest <sha256> --draft-id <new-id> --workspace <absolute> --state-dir <absolute> --json"
const taskCoordinatorSaveUsageV1 = "yifold task " + taskCoordinatorSaveV1 + " <save-review.json> --confirm-digest <sha256> --workspace <absolute> --state-dir <absolute> --json"
const taskCoordinatorSaveStatusUsageV1 = "yifold task " + taskCoordinatorSaveStatusV1 + " <save-review.json> --confirm-digest <sha256> --workspace <absolute> --state-dir <absolute> --json"

func parseTaskCoordinatorSaveArgsV1(action string, args []string) (taskCoordinatorArgsV1, bool) {
	var p taskCoordinatorArgsV1
	preview := action == taskCoordinatorSavePreviewV1
	if !preview && action != taskCoordinatorSaveV1 && action != taskCoordinatorSaveStatusV1 || len(args) == 0 || !reviewedSkillAbsolutePath(args[0]) {
		return p, false
	}
	p.subject = args[0]
	p.values = map[string]string{}
	permitted := map[string]bool{"--workspace": true, "--state-dir": true}
	digest := "--confirm-digest"
	if preview {
		digest = "--candidate-digest"
		permitted["--draft-id"] = true
	}
	permitted[digest] = true
	jsonOut := false
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "--json" {
			if jsonOut {
				return p, false
			}
			jsonOut = true
			continue
		}
		if !permitted[a] || p.values[a] != "" || i+1 >= len(args) {
			return p, false
		}
		i++
		v := args[i]
		if v == "" || strings.HasPrefix(v, "-") || strings.TrimSpace(v) != v {
			return p, false
		}
		p.values[a] = v
	}
	return p, jsonOut && len(p.values) == len(permitted) && reviewedSkillAbsolutePath(p.values["--workspace"]) && reviewedSkillAbsolutePath(p.values["--state-dir"]) && contract.ValidEvidenceDigest(p.values[digest])
}
func (command Command) taskBuilderCoordinatorSaveV1(ctx context.Context, action string, args []string) int {
	usage := taskCoordinatorSavePreviewUsageV1
	if action == taskCoordinatorSaveV1 {
		usage = taskCoordinatorSaveUsageV1
	} else if action == taskCoordinatorSaveStatusV1 {
		usage = taskCoordinatorSaveStatusUsageV1
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usage)
		return ExitOK
	}
	p, ok := parseTaskCoordinatorSaveArgsV1(action, args)
	if !ok {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	scope := app.TaskScope{Workspace: p.values["--workspace"], StateDir: p.values["--state-dir"], Config: config.Defaults()}
	label := "task " + action
	if action == taskCoordinatorSavePreviewV1 {
		c, e := app.ReadTaskBuilderCoordinatorCandidateFileV1(p.subject, p.values["--candidate-digest"])
		if e != nil {
			return ExitUsage
		}
		v, e := command.Service.PreviewTaskBuilderCoordinatorSaveV1(ctx, scope, c, p.values["--candidate-digest"], p.values["--draft-id"])
		if e != nil {
			fmt.Fprintln(command.Stderr, label+": original candidate or local save slot not verified; no save requested")
			return exitFor(e)
		}
		return command.writeJSONOutput(label, v)
	}
	review, e := app.ReadTaskBuilderCoordinatorSaveReviewFileV1(p.subject, p.values["--confirm-digest"])
	if e != nil {
		return ExitUsage
	}
	var v app.TaskBuilderCoordinatorSavedViewV1
	if action == taskCoordinatorSaveStatusV1 {
		v, e = command.Service.ReadTaskBuilderCoordinatorSavedV1(ctx, scope, review, p.values["--confirm-digest"])
	} else {
		v, e = command.Service.SaveTaskBuilderCoordinatorCandidateV1(ctx, scope, review, p.values["--confirm-digest"])
	}
	if e != nil {
		fmt.Fprintln(command.Stderr, label+": original save not confirmed; read original save status, do not retry")
		return exitFor(e)
	}
	return command.writeJSONOutput(label, v)
}
