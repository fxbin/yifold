//go:build e2e && (darwin || linux)

// [INPUT]: 无既有技能的隔离外部CLI、真实错误/帮助/实践结果、明确允许候选及原执行审批。
// [OUTPUT]: 真实候选文件、独立预检及后来不同输入通过原有技能显式加载的可复验事实。
// [POS]: 合成环回替身，不是真实模型自主学习效果；候选不自动安装、激活或扩大权限。
package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

const (
	learnSkillName     = "fixture-canonical-lines"
	learnSkillRelative = "candidate-skill/" + learnSkillName + "/SKILL.md"
	learnTaskExplore   = "探索本地 fixture-cli 的使用，规范化 a.txt；仅在实际命令成功后生成一份候选 SKILL.md，不安装。"
	learnTaskControl   = "本轮独立处理 b.txt，不读取或安装候选技能；从外部 CLI 帮助查明方式。"
	learnTaskReuse     = "$" + learnSkillName + " 本轮明确使用已审技能规范化不同的 b.txt，仍按原权限执行并核对实际结果。"
	learnAResult       = "apple-a\nzebra-a\n"
	learnBResult       = "alpha-b\nmarket-b\n"
)

var learnModePattern = regexp.MustCompile(`^--canonical-[a-f0-9]{12}$`)

type learnExecResult struct {
	Argv         []string `json:"argv"`
	ExitCode     int      `json:"exit_code"`
	Stdout       string   `json:"stdout"`
	Stderr       string   `json:"stderr"`
	OutputCapped bool     `json:"output_capped"`
}

type discoveryLearnProvider struct {
	t                *testing.T
	mu               sync.Mutex
	phase            string
	counts           map[string]int
	actualHelpModes  map[string]string
	draft            string
	approvedSkillSHA string
	observedSkill    *contract.SkillContent
}

func (p *discoveryLearnProvider) phaseStart(phase string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.phase = phase
}

func (p *discoveryLearnProvider) count(phase string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.counts[phase]
}

func learnModeFromHelp(stdout string) (string, bool) {
	// 成功参数取自刚刚执行的真实外部 --help 输出，不能从夹具预置答案直接取。
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 2 || lines[0] != "USAGE=fixture-cli MODE INPUT" || !strings.HasPrefix(lines[1], "MODE=") {
		return "", false
	}
	mode := strings.TrimPrefix(lines[1], "MODE=")
	return mode, learnModePattern.MatchString(mode)
}

func learnModeFromSkill(body string) (string, bool) {
	mode := ""
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "MODE=") {
			continue
		}
		if mode != "" {
			return "", false
		}
		mode = strings.TrimPrefix(line, "MODE=")
	}
	return mode, learnModePattern.MatchString(mode)
}

func learnedDraft(mode string) string {
	return "---\nname: " + learnSkillName + "\ndescription: Reuse the locally validated canonical line procedure.\ndisable-model-invocation: true\nuser-invocable: true\n---\n" +
		"# Canonical lines\nMODE=" + mode + "\n" +
		"Only when the reviewed local fixture-cli is present, use its learned MODE with a user selected relative INPUT: fixture-cli MODE INPUT.\n" +
		"Use exec_command within the current task and its existing approval rules. Validate exit zero and sorted unique output, and stop on invalid input. If MODE is no longer accepted, inspect fixture-cli --help rather than guessing. Do not install anything, send data externally, or enlarge permissions.\n"
}

func learnSSE(w http.ResponseWriter, phase string, ordinal int, tool string, args json.RawMessage, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	reason := "stop"
	if tool != "" {
		reason = "tool_calls"
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":%q,\"function\":{\"name\":%q,\"arguments\":%q}}]}}]}\n\n", fmt.Sprintf("learn-%s-%d", phase, ordinal), tool, string(args))
	} else {
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", encode(text))
	}
	fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":%q}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\n", reason)
	fmt.Fprint(w, "data: [DONE]\n\n")
	w.(http.Flusher).Flush()
}

func (p *discoveryLearnProvider) serve(w http.ResponseWriter, r *http.Request) {
	var call struct {
		Model    string          `json:"model"`
		Messages []ports.Message `json:"messages"`
		Tools    []struct {
			Function struct{ Name, Description string }
		}
	}
	reject := func(reason string) { p.t.Error(reason); w.WriteHeader(http.StatusBadRequest) }
	if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-learn-fixture" ||
		json.NewDecoder(r.Body).Decode(&call) != nil || call.Model != "skill-fixture-model" || len(call.Messages) == 0 {
		reject("B55收到非约定的物理合成模型请求")
		return
	}
	p.mu.Lock()
	phase := p.phase
	p.counts[phase]++
	n := p.counts[phase]
	approvedSHA := p.approvedSkillSHA
	p.mu.Unlock()
	taskText := map[string]string{"explore": learnTaskExplore, "control": learnTaskControl, "reuse": learnTaskReuse}[phase]
	var foundTask, skillTool bool
	for _, m := range call.Messages {
		if m.Role == "user" && m.Content == taskText {
			foundTask = true
		}
	}
	for _, tool := range call.Tools {
		if tool.Function.Name == "skill" {
			skillTool = true
			if phase == "reuse" && !strings.Contains(tool.Function.Description, learnSkillName) ||
				phase != "reuse" && strings.Contains(tool.Function.Description, learnSkillName) {
				reject("候选技能未显式安装/选择时进入可用目录，或已选技能缺失")
				return
			}
		}
	}
	if !foundTask || !skillTool {
		reject("实际请求缺原任务或明确配置的现有skill工具")
		return
	}
	last := call.Messages[len(call.Messages)-1]
	readExec := func(wantArgv []string, code int, wantStdout string) (learnExecResult, bool) {
		var result contract.ToolResult
		var data learnExecResult
		ok := last.Role == "tool" && json.Unmarshal([]byte(last.Content), &result) == nil && json.Unmarshal(result.Data, &data) == nil &&
			!result.Truncated && !data.OutputCapped && reflect.DeepEqual(data.Argv, wantArgv) && data.ExitCode == code &&
			(result.OK == (code == 0)) && ((code == 0 && result.Code == "ok") || (code != 0 && result.Code == "nonzero_exit")) &&
			(wantStdout == "" || data.Stdout == wantStdout)
		return data, ok
	}
	execTool := func(argv ...string) {
		learnSSE(w, phase, n, "exec_command", encode(tools.ExecArguments{Argv: argv, CWD: ".", TimeoutMS: 5000, MaxOutputBytes: 4096}), "")
	}
	getHelp := func() (string, bool) {
		data, ok := readExec([]string{"./fixture-cli", "--help"}, 0, "")
		if !ok {
			return "", false
		}
		mode, ok := learnModeFromHelp(data.Stdout)
		if ok {
			p.mu.Lock()
			p.actualHelpModes[phase] = mode
			p.mu.Unlock()
		}
		return mode, ok
	}
	p.mu.Lock()
	learned := p.actualHelpModes[phase]
	p.mu.Unlock()
	switch phase {
	case "explore":
		switch n {
		case 1:
			execTool("./fixture-cli", "--legacy", "a.txt")
			return
		case 2:
			data, ok := readExec([]string{"./fixture-cli", "--legacy", "a.txt"}, 2, "")
			if !ok || !strings.Contains(data.Stderr, "use --help") {
				reject("没有真实未知模式错误")
				return
			}
			execTool("./fixture-cli", "--help")
			return
		case 3:
			mode, ok := getHelp()
			if !ok {
				reject("未解析实际CLI帮助")
				return
			}
			execTool("./fixture-cli", mode, "a.txt")
			return
		case 4:
			if _, ok := readExec([]string{"./fixture-cli", learned, "a.txt"}, 0, learnAResult); !ok {
				reject("未实际得到A独立预期结果，禁止草稿")
				return
			}
			draft := learnedDraft(learned)
			p.mu.Lock()
			p.draft = draft
			p.mu.Unlock()
			learnSSE(w, phase, n, "apply_patch", encode(map[string]string{"path": learnSkillRelative, "mode": "create", "expected_sha256": "absent", "content": draft}), "")
			return
		case 5:
			p.mu.Lock()
			draft := p.draft
			p.mu.Unlock()
			var result contract.ToolResult
			var data struct {
				Path       string `json:"path"`
				BeforeHash string `json:"before_hash"`
				AfterHash  string `json:"after_hash"`
			}
			if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Truncated ||
				json.Unmarshal(result.Data, &data) != nil || data.Path != learnSkillRelative || data.BeforeHash != "absent" ||
				data.AfterHash != goalMemorySHA(draft) || result.SHA256 != goalMemorySHA(draft) {
				reject("候选未真实写入本次指定非注册目录")
				return
			}
			learnSSE(w, phase, n, "", nil, "已完成候选，等待独立检查，未安装。")
			return
		}
	case "control":
		switch n {
		case 1:
			execTool("./fixture-cli", "--help")
			return
		case 2:
			mode, ok := getHelp()
			if !ok {
				reject("独立对照未从真实help取方式")
				return
			}
			execTool("./fixture-cli", mode, "b.txt")
			return
		case 3:
			if _, ok := readExec([]string{"./fixture-cli", learned, "b.txt"}, 0, learnBResult); !ok {
				reject("独立对照B实际输出不符")
				return
			}
			learnSSE(w, phase, n, "", nil, "独立对照已取得当前规范化结果。")
			return
		}
	case "reuse":
		switch n {
		case 1:
			learnSSE(w, phase, n, "skill", encode(map[string]string{"name": learnSkillName}), "")
			return
		case 2:
			// 成功skill回执中正文可以是摘要，必须从已持久化的真实技能上下文获取完整材料。
			const prefix = "以下技能说明来自此前已成功写入 Journal 的外部内容快照。"
			var actual []contract.SkillContent
			matches := 0
			for _, m := range call.Messages {
				if m.Role != "user" || !strings.HasPrefix(m.Content, prefix) {
					continue
				}
				_, body, ok := strings.Cut(m.Content, "\n")
				if !ok || json.Unmarshal([]byte(body), &actual) != nil {
					reject("实际历史技能上下文不可解析")
					return
				}
				matches++
			}
			var tool contract.ToolResult
			if matches != 1 || len(actual) != 1 || last.Role != "tool" || json.Unmarshal([]byte(last.Content), &tool) != nil || !tool.OK ||
				actual[0].Name != learnSkillName || actual[0].Scope != "user" || actual[0].SHA256 != approvedSHA ||
				!contract.ValidEvidenceDigest(actual[0].SourceDigest) || !contract.ValidEvidenceDigest(approvedSHA) {
				reject("实际加载快照与经人工检查的已安装候选不同")
				return
			}
			mode, ok := learnModeFromSkill(actual[0].Instructions)
			if !ok {
				reject("后来模型未从真实载入的历史技能取得方式")
				return
			}
			p.mu.Lock()
			p.observedSkill = &actual[0]
			p.actualHelpModes[phase] = mode
			p.mu.Unlock()
			execTool("./fixture-cli", mode, "b.txt")
			return
		case 3:
			if _, ok := readExec([]string{"./fixture-cli", learned, "b.txt"}, 0, learnBResult); !ok {
				reject("复用B真实输出不符")
				return
			}
			learnSSE(w, phase, n, "", nil, "按显式已审技能取得当前结果。")
			return
		}
	}
	reject("合成模型请求次数/阶段超出固定实验")
}

func TestExternalCLIDiscoveryCandidateExplicitSkillReuseE2E(t *testing.T) {
	// 构建真实CLI只用本地已缓存依赖；实际运行时使用之后设定的空HOME。
	t.Setenv("GOENV", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GONOPROXY", "none")
	t.Setenv("GOPRIVATE", "")
	t.Setenv("GOWORK", "off")
	binary := buildYiFoldBinary(t)
	home, workspace, state := t.TempDir(), t.TempDir(), t.TempDir()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "XDG_DATA_HOME": filepath.Join(home, "data"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_MAX_TURNS": "", "AGENT_MAX_TOOL_CALLS": "", "AGENT_MAX_INPUT_TOKENS": "", "AGENT_MAX_OUTPUT_TOKENS": "", "AGENT_MAX_WALL_TIME": "", "AGENT_MAX_COST_USD": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "NO_PROXY": "127.0.0.1,localhost", "YIFOLD_E2E_LEARN_KEY": "e2e-learn-fixture"} {
		t.Setenv(k, v)
	}
	if _, err := os.Lstat(filepath.Join(home, ".yifold")); !os.IsNotExist(err) {
		t.Fatal("学习验收必须空HOME")
	}
	// 真实本机外部CLI的正确参数由独立夹具产生；模型替身只读help，不能直接接触这个变量。
	mode := "--canonical-" + strings.TrimPrefix(goalMemorySHA(workspace), "sha256:")[:12]
	script := "#!/bin/sh\nset -eu\n"
	script += fmt.Sprintf("MODE='%s'\n", mode)
	script += `if [ "$#" -eq 1 ] && [ "$1" = "--help" ]; then
  printf 'USAGE=fixture-cli MODE INPUT\nMODE=%s\n' "$MODE"
  exit 0
fi
if [ "$#" -ne 2 ] || [ "$1" != "$MODE" ]; then
  printf 'unsupported mode; use --help\n' >&2
  exit 2
fi
case "$2" in ""|*/*|.*) exit 4;; esac
if [ ! -f "$2" ]; then exit 4; fi
if LC_ALL=C /usr/bin/grep -q '[^a-z-]' "$2"; then
  printf 'invalid input\n' >&2
  exit 5
fi
LC_ALL=C /usr/bin/sort -u "$2"
`
	for path, body := range map[string]string{"fixture-cli": script, "a.txt": "zebra-a\napple-a\nzebra-a\n", "b.txt": "market-b\nalpha-b\nmarket-b\n", "invalid.txt": "bad=1\n"} {
		perm := os.FileMode(0600)
		if path == "fixture-cli" {
			perm = 0700
		}
		if err := os.WriteFile(filepath.Join(workspace, path), []byte(body), perm); err != nil {
			t.Fatal(err)
		}
	}
	candidate := filepath.Join(workspace, filepath.Dir(learnSkillRelative))
	if err := os.MkdirAll(candidate, 0700); err != nil {
		t.Fatal(err)
	}
	candidateFile := filepath.Join(workspace, learnSkillRelative)
	p := &discoveryLearnProvider{t: t, counts: map[string]int{}, actualHelpModes: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(server.Close)
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.ID = "custom"
	cfg.Provider.BaseURL = server.URL
	cfg.Provider.Model = "skill-fixture-model"
	cfg.Provider.APIKeyEnv = "YIFOLD_E2E_LEARN_KEY"
	cfg.Policy.Write = "ask"
	cfg.Policy.Exec = "ask"
	cfg.Skills = &config.SkillsConfig{Enabled: true}
	cfg.Budget.MaxTurns = 12
	cfg.Budget.MaxToolCalls = 12
	if err := config.Validate(cfg); err != nil {
		t.Fatal(err)
	}
	svc := app.Service{}
	// 限定批准本测试已观察的原tool提议，不批准其他工具或任意命令。
	runPhase := func(phase, taskText string, wantApprovals []string, wantToolNames []string) (app.RunResult, []domain.Event) {
		t.Helper()
		p.phaseStart(phase)
		result, err := svc.Run(t.Context(), app.RunOptions{Task: taskText, Workspace: workspace, StateDir: state, Config: cfg})
		id := result.ID
		for i, expected := range wantApprovals {
			var waiting *ports.WaitingApprovalError
			if !errors.As(err, &waiting) || waiting.RunID != id || waiting.OperationID == "" || waiting.Fingerprint == "" {
				t.Fatal("原操作未到真实Ask", phase, i, err)
			}
			v, inspectErr := svc.Inspect(t.Context(), workspace, state, cfg, id, true)
			if inspectErr != nil {
				t.Fatal(inspectErr)
			}
			var proposal struct {
				ToolName  string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			for _, event := range v.Events {
				if event.OperationID != nil && *event.OperationID == waiting.OperationID && event.Type == domain.EventToolCallProposed {
					if json.Unmarshal(event.Payload, &proposal) != nil {
						t.Fatal("原审批提议不可读")
					}
				}
			}
			if proposal.ToolName != expected {
				t.Fatal("非本次明确批准的工具", phase, proposal.ToolName)
			}
			if expected == "exec_command" {
				var cmd tools.ExecArguments
				if json.Unmarshal(proposal.Arguments, &cmd) != nil || len(cmd.Argv) < 2 || cmd.Argv[0] != "./fixture-cli" || cmd.CWD != "." || len(cmd.Env) != 0 || len(cmd.EnvRefs) != 0 {
					t.Fatal("未授权外部命令提议", phase)
				}
			} else if expected == "apply_patch" {
				var patch struct {
					Path, Mode, Content string
					ExpectedSHA256      string `json:"expected_sha256"`
				}
				p.mu.Lock()
				expectedDraft := p.draft
				p.mu.Unlock()
				if json.Unmarshal(proposal.Arguments, &patch) != nil || patch.Path != learnSkillRelative || patch.Mode != "create" || patch.ExpectedSHA256 != "absent" || expectedDraft == "" || patch.Content != expectedDraft {
					t.Fatal("未授权候选写路径")
				}
				if _, err := os.Lstat(candidateFile); !os.IsNotExist(err) {
					t.Fatal("候选在批准前已写入")
				}
			}
			result, err = svc.Resume(t.Context(), app.ResumeOptions{RunID: id, Workspace: workspace, StateDir: state, Config: cfg, ExpectedApprovalOperationID: waiting.OperationID, Approval: ports.Approval{Approve: true, Fingerprint: waiting.Fingerprint, Reason: "合成测试明确批准此原操作"}})
		}
		if err != nil || result.ID != id || result.Response == "" {
			t.Fatal("原隔离运行未完成", phase, err)
		}
		inspected, err := svc.Inspect(t.Context(), workspace, state, cfg, id, true)
		if err != nil || inspected.Projection.State != domain.RunCompleted {
			t.Fatal("原Journal缺实际完成", phase, err)
		}
		var names []string
		approvals := 0
		for _, event := range inspected.Events {
			if event.Type == domain.EventToolCallProposed {
				var x struct {
					ToolName string `json:"tool_name"`
				}
				if json.Unmarshal(event.Payload, &x) != nil {
					t.Fatal("原工具提议损坏")
				}
				names = append(names, x.ToolName)
			}
			if event.Type == domain.EventApprovalGranted {
				approvals++
			}
		}
		if !reflect.DeepEqual(names, wantToolNames) || approvals != len(wantApprovals) {
			t.Fatal("独立原工具/审批轨迹非预期", phase, names, approvals)
		}
		return result, inspected.Events
	}
	cli := func(ok bool, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = workspace
		cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C", "XDG_CONFIG_HOME=" + filepath.Join(home, "config")}
		raw, err := cmd.CombinedOutput()
		if (err == nil) != ok {
			t.Fatalf("真实skills CLI退出不符 %s: %v %s", args[1], err, raw)
		}
		return raw
	}
	catalog := func() *skills.SkillCatalog {
		t.Helper()
		v, err := svc.Skills(workspace, false)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if len(catalog().Entries()) != 0 {
		t.Fatal("初始不应有技能")
	}
	explore, exploreEvents := runPhase("explore", learnTaskExplore, []string{"exec_command", "exec_command", "exec_command", "apply_patch"}, []string{"exec_command", "exec_command", "exec_command", "apply_patch"})
	if p.count("explore") != 5 || len(catalog().Entries()) != 0 || len(bytes.TrimSpace(cli(true, "skills", "list", "--workspace", workspace, "--json"))) != 0 {
		t.Fatal("候选不应被自动发现或激活")
	}
	draft, err := os.ReadFile(candidateFile)
	if err != nil {
		t.Fatal(err)
	}
	draftSHA := goalMemoryRefSHA(draft)
	foundMode, ok := learnModeFromSkill(string(draft))
	if !ok || foundMode != mode || bytes.Contains(draft, []byte("apple-a")) || bytes.Contains(draft, []byte("zebra-a")) || bytes.Contains(draft, []byte("a.txt")) ||
		bytes.Contains(draft, []byte(workspace)) || bytes.Contains(draft, []byte(home)) || bytes.Contains(draft, []byte("e2e-learn-fixture")) {
		t.Fatal("候选未记录实际可泛化方式，或携带原输入/路径/凭据")
	}
	var checked skills.SkillSourceInspection
	if json.Unmarshal(cli(true, "skills", "inspect-source", candidate, "--json"), &checked) != nil || checked.Name != learnSkillName || !checked.ManualOnlyHint ||
		!checked.UserInvocableHint || checked.PackageFiles != 1 || checked.PackageBytes != int64(len(draft)) {
		t.Fatal("独立真实skills source预检未通过")
	}
	var textCheck skills.SkillSourceTextCheck
	if json.Unmarshal(cli(true, "skills", "inspect-source", candidate, "--require-text-resource", "SKILL.md", "--json"), &textCheck) != nil ||
		textCheck.Required != 1 || textCheck.Matched != 1 || textCheck.Missing != 0 || textCheck.NonText != 0 {
		t.Fatal("独立真实文本资源核验未通过")
	}
	// 第二个独立程序对不同B和坏输入运行候选实际记录的mode，不以模型自述验收。
	actual := func(input string, wantExit int, wantOutput string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(workspace, "fixture-cli"), foundMode, input)
		cmd.Dir = workspace
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C"}
		raw, err := cmd.Output()
		var exit *exec.ExitError
		if wantExit == 0 && err != nil || wantExit != 0 && (!errors.As(err, &exit) || exit.ExitCode() != wantExit) || string(raw) != wantOutput {
			t.Fatal("独立外部CLI oracle输出不符", input, err, string(raw))
		}
	}
	actual("b.txt", 0, learnBResult)
	actual("invalid.txt", 5, "")
	// 未安装对照也必须通过相同真实B，只是在实际exec_help额外1命令。
	control, controlEvents := runPhase("control", learnTaskControl, []string{"exec_command", "exec_command"}, []string{"exec_command", "exec_command"})
	if p.count("control") != 3 || control.ID == explore.ID || len(catalog().Entries()) != 0 {
		t.Fatal("未安装对照不是独立成功")
	}
	// 仅合成测试操作者明确审批在临时HOME内安装原候选；重新核对原SHA，避免隐式发布/改变源。
	draftAgain, err := os.ReadFile(candidateFile)
	if err != nil || goalMemoryRefSHA(draftAgain) != draftSHA {
		t.Fatal("已审候选漂移", err)
	}
	cli(true, "skills", "install", candidate, "--workspace", workspace, "--scope", "user", "--json")
	installed := filepath.Join(home, ".yifold", "skills", learnSkillName, "SKILL.md")
	raw, err := os.ReadFile(installed)
	if err != nil || !bytes.Equal(raw, draft) {
		t.Fatal("显式安装未保留候选精确字节", err)
	}
	entries := catalog().Entries()
	if len(entries) != 1 || entries[0].Name != learnSkillName || entries[0].Scope != "user" || !entries[0].ManualOnly || entries[0].SHA256 != draftSHA {
		t.Fatal("原手动技能未正确发现")
	}
	cli(false, "skills", "install", candidate, "--workspace", workspace, "--scope", "user", "--json")
	if after, err := os.ReadFile(installed); err != nil || !bytes.Equal(after, draft) || !reflect.DeepEqual(catalog().Entries(), entries) {
		t.Fatal("同名重复安装错误覆盖已审原字节")
	}
	p.mu.Lock()
	p.approvedSkillSHA = draftSHA
	p.mu.Unlock()
	reuse, reuseEvents := runPhase("reuse", learnTaskReuse, []string{"exec_command"}, []string{"skill", "exec_command"})
	if p.count("reuse") != 3 || reuse.ID == control.ID || reuse.ID == explore.ID {
		t.Fatal("复用不应复用旧Run或改变原请求数")
	}
	p.mu.Lock()
	observed := p.observedSkill
	helpExplore := p.actualHelpModes["explore"]
	helpControl := p.actualHelpModes["control"]
	helpReuse := p.actualHelpModes["reuse"]
	p.mu.Unlock()
	if observed == nil || observed.SHA256 != draftSHA || observed.SourceDigest != entries[0].SourceDigest || helpExplore != mode || helpControl != mode || helpReuse != mode {
		t.Fatal("实际探索/后来加载不是同一经核方式")
	}
	// 直接从新Run Journal关联真实skill成功，而不是只相信环回收到的上下文。
	loaded := 0
	for _, event := range reuseEvents {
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
		var content contract.SkillContent
		if !x.Result.OK || json.Unmarshal(x.Result.Data, &content) != nil || !reflect.DeepEqual(content, *observed) {
			t.Fatal("实际成功技能载入未原样持久化")
		}
		loaded++
	}
	if loaded != 1 {
		t.Fatal("原运行没有唯一成功技能快照", loaded)
	}
	reviewMatchedSkillReuseE2E(t, binary, workspace, state, home, cfg, control, reuse, controlEvents, reuseEvents, observed)
	if p.count("control") != 3 || p.count("reuse") != 3 {
		t.Fatal("历史对照触发额外模型请求")
	}
	prior, err := svc.Inspect(t.Context(), workspace, state, cfg, explore.ID, true)
	if err != nil || !reflect.DeepEqual(prior.Events, exploreEvents) {
		t.Fatal("后来安装/复用污染旧探索运行历史", err)
	}
	for path, original := range map[string]string{"fixture-cli": script, "a.txt": "zebra-a\napple-a\nzebra-a\n", "b.txt": "market-b\nalpha-b\nmarket-b\n", "invalid.txt": "bad=1\n", learnSkillRelative: string(draft)} {
		if got, err := os.ReadFile(filepath.Join(workspace, path)); err != nil || string(got) != original {
			t.Fatal("真实源或候选被意外改动", path)
		}
	}
	t.Logf("真实外部CLI未知参数错误→help解析→A正确后唯一批准候选，独立inspect-source/文本/B成功/坏输入拒；未安装候选原catalog=0；明确测试安装sha=%s，同名重复拒；对照/复用各3物理HTTP，实际外部命令2→1（skill加载额外1），原exec Ask仍在，旧Journal保持。探索5物理HTTP+3外部命令+1原draft批准；非真实LLM/收益。", draftSHA)
}
