package cli

// Creation is local preparation only; reading an original claim
// is not authority to start, retry or install a candidate.
import (
	"context"
	"fmt"
	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"strings"
	"time"
)

const skillAuthorCreateBaseUsage = "<run-id> --workspace <absolute-directory> --source-state-dir <absolute-directory> --state-dir <absolute-directory> --expect-review-digest <sha256> --command-digest <sha256> --accepted-at <UTC RFC3339Nano> --reason <text> [--json]"
const skillAuthorCreateUsage = "Usage: yifold skills create-reviewed-author-task " + skillAuthorCreateBaseUsage + " --config <absolute-file> --expect-workspace-hash <sha256> --candidate-name <name> --check-id <id> --max-model-requests <n>"
const skillAuthorCreateReadUsage = "Usage: yifold skills read-reviewed-author-task " + skillAuthorCreateBaseUsage

func (command Command) reviewedSkillAuthorTask(ctx context.Context, action string, args []string) int {
	mcp := action == "create-reviewed-mcp-author-task" || action == "read-reviewed-mcp-author-task"
	create := action == "create-reviewed-author-task" || action == "create-reviewed-mcp-author-task"
	if !create && action != "read-reviewed-author-task" && action != "read-reviewed-mcp-author-task" {
		return ExitUsage
	}
	usageText := skillAuthorCreateReadUsage
	if create {
		usageText = skillAuthorCreateUsage
	}
	digestFlag := "--command-digest"
	if mcp {
		digestFlag = "--mcp-observation-digest"
		usageText = strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(usageText, "create-reviewed-author-task", "create-reviewed-mcp-author-task"), "read-reviewed-author-task", "read-reviewed-mcp-author-task"), "--command-digest", digestFlag)
	}
	usage := func() int { fmt.Fprintln(command.Stderr, usageText); return ExitUsage }
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usageText)
		if !mcp {
			fmt.Fprintln(command.Stdout, skillAuthorReviewFileUsage(action, create))
		}
		return ExitOK
	}
	if !mcp {
		for _, arg := range args {
			if arg == "--review-file" {
				return command.reviewedSkillAuthorTaskFile(ctx, action, args)
			}
		}
	}
	keys := map[string]bool{"--workspace": true, "--source-state-dir": true, "--state-dir": true, "--expect-review-digest": true, digestFlag: true, "--accepted-at": true, "--reason": true}
	if create {
		for _, k := range []string{"--config", "--expect-workspace-hash", "--candidate-name", "--check-id", "--max-model-requests"} {
			keys[k] = true
		}
	}
	values := map[string]string{}
	var run domain.RunID
	jsonOut := false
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
			if i+1 == len(args) || values[a] != "" {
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
		if run != "" || strings.HasPrefix(a, "-") {
			return usage()
		}
		run = domain.RunID(a)
	}
	if len(values) != len(keys) || run == "" || !contract.ValidEvidenceDigest(values["--expect-review-digest"]) || !contract.ValidEvidenceDigest(values[digestFlag]) {
		return usage()
	}
	for _, k := range []string{"--workspace", "--source-state-dir", "--state-dir"} {
		if !reviewedSkillAbsolutePath(values[k]) {
			return usage()
		}
	}
	accepted, e := time.Parse(time.RFC3339Nano, values["--accepted-at"])
	if e != nil || accepted.Location() != time.UTC || !strings.HasSuffix(values["--accepted-at"], "Z") {
		return usage()
	}
	d := app.SkillAuthorCreateDecision{ReviewDigest: values["--expect-review-digest"], AcceptedAt: accepted, Reason: values["--reason"]}
	failure := func() int {
		if ctx.Err() != nil {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "original reviewed author task not confirmed; do not retry creation, read the original receipt")
		return ExitFailed
	}
	for _, k := range []string{"--workspace", "--source-state-dir", "--state-dir"} {
		if !reviewedSkillDirectory(values[k]) {
			return failure()
		}
	}
	scope := app.TaskScope{Workspace: values["--workspace"], StateDir: values["--state-dir"], Config: config.Defaults()}
	var result app.SkillAuthorCreateObservation
	if create {
		if !reviewedSkillAbsolutePath(values["--config"]) {
			return usage()
		}
		learning := app.SkillLearningQuery{RunID: run, WorkspaceHash: values["--expect-workspace-hash"]}
		n, ok := preparedSkillCLIRevision(values["--max-model-requests"])
		q := app.SkillAuthorDraftQuery{CommandDigest: values[digestFlag], CandidateName: values["--candidate-name"], CheckID: values["--check-id"], Learning: learning, MaxModelRequests: n}
		mq := app.SkillMCPAuthorDraftQuery{ObservationDigest: values[digestFlag], CandidateName: values["--candidate-name"], CheckID: values["--check-id"], Learning: learning, MaxModelRequests: n}
		if !ok || (mcp && !mq.Valid()) || (!mcp && !q.Valid()) {
			return usage()
		}
		if !preparedSkillCLIConfigFile(values["--config"]) {
			return failure()
		}
		cfg, err := command.loadConfig(scope.Workspace, values["--config"], config.Overrides{})
		if err != nil {
			return failure()
		}
		scope.Config = cfg
		if mcp {
			result, e = command.Service.CreateSkillMCPAuthorTask(ctx, values["--source-state-dir"], scope, mq, d)
		} else {
			result, e = command.Service.CreateSkillAuthorTask(ctx, values["--source-state-dir"], scope, q, d)
		}
	} else if mcp {
		result, e = command.Service.ReadSkillMCPAuthorTaskCreation(ctx, values["--source-state-dir"], scope, run, values[digestFlag], d)
	} else {
		result, e = command.Service.ReadSkillAuthorTaskCreation(ctx, values["--source-state-dir"], scope, run, values[digestFlag], d)
	}
	if e != nil || ctx.Err() != nil || result.ReviewDigest != d.ReviewDigest || result.TaskID == "" || (create && result.Status != "created") || (result.Status != "created" && result.Status != "reserved") {
		return failure()
	}
	if jsonOut {
		return command.writeJSONOutput("skills "+action, result)
	}
	fmt.Fprintf(command.Stdout, "Original author task %s: %s\nNo authorization to start, retry, install or enable.\n", result.TaskID, result.Status)
	return ExitOK
}
