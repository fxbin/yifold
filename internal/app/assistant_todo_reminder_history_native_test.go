package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
)

func nativeTodoReminderHistoryFixture(t *testing.T, i int, created time.Time) nativeTodoReminderCheckpoint {
	t.Helper()
	digest := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	record := fmt.Sprintf("item_1_%022d", i)
	c := nativeTodoReminderCheckpoint{
		MandateID: nativeTodoReminderMandateID(record), RecordID: record, ReminderID: fmt.Sprintf("item_2_%022d", i),
		BaseDigest: digest("a"), RecordDigest: digest("b"), RoleDigest: digest("c"), RootDigest: digest("d"),
		CreatedAt: created, UpdatedAt: created, DueAt: created.Add(time.Minute), Until: created.Add(time.Hour), ValidUntil: created.Add(5 * time.Minute),
		Revision: 1, State: "armed",
	}
	var err error
	c.ReviewDigest, err = nativeTodoReminderReviewDigest(c)
	if err != nil || !nativeTodoReminderCheckpointValid(c) {
		t.Fatal(c, err)
	}
	return c
}

func nativeTodoReminderWaitHistoryFixture(t *testing.T, i int, c nativeTodoReminderCheckpoint, started time.Time) nativeTodoReminderWaitGrant {
	t.Helper()
	digest, err := nativeTodoReminderWaitCheckpointDigest(c)
	if err != nil {
		t.Fatal(err)
	}
	g := nativeTodoReminderWaitGrant{
		WaitID: fmt.Sprintf("wait_1_%022d", i), MandateID: c.MandateID, RecordID: c.RecordID, ReminderID: c.ReminderID,
		RootDigest: c.RootDigest, CheckpointDigest: digest, Revision: c.Revision, DurationMinutes: 30,
		CreatedAt: started, StartedAt: started, DueAt: c.DueAt, MandateUntil: c.Until,
		Until: started.Add(30 * time.Minute), ValidUntil: started.Add(5 * time.Minute),
	}
	g.ReviewDigest, err = nativeTodoReminderWaitReviewDigest(g)
	if err != nil || !nativeTodoReminderWaitGrantValid(g, true) {
		t.Fatal(g, err)
	}
	return g
}

func nativeTodoReminderHistoryAssertWire(t *testing.T, out any, top, fields []string) {
	t.Helper()
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err = json.Unmarshal(raw, &wire); err != nil || len(wire) != len(top) {
		t.Fatal(wire, err)
	}
	for _, k := range top {
		if _, ok := wire[k]; !ok {
			t.Fatal("missing top", k)
		}
	}
	var items []map[string]json.RawMessage
	if err = json.Unmarshal(wire["items"], &items); err != nil || items == nil {
		t.Fatal(items, err)
	}
	for _, item := range items {
		if len(item) != len(fields) {
			t.Fatal("unexpected item fields", item)
		}
		for _, k := range fields {
			if _, ok := item[k]; !ok {
				t.Fatal("missing item", k)
			}
		}
	}
}

func TestNativeTodoReminderHistoryProjection(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 1, time.FixedZone("offset", 8*60*60))
	rows := []nativeTodoReminderCheckpoint{}
	for i := 30; i > 0; i-- {
		c := nativeTodoReminderHistoryFixture(t, i, now.Add(-time.Duration(i/2)*time.Second))
		// Historical terminal changes do not turn the index into a status view.
		if i == 1 {
			c.State, c.Revision, c.UpdatedAt = "revoked", 2, c.CreatedAt.Add(time.Second)
		}
		rows = append(rows, c)
	}
	out := projectNativeTodoReminderHistory(rows, "complete", nil)
	if out.Coverage != "partial" || len(out.Items) != 24 || !reflect.DeepEqual(out.Gaps, []string{"output_limit"}) {
		t.Fatal(out)
	}
	for i, item := range out.Items {
		c := nativeTodoReminderHistoryFixture(t, i+1, now.Add(-time.Duration((i+1)/2)*time.Second))
		if item.MandateID != c.MandateID || item.RecordID != c.RecordID || item.ReminderID != c.ReminderID ||
			item.Status != "recorded" || item.CreatedAt.Location() != time.UTC || !item.CreatedAt.Equal(c.CreatedAt) ||
			item.DueAt.Location() != time.UTC || !item.DueAt.Equal(c.DueAt) || item.Until.Location() != time.UTC || !item.Until.Equal(c.Until) {
			t.Fatal(i, item)
		}
	}
	nativeTodoReminderHistoryAssertWire(t, out, []string{"coverage", "items", "gaps"}, []string{"mandate_id", "record_id", "reminder_id", "created_at", "due_at", "until", "status"})
	empty := projectNativeTodoReminderHistory(nil, "complete", nil)
	if empty.Coverage != "complete" || empty.Items == nil || empty.Gaps == nil || len(empty.Items) != 0 || len(empty.Gaps) != 0 {
		t.Fatal(empty)
	}
}

func TestNativeTodoReminderWaitHistoryProjection(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 1, time.FixedZone("offset", 8*60*60))
	c := nativeTodoReminderHistoryFixture(t, 1, now.Add(-time.Minute))
	rows := []nativeTodoReminderWaitGrant{}
	for i := 30; i > 0; i-- {
		rows = append(rows, nativeTodoReminderWaitHistoryFixture(t, i, c, now.Add(-time.Duration(i/2)*time.Second)))
	}
	out := projectNativeTodoReminderWaitHistory(c.MandateID, rows, "partial", []string{"changed", "changed"})
	if out.MandateID != c.MandateID || out.Coverage != "partial" || len(out.Items) != 24 || !reflect.DeepEqual(out.Gaps, []string{"changed", "output_limit"}) {
		t.Fatal(out)
	}
	for i, item := range out.Items {
		g := nativeTodoReminderWaitHistoryFixture(t, i+1, c, now.Add(-time.Duration((i+1)/2)*time.Second))
		if item.WaitID != g.WaitID || item.Revision != g.Revision || item.Status != "claimed" ||
			item.StartedAt.Location() != time.UTC || !item.StartedAt.Equal(g.StartedAt) || item.Until.Location() != time.UTC || !item.Until.Equal(g.Until) {
			t.Fatal(i, item)
		}
	}
	nativeTodoReminderHistoryAssertWire(t, out, []string{"mandate_id", "coverage", "items", "gaps"}, []string{"wait_id", "revision", "started_at", "until", "status"})
	empty := projectNativeTodoReminderWaitHistory(c.MandateID, nil, "complete", nil)
	if empty.MandateID != c.MandateID || empty.Coverage != "complete" || empty.Items == nil || empty.Gaps == nil || len(empty.Items) != 0 {
		t.Fatal(empty)
	}
}

func TestNativeTodoReminderHistoryProjectionFailsClosed(t *testing.T) {
	now := time.Now().UTC()
	c := nativeTodoReminderHistoryFixture(t, 1, now)
	g := nativeTodoReminderWaitHistoryFixture(t, 1, c, now)
	for _, mode := range []string{"unknown_coverage", "unknown_gap", "partial_no_gap", "complete_gap", "unavailable_without_gap", "unavailable_rows", "too_many", "duplicate", "invalid_proof", "wrong_binding"} {
		t.Run(mode, func(t *testing.T) {
			rows, waits := []nativeTodoReminderCheckpoint{c}, []nativeTodoReminderWaitGrant{g}
			coverage, gaps := "complete", []string{}
			switch mode {
			case "unknown_coverage":
				coverage = "private status"
			case "unknown_gap":
				coverage, gaps = "partial", []string{"private path"}
			case "partial_no_gap":
				coverage = "partial"
			case "complete_gap":
				gaps = []string{"changed"}
			case "unavailable_without_gap":
				coverage, rows, waits = "unavailable", nil, nil
			case "unavailable_rows":
				coverage, gaps = "unavailable", []string{"root_limit"}
			case "too_many":
				for i := 2; i <= 129; i++ {
					rows = append(rows, nativeTodoReminderHistoryFixture(t, i, now))
					waits = append(waits, nativeTodoReminderWaitHistoryFixture(t, i, c, now))
				}
			case "duplicate":
				rows, waits = append(rows, c), append(waits, g)
			case "invalid_proof":
				rows[0].ReviewDigest, waits[0].ReviewDigest = "invalid", "invalid"
			case "wrong_binding":
				rows[0].RecordID = nativeTodoReminderHistoryFixture(t, 2, now).RecordID
				// A valid but different mandate grant must never be projected.
				waits[0] = nativeTodoReminderWaitHistoryFixture(t, 2, nativeTodoReminderHistoryFixture(t, 2, now), now)
			}
			out := projectNativeTodoReminderHistory(rows, coverage, gaps)
			wait := projectNativeTodoReminderWaitHistory(c.MandateID, waits, coverage, gaps)
			if !reflect.DeepEqual(out, unavailableNativeTodoReminderHistory()) || !reflect.DeepEqual(wait, unavailableNativeTodoReminderWaitHistory(c.MandateID)) {
				t.Fatal(out, wait)
			}
		})
	}
	absent := projectNativeTodoReminderHistory(nil, "unavailable", []string{"root_limit"})
	wait := projectNativeTodoReminderWaitHistory(c.MandateID, nil, "unavailable", []string{"root_limit"})
	if !reflect.DeepEqual(absent.Gaps, []string{"root_limit"}) || !reflect.DeepEqual(wait.Gaps, []string{"root_limit"}) {
		t.Fatal(absent, wait)
	}
}

func TestNativeTodoReminderHistoryServiceReadOnly(t *testing.T) {
	ctx, s := t.Context(), Service{}
	empty := t.TempDir()
	emptyRoot, err := assistantRoot(empty)
	if err != nil {
		t.Fatal(err)
	}
	e, err := s.ListNativeTodoReminderHistory(ctx, empty)
	if err != nil || e.Coverage != "complete" || len(e.Items) != 0 {
		t.Fatal(e, err)
	}
	id := nativeTodoReminderMandateID(domain.NewID("item"))
	w, err := s.ListNativeTodoReminderWaitHistory(ctx, empty, id)
	if err != nil || w.MandateID != id || w.Coverage != "complete" || len(w.Items) != 0 {
		t.Fatal(w, err)
	}
	if _, err = os.Lstat(emptyRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read created state", err)
	}

	f := nativeTodoReminderWaitStorageSetup(t)
	h, err := f.reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	grant := h.grant
	// A real owner exists, but the index never says running.
	live, err := s.ListNativeTodoReminderWaitHistory(ctx, f.State, grant.MandateID)
	if err != nil || live.Coverage != "complete" || len(live.Items) != 1 || live.Items[0].Status != "claimed" || live.Items[0].WaitID != grant.WaitID {
		t.Fatal(live, err)
	}
	if err = nativeTodoReminderWaitStorageStop(h); err != nil {
		t.Fatal(err)
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	path := f.path(t)
	secondDue := time.Now().UTC().Add(30 * time.Second)
	secondTodo := nativeTodoReminderTestAdd(t, s, f.State, "独立合成提醒", &secondDue)
	secondPreview := nativeTodoReminderTestPreview(t, s, f.State, secondTodo.ID, time.Now)
	second, err := s.ConfirmNativeTodoReminder(ctx, f.State, nativeTodoReminderTestConfirm(secondPreview))
	if err != nil || second.State != "armed" {
		t.Fatal(second, err)
	}
	secondPlan, err := prepareNativeTodoReminderWait(ctx, f.State, NativeTodoReminderWaitRequest{MandateID: second.MandateID, Revision: second.Revision, DurationMinutes: 1}, domain.NewID("wait"), time.Now().UTC(), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	h2, err := reserveNativeTodoReminderWait(ctx, f.State, secondPlan.grant, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	other := h2.grant
	if err = h2.Close(); err != nil {
		t.Fatal(err)
	}

	// A deliberately corrupt former terminal receipt and unrelated CLI-shaped
	// decoy cannot affect the exact verified claim index.
	if err = os.WriteFile(filepath.Join(path, nativeTodoReminderWaitDirectory(grant.WaitID), "final.json"), []byte("not a final receipt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(path, id+".json"), []byte("not a CLI checkpoint"), 0600); err != nil {
		t.Fatal(err)
	}
	before := followupStateSnapshot(t, f.State)
	m, err := s.ListNativeTodoReminderHistory(ctx, f.State)
	if err != nil || m.Coverage != "complete" || len(m.Items) != 2 || len(m.Gaps) != 0 {
		t.Fatal(m, err)
	}
	for _, item := range m.Items {
		if item.Status != "recorded" || item.MandateID == id {
			t.Fatal(item)
		}
	}
	for _, g := range []nativeTodoReminderWaitGrant{grant, other} {
		index, err := s.ListNativeTodoReminderWaitHistory(ctx, f.State, g.MandateID)
		if err != nil || index.Coverage != "complete" || len(index.Items) != 1 || index.Items[0].WaitID != g.WaitID || index.Items[0].Status != "claimed" {
			t.Fatal(index, err)
		}
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, f.State)) {
		t.Fatal("index changed local state")
	}
	// Exact old cold-read still controls conclusions: corrupted final is
	// unknown, and the second wait never had a final receipt at all.
	for _, g := range []nativeTodoReminderWaitGrant{grant, other} {
		v, err := s.ReadNativeTodoReminderWaitStatus(ctx, f.State, g.WaitID)
		if err != nil || v.Status != "unconfirmed" || v.WaitID != g.WaitID {
			t.Fatal(v, err)
		}
	}

	// No affiliation can be inferred from a damaged/missing start receipt.
	damagedID := domain.NewID("wait")
	if err = os.Mkdir(filepath.Join(path, nativeTodoReminderWaitDirectory(damagedID)), 0700); err != nil {
		t.Fatal(err)
	}
	before = followupStateSnapshot(t, f.State)
	for _, g := range []nativeTodoReminderWaitGrant{grant, other} {
		index, err := s.ListNativeTodoReminderWaitHistory(ctx, f.State, g.MandateID)
		if err != nil || index.Coverage != "partial" || len(index.Items) != 1 || index.Items[0].WaitID != g.WaitID || !reflect.DeepEqual(index.Gaps, []string{"candidate_unverified"}) {
			t.Fatal(index, err)
		}
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, f.State)) {
		t.Fatal("read changed damaged receipt")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	m, err = s.ListNativeTodoReminderHistory(cancelled, f.State)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(m, unavailableNativeTodoReminderHistory()) {
		t.Fatal(m, err)
	}
	w, err = s.ListNativeTodoReminderWaitHistory(cancelled, f.State, grant.MandateID)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(w, unavailableNativeTodoReminderWaitHistory(grant.MandateID)) {
		t.Fatal(w, err)
	}
	w, err = s.ListNativeTodoReminderWaitHistory(ctx, f.State, "../private")
	if err == nil || !reflect.DeepEqual(w, unavailableNativeTodoReminderWaitHistory("")) {
		t.Fatal(w, err)
	}
}
