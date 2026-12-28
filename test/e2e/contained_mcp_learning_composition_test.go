//go:build e2e && (darwin || linux)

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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/mcpclient"
	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// Test/operator-side correlation of existing cold views, not a new product
// authorization or persistent A1-to-author proof. Name or image alone is not
// an identity; the actual original operation and grant witnesses must match.
func containedLearningMatchB96(l app.SkillLearningReview, c app.ContainedMCPRunObservation, original app.InspectResult, image string) bool {
	p := original.Projection
	if p.State != domain.RunCompleted || l.RunID != p.ID || c.RunID != p.ID || l.WorkspaceHash != p.WorkspaceHash || c.WorkspaceHash != p.WorkspaceHash || !l.ReviewOnly || !l.EffectNotMeasured || l.CandidateCreated || l.Source != nil || l.MCPLearning == nil || l.MCPLearning.Status != "observed_needs_independent_review" || l.MCPLearning.Coverage != "complete" || l.MCPLearning.ReuseAuthority || !l.MCPLearning.CurrentCapabilityNotVerified || len(l.MCPLearning.Observations) != 1 || c.RunPhase != "completed" || c.Status != "observed" || c.Coverage != "complete" || !c.ReviewOnly || c.ReuseAuthority || !c.ExternalEffectsNotVerified || !c.AcceptanceNotEvaluated || len(c.Sessions) != 2 {
		return false
	}
	o := l.MCPLearning.Observations[0]
	if !contract.ValidEvidenceDigest(o.ObservationDigest) || !contract.ValidEvidenceDigest(o.CatalogDigest) || !contract.ValidEvidenceDigest(o.ToolDigest) || o.Discovery.OperationID == o.Business.OperationID {
		return false
	}
	events := map[uint64]domain.Event{}
	for _, e := range original.Events {
		events[e.Seq] = e
	}
	at := func(seq uint64, hash string, id domain.OperationID, turn domain.TurnID, kind domain.EventType) bool {
		e, ok := events[seq]
		return ok && e.RunID == p.ID && e.WorkspaceHash == p.WorkspaceHash && e.EventHash == hash && e.Type == kind && e.OperationID != nil && *e.OperationID == id && e.TurnID != nil && (turn == "" || *e.TurnID == turn)
	}
	witness := func(w app.ContainedMCPRunOperationWitness) bool {
		if !contract.ValidEvidenceDigest(w.ResultSHA256) || !(w.StartedSequence < w.TerminalSequence && w.TerminalSequence < w.AppendedSequence) || !at(w.StartedSequence, w.StartedEventHash, w.OperationID, w.TurnID, domain.EventOperationStarted) || !at(w.TerminalSequence, w.TerminalEventHash, w.OperationID, w.TurnID, domain.EventOperationSucceeded) || !at(w.AppendedSequence, w.AppendedEventHash, w.OperationID, w.TurnID, domain.EventToolResultAppended) {
			return false
		}
		var start struct {
			ToolName string `json:"tool_name"`
			Class    string `json:"side_effect_class"`
			Barrier  bool   `json:"mutation_barrier"`
		}
		var end struct {
			ToolName  string        `json:"tool_name"`
			ResultRef *contract.Ref `json:"result_ref"`
		}
		return json.Unmarshal(events[w.StartedSequence].Payload, &start) == nil && start.ToolName == w.ToolName && start.Class == "process" && start.Barrier && json.Unmarshal(events[w.TerminalSequence].Payload, &end) == nil && end.ToolName == w.ToolName && end.ResultRef != nil && end.ResultRef.SHA256 == w.ResultSHA256
	}
	// Also verify the two pure historical source search witnesses against the
	// original event chain, rather than treating the supplied projection as a log.
	for i, w := range []app.SkillLearningWitness{o.UnobservedSearch, o.ExposureSearch} {
		kind := domain.EventOperationSucceeded
		if i == 0 {
			kind = domain.EventOperationFailed
		}
		if !at(w.TerminalSequence, w.TerminalEventHash, w.OperationID, "", kind) || !at(w.AppendedSequence, w.AppendedEventHash, w.OperationID, "", domain.EventToolResultAppended) || !contract.ValidEvidenceDigest(w.ResultSHA256) {
			return false
		}
	}
	seenSessions := map[string]bool{}
	seenOps := map[domain.OperationID]bool{}
	for _, s := range c.Sessions {
		if s.Server != o.Server || s.ImageID != image || s.Status != "reaped_observed" || !contract.ValidContainedMCPLifecycleDigest(s.SessionDigest) || seenSessions[s.SessionDigest] || !contract.ValidContainedMCPLifecycleDigest(s.PrestartInspectionSHA256) || !contract.ValidContainedMCPLifecycleDigest(s.TerminalInspectionSHA256) || len(s.RunningFacts) != 1 || s.Cleanup == nil {
			return false
		}
		seenSessions[s.SessionDigest] = true
		f, close := s.RunningFacts[0], *s.Cleanup
		w := f.Operation
		if seenOps[w.OperationID] || seenOps[close.OperationID] || w.OperationID == close.OperationID || !contract.ValidContainedMCPLifecycleDigest(f.RunningInspectionSHA256) || !witness(w) || !witness(close) || close.ToolName != contract.MCPQuiesceTool || close.Approval != nil || close.ApprovalFingerprint != "" || close.StartedSequence <= w.AppendedSequence || w.Approval == nil || w.Approval.OperationID != w.OperationID || !contract.ValidEvidenceDigest(w.ApprovalFingerprint) || !(w.Approval.AskSequence < w.Approval.GrantSequence && w.Approval.GrantSequence < w.StartedSequence) || !at(w.Approval.AskSequence, w.Approval.AskEventHash, w.OperationID, w.TurnID, domain.EventApprovalRequested) || !at(w.Approval.GrantSequence, w.Approval.GrantEventHash, w.OperationID, w.TurnID, domain.EventApprovalGranted) {
			return false
		}
		var ask struct{ Fingerprint, Rule string }
		var grant struct{ Fingerprint, Actor string }
		if json.Unmarshal(events[w.Approval.AskSequence].Payload, &ask) != nil || json.Unmarshal(events[w.Approval.GrantSequence].Payload, &grant) != nil || ask.Rule != "mcp_tool" || grant.Actor != "user" || ask.Fingerprint != w.ApprovalFingerprint || grant.Fingerprint != w.ApprovalFingerprint {
			return false
		}
		seenOps[w.OperationID], seenOps[close.OperationID] = true, true
		var terminal struct {
			Observation *contract.ContainedMCPLifecycleObservation `json:"contained_mcp_lifecycle_observation"`
		}
		for _, op := range []app.ContainedMCPRunOperationWitness{w, close} {
			terminal.Observation = nil
			if json.Unmarshal(events[op.TerminalSequence].Payload, &terminal) != nil {
				return false
			}
			obs := terminal.Observation.ValidatedCloneForTool(op.ToolName)
			if obs == nil || len(obs.Facts) != 1 {
				return false
			}
			fact := obs.Facts[0]
			if fact.SessionDigest != s.SessionDigest || fact.Server != s.Server || fact.ImageID != s.ImageID || fact.PrestartInspectionSHA256 != s.PrestartInspectionSHA256 || fact.RunningInspectionSHA256 != f.RunningInspectionSHA256 || (op.ToolName == contract.MCPQuiesceTool && fact.TerminalInspectionSHA256 != s.TerminalInspectionSHA256) {
				return false
			}
		}
		switch w.OperationID {
		case o.Discovery.OperationID:
			if w.ToolName != "mcp_discover" || w.SkillLearningWitness != o.Discovery || *w.Approval != o.DiscoveryApproval {
				return false
			}
		case o.Business.OperationID:
			if w.ToolName != o.Alias || w.SkillLearningWitness != o.Business || *w.Approval != o.BusinessApproval {
				return false
			}
		default:
			return false
		}
	}
	return seenOps[o.Discovery.OperationID] && seenOps[o.Business.OperationID]
}

func proveContainedMCPHistoricalReuseB96(t *testing.T, binary, image, home, workspace, state, coldHome string, terminal app.InspectResult, observed app.ContainedMCPRunObservation, invoke func(string, bool, ...string) (int, []byte), originalCold func() app.InspectResult, sourceCalls *atomic.Int32) {
	t.Helper()
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	id, hash := terminal.Projection.ID, terminal.Projection.WorkspaceHash
	learningArgs := []string{"skills", "review-learning-opportunities", string(id), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", hash, "--include-mcp", "--json"}
	lifeArgs := []string{"mcp", "inspect-contained-run", string(id), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", hash, "--json"}
	code, raw := invoke(coldHome, false, learningArgs...)
	var learning app.SkillLearningReview
	if code != cli.ExitOK || json.Unmarshal(raw, &learning) != nil || !containedLearningMatchB96(learning, observed, terminal, image) {
		t.Fatal("actual original B95 lifecycle and B91 learning views do not match", code, learning.MCPLearning)
	}
	if sourceCalls.Load() != 5 || !reflect.DeepEqual(originalCold().Events, terminal.Events) {
		t.Fatal("cold join changed original source")
	}
	for _, secret := range []string{workspace, state, "LOCAL_FIXTURE", b90MCPAuth} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("learning summary leaked original raw material")
		}
	}
	originalLearning := append([]byte(nil), raw...)
	lc, originalLifecycle := invoke(coldHome, false, lifeArgs...)
	var againLife app.ContainedMCPRunObservation
	if lc != cli.ExitOK || json.Unmarshal(originalLifecycle, &againLife) != nil || !reflect.DeepEqual(againLife, observed) {
		t.Fatal("cold original lifecycle unavailable")
	}
	// Negative copies are test-side assertions, not forged writes to a Journal.
	for _, mutation := range []struct {
		name  string
		apply func(*app.SkillLearningReview, *app.ContainedMCPRunObservation)
	}{
		{"wrong run", func(l *app.SkillLearningReview, _ *app.ContainedMCPRunObservation) { l.RunID = "run_other" }},
		{"wrong scope", func(_ *app.SkillLearningReview, c *app.ContainedMCPRunObservation) {
			c.WorkspaceHash = "sha256:" + strings.Repeat("9", 64)
		}},
		{"wrong result reference", func(l *app.SkillLearningReview, _ *app.ContainedMCPRunObservation) {
			l.MCPLearning.Observations[0].Discovery.ResultSHA256 = "sha256:" + strings.Repeat("9", 64)
		}},
		{"wrong original approval", func(l *app.SkillLearningReview, _ *app.ContainedMCPRunObservation) {
			l.MCPLearning.Observations[0].BusinessApproval.GrantEventHash = "wrong"
		}},
		{"wrong session", func(_ *app.SkillLearningReview, c *app.ContainedMCPRunObservation) {
			c.Sessions[0].SessionDigest = "sha256:" + strings.Repeat("9", 64)
		}},
		{"duplicate session", func(_ *app.SkillLearningReview, c *app.ContainedMCPRunObservation) { c.Sessions[1] = c.Sessions[0] }},
		{"missing cleanup", func(_ *app.SkillLearningReview, c *app.ContainedMCPRunObservation) { c.Sessions[0].Cleanup = nil }},
		{"partial history", func(_ *app.SkillLearningReview, c *app.ContainedMCPRunObservation) { c.Coverage = "partial" }},
		{"reuse authority", func(l *app.SkillLearningReview, _ *app.ContainedMCPRunObservation) {
			l.MCPLearning.ReuseAuthority = true
		}},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			var l app.SkillLearningReview
			var c app.ContainedMCPRunObservation
			if json.Unmarshal(originalLearning, &l) != nil || json.Unmarshal(originalLifecycle, &c) != nil {
				t.Fatal("fixture clone")
			}
			mutation.apply(&l, &c)
			if containedLearningMatchB96(l, c, terminal, image) {
				t.Fatal("mismatched test-side A1 correlation accepted")
			}
		})
	}
	selected := learning.MCPLearning.Observations[0]
	if selected.Server != b90MCPName || selected.Alias != b90MCPAlias() {
		t.Fatal("wrong original fixture navigation")
	}
	// The legacy taskCLI helper inherits environment, so isolate all relevant
	// roots and explicit synthetic credential before using its existing author proof.
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
		t.Setenv(k, v)
	}
	authorState := physical()
	authorModel := &mcpAuthorProviderB95{t: t}
	authorProvider := httptest.NewServer(http.HandlerFunc(authorModel.serve))
	defer authorProvider.Close()
	authorCfg := filepath.Join(home, "contained-author.yaml")
	authorConfig := baseSignalConfig(authorProvider.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: mcp-procedure\n      argv: [./verify-mcp-procedure]\n      cwd: .\n"
	if e := os.WriteFile(authorCfg, []byte(authorConfig), 0600); e != nil {
		t.Fatal(e)
	}
	verifyScript := "#!/bin/sh\nset -eu\nf=candidate-skill/mcp-learning-fixture/SKILL.md\n[ -f \"$f\" ] || exit 1\n[ ! -L \"$f\" ] || exit 1\n[ ! -x \"$f\" ] || exit 1\nfor v in '" + selected.Server + "' '" + selected.Alias + "' '" + selected.CatalogDigest + "' '" + selected.ToolDigest + "' 'fresh discovery' 'separate business approval' 'stop on unknown'; do /usr/bin/grep -Fq -- \"$v\" \"$f\"; done\nif /usr/bin/grep -Eq -- 'synthetic-sample|LOCAL_FIXTURE|session_digest|prestart_inspection_sha256|terminal_inspection_sha256' \"$f\"; then exit 1; else [ \"$?\" -eq 1 ]; fi\n"
	if e := os.WriteFile(filepath.Join(workspace, "verify-mcp-procedure"), []byte(verifyScript), 0700); e != nil {
		t.Fatal(e)
	}
	// Explicit selected historical navigation. Existing author review digest binds
	// the B91 observation only; our A1 join does not create a new persisted gate.
	draftArgs := []string{"skills", "review-mcp-author-draft", string(id), "--workspace", workspace, "--source-state-dir", state, "--state-dir", authorState, "--config", authorCfg, "--expect-workspace-hash", hash, "--mcp-observation-digest", selected.ObservationDigest, "--candidate-name", "mcp-learning-fixture", "--check-id", "mcp-procedure", "--max-model-requests", "4", "--json"}
	runDraft := func(args ...string) (int, []byte) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = workspace
		// No credential or environment provider override for read/review/claim/prepare.
		cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "YIFOLD_HOME=" + filepath.Join(home, ".yifold"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, e := cmd.Output()
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		code := 0
		if e != nil {
			var x *exec.ExitError
			if !errors.As(e, &x) {
				t.Fatal(e)
			}
			code = x.ExitCode()
		}
		if bytes.Contains(out, []byte(b90MCPAuth)) || strings.Contains(stderr.String(), b90MCPAuth) {
			t.Fatal("synthetic credential leaked")
		}
		t.Logf("independent author CLI %s exit=%d", args[1], code)
		return code, out
	}
	code, raw = runDraft(draftArgs...)
	var draft app.SkillMCPAuthorDraft
	if code != cli.ExitOK || json.Unmarshal(raw, &draft) != nil || !draft.ReviewOnly || draft.CandidateCreated || draft.TaskCreated || draft.ReuseAuthority || !draft.CurrentCapabilityNotVerified || !draft.FreshDiscoveryRequired || !draft.SeparateBusinessApprovalRequired || draft.ValidationScope != "candidate_procedure_only" || draft.SourceRunID != id || draft.Source != nil || !reflect.DeepEqual(draft.Original, selected) || draft.MaxModelRequests != 4 || !contract.ValidEvidenceDigest(draft.ReviewDigest) {
		t.Fatal("original explicit independent author draft invalid", code)
	}
	if a, b, _ := authorModel.snapshot(); a != 0 || b != 0 {
		t.Fatal("read-only draft invoked author model")
	}
	if entries, e := os.ReadDir(authorState); e != nil || len(entries) != 0 {
		t.Fatal("read-only author created state", e)
	}
	authorModel.bind(draft.Definition, selected)
	proveMCPAuthorTaskCreationE2E(t, taskCLI{binary, workspace, authorState, authorCfg}, draftArgs, draft.ReviewDigest, draft.Definition, runDraft, authorModel)
	a, b, body := authorModel.snapshot()
	actual, e := os.ReadFile(filepath.Join(workspace, filepath.FromSlash(mcpAuthorCandidatePathB95)))
	if e != nil || string(actual) != body || a != 2 || b != 2 {
		t.Fatal("independent accepted candidate and exact requests missing", e)
	}
	for _, forbidden := range append([]string{string(id), selected.ObservationDigest, selected.Discovery.ResultSHA256, selected.Business.ResultSHA256, "LOCAL_FIXTURE", b90MCPAuth, "session_digest", "inspection_sha256", workspace, state}, observed.Sessions[0].SessionDigest, observed.Sessions[1].SessionDigest) {
		if strings.Contains(body, forbidden) {
			t.Fatal("candidate incorporated original authority/evidence or raw source")
		}
	}
	for _, val := range []string{selected.Server, selected.Alias, selected.CatalogDigest, selected.ToolDigest} {
		if !strings.Contains(body, val) {
			t.Fatal("accepted candidate missing navigation field")
		}
	}
	unchanged := func() {
		t.Helper()
		if sourceCalls.Load() != 5 || !reflect.DeepEqual(originalCold().Events, terminal.Events) {
			t.Fatal("original source history changed")
		}
		c, r := invoke(coldHome, false, learningArgs...)
		if c != cli.ExitOK || !bytes.Equal(r, originalLearning) {
			t.Fatal("original historical learning changed")
		}
		c, r = invoke(coldHome, false, lifeArgs...)
		if c != cli.ExitOK || !bytes.Equal(r, originalLifecycle) {
			t.Fatal("original lifecycle history changed")
		}
	}
	unchanged()
	proveFreshContainedNavigationB96(t, binary, image, home, workspace, coldHome, selected, observed, terminal)
	unchanged()
	t.Log("B96 actual historical A1/B91 exact correlation, independently accepted ordinary procedure author, explicit fresh contained standalone with new distinct approvals and sample; no A1 authority/acceptance, no candidate load/install, no external correctness claim. Local substitute requests 5+4+5.")
}

// Fresh standalone fixture provider validates actual new discover and selection
// before proposing the separate business Ask. Old approval fingerprints are not
// global nonces: only a demonstrably wrong current proof is used for rejection.
func proveFreshContainedNavigationB96(t *testing.T, binary, image, home, workspace, coldHome string, selected app.SkillMCPLearningObservation, originalLife app.ContainedMCPRunObservation, original app.InspectResult) {
	t.Helper()
	state, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(workspace, "sample.txt"), []byte("LOCAL_FIXTURE_NEW\n"), 0600); e != nil {
		t.Fatal(e)
	}
	var mu sync.Mutex
	var calls atomic.Int32
	var beforeBusiness string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		reject := func(reason string) { t.Error(reason); w.WriteHeader(http.StatusBadRequest) }
		var q struct {
			Model    string
			Stream   bool
			Messages []ports.Message
			Tools    []struct{ Function struct{ Name string } }
		}
		if !b90MCPLocal(r) || r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer "+b90MCPAuth || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&q) != nil || q.Model != "signal-model" || !q.Stream || len(q.Messages) == 0 {
			reject("wrong fresh local model request")
			return
		}
		raw, _ := json.Marshal(q.Messages)
		for _, forbidden := range []string{"contained_mcp_lifecycle_observation", "session_digest", "prestart_inspection_sha256", string(original.Projection.ID), selected.ObservationDigest, selected.Discovery.ResultSHA256, selected.Business.ResultSHA256, originalLife.Sessions[0].SessionDigest, originalLife.Sessions[1].SessionDigest, "以下技能说明来自此前已成功写入 Journal"} {
			if bytes.Contains(raw, []byte(forbidden)) {
				reject("old evidence/skill content reached fresh model")
				return
			}
		}
		n := int(calls.Add(1))
		names := map[string]bool{}
		var aliases []string
		for _, tool := range q.Tools {
			if names[tool.Function.Name] {
				reject("duplicate tool")
				return
			}
			names[tool.Function.Name] = true
			if strings.HasPrefix(tool.Function.Name, "mcp__") {
				aliases = append(aliases, tool.Function.Name)
			}
		}
		if !names["mcp_discover"] || !names["tool_search"] || n <= 3 && len(aliases) != 0 || n >= 4 && !reflect.DeepEqual(aliases, []string{selected.Alias}) {
			reject("fresh discovery/selection exposure changed")
			return
		}
		var result contract.ToolResult
		if n > 1 {
			last := q.Messages[len(q.Messages)-1]
			if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil {
				reject("fresh actual tool result missing")
				return
			}
		}
		switch n {
		case 1:
			last := q.Messages[len(q.Messages)-1]
			if last.Role != "user" || !strings.Contains(last.Content, selected.Server) || !strings.Contains(last.Content, selected.Alias) || !strings.Contains(last.Content, selected.CatalogDigest) || !strings.Contains(last.Content, selected.ToolDigest) {
				reject("explicit selected navigation not supplied")
				return
			}
			learnSSE(w, "contained-fresh", n, "tool_search", encode(map[string]any{"query": "exact inventory", "server": selected.Server, "limit": 1}), "")
		case 2:
			if result.OK || result.Code != "mcp_catalog_not_observed" {
				reject("fresh run inherited old catalog")
				return
			}
			learnSSE(w, "contained-fresh", n, "mcp_discover", encode(map[string]string{"server": selected.Server}), "")
		case 3:
			// ModelResult deliberately projects the full catalog to a bounded summary.
			var summary struct {
				Server        string
				Tools         int
				CatalogDigest string `json:"catalog_digest"`
			}
			if !result.OK || result.SHA256 != selected.CatalogDigest || json.Unmarshal(result.Data, &summary) != nil || summary.Server != selected.Server || summary.Tools != 1 || summary.CatalogDigest != selected.CatalogDigest {
				reject("actual fresh catalog differs from explicit navigation hint")
				return
			}
			learnSSE(w, "contained-fresh", n, "tool_search", encode(map[string]any{"query": "exact inventory", "server": selected.Server, "limit": 1}), "")
		case 4:
			var summary struct {
				Matches []struct{ Server, Name string }
			}
			if !result.OK || json.Unmarshal(result.Data, &summary) != nil || len(summary.Matches) != 1 || summary.Matches[0].Server != selected.Server || summary.Matches[0].Name != selected.Alias {
				reject("actual fresh selection not confirmed; no business proposal")
				return
			}
			// Full definition is not in model summary; the operator verifies the
			// cold current Journal below before separately approving this request.
			beforeBusiness = selected.Alias
			learnSSE(w, "contained-fresh", n, selected.Alias, json.RawMessage(`{}`), "")
		case 5:
			if beforeBusiness != selected.Alias || !result.OK || result.Preview != "LOCAL_FIXTURE_NEW:1" {
				reject("new sample was not actually returned once")
				return
			}
			learnSSE(w, "contained-fresh", n, "", nil, "实际本机新样本返回，外部正确性未证实。")
		default:
			reject("extra fresh provider request")
		}
	}))
	defer provider.Close()
	args, _ := json.Marshal([]string{"-u", "-c", containedMCPFixturePython})
	cfgFile := filepath.Join(home, "contained-fresh.yaml")
	cfgRaw := baseSignalConfig(provider.URL) + "\npolicy:\n  write: ask\n  exec: ask\nsandbox:\n  backend: docker\n  docker_image: " + image + "\nmcp:\n  servers:\n    - name: " + selected.Server + "\n      transport: stdio\n      containment: local_contained_stdio_v1\n      command: python3\n      args: " + string(args) + "\n      cwd: .\n      exposure: deferred\n      connect_policy: ask\n      call_policy: ask\n      startup_timeout: 15s\n      tool_timeout: 15s\n"
	if e = os.WriteFile(cfgFile, []byte(cfgRaw), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cfgFile, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	invoke := func(current bool, args ...string) (int, []byte) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = workspace
		h := coldHome
		if current {
			h = home
		}
		cmd.Env = []string{"HOME=" + h, "USERPROFILE=" + h, "YIFOLD_HOME=" + filepath.Join(h, ".yifold"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		if current {
			cmd.Env = append(cmd.Env, "YIFOLD_E2E_SIGNAL_KEY="+b90MCPAuth)
		} else {
			cmd.Env = append(cmd.Env, "AGENT_BASE_URL=invalid-current-fixture")
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, e := cmd.Output()
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		code := 0
		if e != nil {
			var x *exec.ExitError
			if !errors.As(e, &x) {
				t.Fatal(e)
			}
			code = x.ExitCode()
		}
		if bytes.Contains(out, []byte(b90MCPAuth)) || strings.Contains(stderr.String(), b90MCPAuth) {
			t.Fatal("synthetic credential leaked")
		}
		t.Logf("fresh actual CLI %s exit=%d", args[0], code)
		return code, out
	}
	action := func(command string, rest ...string) (int, []byte) {
		return invoke(true, append([]string{command, "--workspace", workspace, "--state-dir", state, "--config", cfgFile, "--json"}, rest...)...)
	}
	question := fmt.Sprintf("Explicitly selected accepted procedure navigation (historical only): server=%s alias=%s catalog=%s definition=%s. Use new independent local sample; fresh discovery and separate permission before business. No old approval reuse.", selected.Server, selected.Alias, selected.CatalogDigest, selected.ToolDigest)
	if code, _ := action("run", question); code != cli.ExitApproval || calls.Load() != 2 {
		t.Fatal("fresh first Ask absent", code)
	}
	svc := app.Service{}
	runs, e := svc.ListRuns(t.Context(), workspace, state, cfg)
	if e != nil || len(runs) != 1 || runs[0].ID == original.Projection.ID {
		t.Fatal("fresh Run scope not independent", e)
	}
	id := runs[0].ID
	cold := func() app.InspectResult {
		t.Helper()
		v, e := svc.Inspect(t.Context(), workspace, state, cfg, id, true)
		if e != nil || v.Projection.ID != id || v.Projection.WorkspaceHash != original.Projection.WorkspaceHash {
			t.Fatal("fresh current identity wrong", e)
		}
		return v
	}
	lifeArgs := []string{"mcp", "inspect-contained-run", string(id), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", original.Projection.WorkspaceHash, "--json"}
	learningArgs := []string{"skills", "review-learning-opportunities", string(id), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", original.Projection.WorkspaceHash, "--include-mcp", "--json"}
	life := func() app.ContainedMCPRunObservation {
		t.Helper()
		before := cold()
		n := calls.Load()
		c, raw := invoke(false, lifeArgs...)
		var v app.ContainedMCPRunObservation
		if c != cli.ExitOK || json.Unmarshal(raw, &v) != nil || v.RunID != id || calls.Load() != n || !reflect.DeepEqual(before.Events, cold().Events) {
			t.Fatal("fresh cold life changed state")
		}
		return v
	}
	first := cold()
	one := first.Projection.PendingApproval
	if one == nil || one.OperationID == selected.Discovery.OperationID || one.OperationID == selected.Business.OperationID {
		t.Fatal("fresh missing distinct discovery Ask")
	}
	if v := life(); v.Coverage != "partial" || len(v.Sessions) != 0 {
		t.Fatal("fresh pre-grant lifecycle fabricated")
	}
	noWrong := func(before app.InspectResult) {
		t.Helper()
		p := before.Projection.PendingApproval
		wrong := "sha256:" + strings.Repeat("f", 64)
		if wrong == p.Fingerprint {
			wrong = "sha256:" + strings.Repeat("e", 64)
		}
		n := calls.Load()
		if c, _ := action("resume", string(id), "--approve", wrong); c != cli.ExitFailed || calls.Load() != n || !reflect.DeepEqual(before.Events, cold().Events) {
			t.Fatal("wrong fresh grant dispatched")
		}
	}
	noWrong(first)
	if c, _ := action("resume", string(id), "--approve", one.Fingerprint); c != cli.ExitApproval || calls.Load() != 4 {
		t.Fatal("fresh business Ask missing", c)
	}
	second := cold()
	two := second.Projection.PendingApproval
	if two == nil || two.OperationID == one.OperationID || two.OperationID == selected.Discovery.OperationID || two.OperationID == selected.Business.OperationID {
		t.Fatal("fresh business distinct permission missing")
	}
	if v := life(); v.Coverage != "partial" || len(v.Sessions) != 1 || v.Sessions[0].Cleanup == nil || len(v.Sessions[0].RunningFacts) != 1 || v.Sessions[0].RunningFacts[0].Operation.OperationID != one.OperationID {
		t.Fatal("business before fresh grant or missing discovery closure")
	}
	// Explicit operator-side comparison against the exact *fresh* durable catalog
	// and selected declaration before any business approval. Model only saw summaries.
	var discoveryData, exposureData json.RawMessage
	for _, ev := range second.Events {
		if ev.Type != domain.EventOperationSucceeded {
			continue
		}
		var q struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		if json.Unmarshal(ev.Payload, &q) != nil {
			t.Fatal("fresh terminal malformed")
		}
		switch q.ToolName {
		case "mcp_discover":
			if discoveryData != nil || ev.OperationID == nil || *ev.OperationID != one.OperationID || !q.Result.OK || q.Result.SHA256 != selected.CatalogDigest {
				t.Fatal("fresh discovered result not exact")
			}
			discoveryData = q.Result.Data
		case "tool_search":
			if exposureData != nil || !q.Result.OK {
				t.Fatal("fresh exposure result not exact")
			}
			exposureData = q.Result.Data
		}
	}
	selection, e := mcpclient.ReadHistoricalSelection(discoveryData, exposureData)
	if e != nil || selection.Server != selected.Server || selection.Alias != selected.Alias || selection.CatalogDigest != selected.CatalogDigest || selection.ToolDigest != selected.ToolDigest {
		t.Fatal("fresh definition drift; operator cannot approve")
	}
	noWrong(second)
	if c, _ := action("resume", string(id), "--approve", two.Fingerprint); c != cli.ExitOK || calls.Load() != 5 {
		t.Fatal("fresh actual business failed", c)
	}
	terminal := cold()
	freshLife := life()
	c, raw := invoke(false, learningArgs...)
	var freshLearning app.SkillLearningReview
	if c != cli.ExitOK || json.Unmarshal(raw, &freshLearning) != nil || !containedLearningMatchB96(freshLearning, freshLife, terminal, image) || !reflect.DeepEqual(terminal.Events, cold().Events) {
		t.Fatal("fresh terminal original evidence not exactly paired", c)
	}
	newSelected := freshLearning.MCPLearning.Observations[0]
	if newSelected.ObservationDigest == selected.ObservationDigest || newSelected.Discovery.OperationID != one.OperationID || newSelected.Business.OperationID != two.OperationID || newSelected.Server != selected.Server || newSelected.Alias != selected.Alias || newSelected.CatalogDigest != selected.CatalogDigest || newSelected.ToolDigest != selected.ToolDigest || newSelected.Business.ResultSHA256 == selected.Business.ResultSHA256 {
		t.Fatal("new actual sample or exact navigation identity not proved")
	}
	for _, fresh := range freshLife.Sessions {
		for _, old := range originalLife.Sessions {
			if fresh.SessionDigest == old.SessionDigest {
				t.Fatal("fresh result reused historical physical session")
			}
		}
	}
	if calls.Load() != 5 {
		t.Fatal("unexpected fresh model requests")
	}
}
