// [INPUT]: 原居留宿主标识及显式物理工作区、状态根。
// [OUTPUT]: 窄原始收据事实及只读后续定位提醒，不启动、停止或恢复。
package cli

import (
	"context"
	"flag"
	"fmt"

	"github.com/fxbin/yifold/internal/app"
)

func (command Command) runtimeHostResidentStatus(ctx context.Context, args []string) int {
	const label = "runtime-host service resident-status"
	flags := command.appFlags(label, "<host-id> --workspace <physical-abs-path> --state-dir <physical-abs-path> [--json]")
	if !flags.parse(args, 1) {
		return ExitUsage
	}
	var configPresent bool
	flags.Visit(func(option *flag.Flag) {
		if option.Name == "config" {
			configPresent = true
		}
	})
	if flags.workspace == "" || flags.stateDir == "" || configPresent || !app.ValidRuntimeHostControlID(flags.Arg(0)) {
		flags.Usage()
		return ExitUsage
	}
	view, err := command.Service.InspectResidentHostDispatchStatus(ctx, flags.workspace, flags.stateDir, flags.Arg(0))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": original resident status unavailable")
		return exitFor(err)
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, view)
	}
	fmt.Fprintf(command.Stdout, "resident host: %s\nreceipt status: %s\noriginal owner record verified: %t\n", view.HostID, view.Status, view.OwnerRecorded)
	if view.ReceiptDiagnostic != "" {
		fmt.Fprintf(command.Stdout, "receipt diagnostic: %s\n", view.ReceiptDiagnostic)
	}
	if s := view.Selection; s != nil {
		fmt.Fprintf(command.Stdout, "original task: %s (prepared revision %d); workflow: %s (definition revision %d)\n", s.Task, s.Revision, s.Workflow, s.DefinitionRevision)
	}
	if view.AttemptDigest != "" {
		fmt.Fprintf(command.Stdout, "launch digest: %s\n", view.AttemptDigest)
	}
	if view.ResultExitCode != nil {
		fmt.Fprintf(command.Stdout, "executor return recorded: %d (not the process exit code)\n", *view.ResultExitCode)
	}
	fmt.Fprintln(command.Stdout, "Local receipts only. Process liveness, dispatch authority, workflow state, and task acceptance are not inferred.")
	fmt.Fprintln(command.Stdout, "Inspect the original task and workflow with their original scope and configuration; do not retry an unknown first dispatch.")
	return ExitOK
}
