package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

var signalTestHomeKeys = []string{"HOME", "USERPROFILE", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "APPDATA", "LOCALAPPDATA"}

func temporarySignalHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, home)
	}
	return home
}

type nativeSignalTestFile struct {
	Mode fs.FileMode
	Data string
}

func nativeSignalTree(t *testing.T, home string) map[string]nativeSignalTestFile {
	t.Helper()
	out := map[string]nativeSignalTestFile{}
	err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(home, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		e := nativeSignalTestFile{Mode: info.Mode()}
		if !d.IsDir() {
			if !info.Mode().IsRegular() {
				t.Fatal("unexpected fixture object", rel)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			e.Data = string(raw)
		}
		out[rel] = e
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func nativeSignalTestBridge(t *testing.T, calls *atomic.Int32) *Service {
	t.Helper()
	api := NewAPI(app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		calls.Add(1)
		return nil, errors.New("provider forbidden by fixture")
	}}, nil, nil)
	t.Cleanup(func() { api.controller.Shutdown(time.Second) })
	return NewService(api)
}

type nativeSignalFixture struct {
	home, state, digest                                                string
	review                                                             NativeSignalReviewRequest
	original, intent, constraint, signal, foreign, wrong, expired, old app.PersonalRecord
}

// 真实本地资料及 TrackSignal；测试专用合成检查点不调用网络或模型。
func seedNativeSignal(t *testing.T) nativeSignalFixture {
	t.Helper()
	f := nativeSignalFixture{home: temporarySignalHome(t)}
	f.state = app.DefaultStateDir()
	rel, err := filepath.Rel(f.home, f.state)
	if err != nil || !filepath.IsAbs(f.state) || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatal("fixture escaped isolated home", rel, err)
	}
	explorer, err := app.SelectAssistant("explorer", "")
	if err != nil {
		t.Fatal(err)
	}
	organizer, err := app.SelectAssistant("organizer", "")
	if err != nil {
		t.Fatal(err)
	}
	scope := app.PersonalScope{StateDir: f.state, Agent: explorer, Category: "memory"}
	other := app.PersonalScope{StateDir: f.state, Agent: organizer, Category: "memory"}
	add := func(s app.PersonalScope, e app.PersonalEntry, ttl time.Duration) app.PersonalRecord {
		t.Helper()
		r, err := s.Add(e, ttl)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	changed := app.PersonalEntry{Kind: "signal", Source: "https://example.org/fixture", Text: "课程报名已开始，请人工核查"}
	f.original = add(scope, app.PersonalEntry{Kind: "signal", Source: changed.Source, Text: "课程报名未开始"}, 4*time.Hour)
	f.intent = add(scope, app.PersonalEntry{Kind: "intent", Text: "合成意愿：寻找课程"}, 4*time.Hour)
	f.constraint = add(scope, app.PersonalEntry{Kind: "constraint", Text: "合成约束：不报名"}, 4*time.Hour)
	f.old = add(scope, changed, 4*time.Hour)
	f.foreign = add(other, app.PersonalEntry{Kind: "intent", Text: "PRIVATE_OTHER_ROLE_FIXTURE"}, 4*time.Hour)
	svc := app.Service{}
	m, err := svc.TrackSignal(t.Context(), app.SignalRequest{StateDir: f.state, RecordID: f.original.ID, URL: f.original.Source, Match: "课程", Title: "合成委托", Every: time.Hour, Duration: 2 * time.Hour, Checks: 2})
	if err != nil {
		t.Fatal(err)
	}
	f.digest, err = canonicaljson.Fingerprint("explorer-source-v1-"+m.AgentDigest, changed)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	if !at.After(f.old.Created) {
		time.Sleep(time.Millisecond)
		at = time.Now().UTC()
	}
	if err = m.Mandate.BeginSignal(at); err != nil {
		t.Fatal(err)
	}
	if err = m.Mandate.FinishSignal(personal.SignalChanged, f.digest); err != nil {
		t.Fatal(err)
	}
	// 合成观察的原始格式与生产检查点一致，并由 App 实际加载验收。
	type checkpoint struct {
		Version int              `json:"version"`
		Name    string           `json:"name"`
		Value   personal.Mandate `json:"value"`
		Digest  string           `json:"digest,omitempty"`
	}
	name := m.ID + ".json"
	box := checkpoint{Version: 1, Name: name, Value: m.Mandate}
	box.Digest, err = canonicaljson.Fingerprint("yifold-assistant-checkpoint-v1", box)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(box)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.state, "assistant-v1", name), raw, 0600); err != nil {
		t.Fatal(err)
	}
	cold, err := svc.RunMandate(t.Context(), app.MandateCommand{StateDir: f.state, ID: m.ID, Action: "status"})
	if err != nil || cold.Phase != personal.SignalReview || cold.Revision != m.Revision || len(cold.History) != 1 || cold.History[0].Digest != f.digest {
		t.Fatal(cold, err)
	}
	f.signal = add(scope, changed, 4*time.Hour)
	f.wrong = add(scope, app.PersonalEntry{Kind: "signal", Source: "https://example.org/other", Text: changed.Text}, 4*time.Hour)
	// 最后写入极短 TTL，保留过期记录供读取端实际过滤。
	f.expired = add(scope, app.PersonalEntry{Kind: "intent", Text: "EXPIRED_INTENT_FIXTURE"}, time.Nanosecond)
	time.Sleep(time.Millisecond)
	f.review = NativeSignalReviewRequest{ID: m.ID, Revision: cold.Revision, IntentID: f.intent.ID, ConstraintID: f.constraint.ID, SignalID: f.signal.ID}
	return f
}

func TestNativeSignalDTOPrivacy(t *testing.T) {
	exact := func(typ reflect.Type, names ...string) {
		t.Helper()
		if typ.NumField() != len(names) {
			t.Fatalf("unexpected request field count in %s", typ)
		}
		for _, name := range names {
			if _, ok := typ.FieldByName(name); !ok {
				t.Fatal("missing request field", name)
			}
		}
	}
	exact(reflect.TypeOf(NativeSignalReviewRequest{}), "ID", "Revision", "IntentID", "SignalID", "ConstraintID")
	decision := reflect.TypeOf(NativeSignalDecisionRequest{})
	exact(decision, "NativeSignalReviewRequest", "Choice", "Until", "Confirm", "ExpectedVersion")
	version, _ := decision.FieldByName("ExpectedVersion")
	if version.Type != reflect.TypeOf((*uint64)(nil)) {
		t.Fatal("mandatory explicit zero version lost")
	}
	for _, name := range []string{"ReadSignalReviewChoices", "ReviewSignalNative", "SignalDecisionStatusNative", "DecideSignalNative"} {
		m, ok := reflect.TypeOf((*Service)(nil)).MethodByName(name)
		if !ok || m.Type.NumIn() != 3 || m.Type.NumOut() != 2 {
			t.Fatal("expanded native signature", name)
		}
	}
}

func requireNativeSignalDenied(t *testing.T, svc *Service, q NativeSignalReviewRequest, ctx context.Context) {
	t.Helper()
	version := uint64(0)
	choices, err := svc.ReadSignalReviewChoices(ctx, q.ID)
	if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(choices, app.SignalReviewChoices{}) {
		t.Fatal("server choices not blocked", err)
	}
	review, err := svc.ReviewSignalNative(ctx, q)
	if err == nil || !strings.Contains(err.Error(), "原生") || !reflect.DeepEqual(review, app.SignalReview{}) {
		t.Fatal("server review not blocked", err)
	}
	status, err := svc.SignalDecisionStatusNative(ctx, q)
	if err == nil || !strings.Contains(err.Error(), "原生") || status != (app.SignalDecisionStatus{}) {
		t.Fatal("server status not blocked", err)
	}
	decision, err := svc.DecideSignalNative(ctx, NativeSignalDecisionRequest{NativeSignalReviewRequest: q, Choice: "defer", Until: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano), ExpectedVersion: &version})
	if err == nil || !strings.Contains(err.Error(), "原生") || decision != (app.SignalDecisionPreview{}) {
		t.Fatal("server decision not blocked", err)
	}
}

func TestNativeSignalServerGuardBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server build only")
	}
	home := temporarySignalHome(t)
	badHome := filepath.Join(home, "non-directory")
	if err := os.WriteFile(badHome, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, badHome)
	}
	before := nativeSignalTree(t, home)
	q := NativeSignalReviewRequest{ID: domain.NewID("mandate"), Revision: 1, IntentID: domain.NewID("item"), SignalID: domain.NewID("item"), ConstraintID: domain.NewID("item")}
	requireNativeSignalDenied(t, &Service{}, q, t.Context())
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server modified isolated root")
	}
}

func TestNativeSignalReviewPrivacy(t *testing.T) {
	f := seedNativeSignal(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	before := nativeSignalTree(t, f.home)
	unchanged := func() {
		t.Helper()
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
			t.Fatal("unexpected write or model construction")
		}
	}
	if !nativeAttentionEnabled {
		requireNativeSignalDenied(t, svc, f.review, ctx)
		unchanged()
		return
	}
	choices, err := svc.ReadSignalReviewChoices(ctx, f.review.ID)
	if err != nil || choices.ID != f.review.ID || choices.Revision != f.review.Revision || len(choices.Intents) != 1 || len(choices.Constraints) != 1 || len(choices.Signals) != 1 || choices.Intents[0].ID != f.intent.ID || choices.Constraints[0].ID != f.constraint.ID || choices.Signals[0].ID != f.signal.ID {
		t.Fatal("unexpected choice scope", choices, err)
	}
	raw, err := json.Marshal(choices)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{f.foreign.ID, f.foreign.Text, f.wrong.ID, f.expired.ID, f.expired.Text, f.old.ID, f.original.ID, f.signal.Source} {
		if strings.Contains(string(raw), hidden) {
			t.Fatal("out-of-scope choice leaked", hidden)
		}
	}
	review, err := svc.ReviewSignalNative(ctx, f.review)
	if err != nil || !reflect.DeepEqual(review.Intent, f.intent) || review.Constraint == nil || !reflect.DeepEqual(*review.Constraint, f.constraint) || !reflect.DeepEqual(review.Signal, f.signal) || !reflect.DeepEqual(review.Original, f.original) || review.Change.Digest != f.digest || review.Assessment != "insufficient_evidence" {
		t.Fatal("selected review not exact", err)
	}
	initial, err := svc.SignalDecisionStatusNative(ctx, f.review)
	if err != nil || initial.State != "missing" || initial.Choice != "" || initial.Version != 0 {
		t.Fatal(initial, err)
	}
	for _, mutate := range []func(*NativeSignalReviewRequest){
		func(q *NativeSignalReviewRequest) { q.ID = "../fixture" },
		func(q *NativeSignalReviewRequest) { q.Revision-- },
		func(q *NativeSignalReviewRequest) { q.IntentID = f.foreign.ID },
		func(q *NativeSignalReviewRequest) { q.IntentID = f.expired.ID },
		func(q *NativeSignalReviewRequest) { q.ConstraintID = f.intent.ID },
		func(q *NativeSignalReviewRequest) { q.SignalID = f.wrong.ID },
		func(q *NativeSignalReviewRequest) { q.SignalID = f.old.ID },
		func(q *NativeSignalReviewRequest) { q.SignalID = f.original.ID },
	} {
		bad := f.review
		mutate(&bad)
		got, err := svc.ReviewSignalNative(ctx, bad)
		if err == nil || !reflect.DeepEqual(got, app.SignalReview{}) {
			t.Fatal("invalid selection disclosed review", err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := svc.ReadSignalReviewChoices(cancelled, f.review.ID); err == nil || !reflect.DeepEqual(got, app.SignalReviewChoices{}) {
		t.Fatal("cancelled choices disclosed", err)
	}
	if got, err := svc.ReviewSignalNative(cancelled, f.review); err == nil || !reflect.DeepEqual(got, app.SignalReview{}) {
		t.Fatal("cancelled review disclosed", err)
	}
	if got, err := svc.SignalDecisionStatusNative(cancelled, f.review); err == nil || got != (app.SignalDecisionStatus{}) {
		t.Fatal("cancelled status disclosed", err)
	}
	version := uint64(0)
	decision := NativeSignalDecisionRequest{NativeSignalReviewRequest: f.review, Choice: "defer", Until: time.Now().Add(30 * time.Minute).UTC().Format(time.RFC3339Nano), ExpectedVersion: &version}
	preview, err := svc.DecideSignalNative(ctx, decision)
	if err != nil || preview.Saved || preview.Digest == "" || preview.Version != 1 || preview.ID != f.review.ID || preview.IntentID != f.review.IntentID || preview.SignalID != f.review.SignalID || preview.ConstraintID != f.review.ConstraintID || preview.Choice != "defer" {
		t.Fatal(preview, err)
	}
	unchanged()
	decision.Confirm = preview.Digest
	for _, mutate := range []func(*NativeSignalDecisionRequest){
		func(q *NativeSignalDecisionRequest) { q.ExpectedVersion = nil },
		func(q *NativeSignalDecisionRequest) { q.Confirm = "sha256:" + strings.Repeat("0", 64) },
		func(q *NativeSignalDecisionRequest) { q.Choice = "follow_up" },
		func(q *NativeSignalDecisionRequest) { q.Revision-- },
		func(q *NativeSignalDecisionRequest) {
			q.Until = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
		},
	} {
		bad := decision
		mutate(&bad)
		got, err := svc.DecideSignalNative(ctx, bad)
		if err == nil || got != (app.SignalDecisionPreview{}) {
			t.Fatal("invalid confirmation returned result", err)
		}
		unchanged()
	}
	if got, err := svc.DecideSignalNative(cancelled, decision); err == nil || got != (app.SignalDecisionPreview{}) {
		t.Fatal("cancelled confirmation returned result", err)
	}
	unchanged()
	saved, err := svc.DecideSignalNative(ctx, decision)
	if err != nil || !saved.Saved || saved.Digest != preview.Digest || saved.Version != 1 {
		t.Fatal(saved, err)
	}
	after := nativeSignalTree(t, f.home)
	decisionPath, err := filepath.Rel(f.home, filepath.Join(f.state, "assistant-v1", "signal-decisions-"+f.review.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before)+1 || after[decisionPath].Data == "" {
		t.Fatal("unexpected files after explicit decision")
	}
	for p, v := range before {
		if got := after[p]; got != v {
			t.Fatal("unrelated file modified", p)
		}
	}
	for _, hidden := range []string{f.intent.Text, f.constraint.Text, f.signal.Text, f.foreign.Text, f.signal.Source} {
		if strings.Contains(after[decisionPath].Data, hidden) {
			t.Fatal("decision copied local data")
		}
	}
	cold := nativeSignalTestBridge(t, &calls)
	status, err := cold.SignalDecisionStatusNative(ctx, f.review)
	if err != nil || status.State != "active" || status.Choice != "defer" || status.Version != 1 {
		t.Fatal(status, err)
	}
	if got, err := cold.DecideSignalNative(ctx, decision); err == nil || got != (app.SignalDecisionPreview{}) {
		t.Fatal("saved confirmation replay accepted", err)
	}
	if !reflect.DeepEqual(after, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
		t.Fatal("cold read/replay side effect")
	}
	// 真正的旧预览在仍有效时生成，再推进原委托；即使决定版本仍精确，也不能提交旧确认。
	version = 1
	correction := decision
	correction.Choice, correction.Confirm = "irrelevant", ""
	correctionPreview, err := cold.DecideSignalNative(ctx, correction)
	if err != nil || correctionPreview.Saved || correctionPreview.Version != 2 || !reflect.DeepEqual(after, nativeSignalTree(t, f.home)) {
		t.Fatal("correction preview not read-only", err)
	}
	correction.Confirm = correctionPreview.Digest
	_, err = (app.Service{}).RunMandate(ctx, app.MandateCommand{StateDir: f.state, ID: f.review.ID, Action: "ack", Revision: f.review.Revision, Confirm: f.digest})
	if err != nil {
		t.Fatal(err)
	}
	afterAck := nativeSignalTree(t, f.home)
	stale, err := cold.SignalDecisionStatusNative(ctx, f.review)
	if err != nil || stale.State != "stale" || stale.Choice != "" || stale.Version != 1 {
		t.Fatal(stale, err)
	}
	if got, err := cold.DecideSignalNative(ctx, correction); err == nil || got != (app.SignalDecisionPreview{}) {
		t.Fatal("stale pre-existing confirmation accepted", err)
	}
	if !reflect.DeepEqual(afterAck, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
		t.Fatal("stale status or confirmation wrote or loaded provider")
	}
}
