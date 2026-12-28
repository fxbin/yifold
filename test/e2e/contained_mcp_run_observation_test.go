//go:build e2e && (darwin || linux)

// B95 ignored, uncompiled fixture draft. Genuine CLI + local Docker worker +
// loopback provider surrogate only; old binary may be used for actual RED.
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
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const containedMCPFixturePython = `import sys,json,os
calls=0
for line in sys.stdin:
    q=json.loads(line)
    if 'id' not in q: continue
    method=q['method'];r={'jsonrpc':'2.0','id':q['id']}
    if method=='initialize':
        r['result']={'protocolVersion':q['params']['protocolVersion'],'capabilities':{'tools':{}},'serverInfo':{'name':'B95-local','version':'1'}}
    elif method=='tools/list':
        r['result']={'tools':[{'name':'inventory_lookup','description':'exact inventory fixture','inputSchema':{'type':'object','additionalProperties':False}}]}
    elif method=='tools/call':
        assert q['params']['name']=='inventory_lookup' and q['params']['arguments']=={}
        assert 'YIFOLD_E2E_SIGNAL_KEY' not in os.environ
        calls+=1
        with open('/workspace/sample.txt') as f: value=f.read().strip()
        r['result']={'content':[{'type':'text','text':value+':'+str(calls)}]}
    else:r['error']={'code':-32601,'message':'unsupported fixture method'}
    print(json.dumps(r),flush=True)
`

func TestContainedMCPRunOriginalLifecycleActualCLI(t *testing.T) {
	image := os.Getenv("YIFOLD_CONTAINED_MCP_TEST_IMAGE")
	if image == "" {
		t.Skip("explicit already-local immutable Python fixture image required")
	}
	binary := buildYiFoldBinary(t)
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	home, workspace, state, coldHome := physical(), physical(), physical(), physical()
	if e := os.WriteFile(filepath.Join(workspace, "sample.txt"), []byte("LOCAL_FIXTURE\n"), 0600); e != nil {
		t.Fatal(e)
	}
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reject := func(v string) { t.Error(v); w.WriteHeader(400) }
		var q struct {
			Model    string
			Stream   bool
			Messages []ports.Message
			Tools    []struct {
				Function struct {
					Name       string
					Parameters json.RawMessage
				}
			}
		}
		raw := http.MaxBytesReader(w, r.Body, 1<<20)
		defer raw.Close()
		if !b90MCPLocal(r) || r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer "+b90MCPAuth || json.NewDecoder(raw).Decode(&q) != nil || q.Model != "signal-model" || !q.Stream || len(q.Messages) == 0 {
			reject("wrong synthetic model request")
			return
		}
		// Neither the provider wire messages nor their JSON structures may include
		// the new host-only observation fields or actual host fixture paths.
		msg, _ := json.Marshal(q.Messages)
		if bytes.Contains(msg, []byte("contained_mcp_lifecycle_observation")) || bytes.Contains(msg, []byte("prestart_inspection_sha256")) || bytes.Contains(msg, []byte("session_digest")) {
			reject("host-only metadata leaked to model")
			return
		}
		n := int(calls.Add(1))
		names := map[string]bool{}
		for _, tool := range q.Tools {
			names[tool.Function.Name] = true
		}
		if !names["mcp_discover"] || !names["tool_search"] || n <= 3 && names[b90MCPAlias()] || n >= 4 && !names[b90MCPAlias()] {
			reject("wrong original MCP exposure")
			return
		}
		var result contract.ToolResult
		if n > 1 {
			last := q.Messages[len(q.Messages)-1]
			if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil {
				reject("original tool result missing")
				return
			}
		}
		switch n {
		case 1:
			learnSSE(w, "contained-local", n, "tool_search", encode(map[string]any{"query": "exact inventory", "server": b90MCPName, "limit": 1}), "")
		case 2:
			if result.OK || result.Code != "mcp_catalog_not_observed" {
				reject("unexpected initial directory")
				return
			}
			learnSSE(w, "contained-local", n, "mcp_discover", encode(map[string]string{"server": b90MCPName}), "")
		case 3:
			if !result.OK {
				reject("actual discover failed")
				return
			}
			learnSSE(w, "contained-local", n, "tool_search", encode(map[string]any{"query": "exact inventory", "server": b90MCPName, "limit": 1}), "")
		case 4:
			if !result.OK {
				reject("actual selection failed")
				return
			}
			learnSSE(w, "contained-local", n, b90MCPAlias(), json.RawMessage(`{}`), "")
		case 5:
			if !result.OK || result.Preview != "LOCAL_FIXTURE:1" {
				reject("actual business not exactly once")
				return
			}
			learnSSE(w, "contained-local", n, "", nil, "实际本机查询已返回，未验证外部事实。")
		default:
			reject("extra provider request")
		}
	}))
	defer provider.Close()
	args, _ := json.Marshal([]string{"-u", "-c", containedMCPFixturePython})
	cfgFile := filepath.Join(home, "fixture.yaml")
	rawCfg := baseSignalConfig(provider.URL) + "\npolicy:\n  write: ask\n  exec: ask\nsandbox:\n  backend: docker\n  docker_image: " + image + "\nmcp:\n  servers:\n    - name: " + b90MCPName + "\n      transport: stdio\n      containment: local_contained_stdio_v1\n      command: python3\n      args: " + string(args) + "\n      cwd: .\n      exposure: deferred\n      connect_policy: ask\n      call_policy: ask\n      startup_timeout: 15s\n      tool_timeout: 15s\n"
	if e := os.WriteFile(cfgFile, []byte(rawCfg), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cfgFile, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	invoke := func(envHome string, current bool, args ...string) (int, []byte) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, binary, args...)
		c.Dir = workspace
		c.Env = []string{"HOME=" + envHome, "USERPROFILE=" + envHome, "YIFOLD_HOME=" + filepath.Join(envHome, ".yifold"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		if current {
			c.Env = append(c.Env, "YIFOLD_E2E_SIGNAL_KEY="+b90MCPAuth)
		} else {
			c.Env = append(c.Env, "AGENT_BASE_URL=invalid-current-fixture")
		}
		var stderr bytes.Buffer
		c.Stderr = &stderr
		out, e := c.Output()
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
			t.Fatal("fixture credential leaked")
		}
		t.Logf("actual CLI %s exit=%d", args[0], code)
		if code != 0 && strings.Contains(stderr.String(), "contained_mcp_lifecycle_observation") {
			t.Logf("actual contained terminal field rejection: %s", stderr.String())
		}
		return code, out
	}
	action := func(command string, rest ...string) (int, []byte) {
		return invoke(home, true, append([]string{command, "--workspace", workspace, "--state-dir", state, "--config", cfgFile, "--json"}, rest...)...)
	}
	code, _ := action("run", "Find the configured local capability and ask before an exact synthetic lookup.")
	if code != cli.ExitApproval || calls.Load() != 2 {
		t.Fatal("first actual discover approval missing", code)
	}
	service := app.Service{}
	runs, e := service.ListRuns(t.Context(), workspace, state, cfg)
	if e != nil || len(runs) != 1 {
		t.Fatal("wrong original Run", e)
	}
	id := runs[0].ID
	cold := func() app.InspectResult {
		v, e := service.Inspect(t.Context(), workspace, state, cfg, id, true)
		if e != nil || v.Projection.ID != id {
			t.Fatal("original cold inspect", e)
		}
		return v
	}
	first := cold()
	if first.Projection.PendingApproval == nil {
		t.Fatal("original first Ask missing")
	}
	inspectArgs := []string{"mcp", "inspect-contained-run", string(id), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", first.Projection.WorkspaceHash, "--json"}
	review := func() app.ContainedMCPRunObservation {
		t.Helper()
		before := cold()
		n := calls.Load()
		code, raw := invoke(coldHome, false, inspectArgs...)
		if code != cli.ExitOK || calls.Load() != n || !reflect.DeepEqual(before.Events, cold().Events) {
			t.Fatal("cold read was not exact or attempted current model", code)
		}
		var v app.ContainedMCPRunObservation
		if json.Unmarshal(raw, &v) != nil || v.RunID != id || !v.ReviewOnly || v.ReuseAuthority || !v.ExternalEffectsNotVerified || !v.AcceptanceNotEvaluated {
			t.Fatal("cold historical receipt wrong")
		}
		if bytes.Contains(raw, []byte(workspace)) || bytes.Contains(raw, []byte(state)) || bytes.Contains(raw, []byte("LOCAL_FIXTURE")) {
			t.Fatal("cold summary leaked raw material/path")
		}
		return v
	}
	// Actual old-B94 RED: old exact CLI command absent (exit2), while legitimate
	// original approvals and old hidden close count exist. Before production GO
	// capture that original old run separately, don't treat a compile failure as RED.
	if v := review(); v.Coverage != "partial" || len(v.Sessions) != 0 {
		t.Fatal("pending first Ask gained observed session")
	}
	wrong := "sha256:" + strings.Repeat("f", 64)
	if code, _ = action("resume", string(id), "--approve", wrong); code != cli.ExitFailed || calls.Load() != 2 || !reflect.DeepEqual(cold().Events, first.Events) {
		t.Fatal("wrong original proof dispatched")
	}
	if code, _ = action("resume", string(id), "--approve", first.Projection.PendingApproval.Fingerprint); code != cli.ExitApproval || calls.Load() != 4 {
		t.Fatal("second original business approval missing", code)
	}
	second := cold()
	if second.Projection.PendingApproval == nil || second.Projection.PendingApproval.OperationID == first.Projection.PendingApproval.OperationID {
		t.Fatal("distinct original approval missing")
	}
	pending := review()
	if pending.Coverage != "partial" || len(pending.Sessions) != 1 || pending.Sessions[0].Cleanup == nil || pending.Sessions[0].Status != "reaped_observed" || len(pending.Sessions[0].RunningFacts) != 1 || pending.Sessions[0].RunningFacts[0].Operation.OperationID != first.Projection.PendingApproval.OperationID {
		t.Fatal("missing original discovery+hidden cleanup paired proof")
	}
	if code, _ = action("resume", string(id), "--approve", second.Projection.PendingApproval.Fingerprint); code != cli.ExitOK || calls.Load() != 5 {
		t.Fatal("original business result not actual", code)
	}
	terminal := cold()
	if terminal.Projection.State != domain.RunCompleted {
		t.Fatal("original standalone run not completed")
	}
	got := review()
	if got.Coverage != "complete" || got.Status != "observed" || len(got.Sessions) != 2 || got.Sessions[0].SessionDigest == got.Sessions[1].SessionDigest {
		t.Fatal("original two session histories not distinct")
	}
	foundDiscover, foundBusiness := false, false
	for _, s := range got.Sessions {
		if s.Status != "reaped_observed" || s.Cleanup == nil || len(s.RunningFacts) != 1 || s.ImageID != image || !contract.ValidContainedMCPLifecycleDigest(s.TerminalInspectionSHA256) {
			t.Fatal("original exact contained session close missing")
		}
		r := s.RunningFacts[0].Operation
		foundDiscover = foundDiscover || r.OperationID == first.Projection.PendingApproval.OperationID
		foundBusiness = foundBusiness || r.OperationID == second.Projection.PendingApproval.OperationID
	}
	if !foundDiscover || !foundBusiness {
		t.Fatal("wrong original operation binding")
	}
	// Explicit original cold scope only, no config or duplicate authority fields.
	wrongHash := append([]string(nil), inspectArgs...)
	wrongHash[len(wrongHash)-2] = "sha256:" + strings.Repeat("e", 64)
	for _, tc := range []struct {
		args []string
		code int
	}{
		{wrongHash, cli.ExitFailed},
		{append(append([]string(nil), inspectArgs...), "--workspace", workspace), cli.ExitUsage},
		{append(append([]string(nil), inspectArgs...), "--config", cfgFile), cli.ExitUsage},
		{append(append([]string(nil), inspectArgs...), "--json"), cli.ExitUsage},
	} {
		code, raw := invoke(coldHome, false, tc.args...)
		if code != tc.code || len(bytes.TrimSpace(raw)) != 0 || calls.Load() != 5 || !reflect.DeepEqual(terminal.Events, cold().Events) {
			t.Fatal("original cold scope negative changed or leaked", code, tc.code)
		}
	}
	observedTerminals := 0
	for _, event := range terminal.Events {
		if event.Type == domain.EventToolResultAppended && bytes.Contains(event.Payload, []byte("contained_mcp_lifecycle_observation")) {
			t.Fatal("host observation entered ordinary ToolResultAppended")
		}
		if event.Type == domain.EventOperationSucceeded {
			var q struct {
				ToolName    string                                     `json:"tool_name"`
				Result      json.RawMessage                            `json:"result"`
				Observation *contract.ContainedMCPLifecycleObservation `json:"contained_mcp_lifecycle_observation"`
			}
			if json.Unmarshal(event.Payload, &q) != nil {
				t.Fatal("invalid actual operation")
			}
			if q.Observation != nil {
				observedTerminals++
				if q.Observation.ValidatedCloneForTool(q.ToolName) == nil || bytes.Contains(q.Result, []byte("contained_mcp_lifecycle_observation")) {
					t.Fatal("wrong actual dedicated terminal observation")
				}
			}
		}
	}
	if observedTerminals != 4 {
		t.Fatalf("actual dedicated terminal lifecycle fact count=%d", observedTerminals)
	}
	// Original started events still carry the process mutation barrier; no Task acceptance.
	var n int
	for _, event := range terminal.Events {
		if event.Type == domain.EventOperationStarted && event.OperationID != nil && (*event.OperationID == first.Projection.PendingApproval.OperationID || *event.OperationID == second.Projection.PendingApproval.OperationID) {
			var actual struct {
				SideEffectClass string `json:"side_effect_class"`
				MutationBarrier bool   `json:"mutation_barrier"`
			}
			if json.Unmarshal(event.Payload, &actual) != nil || actual.SideEffectClass != "process" || !actual.MutationBarrier {
				t.Fatal("original opaque process mutation barrier lost")
			}
			n++
		}
	}
	if n != 2 {
		t.Fatal("original two starts missing")
	}
	t.Logf("original same Run across separate actual CLI processes, two distinct independently approved operations, two paired local contained lifecycles; 5 synthetic model requests; no external effects or acceptance claim")
	t.Run("historical_author_fresh_composition", func(t *testing.T) {
		proveContainedMCPHistoricalReuseB96(t, binary, image, home, workspace, state, coldHome, terminal, got, invoke, cold, &calls)
	})
}
