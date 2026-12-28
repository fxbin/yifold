package cli

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

const skillStageObservationUsage = "Usage: yifold inspect --skill-stage-publication --workspace <absolute-directory> --state-dir <absolute-directory> --config <absolute-file> --operation-id <op> --started-event-hash <64-lowercase-hex> --json <run>"

var stageInspectRunID = regexp.MustCompile(`^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var stageInspectOperationID = regexp.MustCompile(`^op_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

type skillStageInspectArgs struct{ workspace, state, config, run, op, hash string }

func parseSkillStageInspectArgs(args []string) (q skillStageInspectArgs, valid bool) {
	values := map[string]string{}
	allowed := map[string]bool{"--workspace": true, "--state-dir": true, "--config": true, "--operation-id": true, "--started-event-hash": true}
	selector, jsonOut := false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--skill-stage-publication":
			if selector {
				return q, false
			}
			selector = true
			continue
		case "--json":
			if jsonOut {
				return q, false
			}
			jsonOut = true
			continue
		}
		if allowed[a] {
			if i+1 >= len(args) || values[a] != "" {
				return q, false
			}
			i++
			if args[i] == "" || strings.HasPrefix(args[i], "-") {
				return q, false
			}
			values[a] = args[i]
			continue
		}
		if !stageInspectRunID.MatchString(a) || q.run != "" {
			return q, false
		}
		q.run = a
	}
	q.workspace, q.state, q.config, q.op, q.hash = values["--workspace"], values["--state-dir"], values["--config"], values["--operation-id"], values["--started-event-hash"]
	return q, selector && jsonOut && len(values) == 5 && q.run != "" && stageInspectOperationID.MatchString(q.op) && len(q.hash) == 64 && strings.Trim(q.hash, "0123456789abcdef") == "" && strings.Trim(q.hash, "0") != "" && reviewedSkillAbsolutePath(q.workspace) && reviewedSkillAbsolutePath(q.state) && reviewedSkillAbsolutePath(q.config)
}

// IsSkillStageObservationCommand confirms the exact explicit read-only CLI grammar.
func IsSkillStageObservationCommand(args []string) bool {
	_, ok := parseSkillStageInspectArgs(args)
	return ok
}

// inspectSkillStagePublication is the explicit cold path. Root dispatches
// before generic inspection options; no provider preloading is necessary.
func (command Command) inspectSkillStagePublication(ctx context.Context, args []string) int {
	q, valid := parseSkillStageInspectArgs(args)
	if !valid {
		fmt.Fprintln(command.Stderr, skillStageObservationUsage)
		return ExitUsage
	}
	fail := func() int {
		if ctx.Err() != nil {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "original pending skill stage observation not confirmed")
		return ExitFailed
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if !reviewedSkillDirectory(q.workspace) || !reviewedSkillDirectory(q.state) || !preparedSkillCLIConfigFile(q.config) {
		return fail()
	}
	cfg, e := command.loadConfig(q.workspace, q.config, config.Overrides{})
	if e != nil {
		return fail()
	}
	v, e := command.Service.InspectSkillStagePublication(ctx, q.workspace, q.state, cfg, domain.RunID(q.run), domain.OperationID(q.op), q.hash)
	if e != nil || ctx.Err() != nil || string(v.RunID) != q.run || string(v.OperationID) != q.op || v.StartedEventHash != q.hash || !v.OriginalPending || v.PublicationAttribution != "unconfirmed" {
		return fail()
	}
	return command.writeJSONOutput("inspect skill-stage-publication", v)
}
