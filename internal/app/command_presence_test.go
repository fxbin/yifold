package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

func TestCommandPresenceAppRegistryOptIn(t *testing.T) {
	for _, preset := range []string{config.PresetCoding, config.PresetReadOnly, config.PresetMinimal, config.PresetBenchmark, config.PresetAssistant, config.PresetSideSession} {
		for _, enabled := range []bool{false, true} {
			registry, err := tools.NewRegistry(presetTools(tools.Workspace{}, tools.ExecCommand{}, preset, config.ToolsConfig{CommandPresence: enabled})...)
			if err != nil {
				t.Fatal(err)
			}
			exposed := false
			for _, spec := range registry.Specs() {
				if spec.Name == "command_presence" {
					exposed = true
				}
			}
			if exposed != (enabled && preset == config.PresetCoding) {
				t.Fatalf("wrong optional tool surface for %s %t: %t", preset, enabled, exposed)
			}
			if !enabled {
				got, err := registry.Fingerprint()
				want, wantErr := FrozenToolRegistryFingerprint(preset)
				if err != nil || wantErr != nil || got != want {
					t.Fatal("default surface differs existing frozen registry", preset, err, wantErr)
				}
			}
		}
	}
}

type commandPresenceSequenceProvider struct {
	calls   int
	private string
}

func (p *commandPresenceSequenceProvider) Stream(_ context.Context, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.calls++
	exposed := false
	for _, tool := range request.Tools {
		if tool.Name == "command_presence" {
			exposed = true
		}
	}
	if !exposed {
		return errors.New("optional presence tool missing runtime declaration")
	}
	call := ports.ToolCall{ID: fmt.Sprintf("presence-fixture-%d", p.calls)}
	switch p.calls {
	case 1:
		call.Name = "command_presence"
		call.Arguments = json.RawMessage(`{"names":["private-fixture-command"]}`)
	case 2:
		found := false
		for _, message := range request.Messages {
			if message.Role != "tool" {
				continue
			}
			var result contract.ToolResult
			if json.Unmarshal([]byte(message.Content), &result) != nil || !result.OK || result.Truncated ||
				!strings.Contains(string(result.Data), "unconfirmed") || strings.Contains(message.Content, p.private) ||
				strings.Contains(message.Content, "UNEXPECTED_EXECUTION") {
				return errors.New("private PATH candidate or body leaked")
			}
			found = true
		}
		if !found {
			return errors.New("missing original metadata observation")
		}
		call.Name = "exec_command"
		call.Arguments = json.RawMessage(`{"argv":["private-fixture-command","--help"]}`)
	default:
		return errors.New("ordinary execution was not stopped at original approval")
	}
	if err := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &call}); err != nil {
		return err
	}
	return emitTestCompletion(emit)
}

// 实际 App/Loop/Journal：用户启用只读候选观察，不代表接下来的 --help 可执行。
func TestCommandPresenceActualRunKeepsExecAsk(t *testing.T) {
	workspace, stateDir, private := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("PATH", private)
	marker := filepath.Join(workspace, "should-not-run")
	body := "#!/bin/sh\nprintf UNEXPECTED_EXECUTION > " + marker + "\n"
	if err := os.WriteFile(filepath.Join(private, "private-fixture-command"), []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := withTestProvider(config.Defaults())
	cfg.Tools.CommandPresence = true
	cfg.Policy.Exec = "ask"
	provider := &commandPresenceSequenceProvider{private: private}
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return provider, nil }}
	run, err := service.Run(t.Context(), RunOptions{Task: "Observe named local command candidate; do not approve execution automatically.", Workspace: workspace, StateDir: stateDir, Config: cfg})
	var waiting *ports.WaitingApprovalError
	if !errors.As(err, &waiting) || waiting == nil || waiting.OperationID == "" || waiting.Fingerprint == "" || run.ID == "" || provider.calls != 2 {
		t.Fatalf("normal exec ask missing: run=%s calls=%d err=%v", run.ID, provider.calls, err)
	}
	view, err := service.Inspect(t.Context(), workspace, stateDir, cfg, run.ID, true)
	if err != nil || view.Projection.ID != run.ID {
		t.Fatal(err)
	}
	var started, finished, execStarted, execApproval int
	for _, e := range view.Events {
		var data struct {
			ToolName        string `json:"tool_name"`
			SideEffectClass string `json:"side_effect_class"`
		}
		if json.Unmarshal(e.Payload, &data) != nil {
			t.Fatal("invalid journal payload")
		}
		if e.Type == domain.EventOperationStarted {
			if data.ToolName == "command_presence" && data.SideEffectClass == "none" {
				started++
			}
			if data.ToolName == "exec_command" {
				execStarted++
			}
		}
		if e.Type == domain.EventOperationSucceeded && data.ToolName == "command_presence" {
			finished++
		}
		if e.Type == domain.EventApprovalRequested && e.OperationID != nil && *e.OperationID == waiting.OperationID {
			execApproval++
		}
	}
	if started != 1 || finished != 1 || execStarted != 0 || execApproval != 1 {
		t.Fatalf("wrong journal observation/authority: started=%d finished=%d process-start=%d ask=%d", started, finished, execStarted, execApproval)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("metadata query or unapproved help executed", err)
	}
	if got, err := os.ReadFile(filepath.Join(private, "private-fixture-command")); err != nil || string(got) != body {
		t.Fatal("private candidate changed", err)
	}
}

// 同一正式工作流的 coding 节点可观察候选，但派生只读节点必须收窄，而不能阻断原合法流程。
func TestCommandPresenceMixedWorkflowDerivedReadonly(t *testing.T) {
	base := withTestProvider(config.Defaults())
	base.Tools.CommandPresence = true
	base.Policy.Exec = "ask"
	definition := WorkflowDefinition{Nodes: []WorkflowNode{
		{ID: "work", Kind: workflow.StepKindExecute, Prompt: "observe approved capability", MaxAttempts: 1},
		{ID: "inspect", Kind: workflow.StepKindExecute, Prompt: "inspect local result only", ReadOnly: true, MaxAttempts: 1},
	}}
	if err := validateWorkflowRuntime(definition, base); err != nil {
		t.Fatalf("mixed coding/read-only workflow rejected: %v", err)
	}
	for _, node := range definition.Nodes {
		derived, err := workflowConfiguredNode(base, &definition, node)
		if err != nil {
			t.Fatal(err)
		}
		exposed := false
		registry, err := tools.NewRegistry(presetTools(tools.Workspace{}, tools.ExecCommand{}, derived.Preset, derived.Tools)...)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range registry.Specs() {
			if spec.Name == "command_presence" {
				exposed = true
			}
		}
		if node.ReadOnly {
			if derived.Preset != config.PresetReadOnly || derived.Policy.Exec != "deny" || derived.Policy.Write != "deny" || derived.Tools.CommandPresence || exposed {
				t.Fatalf("derived read-only inherited coding capability: %+v", derived.Tools)
			}
		} else if !derived.Tools.CommandPresence || !exposed || derived.Fingerprint() != base.Fingerprint() {
			t.Fatal("ordinary coding node lost the explicit capability")
		}
	}
	if !base.Tools.CommandPresence || base.Policy.Exec != "ask" {
		t.Fatal("derived lookup altered parent config")
	}
	direct := base
	direct.Preset = config.PresetReadOnly
	direct.Policy.Exec, direct.Policy.Write = "deny", "deny"
	direct.Verification.Commands = nil
	if config.Validate(direct) == nil {
		t.Fatal("direct read-only+command_presence should remain invalid")
	}
}
