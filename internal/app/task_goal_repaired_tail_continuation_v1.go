// 原 V3 授权已过期后，新的独立有限尾部许可。旧领取永不转移、续期或重派。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// GoalRepairedTailGrantV1 记录另一次明确决定及实际尾部准入；不是执行结果。
type GoalRepairedTailGrantV1 struct {
	Version              int                                `json:"version"`
	OriginalReviewDigest string                             `json:"original_review_digest"`
	OriginalGrantDigest  string                             `json:"original_grant_digest"`
	RepairDigest         string                             `json:"repair_digest"`
	SequenceDigest       string                             `json:"sequence_digest"`
	ScopeDigest          string                             `json:"scope_digest"`
	AcceptedPrefix       int                                `json:"accepted_prefix"`
	TailMaxModelRequests uint64                             `json:"tail_max_model_requests"`
	Admissions           []ReviewedTaskExecutionAdmission   `json:"admissions"`
	Decision             GoalSequenceContinuationDecisionV2 `json:"decision"`
	GrantDigest          string                             `json:"grant_digest"`
}

// GoalRepairedTailObservationV1 只读新授权及其领取记录，不能证明派发、验收或存活。
type GoalRepairedTailObservationV1 struct {
	Status              string                           `json:"status"`
	OriginalGrantDigest string                           `json:"original_grant_digest"`
	RepairDigest        string                           `json:"repair_digest"`
	GrantDigest         string                           `json:"grant_digest"`
	ExpiresAt           time.Time                        `json:"expires_at"`
	AcceptedPrefix      int                              `json:"accepted_prefix"`
	Stages              []GoalSequenceStageObservationV2 `json:"stages"`
}

type goalRepairedTailSelectionV1 struct {
	original GoalSequenceContinuationReviewV3
	repair   GoalBoundedSequencePlanRepairReviewV1
	max      uint64
	caps     []uint64
}

// Preserve the entire original list, including old accepted anchors. The
// only changed rows are the already reviewed B97 saved-plan revisions/caps.
func goalRepairedTailSelectionFromV1(r GoalSequenceContinuationReviewV3, repair GoalBoundedSequencePlanRepairReviewV1, oldDigest string) (goalRepairedTailSelectionV1, error) {
	var zero goalRepairedTailSelectionV1
	r, e := freezeGoalSequenceReviewV3(r)
	if e != nil {
		return zero, e
	}
	raw, e := canonicaljson.Marshal(repair)
	if e != nil {
		return zero, e
	}
	var f GoalBoundedSequencePlanRepairReviewV1
	if e = json.Unmarshal(raw, &f); e != nil {
		return zero, e
	}
	repair = f
	unsigned := repair
	unsigned.Digest = ""
	d, e := canonicaljson.Fingerprint("yifold.goal-bounded-sequence-plan-repair.review.v1", unsigned)
	n, k := len(r.Original.Sequence.Candidates), len(repair.AcceptedPrefixProof)
	h, p := repair.Handoff, r.Original.Checkpoint
	if e != nil || !validResidentDigest(d) || d != repair.Digest || repair.Version != 1 || !repair.ReviewOnly || !repair.OriginalGrantExpiredAtReview || repair.OriginalReviewDigest != r.Digest || repair.OriginalGrantDigest != oldDigest || !validResidentDigest(oldDigest) || repair.OriginalExpiresAt.IsZero() || repair.OriginalSequenceDigest != p.SequenceDigest || repair.OriginalTotalMaxModelRequests != r.TotalMaxModelRequests || k < 1 || k >= n || len(repair.OriginalStageClaimDigests) != k-1 || len(repair.Changes) == 0 || len(h.Sequence.Candidates) != n || h.Version != r.Original.Version || h.Checkpoint.GoalTaskID != p.GoalTaskID || h.Checkpoint.GoalRevision != p.GoalRevision || h.Checkpoint.Total != n || h.Checkpoint.AcceptedPrefix != k || h.Checkpoint.Status != goalNextReview || !h.Checkpoint.ReviewOnly || h.Checkpoint.SequenceDigest == p.SequenceDigest || !validResidentDigest(h.Checkpoint.SequenceDigest) || h.Checkpoint.TaskID != r.Tail[k-1].TaskID || h.Checkpoint.CriterionID != r.Tail[k-1].CriterionID {
		return zero, ErrTaskConflict
	}
	out := goalRepairedTailSelectionV1{original: r, repair: repair, caps: make([]uint64, 0, n-k)}
	total := r.TotalMaxModelRequests - r.FirstMaxModelRequests
	changed := 0
	for i := 1; i < n; i++ {
		old, row := r.Original.Sequence.Candidates[i], h.Sequence.Candidates[i]
		cap := r.Tail[i-1].Admission.MaxModelRequests
		if old.TaskID != row.TaskID || old.CriterionID != row.CriterionID || old.Plan.TaskRevision != row.Plan.TaskRevision {
			return zero, ErrTaskConflict
		}
		if row != old {
			if i < k || changed >= len(repair.Changes) {
				return zero, ErrTaskConflict
			}
			c := repair.Changes[changed]
			changed++
			if c.Ordinal != i+1 || c.TaskID != row.TaskID || c.CriterionID != row.CriterionID || c.OriginalPlan != old.Plan || c.CurrentPlan != row.Plan || row.Plan.DefinitionRevision <= old.Plan.DefinitionRevision || row.Plan.Digest == old.Plan.Digest || !validResidentDigest(row.Plan.Digest) || c.OriginalMaxModelRequests != cap || c.CurrentMaxModelRequests == 0 || c.CurrentMaxModelRequests > cap {
				return zero, ErrTaskConflict
			}
			cap = c.CurrentMaxModelRequests
		}
		if cap == 0 || cap > total {
			return zero, ErrTaskConflict
		}
		total -= cap
		if i >= k {
			out.caps = append(out.caps, cap)
			out.max += cap
		}
	}
	if h.Sequence.Candidates[0] != r.Original.Sequence.Candidates[0] || changed != len(repair.Changes) || repair.ProposedTotalMaxModelRequests != r.TotalMaxModelRequests-total || out.max == 0 {
		return zero, ErrTaskConflict
	}
	return out, nil
}
func (s goalRepairedTailSelectionV1) prefix() int { return len(s.repair.AcceptedPrefixProof) }
func (s goalRepairedTailSelectionV1) grantName() string {
	g, _ := goalSequenceGrantNamesV3(s.original)
	return g + "-repaired-tail.v1"
}
func (s goalRepairedTailSelectionV1) claimName(i int) string {
	return goalSequenceClaimNameV3(s.original, i)
}
func (s goalRepairedTailSelectionV1) admissionOK(i int, a ReviewedTaskExecutionAdmission) bool {
	if i < s.prefix() || i >= len(s.repair.Handoff.Sequence.Candidates) {
		return false
	}
	c := s.repair.Handoff.Sequence.Candidates[i]
	return a.TaskID == c.TaskID && a.Anchor == c.Plan && a.MaxModelRequests == s.caps[i-s.prefix()] && a.ConfigFingerprint == s.original.Tail[0].Admission.ConfigFingerprint && a.IssueSourceDigest == "" && a.ProjectedBaseline == nil
}

func goalRepairedTailGrantDigestV1(g GoalRepairedTailGrantV1) (string, error) {
	g.GrantDigest = ""
	return canonicaljson.Fingerprint("yifold.goal-repaired-tail.grant.v1", g)
}
func goalRepairedTailDecisionV1(s goalRepairedTailSelectionV1, ad []ReviewedTaskExecutionAdmission, d GoalSequenceContinuationDecisionV2, max uint64) (GoalRepairedTailGrantV1, error) {
	var zero GoalRepairedTailGrantV1
	if d.ReviewDigest != s.repair.Digest || d.AcceptedAt.IsZero() || d.AcceptedAt.Location() != time.UTC || d.ExpiresAt.Location() != time.UTC || !d.ExpiresAt.Equal(d.AcceptedAt.Add(goalContinuationTTL)) || d.AcceptedAt.Before(s.repair.OriginalExpiresAt) || !taskPlannerTextAllowed(d.Reason) || len(d.Reason) > 512 || max != s.max || len(ad) != len(s.caps) {
		return zero, ErrTaskConflict
	}
	for i, a := range ad {
		if !s.admissionOK(i+s.prefix(), a) {
			return zero, ErrTaskConflict
		}
	}
	g := GoalRepairedTailGrantV1{Version: 1, OriginalReviewDigest: s.original.Digest, OriginalGrantDigest: s.repair.OriginalGrantDigest, RepairDigest: s.repair.Digest, SequenceDigest: s.repair.Handoff.Checkpoint.SequenceDigest, ScopeDigest: s.original.ScopeDigest, AcceptedPrefix: s.prefix(), TailMaxModelRequests: max, Admissions: append([]ReviewedTaskExecutionAdmission(nil), ad...), Decision: d}
	var e error
	g.GrantDigest, e = goalRepairedTailGrantDigestV1(g)
	return g, e
}

type goalRepairedTailOriginalV1 struct {
	grant  goalSequenceGrantPinV3
	claims []goalSequenceStagePinV3
}

func (s goalRepairedTailSelectionV1) readOld(base *os.Root, scope TaskScope) (goalRepairedTailOriginalV1, error) {
	var zero goalRepairedTailOriginalV1
	g, e := goalSequenceReadGrantV3(base, s.original, s.repair.OriginalGrantDigest)
	if e != nil || !goalSequenceFinalRepairExpiredV1(time.Now().UTC(), g.record.Decision.ExpiresAt) || !g.record.Decision.ExpiresAt.Equal(s.repair.OriginalExpiresAt) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if e = goalWatchModeAllowedV1(base, scope, s.original, g, nil); e != nil {
		return zero, e
	}
	old := goalRepairedTailOriginalV1{grant: g, claims: make([]goalSequenceStagePinV3, 0, s.prefix()-1)}
	previous := ""
	for i := 1; i < s.prefix(); i++ {
		name := s.claimName(i)
		c, raw, info, e := goalDeferredReceipt[goalSequenceStageClaimV3](base, name)
		if e != nil || !goalSequenceStageClaimValidV3(s.original, g, i, previous, c) || c.StageDigest != s.repair.OriginalStageClaimDigests[i-1] || !reflect.DeepEqual(c.Predecessor, s.repair.AcceptedPrefixProof[i-1]) {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		old.claims = append(old.claims, goalSequenceStagePinV3{file: goalSequenceFilePinV2{Name: name, Raw: raw, Info: info}, claim: c})
		previous = c.StageDigest
	}
	if e = old.verify(base, scope, s); e != nil {
		return zero, e
	}
	return old, nil
}
func (o goalRepairedTailOriginalV1) verify(base *os.Root, scope TaskScope, s goalRepairedTailSelectionV1) error {
	if !goalSequenceFinalRepairExpiredV1(time.Now().UTC(), o.grant.record.Decision.ExpiresAt) || len(o.claims) != s.prefix()-1 {
		return ErrTaskConflict
	}
	if e := goalWatchModeAllowedV1(base, scope, s.original, o.grant, nil); e != nil {
		return e
	}
	return goalSequencePriorPinsV3(base, s.original, o.grant, o.claims, s.repair.AcceptedPrefixProof[:len(o.claims)])
}

type goalRepairedTailGrantPinV1 struct {
	record GoalRepairedTailGrantV1
	file   goalSequenceFilePinV2
}

func (s goalRepairedTailSelectionV1) readGrant(base *os.Root, digest string) (goalRepairedTailGrantPinV1, error) {
	var zero goalRepairedTailGrantPinV1
	name := s.grantName()
	g, raw, info, e := goalDeferredReceipt[GoalRepairedTailGrantV1](base, name)
	if e != nil {
		return zero, e
	}
	want, e := goalRepairedTailDecisionV1(s, g.Admissions, g.Decision, g.TailMaxModelRequests)
	if e != nil || !reflect.DeepEqual(g, want) || !validResidentDigest(digest) || g.GrantDigest != digest {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return goalRepairedTailGrantPinV1{record: g, file: goalSequenceFilePinV2{Name: name, Raw: raw, Info: info}}, nil
}

// GrantGoalRepairedTailV1 uses a new explicit decision, never the old expired one.
func (service Service) GrantGoalRepairedTailV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, repair GoalBoundedSequencePlanRepairReviewV1, oldDigest string, d GoalSequenceContinuationDecisionV2, max uint64) (GoalRepairedTailGrantV1, error) {
	var zero GoalRepairedTailGrantV1
	if ctx == nil || ctx.Err() != nil || !goalDeferredFresh(d) || !goalDeferredConfigAllowed(input.Config) {
		return zero, ErrTaskConflict
	}
	s, e := goalRepairedTailSelectionFromV1(r, repair, oldDigest)
	if e != nil {
		return zero, e
	}
	scope, control, sd, e := goalContinuationScopeV1(input)
	if e != nil || sd != s.original.ScopeDigest {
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
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer base.Close()
	if _, e = base.Lstat(s.grantName()); !errors.Is(e, os.ErrNotExist) {
		return zero, ErrTaskConflict
	}
	old, e := s.readOld(base, scope)
	if e != nil {
		return zero, e
	}
	current, e := service.ReviewGoalBoundedSequencePlanRepairV1(ctx, scope, s.original, oldDigest)
	if e != nil || !reflect.DeepEqual(current, s.repair) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	sample, e := service.goalBoundedRepairSampleV1(ctx, scope, s.original, old.grant, old.claims)
	if e != nil || !reflect.DeepEqual(sample.Prefix, s.repair.AcceptedPrefixProof) || !reflect.DeepEqual(sample.Candidates, s.repair.Handoff.Sequence) || !reflect.DeepEqual(sample.Changes, s.repair.Changes) || sample.Total != s.repair.ProposedTotalMaxModelRequests {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	g, e := goalRepairedTailDecisionV1(s, sample.Admissions, d, max)
	if e != nil {
		return zero, e
	}
	body, e := canonicaljson.Marshal(g)
	if e != nil || len(body) > goalContinuationReceiptLimit {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if e = old.verify(base, scope, s); e != nil {
		return zero, e
	}
	for i := s.prefix(); i < len(s.repair.Handoff.Sequence.Candidates); i++ {
		if e = goalSequenceClaimAbsentV3(base, s.original, i); e != nil {
			return zero, e
		}
	}
	_, _, fresh, e := goalContinuationScopeV1(scope)
	if e != nil || fresh != sd || ctx.Err() != nil || !goalDeferredFresh(d) {
		return zero, errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	if e = writeResidentReceipt(base, s.grantName(), body); e != nil {
		return zero, e
	}
	p, e := s.readGrant(base, g.GrantDigest)
	if e != nil || !bytes.Equal(p.file.Raw, body) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	again, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer again.Close()
	if e = old.verify(again, scope, s); e != nil {
		return zero, e
	}
	if e = p.file.verify(again); e != nil {
		return zero, e
	}
	_, _, fresh, e = goalContinuationScopeV1(scope)
	if e != nil || fresh != sd || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	return g, nil
}

type goalRepairedTailClaimV1 struct {
	Version             int                         `json:"version"`
	GrantDigest         string                      `json:"grant_digest"`
	OriginalGrantDigest string                      `json:"original_grant_digest"`
	RepairDigest        string                      `json:"repair_digest"`
	Ordinal             int                         `json:"ordinal"`
	TaskID              TaskID                      `json:"task_id"`
	CriterionID         string                      `json:"criterion_id"`
	PreviousStageDigest string                      `json:"previous_stage_digest"`
	Predecessor         goalSequenceAcceptedProofV2 `json:"predecessor"`
	StageDigest         string                      `json:"stage_digest"`
}
type goalRepairedTailClaimPinV1 struct {
	file  goalSequenceFilePinV2
	claim goalRepairedTailClaimV1
}

func goalRepairedTailClaimDigestV1(c goalRepairedTailClaimV1) (string, error) {
	c.StageDigest = ""
	return canonicaljson.Fingerprint("yifold.goal-repaired-tail.claim.v1", c)
}
func (s goalRepairedTailSelectionV1) validClaim(g GoalRepairedTailGrantV1, i int, previous string, c goalRepairedTailClaimV1) bool {
	if i < s.prefix() || i >= len(s.repair.Handoff.Sequence.Candidates) {
		return false
	}
	d, e := goalRepairedTailClaimDigestV1(c)
	row := s.repair.Handoff.Sequence.Candidates[i]
	p := c.Predecessor
	if e != nil || !validResidentDigest(d) || c.Version != 1 || d != c.StageDigest || c.GrantDigest != g.GrantDigest || c.OriginalGrantDigest != g.OriginalGrantDigest || c.RepairDigest != g.RepairDigest || c.Ordinal != i+1 || c.TaskID != row.TaskID || c.CriterionID != row.CriterionID || c.PreviousStageDigest != previous || !goalSequenceValidSourceAnchorV2(p.Source) || p.Source.TaskID != s.repair.Handoff.Sequence.Candidates[i-1].TaskID || p.Source.ActiveRevision != s.repair.Handoff.Sequence.Candidates[i-1].Plan.TaskRevision+2 || p.ChildCriterionID != s.original.child(i-1) || !validResidentDigest(p.TaskDigest) || p.WorkflowSequence == 0 || !validResidentDigest("sha256:"+p.WorkflowHead) || p.Runs[0].RunID != p.Source.WorkerRunID {
		return false
	}
	if i == s.prefix() && !reflect.DeepEqual(p, s.repair.AcceptedPrefixProof[i-1]) {
		return false
	}
	seen := map[domain.RunID]bool{}
	for _, r := range p.Runs {
		if r.RunID == "" || seen[r.RunID] || r.Sequence == 0 || !validResidentDigest("sha256:"+r.EventHash) {
			return false
		}
		seen[r.RunID] = true
	}
	return true
}
func tailPreviousV1(prior []goalRepairedTailClaimPinV1) string {
	if len(prior) == 0 {
		return ""
	}
	return prior[len(prior)-1].claim.StageDigest
}

type goalRepairedTailExecutionV1 struct {
	s          goalRepairedTailSelectionV1
	old        goalRepairedTailOriginalV1
	grant      goalRepairedTailGrantPinV1
	configPath *string
}

func (x *goalRepairedTailExecutionV1) verifyPins(ctx context.Context, scope TaskScope, prefix []goalSequenceAcceptedProofV2, prior []goalRepairedTailClaimPinV1, current *goalRepairedTailClaimPinV1) error {
	if ctx.Err() != nil || !goalDeferredFresh(x.grant.record.Decision) || len(prefix) < x.s.prefix() || len(prior) > len(x.s.caps) || len(prefix) != x.s.prefix()+len(prior) {
		return ErrTaskConflict
	}
	_, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != x.s.original.ScopeDigest || scope.Config.Fingerprint() != x.s.original.Tail[0].Admission.ConfigFingerprint {
		return errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return e
	}
	defer base.Close()
	if e = x.old.verify(base, scope, x.s); e != nil {
		return e
	}
	if e = x.grant.file.verify(base); e != nil {
		return e
	}
	previous := ""
	for j, p := range prior {
		i := x.s.prefix() + j
		if !x.s.validClaim(x.grant.record, i, previous, p.claim) || p.file.Name != x.s.claimName(i) || !reflect.DeepEqual(p.claim.Predecessor, prefix[i-1]) {
			return ErrTaskConflict
		}
		if e = p.file.verify(base); e != nil {
			return e
		}
		previous = p.claim.StageDigest
	}
	start := x.s.prefix() + len(prior)
	if current != nil {
		if !x.s.validClaim(x.grant.record, start, previous, current.claim) || current.file.Name != x.s.claimName(start) || !reflect.DeepEqual(current.claim.Predecessor, prefix[start-1]) {
			return ErrTaskConflict
		}
		if e = current.file.verify(base); e != nil {
			return e
		}
		start++
	}
	for i := start; i < len(x.s.repair.Handoff.Sequence.Candidates); i++ {
		if e = goalSequenceClaimAbsentV3(base, x.s.original, i); e != nil {
			return e
		}
	}
	return ctx.Err()
}

func (x *goalRepairedTailExecutionV1) accepted(ctx context.Context, service Service, scope TaskScope, i int, expected GoalSequenceSourceAnchorV2) (goalSequenceAcceptedProofV2, error) {
	var zero goalSequenceAcceptedProofV2
	s := x.s
	c := s.repair.Handoff.Sequence.Candidates[i]
	seq := s.repair.Handoff.Checkpoint.SequenceDigest
	if i < s.prefix() {
		seq = s.original.Original.Checkpoint.SequenceDigest
		c = s.original.Original.Sequence.Candidates[i]
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	facts, e := service.goalDeferredSequenceSource(ctx, scope, hash, c, seq, true)
	if e != nil {
		return zero, e
	}
	if i > 0 {
		ad, d := x.grant.record.Admissions[0], x.grant.record.Decision
		if i < s.prefix() {
			ad = s.original.Tail[i-1].Admission
			d = x.old.grant.record.Decision
		} else {
			ad = x.grant.record.Admissions[i-s.prefix()]
		}
		if e = goalBoundedRepairClaimedSourceV1(ctx, scope, hash, ad, facts, d); e != nil {
			return zero, e
		}
	} else if facts.task.SchemaVersion != task.SchemaVersion || facts.task.WorkflowBinding.MaxModelRequests != s.original.FirstMaxModelRequests {
		return zero, ErrTaskConflict
	}
	return service.goalSequenceAcceptedProof(ctx, scope, c, seq, s.original.child(i), expected)
}
func (x *goalRepairedTailExecutionV1) history(ctx context.Context, service Service, scope TaskScope, prefix []goalSequenceAcceptedProofV2, latestCurrent bool) error {
	_, _, gd, e := service.goalDeferredParent(ctx, scope, x.s.original.Original.Checkpoint)
	if e != nil || gd != x.s.original.GoalDigest {
		return errors.Join(ErrTaskConflict, e)
	}
	seen := map[domain.RunID]bool{}
	for i, p := range prefix {
		v, e := x.accepted(ctx, service, scope, i, p.Source)
		if e != nil || !reflect.DeepEqual(v, p) {
			return errors.Join(ErrTaskUnverified, e)
		}
		if i < x.s.prefix() && !reflect.DeepEqual(v, x.s.repair.AcceptedPrefixProof[i]) {
			return ErrTaskUnverified
		}
		for _, r := range v.Runs {
			if seen[r.RunID] {
				return ErrTaskConflict
			}
			seen[r.RunID] = true
		}
		if latestCurrent && i == len(prefix)-1 {
			row, e := service.GetTask(ctx, scope, p.Source.TaskID)
			if e != nil || row.Workflow == nil || row.Workflow.Verification == nil {
				return errors.Join(ErrTaskUnverified, e)
			}
			if e = requireCurrentWorkflowVerification(scope.Workspace, scope.Config, row.Workflow.Verification); e != nil {
				return e
			}
		}
	}
	return ctx.Err()
}
func (x *goalRepairedTailExecutionV1) future(ctx context.Context, service Service, scope TaskScope, from int) error {
	for i := from; i < len(x.s.repair.Handoff.Sequence.Candidates); i++ {
		c := x.s.repair.Handoff.Sequence.Candidates[i]
		ad, e := service.CheckSingleTaskPlanAdmission(ctx, scope, c.TaskID, c.Plan)
		if e != nil || !reflect.DeepEqual(ad, x.grant.record.Admissions[i-x.s.prefix()]) {
			return errors.Join(ErrTaskConflict, e)
		}
	}
	return ctx.Err()
}

type goalRepairedTailStageProofV1 struct {
	x       *goalRepairedTailExecutionV1
	index   int
	prefix  []goalSequenceAcceptedProofV2
	prior   []goalRepairedTailClaimPinV1
	current *goalRepairedTailClaimPinV1
}

func (p *goalRepairedTailStageProofV1) verifyPrior(ctx context.Context, service Service, scope TaskScope) error {
	if p == nil || p.x == nil || p.index != len(p.prefix) || p.index != p.x.s.prefix()+len(p.prior) {
		return ErrTaskConflict
	}
	if e := p.x.verifyPins(ctx, scope, p.prefix, p.prior, p.current); e != nil {
		return e
	}
	if e := p.x.history(ctx, service, scope, p.prefix, true); e != nil {
		return e
	}
	if e := p.x.future(ctx, service, scope, p.index+1); e != nil {
		return e
	}
	if e := goalDeferredWaitConfigV1(scope, p.x.configPath, p.x.s.original.Tail[0].Admission.ConfigFingerprint); e != nil {
		return e
	}
	return p.x.verifyPins(ctx, scope, p.prefix, p.prior, p.current)
}

func (x *goalRepairedTailExecutionV1) start(ctx context.Context, service Service, scope TaskScope, index int, prefix []goalSequenceAcceptedProofV2, prior []goalRepairedTailClaimPinV1, opt GoalSequenceContinuationWatchOptionsV2) (TaskView, goalRepairedTailClaimPinV1, error) {
	var zero goalRepairedTailClaimPinV1
	if index < len(x.s.repair.AcceptedPrefixProof) || index >= len(x.s.repair.Handoff.Sequence.Candidates) || len(prefix) != index {
		return TaskView{}, zero, ErrTaskConflict
	}
	_, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != x.s.original.ScopeDigest {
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
	var pin goalRepairedTailClaimPinV1
	var current GoalHandoff
	ad := x.grant.record.Admissions[index-x.s.prefix()]
	row := x.s.repair.Handoff.Sequence.Candidates[index]
	reserve := func() error {
		defer lease.Release()
		if e := rejectResidentMiniMaxControlV1(scope.StateDir); e != nil {
			return e
		}
		p := &goalRepairedTailStageProofV1{x: x, index: index, prefix: append([]goalSequenceAcceptedProofV2(nil), prefix...), prior: append([]goalRepairedTailClaimPinV1(nil), prior...)}
		if e := p.verifyPrior(ctx, service, scope); e != nil {
			return e
		}
		raw, e := canonicaljson.Marshal(x.s.repair.Handoff)
		if e != nil {
			return e
		}
		scan, e := service.scanGoalHandoff(ctx, scope, raw)
		if e != nil || scan.preview.AcceptedPrefix != index || scan.preview.Total != len(x.s.repair.Handoff.Sequence.Candidates) || scan.preview.Status != goalNextReview || scan.preview.SequenceDigest != x.s.repair.Handoff.Checkpoint.SequenceDigest || scan.preview.TaskID != row.TaskID || scan.preview.CriterionID != row.CriterionID || scan.admission == nil || !reflect.DeepEqual(*scan.admission, ad) {
			return errors.Join(ErrTaskConflict, e)
		}
		current, e = packGoalHandoff(scan)
		if e != nil {
			return e
		}
		c := goalRepairedTailClaimV1{Version: 1, GrantDigest: x.grant.record.GrantDigest, OriginalGrantDigest: x.grant.record.OriginalGrantDigest, RepairDigest: x.grant.record.RepairDigest, Ordinal: index + 1, TaskID: row.TaskID, CriterionID: row.CriterionID, PreviousStageDigest: tailPreviousV1(prior), Predecessor: prefix[index-1]}
		c.StageDigest, e = goalRepairedTailClaimDigestV1(c)
		if e != nil || !x.s.validClaim(x.grant.record, index, c.PreviousStageDigest, c) {
			return errors.Join(ErrTaskConflict, e)
		}
		body, e := canonicaljson.Marshal(c)
		if e != nil || len(body) > goalContinuationReceiptLimit {
			return errors.Join(ErrTaskConflict, e)
		}
		selector := GoalContinuationReviewV1{Version: 1, ScopeDigest: sd, Next: current, Admission: ad, Digest: c.StageDigest}
		decision := GoalContinuationDecisionV1{ReviewDigest: c.StageDigest, AcceptedAt: x.grant.record.Decision.AcceptedAt, Reason: x.grant.record.Decision.Reason}
		guard, e = pinGoalContinuationGuardV1(control, selector, decision, body)
		if e != nil {
			return e
		}
		guard.repairedTail = p
		base, e := control.OpenRuntimeHostControlBase(false)
		if e != nil {
			return e
		}
		defer base.Close()
		if e = x.verifyPins(ctx, scope, prefix, prior, nil); e != nil {
			return e
		}
		if e = x.old.verify(base, scope, x.s); e != nil {
			return e
		}
		if e = x.grant.file.verify(base); e != nil {
			return e
		}
		if !goalDeferredFresh(x.grant.record.Decision) || ctx.Err() != nil {
			return ErrTaskConflict
		}
		name := x.s.claimName(index)
		if e = writeResidentReceipt(base, name, body); e != nil {
			return e
		}
		if e = guard.pinClaim(base); e != nil {
			return e
		}
		pin = goalRepairedTailClaimPinV1{file: goalSequenceFilePinV2{Name: name, Raw: body, Info: guard.claimInfo}, claim: c}
		p.current = &pin
		return guard.verify(ctx, service, scope)
	}()
	if guard != nil {
		defer guard.close()
	}
	if reserve != nil {
		return TaskView{}, pin, reserve
	}
	raw, e := canonicaljson.Marshal(current)
	if e != nil {
		return TaskView{}, pin, e
	}
	v, e := service.prepareGoalNextTask(ctx, scope, raw, GoalNextPreparation{TaskID: row.TaskID, SequenceDigest: current.Checkpoint.SequenceDigest, PlanDigest: ad.Anchor.Digest, ConfigFingerprint: ad.ConfigFingerprint}, guard)
	if e != nil {
		return v, pin, e
	}
	loc, e := service.LocatePreparedGoalNext(ctx, scope, raw)
	if e != nil || loc.AttachedBeforeDispatch || loc.TaskID != row.TaskID || loc.TaskRevision != v.Revision || loc.SequenceDigest != current.Checkpoint.SequenceDigest || loc.Plan != ad.Anchor || loc.ConfigFingerprint != ad.ConfigFingerprint {
		return v, pin, errors.Join(ErrTaskConflict, e)
	}
	if e = guard.verify(ctx, service, scope); e != nil {
		return v, pin, e
	}
	v, e = service.StartGoalNextTaskWorkflow(ctx, scope, row.TaskID, PreparedTaskFirstStartOptions{Revision: loc.TaskRevision, WorkflowID: workflow.ID(loc.WorkflowID), DefinitionRevision: loc.Plan.DefinitionRevision, OnEvent: opt.OnEvent, continuationGuard: guard}, raw, loc.SequenceDigest)
	return v, pin, e
}

// Poll only real durable task state; no retry or tool approval. While current
// Task runs, its predecessor is historical; before next dispatch the latest
// accepted candidate must again match current workspace verification.
func (x *goalRepairedTailExecutionV1) waitAccepted(ctx context.Context, service Service, scope TaskScope, index int, source GoalSequenceSourceAnchorV2, prefix []goalSequenceAcceptedProofV2, prior []goalRepairedTailClaimPinV1, current goalRepairedTailClaimPinV1, opt GoalSequenceContinuationWatchOptionsV2) (goalSequenceAcceptedProofV2, error) {
	var zero goalSequenceAcceptedProofV2
	notified := false
	for {
		if e := x.verifyPins(ctx, scope, prefix, prior, &current); e != nil {
			return zero, e
		}
		if e := x.history(ctx, service, scope, prefix, false); e != nil {
			return zero, e
		}
		if e := x.future(ctx, service, scope, index+1); e != nil {
			return zero, e
		}
		v, e := service.GetTask(ctx, scope, source.TaskID)
		if e != nil || v.WorkflowBinding == nil || !v.WorkflowBinding.Attached || v.WorkflowBinding.WorkflowID != string(source.WorkflowID) || v.WorkflowBinding.GoalSequenceDigest != x.s.repair.Handoff.Checkpoint.SequenceDigest {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		bd, e := canonicaljson.Fingerprint("yifold.goal-deferred-continuation.source-binding.v1", *v.WorkflowBinding)
		if e != nil || bd != source.BindingDigest {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		if v.State == task.Completed && v.Revision == source.ActiveRevision+1 && v.Completion != nil {
			proof, e := x.accepted(ctx, service, scope, index, source)
			if e != nil {
				return zero, e
			}
			if e = x.verifyPins(ctx, scope, prefix, prior, &current); e != nil {
				return zero, e
			}
			return proof, nil
		}
		if v.State != task.Active || v.Revision != source.ActiveRevision || v.Completion != nil || len(v.Assignments) != 0 {
			return zero, ErrTaskConflict
		}
		if !notified {
			notified = true
			if opt.OnWaiting != nil {
				opt.OnWaiting(source.TaskID)
			}
		}
		timer := time.NewTimer(goalDeferredWaitPollV1)
		select {
		case <-ctx.Done():
			timer.Stop()
			return zero, ctx.Err()
		case <-timer.C:
		}
	}
}

// WatchGoalRepairedTailV1 may start only an entirely unclaimed new tail. A
// prior reservation, including an unknown start, is never a retry token.
func (service Service) WatchGoalRepairedTailV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, repair GoalBoundedSequencePlanRepairReviewV1, oldDigest, newDigest string, opt GoalSequenceContinuationWatchOptionsV2) (TaskView, error) {
	if ctx == nil || ctx.Err() != nil || !goalDeferredConfigAllowed(input.Config) {
		return TaskView{}, ErrTaskConflict
	}
	s, e := goalRepairedTailSelectionFromV1(r, repair, oldDigest)
	if e != nil {
		return TaskView{}, e
	}
	if opt.ReloadConfigPath != nil {
		path := *opt.ReloadConfigPath
		opt.ReloadConfigPath = &path
	}
	scope, control, sd, e := goalContinuationScopeV1(input)
	if e != nil || sd != s.original.ScopeDigest {
		return TaskView{}, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return TaskView{}, e
	}
	defer base.Close()
	old, e := s.readOld(base, scope)
	if e != nil {
		return TaskView{}, e
	}
	g, e := s.readGrant(base, newDigest)
	if e != nil {
		return TaskView{}, e
	}
	x := &goalRepairedTailExecutionV1{s: s, old: old, grant: g, configPath: opt.ReloadConfigPath}
	prefix := append([]goalSequenceAcceptedProofV2(nil), s.repair.AcceptedPrefixProof...)
	var prior []goalRepairedTailClaimPinV1
	if e = x.verifyPins(ctx, scope, prefix, prior, nil); e != nil {
		return TaskView{}, e
	}
	remaining, e := goalDeferredWaitRemainingV1(g.record.Decision, time.Now())
	if e != nil {
		return TaskView{}, e
	}
	waitCtx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	stop := func(e error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if waitCtx.Err() != nil {
			return ErrTaskConflict
		}
		return e
	}
	// The actual exact B97 review must still be current before first reserve.
	fresh, e := service.ReviewGoalBoundedSequencePlanRepairV1(waitCtx, scope, s.original, oldDigest)
	if e != nil || !reflect.DeepEqual(fresh, s.repair) {
		return TaskView{}, stop(errors.Join(ErrTaskConflict, e))
	}
	if e = x.future(waitCtx, service, scope, s.prefix()); e != nil {
		return TaskView{}, stop(e)
	}
	for i := s.prefix(); i < len(s.repair.Handoff.Sequence.Candidates); i++ {
		if e = goalDeferredWaitConfigV1(scope, opt.ReloadConfigPath, s.original.Tail[0].Admission.ConfigFingerprint); e != nil {
			return TaskView{}, stop(e)
		}
		if waitCtx.Err() != nil || !goalDeferredFresh(g.record.Decision) {
			return TaskView{}, stop(ErrTaskConflict)
		}
		v, claim, startErr := x.start(ctx, service, scope, i, prefix, prior, opt)
		source, e := service.goalSequenceConfirmedAsk(ctx, scope, s.repair.Handoff.Sequence.Candidates[i], s.repair.Handoff.Checkpoint.SequenceDigest, v, startErr)
		if e != nil || claim.file.Info == nil {
			return TaskView{}, stop(errors.Join(ErrTaskConflict, e))
		}
		if e = x.verifyPins(ctx, scope, prefix, prior, &claim); e != nil {
			return TaskView{}, stop(e)
		}
		if i == len(s.repair.Handoff.Sequence.Candidates)-1 {
			return v, startErr
		}
		proof, e := x.waitAccepted(waitCtx, service, scope, i, source, prefix, prior, claim, opt)
		if e != nil {
			return TaskView{}, stop(e)
		}
		prefix = append(prefix, proof)
		prior = append(prior, claim)
	}
	return TaskView{}, ErrTaskConflict
}

// ReadGoalRepairedTailV1 only reports the original new finite grant's claim
// rows. No current Task/Run state is inferred, and foreign receipts are unknown.
func (service Service) ReadGoalRepairedTailV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, repair GoalBoundedSequencePlanRepairReviewV1, oldDigest, newDigest string) (GoalRepairedTailObservationV1, error) {
	return service.readGoalRepairedTailV1(ctx, input, r, repair, oldDigest, newDigest, nil, 0)
}

// ReadGoalRepairedTailByDecisionV1 recovers an already reserved grant's digest
// from the exact original new decision when its stdout was lost. No new grant.
func (service Service) ReadGoalRepairedTailByDecisionV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, repair GoalBoundedSequencePlanRepairReviewV1, oldDigest string, d GoalSequenceContinuationDecisionV2, max uint64) (GoalRepairedTailObservationV1, error) {
	return service.readGoalRepairedTailV1(ctx, input, r, repair, oldDigest, "", &d, max)
}
func (service Service) readGoalRepairedTailV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, repair GoalBoundedSequencePlanRepairReviewV1, oldDigest, newDigest string, decision *GoalSequenceContinuationDecisionV2, max uint64) (GoalRepairedTailObservationV1, error) {
	var zero GoalRepairedTailObservationV1
	if ctx == nil || ctx.Err() != nil {
		return zero, ErrTaskConflict
	}
	s, e := goalRepairedTailSelectionFromV1(r, repair, oldDigest)
	if e != nil {
		return zero, e
	}
	scope, control, sd, e := goalContinuationScopeV1(input)
	if e != nil || sd != s.original.ScopeDigest || scope.Config.Fingerprint() != s.original.Tail[0].Admission.ConfigFingerprint {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer base.Close()
	old, e := s.readOld(base, scope)
	if e != nil {
		return zero, e
	}
	var observed *goalSequenceFilePinV2
	if decision != nil {
		if newDigest != "" || max != s.max || decision.ReviewDigest != s.repair.Digest {
			return zero, ErrTaskConflict
		}
		name := s.grantName()
		rawGrant, body, info, e := goalDeferredReceipt[GoalRepairedTailGrantV1](base, name)
		if e != nil || rawGrant.Decision != *decision || rawGrant.TailMaxModelRequests != max {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		newDigest = rawGrant.GrantDigest
		observed = &goalSequenceFilePinV2{Name: name, Raw: body, Info: info}
	} else if max != 0 {
		return zero, ErrTaskConflict
	}
	g, e := s.readGrant(base, newDigest)
	if e != nil {
		return zero, e
	}
	if observed != nil && (!os.SameFile(observed.Info, g.file.Info) || !bytes.Equal(observed.Raw, g.file.Raw) || g.record.Decision != *decision) {
		return zero, ErrTaskConflict
	}
	result := GoalRepairedTailObservationV1{Status: "grant_recorded", OriginalGrantDigest: oldDigest, RepairDigest: s.repair.Digest, GrantDigest: newDigest, ExpiresAt: g.record.Decision.ExpiresAt, AcceptedPrefix: s.prefix(), Stages: make([]GoalSequenceStageObservationV2, 0, len(s.caps))}
	var pins []goalSequenceFilePinV2
	var missing []int
	previous := ""
	broken := false
	for i := s.prefix(); i < len(s.repair.Handoff.Sequence.Candidates); i++ {
		c := s.repair.Handoff.Sequence.Candidates[i]
		row := GoalSequenceStageObservationV2{Ordinal: i + 1, TaskID: c.TaskID, CriterionID: c.CriterionID, Status: "not_claimed_at_read"}
		name := s.claimName(i)
		got, raw, info, e := goalDeferredReceipt[goalRepairedTailClaimV1](base, name)
		if e == nil && !broken && s.validClaim(g.record, i, previous, got) {
			row.Status = "original_claim_recorded"
			row.StageDigest = got.StageDigest
			previous = got.StageDigest
			pins = append(pins, goalSequenceFilePinV2{Name: name, Raw: raw, Info: info})
			if result.Status != "unconfirmed" {
				result.Status = "claims_recorded"
			}
		} else if errors.Is(e, os.ErrNotExist) && goalSequenceClaimAbsentV3(base, s.original, i) == nil {
			missing = append(missing, i)
			broken = true
		} else {
			row.Status = "unconfirmed"
			result.Status = "unconfirmed"
			broken = true
		}
		result.Stages = append(result.Stages, row)
	}
	again, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer again.Close()
	if e = old.verify(again, scope, s); e != nil {
		return zero, e
	}
	if e = g.file.verify(again); e != nil {
		return zero, e
	}
	for _, p := range pins {
		if e = p.verify(again); e != nil {
			return zero, e
		}
	}
	for _, i := range missing {
		if e = goalSequenceClaimAbsentV3(again, s.original, i); e != nil {
			return zero, e
		}
	}
	_, _, fresh, e := goalContinuationScopeV1(scope)
	if e != nil || fresh != sd || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	return result, nil
}
