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
	t            *testing.T
	mu           sync.Mutex
	counts       b90MCPCounts
	drift        bool
	secondSample bool
	manualSample string
	manualCount  int
}

func (f *b90MCPFixture) snapshot() b90MCPCounts {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts
}
func (f *b90MCPFixture) allowSecondSyntheticSample() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.counts.Business != 1 {
		f.t.Fatal("source business not complete")
	}
	f.secondSample = true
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
		sample, count := "synthetic-sample", 1
		if f.secondSample {
			sample, count = "second-synthetic-sample", 2
		}
		if f.manualSample != "" {
			sample, count = f.manualSample, f.manualCount
		}
		if f.drift || f.counts.Business != count || json.Unmarshal(message.Params, &p) != nil ||
			p.Name != b90MCPOriginal || !reflect.DeepEqual(p.Arguments, map[string]string{"lookup": sample}) {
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
	t                       *testing.T
	rpc                     *b90MCPFixture
	mu                      sync.Mutex
	mode                    string
	calls                   int
	searchBefore            b90MCPCounts
	reuse                   bool
	reuseBase               b90MCPCounts
	reuseServer, reuseAlias string
}

func (m *b90MCPModel) allowSecondRun(base b90MCPCounts, server, alias string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.calls != 5 || server != b90MCPName || alias != b90MCPAlias() {
		m.t.Fatal("historical navigation mismatch")
	}
	m.reuse = true
	m.reuseBase = base
	m.reuseServer, m.reuseAlias = server, alias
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
	if m.reuse {
		stage := n - 5
		if stage <= 2 && len(aliases) != 0 || stage >= 3 && !reflect.DeepEqual(aliases, []string{m.reuseAlias}) {
			reject("fresh run inherited old alias or failed explicit selection")
			return
		}
		var last contract.ToolResult
		if stage > 1 {
			message := input.Messages[len(input.Messages)-1]
			if message.Role != "tool" || json.Unmarshal([]byte(message.Content), &last) != nil {
				reject("missing new run result")
				return
			}
		}
		switch stage {
		case 1:
			if m.rpc.snapshot() != m.reuseBase {
				reject("new run implicit connection")
				return
			}
			if message := input.Messages[len(input.Messages)-1]; message.Role != "user" || !strings.Contains(message.Content, m.reuseServer) || !strings.Contains(message.Content, m.reuseAlias) || strings.Contains(message.Content, "synthetic-sample") && !strings.Contains(message.Content, "second-synthetic-sample") {
				reject("wrong explicit user-selected navigation")
				return
			}
			learnSSE(w, "mcp-reuse", n, "mcp_discover", encode(map[string]string{"server": m.reuseServer}), "")
		case 2:
			m.searchBefore = m.rpc.snapshot()
			if !last.OK || m.searchBefore.Initialize != m.reuseBase.Initialize+1 || m.searchBefore.Business != m.reuseBase.Business {
				reject("new discover not independently authorized")
				return
			}
			learnSSE(w, "mcp-reuse", n, "tool_search", encode(map[string]any{"query": "exact inventory", "server": m.reuseServer, "limit": 1}), "")
		case 3:
			if !last.OK || m.rpc.snapshot() != m.searchBefore {
				reject("new search made external request")
				return
			}
			learnSSE(w, "mcp-reuse", n, m.reuseAlias, encode(map[string]string{"lookup": "second-synthetic-sample"}), "")
		case 4:
			if !last.OK || m.rpc.snapshot().Business != m.reuseBase.Business+1 {
				reject("wrong new business evidence")
				return
			}
			learnSSE(w, "mcp-reuse", n, "", nil, "独立新任务完成协议返回观察。")
		default:
			reject("unexpected reuse model request")
		}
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
			readReport := func(args ...string) (int, []byte) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
				defer cancel()
				c := exec.CommandContext(ctx, binary, args...)
				c.Dir = workspace
				c.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C", "AGENT_BASE_URL=invalid-current-fixture"}
				var stderr bytes.Buffer
				c.Stderr = &stderr
				raw, e := c.Output()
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
				if strings.Contains(string(raw)+stderr.String(), b90MCPAuth) {
					t.Fatal("credential leak")
				}
				return code, raw
			}
			first := cold()
			firstAsk := first.Projection.PendingApproval
			if firstAsk == nil || firstAsk.OperationID == "" || !contract.ValidEvidenceDigest(firstAsk.Fingerprint) || rpc.snapshot() != (b90MCPCounts{}) || model.count() != 2 {
				t.Fatal("connection happened before exact discover approval")
			}
			// Pending/unknown original work cannot be promoted by the historical query.
			pendingArgs := []string{"skills", "review-learning-opportunities", string(id), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", first.Projection.WorkspaceHash, "--include-mcp", "--json"}
			if c, raw := readReport(pendingArgs...); c != cli.ExitFailed || len(bytes.TrimSpace(raw)) != 0 || rpc.snapshot() != (b90MCPCounts{}) || model.count() != 2 || !reflect.DeepEqual(cold().Events, first.Events) {
				t.Fatal("unfinished run accepted as historical learning", c)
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

				if c, raw := readReport(pendingArgs...); c != cli.ExitFailed || len(bytes.TrimSpace(raw)) != 0 || rpc.snapshot() != beforeSecond || model.count() != 4 {
					t.Fatal("denied source promoted", c)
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
			// Actual historical CLI is explicitly invoked without any config/provider arguments.
			reportArgs := []string{"skills", "review-learning-opportunities", string(id), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", view.Projection.WorkspaceHash, "--json"}

			legacyCode, legacyRaw := readReport(reportArgs...)
			if legacyCode != cli.ExitOK || bytes.Contains(legacyRaw, []byte(`"mcp_learning"`)) || !bytes.Contains(legacyRaw, []byte(`"status":"none_observed"`)) {
				t.Fatal("wrong default historical report", legacyCode, string(legacyRaw))
			}
			reportCode, reportRaw := readReport(append(append([]string{}, reportArgs...), "--include-mcp")...)
			sourceModelAttempts := model.count()
			// Old CLI RED: explicit opt-in unsupported. New report nested only, no original content.
			if reportCode != cli.ExitOK {
				t.Fatalf("explicit MCP historical report unavailable, code=%d", reportCode)
			}
			// Local oracle type intentionally compiles against B90 so the same actual test can show old CLI RED.
			var report struct {
				RunID             domain.RunID `json:"run_id"`
				WorkspaceHash     string       `json:"workspace_hash"`
				ReviewOnly        bool         `json:"review_only"`
				EffectNotMeasured bool         `json:"effect_not_measured"`
				CandidateCreated  bool         `json:"candidate_created"`
				MCPLearning       *struct {
					Status                       string `json:"status"`
					Coverage                     string `json:"coverage"`
					CurrentCapabilityNotVerified bool   `json:"current_capability_not_verified"`
					ReuseAuthority               bool   `json:"reuse_authority"`
					Observations                 []struct {
						ObservationDigest string                        `json:"observation_digest"`
						Server            string                        `json:"server"`
						Alias             string                        `json:"alias"`
						CatalogDigest     string                        `json:"catalog_digest"`
						ToolDigest        string                        `json:"tool_digest"`
						UnobservedSearch  app.SkillLearningWitness      `json:"unobserved_search"`
						Discovery         app.SkillLearningWitness      `json:"discovery"`
						ExposureSearch    app.SkillLearningWitness      `json:"exposure_search"`
						Business          app.SkillLearningWitness      `json:"business"`
						DiscoveryApproval app.SkillReuseApprovalWitness `json:"discovery_approval"`
						BusinessApproval  app.SkillReuseApprovalWitness `json:"business_approval"`
					} `json:"observations"`
				} `json:"mcp_learning"`
			}
			if json.Unmarshal(reportRaw, &report) != nil || report.RunID != id || report.WorkspaceHash != view.Projection.WorkspaceHash || !report.ReviewOnly || !report.EffectNotMeasured || report.CandidateCreated || report.MCPLearning == nil || !report.MCPLearning.CurrentCapabilityNotVerified || report.MCPLearning.ReuseAuthority {
				t.Fatal("wrong MCP historical report contract")
			}
			for _, forbidden := range []string{b90MCPResult, b90MCPAuth, "synthetic-sample", mcp.URL, provider.URL, "input_schema", "original_name", "exact inventory fixture method", workspace, state} {
				if bytes.Contains(reportRaw, []byte(forbidden)) {
					t.Fatal("historical report exposed body/path/credential")
				}
			}
			wrongScope := append([]string{}, reportArgs...)
			for i, v := range wrongScope {
				if v == "--expect-workspace-hash" {
					wrongScope[i+1] = "sha256:" + strings.Repeat("d", 64)
				}
			}
			if c, raw := readReport(append(wrongScope, "--include-mcp")...); c != cli.ExitFailed || len(bytes.TrimSpace(raw)) != 0 {
				t.Fatal("wrong workspace original hash accepted", c)
			}
			plainArgs := append([]string{}, reportArgs[:len(reportArgs)-1]...)
			plainCode, plain := readReport(append(plainArgs, "--include-mcp")...)
			if plainCode != cli.ExitOK || !bytes.Contains(plain, []byte("observed CLI procedures")) || !bytes.Contains(plain, []byte("Observed MCP procedures")) || !bytes.Contains(plain, []byte("no reuse authority")) {
				t.Fatal("ambiguous opt-in text", plainCode)
			}
			if rpc.snapshot() != actual || model.count() != 5 || !reflect.DeepEqual(cold().Events, view.Events) {
				t.Fatal("historical read caused side effect or rewrote source")
			}
			if mode == "drift" {
				if len(report.MCPLearning.Observations) != 0 {
					t.Fatal("failed business was treated as learning success")
				}
			} else {
				if report.MCPLearning.Status != "observed_needs_independent_review" || report.MCPLearning.Coverage != "complete" || len(report.MCPLearning.Observations) != 1 {
					t.Fatal("actual successful source MCP steps not observed", report.MCPLearning)
				}
				o := report.MCPLearning.Observations[0]
				if o.Server != b90MCPName || o.Alias != b90MCPAlias() || o.CatalogDigest != catalogDigest || o.DiscoveryApproval.OperationID != firstAsk.OperationID || o.BusinessApproval.OperationID != ask.OperationID || !contract.ValidEvidenceDigest(o.ToolDigest) {
					t.Fatal("historical witness wrong owner")
				}
				// Each returned event reference must bind the exact originally cold-read event.
				eventAt := func(seq uint64, hash string, op domain.OperationID) bool {
					for _, ev := range view.Events {
						if ev.Seq == seq {
							return ev.EventHash == hash && ev.OperationID != nil && *ev.OperationID == op
						}
					}
					return false
				}
				for _, w := range []app.SkillLearningWitness{o.UnobservedSearch, o.Discovery, o.ExposureSearch, o.Business} {
					if !eventAt(w.TerminalSequence, w.TerminalEventHash, w.OperationID) || !eventAt(w.AppendedSequence, w.AppendedEventHash, w.OperationID) || !contract.ValidEvidenceDigest(w.ResultSHA256) {
						t.Fatal("wrong original witness")
					}
				}
				for _, w := range []app.SkillReuseApprovalWitness{o.DiscoveryApproval, o.BusinessApproval} {
					if !eventAt(w.AskSequence, w.AskEventHash, w.OperationID) || !eventAt(w.GrantSequence, w.GrantEventHash, w.OperationID) {
						t.Fatal("wrong original human approval witness")
					}
				}
				if c, _ := readReport(append(append([]string{}, reportArgs...), "--include-mcp", "--include-mcp")...); c != cli.ExitUsage {
					t.Fatal("duplicate opt-in accepted")
				}
				// Explicitly reviewed author DRAFT only. This does not create a Task,
				// does not claim the future Program ran, and does not grant external authority.
				authorState := physical()
				authorCfg := filepath.Join(home, "mcp-author-fixture.yaml")
				authorModel := &mcpAuthorProviderB95{t: t}
				authorProvider := httptest.NewServer(http.HandlerFunc(authorModel.serve))
				defer authorProvider.Close()
				authorConfig := baseSignalConfig(authorProvider.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: mcp-procedure\n      argv: [./verify-mcp-procedure]\n      cwd: .\n"
				if e := os.WriteFile(authorCfg, []byte(authorConfig), 0600); e != nil {
					t.Fatal(e)
				}
				// Pure source fixture: fixed program prepared for possible later author Task,
				// NOT executed by review. It requires all exact navigation/rule literals,
				// rejects the old synthetic data and accepts only a regular non-executable file.
				verifyScript := "#!/bin/sh\nset -eu\nf=candidate-skill/mcp-learning-fixture/SKILL.md\n[ -f \"$f\" ] && [ ! -L \"$f\" ] && [ ! -x \"$f\" ]\nfor v in '" + o.Server + "' '" + o.Alias + "' '" + o.CatalogDigest + "' '" + o.ToolDigest + "' 'fresh discovery' 'separate business approval' 'stop on unknown'; do /usr/bin/grep -Fq -- \"$v\" \"$f\"; done\n! /usr/bin/grep -Fq -- 'synthetic-sample' \"$f\"\n"
				verifyPath := filepath.Join(workspace, "verify-mcp-procedure")
				if e := os.WriteFile(verifyPath, []byte(verifyScript), 0700); e != nil {
					t.Fatal(e)
				}
				selectedDigest := o.ObservationDigest
				if selectedDigest == "" {
					selectedDigest = "sha256:" + strings.Repeat("a", 64)
				} // old production: reach actual unknown action RED
				draftArgs := []string{"skills", "review-mcp-author-draft", string(id), "--workspace", workspace, "--source-state-dir", state, "--state-dir", authorState, "--config", authorCfg, "--expect-workspace-hash", view.Projection.WorkspaceHash, "--mcp-observation-digest", selectedDigest, "--candidate-name", "mcp-learning-fixture", "--check-id", "mcp-procedure", "--max-model-requests", "4", "--json"}
				runDraft := func(args ...string) (int, []byte) {
					t.Helper()
					ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
					defer cancel()
					c := exec.CommandContext(ctx, binary, args...)
					c.Dir = workspace
					c.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C"}
					var stderr bytes.Buffer
					c.Stderr = &stderr
					raw, e := c.Output()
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
					if strings.Contains(string(raw)+stderr.String(), b90MCPAuth) {
						t.Fatal("author leaked synthetic credential")
					}
					return code, raw
				}
				dc, dr := runDraft(draftArgs...)
				if dc != cli.ExitOK {
					t.Fatalf("explicit read-only MCP author draft unavailable exit=%d", dc)
				}
				// Local oracle, no new App type dependency: old baseline compiles and reaches actual RED.
				var draft struct {
					ReviewOnly                       bool               `json:"review_only"`
					CandidateCreated                 bool               `json:"candidate_created"`
					TaskCreated                      bool               `json:"task_created"`
					CurrentCapabilityNotVerified     bool               `json:"current_capability_not_verified"`
					ReuseAuthority                   bool               `json:"reuse_authority"`
					FreshDiscoveryRequired           bool               `json:"fresh_discovery_required"`
					SeparateBusinessApprovalRequired bool               `json:"separate_business_approval_required"`
					ValidationScope                  string             `json:"validation_scope"`
					ReviewDigest                     string             `json:"review_digest"`
					CandidatePath                    string             `json:"candidate_path"`
					ConfigFingerprint                string             `json:"config_fingerprint"`
					MaxModelRequests                 uint64             `json:"max_model_requests"`
					Definition                       app.TaskDefinition `json:"task_definition"`
					SourceRunID                      domain.RunID       `json:"source_run_id"`
					SourceScopeDigest                string             `json:"source_scope_digest"`
					TargetScopeDigest                string             `json:"target_scope_digest"`
					Original                         struct {
						ObservationDigest string `json:"observation_digest"`
						Server            string
						Alias             string
						CatalogDigest     string `json:"catalog_digest"`
						ToolDigest        string `json:"tool_digest"`
					}
				}
				if json.Unmarshal(dr, &draft) != nil || !contract.ValidEvidenceDigest(o.ObservationDigest) || !draft.ReviewOnly || draft.CandidateCreated || draft.TaskCreated || !draft.CurrentCapabilityNotVerified || draft.ReuseAuthority || !draft.FreshDiscoveryRequired || !draft.SeparateBusinessApprovalRequired || draft.ValidationScope != "candidate_procedure_only" || !contract.ValidEvidenceDigest(draft.ReviewDigest) || !contract.ValidEvidenceDigest(draft.ConfigFingerprint) || draft.CandidatePath != "candidate-skill/mcp-learning-fixture/SKILL.md" || draft.MaxModelRequests != 4 || draft.SourceRunID != id || !contract.ValidEvidenceDigest(draft.SourceScopeDigest) || !contract.ValidEvidenceDigest(draft.TargetScopeDigest) || draft.SourceScopeDigest == draft.TargetScopeDigest || draft.Original.ObservationDigest != o.ObservationDigest || draft.Original.Server != o.Server || draft.Original.Alias != o.Alias || draft.Original.CatalogDigest != o.CatalogDigest || draft.Original.ToolDigest != o.ToolDigest {
					t.Fatal("wrong original historical author draft")
				}
				if len(draft.Definition.Criteria) != 1 || draft.Definition.Criteria[0].ID != "mcp-procedure" || !draft.Definition.Criteria[0].Required || !reflect.DeepEqual(draft.Definition.Criteria[0].Checks, []string{"mcp-procedure"}) || !contract.ValidEvidenceDigest(draft.Definition.AcceptanceDigest) {
					t.Fatal("wrong fixed independent validation plan")
				}
				for _, x := range []string{o.Server, o.Alias, o.CatalogDigest, o.ToolDigest, "重新确认当前配置", "独立的明确审批", "不自动重试", "不代表实际外部业务通过"} {
					if !strings.Contains(draft.Definition.Goal, x) {
						t.Fatal("safe procedure missing", x)
					}
				}
				for _, x := range []string{b90MCPAuth, b90MCPResult, "synthetic-sample", mcp.URL, provider.URL, "input_schema", "original_name", workspace, state, authorState} {
					if bytes.Contains(dr, []byte(x)) {
						t.Fatal("MCP author draft leaked raw material/path")
					}
				}
				replace := func(key, value string) []string {
					a := append([]string{}, draftArgs...)
					for i, v := range a {
						if v == key {
							a[i+1] = value
							return a
						}
					}
					t.Fatal("fixture key absent", key)
					return nil
				}
				nested, e := os.MkdirTemp(state, "fixture-nested-author-state-")
				if e != nil {
					t.Fatal(e)
				}
				defer os.Remove(nested) // isolated test-owned empty directory only
				unknown := append([]string{}, draftArgs...)
				unknown[2] = domain.NewID("run")
				negatives := []struct {
					name string
					args []string
				}{{"unknown original Run", unknown}, {"wrong observation", replace("--mcp-observation-digest", "sha256:"+strings.Repeat("e", 64))}, {"same root", replace("--state-dir", state)}, {"target descendant", replace("--state-dir", nested)}, {"target ancestor", replace("--state-dir", filepath.Dir(state))}, {"MCP-enabled target config", replace("--config", cfgFile)}, {"wrong fixed verifier", replace("--check-id", "other-check")}}
				// Only call a differently spelled path a physical alias after same-inode observation.
				parent := filepath.Dir(state)
				altParent := filepath.Join(filepath.Dir(parent), strings.ToUpper(filepath.Base(parent)))
				if altParent == parent {
					altParent = filepath.Join(filepath.Dir(parent), strings.ToLower(filepath.Base(parent)))
				}
				caseNested := filepath.Join(altParent, filepath.Base(state), filepath.Base(nested))
				if caseNested != nested {
					if ni, e := os.Stat(nested); e == nil {
						if ci, e := os.Stat(caseNested); e == nil && os.SameFile(ni, ci) {
							negatives = append(negatives, struct {
								name string
								args []string
							}{"physical case alias descendant", replace("--state-dir", caseNested)})
							t.Log("observed physical case alias fixture")
						}
					}
				}
				// Physical target inside the workspace may be spelled through an ancestor
				// case alias. The actual inode, not lexical Rel alone, is the test oracle.
				workspaceNested, e := os.MkdirTemp(workspace, "fixture-workspace-author-state-")
				if e != nil {
					t.Fatal(e)
				}
				defer os.Remove(workspaceNested)
				negatives = append(negatives, struct {
					name string
					args []string
				}{"target inside workspace", replace("--state-dir", workspaceNested)})
				workspaceParent := filepath.Dir(workspace)
				foldedWorkspaceParent := filepath.Join(filepath.Dir(workspaceParent), strings.ToUpper(filepath.Base(workspaceParent)))
				if foldedWorkspaceParent == workspaceParent {
					foldedWorkspaceParent = filepath.Join(filepath.Dir(workspaceParent), strings.ToLower(filepath.Base(workspaceParent)))
				}
				foldedWorkspaceNested := filepath.Join(foldedWorkspaceParent, filepath.Base(workspace), filepath.Base(workspaceNested))
				if foldedWorkspaceNested != workspaceNested {
					if wi, e := os.Stat(workspaceNested); e == nil {
						if fi, e := os.Stat(foldedWorkspaceNested); e == nil && os.SameFile(wi, fi) {
							negatives = append(negatives, struct {
								name string
								args []string
							}{"physical case alias inside workspace", replace("--state-dir", foldedWorkspaceNested)})
							t.Log("observed physical workspace case alias descendant")
						}
					}
				}
				for _, n := range negatives {
					if c, raw := runDraft(n.args...); c != cli.ExitFailed || len(bytes.TrimSpace(raw)) != 0 {
						t.Errorf("wrong author authority or target accepted (%s), exit=%d", n.name, c)
					}
				}
				if t.Failed() {
					return
				} // preserve independent negatives before stopping old failing fixture
				if c, raw := runDraft(append(append([]string{}, draftArgs...), "--mcp-observation-digest", selectedDigest)...); c != cli.ExitUsage || len(bytes.TrimSpace(raw)) != 0 {
					t.Fatal("duplicate selection accepted", c)
				}
				if c, again := runDraft(draftArgs...); c != cli.ExitOK || !bytes.Equal(dr, again) {
					t.Fatal("read-only original draft unstable", c)
				}
				if files, e := os.ReadDir(workspaceNested); e != nil || len(files) != 0 {
					t.Fatal("workspace nested target was mutated", e)
				}
				if files, e := os.ReadDir(nested); e != nil || len(files) != 0 {
					t.Fatal("nested target was mutated", e)
				}
				if files, e := os.ReadDir(authorState); e != nil || len(files) != 0 {
					t.Fatal("draft created state or task", e)
				}
				if _, e := os.Lstat(filepath.Join(workspace, "candidate-skill")); !os.IsNotExist(e) {
					t.Fatal("draft created candidate path", e)
				}
				if raw, e := os.ReadFile(verifyPath); e != nil || string(raw) != verifyScript || rpc.snapshot() != actual || model.count() != sourceModelAttempts || !reflect.DeepEqual(cold().Events, view.Events) {
					t.Fatal("draft used model/external or changed original")
				}
				t.Logf("explicit historical MCP author definition confirmed %s; no Task/candidate/Program/model/external operation performed by review", draft.ReviewDigest)
				authorModel.bind(draft.Definition, app.SkillMCPLearningObservation{Server: o.Server, Alias: o.Alias, CatalogDigest: o.CatalogDigest, ToolDigest: o.ToolDigest})
				proveMCPAuthorTaskCreationE2E(t, taskCLI{binary, workspace, authorState, authorCfg}, draftArgs, draft.ReviewDigest, draft.Definition, runDraft, authorModel)

				if rpc.snapshot() != actual || model.count() != sourceModelAttempts || !reflect.DeepEqual(cold().Events, view.Events) {
					t.Fatal("explicit local author task creation changed original source authority or invoked model/external")
				}
				// Existing next standalone Run uses ONLY explicitly adopted harmless draft navigation,
				// not a selected-Skill load, not a formal MCP Task and not old authority.
				o.Server, o.Alias = draft.Original.Server, draft.Original.Alias
				// The operator explicitly selects harmless historical metadata. The second run never gets old catalog or authority.
				rpc.allowSecondSyntheticSample()
				model.allowSecondRun(actual, o.Server, o.Alias)
				if c, _ := invoke("run", "Explicitly selected historical navigation: server "+o.Server+"; alias "+o.Alias+". New independent lookup for second-synthetic-sample; repeat discovery and request fresh permissions."); c != cli.ExitApproval {
					t.Fatal("fresh discover Ask absent", c)
				}
				newRuns, e := svc.ListRuns(t.Context(), workspace, state, cfg)
				if e != nil || len(newRuns) != 2 {
					t.Fatal("new run not distinct", e)
				}
				var fresh domain.RunID
				for _, r := range newRuns {
					if r.ID != id {
						fresh = r.ID
					}
				}
				if fresh == "" {
					t.Fatal("same source id reused")
				}
				newCold := func() app.InspectResult {
					t.Helper()
					v, e := svc.Inspect(t.Context(), workspace, state, cfg, fresh, true)
					if e != nil || v.Projection.ID != fresh {
						t.Fatal("new cold proof", e)
					}
					return v
				}
				one := newCold().Projection.PendingApproval
				if one == nil || one.OperationID == firstAsk.OperationID || rpc.snapshot() != actual || model.count() != 6 {
					t.Fatal("new connection before grant")
				}
				// Original fingerprints may be semantic equivalents across distinct Runs; use a demonstrably wrong proof here, not unsupported global nonce claims.
				if c, _ := invoke("resume", string(fresh), "--approve", wrong); c != cli.ExitFailed || rpc.snapshot() != actual || model.count() != 6 {
					t.Fatal("wrong new proof changed facts")
				}
				if c, _ := invoke("resume", string(fresh), "--approve", one.Fingerprint); c != cli.ExitApproval {
					t.Fatal("fresh business Ask absent", c)
				}
				two := newCold().Projection.PendingApproval
				afterDiscover := rpc.snapshot()
				if two == nil || two.OperationID == one.OperationID || afterDiscover.Business != actual.Business || afterDiscover.Initialize != actual.Initialize+1 || model.count() != 8 {
					t.Fatal("new business before separate grant")
				}
				if c, _ := invoke("resume", string(fresh), "--approve", two.Fingerprint); c != cli.ExitOK {
					t.Fatal("fresh second sample failed", c)
				}
				after := rpc.snapshot()
				if after.Business != actual.Business+1 || after.Initialize != actual.Initialize+2 || after.List != actual.List+2 || after.DiscoverProbe != actual.DiscoverProbe+2 || model.count() != 9 || newCold().Projection.State != domain.RunCompleted || !reflect.DeepEqual(cold().Events, view.Events) {
					t.Fatal("new run affected original or repeated business", after)
				}
				if c, _ := invoke("resume", string(fresh), "--approve", two.Fingerprint); c != cli.ExitFailed || rpc.snapshot() != after || model.count() != 9 {
					t.Fatal("new terminal repeat dispatched")
				}
				// Re-narrow actual new catalog and exposure from new persisted facts, not from historical authorization.
				discoveryMatches, exposureMatches := 0, 0
				for _, ev := range newCold().Events {
					if ev.Type != domain.EventOperationSucceeded {
						continue
					}
					var p struct {
						ToolName string              `json:"tool_name"`
						Result   contract.ToolResult `json:"result"`
					}
					if json.Unmarshal(ev.Payload, &p) != nil {
						t.Fatal("new receipt malformed")
					}
					switch p.ToolName {
					case "mcp_discover":
						var v struct{ Server, Digest string }
						if json.Unmarshal(p.Result.Data, &v) == nil && v.Server == o.Server && v.Digest == o.CatalogDigest {
							discoveryMatches++
						}
					case "tool_search":
						var v struct {
							Loaded []struct {
								Server        string
								CatalogDigest string `json:"catalog_digest"`
								Tool          struct{ Name, Digest string }
							}
						}
						if json.Unmarshal(p.Result.Data, &v) == nil && len(v.Loaded) == 1 && v.Loaded[0].Server == o.Server && v.Loaded[0].CatalogDigest == o.CatalogDigest && v.Loaded[0].Tool.Name == o.Alias && v.Loaded[0].Tool.Digest == o.ToolDigest {
							exposureMatches++
						}
					}
				}
				if discoveryMatches != 1 || exposureMatches != 1 {
					t.Fatal("new independent actual catalog/definition mismatch")
				}
				t.Logf("independent reuse source=%s target=%s new_protocol_probes=%d new_initialize=%d new_list=%d new_delete=%d new_business=%d new_model_substitutes=%d; source history unchanged; no actual LLM", id, fresh, after.DiscoverProbe-actual.DiscoverProbe, after.Initialize-actual.Initialize, after.List-actual.List, after.Close-actual.Close, after.Business-actual.Business, model.count()-sourceModelAttempts)
				t.Run("explicit_manual_candidate_and_fresh_practice_B96", func(t *testing.T) {
					proveMCPManualAuthorPracticeB96(t, binary, home, workspace, state, view, o, authorState, authorCfg, authorModel.proof, rpc, mcp.URL)
				})
			}
			t.Logf("actual mode=%s protocol_probes=%d initialize=%d list=%d delete=%d business=%d model_substitutes=%d; no real external or actual LLM", mode, actual.DiscoverProbe, actual.Initialize, actual.List, actual.Close, actual.Business, sourceModelAttempts)
		})
	}
}
