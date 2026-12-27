package app

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func nativeCalendarIdentityTestOriginal(t *testing.T, s Service, state, id string) NativeCalendarItem {
	t.Helper()
	v, e := s.ReadNativePersonalCalendarStatus(t.Context(), state, id)
	if e != nil || v.Status != "found" || v.Record == nil || v.Record.ID != id || !contract.ValidEvidenceDigest(v.Record.IdentityDigest) {
		t.Fatal(v, e)
	}
	return *v.Record
}

func nativeCalendarIdentityExpected(t *testing.T, r PersonalRecord) string {
	t.Helper()
	r.Closed = nil
	d, e := canonicaljson.Fingerprint("yifold-native-calendar-identity-v1", r)
	if e != nil || !contract.ValidEvidenceDigest(d) {
		t.Fatal(d, e)
	}
	todo, e := todoIdentity(r)
	if e != nil || d == todo {
		t.Fatal("calendar identity must be domain separated", d, e)
	}
	return d
}

func TestNativeCalendarImmutableIdentityAcrossConflictsAndCancellation(t *testing.T) {
	s, state, ctx := Service{}, t.TempDir(), t.Context()
	const start = "2027-01-02T08:00:00.000000001+08:00"
	const end = "2027-01-02T09:00:00.000000001+08:00"
	p := nativeCalendarTestPreview(t, s, state, "合成原日程", start, end, time.Now)
	if !contract.ValidEvidenceDigest(p.Candidate.IdentityDigest) {
		t.Fatal(p)
	}
	q := nativeCalendarTestConfirm(p, "合成原日程", start, end)
	r, e := s.ConfirmNativeCalendarAdd(ctx, state, q)
	if e != nil || r.Status != "applied" || r.Record == nil || r.Record.IdentityDigest != p.Candidate.IdentityDigest || r.Record.StartAt.Location() != time.UTC || r.Record.EndAt.Location() != time.UTC {
		t.Fatal(r, e)
	}
	identity := r.Record.IdentityDigest
	cold := nativeCalendarIdentityTestOriginal(t, s, state, q.RecordID)
	if cold.IdentityDigest != identity || cold.StartAt.Format(time.RFC3339Nano) != "2027-01-02T00:00:00.000000001Z" || len(cold.Conflicts) != 0 {
		t.Fatal(cold)
	}
	scope := nativeTodoReminderTestScope(t, state, contract.CapabilityCalendar)
	// New native records store UTC, so canonical original is independent of
	// the user's legal timezone spelling, while preserving nanoseconds.
	records, e := scope.All()
	if e != nil || len(records) != 1 {
		t.Fatal(records, e)
	}
	if id := nativeCalendarIdentityExpected(t, records[0]); id != identity {
		t.Fatal("not exact canonical original", id, identity)
	}
	l, e := s.ListNativePersonalCalendar(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	duplicate, e := s.PreviewNativeCalendarAdd(ctx, state, NativeCalendarAddRequest{BaseDigest: l.BaseDigest, Text: q.Text, StartAt: cold.StartAt.Format(time.RFC3339Nano), EndAt: cold.EndAt.Format(time.RFC3339Nano)})
	if e != nil || duplicate.Status != "existing" || duplicate.Existing == nil || duplicate.Existing.IdentityDigest != identity {
		t.Fatal(duplicate, e)
	}
	overlap := nativeCalendarTestAdd(t, s, state, "重叠合成日程", "2027-01-02T00:00:00.000000002Z", "2027-01-02T00:30:00Z")
	cold = nativeCalendarIdentityTestOriginal(t, s, state, q.RecordID)
	if cold.IdentityDigest != identity || !reflect.DeepEqual(cold.Conflicts, []string{overlap.ID}) || overlap.IdentityDigest == identity {
		t.Fatal(cold, overlap)
	}
	_, otherCancel := nativeCalendarTestCancel(t, s, state, overlap.ID)
	other, e := s.ConfirmNativeCalendarCancel(ctx, state, otherCancel)
	if e != nil || other.Status != "applied" || other.Record == nil || other.Record.IdentityDigest != overlap.IdentityDigest {
		t.Fatal(other, e)
	}
	cold = nativeCalendarIdentityTestOriginal(t, s, state, q.RecordID)
	if cold.IdentityDigest != identity || len(cold.Conflicts) != 0 {
		t.Fatal("conflict graph affected immutable identity", cold)
	}
	cp, cq := nativeCalendarTestCancel(t, s, state, q.RecordID)
	if cp.Record.IdentityDigest != identity {
		t.Fatal(cp)
	}
	closed, e := s.ConfirmNativeCalendarCancel(ctx, state, cq)
	if e != nil || closed.Status != "applied" || closed.Record == nil || closed.Record.IdentityDigest != identity || closed.Record.State != "cancelled" {
		t.Fatal(closed, e)
	}
	cold = nativeCalendarIdentityTestOriginal(t, s, state, q.RecordID)
	if !reflect.DeepEqual(cold, *closed.Record) || cold.IdentityDigest != identity {
		t.Fatal(cold)
	}
	before := followupStateSnapshot(t, state)
	l, e = s.ListNativePersonalCalendar(ctx, state)
	if e != nil || len(l.Items) != 2 {
		t.Fatal(l, e)
	}
	for _, v := range l.Items {
		if !contract.ValidEvidenceDigest(v.IdentityDigest) {
			t.Fatal(v)
		}
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("identity reads caused state writes")
	}
}

func TestNativeCalendarImmutableIdentityOpaqueLegacyOffset(t *testing.T) {
	s, state, ctx := Service{}, t.TempDir(), t.Context()
	scope := nativeTodoReminderTestScope(t, state, contract.CapabilityCalendar)
	start, e := time.Parse(time.RFC3339Nano, "2027-01-02T08:00:00.000000001+08:00")
	if e != nil {
		t.Fatal(e)
	}
	end := start.Add(time.Hour)
	r, e := scope.Add(PersonalEntry{Text: "旧版\t不可展示的合成正文", At: &start, Until: &end}, 0)
	if e != nil {
		t.Fatal(e)
	}
	old := nativeCalendarIdentityTestOriginal(t, s, state, r.ID)
	if old.Displayable || old.Text != "" || old.State != "open" || old.StartAt.Location() != time.UTC || old.EndAt.Location() != time.UTC {
		t.Fatal(old)
	}
	records, e := scope.All()
	if e != nil || len(records) != 1 || records[0].At.Format(time.RFC3339Nano) != start.Format(time.RFC3339Nano) || records[0].Until.Format(time.RFC3339Nano) != end.Format(time.RFC3339Nano) {
		t.Fatal(records, e)
	}
	rawOriginal := records[0]
	identity := nativeCalendarIdentityExpected(t, rawOriginal)
	if identity != old.IdentityDigest {
		t.Fatal(identity, old)
	}
	// Legacy original stores an explicit offset. The view normalizes UTC,
	// but the digest binds the original persisted record, not that projection.
	changedOffset := rawOriginal
	utcStart, utcEnd := start.UTC(), end.UTC()
	changedOffset.At, changedOffset.Until = &utcStart, &utcEnd
	if nativeCalendarIdentityExpected(t, changedOffset) == identity {
		t.Fatal("original stored representation not bound")
	}
	// An isolated alternative opaque body has the same projected original
	// fields but cannot match its identity. The independent storage suite
	// also verifies the actual held-lock unknown/canonical replacement case.
	alternative := rawOriginal
	alternative.Text = "另一个\t隐藏合成正文"
	if alternative.Validate() != nil {
		t.Fatal("fixture invalid")
	}
	alt := nativeCalendarItem(alternative, []PersonalRecord{alternative}, time.Now().UTC())
	if alt.Displayable || alt.Text != "" || alt.IdentityDigest == identity || !contract.ValidEvidenceDigest(alt.IdentityDigest) {
		t.Fatal(alt)
	}
	alt.IdentityDigest = identity
	if !reflect.DeepEqual(alt, old) {
		t.Fatal("fixture did not isolate hidden body", alt, old)
	}
	p, q := nativeCalendarTestCancel(t, s, state, r.ID)
	if p.Record.IdentityDigest != identity || p.Record.Text != "" {
		t.Fatal(p)
	}
	receipt, e := s.ConfirmNativeCalendarCancel(ctx, state, q)
	if e != nil || receipt.Status != "applied" || receipt.Record == nil || receipt.Record.IdentityDigest != identity || receipt.Record.Displayable || receipt.Record.Text != "" {
		t.Fatal(receipt, e)
	}
	records, e = scope.All()
	if e != nil || len(records) != 1 || records[0].Closed == nil {
		t.Fatal(records, e)
	}
	expect := rawOriginal
	expect.Closed = records[0].Closed
	if !reflect.DeepEqual(expect, records[0]) || nativeCalendarIdentityExpected(t, records[0]) != identity {
		t.Fatal("old offset or body was rewritten", records)
	}
	cold := nativeCalendarIdentityTestOriginal(t, s, state, r.ID)
	if !reflect.DeepEqual(cold, *receipt.Record) || cold.IdentityDigest != identity {
		t.Fatal(cold)
	}
	for _, v := range []any{old, p, receipt, cold} {
		data, e := json.Marshal(v)
		if e != nil || strings.Contains(string(data), "不可展示") || strings.Contains(string(data), "旧版") || !strings.Contains(string(data), "\"identity_digest\"") {
			t.Fatal("hidden text leaked or digest omitted", string(data), e)
		}
	}
}

func TestNativeCalendarIdentityInvalidProjectionFailsClosed(t *testing.T) {
	start := time.Now().UTC()
	end := start.Add(time.Hour)
	r := PersonalRecord{ID: domain.NewID("item"), Category: contract.CapabilityCalendar, Entry: PersonalEntry{Text: "synthetic", At: &start, Until: &end}, Created: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}
	if item := nativeCalendarItem(r, []PersonalRecord{r}, start); item.IdentityDigest != "" || item.ID != "" || item.Text != "" {
		t.Fatal(item)
	}
}
