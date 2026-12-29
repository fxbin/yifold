//go:build darwin || linux

package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type goalDAGPreparedMatchFixtureV1 struct {
	parent     TaskScope
	child      TaskScope
	current    task.Task
	witness    *goalDAGLiveWitnessV1
	definition []byte
	coords     goalDAGFirstWorkerCoordinatesV1
}

func newGoalDAGPreparedMatchFixtureV1(t *testing.T) goalDAGPreparedMatchFixtureV1 {
	t.Helper()
	f, p, g := dagPrepareFixtureV1(t)
	item := f.items[0]
	attempt, err := f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
	if err != nil || attempt.Witness == nil {
		t.Fatal("live claim", err)
	}
	out, err := f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, attempt.Witness)
	if err != nil || !out.Prepared {
		t.Fatal("original preparation", err)
	}
	digest := strings.TrimPrefix(out.Task.WorkflowBinding.DefinitionArtifact.SHA256, "sha256:")
	raw, err := os.ReadFile(filepath.Join(manifestArtifactRoot(item.Scope.StateDir, out.Task.WorkspaceHash), "sha256", digest[:2], digest))
	if err != nil {
		t.Fatal(err)
	}
	return goalDAGPreparedMatchFixtureV1{parent: f.parent, child: item.Scope, current: out.Task, witness: attempt.Witness, definition: raw,
		coords: goalDAGFirstWorkerCoordinatesV1{RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session")}}
}
func dagMatchCreationV1(t *testing.T, f goalDAGPreparedMatchFixtureV1, p workflow.RunCreatedPayload) workflow.Event {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	event, err := workflow.NewEvent(workflow.EventDraft{WorkflowID: workflow.GoalDAGClaimWorkflowIDV1(p.GoalDAGClaimIntent.ClaimDigest),
		WorkspaceHash: f.current.WorkspaceHash, Type: workflow.EventRunCreated, Payload: raw, OccurredAt: time.Now().UTC()}, 1, workflow.GenesisHash)
	if err != nil {
		t.Fatalf("synthetic structural creation: %v", err)
	}
	return event
}
func TestGoalDAGPreparedWorkflowMatchV1Exact(t *testing.T) {
	f := newGoalDAGPreparedMatchFixtureV1(t)
	before := goalDAGSnapshotV1(t, f.parent, f.child)
	p, err := goalDAGPreparedWorkflowPayloadV1(f.current, f.definition, f.child.Config, f.witness, f.coords)
	if err != nil {
		t.Fatal(err)
	}
	event := dagMatchCreationV1(t, f, p)
	if err = validateGoalDAGPreparedWorkflowCreationV1(f.current, event, f.definition, f.child.Config, f.witness, f.coords); err != nil {
		t.Fatal("exact marker refused", err)
	}
	if p.GoalDAGClaimIntent.WorkerRunID != string(f.coords.RunID) || p.GoalDAGClaimIntent.WorkerCreationEventID != f.coords.CreationEventID ||
		p.GoalDAGClaimIntent.WorkerConfigFingerprint == f.child.Config.Fingerprint() {
		t.Fatal("worker coordinates or effective file-edit config not bound")
	}
	// A pure successful match never creates a Workflow/Run or consumes dispatch.
	if f.witness.phase.Load() != goalDAGLivePreparedV1 {
		t.Fatal("matcher changed witness phase")
	}
	after := goalDAGSnapshotV1(t, f.parent, f.child)
	if len(after) != len(before) {
		t.Fatal("matcher created state")
	}
	for k, v := range before {
		if after[k] != v {
			t.Fatal("matcher modified state")
		}
	}
}

func TestGoalDAGPreparedWorkflowMatchV1RejectsStructurallyValidSubstitutions(t *testing.T) {
	f := newGoalDAGPreparedMatchFixtureV1(t)
	alt := "sha256:" + strings.Repeat("e", 64)
	for name, change := range map[string]func(*workflow.RunCreatedPayload){
		"goal":            func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.GoalID = domain.NewID("task") },
		"goal_revision":   func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.GoalRevision++ },
		"parent_scope":    func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.ParentScopeDigest = alt },
		"graph":           func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.GraphDigest = alt },
		"grant":           func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.GrantDigest = alt },
		"node":            func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.NodeDigest = alt },
		"claim":           func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.ClaimDigest = alt },
		"goal_criterion":  func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.GoalCriterionID = "substituted" },
		"child_criterion": func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.ChildCriterionID = "substituted" },
		"prepared_rev": func(p *workflow.RunCreatedPayload) {
			p.GoalDAGClaimIntent.ChildTaskRevision++
			p.GoalDAGClaimIntent.PreparedRevision++
		},
		"prepared_digest":     func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.PreparedTaskDigest = alt },
		"binding_digest":      func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.BindingDigest = alt },
		"physical_scope":      func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.ChildPhysicalScopeDigest = alt },
		"reviewed_plan":       func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.ReviewedPlanDigest = alt },
		"model_cap":           func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.MaxModelRequests++ },
		"run":                 func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.WorkerRunID = string(domain.NewRunID()) },
		"creation_event":      func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.WorkerCreationEventID = domain.NewID("evt") },
		"worker_config":       func(p *workflow.RunCreatedPayload) { p.GoalDAGClaimIntent.WorkerConfigFingerprint = alt },
		"session":             func(p *workflow.RunCreatedPayload) { p.SessionID = domain.NewID("session") },
		"definition_revision": func(p *workflow.RunCreatedPayload) { p.Definition.Revision++ },
		"config": func(p *workflow.RunCreatedPayload) {
			p.ConfigFingerprint = alt
			p.PlanSHA256 = workflow.GoalDAGClaimPlanSHA256V1(p.Steps, p.Definition.Artifact.SHA256, p.ConfigFingerprint)
		},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := goalDAGPreparedWorkflowPayloadV1(f.current, f.definition, f.child.Config, f.witness, f.coords)
			if err != nil {
				t.Fatal(err)
			}
			change(&p)
			event := dagMatchCreationV1(t, f, p)
			// These are actual structurally valid B130 events, not malformed test input.
			if _, err = workflow.Project([]workflow.Event{event}); err != nil {
				t.Fatal("substitution not structurally valid", err)
			}
			if err = validateGoalDAGPreparedWorkflowCreationV1(f.current, event, f.definition, f.child.Config, f.witness, f.coords); err == nil {
				t.Fatal("substitute marker accepted")
			}
		})
	}
}

func TestGoalDAGPreparedWorkflowMatchV1RejectsWitnessAndDefinitionDrift(t *testing.T) {
	f := newGoalDAGPreparedMatchFixtureV1(t)
	p, err := goalDAGPreparedWorkflowPayloadV1(f.current, f.definition, f.child.Config, f.witness, f.coords)
	if err != nil {
		t.Fatal(err)
	}
	event := dagMatchCreationV1(t, f, p)
	fake := &goalDAGLiveWitnessV1{self: f.witness, record: f.witness.record, grant: f.witness.grant, preparedTaskDigest: f.witness.preparedTaskDigest, preparedBindingDigest: f.witness.preparedBindingDigest, preparedRevision: f.witness.preparedRevision, preparedWorkflowID: f.witness.preparedWorkflowID}
	fake.phase.Store(goalDAGLivePreparedV1)
	for _, w := range []*goalDAGLiveWitnessV1{nil, fake} {
		if err = validateGoalDAGPreparedWorkflowCreationV1(f.current, event, f.definition, f.child.Config, w, f.coords); err == nil {
			t.Fatal("cold or copied witness accepted")
		}
	}
	bad := f.current
	bad.UpdatedAt = bad.UpdatedAt.Add(time.Nanosecond)
	if bad.ValidateSchema() != nil {
		t.Fatal("prepared test mutation must remain structurally valid")
	}
	if err = validateGoalDAGPreparedWorkflowCreationV1(bad, event, f.definition, f.child.Config, f.witness, f.coords); err == nil {
		t.Fatal("prepared Task drift accepted")
	}
	badBytes := append(bytes.Clone(f.definition), ' ')
	if err = validateGoalDAGPreparedWorkflowCreationV1(f.current, event, badBytes, f.child.Config, f.witness, f.coords); err == nil {
		t.Fatal("definition bytes drift accepted")
	}
	cfg := f.child.Config
	cfg.Provider.Model = "substituted"
	if err = validateGoalDAGPreparedWorkflowCreationV1(f.current, event, f.definition, cfg, f.witness, f.coords); err == nil {
		t.Fatal("base config drift accepted")
	}
	coords := f.coords
	coords.RunID = domain.NewRunID()
	if err = validateGoalDAGPreparedWorkflowCreationV1(f.current, event, f.definition, f.child.Config, f.witness, coords); err == nil {
		t.Fatal("independent coordinates substituted")
	}
	coords.RunID = ""
	if _, err = goalDAGPreparedWorkflowPayloadV1(f.current, f.definition, f.child.Config, f.witness, coords); err == nil {
		t.Fatal("missing preallocated Run accepted")
	}
	ordinary := f.current
	ordinary.SchemaVersion = task.SchemaVersion
	ordinary.WorkflowBinding = nil
	if _, err = goalDAGPreparedWorkflowPayloadV1(ordinary, f.definition, f.child.Config, f.witness, f.coords); err == nil {
		t.Fatal("ordinary row accepted")
	}
	if !contract.ValidEvidenceDigest(p.GoalDAGClaimIntent.BindingDigest) {
		t.Fatal("binding digest malformed")
	}
}

func TestGoalDAGPreparedWorkflowMatchV1RejectsLivePinDrift(t *testing.T) {
	f := newGoalDAGPreparedMatchFixtureV1(t)
	p, err := goalDAGPreparedWorkflowPayloadV1(f.current, f.definition, f.child.Config, f.witness, f.coords)
	if err != nil {
		t.Fatal(err)
	}
	event := dagMatchCreationV1(t, f, p)
	for _, mode := range []string{"claim_bytes", "grant_bytes", "grant_name"} {
		t.Run(mode, func(t *testing.T) {
			claim, grant := f.witness.claimPin, f.witness.grantPin
			defer func() { f.witness.claimPin, f.witness.grantPin = claim, grant }()
			switch mode {
			case "claim_bytes":
				f.witness.claimPin.Raw = append(bytes.Clone(claim.Raw), ' ')
			case "grant_bytes":
				f.witness.grantPin.Raw = append(bytes.Clone(grant.Raw), ' ')
			case "grant_name":
				f.witness.grantPin.Name = "substituted-grant"
			}
			if err := validateGoalDAGPreparedWorkflowCreationV1(f.current, event, f.definition, f.child.Config, f.witness, f.coords); err == nil {
				t.Fatal("malformed live receipt pin accepted")
			}
		})
	}
}
