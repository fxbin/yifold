package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

func TestFailedReferenceSkillReuseShapeExclusive(t *testing.T) {
	v, q := failedReuseShapeFixture()
	if failedManualSkillReuseOrdinaryMode(v, q, true) || !failedManualSkillReuseOrdinary(v, q) {
		t.Fatal("single-document mode must stay isolated")
	}
	v.Workflow.ReviewedManualSkillSelectedV1 = false
	v.Workflow.ReviewedManualReferenceSkillSelectedV1 = true
	if !failedManualSkillReuseOrdinaryMode(v, q, true) || failedManualSkillReuseOrdinary(v, q) {
		t.Fatal("exact reference mode must not fall back to the single-document reader")
	}
	for name, mutate := range map[string]func(*TaskView, *FailedManualSkillReuseQuery){
		"both flags": func(v *TaskView, _ *FailedManualSkillReuseQuery) { v.Workflow.ReviewedManualSkillSelectedV1 = true },
		"neither flag": func(v *TaskView, _ *FailedManualSkillReuseQuery) {
			v.Workflow.ReviewedManualReferenceSkillSelectedV1 = false
		},
		"accepted":            func(v *TaskView, _ *FailedManualSkillReuseQuery) { v.State = task.Completed },
		"stale revision":      func(_ *TaskView, q *FailedManualSkillReuseQuery) { q.TaskRevision++ },
		"not finished":        func(v *TaskView, _ *FailedManualSkillReuseQuery) { v.Workflow.Finished = false },
		"unconfirmed program": func(v *TaskView, _ *FailedManualSkillReuseQuery) { v.Workflow.Steps[1].Attempts[0].Terminal = nil },
		"review started": func(v *TaskView, _ *FailedManualSkillReuseQuery) {
			v.Workflow.Steps[2].Attempts = []workflow.Attempt{{Number: 1}}
		},
		"review report": func(v *TaskView, _ *FailedManualSkillReuseQuery) {
			v.Workflow.Verification.ReviewRunID = domain.NewRunID()
		},
		"accept started": func(v *TaskView, _ *FailedManualSkillReuseQuery) {
			v.Workflow.Steps[3].Attempts = []workflow.Attempt{{Number: 1}}
		},
		"retry": func(v *TaskView, _ *FailedManualSkillReuseQuery) { v.Workflow.LastRetry = &workflow.RetryPayload{} },
	} {
		t.Run(name, func(t *testing.T) {
			v, q := failedReuseShapeFixture()
			v.Workflow.ReviewedManualSkillSelectedV1 = false
			v.Workflow.ReviewedManualReferenceSkillSelectedV1 = true
			mutate(&v, &q)
			if failedManualSkillReuseOrdinaryMode(v, q, true) {
				t.Fatal("nonmatching reference failure accepted")
			}
		})
	}
}

func TestFailedHistoricalReferenceSkillWitness(t *testing.T) {
	i, events := acceptedReferenceReuseFixture(t)
	load, main, ref, err := failedReferenceSkillReuseLoad(&i, events)
	if err != nil || main.OperationID == ref.OperationID || main.AppendedSequence != 5 || ref.AppendedSequence != 9 || main.AppendedSequence >= ref.ProposedSequence ||
		ref.File.Path != i.ReferencePath || ref.File.SHA256 != i.ReferenceSHA256 || ref.File.Bytes != i.ReferenceBytes ||
		load.operationID != main.OperationID || load.appendedSeq != main.AppendedSequence || load.succeededSeq != main.SucceededSequence ||
		load.appendedHash != main.AppendedEventHash || load.succeededHash != main.SucceededEventHash || load.packageBytes != main.File.Bytes+ref.File.Bytes {
		t.Fatal("wrong reference load witnesses", err)
	}
	// DTO 仅包含描述和原证据坐标；不泄漏技能正文。
	raw, err := json.Marshal(FailedReferenceSkillReuseReceipt{FailedManualSkillReuseReceipt: FailedManualSkillReuseReceipt{HistoricalOnly: true, ReviewOnly: true, TaskNotAccepted: true, IndependentReviewNotStarted: true, EffectNotMeasured: true, CurrentCompatibilityNotVerified: true, CausalUnfitnessNotEstablished: true}, Main: main, Reference: ref})
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &fields) != nil || string(fields["historical_only"]) != "true" || string(fields["task_not_accepted"]) != "true" || string(fields["causal_unfitness_not_established"]) != "true" || len(fields["main"]) == 0 || len(fields["reference"]) == 0 {
		t.Fatal("historical-only receipt shape")
	}
	var body map[string]json.RawMessage
	var file map[string]json.RawMessage
	if json.Unmarshal(fields["reference"], &body) != nil || json.Unmarshal(body["file"], &file) != nil || len(file) != 3 || file["path"] == nil || file["sha256"] == nil || file["bytes"] == nil {
		t.Fatal("retained reference must be descriptor only")
	}
	for name, mutate := range map[string]func(*workflow.ManualSkillStartIntentV1, *[]domain.Event){
		"missing append":  func(_ *workflow.ManualSkillStartIntentV1, e *[]domain.Event) { *e = (*e)[:8] },
		"wrong package":   func(i *workflow.ManualSkillStartIntentV1, _ *[]domain.Event) { i.PackageDigest = i.SkillSHA256 },
		"wrong reference": func(i *workflow.ManualSkillStartIntentV1, _ *[]domain.Event) { i.ReferencePath = "references/other.md" },
		"foreign run":     func(_ *workflow.ManualSkillStartIntentV1, e *[]domain.Event) { (*e)[8].RunID = "foreign" },
		"extra success":   func(_ *workflow.ManualSkillStartIntentV1, e *[]domain.Event) { *e = append(*e, (*e)[7]) },
	} {
		t.Run(name, func(t *testing.T) {
			i, e := acceptedReferenceReuseFixture(t)
			mutate(&i, &e)
			w, m, r, err := failedReferenceSkillReuseLoad(&i, e)
			if !errors.Is(err, ErrTaskUnverified) || !reflect.DeepEqual(w, acceptedManualSkillLoadWitness{}) || !reflect.DeepEqual(m, AcceptedHistoricalSkillFileRead{}) || !reflect.DeepEqual(r, AcceptedHistoricalSkillFileRead{}) {
				t.Fatal("unverified history emitted partial evidence")
			}
		})
	}
	single, e := acceptedReuseFixture(t)
	if _, _, _, err := failedReferenceSkillReuseLoad(&single, e); err == nil {
		t.Fatal("reference loader accepted single-document history")
	}
}

func TestFailedReferenceSkillReuseRejectsUnboundInput(t *testing.T) {
	svc := Service{}
	v, q := failedReuseShapeFixture()
	_ = v
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, c := range []context.Context{nil, ctx, context.Background()} {
		got, err := svc.ReadFailedManualReferenceSkillReuse(c, TaskScope{}, q)
		if !errors.Is(err, ErrTaskUnverified) || !reflect.DeepEqual(got, FailedReferenceSkillReuseReceipt{}) {
			t.Fatal("unbound/cancelled read emitted receipt")
		}
	}
}
