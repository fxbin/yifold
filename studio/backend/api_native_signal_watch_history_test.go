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
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

func TestNativeSignalWatchHistoryServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-directory")
	if e := os.WriteFile(bad, []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, k := range signalTestHomeKeys {
		t.Setenv(k, bad)
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	r, e := svc.ListSignalWatchHistoryNative(t.Context())
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.NativeSignalWatchHistory{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(r, e)
	}
}

func TestNativeSignalWatchHistoryLocalReadOnly(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	before := nativeSignalTree(t, home)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := svc.ListSignalWatchHistoryNative(cancelled); e == nil {
		t.Fatal("cancelled read accepted")
	}
	r, e := svc.ListSignalWatchHistoryNative(t.Context())
	if e != nil || r.Coverage != "complete" || r.Unconfirmed == nil || r.Ended == nil || len(r.Unconfirmed) != 0 || len(r.Ended) != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(r, e)
	}
	role, e := app.SelectAssistant("explorer", "")
	if e != nil {
		t.Fatal(e)
	}
	scope := app.PersonalScope{Agent: role, Category: contract.CapabilityMemory}
	if _, e = scope.Add(app.PersonalEntry{Kind: "intent", Text: "PRIVATE_FIXTURE_BODY"}, time.Hour); e != nil {
		t.Fatal(e)
	}
	id := "watch_" + strings.Repeat("a", 64)
	root := filepath.Join(app.DefaultStateDir(), "assistant-v1")
	if rel, e := filepath.Rel(home, root); e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatal("fixture root escaped", rel, e)
	}
	if e = os.Mkdir(filepath.Join(root, id), 0700); e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, home)
	r, e = svc.ListSignalWatchHistoryNative(t.Context())
	if e != nil || len(r.Unconfirmed) != 1 || len(r.Ended) != 0 || r.Unconfirmed[0].WatchID != id || r.Unconfirmed[0].Status != "unconfirmed" {
		t.Fatal(r, e)
	}
	raw, e := json.Marshal(r)
	if e != nil || strings.Contains(string(raw), "review_digest") || strings.Contains(string(raw), "PRIVATE_FIXTURE_BODY") || strings.Contains(string(raw), "source_url") || strings.Contains(string(raw), home) {
		t.Fatal("unexpected exposure", string(raw), e)
	}
	cold, e := svc.ReadSignalWatchStatusNative(t.Context(), id)
	if e != nil || cold.Status != "unconfirmed" || cold.WatchID != id || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(cold, e)
	}
}
