package sqlite

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/domain"
)

func dagPreparedFixtureV1(t *testing.T) (*Store, string, task.Task) {
	t.Helper()
	store, path, original, b := dagChildFixtureV1(t)
	candidate := original
	if err := candidate.PrepareGoalDAGClaimV1(b); err != nil {
		t.Fatal(err)
	}
	candidate.UpdatedAt = time.Unix(2, 0).UTC()
	if err := store.CommitGoalDAGClaimPreparationV1(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	prepared, assign, err := store.Read(t.Context(), original.ID)
	if err != nil || len(assign) != 0 || prepared.WorkflowBinding.Attached {
		t.Fatal(prepared, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	existing, err := OpenExistingPinned(t.Context(), path, info)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = existing.Close() })
	return existing, path, prepared
}
func dagAttachmentFixtureV1(t *testing.T, prepared task.Task) task.GoalDAGClaimAttachmentV1 {
	t.Helper()
	td, err := task.GoalDAGPreparedTaskDigestV1(prepared)
	if err != nil {
		t.Fatal(err)
	}
	bd, err := task.GoalDAGPreparedBindingDigestV1(*prepared.WorkflowBinding)
	if err != nil {
		t.Fatal(err)
	}
	existingTask, err := canonicaljson.Fingerprint("yifold.goal-dag.prepared-task.v1", prepared)
	if err != nil || existingTask != td {
		t.Fatal("B131 prepared digest framing drift", err)
	}
	existingBinding, err := canonicaljson.Fingerprint("yifold.goal-dag.claim-binding.v1", *prepared.WorkflowBinding)
	if err != nil || existingBinding != bd {
		t.Fatal("B131 binding digest framing drift", err)
	}
	// Synthetic exact reference only. Real App must validate actual schema12 event,
	// definition, live grant and marker; this fixture does not create a Workflow.
	return task.GoalDAGClaimAttachmentV1{Version: 1, PreparedRevision: prepared.Revision, PreparedUpdatedAt: prepared.UpdatedAt, PreparedTaskDigest: td, BindingDigest: bd, CreatedSequence: 1, CreatedAt: time.Unix(3, 0).UTC(), CreatedEventID: domain.NewID("wfe"), CreatedEventHash: strings.TrimPrefix(dagChildSHA("synthetic created"), "sha256:"), CreatedMarkerDigest: dagChildSHA("synthetic marker"), SessionID: domain.NewID("session"), WorkerRunID: string(domain.NewRunID()), WorkerCreationEventID: domain.NewID("evt"), WorkerConfigFingerprint: dagChildSHA("derived worker config")}
}
func dagAttachedCandidateV1(t *testing.T, prepared task.Task, a task.GoalDAGClaimAttachmentV1) task.Task {
	t.Helper()
	candidate := prepared
	if err := candidate.AttachGoalDAGClaimV1(a); err != nil {
		t.Fatal(err)
	}
	candidate.UpdatedAt = time.Unix(4, 0).UTC()
	return candidate
}
func TestGoalDAGAttachmentCASV1OriginalPreparedOnly(t *testing.T) {
	store, path, prepared := dagPreparedFixtureV1(t)
	ctx := t.Context()
	pRaw, err := json.Marshal(prepared)
	if err != nil || bytes.Contains(pRaw, []byte("attachment_v1")) {
		t.Fatal("old prepared JSON changed", err)
	}
	a := dagAttachmentFixtureV1(t, prepared)
	candidate := dagAttachedCandidateV1(t, prepared, a)
	if candidate.Revision != prepared.Revision || !candidate.WorkflowBinding.Attached || prepared.WorkflowBinding.Attached || prepared.WorkflowBinding.GoalDAGClaim.Attachment != nil || *candidate.WorkflowBinding.GoalDAGClaim.Attachment != a {
		t.Fatal("candidate aliased prepared row")
	}
	a.PreparedTaskDigest = dagChildSHA("caller mutation")
	if candidate.WorkflowBinding.GoalDAGClaim.Attachment.PreparedTaskDigest == a.PreparedTaskDigest {
		t.Fatal("attachment pointer alias")
	}
	if err := store.Commit(ctx, candidate, nil); !errors.Is(err, task.ErrConflict) {
		t.Fatal("ordinary commit accepted", err)
	}
	bare := prepared
	if err := bare.AttachWorkflow(); !errors.Is(err, task.ErrTransition) {
		t.Fatal("generic attach accepted", err)
	}
	if err := store.CommitGoalDAGClaimAttachmentV1(ctx, candidate); err != nil {
		t.Fatal(err)
	}
	saved, assign, err := store.Read(ctx, prepared.ID)
	if err != nil || len(assign) != 0 || saved.Revision != prepared.Revision+1 || saved.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || saved.State != task.Active || saved.Completion != nil || !saved.WorkflowBinding.Attached || saved.ValidateSchema() != nil {
		t.Fatal(saved, err)
	}
	if saved.WorkflowBinding.WorkflowID != prepared.WorkflowBinding.WorkflowID || !reflect.DeepEqual(saved.Definition, prepared.Definition) || !reflect.DeepEqual(saved.Progress, prepared.Progress) {
		t.Fatal("attachment replaced original Task or definition")
	}
	if err := store.CommitGoalDAGClaimAttachmentV1(ctx, candidate); !errors.Is(err, task.ErrConflict) {
		t.Fatal("repeat attachment accepted", err)
	}
	if err := store.Commit(ctx, saved, nil); !errors.Is(err, task.ErrConflict) {
		t.Fatal("generic rewrite attached row", err)
	}
	if err := store.Create(ctx, saved); !errors.Is(err, task.ErrConflict) {
		t.Fatal("generic create attached row", err)
	}
	if err := saved.AttachWorkflow(); !errors.Is(err, task.ErrTransition) {
		t.Fatal("generic attach after dedicated CAS", err)
	}
	if err := saved.Transition(task.Paused, nil); !errors.Is(err, task.ErrTransition) {
		t.Fatal("generic transition attached row", err)
	}
	if err := saved.RecordProgress(task.Progress{Summary: "wrong path"}); !errors.Is(err, task.ErrTransition) {
		t.Fatal("generic progress attached row", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	cold, a2, err := ReadColdTask(ctx, path, prepared.ID)
	if err != nil || len(a2) != 0 || !reflect.DeepEqual(cold, saved) {
		t.Fatal("cold attached reference drift", err)
	}
}

func TestGoalDAGAttachmentCASV1RejectsDriftAndForgery(t *testing.T) {
	store, _, prepared := dagPreparedFixtureV1(t)
	a := dagAttachmentFixtureV1(t, prepared)
	for _, row := range []struct {
		name   string
		change func(*task.GoalDAGClaimAttachmentV1)
	}{
		{"wrong prepared digest", func(v *task.GoalDAGClaimAttachmentV1) { v.PreparedTaskDigest = dagChildSHA("wrong") }},
		{"wrong binding digest", func(v *task.GoalDAGClaimAttachmentV1) { v.BindingDigest = dagChildSHA("wrong") }},
		{"wrong prepared rev", func(v *task.GoalDAGClaimAttachmentV1) { v.PreparedRevision++ }},
		{"wrong previous time", func(v *task.GoalDAGClaimAttachmentV1) { v.PreparedUpdatedAt = v.PreparedUpdatedAt.Add(time.Second) }},
		{"wrong creation time", func(v *task.GoalDAGClaimAttachmentV1) { v.CreatedAt = v.PreparedUpdatedAt.Add(-time.Second) }},
		{"wrong created seq", func(v *task.GoalDAGClaimAttachmentV1) { v.CreatedSequence++ }},
		{"wrong raw head", func(v *task.GoalDAGClaimAttachmentV1) { v.CreatedEventHash = dagChildSHA("prefixed") }},
		{"wrong marker digest", func(v *task.GoalDAGClaimAttachmentV1) { v.CreatedMarkerDigest = "invalid" }},
		{"wrong session", func(v *task.GoalDAGClaimAttachmentV1) { v.SessionID = "wrong" }},
		{"wrong run", func(v *task.GoalDAGClaimAttachmentV1) { v.WorkerRunID = "wrong" }},
		{"wrong creation ID", func(v *task.GoalDAGClaimAttachmentV1) { v.WorkerCreationEventID = "wrong" }},
		{"wrong derived config", func(v *task.GoalDAGClaimAttachmentV1) { v.WorkerConfigFingerprint = "wrong" }},
	} {
		t.Run(row.name, func(t *testing.T) {
			bad := a
			row.change(&bad)
			candidate := prepared
			if err := candidate.AttachGoalDAGClaimV1(bad); !errors.Is(err, task.ErrConflict) || !reflect.DeepEqual(candidate, prepared) {
				t.Fatal("invalid marker candidate accepted", err)
			}
		})
	}
	for _, row := range []struct {
		name   string
		change func(*task.Task)
	}{
		{"original task mutation", func(v *task.Task) { v.Definition.Goal = "foreign goal" }},
		{"original binding mutation", func(v *task.Task) { v.WorkflowBinding.MaxModelRequests++ }},
		{"removed attachment", func(v *task.Task) { v.WorkflowBinding.GoalDAGClaim.Attachment = nil }},
		{"old updated time", func(v *task.Task) { v.UpdatedAt = prepared.UpdatedAt }},
		{"wrong revision", func(v *task.Task) { v.Revision-- }},
		{"generic downgrade", func(v *task.Task) { v.SchemaVersion = task.SchemaVersion }},
	} {
		t.Run(row.name, func(t *testing.T) {
			candidate := dagAttachedCandidateV1(t, prepared, a)
			row.change(&candidate)
			if err := store.CommitGoalDAGClaimAttachmentV1(t.Context(), candidate); err == nil {
				t.Fatal("drifted CAS accepted")
			}
		})
	}
	orig, assignment, err := store.Read(t.Context(), prepared.ID)
	if err != nil || len(assignment) != 0 || !reflect.DeepEqual(orig, prepared) {
		t.Fatal("failed CAS changed prepared facts")
	}
}

func TestGoalDAGAttachmentCASV1RejectsSchemaAndAssignment(t *testing.T) {
	for _, name := range []string{"extra trigger", "noncanonical prepared", "existing assignment"} {
		t.Run(name, func(t *testing.T) {
			store, _, prepared := dagPreparedFixtureV1(t)
			candidate := dagAttachedCandidateV1(t, prepared, dagAttachmentFixtureV1(t, prepared))
			switch name {
			case "extra trigger":
				if _, err := store.db.Exec(`CREATE TRIGGER extra AFTER UPDATE ON tasks BEGIN SELECT 1; END`); err != nil {
					t.Fatal(err)
				}
			case "noncanonical prepared":
				raw, err := json.MarshalIndent(prepared, "", " ")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := store.db.Exec(`UPDATE tasks SET body=? WHERE id=?`, raw, prepared.ID); err != nil {
					t.Fatal(err)
				}
			case "existing assignment":
				if _, err := store.db.Exec(`INSERT INTO assignments(task_id,id,run_id,task_revision,body) VALUES(?,?,?,?,?)`, prepared.ID, "synthetic-assignment", string(domain.NewRunID()), prepared.Revision-1, []byte(`{}`)); err != nil {
					t.Fatal(err)
				}
			}
			var rev uint64
			var before []byte
			if err := store.db.QueryRow(`SELECT revision,body FROM tasks WHERE id=?`, prepared.ID).Scan(&rev, &before); err != nil {
				t.Fatal(err)
			}
			if err := store.CommitGoalDAGClaimAttachmentV1(t.Context(), candidate); err == nil {
				t.Fatal("unsafe store accepted")
			}
			var after []byte
			var afterRev uint64
			if err := store.db.QueryRow(`SELECT revision,body FROM tasks WHERE id=?`, prepared.ID).Scan(&afterRev, &after); err != nil || rev != afterRev || !bytes.Equal(before, after) {
				t.Fatal("failed CAS mutated original row", err)
			}
		})
	}
}

func TestGoalDAGAttachmentCASV1ConcurrentOneWinner(t *testing.T) {
	store, path, prepared := dagPreparedFixtureV1(t)
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := OpenExistingPinned(t.Context(), path, info)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	a := dagAttachmentFixtureV1(t, prepared)
	b := a
	b.CreatedEventHash = strings.TrimPrefix(dagChildSHA("another synthetic creation"), "sha256:")
	b.CreatedEventID = domain.NewID("wfe")
	one := dagAttachedCandidateV1(t, prepared, a)
	two := dagAttachedCandidateV1(t, prepared, b)
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() { <-start; results <- store.CommitGoalDAGClaimAttachmentV1(t.Context(), one) }()
	go func() { <-start; results <- second.CommitGoalDAGClaimAttachmentV1(t.Context(), two) }()
	close(start)
	success := 0
	for i := 0; i < 2; i++ {
		if <-results == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatal("dedicated attachment CAS winners", success)
	}
	current, assigned, err := store.Read(t.Context(), prepared.ID)
	if err != nil || len(assigned) != 0 || current.Revision != prepared.Revision+1 || current.WorkflowBinding.GoalDAGClaim.Attachment == nil {
		t.Fatal(current, err)
	}
	marker := *current.WorkflowBinding.GoalDAGClaim.Attachment
	if marker != a && marker != b {
		t.Fatal("unexpected committed marker")
	}
}

func TestGoalDAGAttachmentCASV1ColdRejectsDamagedAttachedReceipt(t *testing.T) {
	for _, name := range []string{"removed attachment", "noncanonical alias", "bad prepared digest", "invalid Worker identity"} {
		t.Run(name, func(t *testing.T) {
			store, path, prepared := dagPreparedFixtureV1(t)
			candidate := dagAttachedCandidateV1(t, prepared, dagAttachmentFixtureV1(t, prepared))
			if err := store.CommitGoalDAGClaimAttachmentV1(t.Context(), candidate); err != nil {
				t.Fatal(err)
			}
			current, _, err := store.Read(t.Context(), prepared.ID)
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "removed attachment":
				current.WorkflowBinding.GoalDAGClaim.Attachment = nil
			case "bad prepared digest":
				current.WorkflowBinding.GoalDAGClaim.Attachment.PreparedTaskDigest = dagChildSHA("wrong")
			case "invalid Worker identity":
				current.WorkflowBinding.GoalDAGClaim.Attachment.WorkerRunID = "bad"
			}
			raw, err := json.Marshal(current)
			if err != nil {
				t.Fatal(err)
			}
			if name == "noncanonical alias" {
				raw = bytes.Replace(raw, []byte(`"attachment_v1"`), []byte(`"Attachment_V1"`), 1)
			}
			if _, err := store.db.Exec(`UPDATE tasks SET body=? WHERE id=?`, raw, current.ID); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := ReadColdTask(t.Context(), path, current.ID); err == nil {
				t.Fatal("damaged attached receipt accepted")
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("cold read rewrote corrupt receipt", err)
			}
		})
	}
}
