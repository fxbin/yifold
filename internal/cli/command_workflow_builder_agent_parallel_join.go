package cli

import (
	"context"
	"fmt"
	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

func (command Command) workflowBuilderAgentParallelJoin(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	fail := func(e error) int {
		fmt.Fprintln(command.Stderr, label+": original parallel join or human decision not confirmed; read original launch, do not retry")
		return exitFor(e)
	}
	flags := command.appFlags(label, "<original-launch-id> [original-review.json] [exact review/control flags] --workspace <absolute-path> --state-dir <absolute-path> --json")
	scoped := func(count int, configRequired bool) bool {
		return flags.parse(args, count) && reviewedSkillAbsolutePath(flags.workspace) && reviewedSkillAbsolutePath(flags.stateDir) && flags.jsonOutput && ((configRequired && reviewedSkillAbsolutePath(flags.configPath)) || (!configRequired && flags.configPath == ""))
	}
	cold := func() app.WorkflowScope {
		return app.WorkflowScope{Workspace: flags.workspace, StateDir: flags.stateDir, Config: config.Defaults()}
	}
	switch action {
	case "builder-agent-parallel-join-preview":
		if !scoped(1, true) {
			return ExitUsage
		}
		scope, e := command.workflowScope(flags)
		if e != nil {
			return ExitUsage
		}
		v, e := command.Service.PreviewBuilderAgentParallelJoinV1(ctx, scope, flags.Arg(0))
		if e != nil {
			return fail(e)
		}
		return command.writeJSONOutput(label, v)
	case "builder-agent-parallel-join-start":
		digest := flags.String("confirm-digest", "", "exact join review digest")
		if !scoped(2, true) || *digest == "" {
			return ExitUsage
		}
		review, e := app.ReadBuilderAgentParallelJoinReviewFileV1(flags.Arg(1), *digest)
		if e != nil {
			return ExitUsage
		}
		scope, e := command.workflowScope(flags)
		if e != nil {
			return ExitUsage
		}
		v, e := command.Service.StartBuilderAgentParallelJoinV1(ctx, scope, flags.Arg(0), review, *digest, nil)
		if e != nil {
			return fail(e)
		}
		return command.writeJSONOutput(label, v)
	case "builder-agent-parallel-join-status":
		if !scoped(1, false) {
			return ExitUsage
		}
		v, e := command.Service.ReadBuilderAgentParallelJoinV1(ctx, cold(), flags.Arg(0))
		if e != nil {
			return fail(e)
		}
		return command.writeJSONOutput(label, v)
	case "builder-agent-parallel-join-cancel":
		run := flags.String("run-id", "", "original joined Run")
		seq := flags.Uint64("expected-seq", 0, "exact observed Run Journal head")
		head := flags.String("expected-event-hash", "", "exact observed Run Journal head hash")
		reason := flags.String("reason", "", "explicit stop reason")
		if !scoped(1, true) || *run == "" || *seq == 0 || *head == "" || *reason == "" {
			return ExitUsage
		}
		scope, e := command.workflowScope(flags)
		if e != nil {
			return ExitUsage
		}
		v, e := command.Service.CancelBuilderAgentParallelJoinV1(ctx, scope, flags.Arg(0), domain.RunID(*run), *seq, *head, *reason)
		if e != nil {
			return fail(e)
		}
		return command.writeJSONOutput(label, v)
	case "builder-agent-parallel-human-preview":
		decision := flags.String("decision", "", "accepted or rejected")
		note := flags.String("note", "", "explicit human review note")
		if !scoped(1, false) || (*decision != "accepted" && *decision != "rejected") || *note == "" {
			return ExitUsage
		}
		v, e := command.Service.PreviewBuilderAgentParallelHumanV1(ctx, cold(), flags.Arg(0), *decision, *note)
		if e != nil {
			return fail(e)
		}
		return command.writeJSONOutput(label, v)
	case "builder-agent-parallel-human-decide":
		digest := flags.String("confirm-digest", "", "exact human review digest")
		if !scoped(2, false) || *digest == "" {
			return ExitUsage
		}
		review, e := app.ReadBuilderAgentParallelHumanReviewFileV1(flags.Arg(1), *digest)
		if e != nil {
			return ExitUsage
		}
		v, e := command.Service.DecideBuilderAgentParallelHumanV1(ctx, cold(), flags.Arg(0), review, *digest)
		if e != nil {
			return fail(e)
		}
		return command.writeJSONOutput(label, v)
	}
	return ExitUsage
}
