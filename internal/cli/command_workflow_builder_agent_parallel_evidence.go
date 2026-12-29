// 冷读同一原团队的准确事件头证据，不产生审批、执行或接受权限。
package cli

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const builderParallelTeamEvidenceCommandV1 = "builder-agent-parallel-evidence"
const builderParallelTeamEvidenceUsageV1 = "Usage: yifold workflow " + builderParallelTeamEvidenceCommandV1 + " <original-launch-id> --expect-head <raw64> --workspace <absolute> --state-dir <absolute> --json"

var builderParallelTeamEvidenceLaunchIDV1 = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

type builderParallelTeamEvidenceArgsV1 struct {
	launchID, head, workspace, state string
}

func parseBuilderParallelTeamEvidenceArgsV1(args []string) (p builderParallelTeamEvidenceArgsV1, ok bool) {
	if len(args) == 0 || !builderParallelTeamEvidenceLaunchIDV1.MatchString(args[0]) || string(contract.Redact([]byte(args[0]))) != args[0] {
		return p, false
	}
	p.launchID = args[0]
	seen := map[string]bool{}
	values := map[string]string{}
	for i := 1; i < len(args); i++ {
		k := args[i]
		if seen[k] {
			return p, false
		}
		seen[k] = true
		switch k {
		case "--json":
			continue
		case "--expect-head", "--workspace", "--state-dir":
		default:
			return p, false
		}
		i++
		if i >= len(args) || args[i] == "" || strings.HasPrefix(args[i], "-") || strings.TrimSpace(args[i]) != args[i] {
			return p, false
		}
		values[k] = args[i]
	}
	p.head, p.workspace, p.state = values["--expect-head"], values["--workspace"], values["--state-dir"]
	return p, seen["--json"] && contract.ValidEvidenceDigest("sha256:"+p.head) && reviewedSkillAbsolutePath(p.workspace) && reviewedSkillAbsolutePath(p.state)
}

func (command Command) workflowBuilderParallelTeamEvidenceV1(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, builderParallelTeamEvidenceUsageV1)
		fmt.Fprintln(command.Stdout, "Read exact original waiting-human or accepted Join evidence. No execution or Task acceptance authority.")
		return ExitOK
	}
	p, ok := parseBuilderParallelTeamEvidenceArgsV1(args)
	if !ok {
		fmt.Fprintln(command.Stderr, builderParallelTeamEvidenceUsageV1)
		return ExitUsage
	}
	const label = "workflow " + builderParallelTeamEvidenceCommandV1
	scope := app.WorkflowScope{Workspace: p.workspace, StateDir: p.state, Config: config.Defaults()}
	v, e := command.Service.ReadBuilderParallelTeamEvidenceV1(ctx, scope, p.launchID, p.head)
	if e != nil {
		fmt.Fprintln(command.Stderr, label+": original team evidence unavailable at requested head; no new authority or Task acceptance")
		return exitFor(e)
	}
	return command.writeJSONOutput(label, v)
}
