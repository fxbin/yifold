//go:build e2e && (darwin || linux)

// [INPUT]: 精确审核并显式启用的本机手动技能、独立准备Task和合成环回替身。
// [OUTPUT]: 原Worker实际加载/文件审批、独立固定程序/审查以及两层原人工验收。
// [POS]: 不把普通Task目标文字当技能授权；无真实模型、网络、用户资料或Git交付能力宣称。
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
	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

const (
	preparedSkillName      = "fixture-selected-answer"
	preparedSkillDecoy     = "fixture-unselected-answer"
	preparedSkillGoal      = "请按本次显式选用的技能写入 answer.txt，再由固定程序与独立审查验收。"
	preparedSkillCriterion = "answer-behavior"
	preparedSkillStatement = "准确写入已选规则产生的单行答案，固定程序须通过。"
)

type preparedSkillProvider struct {
	t                     *testing.T
	mu                    sync.Mutex
	phase, rawSHA, answer string
	calls                 map[string]int
	loaded                *contract.SkillContent
	workerTarget          string
}

func (p *preparedSkillProvider) counts() map[string]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]int{}
	for k, v := range p.calls {
		out[k] = v
	}
	return out
}
func (p *preparedSkillProvider) serve(w http.ResponseWriter, r *http.Request) {
	var call struct {
		Model    string          `json:"model"`
		Messages []ports.Message `json:"messages"`
		Tools    []struct {
			Function struct{ Name, Description string }
		} `json:"tools"`
	}
	reject := func(reason string) { p.t.Error(reason); w.WriteHeader(http.StatusBadRequest) }
	if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(r.Body).Decode(&call) != nil || call.Model != "signal-model" || len(call.Messages) == 0 {
		reject("unexpected local generated request")
		return
	}
	p.mu.Lock()
	phase, rawSHA, answer := p.phase, p.rawSHA, p.answer
	p.mu.Unlock()
	reviewRaw, goal, blocks := "", false, []string{}
	for _, m := range call.Messages {
		if m.Role != "user" {
			continue
		}
		goal = goal || strings.Contains(m.Content, preparedSkillGoal)
		if _, fragment, ok := strings.Cut(m.Content, "冻结验证上下文：\n"); ok {
			reviewRaw, _, _ = strings.Cut(fragment, "\n仅输出")
		}
		if strings.HasPrefix(m.Content, "以下技能说明来自此前已成功写入 Journal 的外部内容快照。") {
			blocks = append(blocks, m.Content)
		}
	}
	role := "worker"
	if phase == "ordinary" {
		role = "ordinary"
	} else if reviewRaw != "" {
		role = "review"
	} else if phase != "selected" {
		p.mu.Lock()
		p.calls["unexpected_before_selection"]++
		p.mu.Unlock()
		reject("unexpected dispatch before explicit selection")
		return
	}
	p.mu.Lock()
	p.calls[role]++
	n := p.calls[role]
	p.mu.Unlock()
	toolsSeen := map[string]bool{}
	skillDescription := ""
	for _, tool := range call.Tools {
		toolsSeen[tool.Function.Name] = true
		if tool.Function.Name == "skill" {
			skillDescription = tool.Function.Description
		}
	}
	if role == "ordinary" {
		if n != 1 || !goal || strings.Contains(skillDescription, preparedSkillName) || strings.Contains(skillDescription, preparedSkillDecoy) || len(blocks) != 0 {
			reject("ordinary Task goal text implicitly activated manual skill")
			return
		}
		// 原普通路由仅观察工具可见性。拒绝请求，不发模型工具、不进行实际写入。
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	last := call.Messages[len(call.Messages)-1]
	if (n == 1) == (last.Role == "tool") {
		reject("tool order mismatch")
		return
	}
	switch role {
	case "worker":
		if !goal || !toolsSeen["apply_patch"] || !strings.Contains(skillDescription, preparedSkillName) || strings.Contains(skillDescription, preparedSkillDecoy) {
			reject("selected worker skill exposure mismatch")
			return
		}
		switch n {
		case 1:
			if len(blocks) != 0 || strings.Contains(skillDescription, strings.TrimSpace(answer)) {
				reject("skill auto-loaded before selected tool")
				return
			}
			for _, m := range call.Messages {
				if strings.Contains(m.Content, strings.TrimSpace(answer)) {
					reject("selected body auto-injected before real load")
					return
				}
			}
			learnSSE(w, role, n, "skill", encode(map[string]string{"name": preparedSkillName}), "")
			return
		case 2:
			var receipt contract.ToolResult
			var actual []contract.SkillContent
			if len(blocks) != 1 {
				reject("missing persisted selected skill context")
				return
			}
			_, raw, ok := strings.Cut(blocks[0], "\n")
			if !ok || json.Unmarshal([]byte(raw), &actual) != nil || len(actual) != 1 || json.Unmarshal([]byte(last.Content), &receipt) != nil || !receipt.OK || actual[0].Name != preparedSkillName || actual[0].Scope != "workspace" || actual[0].SHA256 != rawSHA || !contract.ValidEvidenceDigest(actual[0].SourceDigest) {
				reject("actual selected skill identity mismatch")
				return
			}
			learned := ""
			for _, line := range strings.Split(actual[0].Instructions, "\n") {
				if strings.HasPrefix(line, "VALUE=") {
					if learned != "" {
						reject("multiple skill values")
						return
					}
					learned = strings.TrimPrefix(line, "VALUE=") + "\n"
				}
			}
			if learned != answer {
				reject("selected worker did not derive answer from exact loaded instructions")
				return
			}
			p.mu.Lock()
			p.loaded = &actual[0]
			p.mu.Unlock()
			learnSSE(w, role, n, "apply_patch", encode(map[string]string{"path": "answer.txt", "mode": "create", "expected_sha256": "absent", "content": learned}), "")
			return
		case 3:
			var result contract.ToolResult
			var data struct {
				Path       string `json:"path"`
				BeforeHash string `json:"before_hash"`
				AfterHash  string `json:"after_hash"`
			}
			if len(blocks) != 1 || json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Truncated || result.SHA256 != goalMemorySHA(answer) || json.Unmarshal(result.Data, &data) != nil || data.Path != "answer.txt" || data.BeforeHash != "absent" || data.AfterHash != goalMemorySHA(answer) {
				reject("approved patch actual receipt mismatch")
				return
			}
			learnSSE(w, role, n, "", nil, "已按明确选用原规则写入，等待独立程序审查。")
			return
		}
	case "review":
		if len(blocks) != 0 || len(toolsSeen) != 3 || !toolsSeen["read_file"] || !toolsSeen["list_files"] || !toolsSeen["search_text"] {
			reject("review inherited skill or non-read-only tools")
			return
		}
		var frozen struct {
			TargetRunID     string                         `json:"target_run_id"`
			Criteria        []contract.AcceptanceCriterion `json:"criteria"`
			ProgramCriteria []contract.CriterionEvidence   `json:"program_criteria"`
			Artifacts       []struct {
				Path  string       `json:"path"`
				RunID string       `json:"run_id"`
				Ref   contract.Ref `json:"ref"`
			} `json:"artifacts"`
		}
		if json.Unmarshal([]byte(reviewRaw), &frozen) != nil || frozen.TargetRunID == "" || len(frozen.Criteria) != 1 || len(frozen.ProgramCriteria) != 1 || !reflect.DeepEqual(frozen.Criteria[0], contract.AcceptanceCriterion{ID: preparedSkillCriterion, Statement: preparedSkillStatement, Required: true, Checks: []string{preparedSkillCriterion}}) || frozen.ProgramCriteria[0].CriterionID != preparedSkillCriterion || frozen.ProgramCriteria[0].Status != "passed" || len(frozen.ProgramCriteria[0].Checks) != 1 || frozen.ProgramCriteria[0].Checks[0].CheckID != preparedSkillCriterion || frozen.ProgramCriteria[0].Checks[0].Status != "passed" {
			reject("review lacked exact passed frozen program")
			return
		}
		found := 0
		for _, artifact := range frozen.Artifacts {
			if artifact.Path == "answer.txt" && artifact.RunID == frozen.TargetRunID && contract.ValidEvidenceDigest(artifact.Ref.SHA256) {
				found++
			}
		}
		if found != 1 {
			reject("review lacked exact worker artifact")
			return
		}
		p.mu.Lock()
		p.workerTarget = frozen.TargetRunID
		p.mu.Unlock()
		switch n {
		case 1:
			learnSSE(w, role, n, "read_file", encode(map[string]any{"path": "answer.txt", "offset": 0, "limit": len(answer)}), "")
			return
		case 2:
			var result contract.ToolResult
			var data struct {
				Path, Content string
				TotalBytes    int64 `json:"total_bytes"`
				Offset, Limit int64
			}
			if json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Truncated || result.SHA256 != goalMemorySHA(answer) || result.Bytes != int64(len(answer)) || json.Unmarshal(result.Data, &data) != nil || data.Path != "answer.txt" || data.Content != answer || data.TotalBytes != int64(len(answer)) || data.Offset != 0 || data.Limit < data.TotalBytes {
				reject("review actual complete answer read mismatch")
				return
			}
			learnSSE(w, role, n, "", nil, `{"findings":[]}`)
			return
		}
	}
	reject("request count outside exact test budget")
}

type preparedSkillFixture struct {
	taskCLI
	scope                                                   app.TaskScope
	home, source, installed, originalBody, portable, answer string
	provider                                                *preparedSkillProvider
}

func newPreparedSkillFixture(t *testing.T) *preparedSkillFixture {
	t.Helper()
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
	home, workspace, state, sources := temp(), temp(), temp(), temp()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_MAX_TURNS": "", "AGENT_MAX_TOOL_CALLS": "", "AGENT_MAX_INPUT_TOKENS": "", "AGENT_MAX_OUTPUT_TOKENS": "", "AGENT_MAX_WALL_TIME": "", "AGENT_MAX_COST_USD": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "NO_PROXY": "127.0.0.1,localhost", "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
		t.Setenv(k, v)
	}
	if _, err := os.Lstat(filepath.Join(home, ".yifold")); !os.IsNotExist(err) {
		t.Fatal("must isolate fresh actual HOME")
	}
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	answer := "answer-" + strings.TrimPrefix(goalMemorySHA(workspace), "sha256:")[:12] + "\n"
	bodyFor := func(name, value string) string {
		return "---\nname: " + name + "\ndescription: Produce the isolated example answer only.\ndisable-model-invocation: true\nuser-invocable: true\n---\n# Exact selected rule\nVALUE=" + value + "Write only answer.txt, do not run commands or grant any permission.\n"
	}
	body := bodyFor(preparedSkillName, answer)
	provider := &preparedSkillProvider{t: t, phase: "blocked", rawSHA: goalMemorySHA(body), answer: answer, calls: map[string]int{}}
	server := httptest.NewServer(http.HandlerFunc(provider.serve))
	t.Cleanup(server.Close)
	cfgPath, err := config.UserConfigPath()
	if err != nil || cfgPath != filepath.Join(home, ".yifold", "config.yaml") {
		t.Fatal("wrong isolated config path", err)
	}
	cfgBody := baseSignalConfig(server.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: answer-behavior\n      argv: [./verify-answer]\n      cwd: .\n"
	write(cfgPath, cfgBody, 0600)
	// 独立固定本机程序验证恰好完整准确一行，无模型命令或候选解释执行。
	verifier := "#!/bin/sh\nset -eu\n[ -f answer.txt ]\n[ ! -L answer.txt ]\n[ \"$(/usr/bin/wc -l < answer.txt | /usr/bin/tr -d ' ')\" = 1 ]\n[ \"$(/bin/cat answer.txt)\" = '" + strings.TrimSpace(answer) + "' ]\nprintf 'ANSWER_VERIFIED=%s\\n' '" + strings.TrimSpace(answer) + "'\n"
	write(filepath.Join(workspace, "verify-answer"), verifier, 0700)
	management := func(want int, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = workspace
		cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C"}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		got := 0
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatal(err)
			}
			got = exit.ExitCode()
		}
		if got != want {
			t.Fatalf("management %s exit=%d want=%d: %q", args[1], got, want, stderr.String())
		}
		return out
	}
	var selected skills.ReviewedSkillPackage
	for _, name := range []string{preparedSkillName, preparedSkillDecoy} {
		dir := filepath.Join(sources, name)
		raw := body
		if name == preparedSkillDecoy {
			raw = bodyFor(name, "decoy-never-selected\n")
		}
		write(filepath.Join(dir, "SKILL.md"), raw, 0600)
		var r skills.ReviewedSkillPackage
		if json.Unmarshal(management(0, "skills", "review-source", dir, "--json"), &r) != nil || r.Name != name || r.PackageFiles != 1 || r.PackageBytes != int64(len(raw)) || !contract.ValidEvidenceDigest(r.PackageDigest) {
			t.Fatal("independent existing package review failed", r)
		}
		management(0, "skills", "install-reviewed", dir, "--workspace", workspace, "--expect-package-digest", r.PackageDigest, "--json")
		marker := filepath.Join(workspace, ".agent", "skills", name, ".yifold-disabled")
		if b, err := os.ReadFile(marker); err != nil || len(b) != 0 {
			t.Fatal("real reviewed install not disabled", err)
		}
		management(0, "skills", "enable-reviewed", name, "--workspace", workspace, "--expect-package-digest", r.PackageDigest, "--json")
		if _, err := os.Lstat(marker); !os.IsNotExist(err) {
			t.Fatal("explicit reviewed enable failed")
		}
		if name == preparedSkillName {
			selected = r
		}
	}
	cfg, err := config.Load(cfgPath, config.Overrides{})
	if err != nil || cfg.Provider.BaseURL != server.URL || cfg.Provider.Model != "signal-model" || cfg.Provider.APIKeyEnv != "YIFOLD_E2E_SIGNAL_KEY" || cfg.Skills == nil || !cfg.Skills.Enabled || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "ask" {
		t.Fatal("nonisolated provider or authorization", err)
	}
	return &preparedSkillFixture{taskCLI: taskCLI{binary, workspace, state, cfgPath}, scope: app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}, home: home, source: filepath.Join(sources, preparedSkillName, "SKILL.md"), installed: filepath.Join(workspace, ".agent", "skills", preparedSkillName, "SKILL.md"), originalBody: body, portable: selected.PackageDigest, answer: answer, provider: provider}
}
func (f *preparedSkillFixture) prepare(t *testing.T, goal string) (app.TaskView, app.PreparedTaskFirstStartOptions) {
	t.Helper()
	num := func(v uint64) string { return strconv.FormatUint(v, 10) }
	created := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", goal, "--accept", preparedSkillStatement, "--criterion-id", preparedSkillCriterion, "--check", preparedSkillCriterion))
	id := string(created.ID)
	plan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "5"))
	saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", id, "--task-revision", num(created.Revision), "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "5"))
	anchor := []string{id, "--task-revision", num(created.Revision), "--definition-revision", num(saved.Revision), "--plan-digest", plan.Digest}
	admission := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, f.run(t, 0, append([]string{"task", "plan-admission"}, anchor...)...))
	f.run(t, 0, append([]string{"task", "prepare-reviewed-plan"}, append(anchor, "--config-fingerprint", admission.ConfigFingerprint)...)...)
	prepared := f.get(t, created.ID)
	if prepared.State != task.Active || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.Workflow != nil || prepared.Completion != nil || admission.MaxModelRequests != 5 {
		t.Fatal("original prepared task unexpected", prepared)
	}
	return prepared, app.PreparedTaskFirstStartOptions{Revision: prepared.Revision, WorkflowID: app.WorkflowID(prepared.WorkflowBinding.WorkflowID), DefinitionRevision: saved.Revision}
}
func preparedSkillArgs(id app.TaskID, options app.PreparedTaskFirstStartOptions, name, digest string) []string {
	return []string{string(id), "--prepared-revision", strconv.FormatUint(options.Revision, 10), "--workflow-id", string(options.WorkflowID), "--definition-revision", strconv.FormatUint(options.DefinitionRevision, 10), "--skill", name, "--expect-package-digest", digest}
}
func (f *preparedSkillFixture) assertNoRuns(t *testing.T) {
	t.Helper()
	runs, err := (app.Service{}).ListRuns(t.Context(), f.scope.Workspace, f.scope.StateDir, f.scope.Config)
	if err != nil || len(runs) != 0 || len(f.provider.counts()) != 0 {
		t.Fatal("unexpected dispatch or run", err, len(runs), f.provider.counts())
	}
	if _, err := os.Stat(filepath.Join(f.workspace, "answer.txt")); !os.IsNotExist(err) {
		t.Fatal("unexpected answer mutation")
	}
}

func checkPreparedSkillIntent(t *testing.T, f *preparedSkillFixture, view app.TaskView, review app.PreparedTaskSkillStartReview) *workflow.Snapshot {
	t.Helper()
	store, err := workflowsqlite.OpenReadOnly(filepath.Join(f.state, "workspaces", view.WorkspaceHash, "workflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	events, err := store.Load(t.Context(), review.WorkflowID)
	if err != nil || len(events) == 0 {
		t.Fatal("original workflow cold history missing", err)
	}
	snapshot, err := workflow.Project(events)
	if err != nil || snapshot.ManualSkillStartIntent == nil {
		t.Fatal("original persisted selection intent missing", err)
	}
	intent := snapshot.ManualSkillStartIntent
	if intent.PreparedRevision != review.PreparedRevision || intent.ReviewDigest != review.ReviewDigest || intent.Name != review.Name || intent.PackageDigest != review.PackageDigest || intent.SkillSHA256 != review.SkillSHA256 || intent.ContentDigest != review.ContentDigest || intent.SourceDigest != review.SourceDigest || snapshot.TaskID != string(view.ID) || snapshot.WorkflowID != review.WorkflowID {
		t.Fatal("persisted source selection differs from exact original review", intent)
	}
	return snapshot
}
func TestPreparedTaskReviewedSkillExplicitSelectionE2E(t *testing.T) {
	f := newPreparedSkillFixture(t)
	ctx, svc := t.Context(), app.Service{}
	original, opts := f.prepare(t, preparedSkillGoal)
	other, otherOpts := f.prepare(t, preparedSkillGoal+" 另一个未选择任务。")
	previewArgs := preparedSkillArgs(original.ID, opts, preparedSkillName, f.portable)
	review := twoRoundJSON[app.PreparedTaskSkillStartReview](t, f.run(t, 0, append([]string{"task", "review-prepared-skill"}, previewArgs...)...))
	if !review.ReviewOnly || review.Name != preparedSkillName || review.TaskID != original.ID || review.PreparedRevision != opts.Revision || string(review.WorkflowID) != string(opts.WorkflowID) || review.DefinitionRevision != opts.DefinitionRevision || review.PackageDigest != f.portable || review.SkillSHA256 != goalMemorySHA(f.originalBody) || review.PackageFiles != 1 || review.PackageBytes != int64(len(f.originalBody)) || !contract.ValidEvidenceDigest(review.ReviewDigest) || !contract.ValidEvidenceDigest(review.ContentDigest) || !contract.ValidEvidenceDigest(review.SourceDigest) || review.ConfigFingerprint != original.WorkflowBinding.ConfigFingerprint || review.MaxModelRequests != 5 || review.ProviderModel != "signal-model" {
		t.Fatal("exact package/task review invalid", review)
	}
	second, err := svc.ReviewPreparedTaskSkillStart(ctx, f.scope, original.ID, opts, preparedSkillName, f.portable)
	if err != nil || !reflect.DeepEqual(second, review) {
		t.Fatal("CLI and App original pure review mismatch", err)
	}
	unchanged := func() {
		t.Helper()
		f.assertNoRuns(t)
		if !reflect.DeepEqual(f.get(t, original.ID), original) || !reflect.DeepEqual(f.get(t, other.ID), other) {
			t.Fatal("negative action changed prepared task")
		}
	}
	rejected := func(id app.TaskID, o app.PreparedTaskFirstStartOptions, name, pkg, digest string) {
		t.Helper()
		if _, err := svc.StartPreparedTaskWithReviewedSkill(ctx, f.scope, id, o, name, pkg, digest); err == nil {
			t.Fatal("invalid/obsolete exact review unexpectedly dispatched")
		}
		unchanged()
	}
	unchanged()
	rejected(original.ID, opts, preparedSkillName, f.portable, "sha256:"+strings.Repeat("a", 64))
	rejected(original.ID, opts, preparedSkillName, "sha256:"+strings.Repeat("b", 64), review.ReviewDigest)
	rejected(other.ID, otherOpts, preparedSkillName, f.portable, review.ReviewDigest)
	wrong := opts
	wrong.Revision++
	rejected(original.ID, wrong, preparedSkillName, f.portable, review.ReviewDigest)
	wrong = opts
	wrong.DefinitionRevision++
	rejected(original.ID, wrong, preparedSkillName, f.portable, review.ReviewDigest)
	rejected(original.ID, opts, preparedSkillDecoy, f.portable, review.ReviewDigest)
	f.run(t, cli.ExitUsage, append(append([]string{"task", "review-prepared-skill"}, previewArgs...), "--skill", preparedSkillName)...)
	unchanged()
	// 实际当前本机包失活、同长字节、执行位、来源重名均必须在首派发前拒旧证明。
	store, err := svc.SkillStoreFor(f.workspace, "workspace")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetEnabled(preparedSkillName, false); err != nil {
		t.Fatal(err)
	}
	rejected(original.ID, opts, preparedSkillName, f.portable, review.ReviewDigest)
	if _, err := svc.EnableReviewedWorkspaceSkill(ctx, f.workspace, f.scope.Config, preparedSkillName, f.portable); err != nil {
		t.Fatal("restore original reviewed enabled skill", err)
	}
	mutated := strings.Replace(f.originalBody, "Exact selected rule", "Exact changed rule!", 1)
	if len(mutated) != len(f.originalBody) || mutated == f.originalBody {
		t.Fatal("fixture drift length invalid")
	}
	if err := os.WriteFile(f.installed, []byte(mutated), 0600); err != nil {
		t.Fatal(err)
	}
	rejected(original.ID, opts, preparedSkillName, f.portable, review.ReviewDigest)
	if err := os.WriteFile(f.installed, []byte(f.originalBody), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.installed, 0700); err != nil {
		t.Fatal(err)
	}
	rejected(original.ID, opts, preparedSkillName, f.portable, review.ReviewDigest)
	if err := os.Chmod(f.installed, 0600); err != nil {
		t.Fatal(err)
	}
	lower := filepath.Join(f.home, ".yifold", "skills", preparedSkillName, "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(lower), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lower, []byte(f.originalBody), 0600); err != nil {
		t.Fatal(err)
	}
	rejected(original.ID, opts, preparedSkillName, f.portable, review.ReviewDigest)
	if err := os.Remove(lower); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(lower)); err != nil {
		t.Fatal(err)
	}
	if restored, err := svc.ReviewPreparedTaskSkillStart(ctx, f.scope, original.ID, opts, preparedSkillName, f.portable); err != nil || !reflect.DeepEqual(restored, review) {
		t.Fatal("restored exact source review unexpectedly varies", err)
	}
	unchanged()
	f.provider.mu.Lock()
	f.provider.phase = "selected"
	f.provider.mu.Unlock()
	startArgs := append(append([]string{"task", "start-prepared-with-skill"}, previewArgs...), "--expect-review-digest", review.ReviewDigest)
	f.run(t, cli.ExitApproval, startArgs...)
	pending := f.get(t, original.ID)
	w := pending.Workflow
	if w == nil || !pending.WorkflowBinding.Attached || w.PendingApproval == nil || w.ResumeIndex != 0 || w.Steps[0].RunID != w.PendingApproval.RunID || pending.Completion != nil || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 2}) {
		t.Fatal("original selected Worker did not stop at exact write Ask", pending)
	}
	workerRun, patchOp := w.PendingApproval.RunID, w.PendingApproval.OperationID
	before, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, workerRun, true)
	if err != nil || len(before.Events) == 0 {
		t.Fatal(err)
	}
	snap := checkPreparedSkillIntent(t, f, pending, review)
	if len(snap.Attempts["worker"]) != 1 || snap.Attempts["worker"][0].RunID != workerRun {
		t.Fatal("original selected workflow attempt wrong")
	}
	var rootPayload struct {
		TaskRef          *contract.Ref `json:"task_ref"`
		MaxModelRequests uint64        `json:"workflow_max_model_requests"`
	}
	if before.Events[0].Type != domain.EventRunCreated || json.Unmarshal(before.Events[0].Payload, &rootPayload) != nil || rootPayload.TaskRef == nil || rootPayload.MaxModelRequests != 5 {
		t.Fatal("original Worker creation link unavailable")
	}
	linkBytes, err := svc.ReadRunArtifact(f.workspace, f.state, f.scope.Config, *rootPayload.TaskRef)
	if err != nil {
		t.Fatal(err)
	}
	var link struct {
		WorkflowID string                             `json:"workflow_id"`
		StepID     string                             `json:"step_id"`
		Manual     *workflow.ManualSkillStartIntentV1 `json:"manual_skill_start_intent_v1"`
	}
	if json.Unmarshal(linkBytes, &link) != nil || link.WorkflowID != w.WorkflowID || link.StepID != "worker" || link.Manual == nil || *link.Manual != *snap.ManualSkillStartIntent {
		t.Fatal("original immutable Worker creation link differs from workflow intent")
	}
	// 原skill实际成功持久化，非自动加载/正文文本；原patch尚未执行。
	loads, proposals := 0, 0
	for _, event := range before.Events {
		if event.OperationID != nil && *event.OperationID == patchOp {
			switch event.Type {
			case domain.EventOperationStarted, domain.EventOperationSucceeded:
				t.Fatal("original patch executed before explicit approval")
			case domain.EventToolCallProposed:
				var x struct {
					ToolName  string `json:"tool_name"`
					Arguments struct {
						Path, Mode, Content string
						ExpectedSHA256      string `json:"expected_sha256"`
					} `json:"arguments"`
				}
				if json.Unmarshal(event.Payload, &x) != nil || x.ToolName != "apply_patch" || x.Arguments.Path != "answer.txt" || x.Arguments.Mode != "create" || x.Arguments.ExpectedSHA256 != "absent" || x.Arguments.Content != f.answer {
					t.Fatal("original patch proposal mismatch")
				}
				proposals++
			}
		}
		if event.Type != domain.EventOperationSucceeded {
			continue
		}
		var x struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		if json.Unmarshal(event.Payload, &x) != nil || x.ToolName != "skill" {
			continue
		}
		var material contract.SkillContent
		if !x.Result.OK || json.Unmarshal(x.Result.Data, &material) != nil || material.SHA256 != review.SkillSHA256 || material.SourceDigest != review.SourceDigest || material.Scope != "workspace" || material.Name != review.Name {
			t.Fatal("actual selected material mismatch")
		}
		digest, err := skills.ReviewedManualContentDigest(material)
		if err != nil || digest != review.ContentDigest {
			t.Fatal("actual full persisted selected material differs", err)
		}
		f.provider.mu.Lock()
		same := f.provider.loaded != nil && reflect.DeepEqual(material, *f.provider.loaded)
		f.provider.mu.Unlock()
		if !same {
			t.Fatal("actual wire loaded snapshot differs from Journal")
		}
		loads++
	}
	if loads != 1 || proposals != 1 {
		t.Fatal("same selected Worker lacked unique actual load/patch proposal", loads, proposals)
	}
	if _, err := os.Stat(filepath.Join(f.workspace, "answer.txt")); !os.IsNotExist(err) {
		t.Fatal("patch already created")
	}
	f.approve(t, pending, cli.ExitApproval)
	programPending := f.get(t, original.ID)
	pw := programPending.Workflow
	if pw == nil || pw.PendingApproval == nil || pw.ResumeIndex != 1 || pw.PendingApproval.RunID == workerRun || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3}) {
		t.Fatal("original selected work did not reach fixed program Ask", programPending)
	}
	programRun, programOp := pw.PendingApproval.RunID, pw.PendingApproval.OperationID
	progBefore, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, programRun, true)
	if err != nil {
		t.Fatal(err)
	}
	fixedAsk := 0
	for _, event := range progBefore.Events {
		if event.OperationID == nil || *event.OperationID != programOp {
			continue
		}
		if event.Type == domain.EventOperationStarted {
			t.Fatal("fixed Program before approval")
		}
		if event.Type == domain.EventVerificationCommandProposed {
			var x struct {
				CommandIndex int             `json:"command_index"`
				Arguments    json.RawMessage `json:"arguments"`
			}
			var cmd tools.ExecArguments
			if json.Unmarshal(event.Payload, &x) != nil || x.CommandIndex != 0 || json.Unmarshal(x.Arguments, &cmd) != nil || !reflect.DeepEqual(cmd.Argv, []string{"./verify-answer"}) || cmd.CWD != "." || len(cmd.Env) != 0 || len(cmd.EnvRefs) != 0 {
				t.Fatal("fixed Program approval does not bind actual command")
			}
			fixedAsk++
		}
	}
	if fixedAsk != 1 {
		t.Fatal("fixed original Program proposal missing")
	}
	f.approve(t, programPending, 0)
	atGate := f.get(t, original.ID)
	gw := atGate.Workflow
	if gw == nil || gw.Phase != "waiting_human" || gw.Finished || gw.ResumeIndex != 3 || gw.Verification == nil || gw.Verification.Evaluation.Verdict != contract.VerdictPassed || atGate.Completion != nil || atGate.State != task.Active || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		actual, _ := json.MarshalIndent(atGate, "", "  ")
		t.Fatal("selected formal worker and independent gates did not pass", string(actual))
	}
	report := gw.Verification
	if report.WorkerRunID != workerRun || report.ProgramRunID != programRun || report.ReviewRunID == "" || report.ReviewRunID == workerRun || report.ReviewRunID == programRun {
		t.Fatal("independent three original Runs missing")
	}
	f.provider.mu.Lock()
	workerTarget := f.provider.workerTarget
	f.provider.mu.Unlock()
	if workerTarget != string(workerRun) {
		t.Fatal("review targeted wrong Worker")
	}
	progAfter, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, programRun, true)
	if err != nil || !progAfter.Projection.VerificationSucceeded || progAfter.Projection.State != domain.RunCompleted {
		t.Fatal("actual fixed Program not completed", err)
	}
	outputs := 0
	for _, event := range progAfter.Events {
		if event.Type == domain.EventModelRequestStarted {
			t.Fatal("fixed Program made model request")
		}
		if event.Type == domain.EventOperationSucceeded && event.OperationID != nil && *event.OperationID == programOp {
			var x struct {
				ToolName string              `json:"tool_name"`
				Result   contract.ToolResult `json:"result"`
			}
			var data learnExecResult
			if json.Unmarshal(event.Payload, &x) != nil || x.ToolName != "exec_command" || !x.Result.OK || x.Result.Truncated || json.Unmarshal(x.Result.Data, &data) != nil || data.ExitCode != 0 || data.OutputCapped || !reflect.DeepEqual(data.Argv, []string{"./verify-answer"}) || data.Stdout != "ANSWER_VERIFIED="+f.answer {
				t.Fatal("fixed Program actual witness wrong")
			}
			outputs++
		}
	}
	if outputs != 1 {
		t.Fatal("Program original successful command not unique")
	}
	for _, id := range []domain.RunID{programRun, report.ReviewRunID} {
		observed, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, id, true)
		if err != nil || len(observed.Events) == 0 {
			t.Fatal(err)
		}
		var first struct {
			TaskRef *contract.Ref `json:"task_ref"`
		}
		if json.Unmarshal(observed.Events[0].Payload, &first) != nil || first.TaskRef == nil {
			t.Fatal("independent run link absent")
		}
		raw, err := svc.ReadRunArtifact(f.workspace, f.state, f.scope.Config, *first.TaskRef)
		if err != nil || bytes.Contains(raw, []byte("manual_skill_start_intent_v1")) {
			t.Fatal("selected material intent leaked to Program/Review", err)
		}
		for _, event := range observed.Events {
			if event.Type == domain.EventOperationSucceeded {
				var x struct {
					ToolName string `json:"tool_name"`
				}
				if json.Unmarshal(event.Payload, &x) == nil && x.ToolName == "skill" {
					t.Fatal("independent Program/Review loaded selected skill")
				}
			}
		}
	}
	num := func(v uint64) string { return strconv.FormatUint(v, 10) }
	f.run(t, cli.ExitFailed, "task", "complete", string(original.ID), "--revision", num(atGate.Revision), "--run", string(report.ReviewRunID))
	f.run(t, 0, "workflow", "approve", gw.WorkflowID, "accept", "--seq", num(gw.Sequence), "--reason", "审核原固定程序及原只读独审后明确验收")
	approved := f.get(t, original.ID)
	if approved.State != task.Active || approved.Completion != nil || approved.Workflow == nil || !approved.Workflow.Finished || approved.Workflow.FinishState != "completed" {
		t.Fatal("workflow acceptance implicitly completed Task")
	}
	f.run(t, cli.ExitFailed, "task", "complete", string(original.ID), "--revision", num(approved.Revision), "--run", string(workerRun))
	f.run(t, 0, "task", "complete", string(original.ID), "--revision", num(approved.Revision), "--run", string(report.ReviewRunID))
	completed := f.get(t, original.ID)
	if completed.State != task.Completed || completed.Completion == nil || completed.Completion.RunID != report.ReviewRunID || !reflect.DeepEqual(f.get(t, other.ID), other) {
		t.Fatal("dual explicit acceptance/other task identity wrong")
	}
	checkPreparedSkillIntent(t, f, completed, review)
	if raw, err := os.ReadFile(filepath.Join(f.workspace, "answer.txt")); err != nil || string(raw) != f.answer {
		t.Fatal("actual result differs", err)
	}
	if raw, err := os.ReadFile(f.installed); err != nil || string(raw) != f.originalBody {
		t.Fatal("selected original package altered", err)
	}
	if !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("extra model dispatch")
	}
	t.Logf("prepared explicit reviewed skill %s package=%s intent=%s worker=%s fixed Program=%s independent Review=%s; actual skill load then patch approval, 5 physical loopback (3+2), two explicit human gates; wrong proof/rev/task/disable/drift/mode/lower-source refused before any run; no Git delivery or real model claim", preparedSkillName, f.portable, review.ReviewDigest, workerRun, programRun, report.ReviewRunID)
}
func TestPreparedTaskReviewedSkillInterruptedBeforeCreationE2E(t *testing.T) {
	f := newPreparedSkillFixture(t)
	ctx, svc := t.Context(), app.Service{}
	original, opts := f.prepare(t, preparedSkillGoal)
	review, err := svc.ReviewPreparedTaskSkillStart(ctx, f.scope, original.ID, opts, preparedSkillName, f.portable)
	if err != nil {
		t.Fatal(err)
	}
	f.assertNoRuns(t)
	workspaceDir := filepath.Join(f.state, "workspaces", original.WorkspaceHash)
	runLock := filepath.Join(workspaceDir, "run.lock")
	wfLock := filepath.Join(workspaceDir, "workflow-locks", strings.TrimPrefix(goalMemorySHA(string(opts.WorkflowID)), "sha256:")+".lock")
	interrupted := errors.New("synthetic provider construction interrupted before Worker creation")
	constructs := 0
	failed := app.Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
		constructs++
		if cfg.Provider.BaseURL != f.scope.Config.Provider.BaseURL {
			t.Fatal("unexpected provider endpoint")
		}
		for _, path := range []string{runLock, wfLock} {
			got, err := lock.AcquireExisting(path)
			if !errors.Is(err, lock.ErrHeld) {
				if got != nil {
					_ = got.Release()
				}
				t.Fatalf("actual original lock was not held: %v", err)
			}
		}
		return nil, interrupted
	}}
	_, err = failed.StartPreparedTaskWithReviewedSkill(ctx, f.scope, original.ID, opts, preparedSkillName, f.portable, review.ReviewDigest)
	if !errors.Is(err, interrupted) || constructs != 1 {
		t.Fatal("actual original assembly interruption not reached", err, constructs)
	}
	attached := f.get(t, original.ID)
	if attached.Workflow == nil || attached.Workflow.Sequence != 1 || attached.Workflow.ResumeIndex != 0 || attached.WorkflowBinding == nil || !attached.WorkflowBinding.Attached || attached.Revision != original.Revision+1 {
		t.Fatal("original no-run attachment mismatch", attached)
	}
	snapshot := checkPreparedSkillIntent(t, f, attached, review)
	if len(snapshot.Attempts["worker"]) != 0 {
		t.Fatal("Worker attempt after provider assembly interrupted")
	}
	f.assertNoRuns(t)
	unchanged := func(err error) {
		t.Helper()
		if err == nil || !reflect.DeepEqual(f.get(t, original.ID), attached) {
			t.Fatal("orphan selection generic action changed state", err)
		}
		f.assertNoRuns(t)
		again := checkPreparedSkillIntent(t, f, attached, review)
		if again.LastSeq != snapshot.LastSeq {
			t.Fatal("orphan workflow chain advanced")
		}
	}
	_, err = svc.WorkflowResume(ctx, app.WorkflowResumeOptions{WorkflowID: opts.WorkflowID, Workspace: f.workspace, StateDir: f.state, Config: f.scope.Config, Sequence: 1})
	unchanged(err)
	_, err = svc.ContinueTaskWorkflow(ctx, f.scope, original.ID, nil)
	unchanged(err)
	_, err = svc.StartPreparedTaskWorkflow(ctx, f.scope, original.ID, opts)
	unchanged(err)
	_, err = svc.StartPreparedTaskWithReviewedSkill(ctx, f.scope, original.ID, opts, preparedSkillName, f.portable, review.ReviewDigest)
	unchanged(err)
	_, err = svc.CancelWorkflow(ctx, app.WorkflowControlOptions{Scope: app.WorkflowScope(f.scope), WorkflowID: opts.WorkflowID, Sequence: 1, Reason: "明确终止原未创建Worker的选用实例"})
	cancelled := f.get(t, original.ID)
	if err != nil || cancelled.Workflow == nil || !cancelled.Workflow.Finished || cancelled.Workflow.FinishState != "cancelled" || cancelled.Completion != nil || cancelled.State != task.Active {
		t.Fatal("original explicit stop unavailable", err, cancelled)
	}
	f.assertNoRuns(t)
	// 普通旧Task从未选用；真实Task包装目标使 `$name` 不是独立手动调用，也不得自动载入。
	old, oldOpts := f.prepare(t, "$"+preparedSkillName+" "+preparedSkillGoal)
	f.provider.mu.Lock()
	f.provider.phase = "ordinary"
	f.provider.mu.Unlock()
	_, _ = svc.StartPreparedTaskWorkflow(ctx, f.scope, old.ID, oldOpts)
	if !reflect.DeepEqual(f.provider.counts(), map[string]int{"ordinary": 1}) {
		t.Fatal("ordinary positive dispatch control did not observe manual-only hidden", f.provider.counts())
	}
	oldAfter := f.get(t, old.ID)
	if oldAfter.Completion != nil {
		t.Fatal("ordinary goal text implicitly selected/accepted")
	}
	if _, err := os.Stat(filepath.Join(f.workspace, "answer.txt")); !os.IsNotExist(err) {
		t.Fatal("ordinary control wrote answer")
	}
	t.Logf("actual interrupted selected start original seq1/zero attempts; four generic/duplicate dispatches rejected with 0 Run/HTTP, original Cancel succeeds; separate ordinary prepared goal $name observed one physical HTTP and hidden manual-only skill, rejected before any tool or write")
}
