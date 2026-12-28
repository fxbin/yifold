//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/domain"
)

func checkCompletedGoalFollowupDraftB101(t *testing.T, f twoRoundGoalFixture, g *goalContinuationFixture, parent app.TaskView, receipt app.GoalAggregateAcceptanceReceiptV1, handoff string, old app.GoalAggregateAcceptanceReceiptV1, runs map[domain.RunID][]domain.Event, counts func() [4]int, retain func()) {
	t.Helper()
	// 旧路径仍仅允许 active 原目标：completed 不是未覆盖缺项。
	if out := f.run(t, cli.ExitFailed, "task", "draft-goal-next-batch", handoff, "--max-model-requests", "4", "--limit", "2"); len(out) != 0 {
		t.Fatal("old active-only route widened")
	}
	service := app.Service{}
	q := app.CompletedGoalFollowupQueryV1{SourceParentTaskID: parent.ID, ResultRevision: 2, ReviewDigest: receipt.Review.Digest, DecisionDigest: receipt.DecisionDigest,
		CriterionIDs: []string{"large-unit", "large-composition"}, Purpose: "Independently recheck accepted large-input behavior before considering another later change", ProposedMaxModelRequests: 4, ProposedTotalModelRequests: 8}
	args := func(x app.CompletedGoalFollowupQueryV1) []string {
		a := []string{"task", "review-completed-goal-followup", string(x.SourceParentTaskID), "--result-revision", strconv.FormatUint(x.ResultRevision, 10), "--expect-review-digest", x.ReviewDigest, "--expect-decision-digest", x.DecisionDigest,
			"--purpose", x.Purpose, "--max-model-requests", strconv.FormatUint(x.ProposedMaxModelRequests, 10), "--total-model-requests", strconv.FormatUint(x.ProposedTotalModelRequests, 10)}
		for _, id := range x.CriterionIDs {
			a = append(a, "--criterion", id)
		}
		return a
	}
	catalog := func() app.TaskCatalogPage {
		return twoRoundJSON[app.TaskCatalogPage](t, f.run(t, 0, "task", "list", "--limit", "100"))
	}
	beforeCatalog := catalog()
	if beforeCatalog.NextCursor != "" || len(beforeCatalog.Tasks) < 8 {
		t.Fatal("incomplete original Task catalog")
	}
	originalRows := map[app.TaskID]app.Task{}
	for _, id := range append([]app.TaskID{parent.ID}, receipt.Review.Children[0].Pin.TaskID, receipt.Review.Children[1].Pin.TaskID) {
		originalRows[id] = f.get(t, id).Task
	}
	// 冷读不创建 SQLite 边车或修改存储；旧工作区 Git 数据也保持原样。
	head := f.git(t, "rev-parse", "HEAD")
	tree := f.git(t, "rev-parse", "HEAD^{tree}")
	if f.git(t, "status", "--porcelain") != "" {
		t.Fatal("fixture not clean")
	}
	indexPath := filepath.Join(f.workspace, ".git", "index")
	dbPath := filepath.Join(f.state, "workspaces", receipt.Review.WorkspaceHash, "tasks.db")
	type pin struct {
		info os.FileInfo
		raw  []byte
	}
	readPin := func(p string) pin {
		t.Helper()
		i, e := os.Lstat(p)
		if e != nil || !i.Mode().IsRegular() {
			t.Fatal("missing original local evidence", p, e)
		}
		raw, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		return pin{i, raw}
	}
	same := func(p string, prior pin) {
		t.Helper()
		now := readPin(p)
		if !os.SameFile(now.info, prior.info) || !bytes.Equal(now.raw, prior.raw) || now.info.Mode() != prior.info.Mode() {
			t.Fatal("read-only candidate changed physical evidence", p)
		}
	}
	dbBefore, indexBefore := readPin(dbPath), readPin(indexPath)
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(dbPath + suffix); !os.IsNotExist(e) {
			t.Fatal("not cold original tasks database", suffix, e)
		}
	}

	raw := f.run(t, 0, args(q)...)
	view := twoRoundJSON[app.CompletedGoalFollowupDraftV1](t, raw)
	direct, e := service.ReviewCompletedGoalFollowupDraftV1(t.Context(), g.scope, q)
	if e != nil || !reflect.DeepEqual(direct, view) || view.Version != 1 || !view.ReviewOnly || view.Status != "drafted" || view.SourceParentTaskID != parent.ID || view.SourceResultRevision != 2 ||
		view.SourceReviewDigest != receipt.Review.Digest || view.SourceDecisionDigest != receipt.DecisionDigest || view.SourceAcceptanceDigest != parent.Definition.AcceptanceDigest ||
		view.ScopeDigest != receipt.Review.ScopeDigest || view.WorkspaceHash != receipt.Review.WorkspaceHash || view.CurrentConfigFingerprint != g.scope.Config.Fingerprint() ||
		view.Purpose != q.Purpose || view.ProposedMaxModelRequests != 4 || view.ProposedTotalModelRequests != 8 || len(view.Items) != 2 || !strings.Contains(view.CandidateGoal, q.Purpose) ||
		view.CandidateAcceptance.Validate() != nil || !reflect.DeepEqual(view.CandidateAcceptance.Criteria, parent.Definition.Criteria) {
		t.Fatal("new exact follow-up candidate", view, e)
	}
	unsigned := view
	unsigned.Digest = ""
	digest, e := canonicaljson.Fingerprint("yifold.goal.completed-followup-draft.v1", unsigned)
	if e != nil || digest != view.Digest {
		t.Fatal("candidate identity only", e)
	}
	for i, item := range view.Items {
		if !reflect.DeepEqual(item.Criterion, parent.Definition.Criteria[i]) || item.Source != receipt.Review.Children[i].AcceptedCriterion || item.ProposedMaxModelRequests != 4 || len(item.MissingChecks) != 0 || item.Deliverable == "" || item.StopCondition == "" {
			t.Fatal("candidate detached from selected historical criterion", item)
		}
	}
	for _, hidden := range []string{string(old.Review.ParentTaskID), old.Review.Digest, old.DecisionDigest, receipt.Decision.Reason, old.Decision.Reason, parent.Definition.Goal,
		receipt.Review.CurrentWorkspaceObservation, string(receipt.Review.Children[0].Worker.RunID), string(receipt.Review.Children[1].Program.RunID), f.workspace, f.state} {
		if hidden == "" || bytes.Contains(raw, []byte(hidden)) {
			t.Fatal("candidate leaked nonselected/old private or execution material")
		}
	}
	sub := q
	sub.CriterionIDs = []string{"large-unit"}
	sub.ProposedTotalModelRequests = 4
	subRaw := f.run(t, 0, args(sub)...)
	sv := twoRoundJSON[app.CompletedGoalFollowupDraftV1](t, subRaw)
	if len(sv.Items) != 1 || len(sv.CandidateAcceptance.Criteria) != 1 || sv.Items[0].Source != receipt.Review.Children[0].AcceptedCriterion || sv.ProposedTotalModelRequests != 4 || sv.Digest == view.Digest ||
		bytes.Contains(subRaw, []byte(parent.Definition.Criteria[1].Statement)) || bytes.Contains(subRaw, []byte(receipt.Review.Children[1].Pin.TaskID)) ||
		bytes.Contains(subRaw, []byte(receipt.Review.Children[1].AcceptedCriterion.ReviewRunID)) {
		t.Fatal("selected subset disclosed other criterion/child")
	}
	reordered := q
	reordered.CriterionIDs = []string{"large-composition", "large-unit"}
	if got := twoRoundJSON[app.CompletedGoalFollowupDraftV1](t, f.run(t, 0, args(reordered)...)); !reflect.DeepEqual(got, view) {
		t.Fatal("parent contract order not deterministic")
	}
	// 现配置缺项只影响新的建议，不抹去历史验收或声称当前检查通过。
	missing := g.scope
	missing.Config.Verification.Commands = nil
	for _, c := range g.scope.Config.Verification.Commands {
		if c.ID != "all-test" {
			missing.Config.Verification.Commands = append(missing.Config.Verification.Commands, c)
		}
	}
	mv, e := service.ReviewCompletedGoalFollowupDraftV1(t.Context(), missing, q)
	if e != nil || mv.Status != "checks_missing" || mv.CurrentConfigFingerprint == view.CurrentConfigFingerprint || mv.SourceDecisionDigest != view.SourceDecisionDigest ||
		len(mv.Items) != 2 || !reflect.DeepEqual(mv.Items[1].MissingChecks, []string{"all-test"}) || len(mv.Items[0].MissingChecks) != 0 || mv.Digest == view.Digest {
		t.Fatal("current missing check historical boundary", mv, e)
	}
	for _, c := range []struct {
		name   string
		exit   int
		change func(*app.CompletedGoalFollowupQueryV1)
	}{
		{"other valid source review", cli.ExitFailed, func(x *app.CompletedGoalFollowupQueryV1) { x.ReviewDigest = old.Review.Digest }},
		{"other valid source decision", cli.ExitFailed, func(x *app.CompletedGoalFollowupQueryV1) { x.DecisionDigest = old.DecisionDigest }},
		{"other valid parent", cli.ExitFailed, func(x *app.CompletedGoalFollowupQueryV1) { x.SourceParentTaskID = old.Review.ParentTaskID }},
		{"ordinary completed child", cli.ExitFailed, func(x *app.CompletedGoalFollowupQueryV1) {
			x.SourceParentTaskID = receipt.Review.Children[0].Pin.TaskID
		}},
		{"unknown criterion", cli.ExitFailed, func(x *app.CompletedGoalFollowupQueryV1) { x.CriterionIDs = []string{"large-unit", "unknown"} }},
		{"duplicate criterion", cli.ExitUsage, func(x *app.CompletedGoalFollowupQueryV1) { x.CriterionIDs = []string{"large-unit", "large-unit"} }},
		{"old revision", cli.ExitUsage, func(x *app.CompletedGoalFollowupQueryV1) { x.ResultRevision = 1 }},
		{"wrong proposed total", cli.ExitUsage, func(x *app.CompletedGoalFollowupQueryV1) { x.ProposedTotalModelRequests = 9 }},
		{"overflow proposed", cli.ExitUsage, func(x *app.CompletedGoalFollowupQueryV1) { x.ProposedMaxModelRequests = ^uint64(0) }},
		{"control text", cli.ExitUsage, func(x *app.CompletedGoalFollowupQueryV1) { x.Purpose = "new\nother" }},
	} {
		bad := q
		c.change(&bad)
		if got, e := service.ReviewCompletedGoalFollowupDraftV1(t.Context(), g.scope, bad); e == nil || !reflect.DeepEqual(got, app.CompletedGoalFollowupDraftV1{}) {
			t.Fatal("invalid direct query returned proposal", c.name)
		}
		if got := f.run(t, c.exit, args(bad)...); len(got) != 0 {
			t.Fatal("invalid CLI query emitted output", c.name)
		}
	}
	foreign := f
	foreign.state = t.TempDir()
	if got := foreign.run(t, cli.ExitFailed, args(q)...); len(got) != 0 {
		t.Fatal("foreign scope candidate")
	}
	if entries, e := os.ReadDir(foreign.state); e != nil || len(entries) != 0 {
		t.Fatal("read-only foreign scope created state", e)
	}
	alias := f
	alias.workspace = filepath.Join(t.TempDir(), "workspace-alias")
	if e := os.Symlink(f.workspace, alias.workspace); e != nil {
		t.Fatal(e)
	}
	if got := alias.run(t, cli.ExitFailed, args(q)...); len(got) != 0 {
		t.Fatal("physical alias returned candidate")
	}
	if out := f.run(t, cli.ExitUsage, append(args(q), "--allow-complete")...); len(out) != 0 {
		t.Fatal("candidate accepted a permission flag")
	}
	if got := catalog(); !reflect.DeepEqual(got, beforeCatalog) {
		t.Fatal("candidate wrote Task catalog")
	}
	same(dbPath, dbBefore)
	same(indexPath, indexBefore)
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(dbPath + suffix); !os.IsNotExist(e) {
			t.Fatal("candidate created task DB sidecar", suffix, e)
		}
	}
	// 另一次明确普通创建只复制用户选择的新合同，不消费草案摘要和旧授权。
	createArgs := []string{"task", "create", view.CandidateGoal}
	for _, c := range view.CandidateAcceptance.Criteria {
		createArgs = append(createArgs, "--accept", c.Statement, "--check", strings.Join(c.Checks, ","), "--criterion-id", c.ID)
	}
	newTask := twoRoundJSON[app.Task](t, f.run(t, 0, createArgs...))
	if newTask.ID == parent.ID || newTask.Revision != 1 || newTask.State != task.Active || newTask.WorkflowBinding != nil || newTask.Completion != nil || newTask.GoalAggregateAcceptance != nil || newTask.Definition.Goal != view.CandidateGoal ||
		newTask.Definition.AcceptanceDigest != view.CandidateAcceptance.Digest || !reflect.DeepEqual(newTask.Definition.Criteria, view.CandidateAcceptance.Criteria) || newTask.Definition.IssueSource != nil {
		t.Fatal("explicit new ordinary candidate task", newTask)
	}
	newView := f.get(t, newTask.ID)
	if !reflect.DeepEqual(newView.Task, newTask) || len(newView.Assignments) != 0 || newView.Workflow != nil {
		t.Fatal("new user-created Task already dispatched")
	}
	afterCatalog := catalog()
	var oldCatalog []app.TaskCatalogItem
	found := false
	for _, item := range afterCatalog.Tasks {
		if item.ID == newTask.ID {
			found = true
			if item.LatestRun != nil || item.WorkflowID != "" || item.State != task.Active || item.Revision != 1 {
				t.Fatal("new task catalog binding")
			}
			continue
		}
		oldCatalog = append(oldCatalog, item)
	}
	if !found || afterCatalog.NextCursor != "" || !reflect.DeepEqual(oldCatalog, beforeCatalog.Tasks) {
		t.Fatal("new explicit creation changed prior Task catalog")
	}
	for id, row := range originalRows {
		if got := f.get(t, id); !reflect.DeepEqual(got.Task, row) {
			t.Fatal("original second Goal row changed", id)
		}
	}
	now, e := service.ReadGoalAggregateAcceptanceV1(t.Context(), g.scope, parent.ID, 2, receipt.Review.Digest, receipt.DecisionDigest)
	if e != nil || !reflect.DeepEqual(now, receipt) {
		t.Fatal("source goal history changed", e)
	}
	if !reflect.DeepEqual(g.journals(t, 18), runs) || counts() != ([4]int{3, 2, 3, 2}) {
		t.Fatal("new candidate/ordinary explicit creation dispatched or changed original 18 Journals")
	}
	retain()
	same(indexPath, indexBefore)
	if f.git(t, "rev-parse", "HEAD") != head || f.git(t, "rev-parse", "HEAD^{tree}") != tree || f.git(t, "status", "--porcelain") != "" {
		t.Fatal("candidate changed project tree")
	}
	checkCompletedGoalFollowupCreationB102(t, f, g, parent, receipt, newTask, runs, counts, retain)
	t.Log("B101 actual completed Goal exact historical followup, explicit selected subset and fresh separate proposed cap, current missing checks only, zero Task/Run/authority/physical requests or DB changes during review; separately explicit ordinary new active rev1 no binding/Run; prior two accepted parents/six children/18 Journals and three grants/four claims unchanged")
}
