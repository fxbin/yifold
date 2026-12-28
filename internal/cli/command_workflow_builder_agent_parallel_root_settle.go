package cli

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const builderParallelRootSettleActionV1 = "builder-agent-parallel-roots-settle"
const builderParallelRootSettleUsageV1 = "Usage: yifold workflow builder-agent-parallel-roots-settle <launch-id> --run-id <original> --expected-seq <n> --expected-event-hash <hash> --workspace <absolute> --state-dir <absolute> --config <absolute> --json [--from-finished-response]"

var builderSettleLaunchShapeV1 = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$")
var builderSettleRunShapeV1 = regexp.MustCompile("^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$")

type builderSettleArgsV1 struct {
	launch, run, head, workspace, state, config string
	seq                                         uint64
	fromResponse                                bool
}

func parseBuilderSettleArgsV1(args []string) (builderSettleArgsV1, bool) {
	var p builderSettleArgsV1
	if (len(args) != 14 && len(args) != 15) || !builderSettleLaunchShapeV1.MatchString(args[0]) || string(contract.Redact([]byte(args[0]))) != args[0] {
		return p, false
	}
	p.launch = args[0]
	seen := map[string]bool{}
	values := map[string]string{}
	for i := 1; i < len(args); i++ {
		flag := args[i]
		if seen[flag] {
			return builderSettleArgsV1{}, false
		}
		seen[flag] = true
		if flag == "--from-finished-response" {
			p.fromResponse = true
			continue
		}
		if flag == "--json" {
			continue
		}
		switch flag {
		case "--run-id", "--expected-seq", "--expected-event-hash", "--workspace", "--state-dir", "--config":
		default:
			return builderSettleArgsV1{}, false
		}
		i++
		if i >= len(args) || args[i] == "" || strings.HasPrefix(args[i], "--") {
			return builderSettleArgsV1{}, false
		}
		values[flag] = args[i]
	}
	p.run, p.head, p.workspace, p.state, p.config = values["--run-id"], values["--expected-event-hash"], values["--workspace"], values["--state-dir"], values["--config"]
	var ok bool
	p.seq, ok = preparedSkillCLIRevision(values["--expected-seq"])
	if len(values) != 6 || !seen["--json"] || !ok || !builderSettleRunShapeV1.MatchString(p.run) || !contract.ValidEvidenceDigest("sha256:"+p.head) || !reviewedSkillAbsolutePath(p.workspace) || !reviewedSkillAbsolutePath(p.state) || !reviewedSkillAbsolutePath(p.config) {
		return builderSettleArgsV1{}, false
	}
	return p, true
}

func (command Command) workflowBuilderAgentParallelRootSettleV1(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, builderParallelRootSettleUsageV1)
		return ExitOK
	}
	p, ok := parseBuilderSettleArgsV1(args)
	if !ok {
		fmt.Fprintln(command.Stderr, builderParallelRootSettleUsageV1)
		return ExitUsage
	}
	fail := func(e error) int {
		fmt.Fprintln(command.Stderr, "original read-only final root settlement not confirmed; read original launch, do not retry unknown")
		if e == nil {
			return ExitFailed
		}
		return exitFor(e)
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) || !preparedSkillCLIConfigFile(p.config) {
		return fail(nil)
	}
	cfg, e := command.loadConfig(p.workspace, p.config, config.Overrides{})
	if e != nil {
		return fail(e)
	}
	settle := command.Service.SettleBuilderAgentParallelRootV1
	suffix := uint64(1)
	if p.fromResponse {
		settle = command.Service.SettleBuilderAgentParallelRootResponseV1
		suffix = 5
	}
	got, e := settle(ctx, app.WorkflowScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}, p.launch, domain.RunID(p.run), p.seq, p.head)
	if e != nil || ctx.Err() != nil || got.Status != "roots_succeeded" {
		return fail(e)
	}
	selected := false
	for _, r := range got.Roots {
		if r.RunID == domain.RunID(p.run) && r.Sequence == p.seq+suffix && contract.ValidEvidenceDigest("sha256:"+r.EventHash) && contract.ValidEvidenceDigest(r.ResponseDigest) {
			selected = true
		}
	}
	if !selected || got.Roots[0].RunID == got.Roots[1].RunID {
		return fail(nil)
	}
	return command.writeJSONOutput("workflow "+builderParallelRootSettleActionV1, got)
}
