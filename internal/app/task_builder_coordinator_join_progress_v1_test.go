package app

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func TestBuilderJoinProgressPreservesPriorAndCurrentOnlyV1(t *testing.T) {
	at := time.Now().UTC()
	prior, e := task.New("sha256:"+strings.Repeat("a", 64), task.Definition{Goal: "Original goal", Acceptance: []string{"Original criterion"}}, at)
	if e != nil {
		t.Fatal(e)
	}
	prior.Progress = task.Progress{Summary: "Original user text", Remaining: []string{"Original criterion"}}
	answer := "Observed east=31; west=27"
	src := BuilderAgentParallelAcceptedHandoffSourceV1{Join: workflow.BuilderAgentParallelAnswerProofV1{AnswerBytes: int64(len(answer)), AnswerDigest: workflow.BuilderAgentParallelGoalDigestV1(answer)}}
	handoff, e := buildBuilderParallelAcceptedHandoffV1(src, answer)
	if e != nil {
		t.Fatal(e)
	}
	summary, e := builderJoinProgressSummaryV1(prior, handoff)
	if e != nil || summary != prior.Progress.Summary+"\n\n"+handoff.TaskProgressSummary {
		t.Fatal(summary, e)
	}
	large := prior
	large.Progress.Summary = strings.Repeat("x", 8192)
	if _, e = builderJoinProgressSummaryV1(large, handoff); e == nil {
		t.Fatal("truncation or overflow accepted")
	}
	closed := prior
	closed.State = task.Completed
	if _, e = builderJoinProgressSummaryV1(closed, handoff); e == nil {
		t.Fatal("terminal Task accepted")
	}
	changed := handoff
	changed.Authorization = "execute"
	if _, e = builderJoinProgressSummaryV1(prior, changed); e == nil {
		t.Fatal("extra authority accepted")
	}
	v := TaskBuilderJoinProgressReviewV1{PriorTask: prior, NextSummary: summary, ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	largeReview := v
	largeReview.PriorTask.Progress.Remaining = make([]string, 16)
	for i := range largeReview.PriorTask.Progress.Remaining {
		largeReview.PriorTask.Progress.Remaining[i] = strings.Repeat("x", 8192)
	}
	if taskBuilderJoinProgressReviewBoundedV1(largeReview) || !taskBuilderJoinProgressReviewBoundedV1(v) {
		t.Fatal("review exceeds strict file reader bound")
	}
	if got := builderJoinProgressObservedV1(v, prior, false); got.Status != "unconfirmed" {
		t.Fatal(got)
	}
	current := prior
	current.Revision++
	current.UpdatedAt = at
	current.Progress.Summary = summary
	if got := builderJoinProgressObservedV1(v, current, false); got.Status != "recorded_current_revision" || got.SummaryDigest == "" {
		t.Fatal(got)
	}
	if got := builderJoinProgressObservedV1(v, current, true); got.Status != "unconfirmed" {
		t.Fatal(got)
	}
	old := current
	old.UpdatedAt = at.Add(-time.Second)
	if got := builderJoinProgressObservedV1(v, old, false); got.Status != "unconfirmed" {
		t.Fatal(got)
	}
	current.Revision++
	if got := builderJoinProgressObservedV1(v, current, false); got.Status != "present_current_only" || got.SummaryDigest != "" {
		t.Fatal(got)
	}
}

// Actual cold-only readers must neither manufacture sidecars nor accept a
// nonempty WAL. Physical alias/foreign mode guards stay separate from SQLite.
func TestBuilderJoinProgressCheckpointedReadersV1(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("native private file identity unavailable")
	}
	ctx := t.Context()
	dir := t.TempDir()
	jp := filepath.Join(dir, "runs.db")
	wp := filepath.Join(dir, "workflow.db")
	j, e := journalsqlite.Open(jp)
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	w, e := workflowsqlite.Open(wp)
	if e != nil {
		t.Fatal(e)
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{jp, wp} {
		pin, e := os.Lstat(path)
		if e != nil {
			t.Fatal(e)
		}
		raw, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, e = os.Lstat(path + suffix); !os.IsNotExist(e) {
				t.Fatal("fresh closed actual DB has unexpected sidecar", suffix, e)
			}
		}
		open := func() error {
			if path == jp {
				j, e := journalsqlite.OpenBuilderJoinColdV1(ctx, path, pin)
				if e != nil {
					return e
				}
				return j.Close()
			}
			w, e := workflowsqlite.OpenBuilderJoinColdV1(ctx, path, pin)
			if e != nil {
				return e
			}
			return w.Close()
		}
		if e = open(); e != nil {
			t.Fatal("exact checkpointed database", e)
		}
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, e = os.Lstat(path + suffix); !os.IsNotExist(e) {
				t.Fatal("immutable read created sidecar", suffix, e)
			}
		}
		if e = os.WriteFile(path+"-wal", []byte("synthetic nonempty WAL must not be ignored"), 0600); e != nil {
			t.Fatal(e)
		}
		if e = open(); e == nil {
			t.Fatal("nonempty WAL accepted")
		}
		if e = os.Remove(path + "-wal"); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path+"-journal", nil, 0600); e != nil {
			t.Fatal(e)
		}
		if e = open(); e == nil {
			t.Fatal("rollback journal accepted")
		}
		if e = os.Remove(path + "-journal"); e != nil {
			t.Fatal(e)
		}
		after, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(raw, after) {
			t.Fatal("original DB changed", e)
		}
	}
	p := filepath.Join(dir, "history-identity")
	if e = os.WriteFile(p, []byte("synthetic"), 0644); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(p, 0644); e != nil {
		t.Fatal(e)
	}
	i, e := os.Lstat(p)
	if e != nil || !builderJoinProgressHistoricalInfoV1(i) {
		t.Fatal("known readonly0644", e)
	}
	link := filepath.Join(dir, "link")
	if e = os.Link(p, link); e != nil {
		t.Fatal(e)
	}
	i, e = os.Lstat(p)
	if e != nil || builderJoinProgressHistoricalInfoV1(i) {
		t.Fatal("hardlink accepted", e)
	}
	if e = os.Remove(link); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(p, 0666); e != nil {
		t.Fatal(e)
	}
	i, e = os.Lstat(p)
	if e != nil || builderJoinProgressHistoricalInfoV1(i) {
		t.Fatal("writable outsider mode accepted", e)
	}
}

func TestBuilderJoinProgressB110HumanNoteSummary(t *testing.T) {
	at := time.Now().UTC()
	w := "sha256:" + strings.Repeat("a", 64)
	prior, e := task.New(w, task.Definition{Goal: "Original research goal", Acceptance: []string{"Independent fixed Program still pending"}}, at)
	if e != nil {
		t.Fatal(e)
	}
	prior.Progress = task.Progress{Summary: "Prior work", Remaining: []string{"Independent fixed Program still pending"}}
	answer := "Model observation: unverified assertion."
	note := "Original reviewer correction: assertion needs verification."
	d := workflow.BuilderAgentParallelHumanDecisionV1{JoinClaimHash: strings.Repeat("b", 64), Join: workflow.BuilderAgentParallelAnswerProofV1{StepID: "join", RunID: domain.NewRunID(), Sequence: 9, EventHash: strings.Repeat("c", 64), AnswerDigest: workflow.BuilderAgentParallelGoalDigestV1(answer), AnswerBytes: int64(len(answer))}, HumanStepID: "human", Decision: "accepted", Actor: "human", Note: note, ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	d.ReviewDigest, e = workflow.BuilderAgentParallelHumanReviewDigestV1(w, d)
	if e != nil {
		t.Fatal(e)
	}
	src := BuilderAgentParallelAcceptedHandoffSourceV1{WorkspaceHash: w, WorkflowID: workflow.ID("synthetic-workflow"), LaunchID: "synthetic-launch", RootClaimHash: strings.Repeat("d", 64), JoinClaimHash: d.JoinClaimHash, DecisionHeadHash: strings.Repeat("e", 64), DecisionReviewDigest: d.ReviewDigest, Join: d.Join}
	with, e := buildBuilderParallelAcceptedHandoffWithOptionsV1(src, answer, &d, BuilderAgentParallelAcceptedHandoffOptionsV1{IncludeHumanReviewNote: true})
	if e != nil {
		t.Fatal(e)
	}
	summary, e := builderJoinProgressSummaryV1(prior, with)
	if e != nil || summary != prior.Progress.Summary+"\n\n"+with.TaskProgressSummary || !strings.Contains(summary, note) || !strings.Contains(summary, answer) {
		t.Fatal("corrected research progress not representable", e)
	}
}

func TestBuilderJoinProgressB110FrozenModeAndPrior(t *testing.T) {
	at := time.Now().UTC()
	w := "sha256:" + strings.Repeat("a", 64)
	prior, e := task.New(w, task.Definition{Goal: "Original research goal", Criteria: []contract.AcceptanceCriterion{{ID: "fixed-program", Statement: "Independent Program must pass", Required: true, Checks: []string{"verify"}}}}, at)
	if e != nil {
		t.Fatal(e)
	}
	prior.Progress.Summary = "Prior user text"
	acceptance, found, e := prior.Definition.Contract()
	if e != nil || !found {
		t.Fatal(e)
	}
	priorDigest, e := canonicaljson.Fingerprint("yifold.task.coordinator-source.v1", prior)
	if e != nil {
		t.Fatal(e)
	}
	answer := "Original untrusted answer."
	note := "Original human correction, verification still pending."
	d := workflow.BuilderAgentParallelHumanDecisionV1{JoinClaimHash: strings.Repeat("b", 64), Join: workflow.BuilderAgentParallelAnswerProofV1{StepID: "join", RunID: domain.NewRunID(), Sequence: 9, EventHash: strings.Repeat("c", 64), AnswerDigest: workflow.BuilderAgentParallelGoalDigestV1(answer), AnswerBytes: int64(len(answer))}, HumanStepID: "human", Decision: "accepted", Actor: "human", Note: note, ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	d.ReviewDigest, e = workflow.BuilderAgentParallelHumanReviewDigestV1(w, d)
	if e != nil {
		t.Fatal(e)
	}
	src := BuilderAgentParallelAcceptedHandoffSourceV1{WorkspaceHash: w, WorkflowID: workflow.ID("synthetic-workflow"), LaunchID: "synthetic-launch", RootClaimHash: strings.Repeat("d", 64), JoinClaimHash: d.JoinClaimHash, DecisionHeadHash: strings.Repeat("e", 64), DecisionReviewDigest: d.ReviewDigest, Join: d.Join}
	legacy, e := buildBuilderParallelAcceptedHandoffV1(src, answer)
	if e != nil {
		t.Fatal(e)
	}
	legacyOption, e := buildBuilderParallelAcceptedHandoffWithOptionsV1(src, answer, &d, BuilderAgentParallelAcceptedHandoffOptionsV1{})
	if e != nil || !reflect.DeepEqual(legacy, legacyOption) {
		t.Fatal("old handoff bytes/shape changed", e)
	}
	corrected, e := buildBuilderParallelAcceptedHandoffWithOptionsV1(src, answer, &d, BuilderAgentParallelAcceptedHandoffOptionsV1{IncludeHumanReviewNote: true})
	if e != nil {
		t.Fatal(e)
	}
	synthetic := func(v string) string { return workflow.BuilderAgentParallelGoalDigestV1(v) }
	save := TaskBuilderCoordinatorSaveReviewV1{
		Original: TaskBuilderCoordinatorCandidateV1{
			Source:          TaskBuilderCoordinatorReviewV1{ScopeDigest: synthetic("scope"), TaskDigest: priorDigest, TaskID: prior.ID, TaskRevision: prior.Revision, WorkspaceHash: w, Goal: prior.Definition.Goal, AcceptanceDigest: acceptance.Digest, Criteria: acceptance.Criteria},
			Candidate:       BuilderAgentDraftCandidate{Review: workflow.ReviewedBuilderDraft{Digest: synthetic("draft")}},
			CandidateDigest: synthetic("candidate"),
		},
		SourceReceiptDigest: synthetic("source receipt"), DraftID: "fixture-draft", Revision: 1, SaveReviewDigest: synthetic("saved review"),
	}
	freeze := func(h BuilderAgentParallelAcceptedHandoffV1) TaskBuilderJoinProgressReviewV1 {
		t.Helper()
		s, err := builderJoinProgressSummaryV1(prior, h)
		if err != nil {
			t.Fatal(err)
		}
		v := TaskBuilderJoinProgressReviewV1{Mode: builderJoinProgressModeV1, ReviewOnly: true, Authorization: "none", ScopeDigest: save.Original.Source.ScopeDigest, SaveReviewDigest: save.SaveReviewDigest, CandidateDigest: save.Original.CandidateDigest, SourceReceiptDigest: save.SourceReceiptDigest, DraftID: save.DraftID, DraftRevision: save.Revision, DraftDigest: save.Original.Candidate.Review.Digest, PriorTask: prior, Handoff: h, IncludeHumanReviewNote: h.IncludeHumanReviewNote, NextSummary: s, ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano)}
		v.ReviewDigest, err = taskBuilderJoinProgressDigestV1(v)
		if err != nil || !taskBuilderJoinProgressReviewValidV1(v, save, v.ReviewDigest, true) {
			t.Fatal("original progress mode invalid", err)
		}
		return v
	}
	old, v := freeze(legacy), freeze(corrected)
	if old.ReviewDigest == v.ReviewDigest || old.NextSummary == v.NextSummary || !strings.Contains(v.NextSummary, note) || strings.Contains(old.NextSummary, note) {
		t.Fatal("review marker not distinct")
	}
	raw, e := canonicaljson.Marshal(old)
	if e != nil || bytes.Contains(raw, []byte("include_human_review_note")) {
		t.Fatal("old marker no longer omitted", e)
	}
	if _, e = builderJoinProgressSummaryV1(prior, BuilderAgentParallelAcceptedHandoffV1{ReviewOnly: true, Authorization: "none", Status: "reviewed_input_only", IncludeHumanReviewNote: true, Source: legacy.Source, TaskProgressSummary: legacy.TaskProgressSummary, SummaryDigest: legacy.SummaryDigest, SummaryBytes: legacy.SummaryBytes}); e == nil {
		t.Fatal("new mode accepts old prefix")
	}
	for _, mutate := range []func(*TaskBuilderJoinProgressReviewV1){
		func(x *TaskBuilderJoinProgressReviewV1) { x.IncludeHumanReviewNote = false },
		func(x *TaskBuilderJoinProgressReviewV1) { x.Handoff.IncludeHumanReviewNote = false },
		func(x *TaskBuilderJoinProgressReviewV1) {
			x.NextSummary = strings.Replace(x.NextSummary, note, "changed note", 1)
		},
		func(x *TaskBuilderJoinProgressReviewV1) { x.Handoff = legacy },
	} {
		bad := v
		mutate(&bad)
		bad.ReviewDigest, e = taskBuilderJoinProgressDigestV1(bad)
		if e != nil || taskBuilderJoinProgressReviewValidV1(bad, save, bad.ReviewDigest, true) {
			t.Fatal("tampered mode/summary accepted after rehash", e)
		}
	}
	// 两模式共用原 prior revision/digest；第一次明确更新后，另一模式原审阅不获新授权。
	current := prior
	current.Revision++
	current.UpdatedAt = at
	current.Progress.Summary = v.NextSummary
	if taskBuilderJoinProgressPriorV1(current, save.Original.Source) {
		t.Fatal("prior selection reused after update")
	}
	if current.State != task.Active || current.Completion != nil || current.WorkflowBinding != nil || !reflect.DeepEqual(current.Progress.Remaining, prior.Progress.Remaining) {
		t.Fatal("progress implies acceptance or changes pending Program")
	}
	if got := builderJoinProgressObservedV1(v, current, false); got.Status != "recorded_current_revision" || got.SummaryDigest == "" {
		t.Fatal(got)
	}
	if got := builderJoinProgressObservedV1(old, current, false); got.Status != "unconfirmed" || got.SummaryDigest != "" {
		t.Fatal("other mode incorrectly attributed", got)
	}
	// 与原有用户摘要合计超过 8192 时拒绝，不删原文或人工备注。
	large := prior
	large.Progress.Summary = strings.Repeat("x", BuilderAgentParallelAcceptedHandoffMaxBytesV1-len(corrected.TaskProgressSummary))
	if _, e = builderJoinProgressSummaryV1(large, corrected); e == nil {
		t.Fatal("overflow accepted or silently truncated")
	}
}
