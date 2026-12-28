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

func TestGoalDeferredCLIExactFlags(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(root, "review.json")
	scope := []string{"--workspace", root, "--state-dir", root, "--config", filepath.Join(root, "config.yaml"), "--json"}
	id := "task_1_" + strings.Repeat("a", 22)
	sha := "sha256:" + strings.Repeat("b", 64)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	decision := []string{"--accepted-at", at.Format(time.RFC3339Nano), "--expires-at", at.Add(15 * time.Minute).Format(time.RFC3339Nano), "--reason", "明确有限后批"}
	add := func(a []string, b ...string) []string { return append(append([]string{}, a...), b...) }
	replace := func(a []string, k, v string) []string {
		b := append([]string{}, a...)
		for i := range b {
			if b[i] == k {
				b[i+1] = v
				return b
			}
		}
		t.Fatal("missing flag", k)
		return nil
	}
	review := add([]string{file, "--next-task", id, "--task-revision", "1", "--definition-revision", "2", "--max-model-requests", "5", "--total-model-requests", "10"}, scope...)
	basic := add([]string{file, "--expect-review-digest", sha}, scope...)
	grant := add(basic, decision...)
	digest := add(basic, "--expect-grant-digest", sha)
	for _, c := range []struct {
		action string
		args   []string
	}{{goalDeferredReviewAction, review}, {goalDeferredGrantAction, grant}, {goalDeferredAdvanceAction, digest}, {goalDeferredWaitAction, digest}, {goalDeferredReadAction, digest}, {goalDeferredReadAction, grant}} {
		p, ok := parseGoalDeferredCLIArgs(c.action, c.args)
		if !ok || p.file != file || p.workspace != root || p.state != root || !p.json {
			t.Fatal("valid rejected", c.action)
		}
		if c.action == goalDeferredReviewAction && (p.budget != 5 || p.total != 10 || string(p.next.TaskID) != id || p.next.TaskRevision != 1 || p.next.DefinitionRevision != 2) {
			t.Fatal("wrong exact candidate")
		}
		if c.action == goalDeferredGrantAction && (p.decision.AcceptedAt != at || p.decision.ExpiresAt != at.Add(15*time.Minute) || p.decision.Reason != decision[5]) {
			t.Fatal("wrong exact decision")
		}
	}
	for _, c := range []struct {
		name, action string
		args         []string
	}{
		{"relative scope", goalDeferredReviewAction, replace(review, "--workspace", ".")},
		{"relative file", goalDeferredReviewAction, append([]string{"review.json"}, review[1:]...)},
		{"duplicate workspace", goalDeferredGrantAction, add(grant, "--workspace", root)},
		{"duplicate digest", goalDeferredReadAction, add(digest, "--expect-grant-digest", sha)},
		{"duplicate json", goalDeferredAdvanceAction, add(digest, "--json")},
		{"missing scope", goalDeferredReviewAction, review[:len(review)-len(scope)]},
		{"zero budget", goalDeferredReviewAction, replace(review, "--max-model-requests", "0")},
		{"total smaller", goalDeferredReviewAction, replace(review, "--total-model-requests", "5")},
		{"overflow", goalDeferredReviewAction, replace(review, "--total-model-requests", "9007199254740992")},
		{"noncanonical budget", goalDeferredReviewAction, replace(review, "--max-model-requests", "05")},
		{"wrong task", goalDeferredReviewAction, replace(review, "--next-task", "unknown")},
		{"wrong digest", goalDeferredAdvanceAction, replace(digest, "--expect-review-digest", "bad")},
		{"nonUTC", goalDeferredGrantAction, replace(grant, "--accepted-at", "2026-01-01T00:00:00+00:00")},
		{"extend expiry", goalDeferredGrantAction, replace(grant, "--expires-at", at.Add(16*time.Minute).Format(time.RFC3339Nano))},
		{"empty reason", goalDeferredGrantAction, replace(grant, "--reason", " ")},
		{"control in reason", goalDeferredGrantAction, replace(grant, "--reason", "bad\nreason")},
		{"grant digest in grant", goalDeferredGrantAction, add(grant, "--expect-grant-digest", sha)},
		{"read both", goalDeferredReadAction, add(digest, decision...)},
		{"read neither", goalDeferredReadAction, basic},
		{"read partial", goalDeferredReadAction, add(basic, decision[:4]...)},
		{"advance decision", goalDeferredAdvanceAction, add(digest, decision...)},
		{"wait decision", goalDeferredWaitAction, add(digest, decision...)},
		{"wait no grant", goalDeferredWaitAction, basic},
		{"wait duration override", goalDeferredWaitAction, add(digest, "--duration", "60")},
		{"wait duplicate grant", goalDeferredWaitAction, add(digest, "--expect-grant-digest", sha)},
		{"unknown flag", goalDeferredAdvanceAction, add(digest, "--scope", "user")},
		{"extra budget", goalDeferredAdvanceAction, add(digest, "--max-model-requests", "6")},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, ok := parseGoalDeferredCLIArgs(c.action, c.args); ok {
				t.Fatal("invalid accepted")
			}
		})
	}
}

func TestGoalDeferredCLIReviewFileStrict(t *testing.T) {
	r := app.GoalDeferredContinuationReviewV1{Version: 1, ReviewOnly: true, ScopeDigest: "sha256:" + strings.Repeat("a", 64)}
	var e error
	r.Digest, e = canonicaljson.Fingerprint("yifold.goal-deferred-continuation.review.v1", r)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	if got, ok := decodeGoalDeferredReview(raw, r.Digest); !ok || got.Digest != r.Digest {
		t.Fatal("canonical DTO rejected")
	}
	for n, b := range map[string][]byte{
		"duplicate":        bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1,"version":1`), 1),
		"nested duplicate": bytes.Replace(raw, []byte(`"original_a":{"version":0`), []byte(`"original_a":{"version":0,"version":0`), 1),
		"unknown":          append(append([]byte{}, raw[:len(raw)-1]...), []byte(`,"extra":true}`)...),
		"case alias":       bytes.Replace(raw, []byte(`"version":1`), []byte(`"Version":1`), 1),
		"missing":          bytes.Replace(raw, []byte(`"version":1,`), nil, 1),
		"tampered":         bytes.Replace(raw, []byte(r.ScopeDigest), []byte("sha256:"+strings.Repeat("c", 64)), 1),
		"trailing":         append(append([]byte{}, raw...), []byte("{}")...),
		"numeric":          bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1e0`), 1),
		"oversize":         make([]byte, goalDeferredReviewMaxBytes+1),
	} {
		t.Run(n, func(t *testing.T) {
			if bytes.Equal(b, raw) {
				t.Fatal("fixture unchanged")
			}
			if _, ok := decodeGoalDeferredReview(b, r.Digest); ok {
				t.Fatal("ambiguous accepted")
			}
		})
	}
	if _, ok := decodeGoalDeferredReview(raw, r.ScopeDigest); ok {
		t.Fatal("wrong digest")
	}
}

func TestGoalDeferredCLIDeniedNeverDispatch(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("HOME", root)
	state := filepath.Join(root, "state")
	if e = os.Mkdir(state, 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(root, "review.json")
	if e = os.WriteFile(file, []byte(`{"private":"PRIVATE_SYNTHETIC_DATA"}`), 0600); e != nil {
		t.Fatal(e)
	}
	digest := "sha256:" + strings.Repeat("b", 64)
	calls := 0
	for _, a := range []string{goalDeferredAdvanceAction, goalDeferredWaitAction, goalDeferredReadAction} {
		var out, stderr bytes.Buffer
		cmd := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, errors.New("unexpected model") }}, Stdout: &out, Stderr: &stderr}
		code := cmd.Run(context.Background(), []string{"task", a, file, "--expect-review-digest", digest, "--expect-grant-digest", digest, "--workspace", root, "--state-dir", state, "--json"})
		if code != ExitUsage || out.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), "PRIVATE_SYNTHETIC_DATA") || strings.Contains(stderr.String(), root) {
			t.Fatal("invalid output or dispatch", code)
		}
	}
	if calls != 0 {
		t.Fatal("provider constructed")
	}
	if entries, e := os.ReadDir(state); e != nil || len(entries) != 0 {
		t.Fatal("invalid input wrote state", e)
	}
}

func TestGoalDeferredCLIAdvanceExactReceipt(t *testing.T) {
	r := app.GoalDeferredContinuationReviewV1{Digest: "review", Next: app.GoalDeferredContinuationTargetV1{TaskID: "task_fixture"}, NextCriterionID: "next"}
	r.Admission.Anchor = app.TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 1, Digest: "plan"}
	r.Admission.ConfigFingerprint = "config"
	d := app.GoalContinuationReviewV1{Admission: r.Admission}
	d.Next.Checkpoint.TaskID = r.Next.TaskID
	d.Next.Checkpoint.CriterionID = r.NextCriterionID
	d.Next.Checkpoint.SequenceDigest = "sequence"
	b := task.WorkflowBinding{Attached: true, WorkflowID: "wf_fixture", GoalSequenceDigest: "sequence", AuthorizedRevision: 1, DefinitionRevision: 1, ReviewedPlanDigest: "plan", ConfigFingerprint: "config"}
	pending := ports.WaitingApprovalError{RunID: "run_fixture", OperationID: "op_fixture", Fingerprint: "fp"}
	for _, action := range []string{goalDeferredAdvanceAction, goalDeferredWaitAction} {
		for _, n := range []string{"exact", "run", "operation", "fingerprint", "missing projection", "other cold", "reserved", "cancelled"} {
			t.Run(action+"/"+n, func(t *testing.T) {
				p := app.WorkflowApprovalView{RunID: pending.RunID, OperationID: pending.OperationID, Fingerprint: pending.Fingerprint}
				w := app.WorkflowStatusView{WorkflowID: b.WorkflowID, TaskID: string(r.Next.TaskID), PendingApproval: &p}
				switch n {
				case "run":
					p.RunID = "other"
				case "operation":
					p.OperationID = "other"
				case "fingerprint":
					p.Fingerprint = "other"
				case "missing projection":
					w.PendingApproval = nil
				}
				v := app.TaskView{Task: app.Task{ID: r.Next.TaskID, State: task.Active, WorkflowBinding: &b}, Workflow: &w}
				cp := v
				o := app.GoalDeferredContinuationObservationV1{Status: "attempt_recorded", ReviewDigest: r.Digest, GrantDigest: "grant", ExpiresAt: time.Now().UTC(), DerivedReview: &d, Current: &cp}
				if n == "other cold" {
					cp.ID = "other"
				}
				if n == "reserved" {
					o.Status = "advance_reserved"
					o.Current = nil
				}
				ctx := context.Background()
				if n == "cancelled" {
					c, cancel := context.WithCancel(ctx)
					cancel()
					ctx = c
				}
				var out, stderr bytes.Buffer
				code := (Command{Stdout: &out, Stderr: &stderr}).reportGoalDeferredAdvance(ctx, action, true, r, "grant", o, v, &pending)
				want := ExitFailed
				if n == "exact" {
					want = ExitApproval
				}
				if n == "cancelled" {
					want = ExitCancelled
				}
				if code != want || (n == "exact") != (out.Len() > 0) || n != "exact" && !strings.Contains(stderr.String(), "read-deferred-goal-continuation") {
					t.Fatal("wrong receipt classification", code, out.String(), stderr.String())
				}
			})
		}
	}
}
