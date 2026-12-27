// [INPUT]: 原生技能首启精确请求和独立合成原 Task/Worker 回执形状。
// [OUTPUT]: 不受信字段、非原生宿主、原审阅及首个 Worker 未核实的拒绝。
// [POS]: backend 定向合同；真实持久链/模型替身由独立隔离集成用例验证。
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func nativePreparedSkillStartFixture() NativePreparedTaskSkillStartConfirmRequest {
	sha := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	return NativePreparedTaskSkillStartConfirmRequest{
		NativePreparedTaskSkillStartRequest: NativePreparedTaskSkillStartRequest{
			Workspace: "/tmp/isolated-manual", WorkspaceHash: sha("1"), TaskID: "task_1_" + strings.Repeat("a", 22),
			PreparedRevision: 2, WorkflowID: "wf_reviewed_limit_" + strings.Repeat("b", 64), DefinitionRevision: 1, Name: "fixture-manual"},
		PackageDigest: sha("2"), SkillSHA256: sha("3"), ContentDigest: sha("4"), SourceDigest: sha("5"), ReviewDigest: sha("6"),
		AllowSkillSend: true, AllowModelSend: true,
	}
}

func TestNativePreparedTaskSkillStartExactRequests(t *testing.T) {
	q := nativePreparedSkillStartFixture()
	raw, err := json.Marshal(q)
	var confirm NativePreparedTaskSkillStartConfirmRequest
	if err != nil || json.Unmarshal(raw, &confirm) != nil || confirm != q {
		t.Fatal("exact confirm did not round-trip", err)
	}
	base, err := json.Marshal(q.NativePreparedTaskSkillStartRequest)
	var preview NativePreparedTaskSkillStartRequest
	if err != nil || json.Unmarshal(base, &preview) != nil || preview != q.NativePreparedTaskSkillStartRequest {
		t.Fatal("exact preview did not round-trip", err)
	}
	for name, change := range map[string]func(*NativePreparedTaskSkillStartConfirmRequest){
		"skill consent":        func(v *NativePreparedTaskSkillStartConfirmRequest) { v.AllowSkillSend = false },
		"model consent":        func(v *NativePreparedTaskSkillStartConfirmRequest) { v.AllowModelSend = false },
		"relative path":        func(v *NativePreparedTaskSkillStartConfirmRequest) { v.Workspace = "workspace" },
		"path traversal":       func(v *NativePreparedTaskSkillStartConfirmRequest) { v.Workspace = "/tmp/../work" },
		"control path":         func(v *NativePreparedTaskSkillStartConfirmRequest) { v.Workspace += "\u202e" },
		"bad workspace digest": func(v *NativePreparedTaskSkillStartConfirmRequest) { v.WorkspaceHash = "bad" },
		"bad task":             func(v *NativePreparedTaskSkillStartConfirmRequest) { v.TaskID = "other" },
		"old unbounded":        func(v *NativePreparedTaskSkillStartConfirmRequest) { v.WorkflowID = "wf_1_" + strings.Repeat("a", 22) },
		"zero workflow": func(v *NativePreparedTaskSkillStartConfirmRequest) {
			v.WorkflowID = "wf_reviewed_limit_" + strings.Repeat("0", 64)
		},
		"prepared rev":    func(v *NativePreparedTaskSkillStartConfirmRequest) { v.PreparedRevision = 1 },
		"overflow rev":    func(v *NativePreparedTaskSkillStartConfirmRequest) { v.PreparedRevision = 1 << 53 },
		"definition rev":  func(v *NativePreparedTaskSkillStartConfirmRequest) { v.DefinitionRevision = 0 },
		"source path":     func(v *NativePreparedTaskSkillStartConfirmRequest) { v.Name = "../skill" },
		"credential name": func(v *NativePreparedTaskSkillStartConfirmRequest) { v.Name = "sk-" + strings.Repeat("a", 32) },
		"review digest":   func(v *NativePreparedTaskSkillStartConfirmRequest) { v.ReviewDigest = "bad" },
		"source digest":   func(v *NativePreparedTaskSkillStartConfirmRequest) { v.SourceDigest = "" },
		"package digest":  func(v *NativePreparedTaskSkillStartConfirmRequest) { v.PackageDigest = "bad" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := q
			change(&bad)
			data, err := json.Marshal(bad)
			if err != nil || nativePreparedTaskSkillStartConfirmOK(bad) || json.Unmarshal(data, &confirm) == nil {
				t.Fatal("invalid confirmation admitted", err)
			}
		})
	}
	for _, extra := range []string{`"workspace":"/tmp/other"`, `"state_dir":"/tmp/hidden"`, `"provider":"other"`, `"path":"/tmp/source"`, `"Workspace":"/tmp/other"`, `"body":"raw"`, `"scope":"user"`} {
		bad := append(append([]byte(nil), raw[:len(raw)-1]...), []byte(","+extra+"}")...)
		if json.Unmarshal(bad, &confirm) == nil {
			t.Fatal("extra/duplicate field admitted", extra)
		}
	}
	for _, bad := range []string{
		strings.Replace(string(raw), `"allow_skill_send":true`, `"allow_skill_send":null`, 1),
		strings.Replace(string(raw), `,"allow_skill_send":true`, "", 1),
		strings.Replace(string(raw), `"allow_model_send":true`, `"allow_model_send":"true"`, 1),
		string(raw) + "{}",
	} {
		if json.Unmarshal([]byte(bad), &confirm) == nil {
			t.Fatal("invalid JSON admitted")
		}
	}
	if json.Unmarshal(raw, &preview) == nil || json.Unmarshal(base, &confirm) == nil {
		t.Fatal("preview and confirmation silently interchanged")
	}
}

func TestNativePreparedTaskSkillStartAvailability(t *testing.T) {
	var absent *Service
	q := nativePreparedSkillStartFixture()
	if absent.NativePreparedTaskSkillStartAvailable(t.Context()) {
		t.Fatal("empty host available")
	}
	if got, err := absent.PreviewPreparedTaskSkillStartNative(t.Context(), q.NativePreparedTaskSkillStartRequest); err == nil || got != (app.PreparedTaskSkillStartReview{}) {
		t.Fatal("empty host touched review")
	}
	if got, err := absent.ConfirmPreparedTaskSkillStartNative(t.Context(), q); err == nil || got != (NativePreparedTaskSkillStartAck{}) {
		t.Fatal("empty host confirmed")
	}
	api := NewAPI(app.Service{}, nil, nil)
	t.Cleanup(func() { _ = api.controller.Shutdown(time.Second) })
	svc := NewService(api)
	cancelled, stop := context.WithCancel(t.Context())
	stop()
	if svc.NativePreparedTaskSkillStartAvailable(cancelled) || svc.NativePreparedTaskSkillStartAvailable(nil) {
		t.Fatal("cancelled/missing context available")
	}
	if _, err := svc.ConfirmPreparedTaskSkillStartNative(cancelled, q); err == nil {
		t.Fatal("cancelled confirmation accepted")
	}
	if svc.NativePreparedTaskSkillStartAvailable(t.Context()) != nativeGoalWorkerMemoryReceiptEnabled {
		t.Fatal("native platform availability changed")
	}
	if !nativeGoalWorkerMemoryReceiptEnabled {
		if _, err := svc.PreviewPreparedTaskSkillStartNative(t.Context(), q.NativePreparedTaskSkillStartRequest); err == nil {
			t.Fatal("server preview touched local state")
		}
		if _, err := svc.ConfirmPreparedTaskSkillStartNative(t.Context(), q); err == nil {
			t.Fatal("server confirmation touched local state")
		}
	}
	q.Name = "../bad"
	if _, err := svc.PreviewPreparedTaskSkillStartNative(t.Context(), q.NativePreparedTaskSkillStartRequest); err == nil {
		t.Fatal("invalid preview not rejected before disk")
	}
	if _, err := svc.ConfirmPreparedTaskSkillStartNative(t.Context(), q); err == nil {
		t.Fatal("invalid confirm not rejected before disk")
	}
	if len(api.goalMemoryStart.consumed) != 0 {
		t.Fatal("invalid calls claimed a task")
	}
}

func nativePreparedSkillReviewAndView(q NativePreparedTaskSkillStartConfirmRequest) (app.PreparedTaskSkillStartReview, app.TaskView) {
	sha := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	review := app.PreparedTaskSkillStartReview{ReviewOnly: true, WorkspaceHash: q.WorkspaceHash, TaskID: app.TaskID(q.TaskID), PreparedRevision: q.PreparedRevision,
		WorkflowID: workflow.ID(q.WorkflowID), DefinitionRevision: q.DefinitionRevision, ReviewedTaskRevision: q.PreparedRevision - 1,
		ReviewedPlanDigest: sha("7"), DefinitionSHA256: sha("8"), ConfigFingerprint: sha("9"), AcceptanceDigest: sha("a"), Name: q.Name,
		PackageDigest: q.PackageDigest, SkillSHA256: q.SkillSHA256, ContentDigest: q.ContentDigest, SourceDigest: q.SourceDigest, ReviewDigest: q.ReviewDigest,
		PackageFiles: 1, PackageBytes: 350, MaxModelRequests: 5}
	b := &task.WorkflowBinding{WorkflowID: q.WorkflowID, Attached: true, DefinitionID: "wfl_task_plan_" + q.TaskID, DefinitionRevision: q.DefinitionRevision,
		DefinitionArtifact: contract.Ref{SHA256: review.DefinitionSHA256, Bytes: 1}, ConfigFingerprint: review.ConfigFingerprint,
		AuthorizedRevision: review.ReviewedTaskRevision, ReviewedPlanDigest: review.ReviewedPlanDigest, MaxModelRequests: review.MaxModelRequests}
	ref := &app.WorkflowDefinitionRef{ID: workflow.DefinitionID(b.DefinitionID), Revision: b.DefinitionRevision, Artifact: b.DefinitionArtifact}
	run := domain.RunID(domain.NewID("run"))
	w := &app.WorkflowStatusView{ReviewedManualSkillSelectedV1: true, WorkflowID: q.WorkflowID, WorkspaceHash: q.WorkspaceHash,
		TaskID: q.TaskID, TaskState: string(task.Active), Definition: ref, ConfigFingerprint: b.ConfigFingerprint, Sequence: 2,
		Steps: []app.WorkflowStepView{{ID: "worker", Kind: workflow.StepKindExecute, RunID: run, RunPhase: "waiting_approval",
			Attempts: []workflow.Attempt{{Number: 1, RunID: run, CreationEventID: "original-creation", StartedSeq: 2}}}, {}, {}, {}}}
	view := app.TaskView{Task: task.Task{ID: app.TaskID(q.TaskID), WorkspaceHash: q.WorkspaceHash, Revision: q.PreparedRevision + 1, State: task.Active,
		Definition: task.Definition{AcceptanceDigest: review.AcceptanceDigest}, WorkflowBinding: b}, Workflow: w}
	return review, view
}

func TestNativePreparedTaskSkillStartOriginalReceipt(t *testing.T) {
	q := nativePreparedSkillStartFixture()
	review, view := nativePreparedSkillReviewAndView(q)
	if !nativePreparedTaskSkillConfirmMatches(q, review) || !nativePreparedTaskSkillReturned(q, review, view, &ports.WaitingApprovalError{}) {
		t.Fatal("exact review and actual first Worker shape rejected")
	}
	for _, change := range []func(*app.PreparedTaskSkillStartReview){
		func(r *app.PreparedTaskSkillStartReview) { r.PackageDigest = q.ReviewDigest },
		func(r *app.PreparedTaskSkillStartReview) { r.SkillSHA256 = q.ReviewDigest },
		func(r *app.PreparedTaskSkillStartReview) { r.ContentDigest = q.ReviewDigest },
		func(r *app.PreparedTaskSkillStartReview) { r.SourceDigest = q.ReviewDigest },
		func(r *app.PreparedTaskSkillStartReview) { r.ReviewDigest = q.SourceDigest },
		func(r *app.PreparedTaskSkillStartReview) { r.PreparedRevision++ },
		func(r *app.PreparedTaskSkillStartReview) { r.Name = "other" },
	} {
		bad := review
		change(&bad)
		if nativePreparedTaskSkillConfirmMatches(q, bad) {
			t.Fatal("changed original review accepted")
		}
	}
	for name, change := range map[string]func(*app.TaskView){
		"no marker":         func(v *app.TaskView) { v.Workflow.ReviewedManualSkillSelectedV1 = false },
		"created only":      func(v *app.TaskView) { v.Workflow.Sequence = 1 },
		"no Worker":         func(v *app.TaskView) { v.Workflow.Steps[0].RunID = "" },
		"missing Run":       func(v *app.TaskView) { v.Workflow.Steps[0].RunPhase = "binding_unconfirmed" },
		"no attempt":        func(v *app.TaskView) { v.Workflow.Steps[0].Attempts = nil },
		"wrong Run":         func(v *app.TaskView) { v.Workflow.Steps[0].Attempts[0].RunID += "x" },
		"no creation event": func(v *app.TaskView) { v.Workflow.Steps[0].Attempts[0].CreationEventID = "" },
		"foreign workflow":  func(v *app.TaskView) { v.Workflow.WorkflowID += "x" },
		"foreign task":      func(v *app.TaskView) { v.Workflow.TaskID += "x" },
		"old rev":           func(v *app.TaskView) { v.Revision-- },
		"goal binding":      func(v *app.TaskView) { v.WorkflowBinding.GoalSequenceDigest = q.ReviewDigest },
		"foreign plan":      func(v *app.TaskView) { v.WorkflowBinding.ReviewedPlanDigest = q.ReviewDigest },
	} {
		t.Run(name, func(t *testing.T) {
			_, bad := nativePreparedSkillReviewAndView(q)
			change(&bad)
			if nativePreparedTaskSkillReturned(q, review, bad, nil) {
				t.Fatal("unconfirmed receipt accepted")
			}
		})
	}
	for _, err := range []error{app.ErrManualSkillFirstDispatchUnconfirmed, app.ErrTaskConflict, app.ErrStateCorrupt, app.ErrWorkflowAttemptUnconfirmed, errors.Join(app.ErrTaskConflict, errors.New("other owner"))} {
		if nativePreparedTaskSkillReturned(q, review, view, err) {
			t.Fatal("uncertain original ownership presented as returned")
		}
	}
	ack := nativePreparedTaskSkillAck(q, "unconfirmed", CodeManualSkillFirstDispatchUnconfirmed)
	raw, err := json.Marshal(ack)
	if err != nil || strings.Contains(string(raw), q.Workspace) || strings.Contains(string(raw), "allow_skill_send") ||
		ack.PackageDigest != q.PackageDigest || ack.ReviewDigest != q.ReviewDigest || ack.Status != "unconfirmed" || ack.ErrorCode != CodeManualSkillFirstDispatchUnconfirmed {
		t.Fatal("unknown receipt leaked workspace/consent or lost original proof", err)
	}
}
