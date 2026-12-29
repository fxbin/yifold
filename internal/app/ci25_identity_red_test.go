package app

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// Synthetic IDs satisfy the current NewID format and are not credentials.
// A literal credential-lookalike substring within their random entropy must
// never rewrite a persisted machine identity while its original Journal exists.
func TestCI25NativeWorkflowIdentityCommitmentB357(t *testing.T) {
	for _, kind := range []string{"control", "run_identity", "creation_identity"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			const generatedHazard = "AA-sk-abcdefghijklmnoA"
			entropy, e := base64.RawURLEncoding.Strict().DecodeString(generatedHazard)
			if e != nil || len(entropy) != 16 || len(generatedHazard) != 22 {
				t.Fatal("fixture not generated-shaped", e)
			}
			stamp := "1767000000000000000"
			runID := domain.NewRunID()
			eventID := domain.NewID("evt")
			if kind == "run_identity" {
				runID = domain.RunID("run_" + stamp + "_" + generatedHazard)
			}
			if kind == "creation_identity" {
				eventID = "evt_" + stamp + "_" + generatedHazard
			}
			cfg := workflowExecConfig(nil)
			scope := WorkflowScope{Workspace: t.TempDir(), StateDir: t.TempDir(), Config: cfg}
			service := Service{}
			def, e := service.SaveWorkflowDefinition(ctx, scope, WorkflowDefinitionDraft{ID: workflow.DefinitionID("wfl_" + stamp + "_AAAAAAAAAAAAAAAAAAAAAA"), Name: "synthetic identity fixture", Nodes: []WorkflowNode{{ID: "program", Kind: workflow.StepKindExecute, Prompt: "synthetic; no dispatch"}}}, 0)
			if e != nil {
				t.Fatal(e)
			}
			def, ref, e := service.ReadWorkflowDefinitionSnapshot(ctx, scope, def.ID, def.Revision)
			if e != nil {
				t.Fatal(e)
			}
			hash := def.WorkspaceHash
			store, e := workflowsqlite.Open(workflowDBPath(scope.StateDir, hash))
			if e != nil {
				t.Fatal(e)
			}
			defer store.Close()
			wid := workflow.ID("wfl_" + stamp + "_BBBBBBBBBBBBBBBBBBBBBA")
			session := "session_" + stamp + "_AAAAAAAAAAAAAAAAAAAAAA"
			specs := workflowStepSpecs(def)
			created, e := store.Append(ctx, 0, workflow.EventDraft{WorkflowID: wid, WorkspaceHash: hash, Type: workflow.EventRunCreated, Payload: contract.MustEncodeRedactedJSON(workflow.RunCreatedPayload{Steps: specs, PlanSHA256: workflowPlanDigest(specs, ref.Artifact.SHA256, cfg.Fingerprint()), ConfigFingerprint: cfg.Fingerprint(), AuthorizationSource: workflowDefinitionAuthorization, Definition: &ref, SessionID: session})})
			if e != nil {
				t.Fatal(e)
			}
			execution := workflowExecution{store: store, stateDir: scope.StateDir, workspaceHash: hash, workspacePath: scope.Workspace, configuration: cfg, definition: &def}
			const fixtureSecret = "sk-syntheticonlyabcdefghijkl"
			start := workflow.StepStartedPayload{StepID: "program", Attempt: 1, RunID: string(runID), CreationEventID: eventID, ConfigFingerprint: cfg.Fingerprint(), Input: workflow.StepIO{Summary: "synthetic note " + fixtureSecret}, AuthorizationSource: "synthetic text " + fixtureSecret}
			started, e := execution.appendDraftAt(ctx, wid, created.Seq, workflow.EventStepStarted, start)
			if kind != "control" {
				if !errors.Is(e, ErrStateCorrupt) || strings.Contains(e.Error(), fixtureSecret) || strings.Contains(e.Error(), generatedHazard) {
					t.Fatal("hazardous typed binding did not fail closed", e)
				}
				events, re := store.Load(ctx, wid)
				if re != nil || len(events) != 1 || events[0].EventHash != created.EventHash {
					t.Fatal("invalid binding mutated original workflow", re)
				}
				journalPath := filepath.Join(scope.StateDir, "workspaces", safeWorkspaceDir(hash), "runs.db")
				if _, je := os.Lstat(journalPath); !os.IsNotExist(je) {
					t.Fatal("prebind rejection created original journal", je)
				}
				return
			}
			if e != nil {
				t.Fatal("actual StepStarted append", e)
			}
			var committed workflow.StepStartedPayload
			if json.Unmarshal(started.Payload, &committed) != nil || committed.RunID != start.RunID || committed.CreationEventID != start.CreationEventID || strings.Contains(string(started.Payload), fixtureSecret) || !strings.Contains(committed.Input.Summary, "[REDACTED]") || !strings.Contains(committed.AuthorizationSource, "[REDACTED]") {
				t.Fatal("ordinary credential-like text leaked or identity drifted")
			}
			if strings.Contains(string(contract.Redact([]byte("ordinary error "+fixtureSecret))), fixtureSecret) {
				t.Fatal("generic text redaction weakened")
			}
			journal, e := openJournal(scope.StateDir, hash)
			if e != nil {
				t.Fatal(e)
			}
			var terminal domain.Event
			turn := domain.TurnID("turn_" + stamp + "_AAAAAAAAAAAAAAAAAAAAAA")
			drafts := []domain.EventDraft{
				{RunID: runID, EventID: eventID, WorkspaceHash: hash, Type: domain.EventRunCreated, Payload: contract.MustEncodeRedactedJSON(domain.RunCreatedPayload{Task: "synthetic prompt " + fixtureSecret, Workspace: scope.Workspace, ConfigFingerprint: cfg.Fingerprint(), SessionID: session})},
				{RunID: runID, WorkspaceHash: hash, Type: domain.EventRunStarted, Payload: json.RawMessage(`{"invocation":"synthetic"}`)},
				{RunID: runID, WorkspaceHash: hash, Type: domain.EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)},
				{RunID: runID, WorkspaceHash: hash, Type: domain.EventVerificationStarted, TurnID: &turn, Payload: json.RawMessage(`{"verification_id":"verify-synthetic","last_mutation_seq":0,"commands_fingerprint":"sha256:0000000000000000000000000000000000000000000000000000000000000000","workspace_observation":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}`)},
				{RunID: runID, WorkspaceHash: hash, Type: domain.EventVerificationFinished, TurnID: &turn, Payload: json.RawMessage(`{"verification_id":"verify-synthetic","ok":false}`)},
				{RunID: runID, WorkspaceHash: hash, Type: domain.EventTurnClosed, TurnID: &turn, Payload: json.RawMessage(`{"outcome":"final"}`)},
				{RunID: runID, WorkspaceHash: hash, Type: domain.EventRunCompleted, Payload: json.RawMessage(`{"final_response":"synthetic"}`)},
			}
			for i, d := range drafts {
				terminal, e = journal.Append(ctx, uint64(i), d)
				if e != nil {
					_ = journal.Close()
					t.Fatal("actual original Journal append", e)
				}
			}
			if e = journal.Close(); e != nil {
				t.Fatal(e)
			}
			rawAttempt := workflow.Attempt{Number: 1, RunID: runID, CreationEventID: eventID, ConfigFingerprint: cfg.Fingerprint(), State: workflow.StepRunning}
			// Same live observation that handles newly bound local attempts: no
			// dependency on later workflow StepStarted replay or caller rehydration.
			rawRun, rawEvents, e := execution.loadVersionedStepRun(ctx, session, rawAttempt)
			if e != nil || !rawRun.Terminal() || len(rawEvents) != len(drafts) || rawEvents[len(drafts)-1].EventHash != terminal.EventHash || strings.Contains(rawRun.Task, fixtureSecret) || !strings.Contains(rawRun.Task, "[REDACTED]") {
				t.Fatal("original actual Journal failed", e, len(rawEvents))
			}
			if _, e = execution.appendDraft(ctx, wid, workflow.EventStepFinished, workflow.StepFinishedPayload{StepID: "program", Attempt: 1, State: workflow.StepFailed, ErrorClass: "verification_failed", Terminal: &workflow.RunAnchor{Sequence: terminal.Seq, EventHash: terminal.EventHash}}); e != nil {
				t.Fatal("actual terminal workflow settlement", e)
			}
			if _, e = execution.appendDraft(ctx, wid, workflow.EventRunFinished, workflow.RunFinishedPayload{State: workflow.RunStateFailed, ResumeIndex: 0, Reason: "synthetic error " + fixtureSecret}); e != nil {
				t.Fatal(e)
			}
			snapshot, e := execution.reload(ctx, wid)
			if e != nil {
				t.Fatal(e)
			}
			if strings.Contains(snapshot.FinishReason, fixtureSecret) || !strings.Contains(snapshot.FinishReason, "[REDACTED]") {
				t.Fatal("ordinary persisted error redaction weakened")
			}
			attempt := snapshot.Attempts["program"][0]
			if attempt.State != workflow.StepFailed || attempt.Terminal == nil {
				t.Fatal("terminal binding absent")
			}
			ro, e := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
			if e != nil {
				t.Fatal(e)
			}
			defer ro.Close()
			coldEvents, e := ro.Load(ctx, attempt.RunID)
			if e != nil {
				t.Fatal(e)
			}
			_, _, lookup := readWorkflowAttempt(ctx, ro, hash, session, attempt)
			t.Logf("actual facts: original rows=%d, stored-ID rows=%d, RunID changed=%t, CreationEventID changed=%t, literal redaction marker=%t, missing/corrupt=%t", len(rawEvents), len(coldEvents), attempt.RunID != runID, attempt.CreationEventID != eventID, strings.Contains(string(attempt.RunID), "[REDACTED]") || strings.Contains(attempt.CreationEventID, "[REDACTED]"), errors.Is(lookup, ErrStateCorrupt))
			// Stable exact original binding must hold on ordinary Workflow
			// storage, not merely the original terminal anchor on a different identity.
			if lookup != nil || attempt.RunID != runID || attempt.CreationEventID != eventID || len(coldEvents) != len(drafts) {
				t.Fatal("persisted structured identity altered; original rows retained")
			}
		})
	}
}
