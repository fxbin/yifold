package sqlite

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

var b249Material = []byte(`{"boundary":"Historical verified checklist only; revalidate current target; no authority or acceptance.","kind":"verified_procedure_reference","procedure":{}}`)

type b249SourceFixture struct {
	definition     workflow.DefinitionRef
	definitionJSON []byte
	id             workflow.ID
	taskID         string
	head           ColdWorkflowHeadV1
	runs           [3]domain.RunID
	creations      [3]string
}

func b249Source(t *testing.T, s *Store, workspace string, auto ...bool) b249SourceFixture {
	t.Helper()
	f := b249SourceFixture{id: workflow.NewID()}
	taskID := domain.NewID("task")
	f.taskID = taskID
	a, e := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: "check", Statement: "synthetic", Required: true, Checks: []string{"check"}}})
	if e != nil {
		t.Fatal(e)
	}
	nodes := []workflow.Node{{ID: "worker", Kind: workflow.StepKindExecute, Prompt: "synthetic", MaxAttempts: 1}, {ID: "program", Kind: workflow.StepKindVerify, MaxAttempts: 1}, {ID: "review", Kind: workflow.StepKindReview, MaxAttempts: 1}}
	definitionID := workflow.DefinitionID("wfl_task_plan_" + taskID)
	if len(auto) == 1 && auto[0] {
		definitionID = workflow.DefinitionID("wfl_task_" + taskID)
	}
	def, e := workflow.NewDefinition(workspace, workflow.DefinitionDraft{ID: definitionID, Name: "synthetic source", Nodes: nodes, Verification: &a}, 1)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := contract.EncodeRedactedJSON(def)
	if e != nil {
		t.Fatal(e)
	}
	ref := workflow.DefinitionRef{ID: def.ID, Revision: def.Revision, Artifact: contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), Bytes: int64(len(raw)), MediaType: "application/json"}}
	f.definition = ref
	f.definitionJSON = append([]byte(nil), raw...)
	if len(auto) == 0 || !auto[0] {
		if e = s.SaveDefinition(t.Context(), workspace, ref, 0); e != nil {
			t.Fatal(e)
		}
	}
	p := workflow.RunCreatedPayload{ConfigFingerprint: b237Digest("a"), AuthorizationSource: workflow.TaskWorkflowAuthorization, TaskID: taskID, SessionID: domain.NewID("session"), Definition: &ref}
	for i, n := range def.Nodes {
		p.Steps = append(p.Steps, workflow.StepSpec{ID: n.ID, Kind: n.Kind, Index: i, MaxAttempts: 1})
	}
	p.PlanSHA256 = workflow.GoalDAGClaimPlanSHA256V1(p.Steps, ref.Artifact.SHA256, p.ConfigFingerprint)
	at := time.Now().UTC().Add(-time.Minute)
	appendEvent := func(kind workflow.EventType, body any) {
		at = at.Add(time.Second)
		v, e := s.Append(t.Context(), f.head.Sequence, workflow.EventDraft{WorkflowID: f.id, WorkspaceHash: workspace, Type: kind, Payload: contract.MustEncodeRedactedJSON(body), OccurredAt: at})
		if e != nil {
			t.Fatal(kind, e)
		}
		f.head = ColdWorkflowHeadV1{Sequence: v.Seq, EventHash: v.EventHash}
	}
	appendEvent(workflow.EventRunCreated, p)
	for i, n := range def.Nodes {
		f.runs[i] = domain.NewRunID()
		f.creations[i] = domain.NewID("evt")
		appendEvent(workflow.EventStepStarted, workflow.StepStartedPayload{StepID: n.ID, Attempt: 1, RunID: string(f.runs[i]), CreationEventID: f.creations[i], ConfigFingerprint: b237Digest("7")})
		appendEvent(workflow.EventStepFinished, workflow.StepFinishedPayload{StepID: n.ID, Attempt: 1, State: workflow.StepSucceeded, Output: workflow.StepIO{Ref: b237Digest("2"), SHA: b237Digest("2")}, Terminal: &workflow.RunAnchor{Sequence: 2, EventHash: strings.Repeat("a", 64)}})
	}
	appendEvent(workflow.EventRunFinished, workflow.RunFinishedPayload{State: workflow.RunStateCompleted, ResumeIndex: -1})
	return f
}
func b249Target(t *testing.T, s *Store, workspace, tag string) (workflow.EventDraft, workflow.RunCreatedPayload, []byte) {
	t.Helper()
	d, p := b237Draft(t, s, workspace, tag)
	a, e := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: "check", Statement: "synthetic", Required: true, Checks: []string{"check"}}})
	if e != nil {
		t.Fatal(e)
	}
	nodes := []workflow.Node{{ID: "worker", Kind: workflow.StepKindExecute, Prompt: "synthetic update", MaxAttempts: 1}, {ID: "program", Kind: workflow.StepKindVerify, Inputs: []string{"worker"}, MaxAttempts: 1}, {ID: "review", Kind: workflow.StepKindReview, MaxAttempts: 1}, {ID: "accept", Kind: workflow.StepKindAccept, MaxAttempts: 1}}
	def, e := workflow.NewDefinition(workspace, workflow.DefinitionDraft{ID: p.Definition.ID, Name: "synthetic", Nodes: nodes, Verification: &a}, 1)
	if e != nil {
		t.Fatal(e)
	}
	def.MaxModelRequests = 6
	def.Nodes[0].CapabilityProfile = workflow.CapabilityProfileFileEditOnly
	body, e := contract.EncodeRedactedJSON(def)
	if e != nil {
		t.Fatal(e)
	}
	return d, p, body
}
func b249PrivateFixture(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native private owner proof unsupported")
	}
	if e := os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
}
func b249Fixture(t *testing.T) (string, b249SourceFixture, workflow.EventDraft, workflow.RunCreatedPayload, []byte) {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, "workflow.db")
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	source := b249Source(t, s, b237Digest("b"))
	d, p, body := b249Target(t, s, b237Digest("b"), "8")
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	b249PrivateFixture(t, path)
	return path, source, d, p, body
}
func TestVerifiedProcedureAssistSelectedSourceLegacyGapB249(t *testing.T) {
	path, source, d, _, _ := b249Fixture(t)
	pin := coldWorkflowInfoV1(t, path)
	if e := RequireColdNoTaskParallelDecisionReservationsV1(t.Context(), path, pin, d.WorkspaceHash, source.runs[:]); e != nil {
		t.Fatal("ordinary historical source unavailable", e)
	}
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Append(t.Context(), 0, d); !errors.Is(e, workflow.ErrConflict) {
		t.Fatal("generic creation unexpectedly allowed", e)
	}
	actual := b237Event(t, d, 1, workflow.GenesisHash)
	b237Insert(t, s, actual, nil, "")
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	pin = coldWorkflowInfoV1(t, path)
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	// The old blanket remains intentionally unchanged.
	if e = RequireColdNoTaskParallelDecisionReservationsV1(t.Context(), path, pin, d.WorkspaceHash, source.runs[:]); !errors.Is(e, ErrColdReservationProofUnavailableV1) {
		t.Error("old blanket was weakened", e)
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("legacy cold reader mutated state")
	}
}
func (f b249SourceFixture) anchor() VerifiedProcedureAcceptedSourceAnchorV1 {
	return VerifiedProcedureAcceptedSourceAnchorV1{WorkflowID: f.id, TaskID: f.taskID, SourcePinDigest: b237Digest("5"), Definition: f.definition, DefinitionJSON: f.definitionJSON, Head: f.head, RunIDs: f.runs}
}
func b249Selected(t *testing.T, event workflow.Event, p workflow.RunCreatedPayload) VerifiedProcedureSelectedCreatedAnchorV1 {
	t.Helper()
	digest, e := workflow.VerifiedProcedureAssistWorkflowMarkerDigestV1(*p.VerifiedProcedureAssistIntent)
	if e != nil {
		t.Fatal(e)
	}
	return VerifiedProcedureSelectedCreatedAnchorV1{WorkflowID: event.WorkflowID, CreatedEventID: event.EventID, Head: ColdWorkflowHeadV1{Sequence: 1, EventHash: event.EventHash}, MarkerDigest: digest}
}
func b249Edit(t *testing.T, path string, change func(*Store)) {
	t.Helper()
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	change(s)
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
}
func TestVerifiedProcedureAssistCreatedExactSourceB249(t *testing.T) {
	path, source, d, p, body := b249Fixture(t)
	pin := coldWorkflowInfoV1(t, path)
	before, e := ReadColdWorkflowChainV1(t.Context(), path, pin, d.WorkspaceHash, source.id, &source.head)
	if e != nil {
		t.Fatal(e)
	}
	b249Edit(t, path, func(s *Store) { appendCreated(t, s, workflow.NewID(), d.WorkspaceHash) })
	pin = coldWorkflowInfoV1(t, path)
	event, e := AppendVerifiedProcedureAssistCreatedV1(t.Context(), path, pin, d, source.anchor(), body, b249Material)
	if e != nil || event.Seq != 1 || event.SchemaVersion != workflow.VerifiedProcedureAssistIntentEventSchemaV1 {
		t.Fatal("native selected append", event, e)
	}
	now := coldWorkflowInfoV1(t, path)
	if !os.SameFile(pin, now) || pin.Mode() != now.Mode() {
		t.Fatal("original database replaced")
	}
	stable := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	selected := b249Selected(t, event, p)
	if e = RequireColdSelectedVerifiedProcedureSourceV1(t.Context(), path, now, d.WorkspaceHash, source.anchor(), selected, body, b249Material); e != nil {
		t.Fatal("selected original source unavailable", e)
	}
	after, e := ReadColdWorkflowChainV1(t.Context(), path, now, d.WorkspaceHash, source.id, &source.head)
	if e != nil || !reflect.DeepEqual(before.Events, after.Events) {
		t.Fatal("historical source changed", e)
	}
	if e = RequireColdNoTaskParallelDecisionReservationsV1(t.Context(), path, now, d.WorkspaceHash, source.runs[:]); !errors.Is(e, ErrColdReservationProofUnavailableV1) {
		t.Fatal("old blanket unexpectedly widened", e)
	}
	if _, e = AppendVerifiedProcedureAssistCreatedV1(t.Context(), path, now, d, source.anchor(), body, b249Material); e == nil {
		t.Fatal("duplicate native append accepted")
	}
	if !reflect.DeepEqual(stable, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("cold read/duplicate changed original state")
	}
	if reserved, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, d.WorkspaceHash, domain.RunID(p.VerifiedProcedureAssistIntent.WorkerRunID)); e != nil || !reserved {
		t.Fatal("selected Worker owner not reserved", reserved, e)
	}
}
func TestVerifiedProcedureAssistCreatedRejectsDriftB249(t *testing.T) {
	for _, name := range []string{"source head", "source run", "source duplicate", "source task", "source pin digest", "material", "definition", "latest definition", "target present", "worker collision", "creation collision", "foreign", "extra marker", "hidden marker", "unknown schema", "tampered ordinary", "expired", "same bytes replacement", "nonempty WAL"} {
		t.Run(name, func(t *testing.T) {
			path, source, d, p, body := b249Fixture(t)
			a := source.anchor()
			material := append([]byte(nil), b249Material...)
			pin := coldWorkflowInfoV1(t, path)
			switch name {
			case "source head":
				a.Head.EventHash = strings.Repeat("e", 64)
			case "source run":
				a.RunIDs[0] = domain.NewRunID()
			case "source duplicate":
				a.RunIDs[1] = a.RunIDs[0]
			case "source task":
				a.TaskID = domain.NewID("task")
			case "source pin digest":
				a.SourcePinDigest = b237Digest("f")
			case "material":
				material[0] = '['
			case "definition":
				body = append(body, ' ')
			case "latest definition":
				b249Edit(t, path, func(s *Store) {
					ref := *p.Definition
					ref.Revision = 2
					if e := s.SaveDefinition(t.Context(), d.WorkspaceHash, ref, 1); e != nil {
						t.Fatal(e)
					}
				})
			case "target present":
				b249Edit(t, path, func(s *Store) {
					plain := p
					plain.VerifiedProcedureAssistIntent = nil
					old := d
					old.Payload = contract.MustEncodeRedactedJSON(plain)
					if _, e := s.Append(t.Context(), 0, old); e != nil {
						t.Fatal(e)
					}
				})
			case "worker collision":
				p.VerifiedProcedureAssistIntent.WorkerRunID = string(source.runs[0])
				d.Payload = contract.MustEncodeRedactedJSON(p)
			case "creation collision":
				p.VerifiedProcedureAssistIntent.WorkerCreationEventID = source.creations[0]
				d.Payload = contract.MustEncodeRedactedJSON(p)
			case "foreign":
				b249Edit(t, path, func(s *Store) { appendCreated(t, s, workflow.NewID(), b237Digest("c")) })
			case "extra marker":
				b249Edit(t, path, func(s *Store) {
					other, _ := b237Draft(t, s, d.WorkspaceHash, "9")
					b237Insert(t, s, b237Event(t, other, 1, workflow.GenesisHash), nil, "")
				})
			case "hidden marker", "unknown schema", "tampered ordinary":
				b249Edit(t, path, func(s *Store) {
					other := appendCreated(t, s, workflow.NewID(), d.WorkspaceHash)[0]
					if name == "hidden marker" {
						var raw map[string]any
						if e := json.Unmarshal(other.Payload, &raw); e != nil {
							t.Fatal(e)
						}
						raw["VERIFIED_PROCEDURE_ASSIST_INTENT_V1"] = nil
						if _, e := s.db.Exec("UPDATE workflow_events SET payload_json=? WHERE workflow_id=?", contract.MustEncodeRedactedJSON(raw), other.WorkflowID); e != nil {
							t.Fatal(e)
						}
					} else if name == "tampered ordinary" {
						if _, e := s.db.Exec("UPDATE workflow_events SET payload_json=? WHERE workflow_id=?", []byte(`{"steps":[]}`), other.WorkflowID); e != nil {
							t.Fatal(e)
						}
					} else {
						if _, e := s.db.Exec("UPDATE workflow_events SET schema_version=999 WHERE workflow_id=?", other.WorkflowID); e != nil {
							t.Fatal(e)
						}
					}
				})
			case "expired":
				p.VerifiedProcedureAssistIntent.SelectedAt = time.Now().UTC().Add(-2 * time.Minute)
				p.VerifiedProcedureAssistIntent.ExpiresAt = p.VerifiedProcedureAssistIntent.SelectedAt.Add(time.Minute)
				d.OccurredAt = p.VerifiedProcedureAssistIntent.SelectedAt
				d.Payload = contract.MustEncodeRedactedJSON(p)
			case "same bytes replacement":
				data, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path+".replacement", data, pin.Mode().Perm()); e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(path+".replacement", path); e != nil {
					t.Fatal(e)
				}
			case "nonempty WAL":
				if e := os.WriteFile(path+"-wal", []byte("synthetic occupied"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			if name != "same bytes replacement" {
				pin = coldWorkflowInfoV1(t, path)
			}
			stable := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			if _, e := AppendVerifiedProcedureAssistCreatedV1(t.Context(), path, pin, d, a, body, material); e == nil {
				t.Fatal("drift admitted")
			}
			if !reflect.DeepEqual(stable, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("failed preflight changed files")
			}
		})
	}
}
func TestVerifiedProcedureAssistSelectedSourceRejectsOtherOwnersB249(t *testing.T) {
	for _, name := range []string{"marker digest", "marker event", "marker head", "wrong source", "wrong pin digest", "extra marker", "hidden old marker", "foreign", "wrong material"} {
		t.Run(name, func(t *testing.T) {
			path, source, d, p, body := b249Fixture(t)
			event, e := AppendVerifiedProcedureAssistCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), d, source.anchor(), body, b249Material)
			if e != nil {
				t.Fatal(e)
			}
			selected := b249Selected(t, event, p)
			a := source.anchor()
			material := b249Material
			switch name {
			case "marker digest":
				selected.MarkerDigest = b237Digest("f")
			case "marker event":
				selected.CreatedEventID = domain.NewID("evt")
			case "marker head":
				selected.Head.EventHash = strings.Repeat("f", 64)
			case "wrong source":
				a.WorkflowID = workflow.NewID()
			case "wrong pin digest":
				a.SourcePinDigest = b237Digest("f")
			case "extra marker":
				b249Edit(t, path, func(s *Store) {
					other, _ := b237Draft(t, s, d.WorkspaceHash, "9")
					b237Insert(t, s, b237Event(t, other, 1, workflow.GenesisHash), nil, "")
				})
			case "hidden old marker":
				b249Edit(t, path, func(s *Store) {
					other := appendCreated(t, s, workflow.NewID(), d.WorkspaceHash)[0]
					var raw map[string]any
					if e := json.Unmarshal(other.Payload, &raw); e != nil {
						t.Fatal(e)
					}
					raw["GOAL_DAG_CLAIM_INTENT_V1"] = nil
					if _, e := s.db.Exec("UPDATE workflow_events SET payload_json=? WHERE workflow_id=?", contract.MustEncodeRedactedJSON(raw), other.WorkflowID); e != nil {
						t.Fatal(e)
					}
				})
			case "foreign":
				b249Edit(t, path, func(s *Store) { appendCreated(t, s, workflow.NewID(), b237Digest("c")) })
			case "wrong material":
				material = []byte("wrong")
			}
			pin := coldWorkflowInfoV1(t, path)
			stable := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			if e = RequireColdSelectedVerifiedProcedureSourceV1(t.Context(), path, pin, d.WorkspaceHash, a, selected, body, material); e == nil {
				t.Fatal("selected exception widened")
			}
			if !reflect.DeepEqual(stable, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("selected denied read changed files")
			}
		})
	}
}

func TestVerifiedProcedureAssistCreatedExistingOnlyAndConcurrentB249(t *testing.T) {
	path, source, d, p, body := b249Fixture(t)
	pin := coldWorkflowInfoV1(t, path)
	missing := filepath.Join(filepath.Dir(path), "absent.db")
	if _, e := AppendVerifiedProcedureAssistCreatedV1(t.Context(), missing, pin, d, source.anchor(), body, b249Material); e == nil {
		t.Fatal("missing DB created")
	}
	if _, e := os.Lstat(missing); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("missing DB materialized", e)
	}
	// The App holds the actual live lock. Even accidental concurrent storage
	// calls cannot create a second marker; only one original commit is allowed.
	var wg sync.WaitGroup
	gate := make(chan struct{})
	type result struct {
		event workflow.Event
		err   error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			event, e := AppendVerifiedProcedureAssistCreatedV1(t.Context(), path, pin, d, source.anchor(), body, b249Material)
			results <- result{event, e}
		}()
	}
	close(gate)
	wg.Wait()
	close(results)
	var observed workflow.Event
	confirmed := 0
	for r := range results {
		if r.err == nil {
			confirmed++
			observed = r.event
		}
	}
	current := coldWorkflowInfoV1(t, path)
	chain, e := ReadColdWorkflowChainV1(t.Context(), path, current, d.WorkspaceHash, d.WorkflowID, nil)
	if e != nil || len(chain.Events) != 1 || confirmed > 1 {
		t.Fatal("concurrent marker count not exactly one", confirmed, e)
	}
	// A competing connection may transiently prevent the first call's cold
	// readback. Unknown is not retried or interpreted as authorization.
	if confirmed == 1 && observed.EventID != chain.Events[0].EventID {
		t.Fatal("confirmed event mismatches original")
	}
	if e = RequireColdSelectedVerifiedProcedureSourceV1(t.Context(), path, current, d.WorkspaceHash, source.anchor(), b249Selected(t, chain.Events[0], p), body, b249Material); e != nil {
		t.Fatal("original factual inspection unavailable", e)
	}
}

func TestVerifiedProcedureAssistLegacyPrivateSourceIndexB257(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, "workflow.db")
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	source := b249Source(t, s, b237Digest("b"), true)
	d, _, body := b249Target(t, s, b237Digest("b"), "8")
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	b249PrivateFixture(t, path)
	event, e := AppendVerifiedProcedureAssistCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), d, source.anchor(), body, b249Material)
	if e != nil || event.Seq != 1 {
		t.Fatal("private historical source has no saved definition index", e)
	}
}

func TestVerifiedProcedureAssistHistoricalDefinitionDriftB257(t *testing.T) {
	for _, name := range []string{"wrong source body", "wrong source ref", "absent saved plan index", "auto present wrong index", "auto other revision", "target missing index"} {
		t.Run(name, func(t *testing.T) {
			root, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			path := filepath.Join(root, "workflow.db")
			s, e := Open(path)
			if e != nil {
				t.Fatal(e)
			}
			auto := name == "auto present wrong index" || name == "auto other revision"
			source := b249Source(t, s, b237Digest("b"), auto)
			d, p, body := b249Target(t, s, b237Digest("b"), "8")
			a := source.anchor()
			switch name {
			case "wrong source body":
				a.DefinitionJSON = append(append([]byte(nil), a.DefinitionJSON...), ' ')
			case "wrong source ref":
				a.Definition.Artifact.SHA256 = b237Digest("f")
			case "absent saved plan index":
				if _, e = s.db.Exec("DELETE FROM workflow_definitions WHERE definition_id=?", source.definition.ID); e != nil {
					t.Fatal(e)
				}
			case "auto present wrong index":
				ref := source.definition
				ref.Artifact.SHA256 = b237Digest("f")
				if e = s.SaveDefinition(t.Context(), d.WorkspaceHash, ref, 0); e != nil {
					t.Fatal(e)
				}
			case "auto other revision":
				ref := source.definition
				if e = s.SaveDefinition(t.Context(), d.WorkspaceHash, ref, 0); e != nil {
					t.Fatal(e)
				}
				ref.Revision = 2
				if e = s.SaveDefinition(t.Context(), d.WorkspaceHash, ref, 1); e != nil {
					t.Fatal(e)
				}
				if _, e = s.db.Exec("DELETE FROM workflow_definitions WHERE definition_id=? AND revision=1", source.definition.ID); e != nil {
					t.Fatal(e)
				}
			case "target missing index":
				if _, e = s.db.Exec("DELETE FROM workflow_definitions WHERE definition_id=?", p.Definition.ID); e != nil {
					t.Fatal(e)
				}
			}
			if e = s.Close(); e != nil {
				t.Fatal(e)
			}
			b249PrivateFixture(t, path)
			stable := coldWorkflowSnapshotV1(t, root)
			if _, e = AppendVerifiedProcedureAssistCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), d, a, body, b249Material); e == nil {
				t.Fatal("historical/target definition drift admitted")
			}
			if !reflect.DeepEqual(stable, coldWorkflowSnapshotV1(t, root)) {
				t.Fatal("denied source definition change mutated state")
			}
		})
	}
}

func TestVerifiedProcedureAssistCreatedPrivateOriginB413(t *testing.T) {
	for _, name := range []string{"mode", "hardlink", "rollback", "dir-mode"} {
		t.Run(name, func(t *testing.T) {
			path, source, d, _, body := b249Fixture(t)
			switch name {
			case "mode":
				if e := os.Chmod(path, 0644); e != nil {
					t.Fatal(e)
				}
			case "hardlink":
				if e := os.Link(path, path+".alias"); e != nil {
					t.Fatal(e)
				}
			case "rollback":
				if e := os.WriteFile(path+"-journal", []byte("synthetic"), 0600); e != nil {
					t.Fatal(e)
				}
			case "dir-mode":
				if e := os.Chmod(filepath.Dir(path), 0755); e != nil {
					t.Fatal(e)
				}
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			got, e := AppendVerifiedProcedureAssistCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), d, source.anchor(), body, b249Material)
			if e == nil || got.EventID != "" {
				t.Fatal("invalid physical origin admitted", e, got.EventID)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("rejection mutated original")
			}
		})
	}
}
