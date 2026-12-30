//go:build darwin || linux

package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
)

type persistedProgressWireB419 struct {
	GraphDigest         string `json:"graph_digest"`
	GrantDigest         string `json:"grant_digest"`
	ReviewOnly          bool   `json:"review_only"`
	HistoryCompleteness string `json:"history_completeness"`
	Capacity            string `json:"capacity"`
	DispatchAuthorized  bool   `json:"dispatch_authorized"`
	AllListedAccepted   bool   `json:"all_listed_accepted"`
	Items               []struct {
		TaskID           TaskID   `json:"task_id"`
		TaskRevision     uint64   `json:"task_revision"`
		GoalCriterionID  string   `json:"goal_criterion_id"`
		Status           string   `json:"status"`
		ClaimObservation string   `json:"claim_observation"`
		ClaimDigest      string   `json:"claim_digest"`
		BlockedBy        []TaskID `json:"blocked_by"`
	} `json:"items"`
}

func TestGoalDAGPersistedProgressB419ActualBranches(t *testing.T) {
	f := goalDAGPreviewFixture(t, 6)
	for i := 3; i < 6; i++ {
		f.items[i].DependsOn = []TaskID{f.items[i-3].TaskID}
	}
	p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	g, e := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, goalDAGGrantDecisionV1{GraphDigest: p.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("a", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
	a, e := f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, f.items[0])
	if e != nil || !a.Prepared {
		t.Fatal("original prepared root missing", e)
	}
	b, e := f.svc.reserveGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, f.items[1])
	if e != nil {
		t.Fatal("original consumed claim missing", e)
	}
	expected := map[TaskID]string{f.items[0].TaskID: a.ClaimDigest, f.items[1].TaskID: b.ClaimDigest}
	before := goalDAGSnapshotV1(t, f.scopes()...)
	for i, want := range []string{"prepared_without_human_acceptance", "claimed_unknown"} {
		root := f.items[i]
		got, e := f.svc.readGoalDAGDependencyGateV1(t.Context(), f.parent, p.Plan, g.GrantDigest, f.items[i+3], []goalDAGDependencySelectionV1{{Item: root, ClaimDigest: expected[root.TaskID]}})
		if e != nil || got.Ready || !got.ReviewOnly || len(got.Blocked) != 1 || got.Blocked[0].TaskID != root.TaskID || got.Blocked[0].Status != want {
			t.Fatal("original B132 blocked branch evidence missing", e)
		}
	}
	parent, e := observeGoalDAGScopeV1(f.parent)
	if e != nil || parent.pinDatabases(false) != nil {
		t.Fatal("parent evidence missing", e)
	}
	_, control, _, e := goalContinuationScopeV1(f.parent)
	if e != nil {
		t.Fatal(e)
	}
	controlBase, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		t.Fatal(e)
	}
	defer controlBase.Close()
	// 确认其它原节点确为原冷读 Task 及未观察到领取，而非由缺失状态推断。
	for i := 2; i < 6; i++ {
		item := f.items[i]
		raw := dagPrepareColdTaskV1(t, item)
		if raw.SchemaVersion != task.SchemaVersion || raw.WorkflowBinding != nil || raw.State != task.Active || raw.Revision != item.Plan.TaskRevision || goalDAGAbsentV1(controlBase, goalContinuationClaimNameForCriterionV1(p.Plan.GoalID, p.Plan.GoalRevision, item.GoalCriterionID)) != nil {
			t.Fatal("original unbound branch not confirmed")
		}
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("original B132 evidence read modified state")
	}
	// 旧源码中没有新的公开 App 方法。先独立证明实际 B132 两个分支和原未绑定
	// 事实，再触发缺口标记；不是单纯的不存在方法测试或编译失败。
	method := reflect.ValueOf(f.svc).MethodByName("ReadGoalDAGPersistedProgressV1")
	if !method.IsValid() {
		t.Fatal("OLD_PERSISTED_GOAL_DAG_PROGRESS_GAP_CONFIRMED: original B132 prepared and claimed_unknown blocked branches plus other unbound rows observed")
	}
	read := func(svc Service, graph, grant string, items []GoalDAGPreviewItemV1, claims map[TaskID]string) (persistedProgressWireB419, error) {
		t.Helper()
		m := reflect.ValueOf(svc).MethodByName("ReadGoalDAGPersistedProgressV1")
		out := m.Call([]reflect.Value{reflect.ValueOf(t.Context()), reflect.ValueOf(f.parent), reflect.ValueOf(p.Plan), reflect.ValueOf(graph), reflect.ValueOf(grant), reflect.ValueOf(items), reflect.ValueOf(claims)})
		var got persistedProgressWireB419
		raw, e := json.Marshal(out[0].Interface())
		if e != nil || json.Unmarshal(raw, &got) != nil {
			t.Fatal("invalid wire", e)
		}
		if !out[1].IsNil() {
			return got, out[1].Interface().(error)
		}
		return got, nil
	}
	got, e := read(f.svc, p.Digest, g.GrantDigest, f.items, expected)
	if e != nil || !got.ReviewOnly || got.GraphDigest != p.Digest || got.GrantDigest != g.GrantDigest || got.Capacity != "not_evaluated" || got.HistoryCompleteness != "not_established" || got.DispatchAuthorized || got.AllListedAccepted || len(got.Items) != 6 {
		t.Fatal("wrong persisted review", e, got)
	}
	for i, input := range f.items {
		index := slices.IndexFunc(got.Items, func(row struct {
			TaskID           TaskID   `json:"task_id"`
			TaskRevision     uint64   `json:"task_revision"`
			GoalCriterionID  string   `json:"goal_criterion_id"`
			Status           string   `json:"status"`
			ClaimObservation string   `json:"claim_observation"`
			ClaimDigest      string   `json:"claim_digest"`
			BlockedBy        []TaskID `json:"blocked_by"`
		}) bool {
			return row.TaskID == input.TaskID
		})
		if index < 0 {
			t.Fatal("missing original node")
		}
		row := got.Items[index]
		want, claim, rev := "admitted", "not_observed", input.Plan.TaskRevision
		if i == 0 {
			want, claim, rev = "prepared_without_human_acceptance", "recorded", rev+1
		}
		if i == 1 {
			want, claim = "claimed_unknown", "recorded"
		}
		if row.Status != want || row.ClaimObservation != claim || row.ClaimDigest != expected[input.TaskID] || row.TaskRevision != rev || row.GoalCriterionID != input.GoalCriterionID || !slices.Equal(row.BlockedBy, input.DependsOn) {
			t.Fatal("wrong exact branch observation", row)
		}
	}
	reordered := slices.Clone(f.items)
	slices.Reverse(reordered)
	cold, e := read(Service{}, p.Digest, g.GrantDigest, reordered, expected)
	if e != nil || !reflect.DeepEqual(got, cold) {
		t.Fatal("cold original progress changed", e)
	}
	fail := func(graph, grant string, items []GoalDAGPreviewItemV1, claims map[TaskID]string) {
		t.Helper()
		view, e := read(f.svc, graph, grant, items, claims)
		if !errors.Is(e, ErrTaskConflict) || !reflect.DeepEqual(view, persistedProgressWireB419{}) {
			t.Fatal("unavailable graph emitted progress", e, view)
		}
	}
	badDigest := "sha256:" + strings.Repeat("b", 64)
	fail(badDigest, g.GrantDigest, f.items, expected)
	fail(p.Digest, badDigest, f.items, expected)
	fail(p.Digest, g.GrantDigest, f.items[:5], expected)
	dup := slices.Clone(f.items)
	dup[5] = dup[0]
	fail(p.Digest, g.GrantDigest, dup, expected)
	stale := slices.Clone(f.items)
	stale[2].Plan.TaskRevision++
	fail(p.Digest, g.GrantDigest, stale, expected)
	alias := slices.Clone(f.items)
	alias[2].Scope = alias[0].Scope
	fail(p.Digest, g.GrantDigest, alias, expected)
	fail(p.Digest, g.GrantDigest, f.items, map[TaskID]string{f.items[2].TaskID: badDigest})
	fail(p.Digest, g.GrantDigest, f.items, map[TaskID]string{f.items[1].TaskID: badDigest})
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("read or rejected graph modified original state")
	}
	// 无指定领取摘要时仍从当前原记录观察两条已领取根及未观察到领取的其它分支。
	before = goalDAGSnapshotV1(t, f.scopes()...)
	if observed, e := read(Service{}, p.Digest, g.GrantDigest, f.items, map[TaskID]string{}); e != nil || !reflect.DeepEqual(got, observed) {
		t.Fatal("current claim observation depended on caller expectations", e)
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("unbound claim expectation read modified fixture")
	}
	// 临时移动本测试自己的 B132 原领取，验证已知领取消失不降级；
	// 随后保留同一原 inode 和字节恢复，以独立测试父任务漂移。
	claimName := goalContinuationClaimNameForCriterionV1(p.Plan.GoalID, p.Plan.GoalRevision, f.items[1].GoalCriterionID)
	retained := claimName + ".retained-b419"
	originalClaim, e := controlBase.Lstat(claimName)
	if e != nil || !originalClaim.Mode().IsRegular() {
		t.Fatal("original claim not present", e)
	}
	originalBytes, e := controlBase.ReadFile(claimName)
	if e != nil {
		t.Fatal(e)
	}
	if e = goalDAGAbsentV1(controlBase, retained); e != nil {
		t.Fatal(e)
	}
	if e = controlBase.Rename(claimName, retained); e != nil {
		t.Fatal(e)
	}
	if e = goalDAGAbsentV1(controlBase, claimName); e != nil {
		t.Fatal("expected original claim absence", e)
	}
	before = goalDAGSnapshotV1(t, f.scopes()...)
	fail(p.Digest, g.GrantDigest, f.items, expected)
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("missing claim read modified fixture")
	}
	if e = controlBase.Rename(retained, claimName); e != nil {
		t.Fatal(e)
	}
	restoredClaim, er := controlBase.Lstat(claimName)
	restoredBytes, eb := controlBase.ReadFile(claimName)
	if er != nil || eb != nil || !os.SameFile(originalClaim, restoredClaim) || originalClaim.Mode() != restoredClaim.Mode() ||
		!originalClaim.ModTime().Equal(restoredClaim.ModTime()) || !bytes.Equal(originalBytes, restoredBytes) {
		t.Fatal("original B132 claim restoration differs", er, eb)
	}
	before = goalDAGSnapshotV1(t, f.scopes()...)
	if intact, e := read(Service{}, p.Digest, g.GrantDigest, f.items, expected); e != nil || !reflect.DeepEqual(got, intact) {
		t.Fatal("intact original claims not verified before independent parent pause", e)
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("intact claims cold read changed state")
	}
	if _, e = f.svc.PauseTask(t.Context(), f.parent, f.goal.ID, f.goal.Revision); e != nil {
		t.Fatal(e)
	}
	before = goalDAGSnapshotV1(t, f.scopes()...)
	fail(p.Digest, g.GrantDigest, f.items, expected)
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("stale parent read wrote state")
	}
}
