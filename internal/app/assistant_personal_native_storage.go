// [INPUT]: 已限定的内置角色记忆身份、原分区版本和一次明确写入计划。
// [OUTPUT]: 原分区同锁 CAS、原子耐久发布及精确新修订冷读。
// [POS]: 不读取连接配置、其他角色或用户定义，不补领不重试，不创建额外账本。
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func validNativePersonalSeed(seed personalFile) bool {
	if seed.Version != personalFormat || seed.Category != contract.CapabilityMemory ||
		seed.Records == nil || len(seed.Records) != 0 || len(seed.Reviewed) != 0 || seed.Revision != "" || seed.Digest != "" {
		return false
	}
	for _, role := range assistant.Roles() {
		if role.ID != "explorer" && role.ID != "organizer" {
			continue
		}
		d, err := config.ResolveAssistantDefinition(role)
		if err == nil && d.Fingerprint() == seed.Agent {
			return true
		}
	}
	return false
}

// Canonicalize the existing ancestor and append truly absent components,
// without creating any path in a read-only preview. The token is identical
// when the previously missing role file is first created under this same root.
func canonicalNativePersonalRoot(path string) (string, error) {
	path = filepath.Clean(path)
	var absent []string
	for {
		_, err := os.Lstat(path)
		if err == nil {
			real, e := filepath.EvalSymlinks(path)
			if e != nil {
				return "", e
			}
			for i := len(absent) - 1; i >= 0; i-- {
				real = filepath.Join(real, absent[i])
			}
			return real, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", ErrStateCorrupt
		}
		absent = append(absent, filepath.Base(path))
		path = parent
	}
}

type nativePersonalSnapshot struct {
	file       personalFile
	info       os.FileInfo
	absent     bool
	baseDigest string
}

func nativePersonalBaseDigest(path string, f personalFile, absent bool) (string, error) {
	digest, err := f.fingerprint()
	if err != nil {
		return "", err
	}
	return canonicaljson.Fingerprint("yifold-native-personal-cas-v1", struct {
		Root, Agent, PartitionDigest string
		Absent                       bool
	}{path, f.Agent, digest, absent})
}

func readNativePersonalPinned(root *os.Root, path string, seed personalFile) (nativePersonalSnapshot, error) {
	out := nativePersonalSnapshot{file: seed}
	info, err := root.Lstat(seed.name())
	if errors.Is(err, os.ErrNotExist) {
		out.absent = true
	} else if err != nil {
		return nativePersonalSnapshot{}, err
	} else {
		raw, e := readAssistantPrivateBytesPinned(root, seed.name(), info, personalFileLimit)
		if e != nil {
			return nativePersonalSnapshot{}, e
		}
		if e = out.file.decode(raw); e != nil {
			return nativePersonalSnapshot{}, e
		}
		out.info = info
	}
	out.baseDigest, err = nativePersonalBaseDigest(path, out.file, out.absent)
	return out, err
}

func nativePersonalSnapshotsEqual(a, b nativePersonalSnapshot) bool {
	return a.absent == b.absent && a.baseDigest == b.baseDigest && reflect.DeepEqual(a.file, b.file) &&
		(a.absent || (a.info != nil && b.info != nil && os.SameFile(a.info, b.info)))
}

func nativePersonalRootCurrent(root *os.Root, path, canonical string, info os.FileInfo) bool {
	current, err := canonicalNativePersonalRoot(path)
	return err == nil && current == canonical && probeRootCurrent(root, path, info)
}

// The public-facing version is a domain-separated opaque digest, not the
// legacy optional Revision string. True absence is distinct from a saved
// empty file after explicit withdrawal.
func readNativePersonalFile(state string, seed personalFile) (personalFile, string, error) {
	if !validNativePersonalSeed(seed) {
		return personalFile{}, "", ErrTaskConflict
	}
	path, err := assistantRoot(state)
	if err != nil {
		return personalFile{}, "", err
	}
	canonical, err := canonicalNativePersonalRoot(path)
	if err != nil {
		return personalFile{}, "", err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, again := os.Lstat(path); !errors.Is(again, os.ErrNotExist) {
			return personalFile{}, "", ErrStateCorrupt
		}
		current, e := canonicalNativePersonalRoot(path)
		if e != nil || current != canonical {
			return personalFile{}, "", ErrStateCorrupt
		}
		digest, e := nativePersonalBaseDigest(canonical, seed, true)
		return seed, digest, e
	}
	if err != nil {
		return personalFile{}, "", err
	}
	root, pinned, err := openAssistantProbeRoot(path)
	if err != nil {
		return personalFile{}, "", err
	}
	defer root.Close()
	if !os.SameFile(info, pinned) || !nativePersonalRootCurrent(root, path, canonical, pinned) {
		return personalFile{}, "", ErrStateCorrupt
	}
	first, err := readNativePersonalPinned(root, canonical, seed)
	if err != nil {
		return personalFile{}, "", err
	}
	last, err := readNativePersonalPinned(root, canonical, seed)
	if err != nil || !nativePersonalSnapshotsEqual(first, last) || !nativePersonalRootCurrent(root, path, canonical, pinned) {
		return personalFile{}, "", errors.Join(ErrStateCorrupt, err)
	}
	return last.file, last.baseDigest, nil
}

// A mutation is strictly one added entry, one removed entry, or one
// replacement preserving the old absolute expiry and provenance. Ensure
// the callback's claimed receipt is the actual changed record.
func validNativePersonalChange(before, after []PersonalRecord, changed PersonalRecord) bool {
	old := make(map[string]PersonalRecord, len(before))
	for _, r := range before {
		old[r.ID] = r
	}
	var added []PersonalRecord
	for _, r := range after {
		if prev, ok := old[r.ID]; ok {
			if !reflect.DeepEqual(prev, r) {
				return false
			}
			delete(old, r.ID)
		} else {
			added = append(added, r)
		}
	}
	switch {
	case len(added) == 0 && len(old) == 1:
		prev, ok := old[changed.ID]
		return ok && reflect.DeepEqual(changed, PersonalRecord{ID: prev.ID, Category: prev.Category})
	case len(added) == 1 && len(old) == 0:
		return added[0].Replaces == "" && reflect.DeepEqual(added[0], changed)
	case len(added) == 1 && len(old) == 1:
		prev, ok := old[added[0].Replaces]
		r := added[0]
		return ok && reflect.DeepEqual(r, changed) && r.Kind == prev.Kind && r.Source == prev.Source && r.Text != prev.Text &&
			r.Expires != nil && prev.Expires != nil && r.Expires.Equal(*prev.Expires)
	default:
		return false
	}
}

// nativeStatementAdoption is private to the selected verified user-statement
// flow. Its only extra state transition is marking the exact original turn as
// reviewed in the same partition write that adds the one new record.
type nativeStatementAdoption struct {
	ctx                    context.Context
	recordID               string
	entry                  PersonalEntry
	reviewedAt, validUntil time.Time
	verify                 func(time.Time) error
}

func (a *nativeStatementAdoption) timely(now time.Time) bool {
	return a != nil && a.ctx.Err() == nil && a.verify != nil && !a.reviewedAt.IsZero() && !now.Before(a.reviewedAt) && a.validUntil.Equal(a.reviewedAt.Add(5*time.Minute)) && now.Before(a.validUntil)
}
func (a *nativeStatementAdoption) available(f personalFile) bool {
	if len(f.Records) >= personal.MaxRecords || len(f.Reviewed) >= maxReviewedTurns || slices.Contains(f.Reviewed, turnKey(a.entry.Source)) {
		return false
	}
	for _, old := range f.Records {
		if old.Source == a.entry.Source || old.ID == a.recordID {
			return false
		}
	}
	return true
}

// withNativeStatementAdoption appends exactly one reviewed user self-statement.
// The caller already holds the selected conversation lock; verification must be
// a read-only proof, not another memory operation, model call or session lock.
func withNativeStatementAdoption(ctx context.Context, state, role, expected, chatID, runID, recordID string, entry PersonalEntry, reviewedAt, validUntil time.Time, verify func(time.Time) error) (personalFile, PersonalRecord, string, error) {
	fail := func(e error) (personalFile, PersonalRecord, string, error) {
		return personalFile{}, PersonalRecord{}, "", e
	}
	if e := ctx.Err(); e != nil {
		return fail(e)
	}
	if !assistantSessionID.MatchString(chatID) || !nativePersonalChatRunID.MatchString(runID) || !decisionRecordID.MatchString(recordID) ||
		entry.Source != fmt.Sprintf("用户自述 %s / %s", chatID, runID) || entry.At != nil || entry.Until != nil || !nativeSourceText(entry.Text, 1024) {
		return fail(ErrTaskConflict)
	}
	switch entry.Kind {
	case "preference", "intent", "constraint":
	default:
		return fail(ErrTaskConflict)
	}
	parsed, e := selfStatement(entry.Text)
	if e != nil || parsed.Kind != entry.Kind || parsed.Text != entry.Text {
		return fail(ErrTaskConflict)
	}
	scope, seed, e := nativePersonalMemoryScope(state, role)
	if e != nil || !slices.Contains(nativePersonalMemoryKinds(scope), entry.Kind) {
		return fail(ErrTaskConflict)
	}
	a := &nativeStatementAdoption{ctx: ctx, recordID: recordID, entry: entry, reviewedAt: reviewedAt, validUntil: validUntil, verify: verify}
	if !a.timely(time.Now()) {
		return fail(ErrTaskConflict)
	}
	return withNativePersonalMutationInternal(state, seed, expected, a, func(f *personalFile, now time.Time) (PersonalRecord, error) {
		if !a.timely(now) || !a.available(*f) {
			return PersonalRecord{}, ErrTaskConflict
		}
		// Recheck while holding the original memory partition lock.
		if e := verify(now); e != nil {
			return PersonalRecord{}, e
		}
		now = time.Now().UTC()
		if !a.timely(now) {
			return PersonalRecord{}, ErrTaskConflict
		}
		_, r, e := personal.Add(nil, seed.Category, entry, personal.DefaultTTL, now)
		if e != nil {
			return PersonalRecord{}, e
		}
		r.ID = recordID
		if r.Validate() != nil {
			return PersonalRecord{}, ErrTaskConflict
		}
		f.Records = append(slices.Clone(f.Records), r)
		return r, nil
	})
}

// withNativePersonalMutation shares the exact original per-memory-file lock
// (CLI uses flock/LockFileEx on the same inode). The caller's callback computes
// one validated change under that lock and must check cancellation before return.
func withNativePersonalMutation(state string, seed personalFile, expected string, apply func(*personalFile, time.Time) (PersonalRecord, error)) (personalFile, PersonalRecord, string, error) {
	return withNativePersonalMutationInternal(state, seed, expected, nil, apply)
}

func withNativePersonalMutationInternal(state string, seed personalFile, expected string, adoption *nativeStatementAdoption, apply func(*personalFile, time.Time) (PersonalRecord, error)) (out personalFile, record PersonalRecord, newDigest string, err error) {
	fail := func(e error) (personalFile, PersonalRecord, string, error) {
		return personalFile{}, PersonalRecord{}, "", e
	}
	if !validNativePersonalSeed(seed) || !contract.ValidEvidenceDigest(expected) || apply == nil {
		return fail(ErrTaskConflict)
	}
	path, e := assistantRoot(state)
	if e != nil {
		return fail(e)
	}
	preflightRoot, e := os.Lstat(path)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return fail(e)
	}
	// Reject stale/malformed previews before creating even a lock file.
	pre, digest, e := readNativePersonalFile(state, seed)
	if e != nil {
		return fail(e)
	}
	if adoption != nil && (!adoption.timely(time.Now()) || !adoption.available(pre)) {
		return fail(ErrTaskConflict)
	}
	if digest != expected {
		return fail(ErrTaskConflict)
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return fail(e)
	}
	if e = ensureAssistantProbeDirectory(path); e != nil {
		return fail(e)
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		return fail(e)
	}
	defer func() {
		if e := root.Close(); e != nil {
			out, record, newDigest, err = fail(errors.Join(err, e))
		}
	}()
	if preflightRoot != nil && !os.SameFile(preflightRoot, info) || !nativePersonalRootCurrent(root, path, canonical, info) {
		return fail(ErrStateCorrupt)
	}
	lease, e := lock.AcquirePrivate(filepath.Join(path, seed.name()+".lock"))
	if e != nil {
		return fail(e)
	}
	defer func() {
		if e := lease.Release(); e != nil {
			out, record, newDigest, err = fail(errors.Join(err, e))
		}
	}()
	if !nativePersonalRootCurrent(root, path, canonical, info) {
		return fail(ErrStateCorrupt)
	}
	first, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil {
		return fail(e)
	}
	if first.baseDigest != expected {
		return fail(ErrTaskConflict)
	}
	// Decode the canonical preimage into a separate copy, including the nested
	// time pointers. A private callback must not mutate the captured baseline.
	next := seed
	if !first.absent {
		raw, e := readAssistantPrivateBytesPinned(root, seed.name(), first.info, personalFileLimit)
		if e != nil {
			return fail(e)
		}
		if e = next.decode(raw); e != nil {
			return fail(e)
		}
		if !reflect.DeepEqual(first.file, next) {
			return fail(ErrStateCorrupt)
		}
	}
	before := slices.Clone(next.Records)
	changed, e := apply(&next, time.Now().UTC())
	if e != nil {
		return fail(e)
	}
	if next.Version != first.file.Version || next.Agent != first.file.Agent || next.Category != first.file.Category ||
		next.Revision != first.file.Revision || next.Digest != first.file.Digest || !reflect.DeepEqual(next.Reviewed, first.file.Reviewed) ||
		!validNativePersonalChange(first.file.Records, next.Records, changed) || changed.ID == "" || changed.Category != seed.Category {
		return fail(ErrTaskConflict)
	}
	next.markRemoved(before)
	if adoption != nil {
		// Only the exact add is allowed. Never evict an old reviewed key or
		// silently prune an expired/unrelated record to make room.
		if !adoption.timely(time.Now()) || !adoption.available(first.file) || len(next.Records) != len(first.file.Records)+1 ||
			changed.ID != adoption.recordID || changed.Entry != adoption.entry || changed.Replaces != "" ||
			changed.Expires == nil || !changed.Expires.Equal(changed.Created.Add(personal.DefaultTTL)) || !reflect.DeepEqual(next.Reviewed, first.file.Reviewed) {
			return fail(ErrTaskConflict)
		}
		expectedReviewed := append(slices.Clone(first.file.Reviewed), turnKey(adoption.entry.Source))
		next.markReviewed(turnKey(adoption.entry.Source))
		if !reflect.DeepEqual(next.Reviewed, expectedReviewed) {
			return fail(ErrStateCorrupt)
		}
	}
	raw, e := next.prepareWrite()
	if e != nil {
		return fail(e)
	}
	verified := seed
	if e = verified.decode(raw); e != nil || !reflect.DeepEqual(verified, next) {
		return fail(errors.Join(ErrStateCorrupt, e))
	}
	latest, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(first, latest) || !nativePersonalRootCurrent(root, path, canonical, info) {
		return fail(errors.Join(ErrStateCorrupt, e))
	}
	if adoption != nil {
		now := time.Now().UTC()
		if !adoption.timely(now) {
			return fail(ErrTaskConflict)
		}
		if e = adoption.verify(now); e != nil {
			return fail(e)
		}
		if !adoption.timely(time.Now()) {
			return fail(ErrTaskConflict)
		}
		// Verification might have taken time. Re-read the pinned preimage
		// once more so an ignored or replaced partition cannot be overwritten.
		latest, e = readNativePersonalPinned(root, canonical, seed)
		if e != nil || !nativePersonalSnapshotsEqual(first, latest) || !nativePersonalRootCurrent(root, path, canonical, info) {
			return fail(ErrStateCorrupt)
		}
		if !adoption.timely(time.Now()) {
			return fail(ErrTaskConflict)
		}
	}
	if e = writeAssistantData(root, seed.name(), raw); e != nil {
		return fail(e)
	}
	if e = syncAssistantProbeDir(root); e != nil {
		return fail(e)
	}
	cold, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || cold.absent || !reflect.DeepEqual(cold.file, next) || cold.baseDigest == expected || !nativePersonalRootCurrent(root, path, canonical, info) {
		return fail(errors.Join(ErrStateCorrupt, e))
	}
	return cold.file, changed, cold.baseDigest, nil
}
