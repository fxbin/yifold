package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const maxLearningObservationEvents = 4096
const maxLearningObservations = 8

var learningRunID = regexp.MustCompile(`^run_[0-9]{1,20}_[a-zA-Z0-9_-]{22}$`)
var learningCommandName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// SkillLearningQuery fixes the original run and optionally its accepted ordinary Task.
type SkillLearningQuery struct {
	WorkspaceHash string       `json:"workspace_hash"`
	RunID         domain.RunID `json:"run_id"`
	TaskID        TaskID       `json:"task_id,omitempty"`
	TaskRevision  uint64       `json:"task_revision,omitempty"`
	CriterionID   string       `json:"criterion_id,omitempty"`
}

func (q SkillLearningQuery) Valid() bool {
	if !contract.ValidEvidenceDigest(q.WorkspaceHash) || !learningRunID.MatchString(string(q.RunID)) {
		return false
	}
	if q.TaskID == "" && q.TaskRevision == 0 && q.CriterionID == "" {
		return true
	}
	return taskDeliverySelectionTaskID.MatchString(string(q.TaskID)) && q.TaskRevision > 0 && q.TaskRevision <= taskDeliverySelectionMaxJSInteger && skillCandidateSourceIdentifier(q.CriterionID)
}

type SkillLearningWitness struct {
	OperationID       domain.OperationID `json:"operation_id"`
	TerminalSequence  uint64             `json:"terminal_sequence"`
	TerminalEventHash string             `json:"terminal_event_hash"`
	AppendedSequence  uint64             `json:"appended_sequence"`
	AppendedEventHash string             `json:"appended_event_hash"`
	ResultSHA256      string             `json:"result_sha256"`
}
type SkillLearningObservation struct {
	CommandDigest string               `json:"command_digest"`
	Failure       SkillLearningWitness `json:"failure"`
	Help          SkillLearningWitness `json:"help"`
	Practice      SkillLearningWitness `json:"practice"`
}

// SkillLearningReview reports observed retry-free procedural evidence, not skill effectiveness.
type SkillLearningReview struct {
	MCPLearning        *SkillMCPLearningReview        `json:"mcp_learning,omitempty"`
	DocumentedPractice *SkillDocumentedPracticeReview `json:"documented_practice,omitempty"`
	RunID              domain.RunID                   `json:"run_id"`
	WorkspaceHash      string                         `json:"workspace_hash"`
	Status             string                         `json:"status"`
	ReviewOnly         bool                           `json:"review_only"`
	EffectNotMeasured  bool                           `json:"effect_not_measured"`
	CandidateCreated   bool                           `json:"candidate_created"`
	Coverage           string                         `json:"coverage"`
	Source             *AcceptedTaskCriterion         `json:"source,omitempty"`
	Observations       []SkillLearningObservation     `json:"observations"`
}

type learningOperation struct {
	proposal, start, terminal, append domain.Event
	invalid                           bool
}
type learningObservationStep struct {
	args    contract.ExecArguments
	exit    int
	witness SkillLearningWitness
}

func directLearningCommand(argv []string) bool {
	if len(argv) < 2 {
		return false
	}
	n := filepath.Base(argv[0])
	if !learningCommandName.MatchString(n) || string(contract.Redact([]byte(argv[0]))) != argv[0] {
		return false
	}
	switch strings.ToLower(n) {
	case "sh", "bash", "zsh", "fish", "dash", "ksh", "csh", "tcsh", "cmd", "cmd.exe", "powershell", "pwsh", "env", "sudo", "doas", "python", "python3", "node", "ruby", "perl":
		return false
	}
	return true
}

func readLearningStep(o learningOperation) (learningObservationStep, bool) {
	var z learningObservationStep
	p, s, t, a := o.proposal, o.start, o.terminal, o.append
	if o.invalid || p.Seq == 0 || p.Seq >= s.Seq || s.Seq >= t.Seq || t.Seq >= a.Seq || a.Seq > taskDeliverySelectionMaxJSInteger || s.OperationID == nil || !skillCandidateSourceIdentifier(string(*s.OperationID)) ||
		!contract.ValidEvidenceDigest("sha256:"+t.EventHash) || !contract.ValidEvidenceDigest("sha256:"+a.EventHash) || s.TurnID == nil {
		return z, false
	}
	for _, e := range []domain.Event{p, t, a} {
		if e.RunID != s.RunID || e.TurnID == nil || *e.TurnID != *s.TurnID {
			return z, false
		}
	}
	var proposal struct {
		ToolName  string          `json:"tool_name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	var started candidateSourceStart
	if json.Unmarshal(p.Payload, &proposal) != nil || proposal.ToolName != "exec_command" || json.Unmarshal(s.Payload, &started) != nil || started.ToolName != "exec_command" || started.SideEffectClass != string(contract.SideEffectProcess) {
		return z, false
	}
	args, err := contract.ParseExecArguments(proposal.Arguments)
	if err != nil || !directLearningCommand(args.Argv) || len(args.Env) > 0 || len(args.EnvRefs) > 0 {
		return z, false
	}
	var terminal struct {
		ToolName    string              `json:"tool_name"`
		Result      contract.ToolResult `json:"result"`
		ResultRef   *contract.Ref       `json:"result_ref"`
		HookActions []json.RawMessage   `json:"hook_actions"`
	}
	var appended contract.ToolResult
	if json.Unmarshal(t.Payload, &terminal) != nil || terminal.ToolName != "exec_command" || terminal.Result.Truncated || terminal.ResultRef == nil || !contract.ValidEvidenceDigest(terminal.ResultRef.SHA256) || len(terminal.HookActions) > 0 ||
		json.Unmarshal(a.Payload, &appended) != nil || !reflect.DeepEqual(terminal.Result, appended) {
		return z, false
	}
	// The referenced artifact must be this exact terminal result, not merely
	// any other existing content-addressed artifact in the same run.
	encoded, err := contract.EncodeRedactedJSON(terminal.Result)
	if err != nil || terminal.ResultRef.MediaType != "application/json" ||
		terminal.ResultRef.Bytes != int64(len(encoded)) ||
		terminal.ResultRef.SHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256(encoded)) {
		return z, false
	}
	var output struct {
		Argv         []string `json:"argv"`
		CWD          string   `json:"cwd"`
		ExitCode     *int     `json:"exit_code"`
		Signal       string   `json:"signal"`
		OutputCapped bool     `json:"output_capped"`
	}
	if json.Unmarshal(terminal.Result.Data, &output) != nil || output.ExitCode == nil || output.OutputCapped || output.Signal != "" || !reflect.DeepEqual(output.Argv, args.Argv) || output.CWD != filepath.ToSlash(args.CWD) {
		return z, false
	}
	exit := *output.ExitCode
	if t.Type == domain.EventOperationSucceeded {
		if exit != 0 || !terminal.Result.OK || terminal.Result.Code != "ok" {
			return z, false
		}
	} else if t.Type != domain.EventOperationFailed || exit <= 0 || terminal.Result.OK {
		return z, false
	}
	return learningObservationStep{args: args, exit: exit, witness: SkillLearningWitness{OperationID: *s.OperationID, TerminalSequence: t.Seq, TerminalEventHash: t.EventHash, AppendedSequence: a.Seq, AppendedEventHash: a.EventHash, ResultSHA256: terminal.ResultRef.SHA256}}, true
}

// learningObservations consumes already replayed and artifact-verified events.
// A failed direct invocation, then help, then a successful different direct
// invocation are observed facts, not evidence that the help caused success.
func learningObservations(events []domain.Event) ([]SkillLearningObservation, string) {
	out := []SkillLearningObservation{}
	if len(events) > maxLearningObservationEvents {
		return out, "unconfirmed"
	}
	ops, ordered := collectLearningOperations(events)
	type sequence struct {
		failure, help learningObservationStep
		done          bool
	}
	states := map[string]sequence{}
	coverage := "complete"
	for _, id := range ordered {
		step, ok := readLearningStep(*ops[id])
		if !ok {
			continue
		}
		args := step.args.Argv
		key := args[0] + "\x00" + step.args.CWD
		state := states[key]
		if state.done {
			continue
		}
		isHelp := len(args) == 2 && args[1] == "--help"
		if step.exit != 0 && !isHelp {
			state.failure = step
			state.help = learningObservationStep{}
		}
		if step.exit == 0 && isHelp && state.failure.witness.AppendedSequence != 0 && state.failure.witness.AppendedSequence < ops[id].proposal.Seq {
			state.help = step
		}
		if step.exit == 0 && !isHelp && state.help.witness.AppendedSequence != 0 && state.help.witness.AppendedSequence < ops[id].proposal.Seq && !reflect.DeepEqual(args, state.failure.args.Argv) {
			if len(out) >= maxLearningObservations {
				coverage = "partial"
				continue
			}
			out = append(out, SkillLearningObservation{CommandDigest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-learning-command-v1\x00"+args[0]))), Failure: state.failure.witness, Help: state.help.witness, Practice: step.witness})
			state.done = true
		}
		states[key] = state
	}
	return out, coverage
}

func collectLearningOperations(events []domain.Event) (map[domain.OperationID]*learningOperation, []domain.OperationID) {
	ops := map[domain.OperationID]*learningOperation{}
	var ordered []domain.OperationID
	for _, e := range events {
		if e.OperationID == nil {
			continue
		}
		id := *e.OperationID
		o := ops[id]
		if o == nil {
			o = &learningOperation{}
			ops[id] = o
		}
		var dst *domain.Event
		switch e.Type {
		case domain.EventToolCallProposed:
			dst = &o.proposal
		case domain.EventOperationStarted:
			dst = &o.start
			ordered = append(ordered, id)
		case domain.EventOperationSucceeded, domain.EventOperationFailed:
			dst = &o.terminal
		case domain.EventToolResultAppended:
			dst = &o.append
		case domain.EventOperationCancelled, domain.EventOperationReconciled:
			o.invalid = true
		}
		if dst != nil {
			if dst.Seq != 0 {
				o.invalid = true
			} else {
				*dst = e
			}
		}
	}
	return ops, ordered
}

// ReadSkillLearningOpportunities detects observed procedures without drafting or
// activating anything. Optional accepted-task anchoring is never inferred.
func (service Service) ReadSkillLearningOpportunities(ctx context.Context, input TaskScope, q SkillLearningQuery) (SkillLearningReview, error) {
	return service.readSkillLearningOpportunities(ctx, input, q, false, false)
}

// ReadSkillLearningOpportunitiesIncludingMCP 仅增加历史观察，不改变旧作者查询或权限。
func (service Service) ReadSkillLearningOpportunitiesIncludingMCP(ctx context.Context, input TaskScope, q SkillLearningQuery) (SkillLearningReview, error) {
	return service.readSkillLearningOpportunities(ctx, input, q, true, false)
}

// ReadSkillLearningOpportunitiesIncludingDocumentedPractice 仅显式读取原真实帮助与首次实践双步证据，不改变旧三段或MCP结果。
func (service Service) ReadSkillLearningOpportunitiesIncludingDocumentedPractice(ctx context.Context, input TaskScope, q SkillLearningQuery, includeMCP bool) (SkillLearningReview, error) {
	return service.readSkillLearningOpportunities(ctx, input, q, includeMCP, true)
}
func (service Service) readSkillLearningOpportunities(ctx context.Context, input TaskScope, q SkillLearningQuery, includeMCP, includeDocumentedPractice bool) (SkillLearningReview, error) {
	var z SkillLearningReview
	if ctx == nil || ctx.Err() != nil || !q.Valid() || input.Workspace == "" || input.StateDir == "" {
		return z, ErrTaskUnverified
	}
	workspace, wi, err := reviewedSkillPhysicalDirectory(input.Workspace)
	if err != nil || workspace != input.Workspace {
		return z, ErrTaskUnverified
	}
	state, si, err := reviewedSkillPhysicalDirectory(input.StateDir)
	if err != nil || state != input.StateDir {
		return z, ErrTaskUnverified
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil || scope.Workspace != workspace || scope.StateDir != state || hash != q.WorkspaceHash {
		return z, ErrTaskUnverified
	}
	current := func() bool {
		return ctx.Err() == nil && reviewedSkillSameDirectory(workspace, wi) && reviewedSkillSameDirectory(state, si)
	}
	var source *AcceptedTaskCriterion
	var original TaskView
	if q.TaskID != "" {
		original, err = service.GetTask(ctx, scope, q.TaskID)
		// Reuse the same limited ordinary accepted-task boundary; package selection
		// is not relevant because no candidate has been authored by this review.
		identity := WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: WorkspaceSkillCandidateInstallSelection{WorkspaceHash: hash}, SourceTaskID: q.TaskID, SourceTaskRevision: q.TaskRevision, SourceCriterionID: q.CriterionID}
		if err != nil || !candidateSourceOrdinary(original, identity) || original.Workflow.Verification.WorkerRunID != q.RunID {
			return z, ErrTaskUnverified
		}
		src, ok := projectAcceptedTaskCriterion(original, q.CriterionID)
		if !ok || !candidateAcceptedSourceValid(src, identity) {
			return z, ErrTaskUnverified
		}
		source = &src
	}
	if !current() {
		return z, ErrTaskUnverified
	}
	journal, err := openReadOnlyJournalContext(ctx, state, hash)
	if err != nil {
		return z, ErrTaskUnverified
	}
	defer journal.Close()
	events, err := journal.Load(ctx, q.RunID)
	if err != nil || len(events) == 0 || len(events) > maxLearningObservationEvents {
		return z, ErrTaskUnverified
	}
	projection, err := domain.Replay(events)
	if err != nil || projection.ID != q.RunID || projection.WorkspaceHash != hash || projection.State != domain.RunCompleted || projection.PendingOperation != nil || projection.PendingApproval != nil || checkRunArtifactReferences(events, state, hash) != nil || checkFrozenRunContract(events, state, hash) != nil {
		return z, ErrTaskUnverified
	}
	rows, coverage := learningObservations(events)
	var mcpLearning *SkillMCPLearningReview
	if includeMCP {
		if ctx.Err() != nil {
			return z, ErrTaskUnverified
		}
		currentReview := mcpLearningObservations(events)
		mcpLearning = &currentReview
	}
	var documentedPractice *SkillDocumentedPracticeReview
	if includeDocumentedPractice {
		currentReview := documentedPracticeObservations(events)
		documentedPractice = &currentReview
	}
	status := "none_observed"
	if len(rows) > 0 {
		status = "observed_needs_independent_review"
	}
	if source != nil {
		again, e := service.GetTask(ctx, scope, q.TaskID)
		if e != nil || !reflect.DeepEqual(again, original) {
			return z, ErrTaskUnverified
		}
	}
	again, err := journal.Load(ctx, q.RunID)
	if err != nil || !reflect.DeepEqual(again, events) || !current() {
		return z, ErrTaskUnverified
	}
	return SkillLearningReview{MCPLearning: mcpLearning, DocumentedPractice: documentedPractice, RunID: q.RunID, WorkspaceHash: hash, Status: status, ReviewOnly: true, EffectNotMeasured: true, CandidateCreated: false, Coverage: coverage, Source: source, Observations: rows}, nil
}
