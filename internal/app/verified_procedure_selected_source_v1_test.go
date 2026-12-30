//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func b254Prepare(t *testing.T) (Service, TaskScope, *verifiedProcedurePreparedSelectionV1, TaskView) {
	t.Helper()
	ctx := t.Context()
	canonical := func(p string) string {
		v, e := filepath.EvalSymlinks(p)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	cfg := workflowExecConfig(nil)
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/grep", "-qx", b200New, b200Path}}}
	scope := TaskScope{Workspace: canonical(t.TempDir()), StateDir: canonical(t.TempDir()), Config: cfg}
	if e := os.Chmod(scope.StateDir, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(scope.Workspace, b200Path), []byte(b200Old+"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	worker := &b200Provider{readPath: b200Path}
	reviewer := &workflowReviewFixture{path: b200Path, output: `{"findings":[]}`}
	svc := Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		if c.Tools.VerificationFilesOnly {
			return reviewer, nil
		}
		return worker, nil
	}}
	criterion := contract.AcceptanceCriterion{ID: "build", Statement: "synthetic selected criterion", Required: true, Checks: []string{"check"}}
	original, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: "synthetic original update", Criteria: []contract.AcceptanceCriterion{criterion}})
	if e != nil {
		t.Fatal(e)
	}
	started, e := svc.StartTaskWorkflow(ctx, scope, original.ID, TaskWorkflowOptions{Revision: original.Revision})
	if e != nil {
		t.Fatal(e)
	}
	q := acceptedExperienceSelectionB126(t, scope, started)
	completed, e := svc.CompleteTask(ctx, scope, started.ID, started.Revision, q.RunID)
	if e != nil {
		t.Fatal(e)
	}
	selection := TaskMemorySelection{TaskID: completed.ID, Revision: completed.Revision, CriterionID: "build", TTL: time.Hour}
	prev, e := svc.PreviewTaskMemory(ctx, scope, selection)
	if e != nil {
		t.Fatal(e)
	}
	_, e = svc.CaptureTaskMemory(ctx, scope, selection, prev.Digest)
	if e != nil {
		t.Fatal(e)
	}
	cold, e := svc.GetTask(ctx, scope, completed.ID)
	if e != nil {
		t.Fatal(e)
	}
	q = acceptedExperienceSelectionB126(t, scope, cold)
	// Synthetic fixture only: original historical DB private before any target proof/pin.
	wpath := workflowDBPath(scope.StateDir, q.Scope.WorkspaceHash)
	if e := os.Chmod(wpath, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(filepath.Dir(wpath), 0700); e != nil {
		t.Fatal(e)
	}
	scope.Config.Policy.Write = "ask"
	scope.Config.Policy.Exec = "ask"
	trap := Service{NewProvider: func(config.Config) (ports.Provider, error) { t.Fatal("selection assembled Provider"); return nil, nil }}
	makeTarget := func(name string, topic *verifiedExperienceTopicSelectionV1) (*verifiedProcedurePreparedSelectionV1, TaskView) {
		t.Helper()
		target, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: name, Criteria: []contract.AcceptanceCriterion{criterion}})
		if e != nil {
			t.Fatal(e)
		}
		p, e := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, target.ID, 0, 6, WorkerCapabilityProfileFileEditOnly)
		if e != nil {
			t.Fatal(e)
		}
		saved, e := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, target.ID, target.Revision, 0, p.Digest, 6, WorkerCapabilityProfileFileEditOnly)
		if e != nil {
			t.Fatal(e)
		}
		a := TaskPlanReviewAnchor{TaskRevision: target.Revision, DefinitionRevision: saved.Revision, Digest: p.Digest}
		ref, e := trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, a, "build", topic)
		if e != nil {
			t.Fatal(e)
		}
		proc, e := trap.reviewVerifiedExperienceProcedureV1(ctx, scope, q, target.ID, a, "build", topic, ref, ref.Digest, memory.VerifiedProcedureReadBeforeUpdateV1)
		if e != nil {
			t.Fatal(e)
		}
		c, e := trap.newVerifiedExperienceChoiceV1(ctx, scope, q, target.ID, a, "build", topic, ref, ref.Digest)
		if e != nil {
			t.Fatal(e)
		}
		choice, e := trap.writeVerifiedExperienceChoiceV1(ctx, c)
		if e != nil {
			t.Fatal(e)
		}
		live, e := trap.newVerifiedProcedurePreparedSelectionV1(ctx, scope, q, target.ID, a, "build", topic, ref, proc, proc.Digest, choice)
		if e != nil {
			t.Fatal(e)
		}
		prepared, e := trap.prepareReviewedTaskWorkflowColdV1(ctx, scope, target.ID, a, scope.Config.Fingerprint())
		if e != nil {
			t.Fatal(e)
		}
		return live, prepared
	}
	live, prepared := makeTarget("synthetic selected source target", nil)
	return trap, scope, live, prepared
}

// Actual original synthetic native acceptance, selected Task CAS and exact
// B249 append under the fixture's original retained lock and captured FDs.
// This is fixture-only assembly, not a production selection/create route.
type b254Native struct {
	svc                  Service
	scope                TaskScope
	c                    *verifiedProcedurePreparedSelectionV1
	pins                 *verifiedProcedureSourcePinsV1
	held                 *lock.Lock
	actual               task.Task
	taskPin, workflowPin os.FileInfo
	created              workflow.Event
	def, material        []byte
	reviewed             verifiedProcedurePreparedReceiptV1
}

func b254NativeFixture(t *testing.T) b254Native {
	t.Helper()
	svc, scope, c, prepared := b254Prepare(t)
	if !c.used.CompareAndSwap(false, true) {
		t.Fatal("fixture selection already consumed")
	}
	h := c.source.Scope.WorkspaceHash
	held, e := lock.AcquireExistingPinned(workspaceLockPath(scope.StateDir, h), c.lockPin)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = held.Release() })
	var pins *verifiedProcedureSourcePinsV1
	receipt, material, e := svc.readVerifiedProcedurePreparedHeldV1(t.Context(), c, held, nil, &pins)
	if e != nil || pins == nil {
		t.Fatal("actual prior read proof", e)
	}
	t.Cleanup(pins.close)
	tpath, wpath := scope.databasePath(h), workflowDBPath(scope.StateDir, h)
	tpin, e := experienceColdFileV1(tpath)
	if e != nil {
		t.Fatal(e)
	}
	wpin, e := experienceColdFileV1(wpath)
	if e != nil {
		t.Fatal(e)
	}
	row := prepared.Task
	r := task.VerifiedProcedurePreparedReviewV1{Version: receipt.Version, ReviewOnly: receipt.ReviewOnly, TaskID: receipt.TaskID, OriginalRevision: receipt.OriginalRevision, PreparedRevision: receipt.PreparedRevision, WorkflowID: string(receipt.WorkflowID), PreparedTaskDigest: receipt.PreparedTaskDigest, PreparedBindingDigest: receipt.PreparedBindingDigest, PlanDigest: receipt.PlanDigest, ReferenceDigest: receipt.ReferenceDigest, ProcedureDigest: receipt.ProcedureDigest, ChoiceArtifactDigest: receipt.ChoiceArtifactDigest, MaterialSHA256: receipt.MaterialSHA256, MaterialBytes: receipt.MaterialBytes, Digest: receipt.Digest}
	now := time.Now().UTC()
	intent := task.VerifiedProcedureAssistIntentV1{Version: 1, Receipt: r, PreparedUpdatedAt: row.UpdatedAt, SelectedAt: now, ExpiresAt: now.Add(time.Minute), ScopeDigest: c.reference.ScopeDigest}
	if e = row.ReserveVerifiedProcedureAssistV1(intent); e != nil {
		t.Fatal(e)
	}
	result, e := tasksqlite.CommitVerifiedProcedureAssistSelectionV1(t.Context(), tpath, tpin, row)
	if e != nil || !result.Confirmed {
		t.Fatal("native selection CAS", e)
	}
	actual := result.Current
	postTask, e := experienceColdFileV1(tpath)
	if e != nil || !pins.current(t.Context(), held, postTask) {
		t.Fatal("post Task physical source proof", e)
	}
	// Actual original canonical saved target definition bytes (no artifact write).
	store := artifact.Store{Root: manifestArtifactRoot(scope.StateDir, h)}
	body, e := store.OpenBounded(c.definition.Artifact, workflow.MaxDefinitionArtifactBytes)
	if e != nil {
		t.Fatal(e)
	}
	def, e := readWorkflowDefinitionArtifact(scope.StateDir, h, c.definition)
	if e != nil {
		t.Fatal(e)
	}
	cfg, e := workflowConfiguredNode(scope.Config, &def, def.Nodes[0])
	if e != nil {
		t.Fatal(e)
	}
	ad, e := canonicaljson.Fingerprint("yifold.verified-procedure.reserved-task.v1", actual)
	if e != nil {
		t.Fatal(e)
	}
	bd, e := canonicaljson.Fingerprint("yifold.verified-procedure.reserved-binding.v1", *actual.WorkflowBinding)
	if e != nil {
		t.Fatal(e)
	}
	m := &workflow.VerifiedProcedureAssistIntentV1{Version: 1, ApprovalMode: workflow.VerifiedProcedureAssistManualAskV1, TaskID: string(actual.ID), OriginalRevision: receipt.OriginalRevision, PreparedRevision: receipt.PreparedRevision, ReservedRevision: actual.Revision, PreparedReviewDigest: receipt.Digest, SelectionIntentDigest: result.IntentDigest, ReservedTaskDigest: ad, ReservedBindingDigest: bd, SourcePinDigest: pins.digest, ScopeDigest: intent.ScopeDigest, ReviewedPlanDigest: receipt.PlanDigest, AcceptanceDigest: actual.Definition.AcceptanceDigest, MaterialRef: contract.Ref{SHA256: receipt.MaterialSHA256, Bytes: receipt.MaterialBytes, MediaType: "text/plain"}, SelectedAt: intent.SelectedAt, ExpiresAt: intent.ExpiresAt, MaxModelRequests: def.MaxModelRequests, WorkerRunID: string(domain.NewRunID()), WorkerCreationEventID: domain.NewID("evt"), WorkerConfigFingerprint: cfg.Fingerprint()}
	ref := c.definition
	steps := workflowStepSpecs(def)
	p := workflow.RunCreatedPayload{Steps: steps, PlanSHA256: workflow.GoalDAGClaimPlanSHA256V1(steps, ref.Artifact.SHA256, scope.Config.Fingerprint()), ConfigFingerprint: scope.Config.Fingerprint(), AuthorizationSource: workflow.TaskWorkflowAuthorization, Definition: &ref, SessionID: domain.NewID("session"), TaskID: string(actual.ID), VerifiedProcedureAssistIntent: m}
	q := c.source
	source := workflowsqlite.VerifiedProcedureAcceptedSourceAnchorV1{WorkflowID: workflow.ID(q.Workflow.WorkflowID), TaskID: string(q.TaskID), SourcePinDigest: pins.digest, Head: workflowsqlite.ColdWorkflowHeadV1{Sequence: q.Workflow.Sequence, EventHash: strings.TrimPrefix(q.Workflow.EventHash, "sha256:")}, RunIDs: [3]domain.RunID{q.WorkerRunID, q.ProgramRunID, q.RunID}}
	sourceChain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), wpath, wpin, h, source.WorkflowID, &source.Head)
	if e != nil || sourceChain.Snapshot == nil || sourceChain.Snapshot.Definition == nil {
		t.Fatal("original source definition unavailable", e)
	}
	source.Definition = *sourceChain.Snapshot.Definition
	originalPath, e := experienceWorkflowRefPathV1(manifestArtifactRoot(scope.StateDir, h), source.Definition.Artifact.SHA256)
	if e != nil {
		t.Fatal(e)
	}
	original, ok := pins.objects[originalPath]
	if !ok || original.kind != "artifact" {
		t.Fatal("source definition was not captured by original acceptance FD")
	}
	source.DefinitionJSON, e = store.OpenBounded(source.Definition.Artifact, workflow.MaxDefinitionArtifactBytes)
	if e != nil || !experienceArtifactHashV1(originalPath, original.info) {
		t.Fatal("source definition exact bytes unavailable", e)
	}

	draft := workflow.EventDraft{WorkflowID: receipt.WorkflowID, WorkspaceHash: h, Type: workflow.EventRunCreated, Payload: contract.MustEncodeRedactedJSON(p), OccurredAt: time.Now().UTC()}
	event, e := workflowsqlite.AppendVerifiedProcedureAssistCreatedV1(t.Context(), wpath, wpin, draft, source, body, []byte(material))
	if e != nil {
		t.Fatal("actual selected creation fixture", e)
	}
	postWorkflow, e := experienceColdFileV1(wpath)
	if e != nil {
		t.Fatal(e)
	}
	return b254Native{svc: svc, scope: scope, c: c, pins: pins, held: held, actual: actual, taskPin: postTask, workflowPin: postWorkflow, created: event, def: body, material: []byte(material), reviewed: receipt}
}
func TestVerifiedProcedureSelectedSourceLegacyGapB254(t *testing.T) {
	f := b254NativeFixture(t)
	// Old route correctly refuses a now-present special marker. This is the
	// new selected read use case gap, not a reason to weaken the old route.
	if _, e := readAcceptedRunCriterionColdV1(t.Context(), f.scope, f.c.source); e == nil {
		t.Error("old blanket was widened")
	}
	if _, _, e := f.svc.readVerifiedProcedurePreparedHeldV1(t.Context(), f.c, f.held, &f.actual, nil); e == nil {
		t.Error("old prepared absence was widened")
	}
}

func (f b254Native) owner(t *testing.T) *verifiedProcedureSelectedSourceV1 {
	t.Helper()
	p, e := newVerifiedProcedureSelectedSourceV1(t.Context(), f.c, f.pins, f.held, f.actual, f.taskPin, f.workflowPin, f.created, f.def, f.material)
	if e != nil {
		t.Fatal("original selected read owner unavailable", e)
	}
	return p
}
func TestVerifiedProcedureSelectedSourceOriginalFactsB254(t *testing.T) {
	f := b254NativeFixture(t)
	before := experienceFilesB121(t, f.scope.StateDir)
	owner := f.owner(t)
	facts, e := readAcceptedRunCriterionWithSelectedColdV1(t.Context(), f.scope, f.c.source, owner)
	if e != nil || facts.evidence != f.c.reference.Accepted {
		t.Fatal("original accepted source proof drift", e)
	}
	recipe, e := readVerifiedProcedureEvidenceWithSelectedV1(t.Context(), f.scope, f.c.source, f.c.reference, owner)
	if e != nil || !f.c.procedure.MatchesCurrentV1(f.c.reference, recipe, time.Now().UTC()) {
		t.Fatal("original procedural proof drift", e)
	}
	receipt, material, e := f.svc.readVerifiedProcedurePreparedHeldWithSelectedV1(t.Context(), f.c, f.held, &f.actual, nil, owner)
	if e != nil || receipt != f.reviewed || !bytes.Equal([]byte(material), f.material) {
		t.Fatal("selected prepared reread not original exact receipt/material", e)
	}
	if _, e = newVerifiedProcedureSelectedSourceV1(t.Context(), f.c, f.pins, f.held, f.actual, f.taskPin, f.workflowPin, f.created, f.def, f.material); e == nil {
		t.Fatal("same original read owner reminted")
	}
	if f.pins.current(t.Context(), f.held, f.taskPin) {
		t.Fatal("old FD metadata proof silently accepted Workflow append")
	}
	if _, e = readAcceptedRunCriterionColdV1(t.Context(), f.scope, f.c.source); e == nil {
		t.Fatal("old blanket widened")
	}
	if !reflect.DeepEqual(before, experienceFilesB121(t, f.scope.StateDir)) {
		t.Fatal("selected read route changed original state")
	}
}
func TestVerifiedProcedureSelectedSourceNoAliasOrColdMintB254(t *testing.T) {
	f := b254NativeFixture(t)
	owner := f.owner(t)
	stable := experienceFilesB121(t, f.scope.StateDir)
	for _, name := range []string{"copied owner", "wrong source", "wrong marker", "wrong task", "wrong pin digest", "wrong definition", "wrong material", "expired copy", "other lease", "canceled"} {
		t.Run(name, func(t *testing.T) {
			original := *owner
			defer func() { *owner = original }()
			p := owner
			q := f.c.source
			ctx := t.Context()
			switch name {
			case "copied owner":
				copied := *owner
				copied.self = &copied
				p = &copied
			case "wrong source":
				q.WorkerRunID = domain.NewRunID()
			case "wrong marker":
				p.selected.MarkerDigest = "sha256:" + strings.Repeat("f", 64)
			case "wrong task":
				p.actual.Revision++
			case "wrong pin digest":
				p.source.SourcePinDigest = "sha256:" + strings.Repeat("f", 64)
			case "wrong definition":
				p.source.DefinitionJSON = append(append([]byte(nil), p.source.DefinitionJSON...), ' ')
			case "wrong material":
				p.material = []byte("other")
			case "expired copy":
				p.expires = time.Now().UTC().Add(-time.Second)
			case "other lease":
				p.held = nil
			case "canceled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			}
			if e := p.require(ctx, f.scope, q, f.workflowPin); e == nil {
				t.Fatal("wrong current selected witness admitted")
			}
		})
	}
	if !reflect.DeepEqual(stable, experienceFilesB121(t, f.scope.StateDir)) {
		t.Fatal("failed selected proof wrote state")
	}
	// After releasing the exact original live owner, neither the persisted
	// selected event nor identical current pin is a recovery/selection permit.
	if e := f.held.Release(); e != nil {
		t.Fatal(e)
	}
	if e := owner.require(t.Context(), f.scope, f.c.source, f.workflowPin); e == nil {
		t.Fatal("released owner still effective")
	}
	f.pins.close()
	if _, e := newVerifiedProcedureSelectedSourceV1(t.Context(), f.c, f.pins, f.held, f.actual, f.taskPin, f.workflowPin, f.created, f.def, f.material); e == nil {
		t.Fatal("cold owner minted from durable marker")
	}
}
func TestVerifiedProcedureSelectedSourcePhysicalReplacementB254(t *testing.T) {
	for _, what := range []string{"workflow", "source definition", "memory"} {
		t.Run(what, func(t *testing.T) {
			f := b254NativeFixture(t)
			owner := f.owner(t)
			h := f.actual.WorkspaceHash
			path := workflowDBPath(f.scope.StateDir, h)
			if what == "source definition" {
				var e error
				path, e = experienceWorkflowRefPathV1(manifestArtifactRoot(f.scope.StateDir, h), owner.source.Definition.Artifact.SHA256)
				if e != nil {
					t.Fatal(e)
				}
			}
			if what == "memory" {
				path = memoryDBPath(f.scope.StateDir, h)
			}
			pin, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			body, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(path+".replacement", body, pin.Mode().Perm()); e != nil {
				t.Fatal(e)
			}
			if e = os.Rename(path+".replacement", path); e != nil {
				t.Fatal(e)
			}
			current, e := os.Lstat(path)
			if e != nil || os.SameFile(pin, current) {
				t.Fatal("fixture failed same-byte replacement", e)
			}
			stable := experienceFilesB121(t, f.scope.StateDir)
			if _, e := readAcceptedRunCriterionWithSelectedColdV1(t.Context(), f.scope, f.c.source, owner); e == nil {
				t.Fatal("same-byte replacement trusted")
			}
			if !reflect.DeepEqual(stable, experienceFilesB121(t, f.scope.StateDir)) {
				t.Fatal("rejected selected read changed state")
			}
		})
	}
}
