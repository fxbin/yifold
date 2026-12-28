package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func finiteOrdinaryMCPDefinition(t *testing.T) WorkflowDefinition {
	t.Helper()
	ac, e := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: "local-proof", Statement: "actual local fixture", Required: true, Checks: []string{"local-proof"}}})
	if e != nil {
		t.Fatal(e)
	}
	return WorkflowDefinition{ID: taskPlanDefinitionID(TaskID(domain.NewID("task"))), MaxModelRequests: 7, Verification: &ac, Nodes: []WorkflowNode{{ID: taskWorkerStepID, Kind: workflow.StepKindExecute, MaxAttempts: 1}, {ID: taskProgramStepID, Kind: workflow.StepKindVerify, MaxAttempts: 1}, {ID: taskReviewStepID, Kind: workflow.StepKindReview, MaxAttempts: 1}, {ID: "accept", Kind: workflow.StepKindAccept, MaxAttempts: 1}}}
}

// 真Boot惰性装配：旧Program注册MCP入口，并非实际外部调用。新固定Program必须连
// registry/catalog都不组装；Worker原能力及独立Reviewer权限原样保留。
func TestOrdinaryMCPProgramBootIsolation(t *testing.T) {
	var physical atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { physical.Add(1) }))
	defer peer.Close()
	base := withTestProvider(config.Defaults())
	base.Policy.Write, base.Policy.Exec = "ask", "ask"
	base.MCP = &config.MCPConfig{Servers: []config.MCPServerConfig{{Name: "fixture", Transport: config.MCPTransportHTTP, URL: peer.URL, Exposure: config.MCPExposureDeferred, ConnectPolicy: "ask", CallPolicy: "ask"}}}
	// Use a fixed independent command (not executed by this Boot-only test).
	base.Verification.Commands = []config.VerificationCommand{{ID: "local-proof", Argv: []string{"/bin/echo", "proof"}, CWD: "."}}
	def := finiteOrdinaryMCPDefinition(t)
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return &finalProvider{}, nil }}
	original := base.Fingerprint()
	for i, node := range def.Nodes[:3] {
		derived, e := workflowConfiguredNode(base, &def, node)
		if e != nil {
			t.Fatal(e)
		}
		boot, e := service.assembleBoot(t.TempDir(), t.TempDir(), derived, nil)
		if e != nil {
			t.Fatal(e)
		}
		names := boot.Registry.Names()
		has := slices.Contains(names, "mcp_discover") && slices.Contains(names, "tool_search") && boot.MCP != nil
		if e = boot.Close(); e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			if !has || derived.MCP == nil || len(derived.Verification.Commands) != 0 || derived.Policy.Exec != "ask" {
				t.Fatal("Worker lost original configured capability")
			}
		} else if i == 1 {
			if has || derived.MCP != nil || boot.MCP != nil || slices.Contains(names, "mcp_discover") || slices.Contains(names, "tool_search") || !reflect.DeepEqual(derived.Verification.Commands, base.Verification.Commands) || derived.Policy.Exec != "ask" || derived.Fingerprint() == original {
				t.Fatalf("fixed Program assembled MCP: %v", names)
			}
		} else if has || derived.MCP != nil || boot.MCP != nil || slices.Contains(names, "exec_command") || slices.Contains(names, "mcp_discover") || derived.Preset != config.PresetReadOnly || derived.Policy.Write != "deny" || derived.Policy.Exec != "deny" {
			t.Fatal("independent Review not isolated")
		}
	}
	if manualSkillStartConfigValid(base) {
		t.Fatal("manual selected skill plus MCP must stay forbidden")
	}
	direct := base
	direct.Verification.Commands = nil
	if config.ApplyPreset(&direct, config.PresetReadOnly) == nil {
		t.Fatal("direct read-only plus enabled MCP still must reject")
	}
	if physical.Load() != 0 || base.MCP == nil || base.Fingerprint() != original {
		t.Fatal("Boot changed parent or connected")
	}
	// Old generic and no-cap families remain unchanged.
	for _, mutate := range []func(*WorkflowDefinition){func(d *WorkflowDefinition) { d.ID = "ordinary-generic" }, func(d *WorkflowDefinition) { d.MaxModelRequests = 0 }, func(d *WorkflowDefinition) { d.IssueSourceDigest = "sha256:" + strings.Repeat("a", 64) }} {
		d := def
		mutate(&d)
		cfg, e := workflowConfiguredNode(base, &d, d.Nodes[1])
		if e != nil || cfg.Fingerprint() != original || cfg.MCP == nil {
			t.Fatal("unrelated definition changed")
		}
	}
}

func TestLegacyMCPProgramFixedEvidenceBoundary(t *testing.T) {
	def := finiteOrdinaryMCPDefinition(t)
	node := def.Nodes[1]
	id := workflow.ID(domain.NewID("wf"))
	subject := "sha256:" + strings.Repeat("b", 64)
	plan := workflowScriptPlan{Version: workflowScriptPlanVersion, Kind: workflowVerifyPlanKind, WorkflowID: string(id), StepID: node.ID, Acceptance: def.Verification, SubjectVersion: subject}
	if !legacyMCPProgramPlanMatches(plan, &def, id, node, subject) {
		t.Fatal("valid exact historical plan rejected")
	}
	for _, mutate := range []func(*workflowScriptPlan){func(p *workflowScriptPlan) { p.WorkflowID = "different" }, func(p *workflowScriptPlan) { p.StepID = "worker" }, func(p *workflowScriptPlan) { p.SubjectVersion = "different" }, func(p *workflowScriptPlan) { p.Acceptance = nil }, func(p *workflowScriptPlan) { p.Kind = workflowScriptPlanKind }, func(p *workflowScriptPlan) { p.Argv = []string{"not-fixed"} }} {
		v := plan
		mutate(&v)
		if legacyMCPProgramPlanMatches(v, &def, id, node, subject) {
			t.Fatal("wrong legacy plan accepted")
		}
	}
	fixed := []domain.Event{{Type: domain.EventOperationStarted, Payload: json.RawMessage(`{"tool_name":"exec_command"}`)}, {Type: domain.EventOperationReconciled}}
	if !legacyMCPProgramHistoryFixed(fixed) {
		t.Fatal("fixed exec/reconcile fact rejected")
	}
	for _, bad := range []domain.Event{{Type: domain.EventModelRequestStarted}, {Type: domain.EventToolCallProposed}, {Type: domain.EventOperationStarted, Payload: json.RawMessage(`{"tool_name":"mcp_discover"}`)}} {
		if legacyMCPProgramHistoryFixed(append(append([]domain.Event{}, fixed...), bad)) {
			t.Fatal("legacy dynamic capability accepted")
		}
	}
}
