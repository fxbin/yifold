//go:build e2e && (darwin || linux)

// [INPUT]: 独立真实外部CLI与Git基线、明确正式Task计划、人工采用原候选。
// [OUTPUT]: 真实Worker→固定Program→独审→Git/Task验收→显式采用→独立复用的合成闭环。
// [POS]: 固定环回替身，不是真实模型自主学习、自动发布或生产收益证明。
package e2e_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

const (
	formalLearningExploreTask        = "独立探测本机未知 fixture-cli 的使用：旧参数失败后只根据真实帮助和 a.txt 实际结果记录方式，不写候选、不安装。"
	formalLearningCriterionID        = "candidate-behavior"
	formalLearningCriterionStatement = "候选方法经独立固定程序验证新样本正确及坏输入拒绝，且未安装或启用"
	formalLearningReuseTask          = "$" + learnSkillName + " 本次独立使用刚刚人工采用的技能处理不同 c.txt，保留原执行审批并核对实际结果。"
	formalLearningCResult            = "cactus-c\nriver-c\n"
)

type formalLearningProvider struct {
	t                                                    *testing.T
	variant                                              *formalLearningVariant // nil is unchanged original A/B/C
	mu                                                   sync.Mutex
	counts                                               map[string]int
	phase, mode, expectedDraft, approvedSHA, reviewerRun string
	authorGoal                                           string
	loaded                                               *contract.SkillContent
	reviewArtifactSeq                                    uint64
	reviewArtifactRef                                    contract.Ref
}

func (p *formalLearningProvider) draft() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.expectedDraft
}
func (p *formalLearningProvider) stats() (map[string]int, string, string, *contract.SkillContent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	counts := map[string]int{}
	for k, v := range p.counts {
		counts[k] = v
	}
	return counts, p.mode, p.reviewerRun, p.loaded
}

func (p *formalLearningProvider) serve(w http.ResponseWriter, r *http.Request) {
	spec := p.variant.value()
	var call struct {
		Model    string          `json:"model"`
		Messages []ports.Message `json:"messages"`
		Tools    []struct {
			Function struct{ Name, Description string }
		} `json:"tools"`
	}
	reject := func(reason string) { p.t.Error(reason); w.WriteHeader(http.StatusBadRequest) }
	if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(r.Body).Decode(&call) != nil || call.Model != "signal-model" || len(call.Messages) == 0 {
		reject("B58非约定合成环回请求")
		return
	}
	p.mu.Lock()
	phase, learned, draft, approved, authorGoal := p.phase, p.mode, p.expectedDraft, p.approvedSHA, p.authorGoal
	p.mu.Unlock()
	last := call.Messages[len(call.Messages)-1]
	workerGoal, exploreGoal, reuseGoal, reviewRaw, currentMode := false, false, false, "", ""
	skillBlocks := []string{}
	for _, m := range call.Messages {
		if m.Role != "user" {
			continue
		}
		if strings.Contains(m.Content, "前次固定程序检查") {
			reject("首次已核任务不允许返工请求")
			return
		}
		if authorGoal != "" && strings.Contains(m.Content, authorGoal) {
			workerGoal = true
			if _, remainder, ok := strings.Cut(m.Content, "Observed argv shape: "); ok {
				line, _, _ := strings.Cut(remainder, "\n")
				var shape []string
				if json.Unmarshal([]byte(line), &shape) == nil && len(shape) == 3 && shape[2] == "<ARG_1>" {
					currentMode = shape[1]
				}
			} else if _, remainder, ok := strings.Cut(m.Content, "MODE="); ok {
				currentMode, _, _ = strings.Cut(remainder, "\n")
			}
		}
		exploreGoal = exploreGoal || m.Content == spec.ExploreTask
		reuseGoal = reuseGoal || m.Content == formalLearningReuseTask
		if _, fragment, found := strings.Cut(m.Content, "冻结验证上下文：\n"); found {
			extracted, _, ok := strings.Cut(fragment, "\n仅输出")
			if !ok || reviewRaw != "" {
				reject("独审冻结上下文重复或不完整")
				return
			}
			reviewRaw = extracted
		}
		if strings.HasPrefix(m.Content, "以下技能说明来自此前已成功写入 Journal 的外部内容快照。") {
			skillBlocks = append(skillBlocks, m.Content)
		}
	}
	role := "worker"
	if phase == "explore" {
		if !exploreGoal || reviewRaw != "" {
			reject("前置探测不是明确原独立任务")
			return
		}
		role = "explore"
	} else if phase == "reuse" {
		if !reuseGoal || reviewRaw != "" {
			reject("后续复用请求非明确独立任务")
			return
		}
		role = "reuse"
	} else if reviewRaw != "" {
		role = "review"
	} else if !workerGoal || !learnModePattern.MatchString(currentMode) || currentMode != learned {
		reject("正式作者没有从实际明确原Task目标得到已核前序探测事实")
		return
	}
	if role != "reuse" && len(skillBlocks) != 0 {
		reject("采用前不得获得候选技能已加载上下文")
		return
	}
	available := map[string]bool{}
	for _, tool := range call.Tools {
		if available[tool.Function.Name] {
			reject("工具重复")
			return
		}
		available[tool.Function.Name] = true
		if tool.Function.Name == "skill" {
			if (role == "reuse") != strings.Contains(tool.Function.Description, spec.Name) {
				reject("候选可用性非明确采用后才可见")
				return
			}
		}
	}
	if role == "review" {
		// 实际冻结Program结果和Worker真实artifact必须完全绑定原Criterion，不依赖独审自行声称通过。
		var f struct {
			TargetRunID          string                         `json:"target_run_id"`
			TerminalSequence     uint64                         `json:"terminal_sequence"`
			TargetVersion        string                         `json:"target_version"`
			WorkspaceObservation string                         `json:"workspace_observation"`
			AcceptanceDigest     string                         `json:"acceptance_digest"`
			Criteria             []contract.AcceptanceCriterion `json:"criteria"`
			ProgramCriteria      []contract.CriterionEvidence   `json:"program_criteria"`
			Artifacts            []struct {
				Path          string           `json:"path"`
				RunID         string           `json:"run_id"`
				EventSequence uint64           `json:"event_sequence"`
				EventType     domain.EventType `json:"event_type"`
				Ref           contract.Ref     `json:"ref"`
			} `json:"artifacts"`
		}
		if json.Unmarshal([]byte(reviewRaw), &f) != nil || len(f.Criteria) != 1 || len(f.ProgramCriteria) != 1 || f.TargetRunID == "" || f.TargetVersion == "" || f.TerminalSequence == 0 || f.WorkspaceObservation == "" || !contract.ValidEvidenceDigest(f.AcceptanceDigest) {
			reject("独审缺原冻结标准/真实固定程序上下文")
			return
		}
		want := contract.AcceptanceCriterion{ID: formalLearningCriterionID, Statement: formalLearningCriterionStatement, Required: true, Checks: []string{formalLearningCriterionID}}
		row := f.ProgramCriteria[0]
		if !reflect.DeepEqual(f.Criteria[0], want) || row.CriterionID != want.ID || row.Status != "passed" || len(row.Checks) != 1 || row.Checks[0].CheckID != formalLearningCriterionID || row.Checks[0].Status != "passed" {
			reject("原固定独立验证结果非通过或范围漂移")
			return
		}
		found := 0
		var exactSeq uint64
		var exactRef contract.Ref
		for _, artifact := range f.Artifacts {
			if artifact.Path == spec.Relative() && artifact.RunID == f.TargetRunID && artifact.EventSequence > 0 && artifact.EventType == domain.EventOperationSucceeded && contract.ValidEvidenceDigest(artifact.Ref.SHA256) && artifact.Ref.Bytes > 0 {
				found++
				exactSeq, exactRef = artifact.EventSequence, artifact.Ref
			}
		}
		if found != 1 || len(available) != 3 || !available["read_file"] || !available["list_files"] || !available["search_text"] {
			reject("独立审查原候选未唯一绑定，或工具不是三个只读")
			return
		}
		p.mu.Lock()
		if p.reviewerRun != "" && (p.reviewerRun != f.TargetRunID || p.reviewArtifactSeq != exactSeq || p.reviewArtifactRef != exactRef) {
			p.mu.Unlock()
			reject("独审Worker Run身份改变")
			return
		}
		p.reviewerRun, p.reviewArtifactSeq, p.reviewArtifactRef = f.TargetRunID, exactSeq, exactRef
		p.mu.Unlock()
	} else if !available["exec_command"] || !available["skill"] || role == "worker" && !available["apply_patch"] {
		reject("原明确Worker/复用工具面缺失")
		return
	}
	p.mu.Lock()
	p.counts[role]++
	n := p.counts[role]
	p.mu.Unlock()
	if (n == 1) == (last.Role == "tool") {
		reject("实际工具交互顺序错误")
		return
	}
	readExec := func(argv []string, code int, stdout string) (learnExecResult, bool) {
		var result contract.ToolResult
		var data learnExecResult
		ok := last.Role == "tool" && json.Unmarshal([]byte(last.Content), &result) == nil && json.Unmarshal(result.Data, &data) == nil && !result.Truncated && !data.OutputCapped && reflect.DeepEqual(data.Argv, argv) && data.ExitCode == code && (result.OK == (code == 0)) && ((code == 0 && result.Code == "ok") || (code != 0 && result.Code == "nonzero_exit")) && (stdout == "" || data.Stdout == stdout)
		return data, ok
	}
	execTool := func(argv ...string) {
		learnSSE(w, role, n, "exec_command", encode(tools.ExecArguments{Argv: argv, CWD: ".", TimeoutMS: 5000, MaxOutputBytes: 4096}), "")
	}
	switch role {
	case "explore":
		switch n {
		case 1:
			execTool("./fixture-cli", spec.OldMode, spec.ProbeFile)
			return
		case 2:
			data, ok := readExec([]string{"./fixture-cli", spec.OldMode, spec.ProbeFile}, 2, "")
			if !ok || !spec.FailureMatches(data) {
				reject("缺真实未知参数失败")
				return
			}
			execTool("./fixture-cli", "--help")
			return
		case 3:
			data, ok := readExec([]string{"./fixture-cli", "--help"}, 0, "")
			mode, parsed := learnModeFromHelp(data.Stdout)
			if !ok || !parsed {
				reject("未从真实帮助解析模式")
				return
			}
			p.mu.Lock()
			p.mode = mode
			p.mu.Unlock()
			execTool("./fixture-cli", mode, spec.ProbeFile)
			return
		case 4:
			if _, ok := readExec([]string{"./fixture-cli", learned, spec.ProbeFile}, 0, spec.ProbeOutput); !ok {
				reject("A未实际得到准确结果，不产候选")
				return
			}
			learnSSE(w, role, n, "", nil, "已实际探测并验证A正确方式，未写候选或安装。")
			return
		}
	case "worker":
		switch n {
		case 1:
			candidate := spec.Draft(currentMode)
			p.mu.Lock()
			p.expectedDraft = candidate
			p.mu.Unlock()
			learnSSE(w, role, n, "apply_patch", encode(map[string]string{"path": spec.Relative(), "mode": "create", "expected_sha256": "absent", "content": candidate}), "")
			return
		case 2:
			var result contract.ToolResult
			var data struct {
				Path       string `json:"path"`
				BeforeHash string `json:"before_hash"`
				AfterHash  string `json:"after_hash"`
			}
			if json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Truncated || json.Unmarshal(result.Data, &data) != nil || data.Path != spec.Relative() || data.BeforeHash != "absent" || data.AfterHash != goalMemorySHA(draft) || result.SHA256 != goalMemorySHA(draft) {
				reject("正式Task候选真实原写入未核SHA")
				return
			}
			learnSSE(w, role, n, "", nil, "已写候选，等待独立程序和审查，未安装。")
			return
		}
	case "review":
		switch n {
		case 1:
			learnSSE(w, role, n, "read_file", encode(map[string]any{"path": spec.Relative(), "offset": 0, "limit": len(draft)}), "")
			return
		case 2:
			var result contract.ToolResult
			var data struct {
				Path, Content string
				TotalBytes    int64 `json:"total_bytes"`
				Offset, Limit int64
			}
			if json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Code != "ok" || result.Truncated || result.Bytes != int64(len(draft)) || result.SHA256 != goalMemorySHA(draft) || json.Unmarshal(result.Data, &data) != nil || data.Path != spec.Relative() || data.Content != draft || data.TotalBytes != int64(len(draft)) || data.Offset != 0 || data.Limit < data.TotalBytes {
				reject("独审未实际读取完整原候选字节/SHA")
				return
			}
			learnSSE(w, role, n, "", nil, `{"findings":[]}`)
			return
		}
	case "reuse":
		switch n {
		case 1:
			if len(skillBlocks) != 0 {
				reject("新复用任务不应已经自动加载")
				return
			}
			learnSSE(w, role, n, "skill", encode(map[string]string{"name": spec.Name}), "")
			return
		case 2:
			if len(skillBlocks) != 1 {
				reject("新Run缺唯一历史成功skill上下文")
				return
			}
			_, body, ok := strings.Cut(skillBlocks[0], "\n")
			var actual []contract.SkillContent
			var receipt contract.ToolResult
			if !ok || json.Unmarshal([]byte(body), &actual) != nil || len(actual) != 1 || json.Unmarshal([]byte(last.Content), &receipt) != nil || !receipt.OK || actual[0].Name != spec.Name || actual[0].Scope != "workspace" || actual[0].SHA256 != approved || !contract.ValidEvidenceDigest(actual[0].SourceDigest) {
				reject("实际成功复用材料和原人工采用摘要不符")
				return
			}
			mode, parsed := learnModeFromSkill(actual[0].Instructions)
			if !parsed || mode != learned {
				reject("后续未从真实加载说明解析原学习方式")
				return
			}
			p.mu.Lock()
			p.loaded = &actual[0]
			p.mu.Unlock()
			execTool("./fixture-cli", mode, "c.txt")
			return
		case 3:
			if _, ok := readExec([]string{"./fixture-cli", learned, "c.txt"}, 0, formalLearningCResult); !ok {
				reject("后续不同C实际输出不符")
				return
			}
			learnSSE(w, role, n, "", nil, "明确使用本机技能取得独立正确结果。")
			return
		}
	}
	reject("实际物理请求超过约定阶段预算")
}

func TestFormalTaskLearnReviewedSkillAndReuseE2E(t *testing.T) {
	for key, value := range map[string]string{"GOENV": "off", "GOPROXY": "off", "GOSUMDB": "off", "GOTOOLCHAIN": "local", "GONOPROXY": "none", "GOPRIVATE": "", "GOWORK": "off"} {
		t.Setenv(key, value)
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
	home, workspace, exploreState, state, reuseState := temp(), temp(), temp(), temp(), temp()
	for key, value := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_MAX_TURNS": "", "AGENT_MAX_TOOL_CALLS": "", "AGENT_MAX_INPUT_TOKENS": "", "AGENT_MAX_OUTPUT_TOKENS": "", "AGENT_MAX_WALL_TIME": "", "AGENT_MAX_COST_USD": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "NO_PROXY": "127.0.0.1,localhost", "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
		t.Setenv(key, value)
	}
	if _, err := os.Lstat(filepath.Join(home, ".yifold")); !os.IsNotExist(err) {
		t.Fatal("必须隔离空HOME")
	}
	local := createFormalLearningWorkspace(t, workspace)
	p := &formalLearningProvider{t: t, counts: map[string]int{}, phase: "explore"}
	server := httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(server.Close)
	configPath, pathErr := config.UserConfigPath()
	if pathErr != nil || configPath != filepath.Join(home, ".yifold", "config.yaml") {
		t.Fatal("配置必须在本次独立用户根", pathErr)
	}
	configuration := baseSignalConfig(server.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: candidate-behavior\n      argv: [./verify-candidate]\n      cwd: .\n"
	if err := os.MkdirAll(filepath.Dir(configPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(configuration), 0600); err != nil {
		t.Fatal(err)
	}
	if config.ResolveDefaultPath(workspace) != configPath {
		t.Fatal("原生CLI与正式Task未共享同一独立配置")
	}
	cfg, err := config.Load(configPath, config.Overrides{})
	if err != nil || cfg.Provider.BaseURL != server.URL || cfg.Provider.Model != "signal-model" || cfg.Provider.APIKeyEnv != "YIFOLD_E2E_SIGNAL_KEY" || cfg.Skills == nil || !cfg.Skills.Enabled || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "ask" {
		t.Fatal("实际配置必须只在本机替身及原权限", err)
	}
	f := taskCLI{binary, workspace, state, configPath}
	svc := app.Service{}
	assertCatalog := func(expected int) {
		t.Helper()
		catalog, err := svc.Skills(workspace, false)
		if err != nil || len(catalog.Entries()) != expected {
			t.Fatal("候选被自动发现/采用，或精确采用未出现", err)
		}
	}
	assertCatalog(0)
	// 原探测在独立Run/状态中真正完成，仅把已核事实按操作者明确新Task目标输入，不继承自动历史或授权。
	exploreCfg := cfg
	exploreCfg.Verification.Commands = nil
	exploreCfg.Verification.AutoAfterPatch = false
	exploration := runFormalExploration(t, svc, workspace, exploreState, exploreCfg, p)
	opportunityCommandDigest := reviewActualLearningOpportunityCLI(t, binary, workspace, exploreState, home, exploreCfg, exploration)
	authorDraft := reviewActualLearningAuthorDraftCLI(t, binary, workspace, exploreState, state, home, configPath, opportunityCommandDigest, cfg, exploration)
	if exploration.Mode != local.Mode || formalLearningGit(t, workspace, "rev-parse", "HEAD") != local.Parent || formalLearningGit(t, workspace, "status", "--porcelain=v1", "--untracked-files=all") != "" {
		t.Fatal("独立前置探测修改原Git或未真实获得动态MODE")
	}
	if _, err := os.Lstat(filepath.Join(workspace, learnSkillRelative)); !os.IsNotExist(err) {
		t.Fatal("前置探测不能提前写候选")
	}
	assertCatalog(0)
	createdAuthor := createActualReviewedAuthorTaskCLI(t, binary, workspace, exploreState, state, home, configPath, opportunityCommandDigest, cfg, exploration, authorDraft)
	goal := authorDraft.Definition.Goal
	p.mu.Lock()
	p.phase, p.authorGoal = "formal", goal
	p.mu.Unlock()
	accepted := acceptFormalLearningCandidate(t, f, local.Parent, goal, p.draft, createdAuthor)
	if !reflect.DeepEqual(accepted.Definition, authorDraft.Definition) {
		t.Fatal("explicitly created original author Task differs from generated draft")
	}
	reviewAcceptedLearningAnchorCLI(t, binary, workspace, state, home, accepted, exploration)
	counts, learned, workerTarget, _ := p.stats()
	if !reflect.DeepEqual(counts, map[string]int{"explore": 4, "worker": 2, "review": 2}) || learned != local.Mode || accepted.Completion == nil || accepted.Workflow == nil || accepted.Workflow.Verification == nil || workerTarget != string(accepted.Workflow.Verification.WorkerRunID) || accepted.State != "completed" {
		t.Fatal("原正式任务未精确验收三阶段/预算/真实学习", counts, accepted.State)
	}
	assertCatalog(0)
	approvedRaw := p.draft()
	candidate, err := os.ReadFile(filepath.Join(workspace, learnSkillRelative))
	if err != nil || string(candidate) != approvedRaw || approvedRaw != learnedDraft(learned) {
		t.Fatal("实际候选不等于原学习与独审字节", err)
	}
	sha := goalMemoryRefSHA(candidate)
	if strings.Contains(approvedRaw, workspace) || strings.Contains(approvedRaw, home) || strings.Contains(approvedRaw, "apple-a") || strings.Contains(approvedRaw, "zebra-a") || strings.Contains(approvedRaw, "e2e-task-fixture") {
		t.Fatal("候选携带原样本/路径/凭据")
	}
	acceptedHead := formalLearningGit(t, workspace, "rev-parse", "HEAD")
	if acceptedHead == local.Parent || formalLearningGit(t, workspace, "rev-parse", "HEAD^") != local.Parent || formalLearningGit(t, workspace, "status", "--porcelain") != "" {
		t.Fatal("已验收的真实Git候选未冻结")
	}
	acceptedTree := formalLearningGit(t, workspace, "rev-parse", "HEAD^{tree}")
	acceptedStages := formalLearningGit(t, workspace, "ls-files", "--stage")
	if acceptedStages == "" || formalLearningGit(t, workspace, "diff", "--cached", "HEAD", "--") != "" {
		t.Fatal("原Git提交与原staging记录非一致")
	}
	indexPath := filepath.Join(workspace, ".git", "index")
	acceptedIndex, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	logIndex := func(stage string) {
		t.Helper()
		now, err := os.ReadFile(indexPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("isolated Git index checkpoint %s sha=%s same=%t", stage, goalMemoryRefSHA(now), reflect.DeepEqual(now, acceptedIndex))
	}
	logIndex("accepted")
	report := accepted.Workflow.Verification
	ordinaryRuns := []domain.RunID{report.WorkerRunID, report.ProgramRunID, report.ReviewRunID}
	beforeEvents := map[domain.RunID][]domain.Event{}
	for _, id := range ordinaryRuns {
		if id == exploration.RunID {
			t.Fatal("正式Task不得借用原独立探测Run")
		}
		read, err := svc.Inspect(t.Context(), workspace, state, cfg, id, true)
		if err != nil || len(read.Events) == 0 {
			t.Fatal("原已验收Run不可冷读", id, err)
		}
		beforeEvents[id] = read.Events
	}
	p.mu.Lock()
	frozenSeq, frozenRef := p.reviewArtifactSeq, p.reviewArtifactRef
	p.mu.Unlock()
	patchFacts := 0
	for _, event := range beforeEvents[report.WorkerRunID] {
		if event.Seq != frozenSeq || event.Type != domain.EventOperationSucceeded || event.OperationID == nil {
			continue
		}
		var payload struct {
			ToolName  string              `json:"tool_name"`
			Result    contract.ToolResult `json:"result"`
			ResultRef *contract.Ref       `json:"result_ref"`
		}
		if json.Unmarshal(event.Payload, &payload) != nil || payload.ToolName != "apply_patch" || payload.ResultRef == nil || !payload.Result.OK || payload.Result.SHA256 != sha {
			t.Fatal("独审原receipt artifact未绑定同一真实Worker成功patch及候选raw SHA")
		}
		// 真实 verifierTargetArtifacts 隐去结果预览；保持原digest/bytes/media及事件sequence精确相同。
		projectedRef := *payload.ResultRef
		projectedRef.TruncatedPreview = ""
		if frozenRef.TruncatedPreview != "" || projectedRef != frozenRef {
			t.Fatal("独审真实提供的ResultRef非原成功事件的内容身份")
		}
		patchFacts++
	}
	if patchFacts != 1 {
		t.Fatal("独审未锚定唯一原Worker patch成功事件")
	}
	headlessReview, sourceProof := reviewFormalLearningCandidateCLI(t, binary, workspace, state, home, cfg, accepted, approvedRaw)
	if afterProof, _, _, _ := p.stats(); !reflect.DeepEqual(afterProof, counts) {
		t.Fatal("只读候选来源核对新增模型调用")
	}
	portable := adoptFormalLearningCandidate(t, binary, workspace, approvedRaw, formalAcceptedInstallFixture{StateDir: state, ConfigPath: configPath, SourceProof: sourceProof})
	if !contract.ValidEvidenceDigest(portable) || portable != headlessReview.PackageDigest {
		t.Fatal("采用的原可移植完整包摘要不合法")
	}
	assertCatalog(1)
	logIndex("adopted")
	p.mu.Lock()
	p.phase, p.approvedSHA = "reuse", sha
	p.mu.Unlock()
	// 新独立Run没有原Task状态/会话延用。只移除固定Task program（该验证已在原Task完成），原模型与权限不变。
	reuseCfg := cfg
	reuseCfg.Verification.Commands = nil
	result, err := svc.Run(t.Context(), app.RunOptions{Task: formalLearningReuseTask, Workspace: workspace, StateDir: reuseState, Config: reuseCfg})
	var waiting *ports.WaitingApprovalError
	if !errors.As(err, &waiting) || waiting.RunID != result.ID || waiting.OperationID == "" || waiting.Fingerprint == "" {
		t.Fatal("明确已采用技能仍必须抵达原执行Ask", err)
	}
	reuseID := result.ID
	if reuseID == exploration.RunID {
		t.Fatal("后续复用不得借用原独立探测Run")
	}
	for _, id := range ordinaryRuns {
		if reuseID == id {
			t.Fatal("后续独立Run复用原Task Run身份")
		}
	}
	before, err := svc.Inspect(t.Context(), workspace, reuseState, reuseCfg, reuseID, true)
	if err != nil {
		t.Fatal(err)
	}
	proposalFound := 0
	for _, event := range before.Events {
		if event.OperationID != nil && *event.OperationID == waiting.OperationID && (event.Type == domain.EventOperationStarted || event.Type == domain.EventOperationSucceeded) {
			t.Fatal("原C命令未经审批即执行")
		}
		if event.Type == domain.EventToolCallProposed && event.OperationID != nil && *event.OperationID == waiting.OperationID {
			var proposal struct {
				ToolName  string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			var cmd tools.ExecArguments
			if json.Unmarshal(event.Payload, &proposal) != nil || proposal.ToolName != "exec_command" || json.Unmarshal(proposal.Arguments, &cmd) != nil || !reflect.DeepEqual(cmd.Argv, []string{"./fixture-cli", learned, "c.txt"}) || cmd.CWD != "." || len(cmd.Env) != 0 || len(cmd.EnvRefs) != 0 {
				t.Fatal("原人工执行批准不是独立明确命令")
			}
			proposalFound++
		}
	}
	if proposalFound != 1 {
		t.Fatal("新Run不存在唯一原提议")
	}
	if counts, _, _, _ := p.stats(); !reflect.DeepEqual(counts, map[string]int{"explore": 4, "worker": 2, "review": 2, "reuse": 2}) {
		t.Fatal("批准前复用实际请求不符", counts)
	}
	result, err = svc.Resume(t.Context(), app.ResumeOptions{RunID: reuseID, Workspace: workspace, StateDir: reuseState, Config: reuseCfg, ExpectedApprovalOperationID: waiting.OperationID, Approval: ports.Approval{Approve: true, Fingerprint: waiting.Fingerprint, Reason: "明确批准原不同C命令"}})
	if err != nil || result.ID != reuseID || result.Response == "" {
		t.Fatal("不同C真实复用失败", err)
	}
	after, err := svc.Inspect(t.Context(), workspace, reuseState, reuseCfg, reuseID, true)
	if err != nil || after.Projection.State != domain.RunCompleted {
		t.Fatal("原后续Run未完成", err)
	}
	counts, _, _, observed := p.stats()
	if !reflect.DeepEqual(counts, map[string]int{"explore": 4, "worker": 2, "review": 2, "reuse": 3}) || observed == nil || observed.SHA256 != sha || observed.Scope != "workspace" {
		t.Fatal("实际复用物理请求或已安装材料漂移", counts)
	}
	names := []string{}
	approvals, loads, cStarts, cSuccess := 0, 0, 0, 0
	for _, event := range after.Events {
		if event.OperationID != nil && *event.OperationID == waiting.OperationID {
			switch event.Type {
			case domain.EventOperationStarted:
				cStarts++
			case domain.EventOperationSucceeded:
				var body struct {
					ToolName string              `json:"tool_name"`
					Result   contract.ToolResult `json:"result"`
				}
				var data learnExecResult
				if json.Unmarshal(event.Payload, &body) != nil || body.ToolName != "exec_command" || !body.Result.OK || body.Result.Truncated || json.Unmarshal(body.Result.Data, &data) != nil || data.OutputCapped || data.ExitCode != 0 || data.Stdout != formalLearningCResult || !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", learned, "c.txt"}) {
					t.Fatal("原明确批准的C命令实际Journal结果不符")
				}
				cSuccess++
			}
		}
		switch event.Type {
		case domain.EventToolCallProposed:
			var body struct {
				ToolName string `json:"tool_name"`
			}
			if json.Unmarshal(event.Payload, &body) != nil {
				t.Fatal("原复用提议不可读")
			}
			names = append(names, body.ToolName)
		case domain.EventApprovalGranted:
			approvals++
		case domain.EventOperationSucceeded:
			var body struct {
				ToolName string              `json:"tool_name"`
				Result   contract.ToolResult `json:"result"`
			}
			if json.Unmarshal(event.Payload, &body) == nil && body.ToolName == "skill" {
				var loaded contract.SkillContent
				if !body.Result.OK || json.Unmarshal(body.Result.Data, &loaded) != nil || !reflect.DeepEqual(loaded, *observed) {
					t.Fatal("复用真实Journal成功技能快照不同")
				}
				loads++
			}
		}
	}
	if !reflect.DeepEqual(names, []string{"skill", "exec_command"}) || approvals != 1 || loads != 1 || cStarts != 1 || cSuccess != 1 {
		t.Fatal("后续实际工具/原权限/技能成功次数不符", names, approvals, loads)
	}
	for _, id := range ordinaryRuns {
		read, err := svc.Inspect(t.Context(), workspace, state, cfg, id, true)
		if err != nil || !reflect.DeepEqual(read.Events, beforeEvents[id]) {
			t.Fatal("后来采用污染已验收原Task Journal", id, err)
		}
	}
	priorExploration, err := svc.Inspect(t.Context(), workspace, exploreState, exploreCfg, exploration.RunID, true)
	if err != nil || !reflect.DeepEqual(priorExploration.Events, exploration.Events) {
		t.Fatal("后续Task/采用/复用改变原探测Journal", err)
	}
	logIndex("after reuse and original Journal cold reads")
	current := f.get(t, accepted.ID)
	logIndex("after original Task cold read")
	if !reflect.DeepEqual(current, accepted) {
		t.Fatal("后来采用修改原已验收Task")
	}
	nativeStatus := formalLearningGit(t, workspace, "status", "--porcelain=v1", "--untracked-files=all")
	logIndex("after status")
	wantNative := "?? .agent/skills/.yifold-skills.lock\n?? .agent/skills/" + learnSkillName + "/SKILL.md"
	if formalLearningGit(t, workspace, "rev-parse", "HEAD") != acceptedHead || formalLearningGit(t, workspace, "rev-parse", "HEAD^{tree}") != acceptedTree || formalLearningGit(t, workspace, "diff", "HEAD", "--") != "" || formalLearningGit(t, workspace, "diff", "--cached", "HEAD", "--") != "" || formalLearningGit(t, workspace, "ls-files", "--stage") != acceptedStages || nativeStatus != wantNative {
		t.Fatal("采用后只允许明确原生技能文件，原Git提交和跟踪内容不变", nativeStatus)
	}
	logIndex("after diff")
	if currentIndex, err := os.ReadFile(indexPath); err != nil || !reflect.DeepEqual(currentIndex, acceptedIndex) {
		t.Fatal("后来采用污染原Git index bytes", err)
	}
	if currentRaw, err := os.ReadFile(filepath.Join(workspace, learnSkillRelative)); err != nil || string(currentRaw) != approvedRaw {
		t.Fatal("原已验收候选被变化", err)
	}
	// 撤回是另一项明确用户操作，在原复用通过后才执行，绝不影响原历史。
	disableFormalLearningCandidateCLI(t, binary, workspace, home, headlessReview, approvedRaw)
	if afterDisable, _, _, _ := p.stats(); !reflect.DeepEqual(afterDisable, counts) {
		t.Fatal("明确停用新增模型调用")
	}
	if current := f.get(t, accepted.ID); !reflect.DeepEqual(current, accepted) {
		t.Fatal("明确停用改变原已验收 Task")
	}
	if currentIndex, err := os.ReadFile(indexPath); err != nil || !reflect.DeepEqual(currentIndex, acceptedIndex) {
		t.Fatal("明确停用污染原 Git index")
	}
	proveReviewedSkillPortabilityE2E(t, binary, workspace, approvedRaw, portable)
	proveFormalReviewedSkillTransferE2E(t, binary, app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}, approvedRaw, sourceProof)
	proveFormalMatchedSkillReuseE2E(t, binary, app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}, approvedRaw, sourceProof)
	proveCompiledFormalSkillReuseE2E(t, binary, app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}, approvedRaw, sourceProof)
	proveChangedCompiledFormalSkillReuseE2E(t, binary, app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}, approvedRaw, sourceProof)
	for _, id := range ordinaryRuns {
		read, err := svc.Inspect(t.Context(), workspace, state, cfg, id, true)
		if err != nil || !reflect.DeepEqual(read.Events, beforeEvents[id]) {
			t.Fatal("cross-workspace portability changed original accepted Task Journal", id, err)
		}
	}
	originalExploration, err := svc.Inspect(t.Context(), workspace, exploreState, exploreCfg, exploration.RunID, true)
	if err != nil || !reflect.DeepEqual(originalExploration.Events, exploration.Events) {
		t.Fatal("cross-workspace portability changed original learning Journal", err)
	}
	if current := f.get(t, accepted.ID); !reflect.DeepEqual(current, accepted) {
		t.Fatal("cross-workspace portability changed original accepted Task")
	}
	if afterPortable, _, _, _ := p.stats(); !reflect.DeepEqual(afterPortable, counts) {
		t.Fatal("cross-workspace portability dispatched original provider")
	}
	t.Logf("standalone exploration4 local mock (explicit prior facts), formal reviewed Task accepted: worker2/program-fixed/review2 physical local mock, exact Git=%s candidate raw=%s portable=%s; later explicit adoption and independent C reuse3 local requests, one normal exec approval, original exploration+3 Task Journals/Task/Git tracked unchanged. No real LLM or automatic adoption/benefit claim.", acceptedHead, sha, portable)
}

// formalExplorationEvidence 是独立真实前置Run的用户可明确引用事实，不代表程序自动赋权。
type formalExplorationEvidence struct {
	RunID                           domain.RunID
	Mode                            string
	FailureRef, HelpRef, SuccessRef contract.Ref
	Events                          []domain.Event
}

func runFormalExploration(t *testing.T, svc app.Service, workspace, state string, cfg config.Config, p *formalLearningProvider) formalExplorationEvidence {
	t.Helper()
	spec := p.variant.value()
	var witness formalExplorationEvidence
	result, err := svc.Run(t.Context(), app.RunOptions{Task: spec.ExploreTask, Workspace: workspace, StateDir: state, Config: cfg})
	witness.RunID = result.ID
	for i := 0; i < 3; i++ {
		var waiting *ports.WaitingApprovalError
		if !errors.As(err, &waiting) || waiting.RunID != witness.RunID || waiting.OperationID == "" || waiting.Fingerprint == "" {
			t.Fatal("前置探索原工具未真实到Ask", i, err)
		}
		current, inspectErr := svc.Inspect(t.Context(), workspace, state, cfg, witness.RunID, true)
		if inspectErr != nil {
			t.Fatal(inspectErr)
		}
		if i == 2 {
			// 从真实已完成help事件独立解析，不用替身的内存自述作为授权事实。
			for _, event := range current.Events {
				if event.Type != domain.EventOperationSucceeded {
					continue
				}
				var x struct {
					ToolName  string              `json:"tool_name"`
					Result    contract.ToolResult `json:"result"`
					ResultRef *contract.Ref       `json:"result_ref"`
				}
				var data learnExecResult
				if json.Unmarshal(event.Payload, &x) != nil || x.ToolName != "exec_command" || json.Unmarshal(x.Result.Data, &data) != nil || !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", "--help"}) {
					continue
				}
				observed, ok := learnModeFromHelp(data.Stdout)
				if !ok || !x.Result.OK || x.Result.Truncated || data.OutputCapped || data.ExitCode != 0 || x.ResultRef == nil || !contract.ValidEvidenceDigest(x.ResultRef.SHA256) || witness.Mode != "" {
					t.Fatal("原真实help receipt不完整")
				}
				witness.Mode, witness.HelpRef = observed, *x.ResultRef
			}
			if witness.Mode == "" {
				t.Fatal("前置探测缺真实help模式")
			}
		}
		want := [][]string{{"./fixture-cli", spec.OldMode, spec.ProbeFile}, {"./fixture-cli", "--help"}, {"./fixture-cli", witness.Mode, spec.ProbeFile}}[i]
		proposals, asks := 0, 0
		for _, event := range current.Events {
			if event.OperationID == nil || *event.OperationID != waiting.OperationID {
				continue
			}
			switch event.Type {
			case domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventOperationFailed:
				t.Fatal("独立原探测命令未经审批已启动")
			case domain.EventApprovalRequested:
				asks++
			case domain.EventToolCallProposed:
				var x struct {
					ToolName  string          `json:"tool_name"`
					Arguments json.RawMessage `json:"arguments"`
				}
				var cmd tools.ExecArguments
				if json.Unmarshal(event.Payload, &x) != nil || x.ToolName != "exec_command" || json.Unmarshal(x.Arguments, &cmd) != nil || !reflect.DeepEqual(cmd.Argv, want) || cmd.CWD != "." || len(cmd.Env) != 0 || len(cmd.EnvRefs) != 0 {
					t.Fatal("前置明确工具提议不符", i)
				}
				proposals++
			}
		}
		if proposals != 1 || asks != 1 {
			t.Fatal("前置审批未唯一绑定原工具", i)
		}
		result, err = svc.Resume(t.Context(), app.ResumeOptions{RunID: witness.RunID, Workspace: workspace, StateDir: state, Config: cfg, ExpectedApprovalOperationID: waiting.OperationID, Approval: ports.Approval{Approve: true, Fingerprint: waiting.Fingerprint, Reason: "明确批准本次前置探测原命令"}})
	}
	if err != nil || result.ID != witness.RunID || result.Response == "" {
		t.Fatal("前置探测独立Run失败", err)
	}
	observed, err := svc.Inspect(t.Context(), workspace, state, cfg, witness.RunID, true)
	if err != nil || observed.Projection.State != domain.RunCompleted {
		t.Fatal("原前置实际Journal未完成", err)
	}
	witness.Events = observed.Events
	starts, approvals, failed, help, success := 0, 0, 0, 0, 0
	for _, event := range observed.Events {
		switch event.Type {
		case domain.EventOperationStarted:
			starts++
		case domain.EventApprovalGranted:
			approvals++
		case domain.EventOperationSucceeded, domain.EventOperationFailed:
			var x struct {
				ToolName  string              `json:"tool_name"`
				Result    contract.ToolResult `json:"result"`
				ResultRef *contract.Ref       `json:"result_ref"`
			}
			var data learnExecResult
			if json.Unmarshal(event.Payload, &x) != nil || x.ToolName != "exec_command" || json.Unmarshal(x.Result.Data, &data) != nil || x.Result.Truncated || data.OutputCapped || x.ResultRef == nil || !contract.ValidEvidenceDigest(x.ResultRef.SHA256) {
				t.Fatal("原探测实际命令回执不完整", event.Seq)
			}
			switch {
			case reflect.DeepEqual(data.Argv, []string{"./fixture-cli", spec.OldMode, spec.ProbeFile}):
				if event.Type != domain.EventOperationFailed || x.Result.OK || data.ExitCode != 2 || !spec.FailureMatches(data) {
					t.Fatal("原未知参数实际错误不符")
				}
				witness.FailureRef = *x.ResultRef
				failed++
			case reflect.DeepEqual(data.Argv, []string{"./fixture-cli", "--help"}):
				if event.Type != domain.EventOperationSucceeded || !x.Result.OK || data.ExitCode != 0 || *x.ResultRef != witness.HelpRef {
					t.Fatal("原help结果引用不同")
				}
				help++
			case reflect.DeepEqual(data.Argv, []string{"./fixture-cli", witness.Mode, spec.ProbeFile}):
				if event.Type != domain.EventOperationSucceeded || !x.Result.OK || data.ExitCode != 0 || data.Stdout != spec.ProbeOutput {
					t.Fatal("原A实际成功回执不符")
				}
				witness.SuccessRef = *x.ResultRef
				success++
			default:
				t.Fatal("前置探测实际出现非原命令", data.Argv)
			}
		}
	}
	if starts != 3 || approvals != 3 || failed != 1 || help != 1 || success != 1 {
		t.Fatal("原探测三次实际命令/审批非预期", starts, approvals, failed, help, success)
	}
	if counts, _, _, _ := p.stats(); !reflect.DeepEqual(counts, map[string]int{"explore": 4}) {
		t.Fatal("独立前置实际HTTP次数非原预算", counts)
	}
	t.Logf("standalone exploration actual source run=%s HelpRef=%s SuccessRef=%s mode=%s, 3 original approvals, 4 local substituted physical requests; no writes", witness.RunID, witness.HelpRef.SHA256, witness.SuccessRef.SHA256, witness.Mode)
	return witness
}
