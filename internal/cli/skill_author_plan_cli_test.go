package cli

import (
	"bytes"
	"context"
	"errors"
	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReviewedSkillAuthorPlanCLIContract(t *testing.T) {
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	ws, source, state := physical(), physical(), physical()
	cfg := filepath.Join(ws, "config.yaml")
	if e := os.WriteFile(cfg, []byte("invalid_config: [\n"), 0600); e != nil {
		t.Fatal(e)
	}
	calls := 0
	run := func(ctx context.Context, action string, args ...string) (int, string, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		c := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, errors.New("unexpected provider") }}, Stdout: &out, Stderr: &errOut}
		code := c.Run(ctx, append([]string{"skills", action}, args...))
		return code, out.String(), errOut.String()
	}
	id := string(domain.NewRunID())
	dig := "sha256:" + strings.Repeat("a", 64)
	cold := []string{id, "--workspace", ws, "--source-state-dir", source, "--state-dir", state, "--config", cfg, "--expect-review-digest", dig, "--command-digest", dig, "--accepted-at", time.Now().UTC().Format(time.RFC3339Nano), "--reason", "explicit original author review", "--json", "--expect-plan-digest", dig}
	common := append([]string{}, cold[:len(cold)-2]...)
	common = append(common, "--expect-workspace-hash", dig, "--candidate-name", "fixture-name", "--check-id", "check", "--max-model-requests", "4")
	for _, a := range []string{"review-author-plan", "prepare-reviewed-author-plan", "read-author-plan"} {
		code, out, errOut := run(context.Background(), a, "--help")
		if code != ExitOK || errOut != "" || !strings.Contains(out, "--expect-review-digest") {
			t.Fatal("missing exact help", a)
		}
	}
	assert := func(want int, a string, args []string) {
		t.Helper()
		code, out, errOut := run(context.Background(), a, args...)
		if code != want || out != "" || strings.Contains(errOut, ws) || strings.Contains(errOut, state) || strings.Contains(errOut, source) {
			t.Fatalf("bad exit=%d want=%d stdout=%q stderr=%q", code, want, out, errOut)
		}
	}
	assert(ExitFailed, "review-author-plan", common)
	assert(ExitFailed, "read-author-plan", cold)
	assert(ExitUsage, "prepare-reviewed-author-plan", common)
	assert(ExitFailed, "prepare-reviewed-author-plan", append(append([]string{}, common...), "--expect-plan-review-digest", dig))
	for _, x := range [][]string{{"--max-model-requests", "5"}, {"--candidate-name", "fixture-name"}, {"--json"}, {"--reason", "twice"}, {"--unknown", "x"}} {
		assert(ExitUsage, "read-author-plan", append(append([]string{}, cold...), x...))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code, out, _ := run(ctx, "read-author-plan", cold...)
	if code != ExitCancelled || out != "" {
		t.Fatal("cancelled plan read misclassified")
	}
	if calls != 0 {
		t.Fatal("review/prepare contract called provider")
	}
	if entries, e := os.ReadDir(state); e != nil || len(entries) != 0 {
		t.Fatal("invalid author-plan contract created state", e)
	}
}
