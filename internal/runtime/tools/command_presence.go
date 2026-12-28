// Package tools 提供显式命令候选元数据观察；不启动命令或改变执行授权。
package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// CommandPresence 只持有原执行环境的非敏感选择，不持有命令执行器或凭据解析器。
type CommandPresence struct {
	backend      ExecBackend
	hostConfined bool
	pathAllowed  bool
}

// NewCommandPresence 从同一次待执行命令的装配收窄纯观察范围。
func NewCommandPresence(execTool ExecCommand) CommandPresence {
	_, allowed := execTool.EnvAllow["PATH"]
	return CommandPresence{backend: execTool.executionBackend(), hostConfined: execTool.HostConfined, pathAllowed: allowed}
}

// SideEffect 不创建进程，不写文件，不接触外部服务。
func (CommandPresence) SideEffect() contract.SideEffectClass { return contract.SideEffectNone }

// Spec 说明观察不是安装、运行、认证或授权证明。
func (CommandPresence) Spec() ports.ToolSpec {
	return ports.ToolSpec{Name: "command_presence", Description: "Observe executable-file candidates for 1–8 explicit bare command names in the configured PATH's trusted system installation directories. This does not run a command, check versions/authentication, or prove the actual sandbox can execute it. Private, untrusted and unsupported paths remain unconfirmed. Use exec_command through its normal policy and approval for help or actual execution.", Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["names"],"properties":{"names":{"type":"array","minItems":1,"maxItems":8,"uniqueItems":true,"items":{"type":"string","pattern":"^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$"}}}}`)}
}

var commandPresenceNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

func decodeCommandPresenceNames(raw []byte) ([]string, bool) {
	if len(raw) == 0 || len(raw) > 2048 || !utf8.Valid(raw) {
		return nil, false
	}
	normalized, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil {
		return nil, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(normalized, &fields) != nil || len(fields) != 1 || fields["names"] == nil {
		return nil, false
	}
	var names []string
	if json.Unmarshal(fields["names"], &names) != nil || len(names) < 1 || len(names) > 8 {
		return nil, false
	}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if !commandPresenceNamePattern.MatchString(name) || seen[name] || string(contract.Redact([]byte(name))) != name {
			return nil, false
		}
		seen[name] = true
	}
	return names, true
}

type commandPresenceItem struct {
	Name        string `json:"name"`
	Observation string `json:"observation"`
}

type commandPresenceReport struct {
	Backend  string                `json:"backend"`
	Coverage string                `json:"coverage"`
	Items    []commandPresenceItem `json:"items"`
}

func unknownCommandPresence(names []string) commandPresenceReport {
	report := commandPresenceReport{Coverage: "unavailable", Items: make([]commandPresenceItem, len(names))}
	for i, name := range names {
		report.Items[i] = commandPresenceItem{Name: name, Observation: "unconfirmed"}
	}
	return report
}

// Execute 只在已有 PATH 白名单下观察固定系统目录；不回退到未配置的宿主或容器。
func (tool CommandPresence) Execute(ctx context.Context, raw json.RawMessage) contract.ToolResult {
	names, ok := decodeCommandPresenceNames(raw)
	if !ok {
		return contract.ToolFailure("invalid_arguments", "command_presence requires 1 to 8 unique bare command names")
	}
	if ctx.Err() != nil {
		return contract.ToolFailure("cancelled", "command presence observation cancelled")
	}
	report := unknownCommandPresence(names)
	backend := "unsupported"
	switch tool.backend {
	case ExecBackendDocker:
		backend = "docker"
	case ExecBackendHost, ExecBackendSeatbeltHost:
		if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
			backend = "host"
			if tool.hostConfined {
				backend = HostConfinementName()
			}
			if tool.pathAllowed {
				if value, exists := os.LookupEnv("PATH"); exists {
					report = observeCommandPresence(ctx, names, value, trustedCommandPresenceDirectories())
				}
			}
		}
	}
	if ctx.Err() != nil {
		return contract.ToolFailure("cancelled", "command presence observation cancelled")
	}
	report.Backend = backend
	return contract.ToolSuccess(report, "command candidate metadata only; execution remains unconfirmed and requires normal policy", 0, "", false)
}

// 只认固定系统安装位置；不从模型参数构造任何宿主机目录。
// Homebrew 同根相对链接仍由 os.Root 限制；未知 /bin 等顶层别名保守不解析。
type commandPresenceDirectory struct {
	root     string
	relative string
}

func trustedCommandPresenceDirectories() map[string]commandPresenceDirectory {
	return map[string]commandPresenceDirectory{
		"/usr/bin":           {root: "/usr", relative: "bin"},
		"/usr/sbin":          {root: "/usr", relative: "sbin"},
		"/bin":               {root: "/bin", relative: "."},
		"/sbin":              {root: "/sbin", relative: "."},
		"/usr/local/bin":     {root: "/usr/local", relative: "bin"},
		"/usr/local/sbin":    {root: "/usr/local", relative: "sbin"},
		"/opt/homebrew/bin":  {root: "/opt/homebrew", relative: "bin"},
		"/opt/homebrew/sbin": {root: "/opt/homebrew", relative: "sbin"},
	}
}

// observeCommandPresence 不枚举 PATH 目录，也不跟随根外链接。
// 不可核实项单独降级，已观察的普通文件候选仍可如实返回。
func observeCommandPresence(ctx context.Context, names []string, pathValue string, trusted map[string]commandPresenceDirectory) commandPresenceReport {
	report := unknownCommandPresence(names)
	if pathValue == "" || len(pathValue) > 8192 || !utf8.ValidString(pathValue) || strings.IndexFunc(pathValue, unicode.IsControl) >= 0 {
		return report
	}
	entries := filepath.SplitList(pathValue)
	if len(entries) == 0 || len(entries) > 64 {
		return report
	}
	found, uncertain := make([]bool, len(names)), make([]bool, len(names))
	partial, anyKnown := false, false
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if ctx.Err() != nil {
			return unknownCommandPresence(names)
		}
		if seen[entry] {
			continue
		}
		seen[entry] = true
		directory, ok := trusted[entry]
		if !ok {
			partial = true
			for i := range uncertain {
				uncertain[i] = true
			}
			continue
		}
		for i, observation := range inspectCommandPresenceDirectory(ctx, directory, names) {
			switch observation {
			case "candidate_found":
				found[i], anyKnown = true, true
			case "not_observed":
				anyKnown = true
			default:
				uncertain[i], partial = true, true
			}
		}
	}
	if ctx.Err() != nil || !anyKnown {
		return report
	}
	report.Coverage = "complete"
	if partial {
		report.Coverage = "partial"
	}
	for i := range report.Items {
		switch {
		case found[i]:
			report.Items[i].Observation = "candidate_found"
		case !uncertain[i]:
			report.Items[i].Observation = "not_observed"
		}
	}
	return report
}

func inspectCommandPresenceDirectory(ctx context.Context, directory commandPresenceDirectory, names []string) []string {
	result := make([]string, len(names))
	before, ok := physicalCommandPresenceRoot(directory.root)
	if !ok {
		return result
	}
	root, err := os.OpenRoot(directory.root)
	if err != nil {
		return result
	}
	defer root.Close()
	actual, err := root.Stat(".")
	if err != nil || !os.SameFile(before, actual) {
		return result
	}
	dir, err := root.Stat(directory.relative)
	if err != nil || !dir.IsDir() {
		return result
	}
	for i, name := range names {
		if ctx.Err() != nil {
			return make([]string, len(names))
		}
		path := filepath.Join(directory.relative, name)
		info, err := root.Lstat(path)
		if os.IsNotExist(err) {
			result[i] = "not_observed"
			continue
		}
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			info, err = root.Stat(path)
			if err != nil {
				continue
			}
		}
		result[i] = "not_observed"
		if info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			result[i] = "candidate_found"
		}
	}
	after, ok := physicalCommandPresenceRoot(directory.root)
	if !ok || !os.SameFile(before, after) {
		return make([]string, len(names))
	}
	afterDir, err := root.Stat(directory.relative)
	if err != nil || !os.SameFile(dir, afterDir) {
		return make([]string, len(names))
	}
	return result
}

// 每个根祖先先核物理目录，避免把已知系统目录拼写重解释为任意私有位置。
// 同账户并发替换仍非执行保证；原对象变化只会降低本次观察覆盖。
func physicalCommandPresenceRoot(path string) (os.FileInfo, bool) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, false
	}
	parent := filepath.Dir(path)
	if parent != path {
		if _, ok := physicalCommandPresenceRoot(parent); !ok {
			return nil, false
		}
	}
	info, err := os.Lstat(path)
	return info, err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}
