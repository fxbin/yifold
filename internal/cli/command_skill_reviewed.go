package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

type reviewedSkillCLIArgs struct {
	target    string
	workspace string
	digest    string
	json      bool
}

type reviewedSkillCLIReport struct {
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
	PackageFiles  int    `json:"package_files"`
	PackageBytes  int64  `json:"package_bytes"`
}

// reviewedSkillArgs 使用各命令独立的精确参数集；拒绝重复旗标、隐式工作区和旧作用域覆盖。
func reviewedSkillArgs(args []string, action string) (reviewedSkillCLIArgs, bool) {
	workspaceRequired := action != "review-source"
	digestRequired := action == "install-reviewed" || action == "enable-reviewed"
	nameTarget := action == "status-reviewed" || action == "enable-reviewed"
	var result reviewedSkillCLIArgs
	for index := 0; index < len(args); index++ {
		switch args[index] {
		case "--json":
			if result.json {
				return reviewedSkillCLIArgs{}, false
			}
			result.json = true
		case "--workspace", "--expect-package-digest":
			if (args[index] == "--workspace" && !workspaceRequired) ||
				(args[index] == "--expect-package-digest" && !digestRequired) || index+1 >= len(args) {
				return reviewedSkillCLIArgs{}, false
			}
			flag, value := args[index], args[index+1]
			index++
			if value == "" || strings.HasPrefix(value, "-") {
				return reviewedSkillCLIArgs{}, false
			}
			switch flag {
			case "--workspace":
				if result.workspace != "" {
					return reviewedSkillCLIArgs{}, false
				}
				result.workspace = value
			case "--expect-package-digest":
				if result.digest != "" {
					return reviewedSkillCLIArgs{}, false
				}
				result.digest = value
			}
		default:
			if strings.HasPrefix(args[index], "-") || result.target != "" || args[index] == "" {
				return reviewedSkillCLIArgs{}, false
			}
			result.target = args[index]
		}
	}
	if (nameTarget && !app.ValidReviewedWorkspaceSkillName(result.target)) ||
		(!nameTarget && !reviewedSkillAbsolutePath(result.target)) ||
		(workspaceRequired && !reviewedSkillAbsolutePath(result.workspace)) ||
		(digestRequired && !contract.ValidEvidenceDigest(result.digest)) {
		return reviewedSkillCLIArgs{}, false
	}
	return result, true
}

func reviewedSkillAbsolutePath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && utf8.ValidString(path) &&
		strings.IndexFunc(path, unicode.IsControl) < 0
}

// reviewedSkillDirectory 不将路径别名重解释为另一目标，App 仍在自身边界独立核对。
func reviewedSkillDirectory(path string) bool {
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (command Command) reviewedSkillCommand(ctx context.Context, action string, args []string) int {
	usage := "Usage: yifold skills review-source <absolute-directory> [--json]"
	switch action {
	case "install-reviewed":
		usage = "Usage: yifold skills install-reviewed <absolute-directory> --expect-package-digest <sha256> --workspace <absolute-directory> [--json]"
	case "enable-reviewed":
		usage = "Usage: yifold skills enable-reviewed <name> --expect-package-digest <sha256> --workspace <absolute-directory> [--json]"
	case "status-reviewed":
		usage = "Usage: yifold skills status-reviewed <name> --workspace <absolute-directory> [--json]"
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usage)
		return ExitOK
	}
	parsed, valid := reviewedSkillArgs(args, action)
	if !valid {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if (action == "review-source" || action == "install-reviewed") && !reviewedSkillDirectory(parsed.target) {
		fmt.Fprintln(command.Stderr, "reviewed skill source directory is unavailable or not canonical")
		return ExitFailed
	}
	if action == "review-source" {
		report, err := command.Service.ReviewSkillSourcePackage(ctx, parsed.target)
		if err != nil {
			return command.reviewedSkillFailure(ctx, action, err)
		}
		result := reviewedSkillCLIReport{Name: report.Name, PackageDigest: report.PackageDigest, PackageFiles: report.PackageFiles, PackageBytes: report.PackageBytes}
		if parsed.json {
			return command.writeJSONOutput("skills review-source", result)
		}
		fmt.Fprintf(command.Stdout, "Reviewed source: %s (%d files, %d bytes) %s\n", result.Name, result.PackageFiles, result.PackageBytes, result.PackageDigest)
		fmt.Fprintln(command.Stdout, "Package identity only; not a runtime validation or authorization to install or activate.")
		return ExitOK
	}
	// 在装载配置前检查显式工作区，避免缺失目标悄悄回退到用户配置。
	if !reviewedSkillDirectory(parsed.workspace) {
		fmt.Fprintln(command.Stderr, "reviewed skill workspace is unavailable or not canonical")
		return ExitFailed
	}
	// 原包冷读不需要配置、模型或其他技能发现根。
	if action == "status-reviewed" {
		state, err := command.Service.ReadReviewedWorkspaceSkill(ctx, parsed.workspace, parsed.target)
		if err != nil {
			return command.reviewedSkillFailure(ctx, action, err)
		}
		result := struct {
			Action string `json:"action"`
			Scope  string `json:"scope"`
			Status string `json:"status"`
			reviewedSkillCLIReport
			Disabled bool `json:"disabled"`
		}{
			Action: action, Scope: "workspace", Status: "found",
			reviewedSkillCLIReport: reviewedSkillCLIReport{Name: state.Name, PackageDigest: state.PackageDigest, PackageFiles: state.PackageFiles, PackageBytes: state.PackageBytes},
			Disabled:               !state.Enabled,
		}
		if parsed.json {
			return command.writeJSONOutput("skills status-reviewed", result)
		}
		fmt.Fprintf(command.Stdout, "Reviewed workspace skill: %s (%d files, %d bytes) %s disabled=%t\n", result.Name, result.PackageFiles, result.PackageBytes, result.PackageDigest, result.Disabled)
		return ExitOK
	}
	cfg, err := command.loadConfig(parsed.workspace, "", config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "reviewed skill change requires an available coding configuration with skills enabled")
		return ExitFailed
	}
	var result reviewedSkillCLIReport
	install := action == "install-reviewed"
	if install {
		report, err := command.Service.InstallReviewedWorkspaceSkill(ctx, parsed.workspace, cfg, parsed.target, parsed.digest)
		if err != nil {
			return command.reviewedSkillFailure(ctx, action, err)
		}
		result = reviewedSkillCLIReport{Name: report.Name, PackageDigest: report.PackageDigest, PackageFiles: report.PackageFiles, PackageBytes: report.PackageBytes}
	} else {
		report, err := command.Service.EnableReviewedWorkspaceSkill(ctx, parsed.workspace, cfg, parsed.target, parsed.digest)
		if err != nil {
			return command.reviewedSkillFailure(ctx, action, err)
		}
		result = reviewedSkillCLIReport{Name: report.Name, PackageDigest: report.PackageDigest, PackageFiles: report.PackageFiles, PackageBytes: report.PackageBytes}
	}
	receipt := struct {
		Action string `json:"action"`
		Scope  string `json:"scope"`
		reviewedSkillCLIReport
		Disabled bool `json:"disabled"`
		Success  bool `json:"success"`
	}{
		Action: action, Scope: "workspace", reviewedSkillCLIReport: result,
		Disabled: install, Success: true,
	}
	if parsed.json {
		return command.writeJSONOutput("skills "+action, receipt)
	}
	if install {
		fmt.Fprintf(command.Stdout, "Installed disabled workspace skill: %s (%d files, %d bytes) %s\n", result.Name, result.PackageFiles, result.PackageBytes, result.PackageDigest)
	} else {
		fmt.Fprintf(command.Stdout, "Enabled reviewed workspace skill: %s (%d files, %d bytes) %s\n", result.Name, result.PackageFiles, result.PackageBytes, result.PackageDigest)
	}
	return ExitOK
}

// 变更异常可能发生在实际修改之后；不回显底层路径或声明写入必然没有发生。
func (command Command) reviewedSkillFailure(ctx context.Context, action string, err error) int {
	switch action {
	case "install-reviewed":
		fmt.Fprintln(command.Stderr, "reviewed skill installation not confirmed; inspect the original workspace skill and package digest before any further action; do not retry blindly")
	case "enable-reviewed":
		fmt.Fprintln(command.Stderr, "reviewed skill enable not confirmed; use status-reviewed to inspect the original workspace skill and package digest before any further action; do not retry blindly")
	case "status-reviewed":
		fmt.Fprintln(command.Stderr, "reviewed workspace skill status not confirmed")
	default:
		fmt.Fprintln(command.Stderr, "skill source review failed")
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ExitCancelled
	}
	return ExitFailed
}
