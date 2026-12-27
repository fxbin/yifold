// [INPUT]: 一条同内置角色已明确选定的有效记忆及原分区摘要。
// [OUTPUT]: 最小可发送选材及完整记录证明；发送前同锁只读核验。
// [POS]: 无记忆写入、其他角色读取或网络；不为缺失文件创建锁或目录。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Native claim stores only the selected memory's authenticated identity and
// digests, never the contents or source. Historical checks need not reread
// current memory and cannot make these facts authorization for another send.
type nativePersonalChatMemoryBinding struct {
	RecordID, BaseDigest, RecordDigest, ContextDigest string
	ExpiresAt                                         time.Time
}

func cloneNativePersonalChatMemoryBinding(b *nativePersonalChatMemoryBinding) *nativePersonalChatMemoryBinding {
	if b == nil {
		return nil
	}
	c := *b
	return &c
}

func nativePersonalChatMemoryBindingValid(b nativePersonalChatMemoryBinding) bool {
	return decisionRecordID.MatchString(b.RecordID) && contract.ValidEvidenceDigest(b.BaseDigest) &&
		contract.ValidEvidenceDigest(b.RecordDigest) && contract.ValidEvidenceDigest(b.ContextDigest) &&
		!b.ExpiresAt.IsZero()
}

type nativePersonalChatMemoryContext struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

func nativePersonalChatMemoryKind(kind string) bool {
	return kind == "preference" || kind == "intent" || kind == "constraint"
}

func nativePersonalChatMemoryContextDigest(raw string) (string, error) {
	var c nativePersonalChatMemoryContext
	if len(raw) > 8192 || json.Unmarshal([]byte(raw), &c) != nil ||
		!nativePersonalChatMemoryKind(c.Kind) || !nativePersonalChatText(c.Text, 1024) || strings.TrimSpace(c.Text) != c.Text ||
		hasMemoryControl(PersonalEntry{Kind: c.Kind, Text: c.Text}) {
		return "", ErrTaskConflict
	}
	b, e := json.Marshal(c)
	if e != nil || string(b) != raw {
		return "", ErrTaskConflict
	}
	return canonicaljson.Fingerprint("yifold-native-personal-chat-memory-context-v1", raw)
}

func nativePersonalChatMemorySelection(snapshot nativePersonalSnapshot, kinds []string, base, id string, now time.Time) (PersonalRecord, nativePersonalChatMemoryBinding, string, error) {
	fail := func(e error) (PersonalRecord, nativePersonalChatMemoryBinding, string, error) {
		return PersonalRecord{}, nativePersonalChatMemoryBinding{}, "", e
	}
	if snapshot.absent || snapshot.baseDigest != base {
		return fail(ErrTaskConflict)
	}
	record, ok := nativeFindMemory(snapshot.file, id)
	if !ok || record.Category != contract.CapabilityMemory || !nativePersonalChatMemoryKind(record.Kind) || !slices.Contains(kinds, record.Kind) ||
		!nativeMemoryDisplayable(record) || nativeMemoryState(record, now) != "active" {
		return fail(ErrTaskConflict)
	}
	rd, e := canonicaljson.Fingerprint("yifold-native-personal-chat-memory-record-v1", record)
	if e != nil {
		return fail(e)
	}
	raw, e := json.Marshal(nativePersonalChatMemoryContext{Kind: record.Kind, Text: record.Text})
	if e != nil {
		return fail(e)
	}
	cd, e := nativePersonalChatMemoryContextDigest(string(raw))
	if e != nil {
		return fail(e)
	}
	b := nativePersonalChatMemoryBinding{RecordID: id, BaseDigest: base, RecordDigest: rd, ContextDigest: cd, ExpiresAt: record.Expires.UTC()}
	if !nativePersonalChatMemoryBindingValid(b) {
		return fail(ErrStateCorrupt)
	}
	return record, b, string(raw), nil
}

// This preview path pins the existing root and repeatedly reads the same
// exact role partition. It neither creates nor locks any absent path.
func readNativePersonalChatMemorySelection(ctx context.Context, state, role, base, id string) (PersonalRecord, nativePersonalChatMemoryBinding, string, error) {
	fail := func(e error) (PersonalRecord, nativePersonalChatMemoryBinding, string, error) {
		return PersonalRecord{}, nativePersonalChatMemoryBinding{}, "", e
	}
	if e := ctx.Err(); e != nil {
		return fail(e)
	}
	if !contract.ValidEvidenceDigest(base) || !decisionRecordID.MatchString(id) {
		return fail(ErrTaskConflict)
	}
	scope, seed, e := nativePersonalMemoryScope(state, role)
	if e != nil || !validNativePersonalSeed(seed) {
		return fail(ErrTaskConflict)
	}
	path, e := assistantRoot(state)
	if e != nil {
		return fail(e)
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return fail(e)
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		return fail(e)
	}
	first, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil {
		return fail(errors.Join(e, root.Close()))
	}
	last, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(first, last) || !nativePersonalRootCurrent(root, path, canonical, info) {
		return fail(errors.Join(ErrStateCorrupt, e, root.Close()))
	}
	r, b, raw, e := nativePersonalChatMemorySelection(last, nativePersonalMemoryKinds(scope), base, id, time.Now().UTC())
	if e != nil {
		return fail(errors.Join(e, root.Close()))
	}
	if !nativePersonalRootCurrent(root, path, canonical, info) || nativeMemoryState(r, time.Now().UTC()) != "active" {
		return fail(errors.Join(ErrTaskConflict, root.Close()))
	}
	if e = errors.Join(ctx.Err(), root.Close()); e != nil {
		return fail(e)
	}
	return r, b, raw, nil
}

// Called immediately before each actual dispatch, after the caller's session
// lock. Same existing old-CLI per-role lock serializes validation against
// correction/withdrawal. It is released before network I/O; this boundary
// authorizes the exact bytes already prepared, not a future automatic send.
func verifyNativePersonalChatMemorySelection(ctx context.Context, state, role string, b nativePersonalChatMemoryBinding) (err error) {
	if e := ctx.Err(); e != nil {
		return e
	}
	if !nativePersonalChatMemoryBindingValid(b) || !time.Now().Before(b.ExpiresAt) {
		return ErrTaskConflict
	}
	scope, seed, e := nativePersonalMemoryScope(state, role)
	if e != nil || !validNativePersonalSeed(seed) {
		return ErrTaskConflict
	}
	path, e := assistantRoot(state)
	if e != nil {
		return e
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return e
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	lockName := seed.name() + ".lock"
	pinnedLock, e := root.Lstat(lockName)
	if e != nil || !nativeTrackLockInfo(pinnedLock) {
		return ErrStateCorrupt
	}
	lockPath := filepath.Join(path, lockName)
	lease, e := lock.AcquireExistingPinned(lockPath, pinnedLock)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, lease.Release()) }()
	current := func() bool {
		actual, e := root.Lstat(lockName)
		return e == nil && nativeTrackLockInfo(actual) && os.SameFile(pinnedLock, actual) &&
			nativePersonalRootCurrent(root, path, canonical, info)
	}
	if !current() {
		return ErrStateCorrupt
	}
	first, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil {
		return e
	}
	now := time.Now().UTC()
	_, actual, _, e := nativePersonalChatMemorySelection(first, nativePersonalMemoryKinds(scope), b.BaseDigest, b.RecordID, now)
	if e != nil {
		return e
	}
	if actual.RecordID != b.RecordID || actual.BaseDigest != b.BaseDigest || actual.RecordDigest != b.RecordDigest ||
		actual.ContextDigest != b.ContextDigest || !actual.ExpiresAt.Equal(b.ExpiresAt) {
		return ErrTaskConflict
	}
	last, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(first, last) || !current() {
		return errors.Join(ErrStateCorrupt, e)
	}
	now = time.Now().UTC()
	if !now.Before(b.ExpiresAt) {
		return ErrTaskConflict
	}
	r, ok := nativeFindMemory(last.file, b.RecordID)
	if !ok || nativeMemoryState(r, now) != "active" {
		return ErrTaskConflict
	}
	return ctx.Err()
}
