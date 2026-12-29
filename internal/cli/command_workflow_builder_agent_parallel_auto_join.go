// Explicit finite automatic Join: a separate local confirmation of the original
// reviewed graph and the future two bounded root answers, not later authority.
package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

const builderAutoJoinPreviewV1 = "builder-agent-parallel-auto-join-preview"
const builderAutoJoinStartV1 = "builder-agent-parallel-auto-join-start"
const builderAutoJoinBudgetUsageV1 = " [--root-max-turns <1..4> --root-max-tool-calls <1..6> --total-max-model-requests <1..9> [--budget-aware]]"
const builderAutoJoinPreviewUsageV1 = "yifold workflow " + builderAutoJoinPreviewV1 + " <draft-id> --revision <n> --preset <name> --launch-id <id> --workspace <absolute> --state-dir <absolute> --config <absolute> --json" + builderAutoJoinBudgetUsageV1
const builderAutoJoinStartUsageV1 = "yifold workflow " + builderAutoJoinStartV1 + " <original-review.json> --confirm-digest <sha256> --allow-original-root-answers --workspace <absolute> --state-dir <absolute> --config <absolute> --json"

type builderAutoJoinArgsV1 struct {
	subject        string
	values         map[string]string
	revision       uint64
	parallelBudget *app.BuilderAgentParallelBudgetV1
}

func parseBuilderAutoJoinBudgetV1(values map[string]string) (*app.BuilderAgentParallelBudgetV1, bool) {
	if values["--root-max-turns"] == "" && values["--root-max-tool-calls"] == "" && values["--total-max-model-requests"] == "" {
		return nil, true
	}
	parse := func(key string, max uint64) (uint64, bool) {
		raw := values[key]
		n, err := strconv.ParseUint(raw, 10, 64)
		return n, err == nil && n > 0 && n <= max && strconv.FormatUint(n, 10) == raw
	}
	turns, turnsOK := parse("--root-max-turns", 4)
	tools, toolsOK := parse("--root-max-tool-calls", 6)
	total, totalOK := parse("--total-max-model-requests", 9)
	// 两个根各自保留声明的上限，另为一次原 Join 保留一份。
	if !turnsOK || !toolsOK || !totalOK || total < 2*turns+1 {
		return nil, false
	}
	return &app.BuilderAgentParallelBudgetV1{RootMaxTurns: int(turns), RootMaxToolCalls: int(tools), TotalMaxModelRequests: total}, true
}

func parseBuilderAutoJoinArgsV1(action string, args []string) (builderAutoJoinArgsV1, bool) {
	var p builderAutoJoinArgsV1
	preview := action == builderAutoJoinPreviewV1
	if !preview && action != builderAutoJoinStartV1 || len(args) == 0 || args[0] == "" || strings.HasPrefix(args[0], "-") {
		return p, false
	}
	p.subject = args[0]
	p.values = map[string]string{}
	permitted := map[string]bool{"--workspace": true, "--state-dir": true, "--config": true}
	if preview {
		for _, k := range []string{"--revision", "--preset", "--launch-id"} {
			permitted[k] = true
		}
		for _, k := range []string{"--root-max-turns", "--root-max-tool-calls", "--total-max-model-requests"} {
			permitted[k] = false // 可选，但须共同出现。
		}
	} else {
		permitted["--confirm-digest"] = true
	}
	jsonOut, consent, budgetAware := false, false, false
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--json":
			if jsonOut {
				return p, false
			}
			jsonOut = true
		case "--budget-aware":
			if !preview || budgetAware {
				return p, false
			}
			budgetAware = true
		case "--allow-original-root-answers":
			if preview || consent {
				return p, false
			}
			consent = true
		default:
			if _, known := permitted[a]; !known || p.values[a] != "" || i+1 >= len(args) {
				return p, false
			}
			i++
			if args[i] == "" || strings.HasPrefix(args[i], "-") || strings.TrimSpace(args[i]) != args[i] {
				return p, false
			}
			p.values[a] = args[i]
		}
	}
	if !jsonOut || (!preview && !consent) {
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
		n, e := strconv.ParseUint(p.values["--revision"], 10, 64)
		if e != nil || n == 0 || strconv.FormatUint(n, 10) != p.values["--revision"] {
			return p, false
		}
		p.revision = n
		var ok bool
		p.parallelBudget, ok = parseBuilderAutoJoinBudgetV1(p.values)
		if !ok {
			return p, false
		}
		if budgetAware {
			if p.parallelBudget == nil {
				return p, false
			}
			p.parallelBudget.CueVersion = 1
		}
	} else if !reviewedSkillAbsolutePath(p.subject) {
		return p, false
	}
	return p, true
}

func (command Command) workflowBuilderAgentParallelAutoJoinV1(ctx context.Context, action string, args []string) int {
	usage := builderAutoJoinPreviewUsageV1
	if action == builderAutoJoinStartV1 {
		usage = builderAutoJoinStartUsageV1
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usage)
		return ExitOK
	}
	p, ok := parseBuilderAutoJoinArgsV1(action, args)
	if !ok {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	cfg, e := command.loadConfig(p.values["--workspace"], p.values["--config"], config.Overrides{})
	if e != nil {
		return ExitUsage
	}
	scope := app.WorkflowScope{Workspace: p.values["--workspace"], StateDir: p.values["--state-dir"], Config: cfg}
	label := "workflow " + action
	fail := func(e error) int {
		fmt.Fprintln(command.Stderr, label+": original finite auto-join not confirmed; read original launch, do not retry")
		return exitFor(e)
	}
	if action == builderAutoJoinPreviewV1 {
		view, e := command.Service.PreviewBuilderAgentParallelAutoJoinV1(ctx, scope, app.BuilderAgentSelection{DraftID: p.subject, Revision: p.revision, Preset: p.values["--preset"], LaunchID: p.values["--launch-id"], ParallelBudget: p.parallelBudget})
		if e != nil {
			return fail(e)
		}
		return command.writeJSONOutput(label, view)
	}
	confirm := p.values["--confirm-digest"]
	review, e := app.ReadBuilderAgentParallelRootsReviewFileV1(p.subject, confirm)
	if e != nil || review.Claim.AutoJoin == nil {
		return ExitUsage
	}
	out, e := command.Service.StartBuilderAgentParallelAutoJoinV1(ctx, scope, review, confirm, nil)
	if e != nil {
		return fail(e)
	}
	return command.writeJSONOutput(label, out)
}
