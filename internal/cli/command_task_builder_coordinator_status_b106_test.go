package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// 公开入口的帮助必须独立于原生成命令，不触发配置或模型。
func TestTaskBuilderCoordinatorStatusV1PublicHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{"task", "builder-coordinator-status", "--help"}, &out, &errOut)
	if code != ExitOK || errOut.Len() != 0 || !strings.Contains(out.String(), "builder-coordinator-status <original-review.json> --confirm-digest <sha256> --workspace <absolute> --state-dir <absolute> --json") {
		t.Fatalf("status help not available: exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code = Run(context.Background(), []string{"help"}, &out, &errOut)
	// 根 help 的历史合同是 stderr（独立子命令 help 仍是 stdout）。
	if code != ExitOK || out.Len() != 0 || !strings.Contains(errOut.String(), taskCoordinatorStatusUsageV1) || !strings.Contains(errOut.String(), "not a remote outcome or retry permission") {
		t.Fatal("general help does not describe the read-only original status boundary")
	}
}

func TestTaskBuilderCoordinatorStatusV1ExactArgs(t *testing.T) {
	root := t.TempDir()
	review, workspace, state := filepath.Join(root, "review.json"), filepath.Join(root, "workspace"), filepath.Join(root, "state")
	digest := "sha256:" + strings.Repeat("a", 64)
	args := []string{review, "--confirm-digest", digest, "--workspace", workspace, "--state-dir", state, "--json"}
	p, ok := parseTaskCoordinatorStatusArgsV1(args)
	if !ok || p.reviewPath != review || p.expectedDigest != digest || p.workspace != workspace || p.stateDir != state {
		t.Fatalf("exact original status arguments lost: %+v", p)
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"no-json", args[:len(args)-1]},
		{"missing-workspace", append(append([]string{}, args[:3]...), args[5:]...)},
		{"missing-state", append(append([]string{}, args[:5]...), args[7:]...)},
		{"missing-digest", append(append([]string{}, args[:1]...), args[3:]...)},
		{"relative-review", append([]string{"review.json"}, args[1:]...)},
		{"relative-workspace", []string{review, "--confirm-digest", digest, "--workspace", "work", "--state-dir", state, "--json"}},
		{"relative-state", []string{review, "--confirm-digest", digest, "--workspace", workspace, "--state-dir", "state", "--json"}},
		{"bad-digest", []string{review, "--confirm-digest", "sha256:bad", "--workspace", workspace, "--state-dir", state, "--json"}},
		{"duplicate-digest", append(append([]string{}, args...), "--confirm-digest", digest)},
		{"duplicate-workspace", append(append([]string{}, args...), "--workspace", workspace)},
		{"duplicate-state", append(append([]string{}, args...), "--state-dir", state)},
		{"duplicate-json", append(append([]string{}, args...), "--json")},
		{"config", append(append([]string{}, args...), "--config", filepath.Join(root, "config.yaml"))},
		{"retry", append(append([]string{}, args...), "--retry")},
		{"send-consent", append(append([]string{}, args...), "--allow-task-goal-criteria-send")},
		{"budget", append(append([]string{}, args...), "--max-wall-seconds", "60")},
		{"body-option", append(append([]string{}, args...), "--show-body")},
		{"extra", append(append([]string{}, args...), "extra")},
		{"equals", []string{review, "--confirm-digest=" + digest, "--workspace", workspace, "--state-dir", state, "--json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := parseTaskCoordinatorStatusArgsV1(tc.args); ok {
				t.Fatal("inexact original status query accepted")
			}
			var out, errOut bytes.Buffer
			code := Run(context.Background(), append([]string{"task", taskCoordinatorStatusV1}, tc.args...), &out, &errOut)
			if code != ExitUsage || out.Len() != 0 || errOut.String() != taskCoordinatorStatusUsageV1+"\n" {
				t.Fatalf("malformed status reached original review: exit=%d out=%q err=%q", code, out.String(), errOut.String())
			}
		})
	}
	// 实际缺失的原审阅文件只能本地拒绝，不能获得配置或发起模型请求。
	var out, errOut bytes.Buffer
	code := Run(context.Background(), append([]string{"task", taskCoordinatorStatusV1}, args...), &out, &errOut)
	if code != ExitUsage || out.Len() != 0 || errOut.String() != "task builder-coordinator-status: original review unavailable or invalid; no model requested\n" {
		t.Fatalf("missing original review not refused: exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}

func TestTaskBuilderCoordinatorFailureObservationSuffixV1(t *testing.T) {
	typed := func(stage, reason string, entered bool) *app.TaskBuilderCoordinatorFailureErrorV1 {
		return &app.TaskBuilderCoordinatorFailureErrorV1{Observation: app.TaskBuilderCoordinatorFailureObservationV1{Stage: stage, Reason: reason, StreamEntered: entered}}
	}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"generic", app.ErrTaskBuilderCoordinatorUnconfirmedV1, ""},
		{"deadline-without-observation", app.ErrTaskBuilderCoordinatorDeadlineV1, ""},
		{"arbitrary-error", errors.New("stream transport private fixture text"), ""},
		{"typed-nil", (*app.TaskBuilderCoordinatorFailureErrorV1)(nil), ""},
		{"valid-transport", typed("stream", "transport", true), " (local observation: stage=stream, reason=transport)"},
		{"wrapped-transport", fmt.Errorf("private fixture detail: %w", typed("stream", "transport", true)), " (local observation: stage=stream, reason=transport)"},
		{"valid-setup", typed("provider_setup", "provider_setup_failed", false), " (local observation: stage=provider_setup, reason=provider_setup_failed)"},
		{"unknown-stage", typed("private fixture path", "transport", true), ""},
		{"unknown-reason", typed("stream", "private fixture detail", true), ""},
		{"inconsistent-stage", typed("provider_setup", "transport", false), ""},
		{"inconsistent-event", typed("stream", "transport", false), ""},
		{"invalid-usage", &app.TaskBuilderCoordinatorFailureErrorV1{Observation: app.TaskBuilderCoordinatorFailureObservationV1{Stage: "stream", Reason: "transport", StreamEntered: true, UsageObserved: true, Usage: &app.TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 1, CompletionTokens: 999999, TotalTokens: 1000000}}}, ""},
		{"invalid-stop", &app.TaskBuilderCoordinatorFailureErrorV1{Observation: app.TaskBuilderCoordinatorFailureObservationV1{Stage: "stream", Reason: "transport", StreamEntered: true, DoneObserved: true, StopReason: "private fixture detail"}}, ""},
		{"typed-deadline", &app.TaskBuilderCoordinatorFailureErrorV1{Observation: app.TaskBuilderCoordinatorFailureObservationV1{Stage: "stream", Reason: "context_deadline", StreamEntered: true, ContextDeadline: true}, OuterDeadline: true}, " (local observation: stage=stream, reason=context_deadline)"},
		{"inconsistent-deadline", &app.TaskBuilderCoordinatorFailureErrorV1{Observation: app.TaskBuilderCoordinatorFailureObservationV1{Stage: "stream", Reason: "transport", StreamEntered: true}, OuterDeadline: true}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := taskCoordinatorFailureObservationSuffixV1(tc.err); got != tc.want || strings.Contains(got, "private fixture") {
				t.Fatalf("unsafe or inexact observation suffix %q, want %q", got, tc.want)
			}
			base := "original coordinator attempt not confirmed; do not retry this review"
			if tc.name == "deadline-without-observation" || tc.name == "typed-deadline" || tc.name == "inconsistent-deadline" {
				base = "original coordinator deadline reached; attempt consumed or unconfirmed; do not retry this review"
			}
			if got := taskCoordinatorGenerateFailureV1(tc.err); got != base+tc.want || exitFor(tc.err) != ExitFailed {
				t.Fatalf("original Generate unknown contract changed: %q, exit=%d", got, exitFor(tc.err))
			}
		})
	}
}

// inProcessCoordinatorStatusProviderV1 仅在内存中产生固定事件；不存在网络传输或凭据。
type inProcessCoordinatorStatusProviderV1 func(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error

func (f inProcessCoordinatorStatusProviderV1) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	return f(ctx, req, emit)
}

// 使用公开 App 首次审阅、原本机领取和独立的实际 CLI 冷读，不手工拼装原摘要或状态记录。
// 提供方完全在进程内替代，真实传输及 HTTP 观测由独立 App/E2E 测试核对。
func TestTaskBuilderCoordinatorStatusV1PublicStructured(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("private physical coordinator receipts require Darwin or Linux")
	}
	dir := func() string {
		t.Helper()
		p, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	workspace, state, home, files := dir(), dir(), dir(), dir()
	t.Setenv("HOME", home)
	t.Setenv("YIFOLD_HOME", filepath.Join(home, ".yifold"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	for _, k := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_PROVIDER", "AGENT_PROFILE", "YIFOLD_CLI_B106_UNUSED_KEY"} {
		t.Setenv(k, "")
	}
	cfgPath := filepath.Join(files, "config.yaml")
	yaml := []byte("version: 2\nprovider:\n  use: fixture\n  presets:\n    fixture:\n      id: custom\n      admission: required\n      base_url: https://synthetic.invalid/v1\n      model: synthetic-model\n      api_key_env: YIFOLD_CLI_B106_UNUSED_KEY\n      capability:\n        tool_calls: true\n        streaming_usage: true\n      request_timeout: 10s\nbudget:\n  max_input_tokens: 12000\n  max_output_tokens: 512\nverification:\n  commands:\n    - id: fixed-test\n      argv: [./never-execute]\n      cwd: .\n")
	if err := os.WriteFile(cfgPath, yaml, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	const proposal = `{"name":"synthetic-private-proposal","nodes":[{"id":"a","kind":"analyse","goal":"First."},{"id":"b","kind":"analyse","goal":"Second."},{"id":"j","kind":"summarize","goal":"Compare.","depends_on":["a","b"]},{"id":"h","kind":"human","goal":"Review.","depends_on":["j"]}]}`
	calls := 0
	svc := app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		return inProcessCoordinatorStatusProviderV1(func(_ context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
			calls++
			switch calls {
			case 1:
				if len(req.Tools) != 1 || req.Tools[0].Name != "contract_probe" {
					return errors.New("unexpected first synthetic probe")
				}
				if err := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "fixture-probe", Name: "contract_probe", Arguments: json.RawMessage(`{"value":7}`)}}); err != nil {
					return err
				}
			case 2:
				if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "ok"}); err != nil {
					return err
				}
			case 3:
				if len(req.Tools) != 0 || len(req.Messages) != 2 || req.Messages[1].Role != "user" {
					return errors.New("unexpected coordinator scope")
				}
				if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: proposal}); err != nil {
					return err
				}
			default:
				return errors.New("unexpected additional synthetic dispatch")
			}
			if err := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}}); err != nil {
				return err
			}
			stop := "stop"
			if calls == 1 {
				stop = "tool_calls"
			}
			return emit(ports.ModelEvent{Kind: ports.Done, StopReason: stop})
		}), nil
	}}
	ctx := t.Context()
	probe, err := svc.CheckProvider(ctx, app.CheckProviderOptions{Config: cfg, Workspace: workspace, StateDir: state, ProbeTools: true})
	if err != nil || probe.Result != app.ProviderProbePass || probe.ToolRoundtrip != app.ToolRoundtripOK || calls != 2 {
		t.Fatalf("in-process original probe fixture failed: %+v, %v, calls=%d", probe, err, calls)
	}
	if _, err = svc.ConfirmProviderAdmission(ctx, app.ConfirmProviderAdmissionOptions{Workspace: workspace, StateDir: state, Config: cfg, ConfigFingerprint: probe.ConfigFingerprint, RequestProfileFingerprint: probe.RequestProfileFingerprint, EvidenceFingerprint: probe.EvidenceFingerprint, Reason: "explicit offline synthetic fixture"}); err != nil {
		t.Fatal(err)
	}
	scope := app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}
	row, err := svc.CreateTask(ctx, scope, app.TaskDefinition{Goal: "synthetic-private-goal", Criteria: []contract.AcceptanceCriterion{{ID: "check", Statement: "Synthetic independent review", Required: true, Checks: []string{"fixed-test"}}}})
	if err != nil {
		t.Fatal(err)
	}
	review, err := svc.PreviewTaskBuilderCoordinatorV1(ctx, scope, row.ID, row.Revision, "fixture")
	if err != nil || calls != 2 {
		t.Fatalf("original preview failed: %v, calls=%d", err, calls)
	}
	reviewPath := filepath.Join(files, "original-review.json")
	raw, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(reviewPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	// 真实状态命令不能以坏掉的当前配置或提供方工厂读出原记录。
	if err = os.WriteFile(cfgPath, []byte("bad: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(workspace, ".agent"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(workspace, ".agent", "config.yaml"), []byte("bad: ["), 0600); err != nil {
		t.Fatal(err)
	}
	statusCalls := 0
	status := func() app.TaskBuilderCoordinatorStatusV1 {
		t.Helper()
		var out, errOut bytes.Buffer
		command := Command{Stdout: &out, Stderr: &errOut, Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
			statusCalls++
			return nil, errors.New("forbidden status provider")
		}}}
		code := command.Run(ctx, []string{"task", taskCoordinatorStatusV1, reviewPath, "--confirm-digest", review.ReviewDigest, "--workspace", workspace, "--state-dir", state, "--json"})
		var view app.TaskBuilderCoordinatorStatusV1
		if code != ExitOK || errOut.Len() != 0 || strings.Count(strings.TrimSpace(out.String()), "\n") != 0 || json.Unmarshal(out.Bytes(), &view) != nil {
			t.Fatalf("status not a single structured NDJSON result: exit=%d out=%q err=%q", code, out.String(), errOut.String())
		}
		for _, forbidden := range []string{"synthetic-private-goal", "synthetic-private-proposal", "synthetic.invalid", "body_sha256", "YIFOLD_CLI_B106_UNUSED_KEY"} {
			if strings.Contains(out.String(), forbidden) {
				t.Fatal("status leaked source or provider material")
			}
		}
		if view.AttemptID != review.AttemptID || view.ReviewDigest != review.ReviewDigest || view.WorkspaceHash != review.WorkspaceHash || view.TaskID != row.ID || view.TaskRevision != row.Revision || statusCalls != 0 {
			t.Fatalf("status changed original identity or provider was invoked: %+v calls=%d", view, statusCalls)
		}
		return view
	}
	if v := status(); v.Status != "not_observed" || v.ClaimObserved || v.SendIntentObserved || v.HTTPObserved || v.CandidateReceiptObserved || v.FailureObservation != nil {
		t.Fatalf("absence was projected as an outcome: %+v", v)
	}
	if _, err = os.Lstat(filepath.Join(state, "model-sends-v1")); !os.IsNotExist(err) {
		t.Fatalf("cold absence created a send directory: %v", err)
	}
	candidate, err := svc.GenerateTaskBuilderCoordinatorV1(ctx, scope, review, review.ReviewDigest)
	if err != nil || calls != 3 {
		t.Fatalf("explicit in-process original candidate failed: %v calls=%d", err, calls)
	}
	v := status()
	if v.Status != "candidate_receipt_observed" || !v.ClaimObserved || !v.CandidateReceiptObserved || v.CandidateDigest != candidate.CandidateDigest || v.SendIntentObserved || v.HTTPObserved || v.HTTPStatus != nil || v.FailureObservation != nil {
		t.Fatalf("status does not describe original synthetic candidate receipt: %+v", v)
	}
	again := status()
	if again != v || calls != 3 || statusCalls != 0 {
		t.Fatalf("cold status changed original facts or sent again: %+v calls=%d", again, calls)
	}
}

// 仅 SafeObservation 认可的原图验证类目可进入固定错误后缀，不回显候选正文。
// 严格模式专名错误必须由 App 的原审阅跟踪器绑定；外部伪造结构不得获得该事实。
func TestTaskBuilderCoordinatorProposalIssueSuffixB107(t *testing.T) {
	observed := func(issue string) app.TaskBuilderCoordinatorFailureObservationV1 {
		return app.TaskBuilderCoordinatorFailureObservationV1{
			Stage: "graph", Reason: "candidate_validation_failed", StreamEntered: true, StreamCompleted: true, DoneObserved: true, StopReason: "stop",
			UsageObserved: true, Usage: &app.TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}, TextBytes: 100, ProposalIssue: issue,
		}
	}
	base := " (local observation: stage=graph, reason=candidate_validation_failed"
	for _, issue := range []string{"", "proposal_bounds", "proposal_json_members", "proposal_shape", "proposal_unknown_member", "proposal_typed_schema", "proposal_trailing", "draft_name", "draft_node_count", "draft_interval", "node_id", "node_text", "node_kind", "node_dependency", "human_gate", "graph_terminal", "graph_cycle"} {
		t.Run("valid-"+issue, func(t *testing.T) {
			err := &app.TaskBuilderCoordinatorFailureErrorV1{Observation: observed(issue)}
			want := base
			if issue != "" {
				want += ", proposal_issue=" + issue
			}
			want += ")"
			if got := taskCoordinatorFailureObservationSuffixV1(err); got != want {
				t.Fatalf("safe closed issue not preserved: %q, want %q", got, want)
			}
			if got := taskCoordinatorGenerateFailureV1(err); got != "original coordinator attempt not confirmed; do not retry this review"+want || exitFor(err) != ExitFailed {
				t.Fatalf("original unknown/exit changed: %q, exit=%d", got, exitFor(err))
			}
		})
	}
	wrongReason := observed("proposal_unknown_member")
	wrongReason.Reason = "invalid_graph"
	wrongStage := observed("proposal_unknown_member")
	wrongStage.Stage = "stream"
	wrongStage.Reason = "transport"
	for _, tc := range []struct {
		name string
		obs  app.TaskBuilderCoordinatorFailureObservationV1
	}{
		{"arbitrary", observed("private fixture detail")},
		{"unproven-strict-mode", observed("strict_contract_mismatch")},
		{"unproven-fixed-text-schema", observed("text_plan_schema")},
		{"unproven-fixed-text-bounds", observed("text_plan_bounds")},
		{"unproven-fixed-text-root-conflict", observed("text_plan_root_conflict")},
		{"wrong-reason", wrongReason},
		{"wrong-stage", wrongStage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := &app.TaskBuilderCoordinatorFailureErrorV1{Observation: tc.obs}
			if got := taskCoordinatorFailureObservationSuffixV1(err); got != "" {
				t.Fatalf("unverified issue leaked: %q", got)
			}
			if got := taskCoordinatorGenerateFailureV1(err); got != "original coordinator attempt not confirmed; do not retry this review" || exitFor(err) != ExitFailed {
				t.Fatalf("unverified issue changed base: %q, exit=%d", got, exitFor(err))
			}
		})
	}
}
