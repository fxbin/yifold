package desktop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativePersonalChatContinuationServerBeforeDisk(t *testing.T) {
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
	ctx := t.Context()
	id := "chat_1_" + strings.Repeat("a", 22)
	tail := "run_1_" + strings.Repeat("b", 22)
	next := "run_2_" + strings.Repeat("c", 22)
	proof := "sha256:" + strings.Repeat("d", 64)
	history := "sha256:" + strings.Repeat("e", 64)
	q := app.NativePersonalChatContinuationRequest{ChatID: id, TailRunID: tail, Question: "fixture"}
	l, e := svc.ReadPersonalChatConversationNative(ctx, id)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(l, app.NativePersonalChatConversationView{}) {
		t.Fatal(l, e)
	}
	p, e := svc.PreviewPersonalChatContinuationNative(ctx, q)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(p, app.NativePersonalChatContinuationPreview{}) {
		t.Fatal(p, e)
	}
	confirm := app.NativePersonalChatContinuationConfirmRequest{NativePersonalChatContinuationRequest: q, RunID: next, HistoryDigest: history, ReviewDigest: proof, AllowModelSend: true, AllowHistorySend: true}
	target := NativePersonalChatTurnReadRequest{ChatID: id, RunID: next}
	for _, fn := range []func() (app.NativePersonalChatTurnView, error){
		func() (app.NativePersonalChatTurnView, error) {
			return svc.ConfirmPersonalChatContinuationNative(ctx, confirm)
		},
		func() (app.NativePersonalChatTurnView, error) {
			return svc.ReadPersonalChatTurnStatusNative(ctx, target)
		},
		func() (app.NativePersonalChatTurnView, error) {
			return svc.RequestPersonalChatTurnStopNative(ctx, NativePersonalChatTurnStopRequest{NativePersonalChatTurnReadRequest: target, ReviewDigest: proof})
		},
	} {
		r, e := fn()
		if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.NativePersonalChatTurnView{}) {
			t.Fatal(r, e)
		}
	}
	if calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server accessed private state")
	}
}

func TestNativePersonalChatContinuationSharedOwnerAndMissing(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	for _, key := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "MINIMAX_API_KEY", "YIFOLD_API_KEY"} {
		t.Setenv(key, "")
	}
	before := nativeSignalTree(t, home)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	id := "chat_1_" + strings.Repeat("a", 22)
	tail := "run_1_" + strings.Repeat("b", 22)
	next := "run_2_" + strings.Repeat("c", 22)
	proof := "sha256:" + strings.Repeat("d", 64)
	history := "sha256:" + strings.Repeat("e", 64)
	q := app.NativePersonalChatContinuationRequest{ChatID: id, TailRunID: tail, Question: "隔离续问\n第二行"}
	l, e := svc.ReadPersonalChatConversationNative(ctx, id)
	if e != nil || l.Status != "not_found" || l.ChatID != id {
		t.Fatal(l, e)
	}
	for _, bad := range []app.NativePersonalChatContinuationRequest{
		{ChatID: "../fixture", TailRunID: tail, Question: "fixture"},
		{ChatID: id, TailRunID: "not-run", Question: "fixture"},
		{ChatID: id, TailRunID: tail, Question: " "},
		{ChatID: id, TailRunID: tail, Question: "bad\u202efixture"},
	} {
		if _, e = svc.PreviewPersonalChatContinuationNative(ctx, bad); e == nil {
			t.Fatal("invalid preview allowed")
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e = svc.ReadPersonalChatConversationNative(cancelled, id); e == nil {
		t.Fatal("cancelled read")
	}
	now := time.Now().UTC()
	confirm := app.NativePersonalChatContinuationConfirmRequest{NativePersonalChatContinuationRequest: q, RunID: next, HistoryDigest: history, ReviewDigest: proof, CreatedAt: now, ValidUntil: now.Add(5 * time.Minute), AllowModelSend: true}
	if _, e = svc.ConfirmPersonalChatContinuationNative(ctx, confirm); e == nil {
		t.Fatal("no explicit history consent")
	}
	confirm.AllowHistorySend = true
	bad := confirm
	bad.RunID = tail
	if _, e = svc.ConfirmPersonalChatContinuationNative(ctx, bad); e == nil {
		t.Fatal("old run used as candidate")
	}
	bad = confirm
	bad.HistoryDigest = proof
	if _, e = svc.ConfirmPersonalChatContinuationNative(ctx, bad); e == nil {
		t.Fatal("confused digest")
	}
	target := NativePersonalChatTurnReadRequest{ChatID: id, RunID: next}
	v, e := svc.ReadPersonalChatTurnStatusNative(ctx, target)
	if e != nil || v.Status != "not_found" || v.ChatID != id || v.RunID != next {
		t.Fatal(v, e)
	}
	// A synthetic live owner is distinguishable from any durable result, without touching disk.
	runCtx, run, e := svc.api.nativeSignalWatch.begin(ctx, nativePersonalChatTurnOwnerKey(id, next), proof)
	if e != nil {
		t.Fatal(e)
	}
	v, e = svc.ReadPersonalChatTurnStatusNative(ctx, target)
	if e != nil || v.Status != "running" || v.ChatID != id || v.RunID != next || v.ReviewDigest != proof {
		t.Fatal(v, e)
	}
	if _, e = svc.RequestPersonalChatStopNative(ctx, NativePersonalChatStopRequest{ChatID: id, ReviewDigest: proof}); e == nil || runCtx.Err() != nil {
		t.Fatal("first-turn stop affected continuation")
	}
	wrong := NativePersonalChatTurnStopRequest{NativePersonalChatTurnReadRequest: NativePersonalChatTurnReadRequest{ChatID: id, RunID: tail}, ReviewDigest: proof}
	if _, e = svc.RequestPersonalChatTurnStopNative(ctx, wrong); e == nil || runCtx.Err() != nil {
		t.Fatal("wrong run cancelled")
	}
	if _, e = svc.ConfirmPersonalChatContinuationNative(ctx, confirm); e == nil {
		t.Fatal("concurrent owner allowed")
	}
	v, e = svc.RequestPersonalChatTurnStopNative(ctx, NativePersonalChatTurnStopRequest{NativePersonalChatTurnReadRequest: target, ReviewDigest: proof})
	if e != nil || v.Status != "stopping" || runCtx.Err() == nil {
		t.Fatal(v, e)
	}
	svc.api.nativeSignalWatch.finish(run)
	v, e = svc.ReadPersonalChatTurnStatusNative(ctx, target)
	if e != nil || v.Status != "not_found" || v.ChatID != id || v.RunID != next || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(v, e)
	}
}
