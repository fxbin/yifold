package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

// Use the actual foreground waiter to create the reminder and its original
// immutable 29/30/31 evidence. No real state, external model, or clock change.
type acceptanceTodoReminderAck struct {
	wait    acceptanceTodoWait
	created NativeTodoReminderWaitView
	other   PersonalRecord
	now     time.Time
	request NativeTodoReminderAckRequest
}

func acceptanceTodoReminderAckSetup(t *testing.T) acceptanceTodoReminderAck {
	t.Helper()
	x := acceptanceTodoWaitSetup(t)
	r := x.reminder
	now := x.now
	s := Service{}
	created, e := s.startNativeTodoReminderWait(t.Context(), r.state, x.start, func() time.Time { return now }, func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil })
	if e != nil || created.Status != "ended" || created.Reason != "created" || created.Result == nil || created.Result.State != "created" || created.Result.ReminderID != r.preview.ReminderID {
		t.Fatal(created, e)
	}
	at := r.start
	other, e := r.reminder.Add(PersonalEntry{Text: "SYNTHETIC_OTHER_REMINDER", At: &at}, 0)
	if e != nil {
		t.Fatal(e)
	}
	now = now.Add(time.Second)
	return acceptanceTodoReminderAck{wait: x, created: created, other: other, now: now, request: NativeTodoReminderAckRequest{MandateID: x.original.MandateID, ReminderID: r.preview.ReminderID}}
}
func (x acceptanceTodoReminderAck) prepare(t *testing.T, now time.Time) NativeTodoReminderAckConfirmRequest {
	t.Helper()
	s := Service{}
	state := x.wait.reminder.state
	v, e := s.ReadNativeTodoReminderAckStatus(t.Context(), state, x.request)
	if e != nil || v.Status != "open" || v.TodoID != x.wait.reminder.record.ID || v.ReminderID != x.request.ReminderID || v.CreatedAt == nil || v.ClosedAt != nil || v.BaseDigest == "" {
		t.Fatal(v, e)
	}
	q := NativeTodoReminderAckPreviewRequest{NativeTodoReminderAckRequest: x.request, BaseDigest: v.BaseDigest}
	p, e := s.previewNativeTodoReminderAck(t.Context(), state, q, func() time.Time { return now })
	if e != nil || p.Status != "reviewable" || p.ReviewedAt == nil || p.ValidUntil == nil || p.ReviewDigest == "" || p.View.Status != "open" || !p.ReviewedAt.Equal(now) || !p.ValidUntil.Equal(now.Add(5*time.Minute)) {
		t.Fatal(p, e)
	}
	raw, e := json.Marshal(p)
	if e != nil || strings.Contains(string(raw), x.other.Text) || strings.Contains(string(raw), x.other.ID) {
		t.Fatal("other reminder exposed in narrow preview", p, e)
	}
	return NativeTodoReminderAckConfirmRequest{NativeTodoReminderAckPreviewRequest: q, ReviewedAt: *p.ReviewedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, AllowLocalAcknowledge: true}
}
func (x acceptanceTodoReminderAck) exactClosed(t *testing.T, at time.Time, prior []PersonalRecord) {
	t.Helper()
	r := x.wait.reminder
	rows, e := r.reminder.All()
	if e != nil || len(rows) != len(prior) {
		t.Fatal(rows, e)
	}
	for i, before := range prior {
		want := before
		if before.ID == x.request.ReminderID {
			v := at.UTC()
			want.Closed = &v
		}
		if !reflect.DeepEqual(want, rows[i]) {
			t.Fatalf("record other than exact ClosedAt changed: %#v vs %#v", want, rows[i])
		}
	}
}
func (x acceptanceTodoReminderAck) onlyReminderPartitionChanged(t *testing.T, before map[string]string) {
	t.Helper()
	r := x.wait.reminder
	path, seed, e := r.reminder.locate()
	if e != nil {
		t.Fatal(e)
	}
	rel, e := filepath.Rel(r.state, filepath.Join(path, seed.name()))
	if e != nil {
		t.Fatal(e)
	}
	after := todoReminderHistoryAcceptanceTree(t, r.state)
	if before[rel] == "" || after[rel] == "" || before[rel] == after[rel] {
		t.Fatal("exact reminder file was not changed", rel)
	}
	delete(before, rel)
	delete(after, rel)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("ack changed original mandate/wait/todo or any other file", before, after)
	}
}
func (x acceptanceTodoReminderAck) briefHas(t *testing.T, at time.Time, wantOriginal bool) {
	t.Helper()
	r := x.wait.reminder
	d, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	b, e := (Service{}).briefAt(t.Context(), BriefScope{StateDir: r.state, Sources: []contract.AgentCapability{contract.CapabilityReminder, contract.CapabilityTodo}}, d, at)
	if e != nil {
		t.Fatal(e)
	}
	seen := map[string]string{}
	for _, row := range b.Items {
		seen[row.ID] = row.Status
	}
	if (seen[x.request.ReminderID] != "") != wantOriginal || seen[r.record.ID] != "overdue" || seen[x.other.ID] != "due" {
		t.Fatal("Today projection hid original todo/other reminder or misrepresented original reminder", seen)
	}
}

func TestNativeTodoReminderAckAcceptanceExactUserClosure(t *testing.T) {
	x := acceptanceTodoReminderAckSetup(t)
	r := x.wait.reminder
	// Acknowledging an existing reminder is a separate explicit user action;
	// the earlier limited reminder authorization may already have expired.
	now := r.preview.Until.Add(time.Second)
	x.briefHas(t, now, true)
	prior, e := r.reminder.All()
	if e != nil || len(prior) != 2 {
		t.Fatal(prior, e)
	}
	before := todoReminderHistoryAcceptanceTree(t, r.state)
	q := x.prepare(t, now)
	if after := todoReminderHistoryAcceptanceTree(t, r.state); !reflect.DeepEqual(before, after) {
		t.Fatal("read/preview wrote state")
	}
	s := Service{}
	at := now.Add(time.Second)
	v, e := s.confirmNativeTodoReminderAck(t.Context(), r.state, q, func() time.Time { return at })
	if e != nil || v.Status != "applied" || v.MandateID != q.MandateID || v.ReminderID != q.ReminderID || v.NewDigest == "" || v.NewDigest == q.BaseDigest || v.ReviewDigest != q.ReviewDigest || v.ClosedAt == nil || !v.ClosedAt.Equal(at) {
		t.Fatal(v, e)
	}
	x.exactClosed(t, at, prior)
	x.onlyReminderPartitionChanged(t, before)
	x.briefHas(t, at, false)
	cold, e := (Service{}).ReadNativeTodoReminderAckStatus(t.Context(), r.state, x.request)
	if e != nil || cold.Status != "closed" || cold.ClosedAt == nil || !cold.ClosedAt.Equal(at) || cold.BaseDigest != v.NewDigest {
		t.Fatal(cold, e)
	}
	original, e := (Service{}).ReadNativeTodoReminderStatus(t.Context(), r.state, x.request.MandateID)
	if e != nil || original.State != "created" || original.Revision != x.created.Result.Revision || original.ReminderID != x.request.ReminderID || original.ReminderObservation != "found" {
		t.Fatal(original, e)
	}
	wait, e := (Service{}).ReadNativeTodoReminderWaitStatus(t.Context(), r.state, x.created.WaitID)
	if e != nil || !reflect.DeepEqual(wait, x.created) {
		t.Fatal(wait, e)
	}
	// A new service can see the existing closed record but cannot repeat the
	// old review or change the original historical creation receipt.
	snapshot := todoReminderHistoryAcceptanceTree(t, r.state)
	if again, e := (Service{}).confirmNativeTodoReminderAck(t.Context(), r.state, q, func() time.Time { return at.Add(time.Second) }); e == nil && again.Status == "applied" {
		t.Fatal("replayed confirmation applied", again)
	}
	p, e := (Service{}).previewNativeTodoReminderAck(t.Context(), r.state, NativeTodoReminderAckPreviewRequest{NativeTodoReminderAckRequest: x.request, BaseDigest: cold.BaseDigest}, func() time.Time { return at.Add(time.Second) })
	if e != nil || p.Status != "existing" || p.View.Status != "closed" || p.ReviewDigest != "" || p.ReviewedAt != nil || p.ValidUntil != nil {
		t.Fatal(p, e)
	}
	if after := todoReminderHistoryAcceptanceTree(t, r.state); !reflect.DeepEqual(snapshot, after) {
		t.Fatal("closed replay/read rewrote state")
	}
}

func TestNativeTodoReminderAckAcceptanceConcurrentNative(t *testing.T) {
	x := acceptanceTodoReminderAckSetup(t)
	r := x.wait.reminder
	q := x.prepare(t, x.now)
	rows, e := r.reminder.All()
	if e != nil {
		t.Fatal(e)
	}
	at := x.now.Add(time.Second)
	ready := make(chan struct{})
	type outcome struct {
		v NativeTodoReminderAckReceipt
		e error
	}
	out := make(chan outcome, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-ready
			v, e := (Service{}).confirmNativeTodoReminderAck(t.Context(), r.state, q, func() time.Time { return at })
			out <- outcome{v, e}
		}()
	}
	close(ready)
	applied := 0
	for i := 0; i < 2; i++ {
		o := <-out
		if o.e == nil && o.v.Status == "applied" {
			applied++
		}
	}
	if applied != 1 {
		t.Fatalf("native concurrent closed count %d", applied)
	}
	x.exactClosed(t, at, rows)
}

// A child owns the exact local confirmation. It deliberately publishes no
// response to the parent after the atomic close; the parent must cold-read
// original IDs rather than infer from transport failure or repeat the proof.
func TestNativeTodoReminderAckAcceptanceChild(t *testing.T) {
	mode := os.Getenv("YIFOLD_ACK_ACCEPTANCE_CHILD")
	if mode == "" {
		return
	}
	state := os.Getenv("YIFOLD_ACK_ACCEPTANCE_STATE")
	var q NativeTodoReminderAckConfirmRequest
	if e := json.Unmarshal([]byte(os.Getenv("YIFOLD_ACK_ACCEPTANCE_REQUEST")), &q); e != nil || state == "" {
		t.Fatal("isolated child fixture invalid", e)
	}
	at, e := time.Parse(time.RFC3339Nano, os.Getenv("YIFOLD_ACK_ACCEPTANCE_AT"))
	if e != nil {
		t.Fatal(e)
	}
	clock := func() time.Time {
		if mode == "before-publication" {
			os.Exit(79)
		}
		return at
	}
	v, e := (Service{}).confirmNativeTodoReminderAck(t.Context(), state, q, clock)
	if e != nil || v.Status != "applied" || v.ClosedAt == nil || !v.ClosedAt.Equal(at) {
		t.Fatal("child transaction failed", v, e)
	}
	// No serialized success result leaves the subprocess. This models a real
	// process loss after durable local close and before caller acknowledgement.
	if mode == "after-publication" {
		os.Exit(79)
	}
	t.Fatal("invalid crash boundary")
}
func TestNativeTodoReminderAckAcceptanceInterrupted(t *testing.T) {
	for _, mode := range []string{"before-publication", "after-publication"} {
		t.Run(mode, func(t *testing.T) {
			x := acceptanceTodoReminderAckSetup(t)
			r := x.wait.reminder
			q := x.prepare(t, x.now)
			at := x.now.Add(time.Second)
			prior, e := r.reminder.All()
			if e != nil {
				t.Fatal(e)
			}
			before := todoReminderHistoryAcceptanceTree(t, r.state)
			raw, e := json.Marshal(q)
			if e != nil {
				t.Fatal(e)
			}
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNativeTodoReminderAckAcceptanceChild$")
			cmd.Env = append(os.Environ(), "YIFOLD_ACK_ACCEPTANCE_CHILD="+mode, "YIFOLD_ACK_ACCEPTANCE_STATE="+r.state, "YIFOLD_ACK_ACCEPTANCE_REQUEST="+string(raw), "YIFOLD_ACK_ACCEPTANCE_AT="+at.Format(time.RFC3339Nano))
			log, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 79 {
				t.Fatalf("child did not exit with no reply: %v %s", e, log)
			}
			cold, e := (Service{}).ReadNativeTodoReminderAckStatus(t.Context(), r.state, x.request)
			if e != nil {
				t.Fatal(e)
			}
			if mode == "before-publication" {
				if cold.Status != "open" || cold.ClosedAt != nil || !reflect.DeepEqual(before, todoReminderHistoryAcceptanceTree(t, r.state)) {
					t.Fatal("before-publication interruption changed state", cold)
				}
				x.briefHas(t, at, true)
				return
			}
			if cold.Status != "closed" || cold.ClosedAt == nil || !cold.ClosedAt.Equal(at) {
				t.Fatal("post-publication caller cannot verify exact closure", cold)
			}
			x.exactClosed(t, at, prior)
			x.onlyReminderPartitionChanged(t, before)
			x.briefHas(t, at, false)
			settled := todoReminderHistoryAcceptanceTree(t, r.state)
			if got, e := (Service{}).confirmNativeTodoReminderAck(t.Context(), r.state, q, func() time.Time { return at.Add(time.Second) }); e == nil && got.Status == "applied" {
				t.Fatal("lost reply allowed repeat closure", got)
			}
			if after := todoReminderHistoryAcceptanceTree(t, r.state); !reflect.DeepEqual(settled, after) {
				t.Fatal("lost response replay changed original state")
			}
		})
	}
}

func TestNativeTodoReminderAckAcceptancePendingAndCrossIdentity(t *testing.T) {
	x := acceptanceTodoWaitSetup(t)
	r := x.reminder
	todoReminderHistoryAcceptanceCrash(t, r.state, x.start, x.now, "after-reminder")
	q := NativeTodoReminderAckRequest{MandateID: x.original.MandateID, ReminderID: r.preview.ReminderID}
	before := todoReminderHistoryAcceptanceTree(t, r.state)
	// A physical record can be found while the original mandate still has
	// an unconfirmed pending write. This is not a settled created grant.
	original, e := (Service{}).ReadNativeTodoReminderStatus(t.Context(), r.state, q.MandateID)
	if e != nil || original.State != "pending" || original.ReminderObservation != "found" {
		t.Fatal(original, e)
	}
	v, e := (Service{}).ReadNativeTodoReminderAckStatus(t.Context(), r.state, q)
	if e != nil || v.Status == "open" || v.Status == "closed" || v.BaseDigest != "" || v.ClosedAt != nil {
		t.Fatal("pending was treated as acknowledgeable", v, e)
	}
	_, seed, e := r.reminder.locate()
	if e != nil {
		t.Fatal(e)
	}
	rootPath, e := assistantRoot(r.state)
	if e != nil {
		t.Fatal(e)
	}
	canonical, e := canonicalNativePersonalRoot(rootPath)
	if e != nil {
		t.Fatal(e)
	}
	pinned, e := os.OpenRoot(rootPath)
	if e != nil {
		t.Fatal(e)
	}
	if e = seed.read(pinned); e != nil {
		t.Fatal(e)
	}
	if e = pinned.Close(); e != nil {
		t.Fatal(e)
	}
	base, e := nativePersonalBaseDigest(canonical, seed, false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = (Service{}).PreviewNativeTodoReminderAck(t.Context(), r.state, NativeTodoReminderAckPreviewRequest{NativeTodoReminderAckRequest: q, BaseDigest: base}); e == nil {
		t.Fatal("pending acknowledgement preview allowed")
	}
	q.ReminderID = r.other.ID
	got, e := (Service{}).ReadNativeTodoReminderAckStatus(t.Context(), r.state, q)
	if e == nil && (got.Status == "open" || got.Status == "closed") {
		t.Fatal("cross-category identity accepted", got)
	}
	if after := todoReminderHistoryAcceptanceTree(t, r.state); !reflect.DeepEqual(before, after) {
		t.Fatal("invalid or pending acknowledgement changed state")
	}
}

// Use actual current time with the ordinary CLI's PersonalScope.Close path.
// This permits a real shared-lock race, not a virtual-time-derived CLI error.
func acceptanceTodoReminderAckLegacyClock(t *testing.T) (acceptanceTodoReminderAck, NativeTodoReminderAckConfirmRequest) {
	t.Helper()
	r := acceptanceTodoReminder{state: t.TempDir()}
	role, e := organizer()
	if e != nil {
		t.Fatal(e)
	}
	r.todo = PersonalScope{StateDir: r.state, Agent: role, Category: contract.CapabilityTodo}
	r.reminder = PersonalScope{StateDir: r.state, Agent: role, Category: contract.CapabilityReminder}
	past := time.Now().UTC().Add(-time.Second)
	r.record, e = r.todo.Add(PersonalEntry{Text: "SYNTHETIC_REAL_CLOCK_TODO", At: &past}, 0)
	if e != nil {
		t.Fatal(e)
	}
	r.start = time.Now().UTC()
	v := todoReminderHistoryAcceptanceRegister(t, r, r.record.ID)
	s := Service{}
	created, e := s.CheckNativeTodoReminder(t.Context(), r.state, NativeTodoReminderCheckRequest{MandateID: v.MandateID, Revision: v.Revision, AllowLocalReminder: true})
	if e != nil || created.State != "created" || created.ReminderCreatedAt == nil {
		t.Fatal(created, e)
	}
	other, e := r.reminder.Add(PersonalEntry{Text: "SYNTHETIC_REAL_CLOCK_OTHER_REMINDER", At: &past}, 0)
	if e != nil {
		t.Fatal(e)
	}
	x := acceptanceTodoReminderAck{wait: acceptanceTodoWait{reminder: r, original: v}, other: other, now: time.Now().UTC(), request: NativeTodoReminderAckRequest{MandateID: v.MandateID, ReminderID: v.ReminderID}}
	return x, x.prepare(t, x.now)
}
func TestNativeTodoReminderAckAcceptanceCliRaceAndStalePartition(t *testing.T) {
	t.Run("same-exact-reminder", func(t *testing.T) {
		x, q := acceptanceTodoReminderAckLegacyClock(t)
		r := x.wait.reminder
		prior, e := r.reminder.All()
		if e != nil {
			t.Fatal(e)
		}
		before := todoReminderHistoryAcceptanceTree(t, r.state)
		launch := make(chan struct{})
		type outcome struct {
			applied bool
			closed  *time.Time
		}
		results := make(chan outcome, 2)
		go func() {
			<-launch
			v, e := (Service{}).ConfirmNativeTodoReminderAck(t.Context(), r.state, q)
			results <- outcome{e == nil && v.Status == "applied", v.ClosedAt}
		}()
		go func() {
			<-launch
			v, e := r.reminder.Close(x.request.ReminderID, false)
			results <- outcome{e == nil, v.Closed}
		}()
		close(launch)
		a, b := <-results, <-results
		if a.applied == b.applied {
			t.Fatal("two writers succeeded or neither won actual shared lock", a, b)
		}
		winner := a
		if b.applied {
			winner = b
		}
		if winner.closed == nil {
			t.Fatal("winning writer missing timestamp")
		}
		cold, e := (Service{}).ReadNativeTodoReminderAckStatus(t.Context(), r.state, x.request)
		if e != nil || cold.Status != "closed" || cold.ClosedAt == nil || !cold.ClosedAt.Equal(*winner.closed) {
			t.Fatal(cold, e)
		}
		x.exactClosed(t, *winner.closed, prior)
		x.onlyReminderPartitionChanged(t, before)
	})
	t.Run("unrelated-cli-close-stales-preview", func(t *testing.T) {
		x, q := acceptanceTodoReminderAckLegacyClock(t)
		r := x.wait.reminder
		if _, e := r.reminder.Close(x.other.ID, false); e != nil {
			t.Fatal(e)
		}
		before := todoReminderHistoryAcceptanceTree(t, r.state)
		got, e := (Service{}).ConfirmNativeTodoReminderAck(t.Context(), r.state, q)
		if e == nil && got.Status == "applied" {
			t.Fatal("stale partition accepted", got)
		}
		cold, e := (Service{}).ReadNativeTodoReminderAckStatus(t.Context(), r.state, x.request)
		if e != nil || cold.Status != "open" || cold.ClosedAt != nil {
			t.Fatal(cold, e)
		}
		if after := todoReminderHistoryAcceptanceTree(t, r.state); !reflect.DeepEqual(before, after) {
			t.Fatal("stale closure modified state")
		}
	})
}

func TestNativeTodoReminderAckAcceptanceConsentAndExactCreatedIdentity(t *testing.T) {
	x := acceptanceTodoReminderAckSetup(t)
	r := x.wait.reminder
	q := x.prepare(t, x.now)
	before := todoReminderHistoryAcceptanceTree(t, r.state)
	other := q.NativeTodoReminderAckRequest
	other.ReminderID = x.other.ID
	got, e := (Service{}).ReadNativeTodoReminderAckStatus(t.Context(), r.state, other)
	if e == nil && (got.Status == "open" || got.Status == "closed" || got.BaseDigest != "") {
		t.Fatal("unrelated reminder accepted", got)
	}
	if _, e := (Service{}).PreviewNativeTodoReminderAck(t.Context(), r.state, NativeTodoReminderAckPreviewRequest{NativeTodoReminderAckRequest: other, BaseDigest: q.BaseDigest}); e == nil {
		t.Fatal("unrelated original advertised eligible")
	}
	noConsent := q
	noConsent.AllowLocalAcknowledge = false
	drift := q
	drift.ReminderID = other.ReminderID
	for _, test := range []struct {
		q  NativeTodoReminderAckConfirmRequest
		at time.Time
	}{{noConsent, x.now}, {drift, x.now}, {q, q.ReviewedAt.Add(-time.Nanosecond)}, {q, q.ValidUntil}} {
		v, e := (Service{}).confirmNativeTodoReminderAck(t.Context(), r.state, test.q, func() time.Time { return test.at })
		if e == nil && v.Status == "applied" {
			t.Fatal("invalid consent/identity/time applied", v)
		}
	}
	if after := todoReminderHistoryAcceptanceTree(t, r.state); !reflect.DeepEqual(before, after) {
		t.Fatal("invalid acknowledgement mutated source state")
	}
}
