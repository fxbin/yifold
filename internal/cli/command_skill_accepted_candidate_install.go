package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const acceptedCandidateInstallUsage = "Usage: yifold skills install-accepted-candidate <original-source-review.json> --confirm-package-digest <sha256> --workspace <absolute> --state-dir <absolute> --config <absolute> [--json]"

func (command Command) installAcceptedCandidate(ctx context.Context, args []string) int {
	return command.installAcceptedCandidateAction(ctx, args, false)
}
func (command Command) installAcceptedReferenceCandidate(ctx context.Context, args []string) int {
	return command.installAcceptedCandidateAction(ctx, args, true)
}
func (command Command) installAcceptedCandidateAction(ctx context.Context, args []string, reference bool) int {
	action, usageText := "install-accepted-candidate", acceptedCandidateInstallUsage
	if reference {
		action = "install-accepted-reference-candidate"
		usageText = strings.Replace(usageText, "install-accepted-candidate", action, 1)
	}
	usage := func() int { fmt.Fprintln(command.Stderr, usageText); return ExitUsage }
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usageText)
		return ExitOK
	}
	keys := map[string]bool{"--confirm-package-digest": true, "--workspace": true, "--state-dir": true, "--config": true}
	values := map[string]string{}
	reviewPath := ""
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
		if reviewPath != "" || strings.HasPrefix(a, "-") {
			return usage()
		}
		reviewPath = a
	}
	if len(values) != len(keys) || !reviewedSkillAbsolutePath(reviewPath) || !contract.ValidEvidenceDigest(values["--confirm-package-digest"]) {
		return usage()
	}
	for _, k := range []string{"--workspace", "--state-dir", "--config"} {
		if !reviewedSkillAbsolutePath(values[k]) {
			return usage()
		}
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	fail := func() int {
		if ctx.Err() != nil {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "original accepted candidate installation unconfirmed; cold-read exact installed name and package, do not retry automatically")
		return ExitFailed
	}
	if !reviewedSkillDirectory(values["--workspace"]) || !reviewedSkillDirectory(values["--state-dir"]) || !preparedSkillCLIConfigFile(values["--config"]) {
		return fail()
	}
	var selected app.WorkspaceSkillCandidateInstallSelection
	var source app.AcceptedTaskCriterion
	var result app.WorkspaceSkillCandidateInstallSelection
	if reference {
		original, e := app.ReadAcceptedReferenceCandidateReviewFile(reviewPath)
		if e != nil || original.PackageDigest != values["--confirm-package-digest"] {
			return fail()
		}
		cfg, e := command.loadConfig(values["--workspace"], values["--config"], config.Overrides{})
		if e != nil {
			return fail()
		}
		selected, source = original.WorkspaceSkillCandidateInstallSelection, original.Source
		result, e = command.Service.InstallAcceptedWorkspaceSkillReferenceCandidateDisabled(ctx, app.TaskScope{Workspace: values["--workspace"], StateDir: values["--state-dir"], Config: cfg}, original, values["--confirm-package-digest"])
		if e != nil || ctx.Err() != nil || result != selected {
			return fail()
		}
	} else {
		original, e := app.ReadAcceptedCandidateReviewFile(reviewPath)
		if e != nil || original.PackageDigest != values["--confirm-package-digest"] {
			return fail()
		}
		cfg, e := command.loadConfig(values["--workspace"], values["--config"], config.Overrides{})
		if e != nil {
			return fail()
		}
		result, e = command.Service.InstallAcceptedWorkspaceSkillCandidateDisabled(ctx, app.TaskScope{Workspace: values["--workspace"], StateDir: values["--state-dir"], Config: cfg}, original, values["--confirm-package-digest"])
		selected, source = original.WorkspaceSkillCandidateInstallSelection, original.Source
		if e != nil || ctx.Err() != nil || result != selected {
			return fail()
		}
	}

	type response struct {
		app.WorkspaceSkillCandidateInstallSelection
		Disabled       bool                      `json:"disabled"`
		OriginalSource app.AcceptedTaskCriterion `json:"original_source"`
	}
	view := response{result, true, source}
	if jsonOut {
		return command.writeJSONOutput("skills "+action, view)
	}
	fmt.Fprintf(command.Stdout, "Original accepted package %s installed disabled. No enable, skill invocation or new permission.\n", result.Name)
	return ExitOK
}
