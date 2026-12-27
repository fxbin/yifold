// [INPUT]: 已限定的内置角色记忆身份、原分区版本和一次明确写入计划。
// [OUTPUT]: 原分区同锁 CAS、原子耐久发布及精确新修订冷读。
// [POS]: 不读取连接配置、其他角色或用户定义，不补领不重试，不创建额外账本。
package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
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

// withNativePersonalMutation shares the exact original per-memory-file lock
// (CLI uses flock/LockFileEx on the same inode). The caller's callback computes
// one validated change under that lock and must check cancellation before return.
func withNativePersonalMutation(state string, seed personalFile, expected string, apply func(*personalFile, time.Time) (PersonalRecord, error)) (out personalFile, record PersonalRecord, newDigest string, err error) {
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
	_, digest, e := readNativePersonalFile(state, seed)
	if e != nil {
		return fail(e)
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
