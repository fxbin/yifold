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
	"github.com/fxbin/yifold/internal/ports"
)

func TestPreparedSkillOptionCLIExact(t *testing.T) {
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	ws, state, source, home := physical(), physical(), physical(), physical()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	digest := "sha256:" + strings.Repeat("a", 64)
	args := []string{"task_2_ABCDEFGHIJKLMNOPQRSTUV", "--prepared-revision", "2", "--workflow-id", "wf_reviewed_limit_" + strings.Repeat("b", 64), "--definition-revision", "1", "--workspace", ws, "--state-dir", state, "--expect-workspace-hash", digest, "--source-state-dir", source, "--source-task-id", "task_1_ABCDEFGHIJKLMNOPQRSTUV", "--source-task-revision", "4", "--source-criterion-id", "check", "--json"}
	if p, ok := parsePreparedSkillOptionCLIArgs(args); !ok || p.q.TaskID == p.q.SourceTaskID || !p.json {
		t.Fatal("exact args rejected")
	}
	providers := 0
	invoke := func(ctx context.Context, want int, a []string) {
		t.Helper()
		var out, errout bytes.Buffer
		c := Command{Stdout: &out, Stderr: &errout, Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
			providers++
			return nil, errors.New("unexpected provider")
		}}}
		if got := c.reviewPreparedSkillOption(ctx, a); got != want || out.Len() != 0 || strings.Contains(errout.String(), ws) || strings.Contains(errout.String(), state) || strings.Contains(errout.String(), source) || strings.Contains(errout.String(), home) {
			t.Fatalf("wrong exit/output %d / %q / %q", got, out.String(), errout.String())
		}
	}
	invoke(context.Background(), ExitFailed, args)
	for _, suffix := range [][]string{{"--skill", "fixture"}, {"--expect-package-digest", digest}, {"--expect-review-digest", digest}, {"--source-state-dir", source}, {"--source-task-id", "task_1_ABCDEFGHIJKLMNOPQRSTUV"}, {"--json"}, {"--allow-model-send"}, {"--run-id", "other"}, {"--config", "relative"}} {
		invoke(context.Background(), ExitUsage, append(append([]string{}, args...), suffix...))
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	invoke(canceled, ExitCancelled, args)
	var stdout, stderr bytes.Buffer
	command := Command{Stdout: &stdout, Stderr: &stderr}
	if code := command.reviewPreparedSkillOption(context.Background(), []string{"--help"}); code != ExitOK || !strings.Contains(stdout.String(), "review-prepared-skill-option") || strings.Contains(stdout.String(), "--expect-review-digest") || stderr.Len() != 0 {
		t.Fatal("help wrong")
	}
	if providers != 0 {
		t.Fatal("read-only option constructed provider")
	}
	for _, p := range []string{ws, state, source, home} {
		if files, e := os.ReadDir(p); e != nil || len(files) != 0 {
			t.Fatal("option failure created files", e)
		}
	}
}
