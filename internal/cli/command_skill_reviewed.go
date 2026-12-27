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

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

type reviewedSkillCLIArgs struct {
	source    string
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

// reviewedSkillArgs 使用两条新命令各自的精确参数集；拒绝重复旗标、隐式工作区和旧作用域覆盖。
func reviewedSkillArgs(args []string, install bool) (reviewedSkillCLIArgs, bool) {
	var result reviewedSkillCLIArgs
	for index := 0; index < len(args); index++ {
		switch args[index] {
		case "--json":
			if result.json {
				return reviewedSkillCLIArgs{}, false
			}
			result.json = true
		case "--workspace", "--expect-package-digest":
			if !install || index+1 >= len(args) {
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
			if strings.HasPrefix(args[index], "-") || result.source != "" || args[index] == "" {
				return reviewedSkillCLIArgs{}, false
			}
			result.source = args[index]
		}
	}
	if !reviewedSkillAbsolutePath(result.source) ||
		install && (!reviewedSkillAbsolutePath(result.workspace) || !contract.ValidEvidenceDigest(result.digest)) {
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
	install := action == "install-reviewed"
	usage := "Usage: yifold skills review-source <absolute-directory> [--json]"
	if install {
		usage = "Usage: yifold skills install-reviewed <absolute-directory> --expect-package-digest <sha256> --workspace <absolute-directory> [--json]"
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usage)
		return ExitOK
	}
	parsed, valid := reviewedSkillArgs(args, install)
	if !valid {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if !reviewedSkillDirectory(parsed.source) {
		fmt.Fprintln(command.Stderr, "reviewed skill source directory is unavailable or not canonical")
		return ExitFailed
	}
	if !install {
		report, err := command.Service.ReviewSkillSourcePackage(ctx, parsed.source)
		if err != nil {
			return command.reviewedSkillFailure(ctx, false, err)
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
	cfg, err := command.loadConfig(parsed.workspace, "", config.Overrides{})
	if err != nil {
		fmt.Fprintln(command.Stderr, "reviewed skill installation requires an available coding configuration with skills enabled")
		return ExitFailed
	}
	report, err := command.Service.InstallReviewedWorkspaceSkill(ctx, parsed.workspace, cfg, parsed.source, parsed.digest)
	if err != nil {
		return command.reviewedSkillFailure(ctx, true, err)
	}
	result := struct {
		Action string `json:"action"`
		Scope  string `json:"scope"`
		reviewedSkillCLIReport
		Disabled bool `json:"disabled"`
		Success  bool `json:"success"`
	}{
		Action: "install-reviewed", Scope: "workspace",
		reviewedSkillCLIReport: reviewedSkillCLIReport{Name: report.Name, PackageDigest: report.PackageDigest, PackageFiles: report.PackageFiles, PackageBytes: report.PackageBytes},
		Disabled:               true, Success: true,
	}
	if parsed.json {
		return command.writeJSONOutput("skills install-reviewed", result)
	}
	fmt.Fprintf(command.Stdout, "Installed disabled workspace skill: %s (%d files, %d bytes) %s\n", result.Name, result.PackageFiles, result.PackageBytes, result.PackageDigest)
	return ExitOK
}

// 安装异常可能发生在发布之后；不回显底层路径或声明写入必然没有发生。
func (command Command) reviewedSkillFailure(ctx context.Context, install bool, err error) int {
	if install {
		fmt.Fprintln(command.Stderr, "reviewed skill installation not confirmed; inspect the original workspace skill and package digest before any further action; do not retry blindly")
	} else {
		fmt.Fprintln(command.Stderr, "skill source review failed")
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ExitCancelled
	}
	return ExitFailed
}
