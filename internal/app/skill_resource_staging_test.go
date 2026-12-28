package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

type stageAppProvider struct {
	calls atomic.Int32
	args  json.RawMessage
}

func (p *stageAppProvider) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	n := p.calls.Add(1)
	var tool ports.ToolCall
	switch n {
	case 1:
		tool = ports.ToolCall{ID: "stage-load", Name: "skill", Arguments: json.RawMessage(`{"name":"fixture-stage"}`)}
	case 2:
		tool = ports.ToolCall{ID: "stage-copy", Name: "apply_patch", Arguments: p.args}
	default:
		return errors.New("unexpected model dispatch")
	}
	if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &tool}); e != nil {
		return e
	}
	return emitTestCompletion(emit)
}
func stageAppFixture(t *testing.T) (Service, config.Config, string, string, string, string, []byte, *stageAppProvider) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("physical staging only on Darwin/Linux")
	}
	physical := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	home, ws, state, ext := physical(), physical(), physical(), physical()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("YIFOLD_HOME", filepath.Join(home, ".yifold"))
	name := "fixture-stage"
	rel := "scripts/stage.awk"
	target := "skill-material/" + name + "/" + rel
	pkg := filepath.Join(ext, name)
	src := filepath.Join(pkg, rel)
	dst := filepath.Join(ws, target)
	for _, d := range []string{filepath.Dir(src), filepath.Dir(dst)} {
		if e := os.MkdirAll(d, 0700); e != nil {
			t.Fatal(e)
		}
	}
	main := []byte("---\nname: " + name + "\ndescription: Physical local staging fixture\n---\nUse exact selected fixture.\n")
	body := []byte("{ print $0 }\n")
	if e := os.WriteFile(filepath.Join(pkg, "SKILL.md"), main, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(src, body, 0600); e != nil {
		t.Fatal(e)
	}
	ref := contract.SkillResourceStageSelector{Name: name, SourceDigest: residentDigest([]byte(pkg)), SkillSHA256: residentDigest(main), Path: rel, SHA256: residentDigest(body), Bytes: int64(len(body))}
	raw, _ := json.Marshal(map[string]any{"path": target, "mode": contract.SkillResourceStageMode, "expected_sha256": "absent", "skill_resource": ref})
	p := &stageAppProvider{args: raw}
	cfg := withTestProvider(config.Defaults())
	cfg.Policy.Write = "allow"
	cfg.Policy.Exec = "ask"
	cfg.Skills = &config.SkillsConfig{Enabled: true, ExtraDirs: []string{ext}, MaterializeResources: true}
	s := Service{NewProvider: func(config.Config) (ports.Provider, error) { return p, nil }}
	return s, cfg, ws, state, src, dst, body, p
}

// Only this test wrapper loses the acknowledgement AFTER actual bound registry
// success. Actual file publication and SQLite owner are unchanged. No production
// fault switch or public path accepts this injected result.
type stageLostAcknowledgementRegistry struct {
	*tools.SkillStageRegistry
	actual int
}

func (r *stageLostAcknowledgementRegistry) ExecuteWithBinding(ctx context.Context, name string, raw json.RawMessage, binding string) contract.ToolResult {
	result := r.SkillStageRegistry.ExecuteWithBinding(ctx, name, raw, binding)
	if result.OK && name == "apply_patch" && contract.IsSkillResourceStageMode(raw) {
		r.actual++
		return contract.ToolFailure(contract.CodeWorkspacePublicationUnconfirmed, "synthetic lost acknowledgement after actual publication")
	}
	return result
}

func TestSkillResourceStageActualUnknownColdOwner(t *testing.T) {
	s, cfg, ws, state, src, dst, body, provider := stageAppFixture(t)
	ctx := t.Context()
	v, e := s.Run(ctx, RunOptions{Task: "Load exact external fixture.", Workspace: ws, StateDir: state, Config: cfg})
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || v.ID == "" || provider.calls.Load() != 2 {
		t.Fatal("original physical stage Ask absent", e)
	}
	inspect, e := s.Inspect(ctx, ws, state, cfg, v.ID, true)
	if e != nil || inspect.Projection.PendingApproval == nil {
		t.Fatal("original durable Ask absent", e)
	}
	ask := inspect.Projection.PendingApproval
	if _, e := os.Lstat(dst); !os.IsNotExist(e) {
		t.Fatal("staging before approval")
	}
	o := ResumeOptions{RunID: v.ID, Workspace: ws, StateDir: state, Config: cfg, Approval: ports.Approval{Fingerprint: ask.Fingerprint, Approve: true}, ExpectedApprovalOperationID: ask.OperationID}
	original, e := s.resourceStageResumeEvents(ctx, o)
	if e != nil || !reflect.DeepEqual(original, inspect.Events) {
		t.Fatal("original owner before lock mismatch", e)
	}
	scoped := s
	scoped.resourceStageRun = true
	boot, e := scoped.assembleBoot(ws, state, cfg, nil)
	if e != nil {
		t.Fatal(e)
	}
	closed := false
	defer func() {
		if !closed {
			_ = boot.Close()
		}
	}()
	fresh, e := scoped.resourceStageResumeEvents(ctx, o)
	if e != nil || !reflect.DeepEqual(original, fresh) {
		t.Fatal("original owner under lock mismatch", e)
	}
	registry, ok := boot.Registry.(*tools.SkillStageRegistry)
	if !ok {
		t.Fatal("actual bound registry not assembled")
	}
	lost := &stageLostAcknowledgementRegistry{SkillStageRegistry: registry}
	boot.Loop.Tools = lost
	observation, e := boot.Loop.VerificationWorkspace.Observation()
	if e != nil {
		t.Fatal(e)
	}
	_, e = boot.Loop.Resume(ctx, agent.RunInput{RunID: v.ID, WorkspaceHash: boot.WorkspaceHash, ResumeInvocation: domain.NewID(rangeCompactInvocationPrefix), ResumeFromSeq: inspect.Projection.LastSeq, ResumeObservation: observation}, o.Approval)
	var pending *ports.WaitingReconcileError
	if !errors.As(e, &pending) || pending.OperationID != ask.OperationID || lost.actual != 1 || provider.calls.Load() != 2 {
		t.Fatal("actual workspace publication not held unknown", e, lost.actual)
	}
	if e := boot.Close(); e != nil {
		t.Fatal(e)
	}
	closed = true
	raw, e := os.ReadFile(dst)
	if e != nil || !bytes.Equal(raw, body) {
		t.Fatal("actual copy missing after lost acknowledgement", e)
	}
	cold := func() InspectResult {
		t.Helper()
		v, e := s.Inspect(ctx, ws, state, cfg, v.ID, true)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	unknown := cold()
	p := unknown.Projection.PendingOperation
	if p == nil || p.ID != ask.OperationID || p.SideEffectClass != "workspace" || unknown.Projection.PendingApproval != nil {
		t.Fatal("original durable workspace pending missing")
	}
	starts, ends := 0, 0
	for _, ev := range unknown.Events {
		if ev.OperationID == nil || *ev.OperationID != ask.OperationID {
			continue
		}
		switch ev.Type {
		case domain.EventOperationStarted:
			starts++
		case domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled:
			ends++
		}
	}
	if starts != 1 || ends != 0 {
		t.Fatal("misrepresented original unknown terminal", starts, ends)
	}
	// Real ordinary App cold resume opens the actual original SQLite state, not
	// the injected wrapper. It must refuse the original operation, with zero new calls.
	// An explicit already-consumed approval-owner token is also refused by
	// the existing earlier expected-operation guard. Ordinary CLI cold resume
	// carries no expected pending-approval operation ID.
	if _, e := s.Resume(ctx, o); e == nil {
		t.Fatal("consumed explicit approval token accepted")
	}
	o.ExpectedApprovalOperationID = ""
	for i := 0; i < 2; i++ {
		if _, e := s.Resume(ctx, o); !errors.Is(e, ErrWaitingReconcile) {
			t.Fatal("cold original unknown reentered dispatch", e)
		}
		if !reflect.DeepEqual(cold().Events, unknown.Events) || provider.calls.Load() != 2 {
			t.Fatal("cold unknown changed durable original")
		}
	}
	if after, e := os.ReadFile(dst); e != nil || !bytes.Equal(after, body) {
		t.Fatal("unknown cold mutated copied target", e)
	}
	if after, e := os.ReadFile(src); e != nil || !bytes.Equal(after, body) {
		t.Fatal("source changed", e)
	}
	t.Log("actual approved bound registry made one physical copy; synthetic acknowledgement loss then real SQLite original cold pending and two actual App Resume refusals, zero new provider calls")
}

func TestSkillResourceStageNonordinaryFailsBeforeDispatch(t *testing.T) {
	for _, arm := range []string{"preassigned", "session", "parent", "formal", "mcp", "hook", "delegate", "overlap", "evaluation"} {
		t.Run(arm, func(t *testing.T) {
			s, cfg, ws, state, _, _, _, p := stageAppFixture(t)
			o := RunOptions{Task: "ordinary test", Workspace: ws, StateDir: state, Config: cfg}
			switch arm {
			case "preassigned":
				o.PreassignedRunID = domain.NewRunID()
			case "session":
				o.SessionID = "session"
			case "parent":
				o.ParentRunID = domain.NewRunID()
			case "formal":
				s.manualSkillStart = &manualSkillStartRequest{}
			case "mcp":
				o.Config.MCP = &config.MCPConfig{}
			case "hook":
				o.Config.Hooks = []config.HookConfig{{ID: "fixture", Event: "run_finished", Enabled: true}}
			case "delegate":
				o.Config.Tools.DelegateAsync = true
			case "overlap":
				o.Config.Skills.ExtraDirs = []string{ws}
			case "evaluation":
				o.DisableUserInstructions = true
			}
			_, e := s.Run(t.Context(), o)
			if e == nil || p.calls.Load() != 0 {
				t.Fatalf("nonordinary stage config dispatched: substitute_requests=%d err=%v", p.calls.Load(), e)
			}
			assertStateDirEmpty(t, state)
		})
	}
}

// Swap only the test's pre-copied closed state during the actual Resume
// provider-construction window, after the original Boot journal/lease opens.
func TestSkillResourceStageRejectsPhysicalResumeOwnerReplacement(t *testing.T) {
	s, cfg, ws, state, _, dst, _, provider := stageAppFixture(t)
	ctx := t.Context()
	run, e := s.Run(ctx, RunOptions{Task: "Load exact external fixture.", Workspace: ws, StateDir: state, Config: cfg})
	var askErr *ports.WaitingApprovalError
	if !errors.As(e, &askErr) || run.ID == "" || provider.calls.Load() != 2 {
		t.Fatal("original stage Ask missing", e)
	}
	original, e := s.Inspect(ctx, ws, state, cfg, run.ID, true)
	if e != nil || original.Projection.PendingApproval == nil {
		t.Fatal("original pending absent", e)
	}
	ask := original.Projection.PendingApproval
	clone, moved := state+"-clone", state+"-original"
	if e := os.Mkdir(clone, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.CopyFS(clone, os.DirFS(state)); e != nil {
		t.Fatal(e)
	}
	copyView, e := s.Inspect(ctx, ws, clone, cfg, run.ID, true)
	if e != nil || !reflect.DeepEqual(copyView.Events, original.Events) {
		t.Fatal("test clone was not exact original prefix", e)
	}
	originInfo, e := os.Stat(state)
	if e != nil {
		t.Fatal(e)
	}
	cloneInfo, e := os.Stat(clone)
	if e != nil || os.SameFile(originInfo, cloneInfo) {
		t.Fatal("test clone not independent", e)
	}
	swapped := false
	s.NewProvider = func(config.Config) (ports.Provider, error) {
		if swapped {
			return nil, errors.New("unexpected duplicate provider creation")
		}
		if e := os.Rename(state, moved); e != nil {
			return nil, e
		}
		if e := os.Rename(clone, state); e != nil {
			return nil, e
		}
		swapped = true
		return provider, nil
	}
	_, e = s.Resume(ctx, ResumeOptions{RunID: run.ID, Workspace: ws, StateDir: state, Config: cfg, Approval: ports.Approval{Fingerprint: ask.Fingerprint, Approve: true}})
	current, ce := s.Inspect(ctx, ws, state, cfg, run.ID, true)
	prior, pe := s.Inspect(ctx, ws, moved, cfg, run.ID, true)
	_, targetErr := os.Lstat(dst)
	unchangedCurrent := ce == nil && reflect.DeepEqual(current.Events, original.Events)
	unchangedPrior := pe == nil && reflect.DeepEqual(prior.Events, original.Events)
	t.Logf("owner test swapped=%v target_exists=%v original_prefix_unchanged=%v replacement_prefix_unchanged=%v substitute_requests=%d", swapped, targetErr == nil, unchangedPrior, unchangedCurrent, provider.calls.Load())
	if !swapped || !errors.Is(e, errResourceStagingScope) || !os.IsNotExist(targetErr) || !unchangedCurrent || !unchangedPrior || provider.calls.Load() != 2 {
		t.Fatal("physical owner replacement not refused at exact scope boundary", e)
	}
}
