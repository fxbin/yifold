// 显式绑定原已接受 Join 的本机进展审阅、确认和冷读。
package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const taskBuilderJoinProgressReviewV1 = "review-builder-join-progress"
const taskBuilderJoinProgressConfirmV1 = "confirm-builder-join-progress"
const taskBuilderJoinProgressReadV1 = "read-builder-join-progress"

func taskBuilderJoinProgressUsageV1(action string) string {
	subject := "<progress-review.json> --expect-review-digest <sha256>"
	if action == taskBuilderJoinProgressReviewV1 {
		subject = "<original-launch-id> --decision-head <64hex> [--include-human-review-note]"
	}
	if action == taskBuilderJoinProgressConfirmV1 {
		subject += " --allow-progress-update"
	}
	return "yifold task " + action + " " + subject + " --save-review <absolute original-save-review.json> --expect-save-review-digest <sha256> --workspace <absolute> --state-dir <absolute> --json"
}

type taskBuilderJoinProgressArgsV1 struct {
	taskCoordinatorArgsV1
	includeHumanReviewNote bool
}

func parseTaskBuilderJoinProgressV1(action string, args []string) (taskBuilderJoinProgressArgsV1, bool) {
	var p taskBuilderJoinProgressArgsV1
	preview := action == taskBuilderJoinProgressReviewV1
	confirm := action == taskBuilderJoinProgressConfirmV1
	if !preview && !confirm && action != taskBuilderJoinProgressReadV1 || len(args) == 0 || args[0] == "" || strings.HasPrefix(args[0], "-") || strings.TrimSpace(args[0]) != args[0] || !preview && !reviewedSkillAbsolutePath(args[0]) {
		return p, false
	}
	p.subject = args[0]
	p.values = map[string]string{}
	permitted := map[string]bool{"--workspace": true, "--state-dir": true, "--save-review": true, "--expect-save-review-digest": true}
	digest := "--expect-review-digest"
	if preview {
		digest = "--decision-head"
	}
	permitted[digest] = true
	var jsonOut, allow bool
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "--json" {
			if jsonOut {
				return p, false
			}
			jsonOut = true
			continue
		}
		if a == "--include-human-review-note" {
			if !preview || p.includeHumanReviewNote {
				return p, false
			}
			p.includeHumanReviewNote = true
			continue
		}
		if a == "--allow-progress-update" {
			if !confirm || allow {
				return p, false
			}
			allow = true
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
	d := p.values[digest]
	valid := contract.ValidEvidenceDigest(d)
	if preview {
		valid = len(d) == 64 && contract.ValidEvidenceDigest("sha256:"+d)
	}
	return p, jsonOut && confirm == allow && len(p.values) == len(permitted) && valid && contract.ValidEvidenceDigest(p.values["--expect-save-review-digest"]) && reviewedSkillAbsolutePath(p.values["--save-review"]) && reviewedSkillAbsolutePath(p.values["--workspace"]) && reviewedSkillAbsolutePath(p.values["--state-dir"])
}

func (command Command) taskBuilderJoinProgressV1(ctx context.Context, action string, args []string) int {
	usage := taskBuilderJoinProgressUsageV1(action)
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usage)
		return ExitOK
	}
	p, ok := parseTaskBuilderJoinProgressV1(action, args)
	if !ok {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	scope := app.TaskScope{Workspace: p.values["--workspace"], StateDir: p.values["--state-dir"], Config: config.Defaults()}
	saveDigest := p.values["--expect-save-review-digest"]
	save, e := app.ReadTaskBuilderCoordinatorSaveReviewFileV1(p.values["--save-review"], saveDigest)
	if e != nil {
		return ExitUsage
	}
	label := "task " + action
	if action == taskBuilderJoinProgressReviewV1 {
		v, e := command.Service.ReviewTaskBuilderJoinProgressWithOptionsV1(ctx, scope, save, saveDigest, p.subject, p.values["--decision-head"], app.TaskBuilderJoinProgressOptionsV1{IncludeHumanReviewNote: p.includeHumanReviewNote})
		if e != nil {
			fmt.Fprintln(command.Stderr, label+": original Task and accepted Join not verified; no progress update")
			return exitFor(e)
		}
		return command.writeJSONOutput(label, v)
	}
	digest := p.values["--expect-review-digest"]
	review, e := app.ReadTaskBuilderJoinProgressReviewFileV1(p.subject, digest)
	if e != nil {
		return ExitUsage
	}
	var v app.TaskBuilderJoinProgressViewV1
	if action == taskBuilderJoinProgressReadV1 {
		v, e = command.Service.ReadTaskBuilderJoinProgressV1(ctx, scope, save, saveDigest, review, digest)
	} else {
		v, e = command.Service.ConfirmTaskBuilderJoinProgressV1(ctx, scope, save, saveDigest, review, digest)
	}
	if e != nil {
		fmt.Fprintln(command.Stderr, label+": original progress not confirmed; read same original review, do not retry automatically")
		return exitFor(e)
	}
	return command.writeJSONOutput(label, v)
}
