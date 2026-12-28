package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// LearningCompletionReviewSelection 仅用于本次明确原批准后的只读作者草案。
type LearningCompletionReviewSelection struct {
	CandidateName    string
	CheckID          string
	MaxModelRequests uint64
	SourceConfigPath string
	TargetConfigPath string
}

func (q LearningCompletionReviewSelection) Valid() bool {
	return ValidReviewedWorkspaceSkillName(q.CandidateName) && skillCandidateSourceIdentifier(q.CheckID) && q.MaxModelRequests > 0 && q.MaxModelRequests <= maxSkillAuthorRequests && filepath.IsAbs(q.SourceConfigPath) && filepath.Clean(q.SourceConfigPath) == q.SourceConfigPath && filepath.IsAbs(q.TargetConfigPath) && filepath.Clean(q.TargetConfigPath) == q.TargetConfigPath
}

// LearningCompletionAuthorReview 不授予作者Task创建、模型、技能安装或启用权限。
type LearningCompletionAuthorReview struct {
	Version           int               `json:"version"`
	ReviewOnly        bool              `json:"review_only"`
	EffectNotMeasured bool              `json:"effect_not_measured"`
	RunID             domain.RunID      `json:"run_id"`
	WorkspaceHash     string            `json:"workspace_hash"`
	Status            string            `json:"status"`
	Draft             *SkillAuthorDraft `json:"draft,omitempty"`
}

type learningCompletionConfigPin struct {
	path, fingerprint string
	info              os.FileInfo
}

func readLearningCompletionConfigPin(path string, cfg config.Config) (learningCompletionConfigPin, error) {
	var z learningCompletionConfigPin
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return z, ErrTaskUnverified
	}
	p, e := filepath.EvalSymlinks(path)
	before, be := os.Lstat(path)
	if e != nil || be != nil || p != path || !before.Mode().IsRegular() {
		return z, ErrTaskUnverified
	}
	actual, e := config.Load(path, config.Overrides{})
	after, ae := os.Lstat(path)
	if e != nil || ae != nil || actual.Fingerprint() != cfg.Fingerprint() || !learningCompletionSameFile(before, after) {
		return z, ErrTaskUnverified
	}
	return learningCompletionConfigPin{path, cfg.Fingerprint(), before}, nil
}
func learningCompletionSameFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Mode().IsRegular() && b.Mode() == a.Mode() && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
func (p learningCompletionConfigPin) current(cfg config.Config) bool {
	fresh, e := readLearningCompletionConfigPin(p.path, cfg)
	return e == nil && fresh.fingerprint == p.fingerprint && learningCompletionSameFile(p.info, fresh.info)
}

// LearningCompletionReviewPreparation 仅保持本进程的原待审批事实与目录身份；不是可序列化的授权。
type LearningCompletionReviewPreparation struct {
	source, target                        TaskScope
	selection                             LearningCompletionReviewSelection
	run                                   domain.RunID
	hash, approval                        string
	operation                             domain.OperationID
	before                                []domain.Event
	workspaceInfo, sourceInfo, targetInfo os.FileInfo
	sourceConfig, targetConfig            learningCompletionConfigPin
	destination                           authorDestination
}

func (p *LearningCompletionReviewPreparation) ApprovalOperationID() domain.OperationID {
	if p == nil {
		return ""
	}
	return p.operation
}
func (p *LearningCompletionReviewPreparation) current(ctx context.Context) bool {
	if p == nil || ctx == nil || ctx.Err() != nil || !reviewedSkillSameDirectory(p.source.Workspace, p.workspaceInfo) || !reviewedSkillSameDirectory(p.source.StateDir, p.sourceInfo) || !reviewedSkillSameDirectory(p.target.StateDir, p.targetInfo) || !p.sourceConfig.current(p.source.Config) || !p.targetConfig.current(p.target.Config) {
		return false
	}
	fresh, e := observeSkillAuthorDestination(p.target.Workspace, p.selection.CandidateName, p.target.Config)
	return e == nil && sameSkillAuthorDestination(p.destination, fresh) && ctx.Err() == nil
}

// 只读原当前Run，拒绝旧/专属、会话续链、父子、对账或取消来源。
func (service Service) readLearningCompletionRun(ctx context.Context, scope TaskScope, hash string, id domain.RunID) (domain.RunProjection, []domain.Event, error) {
	var z domain.RunProjection
	if ctx == nil || ctx.Err() != nil || !learningRunID.MatchString(string(id)) || scope.Config.Preset != config.PresetCoding {
		return z, nil, ErrTaskUnverified
	}
	j, e := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if e != nil {
		return z, nil, ErrTaskUnverified
	}
	defer j.Close()
	events, e := j.Load(ctx, id)
	if e != nil || len(events) == 0 || len(events) > maxLearningObservationEvents {
		return z, nil, ErrTaskUnverified
	}
	p, e := domain.Replay(events)
	if e != nil || p.ID != id || p.WorkspaceHash != hash || p.Workspace != scope.Workspace || p.ConfigFingerprint != scope.Config.Fingerprint() || p.ParentRunID != "" || p.PrevRunID != "" || p.ForkSource != nil || p.SessionID != "" || len(p.Children) != 0 || p.PendingOperation != nil {
		return z, nil, ErrTaskUnverified
	}
	// Explicitly exclude assigned/owned/script/parallel and prior-context material.
	var c struct {
		TaskRef         json.RawMessage `json:"task_ref"`
		PriorContextRef json.RawMessage `json:"prior_context_ref"`
	}
	if json.Unmarshal(events[0].Payload, &c) != nil || len(c.TaskRef) != 0 || len(c.PriorContextRef) != 0 || service.RequireStandaloneRun(ctx, WorkflowScope(scope), id) != nil || checkRunArtifactReferences(events, scope.StateDir, hash) != nil {
		return z, nil, ErrTaskUnverified
	}
	raw, e := readFrozenRunConfig(events, scope.StateDir, hash)
	var frozen contract.FrozenRunConfig
	if e != nil || len(raw) == 0 || json.Unmarshal(raw, &frozen) != nil || frozen.Projection.Preset != string(config.PresetCoding) || frozen.ConfigFingerprint != p.ConfigFingerprint || frozen.Projection.Policy.Exec != "ask" {
		return z, nil, ErrTaskUnverified
	}
	for _, ev := range events {
		switch ev.Type {
		case domain.EventOperationReconciled, domain.EventOperationCancelled, domain.EventApprovalDenied, domain.EventApprovalGrantedBoundedV1, domain.EventRunCancelRequested, domain.EventSubagentDelegated, domain.EventSubagentCompleted, domain.EventSteeringInputSubmitted, domain.EventSteeringInputConsumed, domain.EventModelRequestFailed:
			return z, nil, ErrTaskUnverified
		}
	}
	again, e := j.Load(ctx, id)
	if e != nil || !reflect.DeepEqual(events, again) || ctx.Err() != nil {
		return z, nil, ErrTaskUnverified
	}
	return p, events, nil
}
func learningCompletionPendingProcess(events []domain.Event, id domain.OperationID) bool {
	ops, _ := collectLearningOperations(events)
	op := ops[id]
	if op == nil || op.invalid || op.proposal.Seq == 0 || op.start.Seq != 0 || op.terminal.Seq != 0 || op.append.Seq != 0 {
		return false
	}
	var payload struct {
		ToolName  string          `json:"tool_name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(op.proposal.Payload, &payload) != nil || payload.ToolName != "exec_command" {
		return false
	}
	args, e := contract.ParseExecArguments(payload.Arguments)
	return e == nil && directLearningCommand(args.Argv) && len(args.Env) == 0 && len(args.EnvRefs) == 0
}

// PrepareLearningCompletionReview 在实际 Resume 前确认用户明确的独立目标和同一原待审批操作。
// 调用方仍必须走既有 Resume，不从本只读准备派生审批。
func (service Service) PrepareLearningCompletionReview(ctx context.Context, input, target TaskScope, id domain.RunID, approval string, sel LearningCompletionReviewSelection) (*LearningCompletionReviewPreparation, error) {
	if ctx == nil || ctx.Err() != nil || !sel.Valid() || !contract.ValidEvidenceDigest(approval) || !learningRunID.MatchString(string(id)) || input.Workspace != target.Workspace || input.Config.Preset != config.PresetCoding || input.Config.Policy.Exec != "ask" || input.Config.Tools.DelegateAsync || input.Config.MCP != nil || len(input.Config.Hooks) != 0 || config.Validate(input.Config) != nil || config.Validate(target.Config) != nil || target.Config.Preset != config.PresetCoding || target.Config.Skills == nil || !target.Config.Skills.Enabled {
		return nil, ErrTaskUnverified
	}
	ws, wi, e := reviewedSkillPhysicalDirectory(input.Workspace)
	if e != nil || ws != input.Workspace {
		return nil, ErrTaskUnverified
	}
	from, fi, e := reviewedSkillPhysicalDirectory(input.StateDir)
	if e != nil || from != input.StateDir {
		return nil, ErrTaskUnverified
	}
	to, ti, e := reviewedSkillPhysicalDirectory(target.StateDir)
	if e != nil || to != target.StateDir || os.SameFile(wi, fi) || os.SameFile(wi, ti) || os.SameFile(fi, ti) || !independentMCPAuthorScopes(ws, from, to) {
		return nil, ErrTaskUnverified
	}
	source, hash, e := taskMemoryScope(input)
	if e != nil || source.Workspace != ws || source.StateDir != from {
		return nil, ErrTaskUnverified
	}
	dest, h, e := taskMemoryScope(target)
	if e != nil || h != hash || dest.Workspace != ws || dest.StateDir != to {
		return nil, ErrTaskUnverified
	}
	checks := 0
	for i, c := range dest.Config.Verification.Commands {
		cid := c.ID
		if cid == "" {
			cid = fmtVerificationID(i)
		}
		if cid == sel.CheckID && len(c.Argv) > 0 {
			checks++
		}
	}
	if checks != 1 {
		return nil, ErrTaskUnverified
	}
	sc, e := readLearningCompletionConfigPin(sel.SourceConfigPath, source.Config)
	if e != nil {
		return nil, ErrTaskUnverified
	}
	tc, e := readLearningCompletionConfigPin(sel.TargetConfigPath, dest.Config)
	if e != nil {
		return nil, ErrTaskUnverified
	}
	destination, e := observeSkillAuthorDestination(ws, sel.CandidateName, dest.Config)
	if e != nil {
		return nil, ErrTaskUnverified
	}
	p, events, e := service.readLearningCompletionRun(ctx, source, hash, id)
	if e != nil || p.State != domain.RunRunning || p.PendingApproval == nil || p.PendingApproval.Fingerprint != approval || !learningCompletionPendingProcess(events, p.PendingApproval.OperationID) {
		return nil, ErrTaskUnverified
	}
	w := &LearningCompletionReviewPreparation{source: source, target: dest, selection: sel, run: id, hash: hash, approval: approval, operation: p.PendingApproval.OperationID, before: events, workspaceInfo: wi, sourceInfo: fi, targetInfo: ti, sourceConfig: sc, targetConfig: tc, destination: destination}
	if !w.current(ctx) {
		return nil, ErrTaskUnverified
	}
	return w, nil
}

// ResumeWithLearningCompletionReview uses the existing Resume and its original Boot
// workspace lock. The explicit composite request cannot reinterpret a changed
// original scope or pending approval as the reviewed operation.
func (service Service) ResumeWithLearningCompletionReview(ctx context.Context, options ResumeOptions, w *LearningCompletionReviewPreparation) (RunResult, error) {
	if w == nil || ctx == nil || ctx.Err() != nil || options.RunID != w.run || options.Workspace != w.source.Workspace || options.StateDir != w.source.StateDir || options.Config.Fingerprint() != w.source.Config.Fingerprint() || !options.Approval.Approve || options.Approval.Fingerprint != w.approval || options.Approval.Reason != "" || options.ExpectedApprovalOperationID != w.operation || options.Steering != nil || options.verificationSubject != "" || options.sideAdmissionStateDir != nil || options.residentRecoveryGuard != nil {
		return RunResult{}, ErrTaskUnverified
	}
	options.residentRecoveryGuard = func(ctx context.Context, events []domain.Event, projection domain.RunProjection) error {
		// Called by Resume after replay and before any original approval, execution or
		// model request. Re-read ownership and evidence independently in this lock.
		if !w.current(ctx) || !reflect.DeepEqual(events, w.before) || !w.matchPending(projection, events) {
			return ErrTaskUnverified
		}
		fresh, again, e := service.readLearningCompletionRun(ctx, w.source, w.hash, w.run)
		if e != nil || !reflect.DeepEqual(again, events) || !w.matchPending(fresh, again) || !w.current(ctx) {
			return ErrTaskUnverified
		}
		return nil
	}
	return service.Resume(ctx, options)
}

func (w *LearningCompletionReviewPreparation) matchPending(p domain.RunProjection, events []domain.Event) bool {
	return p.State == domain.RunRunning && p.ID == w.run && p.WorkspaceHash == w.hash && p.Workspace == w.source.Workspace && p.ConfigFingerprint == w.source.Config.Fingerprint() && p.PendingOperation == nil && p.PendingApproval != nil && p.PendingApproval.OperationID == w.operation && p.PendingApproval.Fingerprint == w.approval && learningCompletionPendingProcess(events, w.operation)
}

func fmtVerificationID(i int) string { return "verification-" + strconv.Itoa(i+1) }

// A single exact original CLI observation may be suggested, never ranked.
// New nested procedures and any additional command are conservative no-option.
func learningCompletionSelect(r SkillLearningReview) (string, []domain.OperationID, string) {
	if r.Coverage != "complete" || !r.ReviewOnly || !r.EffectNotMeasured || r.CandidateCreated || r.Source != nil || r.DocumentedPractice == nil || r.DocumentedPractice.Coverage != "complete" {
		return "", nil, "unconfirmed"
	}
	count := len(r.Observations) + len(r.DocumentedPractice.Observations)
	// Both independently projected statuses must agree with their actual rows.
	statusFor := func(n int) string {
		if n == 0 {
			return "none_observed"
		}
		return "observed_needs_independent_review"
	}
	if r.Status != statusFor(len(r.Observations)) || r.DocumentedPractice.Status != statusFor(len(r.DocumentedPractice.Observations)) {
		return "", nil, "unconfirmed"
	}
	if count == 0 {
		return "", nil, "none_observed"
	}
	if count != 1 {
		return "", nil, "ambiguous"
	}
	var digest string
	var ids []domain.OperationID
	if len(r.Observations) == 1 {
		o := r.Observations[0]
		digest = o.CommandDigest
		ids = []domain.OperationID{o.Failure.OperationID, o.Help.OperationID, o.Practice.OperationID}
	} else {
		o := r.DocumentedPractice.Observations[0]
		digest = o.CommandDigest
		ids = []domain.OperationID{o.Help.OperationID, o.Practice.OperationID}
	}
	seen := map[domain.OperationID]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			return "", nil, "unconfirmed"
		}
		seen[id] = true
	}
	if !contract.ValidEvidenceDigest(digest) {
		return "", nil, "unconfirmed"
	}
	return digest, ids, "reviewable"
}

// Use original actual process approval facts, not a derived policy grant.
func learningCompletionApprovedProcesses(events []domain.Event, ids []domain.OperationID, pending domain.OperationID, fingerprint string, before int) bool {
	ops, _ := collectLearningOperations(events)
	if len(ops) == 0 {
		return false
	}
	// nil is an explicit full-run validation for none/ambiguous observations;
	// selected nonnil IDs must cover the complete supported procedure.
	if ids == nil {
		for id := range ops {
			ids = append(ids, id)
		}
	}
	if len(ops) != len(ids) {
		return false
	}
	facts := make(map[domain.OperationID]*reuseComparisonOperation, len(ids))
	for _, id := range ids {
		op := ops[id]
		if op == nil || facts[id] != nil {
			return false
		}
		if _, ok := readLearningStep(*op); !ok {
			return false
		}
		facts[id] = &reuseComparisonOperation{learningOperation: *op}
	}
	for _, ev := range events {
		if ev.OperationID == nil {
			continue
		}
		x := facts[*ev.OperationID]
		if x == nil {
			return false
		}
		switch ev.Type {
		case domain.EventApprovalRequested:
			if x.ask.Seq != 0 {
				return false
			}
			x.ask = ev
		case domain.EventApprovalGranted:
			if x.grant.Seq != 0 {
				return false
			}
			x.grant = ev
		case domain.EventPolicyDecided:
			if len(x.policies) >= 2 {
				return false
			}
			x.policies = append(x.policies, ev)
		}
	}
	pendingSeen := false
	for id, x := range facts {
		_, actual, ok := reuseComparisonApproval(*x)
		if !ok {
			return false
		}
		if id == pending {
			if actual != fingerprint || x.grant.Seq <= uint64(before) {
				return false
			}
			pendingSeen = true
		}
	}
	return pendingSeen
}

func learningCompletionSlotAbsent(source string, target TaskScope, run domain.RunID, digest string) bool {
	s, e := resolveAuthorCreateScope(source, target, run, digest)
	if e != nil {
		return false
	}
	root, _, e := s.open(false)
	if errors.Is(e, os.ErrNotExist) {
		return s.verify()
	}
	if e != nil {
		return false
	}
	defer root.Close()
	_, e = root.Lstat(s.slot)
	return errors.Is(e, os.ErrNotExist) && s.verify()
}

// ReviewCompletedRunLearningAuthorDraft 仅原 Resume 真成功后由调用方显式调用。
// 新草案核对不改变原运行终态；失败状态不产生作者领取或建议重派。
func (service Service) ReviewCompletedRunLearningAuthorDraft(ctx context.Context, w *LearningCompletionReviewPreparation, completed domain.RunID) LearningCompletionAuthorReview {
	out := LearningCompletionAuthorReview{Version: 1, ReviewOnly: true, EffectNotMeasured: true, Status: "unconfirmed"}
	if w == nil {
		return out
	}
	out.RunID, out.WorkspaceHash = w.run, w.hash
	if completed != w.run || !w.current(ctx) {
		return out
	}
	p, events, e := service.readLearningCompletionRun(ctx, w.source, w.hash, w.run)
	if e != nil || p.State != domain.RunCompleted || p.PendingApproval != nil || len(events) <= len(w.before) || !reflect.DeepEqual(events[:len(w.before)], w.before) || events[len(events)-1].Type != domain.EventRunCompleted {
		return out
	}
	// Verify the original user's exact approval was newly recorded, even for none/ambiguous.
	grants := 0
	for _, ev := range events[len(w.before):] {
		if ev.Type != domain.EventApprovalGranted {
			continue
		}
		var g struct{ Fingerprint, Actor string }
		if ev.OperationID == nil || *ev.OperationID != w.operation || json.Unmarshal(ev.Payload, &g) != nil || g.Fingerprint != w.approval || g.Actor != "user" {
			return out
		}
		grants++
	}
	if grants != 1 || !learningCompletionApprovedProcesses(events, nil, w.operation, w.approval, len(w.before)) {
		return out
	}
	q := SkillLearningQuery{WorkspaceHash: w.hash, RunID: w.run}
	observed, e := service.ReadSkillLearningOpportunitiesIncludingDocumentedPractice(ctx, w.source, q, false)
	if e != nil || observed.RunID != w.run || observed.WorkspaceHash != w.hash || !w.current(ctx) {
		return out
	}
	digest, ids, status := learningCompletionSelect(observed)
	if status != "reviewable" {
		fresh, again, e := service.readLearningCompletionRun(ctx, w.source, w.hash, w.run)
		if e == nil && fresh.State == domain.RunCompleted && reflect.DeepEqual(events, again) && w.current(ctx) {
			out.Status = status
		}
		return out
	}
	if !learningCompletionApprovedProcesses(events, ids, w.operation, w.approval, len(w.before)) || !learningCompletionSlotAbsent(w.source.StateDir, w.target, w.run, digest) {
		return out
	}
	draft, e := service.ReviewSkillAuthorDraft(ctx, w.source.StateDir, w.target, SkillAuthorDraftQuery{Learning: q, CommandDigest: digest, CandidateName: w.selection.CandidateName, CheckID: w.selection.CheckID, MaxModelRequests: w.selection.MaxModelRequests})
	if e != nil || !draft.ReviewOnly || draft.CandidateCreated || draft.TaskCreated || draft.SourceRunID != w.run || draft.MaxModelRequests != w.selection.MaxModelRequests || !contract.ValidEvidenceDigest(draft.ReviewDigest) || draft.Source != nil || !w.current(ctx) || !learningCompletionSlotAbsent(w.source.StateDir, w.target, w.run, digest) {
		return out
	}
	if draft.DocumentedPractice != nil {
		if len(ids) != 2 || draft.DocumentedPractice.CommandDigest != digest || draft.Original != (SkillLearningObservation{}) {
			return out
		}
	} else if len(ids) != 3 || draft.Original.CommandDigest != digest {
		return out
	}
	fresh, again, e := service.readLearningCompletionRun(ctx, w.source, w.hash, w.run)
	if e != nil || fresh.State != domain.RunCompleted || !reflect.DeepEqual(events, again) || !w.current(ctx) || !learningCompletionSlotAbsent(w.source.StateDir, w.target, w.run, digest) {
		return out
	}
	out.Status, out.Draft = "reviewable", &draft
	return out
}
