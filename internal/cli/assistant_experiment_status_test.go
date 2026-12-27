package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

type outcomeStatusProvider struct {
	responses []string
	calls     int
}

func (p *outcomeStatusProvider) Stream(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if p.calls >= len(p.responses) {
		return errors.New("unexpected dispatch")
	}
	answer := p.responses[p.calls]
	p.calls++
	if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: answer}); err != nil {
		return err
	}
	if err := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}); err != nil {
		return err
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
}

func TestAssistantExperimentOutcomeStatusCLI(t *testing.T) {
	home, state, workspace := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	d, err := app.SelectAssistant("explorer", "")
	if err != nil {
		t.Fatal(err)
	}
	scope := app.PersonalScope{StateDir: state, Agent: d, Category: "memory"}
	ids := map[string]string{}
	for _, kind := range assistant.DiscoveryKinds() {
		r, e := scope.Add(app.PersonalEntry{Kind: kind, Text: "合成资料 " + kind, Source: "示例 " + kind}, 0)
		if e != nil {
			t.Fatal(e)
		}
		ids[kind] = r.ID
	}
	var proposals assistant.Proposals
	var reviews assistant.Challenges
	for i, title := range []string{"纸质练习卡", "手动访谈"} {
		proposals.Options = append(proposals.Options, assistant.Hypothesis{Title: title, Customer: "虚构家长", Claim: title + "需求", Experiment: "模拟" + title, Success: "愿意试用", Stop: "无人愿意", CaseID: ids["case"], SignalID: ids["signal"]})
		reviews.Reviews = append(reviews.Reviews, assistant.Challenge{Title: title, Verdict: []string{"test", "hold"}[i], Objection: "合成反例", Gap: "真实需求未核实", CounterexampleID: ids["counterexample"]})
	}
	a, _ := json.Marshal(proposals)
	b, _ := json.Marshal(reviews)
	provider := &outcomeStatusProvider{responses: []string{string(a), string(b)}}
	svc := app.Service{NewProvider: func(config.Config) (ports.Provider, error) { return provider, nil }}
	p, err := svc.PreviewDiscovery(state, "manual")
	if err != nil {
		t.Fatal(err)
	}
	report, err := svc.RunDiscovery(t.Context(), app.DiscoveryRequest{StateDir: state, Trial: "manual", Confirm: p.Digest, AllowMemory: true, Config: withTestProvider(config.Defaults())})
	if err != nil {
		t.Fatal(err)
	}
	adopted, err := svc.AdoptDiscovery(t.Context(), app.Adoption{ID: report.ID, Pick: 1, Workspace: workspace, StateDir: state, Confirm: report.Digest})
	if err != nil {
		t.Fatal(err)
	}
	run := func(code int, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		rc := Run(t.Context(), append([]string{"assistant", "discover", "outcome-status", "--state-dir", state}, args...), &stdout, &stderr)
		if rc != code || rc != ExitOK && stdout.Len() != 0 {
			t.Fatal(rc, stdout.String(), stderr.String())
		}
		if rc == ExitOK && stderr.Len() != 0 {
			t.Fatal(stderr.String())
		}
		return stdout.String()
	}
	parameters := []string{"--id", report.ID, "--workspace", workspace}
	run(ExitUsage, "--id", report.ID)
	run(ExitUsage, "--workspace", workspace)
	run(ExitUsage, append(append([]string{}, parameters...), "--confirm", "invalid")...)
	checkJSON := func(want string) app.ExperimentOutcomeView {
		t.Helper()
		out := run(ExitOK, append(append([]string{}, parameters...), "--json")...)
		var v app.ExperimentOutcomeView
		if json.Unmarshal([]byte(out), &v) != nil || strings.Count(out, "\n") != 1 || v.ReportState != want || v.TaskID != adopted.Task.ID || v.TaskState != "active" || v.ReportAuthority != "user_reported_unverified" {
			t.Fatal(out)
		}
		return v
	}
	checkJSON("no_current_report")
	o := app.ExperimentOutcome{ID: report.ID, Workspace: workspace, StateDir: state, Decision: "stop", Text: "合成纸质试用无人承诺", Source: "模拟编号 01", Minutes: 15}
	preview, err := svc.ReviewOutcome(t.Context(), o, "")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := svc.ReviewOutcome(t.Context(), o, preview.Digest)
	if err != nil {
		t.Fatal(err)
	}
	v := checkJSON("reported")
	if v.Report == nil || v.Report.ID != saved.RecordID || v.Report.Text != preview.Entry.Text {
		t.Fatal(v)
	}
	plain := run(ExitOK, parameters...)
	if !strings.Contains(plain, "用户自述") || !strings.Contains(plain, "不代表任务验收") || !strings.Contains(plain, "合成纸质试用无人承诺") || provider.calls != 2 {
		t.Fatal(plain)
	}
}
