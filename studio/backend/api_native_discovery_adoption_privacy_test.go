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

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func nativeAdoptionWorkspaces(t *testing.T, f nativeDiscoveryFixture) (string, string) {
	t.Helper()
	a, b := filepath.Join(f.home, "workspace-A"), filepath.Join(f.home, "workspace-B")
	var err error
	for _, p := range []string{a, b} {
		if err = os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(p, "fixture.txt"), []byte("workspace fixture, do not modify"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a, err = filepath.EvalSymlinks(a)
	if err != nil {
		t.Fatal(err)
	}
	b, err = filepath.EvalSymlinks(b)
	if err != nil {
		t.Fatal(err)
	}
	return a, b
}

func TestNativeDiscoveryAdoptionDTOPrivacy(t *testing.T) {
	exact := func(typ reflect.Type, names ...string) {
		t.Helper()
		if typ.NumField() != len(names) {
			t.Fatalf("unexpected adoption input fields: %s", typ)
		}
		for _, name := range names {
			if _, ok := typ.FieldByName(name); !ok {
				t.Fatal("missing field", name)
			}
		}
	}
	req := reflect.TypeOf(NativeDiscoveryAdoptionRequest{})
	exact(req, "ID", "Workspace", "Pick", "ExpectedRevision", "ReportDigest")
	rev, _ := req.FieldByName("ExpectedRevision")
	if rev.Type != reflect.TypeOf((*uint64)(nil)) {
		t.Fatal("explicit observed revision missing")
	}
	exact(reflect.TypeOf(NativeDiscoveryAdoptionConfirmRequest{}), "NativeDiscoveryAdoptionRequest", "Confirm")
	exact(reflect.TypeOf(NativeDiscoveryAdoptionStatusRequest{}), "ID", "Workspace")
	for _, name := range []string{"PreviewDiscoveryAdoptionNative", "ConfirmDiscoveryAdoptionNative", "ReadDiscoveryAdoptionStatusNative"} {
		m, ok := reflect.TypeOf((*Service)(nil)).MethodByName(name)
		if !ok || m.Type.NumIn() != 3 || m.Type.NumOut() != 2 {
			t.Fatal("widened bridge signature", name)
		}
	}
}

func requireNativeAdoptionDenied(t *testing.T, svc *Service, q NativeDiscoveryAdoptionRequest) {
	t.Helper()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	denied := func(v any, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "原生") || !zeroNativeSignalResult(v) {
			t.Fatal("server adoption entered native action", err)
		}
	}
	for _, ctx := range []context.Context{t.Context(), canceled} {
		p, err := svc.PreviewDiscoveryAdoptionNative(ctx, q)
		denied(p, err)
		r, err := svc.ConfirmDiscoveryAdoptionNative(ctx, NativeDiscoveryAdoptionConfirmRequest{NativeDiscoveryAdoptionRequest: q, Confirm: "sha256:" + strings.Repeat("0", 64)})
		denied(r, err)
		r, err = svc.ReadDiscoveryAdoptionStatusNative(ctx, NativeDiscoveryAdoptionStatusRequest{ID: q.ID, Workspace: q.Workspace})
		denied(r, err)
	}
}

func TestNativeDiscoveryAdoptionServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server build only")
	}
	home := temporarySignalHome(t)
	badHome := filepath.Join(home, "not-a-directory")
	if err := os.WriteFile(badHome, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, badHome)
	}
	before := nativeSignalTree(t, home)
	version := uint64(0)
	q := NativeDiscoveryAdoptionRequest{ID: "study_" + strings.Repeat("0", 64), Workspace: badHome, Pick: 1, ExpectedRevision: &version, ReportDigest: "sha256:" + strings.Repeat("1", 64)}
	requireNativeAdoptionDenied(t, &Service{}, q)
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server modified isolated state")
	}
}

func nativeAdoptionRequest(f nativeDiscoveryFixture, workspace string) NativeDiscoveryAdoptionRequest {
	rev := f.report.ChoiceRevision
	return NativeDiscoveryAdoptionRequest{ID: f.report.ID, Workspace: workspace, Pick: 1, ExpectedRevision: &rev, ReportDigest: f.report.Digest}
}

// 查询实际普通持久任务、原工作流定义和运行日志，不能把返回预览当作执行结果。
func nativeAdoptionTaskCatalog(t *testing.T, state, workspace string, expected int) app.TaskCatalogPage {
	t.Helper()
	ctx := t.Context()
	svc := app.Service{}
	cfg := config.Defaults()
	scope := app.TaskScope{StateDir: state, Workspace: workspace, Config: cfg}
	tasks, err := svc.ListTasks(ctx, scope, app.TaskCatalogOptions{})
	if err != nil || len(tasks.Tasks) != expected {
		t.Fatal("unexpected persisted task count", len(tasks.Tasks), err)
	}
	runs, err := svc.ListRuns(ctx, workspace, state, cfg)
	if err != nil || len(runs) != 0 {
		t.Fatal("adoption dispatched run", len(runs), err)
	}
	defs, err := svc.ListWorkflowDefinitions(ctx, app.WorkflowScope{StateDir: state, Workspace: workspace, Config: cfg})
	if err != nil || len(defs) != 0 {
		t.Fatal("adoption persisted workflow", len(defs), err)
	}
	return tasks
}

func TestNativeDiscoveryAdoptionPrivacy(t *testing.T) {
	f := seedNativeDiscovery(t, false)
	a, b := nativeAdoptionWorkspaces(t, f)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	q := nativeAdoptionRequest(f, a)
	before := nativeSignalTree(t, f.home)
	if !nativeAttentionEnabled {
		requireNativeAdoptionDenied(t, svc, q)
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
			t.Fatal("server adoption side effect")
		}
		return
	}
	noChange := func() {
		t.Helper()
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 || f.provider.calls.Load() != 2 {
			t.Fatal("preview/rejection changed state or invoked model")
		}
	}
	p, err := svc.PreviewDiscoveryAdoptionNative(ctx, q)
	hash, hashErr := app.WorkspaceHash(a, config.Defaults())
	if err != nil || hashErr != nil || p.ID != q.ID || p.Pick != 1 || p.ChoiceRevision != 0 || p.ReportDigest != q.ReportDigest || p.Workspace != a || p.WorkspaceHash != hash || p.ConfirmDigest == "" || p.ConfirmDigest == p.ReportDigest || !strings.Contains(p.Goal, f.report.Options[0].Title) || len(p.Acceptance) != 4 {
		t.Fatal("adoption preview mismatch", p, err)
	}
	noChange()
	qStatus := NativeDiscoveryAdoptionStatusRequest{ID: q.ID, Workspace: a}
	beforeStatus, err := svc.ReadDiscoveryAdoptionStatusNative(ctx, qStatus)
	if err != nil || beforeStatus.State != "not_applied" || beforeStatus.Pick != 0 || beforeStatus.TaskID != "" {
		t.Fatal(beforeStatus, err)
	}
	noChange()
	other := q
	other.Workspace = b
	otherPreview, err := svc.PreviewDiscoveryAdoptionNative(ctx, other)
	if err != nil || otherPreview.ConfirmDigest == p.ConfirmDigest || otherPreview.WorkspaceHash == p.WorkspaceHash {
		t.Fatal("workspace identity not bound", err)
	}
	noChange()
	// 同一个显式输入的链接重定向后，不得沿用原规范工作区确认。
	alias := filepath.Join(t.TempDir(), "workspace-alias")
	if err := os.Symlink(a, alias); err == nil {
		aliasRequest := q
		aliasRequest.Workspace = alias
		aliasPreview, err := svc.PreviewDiscoveryAdoptionNative(ctx, aliasRequest)
		if err != nil || aliasPreview.Workspace != a || aliasPreview.WorkspaceHash != hash {
			t.Fatal("alias did not resolve to selected canonical workspace", err)
		}
		if err = os.Remove(alias); err != nil {
			t.Fatal(err)
		}
		if err = os.Symlink(b, alias); err != nil {
			t.Fatal(err)
		}
		if got, err := svc.ConfirmDiscoveryAdoptionNative(ctx, NativeDiscoveryAdoptionConfirmRequest{NativeDiscoveryAdoptionRequest: aliasRequest, Confirm: aliasPreview.ConfirmDigest}); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("alias retargeted after explicit preview", err)
		}
		noChange()
	} else if runtime.GOOS != "windows" {
		t.Fatal("local synthetic symlink unavailable", err)
	}
	for _, mutate := range []func(*NativeDiscoveryAdoptionRequest){
		func(r *NativeDiscoveryAdoptionRequest) { r.ID = "../outside" },
		func(r *NativeDiscoveryAdoptionRequest) { r.Workspace = "" },
		func(r *NativeDiscoveryAdoptionRequest) { r.Workspace = filepath.Join(f.home, "missing") },
		func(r *NativeDiscoveryAdoptionRequest) { r.Workspace = f.home },
		func(r *NativeDiscoveryAdoptionRequest) { r.Pick = 0 },
		func(r *NativeDiscoveryAdoptionRequest) { r.Pick = 2 },
		func(r *NativeDiscoveryAdoptionRequest) { r.Pick = 3 },
		func(r *NativeDiscoveryAdoptionRequest) { r.ExpectedRevision = nil },
		func(r *NativeDiscoveryAdoptionRequest) { v := uint64(1); r.ExpectedRevision = &v },
		func(r *NativeDiscoveryAdoptionRequest) { r.ReportDigest = "sha256:" + strings.Repeat("0", 64) },
	} {
		bad := q
		mutate(&bad)
		if got, err := svc.PreviewDiscoveryAdoptionNative(ctx, bad); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("invalid preview accepted", err)
		}
		if got, err := svc.ConfirmDiscoveryAdoptionNative(ctx, NativeDiscoveryAdoptionConfirmRequest{NativeDiscoveryAdoptionRequest: bad, Confirm: p.ConfirmDigest}); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("invalid confirm accepted", err)
		}
		noChange()
	}
	confirm := NativeDiscoveryAdoptionConfirmRequest{NativeDiscoveryAdoptionRequest: q, Confirm: p.ConfirmDigest}
	wrong := confirm
	wrong.Workspace = b
	if got, err := svc.ConfirmDiscoveryAdoptionNative(ctx, wrong); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("other workspace confirmed", err)
	}
	wrong = confirm
	wrong.Confirm = q.ReportDigest
	if got, err := svc.ConfirmDiscoveryAdoptionNative(ctx, wrong); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("report digest used as separate adoption consent", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := svc.PreviewDiscoveryAdoptionNative(canceled, q); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("cancelled preview accepted", err)
	}
	if got, err := svc.ConfirmDiscoveryAdoptionNative(canceled, confirm); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("cancelled adoption accepted", err)
	}
	if got, err := svc.ReadDiscoveryAdoptionStatusNative(canceled, qStatus); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("cancelled status returned data", err)
	}
	noChange()
	nativeAdoptionTaskCatalog(t, f.state, a, 0)
	nativeAdoptionTaskCatalog(t, f.state, b, 0)
	created, err := svc.ConfirmDiscoveryAdoptionNative(ctx, confirm)
	if err != nil || created.State != "created" || created.ID != q.ID || created.Workspace != a || created.WorkspaceHash != hash || created.Pick != 1 || created.ChoiceRevision != 0 || created.ReportDigest != q.ReportDigest || created.TaskID == "" || created.TaskRevision != 1 || created.TaskState != "active" || created.PlanDigest == "" {
		t.Fatal(created, err)
	}
	tasks := nativeAdoptionTaskCatalog(t, f.state, a, 1)
	nativeAdoptionTaskCatalog(t, f.state, b, 0)
	if string(tasks.Tasks[0].ID) != string(created.TaskID) || tasks.Tasks[0].State != "active" || tasks.Tasks[0].Revision != 1 || tasks.Tasks[0].LatestRun != nil || tasks.Tasks[0].WorkflowID != "" {
		t.Fatal("not a plain unexecuted task", tasks)
	}
	actual, err := (app.Service{}).GetTask(ctx, app.TaskScope{StateDir: f.state, Workspace: a, Config: config.Defaults()}, app.TaskID(created.TaskID))
	if err != nil || actual.Definition.Goal != p.Goal || !reflect.DeepEqual(actual.Definition.Acceptance, p.Acceptance) || actual.WorkflowBinding != nil || actual.Completion != nil || len(actual.Assignments) != 0 || actual.Workflow != nil {
		t.Fatal("task definition not exactly authorized or execution present", err)
	}
	plan, err := (app.Service{}).PreviewTaskPlan(ctx, app.TaskScope{StateDir: f.state, Workspace: a, Config: config.Defaults()}, app.TaskID(created.TaskID), 0)
	if err != nil || len(plan.Definition.Nodes) != 2 || plan.Digest == "" || created.PlanDigest != plan.Digest {
		t.Fatal("workflow preview not derived", err)
	}
	raw, err := os.ReadFile(filepath.Join(a, "fixture.txt"))
	if err != nil || string(raw) != "workspace fixture, do not modify" {
		t.Fatal("workspace altered", err)
	}
	after := nativeSignalTree(t, f.home)
	cold := nativeSignalTestBridge(t, &calls)
	status, err := cold.ReadDiscoveryAdoptionStatusNative(ctx, qStatus)
	if err != nil || status.State != "created" || !reflect.DeepEqual(status, created) {
		t.Fatal(status, err)
	}
	wrongStatus, err := cold.ReadDiscoveryAdoptionStatusNative(ctx, NativeDiscoveryAdoptionStatusRequest{ID: q.ID, Workspace: b})
	if err != nil || wrongStatus.State != "changed" || wrongStatus.TaskID != "" || wrongStatus.TaskRevision != 0 || wrongStatus.PlanDigest != "" {
		t.Fatal("wrong workspace got task identity", wrongStatus, err)
	}
	report, err := cold.ReadDiscoveryReportNative(ctx, q.ID)
	if err != nil || report.Phase != "adopted" || report.Eligibility != "historical" || report.CanDismiss || report.CanReopen {
		t.Fatal(report, err)
	}
	if got, err := cold.ConfirmDiscoveryAdoptionNative(ctx, confirm); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("duplicate task creation accepted", err)
	}
	if !reflect.DeepEqual(after, nativeSignalTree(t, f.home)) || calls.Load() != 0 || f.provider.calls.Load() != 2 {
		t.Fatal("cold/replay wrote state or dispatched model")
	}
	nativeAdoptionTaskCatalog(t, f.state, a, 1)
}

func TestNativeDiscoveryAdoptionStaleAndIncomplete(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native build only")
	}
	t.Run("stale-choice", func(t *testing.T) {
		f := seedNativeDiscovery(t, false)
		a, _ := nativeAdoptionWorkspaces(t, f)
		var calls atomic.Int32
		svc := nativeSignalTestBridge(t, &calls)
		q := nativeAdoptionRequest(f, a)
		ctx := t.Context()
		p, err := svc.PreviewDiscoveryAdoptionNative(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		rev := uint64(0)
		dismissed, err := svc.ChooseDiscoveryNative(ctx, NativeDiscoveryChoiceRequest{ID: q.ID, Action: "dismiss", Reason: "not_now", ExpectedRevision: &rev, Confirm: q.ReportDigest})
		if err != nil || dismissed.ChoiceRevision != 1 {
			t.Fatal(dismissed, err)
		}
		rev = 1
		reopened, err := svc.ChooseDiscoveryNative(ctx, NativeDiscoveryChoiceRequest{ID: q.ID, Action: "reopen", ExpectedRevision: &rev, Confirm: dismissed.ReportDigest})
		if err != nil || reopened.ChoiceRevision != 2 {
			t.Fatal(reopened, err)
		}
		after := nativeSignalTree(t, f.home)
		if got, err := svc.ConfirmDiscoveryAdoptionNative(ctx, NativeDiscoveryAdoptionConfirmRequest{NativeDiscoveryAdoptionRequest: q, Confirm: p.ConfirmDigest}); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("old report revision confirmed", err)
		}
		if !reflect.DeepEqual(after, nativeSignalTree(t, f.home)) {
			t.Fatal("stale version changed state")
		}
		rev = 2
		q.ExpectedRevision = &rev
		q.ReportDigest = reopened.ReportDigest
		p, err = svc.PreviewDiscoveryAdoptionNative(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.scope.Close(f.caseID, true); err != nil {
			t.Fatal(err)
		}
		after = nativeSignalTree(t, f.home)
		if got, err := svc.PreviewDiscoveryAdoptionNative(ctx, q); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("withdrawn evidence preview", err)
		}
		if got, err := svc.ConfirmDiscoveryAdoptionNative(ctx, NativeDiscoveryAdoptionConfirmRequest{NativeDiscoveryAdoptionRequest: q, Confirm: p.ConfirmDigest}); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("withdrawn evidence confirmed", err)
		}
		if !reflect.DeepEqual(after, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
			t.Fatal("withdrawn evidence changed state")
		}
		nativeAdoptionTaskCatalog(t, f.state, a, 0)
	})
	t.Run("incomplete", func(t *testing.T) {
		f := seedNativeDiscovery(t, true)
		a, _ := nativeAdoptionWorkspaces(t, f)
		var calls atomic.Int32
		svc := nativeSignalTestBridge(t, &calls)
		q := nativeAdoptionRequest(f, a)
		q.ReportDigest = "sha256:" + strings.Repeat("0", 64)
		before := nativeSignalTree(t, f.home)
		if got, err := svc.PreviewDiscoveryAdoptionNative(t.Context(), q); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("incomplete report preview", err)
		}
		if got, err := svc.ConfirmDiscoveryAdoptionNative(t.Context(), NativeDiscoveryAdoptionConfirmRequest{NativeDiscoveryAdoptionRequest: q, Confirm: q.ReportDigest}); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("incomplete report confirmed", err)
		}
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
			t.Fatal("incomplete choice side effect")
		}
		nativeAdoptionTaskCatalog(t, f.state, a, 0)
	})
}

// 真实工作区锁竞争使创建失败在 adopting 预留之后。冷读未知保留原回执，不重派。
func TestNativeDiscoveryAdoptionPendingLock(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native build only")
	}
	f := seedNativeDiscovery(t, false)
	a, b := nativeAdoptionWorkspaces(t, f)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	q := nativeAdoptionRequest(f, a)
	p, err := svc.PreviewDiscoveryAdoptionNative(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	hash := p.WorkspaceHash
	if runtime.GOOS == "windows" {
		hash = strings.ReplaceAll(hash, ":", "_")
	}
	lease, err := lock.Acquire(filepath.Join(f.state, "workspaces", hash, "run.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	confirm := NativeDiscoveryAdoptionConfirmRequest{NativeDiscoveryAdoptionRequest: q, Confirm: p.ConfirmDigest}
	got, applyErr := svc.ConfirmDiscoveryAdoptionNative(ctx, confirm)
	if applyErr != nil || got.State != "pending" || got.TaskID != "" || got.TaskRevision != 0 || got.PlanDigest != "" {
		t.Fatal("lock conflict did not return actual pending receipt", got, applyErr)
	}
	if err = lease.Release(); err != nil {
		t.Fatal(err)
	}
	report, err := svc.ReadDiscoveryReportNative(ctx, q.ID)
	if err != nil || report.Phase != "adopting" || report.Eligibility != "historical" {
		t.Fatal("expected actual pending receipt from production reservation", report, err)
	}
	cold := nativeSignalTestBridge(t, &calls)
	statusReq := NativeDiscoveryAdoptionStatusRequest{ID: q.ID, Workspace: a}
	status, err := cold.ReadDiscoveryAdoptionStatusNative(ctx, statusReq)
	if err != nil || status.State != "pending" || status.TaskID != "" || status.TaskRevision != 0 || status.PlanDigest != "" || status.Pick != 1 {
		t.Fatal("unknown result not preserved", status, err)
	}
	wrong, err := cold.ReadDiscoveryAdoptionStatusNative(ctx, NativeDiscoveryAdoptionStatusRequest{ID: q.ID, Workspace: b})
	if err != nil || wrong.State != "changed" || wrong.TaskID != "" {
		t.Fatal(wrong, err)
	}
	nativeAdoptionTaskCatalog(t, f.state, a, 0)
	before := nativeSignalTree(t, f.home)
	if got, err := cold.ConfirmDiscoveryAdoptionNative(ctx, confirm); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("unknown write replay accepted", err)
	}
	if got, err := cold.PreviewDiscoveryAdoptionNative(ctx, q); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("unknown receipt was rearmed", err)
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 || f.provider.calls.Load() != 2 {
		t.Fatal("unknown replay mutated state or provider")
	}
	nativeAdoptionTaskCatalog(t, f.state, a, 0)
}
