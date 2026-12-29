package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

var ErrGoalDAGClaimReviewFinishedUnconfirmedV1 = errors.New("goal DAG Reviewer finish commit/readback unconfirmed; do not retry")

// GoalDAGReviewFinishedEvidenceV1 supplies bounded bytes independently read by
// App from the original pinned Journal and content-addressed artifacts. This
// storage helper proves their replay and consistency, not physical provenance.
// No new model, tool, Task acceptance, or retry is authorized.
type GoalDAGReviewFinishedEvidenceV1 struct {
	Prior                                 GoalDAGReviewStartedEvidenceV1
	ReviewEvents                          []domain.Event
	WorkerPatchResults, ReviewToolResults map[domain.OperationID][]byte
	ReviewReceipt, ReviewOutput           []byte
}

type dagReviewZeroFindingsV1 struct {
	Confirmed    []contract.Finding `json:"confirmed"`
	Inconclusive []contract.Finding `json:"inconclusive"`
	Rejected     []contract.Finding `json:"rejected"`
	BlockingIDs  []string           `json:"blocking_ids"`
}

type dagReviewZeroReportV1 struct {
	WorkerRunID  domain.RunID                  `json:"worker_run_id"`
	ProgramRunID domain.RunID                  `json:"program_run_id"`
	ReviewRunID  domain.RunID                  `json:"review_run_id"`
	Scope        contract.VerificationScope    `json:"scope"`
	Coverage     contract.CoverageManifest     `json:"coverage"`
	Findings     dagReviewZeroFindingsV1       `json:"findings"`
	Evaluation   contract.AcceptanceEvaluation `json:"evaluation"`
}

// Only explicit empty findings can complete this initial dedicated stage.
// All other findings remain investigation/hold. No duplicate general finding
// validation algorithm: this subset uses the shared contract evaluators.
func dagReviewZeroOutputV1(plan GoalDAGReviewPlanV1, run domain.RunProjection, acceptance contract.AcceptanceContract, evidence contract.AcceptanceEvidence, programRef, reviewRef contract.Ref) ([]byte, error) {
	criteria := make([]string, 0, len(acceptance.Criteria))
	for _, c := range acceptance.Criteria {
		criteria = append(criteria, c.ID)
	}
	scope, e := contract.NewVerificationScope(acceptance, []contract.VerificationObject{{ID: "program", Kind: "program", Version: plan.SubjectVersion, Criteria: criteria, Ruleset: "acceptance-commands", RulesetVersion: "v1"}, {ID: "review", Kind: "review", Version: plan.SubjectVersion, Criteria: criteria, Ruleset: "independent-review", RulesetVersion: "v1"}})
	if e != nil {
		return nil, e
	}
	m, e := contract.NewCoverageManifest(scope)
	if e != nil {
		return nil, e
	}
	programRef.TruncatedPreview = ""
	reviewRef.TruncatedPreview = ""
	updates := []contract.CoverageUpdate{{ObjectID: "program", Status: contract.CoveragePending}, {ObjectID: "program", Status: contract.CoverageRunning}, {ObjectID: "program", Status: contract.CoverageCompleted, EvidenceRef: &programRef, SubjectVersion: plan.SubjectVersion, VerifierID: string(plan.Coordinates.ProgramRunID), RulesetVersion: "v1"}, {ObjectID: "review", Status: contract.CoveragePending}, {ObjectID: "review", Status: contract.CoverageRunning}, {ObjectID: "review", Status: contract.CoverageCompleted, EvidenceRef: &reviewRef, SubjectVersion: plan.SubjectVersion, VerifierID: string(run.ID), RulesetVersion: "v1"}}
	coverage, e := m.ApplyBound(scope, updates)
	if e != nil {
		return nil, e
	}
	sum, e := coverage.Summary(scope)
	if e != nil {
		return nil, e
	}
	evaluation, e := contract.EvaluateAcceptanceVerdict(contract.EvaluationInput{Acceptance: acceptance, Coverage: sum, Evidence: &evidence})
	if e != nil || !sum.Complete || evaluation.Verdict != contract.VerdictPassed {
		return nil, errors.Join(workflow.ErrConflict, e)
	}
	return contract.EncodeRedactedJSON(struct {
		RunID        domain.RunID          `json:"run_id"`
		Response     string                `json:"response"`
		Verification dagReviewZeroReportV1 `json:"verification"`
	}{run.ID, run.LastAssistantMessage, dagReviewZeroReportV1{plan.Coordinates.WorkerRunID, plan.Coordinates.ProgramRunID, run.ID, scope, coverage, dagReviewZeroFindingsV1{BlockingIDs: slices.Clone(evaluation.BlockingFindings)}, evaluation}})
}

func dagReviewPathV1(p string) bool {
	return p != "" && p != "." && p != ".." && !strings.HasPrefix(p, "../") && !strings.Contains(p, "\\") && !path.IsAbs(p) && path.Clean(p) == p
}

type dagReviewToolResultV1 struct {
	ToolName           string              `json:"tool_name"`
	Result             contract.ToolResult `json:"result"`
	ResultRef          *contract.Ref       `json:"result_ref"`
	ResultStorageError string              `json:"result_storage_error"`
	HookActions        json.RawMessage     `json:"hook_actions"`
	Retained           json.RawMessage     `json:"retained_patch_disposition_v1"`
}

func checkDAGReviewResultV1(ev domain.Event, raw []byte, tool string) (contract.ToolResult, error) {
	var v dagReviewToolResultV1
	if json.Unmarshal(ev.Payload, &v) != nil || v.ToolName != tool || !v.Result.OK || v.Result.Code != "ok" || v.Result.Truncated || v.ResultStorageError != "" || len(v.HookActions) != 0 || len(v.Retained) != 0 || !dagProgramArtifactMatchesV1(v.ResultRef, raw, "application/json", 2<<20) {
		return contract.ToolResult{}, workflow.ErrConflict
	}
	expected, e := contract.EncodeRedactedJSON(v.Result)
	if e != nil || !bytes.Equal(expected, raw) {
		return contract.ToolResult{}, errors.Join(workflow.ErrConflict, e)
	}
	return v.Result, nil
}

// Final applied file contents must be independently read. Deletes, unknown or
// retained unresolved publications and unlocated mutations fail closed.
func dagReviewChangedFilesV1(events []domain.Event, artifacts map[domain.OperationID][]byte) (map[string]string, error) {
	type mutation struct {
		Tool    string `json:"tool_name"`
		Class   string `json:"side_effect_class"`
		Barrier bool   `json:"mutation_barrier"`
		Path    string `json:"planned_path"`
		Before  string `json:"planned_before"`
		After   string `json:"planned_after"`
	}
	pending := make(map[domain.OperationID]mutation)
	grantRules := make(map[domain.OperationID]string)
	allowed := make(map[domain.OperationID]bool)
	changes := make(map[string]string)
	used := 0
	total := 0
	for _, ev := range events {
		if ev.Type == domain.EventOperationReconciled {
			return nil, workflow.ErrConflict
		}
		switch ev.Type {
		case domain.EventApprovalGranted, domain.EventApprovalGrantedScopedV1:
			if ev.OperationID == nil {
				return nil, workflow.ErrConflict
			}
			if _, ok := grantRules[*ev.OperationID]; ok {
				return nil, workflow.ErrConflict
			}
			rule := "approved_once"
			if ev.Type == domain.EventApprovalGrantedScopedV1 {
				rule = domain.ScopedApprovalRuleV1
			}
			grantRules[*ev.OperationID] = rule
		case domain.EventPolicyDecided:
			if ev.OperationID == nil {
				return nil, workflow.ErrConflict
			}
			var v struct {
				Effect string `json:"effect"`
				Rule   string `json:"rule"`
			}
			if json.Unmarshal(ev.Payload, &v) != nil {
				return nil, workflow.ErrConflict
			}
			if rule, ok := grantRules[*ev.OperationID]; ok && v.Effect == "allow" && v.Rule == rule {
				allowed[*ev.OperationID] = true
			}
		case domain.EventOperationStarted:
			var m mutation
			if ev.OperationID == nil || json.Unmarshal(ev.Payload, &m) != nil {
				return nil, workflow.ErrConflict
			}
			if m.Class != "workspace" && m.Class != "process" {
				if m.Class != "none" || m.Barrier || (m.Tool != "list_files" && m.Tool != "read_file" && m.Tool != "search_text") {
					return nil, workflow.ErrConflict
				}
				continue
			}
			if m.Tool != "apply_patch" || m.Class != "workspace" || m.Barrier || !allowed[*ev.OperationID] || !dagReviewPathV1(m.Path) || !contract.ValidEvidenceDigest(m.After) || m.Before == m.After || (m.Before != "absent" && !contract.ValidEvidenceDigest(m.Before)) {
				return nil, workflow.ErrConflict
			}
			if _, ok := pending[*ev.OperationID]; ok {
				return nil, workflow.ErrConflict
			}
			pending[*ev.OperationID] = m
		case domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventOperationCancelled:
			if ev.OperationID == nil {
				return nil, workflow.ErrConflict
			}
			m, ok := pending[*ev.OperationID]
			if !ok {
				continue
			}
			if ev.Type != domain.EventOperationSucceeded {
				return nil, workflow.ErrConflict
			}
			raw := artifacts[*ev.OperationID]
			if total > 32<<20-len(raw) {
				return nil, workflow.ErrConflict
			}
			total += len(raw)
			result, e := checkDAGReviewResultV1(ev, raw, m.Tool)
			var body struct {
				Path   string `json:"path"`
				Before string `json:"before_hash"`
				After  string `json:"after_hash"`
			}
			if e != nil || json.Unmarshal(result.Data, &body) != nil || body.Path != m.Path || body.Before != m.Before || body.After != m.After || result.SHA256 != m.After || result.Bytes < 0 {
				return nil, errors.Join(workflow.ErrConflict, e)
			}
			if prev, ok := changes[m.Path]; ok && prev != m.Before {
				return nil, workflow.ErrConflict
			}
			changes[m.Path] = m.After
			delete(pending, *ev.OperationID)
			used++
		}
	}
	if len(pending) != 0 || len(changes) == 0 || used != len(artifacts) {
		return nil, workflow.ErrConflict
	}
	return changes, nil
}

func verifyGoalDAGReviewTerminalProofV1(original []workflow.Event, event workflow.Event, definitionJSON []byte, proof GoalDAGReviewFinishedEvidenceV1) (GoalDAGReviewCoordinatesV1, error) {
	var zero GoalDAGReviewCoordinatesV1
	if len(original) != 6 || len(proof.ReviewEvents) == 0 || len(proof.ReviewEvents) > 65536 || len(proof.ReviewReceipt) == 0 || len(proof.ReviewReceipt) > 1<<20 || len(proof.ReviewOutput) == 0 || len(proof.ReviewOutput) > 256<<10 {
		return zero, workflow.ErrConflict
	}
	before, e := workflow.Project(original[:5])
	if e != nil || before == nil {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	coords, e := verifyGoalDAGReviewPlanV1(original[:5], before, original[5], definitionJSON, proof.Prior)
	if e != nil {
		return zero, e
	}
	var plan GoalDAGReviewPlanV1
	var def workflow.Definition
	var start workflow.StepStartedPayload
	if json.Unmarshal(proof.Prior.ReviewPlan, &plan) != nil || json.Unmarshal(definitionJSON, &def) != nil || def.Verification == nil || json.Unmarshal(original[5].Payload, &start) != nil {
		return zero, workflow.ErrConflict
	}
	changes, e := dagReviewChangedFilesV1(proof.Prior.Program.WorkerEvents, proof.WorkerPatchResults)
	if e != nil {
		return zero, e
	}
	events := proof.ReviewEvents
	first, last := events[0], events[len(events)-1]
	if first.Type != domain.EventRunCreated || first.EventID != coords.ReviewCreationEventID || first.OccurredAt.Before(original[5].OccurredAt) || last.Type != domain.EventRunCompleted || event.OccurredAt.Before(last.OccurredAt) {
		return zero, workflow.ErrConflict
	}
	run, e := domain.Replay(events)
	worker, we := domain.Replay(proof.Prior.Program.WorkerEvents)
	if e != nil || we != nil || run.ID != coords.ReviewRunID || run.WorkspaceHash != event.WorkspaceHash || run.Workspace != worker.Workspace || run.ConfigFingerprint != start.ConfigFingerprint || run.SessionID != "" || run.ParentRunID != "" || run.PrevRunID != "" || run.ForkSource != nil || len(run.Children) != 0 || run.State != domain.RunCompleted || run.LastMutationSeq != 0 || run.PendingApproval != nil || run.PendingOperation != nil || run.CurrentTurn != nil || run.WorkspaceObservation != plan.SubjectVersion || run.LastVerificationSeq == 0 || run.LastVerificationSeq > uint64(len(events)) {
		return zero, errors.Join(workflow.ErrConflict, e, we)
	}
	var created struct {
		domain.RunCreatedPayload
		ConfigRef                *contract.Ref `json:"config_ref"`
		TaskRef                  *contract.Ref `json:"task_ref"`
		WorkflowMaxModelRequests uint64        `json:"workflow_max_model_requests"`
	}
	if json.Unmarshal(first.Payload, &created) != nil || created.Task != string(proof.Prior.ReviewPrompt) || created.GoalDAGPermissionRouteV1 != nil || len(created.PriorContextRef) != 0 || len(created.ProjectInstructionsRef) != 0 || created.WorkflowMaxModelRequests != def.MaxModelRequests || !dagProgramArtifactMatchesV1(created.TaskRef, proof.Prior.ReviewPlan, "application/vnd.yifold.goal-dag-review-plan-v1+json", 1<<20) || !dagProgramArtifactMatchesV1(created.ConfigRef, proof.Prior.FrozenReviewerConfig, "application/json", 1<<20) || contract.ValidateFrozenRunConfig(events, proof.Prior.FrozenReviewerConfig) != nil {
		return zero, workflow.ErrConflict
	}
	var completed domain.RunCompletedPayload
	if json.Unmarshal(last.Payload, &completed) != nil || !utf8.ValidString(completed.FinalResponse) || len(completed.FinalResponse) > 32<<10 || strings.TrimSpace(completed.FinalResponse) != `{"findings":[]}` || run.LastAssistantMessage != completed.FinalResponse {
		return zero, workflow.ErrConflict
	}
	if e = verifyDAGReviewReadChainV1(events, plan, run, changes, proof.ReviewToolResults); e != nil {
		return zero, e
	}
	anchor := workflow.RunAnchor{Sequence: last.Seq, EventHash: last.EventHash}
	wantReceipt, e := contract.EncodeRedactedJSON(struct {
		RunID          domain.RunID            `json:"run_id"`
		Terminal       workflow.RunAnchor      `json:"terminal"`
		SubjectVersion string                  `json:"subject_version"`
		Findings       dagReviewZeroFindingsV1 `json:"findings"`
	}{run.ID, anchor, plan.SubjectVersion, dagReviewZeroFindingsV1{BlockingIDs: []string{}}})
	if e != nil || !bytes.Equal(wantReceipt, proof.ReviewReceipt) {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	var acceptance contract.AcceptanceEvidence
	var pf domain.VerificationFinishedPayload
	var programRef contract.Ref
	if json.Unmarshal(proof.Prior.Program.AcceptanceEvidence, &acceptance) != nil || json.Unmarshal(proof.Prior.Program.ProgramEvents[11].Payload, &pf) != nil || json.Unmarshal(pf.EvidenceRef, &programRef) != nil {
		return zero, workflow.ErrConflict
	}
	reviewRef := contract.Ref{SHA256: reviewDigestV1(proof.ReviewReceipt), Bytes: int64(len(proof.ReviewReceipt)), MediaType: "application/json"}
	want, e := dagReviewZeroOutputV1(plan, run, *def.Verification, acceptance, programRef, reviewRef)
	var finished workflow.StepFinishedPayload
	if e != nil || !bytes.Equal(want, proof.ReviewOutput) || json.Unmarshal(event.Payload, &finished) != nil || finished.Terminal == nil || *finished.Terminal != anchor || finished.Output.SHA != reviewDigestV1(want) {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	return coords, nil
}

func RequireColdGoalDAGReviewFinishedReservationV1(ctx context.Context, path string, expected os.FileInfo, workspace string, id workflow.ID, head ColdWorkflowHeadV1, c GoalDAGReviewCoordinatesV1) (err error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || workspace == "" || !workflow.IsGoalDAGClaimWorkflowIDV1(id) || head.Sequence != 7 || !validColdWorkflowHeadV1(head) || !c.valid() {
		return workflow.ErrConflict
	}
	before, e := observeColdWorkflowFilesV1(path)
	if e != nil || !sameColdWorkflowFileV1(before.database, expected) {
		return errors.Join(workflow.ErrConflict, e)
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		ce := db.Close()
		after, e := observeColdWorkflowFilesV1(path)
		if ce != nil || e != nil || !before.same(after) || ctx.Err() != nil {
			err = errors.Join(err, workflow.ErrConflict, ce, e, ctx.Err())
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = verifyGoalDAGWorkflowSchemaV1(ctx, tx); e != nil {
		return e
	}
	var foreign int
	if e = tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash<>? LIMIT 1`, workspace).Scan(&foreign); !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(workflow.ErrConflict, e)
	}
	events, e := loadTaskParallelEventsV2(ctx, tx, id)
	if e != nil || len(events) != 7 || events[6].EventHash != head.EventHash {
		return errors.Join(workflow.ErrConflict, e)
	}
	m, e := validateGoalDAGOwnerMarkerV1(ctx, tx, events, id, workspace)
	if e != nil || m.WorkerRunID != string(c.WorkerRunID) || m.WorkerCreationEventID != c.WorkerCreationEventID {
		return errors.Join(workflow.ErrConflict, e)
	}
	var p, r workflow.StepStartedPayload
	if json.Unmarshal(events[3].Payload, &p) != nil || json.Unmarshal(events[5].Payload, &r) != nil || p.RunID != string(c.ProgramRunID) || p.CreationEventID != c.ProgramCreationEventID || r.RunID != string(c.ReviewRunID) || r.CreationEventID != c.ReviewCreationEventID {
		return workflow.ErrConflict
	}
	if e = verifyGoalDAGReviewOwnersTxV1(ctx, tx, workspace, id, c, true); e != nil {
		return e
	}
	return tx.Rollback()
}

func AppendGoalDAGClaimReviewFinishedV1(ctx context.Context, path string, expected os.FileInfo, head ColdWorkflowHeadV1, draft workflow.EventDraft, definitionJSON []byte, proof GoalDAGReviewFinishedEvidenceV1) (workflow.Event, error) {
	var zero workflow.Event
	if ctx == nil || ctx.Err() != nil || expected == nil || head.Sequence != 6 || !validColdWorkflowHeadV1(head) || draft.Type != workflow.EventStepFinished || draft.OccurredAt.IsZero() || draft.OccurredAt.Location() != time.UTC || !workflow.IsGoalDAGClaimWorkflowIDV1(draft.WorkflowID) || len(draft.Payload) > workflow.MaxGoalDAGClaimIntentPayloadBytesV1 {
		return zero, workflow.ErrConflict
	}
	var finished workflow.StepFinishedPayload
	if json.Unmarshal(draft.Payload, &finished) != nil {
		return zero, workflow.ErrConflict
	}
	event, err := workflow.NewEvent(draft, 7, head.EventHash)
	if err != nil || event.SchemaVersion != workflow.SchemaVersion {
		return zero, errors.Join(workflow.ErrConflict, err)
	}
	before, err := observeColdWorkflowFilesV1(path)
	if err != nil || !sameColdWorkflowFileV1(before.database, expected) || before.wal != nil || before.shm != nil {
		return zero, errors.Join(workflow.ErrConflict, err)
	}
	// Strict schema preflight itself is immutable and cannot initialize sidecars.
	ro, err := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if err != nil {
		return zero, err
	}
	ro.SetMaxOpenConns(1)
	pre, err := ro.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return zero, errors.Join(err, ro.Close())
	}
	_, err = verifyGoalDAGReviewFinishedCandidateTxV1(ctx, pre, event, head, definitionJSON, proof)
	err = errors.Join(err, pre.Rollback(), ro.Close())
	after, obsErr := observeColdWorkflowFilesV1(path)
	if err != nil || obsErr != nil || !before.same(after) {
		return zero, errors.Join(workflow.ErrConflict, err, obsErr)
	}
	// Use the original WAL database in rw (not rwc) and FULL synchronization;
	// no schema/DDL migration path, only exact Reviewer settlement within one write transaction.
	db, err := sql.Open("sqlite", sqliteDSN(path, "mode=rw&_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)"))
	if err != nil {
		return zero, err
	}
	db.SetMaxOpenConns(1)
	closed := false
	defer func() {
		if !closed {
			_ = db.Close()
		}
	}()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	current, e := taskParallelDecisionDeliveryFileV1(path, before.database)
	if e != nil || !sameColdWorkflowFileV1(current, before.database) || verifyGoalDAGWritePathV1(path, before) != nil {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	if err = verifyTaskParallelDecisionDeliveryDurabilityV1(ctx, tx); err != nil {
		return zero, err
	}
	coords, err := verifyGoalDAGReviewFinishedCandidateTxV1(ctx, tx, event, head, definitionJSON, proof)
	if err != nil {
		return zero, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.Format(time.RFC3339Nano), event.Type, []byte(event.Payload), event.PrevHash, event.EventHash)
	if err != nil {
		return zero, err
	}
	if err = verifyGoalDAGWritePathV1(path, before); err != nil {
		return zero, err
	}
	// Re-scan in the same transaction after the insert: exact six owners.
	if err = verifyGoalDAGReviewOwnersTxV1(ctx, tx, draft.WorkspaceHash, draft.WorkflowID, coords, true); err != nil {
		return zero, errors.Join(errors.New("post-insert Reviewer owner proof"), err)
	}
	if err = tx.Commit(); err != nil {
		return event, errors.Join(ErrGoalDAGClaimReviewFinishedUnconfirmedV1, err)
	}
	if err = db.Close(); err != nil {
		return event, errors.Join(ErrGoalDAGClaimReviewFinishedUnconfirmedV1, err)
	}
	closed = true
	final, e := observeColdWorkflowFilesV1(path)
	if e != nil || !os.SameFile(before.database, final.database) || !os.SameFile(before.directory, final.directory) {
		return event, errors.Join(ErrGoalDAGClaimReviewFinishedUnconfirmedV1, e)
	}
	readback, e := ReadColdWorkflowChainV1(ctx, path, final.database, event.WorkspaceHash, event.WorkflowID, &ColdWorkflowHeadV1{Sequence: 7, EventHash: event.EventHash})
	if e != nil || len(readback.Events) != 7 || readback.Events[5].EventHash != head.EventHash || readback.Events[6].EventID != event.EventID || readback.Snapshot.GoalDAGClaimIntent == nil {
		return event, errors.Join(ErrGoalDAGClaimReviewFinishedUnconfirmedV1, e)
	}
	if e = RequireColdGoalDAGReviewFinishedReservationV1(ctx, path, final.database, event.WorkspaceHash, event.WorkflowID, ColdWorkflowHeadV1{Sequence: 7, EventHash: event.EventHash}, coords); e != nil {
		return event, errors.Join(ErrGoalDAGClaimReviewFinishedUnconfirmedV1, e)
	}
	return event, nil
}

func verifyDAGReviewReadChainV1(events []domain.Event, plan GoalDAGReviewPlanV1, run domain.RunProjection, changes map[string]string, artifacts map[domain.OperationID][]byte) error {
	type operation struct {
		Tool    string
		Path    string
		Started bool
	}
	ops := make(map[domain.OperationID]operation)
	requests := make(map[domain.AttemptID]bool)
	covered := make(map[string]bool)
	appends := make(map[domain.OperationID][]byte)
	type call struct {
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	type callKey struct {
		Turn domain.TurnID
		ID   string
	}
	calls := make(map[callKey]call)
	finalModelText := ""
	finalAssistant := false
	used, total := 0, 0
	for i, ev := range events {
		if ev.RunID != run.ID || ev.WorkspaceHash != run.WorkspaceHash || ev.OccurredAt.IsZero() || ev.OccurredAt.Location() != time.UTC || (i > 0 && ev.OccurredAt.Before(events[i-1].OccurredAt)) || len(ev.Payload) > 2<<20 || total > 64<<20-len(ev.Payload) {
			return workflow.ErrConflict
		}
		total += len(ev.Payload)
		switch ev.Type {
		case domain.EventRunCreated, domain.EventRunCompleted, domain.EventTurnOpened, domain.EventTurnClosed, domain.EventVerificationStarted, domain.EventVerificationFinished:
		case domain.EventRunStarted:
			var m map[string]json.RawMessage
			if json.Unmarshal(ev.Payload, &m) != nil {
				return workflow.ErrConflict
			}
			if _, ok := m[domain.GoalDAGPermissionAdmissionFieldV1]; ok {
				return workflow.ErrConflict
			}
		case domain.EventModelRequestStarted:
			if ev.AttemptID == nil || *ev.AttemptID == "" {
				return workflow.ErrConflict
			}
			if _, ok := requests[*ev.AttemptID]; ok {
				return workflow.ErrConflict
			}
			requests[*ev.AttemptID] = false
		case domain.EventModelResponseFinished:
			if ev.AttemptID == nil {
				return workflow.ErrConflict
			}
			closed, ok := requests[*ev.AttemptID]
			if !ok || closed {
				return workflow.ErrConflict
			}
			requests[*ev.AttemptID] = true
			if ev.TurnID == nil {
				return workflow.ErrConflict
			}
			var response struct {
				Text  string `json:"text"`
				Calls []call `json:"tool_calls"`
			}
			if json.Unmarshal(ev.Payload, &response) != nil {
				return workflow.ErrConflict
			}
			finalModelText = response.Text
			if len(response.Calls) == 0 {
				finalAssistant = true
			} else {
				finalAssistant = false
			}
			for _, c := range response.Calls {
				key := callKey{*ev.TurnID, c.ID}
				if c.ID == "" || c.Name == "" || len(c.Arguments) == 0 {
					return workflow.ErrConflict
				}
				if _, ok := calls[key]; ok {
					return workflow.ErrConflict
				}
				calls[key] = c
			}
		case domain.EventAssistantMessageAppended:
			var a domain.AssistantMessagePayload
			if !finalAssistant || json.Unmarshal(ev.Payload, &a) != nil || a.Text != finalModelText {
				return workflow.ErrConflict
			}
		case domain.EventToolCallProposed:
			if ev.OperationID == nil {
				return workflow.ErrConflict
			}
			if _, ok := ops[*ev.OperationID]; ok {
				return workflow.ErrConflict
			}
			var v struct {
				CallID    string          `json:"call_id"`
				Tool      string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			var a struct {
				Path string `json:"path"`
			}
			if json.Unmarshal(ev.Payload, &v) != nil || (v.Tool != "read_file" && v.Tool != "list_files" && v.Tool != "search_text") {
				return workflow.ErrConflict
			}
			if ev.TurnID == nil {
				return workflow.ErrConflict
			}
			key := callKey{*ev.TurnID, v.CallID}
			c, ok := calls[key]
			args, ae := canonicaljson.NormalizeObjectMembers(v.Arguments)
			want, we := canonicaljson.NormalizeObjectMembers(c.Arguments)
			if !ok || c.Name != v.Tool || ae != nil || we != nil || !bytes.Equal(args, want) {
				return workflow.ErrConflict
			}
			delete(calls, key)
			if v.Tool == "read_file" && (json.Unmarshal(v.Arguments, &a) != nil || !dagReviewPathV1(a.Path)) {
				return workflow.ErrConflict
			}
			ops[*ev.OperationID] = operation{Tool: v.Tool, Path: a.Path}
		case domain.EventPolicyDecided:
			var v struct {
				Effect string `json:"effect"`
			}
			if ev.OperationID == nil || json.Unmarshal(ev.Payload, &v) != nil || v.Effect != "allow" {
				return workflow.ErrConflict
			}
			if _, ok := ops[*ev.OperationID]; !ok {
				return workflow.ErrConflict
			}
		case domain.EventOperationStarted:
			if ev.OperationID == nil {
				return workflow.ErrConflict
			}
			op, ok := ops[*ev.OperationID]
			var v struct {
				Tool    string `json:"tool_name"`
				Class   string `json:"side_effect_class"`
				Barrier bool   `json:"mutation_barrier"`
			}
			if !ok || op.Started || json.Unmarshal(ev.Payload, &v) != nil || v.Tool != op.Tool || v.Class != "none" || v.Barrier {
				return workflow.ErrConflict
			}
			op.Started = true
			ops[*ev.OperationID] = op
		case domain.EventOperationSucceeded:
			if ev.OperationID == nil {
				return workflow.ErrConflict
			}
			op, ok := ops[*ev.OperationID]
			if !ok || !op.Started {
				return workflow.ErrConflict
			}
			raw := artifacts[*ev.OperationID]
			if total > 64<<20-len(raw) {
				return workflow.ErrConflict
			}
			total += len(raw)
			result, e := checkDAGReviewResultV1(ev, raw, op.Tool)
			if e != nil {
				return e
			}
			used++
			delete(ops, *ev.OperationID)
			appends[*ev.OperationID] = raw
			if op.Tool == "read_file" {
				var body struct {
					Path       string `json:"path"`
					Content    string `json:"content"`
					Offset     *int64 `json:"offset"`
					TotalBytes *int64 `json:"total_bytes"`
				}
				if json.Unmarshal(result.Data, &body) != nil || body.Path != op.Path || body.Offset == nil || *body.Offset != 0 || body.TotalBytes == nil || *body.TotalBytes != result.Bytes || int64(len(body.Content)) != result.Bytes || reviewDigestV1([]byte(body.Content)) != result.SHA256 {
					return workflow.ErrConflict
				}
				if sha, ok := changes[body.Path]; ok && sha == result.SHA256 {
					covered[body.Path] = true
				}
			}
		case domain.EventToolResultAppended:
			if ev.OperationID == nil {
				return workflow.ErrConflict
			}
			want, ok := appends[*ev.OperationID]
			var v contract.ToolResult
			if !ok || json.Unmarshal(ev.Payload, &v) != nil {
				return workflow.ErrConflict
			}
			raw, e := contract.EncodeRedactedJSON(v)
			if e != nil || !bytes.Equal(raw, want) {
				return workflow.ErrConflict
			}
			delete(appends, *ev.OperationID)
		default:
			return workflow.ErrConflict
		}
	}
	if len(requests) == 0 || uint64(len(requests)) > plan.ReviewerMaxModelRequests || len(ops) != 0 || len(appends) != 0 || len(calls) != 0 || !finalAssistant || finalModelText != run.LastAssistantMessage || used != len(artifacts) || len(covered) != len(changes) {
		return workflow.ErrConflict
	}
	for _, closed := range requests {
		if !closed {
			return workflow.ErrConflict
		}
	}
	finish := events[run.LastVerificationSeq-1]
	var f domain.VerificationFinishedPayload
	if finish.Type != domain.EventVerificationFinished || finish.TurnID == nil || json.Unmarshal(finish.Payload, &f) != nil || f.VerificationID == "" {
		return workflow.ErrConflict
	}
	for i := int(run.LastVerificationSeq) - 2; i >= 0; i-- {
		ev := events[i]
		if ev.Type != domain.EventVerificationStarted || ev.TurnID == nil || *ev.TurnID != *finish.TurnID {
			continue
		}
		var st struct {
			ID              string `json:"verification_id"`
			LastMutationSeq uint64 `json:"last_mutation_seq"`
			Subject         string `json:"workspace_observation"`
		}
		if json.Unmarshal(ev.Payload, &st) != nil || st.ID != f.VerificationID || st.LastMutationSeq != 0 || st.Subject != plan.SubjectVersion {
			return workflow.ErrConflict
		}
		return nil
	}
	return workflow.ErrConflict
}

func verifyGoalDAGReviewFinishedCandidateTxV1(ctx context.Context, tx *sql.Tx, event workflow.Event, head ColdWorkflowHeadV1, definitionJSON []byte, proof GoalDAGReviewFinishedEvidenceV1) (GoalDAGReviewCoordinatesV1, error) {
	var zero GoalDAGReviewCoordinatesV1
	if e := verifyGoalDAGWorkflowSchemaV1(ctx, tx); e != nil {
		return zero, e
	}
	var foreign int
	if e := tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash<>? LIMIT 1`, event.WorkspaceHash).Scan(&foreign); !errors.Is(e, sql.ErrNoRows) {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	var count, blobs int
	if e := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(CASE WHEN typeof(payload_json)='blob' AND length(payload_json) BETWEEN 1 AND ? THEN 1 ELSE 0 END),0) FROM workflow_events WHERE workflow_id=?`, workflow.MaxGoalDAGClaimIntentPayloadBytesV1, event.WorkflowID).Scan(&count, &blobs); e != nil || count != 6 || blobs != 6 {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	original, e := loadTaskParallelEventsV2(ctx, tx, event.WorkflowID)
	if e != nil || len(original) != 6 || original[5].EventHash != head.EventHash {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	if _, e = validateGoalDAGOwnerMarkerV1(ctx, tx, original, event.WorkflowID, event.WorkspaceHash); e != nil {
		return zero, e
	}
	after, e := workflow.Project(append(append([]workflow.Event{}, original...), event))
	if e != nil || after == nil || after.LastSeq != 7 || after.Finished || after.Steps[2].State != workflow.StepSucceeded || after.Steps[3].State != workflow.StepPending {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	coords, e := verifyGoalDAGReviewTerminalProofV1(original, event, definitionJSON, proof)
	if e != nil {
		return zero, e
	}
	if e = verifyGoalDAGReviewOwnersTxV1(ctx, tx, event.WorkspaceHash, event.WorkflowID, coords, true); e != nil {
		return zero, e
	}
	return coords, nil
}
