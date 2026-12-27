package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
)

// 测试只模拟后台已经取得变化摘要；持久委托和资料由原入口创建，核对使用公开 CLI。
func TestAssistantMandateReviewCLI(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	d, err := app.SelectAssistant("explorer", "")
	if err != nil {
		t.Fatal(err)
	}
	scope := app.PersonalScope{StateDir: state, Agent: d, Category: "memory"}
	add := func(entry app.PersonalEntry) app.PersonalRecord {
		t.Helper()
		v, err := scope.Add(entry, 24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	old := add(app.PersonalEntry{Kind: "signal", Source: "https://example.org/course", Text: "报名尚未开始"})
	intent := add(app.PersonalEntry{Kind: "intent", Text: "核实附近能否参加体验课"})
	constraint := add(app.PersonalEntry{Kind: "constraint", Text: "只用一个下午"})
	unselected := add(app.PersonalEntry{Kind: "background", Text: "未选择的背景资料"})
	m, err := (app.Service{}).TrackSignal(t.Context(), app.SignalRequest{
		StateDir: state, Title: "核对报名", RecordID: old.ID, URL: old.Source, Match: "报名",
		Every: time.Hour, Duration: 4 * time.Hour, Checks: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	entry := app.PersonalEntry{Kind: "signal", Source: old.Source, Text: "报名开始，须满足指定条件"}
	digest, err := canonicaljson.Fingerprint("explorer-source-v1-"+d.Fingerprint(), entry)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.BeginSignal(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = m.FinishSignal(personal.SignalChanged, digest); err != nil {
		t.Fatal(err)
	}
	name := m.ID + ".json"
	path := filepath.Join(state, "assistant-v1", name)
	envelope := struct {
		Version int              `json:"version"`
		Name    string           `json:"name"`
		Value   personal.Mandate `json:"value"`
		Digest  string           `json:"digest,omitempty"`
	}{Version: 1, Name: name, Value: m.Mandate}
	envelope.Digest, err = canonicaljson.Fingerprint("yifold-assistant-checkpoint-v1", envelope)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	newSignal := add(entry)

	stateSnapshot := func() map[string][32]byte {
		t.Helper()
		snap := map[string][32]byte{}
		err := filepath.WalkDir(state, func(path string, de fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if de.IsDir() {
				snap[path] = [32]byte{}
				return nil
			}
			raw, err := os.ReadFile(path)
			if err == nil {
				snap[path] = sha256.Sum256(raw)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	before := stateSnapshot()
	review := []string{"assistant", "mandate", "review", "--state-dir", state}
	parameters := []string{"--id", m.ID, "--revision", strconv.FormatUint(m.Revision, 10), "--intent", intent.ID, "--signal", newSignal.ID}
	run := func(want int, args ...string) string {
		t.Helper()
		var out, diag bytes.Buffer
		rc := Run(t.Context(), args, &out, &diag)
		if rc != want || rc != 0 && (out.Len() != 0 || diag.Len() == 0) || rc == 0 && diag.Len() != 0 {
			t.Fatalf("code=%d want=%d stdout=%q stderr=%q", rc, want, out.String(), diag.String())
		}
		if strings.Contains(out.String()+diag.String(), unselected.Text) {
			t.Fatal("泄露了未选择的记录")
		}
		return out.String()
	}
	verify := func(want int, params ...string) string {
		return run(want, append(append([]string{}, review...), params...)...)
	}
	help := run(ExitOK, "assistant", "mandate", "--help")
	if !strings.Contains(help, "mandate review --id") || !strings.Contains(help, "[--constraint") {
		t.Fatal("缺少命令帮助")
	}
	with := append(append([]string{}, parameters...), "--constraint", constraint.ID)
	for _, args := range [][]string{parameters, with} {
		s := verify(ExitOK, append(append([]string{}, args...), "--json")...)
		var v app.SignalReview
		if strings.Count(s, "\n") != 1 || !strings.HasSuffix(s, "\n") || json.Unmarshal([]byte(s), &v) != nil {
			t.Fatalf("不是单条 NDJSON：%q", s)
		}
		if v.ID != m.ID || v.Revision != m.Revision || v.AgentDigest != d.Fingerprint() || v.Intent.ID != intent.ID || v.Original.ID != old.ID || v.Signal.ID != newSignal.ID || v.Signal.Text != entry.Text || v.Signal.Source != old.Source || v.Change.Signal != personal.SignalChanged || v.Change.Digest != digest || v.BaselineDigest != m.Spec.Signal.Baseline || v.NextCheck == "" || v.Assessment != "insufficient_evidence" {
			t.Fatalf("错误的核对结果：%+v", v)
		}
		if len(args) == len(parameters) {
			if v.Constraint != nil || strings.Contains(s, constraint.Text) || strings.Contains(s, `"constraint":`) {
				t.Fatal("未选择约束却被输出")
			}
		} else if v.Constraint == nil || v.Constraint.ID != constraint.ID || v.Constraint.Text != constraint.Text {
			t.Fatal("约束不匹配")
		}
	}
	plain := verify(ExitOK, with...)
	for _, fact := range []string{m.ID, intent.Text, constraint.Text, old.Text, newSignal.Text, old.Source, digest, m.Spec.Signal.Baseline, m.History[0].At.Format(time.RFC3339), "下一步"} {
		if !strings.Contains(plain, fact) {
			t.Fatalf("文本输出缺少 %q", fact)
		}
	}
	verify(ExitUsage, "--id", m.ID, "--revision", "1", "--intent", intent.ID)
	verify(ExitUsage, append(append([]string{}, parameters...), "--allow", "memory")...)
	verify(ExitUsage, append(append([]string{}, parameters...), "--confirm", digest)...)
	stale := append([]string{}, parameters...)
	stale[3] = strconv.FormatUint(m.Revision-1, 10)
	verify(ExitFailed, append(stale, "--json")...)
	wrong := append([]string{}, parameters...)
	wrong[7] = old.ID
	verify(ExitFailed, append(wrong, "--json")...)
	if !reflect.DeepEqual(before, stateSnapshot()) {
		t.Fatal("只读核对改变了状态目录或记录")
	}

	t.Run("decision", func(t *testing.T) {
		decision := []string{"assistant", "mandate", "decide", "--state-dir", state}
		status := []string{"assistant", "mandate", "decision-status", "--state-dir", state}
		selected := append(append([]string{}, with...), "--json")
		arguments := func(base []string, extra ...string) []string {
			return append(append(append([]string{}, base...), selected...), extra...)
		}
		checkNoDisclosure := func(s string) {
			t.Helper()
			for _, secret := range []string{old.Text, newSignal.Text, old.Source, intent.Text, constraint.Text, unselected.Text, d.Fingerprint()} {
				if strings.Contains(s, secret) {
					t.Fatalf("决定输出泄露非必要资料：%q", secret)
				}
			}
		}
		decode := func(s string, v any) {
			t.Helper()
			checkNoDisclosure(s)
			if strings.Count(s, "\n") != 1 || !strings.HasSuffix(s, "\n") || json.Unmarshal([]byte(s), v) != nil {
				t.Fatalf("不是单条 NDJSON：%q", s)
			}
		}
		getStatus := func(wantState, choice string, version uint64, until time.Time) {
			t.Helper()
			var v app.SignalDecisionStatus
			decode(run(ExitOK, arguments(status)...), &v)
			if v.State != wantState || v.Choice != choice || v.Version != version || !v.Until.Equal(until) {
				t.Fatalf("错误的决定状态：%+v", v)
			}
		}
		invalid := func(args ...string) {
			t.Helper()
			var out, diag bytes.Buffer
			code := Run(t.Context(), args, &out, &diag)
			if code != ExitUsage && code != ExitFailed || out.Len() != 0 || diag.Len() == 0 {
				t.Fatalf("拒绝路径退出码=%d stdout=%q stderr=%q", code, out.String(), diag.String())
			}
			checkNoDisclosure(diag.String())
		}
		if !strings.Contains(help, "mandate decide --id") || !strings.Contains(help, "mandate decision-status --id") {
			t.Fatal("缺少决定命令帮助")
		}
		until := time.Now().UTC().Add(45 * time.Minute).Truncate(time.Second)
		first := []string{"--choice", "irrelevant", "--until", until.Format(time.RFC3339)}
		getStatus("missing", "", 0, time.Time{})
		var p app.SignalDecisionPreview
		decode(run(ExitOK, arguments(decision, first...)...), &p)
		if p.ID != m.ID || p.Revision != m.Revision || p.IntentID != intent.ID || p.SignalID != newSignal.ID || p.ConstraintID != constraint.ID || p.Choice != "irrelevant" || !p.Until.Equal(until) || p.Version != 1 || p.Digest == "" || p.Saved {
			t.Fatalf("决定预览错误：%+v", p)
		}
		plainArgs := append(append([]string{}, decision...), with...)
		plain := run(ExitOK, append(plainArgs, first...)...)
		checkNoDisclosure(plain)
		if !strings.Contains(plain, p.Digest) {
			t.Fatal("文本预览缺少确认摘要")
		}
		invalid(arguments(decision, "--choice", "execute", "--until", until.Format(time.RFC3339))...)
		invalid(arguments(decision, "--choice", "defer", "--until", "tomorrow")...)
		invalid(arguments(decision, "--choice", "defer")...)
		invalid(arguments(decision, "--choice", "withdraw", "--until", until.Format(time.RFC3339))...)
		invalid(arguments(decision, append(append([]string{}, first...), "--version", "1")...)...)
		invalid(arguments(decision, append(append([]string{}, first...), "--confirm", digest)...)...)
		invalid(arguments(decision, append(append([]string{}, first...), "--role", "organizer")...)...)
		invalid(arguments(status, "--choice", "irrelevant")...)
		invalid(arguments(status, "--confirm", p.Digest)...)
		invalid(arguments(status, "--version", "0")...)
		getStatus("missing", "", 0, time.Time{})
		if !reflect.DeepEqual(before, stateSnapshot()) {
			t.Fatal("预览、状态或拒绝路径改变了状态目录或记录")
		}
		var saved app.SignalDecisionPreview
		one := append(append([]string{}, first...), "--version", "0", "--confirm", p.Digest)
		decode(run(ExitOK, arguments(decision, one...)...), &saved)
		if !saved.Saved || saved.Digest != p.Digest || saved.Version != 1 || saved.Choice != p.Choice {
			t.Fatalf("写入回执错误：%+v", saved)
		}
		getStatus("active", "irrelevant", 1, until)
		invalid(arguments(decision, one...)...)
		second := []string{"--choice", "defer", "--until", until.Format(time.RFC3339), "--version", "1"}
		decode(run(ExitOK, arguments(decision, second...)...), &p)
		if p.Saved || p.Version != 2 || p.Digest == saved.Digest || p.Choice != "defer" {
			t.Fatalf("更正预览错误：%+v", p)
		}
		decode(run(ExitOK, arguments(decision, append(second, "--confirm", p.Digest)...)...), &saved)
		if !saved.Saved || saved.Version != 2 {
			t.Fatalf("更正回执错误：%+v", saved)
		}
		getStatus("active", "defer", 2, until)
		withdraw := []string{"--choice", "withdraw", "--version", "2"}
		decode(run(ExitOK, arguments(decision, withdraw...)...), &p)
		if p.Saved || p.Version != 3 || p.Choice != "withdraw" || !p.Until.IsZero() {
			t.Fatalf("撤回预览错误：%+v", p)
		}
		decode(run(ExitOK, arguments(decision, append(withdraw, "--confirm", p.Digest)...)...), &saved)
		if !saved.Saved || saved.Version != 3 {
			t.Fatalf("撤回回执错误：%+v", saved)
		}
		getStatus("withdrawn", "", 3, time.Time{})
		invalid(arguments(decision, one...)...)
		after := stateSnapshot()
		newFile := filepath.Join(state, "assistant-v1", "signal-decisions-"+m.ID+".json")
		if _, ok := after[newFile]; !ok {
			t.Fatal("缺少持久决定记录")
		}
		delete(after, newFile)
		if !reflect.DeepEqual(before, after) {
			t.Fatal("决定操作改变了委托、角色资料或其他状态")
		}

		t.Run("follow-up", func(t *testing.T) {
			if !strings.Contains(help, "mandate follow-up --id") || !strings.Contains(help, "mandate follow-up-status --id") {
				t.Fatal("缺少跟进指令帮助")
			}
			follow := []string{"assistant", "mandate", "follow-up", "--state-dir", state}
			due := time.Now().Add(20 * time.Minute).UTC().Truncate(time.Second)
			todoText := "人工核实体验课条件，不报名、不付费"
			fields := []string{"--version", "4", "--text", todoText, "--due", due.Format(time.RFC3339)}
			invalid(arguments(follow, fields...)...)
			choice := []string{"--choice", "follow_up", "--until", until.Format(time.RFC3339), "--version", "3"}
			decode(run(ExitOK, arguments(decision, choice...)...), &p)
			decode(run(ExitOK, arguments(decision, append(choice, "--confirm", p.Digest)...)...), &saved)
			if !saved.Saved || saved.Version != 4 || saved.Choice != "follow_up" {
				t.Fatal(saved)
			}
			getStatus("active", "follow_up", 4, until)
			organizer, err := app.SelectAssistant("organizer", "")
			if err != nil {
				t.Fatal(err)
			}
			todos := app.PersonalScope{StateDir: state, Agent: organizer, Category: "todo"}
			if rows, err := todos.All(); err != nil || len(rows) != 0 {
				t.Fatal("决定不得自动创建待办", rows, err)
			}
			before := stateSnapshot()
			var candidate app.SignalFollowupView
			decode(run(ExitOK, arguments(follow, fields...)...), &candidate)
			if candidate.State != "preview" || candidate.Digest == "" || candidate.ID == "" || candidate.Text != todoText || candidate.DecisionVersion != 4 || candidate.TodoID != "" || !candidate.Due.Equal(due) {
				t.Fatal(candidate)
			}
			plain := run(ExitOK, append(append(append([]string{}, follow...), with...), fields...)...)
			checkNoDisclosure(plain)
			if !strings.Contains(plain, candidate.Digest) || !strings.Contains(plain, todoText) {
				t.Fatal("文本候选缺少明确文字或确认摘要")
			}
			invalid(arguments(follow, "--text", todoText, "--due", due.Format(time.RFC3339))...)
			invalid(arguments(follow, "--version", "4", "--text", todoText, "--due", "tomorrow")...)
			invalid(arguments(follow, append(append([]string{}, fields...), "--workspace", t.TempDir())...)...)
			invalid(arguments(follow, append(append([]string{}, fields...), "--confirm", saved.Digest)...)...)
			wrongFields := append([]string{}, fields...)
			wrongFields[3] = "不同待办"
			invalid(arguments(follow, append(wrongFields, "--confirm", candidate.Digest)...)...)
			if !reflect.DeepEqual(before, stateSnapshot()) {
				t.Fatal("预览或拒绝路径改变状态")
			}
			confirm := arguments(follow, append(fields, "--confirm", candidate.Digest)...)
			var created app.SignalFollowupView
			decode(run(ExitOK, confirm...), &created)
			if created.State != "created" || created.TodoID == "" || created.ID != candidate.ID || created.Digest != candidate.Digest || created.TodoStatus != "open" {
				t.Fatal(created)
			}
			statusArgs := []string{"assistant", "mandate", "follow-up-status", "--state-dir", state, "--id", created.ID}
			var cold app.SignalFollowupView
			decode(run(ExitOK, append(append([]string{}, statusArgs...), "--json")...), &cold)
			if cold.State != "created" || cold.ID != created.ID || cold.TodoID != created.TodoID || cold.Digest != created.Digest || cold.TodoStatus != "open" || cold.Text != "" || cold.DecisionVersion != 4 || !cold.Due.Equal(due) {
				t.Fatal(cold)
			}
			plain = run(ExitOK, statusArgs...)
			checkNoDisclosure(plain)
			if strings.Contains(plain, todoText) || !strings.Contains(plain, created.TodoID) {
				t.Fatal("冷读状态应提供待办编号而非正文")
			}
			after := stateSnapshot()
			invalid(confirm...)
			invalid(append(append([]string{}, statusArgs...), "--text", todoText)...)
			if !reflect.DeepEqual(after, stateSnapshot()) {
				t.Fatal("状态查询或重放改变持久事实")
			}
			rows, err := todos.All()
			if err != nil || len(rows) != 1 || rows[0].ID != created.TodoID || rows[0].Text != todoText || rows[0].At == nil || !rows[0].At.Equal(due) {
				t.Fatal("CLI 未得到唯一确切待办", rows, err)
			}
		})
	})
}
