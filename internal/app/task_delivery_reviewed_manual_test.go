// [INPUT]: 临时工作区真实受审包、明确合成的技能历史事件形状。
// [OUTPUT]: 受审包唯一原加载证明和当前管理锁及内容重核的负例。
// [POS]: helper 定向测试，不冒充真实 Run/Journal；公开真链由隔离 E2E 核验。
package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

func TestReviewedManualDeliveryExactLoad(t *testing.T) {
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
	digest, err := skills.ReviewedManualContentDigest(content)
	if err != nil {
		t.Fatal(err)
	}
	intent := manualSkillRuntimeFixtureIntent()
	intent.Name, intent.PackageDigest, intent.SkillSHA256, intent.SourceDigest, intent.ContentDigest = content.Name, report.PackageDigest, content.SHA256, content.SourceDigest, digest
	result := contract.ToolSuccess(content, "skill instructions loaded", int64(len(content.Instructions)), content.SHA256, false)
	// 使用真实包形成实际工具结果合同；事件仅构造用于独立验证历史形状。
	const op domain.OperationID = "op-fixture"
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
	proposal := func(args skills.SkillArguments) domain.Event {
		return event(domain.EventToolCallProposed, op, map[string]any{"tool_name": "skill", "arguments": args})
	}
	receipt := func(r contract.ToolResult) domain.Event {
		return event(domain.EventOperationSucceeded, op, map[string]any{"tool_name": "skill", "result": r})
	}
	appended := func(id domain.OperationID, r contract.ToolResult) domain.Event {
		return event(domain.EventToolResultAppended, id, r)
	}
	created := event(domain.EventRunCreated, "", domain.RunCreatedPayload{Task: "synthetic task"})
	events := []domain.Event{created, proposal(skills.SkillArguments{Name: intent.Name}), receipt(result), appended(op, result)}
	if got, err := reviewedManualDeliveryLoad(&intent, events); err != nil || got != report.PackageBytes {
		t.Fatalf("exact old success did not prove original raw byte count: %d %v", got, err)
	}
	other := result
	other.Preview = "different receipt"
	badContent := content
	badContent.Instructions = "forged instructions"
	forged := contract.ToolSuccess(badContent, result.Preview, int64(len(badContent.Instructions)), result.SHA256, false)
	truncated := result
	truncated.Truncated = true
	failResult := contract.ToolFailure("denied", "not loaded")
	for name, rows := range map[string][]domain.Event{
		"created-no-load": {created},
		"no-appended":     events[:3],
		"no-success":      {created, events[1], events[3]},
		"wrong-operation": {created, events[1], events[2], appended("other", result)},
		"receipt-drift":   {created, events[1], events[2], appended(op, other)},
		"wrong-name":      {created, proposal(skills.SkillArguments{Name: "other"}), receipt(result), appended(op, result)},
		"resource":        {created, proposal(skills.SkillArguments{Name: intent.Name, File: "SKILL.md"}), receipt(result), appended(op, result)},
		"forged-content":  {created, events[1], receipt(forged), appended(op, forged)},
		"truncated":       {created, events[1], receipt(truncated), appended(op, truncated)},
		"failed":          {created, events[1], receipt(failResult), appended(op, failResult)},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := reviewedManualDeliveryLoad(&intent, rows); err == nil || got != 0 {
				t.Fatalf("nonmatching history admitted: %d %v", got, err)
			}
		})
	}
	selection := tools.ReviewedManualGitSelection{Name: intent.Name, SkillSHA256: intent.SkillSHA256, Bytes: report.PackageBytes}
	original, err := f.svc.reviewedManualDeliveryCurrent(ctx, scope, &intent, selection)
	if err != nil {
		t.Fatal(err)
	}
	again, err := f.svc.reviewedManualDeliveryCurrent(ctx, scope, &intent, selection)
	if err != nil || !sameReviewedManualDeliverySelection(original, again) {
		t.Fatalf("unchanged original failed repeated check: %v", err)
	}
	deny := func() {
		t.Helper()
		if got, err := f.svc.reviewedManualDeliveryCurrent(ctx, scope, &intent, selection); err == nil || got.workspaceInfo != nil {
			t.Fatal("unconfirmed current identity passed", err)
		}
	}
	lockPath := filepath.Join(f.workspace, ".agent", "skills", ".yifold-skills.lock")
	held, err := lock.AcquireExisting(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	deny()
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	lower := filepath.Join(f.extra, intent.Name)
	if err := os.Mkdir(lower, 0700); err != nil {
		t.Fatal(err)
	}
	deny()
	if err := os.Remove(lower); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(original.packagePath, ".yifold-disabled")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	deny()
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	body := filepath.Join(original.packagePath, "SKILL.md")
	raw, err := os.ReadFile(body)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(body, append(raw, []byte("changed\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	deny()
	if err := os.WriteFile(body, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := f.svc.reviewedManualDeliveryCurrent(ctx, scope, &intent, selection); err != nil || !sameReviewedManualDeliverySelection(original, got) || f.calls != 0 {
		t.Fatalf("restored exact package or provider count wrong: %v, calls %d", err, f.calls)
	}
}
