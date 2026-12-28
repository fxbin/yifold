package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/domain"
)

const containedMCPRunUsage = "Usage: yifold mcp inspect-contained-run <run-id> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> [--json]"

// inspectContainedMCPRun never loads the current config/auth/provider, calls an
// MCP server, runs Docker, or creates/retries an original operation.
// Root adds this dispatch before the existing MCP flag/config handling.
func (command Command) inspectContainedMCPRun(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, containedMCPRunUsage)
		return ExitOK
	}
	var q app.ContainedMCPRunObservationQuery
	values := map[string]string{}
	allowed := map[string]bool{"--workspace": true, "--state-dir": true, "--expect-workspace-hash": true}
	jsonOut := false
	usage := func() int { fmt.Fprintln(command.Stderr, containedMCPRunUsage); return ExitUsage }
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--json" {
			if jsonOut {
				return usage()
			}
			jsonOut = true
			continue
		}
		if allowed[a] {
			if i+1 >= len(args) || values[a] != "" {
				return usage()
			}
			i++
			if args[i] == "" || strings.HasPrefix(args[i], "-") {
				return usage()
			}
			values[a] = args[i]
			continue
		}
		if strings.HasPrefix(a, "-") || q.RunID != "" {
			return usage()
		}
		q.RunID = domain.RunID(a)
	}
	q.WorkspaceHash = values["--expect-workspace-hash"]
	if len(values) != 3 || !q.Valid() || !reviewedSkillAbsolutePath(values["--workspace"]) || !reviewedSkillAbsolutePath(values["--state-dir"]) {
		return usage()
	}
	failure := func(e error) int {
		if ctx.Err() != nil || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "original contained MCP lifecycle not confirmed")
		return ExitFailed
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if !reviewedSkillDirectory(values["--workspace"]) || !reviewedSkillDirectory(values["--state-dir"]) {
		return failure(nil)
	}
	r, e := command.Service.ReadContainedMCPRunObservation(ctx, app.TaskScope{Workspace: values["--workspace"], StateDir: values["--state-dir"]}, q)
	if e != nil || ctx.Err() != nil || r.RunID != q.RunID || r.WorkspaceHash != q.WorkspaceHash || !r.ReviewOnly || !r.ExternalEffectsNotVerified || r.ReuseAuthority || !r.AcceptanceNotEvaluated {
		return failure(e)
	}
	if jsonOut {
		return command.writeJSONOutput("mcp inspect-contained-run", r)
	}
	fmt.Fprintf(command.Stdout, "Original run %s; recorded phase: %s; contained MCP lifecycle observation: %s; coverage: %s\n", r.RunID, r.RunPhase, r.Status, r.Coverage)
	for _, session := range r.Sessions {
		fmt.Fprintf(command.Stdout, "Session %s server %s image %s: %s; recorded running operations %d\n", session.SessionDigest, session.Server, session.ImageID, session.Status, len(session.RunningFacts))
		for _, f := range session.RunningFacts {
			fmt.Fprintf(command.Stdout, "  Original operation %s %s at terminal #%d\n", f.Operation.OperationID, f.Operation.ToolName, f.Operation.TerminalSequence)
		}
		if session.Cleanup != nil {
			fmt.Fprintf(command.Stdout, "  Original internal cleanup terminal #%d\n", session.Cleanup.TerminalSequence)
		}
	}
	fmt.Fprintln(command.Stdout, "Historical local lifecycle only; no external effects or service correctness verified, no authorization reuse, no Task acceptance.")
	return ExitOK
}
