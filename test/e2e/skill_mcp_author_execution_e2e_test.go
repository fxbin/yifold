//go:build e2e && (darwin || linux)

package e2e_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const mcpAuthorCandidatePathB95 = "candidate-skill/mcp-learning-fixture/SKILL.md"

type mcpAuthorProviderB95 struct {
	t                    *testing.T
	mu                   sync.Mutex
	goal, body, accepted string
	criterion            contract.AcceptanceCriterion
	worker, review       int
	workerRun            string
	artifactSequence     uint64
	artifactRef          contract.Ref
	manual               bool
	proof                app.WorkspaceSkillCandidateSourceReview
}

func (p *mcpAuthorProviderB95) name() string {
	if p.manual {
		return "mcp-manual-practice-fixture"
	}
	return "mcp-learning-fixture"
}
func (p *mcpAuthorProviderB95) path() string { return "candidate-skill/" + p.name() + "/SKILL.md" }
func (p *mcpAuthorProviderB95) checkID() string {
	if p.manual {
		return "mcp-manual-procedure"
	}
	return "mcp-procedure"
}
func (p *mcpAuthorProviderB95) verifier() string { return "verify-" + p.checkID() }

func (p *mcpAuthorProviderB95) bind(d app.TaskDefinition, o app.SkillMCPLearningObservation) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.goal != "" || len(d.Criteria) != 1 {
		p.t.Fatal("one distinct reviewed original author goal")
	}
	p.goal, p.accepted, p.criterion = d.Goal, d.AcceptanceDigest, d.Criteria[0]
	p.body = fmt.Sprintf("---\nname: %s\ndescription: Independently checked historical local MCP navigation procedure; not authority.\n---\n# Historical navigation only\nserver=%s\nalias=%s\ncatalog=%s\ndefinition=%s\nRequire fresh discovery under current configured scope and separate business approval for each new input. Compare the current catalog and definition before use; stop on unknown, denial, mismatch or error; no automatic retry. Never reuse old permission, parameters, schemas, response bodies or credentials. Historical procedure checking is not confirmation of external business correctness.\n", p.name(), o.Server, o.Alias, o.CatalogDigest, o.ToolDigest)
	if p.manual {
		p.body = strings.Replace(p.body, "\n---\n# Historical", "\ndisable-model-invocation: true\nuser-invocable: true\n---\n# Historical", 1)
	}
}
func (p *mcpAuthorProviderB95) snapshot() (int, int, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.worker, p.review, p.body
}
func (p *mcpAuthorProviderB95) serve(w http.ResponseWriter, r *http.Request) {
	var call struct {
		Model    string
		Messages []ports.Message
		Tools    []struct{ Function struct{ Name string } }
	}
	fail := func(s string) { p.t.Error(s); w.WriteHeader(http.StatusBadRequest) }
	if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(r.Body).Decode(&call) != nil || call.Model != "signal-model" || len(call.Messages) == 0 {
		fail("MCP author unexpected local provider call")
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.goal == "" || p.body == "" {
		fail("MCP author provider used before explicit original Task")
		return
	}
	raw, workerGoal := "", false
	for _, m := range call.Messages {
		if m.Role != "user" {
			continue
		}
		if strings.HasPrefix(m.Content, "以下技能说明来自此前已成功写入 Journal 的外部内容快照。") {
			fail("uninstalled candidate loaded")
			return
		}
		if strings.Contains(m.Content, p.goal) {
			workerGoal = true
		}
		if _, tail, ok := strings.Cut(m.Content, "冻结验证上下文：\n"); ok {
			v, _, ok := strings.Cut(tail, "\n仅输出")
			if !ok || raw != "" {
				fail("wrong independent review context")
				return
			}
			raw = v
		}
	}
	available := map[string]bool{}
	for _, tool := range call.Tools {
		name := tool.Function.Name
		if available[name] || name == "mcp_discover" || name == "tool_search" || strings.HasPrefix(name, "mcp__") {
			fail("raw MCP capability available in separate author")
			return
		}
		available[name] = true
	}
	role, n := "worker", 0
	if raw == "" {
		if !workerGoal || !available["apply_patch"] {
			fail("original author goal missing")
			return
		}
		p.worker++
		n = p.worker
	} else {
		role = "review"
		p.review++
		n = p.review
		var x struct {
			TargetRunID      string `json:"target_run_id"`
			TerminalSequence uint64 `json:"terminal_sequence"`
			AcceptanceDigest string `json:"acceptance_digest"`
			Criteria         []contract.AcceptanceCriterion
			ProgramCriteria  []contract.CriterionEvidence `json:"program_criteria"`
			Artifacts        []struct {
				Path          string
				RunID         string           `json:"run_id"`
				EventSequence uint64           `json:"event_sequence"`
				EventType     domain.EventType `json:"event_type"`
				Ref           contract.Ref
			}
		}
		if json.Unmarshal([]byte(raw), &x) != nil || p.worker != 2 || x.TargetRunID == "" || x.TerminalSequence == 0 || x.AcceptanceDigest != p.accepted || !reflect.DeepEqual(x.Criteria, []contract.AcceptanceCriterion{p.criterion}) || len(x.ProgramCriteria) != 1 || len(available) != 3 || !available["read_file"] || !available["list_files"] || !available["search_text"] {
			fail("actual independent Program/Review context invalid")
			return
		}
		row := x.ProgramCriteria[0]
		if row.CriterionID != p.criterion.ID || row.Status != "passed" || len(row.Checks) != 1 || row.Checks[0].CheckID != p.criterion.ID || row.Checks[0].Status != "passed" {
			fail("fixed check not actually passed")
			return
		}
		found := 0
		for _, a := range x.Artifacts {
			if a.Path == p.path() && a.RunID == x.TargetRunID && a.EventSequence > 0 && a.EventType == domain.EventOperationSucceeded && contract.ValidEvidenceDigest(a.Ref.SHA256) && a.Ref.Bytes > 0 {
				found++
				if p.workerRun != "" && (p.workerRun != x.TargetRunID || p.artifactSequence != a.EventSequence || p.artifactRef != a.Ref) {
					fail("original artifact changed")
					return
				}
				p.workerRun, p.artifactSequence, p.artifactRef = x.TargetRunID, a.EventSequence, a.Ref
			}
		}
		if found != 1 {
			fail("original single candidate patch proof missing")
			return
		}
	}
	last := call.Messages[len(call.Messages)-1]
	if (n == 1) == (last.Role == "tool") {
		fail("actual original tool sequence mismatch")
		return
	}
	switch {
	case role == "worker" && n == 1:
		learnSSE(w, role, n, "apply_patch", encode(map[string]string{"path": p.path(), "mode": "create", "expected_sha256": "absent", "content": p.body}), "")
	case role == "worker" && n == 2:
		var x contract.ToolResult
		var data struct {
			Path       string
			BeforeHash string `json:"before_hash"`
			AfterHash  string `json:"after_hash"`
		}
		if json.Unmarshal([]byte(last.Content), &x) != nil || !x.OK || x.Truncated || x.SHA256 != goalMemorySHA(p.body) || json.Unmarshal(x.Data, &data) != nil || data.Path != p.path() || data.BeforeHash != "absent" || data.AfterHash != x.SHA256 {
			fail(fmt.Sprintf("actual candidate patch proof missing: ok=%t code=%s truncated=%t sha=%s expected=%s path=%q before=%s after=%s bytes=%d", x.OK, x.Code, x.Truncated, x.SHA256, goalMemorySHA(p.body), data.Path, data.BeforeHash, data.AfterHash, x.Bytes))
			return
		}
		learnSSE(w, role, n, "", nil, "仅创建未安装的候选说明；等待独立检查。")
	case role == "review" && n == 1:
		learnSSE(w, role, n, "read_file", encode(map[string]any{"path": p.path(), "offset": 0, "limit": len(p.body)}), "")
	case role == "review" && n == 2:
		var x contract.ToolResult
		var data struct {
			Path, Content string
			TotalBytes    int64 `json:"total_bytes"`
			Offset, Limit int64
		}
		if json.Unmarshal([]byte(last.Content), &x) != nil || !x.OK || x.Truncated || x.SHA256 != goalMemorySHA(p.body) || x.Bytes != int64(len(p.body)) || json.Unmarshal(x.Data, &data) != nil || data.Path != p.path() || data.Content != p.body || data.Offset != 0 || data.Limit < data.TotalBytes || data.TotalBytes != int64(len(p.body)) {
			fail("actual full independent read not proved")
			return
		}
		learnSSE(w, role, n, "", nil, `{"findings":[]}`)
	default:
		fail("unexpected extra author model request")
	}
}

// Extends the exact previously reviewed and prepared original Task; never uses
// the original historical source MCP provider or its permission.
func proveMCPAuthorExecutionB95(t *testing.T, f taskCLI, created app.SkillAuthorCreateObservation, plan app.TaskPlan, prepared app.SkillAuthorPlanObservation, p *mcpAuthorProviderB95) {
	t.Helper()
	ctx := t.Context()
	svc := app.Service{}
	cfg, e := config.Load(f.config, config.Overrides{})
	if e != nil || cfg.MCP != nil {
		t.Fatal("author must remain independent of MCP", e)
	}
	scope := app.TaskScope{Workspace: f.workspace, StateDir: f.state, Config: cfg}
	id := string(created.TaskID)
	num := func(n uint64) string { return strconv.FormatUint(n, 10) }
	bodyPath := filepath.Join(f.workspace, filepath.FromSlash(p.path()))
	requireAbsent := func() {
		t.Helper()
		if _, e := os.Lstat(bodyPath); !os.IsNotExist(e) {
			t.Fatal("candidate no longer absent", e)
		}
	}
	requireAbsent()
	if prepared.Current == nil || prepared.Current.WorkflowBinding == nil || prepared.Current.WorkflowBinding.Attached || prepared.Current.ID != created.TaskID || prepared.Current.WorkflowBinding.MaxModelRequests != 4 {
		t.Fatal("need exact original prepared binding")
	}
	b := prepared.Current.WorkflowBinding
	anchor := []string{id, "--task-revision", num(b.AuthorizedRevision), "--definition-revision", num(b.DefinitionRevision), "--plan-digest", plan.Digest, "--config-fingerprint", b.ConfigFingerprint}
	run := func(want int, a []string) {
		t.Helper()
		f.run(t, want, append([]string{"task", "run-reviewed-plan"}, a...)...)
	}
	wrong := append([]string{}, anchor...)
	wrong[8] = "sha256:" + strings.Repeat("e", 64)
	run(cli.ExitUsage, wrong) // Existing CLI maps frozen configuration mismatch to usage; no provider.
	wrong = append([]string{}, anchor...)
	wrong[6] = "sha256:" + strings.Repeat("f", 64)
	run(cli.ExitFailed, wrong)
	if a, b, _ := p.snapshot(); a != 0 || b != 0 {
		t.Fatal("wrong admission reached provider")
	}
	requireAbsent()
	// Explicit isolated operator setup: the existing single-file patch tool does
	// not create parent directories. Keep the reviewed cap=4 and author body
	// absent; do not imply automatic directory creation or enlarge authority.
	parent := filepath.Join(f.workspace, "candidate-skill")
	target := filepath.Dir(bodyPath)
	dirs := []string{parent, target}
	if p.manual {
		if fi, err := os.Lstat(parent); err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			t.Fatal("previous author parent must remain physical", err)
		}
		dirs = []string{target}
	}
	for _, dir := range dirs {
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Fatalf("original author destination not absent: %v", err)
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	preparedDir, e := os.Lstat(target)
	if e != nil || !preparedDir.IsDir() || preparedDir.Mode().Perm() != 0700 {
		t.Fatal("explicit empty directory preparation missing", e)
	}
	requireAbsent()
	run(cli.ExitApproval, anchor)
	w := f.get(t, created.TaskID)
	if w.Workflow == nil || w.Workflow.ResumeIndex != 0 || w.Workflow.PendingApproval == nil {
		t.Fatal("missing original patch approval")
	}
	workerRun := w.Workflow.PendingApproval.RunID
	workerOp := w.Workflow.PendingApproval.OperationID
	requireAbsent()
	f.approve(t, w, cli.ExitApproval)
	w = f.get(t, created.TaskID)
	if w.Workflow == nil || w.Workflow.ResumeIndex != 1 || w.Workflow.PendingApproval == nil {
		t.Fatal("missing original fixed Program approval")
	}
	programRun := w.Workflow.PendingApproval.RunID
	programOp := w.Workflow.PendingApproval.OperationID
	raw, e := os.ReadFile(bodyPath)
	a, bn, body := p.snapshot()
	if e != nil || string(raw) != body || a != 2 || bn != 0 {
		t.Fatal("candidate before Program not actual", e)
	}
	currentDir, e := os.Lstat(target)
	if e != nil || !os.SameFile(preparedDir, currentDir) {
		t.Fatal("original explicitly prepared directory drifted", e)
	}
	file, e := os.Lstat(bodyPath)
	if e != nil || !file.Mode().IsRegular() || file.Mode().Perm()&0111 != 0 {
		t.Fatal("must be uninstalled non-executable candidate")
	}
	// Test same fixed script bytes on a separate test-owned bad fixture. This is
	// not a second Program in the author Run nor a mutation of its accepted file.
	verifier, e := os.ReadFile(filepath.Join(f.workspace, p.verifier()))
	if e != nil {
		t.Fatal(e)
	}
	badRoot := t.TempDir()
	badPath := filepath.Join(badRoot, filepath.FromSlash(p.path()))
	if e = os.MkdirAll(filepath.Dir(badPath), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(badPath, []byte(body+"\nsynthetic-sample\n"), 0600); e != nil {
		t.Fatal(e)
	}
	checkPath := filepath.Join(badRoot, p.verifier())
	if e = os.WriteFile(checkPath, verifier, 0700); e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(ctx, checkPath)
	cmd.Dir = badRoot
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	var exitErr *exec.ExitError
	if e = cmd.Run(); !errors.As(e, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("fixed Program did not reject forbidden historical datum with exact exit 1: %v", e)
	}
	f.approve(t, w, cli.ExitOK)
	review := f.get(t, created.TaskID)
	if review.Workflow == nil || review.Workflow.Phase != "waiting_human" || review.Workflow.Verification == nil || review.Completion != nil || review.Workflow.Finished {
		t.Fatal("independent human gate missing")
	}
	report := review.Workflow.Verification
	if report.WorkerRunID != workerRun || report.ProgramRunID != programRun || report.ReviewRunID == "" || report.ReviewRunID == workerRun || report.ReviewRunID == programRun || report.Evaluation.Verdict != contract.VerdictPassed || report.Evaluation.AcceptanceDigest != created.Current.Definition.AcceptanceDigest {
		t.Fatal("original three independent Runs missing")
	}
	if len(review.Workflow.Steps) != 4 || len(review.Workflow.Steps[3].Attempts) != 0 {
		t.Fatal("premature human accept")
	}
	inspect := func(run domain.RunID) app.InspectResult {
		t.Helper()
		x, e := svc.Inspect(ctx, f.workspace, f.state, cfg, run, true)
		if e != nil || x.Projection.ID != run || x.Projection.State != domain.RunCompleted {
			t.Fatal("original Run terminal missing", e)
		}
		return x
	}
	wi, pi, ri := inspect(workerRun), inspect(programRun), inspect(report.ReviewRunID)
	for i, run := range []domain.RunID{workerRun, programRun, report.ReviewRunID} {
		s := review.Workflow.Steps[i]
		if s.RunID != run || len(s.Attempts) != 1 || s.Attempts[0].Terminal == nil || s.State != "succeeded" {
			t.Fatal("new attempt/incorrect terminal")
		}
	}
	modelCount := func(x app.InspectResult) int {
		n := 0
		for _, ev := range x.Events {
			if ev.Type == domain.EventModelRequestStarted {
				n++
			}
		}
		return n
	}
	if modelCount(wi) != 2 || modelCount(pi) != 0 || modelCount(ri) != 2 || !pi.Projection.VerificationSucceeded {
		t.Fatal("unexpected request or Program")
	}
	checkEvent := func(x app.InspectResult, op domain.OperationID, name string) int {
		n := 0
		for _, ev := range x.Events {
			if ev.Type != domain.EventOperationSucceeded {
				continue
			}
			var v struct {
				ToolName string `json:"tool_name"`
				Result   contract.ToolResult
			}
			if json.Unmarshal(ev.Payload, &v) != nil || v.ToolName != name || !v.Result.OK || (op != "" && (ev.OperationID == nil || *ev.OperationID != op)) {
				t.Fatal("unexpected actual effect", name)
			}
			if name == "apply_patch" || name == "read_file" {
				if v.Result.SHA256 != goalMemorySHA(body) {
					t.Fatal("wrong actual candidate SHA")
				}
			}
			if name == "exec_command" {
				var x learnExecResult
				if json.Unmarshal(v.Result.Data, &x) != nil || x.ExitCode != 0 || x.OutputCapped || !reflect.DeepEqual(x.Argv, []string{"./" + p.verifier()}) {
					t.Fatal("actual fixed Program not proved")
				}
			}
			n++
		}
		return n
	}
	if checkEvent(wi, workerOp, "apply_patch") != 1 || checkEvent(pi, programOp, "exec_command") != 1 || checkEvent(ri, "", "read_file") != 1 {
		t.Fatal("actual original one-shot witness missing")
	}
	complete := func(want int, rev uint64, run domain.RunID) {
		f.run(t, want, "task", "complete", id, "--revision", num(rev), "--run", string(run))
	}
	complete(cli.ExitFailed, review.Revision, report.ReviewRunID)
	f.run(t, 0, "workflow", "approve", review.Workflow.WorkflowID, "accept", "--seq", num(review.Workflow.Sequence), "--reason", "explicit synthetic procedure review")
	approved := f.get(t, created.TaskID)
	if approved.State != task.Active || approved.Completion != nil || approved.Workflow == nil || !approved.Workflow.Finished {
		t.Fatal("Workflow silently accepted Task")
	}
	complete(cli.ExitFailed, approved.Revision, programRun)
	complete(0, approved.Revision, report.ReviewRunID)
	result := f.get(t, created.TaskID)
	if result.State != task.Completed || result.Completion == nil || result.Completion.RunID != report.ReviewRunID || result.ID != created.TaskID {
		t.Fatal("original author Task not accepted")
	}
	packageView, e := svc.ReviewWorkspaceSkillCandidate(ctx, f.workspace, cfg, p.name())
	if e != nil || !packageView.ReviewOnly || packageView.PackageFiles != 1 {
		t.Fatal("uninstalled candidate package proof missing", e)
	}
	q := app.WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: app.WorkspaceSkillCandidateInstallSelection{WorkspaceHash: packageView.WorkspaceHash, Name: packageView.Name, PackageDigest: packageView.PackageDigest, PackageFiles: packageView.PackageFiles, PackageBytes: packageView.PackageBytes}, SourceTaskID: result.ID, SourceTaskRevision: result.Revision, SourceCriterionID: p.checkID()}
	proof, e := svc.ReviewWorkspaceSkillCandidateSource(ctx, scope, q)
	if e != nil || !proof.ReviewOnly || proof.SkillSHA256 != goalMemorySHA(body) || proof.WorkerRunID != workerRun || proof.ProgramRunID != programRun {
		t.Fatal("actual accepted author provenance absent", e)
	}
	if a, b, _ := p.snapshot(); a != 2 || b != 2 {
		t.Fatal("extra physical local model request")
	}
	if !reflect.DeepEqual(inspect(report.ReviewRunID).Events, ri.Events) {
		t.Fatal("acceptance rewrote original review")
	}
	p.proof = proof
	t.Logf("original independent MCP author Task %s actually accepted; candidate %s source hash %s, fixed Program invalid local sample rejected, one patch two tool and two human gates, 2+2 local model substitutes; candidate procedure only, no install, no live capability claim", result.ID, proof.PackageDigest, proof.SkillSHA256)
}
