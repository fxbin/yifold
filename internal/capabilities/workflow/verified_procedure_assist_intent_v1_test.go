package workflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/fxbin/yifold/internal/domain"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

func b232LegacyFixture() RunCreatedPayload {
	p := goalMemoryIntentFixture()
	p.TaskID = "task_1_" + strings.Repeat("A", 22)
	p.SessionID = "session_1_" + strings.Repeat("B", 22)
	p.Definition.ID = DefinitionID("wfl_task_plan_" + p.TaskID)
	return p
}
func TestVerifiedProcedureAssistSchema13LegacyMarkerFence(t *testing.T) {
	p := b232LegacyFixture()
	raw := contract.MustEncodeRedactedJSON(p)
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != "c8810820c286423d2edfb8e48a299e052be1a1053ae2c7523af1199b13236d8c" {
		t.Fatal("legacy schema8 creation bytes changed")
	}
	p.GoalWorkerMemoryIntent = nil
	raw = contract.MustEncodeRedactedJSON(p)
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != "e26e55805fd96af367e70aa72e3a30d01dd1578fc4c7ec4e9c10166dd1b28ef2" {
		t.Fatal("legacy unmarked creation bytes changed")
	}
	// The formerly unknown, now reserved field must never be silently
	// interpreted as an ordinary schema1 creation.
	for _, key := range []string{"verified_procedure_assist_intent_v1", "VERIFIED_PROCEDURE_ASSIST_INTENT_V1"} {
		var fields map[string]json.RawMessage
		if e := json.Unmarshal(raw, &fields); e != nil {
			t.Fatal(e)
		}
		fields[key] = json.RawMessage(`null`)
		b, e := json.Marshal(fields)
		if e != nil {
			t.Fatal(e)
		}
		d := goalMemoryIntentDraft(t, p)
		d.Payload = b
		if ev, e := NewEvent(d, 1, GenesisHash); e == nil {
			t.Errorf("legacy creation silently admitted reserved marker %s schema %s", key, fmt.Sprint(ev.SchemaVersion))
		}
	}
}

func b234Fixture(t *testing.T) (RunCreatedPayload, Definition, []byte, []byte, time.Time) {
	t.Helper()
	p := b232LegacyFixture()
	p.GoalWorkerMemoryIntent = nil
	p.Steps[1].Inputs = []string{"worker"}
	cfg := goalMemoryIntentDigest("b")
	workspace := goalMemoryIntentDigest("1")
	p.ConfigFingerprint = cfg
	acceptance, e := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: "check", Statement: "synthetic check", Required: true, Checks: []string{"check"}}})
	if e != nil {
		t.Fatal(e)
	}
	nodes := []Node{{ID: "worker", Kind: StepKindExecute, Prompt: "synthetic update", MaxAttempts: 1}, {ID: "program", Kind: StepKindVerify, MaxAttempts: 1, Inputs: []string{"worker"}}, {ID: "review", Kind: StepKindReview, MaxAttempts: 1}, {ID: "accept", Kind: StepKindAccept, MaxAttempts: 1}}
	def, e := NewDefinition(workspace, DefinitionDraft{ID: DefinitionID("wfl_task_plan_" + p.TaskID), Name: "synthetic", Nodes: nodes, Verification: &acceptance}, 1)
	if e != nil {
		t.Fatal(e)
	}
	def.MaxModelRequests = 6
	def.Nodes[0].CapabilityProfile = CapabilityProfileFileEditOnly
	if e = def.Validate(); e != nil {
		t.Fatal(e)
	}
	material := []byte(`{"boundary":"Historical verified checklist only; revalidate current target; no authority or acceptance.","kind":"verified_procedure_reference","procedure":{}}`)
	now := time.Unix(1700000000, 0).UTC()
	p.VerifiedProcedureAssistIntent = &VerifiedProcedureAssistIntentV1{Version: 1, ApprovalMode: VerifiedProcedureAssistManualAskV1, TaskID: p.TaskID, OriginalRevision: 1, PreparedRevision: 2, ReservedRevision: 3, PreparedReviewDigest: goalMemoryIntentDigest("2"), SelectionIntentDigest: goalMemoryIntentDigest("3"), ReservedTaskDigest: goalMemoryIntentDigest("4"), ReservedBindingDigest: goalMemoryIntentDigest("5"), SourcePinDigest: goalMemoryIntentDigest("6"), ScopeDigest: goalMemoryIntentDigest("7"), ReviewedPlanDigest: goalMemoryIntentDigest("8"), AcceptanceDigest: acceptance.Digest, MaterialRef: contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(material)), Bytes: int64(len(material)), MediaType: "text/plain"}, SelectedAt: now, ExpiresAt: now.Add(5 * time.Minute), MaxModelRequests: 6, WorkerRunID: string(domain.NewRunID()), WorkerCreationEventID: domain.NewID("evt"), WorkerConfigFingerprint: goalMemoryIntentDigest("9")}
	definitionJSON := b234DefinitionRef(t, &p, def)
	return p, def, definitionJSON, material, now.Add(time.Second)
}
func b234DefinitionRef(t *testing.T, p *RunCreatedPayload, def Definition) []byte {
	t.Helper()
	raw, e := contract.EncodeRedactedJSON(def)
	if e != nil {
		t.Fatal(e)
	}
	p.Definition = &DefinitionRef{ID: def.ID, Revision: def.Revision, Artifact: contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), Bytes: int64(len(raw)), MediaType: "application/json"}}
	p.PlanSHA256 = GoalDAGClaimPlanSHA256V1(p.Steps, p.Definition.Artifact.SHA256, p.ConfigFingerprint)
	return raw
}
func b234Draft(p RunCreatedPayload, at time.Time) EventDraft {
	m := p.VerifiedProcedureAssistIntent
	material := fmt.Sprintf("yifold-reviewed-limit-v1\x00%s\x00%s\x00%s\x00%d", m.ReviewedPlanDigest, p.Definition.Artifact.SHA256, p.ConfigFingerprint, m.MaxModelRequests)
	return EventDraft{WorkflowID: ID(fmt.Sprintf("wf_reviewed_limit_%x", sha256.Sum256([]byte(material)))), WorkspaceHash: goalMemoryIntentDigest("1"), Type: EventRunCreated, Payload: contract.MustEncodeRedactedJSON(p), OccurredAt: at}
}
func TestVerifiedProcedureAssistSchema13CreationOnly(t *testing.T) {
	p, _, raw, material, at := b234Fixture(t)
	d := b234Draft(p, at)
	e, err := NewEvent(d, 1, GenesisHash)
	if err != nil || e.SchemaVersion != VerifiedProcedureAssistIntentEventSchemaV1 || e.Seq != 1 {
		t.Fatal("exact schema13", e, err)
	}
	if err = VerifyChain([]Event{e}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := Project([]Event{e})
	if err != nil || snapshot == nil || snapshot.VerifiedProcedureAssistIntent == nil || *snapshot.VerifiedProcedureAssistIntent != *p.VerifiedProcedureAssistIntent || snapshot.LastSeq != 1 || snapshot.WorkflowID != d.WorkflowID || snapshot.Finished || len(snapshot.StepRuns) != 0 {
		t.Fatal("creation projection", snapshot, err)
	}
	if ValidateVerifiedProcedureAssistDefinitionV1(e, raw) != nil || ValidateVerifiedProcedureAssistMaterialV1(e, material) != nil {
		t.Fatal("native frozen definition/material binding")
	}
	if ValidateVerifiedProcedureAssistMaterialV1(e, append([]byte("x"), material...)) == nil {
		t.Fatal("wrong material bytes")
	}
	if ValidateVerifiedProcedureAssistDefinitionV1(e, append([]byte(" "), raw...)) == nil {
		t.Fatal("wrong definition bytes")
	}
	m := p.VerifiedProcedureAssistIntent
	dig, err := VerifiedProcedureAssistWorkflowMarkerDigestV1(*m)
	if err != nil || !contract.ValidEvidenceDigest(dig) {
		t.Fatal("marker digest", err)
	}
	changed := *m
	changed.SourcePinDigest = goalMemoryIntentDigest("f")
	other, err := VerifiedProcedureAssistWorkflowMarkerDigestV1(changed)
	if err != nil || other == dig {
		t.Fatal("source identity omitted")
	}
	// An otherwise valid future Worker start has no current dispatch permission.
	step := StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint}
	started, err := NewEvent(EventDraft{WorkflowID: e.WorkflowID, WorkspaceHash: e.WorkspaceHash, Type: EventStepStarted, Payload: contract.MustEncodeRedactedJSON(step), OccurredAt: at.Add(time.Second)}, 2, e.EventHash)
	if err != nil {
		t.Fatal("fixture", err)
	}
	if VerifyChain([]Event{e, started}) == nil {
		t.Fatal("seq2 accepted before dedicated transition")
	}
	if _, err = Project([]Event{e, started}); err == nil {
		t.Fatal("seq2 projected before dedicated transition")
	}
	// Historical timestamp is valid after expiry; a new creation after expiry is not.
	later := e
	later.OccurredAt = m.ExpiresAt
	later = goalMemoryIntentRehash(t, later)
	if VerifyChain([]Event{later}) == nil {
		t.Fatal("rehashed expired creation")
	}
	// Old ordinary same deterministic ID is not globally reserved, only actual marker.
	plain := p
	plain.VerifiedProcedureAssistIntent = nil
	d.Payload = contract.MustEncodeRedactedJSON(plain)
	old, err := NewEvent(d, 1, GenesisHash)
	if err != nil || old.SchemaVersion != SchemaVersion {
		t.Fatal("old ordinary same ID changed", err)
	}
	legacySnapshot, err := Project([]Event{old})
	if err != nil {
		t.Fatal(err)
	}
	legacyJSON, err := json.Marshal(legacySnapshot)
	if err != nil || strings.Contains(string(legacyJSON), "VerifiedProcedureAssistIntent") {
		t.Fatal("old snapshot JSON gained marker field", err)
	}
	stripped := e
	stripped.Payload = d.Payload
	stripped = goalMemoryIntentRehash(t, stripped)
	if VerifyChain([]Event{stripped}) == nil {
		t.Fatal("schema13 stripped marker")
	}
	downgraded := e
	downgraded.SchemaVersion = SchemaVersion
	downgraded = goalMemoryIntentRehash(t, downgraded)
	if VerifyChain([]Event{downgraded}) == nil {
		t.Fatal("schema1 hidden marker")
	}
}

func TestVerifiedProcedureAssistSchema13InvalidMarker(t *testing.T) {
	for name, mut := range map[string]func(*RunCreatedPayload){
		"unknown mode":               func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.ApprovalMode = "autonomous" },
		"wrong predecessor revision": func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.PreparedRevision++ },
		"wrong reserved revision":    func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.ReservedRevision++ },
		"missing source pin":         func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.SourcePinDigest = "" },
		"raw source token":           func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.SourcePinDigest = "/private/path" },
		"missing intent":             func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.SelectionIntentDigest = "" },
		"wrong task":                 func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.TaskID = domain.NewID("task") },
		"wrong worker":               func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.WorkerRunID = "run_bad" },
		"wrong creation":             func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.WorkerCreationEventID = "evt_bad" },
		"wrong worker config":        func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.WorkerConfigFingerprint = "invalid" },
		"unbounded cap":              func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.MaxModelRequests = 0 },
		"preview leaks raw": func(p *RunCreatedPayload) {
			p.VerifiedProcedureAssistIntent.MaterialRef.TruncatedPreview = "synthetic historical body"
		},
		"wrong media":        func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.MaterialRef.MediaType = "application/json" },
		"oversized material": func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.MaterialRef.Bytes = 16385 },
		"deadline extension": func(p *RunCreatedPayload) {
			p.VerifiedProcedureAssistIntent.ExpiresAt = p.VerifiedProcedureAssistIntent.ExpiresAt.Add(time.Second)
		},
		"invalid scope":         func(p *RunCreatedPayload) { p.VerifiedProcedureAssistIntent.ScopeDigest = "raw" },
		"implicit retry":        func(p *RunCreatedPayload) { p.Steps[1].MaxAttempts = 2 },
		"program missing input": func(p *RunCreatedPayload) { p.Steps[1].Inputs = nil },
		"mixed memory":          func(p *RunCreatedPayload) { p.GoalWorkerMemoryIntent = b232LegacyFixture().GoalWorkerMemoryIntent },
		"mixed host": func(p *RunCreatedPayload) {
			p.HostLaunch = &HostLaunchRecordV1{LaunchSHA256: goalMemoryIntentDigest("f"), PreparedRevision: 2}
		},
	} {
		t.Run(name, func(t *testing.T) {
			p, _, _, _, at := b234Fixture(t)
			mut(&p)
			p.PlanSHA256 = GoalDAGClaimPlanSHA256V1(p.Steps, p.Definition.Artifact.SHA256, p.ConfigFingerprint)
			if _, e := NewEvent(b234Draft(p, at), 1, GenesisHash); e == nil {
				t.Fatal("invalid marker admitted")
			}
		})
	}
	p, _, _, _, at := b234Fixture(t)
	d := b234Draft(p, at)
	for name, mut := range map[string]func(*EventDraft){
		"foreign ID":       func(d *EventDraft) { d.WorkflowID = NewID() },
		"zero time":        func(d *EventDraft) { d.OccurredAt = time.Time{} },
		"before selection": func(d *EventDraft) { d.OccurredAt = p.VerifiedProcedureAssistIntent.SelectedAt.Add(-time.Second) },
		"expiry boundary":  func(d *EventDraft) { d.OccurredAt = p.VerifiedProcedureAssistIntent.ExpiresAt },
		"non UTC":          func(d *EventDraft) { d.OccurredAt = at.In(time.FixedZone("zero", 0)) },
	} {
		t.Run(name, func(t *testing.T) {
			v := d
			mut(&v)
			if _, e := NewEvent(v, 1, GenesisHash); e == nil {
				t.Fatal("bad draft admitted")
			}
		})
	}
	if _, e := NewEvent(d, 2, GenesisHash); e == nil {
		t.Fatal("nonfirst marker")
	}
	raw := d.Payload
	var fields map[string]json.RawMessage
	if e := json.Unmarshal(raw, &fields); e != nil {
		t.Fatal(e)
	}
	key := verifiedProcedureAssistIntentFieldV1
	if fields[key] == nil {
		t.Fatal("missing marker")
	}
	for name, body := range map[string][]byte{
		"duplicate exact marker": append([]byte(`{"verified_procedure_assist_intent_v1":null,`), raw[1:]...),
		"duplicate nested key":   bytes.Replace(raw, []byte(`"approval_mode":"manual_ask"`), []byte(`"approval_mode":"manual_ask","approval_mode":"manual_ask"`), 1),
		"unknown member":         append([]byte(`{"unknown_member":1,`), raw[1:]...),
	} {
		t.Run(name, func(t *testing.T) {
			v := d
			v.Payload = body
			if _, e := NewEvent(v, 1, GenesisHash); e == nil {
				t.Fatal("noncanonical marker admitted")
			}
		})
	}
}

func TestVerifiedProcedureAssistSchema13DefinitionNarrow(t *testing.T) {
	for name, mut := range map[string]func(*Definition){
		"missing profile": func(d *Definition) { d.Nodes[0].CapabilityProfile = "" },
		"approval wait":   func(d *Definition) { d.ApprovalWaitSeconds = 10 },
		"wrong acceptance": func(d *Definition) {
			a, e := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: "other", Statement: "different", Required: true, Checks: []string{"check"}}})
			if e != nil {
				panic(e)
			}
			d.Verification = &a
		},
		"wrong finite cap": func(d *Definition) { d.MaxModelRequests = 7 },
	} {
		t.Run(name, func(t *testing.T) {
			p, def, _, _, at := b234Fixture(t)
			mut(&def)
			raw := b234DefinitionRef(t, &p, def)
			ev, e := NewEvent(b234Draft(p, at), 1, GenesisHash)
			if e != nil {
				t.Fatal("fixture marker", e)
			}
			if ValidateVerifiedProcedureAssistDefinitionV1(ev, raw) == nil {
				t.Fatal("changed frozen definition admitted")
			}
		})
	}
}
