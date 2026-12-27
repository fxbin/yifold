//go:build !server && (darwin || linux)

// [INPUT]: B77 实际子进程前/后不可变有限后台领取，明确原授权编号。
// [OUTPUT]: 原授权跨真实修订的只读领取索引，包括未进入子进程、已领取及已结束；原三坐标冷读独立。
// [POS]: 测试専属有限真实进程、合成临时HOME，无任务、真实模型、外发、自动重派。
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
	desktop "github.com/fxbin/yifold/studio/backend"
)

const b78HoldName = "b78-test-only-exact-pre-dispatch-hold.json"
const b78HoldMagic = "B78 isolated test-owned pre-dispatch hold v1"

type b78Hold struct {
	Sentinel, MandateID, Revision, WaitID, ReviewDigest string
}

// Only used by B77's TestMain in the same isolated studio *test executable*.
// The real native parent already published the original launch reservation
// and used the production launcher. For this fault case only, prevent entry
// to production dispatch until the test kills the observed own child. No
// test hook exists in any production path, no PID supplied by a user, and
// the bounded TestMain fault path exits without dispatch if not killed.
func b78HoldBeforeDispatch(dir string, args []string) bool {
	if dir == "" || len(args) != 6 || args[0] != app.NativeTodoReminderBackgroundChildFlag {
		return false
	}
	var hold b78Hold
	raw, err := os.ReadFile(filepath.Join(dir, b78HoldName))
	return err == nil && json.Unmarshal(raw, &hold) == nil &&
		hold.Sentinel == b78HoldMagic && hold.MandateID == args[1] && hold.Revision == args[2] &&
		hold.WaitID == args[3] && hold.ReviewDigest == args[4]
}

func TestNativeTodoReminderBackgroundHistoryActualRevisions(t *testing.T) {
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exe, err := os.Executable()
	must(err)
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, home)
	}
	for _, key := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_MAX_TURNS", "AGENT_MAX_TOOL_CALLS", "AGENT_MAX_INPUT_TOKENS", "AGENT_MAX_OUTPUT_TOKENS", "AGENT_MAX_WALL_TIME", "AGENT_MAX_COST_USD", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(key, "")
	}
	state := app.DefaultStateDir()
	if !strings.HasPrefix(state, home+string(filepath.Separator)) {
		t.Fatal("state escaped isolated HOME")
	}
	observer := filepath.Join(home, b77ObserverDirectory)
	must(os.Mkdir(observer, 0700))
	must(os.WriteFile(filepath.Join(observer, "sentinel"), []byte(b77ObserverSentinel), 0600))
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(http.StatusTeapot) }))
	defer server.Close()
	configPath, err := config.UserConfigPath()
	must(err)
	if configPath != filepath.Join(home, ".yifold", "config.yaml") {
		t.Fatal("config escaped temporary HOME")
	}
	must(os.Mkdir(filepath.Dir(configPath), 0700))
	must(os.WriteFile(configPath, []byte("version: 2\nprovider:\n  base_url: "+server.URL+"/v1\n  model: b78-never-used\n  api_key_env: B78_SYNTHETIC_KEY\n"), 0600))
	must(os.WriteFile(filepath.Join(filepath.Dir(configPath), "keys.env"), []byte("B78_SYNTHETIC_KEY=NEVER_USED_BY_HISTORY\n"), 0600))
	cfgBefore := b77Tree(t, filepath.Dir(configPath))
	newService := func() *desktop.Service {
		api := desktop.NewAPI(app.Service{}, nil, nil)
		t.Cleanup(func() { _ = api.Shutdown(time.Second) })
		return desktop.NewService(api)
	}
	svc := newService()
	if !svc.NativePersonalTodoReminderBackgroundWaitAvailable(ctx) {
		t.Fatal("actual native unavailable")
	}
	firstEmpty, err := svc.ListPersonalTodoReminderBackgroundWaitHistoryNative(ctx, "mandate_1_"+strings.Repeat("a", 22))
	if err != nil || firstEmpty.Coverage != "complete" || firstEmpty.Items == nil || len(firstEmpty.Items) != 0 || firstEmpty.Gaps == nil || len(firstEmpty.Gaps) != 0 {
		t.Fatal("absent root must be truthful empty", firstEmpty, err)
	}
	if _, e := os.Lstat(state); !os.IsNotExist(e) {
		t.Fatal("empty history created actual state", e)
	}
	d, err := app.SelectAssistant("organizer", "")
	must(err)
	todos := app.PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityTodo}
	reminders := app.PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityReminder}
	allocate := func(title string, due time.Time) app.NativeTodoReminderView {
		t.Helper()
		l, err := svc.ListPersonalTodosNative(ctx)
		must(err)
		q := app.NativeTodoAddRequest{BaseDigest: l.BaseDigest, Text: title, DueAt: &due}
		p, err := svc.PreviewPersonalTodoAddNative(ctx, q)
		if err != nil || p.Status != "reviewable" || p.CreatedAt == nil || p.ValidUntil == nil {
			t.Fatal(p, err)
		}
		r, err := svc.ConfirmPersonalTodoAddNative(ctx, app.NativeTodoAddConfirmRequest{NativeTodoAddRequest: q, RecordID: p.RecordID, CreatedAt: *p.CreatedAt, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest})
		if err != nil || r.Status != "applied" || r.Record == nil {
			t.Fatal(r, err)
		}
		l, err = svc.ListPersonalTodosNative(ctx)
		must(err)
		gq := app.NativeTodoReminderRequest{BaseDigest: l.BaseDigest, RecordID: r.Record.ID, DurationHours: 1}
		g, err := svc.PreviewPersonalTodoReminderNative(ctx, gq)
		if err != nil || g.Status != "reviewable" || g.CreatedAt == nil || g.DueAt == nil || g.Until == nil || g.ValidUntil == nil {
			t.Fatal(g, err)
		}
		v, err := svc.ConfirmPersonalTodoReminderNative(ctx, app.NativeTodoReminderConfirmRequest{NativeTodoReminderRequest: gq, MandateID: g.MandateID, ReminderID: g.ReminderID, RecordDigest: g.RecordDigest, ReviewDigest: g.ReviewDigest, CreatedAt: *g.CreatedAt, DueAt: *g.DueAt, Until: *g.Until, ValidUntil: *g.ValidUntil, AllowLocalReminder: true})
		if err != nil || v.State != "armed" || v.Revision != 1 || v.DueAt == nil || !v.DueAt.Equal(due) {
			t.Fatal(v, err)
		}
		return v
	}
	actualReminderRows := func(want int) []app.PersonalRecord {
		t.Helper()
		rows, err := reminders.All()
		must(err)
		if len(rows) != want {
			t.Fatal("actual reminder count changed", rows, want)
		}
		return rows
	}
	target := allocate("合成原任务：核对图书馆预约", time.Now().UTC().Add(18*time.Second))
	due := *target.DueAt
	// Independent second mandate, never authorized by a selected index read.
	other := allocate("合成他项：不可进入原授权索引", time.Now().UTC().Add(50*time.Second))
	allTodos, err := todos.All()
	must(err)
	// Parent creates actual background reservations through the existing public
	// native API. No external helper path or manual fabricated checkpoint.
	type launched struct {
		q        desktop.NativeTodoReminderBackgroundWaitStartRequest
		key      desktop.NativeTodoReminderBackgroundWaitStatusRequest
		observer b77ChildObservation
	}
	var starts []launched
	t.Cleanup(func() {
		for _, start := range starts {
			if b77OwnProcess(start.observer, exe) {
				_ = b77OwnedKill(start.observer, exe)
			}
		}
		// Catch a child that the actual public parent launched before a test
		// failure prevented assigning it to starts; only verified fixture argv.
		children, _ := filepath.Glob(filepath.Join(observer, "child-*.json"))
		for _, path := range children {
			raw, e := os.ReadFile(path)
			var o b77ChildObservation
			if e == nil && json.Unmarshal(raw, &o) == nil && len(o.Args) == 6 && (o.Args[1] == target.MandateID || o.Args[1] == other.MandateID) && b77OwnProcess(o, exe) {
				_ = b77OwnedKill(o, exe)
			}
		}
	})
	cold := func(key desktop.NativeTodoReminderBackgroundWaitStatusRequest) app.NativeTodoReminderBackgroundWaitView {
		t.Helper()
		v, e := svc.ReadPersonalTodoReminderBackgroundWaitStatusNative(ctx, key)
		must(e)
		if v.MandateID != key.MandateID || v.Revision != key.Revision || v.WaitID != key.WaitID {
			t.Fatal("cold wrong original coordinates", v)
		}
		return v
	}
	launch := func(v app.NativeTodoReminderView, hold bool) launched {
		t.Helper()
		r := app.NativeTodoReminderWaitRequest{MandateID: v.MandateID, Revision: v.Revision, DurationMinutes: 1}
		p, e := svc.PreviewPersonalTodoReminderBackgroundWaitNative(ctx, desktop.NativeTodoReminderBackgroundWaitRequest(r))
		if e != nil || p.Status != "reviewable" || p.Mode != "background" || p.CreatedAt == nil || p.Until == nil || p.ValidUntil == nil {
			t.Fatal(p, e)
		}
		q := desktop.NativeTodoReminderBackgroundWaitStartRequest{NativeTodoReminderBackgroundWaitRequest: desktop.NativeTodoReminderBackgroundWaitRequest(r), WaitID: p.WaitID, CreatedAt: *p.CreatedAt, Until: *p.Until, ValidUntil: *p.ValidUntil, ReviewDigest: p.ReviewDigest, Mode: "background", AllowBackgroundLocalReminder: true}
		key := desktop.NativeTodoReminderBackgroundWaitStatusRequest{MandateID: q.MandateID, Revision: q.Revision, WaitID: q.WaitID}
		holdPath := filepath.Join(observer, b78HoldName)
		if hold {
			must(b77WriteExclusive(holdPath, b78Hold{Sentinel: b78HoldMagic, MandateID: q.MandateID, Revision: strconv.FormatUint(q.Revision, 10), WaitID: q.WaitID, ReviewDigest: q.ReviewDigest}))
		}
		payload, e := json.Marshal(q)
		must(e)
		parent := exec.CommandContext(ctx, exe, "-test.run=^TestNativeTodoReminderBackgroundProcessParentFixture$", "-test.count=1")
		parent.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_STATE_HOME=" + home, "TZ=UTC", b77ParentMode + "=1"}
		parent.Stdin = bytes.NewReader(payload)
		if raw, e := parent.CombinedOutput(); e != nil {
			t.Fatalf("actual parent failed: %v %s", e, raw)
		}
		w := b77ReadJSON[b77ParentReceipt](t, filepath.Join(observer, "parent.json"))
		must(os.Rename(filepath.Join(observer, "parent.json"), filepath.Join(observer, "parent-"+q.WaitID+".json")))
		if parent.ProcessState == nil || !parent.ProcessState.Success() || v.DueAt == nil || !w.ExitedAt.Before(*v.DueAt) || !time.Now().Before(*v.DueAt) || w.Receipt.Status != "launch_requested" {
			t.Fatal("actual parent must return before due", w)
		}
		x := launched{q: q, key: key}
		wantPhase := "wait_claimed"
		if hold {
			wantPhase = "launch_reserved"
		}
		b77Until(t, v.DueAt.Add(-time.Second), func() bool {
			for _, o := range b77Children(t, observer) {
				if len(o.Args) == 6 && o.Args[1] == q.MandateID && o.Args[2] == strconv.FormatUint(q.Revision, 10) && o.Args[3] == q.WaitID && o.Args[4] == q.ReviewDigest {
					x.observer = o
				}
			}
			if x.observer.PID == 0 || cold(key).Status != wantPhase {
				return false
			}
			if hold {
				// Marker is published only after TestMain entered the
				// terminal no-dispatch fault branch; no race against reading
				// the sentinel when it is removed after the actual Kill.
				var entered []string
				raw, e := os.ReadFile(filepath.Join(observer, fmt.Sprintf("hold-entered-%d.json", x.observer.PID)))
				if e != nil {
					return false
				}
				if json.Unmarshal(raw, &entered) != nil || !reflect.DeepEqual(entered, x.observer.Args) {
					t.Fatal("wrong actual pre-dispatch hold marker")
				}
			}
			return true
		})
		starts = append(starts, x)
		if !b77OwnProcess(x.observer, exe) {
			t.Fatal("actual exact child process not observed")
		}
		if hold {
			// Physically interrupt actual child before real dispatch; the
			// original parent launch remains durable, with no consume or wait.
			must(b77OwnedKill(x.observer, exe))
			must(os.Remove(holdPath))
			for _, name := range []string{
				fmt.Sprintf("native-todo-reminder-background-consume-%s-r%d.json", q.MandateID, q.Revision),
				"native-todo-reminder-wait-" + q.WaitID,
			} {
				if _, e := os.Lstat(filepath.Join(state, "assistant-v1", name)); !os.IsNotExist(e) {
					t.Fatal("pre-dispatch loss fabricated inner durable state", name, e)
				}
			}
			if got := cold(key); got.Status != "launch_reserved" || got.StartedAt != nil || got.CheckAttempted != nil || got.Result != nil {
				t.Fatal("launch-only historical fact inferred child or result", got)
			}
		}
		return x
	}
	history := func(id string, coverage string, want []app.NativeTodoReminderBackgroundWaitHistoryItem, gaps []string) app.NativeTodoReminderBackgroundWaitHistory {
		t.Helper()
		before := b77Tree(t, state)
		children := len(b77Children(t, observer))
		got, e := svc.ListPersonalTodoReminderBackgroundWaitHistoryNative(ctx, id)
		if e != nil || got.MandateID != id || got.Coverage != coverage || !reflect.DeepEqual(got.Items, want) || !reflect.DeepEqual(got.Gaps, gaps) {
			t.Fatal("actual scoped history differs", got, e, "want", want, gaps)
		}
		direct, e := (app.Service{}).ListNativeTodoReminderBackgroundWaitHistory(ctx, state, id)
		if e != nil || !reflect.DeepEqual(direct, got) {
			t.Fatal("actual native/direct list differs", direct, e)
		}
		raw, e := json.Marshal(got)
		must(e)
		var top map[string]json.RawMessage
		must(json.Unmarshal(raw, &top))
		if len(top) != 4 {
			t.Fatal("history envelope widened")
		}
		var rows []map[string]json.RawMessage
		must(json.Unmarshal(top["items"], &rows))
		for _, row := range rows {
			if len(row) != 5 {
				t.Fatal("history row widened", len(row))
			}
			for _, name := range []string{"wait_id", "revision", "launched_at", "until", "status"} {
				if _, ok := row[name]; !ok {
					t.Fatal("missing history field", name)
				}
			}
		}
		for _, hidden := range []string{"review_digest", "launch_digest", "record_id", "reminder_id", "running", "child_claimed", "wait_claimed", "check_attempted", "已核对", "合成原任务", home} {
			if strings.Contains(string(raw), hidden) {
				t.Fatal("history leaked unrequested proof, state, identity/body or liveness")
			}
		}
		if children != len(b77Children(t, observer)) || !reflect.DeepEqual(before, b77Tree(t, state)) || requests.Load() != 0 {
			t.Fatal("history/cold scope enumeration mutated state or dispatched child/model")
		}
		return got
	}
	item := func(x launched) app.NativeTodoReminderBackgroundWaitHistoryItem {
		t.Helper()
		v := cold(x.key)
		if v.LaunchedAt == nil || v.Until == nil || v.WaitID != x.q.WaitID || v.ReviewDigest != x.q.ReviewDigest {
			t.Fatal("actual cold launch evidence missing", v)
		}
		return app.NativeTodoReminderBackgroundWaitHistoryItem{Revision: x.q.Revision, WaitID: x.q.WaitID, LaunchedAt: v.LaunchedAt.UTC(), Until: v.Until.UTC(), Status: "launch_reserved"}
	}
	nextRevision := func(v app.NativeTodoReminderView) app.NativeTodoReminderView {
		t.Helper()
		paused, e := svc.ControlPersonalTodoReminderNative(ctx, app.NativeTodoReminderControlRequest{MandateID: v.MandateID, Revision: v.Revision, Action: "pause"})
		if e != nil || paused.State != "paused" || paused.Revision != v.Revision+1 {
			t.Fatal(paused, e)
		}
		armed, e := svc.ControlPersonalTodoReminderNative(ctx, app.NativeTodoReminderControlRequest{MandateID: v.MandateID, Revision: paused.Revision, Action: "resume"})
		if e != nil || armed.State != "armed" || armed.Revision != paused.Revision+1 {
			t.Fatal(armed, e)
		}
		return armed
	}
	emptyItems := []app.NativeTodoReminderBackgroundWaitHistoryItem{}
	noGaps := []string{}
	history(target.MandateID, "complete", emptyItems, noGaps)
	a := launch(target, true)
	aRow := item(a)
	history(target.MandateID, "complete", []app.NativeTodoReminderBackgroundWaitHistoryItem{aRow}, noGaps)
	actualReminderRows(0)
	target = nextRevision(target)
	b := launch(target, false)
	bRow := item(b)
	svc = newService() // cold Studio instance, not originating launcher
	history(target.MandateID, "complete", []app.NativeTodoReminderBackgroundWaitHistoryItem{bRow, aRow}, noGaps)
	if v := cold(b.key); v.Status != "wait_claimed" || v.Result != nil || v.CheckAttempted != nil {
		t.Fatal("actual waiting claim not distinct", v)
	}
	actualReminderRows(0)
	// wait_claimed becomes visible inside the production child's short
	// original-mandate lock. Do not confuse a legitimate busy rejection
	// with a completed control or automatically retry it. First explicitly
	// observe the exact existing private lock's reservation publication has
	// finished, then hold it ourselves to prove the real fail-closed path.
	originalPath := filepath.Join(state, "assistant-v1", "native-todo-reminder-"+target.MandateID+".json")
	lockPath := originalPath + ".lock"
	lockInfo, e := os.Lstat(lockPath)
	must(e)
	var lease *lock.Lock
	b77Until(t, due.Add(-2*time.Second), func() bool {
		var e error
		lease, e = lock.AcquireExistingPinned(lockPath, lockInfo)
		if errors.Is(e, lock.ErrHeld) {
			return false
		} // observe only, no mutation retry
		must(e)
		return true
	})
	func() {
		defer func() { must(lease.Release()) }()
		raw, e := os.ReadFile(originalPath)
		must(e)
		// The separately explicit pre-due manual Check is still the old
		// checked waiting observation. It does not obtain the control wait
		// policy or create a reminder even while this test holds the lock.
		manual, e := svc.CheckPersonalTodoReminderNative(ctx, app.NativeTodoReminderCheckRequest{
			MandateID: target.MandateID, Revision: target.Revision, AllowLocalReminder: true,
		})
		if e != nil || manual.Status != "checked" || manual.State != "armed" || manual.Phase != "waiting" || manual.Revision != target.Revision {
			t.Fatal("old manual check changed under actual contention", manual, e)
		}
		started := time.Now()
		blocked, e := svc.ControlPersonalTodoReminderNative(ctx, app.NativeTodoReminderControlRequest{
			MandateID: target.MandateID, Revision: target.Revision, Action: "pause",
		})
		elapsed := time.Since(started)
		wantBusy := app.NativeTodoReminderView{MandateID: target.MandateID, Revision: target.Revision, Status: "control_busy", ControlAction: "pause"}
		if e != nil || !reflect.DeepEqual(blocked, wantBusy) {
			t.Fatal("known unchanged original lock cap must return exact typed control_busy before any mutation", blocked, e)
		}
		wire, e := json.Marshal(blocked)
		must(e)
		var fields map[string]json.RawMessage
		must(json.Unmarshal(wire, &fields))
		if len(fields) != 4 {
			t.Fatal("typed busy widened", len(fields))
		}
		for _, name := range []string{"mandate_id", "revision", "control_action", "status"} {
			if _, ok := fields[name]; !ok {
				t.Fatal("missing exact busy field", name)
			}
		}
		// The storage-clock tests check the exact 250ms monotonic retry
		// budget/polls; the physical syscall/scheduling wall isn't real-time.
		if elapsed < 225*time.Millisecond || elapsed > 2*time.Second {
			t.Fatal("physical held-lock wait outside generous expected bounds", elapsed)
		}
		actual, e := os.ReadFile(originalPath)
		must(e)
		if !bytes.Equal(raw, actual) {
			t.Fatal("cap-busy control changed original bytes")
		}
		t.Logf("actual original reservation lock remained held: exact control_busy after %s, checkpoint bytes unchanged, old manual check no-op", elapsed)
	}()
	// A separately explicit control is considered only after a successful
	// cold read demonstrates the same unmodified original revision and
	// selected record. This is not an automatic retry of uncertain effects.
	current, e := svc.ReadPersonalTodoReminderStatusNative(ctx, target.MandateID)
	if e != nil || current.Status != "checked" || current.State != "armed" || current.Phase != "waiting" ||
		current.Revision != target.Revision || current.RecordID != target.RecordID || current.ReminderID != target.ReminderID {
		t.Fatal("cannot make new explicit control decision without original current authority", current, e)
	}
	// Separately explicit new decision, after exact cold authority: hold
	// the old pinned lock briefly *during this one Native invocation*.
	// It must not immediately deny (old behavior), and must apply exactly
	// once after release. There is no second call or automatic redispatch.
	var paused app.NativeTodoReminderView
	func() {
		held, e := lock.AcquireExistingPinned(lockPath, lockInfo)
		must(e)
		heldOpen := true
		defer func() {
			if heldOpen {
				must(held.Release())
			}
		}()
		before, e := os.ReadFile(originalPath)
		must(e)
		type controlResult struct {
			view    app.NativeTodoReminderView
			err     error
			elapsed time.Duration
		}
		started := make(chan time.Time, 1)
		received := make(chan controlResult, 1)
		request := app.NativeTodoReminderControlRequest{MandateID: current.MandateID, Revision: current.Revision, Action: "pause"}
		go func() {
			begin := time.Now()
			started <- begin
			v, e := svc.ControlPersonalTodoReminderNative(ctx, request)
			received <- controlResult{view: v, err: e, elapsed: time.Since(begin)}
		}()
		<-started
		timer := time.NewTimer(60 * time.Millisecond)
		defer timer.Stop()
		select {
		case premature := <-received:
			t.Fatal("one authorized control returned before short exact lock release", premature)
		case <-timer.C:
		}
		still, e := os.ReadFile(originalPath)
		must(e)
		if !bytes.Equal(before, still) {
			t.Fatal("short-held lock mutated before release")
		}
		must(held.Release())
		heldOpen = false
		select {
		case done := <-received:
			if done.err != nil || done.view.Status != "checked" || done.view.State != "paused" ||
				done.view.MandateID != current.MandateID || done.view.RecordID != current.RecordID || done.view.ReminderID != current.ReminderID ||
				done.view.Revision != current.Revision+1 || done.view.ControlAction != "" || done.elapsed < 55*time.Millisecond || done.elapsed > 2*time.Second {
				t.Fatal("single exact control did not apply one revision after short lock release", done)
			}
			paused = done.view
			t.Logf("one separate explicit native pause waited on short-held lock for %s, applied exactly revision %d -> %d without resend", done.elapsed, current.Revision, paused.Revision)
		case <-time.After(2 * time.Second):
			t.Fatal("single short-lock control did not settle after real release")
		}
	}()
	b77Until(t, due.Add(-time.Second), func() bool { return cold(b.key).Status == "ended" })
	if v := cold(b.key); v.Reason != "mandate_changed" || v.CheckAttempted == nil || *v.CheckAttempted {
		t.Fatal("old revision should finish without a check", v)
	}
	exitPath := filepath.Join(observer, fmt.Sprintf("exit-%d.json", b.observer.PID))
	b77Until(t, time.Now().Add(3*time.Second), func() bool { _, e := os.Stat(exitPath); return e == nil })
	if e := b77ReadJSON[b77ChildExit](t, exitPath); e.Code != 0 {
		t.Fatal("old original child exit", e)
	}
	actualPaused, e := svc.ReadPersonalTodoReminderStatusNative(ctx, paused.MandateID)
	if e != nil || !reflect.DeepEqual(actualPaused, paused) || actualPaused.Revision != current.Revision+1 {
		t.Fatal("actual original child termination did not preserve exact one-control revision", actualPaused, e)
	}
	actualReminderRows(0)
	// Another independently explicit control, now that the original child
	// actually reached its terminal no-check receipt. No automatic resume.
	target, e = svc.ControlPersonalTodoReminderNative(ctx, app.NativeTodoReminderControlRequest{MandateID: paused.MandateID, Revision: paused.Revision, Action: "resume"})
	if e != nil || target.Status != "checked" || target.State != "armed" || target.Revision != paused.Revision+1 || target.RecordID != paused.RecordID || target.ReminderID != paused.ReminderID {
		t.Fatal("independent explicit resume failed", target, e)
	}

	c := launch(target, false)
	cRow := item(c)
	all := []app.NativeTodoReminderBackgroundWaitHistoryItem{cRow, bRow, aRow}
	history(target.MandateID, "complete", all, noGaps)
	// Another real selected mandate obtains independent launch reservation,
	// not admitted to original target's index by same assistant/state root.
	o := launch(other, true)
	oRow := item(o)
	history(other.MandateID, "complete", []app.NativeTodoReminderBackgroundWaitHistoryItem{oRow}, noGaps)
	history(target.MandateID, "complete", all, noGaps)
	b77Until(t, due.Add(5*time.Second), func() bool { return cold(c.key).Status == "ended" })
	final := cold(c.key)
	if final.Reason != "created" || final.CheckAttempted == nil || !*final.CheckAttempted || final.Result == nil ||
		final.Result.State != "created" || final.Result.ReminderID != target.ReminderID || final.Result.ReminderObservation != "found" || final.Result.Revision != target.Revision+2 {
		t.Fatal("original final actual check differs", final)
	}
	exitPath = filepath.Join(observer, fmt.Sprintf("exit-%d.json", c.observer.PID))
	b77Until(t, time.Now().Add(3*time.Second), func() bool { _, e := os.Stat(exitPath); return e == nil })
	if e := b77ReadJSON[b77ChildExit](t, exitPath); e.Code != 0 {
		t.Fatal("final selected child exit", e)
	}
	rows := actualReminderRows(1)
	if rows[0].ID != target.ReminderID || !rows[0].Created.After(due) || rows[0].Text != "请核对逾期待办 "+target.RecordID {
		t.Fatal("unexpected real reminder", rows)
	}
	// All original launch rows remain historical metadata, not actual status.
	history(target.MandateID, "complete", all, noGaps)
	if aCold := cold(a.key); aCold.Status != "launch_reserved" || aCold.Result != nil {
		t.Fatal("later launch inferred completion of lost earlier one", aCold)
	}
	if bCold := cold(b.key); bCold.Status != "ended" || bCold.Reason != "mandate_changed" {
		t.Fatal("prior original terminal overwritten", bCold)
	}
	if oCold := cold(o.key); oCold.Status != "launch_reserved" || oCold.Result != nil {
		t.Fatal("other original launch inferred selected result", oCold)
	}
	beforeWrong := b77Tree(t, state)
	wrong := c.key
	wrong.Revision = a.key.Revision
	got, e := svc.ReadPersonalTodoReminderBackgroundWaitStatusNative(ctx, wrong)
	if e != nil || got.Status == "wait_claimed" || got.Status == "ended" || got.Result != nil || got.ReviewDigest != "" {
		t.Fatal("wrong revision + newer wait id inferred original result", got, e)
	}
	if _, e := svc.ListPersonalTodoReminderBackgroundWaitHistoryNative(ctx, "../not-a-mandate"); e == nil {
		t.Fatal("invalid index owner accepted")
	}
	if !reflect.DeepEqual(beforeWrong, b77Tree(t, state)) {
		t.Fatal("wrong index/cold wrote actual state")
	}
	// Actual corrupted earlier launch bytes after both legitimate processes
	// have exited. A read-only history must disclose partial coverage and
	// preserve corrupt bytes, not make up a row or repair it.
	launchPath := filepath.Join(state, "assistant-v1", fmt.Sprintf("native-todo-reminder-background-launch-%s-r%d.json", a.key.MandateID, a.key.Revision))
	originalRaw, e := os.ReadFile(launchPath)
	must(e)
	must(os.WriteFile(launchPath, []byte("corrupt isolated original launch\n"), 0600))
	partial := history(target.MandateID, "partial", []app.NativeTodoReminderBackgroundWaitHistoryItem{cRow, bRow}, []string{"candidate_unverified"})
	if len(partial.Items) != 2 || !slices.Contains(partial.Gaps, "candidate_unverified") {
		t.Fatal("partial corruption hidden", partial)
	}
	history(other.MandateID, "complete", []app.NativeTodoReminderBackgroundWaitHistoryItem{oRow}, noGaps)
	must(os.WriteFile(launchPath, originalRaw, 0600))
	history(target.MandateID, "complete", all, noGaps)
	if len(b77Children(t, observer)) != 4 {
		t.Fatal("history created extra process")
	}
	afterTodos, e := todos.All()
	must(e)
	if !reflect.DeepEqual(allTodos, afterTodos) || !reflect.DeepEqual(cfgBefore, b77Tree(t, filepath.Dir(configPath))) || requests.Load() != 0 {
		t.Fatal("related or unrelated user fixture records mutated")
	}
	actualReminderRows(1)
	t.Log("actual original mandate history: 3 immutable launches over real revisions, one killed before dispatcher, one stopped by revision change, one real local reminder; other mandate omitted, corruption partial+restore, index never inferred result/liveness or spawned/modified")
}
