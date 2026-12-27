// [INPUT]: 操作者明确选择的本机工作区及已有探索立项回执。
// [OUTPUT]: 有界已立项索引，区分完整、部分及不可用覆盖。
// [POS]: 只读原立项及持久任务证据；不是当前资料资格、执行或复盘授权。

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const discoveryAdoptionHistoryLimit = 12

// DiscoveryAdoptionHistoryEntry 只展示原已立项的选项标题和任务坐标，不返回报告正文。
type DiscoveryAdoptionHistoryEntry struct {
	StudyID        string `json:"study_id"`
	TaskID         TaskID `json:"task_id"`
	Pick           int    `json:"pick"`
	ChoiceRevision uint64 `json:"choice_revision"`
	ReportDigest   string `json:"report_digest"`
	Title          string `json:"title"`
	TaskRevision   uint64 `json:"task_revision"`
	TaskState      string `json:"task_state"`
}

// DiscoveryAdoptionHistory is an observation of the selected workspace, not
// a guarantee that every report or task is currently available.
type DiscoveryAdoptionHistory struct {
	Workspace     string                          `json:"workspace"`
	WorkspaceHash string                          `json:"workspace_hash"`
	Coverage      string                          `json:"coverage"`
	Entries       []DiscoveryAdoptionHistoryEntry `json:"entries"`
	Gaps          []string                        `json:"gaps"`
}

// ValidDiscoveryAdoptionHistoryWorkspace is the lexical part of the native
// request contract. The operation must still verify the actual canonical path.
func ValidDiscoveryAdoptionHistoryWorkspace(workspace string) bool {
	return nativeSourceText(workspace, 4096) && validDiscoveryAdoptionWorkspace(workspace) &&
		filepath.Clean(workspace) == workspace
}

func (v *DiscoveryAdoptionHistory) gap(code string) {
	if !slices.Contains(v.Gaps, code) {
		v.Gaps = append(v.Gaps, code)
		slices.Sort(v.Gaps)
	}
	if v.Coverage != "unavailable" {
		v.Coverage = "partial"
	}
}

func (v DiscoveryAdoptionHistory) unavailable(code string) DiscoveryAdoptionHistory {
	v.Coverage = "unavailable"
	v.Entries = []DiscoveryAdoptionHistoryEntry{}
	v.Gaps = []string{code}
	return v
}

func discoveryAdoptionHistoryCoverageOK(coverage string, gaps []string, n int) bool {
	if coverage != "complete" && coverage != "partial" && coverage != "unavailable" ||
		(coverage == "complete") != (len(gaps) == 0) || coverage == "unavailable" && n != 0 {
		return false
	}
	seen := map[string]bool{}
	for _, gap := range gaps {
		switch gap {
		case "root_limit", "study_limit", "invalid_receipt", "root_changed", "root_unavailable", "verification_failed", "results_limit":
		default:
			return false
		}
		if seen[gap] || (gap == "root_changed" || gap == "root_limit" || gap == "root_unavailable") && coverage != "unavailable" {
			return false
		}
		seen[gap] = true
	}
	return true
}

// readIndexedDiscoveryAdoption checks the actually opened root and the exact
// scanned receipt BEFORE materializing the two original journals. A foreign,
// replaced or newly adopting receipt must not be followed by this index.
func (s Service) readIndexedDiscoveryAdoption(ctx context.Context, g discoveryAdoptionScope, receipt DiscoveryReceipt) (out DiscoveryReport, err error) {
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if receipt.Phase != "adopted" || receipt.WorkspaceHash != g.hash || !studyID.MatchString(receipt.ID) {
		return out, ErrTaskConflict
	}
	if err = g.verify(g.scope, g.hash); err != nil {
		return out, err
	}
	err = withAssistantState(g.scope.StateDir, receipt.ID+".json", false, func(root *os.Root) error {
		if e := g.verifyRoot(root); e != nil {
			return e
		}
		var e error
		out, e = s.loadDiscoveryExact(ctx, root, g.scope.StateDir, receipt.ID, &receipt)
		if e != nil {
			return e
		}
		return g.verifyRoot(root)
	})
	if err != nil {
		return DiscoveryReport{}, err
	}
	if err = g.verify(g.scope, g.hash); err != nil {
		return DiscoveryReport{}, err
	}
	if err = ctx.Err(); err != nil {
		return DiscoveryReport{}, err
	}
	return out, nil
}

func (s Service) indexedDiscoveryAdoptionEntry(ctx context.Context, g discoveryAdoptionScope, receipt DiscoveryReceipt) (DiscoveryAdoptionHistoryEntry, error) {
	var empty DiscoveryAdoptionHistoryEntry
	r, err := s.readIndexedDiscoveryAdoption(ctx, g, receipt)
	if err != nil {
		return empty, err
	}
	// Same task identity and frozen definition verification as the original
	// by-ID adoption status, without the unnecessary plan preview.
	v, err := s.projectDiscoveryAdoptionStatus(ctx, g, r, false)
	if err != nil {
		return empty, err
	}
	if v.State != "created" || v.ID != receipt.ID || v.Workspace != g.scope.Workspace || v.WorkspaceHash != g.hash ||
		v.TaskID != receipt.TaskID || v.Pick != receipt.Pick || v.ChoiceRevision != receipt.ChoiceRevision ||
		v.ReportDigest != r.Digest || !contract.ValidEvidenceDigest(v.ReportDigest) ||
		!taskDeliverySelectionTaskID.MatchString(string(v.TaskID)) || v.TaskRevision == 0 || v.TaskRevision > 1<<53-1 ||
		v.ChoiceRevision > 1<<53-1 || v.ChoiceRevision%2 != 0 || v.Pick < 1 || v.Pick > 2 || v.Pick > len(r.Options) {
		return empty, ErrTaskConflict
	}
	switch v.TaskState {
	case "active", "paused", "cancelled", "completed":
	default:
		return empty, ErrTaskConflict
	}
	title := r.Options[v.Pick-1].Title
	if !nativeSourceText(title, 1024) {
		return empty, ErrTaskConflict
	}
	// As in the original adoption status, recheck the full original report
	// after task observation. The index retains the initially scanned identity.
	last, err := s.readIndexedDiscoveryAdoption(ctx, g, receipt)
	if err != nil || !reflect.DeepEqual(last, r) {
		return empty, ErrTaskConflict
	}
	return DiscoveryAdoptionHistoryEntry{
		StudyID: v.ID, TaskID: v.TaskID, Pick: v.Pick, ChoiceRevision: v.ChoiceRevision, ReportDigest: v.ReportDigest,
		Title: title, TaskRevision: v.TaskRevision, TaskState: v.TaskState,
	}, ctx.Err()
}

// discoveryAdoptionHistoryScopeCurrent also checks directory metadata
// across the bounded journal replay, not merely the same root identity.
// It does not claim full protection from uncooperative same-UID ABA.
func discoveryAdoptionHistoryScopeCurrent(g discoveryAdoptionScope, path string, initial os.FileInfo) bool {
	after, err := os.Lstat(path)
	return err == nil && adoptedDiscoveryInfoSame(initial, after) && g.verify(g.scope, g.hash) == nil
}

// ListDiscoveryAdoptionHistory 只索引明确工作区的历史已立项任务。未领取、
// 领取结果不明、其它工作区、损坏或无法核实的候选均不会投影为已立项。
// 只观察已有状态，无模型、当前记忆重审、复盘、工作流预览或写入。
func (s Service) ListDiscoveryAdoptionHistory(ctx context.Context, state, workspace string) (DiscoveryAdoptionHistory, error) {
	var empty DiscoveryAdoptionHistory
	invalid := errors.New("请明确选择有效的原本机工作区")
	if ctx == nil || !ValidDiscoveryAdoptionHistoryWorkspace(workspace) {
		return empty, invalid
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	scope, hash, err := (TaskScope{StateDir: state, Workspace: workspace, Config: config.Defaults()}).resolve()
	if err != nil || scope.Workspace != workspace || !contract.ValidEvidenceDigest(hash) ||
		requireIsolatedVerificationState(scope.Workspace, scope.StateDir) != nil {
		return empty, invalid
	}
	winfo, err := os.Lstat(workspace)
	if err != nil || !winfo.IsDir() {
		return empty, invalid
	}
	workspaceCurrent := func() bool {
		canonical, e := filepath.EvalSymlinks(workspace)
		after, ae := os.Lstat(workspace)
		return e == nil && ae == nil && canonical == workspace && after.IsDir() && os.SameFile(winfo, after)
	}
	v := DiscoveryAdoptionHistory{Workspace: workspace, WorkspaceHash: hash, Coverage: "complete", Entries: []DiscoveryAdoptionHistoryEntry{}, Gaps: []string{}}
	path, err := assistantRoot(scope.StateDir)
	if err != nil {
		return v.unavailable("root_unavailable"), nil
	}
	initial, err := os.Lstat(path)
	absent := errors.Is(err, os.ErrNotExist)
	if !absent && (err != nil || !initial.IsDir()) {
		return v.unavailable("root_unavailable"), nil
	}
	var g discoveryAdoptionScope
	if !absent {
		g, err = resolveDiscoveryAdoptionScope(scope.StateDir, workspace)
		if err != nil || !os.SameFile(initial, g.stateInfo) || !os.SameFile(winfo, g.info) || g.hash != hash {
			return v.unavailable("root_changed"), nil
		}
	}
	current := func() bool {
		if !workspaceCurrent() {
			return false
		}
		if absent {
			_, e := os.Lstat(path)
			return errors.Is(e, os.ErrNotExist)
		}
		return discoveryAdoptionHistoryScopeCurrent(g, path, initial)
	}
	receipts, coverage, gaps, err := listAdoptedDiscoveryReceipts(ctx, scope.StateDir, hash)
	if ctx.Err() != nil {
		return empty, ctx.Err()
	}
	if !current() {
		return v.unavailable("root_changed"), nil
	}
	if err != nil || !discoveryAdoptionHistoryCoverageOK(coverage, gaps, len(receipts)) {
		return v.unavailable("root_unavailable"), nil
	}
	v.Coverage = coverage
	v.Gaps = append(v.Gaps, gaps...)
	slices.Sort(v.Gaps)
	if coverage == "unavailable" {
		return v, nil
	}
	if absent {
		// The structural scanner proves genuine absence; if it instead saw
		// any existing receipt then the original absent root has changed.
		if len(receipts) != 0 {
			return v.unavailable("root_changed"), nil
		}
		return v, nil
	}
	slices.SortFunc(receipts, func(a, b DiscoveryReceipt) int { return strings.Compare(a.ID, b.ID) })
	if len(receipts) > discoveryAdoptionHistoryLimit {
		// Bound expensive journal materialization as well as the output. A
		// candidate beyond the limit is not evidence of a verified row.
		receipts = receipts[:discoveryAdoptionHistoryLimit]
		v.gap("results_limit")
	}
	seenStudies, seenTasks := map[string]bool{}, map[TaskID]bool{}
	for _, receipt := range receipts {
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		if !current() {
			return v.unavailable("root_changed"), nil
		}
		if seenStudies[receipt.ID] || seenTasks[receipt.TaskID] {
			v.gap("verification_failed")
			continue
		}
		row, e := s.indexedDiscoveryAdoptionEntry(ctx, g, receipt)
		if e != nil {
			v.gap("verification_failed")
			continue
		}
		seenStudies[row.StudyID], seenTasks[row.TaskID] = true, true
		v.Entries = append(v.Entries, row)
	}
	if ctx.Err() != nil {
		return empty, ctx.Err()
	}
	if !current() {
		return v.unavailable("root_changed"), nil
	}
	return v, nil
}
