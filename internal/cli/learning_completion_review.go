package cli

import (
	"context"
	"flag"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type learningCompletionCLIArgs struct {
	workspace, state, targetState string
	run                           domain.RunID
	approval                      string
	selection                     app.LearningCompletionReviewSelection
}

var learningCompletionValueFlags = map[string]struct{}{
	"--learn-candidate-name":     {},
	"--learn-target-state-dir":   {},
	"--learn-target-config":      {},
	"--learn-check-id":           {},
	"--learn-max-model-requests": {},
}

// New flags are strict opt-in only. Legacy parsing is untouched when no new
// flag occurs at an option position.
func parseLearningCompletionCLIArgs(args []string) (learningCompletionCLIArgs, bool, bool) {
	var p learningCompletionCLIArgs
	requested := false
	legacyValue := map[string]bool{"workspace": true, "state-dir": true, "config": true, "approve": true, "deny": true, "resolve": true, "evidence": true, "note": true, "reason": true, "mode": true}
	for i := 0; i < len(args); i++ {
		token := args[i]
		if token == "--" {
			break
		}
		if strings.HasPrefix(token, "--learn-") || strings.HasPrefix(token, "-learn-") {
			requested = true
			break
		}
		if legacyValue[strings.TrimLeft(token, "-")] && strings.HasPrefix(token, "-") && i+1 < len(args) {
			i++
		}
	}
	if !requested {
		return p, false, true
	}
	fail := func() (learningCompletionCLIArgs, bool, bool) { return learningCompletionCLIArgs{}, true, false }
	vals := map[string]string{}
	jsonOut := false
	for i := 0; i < len(args); i++ {
		token := args[i]
		if token == "--json" {
			if jsonOut {
				return fail()
			}
			jsonOut = true
			continue
		}
		_, newFlag := learningCompletionValueFlags[token]
		switch {
		case newFlag || token == "--workspace" || token == "--state-dir" || token == "--config" || token == "--approve":
			if vals[token] != "" || i+1 >= len(args) {
				return fail()
			}
			i++
			if args[i] == "" || strings.HasPrefix(args[i], "-") {
				return fail()
			}
			vals[token] = args[i]
		default:
			if p.run != "" || strings.HasPrefix(token, "-") {
				return fail()
			}
			p.run = domain.RunID(token)
		}
	}
	if len(vals) != 9 || !jsonOut {
		return fail()
	}
	n, ok := preparedSkillCLIRevision(vals["--learn-max-model-requests"])
	p.workspace, p.state, p.targetState = vals["--workspace"], vals["--state-dir"], vals["--learn-target-state-dir"]
	p.approval = vals["--approve"]
	p.selection = app.LearningCompletionReviewSelection{CandidateName: vals["--learn-candidate-name"], CheckID: vals["--learn-check-id"], MaxModelRequests: n, SourceConfigPath: vals["--config"], TargetConfigPath: vals["--learn-target-config"]}
	if !ok || !p.selection.Valid() || !contract.ValidEvidenceDigest(p.approval) || !(app.SkillLearningQuery{RunID: p.run, WorkspaceHash: "sha256:" + strings.Repeat("a", 64)}).Valid() ||
		!reviewedSkillAbsolutePath(p.workspace) || !reviewedSkillAbsolutePath(p.state) || !reviewedSkillAbsolutePath(p.targetState) || !reviewedSkillAbsolutePath(p.selection.SourceConfigPath) || !reviewedSkillAbsolutePath(p.selection.TargetConfigPath) {
		return fail()
	}
	return p, true, true
}
func registerLearningCompletionFlags(flags *flag.FlagSet) {
	flags.String("learn-candidate-name", "", "optional review-only author candidate name, requires all learning options")
	flags.String("learn-target-state-dir", "", "explicit independent existing author state directory")
	flags.String("learn-target-config", "", "explicit author configuration file")
	flags.String("learn-check-id", "", "one independently chosen fixed author check ID")
	flags.String("learn-max-model-requests", "", "explicit author logical request budget 1..64")
}
func (p learningCompletionCLIArgs) physical() bool {
	return reviewedSkillDirectory(p.workspace) && reviewedSkillDirectory(p.state) && reviewedSkillDirectory(p.targetState) && preparedSkillCLIConfigFile(p.selection.SourceConfigPath) && preparedSkillCLIConfigFile(p.selection.TargetConfigPath)
}
func (command Command) prepareLearningCompletion(ctx context.Context, p learningCompletionCLIArgs, cfg config.Config) (*app.LearningCompletionReviewPreparation, error) {
	if !p.physical() {
		return nil, app.ErrTaskUnverified
	}
	target, e := command.loadConfig(p.workspace, p.selection.TargetConfigPath, config.Overrides{})
	if e != nil {
		return nil, app.ErrTaskUnverified
	}
	return command.Service.PrepareLearningCompletionReview(ctx, app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}, app.TaskScope{Workspace: p.workspace, StateDir: p.targetState, Config: target}, p.run, p.approval, p.selection)
}
