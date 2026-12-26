// [INPUT]: 公开 CLI 命令、隔离资料和无模型环境。
// [OUTPUT]: 验证缺口报告、限定范围、修订拒绝和撤销后的零检查。
// [POS]: 只通过根命令核对 NDJSON 与公开退出码。

package cli

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func TestAssistantContinuityCommands(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	run := func(code int, args ...string) string {
		t.Helper()
		var out, diag bytes.Buffer
		actual := Run(t.Context(), append(append([]string{"assistant"}, args...), "--state-dir", state, "--json"), &out, &diag)
		if actual != code || code != 0 && out.Len() != 0 || code == 0 && (!json.Valid(out.Bytes()) || strings.Count(out.String(), "\n") != 1) {
			t.Fatalf("exit %d stdout=%s stderr=%s", actual, out.String(), diag.String())
		}
		return out.String()
	}
	preview := run(ExitOK, "discover", "preview")
	if !strings.Contains(preview, `"missing":["intent","constraint","case","signal","counterexample"]`) {
		t.Fatal(preview)
	}
	run(ExitUsage, "discover", "run", "--confirm", "missing")
	run(ExitUsage, "mandate", "revoke", "--id", "id")
	brief := run(ExitOK, "brief", "--allow", "todo")
	if !strings.Contains(brief, `"status":"unknown"`) || strings.Count(brief, "not_requested") != 2 {
		t.Fatal(brief)
	}
	run(ExitOK, "todo", "add", "--text", "访谈")
	var m app.MandateView
	if err := json.Unmarshal([]byte(run(ExitOK, "mandate", "create", "--title", "工作", "--allow", "todo", "--every", "24h", "--checks", "7", "--for", "168h")), &m); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(run(ExitOK, "mandate", "tick", "--id", m.ID), "访谈") {
		t.Fatal("missing change")
	}
	run(ExitFailed, "mandate", "pause", "--id", m.ID, "--revision", strconv.FormatUint(m.Revision, 10))
	run(ExitOK, "mandate", "revoke", "--id", m.ID, "--revision", "2")
	if got := run(ExitOK, "mandate", "tick", "--id", m.ID); !strings.Contains(got, `"phase":"revoked"`) || strings.Contains(got, "访谈") {
		t.Fatal(got)
	}
}

func TestAssistantConfirmedActionsCLI(t *testing.T) {
	state := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	run := func(want int, result any, args ...string) {
		t.Helper()
		var out, diag bytes.Buffer
		argv := append([]string{"assistant"}, args...)
		argv = append(argv, "--state-dir", state, "--json")
		code := Run(t.Context(), argv, &out, &diag)
		if code != want || code != 0 && out.Len() != 0 {
			t.Fatal(args, code, diag.String())
		}
		if result != nil && json.Unmarshal(out.Bytes(), result) != nil {
			t.Fatal(args, out.String())
		}
	}
	var item struct {
		ID string `json:"id"`
	}
	run(ExitOK, &item, "memory", "add", "--text", "上午")
	var draft app.MemoryReview
	run(ExitOK, &draft, "memory", "correct", "--id", item.ID, "--text", "下午")
	if draft.Digest == "" || draft.RecordID != "" || draft.Previous == nil || draft.Previous.Text != "上午" {
		t.Fatal(draft)
	}
	var saved app.MemoryReview
	run(ExitOK, &saved, "memory", "correct", "--id", item.ID, "--text", "下午", "--confirm", draft.Digest)
	if saved.RecordID == "" || saved.Entry.Text != "下午" {
		t.Fatal(saved)
	}
	run(ExitUsage, nil, "memory", "learn", "--session", "x")
	run(ExitUsage, nil, "todo", "learn", "--session", "x", "--run", "x")
	run(ExitUsage, nil, "discover", "watch", "--stdin")
	run(ExitUsage, nil, "discover", "watch", "--confirm", "x")
	run(ExitUsage, nil, "discover", "outcome", "--decision", "stop")
	run(ExitOK, &item, "todo", "add", "--text", "回访", "--at", time.Now().Add(-time.Hour).Format(time.RFC3339))
	var m app.MandateView
	run(ExitOK, &m, "mandate", "create", "--title", "回访", "--allow", "todo", "--every", "1h", "--for", "2h", "--checks", "2", "--remind-todo", item.ID)
	var v app.MandateView
	run(ExitOK, &v, "mandate", "tick", "--id", m.ID)
	var reminders []app.PersonalRecord
	run(ExitOK, &reminders, "reminder", "list")
	if v.ReminderState != "created" || len(reminders) != 1 || reminders[0].ID != v.ReminderID {
		t.Fatal(v, reminders)
	}
	run(ExitOK, nil, "reminder", "dismiss", "--id", v.ReminderID)
	run(ExitOK, &reminders, "today")
	for _, r := range reminders {
		if r.ID == v.ReminderID {
			t.Fatal("dismissed reminder still visible")
		}
	}
}

func TestPublicSignalCommandsOffline(t *testing.T) {
	state := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	run := func(want int, result any, args ...string) {
		t.Helper()
		var out, diag bytes.Buffer
		code := Run(t.Context(), append(append([]string{"assistant"}, args...), "--state-dir", state, "--json"), &out, &diag)
		if code != want || code != 0 && out.Len() != 0 {
			t.Fatal(args, code, diag.String())
		}
		if result != nil && json.Unmarshal(out.Bytes(), result) != nil {
			t.Fatal(args, out.String())
		}
	}
	var item struct {
		ID string `json:"id"`
	}
	run(ExitOK, &item, "memory", "add", "--agent", "explorer", "--kind", "signal", "--text", "开始报名", "--source", "https://example.org/course")
	args := []string{"mandate", "track", "--title", "课程", "--signal", item.ID, "--url", "https://example.org/course", "--every", "1h", "--for", "8h", "--checks", "8"}
	run(ExitUsage, nil, append(args, "--allow", "todo")...)
	run(ExitUsage, nil, "mandate", "ack", "--id", "x", "--revision", "1")
	var m app.MandateView
	run(ExitOK, &m, args...)
	if m.Spec.Signal == nil || m.Spec.Signal.RecordID != item.ID || len(m.History) != 0 {
		t.Fatal(m)
	}
	var alerts []app.AttentionItem
	run(ExitOK, &alerts, "mandate", "inbox")
	if len(alerts) != 1 || alerts[0].ID != m.ID {
		t.Fatal(alerts)
	}
	run(ExitOK, nil, "memory", "forget", "--agent", "explorer", "--id", item.ID)
	var result app.MandateView
	run(ExitOK, &result, "mandate", "tick", "--id", m.ID)
	if result.Phase != "source_lost" || result.Excerpt != nil {
		t.Fatal(result)
	}
	run(ExitOK, nil, "mandate", "revoke", "--id", m.ID, "--revision", "2")
	run(ExitOK, &alerts, "mandate", "inbox")
	if len(alerts) != 0 {
		t.Fatal(alerts)
	}
}
