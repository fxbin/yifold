//go:build e2e && (darwin || linux)

package e2e_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
)

// Independent wire oracle compiles on exact old B89 before the new read-only
// command exists. No invented completed task rows or fake claim files.
type goalPlanRepairWireV1 struct {
	Version                       int       `json:"version"`
	ReviewOnly                    bool      `json:"review_only"`
	OriginalReviewDigest          string    `json:"original_review_digest"`
	OriginalGrantDigest           string    `json:"original_grant_digest"`
	OriginalExpiresAt             time.Time `json:"original_expires_at"`
	OriginalGrantExpiredAtReview  bool      `json:"original_grant_expired_at_review"`
	OriginalSequenceDigest        string    `json:"original_sequence_digest"`
	OriginalTotalMaxModelRequests uint64    `json:"original_total_max_model_requests"`
	ProposedTotalMaxModelRequests uint64    `json:"proposed_total_max_model_requests"`
	Changes                       []struct {
		Ordinal                  int                      `json:"ordinal"`
		TaskID                   app.TaskID               `json:"task_id"`
		CriterionID              string                   `json:"criterion_id"`
		OriginalPlan             app.TaskPlanReviewAnchor `json:"original_plan"`
		CurrentPlan              app.TaskPlanReviewAnchor `json:"current_plan"`
		OriginalMaxModelRequests uint64                   `json:"original_max_model_requests"`
		CurrentMaxModelRequests  uint64                   `json:"current_max_model_requests"`
	} `json:"changes"`
	Handoff app.GoalHandoff `json:"handoff"`
	Digest  string          `json:"digest"`
}

func TestGoalSequencePlanRepairV1ActualStaleCurrent(t *testing.T) {
	q := newThreeGoalSequenceFixture(t)
	q.reviewAndGrant(t, true) // actual original decision, expires in ~30 seconds
	g, f := q.g, q.g.f
	args := q.args("review-goal-sequence-plan-repair", false)
	if out := f.run(t, cli.ExitFailed, args...); len(out) != 0 {
		t.Fatal("repair skipped original A acceptance")
	}
	q.assertCalls(t, 2, 0, 0, 0, 0, 0)
	q.acceptA(t)
	b, c := f.get(t, g.b.ID), f.get(t, q.c.ID)
	before := g.journals(t, 3)
	head := f.git(t, "rev-parse", "HEAD")
	save := func(id app.TaskID, prev, cap uint64) app.TaskPlan {
		t.Helper()
		p := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", string(id), "--expected-revision", goalMemoryNum(prev), "--max-model-requests", goalMemoryNum(cap)))
		d := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", string(id), "--task-revision", "1", "--expected-revision", goalMemoryNum(prev), "--plan-digest", p.Digest, "--max-model-requests", goalMemoryNum(cap)))
		if d.Revision != prev+1 || d.MaxModelRequests != cap || !reflect.DeepEqual(d, p.Definition) {
			t.Fatal("actual saved definition mismatch", d)
		}
		return p
	}
	p := save(g.b.ID, 1, 4)
	if !reflect.DeepEqual(b, f.get(t, g.b.ID)) || p.Digest == g.bPlan.Digest {
		t.Fatal("fixture changed Task instead of saved plan")
	}
	// Actual old explicit replacement can't repair current original stale anchor.
	if out := f.run(t, cli.ExitFailed, "task", "replan-goal-sequence", q.originalFile, "--item", "triple:"+string(g.b.ID)+":1:2", "--item", "quad:"+string(q.c.ID)+":1:1"); len(out) != 0 {
		t.Fatal("legacy stale path returned partial")
	}
	t.Log("Actual old explicit replan --item refused current B original saved anchor after A independent acceptance")
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-sequence-continuation", false)...); len(out) != 0 {
		t.Fatal("old grant dispatched drift")
	}
	q.read(t, 0)
	q.assertCalls(t, 3, 2, 0, 0, 0, 0)
	verify := func(plan app.TaskPlan, cap uint64, expectedExpired bool) goalPlanRepairWireV1 {
		t.Helper()
		got := twoRoundJSON[goalPlanRepairWireV1](t, f.run(t, 0, args...))
		direct, e := (app.Service{}).ReviewGoalSequencePlanRepairV1(t.Context(), g.scope, q.review, q.grant.GrantDigest)
		if e != nil {
			t.Fatal("direct App repair disagrees", e)
		}
		wire, e := json.Marshal(direct)
		if e != nil || !reflect.DeepEqual(got, twoRoundJSON[goalPlanRepairWireV1](t, wire)) {
			t.Fatal("actual direct and CLI mismatch", e)
		}

		if got.Version != 1 || !got.ReviewOnly || got.OriginalReviewDigest != q.review.Digest || got.OriginalGrantDigest != q.grant.GrantDigest || !got.OriginalExpiresAt.Equal(q.decision.ExpiresAt) || got.OriginalGrantExpiredAtReview != expectedExpired ||
			got.OriginalSequenceDigest != q.review.Original.Checkpoint.SequenceDigest || got.OriginalTotalMaxModelRequests != 15 || got.ProposedTotalMaxModelRequests != 10+cap || len(got.Changes) != 1 || got.Digest == "" {
			t.Fatal("review-only exact repair scope", got)
		}
		ch := got.Changes[0]
		if ch.Ordinal != 2 || ch.TaskID != g.b.ID || ch.CriterionID != "triple" || ch.OriginalPlan != q.review.Tail[0].Admission.Anchor || ch.CurrentPlan.TaskRevision != b.Revision || ch.CurrentPlan.DefinitionRevision != plan.Definition.Revision || ch.CurrentPlan.Digest != plan.Digest || ch.OriginalMaxModelRequests != 5 || ch.CurrentMaxModelRequests != cap {
			t.Fatal("changed original selection or cap", ch)
		}
		h := got.Handoff
		if h.Checkpoint.AcceptedPrefix != 1 || h.Checkpoint.TaskID != g.b.ID || h.Checkpoint.GoalTaskID != g.goal.ID || h.Checkpoint.GoalRevision != q.review.Original.Checkpoint.GoalRevision || h.Checkpoint.SequenceDigest == got.OriginalSequenceDigest || len(h.Sequence.Candidates) != 3 ||
			!reflect.DeepEqual(h.Sequence.Candidates[0], q.review.Original.Sequence.Candidates[0]) || !reflect.DeepEqual(h.Sequence.Candidates[2], q.review.Original.Sequence.Candidates[2]) || h.Sequence.Candidates[1].TaskID != g.b.ID || h.Sequence.Candidates[1].CriterionID != "triple" || h.Sequence.Candidates[1].Plan != ch.CurrentPlan {
			t.Fatal("proposed handoff wrong", h)
		}
		raw, e := json.Marshal(h)
		if e != nil {
			t.Fatal(e)
		}
		ad, e := (app.Service{}).ReviewGoalNextAdmission(t.Context(), g.scope, raw)
		if e != nil || ad.Admission.Anchor != ch.CurrentPlan || ad.Admission.MaxModelRequests != cap {
			t.Fatal("existing ordinary preview not exact new plan", ad, e)
		}
		q.read(t, 0)
		q.assertCalls(t, 3, 2, 0, 0, 0, 0)
		if !reflect.DeepEqual(before, g.journals(t, 3)) || !reflect.DeepEqual(b, f.get(t, g.b.ID)) || !reflect.DeepEqual(c, f.get(t, q.c.ID)) || f.git(t, "rev-parse", "HEAD") != head {
			t.Fatal("review wrote original facts")
		}
		g.unchangedSource(t, 3)
		return got
	}
	// Guarantee exact report after real original expiry, no fabricated clocks.
	// Separate A approval remains valid independent of the original tail grant.
	if delay := time.Until(q.decision.ExpiresAt.Add(100 * time.Millisecond)); delay > 0 {
		time.Sleep(delay)
	}
	verify(p, 4, true)
	save(g.b.ID, 2, 6)
	if out := f.run(t, cli.ExitFailed, args...); len(out) != 0 {
		t.Fatal("repair expanded original per-item cap")
	}
	p = save(g.b.ID, 3, 5)
	proposed := verify(p, 5, true)
	wrong := append([]string{}, args...)
	wrong[len(wrong)-1] = "sha256:" + strings.Repeat("e", 64)
	if out := f.run(t, cli.ExitFailed, wrong...); len(out) != 0 {
		t.Fatal("wrong grant returned proposal")
	}
	// Independent user explicitly prepares the newly reviewed B plan via the ordinary
	// route, without dispatch. A partially prepared item is no longer repairable.
	raw, e := json.Marshal(proposed.Handoff)
	if e != nil {
		t.Fatal(e)
	}
	ad, e := (app.Service{}).ReviewGoalNextAdmission(t.Context(), g.scope, raw)
	if e != nil {
		t.Fatal(e)
	}
	prepared, e := (app.Service{}).PrepareGoalNextTask(t.Context(), g.scope, raw, app.GoalNextPreparation{TaskID: g.b.ID, SequenceDigest: proposed.Handoff.Checkpoint.SequenceDigest, PlanDigest: p.Digest, ConfigFingerprint: ad.Admission.ConfigFingerprint})
	if e != nil || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached {
		t.Fatal("independent ordinary prepare", e)
	}
	if out := f.run(t, cli.ExitFailed, args...); len(out) != 0 {
		t.Fatal("repair accepted already prepared B")
	}
	if !reflect.DeepEqual(prepared, f.get(t, g.b.ID)) || !reflect.DeepEqual(before, g.journals(t, 3)) {
		t.Fatal("failed repair changed independently prepared B")
	}

	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-sequence-continuation", false)...); len(out) != 0 {
		t.Fatal("original expired grant replayed")
	}
	q.read(t, 0)
	q.assertCalls(t, 3, 2, 0, 0, 0, 0)
	t.Log("Actual stale current B repair preview allowed historical expired exact grant only, cap4 and cap5 in scope, cap6 rejected; no claim, binding, dispatch, or extra HTTP. Separate explicit ordinary prepare then rejects further repair. Original A's 3 Journals & exact original physical grant unchanged.")
}
