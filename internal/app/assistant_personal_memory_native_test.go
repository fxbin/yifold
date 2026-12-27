package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

func TestNativePersonalMemoryExplicitListPreviewAndCAS(t *testing.T) {
	ctx := t.Context()
	state := filepath.Join(t.TempDir(), "missing")
	s := Service{}
	list, err := s.ListPersonalMemory(ctx, state, "explorer")
	if err != nil || list.Role != "explorer" || !contract.ValidEvidenceDigest(list.BaseDigest) || len(list.Items) != 0 || !reflect.DeepEqual(list.AddKinds, []string{"intent", "constraint", "case", "counterexample", "preference"}) {
		t.Fatal(list, err)
	}
	if _, err = os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("read created state")
	}
	q := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: list.BaseDigest, Action: "add", Kind: "case", Text: strings.Repeat("案例", 55), Source: "synthetic source", TTLHours: 720}
	p, err := s.PreviewPersonalMemoryChange(ctx, state, q)
	if err != nil || p.Status != "reviewable" || !contract.ValidEvidenceDigest(p.ReviewDigest) || p.Candidate == nil || p.Candidate.Text != q.Text || p.Candidate.TTLHours != 720 || p.Candidate.ExpiresAt != nil {
		t.Fatal(p, err)
	}
	same, err := s.PreviewPersonalMemoryChange(ctx, state, q)
	if err != nil || !reflect.DeepEqual(same, p) {
		t.Fatal(same, err)
	}
	if _, err = s.ConfirmPersonalMemoryChange(ctx, state, q, list.BaseDigest); err == nil {
		t.Fatal("base digest authorized write")
	}
	if _, err = os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("preview or denied confirmation created state")
	}
	done, err := s.ConfirmPersonalMemoryChange(ctx, state, q, p.ReviewDigest)
	if err != nil || done.State != "applied" || done.RecordID == "" || done.BaseDigest != list.BaseDigest || done.NewDigest == list.BaseDigest || done.ReviewDigest != p.ReviewDigest || done.Action != "add" {
		t.Fatal(done, err)
	}
	if _, err = s.ConfirmPersonalMemoryChange(ctx, state, q, p.ReviewDigest); err == nil {
		t.Fatal("lost response old CAS repeated")
	}
	current, err := s.ListPersonalMemory(ctx, state, "explorer")
	if err != nil || len(current.Items) != 1 || current.BaseDigest != done.NewDigest || current.Items[0].ID != done.RecordID || !current.Items[0].Truncated || len(current.Items[0].TextPreview) > 256 || !utf8.ValidString(current.Items[0].TextPreview) || !current.Items[0].Displayable || current.Items[0].State != "active" || current.Items[0].ExpiresAt.Sub(current.Items[0].CreatedAt) != 720*time.Hour {
		t.Fatal(current, err)
	}
	raw, err := json.Marshal(current)
	if err != nil || strings.Contains(string(raw), q.Source) || strings.Contains(string(raw), state) {
		t.Fatal("summary leaked source/private path")
	}
	detail, err := s.ReadPersonalMemoryDetail(ctx, state, PersonalMemoryDetailRequest{Role: "explorer", BaseDigest: current.BaseDigest, ID: done.RecordID})
	if err != nil || detail.Record.Text != q.Text || detail.Record.Source != q.Source || !detail.Record.CanCorrect || detail.Record.State != "active" {
		t.Fatal(detail, err)
	}
	before := followupStateSnapshot(t, state)
	q.BaseDigest = current.BaseDigest
	q.TTLHours = 1
	duplicate, err := s.PreviewPersonalMemoryChange(ctx, state, q)
	if err != nil || duplicate.Status != "existing" || duplicate.ExistingID != done.RecordID || duplicate.ReviewDigest != "" {
		t.Fatal(duplicate, err)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("dedup changed original TTL")
	}
	organizer, err := s.ListPersonalMemory(ctx, state, "organizer")
	if err != nil || len(organizer.Items) != 0 || organizer.BaseDigest == current.BaseDigest || !reflect.DeepEqual(organizer.AddKinds, []string{"intent", "constraint", "case", "counterexample", "preference", "background"}) {
		t.Fatal(organizer, err)
	}
	if _, err = s.ReadPersonalMemoryDetail(ctx, state, PersonalMemoryDetailRequest{Role: "organizer", BaseDigest: organizer.BaseDigest, ID: done.RecordID}); err == nil {
		t.Fatal("cross role detail")
	}
	if _, err = s.ListPersonalMemory(ctx, state, "custom-role"); err == nil {
		t.Fatal("arbitrary role read")
	}
}

func TestNativePersonalMemoryCorrectionWithdrawalPreserveOtherRecords(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()
	s := Service{}
	scope, seed, err := nativePersonalMemoryScope(state, "explorer")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	var expired PersonalRecord
	_, expired, err = personal.Add(nil, contract.CapabilityMemory, PersonalEntry{Kind: "intent", Text: "synthetic historical expired"}, time.Hour, now.Add(-2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var old PersonalRecord
	_, old, err = personal.Add(nil, contract.CapabilityMemory, PersonalEntry{Kind: "constraint", Text: "synthetic old constraint", Source: "用户自述 chat_fixture / run_fixture"}, 48*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = withAssistantState(state, seed.name(), true, func(root *os.Root) error { seed.Records = []PersonalRecord{expired, old}; return seed.write(root) }); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListPersonalMemory(ctx, state, "explorer")
	if err != nil || len(list.Items) != 2 {
		t.Fatal(list, err)
	}
	for _, item := range list.Items {
		if item.ID == expired.ID && item.State != "expired" {
			t.Fatal(item)
		}
	}
	correct := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: list.BaseDigest, Action: "correct", ID: old.ID, Text: "synthetic corrected constraint"}
	preview, err := s.PreviewPersonalMemoryChange(ctx, state, correct)
	if err != nil || preview.Status != "reviewable" || preview.Previous == nil || preview.Previous.ID != old.ID || preview.Candidate == nil || preview.Candidate.ExpiresAt == nil || !preview.Candidate.ExpiresAt.Equal(*old.Expires) || preview.Candidate.Source != old.Source || preview.Candidate.Kind != old.Kind {
		t.Fatal(preview, err)
	}
	result, err := s.ConfirmPersonalMemoryChange(ctx, state, correct, preview.ReviewDigest)
	if err != nil || result.ReplacedID != old.ID || result.RecordID == old.ID {
		t.Fatal(result, err)
	}
	rows, err := scope.All()
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	var corrected PersonalRecord
	for _, r := range rows {
		if r.ID == result.RecordID {
			corrected = r
		}
	}
	if corrected.Replaces != old.ID || corrected.Source != old.Source || !corrected.Expires.Equal(*old.Expires) || corrected.Text != correct.Text {
		t.Fatal(corrected)
	}
	for _, r := range rows {
		if r.ID == expired.ID && !reflect.DeepEqual(r, expired) {
			t.Fatal("unrelated expired changed")
		}
	}
	withdraw := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: result.NewDigest, Action: "withdraw", ID: corrected.ID}
	w, err := s.PreviewPersonalMemoryChange(ctx, state, withdraw)
	if err != nil || w.Status != "reviewable" || w.Previous == nil || w.Previous.ID != corrected.ID || w.Candidate != nil {
		t.Fatal(w, err)
	}
	wout, err := s.ConfirmPersonalMemoryChange(ctx, state, withdraw, w.ReviewDigest)
	if err != nil || wout.RecordID != corrected.ID || wout.ReplacedID != "" || wout.NewDigest == result.NewDigest {
		t.Fatal(wout, err)
	}
	after, err := scope.All()
	if err != nil || len(after) != 1 || !reflect.DeepEqual(after[0], expired) {
		t.Fatal(after, err)
	}
	if _, err = s.ConfirmPersonalMemoryChange(ctx, state, withdraw, w.ReviewDigest); err == nil {
		t.Fatal("withdraw replay")
	}
	// A later explicit add must not purge the unrelated expired item.
	add := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: wout.NewDigest, Action: "add", Kind: "intent", Text: "synthetic new intent", TTLHours: 1}
	a, err := s.PreviewPersonalMemoryChange(ctx, state, add)
	if err != nil || a.Status != "reviewable" {
		t.Fatal(a, err)
	}
	if _, err = s.ConfirmPersonalMemoryChange(ctx, state, add, a.ReviewDigest); err != nil {
		t.Fatal(err)
	}
	after, err = scope.All()
	if err != nil || len(after) != 2 || after[0].ID != expired.ID {
		t.Fatal("add silently purged expired", after, err)
	}
}

func TestNativePersonalMemoryManualSignalAndUnsafeMetadata(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()
	s := Service{}
	scope, _, err := nativePersonalMemoryScope(state, "explorer")
	if err != nil {
		t.Fatal(err)
	}
	unsafe, err := scope.Add(PersonalEntry{Kind: "intent", Text: "legacy\u202eunsafe"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	signal, err := scope.Add(PersonalEntry{Kind: "signal", Text: "verified legacy signal", Source: "https://example.test/change"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := scope.Add(PersonalEntry{Kind: "counterexample", Text: "legacy experiment outcome", Source: "实验 study_fixture #1 / task_fixture"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.ListPersonalMemory(ctx, state, "explorer")
	if err != nil || len(list.Items) != 3 {
		t.Fatal(list, err)
	}
	for _, item := range list.Items {
		if item.ID == unsafe.ID && (item.Displayable || item.TextPreview != "" || item.Truncated) {
			t.Fatal("unsafe metadata leaked", item)
		}
	}
	if _, err = s.ReadPersonalMemoryDetail(ctx, state, PersonalMemoryDetailRequest{Role: "explorer", BaseDigest: list.BaseDigest, ID: unsafe.ID}); err == nil {
		t.Fatal("unsafe detail displayed")
	}
	for _, q := range []PersonalMemoryChangeRequest{
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "add", Kind: "signal", Text: "fabricated signal", Source: "https://example.test/change", TTLHours: 1},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "add", Kind: "counterexample", Text: "fabricated outcome", Source: "实验 study_fixture #1 / task_fixture", TTLHours: 1},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "add", Kind: "intent", Text: "fabricated statement", Source: "用户自述 chat_fixture / run_fixture", TTLHours: 1},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "correct", ID: signal.ID, Text: "substitute observation"},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "correct", ID: outcome.ID, Text: "forged experiment result"},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "add", Kind: "background", Text: "unsupported background", TTLHours: 1},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "add", Kind: "intent", Text: "invalid\u202econtrol", TTLHours: 1},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "add", Kind: "case", Text: "missing source", TTLHours: 1},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "add", Kind: "intent", Text: "missing ttl", TTLHours: 0},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "add", Kind: "intent", Text: "too long ttl", TTLHours: 2161},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "add", ID: unsafe.ID, Kind: "intent", Text: "unexpected id", TTLHours: 1},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "withdraw", ID: signal.ID, Text: "unexpected extra"},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "correct", ID: unsafe.ID, Text: "unexpected unsafe correction"},
		{Role: "explorer", BaseDigest: list.BaseDigest, Action: "unknown"},
	} {
		if _, err = s.PreviewPersonalMemoryChange(ctx, state, q); err == nil {
			t.Fatal("unsafe/unsupported preview accepted", q.Action, q.Kind)
		}
	}
	before := followupStateSnapshot(t, state)
	q := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: list.BaseDigest, Action: "withdraw", ID: unsafe.ID}
	preview, err := s.PreviewPersonalMemoryChange(ctx, state, q)
	if err != nil || preview.Previous == nil || preview.Previous.Displayable || preview.Previous.Text != "" || preview.Previous.Source != "" || preview.Status != "reviewable" || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal(preview, err)
	}
	if _, err = s.ConfirmPersonalMemoryChange(ctx, state, q, preview.ReviewDigest); err != nil {
		t.Fatal(err)
	}
}

func TestNativePersonalMemoryConcurrentConfirmOnlyOne(t *testing.T) {
	ctx := t.Context()
	state := filepath.Join(t.TempDir(), "state")
	s := Service{}
	list, err := s.ListPersonalMemory(ctx, state, "organizer")
	if err != nil {
		t.Fatal(err)
	}
	q := PersonalMemoryChangeRequest{Role: "organizer", BaseDigest: list.BaseDigest, Action: "add", Kind: "background", Text: "synthetic organizer memory", TTLHours: 2}
	p, err := s.PreviewPersonalMemoryChange(ctx, state, q)
	if err != nil || p.Status != "reviewable" {
		t.Fatal(p, err)
	}
	start := make(chan struct{})
	out := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := s.ConfirmPersonalMemoryChange(ctx, state, q, p.ReviewDigest)
			out <- err
		}()
	}
	close(start)
	wg.Wait()
	close(out)
	success := 0
	for e := range out {
		if e == nil {
			success++
		}
	}
	after, err := s.ListPersonalMemory(ctx, state, "organizer")
	if err != nil || success != 1 || len(after.Items) != 1 || after.BaseDigest == list.BaseDigest {
		t.Fatal(success, after, err)
	}
}

func TestNativePersonalMemoryBuiltinsDoNotScanUserDefinitionsAndEmptyABA(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".yifold", "agents")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "explorer.yaml"), []byte("invalid custom declaration: ["), 0600); err != nil {
		t.Fatal(err)
	}
	// The old CLI registry would reject this malformed custom role; the
	// native fixed-role memory UI must not enumerate or open that registry.
	if _, err := SelectAssistant("explorer", ""); err == nil {
		t.Fatal("malformed custom fixture did not invalidate ordinary registry")
	}
	state := filepath.Join(t.TempDir(), "state")
	s := Service{}
	blank, err := s.ListPersonalMemory(ctx, state, "explorer")
	if err != nil || len(blank.Items) != 0 {
		t.Fatal(blank, err)
	}
	first := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: blank.BaseDigest, Action: "add", Kind: "intent", Text: "synthetic temporary intent", TTLHours: 10}
	p, err := s.PreviewPersonalMemoryChange(ctx, state, first)
	if err != nil || p.Status != "reviewable" {
		t.Fatal(p, err)
	}
	saved, err := s.ConfirmPersonalMemoryChange(ctx, state, first, p.ReviewDigest)
	if err != nil {
		t.Fatal(saved, err)
	}
	revoke := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: saved.NewDigest, Action: "withdraw", ID: saved.RecordID}
	rp, err := s.PreviewPersonalMemoryChange(ctx, state, revoke)
	if err != nil || rp.Status != "reviewable" {
		t.Fatal(rp, err)
	}
	withdrawn, err := s.ConfirmPersonalMemoryChange(ctx, state, revoke, rp.ReviewDigest)
	if err != nil {
		t.Fatal(withdrawn, err)
	}
	empty, err := s.ListPersonalMemory(ctx, state, "explorer")
	if err != nil || len(empty.Items) != 0 || empty.BaseDigest == blank.BaseDigest || empty.BaseDigest != withdrawn.NewDigest {
		t.Fatal(empty, err)
	}
	before := followupStateSnapshot(t, state)
	if _, err = s.ConfirmPersonalMemoryChange(ctx, state, first, p.ReviewDigest); err == nil {
		t.Fatal("empty ABA reused original add")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("stale empty ABA modified role")
	}
}

func TestNativePersonalMemoryWithdrawSelectedEvidenceKeepsOriginalReport(t *testing.T) {
	f := setupSelectedCourse(t)
	ctx, state := t.Context(), f.scope.StateDir
	report, err := f.svc.RunDiscovery(ctx, f.request())
	if err != nil || report.Phase != "awaiting_choice" || len(f.model.requests) != 2 {
		t.Fatal(err)
	}
	s := Service{}
	list, err := s.ListPersonalMemory(ctx, state, "explorer")
	if err != nil {
		t.Fatal(err)
	}
	q := PersonalMemoryChangeRequest{Role: "explorer", BaseDigest: list.BaseDigest, Action: "withdraw", ID: f.selection.IntentID}
	p, err := s.PreviewPersonalMemoryChange(ctx, state, q)
	if err != nil || p.Status != "reviewable" {
		t.Fatal(p, err)
	}
	if _, err = s.ConfirmPersonalMemoryChange(ctx, state, q, p.ReviewDigest); err != nil {
		t.Fatal(err)
	}
	historical, err := s.DiscoveryHistory(ctx, state, report.ID)
	if err != nil || !reflect.DeepEqual(historical, report) {
		t.Fatal("withdraw changed historical report", err)
	}
	view, err := s.ReviewDiscoveryReport(ctx, state, report.ID)
	if err != nil || view.Eligibility != "stale" || view.ReportDigest != report.Digest {
		t.Fatal(view, err)
	}
	if _, err = s.PreviewSelectedDiscovery(ctx, state, f.preview.Input.Trial, f.selection); err == nil {
		t.Fatal("withdrawn evidence still usable")
	}
	if _, err = s.AdoptDiscovery(ctx, Adoption{ID: report.ID, StateDir: state, Workspace: t.TempDir(), Pick: 1, Confirm: report.Digest}); err == nil {
		t.Fatal("withdrawn history authorized adoption")
	}
	if len(f.model.requests) != 2 {
		t.Fatal("unexpected model invocation")
	}
}

func TestNativePersonalMemoryDistinctSameSourceAndFutureRecord(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()
	s := Service{}
	scope, seed, err := nativePersonalMemoryScope(state, "organizer")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	_, a, err := personal.Add(nil, contract.CapabilityMemory, PersonalEntry{Kind: "case", Text: "synthetic observation A", Source: "same source"}, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	_, future, err := personal.Add(nil, contract.CapabilityMemory, PersonalEntry{Kind: "intent", Text: "synthetic future due to clock"}, time.Hour, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = withAssistantState(state, seed.name(), true, func(root *os.Root) error { seed.Records = []PersonalRecord{a, future}; return seed.write(root) }); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListPersonalMemory(ctx, state, "organizer")
	if err != nil || len(list.Items) != 2 {
		t.Fatal(list, err)
	}
	for _, r := range list.Items {
		if r.ID == future.ID && r.State != "future" {
			t.Fatal(r)
		}
	}
	detail, err := s.ReadPersonalMemoryDetail(ctx, state, PersonalMemoryDetailRequest{Role: "organizer", BaseDigest: list.BaseDigest, ID: future.ID})
	if err != nil || detail.Record.State != "future" || detail.Record.CanCorrect {
		t.Fatal(detail, err)
	}
	q := PersonalMemoryChangeRequest{Role: "organizer", BaseDigest: list.BaseDigest, Action: "add", Kind: "case", Text: "synthetic observation B", Source: a.Source, TTLHours: 24}
	preview, err := s.PreviewPersonalMemoryChange(ctx, state, q)
	if err != nil || preview.Status != "reviewable" {
		t.Fatal(preview, err)
	}
	result, err := s.ConfirmPersonalMemoryChange(ctx, state, q, preview.ReviewDigest)
	if err != nil {
		t.Fatal(result, err)
	}
	rows, err := scope.All()
	if err != nil || len(rows) != 3 || !reflect.DeepEqual(rows[0], a) || !reflect.DeepEqual(rows[1], future) {
		t.Fatal("same-source add unexpectedly replaced old record", rows, err)
	}
	// Explicit same-text correction is read-only; another exact active
	// entry cannot be silently substituted by a correction.
	same, err := s.PreviewPersonalMemoryChange(ctx, state, PersonalMemoryChangeRequest{Role: "organizer", BaseDigest: result.NewDigest, Action: "correct", ID: a.ID, Text: a.Text})
	if err != nil || same.Status != "existing" || same.ExistingID != a.ID || same.ReviewDigest != "" {
		t.Fatal(same, err)
	}
	if _, err = s.PreviewPersonalMemoryChange(ctx, state, PersonalMemoryChangeRequest{Role: "organizer", BaseDigest: result.NewDigest, Action: "correct", ID: a.ID, Text: q.Text}); err == nil {
		t.Fatal("correction silently duplicated existing entry")
	}
}
