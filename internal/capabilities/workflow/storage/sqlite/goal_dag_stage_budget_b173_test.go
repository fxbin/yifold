package sqlite

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
)

// Every variant binds its own exact raw definition bytes into the real
// standalone reserved storage creation and index. No Run or live authorization.
func b173StorageDefinitionFixture(t *testing.T, variant string) (string, workflow.EventDraft, []byte) {
	t.Helper()
	path, draft, raw := dagMarkerFixtureV1(t)
	if variant == "legacy absent" {
		return path, draft, raw
	}
	if variant == "null" {
		raw = []byte(strings.TrimSuffix(string(raw), "}") + `,"stage_model_budgets":null}`)
	} else {
		var d workflow.Definition
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		d.Nodes[0].CapabilityProfile = workflow.CapabilityProfileFileEditOnly
		d.StageModelBudgets = &workflow.TaskStageModelBudgetsV1{Worker: 1, Review: 3}
		if err := d.Validate(); err != nil {
			t.Fatal(err)
		}
		raw = contract.MustEncodeRedactedJSON(d)
		needle := `"stage_model_budgets":` + string(contract.MustEncodeRedactedJSON(d.StageModelBudgets))
		if !strings.Contains(string(raw), needle) {
			t.Fatal("missing canonical fixture member")
		}
		replacement := needle
		switch variant {
		case "canonical":
		case "alias":
			replacement = strings.Replace(needle, "stage_model_budgets", "STAGE_MODEL_BUDGETS", 1)
		case "duplicate":
			replacement = needle + "," + needle
		case "nested duplicate":
			replacement = `"stage_model_budgets":{"review":3,"worker":1,"worker":1}`
		case "positive then null":
			replacement = needle + `,"stage_model_budgets":null`
		case "noncanonical":
			raw = append(raw, ' ')
		default:
			t.Fatal("unsupported fixture")
		}
		raw = []byte(strings.Replace(string(raw), needle, replacement, 1))
	}
	var p workflow.RunCreatedPayload
	if err := json.Unmarshal(draft.Payload, &p); err != nil {
		t.Fatal(err)
	}
	p.Definition.Artifact.SHA256 = fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
	p.Definition.Artifact.Bytes = int64(len(raw))
	p.PlanSHA256 = workflow.GoalDAGClaimPlanSHA256V1(p.Steps, p.Definition.Artifact.SHA256, p.ConfigFingerprint)
	coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, "UPDATE workflow_definitions SET artifact_sha256=?,artifact_bytes=?", p.Definition.Artifact.SHA256, p.Definition.Artifact.Bytes)
	draft.Payload = mustPayload(t, p)
	return path, draft, raw
}

func TestB173GoalDAGStorageExactRawStageBudget(t *testing.T) {
	for _, variant := range []string{"legacy absent", "canonical", "null", "alias", "duplicate", "nested duplicate", "positive then null", "noncanonical"} {
		t.Run(variant, func(t *testing.T) {
			path, draft, raw := b173StorageDefinitionFixture(t, variant)
			pin := coldWorkflowInfoV1(t, path)
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			e, err := AppendGoalDAGClaimCreatedV1(t.Context(), path, pin, draft, raw)
			if variant == "legacy absent" || variant == "canonical" {
				if err != nil || e.Seq != 1 {
					t.Fatal("original reviewed definition not accepted", e, err)
				}
				chain, err := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &ColdWorkflowHeadV1{Sequence: 1, EventHash: e.EventHash})
				if err != nil || len(chain.Events) != 1 || chain.Snapshot.GoalDAGClaimIntent == nil || chain.Snapshot.Finished {
					t.Fatal("unexpected creation projection", chain, err)
				}
				return
			}
			if !errors.Is(err, workflow.ErrConflict) {
				t.Errorf("noncanonical explicit member accepted by real reserved creation: seq=%d err=%v", e.Seq, err)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Error("rejected raw definition changed original storage")
			}
		})
	}
}
