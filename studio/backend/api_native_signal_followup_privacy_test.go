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
	"github.com/fxbin/yifold/internal/domain"
)

func zeroNativeSignalResult(v any) bool { return reflect.ValueOf(v).IsZero() }

func TestNativeSignalActionsDTOPrivacy(t *testing.T) {
	exact := func(typ reflect.Type, names ...string) {
		t.Helper()
		if typ.NumField() != len(names) {
			t.Fatalf("unexpected field count in %s", typ)
		}
		for _, name := range names {
			if _, ok := typ.FieldByName(name); !ok {
				t.Fatal("missing field", name)
			}
		}
	}
	exact(reflect.TypeOf(NativeBoundSignalRequest{}), "ID", "Revision", "Confirm")
	followup := reflect.TypeOf(NativeSignalFollowupRequest{})
	exact(followup, "NativeSignalReviewRequest", "DecisionVersion", "Text", "Due", "Confirm")
	version, _ := followup.FieldByName("DecisionVersion")
	if version.Type != reflect.TypeOf((*uint64)(nil)) {
		t.Fatal("missing explicit version selection")
	}
	for _, name := range []string{"ReadSignalSourceHintNative", "ReadBoundSignalSourceNative", "PrepareSignalFollowupNative", "ReadSignalFollowupStatusNative"} {
		m, ok := reflect.TypeOf((*Service)(nil)).MethodByName(name)
		arity := 3
		if name == "ReadSignalSourceHintNative" {
			arity = 4
		}
		if !ok || m.Type.NumIn() != arity || m.Type.NumOut() != 2 {
			t.Fatal("unexpected bridge signature", name)
		}
	}
}

func requireNativeSignalActionDenied(t *testing.T, svc *Service, q NativeSignalReviewRequest, digest string) {
	t.Helper()
	ctx := t.Context()
	denied := func(got any, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "原生") || !zeroNativeSignalResult(got) {
			t.Fatal("server disclosed or invoked native action", err)
		}
	}
	req := NativeBoundSignalRequest{ID: q.ID, Revision: q.Revision}
	hint, err := svc.ReadSignalSourceHintNative(ctx, req.ID, req.Revision)
	denied(hint, err)
	// 即使守卫回归，也不得让合法合成 URL 发出实际 HTTP；取消应在 App 取材前生效。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	req.Confirm = digest
	source, err := svc.ReadBoundSignalSourceNative(canceled, req)
	denied(source, err)
	version := uint64(1)
	follow, err := svc.PrepareSignalFollowupNative(ctx, NativeSignalFollowupRequest{NativeSignalReviewRequest: q, DecisionVersion: &version, Text: "人工核实", Due: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)})
	denied(follow, err)
	status, err := svc.ReadSignalFollowupStatusNative(ctx, "followup_"+strings.Repeat("0", 64))
	denied(status, err)
}

func TestNativeSignalActionsServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server build only")
	}
	home := temporarySignalHome(t)
	path := filepath.Join(home, "not-a-directory")
	if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, path)
	}
	before := nativeSignalTree(t, home)
	req := NativeSignalReviewRequest{ID: domain.NewID("mandate"), Revision: 1, IntentID: domain.NewID("item"), SignalID: domain.NewID("item")}
	requireNativeSignalActionDenied(t, &Service{}, req, "sha256:"+strings.Repeat("0", 64))
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server modified isolated home")
	}
}

func TestNativeSignalSourceHintPrivacy(t *testing.T) {
	f := seedNativeSignal(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	before := nativeSignalTree(t, f.home)
	if !nativeAttentionEnabled {
		requireNativeSignalActionDenied(t, svc, f.review, f.digest)
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
			t.Fatal("server source side effect")
		}
		return
	}
	req := NativeBoundSignalRequest{ID: f.review.ID, Revision: f.review.Revision}
	hint, err := svc.ReadSignalSourceHintNative(ctx, req.ID, req.Revision)
	if err != nil || hint.ID != req.ID || hint.Revision != req.Revision || hint.URL != f.original.Source || hint.Match != "课程" || hint.Digest != f.digest || hint.CheckStartedAt.IsZero() || hint.CheckStartedAt.After(f.signal.Created) || !hint.Until.After(time.Now()) {
		t.Fatal("bound hint not exact", hint, err)
	}
	raw, err := json.Marshal(hint)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{req.ID, f.original.Source, f.digest} {
		if !strings.Contains(string(raw), expected) {
			t.Fatal("missing bound hint field", expected)
		}
	}
	for _, hidden := range []string{f.original.Text, f.intent.Text, f.constraint.Text, f.signal.Text, f.foreign.Text, f.wrong.Source} {
		if strings.Contains(string(raw), hidden) {
			t.Fatal("hint leaked unrelated or unselected text")
		}
	}
	// 只执行一定应被预检拒绝的请求，不提交有效公开读取。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := svc.ReadSignalSourceHintNative(canceled, req.ID, req.Revision); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("canceled hint", err)
	}
	req.Confirm = f.digest
	if got, err := svc.ReadBoundSignalSourceNative(canceled, req); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("canceled source", err)
	}
	for _, mutate := range []func(*NativeBoundSignalRequest){
		func(q *NativeBoundSignalRequest) { q.ID = "../fixture" },
		func(q *NativeBoundSignalRequest) { q.Revision-- },
	} {
		bad := req
		mutate(&bad)
		if got, err := svc.ReadSignalSourceHintNative(ctx, bad.ID, bad.Revision); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("invalid hint disclosed", err)
		}
		if got, err := svc.ReadBoundSignalSourceNative(ctx, bad); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("invalid source dispatched", err)
		}
	}
	wrong := req
	wrong.Confirm = "sha256:" + strings.Repeat("0", 64)
	if got, err := svc.ReadBoundSignalSourceNative(ctx, wrong); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("wrong confirm not rejected", err)
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
		t.Fatal("hint/invalid source changed files or model construction")
	}
	_, err = (app.Service{}).RunMandate(ctx, app.MandateCommand{StateDir: f.state, ID: f.review.ID, Action: "ack", Revision: f.review.Revision, Confirm: f.digest})
	if err != nil {
		t.Fatal(err)
	}
	after := nativeSignalTree(t, f.home)
	if got, err := svc.ReadBoundSignalSourceNative(ctx, req); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("acknowledged source dispatched", err)
	}
	if !reflect.DeepEqual(after, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
		t.Fatal("stale source side effect")
	}
}

func savedNativeFollowupDecision(t *testing.T, svc *Service, f nativeSignalFixture) NativeSignalFollowupRequest {
	t.Helper()
	v := uint64(0)
	decision := NativeSignalDecisionRequest{NativeSignalReviewRequest: f.review, Choice: "follow_up", Until: time.Now().Add(30 * time.Minute).UTC().Format(time.RFC3339Nano), ExpectedVersion: &v}
	before := nativeSignalTree(t, f.home)
	preview, err := svc.DecideSignalNative(t.Context(), decision)
	if err != nil || preview.Saved || preview.Version != 1 || !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) {
		t.Fatal("decision preview not read only", err)
	}
	decision.Confirm = preview.Digest
	saved, err := svc.DecideSignalNative(t.Context(), decision)
	if err != nil || !saved.Saved || saved.Version != 1 {
		t.Fatal(saved, err)
	}
	version := uint64(1)
	return NativeSignalFollowupRequest{NativeSignalReviewRequest: f.review, DecisionVersion: &version, Text: "合成待办：人工核实课程条件，不报名", Due: time.Now().Add(5 * time.Minute).UTC().Format(time.RFC3339Nano)}
}

func TestNativeSignalFollowupPrivacy(t *testing.T) {
	f := seedNativeSignal(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	if !nativeAttentionEnabled {
		before := nativeSignalTree(t, f.home)
		requireNativeSignalActionDenied(t, svc, f.review, f.digest)
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
			t.Fatal("server followup side effect")
		}
		return
	}
	organizer, err := app.SelectAssistant("organizer", "")
	if err != nil {
		t.Fatal(err)
	}
	todos := app.PersonalScope{StateDir: f.state, Agent: organizer, Category: "todo"}
	sentinel, err := todos.Add(app.PersonalEntry{Text: "合成哨兵"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	v := uint64(1)
	bad := NativeSignalFollowupRequest{NativeSignalReviewRequest: f.review, DecisionVersion: &v, Text: "合成未授权跟进", Due: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)}
	before := nativeSignalTree(t, f.home)
	if got, err := svc.PrepareSignalFollowupNative(ctx, bad); err == nil || !zeroNativeSignalResult(got) || !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) {
		t.Fatal("unconfirmed decision allowed follow-up", err)
	}
	req := savedNativeFollowupDecision(t, svc, f)
	before = nativeSignalTree(t, f.home)
	unchanged := func() {
		t.Helper()
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
			t.Fatal("unapproved follow-up changed files or constructed model")
		}
	}
	preview, err := svc.PrepareSignalFollowupNative(ctx, req)
	due, parseErr := time.Parse(time.RFC3339Nano, req.Due)
	if err != nil || parseErr != nil || preview.State != "preview" || preview.Digest == "" || preview.DecisionVersion != 1 || preview.TodoID != "" || preview.Text != req.Text || !preview.Due.Equal(due) {
		t.Fatal(preview, err)
	}
	if got, err := svc.ReadSignalFollowupStatusNative(ctx, preview.ID); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("preview created a receipt", err)
	}
	unchanged()
	req.Confirm = preview.Digest
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := svc.PrepareSignalFollowupNative(canceled, req); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("canceled followup confirmed", err)
	}
	unchanged()
	for _, mutate := range []func(*NativeSignalFollowupRequest){
		func(q *NativeSignalFollowupRequest) { q.DecisionVersion = nil },
		func(q *NativeSignalFollowupRequest) { v := uint64(0); q.DecisionVersion = &v },
		func(q *NativeSignalFollowupRequest) { v := uint64(2); q.DecisionVersion = &v },
		func(q *NativeSignalFollowupRequest) { q.Revision-- },
		func(q *NativeSignalFollowupRequest) { q.Text += " 改写" },
		func(q *NativeSignalFollowupRequest) {
			q.Due = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
		},
		func(q *NativeSignalFollowupRequest) { q.Due = "2027-01-01T13:00:00" },
		func(q *NativeSignalFollowupRequest) { q.Confirm = "sha256:" + strings.Repeat("0", 64) },
	} {
		bad := req
		mutate(&bad)
		if got, err := svc.PrepareSignalFollowupNative(ctx, bad); err == nil || !zeroNativeSignalResult(got) {
			t.Fatal("invalid followup confirmation", err)
		}
		unchanged()
	}
	created, err := svc.PrepareSignalFollowupNative(ctx, req)
	if err != nil || created.State != "created" || created.ID != preview.ID || created.TodoID == "" || created.TodoStatus != "open" || created.Digest != preview.Digest {
		t.Fatal(created, err)
	}
	rows, err := todos.All()
	if err != nil || len(rows) != 2 {
		t.Fatal("unexpected todo count", len(rows), err)
	}
	for _, r := range rows {
		if r.ID == sentinel.ID {
			if !reflect.DeepEqual(r, sentinel) {
				t.Fatal("unrelated todo changed")
			}
			continue
		}
		if r.ID != created.TodoID || r.Text != req.Text || r.At == nil || !r.At.Equal(due) || r.Closed != nil {
			t.Fatal("created todo mismatch")
		}
	}
	after := nativeSignalTree(t, f.home)
	receiptPath, err := filepath.Rel(f.home, filepath.Join(f.state, "assistant-v1", created.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before)+1 || after[receiptPath].Data == "" || strings.Contains(after[receiptPath].Data, req.Text) {
		t.Fatal("unexpected receipt or copied text")
	}
	for p, v := range before {
		if !strings.HasSuffix(p, "-todo.json") && after[p] != v {
			t.Fatal("unrelated state changed", p)
		}
	}
	cold := nativeSignalTestBridge(t, &calls)
	status, err := cold.ReadSignalFollowupStatusNative(ctx, created.ID)
	if err != nil || status.State != "created" || status.TodoID != created.TodoID || status.TodoStatus != "open" || status.Text != "" {
		t.Fatal(status, err)
	}
	if got, err := cold.ReadSignalFollowupStatusNative(canceled, created.ID); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("canceled read leaked receipt", err)
	}
	if got, err := cold.PrepareSignalFollowupNative(ctx, req); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("followup replay accepted", err)
	}
	if !reflect.DeepEqual(after, nativeSignalTree(t, f.home)) {
		t.Fatal("status or replay changed state")
	}
	if _, err = todos.Close(created.TodoID, false); err != nil {
		t.Fatal(err)
	}
	status, err = cold.ReadSignalFollowupStatusNative(ctx, created.ID)
	if err != nil || status.State != "created" || status.TodoStatus != "closed" || status.Text != "" {
		t.Fatal(status, err)
	}
	if _, err = todos.Close(created.TodoID, true); err != nil {
		t.Fatal(err)
	}
	afterDelete := nativeSignalTree(t, f.home)
	status, err = cold.ReadSignalFollowupStatusNative(ctx, created.ID)
	if err != nil || status.State != "created" || status.TodoStatus != "missing" || status.Text != "" {
		t.Fatal(status, err)
	}
	if got, err := cold.PrepareSignalFollowupNative(ctx, req); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("removed todo re-created", err)
	}
	if !reflect.DeepEqual(afterDelete, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
		t.Fatal("removed receipt replay or provider side effect")
	}
}

func TestNativeSignalFollowupStalePreview(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native build only")
	}
	f := seedNativeSignal(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	req := savedNativeFollowupDecision(t, svc, f)
	preview, err := svc.PrepareSignalFollowupNative(ctx, req)
	if err != nil || preview.State != "preview" {
		t.Fatal(preview, err)
	}
	req.Confirm = preview.Digest
	_, err = (app.Service{}).RunMandate(ctx, app.MandateCommand{StateDir: f.state, ID: f.review.ID, Action: "ack", Revision: f.review.Revision, Confirm: f.digest})
	if err != nil {
		t.Fatal(err)
	}
	before := nativeSignalTree(t, f.home)
	if got, err := svc.PrepareSignalFollowupNative(ctx, req); err == nil || !zeroNativeSignalResult(got) {
		t.Fatal("real stale preview accepted", err)
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
		t.Fatal("stale followup changed state")
	}
}
