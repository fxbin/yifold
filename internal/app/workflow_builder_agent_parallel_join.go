// Exact same four-node dynamic graph: consume both verified root answers once,
// then wait for the explicit original human gate. Never infer Task acceptance.
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

const builderParallelJoinMediaV1 = "application/vnd.yifold.builder-parallel-join-v1+json"

// Internal sealed protocol; only explicit root/coordinator permits implement it.
type builderParallelRunPermitV1 interface {
	parallelBootScope
	claim() workflow.BuilderAgentParallelRootClaimV1
	budgetCueEnabled() bool
	validateOptions(RunOptions) error
	assembleBoot(Service, RunOptions) (*Boot, error)
	barrier(context.Context, bool) error
	validateActive(context.Context, *Boot, []domain.RunProjection) error
	storeLink(context.Context, *Boot) (contract.Ref, error)
	bindCreated(context.Context, *Boot, domain.Event) error
	verify(context.Context) error
}

func (p *builderParallelMemberV1) verify(ctx context.Context) error { return p.wave.verify(ctx) }
func builderParallelMediaV1(v string) bool {
	return v == builderParallelRootMediaV1 || v == builderParallelJoinMediaV1
}

type BuilderAgentParallelJoinReviewV1 struct {
	Workspace   string                                   `json:"workspace"`
	Destination string                                   `json:"destination"`
	Model       string                                   `json:"model"`
	DataScope   string                                   `json:"data_scope"`
	Goal        string                                   `json:"goal"`
	Context     string                                   `json:"context"`
	Claim       workflow.BuilderAgentParallelJoinClaimV1 `json:"claim"`
}
type BuilderAgentParallelHumanReviewV1 struct {
	Workspace string                                       `json:"workspace"`
	Goal      string                                       `json:"goal"`
	Answer    string                                       `json:"answer"`
	Decision  workflow.BuilderAgentParallelHumanDecisionV1 `json:"decision"`
}
type BuilderAgentParallelJoinViewV1 struct {
	WorkflowID    workflow.ID                                   `json:"workflow_id"`
	WorkspaceHash string                                        `json:"workspace_hash"`
	LaunchID      string                                        `json:"launch_id"`
	Status        string                                        `json:"status"`
	Sequence      uint64                                        `json:"sequence"`
	EventHash     string                                        `json:"event_hash"`
	Roots         [2]BuilderAgentParallelRootViewV1             `json:"roots"`
	Join          *BuilderAgentParallelRootViewV1               `json:"join,omitempty"`
	HumanStepID   string                                        `json:"human_step_id"`
	Decision      *workflow.BuilderAgentParallelHumanDecisionV1 `json:"decision,omitempty"`
	AutoJoin      *BuilderAgentParallelAutoJoinLocatorV1        `json:"auto_join,omitempty"`
}
type builderParallelJoinAnswerV1 struct {
	StepID string       `json:"step_id"`
	RunID  domain.RunID `json:"run_id"`
	Answer string       `json:"answer"`
}
type builderParallelJoinFactsV1 struct {
	views   [2]BuilderAgentParallelRootViewV1
	proofs  [2]workflow.BuilderAgentParallelAnswerProofV1
	context string
}

func builderParallelAnswerV1(v string) bool {
	return len(v) > 0 && len(v) <= workflow.BuilderAgentParallelAnswerMaxBytesV1 && utf8.ValidString(v) && strings.TrimSpace(v) != "" && string(contract.Redact([]byte(v))) == v
}
func builderParallelAnswerProofV1(v BuilderAgentParallelRootViewV1, answer string) workflow.BuilderAgentParallelAnswerProofV1 {
	return workflow.BuilderAgentParallelAnswerProofV1{StepID: v.StepID, RunID: v.RunID, Sequence: v.Sequence, EventHash: v.EventHash, AnswerDigest: v.ResponseDigest, AnswerBytes: int64(len(answer))}
}

func readBuilderParallelRootFactsV1(ctx context.Context, s builderParallelScopeV1, r workflow.BuilderAgentParallelRootsReservationV1, j ports.Journal) (builderParallelJoinFactsV1, error) {
	var out builderParallelJoinFactsV1
	var answers [2]builderParallelJoinAnswerV1
	for i, root := range r.Claim.Claims {
		events, e := j.Load(ctx, root.RunID)
		if e != nil {
			return out, e
		}
		v, p, e := validateBuilderParallelRootV1(s, r, i, events)
		if e != nil {
			return out, e
		}
		out.views[i] = v
		if v.Status != "succeeded" || !builderParallelAnswerV1(p.LastAssistantMessage) {
			return out, workflow.ErrConflict
		}
		out.proofs[i] = builderParallelAnswerProofV1(v, p.LastAssistantMessage)
		answers[i] = builderParallelJoinAnswerV1{v.StepID, v.RunID, p.LastAssistantMessage}
	}
	raw, e := canonicaljson.Marshal(answers)
	if e != nil || len(raw) > workflow.BuilderAgentParallelJoinContextMaxBytesV1 || !utf8.Valid(raw) || string(contract.Redact(raw)) != string(raw) {
		return out, workflow.ErrConflict
	}
	out.context = string(raw)
	return out, nil
}
func builderParallelJoinFactsMatchV1(f builderParallelJoinFactsV1, c workflow.BuilderAgentParallelJoinClaimV1) bool {
	return f.proofs == c.Roots && int64(len(f.context)) == c.ContextBytes && workflow.BuilderAgentParallelGoalDigestV1(f.context) == c.ContextDigest
}
func sameBuilderParallelHeadV1(a, b workflow.BuilderAgentParallelRootsReservationV1) bool {
	if a.Event.EventHash != b.Event.EventHash || (a.JoinEvent == nil) != (b.JoinEvent == nil) || (a.DecisionEvent == nil) != (b.DecisionEvent == nil) {
		return false
	}
	if a.JoinEvent != nil && a.JoinEvent.EventHash != b.JoinEvent.EventHash {
		return false
	}
	return a.DecisionEvent == nil || a.DecisionEvent.EventHash == b.DecisionEvent.EventHash
}
func builderParallelJoinConfigV1(s builderParallelScopeV1, r workflow.BuilderAgentParallelRootsReservationV1) (config.Config, error) {
	cfg, e := builderParallelConfigWithBudgetV1(s.scope.Config, r.Claim.Budget)
	if e != nil || r.Claim.ConfigFingerprint != s.scope.Config.Fingerprint() || r.Claim.WorkerConfigFingerprint != cfg.Fingerprint() {
		return config.Config{}, workflow.ErrConflict
	}
	ad, e := builderParallelAdmissionV1(s, cfg)
	if e != nil || ad != r.Claim.AdmissionDigest {
		return config.Config{}, workflow.ErrConflict
	}
	return cfg, nil
}

func (service Service) prepareBuilderParallelJoinV1(ctx context.Context, input WorkflowScope, launch string, prior *workflow.BuilderAgentParallelJoinClaimV1) (out BuilderAgentParallelJoinReviewV1, s builderParallelScopeV1, cfg config.Config, r workflow.BuilderAgentParallelRootsReservationV1, err error) {
	s, err = resolveBuilderParallelScopeV1(input)
	if err != nil {
		return
	}
	store, err := openWorkflowStoreReadOnly(s.scope.StateDir, s.hash)
	if err != nil {
		return out, s, cfg, r, err
	}
	defer store.Close()
	r, err = store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, launch)
	if err != nil || r.Claim.ScopeDigest != s.digest || r.Join != nil || r.Claim.AutoJoin != nil || prior != nil && prior.AutoJoinGrantDigest != "" {
		return out, s, cfg, r, workflow.ErrConflict
	}
	cfg, err = builderParallelJoinConfigV1(s, r)
	if err != nil {
		return
	}
	source, err := service.InspectWorkflowBuilderNamedSource(s.scope, r.Claim.ProviderPreset)
	if err != nil {
		return out, s, cfg, r, err
	}
	j, err := openReadOnlyJournalContext(ctx, s.scope.StateDir, s.hash)
	if err != nil {
		return out, s, cfg, r, err
	}
	defer j.Close()
	facts, err := readBuilderParallelRootFactsV1(ctx, s, r, j)
	if err != nil {
		return out, s, cfg, r, err
	}
	goal := r.Claim.Draft.Nodes[2]
	// Conservative bounded preview rejects obviously unfit original answers;
	// actual Core prompt budget and exact Stream context guard remain mandatory.
	estimated := (len(facts.context) + len(goal.Goal) + 8192 + 1) / 2
	if cfg.Context.MaxPromptTokens > 0 && estimated > cfg.Context.MaxPromptTokens || cfg.Budget.MaxInputTokens > 0 && estimated > cfg.Budget.MaxInputTokens {
		return out, s, cfg, r, workflow.ErrConflict
	}
	now := time.Now().UTC()
	c := workflow.BuilderAgentParallelJoinClaimV1{RootClaimHash: r.Event.EventHash, Roots: facts.proofs, ContextDigest: workflow.BuilderAgentParallelGoalDigestV1(facts.context), ContextBytes: int64(len(facts.context)), ReviewedAt: now.Format(time.RFC3339Nano), ValidUntil: now.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	c.Claims[0] = workflow.BuilderAgentParallelRootClaimV1{StepID: goal.ID, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), GoalDigest: workflow.BuilderAgentParallelGoalDigestV1(goal.Goal), Allowance: 1}
	if prior != nil {
		c.ReviewedAt, c.ValidUntil = prior.ReviewedAt, prior.ValidUntil
		c.Claims[0].RunID, c.Claims[0].CreationEventID, c.Claims[0].SessionID = prior.Claims[0].RunID, prior.Claims[0].CreationEventID, prior.Claims[0].SessionID
	}
	c.ReviewDigest, err = workflow.BuilderAgentParallelJoinReviewDigestV1(s.hash, c)
	if err != nil {
		return out, s, cfg, r, err
	}
	if _, err = workflow.NewBuilderAgentParallelJoinEventV1(r, c, now); err != nil {
		return out, s, cfg, r, err
	}
	again, e := store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, launch)
	if e != nil || !sameBuilderParallelHeadV1(again, r) || !s.unchanged() || ctx.Err() != nil {
		return out, s, cfg, r, workflow.ErrConflict
	}
	out = BuilderAgentParallelJoinReviewV1{s.scope.Workspace, source.Destination, source.Model, "仅原两根已核结果和原汇合目标，1次模型请求，不调用工具/读取新文件，不自动人工接受。", goal.Goal, facts.context, c}
	return
}
func (service Service) PreviewBuilderAgentParallelJoinV1(ctx context.Context, input WorkflowScope, launch string) (BuilderAgentParallelJoinReviewV1, error) {
	v, _, _, _, e := service.prepareBuilderParallelJoinV1(ctx, input, launch, nil)
	return v, e
}

type builderParallelJoinLinkV1 struct {
	WorkflowID    workflow.ID                              `json:"workflow_id"`
	RootClaimHash string                                   `json:"root_claim_hash"`
	JoinClaimHash string                                   `json:"join_claim_hash"`
	ReviewDigest  string                                   `json:"review_digest"`
	Claim         workflow.BuilderAgentParallelJoinClaimV1 `json:"claim"`
}

func builderParallelJoinLink(r workflow.BuilderAgentParallelRootsReservationV1) builderParallelJoinLinkV1 {
	return builderParallelJoinLinkV1{r.WorkflowID, r.Event.EventHash, r.JoinEvent.EventHash, r.Join.ReviewDigest, *r.Join}
}

func validateBuilderParallelJoinRunV1(s builderParallelScopeV1, r workflow.BuilderAgentParallelRootsReservationV1, f builderParallelJoinFactsV1, events []domain.Event) (BuilderAgentParallelRootViewV1, domain.RunProjection, error) {
	root := r.Join.Claims[0]
	v := BuilderAgentParallelRootViewV1{StepID: root.StepID, RunID: root.RunID, Status: "reserved_unconfirmed"}
	if len(events) == 0 {
		return v, domain.RunProjection{}, nil
	}
	bad := func() (BuilderAgentParallelRootViewV1, domain.RunProjection, error) {
		return v, domain.RunProjection{}, ErrStateCorrupt
	}
	p, e := domain.Replay(events)
	first := events[0]
	if e != nil || !builderParallelJoinFactsMatchV1(f, *r.Join) || first.Type != domain.EventRunCreated || first.EventID != root.CreationEventID || p.ID != root.RunID || p.WorkspaceHash != s.hash || p.Workspace != s.scope.Workspace || p.SessionID != root.SessionID || p.ParentRunID != "" || p.PrevRunID != "" || p.ForkSource != nil || p.ConfigFingerprint != r.Claim.WorkerConfigFingerprint || p.Task != r.Claim.Draft.Nodes[2].Goal || p.LastMutationSeq != 0 || len(p.Children) != 0 {
		return bad()
	}
	var c struct {
		TaskRef *contract.Ref   `json:"task_ref"`
		Limit   uint64          `json:"workflow_max_model_requests"`
		Prior   *contract.Ref   `json:"prior_context_ref"`
		Project json.RawMessage `json:"project_instructions_ref"`
	}
	if json.Unmarshal(first.Payload, &c) != nil || len(c.Project) != 0 || c.TaskRef == nil || c.TaskRef.MediaType != builderParallelJoinMediaV1 || c.Prior == nil || c.Prior.MediaType != "text/plain" || c.Limit != 1 {
		return bad()
	}
	a := &artifact.Store{Root: manifestArtifactRoot(s.scope.StateDir, s.hash)}
	raw, e := a.OpenBounded(*c.TaskRef, 8192)
	expected, ee := canonicaljson.Marshal(builderParallelJoinLink(r))
	if e != nil || ee != nil || !bytes.Equal(raw, expected) || int64(len(raw)) != c.TaskRef.Bytes || checkFrozenRunContract(events, s.scope.StateDir, s.hash) != nil {
		return bad()
	}
	contextRaw, e := a.OpenBounded(*c.Prior, workflow.BuilderAgentParallelJoinContextMaxBytesV1)
	if e != nil || string(contextRaw) != f.context || int64(len(contextRaw)) != c.Prior.Bytes {
		return bad()
	}
	for _, ev := range events {
		switch ev.Type {
		case domain.EventModelRequestStarted:
			v.ModelAttempts++
		case domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventOperationReconciled, domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventToolCallProposed, domain.EventToolResultAppended:
			return bad()
		}
	}
	if v.ModelAttempts > 1 {
		return bad()
	}
	last := events[len(events)-1]
	v.Sequence, v.EventHash = last.Seq, last.EventHash
	switch p.State {
	case domain.RunCompleted:
		if last.Type != domain.EventRunCompleted || v.ModelAttempts != 1 || !builderParallelAnswerV1(p.LastAssistantMessage) || p.PendingApproval != nil || p.PendingOperation != nil || checkRunArtifactReferences(events, s.scope.StateDir, s.hash) != nil {
			return bad()
		}
		v.Status, v.ResponseDigest = "succeeded", workflow.BuilderAgentParallelGoalDigestV1(p.LastAssistantMessage)
	case domain.RunFailed:
		v.Status = "failed"
	case domain.RunCancelled:
		v.Status = "cancelled"
	default:
		v.Status = "run_unconfirmed"
	}
	return v, p, nil
}

// Actual root results remain independently cold-verifiable; no second settlement record.
type builderParallelJoinWorkflowReaderV1 interface {
	ReadBuilderAgentParallelRootsV1(context.Context, string, string) (workflow.BuilderAgentParallelRootsReservationV1, error)
	Close() error
}
type builderParallelJoinReadOpenersV1 struct {
	workflow func(context.Context, builderParallelScopeV1) (builderParallelJoinWorkflowReaderV1, error)
	journal  func(context.Context, builderParallelScopeV1) (*journalsqlite.Journal, error)
}

func readBuilderParallelJoinV1(ctx context.Context, input WorkflowScope, launch string) (BuilderAgentParallelJoinViewV1, builderParallelScopeV1, workflow.BuilderAgentParallelRootsReservationV1, builderParallelJoinFactsV1, domain.RunProjection, error) {
	return readBuilderParallelJoinWithOpenersV1(ctx, input, launch, nil)
}

func readBuilderParallelJoinWithOpenersV1(ctx context.Context, input WorkflowScope, launch string, open *builderParallelJoinReadOpenersV1) (out BuilderAgentParallelJoinViewV1, s builderParallelScopeV1, r workflow.BuilderAgentParallelRootsReservationV1, f builderParallelJoinFactsV1, p domain.RunProjection, err error) {
	s, err = resolveBuilderParallelScopeV1(input)
	if err != nil {
		return
	}
	var store builderParallelJoinWorkflowReaderV1
	if open == nil {
		store, err = openWorkflowStoreReadOnly(s.scope.StateDir, s.hash)
	} else {
		store, err = open.workflow(ctx, s)
	}
	if err != nil {
		return out, s, r, f, p, err
	}
	defer func() {
		if e := store.Close(); e != nil && open != nil {
			out = BuilderAgentParallelJoinViewV1{}
			err = errors.Join(err, e)
		}
	}()
	r, err = store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, launch)
	if err != nil || r.Claim.ScopeDigest != s.digest {
		return out, s, r, f, p, workflow.ErrConflict
	}
	out = BuilderAgentParallelJoinViewV1{WorkflowID: r.WorkflowID, WorkspaceHash: s.hash, LaunchID: launch, Status: "roots_unconfirmed", Sequence: 1, EventHash: r.Event.EventHash, HumanStepID: r.Claim.Draft.Nodes[3].ID}
	if r.Claim.AutoJoin != nil {
		a := r.Claim.AutoJoin
		out.AutoJoin = &BuilderAgentParallelAutoJoinLocatorV1{Mode: a.Mode, StepID: a.Join.StepID, RunID: a.Join.RunID, Deadline: a.Deadline}
		out.Status = "auto_join_unconfirmed"
	}
	for i, root := range r.Claim.Claims {
		out.Roots[i] = BuilderAgentParallelRootViewV1{StepID: root.StepID, RunID: root.RunID, Status: "reserved_unconfirmed"}
	}
	if r.Join != nil {
		out.Sequence, out.EventHash = r.JoinEvent.Seq, r.JoinEvent.EventHash
		j := r.Join.Claims[0]
		out.Join = &BuilderAgentParallelRootViewV1{StepID: j.StepID, RunID: j.RunID, Status: "reserved_unconfirmed"}
		out.Status = "join_unconfirmed"
	}
	var j *journalsqlite.Journal
	var e error
	if open == nil {
		j, e = openReadOnlyJournalContext(ctx, s.scope.StateDir, s.hash)
	} else {
		j, e = open.journal(ctx, s)
	}
	if e != nil {
		if errors.Is(e, os.ErrNotExist) && r.Join == nil && s.unchanged() {
			again, aerr := store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, launch)
			if aerr == nil && sameBuilderParallelHeadV1(again, r) && s.unchanged() && ctx.Err() == nil {
				return out, s, r, f, p, nil
			}
			return out, s, r, f, p, workflow.ErrConflict
		}
		return out, s, r, f, p, e
	}
	defer func() {
		if e := j.Close(); e != nil && open != nil {
			out = BuilderAgentParallelJoinViewV1{}
			err = errors.Join(err, e)
		}
	}()
	for i, root := range r.Claim.Claims {
		events, e := j.Load(ctx, root.RunID)
		if e != nil {
			return out, s, r, f, p, e
		}
		v, _, e := validateBuilderParallelRootV1(s, r, i, events)
		if e != nil {
			return out, s, r, f, p, e
		}
		out.Roots[i] = v
	}
	if r.Claim.AutoJoin != nil && r.Join == nil {
		future, e := j.Load(ctx, r.Claim.AutoJoin.Join.RunID)
		if e != nil || len(future) != 0 {
			return BuilderAgentParallelJoinViewV1{}, s, r, f, p, errors.Join(ErrStateCorrupt, e)
		}
	}
	if out.Roots[0].Status == "succeeded" && out.Roots[1].Status == "succeeded" {
		f, e = readBuilderParallelRootFactsV1(ctx, s, r, j)
		if e != nil {
			return out, s, r, f, p, e
		}
		if r.Join == nil && r.Claim.AutoJoin == nil {
			out.Status = "roots_succeeded"
		}
	}
	if r.Join != nil {
		if !builderParallelJoinFactsMatchV1(f, *r.Join) {
			return out, s, r, f, p, ErrStateCorrupt
		}
		events, e := j.Load(ctx, r.Join.Claims[0].RunID)
		if e != nil {
			return out, s, r, f, p, e
		}
		v, joined, e := validateBuilderParallelJoinRunV1(s, r, f, events)
		if e != nil {
			return out, s, r, f, p, e
		}
		out.Join = &v
		p = joined
		switch v.Status {
		case "succeeded":
			out.Status = "waiting_human"
		case "failed", "cancelled":
			out.Status = "join_stopped"
		}
		if r.Decision != nil {
			if v.Status != "succeeded" || r.Decision.Join != builderParallelAnswerProofV1(v, p.LastAssistantMessage) {
				return out, s, r, f, p, ErrStateCorrupt
			}
			out.Sequence, out.EventHash = r.DecisionEvent.Seq, r.DecisionEvent.EventHash
			out.Status = r.Decision.Decision
			out.Decision = r.Decision
		}
	}
	again, e := store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, launch)
	if e != nil || !sameBuilderParallelHeadV1(again, r) || !s.unchanged() || ctx.Err() != nil {
		return BuilderAgentParallelJoinViewV1{}, s, r, f, p, workflow.ErrConflict
	}
	return
}
func (Service) ReadBuilderAgentParallelJoinV1(ctx context.Context, input WorkflowScope, launch string) (BuilderAgentParallelJoinViewV1, error) {
	v, _, _, _, _, e := readBuilderParallelJoinV1(ctx, input, launch)
	return v, e
}

type builderParallelJoinPermitV1 struct {
	s             builderParallelScopeV1
	cfg           config.Config
	r             workflow.BuilderAgentParallelRootsReservationV1
	facts         builderParallelJoinFactsV1
	store         *workflowsqlite.Store
	lease         *lock.Lock
	lockInfo      os.FileInfo
	host          *builderAutoJoinHostWitnessV1
	active, bound atomic.Bool
}

func (p *builderParallelJoinPermitV1) claim() workflow.BuilderAgentParallelRootClaimV1 {
	return p.r.Join.Claims[0]
}

// 汇合只消费原已核验结果；预算提示仅属于读取根。
func (*builderParallelJoinPermitV1) budgetCueEnabled() bool { return false }

func (p *builderParallelJoinPermitV1) verify(ctx context.Context) error {
	st, e := os.Lstat(workspaceLockPath(p.s.scope.StateDir, p.s.hash))
	if !p.active.Load() || p.lease == nil || e != nil || !os.SameFile(p.lockInfo, st) || !p.s.unchanged() || ctx.Err() != nil || !builderParallelAutoGrantLiveV1(ctx, p.r.Claim) {
		return workflow.ErrConflict
	}
	current, e := p.store.ReadBuilderAgentParallelRootsV1(ctx, p.s.hash, p.r.Claim.LaunchID)
	if e != nil || !sameBuilderParallelHeadV1(current, p.r) {
		return workflow.ErrConflict
	}
	if _, e = builderParallelJoinConfigV1(p.s, p.r); e != nil {
		return e
	}
	j, e := openReadOnlyJournalContext(ctx, p.s.scope.StateDir, p.s.hash)
	if e != nil {
		return e
	}
	defer j.Close()
	f, e := readBuilderParallelRootFactsV1(ctx, p.s, p.r, j)
	if e != nil || !reflect.DeepEqual(f, p.facts) {
		return workflow.ErrConflict
	}
	if p.r.Claim.AutoJoin != nil && (!builderParallelAutoSavedDraftV1(ctx, p.s, p.r.Claim) || !builderParallelAutoAnchorLiveV1(ctx, p.s, p.lockInfo, p.r.Claim)) {
		return workflow.ErrConflict
	}
	return builderAutoJoinHostAllowedV1(ctx, p.s, p.r.Claim, p.host)
}
func (p *builderParallelJoinPermitV1) checkScope(w, state, hash string, cfg config.Config) error {
	if w != p.s.scope.Workspace || state != p.s.scope.StateDir || hash != p.s.hash || cfg.Fingerprint() != p.cfg.Fingerprint() {
		return workflow.ErrConflict
	}
	return p.verify(context.Background())
}
func (p *builderParallelJoinPermitV1) validateOptions(o RunOptions) error {
	c := p.claim()
	if o.Task != p.r.Claim.Draft.Nodes[2].Goal || o.PreassignedRunID != c.RunID || o.SessionID != c.SessionID || o.PriorContext != p.facts.context || o.PriorContextRef != nil || o.ParentRunID != "" || o.PrevRunID != "" || len(o.ParentTools) != 0 || o.RequireSessionTail || o.ForkSource != nil || o.personalMemoryContext || o.Steering != nil || o.Acceptance != nil || o.workflowScript != nil || o.workflowLink != nil || o.taskParallelV2 != nil || o.sideAdmissionStateDir != nil || !o.DisableUserInstructions {
		return workflow.ErrConflict
	}
	return p.checkScope(o.Workspace, o.StateDir, p.s.hash, o.Config)
}
func (p *builderParallelJoinPermitV1) assembleBoot(s Service, o RunOptions) (*Boot, error) {
	return s.assembleBootWithWaveScope(o.Workspace, o.StateDir, o.Config, o.OnEvent, false, p)
}
func (p *builderParallelJoinPermitV1) barrier(ctx context.Context, bound bool) error {
	if bound && !p.bound.Load() {
		return workflow.ErrConflict
	}
	return p.verify(ctx)
}
func (p *builderParallelJoinPermitV1) validateActive(_ context.Context, _ *Boot, active []domain.RunProjection) error {
	if len(active) != 0 {
		return ErrActiveRun
	}
	return nil
}
func (p *builderParallelJoinPermitV1) storeLink(ctx context.Context, b *Boot) (contract.Ref, error) {
	if e := p.verify(ctx); e != nil {
		return contract.Ref{}, e
	}
	raw, e := canonicaljson.Marshal(builderParallelJoinLink(p.r))
	if e != nil {
		return contract.Ref{}, e
	}
	ref, e := b.Artifacts.Put(raw, builderParallelJoinMediaV1)
	ref.TruncatedPreview = ""
	return ref, e
}
func (p *builderParallelJoinPermitV1) bindCreated(ctx context.Context, b *Boot, first domain.Event) error {
	events, e := b.Journal.Load(ctx, first.RunID)
	if e != nil || len(events) != 1 || events[0].EventHash != first.EventHash {
		return workflow.ErrConflict
	}
	v, _, e := validateBuilderParallelJoinRunV1(p.s, p.r, p.facts, events)
	if e != nil || v.Sequence != 1 || !p.bound.CompareAndSwap(false, true) {
		return workflow.ErrConflict
	}
	return p.verify(ctx)
}

type builderParallelJoinProviderV1 struct {
	p    *builderParallelJoinPermitV1
	next ports.Provider
	used atomic.Bool
}

func (p *builderParallelJoinProviderV1) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	w := p.p
	if !w.bound.Load() || !p.used.CompareAndSwap(false, true) || w.verify(ctx) != nil || req.Model != w.cfg.Provider.Model || p.next == nil || len(req.Messages) != 3 || len(req.Tools) != 3 {
		return workflow.ErrConflict
	}
	for _, m := range req.Messages {
		if m.ToolCallID != "" || len(m.ToolCalls) != 0 || len(m.ProtocolBlocks) != 0 {
			return workflow.ErrConflict
		}
	}
	if req.Messages[0].Role != "system" || req.Messages[0].Content == "" || req.Messages[1].Role != "user" || req.Messages[1].Content != agent.SessionContextBlock(w.facts.context) || req.Messages[2].Role != "user" || req.Messages[2].Content != w.r.Claim.Draft.Nodes[2].Goal {
		return workflow.ErrConflict
	}
	seen := map[string]bool{}
	for _, tool := range req.Tools {
		if !builderParallelToolV1(tool.Name) || seen[tool.Name] {
			return workflow.ErrConflict
		}
		seen[tool.Name] = true
	}
	// Keep the exact admitted readonly request shape; reject any tool event
	// before it enters Core, so even a malicious answer cannot read new files.
	bad := false
	err := p.next.Stream(ctx, req, func(ev ports.ModelEvent) error {
		if bad || ev.Kind == ports.ToolCallEvent || ev.ToolCall != nil {
			bad = true
			return workflow.ErrConflict
		}
		return emit(ev)
	})
	if bad {
		return workflow.ErrConflict
	}
	return err
}

func (service Service) StartBuilderAgentParallelJoinV1(ctx context.Context, input WorkflowScope, launch string, requested BuilderAgentParallelJoinReviewV1, expected string, sink EventSink) (out BuilderAgentParallelJoinViewV1, retErr error) {
	c := requested.Claim
	if ctx == nil || c.AutoJoinGrantDigest != "" || expected == "" || expected != c.ReviewDigest {
		return out, workflow.ErrConflict
	}
	review, s, cfg, r, e := service.prepareBuilderParallelJoinV1(ctx, input, launch, &c)
	if e != nil || !reflect.DeepEqual(review, requested) {
		return out, workflow.ErrConflict
	}
	if e = rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir); e != nil {
		return out, e
	}
	path := workspaceLockPath(s.scope.StateDir, s.hash)
	info, e := os.Lstat(path)
	if e != nil {
		return out, e
	}
	lease, e := lock.AcquireExistingPinned(path, info)
	if e != nil {
		return out, e
	}
	defer func() { retErr = errors.Join(retErr, lease.Release()) }()
	if e = builderAutoJoinHostAllowedV1(ctx, s, r.Claim, nil); e != nil {
		return out, e
	}
	j, e := openReadOnlyJournalContext(ctx, s.scope.StateDir, s.hash)
	if e != nil {
		return out, e
	}
	active, aerr := j.NonTerminalRuns(ctx, s.hash)
	occupied, oerr := j.Load(ctx, c.Claims[0].RunID)
	facts, ferr := readBuilderParallelRootFactsV1(ctx, s, r, j)
	cerr := j.Close()
	if aerr != nil || oerr != nil || ferr != nil || cerr != nil || len(active) != 0 || len(occupied) != 0 || !builderParallelJoinFactsMatchV1(facts, c) {
		return out, errors.Join(workflow.ErrConflict, aerr, oerr, ferr, cerr)
	}
	review, again, _, current, e := service.prepareBuilderParallelJoinV1(ctx, input, launch, &c)
	st, se := os.Lstat(path)
	if e != nil || !reflect.DeepEqual(review, requested) || again.digest != s.digest || !sameBuilderParallelHeadV1(current, r) || !s.unchanged() || se != nil || !os.SameFile(info, st) || rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir) != nil {
		return out, workflow.ErrConflict
	}
	store, e := workflowsqlite.Open(workflowDBPath(s.scope.StateDir, s.hash))
	if e != nil {
		return out, e
	}
	defer store.Close()
	if e = builderAutoJoinHostAllowedV1(ctx, s, r.Claim, nil); e != nil {
		return out, e
	}
	receipt, e := store.ClaimBuilderAgentParallelJoinV1(ctx, s.hash, launch, c, expected)
	if e != nil || !receipt.Confirmed {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	r, e = store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, launch)
	if e != nil || r.JoinEvent == nil || r.JoinEvent.EventHash != receipt.Attempted.EventHash {
		return out, workflow.ErrConflict
	}
	return service.runBuilderParallelJoinClaimedV1(ctx, input, s, cfg, r, facts, store, lease, info, sink, nil)
}

// Only an original live owner with a confirmed exact Join claim calls this.
func (service Service) runBuilderParallelJoinClaimedV1(ctx context.Context, input WorkflowScope, s builderParallelScopeV1, cfg config.Config, r workflow.BuilderAgentParallelRootsReservationV1, facts builderParallelJoinFactsV1, store *workflowsqlite.Store, lease *lock.Lock, info os.FileInfo, sink EventSink, host *builderAutoJoinHostWitnessV1) (out BuilderAgentParallelJoinViewV1, retErr error) {
	if r.Join == nil || r.JoinEvent == nil || !builderParallelJoinFactsMatchV1(facts, *r.Join) || ctx == nil || lease == nil || info == nil {
		return out, workflow.ErrConflict
	}
	c := *r.Join
	launch := r.Claim.LaunchID
	var e error
	p := &builderParallelJoinPermitV1{s: s, cfg: cfg, r: r, facts: facts, store: store, lease: lease, lockInfo: info, host: host}
	p.active.Store(true)
	defer p.active.Store(false)
	until, _ := time.Parse(time.RFC3339Nano, c.ValidUntil)
	deadline := r.JoinEvent.OccurredAt.Add(time.Duration(r.Claim.MaxWallSeconds) * time.Second)
	if until.Before(deadline) {
		deadline = until
	}
	if r.Claim.AutoJoin != nil {
		deadline, e = workflow.BuilderAgentParallelAutoJoinDeadlineV1(r.Claim)
		if e != nil {
			return out, e
		}
	}
	runCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if e = builderAutoJoinHostAllowedV1(runCtx, s, r.Claim, host); e != nil {
		return out, e
	}
	runner := Service{NewProvider: func(actual config.Config) (ports.Provider, error) {
		if actual.Fingerprint() != cfg.Fingerprint() || p.verify(runCtx) != nil {
			return nil, workflow.ErrConflict
		}
		svc := (Service{NewProvider: service.NewProvider}).withModelState(s.scope.StateDir)
		var next ports.Provider
		var e error
		if service.NewProvider == nil {
			transport := modelSendTransport{stateDir: s.scope.StateDir, protocol: actual.Provider.Protocol, guard: p.verify}
			next, e = svc.providerWithReviewedRequestPolicy(actual, s.scope.Workspace, refuseBuilderRedirect, true, false, nil, transport, "")
		} else {
			next, e = svc.providerWithSendPolicy(actual, s.scope.Workspace, refuseBuilderRedirect, true)
		}
		if e != nil {
			return nil, e
		}
		return &builderParallelJoinProviderV1{p: p, next: next}, nil
	}}
	root := p.claim()
	_, runErr := runner.run(runCtx, RunOptions{Task: r.Claim.Draft.Nodes[2].Goal, Workspace: s.scope.Workspace, StateDir: s.scope.StateDir, Config: cfg, OnEvent: sink, DisableUserInstructions: true, PreassignedRunID: root.RunID, SessionID: root.SessionID, PriorContext: facts.context, builderParallelRoot: p}, nil)
	readCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer stop()
	out, e = service.ReadBuilderAgentParallelJoinV1(readCtx, input, launch)
	return out, errors.Join(runErr, e)
}

func prepareBuilderParallelHumanV1(ctx context.Context, input WorkflowScope, launch, decision, note string, prior *workflow.BuilderAgentParallelHumanDecisionV1) (out BuilderAgentParallelHumanReviewV1, s builderParallelScopeV1, r workflow.BuilderAgentParallelRootsReservationV1, err error) {
	v, s, r, _, p, e := readBuilderParallelJoinV1(ctx, input, launch)
	if e != nil || v.Status != "waiting_human" || v.Join == nil || r.JoinEvent == nil || r.Decision != nil {
		return out, s, r, workflow.ErrConflict
	}
	now := time.Now().UTC()
	c := workflow.BuilderAgentParallelHumanDecisionV1{JoinClaimHash: r.JoinEvent.EventHash, Join: builderParallelAnswerProofV1(*v.Join, p.LastAssistantMessage), HumanStepID: v.HumanStepID, Decision: decision, Note: note, Actor: "human", ReviewedAt: now.Format(time.RFC3339Nano), ValidUntil: now.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	if prior != nil {
		c.ReviewedAt, c.ValidUntil = prior.ReviewedAt, prior.ValidUntil
	}
	c.ReviewDigest, e = workflow.BuilderAgentParallelHumanReviewDigestV1(s.hash, c)
	if e != nil {
		return out, s, r, e
	}
	if _, e = workflow.NewBuilderAgentParallelHumanEventV1(r, c, now); e != nil {
		return out, s, r, e
	}
	return BuilderAgentParallelHumanReviewV1{s.scope.Workspace, r.Claim.Draft.Nodes[3].Goal, p.LastAssistantMessage, c}, s, r, nil
}
func (Service) PreviewBuilderAgentParallelHumanV1(ctx context.Context, input WorkflowScope, launch, decision, note string) (BuilderAgentParallelHumanReviewV1, error) {
	v, _, _, e := prepareBuilderParallelHumanV1(ctx, input, launch, decision, note, nil)
	return v, e
}
func (service Service) DecideBuilderAgentParallelHumanV1(ctx context.Context, input WorkflowScope, launch string, requested BuilderAgentParallelHumanReviewV1, expected string) (out BuilderAgentParallelJoinViewV1, retErr error) {
	c := requested.Decision
	if expected == "" || expected != c.ReviewDigest {
		return out, workflow.ErrConflict
	}
	review, s, r, e := prepareBuilderParallelHumanV1(ctx, input, launch, c.Decision, c.Note, &c)
	if e != nil || !reflect.DeepEqual(review, requested) {
		return out, workflow.ErrConflict
	}
	if e = rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir); e != nil {
		return out, e
	}
	path := workspaceLockPath(s.scope.StateDir, s.hash)
	info, e := os.Lstat(path)
	if e != nil {
		return out, e
	}
	lease, e := lock.AcquireExistingPinned(path, info)
	if e != nil {
		return out, e
	}
	defer func() { retErr = errors.Join(retErr, lease.Release()) }()
	review, again, current, e := prepareBuilderParallelHumanV1(ctx, input, launch, c.Decision, c.Note, &c)
	st, se := os.Lstat(path)
	if e != nil || !reflect.DeepEqual(review, requested) || again.digest != s.digest || !sameBuilderParallelHeadV1(current, r) || !s.unchanged() || se != nil || !os.SameFile(info, st) || rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir) != nil {
		return out, workflow.ErrConflict
	}
	store, e := workflowsqlite.Open(workflowDBPath(s.scope.StateDir, s.hash))
	if e != nil {
		return out, e
	}
	defer store.Close()
	receipt, e := store.DecideBuilderAgentParallelHumanV1(ctx, s.hash, launch, c, expected)
	if e != nil || !receipt.Confirmed {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	readCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer stop()
	out, e = service.ReadBuilderAgentParallelJoinV1(readCtx, input, launch)
	if e != nil || out.EventHash != receipt.Attempted.EventHash || out.Status != c.Decision {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	return out, nil
}

func (service Service) CancelBuilderAgentParallelJoinV1(ctx context.Context, input WorkflowScope, launch string, run domain.RunID, seq uint64, head, reason string) (out BuilderAgentParallelJoinViewV1, err error) {
	if seq == 0 || head == "" || reason == "" {
		return out, workflow.ErrConflict
	}
	v, s, r, f, _, e := readBuilderParallelJoinV1(ctx, input, launch)
	if e != nil || v.Join == nil || v.Join.RunID != run || v.Join.Sequence != seq || v.Join.EventHash != head || v.Join.Status != "run_unconfirmed" || r.Claim.ConfigFingerprint != s.scope.Config.Fingerprint() {
		return out, workflow.ErrConflict
	}
	cfg, e := builderParallelConfigWithBudgetV1(s.scope.Config, r.Claim.Budget)
	if e != nil || cfg.Fingerprint() != r.Claim.WorkerConfigFingerprint {
		return out, workflow.ErrConflict
	}
	store, e := openWorkflowStoreReadOnly(s.scope.StateDir, s.hash)
	if e != nil {
		return out, e
	}
	defer store.Close()
	guard := func(checkCtx context.Context, events []domain.Event, p domain.RunProjection) error {
		again, e := store.ReadBuilderAgentParallelRootsV1(checkCtx, s.hash, launch)
		if e != nil || !sameBuilderParallelHeadV1(again, r) || !s.unchanged() {
			return workflow.ErrConflict
		}
		j, e := openReadOnlyJournalContext(checkCtx, s.scope.StateDir, s.hash)
		if e != nil {
			return e
		}
		defer j.Close()
		facts, e := readBuilderParallelRootFactsV1(checkCtx, s, r, j)
		if e != nil || !reflect.DeepEqual(facts, f) {
			return workflow.ErrConflict
		}
		v, actual, e := validateBuilderParallelJoinRunV1(s, r, f, events)
		if e != nil || v.Status != "run_unconfirmed" || actual.ID != p.ID || v.Sequence != seq || v.EventHash != head || p.PendingOperation != nil || len(p.Children) != 0 {
			return workflow.ErrConflict
		}
		return nil
	}
	_, e = service.Abort(ctx, AbortOptions{RunID: run, Reason: reason, Workspace: s.scope.Workspace, StateDir: s.scope.StateDir, Config: cfg, builderParallelAbortGuard: guard})
	if e != nil {
		return out, e
	}
	return service.ReadBuilderAgentParallelJoinV1(ctx, input, launch)
}
