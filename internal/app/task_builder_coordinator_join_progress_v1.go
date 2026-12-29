// 明确审阅原已接受 Join 仅补充同一普通 Task 的当前进展，不产生执行授权。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
)

const builderJoinProgressModeV1 = "task_bound_accepted_join_progress_v1"

// TaskBuilderJoinProgressOptionsV1 只选择是否一并审阅原人工备注。
type TaskBuilderJoinProgressOptionsV1 struct {
	IncludeHumanReviewNote bool
}

type TaskBuilderJoinProgressReviewV1 struct {
	Mode                   string                                `json:"mode"`
	ReviewOnly             bool                                  `json:"review_only"`
	Authorization          string                                `json:"authorization"`
	ScopeDigest            string                                `json:"scope_digest"`
	SaveReviewDigest       string                                `json:"save_review_digest"`
	CandidateDigest        string                                `json:"candidate_digest"`
	SourceReceiptDigest    string                                `json:"source_receipt_digest"`
	DraftID                string                                `json:"draft_id"`
	DraftRevision          uint64                                `json:"draft_revision"`
	DraftDigest            string                                `json:"draft_digest"`
	PriorTask              Task                                  `json:"prior_task"`
	Handoff                BuilderAgentParallelAcceptedHandoffV1 `json:"handoff"`
	IncludeHumanReviewNote bool                                  `json:"include_human_review_note,omitempty"`
	NextSummary            string                                `json:"next_summary"`
	ReviewedAt             string                                `json:"reviewed_at"`
	ValidUntil             string                                `json:"valid_until"`
	ReviewDigest           string                                `json:"review_digest"`
}

type TaskBuilderJoinProgressViewV1 struct {
	Status        string `json:"status"`
	TaskID        TaskID `json:"task_id"`
	Revision      uint64 `json:"revision,omitempty"`
	State         string `json:"state,omitempty"`
	ReviewDigest  string `json:"review_digest"`
	SummaryDigest string `json:"summary_digest,omitempty"`
	Authorization string `json:"authorization"`
}

func taskBuilderJoinProgressDigestV1(v TaskBuilderJoinProgressReviewV1) (string, error) {
	v.ReviewDigest = ""
	return canonicaljson.Fingerprint("yifold.task-builder.accepted-join-progress-review.v1", v)
}
func builderJoinProgressTextV1(s string) bool {
	return utf8.ValidString(s) && strings.TrimSpace(s) == s && string(contract.Redact([]byte(s))) == s && len(s) <= BuilderAgentParallelAcceptedHandoffMaxBytesV1
}
func builderJoinProgressSummaryV1(prior Task, handoff BuilderAgentParallelAcceptedHandoffV1) (string, error) {
	if prior.State != task.Active || prior.SchemaVersion != task.SchemaVersion || prior.WorkflowBinding != nil || prior.Completion != nil || prior.Definition.IssueSource != nil || prior.GoalAggregateAcceptance != nil || prior.WorkerDecisionThroughReviewAcceptance != nil || prior.ValidateSchema() != nil || prior.Revision < 1 || prior.Revision >= 1<<53-1 || !builderJoinProgressTextV1(prior.Progress.Summary) || !handoff.ReviewOnly || handoff.Authorization != "none" || handoff.Status != "reviewed_input_only" || !strings.HasPrefix(handoff.TaskProgressSummary, builderAcceptedHandoffPrefixForV1(handoff.IncludeHumanReviewNote)) || handoff.SummaryBytes != int64(len(handoff.TaskProgressSummary)) || handoff.SummaryDigest != workflow.BuilderAgentParallelGoalDigestV1(handoff.TaskProgressSummary) || !builderJoinProgressTextV1(handoff.TaskProgressSummary) {
		return "", ErrTaskConflict
	}
	summary := handoff.TaskProgressSummary
	if prior.Progress.Summary != "" {
		summary = prior.Progress.Summary + "\n\n" + summary
	}
	next := prior
	if !builderJoinProgressTextV1(summary) || next.RecordProgress(task.Progress{Summary: summary, Remaining: prior.Progress.Remaining}) != nil || next.Progress.Summary != summary || !slices.Equal(next.Progress.Remaining, prior.Progress.Remaining) {
		return "", ErrTaskConflict
	}
	return summary, nil
}
func taskBuilderJoinProgressPriorV1(prior Task, source TaskBuilderCoordinatorReviewV1) bool {
	dg, e := canonicaljson.Fingerprint("yifold.task.coordinator-source.v1", prior)
	acceptance, found, ae := prior.Definition.Contract()
	return e == nil && ae == nil && found && dg == source.TaskDigest && prior.ID == source.TaskID && prior.Revision == source.TaskRevision && prior.WorkspaceHash == source.WorkspaceHash && prior.Definition.Goal == source.Goal && acceptance.Digest == source.AcceptanceDigest && reflect.DeepEqual(acceptance.Criteria, source.Criteria)
}

// Match the existing strict review-file reader's 128 KiB input bound,
// including the CLI NDJSON newline. Never preview an unusable confirmation.
func taskBuilderJoinProgressReviewBoundedV1(v TaskBuilderJoinProgressReviewV1) bool {
	raw, e := json.Marshal(v)
	return e == nil && len(raw)+1 <= 128*1024
}
func taskBuilderJoinProgressReviewValidV1(v TaskBuilderJoinProgressReviewV1, save TaskBuilderCoordinatorSaveReviewV1, expected string, fresh bool) bool {
	dg, e := taskBuilderJoinProgressDigestV1(v)
	summary, se := builderJoinProgressSummaryV1(v.PriorTask, v.Handoff)
	return e == nil && se == nil && v.IncludeHumanReviewNote == v.Handoff.IncludeHumanReviewNote && taskBuilderJoinProgressReviewBoundedV1(v) && contract.ValidEvidenceDigest(expected) && v.ReviewDigest == expected && dg == expected && v.Mode == builderJoinProgressModeV1 && v.ReviewOnly && v.Authorization == "none" && v.ScopeDigest == save.Original.Source.ScopeDigest && v.SaveReviewDigest == save.SaveReviewDigest && v.CandidateDigest == save.Original.CandidateDigest && v.SourceReceiptDigest == save.SourceReceiptDigest && v.DraftID == save.DraftID && v.DraftRevision == save.Revision && v.DraftDigest == save.Original.Candidate.Review.Digest && taskBuilderJoinProgressPriorV1(v.PriorTask, save.Original.Source) && summary == v.NextSummary && v.Handoff.Source.WorkspaceHash == save.Original.Source.WorkspaceHash && taskCoordinatorSaveTimeV1(v.ReviewedAt, v.ValidUntil, time.Now().UTC(), fresh)
}

// ReadTaskBuilderJoinProgressReviewFileV1 只接受严格显式原审阅文件；无当前模型配置。
func ReadTaskBuilderJoinProgressReviewFileV1(path, expected string) (TaskBuilderJoinProgressReviewV1, error) {
	return readTaskCoordinatorSaveFileV1(path, expected, func(v TaskBuilderJoinProgressReviewV1) string { return v.ReviewDigest })
}

type builderJoinProgressProofV1 struct {
	h                      *taskCoordinatorSaveHandleV1
	scope                  TaskScope
	saved                  TaskBuilderCoordinatorSaveReviewV1
	body                   []byte
	taskInfo               os.FileInfo
	histories              map[string]os.FileInfo
	saveClaim, saveReceipt taskCoordinatorSavePinnedRecordV1
}

func openBuilderJoinProgressProofV1(ctx context.Context, input TaskScope, requested TaskBuilderCoordinatorSaveReviewV1, expected string) (*builderJoinProgressProofV1, error) {
	save, body, e := normalizeTaskCoordinatorSaveReviewV1(requested, expected, false)
	if e != nil {
		return nil, e
	}
	s, scope, e := taskCoordinatorSaveScopeV1(ctx, input, save.Original)
	if e != nil {
		return nil, e
	}
	h, e := openTaskCoordinatorSaveV1(ctx, s, save.Original)
	if e != nil {
		return nil, e
	}
	fail := func(e error) (*builderJoinProgressProofV1, error) { return nil, errors.Join(e, h.close()) }
	p := &builderJoinProgressProofV1{h: h, scope: scope, saved: save, body: body, histories: map[string]os.FileInfo{}}
	claim, result := h.names()
	p.saveClaim, e = taskCoordinatorSaveReadRecordV1(h.sends, claim)
	if e != nil {
		return fail(e)
	}
	p.saveReceipt, e = taskCoordinatorSaveReadRecordV1(h.sends, result)
	if e != nil {
		return fail(e)
	}
	p.taskInfo, e = h.anchor.privateFile("tasks.db", false)
	if e != nil {
		return fail(e)
	}
	for _, name := range []string{"runs.db", "workflow.db", taskCoordinatorBuilderDBV1} {
		i, e := p.historicalFile(name, false)
		if e != nil {
			return fail(fmt.Errorf("historical database metadata: %w", ErrTaskConflict))
		}
		p.histories[name] = i
		if name != taskCoordinatorBuilderDBV1 {
			for _, suffix := range []string{"-wal", "-shm", "-journal"} {
				side := name + suffix
				i, e = p.historicalFile(side, true)
				if e != nil {
					return fail(fmt.Errorf("historical database sidecar metadata: %w", ErrTaskConflict))
				}
				if i != nil && (suffix == "-journal" || suffix == "-wal" && i.Size() != 0) {
					return fail(ErrTaskConflict)
				}
				p.histories[side] = i
			}
		}
	}
	return p, nil
}

// Only fixed journal/workflow DB and sidecar names reach this helper.
// Literal geometry and the private leaf remain anchored across each sample.
func (p *builderJoinProgressProofV1) historicalFile(name string, optional bool) (os.FileInfo, error) {
	if name == taskCoordinatorBuilderDBV1 {
		return p.h.anchor.privateFile(name, false)
	}
	if !p.h.anchor.current() {
		return nil, ErrTaskConflict
	}
	leaf := p.h.anchor.leaf()
	found, e := taskCoordinatorSaveLiteralV1(leaf, name)
	if e != nil {
		return nil, e
	}
	if !found && optional && taskCoordinatorSaveAbsentV1(leaf, name) {
		return nil, nil
	}
	info, e := leaf.Lstat(name)
	if !found || e != nil || !builderJoinProgressHistoricalInfoV1(info) || !p.h.anchor.current() {
		return nil, ErrTaskConflict
	}
	return info, nil
}
func (p *builderJoinProgressProofV1) stable(ctx context.Context) bool {
	if p.h.verifySource(ctx) != nil || !p.saveClaim.same(p.h.sends) || !p.saveReceipt.same(p.h.sends) || !p.h.anchor.fileCurrent("tasks.db", p.taskInfo) {
		return false
	}
	for name, want := range p.histories {
		now, e := p.historicalFile(name, want == nil)
		if e != nil {
			return false
		}
		if now == nil || want == nil {
			if now != nil || want != nil {
				return false
			}
			continue
		}
		if !os.SameFile(now, want) || now.Mode() != want.Mode() || now.Size() != want.Size() || !now.ModTime().Equal(want.ModTime()) {
			return false
		}
	}
	return true
}
func (p *builderJoinProgressProofV1) handoff(ctx context.Context, launch, head string, includeHumanReviewNote bool) (BuilderAgentParallelAcceptedHandoffV1, error) {
	var zero BuilderAgentParallelAcceptedHandoffV1
	if len(head) != 64 || !contract.ValidEvidenceDigest("sha256:"+head) || !workflow.DefinitionID(launch).Valid() || !p.stable(ctx) {
		return zero, fmt.Errorf("historical scope or launch: %w", ErrTaskConflict)
	}
	saved, e := p.h.readSaved(ctx, p.saved, p.body)
	if e != nil || saved.Status != "saved" || saved.Version == nil {
		return zero, fmt.Errorf("original saved receipt: %w", ErrTaskConflict)
	}
	open := &builderParallelJoinReadOpenersV1{
		workflow: func(ctx context.Context, s builderParallelScopeV1) (builderParallelJoinWorkflowReaderV1, error) {
			if s.digest != p.h.scope.digest || !p.stable(ctx) {
				return nil, ErrTaskConflict
			}
			return workflowsqlite.OpenBuilderJoinColdV1(ctx, workflowDBPath(s.scope.StateDir, s.hash), p.histories["workflow.db"])
		},
		journal: func(ctx context.Context, s builderParallelScopeV1) (*journalsqlite.Journal, error) {
			if s.digest != p.h.scope.digest || !p.stable(ctx) {
				return nil, ErrTaskConflict
			}
			return journalsqlite.OpenBuilderJoinColdV1(ctx, filepath.Join(filepath.Dir(p.scope.databasePath(s.hash)), "runs.db"), p.histories["runs.db"])
		},
	}
	v, s, r, _, projection, e := readBuilderParallelJoinWithOpenersV1(ctx, p.h.scope.scope, launch, open)
	c := r.Claim
	if e != nil {
		return zero, fmt.Errorf("accepted Join replay: %w", ErrTaskConflict)
	}
	if s.digest != p.h.scope.digest || c.AutoJoin == nil || c.DraftID != saved.Version.ID || c.DraftRevision != saved.Version.Revision || c.DraftDigest != saved.Version.Review.Digest || c.IntentDigest != saved.Version.Review.IntentDigest || !reflect.DeepEqual(c.Draft, saved.Version.Review.Draft) || c.ScopeDigest != s.digest || v.Status != "accepted" || v.Sequence != 3 || v.EventHash != head || r.JoinEvent == nil || r.DecisionEvent == nil || r.Decision == nil || r.DecisionEvent.EventHash != head || r.Decision.Decision != "accepted" || r.Decision.Actor != "human" || v.Join == nil || v.Join.Status != "succeeded" || r.Decision.Join != builderParallelAnswerProofV1(*v.Join, projection.LastAssistantMessage) || !s.unchanged() {
		return zero, fmt.Errorf("original saved draft or accepted decision identity: %w", ErrTaskConflict)
	}
	if !p.stable(ctx) {
		return zero, fmt.Errorf("historical observation changed: %w", ErrTaskConflict)
	}
	source := BuilderAgentParallelAcceptedHandoffSourceV1{WorkspaceHash: v.WorkspaceHash, WorkflowID: v.WorkflowID, LaunchID: launch, RootClaimHash: r.Event.EventHash, JoinClaimHash: r.JoinEvent.EventHash, DecisionHeadHash: r.DecisionEvent.EventHash, DecisionReviewDigest: r.Decision.ReviewDigest, Join: r.Decision.Join}
	return buildBuilderParallelAcceptedHandoffWithOptionsV1(source, projection.LastAssistantMessage, r.Decision, BuilderAgentParallelAcceptedHandoffOptionsV1{IncludeHumanReviewNote: includeHumanReviewNote})
}
func (p *builderJoinProgressProofV1) current(ctx context.Context) (Task, bool, error) {
	if !p.stable(ctx) || !p.h.anchor.noDBSidecars() {
		return Task{}, false, ErrTaskConflict
	}
	t, assigned, e := tasksqlite.ReadColdCoordinatorJoinProgressV1(ctx, p.scope.databasePath(p.h.scope.hash), p.taskInfo, p.saved.Original.Source.TaskID, p.h.scope.hash)
	if e != nil || !p.stable(ctx) || !p.h.anchor.noDBSidecars() {
		return Task{}, false, ErrTaskConflict
	}
	return t, assigned, nil
}

// ReviewTaskBuilderJoinProgressV1 proves the exact source and shows the whole
// append on the originally selected current Task, without writing.
func (service Service) ReviewTaskBuilderJoinProgressV1(ctx context.Context, input TaskScope, save TaskBuilderCoordinatorSaveReviewV1, saveDigest, launch, head string) (TaskBuilderJoinProgressReviewV1, error) {
	return service.ReviewTaskBuilderJoinProgressWithOptionsV1(ctx, input, save, saveDigest, launch, head, TaskBuilderJoinProgressOptionsV1{})
}

// ReviewTaskBuilderJoinProgressWithOptionsV1 显式选择原人工备注并冻结在同一进展审阅；不写入或改变验收。
func (Service) ReviewTaskBuilderJoinProgressWithOptionsV1(ctx context.Context, input TaskScope, save TaskBuilderCoordinatorSaveReviewV1, saveDigest, launch, head string, options TaskBuilderJoinProgressOptionsV1) (out TaskBuilderJoinProgressReviewV1, err error) {
	p, e := openBuilderJoinProgressProofV1(ctx, input, save, saveDigest)
	if e != nil {
		return out, e
	}
	defer func() {
		if e := p.h.close(); e != nil {
			out = TaskBuilderJoinProgressReviewV1{}
			err = errors.Join(err, e)
		}
	}()
	prior, assigned, e := p.current(ctx)
	if e != nil || assigned || !taskBuilderJoinProgressPriorV1(prior, p.saved.Original.Source) {
		return out, fmt.Errorf("original selected Task current proof: %w", ErrTaskConflict)
	}
	handoff, e := p.handoff(ctx, launch, head, options.IncludeHumanReviewNote)
	if e != nil {
		return out, e
	}
	summary, e := builderJoinProgressSummaryV1(prior, handoff)
	if e != nil {
		return out, e
	}
	again, assigned, e := p.current(ctx)
	if e != nil || assigned || !reflect.DeepEqual(again, prior) {
		return out, fmt.Errorf("original Task changed during preview: %w", ErrTaskConflict)
	}
	at := time.Now().UTC()
	out = TaskBuilderJoinProgressReviewV1{Mode: builderJoinProgressModeV1, ReviewOnly: true, Authorization: "none", ScopeDigest: p.saved.Original.Source.ScopeDigest, SaveReviewDigest: p.saved.SaveReviewDigest, CandidateDigest: p.saved.Original.CandidateDigest, SourceReceiptDigest: p.saved.SourceReceiptDigest, DraftID: p.saved.DraftID, DraftRevision: p.saved.Revision, DraftDigest: p.saved.Original.Candidate.Review.Digest, PriorTask: prior, Handoff: handoff, IncludeHumanReviewNote: options.IncludeHumanReviewNote, NextSummary: summary, ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	out.ReviewDigest, e = taskBuilderJoinProgressDigestV1(out)
	if e != nil || !taskBuilderJoinProgressReviewBoundedV1(out) || !p.stable(ctx) {
		return TaskBuilderJoinProgressReviewV1{}, ErrTaskConflict
	}
	return out, nil
}
func builderJoinProgressViewV1(v TaskBuilderJoinProgressReviewV1) TaskBuilderJoinProgressViewV1 {
	return TaskBuilderJoinProgressViewV1{Status: "unconfirmed", TaskID: v.PriorTask.ID, ReviewDigest: v.ReviewDigest, Authorization: "none"}
}
func builderJoinProgressObservedV1(v TaskBuilderJoinProgressReviewV1, t Task, assigned bool) TaskBuilderJoinProgressViewV1 {
	out := builderJoinProgressViewV1(v)
	if t.ID != v.PriorTask.ID || t.WorkspaceHash != v.PriorTask.WorkspaceHash || !reflect.DeepEqual(t.Definition, v.PriorTask.Definition) || !t.CreatedAt.Equal(v.PriorTask.CreatedAt) || t.UpdatedAt.Before(v.PriorTask.UpdatedAt) {
		return out
	}
	if t.Revision > v.PriorTask.Revision+1 {
		out.Status = "present_current_only"
		out.Revision = t.Revision
		out.State = string(t.State)
		return out
	}
	want := v.PriorTask
	want.Revision++
	want.UpdatedAt = t.UpdatedAt
	want.Progress.Summary = v.NextSummary
	if !assigned && reflect.DeepEqual(t, want) && taskCoordinatorSaveTimeV1(v.ReviewedAt, v.ValidUntil, t.UpdatedAt, true) && t.UpdatedAt.Location() == time.UTC && !t.UpdatedAt.Before(v.PriorTask.UpdatedAt) {
		out.Status = "recorded_current_revision"
		out.Revision = t.Revision
		out.State = string(t.State)
		out.SummaryDigest = workflow.BuilderAgentParallelGoalDigestV1(t.Progress.Summary)
	}
	return out
}

// ConfirmTaskBuilderJoinProgressV1 only commits the exact prior revision once.
// A failure after attempting publication is not evidence that nothing committed.
func (Service) ConfirmTaskBuilderJoinProgressV1(ctx context.Context, input TaskScope, save TaskBuilderCoordinatorSaveReviewV1, saveDigest string, v TaskBuilderJoinProgressReviewV1, expected string) (out TaskBuilderJoinProgressViewV1, err error) {
	if ctx == nil || !taskBuilderJoinProgressReviewValidV1(v, save, expected, true) {
		return out, ErrTaskConflict
	}
	out = builderJoinProgressViewV1(v)
	until, _ := time.Parse(time.RFC3339Nano, v.ValidUntil)
	ctx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	p, e := openBuilderJoinProgressProofV1(ctx, input, save, saveDigest)
	if e != nil {
		return out, ErrTaskConflict
	}
	defer func() {
		if e := p.h.close(); e != nil {
			out = builderJoinProgressViewV1(v)
			err = errors.Join(err, e)
		}
	}()
	lease, info, e := p.h.acquire()
	if e != nil {
		return out, e
	}
	defer func() {
		if e := lease.Release(); e != nil {
			out = builderJoinProgressViewV1(v)
			err = errors.Join(err, e)
		}
	}()
	prior, assigned, e := p.current(ctx)
	if e != nil || assigned || !reflect.DeepEqual(prior, v.PriorTask) {
		return out, ErrTaskConflict
	}
	last := time.Now().UTC()
	verify := func() error {
		at := time.Now().UTC()
		if ctx.Err() != nil || at.Before(last) || !taskCoordinatorSaveTimeV1(v.ReviewedAt, v.ValidUntil, at, true) || !p.h.anchor.fileCurrent("run.lock", info) {
			return ErrTaskConflict
		}
		last = at
		h, e := p.handoff(ctx, v.Handoff.Source.LaunchID, v.Handoff.Source.DecisionHeadHash, v.IncludeHumanReviewNote)
		after := time.Now().UTC()
		if e != nil || !reflect.DeepEqual(h, v.Handoff) || ctx.Err() != nil || after.Before(last) || !taskCoordinatorSaveTimeV1(v.ReviewedAt, v.ValidUntil, after, true) || !p.h.anchor.fileCurrent("run.lock", info) {
			return ErrTaskConflict
		}
		last = after
		return nil
	}
	if e = verify(); e != nil {
		return out, e
	}
	db, e := tasksqlite.OpenExistingPinned(ctx, p.scope.databasePath(p.h.scope.hash), p.taskInfo)
	if e != nil {
		return out, e
	}
	at := time.Now().UTC()
	if at.Before(last) || !taskCoordinatorSaveTimeV1(v.ReviewedAt, v.ValidUntil, at, true) {
		return out, errors.Join(ErrTaskConflict, db.Close())
	}
	last = at
	saved, e := db.CommitCoordinatorJoinProgressV1(ctx, prior, v.NextSummary, at, verify)
	if e = errors.Join(e, db.Close()); e != nil {
		return out, e
	}
	cold, assigned, e := p.current(ctx)
	if e != nil || assigned || !reflect.DeepEqual(cold, saved) || verify() != nil {
		return out, ErrTaskConflict
	}
	out = builderJoinProgressObservedV1(v, cold, assigned)
	if out.Status != "recorded_current_revision" {
		return builderJoinProgressViewV1(v), ErrTaskConflict
	}
	return out, nil
}

// ReadTaskBuilderJoinProgressV1 observes only the same original Task. A later
// current revision does not prove the historic progress is still recorded.
func (Service) ReadTaskBuilderJoinProgressV1(ctx context.Context, input TaskScope, save TaskBuilderCoordinatorSaveReviewV1, saveDigest string, v TaskBuilderJoinProgressReviewV1, expected string) (out TaskBuilderJoinProgressViewV1, err error) {
	if ctx == nil || !taskBuilderJoinProgressReviewValidV1(v, save, expected, false) {
		return out, ErrTaskConflict
	}
	out = builderJoinProgressViewV1(v)
	p, e := openBuilderJoinProgressProofV1(ctx, input, save, saveDigest)
	if e != nil {
		return out, nil
	}
	defer func() {
		if e := p.h.close(); e != nil {
			out = builderJoinProgressViewV1(v)
			err = errors.Join(err, e)
		}
	}()
	h, e := p.handoff(ctx, v.Handoff.Source.LaunchID, v.Handoff.Source.DecisionHeadHash, v.IncludeHumanReviewNote)
	if e != nil || !reflect.DeepEqual(h, v.Handoff) {
		return out, nil
	}
	t, assigned, e := p.current(ctx)
	if e != nil {
		return out, nil
	}
	again, e := p.handoff(ctx, v.Handoff.Source.LaunchID, v.Handoff.Source.DecisionHeadHash, v.IncludeHumanReviewNote)
	after, assignedAfter, ae := p.current(ctx)
	if e != nil || ae != nil || !reflect.DeepEqual(again, h) || !reflect.DeepEqual(t, after) || assigned != assignedAfter {
		return out, nil
	}
	return builderJoinProgressObservedV1(v, t, assigned), nil
}
