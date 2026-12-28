//go:build e2e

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
	"strings"
	"sync"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

const (
	doubleBeforeSource    = "package double\n\nfunc Double(n int) int { return n + n }\n"
	tripleBeforeSource    = "package triple\n\nfunc Triple(n int) int { return n + n + n }\n"
	doubleSource          = "package double\n\nfunc Double(n int) int { return n * 2 }\n"
	tripleSource          = "package triple\n\nfunc Triple(n int) int { return n * 3 }\n"
	quadBeforeSource      = "package quad\n\nfunc Quad(n int) int { return n + n + n + n }\n"
	quadSource            = "package quad\n\nfunc Quad(n int) int { return n * 4 }\n"
	goalIntegrationSource = `package integration

import (
    "testing"
    "example.test/two-round/double"
    "example.test/two-round/triple"
    "example.test/two-round/quad"
)

// Verify real cross-package composition, not merely that each package compiles.
func TestIntegratedArithmetic(t *testing.T) {
    for _, c := range []struct{input, sum, composed int}{{3,27,72},{0,0,0},{-7,-63,-168}} {
        if got:=double.Double(c.input)+triple.Triple(c.input)+quad.Quad(c.input);got!=c.sum {
            t.Fatalf("integrated sum for %d = %d, want %d",c.input,got,c.sum)
        }
        if got:=quad.Quad(triple.Triple(double.Double(c.input)));got!=c.composed {
            t.Fatalf("integrated composition for %d = %d, want %d",c.input,got,c.composed)
        }
    }
}
`
	goalIntegrationTask = "Integration all three packages with cross-package composition tests"
)

type twoRoundProviderCounts struct {
	DoubleWorker, DoubleReview, TripleWorker, TripleReview int
	QuadWorker, QuadReview                                 int
	IntegrationWorker, IntegrationReview                   int
}

// twoRoundGoalFixture 仅包含临时工作区、独立状态与本机替身端点。
type twoRoundGoalFixture struct {
	taskCLI
	initialHead string
	counts      func() twoRoundProviderCounts
}

// twoRoundGoalProvider 在真实 HTTP 环回端点提供两轮确定性响应。独立审查
// 必须看到本次固定标准、目标文件和确切源码；Worker先实际读原文，再使用回执SHA和原文更新。任何额外请求都会令测试失败。
func twoRoundGoalProvider(t *testing.T) (string, func() twoRoundProviderCounts) {
	t.Helper()
	return goalRefactorProvider(t, false)
}
func goalRefactorProvider(t *testing.T, includeQuad bool, optionalIntegration ...bool) (string, func() twoRoundProviderCounts) {
	includeIntegration := len(optionalIntegration) == 1 && optionalIntegration[0] && includeQuad
	t.Helper()
	var mu sync.Mutex
	var counts twoRoundProviderCounts
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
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
			writer.WriteHeader(http.StatusBadRequest)
		}
		if request.Method != http.MethodPost || request.URL.Path != "/chat/completions" ||
			request.Header.Get("Authorization") != "Bearer e2e-task-fixture" ||
			json.NewDecoder(request.Body).Decode(&call) != nil || call.Model != "signal-model" || len(call.Messages) == 0 {
			reject("收到不符合约定的本机替身 HTTP 请求")
			return
		}

		review, isDouble, isTriple, isQuad, isIntegration := false, false, false, false, false
		for _, message := range call.Messages {
			if message.Role != "user" {
				continue
			}
			if strings.Contains(message.Content, "前次固定程序检查") {
				reject("两轮首过任务不应触发返工")
				return
			}
			if _, fragment, found := strings.Cut(message.Content, "冻结验证上下文：\n"); found {
				review = true
				contextJSON, _, found := strings.Cut(fragment, "\n仅输出")
				var context struct {
					Criteria []struct {
						Checks []string `json:"checks"`
					} `json:"criteria"`
					Artifacts []struct {
						Path string `json:"path"`
					} `json:"artifacts"`
				}
				if !found || json.Unmarshal([]byte(contextJSON), &context) != nil {
					reject("独立审查没有可解析的原冻结上下文")
					return
				}
				for _, criterion := range context.Criteria {
					for _, check := range criterion.Checks {
						switch check {
						case "double-test":
							isDouble = true
						case "triple-test":
							isTriple = true
						case "quad-test":
							if !includeQuad {
								reject("quad outside original two-target fixture")
								return
							}
							isQuad = true
						case "all-test":
							if !includeIntegration {
								reject("integration outside opt-in fixture")
								return
							}
							isIntegration = true
						default:
							reject("独立审查混入无关检查")
							return
						}
					}
				}
				targetPath := "double/double.go"
				if isTriple {
					targetPath = "triple/triple.go"
				}
				if isQuad {
					targetPath = "quad/quad.go"
				}
				if isIntegration {
					targetPath = "integration_test.go"
				}
				hasTarget := false
				for _, artifact := range context.Artifacts {
					hasTarget = hasTarget || artifact.Path == targetPath
				}
				if !hasTarget {
					reject("独立审查未绑定本轮真实源码路径")
					return
				}
			} else {
				isDouble = isDouble || strings.Contains(message.Content, "Double")
				isTriple = isTriple || strings.Contains(message.Content, "Triple")
				isQuad = isQuad || includeQuad && strings.Contains(message.Content, "Quad")
				isIntegration = isIntegration || includeIntegration && strings.Contains(message.Content, goalIntegrationTask)
			}
		}
		selected := 0
		for _, v := range []bool{isDouble, isTriple, isQuad, isIntegration} {
			if v {
				selected++
			}
		}
		if selected != 1 {
			reject("模型请求未明确绑定单一子任务目标")
			return
		}
		if review {
			if len(call.Tools) != 3 {
				reject("独立审查应仅含三个只读文件工具")
				return
			}
			for _, tool := range call.Tools {
				switch tool.Function.Name {
				case "read_file", "list_files", "search_text":
				default:
					reject("独立审查收到非只读工具")
					return
				}
			}
		}

		mu.Lock()
		var count *int
		switch {
		case isDouble && review:
			count = &counts.DoubleReview
		case isDouble:
			count = &counts.DoubleWorker
		case isTriple && review:
			count = &counts.TripleReview
		case isTriple:
			count = &counts.TripleWorker
		case isIntegration && review:
			count = &counts.IntegrationReview
		case isIntegration:
			count = &counts.IntegrationWorker
		case review:
			count = &counts.QuadReview
		default:
			count = &counts.QuadWorker
		}
		*count++
		ordinal := *count
		mu.Unlock()
		last := call.Messages[len(call.Messages)-1]
		maximum := 3
		if review {
			maximum = 2
		}
		if ordinal < 1 || ordinal > maximum || (ordinal == 1) == (last.Role == "tool") {
			reject("替身请求次数或工具交互顺序超出本轮合同")
			return
		}

		target, before, content := "double/double.go", doubleBeforeSource, doubleSource
		if isTriple {
			target, before, content = "triple/triple.go", tripleBeforeSource, tripleSource
		}
		if isQuad {
			target, before, content = "quad/quad.go", quadBeforeSource, quadSource
		}
		if isIntegration {
			target, before, content = "integration_test.go", "absent", goalIntegrationSource
		}
		digest := func(value string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(value))) }
		// 真实 read_file 回执必须包含完整、精确的原文件，更新参数从实际回执取值。
		readFile := func(expectedPath, expected string) (contract.ToolResult, string, bool) {
			var result contract.ToolResult
			var body struct {
				Path       string `json:"path"`
				Content    string `json:"content"`
				TotalBytes int64  `json:"total_bytes"`
				Offset     int64  `json:"offset"`
				Limit      int64  `json:"limit"`
			}
			ok := json.Unmarshal([]byte(last.Content), &result) == nil && result.OK && result.Code == "ok" &&
				!result.Truncated && result.SHA256 == digest(expected) && result.Bytes == int64(len(expected)) &&
				json.Unmarshal(result.Data, &body) == nil && body.Path == expectedPath && body.Content == expected &&
				body.Offset == 0 && body.TotalBytes == int64(len(expected)) &&
				body.Limit >= body.TotalBytes && body.Limit <= 1_048_576
			if !ok {
				t.Logf("合成 read_file 真实 tool 回执=%s", last.Content)
			}
			return result, body.Content, ok
		}
		reason, name, arguments, callID, answer := "stop", "", "", "", ""
		switch {
		case isIntegration && !review && ordinal == 1:
			name, arguments, callID = "read_file", `{"path":"go.mod"}`, "fixture-read"
		case isIntegration && !review && ordinal == 2:
			if _, _, ok := readFile("go.mod", "module example.test/two-round\n\ngo 1.24\n"); !ok {
				reject("integration Worker missing original real module read")
				return
			}
			name, arguments, callID = "apply_patch", fmt.Sprintf(`{"path":"integration_test.go","mode":"create","expected_sha256":"absent","content":%q}`, content), "fixture-patch"
		case ordinal == 1:
			name, arguments, callID = "read_file", fmt.Sprintf(`{"path":%q}`, target), "fixture-read"
		case !review && ordinal == 2:
			result, actual, ok := readFile(target, before)
			if !ok {
				reject("Worker 未取得本轮完整精确的原文件及 SHA")
				return
			}
			name, arguments, callID = "apply_patch", fmt.Sprintf(`{"path":%q,"mode":"update","expected_sha256":%q,"replacements":[{"old":%q,"new":%q}]}`, target, result.SHA256, actual, content), "fixture-patch"
		case review:
			if _, _, ok := readFile(target, content); !ok {
				reject("独立审查未实际读取本轮正确重构函数")
				return
			}
			answer = `{"findings":[]}`
		default:
			wantBefore := digest(before)
			if isIntegration {
				wantBefore = "absent"
			}
			var result contract.ToolResult
			var patch struct {
				Path       string `json:"path"`
				BeforeHash string `json:"before_hash"`
				AfterHash  string `json:"after_hash"`
			}
			if json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Code != "ok" ||
				result.Truncated || result.SHA256 != digest(content) || result.Bytes != int64(len(content)) ||
				json.Unmarshal(result.Data, &patch) != nil || patch.Path != target ||
				patch.BeforeHash != wantBefore || patch.AfterHash != digest(content) {
				reject("Worker 未收到原目标精确变更成功的真实回执")
				return
			}
			answer = "已重构本轮目标函数"
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		if name != "" {
			reason = "tool_calls"
			fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":%q,\"function\":{\"name\":%q,\"arguments\":%q}}]}}]}\n\n", callID, name, arguments)
		} else {
			fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", encode(answer))
		}
		fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":%q}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\n", reason)
		fmt.Fprint(writer, "data: [DONE]\n\n")
		writer.(http.Flusher).Flush()
	}))
	t.Cleanup(server.Close)
	return server.URL, func() twoRoundProviderCounts {
		mu.Lock()
		defer mu.Unlock()
		return counts
	}
}

func newTwoRoundGoalFixture(t *testing.T) *twoRoundGoalFixture {
	t.Helper()
	return newGoalRefactorFixture(t, false)
}
func newGoalRefactorFixture(t *testing.T, includeQuad bool, optionalIntegration ...bool) *twoRoundGoalFixture {
	t.Helper()
	if err := exec.Command("/usr/bin/git", "--no-lazy-fetch", "--version").Run(); err != nil {
		t.Skip("需支持禁止延迟抓取的系统 Git")
	}
	goBinary, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	workspace, state, cache := t.TempDir(), t.TempDir(), t.TempDir()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	endpoint, counts := goalRefactorProvider(t, includeQuad, optionalIntegration...)
	configuration := baseSignalConfig(endpoint) + "\npolicy:\n  write: ask\n  exec: allow\n  env_allowlist: [PATH, GOCACHE, GOENV, GOPROXY, GOSUMDB, GOTOOLCHAIN, CGO_ENABLED]\nverification:\n  commands:\n"
	checks := []struct{ id, target string }{{"double-test", "./double"}, {"triple-test", "./triple"}}
	if includeQuad {
		checks = append(checks, struct{ id, target string }{"quad-test", "./quad"})
	}
	checks = append(checks, struct{ id, target string }{"all-test", "./..."})
	for _, check := range checks {
		configuration += fmt.Sprintf("    - id: %s\n      argv: [%q, test, %q]\n      env:\n        GOCACHE: %q\n        GOENV: 'off'\n        GOPROXY: 'off'\n        GOSUMDB: 'off'\n        GOTOOLCHAIN: local\n        CGO_ENABLED: '0'\n", check.id, goBinary, check.target, cache)
	}
	dirs := []string{"double", "triple"}
	if includeQuad {
		dirs = append(dirs, "quad")
	}
	for _, subdir := range dirs {
		if err := os.Mkdir(filepath.Join(workspace, subdir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(workspace, "go.mod"):              "module example.test/two-round\n\ngo 1.24\n",
		filepath.Join(workspace, "double", "double.go"): doubleBeforeSource,
		filepath.Join(workspace, "triple", "triple.go"): tripleBeforeSource,
		filepath.Join(workspace, "double", "double_test.go"): `package double
import "testing"
func TestDouble(t *testing.T) {
	for _, row := range []struct{input, want int}{{3,6},{0,0},{-7,-14}} {
		if got:=Double(row.input); got!=row.want { t.Fatalf("Double(%d)=%d want %d",row.input,got,row.want) }
	}
}
`,
		filepath.Join(workspace, "triple", "triple_test.go"): `package triple
import "testing"
func TestTriple(t *testing.T) {
	for _, row := range []struct{input, want int}{{3,9},{0,0},{-7,-21}} {
		if got:=Triple(row.input); got!=row.want { t.Fatalf("Triple(%d)=%d want %d",row.input,got,row.want) }
	}
}
`,
		configPath: configuration,
	}
	if includeQuad {
		files[filepath.Join(workspace, "quad", "quad.go")] = quadBeforeSource
		files[filepath.Join(workspace, "quad", "quad_test.go")] = `package quad
import "testing"
func TestQuad(t *testing.T) {
  for _,row:=range []struct{input,want int}{{3,12},{0,0},{-7,-28}} {
    if got:=Quad(row.input);got!=row.want{t.Fatalf("Quad(%d)=%d want %d",row.input,got,row.want)}
  }
}
`
	}
	for filename, body := range files {
		if err := os.WriteFile(filename, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fixture := &twoRoundGoalFixture{taskCLI: taskCLI{buildYiFoldBinary(t), workspace, state, configPath}, counts: counts}
	fixture.git(t, "init", "-q", "-b", "main")
	args := []string{"add", "go.mod", "double/double.go", "double/double_test.go", "triple/triple.go", "triple/triple_test.go"}
	if includeQuad {
		args = append(args, "quad/quad.go", "quad/quad_test.go")
	}
	fixture.git(t, args...)
	fixture.git(t, "commit", "-qm", "两轮固定验收输入")
	fixture.initialHead = fixture.git(t, "rev-parse", "HEAD")
	return fixture
}

func (fixture *twoRoundGoalFixture) git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("/usr/bin/git", append([]string{"-c", "user.name=Fixture", "-c", "user.email=local@example.invalid", "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = fixture.workspace
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL="}
	result, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("隔离 Git %s: %v: %s", args[0], err, result)
	}
	return strings.TrimSpace(string(result))
}

// commitChild 只由测试夹具制作单一子任务的本地候选，不代替 YiFold 验收。
// 若工作树有任何额外修改，即拒绝将其混入候选。
func (fixture *twoRoundGoalFixture) commitChild(t *testing.T, name string) string {
	t.Helper()
	path, source := "", ""
	switch name {
	case "double":
		path, source = "double/double.go", doubleSource
	case "triple":
		path, source = "triple/triple.go", tripleSource
	case "quad":
		path, source = "quad/quad.go", quadSource
	case "integration":
		path, source = "integration_test.go", goalIntegrationSource
	default:
		t.Fatal("未授权的测试子任务候选")
	}
	actual, err := os.ReadFile(filepath.Join(fixture.workspace, filepath.FromSlash(path)))
	if err != nil || string(actual) != source {
		t.Fatalf("候选源码不等于本轮固定预期: %v", err)
	}
	wantStatus, wantDiff := "M "+path, path
	if name == "integration" {
		wantStatus, wantDiff = "?? "+path, ""
	}
	if status := fixture.git(t, "status", "--porcelain"); status != wantStatus ||
		fixture.git(t, "diff", "--name-only") != wantDiff || fixture.git(t, "diff", "--cached", "--name-only") != "" {
		t.Fatalf("候选含未预期工作树变更: %s", status)
	}
	fixture.git(t, "add", path)
	fixture.git(t, "commit", "-qm", "本轮候选 "+name)
	if status := fixture.git(t, "status", "--porcelain"); status != "" {
		t.Fatalf("候选提交后工作树不干净: %s", status)
	}
	return fixture.git(t, "rev-parse", "HEAD")
}
