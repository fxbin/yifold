package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativeDiscoveryAdoptionHistoryExactRequest(t *testing.T) {
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(NativeDiscoveryAdoptionHistoryRequest{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	var q NativeDiscoveryAdoptionHistoryRequest
	if err = json.Unmarshal(encoded, &q); err != nil || q.Workspace != workspace {
		t.Fatal(q, err)
	}
	ws, _ := json.Marshal(workspace)
	for _, raw := range []string{
		`{}`, `[]`, `null`, `{"workspace":null}`, `{"workspace":4}`, `{"workspace":"."}`,
		`{"workspace":` + string(ws) + `,"state_dir":"synthetic"}`,
		`{"workspace":` + string(ws) + `,"workspace":` + string(ws) + `}`,
		`{"Workspace":` + string(ws) + `}`,
		`{"workspace":` + string(ws) + `,"allow_model_send":true}`,
		string(encoded) + ` {}`,
	} {
		var bad NativeDiscoveryAdoptionHistoryRequest
		if json.Unmarshal([]byte(raw), &bad) == nil || bad != (NativeDiscoveryAdoptionHistoryRequest{}) {
			t.Fatal("non-exact request accepted", raw)
		}
	}
}

func TestNativeDiscoveryAdoptionHistoryHostAndEmptyRead(t *testing.T) {
	home := temporarySignalHome(t)
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var builds atomic.Int32
	svc := nativeSignalTestBridge(t, &builds)
	ctx := t.Context()
	q := NativeDiscoveryAdoptionHistoryRequest{Workspace: workspace}
	if svc.NativeDiscoveryAdoptionHistoryAvailable(ctx) != nativeAttentionEnabled || (*Service)(nil).NativeDiscoveryAdoptionHistoryAvailable(ctx) {
		t.Fatal("availability must be native and initialized")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if svc.NativeDiscoveryAdoptionHistoryAvailable(cancelled) {
		t.Fatal("cancelled context marked available")
	}
	before := nativeSignalTree(t, home)
	for _, q := range []NativeDiscoveryAdoptionHistoryRequest{{}, {Workspace: "."}, {Workspace: workspace + string(filepath.Separator) + "."}} {
		if got, err := svc.ListDiscoveryAdoptionHistoryNative(ctx, q); err == nil || !reflect.DeepEqual(got, app.DiscoveryAdoptionHistory{}) {
			t.Fatal("invalid input read state", got, err)
		}
	}
	if got, err := svc.ListDiscoveryAdoptionHistoryNative(cancelled, q); err == nil || !reflect.DeepEqual(got, app.DiscoveryAdoptionHistory{}) {
		t.Fatal(got, err)
	}
	out, err := svc.ListDiscoveryAdoptionHistoryNative(ctx, q)
	if !nativeAttentionEnabled {
		if err == nil || !reflect.DeepEqual(out, app.DiscoveryAdoptionHistory{}) {
			t.Fatal("server exposed native history", out, err)
		}
	} else {
		expectCoverage := "complete"
		if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
			expectCoverage = "unavailable"
		}
		if err != nil || out.Coverage != expectCoverage || out.Workspace != workspace || out.WorkspaceHash == "" ||
			out.Entries == nil || len(out.Entries) != 0 || out.Gaps == nil || (expectCoverage == "complete") != (len(out.Gaps) == 0) {
			t.Fatal("wrong empty read", out, err)
		}
		raw, err := json.Marshal(out)
		var fields map[string]json.RawMessage
		if err != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != 5 || string(fields["entries"]) != "[]" {
			t.Fatal("wire not exact", string(raw), err)
		}
		for _, k := range []string{"workspace", "workspace_hash", "coverage", "entries", "gaps"} {
			if _, ok := fields[k]; !ok {
				t.Fatal("missing key", k)
			}
		}
		alias := filepath.Join(t.TempDir(), "workspace-alias")
		if os.Symlink(workspace, alias) == nil {
			if got, err := svc.ListDiscoveryAdoptionHistoryNative(ctx, NativeDiscoveryAdoptionHistoryRequest{Workspace: alias}); err == nil || !reflect.DeepEqual(got, app.DiscoveryAdoptionHistory{}) {
				t.Fatal("alias accepted", got, err)
			}
		}
	}
	if builds.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("read mutated state or assembled provider")
	}
}
