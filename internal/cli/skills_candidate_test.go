package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// CLI 真实入口；只使用隔离合成资料，缺失原验收不得伪造 source proof。
func TestCandidateSkillCLIContract(t *testing.T) {
	home, workspace, state := reviewedSkillCLITemp(t), reviewedSkillCLITemp(t), reviewedSkillCLITemp(t)
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": ""} {
		t.Setenv(k, v)
	}
	name := "fixture-candidate"
	source := filepath.Join(workspace, "candidate-skill", name)
	if e := os.MkdirAll(source, 0700); e != nil {
		t.Fatal(e)
	}
	raw := []byte("---\nname: fixture-candidate\ndescription: synthetic candidate\ndisable-model-invocation: true\nuser-invocable: true\n---\nPRIVATE_BODY_NOT_IN_RECEIPT\n")
	sourceFile := filepath.Join(source, "SKILL.md")
	if e := os.WriteFile(sourceFile, raw, 0600); e != nil {
		t.Fatal(e)
	}
	cfg := filepath.Join(workspace, ".agent", "config.yaml")
	if e := os.MkdirAll(filepath.Dir(cfg), 0700); e != nil {
		t.Fatal(e)
	}
	conf := []byte("version: 2\nprovider:\n  id: custom\n  admission: optional\n  base_url: https://fixture.example.invalid/v1\n  model: fixture-model\n  api_key_env: FIXTURE_NOT_SET\nskills:\n  enabled: true\n")
	if e := os.WriteFile(cfg, conf, 0600); e != nil {
		t.Fatal(e)
	}
	providerCalls := 0
	run := func(ctx context.Context, args ...string) (int, string, string) {
		t.Helper()
		var out, errout bytes.Buffer
		// No provider factory or external credential; CLI only loads immutable test config.
		code := (Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
			providerCalls++
			return nil, errors.New("unexpected model dispatch")
		}}, Stdout: &out, Stderr: &errout}).Run(ctx, append([]string{"skills"}, args...))
		return code, out.String(), errout.String()
	}
	review := []string{"review-candidate", name, "--workspace", workspace, "--json"}
	code, stdout, stderr := run(context.Background(), review...)
	if code != ExitOK || stderr != "" {
		t.Fatalf("candidate review: exit=%d stderr=%q", code, stderr)
	}
	var actual app.WorkspaceSkillCandidateReview
	var fields map[string]any
	if json.Unmarshal([]byte(stdout), &actual) != nil || json.Unmarshal([]byte(stdout), &fields) != nil || len(fields) != 6 ||
		actual.Name != name || actual.WorkspaceHash != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(workspace))) || !actual.ReviewOnly ||
		actual.PackageFiles != 1 || actual.PackageBytes != int64(len(raw)) || !contract.ValidEvidenceDigest(actual.PackageDigest) || strings.Count(stdout, "\n") != 1 ||
		strings.Contains(stdout, workspace) || strings.Contains(stdout, "PRIVATE_BODY_NOT_IN_RECEIPT") {
		t.Fatal("wrong candidate identity", stdout)
	}
	legacyCode, legacyOut, _ := run(context.Background(), "review-source", source, "--json")
	var original reviewedSkillCLIReport
	if legacyCode != ExitOK || json.Unmarshal([]byte(legacyOut), &original) != nil || original.PackageDigest != actual.PackageDigest {
		t.Fatal("fixed preview/CAS identity differs old reviewed source")
	}
	proof := []string{"--expect-workspace-hash", actual.WorkspaceHash, "--expect-package-digest", actual.PackageDigest, "--package-files", "1", "--package-bytes", strconv.Itoa(len(raw))}
	sourceReview := append(append([]string{"review-candidate-source", name, "--workspace", workspace}, proof...),
		"--state-dir", state, "--source-task-id", "task_1_"+strings.Repeat("a", 22), "--source-task-revision", "1", "--source-criterion-id", "criterion", "--json")
	disable := append(append([]string{"disable-reviewed", name, "--workspace", workspace}, proof...), "--json")
	plus := func(a []string, b ...string) []string { return append(append([]string{}, a...), b...) }
	replace := func(a []string, key, value string) []string {
		v := append([]string{}, a...)
		for i := range v {
			if v[i] == key && i+1 < len(v) {
				v[i+1] = value
				return v
			}
		}
		t.Fatal("missing fixture flag")
		return nil
	}
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"missing current workspace", []string{"review-candidate", name}, ExitUsage},
		{"candidate name path", []string{"review-candidate", source, "--workspace", workspace}, ExitUsage},
		{"candidate relative workspace", replace(review, "--workspace", "."), ExitUsage},
		{"candidate extra path", plus(review, "--path", source), ExitUsage},
		{"candidate repeat workspace", plus(review, "--workspace", workspace), ExitUsage},
		{"candidate repeat json", plus(review, "--json"), ExitUsage},
		{"candidate user root", plus(review, "--scope", "user"), ExitUsage},
		{"source no original accepted task", sourceReview, ExitFailed},
		{"source wrong state", replace(sourceReview, "--state-dir", "."), ExitUsage},
		{"source wrong task", replace(sourceReview, "--source-task-id", "PRIVATE_BODY_NOT_IN_RECEIPT"), ExitUsage},
		{"source wrong revision", replace(sourceReview, "--source-task-revision", "01"), ExitUsage},
		{"source unsafe revision", replace(sourceReview, "--source-task-revision", "9007199254740992"), ExitUsage},
		{"source invalid criterion", replace(sourceReview, "--source-criterion-id", "two words"), ExitUsage},
		{"source extra run", plus(sourceReview, "--run", "run_1_"+strings.Repeat("a", 22)), ExitUsage},
		{"source count two", replace(sourceReview, "--package-files", "2"), ExitUsage},
		{"source zero bytes", replace(sourceReview, "--package-bytes", "0"), ExitUsage},
		{"source too many bytes", replace(sourceReview, "--package-bytes", "65537"), ExitUsage},
		{"source duplicate proof", plus(sourceReview, "--expect-package-digest", actual.PackageDigest), ExitUsage},
		{"source override config", plus(sourceReview, "--config", cfg), ExitUsage},
		{"disable missing installed original", disable, ExitFailed},
		{"disable relative scope", replace(disable, "--workspace", "."), ExitUsage},
		{"disable zero digest", replace(disable, "--expect-package-digest", "sha256:"+strings.Repeat("0", 64)), ExitUsage},
		{"disable no other state", plus(disable, "--state-dir", state), ExitUsage},
		{"disable duplicate count", plus(disable, "--package-files", "1"), ExitUsage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, err := run(context.Background(), tc.args...)
			if code != tc.want || out != "" || err == "" {
				t.Fatalf("exit=%d want=%d out=%q err=%q", code, tc.want, out, err)
			}
			for _, secret := range []string{workspace, home, state, actual.PackageDigest, "PRIVATE_BODY_NOT_IN_RECEIPT"} {
				if strings.Contains(err, secret) {
					t.Fatal("raw input leaked")
				}
			}
		})
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, args := range [][]string{review, sourceReview, disable} {
		if c, o, _ := run(cancelled, args...); c != ExitCancelled || o != "" {
			t.Fatal("cancelled command success", c, o)
		}
	}
	if b, e := os.ReadFile(sourceFile); e != nil || !bytes.Equal(b, raw) {
		t.Fatal("candidate altered")
	}
	if b, e := os.ReadFile(cfg); e != nil || !bytes.Equal(b, conf) {
		t.Fatal("config altered")
	}
	if _, e := os.Lstat(filepath.Join(workspace, ".agent", "skills")); !os.IsNotExist(e) {
		t.Fatal("review or denied operation auto-installed")
	}
	if entries, e := os.ReadDir(state); e != nil || len(entries) != 0 {
		t.Fatal("source review modified original empty state", entries, e)
	}
	if providerCalls != 0 {
		t.Fatal("read-only/denied CLI constructed provider")
	}
}

func TestCandidateSkillCLIDisableLifecycle(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("reviewed no-replace publication unsupported")
	}
	home, workspace := reviewedSkillCLITemp(t), reviewedSkillCLITemp(t)
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": home, "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": ""} {
		t.Setenv(k, v)
	}
	name := "fixture-withdraw"
	source := filepath.Join(workspace, "candidate-skill", name)
	cfg := filepath.Join(workspace, ".agent", "config.yaml")
	for _, p := range []string{source, filepath.Dir(cfg)} {
		if e := os.MkdirAll(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	raw := []byte("---\nname: fixture-withdraw\ndescription: synthetic candidate\ndisable-model-invocation: true\nuser-invocable: true\n---\nISOLATED_BODY\n")
	if e := os.WriteFile(filepath.Join(source, "SKILL.md"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(cfg, []byte("version: 2\nprovider:\n  id: custom\n  admission: optional\n  base_url: https://fixture.example.invalid/v1\n  model: fixture\nskills:\n  enabled: true\n"), 0600); e != nil {
		t.Fatal(e)
	}
	run := func(want int, args ...string) string {
		t.Helper()
		var out, errout bytes.Buffer
		code := Run(context.Background(), append([]string{"skills"}, args...), &out, &errout)
		if code != want || want != ExitOK && out.Len() != 0 || want == ExitOK && errout.Len() != 0 {
			t.Fatalf("%s exit=%d want=%d out=%q err=%q", args[0], code, want, out.String(), errout.String())
		}
		return out.String()
	}
	var r app.WorkspaceSkillCandidateReview
	if e := json.Unmarshal([]byte(run(ExitOK, "review-candidate", name, "--workspace", workspace, "--json")), &r); e != nil || !r.ReviewOnly {
		t.Fatal(r, e)
	}
	run(ExitOK, "install-reviewed", source, "--workspace", workspace, "--expect-package-digest", r.PackageDigest, "--json")
	run(ExitOK, "enable-reviewed", name, "--workspace", workspace, "--expect-package-digest", r.PackageDigest, "--json")
	target := filepath.Join(workspace, ".agent", "skills", name)
	marker := filepath.Join(target, ".yifold-disabled")
	file := filepath.Join(target, "SKILL.md")
	lock := filepath.Join(filepath.Dir(target), ".yifold-skills.lock")
	read := func(p string) []byte {
		t.Helper()
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	stat := func(p string) os.FileInfo {
		t.Helper()
		i, e := os.Lstat(p)
		if e != nil {
			t.Fatal(e)
		}
		return i
	}
	originalFile, originalLock := stat(file), stat(lock)
	status := func(disabled bool) {
		t.Helper()
		var got struct {
			Disabled      *bool  `json:"disabled"`
			PackageDigest string `json:"package_digest"`
		}
		e := json.Unmarshal([]byte(run(ExitOK, "status-reviewed", name, "--workspace", workspace, "--json")), &got)
		if e != nil || got.Disabled == nil || *got.Disabled != disabled || got.PackageDigest != r.PackageDigest {
			t.Fatal(got, e)
		}
	}
	absent := func() {
		t.Helper()
		if _, e := os.Lstat(marker); !os.IsNotExist(e) {
			t.Fatal("unexpected marker", e)
		}
	}
	status(false)
	absent()
	// 无有效配置、没有模型或技能发现根，仍可撤回精确原包。
	damaged := []byte("INVALID ISOLATED_CONFIG\n")
	if e := os.WriteFile(cfg, damaged, 0600); e != nil {
		t.Fatal(e)
	}
	q := []string{"disable-reviewed", name, "--workspace", workspace, "--expect-workspace-hash", r.WorkspaceHash, "--expect-package-digest", r.PackageDigest,
		"--package-files", strconv.Itoa(r.PackageFiles), "--package-bytes", strconv.FormatInt(r.PackageBytes, 10), "--json"}
	for _, key := range []string{"--expect-workspace-hash", "--expect-package-digest", "--package-files", "--package-bytes"} {
		bad := append([]string{}, q...)
		for i := range bad {
			if bad[i] == key {
				if strings.HasPrefix(key, "--expect") {
					bad[i+1] = "sha256:" + strings.Repeat("f", 64)
				} else {
					bad[i+1] = "2"
				}
				break
			}
		}
		run(ExitFailed, bad...)
		absent()
	}
	if e := os.WriteFile(file, append(append([]byte{}, raw...), byte('x')), 0600); e != nil {
		t.Fatal(e)
	}
	run(ExitFailed, q...)
	absent()
	if e := os.WriteFile(file, raw, 0600); e != nil {
		t.Fatal(e)
	}
	exact := run(ExitOK, q...)
	var got map[string]any
	want := map[string]any{"action": "disable-reviewed", "scope": "workspace", "workspace_hash": r.WorkspaceHash, "name": name,
		"package_digest": r.PackageDigest, "package_files": float64(r.PackageFiles), "package_bytes": float64(r.PackageBytes), "disabled": true, "success": true}
	if json.Unmarshal([]byte(exact), &got) != nil || !reflect.DeepEqual(got, want) || strings.Contains(exact, workspace) || strings.Contains(exact, "ISOLATED_BODY") {
		t.Fatal("wrong exact receipt", exact)
	}
	status(true)
	run(ExitFailed, q...)
	if !bytes.Equal(read(file), raw) || !bytes.Equal(read(cfg), damaged) || !os.SameFile(originalFile, stat(file)) || !os.SameFile(originalLock, stat(lock)) || stat(marker).Size() != 0 {
		t.Fatal("disable modified other files or original locks")
	}
}
