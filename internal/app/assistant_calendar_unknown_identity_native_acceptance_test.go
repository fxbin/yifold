package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func nativeCalendarUnknownIdentityWire(t *testing.T, r NativeCalendarItem) (map[string]any, string) {
	t.Helper()
	raw, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	var fields map[string]any
	if e = json.Unmarshal(raw, &fields); e != nil {
		t.Fatal(e)
	}
	id, _ := fields["identity_digest"].(string)
	delete(fields, "identity_digest")
	return fields, id
}

// Actual unknown cancellation under the existing CLI lock. A different
// authorized local writer then canonically replaces only the hidden body
// in the synthetic fixture (no public "edit same ID" feature is assumed).
// Full CAS rejects the old write; immutable read projection must likewise
// distinguish the replacement from the original unknown cancellation.
func TestNativeCalendarUnknownIdentityAcceptanceOpaqueReplacement(t *testing.T) {
	state := t.TempDir()
	ctx := t.Context()
	s := Service{}
	scope := nativeTodoReminderTestScope(t, state, contract.CapabilityCalendar)
	start, e := time.Parse(time.RFC3339, "2032-02-03T10:30:00+08:00")
	if e != nil {
		t.Fatal(e)
	}
	end := start.Add(time.Hour)
	const oldBody = "SYNTHETIC_OLD_OPAQUE\t原记录"
	const newBody = "SYNTHETIC_NEW_OPAQUE\t替换正文"
	original, e := scope.Add(PersonalEntry{Text: oldBody, At: &start, Until: &end}, 0)
	if e != nil {
		t.Fatal(e)
	}
	otherAt, otherEnd := end, end.Add(time.Hour)
	other, e := scope.Add(PersonalEntry{Text: "synthetic independent event", At: &otherAt, Until: &otherEnd}, 0)
	if e != nil {
		t.Fatal(e)
	}
	beforeRecords, e := scope.All()
	if e != nil || len(beforeRecords) != 2 || beforeRecords[0].ID != original.ID || beforeRecords[1].ID != other.ID {
		t.Fatal(beforeRecords, e)
	}
	todo := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
	if _, e = todo.Add(PersonalEntry{Text: "synthetic unrelated todo"}, 0); e != nil {
		t.Fatal(e)
	}
	old, e := s.ReadNativePersonalCalendarStatus(ctx, state, original.ID)
	if e != nil || old.Status != "found" || old.Record == nil || old.Record.ID != original.ID || old.Record.Displayable || old.Record.Text != "" || old.Record.State != "open" || !old.Record.CanCancel {
		t.Fatal(old, e)
	}
	oldMeta, oldIdentity := nativeCalendarUnknownIdentityWire(t, *old.Record)
	otherRead, e := s.ReadNativePersonalCalendarStatus(ctx, state, other.ID)
	if e != nil || otherRead.Status != "found" || otherRead.Record == nil {
		t.Fatal(otherRead, e)
	}
	_, otherIdentity := nativeCalendarUnknownIdentityWire(t, *otherRead.Record)
	q := NativeCalendarCancelRequest{BaseDigest: old.BaseDigest, RecordID: original.ID}
	p, e := s.PreviewNativeCalendarCancel(ctx, state, q)
	if e != nil || p.Status != "reviewable" || p.ReviewedAt == nil || p.ValidUntil == nil || p.Record.Displayable || p.Record.Text != "" || p.Record.ID != original.ID {
		t.Fatal(p, e)
	}
	_, previewIdentity := nativeCalendarUnknownIdentityWire(t, p.Record)
	confirm := NativeCalendarCancelConfirmRequest{NativeCalendarCancelRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true}
	path, seed, e := scope.locate()
	if e != nil {
		t.Fatal(e)
	}
	lease, e := lock.Acquire(filepath.Join(path, seed.name()+".lock"))
	if e != nil {
		t.Fatal(e)
	}
	held := true
	defer func() {
		if held {
			_ = lease.Release()
		}
	}()
	initial := todoReminderHistoryAcceptanceTree(t, state)
	unknown, e := s.ConfirmNativeCalendarCancel(ctx, state, confirm)
	if e != nil || unknown.Status != "unconfirmed" || unknown.Action != "cancel" || unknown.RecordID != original.ID || unknown.BaseDigest != old.BaseDigest || unknown.ReviewDigest != p.ReviewDigest || unknown.NewDigest != "" || unknown.Record != nil {
		t.Fatal("unknown cancel lost original reviewed identity", unknown, e)
	}
	nativePersonalDayJourneyNoWrite(t, state, initial)
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	held = false
	stillOpen, e := s.ReadNativePersonalCalendarStatus(ctx, state, original.ID)
	if e != nil || stillOpen.Status != "found" || stillOpen.Record == nil || !reflect.DeepEqual(*stillOpen.Record, *old.Record) || stillOpen.BaseDigest != old.BaseDigest {
		t.Fatal(stillOpen, e)
	}
	nativePersonalDayJourneyNoWrite(t, state, initial)

	// The exact original checkpoint format remains valid; a separate
	// writer saves a different hidden record body with the same ID and
	// creation/start/end metadata under the actual shared partition lock.
	var replaced PersonalRecord
	e = withAssistantState(state, seed.name(), true, func(root *os.Root) error {
		if e := seed.read(root); e != nil {
			return e
		}
		for i, r := range seed.Records {
			if r.ID != original.ID {
				continue
			}
			if !reflect.DeepEqual(r, original) {
				// The old CLI writer's persisted time offset is stable, but
				// readback may reconstruct the time.Location pointer.
				if r.Text != original.Text || !r.Created.Equal(original.Created) || r.At == nil || r.Until == nil || !r.At.Equal(*original.At) || !r.Until.Equal(*original.Until) || r.Closed != nil {
					return ErrStateCorrupt
				}
			}
			replaced = r
			replaced.Text = newBody
			seed.Records[i] = replaced
			seed.Revision = domain.NewID("revision")
			return seed.write(root)
		}
		return ErrTaskConflict
	})
	if e != nil {
		t.Fatal(e)
	}
	wantRaw := beforeRecords[0]
	wantRaw.Text = newBody
	if !reflect.DeepEqual(replaced, wantRaw) {
		t.Fatal("replacement changed other original fields")
	}
	afterRaw, e := scope.All()
	if e != nil || len(afterRaw) != 2 || !reflect.DeepEqual(afterRaw[0], wantRaw) || !reflect.DeepEqual(afterRaw[1], beforeRecords[1]) {
		t.Fatal("canonical replacement touched unrelated record", e)
	}
	afterReplacement := todoReminderHistoryAcceptanceTree(t, state)
	nativePersonalDayJourneyOnlyChanged(t, initial, afterReplacement, filepath.Join("assistant-v1", seed.name()))
	replacement, e := s.ReadNativePersonalCalendarStatus(ctx, state, original.ID)
	if e != nil || replacement.Status != "found" || replacement.Record == nil || replacement.Record.Displayable || replacement.Record.Text != "" || replacement.BaseDigest == old.BaseDigest {
		t.Fatal(replacement, e)
	}
	replacementMeta, replacementIdentity := nativeCalendarUnknownIdentityWire(t, *replacement.Record)
	// Without the additive immutable-record identity, these are exactly
	// the same cold public record despite the changed underlying body.
	if !reflect.DeepEqual(oldMeta, replacementMeta) {
		t.Fatal("fixture did not isolate the opaque-body ambiguity", oldMeta, replacementMeta)
	}
	if receipt, e := s.ConfirmNativeCalendarCancel(ctx, state, confirm); e == nil && receipt.Status == "applied" {
		t.Fatal("stale old record was cancelled", receipt)
	}
	nativePersonalDayJourneyNoWrite(t, state, afterReplacement)

	// A separate legacy cancellation closes the replacement, not the
	// originally reviewed record. The current closed state says what is
	// present, not which unknown call produced it.
	cliClosed, e := scope.Close(original.ID, false)
	if e != nil || cliClosed.Closed == nil {
		t.Fatal(cliClosed, e)
	}
	expected := replaced
	expected.Closed = cliClosed.Closed
	if !reflect.DeepEqual(cliClosed, expected) {
		t.Fatal("CLI cancel changed replacement metadata", cliClosed)
	}
	afterClose := todoReminderHistoryAcceptanceTree(t, state)
	nativePersonalDayJourneyOnlyChanged(t, afterReplacement, afterClose, filepath.Join("assistant-v1", seed.name()))
	closed, e := s.ReadNativePersonalCalendarStatus(ctx, state, original.ID)
	if e != nil || closed.Status != "found" || closed.Record == nil || closed.Record.State != "cancelled" || closed.Record.CancelledAt == nil || !closed.Record.CancelledAt.Equal(*cliClosed.Closed) || closed.Record.Displayable || closed.Record.Text != "" {
		t.Fatal(closed, e)
	}
	closedMeta, closedIdentity := nativeCalendarUnknownIdentityWire(t, *closed.Record)
	delete(closedMeta, "cancelled_at")
	closedMeta["state"] = oldMeta["state"]
	closedMeta["can_cancel"] = oldMeta["can_cancel"]
	if !reflect.DeepEqual(closedMeta, oldMeta) {
		t.Fatal("replacement closure differs in other original metadata", closedMeta, oldMeta)
	}
	if receipt, e := s.ConfirmNativeCalendarCancel(ctx, state, confirm); e == nil && receipt.Status == "applied" {
		t.Fatal("old native cancellation attributed CLI closure", receipt)
	}
	nowOther, e := s.ReadNativePersonalCalendarStatus(ctx, state, other.ID)
	if e != nil || nowOther.Status != "found" || nowOther.Record == nil || !reflect.DeepEqual(*nowOther.Record, *otherRead.Record) {
		t.Fatal("unrelated calendar changed", nowOther, e)
	}
	_, nowOtherIdentity := nativeCalendarUnknownIdentityWire(t, *nowOther.Record)
	all, e := scope.All()
	if e != nil || len(all) != 2 || !reflect.DeepEqual(all[0], cliClosed) || !reflect.DeepEqual(all[1], beforeRecords[1]) {
		t.Fatal(all, e)
	}
	for _, v := range []any{old, p, unknown, stillOpen, replacement, closed, nowOther} {
		raw, e := json.Marshal(v)
		if e != nil || strings.Contains(string(raw), "SYNTHETIC_OLD_OPAQUE") || strings.Contains(string(raw), "SYNTHETIC_NEW_OPAQUE") {
			t.Fatal("opaque raw body leaked", e)
		}
	}
	nativePersonalDayJourneyNoWrite(t, state, afterClose)
	if !contract.ValidEvidenceDigest(oldIdentity) || !contract.ValidEvidenceDigest(replacementIdentity) || oldIdentity == replacementIdentity ||
		previewIdentity != oldIdentity || closedIdentity != replacementIdentity || !contract.ValidEvidenceDigest(otherIdentity) || otherIdentity != nowOtherIdentity {
		t.Fatalf("immutable origin evidence absent or ambiguous: old=%t replacement=%t changed=%t previewSame=%t closeSame=%t unrelatedStable=%t",
			contract.ValidEvidenceDigest(oldIdentity), contract.ValidEvidenceDigest(replacementIdentity), oldIdentity != replacementIdentity, previewIdentity == oldIdentity, closedIdentity == replacementIdentity, otherIdentity == nowOtherIdentity)
	}
}
