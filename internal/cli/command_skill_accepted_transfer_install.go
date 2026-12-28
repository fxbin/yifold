package cli

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const installAcceptedTransferUsage = "Usage: yifold skills install-accepted-transfer <original-author-review.json> --confirm-package-digest <sha256> --source-workspace <absolute> --source-state-dir <absolute> --workspace <distinct-target> --state-dir <target-state> --config <absolute> [--json]"

func (command Command) installAcceptedTransfer(ctx context.Context, args []string) int {
	return command.installAcceptedTransferKind(ctx, args, false)
}

func (command Command) installAcceptedReferenceTransfer(ctx context.Context, args []string) int {
	return command.installAcceptedTransferKind(ctx, args, true)
}

func (command Command) installAcceptedTransferKind(ctx context.Context, args []string, reference bool) int {
	usageText, action := installAcceptedTransferUsage, "skills install-accepted-transfer"
	if reference {
		action = "skills install-accepted-reference-transfer"
		usageText = strings.Replace(strings.Replace(usageText, "install-accepted-transfer", "install-accepted-reference-transfer", 1), "original-author-review.json", "original-reference-source-review.json", 1)
	}
	usage := func() int { fmt.Fprintln(command.Stderr, usageText); return ExitUsage }
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usageText)
		return ExitOK
	}
	keys := map[string]bool{"--confirm-package-digest": true, "--source-workspace": true, "--source-state-dir": true, "--workspace": true, "--state-dir": true, "--config": true}
	values := map[string]string{}
	reviewPath := ""
	jsonOut := false
	for i := 0; i < len(args); i++ {
		f := args[i]
		if f == "--json" {
			if jsonOut {
				return usage()
			}
			jsonOut = true
			continue
		}
		if keys[f] {
			if i+1 >= len(args) || values[f] != "" {
				return usage()
			}
			i++
			v := args[i]
			if v == "" || strings.HasPrefix(v, "-") {
				return usage()
			}
			values[f] = v
			continue
		}
		if reviewPath != "" || strings.HasPrefix(f, "-") {
			return usage()
		}
		reviewPath = f
	}
	if len(values) != len(keys) || !reviewedSkillAbsolutePath(reviewPath) || !contract.ValidEvidenceDigest(values["--confirm-package-digest"]) {
		return usage()
	}
	for _, k := range []string{"--source-workspace", "--source-state-dir", "--workspace", "--state-dir", "--config"} {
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
		fmt.Fprintln(command.Stderr, "original accepted transfer installation unconfirmed; cold-read exact target name and package, do not retry automatically")
		return ExitFailed
	}
	for _, k := range []string{"--source-workspace", "--source-state-dir", "--workspace", "--state-dir"} {
		if !reviewedSkillDirectory(values[k]) {
			return fail()
		}
	}
	if !preparedSkillCLIConfigFile(values["--config"]) {
		return fail()
	}
	var selection app.WorkspaceSkillCandidateInstallSelection
	var originalSource app.AcceptedTaskCriterion
	var install func(context.Context, app.TaskScope, app.TaskScope, string) (app.AcceptedTransferredSkillInstallReceipt, error)
	if reference {
		original, e := app.ReadAcceptedReferenceCandidateReviewFile(reviewPath)
		if e != nil {
			return fail()
		}
		selection, originalSource = original.WorkspaceSkillCandidateInstallSelection, original.Source
		install = func(ctx context.Context, source, target app.TaskScope, confirm string) (app.AcceptedTransferredSkillInstallReceipt, error) {
			return command.Service.InstallAcceptedTransferredReferenceSkillDisabled(ctx, source, target, original, confirm)
		}
	} else {
		original, e := app.ReadAcceptedCandidateReviewFile(reviewPath)
		if e != nil {
			return fail()
		}
		selection, originalSource = original.WorkspaceSkillCandidateInstallSelection, original.Source
		install = func(ctx context.Context, source, target app.TaskScope, confirm string) (app.AcceptedTransferredSkillInstallReceipt, error) {
			return command.Service.InstallAcceptedTransferredSkillDisabled(ctx, source, target, original, confirm)
		}
	}
	if selection.PackageDigest != values["--confirm-package-digest"] {
		return fail()
	}
	cfg, e := command.loadConfig(values["--workspace"], values["--config"], config.Overrides{})
	if e != nil {
		return fail()
	}
	result, e := install(ctx, app.TaskScope{Workspace: values["--source-workspace"], StateDir: values["--source-state-dir"]}, app.TaskScope{Workspace: values["--workspace"], StateDir: values["--state-dir"], Config: cfg}, values["--confirm-package-digest"])
	targetHash, hashErr := app.WorkspaceHash(values["--workspace"], cfg)
	want := selection
	want.WorkspaceHash = targetHash
	if e != nil || hashErr != nil || ctx.Err() != nil || !result.Disabled || result.WorkspaceSkillCandidateInstallSelection != want || !reflect.DeepEqual(result.OriginalSource, originalSource) || result.WorkspaceHash == selection.WorkspaceHash {
		return fail()
	}
	if jsonOut {
		return command.writeJSONOutput(action, result)
	}
	fmt.Fprintf(command.Stdout, "Original accepted package %s installed disabled in the explicit distinct target. No enable or execution.\n", result.Name)
	return ExitOK
}
