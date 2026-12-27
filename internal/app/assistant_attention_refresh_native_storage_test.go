package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// The post-confirmation Attention projection is an observation, not a check
// or recovery command. A legacy mandate is genuinely due, with an overdue
// item it could remind about, and a separate native authorization was
// interrupted at a physical persistence boundary. Refresh must not consume
// either authority, even though a different local write really succeeded.
func TestNativeAttentionRefreshStorageDoesNotAdvance(t *testing.T) {
	for _, mode := range []string{"before-reminder", "after-reminder"} {
		t.Run(mode, func(t *testing.T) {
			r := acceptanceTodoReminderSetup(t)
			a := r.register(t)
			when := r.due.Add(time.Nanosecond)
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNativeTodoReminderAcceptanceChild$")
			cmd.Env = append(os.Environ(), "YIFOLD_TODO_REMINDER_ACCEPTANCE_CHILD="+mode,
				"YIFOLD_TODO_REMINDER_ACCEPTANCE_STATE="+r.state,
				"YIFOLD_TODO_REMINDER_ACCEPTANCE_ID="+a.MandateID,
				"YIFOLD_TODO_REMINDER_ACCEPTANCE_TIME="+when.Format(time.RFC3339Nano))
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 79 {
				t.Fatalf("real interruption at %s was not reached: %v %s", mode, err, out)
			}
			builds := 0
			s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				builds++
				return nil, errors.New("unexpected provider construction")
			}}
			ctx := t.Context()
			oldDue := time.Now().UTC().Add(-time.Hour)
			old, err := r.todo.Add(PersonalEntry{Text: "SYNTHETIC_OVERDUE_LEGACY_CONTROL", At: &oldDue}, 0)
			if err != nil {
				t.Fatal(err)
			}
			legacy, err := s.CreateMandate(ctx, r.state, "", AssistantMandateSpec{
				Title: "SYNTHETIC_DUE_LEGACY_CONTROL", Sources: []contract.AgentCapability{contract.CapabilityTodo},
				RemindTodo: old.ID, Every: time.Minute, Until: time.Now().Add(time.Hour), Checks: 2,
			})
			if err != nil || legacy.Phase != "due" || legacy.Revision != 1 || len(legacy.History) != 0 {
				t.Fatal("legacy control genuinely due", legacy, err)
			}
			pending, found, err := readNativeTodoReminder(ctx, r.state, a.MandateID)
			if err != nil || !found || pending.State != "pending" || pending.Revision != 2 || pending.ReminderID != a.ReminderID {
				t.Fatal("original pending checkpoint", pending, found, err)
			}
			reminders, err := r.reminder.All()
			wantCount, observation := 0, "not_found"
			if mode == "after-reminder" {
				wantCount, observation = 1, "found"
			}
			if err != nil || len(reminders) != wantCount || (wantCount == 1 && reminders[0].ID != a.ReminderID) {
				t.Fatal("actual pre-refresh reminder result", reminders, err)
			}
			// Invalid neighboring checkpoint is an honest coverage gap, not
			// a guessed mandate or a trigger to recreate anything.
			root, err := assistantRoot(r.state)
			if err != nil {
				t.Fatal(err)
			}
			badID := "mandate_999_" + strings.Repeat("z", 22)
			if err = os.WriteFile(filepath.Join(root, nativeTodoReminderName(badID)), []byte("SYNTHETIC_UNVERIFIABLE"), 0600); err != nil {
				t.Fatal(err)
			}
			base := todoReminderHistoryAcceptanceTree(t, r.state)
			initial, err := s.Attention(ctx, r.state)
			if err != nil {
				t.Fatal(err)
			}
			nativePersonalDayJourneyNoWrite(t, r.state, base)
			// This is the actual native add preview+confirm, not a forged
			// frontend receipt. The original unresolved authorities use
			// different IDs and must not be touched by the projection.
			added := nativePersonalDayJourneyTodo(t, s, r.state, "SYNTHETIC_APPLIED_LOCAL_ITEM", oldDue)
			after := todoReminderHistoryAcceptanceTree(t, r.state)
			_, f, err := r.todo.locate()
			if err != nil {
				t.Fatal(err)
			}
			nativePersonalDayJourneyOnlyChanged(t, base, after, "assistant-v1/"+f.name())
			for _, row := range initial.Agenda {
				if row.ID == added.RecordID {
					t.Fatal("new ID already visible before local write")
				}
			}
			for i := 0; i < 2; i++ {
				view, err := s.Attention(ctx, r.state)
				if err != nil {
					t.Fatal(err)
				}
				count, unknown, due, gap := 0, 0, 0, 0
				for _, row := range view.Agenda {
					if row.ID == added.RecordID {
						count++
						if row.Title != "SYNTHETIC_APPLIED_LOCAL_ITEM" {
							t.Fatal("wrong new item", row)
						}
					}
				}
				for _, row := range view.Issues {
					switch row.ID {
					case "native-todo-reminder-" + a.MandateID:
						unknown++
						if row.Status != "check_host" || row.ReviewRevision != 0 {
							t.Fatal("pending identity misclassified", row)
						}
					case legacy.ID:
						due++
						if row.Status != "review" || row.ReviewRevision != 0 || !strings.Contains(row.Detail, "已到检查时间") {
							t.Fatal("legacy due authority changed", row)
						}
					case "native-todo-reminder-" + badID:
						t.Fatal("unverified authority identity emitted", row)
					}
				}
				for _, text := range view.Gaps {
					if text == "本机提醒授权暂无法完整核对" {
						gap++
					}
					if strings.Contains(text, badID) || strings.Contains(text, "SYNTHETIC_UNVERIFIABLE") {
						t.Fatal("unverified neighboring data leaked", text)
					}
				}
				if count != 1 || unknown != 1 || due != 1 || gap != 1 {
					t.Fatalf("refresh=%d new/pending/due/gap=%d/%d/%d/%d", i, count, unknown, due, gap)
				}
				nativePersonalDayJourneyNoWrite(t, r.state, after)
			}
			latest, err := s.RunMandate(ctx, MandateCommand{StateDir: r.state, ID: legacy.ID, Action: "status"})
			if err != nil || latest.Phase != "due" || latest.Checked || latest.Change != nil || !reflect.DeepEqual(latest.Mandate, legacy.Mandate) {
				t.Fatal("due control consumed or rewritten", latest, err)
			}
			cp, found, err := readNativeTodoReminder(ctx, r.state, a.MandateID)
			if err != nil || !found || !reflect.DeepEqual(pending, cp) {
				t.Fatal("original pending authorization was rewritten", cp, found, err)
			}
			cold, err := s.readNativeTodoReminderStatus(ctx, r.state, a.MandateID, func() time.Time { return when.Add(time.Second) })
			if err != nil || cold.State != "pending" || cold.Status != "unconfirmed" || cold.ReminderObservation != observation || cold.ReminderID != a.ReminderID {
				t.Fatal("original pending cold result changed", cold, err)
			}
			latestReminders, err := r.reminder.All()
			if err != nil || !reflect.DeepEqual(reminders, latestReminders) || builds != 0 {
				t.Fatal("refresh mutated reminders or assembled a model", latestReminders, builds, err)
			}
			nativePersonalDayJourneyNoWrite(t, r.state, after)
		})
	}
}
