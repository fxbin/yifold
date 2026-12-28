//go:build darwin || linux

package mcpclient

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// This actual adapter-level fixture uses only a pre-existing local immutable
// Python image, no model/HTTP/network. Policy is separately tested by the real
// gate; the fixture explicitly invokes each approved-shaped MCP operation.
func TestContainedMCPActualStdioLifecycle(t *testing.T) {
	image := os.Getenv("YIFOLD_CONTAINED_MCP_TEST_IMAGE")
	if image == "" {
		t.Skip("explicit already-local immutable Python image required")
	}
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "sample.txt"), []byte("LOCAL_FIXTURE\n"), 0600); e != nil {
		t.Fatal(e)
	}
	workspace, e := tools.NewWorkspace(root, nil, 1024, 100, 1<<16)
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("YIFOLD_MCP_FIXTURE_SECRET", "synthetic-not-inherited")
	server := config.MCPServerConfig{Name: "fixture", Transport: config.MCPTransportStdio, Containment: config.MCPContainmentLocalStdio, Command: "python3", Args: []string{"-u", "-c", `import json, os, sys
calls=0
for line in sys.stdin:
    q=json.loads(line)
    if 'id' not in q: continue
    method=q['method']; r={"jsonrpc":"2.0","id":q['id']}
    if method=='initialize':
        r['result']={"protocolVersion":q['params']['protocolVersion'],"capabilities":{"tools":{}},"serverInfo":{"name":"local-fixture","version":"1"}}
    elif method=='tools/list':
        r['result']={"tools":[{"name":"read_sample","description":"read local sample","inputSchema":{"type":"object","additionalProperties":False}}]}
    elif method=='tools/call':
        assert q['params']['name']=='read_sample'
        calls+=1
        with open('/workspace/sample.txt') as f: sample=f.read().strip()
        assert 'YIFOLD_MCP_FIXTURE_SECRET' not in os.environ
        r['result']={"content":[{"type":"text","text":sample+':'+str(calls)}]}
    else:
        r['error']={"code":-32601,"message":"unsupported fixture method"}
    print(json.dumps(r),flush=True)
`}, CWD: ".", Exposure: config.MCPExposureDirect, ConnectPolicy: "ask", CallPolicy: "ask", StartupTimeout: "10s", ToolTimeout: "10s"}
	cmd := tools.ExecCommand{Workspace: workspace, Backend: tools.ExecBackendDocker, DockerImage: image, DockerMaxPIDs: 32, Grace: time.Second, EnvAllow: map[string]struct{}{"YIFOLD_MCP_FIXTURE_SECRET": {}}}
	manager, e := New(config.MCPConfig{Servers: []config.MCPServerConfig{server}}, workspace, cmd, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := manager.Close(); e != nil {
			t.Error(e)
		}
	})
	q := json.RawMessage(`{"server":"fixture"}`)
	p, ok, e := manager.Proposal(DiscoverTool, q)
	if e != nil || !ok || p.Effect != "ask" || !p.Stdio || manager.SideEffect(DiscoverTool) != contract.SideEffectProcess {
		t.Fatal("original discover approval/barrier changed", p, e)
	}
	// No operation is dispatched by metadata lookup.
	if len(manager.sessions) != 0 {
		t.Fatal("implicit process")
	}
	result := manager.Execute(t.Context(), DiscoverTool, q)
	if !result.OK {
		t.Fatal("actual contained discovery failed", result.Code, result.Preview)
	}
	var snap Snapshot
	if json.Unmarshal(result.Data, &snap) != nil || len(snap.Tools) != 1 {
		t.Fatal("actual local directory missing")
	}
	if e = manager.AcceptResult(DiscoverTool, result); e != nil {
		t.Fatal(e)
	}
	session := manager.sessions[server.Name]
	if session == nil || session.process == nil {
		t.Fatal("actual original contained process missing")
	}
	process := session.process
	alias := snap.Tools[0].Name
	p, ok, e = manager.Proposal(alias, json.RawMessage(`{}`))
	if e != nil || !ok || p.Effect != "ask" || !p.Stdio || manager.SideEffect(alias) != contract.SideEffectProcess {
		t.Fatal("original business approval/barrier changed", p, e)
	}
	result = manager.Execute(t.Context(), alias, json.RawMessage(`{}`))
	if !result.OK || result.Preview != "LOCAL_FIXTURE:1" {
		t.Fatal("actual single local tool result missing", result.Code, result.Preview)
	}
	if _, ok = process.ContainedMCPWitness(); ok {
		t.Fatal("live session masqueraded as reaped")
	}
	if e = manager.Close(); e != nil {
		t.Fatal(e)
	}
	witness, ok := process.ContainedMCPWitness()
	if !ok || !witness.Reaped || !witness.RunningObserved || witness.ImageID != image {
		t.Fatal("original local lifecycle not observed", witness)
	}
	raw, e := os.ReadFile(filepath.Join(root, "sample.txt"))
	if e != nil || string(raw) != "LOCAL_FIXTURE\n" {
		t.Fatal("original file changed")
	}
	t.Logf("actual local MCP discovery and business once; separate ask-shaped proposals and process barriers preserved; original exact container %s reaped; no external claim", witness.ContainerID)
}

func TestContainedMCPClosedManagerKeepsUnknownCleanup(t *testing.T) {
	// Deterministic state at the actual post-connect registration boundary. A
	// concurrent Close already marked the manager closed, and this original local
	// session's observed teardown has failed. Do not turn that into ordinary retry.
	for _, contained := range []bool{false, true} {
		manager := &Manager{closed: true, sessions: map[string]*wireSession{}}
		session := &wireSession{contained: contained}
		session.closeOnce.Do(func() { session.closeError = errors.New("synthetic unconfirmed original teardown") })
		got, e := manager.registerConnectedSession("original", "identity", session)
		if got != nil || e == nil || len(manager.sessions) != 0 {
			t.Fatal("closed original manager unexpectedly registered", e)
		}
		if errors.Is(e, errTerminationUnconfirmed) != contained {
			t.Fatal("contained unknown cleanup classification or old behavior changed", e)
		}
		result := connectionFailure(e)
		if contained && (result.OK || result.Code != contract.CodeTerminationUnconfirmed) {
			t.Fatal("unknown cleanup has retryable success", result)
		}
	}
}
