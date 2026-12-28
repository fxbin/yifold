package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

var errSkillStageObservation = errors.New("original skill resource stage not confirmed; inspect original pending operation")

// SkillStagePublicationObservation describes current target bytes, not the
// historical publication's attribution or success.
type SkillStagePublicationObservation struct {
	WorkspaceHash          string             `json:"workspace_hash"`
	RunID                  domain.RunID       `json:"run_id"`
	OperationID            domain.OperationID `json:"operation_id"`
	StartedEventHash       string             `json:"started_event_hash"`
	JournalHeadHash        string             `json:"journal_head_hash"`
	TargetRelativePath     string             `json:"target_relative_path"`
	ExpectedSHA256         string             `json:"expected_sha256"`
	ExpectedBytes          int64              `json:"expected_bytes"`
	Observation            string             `json:"observation"`
	OriginalPending        bool               `json:"original_pending"`
	PublicationAttribution string             `json:"publication_attribution"`
}

type skillStageRecord struct {
	selector   contract.SkillResourceStageSelector
	path       string
	raw        json.RawMessage
	projection domain.RunProjection
}

func stageEventHash(h string) bool {
	return len(h) == 64 && h != domain.GenesisHash && strings.Trim(h, "0123456789abcdef") == ""
}

// classifySkillStageHistory uses only original proposals and policy events.
// An ambiguous stage is never treated as an ordinary patch.
func classifySkillStageHistory(events []domain.Event, runID domain.RunID, op domain.OperationID, expectedStart string) (r skillStageRecord, selected bool, err error) {
	p, e := domain.Replay(events)
	if e != nil || p.ID != runID || p.State != domain.RunRunning || p.PendingOperation == nil || p.PendingOperation.ID != op || p.CurrentTurn == nil {
		return r, false, errSkillStageObservation
	}
	pending := p.PendingOperation
	turn := *p.CurrentTurn
	var proposed, ask, requested, granted, allowed, started bool
	var fingerprint string
	var proposalCount int
	for _, ev := range events {
		if ev.OperationID == nil || *ev.OperationID != op {
			continue
		}
		switch ev.Type {
		case domain.EventToolCallProposed:
			proposalCount++
			var q struct {
				ToolName  string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal(ev.Payload, &q) == nil && q.ToolName == "apply_patch" && contract.IsSkillResourceStageMode(q.Arguments) {
				selected = true
				r.raw = q.Arguments
				proposed = ev.TurnID != nil && *ev.TurnID == turn && proposalCount == 1
			}
		case domain.EventPolicyDecided:
			var q struct{ Effect, Rule, Fingerprint string }
			if json.Unmarshal(ev.Payload, &q) != nil {
				continue
			}
			if q.Rule == "skill_resource_stage" {
				selected = true
				ask = proposed && !ask && q.Effect == "ask" && contract.ValidEvidenceDigest(q.Fingerprint)
				fingerprint = q.Fingerprint
			}
			if q.Rule == "approved_once" {
				allowed = granted && !allowed && q.Effect == "allow" && q.Fingerprint == fingerprint
			}
		case domain.EventApprovalRequested:
			var q struct{ Fingerprint, Rule string }
			requested = ask && !requested && json.Unmarshal(ev.Payload, &q) == nil && q.Rule == "skill_resource_stage" && q.Fingerprint == fingerprint
		case domain.EventApprovalGranted:
			var q struct{ Fingerprint, Actor string }
			granted = requested && !granted && json.Unmarshal(ev.Payload, &q) == nil && q.Actor == "user" && q.Fingerprint == fingerprint
		case domain.EventOperationStarted:
			started = allowed && !started && ev.EventHash == pending.StartedEventHash
		}
	}
	if !selected {
		return r, false, nil
	}
	path, selector, e := tools.SkillStageSelectorFromProposal(r.raw)
	if e != nil || proposalCount != 1 || !proposed || !ask || !requested || !granted || !allowed || !started ||
		!stageEventHash(pending.StartedEventHash) || expectedStart != "" && expectedStart != pending.StartedEventHash ||
		pending.ToolName != "apply_patch" || pending.SideEffectClass != "workspace" || pending.PlannedPath != path || pending.PlannedBefore != "absent" || pending.PlannedAfter != selector.SHA256 {
		return r, true, errSkillStageObservation
	}
	r.path, r.selector, r.projection = path, selector, p
	return r, true, nil
}

func (s Service) verifySkillStageOwner(ctx context.Context, owner *stageResumeOwner, cfg config.Config, state string, events []domain.Event, p domain.RunProjection) error {
	if len(events) == 0 || !validResourceStagingConfig(cfg) || !s.resourceStagingServiceOrdinary() || p.Workspace != owner.workspace || p.WorkspaceHash != owner.hash ||
		p.ConfigFingerprint != cfg.Fingerprint() || p.SessionID != "" || p.PrevRunID != "" || p.ParentRunID != "" || p.ForkSource != nil || len(p.Children) != 0 ||
		!owner.current(owner.workspace, owner.hash, state) {
		return errSkillStageObservation
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(events[0].Payload, &fields) != nil || len(fields["task_ref"]) != 0 || len(fields["prior_context_ref"]) != 0 ||
		s.RequireStandaloneRun(ctx, WorkflowScope{Workspace: owner.workspace, StateDir: state, Config: cfg}, p.ID) != nil ||
		checkFrozenRunContract(events, state, owner.hash) != nil || checkRunArtifactReferences(events, state, owner.hash) != nil ||
		!owner.current(owner.workspace, owner.hash, state) || ctx.Err() != nil {
		return errSkillStageObservation
	}
	return nil
}

// InspectSkillStagePublication holds the already existing original local lease,
// uses only readonly Journal and the literal selected target, and never opens a
// provider, reads external skill source, settles or starts an operation.
func (s Service) InspectSkillStagePublication(ctx context.Context, workspace, state string, cfg config.Config, id domain.RunID, op domain.OperationID, startedHash string) (out SkillStagePublicationObservation, err error) {
	if workspace == "" || state == "" || !stageEventHash(startedHash) {
		return out, errSkillStageObservation
	}
	owner, e := captureStageResumeOwner(ResumeOptions{Workspace: workspace, StateDir: state, Config: cfg})
	if e != nil || workspace != owner.workspace {
		return out, errSkillStageObservation
	}
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(state, owner.hash), owner.lockInfo)
	if e != nil {
		return out, errSkillStageObservation
	}
	defer func() {
		if lease.Release() != nil {
			out = SkillStagePublicationObservation{}
			err = errSkillStageObservation
		}
	}()
	if !owner.current(workspace, owner.hash, state) {
		return out, errSkillStageObservation
	}
	j, e := openReadOnlyJournalContext(ctx, state, owner.hash)
	if e != nil {
		return out, errSkillStageObservation
	}
	defer func() {
		if j.Close() != nil {
			out = SkillStagePublicationObservation{}
			err = errSkillStageObservation
		}
	}()
	events, e := j.Load(ctx, id)
	if e != nil {
		return out, errSkillStageObservation
	}
	r, selected, e := classifySkillStageHistory(events, id, op, startedHash)
	if e != nil || !selected || s.verifySkillStageOwner(ctx, owner, cfg, state, events, r.projection) != nil {
		return out, errSkillStageObservation
	}
	ws, hash, e := workspaceFor(workspace, cfg)
	if e != nil || hash != owner.hash || !owner.current(ws.Root, hash, state) {
		return out, errSkillStageObservation
	}
	observed := tools.ObserveSkillStageTarget(ctx, ws, r.raw)
	fresh, e := j.Load(ctx, id)
	if e != nil || !reflect.DeepEqual(events, fresh) || !owner.current(ws.Root, hash, state) || ctx.Err() != nil {
		return out, errSkillStageObservation
	}
	return SkillStagePublicationObservation{hash, id, op, startedHash, events[len(events)-1].EventHash, r.path, r.selector.SHA256, r.selector.Bytes, observed, true, "unconfirmed"}, nil
}

// tryReconcileSkillStage is the explicit operator-only record path for the
// opted-in stage. A known ordinary non-stage operation retains the old entry.
func (s Service) tryReconcileSkillStage(ctx context.Context, o ReconcileOptions) (handled bool, out RunResult, err error) {
	if !resourceStagingRequested(o.Config) {
		return false, out, nil
	}
	owner, e := captureStageResumeOwner(ResumeOptions{Workspace: o.Workspace, StateDir: o.StateDir, Config: o.Config})
	if e != nil {
		return true, out, errSkillStageObservation
	}
	out.ID = o.RunID
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(owner.state, owner.hash), owner.lockInfo)
	if errors.Is(e, lock.ErrHeld) {
		return true, out, ErrReconcileBusy
	}
	if e != nil {
		return true, out, errSkillStageObservation
	}
	defer func() {
		if closeErr := lease.Release(); closeErr != nil {
			handled = true
			err = errors.Join(err, closeErr)
		}
	}()
	if !owner.current(owner.workspace, owner.hash, o.StateDir) {
		return true, out, errSkillStageObservation
	}
	j, e := openReadOnlyJournalContext(ctx, o.StateDir, owner.hash)
	if e != nil {
		return true, out, errSkillStageObservation
	}
	events, e := j.Load(ctx, o.RunID)
	if closeErr := j.Close(); closeErr != nil || e != nil {
		return true, out, errSkillStageObservation
	}
	r, selected, e := classifySkillStageHistory(events, o.RunID, o.OperationID, o.ExpectedStartedEventHash)
	if e != nil {
		return true, out, errSkillStageObservation
	}
	if !selected {
		return false, RunResult{}, nil
	}
	if s.verifySkillStageOwner(ctx, owner, o.Config, o.StateDir, events, r.projection) != nil || strings.TrimSpace(o.Note) == "" || strings.TrimSpace(o.Evidence) == "" {
		return true, out, errSkillStageObservation
	}
	ws, hash, e := workspaceFor(o.Workspace, o.Config)
	if e != nil || hash != owner.hash || !owner.current(ws.Root, hash, o.StateDir) {
		return true, out, errSkillStageObservation
	}
	var observed string
	if o.Verdict != "abort_run" {
		observed = tools.ObserveSkillStageTarget(ctx, ws, r.raw)
		switch o.Verdict {
		case "applied_success":
			if observed != "matching_bytes" {
				return true, out, errSkillStageObservation
			}
		case "not_applied":
			if observed != "absent" {
				return true, out, errSkillStageObservation
			}
		case "applied_failure":
			if observed == "unconfirmed" {
				return true, out, errSkillStageObservation
			}
		default:
			return true, out, errSkillStageObservation
		}
	}
	// Never construct a provider or read current whole-workspace bytes. This
	// evidence is the human verdict, not a machine workspace observation.
	turn, op := *r.projection.CurrentTurn, o.OperationID
	decision := struct {
		Verdict  string `json:"verdict"`
		Actor    string `json:"actor"`
		Note     string `json:"note"`
		Evidence string `json:"evidence"`
	}{o.Verdict, "human", o.Note, o.Evidence}
	draft := func(k domain.EventType, v any) domain.EventDraft {
		return domain.EventDraft{RunID: o.RunID, WorkspaceHash: hash, TurnID: &turn, OperationID: &op, Type: k, Payload: contract.MustEncodeRedactedJSON(v)}
	}
	drafts := [3]domain.EventDraft{draft(domain.EventOperationReconciled, decision), draft(domain.EventToolResultAppended, contract.ToolResult{OK: o.Verdict == "applied_success", Code: "reconciled_" + o.Verdict, Preview: o.Note}), draft(domain.EventTurnClosed, domain.TurnClosedPayload{Outcome: "continue"})}
	if o.Verdict == "abort_run" {
		drafts[1] = draft(domain.EventTurnClosed, domain.TurnClosedPayload{Outcome: "failed"})
		drafts[2] = draft(domain.EventRunFailed, struct {
			Error string `json:"error"`
		}{"reconciliation aborted"})
	}
	if !owner.current(ws.Root, hash, o.StateDir) || ctx.Err() != nil {
		return true, out, errSkillStageObservation
	}
	writer, e := openJournal(o.StateDir, hash)
	if e != nil {
		return true, out, errSkillStageObservation
	}
	defer func() {
		if closeErr := writer.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	fresh, e := writer.Load(ctx, o.RunID)
	if e != nil || !reflect.DeepEqual(events, fresh) || !owner.current(ws.Root, hash, o.StateDir) {
		return true, out, errSkillStageObservation
	}
	if o.Verdict != "abort_run" && tools.ObserveSkillStageTarget(ctx, ws, r.raw) != observed {
		return true, out, errSkillStageObservation
	}
	if !owner.current(ws.Root, hash, o.StateDir) || ctx.Err() != nil {
		return true, out, errSkillStageObservation
	}
	last := events[len(events)-1]
	committed, e := writer.AppendExactSkillStageReconciliationHead(ctx, last.Seq, last.EventHash, r.projection.PendingOperation.StartedEventHash, drafts)
	if e != nil {
		return true, out, errSkillStageObservation
	}
	for _, ev := range committed {
		if o.OnEvent != nil {
			o.OnEvent(ev)
		}
	}
	if !owner.current(ws.Root, hash, o.StateDir) {
		return true, out, errSkillStageObservation
	}
	message := "original human decision recorded; explicit resume required"
	if o.Verdict == "abort_run" {
		message = "original human abort recorded; no continuation"
	}
	out, e = projectedRunOutcome(writer, o.StateDir, hash, o.RunID, message, nil)
	return true, out, e
}
