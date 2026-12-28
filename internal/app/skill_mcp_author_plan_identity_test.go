//go:build darwin || linux

package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// 核实际共享MCP plan边界：源审阅事实由独立的固定callback返回，真实目标Task
// SQLite row与O_EXCL claim各自有效且相互匹配，但错误case并非独立审阅的原定义。
// 这是隔离的persisted scope一致性反例，不声称生产API能创建矛盾记录，
// 或此测试自身真实调用MCP/模型；公开源证据链另由CLI隔离E2E验证。
func TestMCPAuthorPlanRequiresOriginalReviewedDefinition(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*TaskDefinition)
	}{
		{"exact", nil},
		{"different-goal", func(d *TaskDefinition) { d.Goal = "Different valid task goal" }},
		{"different-criterion", func(d *TaskDefinition) {
			d.Acceptance = nil
			d.Criteria = []contract.AcceptanceCriterion{{ID: "check", Statement: "Different valid acceptance", Required: true, Checks: []string{"check"}}}
			d.AcceptanceDigest = ""
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			physical := func() string {
				t.Helper()
				p, e := filepath.EvalSymlinks(t.TempDir())
				if e != nil {
					t.Fatal(e)
				}
				return p
			}
			ws, source, state := physical(), physical(), physical()
			cfg := config.Defaults()
			cfg.Provider.Model = "fixture"
			cfg.Provider.BaseURL = "http://127.0.0.1:1/v1"
			cfg.Policy.Write, cfg.Policy.Exec = "ask", "ask"
			cfg.Skills = &config.SkillsConfig{Enabled: true}
			cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/true"}}}
			target := TaskScope{Workspace: ws, StateDir: state, Config: cfg}
			hash, e := WorkspaceHash(ws, cfg)
			if e != nil {
				t.Fatal(e)
			}
			run := domain.NewRunID()
			observed := mcpLearningObservations(mcpLearningFixture(t))
			if len(observed.Observations) != 1 {
				t.Fatal("invalid fixed historical fixture")
			}
			o := observed.Observations[0]
			o.ObservationDigest, e = mcpLearningObservationDigest(run, hash, o)
			if e != nil {
				t.Fatal(e)
			}
			scope, e := resolveAuthorCreateScopeWithKind(source, target, run, o.ObservationDigest, true)
			if e != nil {
				t.Fatal(e)
			}
			acceptedAt := time.Now().UTC().Add(-time.Second)
			createdAt := acceptedAt.Add(time.Nanosecond)
			normal, e := task.New(hash, TaskDefinition{Goal: "Original independently reviewed MCP candidate", Criteria: []contract.AcceptanceCriterion{{ID: "check", Statement: "Original independent candidate behavior", Required: true, Checks: []string{"check"}}}}, createdAt)
			if e != nil {
				t.Fatal(e)
			}
			draft := SkillMCPAuthorDraft{ReviewOnly: true, CurrentCapabilityNotVerified: true, FreshDiscoveryRequired: true, SeparateBusinessApprovalRequired: true, ValidationScope: "candidate_procedure_only", CandidatePath: "candidate-skill/fixture/SKILL.md", ConfigFingerprint: cfg.Fingerprint(), MaxModelRequests: 4, Definition: normal.Definition, Original: o, SourceRunID: run, SourceScopeDigest: scope.key.SourceScopeDigest, TargetScopeDigest: scope.key.TargetScopeDigest}
			draft.ReviewDigest, e = canonicaljson.Fingerprint("yifold.skill-mcp-author-draft.review.v1", draft)
			if e != nil {
				t.Fatal(e)
			}
			decision := SkillAuthorCreateDecision{ReviewDigest: draft.ReviewDigest, AcceptedAt: acceptedAt, Reason: "explicit original reviewed MCP candidate plan"}
			storedInput := TaskDefinition{Goal: normal.Definition.Goal, Criteria: []contract.AcceptanceCriterion{{ID: "check", Statement: "Original independent candidate behavior", Required: true, Checks: []string{"check"}}}}
			if tc.change != nil {
				tc.change(&storedInput)
			}
			row, e := task.New(hash, storedInput, createdAt)
			if e != nil {
				t.Fatal(e)
			}
			if (tc.change == nil) != reflect.DeepEqual(row.Definition, draft.Definition) {
				t.Fatal("fixture original versus stored definition did not differ as expected")
			}
			db := target.databasePath(hash)
			store, e := tasksqlite.Open(t.Context(), db, false)
			if e != nil {
				t.Fatal(e)
			}
			if e = store.Create(t.Context(), row); e != nil {
				_ = store.Close()
				t.Fatal(e)
			}
			if e = store.Close(); e != nil {
				t.Fatal(e)
			}
			defDigest, e := canonicaljson.Fingerprint("yifold.skill-author-create.definition.v1", row.Definition)
			if e != nil {
				t.Fatal(e)
			}
			rec := authorCreateReceipt{Version: 1, Key: scope.key, Decision: decision, DefinitionDigest: defDigest, ReviewConfigFingerprint: cfg.Fingerprint(), ReviewedMaxModelRequests: 4, TaskID: row.ID, CreatedAt: row.CreatedAt}
			raw, e := canonicaljson.Marshal(rec)
			if e != nil {
				t.Fatal(e)
			}
			root, originalRoot, e := scope.open(true)
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			if e = writeResidentReceipt(root, scope.slot, raw); e != nil {
				t.Fatal(e)
			}
			original, e := root.Lstat(scope.slot)
			if e != nil {
				t.Fatal(e)
			}
			dbBefore, e := os.ReadFile(db)
			if e != nil {
				t.Fatal(e)
			}
			factCalls, providerCalls := 0, 0
			svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				providerCalls++
				return nil, errors.New("unexpected provider")
			}}
			input := authorPlanReviewInputs{run: run, observation: o.ObservationDigest, workspaceHash: hash, limit: 4, mcp: true, review: func(got TaskScope) (authorCreationDraftFacts, error) {
				factCalls++
				if got.Workspace != ws || got.StateDir != state || got.Config.Fingerprint() != cfg.Fingerprint() {
					t.Fatal("wrong original independently reviewed scope")
				}
				return authorCreationDraftFacts{draft.ReviewDigest, draft.SourceScopeDigest, draft.TargetScopeDigest, draft.ConfigFingerprint, draft.MaxModelRequests, draft.Definition}, nil
			}}
			// The immutable receipt itself is internally consistent with the stored
			// row. Only the independent original review proves the contradiction.
			creation, e := svc.ReadSkillMCPAuthorTaskCreation(t.Context(), source, target, run, o.ObservationDigest, decision)
			if e != nil || creation.Status != "created" || creation.Current == nil || !reflect.DeepEqual(*creation.Current, row) {
				t.Fatal("actual physical canonical creation receipt or row not internally valid", e)
			}
			ordinary, e := svc.PreviewTaskPlanWithLimit(t.Context(), target, row.ID, 0, 4)
			if e != nil {
				t.Fatal(e)
			}
			expected := SkillAuthorPlanReview{ReviewOnly: true, OriginalAuthorReviewDigest: decision.ReviewDigest, OriginalClaimDigest: residentDigest(raw), ConfigFingerprint: cfg.Fingerprint(), Plan: ordinary}
			expected.ReviewDigest, e = canonicaljson.Fingerprint("yifold.skill-mcp-author-plan.review.v1", expected)
			if e != nil {
				t.Fatal(e)
			}
			found, _, reviewErr := svc.reviewAuthorPlanWithKind(t.Context(), source, target, input, decision)
			if tc.change != nil {
				if reviewErr == nil || found.ReviewOnly || found.Plan.TaskID != "" {
					t.Errorf("contradictory author definition accepted as original review: got task=%s matches wrong ordinary proposal=%t err=%v", found.Plan.TaskID, reflect.DeepEqual(found, expected), reviewErr)
				}
			} else if reviewErr != nil || !reflect.DeepEqual(found, expected) {
				t.Fatalf("exact independently reviewed definition rejected: %v", reviewErr)
			}
			prepared, prepErr := svc.prepareSkillAuthorPlanWithKind(t.Context(), source, target, input, decision, expected.ReviewDigest)
			if tc.change != nil {
				if prepErr == nil || prepared.Status != "unconfirmed" || prepared.Current != nil {
					t.Errorf("contradictory author definition prepared: status=%s task=%s err=%v", prepared.Status, prepared.TaskID, prepErr)
				}
			} else if prepErr != nil || prepared.Status != "prepared_observed" || prepared.Current == nil || prepared.Current.WorkflowBinding == nil || prepared.Current.WorkflowBinding.Attached {
				t.Fatalf("exact independently reviewed author plan not prepared: %v", prepErr)
			}
			current, e := svc.GetTask(t.Context(), target, row.ID)
			if e != nil || len(current.Assignments) != 0 || current.Workflow != nil {
				t.Fatal("unexpected assignment or execution", e)
			}
			if tc.change != nil {
				if !reflect.DeepEqual(current.Task, row) {
					t.Errorf("contradictory review mutated actual Task row revision=%d", current.Revision)
				}
				if _, _, e = svc.ReadWorkflowDefinitionSnapshot(t.Context(), WorkflowScope(target), taskPlanDefinitionID(row.ID), 0); !errors.Is(e, ErrWorkflowDefinitionNotFound) {
					t.Errorf("contradictory review wrote actual definition: %v", e)
				}
				dbAfter, e := os.ReadFile(db)
				if e != nil || !bytes.Equal(dbBefore, dbAfter) {
					t.Errorf("contradictory review changed actual target DB bytes: %v", e)
				}
			}
			fresh, rootInfo, e := scope.open(false)
			if e != nil {
				t.Fatal(e)
			}
			defer fresh.Close()
			again, saved, info, e := readAuthorCreateReceipt(fresh, scope.slot)
			if e != nil || again != rec || !bytes.Equal(saved, raw) || !os.SameFile(originalRoot, rootInfo) || !os.SameFile(original, info) {
				t.Fatal("original claim changed", e)
			}
			if factCalls < 2 || providerCalls != 0 {
				t.Fatal("original fact callback not rechecked or unexpected provider", factCalls, providerCalls)
			}
			if _, e := os.Lstat(filepath.Join(ws, "candidate-skill")); !os.IsNotExist(e) {
				t.Fatal("unexpected candidate write", e)
			}
		})
	}
}
