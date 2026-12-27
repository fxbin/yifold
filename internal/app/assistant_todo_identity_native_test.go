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
)

func nativeTodoIdentityTestItem(t *testing.T, s Service, state, id string) NativeTodoItem {
	t.Helper()
	v, e := s.ReadNativePersonalTodoStatus(t.Context(), state, id)
	if e != nil || v.Status != "found" || v.Record == nil || v.Record.ID != id || !contract.ValidEvidenceDigest(v.Record.IdentityDigest) {
		t.Fatal(v, e)
	}
	return *v.Record
}

func TestNativeTodoImmutableIdentityAcrossRealReceipts(t *testing.T) {
	s, state, ctx := Service{}, t.TempDir(), t.Context()
	due := time.Now().UTC().Add(time.Minute)
	l, e := s.ListNativePersonalTodos(ctx, state)
	if e != nil {
		t.Fatal(e)
	}
	q := NativeTodoAddRequest{BaseDigest: l.BaseDigest, Text: "本机合成待办原身份", DueAt: &due}
	p, e := s.PreviewNativeTodoAdd(ctx, state, q)
	if e != nil || p.Status != "reviewable" || p.Candidate == nil || !contract.ValidEvidenceDigest(p.Candidate.IdentityDigest) {
		t.Fatal(p, e)
	}
	add, e := s.ConfirmNativeTodoAdd(ctx, state, NativeTodoAddConfirmRequest{NativeTodoAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
	if e != nil || add.Status != "applied" || add.Record == nil || add.Record.IdentityDigest != p.Candidate.IdentityDigest {
		t.Fatal(add, e)
	}
	identity := add.Record.IdentityDigest
	cold := nativeTodoIdentityTestItem(t, s, state, p.RecordID)
	if cold.IdentityDigest != identity || cold.Text != q.Text {
		t.Fatal(cold)
	}
	// The existing reminder registration preview shares the same immutable
	// selected original record projection without changing the checkpoint.
	rem, e := s.PreviewNativeTodoReminder(ctx, state, NativeTodoReminderRequest{BaseDigest: add.NewDigest, RecordID: p.RecordID, DurationHours: 1})
	if e != nil || rem.Status != "reviewable" || rem.Record == nil || rem.Record.IdentityDigest != identity {
		t.Fatal(rem, e)
	}

	scope := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
	hidden, e := scope.Add(PersonalEntry{Text: "旧合成\t不可显示", At: &due}, 0)
	if e != nil {
		t.Fatal(e)
	}
	other, e := scope.Add(PersonalEntry{Text: "无关的新待办"}, 0)
	if e != nil {
		t.Fatal(e)
	}
	h0 := nativeTodoIdentityTestItem(t, s, state, hidden.ID)
	if h0.Displayable || h0.Text != "" || h0.IdentityDigest == identity {
		t.Fatal(h0)
	}
	if later := nativeTodoIdentityTestItem(t, s, state, p.RecordID); later.IdentityDigest != identity {
		t.Fatal("unrelated item changed identity", later)
	}
	otherBefore := nativeTodoIdentityTestItem(t, s, state, other.ID)
	for _, original := range []NativeTodoItem{cold, h0} {
		v, e := s.ReadNativePersonalTodoStatus(ctx, state, original.ID)
		if e != nil || v.Record == nil || v.Record.IdentityDigest != original.IdentityDigest {
			t.Fatal(v, e)
		}
		q := NativeTodoCompleteRequest{BaseDigest: v.BaseDigest, RecordID: original.ID}
		p, e := s.PreviewNativeTodoComplete(ctx, state, q)
		if e != nil || p.Status != "reviewable" || p.Record.IdentityDigest != original.IdentityDigest {
			t.Fatal(p, e)
		}
		r, e := s.ConfirmNativeTodoComplete(ctx, state, NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
		if e != nil || r.Status != "applied" || r.Record == nil || r.Record.State != "closed" || r.Record.IdentityDigest != original.IdentityDigest {
			t.Fatal(r, e)
		}
		got := nativeTodoIdentityTestItem(t, s, state, original.ID)
		if !reflect.DeepEqual(got, *r.Record) || got.IdentityDigest != original.IdentityDigest || got.Displayable != original.Displayable || got.Text != original.Text {
			t.Fatal(got)
		}
		b, e := json.Marshal(got)
		if e != nil || !strings.Contains(string(b), "\"identity_digest\"") || strings.Contains(string(b), "旧合成") || strings.Contains(string(b), "不可显示") {
			t.Fatal("hidden raw bytes in projection", string(b), e)
		}
	}
	if got := nativeTodoIdentityTestItem(t, s, state, other.ID); !reflect.DeepEqual(got, otherBefore) {
		t.Fatal("unrelated record changed", got)
	}
	before := followupStateSnapshot(t, state)
	list, e := s.ListNativePersonalTodos(ctx, state)
	if e != nil || len(list.Items) != 3 {
		t.Fatal(list, e)
	}
	for _, r := range list.Items {
		if !contract.ValidEvidenceDigest(r.IdentityDigest) {
			t.Fatal("list omitted current identity")
		}
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("reads changed state")
	}
}

func TestNativeTodoImmutableIdentityRejectsSameIDOpaqueReplacement(t *testing.T) {
	s, state, ctx := Service{}, t.TempDir(), t.Context()
	scope := nativeTodoReminderTestScope(t, state, contract.CapabilityTodo)
	due := time.Now().UTC().Add(time.Hour)
	legacy, e := scope.Add(PersonalEntry{Text: "甲\t旧隐藏原文", At: &due}, 0)
	if e != nil {
		t.Fatal(e)
	}
	v, e := s.ReadNativePersonalTodoStatus(ctx, state, legacy.ID)
	if e != nil || v.Record == nil || v.Record.Displayable || v.Record.Text != "" || !contract.ValidEvidenceDigest(v.Record.IdentityDigest) {
		t.Fatal(v, e)
	}
	old := *v.Record
	q := NativeTodoCompleteRequest{BaseDigest: v.BaseDigest, RecordID: legacy.ID}
	preview, e := s.PreviewNativeTodoComplete(ctx, state, q)
	if e != nil || preview.Status != "reviewable" || preview.Record.IdentityDigest != old.IdentityDigest {
		t.Fatal(preview, e)
	}
	confirm := NativeTodoCompleteConfirmRequest{NativeTodoCompleteRequest: q, ReviewedAt: *preview.ReviewedAt, ValidUntil: *preview.ValidUntil, ReviewDigest: preview.ReviewDigest}
	// Only the isolated synthetic fixture is rewritten as a fully canonical
	// replacement: same ID and all metadata, different opaque body.
	path, seed, e := scope.locate()
	if e != nil {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = seed.read(root); e != nil {
		root.Close()
		t.Fatal(e)
	}
	if e = root.Close(); e != nil {
		t.Fatal(e)
	}
	if len(seed.Records) != 1 {
		t.Fatal(seed.Records)
	}
	seed.Records[0].Text = "乙\t另一隐藏原文"
	seed.Revision = domain.NewID("revision")
	raw, e := seed.prepareWrite()
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(path, seed.name()), raw, 0600); e != nil {
		t.Fatal(e)
	}
	before := followupStateSnapshot(t, state)
	newV, e := s.ReadNativePersonalTodoStatus(ctx, state, legacy.ID)
	if e != nil || newV.Record == nil || newV.Record.Displayable || newV.Record.Text != "" || newV.BaseDigest == q.BaseDigest || newV.Record.IdentityDigest == old.IdentityDigest ||
		!contract.ValidEvidenceDigest(newV.Record.IdentityDigest) {
		t.Fatal(newV, e)
	}
	// Before the additive digest these two public projections were identical.
	newItem := *newV.Record
	newItem.IdentityDigest = old.IdentityDigest
	if !reflect.DeepEqual(newItem, old) {
		t.Fatal("replacement modified metadata, not isolated body", newItem, old)
	}
	if _, e = s.ConfirmNativeTodoComplete(ctx, state, confirm); e == nil {
		t.Fatal("stale original CAS accepted after replacement")
	}
	b, e := json.Marshal(newV)
	if e != nil || strings.Contains(string(b), "另一隐藏") || strings.Contains(string(b), "旧隐藏") {
		t.Fatal("opaque content exposed", string(b), e)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("read or denied stale CAS wrote")
	}
}

func TestNativeTodoIdentityProjectionFailsClosed(t *testing.T) {
	invalid := PersonalRecord{ID: domain.NewID("item"), Category: contract.CapabilityTodo, Entry: PersonalEntry{Text: "synthetic"}, Created: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}
	if item := nativeTodoItem(invalid, time.Now()); item.IdentityDigest != "" || item.ID != "" || item.Text != "" {
		t.Fatal("invalid digest projected readable identity", item)
	}
}
