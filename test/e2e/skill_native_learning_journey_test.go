//go:build e2e && !server && (darwin || linux)

// [INPUT]: 一个独立真实Git工作区、未知本机CLI、两个正式普通Task及明确原生采用。
// [OUTPUT]: 探索→正式候选验收→只读审阅/禁用安装/独立启用→新Task实际选用→真实本地交付。
// [POS]: 确定性环回替身，真实CLI/程序/Git/审批，不是模型自主学习质量或真实项目收益。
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
	"github.com/fxbin/yifold/internal/runtime/tools"
	desktop "github.com/fxbin/yifold/studio/backend"
)

// Fixed before discovery. Reads only the Worker-created one-line mode file,
// never sources/evals it or derives the argument independently from CLI/help.
// The actual separate Program tests a new C input and invalid input.
func nativeLearningReuseVerifier() string {
	return `#!/bin/sh
set -eu
export LC_ALL=C
PATH=/usr/bin:/bin
export PATH
fail() { printf '%s\n' 'reuse plan verification failed' >&2; exit 23; }
[ -f canonical-mode.txt ] && [ ! -L canonical-mode.txt ] || fail
mode="$(/usr/bin/awk '/^MODE=/{n++; value=substr($0,6)}END{if(n!=1)exit 1;print value}' canonical-mode.txt)" || fail
printf '%s\n' "$mode" | /usr/bin/grep -Eq '^--canonical-[a-f0-9]{12}$' || fail
printf 'MODE=%s\n' "$mode" | /usr/bin/cmp -s canonical-mode.txt - || fail
actual_c="$(set +e; ./fixture-cli "$mode" c.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
expected_c="$(printf 'cactus-c\nriver-c\n\0340')"
[ "$actual_c" = "$expected_c" ] || fail
bad="$(set +e; ./fixture-cli "$mode" invalid.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$bad" = "$(printf '\0345')" ] || fail
printf 'REUSE_MODE=%s\nC_OUTPUT=cactus-c|river-c\nINVALID_EXIT=5\n' "$mode"
`
}

func prepareNativeLearningReuse(t *testing.T, f taskCLI) (app.TaskView, app.PreparedTaskFirstStartOptions) {
	t.Helper()
	num := func(v uint64) string { return strconv.FormatUint(v, 10) }
	created := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", nativeLearningReuseGoal, "--accept", nativeLearningReuseStatement, "--criterion-id", nativeLearningReuseCriterion, "--check", nativeLearningReuseCriterion))
	id := string(created.ID)
	plan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "5"))
	if plan.TaskID != created.ID || plan.TaskRevision != created.Revision || len(plan.Definition.Nodes) != 4 || plan.Definition.MaxModelRequests != 5 {
		t.Fatal("new independent target ordinary plan missing")
	}
	saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", id, "--task-revision", num(created.Revision), "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "5"))
	anchor := []string{id, "--task-revision", num(created.Revision), "--definition-revision", num(saved.Revision), "--plan-digest", plan.Digest}
	admission := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, f.run(t, 0, append([]string{"task", "plan-admission"}, anchor...)...))
	if admission.MaxModelRequests != 5 || !contract.ValidEvidenceDigest(admission.ConfigFingerprint) {
		t.Fatal("new independent target admission not bound")
	}
	f.run(t, 0, append(append([]string{"task", "prepare-reviewed-plan"}, anchor...), "--config-fingerprint", admission.ConfigFingerprint)...)
	prepared := f.get(t, created.ID)
	if prepared.State != task.Active || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.Workflow != nil || prepared.Completion != nil {
		t.Fatal("new ordinary task not prepared without dispatch")
	}
	return prepared, app.PreparedTaskFirstStartOptions{Revision: prepared.Revision, WorkflowID: app.WorkflowID(prepared.WorkflowBinding.WorkflowID), DefinitionRevision: saved.Revision}
}

func TestNativeReviewedSkillLearningJourneyE2E(t *testing.T) {
	ctx := t.Context()
	svc := app.Service{}
	for k, v := range map[string]string{"GOENV": "off", "GOPROXY": "off", "GOSUMDB": "off", "GOTOOLCHAIN": "local", "GONOPROXY": "none", "GOPRIVATE": "", "GOWORK": "off"} {
		t.Setenv(k, v)
	}
	binary := buildYiFoldBinary(t)
	temp := func() string {
		t.Helper()
		p, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	home, workspace, exploreState := temp(), temp(), temp()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_MAX_TURNS": "", "AGENT_MAX_TOOL_CALLS": "", "AGENT_MAX_INPUT_TOKENS": "", "AGENT_MAX_OUTPUT_TOKENS": "", "AGENT_MAX_WALL_TIME": "", "AGENT_MAX_COST_USD": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "NO_PROXY": "127.0.0.1,localhost", "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
		t.Setenv(k, v)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string { t.Helper(); raw, err := os.ReadFile(path); must(err); return string(raw) }
	absent := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("unexpected automatic publication or write", filepath.Base(path), err)
		}
	}
	num := func(v uint64) string { return strconv.FormatUint(v, 10) }
	absent(filepath.Join(home, ".yifold"))
	state := app.DefaultStateDir()
	rel, err := filepath.Rel(home, state)
	if err != nil || !filepath.IsAbs(state) || !filepath.IsLocal(rel) || rel == "." {
		t.Fatal("native shared default state escaped isolated HOME")
	}
	must(os.MkdirAll(state, 0700))
	local := createFormalLearningWorkspace(t, workspace)
	git := func(args ...string) string { t.Helper(); return formalLearningGit(t, workspace, args...) }
	// Introduce the fixed follow-up verifier in the fixture baseline *before* exploration
	// and author; it is never changed by either formal task or model.
	must(os.WriteFile(filepath.Join(workspace, "verify-reuse-plan"), []byte(nativeLearningReuseVerifier()), 0700))
	git("add", "--", "verify-reuse-plan")
	git("commit", "-qm", "freeze independent follow-up verifier")
	baselineHead := git("rev-parse", "HEAD")
	if git("rev-parse", "HEAD^") != local.Parent || git("status", "--porcelain") != "" {
		t.Fatal("initial Git fixture not clean")
	}
	oldP := &formalLearningProvider{t: t, counts: map[string]int{}, phase: "explore"}
	reuseP := &nativeLearningReuseProvider{t: t, calls: map[string]int{}}
	var routeReuse atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if routeReuse.Load() {
			reuseP.serve(w, r)
		} else {
			oldP.serve(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	cfgPath, err := config.UserConfigPath()
	must(err)
	if cfgPath != filepath.Join(home, ".yifold", "config.yaml") {
		t.Fatal("actual isolated default config drift")
	}
	makeCfg := func(criterion, program string) config.Config {
		t.Helper()
		body := baseSignalConfig(srv.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: " + criterion + "\n      argv: [./" + program + "]\n      cwd: .\n"
		must(os.MkdirAll(filepath.Dir(cfgPath), 0700))
		must(os.WriteFile(cfgPath, []byte(body), 0600))
		if config.ResolveDefaultPath(workspace) != cfgPath {
			t.Fatal("native and CLI default user config differ")
		}
		cfg, err := config.Load(cfgPath, config.Overrides{})
		must(err)
		if cfg.Provider.BaseURL != srv.URL || cfg.Provider.Model != "signal-model" || cfg.Provider.APIKeyEnv != "YIFOLD_E2E_SIGNAL_KEY" || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "ask" || cfg.Skills == nil || !cfg.Skills.Enabled {
			t.Fatal("strict original model/permission boundary drift")
		}
		return cfg
	}
	authorCfg := makeCfg(formalLearningCriterionID, "verify-candidate")
	f := taskCLI{binary, workspace, state, cfgPath}
	exploreCfg := authorCfg
	exploreCfg.Verification.Commands = nil
	exploreCfg.Verification.AutoAfterPatch = false
	// Actual old unknown external CLI -> help -> A, under 3 original approvals.
	exploration := runFormalExploration(t, svc, workspace, exploreState, exploreCfg, oldP)
	if exploration.Mode != local.Mode || git("rev-parse", "HEAD") != baselineHead || git("status", "--porcelain") != "" {
		t.Fatal("exploration unexpectedly modified original Git")
	}
	candidatePath := filepath.Join(workspace, learnSkillRelative)
	absent(candidatePath)
	absent(filepath.Join(workspace, ".agent"))
	authorGoal := "根据操作者明确核对的前置探测原运行 " + string(exploration.RunID) + " 的实际成功事实，制作独立非注册候选 SKILL.md；不要安装或启动。\nMODE=" + exploration.Mode + "\n帮助真实结果引用 " + exploration.HelpRef.SHA256 + "；A真实正确输出结果引用 " + exploration.SuccessRef.SHA256 + "；原结果已核对，候选仍必须通过独立新样本和错误检查。"
	oldP.mu.Lock()
	oldP.phase, oldP.authorGoal = "formal", authorGoal
	oldP.mu.Unlock()
	// Reused true B58 formal source: Worker patch, fixed real B+invalid, independent
	// review, actual Git candidate, separate workflow and Task accept.
	author := acceptFormalLearningCandidate(t, f, baselineHead, authorGoal, oldP.draft)
	authorCalls, mode, reviewTarget, _ := oldP.stats()
	if !reflect.DeepEqual(authorCalls, map[string]int{"explore": 4, "worker": 2, "review": 2}) || mode != exploration.Mode || author.State != task.Completed || author.Completion == nil || author.Workflow == nil || author.Workflow.Verification == nil || string(author.Workflow.Verification.WorkerRunID) != reviewTarget {
		t.Fatal("actual formally accepted source chain differs")
	}
	body := read(candidatePath)
	authorHead, authorTree, indexPath := git("rev-parse", "HEAD"), git("rev-parse", "HEAD^{tree}"), filepath.Join(workspace, ".git", "index")
	authorIndex := read(indexPath)
	if body != oldP.draft() || body != learnedDraft(exploration.Mode) || git("show", "HEAD:"+learnSkillRelative) != body || git("rev-parse", "HEAD^") != baselineHead || git("status", "--porcelain") != "" {
		t.Fatal("actual accepted Git skill source mismatch")
	}
	authorScope := app.TaskScope{Workspace: workspace, StateDir: state, Config: authorCfg}
	authorReport := author.Workflow.Verification
	authorEvents := map[domain.RunID][]domain.Event{}
	for _, id := range []domain.RunID{authorReport.WorkerRunID, authorReport.ProgramRunID, authorReport.ReviewRunID} {
		record, err := svc.Inspect(ctx, workspace, state, authorCfg, id, true)
		must(err)
		if len(record.Events) == 0 || record.Projection.State != domain.RunCompleted || id == exploration.RunID {
			t.Fatal("original source Run journal missing")
		}
		authorEvents[id] = record.Events
	}
	// User makes a separate explicit native review, disabled install, cold
	// disabled observation, enable, and cold active observation; no model.
	api := desktop.NewAPI(app.Service{}, nil, nil)
	t.Cleanup(func() {
		if err := api.Shutdown(5 * time.Second); err != nil {
			t.Error(err)
		}
	})
	native := desktop.NewService(api)
	if !native.NativeWorkspaceSkillCandidateReviewAvailable(ctx) || !native.NativeWorkspaceSkillCandidateInstallAvailable(ctx) || !native.NativeWorkspaceSkillCandidateEnableAvailable(ctx) || !native.NativePreparedTaskSkillStartAvailable(ctx) || !native.NativeTaskDeliveryCheckAvailable(ctx) {
		t.Fatal("actual integrated native capabilities unavailable")
	}
	previewQ := desktop.NativeWorkspaceSkillCandidateReviewRequest{Workspace: workspace, Name: learnSkillName}
	packageReview, err := native.ReviewWorkspaceSkillCandidateNative(ctx, previewQ)
	must(err)
	bodySHA := goalMemoryRefSHA([]byte(body))
	resource := []map[string]any{{"path": "SKILL.md", "bytes": len(body), "sha256": bodySHA, "executable": false}}
	canonical, err := json.Marshal(map[string]any{"name": learnSkillName, "resources": resource})
	must(err)
	portable := goalMemoryRefSHA(append([]byte("yifold.skill.reviewed-package.v1\x00"), canonical...))
	if !packageReview.ReviewOnly || packageReview.WorkspaceHash != goalMemoryRefSHA([]byte(workspace)) || packageReview.Name != learnSkillName || packageReview.PackageFiles != 1 || packageReview.PackageBytes != int64(len(body)) || packageReview.PackageDigest != portable {
		t.Fatal("native B63 actual source differs from accepted Git byte identity")
	}
	// B68 source evidence is independently cold-read from the already accepted
	// author Task, not asserted by a fresh candidate review or by a model.
	if !native.NativeWorkspaceSkillCandidateSourceReviewAvailable(ctx) {
		t.Fatal("native source proof capability unavailable")
	}
	proofQ := desktop.NativeWorkspaceSkillCandidateSourceReviewRequest{
		Workspace: workspace, WorkspaceHash: packageReview.WorkspaceHash, Name: learnSkillName, PackageDigest: portable, PackageFiles: 1, PackageBytes: int64(len(body)),
		SourceTaskID: string(author.ID), SourceTaskRevision: author.Revision, SourceCriterionID: formalLearningCriterionID,
	}
	source, _, err := svc.ReadAcceptedTaskCriterion(ctx, authorScope, author.ID, author.Revision, formalLearningCriterionID)
	must(err)
	var patchEvent, reviewRead domain.Event
	patchCount, readCount := 0, 0
	for _, id := range []domain.RunID{authorReport.WorkerRunID, authorReport.ReviewRunID} {
		for _, event := range authorEvents[id] {
			if event.Type != domain.EventOperationSucceeded {
				continue
			}
			var payload struct {
				ToolName string              `json:"tool_name"`
				Result   contract.ToolResult `json:"result"`
			}
			if json.Unmarshal(event.Payload, &payload) != nil || !payload.Result.OK || payload.Result.Truncated {
				continue
			}
			if id == authorReport.WorkerRunID && payload.ToolName == "apply_patch" {
				var result struct {
					Path       string `json:"path"`
					BeforeHash string `json:"before_hash"`
					AfterHash  string `json:"after_hash"`
				}
				if json.Unmarshal(payload.Result.Data, &result) != nil || result.Path != learnSkillRelative || result.BeforeHash != "absent" || result.AfterHash != bodySHA || payload.Result.SHA256 != bodySHA {
					t.Fatal("actual author patch proof not bound to accepted raw source")
				}
				patchEvent = event
				patchCount++
			}
			if id == authorReport.ReviewRunID && payload.ToolName == "read_file" {
				var result struct {
					Path, Content string
					TotalBytes    int64 `json:"total_bytes"`
					Offset, Limit int64
				}
				if json.Unmarshal(payload.Result.Data, &result) != nil || result.Path != learnSkillRelative || result.Content != body || result.TotalBytes != int64(len(body)) || result.Offset != 0 || result.Limit < result.TotalBytes || payload.Result.Bytes != int64(len(body)) || payload.Result.SHA256 != bodySHA {
					t.Fatal("actual independent source read proof not full accepted bytes")
				}
				reviewRead = event
				readCount++
			}
		}
	}
	programDigest := ""
	for _, entry := range authorReport.Coverage.Entries {
		if entry.ObjectID == "program" && entry.Status == contract.CoverageCompleted && entry.EvidenceRef != nil {
			programDigest = entry.EvidenceRef.SHA256
		}
	}
	if patchCount != 1 || readCount != 1 || patchEvent.EventHash == "" || reviewRead.EventHash == "" || !contract.ValidEvidenceDigest(programDigest) {
		t.Fatal("original worker/read/program evidence not unique")
	}
	// Full physical business tree samples of this isolated state exclude only
	// transient SQLite shared-memory / WAL caches; original event chains are
	// independently cold-compared again at end of the full journey.
	proofTree := func(root string, stateRoot bool) map[string]nativeSkillCandidateObservedFile {
		t.Helper()
		tree := nativeSkillCandidateTree(t, root)
		if stateRoot {
			for path := range tree {
				if strings.HasSuffix(path, "-shm") || strings.HasSuffix(path, "-wal") {
					delete(tree, path)
				}
			}
		}
		return tree
	}
	proofCall := func(request desktop.NativeWorkspaceSkillCandidateSourceReviewRequest, want bool) app.WorkspaceSkillCandidateSourceReview {
		t.Helper()
		workspaceBefore, homeBefore, stateBefore := proofTree(workspace, false), proofTree(home, true), proofTree(state, true)
		observed, err := native.ReviewWorkspaceSkillCandidateSourceNative(ctx, request)
		if want {
			if err != nil || !observed.ReviewOnly || observed.WorkspaceHash != request.WorkspaceHash || observed.Name != request.Name || observed.PackageDigest != request.PackageDigest || observed.PackageFiles != 1 || observed.PackageBytes != int64(len(body)) || observed.Source != source || observed.WorkerRunID != authorReport.WorkerRunID || observed.ProgramRunID != authorReport.ProgramRunID || observed.ProgramEvidenceSHA256 != programDigest || observed.SkillSHA256 != bodySHA || observed.WorkerPatchSequence != patchEvent.Seq || observed.WorkerPatchEventHash != patchEvent.EventHash || observed.ReviewReadSequence != reviewRead.Seq || observed.ReviewReadEventHash != reviewRead.EventHash || !reflect.DeepEqual(observed.CheckIDs, []string{formalLearningCriterionID}) {
				t.Fatalf("actual native B68 source proof not anchored to original accepted author: %v %+v", err, observed)
			}
			raw, err := json.Marshal(observed)
			must(err)
			if strings.Contains(string(raw), workspace) || strings.Contains(string(raw), home) || strings.Contains(string(raw), exploration.Mode) || strings.Contains(string(raw), "e2e-task-fixture") {
				t.Fatal("source proof leaked candidate body or local/private data")
			}
		} else if err == nil || !reflect.DeepEqual(observed, app.WorkspaceSkillCandidateSourceReview{}) {
			t.Fatalf("invalid source/candidate proof presented evidence: %v %+v", err, observed)
		}
		if !reflect.DeepEqual(workspaceBefore, proofTree(workspace, false)) || !reflect.DeepEqual(homeBefore, proofTree(home, true)) || !reflect.DeepEqual(stateBefore, proofTree(state, true)) {
			t.Fatal("native B68 proof mutated candidate, Git, config or state")
		}
		absent(filepath.Join(workspace, ".agent"))
		if unchanged, _, _, _ := oldP.stats(); !reflect.DeepEqual(unchanged, authorCalls) {
			t.Fatal("source proof unexpectedly called model")
		}
		return observed
	}
	proof := proofCall(proofQ, true)
	exactAppProof, err := svc.ReviewWorkspaceSkillCandidateSource(ctx, authorScope, app.WorkspaceSkillCandidateSourceQuery{
		WorkspaceSkillCandidateInstallSelection: app.WorkspaceSkillCandidateInstallSelection{WorkspaceHash: proofQ.WorkspaceHash, Name: proofQ.Name, PackageDigest: proofQ.PackageDigest, PackageFiles: proofQ.PackageFiles, PackageBytes: proofQ.PackageBytes},
		SourceTaskID:                            author.ID, SourceTaskRevision: author.Revision, SourceCriterionID: formalLearningCriterionID,
	})
	if err != nil || !reflect.DeepEqual(exactAppProof, proof) {
		t.Fatal("actual native B68 source proof differs from authoritative App", err)
	}
	for _, mutate := range []func(*desktop.NativeWorkspaceSkillCandidateSourceReviewRequest){
		func(q *desktop.NativeWorkspaceSkillCandidateSourceReviewRequest) {
			q.SourceTaskID = domain.NewID("task")
		},
		func(q *desktop.NativeWorkspaceSkillCandidateSourceReviewRequest) { q.SourceTaskRevision-- },
		func(q *desktop.NativeWorkspaceSkillCandidateSourceReviewRequest) {
			q.SourceCriterionID = "not-passed-criterion"
		},
		func(q *desktop.NativeWorkspaceSkillCandidateSourceReviewRequest) {
			q.WorkspaceHash = "sha256:" + strings.Repeat("a", 64)
		},
		func(q *desktop.NativeWorkspaceSkillCandidateSourceReviewRequest) {
			q.PackageDigest = "sha256:" + strings.Repeat("b", 64)
		},
		func(q *desktop.NativeWorkspaceSkillCandidateSourceReviewRequest) { q.PackageBytes++ },
	} {
		bad := proofQ
		mutate(&bad)
		proofCall(bad, false)
	}
	// A new B63 metadata review is deliberately valid after each real material
	// change; attaching its fresh digest to the old A source must still reject.
	freshProofReject := func(label string, files int, bytes int64) {
		t.Helper()
		fresh, err := native.ReviewWorkspaceSkillCandidateNative(ctx, previewQ)
		must(err)
		if !fresh.ReviewOnly || fresh.PackageDigest == portable || fresh.PackageFiles != files || fresh.PackageBytes != bytes {
			t.Fatalf("%s current candidate did not produce a distinct valid review", label)
		}
		bad := proofQ
		bad.PackageDigest = fresh.PackageDigest
		bad.PackageFiles = fresh.PackageFiles
		bad.PackageBytes = fresh.PackageBytes
		proofCall(bad, false)
		t.Logf("B68 original source proof rejected current fresh B63 review: %s", label)
	}
	changed := strings.Replace(body, "Canonical lines", "Canonical lanes", 1)
	if changed == body || len(changed) != len(body) {
		t.Fatal("same-length source drift fixture invalid")
	}
	must(os.WriteFile(candidatePath, []byte(changed), 0600))
	freshProofReject("same-length current body drift", 1, int64(len(body)))
	must(os.WriteFile(candidatePath, []byte(body), 0600))
	must(os.Chmod(candidatePath, 0700))
	freshProofReject("current executable bit changed", 1, int64(len(body)))
	must(os.Chmod(candidatePath, 0600))
	extraResource := filepath.Join(filepath.Dir(candidatePath), "extra.txt")
	must(os.WriteFile(extraResource, []byte("fixture extra resource"), 0600))
	freshProofReject("current additional package resource", 2, int64(len(body)+len("fixture extra resource")))
	must(os.Remove(extraResource))
	// Current coding settings can legitimately change. The current candidate
	// remains reviewable; historical evidence stays bound to the old frozen
	// original workflow and its actual program/review, not today's verifier.
	driftCfg := makeCfg(nativeLearningReuseCriterion, "verify-reuse-plan")
	if driftCfg.Fingerprint() == authorCfg.Fingerprint() {
		t.Fatal("current config drift fixture did not actually change")
	}
	currentReview, err := native.ReviewWorkspaceSkillCandidateNative(ctx, previewQ)
	must(err)
	if currentReview != packageReview {
		t.Fatal("current valid coding config unexpectedly changed exact B63 package identity")
	}
	if got := proofCall(proofQ, true); !reflect.DeepEqual(got, proof) {
		t.Fatal("current config drift changed historical accepted source proof")
	}
	restoredCfg := makeCfg(formalLearningCriterionID, "verify-candidate")
	if restoredCfg.Fingerprint() != authorCfg.Fingerprint() || !reflect.DeepEqual(proofCall(proofQ, true), proof) || git("diff", "HEAD", "--") != "" || read(indexPath) != authorIndex {
		t.Fatal("restored original source proof or Git evidence drift")
	}
	t.Logf("actual B68 accepted author source proof: task=%s rev=%d criterion=%s worker event=%d/%s review read=%d/%s, ProgramEvidence=%s; 6 wrong source/selection coordinates and 3 independently freshly reviewed content/mode/resource changes refused, current valid configuration drift preserved original proof; no additional publication/model", author.ID, author.Revision, formalLearningCriterionID, patchEvent.Seq, patchEvent.EventHash, reviewRead.Seq, reviewRead.EventHash, programDigest)

	targetRoot := filepath.Join(workspace, ".agent", "skills")
	installed := filepath.Join(targetRoot, learnSkillName, "SKILL.md")
	marker := filepath.Join(filepath.Dir(installed), ".yifold-disabled")
	absent(filepath.Join(workspace, ".agent"))
	installQ := desktop.NativeWorkspaceSkillCandidateInstallRequest{Workspace: workspace, WorkspaceHash: packageReview.WorkspaceHash, Name: learnSkillName, PackageDigest: portable, PackageFiles: 1, PackageBytes: int64(len(body)), AllowInstallDisabled: true}
	installAck, err := native.InstallWorkspaceSkillCandidateDisabledNative(ctx, installQ)
	if err != nil || installAck.Status != "installed_disabled" || installAck.PackageDigest != portable || installAck.Name != learnSkillName || installAck.WorkspaceHash != packageReview.WorkspaceHash || installAck.PackageFiles != 1 || installAck.PackageBytes != int64(len(body)) || read(installed) != body || read(marker) != "" {
		t.Fatal("actual native B64 exact disabled publication differs", err)
	}
	coldQ := desktop.NativeWorkspaceSkillCandidateInstallReadRequest{Workspace: workspace, WorkspaceHash: packageReview.WorkspaceHash, Name: learnSkillName, PackageDigest: portable}
	cold := func(want bool) {
		t.Helper()
		v, err := native.ReadWorkspaceSkillCandidateInstallNative(ctx, coldQ)
		if err != nil || v.Status != "present" || v.Name != learnSkillName || v.WorkspaceHash != packageReview.WorkspaceHash || v.PackageDigest != portable || v.PackageFiles != 1 || v.PackageBytes != int64(len(body)) || v.Enabled == nil || *v.Enabled != want {
			t.Fatal("actual native original package cold state mismatch", v, err)
		}
	}
	cold(false)
	installedIdentity, err := os.Lstat(installed)
	must(err)
	enableQ := desktop.NativeWorkspaceSkillCandidateEnableRequest{Workspace: workspace, WorkspaceHash: packageReview.WorkspaceHash, Name: learnSkillName, PackageDigest: portable, PackageFiles: 1, PackageBytes: int64(len(body)), AllowEnable: true}
	enableAck, err := native.EnableWorkspaceSkillCandidateNative(ctx, enableQ)
	if err != nil || enableAck.Status != "enabled" || enableAck.PackageDigest != portable || enableAck.Name != learnSkillName || enableAck.WorkspaceHash != packageReview.WorkspaceHash || enableAck.PackageFiles != 1 || enableAck.PackageBytes != int64(len(body)) {
		t.Fatal("actual B65 separate enable differs", err)
	}
	cold(true)
	absent(marker)
	current, err := os.Lstat(installed)
	must(err)
	if !os.SameFile(installedIdentity, current) || read(installed) != body || git("rev-parse", "HEAD") != authorHead || git("rev-parse", "HEAD^{tree}") != authorTree || read(indexPath) != authorIndex || git("diff", "HEAD", "--") != "" {
		t.Fatal("native adoption rewrote original code/Git or package bytes")
	}
	if entries, err := os.ReadDir(targetRoot); err != nil || len(entries) != 2 || entries[0].Name() != ".yifold-skills.lock" || entries[1].Name() != learnSkillName {
		t.Fatal("selected single management root layout differs", err)
	}
	if unchanged, _, _, _ := oldP.stats(); !reflect.DeepEqual(unchanged, authorCalls) {
		t.Fatal("native adoption invoked model")
	}
	absent(filepath.Join(workspace, nativeLearningReuseFile))
	// Explicitly prepare a new independent target Task with a new fixed verifier
	// configuration. Original author remains bound to its frozen old config.
	targetCfg := makeCfg(nativeLearningReuseCriterion, "verify-reuse-plan")
	targetScope := app.TaskScope{Workspace: workspace, StateDir: state, Config: targetCfg}
	currentTask, opts := prepareNativeLearningReuse(t, f)
	if currentTask.ID == author.ID || currentTask.WorkspaceHash != author.WorkspaceHash {
		t.Fatal("expected new independent task in same workspace")
	}
	// The target provider receives only mode as an independent comparison oracle.
	// It derives the actual patch from the successfully loaded content, never from it.
	reuseP.mu.Lock()
	reuseP.expectedMode, reuseP.approvedSHA = exploration.Mode, bodySHA
	reuseP.mu.Unlock()
	routeReuse.Store(true)
	startQ := desktop.NativePreparedTaskSkillStartRequest{Workspace: workspace, WorkspaceHash: currentTask.WorkspaceHash, TaskID: string(currentTask.ID), PreparedRevision: opts.Revision, WorkflowID: string(opts.WorkflowID), DefinitionRevision: opts.DefinitionRevision, Name: learnSkillName}
	startPreview, err := native.PreviewPreparedTaskSkillStartNative(ctx, startQ)
	must(err)
	exactPreview, err := svc.ReviewPreparedTaskSkillStart(ctx, targetScope, currentTask.ID, opts, learnSkillName, portable)
	must(err)
	if startPreview != exactPreview || startPreview.PackageDigest != portable || startPreview.SkillSHA256 != bodySHA || !startPreview.ReviewOnly || startPreview.MaxModelRequests != 5 || startPreview.ConfigFingerprint != currentTask.WorkflowBinding.ConfigFingerprint || startPreview.ProviderOrigin != targetCfg.Provider.BaseURL || startPreview.ProviderModel != "signal-model" || startPreview.MaxInputTokens <= 0 || startPreview.MaxOutputTokens <= 0 || startPreview.MaxWallTime == "" || !reflect.DeepEqual(f.get(t, currentTask.ID), currentTask) {
		t.Fatal("actual B62 exact selected current prepared task preview differs")
	}
	if counts, _, _, _, _, _ := reuseP.stats(); len(counts) != 0 {
		t.Fatal("native selected-skill start preview dispatched model")
	}
	confirm := desktop.NativePreparedTaskSkillStartConfirmRequest{NativePreparedTaskSkillStartRequest: startQ, PackageDigest: portable, SkillSHA256: startPreview.SkillSHA256, ContentDigest: startPreview.ContentDigest, SourceDigest: startPreview.SourceDigest, ReviewDigest: startPreview.ReviewDigest, AllowSkillSend: true, AllowModelSend: true}
	startAck, err := native.ConfirmPreparedTaskSkillStartNative(ctx, confirm)
	if err != nil || startAck.Status != "returned" || startAck.ErrorCode != "waiting_approval" || !nativePreparedSkillStartAckMatches(startAck, confirm) {
		t.Fatal("actual B62 selected original patch Ask receipt differs", startAck, err)
	}
	pending := f.get(t, currentTask.ID)
	if pending.Workflow == nil || pending.Workflow.PendingApproval == nil || pending.Workflow.ResumeIndex != 0 || pending.Completion != nil {
		t.Fatal("new actual original patch Ask missing")
	}
	workerID, patchID := pending.Workflow.PendingApproval.RunID, pending.Workflow.PendingApproval.OperationID
	if pending.Workflow.Steps[0].RunID != workerID || len(pending.Workflow.Steps[0].Attempts) != 1 || workerID == exploration.RunID {
		t.Fatal("new actual selected worker identity differs")
	}
	if _, exists := authorEvents[workerID]; exists {
		t.Fatal("new target reused author Run")
	}
	checkPreparedSkillIntent(t, &preparedSkillFixture{taskCLI: f}, pending, startPreview)
	absent(filepath.Join(workspace, nativeLearningReuseFile))
	beforeWorker, err := svc.Inspect(ctx, workspace, state, targetCfg, workerID, true)
	must(err)
	counts, derived, loaded, _, _, _ := reuseP.stats()
	if !reflect.DeepEqual(counts, map[string]int{"worker": 2}) || derived != "MODE="+exploration.Mode+"\n" || loaded == nil || loaded.SHA256 != bodySHA || loaded.Scope != "workspace" {
		t.Fatal("actual second Task did not derive from newly loaded accepted skill")
	}
	loads, proposals := 0, 0
	for _, e := range beforeWorker.Events {
		if e.OperationID != nil && *e.OperationID == patchID {
			if e.Type == domain.EventOperationStarted || e.Type == domain.EventOperationSucceeded {
				t.Fatal("native first launch wrote patch before original explicit approval")
			}
			if e.Type == domain.EventToolCallProposed {
				var payload struct {
					ToolName  string `json:"tool_name"`
					Arguments struct {
						Path, Mode, Content string
						ExpectedSHA256      string `json:"expected_sha256"`
					} `json:"arguments"`
				}
				if json.Unmarshal(e.Payload, &payload) != nil || payload.ToolName != "apply_patch" || payload.Arguments.Path != nativeLearningReuseFile || payload.Arguments.Mode != "create" || payload.Arguments.ExpectedSHA256 != "absent" || payload.Arguments.Content != derived {
					t.Fatal("original selected target exact patch proposal differs")
				}
				proposals++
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
		if !payload.Result.OK || json.Unmarshal(payload.Result.Data, &material) != nil || !reflect.DeepEqual(material, *loaded) || material.SHA256 != bodySHA || material.SourceDigest != startPreview.SourceDigest {
			t.Fatal("actual original Journal skill content differs from native-selected proof")
		}
		contentDigest, err := skills.ReviewedManualContentDigest(material)
		must(err)
		if contentDigest != startPreview.ContentDigest {
			t.Fatal("actual skill content digest mismatch")
		}
		loads++
	}
	if loads != 1 || proposals != 1 {
		t.Fatal("new target exact unique material load/patch proposal missing")
	}
	f.approve(t, pending, cli.ExitApproval)
	programPending := f.get(t, currentTask.ID)
	if programPending.Workflow == nil || programPending.Workflow.PendingApproval == nil || programPending.Workflow.ResumeIndex != 1 {
		t.Fatal("separate actual fixed Program Ask missing")
	}
	programID, programOp := programPending.Workflow.PendingApproval.RunID, programPending.Workflow.PendingApproval.OperationID
	beforeProgram, err := svc.Inspect(ctx, workspace, state, targetCfg, programID, true)
	must(err)
	programProposals := 0
	for _, e := range beforeProgram.Events {
		if e.OperationID == nil || *e.OperationID != programOp {
			continue
		}
		if e.Type == domain.EventOperationStarted || e.Type == domain.EventOperationSucceeded {
			t.Fatal("fixed Program executed before separate approval")
		}
		if e.Type == domain.EventVerificationCommandProposed {
			var payload struct {
				CommandIndex int             `json:"command_index"`
				Arguments    json.RawMessage `json:"arguments"`
			}
			var command tools.ExecArguments
			if json.Unmarshal(e.Payload, &payload) != nil || payload.CommandIndex != 0 || json.Unmarshal(payload.Arguments, &command) != nil || !reflect.DeepEqual(command.Argv, []string{"./verify-reuse-plan"}) || command.CWD != "." || len(command.Env) != 0 || len(command.EnvRefs) != 0 {
				t.Fatal("separate fixed Program command differs")
			}
			programProposals++
		}
	}
	if programProposals != 1 || read(filepath.Join(workspace, nativeLearningReuseFile)) != derived {
		t.Fatal("approved actual target patch or fixed program proposal absent")
	}
	f.approve(t, programPending, 0)
	gate := f.get(t, currentTask.ID)
	w := gate.Workflow
	if w == nil || w.Phase != "waiting_human" || w.Finished || w.Verification == nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed || w.Verification.WorkerRunID != workerID || w.Verification.ProgramRunID != programID || gate.State != task.Active || gate.Completion != nil {
		t.Fatal("actual reuse did not reach original human acceptance")
	}
	report := w.Verification
	if report.ReviewRunID == workerID || report.ReviewRunID == programID || workerID == programID || report.ReviewRunID == "" {
		t.Fatal("three independent second Task runs required")
	}
	for _, id := range []domain.RunID{workerID, programID, report.ReviewRunID} {
		if _, exists := authorEvents[id]; exists || id == exploration.RunID {
			t.Fatal("target reused old Run")
		}
	}
	targetEvents := map[domain.RunID][]domain.Event{}
	for _, id := range []domain.RunID{workerID, programID, report.ReviewRunID} {
		v, err := svc.Inspect(ctx, workspace, state, targetCfg, id, true)
		must(err)
		if v.Projection.State != domain.RunCompleted {
			t.Fatal("target original run not complete", id)
		}
		targetEvents[id] = v.Events
	}
	counts, actualLoadedFile, _, reviewWorker, reviewSeq, reviewRef := reuseP.stats()
	if !reflect.DeepEqual(counts, map[string]int{"worker": 3, "review": 2}) || actualLoadedFile != derived || reviewWorker != string(workerID) {
		t.Fatal("physical later Task role counts or Review target differ")
	}
	programWitness, patchWitness := 0, 0
	for _, e := range targetEvents[workerID] {
		if e.Type == domain.EventOperationStarted {
			var x struct {
				ToolName string `json:"tool_name"`
			}
			must(json.Unmarshal(e.Payload, &x))
			if x.ToolName == "exec_command" {
				t.Fatal("selected worker attempted opaque process")
			}
		}
		if e.Type != domain.EventOperationSucceeded || e.Seq != reviewSeq {
			continue
		}
		var x struct {
			ToolName  string              `json:"tool_name"`
			Result    contract.ToolResult `json:"result"`
			ResultRef *contract.Ref       `json:"result_ref"`
		}
		if json.Unmarshal(e.Payload, &x) != nil || x.ToolName != "apply_patch" || !x.Result.OK || x.Result.SHA256 != goalMemorySHA(derived) || x.ResultRef == nil {
			t.Fatal("exact frozen Review artifact not actual original Worker patch")
		}
		frozen := *x.ResultRef
		frozen.TruncatedPreview = ""
		if frozen != reviewRef {
			t.Fatal("actual successful patch artifact ref differs from Review's frozen ref")
		}
		patchWitness++
	}
	for _, e := range targetEvents[programID] {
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
		want := "REUSE_MODE=" + exploration.Mode + "\nC_OUTPUT=cactus-c|river-c\nINVALID_EXIT=5\n"
		if json.Unmarshal(e.Payload, &payload) != nil || payload.ToolName != "exec_command" || !payload.Result.OK || payload.Result.Truncated || json.Unmarshal(payload.Result.Data, &actual) != nil || actual.ExitCode != 0 || actual.OutputCapped || !reflect.DeepEqual(actual.Argv, []string{"./verify-reuse-plan"}) || actual.Stdout != want {
			t.Fatal("independent fixed Program actual C and invalid witness mismatch")
		}
		programWitness++
	}
	if patchWitness != 1 || programWitness != 1 {
		t.Fatal("independent target exact patch/Program witnesses missing")
	}
	for _, item := range []struct {
		run domain.RunID
		op  domain.OperationID
	}{{workerID, patchID}, {programID, programOp}} {
		counts := map[domain.EventType]int{}
		for _, event := range targetEvents[item.run] {
			if event.OperationID != nil && *event.OperationID == item.op {
				counts[event.Type]++
			}
		}
		for _, kind := range []domain.EventType{domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventOperationStarted, domain.EventOperationSucceeded} {
			if counts[kind] != 1 {
				t.Fatal("exact original separate approval/start/success not unique", item.run, kind, counts[kind])
			}
		}
	}
	// Same workspace, existing accepted candidate S remains tracked and unchanged;
	// only the selected native managed sidecar may be excluded from observed code.
	git("add", "--", nativeLearningReuseFile)
	git("commit", "-qm", "verified selected skill usage mode plan")
	head, tree := git("rev-parse", "HEAD"), git("rev-parse", "HEAD^{tree}")
	if git("rev-parse", "HEAD^") != authorHead || git("diff", "--name-only", authorHead, head) != nativeLearningReuseFile || git("show", "HEAD:"+learnSkillRelative) != body || git("show", "HEAD:"+nativeLearningReuseFile) != derived || git("ls-files", ".agent") != "" {
		t.Fatal("original selected skill code delivery not single new file")
	}
	direct, err := svc.CheckTaskDelivery(ctx, targetScope, currentTask.ID, head, w.Sequence)
	must(err)
	nativeQ := desktop.NativeTaskDeliveryCheckRequest{Workspace: workspace, WorkspaceHash: gate.WorkspaceHash, TaskID: string(currentTask.ID), TaskRevision: gate.Revision, WorkflowID: w.WorkflowID, Sequence: w.Sequence, Head: head}
	nativeReceipt, err := native.CheckTaskDeliveryNative(ctx, nativeQ)
	if err != nil || nativeReceipt != direct || direct.Projection != "reviewed_manual_skill_v1" || direct.Omitted != 0 || direct.Head != head || direct.Tree != tree || direct.Parent != authorHead || direct.TaskID != currentTask.ID || direct.TaskRevision != gate.Revision || direct.Sequence != w.Sequence || direct.WorkerRunID != workerID || direct.ProgramRunID != programID || direct.ReviewRunID != report.ReviewRunID || !contract.ValidEvidenceDigest(direct.VerificationDigest) {
		t.Fatal("actual B60/B61 selected Git candidate receipt mismatch", err)
	}
	if !reflect.DeepEqual(f.get(t, currentTask.ID), gate) {
		t.Fatal("native delivery accepted Task implicitly")
	}
	f.run(t, cli.ExitFailed, "task", "complete", string(currentTask.ID), "--revision", num(gate.Revision), "--run", string(report.ReviewRunID))
	f.run(t, 0, "workflow", "approve", w.WorkflowID, "accept", "--seq", num(w.Sequence), "--reason", "明确核对原选择、实际程序独审和本地Git候选后验收工作流")
	approved := f.get(t, currentTask.ID)
	if approved.State != task.Active || approved.Completion != nil || approved.Workflow == nil || !approved.Workflow.Finished {
		t.Fatal("workflow acceptance prematurely completed Task")
	}
	f.run(t, 0, "task", "complete", string(currentTask.ID), "--revision", num(approved.Revision), "--run", string(report.ReviewRunID))
	completed := f.get(t, currentTask.ID)
	if completed.State != task.Completed || completed.Completion == nil || completed.Completion.RunID != report.ReviewRunID {
		t.Fatal("explicit second Task acceptance missing")
	}
	oldAuthor, err := svc.GetTask(ctx, authorScope, author.ID)
	must(err)
	if !reflect.DeepEqual(oldAuthor, author) {
		t.Fatal("later selected adoption/task changed original accepted source Task")
	}
	for id, events := range authorEvents {
		record, err := svc.Inspect(ctx, workspace, state, authorCfg, id, true)
		must(err)
		if !reflect.DeepEqual(record.Events, events) {
			t.Fatal("later target modified original author Journal", id)
		}
	}
	explored, err := svc.Inspect(ctx, workspace, exploreState, exploreCfg, exploration.RunID, true)
	must(err)
	if !reflect.DeepEqual(explored.Events, exploration.Events) {
		t.Fatal("later target modified original exploratory Journal")
	}
	for id, events := range targetEvents {
		record, err := svc.Inspect(ctx, workspace, state, targetCfg, id, true)
		must(err)
		if !reflect.DeepEqual(record.Events, events) {
			t.Fatal("dual manual acceptance rewrote original target journal", id)
		}
	}
	if oldCalls, _, _, _ := oldP.stats(); !reflect.DeepEqual(oldCalls, authorCalls) {
		t.Fatal("unexpected additional model requests to earlier roles")
	}
	if newCalls, _, _, _, _, _ := reuseP.stats(); !reflect.DeepEqual(newCalls, map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("unexpected target model dispatch")
	}
	if git("rev-parse", "HEAD") != head || git("rev-parse", "HEAD^{tree}") != tree || git("diff", "HEAD", "--") != "" || read(installed) != body || read(candidatePath) != body {
		t.Fatal("final Git/skill identities drifted")
	}
	cold(true)
	absent(marker)
	t.Logf("actual integrated native reviewed-skill journey: explore Run=%s, formally accepted source Task=%s Git=%s raw=%s; native reviewed/disabled/active exact portable=%s; target Task=%s Git=%s separate Worker=%s Program=%s Review=%s, B60/B61 projection=%s omitted=%d; real fixed C+invalid witness, 13 physical loopback substitute requests (4+2+2+3+2), seven actual tool approvals and two independent dual human gates; no real model or benefit claim", exploration.RunID, author.ID, authorHead, bodySHA, portable, currentTask.ID, head, workerID, programID, report.ReviewRunID, direct.Projection, direct.Omitted)
}
