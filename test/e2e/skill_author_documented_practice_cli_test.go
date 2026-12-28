//go:build e2e && (darwin || linux)

package e2e_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// 独立编译的 B97 本机程序；替身第一步先查真实帮助，不制造失败。
type documentedPracticeProviderB98 struct {
	t      *testing.T
	mu     sync.Mutex
	calls  int
	mode   string
	hidden bool
}

func (p *documentedPracticeProviderB98) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	bad := func(s string) { p.t.Error(s); w.WriteHeader(400) }
	var q struct {
		Model    string
		Messages []ports.Message
	}
	if !b90MCPLocal(r) || r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&q) != nil || q.Model != "signal-model" || len(q.Messages) == 0 {
		bad("wrong local request")
		return
	}
	p.calls++
	n := p.calls
	propose := func(args ...string) {
		learnSSE(w, "documented-practice", n, "exec_command", encode(contract.ExecArguments{Argv: args, CWD: ".", TimeoutMS: 5000, MaxOutputBytes: 4096}), "")
	}
	if n == 1 {
		propose("./fixture-cli", "--help")
		return
	}
	last := q.Messages[len(q.Messages)-1]
	var result contract.ToolResult
	var data learnExecResult
	if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil || json.Unmarshal(result.Data, &data) != nil || !result.OK || data.ExitCode != 0 || result.Truncated || data.OutputCapped {
		bad("actual successful tool result missing")
		return
	}
	switch n {
	case 2:
		lines := strings.Split(strings.TrimSpace(data.Stdout), "\n")
		if !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", "--help"}) || len(lines) != 3 || lines[1] != "Commands:" || !strings.HasPrefix(lines[2], "  canonicalize-") {
			bad("actual root help missing")
			return
		}
		fields := strings.Fields(lines[2])
		if len(fields) != 4 || len(fields[0]) != len("canonicalize-")+12 {
			bad("documented name missing")
			return
		}
		p.mode = fields[0]
		if p.hidden {
			p.mode = subcommandHiddenB97
		}
		propose("./fixture-cli", p.mode, subcommandProbeB97)
	case 3:
		if !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", p.mode, subcommandProbeB97}) || data.Stdout != subcommandOutputB97 {
			bad("actual first practice failed")
			return
		}
		learnSSE(w, "documented-practice", n, "", nil, "Actual local help and first practice observed; independent verification is still required.")
	default:
		bad("extra source model request")
	}
}
func runDocumentedPracticeB98(t *testing.T, f subcommandCLIEnvB97, state, file string, p *documentedPracticeProviderB98, cfg config.Config) formalExplorationEvidence {
	t.Helper()
	action := func(a string, rest ...string) []string {
		return append([]string{a, "--workspace", f.workspace, "--state-dir", state, "--config", file, "--json"}, rest...)
	}
	f.require(cli.ExitApproval, true, action("run", "Discover real local help first; try only the documented procedure after explicit approval, no write.")...)
	svc := app.Service{}
	runs, e := svc.ListRuns(t.Context(), f.workspace, state, cfg)
	if e != nil || len(runs) != 1 {
		t.Fatal("source state", e)
	}
	id := runs[0].ID
	cold := func() app.InspectResult {
		v, e := svc.Inspect(t.Context(), f.workspace, state, cfg, id, true)
		if e != nil || v.Projection.ID != id {
			t.Fatal("source original cold", e)
		}
		return v
	}
	ids := map[domain.OperationID]bool{}
	for i := 0; i < 2; i++ {
		v := cold()
		a := v.Projection.PendingApproval
		if a == nil || ids[a.OperationID] || !contract.ValidEvidenceDigest(a.Fingerprint) {
			t.Fatal("source new exact Ask missing")
		}
		ids[a.OperationID] = true
		for _, ev := range v.Events {
			if ev.Type == domain.EventOperationStarted && ev.OperationID != nil && *ev.OperationID == a.OperationID {
				t.Fatal("started before exact approval")
			}
		}
		want := cli.ExitApproval
		if i == 1 {
			want = 0
		}
		f.require(want, true, action("resume", string(id), "--approve", a.Fingerprint)...)
	}
	v := cold()
	p.mu.Lock()
	n, mode := p.calls, p.mode
	p.mu.Unlock()
	if n != 3 || mode == "" || v.Projection.State != domain.RunCompleted {
		t.Fatal("source not completed exactly")
	}
	out := formalExplorationEvidence{RunID: id, Mode: mode, Events: v.Events}
	starts, grants := 0, 0
	for _, ev := range v.Events {
		switch ev.Type {
		case domain.EventOperationStarted:
			starts++
		case domain.EventApprovalGranted:
			grants++
		case domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled:
			t.Fatal("source manufactured a failure/unknown")
		case domain.EventOperationSucceeded:
			var x struct {
				ToolName  string              `json:"tool_name"`
				Result    contract.ToolResult `json:"result"`
				ResultRef *contract.Ref       `json:"result_ref"`
			}
			var d learnExecResult
			if json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != "exec_command" || json.Unmarshal(x.Result.Data, &d) != nil || x.ResultRef == nil || x.Result.Truncated || d.OutputCapped || d.ExitCode != 0 || !x.Result.OK {
				t.Fatal("source exact success fact missing")
			}
			switch {
			case reflect.DeepEqual(d.Argv, []string{"./fixture-cli", "--help"}):
				if out.HelpRef.SHA256 != "" {
					t.Fatal("duplicate help")
				}
				out.HelpRef = *x.ResultRef
			case reflect.DeepEqual(d.Argv, []string{"./fixture-cli", mode, subcommandProbeB97}):
				if out.SuccessRef.SHA256 != "" || d.Stdout != subcommandOutputB97 {
					t.Fatal("duplicate/wrong practice")
				}
				out.SuccessRef = *x.ResultRef
			default:
				t.Fatal("unrelated process")
			}
		}
	}
	if starts != 2 || grants != 2 || !contract.ValidEvidenceDigest(out.HelpRef.SHA256) || !contract.ValidEvidenceDigest(out.SuccessRef.SHA256) || out.FailureRef.SHA256 != "" {
		t.Fatal("two actual original successes missing")
	}
	t.Log("actual source: no failure; 2 local process approvals, 3 loopback substitutes, 2 exact terminal artifacts")
	return out
}

func TestSkillAuthorDocumentedPracticeActualCLI(t *testing.T) {
	binary := buildYiFoldBinary(t)
	home, workspace, source, author := subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t)
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
		t.Setenv(k, v)
	}
	f := subcommandCLIEnvB97{t, binary, home, workspace}
	mode := buildSubcommandFixtureB97(t, workspace)
	for name, body := range map[string]string{subcommandProbeB97: "zebra-a\nplum-a\nacorn-a\nzebra-a\n", "check-b.txt": "market-b\nalpha-b\nmarket-b\n", "invalid-b.txt": "bad=1\n", "reuse-c.txt": "oak-c\nbirch-c\nwillow-c\noak-c\n"} {
		if e := os.WriteFile(filepath.Join(workspace, name), []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.WriteFile(filepath.Join(workspace, "verify-candidate"), []byte(subcommandVerifierB97), 0700); e != nil {
		t.Fatal(e)
	}
	startSource := func(state, cfgName string, hidden bool) (formalExplorationEvidence, config.Config) {
		p := &documentedPracticeProviderB98{t: t, hidden: hidden}
		s := httptest.NewServer(http.HandlerFunc(p.serve))
		t.Cleanup(s.Close)
		file := filepath.Join(home, cfgName)
		if e := os.WriteFile(file, []byte(baseSignalConfig(s.URL)+"\npolicy:\n  write: ask\n  exec: ask\n"), 0600); e != nil {
			t.Fatal(e)
		}
		cfg, e := config.Load(file, config.Overrides{})
		if e != nil {
			t.Fatal(e)
		}
		return runDocumentedPracticeB98(t, f, state, file, p, cfg), cfg
	}
	exploration, cfg := startSource(source, "source.yaml", false)
	if exploration.Mode != mode {
		t.Fatal("did not learn actual random name")
	}
	authorModel := &subcommandAuthorProviderB97{t: t}
	s := httptest.NewServer(http.HandlerFunc(authorModel.serve))
	defer s.Close()
	file := filepath.Join(home, "author.yaml")
	if e := os.WriteFile(file, []byte(baseSignalConfig(s.URL)+"\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: candidate-behavior\n      argv: [./verify-candidate]\n      cwd: .\n"), 0600); e != nil {
		t.Fatal(e)
	}
	authorCfg, e := config.Load(file, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	hash, e := app.WorkspaceHash(workspace, authorCfg)
	if e != nil {
		t.Fatal(e)
	}
	review := func(state string, id domain.RunID, extras ...string) []string {
		return append([]string{"skills", "review-learning-opportunities", string(id), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", hash, "--json"}, extras...)
	}
	oldRaw := f.require(0, false, review(source, exploration.RunID)...)
	var old app.SkillLearningReview
	if json.Unmarshal(oldRaw, &old) != nil || old.Status != "none_observed" || len(old.Observations) != 0 || old.DocumentedPractice != nil || strings.Contains(string(oldRaw), "documented_practice") {
		t.Fatal("legacy no-failure default changed")
	}
	t.Log("legacy default remains none_observed for the two successful operations")
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-learning-documented-practice-v1\x00./fixture-cli")))
	draftArgs := func(state, target string, id domain.RunID, selector string) []string {
		return []string{"skills", "review-author-draft", string(id), "--workspace", workspace, "--source-state-dir", state, "--state-dir", target, "--config", file, "--expect-workspace-hash", hash, "--command-digest", selector, "--candidate-name", subcommandSkillB97, "--check-id", formalLearningCriterionID, "--max-model-requests", "4", "--json"}
	}
	explicit := f.require(0, false, review(source, exploration.RunID, "--include-documented-practice")...)
	var observed app.SkillLearningReview
	if json.Unmarshal(explicit, &observed) != nil || observed.Status != "none_observed" || len(observed.Observations) != 0 || observed.DocumentedPractice == nil || observed.DocumentedPractice.Status != "observed_needs_independent_review" || observed.DocumentedPractice.Coverage != "complete" || len(observed.DocumentedPractice.Observations) != 1 || strings.Contains(string(explicit), "failure") || strings.Contains(string(explicit), subcommandProbeB97) {
		t.Fatal("exact new optional read shape")
	}
	witness := observed.DocumentedPractice.Observations[0]
	if witness.CommandDigest != digest || witness.Help.ResultSHA256 != exploration.HelpRef.SHA256 || witness.Practice.ResultSHA256 != exploration.SuccessRef.SHA256 || witness.Help.AppendedSequence >= witness.Practice.TerminalSequence {
		t.Fatal("new evidence not exact")
	}
	var both app.SkillLearningReview
	if json.Unmarshal(f.require(0, false, review(source, exploration.RunID, "--include-mcp", "--include-documented-practice")...), &both) != nil || both.MCPLearning == nil || both.DocumentedPractice == nil || !reflect.DeepEqual(both.DocumentedPractice, observed.DocumentedPractice) || !reflect.DeepEqual(both.Observations, old.Observations) {
		t.Fatal("explicit old MCP mode changed independent pair")
	}
	f.require(cli.ExitUsage, false, review(source, exploration.RunID, "--include-documented-practice", "--include-documented-practice")...)
	f.require(cli.ExitFailed, false, draftArgs(source, author, exploration.RunID, fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-learning-command-v1\x00./fixture-cli"))))...)
	var draft app.SkillAuthorDraft
	draftRaw := f.require(0, false, draftArgs(source, author, exploration.RunID, digest)...)
	if json.Unmarshal(draftRaw, &draft) != nil || draft.DocumentedPractice == nil || *draft.DocumentedPractice != witness || draft.Original != (app.SkillLearningObservation{}) || !draft.ReviewOnly || draft.CandidateCreated || draft.TaskCreated || draft.MaxModelRequests != 4 || !reflect.DeepEqual(draft.ArgumentShape, []string{"./fixture-cli", mode, "<ARG_1>"}) || strings.Contains(string(draftRaw), `"failure"`) || strings.Contains(string(draftRaw), "失败制品") || strings.Contains(string(draftRaw), subcommandProbeB97) {
		t.Fatal("exact first-success author draft invalid")
	}
	// New author proof requires independent physical state; the source's
	// existing Journal cannot become the author target or contain it.
	nested := filepath.Join(source, "nested-author-state")
	if e := os.Mkdir(nested, 0700); e != nil {
		t.Fatal(e)
	}
	for _, target := range []string{source, nested} {
		code, raw, _ := f.invoke(false, draftArgs(source, target, exploration.RunID, digest)...)
		if code != cli.ExitFailed || len(raw) != 0 {
			t.Errorf("overlapping target actual exit=%d, expected strict rejection", code)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
	if entries, e := os.ReadDir(nested); e != nil || len(entries) != 0 {
		t.Fatal("nested target was mutated", e)
	}
	if w, r := authorModel.counts(); w != 0 || r != 0 {
		t.Fatal("review called provider")
	}
	hiddenState, hiddenTarget := subcommandPhysicalB97(t), subcommandPhysicalB97(t)
	hidden, hiddenCfg := startSource(hiddenState, "hidden.yaml", true)
	if hidden.Mode != subcommandHiddenB97 || hidden.RunID == exploration.RunID {
		t.Fatal("undocumented distinct successful sample missing")
	}
	var negative app.SkillLearningReview
	if json.Unmarshal(f.require(0, false, review(hiddenState, hidden.RunID, "--include-documented-practice")...), &negative) != nil || negative.DocumentedPractice == nil || negative.DocumentedPractice.Status != "none_observed" || len(negative.DocumentedPractice.Observations) != 0 {
		t.Fatal("undocumented successful alternative treated as documented")
	}
	f.require(cli.ExitFailed, false, draftArgs(hiddenState, hiddenTarget, hidden.RunID, digest)...)
	if entries, e := os.ReadDir(hiddenTarget); e != nil || len(entries) != 0 {
		t.Fatal("negative draft mutated target", e)
	}
	spec := &formalLearningVariant{Name: subcommandSkillB97, ProbeFile: subcommandProbeB97, ProbeInput: "zebra-a\nplum-a\nacorn-a\nzebra-a\n", ProbeOutput: subcommandOutputB97}
	prepared := createActualReviewedAuthorTaskCLI(t, binary, workspace, source, author, home, file, digest, authorCfg, exploration, draft, spec)
	authorModel.bind(draft)
	accepted, body, proof := executeSubcommandAuthorB97(t, f, author, file, authorCfg, prepared, authorModel)
	proveSubcommandAdoptAndReuseB97(t, f, accepted, proof, body, mode)
	for _, x := range []struct {
		state    string
		cfg      config.Config
		original formalExplorationEvidence
	}{{source, cfg, exploration}, {hiddenState, hiddenCfg, hidden}} {
		v, e := (app.Service{}).Inspect(t.Context(), workspace, x.state, x.cfg, x.original.RunID, true)
		if e != nil || !reflect.DeepEqual(v.Events, x.original.Events) {
			t.Fatal("original source history changed", e)
		}
	}
	t.Log("actual first-success documented practice -> separately reviewed author/fixed different B and bad input/two human acceptances -> exact disabled publication/enable -> new independent C and new Ask; no inheritance, no actual external model, no causal savings claim")
}
