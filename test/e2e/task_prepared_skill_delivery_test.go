//go:build e2e && (darwin || linux)

// [INPUT]: 独立显式选用的原手动技能、真实本机 Git 候选与三条原运行链。
// [OUTPUT]: 严格绑定当前包、候选和原验证证据的只读交付核对。
// [POS]: 独立临时工作区及环回替身；任何漂移拒绝，无自动验收或模型调用。
package e2e_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func TestPreparedTaskReviewedSkillGitDeliveryE2E(t *testing.T) {
	f := newPreparedSkillFixture(t)
	ctx, svc := t.Context(), app.Service{}
	store, err := svc.SkillStoreFor(f.workspace, "workspace")
	if err != nil || store.Remove(preparedSkillDecoy) != nil {
		t.Fatal("remove only isolated test decoy", err)
	}
	git := func(args ...string) string {
		t.Helper()
		return formalLearningGit(t, f.workspace, args...)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		raw, err := os.ReadFile(path)
		must(err)
		return string(raw)
	}
	write := func(path, value string) {
		t.Helper()
		must(os.WriteFile(path, []byte(value), 0600))
	}
	num := func(v uint64) string { return strconv.FormatUint(v, 10) }
	git("init", "-q")
	git("add", "--", "verify-answer")
	git("commit", "-qm", "initial fixed verifier")
	parent := git("rev-parse", "HEAD")
	parentTree := git("rev-parse", "HEAD^{tree}")
	if git("ls-files") != "verify-answer" || git("status", "--short", "--untracked-files=all") != "?? .agent/skills/.yifold-skills.lock\n?? .agent/skills/"+preparedSkillName+"/SKILL.md" {
		t.Fatal("initial isolated Git inventory not exact")
	}
	original, opts := f.prepare(t, preparedSkillGoal)
	args := preparedSkillArgs(original.ID, opts, preparedSkillName, f.portable)
	review := twoRoundJSON[app.PreparedTaskSkillStartReview](t, f.run(t, 0, append([]string{"task", "review-prepared-skill"}, args...)...))
	if !review.ReviewOnly || review.TaskID != original.ID || review.PackageDigest != f.portable || review.SkillSHA256 != goalMemorySHA(f.originalBody) || len(f.provider.counts()) != 0 {
		t.Fatal("original pure review mismatch")
	}
	f.provider.mu.Lock()
	f.provider.phase = "selected"
	f.provider.mu.Unlock()
	f.run(t, cli.ExitApproval, append(append([]string{"task", "start-prepared-with-skill"}, args...), "--expect-review-digest", review.ReviewDigest)...)
	pending := f.get(t, original.ID)
	if pending.Workflow == nil || pending.Workflow.PendingApproval == nil || pending.Workflow.ResumeIndex != 0 {
		t.Fatal("expected original patch Ask")
	}
	workerRun := pending.Workflow.PendingApproval.RunID
	workerBefore, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, workerRun, true)
	must(err)
	loads := 0
	for _, e := range workerBefore.Events {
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
		var content contract.SkillContent
		if !payload.Result.OK || json.Unmarshal(payload.Result.Data, &content) != nil || content.Name != preparedSkillName || content.Scope != "workspace" || content.SHA256 != review.SkillSHA256 || content.SourceDigest != review.SourceDigest {
			t.Fatal("actual original selected skill load mismatch")
		}
		d, err := skills.ReviewedManualContentDigest(content)
		if err != nil || d != review.ContentDigest {
			t.Fatal("actual original material identity mismatch", err)
		}
		loads++
	}
	if loads != 1 || len(f.provider.counts()) != 1 || f.provider.counts()["worker"] != 2 {
		t.Fatal("original real load and patch proposal not unique")
	}
	if _, err := os.Lstat(filepath.Join(f.workspace, "answer.txt")); !os.IsNotExist(err) {
		t.Fatal("patch ran before approval")
	}
	f.approve(t, pending, cli.ExitApproval)
	programPending := f.get(t, original.ID)
	if programPending.Workflow == nil || programPending.Workflow.PendingApproval == nil || programPending.Workflow.ResumeIndex != 1 {
		t.Fatal("expected actual fixed Program Ask")
	}
	programRun := programPending.Workflow.PendingApproval.RunID
	programOp := programPending.Workflow.PendingApproval.OperationID
	f.approve(t, programPending, 0)
	gate := f.get(t, original.ID)
	w := gate.Workflow
	if w == nil || w.Verification == nil || w.Phase != "waiting_human" || w.Finished || w.ResumeIndex != 3 || gate.State != task.Active || gate.Completion != nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("original independent verification did not reach manual gate")
	}
	report := w.Verification
	if report.WorkerRunID != workerRun || report.ProgramRunID != programRun || report.ReviewRunID == "" || report.ReviewRunID == workerRun || report.ReviewRunID == programRun {
		t.Fatal("three actual original independent Runs must be distinct")
	}
	snap := checkPreparedSkillIntent(t, f, gate, review)
	if len(snap.Attempts["worker"]) != 1 || snap.Attempts["worker"][0].RunID != workerRun {
		t.Fatal("exact selected original attempt missing")
	}
	beforeJournals := map[domain.RunID][]domain.Event{}
	for _, id := range []domain.RunID{workerRun, programRun, report.ReviewRunID} {
		i, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, id, true)
		must(err)
		if i.Projection.State != domain.RunCompleted || len(i.Events) == 0 {
			t.Fatal("original Run not completed")
		}
		beforeJournals[id] = i.Events
	}
	programWitness := 0
	for _, e := range beforeJournals[programRun] {
		if e.Type == domain.EventModelRequestStarted {
			t.Fatal("fixed Program made model request")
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
			t.Fatal("fixed Program actual witness mismatch")
		}
		programWitness++
	}
	if programWitness != 1 {
		t.Fatal("fixed Program unique witness missing")
	}
	if read(filepath.Join(f.workspace, "answer.txt")) != f.answer {
		t.Fatal("actual generated candidate bytes differ")
	}
	git("add", "--", "answer.txt")
	git("commit", "-qm", "candidate with only verified code path")
	head, tree := git("rev-parse", "HEAD"), git("rev-parse", "HEAD^{tree}")
	if git("rev-parse", "HEAD^") != parent || git("rev-parse", "HEAD^^{tree}") != parentTree || git("show", "HEAD:answer.txt") != f.answer || git("diff", "--name-only", parent, head) != "answer.txt" || git("ls-files") != "answer.txt\nverify-answer" {
		t.Fatal("actual one-child Git candidate not exact")
	}
	t.Logf("actual original selected %s, Worker=%s Program=%s Review=%s, physical requests=3+2, waiting_human seq=%d, Git HEAD=%s parent=%s; expect managed sidecar delivery (no tracked .agent)", preparedSkillName, workerRun, programRun, report.ReviewRunID, w.Sequence, head, parent)
	check := func(expected int, h string, seq uint64) []byte {
		t.Helper()
		index := filepath.Join(f.workspace, ".git", "index")
		rawIndex := read(index)
		currentHead := git("rev-parse", "HEAD")
		output := f.run(t, expected, "task", "delivery-check", string(original.ID), "--head", h, "--expect-seq", num(seq))
		if read(index) != rawIndex || git("rev-parse", "HEAD") != currentHead {
			t.Fatal("read-only delivery changed physical Git index or HEAD")
		}
		if expected != 0 && len(strings.TrimSpace(string(output))) != 0 {
			t.Fatal("rejection returned apparent successful receipt", string(output))
		}
		return output
	}
	delivery := twoRoundJSON[app.TaskDeliveryCheck](t, check(0, head, w.Sequence))
	if delivery.Projection != "reviewed_manual_skill_v1" || delivery.Omitted != 0 || delivery.Head != head || delivery.Parent != parent || delivery.Tree != tree || delivery.TaskID != original.ID || delivery.TaskRevision != gate.Revision || delivery.WorkflowID != w.WorkflowID || delivery.Sequence != w.Sequence || delivery.Phase != "waiting_human" || delivery.WorkerRunID != workerRun || delivery.ProgramRunID != programRun || delivery.ReviewRunID != report.ReviewRunID || delivery.ReviewedPlanDigest != review.ReviewedPlanDigest || !contract.ValidEvidenceDigest(delivery.ProgramEvidenceSHA256) || !contract.ValidEvidenceDigest(delivery.ReviewEvidenceSHA256) || !contract.ValidEvidenceDigest(delivery.VerificationDigest) {
		t.Fatal("delivery did not bind exact original skill projection and code evidence", delivery)
	}
	lockpath := filepath.Join(f.workspace, ".agent", "skills", ".yifold-skills.lock")
	if _, err := os.Lstat(lockpath); err != nil {
		t.Fatal(err)
	}
	lockBytes := read(lockpath)
	negative := func(label string, mutate, restore func()) {
		t.Helper()
		mutate()
		check(cli.ExitFailed, head, w.Sequence)
		restore()
		if got := twoRoundJSON[app.TaskDeliveryCheck](t, check(0, head, w.Sequence)); got != delivery {
			t.Fatalf("%s: restored exact receipt differs", label)
		}
		t.Logf("strict negative %s rejected and exact receipt restored", label)
	}
	check(cli.ExitFailed, parent, w.Sequence)
	check(cli.ExitFailed, head, w.Sequence+1)
	for _, path := range []string{"untracked.txt", ".env", ".agent/config.yaml", ".agent/extra", ".agent/skills/extra", ".agent/skills/" + preparedSkillName + "/extra.md"} {
		p := filepath.Join(f.workspace, path)
		negative(path, func() { write(p, "fixture only\n") }, func() { must(os.Remove(p)) })
	}
	decoy := filepath.Join(f.workspace, ".agent", "skills", preparedSkillDecoy)
	negative("other skill dir", func() {
		must(os.Mkdir(decoy, 0700))
		write(filepath.Join(decoy, "SKILL.md"), strings.Replace(f.originalBody, preparedSkillName, preparedSkillDecoy, 1))
	}, func() { must(os.Remove(filepath.Join(decoy, "SKILL.md"))); must(os.Remove(decoy)) })
	negative("disabled", func() { must(store.SetEnabled(preparedSkillName, false)) }, func() {
		_, err := svc.EnableReviewedWorkspaceSkill(ctx, f.workspace, f.scope.Config, preparedSkillName, f.portable)
		must(err)
	})
	changed := strings.Replace(f.originalBody, "Exact selected rule", "Exact changed rule!", 1)
	if changed == f.originalBody || len(changed) != len(f.originalBody) {
		t.Fatal("same-size drift fixture invalid")
	}
	negative("same-size content", func() { write(f.installed, changed) }, func() { write(f.installed, f.originalBody) })
	negative("executable skill", func() { must(os.Chmod(f.installed, 0700)) }, func() { must(os.Chmod(f.installed, 0600)) })
	hardlink := filepath.Join(f.home, "hardlink")
	negative("linked selected payload", func() { must(os.Link(f.installed, hardlink)) }, func() { must(os.Remove(hardlink)) })
	negative("symlink selected payload", func() { must(os.Remove(f.installed)); must(os.Symlink(f.source, f.installed)) }, func() { must(os.Remove(f.installed)); write(f.installed, f.originalBody) })
	var held *lock.Lock
	negative("held lock", func() { var err error; held, err = lock.AcquirePrivate(lockpath); must(err) }, func() { must(held.Release()) })
	savedLock := filepath.Join(f.home, "saved-lock")
	negative("missing lock", func() { must(os.Rename(lockpath, savedLock)) }, func() {
		if _, err := os.Lstat(lockpath); !os.IsNotExist(err) {
			t.Fatal("read-only check recreated missing lock", err)
		}
		must(os.Rename(savedLock, lockpath))
	})
	if read(lockpath) != lockBytes {
		t.Fatal("lock content changed")
	}

	agentPath := filepath.Join(f.workspace, ".agent")
	aliasPath := filepath.Join(f.workspace, ".Agent")
	renameTemp := filepath.Join(f.workspace, "agent-private-rename")
	renameExact := func(from, to string) { must(os.Rename(from, renameTemp)); must(os.Rename(renameTemp, to)) }
	negative("case alias", func() { renameExact(agentPath, aliasPath) }, func() { renameExact(aliasPath, agentPath) })
	beforeIndexStage := git("ls-files", "--stage")
	negative("dirty index", func() {
		write(filepath.Join(f.workspace, "answer.txt"), "different\n")
		git("add", "--", "answer.txt")
		write(filepath.Join(f.workspace, "answer.txt"), f.answer)
	}, func() { git("add", "--", "answer.txt") })
	if git("ls-files", "--stage") != beforeIndexStage || git("rev-parse", "HEAD") != head || git("rev-parse", "HEAD^{tree}") != tree || git("diff", "HEAD", "--") != "" || read(f.installed) != f.originalBody {
		t.Fatal("strict fixture did not restore Git/package semantics")
	}
	// Build independent, real historical Git objects without touching the actual index:
	// the alternate parent tracks the selected management file, the alternate
	// candidate deletes it while changing answer.txt. Its current tree is exactly
	// the same as the accepted candidate. A current-only check would miss this.
	altIndex := filepath.Join(f.home, "parent-history-index")
	objectGit := func(args ...string) string {
		t.Helper()
		switch args[0] {
		case "read-tree", "add", "write-tree", "commit-tree", "update-ref":
		default:
			t.Fatal("unexpected fixture Git object operation")
		}
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		prefix := []string{"--no-pager", "-c", "user.name=Fixture", "-c", "user.email=local@example.invalid", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "credential.helper=", "-c", "diff.autoRefreshIndex=false"}
		cmd := exec.CommandContext(c, "/usr/bin/git", append(prefix, args...)...)
		cmd.Dir = f.workspace
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "XDG_CONFIG_HOME=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_COUNT=0", "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_INDEX_FILE=" + altIndex, "LC_ALL=C"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("alternate history %s failed: %v %s", args[0], err, out)
		}
		return strings.TrimSpace(string(out))
	}
	objectGit("read-tree", parent)
	managedRel := ".agent/skills/" + preparedSkillName + "/SKILL.md"
	objectGit("add", "--force", "--", managedRel)
	badParent := objectGit("commit-tree", objectGit("write-tree"), "-m", "historical management path tracked")
	badHead := objectGit("commit-tree", tree, "-p", badParent, "-m", "candidate deletes historical management path")
	if git("show", badParent+":"+managedRel) != f.originalBody || git("rev-parse", badHead+"^{tree}") != tree || git("rev-parse", badHead+"^") != badParent {
		t.Fatal("real alternate parent proof not exact")
	}
	objectGit("update-ref", "HEAD", badHead, head)
	check(cli.ExitFailed, badHead, w.Sequence)
	objectGit("update-ref", "HEAD", head, badHead)
	if twoRoundJSON[app.TaskDeliveryCheck](t, check(0, head, w.Sequence)) != delivery {
		t.Fatal("restore original real parent receipt differs")
	}
	t.Log("strict negative actual alternate parent has tracked .agent path; exact current candidate tree unchanged, rejected")
	if !reflect.DeepEqual(f.get(t, original.ID), gate) {
		t.Fatal("delivery check changed original Task")
	}
	for id, before := range beforeJournals {
		i, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, id, true)
		must(err)
		if !reflect.DeepEqual(i.Events, before) {
			t.Fatal("delivery check changed original journal", id)
		}
	}
	if !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("delivery caused extra physical requests")
	}
	f.run(t, cli.ExitFailed, "task", "complete", string(original.ID), "--revision", num(gate.Revision), "--run", string(report.ReviewRunID))
	f.run(t, 0, "workflow", "approve", w.WorkflowID, "accept", "--seq", num(w.Sequence), "--reason", "明确核对原 Git 候选与固定程序、独审后验收")
	approved := f.get(t, original.ID)
	if approved.State != task.Active || approved.Completion != nil || approved.Workflow == nil || !approved.Workflow.Finished {
		t.Fatal("workflow gate implicitly accepted Task")
	}
	f.run(t, 0, "task", "complete", string(original.ID), "--revision", num(approved.Revision), "--run", string(report.ReviewRunID))
	completed := f.get(t, original.ID)
	if completed.State != task.Completed || completed.Completion == nil || completed.Completion.RunID != report.ReviewRunID || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("dual human gate failed")
	}
	check(cli.ExitFailed, head, completed.Workflow.Sequence)
	f.run(t, cli.ExitFailed, "task", "complete", string(original.ID), "--revision", num(completed.Revision), "--run", string(report.ReviewRunID))
	if !reflect.DeepEqual(f.get(t, original.ID), completed) || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("completed task was reaccepted or dispatched")
	}
	t.Logf("exact selected package live + Git candidate %s, projection=%s omitted=%d; original proof retained, two distinct human gates; no external model", head, delivery.Projection, delivery.Omitted)
}
