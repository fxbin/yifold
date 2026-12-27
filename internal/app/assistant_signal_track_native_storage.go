package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// 原生入口不建索引或另一份账本。超出有界扫描时不推断“没有重复委托”。
const (
	nativeTrackMaxEntries     = 4096
	nativeTrackMaxCheckpoints = 256
	nativeTrackMaxScanBytes   = 16 << 20
)

func nativeTrackCheckpoint(root *os.Root, id string, info os.FileInfo) (personal.Mandate, error) {
	name := id + ".json"
	raw, err := readAssistantPrivateBytesPinned(root, name, info, personalFileLimit)
	if err != nil {
		return personal.Mandate{}, err
	}
	var record assistantCheckpoint[personal.Mandate]
	if json.Unmarshal(raw, &record) != nil || record.Value.ID != id || record.Value.Validate() != nil {
		return personal.Mandate{}, ErrStateCorrupt
	}
	canonical, err := checkpointBytes(name, record.Value)
	if err != nil || !bytes.Equal(canonical, raw) {
		return personal.Mandate{}, ErrStateCorrupt
	}
	return record.Value, nil
}

func nativeTrackInitial(m personal.Mandate, agent string) bool {
	return m.Validate() == nil && m.AgentDigest == agent && m.Spec.Signal != nil && m.Spec.Signal.MatchBytes > 0 &&
		m.State == "active" && m.Revision == 1 && m.History != nil && len(m.History) == 0 && m.Next.Equal(m.Created) && m.Updated.Equal(m.Created)
}

func nativeTrackSourceCurrent(f personalFile, m personal.Mandate, now time.Time) bool {
	b := m.Spec.Signal
	for _, r := range f.Records {
		if b == nil || r.ID != b.RecordID {
			continue
		}
		if r.Kind != "signal" || !nativeMemoryDisplayable(r) || nativeMemoryState(r, now) != "active" || !tools.ValidPublicSourceURL(r.Source) ||
			r.Created.After(m.Created) || m.Spec.Until.After(*r.Expires) || len(r.Text) > 512 || b.MatchBytes <= 0 || b.MatchBytes > len(r.Text) || !utf8.ValidString(r.Text[:b.MatchBytes]) {
			return false
		}
		digest, err := signalDigest(f.Agent, r.Entry)
		return err == nil && b.Baseline == digest
	}
	return false
}

func scanNativeSignalTrack(ctx context.Context, root *os.Root, candidate personal.Mandate, now time.Time) (personal.Mandate, bool, error) {
	var empty personal.Mandate
	d, err := root.Open(".")
	if err != nil {
		return empty, false, err
	}
	defer d.Close()
	names, err := d.Readdirnames(nativeTrackMaxEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return empty, false, err
	}
	if len(names) > nativeTrackMaxEntries {
		return empty, false, ErrStateCorrupt
	}
	var found personal.Mandate
	var count int
	var total int64
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return empty, false, err
		}
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !personal.ValidMandateID(id) {
			continue
		}
		count++
		info, err := root.Lstat(name)
		if err != nil || count > nativeTrackMaxCheckpoints || !probePrivateFile(info, personalFileLimit) {
			return empty, false, ErrStateCorrupt
		}
		total += info.Size()
		if total > nativeTrackMaxScanBytes {
			return empty, false, ErrStateCorrupt
		}
		m, err := nativeTrackCheckpoint(root, id, info)
		if err != nil {
			return empty, false, err
		}
		if m.AgentDigest != candidate.AgentDigest || m.Spec.Signal == nil || *m.Spec.Signal != *candidate.Spec.Signal || m.State == "revoked" || !now.Before(m.Spec.Until) || len(m.History) >= m.Spec.Checks || m.Phase(now) == personal.SignalLost {
			continue
		}
		if now.Before(m.Updated) || found.ID != "" {
			return empty, false, ErrStateCorrupt
		}
		found = m
	}
	return found, found.ID != "", nil
}

func findNativeSignalTrack(ctx context.Context, state string, candidate personal.Mandate, now time.Time) (personal.Mandate, bool, error) {
	var empty personal.Mandate
	_, seed, err := nativePersonalMemoryScope(state, "explorer")
	if err != nil || !nativeTrackInitial(candidate, seed.Agent) || now.IsZero() {
		return empty, false, ErrTaskConflict
	}
	path, err := assistantRoot(state)
	if err != nil {
		return empty, false, err
	}
	root, info, err := openAssistantProbeRoot(path)
	if err != nil {
		return empty, false, err
	}
	defer root.Close()
	m, ok, err := scanNativeSignalTrack(ctx, root, candidate, now)
	if !probeRootCurrent(root, path, info) {
		return empty, false, ErrStateCorrupt
	}
	return m, ok, err
}

// 原生登记共享既有委托锁和原始记忆分区锁。只限制原生登记之间的重复，旧 CLI 不持有此记忆锁。
func claimNativeSignalTrack(ctx context.Context, state, baseDigest string, candidate personal.Mandate, validUntil time.Time) (out personal.Mandate, err error) {
	_, seed, err := nativePersonalMemoryScope(state, "explorer")
	if err != nil || !nativeTrackInitial(candidate, seed.Agent) || !contract.ValidEvidenceDigest(baseDigest) {
		return out, ErrTaskConflict
	}
	timely := func(now time.Time) bool {
		return !now.Before(candidate.Created) && validUntil.After(candidate.Created) && !validUntil.After(candidate.Spec.Until) && now.Before(validUntil)
	}
	if !timely(time.Now()) {
		return out, ErrTaskConflict
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	path, err := assistantRoot(state)
	if err != nil {
		return out, err
	}
	canonical, err := canonicalNativePersonalRoot(path)
	if err != nil {
		return out, err
	}
	root, info, err := openAssistantProbeRoot(path)
	if err != nil {
		return out, err
	}
	finish := func(e error) {
		if e != nil {
			out = personal.Mandate{}
			err = errors.Join(err, e)
		}
	}
	defer func() { finish(root.Close()) }()
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, info) }
	name := candidate.ID + ".json"
	pre, err := readNativePersonalPinned(root, canonical, seed)
	if err != nil {
		return out, err
	}
	if !current() || pre.absent || pre.baseDigest != baseDigest || !nativeTrackSourceCurrent(pre.file, candidate, time.Now()) {
		return out, ErrTaskConflict
	}
	// 固定 ID 的既有锁也是领取痕迹；若进程在发布前消失，不在同一 ID 上补领。
	if _, e := root.Lstat(name); !errors.Is(e, os.ErrNotExist) {
		return out, ErrTaskConflict
	}
	if err = writeResidentReceipt(root, name+".lock", nil); err != nil {
		return out, err
	}
	for _, file := range []string{name, seed.name()} {
		lease, e := lock.AcquirePrivate(filepath.Join(path, file+".lock"))
		if e != nil {
			return out, e
		}
		defer func() { finish(lease.Release()) }()
		if !current() {
			return out, ErrStateCorrupt
		}
	}
	if _, e := root.Lstat(name); !errors.Is(e, os.ErrNotExist) {
		return out, ErrTaskConflict
	}
	first, err := readNativePersonalPinned(root, canonical, seed)
	if err != nil {
		return out, err
	}
	if !nativePersonalSnapshotsEqual(pre, first) {
		return out, ErrTaskConflict
	}
	_, found, err := scanNativeSignalTrack(ctx, root, candidate, time.Now())
	if err != nil {
		return out, err
	}
	if found {
		return out, ErrTaskConflict
	}
	last, err := readNativePersonalPinned(root, canonical, seed)
	if err != nil {
		return out, err
	}
	now := time.Now()
	if !current() || !nativePersonalSnapshotsEqual(first, last) || !nativeTrackSourceCurrent(last.file, candidate, now) || !timely(now) {
		return out, ErrTaskConflict
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if _, err = writeAssistantProbeRecord(root, name, candidate); err != nil {
		return out, err
	}
	stat, err := root.Lstat(name)
	if err != nil {
		return out, ErrStateCorrupt
	}
	cold, err := nativeTrackCheckpoint(root, candidate.ID, stat)
	if err != nil || !current() {
		return out, ErrStateCorrupt
	}
	expected, e := checkpointBytes(name, candidate)
	actual, ae := checkpointBytes(name, cold)
	if e != nil || ae != nil || !bytes.Equal(expected, actual) {
		return out, ErrStateCorrupt
	}
	return cold, nil
}

// 冷读不创建锁或目录，不输出其他角色或普通日程；首次确实不存在与损坏分开返回。
func readNativeSignalTrack(ctx context.Context, state, id string) (personal.Mandate, bool, error) {
	var empty personal.Mandate
	if !personal.ValidMandateID(id) {
		return empty, false, ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return empty, false, err
	}
	_, seed, err := nativePersonalMemoryScope(state, "explorer")
	if err != nil {
		return empty, false, err
	}
	path, err := assistantRoot(state)
	if err != nil {
		return empty, false, err
	}
	root, info, err := openAssistantProbeRoot(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, again := os.Lstat(path); errors.Is(again, os.ErrNotExist) {
			return empty, false, nil
		}
		return empty, false, ErrStateCorrupt
	}
	if err != nil {
		return empty, false, err
	}
	defer root.Close()
	name := id + ".json"
	stat, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		_, claimErr := root.Lstat(name + ".lock")
		if _, again := root.Lstat(name); errors.Is(again, os.ErrNotExist) && errors.Is(claimErr, os.ErrNotExist) && probeRootCurrent(root, path, info) {
			return empty, false, nil
		}
		return empty, false, ErrStateCorrupt
	}
	if err != nil {
		return empty, false, err
	}
	m, err := nativeTrackCheckpoint(root, id, stat)
	if err != nil || !probeRootCurrent(root, path, info) || m.AgentDigest != seed.Agent || m.Spec.Signal == nil {
		return empty, false, ErrStateCorrupt
	}
	return m, true, nil
}
