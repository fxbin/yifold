package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

type configuredSkillCLIArgs struct {
	workspace, configPath, name string
	json                        bool
}

// 配置视图独立于旧管理命令；用户必须明确工作区，不能临时叠加其他扫描根。
func parseConfiguredSkillCLIArgs(args []string, action string) (configuredSkillCLIArgs, bool) {
	var out configuredSkillCLIArgs
	if action != "list-configured" && action != "show-configured" {
		return out, false
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--json":
			if out.json {
				return configuredSkillCLIArgs{}, false
			}
			out.json = true
		case "--workspace", "--config":
			target := &out.workspace
			if arg == "--config" {
				target = &out.configPath
			}
			if *target != "" || i+1 >= len(args) || !reviewedSkillAbsolutePath(args[i+1]) {
				return configuredSkillCLIArgs{}, false
			}
			i++
			*target = args[i]
		default:
			if strings.HasPrefix(arg, "-") || action != "show-configured" || out.name != "" || !app.ValidReviewedWorkspaceSkillName(arg) {
				return configuredSkillCLIArgs{}, false
			}
			out.name = arg
		}
	}
	return out, out.workspace != "" && (action == "list-configured" || out.name != "")
}

func (command Command) configuredSkillCommand(ctx context.Context, action string, args []string) int {
	usage := "Usage: yifold skills " + action
	if action == "show-configured" {
		usage += " <name>"
	}
	usage += " --workspace <absolute-directory> [--config <absolute-file>] [--json]"
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usage)
		return ExitOK
	}
	p, valid := parseConfiguredSkillCLIArgs(args, action)
	if !valid {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	fail := func(message string) int {
		if ctx.Err() != nil {
			return ExitCancelled
		}
		fmt.Fprintln(command.Stderr, message)
		return ExitFailed
	}
	if !reviewedSkillDirectory(p.workspace) || p.configPath != "" && !preparedSkillCLIConfigFile(p.configPath) {
		return fail("configured skills workspace or configuration file unavailable")
	}
	cfg, err := command.loadConfig(p.workspace, p.configPath, config.Overrides{})
	if err != nil {
		return fail("configured skills configuration unavailable")
	}
	// 与真实运行的 configuredSkillTool 同样在扫描前检查启用门。
	if cfg.Skills == nil || !cfg.Skills.Enabled {
		return fail("skills are not enabled in resolved configuration")
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	catalog, err := command.Service.SkillsWithConfig(p.workspace, *cfg.Skills)
	if err != nil {
		return fail("configured skills discovery failed")
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	for _, diagnostic := range catalog.Diagnostics {
		fmt.Fprintf(command.Stderr, "skills: %q (%s): %s\n", diagnostic.Name, diagnostic.Scope, diagnostic.Code)
	}
	if action == "list-configured" {
		for _, entry := range catalog.Entries() {
			if p.json {
				if writeJSONChecked(command.Stdout, entry) != nil {
					return ExitFailed
				}
			} else {
				fmt.Fprintln(command.Stdout, app.SkillSummary(entry))
			}
		}
		return ExitOK
	}
	content, err := catalog.Inspect(p.name)
	if err != nil {
		return fail("configured skill unavailable")
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	// 用户主动查看的禁用/手动技能内容沿用原 show 的脱敏与相对资源边界。
	content.Instructions = string(contract.Redact([]byte(content.Instructions)))
	for i := range content.Resources {
		content.Resources[i].Path = string(contract.Redact([]byte(content.Resources[i].Path)))
	}
	if p.json {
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
