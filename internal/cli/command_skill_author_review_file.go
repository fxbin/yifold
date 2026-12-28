package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const skillAuthorReviewFileBase = "--review-file <absolute-file> --workspace <absolute-directory> --source-state-dir <absolute-directory> --state-dir <absolute-directory> --expect-review-digest <sha256> --accepted-at <UTC RFC3339Nano> --reason <text> --json"

func skillAuthorReviewFileUsage(action string, create bool) string {
	text := "Usage: yifold skills " + action + " " + skillAuthorReviewFileBase
	if create {
		text += " --config <absolute-file>"
	}
	return text
}

// reviewedSkillAuthorTaskFile is a strict mutually exclusive alternative.
// It cannot fall back to positional selectors or the MCP author domain.
func (command Command) reviewedSkillAuthorTaskFile(ctx context.Context, action string, args []string) int {
	create := action == "create-reviewed-author-task"
	if !create && action != "read-reviewed-author-task" {
		return ExitUsage
	}
	usage := func() int { fmt.Fprintln(command.Stderr, skillAuthorReviewFileUsage(action, create)); return ExitUsage }
	keys := map[string]bool{"--review-file": true, "--workspace": true, "--source-state-dir": true, "--state-dir": true, "--expect-review-digest": true, "--accepted-at": true, "--reason": true}
	if create {
		keys["--config"] = true
	}
	values := map[string]string{}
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
		if !keys[a] || values[a] != "" || i+1 == len(args) || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
			return usage()
		}
		i++
		values[a] = args[i]
	}
	if !jsonOut || len(values) != len(keys) || !contract.ValidEvidenceDigest(values["--expect-review-digest"]) {
		return usage()
	}
	for _, k := range []string{"--review-file", "--workspace", "--source-state-dir", "--state-dir"} {
		if !reviewedSkillAbsolutePath(values[k]) {
			return usage()
		}
	}
	if create && !reviewedSkillAbsolutePath(values["--config"]) {
		return usage()
	}
	accepted, err := time.Parse(time.RFC3339Nano, values["--accepted-at"])
	if err != nil || accepted.Location() != time.UTC || !strings.HasSuffix(values["--accepted-at"], "Z") {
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
	if ctx.Err() != nil {
		return ExitCancelled
	}
	for _, k := range []string{"--workspace", "--source-state-dir", "--state-dir"} {
		if !reviewedSkillDirectory(values[k]) {
			return failure()
		}
	}
	original, err := app.ReadSkillAuthorDraftFile(values["--review-file"], d.ReviewDigest)
	if err != nil {
		return failure()
	}
	scope := app.TaskScope{Workspace: values["--workspace"], StateDir: values["--state-dir"], Config: config.Defaults()}
	var result app.SkillAuthorCreateObservation
	if create {
		if !preparedSkillCLIConfigFile(values["--config"]) {
			return failure()
		}
		scope.Config, err = command.loadConfig(scope.Workspace, values["--config"], config.Overrides{})
		if err != nil {
			return failure()
		}
		result, err = command.Service.CreateSkillAuthorTaskFromDraft(ctx, values["--source-state-dir"], scope, original, d)
	} else {
		result, err = command.Service.ReadSkillAuthorTaskCreationFromDraft(ctx, values["--source-state-dir"], scope, original, d)
	}
	if err != nil || ctx.Err() != nil || result.ReviewDigest != d.ReviewDigest || result.TaskID == "" || (create && result.Status != "created") || (result.Status != "created" && result.Status != "reserved") {
		return failure()
	}
	return command.writeJSONOutput("skills "+action, result)
}
