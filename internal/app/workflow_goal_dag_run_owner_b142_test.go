package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

func TestGoalDAGStoredRunLinkCannotDowngradeB142(t *testing.T) {
	state := t.TempDir()
	hash := "sha256:" + strings.Repeat("a", 64)
	for _, id := range []workflow.ID{workflow.ID(workflow.GoalDAGClaimWorkflowIDPrefixV1 + strings.Repeat("b", 64)), workflow.ID(workflow.GoalDAGClaimWorkflowIDPrefixV1 + "damaged"), workflow.ID("wf_ordinary")} {
		raw, e := json.Marshal(workflowRunLink{WorkflowID: string(id), StepID: "worker"})
		if e != nil {
			t.Fatal(e)
		}
		store := artifact.Store{Root: manifestArtifactRoot(state, hash)}
		ref, e := store.Put(raw, workflowRunLinkMediaType)
		if e != nil {
			t.Fatal(e)
		}
		payload, e := json.Marshal(map[string]any{"task": "synthetic read only", "workspace": "synthetic scope", "task_ref": ref})
		if e != nil {
			t.Fatal(e)
		}
		ev, e := domain.NewEvent(domain.EventDraft{RunID: domain.NewRunID(), WorkspaceHash: hash, Type: domain.EventRunCreated, EventID: domain.NewID("evt"), OccurredAt: time.Now().UTC(), Payload: payload}, 1, domain.GenesisHash)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = os.Lstat(workflowDBPath(state, hash)); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("fixture unexpectedly has Workflow DB", e)
		}
		e = rejectTaskParallelControlEventsV2(state, hash, []domain.Event{ev})
		if workflow.IsGoalDAGClaimWorkflowIDV1(id) && !errors.Is(e, ErrWorkflowRunControlled) {
			t.Fatalf("DAG run link downgraded: %v", e)
		}
		if id == "wf_ordinary" && e != nil {
			t.Fatal("ordinary link behavior changed", e)
		}
		if _, e = os.Lstat(filepath.Dir(workflowDBPath(state, hash))); e != nil {
			t.Fatal(e)
		}
	}
}
