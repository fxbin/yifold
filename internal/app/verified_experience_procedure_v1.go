//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// A narrow demonstrated procedure, not a generic extraction of model text.
// Only two complete original native operations: a whole-file read and a
// reviewed update whose true preimage is that read result. The caller must
// have independently established the original accepted Task/Worker history.
func verifiedProcedureReadUpdateV1(events []domain.Event) (domain.Event, domain.Event, bool) {
	var zero domain.Event
	var starts []domain.Event
	proposals := 0
	for _, e := range events {
		switch e.Type {
		case domain.EventOperationReconciled, domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventApprovalDenied:
			return zero, zero, false
		case domain.EventToolCallProposed:
			proposals++
			if proposals > 2 {
				return zero, zero, false
			}
		case domain.EventOperationStarted:
			starts = append(starts, e)
			if len(starts) > 2 {
				return zero, zero, false
			}
		}
	}
	if len(starts) != 2 || proposals != 2 {
		return zero, zero, false
	}
	read, ok := candidateSourceOperationAt(events, starts[0], "read_file")
	if !ok {
		return zero, zero, false
	}
	update, ok := candidateSourceOperationAt(events, starts[1], "apply_patch")
	if !ok || read.appended.Seq >= update.proposed.Seq {
		return zero, zero, false
	}
	var rs, us candidateSourceStart
	if json.Unmarshal(starts[0].Payload, &rs) != nil || json.Unmarshal(starts[1].Payload, &us) != nil || rs.ToolName != "read_file" || (rs.SideEffectClass != "" && rs.SideEffectClass != "none") || us.ToolName != "apply_patch" || us.SideEffectClass != "workspace" {
		return zero, zero, false
	}
	var readArgs struct {
		Tool string `json:"tool_name"`
		Args struct {
			Path string `json:"path"`
		} `json:"arguments"`
	}
	var readData struct {
		Path   string `json:"path"`
		Total  int64  `json:"total_bytes"`
		Offset int64  `json:"offset"`
	}
	if json.Unmarshal(read.proposed.Payload, &readArgs) != nil || readArgs.Tool != "read_file" || json.Unmarshal(read.result.Data, &readData) != nil || readData.Path == "" || readData.Path != readArgs.Args.Path || readData.Offset != 0 || readData.Total != read.result.Bytes || readData.Total <= 0 || !contract.ValidEvidenceDigest(read.result.SHA256) {
		return zero, zero, false
	}
	var updateArgs struct {
		Tool string `json:"tool_name"`
		Args struct {
			Path         string            `json:"path"`
			Mode         string            `json:"mode"`
			Before       string            `json:"expected_sha256"`
			Content      *json.RawMessage  `json:"content"`
			Replacements []json.RawMessage `json:"replacements"`
		} `json:"arguments"`
	}
	var updateData struct {
		Path   string `json:"path"`
		Before string `json:"before_hash"`
		After  string `json:"after_hash"`
	}
	if json.Unmarshal(update.proposed.Payload, &updateArgs) != nil || updateArgs.Tool != "apply_patch" || updateArgs.Args.Path != readData.Path || updateArgs.Args.Mode != "update" || updateArgs.Args.Content != nil || len(updateArgs.Args.Replacements) == 0 || updateArgs.Args.Before != read.result.SHA256 || us.PlannedPath != readData.Path || us.PlannedBefore != read.result.SHA256 || !contract.ValidEvidenceDigest(us.PlannedAfter) || us.PlannedAfter == us.PlannedBefore || json.Unmarshal(update.result.Data, &updateData) != nil || updateData.Path != us.PlannedPath || updateData.Before != us.PlannedBefore || updateData.After != us.PlannedAfter || update.result.SHA256 != us.PlannedAfter {
		return zero, zero, false
	}
	return read.succeeded, update.succeeded, true
}

// Reuse the strict B126 acceptance proof; re-open only the exact two original
// attempt chains at its unchanged cold physical journal and Workflow pins.
func readVerifiedProcedureEvidenceV1(ctx context.Context, scope TaskScope, q AcceptedRunExperienceSelectionV1, reference memory.VerifiedExperienceReferenceV1) (memory.VerifiedProcedureEvidenceV1, error) {
	return readVerifiedProcedureEvidenceWithSelectedV1(ctx, scope, q, reference, nil)
}
func readVerifiedProcedureEvidenceWithSelectedV1(ctx context.Context, scope TaskScope, q AcceptedRunExperienceSelectionV1, reference memory.VerifiedExperienceReferenceV1, selected *verifiedProcedureSelectedSourceV1) (memory.VerifiedProcedureEvidenceV1, error) {
	var zero memory.VerifiedProcedureEvidenceV1
	fail := func() (memory.VerifiedProcedureEvidenceV1, error) { return zero, ErrRunExperiencePreviewV1 }
	f, e := readAcceptedRunCriterionWithSelectedColdV1(ctx, scope, q, selected)
	if e != nil || f.evidence != reference.Accepted {
		return fail()
	}
	hash, state := f.scope.WorkspaceHash, scope.StateDir
	taskPath := scope.databasePath(hash)
	jpath := filepath.Join(filepath.Dir(taskPath), "runs.db")
	wpath := workflowDBPath(state, hash)
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, wpath, f.dbPins[wpath], hash, workflow.ID(q.Workflow.WorkflowID), &workflowsqlite.ColdWorkflowHeadV1{Sequence: q.Workflow.Sequence, EventHash: strings.TrimPrefix(q.Workflow.EventHash, "sha256:")})
	if e != nil || chain.Snapshot == nil {
		return fail()
	}
	snap := chain.Snapshot
	j, e := journalsqlite.OpenBuilderJoinColdV1(ctx, jpath, f.dbPins[jpath])
	if e != nil {
		return fail()
	}
	defer j.Close()
	reader := newWorkflowAttemptEvidenceReader(j, hash)
	var workerEvents, programEvents []domain.Event
	var workerMutation, programVerify uint64
	for i, step := range []string{taskWorkerStepID, taskProgramStepID} {
		ids := []domain.RunID{q.WorkerRunID, q.ProgramRunID}
		kinds := []string{workflow.StepKindExecute, workflow.StepKindVerify}
		a := snap.Attempts[step]
		if len(a) != 1 || a[0].RunID != ids[i] || a[0].Number != 1 || a[0].State != workflow.StepSucceeded || a[0].Terminal == nil {
			return fail()
		}
		run, events, e := reader(ctx, builderAgentAttemptSession(snap, step, kinds[i]), a[0])
		if e != nil || run.State != domain.RunCompleted || len(events) == 0 || !f.unchanged(ctx, scope) {
			return fail()
		}
		if i == 0 {
			workerEvents = events
			workerMutation = run.LastMutationSeq
		} else {
			programEvents = events
			programVerify = run.LastVerificationSeq
		}
	}
	read, update, ok := verifiedProcedureReadUpdateV1(workerEvents)
	if !ok || update.OperationID == nil {
		return fail()
	}
	// The native projection records the mutation barrier at OperationStarted,
	// not success. Bind that exact start to the verified successful operation.
	matched := 0
	for _, ev := range workerEvents {
		if ev.Type == domain.EventOperationStarted && ev.OperationID != nil && *ev.OperationID == *update.OperationID && ev.Seq == workerMutation && ev.Seq < update.Seq {
			matched++
		}
	}
	if matched != 1 {
		return fail()
	}
	var verified domain.Event
	for _, ev := range programEvents {
		if ev.Type == domain.EventModelRequestStarted {
			return fail()
		}
		if ev.Type != domain.EventVerificationFinished {
			continue
		}
		var p domain.VerificationFinishedPayload
		if verified.Seq != 0 || json.Unmarshal(ev.Payload, &p) != nil || !p.OK || p.VerificationID == "" || len(p.EvidenceRef) == 0 {
			return fail()
		}
		verified = ev
	}
	if verified.Seq == 0 || verified.Seq != programVerify || !f.unchanged(ctx, scope) {
		return fail()
	}
	if e = j.Close(); e != nil || !f.unchanged(ctx, scope) || selected != nil && selected.require(ctx, scope, q, f.dbPins[wpath]) != nil {
		return fail()
	}
	return memory.VerifiedProcedureEvidenceV1{ReadSucceeded: experienceAnchorV1(read), UpdateSucceeded: experienceAnchorV1(update), ProgramVerified: experienceAnchorV1(verified), ReviewHead: f.evidence.ReviewHead}, nil
}

// Explicit selected current reference and exact closed recipe. No artifact
// creation, context injection, model, new skill, new acceptance or authority.
func (service Service) reviewVerifiedExperienceProcedureV1(ctx context.Context, scope TaskScope, source AcceptedRunExperienceSelectionV1, target TaskID, anchor TaskPlanReviewAnchor, criterion string, topic *verifiedExperienceTopicSelectionV1, reviewed memory.VerifiedExperienceReferenceV1, expected, kind string) (memory.VerifiedProcedureV1, error) {
	var zero memory.VerifiedProcedureV1
	fail := func() (memory.VerifiedProcedureV1, error) { return zero, ErrRunExperiencePreviewV1 }
	if ctx == nil || ctx.Err() != nil || kind != memory.VerifiedProcedureReadBeforeUpdateV1 || expected != reviewed.Digest || reviewed.Validate() != nil {
		return fail()
	}
	current, e := service.reviewVerifiedExperienceRecallV1(ctx, scope, source, target, anchor, criterion, topic)
	if e != nil || !reviewed.MatchesCurrentV1(current, time.Now().UTC()) {
		return fail()
	}
	evidence, e := readVerifiedProcedureEvidenceV1(ctx, scope, source, current)
	if e != nil {
		return fail()
	}
	// Re-read the same original evidence and current reference. No stale
	// independently observed source, target or selected topic is combined.
	again, e := readVerifiedProcedureEvidenceV1(ctx, scope, source, current)
	if e != nil || !reflect.DeepEqual(evidence, again) {
		return fail()
	}
	fresh, e := service.reviewVerifiedExperienceRecallV1(ctx, scope, source, target, anchor, criterion, topic)
	if e != nil || !current.MatchesCurrentV1(fresh, time.Now().UTC()) {
		return fail()
	}
	return memory.NewVerifiedProcedureV1(fresh, evidence, time.Now().UTC())
}
