// [INPUT]: 原居留控制身份及显式原冻结作用域配置。
// [OUTPUT]: 单次同一已绑定 Worker 安全继续的窄回执；不解释新派发、验收或存活。
package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/fxbin/yifold/internal/app"
)

func (command Command) runtimeHostResidentRecover(ctx context.Context, args []string) int {
	const label = "runtime-host service recover"
	flags := command.appFlags(label, "<host-id> --workspace <physical-abs-path> --state-dir <physical-abs-path> --config <original-path> [--through-program] [--json]")
	throughProgram := flags.Bool("through-program", false, "settle an already completed original Worker and enter only the frozen Program approval gate")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || flags.configPath == "" || !app.ValidRuntimeHostControlID(flags.Arg(0)) {
		flags.Usage()
		return ExitUsage
	}
	scope, e := command.taskScope(flags)
	if e != nil {
		fmt.Fprintln(command.Stderr, label+": original configuration unavailable")
		return ExitUsage
	}
	var out app.ResidentWorkerRecoveryResult
	if *throughProgram {
		out, e = command.Service.RecoverResidentWorkerToProgram(ctx, scope, flags.Arg(0), nil)
	} else {
		out, e = command.Service.RecoverResidentWorker(ctx, scope, flags.Arg(0), nil)
	}
	if out.Status == "" {
		fmt.Fprintln(command.Stderr, label+": original safe recovery blocked; inspect the original host and run; do not retry an unknown operation")
		if errors.Is(e, app.ErrResidentWorkerRecoveryBlocked) {
			return ExitDenied
		}
		return ExitFailed
	}
	if flags.jsonOutput {
		if code := command.writeJSONOutput(label, out); code != ExitOK {
			return code
		}
	} else {
		fmt.Fprintf(command.Stdout, "original resident host: %s\noriginal task: %s; workflow: %s; run: %s\nrecovery: %s; original run phase: %s\n", out.HostID, out.Selection.Task, out.Selection.Workflow, out.RunID, out.Status, out.RunPhase)
		if *throughProgram {
			fmt.Fprintf(command.Stdout, "original terminal Worker; Program: %s; phase: %s\n", out.ProgramRunID, out.ProgramPhase)
			fmt.Fprintln(command.Stdout, "No model request, command approval, independent review or task acceptance is implied.")
		} else {
			fmt.Fprintln(command.Stdout, "Only the original Worker was resumed; no task acceptance or follow-on dispatch is implied.")
		}
	}
	if out.Status == "unconfirmed" {
		fmt.Fprintln(command.Stderr, label+": original recovery outcome unconfirmed; do not retry automatically")
		return ExitReconcile
	}
	if e != nil {
		fmt.Fprintln(command.Stderr, label+": original worker returned at its existing control boundary")
		return exitFor(e)
	}
	return ExitOK
}
