package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestReviewedSkillAuthorTaskCLIContract(t *testing.T) {
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	ws, source, state := physical(), physical(), physical()
	calls := 0
	run := func(ctx context.Context, action string, args ...string) (int, string, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		c := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, errors.New("unexpected") }}, Stdout: &out, Stderr: &errOut}
		code := c.Run(ctx, append([]string{"skills", action}, args...))
		return code, out.String(), errOut.String()
	}
	id := string(domain.NewRunID())
	dig := "sha256:" + strings.Repeat("a", 64)
	args := []string{id, "--workspace", ws, "--source-state-dir", source, "--state-dir", state, "--expect-review-digest", dig, "--command-digest", dig, "--accepted-at", time.Now().UTC().Format(time.RFC3339Nano), "--reason", "explicit isolated test", "--json"}
	for _, action := range []string{"create-reviewed-author-task", "read-reviewed-author-task"} {
		code, out, errOut := run(context.Background(), action, "--help")
		if code != ExitOK || errOut != "" || !strings.Contains(out, "--expect-review-digest") {
			t.Fatal("missing exact help")
		}
	}
	assert := func(want int, action string, a []string) {
		t.Helper()
		code, out, errOut := run(context.Background(), action, a...)
		if code != want || out != "" || strings.Contains(errOut, ws) || strings.Contains(errOut, state) || strings.Contains(errOut, source) {
			t.Fatalf("bad CLI exit=%d want=%d stdout=%q stderr=%q", code, want, out, errOut)
		}
	}
	assert(ExitFailed, "read-reviewed-author-task", args)
	assert(ExitUsage, "create-reviewed-author-task", args)
	for _, extra := range [][]string{{"--config", filepath.Join(ws, "bad.yaml")}, {"--json"}, {"--reason", "twice"}, {"--unknown", "x"}, {"another-run"}} {
		assert(ExitUsage, "read-reviewed-author-task", append(append([]string{}, args...), extra...))
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	code, out, _ := run(cancelled, "read-reviewed-author-task", args...)
	if code != ExitCancelled || out != "" {
		t.Fatal("cancelled read misclassified")
	}
	if calls != 0 {
		t.Fatal("offline contract called provider")
	}
	if entries, e := os.ReadDir(state); e != nil || len(entries) != 0 {
		t.Fatal("cold malformed/missing receipt mutated state", e)
	}
}
