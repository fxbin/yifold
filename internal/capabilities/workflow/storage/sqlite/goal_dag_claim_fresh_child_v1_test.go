package sqlite

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
)

func TestGoalDAGClaimFreshChildV1(t *testing.T) {
	for _, name := range []string{"definition-only", "unrelated same workspace", "unrelated foreign workspace"} {
		t.Run(name, func(t *testing.T) {
			path, draft, definition := dagMarkerFixtureV1(t)
			if name != "definition-only" {
				s, err := Open(path)
				if err != nil {
					t.Fatal(err)
				}
				workspace := draft.WorkspaceHash
				if name == "unrelated foreign workspace" {
					workspace = dagMarkerDigestV1("f")
				}
				appendCreated(t, s, workflow.NewID(), workspace)
				if err = s.Close(); err != nil {
					t.Fatal(err)
				}
			}
			pin := coldWorkflowInfoV1(t, path)
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			event, err := AppendGoalDAGClaimCreatedV1(t.Context(), path, pin, draft, definition)
			if name == "definition-only" {
				if err != nil || event.Seq != 1 || event.SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 {
					t.Fatal(event, err)
				}
				return
			}
			if !errors.Is(err, workflow.ErrConflict) || event.EventID != "" {
				t.Fatal("existing unrelated Workflow history allowed", event.EventID, err)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("rejected history changed bytes or metadata")
			}
		})
	}
}
