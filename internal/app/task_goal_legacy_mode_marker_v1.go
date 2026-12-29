// [INPUT]: 原父作用域写锁、已重新核对的旧目标候选。
// [OUTPUT]: 仅首次旧模式尝试的不可变排他标记；不授权准备、执行或验收。
// [POS]: 与 DAG 授权槽共用控制目录及父锁，标记缺失不是历史无操作的证明。
package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"runtime"
	"strings"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

type goalLegacyModeMarkerV1 struct {
	Kind                 string `json:"kind"`
	GoalID               TaskID `json:"goal_id"`
	GoalRevision         uint64 `json:"goal_revision"`
	ParentScopeDigest    string `json:"parent_scope_digest"`
	GoalDefinitionDigest string `json:"goal_definition_digest"`
	AcceptanceDigest     string `json:"acceptance_digest"`
	FirstTaskID          TaskID `json:"first_task_id"`
	FirstCriterionID     string `json:"first_criterion_id"`
	FirstTaskRevision    uint64 `json:"first_task_revision"`
	FirstSequenceDigest  string `json:"first_sequence_digest"`
	MarkerDigest         string `json:"marker_digest"`
}

func goalLegacyModeNameV1(goal TaskID, revision uint64) string {
	grant, _ := goalDeferredNamesForGoalV1(goal, revision)
	return strings.TrimSuffix(grant, "-grant.v1") + "-legacy-mode.v1"
}

// Called by DAG grant/claim under the same parent lock. Any historical marker,
// valid or malformed, reserves the Goal revision for the old mode.
func requireGoalDAGLegacyModeAbsentV1(base *os.Root, goal TaskID, revision uint64) error {
	if base == nil || !taskPlannerTextAllowed(string(goal)) || revision == 0 {
		return ErrTaskConflict
	}
	if _, e := base.Lstat(goalLegacyModeNameV1(goal, revision)); !errors.Is(e, os.ErrNotExist) {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

func (m goalLegacyModeMarkerV1) valid() bool {
	if m.Kind != "goal_legacy_mode_v1" || !taskPlannerTextAllowed(string(m.GoalID)) || !taskPlannerTextAllowed(string(m.FirstTaskID)) || m.GoalID == m.FirstTaskID || m.GoalRevision == 0 || m.FirstTaskRevision == 0 || !contract.ValidAcceptanceIdentifier(m.FirstCriterionID) || !validResidentDigest(m.ParentScopeDigest) || !validResidentDigest(m.GoalDefinitionDigest) || !validResidentDigest(m.AcceptanceDigest) || !validResidentDigest(m.FirstSequenceDigest) || !validResidentDigest(m.MarkerDigest) {
		return false
	}
	got := m.MarkerDigest
	m.MarkerDigest = ""
	want, e := canonicaljson.Fingerprint("yifold.goal-legacy-mode.marker.v1", m)
	return e == nil && got == want
}

// reserveLegacyGoalModeV1 is called only after the original route revalidates
// its selection under the parent workspace lock. It records mode, not approval,
// and does not refresh any old grant or make a previously invalid call valid.
func (service Service) reserveLegacyGoalModeV1(ctx context.Context, scope TaskScope, hash string, next GoalNextTaskPreview, childRevision uint64) error {
	if ctx == nil || ctx.Err() != nil {
		return ErrTaskConflict
	}
	// A native reserved parent cannot acquire legacy mode even if its old file slot is empty.
	goal, e := service.GetTask(ctx, scope, next.GoalTaskID)
	if e != nil || goal.HasGoalDAGParentAuthorityV1() || goal.Revision != next.GoalRevision || goal.WorkspaceHash != hash {
		return errors.Join(ErrTaskConflict, e)
	}
	if e := rejectLegacyGoalGrantModeV1(scope, hash, next.GoalTaskID, next.GoalRevision); e != nil {
		return e
	}
	// DAG v1 is not admissible on other platforms or overlapping canonical roots.
	// Preserve ordinary legacy behavior there; do not create host-control files.
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil
	}
	w, _, e := hostctrl.ResolveDirectory(scope.Workspace)
	if e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	s, _, e := hostctrl.ResolveDirectory(scope.StateDir)
	if e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	if hostctrl.PathWithin(w, s) || hostctrl.PathWithin(s, w) {
		return nil
	}
	control, e := ResolveRuntimeHostControlScope(w, s)
	if e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	physical, e := goalContinuationPhysicalScopeV1(control)
	if e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	acceptance, structured, e := goal.Definition.Contract()
	if e != nil || !structured {
		return errors.Join(ErrTaskConflict, e)
	}
	definition, e := canonicaljson.Fingerprint("yifold.goal-legacy-mode.goal-definition.v1", goal.Definition)
	if e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	want := goalLegacyModeMarkerV1{Kind: "goal_legacy_mode_v1", GoalID: goal.ID, GoalRevision: goal.Revision, ParentScopeDigest: physical, GoalDefinitionDigest: definition, AcceptanceDigest: acceptance.Digest, FirstTaskID: next.TaskID, FirstCriterionID: next.CriterionID, FirstTaskRevision: childRevision, FirstSequenceDigest: next.SequenceDigest}
	want.MarkerDigest, e = canonicaljson.Fingerprint("yifold.goal-legacy-mode.marker.v1", want)
	if e != nil || !want.valid() {
		return errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(true)
	if e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	defer base.Close()
	name := goalLegacyModeNameV1(goal.ID, goal.Revision)
	if _, e = base.Lstat(name); e == nil {
		got, body, info, err := goalDeferredReceipt[goalLegacyModeMarkerV1](base, name)
		if err != nil || !got.valid() || got.GoalID != want.GoalID || got.GoalRevision != want.GoalRevision || got.ParentScopeDigest != want.ParentScopeDigest || got.GoalDefinitionDigest != want.GoalDefinitionDigest || got.AcceptanceDigest != want.AcceptanceDigest {
			return errors.Join(ErrTaskConflict, err)
		}
		if e = goalDAGControlBaseContainsV1(control, base, goalSequenceFilePinV2{Name: name, Raw: body, Info: info}); e != nil {
			return errors.Join(ErrTaskConflict, e)
		}
		return rejectLegacyGoalGrantModeV1(scope, hash, goal.ID, goal.Revision)
	} else if !errors.Is(e, os.ErrNotExist) {
		return errors.Join(ErrTaskConflict, e)
	}
	raw, e := canonicaljson.Marshal(want)
	if e != nil || len(raw) > goalContinuationReceiptLimit {
		return errors.Join(ErrTaskConflict, e)
	}
	// Fsync the parent state directory to make a newly created control directory durable.
	state, e := os.Open(control.StateDir)
	if e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	stat, se := state.Stat()
	if se != nil || !os.SameFile(stat, hostctrl.StateIdentity(control)) {
		_ = state.Close()
		return errors.Join(ErrTaskConflict, se)
	}
	if e = errors.Join(state.Sync(), state.Close()); e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = rejectLegacyGoalGrantModeV1(scope, hash, goal.ID, goal.Revision); e != nil || ctx.Err() != nil {
		return errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	if e = writeResidentReceipt(base, name, raw); e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	got, body, info, e := goalDeferredReceipt[goalLegacyModeMarkerV1](base, name)
	if e != nil || got != want || !bytes.Equal(raw, body) {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = goalDAGControlBaseContainsV1(control, base, goalSequenceFilePinV2{Name: name, Raw: body, Info: info}); e != nil {
		return errors.Join(ErrTaskConflict, e)
	}
	return rejectLegacyGoalGrantModeV1(scope, hash, goal.ID, goal.Revision)
}
