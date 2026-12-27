//go:build e2e && (darwin || linux)

// [INPUT]: 独立空HOME、临时工作区、真实CLI、显式待审技能包字节与执行位。
// [OUTPUT]: 候选完整摘要、漂移/重名失败以及原子发布后冷读的禁用版本。
// [POS]: 无模型、网络或脚本执行；不安装真实用户技能，不扩大旧管理权限。
package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
)

func TestReviewedSkillCLIExactDisabledPublicationE2E(t *testing.T) {
	// 只构建当前真实二进制；临时HOME设定后才执行所有技能CLI及App调用。
	for key, value := range map[string]string{"GOENV": "off", "GOPROXY": "off", "GOSUMDB": "off", "GOTOOLCHAIN": "local", "GONOPROXY": "none", "GOPRIVATE": "", "GOWORK": "off"} {
		t.Setenv(key, value)
	}
	binary := buildYiFoldBinary(t)
	physicalTemp := func() string {
		t.Helper()
		p, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	home, workspace, sourceRoot := physicalTemp(), physicalTemp(), physicalTemp()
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
	absent := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("unexpected publication or execution", filepath.Base(path), err)
		}
	}
	modeOf := func(path string) os.FileMode {
		t.Helper()
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			t.Fatal("not a regular file", filepath.Base(path), err)
		}
		return info.Mode().Perm()
	}
	configBody := "version: 2\npreset: coding\nprovider:\n  base_url: http://127.0.0.1:1/v1\n  model: reviewed-test-no-model\n  api_key_env: YIFOLD_E2E_UNUSED_SKILL_KEY\nskills:\n  enabled: true\n"
	configPath := config.DefaultPath(workspace)
	write(configPath, configBody, 0600)
	const name = "fixture-reviewed-skill"
	const legacy = "fixture-legacy-skill"
	const shadow = "fixture-shadow-skill"
	bodyFor := func(n string) string {
		return "---\nname: " + n + "\ndescription: Isolated review fixture, never execute bundled script.\ndisable-model-invocation: true\nuser-invocable: true\n---\nRead only the approved guide.\n"
	}
	body := bodyFor(name)
	script := "#!/bin/sh\nprintf 'executed' > executed-marker\n"
	source := filepath.Join(sourceRoot, name)
	target := filepath.Join(workspace, ".agent", "skills", name)
	lowerRoot := filepath.Join(home, ".yifold", "skills")
	write(filepath.Join(source, "SKILL.md"), body, 0600)
	write(filepath.Join(source, "scripts/run.sh"), script, 0700)
	write(filepath.Join(source, "guide.txt"), "guide-a\n", 0600)
	marker := filepath.Join(source, ".yifold-disabled")
	write(marker, "", 0600)
	// 真实CLI子进程只收到被选中的临时环境。无任何API key、token或外部配置继承。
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
				t.Fatal("real CLI did not exit", args[1], err)
			}
			got = exit.ExitCode()
		}
		if got != want {
			t.Fatalf("CLI %s exit=%d want=%d stderr=%q stdout=%q", args[1], got, want, stderr.String(), out)
		}
		if want != 0 && len(bytes.TrimSpace(out)) != 0 {
			t.Fatal("failed CLI emitted success-like JSON", args[1], string(out))
		}
		return out
	}
	type report struct {
		Name   string `json:"name"`
		Digest string `json:"package_digest"`
		Files  int    `json:"package_files"`
		Bytes  int64  `json:"package_bytes"`
	}
	review := func(path string) report {
		t.Helper()
		out := cli(0, "skills", "review-source", path, "--json")
		var r report
		var fields map[string]json.RawMessage
		if json.Unmarshal(out, &r) != nil || json.Unmarshal(out, &fields) != nil || len(fields) != 4 || r.Name != filepath.Base(path) || !strings.HasPrefix(r.Digest, "sha256:") {
			t.Fatal("review report shape invalid", string(out))
		}
		return r
	}
	sha := func(data []byte) string { s := sha256.Sum256(data); return "sha256:" + hex.EncodeToString(s[:]) }
	// 独立规范JSON oracle：普通编码器对 map 键排序，资源路径固定ASCII且原字节来自夹具。
	expectedDigest := func(n, guide string, executable bool) string {
		resources := []map[string]any{{"path": "SKILL.md", "bytes": len(bodyFor(n)), "sha256": sha([]byte(bodyFor(n))), "executable": false}, {"path": "guide.txt", "bytes": len(guide), "sha256": sha([]byte(guide)), "executable": false}, {"path": "scripts/run.sh", "bytes": len(script), "sha256": sha([]byte(script)), "executable": executable}}
		payload, err := json.Marshal(map[string]any{"name": n, "resources": resources})
		if err != nil {
			t.Fatal(err)
		}
		return sha(append([]byte("yifold.skill.reviewed-package.v1\x00"), payload...))
	}
	initial := review(source)
	if initial.Digest != expectedDigest(name, "guide-a\n", true) || initial.Files != 3 || initial.Bytes != int64(len(body)+len(script)+len("guide-a\n")) {
		t.Fatal("independent package digest/size mismatch", initial)
	}
	// 已有空 marker 是管理元数据，删除/恢复不变更候选有效载荷；坏 marker 整包拒。
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if review(source) != initial {
		t.Fatal("empty disabled marker changed payload identity")
	}
	write(marker, "bad", 0600)
	cli(4, "skills", "review-source", source, "--json")
	absent(target)
	write(marker, "", 0700)
	cli(4, "skills", "review-source", source, "--json")
	absent(target)
	write(marker, "", 0600)
	if review(source) != initial {
		t.Fatal("restored empty marker changed review")
	}
	install := func(want int, digest string) []byte {
		t.Helper()
		return cli(want, "skills", "install-reviewed", source, "--workspace", workspace, "--expect-package-digest", digest, "--json")
	}
	// 全部无效输入均在实际CLI退出且不发布；使用合法但错误哈希不是语法失败。
	for _, args := range [][]string{
		{"skills", "review-source", source, "--json", "--json"},
		{"skills", "review-source", source, "--workspace", workspace},
		{"skills", "install-reviewed", source, "--workspace", workspace},
		{"skills", "install-reviewed", source, "--expect-package-digest", initial.Digest},
		{"skills", "install-reviewed", source, "--workspace", workspace, "--expect-package-digest", "bad"},
		{"skills", "install-reviewed", source, "--workspace", workspace, "--expect-package-digest", initial.Digest, "--expect-package-digest", initial.Digest},
		{"skills", "install-reviewed", source, "--workspace", workspace, "--expect-package-digest", initial.Digest, "--scope", "user"},
		{"skills", "install-reviewed", source, "--workspace", workspace, "--expect-package-digest", initial.Digest, "--audit"},
	} {
		cli(2, args...)
		absent(target)
	}
	install(4, "sha256:"+strings.Repeat("a", 64))
	absent(target)
	write(filepath.Join(source, "guide.txt"), "guide-b\n", 0600)
	changed := review(source)
	if changed.Bytes != initial.Bytes || changed.Digest == initial.Digest || changed.Digest != expectedDigest(name, "guide-b\n", true) {
		t.Fatal("same-size body drift not bound")
	}
	install(4, initial.Digest)
	absent(target)
	write(filepath.Join(source, "guide.txt"), "guide-a\n", 0600)
	if err := os.Chmod(filepath.Join(source, "scripts/run.sh"), 0600); err != nil {
		t.Fatal(err)
	}
	nonexec := review(source)
	if nonexec.Bytes != initial.Bytes || nonexec.Digest == initial.Digest || nonexec.Digest != expectedDigest(name, "guide-a\n", false) {
		t.Fatal("executable-only drift not bound")
	}
	install(4, initial.Digest)
	absent(target)
	if err := os.Chmod(filepath.Join(source, "scripts/run.sh"), 0700); err != nil {
		t.Fatal(err)
	}
	if review(source) != initial {
		t.Fatal("restored exact reviewed version differs")
	}
	// 低优先级已可用的原同名技能不能被新的禁用安装遮蔽；隔离根仅夹具文件。
	shadowSource := filepath.Join(sourceRoot, shadow)
	shadowLower := filepath.Join(lowerRoot, shadow)
	write(filepath.Join(shadowSource, "SKILL.md"), bodyFor(shadow)+"new candidate\n", 0600)
	write(filepath.Join(shadowLower, "SKILL.md"), bodyFor(shadow)+"original lower\n", 0600)
	shadowReport := review(shadowSource)
	cli(4, "skills", "install-reviewed", shadowSource, "--workspace", workspace, "--expect-package-digest", shadowReport.Digest, "--json")
	absent(filepath.Join(workspace, ".agent", "skills", shadow))
	if raw(filepath.Join(shadowLower, "SKILL.md")) != bodyFor(shadow)+"original lower\n" {
		t.Fatal("lower root overwritten")
	}
	// 现配置必须显式启用；失败不改候选或目标。
	write(configPath, strings.Replace(configBody, "enabled: true", "enabled: false", 1), 0600)
	install(4, initial.Digest)
	absent(target)
	write(configPath, configBody, 0600)
	// 真实原子发布成功及原冷读报告；目录和文件内容/执行位逐一核验。
	out := install(0, initial.Digest)
	var receipt struct {
		report
		Action   string `json:"action"`
		Scope    string `json:"scope"`
		Disabled bool   `json:"disabled"`
		Success  bool   `json:"success"`
	}
	var receiptFields map[string]json.RawMessage
	if json.Unmarshal(out, &receipt) != nil || json.Unmarshal(out, &receiptFields) != nil || len(receiptFields) != 8 || receipt.report != initial || receipt.Action != "install-reviewed" || receipt.Scope != "workspace" || !receipt.Disabled || !receipt.Success {
		t.Fatal("publication receipt invalid", string(out))
	}
	if review(target) != initial {
		t.Fatal("installed cold review differs from exact source")
	}
	for path, want := range map[string]string{"SKILL.md": body, "guide.txt": "guide-a\n", "scripts/run.sh": script, ".yifold-disabled": ""} {
		if raw(filepath.Join(source, path)) != want || raw(filepath.Join(target, path)) != want {
			t.Fatal("original/installed byte mismatch", path)
		}
		mode := os.FileMode(0600)
		if path == "scripts/run.sh" {
			mode = 0700
		}
		if modeOf(filepath.Join(target, path)) != mode {
			t.Fatal("installed permission mismatch", path)
		}
	}
	install(4, initial.Digest)
	if review(target) != initial {
		t.Fatal("duplicate changed installed version")
	}
	// 真实 list 与实际 runtime skill tool：即使明确 $name 仍禁用。低优先级原技能仍可调用。
	listing := cli(0, "skills", "list", "--workspace", workspace, "--json")
	var listed []skills.SkillEntry
	for _, line := range bytes.Split(bytes.TrimSpace(listing), []byte{'\n'}) {
		var e skills.SkillEntry
		if json.Unmarshal(line, &e) != nil {
			t.Fatal("list invalid NDJSON", string(listing))
		}
		listed = append(listed, e)
	}
	if len(listed) != 2 {
		t.Fatal("unexpected catalog entries", listed)
	}
	byName := map[string]skills.SkillEntry{}
	for _, e := range listed {
		byName[e.Name] = e
	}
	if e := byName[name]; e.Scope != "workspace" || !e.Disabled || !e.ManualOnly || e.SHA256 != sha([]byte(body)) {
		t.Fatal("published disabled entry not reported", e)
	}
	if e := byName[shadow]; e.Scope != "user" || e.Disabled || e.SHA256 != sha([]byte(bodyFor(shadow)+"original lower\n")) {
		t.Fatal("original lower unchanged entry missing", e)
	}
	catalog, err := (app.Service{}).Skills(workspace, false)
	if err != nil || !bytes.Equal(encode(catalog.Entries()), encode(listed)) {
		t.Fatal("CLI/runtime catalog divergence", err)
	}
	if _, err := catalog.Load(name); err == nil {
		t.Fatal("disabled catalog loaded")
	}
	tool := &skills.Skill{Catalog: catalog}
	tool.PrepareTask("$" + name + " explicit selection must remain disabled")
	if strings.Contains(tool.Spec().Description, "\"name\":\""+name+"\"") {
		t.Fatal("disabled skill visible to model")
	}
	if result := tool.Execute(t.Context(), encode(map[string]string{"name": name})); result.OK || result.Code != skills.CodeSkillUnavailable {
		t.Fatal("explicit disabled tool unexpectedly loaded", result.Code)
	}
	tool.PrepareTask("$" + shadow + " verify original")
	if result := tool.Execute(t.Context(), encode(map[string]string{"name": shadow})); !result.OK {
		t.Fatal("same-name rejection broke lower original", result.Code)
	}
	// 旧普通安装路径仍为 active，原重复错误不覆盖；它不是新 reviewed install。
	legacySource := filepath.Join(sourceRoot, legacy)
	write(filepath.Join(legacySource, "SKILL.md"), bodyFor(legacy), 0600)
	cli(0, "skills", "install", legacySource, "--workspace", workspace, "--scope", "workspace", "--json")
	legacyTarget := filepath.Join(workspace, ".agent", "skills", legacy)
	absent(filepath.Join(legacyTarget, ".yifold-disabled"))
	cli(4, "skills", "install", legacySource, "--workspace", workspace, "--scope", "workspace", "--json")
	catalog, err = (app.Service{}).Skills(workspace, false)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := catalog.Load(legacy); err != nil || c.SHA256 != sha([]byte(bodyFor(legacy))) {
		t.Fatal("legacy active install regressed", err)
	}
	if raw(configPath) != configBody || raw(filepath.Join(legacyTarget, "SKILL.md")) != bodyFor(legacy) || review(target) != initial {
		t.Fatal("management changed original configuration or prior package")
	}
	for _, p := range []string{workspace, source, target, filepath.Join(source, "scripts"), filepath.Join(target, "scripts"), home} {
		absent(filepath.Join(p, "executed-marker"))
	}
	t.Logf("actual CLI processes=%d; exact payload files=%d bytes=%d digest=%s, same-size drift and executable-only drift rejected, source marker strict, disabled cold identity equal; explicit load denied, lower original and legacy active unaffected, no model or bundled execution", calls, initial.Files, initial.Bytes, initial.Digest)
}
