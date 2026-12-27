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

const nativeGoalMemoryReceiptPrivate = "synthetic-private-memory-body-path"

func TestNativeGoalWorkerMemoryReceiptContract(t *testing.T) {
	home := temporarySignalHome(t)
	workspace := filepath.Join(home, "synthetic-workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	base := NativeGoalWorkerMemoryReceiptRequest{
		Workspace: workspace, WorkspaceHash: "sha256:" + strings.Repeat("a", 64), RunID: string(domain.NewRunID()),
		CreationSeq: 1, CreationEventHash: strings.Repeat("b", 64),
	}
	encoded, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil || len(fields) != 5 {
		t.Fatalf("unexpected request shape: %v", err)
	}
	for _, field := range []string{"workspace", "workspace_hash", "run_id", "creation_seq", "creation_event_hash"} {
		if len(fields[field]) == 0 {
			t.Fatalf("missing exact request field %s", field)
		}
	}
	var decoded NativeGoalWorkerMemoryReceiptRequest
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded != base {
		t.Fatalf("exact raw request round trip: %v", err)
	}
	raw := string(encoded)
	for _, extra := range []string{"state_dir", "path", "ref", "body", "target", "candidate", "candidate_id"} {
		added := strings.TrimSuffix(raw, "}") + ",\"" + extra + "\":\"" + nativeGoalMemoryReceiptPrivate + "\"}"
		if err := json.Unmarshal([]byte(added), &decoded); err == nil || decoded != base || strings.Contains(err.Error(), nativeGoalMemoryReceiptPrivate) {
			t.Fatalf("unexpected raw extra-field decoding: %s, %v", extra, err)
		}
	}
	for _, malformed := range []string{
		strings.TrimSuffix(raw, "}") + `,"run_id":"` + base.RunID + `"}`,
		strings.Replace(raw, `"workspace_hash":`, `"Workspace_Hash":`, 1),
		strings.TrimSuffix(raw, `,"creation_event_hash":"`+base.CreationEventHash+`"}`) + "}",
		strings.Replace(raw, `"creation_seq":1`, `"creation_seq":1.0`, 1),
		strings.Replace(raw, `"creation_seq":1`, `"creation_seq":null`, 1),
		strings.Replace(raw, base.RunID, `run_1_\u000a`, 1),
		"[" + raw + "]", "null", raw + " {}", strings.Replace(raw, workspace, workspace+"/"+strings.Repeat("a", 16384), 1),
	} {
		if err := json.Unmarshal([]byte(malformed), &decoded); err == nil || decoded != base {
			t.Fatalf("unexpected malformed decoding: %v", err)
		}
	}
	// Go 导出的 Wails 绑定保持两个方法、单一闭合请求和 App 窄回执结果。
	typ := reflect.TypeOf((*Service)(nil))
	for _, name := range []string{"NativeGoalWorkerMemoryReceiptAvailable", "ReadGoalWorkerMemoryReceiptNative"} {
		m, ok := typ.MethodByName(name)
		if !ok || (name == "NativeGoalWorkerMemoryReceiptAvailable" && (m.Type.NumIn() != 2 || m.Type.NumOut() != 1 || m.Type.Out(0).Kind() != reflect.Bool)) ||
			(name == "ReadGoalWorkerMemoryReceiptNative" && (m.Type.NumIn() != 3 || m.Type.NumOut() != 2 || m.Type.In(2) != reflect.TypeOf(base) || m.Type.Out(0) != reflect.TypeOf(app.GoalWorkerMemoryReceipt{}))) {
			t.Fatalf("binding %s widened or missing", name)
		}
	}

	// Invalid user resource location catches accidental state/config creation without using actual HOME.
	privateHome := filepath.Join(home, nativeGoalMemoryReceiptPrivate)
	if err := os.WriteFile(privateHome, []byte(nativeGoalMemoryReceiptPrivate), 0600); err != nil {
		t.Fatal(err)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, privateHome)
	}
	var constructors atomic.Int32
	service := nativeSignalTestBridge(t, &constructors)
	before := nativeSignalTree(t, home)
	wantNative := nativeAttentionEnabled && (runtime.GOOS == "darwin" || runtime.GOOS == "linux")
	if service.NativeGoalWorkerMemoryReceiptAvailable(t.Context()) != wantNative {
		t.Fatal("native/server/unsupported capability gate mismatch")
	}
	var nilService *Service
	if nilService.NativeGoalWorkerMemoryReceiptAvailable(t.Context()) ||
		(&Service{}).NativeGoalWorkerMemoryReceiptAvailable(t.Context()) || service.NativeGoalWorkerMemoryReceiptAvailable(nil) {
		t.Fatal("uninitialized/canceled capability must be unavailable")
	}
	deny := func(ctx context.Context, q NativeGoalWorkerMemoryReceiptRequest, malformed bool) {
		t.Helper()
		got, err := service.ReadGoalWorkerMemoryReceiptNative(ctx, q)
		if err == nil || !reflect.DeepEqual(got, app.GoalWorkerMemoryReceipt{}) ||
			strings.Contains(err.Error(), nativeGoalMemoryReceiptPrivate) || strings.Contains(err.Error(), home) ||
			strings.Contains(err.Error(), workspace) {
			t.Fatalf("request returned data or leaked private host details: %v", err)
		}
		if wantNative && malformed && err.Error() != "请核对原工作区、运行和创建事件" {
			t.Fatalf("malformed shape did not fail before path resolution: %v", err)
		}
	}
	changes := []func(*NativeGoalWorkerMemoryReceiptRequest){
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.Workspace = "" },
		func(q *NativeGoalWorkerMemoryReceiptRequest) {
			q.Workspace = "relative/" + nativeGoalMemoryReceiptPrivate
		},
		func(q *NativeGoalWorkerMemoryReceiptRequest) {
			q.Workspace = workspace + "/../" + nativeGoalMemoryReceiptPrivate
		},
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.Workspace = workspace + "\n" },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.Workspace = workspace + "\u202e" },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.Workspace = workspace + string([]byte{0xff}) },
		func(q *NativeGoalWorkerMemoryReceiptRequest) {
			q.Workspace = workspace + "/" + strings.Repeat("w", 4096)
		},
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.WorkspaceHash = "sha256:short" },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.WorkspaceHash = "sha256:" + strings.Repeat("0", 64) },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.WorkspaceHash = "sha256:" + strings.Repeat("A", 64) },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.RunID = "" },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.RunID = "run_1_../" + nativeGoalMemoryReceiptPrivate },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.RunID += "\n" },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.CreationSeq = 0 },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.CreationSeq = 2 },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.CreationSeq = 1 << 53 },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.CreationEventHash = "sha256:" + q.CreationEventHash },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.CreationEventHash = strings.Repeat("0", 64) },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.CreationEventHash = strings.Repeat("A", 64) },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.CreationEventHash = strings.Repeat("b", 63) },
		func(q *NativeGoalWorkerMemoryReceiptRequest) { q.CreationEventHash += "\n" },
	}
	if !nativeGoalWorkerMemoryReceiptRequestOK(base) {
		t.Fatal("canonical valid request failed local shape check")
	}
	for i, mutate := range changes {
		q := base
		mutate(&q)
		if nativeGoalWorkerMemoryReceiptRequestOK(q) {
			t.Fatalf("malformed shape passed local preflight: %d", i)
		}
		deny(t.Context(), q, true)
	}
	deny(t.Context(), base, false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if service.NativeGoalWorkerMemoryReceiptAvailable(ctx) {
		t.Fatal("canceled context should report unavailable")
	}
	deny(ctx, base, false)
	if constructors.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("unavailable/rejected requests constructed provider or wrote data")
	}
}

// App's returned receipt envelope must exactly match the original selection.
func TestNativeGoalWorkerMemoryReceiptResultShape(t *testing.T) {
	q := NativeGoalWorkerMemoryReceiptRequest{WorkspaceHash: "sha256:" + strings.Repeat("a", 64), RunID: string(domain.NewRunID()),
		CreationSeq: 1, CreationEventHash: strings.Repeat("b", 64)}
	base := app.GoalWorkerMemoryReceipt{Status: "not_applicable", GoalWorkerMemoryReceiptQuery: app.GoalWorkerMemoryReceiptQuery{
		WorkspaceHash: q.WorkspaceHash, RunID: domain.RunID(q.RunID), CreationSeq: q.CreationSeq, CreationEventHash: q.CreationEventHash}}
	if !nativeGoalWorkerMemoryReceiptResultOK(q, base) {
		t.Fatal("exact not-applicable envelope must remain explicit")
	}
	// App's schema is the authority. Keep the native output type narrow and verify the
	// serialized ABI has only its intended historical coordinates/digests, never raw data.
	recorded := base
	recorded.Status = "recorded"
	recorded.Reference = &app.GoalWorkerMemoryReceiptReference{}
	if !nativeGoalWorkerMemoryReceiptResultOK(q, recorded) {
		t.Fatal("exact recorded envelope must be recognized")
	}
	encoded, err := json.Marshal(recorded)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	var reference map[string]json.RawMessage
	if json.Unmarshal(encoded, &fields) != nil || len(fields) != 6 ||
		json.Unmarshal(fields["reference"], &reference) != nil {
		t.Fatal("receipt JSON envelope widened or embedded coordinates disappeared")
	}
	for _, key := range []string{"status", "workspace_hash", "run_id", "creation_seq", "creation_event_hash", "reference"} {
		if len(fields[key]) == 0 {
			t.Fatalf("missing receipt envelope field %s", key)
		}
	}
	keys := []string{"source_task_id", "source_task_revision", "source_review_run_id", "source_criterion_id", "source_evidence_sha256",
		"target_task_id", "target_workflow_id", "target_prepared_revision", "candidate_id", "expires_at", "reference_digest",
		"material_sha256", "material_bytes", "previous_sequence_digest", "current_sequence_digest", "accepted_prefix", "statement_sha256", "wire_proof"}
	if len(reference) != len(keys) {
		t.Fatal("narrow historical reference projection widened")
	}
	for _, key := range keys {
		if len(reference[key]) == 0 {
			t.Fatalf("missing explicit historical field %s", key)
		}
	}
	for i, mutate := range []func(*app.GoalWorkerMemoryReceipt){
		func(v *app.GoalWorkerMemoryReceipt) { v.Status = "unknown" },
		func(v *app.GoalWorkerMemoryReceipt) { v.Status = "recorded" },
		func(v *app.GoalWorkerMemoryReceipt) { v.Reference = &app.GoalWorkerMemoryReceiptReference{} },
		func(v *app.GoalWorkerMemoryReceipt) { v.WorkspaceHash = "sha256:" + strings.Repeat("c", 64) },
		func(v *app.GoalWorkerMemoryReceipt) { v.RunID = domain.NewRunID() },
		func(v *app.GoalWorkerMemoryReceipt) { v.CreationSeq = 2 },
		func(v *app.GoalWorkerMemoryReceipt) { v.CreationEventHash = strings.Repeat("d", 64) },
	} {
		v := base
		mutate(&v)
		if nativeGoalWorkerMemoryReceiptResultOK(q, v) {
			t.Fatalf("inconsistent result envelope allowed: %d", i)
		}
	}
}
