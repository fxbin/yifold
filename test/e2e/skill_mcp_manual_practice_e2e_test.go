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
	"strings"
	"sync"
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

const mcpManualSampleB96 = "manual-practice-independent-input"

func proveMCPManualAuthorPracticeB96(t *testing.T, binary, home, workspace, sourceState string, original app.InspectResult, o app.SkillMCPLearningObservation, oldAuthorState, oldAuthorConfig string, oldProof app.WorkspaceSkillCandidateSourceReview, rpc *b90MCPFixture, mcpURL string) {
	t.Helper()
	ctx := t.Context()
	svc := app.Service{}
	oldCfg, e := config.Load(oldAuthorConfig, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	oldScope := app.TaskScope{Workspace: workspace, StateDir: oldAuthorState, Config: oldCfg}
	oldQ := app.WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: oldProof.WorkspaceSkillCandidateInstallSelection, SourceTaskID: oldProof.Source.TaskID, SourceTaskRevision: oldProof.Source.TaskRevision, SourceCriterionID: oldProof.Source.CriterionID}
	oldTask, e := svc.GetTask(ctx, oldScope, oldProof.Source.TaskID)
	if e != nil {
		t.Fatal(e)
	}
	oldPath := filepath.Join(workspace, "candidate-skill", oldProof.Name, "SKILL.md")
	oldRaw, e := os.ReadFile(oldPath)
	if e != nil || goalMemorySHA(string(oldRaw)) != oldProof.SkillSHA256 {
		t.Fatal("original accepted candidate missing", e)
	}
	oldInfo, e := os.Lstat(oldPath)
	if e != nil {
		t.Fatal(e)
	}
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	authorState := physical()
	p := &mcpAuthorProviderB95{t: t, manual: true}
	endpoint := httptest.NewServer(http.HandlerFunc(p.serve))
	defer endpoint.Close()
	authorCfg := filepath.Join(physical(), "manual-author.yaml")
	authorConfig := baseSignalConfig(endpoint.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: " + p.checkID() + "\n      argv: [./" + p.verifier() + "]\n      cwd: .\n"
	if e = os.WriteFile(authorCfg, []byte(authorConfig), 0600); e != nil {
		t.Fatal(e)
	}
	verifier := "#!/bin/sh\nset -eu\nf=" + p.path() + "\n[ -f \"$f\" ] && [ ! -L \"$f\" ] && [ ! -x \"$f\" ]\nfor v in '" + o.Server + "' '" + o.Alias + "' '" + o.CatalogDigest + "' '" + o.ToolDigest + "' 'fresh discovery' 'separate business approval' 'stop on unknown' 'disable-model-invocation: true' 'user-invocable: true'; do /usr/bin/grep -Fq -- \"$v\" \"$f\"; done\n! /usr/bin/grep -Fq -- 'synthetic-sample' \"$f\"\n"
	if e = os.WriteFile(filepath.Join(workspace, p.verifier()), []byte(verifier), 0700); e != nil {
		t.Fatal(e)
	}
	run := func(dir, envHome string, args ...string) (int, []byte) {
		t.Helper()
		cctx, cancel := context.WithTimeout(ctx, 35*time.Second)
		defer cancel()
		c := exec.CommandContext(cctx, binary, args...)
		c.Dir = dir
		c.Env = []string{"HOME=" + envHome, "USERPROFILE=" + envHome, "XDG_CONFIG_HOME=" + filepath.Join(envHome, "config"), "XDG_STATE_HOME=" + filepath.Join(envHome, "state"), "PATH=/usr/bin:/bin", "LC_ALL=C", "YIFOLD_E2E_SIGNAL_KEY=" + b90MCPAuth}
		var stderr bytes.Buffer
		c.Stderr = &stderr
		out, err := c.Output()
		code := 0
		if err != nil {
			var x *exec.ExitError
			if !errors.As(err, &x) {
				t.Fatal(err)
			}
			code = x.ExitCode()
		}
		if cctx.Err() != nil || strings.Contains(string(out)+stderr.String(), b90MCPAuth) {
			t.Fatal("isolated process failed or leaked fixture credential")
		}
		if code != 0 && len(out) == 0 {
			t.Logf("isolated %v exit=%d", args[:2], code)
		}
		return code, out
	}
	draftArgs := []string{"skills", "review-mcp-author-draft", string(original.Projection.ID), "--workspace", workspace, "--source-state-dir", sourceState, "--state-dir", authorState, "--config", authorCfg, "--expect-workspace-hash", original.Projection.WorkspaceHash, "--mcp-observation-digest", o.ObservationDigest, "--candidate-name", p.name(), "--check-id", p.checkID(), "--max-model-requests", "4", "--json"}
	runDraft := func(args ...string) (int, []byte) { return run(workspace, home, args...) }
	var draft struct {
		ReviewDigest  string             `json:"review_digest"`
		CandidatePath string             `json:"candidate_path"`
		Definition    app.TaskDefinition `json:"task_definition"`
		ReviewOnly    bool               `json:"review_only"`
	}
	code, raw := runDraft(draftArgs...)
	if code != 0 || json.Unmarshal(raw, &draft) != nil || !draft.ReviewOnly || draft.CandidatePath != p.path() || draft.ReviewDigest == "" {
		t.Fatal("new separate manual draft not available", code)
	}
	p.bind(draft.Definition, o)
	proveMCPAuthorTaskCreationE2E(t, taskCLI{binary, workspace, authorState, authorCfg}, draftArgs, draft.ReviewDigest, draft.Definition, runDraft, p)
	proof := p.proof
	if proof.Name != p.name() || proof.Source.TaskID == oldProof.Source.TaskID || proof.SkillSHA256 == oldProof.SkillSHA256 || proof.PackageDigest == oldProof.PackageDigest {
		t.Fatal("manual package isn't a distinct original accepted candidate")
	}
	manualRaw, e := os.ReadFile(filepath.Join(workspace, p.path()))
	if e != nil || goalMemorySHA(string(manualRaw)) != proof.SkillSHA256 || !bytes.Contains(manualRaw, []byte("disable-model-invocation: true\nuser-invocable: true\n")) {
		t.Fatal("manual package metadata/bytes wrong", e)
	}

	// A fresh workspace, state, model and independent input on the same literal configured MCP endpoint. The catalog identity binds the endpoint, so an endpoint change is not equal navigation. Both
	// installation/enable and the subsequent actual connection/business decisions
	// are explicit; old Task acceptance does not grant any of the latter.
	dstHome, dstWS, dstState := physical(), physical(), physical()
	base := rpc.snapshot()
	if base.Business != 2 {
		t.Fatal("expected original and existing second independent samples")
	}
	rpc.mu.Lock()
	rpc.manualSample = mcpManualSampleB96
	rpc.manualCount = base.Business + 1
	rpc.mu.Unlock()
	model := &mcpManualPracticeProviderB96{t: t, rpc: rpc, name: p.name(), sha: proof.SkillSHA256, observation: o, base: base}
	provider := httptest.NewServer(http.HandlerFunc(model.serve))
	defer provider.Close()
	cfgPath := filepath.Join(dstHome, ".yifold", "config.yaml")
	if e = os.Mkdir(filepath.Dir(cfgPath), 0700); e != nil {
		t.Fatal(e)
	}
	cfgBody := baseSignalConfig(provider.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nmcp:\n  max_search_results: 1\n  servers:\n    - name: " + b90MCPName + "\n      transport: streamable-http\n      url: " + mcpURL + "\n      description: exact inventory fixture catalog\n      exposure: deferred\n      connect_policy: ask\n      call_policy: ask\n      deny_tools: [denied_inventory]\n      tool_exposure:\n        hidden_inventory: hidden\n"
	if e = os.WriteFile(cfgPath, []byte(cfgBody), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cfgPath, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	management := func(want int, args ...string) []byte {
		t.Helper()
		c, x := run(dstWS, dstHome, args...)
		if c != want || want != 0 && len(x) != 0 {
			t.Fatalf("management %v exit=%d want=%d", args[:2], c, want)
		}
		return x
	}
	reviewPath := filepath.Join(dstHome, "manual-original.json")
	proofBytes, e := json.Marshal(proof)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(reviewPath, proofBytes, 0600); e != nil {
		t.Fatal(e)
	}
	install := []string{"skills", "install-accepted-transfer", reviewPath, "--confirm-package-digest", proof.PackageDigest, "--source-workspace", workspace, "--source-state-dir", authorState, "--workspace", dstWS, "--state-dir", dstState, "--config", cfgPath, "--json"}
	wrong := append([]string{}, install...)
	wrong[4] = "sha256:" + strings.Repeat("f", 64)
	management(cli.ExitFailed, wrong...)
	installed := filepath.Join(dstWS, ".agent", "skills", proof.Name)
	if _, e = os.Lstat(installed); !os.IsNotExist(e) {
		t.Fatal("invalid transfer published")
	}
	var receipt app.AcceptedTransferredSkillInstallReceipt
	if json.Unmarshal(management(0, install...), &receipt) != nil || !receipt.Disabled || receipt.PackageDigest != proof.PackageDigest || !reflect.DeepEqual(receipt.OriginalSource, proof.Source) {
		t.Fatal("exact disabled transfer proof missing")
	}
	marker := filepath.Join(installed, ".yifold-disabled")
	if fi, e := os.Lstat(marker); e != nil || !fi.Mode().IsRegular() || fi.Size() != 0 {
		t.Fatal("new package not disabled", e)
	}
	copyRaw, e := os.ReadFile(filepath.Join(installed, "SKILL.md"))
	if e != nil || !bytes.Equal(copyRaw, manualRaw) {
		t.Fatal("transfer differed from source", e)
	}
	checkDisabled := func(want bool) {
		t.Helper()
		var v struct {
			Disabled      bool   `json:"disabled"`
			PackageDigest string `json:"package_digest"`
		}
		if json.Unmarshal(management(0, "skills", "status-reviewed", proof.Name, "--workspace", dstWS, "--json"), &v) != nil || v.Disabled != want || v.PackageDigest != proof.PackageDigest {
			t.Fatal("exact marker state not reflected")
		}
	}
	checkDisabled(true)
	management(0, "skills", "enable-reviewed", proof.Name, "--workspace", dstWS, "--expect-package-digest", proof.PackageDigest, "--json")
	if _, e = os.Lstat(marker); !os.IsNotExist(e) {
		t.Fatal("explicit enable missing", e)
	}
	checkDisabled(false)
	if rpc.snapshot() != base || model.count() != 0 {
		t.Fatal("install/enable implicitly used provider or MCP")
	}
	action := func(name string, rest ...string) int {
		t.Helper()
		args := []string{name, "--workspace", dstWS, "--state-dir", dstState, "--config", cfgPath, "--json"}
		c, _ := run(dstWS, dstHome, append(args, rest...)...)
		return c
	}
	if c := action("run", "$"+proof.Name+" Explicitly choose the approved procedure; independently look up "+mcpManualSampleB96+"."); c != cli.ExitApproval {
		t.Fatal("new explicit selected skill and discovery Ask absent", c)
	}
	ids, e := svc.ListRuns(ctx, dstWS, dstState, cfg)
	if e != nil || len(ids) != 1 || ids[0].ID == original.Projection.ID {
		t.Fatal("fresh standalone original run missing", e)
	}
	id := ids[0].ID
	read := func() app.InspectResult {
		t.Helper()
		v, e := svc.Inspect(ctx, dstWS, dstState, cfg, id, true)
		if e != nil || v.Projection.ID != id {
			t.Fatal("fresh cold run missing", e)
		}
		return v
	}
	a := read()
	one := a.Projection.PendingApproval
	if one == nil || model.count() != 3 || rpc.snapshot() != base {
		t.Fatal("fresh discovery before approval")
	}
	// Check exact old reviewed package is really loaded once into a durable
	// ToolResult, followed by the independent unobserved-search fact.
	loads, appends := 0, 0
	var loadOp domain.OperationID
	for _, ev := range a.Events {
		if ev.Type != domain.EventOperationSucceeded {
			continue
		}
		var v struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		if json.Unmarshal(ev.Payload, &v) != nil {
			t.Fatal("bad operation")
		}
		if v.ToolName == "skill" {
			var material contract.SkillContent
			if !v.Result.OK || json.Unmarshal(v.Result.Data, &material) != nil || material.Name != proof.Name || material.SHA256 != proof.SkillSHA256 || material.Scope != "workspace" || ev.OperationID == nil {
				t.Fatal("actual selected skill proof mismatch")
			}
			loads++
			loadOp = *ev.OperationID
		}
	}
	for _, ev := range a.Events {
		if ev.Type == domain.EventToolResultAppended && ev.OperationID != nil && *ev.OperationID == loadOp {
			appends++
		}
	}
	if loads != 1 || appends != 1 {
		t.Fatal("original exact unique skill load not durable")
	}
	if c := action("resume", string(id), "--approve", "sha256:"+strings.Repeat("e", 64)); c != cli.ExitFailed || rpc.snapshot() != base || model.count() != 3 {
		t.Fatal("wrong new connection approval dispatched", c)
	}
	if c := action("resume", string(id), "--approve", one.Fingerprint); c != cli.ExitApproval {
		t.Fatal("new separate business Ask absent", c)
	}
	b := read()
	two := b.Projection.PendingApproval
	mid := rpc.snapshot()
	if two == nil || two.OperationID == one.OperationID || mid.Initialize != base.Initialize+1 || mid.Business != base.Business || model.count() != 5 {
		t.Fatal("new business before its own grant")
	}
	// The model sees summaries only. Compare the exact current Journal
	// catalog and selected definition before the separate user grant.
	var discovery, exposure json.RawMessage
	for _, ev := range b.Events {
		if ev.Type != domain.EventOperationSucceeded {
			continue
		}
		var q struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		if json.Unmarshal(ev.Payload, &q) != nil {
			t.Fatal("malformed original tool result")
		}
		switch q.ToolName {
		case "mcp_discover":
			if ev.OperationID == nil || *ev.OperationID != one.OperationID || !q.Result.OK || discovery != nil {
				t.Fatal("wrong fresh discovery")
			}
			discovery = q.Result.Data
		case "tool_search":
			if exposure != nil || !q.Result.OK {
				t.Fatal("wrong fresh exposure")
			}
			exposure = q.Result.Data
		}
	}
	sel, e := mcpclient.ReadHistoricalSelection(discovery, exposure)
	if e != nil || sel.Server != o.Server || sel.Alias != o.Alias || sel.CatalogDigest != o.CatalogDigest || sel.ToolDigest != o.ToolDigest {
		t.Fatal("fresh actual definition drift; grant refused", e)
	}
	if c := action("resume", string(id), "--approve", two.Fingerprint); c != cli.ExitOK {
		t.Fatal("new business did not complete", c)
	}
	end := rpc.snapshot()
	final := read()
	if end.Business != base.Business+1 || end.Initialize != base.Initialize+2 || end.List != base.List+2 || model.count() != 6 || final.Projection.State != domain.RunCompleted {
		t.Fatal("fresh expected single actual input not proved", end)
	}
	if c := action("resume", string(id), "--approve", two.Fingerprint); c != cli.ExitFailed || rpc.snapshot() != end || model.count() != 6 {
		t.Fatal("repeat dispatched", c)
	}
	// Old candidate and exact original accepted-source proof remain untouched.
	after, e := svc.ReviewWorkspaceSkillCandidateSource(ctx, oldScope, oldQ)
	if e != nil || !reflect.DeepEqual(after, oldProof) {
		t.Fatal("old accepted provenance changed", e)
	}
	oldTaskAfter, e := svc.GetTask(ctx, oldScope, oldProof.Source.TaskID)
	if e != nil || !reflect.DeepEqual(oldTaskAfter, oldTask) {
		t.Fatal("old Task changed", e)
	}
	rawAfter, e := os.ReadFile(oldPath)
	now, e2 := os.Lstat(oldPath)
	if e != nil || e2 != nil || !bytes.Equal(rawAfter, oldRaw) || !os.SameFile(oldInfo, now) {
		t.Fatal("original accepted package changed", e, e2)
	}
	sourceCfg, e := config.Load(filepath.Join(home, "fixture.yaml"), config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	originalAfter, e := svc.Inspect(ctx, workspace, sourceState, sourceCfg, original.Projection.ID, true)
	if e != nil || !reflect.DeepEqual(originalAfter.Events, original.Events) {
		t.Fatal("original source journal changed", e)
	}
	t.Logf("manual candidate %s independent accepted source, explicit disabled transfer and enable; new standalone actual unique skill read, unobserved search then two independently approved operations, one new local input, six physical local model substitutes; old accepted Task and original source unchanged", proof.Name)
}

type mcpManualPracticeProviderB96 struct {
	t           *testing.T
	mu          sync.Mutex
	rpc         *b90MCPFixture
	name, sha   string
	observation app.SkillMCPLearningObservation
	base        b90MCPCounts
	calls       int
}

func (m *mcpManualPracticeProviderB96) count() int { m.mu.Lock(); defer m.mu.Unlock(); return m.calls }
func (m *mcpManualPracticeProviderB96) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fail := func(v string) { m.t.Error(v); w.WriteHeader(400) }
	var in struct {
		Model    string
		Messages []ports.Message
		Tools    []struct {
			Function struct {
				Name        string
				Description string
				Parameters  json.RawMessage
			}
		}
	}
	if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer "+b90MCPAuth || json.NewDecoder(r.Body).Decode(&in) != nil || in.Model != "signal-model" || len(in.Messages) == 0 {
		fail("unexpected manual practice provider call")
		return
	}
	m.calls++
	n := m.calls
	tools := map[string]string{}
	var aliases []string
	for _, q := range in.Tools {
		tools[q.Function.Name] = q.Function.Description
		if strings.HasPrefix(q.Function.Name, "mcp__") {
			aliases = append(aliases, q.Function.Name)
		}
	}
	if n <= 4 && len(aliases) != 0 || n >= 5 && !reflect.DeepEqual(aliases, []string{m.observation.Alias}) {
		fail("manual practice inherited alias")
		return
	}
	var last contract.ToolResult
	if n > 1 {
		msg := in.Messages[len(in.Messages)-1]
		if msg.Role != "tool" || json.Unmarshal([]byte(msg.Content), &last) != nil {
			fail("actual previous step absent")
			return
		}
	}
	if n >= 2 {
		found := 0
		for _, msg := range in.Messages {
			if msg.Role != "user" || !strings.HasPrefix(msg.Content, "以下技能说明来自此前已成功写入 Journal 的外部内容快照。") {
				continue
			}
			_, body, ok := strings.Cut(msg.Content, "\n")
			var xs []contract.SkillContent
			if !ok || json.Unmarshal([]byte(body), &xs) != nil {
				fail("bad frozen skill materials")
				return
			}
			for _, x := range xs {
				if x.Name == m.name && x.SHA256 == m.sha && strings.Contains(x.Instructions, "separate business approval") {
					found++
				}
			}
		}
		if found != 1 {
			fail("manual material not exact once in model context")
			return
		}
	}
	counts := m.rpc.snapshot()
	switch n {
	case 1:
		if counts != m.base || !strings.Contains(tools["skill"], m.name) || !strings.Contains(in.Messages[len(in.Messages)-1].Content, "$"+m.name) {
			fail("missing explicit manual selection")
			return
		}
		learnSSE(w, "manual-practice", n, "skill", encode(map[string]string{"name": m.name}), "")
	case 2:
		if !last.OK || counts != m.base {
			fail("manual skill body not exact")
			return
		}
		learnSSE(w, "manual-practice", n, "tool_search", encode(map[string]any{"query": "inventory", "server": m.observation.Server, "limit": 1}), "")
	case 3:
		if last.OK || last.Code != "mcp_catalog_not_observed" || counts != m.base {
			fail("unexpected inherited catalog")
			return
		}
		learnSSE(w, "manual-practice", n, "mcp_discover", encode(map[string]string{"server": m.observation.Server}), "")
	case 4:
		var x struct {
			Server        string
			Tools         int
			CatalogDigest string `json:"catalog_digest"`
		}
		if !last.OK || json.Unmarshal(last.Data, &x) != nil || x.Server != m.observation.Server || x.CatalogDigest != m.observation.CatalogDigest || x.Tools != 3 || last.SHA256 != m.observation.CatalogDigest || counts.Initialize != m.base.Initialize+1 || counts.Business != m.base.Business {
			fail("new catalog not physically verified; actual catalog=" + x.CatalogDigest + " expected=" + m.observation.CatalogDigest)
			return
		}
		learnSSE(w, "manual-practice", n, "tool_search", encode(map[string]any{"query": "exact inventory", "server": m.observation.Server, "limit": 1}), "")
	case 5:
		var x struct {
			Matches []struct{ Server, Name string }
		}
		if !last.OK || json.Unmarshal(last.Data, &x) != nil || len(x.Matches) != 1 || x.Matches[0].Server != m.observation.Server || x.Matches[0].Name != m.observation.Alias || counts.Business != m.base.Business {
			fail("new selected summary not independently observed")
			return
		}
		learnSSE(w, "manual-practice", n, m.observation.Alias, encode(map[string]string{"lookup": mcpManualSampleB96}), "")
	case 6:
		if !last.OK || counts.Business != m.base.Business+1 || !strings.Contains(string(last.Data)+last.Preview, b90MCPResult) {
			fail("fresh actual new response missing")
			return
		}
		learnSSE(w, "manual-practice", n, "", nil, "已观察独立本机练习返回，不代表外部业务验收。")
	default:
		fail("extra new model request")
	}
}
