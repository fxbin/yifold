package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestReviewAcceptedSkillTransferCLIContract(t *testing.T) {
	home, source, ss, target, ts := reviewedSkillCLITemp(t), reviewedSkillCLITemp(t), reviewedSkillCLITemp(t), reviewedSkillCLITemp(t), reviewedSkillCLITemp(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("AGENT_BASE_URL", "invalid-current-provider")
	for _, w := range []string{source, target} {
		cfg := filepath.Join(w, ".agent", "config.yaml")
		if e := os.MkdirAll(filepath.Dir(cfg), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(cfg, []byte("invalid_current_config: [\n"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	calls := 0
	run := func(ctx context.Context, want int, argv ...string) {
		t.Helper()
		var out, stderr bytes.Buffer
		c := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, errors.New("unexpected provider") }}, Stdout: &out, Stderr: &stderr}
		got := c.Run(ctx, append([]string{"skills", "review-accepted-transfer"}, argv...))
		if got != want || want != ExitOK && out.Len() != 0 || want == ExitOK && (!strings.Contains(out.String(), "--source-workspace") || !strings.Contains(out.String(), "--target-criterion-id") || stderr.Len() != 0) {
			t.Fatalf("exit=%d want=%d out=%q stderr=%q", got, want, out.String(), stderr.String())
		}
		for _, private := range []string{source, ss, target, ts, "invalid_current_config"} {
			if strings.Contains(out.String(), private) || strings.Contains(stderr.String(), private) {
				t.Fatal("raw data in output")
			}
		}
	}
	args := []string{"fixture-method", "--expect-package-digest", "sha256:" + strings.Repeat("c", 64), "--source-workspace", source, "--source-state-dir", ss, "--source-workspace-hash", "sha256:" + strings.Repeat("a", 64), "--source-task-id", domain.NewID("task"), "--source-task-revision", "4", "--source-criterion-id", "author-check", "--target-workspace", target, "--target-state-dir", ts, "--target-workspace-hash", "sha256:" + strings.Repeat("b", 64), "--target-task-id", domain.NewID("task"), "--target-task-revision", "4", "--target-criterion-id", "target-check", "--json"}
	run(context.Background(), ExitOK, "--help")
	run(context.Background(), ExitFailed, args...)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	run(ctx, ExitCancelled, args...)
	set := func(flag, value string) []string {
		a := append([]string(nil), args...)
		for i, x := range a {
			if x == flag {
				a[i+1] = value
				return a
			}
		}
		t.Fatal("unknown flag")
		return nil
	}
	for _, pair := range [][2]string{{"--source-workspace", "."}, {"--target-state-dir", ts + "/.."}, {"--source-task-revision", "04"}, {"--target-task-revision", "9007199254740992"}, {"--target-criterion-id", "../check"}, {"--source-workspace-hash", "sha256:" + strings.Repeat("b", 64)}, {"--expect-package-digest", "sha256:" + strings.Repeat("0", 64)}, {"--source-task-id", "task_bad"}} {
		run(context.Background(), ExitUsage, set(pair[0], pair[1])...)
	}
	for _, tail := range [][]string{{"--source-workspace", source}, {"--config", "not-allowed"}, {"--run-id", "not-allowed"}, {"--package-bytes", "100"}, {"--json"}, {"another-name"}} {
		run(context.Background(), ExitUsage, append(append([]string(nil), args...), tail...)...)
	}
	if calls != 0 {
		t.Fatal("provider invoked")
	}
	for _, d := range []string{ss, ts} {
		if b, e := os.ReadDir(d); e != nil || len(b) != 0 {
			t.Fatal("empty historical state mutated", e)
		}
	}
}
