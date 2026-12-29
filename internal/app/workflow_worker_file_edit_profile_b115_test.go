package app

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
)

func b115StageDefinition(t *testing.T) WorkflowDefinition {
	t.Helper()
	d := finiteOrdinaryMCPDefinition(t)
	d.SchemaVersion = workflow.DefinitionSchemaVersion
	d.Revision = 1
	d.Name = "file-only worker fixture"
	d.WorkspaceHash = "sha256:" + strings.Repeat("a", 64)
	d.Nodes[0].Prompt = "Read then propose one precise patch."
	d.Nodes[1].Inputs = []string{"worker"}
	// Exercise the serialized new profile through the frozen definition representation.
	data, err := json.Marshal(d.Nodes[0])
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err = json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["capability_profile"] = "file_edit_only"
	data, err = json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &d.Nodes[0]); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestB115FileEditWorkerStageDerivation(t *testing.T) {
	base := withTestProvider(config.Defaults())
	base.Policy.Write, base.Policy.Exec = "ask", "ask"
	base.Verification.Commands = []config.VerificationCommand{{ID: "local-proof", Argv: []string{"/usr/bin/true"}, CWD: "."}}
	base.Verification.AutoAfterPatch = true
	d := b115StageDefinition(t)
	fp := base.Fingerprint()
	before, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := workflowConfiguredNode(base, &d, d.Nodes[0])
	if err != nil {
		t.Fatal(err)
	}
	if worker.Policy.Exec != "deny" || worker.Policy.Write != "ask" || len(worker.Policy.EnvAllow) != 0 || len(worker.Verification.Commands) != 0 || worker.Verification.AutoAfterPatch {
		t.Fatalf("Worker stage escaped file-only constraint: write=%s exec=%s env_count=%d cmd_count=%d auto=%t", worker.Policy.Write, worker.Policy.Exec, len(worker.Policy.EnvAllow), len(worker.Verification.Commands), worker.Verification.AutoAfterPatch)
	}
	tools, err := json.Marshal(worker.Tools)
	if err != nil || !strings.Contains(string(tools), `"file_edit_only":true`) {
		t.Fatal("Worker profile was not applied", err, string(tools))
	}
	if worker.Fingerprint() == fp {
		t.Fatal("Worker restriction did not enter configuration fingerprint")
	}
	program, err := workflowConfiguredNode(base, &d, d.Nodes[1])
	if err != nil || program.Policy.Exec != "ask" || !reflect.DeepEqual(program, base) {
		t.Fatal("Program original config changed", err)
	}
	review, err := workflowConfiguredNode(base, &d, d.Nodes[2])
	if err != nil || review.Policy.Write != "deny" || review.Policy.Exec != "deny" || !review.Tools.VerificationFilesOnly {
		t.Fatal("Review lost independent read-only shape", err)
	}
	after, err := json.Marshal(d)
	if err != nil || string(before) != string(after) || base.Fingerprint() != fp {
		t.Fatal("base or frozen definition mutated")
	}
}
