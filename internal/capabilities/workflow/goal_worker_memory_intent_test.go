package workflow

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func goalMemoryIntentDigest(ch string) string { return "sha256:" + strings.Repeat(ch, 64) }

func goalMemoryIntentFixture() RunCreatedPayload {
	id := domain.NewID("task")
	return RunCreatedPayload{
		Steps: []StepSpec{
			{ID: "worker", Kind: StepKindExecute, Index: 0, MaxAttempts: 1},
			{ID: "program", Kind: StepKindVerify, Index: 1, MaxAttempts: 1},
			{ID: "review", Kind: StepKindReview, Index: 2, MaxAttempts: 1},
			{ID: "accept", Kind: StepKindAccept, Index: 3, MaxAttempts: 1},
		},
		PlanSHA256: goalMemoryIntentDigest("a"), ConfigFingerprint: goalMemoryIntentDigest("b"),
		AuthorizationSource: TaskWorkflowAuthorization, TaskID: id, SessionID: domain.NewID("session"),
		Definition: &DefinitionRef{ID: DefinitionID("wfl_task_plan_" + id), Revision: 1,
			Artifact: contract.Ref{SHA256: goalMemoryIntentDigest("c"), Bytes: 128, MediaType: "application/json"}},
		GoalWorkerMemoryIntent: &GoalWorkerMemoryIntentV1{PreparedRevision: 2, GoalSequenceDigest: goalMemoryIntentDigest("d"),
			ReferenceDigest: goalMemoryIntentDigest("e"), MaterialSHA256: goalMemoryIntentDigest("f"), MaterialBytes: 512},
	}
}

func goalMemoryIntentDraft(t *testing.T, created RunCreatedPayload) EventDraft {
	t.Helper()
	// Same redacted production encoding used by ordinary App Workflow creation.
	return EventDraft{WorkflowID: NewID(), WorkspaceHash: goalMemoryIntentDigest("1"), Type: EventRunCreated,
		Payload: contract.MustEncodeRedactedJSON(created)}
}

func goalMemoryIntentRehash(t *testing.T, event Event) Event {
	t.Helper()
	digest, err := ComputeEventHash(event)
	if err != nil {
		t.Fatal(err)
	}
	event.EventHash = digest
	return event
}

func TestGoalWorkerMemoryIntentCreationOnlySchema8(t *testing.T) {
	p := goalMemoryIntentFixture()
	d := goalMemoryIntentDraft(t, p)
	first, err := NewEvent(d, 1, "")
	if err != nil || first.SchemaVersion != GoalWorkerMemoryIntentEventSchemaV1 || SchemaVersion != 1 {
		t.Fatalf("marked event schema or legacy constant: %v", err)
	}
	snapshot, err := Project([]Event{first})
	if err != nil || !reflect.DeepEqual(snapshot.GoalWorkerMemoryIntent, p.GoalWorkerMemoryIntent) ||
		snapshot.LastSeq != 1 || snapshot.ResumeIndex != 0 {
		t.Fatalf("marked first creation projection: %v", err)
	}
	pause := EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: EventWorkflowPaused,
		Payload: payload(t, ControlPayload{Reason: "synthetic pause before first dispatch"})}
	next, err := NewEvent(pause, 2, first.EventHash)
	if err != nil || next.SchemaVersion != SchemaVersion {
		t.Fatalf("ordinary post-marker event must retain schema1: %v", err)
	}
	snapshot, err = Project([]Event{first, next})
	if err != nil || !snapshot.Paused || !reflect.DeepEqual(snapshot.GoalWorkerMemoryIntent, p.GoalWorkerMemoryIntent) {
		t.Fatalf("marked continuation projection must preserve intent: %v", err)
	}
	// Plain and previous Host launch create original schema1 without any marker changes.
	legacy := p
	legacy.GoalWorkerMemoryIntent = nil
	legacy.HostLaunch = &HostLaunchRecordV1{PreparedRevision: 2, LaunchSHA256: goalMemoryIntentDigest("9")}
	old, err := NewEvent(goalMemoryIntentDraft(t, legacy), 1, "")
	if err != nil || old.SchemaVersion != 1 {
		t.Fatalf("old Host receipt unchanged: %v", err)
	}
	legacySnapshot, err := Project([]Event{old})
	if err != nil || legacySnapshot.GoalWorkerMemoryIntent != nil || !reflect.DeepEqual(legacySnapshot.HostLaunch, legacy.HostLaunch) {
		t.Fatalf("old Host launch should remain distinct: %v", err)
	}

	// Rehash corrupt shapes so failures do not rely on stale event hashes.
	for _, schema := range []uint32{0, 1, 2, 3, 4, 5, 6, 7, 9} {
		forged := first
		forged.SchemaVersion = schema
		if err := VerifyChain([]Event{goalMemoryIntentRehash(t, forged)}); err == nil {
			t.Fatalf("schema %d carrying marker was accepted", schema)
		}
	}
	plainAsMarked := old
	plainAsMarked.SchemaVersion = GoalWorkerMemoryIntentEventSchemaV1
	if err := VerifyChain([]Event{goalMemoryIntentRehash(t, plainAsMarked)}); err == nil {
		t.Fatal("schema8 without marker was accepted")
	}
	for _, schema := range []uint32{0, 2, 3, 4, 5, 6, 7, 8, 9} {
		bad := next
		bad.SchemaVersion = schema
		if err := VerifyChain([]Event{first, goalMemoryIntentRehash(t, bad)}); err == nil {
			t.Fatalf("non-schema1 subsequent event was accepted: %d", schema)
		}
	}
	if _, err := NewEvent(d, 2, first.EventHash); err == nil {
		t.Fatal("marked later creation accepted")
	}
	later := first
	later.Seq, later.PrevHash = 2, first.EventHash
	if err := VerifyChain([]Event{first, goalMemoryIntentRehash(t, later)}); err == nil {
		t.Fatal("marked non-genesis event accepted")
	}
	pause.Payload = json.RawMessage(`{"reason":"pause","goal_worker_memory_intent_v1":null}`)
	if _, err := NewEvent(pause, 2, first.EventHash); err == nil {
		t.Fatal("reserved marker on other event accepted")
	}
}

func TestGoalWorkerMemoryIntentRejectsInvalidMetadataAndSpecialScope(t *testing.T) {
	for name, mutate := range map[string]func(*RunCreatedPayload){
		"host": func(p *RunCreatedPayload) {
			p.HostLaunch = &HostLaunchRecordV1{PreparedRevision: 2, LaunchSHA256: goalMemoryIntentDigest("8")}
		},
		"task missing":            func(p *RunCreatedPayload) { p.TaskID = "" },
		"session missing":         func(p *RunCreatedPayload) { p.SessionID = "" },
		"session invalid":         func(p *RunCreatedPayload) { p.SessionID = "session_short" },
		"foreign auth":            func(p *RunCreatedPayload) { p.AuthorizationSource = "user:manual" },
		"wrong definition":        func(p *RunCreatedPayload) { p.Definition.ID = DefinitionID("wfl_task_" + p.TaskID) },
		"foreign definition":      func(p *RunCreatedPayload) { p.Definition.ID = DefinitionID("wfl_task_plan_" + domain.NewID("task")) },
		"foreign task artifact":   func(p *RunCreatedPayload) { p.Task = StepIO{Ref: "arbitrary"} },
		"retry":                   func(p *RunCreatedPayload) { p.Steps[0].MaxAttempts = 2 },
		"wrong step":              func(p *RunCreatedPayload) { p.Steps[3].ID = "approve" },
		"wrong stages":            func(p *RunCreatedPayload) { p.Steps = p.Steps[:3] },
		"prepared rev low":        func(p *RunCreatedPayload) { p.GoalWorkerMemoryIntent.PreparedRevision = 1 },
		"prepared rev high":       func(p *RunCreatedPayload) { p.GoalWorkerMemoryIntent.PreparedRevision = 1 << 53 },
		"sequence zero":           func(p *RunCreatedPayload) { p.GoalWorkerMemoryIntent.GoalSequenceDigest = goalMemoryIntentDigest("0") },
		"ref uppercase":           func(p *RunCreatedPayload) { p.GoalWorkerMemoryIntent.ReferenceDigest = goalMemoryIntentDigest("E") },
		"material malformed":      func(p *RunCreatedPayload) { p.GoalWorkerMemoryIntent.MaterialSHA256 = "sha256:short" },
		"material bytes zero":     func(p *RunCreatedPayload) { p.GoalWorkerMemoryIntent.MaterialBytes = 0 },
		"material bytes too many": func(p *RunCreatedPayload) { p.GoalWorkerMemoryIntent.MaterialBytes = 16385 },
	} {
		t.Run(name, func(t *testing.T) {
			p := goalMemoryIntentFixture()
			mutate(&p)
			if _, err := NewEvent(goalMemoryIntentDraft(t, p), 1, ""); err == nil {
				t.Fatal("invalid marked creation accepted")
			}
		})
	}
	for _, id := range []ID{"wf_schedule_foreign", "wf_task_parallel_v2_foreign", "not-a-workflow", ID("wf_reviewed_limit_" + strings.Repeat("0", 64))} {
		d := goalMemoryIntentDraft(t, goalMemoryIntentFixture())
		d.WorkflowID = id
		if _, err := NewEvent(d, 1, ""); err == nil {
			t.Fatalf("special/nonordinary workflow id accepted: %s", id)
		}
	}
	valid := goalMemoryIntentDraft(t, goalMemoryIntentFixture())
	raw := string(valid.Payload)
	// Exact schema8 typing rejects null, case/duplicate keys, unknown top-level/inner fields and fractional/coerced amounts.
	for _, malformed := range []string{
		strings.Replace(raw, `"goal_worker_memory_intent_v1":`, `"Goal_Worker_Memory_Intent_V1":`, 1),
		strings.TrimSuffix(raw, "}") + `,"goal_worker_memory_intent_v1":null}`,
		strings.Replace(raw, `"material_bytes":512`, `"material_bytes":512.0`, 1),
		strings.Replace(raw, `"material_bytes":512`, `"material_bytes":512,"arbitrary_body":"not permitted"`, 1),
		strings.Replace(raw, `"material_bytes":512`, `"material_bytes":512,"material_bytes":512`, 1),
		strings.TrimSuffix(raw, "}") + `,"arbitrary_outer":"not permitted"}`,
	} {
		d := valid
		d.Payload = json.RawMessage(malformed)
		if _, err := NewEvent(d, 1, ""); err == nil {
			t.Fatalf("nonexact schema8 payload accepted")
		}
	}
	nullMarker := goalMemoryIntentFixture()
	nullMarker.GoalWorkerMemoryIntent = nil
	d := goalMemoryIntentDraft(t, nullMarker)
	d.Payload = json.RawMessage(strings.TrimSuffix(string(d.Payload), "}") + `,"goal_worker_memory_intent_v1":null}`)
	if _, err := NewEvent(d, 1, ""); err == nil {
		t.Fatal("null marker cannot degrade to schema1")
	}
}
