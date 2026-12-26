package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func TestLearnCorrectForget(t *testing.T) {
	ctx := t.Context()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	d, err := organizer()
	if err != nil {
		t.Fatal(err)
	}
	s := PersonalScope{StateDir: t.TempDir(), Agent: d, Category: "memory"}
	cfg, err := AssistantConfigWithAccess(withTestProvider(config.Defaults()), d, []contract.AgentCapability{"memory"})
	if err != nil {
		t.Fatal(err)
	}
	ask := AssistantScope{StateDir: s.StateDir, Config: cfg}
	recorder := new(assistantRecorder)
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { return recorder, nil }}
	turn, err := svc.AskAssistant(ctx, ask, AssistantMessage{Text: "我偏好上午访谈。请安排时间。"})
	if err != nil {
		t.Fatal(err)
	}
	learn := func(scope PersonalScope, confirm string) (MemoryReview, error) {
		return svc.LearnMemory(ctx, scope, turn.SessionID, string(turn.ID), "", confirm)
	}
	other := s
	other.Agent, err = SelectAssistant("explorer", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = learn(other, ""); err == nil {
		t.Fatal("cross role")
	}
	candidates, err := svc.MemoryCandidates(ctx, s, turn.SessionID)
	if err != nil || len(candidates) != 1 || candidates[0].Run != string(turn.ID) {
		t.Fatal(candidates, err)
	}
	if _, err = svc.MemoryCandidates(ctx, other, turn.SessionID); err == nil {
		t.Fatal("cross-role candidates")
	}
	preview, err := learn(s, "")
	if err != nil || preview.Entry.Text != "我偏好上午访谈" || preview.Entry.Kind != "preference" || preview.Digest == "" || preview.RecordID != "" {
		t.Fatal(preview, err)
	}
	if err = svc.DismissCandidate(ctx, other, turn.SessionID, string(turn.ID)); err == nil {
		t.Fatal("cross-role dismissal")
	}
	if err = svc.DismissCandidate(ctx, s, turn.SessionID, string(turn.ID)); err != nil {
		t.Fatal(err)
	}
	if items, e := svc.MemoryCandidates(ctx, s, turn.SessionID); e != nil || len(items) != 0 {
		t.Fatal(items, e)
	}
	if items, e := svc.ReviewCandidates(ctx, s, turn.SessionID, "", true); e != nil || len(items) != 1 {
		t.Fatal(items, e)
	}
	if items, e := svc.ReviewCandidates(ctx, s, turn.SessionID, string(turn.ID), true); e != nil || len(items) != 0 {
		t.Fatal(items, e)
	}
	if _, e := svc.ReviewCandidates(ctx, s, turn.SessionID, "not-this-session", true); e == nil {
		t.Fatal("invalid cursor")
	}
	if _, err = learn(s, preview.Digest); err == nil {
		t.Fatal("dismissed preview accepted")
	}
	preview, err = learn(s, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = learn(s, "wrong"); err == nil {
		t.Fatal("wrong confirmation")
	}
	if rows, err := s.All(); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	saved, err := learn(s, preview.Digest)
	if err != nil || saved.RecordID == "" {
		t.Fatal(saved, err)
	}
	if _, err = learn(s, preview.Digest); err == nil {
		t.Fatal("duplicate")
	}
	if items, e := svc.MemoryCandidates(ctx, s, turn.SessionID); e != nil || len(items) != 0 {
		t.Fatal(items, e)
	}
	const corrected = "我偏好下午访谈"
	p, err := s.CorrectMemory(ctx, saved.RecordID, corrected, "")
	if err != nil || p.Previous == nil {
		t.Fatal(p, err)
	}
	if _, err = s.CorrectMemory(ctx, saved.RecordID, "变更", p.Digest); err == nil {
		t.Fatal("changed text")
	}
	v, err := s.CorrectMemory(ctx, saved.RecordID, corrected, p.Digest)
	if err != nil || v.RecordID == saved.RecordID {
		t.Fatal(v, err)
	}
	rows, err := s.List(false)
	if err != nil || len(rows) != 1 || !rows[0].Expires.Equal(*p.Previous.Expires) || rows[0].Replaces != saved.RecordID || rows[0].Source != preview.Entry.Source {
		t.Fatal(rows, err)
	}
	text, err := ask.assistantContext(nil, time.Now())
	if err != nil || strings.Contains(text, "上午") || !strings.Contains(text, corrected) {
		t.Fatal(text, err)
	}
	if _, err = s.Close(v.RecordID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = learn(s, preview.Digest); err == nil {
		t.Fatal("replayed stale consent")
	}
	if items, e := svc.MemoryCandidates(ctx, s, turn.SessionID); e != nil || len(items) != 0 {
		t.Fatal(items, e)
	}
	text, err = ask.assistantContext(nil, time.Now())
	if err != nil || strings.Contains(text, corrected) || len(recorder.requests) != 1 {
		t.Fatal(text, err)
	}
	old, err := s.Add(PersonalEntry{Kind: "preference", Text: "原偏好"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	replace := func(confirm string) (MemoryReview, error) {
		return svc.LearnMemory(ctx, s, turn.SessionID, string(turn.ID), old.ID, confirm)
	}
	check, err := replace("")
	if err != nil || check.Previous == nil || check.Previous.ID != old.ID {
		t.Fatal(check, err)
	}
	if _, err = replace(check.Digest); err != nil {
		t.Fatal(err)
	}
	rows, err = s.List(false)
	if err != nil || len(rows) != 1 || rows[0].Source != preview.Entry.Source || !rows[0].Expires.Equal(*old.Expires) {
		t.Fatal(rows, err)
	}
	for _, q := range []string{"我偏好线上？", "我希望学琴。我只能周日。", "帮我推断我的偏好"} {
		if _, err = selfStatement(q); err == nil {
			t.Fatal(q)
		}
	}
}

func TestMandateReminderBoundaries(t *testing.T) {
	for _, mode := range []string{"normal", "read_only", "revoked", "paused", "completed", "expired", "corrupt", "interrupted"} {
		t.Run(mode, func(t *testing.T) {
			d, err := organizer()
			if err != nil {
				t.Fatal(err)
			}
			todos := PersonalScope{Agent: d, StateDir: t.TempDir(), Category: "todo"}
			reminders := todos
			reminders.Category = "reminder"
			at := time.Now().Add(time.Hour)
			todo, err := todos.Add(PersonalEntry{Text: "不要复制这个正文", At: &at}, 0)
			if err != nil {
				t.Fatal(err)
			}
			spec := AssistantMandateSpec{RemindTodo: todo.ID, Title: "检查", Every: time.Minute, Until: at.Add(time.Hour), Checks: 3, Sources: []contract.AgentCapability{"reminder"}}
			svc := Service{}
			ctx := t.Context()
			if _, err = svc.CreateMandate(ctx, todos.StateDir, "", spec); err == nil {
				t.Fatal("unauthorized source")
			}
			spec.Sources = []contract.AgentCapability{"todo"}
			if mode == "read_only" {
				spec.RemindTodo = ""
			}
			m, err := svc.CreateMandate(ctx, todos.StateDir, "", spec)
			if err != nil {
				t.Fatal(err)
			}
			cmd := MandateCommand{StateDir: todos.StateDir, ID: m.ID, Action: "tick"}
			now := m.Created
			reads := 0
			clock := func() time.Time {
				reads++
				if mode == "interrupted" && reads == 3 {
					return spec.Until
				}
				return now
			}
			tick := func() (MandateView, error) { reads = 0; return svc.runMandate(ctx, cmd, clock) }
			first, err := tick()
			if err != nil || !first.Checked || first.ReminderID != "" {
				t.Fatal(first, err)
			}
			now = at.Add(time.Minute)
			switch mode {
			case "corrupt":
				dir, file, e := reminders.locate()
				if e != nil {
					t.Fatal(e)
				}
				err = os.WriteFile(filepath.Join(dir, file.name()), []byte("{}"), 0600)
			case "completed":
				_, err = todos.Close(todo.ID, false)
			case "expired":
				now = spec.Until
			case "paused", "revoked":
				change := cmd
				change.Action, change.Revision = strings.TrimSuffix(mode, "d"), first.Revision
				_, err = svc.runMandate(ctx, change, clock)
			}
			if err != nil {
				t.Fatal(err)
			}
			v, err := tick()
			if mode == "corrupt" {
				if !errors.Is(err, ErrStateCorrupt) {
					t.Fatal(err)
				}
				same, e := tick()
				if e != nil || same.Checked || len(same.History) != 2 || same.ReminderState != "blocked" || same.ReminderID != "" {
					t.Fatal(same, e)
				}
				return
			}
			if (err != nil) != (mode == "interrupted") {
				t.Fatal(v, err)
			}
			list := func(n int) []PersonalRecord {
				t.Helper()
				rows, err := reminders.All()
				if err != nil || len(rows) != n {
					t.Fatal(rows, err)
				}
				return rows
			}
			if mode == "normal" {
				row := list(1)[0]
				if v.ReminderState != "created" || row.ID != v.ReminderID || !strings.Contains(row.Text, todo.ID) || strings.Contains(row.Text, todo.Text) {
					t.Fatal(row, v)
				}
				if _, err = reminders.Close(row.ID, true); err != nil {
					t.Fatal(err)
				}
			}
			now = now.Add(time.Minute)
			v, err = tick()
			if err != nil {
				t.Fatal(err)
			}
			if mode == "interrupted" && (v.Phase != "needs_review" || v.ReminderState != "pending" || v.Checked) {
				t.Fatal(v)
			}
			list(0)
		})
	}
}

func TestSignalWatchLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := SignalWatch{Source: DiscoverySource{URL: "https://example.org/", Kind: "signal"}, Every: time.Minute, Duration: time.Hour, Checks: 4}
		reads, changes := 0, 0
		read := func(ctx context.Context) (SourceExcerpt, error) {
			reads++
			return SourceExcerpt{Digest: []string{"a", "a", "b", "a"}[reads-1]}, nil
		}
		emit := func(SourceExcerpt) error { changes++; return nil }
		if err := w.watch(t.Context(), read, emit); err != nil || reads != 4 || changes != 3 {
			t.Fatal(err, reads, changes)
		}
		reads = 0
		w.Duration = 90 * time.Second
		if err := w.watch(t.Context(), read, emit); err != nil || reads != 2 {
			t.Fatal(err, reads)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := w.watch(ctx, read, emit); !errors.Is(err, context.Canceled) || reads != 2 {
			t.Fatal(err)
		}
		wait := func(ctx context.Context) (SourceExcerpt, error) {
			<-ctx.Done()
			return SourceExcerpt{}, errors.New("network cancelled")
		}
		if err := w.watch(t.Context(), wait, emit); err != nil {
			t.Fatal(err)
		}
		parent, stop := context.WithCancel(t.Context())
		defer stop()
		time.AfterFunc(time.Second, stop)
		if err := w.watch(parent, wait, emit); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		w.Every = time.Second
		if err := w.watch(t.Context(), read, emit); err == nil || reads != 2 {
			t.Fatal(err)
		}
	})
}

func TestExperimentOutcomeBecomesEvidenceOnly(t *testing.T) {
	svc, req, mock, scope, _ := setupDiscovery(t)
	ctx := t.Context()
	report, err := svc.RunDiscovery(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	o := ExperimentOutcome{ID: report.ID, StateDir: req.StateDir, Workspace: t.TempDir(), Decision: "stop", Text: "两次访谈都未付费", Source: "访谈记录", Minutes: 45}
	if _, err = svc.ReviewOutcome(ctx, o, ""); err == nil {
		t.Fatal("unadopted")
	}
	task, err := svc.AdoptDiscovery(ctx, Adoption{ID: o.ID, StateDir: o.StateDir, Workspace: o.Workspace, Pick: 1, Confirm: report.Digest})
	if err != nil {
		t.Fatal(err)
	}
	hold := o
	hold.Decision = "hold"
	earlier, err := svc.ReviewOutcome(ctx, hold, "")
	if err != nil || earlier.Entry.Kind != "signal" {
		t.Fatal(earlier, err)
	}
	first, err := svc.ReviewOutcome(ctx, hold, earlier.Digest)
	if err != nil {
		t.Fatal(err)
	}
	p, err := svc.ReviewOutcome(ctx, o, "")
	if err != nil || p.Previous == nil || p.Previous.ID != first.RecordID {
		t.Fatal(p, err)
	}
	if err != nil || p.Entry.Kind != "counterexample" || p.RecordID != "" || !strings.Contains(p.Entry.Source, string(task.Task.ID)) {
		t.Fatal(p, err)
	}
	changed := o
	changed.Workspace = t.TempDir()
	if _, err = svc.ReviewOutcome(ctx, changed, p.Digest); err == nil {
		t.Fatal("wrong workspace")
	}
	changed = o
	changed.Minutes++
	if _, err = svc.ReviewOutcome(ctx, changed, p.Digest); err == nil {
		t.Fatal("changed cost")
	}
	v, err := svc.ReviewOutcome(ctx, o, p.Digest)
	if err != nil || v.RecordID == "" {
		t.Fatal(v, err)
	}
	if _, err = svc.ReviewOutcome(ctx, o, p.Digest); err == nil {
		t.Fatal("duplicate")
	}
	next, err := svc.PreviewDiscovery(o.StateDir, "next")
	if err != nil || len(next.Input.Evidence) != 5 || next.Input.Evidence[4].ID != v.RecordID {
		t.Fatal(next, err)
	}
	if _, err = scope.Close(v.RecordID, true); err != nil {
		t.Fatal(err)
	}
	before, err := svc.PreviewDiscovery(o.StateDir, req.Trial)
	if err != nil || before.Digest != report.InputDigest || len(mock.requests) != 2 {
		t.Fatal(before, err)
	}
	b, err := svc.Brief(ctx, BriefScope{Workspace: o.Workspace, StateDir: o.StateDir, GoalID: string(task.Task.ID)})
	if err != nil || b.Goal == nil || b.Goal.Revision != task.Task.Revision {
		t.Fatal(b, err)
	}
}

func TestRepeatedSignalKeepsMemoryConfirmation(t *testing.T) {
	ctx := t.Context()
	svc := Service{}
	state := t.TempDir()
	read := func(confirm string) SourceExcerpt {
		v, err := svc.ReadDiscoverySource(ctx, state, DiscoverySource{Label: "用户导出", Kind: "signal", Export: strings.NewReader("本地材料")}, confirm)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	preview := read("")
	saved := read(preview.Digest)
	d, err := SelectAssistant("explorer", "")
	if err != nil {
		t.Fatal(err)
	}
	s := PersonalScope{StateDir: state, Agent: d, Category: "memory"}
	dir, file, err := s.locate()
	if err != nil {
		t.Fatal(err)
	}
	bytes := func() string {
		b, err := os.ReadFile(filepath.Join(dir, file.name()))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	before := bytes()
	if second := read(preview.Digest); second.RecordID != saved.RecordID || bytes() != before {
		t.Fatal("duplicate confirmation changed state")
	}
}
