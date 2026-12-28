package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

// Exact reviewed root wave only; no generic dispatch or downstream execution.
func (command Command) workflowBuilderAgentParallelRoots(ctx context.Context, action string, args []string) int {
	label := "workflow " + action
	fail := func(e error) int {
		fmt.Fprintln(command.Stderr, label+": original parallel roots not confirmed; read original launch, do not retry")
		return exitFor(e)
	}
	switch action {
	case "builder-agent-parallel-roots-preview":
		flags := command.appFlags(label, "<draft-id> --revision <n> --preset <name> --launch-id <id> --workspace <absolute-path> --state-dir <absolute-path> --config <path> --json")
		rev := flags.Uint64("revision", 0, "exact saved version")
		preset := flags.String("preset", "", "required admitted named provider")
		launch := flags.String("launch-id", "", "one explicit launch")
		if !flags.parse(args, 1) || *rev == 0 || *preset == "" || *launch == "" || !flags.jsonOutput || !reviewedSkillAbsolutePath(flags.workspace) || !reviewedSkillAbsolutePath(flags.stateDir) || !reviewedSkillAbsolutePath(flags.configPath) {
			return ExitUsage
		}
		scope, e := command.workflowScope(flags)
		if e != nil {
			return ExitUsage
		}
		view, e := command.Service.PreviewBuilderAgentParallelRootsV1(ctx, scope, app.BuilderAgentSelection{DraftID: flags.Arg(0), Revision: *rev, Preset: *preset, LaunchID: *launch})
		if e != nil {
			return fail(e)
		}
		return command.writeJSONOutput(label, view)
	case "builder-agent-parallel-roots-start":
		flags := command.appFlags(label, "<original-review.json> --confirm-digest <sha256> --workspace <absolute-path> --state-dir <absolute-path> --config <path> --json")
		confirm := flags.String("confirm-digest", "", "exact original review digest")
		if !flags.parse(args, 1) || *confirm == "" || !reviewedSkillAbsolutePath(flags.workspace) || !reviewedSkillAbsolutePath(flags.stateDir) || !reviewedSkillAbsolutePath(flags.configPath) || !flags.jsonOutput {
			return ExitUsage
		}
		review, e := app.ReadBuilderAgentParallelRootsReviewFileV1(flags.Arg(0), *confirm)
		if e != nil {
			return ExitUsage
		}

		scope, e := command.workflowScope(flags)
		if e != nil {
			return ExitUsage
		}
		view, e := command.Service.StartBuilderAgentParallelRootsV1(ctx, scope, review, *confirm, nil)
		if e != nil {
			return fail(e)
		}
		return command.writeJSONOutput(label, view)
	case "builder-agent-parallel-roots-status":
		flags := command.appFlags(label, "<launch-id> --workspace <absolute-path> --state-dir <absolute-path> --json")
		if !flags.parse(args, 1) || !reviewedSkillAbsolutePath(flags.workspace) || !reviewedSkillAbsolutePath(flags.stateDir) || flags.configPath != "" || !flags.jsonOutput {
			return ExitUsage
		}
		view, e := command.Service.ReadBuilderAgentParallelRootsV1(ctx, app.WorkflowScope{Workspace: flags.workspace, StateDir: flags.stateDir, Config: config.Defaults()}, flags.Arg(0))
		if e != nil {
			return fail(e)
		}
		return command.writeJSONOutput(label, view)
	case "builder-agent-parallel-roots-cancel":
		flags := command.appFlags(label, "<launch-id> --run-id <original> --expected-seq <n> --expected-event-hash <hash> --reason <text> --workspace <absolute-path> --state-dir <absolute-path> --config <path> --json")
		run := flags.String("run-id", "", "original reserved Run")
		seq := flags.Uint64("expected-seq", 0, "original observed Journal head sequence")
		head := flags.String("expected-event-hash", "", "original observed Journal head hash")
		reason := flags.String("reason", "", "explicit cancellation reason")
		if !flags.parse(args, 1) || *run == "" || *seq == 0 || *head == "" || *reason == "" || !reviewedSkillAbsolutePath(flags.workspace) || !reviewedSkillAbsolutePath(flags.stateDir) || !reviewedSkillAbsolutePath(flags.configPath) || !flags.jsonOutput {
			return ExitUsage
		}
		scope, e := command.workflowScope(flags)
		if e != nil {
			return ExitUsage
		}
		view, e := command.Service.CancelBuilderAgentParallelRootV1(ctx, scope, flags.Arg(0), domain.RunID(*run), *seq, *head, *reason)
		if e != nil {
			return fail(e)
		}
		return command.writeJSONOutput(label, view)
	}
	return ExitUsage
}
