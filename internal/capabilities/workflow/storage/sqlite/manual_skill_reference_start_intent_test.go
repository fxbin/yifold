package sqlite

import (
	"encoding/json"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestManualReferenceSkillSQLiteSeparateColdChain(t *testing.T) {
	ctx := t.Context()
	store, e := Open(filepath.Join(t.TempDir(), "workflow.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	d, mark := manualSkillStorageDraft(t, "sha256:"+strings.Repeat("a", 64))
	var payload workflow.RunCreatedPayload
	if e = json.Unmarshal(d.Payload, &payload); e != nil {
		t.Fatal(e)
	}
	mark.ReferencePath = "references/guide.md"
	mark.ReferenceSHA256 = "sha256:" + strings.Repeat("f", 64)
	mark.ReferenceBytes = 19
	payload.ManualSkillStartIntent = nil
	payload.ManualSkillReferenceStartIntent = mark
	d.Payload = contract.MustEncodeRedactedJSON(payload)
	first, e := store.Append(ctx, 0, d)
	if e != nil || first.SchemaVersion != workflow.ManualSkillReferenceStartIntentEventSchemaV1 {
		t.Fatal("new schema11 append failed", e)
	}
	second, e := store.Append(ctx, 1, workflow.EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: workflow.EventWorkflowPaused, Payload: contract.MustEncodeRedactedJSON(workflow.ControlPayload{Reason: "explicit pause"})})
	if e != nil || second.SchemaVersion != workflow.SchemaVersion {
		t.Fatal("new creation subsequent normal event failed", e)
	}
	events, e := store.Load(ctx, d.WorkflowID)
	view, pe := workflow.Project(events)
	if e != nil || pe != nil || !reflect.DeepEqual(events, []workflow.Event{first, second}) || !reflect.DeepEqual(view.ManualSkillStartIntent, mark) || !view.Paused {
		t.Fatal("cold new schema exact chain lost", e, pe)
	}
	if e := store.Check(ctx); e != nil {
		t.Fatal("new ordinary creation check failed", e)
	}
}
