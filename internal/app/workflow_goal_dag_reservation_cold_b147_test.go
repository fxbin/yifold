//go:build darwin || linux

package app

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
)

func TestGoalDAGGenericReservationProbeNoSidecarsB147(t *testing.T) {
	f := newGoalDAGPreparedMatchFixtureV1(t)
	p, e := goalDAGPreparedWorkflowPayloadV1(f.current, f.definition, f.child.Config, f.witness, f.coords)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	d := workflow.EventDraft{WorkflowID: workflow.GoalDAGClaimWorkflowIDV1(p.GoalDAGClaimIntent.ClaimDigest), WorkspaceHash: f.current.WorkspaceHash, Type: workflow.EventRunCreated, OccurredAt: time.Now().UTC(), Payload: raw}
	path := workflowDBPath(f.child.StateDir, f.current.WorkspaceHash)
	info, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = workflowsqlite.AppendGoalDAGClaimCreatedV1(t.Context(), path, info, d, f.definition); e != nil {
		t.Fatal(e)
	}
	before := goalDAGSnapshotV1(t, f.child)
	if e = rejectTaskParallelReservationV2(t.Context(), f.child.StateDir, f.current.WorkspaceHash, f.coords.RunID); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Fatalf("reserved first Worker generic probe not rejected: %v", e)
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.child)) {
		t.Fatalf("generic negative probe mutated child DB/sidecars")
	}
}
