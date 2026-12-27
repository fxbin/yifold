package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

func reviewedSkillCLITemp(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// 测试只走 CLI 参数、来源检查及错误边界；成功发布和技能装配由独立 E2E 验证。
func TestReviewedSkillCLIContract(t *testing.T) {
	home := reviewedSkillCLITemp(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	workspace := reviewedSkillCLITemp(t)
	source := filepath.Join(reviewedSkillCLITemp(t), "candidate-query")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	raw := []byte("---\nname: candidate-query\ndescription: synthetic candidate\n---\nBODY_NOT_IN_RECEIPT\n")
	if err := os.WriteFile(filepath.Join(source, "SKILL.md"), raw, 0600); err != nil {
		t.Fatal(err)
	}

	run := func(ctx context.Context, args ...string) (int, string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := Run(ctx, append([]string{"skills"}, args...), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	code, stdout, stderr := run(context.Background(), "review-source", source, "--json")
	if code != ExitOK || stderr != "" {
		t.Fatalf("source review: exit=%d stderr=%q", code, stderr)
	}
	var review map[string]any
	if err := json.Unmarshal([]byte(stdout), &review); err != nil {
		t.Fatal(err)
	}
	digest, ok := review["package_digest"].(string)
	want := map[string]any{"name": "candidate-query", "package_digest": digest, "package_files": float64(1), "package_bytes": float64(len(raw))}
	if !ok || !contract.ValidEvidenceDigest(digest) || !reflect.DeepEqual(review, want) || strings.Count(stdout, "\n") != 1 ||
		strings.Contains(stdout, source) || strings.Contains(stdout, "BODY_NOT_IN_RECEIPT") {
		t.Fatalf("unexpected private or imprecise review receipt: %q", stdout)
	}

	install := []string{"install-reviewed", source, "--workspace", workspace, "--expect-package-digest", digest, "--json"}
	cases := []struct {
		name string
		args []string
		code int
	}{
		{"review rejects extra target", []string{"review-source", source, "--workspace", workspace}, ExitUsage},
		{"review rejects repeated json", []string{"review-source", source, "--json", "--json"}, ExitUsage},
		{"review rejects relative source", []string{"review-source", "candidate-query"}, ExitUsage},
		{"review rejects additional positional", []string{"review-source", source, workspace}, ExitUsage},
		{"review source unavailable", []string{"review-source", filepath.Join(source, "NOT_PRESENT"), "--json"}, ExitFailed},
		{"install missing workspace", []string{"install-reviewed", source, "--expect-package-digest", digest}, ExitUsage},
		{"install missing proof", []string{"install-reviewed", source, "--workspace", workspace}, ExitUsage},
		{"install malformed proof", []string{"install-reviewed", source, "--workspace", workspace, "--expect-package-digest", "BODY_NOT_IN_RECEIPT"}, ExitUsage},
		{"install zero proof", []string{"install-reviewed", source, "--workspace", workspace, "--expect-package-digest", "sha256:" + strings.Repeat("0", 64)}, ExitUsage},
		{"install repeated proof", append(append([]string{}, install...), "--expect-package-digest", digest), ExitUsage},
		{"install repeated workspace", append(append([]string{}, install...), "--workspace", workspace), ExitUsage},
		{"install repeated json", append(append([]string{}, install...), "--json"), ExitUsage},
		{"install explicit boolean value", append(append([]string{}, install...), "--json=false"), ExitUsage},
		{"install scope rejected", append(append([]string{}, install...), "--scope", "user"), ExitUsage},
		{"install audit rejected", append(append([]string{}, install...), "--audit"), ExitUsage},
		{"install shared rejected", append(append([]string{}, install...), "--shared"), ExitUsage},
		{"install config override rejected", append(append([]string{}, install...), "--config", "BODY_NOT_IN_RECEIPT"), ExitUsage},
		{"install state override rejected", append(append([]string{}, install...), "--state-dir", "BODY_NOT_IN_RECEIPT"), ExitUsage},
		{"install unknown secret option rejected", append(append([]string{}, install...), "--BODY_NOT_IN_RECEIPT"), ExitUsage},
		{"install missing target", []string{"install-reviewed", source, "--workspace", filepath.Join(workspace, "NOT_PRESENT"), "--expect-package-digest", digest}, ExitFailed},
		{"install target not explicitly enabled", install, ExitFailed},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			code, stdout, stderr := run(context.Background(), test.args...)
			if code != test.code || stdout != "" || stderr == "" {
				t.Fatalf("expected exit %d without success receipt: exit=%d stdout=%q stderr=%q", test.code, code, stdout, stderr)
			}
			if strings.Contains(stderr, source) || strings.Contains(stderr, workspace) || strings.Contains(stderr, "BODY_NOT_IN_RECEIPT") || strings.Contains(stderr, digest) {
				t.Fatalf("error leaked untrusted input: %q", stderr)
			}
		})
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, args := range [][]string{{"review-source", source, "--json"}, install} {
		if code, stdout, _ := run(cancelled, args...); code != ExitCancelled || stdout != "" {
			t.Fatalf("cancelled command emitted result: exit=%d stdout=%q", code, stdout)
		}
	}
	if entries, err := os.ReadDir(workspace); err != nil || len(entries) != 0 {
		t.Fatalf("refused commands modified workspace: %v %v", entries, err)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("refused commands modified HOME: %v %v", entries, err)
	}
	if current, err := os.ReadFile(filepath.Join(source, "SKILL.md")); err != nil || !bytes.Equal(current, raw) {
		t.Fatalf("source changed: %v", err)
	}
}
