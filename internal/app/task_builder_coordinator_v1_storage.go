// 专用 Coordinator 只占用既有模型发送目录中的原尝试；不读写 Task 历史。
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/domain"
)

const taskCoordinatorClaimSuffixV1 = "task-builder-claim"
const taskCoordinatorResultSuffixV1 = "task-builder-candidate"

type taskCoordinatorClaimV1 struct {
	AttemptID    domain.AttemptID `json:"attempt_id"`
	TaskID       TaskID           `json:"task_id"`
	Revision     uint64           `json:"revision"`
	ReviewDigest string           `json:"review_digest"`
	TaskDigest   string           `json:"task_digest"`
	ScopeDigest  string           `json:"scope_digest"`
	ReviewedAt   string           `json:"reviewed_at"`
	ValidUntil   string           `json:"valid_until"`
}

type taskCoordinatorReceiptV1 struct {
	Claim            taskCoordinatorClaimV1 `json:"claim"`
	CandidateDigest  string                 `json:"candidate_digest"`
	ProposalSHA256   string                 `json:"proposal_sha256"`
	ProposalBytes    int                    `json:"proposal_bytes"`
	PromptTokens     int                    `json:"prompt_tokens"`
	CompletionTokens int                    `json:"completion_tokens"`
	TotalTokens      int                    `json:"total_tokens"`
}

type taskCoordinatorSendRootV1 struct {
	scope                builderParallelScopeV1
	state, sends         *os.Root
	sendsInfo, claimInfo os.FileInfo
	claim                taskCoordinatorClaimV1
	claimRaw             []byte
}

func taskCoordinatorRecordNameV1(id domain.AttemptID, suffix string) string {
	return fmt.Sprintf("%x.%s.json", sha256.Sum256([]byte(id)), suffix)
}
func taskCoordinatorClaimOfV1(v TaskBuilderCoordinatorReviewV1) taskCoordinatorClaimV1 {
	return taskCoordinatorClaimV1{v.AttemptID, v.TaskID, v.TaskRevision, v.ReviewDigest, v.TaskDigest, v.ScopeDigest, v.ReviewedAt, v.ValidUntil}
}

func (h *taskCoordinatorSendRootV1) close() error {
	if h == nil {
		return nil
	}
	var err error
	if h.sends != nil {
		err = h.sends.Close()
	}
	if h.state != nil {
		err = errors.Join(err, h.state.Close())
	}
	return err
}
func (h *taskCoordinatorSendRootV1) anchored() bool {
	if h == nil || h.state == nil || h.sends == nil || !h.scope.unchanged() {
		return false
	}
	state, e := h.state.Stat(".")
	path, e2 := h.state.Lstat(modelSendsDir)
	cur, e3 := h.sends.Stat(".")
	literal, e4 := acceptedJoinLiteralDirectoryV1(filepath.Join(h.scope.scope.StateDir, modelSendsDir))
	return e == nil && e2 == nil && e3 == nil && e4 == nil && os.SameFile(state, h.scope.stateInfo) && detachedObservationDirectoryInfo(state) && detachedObservationDirectoryInfo(path) && os.SameFile(path, h.sendsInfo) && os.SameFile(cur, h.sendsInfo) && os.SameFile(literal, h.sendsInfo)
}

func openTaskCoordinatorSendRootV1(s builderParallelScopeV1) (*taskCoordinatorSendRootV1, error) {
	return openTaskCoordinatorSendRootModeV1(s, true)
}

func openTaskCoordinatorSendRootModeV1(s builderParallelScopeV1, create bool) (h *taskCoordinatorSendRootV1, err error) {
	if !s.unchanged() || !detachedObservationDirectoryInfo(s.stateInfo) {
		return nil, ErrTaskConflict
	}
	root, e := os.OpenRoot(s.scope.StateDir)
	if e != nil {
		return nil, e
	}
	h = &taskCoordinatorSendRootV1{scope: s, state: root}
	// Keep the actual original state handle; never MkdirAll an absolute path.
	fail := func(e error) (*taskCoordinatorSendRootV1, error) { return nil, errors.Join(e, h.close()) }
	info, e := root.Stat(".")
	if e != nil || !os.SameFile(info, s.stateInfo) || !detachedObservationDirectoryInfo(info) {
		return fail(ErrTaskConflict)
	}
	if _, e = root.Lstat(modelSendsDir); errors.Is(e, os.ErrNotExist) {
		if !create {
			return fail(e)
		}
		if e = root.Mkdir(modelSendsDir, 0700); e != nil {
			return fail(e)
		}
		f, openErr := root.Open(".")
		if openErr != nil {
			return fail(openErr)
		}
		if e = errors.Join(f.Sync(), f.Close()); e != nil {
			return fail(e)
		}
	} else if e != nil {
		return fail(e)
	}
	h.sends, h.sendsInfo, e = OpenRuntimeHostPrivateDirectory(root, modelSendsDir)
	if e != nil || !h.anchored() {
		return fail(errors.Join(ErrTaskConflict, e))
	}
	return h, nil
}

func taskCoordinatorReadRecordV1(root *os.Root, name string) ([]byte, os.FileInfo, error) {
	info, e := root.Lstat(name)
	if e != nil {
		return nil, nil, e
	}
	if !detachedObservationFileInfo(info) || info.Size() < 1 || info.Size() > 8192 {
		return nil, nil, ErrStateCorrupt
	}
	raw, e := readAssistantPrivateBytesPinned(root, name, info, 8192)
	current, ce := root.Lstat(name)
	if e != nil || ce != nil || !detachedObservationFileInfo(current) || !os.SameFile(info, current) || info.Size() != current.Size() || !info.ModTime().Equal(current.ModTime()) {
		return nil, nil, ErrStateCorrupt
	}
	return raw, info, nil
}

func (h *taskCoordinatorSendRootV1) consume(ctx context.Context, v TaskBuilderCoordinatorReviewV1) error {
	if ctx == nil || ctx.Err() != nil || !h.anchored() {
		return ErrTaskConflict
	}
	claim := taskCoordinatorClaimOfV1(v)
	raw, e := canonicaljson.Marshal(claim)
	if e != nil {
		return e
	}
	name := taskCoordinatorRecordNameV1(v.AttemptID, taskCoordinatorClaimSuffixV1)
	// Original exact ID is consumed before constructing any provider. A partial
	// write or unknown sync cannot authorize another request.
	if e = writeResidentReceipt(h.sends, name, raw); e != nil {
		return errors.Join(ErrTaskBuilderCoordinatorUnconfirmedV1, e)
	}
	actual, info, e := taskCoordinatorReadRecordV1(h.sends, name)
	if e != nil || !bytes.Equal(raw, actual) || !h.anchored() {
		return ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	h.claim, h.claimInfo, h.claimRaw = claim, info, raw
	return nil
}
func (h *taskCoordinatorSendRootV1) verifyClaim(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || h.claimInfo == nil || !h.anchored() {
		return ErrTaskConflict
	}
	raw, info, e := taskCoordinatorReadRecordV1(h.sends, taskCoordinatorRecordNameV1(h.claim.AttemptID, taskCoordinatorClaimSuffixV1))
	if e != nil || !os.SameFile(info, h.claimInfo) || !bytes.Equal(raw, h.claimRaw) || !h.anchored() {
		return ErrTaskConflict
	}
	return nil
}
func (h *taskCoordinatorSendRootV1) record(ctx context.Context, v TaskBuilderCoordinatorCandidateV1) error {
	if h.verifyClaim(ctx) != nil || taskCoordinatorClaimOfV1(v.Source) != h.claim {
		return ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	raw, e := canonicaljson.Marshal(taskCoordinatorReceiptV1{Claim: h.claim, CandidateDigest: v.CandidateDigest, ProposalSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(v.Candidate.Proposal)), ProposalBytes: len(v.Candidate.Proposal), PromptTokens: v.Usage.PromptTokens, CompletionTokens: v.Usage.CompletionTokens, TotalTokens: v.Usage.TotalTokens})
	if e != nil {
		return e
	}
	name := taskCoordinatorRecordNameV1(h.claim.AttemptID, taskCoordinatorResultSuffixV1)
	if e = writeResidentReceipt(h.sends, name, raw); e != nil {
		return ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	actual, _, e := taskCoordinatorReadRecordV1(h.sends, name)
	if e != nil || !bytes.Equal(raw, actual) || h.verifyClaim(ctx) != nil {
		return ErrTaskBuilderCoordinatorUnconfirmedV1
	}
	return nil
}
