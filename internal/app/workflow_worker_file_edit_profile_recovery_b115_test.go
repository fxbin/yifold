package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func b115StageBase() config.Config {
	base := withTestProvider(config.Defaults())
	base.Policy.Write, base.Policy.Exec = "ask", "ask"
	base.Verification.Commands = []config.VerificationCommand{{ID: "local-proof", Argv: []string{"/usr/bin/true"}, CWD: "."}}
	return base
}

func TestB115FileEditWorkerRejectsIncompatibleBaseAndNode(t *testing.T) {
	d := b115StageDefinition(t)
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	base := b115StageBase()
	if err := validateWorkflowRuntime(d, base); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*config.Config){
		"write-deny":       func(c *config.Config) { c.Policy.Write = "deny" },
		"write-allow":      func(c *config.Config) { c.Policy.Write = "allow" },
		"program-deny":     func(c *config.Config) { c.Policy.Exec = "deny" },
		"program-allow":    func(c *config.Config) { c.Policy.Exec = "allow" },
		"preset":           func(c *config.Config) { c.Preset = config.PresetMinimal },
		"web":              func(c *config.Config) { c.Tools.Web = true },
		"exec-session":     func(c *config.Config) { c.Tools.ExecSession = true },
		"delegate":         func(c *config.Config) { c.Tools.DelegateAsync = true },
		"browser":          func(c *config.Config) { c.Tools.Browser = true },
		"run-tests":        func(c *config.Config) { c.Tools.RunTests = true },
		"lsp":              func(c *config.Config) { c.Tools.LspDiagnostics = true },
		"command-presence": func(c *config.Config) { c.Tools.CommandPresence = true },
		"already-derived":  func(c *config.Config) { c.Tools.FileEditOnly = true },
		"mcp":              func(c *config.Config) { c.MCP = &config.MCPConfig{} },
		"skills":           func(c *config.Config) { c.Skills = &config.SkillsConfig{} },
		"hook":             func(c *config.Config) { c.Hooks = []config.HookConfig{{ID: "incompatible"}} },
		"telemetry":        func(c *config.Config) { c.Telemetry.Enabled = true },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := base
			mutate(&c)
			before, err := json.Marshal(c)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := workflowConfiguredNode(c, &d, d.Nodes[0]); err == nil {
				t.Fatal("incompatible configuration accepted")
			}
			if err := validateWorkflowRuntime(d, c); err == nil {
				t.Fatal("runtime admission accepted incompatible configuration")
			}
			after, err := json.Marshal(c)
			if err != nil || string(before) != string(after) {
				t.Fatal("rejected base mutated")
			}
		})
	}
	for _, node := range []WorkflowNode{
		{ID: d.Nodes[0].ID, Kind: workflow.StepKindExecute, Prompt: d.Nodes[0].Prompt, MaxAttempts: 1},
		{ID: d.Nodes[0].ID, Kind: workflow.StepKindExecute, Prompt: "forged prompt", MaxAttempts: 1, CapabilityProfile: workflow.CapabilityProfileFileEditOnly},
		{ID: d.Nodes[1].ID, Kind: workflow.StepKindVerify, MaxAttempts: 1, CapabilityProfile: workflow.CapabilityProfileFileEditOnly},
		{ID: d.Nodes[0].ID, Kind: workflow.StepKindExecute, Prompt: d.Nodes[0].Prompt, MaxAttempts: 1, CapabilityProfile: "unknown"},
	} {
		if _, err := workflowConfiguredNode(base, &d, node); err == nil {
			t.Fatalf("mismatched frozen node accepted: %+v", node)
		}
	}
	if _, err := workflowNodeConfig(base, d.Nodes[0]); err == nil {
		t.Fatal("unbound worker profile accepted")
	}
	generic := d
	generic.ID = "generic-file-only"
	if _, err := workflowConfiguredNode(base, &generic, generic.Nodes[0]); err == nil {
		t.Fatal("generic worker inherited stage profile")
	}
	old := d
	old.Nodes = slices.Clone(d.Nodes)
	old.Nodes[0].CapabilityProfile = ""
	conventional, err := workflowConfiguredNode(base, &old, old.Nodes[0])
	if err != nil || conventional.Tools.FileEditOnly || conventional.Policy.Exec != "ask" || !reflect.DeepEqual(conventional.Policy, base.Policy) {
		t.Fatal("old ordinary Worker changed", err)
	}
}

func TestB115FileEditWorkerAttemptCannotFallBack(t *testing.T) {
	d := b115StageDefinition(t)
	base := b115StageBase()
	e := workflowExecution{configuration: base, definition: &d}
	n := d.Nodes[0]
	derived, err := workflowConfiguredNode(base, &d, n)
	if err != nil {
		t.Fatal(err)
	}
	old := base
	old.Verification.Commands = nil
	old.Verification.AutoAfterPatch = false
	event := func(fp string) []domain.Event {
		raw, err := json.Marshal(map[string]string{"config_fingerprint": fp})
		if err != nil {
			t.Fatal(err)
		}
		return []domain.Event{{Type: domain.EventRunCreated, Payload: raw}}
	}
	current := workflow.Attempt{ConfigFingerprint: derived.Fingerprint()}
	worker, err := e.existingWorkflowMCPProgramConfig(t.Context(), nil, n, current, domain.RunProjection{}, event(current.ConfigFingerprint))
	if err != nil || worker.Fingerprint() != current.ConfigFingerprint || !worker.Tools.FileEditOnly {
		t.Fatal("exact recovered worker config changed", err)
	}
	for _, v := range []struct {
		name    string
		attempt workflow.Attempt
		events  []domain.Event
	}{
		{"old-fingerprint", workflow.Attempt{ConfigFingerprint: old.Fingerprint()}, event(old.Fingerprint())},
		{"attempt-mismatch", workflow.Attempt{ConfigFingerprint: old.Fingerprint()}, event(current.ConfigFingerprint)},
		{"event-mismatch", current, event(old.Fingerprint())},
		{"missing-event", current, nil},
	} {
		t.Run(v.name, func(t *testing.T) {
			if _, err := e.existingWorkflowMCPProgramConfig(t.Context(), nil, n, v.attempt, domain.RunProjection{}, v.events); !errors.Is(err, ErrConfigDrift) {
				t.Fatalf("restricted Worker resumed with drift: %v", err)
			}
		})
	}
}

type b115StageColdProvider struct {
	t     *testing.T
	calls int
}

func (p *b115StageColdProvider) Stream(_ context.Context, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	var names []string
	for _, tool := range request.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"apply_patch", "list_files", "read_file", "search_text"}) {
		p.t.Fatalf("cold Worker model sees wrong tools: %v", names)
	}
	p.calls++
	if p.calls == 1 {
		if err := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "b115-patch", Name: "apply_patch", Arguments: json.RawMessage(`{"path":"created.txt","mode":"create","content":"created"}`)}}); err != nil {
			return err
		}
	} else if p.calls == 2 {
		if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "fixture patched"}); err != nil {
			return err
		}
	} else {
		p.t.Fatalf("unexpected Worker request %d", p.calls)
	}
	return emitTestCompletion(emit)
}

type b115StageNoModelProvider struct{ t *testing.T }

func (p b115StageNoModelProvider) Stream(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error {
	p.t.Fatal("non-Worker provider must not stream before independent Program approval")
	return nil
}

func TestB115FileEditWorkerColdApprovalPreservesSeparateProgramAsk(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("YIFOLD_HOME", filepath.Join(home, "yifold"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	base := b115StageBase()
	scope := TaskScope{Workspace: t.TempDir(), StateDir: t.TempDir(), Config: base}
	baseFP := base.Fingerprint()
	worker := &b115StageColdProvider{t: t}
	fresh := func() Service {
		return Service{NewProvider: func(c config.Config) (ports.Provider, error) {
			if !c.Tools.FileEditOnly {
				// Program may assemble its normal provider before replacing it with the
				// fixed scripted adapter; no model traffic may reach that provider.
				return b115StageNoModelProvider{t: t}, nil
			}
			if c.Policy.Exec != "deny" || c.Policy.Write != "ask" {
				t.Fatalf("wrong effective Worker config: %+v", c.Tools)
			}
			return worker, nil
		}}
	}
	service := fresh()
	task, err := service.CreateTask(ctx, scope, TaskDefinition{Goal: "Create synthetic fixture", Criteria: []contract.AcceptanceCriterion{{ID: "fixture", Statement: "fixture matches", Required: true, Checks: []string{"local-proof"}}}})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := service.PreviewTaskPlanWithWorkerProfile(ctx, scope, task.ID, 0, 5, workflow.CapabilityProfileFileEditOnly)
	if err != nil {
		t.Fatal(err)
	}
	def, err := service.SaveTaskPlanWithWorkerProfile(ctx, scope, task.ID, task.Revision, 0, plan.Digest, 5, workflow.CapabilityProfileFileEditOnly)
	if err != nil {
		t.Fatal(err)
	}
	stageCfg, err := workflowConfiguredNode(base, &def, def.Nodes[0])
	if err != nil {
		t.Fatal(err)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: task.Revision, DefinitionRevision: def.Revision, Digest: plan.Digest}
	admission, err := service.CheckSingleTaskPlanAdmission(ctx, scope, task.ID, anchor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.PrepareReviewedTaskWorkflow(ctx, scope, task.ID, anchor, admission.ConfigFingerprint); err != nil {
		t.Fatal(err)
	}
	v, err := service.ContinueTaskWorkflow(ctx, scope, task.ID, nil)
	var ask *ports.WaitingApprovalError
	if !errors.As(err, &ask) || v.Workflow == nil || v.Workflow.PendingApproval == nil {
		t.Fatalf("Worker no patch Ask: %v, %v", v.Workflow, err)
	}
	orig := v.Workflow
	pending := orig.PendingApproval
	if orig.ResumeIndex != 0 || orig.Phase != "waiting_approval" || len(orig.Steps[0].Attempts) != 1 || orig.Steps[0].Attempts[0].ConfigFingerprint != stageCfg.Fingerprint() ||
		!strings.Contains(pending.Summary, "created.txt") || worker.calls != 1 {
		t.Fatalf("wrong first pending approval: %+v", pending)
	}
	if _, err := os.Stat(filepath.Join(scope.Workspace, "created.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unapproved patch executed", err)
	}
	cold := fresh()
	again, err := cold.ContinueTaskWorkflow(ctx, scope, task.ID, nil)
	if !errors.As(err, &ask) || again.Workflow == nil || !reflect.DeepEqual(again.Workflow.PendingApproval, pending) || again.Workflow.Sequence != orig.Sequence || worker.calls != 1 {
		t.Fatalf("cold resume changed pending Worker: %v", err)
	}
	options := WorkflowDecisionOptions{Scope: WorkflowScope(scope), WorkflowID: workflow.ID(orig.WorkflowID), StepID: "worker", Sequence: orig.Sequence, RunID: pending.RunID, OperationID: pending.OperationID, Fingerprint: pending.Fingerprint, Reason: "explicit synthetic fixture patch"}
	bad := options
	bad.Scope.Config.Policy.Exec = "allow"
	if _, err := cold.ApproveStep(ctx, bad); !errors.Is(err, ErrConfigDrift) {
		t.Fatalf("drifted base approved: %v", err)
	}
	out, err := cold.ApproveStep(ctx, options)
	if !errors.As(err, &ask) || out.View.ResumeIndex != 1 || out.View.PendingApproval == nil || out.View.Phase != "waiting_approval" || worker.calls != 2 {
		t.Fatalf("fixed Program did not ask separately after cold patch: %+v, %v", out, err)
	}
	program := out.View.PendingApproval
	if program.RunID == pending.RunID || program.OperationID == pending.OperationID || !strings.Contains(program.Summary, "/usr/bin/true") || len(out.View.Steps[1].Attempts) != 1 || out.View.Steps[1].Attempts[0].ConfigFingerprint != baseFP {
		t.Fatalf("Program original restriction/identity lost: %+v", program)
	}
	if data, err := os.ReadFile(filepath.Join(scope.Workspace, "created.txt")); err != nil || string(data) != "created" {
		t.Fatal("approved patch not exact", err)
	}
	if len(out.View.Steps[2].Attempts) != 0 || len(out.View.Steps[3].Attempts) != 0 {
		t.Fatal("Review/accept advanced before Program approval")
	}
	// The original Worker operation is stale; it cannot approve the new independent Program.
	if _, err := fresh().ApproveStep(ctx, options); !errors.Is(err, ErrWorkflowApprovalStale) {
		t.Fatalf("stale Worker approval not refused: %v", err)
	}
	current, err := fresh().WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, workflow.ID(orig.WorkflowID))
	if err != nil || current.PendingApproval == nil || *current.PendingApproval != *program || current.Sequence != out.View.Sequence || base.Fingerprint() != baseFP || worker.calls != 2 {
		t.Fatalf("cold Program pending boundary changed: %v", err)
	}
}
