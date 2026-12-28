// [INPUT]: 明确本机工作区、一个固定候选名称及用户选定的原摘要/历史标准。
// [OUTPUT]: 只读当前包身份、已验收作者证据，或独立确认后原包停用回执。
// [POS]: 复用 App 的精确校验和持久化边界；不检测模型、安装、启用或执行技能。
package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

type candidateSkillCLIArgs struct {
	workspace, state string
	q                app.WorkspaceSkillCandidateSourceQuery
	json             bool
}

func candidateSkillUsage(action string) string {
	base := "Usage: yifold skills " + action + " <name> --workspace <absolute-directory>"
	if action == "review-candidate-source" || action == "review-reference-candidate-source" || action == "disable-reviewed" {
		base += " --expect-workspace-hash <sha256> --expect-package-digest <sha256> --package-files <n> --package-bytes <n>"
	}
	if action == "review-candidate-source" || action == "review-reference-candidate-source" {
		base += " --state-dir <absolute-directory> --source-task-id <id> --source-task-revision <n> --source-criterion-id <id>"
	}
	return base + " [--json]"
}

// 精确每个动作的旗标；无旧 scope、默认 cwd、任意来源路径或隐式重试。
func parseCandidateSkillCLIArgs(args []string, action string) (candidateSkillCLIArgs, bool) {
	var out candidateSkillCLIArgs
	keys := map[string]bool{"--workspace": true}
	switch action {
	case "review-candidate":
	case "review-candidate-source", "review-reference-candidate-source", "disable-reviewed":
		for _, key := range []string{"--expect-workspace-hash", "--expect-package-digest", "--package-files", "--package-bytes"} {
			keys[key] = true
		}
		if action == "review-candidate-source" || action == "review-reference-candidate-source" {
			for _, key := range []string{"--state-dir", "--source-task-id", "--source-task-revision", "--source-criterion-id"} {
				keys[key] = true
			}
		}
	default:
		return out, false
	}
	values := map[string]string{}
	for i := 0; i < len(args); i++ {
		flag := args[i]
		if flag == "--json" {
			if out.json {
				return candidateSkillCLIArgs{}, false
			}
			out.json = true
			continue
		}
		if keys[flag] {
			if i+1 >= len(args) || values[flag] != "" {
				return candidateSkillCLIArgs{}, false
			}
			v := args[i+1]
			i++
			if v == "" || strings.HasPrefix(v, "-") {
				return candidateSkillCLIArgs{}, false
			}
			values[flag] = v
			continue
		}
		if strings.HasPrefix(flag, "-") || out.q.Name != "" || !app.ValidReviewedWorkspaceSkillName(flag) {
			return candidateSkillCLIArgs{}, false
		}
		out.q.Name = flag
	}
	if !app.ValidReviewedWorkspaceSkillName(out.q.Name) || len(values) != len(keys) || !reviewedSkillAbsolutePath(values["--workspace"]) {
		return candidateSkillCLIArgs{}, false
	}
	out.workspace = values["--workspace"]
	if action == "review-candidate" {
		return out, true
	}
	files, okFiles := preparedSkillCLIRevision(values["--package-files"])
	bytes, okBytes := preparedSkillCLIRevision(values["--package-bytes"])
	// 先限制为可无损转换的整数，再交给 App 自身当前包上限校验。
	if !okFiles || !okBytes || files > 1<<31-1 {
		return candidateSkillCLIArgs{}, false
	}
	out.q.WorkspaceHash = values["--expect-workspace-hash"]
	out.q.PackageDigest = values["--expect-package-digest"]
	out.q.PackageFiles = int(files)
	out.q.PackageBytes = int64(bytes)
	if !out.q.WorkspaceSkillCandidateInstallSelection.Valid() {
		return candidateSkillCLIArgs{}, false
	}
	if action == "disable-reviewed" {
		return out, true
	}
	rev, ok := preparedSkillCLIRevision(values["--source-task-revision"])
	out.state = values["--state-dir"]
	out.q.SourceTaskID = app.TaskID(values["--source-task-id"])
	out.q.SourceTaskRevision = rev
	out.q.SourceCriterionID = values["--source-criterion-id"]
	validSource := out.q.Valid()
	if action == "review-reference-candidate-source" {
		validSource = (app.WorkspaceSkillReferenceSourceQuery{WorkspaceSkillCandidateSourceQuery: out.q}).Valid()
	}
	if !ok || !reviewedSkillAbsolutePath(out.state) || !validSource {
		return candidateSkillCLIArgs{}, false
	}
	return out, true
}

func (command Command) candidateSkillFailure(ctx context.Context, action string, err error) int {
	if action == "disable-reviewed" {
		// 发布可能已发生；不能宣称原包仍启用，也不回退旧停用或重试。
		fmt.Fprintln(command.Stderr, "reviewed workspace skill disable not confirmed; use status-reviewed to inspect the original package and state before any further action; do not retry blindly")
	} else {
		fmt.Fprintln(command.Stderr, "workspace skill candidate review not confirmed")
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ExitCancelled
	}
	return ExitFailed
}

func (command Command) candidateSkillCommand(ctx context.Context, action string, args []string) int {
	usage := candidateSkillUsage(action)
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usage)
		return ExitOK
	}
	p, valid := parseCandidateSkillCLIArgs(args, action)
	if !valid {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if !reviewedSkillDirectory(p.workspace) || p.state != "" && !reviewedSkillDirectory(p.state) {
		return command.candidateSkillFailure(ctx, action, nil)
	}
	if action == "disable-reviewed" {
		selected := p.q.WorkspaceSkillCandidateInstallSelection
		actual, err := command.Service.DisableWorkspaceSkillCandidate(ctx, p.workspace, selected)
		if err != nil || ctx.Err() != nil || actual != selected {
			return command.candidateSkillFailure(ctx, action, err)
		}
		receipt := struct {
			Action string `json:"action"`
			Scope  string `json:"scope"`
			app.WorkspaceSkillCandidateInstallSelection
			Disabled bool `json:"disabled"`
			Success  bool `json:"success"`
		}{Action: action, Scope: "workspace", WorkspaceSkillCandidateInstallSelection: actual, Disabled: true, Success: true}
		if p.json {
			return command.writeJSONOutput("skills "+action, receipt)
		}
		fmt.Fprintf(command.Stdout, "Disabled reviewed workspace skill: %s (%d files, %d bytes) %s\nWorkspace: %s\n", actual.Name, actual.PackageFiles, actual.PackageBytes, actual.PackageDigest, actual.WorkspaceHash)
		fmt.Fprintln(command.Stdout, "Only this local package is disabled; existing runs are not stopped.")
		return ExitOK
	}
	cfg, err := command.loadConfig(p.workspace, "", config.Overrides{})
	if err != nil {
		return command.candidateSkillFailure(ctx, action, err)
	}
	if action == "review-candidate" {
		review, err := command.Service.ReviewWorkspaceSkillCandidate(ctx, p.workspace, cfg, p.q.Name)
		selected := app.WorkspaceSkillCandidateInstallSelection{WorkspaceHash: review.WorkspaceHash, Name: review.Name, PackageDigest: review.PackageDigest, PackageFiles: review.PackageFiles, PackageBytes: review.PackageBytes}
		if err != nil || ctx.Err() != nil || !review.ReviewOnly || review.Name != p.q.Name || !selected.Valid() {
			return command.candidateSkillFailure(ctx, action, err)
		}
		if p.json {
			return command.writeJSONOutput("skills "+action, review)
		}
		fmt.Fprintf(command.Stdout, "Reviewed candidate: %s (%d files, %d bytes) %s\nWorkspace: %s\n", review.Name, review.PackageFiles, review.PackageBytes, review.PackageDigest, review.WorkspaceHash)
		fmt.Fprintln(command.Stdout, "Read-only package identity; not a behavior proof or authorization to install or activate.")
		return ExitOK
	}
	if action == "review-reference-candidate-source" {
		review, err := command.Service.ReviewWorkspaceSkillReferenceSource(ctx, app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}, app.WorkspaceSkillReferenceSourceQuery{WorkspaceSkillCandidateSourceQuery: p.q})
		if err != nil || ctx.Err() != nil || !review.ReviewOnly || review.Version != 1 || review.WorkspaceSkillCandidateInstallSelection != p.q.WorkspaceSkillCandidateInstallSelection || review.Source.TaskID != p.q.SourceTaskID || review.Source.TaskRevision != p.q.SourceTaskRevision || review.Source.CriterionID != p.q.SourceCriterionID || len(review.Files) != 2 {
			return command.candidateSkillFailure(ctx, action, err)
		}
		if p.json {
			return command.writeJSONOutput("skills "+action, review)
		}
		fmt.Fprintf(command.Stdout, "Reviewed reference candidate: %s (%d files, %d bytes) %s\nAccepted source task: %s revision %d criterion %s\n", review.Name, review.PackageFiles, review.PackageBytes, review.PackageDigest, review.Source.TaskID, review.Source.TaskRevision, review.Source.CriterionID)
		for _, file := range review.Files {
			fmt.Fprintf(command.Stdout, "%s: %s (%d bytes), original patch #%d, independent read #%d\n", file.Path, file.SHA256, file.Bytes, file.WorkerPatchSequence, file.ReviewReadSequence)
		}
		fmt.Fprintln(command.Stdout, "Read-only historical evidence; not installation, activation or new execution authorization.")
		return ExitOK
	}
	review, err := command.Service.ReviewWorkspaceSkillCandidateSource(ctx, app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}, p.q)
	if err != nil || ctx.Err() != nil || !review.ReviewOnly || review.WorkspaceSkillCandidateInstallSelection != p.q.WorkspaceSkillCandidateInstallSelection ||
		review.Source.WorkspaceHash != p.q.WorkspaceHash || review.Source.TaskID != p.q.SourceTaskID || review.Source.TaskRevision != p.q.SourceTaskRevision || review.Source.CriterionID != p.q.SourceCriterionID {
		return command.candidateSkillFailure(ctx, action, err)
	}
	if p.json {
		return command.writeJSONOutput("skills "+action, review)
	}
	fmt.Fprintf(command.Stdout, "Reviewed candidate source: %s (%d files, %d bytes) %s\nWorkspace: %s\n", review.Name, review.PackageFiles, review.PackageBytes, review.PackageDigest, review.WorkspaceHash)
	fmt.Fprintf(command.Stdout, "Accepted source task: %s revision %d criterion %s\nAcceptance: %s Evidence: %s\n", review.Source.TaskID, review.Source.TaskRevision, review.Source.CriterionID, review.Source.AcceptanceDigest, review.Source.EvidenceSHA256)
	fmt.Fprintf(command.Stdout, "Worker: %s patch #%d %s\nProgram: %s evidence %s checks %s\nReview: %s read #%d %s final #%d %s\nSkill instructions: %s\n",
		review.WorkerRunID, review.WorkerPatchSequence, review.WorkerPatchEventHash, review.ProgramRunID, review.ProgramEvidenceSHA256, strings.Join(review.CheckIDs, ", "),
		review.Source.ReviewRunID, review.ReviewReadSequence, review.ReviewReadEventHash, review.Source.ReviewSequence, review.Source.ReviewEventHash, review.SkillSHA256)
	fmt.Fprintln(command.Stdout, "Read-only historical evidence; not a new independent behavior validation, install/activation authorization or execution.")
	return ExitOK
}
