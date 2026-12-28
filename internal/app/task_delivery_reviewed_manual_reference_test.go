package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func TestReviewedReferenceDeliveryRequiresOriginalAppendedRead(t *testing.T) {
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
	// This is a pure event-shape fixture, not a real Journal or authorization.
	ref := "Exact reference body.\n"
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(ref)))
	content.Resources = append(content.Resources, contract.SkillResource{Path: "references/guide.md", SHA256: digest, Bytes: int64(len(ref))})
	contentDigest, err := skills.ReviewedManualReferenceContentDigest(content)
	if err != nil {
		t.Fatal(err)
	}
	intent := manualSkillRuntimeFixtureIntent()
	intent.Name, intent.PackageDigest, intent.SkillSHA256, intent.SourceDigest, intent.ContentDigest = content.Name, report.PackageDigest, content.SHA256, content.SourceDigest, contentDigest
	intent.ReferencePath, intent.ReferenceSHA256, intent.ReferenceBytes = "references/guide.md", digest, int64(len(ref))
	body := contract.ToolSuccess(content, "skill instructions loaded", int64(len(content.Instructions)), content.SHA256, false)
	resource := contract.ToolSuccess(skills.SkillResourceContent{Name: intent.Name, File: intent.ReferencePath, Content: ref, SHA256: digest}, "skill resource loaded", int64(len(ref)), digest, false)
	event := func(kind domain.EventType, op domain.OperationID, v any) domain.Event {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		e := domain.Event{Type: kind, Payload: raw}
		if op != "" {
			e.OperationID = &op
		}
		return e
	}
	group := func(op domain.OperationID, args skills.SkillArguments, result contract.ToolResult) []domain.Event {
		return []domain.Event{event(domain.EventToolCallProposed, op, map[string]any{"tool_name": "skill", "arguments": args}),
			event(domain.EventOperationSucceeded, op, map[string]any{"tool_name": "skill", "result": result}),
			event(domain.EventToolResultAppended, op, result)}
	}
	created := event(domain.EventRunCreated, "", domain.RunCreatedPayload{Task: "synthetic"})
	main := group("main", skills.SkillArguments{Name: intent.Name}, body)
	read := group("ref", skills.SkillArguments{Name: intent.Name, File: intent.ReferencePath}, resource)
	base := append([]domain.Event{created}, main...)
	events := append(append([]domain.Event{}, base...), read...)
	if got, err := reviewedReferenceDeliveryLoad(&intent, events); err != nil || got.Main.Bytes != content.Resources[0].Bytes || got.ReferenceSHA256 != digest {
		t.Fatalf("exact two-read shape rejected: %+v %v", got, err)
	}
	if _, err := reviewedManualDeliveryLoad(&intent, events); err == nil {
		t.Fatal("old single document accepted")
	}
	join := func(a, b []domain.Event) []domain.Event { return append(append([]domain.Event{}, a...), b...) }
	bad := resource
	bad.Preview = "different receipt"
	for name, rows := range map[string][]domain.Event{
		"advertised-only": base,
		"not-appended":    join(base, read[:2]),
		"no-success":      join(base, []domain.Event{read[0], read[2]}),
		"wrong-order":     join(append([]domain.Event{created}, read...), main),
		"mismatch":        join(base, []domain.Event{read[0], read[1], event(domain.EventToolResultAppended, "ref", bad)}),
		"wrong-arg":       join(base, group("ref", skills.SkillArguments{Name: intent.Name, File: "references/other.md"}, resource)),
		"multiple-reads":  join(events, group("another", skills.SkillArguments{Name: intent.Name, File: intent.ReferencePath}, resource)),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := reviewedReferenceDeliveryLoad(&intent, rows); err == nil {
				t.Fatal("unsupported historical reference admitted")
			}
		})
	}
}
