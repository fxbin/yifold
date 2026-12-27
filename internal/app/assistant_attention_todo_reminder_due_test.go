package app

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"sort"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func TestAttentionNativeTodoReminderDueSortedAndBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, state := t.Context(), t.TempDir()
		models := 0
		s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
			models++
			return nil, errors.New("read-only reminder locator cannot construct a provider")
		}}
		type expected struct {
			id, title string
			due       time.Time
		}
		var want []expected
		now := time.Now().UTC()
		// Genuine original authorizations, with deliberately unsorted/tied
		// absolute deadlines. The records are persisted by the existing
		// preview/confirm APIs rather than artificial successful checkpoints.
		for i := 0; i < 27; i++ {
			due := now.Add(-time.Duration((i*11)%7+1) * time.Minute)
			title := fmt.Sprintf("合成提醒定位原待办 %02d", i)
			r := nativeTodoReminderTestAdd(t, s, state, title, &due)
			p := nativeTodoReminderTestPreview(t, s, state, r.ID, time.Now)
			a, err := s.ConfirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(p))
			if err != nil || a.State != "armed" || a.Phase != "due" || a.RecordID != r.ID || a.MandateID != p.MandateID {
				t.Fatal(a, err)
			}
			want = append(want, expected{"native-todo-reminder-" + a.MandateID, title, due})
		}
		// An unrelated actual open record with no reminder authorization
		// must not appear in the mandate locator.
		unrelated := nativeTodoReminderTestAdd(t, s, state, "SYNTHETIC_UNAUTHORIZED_TODO", nil)
		sort.Slice(want, func(i, j int) bool {
			if !want[i].due.Equal(want[j].due) {
				return want[i].due.Before(want[j].due)
			}
			return want[i].id < want[j].id
		})
		before := followupStateSnapshot(t, state)
		first, err := s.Attention(ctx, state)
		if err != nil || len(first.Mandates) != nativeTodoReminderAttentionLimit || !slices.Contains(first.Gaps, nativeTodoReminderAttentionCapGap) ||
			slices.Contains(first.Gaps, nativeTodoReminderAttentionAuthGap) || slices.Contains(first.Gaps, nativeTodoReminderAttentionTodoGap) {
			t.Fatal("true original due locator not bounded/verified", first.Mandates, first.Gaps, err)
		}
		for i, row := range first.Mandates {
			w := want[i]
			expect := AttentionItem{ID: w.id, Title: w.title, Status: "due", Detail: "原授权已到核对时间 · 原截止 " + w.due.Local().Format(time.RFC3339) + " · 请手动核对原编号"}
			if row != expect || row.Title == unrelated.Text || row.ID == unrelated.ID {
				t.Fatal("wrong order/identity or invented authority", i, row, expect)
			}
		}
		second, err := s.Attention(ctx, state)
		if err != nil || !reflect.DeepEqual(first, second) || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || models != 0 {
			t.Fatal("locator read changed bytes or invoked provider", err, models)
		}
		reminders, err := nativeTodoReminderTestScope(t, state, contract.CapabilityReminder).All()
		if err != nil || len(reminders) != 0 {
			t.Fatal("locator created a reminder", reminders, err)
		}
	})
}

func TestAttentionNativeTodoReminderDueFrozenClockAndCheckpoint(t *testing.T) {
	r := acceptanceTodoReminderSetup(t)
	original := r.register(t)
	ctx := t.Context()
	root, err := assistantRoot(r.state)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(root)
	if err != nil {
		t.Fatal(err)
	}
	claims, coverage, _, err := listNativeTodoReminderHistory(ctx, r.state)
	if err != nil || coverage != "complete" || len(claims) != 1 || claims[0].MandateID != original.MandateID {
		t.Fatal(claims, coverage, err)
	}
	read := func(now time.Time, sampled []nativeTodoReminderCheckpoint) AttentionView {
		t.Helper()
		before := followupStateSnapshot(t, r.state)
		var v AttentionView
		if err := attentionNativeTodoReminders(ctx, r.state, root, info, now, sampled, &v); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, r.state)) {
			t.Fatal("projection changed authoritative bytes")
		}
		return v
	}
	// Exact phase uses the one frozen observation instant (not formatted time
	// or a freshly sampled wall clock). At due equality, at expiry equality,
	// and after a clock regression all remain outside the locator.
	for _, now := range []time.Time{r.start.Add(-time.Nanosecond), r.due.Add(-time.Nanosecond), r.due, *original.Until, original.Until.Add(time.Nanosecond)} {
		v := read(now, claims)
		if len(v.Mandates) != 0 || len(v.Gaps) != 0 {
			t.Fatal("non-due/expired/regressed authorization leaked", now, v)
		}
	}
	at := r.due.Add(time.Nanosecond)
	dueView := read(at, claims)
	if len(dueView.Mandates) != 1 || dueView.Mandates[0].ID != "native-todo-reminder-"+original.MandateID || dueView.Mandates[0].Title != r.record.Text || len(dueView.Gaps) != 0 {
		t.Fatal("strictly due original missing", dueView)
	}
	// An invalid in-memory sampled receipt is not a durable authorized
	// checkpoint. This is a defensive projection shape test only.
	bad := claims[0]
	bad.RootDigest = bad.RecordDigest
	v := read(at, []nativeTodoReminderCheckpoint{bad})
	if len(v.Mandates) != 0 || !slices.Contains(v.Gaps, nativeTodoReminderAttentionAuthGap) {
		t.Fatal("unverified receipt projected", v)
	}
	// Real original control changed after the earlier scan. Even if the
	// selected todo is unchanged, the old armed sample must not get a row.
	s := Service{}
	paused, err := s.controlNativeTodoReminder(ctx, r.state, NativeTodoReminderControlRequest{MandateID: original.MandateID, Revision: original.Revision, Action: "pause"}, func() time.Time { return at })
	if err != nil || paused.State != "paused" || paused.Revision != original.Revision+1 {
		t.Fatal(paused, err)
	}
	stale := read(at, claims)
	if len(stale.Mandates) != 0 || !slices.Contains(stale.Gaps, nativeTodoReminderAttentionAuthGap) {
		t.Fatal("stale armed sample became a due locator", stale)
	}
	latest, coverage, _, err := listNativeTodoReminderHistory(ctx, r.state)
	if err != nil || coverage != "complete" || len(latest) != 1 || latest[0].State != "paused" {
		t.Fatal(latest, coverage, err)
	}
	closed := read(at, latest)
	if len(closed.Mandates) != 0 || len(closed.Gaps) != 0 {
		t.Fatal("legitimate paused state requires no locator", closed)
	}
	rows, err := r.reminder.All()
	if err != nil || len(rows) != 0 {
		t.Fatal("read-only locator created a reminder", rows, err)
	}
}

// Exercise the exact shared selected-record rule on two actual partition
// samples separated by a genuine unrelated addition and original completion.
// This is not a claim of atomic observation of concurrent writers.
func TestAttentionNativeTodoReminderDueFinalSelectedSample(t *testing.T) {
	r := acceptanceTodoReminderSetup(t)
	original := r.register(t)
	ctx := t.Context()
	claim, ok, err := readNativeTodoReminder(ctx, r.state, original.MandateID)
	if err != nil || !ok {
		t.Fatal(claim, err)
	}
	path, err := assistantRoot(r.state)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := canonicalNativePersonalRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	seed, file, oldBase, absent, err := nativeTodoRead(ctx, r.state)
	if err != nil || absent {
		t.Fatal(err, absent)
	}
	at := r.due.Add(time.Nanosecond)
	before, phase := nativeTodoReminderAttentionRecord(file, claim, at)
	if phase != "open" || before.ID != r.record.ID {
		t.Fatal(before, phase)
	}
	root, info, err := openAssistantProbeRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	// Use the real existing native add operation, not a fabricated record.
	_ = nativeTodoReminderTestAdd(t, Service{}, r.state, "SYNTHETIC_UNRELATED_NEW_TODO", nil)
	sampled, err := readNativePersonalPinned(root, canonical, seed)
	after, phase := nativeTodoReminderAttentionRecord(sampled.file, claim, at)
	if err != nil || !nativePersonalRootCurrent(root, path, canonical, info) || sampled.baseDigest == oldBase ||
		phase != "open" || !reflect.DeepEqual(after, before) {
		t.Fatal("unrelated addition should retain original selected row", sampled.baseDigest, phase, err)
	}
	if _, err = r.todo.Close(r.record.ID, false); err != nil {
		t.Fatal(err)
	}
	sampled, err = readNativePersonalPinned(root, canonical, seed)
	after, phase = nativeTodoReminderAttentionRecord(sampled.file, claim, at)
	if err != nil || !nativePersonalRootCurrent(root, path, canonical, info) || phase != "closed" || after.ID != "" {
		t.Fatal("known closed original must not produce a due row", phase, after, err)
	}
}
