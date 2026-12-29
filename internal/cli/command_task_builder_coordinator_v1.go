// 明确选定的原任务只允许独立预览与单次无工具候选生成。
package cli

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const taskCoordinatorPreviewV1 = "builder-coordinator-preview"
const taskCoordinatorGenerateV1 = "builder-coordinator-generate"
const taskCoordinatorPreviewUsageV1 = "yifold task " + taskCoordinatorPreviewV1 + " <task-id> --expected-revision <n> --preset <name> --workspace <absolute> --state-dir <absolute> --config <absolute> --json [--max-wall-seconds <20..120>] [--max-output-tokens <4000..16384>] [--preserve-reviewed-paths] [--strict-four-node-schema] [--fixed-topology-text]"
const taskCoordinatorGenerateUsageV1 = "yifold task " + taskCoordinatorGenerateV1 + " <original-review.json> --confirm-digest <sha256> --allow-task-goal-criteria-send --workspace <absolute> --state-dir <absolute> --config <absolute> --json"

var taskCoordinatorTaskIDV1 = regexp.MustCompile(`^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

type taskCoordinatorArgsV1 struct {
	subject  string
	values   map[string]string
	revision uint64
	options  app.TaskBuilderCoordinatorOptionsV1
}

func parseTaskCoordinatorArgsV1(action string, args []string) (p taskCoordinatorArgsV1, ok bool) {
	preview := action == taskCoordinatorPreviewV1
	if !preview && action != taskCoordinatorGenerateV1 || len(args) == 0 || args[0] == "" || strings.HasPrefix(args[0], "-") {
		return p, false
	}
	p.subject = args[0]
	p.values = map[string]string{}
	permitted := map[string]bool{"--workspace": true, "--state-dir": true, "--config": true}
	if preview {
		permitted["--expected-revision"] = true
		permitted["--preset"] = true
		permitted["--max-wall-seconds"] = false // 可选，仅预览。
		permitted["--max-output-tokens"] = false
	} else {
		permitted["--confirm-digest"] = true
	}
	jsonOut, consent := false, false
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--json":
			if jsonOut {
				return p, false
			}
			jsonOut = true
		case "--preserve-reviewed-paths":
			if !preview || p.options.PreserveReviewedPaths {
				return p, false
			}
			p.options.PreserveReviewedPaths = true
		case "--strict-four-node-schema":
			if !preview || p.options.StrictFourNodeSchema || p.options.FixedTopologyText {
				return p, false
			}
			p.options.StrictFourNodeSchema = true
		case "--fixed-topology-text":
			if !preview || p.options.FixedTopologyText || p.options.StrictFourNodeSchema {
				return p, false
			}
			p.options.FixedTopologyText = true
		case "--allow-task-goal-criteria-send":
			if preview || consent {
				return p, false
			}
			consent = true
		default:
			if _, known := permitted[a]; !known || p.values[a] != "" || i+1 >= len(args) {
				return p, false
			}
			i++
			v := args[i]
			if v == "" || strings.HasPrefix(v, "-") || strings.TrimSpace(v) != v {
				return p, false
			}
			p.values[a] = v
		}
	}
	if !jsonOut || !preview && !consent {
		return p, false
	}
	for key, required := range permitted {
		if required && p.values[key] == "" {
			return p, false
		}
	}
	for _, k := range []string{"--workspace", "--state-dir", "--config"} {
		if !reviewedSkillAbsolutePath(p.values[k]) {
			return p, false
		}
	}
	if preview {
		n, e := strconv.ParseUint(p.values["--expected-revision"], 10, 64)
		if e != nil || n < 1 || n > 1<<53-1 || strconv.FormatUint(n, 10) != p.values["--expected-revision"] || !taskCoordinatorTaskIDV1.MatchString(p.subject) {
			return p, false
		}
		p.revision = n
		if raw := p.values["--max-wall-seconds"]; raw != "" {
			wall, e := strconv.ParseUint(raw, 10, 64)
			if e != nil || wall < 20 || wall > 120 || strconv.FormatUint(wall, 10) != raw {
				return p, false
			}
			p.options.MaxWallSeconds = int(wall)
		}
		if raw := p.values["--max-output-tokens"]; raw != "" {
			output, e := strconv.ParseUint(raw, 10, 64)
			if e != nil || output < 4000 || output > 16384 || strconv.FormatUint(output, 10) != raw {
				return p, false
			}
			p.options.MaxOutputTokens = int(output)
		}
	} else if !reviewedSkillAbsolutePath(p.subject) || !contract.ValidEvidenceDigest(p.values["--confirm-digest"]) {
		return p, false
	}
	return p, true
}

// 只根据应用层原尝试的专名事实提供诊断，不回显响应或推断远端结果。
func taskCoordinatorGenerateFailureV1(err error) string {
	message := "original coordinator attempt not confirmed; do not retry this review"
	if errors.Is(err, app.ErrTaskBuilderCoordinatorDeadlineV1) {
		message = "original coordinator deadline reached; attempt consumed or unconfirmed; do not retry this review"
	}
	return message + taskCoordinatorFailureObservationSuffixV1(err)
}

func (command Command) taskBuilderCoordinatorV1(ctx context.Context, action string, args []string) int {
	usage := taskCoordinatorPreviewUsageV1
	if action == taskCoordinatorGenerateV1 {
		usage = taskCoordinatorGenerateUsageV1
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usage)
		return ExitOK
	}
	p, ok := parseTaskCoordinatorArgsV1(action, args)
	if !ok {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	label := "task " + action
	var review app.TaskBuilderCoordinatorReviewV1
	if action == taskCoordinatorGenerateV1 {
		var e error
		review, e = app.ReadTaskBuilderCoordinatorReviewFileV1(p.subject, p.values["--confirm-digest"])
		if e != nil {
			return ExitUsage
		}
	}
	cfg, e := command.loadConfig(p.values["--workspace"], p.values["--config"], config.Overrides{})
	if e != nil {
		return ExitUsage
	}
	scope := app.TaskScope{Workspace: p.values["--workspace"], StateDir: p.values["--state-dir"], Config: cfg}
	if action == taskCoordinatorPreviewV1 {
		v, e := command.Service.PreviewTaskBuilderCoordinatorWithOptionsV1(ctx, scope, app.TaskID(p.subject), p.revision, p.values["--preset"], p.options)
		if e != nil {
			fmt.Fprintln(command.Stderr, label+": exact original task or admission unavailable; no model requested")
			return exitFor(e)
		}
		return command.writeJSONOutput(label, v)
	}
	v, e := command.Service.GenerateTaskBuilderCoordinatorV1(ctx, scope, review, p.values["--confirm-digest"])
	if e != nil {
		fmt.Fprintln(command.Stderr, label+": "+taskCoordinatorGenerateFailureV1(e))
		return exitFor(e)
	}
	return command.writeJSONOutput(label, v)
}
