package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/domain"
)

const nativeDeliveryContractSecret = "private-fixture-task-body-not-for-errors"

// Native only, closed request schema; no alternate state root/config/projected
// base or publication controls. These checks run in both native and server builds.
func TestNativeTaskDeliveryCheckContract(t *testing.T) {
	home := temporarySignalHome(t)
	workspace := filepath.Join(home, "synthetic-workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	base := NativeTaskDeliveryCheckRequest{Workspace: workspace, WorkspaceHash: "sha256:" + strings.Repeat("a", 64), TaskID: domain.NewID("task"), TaskRevision: 1, WorkflowID: domain.NewID("wf"), Sequence: 1, Head: strings.Repeat("b", 40)}
	encoded, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil || len(fields) != 7 {
		t.Fatalf("unexpected request field shape: %s %v", encoded, err)
	}
	for _, field := range []string{"workspace", "workspace_hash", "task_id", "task_revision", "workflow_id", "sequence", "head"} {
		if len(fields[field]) == 0 {
			t.Fatalf("missing exact field %s", field)
		}
	}
	var decoded NativeTaskDeliveryCheckRequest
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded != base {
		t.Fatalf("exact valid raw request did not round trip: %v", err)
	}
	raw := string(encoded)
	for _, malformed := range []string{
		strings.TrimSuffix(raw, "}") + `,"state_dir":"` + nativeDeliveryContractSecret + `"}`,
		strings.TrimSuffix(raw, "}") + `,"head":"` + base.Head + `"}`,
		strings.Replace(raw, `"workspace_hash":`, `"Workspace_Hash":`, 1),
		strings.TrimSuffix(raw, `,"head":"`+base.Head+`"}`) + `}`,
		`[` + raw + `]`,
	} {
		if err := json.Unmarshal([]byte(malformed), &decoded); err == nil || decoded != base || strings.Contains(err.Error(), nativeDeliveryContractSecret) {
			t.Fatalf("unexpected decoder behavior on unknown/duplicate/case/missing/type: %v", err)
		}
	}
	service := reflect.TypeOf((*Service)(nil))
	for _, name := range []string{"NativeTaskDeliveryCheckAvailable", "CheckTaskDeliveryNative"} {
		method, ok := service.MethodByName(name)
		if !ok || (name == "NativeTaskDeliveryCheckAvailable" && (method.Type.NumIn() != 2 || method.Type.NumOut() != 1 || method.Type.Out(0).Kind() != reflect.Bool)) || (name == "CheckTaskDeliveryNative" && (method.Type.NumIn() != 3 || method.Type.NumOut() != 2 || method.Type.In(2) != reflect.TypeOf(base) || method.Type.Out(0) != reflect.TypeOf(app.TaskDeliveryCheck{}))) {
			t.Fatalf("widened native method: %s", name)
		}
	}

	// Non-directory user paths make a state/config lookup fail. Shape rejection
	// must not require a successful lookup or expose a private path/record.
	badHome := filepath.Join(home, nativeDeliveryContractSecret)
	if err := os.WriteFile(badHome, []byte(nativeDeliveryContractSecret), 0600); err != nil {
		t.Fatal(err)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, badHome)
	}
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	wantNative := nativeAttentionEnabled && (runtime.GOOS == "darwin" || runtime.GOOS == "linux")
	if got := svc.NativeTaskDeliveryCheckAvailable(t.Context()); got != wantNative {
		t.Fatalf("unexpected availability for native/server unsupported: got %v want %v", got, wantNative)
	}
	before := nativeSignalTree(t, home)
	deny := func(ctx context.Context, q NativeTaskDeliveryCheckRequest) {
		t.Helper()
		result, err := svc.CheckTaskDeliveryNative(ctx, q)
		if err == nil || result != (app.TaskDeliveryCheck{}) || strings.Contains(err.Error(), nativeDeliveryContractSecret) || strings.Contains(err.Error(), home) || strings.Contains(err.Error(), workspace) {
			t.Fatalf("malformed/unavailable request returned data or leaked private context: err=%v", err)
		}
	}
	changes := []func(*NativeTaskDeliveryCheckRequest){
		func(q *NativeTaskDeliveryCheckRequest) { q.Workspace = "" },
		func(q *NativeTaskDeliveryCheckRequest) { q.Workspace = "relative/" + nativeDeliveryContractSecret },
		func(q *NativeTaskDeliveryCheckRequest) {
			q.Workspace = workspace + "/../" + nativeDeliveryContractSecret
		},
		func(q *NativeTaskDeliveryCheckRequest) { q.Workspace = workspace + "\n" + nativeDeliveryContractSecret },
		func(q *NativeTaskDeliveryCheckRequest) {
			q.Workspace = workspace + "\u202e" + nativeDeliveryContractSecret
		},
		func(q *NativeTaskDeliveryCheckRequest) { q.WorkspaceHash = "sha256:short" },
		func(q *NativeTaskDeliveryCheckRequest) { q.WorkspaceHash = "sha256:" + strings.Repeat("A", 64) },
		func(q *NativeTaskDeliveryCheckRequest) { q.TaskID = "" },
		func(q *NativeTaskDeliveryCheckRequest) { q.TaskID = "../" + nativeDeliveryContractSecret },
		func(q *NativeTaskDeliveryCheckRequest) { q.TaskRevision = 0 },
		func(q *NativeTaskDeliveryCheckRequest) { q.TaskRevision = (1 << 53) },
		func(q *NativeTaskDeliveryCheckRequest) { q.WorkflowID = "../" + nativeDeliveryContractSecret },
		func(q *NativeTaskDeliveryCheckRequest) { q.Sequence = 0 },
		func(q *NativeTaskDeliveryCheckRequest) { q.Sequence = (1 << 53) },
		func(q *NativeTaskDeliveryCheckRequest) { q.Head = strings.Repeat("0", 40) },
		func(q *NativeTaskDeliveryCheckRequest) { q.Head = strings.Repeat("b", 39) },
		func(q *NativeTaskDeliveryCheckRequest) { q.Head = strings.Repeat("B", 40) },
		func(q *NativeTaskDeliveryCheckRequest) { q.Head = strings.Repeat("b", 40) + "\n" },
	}
	if !nativeTaskDeliveryRequestOK(base) {
		t.Fatal("otherwise well-formed request failed pure shape check")
	}
	for i, change := range changes {
		q := base
		change(&q)
		if nativeTaskDeliveryRequestOK(q) {
			t.Fatalf("invalid workspace/identity/revision/sequence/OID passed preflight (case %d)", i)
		}
		deny(t.Context(), q)
	}
	// An otherwise well-formed request cannot use the unavailable root or a
	// canceled context. Server/unsupported builds also reject before resolving.
	deny(t.Context(), base)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	deny(canceled, base)
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("rejected native delivery check constructed provider or changed files")
	}
}
