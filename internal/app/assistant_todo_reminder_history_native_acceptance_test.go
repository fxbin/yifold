package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Capture every file and directory in the actual isolated state, without
// following links. Discovery and cold read must not add or alter any bytes.
func todoReminderHistoryAcceptanceTree(t *testing.T, state string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(state, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(state, path)
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			target, e := os.Readlink(path)
			if e != nil {
				return e
			}
			out[rel] = "link:" + target
			return nil
		}
		if d.IsDir() {
			out[rel] = "dir"
			return nil
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		digest := sha256.Sum256(b)
		out[rel] = hex.EncodeToString(digest[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func todoReminderHistoryAcceptanceRegister(t *testing.T, r acceptanceTodoReminder, id string) NativeTodoReminderView {
	t.Helper()
	s := Service{}
	list, e := s.ListNativePersonalTodos(t.Context(), r.state)
	if e != nil {
		t.Fatal(e)
	}
	q := NativeTodoReminderRequest{BaseDigest: list.BaseDigest, RecordID: id, DurationHours: 48}
	clock := func() time.Time { return r.start }
	p, e := s.previewNativeTodoReminder(t.Context(), r.state, q, clock)
	if e != nil || p.Status != "reviewable" {
		t.Fatal(p, e)
	}
	v, e := s.confirmNativeTodoReminder(t.Context(), r.state, NativeTodoReminderConfirmRequest{NativeTodoReminderRequest: q, MandateID: p.MandateID, ReminderID: p.ReminderID, RecordDigest: p.RecordDigest, ReviewDigest: p.ReviewDigest, CreatedAt: *p.CreatedAt, DueAt: *p.DueAt, Until: *p.Until, ValidUntil: *p.ValidUntil, AllowLocalReminder: true}, clock)
	if e != nil || v.State != "armed" || v.Revision != 1 {
		t.Fatal(v, e)
	}
	return v
}
func todoReminderHistoryAcceptancePreview(t *testing.T, state string, v NativeTodoReminderView, now time.Time) NativeTodoReminderWaitStartRequest {
	t.Helper()
	q := NativeTodoReminderWaitRequest{MandateID: v.MandateID, Revision: v.Revision, DurationMinutes: 1}
	p, e := (Service{}).previewNativeTodoReminderWait(t.Context(), state, q, func() time.Time { return now })
	if e != nil || p.Status != "reviewable" {
		t.Fatal(p, e)
	}
	return NativeTodoReminderWaitStartRequest{NativeTodoReminderWaitRequest: q, WaitID: p.WaitID, ReviewDigest: p.ReviewDigest, CreatedAt: *p.CreatedAt, Until: *p.Until, ValidUntil: *p.ValidUntil, AllowLocalReminder: true}
}
func todoReminderHistoryAcceptanceStop(t *testing.T, state string, v NativeTodoReminderView, now time.Time) NativeTodoReminderWaitView {
	t.Helper()
	q := todoReminderHistoryAcceptancePreview(t, state, v, now)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	got, e := (Service{}).startNativeTodoReminderWait(ctx, state, q, func() time.Time { return now }, func(context.Context, time.Duration) error { cancel(); return context.Canceled })
	if e != nil || got.Status != "ended" || got.Reason != "stopped" || got.CheckAttempted == nil || *got.CheckAttempted {
		t.Fatal(got, e)
	}
	return got
}
func todoReminderHistoryAcceptanceCrash(t *testing.T, state string, q NativeTodoReminderWaitStartRequest, now time.Time, mode string) {
	t.Helper()
	b, e := json.Marshal(q)
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNativeTodoReminderWaitAcceptanceChild$")
	cmd.Env = append(os.Environ(), "YIFOLD_TODO_WAIT_ACCEPTANCE_CHILD="+mode, "YIFOLD_TODO_WAIT_ACCEPTANCE_STATE="+state, "YIFOLD_TODO_WAIT_ACCEPTANCE_REQUEST="+string(b), "YIFOLD_TODO_WAIT_ACCEPTANCE_NOW="+now.Format(time.RFC3339Nano))
	log, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 79 {
		t.Fatalf("real child not interrupted at %s: %v %s", mode, e, log)
	}
}

type todoReminderHistoryAcceptanceWire struct {
	MandateID string           `json:"mandate_id"`
	Coverage  string           `json:"coverage"`
	Items     []map[string]any `json:"items"`
	Gaps      []string         `json:"gaps"`
}

func todoReminderHistoryAcceptanceDecode(t *testing.T, v any, e error) todoReminderHistoryAcceptanceWire {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	for _, marker := range []string{"SYNTHETIC_SELECTED_TODO", "SYNTHETIC_UNSELECTED_TODO", "review_digest", "root_digest", "checkpoint_digest", "check_attempted", "reminder_observation", "result", "reason", "running", "stopping"} {
		if strings.Contains(string(b), marker) {
			t.Fatalf("index exposed private or live/settlement field %q", marker)
		}
	}
	var out todoReminderHistoryAcceptanceWire
	var keys map[string]json.RawMessage
	if e = json.Unmarshal(b, &out); e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, &keys); e != nil {
		t.Fatal(e)
	}
	n := 3
	if out.MandateID != "" {
		n++
	}
	if len(keys) != n || keys["items"] == nil || keys["gaps"] == nil || out.Items == nil || out.Gaps == nil {
		t.Fatalf("unexpected index envelope: %s", b)
	}
	return out
}
func todoReminderHistoryAcceptanceFind(t *testing.T, wire todoReminderHistoryAcceptanceWire, idKey, id string, want map[string]any) {
	t.Helper()
	for _, row := range wire.Items {
		if row[idKey] == id {
			if !reflect.DeepEqual(row, want) {
				t.Fatalf("wrong historical evidence for %s: %v != %v", id, row, want)
			}
			return
		}
	}
	t.Fatalf("original identity %q missing from %v", id, wire.Items)
}
func todoReminderHistoryAcceptanceTime(v *time.Time) string { return v.UTC().Format(time.RFC3339Nano) }
func todoReminderHistoryAcceptanceAuthority(v NativeTodoReminderView) map[string]any {
	return map[string]any{"mandate_id": v.MandateID, "record_id": v.RecordID, "reminder_id": v.ReminderID, "created_at": todoReminderHistoryAcceptanceTime(v.CreatedAt), "due_at": todoReminderHistoryAcceptanceTime(v.DueAt), "until": todoReminderHistoryAcceptanceTime(v.Until), "status": "recorded"}
}
func todoReminderHistoryAcceptanceWait(id string, rev uint64, start, until time.Time) map[string]any {
	return map[string]any{"wait_id": id, "revision": float64(rev), "started_at": start.UTC().Format(time.RFC3339Nano), "until": until.UTC().Format(time.RFC3339Nano), "status": "claimed"}
}

func TestNativeTodoReminderHistoryAcceptanceRestartDiscovery(t *testing.T) {
	r := acceptanceTodoReminderSetup(t)
	a := r.register(t)
	b := todoReminderHistoryAcceptanceRegister(t, r, r.other.ID)
	firstAt := r.due.Add(-time.Second)
	old := todoReminderHistoryAcceptanceStop(t, r.state, a, firstAt)
	separate := todoReminderHistoryAcceptanceStop(t, r.state, b, firstAt.Add(time.Millisecond))
	s := Service{}
	now := firstAt.Add(2 * time.Millisecond)
	for _, action := range []string{"pause", "resume"} {
		v, e := s.controlNativeTodoReminder(t.Context(), r.state, NativeTodoReminderControlRequest{MandateID: a.MandateID, Revision: a.Revision, Action: action}, func() time.Time { return now })
		if e != nil || v.Status != "checked" || v.Revision != a.Revision+1 {
			t.Fatal(v, e)
		}
		a = v
		now = now.Add(time.Millisecond)
	}
	interruptedAt := r.due.Add(-250 * time.Millisecond)
	q := todoReminderHistoryAcceptancePreview(t, r.state, a, interruptedAt)
	todoReminderHistoryAcceptanceCrash(t, r.state, q, interruptedAt, "after-reminder")
	// Simulate a new host with no old live owner. Original persisted indexes
	// discover both mandates and old revisions, not the existence of a process.
	before := todoReminderHistoryAcceptanceTree(t, r.state)
	coldService := Service{}
	auth, e := coldService.ListNativeTodoReminderHistory(t.Context(), r.state)
	aw := todoReminderHistoryAcceptanceDecode(t, auth, e)
	if aw.Coverage != "complete" || len(aw.Items) != 2 || len(aw.Gaps) != 0 {
		t.Fatal(aw)
	}
	todoReminderHistoryAcceptanceFind(t, aw, "mandate_id", a.MandateID, todoReminderHistoryAcceptanceAuthority(a))
	todoReminderHistoryAcceptanceFind(t, aw, "mandate_id", b.MandateID, todoReminderHistoryAcceptanceAuthority(b))
	ah, e := coldService.ListNativeTodoReminderWaitHistory(t.Context(), r.state, a.MandateID)
	ax := todoReminderHistoryAcceptanceDecode(t, ah, e)
	if ax.MandateID != a.MandateID || ax.Coverage != "complete" || len(ax.Items) != 2 || len(ax.Gaps) != 0 || ax.Items[0]["wait_id"] != q.WaitID {
		t.Fatal(ax)
	}
	todoReminderHistoryAcceptanceFind(t, ax, "wait_id", q.WaitID, todoReminderHistoryAcceptanceWait(q.WaitID, a.Revision, interruptedAt, q.Until))
	todoReminderHistoryAcceptanceFind(t, ax, "wait_id", old.WaitID, todoReminderHistoryAcceptanceWait(old.WaitID, old.Revision, *old.StartedAt, *old.Until))
	bh, e := coldService.ListNativeTodoReminderWaitHistory(t.Context(), r.state, b.MandateID)
	bx := todoReminderHistoryAcceptanceDecode(t, bh, e)
	if bx.MandateID != b.MandateID || bx.Coverage != "complete" || len(bx.Items) != 1 || len(bx.Gaps) != 0 {
		t.Fatal(bx)
	}
	todoReminderHistoryAcceptanceFind(t, bx, "wait_id", separate.WaitID, todoReminderHistoryAcceptanceWait(separate.WaitID, separate.Revision, *separate.StartedAt, *separate.Until))
	// A list row conveys neither pending nor ended. Only an independent exact
	// cold read establishes the existing reminder observation/settlement.
	pending, e := coldService.ReadNativeTodoReminderStatus(t.Context(), r.state, a.MandateID)
	if e != nil || pending.State != "pending" || pending.Status != "unconfirmed" || pending.ReminderObservation != "found" {
		t.Fatal(pending, e)
	}
	ended, e := coldService.ReadNativeTodoReminderWaitStatus(t.Context(), r.state, old.WaitID)
	if e != nil || !reflect.DeepEqual(ended, old) {
		t.Fatal(ended, e)
	}
	unknown, e := coldService.ReadNativeTodoReminderWaitStatus(t.Context(), r.state, q.WaitID)
	if e != nil || unknown.Status != "unconfirmed" || unknown.MandateID != a.MandateID || unknown.Revision != a.Revision || unknown.Result != nil || unknown.CheckAttempted != nil {
		t.Fatal(unknown, e)
	}
	rows, e := r.reminder.All()
	if e != nil || len(rows) != 1 || rows[0].ID != a.ReminderID || rows[0].Text != "请核对逾期待办 "+a.RecordID {
		t.Fatal(rows, e)
	}
	if after := todoReminderHistoryAcceptanceTree(t, r.state); !reflect.DeepEqual(before, after) {
		t.Fatal("index/cold reads mutated isolated state", before, after)
	}

	// Namespace lookalikes, malformed/orphaned records, and unbound wait
	// candidates cannot be projected into a chosen mandate. Keep valid rows.
	root, e := assistantRoot(r.state)
	if e != nil {
		t.Fatal(e)
	}
	badID := "mandate_987654321_" + strings.Repeat("z", 22)
	orphanID := "mandate_987654322_" + strings.Repeat("y", 22)
	legacyID := "mandate_987654323_" + strings.Repeat("x", 22)
	brokenWait := "wait_987654324_" + strings.Repeat("w", 22)
	if e = os.WriteFile(filepath.Join(root, nativeTodoReminderName(badID)), []byte("SYNTHETIC_WRONG_RECORD"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, nativeTodoReminderName(orphanID)+".lock"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, legacyID+".json"), []byte("SYNTHETIC_LEGACY"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(root, nativeTodoReminderWaitDirectory(brokenWait)), 0700); e != nil {
		t.Fatal(e)
	}
	before = todoReminderHistoryAcceptanceTree(t, r.state)
	auth, e = coldService.ListNativeTodoReminderHistory(t.Context(), r.state)
	aw = todoReminderHistoryAcceptanceDecode(t, auth, e)
	if aw.Coverage != "partial" || len(aw.Items) != 2 || len(aw.Gaps) == 0 {
		t.Fatal(aw)
	}
	ah, e = coldService.ListNativeTodoReminderWaitHistory(t.Context(), r.state, a.MandateID)
	ax = todoReminderHistoryAcceptanceDecode(t, ah, e)
	if ax.Coverage != "partial" || len(ax.Items) != 2 || len(ax.Gaps) == 0 {
		t.Fatal(ax)
	}
	bh, e = coldService.ListNativeTodoReminderWaitHistory(t.Context(), r.state, b.MandateID)
	bx = todoReminderHistoryAcceptanceDecode(t, bh, e)
	if bx.Coverage != "partial" || len(bx.Items) != 1 || len(bx.Gaps) == 0 {
		t.Fatal(bx)
	}
	if after := todoReminderHistoryAcceptanceTree(t, r.state); !reflect.DeepEqual(before, after) {
		t.Fatal("partial discovery repaired or changed evidence")
	}
}
