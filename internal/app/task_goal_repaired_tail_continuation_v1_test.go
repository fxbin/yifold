package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

func repairedTailShapeFixtureV1(t *testing.T, n, k int) (GoalSequenceContinuationReviewV3, GoalBoundedSequencePlanRepairReviewV1) {
	t.Helper()
	r := boundedSequenceFixtureV3(t, n)
	h := r.Original
	h.Sequence.Candidates = append([]goalNextCandidate(nil), h.Sequence.Candidates...)
	p := &h.Checkpoint
	p.AcceptedPrefix = k
	p.Status = goalNextReview
	p.TaskID = h.Sequence.Candidates[k].TaskID
	p.CriterionID = h.Sequence.Candidates[k].CriterionID
	p.SequenceDigest = seqV2SHA("d")
	old := h.Sequence.Candidates[n-1]
	c := old
	c.Plan.DefinitionRevision++
	c.Plan.Digest = seqV2SHA("e")
	h.Sequence.Candidates[n-1] = c
	v := GoalBoundedSequencePlanRepairReviewV1{Version: 1, ReviewOnly: true, OriginalReviewDigest: r.Digest, OriginalGrantDigest: seqV2SHA("b"), OriginalExpiresAt: time.Date(2026, 1, 1, 0, 15, 0, 0, time.UTC), OriginalGrantExpiredAtReview: true, OriginalSequenceDigest: r.Original.Checkpoint.SequenceDigest, OriginalStageClaimDigests: make([]string, 0, k-1), AcceptedPrefixProof: make([]goalSequenceAcceptedProofV2, 0, k), OriginalTotalMaxModelRequests: r.TotalMaxModelRequests, ProposedTotalMaxModelRequests: r.TotalMaxModelRequests - 1, Changes: []GoalSequencePlanRepairChangeV1{{Ordinal: n, TaskID: c.TaskID, CriterionID: c.CriterionID, OriginalPlan: old.Plan, CurrentPlan: c.Plan, OriginalMaxModelRequests: 5, CurrentMaxModelRequests: 4}}, Handoff: h}
	for i := 0; i < k; i++ {
		v.AcceptedPrefixProof = append(v.AcceptedPrefixProof, boundedProofV3(r, i))
		if i > 0 {
			v.OriginalStageClaimDigests = append(v.OriginalStageClaimDigests, seqV2SHA("a"))
		}
	}
	resign := func() {
		v.Digest = ""
		d, e := canonicaljson.Fingerprint("yifold.goal-bounded-sequence-plan-repair.review.v1", v)
		if e != nil {
			t.Fatal(e)
		}
		v.Digest = d
	}
	resign()
	return r, v
}
func resignRepairedTailV1(t *testing.T, v GoalBoundedSequencePlanRepairReviewV1) GoalBoundedSequencePlanRepairReviewV1 {
	t.Helper()
	v.Digest = ""
	d, e := canonicaljson.Fingerprint("yifold.goal-bounded-sequence-plan-repair.review.v1", v)
	if e != nil {
		t.Fatal(e)
	}
	v.Digest = d
	return v
}
func repairedTailAdmissionsV1(s goalRepairedTailSelectionV1) []ReviewedTaskExecutionAdmission {
	var out []ReviewedTaskExecutionAdmission
	for i := s.prefix(); i < len(s.repair.Handoff.Sequence.Candidates); i++ {
		a := s.original.Tail[i-1].Admission
		a.Anchor = s.repair.Handoff.Sequence.Candidates[i].Plan
		a.MaxModelRequests = s.caps[i-s.prefix()]
		out = append(out, a)
	}
	return out
}
func TestGoalRepairedTailV1ExactNewAuthority(t *testing.T) {
	for _, pair := range [][2]int{{2, 1}, {4, 1}, {4, 2}, {4, 3}, {8, 1}, {8, 7}} {
		r, v := repairedTailShapeFixtureV1(t, pair[0], pair[1])
		s, e := goalRepairedTailSelectionFromV1(r, v, v.OriginalGrantDigest)
		if e != nil || s.max != uint64((pair[0]-pair[1])*5-1) {
			t.Fatal("bounded suffix shape", pair, e)
		}
		now := v.OriginalExpiresAt.Add(time.Second)
		d := GoalSequenceContinuationDecisionV2{ReviewDigest: v.Digest, AcceptedAt: now, ExpiresAt: now.Add(goalContinuationTTL), Reason: "原过期之后另一明确许可"}
		ad := repairedTailAdmissionsV1(s)
		g, e := goalRepairedTailDecisionV1(s, ad, d, s.max)
		if e != nil || !validResidentDigest(g.GrantDigest) {
			t.Fatal("new grant exact", e)
		}
		body, e := canonicaljson.Marshal(g)
		if e != nil || len(body) > goalContinuationReceiptLimit {
			t.Fatal("bounded grant receipt", len(body), e)
		}
		bad := d
		bad.AcceptedAt = v.OriginalExpiresAt.Add(-time.Nanosecond)
		bad.ExpiresAt = bad.AcceptedAt.Add(goalContinuationTTL)
		if _, e = goalRepairedTailDecisionV1(s, ad, bad, s.max); e == nil {
			t.Fatal("new decision before old expiry")
		}
		bad = d
		bad.ExpiresAt = bad.ExpiresAt.Add(time.Nanosecond)
		if _, e = goalRepairedTailDecisionV1(s, ad, bad, s.max); e == nil {
			t.Fatal("new deadline broadened")
		}
		if _, e = goalRepairedTailDecisionV1(s, ad, d, s.max+1); e == nil {
			t.Fatal("extra cap admitted")
		}
		root := t.TempDir()
		base, e := os.OpenRoot(root)
		if e != nil {
			t.Fatal(e)
		}
		if e = writeResidentReceipt(base, s.grantName(), body); e != nil {
			t.Fatal(e)
		}
		pin, e := s.readGrant(base, g.GrantDigest)
		if e != nil || !reflect.DeepEqual(pin.record, g) {
			t.Fatal("exact physical new receipt", e)
		}
		if e = writeResidentReceipt(base, s.grantName(), body); e == nil {
			t.Fatal("second replacement grant overwrote slot")
		}
		changed := v
		changed.Handoff.Sequence.Candidates = append([]goalNextCandidate(nil), v.Handoff.Sequence.Candidates...)
		changed.Handoff.Sequence.Candidates[len(changed.Handoff.Sequence.Candidates)-1].Plan.DefinitionRevision++
		changed.Changes = append([]GoalSequencePlanRepairChangeV1(nil), v.Changes...)
		changed.Changes[0].CurrentPlan = changed.Handoff.Sequence.Candidates[len(changed.Handoff.Sequence.Candidates)-1].Plan
		changed = resignRepairedTailV1(t, changed)
		other, e := goalRepairedTailSelectionFromV1(r, changed, changed.OriginalGrantDigest)
		if e != nil || other.grantName() != s.grantName() {
			t.Fatal("replacement changed grant slot", e)
		}
		if _, e = other.readGrant(base, g.GrantDigest); e == nil {
			t.Fatal("different repair attributed to old new grant")
		}
		if e = os.WriteFile(filepath.Join(root, s.grantName()), append(bytes.Clone(body), ' '), 0600); e != nil {
			t.Fatal(e)
		}
		if e = pin.file.verify(base); e == nil {
			t.Fatal("changed new grant physical pin accepted")
		}
		base.Close()
	}
}
func TestGoalRepairedTailV1RejectChangedSelection(t *testing.T) {
	for _, mutate := range []func(*GoalBoundedSequencePlanRepairReviewV1){
		func(v *GoalBoundedSequencePlanRepairReviewV1) { v.OriginalGrantExpiredAtReview = false }, func(v *GoalBoundedSequencePlanRepairReviewV1) { v.OriginalStageClaimDigests = nil }, func(v *GoalBoundedSequencePlanRepairReviewV1) {
			v.Handoff.Sequence.Candidates[0].Plan.Digest = seqV2SHA("f")
		}, func(v *GoalBoundedSequencePlanRepairReviewV1) { v.Handoff.Sequence.Candidates[2].TaskID = "different" }, func(v *GoalBoundedSequencePlanRepairReviewV1) { v.Changes[0].CurrentMaxModelRequests = 6 }, func(v *GoalBoundedSequencePlanRepairReviewV1) { v.ProposedTotalMaxModelRequests++ }, func(v *GoalBoundedSequencePlanRepairReviewV1) { v.Handoff.Checkpoint.AcceptedPrefix = 1 }, func(v *GoalBoundedSequencePlanRepairReviewV1) { v.Changes = nil },
	} {
		r, v := repairedTailShapeFixtureV1(t, 4, 2)
		mutate(&v)
		v = resignRepairedTailV1(t, v)
		if _, e := goalRepairedTailSelectionFromV1(r, v, v.OriginalGrantDigest); e == nil {
			t.Fatal("modified original shape admitted", v)
		}
	}
}
func TestGoalRepairedTailV1SharedClaimChain(t *testing.T) {
	r, v := repairedTailShapeFixtureV1(t, 4, 2)
	s, e := goalRepairedTailSelectionFromV1(r, v, v.OriginalGrantDigest)
	if e != nil {
		t.Fatal(e)
	}
	at := v.OriginalExpiresAt.Add(time.Second)
	d := GoalSequenceContinuationDecisionV2{ReviewDigest: v.Digest, AcceptedAt: at, ExpiresAt: at.Add(goalContinuationTTL), Reason: "new exact grant"}
	g, e := goalRepairedTailDecisionV1(s, repairedTailAdmissionsV1(s), d, s.max)
	if e != nil {
		t.Fatal(e)
	}
	prior := ""
	for i := 2; i < 4; i++ {
		row := v.Handoff.Sequence.Candidates[i]
		c := goalRepairedTailClaimV1{Version: 1, GrantDigest: g.GrantDigest, OriginalGrantDigest: g.OriginalGrantDigest, RepairDigest: g.RepairDigest, Ordinal: i + 1, TaskID: row.TaskID, CriterionID: row.CriterionID, PreviousStageDigest: prior, Predecessor: boundedProofV3(r, i-1)}
		c.StageDigest, e = goalRepairedTailClaimDigestV1(c)
		if e != nil || !s.validClaim(g, i, prior, c) || s.claimName(i) != goalSequenceClaimNameV3(r, i) {
			t.Fatal("same shared claim shape", i, e)
		}
		bad := c
		bad.OriginalGrantDigest = seqV2SHA("f")
		bad.StageDigest, _ = goalRepairedTailClaimDigestV1(bad)
		if s.validClaim(g, i, prior, bad) {
			t.Fatal("foreign original claim")
		}
		prior = c.StageDigest
	}
}

func TestGoalRepairedTailV1PrivateGuardXORActualPhysical(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("existing physical host guard supports Darwin/Linux")
	}
	actual := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	scope := TaskScope{Workspace: actual(), StateDir: actual()}
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	scope.Workspace, scope.StateDir = control.Workspace, control.StateDir
	r, v := repairedTailShapeFixtureV1(t, 4, 2)
	review := GoalContinuationReviewV1{Next: v.Handoff, Admission: r.Tail[1].Admission, Digest: seqV2SHA("d")}
	decision := GoalContinuationDecisionV1{ReviewDigest: review.Digest, AcceptedAt: time.Now().UTC(), Reason: "physical guard XOR"}
	body := []byte(`{"test":"private-proof-choice"}`)
	guard, e := pinGoalContinuationGuardV1(control, review, decision, body)
	if e != nil {
		t.Fatal(e)
	}
	defer guard.close()
	base, e := control.OpenRuntimeHostControlBase(true)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	if e = writeResidentReceipt(base, goalContinuationClaimNameV1(review), body); e != nil {
		t.Fatal(e)
	}
	if e = guard.pinClaim(base); e != nil {
		t.Fatal(e)
	}
	if !freshGoalContinuationV1(decision) || !control.ResidentHostOriginalDirectories(guard.workspace, guard.state) || guard.claimInfo == nil || guard.baseInfo == nil {
		t.Fatal("physical common guard setup invalid")
	}
	for _, choice := range []struct{ v2, v3, tail bool }{{true, true, false}, {true, false, true}, {false, true, true}, {true, true, true}} {
		guard.sequenceV2, guard.sequenceV3, guard.repairedTail = nil, nil, nil
		if choice.v2 {
			guard.sequenceV2 = &goalSequenceStageProofV2{}
		}
		if choice.v3 {
			guard.sequenceV3 = &goalSequenceStageProofV3{}
		}
		if choice.tail {
			guard.repairedTail = &goalRepairedTailStageProofV1{}
		}
		if e = guard.verify(t.Context(), Service{}, scope); !errors.Is(e, ErrTaskConflict) {
			t.Fatal("mixed private proof guard accepted", choice, e)
		}
	}
}
