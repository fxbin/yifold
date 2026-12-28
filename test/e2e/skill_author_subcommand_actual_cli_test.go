//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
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

const subcommandSkillB97 = "subcommand-learning-fixture"
const subcommandCandidateB97 = "candidate-skill/" + subcommandSkillB97 + "/SKILL.md"
const subcommandProbeB97 = "probe-a.txt"
const subcommandOutputB97 = "acorn-a\nplum-a\nzebra-a\n"
const subcommandHiddenB97 = "undocumented-fixture"

func subcommandPhysicalB97(t *testing.T) string {
	t.Helper()
	p, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	return p
}

// Actual native fixture from isolated source, not a real service or external CLI.
// The selected name is not supplied to the exploration provider; only its real
// root help and result can furnish it. The undocumented arm really succeeds too.
func buildSubcommandFixtureB97(t *testing.T, workspace string) string {
	t.Helper()
	var random [6]byte
	if _, e := rand.Read(random[:]); e != nil {
		t.Fatal(e)
	}
	mode := "canonicalize-" + hex.EncodeToString(random[:])
	d := subcommandPhysicalB97(t)
	src := filepath.Join(d, "tool.go")
	program := "package main\nimport(\"fmt\";\"os\";\"sort\";\"strings\")\nconst selected=" + strconvQuote(mode) + "\n" + `func main(){
if len(os.Args)==2&&os.Args[1]=="--help"{fmt.Printf("Usage: fixture-cli COMMAND INPUT\nCommands:\n  %s  Sort unique lines\n",selected);return}
if len(os.Args)!=3||(os.Args[1]!=selected&&os.Args[1]!="undocumented-fixture"){os.Exit(2)}
name:=os.Args[2];if name==""||strings.Contains(name,"/")||strings.HasPrefix(name,"."){os.Exit(4)}
b,e:=os.ReadFile(name);if e!=nil{os.Exit(4)};for _,c:=range b{if c!='\n'&&c!='-'&&(c<'a'||c>'z'){os.Exit(5)}}
lines:=strings.Split(strings.TrimSuffix(string(b),"\n"),"\n");sort.Strings(lines);for i,v:=range lines{if i==0||lines[i-1]!=v{fmt.Println(v)}}
}`
	if e := os.WriteFile(src, []byte(program), 0600); e != nil {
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
	outPath := filepath.Join(workspace, "fixture-cli")
	cmd := exec.CommandContext(ctx, goBinary, "build", "-trimpath", "-ldflags=-s -w -buildid=", "-o", outPath, src)
	cmd.Dir = d
	cache := os.Getenv("GOCACHE")
	if cache == "" {
		cache = filepath.Join(d, "cache")
	}
	cmd.Env = []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "HOME=" + d, "GOCACHE=" + cache, "GOENV=off", "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "CGO_ENABLED=0"}
	if raw, e := cmd.CombinedOutput(); e != nil {
		t.Fatal("native fixture compile", e, string(raw))
	}
	if raw, e := os.ReadFile(outPath); e != nil || len(raw) == 0 || !bytes.Contains(raw, []byte{0}) {
		t.Fatal("native fixture bytes missing", e)
	}
	return mode
}

// The only literal learned from root help by this fixture provider is the single
// documented random first subcommand. The negative arm explicitly exercises a
// known-working undocumented alternative to prove that success alone is insufficient.
type subcommandExploreProviderB97 struct {
	t      *testing.T
	mu     sync.Mutex
	calls  int
	mode   string
	hidden bool
}

func (p *subcommandExploreProviderB97) snapshot() (int, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls, p.mode
}
func (p *subcommandExploreProviderB97) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	reject := func(reason string) { p.t.Error(reason); w.WriteHeader(400) }
	var q struct {
		Model    string
		Messages []ports.Message
		Tools    []struct{ Function struct{ Name string } }
	}
	if !b90MCPLocal(r) || r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&q) != nil || q.Model != "signal-model" || len(q.Messages) == 0 {
		reject("wrong source local model request")
		return
	}
	p.calls++
	n := p.calls
	var result contract.ToolResult
	var data learnExecResult
	if n > 1 {
		last := q.Messages[len(q.Messages)-1]
		if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil || json.Unmarshal(result.Data, &data) != nil || result.Truncated || data.OutputCapped {
			reject("actual source tool result missing")
			return
		}
	}
	propose := func(args ...string) {
		learnSSE(w, "subcommand-explore", n, "exec_command", encode(contract.ExecArguments{Argv: args, CWD: ".", TimeoutMS: 5000, MaxOutputBytes: 4096}), "")
	}
	switch n {
	case 1:
		propose("./fixture-cli", "legacy", subcommandProbeB97)
	case 2:
		if result.OK || data.ExitCode != 2 || !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", "legacy", subcommandProbeB97}) {
			reject("actual failed direct command absent")
			return
		}
		propose("./fixture-cli", "--help")
	case 3:
		if !result.OK || data.ExitCode != 0 || !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", "--help"}) {
			reject("actual root help absent")
			return
		}
		lines := strings.Split(strings.TrimSpace(data.Stdout), "\n")
		if len(lines) != 3 || lines[0] != "Usage: fixture-cli COMMAND INPUT" || lines[1] != "Commands:" || !strings.HasPrefix(lines[2], "  canonicalize-") {
			reject("fixture root help syntax invalid")
			return
		}
		fields := strings.Fields(lines[2])
		if len(fields) != 4 || len(fields[0]) != len("canonicalize-")+12 || strings.Contains(data.Stdout, subcommandHiddenB97) {
			reject("fixture help did not expressly list only one documented command")
			return
		}
		p.mode = fields[0]
		if p.hidden {
			p.mode = subcommandHiddenB97
		}
		propose("./fixture-cli", p.mode, subcommandProbeB97)
	case 4:
		if !result.OK || data.ExitCode != 0 || data.Stdout != subcommandOutputB97 || !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", p.mode, subcommandProbeB97}) {
			reject("actual new practice result missing")
			return
		}
		learnSSE(w, "subcommand-explore", n, "", nil, "已观察本地帮助和实际输出；等待独立候选验证。")
	default:
		reject("extra source model request")
	}
}

type subcommandCLIEnvB97 struct {
	t                       *testing.T
	binary, home, workspace string
}

func (f subcommandCLIEnvB97) invoke(current bool, args ...string) (int, []byte, string) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.binary, args...)
	cmd.Dir = f.workspace
	cmd.Env = []string{"HOME=" + f.home, "USERPROFILE=" + f.home, "YIFOLD_HOME=" + filepath.Join(f.home, ".yifold"), "XDG_CONFIG_HOME=" + filepath.Join(f.home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
	if current {
		cmd.Env = append(cmd.Env, "YIFOLD_E2E_SIGNAL_KEY=e2e-task-fixture")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, e := cmd.Output()
	if ctx.Err() != nil {
		f.t.Fatal(ctx.Err())
	}
	code := 0
	if e != nil {
		var x *exec.ExitError
		if !errors.As(e, &x) {
			f.t.Fatal(e)
		}
		code = x.ExitCode()
	}
	if bytes.Contains(out, []byte("e2e-task-fixture")) || strings.Contains(stderr.String(), "e2e-task-fixture") {
		f.t.Fatal("synthetic key leaked")
	}
	f.t.Logf("actual CLI %s exit=%d", args[0], code)
	return code, out, stderr.String()
}
func (f subcommandCLIEnvB97) require(want int, current bool, args ...string) []byte {
	f.t.Helper()
	c, r, err := f.invoke(current, args...)
	if c != want || want != 0 && want != cli.ExitApproval && len(bytes.TrimSpace(r)) != 0 {
		f.t.Fatalf("actual CLI %s exit=%d want=%d stderr=%s", args[0], c, want, err)
	}
	return r
}

func runSubcommandSourceB97(t *testing.T, f subcommandCLIEnvB97, state, cfgFile string, p *subcommandExploreProviderB97, cfg config.Config) formalExplorationEvidence {
	t.Helper()
	action := func(action string, a ...string) []string {
		return append([]string{action, "--workspace", f.workspace, "--state-dir", state, "--config", cfgFile, "--json"}, a...)
	}
	f.require(cli.ExitApproval, true, action("run", "Isolated fixture: discover the local command with exact approvals, no write.")...)
	svc := app.Service{}
	runs, e := svc.ListRuns(t.Context(), f.workspace, state, cfg)
	if e != nil || len(runs) != 1 {
		t.Fatal("original source scope", e)
	}
	id := runs[0].ID
	cold := func() app.InspectResult {
		t.Helper()
		v, e := svc.Inspect(t.Context(), f.workspace, state, cfg, id, true)
		if e != nil || v.Projection.ID != id {
			t.Fatal("original source cold read", e)
		}
		return v
	}
	ops := map[domain.OperationID]bool{}
	for i := 0; i < 3; i++ {
		v := cold()
		ask := v.Projection.PendingApproval
		if ask == nil || ops[ask.OperationID] || !contract.ValidEvidenceDigest(ask.Fingerprint) {
			t.Fatal("distinct original source Ask missing")
		}
		ops[ask.OperationID] = true
		proposals := 0
		for _, ev := range v.Events {
			if ev.OperationID == nil || *ev.OperationID != ask.OperationID {
				continue
			}
			if ev.Type == domain.EventOperationStarted {
				t.Fatal("source started before approval")
			}
			if ev.Type == domain.EventToolCallProposed {
				proposals++
			}
		}
		if proposals != 1 {
			t.Fatal("current operation not exact")
		}
		want := cli.ExitApproval
		if i == 2 {
			want = cli.ExitOK
		}
		f.require(want, true, action("resume", string(id), "--approve", ask.Fingerprint)...)
	}
	v := cold()
	n, mode := p.snapshot()
	if n != 4 || mode == "" || v.Projection.State != domain.RunCompleted {
		t.Fatal("source actual Run not complete")
	}
	out := formalExplorationEvidence{RunID: id, Mode: mode, Events: v.Events}
	starts, grants := 0, 0
	for _, ev := range v.Events {
		switch ev.Type {
		case domain.EventOperationStarted:
			starts++
		case domain.EventApprovalGranted:
			grants++
		case domain.EventOperationFailed, domain.EventOperationSucceeded:
			var x struct {
				ToolName  string `json:"tool_name"`
				Result    contract.ToolResult
				ResultRef *contract.Ref `json:"result_ref"`
			}
			var d learnExecResult
			if json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != "exec_command" || json.Unmarshal(x.Result.Data, &d) != nil || x.ResultRef == nil || x.Result.Truncated || d.OutputCapped {
				t.Fatal("source artifact not exact")
			}
			switch {
			case reflect.DeepEqual(d.Argv, []string{"./fixture-cli", "legacy", subcommandProbeB97}):
				if ev.Type != domain.EventOperationFailed || d.ExitCode != 2 || out.FailureRef.SHA256 != "" {
					t.Fatal("source failed direct invocation not exact")
				}
				out.FailureRef = *x.ResultRef
			case reflect.DeepEqual(d.Argv, []string{"./fixture-cli", "--help"}):
				if ev.Type != domain.EventOperationSucceeded || d.ExitCode != 0 || out.HelpRef.SHA256 != "" {
					t.Fatal("source help not exact")
				}
				out.HelpRef = *x.ResultRef
			case reflect.DeepEqual(d.Argv, []string{"./fixture-cli", mode, subcommandProbeB97}):
				if ev.Type != domain.EventOperationSucceeded || d.ExitCode != 0 || d.Stdout != subcommandOutputB97 || out.SuccessRef.SHA256 != "" {
					t.Fatal("source practice not exact")
				}
				out.SuccessRef = *x.ResultRef
			default:
				t.Fatal("unexpected source effect")
			}
		}
	}
	if starts != 3 || grants != 3 || !contract.ValidEvidenceDigest(out.FailureRef.SHA256) || !contract.ValidEvidenceDigest(out.HelpRef.SHA256) || !contract.ValidEvidenceDigest(out.SuccessRef.SHA256) {
		t.Fatal("three actual source operations/evidence missing")
	}
	t.Log("actual native CLI failure/help/success, 3 exact source human grants and 4 local substitutes, original terminal artifacts verified")
	return out
}

func TestSkillAuthorDocumentedSubcommandActualCLI(t *testing.T) {
	binary := buildYiFoldBinary(t)
	home, workspace, sourceState, authorState := subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t)
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
		t.Setenv(k, v)
	}
	f := subcommandCLIEnvB97{t, binary, home, workspace}
	mode := buildSubcommandFixtureB97(t, workspace)
	if e := os.WriteFile(filepath.Join(workspace, subcommandProbeB97), []byte("zebra-a\nplum-a\nacorn-a\nzebra-a\n"), 0600); e != nil {
		t.Fatal(e)
	}
	p := &subcommandExploreProviderB97{t: t}
	provider := httptest.NewServer(http.HandlerFunc(p.serve))
	defer provider.Close()
	sourceCfgFile := filepath.Join(home, "source.yaml")
	sourceConfig := baseSignalConfig(provider.URL) + "\npolicy:\n  write: ask\n  exec: ask\n"
	if e := os.WriteFile(sourceCfgFile, []byte(sourceConfig), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(sourceCfgFile, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	exploration := runSubcommandSourceB97(t, f, sourceState, sourceCfgFile, p, cfg)
	if exploration.Mode != mode {
		t.Fatal("model did not learn actual random documented subcommand")
	}
	spec := &formalLearningVariant{Name: subcommandSkillB97, ProbeFile: subcommandProbeB97, ProbeInput: "zebra-a\nplum-a\nacorn-a\nzebra-a\n", ProbeOutput: subcommandOutputB97}
	digest := reviewActualLearningOpportunityCLI(t, binary, workspace, sourceState, home, cfg, exploration, spec)
	t.Log("actual original learning-opportunity CLI accepted exact source witnesses; next author draft must accept only documented first subcommand")
	// Independent author provider is deliberately unavailable until the real
	// reviewed draft and explicit claim/plan exist.
	authorModel := &subcommandAuthorProviderB97{t: t}
	authorProvider := httptest.NewServer(http.HandlerFunc(authorModel.serve))
	defer authorProvider.Close()
	authorCfgFile := filepath.Join(home, "author.yaml")
	authorCfgRaw := baseSignalConfig(authorProvider.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: candidate-behavior\n      argv: [./verify-candidate]\n      cwd: .\n"
	if e = os.WriteFile(authorCfgFile, []byte(authorCfgRaw), 0600); e != nil {
		t.Fatal(e)
	}
	authorCfg, e := config.Load(authorCfgFile, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	// Test-owned fixed verifier checks actual different sample B and bad input.
	for name, body := range map[string]string{"check-b.txt": "market-b\nalpha-b\nmarket-b\n", "invalid-b.txt": "bad=1\n", "reuse-c.txt": "oak-c\nbirch-c\nwillow-c\noak-c\n"} {
		if e = os.WriteFile(filepath.Join(workspace, name), []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e = os.WriteFile(filepath.Join(workspace, "verify-candidate"), []byte(subcommandVerifierB97), 0700); e != nil {
		t.Fatal(e)
	}
	draft := reviewActualLearningAuthorDraftCLI(t, binary, workspace, sourceState, authorState, home, authorCfgFile, digest, authorCfg, exploration, spec)
	if !strings.Contains(draft.Definition.Goal, "首个子命令提示") || strings.Contains(draft.Definition.Goal, "首个选项提示") || !reflect.DeepEqual(draft.ArgumentShape, []string{"./fixture-cli", mode, "<ARG_1>"}) || draft.Original.Help.ResultSHA256 != exploration.HelpRef.SHA256 {
		t.Fatal("new review must contain exact documented first literal only")
	}
	if w, r := authorModel.counts(); w != 0 || r != 0 {
		t.Fatal("read-only author preview invoked provider")
	}
	// An actual successful but undocumented direct practice still has an original
	// learning receipt; no author draft or candidate is thereby granted.
	negativeState, negativeTarget := subcommandPhysicalB97(t), subcommandPhysicalB97(t)
	negativeModel := &subcommandExploreProviderB97{t: t, hidden: true}
	negativeProvider := httptest.NewServer(http.HandlerFunc(negativeModel.serve))
	defer negativeProvider.Close()
	negativeCfgFile := filepath.Join(home, "undocumented.yaml")
	if e = os.WriteFile(negativeCfgFile, []byte(baseSignalConfig(negativeProvider.URL)+"\npolicy:\n  write: ask\n  exec: ask\n"), 0600); e != nil {
		t.Fatal(e)
	}
	negativeCfg, e := config.Load(negativeCfgFile, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	negative := runSubcommandSourceB97(t, f, negativeState, negativeCfgFile, negativeModel, negativeCfg)
	if negative.Mode != subcommandHiddenB97 || negative.RunID == exploration.RunID {
		t.Fatal("actual undocumented negative not distinct")
	}
	negativeDigest := reviewActualLearningOpportunityCLI(t, binary, workspace, negativeState, home, negativeCfg, negative, spec)
	hash, e := app.WorkspaceHash(workspace, authorCfg)
	if e != nil {
		t.Fatal(e)
	}
	f.require(cli.ExitFailed, false, "skills", "review-author-draft", string(negative.RunID), "--workspace", workspace, "--source-state-dir", negativeState, "--state-dir", negativeTarget, "--config", authorCfgFile, "--expect-workspace-hash", hash, "--command-digest", negativeDigest, "--candidate-name", subcommandSkillB97, "--check-id", formalLearningCriterionID, "--max-model-requests", "4", "--json")
	if entries, e := os.ReadDir(negativeTarget); e != nil || len(entries) != 0 {
		t.Fatal("undocumented author review changed target", e)
	}
	t.Log("actual undocumented working subcommand still rejects author draft; no candidate/claim")
	prepared := createActualReviewedAuthorTaskCLI(t, binary, workspace, sourceState, authorState, home, authorCfgFile, digest, authorCfg, exploration, draft, spec)
	authorModel.bind(draft)
	accepted, body, proof := executeSubcommandAuthorB97(t, f, authorState, authorCfgFile, authorCfg, prepared, authorModel)
	proveSubcommandAdoptAndReuseB97(t, f, accepted, proof, body, mode)
	for _, source := range []struct {
		state string
		cfg   config.Config
		w     formalExplorationEvidence
	}{{sourceState, cfg, exploration}, {negativeState, negativeCfg, negative}} {
		v, e := (app.Service{}).Inspect(t.Context(), workspace, source.state, source.cfg, source.w.RunID, true)
		if e != nil || !reflect.DeepEqual(v.Events, source.w.Events) {
			t.Fatal("later adoption/reuse changed original history", e)
		}
	}
	t.Log("actual documented CLI learning and independent accepted author -> explicit exact reviewed disabled install/enable -> fresh selected local C once; original history unchanged; no automatic approval or real model/causal effectiveness claim")
}

// The verifier is frozen by the fixture operator, independently of the author
// answer. A candidate must contain exactly one safe first literal; it is used as
// one argv token to the real fixture on different data and a bad input.
const subcommandVerifierB97 = `#!/bin/sh
set -eu
export LC_ALL=C
PATH=/usr/bin:/bin
export PATH
f=candidate-skill/subcommand-learning-fixture/SKILL.md
[ -f "$f" ] || exit 19
[ ! -L "$f" ] || exit 19
[ ! -x "$f" ] || exit 19
[ "$(/usr/bin/grep -c '^COMMAND=' "$f")" = 1 ] || exit 19
mode="$(/usr/bin/sed -n 's/^COMMAND=//p' "$f")"
printf '%s\n' "$mode" | /usr/bin/grep -Eq '^canonicalize-[a-f0-9]{12}$' || exit 19
if /usr/bin/grep -Eq 'probe-a\.txt|acorn-a|plum-a|zebra-a|e2e-task-fixture' "$f"; then exit 19; else [ "$?" -eq 1 ] || exit 19; fi
result="$(set +e; ./fixture-cli "$mode" check-b.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$result" = "$(printf 'alpha-b\nmarket-b\n\0340')" ] || exit 19
bad="$(set +e; ./fixture-cli "$mode" invalid-b.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$bad" = "$(printf '\0345')" ] || exit 19
printf 'B_OUTPUT=alpha-b|market-b\nINVALID_EXIT=5\n'
`

type subcommandAuthorProviderB97 struct {
	t                      *testing.T
	mu                     sync.Mutex
	goal, body, acceptance string
	criterion              contract.AcceptanceCriterion
	worker, review         int
}

func (p *subcommandAuthorProviderB97) counts() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.worker, p.review
}
func (p *subcommandAuthorProviderB97) bind(d app.SkillAuthorDraft) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.goal != "" || len(d.Definition.Criteria) != 1 || len(d.ArgumentShape) != 3 || d.ArgumentShape[2] != "<ARG_1>" {
		p.t.Fatal("invalid reviewed author shape")
	}
	p.goal, p.acceptance, p.criterion = d.Definition.Goal, d.Definition.AcceptanceDigest, d.Definition.Criteria[0]
	p.body = "---\nname: " + subcommandSkillB97 + "\ndescription: Reviewed independent local subcommand procedure.\ndisable-model-invocation: true\nuser-invocable: true\n---\n# Canonical lines\nCOMMAND=" + d.ArgumentShape[1] + "\nUse the documented first subcommand with explicitly selected input as one argv element. Recheck current root help on drift, reject errors or unknowns; never retry or inherit approval. Keep current exec_command Ask, no install or external network.\n"
}
func (p *subcommandAuthorProviderB97) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	reject := func(reason string) { p.t.Error(reason); w.WriteHeader(400) }
	var q struct {
		Model    string
		Messages []ports.Message
		Tools    []struct{ Function struct{ Name string } }
	}
	if !b90MCPLocal(r) || r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&q) != nil || q.Model != "signal-model" || len(q.Messages) == 0 || p.goal == "" {
		reject("unexpected local author request or before explicit review/prepare")
		return
	}
	var reviewRaw string
	goal := false
	for _, m := range q.Messages {
		if m.Role != "user" {
			continue
		}
		if strings.HasPrefix(m.Content, "以下技能说明来自此前已成功写入 Journal") {
			reject("uninstalled candidate loaded")
			return
		}
		goal = goal || strings.Contains(m.Content, p.goal)
		if _, tail, ok := strings.Cut(m.Content, "冻结验证上下文：\n"); ok {
			v, _, ok := strings.Cut(tail, "\n仅输出")
			if !ok || reviewRaw != "" {
				reject("wrong independent review context")
				return
			}
			reviewRaw = v
		}
	}
	available := map[string]bool{}
	for _, x := range q.Tools {
		available[x.Function.Name] = true
	}
	role, n := "worker", 0
	if reviewRaw == "" {
		if !goal || !available["apply_patch"] {
			reject("exact author goal/patch missing")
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
				Path          string           `json:"path"`
				RunID         string           `json:"run_id"`
				EventSequence uint64           `json:"event_sequence"`
				EventType     domain.EventType `json:"event_type"`
				Ref           contract.Ref
			}
		}
		if json.Unmarshal([]byte(reviewRaw), &x) != nil || p.worker != 2 || x.TargetRunID == "" || x.TerminalSequence == 0 || x.AcceptanceDigest != p.acceptance || !reflect.DeepEqual(x.Criteria, []contract.AcceptanceCriterion{p.criterion}) || len(x.ProgramCriteria) != 1 || len(available) != 3 || !available["read_file"] || !available["list_files"] || !available["search_text"] {
			reject("actual independent Program/Review missing")
			return
		}
		row := x.ProgramCriteria[0]
		if row.CriterionID != p.criterion.ID || row.Status != "passed" || len(row.Checks) != 1 || row.Checks[0].CheckID != formalLearningCriterionID || row.Checks[0].Status != "passed" {
			reject("fixed independent result missing")
			return
		}
		found := 0
		for _, a := range x.Artifacts {
			if a.Path == subcommandCandidateB97 && a.RunID == x.TargetRunID && a.EventSequence > 0 && a.EventType == domain.EventOperationSucceeded && contract.ValidEvidenceDigest(a.Ref.SHA256) && a.Ref.Bytes > 0 {
				found++
			}
		}
		if found != 1 {
			reject("exact original candidate artifact missing")
			return
		}
	}
	last := q.Messages[len(q.Messages)-1]
	if (n == 1) == (last.Role == "tool") {
		reject("original role result sequence wrong")
		return
	}
	switch {
	case role == "worker" && n == 1:
		learnSSE(w, role, n, "apply_patch", encode(map[string]string{"path": subcommandCandidateB97, "mode": "create", "expected_sha256": "absent", "content": p.body}), "")
	case role == "worker" && n == 2:
		var x contract.ToolResult
		if json.Unmarshal([]byte(last.Content), &x) != nil || !x.OK || x.Truncated || x.SHA256 != goalMemorySHA(p.body) {
			reject("actual exact candidate patch absent")
			return
		}
		learnSSE(w, role, n, "", nil, "仅创建未安装候选，等待独立检查。")
	case role == "review" && n == 1:
		learnSSE(w, role, n, "read_file", encode(map[string]any{"path": subcommandCandidateB97, "offset": 0, "limit": len(p.body)}), "")
	case role == "review" && n == 2:
		var x contract.ToolResult
		var data struct {
			Path, Content string
			TotalBytes    int64 `json:"total_bytes"`
			Offset, Limit int64
		}
		if json.Unmarshal([]byte(last.Content), &x) != nil || !x.OK || x.Truncated || x.SHA256 != goalMemorySHA(p.body) || x.Bytes != int64(len(p.body)) || json.Unmarshal(x.Data, &data) != nil || data.Path != subcommandCandidateB97 || data.Content != p.body || data.Offset != 0 || data.Limit < data.TotalBytes || data.TotalBytes != int64(len(p.body)) {
			reject("actual independent full candidate read missing")
			return
		}
		learnSSE(w, role, n, "", nil, `{"findings":[]}`)
	default:
		reject("extra author model request")
	}
}

func executeSubcommandAuthorB97(t *testing.T, f subcommandCLIEnvB97, state, cfgFile string, cfg config.Config, prepared formalAuthorPreparedInput, p *subcommandAuthorProviderB97) (app.TaskView, string, app.WorkspaceSkillCandidateSourceReview) {
	t.Helper()
	taskCLI := taskCLI{f.binary, f.workspace, state, cfgFile}
	id := prepared.Created.ID
	num := func(v uint64) string { return strconv.FormatUint(v, 10) }
	binding := prepared.Prepared.WorkflowBinding
	if binding == nil || binding.Attached || binding.MaxModelRequests != 4 {
		t.Fatal("exact original preparation missing")
	}
	path := filepath.Join(f.workspace, filepath.FromSlash(subcommandCandidateB97))
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Lstat(path); !os.IsNotExist(e) {
		t.Fatal("candidate prematurely present")
	}
	anchor := []string{string(id), "--task-revision", num(binding.AuthorizedRevision), "--definition-revision", num(binding.DefinitionRevision), "--plan-digest", prepared.Plan.Digest, "--config-fingerprint", binding.ConfigFingerprint}
	taskCLI.run(t, cli.ExitApproval, append([]string{"task", "run-reviewed-plan"}, anchor...)...)
	w := taskCLI.get(t, id)
	if w.Workflow == nil || w.Workflow.ResumeIndex != 0 || w.Workflow.PendingApproval == nil {
		t.Fatal("exact author patch Ask missing")
	}
	worker, workerOp := w.Workflow.PendingApproval.RunID, w.Workflow.PendingApproval.OperationID
	if _, e := os.Lstat(path); !os.IsNotExist(e) {
		t.Fatal("candidate written before explicit approval")
	}
	taskCLI.approve(t, w, cli.ExitApproval)
	w = taskCLI.get(t, id)
	if w.Workflow == nil || w.Workflow.ResumeIndex != 1 || w.Workflow.PendingApproval == nil {
		t.Fatal("independent fixed Program Ask missing")
	}
	program, programOp := w.Workflow.PendingApproval.RunID, w.Workflow.PendingApproval.OperationID
	body, e := os.ReadFile(path)
	if e != nil || string(body) != p.body {
		t.Fatal("candidate actual bytes missing", e)
	}
	if fi, e := os.Lstat(path); e != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0111 != 0 {
		t.Fatal("candidate must remain nonexec plain file")
	}
	taskCLI.approve(t, w, cli.ExitOK)
	w = taskCLI.get(t, id)
	if w.Workflow == nil || w.Workflow.Phase != "waiting_human" || w.Workflow.Finished || w.Completion != nil || w.Workflow.Verification == nil {
		t.Fatal("independent human gate missing")
	}
	report := w.Workflow.Verification
	if report.WorkerRunID != worker || report.ProgramRunID != program || report.ReviewRunID == worker || report.ReviewRunID == program || report.ReviewRunID == "" || report.Evaluation.Verdict != contract.VerdictPassed || report.Evaluation.AcceptanceDigest != prepared.Created.Definition.AcceptanceDigest {
		t.Fatal("independent distinct three Run evidence missing")
	}
	svc := app.Service{}
	inspect := func(run domain.RunID) app.InspectResult {
		t.Helper()
		v, e := svc.Inspect(t.Context(), f.workspace, state, cfg, run, true)
		if e != nil || v.Projection.ID != run || v.Projection.State != domain.RunCompleted {
			t.Fatal("original independent Run not completed", e)
		}
		return v
	}
	wi, pi, ri := inspect(worker), inspect(program), inspect(report.ReviewRunID)
	for i, v := range []app.InspectResult{wi, pi, ri} {
		names := []string{"apply_patch", "exec_command", "read_file"}
		expected := names[i]
		successes, requests, grants := 0, 0, 0
		for _, ev := range v.Events {
			if ev.Type == domain.EventModelRequestStarted {
				requests++
			}
			if ev.Type == domain.EventApprovalGranted {
				grants++
			}
			if ev.Type != domain.EventOperationSucceeded {
				continue
			}
			var x struct {
				ToolName string `json:"tool_name"`
				Result   contract.ToolResult
			}
			if json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != expected || !x.Result.OK {
				t.Fatal("unexpected independent operation")
			}
			if i == 1 {
				var d learnExecResult
				if ev.OperationID == nil || *ev.OperationID != programOp || json.Unmarshal(x.Result.Data, &d) != nil || !reflect.DeepEqual(d.Argv, []string{"./verify-candidate"}) || d.ExitCode != 0 || d.Stdout != "B_OUTPUT=alpha-b|market-b\nINVALID_EXIT=5\n" || d.OutputCapped {
					t.Fatal("actual independent fixed B and invalid observation missing")
				}
			} else if x.Result.SHA256 != goalMemorySHA(string(body)) || i == 0 && (ev.OperationID == nil || *ev.OperationID != workerOp) {
				t.Fatal("actual patch or independent full read bytes mismatch")
			}
			successes++
		}
		if successes != 1 || requests != []int{2, 0, 2}[i] || grants != []int{1, 1, 0}[i] {
			t.Fatal("extra/missing independent stage execution", i, successes, requests, grants)
		}
	}
	taskCLI.run(t, cli.ExitFailed, "task", "complete", string(id), "--revision", num(w.Revision), "--run", string(report.ReviewRunID))
	taskCLI.run(t, cli.ExitOK, "workflow", "approve", w.Workflow.WorkflowID, "accept", "--seq", num(w.Workflow.Sequence), "--reason", "explicit synthetic candidate review")
	approved := taskCLI.get(t, id)
	if approved.State != task.Active || approved.Completion != nil || !approved.Workflow.Finished {
		t.Fatal("Workflow accept silently finalized Task")
	}
	taskCLI.run(t, cli.ExitFailed, "task", "complete", string(id), "--revision", num(approved.Revision), "--run", string(program))
	taskCLI.run(t, cli.ExitOK, "task", "complete", string(id), "--revision", num(approved.Revision), "--run", string(report.ReviewRunID))
	accepted := taskCLI.get(t, id)
	if accepted.State != task.Completed || accepted.Completion == nil || accepted.Completion.RunID != report.ReviewRunID || !reflect.DeepEqual(ri.Events, inspect(report.ReviewRunID).Events) {
		t.Fatal("separate accepted original candidate missing")
	}
	// Default config only in this test-owned HOME, for the existing public candidate
	// provenance and reviewed install/enable commands (no new native route).
	defaultCfg, e := config.UserConfigPath()
	if e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(cfgFile)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.MkdirAll(filepath.Dir(defaultCfg), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(defaultCfg, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if config.ResolveDefaultPath(f.workspace) != defaultCfg {
		t.Fatal("default fixture configuration not selected")
	}
	var pkg app.WorkspaceSkillCandidateReview
	if json.Unmarshal(f.require(0, false, "skills", "review-candidate", subcommandSkillB97, "--workspace", f.workspace, "--json"), &pkg) != nil || pkg.Name != subcommandSkillB97 || !pkg.ReviewOnly || pkg.PackageFiles != 1 {
		t.Fatal("prior accepted package identity missing")
	}
	var proof app.WorkspaceSkillCandidateSourceReview
	raw = f.require(0, false, "skills", "review-candidate-source", subcommandSkillB97, "--workspace", f.workspace, "--expect-workspace-hash", pkg.WorkspaceHash, "--expect-package-digest", pkg.PackageDigest, "--package-files", strconv.Itoa(pkg.PackageFiles), "--package-bytes", strconv.FormatInt(pkg.PackageBytes, 10), "--state-dir", state, "--source-task-id", string(id), "--source-task-revision", num(accepted.Revision), "--source-criterion-id", formalLearningCriterionID, "--json")
	if json.Unmarshal(raw, &proof) != nil || !proof.ReviewOnly || proof.SkillSHA256 != goalMemorySHA(string(body)) || proof.WorkerRunID != worker || proof.ProgramRunID != program || proof.Source.ReviewRunID != string(report.ReviewRunID) {
		t.Fatal("actual accepted candidate source proof wrong")
	}
	if x, y := p.counts(); x != 2 || y != 2 {
		t.Fatal("extra model during independent author")
	}
	t.Log("independent original Worker patch, fixed Program B+bad input, full Reviewer read, two exact user tool grants and separate Workflow/Task acceptance; actual package source proof")
	return accepted, string(body), proof
}

// Fresh selected manual skill, not prior authority: provider reads only current
// loaded exact SkillContent and asks again for the new direct command.
type subcommandReuseProviderB97 struct {
	t                 *testing.T
	mu                sync.Mutex
	calls             int
	sha, source, mode string
	group             string // optional, used only by the independent nested practice fixture
	loaded            *contract.SkillContent
}

// 旧单级测试不提供group；两级fixture以独立argv token使用已核次级提示。
func subcommandPracticeArgvB97(group, mode, input string) []string {
	if group == "" {
		return []string{"./fixture-cli", mode, input}
	}
	return []string{"./fixture-cli", group, mode, input}
}

func (p *subcommandReuseProviderB97) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	reject := func(reason string) { p.t.Error(reason); w.WriteHeader(400) }
	var q struct {
		Model    string
		Messages []ports.Message
		Tools    []struct{ Function struct{ Name string } }
	}
	if !b90MCPLocal(r) || r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&q) != nil || q.Model != "signal-model" || len(q.Messages) == 0 {
		reject("wrong fresh reuse provider request")
		return
	}
	p.calls++
	n := p.calls
	last := q.Messages[len(q.Messages)-1]
	switch n {
	case 1:
		if last.Role != "user" || !strings.Contains(last.Content, "$"+subcommandSkillB97) || strings.Contains(last.Content, "canonicalize-") {
			reject("not explicit selected new current user goal")
			return
		}
		learnSSE(w, "subcommand-reuse", n, "skill", encode(map[string]string{"name": subcommandSkillB97}), "")
	case 2:
		var result contract.ToolResult
		var contents []contract.SkillContent
		matches := 0
		for _, m := range q.Messages {
			if m.Role == "user" && strings.HasPrefix(m.Content, "以下技能说明来自此前已成功写入 Journal 的外部内容快照。") {
				_, b, ok := strings.Cut(m.Content, "\n")
				if !ok || json.Unmarshal([]byte(b), &contents) != nil {
					reject("current loaded content unavailable")
					return
				}
				matches++
			}
		}
		if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || matches != 1 || len(contents) != 1 || contents[0].Name != subcommandSkillB97 || contents[0].Scope != "workspace" || contents[0].SHA256 != p.sha || contents[0].SourceDigest != p.source {
			reject("loaded current manual package is not exact accepted bytes")
			return
		}
		mode, group := "", ""
		for _, line := range strings.Split(contents[0].Instructions, "\n") {
			if p.group != "" && strings.HasPrefix(line, "GROUP=") {
				if group != "" {
					reject("ambiguous candidate group")
					return
				}
				group = strings.TrimPrefix(line, "GROUP=")
			}
			if strings.HasPrefix(line, "COMMAND=") {
				if mode != "" {
					reject("ambiguous candidate command")
					return
				}
				mode = strings.TrimPrefix(line, "COMMAND=")
			}
		}
		if mode == "" || mode != p.mode || group != p.group {
			reject("current selected actual command not from reviewed candidate")
			return
		}
		p.loaded = &contents[0]
		learnSSE(w, "subcommand-reuse", n, "exec_command", encode(contract.ExecArguments{Argv: subcommandPracticeArgvB97(group, mode, "reuse-c.txt"), CWD: ".", TimeoutMS: 5000, MaxOutputBytes: 4096}), "")
	case 3:
		var result contract.ToolResult
		var d learnExecResult
		if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Truncated || json.Unmarshal(result.Data, &d) != nil || d.OutputCapped || d.ExitCode != 0 || d.Stdout != "birch-c\noak-c\nwillow-c\n" || !reflect.DeepEqual(d.Argv, subcommandPracticeArgvB97(p.group, p.mode, "reuse-c.txt")) {
			reject("actual fresh C result absent")
			return
		}
		learnSSE(w, "subcommand-reuse", n, "", nil, "已观察明确选择的本机新样本结果。")
	default:
		reject("extra fresh reuse model request")
	}
}

func proveSubcommandAdoptAndReuseB97(t *testing.T, f subcommandCLIEnvB97, accepted app.TaskView, proof app.WorkspaceSkillCandidateSourceReview, body, mode string, group ...string) {
	t.Helper()
	selectedGroup := ""
	if len(group) > 1 || len(group) == 1 && group[0] == "" {
		t.Fatal("invalid isolated group fixture")
	}
	if len(group) == 1 {
		selectedGroup = group[0]
	}
	source := filepath.Dir(filepath.Join(f.workspace, filepath.FromSlash(subcommandCandidateB97)))
	target := filepath.Join(f.workspace, ".agent", "skills", subcommandSkillB97, "SKILL.md")
	if _, e := os.Lstat(target); !os.IsNotExist(e) {
		t.Fatal("author acceptance silently installed candidate")
	}
	type receipt struct {
		Name          string
		PackageDigest string `json:"package_digest"`
		PackageFiles  int    `json:"package_files"`
		PackageBytes  int64  `json:"package_bytes"`
		Disabled      *bool
		Success       *bool
	}
	check := func(raw []byte, disabled *bool) receipt {
		t.Helper()
		var r receipt
		if json.Unmarshal(raw, &r) != nil || r.Name != subcommandSkillB97 || r.PackageDigest != proof.PackageDigest || r.PackageFiles != proof.PackageFiles || r.PackageBytes != proof.PackageBytes || disabled != nil && (r.Disabled == nil || *r.Disabled != *disabled) {
			t.Fatal("exact reviewed package receipt mismatch")
		}
		return r
	}
	check(f.require(0, false, "skills", "review-source", source, "--json"), nil)
	if proof.Source.TaskID != accepted.ID || proof.Source.TaskRevision != accepted.Revision {
		t.Fatal("wrong original accepted source")
	}
	no := false
	yes := true
	f.require(cli.ExitFailed, false, "skills", "install-reviewed", source, "--expect-package-digest", "sha256:"+strings.Repeat("f", 64), "--workspace", f.workspace, "--json")
	if _, e := os.Lstat(target); !os.IsNotExist(e) {
		t.Fatal("wrong original package published")
	}
	r := check(f.require(0, false, "skills", "install-reviewed", source, "--expect-package-digest", proof.PackageDigest, "--workspace", f.workspace, "--json"), &yes)
	if r.Success == nil || !*r.Success {
		t.Fatal("disabled installation unconfirmed")
	}
	check(f.require(0, false, "skills", "status-reviewed", subcommandSkillB97, "--workspace", f.workspace, "--json"), &yes)
	f.require(cli.ExitFailed, false, "skills", "enable-reviewed", subcommandSkillB97, "--expect-package-digest", "sha256:"+strings.Repeat("f", 64), "--workspace", f.workspace, "--json")
	check(f.require(0, false, "skills", "status-reviewed", subcommandSkillB97, "--workspace", f.workspace, "--json"), &yes)
	r = check(f.require(0, false, "skills", "enable-reviewed", subcommandSkillB97, "--expect-package-digest", proof.PackageDigest, "--workspace", f.workspace, "--json"), &no)
	if r.Success == nil || !*r.Success {
		t.Fatal("explicit enable unconfirmed")
	}
	check(f.require(0, false, "skills", "status-reviewed", subcommandSkillB97, "--workspace", f.workspace, "--json"), &no)
	if raw, e := os.ReadFile(target); e != nil || string(raw) != body || goalMemorySHA(string(raw)) != proof.SkillSHA256 {
		t.Fatal("installed actual package differs from accepted source")
	}
	p := &subcommandReuseProviderB97{t: t, sha: proof.SkillSHA256, mode: mode, group: selectedGroup}
	provider := httptest.NewServer(http.HandlerFunc(p.serve))
	defer provider.Close()
	cfgFile := filepath.Join(f.home, "reuse.yaml")
	if e := os.WriteFile(cfgFile, []byte(baseSignalConfig(provider.URL)+"\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\n"), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cfgFile, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	svc := app.Service{}
	catalog, e := svc.SkillsWithConfig(f.workspace, *cfg.Skills)
	if e != nil {
		t.Fatal(e)
	}
	entries := catalog.Entries()
	if len(entries) != 1 || entries[0].Name != subcommandSkillB97 || !contract.ValidEvidenceDigest(entries[0].SourceDigest) {
		t.Fatal("current exact manual package not uniquely catalogued")
	}
	p.mu.Lock()
	p.source = entries[0].SourceDigest
	p.mu.Unlock()
	state := subcommandPhysicalB97(t)
	action := func(a string, rest ...string) []string {
		return append([]string{a, "--workspace", f.workspace, "--state-dir", state, "--config", cfgFile, "--json"}, rest...)
	}
	f.require(cli.ExitApproval, true, action("run", "$"+subcommandSkillB97+" Explicitly select this reviewed current manual skill for fresh local sample C; keep normal approval.")...)
	runs, e := svc.ListRuns(t.Context(), f.workspace, state, cfg)
	if e != nil || len(runs) != 1 {
		t.Fatal("fresh independent scope missing", e)
	}
	id := runs[0].ID
	cold := func() app.InspectResult {
		t.Helper()
		v, e := svc.Inspect(t.Context(), f.workspace, state, cfg, id, true)
		if e != nil || v.Projection.ID != id {
			t.Fatal("fresh exact Run", e)
		}
		return v
	}
	before := cold()
	ask := before.Projection.PendingApproval
	if ask == nil || !contract.ValidEvidenceDigest(ask.Fingerprint) {
		t.Fatal("fresh exact business Ask missing")
	}
	wrong := "sha256:" + strings.Repeat("f", 64)
	if wrong == ask.Fingerprint {
		wrong = "sha256:" + strings.Repeat("e", 64)
	}
	f.require(cli.ExitFailed, true, action("resume", string(id), "--approve", wrong)...)
	if !reflect.DeepEqual(before.Events, cold().Events) {
		t.Fatal("wrong fresh permission changed Run")
	}
	f.require(0, true, action("resume", string(id), "--approve", ask.Fingerprint)...)
	v := cold()
	if v.Projection.State != domain.RunCompleted {
		t.Fatal("fresh selected use not completed")
	}
	p.mu.Lock()
	calls, loaded := p.calls, p.loaded
	p.mu.Unlock()
	if calls != 3 || loaded == nil {
		t.Fatal("fresh actual selected package/request count missing")
	}
	skills, execs, grants := 0, 0, 0
	for _, ev := range v.Events {
		if ev.Type == domain.EventApprovalGranted {
			grants++
		}
		if ev.Type != domain.EventOperationSucceeded {
			continue
		}
		var q struct {
			ToolName string `json:"tool_name"`
			Result   contract.ToolResult
		}
		if json.Unmarshal(ev.Payload, &q) != nil || !q.Result.OK {
			t.Fatal("fresh actual operation invalid")
		}
		switch q.ToolName {
		case "skill":
			var c contract.SkillContent
			if json.Unmarshal(q.Result.Data, &c) != nil || !reflect.DeepEqual(c, *loaded) {
				t.Fatal("actual current selected skill snapshot missing")
			}
			skills++
		case "exec_command":
			var d learnExecResult
			if ev.OperationID == nil || *ev.OperationID != ask.OperationID || json.Unmarshal(q.Result.Data, &d) != nil || d.ExitCode != 0 || d.Stdout != "birch-c\noak-c\nwillow-c\n" || !reflect.DeepEqual(d.Argv, subcommandPracticeArgvB97(selectedGroup, mode, "reuse-c.txt")) {
				t.Fatal("fresh independent approved command proof invalid")
			}
			execs++
		default:
			t.Fatal("unexpected fresh effect")
		}
	}
	if skills != 1 || execs != 1 || grants != 1 {
		t.Fatal("fresh approved execution counts", skills, execs, grants)
	}
}
