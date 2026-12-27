//go:build e2e && !server && (darwin || linux)

// [INPUT]: 隔离默认本机配置、真实明示单技能 Task 与实际 Git 候选。
// [OUTPUT]: 真原生桥回执与 App 直接交付证据逐字段相同，原三 Run/原 Task 冷读。
// [POS]: 仅独立 HOME、固定本机程序和环回替身，无真实用户状态、模型或远端。
package e2e_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	desktop "github.com/fxbin/yifold/studio/backend"
)

type nativePreparedSkillDeliveryFile struct {
	Mode fs.FileMode
	SHA  string
}
type nativePreparedSkillDeliveryObservation struct {
	Task, Other      app.TaskView
	Runs             []app.RunHistoryItem
	Events           map[domain.RunID][]domain.Event
	Workspace, State map[string]nativePreparedSkillDeliveryFile
}

// 所有读操作都绑定测试自己的默认本机根；SQLite 持久业务与完整原事件分别核对。
// 临时 -shm/-wal 非业务字节，不声称其运行时缓存不变。
func observeNativePreparedSkillDelivery(t *testing.T, f *preparedSkillFixture, id, other app.TaskID) nativePreparedSkillDeliveryObservation {
	t.Helper()
	svc, ctx := app.Service{}, t.Context()
	out := nativePreparedSkillDeliveryObservation{Task: f.get(t, id), Other: f.get(t, other), Events: map[domain.RunID][]domain.Event{}}
	var err error
	out.Runs, err = svc.ListRuns(ctx, f.workspace, f.state, f.scope.Config)
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range out.Runs {
		got, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, run.ID, true)
		if err != nil || got.Projection.ID != run.ID || len(got.Events) == 0 {
			t.Fatal("original Run history missing", run.ID, err)
		}
		out.Events[run.ID] = got.Events
	}
	tree := func(root string, state bool) map[string]nativePreparedSkillDeliveryFile {
		t.Helper()
		found := map[string]nativePreparedSkillDeliveryFile{}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if state && (strings.HasSuffix(path, "-shm") || strings.HasSuffix(path, "-wal")) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			row := nativePreparedSkillDeliveryFile{Mode: info.Mode()}
			if !info.IsDir() {
				if !info.Mode().IsRegular() {
					return errors.New("unexpected fixture nonordinary file")
				}
				raw, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				row.SHA = goalMemoryRefSHA(raw)
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			found[rel] = row
			return nil
		})
		if err != nil || len(found) == 0 {
			t.Fatal("isolation tree observation failed", err)
		}
		return found
	}
	out.Workspace = tree(f.workspace, false)
	out.State = tree(f.state, true)
	return out
}

func TestPreparedSkillNativeGitDeliveryE2E(t *testing.T) {
	f := newPreparedSkillFixture(t)
	ctx, svc := t.Context(), app.Service{}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte { t.Helper(); raw, err := os.ReadFile(path); must(err); return raw }
	num := func(v uint64) string { return strconv.FormatUint(v, 10) }
	// B59 fixture 已隔离 HOME/配置，未创建任务；从一开始用宿主实际默认 state，不复制数据库。
	state := app.DefaultStateDir()
	rel, err := filepath.Rel(f.home, state)
	if err != nil || !filepath.IsAbs(state) || !filepath.IsLocal(rel) || rel == "." {
		t.Fatal("native state not within isolated HOME", state, err)
	}
	must(os.MkdirAll(state, 0700))
	if config.ResolveDefaultPath(f.workspace) != f.config || f.config != filepath.Join(f.home, ".yifold", "config.yaml") {
		t.Fatal("native must resolve original isolated default config")
	}
	f.state, f.scope.StateDir = state, state
	store, err := svc.SkillStoreFor(f.workspace, "workspace")
	must(err)
	must(store.Remove(preparedSkillDecoy))
	git := func(args ...string) string { t.Helper(); return formalLearningGit(t, f.workspace, args...) }
	git("init", "-q", "--object-format=sha1")
	git("add", "--", "verify-answer")
	git("commit", "-qm", "isolated native initial verifier")
	parent := git("rev-parse", "HEAD")
	if git("ls-files") != "verify-answer" {
		t.Fatal("unexpected initial tracked paths")
	}
	original, opts := f.prepare(t, preparedSkillGoal)
	other, _ := f.prepare(t, preparedSkillGoal+" unrelated prepared task")
	args := preparedSkillArgs(original.ID, opts, preparedSkillName, f.portable)
	review := twoRoundJSON[app.PreparedTaskSkillStartReview](t, f.run(t, 0, append([]string{"task", "review-prepared-skill"}, args...)...))
	if !review.ReviewOnly || review.TaskID != original.ID || review.PackageDigest != f.portable || review.SkillSHA256 != goalMemorySHA(f.originalBody) || len(f.provider.counts()) != 0 {
		t.Fatal("original review not pure")
	}
	f.provider.mu.Lock()
	f.provider.phase = "selected"
	f.provider.mu.Unlock()
	f.run(t, cli.ExitApproval, append(append([]string{"task", "start-prepared-with-skill"}, args...), "--expect-review-digest", review.ReviewDigest)...)
	pending := f.get(t, original.ID)
	if pending.Workflow == nil || pending.Workflow.ResumeIndex != 0 || pending.Workflow.PendingApproval == nil {
		t.Fatal("original actual patch Ask missing")
	}
	workerRun := pending.Workflow.PendingApproval.RunID
	if _, err := os.Lstat(filepath.Join(f.workspace, "answer.txt")); !os.IsNotExist(err) {
		t.Fatal("patch ran before explicit approval")
	}
	f.approve(t, pending, cli.ExitApproval)
	programPending := f.get(t, original.ID)
	if programPending.Workflow == nil || programPending.Workflow.ResumeIndex != 1 || programPending.Workflow.PendingApproval == nil {
		t.Fatal("original actual fixed Program Ask missing")
	}
	programRun := programPending.Workflow.PendingApproval.RunID
	f.approve(t, programPending, 0)
	gate := f.get(t, original.ID)
	w := gate.Workflow
	if w == nil || w.Verification == nil || w.Finished || w.Phase != "waiting_human" || w.ResumeIndex != 3 || gate.State != task.Active || gate.Completion != nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed || w.Verification.WorkerRunID != workerRun || w.Verification.ProgramRunID != programRun || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("actual formal task did not reach independent verification gate")
	}
	checkPreparedSkillIntent(t, f, gate, review)
	if w.Verification.ReviewRunID == workerRun || w.Verification.ReviewRunID == programRun || w.Verification.ReviewRunID == "" || string(read(filepath.Join(f.workspace, "answer.txt"))) != f.answer {
		t.Fatal("original candidate/three isolated Runs invalid")
	}
	git("add", "--", "answer.txt")
	git("commit", "-qm", "isolated native actual candidate")
	head, tree := git("rev-parse", "HEAD"), git("rev-parse", "HEAD^{tree}")
	if git("rev-parse", "HEAD^") != parent || git("ls-files") != "answer.txt\nverify-answer" || git("diff", "--name-only", parent, head) != "answer.txt" || git("show", "HEAD:answer.txt") != f.answer {
		t.Fatal("untracked skill must not enter actual Git candidate")
	}
	// 冷读 B60 原 App 证据先成功，旧 B60 native 入口仍错误拒，此处是真红线。
	direct, err := svc.CheckTaskDelivery(ctx, f.scope, original.ID, head, w.Sequence)
	if err != nil || direct.Projection != "reviewed_manual_skill_v1" || direct.Omitted != 0 || direct.TaskID != original.ID || direct.Head != head || direct.Parent != parent || direct.Tree != tree || direct.WorkerRunID != workerRun || direct.ProgramRunID != programRun || direct.ReviewRunID != w.Verification.ReviewRunID {
		t.Fatal("B60 actual direct Git proof missing", err, direct)
	}
	t.Logf("B60 direct exact PASS head=%s, projection=%s omitted=%d, Task=%s seq=%d; physical loopback %v", head, direct.Projection, direct.Omitted, original.ID, w.Sequence, f.provider.counts())
	var constructs atomic.Int32
	api := desktop.NewAPI(app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		constructs.Add(1)
		return nil, errors.New("read-only desktop must not construct model")
	}}, nil, nil)
	t.Cleanup(func() {
		if err := api.Shutdown(5 * time.Second); err != nil {
			t.Error(err)
		}
	})
	native := desktop.NewService(api)
	if !native.NativeTaskDeliveryCheckAvailable(ctx) {
		t.Fatal("actual native capability unavailable")
	}
	q := desktop.NativeTaskDeliveryCheckRequest{Workspace: f.workspace, WorkspaceHash: gate.WorkspaceHash, TaskID: string(original.ID), TaskRevision: gate.Revision, WorkflowID: w.WorkflowID, Sequence: w.Sequence, Head: head}
	raw, err := json.Marshal(q)
	must(err)
	var fields map[string]json.RawMessage
	must(json.Unmarshal(raw, &fields))
	wantKeys := []string{"workspace", "workspace_hash", "task_id", "task_revision", "workflow_id", "sequence", "head"}
	if len(fields) != len(wantKeys) {
		t.Fatal("unexpected native request ABI", string(raw))
	}
	for _, key := range wantKeys {
		if _, ok := fields[key]; !ok {
			t.Fatal("native request lost exact original coordinate", key)
		}
	}
	var parsed desktop.NativeTaskDeliveryCheckRequest
	must(json.Unmarshal(raw, &parsed))
	if parsed != q {
		t.Fatal("native strict decoding mismatch")
	}
	wrongWorkspace, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	baseline := observeNativePreparedSkillDelivery(t, f, original.ID, other.ID)
	got, err := native.CheckTaskDeliveryNative(ctx, parsed)
	if err != nil || got != direct {
		t.Fatalf("actual native receipt must exactly match B60 direct selected projection: %v; actual=%+v", err, got)
	}
	// 原始历史原生状态须独立向用户提供只读投影标签，不通过回执猜测。
	workflowRaw, err := json.Marshal(gate.Workflow)
	must(err)
	var marker map[string]json.RawMessage
	must(json.Unmarshal(workflowRaw, &marker))
	if string(marker["reviewed_manual_skill_selected_v1"]) != "true" {
		t.Fatal("original durable manual skill projection marker missing", string(marker["reviewed_manual_skill_selected_v1"]))
	}
	coldWorkflow, err := svc.WorkflowStatus(ctx, f.workspace, f.state, f.scope.Config, app.WorkflowID(w.WorkflowID))
	must(err)
	coldRaw, err := json.Marshal(coldWorkflow)
	must(err)
	var coldMarker map[string]json.RawMessage
	must(json.Unmarshal(coldRaw, &coldMarker))
	if string(coldMarker["reviewed_manual_skill_selected_v1"]) != string(marker["reviewed_manual_skill_selected_v1"]) {
		t.Fatal("current Workflow/live and embedded cold marker disagree")
	}
	outRaw, err := json.Marshal(got)
	must(err)
	var receipt map[string]json.RawMessage
	must(json.Unmarshal(outRaw, &receipt))
	if string(receipt["projection"]) != "\"reviewed_manual_skill_v1\"" {
		t.Fatal("actual native receipt omitted distinct projection")
	}
	if _, has := receipt["omitted_tracked_files"]; has {
		t.Fatal("Go omitempty zero must remain absent on actual wire")
	}
	if !reflect.DeepEqual(baseline, observeNativePreparedSkillDelivery(t, f, original.ID, other.ID)) || constructs.Load() != 0 {
		t.Fatal("actual native read changed original evidence")
	}
	deny := func(label string, bad desktop.NativeTaskDeliveryCheckRequest) {
		t.Helper()
		result, err := native.CheckTaskDeliveryNative(ctx, bad)
		if err == nil || result != (app.TaskDeliveryCheck{}) {
			t.Fatalf("%s: wrong selection returned evidence %v", label, err)
		}
	}
	for _, test := range []struct {
		label  string
		mutate func(*desktop.NativeTaskDeliveryCheckRequest)
	}{
		{"different workspace", func(r *desktop.NativeTaskDeliveryCheckRequest) { r.Workspace = wrongWorkspace }},
		{"different workspace hash", func(r *desktop.NativeTaskDeliveryCheckRequest) { r.WorkspaceHash = "sha256:" + strings.Repeat("a", 64) }},
		{"other real prepared Task", func(r *desktop.NativeTaskDeliveryCheckRequest) {
			r.TaskID = string(other.ID)
			r.TaskRevision = other.Revision
		}},
		{"revision", func(r *desktop.NativeTaskDeliveryCheckRequest) { r.TaskRevision++ }},
		{"workflow", func(r *desktop.NativeTaskDeliveryCheckRequest) { r.WorkflowID = other.WorkflowBinding.WorkflowID }},
		{"sequence", func(r *desktop.NativeTaskDeliveryCheckRequest) { r.Sequence++ }},
		{"historical parent", func(r *desktop.NativeTaskDeliveryCheckRequest) { r.Head = parent }},
	} {
		bad := q
		test.mutate(&bad)
		deny(test.label, bad)
	}
	if !reflect.DeepEqual(baseline, observeNativePreparedSkillDelivery(t, f, original.ID, other.ID)) || constructs.Load() != 0 || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("failed native selectors changed original evidence")
	}
	// 明确操作合成测试夹具造成实际漂移。Native只读不得修改该漂移; 恢复后回执精确不变。
	verifyRestored := func(label string) {
		t.Helper()
		rec, err := native.CheckTaskDeliveryNative(ctx, q)
		if err != nil || rec != direct {
			t.Fatalf("%s restored receipt drift: %v", label, err)
		}
		if !reflect.DeepEqual(baseline, observeNativePreparedSkillDelivery(t, f, original.ID, other.ID)) {
			t.Fatalf("%s did not preserve physical original evidence", label)
		}
	}
	must(store.SetEnabled(preparedSkillName, false))
	deny("disabled selected", q)
	if _, err := os.Lstat(filepath.Join(filepath.Dir(f.installed), ".yifold-disabled")); err != nil {
		t.Fatal("read-only removed disabled marker", err)
	}
	_, err = svc.EnableReviewedWorkspaceSkill(ctx, f.workspace, f.scope.Config, preparedSkillName, f.portable)
	must(err)
	verifyRestored("disabled")
	drift := strings.Replace(f.originalBody, "Exact selected rule", "Exact changed rule!", 1)
	if drift == f.originalBody || len(drift) != len(f.originalBody) {
		t.Fatal("drift invalid")
	}
	must(os.WriteFile(f.installed, []byte(drift), 0600))
	deny("same-size selected skill drift", q)
	if string(read(f.installed)) != drift {
		t.Fatal("read-only repaired drift")
	}
	must(os.WriteFile(f.installed, []byte(f.originalBody), 0600))
	verifyRestored("same-size selected skill drift")
	extra := filepath.Join(f.workspace, ".agent", "extra")
	must(os.WriteFile(extra, []byte("temporary fixture extra"), 0600))
	deny("extra sidecar entry", q)
	if string(read(extra)) != "temporary fixture extra" {
		t.Fatal("read-only changed extra")
	}
	must(os.Remove(extra))
	verifyRestored("extra sidecar entry")
	if constructs.Load() != 0 || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("native receipt attempted extra physical/model requests")
	}
	f.run(t, cli.ExitFailed, "task", "complete", string(original.ID), "--revision", num(gate.Revision), "--run", string(w.Verification.ReviewRunID))
	f.run(t, 0, "workflow", "approve", w.WorkflowID, "accept", "--seq", num(w.Sequence), "--reason", "明确核对原本机候选证据后验收")
	approved := f.get(t, original.ID)
	if approved.State != task.Active || approved.Completion != nil || approved.Workflow == nil || !approved.Workflow.Finished {
		t.Fatal("workflow gate implicitly accepted Task")
	}
	f.run(t, 0, "task", "complete", string(original.ID), "--revision", num(approved.Revision), "--run", string(w.Verification.ReviewRunID))
	completed := f.get(t, original.ID)
	if completed.State != task.Completed || completed.Completion == nil {
		t.Fatal("explicit Task acceptance missing")
	}
	deny("old accepted coordinate", q)
	q.TaskRevision = completed.Revision
	q.Sequence = completed.Workflow.Sequence
	deny("already completed current coordinate", q)
	if !reflect.DeepEqual(f.get(t, original.ID), completed) || !reflect.DeepEqual(f.get(t, other.ID), other) || constructs.Load() != 0 || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("read-only Native changed accepted Task or caused replay")
	}
	t.Logf("actual native selected reviewed skill projection exact %s; 7 original request fields, omitted physical wire field/0, wrong scope/revision/parent/skill states rejected, 0 extra provider construction/requests, explicit dual human gates only", head)
}
