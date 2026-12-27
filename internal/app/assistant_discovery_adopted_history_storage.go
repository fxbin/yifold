package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	adoptedDiscoveryRootLimit  = 4096
	adoptedDiscoveryStudyLimit = 128
	// Allocate at most 8 MiB of exact descriptor reads per sample. Every successful
	// initial observation is re-read at its original size before returning (16 MiB total).
	adoptedDiscoverySampleBytesLimit = 8 << 20
	adoptedDiscoveryGapRoot          = "root_unavailable"
	adoptedDiscoveryGapRootLimit     = "root_limit"
	adoptedDiscoveryGapStudyLimit    = "study_limit"
	adoptedDiscoveryGapInvalid       = "invalid_receipt"
	adoptedDiscoveryGapChanged       = "root_changed"
)

func adoptedDiscoveryRecordNames(root *os.Root) ([]string, bool, error) {
	d, err := root.Open(".")
	if err != nil {
		return nil, false, err
	}
	names, readErr := d.Readdirnames(adoptedDiscoveryRootLimit + 1)
	closeErr := d.Close()
	if (readErr != nil && !errors.Is(readErr, io.EOF)) || closeErr != nil {
		return nil, false, ErrStateCorrupt
	}
	if len(names) > adoptedDiscoveryRootLimit {
		return nil, true, nil
	}
	// Mislabeled aliases are receipt candidates (unverified), not silently ignored.
	// Original .json.lock files and unrelated personal/mandate/chat roots are never opened.
	names = slices.DeleteFunc(names, func(name string) bool {
		lower := strings.ToLower(name)
		return !strings.HasPrefix(lower, "study_") || !strings.HasSuffix(lower, ".json")
	})
	slices.Sort(names)
	return names, false, nil
}

func adoptedDiscoveryInfoSame(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() &&
		a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func adoptedDiscoveryRootCurrent(root *os.Root, path, canonical string, info os.FileInfo) bool {
	if !detachedObservationDirectoryInfo(info) || !nativePersonalRootCurrent(root, path, canonical, info) {
		return false
	}
	pinned, pinErr := root.Stat(".")
	actual, pathErr := os.Lstat(path)
	return pinErr == nil && pathErr == nil && detachedObservationDirectoryInfo(pinned) &&
		detachedObservationDirectoryInfo(actual) && adoptedDiscoveryInfoSame(info, pinned) && adoptedDiscoveryInfoSame(info, actual)
}

func adoptedDiscoveryFileInfo(info os.FileInfo) bool {
	return probePrivateFile(info, personalFileLimit) && detachedObservationFileInfo(info) && info.Mode().IsRegular() &&
		info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0
}

// Check the physical descriptor before reading any payload. Read at most its
// already reserved exact size; reject links, replacement, growth or close
// failures. Use the same canonical checkpoint envelope as loadCheckpoint,
// without opening an unpinned second file or loading original Journal text.
func readAdoptedDiscoveryReceiptPinned(root *os.Root, name string, expected os.FileInfo) (DiscoveryReceipt, []byte, error) {
	var envelope assistantCheckpoint[DiscoveryReceipt]
	if !adoptedDiscoveryFileInfo(expected) {
		return DiscoveryReceipt{}, nil, ErrStateCorrupt
	}
	f, err := openAssistantData(root, name)
	if err != nil {
		return DiscoveryReceipt{}, nil, ErrStateCorrupt
	}
	opened, err := f.Stat()
	if err != nil || !adoptedDiscoveryFileInfo(opened) || !adoptedDiscoveryInfoSame(expected, opened) {
		_ = f.Close()
		return DiscoveryReceipt{}, nil, ErrStateCorrupt
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, expected.Size()))
	end, endErr := f.Stat()
	closeErr := f.Close()
	actual, actualErr := root.Lstat(name)
	if readErr != nil || endErr != nil || closeErr != nil || actualErr != nil ||
		int64(len(raw)) != expected.Size() || !adoptedDiscoveryFileInfo(end) || !adoptedDiscoveryFileInfo(actual) ||
		!adoptedDiscoveryInfoSame(expected, end) || !adoptedDiscoveryInfoSame(expected, actual) {
		return DiscoveryReceipt{}, nil, ErrStateCorrupt
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return DiscoveryReceipt{}, nil, ErrStateCorrupt
	}
	canonical, err := checkpointBytes(name, envelope.Value)
	if err != nil || !bytes.Equal(raw, canonical) || !adoptedDiscoveryReceiptShape(name, envelope.Value) {
		return DiscoveryReceipt{}, nil, ErrStateCorrupt
	}
	return envelope.Value, raw, nil
}

func adoptedDiscoveryCompleteRef(r DiscoveryRun) bool {
	return assistantSessionID.MatchString(r.Session) && nativePersonalChatClaimRunID.MatchString(string(r.ID)) &&
		contract.ValidEvidenceDigest(r.Config)
}

func adoptedDiscoveryReceiptShape(name string, r DiscoveryReceipt) bool {
	if !studyID.MatchString(r.ID) || r.ID+".json" != name || !contract.ValidEvidenceDigest(r.InputDigest) ||
		r.InputDigest != "sha256:"+strings.TrimPrefix(r.ID, "study_") ||
		!validDiscoveryChoice(r) || r.ChoiceRevision > taskDeliverySelectionMaxJSInteger || verifyNativeDiscoveryReceipt(r) != nil {
		return false
	}
	if r.Selection == nil {
		if r.SelectionConfirm != "" {
			return false
		}
	} else if validateSelection(*r.Selection) != nil || !contract.ValidEvidenceDigest(r.SelectionConfirm) {
		return false
	}
	switch r.Phase {
	case "proposal_started", "proposal_complete", "proposal_stopped", "challenge_started", "challenge_complete", "challenge_stopped", "awaiting_choice", "dismissed":
		if r.TaskID != "" || r.Pick != 0 || r.WorkspaceHash != "" {
			return false
		}
	case "adopting", "adopted":
		if r.Pick < 1 || r.Pick > assistant.DiscoveryCandidates || !contract.ValidEvidenceDigest(r.WorkspaceHash) {
			return false
		}
		if r.Phase == "adopted" {
			if !taskDeliverySelectionTaskID.MatchString(string(r.TaskID)) {
				return false
			}
		} else if r.TaskID != "" {
			return false
		}
	default:
		return false
	}
	// Older stopped CLI records may legitimately contain an incomplete Run ref.
	// Only phases that expect a complete review must claim two complete distinct refs.
	switch r.Phase {
	case "challenge_complete", "awaiting_choice", "dismissed", "adopting", "adopted":
		return adoptedDiscoveryCompleteRef(r.Planner) && adoptedDiscoveryCompleteRef(r.Reviewer) &&
			r.Planner.Session != r.Reviewer.Session && r.Planner.ID != r.Reviewer.ID && r.Planner.Config != r.Reviewer.Config
	default:
		return true
	}
}

type adoptedDiscoveryObservation struct {
	name    string
	info    os.FileInfo
	raw     []byte
	receipt DiscoveryReceipt
}

// listAdoptedDiscoveryReceipts 仅枚举原私有助手根的有限结构回执。不会 materialize
// 原报告、读取 Journal、打开其它工作区、创建文件、加锁或联系外部服务。
func listAdoptedDiscoveryReceipts(ctx context.Context, state, workspaceHash string) (rows []DiscoveryReceipt, coverage string, gaps []string, err error) {
	unavailable := func(gap string) ([]DiscoveryReceipt, string, []string, error) {
		return []DiscoveryReceipt{}, "unavailable", []string{gap}, nil
	}
	if ctx == nil || !contract.ValidEvidenceDigest(workspaceHash) {
		return nil, "", nil, ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return nil, "", nil, err
	}
	// The existing strict owner/single-link metadata primitive is proved on
	// Mac/Linux. It must not turn unsupported filesystems into a false empty list.
	if !detachedTaskParallelObservationPlatform() {
		return unavailable(adoptedDiscoveryGapRoot)
	}
	path, err := assistantRoot(state)
	if err != nil {
		return unavailable(adoptedDiscoveryGapRoot)
	}
	canonical, err := canonicalNativePersonalRoot(path)
	if err != nil {
		return unavailable(adoptedDiscoveryGapRoot)
	}
	root, info, err := openAssistantProbeRoot(path)
	if errors.Is(err, os.ErrNotExist) {
		again, ce := canonicalNativePersonalRoot(path)
		_, missing := os.Lstat(path)
		if e := ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if ce == nil && again == canonical && errors.Is(missing, os.ErrNotExist) {
			return []DiscoveryReceipt{}, "complete", []string{}, nil
		}
		return unavailable(adoptedDiscoveryGapRoot)
	}
	if err != nil {
		return unavailable(adoptedDiscoveryGapRoot)
	}
	defer func() {
		if ce := root.Close(); ce != nil && err == nil {
			rows, coverage, gaps, err = unavailable(adoptedDiscoveryGapRoot)
		}
	}()
	current := func() bool { return adoptedDiscoveryRootCurrent(root, path, canonical, info) }
	if !current() {
		return unavailable(adoptedDiscoveryGapRoot)
	}
	names, over, err := adoptedDiscoveryRecordNames(root)
	if err != nil {
		return unavailable(adoptedDiscoveryGapRoot)
	}
	if over {
		return unavailable(adoptedDiscoveryGapRootLimit)
	}
	if !current() {
		return unavailable(adoptedDiscoveryGapChanged)
	}
	coverage, gaps = "complete", []string{}
	partial := func(gap string) {
		coverage = "partial"
		if !slices.Contains(gaps, gap) {
			gaps = append(gaps, gap)
		}
	}
	candidates := names
	if len(candidates) > adoptedDiscoveryStudyLimit {
		partial(adoptedDiscoveryGapStudyLimit)
		candidates = candidates[:adoptedDiscoveryStudyLimit]
	}
	observations := make([]adoptedDiscoveryObservation, 0, len(candidates))
	remaining := int64(adoptedDiscoverySampleBytesLimit)
	for _, name := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, "", nil, err
		}
		if !current() {
			return unavailable(adoptedDiscoveryGapChanged)
		}
		if !strings.HasSuffix(name, ".json") || !studyID.MatchString(strings.TrimSuffix(name, ".json")) {
			partial(adoptedDiscoveryGapInvalid)
			continue
		}
		info, e := root.Lstat(name)
		if e != nil || !adoptedDiscoveryFileInfo(info) {
			partial(adoptedDiscoveryGapInvalid)
			continue
		}
		if info.Size() > remaining {
			partial(adoptedDiscoveryGapStudyLimit)
			break
		}
		remaining -= info.Size()
		receipt, raw, e := readAdoptedDiscoveryReceiptPinned(root, name, info)
		if e != nil {
			partial(adoptedDiscoveryGapInvalid)
			continue
		}
		observations = append(observations, adoptedDiscoveryObservation{name, info, raw, receipt})
	}
	// Re-read all valid candidates (including out-of-scope/non-adopted receipts)
	// under the same physical root and byte reservation. A changed earlier receipt
	// cannot masquerade as absent/complete in the requested workspace.
	rows = []DiscoveryReceipt{}
	for _, ob := range observations {
		if e := ctx.Err(); e != nil {
			return nil, "", nil, e
		}
		if !current() {
			return unavailable(adoptedDiscoveryGapChanged)
		}
		receipt, raw, e := readAdoptedDiscoveryReceiptPinned(root, ob.name, ob.info)
		if e != nil || !bytes.Equal(raw, ob.raw) {
			return unavailable(adoptedDiscoveryGapChanged)
		}
		if receipt.Phase == "adopted" && receipt.WorkspaceHash == workspaceHash {
			rows = append(rows, ob.receipt)
		}
	}
	again, over, e := adoptedDiscoveryRecordNames(root)
	if e != nil || over || !current() || !slices.Equal(again, names) {
		return unavailable(adoptedDiscoveryGapChanged)
	}
	if e := ctx.Err(); e != nil {
		return nil, "", nil, e
	}
	return rows, coverage, gaps, nil
}
