package app

import (
	"context"
	"crypto/sha256"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
)

func TestExperimentOutcomeStatusLocalProjection(t *testing.T) {
	svc, req, model, scope, _ := setupDiscovery(t)
	ctx := t.Context()
	report, err := svc.RunDiscovery(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	if _, err = svc.ExperimentOutcomeStatus(ctx, req.StateDir, workspace, report.ID); err == nil {
		t.Fatal("unadopted status")
	}
	adoption, err := svc.AdoptDiscovery(ctx, Adoption{ID: report.ID, StateDir: req.StateDir, Workspace: workspace, Pick: 1, Confirm: report.Digest})
	if err != nil {
		t.Fatal(err)
	}
	taskScope := TaskScope{StateDir: req.StateDir, Workspace: workspace, Config: config.Defaults()}
	beforeTask, err := svc.GetTask(ctx, taskScope, adoption.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() map[string][32]byte {
		t.Helper()
		out := map[string][32]byte{}
		for _, root := range []string{workspace, req.StateDir} {
			err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					out[path] = [32]byte{}
					return nil
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				out[path] = sha256.Sum256(data)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	status := func(state string) ExperimentOutcomeView {
		t.Helper()
		before := snapshot()
		v, err := (Service{}).ExperimentOutcomeStatus(ctx, req.StateDir, workspace, report.ID)
		if err != nil || v.StudyID != report.ID || v.Pick != 1 || v.TaskID != adoption.Task.ID || v.TaskRevision != beforeTask.Revision || v.TaskState != string(beforeTask.State) || v.ReportState != state || v.ReportAuthority != "user_reported_unverified" || (v.Report != nil) != (state == "reported") {
			t.Fatal(v, err)
		}
		if !reflect.DeepEqual(before, snapshot()) || len(model.requests) != 2 {
			t.Fatal("status caused side effect")
		}
		return v
	}
	status("no_current_report")
	o := ExperimentOutcome{ID: report.ID, StateDir: req.StateDir, Workspace: workspace, Decision: "continue", Text: "模拟访谈有询问，尚未付款", Source: "模拟访谈 #1", Minutes: 15}
	preview, err := svc.ReviewOutcome(ctx, o, "")
	if err != nil {
		t.Fatal(err)
	}
	status("no_current_report")
	// Similar sources and roles cannot be taken as the exact selected study.
	if _, err = scope.Add(PersonalEntry{Kind: "signal", Text: "不属于本实验", Source: preview.Entry.Source + " other"}, 0); err != nil {
		t.Fatal(err)
	}
	other, err := SelectAssistant("organizer", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = (PersonalScope{StateDir: req.StateDir, Agent: other, Category: "memory"}).Add(PersonalEntry{Kind: "signal", Text: "另一角色", Source: preview.Entry.Source}, 0); err != nil {
		t.Fatal(err)
	}
	// Adding a record invalidates any earlier preview; obtain a fresh one.
	preview, err = svc.ReviewOutcome(ctx, o, "")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := svc.ReviewOutcome(ctx, o, preview.Digest)
	if err != nil {
		t.Fatal(err)
	}
	v := status("reported")
	if v.Report.ID != saved.RecordID || v.Report.Kind != "signal" || v.Report.Text != preview.Entry.Text {
		t.Fatal(v)
	}
	o.Decision = "stop"
	o.Text = "模拟访谈无试用承诺，零成交"
	stopped, err := svc.ReviewOutcome(ctx, o, "")
	if err != nil {
		t.Fatal(err)
	}
	stopped, err = svc.ReviewOutcome(ctx, o, stopped.Digest)
	if err != nil {
		t.Fatal(err)
	}
	v = status("reported")
	if v.Report.ID != stopped.RecordID || v.Report.Kind != "counterexample" || !strings.Contains(v.Report.Text, "stop") {
		t.Fatal(v)
	}
	if _, err = scope.Close(v.Report.ID, true); err != nil {
		t.Fatal(err)
	}
	status("no_current_report")
	// Old persisted text may be displayed as an unverified statement, never parsed as authority.
	old, err := scope.Add(PersonalEntry{Kind: "counterexample", Source: preview.Entry.Source, Text: "用户复盘 stop · 15 分钟 · 示例 · 出处 记录"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	v = status("reported")
	if v.Report.ID != old.ID || v.Report.Text != old.Text {
		t.Fatal(v)
	}
	// Generic memory correction can rewrite text; do not infer decision from formatting.
	correction, err := scope.CorrectMemory(ctx, old.ID, "用户更正：仍未知", "")
	if err != nil {
		t.Fatal(err)
	}
	correction, err = scope.CorrectMemory(ctx, old.ID, "用户更正：仍未知", correction.Digest)
	if err != nil {
		t.Fatal(err)
	}
	v = status("reported")
	if v.Report.ID != correction.RecordID || v.Report.Text != "用户更正：仍未知" {
		t.Fatal(v)
	}
	duplicate, err := scope.Add(PersonalEntry{Kind: "signal", Source: preview.Entry.Source, Text: "冲突"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshot()
	if v, e := (Service{}).ExperimentOutcomeStatus(ctx, req.StateDir, workspace, report.ID); e == nil || v.Report != nil {
		t.Fatal("duplicate source accepted", v, e)
	}
	if !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("duplicate status mutated records")
	}
	for _, id := range []string{duplicate.ID, correction.RecordID} {
		if _, err = scope.Close(id, true); err != nil {
			t.Fatal(err)
		}
	}
	expired, err := scope.Add(PersonalEntry{Kind: "signal", Source: preview.Entry.Source, Text: "过期资料"}, time.Nanosecond)
	if err != nil {
		t.Fatal(err)
	}
	if !time.Now().After(*expired.Expires) {
		time.Sleep(time.Millisecond)
	}
	status("no_current_report")
	for _, entry := range []PersonalEntry{
		{Kind: "constraint", Source: preview.Entry.Source, Text: "错误的复盘类型"},
		{Kind: "signal", Source: preview.Entry.Source, Text: "展示控制\u202e符"},
	} {
		bad, err := scope.Add(entry, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := svc.ExperimentOutcomeStatus(ctx, req.StateDir, workspace, report.ID); err == nil || got.Report != nil {
			t.Fatal("不安全或冲突的来源不得展示", got, err)
		}
		if _, err = scope.Close(bad.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = svc.ExperimentOutcomeStatus(ctx, req.StateDir, t.TempDir(), report.ID); err == nil {
		t.Fatal("wrong workspace")
	}
	c, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = svc.ExperimentOutcomeStatus(c, req.StateDir, workspace, report.ID); err == nil {
		t.Fatal("cancelled status")
	}
	afterTask, err := svc.GetTask(ctx, taskScope, adoption.Task.ID)
	if err != nil || !reflect.DeepEqual(beforeTask, afterTask) || len(model.requests) != 2 {
		t.Fatal("task changed", err)
	}
	dir, f, err := scope.locate()
	if err != nil {
		t.Fatal(err)
	}
	// The fixture is private and disposable. A corrupt partition must not look empty.
	if err = os.WriteFile(filepath.Join(dir, f.name()), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.ExperimentOutcomeStatus(ctx, req.StateDir, workspace, report.ID); err == nil || got.Report != nil {
		t.Fatal("损坏资料不得视为未复盘", got, err)
	}
}
