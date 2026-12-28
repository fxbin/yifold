package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func TestGoalContinuationCLIExactFlags(t *testing.T) {
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	file, workspace, state, configPath := filepath.Join(root, "review.json"), filepath.Join(root, "workspace"), filepath.Join(root, "state"), filepath.Join(root, "config.yaml")
	scope := []string{"--workspace", workspace, "--state-dir", state, "--config", configPath, "--json"}
	taskID := "task_1_" + strings.Repeat("a", 22)
	digest := "sha256:" + strings.Repeat("b", 64)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	review := append([]string{file, "--next-task", taskID, "--task-revision", "1", "--definition-revision", "2", "--max-model-requests", "5"}, scope...)
	read := append([]string{file, "--expect-review-digest", digest}, scope...)
	start := append([]string{file, "--expect-review-digest", digest, "--accepted-at", now, "--reason", "明确选择"}, scope...)
	for _, tc := range []struct {
		action string
		args   []string
	}{
		{goalContinuationReviewAction, review}, {goalContinuationReadAction, read}, {goalContinuationStartAction, start},
	} {
		p, ok := parseGoalContinuationCLIArgs(tc.action, tc.args)
		if !ok || p.file != file || p.workspace != workspace || p.state != state || p.config != configPath || !p.json {
			t.Fatal("wrong exact args", tc.action)
		}
		if tc.action == goalContinuationReviewAction && (string(p.next.TaskID) != taskID || p.next.TaskRevision != 1 || p.next.DefinitionRevision != 2 || p.budget != 5 || p.next.CriterionID != "") {
			t.Fatal("wrong original candidate")
		}
		if tc.action == goalContinuationStartAction && (p.decision.ReviewDigest != digest || p.decision.AcceptedAt.Format(time.RFC3339Nano) != now || p.decision.Reason != "明确选择") {
			t.Fatal("wrong actual decision")
		}
	}
	add := func(base []string, extra ...string) []string { return append(append([]string{}, base...), extra...) }
	change := func(base []string, key, value string) []string {
		v := append([]string{}, base...)
		for i := range v {
			if v[i] == key && i+1 < len(v) {
				v[i+1] = value
				return v
			}
		}
		t.Fatal("missing fixture flag")
		return nil
	}
	for _, tc := range []struct {
		name, action string
		args         []string
	}{
		{"relative scope", goalContinuationReviewAction, change(review, "--workspace", ".")},
		{"relative input", goalContinuationReadAction, append([]string{"review.json"}, read[1:]...)},
		{"duplicate workspace", goalContinuationReviewAction, add(review, "--workspace", workspace)},
		{"duplicate state", goalContinuationReadAction, add(read, "--state-dir", state)},
		{"duplicate config", goalContinuationStartAction, add(start, "--config", configPath)},
		{"duplicate json", goalContinuationStartAction, add(start, "--json")},
		{"zero budget", goalContinuationReviewAction, change(review, "--max-model-requests", "0")},
		{"noncanonical budget", goalContinuationReviewAction, change(review, "--max-model-requests", "05")},
		{"over exact bound", goalContinuationReviewAction, change(review, "--max-model-requests", "9007199254740992")},
		{"invalid original task", goalContinuationReviewAction, change(review, "--next-task", "anything")},
		{"extra candidate on read", goalContinuationReadAction, add(read, "--next-task", taskID)},
		{"extra choice on review", goalContinuationReviewAction, add(review, "--reason", "wrong")},
		{"old scope", goalContinuationStartAction, add(start, "--scope", "user")},
		{"override budget", goalContinuationStartAction, add(start, "--max-model-requests", "6")},
		{"duplicate digest", goalContinuationReadAction, add(read, "--expect-review-digest", digest)},
		{"wrong digest", goalContinuationStartAction, change(start, "--expect-review-digest", "sha256:"+strings.Repeat("0", 64))},
		{"offset not UTC canonical", goalContinuationStartAction, change(start, "--accepted-at", "2026-01-01T00:00:00+00:00")},
		{"empty reason", goalContinuationStartAction, change(start, "--reason", " ")},
		{"control in reason", goalContinuationStartAction, change(start, "--reason", "a\nb")},
		{"missing consent", goalContinuationStartAction, append(append([]string{}, start[:6]...), start[8:]...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := parseGoalContinuationCLIArgs(tc.action, tc.args); ok {
				t.Fatal("invalid args accepted")
			}
		})
	}
}

func TestGoalContinuationCLIReviewFileStrict(t *testing.T) {
	const domain = "yifold.goal-continuation.review.v1"
	r := app.GoalContinuationReviewV1{Version: 1, ScopeDigest: "sha256:" + strings.Repeat("a", 64)}
	digest, err := canonicaljson.Fingerprint(domain, r)
	if err != nil {
		t.Fatal(err)
	}
	r.Digest = digest
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := decodeGoalContinuationReview(raw, digest); !ok || got.Digest != digest {
		t.Fatal("canonical original DTO rejected")
	}
	for name, bad := range map[string][]byte{
		"duplicate":            bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1,"version":1`), 1),
		"nested duplicate":     bytes.Replace(raw, []byte(`"accepted":{"version":0`), []byte(`"accepted":{"version":0,"version":0`), 1),
		"unknown":              append(append([]byte{}, raw[:len(raw)-1]...), []byte(`,"extra":true}`)...),
		"case alias":           bytes.Replace(raw, []byte(`"version":1`), []byte(`"Version":1`), 1),
		"missing known":        bytes.Replace(raw, []byte(`"version":1,`), nil, 1),
		"tampered scope":       bytes.Replace(raw, []byte(r.ScopeDigest), []byte("sha256:"+strings.Repeat("c", 64)), 1),
		"trailing":             append(append([]byte{}, raw...), []byte("{}")...),
		"noncanonical numeric": bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1e0`), 1),
		"oversized":            make([]byte, goalContinuationReviewMaxBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			if bytes.Equal(bad, raw) {
				t.Fatal("fixture not changed")
			}
			if _, ok := decodeGoalContinuationReview(bad, digest); ok {
				t.Fatal("ambiguous/tampered input accepted")
			}
		})
	}
	if _, ok := decodeGoalContinuationReview(raw, r.ScopeDigest); ok {
		t.Fatal("wrong exact digest accepted")
	}
}

func TestGoalContinuationCLIDeniedInputDoesNotDispatch(t *testing.T) {
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	workspace, state, home := filepath.Join(root, "workspace"), filepath.Join(root, "state"), filepath.Join(root, "home")
	for _, d := range []string{workspace, state, home} {
		if err = os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": home, "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": ""} {
		t.Setenv(k, v)
	}
	file := filepath.Join(root, "invalid.json")
	if err = os.WriteFile(file, []byte(`{"private":"PRIVATE_SYNTHETIC_DATA"}`), 0600); err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("b", 64)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	constructs := 0
	for _, args := range [][]string{
		{"task", goalContinuationReadAction, file, "--expect-review-digest", digest, "--workspace", workspace, "--state-dir", state, "--json"},
		{"task", goalContinuationStartAction, file, "--expect-review-digest", digest, "--workspace", workspace, "--state-dir", state, "--accepted-at", now, "--reason", "明确选择", "--json"},
	} {
		var out, stderr bytes.Buffer
		cmd := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { constructs++; return nil, errors.New("unexpected model") }}, Stdout: &out, Stderr: &stderr}
		if code := cmd.Run(context.Background(), args); code != ExitUsage || out.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), "PRIVATE_SYNTHETIC_DATA") || strings.Contains(stderr.String(), root) {
			t.Fatal("invalid file returned/echoed or dispatched", code)
		}
	}
	if constructs != 0 {
		t.Fatal("invalid input constructed provider")
	}
	if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
		t.Fatal("invalid file added state")
	}
}

// 同原 Run 也有可能已来到另外一个工具门；不能把旧操作错误绑定到新视图。
func TestGoalContinuationCLIStartPendingExactReceipt(t *testing.T) {
	r := app.GoalContinuationReviewV1{}
	r.Next.Checkpoint.TaskID = "task_fixture"
	r.Next.Checkpoint.SequenceDigest = "sequence"
	r.Admission.Anchor = app.TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 1, Digest: "plan"}
	r.Admission.ConfigFingerprint = "config"
	b := task.WorkflowBinding{Attached: true, WorkflowID: "wf_fixture", GoalSequenceDigest: "sequence", AuthorizedRevision: 1, DefinitionRevision: 1, ReviewedPlanDigest: "plan", ConfigFingerprint: "config"}
	pending := ports.WaitingApprovalError{RunID: "run_fixture", OperationID: "op_fixture", Fingerprint: "fingerprint"}
	for _, name := range []string{"exact", "other run", "other operation", "other fingerprint", "missing fingerprint", "nil projection", "cancelled exact"} {
		t.Run(name, func(t *testing.T) {
			p := app.WorkflowApprovalView{RunID: pending.RunID, OperationID: pending.OperationID, Fingerprint: pending.Fingerprint}
			w := app.WorkflowStatusView{WorkflowID: b.WorkflowID, TaskID: string(r.Next.Checkpoint.TaskID), PendingApproval: &p}
			switch name {
			case "other run":
				p.RunID = "other-run"
			case "other operation":
				p.OperationID = "other-operation"
			case "other fingerprint":
				p.Fingerprint = "other-fingerprint"
			case "missing fingerprint":
				p.Fingerprint = ""
			case "nil projection":
				w.PendingApproval = nil
			}
			v := app.TaskView{Task: app.Task{ID: r.Next.Checkpoint.TaskID, State: task.Active, WorkflowBinding: &b}, Workflow: &w}
			var out, stderr bytes.Buffer
			cmd := Command{Stdout: &out, Stderr: &stderr}
			ctx := context.Background()
			if name == "cancelled exact" {
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			}
			code := cmd.reportGoalContinuationStart(ctx, true, r, v, &pending)
			if name == "cancelled exact" {
				if code != ExitCancelled || out.Len() != 0 || !strings.Contains(stderr.String(), "read-goal-continuation") {
					t.Fatal("cancelled waiting approval misclassified", code, out.String())
				}
			} else if name == "exact" {
				if code != ExitApproval || out.Len() == 0 {
					t.Fatal("exact original pending receipt lost", code)
				}
			} else if code != ExitFailed || out.Len() != 0 || !strings.Contains(stderr.String(), "read-goal-continuation") {
				t.Fatal("stale or incomplete pending receipt published", code, out.String())
			}
		})
	}
}
