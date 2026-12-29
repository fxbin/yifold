package app

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func b242Digest(ch string) string { return "sha256:" + strings.Repeat(ch, 64) }
func b242Draft(t *testing.T, store *workflowsqlite.Store, workspace string, tag string) (workflow.EventDraft, workflow.RunCreatedPayload) {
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
	p := workflow.RunCreatedPayload{ConfigFingerprint: b242Digest("a"), AuthorizationSource: workflow.TaskWorkflowAuthorization, TaskID: id, SessionID: domain.NewID("session"), Definition: &ref}
	for i, n := range def.Nodes {
		p.Steps = append(p.Steps, workflow.StepSpec{ID: n.ID, Kind: n.Kind, Index: i, MaxAttempts: 1, Inputs: n.Inputs})
	}
	material := []byte(`{"boundary":"Historical verified checklist only; revalidate current target; no authority or acceptance.","kind":"verified_procedure_reference","procedure":{}}`)
	p.VerifiedProcedureAssistIntent = &workflow.VerifiedProcedureAssistIntentV1{Version: 1, ApprovalMode: workflow.VerifiedProcedureAssistManualAskV1, TaskID: id, OriginalRevision: 1, PreparedRevision: 2, ReservedRevision: 3, PreparedReviewDigest: b242Digest("1"), SelectionIntentDigest: b242Digest("2"), ReservedTaskDigest: b242Digest("3"), ReservedBindingDigest: b242Digest("4"), SourcePinDigest: b242Digest("5"), ScopeDigest: b242Digest("6"), ReviewedPlanDigest: b242Digest(tag), AcceptanceDigest: a.Digest, MaterialRef: contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(material)), Bytes: int64(len(material)), MediaType: "text/plain"}, SelectedAt: now, ExpiresAt: now.Add(time.Minute), MaxModelRequests: 6, WorkerRunID: string(domain.NewRunID()), WorkerCreationEventID: domain.NewID("evt"), WorkerConfigFingerprint: b242Digest("7")}
	p.PlanSHA256 = workflow.GoalDAGClaimPlanSHA256V1(p.Steps, ref.Artifact.SHA256, p.ConfigFingerprint)
	key := fmt.Sprintf("yifold-reviewed-limit-v1\x00%s\x00%s\x00%s\x00%d", p.VerifiedProcedureAssistIntent.ReviewedPlanDigest, ref.Artifact.SHA256, p.ConfigFingerprint, p.VerifiedProcedureAssistIntent.MaxModelRequests)
	return workflow.EventDraft{WorkflowID: workflow.ID(fmt.Sprintf("wf_reviewed_limit_%x", sha256.Sum256([]byte(key)))), WorkspaceHash: workspace, Type: workflow.EventRunCreated, Payload: contract.MustEncodeRedactedJSON(p), OccurredAt: now}, p
}
func b242Fixture(t *testing.T, workspace, state string, marker bool, exactID ...workflow.ID) (workflow.ID, string) {
	t.Helper()
	_, h, err := workspaceFor(workspace, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	path := workflowDBPath(state, h)
	s, err := workflowsqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := b242Draft(t, s, h, "8")
	if !marker {
		if len(exactID) == 1 {
			d.WorkflowID = exactID[0]
		}
		// Same reviewed-ID namespace is also a real ordinary legacy accepted ID.
		d.Payload = mustJSON(t, workflow.RunCreatedPayload{Steps: []workflow.StepSpec{{ID: "execute", Index: 0, Kind: workflow.StepKindExecute}}, PlanSHA256: "sha256:plan", ConfigFingerprint: "sha256:config", AuthorizationSource: "user-explicit"})
		if _, err = s.Append(t.Context(), 0, d); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if marker {
		ev, err := workflow.NewEvent(d, 1, workflow.GenesisHash)
		if err != nil {
			t.Fatal(err)
		}
		// Fixture-only native row; B237 generic writer intentionally refuses this.
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.ExecContext(t.Context(), `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, ev.WorkflowID, ev.WorkspaceHash, ev.Seq, ev.EventID, ev.SchemaVersion, ev.OccurredAt.UTC().Format(time.RFC3339Nano), ev.Type, []byte(ev.Payload), ev.PrevHash, ev.EventHash)
		if err != nil {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	chain, err := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, pin, h, d.WorkflowID, nil)
	if err != nil || (chain.Snapshot.VerifiedProcedureAssistIntent != nil) != marker {
		t.Fatal("fixture not exact cold", err)
	}
	return d.WorkflowID, h
}
func b242Tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		ref, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		value := info.Mode().String()
		if !d.IsDir() {
			b, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			value += fmt.Sprintf(":%x:%s", sha256.Sum256(b), info.ModTime())
		}
		out[ref] = value
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func TestVerifiedProcedureAssistWorkflowColdDirectFenceB242(t *testing.T) {
	for _, name := range []string{"status", "resume", "accept", "pause", "approve", "reject", "retry", "cancel"} {
		t.Run(name, func(t *testing.T) {
			workspace, state := t.TempDir(), t.TempDir()
			id, h := b242Fixture(t, workspace, state, true)
			scope := WorkflowScope{Workspace: workspace, StateDir: state, Config: config.Defaults()}
			control := WorkflowControlOptions{Scope: scope, WorkflowID: id, Sequence: 1, Reason: "synthetic"}
			decision := WorkflowDecisionOptions{Scope: scope, WorkflowID: id, Sequence: 1, StepID: "accept", Reason: "synthetic"}
			lockPath := workflowInstanceLockPath(state, h, id)
			if _, err := os.Lstat(lockPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("fixture lock exists", err)
			}
			before := b242Tree(t, state)
			dbPath := workflowDBPath(state, h)
			dbPin, err := os.Lstat(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			s := Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, errors.New("unexpected provider") }}
			err = nil
			switch name {
			case "status":
				_, err = s.WorkflowStatus(t.Context(), workspace, state, scope.Config, id)
			case "resume":
				_, err = s.WorkflowResume(t.Context(), WorkflowResumeOptions{WorkflowID: id, Workspace: workspace, StateDir: state, Config: scope.Config})
			case "accept":
				_, err = s.WorkflowAccept(t.Context(), WorkflowAcceptOptions{WorkflowID: id, Workspace: workspace, StateDir: state, Config: scope.Config})
			case "pause":
				_, err = s.PauseWorkflow(t.Context(), control)
			case "approve":
				_, err = s.ApproveStep(t.Context(), decision)
			case "reject":
				_, err = s.RejectStep(t.Context(), decision)
			case "retry":
				_, err = s.RetryStep(t.Context(), WorkflowRetryOptions{WorkflowControlOptions: control, StepID: "worker"})
			case "cancel":
				_, err = s.CancelWorkflow(t.Context(), control)
			}
			if !errors.Is(err, ErrWorkflowRunControlled) {
				t.Errorf("reserved marker not explicitly denied: %v", err)
			}
			if calls != 0 {
				t.Fatal("generic provider factory invoked", calls)
			}
			current, err := os.Lstat(dbPath)
			if err != nil || !os.SameFile(dbPin, current) {
				t.Fatal("original DB replaced", err)
			}
			after := b242Tree(t, state)
			if !reflect.DeepEqual(before, after) {
				t.Errorf("generic route changed physical state: before=%v after=%v", before, after)
			}
			if _, err = os.Lstat(lockPath); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("generic lock materialized: %v", err)
			}
		})
	}
}
func TestVerifiedProcedureAssistWorkflowOrdinaryPrefixB242(t *testing.T) {
	workspace, state := t.TempDir(), t.TempDir()
	reservedID, _ := b242Fixture(t, workspace, t.TempDir(), true)
	id, _ := b242Fixture(t, workspace, state, false, reservedID)
	view, err := (Service{}).WorkflowStatus(t.Context(), workspace, state, config.Defaults(), id)
	if err != nil || view.WorkflowID != string(id) || view.Authorization != "user-explicit" {
		t.Fatal("ordinary reviewed-prefix legacy status changed", view, err)
	}
}

// The early observation is not authority. If a different marker appears after
// that read or a hot existing store prevents immutable observation, the
// generic reload/append and in-memory Worker entry independently reject it.
func TestVerifiedProcedureAssistWorkflowCentralFenceB242(t *testing.T) {
	workspace, state := t.TempDir(), t.TempDir()
	id, h := b242Fixture(t, workspace, state, true)
	s, e := workflowsqlite.Open(workflowDBPath(state, h))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	x := workflowExecution{store: s, workspaceHash: h, stateDir: state}
	if _, _, e = x.reloadHistory(t.Context(), id); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Fatal("central reload accepted dedicated marker", e)
	}
	if _, e = x.appendDraftAt(t.Context(), id, 1, workflow.EventWorkflowPaused, workflow.ControlPayload{Reason: "synthetic"}); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Fatal("central append accepted marker", e)
	}
	events, e := s.Load(t.Context(), id)
	if e != nil || len(events) != 1 {
		t.Fatal("marker chain changed", e)
	}
	snap, e := workflow.Project(events)
	if e != nil {
		t.Fatal(e)
	}
	if e = x.prepareVersionedWorkflow(t.Context(), snap); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Fatal("generic prepare accepted current marker", e)
	}
	if e = x.startBoundStepRun(t.Context(), snap, workflow.Node{}, config.Defaults(), nil, nil); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Fatal("generic Worker start accepted marker", e)
	}
	if e = x.resumeVersionedStepRun(t.Context(), snap, workflow.Node{}, config.Defaults()); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Fatal("generic Worker resume accepted marker", e)
	}
}
