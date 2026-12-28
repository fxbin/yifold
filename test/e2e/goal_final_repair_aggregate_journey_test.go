//go:build e2e && (darwin || linux)

package e2e_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
)

// TestGoalFinalRepairAggregateJourneyActual connects the actual expired
// original B grant, separately authorized repaired C, separately authorized D
// integration, and one explicit parent decision. No grant is recreated.
func TestGoalFinalRepairAggregateJourneyActual(t *testing.T) {
	q, raw, repairedFile := completeFinalRepairedThreeGoalStages(t, true)
	g, f := q.g, q.g.f
	a, b, c := f.get(t, g.a.ID), f.get(t, g.b.ID), f.get(t, q.c.ID)
	oldSequence := q.review.Original.Checkpoint.SequenceDigest
	repaired := twoRoundJSON[app.GoalHandoff](t, raw)
	newSequence := repaired.Checkpoint.SequenceDigest
	originalReceipt := q.read(t, 1)
	if !time.Now().UTC().After(q.grant.ExpiresAt) ||
		a.State != task.Completed || b.State != task.Completed || c.State != task.Completed ||
		a.WorkflowBinding.GoalSequenceDigest != oldSequence || b.WorkflowBinding.GoalSequenceDigest != oldSequence ||
		c.WorkflowBinding.GoalSequenceDigest != newSequence || oldSequence == newSequence ||
		repaired.Checkpoint.GoalTaskID != g.goal.ID || repaired.Checkpoint.AcceptedPrefix != 2 ||
		!reflect.DeepEqual(repaired.Sequence.Candidates[:2], q.review.Original.Sequence.Candidates[:2]) ||
		repaired.Sequence.Candidates[2].TaskID != c.ID || originalReceipt.Stages[0].Status != "original_claim_recorded" ||
		originalReceipt.Stages[1].Status != "not_claimed_at_read" {
		t.Fatal("original A/B and independently repaired C lineage not exact")
	}
	// D has its own user-selected exact criterion, original fixed four commands,
	// approvals, independent Review, Git delivery and both human gates.
	q, dID, repairedFile, final := completeIntegratedFourthGoalStage(t, q, raw, repairedFile, 1, assertUnacceptedIntegrationCannotAggregate(t))
	d := f.get(t, dID)
	finalSequence := d.WorkflowBinding.GoalSequenceDigest
	if d.State != task.Completed || finalSequence == oldSequence || finalSequence == newSequence ||
		!reflect.DeepEqual(a, f.get(t, a.ID)) || !reflect.DeepEqual(b, f.get(t, b.ID)) || !reflect.DeepEqual(c, f.get(t, c.ID)) ||
		!reflect.DeepEqual(originalReceipt, q.read(t, 1)) {
		t.Fatal("D changed unchanged original A/B/C evidence or expired B reservation")
	}
	receipt := reviewAndAcceptIntegratedGoal(t, q, dID, repairedFile, final, 1)
	parent := f.get(t, g.goal.ID)
	if parent.State != task.Completed || parent.SchemaVersion != 8 || parent.Revision != g.goal.Revision+1 ||
		parent.Completion != nil || parent.WorkflowBinding != nil || parent.GoalAggregateAcceptance == nil ||
		receipt.Review.ParentTaskID != g.goal.ID || receipt.Review.IntegrationTaskID != dID ||
		receipt.Review.FinalHandoff.Checkpoint.SequenceDigest != finalSequence ||
		len(receipt.Review.PriorLineages) != 2 ||
		receipt.Review.PriorLineages[0].Checkpoint.SequenceDigest != oldSequence ||
		receipt.Review.PriorLineages[1].Checkpoint.SequenceDigest != newSequence ||
		len(receipt.Review.Children) != 4 {
		t.Fatal("wrong parent aggregate lineage or counterfeit singular Run")
	}
	ids := []app.TaskID{a.ID, b.ID, c.ID, d.ID}
	sequences := []string{oldSequence, oldSequence, newSequence, finalSequence}
	for i, child := range receipt.Review.Children {
		if child.Pin.TaskID != ids[i] || child.Position != i+1 || child.SequenceDigest != sequences[i] {
			t.Fatal("parent acceptance reattributed a child", child)
		}
	}
	if !reflect.DeepEqual(originalReceipt, q.read(t, 1)) {
		t.Fatal("parent acceptance revived or changed old dispatch reservation")
	}
	t.Log("Actual original expired one-B-claim grant, same original A/B, separately authorized repaired C and appended D, three exact lineage digests, four independent child acceptances and one separate parent aggregate human decision; no parent Run and no extra physical provider request.")
}
