package app

import (
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/config"
)

func TestOutcomeKeepsReportedObservationAndSourceSeparate(t *testing.T) {
	svc, req, model, scope, _ := setupDiscovery(t)
	ctx := t.Context()
	report, err := svc.RunDiscovery(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	adopted, err := svc.AdoptDiscovery(ctx, Adoption{ID: report.ID, StateDir: req.StateDir, Workspace: workspace, Pick: 1, Confirm: report.Digest})
	if err != nil {
		t.Fatal(err)
	}
	taskScope := TaskScope{StateDir: req.StateDir, Workspace: workspace, Config: config.Defaults()}
	before, err := svc.GetTask(ctx, taskScope, adopted.Task.ID)
	if err != nil {
		t.Fatal(err)
	}

	o := ExperimentOutcome{ID: report.ID, StateDir: req.StateDir, Workspace: workspace, Decision: "continue", Minutes: 20, Text: "买家询问“何时交付”，尚未付款", Source: "访谈笔记 · 出处 陈述 01"}
	preview, err := svc.ReviewOutcome(ctx, o, "")
	if err != nil {
		t.Fatal(err)
	}
	want := "用户复盘（自述，未独立核实） continue · 20 分钟 · 观察 \"买家询问“何时交付”，尚未付款\" · 出处 \"访谈笔记 · 出处 陈述 01\""
	if preview.Entry.Text != want || preview.RecordID != "" || preview.Entry.Kind != "signal" {
		t.Fatalf("需要保留明确的自述标记、观察和出处，得到 %q", preview.Entry.Text)
	}
	written, err := svc.ReviewOutcome(ctx, o, preview.Digest)
	if err != nil || written.RecordID == "" {
		t.Fatal(written, err)
	}
	list, err := scope.List(false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range list {
		if r.ID == written.RecordID && r.Text == want && r.Source == preview.Entry.Source {
			found = true
		}
	}
	if !found {
		t.Fatal("冷读未得到原始自述及出处")
	}
	after, err := svc.GetTask(ctx, taskScope, adopted.Task.ID)
	if err != nil || !reflect.DeepEqual(before, after) || len(model.requests) != 2 {
		t.Fatal("复盘不应变更立项、任务验收或调用模型", err)
	}
	for _, change := range []func(*ExperimentOutcome){
		func(o *ExperimentOutcome) { o.Text = "不应保存\n第二行" },
		func(o *ExperimentOutcome) { o.Source = "来源\u202E编号" },
		func(o *ExperimentOutcome) { o.Text = strings.Repeat("过长", 200) },
		func(o *ExperimentOutcome) { o.Source = string([]byte{0xff}) },
		func(o *ExperimentOutcome) { o.Text = "Bearer synthetic-secret-value" },
	} {
		bad := o
		change(&bad)
		if _, err := svc.ReviewOutcome(ctx, bad, ""); err == nil {
			t.Fatal("无效字段不得获得预览")
		}
	}
}
