package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

func boundedSequenceFixtureV3(t *testing.T, n int) GoalSequenceContinuationReviewV3 {
	t.Helper()
	old := seqV2FixtureReview(t)
	r := GoalSequenceContinuationReviewV3{Version: 3, ReviewOnly: true, ScopeDigest: old.ScopeDigest, GoalDigest: old.GoalDigest, Original: old.Original, First: old.First, FirstChildCriterionID: old.FirstChildCriterionID, FirstMaxModelRequests: 5, TotalMaxModelRequests: uint64(n) * 5}
	r.Original.Sequence.Candidates = nil
	r.Original.Checkpoint.Total = n
	for i := range n {
		name := string(rune('a' + i))
		c := goalNextCandidate{TaskID: TaskID("task_" + name), CriterionID: name, Plan: TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 1, Digest: seqV2SHA("a")}}
		r.Original.Sequence.Candidates = append(r.Original.Sequence.Candidates, c)
		if i == 0 {
			continue
		}
		item := GoalSequenceTailItemV2{Ordinal: i + 1, TaskID: c.TaskID, CriterionID: name, ChildCriterionID: name}
		item.Admission.TaskID = c.TaskID
		item.Admission.Anchor = c.Plan
		item.Admission.MaxModelRequests = 5
		item.Admission.ConfigFingerprint = seqV2SHA("f")
		r.Tail = append(r.Tail, item)
	}
	return resignBoundedV3(t, r)
}
func resignBoundedV3(t *testing.T, r GoalSequenceContinuationReviewV3) GoalSequenceContinuationReviewV3 {
	t.Helper()
	d, e := goalSequenceContinuationDigestV3(r)
	if e != nil {
		t.Fatal(e)
	}
	r.Digest = d
	return r
}
func TestGoalBoundedSequenceV3ExactCountAndBudget(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 8, 9} {
		r := boundedSequenceFixtureV3(t, n)
		if goalSequenceReviewValidV3(r) != (n >= 2 && n <= 8) {
			t.Fatal("wrong bounded length", n)
		}
	}
	for _, change := range []func(*GoalSequenceContinuationReviewV3){
		func(r *GoalSequenceContinuationReviewV3) { r.TotalMaxModelRequests-- },
		func(r *GoalSequenceContinuationReviewV3) { r.TotalMaxModelRequests++ },
		func(r *GoalSequenceContinuationReviewV3) { r.Tail[0].Admission.MaxModelRequests = 0 },
		func(r *GoalSequenceContinuationReviewV3) { r.Tail[0].Admission.MaxModelRequests = ^uint64(0) },
		func(r *GoalSequenceContinuationReviewV3) { r.FirstMaxModelRequests = 0 },
		func(r *GoalSequenceContinuationReviewV3) { r.Original.Checkpoint.Total = 3 },
		func(r *GoalSequenceContinuationReviewV3) { r.Original.Checkpoint.AcceptedPrefix = 1 },
		func(r *GoalSequenceContinuationReviewV3) {
			r.Tail[1].TaskID = r.Tail[0].TaskID
			r.Original.Sequence.Candidates[2].TaskID = r.Tail[0].TaskID
		},
		func(r *GoalSequenceContinuationReviewV3) {
			r.Tail[1].CriterionID = r.Tail[0].CriterionID
			r.Original.Sequence.Candidates[2].CriterionID = r.Tail[0].CriterionID
		},
		func(r *GoalSequenceContinuationReviewV3) { r.Tail[1].Admission.ConfigFingerprint = seqV2SHA("a") },
	} {
		r := boundedSequenceFixtureV3(t, 4)
		change(&r)
		if goalSequenceReviewValidV3(resignBoundedV3(t, r)) {
			t.Fatal("review drift admitted")
		}
	}
	r := boundedSequenceFixtureV3(t, 2)
	r.FirstMaxModelRequests = 1
	r.Tail[0].Admission.MaxModelRequests = taskDeliverySelectionMaxJSInteger - 1
	r.TotalMaxModelRequests = taskDeliverySelectionMaxJSInteger
	if !goalSequenceReviewValidV3(resignBoundedV3(t, r)) {
		t.Fatal("exact finite subtraction upper boundary")
	}
	r.TotalMaxModelRequests++
	if goalSequenceReviewValidV3(resignBoundedV3(t, r)) {
		t.Fatal("overflow accepted")
	}
}
func boundedProofV3(r GoalSequenceContinuationReviewV3, i int) goalSequenceAcceptedProofV2 {
	c := r.Original.Sequence.Candidates[i]
	source := r.First
	if i > 0 {
		source = GoalSequenceSourceAnchorV2{TaskID: c.TaskID, ActiveRevision: 3, WorkflowID: workflow.ID("wf_" + string(c.TaskID)), BindingDigest: seqV2SHA("d"), WorkerRunID: domain.RunID("run_" + string(c.TaskID)), WorkerCreationEventID: "event_" + string(c.TaskID), WorkerCreationEventHash: strings.Repeat("e", 64)}
	}
	return goalSequenceAcceptedProofV2{Source: source, ChildCriterionID: r.child(i), TaskDigest: seqV2SHA("a"), WorkflowSequence: 10, WorkflowHead: strings.Repeat("b", 64), Runs: [3]goalSequenceRunAnchorV2{{RunID: source.WorkerRunID, Sequence: 9, EventHash: strings.Repeat("c", 64)}, {RunID: domain.RunID("program_" + string(c.TaskID)), Sequence: 9, EventHash: strings.Repeat("d", 64)}, {RunID: domain.RunID("review_" + string(c.TaskID)), Sequence: 9, EventHash: strings.Repeat("e", 64)}}}
}
func TestGoalBoundedSequenceV3PhysicalChainAndLegacyNamespace(t *testing.T) {
	r := boundedSequenceFixtureV3(t, 8)
	old := seqV2FixtureReview(t)
	gn, an := goalSequenceGrantNamesV3(r)
	og, oa := goalSequenceGrantNamesV2(old)
	if gn != og || an != oa || goalSequenceClaimNameV3(r, 1) != goalSequenceClaimNameV2(old, 1) || goalSequenceClaimNameV3(r, 2) != goalSequenceClaimNameV2(old, 2) {
		t.Fatal("shared original grant/criterion namespace changed")
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	d := GoalSequenceContinuationDecisionV2{ReviewDigest: r.Digest, AcceptedAt: at, ExpiresAt: at.Add(goalContinuationTTL), Reason: "原有限序列"}
	rec, e := goalSequenceGrantDecisionV3(r, d)
	if e != nil {
		t.Fatal(e)
	}
	if v, e := GoalSequenceContinuationGrantDigestV3(r, d); e != nil || v != rec.GrantDigest {
		t.Fatal("exact history digest", e)
	}
	altered := d
	altered.ExpiresAt = altered.ExpiresAt.Add(time.Nanosecond)
	if _, e = GoalSequenceContinuationGrantDigestV3(r, altered); e == nil {
		t.Fatal("renewed deadline")
	}
	path := t.TempDir()
	base, e := os.OpenRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	body, e := canonicaljson.Marshal(rec)
	if e != nil {
		t.Fatal(e)
	}
	if e = writeResidentReceipt(base, gn, body); e != nil {
		t.Fatal(e)
	}
	pin, e := goalSequenceReadGrantV3(base, r, rec.GrantDigest)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = goalSequenceReadGrantV2(base, old, rec.GrantDigest); e == nil {
		t.Fatal("legacy V2 accepted V3 receipt")
	}
	var prior []goalSequenceStagePinV3
	var prefix []goalSequenceAcceptedProofV2
	for i := 1; i <= len(r.Tail); i++ {
		item := r.Tail[i-1]
		claim := goalSequenceStageClaimV3{Version: 3, GrantDigest: rec.GrantDigest, ReviewDigest: r.Digest, Ordinal: i + 1, TaskID: item.TaskID, CriterionID: item.CriterionID, Decision: d, PreviousStageDigest: goalSequencePreviousV3(prior), Predecessor: boundedProofV3(r, i-1)}
		claim.StageDigest, e = goalSequenceStageDigestV3(claim)
		if e != nil || !goalSequenceStageClaimValidV3(r, pin, i, claim.PreviousStageDigest, claim) {
			t.Fatal("valid chain shape rejected", i, e)
		}
		bad := claim
		bad.PreviousStageDigest = seqV2SHA("f")
		bad.StageDigest, _ = goalSequenceStageDigestV3(bad)
		if goalSequenceStageClaimValidV3(r, pin, i, claim.PreviousStageDigest, bad) {
			t.Fatal("foreign previous claim accepted", i)
		}
		raw, e := canonicaljson.Marshal(claim)
		if e != nil || len(raw) > goalContinuationReceiptLimit {
			t.Fatal("unbounded receipt", len(raw), e)
		}
		name := goalSequenceClaimNameV3(r, i)
		if e = writeResidentReceipt(base, name, raw); e != nil {
			t.Fatal(e)
		}
		fi, e := base.Lstat(name)
		if e != nil {
			t.Fatal(e)
		}
		prior = append(prior, goalSequenceStagePinV3{file: goalSequenceFilePinV2{Name: name, Raw: raw, Info: fi}, claim: claim})
		prefix = append(prefix, claim.Predecessor)
		if e = goalSequencePriorPinsV3(base, r, pin, prior, prefix); e != nil {
			t.Fatal("actual original physical chain failed", i, e)
		}
	}
	// Same path/inode but changed bytes must not allow future dispatch.
	first := prior[0].file
	if e = os.WriteFile(filepath.Join(path, first.Name), append(bytes.Clone(first.Raw), ' '), 0600); e != nil {
		t.Fatal(e)
	}
	if e = goalSequencePriorPinsV3(base, r, pin, prior, prefix); e == nil {
		t.Fatal("old receipt changed yet chain verified")
	}
}

func TestGoalBoundedSequenceV3FrozenCallerSlices(t *testing.T) {
	r := boundedSequenceFixtureV3(t, 4)
	frozen, e := freezeGoalSequenceReviewV3(r)
	if e != nil {
		t.Fatal(e)
	}
	r.Tail[0].TaskID = "other"
	r.Original.Sequence.Candidates[0].TaskID = "other"
	if !goalSequenceReviewValidV3(frozen) || frozen.Tail[0].TaskID == "other" || frozen.Original.Sequence.Candidates[0].TaskID == "other" {
		t.Fatal("caller mutable slice changed original permission")
	}
	if _, e = freezeGoalSequenceReviewV3(r); e == nil {
		t.Fatal("modified review frozen as authorized")
	}
}
