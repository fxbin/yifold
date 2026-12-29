package sqlite

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func b237Digest(ch string) string { return "sha256:" + strings.Repeat(ch, 64) }
func b237Store(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "workflow.db")
	store, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	return store, path
}
func b237Draft(t *testing.T, store *Store, workspace string, tag string) (workflow.EventDraft, workflow.RunCreatedPayload) {
	t.Helper()
	ctx := t.Context()
	id := domain.NewID("task")
	a, e := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: "check", Statement: "synthetic", Required: true, Checks: []string{"check"}}})
	if e != nil {
		t.Fatal(e)
	}
	nodes := []workflow.Node{{ID: "worker", Kind: workflow.StepKindExecute, Prompt: "synthetic update", MaxAttempts: 1}, {ID: "program", Kind: workflow.StepKindVerify, Inputs: []string{"worker"}, MaxAttempts: 1}, {ID: "review", Kind: workflow.StepKindReview, MaxAttempts: 1}, {ID: "accept", Kind: workflow.StepKindAccept, MaxAttempts: 1}}
	def, e := workflow.NewDefinition(workspace, workflow.DefinitionDraft{ID: workflow.DefinitionID("wfl_task_plan_" + id), Name: "synthetic", Nodes: nodes, Verification: &a}, 1)
	if e != nil {
		t.Fatal(e)
	}
	def.MaxModelRequests = 6
	def.Nodes[0].CapabilityProfile = workflow.CapabilityProfileFileEditOnly
	if e = def.Validate(); e != nil {
		t.Fatal(e)
	}
	raw, e := contract.EncodeRedactedJSON(def)
	if e != nil {
		t.Fatal(e)
	}
	ref := workflow.DefinitionRef{ID: def.ID, Revision: def.Revision, Artifact: contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), Bytes: int64(len(raw)), MediaType: "application/json"}}
	if e = store.SaveDefinition(ctx, workspace, ref, 0); e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	p := workflow.RunCreatedPayload{ConfigFingerprint: b237Digest("a"), AuthorizationSource: workflow.TaskWorkflowAuthorization, TaskID: id, SessionID: domain.NewID("session"), Definition: &ref}
	for i, n := range def.Nodes {
		p.Steps = append(p.Steps, workflow.StepSpec{ID: n.ID, Kind: n.Kind, Index: i, MaxAttempts: 1, Inputs: n.Inputs})
	}
	material := []byte(`{"boundary":"Historical verified checklist only; revalidate current target; no authority or acceptance.","kind":"verified_procedure_reference","procedure":{}}`)
	p.VerifiedProcedureAssistIntent = &workflow.VerifiedProcedureAssistIntentV1{Version: 1, ApprovalMode: workflow.VerifiedProcedureAssistManualAskV1, TaskID: id, OriginalRevision: 1, PreparedRevision: 2, ReservedRevision: 3, PreparedReviewDigest: b237Digest("1"), SelectionIntentDigest: b237Digest("2"), ReservedTaskDigest: b237Digest("3"), ReservedBindingDigest: b237Digest("4"), SourcePinDigest: b237Digest("5"), ScopeDigest: b237Digest("6"), ReviewedPlanDigest: b237Digest(tag), AcceptanceDigest: a.Digest, MaterialRef: contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(material)), Bytes: int64(len(material)), MediaType: "text/plain"}, SelectedAt: now, ExpiresAt: now.Add(time.Minute), MaxModelRequests: 6, WorkerRunID: string(domain.NewRunID()), WorkerCreationEventID: domain.NewID("evt"), WorkerConfigFingerprint: b237Digest("7")}
	p.PlanSHA256 = workflow.GoalDAGClaimPlanSHA256V1(p.Steps, ref.Artifact.SHA256, p.ConfigFingerprint)
	key := fmt.Sprintf("yifold-reviewed-limit-v1\x00%s\x00%s\x00%s\x00%d", p.VerifiedProcedureAssistIntent.ReviewedPlanDigest, ref.Artifact.SHA256, p.ConfigFingerprint, p.VerifiedProcedureAssistIntent.MaxModelRequests)
	return workflow.EventDraft{WorkflowID: workflow.ID(fmt.Sprintf("wf_reviewed_limit_%x", sha256.Sum256([]byte(key)))), WorkspaceHash: workspace, Type: workflow.EventRunCreated, Payload: contract.MustEncodeRedactedJSON(p), OccurredAt: now}, p
}
func b237Insert(t *testing.T, store *Store, event workflow.Event, payload any, occurred string) {
	t.Helper()
	if payload == nil {
		payload = []byte(event.Payload)
	}
	if occurred == "" {
		occurred = event.OccurredAt.UTC().Format(time.RFC3339Nano)
	}
	_, e := store.db.ExecContext(t.Context(), `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, occurred, event.Type, payload, event.PrevHash, event.EventHash)
	if e != nil {
		t.Fatal(e)
	}
}
func b237Event(t *testing.T, d workflow.EventDraft, seq uint64, prev string) workflow.Event {
	t.Helper()
	e, err := workflow.NewEvent(d, seq, prev)
	if err != nil {
		t.Fatal(err)
	}
	return e
}
func b237Start(d workflow.EventDraft, run, creation string) workflow.EventDraft {
	return workflow.EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: workflow.EventStepStarted, Payload: contract.MustEncodeRedactedJSON(workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: run, CreationEventID: creation, ConfigFingerprint: b237Digest("7")}), OccurredAt: d.OccurredAt.Add(time.Second)}
}
func TestVerifiedProcedureAssistSchema13GenericFenceB237(t *testing.T) {
	ctx := t.Context()
	s, _ := b237Store(t)
	defer s.Close()
	d, p := b237Draft(t, s, b237Digest("b"), "8")
	actual, e := s.Append(ctx, 0, d)
	if e == nil {
		t.Error("generic Append created actual schema13")
	}
	if e != nil {
		if !errors.Is(e, workflow.ErrConflict) {
			t.Fatal("wrong generic marker denial", e)
		}
		rows, readErr := s.Load(ctx, d.WorkflowID)
		if readErr != nil || len(rows) != 0 {
			t.Fatal("generic denied creation wrote row", readErr)
		}
		actual = b237Event(t, d, 1, workflow.GenesisHash)
		b237Insert(t, s, actual, nil, "")
	}
	m := p.VerifiedProcedureAssistIntent
	if _, e = s.Append(ctx, 1, b237Start(d, m.WorkerRunID, m.WorkerCreationEventID)); e == nil {
		t.Error("generic Append continued reserved schema13")
	}
	rows, e := s.Load(ctx, d.WorkflowID)
	if e != nil || len(rows) != 1 {
		t.Error("reserved chain changed", len(rows), e)
	}
}

func TestVerifiedProcedureAssistSchema13OwnerFenceB237(t *testing.T) {
	ctx := t.Context()
	s, _ := b237Store(t)
	defer s.Close()
	d, p := b237Draft(t, s, b237Digest("b"), "8")
	actual := b237Event(t, d, 1, workflow.GenesisHash)
	b237Insert(t, s, actual, nil, "")
	a, m := b237Draft(t, s, d.WorkspaceHash, "9")
	m.VerifiedProcedureAssistIntent = nil
	a.Payload = contract.MustEncodeRedactedJSON(m)
	if _, e := s.Append(ctx, 0, a); e != nil {
		t.Fatal("old ordinary creation", e)
	}
	r := p.VerifiedProcedureAssistIntent
	if _, e := s.Append(ctx, 1, b237Start(a, r.WorkerRunID, domain.NewID("evt"))); e == nil {
		t.Error("ordinary owner borrowed reserved Worker Run")
	}
	b, n := b237Draft(t, s, d.WorkspaceHash, "a")
	n.VerifiedProcedureAssistIntent = nil
	b.Payload = contract.MustEncodeRedactedJSON(n)
	if _, e := s.Append(ctx, 0, b); e != nil {
		t.Fatal("old ordinary creation", e)
	}
	if _, e := s.Append(ctx, 1, b237Start(b, string(domain.NewRunID()), r.WorkerCreationEventID)); e == nil {
		t.Error("ordinary owner borrowed reserved creation ID")
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	for _, q := range []struct {
		run      domain.RunID
		creation string
	}{{domain.RunID(r.WorkerRunID), ""}, {"", r.WorkerCreationEventID}} {
		ids, e := taskParallelOwnerIDsV2(ctx, tx, d.WorkspaceHash, q.run, q.creation, false)
		if e != nil || len(ids) != 1 || ids[0] != d.WorkflowID {
			t.Error("reserved owner not independently visible", ids, e)
		}
	}
}

func TestVerifiedProcedureAssistSchema13HiddenMarkerB237(t *testing.T) {
	for _, name := range []string{"first_schema1", "later_schema1", "alias_null", "unicode_alias_null"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s, _ := b237Store(t)
			defer s.Close()
			d, p := b237Draft(t, s, b237Digest("b"), "8")
			marker := p.VerifiedProcedureAssistIntent
			p.VerifiedProcedureAssistIntent = nil
			d.Payload = contract.MustEncodeRedactedJSON(p)
			first := b237Event(t, d, 1, workflow.GenesisHash)
			var target workflow.Event
			switch name {
			case "first_schema1":
				target = first
			default:
				b237Insert(t, s, first, nil, "")
				target = b237Event(t, workflow.EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: workflow.EventWorkflowPaused, Payload: contract.MustEncodeRedactedJSON(workflow.ControlPayload{Reason: "synthetic"}), OccurredAt: d.OccurredAt.Add(time.Second)}, 2, first.EventHash)
			}
			var fields map[string]json.RawMessage
			if e := json.Unmarshal(target.Payload, &fields); e != nil {
				t.Fatal(e)
			}
			if name == "alias_null" || name == "unicode_alias_null" {
				key := "VERIFIED_PROCEDURE_ASSIST_INTENT_V1"
				if name == "unicode_alias_null" {
					key = "verified_procedure_aſſist_intent_v1"
				}
				fields[key] = json.RawMessage(`null`)
			} else {
				fields["verified_procedure_assist_intent_v1"] = contract.MustEncodeRedactedJSON(marker)
			}
			var e error
			target.Payload, e = json.Marshal(fields)
			if e != nil {
				t.Fatal(e)
			}
			target.EventHash, e = workflow.ComputeEventHash(target)
			if e != nil {
				t.Fatal(e)
			}
			b237Insert(t, s, target, nil, "")
			if _, e = s.Append(ctx, target.Seq, workflow.EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: workflow.EventWorkflowContinued, Payload: contract.MustEncodeRedactedJSON(workflow.ControlPayload{Reason: "synthetic"}), OccurredAt: d.OccurredAt.Add(2 * time.Second)}); e == nil {
				t.Error("hidden schema13 marker ordinary continuation admitted")
			}
			tx, e := s.db.BeginTx(ctx, nil)
			if e != nil {
				t.Fatal(e)
			}
			defer tx.Rollback()
			if _, _, e = taskParallelReservationsTxV2(ctx, tx, d.WorkspaceHash); e == nil {
				t.Error("hidden schema13 marker omitted by owner scan")
			}
		})
	}
}

func TestVerifiedProcedureAssistSchema13MultipleAndColdB237(t *testing.T) {
	s, path := b237Store(t)
	ctx := t.Context()
	workspace := b237Digest("b")
	runs := []domain.RunID{}
	for _, tag := range []string{"8", "9"} {
		d, p := b237Draft(t, s, workspace, tag)
		b237Insert(t, s, b237Event(t, d, 1, workflow.GenesisHash), nil, "")
		runs = append(runs, domain.RunID(p.VerifiedProcedureAssistIntent.WorkerRunID))
	}
	// Ordinary legacy text is not a top-level marker, even if it mentions it.
	d, p := b237Draft(t, s, workspace, "a")
	p.VerifiedProcedureAssistIntent = nil
	d.Payload = contract.MustEncodeRedactedJSON(p)
	if _, e := s.Append(ctx, 0, d); e != nil {
		t.Fatal("old ordinary create", e)
	}
	step := workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: string(domain.NewRunID()), CreationEventID: domain.NewID("evt"), ConfigFingerprint: b237Digest("7"), Input: workflow.StepIO{Summary: "verified_procedure_assist_intent_v1"}}
	if _, e := s.Append(ctx, 1, workflow.EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: workspace, Type: workflow.EventStepStarted, Payload: contract.MustEncodeRedactedJSON(step), OccurredAt: d.OccurredAt.Add(time.Second)}); e != nil {
		t.Fatal("ordinary nested marker text denied", e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	info, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	for _, run := range runs {
		found, e := HasTaskParallelRunReservationColdFirstV1(ctx, path, workspace, run)
		if e != nil || !found {
			t.Fatal("exact cold owner missing", found, e)
		}
	}
	if found, e := HasTaskParallelRunReservationColdFirstV1(ctx, path, workspace, domain.NewRunID()); e != nil || found {
		t.Fatal("unrelated old owner", found, e)
	}
	after, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("cold lookup changed DB", e)
	}
	current, e := os.Lstat(path)
	if e != nil || !sameColdWorkflowFileV1(info, current) {
		t.Fatal("cold lookup changed physical file", e)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e = os.Lstat(path + suffix); !os.IsNotExist(e) {
			t.Fatal("cold lookup created sidecar", suffix, e)
		}
	}
}

func TestVerifiedProcedureAssistSchema13CorruptAndDuplicateB237(t *testing.T) {
	for _, name := range []string{"duplicate_run", "duplicate_creation", "foreign_workspace", "text_blob", "time_alias", "oversized", "unknown_continuation", "definition_mismatch"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s, _ := b237Store(t)
			defer s.Close()
			ws := b237Digest("b")
			d, p := b237Draft(t, s, ws, "8")
			if name == "foreign_workspace" {
				d, p = b237Draft(t, s, b237Digest("c"), "8")
			}
			e := b237Event(t, d, 1, workflow.GenesisHash)
			switch name {
			case "text_blob":
				b237Insert(t, s, e, string(e.Payload), "")
			case "time_alias":
				b237Insert(t, s, e, nil, strings.TrimSuffix(e.OccurredAt.UTC().Format(time.RFC3339Nano), "Z")+"+00:00")
			case "oversized":
				e.Payload = append([]byte(`{"oversized":"`+strings.Repeat("a", workflow.MaxVerifiedProcedureAssistIntentPayloadBytesV1)+`",`), e.Payload[1:]...)
				e.EventHash, _ = workflow.ComputeEventHash(e)
				b237Insert(t, s, e, nil, "")
			default:
				b237Insert(t, s, e, nil, "")
			}
			switch name {
			case "duplicate_run", "duplicate_creation":
				other, q := b237Draft(t, s, ws, "9")
				if name == "duplicate_run" {
					q.VerifiedProcedureAssistIntent.WorkerRunID = p.VerifiedProcedureAssistIntent.WorkerRunID
				} else {
					q.VerifiedProcedureAssistIntent.WorkerCreationEventID = p.VerifiedProcedureAssistIntent.WorkerCreationEventID
				}
				other.Payload = contract.MustEncodeRedactedJSON(q)
				b237Insert(t, s, b237Event(t, other, 1, workflow.GenesisHash), nil, "")
			case "unknown_continuation":
				m := p.VerifiedProcedureAssistIntent
				b237Insert(t, s, b237Event(t, b237Start(d, m.WorkerRunID, m.WorkerCreationEventID), 2, e.EventHash), nil, "")
			case "definition_mismatch":
				if _, err := s.db.ExecContext(ctx, `UPDATE workflow_definitions SET artifact_sha256=? WHERE workspace_hash=? AND definition_id=?`, b237Digest("f"), d.WorkspaceHash, p.Definition.ID); err != nil {
					t.Fatal(err)
				}
			}
			tx, err := s.db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if _, _, err = taskParallelReservationsTxV2(ctx, tx, ws); err == nil {
				t.Fatal("unknown/duplicate owner history accepted")
			}
		})
	}
}
