//go:build e2e && !server && (darwin || linux)

// [INPUT]: 真实明示选用手动技能及另一份独立停用安装/启用包，原三条 Run 与候选 Git。
// [OUTPUT]: 两种原生候选核对门，显式伴随材料仅当前观察及真实阴性边界。
// [POS]: 临时HOME、固定程序、环回替身；不读实际用户包、不调用真实模型或远端。
package e2e_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
	desktop "github.com/fxbin/yifold/studio/backend"
)

func TestPreparedSkillNativeManagedSkillsGitDeliveryE2E(t *testing.T) {
	f := newPreparedSkillFixture(t)
	ctx, svc := t.Context(), app.Service{}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte { t.Helper(); raw, err := os.ReadFile(path); must(err); return raw }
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
	// 保留两份均已独立审阅、真实安装、明确启用的原本机包。
	storeRoot := filepath.Dir(filepath.Dir(f.installed))
	decoyRoot := filepath.Join(storeRoot, preparedSkillDecoy)
	decoyPath := filepath.Join(decoyRoot, "SKILL.md")
	decoyRaw := string(read(decoyPath))
	decoy, err := svc.ReadReviewedWorkspaceSkill(ctx, f.workspace, preparedSkillDecoy)
	if err != nil || !decoy.Enabled || decoy.PackageFiles != 1 || decoy.PackageBytes != int64(len(decoyRaw)) || !contract.ValidEvidenceDigest(decoy.PackageDigest) || decoy.PackageDigest == f.portable || !strings.Contains(decoyRaw, "decoy-never-selected") {
		t.Fatal("actual independently installed companion missing", decoy, err)
	}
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
	// 原真实B59首派发只明确选中一个技能，另一个不会成为历史运行授权。
	before := observeNativePreparedSkillDelivery(t, f, original.ID, other.ID)
	if len(before.Runs) != 3 || len(before.Events) != 3 {
		t.Fatal("expected exactly three completed original Runs")
	}
	originalLoads := 0
	for id, events := range before.Events {
		for _, e := range events {
			if id == programRun && e.Type == domain.EventModelRequestStarted {
				t.Fatal("fixed program unexpectedly used model")
			}
			if e.Type != domain.EventOperationSucceeded {
				continue
			}
			var p struct {
				ToolName string              `json:"tool_name"`
				Result   contract.ToolResult `json:"result"`
			}
			if json.Unmarshal(e.Payload, &p) != nil || p.ToolName != "skill" {
				continue
			}
			var content contract.SkillContent
			if id != workerRun || !p.Result.OK || json.Unmarshal(p.Result.Data, &content) != nil || content.Name != preparedSkillName || content.Scope != "workspace" || content.SHA256 != review.SkillSHA256 || content.SourceDigest != review.SourceDigest {
				t.Fatal("unselected companion unexpectedly loaded", id)
			}
			d, err := skills.ReviewedManualContentDigest(content)
			must(err)
			if d != review.ContentDigest {
				t.Fatal("actual selected material mismatch")
			}
			originalLoads++
		}
	}
	if originalLoads != 1 {
		t.Fatal("exact original selected skill load omitted", originalLoads)
	}
	report := w.Verification
	viewObject, valid := report.Scope.Object("review")
	if !valid || !contract.ValidEvidenceDigest(viewObject.Version) {
		t.Fatal("original independent review observation missing")
	}
	var constructs atomic.Int32
	api := desktop.NewAPI(app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		constructs.Add(1)
		return nil, errors.New("read-only managed delivery must not construct provider")
	}}, nil, nil)
	t.Cleanup(func() {
		if err := api.Shutdown(5 * time.Second); err != nil {
			t.Error(err)
		}
	})
	native := desktop.NewService(api)
	if !native.NativeTaskDeliveryCheckAvailable(ctx) || !native.NativeTaskDeliveryManagedSkillsAvailable(ctx) {
		t.Fatal("actual native delivery capabilities unavailable")
	}
	old := desktop.NativeTaskDeliveryCheckRequest{Workspace: f.workspace, WorkspaceHash: gate.WorkspaceHash, TaskID: string(original.ID), TaskRevision: gate.Revision, WorkflowID: w.WorkflowID, Sequence: w.Sequence, Head: head}
	selection := app.TaskDeliverySelection{WorkspaceHash: old.WorkspaceHash, TaskID: original.ID, TaskRevision: old.TaskRevision, WorkflowID: old.WorkflowID, Sequence: old.Sequence, Head: old.Head}
	q := desktop.NativeTaskDeliveryManagedSkillsRequest{NativeTaskDeliveryCheckRequest: old, Companions: []app.TaskDeliveryManagedSkillCompanion{{Name: preparedSkillDecoy, PackageDigest: decoy.PackageDigest, PackageFiles: decoy.PackageFiles, PackageBytes: decoy.PackageBytes, Enabled: true}}}
	fullBefore := nativeSkillCandidateTree(t, f.workspace)
	sameEvidence := func() {
		t.Helper()
		now := observeNativePreparedSkillDelivery(t, f, original.ID, other.ID)
		// Fixture changes to current sidecar marker are explicitly separate.
		// Original Task/Run Journals and business state must never change.
		expected := before
		now.Workspace, expected.Workspace = nil, nil
		if !reflect.DeepEqual(now, expected) || constructs.Load() != 0 || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
			t.Fatal("delivery or separate companion control changed original business evidence or dispatched extra model")
		}
	}
	oldDenies := func() {
		t.Helper()
		direct, err := svc.CheckTaskDelivery(ctx, f.scope, original.ID, head, w.Sequence)
		if err == nil || !reflect.DeepEqual(direct, app.TaskDeliveryCheck{}) {
			t.Fatal("old v1 App quietly accepted multiple managed packages", direct, err)
		}
		result, err := native.CheckTaskDeliveryNative(ctx, old)
		if err == nil || !reflect.DeepEqual(result, app.TaskDeliveryCheck{}) {
			t.Fatal("old v1 Native quietly accepted multiple managed packages", result, err)
		}
	}
	oldDenies()
	sameEvidence()
	if !reflect.DeepEqual(fullBefore, nativeSkillCandidateTree(t, f.workspace)) {
		t.Fatal("old rejection changed original complete local Git/skills bytes")
	}
	// Canonical actual independent sidecar proof, not a digest supplied by the new implementation.
	setDigest := func(enabled bool) string {
		t.Helper()
		// ASCII field keys sorted by encoding/json map order (canonical JSON
		// key order); ordered package list sorted by exact real package name.
		rows := []map[string]any{
			{"name": preparedSkillName, "skill_sha256": goalMemorySHA(f.originalBody), "bytes": int64(len(f.originalBody)), "enabled": true},
			{"name": preparedSkillDecoy, "skill_sha256": goalMemorySHA(decoyRaw), "bytes": int64(len(decoyRaw)), "enabled": enabled},
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i]["name"].(string) < rows[j]["name"].(string) })
		body, err := json.Marshal(map[string]any{"selected_name": preparedSkillName, "packages": rows})
		must(err)
		return goalMemoryRefSHA(append([]byte("yifold.git.reviewed-manual-skills.v2\x00"), body...))
	}
	check := func(request desktop.NativeTaskDeliveryManagedSkillsRequest, want bool) app.TaskDeliveryCheck {
		t.Helper()
		physical := nativeSkillCandidateTree(t, f.workspace)
		result, err := native.CheckTaskDeliveryManagedSkillsNative(ctx, request)
		if !want {
			if err == nil || !reflect.DeepEqual(result, app.TaskDeliveryCheck{}) {
				t.Fatalf("wrong explicit companion or target supplied receipt: %+v %v", result, err)
			}
		} else if err != nil {
			t.Fatal("new explicit managed set actual receipt rejected", err)
		}
		if !reflect.DeepEqual(physical, nativeSkillCandidateTree(t, f.workspace)) {
			t.Fatal("read-only native check changed local physical workspace/index/objects")
		}
		return result
	}
	raw, err := json.Marshal(q)
	must(err)
	var fields map[string]json.RawMessage
	must(json.Unmarshal(raw, &fields))
	if len(fields) != 8 {
		t.Fatal("managed request must retain exact q8 ABI", string(raw))
	}
	for _, name := range []string{"workspace", "workspace_hash", "task_id", "task_revision", "workflow_id", "sequence", "head", "companions"} {
		if _, ok := fields[name]; !ok {
			t.Fatal("missing original coordinate", name)
		}
	}
	var definitions []map[string]json.RawMessage
	must(json.Unmarshal(fields["companions"], &definitions))
	if len(definitions) != 1 || len(definitions[0]) != 5 || string(definitions[0]["enabled"]) != "true" {
		t.Fatal("companion exact five-field shape differs")
	}
	for _, name := range []string{"name", "package_digest", "package_files", "package_bytes", "enabled"} {
		if _, ok := definitions[0][name]; !ok {
			t.Fatal("missing exact companion field", name)
		}
	}
	var parsed desktop.NativeTaskDeliveryManagedSkillsRequest
	must(json.Unmarshal(raw, &parsed))
	if !reflect.DeepEqual(parsed, q) {
		t.Fatal("strict q8 roundtrip differs")
	}
	good := check(parsed, true)
	direct, err := svc.CheckTaskDeliveryForManagedSkills(ctx, f.scope, selection, q.Companions)
	must(err)
	if !reflect.DeepEqual(good, direct) || good.Projection != "reviewed_manual_skills_v2" || good.ManagedSkillCount != 2 || good.ManagedSkillSetDigest != setDigest(true) || good.Omitted != 0 || good.Head != head || good.Parent != parent || good.Tree != tree || good.TaskID != original.ID || good.TaskRevision != gate.Revision || good.WorkflowID != w.WorkflowID || good.Sequence != w.Sequence || good.Observation != viewObject.Version || good.WorkerRunID != workerRun || good.ProgramRunID != programRun || good.ReviewRunID != report.ReviewRunID || good.ReviewedPlanDigest != review.ReviewedPlanDigest || !contract.ValidEvidenceDigest(good.ProgramEvidenceSHA256) || !contract.ValidEvidenceDigest(good.ReviewEvidenceSHA256) || !contract.ValidEvidenceDigest(good.VerificationDigest) {
		t.Fatal("new actual native receipt differs from original App/independent evidence", good)
	}
	sameEvidence()
	if !reflect.DeepEqual(fullBefore, nativeSkillCandidateTree(t, f.workspace)) {
		t.Fatal("successful check changed original Git/workspace")
	}
	// Actual native response carries a distinct projection, current set digest
	// and count, not an omitted tracked-file count or a skill execution grant.
	wire, err := json.Marshal(good)
	must(err)
	var receipt map[string]json.RawMessage
	must(json.Unmarshal(wire, &receipt))
	if string(receipt["projection"]) != `"reviewed_manual_skills_v2"` || string(receipt["managed_skill_count"]) != "2" || string(receipt["managed_skill_set_digest"]) != `"`+setDigest(true)+`"` || len(receipt["omitted_tracked_files"]) != 0 {
		t.Fatal("actual managed receipt wire differs")
	}
	t.Logf("old v1 rejects two physical reviewed singlefile packages; explicit v2 receipt exact %s, count=%d, digest=%s; original three Runs and candidate HEAD=%s, physical model substitutes 3+2", good.Projection, good.ManagedSkillCount, good.ManagedSkillSetDigest, head)
	clone := func() desktop.NativeTaskDeliveryManagedSkillsRequest {
		out := q
		out.Companions = append([]app.TaskDeliveryManagedSkillCompanion(nil), q.Companions...)
		return out
	}
	for _, x := range []struct {
		label  string
		mutate func(*desktop.NativeTaskDeliveryManagedSkillsRequest)
	}{
		{"undeclared companion", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) { x.Companions = nil }},
		{"duplicate companion", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) {
			x.Companions = append(x.Companions, x.Companions[0])
		}},
		{"uninstalled companion", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) {
			x.Companions[0].Name = "fixture-other-uninstalled"
		}},
		{"selected listed as companion", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) {
			x.Companions[0] = app.TaskDeliveryManagedSkillCompanion{Name: preparedSkillName, PackageDigest: f.portable, PackageFiles: 1, PackageBytes: int64(len(f.originalBody)), Enabled: true}
		}},
		{"wrong companion digest", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) {
			x.Companions[0].PackageDigest = "sha256:" + strings.Repeat("a", 64)
		}},
		{"wrong companion bytes", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) { x.Companions[0].PackageBytes++ }},
		{"wrong companion files", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) { x.Companions[0].PackageFiles = 2 }},
		{"wrong enabled state", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) { x.Companions[0].Enabled = false }},
		{"wrong sequence", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) { x.Sequence++ }},
		{"wrong revision", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) { x.TaskRevision++ }},
		{"wrong workspace hash", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) {
			x.WorkspaceHash = "sha256:" + strings.Repeat("b", 64)
		}},
		{"wrong current Task", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) {
			x.TaskID = string(other.ID)
			x.TaskRevision = other.Revision
		}},
		{"wrong Workflow", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) {
			x.WorkflowID = other.WorkflowBinding.WorkflowID
		}},
		{"historical parent", func(x *desktop.NativeTaskDeliveryManagedSkillsRequest) { x.Head = parent }},
	} {
		bad := clone()
		x.mutate(&bad)
		check(bad, false)
		t.Logf("actual managed delivery denied %s", x.label)
	}
	for _, bad := range []string{
		strings.TrimSuffix(string(raw), "}") + `,"state_dir":"/invalid"}`,
		strings.TrimSuffix(string(raw), "}") + `,"companions":[]}`,
		strings.Replace(string(raw), `"enabled":true`, `"enabled":true,"scope":"user"`, 1),
		strings.Replace(string(raw), `"enabled":true`, `"enabled":true,"enabled":true`, 1),
		strings.Replace(string(raw), `,"enabled":true`, "", 1),
		strings.Replace(string(raw), `"package_files":1`, `"package_files":1,"package_files":1`, 1),
	} {
		if bad == string(raw) || json.Unmarshal([]byte(bad), &parsed) == nil {
			t.Fatal("actual malformed native managed request accepted", bad)
		}
	}
	write := func(path, body string) { must(os.WriteFile(path, []byte(body), 0600)) }
	negative := func(label string, mutate, restore func()) {
		t.Helper()
		mutate()
		check(q, false)
		restore()
		if restored := check(q, true); !reflect.DeepEqual(restored, good) {
			t.Fatal("restored actual receipt changed", label)
		}
		sameEvidence()
		t.Logf("actual physical drift denied and original receipt restored: %s", label)
	}
	changed := strings.Replace(decoyRaw, "decoy-never-selected", "decoy-never-changed!", 1)
	if changed == decoyRaw || len(changed) != len(decoyRaw) {
		t.Fatal("same-length decoy fixture wrong")
	}
	negative("same-length companion drift", func() { write(decoyPath, changed) }, func() { write(decoyPath, decoyRaw) })
	selectedChanged := strings.Replace(f.originalBody, "Exact selected rule", "Exact changed rule!", 1)
	if selectedChanged == f.originalBody || len(selectedChanged) != len(f.originalBody) {
		t.Fatal("same-length selected fixture wrong")
	}
	negative("selected original skill drift", func() { write(f.installed, selectedChanged) }, func() { write(f.installed, f.originalBody) })
	negative("companion execute bit", func() { must(os.Chmod(decoyPath, 0700)) }, func() { must(os.Chmod(decoyPath, 0600)) })
	extra := filepath.Join(decoyRoot, "extra.txt")
	negative("companion extra resource", func() { write(extra, "fixture extra\n") }, func() { must(os.Remove(extra)) })
	extra = filepath.Join(storeRoot, "unaccounted")
	negative("undeclared third directory", func() { must(os.Mkdir(extra, 0700)) }, func() { must(os.Remove(extra)) })
	extra = filepath.Join(f.workspace, "untracked-outside")
	negative("untracked outside managed sidecar", func() { write(extra, "fixture extra\n") }, func() { must(os.Remove(extra)) })
	hardlink := filepath.Join(f.home, "hardlink-decoy")
	negative("companion linked payload", func() { must(os.Link(decoyPath, hardlink)) }, func() { must(os.Remove(hardlink)) })
	savedPath := filepath.Join(f.home, "saved-decoy")
	negative("companion symlink payload", func() { must(os.Rename(decoyPath, savedPath)); must(os.Symlink(savedPath, decoyPath)) }, func() { must(os.Remove(decoyPath)); must(os.Rename(savedPath, decoyPath)) })
	alias, temp := filepath.Join(storeRoot, strings.ToUpper(preparedSkillDecoy)), filepath.Join(storeRoot, "decoy-temp")
	rename := func(src, dst string) { must(os.Rename(src, temp)); must(os.Rename(temp, dst)) }
	negative("companion case alias", func() { rename(decoyRoot, alias) }, func() { rename(alias, decoyRoot) })
	lockPath := filepath.Join(storeRoot, ".yifold-skills.lock")
	var held *lock.Lock
	negative("held original managed lock", func() { var err error; held, err = lock.AcquirePrivate(lockPath); must(err) }, func() { must(held.Release()) })
	savedLock := filepath.Join(f.home, "saved-managed-lock")
	negative("missing original managed lock", func() { must(os.Rename(lockPath, savedLock)) }, func() {
		if _, err := os.Lstat(lockPath); !os.IsNotExist(err) {
			t.Fatal("read-only recreated lock")
		}
		must(os.Rename(savedLock, lockPath))
	})
	marker := filepath.Join(decoyRoot, ".yifold-disabled")
	negative("nonempty companion marker", func() { write(marker, "invalid") }, func() { must(os.Remove(marker)) })
	// Real index staging drift then exact semantic restoration.
	stageBefore := git("ls-files", "--stage")
	indexPath := filepath.Join(f.workspace, ".git", "index")
	originalIndex := read(indexPath)
	negative("managed companion actually tracked by staged Git index", func() {
		git("add", "--force", "--", filepath.Join(".agent", "skills", preparedSkillDecoy, "SKILL.md"))
		if !strings.Contains(git("ls-files"), preparedSkillDecoy+"/SKILL.md") {
			t.Fatal("real Git index staging fixture missing")
		}
	}, func() {
		// Restore the original raw index of this disposable repository only.
		must(os.WriteFile(indexPath, originalIndex, 0600))
	})
	if !reflect.DeepEqual(read(indexPath), originalIndex) || git("ls-files", "--stage") != stageBefore {
		t.Fatal("fixture failed restoring original raw index")
	}
	negative("dirty Git index", func() {
		write(filepath.Join(f.workspace, "answer.txt"), "changed\n")
		git("add", "--", "answer.txt")
		write(filepath.Join(f.workspace, "answer.txt"), f.answer)
	}, func() { git("add", "--", "answer.txt") })
	if git("ls-files", "--stage") != stageBefore || git("rev-parse", "HEAD") != head || git("rev-parse", "HEAD^{tree}") != tree || git("diff", "HEAD", "--") != "" {
		t.Fatal("actual fixture failed to restore Git")
	}
	// Separately confirmed B69 withdrawal only alters the companion's current state.
	beforeWithdrawal := nativeSkillCandidateTree(t, f.workspace)
	disabled, err := native.DisableWorkspaceSkillCandidateNative(ctx, desktop.NativeWorkspaceSkillCandidateDisableRequest{Workspace: f.workspace, WorkspaceHash: gate.WorkspaceHash, Name: preparedSkillDecoy, PackageDigest: decoy.PackageDigest, PackageFiles: 1, PackageBytes: decoy.PackageBytes, AllowDisable: true})
	if err != nil || disabled.Status != "disabled" || disabled.PackageDigest != decoy.PackageDigest || disabled.Name != preparedSkillDecoy {
		t.Fatal("actual independent original companion disable failed", disabled, err)
	}
	cold, err := native.ReadWorkspaceSkillCandidateInstallNative(ctx, desktop.NativeWorkspaceSkillCandidateInstallReadRequest{Workspace: f.workspace, WorkspaceHash: gate.WorkspaceHash, Name: preparedSkillDecoy, PackageDigest: decoy.PackageDigest})
	if err != nil || cold.Status != "present" || cold.Enabled == nil || *cold.Enabled || cold.PackageDigest != decoy.PackageDigest {
		t.Fatal("actual cold exact companion disabled missing", cold, err)
	}
	info, err := os.Lstat(marker)
	must(err)
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || len(read(marker)) != 0 {
		t.Fatal("actual companion marker invalid")
	}
	afterWithdrawal := nativeSkillCandidateTree(t, f.workspace)
	if len(afterWithdrawal) != len(beforeWithdrawal)+1 {
		t.Fatal("independent companion control changed more than marker")
	}
	delete(afterWithdrawal, filepath.Join(".agent", "skills", preparedSkillDecoy, ".yifold-disabled"))
	if !reflect.DeepEqual(afterWithdrawal, beforeWithdrawal) {
		t.Fatal("independent companion withdrawal changed selected/Git/payload")
	}
	check(q, false) // stale previously explicitly reviewed enabled=true
	q.Companions[0].Enabled = false
	disabledProof := check(q, true)
	expected := good
	expected.ManagedSkillSetDigest = setDigest(false)
	if expected.ManagedSkillSetDigest == good.ManagedSkillSetDigest || !reflect.DeepEqual(disabledProof, expected) {
		t.Fatal("current disabled companion proof must change only exact current set digest", disabledProof)
	}
	direct, err = svc.CheckTaskDeliveryForManagedSkills(ctx, f.scope, selection, q.Companions)
	must(err)
	if !reflect.DeepEqual(direct, disabledProof) {
		t.Fatal("actual App/Native disabled companion proof differs")
	}
	oldDenies()
	sameEvidence()
	if git("ls-files", "--stage") != stageBefore || git("rev-parse", "HEAD") != head || string(read(f.installed)) != f.originalBody || string(read(decoyPath)) != decoyRaw || !reflect.DeepEqual(f.get(t, original.ID), gate) || gate.Completion != nil {
		t.Fatal("native check changed Task or exact candidate")
	}
	t.Logf("actual independent companion withdrawal, no old runtime authorization changed; stale enabled=true denies, current false exact digest %s, Task remains waiting_human, no additional model or Run", disabledProof.ManagedSkillSetDigest)
}
