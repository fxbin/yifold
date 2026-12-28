//go:build e2e && (darwin || linux)

package e2e_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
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
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// 真实本机编译的通用两级CLI；两级随机名称只有实际对应帮助才会出现。
func buildNestedPracticeFixtureB99(t *testing.T, workspace string) (string, string) {
	t.Helper()
	var random [12]byte
	if _, e := rand.Read(random[:]); e != nil {
		t.Fatal(e)
	}
	group := "catalog-" + hex.EncodeToString(random[:6])
	leaf := "canonicalize-" + hex.EncodeToString(random[6:])
	d := subcommandPhysicalB97(t)
	src := filepath.Join(d, "tool.go")
	program := "package main\nimport(\"fmt\";\"os\";\"sort\";\"strings\")\nconst group=" + strconvQuote(group) + "\nconst leaf=" + strconvQuote(leaf) + "\n" + `func main(){
 if len(os.Args)==2&&os.Args[1]=="--help"{fmt.Printf("Usage: fixture-cli GROUP COMMAND INPUT\nCommands:\n  %s  Browse local routines\n",group);return}
 if len(os.Args)==3&&os.Args[1]==group&&os.Args[2]=="--help"{fmt.Printf("Usage: fixture-cli %s COMMAND INPUT\nCommands:\n  %s  Sort unique lines\n",group,leaf);return}
 if len(os.Args)!=4||os.Args[1]!=group||(os.Args[2]!=leaf&&os.Args[2]!="undocumented-fixture"){os.Exit(2)}
 name:=os.Args[3];if name==""||strings.Contains(name,"/")||strings.HasPrefix(name,"."){os.Exit(4)}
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
		t.Fatal("native nested fixture compile", e, string(raw))
	}
	return group, leaf
}

type nestedPracticeEvidenceB99 struct {
	formalExplorationEvidence
	Group    string
	GroupRef contract.Ref
}

// 替身只能根据两份真实帮助推导各级名称，不制造失败。
type nestedPracticeProviderB99 struct {
	t           *testing.T
	mu          sync.Mutex
	calls       int
	mode, group string
	hidden      bool
}

func (p *nestedPracticeProviderB99) serve(w http.ResponseWriter, r *http.Request) {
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
		learnSSE(w, "documented-nested-practice", n, "exec_command", encode(contract.ExecArguments{Argv: args, CWD: ".", TimeoutMS: 5000, MaxOutputBytes: 4096}), "")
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
		if !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", "--help"}) || len(lines) != 3 || lines[1] != "Commands:" || !strings.HasPrefix(lines[2], "  catalog-") || strings.Contains(data.Stdout, "canonicalize-") {
			bad("actual root help missing")
			return
		}
		fields := strings.Fields(lines[2])
		if len(fields) != 4 || len(fields[0]) != len("catalog-")+12 {
			bad("documented group missing")
			return
		}
		p.group = fields[0]
		propose("./fixture-cli", p.group, "--help")
	case 3:
		lines := strings.Split(strings.TrimSpace(data.Stdout), "\n")
		if !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", p.group, "--help"}) || len(lines) != 3 || lines[1] != "Commands:" || !strings.HasPrefix(lines[2], "  canonicalize-") || strings.Contains(data.Stdout, subcommandHiddenB97) {
			bad("actual nested help missing")
			return
		}
		fields := strings.Fields(lines[2])
		if len(fields) != 4 || len(fields[0]) != len("canonicalize-")+12 {
			bad("documented leaf missing")
			return
		}
		p.mode = fields[0]
		if p.hidden {
			p.mode = subcommandHiddenB97
		}
		propose("./fixture-cli", p.group, p.mode, subcommandProbeB97)
	case 4:
		if !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", p.group, p.mode, subcommandProbeB97}) || data.Stdout != subcommandOutputB97 {
			bad("actual nested practice failed")
			return
		}
		learnSSE(w, "documented-nested-practice", n, "", nil, "Actual two help levels and successful local practice observed; independent verification still required.")
	default:
		bad("extra source model request")
	}
}
func runNestedPracticeB99(t *testing.T, f subcommandCLIEnvB97, state, file string, p *nestedPracticeProviderB99, cfg config.Config) nestedPracticeEvidenceB99 {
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
	for i := 0; i < 3; i++ {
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
		if i == 2 {
			want = 0
		}
		f.require(want, true, action("resume", string(id), "--approve", a.Fingerprint)...)
	}
	v := cold()
	p.mu.Lock()
	n, group, mode := p.calls, p.group, p.mode
	p.mu.Unlock()
	if n != 4 || group == "" || mode == "" || v.Projection.State != domain.RunCompleted {
		t.Fatal("source not completed exactly")
	}
	out := nestedPracticeEvidenceB99{formalExplorationEvidence: formalExplorationEvidence{RunID: id, Mode: mode, Events: v.Events}, Group: group}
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
			case reflect.DeepEqual(d.Argv, []string{"./fixture-cli", group, "--help"}):
				if out.GroupRef.SHA256 != "" {
					t.Fatal("duplicate group help")
				}
				out.GroupRef = *x.ResultRef
			case reflect.DeepEqual(d.Argv, []string{"./fixture-cli", group, mode, subcommandProbeB97}):
				if out.SuccessRef.SHA256 != "" || d.Stdout != subcommandOutputB97 {
					t.Fatal("duplicate/wrong practice")
				}
				out.SuccessRef = *x.ResultRef
			default:
				t.Fatal("unrelated process")
			}
		}
	}
	if starts != 3 || grants != 3 || !contract.ValidEvidenceDigest(out.GroupRef.SHA256) || !contract.ValidEvidenceDigest(out.HelpRef.SHA256) || !contract.ValidEvidenceDigest(out.SuccessRef.SHA256) || out.FailureRef.SHA256 != "" {
		t.Fatal("three actual original successes missing")
	}
	t.Log("actual source: no failure; 3 local process approvals, 4 loopback substitutes, 3 exact terminal artifacts")
	return out
}

func TestSkillAuthorDocumentedNestedPracticeActualCLI(t *testing.T) {
	binary := buildYiFoldBinary(t)
	home, workspace, source, author := subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t)
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
		t.Setenv(k, v)
	}
	f := subcommandCLIEnvB97{t, binary, home, workspace}
	group, mode := buildNestedPracticeFixtureB99(t, workspace)
	for name, body := range map[string]string{subcommandProbeB97: "zebra-a\nplum-a\nacorn-a\nzebra-a\n", "check-b.txt": "market-b\nalpha-b\nmarket-b\n", "invalid-b.txt": "bad=1\n", "reuse-c.txt": "oak-c\nbirch-c\nwillow-c\noak-c\n"} {
		if e := os.WriteFile(filepath.Join(workspace, name), []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.WriteFile(filepath.Join(workspace, "verify-candidate"), []byte(nestedVerifierB99), 0700); e != nil {
		t.Fatal(e)
	}
	startSource := func(state, cfgName string, hidden bool) (nestedPracticeEvidenceB99, config.Config) {
		p := &nestedPracticeProviderB99{t: t, hidden: hidden}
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
		return runNestedPracticeB99(t, f, state, file, p, cfg), cfg
	}
	exploration, cfg := startSource(source, "source.yaml", false)
	if exploration.Mode != mode || exploration.Group != group {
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
	t.Log("legacy default remains none_observed for the three successful operations")
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-learning-documented-nested-practice-v1\x00./fixture-cli")))
	draftArgs := func(state, target string, id domain.RunID, selector string) []string {
		return []string{"skills", "review-author-draft", string(id), "--workspace", workspace, "--source-state-dir", state, "--state-dir", target, "--config", file, "--expect-workspace-hash", hash, "--command-digest", selector, "--candidate-name", subcommandSkillB97, "--check-id", formalLearningCriterionID, "--max-model-requests", "4", "--json"}
	}
	explicit := f.require(0, false, review(source, exploration.RunID, "--include-documented-practice")...)
	var observed app.SkillLearningReview
	if json.Unmarshal(explicit, &observed) != nil || observed.Status != "none_observed" || len(observed.Observations) != 0 || observed.DocumentedPractice == nil || observed.DocumentedPractice.Status != "observed_needs_independent_review" || observed.DocumentedPractice.Coverage != "complete" || len(observed.DocumentedPractice.Observations) != 1 || strings.Contains(string(explicit), "failure") || strings.Contains(string(explicit), subcommandProbeB97) || strings.Contains(string(explicit), group) || strings.Contains(string(explicit), mode) {
		t.Fatal("exact independent nested observation metadata missing")
	}
	witness := observed.DocumentedPractice.Observations[0]
	if witness.CommandDigest != digest || witness.GroupHelp == nil || witness.Help.ResultSHA256 != exploration.HelpRef.SHA256 || witness.GroupHelp.ResultSHA256 != exploration.GroupRef.SHA256 || witness.Practice.ResultSHA256 != exploration.SuccessRef.SHA256 || witness.Help.AppendedSequence >= witness.GroupHelp.TerminalSequence || witness.GroupHelp.AppendedSequence >= witness.Practice.TerminalSequence {
		t.Fatal("new three original witnesses not exact")
	}
	for _, prefix := range []string{"yifold-learning-command-v1", "yifold-learning-documented-practice-v1"} {
		other := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(prefix+"\x00./fixture-cli")))
		f.require(cli.ExitFailed, false, draftArgs(source, author, exploration.RunID, other)...)
	}
	var draft app.SkillAuthorDraft
	raw := f.require(0, false, draftArgs(source, author, exploration.RunID, digest)...)
	if json.Unmarshal(raw, &draft) != nil || draft.DocumentedPractice == nil || !reflect.DeepEqual(*draft.DocumentedPractice, witness) || draft.Original != (app.SkillLearningObservation{}) || !draft.ReviewOnly || draft.CandidateCreated || draft.TaskCreated || draft.MaxModelRequests != 4 || !reflect.DeepEqual(draft.ArgumentShape, []string{"./fixture-cli", group, mode, "<ARG_1>"}) || strings.Contains(string(raw), `"failure"`) || strings.Contains(string(raw), "失败制品") || strings.Contains(string(raw), subcommandProbeB97) || !strings.Contains(draft.Definition.Goal, exploration.GroupRef.SHA256) || !strings.Contains(draft.Definition.Goal, "两级提示") {
		t.Fatal("exact nested author draft not bound to both observed help results")
	}
	if w, r := authorModel.counts(); w != 0 || r != 0 {
		t.Fatal("read-only draft invoked model")
	}
	hiddenState, hiddenTarget := subcommandPhysicalB97(t), subcommandPhysicalB97(t)
	hidden, hiddenCfg := startSource(hiddenState, "hidden.yaml", true)
	if hidden.Mode != subcommandHiddenB97 || hidden.Group != group || hidden.RunID == exploration.RunID {
		t.Fatal("actual undocumented distinct successful leaf missing")
	}
	var negative app.SkillLearningReview
	if json.Unmarshal(f.require(0, false, review(hiddenState, hidden.RunID, "--include-documented-practice")...), &negative) != nil || negative.DocumentedPractice == nil || negative.DocumentedPractice.Status != "none_observed" || len(negative.DocumentedPractice.Observations) != 0 {
		t.Fatal("undocumented successful leaf treated as documented")
	}
	f.require(cli.ExitFailed, false, draftArgs(hiddenState, hiddenTarget, hidden.RunID, digest)...)
	if entries, e := os.ReadDir(hiddenTarget); e != nil || len(entries) != 0 {
		t.Fatal("negative draft mutated target", e)
	}
	t.Log("actual separate undocumented leaf success still rejects nested author; no candidate or claim")
	spec := &formalLearningVariant{Name: subcommandSkillB97, ProbeFile: subcommandProbeB97, ProbeInput: "zebra-a\nplum-a\nacorn-a\nzebra-a\n", ProbeOutput: subcommandOutputB97}
	prepared := createActualReviewedAuthorTaskCLI(t, binary, workspace, source, author, home, file, digest, authorCfg, exploration.formalExplorationEvidence, draft, spec)
	// Keep the actual original nested manual create/prepare path above; the
	// explicit saved typed file must cold-read that same original decision.
	nestedFile := filepath.Join(home, "nested-author-review.json")
	if e := os.WriteFile(nestedFile, raw, 0600); e != nil {
		t.Fatal(e)
	}
	claims := filepath.Join(author, "skill-author-claims-"+strings.TrimPrefix(hash, "sha256:"))
	rows, e := os.ReadDir(claims)
	if e != nil || len(rows) != 1 || rows[0].IsDir() {
		t.Fatal("one original nested claim missing", e)
	}
	claimPath := filepath.Join(claims, rows[0].Name())
	originalClaim, e := os.ReadFile(claimPath)
	var frozen struct {
		Decision app.SkillAuthorCreateDecision `json:"decision"`
		TaskID   app.TaskID                    `json:"task_id"`
	}
	if e != nil || json.Unmarshal(originalClaim, &frozen) != nil || frozen.TaskID != prepared.Created.ID || frozen.Decision.ReviewDigest != draft.ReviewDigest {
		t.Fatal("exact original nested claim missing", e)
	}
	args := []string{"skills", "read-reviewed-author-task", "--review-file", nestedFile, "--workspace", workspace, "--source-state-dir", source, "--state-dir", author, "--expect-review-digest", frozen.Decision.ReviewDigest, "--accepted-at", frozen.Decision.AcceptedAt.Format(time.RFC3339Nano), "--reason", frozen.Decision.Reason, "--json"}
	var cold app.SkillAuthorCreateObservation
	if json.Unmarshal(f.require(cli.ExitOK, false, args...), &cold) != nil || cold.Status != "created" || cold.TaskID != prepared.Created.ID || cold.Current == nil || !reflect.DeepEqual(*cold.Current, prepared.Prepared) {
		t.Fatal("actual nested draft file cold differs from original prepared Task")
	}
	dup := append([]string{"skills", "create-reviewed-author-task"}, args[2:]...)
	f.require(cli.ExitFailed, false, append(dup, "--config", file)...)
	if after, e := os.ReadFile(claimPath); e != nil || !reflect.DeepEqual(after, originalClaim) {
		t.Fatal("file cold/replay altered original nested claim", e)
	}
	if after, e := os.ReadDir(claims); e != nil || len(after) != 1 {
		t.Fatal("nested file minted second slot", e)
	}
	t.Log("actual nested typed draft file cold same original manual claim and prepared Task; duplicate create refused, original claim exact")
	bindNestedPracticeAuthorB99(t, authorModel, draft)
	accepted, body, proof := executeSubcommandAuthorB97(t, f, author, file, authorCfg, prepared, authorModel)
	proveSubcommandAdoptAndReuseB97(t, f, accepted, proof, body, mode, group)
	for _, x := range []struct {
		state    string
		cfg      config.Config
		original nestedPracticeEvidenceB99
	}{{source, cfg, exploration}, {hiddenState, hiddenCfg, hidden}} {
		v, e := (app.Service{}).Inspect(t.Context(), workspace, x.state, x.cfg, x.original.RunID, true)
		if e != nil || !reflect.DeepEqual(v.Events, x.original.Events) {
			t.Fatal("original nested source history changed", e)
		}
	}
	t.Log("actual nested two documented literals -> independent author/actual fixed new B and bad input/full Review/two human acceptances -> explicit disabled installation and enable -> independent fresh C with new Ask and two actual argv tokens; no original authority or external model/causal claim")
}

// 固定独立 oracle 以实际两级 argv token 验证不同样本B及坏输入，拒原A私料。
const nestedVerifierB99 = `#!/bin/sh
set -eu
export LC_ALL=C
PATH=/usr/bin:/bin
export PATH
f=candidate-skill/subcommand-learning-fixture/SKILL.md
[ -f "$f" ] || exit 19
[ ! -L "$f" ] || exit 19
[ ! -x "$f" ] || exit 19
[ "$(/usr/bin/grep -c '^GROUP=' "$f")" = 1 ] || exit 19
[ "$(/usr/bin/grep -c '^COMMAND=' "$f")" = 1 ] || exit 19
group="$(/usr/bin/sed -n 's/^GROUP=//p' "$f")"
mode="$(/usr/bin/sed -n 's/^COMMAND=//p' "$f")"
printf '%s\n' "$group" | /usr/bin/grep -Eq '^catalog-[a-f0-9]{12}$' || exit 19
printf '%s\n' "$mode" | /usr/bin/grep -Eq '^canonicalize-[a-f0-9]{12}$' || exit 19
if /usr/bin/grep -Eq 'probe-a\.txt|acorn-a|plum-a|zebra-a|e2e-task-fixture' "$f"; then exit 19; else [ "$?" -eq 1 ] || exit 19; fi
result="$(set +e; ./fixture-cli "$group" "$mode" check-b.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$result" = "$(printf 'alpha-b\nmarket-b\n\0340')" ] || exit 19
bad="$(set +e; ./fixture-cli "$group" "$mode" invalid-b.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$bad" = "$(printf '\0345')" ] || exit 19
printf 'B_OUTPUT=alpha-b|market-b\nINVALID_EXIT=5\n'
`

func bindNestedPracticeAuthorB99(t *testing.T, p *subcommandAuthorProviderB97, d app.SkillAuthorDraft) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.goal != "" || len(d.Definition.Criteria) != 1 || len(d.ArgumentShape) != 4 || d.ArgumentShape[3] != "<ARG_1>" || d.DocumentedPractice == nil || d.DocumentedPractice.GroupHelp == nil {
		t.Fatal("invalid independently reviewed nested shape")
	}
	p.goal, p.acceptance, p.criterion = d.Definition.Goal, d.Definition.AcceptanceDigest, d.Definition.Criteria[0]
	p.body = "---\nname: " + subcommandSkillB97 + "\ndescription: Reviewed independent local nested subcommand procedure.\ndisable-model-invocation: true\nuser-invocable: true\n---\n# Canonical lines\nGROUP=" + d.ArgumentShape[1] + "\nCOMMAND=" + d.ArgumentShape[2] + "\nUse the documented group and command as separate argv elements with an explicitly selected input. Recheck current root and group help on drift, reject errors or unknowns; never retry or inherit approval. Keep current exec_command Ask, no install or external network.\n"
}
