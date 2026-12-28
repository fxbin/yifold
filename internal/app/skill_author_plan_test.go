//go:build darwin || linux

package app

import (
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSkillAuthorPlanColdUsesOriginalReceiptLimit(t *testing.T) {
	path := func() string {
		t.Helper()
		r, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	ws, source, state := path(), path(), path()
	cfg := config.Defaults()
	cfg.Provider.Model = "fixture"
	cfg.Provider.BaseURL = "http://127.0.0.1:1/v1"
	cfg.Skills = &config.SkillsConfig{Enabled: true}
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/true"}}}
	scope := TaskScope{Workspace: ws, StateDir: state, Config: cfg}
	svc := Service{}
	criterion := contract.AcceptanceCriterion{ID: "check", Statement: "Synthetic independent fixed check", Required: true, Checks: []string{"check"}}
	created, e := svc.CreateTask(t.Context(), scope, TaskDefinition{Goal: "Synthetic author only", Criteria: []contract.AcceptanceCriterion{criterion}})
	if e != nil {
		t.Fatal(e)
	}
	q := SkillAuthorDraftQuery{Learning: SkillLearningQuery{WorkspaceHash: created.WorkspaceHash, RunID: domain.NewRunID()}, CommandDigest: "sha256:" + strings.Repeat("a", 64), CandidateName: "fixture-name", CheckID: "check", MaxModelRequests: 4}
	d := SkillAuthorCreateDecision{ReviewDigest: "sha256:" + strings.Repeat("b", 64), AcceptedAt: time.Now().UTC(), Reason: "explicit isolated original author receipt"}
	s, e := resolveAuthorCreateScope(source, scope, q.Learning.RunID, q.CommandDigest)
	if e != nil {
		t.Fatal(e)
	}
	dg, e := canonicaljson.Fingerprint("yifold.skill-author-create.definition.v1", created.Definition)
	if e != nil {
		t.Fatal(e)
	}
	rec := authorCreateReceipt{Version: 1, Key: s.key, Decision: d, DefinitionDigest: dg, ReviewConfigFingerprint: cfg.Fingerprint(), ReviewedMaxModelRequests: 4, TaskID: created.ID, CreatedAt: created.CreatedAt}
	body, e := canonicaljson.Marshal(rec)
	if e != nil {
		t.Fatal(e)
	}
	root, _, e := s.open(true)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	if e = writeResidentReceipt(root, s.slot, body); e != nil {
		t.Fatal(e)
	}
	// Generic save is a separate explicit authorization. The historical query
	// observes its exact original identity rather than attributing it to a special call.
	plan, e := svc.PreviewTaskPlanWithLimit(t.Context(), scope, created.ID, 0, 4)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = svc.ReadSkillAuthorPlan(t.Context(), source, scope, q.Learning.RunID, q.CommandDigest, d, plan.Digest); e == nil {
		t.Fatal("unsaved plan was reported")
	}
	saved, e := svc.SaveTaskPlanWithLimit(t.Context(), scope, created.ID, 1, 0, plan.Digest, 4)
	if e != nil {
		t.Fatal(e)
	}
	obs, e := svc.ReadSkillAuthorPlan(t.Context(), source, scope, q.Learning.RunID, q.CommandDigest, d, plan.Digest)
	if e != nil || obs.Status != "definition_observed" || obs.Current == nil || obs.Current.WorkflowBinding != nil || obs.Definition == nil {
		t.Fatalf("exact saved original plan missing: %+v %v", obs, e)
	}
	wrong := d
	wrong.Reason = "different reason"
	if _, e = svc.ReadSkillAuthorPlan(t.Context(), source, scope, q.Learning.RunID, q.CommandDigest, wrong, plan.Digest); e == nil {
		t.Fatal("wrong original decision accepted")
	}
	if _, e = svc.ReadSkillAuthorPlan(t.Context(), source, scope, q.Learning.RunID, q.CommandDigest, d, "sha256:"+strings.Repeat("f", 64)); e == nil {
		t.Fatal("wrong plan digest accepted")
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: saved.Revision, Digest: plan.Digest}
	// Simulate the post-save candidate drift at the special binding boundary.
	// A fresh check must be inside the actual workspace lock: prove that trying
	// to take the same lock from the guarded callback is denied.
	candidate := filepath.Join(ws, "candidate-skill", q.CandidateName)
	if e = os.MkdirAll(candidate, 0700); e != nil {
		t.Fatal(e)
	}
	drift := filepath.Join(candidate, "SKILL.md")
	if e = os.WriteFile(drift, []byte("test drift"), 0600); e != nil {
		t.Fatal(e)
	}
	check := func(locked TaskScope, hash string) error {
		if lease, err := acquireWorkspaceLock(locked.StateDir, hash); err == nil {
			lease.Release()
			t.Fatal("special preparation proof ran outside workspace lock")
		}
		if _, err := os.Lstat(drift); !os.IsNotExist(err) {
			return ErrTaskConflict
		}
		return nil
	}
	if _, e = svc.prepareAuthorPlanBinding(t.Context(), scope, created.ID, anchor, cfg.Fingerprint(), check); e == nil {
		t.Fatal("drift permitted binding after saved plan")
	}
	if obs, e = svc.ReadSkillAuthorPlan(t.Context(), source, scope, q.Learning.RunID, q.CommandDigest, d, plan.Digest); e != nil || obs.Status != "definition_observed" || obs.Current.WorkflowBinding != nil {
		t.Fatal("saved plan after rejected guard not exactly cold readable", e)
	}
	if e = os.Remove(drift); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.prepareAuthorPlanBinding(t.Context(), scope, created.ID, anchor, cfg.Fingerprint(), check); e != nil {
		t.Fatal(e)
	}
	obs, e = svc.ReadSkillAuthorPlan(t.Context(), source, scope, q.Learning.RunID, q.CommandDigest, d, plan.Digest)
	if e != nil || obs.Status != "prepared_observed" || obs.Current == nil || obs.Current.WorkflowBinding == nil || obs.Current.WorkflowBinding.Attached {
		t.Fatalf("prepared exact original plan not found: %+v %v", obs, e)
	}
}
