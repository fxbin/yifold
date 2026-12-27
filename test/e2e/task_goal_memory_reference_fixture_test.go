//go:build e2e

// [INPUT]: B42 的真实临时 Git/Go 工程，以及独立的本机 HTTP 替身。
// [OUTPUT]: 记录目标 Worker 实际发送的唯一明确历史参考，另以固定工具回执和程序证据核对两批真实工作。
// [POS]: 仅 e2e 合成数据，无真实模型、外网、用户仓库；不以确定性替身证明记忆收益。
package e2e_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/userdir"
)

const (
	goalMemorySharedCriterionID = "shared-regression"
	goalMemorySharedStatement   = "保持整个工程固定回归检查通过"
	goalMemorySharedCheck       = "all-test"
	goalMemoryKind              = "yifold.goal-worker-memory-reference.v1"
	goalMemoryBoundary          = "历史参考，必须在当前任务重新验证；不授予权限，不代表本次验收，不证明经验收益。"
)

type goalMemoryWireObservation struct {
	Ordinal  int
	SHA256   string
	Material string
	Block    string
}

type goalMemoryReferenceFixture struct {
	*twoRoundGoalFixture
	scope                 app.TaskScope
	mu                    sync.Mutex
	requests              twoRoundProviderCounts
	expected              *app.GoalWorkerMemoryApplicationReview
	wire                  []goalMemoryWireObservation
	observeMissingMemory  bool // 仅中断安全RED夹具显式开启。
	missingMemoryOrdinals []int
}

func newGoalMemoryReferenceFixture(t *testing.T) *goalMemoryReferenceFixture {
	t.Helper()
	// 保留纯构建依赖缓存位置，避免空 HOME 后意外重新下载依赖。
	// 查询仅返回这两个 Go 缓存路径，不读取或输出用户规约/凭据。
	cacheQuery := exec.Command("go", "env", "GOMODCACHE", "GOCACHE")
	cacheQuery.Env = append(os.Environ(), "GOENV=off", "GOTOOLCHAIN=local", "GOWORK=off", "GOPROXY=off")
	cacheRaw, err := cacheQuery.Output()
	cachePaths := strings.Split(strings.TrimSpace(string(cacheRaw)), "\n")
	if err != nil || len(cachePaths) != 2 || !filepath.IsAbs(cachePaths[0]) || !filepath.IsAbs(cachePaths[1]) {
		t.Fatal("无法确定离线 Go 构建缓存")
	}
	home := t.TempDir()
	for key, value := range map[string]string{
		"HOME": home, "USERPROFILE": home,
		"YIFOLD_HOME":     filepath.Join(home, ".yifold"),
		"XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_STATE_HOME": filepath.Join(home, "state"),
		"XDG_CACHE_HOME": filepath.Join(home, "cache"), "XDG_DATA_HOME": filepath.Join(home, "data"),
		"GOPATH": filepath.Join(home, "go"), "GOMODCACHE": cachePaths[0], "GOCACHE": cachePaths[1],
		"GOENV": "off", "GOWORK": "off", "GOTOOLCHAIN": "local", "GOPROXY": "off", "GOSUMDB": "off",
		"GONOPROXY": "none", "GOPRIVATE": "", "GONOSUMDB": "", "GOINSECURE": "", "GOFLAGS": "",
		"HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "",
		"NO_PROXY": "127.0.0.1,localhost", "no_proxy": "127.0.0.1,localhost",
		"AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_MAX_TURNS": "",
		"AGENT_MAX_TOOL_CALLS": "", "AGENT_MAX_INPUT_TOKENS": "", "AGENT_MAX_OUTPUT_TOKENS": "",
		"AGENT_MAX_WALL_TIME": "", "AGENT_MAX_COST_USD": "", "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture",
	} {
		t.Setenv(key, value)
	}
	root, err := userdir.Root()
	if err != nil || root != filepath.Join(home, ".yifold") {
		t.Fatal("测试未隔离 YiFold 用户根")
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatal("临时 YiFold 用户根必须为空且不存在")
	}
	base := newTwoRoundGoalFixture(t)
	f := &goalMemoryReferenceFixture{twoRoundGoalFixture: base}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.receive(t, w, r)
	}))
	t.Cleanup(server.Close)

	// 只替换本夹具生成的本机endpoint，原三条固定Go检查、权限、预算、源文件及测试不变。
	raw, err := os.ReadFile(base.config)
	if err != nil {
		t.Fatal(err)
	}
	_, old, found := strings.Cut(string(raw), "  base_url: ")
	oldURL, _, line := strings.Cut(old, "\n")
	if !found || !line || !strings.HasPrefix(oldURL, "http://127.0.0.1:") ||
		strings.Count(string(raw), "  base_url: "+oldURL+"\n") != 1 {
		t.Fatal("B42夹具不是独立本机endpoint")
	}
	updated := strings.Replace(string(raw), "  base_url: "+oldURL+"\n", "  base_url: "+server.URL+"\n", 1)
	if err := os.WriteFile(base.config, []byte(updated), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(base.config, config.Overrides{})
	if err != nil || cfg.Provider.BaseURL != server.URL || cfg.Provider.Model != "signal-model" || cfg.Provider.APIKeyEnv != "YIFOLD_E2E_SIGNAL_KEY" {
		t.Fatal("替身endpoint未冻结", err)
	}
	f.scope = app.TaskScope{Workspace: base.workspace, StateDir: base.state, Config: cfg}
	t.Cleanup(func() {
		if base.counts() != (twoRoundProviderCounts{}) {
			t.Error("旧B42端点意外收到请求；B51不能回退")
		}
	})
	return f
}

func (f *goalMemoryReferenceFixture) counts() twoRoundProviderCounts {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests
}

func (f *goalMemoryReferenceFixture) memoryObservations() []goalMemoryWireObservation {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]goalMemoryWireObservation(nil), f.wire...)
}

func (f *goalMemoryReferenceFixture) expectMemory(t *testing.T, review app.GoalWorkerMemoryApplicationReview) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.expected != nil || f.requests.TripleWorker != 0 || len(f.wire) != 0 ||
		!contract.ValidEvidenceDigest(review.MaterialSHA256) || !contract.ValidEvidenceDigest(review.Reference.Digest) ||
		review.Reference.CriterionID != goalMemorySharedCriterionID {
		t.Fatal("必须在原目标首次派发前绑定唯一已审历史参考")
	}
	f.expected = &review
}

func goalMemorySHA(s string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s)))
}

// receive 直接验证真正物理HTTP消息，记忆块从原始user消息剥离只作测试核验，
// 不改发送给YiFold的输入或回执。A和普通B不允许任何历史参考块，独审亦不得携带它。
func (f *goalMemoryReferenceFixture) receive(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	var call struct {
		Model    string          `json:"model"`
		Messages []ports.Message `json:"messages"`
		Tools    []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	reject := func(reason string) {
		t.Error(reason)
		w.WriteHeader(http.StatusBadRequest)
	}
	if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" ||
		r.Header.Get("Authorization") != "Bearer e2e-task-fixture" ||
		json.NewDecoder(r.Body).Decode(&call) != nil || call.Model != "signal-model" || len(call.Messages) == 0 {
		reject("B51本机替身收到不合约HTTP请求")
		return
	}
	var review, double, triple bool
	var memoryBlocks []goalMemoryWireObservation
	var reviewContext string
	prefix := agent.SessionContextBlock("")
	for _, message := range call.Messages {
		if strings.Contains(message.Content, goalMemoryKind) || strings.Contains(message.Content, goalMemoryBoundary) {
			if message.Role != "user" || !strings.HasPrefix(message.Content, prefix) {
				reject("历史参考必须是独立会话背景user块，不能进入system/原任务/工具")
				return
			}
			raw := strings.TrimPrefix(message.Content, prefix)
			if agent.SessionContextBlock(raw) != message.Content {
				reject("历史参考块内容发生变形")
				return
			}
			memoryBlocks = append(memoryBlocks, goalMemoryWireObservation{SHA256: goalMemorySHA(raw), Material: raw, Block: message.Content})
			continue
		}
		if message.Role != "user" {
			continue
		}
		if strings.HasPrefix(message.Content, prefix) {
			reject("本夹具未授权额外普通会话前情")
			return
		}
		if strings.Contains(message.Content, "前次固定程序检查") {
			reject("本夹具没有返工授权")
			return
		}
		if _, tail, ok := strings.Cut(message.Content, "冻结验证上下文：\n"); ok {
			// 仅原Review请求使用冻结验证上下文；不从前驱历史块判定当前任务。
			body, _, cut := strings.Cut(tail, "\n仅输出")
			if !cut || review {
				reject("独立审查上下文不完整或重复")
				return
			}
			review, reviewContext = true, body
		} else {
			double = double || strings.Contains(message.Content, "Double")
			triple = triple || strings.Contains(message.Content, "Triple")
		}
	}
	var frozen struct {
		TargetRunID          string                         `json:"target_run_id"`
		TerminalSequence     uint64                         `json:"terminal_sequence"`
		TargetVersion        string                         `json:"target_version"`
		WorkspaceObservation string                         `json:"workspace_observation"`
		AcceptanceDigest     string                         `json:"acceptance_digest"`
		Criteria             []contract.AcceptanceCriterion `json:"criteria"`
		ProgramCriteria      []contract.CriterionEvidence   `json:"program_criteria"`
		Artifacts            []struct {
			Path  string       `json:"path"`
			RunID string       `json:"run_id"`
			Ref   contract.Ref `json:"ref"`
		} `json:"artifacts"`
	}
	if review {
		if json.Unmarshal([]byte(reviewContext), &frozen) != nil || len(frozen.Criteria) != 2 || len(frozen.ProgramCriteria) != 2 ||
			frozen.TargetRunID == "" || frozen.TargetVersion == "" || frozen.TerminalSequence == 0 ||
			frozen.WorkspaceObservation == "" || !contract.ValidEvidenceDigest(frozen.AcceptanceDigest) {
			reject("独审未收到两项原冻结验收及实际程序上下文")
			return
		}
		for _, criterion := range frozen.Criteria {
			double = double || criterion.ID == "double"
			triple = triple || criterion.ID == "triple"
		}
	}
	if double == triple {
		reject("原请求没有绑定唯一的Double/Triple子任务")
		return
	}
	target, before, after, id, ownCheck, statement := "double/double.go", doubleBeforeSource, doubleSource, "double", "double-test", "Double 重构为乘法后对正数、零、负数准确返回两倍"
	if triple {
		target, before, after, id, ownCheck, statement = "triple/triple.go", tripleBeforeSource, tripleSource, "triple", "triple-test", "Triple 重构为乘法后对正数、零、负数准确返回三倍"
	}
	if review {
		want := map[string]contract.AcceptanceCriterion{
			id:                          {ID: id, Statement: statement, Required: true, Checks: []string{ownCheck}},
			goalMemorySharedCriterionID: {ID: goalMemorySharedCriterionID, Statement: goalMemorySharedStatement, Required: true, Checks: []string{goalMemorySharedCheck}},
		}
		seen := map[string]bool{}
		for _, criterion := range frozen.Criteria {
			if seen[criterion.ID] || !reflect.DeepEqual(criterion, want[criterion.ID]) {
				reject("独审原标准正文、必需性或检查范围漂移")
				return
			}
			seen[criterion.ID] = true
		}
		seen = map[string]bool{}
		for _, row := range frozen.ProgramCriteria {
			expected, ok := want[row.CriterionID]
			if !ok || seen[row.CriterionID] || row.Status != "passed" || len(row.Checks) != 1 ||
				row.Checks[0].CheckID != expected.Checks[0] || row.Checks[0].Status != "passed" {
				reject("独审原固定程序结果缺失或非本轮实证通过")
				return
			}
			seen[row.CriterionID] = true
		}
		hasTarget := false
		for _, artifact := range frozen.Artifacts {
			hasTarget = hasTarget || artifact.Path == target && artifact.RunID == frozen.TargetRunID && contract.ValidEvidenceDigest(artifact.Ref.SHA256)
		}
		if !hasTarget || len(call.Tools) != 3 {
			reject("独审未绑定实际Worker产物/不是三个只读工具")
			return
		}
		for _, tool := range call.Tools {
			switch tool.Function.Name {
			case "read_file", "list_files", "search_text":
			default:
				reject("独审出现非只读工具")
				return
			}
		}
	}

	f.mu.Lock()
	var count *int
	switch {
	case double && review:
		count = &f.requests.DoubleReview
	case double:
		count = &f.requests.DoubleWorker
	case review:
		count = &f.requests.TripleReview
	default:
		count = &f.requests.TripleWorker
	}
	*count++
	ordinal := *count
	expected := f.expected
	observeMissingMemory := f.observeMissingMemory
	f.mu.Unlock()
	last := call.Messages[len(call.Messages)-1]
	maximum := 3
	if review {
		maximum = 2
	}
	if ordinal < 1 || ordinal > maximum || (ordinal == 1) == (last.Role == "tool") {
		reject("替身请求超出原物理调用预算或工具步骤乱序")
		return
	}
	if triple && !review && expected != nil {
		if observeMissingMemory && ordinal == 1 && len(memoryBlocks) == 0 {
			// 原专属首启中断后的真实普通重派证据：只记录实际物理请求
			// 及缺历史材料事实，并在返回任何工具/文本前拒绝（不主动t.Error）。
			f.mu.Lock()
			f.missingMemoryOrdinals = append(f.missingMemoryOrdinals, ordinal)
			f.mu.Unlock()
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(memoryBlocks) != 1 {
			reject("目标Worker实际请求必须恰好包含一份明确历史参考")
			return
		}
		wire := memoryBlocks[0]
		var material struct {
			Kind      string                        `json:"kind"`
			Boundary  string                        `json:"boundary"`
			Reference app.GoalWorkerMemoryReference `json:"reference"`
			Guidance  app.GoalMemoryGuidance        `json:"guidance"`
		}
		guidance := app.GoalMemoryGuidance{CriterionID: goalMemorySharedCriterionID, Statement: goalMemorySharedStatement, Required: true, CheckIDs: []string{goalMemorySharedCheck}}
		if wire.SHA256 != expected.MaterialSHA256 || json.Unmarshal([]byte(wire.Material), &material) != nil ||
			material.Kind != goalMemoryKind || material.Boundary != goalMemoryBoundary ||
			!reflect.DeepEqual(material.Reference, expected.Reference) || !reflect.DeepEqual(material.Guidance, guidance) {
			reject("目标Worker收到的实际历史材料与原已审精确摘要/范围不一致")
			return
		}
		wire.Ordinal = ordinal
		f.mu.Lock()
		f.wire = append(f.wire, wire)
		f.mu.Unlock()
	} else if len(memoryBlocks) != 0 {
		reject("未明确授权历史参考的原Worker/Review出现历史材料")
		return
	}

	// 读、写、独审必须依据真实工具结果，不从历史参考替代现场验证。
	readFile := func(content string) (contract.ToolResult, string, bool) {
		var result contract.ToolResult
		var body struct {
			Path       string `json:"path"`
			Content    string `json:"content"`
			TotalBytes int64  `json:"total_bytes"`
			Offset     int64  `json:"offset"`
			Limit      int64  `json:"limit"`
		}
		ok := json.Unmarshal([]byte(last.Content), &result) == nil && result.OK && result.Code == "ok" &&
			!result.Truncated && result.SHA256 == goalMemorySHA(content) && result.Bytes == int64(len(content)) &&
			json.Unmarshal(result.Data, &body) == nil && body.Path == target && body.Content == content &&
			body.Offset == 0 && body.TotalBytes == int64(len(content)) && body.Limit >= body.TotalBytes && body.Limit <= 1_048_576
		return result, body.Content, ok
	}
	var name, arguments, answer string
	switch {
	case ordinal == 1:
		name, arguments = "read_file", fmt.Sprintf(`{"path":%q}`, target)
	case !review && ordinal == 2:
		result, actual, ok := readFile(before)
		if !ok {
			reject("Worker没有实际读取完整当前原文件及SHA")
			return
		}
		name, arguments = "apply_patch", fmt.Sprintf(`{"path":%q,"mode":"update","expected_sha256":%q,"replacements":[{"old":%q,"new":%q}]}`, target, result.SHA256, actual, after)
	case review:
		if _, _, ok := readFile(after); !ok {
			reject("独审没有实际读取最终目标文件；历史不能代替新审查")
			return
		}
		answer = `{"findings":[]}`
	default:
		var result contract.ToolResult
		var patch struct {
			Path       string `json:"path"`
			BeforeHash string `json:"before_hash"`
			AfterHash  string `json:"after_hash"`
		}
		if json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Code != "ok" ||
			result.Truncated || result.SHA256 != goalMemorySHA(after) || result.Bytes != int64(len(after)) ||
			json.Unmarshal(result.Data, &patch) != nil || patch.Path != target || patch.BeforeHash != goalMemorySHA(before) || patch.AfterHash != goalMemorySHA(after) {
			reject("Worker未获得真实当前文件精确变更回执")
			return
		}
		answer = "已完成本轮目标函数重构；仍需独立实际验收"
	}
	goalMemoryStream(w, name, arguments, answer)
}

func goalMemoryStream(w http.ResponseWriter, name, arguments, answer string) {
	w.Header().Set("Content-Type", "text/event-stream")
	reason := "stop"
	if name != "" {
		reason = "tool_calls"
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":%q,\"function\":{\"name\":%q,\"arguments\":%q}}]}}]}\n\n", "memory-fixture-"+name, name, arguments)
	} else {
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", encode(answer))
	}
	fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":%q}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\n", reason)
	fmt.Fprint(w, "data: [DONE]\n\n")
	w.(http.Flusher).Flush()
}
