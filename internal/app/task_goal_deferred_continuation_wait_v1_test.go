package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
)

func TestGoalDeferredWaitV1OriginalTimeWindow(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	d := GoalDeferredContinuationDecisionV1{AcceptedAt: at, ExpiresAt: at.Add(goalContinuationTTL)}
	for _, tc := range []struct {
		at   time.Time
		want time.Duration
		ok   bool
	}{
		{at.Add(-time.Nanosecond), 0, false},
		{at, goalContinuationTTL, true},
		{at.Add(4 * time.Minute), 11 * time.Minute, true},
		{d.ExpiresAt.Add(-time.Nanosecond), time.Nanosecond, true},
		{d.ExpiresAt, 0, false},
		{d.ExpiresAt.Add(time.Nanosecond), 0, false},
	} {
		got, e := goalDeferredWaitRemainingV1(d, tc.at)
		if (e == nil) != tc.ok || got != tc.want {
			t.Fatal("original absolute duration not preserved", tc, e)
		}
	}
	d.ExpiresAt = d.ExpiresAt.Add(time.Nanosecond)
	if _, e := goalDeferredWaitRemainingV1(d, at); e == nil {
		t.Fatal("extended deadline accepted")
	}
}

func TestGoalDeferredWaitV1OnlySameTaskAcceptanceIsReady(t *testing.T) {
	const hash = "workspace"
	r := GoalDeferredContinuationReviewV1{SourceTaskID: "task_a", SourceTaskRevision: 3, SourceWorkflowID: "wf_a", Next: GoalDeferredContinuationTargetV1{TaskID: "task_b", TaskRevision: 1}}
	r.OriginalA.Checkpoint.GoalTaskID = "goal"
	r.OriginalA.Checkpoint.GoalRevision = 1
	parent := task.Task{ID: "goal", WorkspaceHash: hash, State: task.Active, Revision: 1}
	a := task.Task{ID: r.SourceTaskID, WorkspaceHash: hash, State: task.Active, Revision: 3, WorkflowBinding: &task.WorkflowBinding{Attached: true, WorkflowID: "wf_a"}}
	b := task.Task{ID: r.Next.TaskID, WorkspaceHash: hash, State: task.Active, Revision: 1}
	var e error
	r.GoalDigest, e = canonicaljson.Fingerprint("yifold.goal-continuation.goal.v1", parent)
	if e != nil {
		t.Fatal(e)
	}
	r.SourceBindingDigest, e = canonicaljson.Fingerprint("yifold.goal-deferred-continuation.source-binding.v1", *a.WorkflowBinding)
	if e != nil {
		t.Fatal(e)
	}
	if ready, e := goalDeferredWaitRowsV1(r, hash, parent, a, b, 0); e != nil || ready {
		t.Fatal("still active treated as accepted", e)
	}
	done := a
	done.State = task.Completed
	done.Revision++
	done.Completion = &task.Evidence{}
	if ready, e := goalDeferredWaitRowsV1(r, hash, parent, done, b, 0); e != nil || !ready {
		t.Fatal("exact accepted row did not reach strict existing Advance gate", e)
	}
	for _, n := range []string{"paused A", "cancelled A", "wrong A revision", "unbound A", "changed binding", "completed no evidence", "active new revision", "task wrong hash", "new B revision", "bound B", "Goal changed", "assignments"} {
		t.Run(n, func(t *testing.T) {
			p, x, y, count := parent, done, b, 0
			switch n {
			case "paused A":
				x.State = task.Paused
			case "cancelled A":
				x.State = task.Cancelled
			case "wrong A revision":
				x.Revision++
			case "unbound A":
				x.WorkflowBinding = nil
			case "changed binding":
				changed := *x.WorkflowBinding
				changed.DefinitionRevision++
				x.WorkflowBinding = &changed
			case "completed no evidence":
				x.Completion = nil
			case "active new revision":
				x.State = task.Active
				x.Completion = nil
			case "task wrong hash":
				x.WorkspaceHash = "other"
			case "new B revision":
				y.Revision++
			case "bound B":
				y.WorkflowBinding = &task.WorkflowBinding{}
			case "Goal changed":
				p.Progress.Summary = "changed"
			case "assignments":
				count = 1
			}
			if ready, e := goalDeferredWaitRowsV1(r, hash, p, x, y, count); e == nil || ready {
				t.Fatal("ambiguous changed row accepted", e)
			}
		})
	}
}

func TestGoalDeferredWaitV1NilOrCancelledUsesNoProvider(t *testing.T) {
	// Invalid requests must not enter the waiting/read loop. Exact valid cancelled
	// contexts are exercised by the independently running actual child process.
	if _, e := (Service{}).WaitDeferredGoalContinuationV1(nil, TaskScope{}, GoalDeferredContinuationReviewV1{}, "", GoalDeferredContinuationWaitOptionsV1{}); !errors.Is(e, ErrTaskConflict) {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := (Service{}).WaitDeferredGoalContinuationV1(ctx, TaskScope{}, GoalDeferredContinuationReviewV1{}, "", GoalDeferredContinuationWaitOptionsV1{}); e == nil {
		t.Fatal("invalid cancelled accepted")
	}
}
