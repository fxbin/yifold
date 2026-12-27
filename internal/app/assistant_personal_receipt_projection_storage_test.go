package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Applied receipts are statements about the exact durable commit preimage
// and its one changed record. They are not a subscription to subsequent
// legacy writes. This oracle uses actual App mutations and independently
// checks the underlying personal records rather than testing UI sort code.
func receiptProjectionStorageAssertOne(t *testing.T, before, after []PersonalRecord, id string, add bool) {
	t.Helper()
	if add {
		if len(after) != len(before)+1 || after[len(after)-1].ID != id {
			t.Fatal("applied add not unique append", after)
		}
		for i := range before {
			if !reflect.DeepEqual(before[i], after[i]) {
				t.Fatal("add altered original record", before[i], after[i])
			}
		}
		return
	}
	if len(before) != len(after) {
		t.Fatal("close record count changed")
	}
	matches := 0
	for i, old := range before {
		expected := old
		if old.ID == id {
			matches++
			expected.Closed = after[i].Closed
			if old.Closed != nil || expected.Closed == nil {
				t.Fatal("not a single actual close", old, after[i])
			}
		}
		if !reflect.DeepEqual(after[i], expected) {
			t.Fatal("close altered original identity/other record", old, after[i])
		}
	}
	if matches != 1 {
		t.Fatal("close ambiguous selected record", matches)
	}
}
func receiptProjectionStorageSeed(t *testing.T, state string, category contract.AgentCapability) (PersonalScope, PersonalRecord) {
	t.Helper()
	scope := nativeTodoReminderTestScope(t, state, category)
	at := time.Now().UTC().Add(time.Hour)
	until := at.Add(time.Hour)
	entry := PersonalEntry{Text: "synthetic existing source", At: &at}
	if category == contract.CapabilityCalendar {
		entry.Until = &until
	}
	r, e := scope.Add(entry, 0)
	if e != nil {
		t.Fatal(e)
	}
	entry.Text = "synthetic existing other"
	if _, e = scope.Add(entry, 0); e != nil {
		t.Fatal(e)
	}
	return scope, r
}
func receiptProjectionStorageLegacyAppend(t *testing.T, scope PersonalScope, marker string) {
	t.Helper()
	at := time.Now().UTC().Add(3 * time.Hour)
	entry := PersonalEntry{Text: marker, At: &at}
	if scope.Category == contract.CapabilityCalendar {
		end := at.Add(time.Hour)
		entry.Until = &end
	}
	if _, e := scope.Add(entry, 0); e != nil {
		t.Fatal(e)
	}
}
func TestNativePersonalReceiptStorageOracleTodoCAS(t *testing.T) {
	for _, action := range []string{"add", "complete"} {
		t.Run(action, func(t *testing.T) {
			state := t.TempDir()
			ctx := t.Context()
			s := Service{}
			scope, target := receiptProjectionStorageSeed(t, state, contract.CapabilityTodo)
			prior, e := scope.All()
			if e != nil {
				t.Fatal(e)
			}
			list, e := s.ListNativePersonalTodos(ctx, state)
			if e != nil || len(list.Items) != len(prior) {
				t.Fatal(list, e)
			}
			var got NativeTodoChangeReceipt
			if action == "add" {
				q := NativeTodoAddRequest{BaseDigest: list.BaseDigest, Text: "synthetic new receipt"}
				p, e := s.PreviewNativeTodoAdd(ctx, state, q)
				if e != nil || p.Status != "reviewable" {
					t.Fatal(p, e)
				}
				got, e = s.ConfirmNativeTodoAdd(ctx, state, NativeTodoAddConfirmRequest{q, p.RecordID, *p.CreatedAt, *p.ValidUntil, p.ReviewDigest})
				if e != nil || got.RecordID != p.RecordID {
					t.Fatal(got, e)
				}
			} else {
				q := NativeTodoCompleteRequest{BaseDigest: list.BaseDigest, RecordID: target.ID}
				p, e := s.PreviewNativeTodoComplete(ctx, state, q)
				if e != nil || p.Status != "reviewable" {
					t.Fatal(p, e)
				}
				got, e = s.ConfirmNativeTodoComplete(ctx, state, NativeTodoCompleteConfirmRequest{q, *p.ReviewedAt, *p.ValidUntil, p.ReviewDigest})
				if e != nil || got.RecordID != target.ID {
					t.Fatal(got, e)
				}
			}
			if got.Status != "applied" || got.Action != action || got.BaseDigest != list.BaseDigest || !contract.ValidEvidenceDigest(got.NewDigest) || got.NewDigest == list.BaseDigest || got.Record == nil || got.Record.ID != got.RecordID {
				t.Fatal(got)
			}
			records, e := scope.All()
			if e != nil {
				t.Fatal(e)
			}
			receiptProjectionStorageAssertOne(t, prior, records, got.RecordID, action == "add")
			// Commit-derived version matches the immediate actual list;
			// later external writes render it stale, not safe to retry.
			fresh, e := s.ListNativePersonalTodos(ctx, state)
			if e != nil || fresh.BaseDigest != got.NewDigest {
				t.Fatal(fresh, e)
			}
			receiptProjectionStorageLegacyAppend(t, scope, "synthetic post-receipt legacy write")
			after := todoReminderHistoryAcceptanceTree(t, state)
			if _, e = s.PreviewNativeTodoAdd(ctx, state, NativeTodoAddRequest{BaseDigest: got.NewDigest, Text: "must not trust stale derived token"}); e == nil {
				t.Fatal("old receipt base authorized after foreign write")
			}
			nativePersonalDayJourneyNoWrite(t, state, after)

			// A real old lock held through confirm returns unknown with no
			// projected record and no replacement base. It cannot patch any
			// prior UI snapshot.
			fresh, e = s.ListNativePersonalTodos(ctx, state)
			if e != nil {
				t.Fatal(e)
			}
			q := NativeTodoAddRequest{BaseDigest: fresh.BaseDigest, Text: "synthetic held lock"}
			p, e := s.PreviewNativeTodoAdd(ctx, state, q)
			if e != nil || p.Status != "reviewable" {
				t.Fatal(p, e)
			}
			path, e := assistantRoot(state)
			if e != nil {
				t.Fatal(e)
			}
			seed, e := nativeTodoSeed(state)
			if e != nil {
				t.Fatal(e)
			}
			lease, e := lock.Acquire(filepath.Join(path, seed.name()+".lock"))
			if e != nil {
				t.Fatal(e)
			}
			heldTree := todoReminderHistoryAcceptanceTree(t, state)
			unknown, e := s.ConfirmNativeTodoAdd(ctx, state, NativeTodoAddConfirmRequest{q, p.RecordID, *p.CreatedAt, *p.ValidUntil, p.ReviewDigest})
			if release := lease.Release(); release != nil {
				t.Fatal(release)
			}
			if e != nil || unknown.Status != "unconfirmed" || unknown.RecordID != p.RecordID || unknown.BaseDigest != fresh.BaseDigest || unknown.ReviewDigest != p.ReviewDigest || unknown.NewDigest != "" || unknown.Record != nil {
				t.Fatal(unknown, e)
			}
			nativePersonalDayJourneyNoWrite(t, state, heldTree)
			cold, e := s.ReadNativePersonalTodoStatus(ctx, state, p.RecordID)
			if e != nil || cold.Status != "not_found" {
				t.Fatal(cold, e)
			}
		})
	}
}
func TestNativePersonalReceiptStorageOracleCalendarCAS(t *testing.T) {
	for _, action := range []string{"add", "cancel"} {
		t.Run(action, func(t *testing.T) {
			state := t.TempDir()
			ctx := t.Context()
			s := Service{}
			scope, target := receiptProjectionStorageSeed(t, state, contract.CapabilityCalendar)
			prior, e := scope.All()
			if e != nil {
				t.Fatal(e)
			}
			list, e := s.ListNativePersonalCalendar(ctx, state)
			if e != nil || len(list.Items) != len(prior) {
				t.Fatal(list, e)
			}
			var got NativeCalendarChangeReceipt
			if action == "add" {
				at := time.Now().UTC().Add(3 * time.Hour)
				end := at.Add(time.Hour)
				q := NativeCalendarAddRequest{BaseDigest: list.BaseDigest, Text: "synthetic new receipt", StartAt: at.Format(time.RFC3339Nano), EndAt: end.Format(time.RFC3339Nano)}
				p, e := s.PreviewNativeCalendarAdd(ctx, state, q)
				if e != nil || p.Status != "reviewable" {
					t.Fatal(p, e)
				}
				got, e = s.ConfirmNativeCalendarAdd(ctx, state, NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
				if e != nil || got.RecordID != p.RecordID {
					t.Fatal(got, e)
				}
			} else {
				q := NativeCalendarCancelRequest{BaseDigest: list.BaseDigest, RecordID: target.ID}
				p, e := s.PreviewNativeCalendarCancel(ctx, state, q)
				if e != nil || p.Status != "reviewable" {
					t.Fatal(p, e)
				}
				got, e = s.ConfirmNativeCalendarCancel(ctx, state, NativeCalendarCancelConfirmRequest{NativeCalendarCancelRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
				if e != nil || got.RecordID != target.ID {
					t.Fatal(got, e)
				}
			}
			if got.Status != "applied" || got.Action != action || got.BaseDigest != list.BaseDigest || !contract.ValidEvidenceDigest(got.NewDigest) || got.NewDigest == list.BaseDigest || got.Record == nil || got.Record.ID != got.RecordID {
				t.Fatal(got)
			}
			records, e := scope.All()
			if e != nil {
				t.Fatal(e)
			}
			receiptProjectionStorageAssertOne(t, prior, records, got.RecordID, action == "add")
			fresh, e := s.ListNativePersonalCalendar(ctx, state)
			if e != nil || fresh.BaseDigest != got.NewDigest {
				t.Fatal(fresh, e)
			}
			receiptProjectionStorageLegacyAppend(t, scope, "synthetic post-receipt legacy write")
			after := todoReminderHistoryAcceptanceTree(t, state)
			at := time.Now().UTC().Add(4 * time.Hour)
			end := at.Add(time.Hour)
			if _, e = s.PreviewNativeCalendarAdd(ctx, state, NativeCalendarAddRequest{BaseDigest: got.NewDigest, Text: "must not trust stale derived token", StartAt: at.Format(time.RFC3339Nano), EndAt: end.Format(time.RFC3339Nano)}); e == nil {
				t.Fatal("stale receipt base authorized")
			}
			nativePersonalDayJourneyNoWrite(t, state, after)
			fresh, e = s.ListNativePersonalCalendar(ctx, state)
			if e != nil {
				t.Fatal(e)
			}
			q := NativeCalendarAddRequest{BaseDigest: fresh.BaseDigest, Text: "synthetic held lock", StartAt: at.Format(time.RFC3339Nano), EndAt: end.Format(time.RFC3339Nano)}
			p, e := s.PreviewNativeCalendarAdd(ctx, state, q)
			if e != nil || p.Status != "reviewable" {
				t.Fatal(p, e)
			}
			path, e := assistantRoot(state)
			if e != nil {
				t.Fatal(e)
			}
			seed, e := nativeCalendarSeed(state)
			if e != nil {
				t.Fatal(e)
			}
			lease, e := lock.Acquire(filepath.Join(path, seed.name()+".lock"))
			if e != nil {
				t.Fatal(e)
			}
			heldTree := todoReminderHistoryAcceptanceTree(t, state)
			unknown, e := s.ConfirmNativeCalendarAdd(ctx, state, NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
			if release := lease.Release(); release != nil {
				t.Fatal(release)
			}
			if e != nil || unknown.Status != "unconfirmed" || unknown.RecordID != p.RecordID || unknown.BaseDigest != fresh.BaseDigest || unknown.ReviewDigest != p.ReviewDigest || unknown.NewDigest != "" || unknown.Record != nil {
				t.Fatal(unknown, e)
			}
			nativePersonalDayJourneyNoWrite(t, state, heldTree)
			cold, e := s.ReadNativePersonalCalendarStatus(ctx, state, p.RecordID)
			if e != nil || cold.Status != "not_found" {
				t.Fatal(cold, e)
			}
		})
	}
}

// A legal legacy record may have a creation instant ahead of the current
// clock. It remains byte-identical across another successful mutation but
// its projected action flag may flip merely by time. The receipt alone
// cannot supply that other row's new time-dependent flag.
func TestNativePersonalReceiptStorageOracleTimeDependentFlags(t *testing.T) {
	for _, category := range []contract.AgentCapability{contract.CapabilityTodo, contract.CapabilityCalendar} {
		t.Run(string(category), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				state := t.TempDir()
				ctx := t.Context()
				s := Service{}
				scope := nativeTodoReminderTestScope(t, state, category)
				_, seed, e := scope.locate()
				if e != nil {
					t.Fatal(e)
				}
				now := time.Now().UTC()
				created := now.Add(time.Second)
				start := now.Add(time.Hour)
				end := start.Add(time.Hour)
				entry := PersonalEntry{Text: "synthetic future legacy record", At: &start}
				if category == contract.CapabilityCalendar {
					entry.Until = &end
				}
				oldRecord := PersonalRecord{ID: domain.NewID("item"), Category: category, Entry: entry, Created: created}
				if e = oldRecord.Validate(); e != nil {
					t.Fatal(e)
				}
				// Isolated legal old file; no production ability is added.
				if e = withAssistantState(state, seed.name(), true, func(root *os.Root) error { seed.Records = []PersonalRecord{oldRecord}; return seed.write(root) }); e != nil {
					t.Fatal(e)
				}
				if category == contract.CapabilityTodo {
					old, e := s.ListNativePersonalTodos(ctx, state)
					if e != nil || len(old.Items) != 1 || old.Items[0].CanComplete {
						t.Fatal(old, e)
					}
					q := NativeTodoAddRequest{BaseDigest: old.BaseDigest, Text: "synthetic new before threshold"}
					p, e := s.PreviewNativeTodoAdd(ctx, state, q)
					if e != nil || p.Status != "reviewable" {
						t.Fatal(p, e)
					}
					time.Sleep(2 * time.Second)
					r, e := s.ConfirmNativeTodoAdd(ctx, state, NativeTodoAddConfirmRequest{q, p.RecordID, *p.CreatedAt, *p.ValidUntil, p.ReviewDigest})
					if e != nil || r.Status != "applied" || r.Record == nil || r.Record.ID == oldRecord.ID {
						t.Fatal(r, e)
					}
					fresh, e := s.ListNativePersonalTodos(ctx, state)
					if e != nil || fresh.BaseDigest != r.NewDigest {
						t.Fatal(fresh, e)
					}
					found := false
					for _, row := range fresh.Items {
						if row.ID == oldRecord.ID {
							found = true
							if !row.CanComplete {
								t.Fatal("time threshold did not alter flag")
							}
						}
					}
					if !found {
						t.Fatal("old row disappeared")
					}
					if nativeTodoItem(oldRecord, now).CanComplete || !nativeTodoItem(oldRecord, created).CanComplete {
						t.Fatal("pure time projection mismatch")
					}
				} else {
					old, e := s.ListNativePersonalCalendar(ctx, state)
					if e != nil || len(old.Items) != 1 || old.Items[0].CanCancel {
						t.Fatal(old, e)
					}
					q := NativeCalendarAddRequest{BaseDigest: old.BaseDigest, Text: "synthetic new before threshold", StartAt: start.Add(2 * time.Hour).Format(time.RFC3339Nano), EndAt: end.Add(2 * time.Hour).Format(time.RFC3339Nano)}
					p, e := s.PreviewNativeCalendarAdd(ctx, state, q)
					if e != nil || p.Status != "reviewable" {
						t.Fatal(p, e)
					}
					time.Sleep(2 * time.Second)
					r, e := s.ConfirmNativeCalendarAdd(ctx, state, NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
					if e != nil || r.Status != "applied" || r.Record == nil || r.Record.ID == oldRecord.ID {
						t.Fatal(r, e)
					}
					fresh, e := s.ListNativePersonalCalendar(ctx, state)
					if e != nil || fresh.BaseDigest != r.NewDigest {
						t.Fatal(fresh, e)
					}
					found := false
					for _, row := range fresh.Items {
						if row.ID == oldRecord.ID {
							found = true
							if !row.CanCancel {
								t.Fatal("time threshold did not alter flag")
							}
						}
					}
					if !found {
						t.Fatal("old row disappeared")
					}
					if nativeCalendarItem(oldRecord, []PersonalRecord{oldRecord}, now).CanCancel || !nativeCalendarItem(oldRecord, []PersonalRecord{oldRecord}, created).CanCancel {
						t.Fatal("pure time projection mismatch")
					}
				}
				records, e := scope.All()
				if e != nil || len(records) != 2 || !reflect.DeepEqual(records[0], oldRecord) {
					t.Fatal("future flag changed storage", records, e)
				}
			})
		})
	}
}

// The injected clock is solely the real Calendar production clock seam.
// A regression within the still-valid review window must nevertheless
// return no applied patch evidence. This is not a claim about injecting a
// clock into the older Todo storage, which has no such seam.
func TestNativePersonalReceiptStorageOracleCalendarClockRegression(t *testing.T) {
	state := t.TempDir()
	ctx := t.Context()
	s := Service{}
	list, e := s.ListNativePersonalCalendar(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC().Add(time.Hour)
	end := at.Add(time.Hour)
	q := NativeCalendarAddRequest{BaseDigest: list.BaseDigest, Text: "synthetic review clock", StartAt: at.Format(time.RFC3339Nano), EndAt: end.Format(time.RFC3339Nano)}
	p, e := s.PreviewNativeCalendarAdd(ctx, state, q)
	if e != nil || p.Status != "reviewable" {
		t.Fatal(p, e)
	}
	before := todoReminderHistoryAcceptanceTree(t, state)
	calls := 0
	clock := func() time.Time {
		calls++
		if calls == 1 {
			return p.CreatedAt.Add(time.Second)
		}
		return p.CreatedAt.Add(time.Millisecond)
	}
	r, e := s.confirmNativeCalendarAdd(ctx, state, NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true}, clock)
	if e != nil || r.Status != "unconfirmed" || r.RecordID != p.RecordID || r.NewDigest != "" || r.Record != nil || calls < 2 {
		t.Fatal(r, e, calls)
	}
	nativePersonalDayJourneyNoWrite(t, state, before)
	cold, e := s.ReadNativePersonalCalendarStatus(ctx, state, p.RecordID)
	if e != nil || cold.Status != "not_found" {
		t.Fatal(cold, e)
	}
}
