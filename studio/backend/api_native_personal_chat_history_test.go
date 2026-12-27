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

func TestNativePersonalChatHistoryServerBeforeDisk(t *testing.T) {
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
	got, err := svc.ListPersonalChatHistoryNative(t.Context())
	if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(got, app.NativePersonalChatHistory{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(got, err)
	}
}

func TestNativePersonalChatHistoryOnlyClaimMetadataReadOnly(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	before := nativeSignalTree(t, home)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := svc.ListPersonalChatHistoryNative(cancelled); err == nil {
		t.Fatal("cancelled list passed")
	}
	got, err := svc.ListPersonalChatHistoryNative(t.Context())
	if err != nil || got.Coverage != "complete" || got.Items == nil || got.Gaps == nil || len(got.Items) != 0 || len(got.Gaps) != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(got, err)
	}
	root := filepath.Join(app.DefaultStateDir(), "assistant-v1")
	if rel, err := filepath.Rel(home, root); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatal("fixture root escaped", rel, err)
	}
	cli := "chat_1_" + strings.Repeat("a", 22)
	broken := "chat_2_" + strings.Repeat("b", 22)
	for _, dir := range []string{cli, broken} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, cli, "journal.sqlite"), []byte("SYNTHETIC_CLI_BODY"), 0600); err != nil {
		t.Fatal(err)
	}
	before = nativeSignalTree(t, home)
	got, err = svc.ListPersonalChatHistoryNative(t.Context())
	if err != nil || got.Coverage != "complete" || len(got.Items) != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(got, err)
	}
	if err := os.WriteFile(filepath.Join(root, broken, "native-first-turn.json"), []byte(`{"secret":"SYNTHETIC_BAD_CLAIM"}`), 0600); err != nil {
		t.Fatal(err)
	}
	before = nativeSignalTree(t, home)
	got, err = svc.ListPersonalChatHistoryNative(t.Context())
	if err != nil || got.Coverage != "partial" || len(got.Items) != 0 || len(got.Gaps) == 0 {
		t.Fatal(got, err)
	}
	raw, err := json.Marshal(got)
	if err != nil || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(err)
	}
	for _, forbidden := range []string{cli, broken, home, "SYNTHETIC_CLI_BODY", "SYNTHETIC_BAD_CLAIM", "question", "answer", "review_digest", "usage", "provider_id"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("unexpected exposure: %s", forbidden)
		}
	}
}
