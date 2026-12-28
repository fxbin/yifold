package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
)

// 沿用已存在的精确source query语法；历史分支不读当前配置。
func (command Command) reviewAcceptedAuthorHistory(ctx context.Context, args []string) int {
	usage := strings.Replace(candidateSkillUsage("review-candidate-source"), "review-candidate-source", "review-accepted-author-history", 1)
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usage)
		return ExitOK
	}
	q, ok := parseCandidateSkillCLIArgs(args, "review-candidate-source")
	if !ok {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	fail := func() int {
		if ctx.Err() != nil {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, "original accepted skill author history not confirmed; no current candidate or installation state verified")
		return ExitFailed
	}
	if !reviewedSkillDirectory(q.workspace) || !reviewedSkillDirectory(q.state) {
		return fail()
	}
	r, e := command.Service.ReadAcceptedSkillAuthorHistory(ctx, app.TaskScope{Workspace: q.workspace, StateDir: q.state}, q.q)
	if e != nil || ctx.Err() != nil || !r.ReviewOnly || r.WorkspaceSkillCandidateInstallSelection != q.q.WorkspaceSkillCandidateInstallSelection || r.Source.TaskID != q.q.SourceTaskID || r.Source.TaskRevision != q.q.SourceTaskRevision || r.Source.CriterionID != q.q.SourceCriterionID || r.Source.WorkspaceHash != q.q.WorkspaceHash {
		return fail()
	}
	if q.json {
		return command.writeJSONOutput("skills review-accepted-author-history", r)
	}
	fmt.Fprintf(command.Stdout, "Verified historical original author %s, skill %s, package %s. Current candidate/installation not observed; no permission to install or execute.\n", r.Source.TaskID, r.Name, r.PackageDigest)
	return ExitOK
}
