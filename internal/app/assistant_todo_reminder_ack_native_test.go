package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func nativeTodoReminderAckTestCreated(t *testing.T) (Service, string, NativeTodoReminderView, NativeTodoReminderWaitView) {
	t.Helper()
	s := Service{}
	f := nativeTodoReminderWaitStorageSetup(t)
	g := f.Grant
	p := NativeTodoReminderWaitStartRequest{NativeTodoReminderWaitRequest: NativeTodoReminderWaitRequest{MandateID: g.MandateID, Revision: g.Revision, DurationMinutes: g.DurationMinutes},
		WaitID: g.WaitID, CreatedAt: g.CreatedAt, Until: g.Until, ValidUntil: g.ValidUntil, ReviewDigest: g.ReviewDigest, AllowLocalReminder: true}
	v, e := s.startNativeTodoReminderWait(t.Context(), f.State, p, time.Now, func(context.Context, time.Duration) error { t.Fatal("original already due"); return nil })
	if e != nil || v.Status != "ended" || v.Reason != "created" || v.Result == nil || v.Result.ReminderObservation != "found" || v.Result.ReminderCreatedAt == nil {
		t.Fatal(v, e)
	}
	return s, f.State, *v.Result, v
}

func nativeTodoReminderAckTestPreview(t *testing.T, s Service, state string, v NativeTodoReminderView, clock func() time.Time) NativeTodoReminderAckPreview {
	t.Helper()
	q := NativeTodoReminderAckRequest{MandateID: v.MandateID, ReminderID: v.ReminderID}
	r, e := s.ReadNativeTodoReminderAckStatus(t.Context(), state, q)
	if e != nil || r.Status != "open" || r.CreatedAt == nil || !r.CreatedAt.Equal(*v.ReminderCreatedAt) || r.TodoID != v.RecordID || r.ClosedAt != nil || !contract.ValidEvidenceDigest(r.BaseDigest) {
		t.Fatal(r, e)
	}
	p, e := s.previewNativeTodoReminderAck(t.Context(), state, NativeTodoReminderAckPreviewRequest{q, r.BaseDigest}, clock)
	if e != nil || p.Status != "reviewable" || p.ReviewedAt == nil || p.ValidUntil == nil || !p.ValidUntil.Equal(p.ReviewedAt.Add(5*time.Minute)) || !validNativeTodoConfirmation(p.BaseDigest, p.ReviewDigest) || !reflect.DeepEqual(r, p.View) {
		t.Fatal(p, e)
	}
	return p
}
func nativeTodoReminderAckTestConfirm(p NativeTodoReminderAckPreview) NativeTodoReminderAckConfirmRequest {
	return NativeTodoReminderAckConfirmRequest{NativeTodoReminderAckPreviewRequest: p.NativeTodoReminderAckPreviewRequest, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalAcknowledge: true}
}

func nativeTodoReminderAckAssertKeys(t *testing.T, v any, keys ...string) {
	t.Helper()
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	var m map[string]json.RawMessage
	if e = json.Unmarshal(raw, &m); e != nil || len(m) != len(keys) {
		t.Fatal(m, e)
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			t.Fatal("missing", k)
		}
	}
}

func nativeTodoReminderAckAssertVisible(t *testing.T, s Service, state string, v NativeTodoReminderView, reminder bool) {
	t.Helper()
	view, e := s.Attention(t.Context(), state)
	if e != nil {
		t.Fatal(e)
	}
	todo, rem := false, false
	for _, r := range view.Agenda {
		if r.ID == v.RecordID {
			todo = true
		}
		if r.ID == v.ReminderID {
			rem = true
		}
	}
	if !todo || rem != reminder {
		t.Fatal("attention", todo, rem)
	}
	d, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	today, e := PersonalToday(state, d)
	if e != nil {
		t.Fatal(e)
	}
	todo, rem = false, false
	for _, r := range today {
		if r.ID == v.RecordID {
			todo = true
		}
		if r.ID == v.ReminderID {
			rem = true
		}
	}
	if !todo || rem != reminder {
		t.Fatal("today", todo, rem)
	}
}

func TestNativeTodoReminderAckRealCloseAndHistoricalEvidence(t *testing.T) {
	s, state, v, wait := nativeTodoReminderAckTestCreated(t)
	ctx := t.Context()
	scope := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
	otherAt := time.Now().UTC().Add(-time.Second)
	unrelated, e := scope.Add(PersonalEntry{Text: "未被选择的提醒", At: &otherAt}, 0)
	if e != nil {
		t.Fatal(e)
	}
	nativeTodoReminderAckAssertVisible(t, s, state, v, true)
	now := v.Until.Add(time.Second) // Historical reminders can still be read and acknowledged.
	clock := func() time.Time { return now }
	before := followupStateSnapshot(t, state)
	p := nativeTodoReminderAckTestPreview(t, s, state, v, clock)
	nativeTodoReminderAckAssertKeys(t, p.View, "mandate_id", "reminder_id", "status", "todo_id", "base_digest", "created_at")
	nativeTodoReminderAckAssertKeys(t, p, "mandate_id", "reminder_id", "base_digest", "status", "view", "reviewed_at", "valid_until", "review_digest")
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("preview wrote")
	}
	q := nativeTodoReminderAckTestConfirm(p)
	now = now.Add(time.Nanosecond)
	receipt, e := s.confirmNativeTodoReminderAck(ctx, state, q, clock)
	if e != nil || receipt.Status != "applied" || receipt.MandateID != v.MandateID || receipt.ReminderID != v.ReminderID || receipt.BaseDigest != p.BaseDigest || receipt.ReviewDigest != p.ReviewDigest ||
		!contract.ValidEvidenceDigest(receipt.NewDigest) || receipt.NewDigest == p.BaseDigest || receipt.ClosedAt == nil || !receipt.ClosedAt.Equal(now) {
		t.Fatal(receipt, e)
	}
	nativeTodoReminderAckAssertKeys(t, receipt, "mandate_id", "reminder_id", "base_digest", "review_digest", "status", "new_digest", "closed_at")
	after := followupStateSnapshot(t, state)
	seed, e := nativeTodoReminderSeed(state)
	if e != nil {
		t.Fatal(e)
	}
	path, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	partition := filepath.Join(path, seed.name())
	if before[partition] == after[partition] {
		t.Fatal("actual reminder record unchanged")
	}
	delete(before, partition)
	delete(after, partition)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("other on-disk state changed")
	}
	rows, e := scope.All()
	if e != nil || len(rows) != 2 {
		t.Fatal(rows, e)
	}
	closed, found := nativeTodoReminderFind(personalFile{Records: rows}, v.ReminderID)
	if !found || closed.Closed == nil || !closed.Closed.Equal(now) || closed.Text != nativeTodoReminderText(v.RecordID) || !closed.Created.Equal(*v.ReminderCreatedAt) || closed.At == nil || !closed.At.Equal(*v.ReminderCreatedAt) {
		t.Fatal(closed)
	}
	if other, ok := nativeTodoReminderFind(personalFile{Records: rows}, unrelated.ID); !ok || !reflect.DeepEqual(other, unrelated) {
		t.Fatal(other)
	}
	nativeTodoReminderAckAssertVisible(t, s, state, v, false)
	cold, e := s.ReadNativeTodoReminderAckStatus(ctx, state, q.NativeTodoReminderAckRequest)
	if e != nil || cold.Status != "closed" || cold.BaseDigest != receipt.NewDigest || cold.ClosedAt == nil || !cold.ClosedAt.Equal(now) || cold.TodoID != v.RecordID {
		t.Fatal(cold, e)
	}
	nativeTodoReminderAckAssertKeys(t, cold, "mandate_id", "reminder_id", "status", "todo_id", "base_digest", "created_at", "closed_at")
	original, e := s.ReadNativeTodoReminderStatus(ctx, state, v.MandateID)
	if e != nil || !reflect.DeepEqual(original, v) {
		t.Fatal(original, e)
	}
	history, e := s.ReadNativeTodoReminderWaitStatus(ctx, state, wait.WaitID)
	if e != nil || !reflect.DeepEqual(history, wait) {
		t.Fatal(history, e)
	}
	todo, e := s.ReadNativePersonalTodoStatus(ctx, state, v.RecordID)
	if e != nil || todo.Status != "found" || todo.Record == nil || todo.Record.State != "open" {
		t.Fatal(todo, e)
	}
	before = followupStateSnapshot(t, state)
	if _, e = s.confirmNativeTodoReminderAck(ctx, state, q, clock); e == nil {
		t.Fatal("replay permitted")
	}
	if _, e = s.previewNativeTodoReminderAck(ctx, state, p.NativeTodoReminderAckPreviewRequest, clock); e == nil {
		t.Fatal("stale base accepted")
	}
	existing, e := s.previewNativeTodoReminderAck(ctx, state, NativeTodoReminderAckPreviewRequest{q.NativeTodoReminderAckRequest, cold.BaseDigest}, clock)
	if e != nil || existing.Status != "existing" || !reflect.DeepEqual(existing.View, cold) || existing.ReviewDigest != "" || existing.ReviewedAt != nil || existing.ValidUntil != nil {
		t.Fatal(existing, e)
	}
	if _, e = s.CheckNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{MandateID: v.MandateID, Revision: v.Revision, AllowLocalReminder: true}); e == nil {
		t.Fatal("ack re-enabled original check")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("existing/replay wrote")
	}
}

func TestNativeTodoReminderAckProofTamperAndExpiry(t *testing.T) {
	s, state, v, _ := nativeTodoReminderAckTestCreated(t)
	ctx := t.Context()
	now := time.Now().UTC()
	clock := func() time.Time { return now }
	p := nativeTodoReminderAckTestPreview(t, s, state, v, clock)
	original := nativeTodoReminderAckTestConfirm(p)
	before := followupStateSnapshot(t, state)
	for name, edit := range map[string]func(*NativeTodoReminderAckConfirmRequest){
		"consent": func(q *NativeTodoReminderAckConfirmRequest) { q.AllowLocalAcknowledge = false },
		"id":      func(q *NativeTodoReminderAckConfirmRequest) { q.ReminderID = domain.NewID("item") },
		"mandate": func(q *NativeTodoReminderAckConfirmRequest) {
			q.MandateID = nativeTodoReminderMandateID(domain.NewID("item"))
		},
		"base": func(q *NativeTodoReminderAckConfirmRequest) { q.BaseDigest = q.ReviewDigest },
		"review": func(q *NativeTodoReminderAckConfirmRequest) {
			q.ReviewDigest = "sha256:" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		},
		"reviewed": func(q *NativeTodoReminderAckConfirmRequest) { q.ReviewedAt = q.ReviewedAt.Add(-time.Nanosecond) },
		"valid":    func(q *NativeTodoReminderAckConfirmRequest) { q.ValidUntil = q.ValidUntil.Add(time.Nanosecond) },
	} {
		t.Run(name, func(t *testing.T) {
			q := original
			edit(&q)
			if _, e := s.confirmNativeTodoReminderAck(ctx, state, q, clock); e == nil {
				t.Fatal("tampered review accepted")
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("write on denial")
			}
		})
	}
	now = *p.ValidUntil
	if _, e := s.confirmNativeTodoReminderAck(ctx, state, original, clock); e == nil {
		t.Fatal("exact expiry accepted")
	}
	now = p.ReviewedAt.Add(-time.Nanosecond)
	if _, e := s.confirmNativeTodoReminderAck(ctx, state, original, clock); e == nil {
		t.Fatal("backward clock accepted")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("expiry or regression wrote")
	}
}

func TestNativeTodoReminderAckConcurrentCLIAndUnknown(t *testing.T) {
	s, state, v, _ := nativeTodoReminderAckTestCreated(t)
	ctx := t.Context()
	p := nativeTodoReminderAckTestPreview(t, s, state, v, time.Now)
	q := nativeTodoReminderAckTestConfirm(p)
	seed, e := nativeTodoReminderSeed(state)
	if e != nil {
		t.Fatal(e)
	}
	root, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	lease, e := lock.Acquire(filepath.Join(root, seed.name()+".lock"))
	if e != nil {
		t.Fatal(e)
	}
	before := followupStateSnapshot(t, state)
	r, e := s.ConfirmNativeTodoReminderAck(ctx, state, q)
	if e != nil || r.Status != "unconfirmed" || r.MandateID != v.MandateID || r.ReminderID != v.ReminderID || r.NewDigest != "" || r.ClosedAt != nil {
		t.Fatal(r, e)
	}
	nativeTodoReminderAckAssertKeys(t, r, "mandate_id", "reminder_id", "base_digest", "review_digest", "status")
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("locked attempt changed state")
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	scope := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder)
	// Old CLI dismiss is the same actual local close. A stale native receipt
	// may not claim that it performed this already-completed action.
	closed, e := scope.Close(v.ReminderID, false)
	if e != nil {
		t.Fatal(e)
	}
	before = followupStateSnapshot(t, state)
	if _, e = s.ConfirmNativeTodoReminderAck(ctx, state, q); e == nil {
		t.Fatal("stale review accepted after CLI close")
	}
	actual, e := s.ReadNativeTodoReminderAckStatus(ctx, state, q.NativeTodoReminderAckRequest)
	if e != nil || actual.Status != "closed" || actual.ClosedAt == nil || !actual.ClosedAt.Equal(*closed.Closed) {
		t.Fatal(actual, e)
	}
	existing, e := s.PreviewNativeTodoReminderAck(ctx, state, NativeTodoReminderAckPreviewRequest{q.NativeTodoReminderAckRequest, actual.BaseDigest})
	if e != nil || existing.Status != "existing" || existing.ReviewDigest != "" || existing.ValidUntil != nil {
		t.Fatal(existing, e)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("replay rewrote CLI closure")
	}
}

func TestNativeTodoReminderAckNoUnrelatedOrPending(t *testing.T) {
	ctx, s := t.Context(), Service{}
	empty := t.TempDir()
	missing := NativeTodoReminderAckRequest{nativeTodoReminderMandateID(domain.NewID("item")), domain.NewID("item")}
	v, e := s.ReadNativeTodoReminderAckStatus(ctx, empty, missing)
	if e != nil || v.Status != "not_found" {
		t.Fatal(v, e)
	}
	nativeTodoReminderAckAssertKeys(t, v, "mandate_id", "reminder_id", "status")
	r, e := assistantRoot(empty)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Lstat(r); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("read created root", e)
	}

	f := nativeTodoReminderStorageSetup(t)
	c, e := f.register(ctx)
	if e != nil {
		t.Fatal(e)
	}
	q := NativeTodoReminderAckRequest{c.MandateID, c.ReminderID}
	before := followupStateSnapshot(t, f.State)
	v, e = s.ReadNativeTodoReminderAckStatus(ctx, f.State, q)
	if e != nil || v.Status != "not_created" {
		t.Fatal(v, e)
	}
	nativeTodoReminderAckAssertKeys(t, v, "mandate_id", "reminder_id", "status")
	if !reflect.DeepEqual(before, followupStateSnapshot(t, f.State)) {
		t.Fatal("read wrote")
	}
	created, e := s.CheckNativeTodoReminder(ctx, f.State, NativeTodoReminderCheckRequest{MandateID: c.MandateID, Revision: c.Revision, AllowLocalReminder: true})
	if e != nil || created.State != "created" {
		t.Fatal(created, e)
	}
	c, found, e := readNativeTodoReminder(ctx, f.State, q.MandateID)
	if e != nil || !found || c.ReminderCreatedAt == nil {
		t.Fatal(c, found, e)
	}
	// Simulate the durable pending side of the two-phase check but keep the
	// actual already-written reminder: existence alone cannot authorize ack.
	c.State, c.Revision, c.UpdatedAt = "pending", c.Revision-1, *c.ReminderCreatedAt
	if !nativeTodoReminderCheckpointValid(c) {
		t.Fatal(c)
	}
	name := nativeTodoReminderName(c.MandateID)
	data, e := checkpointBytes(name, c)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.path(t), name), data, 0600); e != nil {
		t.Fatal(e)
	}
	before = followupStateSnapshot(t, f.State)
	v, e = s.ReadNativeTodoReminderAckStatus(ctx, f.State, q)
	if e != nil || v.Status != "unconfirmed" {
		t.Fatal(v, e)
	}
	nativeTodoReminderAckAssertKeys(t, v, "mandate_id", "reminder_id", "status")
	if _, e = s.PreviewNativeTodoReminderAck(ctx, f.State, NativeTodoReminderAckPreviewRequest{q, c.BaseDigest}); e == nil {
		t.Fatal("pending ack preview authorized")
	}
	wrong := NativeTodoReminderAckRequest{q.MandateID, domain.NewID("item")}
	v, e = s.ReadNativeTodoReminderAckStatus(ctx, f.State, wrong)
	if e != nil || v.Status != "unconfirmed" {
		t.Fatal(v, e)
	}
	nativeTodoReminderAckAssertKeys(t, v, "mandate_id", "reminder_id", "status")
	if !reflect.DeepEqual(before, followupStateSnapshot(t, f.State)) {
		t.Fatal("pending/wrong read changed state")
	}
}

// Regression between the App proof sample and the first storage sample
// is still a regression even if both timestamps are inside the five-minute
// window and all subsequent storage samples recover.
func TestNativeTodoReminderAckClockRegressesAcrossBoundary(t *testing.T) {
	s, state, v, _ := nativeTodoReminderAckTestCreated(t)
	p := nativeTodoReminderAckTestPreview(t, s, state, v, time.Now)
	q := nativeTodoReminderAckTestConfirm(p)
	before := followupStateSnapshot(t, state)
	samples := 0
	clock := func() time.Time {
		samples++
		switch samples {
		case 1:
			return q.ReviewedAt.Add(2 * time.Second)
		case 2:
			return q.ReviewedAt.Add(time.Second)
		default:
			return q.ReviewedAt.Add(3 * time.Second)
		}
	}
	r, e := s.confirmNativeTodoReminderAck(t.Context(), state, q, clock)
	if e != nil || r.Status != "unconfirmed" || r.NewDigest != "" || r.ClosedAt != nil || samples < 2 {
		t.Fatal("clock regression crossed App/storage boundary", samples, r, e)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("regressed confirmation wrote")
	}
	cold, e := s.ReadNativeTodoReminderAckStatus(t.Context(), state, q.NativeTodoReminderAckRequest)
	if e != nil || cold.Status != "open" || cold.BaseDigest != q.BaseDigest {
		t.Fatal(cold, e)
	}
}
