// 已确认的原 Coordinator 候选仅独立保存一个普通草案版本；不产生执行授权。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const taskCoordinatorSaveModeV1 = "task_bound_coordinator_local_save_v1"

var ErrTaskBuilderCoordinatorSaveUnconfirmedV1 = errors.New("original coordinator save consumed or unconfirmed; do not retry")

type TaskBuilderCoordinatorSaveReviewV1 struct {
	Mode                string                            `json:"mode"`
	Original            TaskBuilderCoordinatorCandidateV1 `json:"original"`
	SourceReceiptDigest string                            `json:"source_receipt_digest"`
	DraftID             string                            `json:"draft_id"`
	Revision            uint64                            `json:"revision"`
	BodySHA256          string                            `json:"body_sha256"`
	ReviewedAt          string                            `json:"reviewed_at"`
	ValidUntil          string                            `json:"valid_until"`
	SaveReviewDigest    string                            `json:"save_review_digest"`
}

type TaskBuilderCoordinatorSavedViewV1 struct {
	Status           string                  `json:"status"`
	DraftID          string                  `json:"draft_id"`
	Revision         uint64                  `json:"revision"`
	CandidateDigest  string                  `json:"candidate_digest"`
	SaveReviewDigest string                  `json:"save_review_digest"`
	Version          *WorkflowBuilderVersion `json:"version,omitempty"`
}

func taskCoordinatorSaveDigestV1(v TaskBuilderCoordinatorSaveReviewV1) (string, error) {
	v.SaveReviewDigest = ""
	return canonicaljson.Fingerprint("yifold.task-builder-coordinator.save-review.v1", v)
}
func taskCoordinatorSaveTimeV1(reviewed, until string, now time.Time, fresh bool) bool {
	r, e := time.Parse(time.RFC3339Nano, reviewed)
	u, ue := time.Parse(time.RFC3339Nano, until)
	return e == nil && ue == nil && !r.IsZero() && reviewed == r.UTC().Format(time.RFC3339Nano) && until == u.UTC().Format(time.RFC3339Nano) && u.Equal(r.Add(5*time.Minute)) && (!fresh || !now.Before(r) && now.Before(u))
}

// JSON envelopes may have reordered object keys. Recover the original sealed
// proposal bytes before comparing its actual receipt, never a different graph.
func normalizeTaskCoordinatorCandidateV1(v TaskBuilderCoordinatorCandidateV1) (TaskBuilderCoordinatorCandidateV1, error) {
	zero := TaskBuilderCoordinatorCandidateV1{}
	r := v.Source
	d, e := taskCoordinatorReviewDigestV1(r)
	if e != nil || !contract.ValidEvidenceDigest(d) || d != r.ReviewDigest || r.Mode != taskCoordinatorModeV1 || !taskCoordinatorAttemptIDV1.MatchString(string(r.AttemptID)) || !acceptedJoinTaskIDV1.MatchString(string(r.TaskID)) || r.TaskRevision < 1 || r.TaskRevision > 1<<53-1 || !taskCoordinatorSaveTimeV1(r.ReviewedAt, r.ValidUntil, time.Time{}, false) || r.Protocol != config.ProtocolOpenAIChatCompletions || !taskCoordinatorTopologyModesValidV1(r.StrictFourNodeSchema, r.FixedTopologyText) || r.Instructions != taskCoordinatorInstructionsForModesV1(r.PreserveReviewedPaths, r.StrictFourNodeSchema, r.FixedTopologyText) || !validTaskCoordinatorFixedTopologyTextSourceV1(r.FixedTopologyText, v.FixedTopologyTextSource) || !taskCoordinatorWallOptionValidV1(r.RequestedMaxWallSeconds) || r.RequestedMaxWallSeconds != 0 && r.RequestedMaxWallSeconds != r.Budget.MaxWallSeconds {
		return zero, ErrTaskConflict
	}
	for _, d := range []string{r.WorkspaceHash, r.ScopeDigest, r.TaskDigest, r.AcceptanceDigest, r.IntentDigest, r.ConfigFingerprint, r.AdmissionDigest, v.CandidateDigest} {
		if !contract.ValidEvidenceDigest(d) {
			return zero, ErrTaskConflict
		}
	}
	intent, e := taskCoordinatorIntentV1(r.Goal, r.Criteria)
	b, u := r.Budget, v.Usage
	if e != nil || intent != r.Intent || taskCoordinatorSHA256V1([]byte(intent)) != r.IntentDigest || b.MaxRequests != 1 || b.MaxInputTokens < 1 || b.MaxInputTokens > 24000 || b.MaxPromptTokens < 1 || b.MaxPromptTokens > b.MaxInputTokens || !taskCoordinatorHistoricalOutputValidV1(r.RequestedMaxOutputTokens, b.MaxOutputTokens) || b.MaxWallSeconds < 1 || u.PromptTokens < 1 || u.PromptTokens > b.MaxPromptTokens || u.CompletionTokens < 1 || u.CompletionTokens > b.MaxOutputTokens || u.TotalTokens != u.PromptTokens+u.CompletionTokens {
		return zero, ErrTaskConflict
	}
	review, e := workflow.ReviewBuilderDraft(r.WorkspaceHash, r.Intent, v.Candidate.Proposal)
	if e != nil || !review.ReviewOnly || review.IntentDigest != r.IntentDigest || !taskCoordinatorGraphV1(review.Draft) || !reflect.DeepEqual(review, v.Candidate.Review) {
		return zero, ErrTaskConflict
	}
	if r.FixedTopologyText && (!taskCoordinatorStrictProposalV1(v.Candidate.Proposal, review.Draft) || !workflow.ValidFixedReadOnlyTeamGraphV1(review.Draft)) {
		return zero, ErrTaskConflict
	}
	if r.StrictFourNodeSchema && !taskCoordinatorStrictProposalV1(v.Candidate.Proposal, review.Draft) {
		return zero, ErrTaskConflict
	}
	if _, e = builderAgentNodes(review.Draft.Nodes); e != nil {
		return zero, ErrTaskConflict
	}
	proposal, e := json.Marshal(review.Draft)
	if e != nil {
		return zero, e
	}
	actual, e := canonicaljson.Marshal(json.RawMessage(v.Candidate.Proposal))
	expected, ee := canonicaljson.Marshal(json.RawMessage(proposal))
	if e != nil || ee != nil || !bytes.Equal(actual, expected) {
		return zero, ErrTaskConflict
	}
	v.Candidate.Proposal = proposal
	d, e = taskCoordinatorCandidateDigestV1(v)
	if e != nil || d != v.CandidateDigest {
		return zero, ErrTaskConflict
	}
	return v, nil
}

func taskCoordinatorSaveBodyV1(v TaskBuilderCoordinatorCandidateV1, id string) ([]byte, error) {
	if !workflow.DefinitionID(id).Valid() {
		return nil, ErrTaskConflict
	}
	body, e := json.Marshal(builderVersionBody{ID: id, Revision: 1, WorkspaceHash: v.Source.WorkspaceHash, IntentDigest: v.Source.IntentDigest, Draft: v.Candidate.Review.Draft})
	if e != nil || len(body) > workflow.BuilderProposalLimit {
		return nil, ErrTaskConflict
	}
	return body, nil
}
func normalizeTaskCoordinatorSaveReviewV1(v TaskBuilderCoordinatorSaveReviewV1, expected string, fresh bool) (TaskBuilderCoordinatorSaveReviewV1, []byte, error) {
	var zero TaskBuilderCoordinatorSaveReviewV1
	c, e := normalizeTaskCoordinatorCandidateV1(v.Original)
	if e != nil || v.Mode != taskCoordinatorSaveModeV1 || v.Revision != 1 || !contract.ValidEvidenceDigest(v.SourceReceiptDigest) || !contract.ValidEvidenceDigest(expected) || v.SaveReviewDigest != expected || !taskCoordinatorSaveTimeV1(v.ReviewedAt, v.ValidUntil, time.Now().UTC(), fresh) {
		return zero, nil, ErrTaskConflict
	}
	v.Original = c
	body, e := taskCoordinatorSaveBodyV1(c, v.DraftID)
	d, de := taskCoordinatorSaveDigestV1(v)
	if e != nil || de != nil || d != expected || taskCoordinatorSHA256V1(body) != v.BodySHA256 {
		return zero, nil, ErrTaskConflict
	}
	return v, body, nil
}

// The explicit JSON source is not authority; check its literal name and
// original metadata around the existing strict bounded reader.
func readTaskCoordinatorSaveFileV1[T any](path, expected string, digest func(T) string) (T, error) {
	var zero T
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return zero, ErrTaskConflict
	}
	parent := filepath.Dir(path)
	identity, e := acceptedJoinLiteralDirectoryV1(parent)
	if e != nil {
		return zero, e
	}
	root, e := os.OpenRoot(parent)
	if e != nil {
		return zero, e
	}
	defer root.Close()
	actual, e := root.Stat(".")
	if e != nil || !os.SameFile(identity, actual) {
		return zero, ErrTaskConflict
	}
	name := filepath.Base(path)
	literal, e := taskCoordinatorSaveLiteralV1(root, name)
	info, ie := root.Lstat(name)
	if e != nil || ie != nil || !literal || !info.Mode().IsRegular() {
		return zero, ErrTaskConflict
	}
	v, e := readBuilderParallelReviewFileV1(path, expected, 128*1024, digest)
	current, ce := root.Lstat(name)
	after, ae := acceptedJoinLiteralDirectoryV1(parent)
	literal, le := taskCoordinatorSaveLiteralV1(root, name)
	if e != nil || ce != nil || ae != nil || le != nil || !literal || !os.SameFile(info, current) || info.Mode() != current.Mode() || info.Size() != current.Size() || !info.ModTime().Equal(current.ModTime()) || !os.SameFile(identity, after) {
		return zero, ErrTaskConflict
	}
	return v, nil
}
func ReadTaskBuilderCoordinatorCandidateFileV1(path, expected string) (TaskBuilderCoordinatorCandidateV1, error) {
	v, e := readTaskCoordinatorSaveFileV1(path, expected, func(v TaskBuilderCoordinatorCandidateV1) string { return v.CandidateDigest })
	if e != nil {
		return TaskBuilderCoordinatorCandidateV1{}, e
	}
	return normalizeTaskCoordinatorCandidateV1(v)
}
func ReadTaskBuilderCoordinatorSaveReviewFileV1(path, expected string) (TaskBuilderCoordinatorSaveReviewV1, error) {
	v, e := readTaskCoordinatorSaveFileV1(path, expected, func(v TaskBuilderCoordinatorSaveReviewV1) string { return v.SaveReviewDigest })
	if e != nil {
		return TaskBuilderCoordinatorSaveReviewV1{}, e
	}
	v, _, e = normalizeTaskCoordinatorSaveReviewV1(v, expected, false)
	return v, e
}

func taskCoordinatorSaveScopeV1(ctx context.Context, input TaskScope, v TaskBuilderCoordinatorCandidateV1) (builderParallelScopeV1, TaskScope, error) {
	if ctx == nil || ctx.Err() != nil {
		return builderParallelScopeV1{}, TaskScope{}, ErrTaskConflict
	}
	// No current provider config/credentials/admission are used for this local-only operation.
	input.Config = config.Defaults()
	s, scope, e := taskCoordinatorScopeV1(input)
	if e != nil || s.digest != v.Source.ScopeDigest || s.hash != v.Source.WorkspaceHash || s.scope.Workspace != v.Source.Workspace {
		return s, scope, ErrTaskConflict
	}
	return s, scope, nil
}
func taskCoordinatorSaveCurrentTaskV1(ctx context.Context, s builderParallelScopeV1, scope TaskScope, v TaskBuilderCoordinatorCandidateV1) error {
	r := v.Source
	current, e := taskCoordinatorReadLocalTaskV1(ctx, s, scope, r.TaskID, r.TaskRevision)
	if e != nil {
		return e
	}
	acceptance, found, e := current.Definition.Contract()
	row, re := canonicaljson.Fingerprint("yifold.task.coordinator-source.v1", current)
	if e != nil || re != nil || !found || acceptance.Digest != r.AcceptanceDigest || row != r.TaskDigest || current.Definition.Goal != r.Goal || !reflect.DeepEqual(acceptance.Criteria, r.Criteria) {
		return ErrTaskConflict
	}
	return nil
}

// PreviewTaskBuilderCoordinatorSaveV1 仅核对真实原候选、本机任务和新草案槽；不写入。
func (service Service) PreviewTaskBuilderCoordinatorSaveV1(ctx context.Context, input TaskScope, candidate TaskBuilderCoordinatorCandidateV1, expected, draftID string) (out TaskBuilderCoordinatorSaveReviewV1, err error) {
	v, e := normalizeTaskCoordinatorCandidateV1(candidate)
	if e != nil || v.CandidateDigest != expected {
		return out, ErrTaskConflict
	}
	body, e := taskCoordinatorSaveBodyV1(v, draftID)
	if e != nil {
		return out, e
	}
	s, scope, e := taskCoordinatorSaveScopeV1(ctx, input, v)
	if e != nil {
		return out, e
	}
	h, e := openTaskCoordinatorSaveV1(ctx, s, v)
	if e != nil {
		return out, e
	}
	defer func() {
		if e := h.close(); e != nil {
			out = TaskBuilderCoordinatorSaveReviewV1{}
			err = errors.Join(err, e)
		}
	}()
	taskInfo, e := h.anchor.privateFile("tasks.db", false)
	if e != nil {
		return out, e
	}
	checkTask := func() bool {
		return h.anchor.fileCurrent("tasks.db", taskInfo) && taskCoordinatorSaveCurrentTaskV1(ctx, s, scope, v) == nil && h.anchor.fileCurrent("tasks.db", taskInfo)
	}
	if !checkTask() {
		return out, ErrTaskConflict
	}
	if e = h.available(ctx, draftID); e != nil {
		return out, e
	}
	at := time.Now().UTC()
	out = TaskBuilderCoordinatorSaveReviewV1{Mode: taskCoordinatorSaveModeV1, Original: v, SourceReceiptDigest: h.sourceDigest, DraftID: draftID, Revision: 1, BodySHA256: taskCoordinatorSHA256V1(body), ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	out.SaveReviewDigest, e = taskCoordinatorSaveDigestV1(out)
	if e != nil || h.verifySource(ctx) != nil || !checkTask() || h.available(ctx, draftID) != nil {
		return TaskBuilderCoordinatorSaveReviewV1{}, ErrTaskConflict
	}
	return out, nil
}

func taskCoordinatorSaveUnknownV1(v TaskBuilderCoordinatorSaveReviewV1) TaskBuilderCoordinatorSavedViewV1 {
	return TaskBuilderCoordinatorSavedViewV1{Status: "unconfirmed", DraftID: v.DraftID, Revision: v.Revision, CandidateDigest: v.Original.CandidateDigest, SaveReviewDigest: v.SaveReviewDigest}
}

// SaveTaskBuilderCoordinatorCandidateV1 消耗原候选的本机保存授权，未知不再派。
func (service Service) SaveTaskBuilderCoordinatorCandidateV1(ctx context.Context, input TaskScope, requested TaskBuilderCoordinatorSaveReviewV1, expected string) (out TaskBuilderCoordinatorSavedViewV1, err error) {
	v, body, e := normalizeTaskCoordinatorSaveReviewV1(requested, expected, true)
	if e != nil {
		return out, e
	}
	s, scope, e := taskCoordinatorSaveScopeV1(ctx, input, v.Original)
	if e != nil {
		return out, e
	}
	until, _ := time.Parse(time.RFC3339Nano, v.ValidUntil)
	ctx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	h, e := openTaskCoordinatorSaveV1(ctx, s, v.Original)
	if e != nil {
		return out, e
	}
	defer func() {
		if e := h.close(); e != nil {
			out = TaskBuilderCoordinatorSavedViewV1{}
			err = errors.Join(err, e)
		}
	}()
	lease, info, e := h.acquire()
	if e != nil {
		return out, e
	}
	defer func() {
		if e := lease.Release(); e != nil {
			out = TaskBuilderCoordinatorSavedViewV1{}
			err = errors.Join(err, e)
		}
	}()
	taskInfo, e := h.anchor.privateFile("tasks.db", false)
	if e != nil {
		return out, e
	}
	lastClock := time.Now().UTC()
	check := func() error {
		now := time.Now().UTC()
		if now.Before(lastClock) {
			return ErrTaskConflict
		}
		lastClock = now
		if !h.anchor.fileCurrent("run.lock", info) || !h.anchor.fileCurrent("tasks.db", taskInfo) || h.verifySource(ctx) != nil || h.sourceDigest != v.SourceReceiptDigest || rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir) != nil || taskCoordinatorSaveCurrentTaskV1(ctx, s, scope, v.Original) != nil || !h.anchor.fileCurrent("tasks.db", taskInfo) || !taskCoordinatorSaveTimeV1(v.ReviewedAt, v.ValidUntil, time.Now().UTC(), true) {
			return ErrTaskConflict
		}
		return nil
	}
	if e = check(); e != nil {
		return out, e
	}
	if e = h.available(ctx, v.DraftID); e != nil {
		return out, e
	}
	if e = check(); e != nil {
		return out, e
	}
	if e = h.claim(ctx, v); e != nil {
		return out, e
	}
	if e = check(); e != nil {
		return out, ErrTaskBuilderCoordinatorSaveUnconfirmedV1
	}
	if e = h.writeVersion(ctx, v, body, check); e != nil {
		return out, ErrTaskBuilderCoordinatorSaveUnconfirmedV1
	}
	if e = h.recordSaved(ctx, v, body); e != nil {
		return out, ErrTaskBuilderCoordinatorSaveUnconfirmedV1
	}
	out, e = h.readSaved(ctx, v, body)
	if e != nil || out.Status != "saved" {
		return TaskBuilderCoordinatorSavedViewV1{}, ErrTaskBuilderCoordinatorSaveUnconfirmedV1
	}
	return out, nil
}

// ReadTaskBuilderCoordinatorSavedV1 核原历史收据与精确版本，不读取当前任务或模型配置。
func (service Service) ReadTaskBuilderCoordinatorSavedV1(ctx context.Context, input TaskScope, requested TaskBuilderCoordinatorSaveReviewV1, expected string) (out TaskBuilderCoordinatorSavedViewV1, err error) {
	v, body, e := normalizeTaskCoordinatorSaveReviewV1(requested, expected, false)
	if e != nil {
		return out, e
	}
	s, _, e := taskCoordinatorSaveScopeV1(ctx, input, v.Original)
	if e != nil {
		return out, e
	}
	h, e := openTaskCoordinatorSaveV1(ctx, s, v.Original)
	if e != nil {
		return taskCoordinatorSaveUnknownV1(v), nil
	}
	defer func() {
		if e := h.close(); e != nil {
			out = taskCoordinatorSaveUnknownV1(v)
		}
	}()
	return h.readSaved(ctx, v, body)
}
