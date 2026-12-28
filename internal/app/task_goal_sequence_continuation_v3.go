// 有界普通目标：原始 2–8 项，一次原许可，仅实际独立前驱验收触发下一首次派发。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"time"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type GoalSequenceContinuationReviewV3 struct {
	Version               int                        `json:"version"`
	ReviewOnly            bool                       `json:"review_only"`
	ScopeDigest           string                     `json:"scope_digest"`
	Original              GoalHandoff                `json:"original"`
	GoalDigest            string                     `json:"goal_digest"`
	First                 GoalSequenceSourceAnchorV2 `json:"first"`
	FirstChildCriterionID string                     `json:"first_child_criterion_id"`
	FirstMaxModelRequests uint64                     `json:"first_max_model_requests"`
	Tail                  []GoalSequenceTailItemV2   `json:"tail"`
	TotalMaxModelRequests uint64                     `json:"total_max_model_requests"`
	Digest                string                     `json:"digest"`
}

type GoalSequenceContinuationObservationV3 struct {
	Status       string                           `json:"status"`
	ReviewDigest string                           `json:"review_digest"`
	GrantDigest  string                           `json:"grant_digest"`
	ExpiresAt    time.Time                        `json:"expires_at"`
	Stages       []GoalSequenceStageObservationV2 `json:"stages"`
}

const goalSequenceMaxV3 = 8

func goalSequenceBudgetV3(first uint64, tail []GoalSequenceTailItemV2, total uint64) bool {
	if first == 0 || total > taskDeliverySelectionMaxJSInteger || first >= total || len(tail) < 1 || len(tail) >= goalSequenceMaxV3 {
		return false
	}
	remaining := total - first
	for _, item := range tail {
		n := item.Admission.MaxModelRequests
		if n == 0 || n > remaining {
			return false
		}
		remaining -= n
	}
	return remaining == 0
}
func (r GoalSequenceContinuationReviewV3) child(index int) string {
	if index == 0 {
		return r.FirstChildCriterionID
	}
	return r.Tail[index-1].ChildCriterionID
}
func (r GoalSequenceContinuationReviewV3) accepted(ctx context.Context, service Service, scope TaskScope, index int, expect GoalSequenceSourceAnchorV2) (goalSequenceAcceptedProofV2, error) {
	if index < 0 || index >= len(r.Original.Sequence.Candidates) {
		return goalSequenceAcceptedProofV2{}, ErrTaskConflict
	}
	return service.goalSequenceAcceptedProof(ctx, scope, r.Original.Sequence.Candidates[index], r.Original.Checkpoint.SequenceDigest, r.child(index), expect)
}
func goalSequenceContinuationDigestV3(r GoalSequenceContinuationReviewV3) (string, error) {
	r.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-sequence-continuation.review.v3", r)
}
func goalSequenceReviewValidV3(r GoalSequenceContinuationReviewV3) bool {
	p, cs := r.Original.Checkpoint, r.Original.Sequence.Candidates
	if len(cs) < 2 || len(cs) > goalSequenceMaxV3 || len(r.Tail) != len(cs)-1 || !p.ReviewOnly || p.GoalTaskID == "" {
		return false
	}
	d, e := goalSequenceContinuationDigestV3(r)
	if e != nil || d != r.Digest || r.Version != 3 || !r.ReviewOnly || !validResidentDigest(r.Digest) || !validResidentDigest(r.ScopeDigest) || !validResidentDigest(r.GoalDigest) ||
		r.Original.Version != goalHandoffVersion || p.SequenceVersion != goalSequenceVersion || p.Total < 2 || p.Total > goalSequenceMaxV3 || p.Total != len(cs) || p.AcceptedPrefix != 0 || p.Status != goalNextBlocked || p.GoalRevision == 0 || len(r.Tail) != len(cs)-1 ||
		p.TaskID != cs[0].TaskID || p.CriterionID != cs[0].CriterionID || cs[0].TaskID == p.GoalTaskID || r.First.TaskID != cs[0].TaskID || !goalSequenceValidSourceAnchorV2(r.First) ||
		cs[0].Plan.TaskRevision > taskDeliverySelectionMaxJSInteger-3 || r.First.ActiveRevision != cs[0].Plan.TaskRevision+2 || !contract.ValidAcceptanceIdentifier(cs[0].CriterionID) ||
		!contract.ValidAcceptanceIdentifier(r.FirstChildCriterionID) || !validResidentDigest(p.SequenceDigest) || !goalSequenceBudgetV3(r.FirstMaxModelRequests, r.Tail, r.TotalMaxModelRequests) {
		return false
	}
	seenTask := map[TaskID]bool{p.GoalTaskID: true, cs[0].TaskID: true}
	seenCriterion := map[string]bool{cs[0].CriterionID: true}
	for i, item := range r.Tail {
		c := cs[i+1]
		if item.Ordinal != i+2 || item.TaskID != c.TaskID || item.CriterionID != c.CriterionID || seenTask[item.TaskID] || seenCriterion[item.CriterionID] ||
			!contract.ValidAcceptanceIdentifier(item.ChildCriterionID) || !contract.ValidAcceptanceIdentifier(item.CriterionID) ||
			item.Admission.TaskID != c.TaskID || item.Admission.Anchor != c.Plan || !validResidentDigest(item.Admission.ConfigFingerprint) ||
			(i > 0 && item.Admission.ConfigFingerprint != r.Tail[0].Admission.ConfigFingerprint) {
			return false
		}
		seenTask[item.TaskID] = true
		seenCriterion[item.CriterionID] = true
	}
	return true
}

// Own the selected slices before any user notification or later guard sample.
// In particular OnWaiting is only a notification, never mutable approval.
func freezeGoalSequenceReviewV3(r GoalSequenceContinuationReviewV3) (GoalSequenceContinuationReviewV3, error) {
	var frozen GoalSequenceContinuationReviewV3
	if !goalSequenceReviewValidV3(r) {
		return frozen, ErrTaskConflict
	}
	body, e := canonicaljson.Marshal(r)
	if e != nil || json.Unmarshal(body, &frozen) != nil || !goalSequenceReviewValidV3(frozen) {
		return GoalSequenceContinuationReviewV3{}, errors.Join(ErrTaskConflict, e)
	}
	return frozen, nil
}
func goalSequenceGrantDecisionV3(r GoalSequenceContinuationReviewV3, d GoalSequenceContinuationDecisionV2) (goalSequenceContinuationGrantRecordV2, error) {
	if d.ReviewDigest != r.Digest || d.AcceptedAt.IsZero() || d.AcceptedAt.Location() != time.UTC || d.ExpiresAt.Location() != time.UTC ||
		!d.ExpiresAt.Equal(d.AcceptedAt.Add(goalContinuationTTL)) || !taskPlannerTextAllowed(d.Reason) || len(d.Reason) > 512 {
		return goalSequenceContinuationGrantRecordV2{}, ErrTaskConflict
	}
	rec := goalSequenceContinuationGrantRecordV2{Version: 3, Decision: d}
	var e error
	rec.GrantDigest, e = canonicaljson.Fingerprint("yifold.goal-sequence-continuation.grant.v3", rec)
	return rec, e
}
func GoalSequenceContinuationGrantDigestV3(r GoalSequenceContinuationReviewV3, d GoalSequenceContinuationDecisionV2) (string, error) {
	if !goalSequenceReviewValidV3(r) {
		return "", ErrTaskConflict
	}
	rec, e := goalSequenceGrantDecisionV3(r, d)
	return rec.GrantDigest, e
}
func goalSequenceGrantNamesV3(r GoalSequenceContinuationReviewV3) (string, string) {
	p := r.Original.Checkpoint
	return goalDeferredNamesForGoalV1(p.GoalTaskID, p.GoalRevision)
}
func goalSequenceClaimNameV3(r GoalSequenceContinuationReviewV3, index int) string {
	p := r.Original.Checkpoint
	return goalContinuationClaimNameForCriterionV1(p.GoalTaskID, p.GoalRevision, r.Original.Sequence.Candidates[index].CriterionID)
}

func (service Service) ReviewGoalSequenceContinuationV3(ctx context.Context, input TaskScope, raw []byte, total uint64) (GoalSequenceContinuationReviewV3, error) {
	var zero GoalSequenceContinuationReviewV3
	if ctx == nil || ctx.Err() != nil || !goalDeferredConfigAllowed(input.Config) {
		return zero, ErrTaskConflict
	}
	scope, _, sd, e := goalContinuationScopeV1(input)
	if e != nil {
		return zero, e
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	scan, e := service.scanGoalHandoff(ctx, scope, raw)
	if e != nil || len(scan.candidates) < 2 || len(scan.candidates) > goalSequenceMaxV3 || scan.preview.Total != len(scan.candidates) || scan.preview.AcceptedPrefix != 0 || scan.preview.Status != goalNextBlocked || scan.preview.TaskID != scan.candidates[0].TaskID {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	a, e := service.goalDeferredSequenceSource(ctx, scope, hash, scan.candidates[0], scan.preview.SequenceDigest, false)
	if e != nil {
		return zero, e
	}
	_, parent, gd, e := service.goalDeferredParent(ctx, scope, scan.preview)
	if e != nil {
		return zero, e
	}
	find := func(id string) (contract.AcceptanceCriterion, bool) {
		for _, c := range parent.Criteria {
			if c.ID == id && c.Required {
				return c, true
			}
		}
		return contract.AcceptanceCriterion{}, false
	}
	original, e := packGoalHandoff(scan)
	if e != nil {
		return zero, e
	}
	r := GoalSequenceContinuationReviewV3{Version: 3, ReviewOnly: true, ScopeDigest: sd, Original: original, GoalDigest: gd, First: goalSequenceFirstAnchorV2(a, a.task.Revision), FirstMaxModelRequests: a.task.WorkflowBinding.MaxModelRequests, TotalMaxModelRequests: total, Tail: make([]GoalSequenceTailItemV2, len(scan.candidates)-1)}
	tailPlans := []GoalSequenceItem{}
	for _, c := range scan.candidates[1:] {
		tailPlans = append(tailPlans, GoalSequenceItem{TaskID: c.TaskID, TaskRevision: c.Plan.TaskRevision, DefinitionRevision: c.Plan.DefinitionRevision})
	}
	matched, e := service.matchGoalPlans(ctx, scope, scan.preview.GoalTaskID, scan.preview.GoalRevision, tailPlans)
	if e != nil || len(matched) != len(tailPlans) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	for i, c := range scan.candidates {
		pc, ok := find(c.CriterionID)
		if !ok {
			return zero, ErrTaskConflict
		}
		t, e := service.GetTask(ctx, scope, c.TaskID)
		if e != nil {
			return zero, e
		}
		child, e := goalDeferredChildCriterion(t, pc)
		if e != nil {
			return zero, e
		}
		if i == 0 {
			r.FirstChildCriterionID = child
			continue
		}
		admission, e := service.CheckSingleTaskPlanAdmission(ctx, scope, c.TaskID, c.Plan)
		if e != nil || matched[i-1].CriterionID != c.CriterionID || admission.MaxModelRequests == 0 || admission.ConfigFingerprint != scope.Config.Fingerprint() {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		r.Tail[i-1] = GoalSequenceTailItemV2{Ordinal: i + 1, TaskID: c.TaskID, CriterionID: c.CriterionID, ChildCriterionID: child, Admission: admission}
	}
	r.Digest, e = goalSequenceContinuationDigestV3(r)
	if e != nil || !goalSequenceReviewValidV3(r) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	_, _, fresh, e := goalContinuationScopeV1(scope)
	if e != nil || fresh != sd {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return r, ctx.Err()
}

type goalSequenceGrantPinV3 struct {
	record   goalSequenceContinuationGrantRecordV2
	file     goalSequenceFilePinV2
	baseInfo os.FileInfo
}

func goalSequenceReadGrantV3(base *os.Root, r GoalSequenceContinuationReviewV3, digest string) (goalSequenceGrantPinV3, error) {
	var zero goalSequenceGrantPinV3
	gn, an := goalSequenceGrantNamesV3(r)
	bi, e := base.Stat(".")
	if e != nil {
		return zero, e
	}
	got, raw, info, e := goalDeferredReceipt[goalSequenceContinuationGrantRecordV2](base, gn)
	if e != nil {
		return zero, e
	}
	want, e := goalSequenceGrantDecisionV3(r, got.Decision)
	if e != nil || len(raw) > goalContinuationReceiptLimit || got != want || got.GrantDigest != digest || !validResidentDigest(digest) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if _, e = base.Lstat(an); !errors.Is(e, os.ErrNotExist) {
		return zero, ErrTaskConflict
	}
	return goalSequenceGrantPinV3{record: got, file: goalSequenceFilePinV2{Name: gn, Raw: raw, Info: info}, baseInfo: bi}, nil
}
func (pin goalSequenceGrantPinV3) verify(base *os.Root, r GoalSequenceContinuationReviewV3) error {
	bi, e := base.Stat(".")
	if e != nil || !os.SameFile(pin.baseInfo, bi) {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = pin.file.verify(base); e != nil {
		return e
	}
	_, an := goalSequenceGrantNamesV3(r)
	if _, e = base.Lstat(an); !errors.Is(e, os.ErrNotExist) {
		return ErrTaskConflict
	}
	return nil
}
func goalSequenceClaimAbsentV3(base *os.Root, r GoalSequenceContinuationReviewV3, index int) error {
	if _, e := base.Lstat(goalSequenceClaimNameV3(r, index)); !errors.Is(e, os.ErrNotExist) {
		return ErrTaskConflict
	}
	return nil
}

func (service Service) GrantGoalSequenceContinuationV3(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, d GoalSequenceContinuationDecisionV2) (GoalSequenceContinuationGrantV2, error) {
	var zero GoalSequenceContinuationGrantV2
	if ctx == nil || ctx.Err() != nil || !goalSequenceReviewValidV3(r) {
		return zero, ErrTaskConflict
	}
	var e error
	r, e = freezeGoalSequenceReviewV3(r)
	if e != nil {
		return zero, e
	}
	rec, e := goalSequenceGrantDecisionV3(r, d)
	if e != nil || !goalDeferredFresh(d) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	scope, control, sd, e := goalContinuationScopeV1(input)
	if e != nil || sd != r.ScopeDigest {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	lease, e := acquireWorkspaceLock(scope.StateDir, hash)
	if e != nil {
		return zero, e
	}
	defer lease.Release()
	if e = rejectResidentMiniMaxControlV1(scope.StateDir); e != nil {
		return zero, e
	}
	raw, e := canonicaljson.Marshal(r.Original)
	if e != nil {
		return zero, e
	}
	current, e := service.ReviewGoalSequenceContinuationV3(ctx, scope, raw, r.TotalMaxModelRequests)
	if e != nil || !reflect.DeepEqual(current, r) || !goalDeferredFresh(d) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(true)
	if e != nil {
		return zero, e
	}
	defer base.Close()
	bi, e := base.Stat(".")
	if e != nil {
		return zero, e
	}
	state, e := os.Open(scope.StateDir)
	if e != nil {
		return zero, e
	}
	info, se := state.Stat()
	if se != nil || !os.SameFile(info, hostctrl.StateIdentity(control)) {
		_ = state.Close()
		return zero, errors.Join(ErrTaskConflict, se)
	}
	if e = errors.Join(state.Sync(), state.Close()); e != nil {
		return zero, e
	}
	gn, an := goalSequenceGrantNamesV3(r)
	names := []string{gn, an}
	for i := 1; i <= len(r.Tail); i++ {
		names = append(names, goalSequenceClaimNameV3(r, i))
	}
	for _, name := range names {
		if _, e = base.Lstat(name); !errors.Is(e, os.ErrNotExist) {
			return zero, ErrTaskConflict
		}
	}
	body, e := canonicaljson.Marshal(rec)
	if e != nil || len(body) > goalContinuationReceiptLimit {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	_, _, fresh, e := goalContinuationScopeV1(scope)
	if e != nil || fresh != sd || !goalDeferredFresh(d) || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	if e = writeResidentReceipt(base, gn, body); e != nil {
		return zero, e
	}
	pin, e := goalSequenceReadGrantV3(base, r, rec.GrantDigest)
	if e != nil || !bytes.Equal(pin.file.Raw, body) || !os.SameFile(pin.baseInfo, bi) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	again, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer again.Close()
	if e = pin.verify(again, r); e != nil {
		return zero, e
	}
	_, _, fresh, e = goalContinuationScopeV1(scope)
	if e != nil || fresh != sd || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	return GoalSequenceContinuationGrantV2{Version: 3, ReviewDigest: r.Digest, GrantDigest: rec.GrantDigest, AcceptedAt: d.AcceptedAt, ExpiresAt: d.ExpiresAt}, nil
}

// Each immutable claim carries only the newly accepted predecessor and the
// prior claim digest. Full historical proofs are re-read, not duplicated in
// every bounded receipt or interpreted as dispatch attribution.
type goalSequenceStageClaimV3 struct {
	Version             int                                `json:"version"`
	GrantDigest         string                             `json:"grant_digest"`
	ReviewDigest        string                             `json:"review_digest"`
	Ordinal             int                                `json:"ordinal"`
	TaskID              TaskID                             `json:"task_id"`
	CriterionID         string                             `json:"criterion_id"`
	Decision            GoalSequenceContinuationDecisionV2 `json:"decision"`
	PreviousStageDigest string                             `json:"previous_stage_digest"`
	Predecessor         goalSequenceAcceptedProofV2        `json:"predecessor"`
	StageDigest         string                             `json:"stage_digest"`
}
type goalSequenceStagePinV3 struct {
	file  goalSequenceFilePinV2
	claim goalSequenceStageClaimV3
}

func goalSequenceStageDigestV3(claim goalSequenceStageClaimV3) (string, error) {
	claim.StageDigest = ""
	return canonicaljson.Fingerprint("yifold.goal-sequence-continuation.stage.v3", claim)
}
func goalSequenceStageClaimValidV3(r GoalSequenceContinuationReviewV3, pin goalSequenceGrantPinV3, index int, previous string, c goalSequenceStageClaimV3) bool {
	if index < 1 || index > len(r.Tail) || (index == 1 && previous != "") || (index > 1 && !validResidentDigest(previous)) {
		return false
	}
	d, e := goalSequenceStageDigestV3(c)
	item := r.Tail[index-1]
	if e != nil || c.Version != 3 || c.StageDigest != d || !validResidentDigest(d) || c.GrantDigest != pin.record.GrantDigest || c.ReviewDigest != r.Digest ||
		c.Decision != pin.record.Decision || c.Ordinal != index+1 || c.TaskID != item.TaskID || c.CriterionID != item.CriterionID || c.PreviousStageDigest != previous {
		return false
	}
	p := c.Predecessor
	original := r.Original.Sequence.Candidates[index-1]
	if !goalSequenceValidSourceAnchorV2(p.Source) || p.Source.TaskID != original.TaskID || original.Plan.TaskRevision > taskDeliverySelectionMaxJSInteger-3 ||
		p.Source.ActiveRevision != original.Plan.TaskRevision+2 || p.ChildCriterionID != r.child(index-1) || !validResidentDigest(p.TaskDigest) ||
		p.WorkflowSequence == 0 || !validResidentDigest("sha256:"+p.WorkflowHead) || p.Runs[0].RunID != p.Source.WorkerRunID || (index == 1 && p.Source != r.First) {
		return false
	}
	seen := map[domain.RunID]bool{}
	for _, a := range p.Runs {
		if a.RunID == "" || seen[a.RunID] || a.Sequence == 0 || !validResidentDigest("sha256:"+a.EventHash) {
			return false
		}
		seen[a.RunID] = true
	}
	return true
}

// The prior chain is strictly contiguous, and all observed file identities
// remain pinned. The prefix is the original independently accepted facts.
func goalSequencePriorPinsV3(base *os.Root, r GoalSequenceContinuationReviewV3, pin goalSequenceGrantPinV3, prior []goalSequenceStagePinV3, prefix []goalSequenceAcceptedProofV2) error {
	if len(prior) != len(prefix) || len(prior) > len(r.Tail) {
		return ErrTaskConflict
	}
	if e := pin.verify(base, r); e != nil {
		return e
	}
	previous := ""
	for i, p := range prior {
		if p.file.Name != goalSequenceClaimNameV3(r, i+1) || !goalSequenceStageClaimValidV3(r, pin, i+1, previous, p.claim) || !reflect.DeepEqual(prefix[i], p.claim.Predecessor) {
			return ErrTaskConflict
		}
		if e := p.file.verify(base); e != nil {
			return e
		}
		previous = p.claim.StageDigest
	}
	return nil
}
func goalSequencePreviousV3(prior []goalSequenceStagePinV3) string {
	if len(prior) == 0 {
		return ""
	}
	return prior[len(prior)-1].claim.StageDigest
}

type goalSequenceStageProofV3 struct {
	review     GoalSequenceContinuationReviewV3
	grant      goalSequenceGrantPinV3
	prior      []goalSequenceStagePinV3
	prefix     []goalSequenceAcceptedProofV2
	claim      goalSequenceStageClaimV3
	configPath *string
	current    *goalSequenceFilePinV2 // nil only before the original no-replace reservation
	watch      *goalWatchWitnessV1
}

func (p *goalSequenceStageProofV3) verifyPrior(ctx context.Context, service Service, scope TaskScope) error {
	if p == nil || ctx.Err() != nil || !goalDeferredFresh(p.grant.record.Decision) {
		return ErrTaskConflict
	}
	r := p.review
	index := p.claim.Ordinal - 1
	if index < 1 || index > len(r.Tail) || len(p.prefix) != index || len(p.prior) != index-1 ||
		!goalSequenceStageClaimValidV3(r, p.grant, index, goalSequencePreviousV3(p.prior), p.claim) ||
		!reflect.DeepEqual(p.prefix[index-1], p.claim.Predecessor) || !p.watch.takeoverAcceptsV1(p.prefix[0]) {
		return ErrTaskConflict
	}
	_, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != r.ScopeDigest || scope.Config.Fingerprint() != r.Tail[0].Admission.ConfigFingerprint {
		return errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return e
	}
	defer base.Close()
	if e = goalWatchModeAllowedV1(base, scope, r, p.grant, p.watch); e != nil {
		return e
	}
	if e = goalSequencePriorPinsV3(base, r, p.grant, p.prior, p.prefix[:index-1]); e != nil {
		return e
	}
	if p.current != nil {
		if p.current.Name != goalSequenceClaimNameV3(r, index) {
			return ErrTaskConflict
		}
		if e = p.current.verify(base); e != nil {
			return e
		}
	}
	// Every future still-unstarted plan is part of the same exact permission.
	for j := index + 1; j <= len(r.Tail); j++ {
		if e = goalSequenceClaimAbsentV3(base, r, j); e != nil {
			return e
		}
		item := r.Tail[j-1]
		ad, e := service.CheckSingleTaskPlanAdmission(ctx, scope, item.TaskID, item.Admission.Anchor)
		if e != nil || !reflect.DeepEqual(ad, item.Admission) {
			return errors.Join(ErrTaskConflict, e)
		}
	}
	_, _, gd, e := service.goalDeferredParent(ctx, scope, r.Original.Checkpoint)
	if e != nil || gd != r.GoalDigest {
		return errors.Join(ErrTaskConflict, e)
	}
	seen := map[domain.RunID]bool{}
	for i, expected := range p.prefix {
		actual, e := r.accepted(ctx, service, scope, i, expected.Source)
		if e != nil || !reflect.DeepEqual(actual, expected) {
			return errors.Join(ErrTaskUnverified, e)
		}
		for _, run := range actual.Runs {
			if seen[run.RunID] {
				return ErrTaskConflict
			}
			seen[run.RunID] = true
		}
		if i == len(p.prefix)-1 {
			v, e := service.GetTask(ctx, scope, expected.Source.TaskID)
			if e != nil || v.Workflow == nil {
				return errors.Join(ErrTaskUnverified, e)
			}
			if e = requireCurrentWorkflowVerification(scope.Workspace, scope.Config, v.Workflow.Verification); e != nil {
				return e
			}
		}
	}
	if e = goalDeferredWaitConfigV1(scope, p.configPath, r.Tail[index-1].Admission.ConfigFingerprint); e != nil {
		return e
	}
	if e = goalWatchModeAllowedV1(base, scope, r, p.grant, p.watch); e != nil {
		return e
	}
	if e = goalSequencePriorPinsV3(base, r, p.grant, p.prior, p.prefix[:index-1]); e != nil {
		return e
	}
	if p.current != nil {
		if p.current.Name != goalSequenceClaimNameV3(r, index) {
			return ErrTaskConflict
		}
		if e = p.current.verify(base); e != nil {
			return e
		}
	}
	if !goalDeferredFresh(p.grant.record.Decision) {
		return ErrTaskConflict
	}
	return ctx.Err()
}

// Reserve the single shared criterion slot under the original workspace lease,
// then reuse the existing private guarded Prepare/Attach/first Worker path.
func (service Service) startGoalSequenceStageV3(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV3, pin goalSequenceGrantPinV3, index int, prefix []goalSequenceAcceptedProofV2, prior []goalSequenceStagePinV3, opt GoalSequenceContinuationWatchOptionsV2, watch *goalWatchWitnessV1) (TaskView, goalSequenceStagePinV3, error) {
	var zero goalSequenceStagePinV3
	if index < 1 || index > len(r.Tail) || len(prefix) != index || len(prior) != index-1 || !goalDeferredFresh(pin.record.Decision) {
		return TaskView{}, zero, ErrTaskConflict
	}
	item := r.Tail[index-1]
	_, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != r.ScopeDigest {
		return TaskView{}, zero, errors.Join(ErrTaskConflict, e)
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return TaskView{}, zero, e
	}
	lease, e := acquireWorkspaceLock(scope.StateDir, hash)
	if e != nil {
		return TaskView{}, zero, e
	}
	var guard *goalContinuationGuardV1
	var current GoalHandoff
	var stagePin goalSequenceStagePinV3
	reserveErr := func() error {
		defer lease.Release()
		if e := rejectResidentMiniMaxControlV1(scope.StateDir); e != nil {
			return e
		}
		claim := goalSequenceStageClaimV3{Version: 3, GrantDigest: pin.record.GrantDigest, ReviewDigest: r.Digest, Ordinal: index + 1, TaskID: item.TaskID, CriterionID: item.CriterionID, Decision: pin.record.Decision, PreviousStageDigest: goalSequencePreviousV3(prior), Predecessor: prefix[index-1]}
		claim.StageDigest, e = goalSequenceStageDigestV3(claim)
		if e != nil {
			return e
		}
		p := &goalSequenceStageProofV3{review: r, grant: pin, prior: append([]goalSequenceStagePinV3(nil), prior...), prefix: append([]goalSequenceAcceptedProofV2(nil), prefix...), claim: claim, configPath: opt.ReloadConfigPath, watch: watch}
		if e = p.verifyPrior(ctx, service, scope); e != nil {
			return e
		}
		original, e := canonicaljson.Marshal(r.Original)
		if e != nil {
			return e
		}
		scan, e := service.scanGoalHandoff(ctx, scope, original)
		if e != nil || scan.preview.Status != goalNextReview || scan.preview.AcceptedPrefix != index || scan.preview.Total != len(r.Original.Sequence.Candidates) ||
			scan.preview.SequenceDigest != r.Original.Checkpoint.SequenceDigest || scan.preview.TaskID != item.TaskID || scan.preview.CriterionID != item.CriterionID || scan.admission == nil || !reflect.DeepEqual(*scan.admission, item.Admission) {
			return errors.Join(ErrTaskConflict, e)
		}
		current, e = packGoalHandoff(scan)
		if e != nil {
			return e
		}
		body, e := canonicaljson.Marshal(claim)
		if e != nil || len(body) > goalContinuationReceiptLimit {
			return errors.Join(ErrTaskConflict, e)
		}
		selector := GoalContinuationReviewV1{Version: 3, ScopeDigest: sd, Next: current, Admission: item.Admission, Digest: claim.StageDigest}
		decision := GoalContinuationDecisionV1{ReviewDigest: claim.StageDigest, AcceptedAt: pin.record.Decision.AcceptedAt, Reason: pin.record.Decision.Reason}
		guard, e = pinGoalContinuationGuardV1(control, selector, decision, body)
		if e != nil {
			return e
		}
		guard.sequenceV3 = p
		base, e := control.OpenRuntimeHostControlBase(false)
		if e != nil {
			return e
		}
		defer base.Close()
		if e = goalWatchModeAllowedV1(base, scope, r, pin, watch); e != nil {
			return e
		}
		if e = goalSequencePriorPinsV3(base, r, pin, prior, prefix[:index-1]); e != nil {
			return e
		}
		for j := index; j <= len(r.Tail); j++ {
			if e = goalSequenceClaimAbsentV3(base, r, j); e != nil {
				return e
			}
		}
		if !goalDeferredFresh(pin.record.Decision) || ctx.Err() != nil {
			return errors.Join(ErrTaskConflict, ctx.Err())
		}
		name := goalSequenceClaimNameV3(r, index)
		if e = writeResidentReceipt(base, name, body); e != nil {
			return e
		}
		if e = guard.pinClaim(base); e != nil {
			return e
		}
		stagePin = goalSequenceStagePinV3{file: goalSequenceFilePinV2{Name: name, Raw: body, Info: guard.claimInfo}, claim: claim}
		p.current = &stagePin.file
		if e = stagePin.file.verify(base); e != nil {
			return e
		}
		return guard.verify(ctx, service, scope)
	}()
	if guard != nil {
		defer guard.close()
	}
	if reserveErr != nil {
		return TaskView{}, stagePin, reserveErr
	}
	raw, e := canonicaljson.Marshal(current)
	if e != nil {
		return TaskView{}, stagePin, e
	}
	prepared, e := service.prepareGoalNextTask(ctx, scope, raw, GoalNextPreparation{TaskID: item.TaskID, SequenceDigest: current.Checkpoint.SequenceDigest, PlanDigest: item.Admission.Anchor.Digest, ConfigFingerprint: item.Admission.ConfigFingerprint}, guard)
	if e != nil {
		return prepared, stagePin, e
	}
	loc, e := service.LocatePreparedGoalNext(ctx, scope, raw)
	if e != nil || loc.AttachedBeforeDispatch || loc.TaskID != item.TaskID || loc.TaskRevision != prepared.Revision || loc.SequenceDigest != current.Checkpoint.SequenceDigest || loc.Plan != item.Admission.Anchor || loc.ConfigFingerprint != item.Admission.ConfigFingerprint {
		return prepared, stagePin, errors.Join(ErrTaskConflict, e)
	}
	if e = guard.verify(ctx, service, scope); e != nil {
		return prepared, stagePin, e
	}
	v, e := service.StartGoalNextTaskWorkflow(ctx, scope, item.TaskID, PreparedTaskFirstStartOptions{Revision: loc.TaskRevision, WorkflowID: workflow.ID(loc.WorkflowID), DefinitionRevision: loc.Plan.DefinitionRevision, OnEvent: opt.OnEvent, continuationGuard: guard}, raw, loc.SequenceDigest)
	return v, stagePin, e
}

func (service Service) goalSequenceWaitSampleV3(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV3, pin goalSequenceGrantPinV3, index int, source GoalSequenceSourceAnchorV2, prefix []goalSequenceAcceptedProofV2, prior []goalSequenceStagePinV3, watch *goalWatchWitnessV1) (bool, error) {
	if index < 1 || index > len(r.Tail) || len(prefix) != index-1 || source.TaskID != r.Original.Sequence.Candidates[index-1].TaskID || len(prior) != index-1 {
		return false, ErrTaskConflict
	}
	if !goalDeferredFresh(pin.record.Decision) || ctx.Err() != nil {
		return false, errors.Join(ErrTaskConflict, ctx.Err())
	}
	_, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != r.ScopeDigest {
		return false, errors.Join(ErrTaskConflict, e)
	}
	check := func() error {
		base, e := control.OpenRuntimeHostControlBase(false)
		if e != nil {
			return e
		}
		defer base.Close()
		if e = goalWatchModeAllowedV1(base, scope, r, pin, watch); e != nil {
			return e
		}
		if e = goalSequencePriorPinsV3(base, r, pin, prior, prefix); e != nil {
			return e
		}
		for j := index; j <= len(r.Tail); j++ {
			if e = goalSequenceClaimAbsentV3(base, r, j); e != nil {
				return e
			}
		}
		return nil
	}
	if e = check(); e != nil {
		return false, e
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return false, e
	}
	store, e := tasksqlite.Open(ctx, scope.databasePath(hash), true)
	if e != nil {
		return false, e
	}
	defer store.Close()
	parent, pa, e := store.Read(ctx, r.Original.Checkpoint.GoalTaskID)
	if e != nil || len(pa) != 0 || parent.WorkspaceHash != hash {
		return false, errors.Join(ErrTaskConflict, e)
	}
	gd, e := canonicaljson.Fingerprint("yifold.goal-continuation.goal.v1", parent)
	if e != nil || gd != r.GoalDigest {
		return false, errors.Join(ErrTaskConflict, e)
	}
	ready := false
	for i, c := range r.Original.Sequence.Candidates {
		t, as, e := store.Read(ctx, c.TaskID)
		if e != nil || len(as) != 0 || t.WorkspaceHash != hash {
			return false, errors.Join(ErrTaskConflict, e)
		}
		switch {
		case i < index-1:
			td, e := canonicaljson.Fingerprint("yifold.goal-sequence-continuation.accepted-task.v2", t)
			if e != nil || td != prefix[i].TaskDigest {
				return false, errors.Join(ErrTaskConflict, e)
			}
		case i == index-1:
			if t.WorkflowBinding == nil || !t.WorkflowBinding.Attached || t.WorkflowBinding.WorkflowID != string(source.WorkflowID) {
				return false, ErrTaskConflict
			}
			bd, e := canonicaljson.Fingerprint("yifold.goal-deferred-continuation.source-binding.v1", *t.WorkflowBinding)
			if e != nil || bd != source.BindingDigest {
				return false, errors.Join(ErrTaskConflict, e)
			}
			if t.State == task.Completed && t.Revision == source.ActiveRevision+1 && t.Completion != nil {
				ready = true
			} else if t.State != task.Active || t.Revision != source.ActiveRevision || t.Completion != nil {
				return false, ErrTaskConflict
			}
		default:
			if t.State != task.Active || t.Revision != c.Plan.TaskRevision || t.WorkflowBinding != nil || t.Completion != nil {
				return false, ErrTaskConflict
			}
		}
	}
	_, _, fresh, e := goalContinuationScopeV1(scope)
	if e != nil || fresh != sd {
		return false, errors.Join(ErrTaskConflict, e)
	}
	if e = check(); e != nil {
		return false, e
	}
	return ready, ctx.Err()
}

func (service Service) WatchGoalSequenceContinuationV3(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, digest string, opt GoalSequenceContinuationWatchOptionsV2) (TaskView, error) {
	return service.watchGoalSequenceContinuationV3(ctx, input, r, digest, opt, nil)
}

func (service Service) watchGoalSequenceContinuationV3(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, digest string, opt GoalSequenceContinuationWatchOptionsV2, watch *goalWatchWitnessV1) (TaskView, error) {
	if ctx == nil || !goalSequenceReviewValidV3(r) || !goalDeferredConfigAllowed(input.Config) {
		return TaskView{}, ErrTaskConflict
	}
	if ctx.Err() != nil {
		return TaskView{}, ctx.Err()
	}
	var e error
	r, e = freezeGoalSequenceReviewV3(r)
	if e != nil {
		return TaskView{}, e
	}
	if opt.ReloadConfigPath != nil {
		chosen := *opt.ReloadConfigPath
		opt.ReloadConfigPath = &chosen
	}
	scope, control, sd, e := goalContinuationScopeV1(input)
	if e != nil || sd != r.ScopeDigest || scope.Config.Fingerprint() != r.Tail[0].Admission.ConfigFingerprint {
		return TaskView{}, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return TaskView{}, e
	}
	pin, e := goalSequenceReadGrantV3(base, r, digest)
	if e == nil {
		e = goalWatchModeAllowedV1(base, scope, r, pin, watch)
	}
	for i := 1; e == nil && i <= len(r.Tail); i++ {
		e = goalSequenceClaimAbsentV3(base, r, i)
	}
	e = errors.Join(e, base.Close())
	if e != nil {
		return TaskView{}, e
	}
	remaining, e := goalDeferredWaitRemainingV1(pin.record.Decision, time.Now())
	if e != nil {
		return TaskView{}, e
	}
	waitCtx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	stop := func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		return ErrTaskConflict
	}
	source := r.First
	var prefix []goalSequenceAcceptedProofV2
	var prior []goalSequenceStagePinV3
	for index := 1; index <= len(r.Tail); index++ {
		notified := false
		for {
			if waitCtx.Err() != nil {
				return TaskView{}, stop()
			}
			ready, e := service.goalSequenceWaitSampleV3(waitCtx, scope, r, pin, index, source, prefix, prior, watch)
			if waitCtx.Err() != nil {
				return TaskView{}, stop()
			}
			if e != nil {
				return TaskView{}, e
			}
			if ready {
				break
			}
			if !notified {
				notified = true
				if opt.OnWaiting != nil {
					opt.OnWaiting(source.TaskID)
				}
			}
			timer := time.NewTimer(goalDeferredWaitPollV1)
			select {
			case <-waitCtx.Done():
				timer.Stop()
				return TaskView{}, stop()
			case <-timer.C:
			}
		}
		proof, e := r.accepted(waitCtx, service, scope, index-1, source)
		if e != nil {
			return TaskView{}, e
		}
		prefix = append(prefix, proof)
		if e = goalDeferredWaitConfigV1(scope, opt.ReloadConfigPath, r.Tail[index-1].Admission.ConfigFingerprint); e != nil {
			return TaskView{}, e
		}
		if waitCtx.Err() != nil || !goalDeferredFresh(pin.record.Decision) {
			return TaskView{}, stop()
		}
		v, claim, startErr := service.startGoalSequenceStageV3(ctx, scope, r, pin, index, prefix, prior, opt, watch)
		// Only exact actual response plus cold confirmation leads to continued watch.
		confirmed, e := service.goalSequenceConfirmedAsk(ctx, scope, r.Original.Sequence.Candidates[index], r.Original.Checkpoint.SequenceDigest, v, startErr)
		if e != nil {
			return TaskView{}, e
		}
		if index == len(r.Tail) {
			return v, startErr
		}
		if claim.file.Info == nil {
			return TaskView{}, ErrTaskConflict
		}
		prior = append(prior, claim)
		source = confirmed
	}
	return TaskView{}, ErrTaskConflict
}

// Read the original immutable chain. A claim is an attempt reservation, never
// proof the model was dispatched or the target accepted; no recovery authority.
func (service Service) ReadGoalSequenceContinuationV3(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, digest string) (GoalSequenceContinuationObservationV3, error) {
	var zero GoalSequenceContinuationObservationV3
	if ctx == nil || ctx.Err() != nil || !goalSequenceReviewValidV3(r) {
		return zero, ErrTaskConflict
	}
	var e error
	r, e = freezeGoalSequenceReviewV3(r)
	if e != nil {
		return zero, e
	}
	scope, control, sd, e := goalContinuationScopeV1(input)
	if e != nil || sd != r.ScopeDigest || scope.Config.Fingerprint() != r.Tail[0].Admission.ConfigFingerprint {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer base.Close()
	pin, e := goalSequenceReadGrantV3(base, r, digest)
	if e != nil {
		return zero, e
	}
	result := GoalSequenceContinuationObservationV3{Status: "grant_recorded", ReviewDigest: r.Digest, GrantDigest: digest, ExpiresAt: pin.record.Decision.ExpiresAt, Stages: make([]GoalSequenceStageObservationV2, len(r.Tail))}
	pins := make([]*goalSequenceFilePinV2, len(r.Tail))
	previous := ""
	broken := false
	for i, item := range r.Tail {
		row := GoalSequenceStageObservationV2{Ordinal: i + 2, TaskID: item.TaskID, CriterionID: item.CriterionID, Status: "not_claimed_at_read"}
		name := goalSequenceClaimNameV3(r, i+1)
		got, body, info, e := goalDeferredReceipt[goalSequenceStageClaimV3](base, name)
		switch {
		case e == nil:
			if broken || len(body) > goalContinuationReceiptLimit || !goalSequenceStageClaimValidV3(r, pin, i+1, previous, got) {
				row.Status = "unconfirmed"
				result.Status = "unconfirmed"
				broken = true
			} else {
				row.Status = "original_claim_recorded"
				row.StageDigest = got.StageDigest
				previous = got.StageDigest
				pins[i] = &goalSequenceFilePinV2{Name: name, Raw: body, Info: info}
				if result.Status != "unconfirmed" {
					result.Status = "claims_recorded"
				}
			}
		case errors.Is(e, os.ErrNotExist):
			broken = true
		default:
			row.Status = "unconfirmed"
			result.Status = "unconfirmed"
			broken = true
		}
		result.Stages[i] = row
	}
	again, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer again.Close()
	if e = pin.verify(again, r); e != nil {
		return zero, e
	}
	for i, claim := range pins {
		if claim != nil {
			if e = claim.verify(again); e != nil {
				return zero, e
			}
		} else if result.Stages[i].Status == "not_claimed_at_read" {
			if e = goalSequenceClaimAbsentV3(again, r, i+1); e != nil {
				return zero, e
			}
		}
	}
	_, _, fresh, e := goalContinuationScopeV1(scope)
	if e != nil || fresh != sd || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	return result, nil
}

// Reuse authoritative original completed Task/Workflow/Run observations for
// the selected ordinary candidate; legacy V2 source and accepted-task digest
// domain remain byte-for-byte unchanged.
func (service Service) goalSequenceAcceptedProof(ctx context.Context, scope TaskScope, c goalNextCandidate, sequence, child string, expect GoalSequenceSourceAnchorV2) (goalSequenceAcceptedProofV2, error) {
	var zero goalSequenceAcceptedProofV2
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	f, e := service.goalDeferredSequenceSource(ctx, scope, hash, c, sequence, true)
	if e != nil || goalSequenceFirstAnchorV2(f, expect.ActiveRevision) != expect || f.task.Revision != expect.ActiveRevision+1 {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	evidence, e := taskWorkflowCompletion(f.task, scope.StateDir)
	w := f.task.Workflow
	if e != nil || evidence == nil || !reflect.DeepEqual(evidence, f.task.Completion) || w.Verification == nil ||
		w.Verification.WorkerRunID != expect.WorkerRunID || w.Verification.ProgramRunID == "" || w.Verification.ReviewRunID != evidence.RunID ||
		w.Verification.ProgramRunID == expect.WorkerRunID || w.Verification.ReviewRunID == expect.WorkerRunID || w.Verification.ProgramRunID == w.Verification.ReviewRunID {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	accepted, _, e := service.ReadAcceptedTaskCriterion(ctx, scope, f.task.ID, f.task.Revision, child)
	if e != nil || accepted.ReviewRunID != string(evidence.RunID) {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	snapshot, history, e := loadTaskWorkflowHistory(ctx, scope.StateDir, hash, f.task.Task)
	if e != nil || len(history) == 0 || snapshot.LastSeq != w.Sequence {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	td, e := canonicaljson.Fingerprint("yifold.goal-sequence-continuation.accepted-task.v2", f.task.Task)
	if e != nil {
		return zero, e
	}
	result := goalSequenceAcceptedProofV2{Source: expect, ChildCriterionID: child, TaskDigest: td, WorkflowSequence: snapshot.LastSeq, WorkflowHead: history[len(history)-1].EventHash}
	journal, e := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if e != nil {
		return zero, e
	}
	defer journal.Close()
	refs := [3]domain.RunID{w.Verification.WorkerRunID, w.Verification.ProgramRunID, w.Verification.ReviewRunID}
	kinds := [3]string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview}
	for i, id := range []string{taskWorkerStepID, taskProgramStepID, taskReviewStepID} {
		attempts := snapshot.Attempts[id]
		if len(attempts) != 1 || attempts[0].State != workflow.StepSucceeded || attempts[0].Terminal == nil || attempts[0].RunID != refs[i] {
			return zero, ErrTaskUnverified
		}
		a := attempts[0]
		run, events, e := readWorkflowAttempt(ctx, journal, hash, workflowAttemptSession(snapshot.SessionID, kinds[i]), a)
		if e != nil || len(events) == 0 || run.State != domain.RunCompleted || run.LastSeq != a.Terminal.Sequence || events[len(events)-1].EventHash != a.Terminal.EventHash {
			return zero, errors.Join(ErrTaskUnverified, e)
		}
		result.Runs[i] = goalSequenceRunAnchorV2{RunID: run.ID, Sequence: run.LastSeq, EventHash: a.Terminal.EventHash}
	}
	return result, ctx.Err()
}

func (service Service) goalSequenceConfirmedAsk(ctx context.Context, scope TaskScope, candidate goalNextCandidate, sequence string, v TaskView, startErr error) (GoalSequenceSourceAnchorV2, error) {
	var zero GoalSequenceSourceAnchorV2
	var waiting *ports.WaitingApprovalError
	if !errors.As(startErr, &waiting) || waiting == nil || v.Workflow == nil || v.Workflow.PendingApproval == nil {
		return zero, errors.Join(ErrTaskConflict, startErr)
	}
	cold, e := service.GetTask(ctx, scope, candidate.TaskID)
	if e != nil || !reflect.DeepEqual(cold, v) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	f, e := service.goalDeferredSequenceSource(ctx, scope, hash, candidate, sequence, false)
	if e != nil || !reflect.DeepEqual(f.task, cold) || waiting.RunID != f.worker || waiting.OperationID != cold.Workflow.PendingApproval.OperationID || waiting.Fingerprint != cold.Workflow.PendingApproval.Fingerprint ||
		waiting.RunID != cold.Workflow.PendingApproval.RunID || waiting.OperationID == "" || waiting.Fingerprint == "" {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return goalSequenceFirstAnchorV2(f, cold.Revision), nil
}
