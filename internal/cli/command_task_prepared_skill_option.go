package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const preparedSkillOptionUsage = "Usage: yifold task review-prepared-skill-option <task-id> --prepared-revision <n> --workflow-id <id> --definition-revision <n> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> --source-state-dir <absolute-directory> --source-task-id <id> --source-task-revision <n> --source-criterion-id <id> [--config <absolute-file>] [--json]"

type preparedSkillOptionCLIArgs struct {
	q                            app.PreparedTaskSkillOptionQuery
	workspace, state, configPath string
	json                         bool
}

func parsePreparedSkillOptionCLIArgs(args []string) (preparedSkillOptionCLIArgs, bool) {
	var p preparedSkillOptionCLIArgs
	keys := map[string]bool{"--prepared-revision": true, "--workflow-id": true, "--definition-revision": true, "--workspace": true, "--state-dir": true, "--expect-workspace-hash": true, "--source-state-dir": true, "--source-task-id": true, "--source-task-revision": true, "--source-criterion-id": true}
	vals := map[string]string{}
	for i := 0; i < len(args); i++ {
		token := args[i]
		if token == "--json" {
			if p.json {
				return preparedSkillOptionCLIArgs{}, false
			}
			p.json = true
			continue
		}
		if keys[token] || token == "--config" {
			if vals[token] != "" || i+1 >= len(args) {
				return preparedSkillOptionCLIArgs{}, false
			}
			i++
			if args[i] == "" || strings.HasPrefix(args[i], "-") {
				return preparedSkillOptionCLIArgs{}, false
			}
			vals[token] = args[i]
			continue
		}
		if p.q.TaskID != "" || !preparedSkillCLITaskID.MatchString(token) {
			return preparedSkillOptionCLIArgs{}, false
		}
		p.q.TaskID = app.TaskID(token)
	}
	for key := range keys {
		if vals[key] == "" {
			return preparedSkillOptionCLIArgs{}, false
		}
	}
	rev, ok1 := preparedSkillCLIRevision(vals["--prepared-revision"])
	def, ok2 := preparedSkillCLIRevision(vals["--definition-revision"])
	sr, ok3 := preparedSkillCLIRevision(vals["--source-task-revision"])
	p.q.Options = app.PreparedTaskFirstStartOptions{Revision: rev, DefinitionRevision: def, WorkflowID: app.WorkflowID(vals["--workflow-id"])}
	p.q.WorkspaceHash = vals["--expect-workspace-hash"]
	p.q.SourceStateDir = vals["--source-state-dir"]
	p.q.SourceTaskID = app.TaskID(vals["--source-task-id"])
	p.q.SourceTaskRevision = sr
	p.q.SourceCriterionID = vals["--source-criterion-id"]
	p.workspace, p.state, p.configPath = vals["--workspace"], vals["--state-dir"], vals["--config"]
	if !ok1 || !ok2 || !ok3 || !p.q.Valid() || !reviewedSkillAbsolutePath(p.workspace) || !reviewedSkillAbsolutePath(p.state) || !reviewedSkillAbsolutePath(p.q.SourceStateDir) || p.configPath != "" && !reviewedSkillAbsolutePath(p.configPath) {
		return preparedSkillOptionCLIArgs{}, false
	}
	return p, true
}

func (command Command) reviewPreparedSkillOption(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, preparedSkillOptionUsage)
		return ExitOK
	}
	p, ok := parsePreparedSkillOptionCLIArgs(args)
	if !ok {
		fmt.Fprintln(command.Stderr, preparedSkillOptionUsage)
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	fail := func() int {
		if ctx.Err() != nil {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "historical reviewed skill option for the prepared task not confirmed; no selection")
		return ExitFailed
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) || !reviewedSkillDirectory(p.q.SourceStateDir) || p.configPath != "" && !preparedSkillCLIConfigFile(p.configPath) {
		return fail()
	}
	cfg, e := command.loadConfig(p.workspace, p.configPath, config.Overrides{})
	if e != nil {
		return fail()
	}
	option, e := command.Service.ReviewPreparedTaskSkillOptionFromAccepted(ctx, app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}, p.q)
	q, s, v := p.q, option.Source, option.Target
	if e != nil || ctx.Err() != nil || option.Version != 1 || !option.ReviewOnly || !option.EffectNotMeasured || !option.ApplicabilityNotEstablished || !option.SelectionNotAuthorized || !s.HistoricalOnly || !s.EffectNotMeasured ||
		s.Source.WorkspaceHash != q.WorkspaceHash || s.Source.TaskID != q.SourceTaskID || s.Source.TaskRevision != q.SourceTaskRevision || s.Source.CriterionID != q.SourceCriterionID ||
		v.WorkspaceHash != q.WorkspaceHash || v.TaskID != q.TaskID || v.PreparedRevision != q.Options.Revision || v.WorkflowID != q.Options.WorkflowID || v.DefinitionRevision != q.Options.DefinitionRevision ||
		!app.ValidReviewedWorkspaceSkillName(v.Name) || v.Name != s.Name || v.PackageDigest != s.PackageDigest || !contract.ValidEvidenceDigest(v.PackageDigest) || v.SkillSHA256 != s.SkillSHA256 || !contract.ValidEvidenceDigest(v.SkillSHA256) || v.PackageFiles != 1 || v.PackageBytes <= 0 || v.PackageBytes != s.PackageBytes {
		return fail()
	}
	if p.json {
		return command.writeJSONOutput("task review-prepared-skill-option", option)
	}
	fmt.Fprintf(command.Stdout, "Historical accepted task: %s revision %d criterion %s\nCurrent prepared task: %s revision %d workflow %s definition %d\nReviewed skill option: %s (%d bytes) %s\n", s.Source.TaskID, s.Source.TaskRevision, s.Source.CriterionID, v.TaskID, v.PreparedRevision, v.WorkflowID, v.DefinitionRevision, v.Name, v.PackageBytes, v.PackageDigest)
	fmt.Fprintln(command.Stdout, "One read-only currently reviewable option from the explicitly selected historical task. Applicability and effect not established. No selection or authority. Separately select and run task review-prepared-skill before any confirmation/start.")
	return ExitOK
}
