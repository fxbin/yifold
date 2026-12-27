// [INPUT]: 隔离个人角色资料、公开变化的持久化夹具、原生桥接和公共 CLI。
// [OUTPUT]: 用户主动选材、核对、明确决定、过期确认拒绝和一次本地跟进。
// [POS]: 原生 Go Service 接口验收（非真实窗口）；不出网、不调用模型。
package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func nativeReviewFlowSnapshot(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	out := map[string][32]byte{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			out[path] = [32]byte{}
			return nil
		}
		raw, err := os.ReadFile(path)
		if err == nil {
			out[path] = sha256.Sum256(raw)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func nativeReviewFlowDecode(t *testing.T, v any, dst any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil || json.Unmarshal(raw, dst) != nil {
		t.Fatal("无法解码原生结果", err)
	}
	return string(raw)
}

func TestNativeSignalReviewCrossSurfaceFlow(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("本用例验收原生门面；server 边界有独立用例")
	}
	ctx := t.Context()
	home := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_STATE_HOME"} {
		t.Setenv(k, home)
	}
	state := app.DefaultStateDir()
	rel, err := filepath.Rel(home, state)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatal("默认个人状态未隔离", state, err)
	}
	models := 0
	application := app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		models++
		return nil, errors.New("原生核对和本地跟进不应构造模型")
	}}
	svc := NewService(NewAPI(application, nil, nil))
	d, err := app.SelectAssistant("explorer", "")
	if err != nil {
		t.Fatal(err)
	}
	scope := app.PersonalScope{StateDir: state, Agent: d, Category: "memory"}
	add := func(e app.PersonalEntry, ttl time.Duration) app.PersonalRecord {
		t.Helper()
		r, err := scope.Add(e, ttl)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	const url = "https://example.org/weekend-trial"
	old := add(app.PersonalEntry{Kind: "signal", Source: url, Text: "报名尚未开放公开体验课"}, 8*time.Hour)
	intent := add(app.PersonalEntry{Kind: "intent", Text: "核实是否有适合的周末体验课"}, time.Hour)
	constraint := add(app.PersonalEntry{Kind: "constraint", Text: "只看公开信息，不报名、不付费"}, time.Hour)
	time.Sleep(time.Millisecond)
	newerIntent := add(app.PersonalEntry{Kind: "intent", Text: "另一个未选目标：寻找纸质教材"}, time.Hour)
	newerConstraint := add(app.PersonalEntry{Kind: "constraint", Text: "另一个未选约束：仅远程"}, time.Hour)
	privateBackground := add(app.PersonalEntry{Kind: "background", Text: "候选列表也不应读取此私人背景"}, time.Hour)
	m, err := application.TrackSignal(ctx, app.SignalRequest{StateDir: state, Title: "核对周末体验课", RecordID: old.ID, URL: url, Match: "报名", Every: time.Hour, Duration: 4 * time.Hour, Checks: 3})
	if err != nil {
		t.Fatal(err)
	}
	// 仅模拟已发生的公开观察，避免实际 HTTP。其余记录及接口使用真实 App 入口。
	entry := app.PersonalEntry{Kind: "signal", Source: url, Text: "报名已开放周末体验课，原条件待核实"}
	digest, err := canonicaljson.Fingerprint("explorer-source-v1-"+d.Fingerprint(), entry)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.BeginSignal(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = m.FinishSignal(personal.SignalChanged, digest); err != nil {
		t.Fatal(err)
	}
	name := m.ID + ".json"
	envelope := struct {
		Version int              `json:"version"`
		Name    string           `json:"name"`
		Value   personal.Mandate `json:"value"`
		Digest  string           `json:"digest,omitempty"`
	}{Version: 1, Name: name, Value: m.Mandate}
	envelope.Digest, err = canonicaljson.Fingerprint("yifold-assistant-checkpoint-v1", envelope)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(state, "assistant-v1", name), raw, 0600); err != nil {
		t.Fatal(err)
	}
	signal := add(entry, time.Hour)
	wrongSource := add(app.PersonalEntry{Kind: "signal", Source: "https://example.org/different-course", Text: entry.Text}, time.Hour)
	wrongDigest := add(app.PersonalEntry{Kind: "signal", Source: url, Text: "报名已结束，与本次变化不同"}, time.Hour)
	otherRole, err := app.SelectAssistant("organizer", "")
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := (app.PersonalScope{StateDir: state, Agent: otherRole, Category: "memory"}).Add(app.PersonalEntry{Kind: "intent", Text: "其他角色私人目标"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	expired := add(app.PersonalEntry{Kind: "intent", Text: "已到期的私人意愿"}, time.Nanosecond)
	time.Sleep(time.Millisecond)
	before := nativeReviewFlowSnapshot(t, state)
	attention, err := svc.ReadAttention(ctx)
	if err != nil || len(attention.Issues) != 1 || attention.Issues[0].ID != m.ID {
		t.Fatal(attention, err)
	}
	attentionJSON := nativeReviewFlowDecode(t, attention, new(app.AttentionView))
	for _, private := range []string{old.Text, entry.Text, url, intent.Text, constraint.Text, newerIntent.Text, newerConstraint.Text, privateBackground.Text, foreign.Text, expired.Text} {
		if strings.Contains(attentionJSON, private) {
			t.Fatal("主动打开核对面板前关注清单泄露资料", private)
		}
	}
	choices, err := svc.ReadSignalReviewChoices(ctx, m.ID)
	if err != nil || choices.ID != m.ID || choices.Revision != m.Revision || !choices.Until.Equal(m.Spec.Until) || len(choices.Intents) != 2 || len(choices.Constraints) != 2 || len(choices.Signals) != 1 {
		t.Fatal(choices, err)
	}
	checkChoices := func(got []app.SignalReviewChoice, want ...app.PersonalRecord) {
		t.Helper()
		for _, candidate := range got {
			matched := false
			for _, r := range want {
				if candidate.ID == r.ID && candidate.Text == r.Text && candidate.Created.Equal(r.Created) && candidate.Expires.Equal(*r.Expires) && !candidate.Truncated {
					matched = true
				}
			}
			if !matched {
				t.Fatal("候选分组或原始时间不正确", candidate)
			}
		}
	}
	checkChoices(choices.Intents, intent, newerIntent)
	checkChoices(choices.Constraints, constraint, newerConstraint)
	checkChoices(choices.Signals, signal)
	// 候选可显示多条同类角色记录，但没有自动选取最新目标和约束。
	choicesJSON := nativeReviewFlowDecode(t, choices, new(map[string]any))
	for _, r := range []app.PersonalRecord{intent, constraint, newerIntent, newerConstraint, signal} {
		if !strings.Contains(choicesJSON, r.ID) || !strings.Contains(choicesJSON, r.Text) {
			t.Fatal("合法显式候选缺失", r.ID)
		}
	}
	for _, r := range []app.PersonalRecord{old, wrongSource, wrongDigest, privateBackground, foreign, expired} {
		if strings.Contains(choicesJSON, r.ID) || r.Text != entry.Text && strings.Contains(choicesJSON, r.Text) {
			t.Fatal("不适用记录进入候选", r.ID)
		}
	}
	if strings.Contains(choicesJSON, `"selected"`) || strings.Contains(choicesJSON, `"intent_id"`) || strings.Contains(choicesJSON, `"signal_id"`) {
		t.Fatal("候选响应不应替用户预选记录")
	}
	if strings.Contains(choicesJSON, url) || strings.Contains(choicesJSON, wrongSource.Source) || strings.Contains(choicesJSON, digest) || strings.Contains(choicesJSON, m.Spec.Signal.Baseline) || strings.Contains(choicesJSON, d.Fingerprint()) {
		t.Fatal("未正式选择前不应传输来源或内部摘要")
	}
	q := NativeSignalReviewRequest{ID: m.ID, Revision: m.Revision, IntentID: intent.ID, ConstraintID: constraint.ID, SignalID: signal.ID}
	for _, change := range []func(*NativeSignalReviewRequest){
		func(x *NativeSignalReviewRequest) { x.IntentID = "" },
		func(x *NativeSignalReviewRequest) { x.SignalID = "" },
		func(x *NativeSignalReviewRequest) { x.Revision-- },
		func(x *NativeSignalReviewRequest) { x.IntentID = foreign.ID },
		func(x *NativeSignalReviewRequest) { x.IntentID = constraint.ID },
		func(x *NativeSignalReviewRequest) { x.SignalID = old.ID },
		func(x *NativeSignalReviewRequest) { x.SignalID = wrongSource.ID },
	} {
		bad := q
		change(&bad)
		if _, err := svc.ReviewSignalNative(ctx, bad); err == nil {
			t.Fatal("原生接口接受未明确、过时或越界选择", bad)
		}
	}
	v, err := svc.ReviewSignalNative(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	var review app.SignalReview
	reviewJSON := nativeReviewFlowDecode(t, v, &review)
	if review.ID != m.ID || review.Revision != m.Revision || review.Intent.ID != intent.ID || review.Intent.Text != intent.Text || review.Constraint == nil || review.Constraint.ID != constraint.ID || review.Constraint.Text != constraint.Text || review.Original.ID != old.ID || review.Signal.ID != signal.ID || review.Signal.Text != signal.Text || review.Change.Digest != digest || review.Assessment != "insufficient_evidence" {
		t.Fatal("核对并非确切非最新选择", review)
	}
	for _, r := range []app.PersonalRecord{newerIntent, newerConstraint, privateBackground, foreign, expired, wrongDigest} {
		if strings.Contains(reviewJSON, r.Text) || strings.Contains(reviewJSON, r.ID) {
			t.Fatal("核对泄露未选资料", r.ID)
		}
	}
	noConstraint := q
	noConstraint.ConstraintID = ""
	unbound, err := svc.ReviewSignalNative(ctx, noConstraint)
	if err != nil {
		t.Fatal(err)
	}
	var unboundReview app.SignalReview
	unboundJSON := nativeReviewFlowDecode(t, unbound, &unboundReview)
	if unboundReview.Constraint != nil || strings.Contains(unboundJSON, constraint.Text) || strings.Contains(unboundJSON, newerConstraint.Text) {
		t.Fatal("省略约束不应产生隐式默认")
	}
	until := time.Now().UTC().Add(30 * time.Minute).Truncate(time.Second)
	var version uint64
	dr := NativeSignalDecisionRequest{NativeSignalReviewRequest: q, Choice: "follow_up", Until: until.Format(time.RFC3339), ExpectedVersion: &version}
	if got, err := svc.SignalDecisionStatusNative(ctx, q); err != nil {
		t.Fatal(got, err)
	} else {
		var status app.SignalDecisionStatus
		nativeReviewFlowDecode(t, got, &status)
		if status.State != "missing" || status.Version != 0 {
			t.Fatal(status)
		}
	}
	missingVersion := dr
	missingVersion.ExpectedVersion = nil
	if _, err := svc.DecideSignalNative(ctx, missingVersion); err == nil {
		t.Fatal("原生决定缺少明确版本")
	}
	pv, err := svc.DecideSignalNative(ctx, dr)
	if err != nil {
		t.Fatal(err)
	}
	var p app.SignalDecisionPreview
	nativeReviewFlowDecode(t, pv, &p)
	if p.Saved || p.Digest == "" || p.Version != 1 || p.IntentID != intent.ID || p.ConstraintID != constraint.ID || p.SignalID != signal.ID || p.Choice != "follow_up" || !p.Until.Equal(until) {
		t.Fatal(p)
	}
	bad := dr
	bad.IntentID = newerIntent.ID
	bad.Confirm = p.Digest
	if _, err := svc.DecideSignalNative(ctx, bad); err == nil {
		t.Fatal("预览摘要可移用到另一意愿")
	}
	bad = dr
	bad.Choice = "defer"
	bad.Confirm = p.Digest
	if _, err := svc.DecideSignalNative(ctx, bad); err == nil {
		t.Fatal("预览摘要可移用到另一选择")
	}
	if models != 0 || !reflect.DeepEqual(before, nativeReviewFlowSnapshot(t, state)) {
		t.Fatal("打开候选、核对、预览或错误确认改变了状态")
	}
	dr.Confirm = p.Digest
	saved, err := svc.DecideSignalNative(ctx, dr)
	if err != nil {
		t.Fatal(err)
	}
	var receipt app.SignalDecisionPreview
	nativeReviewFlowDecode(t, saved, &receipt)
	if !receipt.Saved || receipt.Version != 1 || receipt.Digest != p.Digest {
		t.Fatal(receipt)
	}
	if _, err := svc.DecideSignalNative(ctx, dr); err == nil {
		t.Fatal("旧确认被重放")
	}
	coldService := NewService(NewAPI(application, nil, nil))
	got, err := coldService.SignalDecisionStatusNative(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	var ds app.SignalDecisionStatus
	nativeReviewFlowDecode(t, got, &ds)
	if ds.State != "active" || ds.Choice != "follow_up" || ds.Version != 1 || !ds.Until.Equal(until) {
		t.Fatal(ds)
	}
	todos := app.PersonalScope{StateDir: state, Agent: otherRole, Category: "todo"}
	if rows, err := todos.All(); err != nil || len(rows) != 0 {
		t.Fatal("仅保存决定不应自动创建待办", rows, err)
	}
	// 原生真实写入必须可由现有公共 CLI 在同一个用户状态根继续；此处仍需明确确认。
	todoText := "人工核实周末体验课公开条件，不报名或付费"
	due := time.Now().UTC().Add(10 * time.Minute).Truncate(time.Second)
	args := []string{"assistant", "mandate", "follow-up", "--state-dir", state, "--id", m.ID, "--revision", strconv.FormatUint(m.Revision, 10), "--intent", intent.ID, "--constraint", constraint.ID, "--signal", signal.ID, "--version", "1", "--text", todoText, "--due", due.Format(time.RFC3339), "--json"}
	run := func(want int, argv ...string) string {
		t.Helper()
		var out, diag bytes.Buffer
		code := (cli.Command{Service: application, Stdout: &out, Stderr: &diag}).Run(ctx, argv)
		if code != want || code != 0 && (out.Len() != 0 || diag.Len() == 0) || code == 0 && (diag.Len() != 0 || strings.Count(out.String(), "\n") != 1 || !json.Valid(out.Bytes())) {
			t.Fatalf("CLI 退出码=%d want=%d stdout=%q stderr=%q", code, want, out.String(), diag.String())
		}
		return out.String()
	}
	before = nativeReviewFlowSnapshot(t, state)
	var fp app.SignalFollowupView
	if err := json.Unmarshal([]byte(run(cli.ExitOK, args...)), &fp); err != nil || fp.State != "preview" || fp.TodoID != "" || fp.Text != todoText || fp.Digest == "" {
		t.Fatal(fp, err)
	}
	if !reflect.DeepEqual(before, nativeReviewFlowSnapshot(t, state)) {
		t.Fatal("CLI 预览写入了状态")
	}
	confirm := append(append([]string{}, args...), "--confirm", fp.Digest)
	var created app.SignalFollowupView
	if err := json.Unmarshal([]byte(run(cli.ExitOK, confirm...)), &created); err != nil || created.State != "created" || created.ID != fp.ID || created.TodoID == "" || !created.Due.Equal(due) {
		t.Fatal(created, err)
	}
	var status app.SignalFollowupView
	if err := json.Unmarshal([]byte(run(cli.ExitOK, "assistant", "mandate", "follow-up-status", "--state-dir", state, "--id", created.ID, "--json")), &status); err != nil || status.State != "created" || status.TodoID != created.TodoID || status.Text != "" || status.TodoStatus != "open" {
		t.Fatal(status, err)
	}
	before = nativeReviewFlowSnapshot(t, state)
	run(cli.ExitFailed, confirm...)
	if !reflect.DeepEqual(before, nativeReviewFlowSnapshot(t, state)) {
		t.Fatal("CLI 重放改变了持久事实")
	}
	rows, err := todos.All()
	if err != nil || len(rows) != 1 || rows[0].ID != created.TodoID || rows[0].Text != todoText || rows[0].At == nil || !rows[0].At.Equal(due) {
		t.Fatal("同一原生决定应只产生一条明确跟进", rows, err)
	}
	// 预览更正后撤回所选资料，必须丢弃旧确认，且不撤销此前真实本地待办。
	version = 1
	correction := dr
	correction.Choice, correction.Confirm = "defer", ""
	cp, err := coldService.DecideSignalNative(ctx, correction)
	if err != nil {
		t.Fatal(err)
	}
	var cpv app.SignalDecisionPreview
	nativeReviewFlowDecode(t, cp, &cpv)
	if cpv.Saved || cpv.Version != 2 || cpv.Digest == "" {
		t.Fatal(cpv)
	}
	if _, err := scope.Close(constraint.ID, true); err != nil {
		t.Fatal(err)
	}
	before = nativeReviewFlowSnapshot(t, state)
	correction.Confirm = cpv.Digest
	if _, err := coldService.DecideSignalNative(ctx, correction); err == nil {
		t.Fatal("资料撤回后旧确认仍成功")
	}
	if !reflect.DeepEqual(before, nativeReviewFlowSnapshot(t, state)) {
		t.Fatal("旧原生确认改变了状态")
	}
	if actual, err := todos.All(); err != nil || !reflect.DeepEqual(rows, actual) || models != 0 {
		t.Fatal("预览和核对不得派发模型、改变或重复创建待办", err)
	}
	m, err = application.RunMandate(ctx, app.MandateCommand{StateDir: state, ID: m.ID, Action: "status"})
	if err != nil || m.Revision != q.Revision || m.Phase != personal.SignalReview || len(m.History) != 1 {
		t.Fatal("核对/决定/跟进不得替用户推进委托", m, err)
	}
}
