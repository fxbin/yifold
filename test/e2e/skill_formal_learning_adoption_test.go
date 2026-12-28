//go:build e2e && (darwin || linux)

// [INPUT]: 正式任务已经独立复验的候选原字节、其本地 Git 候选提交及隔离工作区。
// [OUTPUT]: 使用真实 CLI 分步确认停用安装、原包状态、明确启用；变更漂移不得沿用原摘要。
// [POS]: 测试操作者明确作出采用选择，不宣称任务验收会自动授权技能安装、启用或执行。
package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/contract"
)

// adoptFormalLearningCandidate 只处理已由调用者核对的合成候选；独立后续 Run 由主验收测试启动。
func adoptFormalLearningCandidate(t *testing.T, binary, workspace, expectedRaw string, fixture formalAcceptedInstallFixture) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		t.Fatal("isolated home unavailable")
	}
	sourceFile := filepath.Join(workspace, learnSkillRelative)
	source := filepath.Dir(sourceFile)
	target := filepath.Join(workspace, ".agent", "skills", learnSkillName)
	targetFile := filepath.Join(target, "SKILL.md")
	marker := filepath.Join(target, ".yifold-disabled")
	expected := []byte(expectedRaw)
	sha := func(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

	read := func(path string) []byte {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal("read synthetic file", err)
		}
		return raw
	}
	info := func(path string) os.FileInfo {
		t.Helper()
		v, err := os.Lstat(path)
		if err != nil {
			t.Fatal("inspect synthetic file", err)
		}
		return v
	}
	absent := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("unexpected registration or marker", path, err)
		}
	}
	origMode := info(sourceFile).Mode()
	if !origMode.IsRegular() || origMode.Perm()&0111 != 0 || !bytes.Equal(read(sourceFile), expected) {
		t.Fatal("source candidate differs from accepted original")
	}
	if entries, err := os.ReadDir(source); err != nil || len(entries) != 1 || entries[0].Name() != "SKILL.md" {
		t.Fatal("source package differs from accepted one-file candidate", entries, err)
	}
	absent(target)
	absent(filepath.Join(home, ".yifold", "skills", learnSkillName))
	// 从实际本地提交读出原候选，而不是从准备安装的目录反向构造验收证据。
	gitRead := func(args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/bin/git", append([]string{"--no-lazy-fetch", "--no-replace-objects"}, args...)...)
		cmd.Dir = workspace
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL="}
		out, err := cmd.Output()
		if err != nil {
			t.Fatal("verify local accepted Git blob", err)
		}
		return out
	}
	if got := gitRead("cat-file", "blob", "HEAD:"+learnSkillRelative); !bytes.Equal(got, expected) {
		t.Fatal("accepted local Git blob differs from source candidate")
	}
	tree := string(gitRead("ls-tree", "HEAD", "--", learnSkillRelative))
	if !strings.HasPrefix(tree, "100644 blob ") || !strings.HasSuffix(tree, "\t"+learnSkillRelative+"\n") {
		t.Fatal("accepted Git candidate is not the intended plain file")
	}

	cli := func(want int, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = workspace
		// 不把测试进程或实机的 provider 连接、凭据或代理传给技能管理命令。
		cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_DATA_HOME=" + filepath.Join(home, "data"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		raw, err := cmd.Output()
		got := 0
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatal("skills CLI did not exit", args[1], err)
			}
			got = exit.ExitCode()
		}
		if got != want || (want != 0 && len(bytes.TrimSpace(raw)) != 0) {
			t.Fatalf("skills %s exit=%d want=%d; stderr=%q stdout=%q", args[1], got, want, stderr.String(), string(raw))
		}
		return raw
	}
	type identity struct {
		Name   string `json:"name"`
		Digest string `json:"package_digest"`
		Files  int    `json:"package_files"`
		Bytes  int64  `json:"package_bytes"`
	}
	// 独立规范摘要 oracle：精确资源路径、原字节 SHA、大小和执行位；不调用产品摘要实现。
	packageIdentity := func(raw []byte) identity {
		t.Helper()
		payload, err := json.Marshal(map[string]any{
			"name": learnSkillName,
			"resources": []map[string]any{{
				"path": "SKILL.md", "bytes": len(raw), "sha256": sha(raw), "executable": false,
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return identity{learnSkillName, sha(append([]byte("yifold.skill.reviewed-package.v1\x00"), payload...)), 1, int64(len(raw))}
	}
	original := packageIdentity(expected)
	review := func(path string, want identity) {
		t.Helper()
		out := cli(0, "skills", "review-source", path, "--json")
		var got identity
		var fields map[string]json.RawMessage
		if json.Unmarshal(out, &got) != nil || json.Unmarshal(out, &fields) != nil || len(fields) != 4 ||
			got != want || !contract.ValidEvidenceDigest(got.Digest) {
			t.Fatal("review does not identify exact accepted package", got, want)
		}
	}
	status := func(disabled bool, want identity) {
		t.Helper()
		out := cli(0, "skills", "status-reviewed", learnSkillName, "--workspace", workspace, "--json")
		var row struct {
			identity
			Action   string `json:"action"`
			Scope    string `json:"scope"`
			Status   string `json:"status"`
			Disabled *bool  `json:"disabled"`
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(out, &row) != nil || json.Unmarshal(out, &fields) != nil || len(fields) != 8 ||
			row.identity != want || row.Action != "status-reviewed" || row.Scope != "workspace" ||
			row.Status != "found" || row.Disabled == nil || *row.Disabled != disabled {
			t.Fatal("cold status differs from exact original", string(out))
		}
	}
	mutationReceipt := func(out []byte, action string, disabled bool) {
		t.Helper()
		var row struct {
			identity
			Action   string `json:"action"`
			Scope    string `json:"scope"`
			Disabled *bool  `json:"disabled"`
			Success  *bool  `json:"success"`
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(out, &row) != nil || json.Unmarshal(out, &fields) != nil || len(fields) != 8 ||
			row.identity != original || row.Action != action || row.Scope != "workspace" ||
			row.Disabled == nil || *row.Disabled != disabled || row.Success == nil || !*row.Success {
			t.Fatal("operator mutation receipt differs from reviewed original", string(out))
		}
	}
	install := func(want int) []byte {
		t.Helper()
		return cli(want, "skills", "install-reviewed", source, "--workspace", workspace, "--expect-package-digest", original.Digest, "--json")
	}
	enable := func(want int) []byte {
		t.Helper()
		return cli(want, "skills", "enable-reviewed", learnSkillName, "--workspace", workspace, "--expect-package-digest", original.Digest, "--json")
	}
	catalog := func() *skills.SkillCatalog {
		t.Helper()
		c, err := (app.Service{}).Skills(workspace, false)
		if err != nil {
			t.Fatal("read isolated native registry", err)
		}
		return c
	}
	// 此夹具在原 Task 验收前无任何注册技能；只审阅不会使候选出现。
	if len(catalog().Entries()) != 0 {
		t.Fatal("candidate already registered before operator decision")
	}
	review(source, original)
	cli(4, "skills", "status-reviewed", learnSkillName, "--workspace", workspace, "--json")
	if len(catalog().Entries()) != 0 {
		t.Fatal("review unexpectedly registered candidate")
	}

	acceptedInstall, assertAcceptedInstall := acceptedCandidateInstallCLI(t, cli, workspace, fixture)
	absent(target)
	// 同长度且仍格式有效的正文改动：Task 验收过的原摘要不可给漂移包授权。
	drift := bytes.Replace(expected, []byte("Canonical lines"), []byte("Canonical Lines"), 1)
	if bytes.Equal(drift, expected) || len(drift) != len(expected) || packageIdentity(drift) == original {
		t.Fatal("drift fixture did not change only candidate bytes")
	}
	writeExisting := func(path string, raw []byte, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, raw, mode.Perm()); err != nil || info(path).Mode() != mode || !bytes.Equal(read(path), raw) {
			t.Fatal("rewrite exact isolated fixture", err)
		}
	}
	writeExisting(sourceFile, drift, origMode)
	review(source, packageIdentity(drift))
	install(4)
	acceptedInstall(4, fixture.SourceProof, original.Digest)
	absent(target)
	if len(catalog().Entries()) != 0 {
		t.Fatal("drifted source was registered")
	}
	writeExisting(sourceFile, expected, origMode)
	review(source, original)

	// 测试操作者在原验收之后，另外明确采用原包，仅安装为停用。
	assertAcceptedInstall(acceptedInstall(0, fixture.SourceProof, original.Digest))
	status(true, original)
	targetMode := info(targetFile).Mode()
	if targetMode.Perm() != 0600 || !bytes.Equal(read(targetFile), expected) || sha(read(targetFile)) != sha(expected) {
		t.Fatal("published candidate differs from original exact non-executable payload")
	}
	markerInfo := info(marker)
	if !markerInfo.Mode().IsRegular() || markerInfo.Mode().Perm() != 0600 || markerInfo.Size() != 0 {
		t.Fatal("installation did not publish private disabled marker")
	}
	c := catalog()
	entries := c.Entries()
	if len(entries) != 1 || entries[0].Name != learnSkillName || entries[0].Scope != "workspace" ||
		!entries[0].Disabled || !entries[0].ManualOnly || !entries[0].UserInvocable || entries[0].SHA256 != sha(expected) {
		t.Fatal("disabled catalog not bound to accepted original", entries)
	}
	tool := &skills.Skill{Catalog: c}
	tool.PrepareSkills("$" + learnSkillName + " 明确请求")
	args, err := json.Marshal(map[string]string{"name": learnSkillName})
	if err != nil {
		t.Fatal(err)
	}
	if got := tool.Execute(t.Context(), args); got.OK || got.Code != skills.CodeSkillUnavailable || strings.Contains(tool.Spec().Description, learnSkillName) {
		t.Fatal("explicit invocation unexpectedly bypassed disabled state")
	}

	// 目标漂移时，原确认摘要同样不能解除原停用标记。
	writeExisting(targetFile, drift, targetMode)
	status(true, packageIdentity(drift))
	enable(4)
	if markerAgain := info(marker); !os.SameFile(markerInfo, markerAgain) || markerAgain.Size() != 0 {
		t.Fatal("refused enable removed or replaced original disabled marker")
	}
	writeExisting(targetFile, expected, targetMode)
	status(true, original)
	// 另一次明确操作者决定才启用；该动作不运行技能。
	mutationReceipt(enable(0), "enable-reviewed", false)
	status(false, original)
	absent(marker)
	absent(filepath.Join(home, ".yifold", "skills", learnSkillName))
	if !bytes.Equal(read(targetFile), expected) || info(targetFile).Mode() != targetMode ||
		!bytes.Equal(read(sourceFile), expected) || info(sourceFile).Mode() != origMode ||
		!bytes.Equal(gitRead("cat-file", "blob", "HEAD:"+learnSkillRelative), expected) {
		t.Fatal("adoption changed accepted payload or its original bytes")
	}
	// 启用并不把人工调用技能变成模型主动发现的能力。
	c = catalog()
	entries = c.Entries()
	if len(entries) != 1 || entries[0].Disabled || entries[0].Name != learnSkillName || entries[0].Scope != "workspace" ||
		!entries[0].ManualOnly || !entries[0].UserInvocable || entries[0].SHA256 != sha(expected) {
		t.Fatal("enabled catalog differs from original candidate")
	}
	tool = &skills.Skill{Catalog: c}
	tool.PrepareSkills("仅引用说明 $" + learnSkillName)
	if got := tool.Execute(t.Context(), args); got.OK || got.Code != skills.CodeSkillUnavailable || strings.Contains(tool.Spec().Description, learnSkillName) {
		t.Fatal("enabled manual-only skill became available from a later citation")
	}

	t.Logf("formal candidate adoption: original=%s payload=%s source=workspace exact disabled install and explicit enable; source/installed drift refused; no model dispatch by management", original.Digest, sha(expected))
	return original.Digest
}
