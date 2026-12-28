//go:build e2e && (darwin || linux)

package e2e_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
)

func TestGoalAggregateAcceptanceActualFourWithIndependentHumanDecision(t *testing.T) {
	q, dID, repaired, final := completeIntegratedFourGoalStages(t, assertUnacceptedIntegrationCannotAggregate(t))
	reviewAndAcceptIntegratedGoal(t, q, dID, repaired, final, 0)
}

func assertUnacceptedIntegrationCannotAggregate(t *testing.T) func(*threeGoalSequenceFixture, app.TaskID, string, string) {
	t.Helper()
	svc := app.Service{}
	return func(q *threeGoalSequenceFixture, dID app.TaskID, prior, extended string) {
		g := q.g
		raw, err := os.ReadFile(extended)
		if err != nil {
			t.Fatal(err)
		}
		old, err := os.ReadFile(q.originalFile)
		if err != nil {
			t.Fatal(err)
		}
		mid, err := os.ReadFile(prior)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = svc.ReviewGoalAggregateAcceptanceV1(t.Context(), g.scope, raw, [][]byte{old, mid}, dID); err == nil {
			t.Fatal("unaccepted D incorrectly covered parent")
		}
	}
}

func reviewAndAcceptIntegratedGoal(t *testing.T, q *threeGoalSequenceFixture, dID app.TaskID, repaired, final string, originalClaims int) app.GoalAggregateAcceptanceReceiptV1 {
	t.Helper()
	svc := app.Service{}
	g, f := q.g, q.g.f
	parent := f.get(t, g.goal.ID)
	d := f.get(t, dID)
	before := g.journals(t, 12)
	children := []app.TaskView{f.get(t, g.a.ID), f.get(t, g.b.ID), f.get(t, q.c.ID), d}
	head := f.git(t, "rev-parse", "HEAD")
	counts := f.counts()
	reviewArgs := []string{"task", "review-goal-aggregate-acceptance", final, "--lineage", q.originalFile, "--lineage", repaired, "--integration-task", string(dID)}
	// Old B92 gives actual 4/4 independent children and explicit direct parent
	// completion rejection. New dedicated review must be available, not a child Run.
	finalRaw, e := os.ReadFile(final)
	if e != nil {
		t.Fatal(e)
	}
	oldRaw, e := os.ReadFile(q.originalFile)
	if e != nil {
		t.Fatal(e)
	}
	repairedRaw, e := os.ReadFile(repaired)
	if e != nil {
		t.Fatal(e)
	}
	direct, e := svc.ReviewGoalAggregateAcceptanceV1(t.Context(), g.scope, finalRaw, [][]byte{oldRaw, repairedRaw}, dID)
	if e != nil {
		t.Fatalf("actual direct aggregate review: %v", e)
	}
	reviewedRaw := f.run(t, cli.ExitOK, reviewArgs...)
	review := twoRoundJSON[app.GoalAggregateAcceptanceReviewV1](t, reviewedRaw)
	if !reflect.DeepEqual(direct, review) {
		t.Fatal("direct vs CLI review differs")
	}
	if review.Version != 1 || !review.ReviewOnly || review.ParentTaskID != parent.ID || review.ParentTaskRevision != parent.Revision || review.ParentAcceptanceDigest != parent.Definition.AcceptanceDigest || review.IntegrationTaskID != d.ID || review.IntegrationTaskRevision != d.Revision ||
		review.FinalHandoff.Checkpoint.AcceptedPrefix != 4 || review.FinalHandoff.Checkpoint.Total != 4 || len(review.Children) != 4 || !contract.ValidEvidenceDigest(review.Digest) || !contract.ValidEvidenceDigest(review.ParentTaskDigest) || !contract.ValidEvidenceDigest(review.CurrentWorkspaceObservation) {
		t.Fatal("actual aggregate review did not bind exact parent/four children/D", review)
	}
	for i, c := range review.Children {
		original := children[i]
		if c.Position != i+1 || c.Pin.TaskID != original.ID || c.Pin.TaskRevision != original.Revision || c.Pin.CriterionID != parent.Definition.Criteria[i].ID ||
			c.WorkflowID != original.WorkflowBinding.WorkflowID || c.SequenceDigest != original.WorkflowBinding.GoalSequenceDigest || !c.AcceptedAt.Equal(original.UpdatedAt) ||
			c.AcceptedCriterion.EvidenceSHA256 != original.Completion.EvidenceRef.SHA256 || c.AcceptedCriterion.ReviewEventHash != original.Completion.EventHash ||
			c.AcceptedCriterion.ReviewRunID != string(original.Completion.RunID) || c.Worker.RunID != original.Workflow.Verification.WorkerRunID ||
			c.Program.RunID != original.Workflow.Verification.ProgramRunID || c.Review.RunID != original.Workflow.Verification.ReviewRunID {
			t.Fatal("actual child pin/evidence differs", c)
		}
		for _, a := range []app.GoalAggregateRunAnchorV1{c.Worker, c.Program, c.Review} {
			events := before[a.RunID]
			if len(events) == 0 || events[0].EventHash != a.CreationEventHash || events[0].EventID != a.CreationEventID ||
				events[len(events)-1].Seq != a.Terminal.Sequence || events[len(events)-1].EventHash != a.Terminal.EventHash {
				t.Fatal("real original Journal mismatched", a)
			}
		}
	}
	proof := review.IntegrationProgramProof
	if proof.RunID != d.Workflow.Verification.ProgramRunID || len(proof.Checks) != 4 || proof.WorkspaceObservation != review.CurrentWorkspaceObservation {
		t.Fatal("D exact program proof missing", proof)
	}
	events := before[proof.RunID]
	checks := []string{"double-test", "triple-test", "quad-test", "all-test"}
	for i, c := range proof.Checks {
		if c.CheckID != checks[i] || c.Proposed.Sequence == 0 || c.Started.Sequence <= c.Proposed.Sequence || c.Succeeded.Sequence <= c.Started.Sequence || c.Succeeded.Sequence > uint64(len(events)) || !contract.ValidEvidenceDigest(c.ResultRef.SHA256) ||
			events[c.Proposed.Sequence-1].EventHash != c.Proposed.EventHash || events[c.Started.Sequence-1].EventHash != c.Started.EventHash || events[c.Succeeded.Sequence-1].EventHash != c.Succeeded.EventHash {
			t.Fatal("D real fixed check exact anchor mismatch", c)
		}
	}
	unchanged := func() {
		t.Helper()
		if !reflect.DeepEqual(parent, f.get(t, parent.ID)) || !reflect.DeepEqual(before, g.journals(t, 12)) || f.counts() != counts || f.git(t, "rev-parse", "HEAD") != head {
			t.Fatal("review/failed confirm unexpectedly changed original physical state")
		}
		for _, v := range children {
			if !reflect.DeepEqual(v, f.get(t, v.ID)) {
				t.Fatal("child changed", v.ID)
			}
		}
		q.read(t, originalClaims)
	}
	unchanged()
	// Invalid lineage/selected last requirement should fail, not substitute C.
	if out := f.run(t, cli.ExitFailed, "task", "review-goal-aggregate-acceptance", final, "--lineage", q.originalFile, "--integration-task", string(dID)); len(out) != 0 {
		t.Fatal("omitted B/C original actual lineage")
	}
	if out := f.run(t, cli.ExitFailed, "task", "review-goal-aggregate-acceptance", final, "--lineage", q.originalFile, "--lineage", repaired, "--integration-task", string(q.c.ID)); len(out) != 0 {
		t.Fatal("wrong last integration task")
	}
	file := filepath.Join(filepath.Dir(final), "aggregate-review.json")
	if e := os.WriteFile(file, reviewedRaw, 0600); e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	confirmArgs := []string{"task", "confirm-goal-aggregate-acceptance", file, "--expect-review-digest", review.Digest, "--accepted-at", at.Format(time.RFC3339Nano), "--reason", "独立核验本目标四项验收和最新集成检查后明确接受父目标"}
	if out := f.run(t, cli.ExitUsage, confirmArgs...); len(out) != 0 {
		t.Fatal("missing explicit parent consent")
	}
	confirmArgs = append(confirmArgs, "--allow-complete")
	// Actual post-review workspace drift is a negative, not a rerun or a new grant.
	path := filepath.Join(f.workspace, "integration_test.go")
	old, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, append(append([]byte{}, old...), []byte("\n// synthetic workspace drift\n")...), 0600); e != nil {
		t.Fatal(e)
	}
	if out := f.run(t, cli.ExitFailed, confirmArgs...); len(out) != 0 {
		t.Fatal("stale actual D workspace was accepted")
	}
	if e = os.WriteFile(path, old, 0600); e != nil {
		t.Fatal(e)
	}
	unchanged()
	// Explicit, separately reviewed, fresh human decision, no extra physical calls.
	at = time.Now().UTC()
	for i := range confirmArgs {
		if confirmArgs[i] == "--accepted-at" {
			confirmArgs[i+1] = at.Format(time.RFC3339Nano)
		}
	}
	completed := twoRoundJSON[app.TaskView](t, f.run(t, cli.ExitOK, confirmArgs...))
	if completed.ID != parent.ID || completed.Revision != parent.Revision+1 || completed.State != task.Completed || completed.SchemaVersion != 8 || completed.Completion != nil || completed.WorkflowBinding != nil || len(completed.Assignments) != 0 || len(completed.Progress.Remaining) != 0 || completed.GoalAggregateAcceptance == nil ||
		completed.GoalAggregateAcceptance.Version != 1 || completed.GoalAggregateAcceptance.ParentTaskRevision != parent.Revision || completed.GoalAggregateAcceptance.IntegrationTaskID != d.ID || completed.GoalAggregateAcceptance.ReviewDigest != review.Digest || !contract.ValidEvidenceDigest(completed.GoalAggregateAcceptance.DecisionDigest) || !completed.GoalAggregateAcceptance.AcceptedAt.Equal(at) || !contract.ValidEvidenceDigest(completed.GoalAggregateAcceptance.ReceiptRef.SHA256) {
		t.Fatal("exact dedicated aggregate parent state missing or fake Run", completed)
	}
	cold := twoRoundJSON[app.TaskView](t, f.run(t, cli.ExitOK, "task", "get", string(parent.ID)))
	if !reflect.DeepEqual(completed, cold) {
		t.Fatal("cold aggregate Task row changed")
	}
	page, e := svc.ListTasks(t.Context(), g.scope, app.TaskCatalogOptions{Limit: 100})
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, row := range page.Tasks {
		if row.ID == parent.ID {
			if found || row.Revision != 2 || row.State != task.Completed || row.SourceState != contract.TaskFactKnown || row.LatestRun != nil || row.WorkflowID != "" {
				t.Fatal("scope-aware catalog aggregate not exact", row)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("aggregate missing from scope-aware catalog")
	}
	if _, e = svc.TaskContext(t.Context(), g.scope, parent.ID); e == nil {
		t.Fatal("generic context falsely promoted aggregate")
	}
	if _, e = svc.TaskTimeline(t.Context(), g.scope, parent.ID, ""); e == nil {
		t.Fatal("generic timeline falsely promoted aggregate")
	}
	badScope := g.scope
	badScope.StateDir = filepath.Join(filepath.Dir(g.scope.StateDir), "alias-aggregate-state")
	if e = os.Symlink(g.scope.StateDir, badScope.StateDir); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.GetTask(t.Context(), badScope, parent.ID); e == nil {
		t.Fatal("state alias projected aggregate complete")
	}
	if _, e = svc.ReadGoalAggregateAcceptanceV1(t.Context(), badScope, parent.ID, 2, review.Digest, completed.GoalAggregateAcceptance.DecisionDigest); e == nil {
		t.Fatal("state alias passed dedicated cold")
	}
	if e = os.Remove(badScope.StateDir); e != nil {
		t.Fatal(e)
	}

	readArgs := []string{"task", "read-goal-aggregate-acceptance", string(parent.ID), "--result-revision", "2", "--expect-review-digest", review.Digest, "--expect-decision-digest", completed.GoalAggregateAcceptance.DecisionDigest}
	receipt := twoRoundJSON[app.GoalAggregateAcceptanceReceiptV1](t, f.run(t, cli.ExitOK, readArgs...))
	if !reflect.DeepEqual(receipt.Review, review) || receipt.DecisionDigest != completed.GoalAggregateAcceptance.DecisionDigest || !receipt.Decision.AcceptedAt.Equal(at) || !receipt.Decision.AllowComplete {
		t.Fatal("actual cold receipt mismatch", receipt)
	}
	directReceipt, e := svc.ReadGoalAggregateAcceptanceV1(t.Context(), g.scope, parent.ID, 2, review.Digest, receipt.DecisionDigest)
	if e != nil || !reflect.DeepEqual(receipt, directReceipt) {
		t.Fatal("actual direct cold mismatch", e)
	}
	// Receipt historical, not current workspace or reusable authority.
	if e = os.WriteFile(path, append(append([]byte{}, old...), []byte("\n// later synthetic workspace edit\n")...), 0600); e != nil {
		t.Fatal(e)
	}
	later := twoRoundJSON[app.GoalAggregateAcceptanceReceiptV1](t, f.run(t, cli.ExitOK, readArgs...))
	if !reflect.DeepEqual(receipt, later) {
		t.Fatal("later workspace change erased historical human decision")
	}
	originalCfg, e := os.ReadFile(f.config)
	if e != nil {
		t.Fatal(e)
	}
	// A dedicated historical read must not open currently malformed or missing
	// config, including the explicit (legacy fixture) --config path.
	if e = os.WriteFile(f.config, []byte("not: [valid"), 0600); e != nil {
		t.Fatal(e)
	}
	malformed := twoRoundJSON[app.GoalAggregateAcceptanceReceiptV1](t, f.run(t, cli.ExitOK, readArgs...))
	if !reflect.DeepEqual(receipt, malformed) {
		t.Fatal("malformed present config changed historical receipt")
	}
	if e = os.Remove(f.config); e != nil {
		t.Fatal(e)
	}
	removed := twoRoundJSON[app.GoalAggregateAcceptanceReceiptV1](t, f.run(t, cli.ExitOK, readArgs...))
	if !reflect.DeepEqual(receipt, removed) {
		t.Fatal("absent config changed historical receipt")
	}
	if e = os.WriteFile(f.config, originalCfg, 0600); e != nil {
		t.Fatal(e)
	}

	if e = os.WriteFile(path, old, 0600); e != nil {
		t.Fatal(e)
	}
	if out := f.run(t, cli.ExitFailed, confirmArgs...); len(out) != 0 {
		t.Fatal("aggregate completion replay wrote new receipt")
	}
	wrong := append([]string{}, readArgs...)
	wrong[len(wrong)-1] = "sha256:" + strings.Repeat("e", 64)
	if out := f.run(t, cli.ExitFailed, wrong...); len(out) != 0 {
		t.Fatal("wrong receipt digest accepted")
	}
	if _, _, e = (app.Service{}).ReadAcceptedTaskCriterion(t.Context(), g.scope, parent.ID, parent.Revision+1, "integration"); e == nil {
		t.Fatal("aggregate parent promoted to ordinary single-run memory source")
	}
	if !reflect.DeepEqual(before, g.journals(t, 12)) || f.counts() != counts || f.git(t, "rev-parse", "HEAD") != head {
		t.Fatal("parent aggregate acceptance dispatched or altered original facts")
	}
	for _, v := range children {
		if !reflect.DeepEqual(v, f.get(t, v.ID)) {
			t.Fatal("original child changed on parent completion", v.ID)
		}
	}
	q.read(t, originalClaims)
	t.Log("Actual four independent child Task/Workflow acceptances, one separate parent aggregate human decision, no parent Run/extra physical request; original 12 Journals, four child rows, original expired grant and Git intact. Historical parent receipt revalidated after later workspace edit; wrong lineage/last task/digest, no consent, stale D and replay stopped.")
	return receipt
}
