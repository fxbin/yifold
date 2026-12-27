package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativeTodoReminderHistoryServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-directory")
	if err := os.WriteFile(bad, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, k := range signalTestHomeKeys {
		t.Setenv(k, bad)
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	a, e := svc.ListPersonalTodoReminderHistoryNative(t.Context())
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(a, app.NativeTodoReminderHistory{}) {
		t.Fatal(a, e)
	}
	w, e := svc.ListPersonalTodoReminderWaitHistoryNative(t.Context(), "mandate_1_"+strings.Repeat("a", 22))
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(w, app.NativeTodoReminderWaitHistory{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(w, e)
	}
}

func TestNativeTodoReminderHistoryIsolation(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	id := "mandate_1_" + strings.Repeat("a", 22)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := svc.ListPersonalTodoReminderHistoryNative(cancelled); e == nil {
		t.Fatal("cancelled authorization list")
	}
	if _, e := svc.ListPersonalTodoReminderWaitHistoryNative(cancelled, id); e == nil {
		t.Fatal("cancelled wait list")
	}
	for _, bad := range []string{"../other", "", "wait_1_" + strings.Repeat("a", 22), "mandate_1_" + strings.Repeat("a", 23)} {
		if _, e := svc.ListPersonalTodoReminderWaitHistoryNative(ctx, bad); e == nil {
			t.Fatal("invalid mandate accepted")
		}
	}
	a, e := svc.ListPersonalTodoReminderHistoryNative(ctx)
	if e != nil || a.Coverage != "complete" || a.Items == nil || len(a.Items) != 0 || a.Gaps == nil || len(a.Gaps) != 0 {
		t.Fatal(a, e)
	}
	w, e := svc.ListPersonalTodoReminderWaitHistoryNative(ctx, id)
	if e != nil || w.MandateID != id || w.Coverage != "complete" || w.Items == nil || len(w.Items) != 0 || w.Gaps == nil || len(w.Gaps) != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(w, e)
	}
	root := filepath.Join(app.DefaultStateDir(), "assistant-v1")
	if rel, e := filepath.Rel(home, root); e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatal("fixture escaped", rel, e)
	}
	if e := os.MkdirAll(root, 0700); e != nil {
		t.Fatal(e)
	}
	badMandate := "mandate_2_" + strings.Repeat("b", 22)
	badWait := "wait_3_" + strings.Repeat("c", 22)
	if e := os.WriteFile(filepath.Join(root, "native-todo-reminder-"+badMandate+".json"), []byte("SYNTHETIC_PRIVATE_BODY"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(filepath.Join(root, "native-todo-reminder-wait-"+badWait), 0700); e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, home)
	a, e = svc.ListPersonalTodoReminderHistoryNative(ctx)
	if e != nil || a.Coverage != "partial" || len(a.Items) != 0 || len(a.Gaps) == 0 {
		t.Fatal(a, e)
	}
	w, e = svc.ListPersonalTodoReminderWaitHistoryNative(ctx, id)
	if e != nil || w.MandateID != id || w.Coverage != "partial" || len(w.Items) != 0 || len(w.Gaps) == 0 {
		t.Fatal(w, e)
	}
	raw, e := json.Marshal([]any{a, w})
	if e != nil || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(e)
	}
	for _, forbidden := range []string{badMandate, badWait, home, "SYNTHETIC_PRIVATE_BODY", "review_digest", "owner", "running", "provider_id"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("unexpected exposure: %s", forbidden)
		}
	}
}
