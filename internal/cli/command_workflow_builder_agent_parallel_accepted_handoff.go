package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

func (command Command) workflowBuilderAgentParallelAcceptedHandoff(ctx context.Context, args []string) int {
	const label = "workflow builder-agent-parallel-accepted-handoff"
	if !acceptedHandoffExactArgsV1(args) {
		return ExitUsage
	}
	flags := command.appFlags(label, "<original-launch-id> --decision-head <exact-accepted-head> --workspace <absolute> --state-dir <absolute> --json [--include-human-review-note]")
	head := flags.String("decision-head", "", "exact original accepted human decision head hash")
	include := flags.Bool("include-human-review-note", false, "include original human review note as historical background only")
	if !flags.parse(args, 1) || *head == "" || !flags.jsonOutput || flags.configPath != "" || !reviewedSkillAbsolutePath(flags.workspace) || !reviewedSkillAbsolutePath(flags.stateDir) {
		return ExitUsage
	}
	scope := app.WorkflowScope{Workspace: flags.workspace, StateDir: flags.stateDir, Config: config.Defaults()}
	view, e := command.Service.ReadAcceptedBuilderParallelJoinHandoffWithOptionsV1(ctx, scope, flags.Arg(0), *head, app.BuilderAgentParallelAcceptedHandoffOptionsV1{IncludeHumanReviewNote: *include})
	if e != nil {
		fmt.Fprintln(command.Stderr, label+": original accepted Join data unavailable; no task or authority created")
		return exitFor(e)
	}
	return command.writeJSONOutput(label, view)
}

// acceptedHandoffExactArgsV1 prevents Go flag's last-value-wins behavior on
// this receipt-only identity selector. Unknown/config/short/duplicate options
// and ambiguous positional values never reach scope/config/state reads.
func acceptedHandoffExactArgsV1(args []string) bool {
	seen := map[string]bool{}
	positionals := 0
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			if strings.TrimSpace(arg) == "" {
				return false
			}
			positionals++
			continue
		}
		name, value, inline := strings.Cut(arg, "=")
		if seen[name] {
			return false
		}
		seen[name] = true
		switch name {
		case "--json", "--include-human-review-note":
			if inline {
				return false
			}
		case "--decision-head", "--workspace", "--state-dir":
			if !inline {
				if i+1 == len(args) {
					return false
				}
				i++
				value = args[i]
			}
			if value == "" || strings.HasPrefix(value, "-") {
				return false
			}
		default:
			return false
		}
	}
	return positionals == 1 && seen["--json"] && seen["--decision-head"] && seen["--workspace"] && seen["--state-dir"]
}
