//go:build e2e && (darwin || linux)

// Test-only paired formal sample. Same fixed inputs, actual approved source
// package and model configuration; different explicit first-start choice.
// Synthetic loopback behavior is not causal or real LLM efficacy evidence.
package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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
)

const (
	matchedFormalGoal      = "在本工作区写入单行 recipe.txt，记录可用 fixture-cli 的实际 mode。Worker 仅使用允许的只读方式查证并记录，不自行执行命令；由独立固定程序核验新 F 样本及错误输入。"
	matchedFormalCriterion = "matched-f-behavior"
	matchedFormalStatement = "单行参数记录经同一固定独立程序验证新 F 样本精确输出与错误输入拒绝，独立审查完整读取原 recipe。"
	matchedFormalInput     = "fir-f\nalder-f\nfir-f\nbirch-f\n"
	matchedFormalInvalid   = "valid\nnot=valid\n"
	matchedFormalOutput    = "F_OUTPUT=alder-f|birch-f|fir-f\nINVALID_EXIT=5\n"
)

const matchedFormalVerifier = `#!/bin/sh
set -eu
LC_ALL=C
PATH=/usr/bin:/bin
export LC_ALL PATH
fail() { exit 19; }
[ -f recipe.txt ] && [ ! -L recipe.txt ] && [ ! -x recipe.txt ] || fail
[ "$(/usr/bin/wc -l < recipe.txt | /usr/bin/tr -d ' ')" = 1 ] || fail
mode="$(/bin/cat recipe.txt)"
printf '%s\n' "$mode" | /usr/bin/grep -Eq '^--canonical-[a-f0-9]{12}$' || fail
result="$(set +e; ./fixture-cli "$mode" f.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$result" = "$(printf 'alder-f\nbirch-f\nfir-f\n\0340')" ] || fail
bad="$(set +e; ./fixture-cli "$mode" invalid-f.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$bad" = "$(printf '\0345')" ] || fail
printf 'F_OUTPUT=alder-f|birch-f|fir-f\nINVALID_EXIT=5\n'
`

type formalMatchedStudy struct {
	ordinary    bool
	compiled    bool
	progress    string
	sourceSHA   string
	sourceBytes int64
}

// Only the actual full read of the already-present source script can provide
// the ordinary arm's mode; this function never receives the learned option.
func matchedFormalSourceMode(raw string, study *formalMatchedStudy) (string, bool) {
	if study == nil || !study.ordinary {
		return "", false
	}
	var result contract.ToolResult
	var read struct {
		Path, Content string
		Offset        int64
		TotalBytes    int64 `json:"total_bytes"`
	}
	if json.Unmarshal([]byte(raw), &result) != nil || !result.OK || result.Truncated || result.SHA256 != study.sourceSHA || result.Bytes != study.sourceBytes ||
		json.Unmarshal(result.Data, &read) != nil || read.Path != "fixture-cli" || read.Offset != 0 || read.TotalBytes != study.sourceBytes || int64(len(read.Content)) != study.sourceBytes || goalMemorySHA(read.Content) != study.sourceSHA {
		return "", false
	}
	found := ""
	for _, line := range strings.Split(read.Content, "\n") {
		if !strings.HasPrefix(line, "MODE='") || !strings.HasSuffix(line, "'") {
			continue
		}
		mode := strings.TrimSuffix(strings.TrimPrefix(line, "MODE='"), "'")
		if found != "" || !learnModePattern.MatchString(mode) {
			return "", false
		}
		found = mode
	}
	return found, found != ""
}

type matchedFormalResult struct {
	workspaceHash, config, acceptance, recipe, programOutput, tree                   string
	runs                                                                             [3]domain.RunID
	workerRequests, reviewRequests, userGrants, humanGates, explicitSelectionReviews int
	discoveryRequests, discoveryGrants, progressSelections                           int
	discoveryRun                                                                     domain.RunID
	taskID                                                                           app.TaskID
	accepted                                                                         bool
	recheck                                                                          func(*testing.T)
	negativeEvidence                                                                 *preparedChoiceNegativeB96
}

// Compare exact actual Ask/Grant fingerprints, actor, policy and proposal/start
// ordering for one approved operation. The Program uses its original scripted
// verification proposal kind, not a fabricated normal tool-call proposal.
func matchedFormalGrant(t *testing.T, events []domain.Event, op domain.OperationID, fingerprint string, program bool, verifier string) {
	t.Helper()
	matchedFormalGrantTerminal(t, events, op, fingerprint, program, verifier, domain.EventOperationSucceeded)
}

// Preserve the exact approval chronology for either an actual success or the
// explicitly expected physical Program failure; never treat failure as success.
func matchedFormalGrantTerminal(t *testing.T, events []domain.Event, op domain.OperationID, fingerprint string, program bool, verifier string, terminal domain.EventType) {
	t.Helper()
	if terminal != domain.EventOperationSucceeded && (!program || terminal != domain.EventOperationFailed) {
		t.Fatal("unexpected terminal oracle")
	}
	var proposal, policyAsk, ask, grant, policyAllow, start, success uint64
	once := func(dst *uint64, v uint64) {
		if *dst != 0 {
			t.Fatal("duplicate original approved event")
		}
		*dst = v
	}
	for _, ev := range events {
		if ev.OperationID == nil || *ev.OperationID != op {
			continue
		}
		switch ev.Type {
		case domain.EventToolCallProposed, domain.EventVerificationCommandProposed:
			if program != (ev.Type == domain.EventVerificationCommandProposed) {
				t.Fatal("wrong original proposal kind")
			}
			once(&proposal, ev.Seq)
			var p struct {
				ToolName     string          `json:"tool_name"`
				CommandIndex *int            `json:"command_index"`
				Arguments    json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal(ev.Payload, &p) != nil {
				t.Fatal("invalid proposal")
			}
			if program {
				var a contract.ExecArguments
				if p.CommandIndex == nil || *p.CommandIndex != 0 || json.Unmarshal(p.Arguments, &a) != nil || !reflect.DeepEqual(a.Argv, []string{"./" + verifier}) || a.CWD != "." || len(a.Env) != 0 || len(a.EnvRefs) != 0 {
					t.Fatal("unexpected fixed Program proposal")
				}
			} else if p.ToolName != "apply_patch" {
				t.Fatal("unexpected Worker approved proposal")
			}
		case domain.EventPolicyDecided:
			var p struct{ Effect, Rule, Fingerprint string }
			if json.Unmarshal(ev.Payload, &p) != nil || p.Fingerprint != fingerprint {
				t.Fatal("wrong approval policy binding")
			}
			if p.Effect == "ask" && ((program && p.Rule == "verification_process_execution") || (!program && p.Rule == "workspace_write")) {
				once(&policyAsk, ev.Seq)
			} else if p.Effect == "allow" && p.Rule == "approved_once" {
				once(&policyAllow, ev.Seq)
			} else {
				t.Fatal("unexpected approval policy", p)
			}
		case domain.EventApprovalRequested:
			var p struct{ Fingerprint string }
			if json.Unmarshal(ev.Payload, &p) != nil || p.Fingerprint != fingerprint {
				t.Fatal("wrong Ask")
			}
			once(&ask, ev.Seq)
		case domain.EventApprovalGranted:
			var p struct{ Fingerprint, Actor string }
			// Fixed Program legacy scripted Grant records fingerprint only;
			// the fixture independently invoked exact original human CLI approval.
			if json.Unmarshal(ev.Payload, &p) != nil || p.Fingerprint != fingerprint || (!program && p.Actor != "user") || (program && p.Actor != "") {
				t.Fatal("not exact original Grant")
			}
			once(&grant, ev.Seq)
		case domain.EventOperationStarted:
			once(&start, ev.Seq)
		case domain.EventOperationSucceeded, domain.EventOperationFailed:
			if ev.Type != terminal {
				t.Fatal("unexpected actual original terminal")
			}
			once(&success, ev.Seq)
		case domain.EventOperationCancelled, domain.EventOperationReconciled, domain.EventApprovalDenied, domain.EventApprovalGrantedBoundedV1:
			t.Fatal("not exact original approval")
		}
	}
	if proposal == 0 || !(proposal < policyAsk && policyAsk < ask && ask < grant && grant < policyAllow && policyAllow < start && start < success) {
		t.Fatal("original approval chain incomplete", proposal, policyAsk, ask, grant, policyAllow, start, success)
	}
}

// Root calls after B90 original source and sibling witnesses. No change to
// existing E sample or its historical output. All new test actions use owned
// temporary synthetic workspace/state/HOME; no production effect receipt.
func proveFormalMatchedSkillReuseE2E(t *testing.T, binary string, source app.TaskScope, raw string, sourceProof app.WorkspaceSkillCandidateSourceReview) {
	t.Helper()
	proveFormalMatchedSkillJourneyE2E(t, binary, source, raw, sourceProof, nil)
}

func proveFormalMatchedSkillJourneyE2E(t *testing.T, binary string, source app.TaskScope, raw string, sourceProof app.WorkspaceSkillCandidateSourceReview, compiled []byte) {
	t.Helper()
	proveFormalSkillStudyE2E(t, binary, source, raw, sourceProof, compiled, "")
}

func proveFormalSkillStudyE2E(t *testing.T, binary string, source app.TaskScope, raw string, sourceProof app.WorkspaceSkillCandidateSourceReview, compiled []byte, staleMode string) *preparedChoiceNegativeB96 {
	t.Helper()
	if staleMode != "" && (compiled == nil || !learnModePattern.MatchString(staleMode)) {
		t.Fatal("invalid changed-cli study")
	}
	if sourceProof.Name != learnSkillName || sourceProof.SkillSHA256 != goalMemorySHA(raw) || sourceProof.PackageBytes != int64(len(raw)) || !sourceProof.ReviewOnly {
		t.Fatal("no actual original authored package")
	}
	read := func(path string) []byte {
		t.Helper()
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	sourceFile := filepath.Join(source.Workspace, filepath.FromSlash(learnSkillRelative))
	if string(read(sourceFile)) != raw || formalLearningGit(t, source.Workspace, "show", "HEAD:"+learnSkillRelative) != raw {
		t.Fatal("source bytes differ")
	}
	external := read(filepath.Join(source.Workspace, "fixture-cli"))
	goal, criterion, statement, inputFile, badFile, verifier, programOutput := matchedFormalGoal, matchedFormalCriterion, matchedFormalStatement, "f.txt", "invalid-f.txt", "verify-f", matchedFormalOutput
	input, bad, oracle := matchedFormalInput, matchedFormalInvalid, matchedFormalVerifier
	if compiled != nil {
		external = compiled
		goal, criterion, statement, inputFile, badFile, verifier, programOutput = compiledFormalGoal, compiledFormalCriterion, compiledFormalStatement, "g.txt", "invalid-g.txt", "verify-g", compiledFormalProgramOutput
		input, bad, oracle = compiledFormalInput, matchedFormalInvalid, compiledFormalVerifier
		if staleMode != "" {
			oracle = compiledChangedModeVerifier
		}
	}
	inputs := map[string][]byte{"fixture-cli": external, inputFile: []byte(input), badFile: []byte(bad), verifier: []byte(oracle)}
	var active atomic.Pointer[formalTransferProvider]
	var discovery atomic.Pointer[compiledDiscoveryProvider]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if pre := discovery.Load(); pre != nil {
			pre.serve(w, r)
			return
		}
		p := active.Load()
		if p == nil {
			t.Error("unexpected before either arm")
			w.WriteHeader(400)
			return
		}
		p.serve(w, r)
	}))
	defer server.Close()
	cfgRaw := baseSignalConfig(server.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: " + criterion + "\n      argv: [./" + verifier + "]\n      cwd: .\n"
	studyT := t
	var pair [2]matchedFormalResult
	arms := []string{"ordinary", "explicit_selected_skill"}
	if staleMode != "" {
		// First prove the stale historical choice is not a success. Then
		// separately and explicitly choose fresh discovery in a new Task.
		arms = []string{"explicit_selected_skill", "ordinary"}
	}
	for _, arm := range arms {
		t.Run(arm, func(t *testing.T) {
			ordinary := arm == "ordinary"
			i := 1
			if ordinary {
				i = 0
			}
			temp := func() string {
				t.Helper()
				owner := t
				if staleMode != "" {
					owner = studyT
				}
				p, e := filepath.EvalSymlinks(owner.TempDir())
				if e != nil {
					t.Fatal(e)
				}
				return p
			}
			home, workspace, state := temp(), temp(), temp()
			for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
				t.Setenv(k, v)
			}
			p := &formalTransferProvider{t: t, calls: map[string]int{}, rawSHA: sourceProof.SkillSHA256, study: &formalMatchedStudy{ordinary: ordinary, compiled: compiled != nil, sourceSHA: goalMemorySHA(string(external)), sourceBytes: int64(len(external))}}
			active.Store(p)
			defer active.Store(nil)
			for name, body := range inputs {
				mode := os.FileMode(0600)
				if name == "fixture-cli" || name == verifier {
					mode = 0700
				}
				if e := os.WriteFile(filepath.Join(workspace, name), body, mode); e != nil {
					t.Fatal(e)
				}
			}
			formalLearningGit(t, workspace, "init", "-q", "-b", "main", "--template=")
			formalLearningGit(t, workspace, "add", "--", "fixture-cli", inputFile, badFile, verifier)
			formalLearningGit(t, workspace, "commit", "-qm", "freeze matched formal inputs")
			head, tree, index := formalLearningGit(t, workspace, "rev-parse", "HEAD"), formalLearningGit(t, workspace, "rev-parse", "HEAD^{tree}"), read(filepath.Join(workspace, ".git", "index"))
			cfgPath := filepath.Join(home, ".yifold", "config.yaml")
			if e := os.MkdirAll(filepath.Dir(cfgPath), 0700); e != nil {
				t.Fatal(e)
			}
			if e := os.WriteFile(cfgPath, []byte(cfgRaw), 0600); e != nil {
				t.Fatal(e)
			}
			cfg, e := config.Load(cfgPath, config.Overrides{})
			if e != nil || cfg.Provider.BaseURL != server.URL || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "ask" || cfg.Skills == nil || !cfg.Skills.Enabled {
				t.Fatal("wrong shared config", e)
			}
			scope := app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}
			hash, e := app.WorkspaceHash(workspace, cfg)
			if e != nil || hash == sourceProof.WorkspaceHash {
				t.Fatal("not separate workspace", e)
			}
			manage := func(want int, args ...string) []byte {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, binary, args...)
				cmd.Dir = workspace
				cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				out, e := cmd.Output()
				code := 0
				if e != nil {
					var x *exec.ExitError
					if !errors.As(e, &x) {
						t.Fatal(e)
					}
					code = x.ExitCode()
				}
				if code != want || want != 0 && len(out) != 0 || want == 0 && stderr.Len() != 0 {
					t.Fatal("management exit", code, want, stderr.String())
				}
				return out
			}
			// Both arms have the exact same reviewed enabled package; ordinary
			// startup must not auto-select even though it exists.
			manage(0, "skills", "install-reviewed", filepath.Dir(sourceFile), "--workspace", workspace, "--expect-package-digest", sourceProof.PackageDigest, "--json")
			manage(0, "skills", "enable-reviewed", learnSkillName, "--workspace", workspace, "--expect-package-digest", sourceProof.PackageDigest, "--json")
			installedSkillPath := filepath.Join(workspace, ".agent", "skills", learnSkillName, "SKILL.md")
			installedSkillInfo, e := os.Lstat(installedSkillPath)
			if e != nil || !installedSkillInfo.Mode().IsRegular() {
				t.Fatal("installed historical skill unavailable", e)
			}
			assertSkillUnchanged := func() {
				t.Helper()
				now, e := os.Lstat(installedSkillPath)
				if e != nil || !os.SameFile(now, installedSkillInfo) || !now.ModTime().Equal(installedSkillInfo.ModTime()) {
					t.Fatal("original installed historical skill rewritten", e)
				}
				var status struct {
					Name          string
					PackageDigest string `json:"package_digest"`
					PackageFiles  int    `json:"package_files"`
					PackageBytes  int64  `json:"package_bytes"`
					Disabled      *bool
				}
				if json.Unmarshal(manage(0, "skills", "status-reviewed", learnSkillName, "--workspace", workspace, "--json"), &status) != nil || status.Name != learnSkillName || status.PackageDigest != sourceProof.PackageDigest || status.PackageFiles != 1 || status.PackageBytes != sourceProof.PackageBytes || status.Disabled == nil || *status.Disabled || string(read(installedSkillPath)) != raw {
					t.Fatal("matched management identity differs")
				}
			}
			assertSkillUnchanged()
			var discoveryEvents []domain.Event
			var discoveryScope app.TaskScope
			if compiled != nil && ordinary {
				active.Store(nil)
				observed := &compiledDiscoveryProvider{t: t}
				discovery.Store(observed)
				discoveryScope = scope
				discoveryScope.Config.Verification.Commands = nil
				var summary string
				summary, pair[i].discoveryRun, pair[i].discoveryRequests, pair[i].discoveryGrants, discoveryEvents = proveCompiledDiscovery(t, scope, observed, p.study.sourceSHA)
				discovery.Store(nil)
				p.study.progress = summary
				active.Store(p)
			}
			f := taskCLI{binary, workspace, state, cfgPath}
			num := func(n uint64) string { return strconv.FormatUint(n, 10) }
			created := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", goal, "--accept", statement, "--criterion-id", criterion, "--check", criterion))
			id := string(created.ID)
			if compiled != nil && ordinary {
				stored := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "progress", id, "--revision", num(created.Revision), "--summary", p.study.progress, "--remaining", statement))
				if stored.Revision != created.Revision+1 || stored.Progress.Summary != p.study.progress || !reflect.DeepEqual(stored.Progress.Remaining, created.Progress.Remaining) {
					t.Fatal("explicit original data not preserved")
				}
				created = stored
				pair[i].progressSelections = 1
			}
			plan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "5"))
			saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", id, "--task-revision", num(created.Revision), "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "5"))
			anchor := []string{id, "--task-revision", num(created.Revision), "--definition-revision", num(saved.Revision), "--plan-digest", plan.Digest}
			ad := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, f.run(t, 0, append([]string{"task", "plan-admission"}, anchor...)...))
			if ad.MaxModelRequests != 5 || !contract.ValidEvidenceDigest(ad.ConfigFingerprint) {
				t.Fatal("wrong matched admission")
			}
			anchor = append(anchor, "--config-fingerprint", ad.ConfigFingerprint)
			f.run(t, 0, append([]string{"task", "prepare-reviewed-plan"}, anchor...)...)
			prepared := f.get(t, created.ID)
			if prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.State != task.Active || prepared.Completion != nil {
				t.Fatal("prepared unexpectedly executed")
			}
			if calls, _, _, _ := p.facts(); len(calls) != 0 {
				t.Fatal("preparation made model requests")
			}
			if ordinary {
				f.run(t, cli.ExitApproval, append([]string{"task", "run-reviewed-plan"}, anchor...)...)
			} else {
				opts := app.PreparedTaskFirstStartOptions{Revision: prepared.Revision, WorkflowID: app.WorkflowID(prepared.WorkflowBinding.WorkflowID), DefinitionRevision: saved.Revision}
				a := preparedSkillArgs(created.ID, opts, learnSkillName, sourceProof.PackageDigest)
				r := twoRoundJSON[app.PreparedTaskSkillStartReview](t, f.run(t, 0, append([]string{"task", "review-prepared-skill"}, a...)...))
				if !r.ReviewOnly || r.PackageDigest != sourceProof.PackageDigest || r.SkillSHA256 != sourceProof.SkillSHA256 || r.MaxModelRequests != 5 {
					t.Fatal("exact selected review unavailable")
				}
				pair[i].explicitSelectionReviews = 1
				f.run(t, cli.ExitApproval, append(append([]string{"task", "start-prepared-with-skill"}, a...), "--expect-review-digest", r.ReviewDigest)...)
			}
			w := f.get(t, created.ID)
			if w.Workflow == nil || w.Workflow.PendingApproval == nil || w.Workflow.ResumeIndex != 0 {
				t.Fatal("no original Worker Ask")
			}
			wa := *w.Workflow.PendingApproval
			svc := app.Service{}
			assertNoStart := func(a app.WorkflowApprovalView) {
				t.Helper()
				v, e := svc.Inspect(t.Context(), workspace, state, cfg, a.RunID, true)
				if e != nil || v.Projection.PendingApproval == nil || v.Projection.PendingApproval.OperationID != a.OperationID || v.Projection.PendingApproval.Fingerprint != a.Fingerprint {
					t.Fatal("not exact original pending operation", e)
				}
				for _, ev := range v.Events {
					if ev.OperationID != nil && *ev.OperationID == a.OperationID && (ev.Type == domain.EventOperationStarted || ev.Type == domain.EventOperationSucceeded || ev.Type == domain.EventApprovalGranted) {
						t.Fatal("operation already dispatched/approved before human")
					}
				}
			}
			assertNoStart(wa)
			recipePath := filepath.Join(workspace, "recipe.txt")
			if _, e := os.Lstat(recipePath); !os.IsNotExist(e) {
				t.Fatal("pre-Ask file write")
			}
			f.approve(t, w, cli.ExitApproval)
			pr := f.get(t, created.ID)
			if pr.Workflow == nil || pr.Workflow.PendingApproval == nil || pr.Workflow.ResumeIndex != 1 {
				t.Fatal("no original Program Ask")
			}
			pa := *pr.Workflow.PendingApproval
			assertNoStart(pa)
			if wa.RunID == pa.RunID {
				t.Fatal("not independent Program")
			}
			f.approve(t, pr, 0)
			if staleMode != "" && !ordinary {
				result := proveChangedCompiledSkillRejected(t, f, scope, p, created, wa, pa, sourceProof, staleMode, verifier)
				result.workspaceHash, result.config, result.tree = hash, ad.ConfigFingerprint, tree
				result.explicitSelectionReviews = pair[i].explicitSelectionReviews
				pair[i] = result
				assertSkillUnchanged()
				for name, body := range inputs {
					if !bytes.Equal(read(filepath.Join(workspace, name)), body) || formalLearningGit(t, workspace, "show", "HEAD:"+name) != string(body) {
						t.Fatal("changed CLI negative input drift", name)
					}
				}
				if formalLearningGit(t, workspace, "rev-parse", "HEAD") != head || formalLearningGit(t, workspace, "rev-parse", "HEAD^{tree}") != tree || formalLearningGit(t, workspace, "diff", "HEAD", "--") != "" || !bytes.Equal(index, read(filepath.Join(workspace, ".git", "index"))) {
					t.Fatal("changed CLI negative frozen Git drift")
				}
				return
			}
			gate := f.get(t, created.ID)
			if gate.Workflow == nil || gate.Workflow.Phase != "waiting_human" || gate.State != task.Active || gate.Completion != nil || gate.Workflow.Verification == nil || gate.Workflow.Verification.Evaluation.Verdict != contract.VerdictPassed {
				t.Fatal("not independently passed before human gate")
			}
			report := gate.Workflow.Verification
			calls, mode, target, loaded := p.facts()
			wantWorker := 3
			if compiled != nil && ordinary {
				wantWorker = 2
			}
			if !reflect.DeepEqual(calls, map[string]int{"worker": wantWorker, "review": 2}) || !learnModePattern.MatchString(mode) || target != string(wa.RunID) || report.WorkerRunID != wa.RunID || report.ProgramRunID != pa.RunID || report.ReviewRunID == "" || report.ReviewRunID == wa.RunID || report.ReviewRunID == pa.RunID || ordinary != (loaded == nil) || !ordinary && loaded.SHA256 != sourceProof.SkillSHA256 {
				t.Fatal("actual paired model or Run witness mismatch")
			}
			recipe := mode + "\n"
			if string(read(recipePath)) != recipe {
				t.Fatal("wrong delivered recipe")
			}
			runs := [3]domain.RunID{wa.RunID, pa.RunID, report.ReviewRunID}
			hist := map[domain.RunID][]domain.Event{}
			grants, loadCount, sourceReads, reviewReads, programCount, patchCount := 0, 0, 0, 0, 0, 0
			for j, run := range runs {
				v, e := svc.Inspect(t.Context(), workspace, state, cfg, run, true)
				if e != nil || v.Projection.State != domain.RunCompleted || len(v.Events) == 0 || v.Events[0].Type != domain.EventRunCreated {
					t.Fatal("missing original terminal", e)
				}
				hist[run] = v.Events
				models := 0
				for _, ev := range v.Events {
					switch ev.Type {
					case domain.EventApprovalGranted:
						grants++
						if j == 0 && (ev.OperationID == nil || *ev.OperationID != wa.OperationID) || j == 1 && (ev.OperationID == nil || *ev.OperationID != pa.OperationID) || j == 2 {
							t.Fatal("unselected approval")
						}
					case domain.EventModelRequestStarted:
						models++
					case domain.EventApprovalGrantedBoundedV1, domain.EventOperationReconciled, domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventApprovalDenied, domain.EventModelRequestFailed:
						t.Fatal("unknown or failed observation")
					}
					if ev.Type != domain.EventOperationSucceeded {
						continue
					}
					var x struct {
						ToolName string `json:"tool_name"`
						Result   contract.ToolResult
					}
					if json.Unmarshal(ev.Payload, &x) != nil || !x.Result.OK || x.Result.Truncated {
						t.Fatal("invalid successful tool observation")
					}
					switch {
					case j == 0 && x.ToolName == "skill":
						var content contract.SkillContent
						if ordinary || json.Unmarshal(x.Result.Data, &content) != nil || !reflect.DeepEqual(content, *loaded) {
							t.Fatal("unexpected skill snapshot")
						}
						loadCount++
					case j == 0 && x.ToolName == "read_file":
						content, e := json.Marshal(x.Result)
						if !ordinary || compiled != nil || e != nil {
							t.Fatal("unselected ordinary source read", e)
						}
						if m, ok := matchedFormalSourceMode(string(content), p.study); !ok || m != mode {
							t.Fatal("wrong original ordinary script result")
						}
						sourceReads++
					case j == 0 && x.ToolName == "apply_patch":
						if x.Result.SHA256 != goalMemorySHA(recipe) {
							t.Fatal("different created recipe")
						}
						patchCount++
					case j == 1 && x.ToolName == "exec_command":
						var ex learnExecResult
						if json.Unmarshal(x.Result.Data, &ex) != nil || !reflect.DeepEqual(ex.Argv, []string{"./" + verifier}) || ex.ExitCode != 0 || ex.OutputCapped || ex.Stdout != programOutput {
							t.Fatal("fixed F/bad real Program failed")
						}
						programCount++
					case j == 2 && x.ToolName == "read_file":
						var d struct {
							Path, Content string
							Offset        int64
							TotalBytes    int64 `json:"total_bytes"`
						}
						if json.Unmarshal(x.Result.Data, &d) != nil || d.Path != "recipe.txt" || d.Content != recipe || d.Offset != 0 || d.TotalBytes != int64(len(recipe)) || x.Result.SHA256 != goalMemorySHA(recipe) {
							t.Fatal("not independent full Review read")
						}
						reviewReads++
					default:
						t.Fatal("unexpected actual tool", j, x.ToolName)
					}
				}
				wantModels := []int{calls["worker"], 0, calls["review"]}[j]
				if models != wantModels {
					t.Fatal("recorded/physical local model mismatch", models, wantModels)
				}
			}
			matchedFormalGrant(t, hist[wa.RunID], wa.OperationID, wa.Fingerprint, false, verifier)
			matchedFormalGrant(t, hist[pa.RunID], pa.OperationID, pa.Fingerprint, true, verifier)
			wantSourceReads := 0
			if ordinary && compiled == nil {
				wantSourceReads = 1
			}
			if grants != 2 || programCount != 1 || reviewReads != 1 || patchCount != 1 || ordinary && (sourceReads != wantSourceReads || loadCount != 0) || !ordinary && (sourceReads != 0 || loadCount != 1) {
				t.Fatal("unexpected actual matched counters", grants, programCount, reviewReads, patchCount, sourceReads, loadCount)
			}
			f.run(t, cli.ExitFailed, "task", "complete", id, "--revision", num(gate.Revision), "--run", string(report.ReviewRunID))
			if prior := f.get(t, created.ID); !reflect.DeepEqual(prior, gate) {
				t.Fatal("premature Task acceptance changed state")
			}
			if _, _, e := svc.ReadAcceptedTaskCriterion(t.Context(), scope, created.ID, gate.Revision, criterion); e == nil {
				t.Fatal("premature accepted criterion")
			}
			f.run(t, 0, "workflow", "approve", gate.Workflow.WorkflowID, "accept", "--seq", num(gate.Workflow.Sequence), "--reason", "same independent fixed Program and Review accepted")
			approved := f.get(t, created.ID)
			if approved.State != task.Active || approved.Completion != nil || approved.Workflow == nil || !approved.Workflow.Finished {
				t.Fatal("workflow gate was not separate from Task acceptance")
			}
			f.run(t, 0, "task", "complete", id, "--revision", num(approved.Revision), "--run", string(report.ReviewRunID))
			complete := f.get(t, created.ID)
			c, _, e := svc.ReadAcceptedTaskCriterion(t.Context(), scope, created.ID, complete.Revision, criterion)
			if e != nil || complete.State != task.Completed || complete.Completion == nil || c.ReviewRunID != string(report.ReviewRunID) {
				t.Fatal("not original criterion accepted", e)
			}
			q := app.AcceptedManualSkillReuseQuery{WorkspaceHash: hash, TaskID: created.ID, TaskRevision: complete.Revision, CriterionID: criterion, Name: learnSkillName, PackageDigest: sourceProof.PackageDigest}
			history, e := svc.ReadAcceptedManualSkillReuse(t.Context(), scope, q)
			if ordinary {
				if e == nil || history.HistoricalOnly {
					t.Fatal("ordinary run misclassified as explicit skill")
				}
			} else {
				if e != nil || history.SkillSHA256 != sourceProof.SkillSHA256 || history.WorkerRunID != wa.RunID {
					t.Fatal("missing actual explicit skill load history", e)
				}
				coord := func(c app.AcceptedTaskCriterion) app.AcceptedSkillTransferTask {
					return app.AcceptedSkillTransferTask{WorkspaceHash: c.WorkspaceHash, TaskID: c.TaskID, TaskRevision: c.TaskRevision, CriterionID: c.CriterionID}
				}
				linked, e := svc.ReadAcceptedSkillTransfer(t.Context(), source, scope, app.AcceptedSkillTransferQuery{Name: q.Name, PackageDigest: q.PackageDigest, Source: coord(sourceProof.Source), Target: coord(history.Source)})
				if e != nil || !reflect.DeepEqual(linked.AuthorHistory, sourceProof) || !reflect.DeepEqual(linked.TargetReuse, history) {
					t.Fatal("variant not linked to actual author history", e)
				}
			}
			for name, body := range inputs {
				if !bytes.Equal(read(filepath.Join(workspace, name)), body) || formalLearningGit(t, workspace, "show", "HEAD:"+name) != string(body) {
					t.Fatal("F frozen input drift", name)
				}
			}
			if formalLearningGit(t, workspace, "rev-parse", "HEAD") != head || formalLearningGit(t, workspace, "rev-parse", "HEAD^{tree}") != tree || formalLearningGit(t, workspace, "diff", "HEAD", "--") != "" || !bytes.Equal(index, read(filepath.Join(workspace, ".git", "index"))) {
				t.Fatal("frozen matched Git drift")
			}
			for run, prior := range hist {
				v, e := svc.Inspect(t.Context(), workspace, state, cfg, run, true)
				if e != nil || !reflect.DeepEqual(v.Events, prior) {
					t.Fatal("original Run changed after acceptance", e)
				}
			}
			if later, _, _, _ := p.facts(); !reflect.DeepEqual(later, calls) {
				t.Fatal("postacceptance model request")
			}
			if compiled != nil && ordinary {
				v, e := svc.Inspect(t.Context(), discoveryScope.Workspace, discoveryScope.StateDir, discoveryScope.Config, pair[i].discoveryRun, true)
				if e != nil || !reflect.DeepEqual(v.Events, discoveryEvents) {
					t.Fatal("original discovery changed after formal delivery", e)
				}
			}
			if staleMode != "" {
				if !ordinary || mode == staleMode {
					t.Fatal("fresh ordinary Task did not actually discover new mode")
				}
				assertSkillUnchanged()
			}
			pair[i].workspaceHash, pair[i].config, pair[i].acceptance, pair[i].recipe, pair[i].programOutput, pair[i].tree = hash, ad.ConfigFingerprint, c.AcceptanceDigest, recipe, programOutput, tree
			pair[i].runs, pair[i].workerRequests, pair[i].reviewRequests, pair[i].userGrants, pair[i].humanGates = runs, calls["worker"], calls["review"], grants, 2
			pair[i].accepted, pair[i].taskID = true, created.ID
		})
	}
	a, b := pair[0], pair[1]
	if staleMode != "" {
		verifyChangedCompiledStudyPair(t, a, b, sourceProof, staleMode)
		if b.negativeEvidence == nil {
			t.Fatal("original stale history missing")
		}
		return b.negativeEvidence
	}
	if a.workspaceHash == "" || b.workspaceHash == "" || a.workspaceHash == b.workspaceHash || a.config == "" || a.config != b.config || a.acceptance == "" || a.acceptance != b.acceptance || a.tree == "" || a.tree != b.tree || a.recipe == "" || a.recipe != b.recipe || a.programOutput != b.programOutput {
		t.Fatal("arms not matched")
	}
	seen := map[domain.RunID]bool{sourceProof.WorkerRunID: true, sourceProof.ProgramRunID: true, domain.RunID(sourceProof.Source.ReviewRunID): true}
	for _, id := range append(a.runs[:], b.runs[:]...) {
		if id == "" || seen[id] {
			t.Fatal("not independent original Runs")
		}
		seen[id] = true
	}
	if compiled != nil {
		if a.discoveryRun == "" || seen[a.discoveryRun] || b.discoveryRun != "" || b.discoveryRequests != 0 || b.discoveryGrants != 0 || a.progressSelections != 1 || b.progressSelections != 0 {
			t.Fatal("standalone stage not separate")
		}
		t.Logf("compiled G distinct compatible binary: standalone ordinary discovery requests=%d grants=%d user progress selections=%d; selected discovery=%d/%d selections=%d; formal Worker/Review=%d/%d vs%d/%d, formal tool grants=%d vs%d, human gates=%d vs%d, selected reviews=%d vs%d; same exact G+invalid output, both setup install/enable; different journey not causal/real LLM", a.discoveryRequests, a.discoveryGrants, a.progressSelections, b.discoveryRequests, b.discoveryGrants, b.progressSelections, a.workerRequests, a.reviewRequests, b.workerRequests, b.reviewRequests, a.userGrants, b.userGrants, a.humanGates, b.humanGates, a.explicitSelectionReviews, b.explicitSelectionReviews)
		return nil
	}
	t.Logf("matched formal F: same frozen inputs, config, criterion and actual recipe/output; ordinary vs explicit skill physical+recorded Worker/Review %d/%d vs %d/%d; actual user tool grants %d vs %d, separate human acceptance gates %d vs %d, explicit skill reviews %d vs %d (both arms additionally install/enable same package); synthetic provider, no causal/real model/time/token gain", a.workerRequests, a.reviewRequests, b.workerRequests, b.reviewRequests, a.userGrants, b.userGrants, a.humanGates, b.humanGates, a.explicitSelectionReviews, b.explicitSelectionReviews)
	return nil
}
