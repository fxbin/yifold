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

// 新任务首启的两条命令必须具有封闭参数及显式原作用域；无有效任务时不得构造 Provider 或创建状态。
func TestPreparedSkillTaskCLIContract(t *testing.T) {
	home, workspace, state := reviewedSkillCLITemp(t), reviewedSkillCLITemp(t), reviewedSkillCLITemp(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	for _, key := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_MAX_TURNS", "AGENT_MAX_TOOL_CALLS", "AGENT_MAX_INPUT_TOKENS", "AGENT_MAX_OUTPUT_TOKENS", "AGENT_MAX_WALL_TIME", "AGENT_MAX_COST_USD"} {
		t.Setenv(key, "")
	}
	providers := 0
	service := app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		providers++
		return nil, errors.New("unexpected provider construction")
	}}
	run := func(ctx context.Context, args ...string) (int, string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		command := Command{Service: service, Stdout: &stdout, Stderr: &stderr}
		code := command.Run(ctx, append([]string{"task"}, args...))
		return code, stdout.String(), stderr.String()
	}
	const reviewAction = "review-prepared-skill"
	const startAction = "start-prepared-with-skill"
	for _, action := range []string{reviewAction, startAction} {
		if code, stdout, stderr := run(context.Background(), action, "--help"); code != ExitOK || !strings.Contains(stdout, "task "+action) || stderr != "" {
			t.Fatalf("missing explicit CLI route: %s exit=%d stdout=%q stderr=%q", action, code, stdout, stderr)
		}
	}
	taskID := domain.NewID("task")
	workflowID := "wf_reviewed_limit_" + strings.Repeat("1", 64)
	packageDigest := "sha256:" + strings.Repeat("2", 64)
	reviewDigest := "sha256:" + strings.Repeat("3", 64)
	name := "fixture-skill"
	configPath := filepath.Join(reviewedSkillCLITemp(t), "config.yaml")
	configBytes := []byte("version: 2\npreset: coding\nprovider:\n  base_url: http://127.0.0.1:9/v1\n  model: fixture-model\n  api_key_env: YIFOLD_CLI_FIXTURE_KEY\n  admission: optional\nskills:\n  enabled: true\n")
	if err := os.WriteFile(configPath, configBytes, 0600); err != nil {
		t.Fatal(err)
	}
	review := []string{reviewAction, taskID, "--prepared-revision", "2", "--workflow-id", workflowID, "--definition-revision", "1", "--skill", name,
		"--expect-package-digest", packageDigest, "--workspace", workspace, "--state-dir", state, "--config", configPath, "--json"}
	start := append([]string{startAction}, review[1:]...)
	start = append(start, "--expect-review-digest", reviewDigest)
	change := func(args []string, flag, value string) []string {
		t.Helper()
		result := append([]string{}, args...)
		for i := 0; i+1 < len(result); i++ {
			if result[i] == flag {
				result[i+1] = value
				return result
			}
		}
		t.Fatalf("fixture missing flag %s", flag)
		return nil
	}
	extra := func(args []string, tail ...string) []string { return append(append([]string{}, args...), tail...) }
	missing := func(args []string, flag string) []string {
		t.Helper()
		for i := 0; i+1 < len(args); i++ {
			if args[i] == flag {
				return append(append([]string{}, args[:i]...), args[i+2:]...)
			}
		}
		t.Fatalf("fixture missing flag %s", flag)
		return nil
	}
	cases := []struct {
		name string
		args []string
		code int
	}{
		{"review no workspace", missing(review, "--workspace"), ExitUsage},
		{"review no state", missing(review, "--state-dir"), ExitUsage},
		{"review no skill", missing(review, "--skill"), ExitUsage},
		{"review no package digest", missing(review, "--expect-package-digest"), ExitUsage},
		{"review no prepared revision", missing(review, "--prepared-revision"), ExitUsage},
		{"review no workflow identity", missing(review, "--workflow-id"), ExitUsage},
		{"review no definition revision", missing(review, "--definition-revision"), ExitUsage},
		{"review rejects start proof", extra(review, "--expect-review-digest", reviewDigest), ExitUsage},
		{"review repeated workspace", extra(review, "--workspace", workspace), ExitUsage},
		{"review repeated state", extra(review, "--state-dir", state), ExitUsage},
		{"review repeated config", extra(review, "--config", configPath), ExitUsage},
		{"review repeated skill", extra(review, "--skill", name), ExitUsage},
		{"review repeated package digest", extra(review, "--expect-package-digest", packageDigest), ExitUsage},
		{"review repeated revision", extra(review, "--prepared-revision", "2"), ExitUsage},
		{"review repeated workflow", extra(review, "--workflow-id", workflowID), ExitUsage},
		{"review repeated definition", extra(review, "--definition-revision", "1"), ExitUsage},
		{"review repeated json", extra(review, "--json"), ExitUsage},
		{"review explicit bool argument rejected", extra(review, "--json=false"), ExitUsage},
		{"review rejects other scope", extra(review, "--scope", "user"), ExitUsage},
		{"review rejects goal handoff", extra(review, "--goal-handoff", "PRIVATE_SENTINEL"), ExitUsage},
		{"review rejects unknown flag", extra(review, "--PRIVATE_SENTINEL"), ExitUsage},
		{"review rejects second task", extra(review, taskID), ExitUsage},
		{"review rejects relative workspace", change(review, "--workspace", "."), ExitUsage},
		{"review rejects relative state", change(review, "--state-dir", "states"), ExitUsage},
		{"review rejects relative config override", change(review, "--config", "config.yaml"), ExitUsage},
		{"review rejects skill path", change(review, "--skill", "/not-a-skill"), ExitUsage},
		{"review rejects secret-like skill", change(review, "--skill", "sk-"+strings.Repeat("a", 40)), ExitUsage},
		{"review rejects malformed digest", change(review, "--expect-package-digest", "PRIVATE_SENTINEL"), ExitUsage},
		{"review rejects all-zero digest", change(review, "--expect-package-digest", "sha256:"+strings.Repeat("0", 64)), ExitUsage},
		{"review rejects normalized revision", change(review, "--prepared-revision", "02"), ExitUsage},
		{"review rejects zero revision", change(review, "--prepared-revision", "0"), ExitUsage},
		{"review rejects unprepared revision", change(review, "--prepared-revision", "1"), ExitUsage},
		{"review rejects inexact revision", change(review, "--prepared-revision", "9007199254740992"), ExitUsage},
		{"review rejects negative revision", change(review, "--definition-revision", "-1"), ExitUsage},
		{"review rejects wrong workflow kind", change(review, "--workflow-id", "wf_schedule_foreign"), ExitUsage},
		{"review rejects missing workspace directory", change(review, "--workspace", filepath.Join(workspace, "absent")), ExitFailed},
		{"review rejects missing state directory", change(review, "--state-dir", filepath.Join(state, "absent")), ExitFailed},
		{"start without exact review proof", missing(start, "--expect-review-digest"), ExitUsage},
		{"start repeated review proof", extra(start, "--expect-review-digest", reviewDigest), ExitUsage},
		{"start malformed review proof", change(start, "--expect-review-digest", "PRIVATE_SENTINEL"), ExitUsage},
		{"start wrong scope", extra(start, "--scope", "workspace"), ExitUsage},
		{"start generic revision alias rejected", extra(start, "--revision", "2"), ExitUsage},
		{"start another permission rejected", extra(start, "--network"), ExitUsage},
		{"review original not found", review, ExitFailed},
		{"start original not found", start, ExitFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := run(context.Background(), tc.args...)
			if code != tc.code || stdout != "" || stderr == "" {
				t.Fatalf("expected exit=%d no success: exit=%d stdout=%q stderr=%q", tc.code, code, stdout, stderr)
			}
			if strings.Contains(stderr, "PRIVATE_SENTINEL") || strings.Contains(stderr, workspace) || strings.Contains(stderr, state) ||
				strings.Contains(stderr, configPath) || strings.Contains(stderr, packageDigest) || strings.Contains(stderr, reviewDigest) ||
				strings.Contains(stderr, strings.Repeat("a", 40)) {
				t.Fatalf("error disclosed untrusted parameter: %q", stderr)
			}
		})
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, args := range [][]string{review, start} {
		if code, stdout, _ := run(cancelled, args...); code != ExitCancelled || stdout != "" {
			t.Fatalf("cancelled entry emitted result: exit=%d stdout=%q", code, stdout)
		}
	}
	if providers != 0 {
		t.Fatal("missing original task constructed provider")
	}
	for _, root := range []string{home, workspace, state} {
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
			t.Fatalf("missing input or refused scope created state: %v %v", entries, err)
		}
	}
	if after, err := os.ReadFile(configPath); err != nil || !bytes.Equal(after, configBytes) {
		t.Fatal("explicit configuration was modified")
	}
}
