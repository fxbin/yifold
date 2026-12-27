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
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativeSelectedDiscoveryDTOPrivacy(t *testing.T) {
	exact := func(typ reflect.Type, names ...string) {
		t.Helper()
		if typ.NumField() != len(names) {
			t.Fatal("unexpected native selection DTO", typ)
		}
		for _, name := range names {
			if _, ok := typ.FieldByName(name); !ok {
				t.Fatal("missing field", name)
			}
		}
	}
	choices := reflect.TypeOf(NativeDiscoverySelectionChoicesRequest{})
	exact(choices, "NativeSignalReviewRequest", "DecisionVersion")
	version, _ := choices.FieldByName("DecisionVersion")
	if version.Type != reflect.TypeOf((*uint64)(nil)) {
		t.Fatal("decision version must be explicit")
	}
	exact(reflect.TypeOf(NativeSelectedDiscoveryPreviewRequest{}), "NativeDiscoverySelectionChoicesRequest", "Trial", "CaseID", "CounterexampleID")
	exact(reflect.TypeOf(app.DiscoveryEvidenceChoices{}), "ID", "IntentID", "ConstraintID", "SignalID", "Revision", "DecisionVersion", "Until", "Cases", "Counterexamples")
	exact(reflect.TypeOf(app.DiscoveryOfflinePreview{}), "ID", "MandateID", "Revision", "DecisionVersion", "Input", "InputDigest", "ReviewDigest")
	for _, name := range []string{"ReadSelectedDiscoveryChoicesNative", "PreviewSelectedDiscoveryNative"} {
		method, ok := reflect.TypeOf((*Service)(nil)).MethodByName(name)
		if !ok || method.Type.NumIn() != 3 || method.Type.NumOut() != 2 {
			t.Fatal("widened native selection bridge", name)
		}
	}
}

func requireNativeSelectedDiscoveryDenied(t *testing.T, svc *Service, q NativeSelectedDiscoveryPreviewRequest) {
	t.Helper()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	denied := func(v any, e error) {
		t.Helper()
		if e == nil || !strings.Contains(e.Error(), "原生") || !zeroNativeSignalResult(v) {
			t.Fatal("server entered native discovery selection", e)
		}
	}
	for _, ctx := range []context.Context{t.Context(), canceled} {
		v, e := svc.ReadSelectedDiscoveryChoicesNative(ctx, q.NativeDiscoverySelectionChoicesRequest)
		denied(v, e)
		p, e := svc.PreviewSelectedDiscoveryNative(ctx, q)
		denied(p, e)
	}
}

func TestNativeSelectedDiscoveryServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server build only")
	}
	home := temporarySignalHome(t)
	bad := filepath.Join(home, "not-a-directory")
	if e := os.WriteFile(bad, []byte("synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, key := range signalTestHomeKeys {
		t.Setenv(key, bad)
	}
	before := nativeSignalTree(t, home)
	version := uint64(1)
	q := NativeSelectedDiscoveryPreviewRequest{NativeDiscoverySelectionChoicesRequest: NativeDiscoverySelectionChoicesRequest{NativeSignalReviewRequest: NativeSignalReviewRequest{ID: "synthetic", Revision: 1, IntentID: "synthetic", ConstraintID: "synthetic", SignalID: "synthetic"}, DecisionVersion: &version}, Trial: "synthetic", CaseID: "synthetic", CounterexampleID: "synthetic"}
	requireNativeSelectedDiscoveryDenied(t, &Service{}, q)
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("server touched isolated state")
	}
}

type nativeSelectedDiscoveryFixture struct {
	nativeSignalFixture
	scope                                                                                        app.PersonalScope
	caseRow, counterRow, newCase, newCounter, longCase, foreignCase, foreignCounter, expiredCase app.PersonalRecord
	review                                                                                       app.SignalReviewRequest
}

// 真实本机决定与合成信号检查点。没有执行探索、模拟或真实模型请求。
func seedNativeSelectedDiscovery(t *testing.T) nativeSelectedDiscoveryFixture {
	t.Helper()
	f := nativeSelectedDiscoveryFixture{nativeSignalFixture: seedNativeSignal(t)}
	d, e := app.SelectAssistant("explorer", "")
	if e != nil {
		t.Fatal(e)
	}
	other, e := app.SelectAssistant("organizer", "")
	if e != nil {
		t.Fatal(e)
	}
	f.scope = app.PersonalScope{StateDir: f.state, Agent: d, Category: "memory"}
	foreign := app.PersonalScope{StateDir: f.state, Agent: other, Category: "memory"}
	add := func(s app.PersonalScope, kind, text, source string, ttl time.Duration) app.PersonalRecord {
		t.Helper()
		r, e := s.Add(app.PersonalEntry{Kind: kind, Text: text, Source: source}, ttl)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	f.caseRow = add(f.scope, "case", "合成已选案例：有人询问，未有成交证据", "合成笔记甲", time.Hour)
	f.counterRow = add(f.scope, "counterexample", "合成已选反例：访问不表示购买", "合成笔记乙", time.Hour)
	f.newCase = add(f.scope, "case", "PRIVATE_UNSELECTED_CASE_FIXTURE", "PRIVATE_UNSELECTED_CASE_SOURCE", time.Hour)
	f.newCounter = add(f.scope, "counterexample", "PRIVATE_UNSELECTED_COUNTER_FIXTURE", "PRIVATE_UNSELECTED_COUNTER_SOURCE", time.Hour)
	f.longCase = add(f.scope, "case", strings.Repeat("长", 200), "PRIVATE_LONG_CASE_SOURCE", time.Hour)
	f.foreignCase = add(foreign, "case", "PRIVATE_OTHER_CASE_FIXTURE", "PRIVATE_OTHER_CASE_SOURCE", time.Hour)
	f.foreignCounter = add(foreign, "counterexample", "PRIVATE_OTHER_COUNTER_FIXTURE", "PRIVATE_OTHER_COUNTER_SOURCE", time.Hour)
	f.expiredCase = add(f.scope, "case", "PRIVATE_EXPIRED_CASE_FIXTURE", "PRIVATE_EXPIRED_CASE_SOURCE", time.Nanosecond)
	if !time.Now().After(*f.expiredCase.Expires) {
		time.Sleep(time.Millisecond)
	}
	f.review = app.SignalReviewRequest{StateDir: f.state, ID: f.reviewID(), Revision: f.nativeSignalFixture.review.Revision, IntentID: f.intent.ID, SignalID: f.signal.ID, ConstraintID: f.constraint.ID}
	return f
}

func (f nativeSelectedDiscoveryFixture) reviewID() string { return f.nativeSignalFixture.review.ID }

func saveNativeSelectedDecision(t *testing.T, f nativeSelectedDiscoveryFixture, q app.SignalReviewRequest, choice string, expected uint64, until time.Time) app.SignalDecisionPreview {
	t.Helper()
	svc := app.Service{}
	req := app.SignalDecisionRequest{SignalReviewRequest: q, Choice: choice, ExpectedVersion: expected, Until: until}
	p, e := svc.DecideSignal(t.Context(), req, "")
	if e != nil || p.Digest == "" {
		t.Fatal(p, e)
	}
	v, e := svc.DecideSignal(t.Context(), req, p.Digest)
	if e != nil || !v.Saved || v.Version != expected+1 || v.Choice != choice {
		t.Fatal(v, e)
	}
	return v
}

func nativeSelectedRequest(f nativeSelectedDiscoveryFixture, version uint64) NativeSelectedDiscoveryPreviewRequest {
	return NativeSelectedDiscoveryPreviewRequest{NativeDiscoverySelectionChoicesRequest: NativeDiscoverySelectionChoicesRequest{NativeSignalReviewRequest: f.nativeSignalFixture.review, DecisionVersion: &version}, Trial: "native-selected-fixture", CaseID: f.caseRow.ID, CounterexampleID: f.counterRow.ID}
}

func TestNativeSelectedDiscoveryPrivacy(t *testing.T) {
	f := seedNativeSelectedDiscovery(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	q := nativeSelectedRequest(f, 1)
	before := nativeSignalTree(t, f.home)
	if !nativeAttentionEnabled {
		// 同样验证请求本身本来具有有效本机决定，不能因服务端构建获得权限。
		saveNativeSelectedDecision(t, f, f.review, "follow_up", 0, time.Now().Add(30*time.Minute))
		before = nativeSignalTree(t, f.home)
		requireNativeSelectedDiscoveryDenied(t, svc, q)
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
			t.Fatal("server side effect")
		}
		return
	}
	noChange := func() {
		t.Helper()
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
			t.Fatal("selection modified state or constructed provider")
		}
	}
	deniedBoth := func(q NativeSelectedDiscoveryPreviewRequest) {
		t.Helper()
		if v, e := svc.ReadSelectedDiscoveryChoicesNative(ctx, q.NativeDiscoverySelectionChoicesRequest); e == nil || !zeroNativeSignalResult(v) {
			t.Fatal("invalid choices accepted", v, e)
		}
		if v, e := svc.PreviewSelectedDiscoveryNative(ctx, q); e == nil || !zeroNativeSignalResult(v) {
			t.Fatal("invalid preview accepted", v, e)
		}
		noChange()
	}
	// 无决定时拒绝，随后真实本机 follow_up v1 才可列出候选。
	deniedBoth(q)
	saved := saveNativeSelectedDecision(t, f, f.review, "follow_up", 0, time.Now().Add(30*time.Minute))
	before = nativeSignalTree(t, f.home)
	chosen, e := svc.ReadSelectedDiscoveryChoicesNative(ctx, q.NativeDiscoverySelectionChoicesRequest)
	if e != nil || chosen.ID != q.ID || chosen.Revision != q.Revision || chosen.DecisionVersion != *q.DecisionVersion || chosen.IntentID != q.IntentID || chosen.ConstraintID != q.ConstraintID || chosen.SignalID != q.SignalID || !chosen.Until.Equal(saved.Until) {
		t.Fatal(chosen, e)
	}
	checkList := func(got []app.SignalReviewChoice, want ...app.PersonalRecord) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatal("unexpected candidate count", got)
		}
		seen := map[string]bool{}
		for _, row := range got {
			if seen[row.ID] {
				t.Fatal("duplicate candidates")
			}
			seen[row.ID] = true
			var match *app.PersonalRecord
			for i := range want {
				if want[i].ID == row.ID {
					match = &want[i]
					break
				}
			}
			if match == nil || !row.Created.Equal(match.Created) || !row.Expires.Equal(*match.Expires) || !utf8.ValidString(row.Text) || len(row.Text) > 512 {
				t.Fatal("candidate scope/presentation mismatch", row)
			}
			if len(match.Text) > 512 {
				if !row.Truncated || !strings.HasPrefix(match.Text, row.Text) {
					t.Fatal("UTF-8 truncation mismatch", row)
				}
			} else if row.Truncated || row.Text != match.Text {
				t.Fatal("candidate text mismatch", row)
			}
		}
	}
	checkList(chosen.Cases, f.caseRow, f.newCase, f.longCase)
	checkList(chosen.Counterexamples, f.counterRow, f.newCounter)
	raw, e := json.Marshal(chosen)
	if e != nil {
		t.Fatal(e)
	}
	for _, forbidden := range []string{"\"source\"", "PRIVATE_UNSELECTED_CASE_SOURCE", "PRIVATE_OTHER_CASE_FIXTURE", "PRIVATE_EXPIRED_CASE_FIXTURE", "PRIVATE_LONG_CASE_SOURCE", f.original.ID, f.foreignCase.ID, f.expiredCase.ID} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatal("candidate projection leaked source/unrelated data", forbidden)
		}
	}
	noChange()
	p, e := svc.PreviewSelectedDiscoveryNative(ctx, q)
	cli, e2 := (app.Service{}).PreviewSelectedDiscovery(ctx, f.state, q.Trial, app.DiscoverySelection{SignalReviewRequest: app.SignalReviewRequest{ID: q.ID, Revision: q.Revision, IntentID: q.IntentID, ConstraintID: q.ConstraintID, SignalID: q.SignalID}, DecisionVersion: *q.DecisionVersion, CaseID: q.CaseID, CounterexampleID: q.CounterexampleID})
	if e != nil || e2 != nil || p.MandateID != q.ID || p.Revision != q.Revision || p.DecisionVersion != *q.DecisionVersion || p.ID != cli.ID || p.InputDigest != cli.Digest || p.ReviewDigest == "" || p.ReviewDigest == cli.ConfirmDigest || p.ReviewDigest == p.InputDigest || p.Input.Trial != q.Trial || len(p.Input.Evidence) != 5 || !reflect.DeepEqual(p.Input, cli.Input) {
		t.Fatal("offline preview or separated digest mismatch", p, e, e2)
	}
	want := []app.PersonalRecord{f.intent, f.constraint, f.caseRow, f.signal, f.counterRow}
	for i, row := range p.Input.Evidence {
		w := want[i]
		if row.ID != w.ID || row.Kind != w.Kind || row.Text != w.Text || row.Source != w.Source || !row.RecordedAt.Equal(w.Created) {
			t.Fatal("preview not exactly five explicitly selected records", row)
		}
	}
	pr, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	for _, forbidden := range []string{"confirm_digest", cli.ConfirmDigest, "PRIVATE_UNSELECTED_", "PRIVATE_OTHER_", f.original.ID, f.newCase.ID, f.newCounter.ID} {
		if strings.Contains(string(pr), forbidden) {
			t.Fatal("offline preview exposed admission or decoy", forbidden)
		}
	}
	noChange()
	// 添加真正较新的无关材料，选中五条和输入/审阅摘要须保持完全一致（不自动最新）。
	if _, e = f.scope.Add(app.PersonalEntry{Kind: "case", Text: "PRIVATE_NEWEST_LATE_FIXTURE", Source: "新合成笔记"}, time.Hour); e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, f.home)
	cold := nativeSignalTestBridge(t, &calls)
	p2, e := cold.PreviewSelectedDiscoveryNative(ctx, q)
	if e != nil || !reflect.DeepEqual(p, p2) {
		t.Fatal("unselected newly-added case drifted selection", e, p2)
	}
	noChange()
	for _, edit := range []func(*NativeSelectedDiscoveryPreviewRequest){
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.ID = "../outside" },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.Revision++ },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.IntentID = f.foreign.ID },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.IntentID = f.caseRow.ID },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.ConstraintID = "" },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.ConstraintID = f.intent.ID },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.SignalID = f.wrong.ID },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.SignalID = f.original.ID },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.DecisionVersion = nil },
		func(r *NativeSelectedDiscoveryPreviewRequest) { v := uint64(0); r.DecisionVersion = &v },
		func(r *NativeSelectedDiscoveryPreviewRequest) { v := uint64(2); r.DecisionVersion = &v },
	} {
		bad := q
		edit(&bad)
		deniedBoth(bad)
	}
	for _, edit := range []func(*NativeSelectedDiscoveryPreviewRequest){
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.CaseID = "" },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.CounterexampleID = "" },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.CaseID = f.counterRow.ID },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.CounterexampleID = f.caseRow.ID },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.CaseID = f.foreignCase.ID },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.CounterexampleID = f.foreignCounter.ID },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.CaseID = f.expiredCase.ID },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.CaseID = f.intent.ID },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.CounterexampleID = r.CaseID },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.Trial = "" },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.Trial = "../outside" },
		func(r *NativeSelectedDiscoveryPreviewRequest) { r.Trial = strings.Repeat("a", 49) },
	} {
		bad := q
		edit(&bad)
		if v, e := svc.PreviewSelectedDiscoveryNative(ctx, bad); e == nil || !zeroNativeSignalResult(v) {
			t.Fatal("invalid material selection", v, e)
		}
		noChange()
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if v, e := svc.ReadSelectedDiscoveryChoicesNative(canceled, q.NativeDiscoverySelectionChoicesRequest); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("canceled list", e)
	}
	if v, e := svc.PreviewSelectedDiscoveryNative(canceled, q); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("canceled preview", e)
	}
	noChange()
	// 实际撤回选中案例，但 decoy 仍可供人工重新选择；旧请求绝不能自动替换。
	if _, e = f.scope.Close(f.caseRow.ID, true); e != nil {
		t.Fatal(e)
	}
	before = nativeSignalTree(t, f.home)
	v, e := svc.ReadSelectedDiscoveryChoicesNative(ctx, q.NativeDiscoverySelectionChoicesRequest)
	if e != nil {
		t.Fatal(e)
	}
	foundDecoy := false
	for _, c := range v.Cases {
		if c.ID == q.CaseID {
			t.Fatal("withdrawn case offered")
		}
		foundDecoy = foundDecoy || c.ID == f.newCase.ID
	}
	if !foundDecoy {
		t.Fatal("valid alternate missing")
	}
	if v, e := svc.PreviewSelectedDiscoveryNative(ctx, q); e == nil || !zeroNativeSignalResult(v) {
		t.Fatal("withdrawn selection silently replaced", v, e)
	}
	noChange()
	other := q
	other.CaseID = f.newCase.ID
	p3, e := svc.PreviewSelectedDiscoveryNative(ctx, other)
	if e != nil || p3.InputDigest == p.InputDigest || p3.ReviewDigest == p.ReviewDigest || p3.Input.Evidence[2].ID != other.CaseID {
		t.Fatal("explicit changed case not bound", p3, e)
	}
	noChange()
	// 真正更新/撤回原事件决定，旧版本和非 follow_up 当前版本均拒绝。
	changed := saveNativeSelectedDecision(t, f, f.review, "defer", 1, time.Now().Add(20*time.Minute))
	before = nativeSignalTree(t, f.home)
	deniedBoth(other)
	other.DecisionVersion = &changed.Version
	deniedBoth(other)
	withdrawn := saveNativeSelectedDecision(t, f, f.review, "withdraw", 2, time.Time{})
	before = nativeSignalTree(t, f.home)
	other.DecisionVersion = &withdrawn.Version
	deniedBoth(other)
}

func TestNativeSelectedDiscoveryExpiredAndStale(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native build only")
	}
	for _, mode := range []string{"expired-decision", "withdrawn-constraint", "acknowledged-mandate", "missing-constraint"} {
		t.Run(mode, func(t *testing.T) {
			f := seedNativeSelectedDiscovery(t)
			var calls atomic.Int32
			svc := nativeSignalTestBridge(t, &calls)
			ctx := t.Context()
			q := nativeSelectedRequest(f, 1)
			until := time.Now().Add(time.Hour / 2)
			if mode == "expired-decision" {
				until = time.Now().Add(4 * time.Second)
			}
			review := f.review
			if mode == "missing-constraint" {
				review.ConstraintID = ""
				q.ConstraintID = ""
			}
			saved := saveNativeSelectedDecision(t, f, review, "follow_up", 0, until)
			switch mode {
			case "expired-decision":
				if d := time.Until(saved.Until); d > 0 {
					time.Sleep(d + time.Millisecond)
				}
			case "withdrawn-constraint":
				if _, e := f.scope.Close(f.constraint.ID, true); e != nil {
					t.Fatal(e)
				}
			case "acknowledged-mandate":
				if _, e := (app.Service{}).RunMandate(ctx, app.MandateCommand{StateDir: f.state, ID: q.ID, Action: "ack", Revision: q.Revision, Confirm: f.digest}); e != nil {
					t.Fatal(e)
				}
			}
			before := nativeSignalTree(t, f.home)
			if v, e := svc.ReadSelectedDiscoveryChoicesNative(ctx, q.NativeDiscoverySelectionChoicesRequest); e == nil || !zeroNativeSignalResult(v) {
				t.Fatal("inactive decision choices", v, e)
			}
			if v, e := svc.PreviewSelectedDiscoveryNative(ctx, q); e == nil || !zeroNativeSignalResult(v) {
				t.Fatal("inactive decision preview", v, e)
			}
			if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
				t.Fatal("inactive selection side effect")
			}
		})
	}
}

func TestNativeSelectedDiscoveryPartialAndCorrupt(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native build only")
	}
	f := seedNativeSelectedDiscovery(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	q := nativeSelectedRequest(f, 1)
	saveNativeSelectedDecision(t, f, f.review, "follow_up", 0, time.Now().Add(30*time.Minute))
	for _, row := range []app.PersonalRecord{f.counterRow, f.newCounter} {
		if _, e := f.scope.Close(row.ID, true); e != nil {
			t.Fatal(e)
		}
	}
	before := nativeSignalTree(t, f.home)
	v, e := svc.ReadSelectedDiscoveryChoicesNative(ctx, q.NativeDiscoverySelectionChoicesRequest)
	if e != nil || len(v.Cases) != 3 || v.Counterexamples == nil || len(v.Counterexamples) != 0 {
		t.Fatal("partial category must remain explicitly empty; no substitute", v, e)
	}
	if p, e := svc.PreviewSelectedDiscoveryNative(ctx, q); e == nil || !zeroNativeSignalResult(p) {
		t.Fatal("incomplete evidence previewed", p, e)
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
		t.Fatal("partial selection modified state")
	}
	memory := filepath.Join(f.state, "assistant-v1", "personal-"+strings.TrimPrefix(f.scope.Agent.Fingerprint(), "sha256:")+"-memory.json")
	assertUnknown := func() {
		t.Helper()
		before := nativeSignalTree(t, f.home)
		if v, e := svc.ReadSelectedDiscoveryChoicesNative(ctx, q.NativeDiscoverySelectionChoicesRequest); e == nil || !zeroNativeSignalResult(v) {
			t.Fatal("unknown candidate state treated as empty or leaked", v, e)
		}
		if p, e := svc.PreviewSelectedDiscoveryNative(ctx, q); e == nil || !zeroNativeSignalResult(p) {
			t.Fatal("unknown selection accepted", p, e)
		}
		if !reflect.DeepEqual(before, nativeSignalTree(t, f.home)) || calls.Load() != 0 {
			t.Fatal("unknown selection modified state")
		}
	}
	if runtime.GOOS != "windows" {
		if e = os.Chmod(memory, 0644); e != nil {
			t.Fatal(e)
		}
		assertUnknown()
		if e = os.Chmod(memory, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e = os.WriteFile(memory, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	assertUnknown()
}
