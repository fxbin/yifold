package workflow

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func newGoalDAGCreationFixtureV1(t *testing.T) RunCreatedPayload {
	t.Helper()
	p := goalMemoryIntentFixture()
	p.GoalWorkerMemoryIntent = nil
	p.Steps[1].Inputs = []string{"worker"}
	p.GoalDAGClaimIntent = &GoalDAGClaimIntentV1{Version: 1, GoalID: domain.NewID("task"), GoalRevision: 1, ParentScopeDigest: goalMemoryIntentDigest("1"), GraphDigest: goalMemoryIntentDigest("2"), GrantDigest: goalMemoryIntentDigest("3"), NodeDigest: goalMemoryIntentDigest("4"), ClaimDigest: goalMemoryIntentDigest("5"), GoalCriterionID: "parent", ChildCriterionID: "child", ChildTaskID: p.TaskID, ChildTaskRevision: 1, PreparedRevision: 2, PreparedTaskDigest: goalMemoryIntentDigest("6"), BindingDigest: goalMemoryIntentDigest("7"), ChildPhysicalScopeDigest: goalMemoryIntentDigest("8"), ReviewedPlanDigest: goalMemoryIntentDigest("9"), MaxModelRequests: 4, WorkerRunID: string(domain.NewRunID()), WorkerCreationEventID: domain.NewID("evt"), WorkerConfigFingerprint: goalMemoryIntentDigest("a")}
	p.PlanSHA256 = GoalDAGClaimPlanSHA256V1(p.Steps, p.Definition.Artifact.SHA256, p.ConfigFingerprint)
	return p
}
func goalDAGCreationDraftV1(p RunCreatedPayload) EventDraft {
	return EventDraft{WorkflowID: GoalDAGClaimWorkflowIDV1(p.GoalDAGClaimIntent.ClaimDigest), WorkspaceHash: goalMemoryIntentDigest("b"), Type: EventRunCreated, Payload: contract.MustEncodeRedactedJSON(p)}
}

func TestGoalDAGClaimIntentV1ExactCreationAndFirstWorker(t *testing.T) {
	p := newGoalDAGCreationFixtureV1(t)
	draft := goalDAGCreationDraftV1(p)
	created, err := NewEvent(draft, 1, GenesisHash)
	if err != nil || created.SchemaVersion != GoalDAGClaimIntentEventSchemaV1 {
		t.Fatal(created, err)
	}
	snapshot, err := Project([]Event{created})
	if err != nil || snapshot.GoalDAGClaimIntent == nil || *snapshot.GoalDAGClaimIntent != *p.GoalDAGClaimIntent {
		t.Fatal(snapshot, err)
	}
	m := p.GoalDAGClaimIntent
	good := StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint}
	createStart := func(start StepStartedPayload) Event {
		e, err := NewEvent(EventDraft{WorkflowID: draft.WorkflowID, WorkspaceHash: draft.WorkspaceHash, Type: EventStepStarted, Payload: contract.MustEncodeRedactedJSON(start)}, 2, created.EventHash)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	start := createStart(good)
	s, err := Project([]Event{created, start})
	if err != nil || s.Attempts["worker"][0].RunID != domain.RunID(m.WorkerRunID) || start.SchemaVersion != SchemaVersion {
		t.Fatal(s, err)
	}
	for _, row := range []struct {
		name   string
		mutate func(*StepStartedPayload)
	}{
		{"alternate run", func(v *StepStartedPayload) { v.RunID = string(domain.NewRunID()) }},
		{"alternate creation", func(v *StepStartedPayload) { v.CreationEventID = domain.NewID("evt") }},
		{"alternate config", func(v *StepStartedPayload) { v.ConfigFingerprint = goalMemoryIntentDigest("f") }},
		{"unexpected authorization", func(v *StepStartedPayload) { v.AuthorizationSource = "other" }},
	} {
		t.Run(row.name, func(t *testing.T) {
			bad := good
			row.mutate(&bad)
			e := createStart(bad)
			if err := VerifyChain([]Event{created, e}); err != nil {
				t.Fatal("fixture hash invalid", err)
			}
			if _, err := Project([]Event{created, e}); err == nil {
				t.Fatal("wrong first Worker identity projected")
			}
		})
	}
	paused, err := NewEvent(EventDraft{WorkflowID: draft.WorkflowID, WorkspaceHash: draft.WorkspaceHash, Type: EventWorkflowPaused, Payload: contract.MustEncodeRedactedJSON(ControlPayload{Reason: "synthetic pause"})}, 2, created.EventHash)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Project([]Event{created, paused}); err == nil {
		t.Fatal("pause bypassed original Worker")
	}
}
func TestGoalDAGClaimIntentV1RejectsShapeAndDowngrade(t *testing.T) {
	for _, row := range []struct {
		name   string
		change func(*RunCreatedPayload, *EventDraft)
	}{
		{"missing marker", func(p *RunCreatedPayload, d *EventDraft) { p.GoalDAGClaimIntent = nil }},
		{"foreign ID", func(p *RunCreatedPayload, d *EventDraft) { d.WorkflowID = NewID() }},
		{"mismatched claim ID", func(p *RunCreatedPayload, d *EventDraft) {
			p.GoalDAGClaimIntent.ClaimDigest = goalMemoryIntentDigest("f")
		}},
		{"bad child rev", func(p *RunCreatedPayload, d *EventDraft) { p.GoalDAGClaimIntent.PreparedRevision++ }},
		{"bad cap", func(p *RunCreatedPayload, d *EventDraft) { p.GoalDAGClaimIntent.MaxModelRequests = 0 }},
		{"bad run token", func(p *RunCreatedPayload, d *EventDraft) { p.GoalDAGClaimIntent.WorkerRunID = "run_bad" }},
		{"bad prior scope", func(p *RunCreatedPayload, d *EventDraft) {
			p.GoalDAGClaimIntent.ChildPhysicalScopeDigest = p.GoalDAGClaimIntent.ParentScopeDigest
		}},
		{"bad plan", func(p *RunCreatedPayload, d *EventDraft) { p.PlanSHA256 = goalMemoryIntentDigest("f") }},
		{"bad input", func(p *RunCreatedPayload, d *EventDraft) {
			p.Steps[1].Inputs = nil
			p.PlanSHA256 = GoalDAGClaimPlanSHA256V1(p.Steps, p.Definition.Artifact.SHA256, p.ConfigFingerprint)
		}},
		{"host mixed", func(p *RunCreatedPayload, d *EventDraft) {
			p.HostLaunch = &HostLaunchRecordV1{LaunchSHA256: goalMemoryIntentDigest("f"), PreparedRevision: 2}
		}},
		{"memory mixed", func(p *RunCreatedPayload, d *EventDraft) {
			p.GoalWorkerMemoryIntent = goalMemoryIntentFixture().GoalWorkerMemoryIntent
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			p := newGoalDAGCreationFixtureV1(t)
			d := goalDAGCreationDraftV1(p)
			row.change(&p, &d)
			d.Payload = contract.MustEncodeRedactedJSON(p)
			if _, err := NewEvent(d, 1, GenesisHash); err == nil {
				t.Fatal("malformed marker accepted")
			}
		})
	}
	p := newGoalDAGCreationFixtureV1(t)
	d := goalDAGCreationDraftV1(p)
	for _, name := range []string{"case alias", "null", "unknown field", "duplicate field"} {
		t.Run(name, func(t *testing.T) {
			bad := d
			raw := string(d.Payload)
			switch name {
			case "case alias":
				raw = strings.Replace(raw, `"goal_dag_claim_intent_v1"`, `"Goal_Dag_Claim_Intent_V1"`, 1)
			case "null":
				var fields map[string]json.RawMessage
				_ = json.Unmarshal(d.Payload, &fields)
				fields[goalDAGClaimIntentFieldV1] = json.RawMessage(`null`)
				body, _ := json.Marshal(fields)
				raw = string(body)
			case "unknown field":
				raw = strings.Replace(raw, `"version":1`, `"version":1,"unexpected":true`, 1)
			case "duplicate field":
				raw = strings.Replace(raw, `"version":1`, `"version":1,"version":1`, 1)
			}
			bad.Payload = []byte(raw)
			if _, err := NewEvent(bad, 1, GenesisHash); err == nil {
				t.Fatal("noncanonical marker accepted")
			}
		})
	}
	e, err := NewEvent(d, 1, GenesisHash)
	if err != nil {
		t.Fatal(err)
	}
	e.SchemaVersion = SchemaVersion
	e = goalMemoryIntentRehash(t, e)
	if _, err := Project([]Event{e}); err == nil {
		t.Fatal("schema1 downgrade projected")
	}
}
