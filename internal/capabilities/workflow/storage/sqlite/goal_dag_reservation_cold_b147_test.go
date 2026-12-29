package sqlite

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

func TestGoalDAGReservationAfterExactBindB147(t *testing.T) {
	path, draft, definition, head := firstWorkerFixtureV1(t)
	bound, e := AppendGoalDAGClaimFirstWorkerV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, definition)
	if e != nil {
		t.Fatal(e)
	}
	var start workflow.StepStartedPayload
	if e = json.Unmarshal(bound.Payload, &start); e != nil {
		t.Fatal(e)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	yes, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, domain.RunID(start.RunID))
	if e != nil || !yes {
		t.Fatalf("bound reservation missing: %v", e)
	}
	no, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, domain.NewRunID())
	if e != nil || no {
		t.Fatalf("unrelated identity rejected: %v", e)
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("cold postbind read changed files")
	}
	if e = RequireColdGoalDAGFirstWorkerReservationV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, head, domain.RunID(start.RunID), start.CreationEventID); !errors.Is(e, workflow.ErrConflict) {
		t.Fatalf("stale first marker reauthorized: %v", e)
	}
	// The persisted exact StepStarted row is the same owner, not a duplicate.
	// An externally corrupted extra row must never be interpreted as a negative.
	coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `UPDATE workflow_events SET payload_json=? WHERE workflow_id=? AND seq=2`, []byte("{}"), draft.WorkflowID)
	if _, e = HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, domain.NewRunID()); e == nil {
		t.Fatal("damaged own bind made scope available")
	}
}

func TestGoalDAGReservationColdFirstLegacyHotB147(t *testing.T) {
	for _, mode := range []string{"legacy", "corrupt", "DAG-hot"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "workflow.db")
			wh := dagMarkerDigestV1("a")
			if mode == "DAG-hot" {
				p, draft, body := dagMarkerFixtureV1(t)
				path = p
				wh = draft.WorkspaceHash
				if _, e := AppendGoalDAGClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft, body); e != nil {
					t.Fatal(e)
				}
			}
			s, e := Open(path)
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			id := workflow.NewID()
			appendCreated(t, s, id, wh)
			if mode == "corrupt" {
				if _, e = s.db.ExecContext(t.Context(), `UPDATE workflow_events SET payload_json=? WHERE workflow_id=?`, []byte("{}"), id); e != nil {
					t.Fatal(e)
				}
			}
			wal, e := os.Lstat(path + "-wal")
			if e != nil || wal.Size() == 0 {
				t.Fatal("not hot", e)
			}
			shm, e := os.Lstat(path + "-shm")
			if e != nil {
				t.Fatal("missing existing SHM", e)
			}
			got, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, wh, domain.NewRunID())
			if mode == "legacy" && (e != nil || got) {
				t.Fatalf("known old hot history lost compatibility: %v", e)
			}
			if mode != "legacy" && e == nil {
				t.Fatalf("ambiguous %s hot history permitted", mode)
			}
			afterWal, e := os.Lstat(path + "-wal")
			if e != nil || !os.SameFile(wal, afterWal) {
				t.Fatal("WAL identity changed")
			}
			afterShm, e := os.Lstat(path + "-shm")
			if e != nil || !os.SameFile(shm, afterShm) {
				t.Fatal("SHM identity changed")
			}
		})
	}
}
