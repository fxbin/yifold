// [INPUT]: 真实隔离探索回执、两次离线模型运行与用户的拒绝/重新打开。
// [OUTPUT]: 可冷读修订、过期确认拒绝、历史保持与单次采用并发验证。
// [POS]: 仅用合成 Provider，禁止真实网络或业务执行。

package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
)

type discoveryChoiceFixture struct {
	svc    Service
	req    DiscoveryRequest
	model  *discoveryFixture
	scope  PersonalScope
	report DiscoveryReport
}

func setupDiscoveryChoice(t *testing.T, selected bool) discoveryChoiceFixture {
	t.Helper()
	var f discoveryChoiceFixture
	if selected {
		selected := setupSelectedCourse(t)
		f.svc, f.req, f.model, f.scope = selected.svc, selected.request(), selected.model, selected.scope
	} else {
		f.svc, f.req, f.model, f.scope, _ = setupDiscovery(t)
	}
	var err error
	f.report, err = f.svc.RunDiscovery(t.Context(), f.req)
	if err != nil || f.report.Phase != "awaiting_choice" || f.report.Digest == "" || f.report.ChoiceRevision != 0 || len(f.model.requests) != 2 {
		t.Fatal(f.report, err)
	}
	return f
}

func (f discoveryChoiceFixture) choice(r DiscoveryReport, action, reason string) DiscoveryChoiceRequest {
	return DiscoveryChoiceRequest{StateDir: f.req.StateDir, ID: r.ID, Action: action, Reason: reason, ExpectedRevision: r.ChoiceRevision, Confirm: r.Digest}
}
func (f discoveryChoiceFixture) adoption(r DiscoveryReport, workspace string) Adoption {
	return Adoption{ID: r.ID, StateDir: f.req.StateDir, Workspace: workspace, Pick: 1, Confirm: r.Digest}
}
func (f discoveryChoiceFixture) tasks(t *testing.T, workspace string) int {
	t.Helper()
	items, err := (Service{}).ListTasks(t.Context(), TaskScope{Workspace: workspace, StateDir: f.req.StateDir, Config: config.Defaults()}, TaskCatalogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return len(items.Tasks)
}

func TestDiscoveryChoiceRevisionLifecycle(t *testing.T) {
	for _, selected := range []bool{false, true} {
		name := "legacy"
		if selected {
			name = "selected"
		}
		t.Run(name, func(t *testing.T) {
			f := setupDiscoveryChoice(t, selected)
			ctx := t.Context()
			r := f.report
			workspace := t.TempDir()
			if !selected {
				// 字节兼容：初次报告继续使用旧版 schema 与 v1 摘要。
				type legacyReceipt struct {
					ID            string       `json:"id"`
					InputDigest   string       `json:"input_digest"`
					Phase         string       `json:"phase"`
					Planner       DiscoveryRun `json:"planner"`
					Reviewer      DiscoveryRun `json:"reviewer"`
					Pick          int          `json:"pick,omitempty"`
					TaskID        TaskID       `json:"task_id,omitempty"`
					WorkspaceHash string       `json:"workspace_hash,omitempty"`
				}
				name := r.ID + ".json"
				raw, err := checkpointBytes(name, legacyReceipt{ID: r.ID, InputDigest: r.InputDigest, Phase: r.Phase, Planner: r.Planner, Reviewer: r.Reviewer})
				if err != nil {
					t.Fatal(err)
				}
				dir, err := assistantRoot(f.req.StateDir)
				if err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(raw) != string(got) {
					t.Fatal("初始旧回执不兼容", err)
				}
				digest, err := canonicaljson.Fingerprint("assistant-report-v1", struct {
					Input             string
					Planner, Reviewer DiscoveryRun
					Options           assistant.Proposals
					Reviews           assistant.Challenges
				}{r.InputDigest, r.Planner, r.Reviewer, r.Proposals, r.Challenges})
				if err != nil || r.Digest != digest {
					t.Fatal("旧报告摘要改变", err)
				}
			}
			dismiss := f.choice(r, "dismiss", "not_now")
			for _, change := range []func(*DiscoveryChoiceRequest){
				func(q *DiscoveryChoiceRequest) { q.Action = "reopen"; q.Reason = "" },
				func(q *DiscoveryChoiceRequest) { q.Action = "adopt" },
				func(q *DiscoveryChoiceRequest) { q.Reason = "" },
				func(q *DiscoveryChoiceRequest) { q.Reason = "free text" },
				func(q *DiscoveryChoiceRequest) { q.ExpectedRevision++ },
				func(q *DiscoveryChoiceRequest) { q.Confirm = f.req.Confirm },
				func(q *DiscoveryChoiceRequest) { q.ID = "../other" },
			} {
				bad := dismiss
				change(&bad)
				if _, err := f.svc.ChooseDiscovery(ctx, bad); err == nil {
					t.Fatal("无效拒绝获准", bad)
				}
			}
			if cold, err := (Service{}).DiscoveryHistory(ctx, f.req.StateDir, r.ID); err != nil || !reflect.DeepEqual(cold, r) {
				t.Fatal("拒绝路径改写回执", cold, err)
			}
			d, err := f.svc.ChooseDiscovery(ctx, dismiss)
			if err != nil || d.Phase != "dismissed" || d.ChoiceRevision != 1 || d.ChoiceReason != "not_now" || d.Digest == "" || d.Digest == r.Digest {
				t.Fatal(d, err)
			}
			if !reflect.DeepEqual(d.Input, r.Input) || !reflect.DeepEqual(d.Options, r.Options) || !reflect.DeepEqual(d.Reviews, r.Reviews) || d.Planner != r.Planner || d.Reviewer != r.Reviewer || !reflect.DeepEqual(d.Selection, r.Selection) || d.SelectionConfirm != r.SelectionConfirm {
				t.Fatal("original report evidence changed")
			}
			if cold, err := (Service{}).DiscoveryHistory(ctx, f.req.StateDir, r.ID); err != nil || !reflect.DeepEqual(cold, d) {
				t.Fatal("冷读拒绝回执漂移", cold, err)
			}
			if _, err = f.svc.ChooseDiscovery(ctx, dismiss); err == nil {
				t.Fatal("重放拒绝")
			}
			if _, err = f.svc.AdoptDiscovery(ctx, f.adoption(d, workspace)); err == nil {
				t.Fatal("已拒绝仍能采用")
			}
			if _, err = f.svc.RunDiscovery(ctx, f.req); err == nil {
				t.Fatal("已拒绝仍重派模型")
			}
			reopen := f.choice(d, "reopen", "")
			badReopen := reopen
			badReopen.Reason = "irrelevant"
			if _, err = f.svc.ChooseDiscovery(ctx, badReopen); err == nil {
				t.Fatal("reopen 带理由")
			}
			badReopen = reopen
			badReopen.Confirm = r.Digest
			if _, err = f.svc.ChooseDiscovery(ctx, badReopen); err == nil {
				t.Fatal("旧确认重新打开")
			}
			reopened, err := f.svc.ChooseDiscovery(ctx, reopen)
			if err != nil || reopened.Phase != "awaiting_choice" || reopened.ChoiceRevision != 2 || reopened.ChoiceReason != "" || reopened.Digest == r.Digest || reopened.Digest == d.Digest {
				t.Fatal(reopened, err)
			}
			if _, err = f.svc.ChooseDiscovery(ctx, reopen); err == nil {
				t.Fatal("重放 reopen")
			}
			if _, err = f.svc.AdoptDiscovery(ctx, f.adoption(r, workspace)); err == nil {
				t.Fatal("初始采用权限在重新打开后复活")
			}
			if _, err = f.svc.AdoptDiscovery(ctx, f.adoption(d, workspace)); err == nil {
				t.Fatal("拒绝确认替代新采用确认")
			}
			if n := f.tasks(t, workspace); n != 0 {
				t.Fatal("choice created task", n)
			}
			task, err := f.svc.AdoptDiscovery(ctx, f.adoption(reopened, workspace))
			if err != nil || task.Task.ID == "" {
				t.Fatal(task, err)
			}
			adopted, err := (Service{}).DiscoveryHistory(ctx, f.req.StateDir, r.ID)
			if err != nil || adopted.Phase != "adopted" || adopted.ChoiceRevision != 2 || adopted.Digest != reopened.Digest {
				t.Fatal(adopted, err)
			}
			if _, err = f.svc.ChooseDiscovery(ctx, f.choice(adopted, "dismiss", "irrelevant")); err == nil {
				t.Fatal("已采用报告仍能拒绝")
			}
			if n := f.tasks(t, workspace); n != 1 || len(f.model.requests) != 2 {
				t.Fatal(n, len(f.model.requests))
			}
		})
	}
}

func TestDiscoveryChoiceStaleDismissButNoReopen(t *testing.T) {
	for _, selected := range []bool{false, true} {
		name := "legacy"
		if selected {
			name = "selected"
		}
		t.Run(name, func(t *testing.T) {
			f := setupDiscoveryChoice(t, selected)
			ctx := t.Context()
			caseID := ""
			for _, e := range f.report.Input.Evidence {
				if e.Kind == "case" {
					caseID = e.ID
				}
			}
			if _, err := f.scope.Close(caseID, true); err != nil {
				t.Fatal(err)
			}
			d, err := f.svc.ChooseDiscovery(ctx, f.choice(f.report, "dismiss", "mistaken"))
			if err != nil || d.Phase != "dismissed" || d.ChoiceRevision != 1 {
				t.Fatal(d, err)
			}
			if _, err = f.svc.ChooseDiscovery(ctx, f.choice(d, "reopen", "")); err == nil {
				t.Fatal("失效资料重新打开")
			}
			if current, err := (Service{}).DiscoveryHistory(ctx, f.req.StateDir, d.ID); err != nil || !reflect.DeepEqual(current, d) {
				t.Fatal("失效报告冷读不应改变事实", current, err)
			}
			if _, err = f.svc.AdoptDiscovery(ctx, f.adoption(d, t.TempDir())); err == nil {
				t.Fatal("失效拒绝报告仍可采用")
			}
			if len(f.model.requests) != 2 {
				t.Fatal("model re-dispatch")
			}
		})
	}
}

func TestDiscoveryChoiceConcurrentDismissAdopt(t *testing.T) {
	for _, selected := range []bool{false, true} {
		name := "legacy"
		if selected {
			name = "selected"
		}
		t.Run(name, func(t *testing.T) {
			f := setupDiscoveryChoice(t, selected)
			ctx := t.Context()
			workspace := t.TempDir()
			ready := make(chan struct{})
			dismissed, adopted := make(chan error, 1), make(chan error, 1)
			dis := f.choice(f.report, "dismiss", "irrelevant")
			ad := f.adoption(f.report, workspace)
			go func() { <-ready; _, err := f.svc.ChooseDiscovery(ctx, dis); dismissed <- err }()
			go func() { <-ready; _, err := f.svc.AdoptDiscovery(ctx, ad); adopted <- err }()
			close(ready)
			d, a := <-dismissed, <-adopted
			if (d == nil) == (a == nil) {
				t.Fatal("must have exactly one winner", d, a)
			}
			cold, err := (Service{}).DiscoveryHistory(ctx, f.req.StateDir, f.report.ID)
			if err != nil {
				t.Fatal(err)
			}
			n := f.tasks(t, workspace)
			if d == nil && (cold.Phase != "dismissed" || cold.ChoiceRevision != 1 || n != 0) || a == nil && (cold.Phase != "adopted" || cold.ChoiceRevision != 0 || n != 1) {
				t.Fatal(cold.Phase, cold.ChoiceRevision, n, d, a)
			}
			if len(f.model.requests) != 2 {
				t.Fatal("model re-dispatch")
			}
		})
	}
}

func TestDiscoveryChoiceRejectsMalformedReceipt(t *testing.T) {
	f := setupDiscoveryChoice(t, false)
	ctx := t.Context()
	name := f.report.ID + ".json"
	for _, mutate := range []func(*DiscoveryReceipt){
		func(r *DiscoveryReceipt) { r.ChoiceRevision = 1 },
		func(r *DiscoveryReceipt) { r.ChoiceReason = "irrelevant" },
		func(r *DiscoveryReceipt) { r.Phase = "dismissed"; r.ChoiceReason = "irrelevant" },
		func(r *DiscoveryReceipt) { r.Phase = "dismissed"; r.ChoiceRevision = 1; r.ChoiceReason = "free text" },
		func(r *DiscoveryReceipt) { r.Phase = "dismissed"; r.ChoiceRevision = 2; r.ChoiceReason = "irrelevant" },
		func(r *DiscoveryReceipt) {
			r.Phase = "dismissed"
			r.ChoiceRevision = 1
			r.ChoiceReason = "irrelevant"
			r.TaskID = "task_opaque"
		},
		func(r *DiscoveryReceipt) { r.Phase = "proposal_started"; r.ChoiceRevision = 2 },
	} {
		r := f.report.DiscoveryReceipt
		mutate(&r)
		if err := withAssistantState(f.req.StateDir, name, true, func(root *os.Root) error { return saveCheckpoint(root, name, r) }); err != nil {
			t.Fatal(err)
		}
		if r, err := (Service{}).DiscoveryHistory(ctx, f.req.StateDir, f.report.ID); err == nil {
			t.Fatal("accepted malformed receipt", r)
		}
		if _, err := f.svc.ChooseDiscovery(ctx, f.choice(f.report, "dismiss", "not_now")); err == nil {
			t.Fatal("rewrote malformed receipt")
		}
	}
	if err := withAssistantState(f.req.StateDir, name, true, func(root *os.Root) error {
		return saveCheckpoint(root, name, f.report.DiscoveryReceipt)
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := (Service{}).DiscoveryHistory(ctx, f.req.StateDir, f.report.ID); err != nil || !reflect.DeepEqual(got, f.report) {
		t.Fatal(got, err)
	}
}
