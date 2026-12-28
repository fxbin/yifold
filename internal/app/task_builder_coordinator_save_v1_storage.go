// 原候选保存的独占回执与旧草案库分开；只有原终态回执可归属已保存版本。
package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"time"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

const taskCoordinatorSaveClaimSuffixV1 = "task-builder-save-claim"
const taskCoordinatorSaveResultSuffixV1 = "task-builder-save-result"
const taskCoordinatorBuilderDBV1 = "workflow-builder-drafts.db"

type taskCoordinatorSaveClaimV1 struct {
	Source              taskCoordinatorClaimV1 `json:"source"`
	SourceReceiptDigest string                 `json:"source_receipt_digest"`
	CandidateDigest     string                 `json:"candidate_digest"`
	SaveReviewDigest    string                 `json:"save_review_digest"`
	DraftID             string                 `json:"draft_id"`
	Revision            uint64                 `json:"revision"`
	BodySHA256          string                 `json:"body_sha256"`
	GraphDigest         string                 `json:"graph_digest"`
	IntentDigest        string                 `json:"intent_digest"`
	ClaimedAt           string                 `json:"claimed_at"`
}
type taskCoordinatorSaveReceiptV1 struct {
	Claim   taskCoordinatorSaveClaimV1 `json:"claim"`
	SavedAt string                     `json:"saved_at"`
}
type taskCoordinatorSavePinnedRecordV1 struct {
	name string
	raw  []byte
	info os.FileInfo
}
type taskCoordinatorSaveHandleV1 struct {
	*taskCoordinatorSendRootV1
	anchor                                *acceptedJoinTaskStoreAnchorV1
	original                              TaskBuilderCoordinatorCandidateV1
	sourceClaim, sourceReceipt, saveClaim taskCoordinatorSavePinnedRecordV1
	sourceDigest                          string
}

func (h *taskCoordinatorSaveHandleV1) close() error {
	h.anchor.close()
	return h.taskCoordinatorSendRootV1.close()
}

// A bounded metadata-only literal lookup also rejects renamed/colliding case aliases.
func taskCoordinatorSaveLiteralV1(root *os.Root, name string) (bool, error) {
	f, e := root.Open(".")
	if e != nil {
		return false, e
	}
	defer f.Close()
	found := false
	seen := 0
	for {
		entries, e := f.ReadDir(128)
		if e != nil && !errors.Is(e, io.EOF) {
			return false, e
		}
		for _, entry := range entries {
			seen++
			if seen > acceptedJoinLiteralEntryLimitV1 {
				return false, ErrTaskConflict
			}
			if strings.EqualFold(entry.Name(), name) {
				if entry.Name() != name || found {
					return false, ErrTaskConflict
				}
				found = true
			}
		}
		if errors.Is(e, io.EOF) {
			return found, nil
		}
	}
}
func taskCoordinatorSaveAbsentV1(root *os.Root, name string) bool {
	found, e := taskCoordinatorSaveLiteralV1(root, name)
	_, le := root.Lstat(name)
	return e == nil && !found && errors.Is(le, os.ErrNotExist)
}
func taskCoordinatorSaveReadRecordV1(root *os.Root, name string) (taskCoordinatorSavePinnedRecordV1, error) {
	found, e := taskCoordinatorSaveLiteralV1(root, name)
	if e != nil || !found {
		return taskCoordinatorSavePinnedRecordV1{}, ErrTaskConflict
	}
	raw, info, e := taskCoordinatorReadRecordV1(root, name)
	if e != nil {
		return taskCoordinatorSavePinnedRecordV1{}, e
	}
	return taskCoordinatorSavePinnedRecordV1{name, raw, info}, nil
}
func (r taskCoordinatorSavePinnedRecordV1) same(root *os.Root) bool {
	current, e := taskCoordinatorSaveReadRecordV1(root, r.name)
	return e == nil && r.info != nil && os.SameFile(r.info, current.info) && r.info.ModTime().Equal(current.info.ModTime()) && bytes.Equal(r.raw, current.raw)
}
func openTaskCoordinatorSaveV1(ctx context.Context, s builderParallelScopeV1, v TaskBuilderCoordinatorCandidateV1) (*taskCoordinatorSaveHandleV1, error) {
	root, e := openTaskCoordinatorSendRootModeV1(s, false)
	if e != nil {
		return nil, e
	}
	a, e := openAcceptedJoinTaskStoreV1(s, false)
	if e != nil {
		return nil, errors.Join(e, root.close())
	}
	h := &taskCoordinatorSaveHandleV1{taskCoordinatorSendRootV1: root, anchor: a, original: v}
	fail := func(e error) (*taskCoordinatorSaveHandleV1, error) { return nil, errors.Join(e, h.close()) }
	claim := taskCoordinatorClaimOfV1(v.Source)
	raw, e := canonicaljson.Marshal(claim)
	var e2 error
	h.sourceClaim, e2 = taskCoordinatorSaveReadRecordV1(root.sends, taskCoordinatorRecordNameV1(v.Source.AttemptID, taskCoordinatorClaimSuffixV1))
	if e != nil || e2 != nil || !bytes.Equal(raw, h.sourceClaim.raw) {
		return fail(ErrTaskConflict)
	}
	expected, e := canonicaljson.Marshal(taskCoordinatorReceiptV1{Claim: claim, CandidateDigest: v.CandidateDigest, ProposalSHA256: taskCoordinatorSHA256V1(v.Candidate.Proposal), ProposalBytes: len(v.Candidate.Proposal), PromptTokens: v.Usage.PromptTokens, CompletionTokens: v.Usage.CompletionTokens, TotalTokens: v.Usage.TotalTokens})
	h.sourceReceipt, e2 = taskCoordinatorSaveReadRecordV1(root.sends, taskCoordinatorRecordNameV1(v.Source.AttemptID, taskCoordinatorResultSuffixV1))
	if e != nil || e2 != nil || !bytes.Equal(expected, h.sourceReceipt.raw) {
		return fail(ErrTaskConflict)
	}
	h.sourceDigest = taskCoordinatorSHA256V1(h.sourceReceipt.raw)
	if h.verifySource(ctx) != nil {
		return fail(ErrTaskConflict)
	}
	return h, nil
}
func (h *taskCoordinatorSaveHandleV1) verifySource(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || !h.anchor.current() || !h.anchored() || !h.sourceClaim.same(h.sends) || !h.sourceReceipt.same(h.sends) || !h.anchor.current() || !h.anchored() {
		return ErrTaskConflict
	}
	return nil
}
func (h *taskCoordinatorSaveHandleV1) acquire() (*lock.Lock, os.FileInfo, error) {
	info, e := h.anchor.privateFile("run.lock", false)
	if e != nil {
		return nil, nil, e
	}
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(h.scope.scope.StateDir, h.scope.hash), info)
	if e != nil {
		return nil, nil, e
	}
	if !h.anchor.fileCurrent("run.lock", info) {
		return nil, nil, errors.Join(ErrTaskConflict, lease.Release())
	}
	return lease, info, nil
}
func (h *taskCoordinatorSaveHandleV1) names() (string, string) {
	id := h.original.Source.AttemptID
	return taskCoordinatorRecordNameV1(id, taskCoordinatorSaveClaimSuffixV1), taskCoordinatorRecordNameV1(id, taskCoordinatorSaveResultSuffixV1)
}
func (h *taskCoordinatorSaveHandleV1) noSidecars() bool {
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if !taskCoordinatorSaveAbsentV1(h.anchor.leaf(), taskCoordinatorBuilderDBV1+suffix) {
			return false
		}
	}
	return h.anchor.current()
}

// dbFile pins the existing ordinary rollback-mode database. No owned path is created here.
func (h *taskCoordinatorSaveHandleV1) dbFile(empty bool) (os.FileInfo, error) {
	found, e := taskCoordinatorSaveLiteralV1(h.anchor.leaf(), taskCoordinatorBuilderDBV1)
	if e != nil {
		return nil, e
	}
	if !found && taskCoordinatorSaveAbsentV1(h.anchor.leaf(), taskCoordinatorBuilderDBV1) && h.noSidecars() {
		return nil, os.ErrNotExist
	}
	info, e := h.anchor.privateFile(taskCoordinatorBuilderDBV1, false)
	if e != nil || !found || !h.noSidecars() {
		return nil, ErrTaskConflict
	}
	if empty && info.Size() == 0 {
		return info, nil
	}
	f, e := hostctrl.OpenReceipt(h.anchor.leaf(), taskCoordinatorBuilderDBV1)
	if e != nil {
		return nil, e
	}
	actual, e := f.Stat()
	var header [20]byte
	_, re := io.ReadFull(f, header[:])
	if e = errors.Join(e, re, f.Close()); e != nil || !os.SameFile(info, actual) || string(header[:16]) != "SQLite format 3\x00" || header[18] != 1 || header[19] != 1 || !h.anchor.fileCurrent(taskCoordinatorBuilderDBV1, info) || !h.noSidecars() {
		return nil, ErrTaskConflict
	}
	return info, nil
}
func (h *taskCoordinatorSaveHandleV1) exactDB(info os.FileInfo, stable bool) bool {
	now, e := h.dbFile(false)
	return e == nil && os.SameFile(now, info) && (!stable || now.Size() == info.Size() && now.ModTime().Equal(info.ModTime()))
}
func (h *taskCoordinatorSaveHandleV1) readVersion(ctx context.Context, id string, revision uint64) (workflowsqlite.BuilderDraftRecord, error) {
	var z workflowsqlite.BuilderDraftRecord
	info, e := h.dbFile(false)
	if e != nil {
		return z, e
	}
	store, e := workflowsqlite.OpenExistingBuilderDraftStore(ctx, builderVersionDBPath(h.scope.scope.StateDir, h.scope.hash), true, info)
	if e != nil {
		return z, e
	}
	row, e := store.Read(ctx, id, revision)
	ce := store.Close()
	if ce != nil || !h.exactDB(info, true) || ctx.Err() != nil {
		return z, ErrTaskConflict
	}
	return row, e
}
func (h *taskCoordinatorSaveHandleV1) available(ctx context.Context, id string) error {
	if h.verifySource(ctx) != nil {
		return ErrTaskConflict
	}
	claim, result := h.names()
	if !taskCoordinatorSaveAbsentV1(h.sends, claim) || !taskCoordinatorSaveAbsentV1(h.sends, result) {
		return ErrTaskBuilderCoordinatorSaveUnconfirmedV1
	}
	_, e := h.readVersion(ctx, id, 0)
	if (errors.Is(e, sql.ErrNoRows) || errors.Is(e, os.ErrNotExist)) && h.verifySource(ctx) == nil {
		return nil
	}
	return ErrTaskConflict
}
func taskCoordinatorSaveClaimOfV1(v TaskBuilderCoordinatorSaveReviewV1, at string) taskCoordinatorSaveClaimV1 {
	return taskCoordinatorSaveClaimV1{taskCoordinatorClaimOfV1(v.Original.Source), v.SourceReceiptDigest, v.Original.CandidateDigest, v.SaveReviewDigest, v.DraftID, v.Revision, v.BodySHA256, v.Original.Candidate.Review.Digest, v.Original.Source.IntentDigest, at}
}
func taskCoordinatorSaveClaimValidV1(v TaskBuilderCoordinatorSaveReviewV1, r taskCoordinatorSavePinnedRecordV1) (taskCoordinatorSaveClaimV1, error) {
	var c taskCoordinatorSaveClaimV1
	if json.Unmarshal(r.raw, &c) != nil || c != taskCoordinatorSaveClaimOfV1(v, c.ClaimedAt) {
		return c, ErrTaskConflict
	}
	at, e := time.Parse(time.RFC3339Nano, c.ClaimedAt)
	raw, re := canonicaljson.Marshal(c)
	if e != nil || re != nil || at.UTC().Format(time.RFC3339Nano) != c.ClaimedAt || !taskCoordinatorSaveTimeV1(v.ReviewedAt, v.ValidUntil, at, true) || !bytes.Equal(raw, r.raw) {
		return c, ErrTaskConflict
	}
	return c, nil
}
func (h *taskCoordinatorSaveHandleV1) claim(ctx context.Context, v TaskBuilderCoordinatorSaveReviewV1) error {
	if h.verifySource(ctx) != nil || !taskCoordinatorSaveTimeV1(v.ReviewedAt, v.ValidUntil, time.Now().UTC(), true) {
		return ErrTaskConflict
	}
	name, result := h.names()
	if !taskCoordinatorSaveAbsentV1(h.sends, name) || !taskCoordinatorSaveAbsentV1(h.sends, result) {
		return ErrTaskBuilderCoordinatorSaveUnconfirmedV1
	}
	c := taskCoordinatorSaveClaimOfV1(v, time.Now().UTC().Format(time.RFC3339Nano))
	raw, e := canonicaljson.Marshal(c)
	if e != nil {
		return e
	}
	if e = writeResidentReceipt(h.sends, name, raw); e != nil {
		return ErrTaskBuilderCoordinatorSaveUnconfirmedV1
	}
	h.saveClaim, e = taskCoordinatorSaveReadRecordV1(h.sends, name)
	if e != nil || !bytes.Equal(h.saveClaim.raw, raw) || h.verifySource(ctx) != nil {
		return ErrTaskBuilderCoordinatorSaveUnconfirmedV1
	}
	if _, e = taskCoordinatorSaveClaimValidV1(v, h.saveClaim); e != nil {
		return ErrTaskBuilderCoordinatorSaveUnconfirmedV1
	}
	return nil
}
func (h *taskCoordinatorSaveHandleV1) writeVersion(ctx context.Context, v TaskBuilderCoordinatorSaveReviewV1, body []byte, check func() error) error {
	if h.verifySource(ctx) != nil || !h.saveClaim.same(h.sends) || check() != nil {
		return ErrTaskConflict
	}
	info, e := h.dbFile(false)
	if errors.Is(e, os.ErrNotExist) {
		// The original workspace leaf already exists. Only reserve the exact new DB after durable claim.
		f, ce := h.anchor.leaf().OpenFile(taskCoordinatorBuilderDBV1, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if ce != nil {
			return ce
		}
		created, se := f.Stat()
		if e = errors.Join(se, f.Sync(), f.Close(), syncAssistantProbeDir(h.anchor.leaf())); e != nil {
			return e
		}
		info, e = h.dbFile(true)
		if e != nil || !os.SameFile(created, info) {
			return ErrTaskConflict
		}
	} else if e != nil {
		return e
	}
	if check() != nil || !h.saveClaim.same(h.sends) || !h.anchor.fileCurrent(taskCoordinatorBuilderDBV1, info) {
		return ErrTaskConflict
	}
	store, e := workflowsqlite.OpenExistingBuilderDraftStore(ctx, builderVersionDBPath(h.scope.scope.StateDir, h.scope.hash), false, info)
	if e != nil {
		return e
	}
	if check() != nil || !h.saveClaim.same(h.sends) || !h.exactDB(info, false) {
		return errors.Join(ErrTaskConflict, store.Close())
	}
	rev, e := store.Save(ctx, v.DraftID, 0, v.Original.Candidate.Review.Digest, body)
	if e = errors.Join(e, store.Close()); e != nil || rev != 1 || !h.exactDB(info, false) {
		return ErrTaskConflict
	}
	return nil
}
func (h *taskCoordinatorSaveHandleV1) verifiedVersion(ctx context.Context, v TaskBuilderCoordinatorSaveReviewV1, body []byte) (WorkflowBuilderVersion, error) {
	row, e := h.readVersion(ctx, v.DraftID, 1)
	if e != nil || row.Revision != 1 || row.Digest != v.Original.Candidate.Review.Digest || !bytes.Equal(row.Body, body) {
		return WorkflowBuilderVersion{}, ErrTaskConflict
	}
	version, e := restoreWorkflowBuilderVersion(v.DraftID, h.scope.hash, row)
	if e != nil || !reflect.DeepEqual(version.Review, v.Original.Candidate.Review) {
		return WorkflowBuilderVersion{}, ErrTaskConflict
	}
	return version, nil
}
func (h *taskCoordinatorSaveHandleV1) recordSaved(ctx context.Context, v TaskBuilderCoordinatorSaveReviewV1, body []byte) error {
	c, e := taskCoordinatorSaveClaimValidV1(v, h.saveClaim)
	if e != nil || !h.saveClaim.same(h.sends) || h.verifySource(ctx) != nil {
		return ErrTaskConflict
	}
	if _, e = h.verifiedVersion(ctx, v, body); e != nil {
		return e
	}
	_, result := h.names()
	if !taskCoordinatorSaveAbsentV1(h.sends, result) {
		return ErrTaskConflict
	}
	now := time.Now().UTC()
	if !taskCoordinatorSaveTimeV1(v.ReviewedAt, v.ValidUntil, now, true) {
		return ErrTaskConflict
	}
	at, _ := time.Parse(time.RFC3339Nano, c.ClaimedAt)
	if now.Before(at) {
		return ErrTaskConflict
	}
	raw, e := canonicaljson.Marshal(taskCoordinatorSaveReceiptV1{c, now.Format(time.RFC3339Nano)})
	if e != nil {
		return e
	}
	return writeResidentReceipt(h.sends, result, raw)
}
func (h *taskCoordinatorSaveHandleV1) readSaved(ctx context.Context, v TaskBuilderCoordinatorSaveReviewV1, body []byte) (TaskBuilderCoordinatorSavedViewV1, error) {
	unknown := taskCoordinatorSaveUnknownV1(v)
	if v.SourceReceiptDigest != h.sourceDigest || h.verifySource(ctx) != nil {
		return unknown, nil
	}
	name, result := h.names()
	claim, e := taskCoordinatorSaveReadRecordV1(h.sends, name)
	if e != nil {
		return unknown, nil
	}
	c, e := taskCoordinatorSaveClaimValidV1(v, claim)
	if e != nil {
		return unknown, nil
	}
	receipt, e := taskCoordinatorSaveReadRecordV1(h.sends, result)
	if e != nil {
		return unknown, nil
	}
	var r taskCoordinatorSaveReceiptV1
	if json.Unmarshal(receipt.raw, &r) != nil || r.Claim != c {
		return unknown, nil
	}
	at, e := time.Parse(time.RFC3339Nano, r.SavedAt)
	claimed, _ := time.Parse(time.RFC3339Nano, c.ClaimedAt)
	raw, re := canonicaljson.Marshal(r)
	if e != nil || re != nil || at.UTC().Format(time.RFC3339Nano) != r.SavedAt || at.Before(claimed) || !taskCoordinatorSaveTimeV1(v.ReviewedAt, v.ValidUntil, at, true) || !bytes.Equal(raw, receipt.raw) {
		return unknown, nil
	}
	version, e := h.verifiedVersion(ctx, v, body)
	if e != nil || !claim.same(h.sends) || !receipt.same(h.sends) || h.verifySource(ctx) != nil {
		return unknown, nil
	}
	unknown.Status = "saved"
	unknown.Version = &version
	return unknown, nil
}
