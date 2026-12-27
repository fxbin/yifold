package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

type selectionCLIProvider struct {
	answers  []string
	requests []ports.ModelRequest
}

func (p *selectionCLIProvider) Stream(_ context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if len(p.requests) >= len(p.answers) {
		return errors.New("unexpected dispatch")
	}
	answer := p.answers[len(p.requests)]
	p.requests = append(p.requests, r)
	if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: answer}); err != nil {
		return err
	}
	if err := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}); err != nil {
		return err
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
}

func TestAssistantExplicitDiscoverySelectionCLI(t *testing.T) {
	home, state, cfgDir := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	writeCapabilityConfig(t, cfgDir)
	cfg := config.DefaultPath(cfgDir)
	d, err := app.SelectAssistant("explorer", "")
	if err != nil {
		t.Fatal(err)
	}
	scope := app.PersonalScope{StateDir: state, Agent: d, Category: "memory"}
	add := func(e app.PersonalEntry) app.PersonalRecord {
		t.Helper()
		r, err := scope.Add(e, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	old := add(app.PersonalEntry{Kind: "signal", Source: "https://example.org/course", Text: "报名尚未开始"})
	intent := add(app.PersonalEntry{Kind: "intent", Text: "核实纸质练习卡试用意愿"})
	constraint := add(app.PersonalEntry{Kind: "constraint", Text: "仅做30分钟零费用模拟，不开发软件"})
	caseRecord := add(app.PersonalEntry{Kind: "case", Source: "合成案例编号1", Text: "有家庭使用纸质练习"})
	counter := add(app.PersonalEntry{Kind: "counterexample", Source: "合成反例编号1", Text: "使用并不等于购买"})
	service := app.Service{}
	m, err := service.TrackSignal(t.Context(), app.SignalRequest{StateDir: state, Title: "核对报名变化", RecordID: old.ID, URL: old.Source, Match: "报名", Every: 15 * time.Minute, Duration: 50 * time.Minute, Checks: 3})
	if err != nil {
		t.Fatal(err)
	}
	entry := app.PersonalEntry{Kind: "signal", Source: old.Source, Text: "报名开始，限符合条件者"}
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
	// Synthesize a completed public-read receipt in this disposable state only.
	name := m.ID + ".json"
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
	if err = os.WriteFile(filepath.Join(state, "assistant-v1", name), raw, 0600); err != nil {
		t.Fatal(err)
	}
	selected := add(entry)
	q := app.SignalDecisionRequest{SignalReviewRequest: app.SignalReviewRequest{StateDir: state, ID: m.ID, Revision: m.Revision, IntentID: intent.ID, SignalID: selected.ID, ConstraintID: constraint.ID}, Choice: "follow_up", Until: time.Now().Add(15 * time.Minute)}
	review, err := service.DecideSignal(t.Context(), q, "")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := service.DecideSignal(t.Context(), q, review.Digest)
	if err != nil {
		t.Fatal(err)
	}
	newerSignal := add(app.PersonalEntry{Kind: "signal", Source: "https://example.org/unrelated", Text: "未选中的较新信号"})
	newerCase := add(app.PersonalEntry{Kind: "case", Source: "合成案例编号2", Text: "未选中的较新案例"})
	var proposals assistant.Proposals
	var challenges assistant.Challenges
	for i, title := range []string{"纸卡试用", "人工访谈"} {
		proposals.Options = append(proposals.Options, assistant.Hypothesis{Title: title, Customer: "虚构家长", Claim: title + "需求", Experiment: "模拟" + title, Success: "愿意试用", Stop: "无人愿意", CaseID: caseRecord.ID, SignalID: selected.ID})
		challenges.Reviews = append(challenges.Reviews, assistant.Challenge{Title: title, Verdict: []string{"test", "hold"}[i], Objection: "合成反例", Gap: "尚未确认实际成交", CounterexampleID: counter.ID})
	}
	a, _ := json.Marshal(proposals)
	b, _ := json.Marshal(challenges)
	provider := &selectionCLIProvider{answers: []string{string(a), string(b)}}
	constructions := 0
	service.NewProvider = func(config.Config) (ports.Provider, error) { constructions++; return provider, nil }
	run := func(want int, action string, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := (Command{Service: service, Stdout: &stdout, Stderr: &stderr}).Run(t.Context(), append([]string{"assistant", "discover", action, "--state-dir", state}, args...))
		if want < 0 && code == ExitOK || want >= 0 && code != want || code != ExitOK && stdout.Len() != 0 || code == ExitOK && stderr.Len() != 0 {
			t.Fatalf("%s %v exit=%d stdout=%q stderr=%q", action, args, code, stdout.String(), stderr.String())
		}
		return stdout.String()
	}
	flags := []string{"--mandate", m.ID, "--revision", strconv.FormatUint(m.Revision, 10), "--intent", intent.ID, "--signal", selected.ID, "--constraint", constraint.ID, "--decision-version", strconv.FormatUint(saved.Version, 10), "--case", caseRecord.ID, "--counterexample", counter.ID}
	args := func(extras ...string) []string { return append(append([]string{}, flags...), extras...) }
	// Every partially selected form is rejected before config/model construction.
	for i := 0; i < len(flags); i += 2 {
		partial := append(append([]string{}, flags[:i]...), flags[i+2:]...)
		run(ExitUsage, "preview", partial...)
		run(ExitUsage, "run", append(partial, "--allow", "memory", "--confirm", digest, "--config", cfg)...)
	}
	for _, i := range []int{3, 11} {
		bad := append([]string{}, flags...)
		bad[i] = "0"
		run(ExitUsage, "preview", bad...)
		run(ExitUsage, "run", append(bad, "--allow", "memory", "--confirm", digest, "--config", cfg)...)
	}
	run(ExitUsage, "preview", args("--case", caseRecord.ID)...)
	run(ExitUsage, "run", args("--signal", newerSignal.ID, "--allow", "memory", "--confirm", digest, "--config", cfg)...)
	blank := append([]string{}, flags...)
	blank[7] = ""
	run(ExitUsage, "preview", blank...)
	run(ExitUsage, "run", args("--confirm", digest, "--config", cfg)...)
	run(ExitUsage, "run", args("--allow", "memory", "--config", cfg)...)
	if constructions != 0 {
		t.Fatal("bad flags constructed a provider")
	}
	type previewWire struct {
		ID            string                   `json:"id"`
		Digest        string                   `json:"digest"`
		ConfirmDigest string                   `json:"confirm_digest"`
		Input         assistant.DiscoveryInput `json:"input"`
	}
	decode := func(out string) previewWire {
		t.Helper()
		var p previewWire
		if err := json.Unmarshal([]byte(out), &p); err != nil || strings.Count(out, "\n") != 1 {
			t.Fatal(out, err)
		}
		return p
	}
	legacy := decode(run(ExitOK, "preview", "--trial", "manual", "--json"))
	explicit := decode(run(ExitOK, "preview", args("--trial", "manual", "--json")...))
	if legacy.ConfirmDigest != "" || explicit.ConfirmDigest == "" || explicit.ConfirmDigest == explicit.Digest || explicit.Digest == legacy.Digest {
		t.Fatal(legacy, explicit)
	}
	for i, id := range []string{intent.ID, constraint.ID, caseRecord.ID, selected.ID, counter.ID} {
		if len(explicit.Input.Evidence) != 5 || explicit.Input.Evidence[i].ID != id {
			t.Fatal(explicit)
		}
	}
	if legacy.Input.Evidence[2].ID != newerCase.ID || legacy.Input.Evidence[3].ID != newerSignal.ID {
		t.Fatal(legacy)
	}
	plain := run(ExitOK, "preview", args("--trial", "manual")...)
	if !strings.Contains(plain, explicit.Digest) || !strings.Contains(plain, explicit.ConfirmDigest) || strings.Contains(plain, newerSignal.Text) || constructions != 0 {
		t.Fatal(plain)
	}
	// A full selection requires the selection confirmation, not its ordinary material digest.
	run(-1, "run", args("--trial", "manual", "--allow", "memory", "--confirm", explicit.Digest, "--config", cfg)...)
	run(-1, "run", "--trial", "manual", "--allow", "memory", "--confirm", explicit.ConfirmDigest, "--config", cfg)
	stale := args("--trial", "manual", "--allow", "memory", "--confirm", explicit.ConfirmDigest, "--config", cfg)
	stale[11] = strconv.FormatUint(saved.Version+1, 10)
	run(-1, "run", stale...)
	if constructions != 0 || len(provider.requests) != 0 {
		t.Fatal("stale confirmation caused model dispatch")
	}
	result := run(ExitOK, "run", args("--trial", "manual", "--allow", "memory", "--confirm", explicit.ConfirmDigest, "--config", cfg, "--json")...)
	var report app.DiscoveryReport
	if err = json.Unmarshal([]byte(result), &report); err != nil || report.ID != explicit.ID || report.Phase != "awaiting_choice" || len(provider.requests) != 2 {
		t.Fatal(result, err)
	}
	for _, r := range provider.requests {
		if len(r.Tools) != 0 || len(r.Messages) != 2 || !strings.Contains(r.Messages[1].Content, selected.ID) || !strings.Contains(r.Messages[1].Content, caseRecord.ID) || strings.Contains(r.Messages[1].Content, newerSignal.ID) || strings.Contains(r.Messages[1].Content, newerCase.ID) {
			t.Fatal("unexpected exact selection", r)
		}
	}
	prevCalls := constructions
	workspace := t.TempDir()
	adoption := []string{"--id", report.ID, "--pick", "1", "--confirm", report.Digest, "--workspace", workspace, "--json"}
	run(ExitUsage, "adopt", append(append([]string{}, adoption...), flags...)...)
	adoptedJSON := run(ExitOK, "adopt", adoption...)
	var adopted app.ExperimentTask
	if err := json.Unmarshal([]byte(adoptedJSON), &adopted); err != nil || adopted.StudyID != report.ID || adopted.Task.ID == "" || adopted.Task.WorkflowBinding != nil {
		t.Fatal(adoptedJSON, err)
	}
	if constructions != prevCalls || len(provider.requests) != 2 {
		t.Fatal("adoption unexpectedly executed a model")
	}
	stalePreview := decode(run(ExitOK, "preview", args("--trial", "withdrawn", "--json")...))
	q.ExpectedVersion = saved.Version
	q.Choice = "withdraw"
	q.Until = time.Time{}
	withdrawal, err := service.DecideSignal(t.Context(), q, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.DecideSignal(t.Context(), q, withdrawal.Digest); err != nil {
		t.Fatal(err)
	}
	run(-1, "run", args("--trial", "withdrawn", "--allow", "memory", "--confirm", stalePreview.ConfirmDigest, "--config", cfg)...)
	if constructions != prevCalls || len(provider.requests) != 2 {
		t.Fatal("withdrawal caused dispatch")
	}
}
