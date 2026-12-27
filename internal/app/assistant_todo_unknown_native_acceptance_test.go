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
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// The UI session ledger must recover the ORIGINAL attempted record, not a
// subsequently created lookalike. Exercise actual old-CLI lock and writer
// against the unchanged production add/preview/confirm/cold-read surface.
func TestNativeTodoUnknownAcceptanceAddDecoy(t *testing.T) {
	state := t.TempDir()
	ctx := t.Context()
	s := Service{}
	scope := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
	if _, e := scope.Add(PersonalEntry{Text: "synthetic unrelated seed"}, 0); e != nil {
		t.Fatal(e)
	}
	list, e := s.ListNativePersonalTodos(ctx, state)
	if e != nil || len(list.Items) != 1 {
		t.Fatal(list, e)
	}
	due := time.Now().UTC().Add(time.Hour)
	request := NativeTodoAddRequest{BaseDigest: list.BaseDigest, Text: "synthetic same content and due, different identity", DueAt: &due}
	p, e := s.PreviewNativeTodoAdd(ctx, state, request)
	if e != nil || p.Status != "reviewable" || p.CreatedAt == nil || p.ValidUntil == nil {
		t.Fatal(p, e)
	}
	original := p.RecordID
	confirm := NativeTodoAddConfirmRequest{NativeTodoAddRequest: request, RecordID: original, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest}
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
	held := true
	defer func() {
		if held {
			_ = lease.Release()
		}
	}()
	before := todoReminderHistoryAcceptanceTree(t, state)
	unknown, e := s.ConfirmNativeTodoAdd(ctx, state, confirm)
	if e != nil || unknown.Action != "add" || unknown.Status != "unconfirmed" || unknown.RecordID != original || unknown.BaseDigest != confirm.BaseDigest || unknown.ReviewDigest != confirm.ReviewDigest || unknown.NewDigest != "" || unknown.Record != nil {
		t.Fatal("unknown add lost original identity", unknown, e)
	}
	if !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, state)) {
		t.Fatal("held old lock allowed write")
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	held = false
	missing, e := s.ReadNativePersonalTodoStatus(ctx, state, original)
	if e != nil || missing.Status != "not_found" || missing.RecordID != original || missing.Record != nil || missing.BaseDigest != list.BaseDigest {
		t.Fatal(missing, e)
	}

	// Independent legacy writer makes the same visible content and due but
	// not the same record. It is never evidence of the unknown native add.
	lookalike, e := scope.Add(PersonalEntry{Text: request.Text, At: &due}, 0)
	if e != nil || lookalike.ID == original {
		t.Fatal(lookalike, e)
	}
	afterWrite := todoReminderHistoryAcceptanceTree(t, state)
	cold, e := s.ReadNativePersonalTodoStatus(ctx, state, original)
	if e != nil || cold.RecordID != original || cold.Status != "not_found" || cold.Record != nil || cold.BaseDigest == "" || cold.BaseDigest == list.BaseDigest {
		t.Fatal("substituted lookalike for original attempted ID", cold, e)
	}
	decoy, e := s.ReadNativePersonalTodoStatus(ctx, state, lookalike.ID)
	if e != nil || decoy.Status != "found" || decoy.Record == nil || decoy.RecordID != lookalike.ID || decoy.Record.ID != lookalike.ID || decoy.Record.Text != request.Text || decoy.Record.DueAt == nil || !decoy.Record.DueAt.Equal(due) || decoy.BaseDigest != cold.BaseDigest {
		t.Fatal(decoy, e)
	}
	request.BaseDigest = cold.BaseDigest
	duplicate, e := s.PreviewNativeTodoAdd(ctx, state, request)
	if e != nil || duplicate.Status != "existing" || duplicate.RecordID != lookalike.ID || duplicate.Existing == nil || duplicate.Existing.ID == original ||
		duplicate.ReviewDigest != "" || duplicate.Candidate != nil || duplicate.ValidUntil != nil {
		t.Fatal("duplicate preview was mistaken for original receipt", duplicate, e)
	}
	if r, e := s.ConfirmNativeTodoAdd(ctx, state, confirm); e == nil && r.Status == "applied" {
		t.Fatal("stale original add replay applied", r)
	}
	list, e = s.ListNativePersonalTodos(ctx, state)
	if e != nil || len(list.Items) != 2 {
		t.Fatal(list, e)
	}
	for _, row := range list.Items {
		if row.ID == original {
			t.Fatal("original ID appeared after cold reads/failed replay")
		}
	}
	if !reflect.DeepEqual(afterWrite, todoReminderHistoryAcceptanceTree(t, state)) {
		t.Fatal("cold/read/duplicate preview/stale confirmation wrote bytes")
	}
}

// The actual completion fact belongs to the current immutable original ID;
// a later CLI close may settle what is visible without proving the failed
// native call did it. Legacy opaque text stays hidden in every projection.
func TestNativeTodoUnknownAcceptanceCompleteCLIAndCorruption(t *testing.T) {
	state := t.TempDir()
	ctx := t.Context()
	s := Service{}
	scope := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
	due := time.Now().UTC().Add(-time.Hour)
	const opaque = "SYNTHETIC_OPAQUE_LEGACY\tTEXT"
	r, e := scope.Add(PersonalEntry{Text: opaque, At: &due}, 0)
	if e != nil {
		t.Fatal(e)
	}
	list, e := s.ListNativePersonalTodos(ctx, state)
	if e != nil || len(list.Items) != 1 {
		t.Fatal(list, e)
	}
	q := NativeTodoCompleteRequest{BaseDigest: list.BaseDigest, RecordID: r.ID}
	p, e := s.PreviewNativeTodoComplete(ctx, state, q)
	if e != nil || p.Status != "reviewable" || p.ReviewedAt == nil || p.ValidUntil == nil || p.Record.Displayable || p.Record.Text != "" || p.Record.ID != r.ID {
		t.Fatal(p, e)
	}
	confirm := NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest}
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
	held := true
	defer func() {
		if held {
			_ = lease.Release()
		}
	}()
	before := todoReminderHistoryAcceptanceTree(t, state)
	unknown, e := s.ConfirmNativeTodoComplete(ctx, state, confirm)
	if e != nil || unknown.Status != "unconfirmed" || unknown.Action != "complete" || unknown.RecordID != r.ID || unknown.BaseDigest != q.BaseDigest ||
		unknown.ReviewDigest != p.ReviewDigest || unknown.Record != nil || unknown.NewDigest != "" {
		t.Fatal("unknown complete lost original identity", unknown, e)
	}
	if !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, state)) {
		t.Fatal("held legacy lock allowed completion")
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	held = false
	open, e := s.ReadNativePersonalTodoStatus(ctx, state, r.ID)
	if e != nil || open.Status != "found" || open.RecordID != r.ID || open.Record == nil || open.Record.ID != r.ID || open.Record.State != "open" || open.Record.ClosedAt != nil ||
		open.Record.Displayable || open.Record.Text != "" || !open.Record.CanComplete || open.BaseDigest != q.BaseDigest {
		t.Fatal("unknown complete became closed", open, e)
	}
	if !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, state)) {
		t.Fatal("open cold read rewrote state")
	}

	// A different authorized writer now actually closes the original. The
	// native confirmation is stale and only current state may be reported.
	cliClosed, e := scope.Close(r.ID, false)
	if e != nil || cliClosed.Closed == nil {
		t.Fatal(cliClosed, e)
	}
	original := r
	original.Closed = cliClosed.Closed
	if !reflect.DeepEqual(original, cliClosed) {
		t.Fatal("legacy close altered original record", cliClosed)
	}
	after := todoReminderHistoryAcceptanceTree(t, state)
	cold, e := s.ReadNativePersonalTodoStatus(ctx, state, r.ID)
	if e != nil || cold.Status != "found" || cold.RecordID != r.ID || cold.Record == nil || cold.Record.ID != r.ID || cold.Record.State != "closed" || cold.Record.ClosedAt == nil ||
		!cold.Record.ClosedAt.Equal(*cliClosed.Closed) || cold.Record.CanComplete || cold.Record.Displayable || cold.Record.Text != "" ||
		!cold.Record.CreatedAt.Equal(open.Record.CreatedAt) || cold.Record.DueAt == nil || !cold.Record.DueAt.Equal(due) || cold.BaseDigest == "" || cold.BaseDigest == q.BaseDigest {
		t.Fatal("cold current closure mismatched actual CLI fact", cold, e)
	}
	raw, e := json.Marshal(cold)
	if e != nil || strings.Contains(string(raw), "SYNTHETIC_OPAQUE_LEGACY") || strings.Contains(string(raw), opaque) {
		t.Fatal("opaque body leaked", e)
	}
	if receipt, e := s.ConfirmNativeTodoComplete(ctx, state, confirm); e == nil && receipt.Status == "applied" {
		t.Fatal("stale native completion claimed CLI closure", receipt)
	}
	q.BaseDigest = cold.BaseDigest
	already, e := s.PreviewNativeTodoComplete(ctx, state, q)
	if e != nil || already.Status != "existing" || already.ReviewDigest != "" || already.ReviewedAt != nil || already.ValidUntil != nil ||
		already.Record.ID != r.ID || already.Record.ClosedAt == nil || !already.Record.ClosedAt.Equal(*cliClosed.Closed) || already.Record.Text != "" {
		t.Fatal(already, e)
	}
	rows, e := scope.All()
	if e != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0], cliClosed) {
		t.Fatal(rows, e)
	}
	if !reflect.DeepEqual(after, todoReminderHistoryAcceptanceTree(t, state)) {
		t.Fatal("cold closure/rejected stale confirm rewrote record")
	}

	// Damage the actual selected partition in this isolated fixture. The
	// original ID must cold-project unknown, never not_found/closed, and
	// neither read nor stale confirmation may write a replacement.
	if e = os.WriteFile(filepath.Join(path, seed.name()), []byte("synthetic corrupt exact original todo partition"), 0600); e != nil {
		t.Fatal(e)
	}
	damaged := todoReminderHistoryAcceptanceTree(t, state)
	fractured, e := s.ReadNativePersonalTodoStatus(ctx, state, r.ID)
	if e != nil || fractured.RecordID != r.ID || fractured.Status != "unconfirmed" || fractured.BaseDigest != "" || fractured.Record != nil {
		t.Fatal("corruption treated as known state", fractured, e)
	}
	if _, e = s.ListNativePersonalTodos(ctx, state); e == nil {
		t.Fatal("corruption treated as empty list")
	}
	if v, e := s.ConfirmNativeTodoComplete(ctx, state, confirm); e == nil && v.Status == "applied" {
		t.Fatal("corrupt partition treated as retryable", v)
	}
	if !reflect.DeepEqual(damaged, todoReminderHistoryAcceptanceTree(t, state)) {
		t.Fatal("damaged cold read repaired/wrote bytes")
	}
}
