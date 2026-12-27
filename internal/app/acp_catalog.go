// [INPUT]: 五种启动约定、用户安装目录和显式的项目目录。
// [OUTPUT]: 可用性、实际命令与绑定项目及程序版本的确认摘要。
// [POS]: 只做发现，不运行探测命令，不从项目接收可执行文件。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/runtime/tools"
	"github.com/fxbin/yifold/internal/runtime/userdir"
)

type acpRecipe struct {
	id, name, cli, adapter, key string
	args                        []string
}

var acpRecipes = []acpRecipe{
	{"codex", "Codex", "codex", "codex-acp", "OPENAI_API_KEY", nil},
	{"dsh", "DeepSeek Harness", "dsh", "dsh", "DEEPSEEK_API_KEY", []string{"--profile", "acp"}},
	{"gemini", "Gemini CLI", "gemini", "gemini", "GEMINI_API_KEY", []string{"--acp"}},
	{"claude", "Claude Code", "claude", "claude-agent-acp", "ANTHROPIC_API_KEY", nil},
	{"pi", "Pi Agent", "pi", "pi-acp", "OPENAI_API_KEY", nil},
}

// ACPAgent 区分 CLI 与 ACP 入口。只有握手能确认协议可用。
type ACPAgent struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	CLI          string   `json:"cli"`
	Adapter      string   `json:"adapter"`
	Args         []string `json:"args"`
	Executable   string   `json:"executable"`
	CLIInstalled bool     `json:"cli_installed"`
	KeyEnv       string   `json:"key_env"`
	Digest       string   `json:"digest"`
}

var errACPPolicy = errors.New("ACP 需要明确的编码工作区、执行权限和可用的原生沙箱")
var errACPSelection = errors.New("ACP 启动项缺失或已变化，请刷新后重新确认")

func acpScope(path string) (tools.Workspace, error) {
	if !filepath.IsAbs(path) {
		return tools.Workspace{}, errACPPolicy
	}
	root, err := filepath.EvalSymlinks(path)
	if err != nil {
		return tools.Workspace{}, errACPPolicy
	}
	// 外部会话不需要 YiFold 内置模型。已有项目策略解析失败时必须拒绝。
	cfg := config.Defaults()
	pathConfig := config.ResolveDefaultPath(root)
	if _, statErr := os.Lstat(pathConfig); !errors.Is(statErr, os.ErrNotExist) {
		cfg, err = config.Load(pathConfig, config.Overrides{})
	}
	if err != nil || cfg.Policy.Exec == "deny" || (cfg.Preset != config.PresetCoding && cfg.Preset != config.PresetMinimal) || cfg.Sandbox.Backend != "host" || !tools.OSSandboxAvailable() {
		return tools.Workspace{}, errACPPolicy
	}
	ws, _, err := workspaceFor(root, cfg)
	if err != nil {
		return tools.Workspace{}, errACPPolicy
	}
	return ws, nil
}

func acpInside(parent, path string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && filepath.IsLocal(rel)
}

// 不执行登录 shell。桌面启动时 PATH 可能不含用户级安装目录。
func acpPath(root string) []string {
	private, _ := userdir.Path("acp/bin")
	npmBin, _ := userdir.Path("acp/node_modules/.bin")
	home, _ := os.UserHomeDir()
	candidates := append([]string{private, npmBin, filepath.Join(home, ".local/bin")}, filepath.SplitList(os.Getenv("PATH"))...)
	candidates = append(candidates, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin")
	dirs := []string{}
	seen := map[string]bool{}
	for _, d := range candidates {
		if !filepath.IsAbs(d) || strings.Contains(d, ":") {
			continue
		}
		resolved, err := filepath.EvalSymlinks(d)
		if err != nil || seen[resolved] || acpInside(root, resolved) || acpInside(root, filepath.Clean(d)) {
			continue
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0002 != 0 {
			continue
		}
		dirs = append(dirs, resolved)
		seen[resolved] = true
	}
	return dirs
}

type acpFile struct {
	Path     string
	Size     int64
	Modified time.Time
}

func acpFind(dirs []string, root, name string) acpFile {
	for _, dir := range dirs {
		target, err := filepath.EvalSymlinks(filepath.Join(dir, name))
		if err != nil || strings.ContainsAny(target, "\n\r\t\x1b:") || acpInside(root, target) {
			continue
		}
		info, err := os.Stat(target)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 && info.Mode().Perm()&0002 == 0 {
			return acpFile{target, info.Size(), info.ModTime().UTC()}
		}
	}
	return acpFile{}
}

func acpCatalog(ws tools.Workspace) ([]ACPAgent, []string, error) {
	dirs := acpPath(ws.Root)
	rows := make([]ACPAgent, 0, len(acpRecipes))
	for _, r := range acpRecipes {
		binary := acpFind(dirs, ws.Root, r.adapter)
		cli := acpFind(dirs, ws.Root, r.cli)
		row := ACPAgent{ID: r.id, Name: r.name, CLI: r.cli, Adapter: r.adapter, Args: append([]string{}, r.args...), Executable: binary.Path, CLIInstalled: cli.Path != "", KeyEnv: r.key}
		if row.Executable != "" {
			digest, err := canonicaljson.Fingerprint("yifold/acp/launch/v1", []any{ws.Root, row, binary, cli, dirs})
			if err != nil {
				return nil, nil, errACPSelection
			}
			row.Digest = digest
		}
		rows = append(rows, row)
	}
	return rows, dirs, nil
}

func (Service) ACPAgents(workspace string) ([]ACPAgent, error) {
	ws, err := acpScope(workspace)
	if err != nil {
		return nil, err
	}
	agents, _, err := acpCatalog(ws)
	return agents, err
}
