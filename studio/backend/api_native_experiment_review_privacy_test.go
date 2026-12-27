package desktop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func TestNativeDiscoveryOutcomeDTOPrivacy(t *testing.T) {
	exact := func(typ reflect.Type, names ...string) {
		t.Helper()
		if typ.NumField() != len(names) {
			t.Fatal("unexpected native outcome DTO fields", typ)
		}
		for _, name := range names {
			if _, ok := typ.FieldByName(name); !ok {
				t.Fatal("missing field", name)
			}
		}
	}
	exact(reflect.TypeOf(NativeDiscoveryOutcomeStatusRequest{}), "ID", "Workspace")
	review := reflect.TypeOf(NativeDiscoveryOutcomeReviewRequest{})
	exact(review, "ID", "Workspace", "ReportDigest", "TaskID", "Decision", "Text", "Source", "ExpectedTaskRevision", "ExpectedReportID", "Minutes")
	rev, _ := review.FieldByName("ExpectedTaskRevision")
	prev, _ := review.FieldByName("ExpectedReportID")
	if rev.Type != reflect.TypeOf((*uint64)(nil)) || prev.Type != reflect.TypeOf((*string)(nil)) {
		t.Fatal("explicit task revision/previous report identity required")
	}
	exact(reflect.TypeOf(NativeDiscoveryOutcomeConfirmRequest{}), "NativeDiscoveryOutcomeReviewRequest", "Confirm")
	for _, name := range []string{"ReadDiscoveryOutcomeNative", "PreviewDiscoveryOutcomeNative", "ConfirmDiscoveryOutcomeNative"} {
		m, ok := reflect.TypeOf((*Service)(nil)).MethodByName(name)
		if !ok || m.Type.NumIn() != 3 || m.Type.NumOut() != 2 {
			t.Fatal("unexpected native bridge signature", name)
		}
	}
}

func requireNativeOutcomeDenied(t *testing.T, svc *Service, q NativeDiscoveryOutcomeReviewRequest) {
	t.Helper()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	denied := func(v any, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "原生") || !zeroNativeSignalResult(v) {
			t.Fatal("server entered native outcome", err)
		}
	}
	for _, ctx := range []context.Context{t.Context(), canceled} {
		v, err := svc.ReadDiscoveryOutcomeNative(ctx, NativeDiscoveryOutcomeStatusRequest{ID: q.ID, Workspace: q.Workspace})
		denied(v, err)
		p, err := svc.PreviewDiscoveryOutcomeNative(ctx, q)
		denied(p, err)
		v, err = svc.ConfirmDiscoveryOutcomeNative(ctx, NativeDiscoveryOutcomeConfirmRequest{NativeDiscoveryOutcomeReviewRequest: q, Confirm: "sha256:" + strings.Repeat("1", 64)})
		denied(v, err)
	}
}

func TestNativeDiscoveryOutcomeServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server build only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-a-directory")
	if err := os.WriteFile(bad, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, bad)
	}
	before := nativeSignalTree(t, home)
	rev, prev := uint64(1), ""
	requireNativeOutcomeDenied(t, &Service{}, NativeDiscoveryOutcomeReviewRequest{ID: "study_" + strings.Repeat("0", 64), Workspace: bad, ReportDigest: "sha256:" + strings.Repeat("0", 64), TaskID: "synthetic", Decision: "hold", Text: "synthetic observation", Source: "synthetic source", Minutes: 1, ExpectedTaskRevision: &rev, ExpectedReportID: &prev})
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server modified isolated state")
	}
}

// 真正已采用的报告和普通持久任务；模型仅为 seedNativeDiscovery 的两个合成 Journal 响应。
func seedNativeOutcome(t *testing.T) (nativeDiscoveryFixture, string, string, app.TaskView) {
	t.Helper()
	f := seedNativeDiscovery(t, false)
	a, b := nativeAdoptionWorkspaces(t, f)
	svc := app.Service{}
	// 真正产生旧报告摘要：搁置/重开改变选择修订，立项本身不会改变报告摘要。
	dismissed, err := svc.ChooseDiscovery(t.Context(), app.DiscoveryChoiceRequest{ID: f.report.ID, StateDir: f.state, Action: "dismiss", Reason: "not_now", ExpectedRevision: 0, Confirm: f.report.Digest})
	if err != nil || dismissed.ChoiceRevision != 1 {
		t.Fatal(dismissed, err)
	}
	reopened, err := svc.ChooseDiscovery(t.Context(), app.DiscoveryChoiceRequest{ID: f.report.ID, StateDir: f.state, Action: "reopen", ExpectedRevision: 1, Confirm: dismissed.Digest})
	if err != nil || reopened.ChoiceRevision != 2 || reopened.Digest == f.report.Digest {
		t.Fatal(reopened, err)
	}
	adopted, err := svc.AdoptDiscovery(t.Context(), app.Adoption{ID: f.report.ID, StateDir: f.state, Workspace: a, Pick: 1, Confirm: reopened.Digest})
	if err != nil {
		t.Fatal(err)
	}
	task, err := svc.GetTask(t.Context(), app.TaskScope{StateDir: f.state, Workspace: a, Config: config.Defaults()}, adopted.Task.ID)
	if err != nil || task.Revision != 1 || string(task.State) != "active" {
		t.Fatal(task, err)
	}
	return f, a, b, task
}

func nativeOutcomeMemoryPath(f nativeDiscoveryFixture) string {
	return filepath.Join(f.state, "assistant-v1", "personal-"+strings.TrimPrefix(f.scope.Agent.Fingerprint(), "sha256:")+"-memory.json")
}

func nativeOutcomeRequest(f nativeDiscoveryFixture, workspace string, task app.TaskView, oldID string, t *testing.T) NativeDiscoveryOutcomeReviewRequest {
	t.Helper()
	r, err := (app.Service{}).DiscoveryHistory(t.Context(), f.state, f.report.ID)
	if err != nil || r.Phase != "adopted" || r.Digest == "" || r.TaskID != task.ID {
		t.Fatal(r, err)
	}
	rev := task.Revision
	return NativeDiscoveryOutcomeReviewRequest{ID: r.ID, Workspace: workspace, ReportDigest: r.Digest, TaskID: string(task.ID), ExpectedTaskRevision: &rev, ExpectedReportID: &oldID, Decision: "continue", Minutes: 17, Text: "合成访谈有人询问，尚无购买证据", Source: "合成访谈记录 #1"}
}

func nativeOutcomeOnlyMemoryChanged(t *testing.T, f nativeDiscoveryFixture, before map[string]nativeSignalTestFile) {
	t.Helper()
	after := nativeSignalTree(t, f.home)
	key, err := filepath.Rel(f.home, nativeOutcomeMemoryPath(f))
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != len(after) || before[key] == after[key] {
		t.Fatal("not exactly one existing memory file update")
	}
	for path, old := range before {
		if path != key && after[path] != old {
			t.Fatal("unrelated state changed", path)
		}
	}
}

func TestNativeDiscoveryOutcomePrivacy(t *testing.T) {
	f, a, b, task := seedNativeOutcome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	q := nativeOutcomeRequest(f, a, task, "", t)
	statusReq := NativeDiscoveryOutcomeStatusRequest{ID: q.ID, Workspace: a}
	before := nativeSignalTree(t, f.home)
	if !nativeAttentionEnabled {
		requireNativeOutcomeDenied(t, svc, q)
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
			t.Fatal("server side effect")
		}
		return
	}
	noChange := func() {
		t.Helper()
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 || f.provider.calls.Load() != 2 {
			t.Fatal("read/rejection caused write or model")
		}
	}
	checkTask := func(want app.TaskView) {
		t.Helper()
		actual, err := (app.Service{}).GetTask(ctx, app.TaskScope{StateDir: f.state, Workspace: a, Config: config.Defaults()}, task.ID)
		if err != nil || !reflect.DeepEqual(actual, want) || actual.Completion != nil || len(actual.Assignments) != 0 || actual.Workflow != nil || actual.WorkflowBinding != nil {
			t.Fatal("outcome modified task or execution", err)
		}
		nativeAdoptionTaskCatalog(t, f.state, a, 1)
	}
	status := func(want string, expectedTask app.TaskView, id string) app.ExperimentOutcomeNativeView {
		t.Helper()
		cold := nativeSignalTestBridge(t, &calls)
		v, err := cold.ReadDiscoveryOutcomeNative(ctx, statusReq)
		if err != nil || v.StudyID != q.ID || v.Pick != 1 || v.ReportDigest != q.ReportDigest || v.Workspace != a || v.WorkspaceHash != expectedTask.WorkspaceHash || string(v.TaskID) != q.TaskID || v.TaskRevision != expectedTask.Revision || v.TaskState != string(expectedTask.State) || v.ReportAuthority != "user_reported_unverified" || v.ReportState != want || (v.Report != nil) != (want == "reported") || (v.Report != nil && v.Report.ID != id) {
			t.Fatal("unexpected cold status", v, err)
		}
		return v
	}
	status("no_current_report", task, "")
	noChange()
	p, err := svc.PreviewDiscoveryOutcomeNative(ctx, q)
	if err != nil || p.StudyID != q.ID || p.TaskRevision != task.Revision || p.ReportState != "no_current_report" || p.ExpectedReportID != "" || p.Decision != q.Decision || p.Minutes != q.Minutes || p.EntryKind != "signal" || !strings.Contains(p.EntryText, q.Text) || !strings.Contains(p.EntryText, q.Source) || !strings.Contains(p.EntryText, "未独立核实") || p.ConfirmDigest == "" || p.ConfirmDigest == q.ReportDigest {
		t.Fatal("preview mismatch", p, err)
	}
	noChange()
	confirm := NativeDiscoveryOutcomeConfirmRequest{NativeDiscoveryOutcomeReviewRequest: q, Confirm: p.ConfirmDigest}
	for _, edit := range []func(*NativeDiscoveryOutcomeReviewRequest){
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.ID = "../outside" },
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.Workspace = "" },
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.Workspace = b },
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.Workspace = f.home },
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.ReportDigest = f.report.Digest },
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.TaskID = "" },
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.ExpectedTaskRevision = nil },
		func(r *NativeDiscoveryOutcomeReviewRequest) { v := uint64(2); r.ExpectedTaskRevision = &v },
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.ExpectedReportID = nil },
		func(r *NativeDiscoveryOutcomeReviewRequest) { v := "unknown"; r.ExpectedReportID = &v },
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.Decision = "execute" },
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.Minutes = 0 },
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.Text = "" },
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.Text = "bad\u202econtrol" },
		func(r *NativeDiscoveryOutcomeReviewRequest) { r.Source = "" },
	} {
		bad := q
		edit(&bad)
		if v, e := svc.PreviewDiscoveryOutcomeNative(ctx, bad); e == nil || !zeroNativeSignalResult(v) {
			t.Fatal("invalid preview accepted", e)
		}
		badConfirm := confirm
		badConfirm.NativeDiscoveryOutcomeReviewRequest = bad
		if v, e := svc.ConfirmDiscoveryOutcomeNative(ctx, badConfirm); e == nil || !zeroNativeSignalResult(v) {
			t.Fatal("invalid confirm accepted", e)
		}
		noChange()
	}
	// 有效的不同陈述不是原预览的授权；版本与内容均必须有显式确认。
	for _, edit := range []func(*NativeDiscoveryOutcomeConfirmRequest){
		func(r *NativeDiscoveryOutcomeConfirmRequest) { r.Confirm = q.ReportDigest },
		func(r *NativeDiscoveryOutcomeConfirmRequest) { r.Decision = "hold" },
		func(r *NativeDiscoveryOutcomeConfirmRequest) { r.Minutes++ },
		func(r *NativeDiscoveryOutcomeConfirmRequest) { r.Text += " changed" },
		func(r *NativeDiscoveryOutcomeConfirmRequest) { r.Source += " changed" },
	} {
		bad := confirm
		edit(&bad)
		if v, e := svc.ConfirmDiscoveryOutcomeNative(ctx, bad); e == nil || !zeroNativeSignalResult(v) {
			t.Fatal("changed confirmation accepted", e)
		}
		noChange()
	}
	if v, e := svc.ReadDiscoveryOutcomeNative(ctx, NativeDiscoveryOutcomeStatusRequest{ID: q.ID, Workspace: b}); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("foreign workspace got task or report", e)
	}
	alias := filepath.Join(t.TempDir(), "workspace-alias")
	if e := os.Symlink(a, alias); e == nil {
		aliasReq := q
		aliasReq.Workspace = alias
		aliasPreview, e := svc.PreviewDiscoveryOutcomeNative(ctx, aliasReq)
		if e != nil || aliasPreview.Workspace != a || aliasPreview.WorkspaceHash != task.WorkspaceHash {
			t.Fatal("alias did not resolve to chosen workspace", e)
		}
		if e = os.Remove(alias); e != nil {
			t.Fatal(e)
		}
		if e = os.Symlink(b, alias); e != nil {
			t.Fatal(e)
		}
		if v, e := svc.ConfirmDiscoveryOutcomeNative(ctx, NativeDiscoveryOutcomeConfirmRequest{NativeDiscoveryOutcomeReviewRequest: aliasReq, Confirm: aliasPreview.ConfirmDigest}); e == nil || !zeroNativeSignalResult(v) {
			t.Fatal("retargeted alias confirmed", e)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatal(e)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if v, e := svc.ReadDiscoveryOutcomeNative(canceled, statusReq); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("canceled read", e)
	}
	if v, e := svc.PreviewDiscoveryOutcomeNative(canceled, q); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("canceled preview", e)
	}
	if v, e := svc.ConfirmDiscoveryOutcomeNative(canceled, confirm); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("canceled confirmation", e)
	}
	noChange()
	// 真实 task 修订变化必须淘汰旧 preview，即使个人资料仍未变化。
	paused, e := (app.Service{}).PauseTask(ctx, app.TaskScope{StateDir: f.state, Workspace: a, Config: config.Defaults()}, task.ID, task.Revision)
	if e != nil || paused.Revision != 2 || string(paused.State) != "paused" {
		t.Fatal(paused, e)
	}
	pausedTask, e := (app.Service{}).GetTask(ctx, app.TaskScope{StateDir: f.state, Workspace: a, Config: config.Defaults()}, task.ID)
	if e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, f.home)
	if v, e := svc.ConfirmDiscoveryOutcomeNative(ctx, confirm); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("old actual task revision confirmed", e)
	}
	status("no_current_report", pausedTask, "")
	noChange()
	q.ExpectedTaskRevision = &pausedTask.Revision
	p, e = svc.PreviewDiscoveryOutcomeNative(ctx, q)
	if e != nil || p.TaskRevision != 2 || p.TaskState != "paused" || p.ConfirmDigest == confirm.Confirm {
		t.Fatal("new task state not bound", p, e)
	}
	noChange()
	confirm = NativeDiscoveryOutcomeConfirmRequest{NativeDiscoveryOutcomeReviewRequest: q, Confirm: p.ConfirmDigest}
	// 真正的记忆分区锁竞争，不伪称一次已经成功的提交。
	lease, e := lock.Acquire(nativeOutcomeMemoryPath(f) + ".lock")
	if e != nil {
		t.Fatal(e)
	}
	locked := nativeSignalTree(t, f.home)
	if v, e := svc.ConfirmDiscoveryOutcomeNative(ctx, confirm); e == nil || !zeroNativeSignalResult(v) {
		_ = lease.Release()
		t.Fatal("locked partition confirmed", e)
	}
	if !reflect.DeepEqual(locked, nativeSignalTree(t, f.home)) {
		_ = lease.Release()
		t.Fatal("lock contention altered isolated state")
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, f.home)
	status("no_current_report", pausedTask, "")
	noChange()
	// 显式再次读取预览、手动确认；没有后台自动执行或重试。
	p, e = svc.PreviewDiscoveryOutcomeNative(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	confirm.Confirm = p.ConfirmDigest
	oldRows, e := f.scope.All()
	if e != nil {
		t.Fatal(e)
	}
	saved, e := svc.ConfirmDiscoveryOutcomeNative(ctx, confirm)
	if e != nil || saved.Report == nil || saved.Report.Kind != "signal" || saved.Report.Text != p.EntryText || saved.SavedRecordID == "" || saved.Report.ID != saved.SavedRecordID || saved.TaskRevision != 2 || saved.TaskState != "paused" {
		t.Fatal(saved, e)
	}
	nativeOutcomeOnlyMemoryChanged(t, f, before)
	rows, e := f.scope.All()
	if e != nil || len(rows) != len(oldRows)+1 {
		t.Fatal("not exactly one new memory", e)
	}
	for i := range oldRows {
		if !reflect.DeepEqual(oldRows[i], rows[i]) {
			t.Fatal("unrelated memory changed")
		}
	}
	current := saved.Report.ID
	firstExpiry := saved.Report.ExpiresAt
	before = nativeSignalTree(t, f.home)
	status("reported", pausedTask, current)
	checkTask(pausedTask)
	noChange()
	if v, e := svc.ConfirmDiscoveryOutcomeNative(ctx, confirm); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("old preview replay accepted", e)
	}
	noChange()
	for _, decision := range []struct{ choice, kind string }{{"hold", "signal"}, {"stop", "counterexample"}} {
		old := current
		q.ExpectedReportID = &old
		q.Decision = decision.choice
		q.Text = "合成记录更新：无可确认收入，" + decision.choice
		p, e = svc.PreviewDiscoveryOutcomeNative(ctx, q)
		if e != nil || p.Report == nil || p.Report.ID != old || p.ExpectedReportID != old || p.EntryKind != decision.kind || p.Decision != decision.choice {
			t.Fatal("explicit replacement preview", p, e)
		}
		noChange()
		confirm = NativeDiscoveryOutcomeConfirmRequest{NativeDiscoveryOutcomeReviewRequest: q, Confirm: p.ConfirmDigest}
		saved, e = svc.ConfirmDiscoveryOutcomeNative(ctx, confirm)
		if e != nil || saved.Report == nil || saved.Report.ID == old || saved.SavedRecordID != saved.Report.ID || saved.Report.Kind != decision.kind || !saved.Report.ExpiresAt.Equal(firstExpiry) || saved.Report.Text != p.EntryText {
			t.Fatal("replacement must preserve TTL and new exact record", saved, e)
		}
		nativeOutcomeOnlyMemoryChanged(t, f, before)
		current = saved.Report.ID
		before = nativeSignalTree(t, f.home)
		status("reported", pausedTask, current)
		checkTask(pausedTask)
		noChange()
		rows, e = f.scope.All()
		if e != nil || len(rows) != len(oldRows)+1 {
			t.Fatal("duplicate current memory", e)
		}
		for _, row := range rows {
			if row.ID == old {
				t.Fatal("old report not replaced")
			}
		}
	}
	// 外部明确更正和撤回使先前确认失效；正文不能被提升为任务验收或决定。
	q.ExpectedReportID = &current
	q.Decision = "continue"
	q.Text = "合成观察更新但尚未核验"
	p, e = svc.PreviewDiscoveryOutcomeNative(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	oldConfirm := NativeDiscoveryOutcomeConfirmRequest{NativeDiscoveryOutcomeReviewRequest: q, Confirm: p.ConfirmDigest}
	corr, e := f.scope.CorrectMemory(ctx, current, "合成用户更正：仍未知", "")
	if e != nil {
		t.Fatal(e)
	}
	corr, e = f.scope.CorrectMemory(ctx, current, "合成用户更正：仍未知", corr.Digest)
	if e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, f.home)
	v := status("reported", pausedTask, corr.RecordID)
	if v.Report.Text != "合成用户更正：仍未知" {
		t.Fatal(v)
	}
	if got, e := svc.ConfirmDiscoveryOutcomeNative(ctx, oldConfirm); e == nil || !zeroNativeSignalResult(got) {
		t.Fatal("corrected prior report reused", e)
	}
	noChange()
	cur := corr.RecordID
	q.ExpectedReportID = &cur
	p, e = svc.PreviewDiscoveryOutcomeNative(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	oldConfirm = NativeDiscoveryOutcomeConfirmRequest{NativeDiscoveryOutcomeReviewRequest: q, Confirm: p.ConfirmDigest}
	if _, e = f.scope.Close(cur, true); e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, f.home)
	status("no_current_report", pausedTask, "")
	if got, e := svc.ConfirmDiscoveryOutcomeNative(ctx, oldConfirm); e == nil || !zeroNativeSignalResult(got) {
		t.Fatal("withdrawn prior report reused", e)
	}
	noChange()
	// 原实验的历史采用不是研究凭据重新授权。资料撤回后仍能如实读取 task/用户自述状态。
	if _, e = f.scope.Close(f.caseID, true); e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, f.home)
	status("no_current_report", pausedTask, "")
	checkTask(pausedTask)
	noChange()
}

func TestNativeDiscoveryOutcomeUnknownAndExpired(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native build only")
	}
	f, a, _, task := seedNativeOutcome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	q := nativeOutcomeRequest(f, a, task, "", t)
	sr := NativeDiscoveryOutcomeStatusRequest{ID: q.ID, Workspace: a}
	source := "实验 " + q.ID + " #1 / " + q.TaskID
	expired, e := f.scope.Add(app.PersonalEntry{Kind: "signal", Text: "合成过期观察", Source: source}, time.Nanosecond)
	if e != nil {
		t.Fatal(e)
	}
	if !time.Now().After(*expired.Expires) {
		time.Sleep(time.Millisecond)
	}
	before := nativeSignalTree(t, f.home)
	v, e := svc.ReadDiscoveryOutcomeNative(ctx, sr)
	if e != nil || v.ReportState != "no_current_report" || v.Report != nil {
		t.Fatal("expired record treated as current", v, e)
	}
	bad := q
	bad.ExpectedReportID = &expired.ID
	if p, e := svc.PreviewDiscoveryOutcomeNative(ctx, bad); e == nil || !zeroNativeSignalResult(p) {
		t.Fatal("expired report can be replaced as current", e)
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) {
		t.Fatal("expired read changed state")
	}
	p, e := svc.PreviewDiscoveryOutcomeNative(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	confirm := NativeDiscoveryOutcomeConfirmRequest{NativeDiscoveryOutcomeReviewRequest: q, Confirm: p.ConfirmDigest}
	one, e := f.scope.Add(app.PersonalEntry{Kind: "signal", Text: "合成冲突一", Source: source}, time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	two, e := f.scope.Add(app.PersonalEntry{Kind: "counterexample", Text: "合成冲突二", Source: source}, time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	assertUnknown := func() {
		t.Helper()
		snap := nativeSignalTree(t, f.home)
		if got, e := svc.ReadDiscoveryOutcomeNative(ctx, sr); e == nil || !zeroNativeSignalResult(got) {
			t.Fatal("unknown became no report or leaked data", e)
		}
		if got, e := svc.PreviewDiscoveryOutcomeNative(ctx, q); e == nil || !zeroNativeSignalResult(got) {
			t.Fatal("unknown preview", e)
		}
		if got, e := svc.ConfirmDiscoveryOutcomeNative(ctx, confirm); e == nil || !zeroNativeSignalResult(got) {
			t.Fatal("unknown confirmation", e)
		}
		if !reflect.DeepEqual(snap, nativeSignalTree(t, f.home)) || calls.Load() != 0 || f.provider.calls.Load() != 2 {
			t.Fatal("unknown changed state or model")
		}
	}
	assertUnknown()
	for _, id := range []string{one.ID, two.ID} {
		if _, e = f.scope.Close(id, true); e != nil {
			t.Fatal(e)
		}
	}
	memory := nativeOutcomeMemoryPath(f)
	if runtime.GOOS != "windows" {
		if e = os.Chmod(memory, 0644); e != nil {
			t.Fatal(e)
		}
		assertUnknown()
		if e = os.Chmod(memory, 0600); e != nil {
			t.Fatal(e)
		}
	}
	// 损坏严格隔离合成分区：必须报告未知，不得用空记忆覆盖。
	if e = os.WriteFile(memory, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	assertUnknown()
	nativeAdoptionTaskCatalog(t, f.state, a, 1)
}

func TestNativeDiscoveryOutcomeUnadopted(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native build only")
	}
	for _, incomplete := range []bool{false, true} {
		name := "not-adopted"
		if incomplete {
			name = "incomplete"
		}
		t.Run(name, func(t *testing.T) {
			f := seedNativeDiscovery(t, incomplete)
			a, _ := nativeAdoptionWorkspaces(t, f)
			var calls atomic.Int32
			svc := nativeSignalTestBridge(t, &calls)
			rev, old := uint64(1), ""
			q := NativeDiscoveryOutcomeReviewRequest{ID: f.report.ID, Workspace: a, ReportDigest: "sha256:" + strings.Repeat("0", 64), TaskID: "synthetic", ExpectedTaskRevision: &rev, ExpectedReportID: &old, Decision: "hold", Minutes: 1, Text: "synthetic", Source: "synthetic"}
			before := nativeSignalTree(t, f.home)
			if v, e := svc.ReadDiscoveryOutcomeNative(t.Context(), NativeDiscoveryOutcomeStatusRequest{ID: q.ID, Workspace: a}); e == nil || !zeroNativeSignalResult(v) {
				t.Fatal("unadopted read", e)
			}
			if p, e := svc.PreviewDiscoveryOutcomeNative(t.Context(), q); e == nil || !zeroNativeSignalResult(p) {
				t.Fatal("unadopted preview", e)
			}
			if v, e := svc.ConfirmDiscoveryOutcomeNative(t.Context(), NativeDiscoveryOutcomeConfirmRequest{NativeDiscoveryOutcomeReviewRequest: q, Confirm: q.ReportDigest}); e == nil || !zeroNativeSignalResult(v) {
				t.Fatal("unadopted confirm", e)
			}
			if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
				t.Fatal("unadopted side effect")
			}
			nativeAdoptionTaskCatalog(t, f.state, a, 0)
		})
	}
}
