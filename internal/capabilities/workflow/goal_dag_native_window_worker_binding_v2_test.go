package workflow

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

func b412Witness(t *testing.T, created Event) *GoalDAGNativeWindowWorkerBindingV2 {
	t.Helper()
	w, e := NewGoalDAGNativeWindowWorkerBindingV2(created, b402Hash(t, "b412-attached-task", created.EventHash), b402Hash(t, "b412-attached-binding", created.EventHash))
	if e != nil {
		t.Fatal(e)
	}
	return &w
}

func TestB412ExactWindowWorkerWitness(t *testing.T) {
	d, _ := b402Raw(t, 1, nil, "")
	c, e := NewEvent(d, 1, GenesisHash)
	if e != nil {
		t.Fatal(e)
	}
	w := b412Witness(t, c)
	step := StepStartedPayload{StepID: "worker", Attempt: 1, RunID: w.WorkerRunID, CreationEventID: w.WorkerCreationEventID, ConfigFingerprint: w.WorkerConfigFingerprint, NativeWindowWorkerBindingV2: w}
	mk := func(raw []byte, seq uint64, prev string) (Event, error) {
		return NewEvent(EventDraft{WorkflowID: c.WorkflowID, WorkspaceHash: c.WorkspaceHash, Type: EventStepStarted, OccurredAt: c.OccurredAt, Payload: raw}, seq, prev)
	}
	raw := contract.MustEncodeRedactedJSON(step)
	start, e := mk(raw, 2, c.EventHash)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Project([]Event{c, start}); e != nil {
		t.Fatal(e)
	}
	for _, x := range []struct {
		name   string
		mutate func(*GoalDAGNativeWindowWorkerBindingV2)
	}{
		{"created id", func(w *GoalDAGNativeWindowWorkerBindingV2) { w.CreatedEventID += "x" }},
		{"marker", func(w *GoalDAGNativeWindowWorkerBindingV2) { w.WindowMarkerDigest = w.ClaimDigest }},
		{"prepared digest", func(w *GoalDAGNativeWindowWorkerBindingV2) { w.PreparedTaskDigest = w.AttachedTaskDigest }},
		{"attached revision", func(w *GoalDAGNativeWindowWorkerBindingV2) { w.AttachedRevision++ }},
		{"old attached digest", func(w *GoalDAGNativeWindowWorkerBindingV2) { w.AttachedTaskDigest = w.PreparedTaskDigest }},
		{"parent head", func(w *GoalDAGNativeWindowWorkerBindingV2) { w.ParentHead = w.ClaimEventHash }},
		{"wrong selection", func(w *GoalDAGNativeWindowWorkerBindingV2) { w.WindowSelectionDigest = w.ChildPreparedSelectionDigest }},
		{"wrong role", func(w *GoalDAGNativeWindowWorkerBindingV2) { w.ReviewerCoordinateDigest = w.WorkerCoordinateDigest }},
		{"wrong child scope", func(w *GoalDAGNativeWindowWorkerBindingV2) { w.ChildPhysicalScopeDigest = w.ClaimDigest }},
		{"wrong grant", func(w *GoalDAGNativeWindowWorkerBindingV2) { w.GrantDigest = w.ParentMandateDigest }},
	} {
		t.Run(x.name, func(t *testing.T) {
			bad := *w
			x.mutate(&bad)
			bad.Digest, _ = bad.ExpectedDigestV2()
			s := step
			s.NativeWindowWorkerBindingV2 = &bad
			ev, e := mk(contract.MustEncodeRedactedJSON(s), 2, c.EventHash)
			if e == nil {
				if _, e = Project([]Event{c, ev}); e == nil {
					t.Fatal("rehashed witness admitted")
				}
			}
		})
	}
	var fields map[string]json.RawMessage
	if e = json.Unmarshal(raw, &fields); e != nil {
		t.Fatal(e)
	}
	for _, x := range []struct {
		name string
		raw  []byte
	}{
		{"null", []byte(strings.Replace(string(raw), string(fields[nativeWindowWorkerBindingFieldV2]), "null", 1))},
		{"alias", []byte(strings.Replace(string(raw), nativeWindowWorkerBindingFieldV2, strings.ToUpper(nativeWindowWorkerBindingFieldV2), 1))},
		{"duplicate", []byte(strings.TrimSuffix(string(raw), "}") + ",\"" + nativeWindowWorkerBindingFieldV2 + "\":" + string(fields[nativeWindowWorkerBindingFieldV2]) + "}")},
	} {
		t.Run(x.name, func(t *testing.T) {
			if _, e := mk(x.raw, 2, c.EventHash); e == nil {
				t.Fatal("raw marker admitted")
			}
		})
	}
	if _, e = mk(raw, 3, start.EventHash); e == nil {
		t.Fatal("later marker admitted")
	}
	legacy := start
	legacy.SchemaVersion = 0
	legacy.EventHash, _ = ComputeEventHash(legacy)
	if _, e = Project([]Event{c, legacy}); e == nil {
		t.Fatal("legacy schema marker admitted")
	}
}

func TestB412MalformedCreatedIdentityAndPlainLegacyChain(t *testing.T) {
	d, _ := b402Raw(t, 1, nil, "")
	c, e := NewEvent(d, 1, GenesisHash)
	if e != nil {
		t.Fatal(e)
	}
	w := b412Witness(t, c)
	c.EventID = "malformed_original"
	c.EventHash, e = ComputeEventHash(c)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = NewGoalDAGNativeWindowWorkerBindingV2(c, w.AttachedTaskDigest, w.AttachedBindingDigest); e == nil {
		t.Fatal("malformed Created identity accepted")
	}
	w.CreatedEventID = c.EventID
	w.CreatedEventHash = c.EventHash
	w.Digest, e = w.ExpectedDigestV2()
	if e != nil {
		t.Fatal(e)
	}
	step := StepStartedPayload{StepID: "worker", Attempt: 1, RunID: w.WorkerRunID, CreationEventID: w.WorkerCreationEventID, ConfigFingerprint: w.WorkerConfigFingerprint, NativeWindowWorkerBindingV2: w}
	start, e := NewEvent(EventDraft{WorkflowID: c.WorkflowID, WorkspaceHash: c.WorkspaceHash, Type: EventStepStarted, OccurredAt: c.OccurredAt, Payload: contract.MustEncodeRedactedJSON(step)}, 2, c.EventHash)
	if e != nil {
		t.Fatal(e)
	}
	if e = VerifyChain([]Event{c, start}); e == nil {
		t.Fatal("rehashed malformed Created identity admitted")
	}
	// VerifyChain has historically checked hashes and payloads, not whether
	// an ordinary first event is a creation. Keep that contract independent of Project.
	odd, e := NewEvent(EventDraft{WorkflowID: ID("wf_ordinary_legacy"), WorkspaceHash: c.WorkspaceHash, Type: EventStepStarted, OccurredAt: c.OccurredAt, Payload: []byte(`{"step_id":"one","steps":42}`)}, 1, GenesisHash)
	if e != nil {
		t.Fatal(e)
	}
	second, e := NewEvent(EventDraft{WorkflowID: odd.WorkflowID, WorkspaceHash: odd.WorkspaceHash, Type: EventStepStarted, OccurredAt: odd.OccurredAt, Payload: []byte(`{"step_id":"two"}`)}, 2, odd.EventHash)
	if e != nil {
		t.Fatal(e)
	}
	if e = VerifyChain([]Event{odd, second}); e != nil {
		t.Fatal("unmarked ordinary VerifyChain changed", e)
	}
	w.CreatedEventHash = odd.EventHash
	w.Digest, e = w.ExpectedDigestV2()
	if e != nil {
		t.Fatal(e)
	}
	start, e = NewEvent(EventDraft{WorkflowID: c.WorkflowID, WorkspaceHash: c.WorkspaceHash, Type: EventStepStarted, OccurredAt: c.OccurredAt, Payload: contract.MustEncodeRedactedJSON(step)}, 2, odd.EventHash)
	if e != nil {
		t.Fatal(e)
	}
	if e = VerifyChain([]Event{odd, start}); e == nil {
		t.Fatal("Window marker after non-schema12 admitted")
	}
}
