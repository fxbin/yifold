//go:build e2e && (darwin || linux)

package e2e_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestB100PreparedReferenceSkillActualE2E(t *testing.T) {
	proveB97AcceptedReferenceCandidateActual(t, func(t *testing.T, f taskCLI, scope app.TaskScope, proof app.WorkspaceSkillReferenceSourceReview, home string, bodies []string) {
		proveB99ReferenceTransferWith(t, f, scope, proof, home, bodies, proveB100PreparedReferenceSkill)
	})
}

func TestB101PreparedReferenceSkillGitDeliveryActualE2E(t *testing.T) {
	proveB97AcceptedReferenceCandidateActual(t, func(t *testing.T, f taskCLI, scope app.TaskScope, proof app.WorkspaceSkillReferenceSourceReview, home string, bodies []string) {
		proveB99ReferenceTransferWith(t, f, scope, proof, home, bodies, func(t *testing.T, x referenceTransferTarget) {
			provePreparedReferenceSkillWithDelivery(t, x, true)
		})
	})
}

func proveB100PreparedReferenceSkill(t *testing.T, x referenceTransferTarget) {
	provePreparedReferenceSkillWithDelivery(t, x, false)
}

func provePreparedReferenceSkillWithDelivery(t *testing.T, x referenceTransferTarget, delivery bool, afterAccept ...func(*testing.T, referenceTransferTarget, app.TaskScope, app.TaskView, string)) {
	t.Helper()
	provePreparedReferenceSkillWithOutcome(t, x, delivery, nil, afterAccept...)
}

// 失败分支仅由 B418 合成夹具显式选择，原成功调用参数及验证不变。
func provePreparedReferenceSkillWithOutcome(t *testing.T, x referenceTransferTarget, delivery bool, afterFailure func(*testing.T, referenceTransferTarget, app.TaskScope, app.TaskView, string, app.WorkflowApprovalView, app.WorkflowApprovalView), afterAccept ...func(*testing.T, referenceTransferTarget, app.TaskScope, app.TaskView, string)) {
	t.Helper()
	const goal = "Read the exact reviewed reference and write only answer.txt for the independent sample D"
	const answer = "formal-reference-D\n"
	var calls atomic.Int32
	var authorized atomic.Bool
	var mu sync.Mutex
	var worker, reviewer int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fail := func(reason string) { t.Error(reason); w.WriteHeader(http.StatusBadRequest) }
		if !authorized.Load() {
			fail("read-only preparation unexpectedly dispatched a model")
			return
		}
		mu.Lock()
		defer mu.Unlock()
		var in struct {
			Model    string
			Messages []ports.Message
			Tools    []struct {
				Function struct{ Name, Description string }
			}
		}
		if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(r.Body).Decode(&in) != nil || in.Model != "signal-model" || len(in.Messages) == 0 {
			fail("unexpected formal request")
			return
		}
		var frozen string
		var blocks []string
		hasGoal := false
		for _, m := range in.Messages {
			if m.Role != "user" {
				continue
			}
			hasGoal = hasGoal || strings.Contains(m.Content, goal)
			if _, tail, ok := strings.Cut(m.Content, "冻结验证上下文：\n"); ok {
				frozen, _, _ = strings.Cut(tail, "\n仅输出")
			}
			if strings.HasPrefix(m.Content, "以下技能说明来自此前已成功写入 Journal 的外部内容快照。") {
				blocks = append(blocks, m.Content)
			}
		}
		last := in.Messages[len(in.Messages)-1]
		var receipt contract.ToolResult
		tools := map[string]string{}
		for _, tb := range in.Tools {
			tools[tb.Function.Name] = tb.Function.Description
		}
		if frozen != "" {
			reviewer++
			var v struct {
				TargetRunID     string                       `json:"target_run_id"`
				ProgramCriteria []contract.CriterionEvidence `json:"program_criteria"`
			}
			if len(blocks) != 0 || len(tools) != 3 || tools["skill"] != "" || worker != 4 || json.Unmarshal([]byte(frozen), &v) != nil || v.TargetRunID == "" || len(v.ProgramCriteria) != 1 || v.ProgramCriteria[0].Status != contract.CheckPassed {
				fail("review inherited skill or lacked independent Program")
				return
			}
			switch reviewer {
			case 1:
				learnSSE(w, "review", 1, "read_file", encode(map[string]any{"path": "answer.txt", "offset": 0, "limit": len(answer)}), "")
				return
			case 2:
				var data struct{ Path, Content string }
				if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &receipt) != nil || !receipt.OK || receipt.Truncated || receipt.SHA256 != goalMemorySHA(answer) || json.Unmarshal(receipt.Data, &data) != nil || data.Path != "answer.txt" || data.Content != answer {
					fail("review exact actual bytes missing")
					return
				}
				learnSSE(w, "review", 2, "", nil, `{"findings":[]}`)
				return
			}
			fail("unexpected extra reviewer request")
			return
		}
		worker++
		if !hasGoal || !strings.Contains(tools["skill"], x.proof.Name) || tools["apply_patch"] == "" {
			fail("worker lacks exact skill capability")
			return
		}
		switch worker {
		case 1:
			if len(blocks) != 0 || strings.Contains(tools["skill"], x.bodies[1]) {
				fail("implicitly loaded skill")
				return
			}
			for _, m := range in.Messages {
				if strings.Contains(m.Content, x.bodies[1]) {
					fail("reference leaked before load")
					return
				}
			}
			learnSSE(w, "worker", 1, "skill", encode(map[string]string{"name": x.proof.Name}), "")
			return
		case 2:
			var contents []contract.SkillContent
			if len(blocks) != 1 {
				fail("missing actual activated skill snapshot")
				return
			}
			_, raw, ok := strings.Cut(blocks[0], "\n")
			if !ok || json.Unmarshal([]byte(raw), &contents) != nil || len(contents) != 1 || contents[0].Name != x.proof.Name || contents[0].SHA256 != x.proof.Files[0].SHA256 || len(contents[0].Resources) != 2 || contents[0].Resources[1] != (contract.SkillResource{Path: x.proof.Files[1].Path, SHA256: x.proof.Files[1].SHA256, Bytes: x.proof.Files[1].Bytes}) {
				fail("wrong active exact reference descriptor")
				return
			}
			learnSSE(w, "worker", 2, "skill", encode(map[string]string{"name": x.proof.Name, "file": x.proof.Files[1].Path}), "")
			return
		case 3:
			var ref struct{ Name, File, Content, SHA256 string }
			if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &receipt) != nil || !receipt.OK || receipt.Truncated || receipt.SHA256 != x.proof.Files[1].SHA256 || json.Unmarshal(receipt.Data, &ref) != nil || ref.Name != x.proof.Name || ref.File != x.proof.Files[1].Path || ref.Content != x.bodies[1] || ref.SHA256 != x.proof.Files[1].SHA256 {
				fail("actual reference raw bytes not exact")
				return
			}
			learnSSE(w, "worker", 3, "apply_patch", encode(map[string]string{"path": "answer.txt", "mode": "create", "expected_sha256": "absent", "content": answer}), "")
			return
		case 4:
			if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &receipt) != nil || !receipt.OK || receipt.SHA256 != goalMemorySHA(answer) {
				fail("actual approved patch not exact")
				return
			}
			learnSSE(w, "worker", 4, "", nil, "Sample D complete; verify independently.")
			return
		}
		fail("unexpected extra worker request")
	}))
	defer server.Close()
	cp := filepath.Join(x.home, "formal-reference.yaml")
	if e := os.WriteFile(cp, []byte(baseSignalConfig(server.URL)+"\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: answer-behavior\n      argv: [./verify-answer]\n      cwd: .\n"), 0600); e != nil {
		t.Fatal(e)
	}
	verifyScript := "#!/bin/sh\nset -eu\n[ -f answer.txt ]\n[ ! -L answer.txt ]\n[ \"$(cat answer.txt)\" = formal-reference-D ]\nprintf 'ANSWER_VERIFIED=formal-reference-D\\n'\n"
	if afterFailure != nil {
		verifyScript = "#!/bin/sh\nset -eu\n[ -f answer.txt ]\n[ ! -L answer.txt ]\n[ \"$(cat answer.txt)\" = formal-reference-D ]\nprintf 'B418_FIXED_REFERENCE_REJECTED\\n' >&2\nexit 19\n"
	}
	if e := os.WriteFile(filepath.Join(x.workspace, "verify-answer"), []byte(verifyScript), 0700); e != nil {
		t.Fatal(e)
	}
	var parent string
	if delivery {
		formalLearningGit(t, x.workspace, "init", "-q")
		formalLearningGit(t, x.workspace, "add", "--", "verify-answer", "reference-practice")
		formalLearningGit(t, x.workspace, "commit", "-qm", "isolated baseline")
		parent = formalLearningGit(t, x.workspace, "rev-parse", "HEAD")
		if got := formalLearningGit(t, x.workspace, "ls-files"); got != "reference-practice\nverify-answer" {
			t.Fatalf("unexpected baseline tracked paths: %q", got)
		}
	}
	cfg, e := config.Load(cp, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	svc := app.Service{}
	scope := app.TaskScope{Workspace: x.workspace, StateDir: x.state, Config: cfg}
	action := func(want int, args ...string) []byte {
		t.Helper()
		return x.run(want, append(args, "--workspace", x.workspace, "--state-dir", x.state, "--config", cp, "--json")...)
	}
	num := func(n uint64) string { return strconv.FormatUint(n, 10) }
	created := twoRoundJSON[app.Task](t, action(0, "task", "create", goal, "--accept", preparedSkillStatement, "--criterion-id", preparedSkillCriterion, "--check", preparedSkillCriterion))
	id := string(created.ID)
	plan := twoRoundJSON[app.TaskPlan](t, action(0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "7"))
	saved := twoRoundJSON[app.WorkflowDefinition](t, action(0, "task", "save-plan", id, "--task-revision", num(created.Revision), "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "7"))
	a := []string{id, "--task-revision", num(created.Revision), "--definition-revision", num(saved.Revision), "--plan-digest", plan.Digest}
	admission := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, action(0, append([]string{"task", "plan-admission"}, a...)...))
	action(0, append([]string{"task", "prepare-reviewed-plan"}, append(a, "--config-fingerprint", admission.ConfigFingerprint)...)...)
	before := twoRoundJSON[app.TaskView](t, action(0, "task", "get", id))
	if before.WorkflowBinding == nil || before.WorkflowBinding.Attached || before.Workflow != nil {
		t.Fatal("not original prepared dormant Task")
	}
	runs, e := svc.ListRuns(t.Context(), scope.Workspace, scope.StateDir, scope.Config)
	if e != nil || len(runs) != 1 {
		t.Fatal("expected only prior standalone sample", e)
	}
	opts := app.PreparedTaskFirstStartOptions{Revision: before.Revision, WorkflowID: app.WorkflowID(before.WorkflowBinding.WorkflowID), DefinitionRevision: saved.Revision}
	args := preparedSkillArgs(before.ID, opts, x.proof.Name, x.proof.PackageDigest)
	if raw := action(cli.ExitFailed, append([]string{"task", "review-prepared-skill"}, args...)...); len(raw) != 0 {
		t.Fatal("legacy refusal emitted a review")
	}
	after := twoRoundJSON[app.TaskView](t, action(0, "task", "get", id))
	now, e := svc.ListRuns(t.Context(), scope.Workspace, scope.StateDir, scope.Config)
	if e != nil || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(runs, now) || calls.Load() != 0 {
		t.Fatal("old exact refusal changed prepared Task/Run or made request", e)
	}
	t.Log("actual transferred enabled two-file manual skill, legacy prepared review refused; exact original Task/Run unchanged, zero model requests")
	review := twoRoundJSON[app.PreparedTaskSkillStartReview](t, action(0, append([]string{"task", "review-prepared-reference-skill"}, args...)...))
	if !review.ReviewOnly || !contract.ValidEvidenceDigest(review.ReviewDigest) || review.PackageDigest != x.proof.PackageDigest || review.PackageFiles != 2 || review.ReferencePath != x.proof.Files[1].Path || review.ReferenceSHA256 != x.proof.Files[1].SHA256 || review.ReferenceBytes != x.proof.Files[1].Bytes || review.TaskID != before.ID || calls.Load() != 0 {
		t.Fatal("exact new reference review missing")
	}
	startArgs := append(append([]string{"task", "start-prepared-with-reference-skill"}, args...), "--expect-review-digest", review.ReviewDigest)
	legacy := append([]string{}, startArgs...)
	legacy[1] = "start-prepared-with-skill"
	action(cli.ExitFailed, legacy...)
	refPath := filepath.Join(x.workspace, ".agent", "skills", x.proof.Name, x.proof.Files[1].Path)
	if e := os.WriteFile(refPath, []byte(x.bodies[1]+"drift"), 0600); e != nil {
		t.Fatal(e)
	}
	action(cli.ExitFailed, startArgs...)
	if e := os.WriteFile(refPath, []byte(x.bodies[1]), 0600); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(before, twoRoundJSON[app.TaskView](t, action(0, "task", "get", id))) || calls.Load() != 0 {
		t.Fatal("rejected drift or old proof changed original")
	}
	authorized.Store(true)
	action(cli.ExitApproval, startArgs...)
	pending := twoRoundJSON[app.TaskView](t, action(0, "task", "get", id))
	if pending.Workflow == nil || pending.Workflow.PendingApproval == nil || pending.Workflow.ResumeIndex != 0 || !pending.Workflow.ReviewedManualReferenceSkillSelectedV1 || pending.Workflow.ReviewedManualSkillSelectedV1 || calls.Load() != 3 {
		t.Fatal("original Worker did not pause at exact patch Ask")
	}
	if _, e = os.Lstat(filepath.Join(x.workspace, "answer.txt")); !os.IsNotExist(e) {
		t.Fatal("write before independent approval")
	}
	runID := pending.Workflow.PendingApproval.RunID
	inspect, e := svc.Inspect(t.Context(), scope.Workspace, scope.StateDir, scope.Config, runID, true)
	if e != nil {
		t.Fatal(e)
	}
	nLoad, nRef := 0, 0
	for _, event := range inspect.Events {
		if event.Type != domain.EventOperationSucceeded {
			continue
		}
		var payload struct {
			ToolName string `json:"tool_name"`
			Result   contract.ToolResult
		}
		if json.Unmarshal(event.Payload, &payload) != nil || payload.ToolName != "skill" {
			continue
		}
		var ref struct{ Name, File, Content string }
		if json.Unmarshal(payload.Result.Data, &ref) != nil {
			t.Fatal("invalid skill journal")
		}
		if ref.File == "" {
			nLoad++
		} else if ref.Name == x.proof.Name && ref.File == review.ReferencePath && ref.Content == x.bodies[1] && payload.Result.SHA256 == review.ReferenceSHA256 {
			nRef++
		}
	}
	if nLoad != 1 || nRef != 1 {
		t.Fatal("original Worker exact persisted two read results missing", nLoad, nRef)
	}
	store, e := workflowsqlite.OpenReadOnly(filepath.Join(x.state, "workspaces", pending.WorkspaceHash, "workflow.db"))
	if e != nil {
		t.Fatal(e)
	}
	evs, e := store.Load(t.Context(), review.WorkflowID)
	store.Close()
	if e != nil || len(evs) == 0 || evs[0].SchemaVersion != workflow.ManualSkillReferenceStartIntentEventSchemaV1 {
		t.Fatal("distinct original intent schema not persisted", e)
	}
	snap, e := workflow.Project(evs)
	if e != nil || snap.ManualSkillStartIntent == nil || !snap.ManualSkillStartIntent.HasReference() || snap.ManualSkillStartIntent.ReferenceSHA256 != review.ReferenceSHA256 || snap.ManualSkillStartIntent.ReviewDigest != review.ReviewDigest || len(snap.Attempts["worker"]) != 1 || snap.Attempts["worker"][0].RunID != runID {
		t.Fatal("exact original Workflow linkage missing", e)
	}
	action(cli.ExitFailed, startArgs...)
	if calls.Load() != 3 {
		t.Fatal("duplicate first start made another request")
	}
	approve := func(v app.TaskView, want int) {
		t.Helper()
		w := v.Workflow
		p := w.PendingApproval
		action(want, "workflow", "approve", w.WorkflowID, w.Steps[w.ResumeIndex].ID, "--seq", num(w.Sequence), "--reason", "approve exact isolated invocation", "--run", string(p.RunID), "--operation", string(p.OperationID), "--fingerprint", p.Fingerprint)
	}
	approve(pending, cli.ExitApproval)
	program := twoRoundJSON[app.TaskView](t, action(0, "task", "get", id))
	if program.Workflow == nil || program.Workflow.PendingApproval == nil || program.Workflow.ResumeIndex != 1 {
		t.Fatal("separate fixed Program Ask missing")
	}
	programID := program.Workflow.PendingApproval.RunID
	approve(program, 0)
	gate := twoRoundJSON[app.TaskView](t, action(0, "task", "get", id))
	if afterFailure != nil {
		mu.Lock()
		exact := worker == 4 && reviewer == 0 && calls.Load() == 4
		mu.Unlock()
		if !exact {
			t.Fatal("expected exactly four local Worker surrogate requests and no Reviewer")
		}
		afterFailure(t, x, scope, gate, cp, *pending.Workflow.PendingApproval, *program.Workflow.PendingApproval)
		if calls.Load() != 4 {
			t.Fatal("historical read emitted a new surrogate request")
		}
		return
	}
	w := gate.Workflow
	if w == nil || w.Verification == nil || w.Finished || w.Phase != "waiting_human" || w.Verification.Evaluation.Verdict != contract.VerdictPassed || w.Verification.WorkerRunID != runID || w.Verification.ProgramRunID != programID || w.Verification.ReviewRunID == runID || w.Verification.ReviewRunID == programID || calls.Load() != 6 {
		t.Fatal("independent Program/Review did not reach original human gate", gate)
	}
	b, e := os.ReadFile(filepath.Join(x.workspace, "answer.txt"))
	if e != nil || string(b) != answer {
		t.Fatal("actual patch not exact", e)
	}
	if delivery {
		formalLearningGit(t, x.workspace, "add", "--", "answer.txt")
		formalLearningGit(t, x.workspace, "commit", "-qm", "actual reviewed answer")
		head := formalLearningGit(t, x.workspace, "rev-parse", "HEAD")
		if got := formalLearningGit(t, x.workspace, "diff", "--name-only", parent, head); got != "answer.txt" {
			t.Fatalf("unexpected candidate delta: %q", got)
		}
		check := []string{"task", "delivery-check", id, "--head", head, "--expect-seq", num(w.Sequence)}
		action(cli.ExitFailed, check...)
		t.Log("old ordinary delivery check rejected schema11 original verified candidate")
		check = append(check, "--reviewed-reference-skill")
		receipt := twoRoundJSON[app.TaskDeliveryCheck](t, action(0, check...))
		if receipt.Projection != "reviewed_manual_reference_skill_v1" || receipt.Head != head || receipt.Parent != parent || receipt.Files != 3 || receipt.WorkerRunID != runID || receipt.ProgramRunID != programID || receipt.ReviewRunID != w.Verification.ReviewRunID || receipt.TaskRevision != gate.Revision || receipt.Sequence != w.Sequence || calls.Load() != 6 {
			t.Fatalf("exact two-file Git delivery not proven: %+v", receipt)
		}
		if !contract.ValidEvidenceDigest(receipt.ManagedSkillSetDigest) || receipt.ManagedSkillCount != 1 || receipt.Omitted != 0 {
			t.Fatal("exact managed package identity absent", receipt)
		}
		action(cli.ExitUsage, append(append([]string{}, check...), "--projected-base", parent)...)
		action(cli.ExitUsage, append(append([]string{}, check...), "--reviewed-reference-skill")...)
		action(cli.ExitFailed, "task", "delivery-check", id, "--head", parent, "--expect-seq", num(w.Sequence), "--reviewed-reference-skill")
		action(cli.ExitFailed, "task", "delivery-check", id, "--head", head, "--expect-seq", num(w.Sequence+1), "--reviewed-reference-skill")
		mutate := func(path, bytes, restore string) {
			t.Helper()
			if e := os.WriteFile(path, []byte(bytes), 0600); e != nil {
				t.Fatal(e)
			}
			action(cli.ExitFailed, check...)
			if e := os.WriteFile(path, []byte(restore), 0600); e != nil {
				t.Fatal(e)
			}
		}
		mutate(refPath, x.bodies[1]+"drift", x.bodies[1])
		mainPath := filepath.Join(x.workspace, ".agent", "skills", x.proof.Name, "SKILL.md")
		mutate(mainPath, x.bodies[0]+"drift", x.bodies[0])
		extra := filepath.Join(filepath.Dir(refPath), "extra.md")
		if e := os.WriteFile(extra, []byte("not selected"), 0600); e != nil {
			t.Fatal(e)
		}
		action(cli.ExitFailed, check...)
		if e := os.Remove(extra); e != nil {
			t.Fatal(e)
		}
		link := filepath.Join(x.home, "same-ref-link")
		if e := os.Link(refPath, link); e != nil {
			t.Fatal(e)
		}
		action(cli.ExitFailed, check...)
		if e := os.Remove(link); e != nil {
			t.Fatal(e)
		}
		answerPath := filepath.Join(x.workspace, "answer.txt")
		if e := os.WriteFile(answerPath, []byte("unreviewed"), 0600); e != nil {
			t.Fatal(e)
		}
		formalLearningGit(t, x.workspace, "add", "--", "answer.txt")
		if e := os.WriteFile(answerPath, []byte(answer), 0600); e != nil {
			t.Fatal(e)
		}
		action(cli.ExitFailed, check...)
		formalLearningGit(t, x.workspace, "add", "--", "answer.txt")
		if got := twoRoundJSON[app.TaskDeliveryCheck](t, action(0, check...)); got != receipt {
			t.Fatal("restored exact candidate changed final evidence")
		}
		if !reflect.DeepEqual(gate, twoRoundJSON[app.TaskView](t, action(0, "task", "get", id))) || calls.Load() != 6 {
			t.Fatal("read-only Git delivery changed original Task or made requests")
		}
		t.Log("two-document candidate physically verified; drift, extra resource, hardlink, dirty index, wrong head/seq and mixed modes rejected; exact original Task unchanged")
	}
	action(cli.ExitFailed, "task", "complete", id, "--revision", num(gate.Revision), "--run", string(w.Verification.ReviewRunID))
	action(0, "workflow", "approve", w.WorkflowID, "accept", "--seq", num(w.Sequence), "--reason", "independent fixed Program and Review accepted")
	gate = twoRoundJSON[app.TaskView](t, action(0, "task", "get", id))
	action(0, "task", "complete", id, "--revision", num(gate.Revision), "--run", string(w.Verification.ReviewRunID))
	final := twoRoundJSON[app.TaskView](t, action(0, "task", "get", id))
	if final.State != task.Completed || final.Completion == nil || calls.Load() != 6 {
		t.Fatal("original independent Task acceptance missing")
	}
	for _, verify := range afterAccept {
		verify(t, x, scope, final, cp)
	}
	if calls.Load() != 6 {
		t.Fatal("historical observation dispatched a new request")
	}
	mu.Lock()
	defer mu.Unlock()
	if worker != 4 || reviewer != 2 {
		t.Fatal("physical surrogate count mismatch")
	}
	t.Logf("distinct schema11 original Worker %s; exact activated two-document then fresh reference and separate patch/program approvals; original Program %s, independent Review %s, separate workflow and Task success; 6 local surrogate requests", runID, programID, w.Verification.ReviewRunID)
}
