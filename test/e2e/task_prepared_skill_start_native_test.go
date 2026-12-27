//go:build e2e && !server && (darwin || linux)

// [INPUT]: 原明确准备的普通Task、当前启用的原本机手动技能、双发送许可。
// [OUTPUT]: 实际原生首启至原Worker审批，真实连接中断后同原Run继续；独立程序与审查。
// [POS]: 严格隔离HOME及默认状态，无真实用户资料、模型或远端；不自动批准/重试。
package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
	desktop "github.com/fxbin/yifold/studio/backend"
)

// 从未建立过Task的独立B59夹具，直接使用当前隔离HOME里的真实默认native状态。
func newNativePreparedSkillStartFixture(t *testing.T) (*preparedSkillFixture, app.TaskView, app.PreparedTaskFirstStartOptions, app.TaskView) {
	t.Helper()
	f := newPreparedSkillFixture(t)
	state := app.DefaultStateDir()
	rel, err := filepath.Rel(f.home, state)
	if err != nil || !filepath.IsAbs(state) || !filepath.IsLocal(rel) || rel == "." {
		t.Fatal("default state escaped isolated HOME", err)
	}
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	if f.config != filepath.Join(f.home, ".yifold", "config.yaml") || config.ResolveDefaultPath(f.workspace) != f.config {
		t.Fatal("native must use same isolated user config")
	}
	f.state, f.scope.StateDir = state, state
	original, opts := f.prepare(t, preparedSkillGoal)
	other, _ := f.prepare(t, preparedSkillGoal+" unrelated prepared task")
	f.assertNoRuns(t)
	return f, original, opts, other
}

func nativePreparedSkillStartQuery(f *preparedSkillFixture, original app.TaskView, opts app.PreparedTaskFirstStartOptions) desktop.NativePreparedTaskSkillStartRequest {
	return desktop.NativePreparedTaskSkillStartRequest{Workspace: f.workspace, WorkspaceHash: original.WorkspaceHash, TaskID: string(original.ID), PreparedRevision: opts.Revision, WorkflowID: string(opts.WorkflowID), DefinitionRevision: opts.DefinitionRevision, Name: preparedSkillName}
}
func nativePreparedSkillStartConfirm(q desktop.NativePreparedTaskSkillStartRequest, r app.PreparedTaskSkillStartReview) desktop.NativePreparedTaskSkillStartConfirmRequest {
	return desktop.NativePreparedTaskSkillStartConfirmRequest{NativePreparedTaskSkillStartRequest: q, PackageDigest: r.PackageDigest, SkillSHA256: r.SkillSHA256, ContentDigest: r.ContentDigest, SourceDigest: r.SourceDigest, ReviewDigest: r.ReviewDigest, AllowSkillSend: true, AllowModelSend: true}
}
func nativePreparedSkillStartAckMatches(a desktop.NativePreparedTaskSkillStartAck, q desktop.NativePreparedTaskSkillStartConfirmRequest) bool {
	return a.WorkspaceHash == q.WorkspaceHash && a.TaskID == q.TaskID && a.PreparedRevision == q.PreparedRevision && a.WorkflowID == q.WorkflowID && a.DefinitionRevision == q.DefinitionRevision && a.Name == q.Name && a.PackageDigest == q.PackageDigest && a.SkillSHA256 == q.SkillSHA256 && a.ContentDigest == q.ContentDigest && a.SourceDigest == q.SourceDigest && a.ReviewDigest == q.ReviewDigest
}
func nativePreparedSkillStartPreview(t *testing.T, f *preparedSkillFixture, original app.TaskView, opts app.PreparedTaskFirstStartOptions, n *desktop.Service) (desktop.NativePreparedTaskSkillStartRequest, app.PreparedTaskSkillStartReview) {
	t.Helper()
	if !n.NativePreparedTaskSkillStartAvailable(t.Context()) {
		t.Fatal("actual native capability not available")
	}
	q := nativePreparedSkillStartQuery(f, original, opts)
	preview, err := n.PreviewPreparedTaskSkillStartNative(t.Context(), q)
	if err != nil {
		t.Fatal("actual native preview", err)
	}
	direct, err := (app.Service{}).ReviewPreparedTaskSkillStart(t.Context(), f.scope, original.ID, opts, preparedSkillName, f.portable)
	if err != nil || preview != direct || !preview.ReviewOnly || preview.WorkspaceHash != original.WorkspaceHash || preview.Name != preparedSkillName || preview.PackageDigest != f.portable || preview.SkillSHA256 != goalMemorySHA(f.originalBody) || preview.PackageFiles != 1 || preview.PackageBytes != int64(len(f.originalBody)) || !contract.ValidEvidenceDigest(preview.ReviewDigest) || !contract.ValidEvidenceDigest(preview.ContentDigest) || !contract.ValidEvidenceDigest(preview.SourceDigest) || preview.MaxModelRequests != 5 || preview.ProviderOrigin != f.scope.Config.Provider.BaseURL || preview.ProviderModel != "signal-model" || preview.ProviderAdmission != "optional" || preview.ProviderAdmissionStatus != "not_admitted" || preview.MaxInputTokens <= 0 || preview.MaxOutputTokens <= 0 || preview.MaxWallTime == "" {
		t.Fatal("native preview did not exactly match authoritative App", err)
	}
	raw, err := json.Marshal(preview)
	if err != nil || bytes.Contains(raw, []byte(strings.TrimSpace(f.answer))) || bytes.Contains(raw, []byte("VALUE=")) || bytes.Contains(raw, []byte("YIFOLD_E2E_SIGNAL_KEY")) || bytes.Contains(raw, []byte("e2e-task-fixture")) || bytes.Contains(raw, []byte(f.installed)) || bytes.Contains(raw, []byte(preparedSkillDecoy)) {
		t.Fatal("native preview leaked unrequested material/address/credential")
	}
	if repeat, err := n.PreviewPreparedTaskSkillStartNative(t.Context(), q); err != nil || repeat != preview {
		t.Fatal("identical read-only preview differs", err)
	}
	return q, preview
}
func nativePreparedSkillStartAssertAsk(t *testing.T, f *preparedSkillFixture, original app.TaskView, preview app.PreparedTaskSkillStartReview) app.TaskView {
	t.Helper()
	ctx, svc := t.Context(), app.Service{}
	pending := f.get(t, original.ID)
	w := pending.Workflow
	if pending.State != task.Active || pending.Revision != original.Revision+1 || pending.Completion != nil || pending.WorkflowBinding == nil || !pending.WorkflowBinding.Attached || pending.WorkflowBinding.WorkflowID != string(preview.WorkflowID) || w == nil || w.PendingApproval == nil || w.ResumeIndex != 0 || len(w.Steps) != 4 || w.Steps[0].RunID != w.PendingApproval.RunID || len(w.Steps[0].Attempts) != 1 || w.PendingReconcile != nil || w.Verification != nil || w.Finished || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 2}) {
		t.Fatal("native first dispatch did not reach precisely original patch Ask")
	}
	snap := checkPreparedSkillIntent(t, f, pending, preview)
	if len(snap.Attempts["worker"]) != 1 || snap.Attempts["worker"][0].RunID != w.PendingApproval.RunID {
		t.Fatal("actual original persisted Worker attempt differs")
	}
	if _, err := os.Lstat(filepath.Join(f.workspace, "answer.txt")); !os.IsNotExist(err) {
		t.Fatal("native confirm automatically executed patch")
	}
	worker, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, w.PendingApproval.RunID, true)
	if err != nil || len(worker.Events) == 0 || worker.Events[0].Type != domain.EventRunCreated {
		t.Fatal("actual original Worker creation unavailable", err)
	}
	var root struct {
		TaskRef *contract.Ref `json:"task_ref"`
	}
	if json.Unmarshal(worker.Events[0].Payload, &root) != nil || root.TaskRef == nil {
		t.Fatal("actual original Worker immutable link absent")
	}
	linkRaw, err := svc.ReadRunArtifact(f.workspace, f.state, f.scope.Config, *root.TaskRef)
	if err != nil {
		t.Fatal(err)
	}
	var link struct {
		WorkflowID string `json:"workflow_id"`
		StepID     string `json:"step_id"`
		Manual     *struct {
			PreparedRevision uint64 `json:"prepared_revision"`
			ReviewDigest     string `json:"review_digest"`
			Name             string `json:"name"`
			PackageDigest    string `json:"package_digest"`
			SkillSHA256      string `json:"skill_sha256"`
			ContentDigest    string `json:"content_digest"`
			SourceDigest     string `json:"source_digest"`
		} `json:"manual_skill_start_intent_v1"`
	}
	if json.Unmarshal(linkRaw, &link) != nil || link.WorkflowID != w.WorkflowID || link.StepID != "worker" || link.Manual == nil || link.Manual.PreparedRevision != preview.PreparedRevision || link.Manual.Name != preview.Name || link.Manual.PackageDigest != preview.PackageDigest || link.Manual.SkillSHA256 != preview.SkillSHA256 || link.Manual.ContentDigest != preview.ContentDigest || link.Manual.SourceDigest != preview.SourceDigest || link.Manual.ReviewDigest != preview.ReviewDigest {
		t.Fatal("true immutable Worker link differs from original reviewed skill")
	}
	loads, patches := 0, 0
	for _, e := range worker.Events {
		if e.OperationID != nil && *e.OperationID == w.PendingApproval.OperationID {
			if e.Type == domain.EventOperationStarted || e.Type == domain.EventOperationSucceeded {
				t.Fatal("native launch auto-approved patch")
			}
			if e.Type == domain.EventToolCallProposed {
				var proposed struct {
					ToolName  string `json:"tool_name"`
					Arguments struct {
						Path, Mode, Content string
						ExpectedSHA256      string `json:"expected_sha256"`
					} `json:"arguments"`
				}
				if json.Unmarshal(e.Payload, &proposed) != nil || proposed.ToolName != "apply_patch" || proposed.Arguments.Path != "answer.txt" || proposed.Arguments.Mode != "create" || proposed.Arguments.ExpectedSHA256 != "absent" || proposed.Arguments.Content != f.answer {
					t.Fatal("actual original patch proposal differs")
				}
				patches++
			}
		}
		if e.Type != domain.EventOperationSucceeded {
			continue
		}
		var payload struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		if json.Unmarshal(e.Payload, &payload) != nil || payload.ToolName != "skill" {
			continue
		}
		var material contract.SkillContent
		if !payload.Result.OK || json.Unmarshal(payload.Result.Data, &material) != nil || material.Name != preview.Name || material.Scope != "workspace" || material.SHA256 != preview.SkillSHA256 || material.SourceDigest != preview.SourceDigest {
			t.Fatal("actual persisted selected skill mismatch")
		}
		digest, err := skills.ReviewedManualContentDigest(material)
		if err != nil || digest != preview.ContentDigest {
			t.Fatal("selected full content digest mismatch", err)
		}
		f.provider.mu.Lock()
		same := f.provider.loaded != nil && reflect.DeepEqual(material, *f.provider.loaded)
		f.provider.mu.Unlock()
		if !same {
			t.Fatal("actual sent persisted context differed from original Journal load")
		}
		loads++
	}
	if loads != 1 || patches != 1 {
		t.Fatal("original Worker unique load/patch not proved", loads, patches)
	}
	return pending
}
func nativePreparedSkillStartRejectRepeat(t *testing.T, n *desktop.Service, q desktop.NativePreparedTaskSkillStartRequest, c desktop.NativePreparedTaskSkillStartConfirmRequest) {
	t.Helper()
	if a, err := n.ConfirmPreparedTaskSkillStartNative(t.Context(), c); err == nil && a.Status != "unconfirmed" {
		t.Fatal("repeated confirmation returned a fresh possible success")
	}
	ordinary := desktop.PreparedTaskFirstStartRequest{TaskGetRequest: desktop.TaskGetRequest{Workspace: q.Workspace, TaskID: q.TaskID}, Revision: q.PreparedRevision, WorkflowID: q.WorkflowID, DefinitionRevision: q.DefinitionRevision}
	if a, err := n.StartPreparedTask(t.Context(), ordinary); err == nil && a.Error == nil {
		t.Fatal("ordinary route bypassed same consumed original owner")
	}
	if _, err := n.PreviewPreparedTaskSkillStartNative(t.Context(), q); err == nil {
		t.Fatal("already attached task received another original preview")
	}
}

func TestNativePreparedTaskSkillStartActualAskE2E(t *testing.T) {
	f, original, opts, other := newNativePreparedSkillStartFixture(t)
	ctx, svc := t.Context(), app.Service{}
	api := desktop.NewAPI(svc, nil, nil)
	t.Cleanup(func() {
		if err := api.Shutdown(5 * time.Second); err != nil {
			t.Error(err)
		}
	})
	n := desktop.NewService(api)
	before := observeNativePreparedSkillDelivery(t, f, original.ID, other.ID)
	q, preview := nativePreparedSkillStartPreview(t, f, original, opts, n)
	c := nativePreparedSkillStartConfirm(q, preview)
	unchanged := func() {
		t.Helper()
		f.assertNoRuns(t)
		if !reflect.DeepEqual(before, observeNativePreparedSkillDelivery(t, f, original.ID, other.ID)) {
			t.Fatal("native preview/error changed original cold evidence")
		}
	}
	unchanged()
	deny := func(bad desktop.NativePreparedTaskSkillStartConfirmRequest) {
		t.Helper()
		a, err := n.ConfirmPreparedTaskSkillStartNative(ctx, bad)
		if err == nil || a != (desktop.NativePreparedTaskSkillStartAck{}) {
			t.Fatal("wrong reviewed authorization reached native dispatch", a)
		}
	}
	wrongScope, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*desktop.NativePreparedTaskSkillStartConfirmRequest){
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) { v.AllowSkillSend = false },
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) { v.AllowModelSend = false },
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) { v.Workspace = wrongScope },
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) {
			v.WorkspaceHash = "sha256:" + strings.Repeat("a", 64)
		},
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) {
			v.TaskID = string(other.ID)
			v.PreparedRevision = other.Revision
			v.WorkflowID = other.WorkflowBinding.WorkflowID
		},
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) { v.PreparedRevision++ },
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) {
			v.WorkflowID = other.WorkflowBinding.WorkflowID
		},
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) { v.DefinitionRevision++ },
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) { v.Name = preparedSkillDecoy },
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) {
			v.PackageDigest = "sha256:" + strings.Repeat("b", 64)
		},
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) {
			v.SkillSHA256 = "sha256:" + strings.Repeat("c", 64)
		},
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) {
			v.ContentDigest = "sha256:" + strings.Repeat("d", 64)
		},
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) {
			v.SourceDigest = "sha256:" + strings.Repeat("e", 64)
		},
		func(v *desktop.NativePreparedTaskSkillStartConfirmRequest) {
			v.ReviewDigest = "sha256:" + strings.Repeat("f", 64)
		},
	} {
		bad := c
		mutate(&bad)
		deny(bad)
		unchanged()
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	store, err := svc.SkillStoreFor(f.workspace, "workspace")
	must(err)
	rejectDrift := func() {
		t.Helper()
		deny(c)
		f.assertNoRuns(t)
		if _, err := n.PreviewPreparedTaskSkillStartNative(ctx, q); err == nil {
			t.Fatal("disabled or unsupported material produced a new native preview")
		}
	}
	must(store.SetEnabled(preparedSkillName, false))
	rejectDrift()
	_, err = svc.EnableReviewedWorkspaceSkill(ctx, f.workspace, f.scope.Config, preparedSkillName, f.portable)
	must(err)
	unchanged()
	// 预览只取当前有效包，所以同长内容仍合规时可有新预览，但旧确认绝不能用旧SHA。
	drift := strings.Replace(f.originalBody, "Exact selected rule", "Exact changed rule!", 1)
	if drift == f.originalBody || len(drift) != len(f.originalBody) {
		t.Fatal("fixture drift invalid")
	}
	must(os.WriteFile(f.installed, []byte(drift), 0600))
	deny(c)
	f.assertNoRuns(t)
	if alternate, err := n.PreviewPreparedTaskSkillStartNative(ctx, q); err == nil && (alternate.PackageDigest == preview.PackageDigest || alternate.ReviewDigest == preview.ReviewDigest) {
		t.Fatal("valid changed source retained stale proof")
	}
	must(os.WriteFile(f.installed, []byte(f.originalBody), 0600))
	unchanged()
	must(os.Chmod(f.installed, 0700))
	rejectDrift()
	must(os.Chmod(f.installed, 0600))
	unchanged()
	lockPath := filepath.Join(f.workspace, ".agent", "skills", ".yifold-skills.lock")
	held, err := lock.AcquirePrivate(lockPath)
	must(err)
	rejectDrift()
	must(held.Release())
	unchanged()
	savedLock := filepath.Join(f.home, "fixture-old-lock")
	must(os.Rename(lockPath, savedLock))
	rejectDrift()
	if _, err := os.Lstat(lockPath); !os.IsNotExist(err) {
		t.Fatal("read-only preview recreated missing skill lock", err)
	}
	must(os.Rename(savedLock, lockPath))
	unchanged()
	qAgain, pAgain := nativePreparedSkillStartPreview(t, f, original, opts, n)
	if qAgain != q || pAgain != preview {
		t.Fatal("restored exact package review drift")
	}
	unchanged()
	f.provider.mu.Lock()
	f.provider.phase = "selected"
	f.provider.mu.Unlock()
	ack, err := n.ConfirmPreparedTaskSkillStartNative(ctx, c)
	if err != nil || ack.Status != "returned" || ack.ErrorCode != "waiting_approval" || !nativePreparedSkillStartAckMatches(ack, c) {
		t.Fatal("native confirm receipt must bind original actual Worker Ask", ack, err)
	}
	pending := nativePreparedSkillStartAssertAsk(t, f, original, preview)
	after := observeNativePreparedSkillDelivery(t, f, original.ID, other.ID)
	nativePreparedSkillStartRejectRepeat(t, n, q, c)
	if !reflect.DeepEqual(after, observeNativePreparedSkillDelivery(t, f, original.ID, other.ID)) {
		t.Fatal("repeat/switch route changed original task")
	}
	workerRun := pending.Workflow.PendingApproval.RunID
	f.approve(t, pending, cli.ExitApproval)
	programPending := f.get(t, original.ID)
	if programPending.Workflow == nil || programPending.Workflow.PendingApproval == nil || programPending.Workflow.ResumeIndex != 1 || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3}) {
		t.Fatal("actual fixed Program must wait for separate second approval")
	}
	programRun, programOp := programPending.Workflow.PendingApproval.RunID, programPending.Workflow.PendingApproval.OperationID
	progBefore, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, programRun, true)
	must(err)
	for _, e := range progBefore.Events {
		if e.OperationID != nil && *e.OperationID == programOp && e.Type == domain.EventOperationStarted {
			t.Fatal("native first launch approved fixed program early")
		}
	}
	f.approve(t, programPending, 0)
	gate := f.get(t, original.ID)
	w := gate.Workflow
	if w == nil || w.Verification == nil || w.Verification.WorkerRunID != workerRun || w.Verification.ProgramRunID != programRun || w.Verification.ReviewRunID == workerRun || w.Verification.ReviewRunID == programRun || w.Verification.ReviewRunID == "" || w.Verification.Evaluation.Verdict != contract.VerdictPassed || w.Phase != "waiting_human" || w.Finished || gate.State != task.Active || gate.Completion != nil || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("actual separate fixed Program and Review did not reach human acceptance")
	}
	checkPreparedSkillIntent(t, f, gate, preview)
	prog, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, programRun, true)
	must(err)
	witnesses := 0
	for _, e := range prog.Events {
		if e.Type == domain.EventModelRequestStarted {
			t.Fatal("fixed Program made a model request")
		}
		if e.Type != domain.EventOperationSucceeded || e.OperationID == nil || *e.OperationID != programOp {
			continue
		}
		var payload struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		var actual learnExecResult
		if json.Unmarshal(e.Payload, &payload) != nil || payload.ToolName != "exec_command" || !payload.Result.OK || payload.Result.Truncated || json.Unmarshal(payload.Result.Data, &actual) != nil || actual.ExitCode != 0 || actual.OutputCapped || !reflect.DeepEqual(actual.Argv, []string{"./verify-answer"}) || actual.Stdout != "ANSWER_VERIFIED="+f.answer {
			t.Fatal("actual fixed Program output mismatch")
		}
		witnesses++
	}
	if witnesses != 1 || !reflect.DeepEqual(f.get(t, other.ID), other) {
		t.Fatal("actual fixed Program witness or unrelated Task drift")
	}
	num := func(v uint64) string { return strconv.FormatUint(v, 10) }
	f.run(t, cli.ExitFailed, "task", "complete", string(original.ID), "--revision", num(gate.Revision), "--run", string(w.Verification.ReviewRunID))
	f.run(t, 0, "workflow", "approve", w.WorkflowID, "accept", "--seq", num(w.Sequence), "--reason", "原固定程序和独审后显式验收")
	approved := f.get(t, original.ID)
	if approved.State != task.Active || approved.Completion != nil || approved.Workflow == nil || !approved.Workflow.Finished {
		t.Fatal("workflow gate automatically completed Task")
	}
	f.run(t, 0, "task", "complete", string(original.ID), "--revision", num(approved.Revision), "--run", string(w.Verification.ReviewRunID))
	if complete := f.get(t, original.ID); complete.State != task.Completed || complete.Completion == nil || complete.Completion.RunID != w.Verification.ReviewRunID || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("explicit separate task acceptance wrong")
	}
	t.Logf("actual native preview zero physical calls; exact selected worker=%s, original patch and fixed program separately approved, review=%s; 3+2 actual loopback, 14 wrong confirmations + 5 real drift/lock refused, duplicate/ordinary no extra execution, two manual acceptance gates", workerRun, w.Verification.ReviewRunID)
}

func TestNativePreparedTaskSkillStartBindingLossE2E(t *testing.T) {
	f, original, opts, other := newNativePreparedSkillStartFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// 真桌面Emitter同步获原RunCreated，取消等待回执的binding ctx而非controller runCtx。
	// 先阻塞事件出口，确保原调用未知回执发生在任何物理模型请求前，再释放同一后台。
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	created := make(chan desktop.StreamEvent, 1)
	var once sync.Once
	api := desktop.NewAPI(app.Service{}, nil, func(e desktop.StreamEvent) {
		if e.Event == nil || e.Event.Type != domain.EventRunCreated {
			return
		}
		once.Do(func() {
			created <- e
			cancel()
			select {
			case <-release:
			case <-t.Context().Done():
			}
		})
	})
	t.Cleanup(func() {
		unblock()
		if err := api.Shutdown(5 * time.Second); err != nil {
			t.Error(err)
		}
	})
	n := desktop.NewService(api)
	q, preview := nativePreparedSkillStartPreview(t, f, original, opts, n)
	c := nativePreparedSkillStartConfirm(q, preview)
	f.assertNoRuns(t)
	f.provider.mu.Lock()
	f.provider.phase = "selected"
	f.provider.mu.Unlock()
	ack, err := n.ConfirmPreparedTaskSkillStartNative(ctx, c)
	if err != nil || ack.Status != "unconfirmed" || !nativePreparedSkillStartAckMatches(ack, c) {
		t.Fatal("binding loss did not return original unknown acknowledgement", ack, err)
	}
	var e desktop.StreamEvent
	select {
	case e = <-created:
	case <-time.After(5 * time.Second):
		t.Fatal("no actual original RunCreated in desktop stream")
	}
	if e.Workspace != f.workspace || e.RunID == "" || e.Event == nil || string(e.Event.RunID) != e.RunID || e.Event.Seq != 1 || len(f.provider.counts()) != 0 {
		t.Fatal("binding-loss barrier did not capture original Run before physical send", e)
	}
	nativePreparedSkillStartRejectRepeat(t, n, q, c)
	if len(f.provider.counts()) != 0 {
		t.Fatal("repeat while original event held dispatched a new request")
	}
	unblock()
	deadline := time.Now().Add(15 * time.Second)
	for {
		v, err := (app.Service{}).GetTask(t.Context(), f.scope, original.ID)
		if err == nil && v.Workflow != nil && v.Workflow.PendingApproval != nil && reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 2}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("original host background did not reach actual Ask after binding loss", err, f.provider.counts())
		}
		select {
		case <-time.After(25 * time.Millisecond):
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	}
	pending := nativePreparedSkillStartAssertAsk(t, f, original, preview)
	if string(pending.Workflow.PendingApproval.RunID) != e.RunID {
		t.Fatal("background lost original actual Run identity")
	}
	worker, err := (app.Service{}).Inspect(t.Context(), f.workspace, f.state, f.scope.Config, e.Event.RunID, true)
	if err != nil || len(worker.Events) == 0 || worker.Events[0].EventHash != e.Event.EventHash {
		t.Fatal("original native stream event not same persisted journal", err)
	}
	before := observeNativePreparedSkillDelivery(t, f, original.ID, other.ID)
	nativePreparedSkillStartRejectRepeat(t, n, q, c)
	if len(before.Runs) != 1 || !reflect.DeepEqual(before, observeNativePreparedSkillDelivery(t, f, original.ID, other.ID)) || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 2}) {
		t.Fatal("unknown acknowledgement repeated or changed original background Run")
	}
	t.Logf("actual binding loss at original RunCreated seq1 %s; unknown exact identity; ordinary/special repeat rejected during held event, same background resumed to original patch Ask with exactly 2 actual loopback, no write/approval or extra Run", e.RunID)
}
