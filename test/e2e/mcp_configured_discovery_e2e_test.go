//go:build e2e && (darwin || linux)

// 真 CLI、原 SQLite Journal、两个单独 Ask；仅本机替身，无真实模型或外部服务。
package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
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

const b90MCPName = "fixture_catalog"
const b90MCPOriginal = "inventory_lookup"
const b90MCPAuth = "synthetic-b90-local-provider-only"
const b90MCPResult = "SYNTHETIC_INVENTORY_RESULT"

func b90MCPAlias() string {
	sum := sha256.Sum256([]byte(b90MCPOriginal))
	return fmt.Sprintf("mcp__%s__%s_%x", b90MCPName, b90MCPOriginal, sum[:4])
}

type b90MCPCounts struct{ DiscoverProbe, Initialize, List, Business, Close, Initialized int }
type b90MCPFixture struct {
	t      *testing.T
	mu     sync.Mutex
	counts b90MCPCounts
	drift  bool
}

func (f *b90MCPFixture) snapshot() b90MCPCounts {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts
}
func (f *b90MCPFixture) changeSchema() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.drift = true
}
func b90MCPLocal(r *http.Request) bool {
	host, _, e := net.SplitHostPort(r.RemoteAddr)
	return e == nil && net.ParseIP(host).IsLoopback()
}
func (f *b90MCPFixture) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reject := func(message string) { f.t.Error(message); w.WriteHeader(http.StatusBadRequest) }
	if !b90MCPLocal(r) || r.URL.Path != "/" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" {
		reject("fixture MCP endpoint or credentials changed")
		return
	}
	if r.Method == http.MethodDelete {
		f.counts.Close++
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method != http.MethodPost {
		reject("unexpected MCP HTTP method")
		return
	}
	var message struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&message) != nil || message.JSONRPC != "2.0" {
		reject("invalid MCP fixture frame")
		return
	}
	var result any
	switch message.Method {
	case "server/discover":
		// 真实 SDK 新版在旧协议握手前探测 SEP-2575。夹具明确旧协议，
		// 以同一 RPC ID 返回 method_not_found；不假称未发生此网络请求。
		if len(message.ID) == 0 {
			reject("missing server/discover probe ID")
			return
		}
		f.counts.DiscoverProbe++
		w.Header().Set("Content-Type", "application/json")
		if e := json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": message.ID, "error": map[string]any{"code": -32601, "message": "method not found"}}); e != nil {
			f.t.Error(e)
		}
		return
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(message.Params, &p) != nil || p.ProtocolVersion == "" {
			reject("bad protocol initialisation")
			return
		}
		f.counts.Initialize++
		w.Header().Set("Mcp-Session-Id", fmt.Sprintf("fixture-session-%d", f.counts.Initialize))
		result = map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "fixture-only", "version": "1"}}
	case "notifications/initialized":
		f.counts.Initialized++
		w.WriteHeader(http.StatusAccepted)
		return
	case "tools/list":
		f.counts.List++
		selectedSchema := json.RawMessage(`{"type":"object","properties":{"lookup":{"type":"string"}},"required":["lookup"],"additionalProperties":false}`)
		if f.drift {
			selectedSchema = json.RawMessage(`{"type":"object","properties":{"lookup":{"type":"integer"}},"required":["lookup"],"additionalProperties":false}`)
		}
		tool := func(name, description string, schema json.RawMessage) any {
			return map[string]any{"name": name, "description": description, "inputSchema": schema}
		}
		result = map[string]any{"tools": []any{
			tool(b90MCPOriginal, "exact inventory fixture method", selectedSchema),
			tool("unrelated", "unrelated timetable", selectedSchema),
			tool("hidden_inventory", "exact inventory hidden", selectedSchema),
			tool("denied_inventory", "exact inventory denied", selectedSchema),
		}}
	case "tools/call":
		f.counts.Business++
		var p struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		if f.drift || f.counts.Business != 1 || json.Unmarshal(message.Params, &p) != nil ||
			p.Name != b90MCPOriginal || !reflect.DeepEqual(p.Arguments, map[string]string{"lookup": "synthetic-sample"}) {
			reject("wrong or repeated business request")
			return
		}
		result = map[string]any{"content": []any{map[string]string{"type": "text", "text": b90MCPResult}}}
	default:
		reject("unexpected MCP RPC: " + message.Method)
		return
	}
	if len(message.ID) == 0 {
		reject("missing MCP response ID")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if e := json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": result}); e != nil {
		f.t.Error(e)
	}
}

type b90MCPModel struct {
	t            *testing.T
	rpc          *b90MCPFixture
	mu           sync.Mutex
	mode         string
	calls        int
	searchBefore b90MCPCounts
}

func (m *b90MCPModel) count() int { m.mu.Lock(); defer m.mu.Unlock(); return m.calls }
func (m *b90MCPModel) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	reject := func(reason string) { m.t.Error(reason); w.WriteHeader(http.StatusBadRequest) }
	var input struct {
		Model    string          `json:"model"`
		Stream   bool            `json:"stream"`
		Messages []ports.Message `json:"messages"`
		Tools    []struct {
			Function struct {
				Name       string          `json:"name"`
				Parameters json.RawMessage `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	if !b90MCPLocal(r) || r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.URL.RawQuery != "" ||
		r.Header.Get("Authorization") != "Bearer "+b90MCPAuth || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input) != nil ||
		input.Model != "signal-model" || !input.Stream || len(input.Messages) == 0 {
		reject("wrong synthetic model request")
		return
	}
	m.calls++
	n := m.calls
	byName := map[string]json.RawMessage{}
	var aliases []string
	for _, t := range input.Tools {
		byName[t.Function.Name] = t.Function.Parameters
		if strings.HasPrefix(t.Function.Name, "mcp__") {
			aliases = append(aliases, t.Function.Name)
		}
	}
	if byName["mcp_discover"] == nil || byName["tool_search"] == nil {
		reject("configured generic MCP helper absent")
		return
	}
	if n <= 3 && len(aliases) != 0 || n >= 4 && !reflect.DeepEqual(aliases, []string{b90MCPAlias()}) {
		reject("premature, wrong, hidden or unrelated MCP alias exposed")
		return
	}
	var last contract.ToolResult
	if n > 1 {
		message := input.Messages[len(input.Messages)-1]
		if message.Role != "tool" || json.Unmarshal([]byte(message.Content), &last) != nil {
			reject("missing original persisted tool outcome")
			return
		}
	}
	switch n {
	case 1:
		if m.rpc.snapshot() != (b90MCPCounts{}) {
			reject("implicit MCP connection")
			return
		}
		learnSSE(w, "mcp", n, "tool_search", encode(map[string]any{"query": "inventory", "server": b90MCPName, "limit": 1}), "")
	case 2:
		if last.OK || last.Code != "mcp_catalog_not_observed" || m.rpc.snapshot() != (b90MCPCounts{}) {
			reject("unobserved catalog mistaken for no matches")
			return
		}
		learnSSE(w, "mcp", n, "mcp_discover", encode(map[string]string{"server": b90MCPName}), "")
	case 3:
		var summary struct {
			Server string
			Tools  int
		}
		m.searchBefore = m.rpc.snapshot()
		if !last.OK || json.Unmarshal(last.Data, &summary) != nil || summary.Server != b90MCPName || summary.Tools != 3 ||
			m.searchBefore.Initialize < 1 || m.searchBefore.List < 1 || m.searchBefore.Business != 0 || strings.Contains(string(last.Data), "input_schema") {
			reject("wrong persisted deferred catalog summary")
			return
		}
		learnSSE(w, "mcp", n, "tool_search", encode(map[string]any{"query": "exact inventory", "server": b90MCPName, "limit": 1}), "")
	case 4:
		var summary struct {
			Matches []struct{ Name, Server string }
		}
		var schema struct {
			Type       string
			Properties map[string]struct{ Type string }
			Required   []string
		}
		if !last.OK || json.Unmarshal(last.Data, &summary) != nil || len(summary.Matches) != 1 || summary.Matches[0].Name != b90MCPAlias() || summary.Matches[0].Server != b90MCPName ||
			!strings.Contains(string(last.Data), "observed catalogs only") || strings.Contains(string(last.Data), "input_schema") ||
			json.Unmarshal(byName[b90MCPAlias()], &schema) != nil || schema.Type != "object" || len(schema.Properties) != 1 || schema.Properties["lookup"].Type != "string" ||
			!reflect.DeepEqual(schema.Required, []string{"lookup"}) || m.rpc.snapshot() != m.searchBefore {
			reject("search did not expose only exact original alias or caused network")
			return
		}
		learnSSE(w, "mcp", n, b90MCPAlias(), encode(map[string]string{"lookup": "synthetic-sample"}), "")
	case 5:
		if m.mode == "deny" {
			reject("denied action reached another model request")
			return
		}
		if m.mode == "drift" {
			if last.OK || last.Code != "mcp_catalog_changed" || m.rpc.snapshot().Business != 0 {
				reject("catalog drift was not blocked")
				return
			}
			learnSSE(w, "mcp", n, "", nil, "原目录变化，停止本次外部操作。")
			return
		}
		if !last.OK || !strings.Contains(string(last.Data), b90MCPResult) && !strings.Contains(last.Preview, b90MCPResult) || m.rpc.snapshot().Business != 1 {
			reject("wrong original business result")
			return
		}
		learnSSE(w, "mcp", n, "", nil, "已观察原隔离测试结果。")
	default:
		reject("unexpected repeated model request")
	}
}

func TestConfiguredMCPDeferredDiscoveryActualCLI(t *testing.T) {
	binary := buildYiFoldBinary(t)
	for _, mode := range []string{"approved", "deny", "drift"} {
		t.Run(mode, func(t *testing.T) {
			physical := func() string {
				p, e := filepath.EvalSymlinks(t.TempDir())
				if e != nil {
					t.Fatal(e)
				}
				return p
			}
			home, workspace, state := physical(), physical(), physical()
			for key, value := range map[string]string{"HOME": home, "USERPROFILE": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "YIFOLD_E2E_SIGNAL_KEY": b90MCPAuth} {
				t.Setenv(key, value)
			}
			rpc := &b90MCPFixture{t: t}
			mcp := httptest.NewServer(http.HandlerFunc(rpc.serve))
			defer mcp.Close()
			model := &b90MCPModel{t: t, rpc: rpc, mode: mode}
			provider := httptest.NewServer(http.HandlerFunc(model.serve))
			defer provider.Close()
			cfgFile := filepath.Join(home, "fixture.yaml")
			cfgRaw := baseSignalConfig(provider.URL) + "\npolicy:\n  write: ask\n  exec: ask\nmcp:\n  max_search_results: 1\n  servers:\n    - name: " + b90MCPName + "\n      transport: streamable-http\n      url: " + mcp.URL + "\n      description: exact inventory fixture catalog\n      exposure: deferred\n      connect_policy: ask\n      call_policy: ask\n      deny_tools: [denied_inventory]\n      tool_exposure:\n        hidden_inventory: hidden\n"
			if e := os.WriteFile(cfgFile, []byte(cfgRaw), 0600); e != nil {
				t.Fatal(e)
			}
			cfg, e := config.Load(cfgFile, config.Overrides{})
			if e != nil {
				t.Fatal(e)
			}
			if cfg.Provider.BaseURL != provider.URL || cfg.MCP == nil || len(cfg.MCP.Servers) != 1 || cfg.MCP.Servers[0].URL != mcp.URL {
				t.Fatal("fixture config drift")
			}
			invoke := func(action string, args ...string) (int, []byte) {
				t.Helper()
				flags := []string{action, "--workspace", workspace, "--config", cfgFile, "--json"}
				if action != "mcp" {
					flags = append(flags, "--state-dir", state)
				} else {
					flags = []string{"mcp", "list", "--workspace", workspace, "--config", cfgFile, "--json"}
				}
				flags = append(flags, args...)
				ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
				defer cancel()
				command := exec.CommandContext(ctx, binary, flags...)
				command.Dir = workspace
				command.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "YIFOLD_HOME=" + filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C", "YIFOLD_E2E_SIGNAL_KEY=" + b90MCPAuth}
				var stderr bytes.Buffer
				command.Stderr = &stderr
				raw, e := command.Output()
				if ctx.Err() != nil {
					t.Fatal("test child timeout")
				}
				code := 0
				if e != nil {
					var exit *exec.ExitError
					if !errors.As(e, &exit) {
						t.Fatal(e)
					}
					code = exit.ExitCode()
				}
				if strings.Contains(string(raw), b90MCPAuth) || strings.Contains(stderr.String(), b90MCPAuth) {
					t.Fatal("synthetic credential leaked")
				}
				t.Logf("actual CLI %s exit=%d", action, code)
				return code, raw
			}
			if code, _ := invoke("mcp"); code != 0 || rpc.snapshot() != (b90MCPCounts{}) {
				t.Fatal("config list connected")
			}
			if code, _ := invoke("run", "Find the configured inventory capability and request separate approval before a concrete lookup."); code != cli.ExitApproval {
				t.Fatal("first independent discover Ask missing", code)
			}
			svc := app.Service{}
			runs, e := svc.ListRuns(t.Context(), workspace, state, cfg)
			if e != nil || len(runs) != 1 {
				t.Fatal("wrong original Run list", e)
			}
			id := runs[0].ID
			cold := func() app.InspectResult {
				t.Helper()
				before := rpc.snapshot()
				view, e := svc.Inspect(t.Context(), workspace, state, cfg, id, true)
				if e != nil || view.Projection.ID != id || rpc.snapshot() != before {
					t.Fatal("cold original inspection triggered network or wrong identity", e)
				}
				return view
			}
			first := cold()
			firstAsk := first.Projection.PendingApproval
			if firstAsk == nil || firstAsk.OperationID == "" || !contract.ValidEvidenceDigest(firstAsk.Fingerprint) || rpc.snapshot() != (b90MCPCounts{}) || model.count() != 2 {
				t.Fatal("connection happened before exact discover approval")
			}
			wrong := "sha256:" + strings.Repeat("a", 64)
			wrongProof := func(view app.InspectResult) {
				t.Helper()
				before, calls := rpc.snapshot(), model.count()
				code, _ := invoke("resume", string(id), "--approve", wrong)
				after := cold()
				if code != cli.ExitFailed || rpc.snapshot() != before || model.count() != calls || !reflect.DeepEqual(after.Projection.PendingApproval, view.Projection.PendingApproval) {
					t.Fatal("wrong proof changed original pending operation")
				}
			}
			wrongProof(first)
			if code, _ := invoke("resume", string(id), "--approve", firstAsk.Fingerprint); code != cli.ExitApproval {
				t.Fatal("second independent business Ask missing", code)
			}
			second := cold()
			ask := second.Projection.PendingApproval
			beforeSecond := rpc.snapshot()
			if ask == nil || ask.OperationID == firstAsk.OperationID || ask.Fingerprint == firstAsk.Fingerprint || beforeSecond != (b90MCPCounts{DiscoverProbe: 1, Initialize: 1, Initialized: 1, List: 1, Close: 1}) || model.count() != 4 {
				t.Fatal("business dispatched or no separate approval")
			}
			// 实际旧发现目录及原选择已落入真实 SQLite，不只依赖模型提示。
			proposals := map[domain.OperationID]string{}
			catalogDigest := ""
			unobserved, discovered, selected, requested, granted := 0, 0, 0, 0, 0
			for _, event := range second.Events {
				if event.Type == domain.EventApprovalRequested {
					requested++
				}
				if event.Type == domain.EventApprovalGranted {
					granted++
				}
				if event.OperationID == nil {
					continue
				}
				if event.Type == domain.EventToolCallProposed {
					var p struct {
						ToolName string `json:"tool_name"`
					}
					if json.Unmarshal(event.Payload, &p) != nil {
						t.Fatal("bad proposal")
					}
					proposals[*event.OperationID] = p.ToolName
				}
				if event.Type != domain.EventOperationSucceeded && event.Type != domain.EventOperationFailed {
					continue
				}
				var payload struct {
					Result contract.ToolResult `json:"result"`
				}
				if json.Unmarshal(event.Payload, &payload) != nil {
					t.Fatal("bad MCP result")
				}
				switch proposals[*event.OperationID] {
				case "mcp_discover":
					var snapshot struct {
						Server, Digest string
						Tools          []struct {
							OriginalName string `json:"original_name"`
						}
					}
					if !payload.Result.OK || json.Unmarshal(payload.Result.Data, &snapshot) != nil || snapshot.Server != b90MCPName || !contract.ValidEvidenceDigest(snapshot.Digest) || len(snapshot.Tools) != 3 {
						t.Fatal("actual archived catalog mismatch")
					}
					catalogDigest = snapshot.Digest
					discovered++
				case "tool_search":
					if !payload.Result.OK {
						if payload.Result.Code != "mcp_catalog_not_observed" {
							t.Fatal("wrong unobserved evidence")
						}
						unobserved++
						continue
					}
					var exposure struct {
						Loaded []struct {
							Server        string
							CatalogDigest string `json:"catalog_digest"`
							Tool          struct{ Name, Digest string }
						}
					}
					if json.Unmarshal(payload.Result.Data, &exposure) != nil || len(exposure.Loaded) != 1 || exposure.Loaded[0].Server != b90MCPName || exposure.Loaded[0].CatalogDigest != catalogDigest ||
						exposure.Loaded[0].Tool.Name != b90MCPAlias() || !contract.ValidEvidenceDigest(exposure.Loaded[0].Tool.Digest) {
						t.Fatal("archived tool selection identity mismatch")
					}
					selected++
				}
			}
			if unobserved != 1 || discovered != 1 || selected != 1 || requested != 2 || granted != 1 {
				t.Fatal("original discovery/selection/approval evidence mismatch", unobserved, discovered, selected, requested, granted)
			}
			wrongProof(second)
			if mode == "deny" {
				code, _ := invoke("resume", string(id), "--deny", ask.Fingerprint, "--reason", "explicit fixture rejection")
				view := cold()
				if code != cli.ExitDenied || view.Projection.PendingApproval != nil || rpc.snapshot() != beforeSecond || model.count() != 4 {
					t.Fatal("denial made new business request", code)
				}
				if repeat, _ := invoke("resume", string(id), "--deny", ask.Fingerprint); repeat != cli.ExitFailed || rpc.snapshot() != beforeSecond || model.count() != 4 {
					t.Fatal("terminal denied operation resumed")
				}
				if runs, e := svc.ListRuns(t.Context(), workspace, state, cfg); e != nil || len(runs) != 1 || runs[0].ID != id {
					t.Fatal("denial changed original Run identity", e)
				}

				t.Logf("actual mode=deny protocol_probes=%d initialize=%d list=%d delete=%d business=%d model_substitutes=%d", beforeSecond.DiscoverProbe, beforeSecond.Initialize, beforeSecond.List, beforeSecond.Close, beforeSecond.Business, model.count())
				return
			}
			if mode == "drift" {
				rpc.changeSchema()
			}
			code, _ := invoke("resume", string(id), "--approve", ask.Fingerprint)
			view := cold()
			var businessResultCode string
			success, starts, grants := 0, 0, 0
			for _, event := range view.Events {
				if event.Type == domain.EventApprovalGranted {
					grants++
				}
				if event.OperationID == nil || *event.OperationID != ask.OperationID {
					continue
				}
				if event.Type == domain.EventOperationStarted {
					starts++
				}
				if event.Type == domain.EventOperationSucceeded || event.Type == domain.EventOperationFailed {
					var payload struct {
						Result contract.ToolResult `json:"result"`
					}
					if json.Unmarshal(event.Payload, &payload) != nil {
						t.Fatal("bad original operation result")
					}
					businessResultCode = payload.Result.Code
					if event.Type == domain.EventOperationSucceeded && payload.Result.OK {
						success++
					}
				}
			}
			actual := rpc.snapshot()
			if mode == "drift" {
				if code != 0 || actual != (b90MCPCounts{DiscoverProbe: 2, Initialize: 2, Initialized: 2, List: 2, Close: 2}) || businessResultCode != "mcp_catalog_changed" || success != 0 || grants != 2 || starts != 1 || model.count() != 5 || view.Projection.State != domain.RunCompleted {
					t.Fatal("drifted original approval reached business call", code, actual, businessResultCode)
				}
			} else if code != 0 || success != 1 || starts != 1 || grants != 2 || actual != (b90MCPCounts{DiscoverProbe: 2, Initialize: 2, Initialized: 2, List: 2, Close: 2, Business: 1}) || model.count() != 5 || view.Projection.State != domain.RunCompleted {
				t.Fatal("not exact successful original post-cold call", code, actual)
			}
			beforeRepeat, calls := rpc.snapshot(), model.count()
			if repeat, _ := invoke("resume", string(id), "--approve", ask.Fingerprint); repeat != cli.ExitFailed || rpc.snapshot() != beforeRepeat || model.count() != calls {
				t.Fatal("repeated original business operation dispatched")
			}
			if runs, e := svc.ListRuns(t.Context(), workspace, state, cfg); e != nil || len(runs) != 1 || runs[0].ID != id {
				t.Fatal("cold calls changed original Run identity", e)
			}
			t.Logf("actual mode=%s protocol_probes=%d initialize=%d list=%d delete=%d business=%d model_substitutes=%d; no real external or actual LLM", mode, actual.DiscoverProbe, actual.Initialize, actual.List, actual.Close, actual.Business, model.count())
		})
	}
}
