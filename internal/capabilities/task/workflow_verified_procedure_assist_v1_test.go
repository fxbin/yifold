package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

func b214Digest(c string) string { return "sha256:" + strings.Repeat(c, 64) }
func b214Prepared(t *testing.T) Task {
	t.Helper()
	now := time.Unix(1700000000, 0).UTC()
	v, e := New(b214Digest("a"), Definition{Goal: "synthetic goal", Criteria: []contract.AcceptanceCriterion{{ID: "check", Statement: "synthetic check", Required: true, Checks: []string{"check"}}}}, now)
	if e != nil {
		t.Fatal(e)
	}
	v.ID = ID("task_1_" + strings.Repeat("A", 22))
	b := WorkflowBinding{DefinitionID: "wfl_task_plan_" + string(v.ID), DefinitionRevision: 1, DefinitionArtifact: contract.Ref{SHA256: b214Digest("b"), Bytes: 32, MediaType: "application/json"}, ConfigFingerprint: b214Digest("c"), AuthorizedRevision: 1, ReviewedPlanDigest: b214Digest("d"), MaxModelRequests: 6}
	b.WorkflowID = fmt.Sprintf("wf_reviewed_limit_%x", sha256.Sum256([]byte(fmt.Sprintf("yifold-reviewed-limit-v1\x00%s\x00%s\x00%s\x00%d", b.ReviewedPlanDigest, b.DefinitionArtifact.SHA256, b.ConfigFingerprint, b.MaxModelRequests))))
	if e = v.PrepareWorkflow(b); e != nil {
		t.Fatal(e)
	}
	v.Revision++
	v.UpdatedAt = now.Add(time.Second)
	return v
}
func b214Intent(t *testing.T, v Task) VerifiedProcedureAssistIntentV1 {
	t.Helper()
	d, e := VerifiedProcedurePreparedTaskDigestV1(v)
	if e != nil {
		t.Fatal(e)
	}
	b, e := VerifiedProcedurePreparedBindingDigestV1(*v.WorkflowBinding)
	if e != nil {
		t.Fatal(e)
	}
	r := VerifiedProcedurePreparedReviewV1{Version: 1, ReviewOnly: true, TaskID: v.ID, OriginalRevision: v.WorkflowBinding.AuthorizedRevision, PreparedRevision: v.Revision, WorkflowID: v.WorkflowBinding.WorkflowID, PreparedTaskDigest: d, PreparedBindingDigest: b, PlanDigest: v.WorkflowBinding.ReviewedPlanDigest, ReferenceDigest: b214Digest("1"), ProcedureDigest: b214Digest("2"), ChoiceArtifactDigest: b214Digest("3"), MaterialSHA256: b214Digest("4"), MaterialBytes: 512}
	r.Digest, e = VerifiedProcedurePreparedReviewDigestV1(r)
	if e != nil {
		t.Fatal(e)
	}
	return VerifiedProcedureAssistIntentV1{Version: 1, Receipt: r, PreparedUpdatedAt: v.UpdatedAt, SelectedAt: v.UpdatedAt.Add(time.Second), ExpiresAt: v.UpdatedAt.Add(time.Hour), ScopeDigest: b214Digest("5")}
}
func TestVerifiedProcedureAssistB214PureReservation(t *testing.T) {
	original := b214Prepared(t)
	raw, e := json.Marshal(original)
	if e != nil {
		t.Fatal(e)
	}
	// Actual deterministic pre-edit legacy fixture hash, recorded using old sources.
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != "9494d2cb7f8bc9cef54c243b9e7714f29b91fefb1c96837446aa1f8528124a13" || bytes.Contains(raw, []byte("verified_procedure_assist")) {
		t.Fatal("old ordinary prepared bytes changed")
	}
	legacy := original
	if e = legacy.AttachWorkflow(); e != nil || !legacy.WorkflowBinding.Attached {
		t.Fatal("legacy attach changed", e)
	}
	intent := b214Intent(t, original)
	candidate := original
	if e = candidate.ReserveVerifiedProcedureAssistV1(intent); e != nil {
		t.Fatal(e)
	}
	if candidate.Revision != original.Revision || candidate.WorkflowBinding.WorkflowID != original.WorkflowBinding.WorkflowID || candidate.SchemaVersion != 11 || !candidate.HasVerifiedProcedureAssistV1() {
		t.Fatal("wrong uncommitted intent")
	}
	persisted := candidate
	persisted.Revision++
	if e = persisted.ValidateSchema(); e != nil {
		t.Fatal("invalid persisted marker", e)
	}
	if e = ValidateGoalParallelBatchTransitionForV1(original, persisted, false, VerifiedProcedureAssistCASReserveV1); e != nil {
		t.Fatal("valid pure transition", e)
	}
	if e = ValidateGoalParallelBatchTransitionV1(original, persisted, false); e == nil {
		t.Fatal("generic reserve")
	}
	if e = ValidateGoalParallelBatchTransitionForV1(original, persisted, true, VerifiedProcedureAssistCASReserveV1); e == nil {
		t.Fatal("assigned reserve")
	}
	// Expired historical metadata remains structurally readable, not live authority.
	if _, e = persisted.WorkflowBinding.VerifiedProcedureAssist.Digest(); e != nil {
		t.Fatal(e)
	}
	after, e := json.Marshal(original)
	if e != nil || !bytes.Equal(raw, after) {
		t.Fatal("original row mutated")
	}
	intent.Receipt.MaterialSHA256 = b214Digest("f")
	if persisted.WorkflowBinding.VerifiedProcedureAssist.Receipt.MaterialSHA256 == intent.Receipt.MaterialSHA256 {
		t.Fatal("caller mutation leaked")
	}
	for name, action := range map[string]func(*Task) error{
		"progress":   func(v *Task) error { return v.RecordProgress(Progress{Summary: "changed"}) },
		"transition": func(v *Task) error { return v.Transition(Cancelled, nil) },
		"attach":     func(v *Task) error { return v.AttachWorkflow() },
		"prepare":    func(v *Task) error { return v.PrepareWorkflow(*original.WorkflowBinding) },
		"parallel_attach": func(v *Task) error {
			return v.AttachGoalParallelBatchWorkflowV1(v.WorkflowBinding.WorkflowID, b214Digest("e"))
		},
		"reserve_again": func(v *Task) error { return v.ReserveVerifiedProcedureAssistV1(b214Intent(t, original)) },
	} {
		t.Run(name, func(t *testing.T) {
			v := persisted
			if e := action(&v); e == nil || !reflect.DeepEqual(v, persisted) {
				t.Fatal("reserved row mutated")
			}
		})
	}
	downgraded := original
	downgraded.Revision = persisted.Revision + 1
	if ValidateGoalParallelBatchTransitionForV1(persisted, downgraded, false, GoalParallelBatchCASOrdinaryV1) == nil {
		t.Fatal("downgrade")
	}
	if ValidateGoalParallelBatchTransitionForV1(persisted, persisted, false, VerifiedProcedureAssistCASReserveV1) == nil {
		t.Fatal("repeated CAS")
	}
}
func TestVerifiedProcedureAssistB214RejectShapeAndPrior(t *testing.T) {
	original := b214Prepared(t)
	for name, mut := range map[string]func(*VerifiedProcedureAssistIntentV1){
		"old_task_digest":    func(i *VerifiedProcedureAssistIntentV1) { i.Receipt.PreparedTaskDigest = b214Digest("f") },
		"old_binding_digest": func(i *VerifiedProcedureAssistIntentV1) { i.Receipt.PreparedBindingDigest = b214Digest("f") },
		"wrong_target":       func(i *VerifiedProcedureAssistIntentV1) { i.Receipt.TaskID = ID("task_2_" + strings.Repeat("A", 22)) },
		"wrong_workflow": func(i *VerifiedProcedureAssistIntentV1) {
			i.Receipt.WorkflowID = "wf_reviewed_limit_" + strings.Repeat("e", 64)
		},
		"wrong_plan":           func(i *VerifiedProcedureAssistIntentV1) { i.Receipt.PlanDigest = b214Digest("f") },
		"wrong_revision":       func(i *VerifiedProcedureAssistIntentV1) { i.Receipt.OriginalRevision++; i.Receipt.PreparedRevision++ },
		"not_review_only":      func(i *VerifiedProcedureAssistIntentV1) { i.Receipt.ReviewOnly = false },
		"bad_material":         func(i *VerifiedProcedureAssistIntentV1) { i.Receipt.MaterialBytes = 16385 },
		"bad_procedure":        func(i *VerifiedProcedureAssistIntentV1) { i.Receipt.ProcedureDigest = "raw" },
		"prior_time":           func(i *VerifiedProcedureAssistIntentV1) { i.PreparedUpdatedAt = i.PreparedUpdatedAt.Add(-time.Second) },
		"expired_at_selection": func(i *VerifiedProcedureAssistIntentV1) { i.ExpiresAt = i.SelectedAt },
		"before_preparation":   func(i *VerifiedProcedureAssistIntentV1) { i.SelectedAt = i.PreparedUpdatedAt.Add(-time.Second) },
		"bad_scope":            func(i *VerifiedProcedureAssistIntentV1) { i.ScopeDigest = "raw" },
	} {
		t.Run(name, func(t *testing.T) {
			i := b214Intent(t, original)
			mut(&i)
			i.Receipt.Digest, _ = VerifiedProcedurePreparedReviewDigestV1(i.Receipt)
			v := original
			if e := v.ReserveVerifiedProcedureAssistV1(i); e == nil || !reflect.DeepEqual(v, original) {
				t.Fatal("invalid selection admitted")
			}
		})
	}
	intent := b214Intent(t, original)
	changed := original
	changed.Progress = Progress{Summary: "changed"}
	if changed.ReserveVerifiedProcedureAssistV1(intent) == nil {
		t.Fatal("prior progress changed")
	}
	changed = original
	binding := *original.WorkflowBinding
	binding.MaxModelRequests++
	changed.WorkflowBinding = &binding
	if changed.ReserveVerifiedProcedureAssistV1(intent) == nil {
		t.Fatal("prior cap changed")
	}
	invalidReceipt := intent
	invalidReceipt.Receipt.Digest = b214Digest("f")
	changed = original
	if changed.ReserveVerifiedProcedureAssistV1(invalidReceipt) == nil {
		t.Fatal("wrong receipt digest")
	}
	reserved := original
	if e := reserved.ReserveVerifiedProcedureAssistV1(intent); e != nil {
		t.Fatal(e)
	}
	reserved.Revision++
	for name, mut := range map[string]func(*Task){
		"missing": func(v *Task) { b := *v.WorkflowBinding; b.VerifiedProcedureAssist = nil; v.WorkflowBinding = &b },
		"schema1": func(v *Task) { v.SchemaVersion = SchemaVersion },
		"mode_case": func(v *Task) {
			b := *v.WorkflowBinding
			b.PlanMode = strings.ToUpper(b.PlanMode)
			v.WorkflowBinding = &b
		},
		"attached":         func(v *Task) { b := *v.WorkflowBinding; b.Attached = true; v.WorkflowBinding = &b },
		"changed_progress": func(v *Task) { v.Progress = Progress{Summary: "new"} },
		"changed_time":     func(v *Task) { v.UpdatedAt = v.UpdatedAt.Add(time.Second) },
		"revision":         func(v *Task) { v.Revision++ },
		"mixed_parent":     func(v *Task) { v.GoalDAGParentAuthority = &GoalDAGParentCapacityAuthorityV1{} },
	} {
		t.Run(name, func(t *testing.T) {
			v := reserved
			mut(&v)
			if v.ValidateSchema() == nil || ValidateGoalParallelBatchTransitionForV1(original, v, false, VerifiedProcedureAssistCASReserveV1) == nil {
				t.Fatal("invalid reserved row admitted")
			}
		})
	}
	// Prior legacy bytes and mode do not acquire marker from merely suggesting
	// the new action or from wrapping an unprepared ordinary Task.
	v := original
	v.WorkflowBinding = nil
	v.Revision = 1
	if v.ReserveVerifiedProcedureAssistV1(intent) == nil {
		t.Fatal("unprepared")
	}
	if v.PrepareWorkflow(*reserved.WorkflowBinding) == nil {
		t.Fatal("generic prepare marker")
	}
}

// The original generic schema1 validator does not know this new reserved mode.
// Once declared, even an alias or missing marker must not be treated as legacy.
func TestVerifiedProcedureAssistB214LegacyModeFence(t *testing.T) {
	for _, mode := range []string{VerifiedProcedureAssistBindingModeV1, strings.ToUpper(VerifiedProcedureAssistBindingModeV1)} {
		v := b214Prepared(t)
		b := *v.WorkflowBinding
		b.PlanMode = mode
		v.WorkflowBinding = &b
		if v.ValidateSchema() == nil {
			t.Fatal("legacy schema accepted reserved assisted mode without immutable receipt")
		}
	}
}
