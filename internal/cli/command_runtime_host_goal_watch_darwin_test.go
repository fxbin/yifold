//go:build darwin

package cli

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/ports"
)

func TestGoalWatchExactArgsV1(t *testing.T) {
	p := filepath.Join(t.TempDir(), "review.json")
	a := []string{p, "--expect-review-digest", "sha256:" + strings.Repeat("a", 64), "--confirm-grant-digest", "sha256:" + strings.Repeat("b", 64), "--workspace", filepath.Dir(p), "--state-dir", filepath.Join(filepath.Dir(p), "state"), "--config", filepath.Join(filepath.Dir(p), "config.yaml"), "--json"}
	extend := func(flags ...string) []string { return append(append([]string(nil), a...), flags...) }
	d := "sha256:" + strings.Repeat("c", 64)
	for _, tc := range []struct {
		action string
		args   []string
		ok     bool
	}{
		{"goal-watch-start", extend("--allow-background-goal-watch"), true},
		{"goal-watch-start", a, false},
		{"goal-watch-start", extend("--allow-background-goal-watch", "--allow-background-goal-watch"), false},
		{"goal-watch-start", extend("--allow-background-goal-watch", "--launch-digest", d), false},
		{"goal-watch-status", a, true},
		{"goal-watch-status", extend("--launch-digest", d), true},
		{"goal-watch-status", extend("--launch-digest", "invalid"), false},
		{"goal-watch-status", extend("--allow-background-goal-watch"), false},
		{"goal-watch-stop", extend("--allow-stop-background-goal-watch"), false},
		{"goal-watch-stop", extend("--launch-digest", d), false},
		{"goal-watch-stop", extend("--launch-digest", d, "--allow-stop-background-goal-watch"), true},
		{"goal-watch-stop", extend("--launch-digest", d, "--allow-stop-background-goal-watch", "--unknown"), false},
		{"goal-watch-takeover", extend("--launch-digest", d, "--allow-stopped-goal-watch-takeover"), true},
		{"goal-watch-takeover", extend("--launch-digest", d), false},
		{"goal-watch-takeover", extend("--allow-stopped-goal-watch-takeover"), false},
		{"goal-watch-takeover", extend("--launch-digest", d, "--allow-stopped-goal-watch-takeover", "--allow-stop-background-goal-watch"), false},
		{"goal-watch-takeover", extend("--launch-digest", d, "--allow-stopped-goal-watch-takeover", "--allow-background-goal-watch"), false},
		{"goal-watch-takeover", extend("--launch-digest", d, "--allow-stopped-goal-watch-takeover", "--allow-stopped-goal-watch-takeover"), false},
		{"goal-watch-start", extend("--allow-background-goal-watch", "--allow-stopped-goal-watch-takeover"), false},
		{"goal-watch-status", extend("--launch-digest", d, "--allow-stopped-goal-watch-takeover"), false},
		{"goal-watch-stop", extend("--launch-digest", d, "--allow-stopped-goal-watch-takeover", "--allow-stop-background-goal-watch"), false},
	} {
		if _, ok := parseGoalWatchArgsV1(tc.action, tc.args); ok != tc.ok {
			t.Fatal(tc.action, ok, tc.ok)
		}
	}
}

func TestGoalWatchTakeoverFinalExactColdV1(t *testing.T) {
	digest := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	exp := time.Now().UTC()
	r := app.GoalSequenceContinuationReviewV3{Digest: digest("a"), Tail: []app.GoalSequenceTailItemV2{{Ordinal: 2, TaskID: "task_b", CriterionID: "b"}}}
	r.Original.Checkpoint.GoalTaskID, r.Original.Checkpoint.GoalRevision, r.Original.Checkpoint.SequenceDigest = "task_goal", 1, digest("b")
	r.Tail[0].Admission.Anchor = app.TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 2, Digest: digest("c")}
	r.Tail[0].Admission.ConfigFingerprint = digest("d")
	p := goalWatchArgsV1{grant: digest("e"), launch: digest("f")}
	observed := app.GoalWatchReceiptV1{Status: "stop_recorded", GoalID: "task_goal", GoalRevision: 1, ReviewDigest: r.Digest, GrantDigest: p.grant, LaunchDigest: p.launch, ExpiresAt: exp, TakeoverDigest: digest("a")}
	claims := app.GoalSequenceContinuationObservationV3{Status: "claims_recorded", ReviewDigest: r.Digest, GrantDigest: p.grant, ExpiresAt: exp,
		Stages: []app.GoalSequenceStageObservationV2{{Ordinal: 2, TaskID: "task_b", CriterionID: "b", Status: "original_claim_recorded", StageDigest: digest("f")}}}
	v := app.TaskView{Task: app.Task{ID: "task_b", WorkflowBinding: &task.WorkflowBinding{WorkflowID: "wf_b", Attached: true, GoalSequenceDigest: r.Original.Checkpoint.SequenceDigest, AuthorizedRevision: 1, DefinitionRevision: 2, ReviewedPlanDigest: r.Tail[0].Admission.Anchor.Digest, ConfigFingerprint: r.Tail[0].Admission.ConfigFingerprint}},
		Workflow: &app.WorkflowStatusView{WorkflowID: "wf_b", TaskID: "task_b", PendingApproval: &app.WorkflowApprovalView{RunID: "run_b", OperationID: "op_b", Fingerprint: "fp_b"}}}
	w := &ports.WaitingApprovalError{RunID: "run_b", OperationID: "op_b", Fingerprint: "fp_b"}
	if !validGoalWatchTakeoverFinalV1(r, p, observed, claims, v, v, w) {
		t.Fatal("exact final proof refused")
	}
	for _, mutate := range []func(*app.GoalWatchReceiptV1, *app.GoalSequenceContinuationObservationV3, *app.TaskView, *ports.WaitingApprovalError){
		func(o *app.GoalWatchReceiptV1, _ *app.GoalSequenceContinuationObservationV3, _ *app.TaskView, _ *ports.WaitingApprovalError) {
			o.TakeoverDigest = ""
		},
		func(o *app.GoalWatchReceiptV1, _ *app.GoalSequenceContinuationObservationV3, _ *app.TaskView, _ *ports.WaitingApprovalError) {
			o.Status = "child_consumed"
		},
		func(_ *app.GoalWatchReceiptV1, o *app.GoalSequenceContinuationObservationV3, _ *app.TaskView, _ *ports.WaitingApprovalError) {
			o.Stages[0].Status = "not_claimed_at_read"
			o.Stages[0].StageDigest = ""
			o.Status = "grant_recorded"
		},
		func(_ *app.GoalWatchReceiptV1, _ *app.GoalSequenceContinuationObservationV3, v *app.TaskView, _ *ports.WaitingApprovalError) {
			v.Revision++
		},
		func(_ *app.GoalWatchReceiptV1, _ *app.GoalSequenceContinuationObservationV3, _ *app.TaskView, w *ports.WaitingApprovalError) {
			w.OperationID = "other"
		},
		func(_ *app.GoalWatchReceiptV1, _ *app.GoalSequenceContinuationObservationV3, _ *app.TaskView, w *ports.WaitingApprovalError) {
			w.Fingerprint = "other"
		},
	} {
		o, c, cold, wrong := observed, claims, v, *w
		c.Stages = append([]app.GoalSequenceStageObservationV2(nil), claims.Stages...)
		mutate(&o, &c, &cold, &wrong)
		if validGoalWatchTakeoverFinalV1(r, p, o, c, cold, v, &wrong) {
			t.Fatal("stale, missing or wrong original cold proof returned success")
		}
	}
}
