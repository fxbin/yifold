//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// 只为公开固定本机 V2 提供可核的真实 HTTP 环回替身；禁止真实凭据、重定向和外网。
type publicParallelV2HTTPStats struct {
	Probe, ResearchA, ResearchB, Writer, Review int
	Rejected                                    int
	RootOverlap                                 bool
	RootEntered, RootLeft                       [2]time.Time
	RootReturned                                [2]bool
	ReadSHAs                                    [3]string
	WriterResultSHA                             string
	ReviewContext                               verifierContext
}

type publicParallelV2HTTPFixture struct {
	t            *testing.T
	workspace    string
	endpoint     string
	model        string
	sourcePaths  [2]string
	sourceBytes  [2][]byte
	answerBytes  []byte
	rootAnswers  [2]string
	writerAnswer string
	mu           sync.Mutex
	observation  publicParallelV2HTTPStats
	barrier      chan struct{}
}

type publicParallelV2HTTPCall struct {
	Model    string          `json:"model"`
	Messages []ports.Message `json:"messages"`
	Tools    []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
	Stream bool `json:"stream"`
}

func newPublicParallelV2HTTPFixture(t *testing.T, workspace string) *publicParallelV2HTTPFixture {
	t.Helper()
	f := &publicParallelV2HTTPFixture{t: t, workspace: workspace, model: "synthetic-public-v2",
		sourcePaths:  [2]string{"alpha.txt", "beta.txt"},
		sourceBytes:  [2][]byte{[]byte("alpha independent fixture fact\n"), []byte("beta independent fixture fact\n")},
		answerBytes:  []byte("fixture-result\n"),
		rootAnswers:  [2]string{"研究甲：真实文件 alpha 的独立事实。", "研究乙：真实文件 beta 的独立事实。"},
		writerAnswer: "已写入合成标记供固定程序验证。",
		barrier:      make(chan struct{}),
	}
	server := httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(server.Close)
	f.endpoint = server.URL + "/v1"
	return f
}

func (f *publicParallelV2HTTPFixture) stats() publicParallelV2HTTPStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.observation
}

func publicParallelV2SHA(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

func (f *publicParallelV2HTTPFixture) writeSource(t *testing.T) {
	t.Helper()
	for i, path := range f.sourcePaths {
		file, err := os.OpenFile(filepath.Join(f.workspace, path), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := file.Write(f.sourceBytes[i])
		if err := errors.Join(writeErr, file.Close()); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *publicParallelV2HTTPFixture) reject(w http.ResponseWriter, reason string) {
	f.mu.Lock()
	f.observation.Rejected++
	f.mu.Unlock()
	f.t.Error("实际本机HTTP替身拒绝: ", reason)
	http.Error(w, "synthetic request rejected", http.StatusBadRequest)
}

func (f *publicParallelV2HTTPFixture) handle(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() || r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" {
		f.reject(w, "非无凭据精确本机请求")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	var call publicParallelV2HTTPCall
	if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &call) != nil || call.Model != f.model || !call.Stream || len(call.Messages) == 0 {
		f.reject(w, "模型/流/消息不符合冻结合同")
		return
	}
	// 仅按已冻结的明确用户提示和实际工具合同分流，不从调用顺序猜研究角色。
	role, task := "", ""
	if len(call.Tools) == 1 && call.Tools[0].Function.Name == "contract_probe" {
		role = "probe"
	} else {
		for _, m := range call.Messages {
			if m.Role != "user" {
				continue
			}
			p := m.Content
			which := ""
			switch {
			case strings.Contains(p, "冻结验证上下文：\n"):
				which = "review"
			case strings.Contains(p, "唯一写入节点："):
				which = "writer"
			case strings.Contains(p, "研究 A："):
				which = "a"
			case strings.Contains(p, "研究 B："):
				which = "b"
			}
			if which != "" {
				if role != "" {
					f.reject(w, "多重角色提示")
					return
				}
				role, task = which, p
			}
		}
	}
	f.mu.Lock()
	var count *int
	switch role {
	case "probe":
		count = &f.observation.Probe
	case "a":
		count = &f.observation.ResearchA
	case "b":
		count = &f.observation.ResearchB
	case "writer":
		count = &f.observation.Writer
	case "review":
		count = &f.observation.Review
	}
	if count == nil {
		f.mu.Unlock()
		f.reject(w, "请求缺固定原角色")
		return
	}
	*count++
	ordinal := *count
	f.mu.Unlock()
	last := call.Messages[len(call.Messages)-1]
	if ordinal > 2 || ordinal < 1 || (ordinal == 1) == (last.Role == "tool") {
		f.reject(w, "角色调用数/工具消息顺序越界")
		return
	}
	callID := "fixture-v2-" + role
	if ordinal == 2 {
		toolCount := 0
		for _, m := range call.Messages {
			if m.Role == "tool" {
				toolCount++
			}
		}
		if last.ToolCallID != callID || toolCount != 1 {
			f.reject(w, "原唯一工具回执ID未匹配")
			return
		}
	}
	if role == "probe" {
		if !strings.Contains(call.Messages[0].Content, "contract_probe") || ordinal == 2 && last.Content != providerProbeToolResult {
			f.reject(w, "真实准入探测回路数据不匹配")
			return
		}
		if ordinal == 1 {
			f.stream(w, callID, "contract_probe", `{"value":7}`, "")
		} else {
			f.stream(w, "", "", "", "ok")
		}
		return
	}
	allowed := map[string]bool{}
	for _, tool := range call.Tools {
		name := tool.Function.Name
		if allowed[name] {
			f.reject(w, "重复工具")
			return
		}
		allowed[name] = true
		if name != "read_file" && name != "list_files" && name != "search_text" && !(role == "writer" && name == "apply_patch") {
			f.reject(w, "非原角色允许工具")
			return
		}
	}
	if !allowed["read_file"] || role != "writer" && len(allowed) != 3 || role == "writer" && (!allowed["apply_patch"] || len(allowed) != 4) {
		f.reject(w, "原角色工具合同不完整")
		return
	}
	stats := f.stats()
	if stats.Probe != 2 {
		f.reject(w, "工作请求未先完成真实两程准入")
		return
	}
	switch role {
	case "a", "b":
		idx := 0
		if role == "b" {
			idx = 1
		}
		if stats.Writer != 0 || stats.Review != 0 {
			f.reject(w, "根研究发生在尾部")
			return
		}
		if ordinal == 1 {
			if _, err := os.Lstat(filepath.Join(f.workspace, "answer.txt")); !os.IsNotExist(err) {
				f.reject(w, "研究前写入目标不是缺失")
				return
			}
			f.stream(w, callID, "read_file", fmt.Sprintf(`{"path":%q}`, f.sourcePaths[idx]), "")
		} else {
			sha, ok := f.readReceipt(last.Content, f.sourcePaths[idx], f.sourceBytes[idx])
			if !ok {
				f.reject(w, "根未收到精确真实文件回执")
				return
			}
			f.mu.Lock()
			f.observation.ReadSHAs[idx] = sha
			f.observation.RootEntered[idx] = time.Now()
			if !f.observation.RootEntered[1-idx].IsZero() {
				f.observation.RootOverlap = true
				close(f.barrier)
			}
			f.mu.Unlock()
			timer := time.NewTimer(10 * time.Second)
			defer timer.Stop()
			select {
			case <-f.barrier:
			case <-r.Context().Done():
				f.reject(w, "根HTTP请求意外取消")
				return
			case <-timer.C:
				f.reject(w, "两个物理根HTTP请求未同时达到只读回执屏障")
				return
			}
			f.mu.Lock()
			f.observation.RootLeft[idx] = time.Now()
			f.observation.RootReturned[idx] = true
			f.mu.Unlock()
			f.stream(w, "", "", "", f.rootAnswers[idx])
		}
	case "writer":
		if stats.ResearchA != 2 || stats.ResearchB != 2 || !stats.RootOverlap || !stats.RootReturned[0] || !stats.RootReturned[1] || stats.Review != 0 ||
			!strings.Contains(task, f.rootAnswers[0]) || !strings.Contains(task, f.rootAnswers[1]) ||
			!strings.Contains(task, "节点 research-a") || !strings.Contains(task, "节点 research-b") {
			f.reject(w, "Writer未绑定两份真实根输出")
			return
		}
		if ordinal == 1 {
			if _, err := os.Lstat(filepath.Join(f.workspace, "answer.txt")); !os.IsNotExist(err) {
				f.reject(w, "原标记创建前目标已存在")
				return
			}
			f.stream(w, callID, "apply_patch", fmt.Sprintf(`{"path":"answer.txt","mode":"create","expected_sha256":"absent","content":%q}`, f.answerBytes), "")
		} else {
			var result contract.ToolResult
			var patch struct {
				Path   string `json:"path"`
				Before string `json:"before_hash"`
				After  string `json:"after_hash"`
			}
			actual, err := os.ReadFile(filepath.Join(f.workspace, "answer.txt"))
			if err != nil || !bytes.Equal(actual, f.answerBytes) || json.Unmarshal([]byte(last.Content), &result) != nil || json.Unmarshal(result.Data, &patch) != nil ||
				!result.OK || result.Code != "ok" || result.Truncated || result.Bytes != int64(len(f.answerBytes)) || result.SHA256 != publicParallelV2SHA(actual) ||
				patch.Path != "answer.txt" || patch.Before != "absent" || patch.After != result.SHA256 {
				f.reject(w, "Writer未获得原真实create回执")
				return
			}
			f.mu.Lock()
			f.observation.WriterResultSHA = result.SHA256
			f.mu.Unlock()
			f.stream(w, "", "", "", f.writerAnswer)
		}
	case "review":
		if stats.Writer != 2 || stats.WriterResultSHA != publicParallelV2SHA(f.answerBytes) {
			f.reject(w, "独立审查早于真实Writer")
			return
		}
		_, tail, ok := strings.Cut(task, "冻结验证上下文：\n")
		body, _, cut := strings.Cut(tail, "\n仅输出")
		var frozen verifierContext
		if !ok || !cut || json.Unmarshal([]byte(body), &frozen) != nil || frozen.TargetRunID == "" || frozen.TerminalSequence == 0 ||
			frozen.TargetVersion == "" || frozen.WorkspaceObservation == "" || frozen.AcceptanceDigest == "" ||
			len(frozen.Criteria) != 1 || frozen.Criteria[0].ID != "criterion" || len(frozen.Criteria[0].Checks) != 1 || frozen.Criteria[0].Checks[0] != "check" ||
			len(frozen.ProgramCriteria) != 1 || frozen.ProgramCriteria[0].CriterionID != "criterion" || frozen.ProgramCriteria[0].Status != "passed" ||
			len(frozen.ProgramCriteria[0].Checks) != 1 || frozen.ProgramCriteria[0].Checks[0].CheckID != "check" || frozen.ProgramCriteria[0].Checks[0].Status != "passed" {
			f.reject(w, "独审未包含实际固定程序通过及原冻结标准")
			return
		}
		hasArtifact := false
		for _, artifact := range frozen.Artifacts {
			if artifact.Path == "answer.txt" && artifact.RunID == frozen.TargetRunID && artifact.Ref.SHA256 != "" {
				hasArtifact = true
			}
		}
		if !hasArtifact {
			f.reject(w, "独审未绑定实际Writer制品")
			return
		}
		f.mu.Lock()
		f.observation.ReviewContext = frozen
		f.mu.Unlock()
		if ordinal == 1 {
			f.stream(w, callID, "read_file", `{"path":"answer.txt"}`, "")
			return
		}
		sha, ok := f.readReceipt(last.Content, "answer.txt", f.answerBytes)
		if !ok {
			f.reject(w, "独审未真实读取最终标记")
			return
		}
		f.mu.Lock()
		f.observation.ReadSHAs[2] = sha
		f.mu.Unlock()
		f.stream(w, "", "", "", `{"findings":[]}`)
	}
}

func (f *publicParallelV2HTTPFixture) readReceipt(raw, path string, expected []byte) (string, bool) {
	var result contract.ToolResult
	var data struct {
		Path, Content string
		Offset, Limit int64
		TotalBytes    int64 `json:"total_bytes"`
		Truncated     bool
	}
	ok := json.Unmarshal([]byte(raw), &result) == nil && json.Unmarshal(result.Data, &data) == nil && result.OK && result.Code == "ok" &&
		!result.Truncated && result.Bytes == int64(len(expected)) && result.SHA256 == publicParallelV2SHA(expected) && data.Path == path &&
		data.Content == string(expected) && data.Offset == 0 && data.TotalBytes == int64(len(expected)) && data.Limit >= data.TotalBytes && data.Limit <= 1_048_576 && !data.Truncated
	return result.SHA256, ok
}

func (f *publicParallelV2HTTPFixture) stream(w http.ResponseWriter, callID, name, args, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	reason := "stop"
	if name != "" {
		reason = "tool_calls"
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":%q,\"function\":{\"name\":%q,\"arguments\":%q}}]}}]}\n\n", callID, name, args)
	} else {
		encoded, _ := json.Marshal(text)
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", encoded)
	}
	fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":%q}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\n", reason)
	fmt.Fprint(w, "data: [DONE]\n\n")
	w.(http.Flusher).Flush()
}

// 真实 public CheckProvider 采用及实际运行相同的既有无凭据环回工厂。仅该显式
// 测试注入装配入口，实际两程HTTP、真实回执/Confirm和所有 admission gate 均未替代。
func (f *publicParallelV2HTTPFixture) admit(t *testing.T, scope TaskScope, def WorkflowDefinition) {
	t.Helper()
	_, hash, err := taskParallelExecutionScopeV2(scope)
	if err != nil {
		t.Fatal(err)
	}
	configs, _, err := taskParallelConfigsV2(scope.Config, def)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	seen := map[string]bool{}
	probe := Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
		if cfg.Provider.BaseURL != f.endpoint || cfg.Provider.Model != f.model || cfg.Provider.APIKeyEnv != taskParallelNoCredentialV2 {
			return nil, errors.New("合成探测范围不匹配")
		}
		return (Service{}).providerWithRequestPolicy(cfg, scope.Workspace, refuseBuilderRedirect, true, true)
	}}
	for _, role := range []string{"research-a", "research-b", "worker", "review", "program"} {
		cfg := configs[role]
		_, fp, err := admissionProfile(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if seen[fp] {
			continue
		}
		if len(seen) != 0 {
			t.Fatal("本固定合成配置意外有不同Provider请求画像，不重复发送探测")
		}
		seen[fp] = true
		if enforceAdmissionGate(scope.StateDir, hash, cfg) == nil {
			t.Fatal("新隔离状态不应已有准入")
		}
		result, err := probe.CheckProvider(ctx, CheckProviderOptions{Config: cfg, Workspace: scope.Workspace, StateDir: scope.StateDir, ProbeTools: true})
		if err != nil || result.Result != ProviderProbePass || result.ToolRoundtrip != ToolRoundtripOK || !result.UsageStreamed || result.EvidenceFingerprint == "" || result.RequestProfileFingerprint != fp || result.ConfigFingerprint != cfg.Fingerprint() {
			t.Fatalf("实际公开准入探测失败: %+v %v", result, err)
		}
		decision, err := (Service{}).ConfirmProviderAdmission(ctx, ConfirmProviderAdmissionOptions{Workspace: scope.Workspace, StateDir: scope.StateDir, Config: cfg,
			ConfigFingerprint: result.ConfigFingerprint, RequestProfileFingerprint: fp, EvidenceFingerprint: result.EvidenceFingerprint, Reason: "仅明确确认本机合成环回的真实两程探测回执"})
		if err != nil || decision == "" {
			t.Fatalf("实际公开准入确认失败: %s %v", decision, err)
		}
		t.Logf("真实无凭据环回准入: evidence=%s decision=%s physical_probe=2", result.EvidenceFingerprint, decision)
	}
	for _, role := range []string{"research-a", "research-b", "worker", "review", "program"} {
		if err := enforceAdmissionGate(scope.StateDir, hash, configs[role]); err != nil {
			t.Fatalf("角色 %s 真实准入门: %v", role, err)
		}
	}
	stats := f.stats()
	if stats.Probe != 2 || stats.Rejected != 0 || stats.ResearchA != 0 || stats.ResearchB != 0 || stats.Writer != 0 || stats.Review != 0 {
		t.Fatalf("真实准入请求数异常: %+v", stats)
	}
}
