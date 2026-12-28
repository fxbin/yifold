package cli

import (
	"context"
	"fmt"

	"github.com/fxbin/yifold/internal/app"
)

func supervisorWitnessColdArgsV1(args []string) bool {
	seen := map[string]bool{}
	ids := 0
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--workspace", "--state-dir":
			if seen[arg] {
				return false
			}
			seen[arg] = true
			i++
			if i == len(args) || args[i] == "" {
				return false
			}
		case "--json":
			if seen[arg] {
				return false
			}
			seen[arg] = true
		default:
			if !app.ValidRuntimeHostControlID(arg) {
				return false
			}
			ids++
		}
	}
	return ids == 1 && seen["--workspace"] && seen["--state-dir"]
}

// runtimeHostSupervisorWitness 只读原号的历史发起事实，绝不恢复或签发权限。
func (command Command) runtimeHostSupervisorWitness(ctx context.Context, args []string) int {
	const label = "runtime-host service supervisor-witness"
	flags := command.appFlags(label, "<host-id> --workspace <physical> --state-dir <physical> [--json]")
	if !supervisorWitnessColdArgsV1(args) || !flags.parse(args, 1) || flags.configPath != "" {
		flags.Usage()
		return ExitUsage
	}
	v, e := command.Service.ReadSupervisorAcceptanceLaunchWitnessV1(ctx, flags.workspace, flags.stateDir, flags.Arg(0))
	if e != nil {
		fmt.Fprintln(command.Stderr, label+": original witness scope unavailable")
		if ctx.Err() != nil {
			return ExitCancelled
		}
		return ExitDenied
	}
	if flags.jsonOutput {
		return command.writeJSONOutput(label, v)
	}
	if _, e = fmt.Fprintf(command.Stdout, "host: %s\nlaunch witness: %s\n", v.HostID, v.Status); e != nil {
		return ExitFailed
	}
	if v.Witness != nil {
		w := v.Witness
		if _, e = fmt.Fprintf(command.Stdout, "launch digest: %s\nmode: %s\noriginal start: %s\noriginal deadline: %s\ndeadline observation: %s\nconfiguration fingerprint: %s\n", v.LaunchDigest, w.Mode, w.StartedAt.Format("2006-01-02T15:04:05.999999999Z07:00"), w.Deadline.Format("2006-01-02T15:04:05.999999999Z07:00"), v.DeadlineObservation, w.ConfigFingerprint); e != nil {
			return ExitFailed
		}
		for i, s := range w.Slots {
			if _, e = fmt.Fprintf(command.Stdout, "slot %d: task %s prepared revision %d; workflow %s definition revision %d; request limit %d\n", i+1, s.Task, s.Revision, s.Workflow, s.DefinitionRevision, s.MaxModelRequests); e != nil {
				return ExitFailed
			}
		}
	}
	if _, e = fmt.Fprintln(command.Stdout, "Historical launch facts only; no process liveness, current authority, task acceptance, or recovery implied."); e != nil {
		return ExitFailed
	}
	return ExitOK
}
