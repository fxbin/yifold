package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

func TestTaskDeliveryManagedSkillsExplicitCompanions(t *testing.T) {
	good := TaskDeliveryManagedSkillCompanion{Name: "other-skill", PackageDigest: "sha256:" + strings.Repeat("a", 64), PackageFiles: 1, PackageBytes: 100, Enabled: false}
	if !ValidTaskDeliveryManagedSkillCompanions([]TaskDeliveryManagedSkillCompanion{good}) || !managedCompanionsExcludeSelected("selected", []TaskDeliveryManagedSkillCompanion{good}) {
		t.Fatal("valid explicit companion rejected")
	}
	for _, rows := range [][]TaskDeliveryManagedSkillCompanion{nil, {}, {good, good}, {{Name: "../other", PackageDigest: good.PackageDigest, PackageFiles: 1, PackageBytes: 1}}, {{Name: good.Name, PackageDigest: good.PackageDigest, PackageFiles: 2, PackageBytes: 1}}, {{Name: good.Name, PackageDigest: good.PackageDigest, PackageFiles: 1, PackageBytes: 65537}}} {
		if ValidTaskDeliveryManagedSkillCompanions(rows) {
			t.Fatal("invalid companion selection accepted")
		}
	}
	before := good
	before.Name = "aaa"
	if ValidTaskDeliveryManagedSkillCompanions([]TaskDeliveryManagedSkillCompanion{good, before}) || managedCompanionsExcludeSelected(good.Name, []TaskDeliveryManagedSkillCompanion{good}) {
		t.Fatal("misordered or selected duplicate accepted")
	}
}

func TestTaskDeliveryManagedSkillsProjectionExact(t *testing.T) {
	scope, q, v, snapshot, got := manualDeliverySelectionFixture(t, true)
	expected, err := nativeTaskDeliveryExpectedSelection(q, v, scope, q.WorkspaceHash, snapshot)
	if err != nil || !matchesTaskDeliverySelectionResult(q, v, got, expected) {
		t.Fatal("old exact selection", err)
	}
	bad := got
	bad.ManagedSkillCount = 2
	if matchesTaskDeliverySelectionResult(q, v, bad, expected) {
		t.Fatal("old v1 admitted new nonzero fields")
	}
	bad = got
	bad.ManagedSkillSetDigest = "sha256:" + strings.Repeat("a", 64)
	if matchesTaskDeliverySelectionResult(q, v, bad, expected) {
		t.Fatal("old v1 admitted new digest")
	}
	ordinaryScope, ordinaryQ, ordinaryV, ordinarySnapshot, ordinaryGot := manualDeliverySelectionFixture(t, false)
	ordinaryExpected, err := nativeTaskDeliveryExpectedSelection(ordinaryQ, ordinaryV, ordinaryScope, ordinaryQ.WorkspaceHash, ordinarySnapshot)
	if err != nil || !matchesTaskDeliverySelectionResult(ordinaryQ, ordinaryV, ordinaryGot, ordinaryExpected) {
		t.Fatal("old ordinary exact selection", err)
	}
	ordinaryGot.ManagedSkillCount = 2
	if matchesTaskDeliverySelectionResult(ordinaryQ, ordinaryV, ordinaryGot, ordinaryExpected) {
		t.Fatal("old ordinary admitted new nonzero fields")
	}
	expected.companions = []TaskDeliveryManagedSkillCompanion{{Name: "other-skill", PackageDigest: "sha256:" + strings.Repeat("b", 64), PackageFiles: 1, PackageBytes: 100}}
	got.Projection = reviewedManualDeliveryProjectionV2
	got.ManagedSkillCount = 2
	got.ManagedSkillSetDigest = "sha256:" + strings.Repeat("c", 64)
	expected.managedSetDigest = got.ManagedSkillSetDigest
	if !matchesTaskDeliverySelectionResult(q, v, got, expected) {
		t.Fatal("exact managed v2 shape rejected")
	}
	for _, alter := range []func(*TaskDeliveryCheck){func(v *TaskDeliveryCheck) { v.Projection = reviewedManualDeliveryProjectionV1 }, func(v *TaskDeliveryCheck) { v.ManagedSkillCount++ }, func(v *TaskDeliveryCheck) { v.ManagedSkillSetDigest = "" }, func(v *TaskDeliveryCheck) { v.ManagedSkillSetDigest = "sha256:" + strings.Repeat("d", 64) }, func(v *TaskDeliveryCheck) { v.Omitted = 1 }} {
		bad := got
		alter(&bad)
		if matchesTaskDeliverySelectionResult(q, v, bad, expected) {
			t.Fatal("different projection count/digest/omission accepted")
		}
	}
}

func TestTaskDeliveryManagedSkillsCompanionCurrent(t *testing.T) {
	f := newReviewedSkillAppFixture(t)
	ctx := context.Background()
	scope := TaskScope{Workspace: f.workspace, StateDir: t.TempDir(), Config: f.cfg}
	if _, err := f.svc.InstallReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, f.source, f.review.PackageDigest); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EnableReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, f.review.Name, f.review.PackageDigest); err != nil {
		t.Fatal(err)
	}
	report, content, err := f.svc.recheckPreparedManualSkill(ctx, scope, f.review.Name, f.review.PackageDigest)
	if err != nil {
		t.Fatal(err)
	}
	contentDigest, err := skills.ReviewedManualContentDigest(content)
	if err != nil {
		t.Fatal(err)
	}
	intent := manualSkillRuntimeFixtureIntent()
	intent.Name, intent.PackageDigest, intent.SkillSHA256, intent.SourceDigest, intent.ContentDigest = content.Name, report.PackageDigest, content.SHA256, content.SourceDigest, contentDigest
	selection := tools.ReviewedManualGitSelection{Name: intent.Name, SkillSHA256: intent.SkillSHA256, Bytes: report.PackageBytes}
	otherPath := filepath.Join(f.workspace, "skill-drafts", "other-skill")
	if err := os.Mkdir(otherPath, 0700); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: other-skill\ndescription: 合成另外包\ndisable-model-invocation: true\nuser-invocable: true\n---\n独立合成说明。\n"
	if err := os.WriteFile(filepath.Join(otherPath, "SKILL.md"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	other, err := f.svc.ReviewSkillSourcePackage(ctx, otherPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.InstallReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, otherPath, other.PackageDigest); err != nil {
		t.Fatal(err)
	}
	q := TaskDeliveryManagedSkillCompanion{Name: other.Name, PackageDigest: other.PackageDigest, PackageFiles: other.PackageFiles, PackageBytes: other.PackageBytes, Enabled: false}
	first, err := f.svc.reviewedManualDeliverySetCurrent(ctx, scope, &intent, selection, []TaskDeliveryManagedSkillCompanion{q})
	if err != nil || len(first.companions) != 1 || first.companions[0].Enabled {
		t.Fatal("disabled exact companion rejected", err)
	}
	repeated, err := f.svc.reviewedManualDeliverySetCurrent(ctx, scope, &intent, selection, []TaskDeliveryManagedSkillCompanion{q})
	if err != nil || !sameReviewedManualDeliverySet(first, repeated) {
		t.Fatal("original repeated sample drift", err)
	}
	deny := func(q TaskDeliveryManagedSkillCompanion) {
		t.Helper()
		if _, err := f.svc.reviewedManualDeliverySetCurrent(ctx, scope, &intent, selection, []TaskDeliveryManagedSkillCompanion{q}); err == nil {
			t.Fatal("wrong companion admitted")
		}
	}
	wrong := q
	wrong.Enabled = true
	deny(wrong)
	wrong = q
	wrong.PackageDigest = report.PackageDigest
	deny(wrong)
	wrong = q
	wrong.Name = intent.Name
	deny(wrong)
	wrong = q
	wrong.PackageBytes++
	deny(wrong)
	if _, err := f.svc.EnableReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, q.Name, q.PackageDigest); err != nil {
		t.Fatal(err)
	}
	deny(q)
	q.Enabled = true
	enabled, err := f.svc.reviewedManualDeliverySetCurrent(ctx, scope, &intent, selection, []TaskDeliveryManagedSkillCompanion{q})
	if err != nil || !enabled.companions[0].Enabled || sameReviewedManualDeliverySet(first, enabled) || f.calls != 0 {
		t.Fatal("enabled companion current state not distinct", err)
	}
	// 真实包构造的合成Journal形状，只测试附带加载不被当作本轮授权；实际Run由E2E证明。
	event := func(kind domain.EventType, id domain.OperationID, v any) domain.Event {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out := domain.Event{Type: kind, Payload: raw}
		if id != "" {
			out.OperationID = &id
		}
		return out
	}
	chain := []domain.Event{event(domain.EventRunCreated, "", domain.RunCreatedPayload{Task: "fixture"})}
	appendSkill := func(op domain.OperationID, c contract.SkillContent) {
		r := contract.ToolSuccess(c, "skill instructions loaded", int64(len(c.Instructions)), c.SHA256, false)
		chain = append(chain, event(domain.EventToolCallProposed, op, map[string]any{"tool_name": "skill", "arguments": skills.SkillArguments{Name: c.Name}}), event(domain.EventOperationSucceeded, op, map[string]any{"tool_name": "skill", "result": r}), event(domain.EventToolResultAppended, op, r))
	}
	appendSkill("selected", content)
	_, extraContent, err := f.svc.recheckPreparedManualSkill(ctx, scope, q.Name, q.PackageDigest)
	if err != nil {
		t.Fatal(err)
	}
	appendSkill("companion", extraContent)
	if got, err := reviewedManualDeliveryLoad(&intent, chain); err != nil || got != selection.Bytes {
		t.Fatal("old selected proof changed", err)
	}
	if got, err := reviewedManualDeliveryLoadWithCompanions(&intent, chain, []TaskDeliveryManagedSkillCompanion{q}); err == nil || got != 0 {
		t.Fatal("previously loaded companion mislabelled as passive managed package")
	}
}
