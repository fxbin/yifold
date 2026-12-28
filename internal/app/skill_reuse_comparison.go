// [INPUT]: exact two historical standalone Runs and the explicitly selected archived skill identity.
// [OUTPUT]: bounded observed approval, model-attempt and output comparison, not a causal or correctness proof.
// [POS]: no current tool/config/skill access, no model execution, no mutation or promotion.
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type SkillReuseRunComparisonQuery struct {
	WorkspaceHash     string       `json:"workspace_hash"`
	BaselineRunID     domain.RunID `json:"baseline_run_id"`
	VariantRunID      domain.RunID `json:"variant_run_id"`
	SkillName         string       `json:"skill_name"`
	SkillSHA256       string       `json:"skill_sha256"`
	SkillSourceDigest string       `json:"skill_source_digest"`
}

func (q SkillReuseRunComparisonQuery) Valid() bool {
	return contract.ValidEvidenceDigest(q.WorkspaceHash) && learningRunID.MatchString(string(q.BaselineRunID)) && learningRunID.MatchString(string(q.VariantRunID)) && q.BaselineRunID != q.VariantRunID &&
		ValidReviewedWorkspaceSkillName(q.SkillName) && contract.ValidEvidenceDigest(q.SkillSHA256) && contract.ValidEvidenceDigest(q.SkillSourceDigest)
}

type SkillReuseApprovalWitness struct {
	OperationID    domain.OperationID `json:"operation_id"`
	AskSequence    uint64             `json:"ask_sequence"`
	AskEventHash   string             `json:"ask_event_hash"`
	GrantSequence  uint64             `json:"grant_sequence"`
	GrantEventHash string             `json:"grant_event_hash"`
}

type SkillReuseRunArm struct {
	RunID                 domain.RunID                `json:"run_id"`
	TerminalSequence      uint64                      `json:"terminal_sequence"`
	TerminalEventHash     string                      `json:"terminal_event_hash"`
	HumanApprovals        []SkillReuseApprovalWitness `json:"human_approvals"`
	RecordedModelAttempts int                         `json:"recorded_model_attempts"`
	ExternalCommands      int                         `json:"external_commands"`
	Practice              SkillLearningWitness        `json:"practice"`
	Help                  *SkillLearningWitness       `json:"help,omitempty"`
	SkillLoad             *SkillLearningWitness       `json:"skill_load,omitempty"`
}

type SkillReuseRunComparison struct {
	WorkspaceHash                        string           `json:"workspace_hash"`
	ConfigFingerprint                    string           `json:"config_fingerprint"`
	SkillName                            string           `json:"skill_name"`
	SkillSHA256                          string           `json:"skill_sha256"`
	SkillSourceDigest                    string           `json:"skill_source_digest"`
	ReviewOnly                           bool             `json:"review_only"`
	EffectNotMeasured                    bool             `json:"effect_not_measured"`
	InputEquivalenceNotProven            bool             `json:"input_equivalence_not_proven"`
	IndependentCorrectnessNotEstablished bool             `json:"independent_correctness_not_established"`
	SameObservedOutput                   bool             `json:"same_observed_output"`
	SamePracticeApprovalBasis            bool             `json:"same_practice_approval_basis"`
	PracticeArgumentsSHA256              string           `json:"practice_arguments_sha256"`
	StdoutSHA256                         string           `json:"stdout_sha256"`
	StderrSHA256                         string           `json:"stderr_sha256"`
	Baseline                             SkillReuseRunArm `json:"baseline"`
	Variant                              SkillReuseRunArm `json:"variant"`
	HumanApprovalDelta                   int              `json:"human_approval_delta"`
	RecordedModelAttemptDelta            int              `json:"recorded_model_attempt_delta"`
}

type reuseComparisonOperation struct {
	learningOperation
	ask, grant domain.Event
	policies   []domain.Event
}

type reuseComparisonAttempt struct{ start, finish domain.Event }

type reuseComparisonArm struct {
	result              SkillReuseRunArm
	practiceArgs        contract.ExecArguments
	practiceFingerprint string
	stdout, stderr      string
	resultBytes         int64
	backend             string
}

func reuseDigest(value []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(value)) }

func reuseComparisonEventHash(e domain.Event) bool {
	return e.Seq > 0 && e.Seq <= taskDeliverySelectionMaxJSInteger && contract.ValidEvidenceDigest("sha256:"+e.EventHash)
}

// Only the operation's own policy events can establish its observed approval
// basis. An Ask and Grant alone cannot prove the execution was approved once.
func reuseComparisonPolicy(event, ref domain.Event, effect, rule, fingerprint string) bool {
	if event.Type != domain.EventPolicyDecided || !reuseComparisonEventHash(event) || event.OperationID == nil || ref.OperationID == nil ||
		*event.OperationID != *ref.OperationID || event.RunID != ref.RunID || event.WorkspaceHash != ref.WorkspaceHash ||
		event.TurnID == nil || ref.TurnID == nil || *event.TurnID != *ref.TurnID {
		return false
	}
	var fact struct {
		Effect      string `json:"effect"`
		Rule        string `json:"rule"`
		Fingerprint string `json:"fingerprint"`
	}
	return json.Unmarshal(event.Payload, &fact) == nil && fact.Effect == effect && fact.Rule == rule &&
		contract.ValidEvidenceDigest(fact.Fingerprint) && (fingerprint == "" || fact.Fingerprint == fingerprint)
}

func reuseComparisonApproval(op reuseComparisonOperation) (SkillReuseApprovalWitness, string, bool) {
	var zero SkillReuseApprovalWitness
	a, g := op.ask, op.grant
	if !reuseComparisonEventHash(a) || !reuseComparisonEventHash(g) || op.proposal.Seq >= a.Seq || a.Seq >= g.Seq || g.Seq >= op.start.Seq || a.OperationID == nil || g.OperationID == nil || op.start.OperationID == nil ||
		*a.OperationID != *op.start.OperationID || *g.OperationID != *op.start.OperationID || a.RunID != op.start.RunID || g.RunID != op.start.RunID || a.TurnID == nil || g.TurnID == nil || op.start.TurnID == nil ||
		*a.TurnID != *op.start.TurnID || *g.TurnID != *op.start.TurnID {
		return zero, "", false
	}
	var ask struct {
		Fingerprint string `json:"fingerprint"`
		Rule        string `json:"rule"`
	}
	var grant struct {
		Fingerprint string `json:"fingerprint"`
		Actor       string `json:"actor"`
	}
	if json.Unmarshal(a.Payload, &ask) != nil || json.Unmarshal(g.Payload, &grant) != nil || ask.Rule != "process_execution" || !contract.ValidEvidenceDigest(ask.Fingerprint) ||
		grant.Actor != "user" || grant.Fingerprint != ask.Fingerprint || len(op.policies) != 2 ||
		op.proposal.Seq >= op.policies[0].Seq || op.policies[0].Seq >= a.Seq || g.Seq >= op.policies[1].Seq || op.policies[1].Seq >= op.start.Seq ||
		!reuseComparisonPolicy(op.policies[0], op.start, "ask", "process_execution", ask.Fingerprint) ||
		!reuseComparisonPolicy(op.policies[1], op.start, "allow", "approved_once", ask.Fingerprint) {
		return zero, "", false
	}
	return SkillReuseApprovalWitness{OperationID: *a.OperationID, AskSequence: a.Seq, AskEventHash: a.EventHash, GrantSequence: g.Seq, GrantEventHash: g.EventHash}, ask.Fingerprint, true
}

func reuseComparisonSkill(op reuseComparisonOperation, events []domain.Event, q SkillReuseRunComparisonQuery) (SkillLearningWitness, bool) {
	var zero SkillLearningWitness
	if op.invalid || op.ask.Seq != 0 || op.grant.Seq != 0 || len(op.policies) != 1 ||
		op.proposal.Seq >= op.policies[0].Seq || op.policies[0].Seq >= op.start.Seq ||
		!reuseComparisonPolicy(op.policies[0], op.start, "allow", "read_only", "") || op.start.OperationID == nil || !skillCandidateSourceIdentifier(string(*op.start.OperationID)) || !reuseComparisonEventHash(op.terminal) || !reuseComparisonEventHash(op.append) {
		return zero, false
	}
	var started candidateSourceStart
	if json.Unmarshal(op.start.Payload, &started) != nil || started.ToolName != "skill" || (started.SideEffectClass != "" && started.SideEffectClass != "none") {
		return zero, false
	}
	actual, ok := candidateSourceOperationAt(events, op.start, "skill")
	if !ok || actual.succeeded.Seq != op.terminal.Seq || actual.appended.Seq != op.append.Seq {
		return zero, false
	}
	var proposal struct {
		ToolName  string          `json:"tool_name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	var args skills.SkillArguments
	if json.Unmarshal(actual.proposed.Payload, &proposal) != nil || proposal.ToolName != "skill" || json.Unmarshal(proposal.Arguments, &args) != nil || args.Name != q.SkillName || args.File != "" {
		return zero, false
	}
	// The original single explicit selection did not authorize reading resources or
	// a different manual skill. Accept only the exact whole-body proposal.
	var argFields map[string]json.RawMessage
	if json.Unmarshal(proposal.Arguments, &argFields) != nil || len(argFields) != 1 || argFields["name"] == nil {
		return zero, false
	}
	var terminal struct {
		ResultRef *contract.Ref `json:"result_ref"`
	}
	if json.Unmarshal(actual.succeeded.Payload, &terminal) != nil || terminal.ResultRef == nil {
		return zero, false
	}
	encoded, err := contract.EncodeRedactedJSON(actual.result)
	if err != nil || terminal.ResultRef.MediaType != "application/json" || terminal.ResultRef.Bytes != int64(len(encoded)) || terminal.ResultRef.SHA256 != reuseDigest(encoded) {
		return zero, false
	}
	source := &skills.Skill{}
	history := skills.NewHistory(source)
	if history.BeginReplay(events) != nil {
		return zero, false
	}
	for _, event := range events {
		if history.ReplayEvent(event) != nil {
			return zero, false
		}
	}
	loaded := source.ActiveSkills()
	if len(loaded) != 1 || loaded[0].Name != q.SkillName || loaded[0].SHA256 != q.SkillSHA256 || loaded[0].SourceDigest != q.SkillSourceDigest || loaded[0].Scope != "user" && loaded[0].Scope != "workspace" ||
		actual.result.SHA256 != loaded[0].SHA256 || actual.result.Bytes != int64(len(loaded[0].Instructions)) {
		return zero, false
	}
	return SkillLearningWitness{OperationID: *op.start.OperationID, TerminalSequence: op.terminal.Seq, TerminalEventHash: op.terminal.EventHash, AppendedSequence: op.append.Seq, AppendedEventHash: op.append.EventHash, ResultSHA256: terminal.ResultRef.SHA256}, true
}

func reuseComparisonPractice(op reuseComparisonOperation, step learningObservationStep) (stdout, stderr, backend string, resultBytes int64, ok bool) {
	var terminal struct {
		Result contract.ToolResult `json:"result"`
	}
	var output struct{ Stdout, Stderr, Backend *string }
	if step.exit != 0 || json.Unmarshal(op.terminal.Payload, &terminal) != nil || json.Unmarshal(terminal.Result.Data, &output) != nil || output.Stdout == nil || output.Stderr == nil || output.Backend == nil || *output.Backend == "" || terminal.Result.Bytes < 0 {
		return
	}
	// These are the exact persisted, possibly redacted bytes, not secret-bearing
	// raw process output or a proof of business correctness.
	return reuseDigest([]byte(*output.Stdout)), reuseDigest([]byte(*output.Stderr)), *output.Backend, terminal.Result.Bytes, true
}

func reduceSkillReuseComparisonArm(events []domain.Event, q SkillReuseRunComparisonQuery, variant bool) (reuseComparisonArm, bool) {
	var zero reuseComparisonArm
	if len(events) == 0 || len(events) > maxLearningObservationEvents || events[0].Type != domain.EventRunCreated || events[len(events)-1].Type != domain.EventRunCompleted || !reuseComparisonEventHash(events[len(events)-1]) {
		return zero, false
	}
	run := q.BaselineRunID
	if variant {
		run = q.VariantRunID
	}
	var created struct {
		domain.RunCreatedPayload
		TaskRef                  json.RawMessage `json:"task_ref"`
		WorkflowMaxModelRequests uint64          `json:"workflow_max_model_requests"`
	}
	if json.Unmarshal(events[0].Payload, &created) != nil || len(created.TaskRef) != 0 || created.WorkflowMaxModelRequests != 0 || created.ParentRunID != "" || created.PrevRunID != "" || created.ForkSource != nil || len(created.PriorContextRef) != 0 {
		return zero, false
	}
	words := strings.Fields(created.Task)
	if len(words) == 0 {
		return zero, false
	}
	explicit := func(s string) bool { return strings.HasPrefix(s, "$") || strings.HasPrefix(s, "/skill:") }
	if variant {
		if words[0] != "$"+q.SkillName && words[0] != "/skill:"+q.SkillName || len(words) < 2 || explicit(words[1]) {
			return zero, false
		}
	} else if explicit(words[0]) {
		return zero, false
	}
	ops := map[domain.OperationID]*reuseComparisonOperation{}
	attempts := map[domain.AttemptID]*reuseComparisonAttempt{}
	var order []domain.OperationID
	for _, e := range events {
		if e.RunID != run || e.WorkspaceHash != q.WorkspaceHash {
			return zero, false
		}
		switch e.Type {
		case domain.EventOperationCancelled, domain.EventOperationFailed, domain.EventOperationReconciled, domain.EventApprovalDenied, domain.EventApprovalGrantedBoundedV1, domain.EventModelRequestFailed, domain.EventRunCancelRequested, domain.EventVerificationCommandProposed, domain.EventSubagentDelegated, domain.EventSubagentCompleted, domain.EventSteeringInputSubmitted, domain.EventSteeringInputConsumed:
			return zero, false
		case domain.EventModelRequestStarted, domain.EventModelResponseFinished:
			if e.AttemptID == nil || *e.AttemptID == "" || e.TurnID == nil || !reuseComparisonEventHash(e) {
				return zero, false
			}
			a := attempts[*e.AttemptID]
			if a == nil {
				a = &reuseComparisonAttempt{}
				attempts[*e.AttemptID] = a
			}
			if e.Type == domain.EventModelRequestStarted {
				if a.start.Seq != 0 {
					return zero, false
				}
				a.start = e
			} else {
				if a.finish.Seq != 0 {
					return zero, false
				}
				a.finish = e
			}
		}
		switch e.Type {
		case domain.EventToolCallProposed, domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventToolResultAppended, domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventPolicyDecided:
		default:
			continue
		}
		if e.OperationID == nil || *e.OperationID == "" || e.TurnID == nil {
			return zero, false
		}
		id := *e.OperationID
		o := ops[id]
		if o == nil {
			o = &reuseComparisonOperation{}
			ops[id] = o
		}
		var dst *domain.Event
		switch e.Type {
		case domain.EventToolCallProposed:
			dst = &o.proposal
		case domain.EventOperationStarted:
			dst = &o.start
			order = append(order, id)
		case domain.EventOperationSucceeded:
			dst = &o.terminal
		case domain.EventToolResultAppended:
			dst = &o.append
		case domain.EventApprovalRequested:
			dst = &o.ask
		case domain.EventApprovalGranted:
			dst = &o.grant
		case domain.EventPolicyDecided:
			if len(o.policies) == 2 {
				return zero, false
			}
			o.policies = append(o.policies, e)
			continue
		}
		if dst.Seq != 0 {
			return zero, false
		}
		*dst = e
	}
	if len(ops) != 2 || len(order) != 2 || len(attempts) == 0 {
		return zero, false
	}
	for _, a := range attempts {
		if a.start.Seq == 0 || a.finish.Seq <= a.start.Seq || *a.start.TurnID != *a.finish.TurnID {
			return zero, false
		}
	}
	first, second := *ops[order[0]], *ops[order[1]]
	if first.append.Seq == 0 || first.append.Seq >= second.proposal.Seq {
		return zero, false
	}
	practice, ok := readLearningStep(second.learningOperation)
	if !ok || practice.exit != 0 || len(practice.args.Argv) == 2 && practice.args.Argv[1] == "--help" {
		return zero, false
	}
	grant, fingerprint, ok := reuseComparisonApproval(second)
	if !ok {
		return zero, false
	}
	stdout, stderr, backend, resultBytes, ok := reuseComparisonPractice(second, practice)
	if !ok {
		return zero, false
	}
	terminal := events[len(events)-1]
	result := SkillReuseRunArm{RunID: run, TerminalSequence: terminal.Seq, TerminalEventHash: terminal.EventHash, RecordedModelAttempts: len(attempts), Practice: practice.witness, HumanApprovals: []SkillReuseApprovalWitness{grant}, ExternalCommands: 1}
	if variant {
		load, ok := reuseComparisonSkill(first, events, q)
		if !ok {
			return zero, false
		}
		result.SkillLoad = &load
	} else {
		help, ok := readLearningStep(first.learningOperation)
		if !ok || help.exit != 0 || len(help.args.Argv) != 2 || help.args.Argv[1] != "--help" || help.args.Argv[0] != practice.args.Argv[0] || help.args.CWD != practice.args.CWD {
			return zero, false
		}
		approval, _, ok := reuseComparisonApproval(first)
		if !ok {
			return zero, false
		}
		result.Help = &help.witness
		result.HumanApprovals = []SkillReuseApprovalWitness{approval, grant}
		result.ExternalCommands = 2
	}
	return reuseComparisonArm{result: result, practiceArgs: practice.args, practiceFingerprint: fingerprint, stdout: stdout, stderr: stderr, backend: backend, resultBytes: resultBytes}, true
}

func matchedSkillReusePractice(a, b reuseComparisonArm) bool {
	return reflect.DeepEqual(a.practiceArgs, b.practiceArgs) && a.practiceFingerprint == b.practiceFingerprint && a.stdout == b.stdout && a.stderr == b.stderr && a.backend == b.backend && a.resultBytes == b.resultBytes
}

// ReadSkillReuseRunComparison is a narrow historical observation for a known
// exact matched pattern (successful baseline help + practice; explicitly
// selected variant skill load + the same practice). Reject any other shape,
// rather than imputing causal effects, input identity or independent correctness.
func (service Service) ReadSkillReuseRunComparison(ctx context.Context, input TaskScope, q SkillReuseRunComparisonQuery) (SkillReuseRunComparison, error) {
	var zero SkillReuseRunComparison
	if ctx == nil || ctx.Err() != nil || !q.Valid() || input.Workspace == "" || input.StateDir == "" {
		return zero, ErrTaskUnverified
	}
	workspace, wi, err := reviewedSkillPhysicalDirectory(input.Workspace)
	if err != nil || workspace != input.Workspace {
		return zero, ErrTaskUnverified
	}
	state, si, err := reviewedSkillPhysicalDirectory(input.StateDir)
	if err != nil || state != input.StateDir {
		return zero, ErrTaskUnverified
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil || scope.Workspace != workspace || scope.StateDir != state || hash != q.WorkspaceHash {
		return zero, ErrTaskUnverified
	}
	current := func() bool {
		return ctx.Err() == nil && reviewedSkillSameDirectory(workspace, wi) && reviewedSkillSameDirectory(state, si)
	}
	if !current() {
		return zero, ErrTaskUnverified
	}
	journal, err := openReadOnlyJournalContext(ctx, state, hash)
	if err != nil {
		return zero, ErrTaskUnverified
	}
	defer journal.Close()
	ids := []domain.RunID{q.BaselineRunID, q.VariantRunID}
	var histories [2][]domain.Event
	var configs [2]json.RawMessage
	var runCreated [2]domain.RunCreatedPayload
	var arms [2]reuseComparisonArm
	var fingerprint string
	for i, id := range ids {
		if !current() {
			return zero, ErrTaskUnverified
		}
		events, err := journal.Load(ctx, id)
		if err != nil || len(events) == 0 || len(events) > maxLearningObservationEvents {
			return zero, ErrTaskUnverified
		}
		run, err := domain.Replay(events)
		if err != nil || run.ID != id || run.WorkspaceHash != hash || run.State != domain.RunCompleted || run.PendingOperation != nil || run.PendingApproval != nil || len(run.Children) != 0 ||
			run.ParentRunID != "" || run.PrevRunID != "" || run.ForkSource != nil || !contract.ValidEvidenceDigest(run.ConfigFingerprint) || checkRunArtifactReferences(events, state, hash) != nil {
			return zero, ErrTaskUnverified
		}
		raw, err := readFrozenRunConfig(events, state, hash)
		var frozen contract.FrozenRunConfig
		if err != nil || len(raw) == 0 || json.Unmarshal(raw, &frozen) != nil || frozen.ConfigFingerprint != run.ConfigFingerprint || frozen.Projection.Policy.Exec != "ask" {
			return zero, ErrTaskUnverified
		}
		if i == 0 {
			fingerprint = run.ConfigFingerprint
		} else if fingerprint != run.ConfigFingerprint {
			return zero, ErrTaskUnverified
		}
		arm, ok := reduceSkillReuseComparisonArm(events, q, i == 1)
		if !ok {
			return zero, ErrTaskUnverified
		}
		if json.Unmarshal(events[0].Payload, &runCreated[i]) != nil {
			return zero, ErrTaskUnverified
		}
		histories[i], configs[i], arms[i] = events, raw, arm
	}
	a, b := arms[0], arms[1]
	if !bytes.Equal(configs[0], configs[1]) || !reflect.DeepEqual(runCreated[0].Build, runCreated[1].Build) || !bytes.Equal(runCreated[0].ProjectInstructionsRef, runCreated[1].ProjectInstructionsRef) || !matchedSkillReusePractice(a, b) {
		return zero, ErrTaskUnverified
	}
	raw, err := contract.EncodeRedactedJSON(a.practiceArgs)
	if err != nil {
		return zero, ErrTaskUnverified
	}
	for i, id := range ids {
		again, err := journal.Load(ctx, id)
		if err != nil || !reflect.DeepEqual(again, histories[i]) || !current() {
			return zero, ErrTaskUnverified
		}
	}
	return SkillReuseRunComparison{WorkspaceHash: hash, ConfigFingerprint: fingerprint, SkillName: q.SkillName, SkillSHA256: q.SkillSHA256, SkillSourceDigest: q.SkillSourceDigest,
		ReviewOnly: true, EffectNotMeasured: true, InputEquivalenceNotProven: true, IndependentCorrectnessNotEstablished: true, SameObservedOutput: true, SamePracticeApprovalBasis: true, PracticeArgumentsSHA256: reuseDigest(raw), StdoutSHA256: a.stdout, StderrSHA256: a.stderr,
		Baseline: a.result, Variant: b.result, HumanApprovalDelta: len(b.result.HumanApprovals) - len(a.result.HumanApprovals), RecordedModelAttemptDelta: b.result.RecordedModelAttempts - a.result.RecordedModelAttempts}, nil
}
