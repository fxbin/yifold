//go:build !server && (darwin || linux)

// [INPUT]: B29 原单条待办提醒及独立后台一次性授权，全部隔离真实合成 HOME。
// [OUTPUT]: 真 OS parent 退出后，同一 Studio test executable 的实际生产 headless
// dispatch 继续有限等待；原双重领取、单条本机提醒、非现场的原三坐标冷读。
// [POS]: 不装系统服务，不执行真实模型、外部任务或通知；测试专属 PID 仪表只作用于本夹具。
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
	desktop "github.com/fxbin/yifold/studio/backend"
)

const b77ObserverDirectory = "b77-only-this-test-process-observer"
const b77ObserverSentinel = "B77 isolated test-owned process observer v1"
const b77ParentMode = "YIFOLD_B77_TEST_PARENT"

type b77ChildObservation struct {
	PID        int
	Args       []string
	EnvNames   []string
	ObservedAt time.Time
}
type b77ChildExit struct {
	PID, Code int
	At        time.Time
}

// Test-owned observer outside the actual assistant state. It cannot alter
// production launch argv/receipt, start a child, grant anything, or create
// its directory. Only the exact isolated sentinel created by the parent test
// enables it. Actual production headless dispatch runs in the *same studio
// package test executable*; this is not a packaged-Wails app launch.
func b77ObserverDir() string {
	home := os.Getenv("HOME")
	if !filepath.IsAbs(home) {
		return ""
	}
	dir := filepath.Join(home, b77ObserverDirectory)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(dir, "sentinel"))
	if err != nil || string(raw) != b77ObserverSentinel {
		return ""
	}
	return dir
}

func b77WriteExclusive(path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	// Publish the observer only after complete bytes are synced. Polling a
	// partially written observer is a fixture race, not a product error.
	temp := path + ".tmp"
	f, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(temp)
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Link(temp, path)
}

// Existing studio package has no TestMain. The test executable would normally
// reject the real production headless marker as an unknown go-test option.
// Dispatch it through the identical real entry *before* Go's test parser.
func TestMain(m *testing.M) {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == app.NativeTodoReminderBackgroundChildFlag {
		dir := b77ObserverDir()
		pid := os.Getpid()
		if dir != "" {
			var keys []string
			for _, entry := range os.Environ() {
				k, _, _ := strings.Cut(entry, "=")
				keys = append(keys, k)
			}
			slices.Sort(keys)
			if err := b77WriteExclusive(filepath.Join(dir, fmt.Sprintf("child-%d.json", pid)), b77ChildObservation{PID: pid, Args: append([]string{}, args...), EnvNames: keys, ObservedAt: time.Now().UTC()}); err != nil {
				os.Exit(97)
			}
		}
		// B78's purely test-owned, exact launch triple sentinel can pause this
		// test executable before entering production dispatch, then the fixture
		// kills that verified child. It cannot grant or execute anything; even
		// if the test fails to kill the child, it exits without dispatch.
		if dir != "" && b78HoldBeforeDispatch(dir, args) {
			if err := b77WriteExclusive(filepath.Join(dir, fmt.Sprintf("hold-entered-%d.json", pid)), args); err != nil {
				os.Exit(97)
			}
			time.Sleep(20 * time.Second)
			os.Exit(96)
		}
		code, handled := dispatchNativeTodoReminderBackgroundChild(args)
		if !handled {
			os.Exit(98)
		}
		if dir != "" && b77WriteExclusive(filepath.Join(dir, fmt.Sprintf("exit-%d.json", pid)), b77ChildExit{PID: pid, Code: code, At: time.Now().UTC()}) != nil {
			os.Exit(97)
		}
		os.Exit(code)
	}
	os.Exit(m.Run())
}

type b77ParentReceipt struct {
	Receipt  app.NativeTodoReminderBackgroundWaitReceipt
	ExitedAt time.Time
}

// The real parent process calls the actual public native service, no fake
// launcher, then performs actual API.Shutdown and exits. Child launch must
// come from production start fixed same os.Executable/argv/Setsid.
func TestNativeTodoReminderBackgroundProcessParentFixture(t *testing.T) {
	if os.Getenv(b77ParentMode) != "1" {
		t.Skip("only the isolated child-launcher fixture")
	}
	dir := b77ObserverDir()
	if dir == "" {
		t.Fatal("test fixture sentinel absent")
	}
	var q desktop.NativeTodoReminderBackgroundWaitStartRequest
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 8193))
	if err != nil || len(raw) > 8192 || json.Unmarshal(raw, &q) != nil {
		t.Fatal("invalid isolated reviewed start request")
	}
	api := desktop.NewAPI(app.Service{}, nil, nil)
	svc := desktop.NewService(api)
	if !svc.NativePersonalTodoReminderBackgroundWaitAvailable(t.Context()) {
		t.Fatal("actual native background capability unavailable")
	}
	got, err := svc.StartPersonalTodoReminderBackgroundWaitNative(t.Context(), q)
	if err != nil || got.Status != "launch_requested" || got.Mode != "background" || got.MandateID != q.MandateID || got.Revision != q.Revision || got.WaitID != q.WaitID || got.ReviewDigest != q.ReviewDigest {
		t.Fatal("actual launcher did not return exact request witness", got, err)
	}
	if err = api.Shutdown(time.Second); err != nil {
		t.Fatal("actual parent shutdown", err)
	}
	if err = b77WriteExclusive(filepath.Join(dir, "parent.json"), b77ParentReceipt{Receipt: got, ExitedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
}

type b77TreeEntry struct {
	Mode fs.FileMode
	Data string
}

func b77Tree(t *testing.T, root string) map[string]b77TreeEntry {
	t.Helper()
	out := map[string]b77TreeEntry{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		row := b77TreeEntry{Mode: info.Mode()}
		if !d.IsDir() {
			if !info.Mode().IsRegular() {
				return errors.New("unexpected nonregular fixture object")
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			row.Data = string(raw)
		}
		out[rel] = row
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func b77ReadJSON[T any](t *testing.T, path string) T {
	t.Helper()
	var out T
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &out) != nil {
		t.Fatal("missing actual isolated process observation", filepath.Base(path), err)
	}
	return out
}
func b77Children(t *testing.T, dir string) []b77ChildObservation {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "child-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	out := []b77ChildObservation{}
	for _, p := range paths {
		out = append(out, b77ReadJSON[b77ChildObservation](t, p))
	}
	return out
}
func b77Until(t *testing.T, deadline time.Time, f func() bool) {
	t.Helper()
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("actual isolated process observation timeout")
}

// Only a just-observed own executable with the unique original dispatch argv
// can be interrupted. Never trust a user-supplied/saved PID or kill by name.
func b77OwnProcess(o b77ChildObservation, exe string) bool {
	if o.PID <= 1 || o.PID == os.Getpid() || len(o.Args) != 6 || o.Args[0] != app.NativeTodoReminderBackgroundChildFlag {
		return false
	}
	raw, err := exec.Command("ps", "-p", strconv.Itoa(o.PID), "-o", "command=").Output()
	if err != nil {
		return false
	}
	line := strings.TrimSpace(string(raw))
	return strings.HasPrefix(line, exe+" ") && strings.Contains(line, strings.Join(o.Args, " "))
}
func b77OwnedKill(o b77ChildObservation, exe string) error {
	if !b77OwnProcess(o, exe) {
		return errors.New("exact test-owned child no longer verified")
	}
	p, err := os.FindProcess(o.PID)
	if err != nil {
		return err
	}
	return errors.Join(p.Kill(), p.Release())
}

func TestNativeTodoReminderBackgroundProcessActual(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"completed_after_parent_exit", "actual_child_loss", "revoke_after_parent_exit"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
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
				t.Fatal("actual state escaped test HOME")
			}
			observer := filepath.Join(home, b77ObserverDirectory)
			must(os.Mkdir(observer, 0700))
			must(os.WriteFile(filepath.Join(observer, "sentinel"), []byte(b77ObserverSentinel), 0600))
			// Synthetic local endpoint and credentials are baits only. No
			// production credential values are read or in either process env.
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(http.StatusTeapot) }))
			defer server.Close()
			configPath, err := config.UserConfigPath()
			must(err)
			if configPath != filepath.Join(home, ".yifold", "config.yaml") {
				t.Fatal("test config escaped HOME")
			}
			must(os.Mkdir(filepath.Dir(configPath), 0700))
			must(os.WriteFile(configPath, []byte("version: 2\nprovider:\n  base_url: "+server.URL+"/v1\n  model: never-used-b77-synthetic\n  api_key_env: B77_SYNTHETIC_KEY\n"), 0600))
			must(os.WriteFile(filepath.Join(filepath.Dir(configPath), "keys.env"), []byte("B77_SYNTHETIC_KEY=TEST_ONLY_NEVER_SEND\n"), 0600))
			configBefore := b77Tree(t, filepath.Dir(configPath))
			t.Setenv("B77_SYNTHETIC_KEY", "TEST_ONLY_NEVER_FORWARD")
			api := desktop.NewAPI(app.Service{}, nil, nil)
			svc := desktop.NewService(api)
			t.Cleanup(func() { _ = api.Shutdown(time.Second) })
			if !svc.NativePersonalTodoReminderBackgroundWaitAvailable(ctx) {
				t.Fatal("native background unavailable")
			}
			d, err := app.SelectAssistant("organizer", "")
			must(err)
			todos := app.PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityTodo}
			reminders := app.PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityReminder}
			list, err := svc.ListPersonalTodosNative(ctx)
			must(err)
			due := time.Now().UTC().Add(7 * time.Second)
			add := app.NativeTodoAddRequest{BaseDigest: list.BaseDigest, Text: "完全合成待办：归还社区借书", DueAt: &due}
			ap, err := svc.PreviewPersonalTodoAddNative(ctx, add)
			if err != nil || ap.Status != "reviewable" || ap.CreatedAt == nil || ap.ValidUntil == nil {
				t.Fatal(ap, err)
			}
			ar, err := svc.ConfirmPersonalTodoAddNative(ctx, app.NativeTodoAddConfirmRequest{NativeTodoAddRequest: add, RecordID: ap.RecordID, CreatedAt: *ap.CreatedAt, ValidUntil: *ap.ValidUntil, ReviewDigest: ap.ReviewDigest})
			if err != nil || ar.Status != "applied" || ar.Record == nil {
				t.Fatal(ar, err)
			}
			originalTodo := *ar.Record
			list, err = svc.ListPersonalTodosNative(ctx)
			must(err)
			grantQ := app.NativeTodoReminderRequest{BaseDigest: list.BaseDigest, RecordID: originalTodo.ID, DurationHours: 1}
			grant, err := svc.PreviewPersonalTodoReminderNative(ctx, grantQ)
			if err != nil || grant.Status != "reviewable" || grant.CreatedAt == nil || grant.DueAt == nil || grant.Until == nil || grant.ValidUntil == nil {
				t.Fatal(grant, err)
			}
			original, err := svc.ConfirmPersonalTodoReminderNative(ctx, app.NativeTodoReminderConfirmRequest{NativeTodoReminderRequest: grantQ, MandateID: grant.MandateID, ReminderID: grant.ReminderID, RecordDigest: grant.RecordDigest, ReviewDigest: grant.ReviewDigest, CreatedAt: *grant.CreatedAt, DueAt: *grant.DueAt, Until: *grant.Until, ValidUntil: *grant.ValidUntil, AllowLocalReminder: true})
			if err != nil || original.State != "armed" || original.Revision != 1 || original.ReminderID != grant.ReminderID || original.RecordID != originalTodo.ID || original.DueAt == nil || !original.DueAt.Equal(due) {
				t.Fatal(original, err)
			}
			todoBefore, err := todos.All()
			must(err)
			remindRows := func(want int) []app.PersonalRecord {
				t.Helper()
				rows, err := reminders.All()
				must(err)
				if len(rows) != want {
					t.Fatal("unexpected actual reminder count", rows, want)
				}
				return rows
			}
			remindRows(0)
			initial := b77Tree(t, state)
			q3 := app.NativeTodoReminderWaitRequest{MandateID: original.MandateID, Revision: original.Revision, DurationMinutes: 1}
			old, err := svc.PreviewPersonalTodoReminderWaitNative(ctx, q3)
			if err != nil || old.Status != "reviewable" || old.CreatedAt == nil || old.Until == nil || old.ValidUntil == nil {
				t.Fatal(old, err)
			}
			preview, err := svc.PreviewPersonalTodoReminderBackgroundWaitNative(ctx, desktop.NativeTodoReminderBackgroundWaitRequest(q3))
			if err != nil || preview.Status != "reviewable" || preview.Mode != "background" || preview.CreatedAt == nil || preview.Until == nil || preview.ValidUntil == nil ||
				!contract.ValidEvidenceDigest(preview.ReviewDigest) || preview.ReviewDigest == old.ReviewDigest || preview.RecordID != original.RecordID || preview.ReminderID != original.ReminderID || preview.WaitID == old.WaitID {
				t.Fatal(preview, err)
			}
			q := desktop.NativeTodoReminderBackgroundWaitStartRequest{NativeTodoReminderBackgroundWaitRequest: desktop.NativeTodoReminderBackgroundWaitRequest(q3), WaitID: preview.WaitID, CreatedAt: *preview.CreatedAt, Until: *preview.Until, ValidUntil: *preview.ValidUntil, ReviewDigest: preview.ReviewDigest, Mode: "background", AllowBackgroundLocalReminder: true}
			key := desktop.NativeTodoReminderBackgroundWaitStatusRequest{MandateID: q.MandateID, Revision: q.Revision, WaitID: q.WaitID}
			readCold := func() app.NativeTodoReminderBackgroundWaitView {
				t.Helper()
				v, err := svc.ReadPersonalTodoReminderBackgroundWaitStatusNative(ctx, key)
				must(err)
				if v.MandateID != q.MandateID || v.Revision != q.Revision || v.WaitID != q.WaitID {
					t.Fatal("wrong original launch triple", v)
				}
				return v
			}
			absent := readCold()
			if absent.Status != "not_found" || absent.Result != nil || absent.ReviewDigest != "" {
				t.Fatal(absent)
			}
			for _, change := range []func(*desktop.NativeTodoReminderBackgroundWaitStartRequest){
				func(v *desktop.NativeTodoReminderBackgroundWaitStartRequest) { v.AllowBackgroundLocalReminder = false },
				func(v *desktop.NativeTodoReminderBackgroundWaitStartRequest) { v.Mode = "foreground" },
				func(v *desktop.NativeTodoReminderBackgroundWaitStartRequest) { v.ReviewDigest = old.ReviewDigest },
				func(v *desktop.NativeTodoReminderBackgroundWaitStartRequest) { v.Revision++ },
			} {
				bad := q
				change(&bad)
				if v, e := svc.StartPersonalTodoReminderBackgroundWaitNative(ctx, bad); e == nil {
					t.Fatal("invalid outer grant launched", v)
				}
			}
			if !reflect.DeepEqual(initial, b77Tree(t, state)) || len(b77Children(t, observer)) != 0 {
				t.Fatal("preview/denial created launch state")
			}
			// Direct forged child invocation of production parser before
			// any actual claim cannot publish nor infer outer authorization.
			childArgs := []string{app.NativeTodoReminderBackgroundChildFlag, q.MandateID, strconv.FormatUint(q.Revision, 10), q.WaitID, q.ReviewDigest, "sha256:" + strings.Repeat("f", 64)}
			processEnv := []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_STATE_HOME=" + home, "TZ=UTC"}
			forged := exec.CommandContext(ctx, exe, childArgs...)
			forged.Env = processEnv
			if raw, e := forged.CombinedOutput(); e == nil || len(raw) != 0 {
				t.Fatal("forged headless dispatch not denied", e)
			}
			if !reflect.DeepEqual(initial, b77Tree(t, state)) || readCold().Status != "not_found" {
				t.Fatal("unclaimed child mutated actual state")
			}
			forgedChildren := b77Children(t, observer)
			if len(forgedChildren) != 1 {
				t.Fatal("forged process fixture not observed")
			}
			forgeryExit := b77ReadJSON[b77ChildExit](t, filepath.Join(observer, fmt.Sprintf("exit-%d.json", forgedChildren[0].PID)))
			if forgeryExit.Code == 0 {
				t.Fatal("unclaimed child accepted")
			}

			// Register cleanup *before* actual launch. Even an assertion
			// failure before reading the observer cannot leave a fixture
			// process on the computer; the original finite due/window is
			// bounded but cleanup should still interrupt it.
			t.Cleanup(func() {
				paths, _ := filepath.Glob(filepath.Join(observer, "child-*.json"))
				for _, path := range paths {
					raw, e := os.ReadFile(path)
					var o b77ChildObservation
					if e == nil && json.Unmarshal(raw, &o) == nil && len(o.Args) == 6 &&
						reflect.DeepEqual(o.Args[:5], childArgs[:5]) && o.Args[5] != childArgs[5] &&
						b77OwnProcess(o, exe) {
						_ = b77OwnedKill(o, exe)
					}
				}
			})
			// Explicit real second process (the launcher) uses public Native
			// Start and closes its own Studio API. Production spawns the
			// same executable independently, then parent exits before due.
			payload, err := json.Marshal(q)
			must(err)
			parent := exec.CommandContext(ctx, exe, "-test.run=^TestNativeTodoReminderBackgroundProcessParentFixture$", "-test.count=1")
			parent.Env = append(append([]string{}, processEnv...), b77ParentMode+"=1", "B77_SYNTHETIC_KEY=TEST_PARENT_ONLY_MUST_NOT_FORWARD")
			parent.Stdin = bytes.NewReader(payload)
			if raw, e := parent.CombinedOutput(); e != nil {
				t.Fatalf("actual launcher parent failed: %v %s", e, raw)
			}
			parentReturned := time.Now().UTC()
			parentWitness := b77ReadJSON[b77ParentReceipt](t, filepath.Join(observer, "parent.json"))
			if parent.ProcessState == nil || !parent.ProcessState.Success() || !parentWitness.ExitedAt.Before(due) || !parentReturned.Before(due) || parentWitness.Receipt.Status != "launch_requested" {
				t.Fatal("launcher parent did not actually exit before original due")
			}
			remindRows(0)
			var launched b77ChildObservation
			b77Until(t, due.Add(-time.Second), func() bool {
				children := b77Children(t, observer)
				if len(children) > 2 {
					t.Fatal("production started extra OS child")
				}
				for _, o := range children {
					if o.PID != forgedChildren[0].PID {
						launched = o
					}
				}
				return launched.PID != 0 && readCold().Status == "wait_claimed"
			})
			leased := readCold()
			if leased.Status != "wait_claimed" || leased.Mode != "background" || leased.ReviewDigest != q.ReviewDigest || leased.RecordID != original.RecordID || leased.ReminderID != original.ReminderID ||
				leased.LaunchedAt == nil || leased.StartedAt == nil || leased.EndedAt != nil || leased.CheckAttempted != nil || leased.Result != nil ||
				!leased.StartedAt.Before(due) || !leased.DueAt.Equal(due) || !leased.Until.Equal(q.Until) {
				t.Fatal("durable child claim was mistaken for result/liveness", leased)
			}
			if len(launched.Args) != 6 || !reflect.DeepEqual(launched.Args[:5], childArgs[:5]) || !contract.ValidEvidenceDigest(launched.Args[5]) || launched.Args[5] == childArgs[5] || !b77OwnProcess(launched, exe) {
				t.Fatal("actual same-executable fixed child argv not observed")
			}
			for _, name := range launched.EnvNames {
				if name != "HOME" && name != "XDG_STATE_HOME" && name != "TZ" && name != "USERPROFILE" {
					t.Fatal("unexpected forwarded environment variable name", name)
				}
			}
			if slices.Contains(launched.EnvNames, b77ParentMode) || slices.Contains(launched.EnvNames, "B77_SYNTHETIC_KEY") {
				t.Fatal("parent-only test or credential env forwarded")
			}
			// Same old revision can never get a new foreground wait slot
			// after the explicit background claim, even if pre-reviewed.
			if v, e := svc.PreviewPersonalTodoReminderWaitNative(ctx, q3); e == nil {
				t.Fatal("foreground preview reused background slot", v)
			}
			oldStart := app.NativeTodoReminderWaitStartRequest{NativeTodoReminderWaitRequest: q3, WaitID: old.WaitID, CreatedAt: *old.CreatedAt, Until: *old.Until, ValidUntil: *old.ValidUntil, ReviewDigest: old.ReviewDigest, AllowLocalReminder: true}
			if v, e := svc.StartPersonalTodoReminderWaitNative(ctx, oldStart); e == nil {
				t.Fatal("old foreground proof accepted", v)
			}
			// Still before due, the separate old manual check is a truthful
			// no-op waiting observation; it is not an automatic reissue.
			beforeManual := b77Tree(t, state)
			manual, err := svc.CheckPersonalTodoReminderNative(ctx, app.NativeTodoReminderCheckRequest{MandateID: original.MandateID, Revision: original.Revision, AllowLocalReminder: true})
			if err != nil || manual.State != "armed" || manual.Revision != original.Revision || !reflect.DeepEqual(beforeManual, b77Tree(t, state)) {
				t.Fatal("old manual before-due semantics changed", manual, err)
			}
			remindRows(0)
			if v, e := svc.StartPersonalTodoReminderBackgroundWaitNative(ctx, q); e == nil {
				t.Fatal("same background proof rearmed", v)
			}
			if len(b77Children(t, observer)) != 2 {
				t.Fatal("duplicate spawn happened")
			}
			// The launcher has exited. The observed child is *the only*
			// remaining fixture process that may check this original grant.
			switch mode {
			case "actual_child_loss":
				must(b77OwnedKill(launched, exe))
				// Real time passes the original due while the claimed child is
				// dead; there is no automatic recovery or further dispatch.
				time.Sleep(time.Until(due.Add(100 * time.Millisecond)))
				if _, err := os.Stat(filepath.Join(observer, fmt.Sprintf("exit-%d.json", launched.PID))); !os.IsNotExist(err) {
					t.Fatal("killed child unexpectedly reported terminal exit", err)
				}
				cold := readCold()
				if cold.Status != "wait_claimed" || cold.EndedAt != nil || cold.CheckAttempted != nil || cold.Result != nil {
					t.Fatal("killed wait fabricated result/liveness", cold)
				}
				remindRows(0)
				if v, e := svc.StartPersonalTodoReminderBackgroundWaitNative(ctx, q); e == nil {
					t.Fatal("dead child's consumed proof rearmed", v)
				}
				if v, e := svc.PreviewPersonalTodoReminderBackgroundWaitNative(ctx, desktop.NativeTodoReminderBackgroundWaitRequest(q3)); e == nil {
					t.Fatal("dead child's slot permitted new automatic grant", v)
				}
			case "revoke_after_parent_exit":
				revoked, err := svc.ControlPersonalTodoReminderNative(ctx, app.NativeTodoReminderControlRequest{MandateID: original.MandateID, Revision: original.Revision, Action: "revoke"})
				if err != nil || revoked.State != "revoked" || revoked.Revision != original.Revision+1 {
					t.Fatal(revoked, err)
				}
				b77Until(t, due.Add(time.Second), func() bool {
					return readCold().Status == "ended"
				})
				cold := readCold()
				if cold.Reason != "mandate_changed" || cold.CheckAttempted == nil || *cold.CheckAttempted || cold.Result != nil {
					t.Fatal("revocation allowed actual reminder check", cold)
				}
				remindRows(0)
			case "completed_after_parent_exit":
				b77Until(t, due.Add(5*time.Second), func() bool { return readCold().Status == "ended" })
				cold := readCold()
				if cold.Reason != "created" || cold.CheckAttempted == nil || !*cold.CheckAttempted || cold.Result == nil || cold.Result.State != "created" || cold.Result.Revision != original.Revision+2 ||
					cold.Result.ReminderID != original.ReminderID || cold.Result.ReminderObservation != "found" || cold.EndedAt == nil || !cold.EndedAt.After(due) {
					t.Fatal("actual child failed to create original reminder after parent exit", cold)
				}
				rows := remindRows(1)
				if rows[0].ID != original.ReminderID || rows[0].Text != "请核对逾期待办 "+original.RecordID || rows[0].Closed != nil || !rows[0].Created.After(due) {
					t.Fatal("not exactly one original local reminder", rows)
				}
				actual, err := svc.ReadPersonalTodoReminderStatusNative(ctx, original.MandateID)
				if err != nil || !reflect.DeepEqual(*cold.Result, actual) {
					t.Fatal("durable original reminder state differs", actual, err)
				}
				coldAgain := readCold()
				if !reflect.DeepEqual(cold, coldAgain) {
					t.Fatal("original terminal cold differs")
				}
			}
			if mode != "actual_child_loss" {
				exitPath := filepath.Join(observer, fmt.Sprintf("exit-%d.json", launched.PID))
				b77Until(t, time.Now().Add(3*time.Second), func() bool { _, e := os.Stat(exitPath); return e == nil })
				exit := b77ReadJSON[b77ChildExit](t, exitPath)
				if exit.PID != launched.PID || exit.Code != 0 {
					t.Fatal("genuine headless child did not exit cleanly", exit)
				}
			}
			// Real direct repeated child execution with the exact observed
			// launch argv cannot consume the same launch again. It is explicit
			// negative test only, not an automatic retry.
			beforeRepeat := b77Tree(t, state)
			replay := exec.CommandContext(ctx, exe, launched.Args...)
			replay.Env = processEnv
			if raw, e := replay.CombinedOutput(); e == nil || len(raw) != 0 {
				t.Fatal("consumed child dispatch accepted again", e)
			}
			after := b77Tree(t, state)
			todoAfter, err := todos.All()
			must(err)
			if len(b77Children(t, observer)) != 3 || !reflect.DeepEqual(beforeRepeat, after) || !reflect.DeepEqual(todoBefore, todoAfter) || !reflect.DeepEqual(configBefore, b77Tree(t, filepath.Dir(configPath))) || requests.Load() != 0 {
				t.Fatal("replay, unrelated state/config, model or extra OS process changed")
			}
			if mode == "completed_after_parent_exit" {
				remindRows(1)
			} else {
				remindRows(0)
			}
			t.Logf("actual parent exited before due; real isolated same Studio test executable headless child %s; 1 original launch + 2 explicit denied dispatch fixtures, no model HTTP or retry", mode)
		})
	}
}
