package app

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Independent test-only oracle for a derived local list: it uses no native
// list projection, record conversion, or storage transition implementation.
// An applied receipt proves the committed list transition at its verified
// base, not that the resulting list remains current after the receipt.
func localTodoReceiptOracle(old NativeTodoList, r NativeTodoChangeReceipt) (NativeTodoList, bool) {
	if r.Status != "applied" || r.Record == nil || r.RecordID != r.Record.ID || r.BaseDigest != old.BaseDigest ||
		!contract.ValidEvidenceDigest(r.NewDigest) || r.NewDigest == old.BaseDigest || r.NewDigest == r.ReviewDigest ||
		!contract.ValidEvidenceDigest(r.Record.IdentityDigest) {
		return NativeTodoList{}, false
	}
	items := append([]NativeTodoItem{}, old.Items...)
	index := -1
	for i, v := range items {
		if v.ID == r.RecordID {
			if index >= 0 {
				return NativeTodoList{}, false
			}
			index = i
		}
	}
	switch r.Action {
	case "add":
		if index >= 0 || r.Record.State != "open" || r.Record.ClosedAt != nil {
			return NativeTodoList{}, false
		}
		items = append(items, *r.Record)
	case "complete":
		if index < 0 || r.Record.State != "closed" || r.Record.ClosedAt == nil || r.Record.CanComplete {
			return NativeTodoList{}, false
		}
		before, after := items[index], *r.Record
		if before.State != "open" || before.ClosedAt != nil {
			return NativeTodoList{}, false
		}
		after.State, after.CanComplete, after.ClosedAt = before.State, before.CanComplete, before.ClosedAt
		if !reflect.DeepEqual(before, after) {
			return NativeTodoList{}, false
		}
		items[index] = *r.Record
	default:
		return NativeTodoList{}, false
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		aClosed, bClosed := a.ClosedAt != nil, b.ClosedAt != nil
		if aClosed != bClosed {
			return !aClosed
		}
		if aClosed {
			if cmp := a.ClosedAt.Compare(*b.ClosedAt); cmp != 0 {
				return cmp > 0
			}
		} else {
			if (a.DueAt == nil) != (b.DueAt == nil) {
				return a.DueAt != nil
			}
			if a.DueAt != nil {
				if cmp := a.DueAt.Compare(*b.DueAt); cmp != 0 {
					return cmp < 0
				}
			}
		}
		if cmp := a.CreatedAt.Compare(b.CreatedAt); cmp != 0 {
			return cmp > 0
		}
		return a.ID < b.ID
	})
	return NativeTodoList{BaseDigest: r.NewDigest, Status: "checked", Items: items}, true
}

func localCalendarReceiptOracle(old NativeCalendarList, r NativeCalendarChangeReceipt) (NativeCalendarList, bool) {
	if r.Status != "applied" || r.Record == nil || r.Record.ID != r.RecordID || r.BaseDigest != old.BaseDigest ||
		!contract.ValidEvidenceDigest(r.NewDigest) || r.NewDigest == old.BaseDigest || r.NewDigest == r.ReviewDigest {
		return NativeCalendarList{}, false
	}
	items := append([]NativeCalendarItem{}, old.Items...)
	index := -1
	for i, v := range items {
		if v.ID == r.RecordID {
			if index >= 0 {
				return NativeCalendarList{}, false
			}
			index = i
		}
	}
	switch r.Action {
	case "add":
		if index >= 0 || r.Record.State != "open" || r.Record.CancelledAt != nil {
			return NativeCalendarList{}, false
		}
		items = append(items, *r.Record)
	case "cancel":
		if index < 0 || r.Record.State != "cancelled" || r.Record.CancelledAt == nil || r.Record.CanCancel {
			return NativeCalendarList{}, false
		}
		before, after := items[index], *r.Record
		if before.State != "open" || before.CancelledAt != nil {
			return NativeCalendarList{}, false
		}
		after.State, after.CanCancel, after.CancelledAt, after.Conflicts = before.State, before.CanCancel, before.CancelledAt, before.Conflicts
		if !reflect.DeepEqual(before, after) {
			return NativeCalendarList{}, false
		}
		items[index] = *r.Record
	default:
		return NativeCalendarList{}, false
	}
	// Build the undirected interval-overlap graph from scratch. Independent
	// pair iteration checks both sides and excludes cancelled records.
	for i := range items {
		items[i].Conflicts = []string{}
	}
	for i := range items {
		if items[i].CancelledAt != nil {
			continue
		}
		for j := i + 1; j < len(items); j++ {
			if items[j].CancelledAt != nil {
				continue
			}
			a, b := items[i], items[j]
			if a.StartAt.Compare(b.EndAt) < 0 && b.StartAt.Compare(a.EndAt) < 0 {
				items[i].Conflicts = append(items[i].Conflicts, b.ID)
				items[j].Conflicts = append(items[j].Conflicts, a.ID)
			}
		}
	}
	for i := range items {
		sort.Strings(items[i].Conflicts)
		if items[i].ID == r.RecordID && !reflect.DeepEqual(items[i].Conflicts, r.Record.Conflicts) {
			return NativeCalendarList{}, false
		}
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		aClosed, bClosed := a.CancelledAt != nil, b.CancelledAt != nil
		if aClosed != bClosed {
			return !aClosed
		}
		if aClosed {
			if cmp := a.CancelledAt.Compare(*b.CancelledAt); cmp != 0 {
				return cmp > 0
			}
		}
		if cmp := a.StartAt.Compare(b.StartAt); cmp != 0 {
			return cmp < 0
		}
		if cmp := a.EndAt.Compare(b.EndAt); cmp != 0 {
			return cmp < 0
		}
		return a.ID < b.ID
	})
	return NativeCalendarList{BaseDigest: r.NewDigest, Status: "checked", Items: items}, true
}

func TestNativeLocalTodoListReceiptMatchesFreshOracle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, state, ctx := Service{}, t.TempDir(), t.Context()
		list, e := s.ListNativePersonalTodos(ctx, state)
		if e != nil || list.Status != "missing" || len(list.Items) != 0 {
			t.Fatal(list, e)
		}
		verified := 0
		assertFresh := func() {
			t.Helper()
			actual, e := s.ListNativePersonalTodos(ctx, state)
			if e != nil || !reflect.DeepEqual(actual, list) {
				t.Fatal("derived todo list is not exact verified commit projection", list, actual, e)
			}
			verified++
		}
		add := func(text string, due *time.Time) NativeTodoItem {
			t.Helper()
			q := NativeTodoAddRequest{BaseDigest: list.BaseDigest, Text: text, DueAt: due}
			p, e := s.PreviewNativeTodoAdd(ctx, state, q)
			if e != nil || p.Status != "reviewable" || p.Candidate == nil {
				t.Fatal(p, e)
			}
			r, e := s.ConfirmNativeTodoAdd(ctx, state, NativeTodoAddConfirmRequest{NativeTodoAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
			if e != nil || r.Status != "applied" || r.Record == nil {
				t.Fatal(r, e)
			}
			next, ok := localTodoReceiptOracle(list, r)
			if !ok {
				t.Fatal("applied append rejected", r)
			}
			list = next // Every next action uses ONLY the derived new base.
			assertFresh()
			return *r.Record
		}
		// Absolute deadline nanos, equivalent offset ties, undated row;
		// all created at the same frozen virtual instant.
		aDue, _ := time.Parse(time.RFC3339Nano, "2000-01-02T08:00:00.000000001+08:00")
		bDue, _ := time.Parse(time.RFC3339Nano, "2000-01-02T00:00:00.000000002Z")
		tieDue, _ := time.Parse(time.RFC3339Nano, "2000-01-02T00:00:00.000000001Z")
		a := add("合成原待办 A", &aDue)
		b := add("合成原待办 B", &bDue)
		c := add("合成无截止 C", nil)
		d := add("合成同截止 D", &tieDue)
		if list.Items[2].ID != b.ID || list.Items[3].ID != c.ID {
			t.Fatal("wrong nano or nil ordering", list)
		}
		if list.Items[0].ID != a.ID && list.Items[0].ID != d.ID {
			t.Fatal(list)
		}
		// A legal opaque CLI row is refreshed explicitly. It has a digest
		// but no exported text, and can be completed without rewriting it.
		scope := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
		legacy, e := scope.Add(PersonalEntry{Text: "旧版\t合成原文"}, 0)
		if e != nil {
			t.Fatal(e)
		}
		list, e = s.ListNativePersonalTodos(ctx, state)
		if e != nil {
			t.Fatal(e)
		}
		complete := func(id string) NativeTodoChangeReceipt {
			t.Helper()
			q := NativeTodoCompleteRequest{BaseDigest: list.BaseDigest, RecordID: id}
			p, e := s.PreviewNativeTodoComplete(ctx, state, q)
			if e != nil || p.Status != "reviewable" {
				t.Fatal(p, e)
			}
			r, e := s.ConfirmNativeTodoComplete(ctx, state, NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
			if e != nil || r.Status != "applied" {
				t.Fatal(r, e)
			}
			next, ok := localTodoReceiptOracle(list, r)
			if !ok {
				t.Fatal("applied completion rejected", r)
			}
			list = next
			assertFresh()
			return r
		}
		opaque := complete(legacy.ID)
		if opaque.Record.Displayable || opaque.Record.Text != "" || !contract.ValidEvidenceDigest(opaque.Record.IdentityDigest) {
			t.Fatal(opaque)
		}
		complete(a.ID)
		complete(c.ID)
		// Old base invalid after another confirmed writer; no speculative
		// projection can authorize a next action.
		old := list
		q := NativeTodoCompleteRequest{BaseDigest: old.BaseDigest, RecordID: b.ID}
		p, e := s.PreviewNativeTodoComplete(ctx, state, q)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = scope.Add(PersonalEntry{Text: "外部合成 CLI 新待办"}, 0); e != nil {
			t.Fatal(e)
		}
		stale, e := s.ConfirmNativeTodoComplete(ctx, state, NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
		if e == nil || stale.NewDigest != "" || stale.Record != nil {
			t.Fatal("stale response was usable", stale, e)
		}
		if _, ok := localTodoReceiptOracle(old, stale); ok {
			t.Fatal("stale projection")
		}
		// Actual native lock-contention returns unknown and no purported
		// replacement record or new list digest.
		list, e = s.ListNativePersonalTodos(ctx, state)
		if e != nil {
			t.Fatal(e)
		}
		q = NativeTodoCompleteRequest{BaseDigest: list.BaseDigest, RecordID: b.ID}
		p, e = s.PreviewNativeTodoComplete(ctx, state, q)
		if e != nil {
			t.Fatal(e)
		}
		seed, e := nativeTodoSeed(state)
		if e != nil {
			t.Fatal(e)
		}
		path, e := assistantRoot(state)
		if e != nil {
			t.Fatal(e)
		}
		lease, e := lock.Acquire(filepath.Join(path, seed.name()+".lock"))
		if e != nil {
			t.Fatal(e)
		}
		unknown, e := s.ConfirmNativeTodoComplete(ctx, state, NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
		if e != nil || unknown.Status != "unconfirmed" || unknown.NewDigest != "" || unknown.Record != nil {
			lease.Release()
			t.Fatal(unknown, e)
		}
		if e = lease.Release(); e != nil {
			t.Fatal(e)
		}
		if _, ok := localTodoReceiptOracle(list, unknown); ok {
			t.Fatal("unknown projection")
		}
		if actual, e := s.ListNativePersonalTodos(ctx, state); e != nil || !reflect.DeepEqual(actual, list) {
			t.Fatal(actual, e)
		}
		t.Logf("todo: %d actual applied receipts reconstructed exactly; stale/unknown produce no usable projection", verified)
	})
}

func TestNativeLocalCalendarListReceiptMatchesFreshOracle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, state, ctx := Service{}, t.TempDir(), t.Context()
		list, e := s.ListNativePersonalCalendar(ctx, state)
		if e != nil || list.Status != "missing" || len(list.Items) != 0 {
			t.Fatal(list, e)
		}
		verified := 0
		assertFresh := func() {
			t.Helper()
			actual, e := s.ListNativePersonalCalendar(ctx, state)
			if e != nil || !reflect.DeepEqual(actual, list) {
				t.Fatal("derived calendar list differs from fresh verified commit projection", list, actual, e)
			}
			verified++
		}
		add := func(text, start, end string) NativeCalendarItem {
			t.Helper()
			q := NativeCalendarAddRequest{BaseDigest: list.BaseDigest, Text: text, StartAt: start, EndAt: end}
			p, e := s.PreviewNativeCalendarAdd(ctx, state, q)
			if e != nil || p.Status != "reviewable" || p.Candidate == nil {
				t.Fatal(p, e)
			}
			r, e := s.ConfirmNativeCalendarAdd(ctx, state, NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
			if e != nil || r.Status != "applied" || r.Record == nil {
				t.Fatal(r, e)
			}
			next, ok := localCalendarReceiptOracle(list, r)
			if !ok {
				t.Fatal(r)
			}
			list = next
			assertFresh()
			return *r.Record
		}
		a := add("跨日 A", "2000-01-02T07:30:00+08:00", "2000-01-02T08:30:00.000000001+08:00")
		b := add("1ns 重叠 B", "2000-01-02T00:30:00Z", "2000-01-02T01:00:00Z")
		c := add("恰相邻 C", "2000-01-02T01:00:00Z", "2000-01-02T02:00:00Z")
		d := add("同起止 D", "2000-01-02T09:00:00+08:00", "2000-01-02T10:00:00+08:00")
		if !reflect.DeepEqual(list.Items[0].Conflicts, []string{b.ID}) || len(list.Items[1].Conflicts) != 1 || len(c.Conflicts) != 0 || !reflect.DeepEqual(d.Conflicts, []string{c.ID}) {
			t.Fatal(list)
		}
		cancel := func(id string) NativeCalendarChangeReceipt {
			t.Helper()
			q := NativeCalendarCancelRequest{BaseDigest: list.BaseDigest, RecordID: id}
			p, e := s.PreviewNativeCalendarCancel(ctx, state, q)
			if e != nil || p.Status != "reviewable" {
				t.Fatal(p, e)
			}
			r, e := s.ConfirmNativeCalendarCancel(ctx, state, NativeCalendarCancelConfirmRequest{NativeCalendarCancelRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
			if e != nil || r.Status != "applied" {
				t.Fatal(r, e)
			}
			next, ok := localCalendarReceiptOracle(list, r)
			if !ok {
				t.Fatal(r)
			}
			list = next
			assertFresh()
			return r
		}
		cancel(b.ID)
		cancel(c.ID)
		for _, x := range list.Items {
			if len(x.Conflicts) != 0 {
				t.Fatal("cancel did not clear reciprocal conflicts", x)
			}
		}
		// An old valid hidden record must not become exposed by the local
		// receipt, and an explicit CLI mutation invalidates old list base.
		scope := nativeTodoReminderTestScope(t, state, contract.CapabilityCalendar)
		start, end := a.StartAt, a.EndAt
		q := NativeCalendarCancelRequest{BaseDigest: list.BaseDigest, RecordID: d.ID}
		p, e := s.PreviewNativeCalendarCancel(ctx, state, q)
		if e != nil {
			t.Fatal(e)
		}
		legacy, e := scope.Add(PersonalEntry{Text: "旧合成\t不展示", At: &start, Until: &end}, 0)
		if e != nil {
			t.Fatal(e)
		}
		stale, e := s.ConfirmNativeCalendarCancel(ctx, state, NativeCalendarCancelConfirmRequest{NativeCalendarCancelRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
		if e == nil || stale.NewDigest != "" || stale.Record != nil {
			t.Fatal(stale, e)
		}
		if _, ok := localCalendarReceiptOracle(list, stale); ok {
			t.Fatal("stale projection")
		}
		list, e = s.ListNativePersonalCalendar(ctx, state)
		if e != nil {
			t.Fatal(e)
		}
		opaque := cancel(legacy.ID)
		if opaque.Record.Displayable || opaque.Record.Text != "" {
			t.Fatal(opaque)
		}
		// The status unknown cannot carry a derived new digest or list item.
		q = NativeCalendarCancelRequest{BaseDigest: list.BaseDigest, RecordID: d.ID}
		p, e = s.PreviewNativeCalendarCancel(ctx, state, q)
		if e != nil {
			t.Fatal(e)
		}
		seed, e := nativeCalendarSeed(state)
		if e != nil {
			t.Fatal(e)
		}
		path, e := assistantRoot(state)
		if e != nil {
			t.Fatal(e)
		}
		lease, e := lock.Acquire(filepath.Join(path, seed.name()+".lock"))
		if e != nil {
			t.Fatal(e)
		}
		unknown, e := s.ConfirmNativeCalendarCancel(ctx, state, NativeCalendarCancelConfirmRequest{NativeCalendarCancelRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
		if e != nil || unknown.Status != "unconfirmed" || unknown.NewDigest != "" || unknown.Record != nil {
			lease.Release()
			t.Fatal(unknown, e)
		}
		if e = lease.Release(); e != nil {
			t.Fatal(e)
		}
		if _, ok := localCalendarReceiptOracle(list, unknown); ok {
			t.Fatal("unknown projection")
		}
		if actual, e := s.ListNativePersonalCalendar(ctx, state); e != nil || !reflect.DeepEqual(actual, list) {
			t.Fatal(actual, e)
		}
		t.Logf("calendar: %d applied receipts reconstructed exactly including reciprocal overlap graph; stale/unknown produce no usable projection", verified)
	})
}

// Time-dependent display permissions are deliberately NOT proven by the
// immutable partition digest. The old false is not upgraded by a receipt.
func TestNativeLocalListReceiptTimeProjectionIsNotFresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, state, ctx := Service{}, t.TempDir(), t.Context()
		for _, category := range []contract.AgentCapability{contract.CapabilityTodo, contract.CapabilityCalendar} {
			scope := nativeTodoReminderTestScope(t, state, category)
			start, end := time.Now().UTC().Add(time.Minute), time.Now().UTC().Add(2*time.Minute)
			entry := PersonalEntry{Text: "合成未来创建字段"}
			if category == contract.CapabilityCalendar {
				entry.At, entry.Until = &start, &end
			}
			original, e := scope.Add(entry, 0)
			if e != nil {
				t.Fatal(e)
			}
			// This valid future CreatedAt is an isolated old-record fixture,
			// never a native add; current read cannot grant completion yet.
			path, file, e := scope.locate()
			if e != nil {
				t.Fatal(e)
			}
			root, e := os.OpenRoot(path)
			if e != nil {
				t.Fatal(e)
			}
			if e = file.read(root); e != nil {
				root.Close()
				t.Fatal(e)
			}
			if e = root.Close(); e != nil {
				t.Fatal(e)
			}
			if len(file.Records) != 1 || file.Records[0].ID != original.ID {
				t.Fatal(file.Records)
			}
			file.Records[0].Created = time.Now().UTC().Add(2 * time.Second)
			file.Revision = domain.NewID("revision")
			raw, e := file.prepareWrite()
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(filepath.Join(path, file.name()), raw, 0600); e != nil {
				t.Fatal(e)
			}
			if category == contract.CapabilityTodo {
				old, e := s.ListNativePersonalTodos(ctx, state)
				if e != nil || old.Items[0].CanComplete {
					t.Fatal(old, e)
				}
				q := NativeTodoAddRequest{BaseDigest: old.BaseDigest, Text: "本次独立新待办"}
				p, e := s.PreviewNativeTodoAdd(ctx, state, q)
				if e != nil {
					t.Fatal(p, e)
				}
				r, e := s.ConfirmNativeTodoAdd(ctx, state, NativeTodoAddConfirmRequest{NativeTodoAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
				if e != nil {
					t.Fatal(r, e)
				}
				derived, ok := localTodoReceiptOracle(old, r)
				if !ok {
					t.Fatal(r)
				}
				if actual, e := s.ListNativePersonalTodos(ctx, state); e != nil || !reflect.DeepEqual(actual, derived) {
					t.Fatal(actual, e)
				}
				time.Sleep(2 * time.Second)
				after, e := s.ListNativePersonalTodos(ctx, state)
				if e != nil || after.BaseDigest != derived.BaseDigest {
					t.Fatal(after, e)
				}
				var oldCan, newCan bool
				for _, x := range derived.Items {
					if x.ID == original.ID {
						oldCan = x.CanComplete
					}
				}
				for _, x := range after.Items {
					if x.ID == original.ID {
						newCan = x.CanComplete
					}
				}
				if oldCan || !newCan {
					t.Fatal("same digest did not distinguish dynamic projection", oldCan, newCan)
				}
			} else {
				old, e := s.ListNativePersonalCalendar(ctx, state)
				if e != nil || old.Items[0].CanCancel {
					t.Fatal(old, e)
				}
				q := NativeCalendarAddRequest{BaseDigest: old.BaseDigest, Text: "本次独立新日程", StartAt: start.Format(time.RFC3339Nano), EndAt: end.Format(time.RFC3339Nano)}
				p, e := s.PreviewNativeCalendarAdd(ctx, state, q)
				if e != nil {
					t.Fatal(p, e)
				}
				r, e := s.ConfirmNativeCalendarAdd(ctx, state, NativeCalendarAddConfirmRequest{NativeCalendarAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalCalendar: true})
				if e != nil {
					t.Fatal(r, e)
				}
				derived, ok := localCalendarReceiptOracle(old, r)
				if !ok {
					t.Fatal(r)
				}
				if actual, e := s.ListNativePersonalCalendar(ctx, state); e != nil || !reflect.DeepEqual(actual, derived) {
					t.Fatal(actual, e)
				}
				time.Sleep(2 * time.Second)
				after, e := s.ListNativePersonalCalendar(ctx, state)
				if e != nil || after.BaseDigest != derived.BaseDigest {
					t.Fatal(after, e)
				}
				var oldCan, newCan bool
				for _, x := range derived.Items {
					if x.ID == original.ID {
						oldCan = x.CanCancel
					}
				}
				for _, x := range after.Items {
					if x.ID == original.ID {
						newCan = x.CanCancel
					}
				}
				if oldCan || !newCan {
					t.Fatal("same digest did not distinguish dynamic projection", oldCan, newCan)
				}
			}
		}
	})
}
