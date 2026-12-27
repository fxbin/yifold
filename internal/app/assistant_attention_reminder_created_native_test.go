//go:build darwin || linux

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

type attentionCreatedNativeStorageSample struct {
	state, path string
	before      os.FileInfo
	now         time.Time
	checkpoints []nativeTodoReminderCheckpoint
	items       []personal.Commitment
}

func attentionCreatedNativeStorageMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func attentionCreatedNativeStorageObserve(t *testing.T, state string, now time.Time) attentionCreatedNativeStorageSample {
	t.Helper()
	path, err := assistantRoot(state)
	attentionCreatedNativeStorageMust(t, err)
	before, err := os.Lstat(path)
	attentionCreatedNativeStorageMust(t, err)
	d, err := organizer()
	attentionCreatedNativeStorageMust(t, err)
	brief, err := (Service{}).briefAt(t.Context(), BriefScope{StateDir: state, Sources: []contract.AgentCapability{contract.CapabilityCalendar, contract.CapabilityReminder, contract.CapabilityTodo}}, d, now)
	attentionCreatedNativeStorageMust(t, err)
	checkpoints, coverage, _, err := listNativeTodoReminderHistory(t.Context(), state)
	if err != nil || coverage != "complete" {
		t.Fatal("fixture needs complete actual checkpoint metadata", coverage, err)
	}
	return attentionCreatedNativeStorageSample{state, path, before, now, checkpoints, brief.Items}
}
func (s attentionCreatedNativeStorageSample) read(t *testing.T) (map[string]AttentionReminderLocator, bool) {
	t.Helper()
	locators, gap, err := attentionCreatedNativeReminderLocators(t.Context(), s.state, s.path, s.before, s.now, s.checkpoints, s.items)
	attentionCreatedNativeStorageMust(t, err)
	return locators, gap
}
func attentionCreatedNativeStorageHasReminder(items []personal.Commitment, id string) bool {
	return slices.ContainsFunc(items, func(i personal.Commitment) bool {
		return i.ID == id && i.Category == contract.CapabilityReminder && i.Status == "due" && i.Closed == nil
	})
}

func TestAttentionCreatedNativeReminderStorageExactCreatedNotText(t *testing.T) {
	x := acceptanceTodoReminderAckSetup(t)
	r := x.wait.reminder
	at := *x.created.Result.ReminderCreatedAt
	decoy, err := r.reminder.Add(PersonalEntry{Text: nativeTodoReminderText(r.record.ID), At: &at}, 0)
	attentionCreatedNativeStorageMust(t, err)
	if decoy.ID == x.request.ReminderID {
		t.Fatal("decoy must have different actual identity")
	}
	initial := attentionCreatedNativeStorageObserve(t, r.state, x.now)
	for _, id := range []string{x.request.ReminderID, decoy.ID, x.other.ID} {
		if !attentionCreatedNativeStorageHasReminder(initial.items, id) {
			t.Fatal("actual due fixture reminder not visible", id)
		}
	}
	before := todoReminderHistoryAcceptanceTree(t, r.state)
	want := map[string]AttentionReminderLocator{x.request.ReminderID: {MandateID: x.request.MandateID, ReminderID: x.request.ReminderID}}
	got, gap := initial.read(t)
	if gap || !reflect.DeepEqual(got, want) {
		t.Fatal("exact created pair or generic decoy separation failed", got, gap)
	}
	nativePersonalDayJourneyNoWrite(t, r.state, before)
	// Original todo may legitimately disappear after reminder creation:
	// linkage follows the actual original created reminder, not todo text/access.
	if _, err = r.todo.Close(r.record.ID, true); err != nil {
		t.Fatal(err)
	}
	again := attentionCreatedNativeStorageObserve(t, r.state, x.now)
	before = todoReminderHistoryAcceptanceTree(t, r.state)
	got, gap = again.read(t)
	if gap || !reflect.DeepEqual(got, want) {
		t.Fatal("current reminder link incorrectly depends on retired todo", got, gap)
	}
	nativePersonalDayJourneyNoWrite(t, r.state, before)
	t.Log("actual created reminder, identical-text other ID and unrelated reminder: only original verified exact pair; deleted source todo does not invent/remove link")
}

func TestAttentionCreatedNativeReminderStoragePendingFoundNotCreated(t *testing.T) {
	x := acceptanceTodoWaitSetup(t)
	r := x.reminder
	todoReminderHistoryAcceptanceCrash(t, r.state, x.start, x.now, "after-reminder")
	now := r.due.Add(time.Nanosecond)
	rows, err := r.reminder.All()
	attentionCreatedNativeStorageMust(t, err)
	if len(rows) != 1 || rows[0].ID != r.preview.ReminderID {
		t.Fatal("fixture actual reminder body not created before interruption")
	}
	c, found, err := readNativeTodoReminder(t.Context(), r.state, x.original.MandateID)
	if err != nil || !found || c.State != "pending" {
		t.Fatal("actual pending authorization missing", c.State, found, err)
	}
	sample := attentionCreatedNativeStorageObserve(t, r.state, now)
	if !attentionCreatedNativeStorageHasReminder(sample.items, rows[0].ID) {
		t.Fatal("pending-found actual reminder not displayed by original Brief")
	}
	before := todoReminderHistoryAcceptanceTree(t, r.state)
	got, _ := sample.read(t)
	if len(got) != 0 {
		t.Fatal("pending found reminder falsely linked as created", got)
	}
	nativePersonalDayJourneyNoWrite(t, r.state, before)
	t.Log("actual child exit79 after native reminder while checkpoint pending: found record visible but no locator")
}

func TestAttentionCreatedNativeReminderStorageCurrentRecordAndRootRefusals(t *testing.T) {
	for _, mode := range []string{"changed-record", "closed", "deleted", "corrupt-checkpoint", "wrong-role", "alias-checkpoint", "hardlink-checkpoint", "alias-reminder-lock", "hardlink-reminder", "missing-reminder-lock", "corrupt-reminder", "root-replacement"} {
		t.Run(mode, func(t *testing.T) {
			x := acceptanceTodoReminderAckSetup(t)
			r := x.wait.reminder
			sample := attentionCreatedNativeStorageObserve(t, r.state, x.now)
			if !attentionCreatedNativeStorageHasReminder(sample.items, x.request.ReminderID) || len(sample.checkpoints) != 1 {
				t.Fatal("fixture missing observed created original")
			}
			seed, err := nativeTodoReminderSeed(r.state)
			attentionCreatedNativeStorageMust(t, err)
			reminderPath := filepath.Join(sample.path, seed.name())
			mandatePath := filepath.Join(sample.path, nativeTodoReminderName(x.request.MandateID))
			switch mode {
			case "changed-record", "closed":
				// Change the actual current exact linked record after Brief.
				_, err = r.reminder.update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) {
					for i := range rows {
						if rows[i].ID == x.request.ReminderID {
							if mode == "closed" {
								closed := x.now.UTC()
								rows[i].Closed = &closed
							} else {
								rows[i].Text = "SYNTHETIC_CHANGED_REMINDER"
							}
							return rows, rows[i], nil
						}
					}
					return nil, PersonalRecord{}, ErrStateCorrupt
				})
				attentionCreatedNativeStorageMust(t, err)
			case "deleted":
				_, err = r.reminder.Close(x.request.ReminderID, true)
				attentionCreatedNativeStorageMust(t, err)
			case "corrupt-checkpoint":
				attentionCreatedNativeStorageMust(t, os.WriteFile(mandatePath, []byte("{partial"), 0600))
			case "wrong-role":
				c := sample.checkpoints[0]
				c.RoleDigest = "sha256:" + strings.Repeat("e", 64)
				c.ReviewDigest, err = nativeTodoReminderReviewDigest(c)
				attentionCreatedNativeStorageMust(t, err)
				if !nativeTodoReminderCheckpointValid(c) {
					t.Fatal("fixture must have valid canonical but wrong role")
				}
				raw, err := checkpointBytes(filepath.Base(mandatePath), c)
				attentionCreatedNativeStorageMust(t, err)
				attentionCreatedNativeStorageMust(t, os.WriteFile(mandatePath, raw, 0600))
			case "alias-checkpoint", "alias-reminder-lock":
				p := mandatePath
				if mode == "alias-reminder-lock" {
					p = reminderPath + ".lock"
				}
				held := filepath.Join(t.TempDir(), "held")
				attentionCreatedNativeStorageMust(t, os.Rename(p, held))
				attentionCreatedNativeStorageMust(t, os.Symlink(held, p))
			case "hardlink-checkpoint", "hardlink-reminder":
				p := mandatePath
				if mode == "hardlink-reminder" {
					p = reminderPath
				}
				attentionCreatedNativeStorageMust(t, os.Link(p, filepath.Join(t.TempDir(), "alias")))
			case "missing-reminder-lock":
				attentionCreatedNativeStorageMust(t, os.Remove(reminderPath+".lock"))
			case "corrupt-reminder":
				attentionCreatedNativeStorageMust(t, os.WriteFile(reminderPath, []byte("{invalid"), 0600))
			case "root-replacement":
				attentionCreatedNativeStorageMust(t, os.Rename(sample.path, filepath.Join(r.state, "held-root")))
				foreign := filepath.Join(t.TempDir(), "foreign")
				attentionCreatedNativeStorageMust(t, os.Mkdir(foreign, 0700))
				attentionCreatedNativeStorageMust(t, os.Symlink(foreign, sample.path))
			}
			before := todoReminderHistoryAcceptanceTree(t, r.state)
			got, gap := sample.read(t)
			if len(got) != 0 || !gap {
				t.Fatal("stale/unsafe original locator not withheld with gap", got, gap)
			}
			nativePersonalDayJourneyNoWrite(t, r.state, before)
			if mode == "closed" || mode == "deleted" {
				fresh := attentionCreatedNativeStorageObserve(t, r.state, x.now)
				if attentionCreatedNativeStorageHasReminder(fresh.items, x.request.ReminderID) {
					t.Fatal("closed/deleted original still in actual fresh Brief")
				}
				got, gap = fresh.read(t)
				if len(got) != 0 || gap {
					t.Fatal("absent Agenda row was recreated or marked uncertain", got, gap)
				}
			}
		})
	}
}

func TestAttentionCreatedNativeReminderStorageDuplicateAndForgedObservedRow(t *testing.T) {
	x := acceptanceTodoReminderAckSetup(t)
	r := x.wait.reminder
	sample := attentionCreatedNativeStorageObserve(t, r.state, x.now)
	current := sample.checkpoints[0]
	// An additional canonical created checkpoint claims the same reminder ID
	// using a distinct original todo/mandate. This is an intentionally hostile
	// storage fixture, not a second successful original creation.
	other := current
	other.RecordID = r.other.ID
	other.MandateID = nativeTodoReminderMandateID(r.other.ID)
	var err error
	other.RecordDigest, err = nativeTodoReminderRecordDigest(r.other)
	attentionCreatedNativeStorageMust(t, err)
	other.ReviewDigest, err = nativeTodoReminderReviewDigest(other)
	attentionCreatedNativeStorageMust(t, err)
	if !nativeTodoReminderCheckpointValid(other) || other.MandateID == current.MandateID {
		t.Fatal("invalid duplicate fixture")
	}
	name := nativeTodoReminderName(other.MandateID)
	raw, err := checkpointBytes(name, other)
	attentionCreatedNativeStorageMust(t, err)
	attentionCreatedNativeStorageMust(t, os.WriteFile(filepath.Join(sample.path, name), raw, 0600))
	attentionCreatedNativeStorageMust(t, os.WriteFile(filepath.Join(sample.path, name+".lock"), nil, 0600))
	dup := attentionCreatedNativeStorageObserve(t, r.state, x.now)
	if len(dup.checkpoints) != 2 {
		t.Fatal("fixture duplicate checkpoint not structurally readable")
	}
	before := todoReminderHistoryAcceptanceTree(t, r.state)
	got, gap := dup.read(t)
	if len(got) != 0 || !gap {
		t.Fatal("duplicate original reminder claims were arbitrarily resolved", got, gap)
	}
	nativePersonalDayJourneyNoWrite(t, r.state, before)

	// Original one actual claim, but a forged or duplicate *visible* row ID
	// must not identify a different category or title as its original reminder.
	attentionCreatedNativeStorageMust(t, os.Remove(filepath.Join(sample.path, name)))
	attentionCreatedNativeStorageMust(t, os.Remove(filepath.Join(sample.path, name+".lock")))
	sample = attentionCreatedNativeStorageObserve(t, r.state, x.now)
	before = todoReminderHistoryAcceptanceTree(t, r.state)
	for i, item := range sample.items {
		if item.ID != x.request.ReminderID {
			continue
		}
		forged := sample
		forged.items = slices.Clone(sample.items)
		forged.items[i].Text = "SYNTHETIC_FAKE_TITLE"
		if got, gap = forged.read(t); len(got) != 0 || !gap {
			t.Fatal("forged visible text linked", got, gap)
		}
		differentCategory := item
		differentCategory.Category = contract.CapabilityTodo
		duplicate := sample
		duplicate.items = append(slices.Clone(sample.items), differentCategory)
		if got, gap = duplicate.read(t); len(got) != 0 || !gap {
			t.Fatal("duplicate visible ID across roles/categories linked", got, gap)
		}
		nativePersonalDayJourneyNoWrite(t, r.state, before)
		return
	}
	t.Fatal("original visible reminder missing")
}

func TestAttentionCreatedNativeReminderStorageActualAgendaOrderCap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, state := t.Context(), t.TempDir()
		s := Service{}
		now := time.Now().UTC()
		for i := 0; i < attentionCreatedReminderLocatorLimit+1; i++ {
			due := now.Add(-time.Duration(i+1) * time.Minute)
			record := nativeTodoReminderTestAdd(t, s, state, fmt.Sprintf("SYNTHETIC_CREATED_LOCATOR_%02d", i), &due)
			p := nativeTodoReminderTestPreview(t, s, state, record.ID, time.Now)
			a, err := s.ConfirmNativeTodoReminder(ctx, state, nativeTodoReminderTestConfirm(p))
			if err != nil || a.State != "armed" || a.RecordID != record.ID {
				t.Fatal(a, err)
			}
			created, err := s.CheckNativeTodoReminder(ctx, state, NativeTodoReminderCheckRequest{MandateID: a.MandateID, Revision: a.Revision, AllowLocalReminder: true})
			if err != nil || created.State != "created" || created.ReminderID != p.ReminderID {
				t.Fatal(created, err)
			}
		}
		sample := attentionCreatedNativeStorageObserve(t, state, now.Add(time.Second))
		var agendaOrder []string
		for _, item := range sample.items {
			if item.Category == contract.CapabilityReminder && item.Status == "due" {
				agendaOrder = append(agendaOrder, item.ID)
			}
		}
		if len(agendaOrder) != attentionCreatedReminderLocatorLimit+1 {
			t.Fatal("actual visible created reminders missing", len(agendaOrder))
		}
		before := todoReminderHistoryAcceptanceTree(t, state)
		got, gap := sample.read(t)
		if !gap || len(got) != attentionCreatedReminderLocatorLimit {
			t.Fatal("actual Agenda order cap not enforced", len(got), gap)
		}
		for i, id := range agendaOrder {
			pair, ok := got[id]
			if (i < attentionCreatedReminderLocatorLimit) != ok || ok && pair.ReminderID != id {
				t.Fatal("cap missing earlier actual Agenda row or invented later row", i, ok)
			}
		}
		nativePersonalDayJourneyNoWrite(t, state, before)
	})
}
