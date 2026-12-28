//go:build darwin

package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

// watchResidentAfterACK only receives the original authenticated request and
// notification from the exact child successfully started by this parent.
func (command Command) watchResidentAfterACK(ctx context.Context, request residentStartRequest, control app.RuntimeHostControlScope, originalConfig runtimeHostAttendPath, hostInfo os.FileInfo, duration time.Duration, exited <-chan struct{}) int {
	return command.watchResidentAfterACKMode(ctx, request, control, originalConfig, hostInfo, duration, exited, false)
}

func (command Command) watchResidentAfterACKMode(ctx context.Context, request residentStartRequest, control app.RuntimeHostControlScope, originalConfig runtimeHostAttendPath, hostInfo os.FileInfo, duration time.Duration, exited <-chan struct{}, safeTurn bool) int {
	watchCtx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	select {
	case <-watchCtx.Done():
		if ctx.Err() != nil {
			fmt.Fprintln(command.Stderr, "Resident watch cancelled; original child was not stopped.")
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "Resident watch expired without confirming child exit; original child was not stopped.")
		return ExitReconcile
	case <-exited:
	}
	if watchCtx.Err() != nil || hostInfo == nil || !hostControlStillBound(control, request.Attempt.HostID, hostInfo) {
		return ExitReconcile
	}
	// Exact original explicit config only. No config/credential read while waiting.
	before, e := hostAttendResolvedPath(request.ConfigPath, false)
	if e != nil || !originalConfig.matches(before) {
		fmt.Fprintln(command.Stderr, "Resident watch original configuration changed; no recovery.")
		return ExitDenied
	}
	cfg, e := command.loadConfig(request.Workspace, request.ConfigPath, config.Overrides{})
	after, ae := hostAttendResolvedPath(request.ConfigPath, false)
	if e != nil || ae != nil || !originalConfig.matches(after) || cfg.Fingerprint() != request.Attempt.ConfigFingerprint || watchCtx.Err() != nil || !hostControlStillBound(control, request.Attempt.HostID, hostInfo) {
		fmt.Fprintln(command.Stderr, "Resident watch original configuration changed; no recovery.")
		return ExitDenied
	}
	scope := app.TaskScope{Workspace: request.Workspace, StateDir: request.StateDir, Config: cfg}
	deadline, _ := watchCtx.Deadline()
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return ExitReconcile
	}
	var result app.ResidentTerminalWatchResult
	if safeTurn {
		if !app.ResidentSafeTurnWatchConfigSupported(cfg) {
			fmt.Fprintln(command.Stderr, "Safe-turn watch original credential/configuration eligibility changed; no recovery.")
			return ExitDenied
		}
		var turn app.ResidentSafeTurnWatchResult
		turn, e = command.Service.WatchResidentSafeTurnRecovery(watchCtx, scope, request.Attempt, remaining, exited)
		result = app.ResidentTerminalWatchResult(turn)
	} else {
		result, e = command.Service.WatchResidentTerminalRecovery(watchCtx, scope, request.Attempt, remaining, exited)
	}
	switch result.Status {
	case "result_recorded":
		fmt.Fprintln(command.Stdout, "Original resident executor return recorded; no recovery was attempted. Inspect the original task.")
		return ExitOK
	case "recovery_returned":
		if safeTurn && result.Recovery != nil && result.Recovery.ProgramRunID == "" && result.Recovery.ProgramPhase == "" && result.Recovery.RunID != "" && result.Recovery.RunPhase != "" {
			fmt.Fprintf(command.Stdout, "Original Worker %s resumed only within its earlier bounded authorization; observed phase %s. No Program, independent review or task acceptance started. Existing approval remains separate.\n", result.Recovery.RunID, result.Recovery.RunPhase)
			return exitFor(e)
		}
		if !safeTurn && result.Recovery != nil && result.Recovery.ProgramPhase == "waiting_approval" {
			fmt.Fprintf(command.Stdout, "Original completed Worker settled; fixed Program %s awaits its original explicit approval. No new model request or command execution occurred during recovery.\n", result.Recovery.ProgramRunID)
			return exitFor(e)
		}
	}
	if errors.Is(e, context.Canceled) && ctx.Err() != nil {
		return ExitCancelled
	}
	fmt.Fprintln(command.Stderr, "Resident watch outcome unconfirmed; inspect the original host and task. No automatic retry.")
	return ExitReconcile
}
