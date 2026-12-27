package app

import (
	"encoding/json"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestNativeTodoCreateCompleteContract(t *testing.T) {
	ctx := t.Context()
	state := filepath.Join(t.TempDir(), "absent")
	s := Service{}
	l, e := s.ListNativePersonalTodos(ctx, state)
	if e != nil || l.Status != "missing" || len(l.Items) != 0 || l.BaseDigest == "" {
		t.Fatal(l, e)
	}
	due := time.Now().UTC().Add(-time.Hour)
	q := NativeTodoAddRequest{BaseDigest: l.BaseDigest, Text: "合成待办", DueAt: &due}
	p, e := s.PreviewNativeTodoAdd(ctx, state, q)
	if e != nil || p.Status != "reviewable" || p.RecordID == "" || p.CreatedAt == nil || p.ValidUntil == nil || p.ValidUntil.Sub(*p.CreatedAt) != 5*time.Minute || p.Candidate == nil || p.Candidate.ID != p.RecordID || p.Candidate.Text != q.Text || !p.Candidate.DueAt.Equal(due) {
		t.Fatal(p, e)
	}
	start := NativeTodoAddConfirmRequest{NativeTodoAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest}
	bad := start
	bad.Text = "changed"
	if _, e = s.ConfirmNativeTodoAdd(ctx, state, bad); e == nil {
		t.Fatal("wrong text")
	}
	before, e := s.ReadNativePersonalTodoStatus(ctx, state, p.RecordID)
	if e != nil || before.Status != "not_found" {
		t.Fatal(before, e)
	}
	r, e := s.ConfirmNativeTodoAdd(ctx, state, start)
	if e != nil || r.Status != "applied" || r.RecordID != p.RecordID || r.Record == nil || !r.Record.CreatedAt.Equal(*p.CreatedAt) || r.NewDigest == l.BaseDigest {
		t.Fatal(r, e)
	}
	if _, e = s.ConfirmNativeTodoAdd(ctx, state, start); e == nil {
		t.Fatal("stale replay")
	}
	cold, e := s.ReadNativePersonalTodoStatus(ctx, state, p.RecordID)
	if e != nil || cold.Status != "found" || !reflect.DeepEqual(cold.Record, r.Record) || cold.BaseDigest != r.NewDigest {
		t.Fatal(cold, e)
	}
	q.BaseDigest = r.NewDigest
	existing, e := s.PreviewNativeTodoAdd(ctx, state, q)
	if e != nil || existing.Status != "existing" || existing.Existing == nil || existing.Existing.ID != r.RecordID || existing.ReviewDigest != "" || existing.ValidUntil != nil {
		t.Fatal(existing, e)
	}
	closeReq := NativeTodoCompleteRequest{BaseDigest: r.NewDigest, RecordID: r.RecordID}
	cp, e := s.PreviewNativeTodoComplete(ctx, state, closeReq)
	if e != nil || cp.Status != "reviewable" || cp.Record.ID != r.RecordID || cp.ReviewedAt == nil || cp.ValidUntil == nil {
		t.Fatal(cp, e)
	}
	closeConfirm := NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: closeReq, ReviewedAt: *cp.ReviewedAt, ValidUntil: *cp.ValidUntil, ReviewDigest: cp.ReviewDigest}
	closed, e := s.ConfirmNativeTodoComplete(ctx, state, closeConfirm)
	if e != nil || closed.Status != "applied" || closed.Record == nil || closed.Record.State != "closed" || closed.Record.ClosedAt == nil || closed.Record.Text != q.Text || !closed.Record.DueAt.Equal(due) || closed.Record.CanComplete || closed.NewDigest == r.NewDigest {
		t.Fatal(closed, e)
	}
	if _, e = s.ConfirmNativeTodoComplete(ctx, state, closeConfirm); e == nil {
		t.Fatal("stale complete")
	}
	l, e = s.ListNativePersonalTodos(ctx, state)
	if e != nil || l.Status != "checked" || len(l.Items) != 1 || l.Items[0].State != "closed" {
		t.Fatal(l, e)
	}
	closeReq.BaseDigest = l.BaseDigest
	cp, e = s.PreviewNativeTodoComplete(ctx, state, closeReq)
	if e != nil || cp.Status != "existing" || cp.ReviewDigest != "" || !cp.Record.ClosedAt.Equal(*closed.Record.ClosedAt) {
		t.Fatal(cp, e)
	}
	q.BaseDigest = l.BaseDigest
	next, e := s.PreviewNativeTodoAdd(ctx, state, q)
	if e != nil || next.Status != "reviewable" || next.RecordID == r.RecordID {
		t.Fatal("closed task blocked repeat", next, e)
	}
}

func TestNativeTodoUnsafeMetadataAndOtherCategories(t *testing.T) {
	state := t.TempDir()
	ctx := t.Context()
	s := Service{}
	role, _, e := nativePersonalMemoryScope(state, "organizer")
	if e != nil {
		t.Fatal(e)
	}
	memory, e := role.Add(PersonalEntry{Kind: "intent", Text: "synthetic memory"}, time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	calendar := PersonalScope{StateDir: state, Agent: role.Agent, Category: contract.CapabilityCalendar}
	at := time.Now().UTC()
	until := at.Add(time.Hour)
	event, e := calendar.Add(PersonalEntry{Text: "synthetic calendar", At: &at, Until: &until}, 0)
	if e != nil {
		t.Fatal(e)
	}
	todo := PersonalScope{StateDir: state, Agent: role.Agent, Category: contract.CapabilityTodo}
	unsafeRecord, e := todo.Add(PersonalEntry{Text: "synthetic\tlegacy hidden"}, 0)
	if e != nil {
		t.Fatal(e)
	}
	normal, e := todo.Add(PersonalEntry{Text: "different synthetic todo"}, 0)
	if e != nil {
		t.Fatal(e)
	}
	list, e := s.ListNativePersonalTodos(ctx, state)
	if e != nil || len(list.Items) != 2 {
		t.Fatal(list, e)
	}
	for _, r := range list.Items {
		if r.ID == unsafeRecord.ID && (r.Text != "" || r.Displayable || !r.CanComplete) {
			t.Fatal(r)
		}
	}
	raw, e := json.Marshal(list)
	if e != nil || strings.Contains(string(raw), "legacy hidden") || strings.Contains(string(raw), "synthetic memory") || strings.Contains(string(raw), "synthetic calendar") {
		t.Fatal("leak")
	}
	for _, id := range []string{memory.ID, event.ID} {
		cold, e := s.ReadNativePersonalTodoStatus(ctx, state, id)
		if e != nil || cold.Status != "not_found" || cold.Record != nil {
			t.Fatal(cold, e)
		}
		if _, e = s.PreviewNativeTodoComplete(ctx, state, NativeTodoCompleteRequest{BaseDigest: list.BaseDigest, RecordID: id}); e == nil {
			t.Fatal("cross category complete")
		}
	}
	before := followupStateSnapshot(t, state)
	seed, e := nativeTodoSeed(state)
	if e != nil {
		t.Fatal(e)
	}
	q := NativeTodoCompleteRequest{BaseDigest: list.BaseDigest, RecordID: unsafeRecord.ID}
	p, e := s.PreviewNativeTodoComplete(ctx, state, q)
	if e != nil || p.Record.Text != "" || p.Record.Displayable || !p.Record.CanComplete {
		t.Fatal(p, e)
	}
	receipt, e := s.ConfirmNativeTodoComplete(ctx, state, NativeTodoCompleteConfirmRequest{q, *p.ReviewedAt, *p.ValidUntil, p.ReviewDigest})
	if e != nil || receipt.Status != "applied" || receipt.Record.State != "closed" || receipt.Record.Text != "" {
		t.Fatal(receipt, e)
	}
	after := followupStateSnapshot(t, state)
	if len(before) != len(after) {
		t.Fatal("changed number of unrelated files")
	}
	for name, b := range before {
		if filepath.Base(name) != seed.name() && after[name] != b {
			t.Fatal("other partition changed", name)
		}
	}
	rows, e := todo.All()
	if e != nil || len(rows) != 2 {
		t.Fatal(rows, e)
	}
	for _, r := range rows {
		if r.ID == unsafeRecord.ID && (r.Closed == nil || r.Text != unsafeRecord.Text) {
			t.Fatal("legacy lost", r)
		}
		if r.ID == normal.ID && !reflect.DeepEqual(r, normal) {
			t.Fatal("other todo changed", r)
		}
	}
}
func TestNativeTodoProofExpiryAndLegacyAmbiguity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		state := filepath.Join(t.TempDir(), "missing")
		s := Service{}
		l, e := s.ListNativePersonalTodos(ctx, state)
		if e != nil {
			t.Fatal(e)
		}
		for _, text := range []string{"", "leading ", "embedded\nline", "bad\tcontrol", "\u202Ereverse", strings.Repeat("a", 1025)} {
			if _, e = s.PreviewNativeTodoAdd(ctx, state, NativeTodoAddRequest{BaseDigest: l.BaseDigest, Text: text}); e == nil {
				t.Fatal("bad text accepted", text)
			}
		}
		zero := time.Time{}
		if _, e = s.PreviewNativeTodoAdd(ctx, state, NativeTodoAddRequest{BaseDigest: l.BaseDigest, Text: "valid", DueAt: &zero}); e == nil {
			t.Fatal("zero due accepted")
		}
		q := NativeTodoAddRequest{BaseDigest: l.BaseDigest, Text: "synthetic expiry"}
		p, e := s.PreviewNativeTodoAdd(ctx, state, q)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = os.Stat(state); !os.IsNotExist(e) {
			t.Fatal("preview wrote", e)
		}
		c := NativeTodoAddConfirmRequest{q, p.RecordID, *p.CreatedAt, *p.ValidUntil, p.ReviewDigest}
		for _, modify := range []func(*NativeTodoAddConfirmRequest){
			func(q *NativeTodoAddConfirmRequest) { q.RecordID = "item_1_AAAAAAAAAAAAAAAAAAAAAA" },
			func(q *NativeTodoAddConfirmRequest) { q.CreatedAt = q.CreatedAt.Add(time.Second) },
			func(q *NativeTodoAddConfirmRequest) { q.ValidUntil = q.ValidUntil.Add(time.Minute) },
			func(q *NativeTodoAddConfirmRequest) { q.ReviewDigest = q.BaseDigest },
		} {
			bad := c
			modify(&bad)
			if _, e = s.ConfirmNativeTodoAdd(ctx, state, bad); e == nil {
				t.Fatal("tampered proof")
			}
		}
		time.Sleep(5 * time.Minute)
		if _, e = s.ConfirmNativeTodoAdd(ctx, state, c); e == nil {
			t.Fatal("expired add")
		}
		if _, e = os.Stat(state); !os.IsNotExist(e) {
			t.Fatal("expired confirmation wrote")
		}
		role, _, e := nativePersonalMemoryScope(state, "organizer")
		if e != nil {
			t.Fatal(e)
		}
		scope := PersonalScope{StateDir: state, Agent: role.Agent, Category: contract.CapabilityTodo}
		for i := 0; i < 2; i++ {
			if _, e = scope.Add(PersonalEntry{Text: "ambiguous old duplicate"}, 0); e != nil {
				t.Fatal(e)
			}
		}
		l, e = s.ListNativePersonalTodos(ctx, state)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = s.PreviewNativeTodoAdd(ctx, state, NativeTodoAddRequest{BaseDigest: l.BaseDigest, Text: "ambiguous old duplicate"}); e == nil {
			t.Fatal("legacy ambiguous selected")
		}
		cp, e := s.PreviewNativeTodoComplete(ctx, state, NativeTodoCompleteRequest{BaseDigest: l.BaseDigest, RecordID: l.Items[0].ID})
		if e != nil {
			t.Fatal(e)
		}
		cc := NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest{l.BaseDigest, l.Items[0].ID}, *cp.ReviewedAt, *cp.ValidUntil, cp.ReviewDigest}
		before := followupStateSnapshot(t, state)
		bad := cc
		bad.RecordID = l.Items[1].ID
		if _, e = s.ConfirmNativeTodoComplete(ctx, state, bad); e == nil {
			t.Fatal("substituted selected id")
		}
		time.Sleep(5 * time.Minute)
		if _, e = s.ConfirmNativeTodoComplete(ctx, state, cc); e == nil {
			t.Fatal("expired complete")
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
			t.Fatal("failed proof wrote")
		}
	})
}
func TestNativeTodoCASAndUnknownOriginalID(t *testing.T) {
	state := t.TempDir()
	ctx := t.Context()
	s := Service{}
	l, e := s.ListNativePersonalTodos(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	a := NativeTodoAddRequest{BaseDigest: l.BaseDigest, Text: "first synthetic"}
	b := NativeTodoAddRequest{BaseDigest: l.BaseDigest, Text: "second synthetic"}
	pa, e := s.PreviewNativeTodoAdd(ctx, state, a)
	if e != nil {
		t.Fatal(e)
	}
	pb, e := s.PreviewNativeTodoAdd(ctx, state, b)
	if e != nil {
		t.Fatal(e)
	}
	ca := NativeTodoAddConfirmRequest{a, pa.RecordID, *pa.CreatedAt, *pa.ValidUntil, pa.ReviewDigest}
	cb := NativeTodoAddConfirmRequest{b, pb.RecordID, *pb.CreatedAt, *pb.ValidUntil, pb.ReviewDigest}
	start := make(chan struct{})
	type result struct {
		r NativeTodoChangeReceipt
		e error
	}
	res := make(chan result, 2)
	for _, q := range []NativeTodoAddConfirmRequest{ca, cb} {
		go func(q NativeTodoAddConfirmRequest) {
			<-start
			r, e := s.ConfirmNativeTodoAdd(ctx, state, q)
			res <- result{r, e}
		}(q)
	}
	close(start)
	x, y := <-res, <-res
	applied := 0
	for _, z := range []result{x, y} {
		if z.r.Status == "applied" && z.e == nil {
			applied++
		}
	}
	if applied != 1 {
		t.Fatal(x, y)
	}
	l, e = s.ListNativePersonalTodos(ctx, state)
	if e != nil || len(l.Items) != 1 {
		t.Fatal(l, e)
	}
	request := NativeTodoAddRequest{BaseDigest: l.BaseDigest, Text: "uncertain synthetic fixture"}
	p, e := s.PreviewNativeTodoAdd(ctx, state, request)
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
	lease, e := lock.AcquirePrivate(filepath.Join(path, seed.name()+".lock"))
	if e != nil {
		t.Fatal(e)
	}
	receipt, e := s.ConfirmNativeTodoAdd(ctx, state, NativeTodoAddConfirmRequest{request, p.RecordID, *p.CreatedAt, *p.ValidUntil, p.ReviewDigest})
	if e != nil || receipt.Status != "unconfirmed" || receipt.RecordID != p.RecordID || receipt.NewDigest != "" || receipt.Record != nil {
		t.Fatal(receipt, e)
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	cold, e := s.ReadNativePersonalTodoStatus(ctx, state, p.RecordID)
	if e != nil || cold.Status != "not_found" || cold.Record != nil {
		t.Fatal(cold, e)
	}
}

func TestNativeTodoDueInstantAndCorruptColdRead(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()
	s := Service{}
	a := time.Date(2026, 12, 27, 18, 0, 0, 0, time.FixedZone("fixture offset", 8*60*60))
	b := a.UTC()
	l, e := s.ListNativePersonalTodos(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	req := NativeTodoAddRequest{BaseDigest: l.BaseDigest, Text: "synthetic due", DueAt: &a}
	p, e := s.PreviewNativeTodoAdd(ctx, state, req)
	if e != nil || p.Candidate == nil || !p.Candidate.DueAt.Equal(b) {
		t.Fatal(p, e)
	}
	confirm := NativeTodoAddConfirmRequest{req, p.RecordID, *p.CreatedAt, *p.ValidUntil, p.ReviewDigest}
	confirm.DueAt = &b
	r, e := s.ConfirmNativeTodoAdd(ctx, state, confirm)
	if e != nil || r.Status != "applied" || r.Record.DueAt.Location() != time.UTC {
		t.Fatal(r, e)
	}
	req.BaseDigest = r.NewDigest
	req.DueAt = &b
	duplicate, e := s.PreviewNativeTodoAdd(ctx, state, req)
	if e != nil || duplicate.Status != "existing" || duplicate.Existing.ID != r.RecordID {
		t.Fatal(duplicate, e)
	}
	other := b.Add(time.Hour)
	req.DueAt = &other
	distinct, e := s.PreviewNativeTodoAdd(ctx, state, req)
	if e != nil || distinct.Status != "reviewable" || distinct.RecordID == r.RecordID {
		t.Fatal(distinct, e)
	}
	seed, e := nativeTodoSeed(state)
	if e != nil {
		t.Fatal(e)
	}
	path, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(path, seed.name()), []byte("invalid fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	cold, e := s.ReadNativePersonalTodoStatus(ctx, state, r.RecordID)
	if e != nil || cold.Status != "unconfirmed" || cold.BaseDigest != "" || cold.Record != nil {
		t.Fatal(cold, e)
	}
	if _, e = s.ListNativePersonalTodos(ctx, state); e == nil {
		t.Fatal("corrupt treated as empty")
	}
}
