package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

func TestNativePersonalMemoryServerBeforeDisk(t *testing.T) {
	if nativeAttentionEnabled {
		t.Skip("server build only")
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
	base := "sha256:" + strings.Repeat("0", 64)
	l, e := svc.ReadPersonalMemoryListNative(t.Context(), "explorer")
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(l, app.PersonalMemoryList{}) {
		t.Fatal(l, e)
	}
	detail, e := svc.ReadPersonalMemoryDetailNative(t.Context(), app.PersonalMemoryDetailRequest{Role: "explorer", BaseDigest: base, ID: "item_1_" + strings.Repeat("a", 22)})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(detail, app.PersonalMemoryDetail{}) {
		t.Fatal(detail, e)
	}
	req := app.PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: base, Action: "add", Kind: "intent", Text: "synthetic", TTLHours: 720}
	p, e := svc.PreviewPersonalMemoryChangeNative(t.Context(), req)
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(p, app.PersonalMemoryChangePreview{}) {
		t.Fatal(p, e)
	}
	r, e := svc.ConfirmPersonalMemoryChangeNative(t.Context(), NativePersonalMemoryConfirmRequest{PersonalMemoryChangeRequest: req, ReviewDigest: "sha256:" + strings.Repeat("1", 64)})
	if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(r, app.PersonalMemoryChangeReceipt{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(r, e)
	}
}

func TestNativePersonalMemoryLifecycleFixture(t *testing.T) {
	if !nativeAttentionEnabled {
		t.Skip("native only")
	}
	home := temporarySignalHome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	before := nativeSignalTree(t, home)
	explorer, e := svc.ReadPersonalMemoryListNative(ctx, "explorer")
	if e != nil || explorer.Role != "explorer" || !contract.ValidEvidenceDigest(explorer.BaseDigest) || len(explorer.Items) != 0 {
		t.Fatal(explorer, e)
	}
	organizer, e := svc.ReadPersonalMemoryListNative(ctx, "organizer")
	if e != nil || organizer.Role != "organizer" || organizer.BaseDigest == explorer.BaseDigest || len(organizer.Items) != 0 {
		t.Fatal(organizer, e)
	}
	if _, e = svc.ReadPersonalMemoryListNative(ctx, "personal-assistant"); e == nil {
		t.Fatal("unsupported role")
	}
	if _, e = svc.ReadPersonalMemoryListNative(ctx, "../other"); e == nil {
		t.Fatal("arbitrary role")
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("list created state")
	}
	req := app.PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: explorer.BaseDigest, Action: "add", Kind: "case", Text: "隔离案例：纸质样品", Source: "隔离来源手记", TTLHours: 720}
	for _, change := range []func(*app.PersonalMemoryChangeRequest){
		func(q *app.PersonalMemoryChangeRequest) { q.Kind = "signal" },
		func(q *app.PersonalMemoryChangeRequest) {
			q.Source = "实验 study_" + strings.Repeat("a", 64) + " #1 / task_fixture"
		},
		func(q *app.PersonalMemoryChangeRequest) {
			q.Source = "用户自述 chat_1_" + strings.Repeat("a", 22) + " / run_1_" + strings.Repeat("b", 22)
		},
		func(q *app.PersonalMemoryChangeRequest) { q.Text = "fixture\nforeign" },
		func(q *app.PersonalMemoryChangeRequest) { q.Source = "" },
		func(q *app.PersonalMemoryChangeRequest) { q.TTLHours = 2161 },
	} {
		bad := req
		change(&bad)
		if _, e = svc.PreviewPersonalMemoryChangeNative(ctx, bad); e == nil {
			t.Fatal("unsafe preview accepted")
		}
	}
	preview, e := svc.PreviewPersonalMemoryChangeNative(ctx, req)
	if e != nil || preview.Status != "reviewable" || !contract.ValidEvidenceDigest(preview.ReviewDigest) || preview.ReviewDigest == req.BaseDigest {
		t.Fatal(preview, e)
	}
	if !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal("preview mutated state")
	}
	bad := NativePersonalMemoryConfirmRequest{PersonalMemoryChangeRequest: req, ReviewDigest: req.BaseDigest}
	if _, e = svc.ConfirmPersonalMemoryChangeNative(ctx, bad); e == nil {
		t.Fatal("base digest used as review")
	}
	good := NativePersonalMemoryConfirmRequest{PersonalMemoryChangeRequest: req, ReviewDigest: preview.ReviewDigest}
	bad = good
	bad.Role = "organizer"
	if _, e = svc.ConfirmPersonalMemoryChangeNative(ctx, bad); e == nil {
		t.Fatal("cross-role confirmation")
	}
	saved, e := svc.ConfirmPersonalMemoryChangeNative(ctx, good)
	if e != nil || saved.State != "applied" || !nativePersonalRecordID.MatchString(saved.RecordID) || saved.BaseDigest != req.BaseDigest || saved.NewDigest == saved.BaseDigest || saved.ReviewDigest != preview.ReviewDigest {
		t.Fatal(saved, e)
	}
	if _, e = svc.ConfirmPersonalMemoryChangeNative(ctx, good); e == nil {
		t.Fatal("repeat old CAS accepted")
	}
	list, e := svc.ReadPersonalMemoryListNative(ctx, "explorer")
	if e != nil || len(list.Items) != 1 || list.Items[0].ID != saved.RecordID || list.BaseDigest != saved.NewDigest {
		t.Fatal(list, e)
	}
	stillOrganizer, e := svc.ReadPersonalMemoryListNative(ctx, "organizer")
	if e != nil || !reflect.DeepEqual(organizer, stillOrganizer) {
		t.Fatal("different role mutated", stillOrganizer, e)
	}
	q := app.PersonalMemoryDetailRequest{Role: "explorer", BaseDigest: list.BaseDigest, ID: saved.RecordID}
	detail, e := svc.ReadPersonalMemoryDetailNative(ctx, q)
	if e != nil || detail.Record.Text != req.Text || detail.Record.Source != req.Source || !detail.Record.Displayable {
		t.Fatal(detail, e)
	}
	if _, e = svc.ReadPersonalMemoryDetailNative(ctx, app.PersonalMemoryDetailRequest{Role: "organizer", BaseDigest: organizer.BaseDigest, ID: saved.RecordID}); e == nil {
		t.Fatal("cross-role detail")
	}
	// Duplicate manual text cannot silently extend the original TTL.
	req.BaseDigest = list.BaseDigest
	dup, e := svc.PreviewPersonalMemoryChangeNative(ctx, req)
	if e != nil || dup.Status != "existing" || dup.ExistingID != saved.RecordID || dup.ReviewDigest != "" {
		t.Fatal(dup, e)
	}
	// Correct only the explicit record; original source/absolute expiry remain.
	correct := app.PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: list.BaseDigest, ID: saved.RecordID, Action: "correct", Text: "隔离案例更正：纸质样品仅反馈"}
	pv, e := svc.PreviewPersonalMemoryChangeNative(ctx, correct)
	if e != nil || pv.Status != "reviewable" {
		t.Fatal(pv, e)
	}
	corrected, e := svc.ConfirmPersonalMemoryChangeNative(ctx, NativePersonalMemoryConfirmRequest{PersonalMemoryChangeRequest: correct, ReviewDigest: pv.ReviewDigest})
	if e != nil || corrected.State != "applied" || corrected.ReplacedID != saved.RecordID || corrected.RecordID == saved.RecordID {
		t.Fatal(corrected, e)
	}
	fresh, e := svc.ReadPersonalMemoryDetailNative(ctx, app.PersonalMemoryDetailRequest{Role: "explorer", BaseDigest: corrected.NewDigest, ID: corrected.RecordID})
	if e != nil || fresh.Record.Text != correct.Text || fresh.Record.Kind != req.Kind || fresh.Record.Source != req.Source || !reflect.DeepEqual(fresh.Record.ExpiresAt, detail.Record.ExpiresAt) {
		t.Fatal(fresh, e)
	}
	if _, e = svc.ReadPersonalMemoryDetailNative(ctx, q); e == nil {
		t.Fatal("stale detail accepted")
	}
	// An old CLI record with a bidi control may be safely withdrawn by ID but
	// never displayed or merged. This is solely synthetic in temp HOME.
	agent, e := app.SelectAssistant("explorer", "")
	if e != nil {
		t.Fatal(e)
	}
	scope := app.PersonalScope{Agent: agent, Category: contract.CapabilityMemory}
	unsafe, e := scope.Add(app.PersonalEntry{Kind: "case", Text: "fixture-bidi\u202e-control", Source: "fixture-source"}, 0)
	if e != nil {
		t.Fatal(e)
	}
	list, e = svc.ReadPersonalMemoryListNative(ctx, "explorer")
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "fixture-bidi") || strings.Contains(string(raw), "fixture-source") {
		t.Fatal("unsafe record content exposed")
	}
	found := false
	for _, item := range list.Items {
		if item.ID == unsafe.ID {
			found = true
			if item.Displayable || item.TextPreview != "" {
				t.Fatal("unsafe record not metadata only")
			}
		}
	}
	if !found {
		t.Fatal("unsafe record silently missing")
	}
	if _, e = svc.ReadPersonalMemoryDetailNative(ctx, app.PersonalMemoryDetailRequest{Role: "explorer", BaseDigest: list.BaseDigest, ID: unsafe.ID}); e == nil {
		t.Fatal("unsafe full detail")
	}
	withdraw := app.PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: list.BaseDigest, Action: "withdraw", ID: unsafe.ID}
	wp, e := svc.PreviewPersonalMemoryChangeNative(ctx, withdraw)
	if e != nil || wp.Status != "reviewable" {
		t.Fatal(wp, e)
	}
	raw, _ = json.Marshal(wp)
	if strings.Contains(string(raw), "fixture-bidi") || strings.Contains(string(raw), "fixture-source") {
		t.Fatal("unsafe preview exposure")
	}
	removed, e := svc.ConfirmPersonalMemoryChangeNative(ctx, NativePersonalMemoryConfirmRequest{PersonalMemoryChangeRequest: withdraw, ReviewDigest: wp.ReviewDigest})
	if e != nil || removed.RecordID != unsafe.ID || removed.NewDigest == list.BaseDigest {
		t.Fatal(removed, e)
	}
	final, e := svc.ReadPersonalMemoryListNative(ctx, "explorer")
	if e != nil || len(final.Items) != 1 || final.Items[0].ID != corrected.RecordID || final.BaseDigest != removed.NewDigest || calls.Load() != 0 {
		t.Fatal(final, e)
	}
}
