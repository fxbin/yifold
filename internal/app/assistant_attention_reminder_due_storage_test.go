package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func attentionDueStorageMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Use the actual B31 cold checkpoint index and original root identity, then
// the B72 pure Attention projection with one explicit observation instant.
func attentionDueStorageObserve(t *testing.T, state string, now time.Time) (AttentionView, string) {
	t.Helper()
	path, err := assistantRoot(state)
	attentionDueStorageMust(t, err)
	before, err := os.Lstat(path)
	attentionDueStorageMust(t, err)
	rows, coverage, _, err := listNativeTodoReminderHistory(t.Context(), state)
	attentionDueStorageMust(t, err)
	v := AttentionView{}
	attentionDueStorageMust(t, attentionNativeTodoReminders(t.Context(), state, path, before, now, rows, &v))
	return v, coverage
}

func attentionDueStorageAssert(t *testing.T, v AttentionView, mandate, title string, due time.Time, want bool) {
	t.Helper()
	count := 0
	for _, row := range v.Mandates {
		if row.ID != "native-todo-reminder-"+mandate {
			continue
		}
		count++
		if !want || row.Status != "due" || row.Title != title || row.ReviewRevision != 0 ||
			!strings.Contains(row.Detail, "原授权已到核对时间") || !strings.Contains(row.Detail, "请手动核对原编号") ||
			!strings.Contains(row.Detail, due.Local().Format(time.RFC3339)) {
			t.Fatal("unexpected/actionable or incorrect original due locator", row)
		}
		for _, falseClaim := range []string{"已送达", "已开始", "可立即执行", "已经执行", "运行中"} {
			if strings.Contains(row.Detail, falseClaim) {
				t.Fatal("locator inferred live host or delivery", row)
			}
		}
	}
	if (want && count != 1) || (!want && count != 0) {
		t.Fatal("original due locator presence mismatch", count, want)
	}
}

func TestAttentionNativeTodoReminderDueActualWaitInterruptions(t *testing.T) {
	for _, mode := range []string{"grant-only", "intent-only", "after-reminder"} {
		t.Run(mode, func(t *testing.T) {
			w := acceptanceTodoWaitSetup(t)
			r := w.reminder
			// Existing B30 child really exits 79 at persisted grant, global
			// check intent, or actual reminder while original mandate pending.
			todoReminderHistoryAcceptanceCrash(t, r.state, w.start, w.now, mode)
			now := r.due.Add(time.Nanosecond)
			before := todoReminderHistoryAcceptanceTree(t, r.state)
			grant, intent, final, found, err := readNativeTodoReminderWait(t.Context(), r.state, w.start.WaitID)
			if err != nil || !found || grant.WaitID != w.start.WaitID || final != nil || (intent != nil) != (mode != "grant-only") {
				t.Fatal("physical child boundary not reached", found, err)
			}
			original, found, err := readNativeTodoReminder(t.Context(), r.state, w.original.MandateID)
			if err != nil || !found || original.RecordID != r.record.ID || original.ReminderID != r.preview.ReminderID {
				t.Fatal("original authority identity missing", found, err)
			}
			wantsDue := mode != "after-reminder"
			actualReminders, err := r.reminder.All()
			attentionDueStorageMust(t, err)
			if wantsDue {
				if original.State != "armed" || original.Revision != w.original.Revision || original.ReminderCreatedAt != nil || len(actualReminders) != 0 {
					t.Fatal("grant or intent was confused with actual delivery", original.State, original.Revision, len(actualReminders))
				}
			} else if original.State != "pending" || original.ReminderCreatedAt == nil || len(actualReminders) != 1 || actualReminders[0].ID != original.ReminderID {
				t.Fatal("actual pending and found reminder boundary not reached")
			}
			for range 2 {
				v, coverage := attentionDueStorageObserve(t, r.state, now)
				if coverage != "complete" {
					t.Fatal("valid original authority not structurally indexed", coverage)
				}
				attentionDueStorageAssert(t, v, original.MandateID, r.record.Text, original.DueAt, wantsDue)
				nativePersonalDayJourneyNoWrite(t, r.state, before)
			}
			// Existing public pending Attention displays only a check_host
			// Issue, even if the original reminder record actually exists.
			if !wantsDue {
				attention, err := (Service{}).Attention(t.Context(), r.state)
				attentionDueStorageMust(t, err)
				attentionDueStorageAssert(t, attention, original.MandateID, r.record.Text, original.DueAt, false)
				issues := 0
				for _, row := range attention.Issues {
					if row.ID == "native-todo-reminder-"+original.MandateID {
						issues++
						if row.Status != "check_host" || row.ReviewRevision != 0 {
							t.Fatal("pending promoted to action or delivery", row)
						}
					}
				}
				if issues != 1 {
					t.Fatal("actual pending issue lost", issues)
				}
			}
			cold, err := (Service{}).ReadNativeTodoReminderWaitStatus(t.Context(), r.state, w.start.WaitID)
			if err != nil || cold.Status != "unconfirmed" || cold.Result != nil {
				t.Fatal("read-only Attention inferred wait outcome", cold, err)
			}
			nativePersonalDayJourneyNoWrite(t, r.state, before)
			t.Logf("real child exit79 at %s: authority=%s, observed reminders=%d, due-locator=%t; no state writes", mode, original.State, len(actualReminders), wantsDue)
		})
	}
}

func TestAttentionNativeTodoReminderDueExactSelectedRecordNotPartitionVersion(t *testing.T) {
	r := acceptanceTodoReminderSetup(t)
	original := r.register(t)
	now := r.due.Add(time.Nanosecond)
	// A real other todo append changes the old partition base but not the
	// bound record's canonical digest. It must not remove the due locator.
	other, err := r.todo.Add(PersonalEntry{Text: "SYNTHETIC_LATER_UNRELATED_TODO"}, 0)
	attentionDueStorageMust(t, err)
	todo, err := (Service{}).ListNativePersonalTodos(t.Context(), r.state)
	attentionDueStorageMust(t, err)
	if todo.BaseDigest == r.request.BaseDigest || other.ID == r.record.ID {
		t.Fatal("fixture failed actual unrelated change")
	}
	before := todoReminderHistoryAcceptanceTree(t, r.state)
	v, coverage := attentionDueStorageObserve(t, r.state, now)
	if coverage != "complete" {
		t.Fatal(coverage)
	}
	attentionDueStorageAssert(t, v, original.MandateID, r.record.Text, *original.DueAt, true)
	for _, row := range v.Mandates {
		if row.Title == other.Text || row.Title == r.other.Text {
			t.Fatal("unrelated record promoted to selected due locator", row)
		}
	}
	nativePersonalDayJourneyNoWrite(t, r.state, before)

	for _, mode := range []string{"text", "due", "closed", "deleted"} {
		t.Run(mode, func(t *testing.T) {
			r := acceptanceTodoReminderSetup(t)
			original := r.register(t)
			if mode == "closed" || mode == "deleted" {
				_, err = r.todo.Close(r.record.ID, mode == "deleted")
				attentionDueStorageMust(t, err)
			} else {
				// Synthetic exact-ID mutation through the existing private
				// transaction; no mutation is performed by the projection.
				_, err = r.todo.update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) {
					for i := range rows {
						if rows[i].ID == r.record.ID {
							if mode == "text" {
								rows[i].Text = "SYNTHETIC_CHANGED_SELECTED_TODO"
							} else {
								at := r.due.Add(time.Hour)
								rows[i].At = &at
							}
							return rows, rows[i], nil
						}
					}
					return nil, PersonalRecord{}, errors.New("missing fixture record")
				})
				attentionDueStorageMust(t, err)
			}
			before := todoReminderHistoryAcceptanceTree(t, r.state)
			v, coverage := attentionDueStorageObserve(t, r.state, r.due.Add(time.Nanosecond))
			if coverage != "complete" {
				t.Fatal("authority metadata itself still valid", coverage)
			}
			attentionDueStorageAssert(t, v, original.MandateID, r.record.Text, *original.DueAt, false)
			nativePersonalDayJourneyNoWrite(t, r.state, before)
		})
	}
}

func TestAttentionNativeTodoReminderDueClockAndExpiry(t *testing.T) {
	f := nativeTodoReminderStorageSetup(t)
	c, err := f.register(t.Context())
	attentionDueStorageMust(t, err)
	if !c.UpdatedAt.After(c.DueAt) {
		t.Fatal("fixture must physically be due before latest review")
	}
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	for _, tc := range []struct {
		name string
		now  time.Time
		want bool
	}{
		{"clock-regressed-but-past-due", c.UpdatedAt.Add(-time.Nanosecond), false},
		{"current", c.UpdatedAt, true},
		{"until-equal", c.Until, false},
		{"expired", c.Until.Add(time.Nanosecond), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, coverage := attentionDueStorageObserve(t, f.State, tc.now)
			if coverage != "complete" {
				t.Fatal(coverage)
			}
			attentionDueStorageAssert(t, v, c.MandateID, f.Todo.Text, c.DueAt, tc.want)
			nativePersonalDayJourneyNoWrite(t, f.State, before)
		})
	}
}

func TestAttentionNativeTodoReminderDuePhysicalCoverageRefusal(t *testing.T) {
	for _, mode := range []string{"wrong-role", "wrong-root", "corrupt-checkpoint", "alias-checkpoint", "missing-lock", "alias-lock", "root-limit"} {
		t.Run(mode, func(t *testing.T) {
			r := acceptanceTodoReminderSetup(t)
			original := r.register(t)
			path, err := assistantRoot(r.state)
			attentionDueStorageMust(t, err)
			name := nativeTodoReminderName(original.MandateID)
			full := filepath.Join(path, name)
			switch mode {
			case "wrong-role", "wrong-root":
				c, found, err := readNativeTodoReminder(t.Context(), r.state, original.MandateID)
				if err != nil || !found {
					t.Fatal(err)
				}
				other := "sha256:" + strings.Repeat("a", 64)
				if mode == "wrong-role" {
					c.RoleDigest = other
				} else {
					c.RootDigest = other
				}
				c.ReviewDigest, err = nativeTodoReminderReviewDigest(c)
				attentionDueStorageMust(t, err)
				if !nativeTodoReminderCheckpointValid(c) {
					t.Fatal("expected canonical but wrong binding fixture")
				}
				raw, err := checkpointBytes(name, c)
				attentionDueStorageMust(t, err)
				attentionDueStorageMust(t, os.WriteFile(full, raw, 0600))
			case "corrupt-checkpoint":
				attentionDueStorageMust(t, os.WriteFile(full, []byte("{partial"), 0600))
			case "alias-checkpoint", "alias-lock":
				p := full
				if mode == "alias-lock" {
					p += ".lock"
				}
				held := filepath.Join(t.TempDir(), "displaced")
				attentionDueStorageMust(t, os.Rename(p, held))
				attentionDueStorageMust(t, os.Symlink(held, p))
			case "missing-lock":
				attentionDueStorageMust(t, os.Remove(full+".lock"))
			case "root-limit":
				for i := 0; i <= nativeTodoReminderHistoryRootLimit; i++ {
					attentionDueStorageMust(t, os.WriteFile(filepath.Join(path, fmt.Sprintf("irrelevant-%05d", i)), nil, 0600))
				}
			}
			before := todoReminderHistoryAcceptanceTree(t, r.state)
			v, coverage := attentionDueStorageObserve(t, r.state, r.due.Add(time.Nanosecond))
			if coverage == "complete" {
				t.Fatal("unsafe/missing/bounded source reported complete", mode)
			}
			attentionDueStorageAssert(t, v, original.MandateID, r.record.Text, *original.DueAt, false)
			nativePersonalDayJourneyNoWrite(t, r.state, before)
		})
	}
	t.Run("actual-root-replacement-between-index-and-projection", func(t *testing.T) {
		r := acceptanceTodoReminderSetup(t)
		original := r.register(t)
		path, err := assistantRoot(r.state)
		attentionDueStorageMust(t, err)
		info, err := os.Lstat(path)
		attentionDueStorageMust(t, err)
		checkpoints, coverage, _, err := listNativeTodoReminderHistory(t.Context(), r.state)
		attentionDueStorageMust(t, err)
		if coverage != "complete" || len(checkpoints) != 1 || checkpoints[0].MandateID != original.MandateID {
			t.Fatal("fixture missing original indexed authority")
		}
		// Displace original root. New root alias must not borrow old metadata.
		held := filepath.Join(r.state, "held-original")
		attentionDueStorageMust(t, os.Rename(path, held))
		foreign := filepath.Join(t.TempDir(), "outside")
		attentionDueStorageMust(t, os.Mkdir(foreign, 0700))
		attentionDueStorageMust(t, os.Symlink(foreign, path))
		before := todoReminderHistoryAcceptanceTree(t, r.state)
		v := AttentionView{}
		// Error/coverage gap or empty projection are both valid refusals;
		// absolutely no stale original due locator can escape the root check.
		_ = attentionNativeTodoReminders(t.Context(), r.state, path, info, r.due.Add(time.Nanosecond), checkpoints, &v)
		attentionDueStorageAssert(t, v, original.MandateID, r.record.Text, *original.DueAt, false)
		nativePersonalDayJourneyNoWrite(t, r.state, before)
		if entries, err := os.ReadDir(foreign); err != nil || len(entries) != 0 {
			t.Fatal("replaced foreign root was modified", err)
		}
	})
}
