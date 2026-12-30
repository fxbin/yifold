// Package cli 提供本地技能管理命令，JSON 模式每条记录独占一行。
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

// skillsCommand 管理显式本地技能包；安装不执行脚本，也不隐式改写运行配置。
func (command Command) skillsCommand(ctx context.Context, arguments []string) int {
	if len(arguments) == 0 {
		fmt.Fprintln(command.Stderr, "skills requires list, show, list-configured, show-configured, review-accepted-reuse, review-accepted-reference-reuse, review-failed-reuse, review-failed-reference-reuse, review-accepted-transfer, review-accepted-author-history, review-learning-opportunities, compare-observed-reuse, review-author-draft, review-mcp-author-draft, create-reviewed-author-task, read-reviewed-author-task, create-reviewed-mcp-author-task, read-reviewed-mcp-author-task, review-author-plan, prepare-reviewed-author-plan, read-author-plan, review-mcp-author-plan, prepare-reviewed-mcp-author-plan, read-mcp-author-plan, inspect-source, review-source, review-candidate, review-candidate-source, review-reference-candidate-source, install-accepted-candidate, install-accepted-reference-candidate, install-accepted-transfer, install-accepted-reference-transfer, install, install-reviewed, status-reviewed, enable-reviewed, disable-reviewed, remove, enable or disable")
		return ExitUsage
	}
	action := arguments[0]
	if action == "review-failed-reuse" {
		return command.reviewFailedSkillReuse(ctx, arguments[1:])
	}
	if action == "review-failed-reference-reuse" {
		return command.reviewFailedReferenceSkillReuse(ctx, arguments[1:])
	}
	if action == "review-accepted-author-history" {
		return command.reviewAcceptedAuthorHistory(ctx, arguments[1:])
	}
	if action == "install-accepted-reference-transfer" {
		return command.installAcceptedReferenceTransfer(ctx, arguments[1:])
	}
	if action == "install-accepted-transfer" {
		return command.installAcceptedTransfer(ctx, arguments[1:])
	}
	if action == "install-accepted-reference-candidate" {
		return command.installAcceptedReferenceCandidate(ctx, arguments[1:])
	}
	if action == "install-accepted-candidate" {
		return command.installAcceptedCandidate(ctx, arguments[1:])
	}
	if action == "review-accepted-transfer" {
		return command.reviewAcceptedSkillTransfer(ctx, arguments[1:])
	}
	if action == "review-author-plan" || action == "prepare-reviewed-author-plan" || action == "read-author-plan" || action == "review-mcp-author-plan" || action == "prepare-reviewed-mcp-author-plan" || action == "read-mcp-author-plan" {
		return command.reviewedSkillAuthorPlan(ctx, action, arguments[1:])
	}
	if action == "create-reviewed-author-task" || action == "read-reviewed-author-task" || action == "create-reviewed-mcp-author-task" || action == "read-reviewed-mcp-author-task" {
		return command.reviewedSkillAuthorTask(ctx, action, arguments[1:])
	}
	if action == "review-mcp-author-draft" {
		return command.reviewSkillMCPAuthorDraft(ctx, arguments[1:])
	}
	if action == "review-author-draft" {
		return command.reviewSkillAuthorDraft(ctx, arguments[1:])
	}
	if action == "compare-observed-reuse" {
		return command.compareObservedSkillReuse(ctx, arguments[1:])
	}
	if action == "list-configured" || action == "show-configured" {
		return command.configuredSkillCommand(ctx, action, arguments[1:])
	}
	if action == "review-learning-opportunities" {
		return command.reviewLearningOpportunities(ctx, arguments[1:])
	}
	if action == "review-accepted-reuse" {
		return command.reviewAcceptedSkillReuse(ctx, arguments[1:])
	}
	if action == "review-accepted-reference-reuse" {
		return command.reviewAcceptedReferenceSkillReuse(ctx, arguments[1:])
	}
	if action == "inspect-source" {
		return command.inspectSkillSource(ctx, arguments[1:])
	}
	if action == "review-candidate" || action == "review-candidate-source" || action == "review-reference-candidate-source" || action == "disable-reviewed" {
		return command.candidateSkillCommand(ctx, action, arguments[1:])
	}
	if action == "review-source" || action == "install-reviewed" || action == "status-reviewed" || action == "enable-reviewed" {
		return command.reviewedSkillCommand(ctx, action, arguments[1:])
	}
	switch action {
	case "list", "show", "install", "remove", "enable", "disable":
	default:
		fmt.Fprintln(command.Stderr, "unknown skills subcommand")
		return ExitUsage
	}
	flags := flag.NewFlagSet("skills "+action, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	workspace := flags.String("workspace", "", "workspace root (defaults to current directory)")
	scope := flags.String("scope", "workspace", "management target: workspace or user")
	shared := flags.Bool("shared", false, "include cross-client .agents/skills in list and show")
	jsonOutput := flags.Bool("json", false, "write NDJSON to stdout")
	audit := flags.Bool("audit", false, "run skillshare audit on the source before install (requires skillshare CLI)")
	if err := flags.Parse(normalizeFlagsThenPositionals(arguments[1:], map[string]struct{}{"--workspace": {}, "--scope": {}})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	if action == "list" && flags.NArg() != 0 || action != "list" && flags.NArg() != 1 || *scope != "workspace" && *scope != "user" {
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if *audit && (action == "list" || action == "show") {
		fmt.Fprintln(command.Stderr, "skills --audit is only supported with install")
		return ExitUsage
	}
	if *workspace == "" {
		path, err := os.Getwd()
		if err != nil {
			fmt.Fprintln(command.Stderr, "resolve workspace failed")
			return ExitFailed
		}
		*workspace = path
	}
	if action == "list" || action == "show" {
		catalog, err := command.Service.Skills(*workspace, *shared)
		if err != nil {
			fmt.Fprintln(command.Stderr, "skills discovery failed:", err)
			return ExitFailed
		}
		for _, diagnostic := range catalog.Diagnostics {
			fmt.Fprintf(command.Stderr, "skills: %q (%s): %s\n", diagnostic.Name, diagnostic.Scope, diagnostic.Code)
		}
		if action == "list" {
			for _, entry := range catalog.Entries() {
				if *jsonOutput {
					if writeJSONChecked(command.Stdout, entry) != nil {
						return ExitFailed
					}
				} else {
					fmt.Fprintln(command.Stdout, app.SkillSummary(entry))
				}
			}
			return ExitOK
		}
		content, err := catalog.Inspect(flags.Arg(0))
		if err != nil {
			fmt.Fprintln(command.Stderr, "skills show failed:", err)
			return ExitFailed
		}
		content.Instructions = string(contract.Redact([]byte(content.Instructions)))
		for index := range content.Resources {
			content.Resources[index].Path = string(contract.Redact([]byte(content.Resources[index].Path)))
		}
		if *jsonOutput {
			if writeJSONChecked(command.Stdout, content) != nil {
				return ExitFailed
			}
		} else {
			fmt.Fprintf(command.Stdout, "%s (%s)\n%s\n\n%s\n", content.Name, content.Scope, content.Description, content.Instructions)
			for _, resource := range content.Resources {
				fmt.Fprintf(command.Stdout, "%s\t%d bytes\n", resource.Path, resource.Bytes)
			}
		}
		return ExitOK
	}
	store, err := command.Service.SkillStoreFor(*workspace, *scope)
	if err != nil {
		fmt.Fprintln(command.Stderr, "skills target failed:", err)
		return ExitFailed
	}
	name := flags.Arg(0)
	switch action {
	case "install":
		if *audit {
			if _, auditErr := app.RunSkillshareAudit(ctx, name); auditErr != nil {
				fmt.Fprintln(command.Stderr, "skillshare audit failed:", auditErr)
				return ExitFailed
			}
		}
		name, err = store.Install(name)
	case "remove":
		err = store.Remove(name)
	case "enable", "disable":
		err = store.SetEnabled(name, action == "enable")
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, "skills "+action+" failed:", err)
		return ExitFailed
	}
	report := struct {
		Action  string `json:"action"`
		Name    string `json:"name"`
		Scope   string `json:"scope"`
		Success bool   `json:"success"`
	}{Action: action, Name: string(contract.Redact([]byte(name))), Scope: *scope, Success: true}
	if *jsonOutput {
		if writeJSONChecked(command.Stdout, report) != nil {
			return ExitFailed
		}
	} else {
		fmt.Fprintf(command.Stdout, "skills %s: %s (%s)\n", action, report.Name, *scope)
	}
	return ExitOK
}
