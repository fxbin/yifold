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

func TestReviewFailedSkillReuseCLIContract(t *testing.T) {
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	ws, state, home := physical(), physical(), physical()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	d := "sha256:" + strings.Repeat("a", 64)
	args := []string{"fixture", "--workspace", ws, "--state-dir", state, "--expect-workspace-hash", d, "--expect-package-digest", d, "--task-id", domain.NewID("task"), "--task-revision", "3", "--criterion-id", "check", "--json"}
	providers := 0
	run := func(ctx context.Context, want int, a []string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		c := Command{Stdout: &stdout, Stderr: &stderr, Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
			providers++
			return nil, errors.New("unexpected provider")
		}}}
		if code := c.reviewFailedSkillReuse(ctx, a); code != want || stdout.Len() != 0 || strings.Contains(stderr.String(), ws) || strings.Contains(stderr.String(), state) || strings.Contains(stderr.String(), home) {
			t.Fatalf("wrong exit/output: %d/%q/%q", code, stdout.String(), stderr.String())
		}
	}
	run(context.Background(), ExitFailed, args)
	for _, suffix := range [][]string{{"--config", "/forbidden"}, {"--json"}, {"--task-revision", "3"}, {"--run-id", "other"}, {"--result-ref", "other"}} {
		run(context.Background(), ExitUsage, append(append([]string{}, args...), suffix...))
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	run(canceled, ExitCancelled, args)
	var stdout, stderr bytes.Buffer
	c := Command{Stdout: &stdout, Stderr: &stderr}
	if code := c.reviewFailedSkillReuse(context.Background(), []string{"--help"}); code != ExitOK || !strings.Contains(stdout.String(), "review-failed-reuse") || strings.Contains(stdout.String(), "review-accepted-reuse") || strings.Contains(stdout.String(), "--config") || stderr.Len() != 0 {
		t.Fatal("wrong help")
	}
	for _, p := range []string{state, home, ws} {
		if files, e := os.ReadDir(p); e != nil || len(files) != 0 {
			t.Fatal("read-only failure created files", p, e)
		}
	}
	if providers != 0 {
		t.Fatal("provider constructed for historical failure")
	}
}
