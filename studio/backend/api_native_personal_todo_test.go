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
	"github.com/fxbin/yifold/internal/contract"
)

func TestNativePersonalTodoServerBeforeDisk(t *testing.T) {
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
	id := "item_1_" + strings.Repeat("a", 22)
	base := "sha256:" + strings.Repeat("a", 64)
	proof := "sha256:" + strings.Repeat("b", 64)
	add := app.NativeTodoAddRequest{BaseDigest: base, Text: "fixture"}
	complete := app.NativeTodoCompleteRequest{BaseDigest: base, RecordID: id}
	r, e := svc.ListPersonalTodosNative(ctx)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.NativeTodoList{}) {
		t.Fatal(r, e)
	}
	p, e := svc.PreviewPersonalTodoAddNative(ctx, add)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(p, app.NativeTodoAddPreview{}) {
		t.Fatal(p, e)
	}
	c, e := svc.PreviewPersonalTodoCompleteNative(ctx, complete)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(c, app.NativeTodoCompletePreview{}) {
		t.Fatal(c, e)
	}
	a, e := svc.ConfirmPersonalTodoAddNative(ctx, app.NativeTodoAddConfirmRequest{NativeTodoAddRequest: add, RecordID: id, ReviewDigest: proof})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(a, app.NativeTodoChangeReceipt{}) {
		t.Fatal(a, e)
	}
	a, e = svc.ConfirmPersonalTodoCompleteNative(ctx, app.NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: complete, ReviewDigest: proof})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(a, app.NativeTodoChangeReceipt{}) {
		t.Fatal(a, e)
	}
	v, e := svc.ReadPersonalTodoStatusNative(ctx, id)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(v, app.NativeTodoStatusView{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(v, e)
	}
}

func TestNativePersonalTodoLocalLifecycle(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	before := nativeSignalTree(t, home)
	l, e := svc.ListPersonalTodosNative(ctx)
	if e != nil || l.Status != "missing" || !contract.ValidEvidenceDigest(l.BaseDigest) || len(l.Items) != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(l, e)
	}
	for _, q := range []app.NativeTodoAddRequest{{BaseDigest: l.BaseDigest, Text: ""}, {BaseDigest: l.BaseDigest, Text: "fixture\nother"}, {BaseDigest: "invalid", Text: "fixture"}} {
		if _, e := svc.PreviewPersonalTodoAddNative(ctx, q); e == nil {
			t.Fatal("invalid preview", q)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := svc.ListPersonalTodosNative(cancelled); e == nil {
		t.Fatal("cancelled list")
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("invalid requests wrote")
	}
	due := time.Now().UTC().Add(-time.Minute)
	q := app.NativeTodoAddRequest{BaseDigest: l.BaseDigest, Text: "本机合成待办 校验", DueAt: &due}
	preview, e := svc.PreviewPersonalTodoAddNative(ctx, q)
	if e != nil || preview.Status != "reviewable" || !nativePersonalRecordID.MatchString(preview.RecordID) || preview.CreatedAt == nil || preview.ValidUntil == nil || preview.Candidate == nil || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(preview, e)
	}
	c := app.NativeTodoAddConfirmRequest{NativeTodoAddRequest: q, RecordID: preview.RecordID, CreatedAt: *preview.CreatedAt, ValidUntil: *preview.ValidUntil, ReviewDigest: preview.ReviewDigest}
	bad := c
	bad.Text = "其他事项"
	if _, e = svc.ConfirmPersonalTodoAddNative(ctx, bad); e == nil {
		t.Fatal("changed reviewed text accepted")
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("tampered preview wrote")
	}
	receipt, e := svc.ConfirmPersonalTodoAddNative(ctx, c)
	if e != nil || receipt.Status != "applied" || receipt.RecordID != c.RecordID || receipt.Record == nil || receipt.Record.State != "open" || receipt.Record.DueAt == nil || !receipt.Record.DueAt.Equal(due) {
		t.Fatal(receipt, e)
	}
	created := nativeSignalTree(t, home)
	cold, e := svc.ReadPersonalTodoStatusNative(ctx, c.RecordID)
	if e != nil || cold.Status != "found" || cold.Record == nil || !reflect.DeepEqual(*cold.Record, *receipt.Record) || cold.BaseDigest != receipt.NewDigest {
		t.Fatal(cold, e)
	}
	// Actual Today agenda observes the exact local open todo, then no longer lists it after completion.
	attention, e := svc.ReadAttention(ctx)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, row := range attention.Agenda {
		if row.ID == c.RecordID {
			found = true
		}
	}
	if !found {
		t.Fatal("created overdue todo missing from Today", attention.Agenda)
	}
	if _, e = svc.ConfirmPersonalTodoAddNative(ctx, c); e == nil {
		t.Fatal("stale add replay accepted")
	}
	q.BaseDigest = cold.BaseDigest
	existing, e := svc.PreviewPersonalTodoAddNative(ctx, q)
	if e != nil || existing.Status != "existing" || existing.RecordID != c.RecordID || existing.ReviewDigest != "" || !reflect.DeepEqual(created, nativeSignalTree(t, home)) {
		t.Fatal(existing, e)
	}
	finish := app.NativeTodoCompleteRequest{BaseDigest: cold.BaseDigest, RecordID: c.RecordID}
	p, e := svc.PreviewPersonalTodoCompleteNative(ctx, finish)
	if e != nil || p.Status != "reviewable" || p.ReviewedAt == nil || p.ValidUntil == nil || p.Record.ID != c.RecordID {
		t.Fatal(p, e)
	}
	closeReq := app.NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: finish, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest}
	completed, e := svc.ConfirmPersonalTodoCompleteNative(ctx, closeReq)
	if e != nil || completed.Status != "applied" || completed.Record == nil || completed.Record.State != "closed" || completed.Record.ClosedAt == nil || completed.Record.ID != c.RecordID || completed.Record.Text != q.Text || !completed.Record.CreatedAt.Equal(receipt.Record.CreatedAt) || completed.Record.DueAt == nil || !completed.Record.DueAt.Equal(due) {
		t.Fatal(completed, e)
	}
	after := nativeSignalTree(t, home)
	if _, e = svc.ConfirmPersonalTodoCompleteNative(ctx, closeReq); e == nil {
		t.Fatal("stale completion replay accepted")
	}
	cold, e = svc.ReadPersonalTodoStatusNative(ctx, c.RecordID)
	if e != nil || cold.Status != "found" || cold.Record == nil || cold.Record.State != "closed" || !reflect.DeepEqual(cold.Record, completed.Record) {
		t.Fatal(cold, e)
	}
	attention, e = svc.ReadAttention(ctx)
	if e != nil {
		t.Fatal(e)
	}
	for _, row := range attention.Agenda {
		if row.ID == c.RecordID {
			t.Fatal("closed todo still in Today")
		}
	}
	l, e = svc.ListPersonalTodosNative(ctx)
	if e != nil || l.Status != "checked" || len(l.Items) != 1 || l.Items[0].ID != c.RecordID || l.Items[0].State != "closed" || calls.Load() != 0 || !reflect.DeepEqual(after, nativeSignalTree(t, home)) {
		t.Fatal(l, e)
	}
}
