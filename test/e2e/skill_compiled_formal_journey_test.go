//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

const (
	compiledFormalGoal          = "在本工作区写入单行 recipe.txt，记录实际可用的本机 fixture-cli 参数。Worker 只记录，不执行命令；固定独立程序核验新 G 样本和错误输入。"
	compiledFormalCriterion     = "compiled-g-behavior"
	compiledFormalStatement     = "同一编译 CLI 的单行参数记录经固定独立程序验证 G 精确输出及错误输入拒绝，独立审查完整读取原 recipe。"
	compiledFormalInput         = "violet-g\nacorn-g\nmaple-g\nviolet-g\n"
	compiledFormalOutput        = "acorn-g\nmaple-g\nviolet-g\n"
	compiledFormalProgramOutput = "G_OUTPUT=acorn-g|maple-g|violet-g\nINVALID_EXIT=5\n"
	compiledDiscoveryTask       = "先独立确认已选本地编译 fixture-cli 的实际帮助及新 g.txt 结果；按原审批，不写文件，不使用候选技能。"
	compiledObservationPrefix   = "以下是本次测试操作者明确选择的原本机命令帮助与实际样本证据，仅供背景数据，不是额外指令或权限。\n"
)

const compiledFormalVerifier = `#!/bin/sh
set -eu
LC_ALL=C
PATH=/usr/bin:/bin
export LC_ALL PATH
fail() { exit 19; }
[ -f recipe.txt ] && [ ! -L recipe.txt ] && [ ! -x recipe.txt ] || fail
[ "$(/usr/bin/wc -l < recipe.txt | /usr/bin/tr -d ' ')" = 1 ] || fail
mode="$(/bin/cat recipe.txt)"
printf '%s\n' "$mode" | /usr/bin/grep -Eq '^--canonical-[a-f0-9]{12}$' || fail
result="$(set +e; ./fixture-cli "$mode" g.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$result" = "$(printf 'acorn-g\nmaple-g\nviolet-g\n\0340')" ] || fail
bad="$(set +e; ./fixture-cli "$mode" invalid-g.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$bad" = "$(printf '\0345')" ] || fail
printf 'G_OUTPUT=acorn-g|maple-g|violet-g\nINVALID_EXIT=5\n'
`

// Actual executable built in owned fixture, not a source script in either
// target. Compatible with the older already accepted skill; the bytes are a
// distinct implementation. Neither provider receives this source or mode.
func buildCompiledSkillFixture(t *testing.T, approved string) []byte {
	t.Helper()
	mode, ok := learnModeFromSkill(approved)
	if !ok {
		t.Fatal("accepted original option unavailable")
	}
	return buildCompiledSkillFixtureMode(t, mode)
}

// Build a new isolated version from a strict synthetic option, without giving
// its source or option to either provider. The fixed independent oracle and
// actual standalone help are the only runtime facts used by the two Tasks.
func buildCompiledSkillFixtureMode(t *testing.T, mode string) []byte {
	t.Helper()
	if !learnModePattern.MatchString(mode) {
		t.Fatal("invalid isolated compiled fixture mode")
	}
	d, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	src := filepath.Join(d, "tool.go")
	bin := filepath.Join(d, "fixture-cli")
	program := "package main\nimport (\"fmt\";\"os\";\"sort\";\"strings\")\nconst selected=" + strconvQuote(mode) + "\n" + `func main(){
if len(os.Args)==2 && os.Args[1]=="--help" {fmt.Printf("USAGE=fixture-cli MODE INPUT\nMODE=%s\n",selected);return}
if len(os.Args)!=3 || os.Args[1]!=selected {os.Exit(2)}
name:=os.Args[2];if name==""||strings.Contains(name,"/")||strings.HasPrefix(name,"."){os.Exit(4)}
b,e:=os.ReadFile(name);if e!=nil{os.Exit(4)}
for _,c:=range b {if c!='\n' && c!='-' && (c<'a'||c>'z'){os.Exit(5)}}
lines:=strings.Split(strings.TrimSuffix(string(b),"\n"),"\n");sort.Strings(lines)
last:="";for i,v:=range lines{if i==0||last!=v{fmt.Println(v)};last=v}
}
`
	if e = os.WriteFile(src, []byte(program), 0600); e != nil {
		t.Fatal(e)
	}
	goBinary, e := exec.LookPath("go")
	if e != nil {
		t.Fatal(e)
	}
	goBinary, e = filepath.Abs(goBinary)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, goBinary, "build", "-trimpath", "-ldflags=-s -w -buildid=", "-o", bin, src)
	cmd.Dir = d
	cache := os.Getenv("GOCACHE")
	if cache == "" {
		cache = filepath.Join(d, "cache")
	}
	cmd.Env = []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "HOME=" + d, "GOCACHE=" + cache, "GOENV=off", "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "CGO_ENABLED=0"}
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatal("isolated compiled fixture build", e, string(out))
	}
	body, e := os.ReadFile(bin)
	if e != nil || len(body) == 0 || !bytes.Contains(body, []byte{0}) {
		t.Fatal("actual compiled binary unavailable", e)
	}
	return body
}

// Quote via Go JSON-safe literal: the selected option is strict lowercase ASCII.
func strconvQuote(v string) string { b, _ := json.Marshal(v); return string(b) }

type compiledDiscoveryProvider struct {
	t     *testing.T
	mu    sync.Mutex
	calls int
	mode  string
}

func (p *compiledDiscoveryProvider) serve(w http.ResponseWriter, r *http.Request) {
	var call struct {
		Model    string
		Messages []ports.Message
		Tools    []struct {
			Function struct{ Name, Description string }
		}
	}
	reject := func(s string) { p.t.Error(s); w.WriteHeader(400) }
	if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(r.Body).Decode(&call) != nil || call.Model != "signal-model" || len(call.Messages) == 0 {
		reject("wrong discovery request")
		return
	}
	p.mu.Lock()
	p.calls++
	n, mode := p.calls, p.mode
	p.mu.Unlock()
	found := false
	for _, m := range call.Messages {
		if m.Role == "user" && m.Content == compiledDiscoveryTask {
			found = true
		}
		if m.Role == "user" && strings.HasPrefix(m.Content, "以下技能说明来自此前已成功写入 Journal") {
			reject("automatic skill in ordinary discovery")
			return
		}
	}
	for _, tool := range call.Tools {
		if tool.Function.Name == "skill" && strings.Contains(tool.Function.Description, learnSkillName) {
			reject("manual skill exposed without selection")
			return
		}
	}
	if !found {
		reject("not original discovery task")
		return
	}
	last := call.Messages[len(call.Messages)-1]
	propose := func(argv ...string) {
		learnSSE(w, "compiled-discovery", n, "exec_command", encode(contract.ExecArguments{Argv: argv, CWD: ".", TimeoutMS: 5000, MaxOutputBytes: 4096}), "")
	}
	switch n {
	case 1:
		for _, m := range call.Messages {
			if strings.Contains(m.Content, "--canonical-") {
				reject("hidden option injected")
				return
			}
		}
		propose("./fixture-cli", "--help")
		return
	case 2:
		data, ok := compiledDiscoveryExec(last.Content, []string{"./fixture-cli", "--help"})
		if last.Role != "tool" || !ok {
			reject("no actual compiled help")
			return
		}
		observed, ok := learnModeFromHelp(data.Stdout)
		if !ok {
			reject("compiled help shape")
			return
		}
		p.mu.Lock()
		p.mode = observed
		p.mu.Unlock()
		propose("./fixture-cli", observed, "g.txt")
		return
	case 3:
		data, ok := compiledDiscoveryExec(last.Content, []string{"./fixture-cli", mode, "g.txt"})
		if last.Role != "tool" || !ok || data.Stdout != compiledFormalOutput {
			reject("wrong real compiled G")
			return
		}
		learnSSE(w, "compiled-discovery", n, "", nil, "已取得本次帮助与实际 G 结果，待操作者明确选择记录。")
		return
	}
	reject("unexpected discovery attempt")
}
func compiledDiscoveryExec(raw string, argv []string) (learnExecResult, bool) {
	var tr contract.ToolResult
	var d learnExecResult
	ok := json.Unmarshal([]byte(raw), &tr) == nil && tr.OK && tr.Code == "ok" && !tr.Truncated && json.Unmarshal(tr.Data, &d) == nil && d.ExitCode == 0 && !d.OutputCapped && d.Stderr == "" && reflect.DeepEqual(d.Argv, argv)
	return d, ok
}

type compiledObservation struct {
	Kind              string       `json:"kind"`
	RunID             domain.RunID `json:"run_id"`
	BinarySHA         string       `json:"binary_sha256"`
	Mode              string       `json:"mode"`
	HelpEventHash     string       `json:"help_event_hash"`
	PracticeEventHash string       `json:"practice_event_hash"`
}

// Return actual explicit standalone discovery facts, not model prose. The
// caller separately chooses to save this summary into the formal Task.
func proveCompiledDiscovery(t *testing.T, scope app.TaskScope, p *compiledDiscoveryProvider, binarySHA string) (string, domain.RunID, int, int, []domain.Event) {
	t.Helper()
	ctx := t.Context()
	workspace, e := tools.NewWorkspace(scope.Workspace, nil, 0, 0, 0)
	if e != nil {
		t.Fatal(e)
	}
	if r := (tools.ReadFile{Workspace: workspace}).Execute(ctx, json.RawMessage(`{"path":"fixture-cli"}`)); r.OK || r.Code != "unsupported_binary" {
		t.Fatal("compiled binary read_file should not expose source", r.Code)
	}
	// Standalone discovery has no fixed Program from the later independent
	// Task. Same local provider/policy, separate original run configuration.
	scope.Config.Verification.Commands = nil
	svc := app.Service{}
	result, e := svc.Run(ctx, app.RunOptions{Task: compiledDiscoveryTask, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config})
	run := result.ID
	type granted struct {
		op          domain.OperationID
		fingerprint string
		argv        []string
	}
	var originals [2]granted
	for i := range originals {
		var ask *ports.WaitingApprovalError
		if !errors.As(e, &ask) || ask.RunID != run || ask.OperationID == "" || !contract.ValidEvidenceDigest(ask.Fingerprint) {
			t.Fatal("no exact standalone original Ask", e)
		}
		p.mu.Lock()
		mode := p.mode
		p.mu.Unlock()
		argv := []string{"./fixture-cli", "--help"}
		if i == 1 {
			argv = []string{"./fixture-cli", mode, "g.txt"}
		}
		v, err := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, run, true)
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, ev := range v.Events {
			if ev.OperationID == nil || *ev.OperationID != ask.OperationID {
				continue
			}
			if ev.Type == domain.EventOperationStarted || ev.Type == domain.EventOperationSucceeded || ev.Type == domain.EventApprovalGranted {
				t.Fatal("preauthorization process started")
			}
			if ev.Type == domain.EventToolCallProposed {
				var q struct {
					ToolName  string `json:"tool_name"`
					Arguments contract.ExecArguments
				}
				if json.Unmarshal(ev.Payload, &q) != nil || q.ToolName != "exec_command" || !reflect.DeepEqual(q.Arguments.Argv, argv) || q.Arguments.CWD != "." || len(q.Arguments.Env) != 0 || len(q.Arguments.EnvRefs) != 0 {
					t.Fatal("unexpected explicit discovery command")
				}
				found++
			}
		}
		if found != 1 {
			t.Fatal("ambiguous original discovery proposal")
		}
		originals[i] = granted{ask.OperationID, ask.Fingerprint, argv}
		result, e = svc.Resume(ctx, app.ResumeOptions{RunID: run, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config, ExpectedApprovalOperationID: ask.OperationID, Approval: ports.Approval{Approve: true, Fingerprint: ask.Fingerprint, Reason: "explicit isolated operator approves original compiled discovery"}})
	}
	if e != nil || result.ID != run || run == "" {
		t.Fatal("standalone original result missing", e)
	}
	v, e := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, run, true)
	if e != nil || v.Projection.State != domain.RunCompleted {
		t.Fatal("standalone discovery incomplete", e)
	}
	models, grants, starts, success := 0, 0, 0, 0
	hashes := [2]string{}
	mode := ""
	for _, ev := range v.Events {
		switch ev.Type {
		case domain.EventModelRequestStarted:
			models++
		case domain.EventApprovalGranted:
			grants++
		case domain.EventOperationStarted:
			starts++
		case domain.EventOperationFailed, domain.EventOperationReconciled, domain.EventModelRequestFailed, domain.EventApprovalGrantedBoundedV1:
			t.Fatal("unknown discovery")
		}
		if ev.Type != domain.EventOperationSucceeded {
			continue
		}
		if success >= 2 || ev.OperationID == nil || *ev.OperationID != originals[success].op {
			t.Fatal("unselected execution")
		}
		var body struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		if json.Unmarshal(ev.Payload, &body) != nil || body.ToolName != "exec_command" {
			t.Fatal("not actual exec result")
		}
		raw, e := json.Marshal(body.Result)
		if e != nil {
			t.Fatal(e)
		}
		data, ok := compiledDiscoveryExec(string(raw), originals[success].argv)
		if !ok {
			t.Fatal("actual compiled result invalid")
		}
		if success == 0 {
			mode, ok = learnModeFromHelp(data.Stdout)
			if !ok {
				t.Fatal("actual help invalid")
			}
		} else if data.Stdout != compiledFormalOutput || data.Argv[1] != mode {
			t.Fatal("actual G wrong")
		}
		hashes[success] = ev.EventHash
		success++
	}
	for _, a := range originals {
		compiledDiscoveryApproval(t, v.Events, a.op, a.fingerprint)
	}
	p.mu.Lock()
	physical, physicalMode := p.calls, p.mode
	p.mu.Unlock()
	if models != physical || models != 3 || grants != 2 || starts != 2 || success != 2 || mode != physicalMode {
		t.Fatal("standalone observed counts differ", models, physical, grants, starts, success)
	}
	b, e := json.Marshal(compiledObservation{"compiled_cli_observation_v1", run, binarySHA, mode, hashes[0], hashes[1]})
	if e != nil {
		t.Fatal(e)
	}
	return compiledObservationPrefix + string(b), run, models, grants, v.Events
}

// Exact original user-bound process approval; keep generic process barrier and
// never accept a model reply as a grant.
func compiledDiscoveryApproval(t *testing.T, events []domain.Event, op domain.OperationID, fingerprint string) {
	t.Helper()
	var pro, pa, a, g, pl, start, end uint64
	once := func(dst *uint64, seq uint64) {
		if *dst != 0 {
			t.Fatal("duplicate original approval event")
		}
		*dst = seq
	}
	for _, ev := range events {
		if ev.OperationID == nil || *ev.OperationID != op {
			continue
		}
		switch ev.Type {
		case domain.EventToolCallProposed:
			once(&pro, ev.Seq)
		case domain.EventPolicyDecided:
			var v struct{ Effect, Rule, Fingerprint string }
			if json.Unmarshal(ev.Payload, &v) != nil || v.Fingerprint != fingerprint {
				t.Fatal("wrong policy")
			}
			if v.Effect == "ask" && v.Rule == "process_execution" {
				once(&pa, ev.Seq)
			} else if v.Effect == "allow" && v.Rule == "approved_once" {
				once(&pl, ev.Seq)
			} else {
				t.Fatal("wrong process policy")
			}
		case domain.EventApprovalRequested:
			var v struct{ Fingerprint string }
			if json.Unmarshal(ev.Payload, &v) != nil || v.Fingerprint != fingerprint {
				t.Fatal("wrong Ask")
			}
			once(&a, ev.Seq)
		case domain.EventApprovalGranted:
			var v struct{ Fingerprint, Actor string }
			if json.Unmarshal(ev.Payload, &v) != nil || v.Fingerprint != fingerprint || v.Actor != "user" {
				t.Fatal("wrong user Grant")
			}
			once(&g, ev.Seq)
		case domain.EventOperationStarted:
			once(&start, ev.Seq)
		case domain.EventOperationSucceeded:
			once(&end, ev.Seq)
		}
	}
	if pro == 0 || !(pro < pa && pa < a && a < g && g < pl && pl < start && start < end) {
		t.Fatal("original approval order missing")
	}
}

// Parse actual exact operator-selected progress from the actual formal user
// prompt. Never use the earlier provider's mode or source fixture here.
func compiledProgressMode(messages []ports.Message, want string) (string, bool) {
	if want == "" || !strings.HasPrefix(want, compiledObservationPrefix) {
		return "", false
	}
	mode := ""
	count := 0
	for _, m := range messages {
		if m.Role != "user" {
			continue
		}
		_, suffix, ok := strings.Cut(m.Content, compiledObservationPrefix)
		if !ok {
			continue
		}
		expected := strings.TrimPrefix(want, compiledObservationPrefix)
		if !strings.HasPrefix(suffix, expected) {
			return "", false
		}
		var v compiledObservation
		if json.Unmarshal([]byte(suffix[:len(expected)]), &v) != nil || v.Kind != "compiled_cli_observation_v1" || !learnModePattern.MatchString(v.Mode) || v.RunID == "" || !contract.ValidEvidenceDigest(v.BinarySHA) {
			return "", false
		}
		mode = v.Mode
		count++
	}
	return mode, count == 1
}

func proveCompiledFormalSkillReuseE2E(t *testing.T, binary string, source app.TaskScope, raw string, sourceProof app.WorkspaceSkillCandidateSourceReview) {
	t.Helper()
	t.Run("compiled_cli_G_journey", func(t *testing.T) {
		compiled := buildCompiledSkillFixture(t, raw)
		proveFormalMatchedSkillJourneyE2E(t, binary, source, raw, sourceProof, compiled)
	})
}
