//go:build darwin || linux

package mcpclient

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// Actual local mixed cleanup: an ordinary stdio session retains its old
// behavior, while a contained session has an actual host-only observation.
// Closing both does not permit claiming complete contained coverage.
func TestContainedMCPMixedCleanupKeepsLegacySuccess(t *testing.T) {
	image := os.Getenv("YIFOLD_CONTAINED_MCP_TEST_IMAGE")
	if image == "" {
		t.Skip("explicit already-local immutable fixture image required")
	}
	t.Setenv("PATH", "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin")
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CONTEXT", "")
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	workspace, e := tools.NewWorkspace(root, nil, 1024, 100, 1<<16)
	if e != nil {
		t.Fatal(e)
	}
	// Both are harmless local synthetic stdio protocol peers. The legacy peer
	// uses the original Docker stdio path, without a contained proof.
	server := config.MCPServerConfig{Name: "contained_fixture", Transport: config.MCPTransportStdio, Containment: config.MCPContainmentLocalStdio, Command: "python3", Args: []string{"-u", "-c", `import sys,json
for line in sys.stdin:
    q=json.loads(line)
    if 'id' not in q: continue
    r={'jsonrpc':'2.0','id':q['id']}
    if q['method']=='initialize':r['result']={'protocolVersion':q['params']['protocolVersion'],'capabilities':{'tools':{}},'serverInfo':{'name':'mixed-local','version':'1'}}
    elif q['method']=='tools/list':r['result']={'tools':[{'name':'fixture_lookup','inputSchema':{'type':'object'}}]}
    else:r['error']={'code':-32601,'message':'unsupported'}
    print(json.dumps(r),flush=True)
`}, CWD: ".", Exposure: config.MCPExposureDirect, ConnectPolicy: "ask", CallPolicy: "ask", StartupTimeout: "15s", ToolTimeout: "15s"}
	ordinary := server
	ordinary.Name = "ordinary_fixture"
	ordinary.Containment = ""
	tool := tools.ExecCommand{Workspace: workspace, Backend: tools.ExecBackendDocker, DockerImage: image, DockerMaxPIDs: 32, Grace: time.Second}
	manager, e := New(config.MCPConfig{Servers: []config.MCPServerConfig{server, ordinary}}, workspace, tool, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := manager.Close(); e != nil {
			t.Error(e)
		}
	})
	for _, name := range []string{server.Name, ordinary.Name} {
		args, _ := json.Marshal(map[string]string{"server": name})
		proposal, ok, e := manager.Proposal(DiscoverTool, args)
		if e != nil || !ok || proposal.Effect != "ask" || manager.SideEffect(DiscoverTool) != contract.SideEffectProcess {
			t.Fatal("original discovery gate changed")
		}
		result := manager.Execute(t.Context(), DiscoverTool, args)
		if !result.OK {
			t.Fatal("actual local mixed discovery", name, result.Code, result.Preview)
		}
		if (result.ContainedMCPLifecycleObservation != nil) != (name == server.Name) {
			t.Fatal("ordinary connection gained contained host proof")
		}
		if e = manager.AcceptResult(DiscoverTool, result); e != nil {
			t.Fatal(e)
		}
	}
	containedProcess := manager.sessions[server.Name].process
	ordinaryProcess := manager.sessions[ordinary.Name].process
	result := manager.Execute(t.Context(), contract.MCPQuiesceTool, json.RawMessage(`{}`))
	if !result.OK || result.Code != "ok" || string(result.Data) != `{"client_sessions_closed":2,"remote_release_unsupported":0}` || result.ContainedMCPLifecycleObservation != nil {
		t.Fatal("actual mixed close lost legacy success or gained complete proof", result)
	}
	if w, ok := containedProcess.ContainedMCPWitness(); !ok || !w.Reaped {
		t.Fatal("original contained physical cleanup missing", w)
	}
	if _, ok := ordinaryProcess.ContainedMCPWitness(); ok {
		t.Fatal("ordinary original session gained contained witness")
	}
	if len(manager.sessions) != 0 {
		t.Fatal("actual mixed session remained in manager")
	}
	t.Logf("actual contained + ordinary local stdio both closed, legacy exact count2, no mixed contained host metadata")
}
