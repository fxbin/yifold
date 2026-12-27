package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativeTodoReminderBackgroundWaitHistoryBeforeDisk(t *testing.T) {
	home := temporarySignalHome(t)
	var calls atomic.Int32
	svc := nativeSignalTestBridge(t, &calls)
	ctx := t.Context()
	id := "mandate_1_" + strings.Repeat("a", 22)
	if !svc.NativePersonalTodoReminderBackgroundWaitAvailable(ctx) {
		bad := filepath.Join(home, "not-directory")
		if e := os.WriteFile(bad, []byte("isolated fixture"), 0600); e != nil {
			t.Fatal(e)
		}
		for _, k := range signalTestHomeKeys {
			t.Setenv(k, bad)
		}
		before := nativeSignalTree(t, home)
		v, e := svc.ListPersonalTodoReminderBackgroundWaitHistoryNative(ctx, id)
		if e == nil || !strings.Contains(e.Error(), "原生") || !reflect.DeepEqual(v, app.NativeTodoReminderBackgroundWaitHistory{}) || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
			t.Fatal(v, e)
		}
		return
	}
	before := nativeSignalTree(t, home)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for _, bad := range []string{"", "../outside", "wait_1_" + strings.Repeat("a", 22), "mandate_1_" + strings.Repeat("a", 23)} {
		if v, e := svc.ListPersonalTodoReminderBackgroundWaitHistoryNative(ctx, bad); e == nil || !reflect.DeepEqual(v, app.NativeTodoReminderBackgroundWaitHistory{}) {
			t.Fatal(v, e)
		}
	}
	if _, e := svc.ListPersonalTodoReminderBackgroundWaitHistoryNative(cancelled, id); e == nil {
		t.Fatal("cancelled context used disk")
	}
	v, e := svc.ListPersonalTodoReminderBackgroundWaitHistoryNative(ctx, id)
	if e != nil || v.MandateID != id || v.Coverage != "complete" || v.Items == nil || len(v.Items) != 0 || v.Gaps == nil || len(v.Gaps) != 0 || calls.Load() != 0 || !reflect.DeepEqual(before, nativeSignalTree(t, home)) {
		t.Fatal(v, e)
	}
	if !nativeTodoReminderBackgroundShape(v, []string{"mandate_id", "coverage", "items", "gaps"}) {
		t.Fatal("history wire shape", v)
	}
	root := filepath.Join(app.DefaultStateDir(), "assistant-v1")
	rel, e := filepath.Rel(home, root)
	if e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatal("fixture escaped", rel, e)
	}
	if e = os.MkdirAll(root, 0700); e != nil {
		t.Fatal(e)
	}
	other := "mandate_2_" + strings.Repeat("b", 22)
	if e = os.WriteFile(filepath.Join(root, "native-todo-reminder-background-launch-"+other+"-r1.json"), []byte("SYNTHETIC_OTHER_PRIVATE_BODY"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "native-todo-reminder-background-launch-"+id+"-r1.json"), []byte("SYNTHETIC_SELECTED_BROKEN_BODY"), 0600); e != nil {
		t.Fatal(e)
	}
	frozen := nativeSignalTree(t, home)
	v, e = svc.ListPersonalTodoReminderBackgroundWaitHistoryNative(ctx, id)
	if e != nil || v.Coverage != "partial" || len(v.Items) != 0 || len(v.Gaps) == 0 || calls.Load() != 0 || !reflect.DeepEqual(frozen, nativeSignalTree(t, home)) {
		t.Fatal(v, e)
	}
	wire, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{other, home, "SYNTHETIC", "review_digest", "launch_digest", "root_identity", "owner", "running", "provider_id"} {
		if strings.Contains(string(wire), s) {
			t.Fatal("泄漏不属于原索引的字段", s)
		}
	}
}

func TestNativeTodoReminderBackgroundWaitHistoryResponseGuard(t *testing.T) {
	id := "mandate_1_" + strings.Repeat("a", 22)
	now := time.Date(2030, 1, 1, 10, 0, 0, 123, time.UTC)
	a := app.NativeTodoReminderBackgroundWaitHistoryItem{Revision: 1, WaitID: "wait_1_" + strings.Repeat("a", 22), LaunchedAt: now, Until: now.Add(time.Hour), Status: "launch_reserved"}
	b := a
	b.Revision, b.WaitID = 3, "wait_1_"+strings.Repeat("b", 22)
	valid := app.NativeTodoReminderBackgroundWaitHistory{MandateID: id, Coverage: "complete", Items: []app.NativeTodoReminderBackgroundWaitHistoryItem{a, b}, Gaps: []string{}}
	if !nativeTodoReminderBackgroundHistoryOK(valid, id) {
		t.Fatal("legitimate tied timestamps rejected")
	}
	for name, edit := range map[string]func(*app.NativeTodoReminderBackgroundWaitHistory){
		"wrong-original": func(v *app.NativeTodoReminderBackgroundWaitHistory) {
			v.MandateID = "mandate_2_" + strings.Repeat("b", 22)
		},
		"null-items":    func(v *app.NativeTodoReminderBackgroundWaitHistory) { v.Items = nil },
		"null-gaps":     func(v *app.NativeTodoReminderBackgroundWaitHistory) { v.Gaps = nil },
		"live":          func(v *app.NativeTodoReminderBackgroundWaitHistory) { v.Items[0].Status = "running" },
		"same-revision": func(v *app.NativeTodoReminderBackgroundWaitHistory) { v.Items[1].Revision = v.Items[0].Revision },
		"same-id":       func(v *app.NativeTodoReminderBackgroundWaitHistory) { v.Items[1].WaitID = v.Items[0].WaitID },
		"out-of-order":  func(v *app.NativeTodoReminderBackgroundWaitHistory) { v.Items[0], v.Items[1] = v.Items[1], v.Items[0] },
		"unknown-gap": func(v *app.NativeTodoReminderBackgroundWaitHistory) {
			v.Coverage = "partial"
			v.Gaps = []string{"guess"}
		},
		"duplicate-gap": func(v *app.NativeTodoReminderBackgroundWaitHistory) {
			v.Coverage = "partial"
			v.Gaps = []string{"changed", "changed"}
		},
		"unavailable-rows": func(v *app.NativeTodoReminderBackgroundWaitHistory) {
			v.Coverage = "unavailable"
			v.Gaps = []string{"root_unavailable"}
		},
		"invalid-time": func(v *app.NativeTodoReminderBackgroundWaitHistory) { v.Items[0].Until = v.Items[0].LaunchedAt },
		"more-than-24h": func(v *app.NativeTodoReminderBackgroundWaitHistory) {
			v.Items[0].Until = v.Items[0].LaunchedAt.Add(24*time.Hour + time.Nanosecond)
		},
	} {
		t.Run(name, func(t *testing.T) {
			v := valid
			v.Items = append([]app.NativeTodoReminderBackgroundWaitHistoryItem{}, valid.Items...)
			edit(&v)
			if nativeTodoReminderBackgroundHistoryOK(v, id) {
				t.Fatal("不安全历史获准")
			}
		})
	}
}
