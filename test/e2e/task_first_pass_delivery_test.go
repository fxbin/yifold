//go:build e2e

package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// firstPassDeliveryProvider 使用本机固定响应替身，不是真实模型。Worker 首轮写入正确
// Go 源码；独立审查只拥有读文件工具，且必须实际读到该源码。
func firstPassDeliveryProvider(t *testing.T) (string, func() (int, int)) {
	t.Helper()
	var mu sync.Mutex
	var workerCalls, reviewCalls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var call struct {
			Messages []ports.Message `json:"messages"`
			Tools    []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		if json.NewDecoder(request.Body).Decode(&call) != nil || len(call.Messages) == 0 {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		review := false
		for _, message := range call.Messages {
			if message.Role == "user" {
				review = review || strings.Contains(message.Content, "冻结验证上下文")
				if strings.Contains(message.Content, "前次固定程序检查") {
					t.Error("首过任务不应触发返工 Worker")
				}
			}
		}
		mu.Lock()
		if review {
			reviewCalls++
		} else {
			workerCalls++
		}
		mu.Unlock()
		if review {
			if len(call.Tools) != 3 {
				t.Errorf("独立审查应只有三项只读文件工具，实际 %d", len(call.Tools))
			}
			for _, tool := range call.Tools {
				switch tool.Function.Name {
				case "read_file", "list_files", "search_text":
				default:
					t.Errorf("独立审查收到非只读工具 %q", tool.Function.Name)
				}
			}
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		reason := "stop"
		last := call.Messages[len(call.Messages)-1]
		if last.Role != "tool" {
			name, arguments := "apply_patch", fmt.Sprintf(`{"path":"double.go","mode":"create","expected_sha256":"absent","content":%q}`, fixedDouble)
			if review {
				name, arguments = "read_file", `{"path":"double.go"}`
			}
			reason = "tool_calls"
			fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"fixture-tool\",\"function\":{\"name\":%q,\"arguments\":%q}}]}}]}\n\n", name, arguments)
		} else {
			content := "代码首次实现完成"
			if review {
				if !strings.Contains(last.Content, "return n * 2") {
					t.Errorf("独立审查未收到已写入的正确 Go 函数")
				}
				content = `{"findings":[]}`
			}
			fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", encode(content))
		}
		fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":%q}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\n", reason)
		fmt.Fprint(writer, "data: [DONE]\n\n")
		writer.(http.Flusher).Flush()
	}))
	t.Cleanup(server.Close)
	return server.URL, func() (int, int) {
		mu.Lock()
		defer mu.Unlock()
		return workerCalls, reviewCalls
	}
}

func TestAutonomousFirstPassLocalGitDelivery(t *testing.T) {
	for _, budget := range []int{0, 1} {
		t.Run(fmt.Sprintf("rework_budget_%d", budget), func(t *testing.T) {
			testAutonomousFirstPassLocalGitDelivery(t, budget)
		})
	}
}

func testAutonomousFirstPassLocalGitDelivery(t *testing.T, budget int) {
	t.Helper()
	const gitPath = "/usr/bin/git"
	if err := exec.Command(gitPath, "--no-lazy-fetch", "--version").Run(); err != nil {
		t.Skip("需要支持禁止延迟抓取的系统 Git")
	}
	goBinary, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	workspace, state, cache := t.TempDir(), t.TempDir(), t.TempDir()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	endpoint, calls := firstPassDeliveryProvider(t)
	configuration := baseSignalConfig(endpoint) + fmt.Sprintf(
		"\npolicy:\n  write: ask\n  exec: allow\n  env_allowlist: [PATH, GOCACHE, GOENV, GOPROXY, GOSUMDB, GOTOOLCHAIN, CGO_ENABLED]\nverification:\n  commands:\n    - id: test\n      argv: [%q, test, ./...]\n      env:\n        GOCACHE: %q\n        GOENV: 'off'\n        GOPROXY: 'off'\n        GOSUMDB: 'off'\n        GOTOOLCHAIN: local\n        CGO_ENABLED: '0'\n", goBinary, cache)
	for name, body := range map[string]string{
		filepath.Join(workspace, "go.mod"): "module example.test/firstpass\n\ngo 1.24\n",
		filepath.Join(workspace, "double_test.go"): `package example
import "testing"
func TestDouble(t *testing.T) {
	for _, row := range []struct{input, want int}{{3,6},{0,0},{-7,-14}} {
		if got:=Double(row.input); got!=row.want { t.Fatalf("Double(%d)=%d want %d",row.input,got,row.want) }
	}
}
`,
		configPath: configuration,
	} {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(gitPath, append([]string{"-c", "user.name=Fixture", "-c", "user.email=local@example.invalid", "-c", "core.hooksPath=/dev/null"}, args...)...)
		cmd.Dir = workspace
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL="}
		result, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v: %s", args[0], err, result)
		}
		return strings.TrimSpace(string(result))
	}
	git("init", "-q", "-b", "main")
	git("add", "go.mod", "double_test.go")
	git("commit", "-qm", "固定验收输入")
	parent := git("rev-parse", "HEAD")

	fixture := taskCLI{buildYiFoldBinary(t), workspace, state, configPath}
	var created app.TaskView
	output := fixture.run(t, cli.ExitApproval, "task", "create", "实现 Double，对正数零负数均返回两倍", "--accept", "通过固定 Go 单元测试", "--check", "test", "--criterion-id", "double-behavior", "--autonomous", "--rework-attempts", strconv.Itoa(budget))
	if err := json.Unmarshal(output, &created); err != nil || created.ID == "" {
		t.Fatalf("任务未持久化: %v", err)
	}
	pending := fixture.get(t, created.ID)
	if pending.Workflow == nil || pending.Workflow.PendingApproval == nil {
		t.Fatal("首轮代码写入必须等待原工具审批")
	}
	if _, err := os.Stat(filepath.Join(workspace, "double.go")); !os.IsNotExist(err) {
		t.Fatalf("未经授权不得创建原文件: %v", err)
	}
	fixture.approve(t, pending, 0)
	reviewed := fixture.get(t, created.ID)
	w := reviewed.Workflow
	if w == nil || reviewed.WorkflowBinding == nil || reviewed.WorkflowBinding.ReworkAttempts != budget ||
		reviewed.State != "active" || reviewed.Completion != nil || w.TaskState != "active" ||
		!w.Finished || w.LastRetry != nil || len(w.Steps) != 3 || w.Verification == nil ||
		w.Verification.Evaluation.Verdict != contract.VerdictPassed {
		t.Fatalf("不论返工预算，首过真实程序与审查应完成且任务仍未验收: %+v", w)
	}
	report := w.Verification
	for i, id := range []string{string(report.WorkerRunID), string(report.ProgramRunID), string(report.ReviewRunID)} {
		if id == "" || len(w.Steps[i].Attempts) != 1 || string(w.Steps[i].Attempts[0].RunID) != id {
			t.Fatalf("首过第 %d 步必须只绑定一个原始 Run: %+v", i, w.Steps[i])
		}
	}
	if report.WorkerRunID == report.ProgramRunID || report.ProgramRunID == report.ReviewRunID || report.WorkerRunID == report.ReviewRunID {
		t.Fatal("工作、固定程序验证、独立审查的原始 Run 不得混用")
	}
	if got, err := os.ReadFile(filepath.Join(workspace, "double.go")); err != nil || string(got) != fixedDouble {
		t.Fatalf("真实代码不是预期首轮通过函数: %v", err)
	}
	git("add", "double.go")
	git("commit", "-qm", "首轮真实测试通过候选")
	head := git("rev-parse", "HEAD")
	sequence := strconv.FormatUint(w.Sequence, 10)
	t.Logf("首过已核: budget=%d task=%s worker=%s program=%s review=%s seq=%s head=%s", budget, created.ID, report.WorkerRunID, report.ProgramRunID, report.ReviewRunID, sequence, head)
	check := func(expected int, candidateHead, seq string) []byte {
		t.Helper()
		return fixture.run(t, expected, "task", "delivery-check", string(created.ID), "--head", candidateHead, "--expect-seq", seq)
	}
	var delivery app.TaskDeliveryCheck
	if err := json.Unmarshal(check(0, head, sequence), &delivery); err != nil {
		t.Fatal(err)
	}
	if delivery.TaskID != created.ID || delivery.Head != head || delivery.Parent != parent || delivery.Tree != git("rev-parse", "HEAD^{tree}") ||
		delivery.Sequence != w.Sequence || delivery.TaskRevision != reviewed.Revision || delivery.WorkflowID != w.WorkflowID ||
		delivery.ReworkAttemptsUsed != 0 || delivery.ReviewedPlanDigest != "" ||
		delivery.WorkerRunID != report.WorkerRunID || delivery.ProgramRunID != report.ProgramRunID || delivery.ReviewRunID != report.ReviewRunID ||
		!contract.ValidEvidenceDigest(delivery.ProgramEvidenceSHA256) || !contract.ValidEvidenceDigest(delivery.ReviewEvidenceSHA256) || !contract.ValidEvidenceDigest(delivery.VerificationDigest) {
		t.Fatalf("首过交付未绑定真实独立证据与准确 Git 候选: %+v", delivery)
	}
	check(cli.ExitFailed, parent, sequence)
	check(cli.ExitFailed, head, strconv.FormatUint(w.Sequence+1, 10))

	target := filepath.Join(workspace, "double.go")
	if err := os.WriteFile(target, []byte(brokenDouble), 0o600); err != nil {
		t.Fatal(err)
	}
	check(cli.ExitFailed, head, sequence)
	if err := os.WriteFile(target, []byte(fixedDouble), 0o600); err != nil {
		t.Fatal(err)
	}
	var again app.TaskDeliveryCheck
	if err := json.Unmarshal(check(0, head, sequence), &again); err != nil || again != delivery {
		t.Fatalf("恢复原样本后交付核对应复算同份证据: %v", err)
	}
	after := fixture.get(t, created.ID)
	if after.Revision != reviewed.Revision || after.Workflow == nil || after.Workflow.Sequence != w.Sequence || after.Completion != nil || after.State != "active" {
		t.Fatal("只读核对不得隐式验收原任务")
	}
	workerCalls, reviewCalls := calls()
	if workerCalls != 2 || reviewCalls != 2 {
		t.Fatalf("本机替身模型实际收到 worker=%d review=%d；只读交付不可重派", workerCalls, reviewCalls)
	}
}
