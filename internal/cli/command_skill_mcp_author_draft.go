package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"strings"
)

const skillMCPAuthorDraftUsage = "Usage: yifold skills review-mcp-author-draft <run-id> --workspace <absolute-directory> --source-state-dir <absolute-directory> --state-dir <absolute-directory> --config <absolute-file> --expect-workspace-hash <sha256> --mcp-observation-digest <sha256> --candidate-name <name> --check-id <id> --max-model-requests <n> [--json]"

func (command Command) reviewSkillMCPAuthorDraft(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, skillMCPAuthorDraftUsage)
		return ExitOK
	}
	keys := map[string]bool{"--workspace": true, "--source-state-dir": true, "--state-dir": true, "--config": true, "--expect-workspace-hash": true, "--mcp-observation-digest": true, "--candidate-name": true, "--check-id": true, "--max-model-requests": true}
	values := map[string]string{}
	var q app.SkillMCPAuthorDraftQuery
	jsonOut := false
	usage := func() int { fmt.Fprintln(command.Stderr, skillMCPAuthorDraftUsage); return ExitUsage }
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--json" {
			if jsonOut {
				return usage()
			}
			jsonOut = true
			continue
		}
		if keys[a] {
			if i+1 >= len(args) || values[a] != "" {
				return usage()
			}
			i++
			v := args[i]
			if v == "" || strings.HasPrefix(v, "-") {
				return usage()
			}
			values[a] = v
			continue
		}
		if q.Learning.RunID != "" || strings.HasPrefix(a, "-") {
			return usage()
		}
		q.Learning.RunID = domain.RunID(a)
	}
	if len(values) != len(keys) {
		return usage()
	}
	for _, f := range []string{"--workspace", "--source-state-dir", "--state-dir", "--config"} {
		if !reviewedSkillAbsolutePath(values[f]) {
			return usage()
		}
	}
	q.Learning.WorkspaceHash = values["--expect-workspace-hash"]
	q.ObservationDigest = values["--mcp-observation-digest"]
	q.CandidateName = values["--candidate-name"]
	q.CheckID = values["--check-id"]
	n, ok := preparedSkillCLIRevision(values["--max-model-requests"])
	q.MaxModelRequests = n
	if !ok || !q.Valid() {
		return usage()
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	failure := func(err error) int {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "original MCP learning author draft not confirmed")
		return ExitFailed
	}
	for _, f := range []string{"--workspace", "--source-state-dir", "--state-dir"} {
		if !reviewedSkillDirectory(values[f]) {
			return failure(nil)
		}
	}
	if !preparedSkillCLIConfigFile(values["--config"]) {
		return failure(nil)
	}
	cfg, err := command.loadConfig(values["--workspace"], values["--config"], config.Overrides{})
	if err != nil {
		return failure(err)
	}
	d, err := command.Service.ReviewSkillMCPAuthorDraft(ctx, values["--source-state-dir"], app.TaskScope{Workspace: values["--workspace"], StateDir: values["--state-dir"], Config: cfg}, q)
	if err != nil || ctx.Err() != nil || !d.ReviewOnly || d.CandidateCreated || d.TaskCreated || d.SourceRunID != q.Learning.RunID || d.MaxModelRequests != q.MaxModelRequests || !d.CurrentCapabilityNotVerified || d.ReuseAuthority || !d.FreshDiscoveryRequired || !d.SeparateBusinessApprovalRequired || d.ValidationScope != "candidate_procedure_only" || d.Original.ObservationDigest != q.ObservationDigest {
		return failure(err)
	}
	if jsonOut {
		return command.writeJSONOutput("skills review-mcp-author-draft", d)
	}
	fmt.Fprintf(command.Stdout, "Read-only author draft %s\nCandidate: %s; request ceiling: %d\n%s\nNo candidate or Task created; no model, external connection, installation or reuse authority. Candidate procedure validation only; fresh discovery and separate business approval required.\n", d.ReviewDigest, d.CandidatePath, d.MaxModelRequests, d.Definition.Goal)
	return ExitOK
}
