//go:build e2e && (darwin || linux)

// Independent formal target acceptance using the actual accepted author
// package, not another test-authored skill. No production effect API.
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
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const (
	transferGoal          = "本次明确选用已验收的本机技能，在新工作区写入单行 recipe.txt 记录适用的 CLI mode，由独立固定程序验证新 E 样本与错误输入，禁止 Worker 自行运行命令。"
	transferCriterion     = "transfer-e-behavior"
	transferStatement     = "同一已选方法的单行参数记录经固定独立程序验证新 E 样本精确输出与错误输入拒绝，且独立审查核对原文件。"
	transferInput         = "sage-e\ncedar-e\nash-e\nsage-e\n"
	transferInvalidInput  = "valid\nnot=valid\n"
	transferProgramOutput = "E_OUTPUT=ash-e|cedar-e|sage-e\nINVALID_EXIT=5\n"
)

// Frozen independent verifier. The recipe is data; its one vetted option is
// passed as a single argv element to the separately frozen CLI, never sourced.
const transferVerifier = `#!/bin/sh
set -eu
export LC_ALL=C
PATH=/usr/bin:/bin
export PATH
fail() { exit 19; }
[ -f recipe.txt ] && [ ! -L recipe.txt ] && [ ! -x recipe.txt ] || fail
[ "$(/usr/bin/wc -l < recipe.txt | /usr/bin/tr -d ' ')" = 1 ] || fail
mode="$(/bin/cat recipe.txt)"
printf '%s\n' "$mode" | /usr/bin/grep -Eq '^--canonical-[a-f0-9]{12}$' || fail
result="$(set +e; ./fixture-cli "$mode" e.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$result" = "$(printf 'ash-e\ncedar-e\nsage-e\n\0340')" ] || fail
bad="$(set +e; ./fixture-cli "$mode" invalid-e.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$bad" = "$(printf '\0345')" ] || fail
printf 'E_OUTPUT=ash-e|cedar-e|sage-e\nINVALID_EXIT=5\n'
`

type formalTransferProvider struct {
	t                          *testing.T
	mu                         sync.Mutex
	calls                      map[string]int
	rawSHA, mode, workerTarget string
	loaded                     *contract.SkillContent
	transferVariant            *formalLearningVariant // nil preserves original E/F/G fixture
	study                      *formalMatchedStudy    // nil preserves original E fixture
}

func (p *formalTransferProvider) facts() (map[string]int, string, string, *contract.SkillContent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c := map[string]int{}
	for k, v := range p.calls {
		c[k] = v
	}
	var material *contract.SkillContent
	if p.loaded != nil {
		v := *p.loaded
		material = &v
	}
	return c, p.mode, p.workerTarget, material
}

func (p *formalTransferProvider) serve(w http.ResponseWriter, r *http.Request) {
	spec := p.transferVariant.value()
	skillName := spec.Name
	var call struct {
		Model    string          `json:"model"`
		Messages []ports.Message `json:"messages"`
		Tools    []struct {
			Function struct{ Name, Description string }
		}
	}
	reject := func(reason string) { p.t.Error(reason); w.WriteHeader(http.StatusBadRequest) }
	if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(r.Body).Decode(&call) != nil || call.Model != "signal-model" || len(call.Messages) == 0 {
		reject("unexpected transfer mock request")
		return
	}
	goalName, criterion, statement := spec.TransferGoal, spec.TransferCriterion, spec.TransferStatement
	ordinary := p.study != nil && p.study.ordinary
	if p.study != nil {
		goalName, criterion, statement = matchedFormalGoal, matchedFormalCriterion, matchedFormalStatement
		if p.study.compiled {
			goalName, criterion, statement = compiledFormalGoal, compiledFormalCriterion, compiledFormalStatement
		}
	}
	goal, reviewRaw, blocks := false, "", []string{}
	for _, m := range call.Messages {
		if m.Role != "user" {
			continue
		}
		goal = goal || strings.Contains(m.Content, goalName)
		if _, frag, ok := strings.Cut(m.Content, "冻结验证上下文：\n"); ok {
			reviewRaw, _, _ = strings.Cut(frag, "\n仅输出")
		}
		if strings.HasPrefix(m.Content, "以下技能说明来自此前已成功写入 Journal 的外部内容快照。") {
			blocks = append(blocks, m.Content)
		}
	}
	role := "worker"
	if reviewRaw != "" {
		role = "review"
	}
	p.mu.Lock()
	p.calls[role]++
	n := p.calls[role]
	mode, rawSHA := p.mode, p.rawSHA
	p.mu.Unlock()
	toolSet := map[string]bool{}
	skillDescription := ""
	for _, tool := range call.Tools {
		toolSet[tool.Function.Name] = true
		if tool.Function.Name == "skill" {
			skillDescription = tool.Function.Description
		}
	}
	last := call.Messages[len(call.Messages)-1]
	if (n == 1) == (last.Role == "tool") {
		reject("wrong actual tool order")
		return
	}
	if role == "worker" {
		if !goal || !toolSet["apply_patch"] || (ordinary && strings.Contains(skillDescription, skillName)) || (!ordinary && !strings.Contains(skillDescription, skillName)) {
			reject("exact selected worker unavailable")
			return
		}
		if ordinary && p.study.compiled && n == 2 {
			n = 3
		} // patch is first call; reuse exact result check
		switch n {
		case 1:
			if ordinary && p.study.compiled {
				learned, ok := compiledProgressMode(call.Messages, p.study.progress)
				if !ok || len(blocks) != 0 {
					reject("ordinary formal Worker lacks explicit selected discovery data")
					return
				}
				p.mu.Lock()
				p.mode = learned
				p.mu.Unlock()
				learnSSE(w, role, n, "apply_patch", encode(map[string]string{"path": "recipe.txt", "mode": "create", "expected_sha256": "absent", "content": learned + "\n"}), "")
				return
			}
			if len(blocks) != 0 || strings.Contains(skillDescription, "MODE=--canonical-") {
				reject("material automatically exposed before actual load")
				return
			}
			for _, m := range call.Messages {
				if strings.Contains(m.Content, "MODE=--canonical-") || (p.study != nil && strings.Contains(m.Content, "--canonical-")) {
					reject("learned option injected before actual load")
					return
				}
			}
			if ordinary {
				learnSSE(w, role, n, "read_file", encode(map[string]any{"path": "fixture-cli", "offset": 0, "limit": p.study.sourceBytes}), "")
			} else {
				learnSSE(w, role, n, "skill", encode(map[string]string{"name": skillName}), "")
			}
			return
		case 2:
			if ordinary {
				learned, ok := matchedFormalSourceMode(last.Content, p.study)
				if !ok || len(blocks) != 0 {
					reject("ordinary arm lacks exact full script read")
					return
				}
				p.mu.Lock()
				p.mode = learned
				p.mu.Unlock()
				learnSSE(w, role, n, "apply_patch", encode(map[string]string{"path": "recipe.txt", "mode": "create", "expected_sha256": "absent", "content": learned + "\n"}), "")
				return
			}
			var receipt contract.ToolResult
			var actual []contract.SkillContent
			if len(blocks) != 1 {
				reject("no actual archived skill block")
				return
			}
			_, raw, ok := strings.Cut(blocks[0], "\n")
			if !ok || json.Unmarshal([]byte(raw), &actual) != nil || len(actual) != 1 || json.Unmarshal([]byte(last.Content), &receipt) != nil || !receipt.OK || receipt.Truncated || actual[0].Name != skillName || actual[0].Scope != "workspace" || actual[0].SHA256 != rawSHA || !contract.ValidEvidenceDigest(actual[0].SourceDigest) {
				reject("wrong exact loaded source")
				return
			}
			learned, ok := learnModeFromSkill(actual[0].Instructions)
			if !ok {
				reject("no learned external tool option from material")
				return
			}
			p.mu.Lock()
			p.mode = learned
			p.loaded = &actual[0]
			p.mu.Unlock()
			learnSSE(w, role, n, "apply_patch", encode(map[string]string{"path": "recipe.txt", "mode": "create", "expected_sha256": "absent", "content": learned + "\n"}), "")
			return
		case 3:
			var result contract.ToolResult
			var data struct {
				Path       string
				BeforeHash string `json:"before_hash"`
				AfterHash  string `json:"after_hash"`
			}
			if (ordinary && len(blocks) != 0 || !ordinary && len(blocks) != 1) || json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Truncated || result.SHA256 != goalMemorySHA(mode+"\n") || json.Unmarshal(result.Data, &data) != nil || data.Path != "recipe.txt" || data.BeforeHash != "absent" || data.AfterHash != result.SHA256 {
				reject("actual worker patch not matching material")
				return
			}
			answer := "已记录同一明确选用方式，等待固定独立程序及审查。"
			if p.study != nil {
				answer = "已记录实际可用参数，等待独立固定程序及审查。"
			}
			learnSSE(w, role, n, "", nil, answer)
			return
		}
	} else {
		if len(blocks) != 0 || len(toolSet) != 3 || !toolSet["read_file"] || !toolSet["list_files"] || !toolSet["search_text"] {
			reject("review inherited material or non-readonly tools")
			return
		}
		var frozen struct {
			TargetRunID     string                         `json:"target_run_id"`
			Criteria        []contract.AcceptanceCriterion `json:"criteria"`
			ProgramCriteria []contract.CriterionEvidence   `json:"program_criteria"`
			Artifacts       []struct {
				Path  string
				RunID string `json:"run_id"`
				Ref   contract.Ref
			}
		}
		if json.Unmarshal([]byte(reviewRaw), &frozen) != nil || frozen.TargetRunID == "" || len(frozen.Criteria) != 1 || !reflect.DeepEqual(frozen.Criteria[0], contract.AcceptanceCriterion{ID: criterion, Statement: statement, Required: true, Checks: []string{criterion}}) || len(frozen.ProgramCriteria) != 1 || frozen.ProgramCriteria[0].CriterionID != criterion || frozen.ProgramCriteria[0].Status != "passed" || len(frozen.ProgramCriteria[0].Checks) != 1 || frozen.ProgramCriteria[0].Checks[0].CheckID != criterion || frozen.ProgramCriteria[0].Checks[0].Status != "passed" {
			reject("independent review frozen program evidence mismatch")
			return
		}
		found := 0
		for _, artifact := range frozen.Artifacts {
			if artifact.Path == "recipe.txt" && artifact.RunID == frozen.TargetRunID && contract.ValidEvidenceDigest(artifact.Ref.SHA256) {
				found++
			}
		}
		if found != 1 {
			reject("review lacks one original artifact")
			return
		}
		p.mu.Lock()
		p.workerTarget = frozen.TargetRunID
		p.mu.Unlock()
		switch n {
		case 1:
			learnSSE(w, role, n, "read_file", encode(map[string]any{"path": "recipe.txt", "offset": 0, "limit": len(mode) + 1}), "")
			return
		case 2:
			var result contract.ToolResult
			var d struct {
				Path, Content string
				TotalBytes    int64 `json:"total_bytes"`
				Offset, Limit int64
			}
			if json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Truncated || result.SHA256 != goalMemorySHA(mode+"\n") || result.Bytes != int64(len(mode)+1) || json.Unmarshal(result.Data, &d) != nil || d.Path != "recipe.txt" || d.Content != mode+"\n" || d.TotalBytes != int64(len(mode)+1) || d.Offset != 0 || d.Limit < d.TotalBytes {
				reject("review did not independently read full original file")
				return
			}
			learnSSE(w, role, n, "", nil, `{"findings":[]}`)
			return
		}
	}
	reject("transfer request exceeds fixed phase budget")
}

// Call after the existing source proof, source adoption/revocation, and B88
// sibling standalone D test. The original B68 source proof is actual earlier
// App/CLI-equal evidence, not reconstructed from the target receipt.
func proveFormalReviewedSkillTransferE2E(t *testing.T, binary string, source app.TaskScope, approvedRaw string, sourceProof app.WorkspaceSkillCandidateSourceReview) {
	proveFormalReviewedSkillTransferVariant(t, binary, source, approvedRaw, sourceProof, nil)
}

func proveFormalReviewedSkillTransferVariant(t *testing.T, binary string, source app.TaskScope, approvedRaw string, sourceProof app.WorkspaceSkillCandidateSourceReview, variant *formalLearningVariant, afterAccepted ...func(*testing.T, app.TaskScope, app.AcceptedManualSkillReuseReceipt)) {
	spec := variant.value()
	t.Helper()
	if !sourceProof.ReviewOnly || sourceProof.Name != spec.Name || sourceProof.PackageFiles != 1 || sourceProof.PackageBytes != int64(len(approvedRaw)) || sourceProof.SkillSHA256 != goalMemorySHA(approvedRaw) || !contract.ValidEvidenceDigest(sourceProof.PackageDigest) {
		t.Fatal("no exact original B68 accepted author proof")
	}
	// The present-day B68 contract deliberately requires candidate availability
	// outside same-name discovery roots; after source adoption even disabled it
	// cannot provide purely historical evidence. Do not remove the source.
	qSource := app.WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: sourceProof.WorkspaceSkillCandidateInstallSelection, SourceTaskID: sourceProof.Source.TaskID, SourceTaskRevision: sourceProof.Source.TaskRevision, SourceCriterionID: sourceProof.Source.CriterionID}
	svc := app.Service{}
	if v, e := svc.ReviewWorkspaceSkillCandidateSource(t.Context(), source, qSource); (variant == nil && (e == nil || !reflect.DeepEqual(v, app.WorkspaceSkillCandidateSourceReview{}))) || (variant != nil && (e != nil || !reflect.DeepEqual(v, sourceProof))) {
		t.Fatal("anticipated existing current-candidate contract no longer distinguishes historical source; inspect product boundary")
	}
	t.Run(spec.TransferSubtest, func(t *testing.T) {
		temp := func() string {
			t.Helper()
			p, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			return p
		}
		home, workspace, state := temp(), temp(), temp()
		for key, val := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
			t.Setenv(key, val)
		}
		read := func(path string) []byte {
			t.Helper()
			b, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			return b
		}
		sourceCandidate := filepath.Join(source.Workspace, filepath.FromSlash(spec.Relative()))
		raw := read(sourceCandidate)
		if string(raw) != approvedRaw || !bytes.Equal(raw, []byte(formalLearningGit(t, source.Workspace, "show", "HEAD:"+spec.Relative()))) {
			t.Fatal("source no longer original accepted Git bytes")
		}
		sourceCLI := read(filepath.Join(source.Workspace, "fixture-cli"))
		sourceHead := formalLearningGit(t, source.Workspace, "rev-parse", "HEAD")
		sourceIndex := read(filepath.Join(source.Workspace, ".git", "index"))
		files := map[string][]byte{"fixture-cli": sourceCLI, spec.TransferFile: []byte(spec.TransferInput), "invalid-e.txt": []byte(transferInvalidInput), "verify-transfer": []byte(spec.TransferVerifier())}
		for path, body := range files {
			perm := os.FileMode(0600)
			if path == "fixture-cli" || path == "verify-transfer" {
				perm = 0700
			}
			if e := os.WriteFile(filepath.Join(workspace, path), body, perm); e != nil {
				t.Fatal(e)
			}
		}
		formalLearningGit(t, workspace, "init", "-q", "-b", "main", "--template=")
		formalLearningGit(t, workspace, "add", "--", "fixture-cli", spec.TransferFile, "invalid-e.txt", "verify-transfer")
		message := "fixture: freeze sibling E and independent program"
		if variant != nil {
			message = "fixture: freeze sibling H sample and independent program"
		}
		formalLearningGit(t, workspace, "commit", "-q", "-m", message)
		head, index := formalLearningGit(t, workspace, "rev-parse", "HEAD"), read(filepath.Join(workspace, ".git", "index"))
		assertFrozen := func() {
			t.Helper()
			for path, body := range files {
				if !bytes.Equal(read(filepath.Join(workspace, path)), body) || !bytes.Equal([]byte(formalLearningGit(t, workspace, "show", "HEAD:"+path)), body) {
					t.Fatal("target frozen verifier/input drift", path)
				}
			}
			if formalLearningGit(t, workspace, "rev-parse", "HEAD") != head || formalLearningGit(t, workspace, "diff", "HEAD", "--") != "" || formalLearningGit(t, workspace, "diff", "--cached", "HEAD", "--") != "" || !bytes.Equal(read(filepath.Join(workspace, ".git", "index")), index) {
				t.Fatal("target frozen tracked Git drift")
			}
			if !bytes.Equal(read(sourceCandidate), raw) || !bytes.Equal(read(filepath.Join(source.Workspace, "fixture-cli")), sourceCLI) || formalLearningGit(t, source.Workspace, "rev-parse", "HEAD") != sourceHead || !bytes.Equal(read(filepath.Join(source.Workspace, ".git", "index")), sourceIndex) {
				t.Fatal("source changed after separate target")
			}
		}
		assertFrozen()
		p := &formalTransferProvider{t: t, calls: map[string]int{}, rawSHA: sourceProof.SkillSHA256, transferVariant: variant}
		server := httptest.NewServer(http.HandlerFunc(p.serve))
		defer server.Close()
		cfgPath := filepath.Join(home, ".yifold", "config.yaml")
		cfgRaw := baseSignalConfig(server.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: " + spec.TransferCriterion + "\n      argv: [./verify-transfer]\n      cwd: .\n"
		if e := os.MkdirAll(filepath.Dir(cfgPath), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(cfgPath, []byte(cfgRaw), 0600); e != nil {
			t.Fatal(e)
		}
		cfg, e := config.Load(cfgPath, config.Overrides{})
		if e != nil || cfg.Provider.BaseURL != server.URL || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "ask" || cfg.Skills == nil || !cfg.Skills.Enabled {
			t.Fatal("wrong target config", e)
		}
		scope := app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}
		hash, e := app.WorkspaceHash(workspace, cfg)
		if e != nil || hash == sourceProof.WorkspaceHash {
			t.Fatal("target not distinct scope", e)
		}
		f := taskCLI{binary, workspace, state, cfgPath}
		management := func(want int, args ...string) []byte {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Dir = workspace
			cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			b, e := cmd.Output()
			code := 0
			if e != nil {
				var x *exec.ExitError
				if !errors.As(e, &x) {
					t.Fatal(e)
				}
				code = x.ExitCode()
			}
			if code != want || want != 0 && len(b) != 0 || want == 0 && stderr.Len() != 0 {
				t.Fatalf("target headless CLI exit=%d want=%d %s", code, want, stderr.String())
			}
			return b
		}
		type identity struct {
			Name   string `json:"name"`
			Digest string `json:"package_digest"`
			Files  int    `json:"package_files"`
			Bytes  int64  `json:"package_bytes"`
		}
		wantIdentity := identity{spec.Name, sourceProof.PackageDigest, 1, int64(len(raw))}
		var r identity
		if json.Unmarshal(management(0, "skills", "review-source", filepath.Dir(sourceCandidate), "--json"), &r) != nil || r != wantIdentity {
			t.Fatal("exact original package absent")
		}
		installed := filepath.Join(workspace, ".agent", "skills", spec.Name)
		status := func(disabled bool) {
			t.Helper()
			var v struct {
				identity
				Action, Scope, Status string
				Disabled              *bool
			}
			if json.Unmarshal(management(0, "skills", "status-reviewed", spec.Name, "--workspace", workspace, "--json"), &v) != nil || v.identity != wantIdentity || v.Action != "status-reviewed" || v.Scope != "workspace" || v.Status != "found" || v.Disabled == nil || *v.Disabled != disabled {
				t.Fatal("wrong explicit target state")
			}
		}
		currentAuthorHistory := proveAcceptedAuthorHistoryE2E(t, source, scope, sourceProof, management)
		proveAcceptedTransferInstallE2E(t, source, scope, cfgPath, currentAuthorHistory, management)
		status(true)
		num := func(v uint64) string { return strconv.FormatUint(v, 10) }
		created := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", spec.TransferGoal, "--accept", spec.TransferStatement, "--criterion-id", spec.TransferCriterion, "--check", spec.TransferCriterion))
		id := string(created.ID)
		plan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "5"))
		saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", id, "--task-revision", num(created.Revision), "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "5"))
		anchor := []string{id, "--task-revision", num(created.Revision), "--definition-revision", num(saved.Revision), "--plan-digest", plan.Digest}
		admission := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, f.run(t, 0, append([]string{"task", "plan-admission"}, anchor...)...))
		if admission.MaxModelRequests != 5 {
			t.Fatal("wrong target budget")
		}
		f.run(t, 0, append([]string{"task", "prepare-reviewed-plan"}, append(anchor, "--config-fingerprint", admission.ConfigFingerprint)...)...)
		prepared := f.get(t, created.ID)
		opts := app.PreparedTaskFirstStartOptions{Revision: prepared.Revision, WorkflowID: app.WorkflowID(prepared.WorkflowBinding.WorkflowID), DefinitionRevision: saved.Revision}
		previewArgs := preparedSkillArgs(created.ID, opts, spec.Name, wantIdentity.Digest)
		f.run(t, cli.ExitFailed, append([]string{"task", "review-prepared-skill"}, previewArgs...)...)
		management(0, "skills", "enable-reviewed", spec.Name, "--workspace", workspace, "--expect-package-digest", wantIdentity.Digest, "--json")
		status(false)
		if !bytes.Equal(read(filepath.Join(installed, "SKILL.md")), raw) {
			t.Fatal("target copy differs from original source")
		}
		review := twoRoundJSON[app.PreparedTaskSkillStartReview](t, f.run(t, 0, append([]string{"task", "review-prepared-skill"}, previewArgs...)...))
		if !review.ReviewOnly || review.TaskID != created.ID || review.PreparedRevision != opts.Revision || review.PackageDigest != wantIdentity.Digest || review.SkillSHA256 != sourceProof.SkillSHA256 || review.PackageBytes != sourceProof.PackageBytes || review.MaxModelRequests != 5 {
			t.Fatal("target original selected package review mismatch")
		}
		q := app.AcceptedManualSkillReuseQuery{WorkspaceHash: hash, TaskID: created.ID, TaskRevision: prepared.Revision, CriterionID: spec.TransferCriterion, Name: spec.Name, PackageDigest: wantIdentity.Digest}
		rejectPremature := func(view app.TaskView) {
			t.Helper()
			query := q
			query.TaskRevision = view.Revision
			if got, e := svc.ReadAcceptedManualSkillReuse(t.Context(), scope, query); e == nil || !reflect.DeepEqual(got, app.AcceptedManualSkillReuseReceipt{}) {
				t.Fatal("premature formal transfer evidence")
			}
		}
		rejectPremature(prepared)
		if counts, _, _, _ := p.facts(); len(counts) != 0 {
			t.Fatal("model dispatch before start")
		}
		recipePath := filepath.Join(workspace, "recipe.txt")
		f.run(t, cli.ExitApproval, append(append([]string{"task", "start-prepared-with-skill"}, previewArgs...), "--expect-review-digest", review.ReviewDigest)...)
		workerPending := f.get(t, created.ID)
		rejectPremature(workerPending)
		if workerPending.Workflow == nil || workerPending.Workflow.PendingApproval == nil || workerPending.Workflow.ResumeIndex != 0 {
			t.Fatal("missing actual Worker Ask")
		}
		workerRun := workerPending.Workflow.PendingApproval.RunID
		counts, mode, _, loaded := p.facts()
		if !reflect.DeepEqual(counts, map[string]int{"worker": 2}) || loaded == nil || loaded.SHA256 != sourceProof.SkillSHA256 || !learnModePattern.MatchString(mode) {
			t.Fatal("actual selected material missing")
		}
		if _, e := os.Lstat(recipePath); !os.IsNotExist(e) {
			t.Fatal("Worker wrote before explicit approval")
		}
		assertAsk := func(view app.TaskView, stage int, tool string) {
			t.Helper()
			w := view.Workflow
			if w == nil || w.PendingApproval == nil || w.ResumeIndex != stage {
				t.Fatal("missing exact original Ask")
			}
			ask := w.PendingApproval
			v, e := svc.Inspect(t.Context(), workspace, state, cfg, ask.RunID, true)
			if e != nil {
				t.Fatal(e)
			}
			found, asked := 0, 0
			for _, ev := range v.Events {
				if ev.OperationID == nil || *ev.OperationID != ask.OperationID {
					continue
				}
				if ev.Type == domain.EventOperationStarted || ev.Type == domain.EventOperationSucceeded {
					t.Fatal("actual op started before own consent")
				}
				if ev.Type == domain.EventApprovalRequested {
					asked++
				}
				if ev.Type != domain.EventToolCallProposed && ev.Type != domain.EventVerificationCommandProposed {
					continue
				}
				var x struct {
					ToolName     string          `json:"tool_name"`
					CommandIndex *int            `json:"command_index"`
					Arguments    json.RawMessage `json:"arguments"`
				}
				if json.Unmarshal(ev.Payload, &x) != nil ||
					(stage == 0 && (ev.Type != domain.EventToolCallProposed || x.ToolName != tool)) ||
					(stage == 1 && (ev.Type != domain.EventVerificationCommandProposed || x.CommandIndex == nil || *x.CommandIndex != 0)) {
					t.Fatal("unexpected original proposal type or fixed command index")
				}
				if stage == 0 {
					var patch struct {
						Path, Mode, Content string
						Expected            string `json:"expected_sha256"`
					}
					if json.Unmarshal(x.Arguments, &patch) != nil || patch.Path != "recipe.txt" || patch.Mode != "create" || patch.Expected != "absent" || patch.Content != mode+"\n" {
						t.Fatal("wrong original recipe patch")
					}
				} else {
					var a contract.ExecArguments
					if json.Unmarshal(x.Arguments, &a) != nil || !reflect.DeepEqual(a.Argv, []string{"./verify-transfer"}) || a.CWD != "." || len(a.Env) != 0 || len(a.EnvRefs) != 0 {
						t.Fatal("wrong fixed Program")
					}
				}
				found++
			}
			if found != 1 || asked != 1 {
				t.Fatal("approval not exact unique")
			}
		}
		assertAsk(workerPending, 0, "apply_patch")
		f.approve(t, workerPending, cli.ExitApproval)
		programPending := f.get(t, created.ID)
		rejectPremature(programPending)
		assertAsk(programPending, 1, "exec_command")
		programRun := programPending.Workflow.PendingApproval.RunID
		if programRun == workerRun || string(read(recipePath)) != mode+"\n" {
			t.Fatal("Program not independent of original Worker")
		}
		f.approve(t, programPending, 0)
		gate := f.get(t, created.ID)
		rejectPremature(gate)
		if gate.Workflow == nil || gate.Workflow.Phase != "waiting_human" || gate.State != task.Active || gate.Completion != nil || gate.Workflow.Verification == nil || gate.Workflow.Verification.Evaluation.Verdict != contract.VerdictPassed {
			t.Fatal("formal target did not reach independent human gate")
		}
		report := gate.Workflow.Verification
		counts, _, workerTarget, _ := p.facts()
		if !reflect.DeepEqual(counts, map[string]int{"worker": 3, "review": 2}) || workerTarget != string(workerRun) || report.WorkerRunID != workerRun || report.ProgramRunID != programRun || report.ReviewRunID == "" || report.ReviewRunID == workerRun || report.ReviewRunID == programRun {
			t.Fatal("target independent Run identity mismatch")
		}
		histories := map[domain.RunID][]domain.Event{}
		approvals, programPass, workerLoad, reviewRead := 0, 0, 0, 0
		for _, run := range []domain.RunID{workerRun, programRun, report.ReviewRunID} {
			v, e := svc.Inspect(t.Context(), workspace, state, cfg, run, true)
			if e != nil || v.Projection.State != domain.RunCompleted {
				t.Fatal("target actual terminal run missing", e)
			}
			histories[run] = v.Events
			for _, event := range v.Events {
				if event.Type == domain.EventApprovalGranted {
					approvals++
				}
				if event.Type != domain.EventOperationSucceeded {
					continue
				}
				var x struct {
					ToolName string              `json:"tool_name"`
					Result   contract.ToolResult `json:"result"`
				}
				if json.Unmarshal(event.Payload, &x) != nil || !x.Result.OK {
					t.Fatal("invalid actual tool result")
				}
				if run == programRun {
					var ex learnExecResult
					if x.ToolName != "exec_command" || json.Unmarshal(x.Result.Data, &ex) != nil || !reflect.DeepEqual(ex.Argv, []string{"./verify-transfer"}) || ex.ExitCode != 0 || ex.OutputCapped || x.Result.Truncated || ex.Stdout != spec.TransferProgramOutput {
						t.Fatal("fixed independent Program actual E and bad-input evidence mismatch")
					}
					programPass++
				}
				if run == workerRun && x.ToolName == "skill" {
					var actual contract.SkillContent
					if json.Unmarshal(x.Result.Data, &actual) != nil || !reflect.DeepEqual(actual, *loaded) {
						t.Fatal("wrong actual archived target skill")
					}
					workerLoad++
				}
				if run == report.ReviewRunID && x.ToolName == "read_file" {
					var out struct {
						Path, Content string
						TotalBytes    int64 `json:"total_bytes"`
						Offset        int64
					}
					if json.Unmarshal(x.Result.Data, &out) != nil || out.Path != "recipe.txt" || out.Content != mode+"\n" || out.TotalBytes != int64(len(mode)+1) || out.Offset != 0 || x.Result.Truncated {
						t.Fatal("independent review did not read actual recipe")
					}
					reviewRead++
				}
			}
		}
		if approvals != 2 || programPass != 1 || workerLoad != 1 || reviewRead != 1 {
			t.Fatal("target actual gates and evidence mismatch", approvals, programPass, workerLoad, reviewRead)
		}
		reason := "independent fixed E Program and Review accepted"
		if variant != nil {
			reason = "independent fixed H-three Program and Review accepted"
		}
		f.run(t, 0, "workflow", "approve", gate.Workflow.WorkflowID, "accept", "--seq", num(gate.Workflow.Sequence), "--reason", reason)
		approved := f.get(t, created.ID)
		rejectPremature(approved)
		f.run(t, 0, "task", "complete", id, "--revision", num(approved.Revision), "--run", string(report.ReviewRunID))
		complete := f.get(t, created.ID)
		q.TaskRevision = complete.Revision
		if complete.State != task.Completed || complete.Completion == nil {
			t.Fatal("not genuinely accepted")
		}
		receipt, e := svc.ReadAcceptedManualSkillReuse(t.Context(), scope, q)
		if e != nil || !receipt.HistoricalOnly || !receipt.EffectNotMeasured || receipt.Source.TaskID != created.ID || receipt.Source.TaskRevision != complete.Revision || receipt.Source.WorkspaceHash != hash || receipt.Source.CriterionID != spec.TransferCriterion || receipt.Name != sourceProof.Name || receipt.PackageDigest != sourceProof.PackageDigest || receipt.PackageBytes != sourceProof.PackageBytes || receipt.SkillSHA256 != sourceProof.SkillSHA256 || receipt.WorkerRunID != workerRun || receipt.ProgramRunID != programRun || receipt.Source.ReviewRunID != string(report.ReviewRunID) || !reflect.DeepEqual(receipt.CheckIDs, []string{spec.TransferCriterion}) {
			t.Fatal("actual accepted target proof does not match exact original author package", e)
		}
		seen := map[string]bool{}
		for _, run := range []string{string(sourceProof.WorkerRunID), string(sourceProof.ProgramRunID), sourceProof.Source.ReviewRunID, string(receipt.WorkerRunID), string(receipt.ProgramRunID), receipt.Source.ReviewRunID} {
			if run == "" || seen[run] {
				t.Fatal("not six independent original Runs")
			}
			seen[run] = true
		}
		coldArgs := []string{"skills", "review-accepted-reuse", q.Name, "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", hash, "--expect-package-digest", q.PackageDigest, "--task-id", id, "--task-revision", num(q.TaskRevision), "--criterion-id", q.CriterionID, "--json"}
		cold := func() {
			t.Helper()
			var v app.AcceptedManualSkillReuseReceipt
			raw := management(0, coldArgs...)
			if bytes.Count(raw, []byte("\n")) != 1 || json.Unmarshal(raw, &v) != nil || !reflect.DeepEqual(v, receipt) {
				t.Fatal("historical target CLI mismatch")
			}
			for _, private := range []string{source.Workspace, workspace, home, state, mode, approvedRaw, "e2e-task-fixture"} {
				if strings.Contains(string(raw), private) {
					t.Fatal("historical target CLI raw/private data")
				}
			}
		}
		cold()
		// Explicit local target revocation; deletion only of these owned synthetic
		// fixture files after revocation proves history does not depend on the current package.
		if variant == nil {
			management(0, "skills", "disable-reviewed", spec.Name, "--workspace", workspace, "--expect-workspace-hash", hash, "--expect-package-digest", q.PackageDigest, "--package-files", "1", "--package-bytes", strconv.FormatInt(sourceProof.PackageBytes, 10), "--json")
			status(true)
			cold()
			for _, path := range []string{filepath.Join(installed, ".yifold-disabled"), filepath.Join(installed, "SKILL.md"), installed} {
				if e := os.Remove(path); e != nil {
					t.Fatal(e)
				}
			}
			management(cli.ExitFailed, "skills", "status-reviewed", spec.Name, "--workspace", workspace, "--json")
		} else {
			status(false)
		} // new version remains enabled until isolated TempDir cleanup
		cold()
		if fresh, e := svc.ReadAcceptedManualSkillReuse(t.Context(), scope, q); e != nil || !reflect.DeepEqual(fresh, receipt) {
			t.Fatal("target history changed after removal", e)
		}
		proveAcceptedSkillTransferHistoricalE2E(t, source, scope, sourceProof, receipt, management)
		for run, events := range histories {
			v, e := svc.Inspect(t.Context(), workspace, state, cfg, run, true)
			if e != nil || !reflect.DeepEqual(v.Events, events) {
				t.Fatal("target original run history drift")
			}
		}
		if !reflect.DeepEqual(f.get(t, created.ID), complete) {
			t.Fatal("target original accepted Task changed")
		}
		if n, _, _, _ := p.facts(); !reflect.DeepEqual(n, counts) {
			t.Fatal("cold/management triggered model calls")
		}
		assertFrozen()
		if variant != nil {
			t.Logf("actual accepted new author %s -> independent accepted target %s, exact package %s, 6 original Runs; fixed Program H-three+bad, 2 tool and 2 human gates, Worker3/Review2 physical local substitutes; new target still enabled, source uninstalled; no causal claim", sourceProof.Source.TaskID, receipt.Source.TaskID, receipt.PackageDigest)
		} else {
			t.Logf("actual accepted source %s -> actual sibling accepted target %s via same package %s; 6 distinct Runs, target Worker3/Review2 local mock requests, exact 2 tool approvals and two human acceptance gates, fixed Program E+invalid, historical target after removal; original B68 source unavailable after adoption (current-package proof only), no causal or effect comparison", sourceProof.Source.TaskID, receipt.Source.TaskID, receipt.PackageDigest)
		}
		if len(afterAccepted) == 1 {
			afterAccepted[0](t, scope, receipt)
		} else if len(afterAccepted) != 0 {
			t.Fatal("expected one explicit accepted-history fixture hook")
		}
	})
}
