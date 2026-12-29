package sqlite

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func dagChildSHA(s string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s))) }
func dagChildFixtureV1(t *testing.T) (*Store, string, task.Task, task.WorkflowBinding) {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "tasks.db")
	store, e := Open(t.Context(), path, false)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = store.Close() })
	original, e := task.New(dagChildSHA("workspace"), task.Definition{Goal: "Synthetic child", Criteria: []contract.AcceptanceCriterion{{ID: "child", Statement: "Check fixture", Required: true, Checks: []string{"check"}}}}, time.Unix(1, 0).UTC())
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Create(t.Context(), original); e != nil {
		t.Fatal(e)
	}
	digest, e := task.GoalDAGChildTaskDigestV1(original)
	if e != nil {
		t.Fatal(e)
	}
	claim := dagChildSHA("claim")
	ref := contract.Ref{SHA256: dagChildSHA("definition"), Bytes: 10, MediaType: "application/json"}
	d := &task.GoalDAGClaimBindingV1{Version: 1, GoalID: task.ID(domain.NewID("task")), GoalRevision: 1, ParentScopeDigest: dagChildSHA("parent scope"), ParentTaskDigest: dagChildSHA("parent task"), ParentAcceptanceDigest: dagChildSHA("parent acceptance"), GraphDigest: dagChildSHA("graph"), GrantDigest: dagChildSHA("grant"), NodeDigest: dagChildSHA("node"), ClaimDigest: claim, GoalCriterionID: "parent", ChildCriterionID: "child", ChildTaskID: original.ID, ChildTaskRevision: original.Revision, ChildTaskDigest: digest, ChildUpdatedAt: original.UpdatedAt, ChildWorkspaceHash: original.WorkspaceHash, ChildStateScopeHash: dagChildSHA("state"), ChildPhysicalScopeDigest: dagChildSHA("child scope"), ChildAcceptanceDigest: original.Definition.AcceptanceDigest, DefinitionID: "wfl_task_plan_" + string(original.ID), DefinitionRevision: 2, DefinitionArtifact: ref, PlanDigest: dagChildSHA("plan"), ConfigFingerprint: dagChildSHA("config"), MaxModelRequests: 5}
	b := task.WorkflowBinding{WorkflowID: task.GoalDAGClaimWorkflowIDV1(claim), PlanMode: task.GoalDAGClaimBindingModeV1, GoalDAGClaim: d, DefinitionID: d.DefinitionID, DefinitionRevision: d.DefinitionRevision, DefinitionArtifact: ref, ConfigFingerprint: d.ConfigFingerprint, AuthorizedRevision: original.Revision, ReviewedPlanDigest: d.PlanDigest, MaxModelRequests: d.MaxModelRequests}
	return store, path, original, b
}

func TestGoalDAGChildBindingCASV1(t *testing.T) {
	store, path, old, b := dagChildFixtureV1(t)
	ctx := t.Context()
	oldRaw, e := json.Marshal(old)
	if e != nil || bytes.Contains(oldRaw, []byte("goal_dag_claim_v1")) {
		t.Fatal("legacy emitted new field", e)
	}
	draft := old
	if e = draft.PrepareWorkflow(b); !errors.Is(e, task.ErrTransition) {
		t.Fatal("generic prepare accepted", e)
	}
	if e = draft.PrepareGoalDAGClaimV1(b); e != nil {
		t.Fatal(e)
	}
	originalClaim := b.GoalDAGClaim.ClaimDigest
	b.GoalDAGClaim.ClaimDigest = dagChildSHA("caller changed pointer")
	if draft.WorkflowBinding.GoalDAGClaim.ClaimDigest != originalClaim {
		t.Fatal("preparation alias changed frozen binding")
	}
	b.GoalDAGClaim.ClaimDigest = originalClaim
	draft.UpdatedAt = time.Unix(2, 0).UTC()
	if e = store.Commit(ctx, draft, nil); !errors.Is(e, task.ErrConflict) {
		t.Fatal("generic preparation committed", e)
	}
	if e = store.CommitGoalDAGClaimPreparationV1(ctx, draft); e != nil {
		t.Fatal(e)
	}
	saved, assign, e := store.Read(ctx, old.ID)
	if e != nil || len(assign) != 0 || saved.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || saved.Revision != old.Revision+1 || saved.WorkflowBinding.Attached || saved.ValidateSchema() != nil {
		t.Fatal("exact prepared row", e)
	}
	if e = store.Create(ctx, saved); !errors.Is(e, task.ErrConflict) {
		t.Fatal("prebound create accepted", e)
	}
	if e = saved.AttachWorkflow(); !errors.Is(e, task.ErrTransition) {
		t.Fatal("generic attach accepted", e)
	}
	if e = saved.RecordProgress(task.Progress{Summary: "not authorized"}); !errors.Is(e, task.ErrTransition) {
		t.Fatal("generic progress accepted", e)
	}
	if e = saved.Transition(task.Paused, nil); !errors.Is(e, task.ErrTransition) {
		t.Fatal("generic transition accepted", e)
	}
	if e = store.Commit(ctx, saved, nil); !errors.Is(e, task.ErrConflict) {
		t.Fatal("generic overwrite accepted", e)
	}
	if e = store.CommitGoalDAGClaimPreparationV1(ctx, saved); !errors.Is(e, task.ErrConflict) {
		t.Fatal("repeat prepare accepted", e)
	}
	for _, name := range []string{"drop", "downgrade", "mutate", "attach", "revision", "mode", "source", "foreign_plan", "old_goal", "parallel", "criterion", "old_acceptance"} {
		t.Run(name, func(t *testing.T) {
			bad := saved
			bb := *saved.WorkflowBinding
			dd := *bb.GoalDAGClaim
			bb.GoalDAGClaim = &dd
			bad.WorkflowBinding = &bb
			switch name {
			case "drop":
				bad.WorkflowBinding = nil
			case "downgrade":
				bad.SchemaVersion = task.SchemaVersion
			case "mutate":
				dd.ClaimDigest = dagChildSHA("changed")
			case "attach":
				bb.Attached = true
			case "revision":
				dd.ChildTaskRevision++
			case "mode":
				bb.PlanMode = ""
			case "source":
				bad.Progress.Summary = "changed"
			case "foreign_plan":
				bb.ReviewedPlanDigest = dagChildSHA("other plan")
			case "old_goal":
				bb.GoalSequenceDigest = dagChildSHA("old sequence")
			case "parallel":
				bb.GoalParallelBatch = &task.GoalParallelBatchBindingV1{}
			case "criterion":
				dd.ChildCriterionID = "other"
			case "old_acceptance":
				bad.WorkerDecisionThroughReviewAcceptance = &task.WorkerDecisionThroughReviewAcceptanceV1{}
			}
			if bad.ValidateSchema() == nil {
				t.Fatal("malformed claimed row accepted")
			}
			if e := store.Commit(ctx, bad, nil); !errors.Is(e, task.ErrConflict) {
				t.Fatal("tampered generic CAS admitted", e)
			}
		})
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	cold, a, e := ReadColdTask(ctx, path, old.ID)
	if e != nil || len(a) != 0 || cold.WorkflowBinding.GoalDAGClaim.ClaimDigest != b.GoalDAGClaim.ClaimDigest {
		t.Fatal("cold claimed receipt lost", e)
	}
	after, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("cold read changed database", e)
	}
}

func TestGoalDAGChildBindingSourceAndCodecV1(t *testing.T) {
	store, _, old, b := dagChildFixtureV1(t)
	ctx := t.Context()
	stale := old
	if e := stale.PrepareGoalDAGClaimV1(b); e != nil {
		t.Fatal(e)
	}
	changed := old
	changed.UpdatedAt = time.Unix(2, 0).UTC()
	assignment := task.Assignment{ID: "synthetic-assignment", Revision: old.Revision, RunID: "synthetic-run", SessionID: "synthetic-session", CreationEventID: "synthetic-created", ConfigFingerprint: b.ConfigFingerprint, CreatedAt: changed.UpdatedAt}
	if e := store.Commit(ctx, changed, &assignment); e != nil {
		t.Fatal(e)
	}
	if e := store.CommitGoalDAGClaimPreparationV1(ctx, stale); !errors.Is(e, task.ErrConflict) {
		t.Fatal("stale revision accepted", e)
	}
	current, _, e := store.Read(ctx, old.ID)
	if e != nil {
		t.Fatal(e)
	}
	// Build exact current shape; prior assignment must still block dedicated CAS.
	digest, e := task.GoalDAGChildTaskDigestV1(current)
	if e != nil {
		t.Fatal(e)
	}
	b.AuthorizedRevision = current.Revision
	b.GoalDAGClaim.ChildTaskRevision = current.Revision
	b.GoalDAGClaim.ChildTaskDigest = digest
	b.GoalDAGClaim.ChildUpdatedAt = current.UpdatedAt
	if e = current.PrepareGoalDAGClaimV1(b); e != nil {
		t.Fatal(e)
	}
	if e = store.CommitGoalDAGClaimPreparationV1(ctx, current); !errors.Is(e, task.ErrConflict) {
		t.Fatal("assigned source accepted", e)
	}
	// Old schema cannot silently accept even a null reserved member.
	raw, e := json.Marshal(old)
	if e != nil {
		t.Fatal(e)
	}
	oldWithReserved := append(append([]byte(nil), raw[:len(raw)-1]...), []byte(`,"workflow_binding":{"goal_dag_claim_v1":null}}`)...)
	if _, e = decodeTask(oldWithReserved, old.ID, old.Revision); e == nil {
		t.Fatal("old codec ignored new member")
	}
}

func TestGoalDAGChildBindingCanonicalCodecV1(t *testing.T) {
	store, _, old, b := dagChildFixtureV1(t)
	ctx := t.Context()
	draft := old
	if e := draft.PrepareGoalDAGClaimV1(b); e != nil {
		t.Fatal(e)
	}
	if e := store.CommitGoalDAGClaimPreparationV1(ctx, draft); e != nil {
		t.Fatal(e)
	}
	current, _, e := store.Read(ctx, old.ID)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(current)
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"extra_member", append(append([]byte(nil), raw[:len(raw)-1]...), []byte(`,"unreviewed":true}`)...)},
		{"duplicate_version", append(append([]byte(nil), raw[:len(raw)-1]...), []byte(`,"schema_version":9}`)...)},
		{"claim_alias", bytes.Replace(raw, []byte(`"goal_dag_claim_v1"`), []byte(`"GOAL_DAG_CLAIM_V1"`), 1)},
		{"noncanonical", append([]byte(" "), raw...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, e := decodeTask(tc.raw, current.ID, current.Revision); e == nil {
				t.Fatal("noncanonical claimed row accepted")
			}
		})
	}
	oldRaw, e := json.Marshal(old)
	if e != nil {
		t.Fatal(e)
	}
	for _, suffix := range []string{
		`,"workflow_binding":{"goal_dag_claim_v1":null},"workflow_binding":null}`,
		`,"workflow_binding":{"plan_mode":"goal-dag-claim-v1","plan_mode":""},"workflow_binding":null}`,
		`,"workflow_binding":{"GOAL_DAG_CLAIM_V1":null},"workflow_binding":null}`,
		`,"schema_version":9,"schema_version":1}`,
		`,"goal_dag_claim_v1":null}`,
	} {
		body := append(append([]byte(nil), oldRaw[:len(oldRaw)-1]...), []byte(suffix)...)
		if _, e := decodeTask(body, old.ID, old.Revision); e == nil {
			t.Fatal("old codec ignored reserved declaration", suffix)
		}
	}
	decoded, e := decodeTask(oldRaw, old.ID, old.Revision)
	if e != nil {
		t.Fatal(e)
	}
	recovered, e := json.Marshal(decoded)
	if e != nil || !bytes.Equal(oldRaw, recovered) {
		t.Fatal("ordinary legacy bytes changed", e)
	}
}

// Even an existing-only pinned open does not freeze later SQLite schema edits.
// The dedicated mutation must recheck schema inside the same CAS transaction.
func TestGoalDAGChildBindingTransactionSchemaV1(t *testing.T) {
	store, path, old, b := dagChildFixtureV1(t)
	ctx := t.Context()
	unrelated, e := task.New(old.WorkspaceHash, task.Definition{Goal: "Unrelated synthetic row", Criteria: []contract.AcceptanceCriterion{{ID: "other", Statement: "Other fixture", Required: true, Checks: []string{"check"}}}}, time.Unix(1, 0).UTC())
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Create(ctx, unrelated); e != nil {
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	info, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	pinned, e := OpenExistingPinned(ctx, path, info)
	if e != nil {
		t.Fatal(e)
	}
	defer pinned.Close()
	// Inject only on this temporary synthetic database after the strict open.
	if _, e = pinned.db.ExecContext(ctx, `CREATE TRIGGER unexpected_dag_tx_trigger AFTER UPDATE ON tasks BEGIN UPDATE tasks SET body=CAST('tainted' AS BLOB) WHERE id<>NEW.id; END`); e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	candidate := old
	if e = candidate.PrepareGoalDAGClaimV1(b); e != nil {
		t.Fatal(e)
	}
	if e = pinned.CommitGoalDAGClaimPreparationV1(ctx, candidate); !errors.Is(e, task.ErrConflict) {
		t.Fatal("unexpected schema after pinned open accepted by dedicated CAS", e)
	}
	after, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("rejected transaction changed original database", e)
	}
	actual, _, e := pinned.Read(ctx, old.ID)
	if e != nil || actual.WorkflowBinding != nil || actual.Revision != old.Revision {
		t.Fatal("original child changed", e)
	}
	other, _, e := pinned.Read(ctx, unrelated.ID)
	if e != nil || other.Revision != unrelated.Revision || other.Definition.Goal != unrelated.Definition.Goal {
		t.Fatal("unrelated row changed", e)
	}
}
