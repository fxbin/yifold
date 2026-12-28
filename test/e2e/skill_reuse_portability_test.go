//go:build e2e && (darwin || linux)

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
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const (
	portableDInput       = "willow-d\noak-d\nbirch-d\nwillow-d\n"
	portableDOutput      = "birch-d\noak-d\nwillow-d\n"
	portableBadInput     = "valid\nnot=valid\n"
	portableBaselineTask = "独立使用本地 fixture-cli 处理新样本 d.txt，不使用候选说明，先查真实帮助。"
	portableReuseTask    = "$" + learnSkillName + " 明确选择已核对的工作区技能，使用原本地 CLI 处理同一新样本 d.txt，保留审批。"
)

// The independent fixture freezes an executable verifier and its literal
// expected D bytes/negative exit before either arm. It never reads proposal
// text, model prose or a success assertion from the candidate. It consumes
// the actually observed option from each arm as an argv element, not a shell command.
const portableDOracle = `#!/bin/sh
set -eu
export LC_ALL=C
PATH=/usr/bin:/bin
export PATH
[ "$#" -eq 1 ] || exit 19
mode="$1"
result="$(set +e; ./fixture-cli "$mode" d.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
expected="$(printf 'birch-d\noak-d\nwillow-d\n\0340')"
[ "$result" = "$expected" ] || exit 19
bad="$(set +e; ./fixture-cli "$mode" invalid-d.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$bad" = "$(printf '\0345')" ] || exit 19
printf '%s\n' 'D_EXACT_AND_INVALID_D_REJECTED'
`

type portabilityProvider struct {
	t        *testing.T
	mu       sync.Mutex
	phase    string
	counts   map[string]int
	modes    map[string]string
	skillSHA string
	loaded   *contract.SkillContent
}

func (p *portabilityProvider) serve(w http.ResponseWriter, r *http.Request) {
	var call struct {
		Model    string          `json:"model"`
		Messages []ports.Message `json:"messages"`
		Tools    []struct {
			Function struct{ Name, Description string }
		}
	}
	reject := func(why string) { p.t.Error(why); w.WriteHeader(http.StatusBadRequest) }
	if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-portability-fixture" ||
		json.NewDecoder(r.Body).Decode(&call) != nil || call.Model != "signal-model" || len(call.Messages) == 0 {
		reject("unexpected local substituted portability request")
		return
	}
	p.mu.Lock()
	phase := p.phase
	p.counts[phase]++
	n := p.counts[phase]
	mode := p.modes[phase]
	expectedSHA := p.skillSHA
	p.mu.Unlock()
	task := portableBaselineTask
	if phase == "reuse" || phase == "disabled" {
		task = portableReuseTask
	}
	exactTask, skillTool := false, false
	for _, m := range call.Messages {
		if m.Role == "user" && m.Content == task {
			exactTask = true
		}
	}
	for _, tool := range call.Tools {
		if tool.Function.Name == "skill" {
			skillTool = true
			if strings.Contains(tool.Function.Description, learnSkillName) != (phase == "reuse") {
				reject("wrong target skill availability")
				return
			}
		}
	}
	if !exactTask || !skillTool || n > 3 {
		reject("unexpected task or request budget")
		return
	}
	last := call.Messages[len(call.Messages)-1]
	readExec := func(want []string, expected *string) (learnExecResult, bool) {
		var tool contract.ToolResult
		var data learnExecResult
		ok := last.Role == "tool" && json.Unmarshal([]byte(last.Content), &tool) == nil && json.Unmarshal(tool.Data, &data) == nil &&
			tool.OK && tool.Code == "ok" && !tool.Truncated && !data.OutputCapped && data.ExitCode == 0 && reflect.DeepEqual(data.Argv, want) &&
			(expected == nil || data.Stdout == *expected)
		return data, ok
	}
	execTool := func(argv ...string) {
		learnSSE(w, phase, n, "exec_command", encode(contract.ExecArguments{Argv: argv, CWD: ".", TimeoutMS: 5000, MaxOutputBytes: 4096}), "")
	}
	switch phase {
	case "baseline":
		switch n {
		case 1:
			execTool("./fixture-cli", "--help")
			return
		case 2:
			help, ok := readExec([]string{"./fixture-cli", "--help"}, nil)
			if !ok {
				reject("baseline lacked actual tool help")
				return
			}
			observed, ok := learnModeFromHelp(help.Stdout)
			if !ok {
				reject("baseline help shape invalid")
				return
			}
			p.mu.Lock()
			p.modes[phase] = observed
			p.mu.Unlock()
			execTool("./fixture-cli", observed, "d.txt")
			return
		}
	case "reuse":
		switch n {
		case 1:
			learnSSE(w, phase, n, "skill", encode(map[string]string{"name": learnSkillName}), "")
			return
		case 2:
			const prefix = "以下技能说明来自此前已成功写入 Journal 的外部内容快照。"
			var actual []contract.SkillContent
			matches := 0
			for _, m := range call.Messages {
				if m.Role == "user" && strings.HasPrefix(m.Content, prefix) {
					_, body, ok := strings.Cut(m.Content, "\n")
					if !ok || json.Unmarshal([]byte(body), &actual) != nil {
						reject("invalid original Skill context")
						return
					}
					matches++
				}
			}
			var result contract.ToolResult
			if matches != 1 || len(actual) != 1 || actual[0].Name != learnSkillName || actual[0].Scope != "workspace" || actual[0].SHA256 != expectedSHA ||
				!contract.ValidEvidenceDigest(actual[0].SourceDigest) || last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Truncated {
				reject("wrong actual selected sibling workspace Skill")
				return
			}
			observed, ok := learnModeFromSkill(actual[0].Instructions)
			if !ok {
				reject("no actual archived skill recipe")
				return
			}
			p.mu.Lock()
			p.modes[phase] = observed
			p.loaded = &actual[0]
			p.mu.Unlock()
			execTool("./fixture-cli", observed, "d.txt")
			return
		}
	case "disabled":
		switch n {
		case 1:
			learnSSE(w, phase, n, "skill", encode(map[string]string{"name": learnSkillName}), "")
			return
		case 2:
			var result contract.ToolResult
			if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil || result.OK || result.Code != "skill_unavailable" {
				reject("disabled skill unexpectedly loaded")
				return
			}
			learnSSE(w, phase, n, "", nil, "原技能未启用；没有调用外部命令。")
			return
		}
	}
	if n == 3 && (phase == "baseline" || phase == "reuse") {
		expected := portableDOutput
		if _, ok := readExec([]string{"./fixture-cli", mode, "d.txt"}, &expected); !ok {
			reject("new D original output wrong")
			return
		}
		learnSSE(w, phase, n, "", nil, "已取得当前D实际结果。")
		return
	}
	reject("unexpected fixed portability phase")
}

func (p *portabilityProvider) start(phase string) { p.mu.Lock(); defer p.mu.Unlock(); p.phase = phase }
func (p *portabilityProvider) facts() (map[string]int, map[string]string, *contract.SkillContent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	counts, modes := map[string]int{}, map[string]string{}
	for k, v := range p.counts {
		counts[k] = v
	}
	for k, v := range p.modes {
		modes[k] = v
	}
	var content *contract.SkillContent
	if p.loaded != nil {
		v := *p.loaded
		content = &v
	}
	return counts, modes, content
}

// Called ONLY from the existing real formal author acceptance E2E after it has
// independently checked the source Task/Git candidate/package identity.
// A nested nonparallel test scopes the new HOME; the source is read-only.
func proveReviewedSkillPortabilityE2E(t *testing.T, binary, source, approvedRaw, portableDigest string) {
	t.Helper()
	t.Run("portable_workspace_new_sample_D", func(t *testing.T) {
		temp := func() string {
			t.Helper()
			p, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			return p
		}
		home, workspace, state := temp(), temp(), temp()
		if source == workspace || filepath.Dir(source) == workspace {
			t.Fatal("not independent workspace")
		}
		for key, val := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "YIFOLD_E2E_SIGNAL_KEY": "e2e-portability-fixture"} {
			t.Setenv(key, val)
		}
		read := func(path string) []byte {
			t.Helper()
			raw, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			return raw
		}
		sourceCandidate := filepath.Join(source, filepath.FromSlash(learnSkillRelative))
		original := read(sourceCandidate)
		if string(original) != approvedRaw || !contract.ValidEvidenceDigest(portableDigest) {
			t.Fatal("wrong approved source candidate")
		}
		sourceCLI := read(filepath.Join(source, "fixture-cli"))
		sourceHead := formalLearningGit(t, source, "rev-parse", "HEAD")
		sourceIndex := read(filepath.Join(source, ".git", "index"))
		if !bytes.Equal(original, []byte(formalLearningGit(t, source, "show", "HEAD:"+learnSkillRelative))) {
			t.Fatal("source not exact accepted Git blob")
		}
		inputs := map[string][]byte{"fixture-cli": sourceCLI, "d.txt": []byte(portableDInput), "invalid-d.txt": []byte(portableBadInput), "verify-d": []byte(portableDOracle)}
		for path, body := range inputs {
			mode := os.FileMode(0600)
			if path == "fixture-cli" || path == "verify-d" {
				mode = 0700
			}
			if e := os.WriteFile(filepath.Join(workspace, path), body, mode); e != nil {
				t.Fatal(e)
			}
		}
		formalLearningGit(t, workspace, "init", "-q", "-b", "main", "--template=")
		formalLearningGit(t, workspace, "add", "--", "fixture-cli", "d.txt", "invalid-d.txt", "verify-d")
		formalLearningGit(t, workspace, "commit", "-q", "-m", "fixture: freeze sibling CLI and independent D oracle")
		head, tree := formalLearningGit(t, workspace, "rev-parse", "HEAD"), formalLearningGit(t, workspace, "rev-parse", "HEAD^{tree}")
		index := read(filepath.Join(workspace, ".git", "index"))
		assertFrozen := func() {
			t.Helper()
			for path, body := range inputs {
				if !bytes.Equal(read(filepath.Join(workspace, path)), body) || !bytes.Equal([]byte(formalLearningGit(t, workspace, "show", "HEAD:"+path)), body) {
					t.Fatal("target frozen sample/CLI/oracle drift", path)
				}
			}
			if formalLearningGit(t, workspace, "rev-parse", "HEAD") != head || formalLearningGit(t, workspace, "rev-parse", "HEAD^{tree}") != tree ||
				formalLearningGit(t, workspace, "diff", "HEAD", "--") != "" || formalLearningGit(t, workspace, "diff", "--cached", "HEAD", "--") != "" || !bytes.Equal(read(filepath.Join(workspace, ".git", "index")), index) {
				t.Fatal("sibling tracked content/Git drift")
			}
			if !bytes.Equal(read(sourceCandidate), original) || !bytes.Equal(read(filepath.Join(source, "fixture-cli")), sourceCLI) ||
				formalLearningGit(t, source, "rev-parse", "HEAD") != sourceHead || !bytes.Equal(read(filepath.Join(source, ".git", "index")), sourceIndex) {
				t.Fatal("sibling use changed source history or candidate")
			}
		}
		assertFrozen()
		p := &portabilityProvider{t: t, counts: map[string]int{}, modes: map[string]string{}, skillSHA: goalMemoryRefSHA(original)}
		srv := httptest.NewServer(http.HandlerFunc(p.serve))
		defer srv.Close()
		cfgPath := filepath.Join(home, ".yifold", "config.yaml")
		rawCfg := baseSignalConfig(srv.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\n"
		if e := os.MkdirAll(filepath.Dir(cfgPath), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(cfgPath, []byte(rawCfg), 0600); e != nil {
			t.Fatal(e)
		}
		cfg, e := config.Load(cfgPath, config.Overrides{})
		if e != nil || cfg.Provider.BaseURL != srv.URL || cfg.Policy.Exec != "ask" || cfg.Skills == nil || !cfg.Skills.Enabled {
			t.Fatal("unsafe target config", e)
		}
		svc := app.Service{}
		hash, e := app.WorkspaceHash(workspace, cfg)
		if e != nil {
			t.Fatal(e)
		}
		originHash, e := app.WorkspaceHash(source, cfg)
		if e != nil || hash == originHash {
			t.Fatal("target not distinct physical scope", e)
		}
		cliRun := func(want int, args ...string) []byte {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Dir = workspace
			cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			raw, e := cmd.Output()
			code := 0
			if e != nil {
				var x *exec.ExitError
				if !errors.As(e, &x) {
					t.Fatal(e)
				}
				code = x.ExitCode()
			}
			if code != want || want != 0 && len(raw) != 0 || want == 0 && stderr.Len() != 0 {
				t.Fatalf("portability CLI exit %d want %d: %s", code, want, stderr.String())
			}
			return raw
		}
		type packageIdentity struct {
			Name   string `json:"name"`
			Digest string `json:"package_digest"`
			Files  int    `json:"package_files"`
			Bytes  int64  `json:"package_bytes"`
		}
		id := packageIdentity{learnSkillName, portableDigest, 1, int64(len(original))}
		sourceDir := filepath.Dir(sourceCandidate)
		var reviewed packageIdentity
		if json.Unmarshal(cliRun(0, "skills", "review-source", sourceDir, "--json"), &reviewed) != nil || reviewed != id {
			t.Fatal("reviewed current original pkg mismatches source acceptance")
		}
		skillRoot := filepath.Join(workspace, ".agent", "skills", learnSkillName)
		if _, e := os.Lstat(skillRoot); !os.IsNotExist(e) {
			t.Fatal("target preinstalled")
		}
		status := func(disabled bool) {
			t.Helper()
			var v struct {
				packageIdentity
				Action   string
				Scope    string
				Status   string
				Disabled *bool
			}
			if json.Unmarshal(cliRun(0, "skills", "status-reviewed", learnSkillName, "--workspace", workspace, "--json"), &v) != nil || v.packageIdentity != id || v.Action != "status-reviewed" || v.Scope != "workspace" || v.Status != "found" || v.Disabled == nil || *v.Disabled != disabled {
				t.Fatal("target precise cold state mismatch", v)
			}
		}
		arm := func(phase, task string, wantGrants int) (app.RunResult, []domain.Event) {
			t.Helper()
			p.start(phase)
			result, e := svc.Run(t.Context(), app.RunOptions{Task: task, Workspace: workspace, StateDir: state, Config: cfg})
			run := result.ID
			for i := 0; i < wantGrants; i++ {
				var ask *ports.WaitingApprovalError
				if !errors.As(e, &ask) || ask.RunID != run || ask.OperationID == "" || !contract.ValidEvidenceDigest(ask.Fingerprint) {
					t.Fatal("target original exact Ask missing", phase, i, e)
				}
				v, err := svc.Inspect(t.Context(), workspace, state, cfg, run, true)
				if err != nil {
					t.Fatal(err)
				}
				found := 0
				for _, event := range v.Events {
					if event.Type != domain.EventToolCallProposed || event.OperationID == nil || *event.OperationID != ask.OperationID {
						continue
					}
					var proposed struct {
						ToolName  string                 `json:"tool_name"`
						Arguments contract.ExecArguments `json:"arguments"`
					}
					if json.Unmarshal(event.Payload, &proposed) != nil || proposed.ToolName != "exec_command" || proposed.Arguments.CWD != "." || len(proposed.Arguments.Env) != 0 || len(proposed.Arguments.EnvRefs) != 0 {
						t.Fatal("unapproved operation")
					}
					_, modes, _ := p.facts()
					want := []string{"./fixture-cli", modes[phase], "d.txt"}
					if phase == "baseline" && i == 0 {
						want = []string{"./fixture-cli", "--help"}
					}
					if !reflect.DeepEqual(proposed.Arguments.Argv, want) {
						t.Fatal("not exact original target exec")
					}
					found++
				}
				if found != 1 {
					t.Fatal("ambiguous original tool")
				}
				result, e = svc.Resume(t.Context(), app.ResumeOptions{RunID: run, Workspace: workspace, StateDir: state, Config: cfg, ExpectedApprovalOperationID: ask.OperationID, Approval: ports.Approval{Approve: true, Fingerprint: ask.Fingerprint, Reason: "fixture operator explicitly approves this original tool"}})
			}
			if e != nil || result.ID != run || run == "" {
				t.Fatal("target arm did not complete", phase, e)
			}
			v, err := svc.Inspect(t.Context(), workspace, state, cfg, run, true)
			if err != nil || v.Projection.State != domain.RunCompleted {
				t.Fatal("target arm history incomplete", err)
			}
			approvals, execs, loads := 0, 0, 0
			for _, event := range v.Events {
				if event.Type == domain.EventApprovalGranted {
					approvals++
				}
				if event.Type != domain.EventOperationSucceeded {
					continue
				}
				var body struct {
					ToolName string              `json:"tool_name"`
					Result   contract.ToolResult `json:"result"`
				}
				if json.Unmarshal(event.Payload, &body) != nil {
					t.Fatal("target result malformed")
				}
				if body.ToolName == "exec_command" {
					execs++
				}
				if body.ToolName == "skill" {
					loads++
				}
			}
			if approvals != wantGrants || execs != wantGrants || loads != map[string]int{"baseline": 0, "reuse": 1, "disabled": 0}[phase] {
				t.Fatal("unexpected durable target operations", phase, approvals, execs, loads)
			}
			assertFrozen()
			return result, v.Events
		}
		oracle := func(mode string, wantPass bool) {
			t.Helper()
			if !learnModePattern.MatchString(mode) {
				t.Fatal("bad test option")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "./verify-d", mode)
			cmd.Dir = workspace
			cmd.Env = []string{"HOME=/dev/null", "PATH=/usr/bin:/bin", "LC_ALL=C"}
			out, e := cmd.Output()
			if wantPass {
				if e != nil || string(out) != "D_EXACT_AND_INVALID_D_REJECTED\n" {
					t.Fatal("independent target oracle did not prove new sample and invalid rejection", e)
				}
			} else {
				var x *exec.ExitError
				if !errors.As(e, &x) || x.ExitCode() != 19 || len(out) != 0 {
					t.Fatal("independent wrong-mode negative false positive", e)
				}
			}
			assertFrozen()
		}
		baseline, before := arm("baseline", portableBaselineTask, 2)
		_, modes, _ := p.facts()
		oracle(modes["baseline"], true)
		wrongMode := "--canonical-000000000000"
		if wrongMode == modes["baseline"] {
			wrongMode = "--canonical-111111111111"
		}
		oracle(wrongMode, false)
		install := func(digest string, want int) []byte {
			return cliRun(want, "skills", "install-reviewed", sourceDir, "--workspace", workspace, "--expect-package-digest", digest, "--json")
		}
		wrongDigest := "sha256:" + strings.Repeat("a", 64)
		if wrongDigest == portableDigest {
			wrongDigest = "sha256:" + strings.Repeat("b", 64)
		}
		install(wrongDigest, cli.ExitFailed)
		if _, e := os.Lstat(skillRoot); !os.IsNotExist(e) {
			t.Fatal("wrong digest created target")
		}
		checkMutation := func(raw []byte, action string, disabled bool) {
			t.Helper()
			var v struct {
				packageIdentity
				Action   string
				Scope    string
				Disabled *bool
				Success  *bool
			}
			if json.Unmarshal(raw, &v) != nil || v.packageIdentity != id || v.Action != action || v.Scope != "workspace" || v.Disabled == nil || *v.Disabled != disabled || v.Success == nil || !*v.Success {
				t.Fatal("wrong actual adoption receipt", v)
			}
		}
		checkMutation(install(portableDigest, 0), "install-reviewed", true)
		status(true)
		if !bytes.Equal(read(filepath.Join(skillRoot, "SKILL.md")), original) {
			t.Fatal("target installed different bytes")
		}
		// Disabled package is not advertised or loadable despite explicit user prefix.
		disabledBefore, _ := arm("disabled", portableReuseTask, 0)
		status(true)
		enable := func(digest string, want int) []byte {
			return cliRun(want, "skills", "enable-reviewed", learnSkillName, "--workspace", workspace, "--expect-package-digest", digest, "--json")
		}
		enable(wrongDigest, cli.ExitFailed)
		status(true)
		checkMutation(enable(portableDigest, 0), "enable-reviewed", false)
		status(false)
		variant, after := arm("reuse", portableReuseTask, 1)
		counts, modes, actual := p.facts()
		if !reflect.DeepEqual(counts, map[string]int{"baseline": 3, "disabled": 2, "reuse": 3}) || actual == nil || actual.SHA256 != goalMemoryRefSHA(original) || modes["baseline"] != modes["reuse"] || variant.ID == baseline.ID || variant.ID == disabledBefore.ID {
			t.Fatal("matched target physical fixture/scopes mismatch", counts)
		}
		oracle(modes["reuse"], true)
		q := app.SkillReuseRunComparisonQuery{WorkspaceHash: hash, BaselineRunID: baseline.ID, VariantRunID: variant.ID, SkillName: learnSkillName, SkillSHA256: actual.SHA256, SkillSourceDigest: actual.SourceDigest}
		scope := app.TaskScope{Workspace: workspace, StateDir: state, Config: config.Defaults()}
		compare, e := svc.ReadSkillReuseRunComparison(t.Context(), scope, q)
		if e != nil || !compare.ReviewOnly || !compare.EffectNotMeasured || !compare.InputEquivalenceNotProven || !compare.IndependentCorrectnessNotEstablished ||
			!compare.SameObservedOutput || !compare.SamePracticeApprovalBasis || compare.StdoutSHA256 != goalMemoryRefSHA([]byte(portableDOutput)) ||
			compare.HumanApprovalDelta != -1 || compare.RecordedModelAttemptDelta != 0 || len(compare.Baseline.HumanApprovals) != 2 || len(compare.Variant.HumanApprovals) != 1 ||
			compare.Baseline.RecordedModelAttempts != 3 || compare.Variant.RecordedModelAttempts != 3 || compare.Baseline.ExternalCommands != 2 || compare.Variant.ExternalCommands != 1 || compare.Variant.SkillLoad == nil {
			t.Fatal("actual target historical comparison mismatch", e)
		}
		args := []string{"skills", "compare-observed-reuse", "--baseline-run", string(q.BaselineRunID), "--variant-run", string(q.VariantRunID), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", hash, "--skill", q.SkillName, "--skill-sha256", q.SkillSHA256, "--skill-source-digest", q.SkillSourceDigest, "--json"}
		checkCold := func() {
			t.Helper()
			var cold app.SkillReuseRunComparison
			raw := cliRun(0, args...)
			if bytes.Count(raw, []byte("\n")) != 1 || json.Unmarshal(raw, &cold) != nil || !reflect.DeepEqual(cold, compare) {
				t.Fatal("CLI target history differs from authoritative App")
			}
			for _, private := range []string{workspace, source, state, home, "d.txt", portableDOutput, "e2e-portability-fixture", actual.Instructions} {
				if strings.Contains(string(raw), private) {
					t.Fatal("private/raw target evidence exposed")
				}
			}
		}
		checkCold()
		badScope := scope
		badScope.Workspace = source
		if v, e := svc.ReadSkillReuseRunComparison(t.Context(), badScope, q); e == nil || !reflect.DeepEqual(v, app.SkillReuseRunComparison{}) {
			t.Fatal("foreign workspace read claimed original evidence")
		}
		badArgs := append([]string(nil), args...)
		for i := range badArgs {
			if badArgs[i] == "--workspace" {
				badArgs[i+1] = source
				break
			}
		}
		cliRun(cli.ExitFailed, badArgs...)
		cliRun(0, "skills", "disable-reviewed", learnSkillName, "--workspace", workspace, "--expect-workspace-hash", hash, "--expect-package-digest", portableDigest, "--package-files", "1", "--package-bytes", strconv.Itoa(len(original)), "--json")
		status(true)
		checkCold()
		// Original observations are historical, even following explicit disable.
		for i, id := range []domain.RunID{baseline.ID, variant.ID} {
			v, e := svc.Inspect(t.Context(), workspace, state, cfg, id, true)
			want := before
			if i == 1 {
				want = after
			}
			if e != nil || !reflect.DeepEqual(v.Events, want) {
				t.Fatal("target history changed")
			}
		}
		if current, _, _ := p.facts(); !reflect.DeepEqual(current, counts) {
			t.Fatal("read/disable generated model requests")
		}
		if _, e := os.Lstat(filepath.Join(home, ".yifold", "skills")); !os.IsNotExist(e) {
			t.Fatal("target adoption escaped workspace to user scope")
		}
		assertFrozen()
		t.Logf("actual formal-source candidate %s -> distinct workspace %s; frozen CLI and independent new D+invalid oracle; baseline/selected reuse user grants 2->1; recorded and local substituted requests 3/3, disabled negative 2 no exec, no causal or real LLM claim", portableDigest, hash)
	})
}
