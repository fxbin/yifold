//go:build darwin || linux

package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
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

// 核真实目标Task数据库和原领取的相互一致并不等价于独立双步审阅的原定义。
// 固定原审阅callback是合成输入，不声称生产API会产生矛盾收据或此测试调用模型；真实双步源链另有CLI E2E。
func TestDocumentedPracticeAuthorPlanRequiresOriginalReviewedDefinition(t *testing.T) {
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
			events := append(documentedPracticeHelpStep(t, 1, "./fixture-cli", "Commands:\n  measure  Measure lines\n", 1), learningTestStep(5, []string{"./fixture-cli", "measure", "fixture-a"}, 0, 2)...)
			observed := documentedPracticeObservations(events)
			if len(observed.Observations) != 1 {
				t.Fatal("invalid fixed double-step fixture")
			}
			o := observed.Observations[0]
			scope, e := resolveAuthorCreateScope(source, target, run, o.CommandDigest)
			if e != nil {
				t.Fatal(e)
			}
			acceptedAt := time.Now().UTC().Add(-time.Second)
			createdAt := acceptedAt.Add(time.Nanosecond)
			normal, e := task.New(hash, TaskDefinition{Goal: "Original independently reviewed documented-practice candidate", Criteria: []contract.AcceptanceCriterion{{ID: "check", Statement: "Original independent candidate behavior", Required: true, Checks: []string{"check"}}}}, createdAt)
			if e != nil {
				t.Fatal(e)
			}
			draft := SkillAuthorDraft{ReviewOnly: true, CandidatePath: "candidate-skill/fixture/SKILL.md", ConfigFingerprint: cfg.Fingerprint(), MaxModelRequests: 4, Definition: normal.Definition, ArgumentShape: []string{"./fixture-cli", "measure", "<ARG_1>"}, DocumentedPractice: &o, SourceRunID: run, SourceScopeDigest: scope.key.SourceScopeDigest, TargetScopeDigest: scope.key.TargetScopeDigest}
			encoded, e := json.Marshal(draft)
			if e != nil {
				t.Fatal(e)
			}
			draft.ReviewDigest = fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte("yifold-skill-author-draft-v1\x00"), encoded...)))
			decision := SkillAuthorCreateDecision{ReviewDigest: draft.ReviewDigest, AcceptedAt: acceptedAt, Reason: "explicit original reviewed documented-practice candidate plan"}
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
			input := authorPlanReviewInputs{run: run, observation: o.CommandDigest, workspaceHash: hash, limit: 4, mcp: false, reviewCLI: func(got TaskScope) (SkillAuthorDraft, error) {
				factCalls++
				if got.Workspace != ws || got.StateDir != state || got.Config.Fingerprint() != cfg.Fingerprint() {
					t.Fatal("wrong original independently reviewed scope")
				}
				return draft, nil
			}}
			// The immutable receipt itself is internally consistent with the stored
			// row. Only the independent original review proves the contradiction.
			creation, e := svc.ReadSkillAuthorTaskCreation(t.Context(), source, target, run, o.CommandDigest, decision)
			if e != nil || creation.Status != "created" || creation.Current == nil || !reflect.DeepEqual(*creation.Current, row) {
				t.Fatal("actual physical canonical creation receipt or row not internally valid", e)
			}
			ordinary, e := svc.PreviewTaskPlanWithLimit(t.Context(), target, row.ID, 0, 4)
			if e != nil {
				t.Fatal(e)
			}
			expected := SkillAuthorPlanReview{ReviewOnly: true, OriginalAuthorReviewDigest: decision.ReviewDigest, OriginalClaimDigest: residentDigest(raw), ConfigFingerprint: cfg.Fingerprint(), Plan: ordinary}
			expected.ReviewDigest, e = canonicaljson.Fingerprint("yifold.skill-author-plan.review.v1", expected)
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
