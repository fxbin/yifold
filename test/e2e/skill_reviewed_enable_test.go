//go:build e2e && (darwin || linux)

// [INPUT]: 独立精确安装的禁用技能、一次摘要授权、实际漂移和原目录锁。
// [OUTPUT]: 原包冷读、拒绝漂移启用、只移除原标记和独立授权门证据。
// [POS]: 新显式启用路径的验收，不宣称历史普通启停被替换或阻止用户自行修改。
package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/policy"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

func TestReviewedSkillCLIExactEnableColdStatusE2E(t *testing.T) {
	for key, value := range map[string]string{"GOENV": "off", "GOPROXY": "off", "GOSUMDB": "off", "GOTOOLCHAIN": "local", "GONOPROXY": "none", "GOPRIVATE": "", "GOWORK": "off"} {
		t.Setenv(key, value)
	}
	binary := buildYiFoldBinary(t)
	temp := func() string {
		t.Helper()
		p, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	home, workspace, sources := temp(), temp(), temp()
	for key, value := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_MAX_TURNS": "", "AGENT_MAX_TOOL_CALLS": "", "AGENT_MAX_INPUT_TOKENS": "", "AGENT_MAX_OUTPUT_TOKENS": "", "AGENT_MAX_WALL_TIME": "", "AGENT_MAX_COST_USD": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": ""} {
		t.Setenv(key, value)
	}
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	raw := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	remove := func(path string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	stat := func(path string) os.FileInfo {
		t.Helper()
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	absent := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("unexpected file", filepath.Base(path), err)
		}
	}
	cfgPath := config.DefaultPath(workspace)
	cfgBody := "version: 2\npreset: coding\nprovider:\n  base_url: http://127.0.0.1:1/v1\n  model: reviewed-enable-no-model\n  api_key_env: UNUSED_SKILL_ENABLE_KEY\nskills:\n  enabled: true\npolicy:\n  write: ask\n  exec: ask\n"
	write(cfgPath, cfgBody, 0600)
	const name = "fixture-reviewed-enable"
	const legacy = "fixture-enable-legacy"
	root := filepath.Join(workspace, ".agent", "skills")
	source := filepath.Join(sources, name)
	target := filepath.Join(root, name)
	marker := filepath.Join(target, ".yifold-disabled")
	bodyFor := func(n string) string {
		return "---\nname: " + n + "\ndescription: Approval remains required for the isolated example.\ndisable-model-invocation: true\nuser-invocable: true\nallowed-tools: exec_command\n---\nUse the approved guide; never execute bundled scripts automatically.\n"
	}
	body, script := bodyFor(name), "#!/bin/sh\nprintf 'executed' > executed-marker\n"
	write(filepath.Join(source, "SKILL.md"), body, 0600)
	write(filepath.Join(source, "guide.txt"), "guide-a\n", 0600)
	write(filepath.Join(source, "scripts/run.sh"), script, 0700)
	calls := 0
	cli := func(want int, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = workspace
		cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_DATA_HOME=" + filepath.Join(home, "data"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		calls++
		got := 0
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatal("CLI process did not exit", args[1], err)
			}
			got = exit.ExitCode()
		}
		if got != want {
			t.Fatalf("CLI %s exit=%d want=%d stderr=%q stdout=%q", args[1], got, want, stderr.String(), out)
		}
		if want != 0 && len(bytes.TrimSpace(out)) != 0 {
			t.Fatal("failure emitted success-like result", args[1], string(out))
		}
		return out
	}
	type fact struct {
		Name   string `json:"name"`
		Digest string `json:"package_digest"`
		Files  int    `json:"package_files"`
		Bytes  int64  `json:"package_bytes"`
	}
	decode := func(out []byte) fact {
		t.Helper()
		var f fact
		if json.Unmarshal(out, &f) != nil || f.Name != name || !contract.ValidEvidenceDigest(f.Digest) || f.Files != 3 || f.Bytes != int64(len(body)+len(script)+len("guide-a\n")) {
			t.Fatal("original package fact invalid", string(out))
		}
		return f
	}
	original := decode(cli(0, "skills", "review-source", source, "--json"))
	cli(0, "skills", "install-reviewed", source, "--workspace", workspace, "--expect-package-digest", original.Digest, "--json")
	checkStatus := func(disabled bool, want fact) {
		t.Helper()
		out := cli(0, "skills", "status-reviewed", name, "--workspace", workspace, "--json")
		var row struct {
			fact
			Action   string `json:"action"`
			Scope    string `json:"scope"`
			Status   string `json:"status"`
			Disabled *bool  `json:"disabled"`
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(out, &row) != nil || json.Unmarshal(out, &fields) != nil || len(fields) != 8 || row.Action != "status-reviewed" || row.Scope != "workspace" || row.Status != "found" || row.Disabled == nil || *row.Disabled != disabled || row.fact != want {
			t.Fatal("original status not exact", string(out))
		}
	}
	enable := func(want int, digest string) []byte {
		t.Helper()
		return cli(want, "skills", "enable-reviewed", name, "--workspace", workspace, "--expect-package-digest", digest, "--json")
	}
	disabled := func() {
		t.Helper()
		info := stat(marker)
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 0 {
			t.Fatal("original disabled marker changed unexpectedly")
		}
	}
	disabled()
	checkStatus(true, original)
	// 状态冷读不读取用户或项目配置，也不创建替代目标。
	remove(cfgPath)
	checkStatus(true, original)
	absent(cfgPath)
	write(cfgPath, cfgBody, 0600)
	cli(4, "skills", "status-reviewed", "fixture-nonexistent", "--workspace", workspace, "--json")
	absent(filepath.Join(root, "fixture-nonexistent"))
	for _, args := range [][]string{
		{"skills", "enable-reviewed", name, "--workspace", workspace},
		{"skills", "enable-reviewed", name, "--expect-package-digest", original.Digest},
		{"skills", "enable-reviewed", name, "--workspace", workspace, "--expect-package-digest", "sha256:invalid"},
		{"skills", "enable-reviewed", name, "--workspace", workspace, "--expect-package-digest", original.Digest, "--expect-package-digest", original.Digest},
		{"skills", "enable-reviewed", name, "--workspace", workspace, "--workspace", workspace, "--expect-package-digest", original.Digest},
		{"skills", "enable-reviewed", name, "--workspace", workspace, "--expect-package-digest", original.Digest, "--scope", "user"},
		{"skills", "enable-reviewed", name, "--workspace", workspace, "--expect-package-digest", original.Digest, "--json", "--json"},
		{"skills", "status-reviewed", name},
		{"skills", "status-reviewed", name, "--workspace", workspace, "--expect-package-digest", original.Digest},
		{"skills", "status-reviewed", name, "--workspace", workspace, "--json", "--json"},
	} {
		cli(2, args...)
		disabled()
	}
	enable(4, "sha256:"+strings.Repeat("b", 64))
	disabled()
	// 旧实际RED的同长改写，与另一个独立仅执行位改写，都必须拒绝旧预览证明。
	write(filepath.Join(target, "guide.txt"), "guide-b\n", 0600)
	changed := decode(cli(0, "skills", "review-source", target, "--json"))
	if changed.Digest == original.Digest {
		t.Fatal("same-size resource content identity did not change")
	}
	checkStatus(true, changed)
	enable(4, original.Digest)
	disabled()
	write(filepath.Join(target, "guide.txt"), "guide-a\n", 0600)
	if err := os.Chmod(filepath.Join(target, "scripts/run.sh"), 0600); err != nil {
		t.Fatal(err)
	}
	modeChanged := decode(cli(0, "skills", "review-source", target, "--json"))
	if modeChanged.Digest == original.Digest {
		t.Fatal("executable-only identity did not change")
	}
	checkStatus(true, modeChanged)
	enable(4, original.Digest)
	disabled()
	if err := os.Chmod(filepath.Join(target, "scripts/run.sh"), 0700); err != nil {
		t.Fatal(err)
	}
	// 异常标记未知不能改成已启用；真实同标记文件字节及inode不变。
	write(marker, "bad", 0600)
	badInfo := stat(marker)
	cli(4, "skills", "status-reviewed", name, "--workspace", workspace, "--json")
	enable(4, original.Digest)
	if raw(marker) != "bad" || !os.SameFile(badInfo, stat(marker)) {
		t.Fatal("invalid marker overwritten/deleted")
	}
	write(marker, "", 0700)
	cli(4, "skills", "status-reviewed", name, "--workspace", workspace, "--json")
	enable(4, original.Digest)
	if stat(marker).Mode().Perm() != 0700 {
		t.Fatal("executable marker changed")
	}
	write(marker, "", 0600)
	// 实际别名输入不可把工作区重定位，锁争用不能操作原标记或阻止本地后续冷读。
	alias := filepath.Join(sources, "workspace-alias")
	if err := os.Symlink(workspace, alias); err != nil {
		t.Fatal(err)
	}
	cli(4, "skills", "status-reviewed", name, "--workspace", alias, "--json")
	cli(4, "skills", "enable-reviewed", name, "--workspace", alias, "--expect-package-digest", original.Digest, "--json")
	disabled()
	lease, err := lock.Acquire(filepath.Join(root, ".yifold-skills.lock"))
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if err := lease.Release(); err != nil {
				t.Fatal(err)
			}
		}()
		enable(4, original.Digest)
		disabled()
	}()
	// 启用要求明确的当前配置与无同名冲突。低根出现后不自动删除/启用任何包。
	write(cfgPath, strings.Replace(cfgBody, "enabled: true", "enabled: false", 1), 0600)
	enable(4, original.Digest)
	disabled()
	checkStatus(true, original)
	write(cfgPath, cfgBody, 0600)
	lower := filepath.Join(home, ".yifold", "skills", name, "SKILL.md")
	write(lower, body+"lower original\n", 0600)
	enable(4, original.Digest)
	disabled()
	if raw(lower) != body+"lower original\n" {
		t.Fatal("lower exact record altered")
	}
	checkStatus(true, original)
	remove(lower)
	remove(filepath.Dir(lower))
	// 真成功仅改原包标记。记录每个原普通文件的身份、字节、权限位，前后均核对。
	checkStatus(true, original)
	before := map[string]os.FileInfo{}
	for _, p := range []string{"SKILL.md", "guide.txt", "scripts/run.sh"} {
		before[p] = stat(filepath.Join(target, p))
	}
	out := enable(0, original.Digest)
	var ack struct {
		fact
		Action   string `json:"action"`
		Scope    string `json:"scope"`
		Disabled *bool  `json:"disabled"`
		Success  bool   `json:"success"`
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(out, &ack) != nil || json.Unmarshal(out, &fields) != nil || len(fields) != 8 || ack.fact != original || ack.Action != "enable-reviewed" || ack.Scope != "workspace" || ack.Disabled == nil || *ack.Disabled || !ack.Success {
		t.Fatal("enable receipt mismatch", string(out))
	}
	absent(marker)
	checkStatus(false, original)
	enable(4, original.Digest)
	absent(marker)
	checkStatus(false, original)
	for path, want := range map[string]string{"SKILL.md": body, "guide.txt": "guide-a\n", "scripts/run.sh": script} {
		p := filepath.Join(target, path)
		after := stat(p)
		if raw(p) != want || raw(filepath.Join(source, path)) != want || !os.SameFile(before[path], after) || before[path].Mode() != after.Mode() || !before[path].ModTime().Equal(after.ModTime()) {
			t.Fatal("original payload inode/bytes/mode changed", path)
		}
	}
	// 实际当前运行时 load，手动显式技能可读的精确摘要与原指令一致；allowed-tools扩展不授予权限。
	catalog, err := (app.Service{}).Skills(workspace, false)
	if err != nil {
		t.Fatal(err)
	}
	tool := &skills.Skill{Catalog: catalog}
	tool.PrepareTask("$" + name + " explicitly load reviewed skill")
	loaded := tool.Execute(t.Context(), encode(map[string]string{"name": name}))
	var content contract.SkillContent
	if !loaded.OK || json.Unmarshal(loaded.Data, &content) != nil || content.Name != name || content.SHA256 != goalMemoryRefSHA([]byte(body)) || !strings.Contains(content.Instructions, "never execute bundled scripts automatically") {
		t.Fatal("actual skill read did not load original enabled package", loaded.Code)
	}
	cfg, err := config.Load(cfgPath, config.Overrides{})
	if err != nil || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "ask" || raw(cfgPath) != cfgBody {
		t.Fatal("existing authorization config changed", err)
	}
	view, err := tools.NewWorkspace(workspace, nil, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	gate, err := policy.New(cfg.Policy.Write, cfg.Policy.Exec, cfg.Policy.ProtectedPaths, tools.ApplyPatch{Workspace: view})
	if err != nil {
		t.Fatal(err)
	}
	decision, err := gate.Decide("exec_command", encode(map[string]any{"argv": []string{"printf", "not-executed"}, "cwd": "."}))
	if err != nil || decision.Effect != policy.Ask {
		t.Fatal("explicit skill granted execution authorization", err, decision.Effect)
	}
	// 独立旧普通技能的启停/重复启用保留旧合同，不冒称所有旧入口都变严格。
	legacySource := filepath.Join(sources, legacy)
	write(filepath.Join(legacySource, "SKILL.md"), bodyFor(legacy), 0600)
	legacyTarget := filepath.Join(root, legacy)
	cli(0, "skills", "install", legacySource, "--workspace", workspace, "--scope", "workspace", "--json")
	cli(0, "skills", "disable", legacy, "--workspace", workspace, "--json")
	stat(filepath.Join(legacyTarget, ".yifold-disabled"))
	cli(0, "skills", "enable", legacy, "--workspace", workspace, "--json")
	cli(0, "skills", "enable", legacy, "--workspace", workspace, "--json")
	absent(filepath.Join(legacyTarget, ".yifold-disabled"))
	if raw(filepath.Join(legacyTarget, "SKILL.md")) != bodyFor(legacy) {
		t.Fatal("legacy content drift")
	}
	for _, p := range []string{workspace, target, filepath.Join(target, "scripts"), source, filepath.Join(source, "scripts"), home} {
		absent(filepath.Join(p, "executed-marker"))
	}
	checkStatus(false, original)
	t.Logf("actual CLI processes=%d original sha=%s; old same-length drift blocked by explicit reviewed path, mode/marker/alias/lock/config/lower collisions rejected, precise success removed marker only, repeated rejects, cold actual enabled and exact runtime load; policy exec remains Ask, legacy enable unchanged; no model or script execution", calls, original.Digest)
}
