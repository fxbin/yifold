package app

import (
	"context"
	"encoding/json"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// AcceptedHistoricalSkillFileRead identifies an actually appended original
// result without exposing instructions or granting any new access.
type AcceptedHistoricalSkillFileRead struct {
	File               contract.SkillResource `json:"file"`
	OperationID        domain.OperationID     `json:"operation_id"`
	ProposedSequence   uint64                 `json:"proposed_sequence"`
	ProposedEventHash  string                 `json:"proposed_event_hash"`
	StartedSequence    uint64                 `json:"started_sequence"`
	StartedEventHash   string                 `json:"started_event_hash"`
	SucceededSequence  uint64                 `json:"succeeded_sequence"`
	SucceededEventHash string                 `json:"succeeded_event_hash"`
	AppendedSequence   uint64                 `json:"appended_sequence"`
	AppendedEventHash  string                 `json:"appended_event_hash"`
}

// AcceptedReferenceSkillReuseReceipt is the separate historical two-document
// proof. Current installation, causal value and future authority are not measured.
type AcceptedReferenceSkillReuseReceipt struct {
	HistoricalOnly        bool                            `json:"historical_only"`
	EffectNotMeasured     bool                            `json:"effect_not_measured"`
	Source                AcceptedTaskCriterion           `json:"source"`
	WorkflowID            workflow.ID                     `json:"workflow_id"`
	WorkflowSequence      uint64                          `json:"workflow_sequence"`
	Name                  string                          `json:"name"`
	PackageDigest         string                          `json:"package_digest"`
	PackageBytes          int64                           `json:"package_bytes"`
	SkillSHA256           string                          `json:"skill_sha256"`
	ContentDigest         string                          `json:"content_digest"`
	SourceDigest          string                          `json:"source_digest"`
	WorkerRunID           domain.RunID                    `json:"worker_run_id"`
	ProgramRunID          domain.RunID                    `json:"program_run_id"`
	ProgramEvidenceSHA256 string                          `json:"program_evidence_sha256"`
	CheckIDs              []string                        `json:"check_ids"`
	Main                  AcceptedHistoricalSkillFileRead `json:"main"`
	Reference             AcceptedHistoricalSkillFileRead `json:"reference"`
}

func referenceReuseEventWitness(op candidateSourceOperation, file contract.SkillResource) (AcceptedHistoricalSkillFileRead, bool) {
	for _, e := range []domain.Event{op.proposed, op.started, op.succeeded, op.appended} {
		if e.Seq == 0 || e.Seq > taskDeliverySelectionMaxJSInteger || !contract.ValidEvidenceDigest("sha256:"+e.EventHash) {
			return AcceptedHistoricalSkillFileRead{}, false
		}
	}
	return AcceptedHistoricalSkillFileRead{File: file, OperationID: *op.started.OperationID, ProposedSequence: op.proposed.Seq, ProposedEventHash: op.proposed.EventHash,
		StartedSequence: op.started.Seq, StartedEventHash: op.started.EventHash, SucceededSequence: op.succeeded.Seq, SucceededEventHash: op.succeeded.EventHash,
		AppendedSequence: op.appended.Seq, AppendedEventHash: op.appended.EventHash}, true
}

func acceptedReferenceSkillReuseLoad(intent *workflow.ManualSkillStartIntentV1, events []domain.Event) (main, reference AcceptedHistoricalSkillFileRead, err error) {
	refused := func() (AcceptedHistoricalSkillFileRead, AcceptedHistoricalSkillFileRead, error) {
		return AcceptedHistoricalSkillFileRead{}, AcceptedHistoricalSkillFileRead{}, ErrTaskUnverified
	}
	if intent == nil || !intent.HasReference() || len(events) == 0 || events[0].Type != domain.EventRunCreated || events[0].RunID == "" {
		return refused()
	}
	source := &skills.Skill{}
	pin := skills.ReviewedManualPin{Name: intent.Name, SHA256: intent.SkillSHA256, SourceDigest: intent.SourceDigest, ContentDigest: intent.ContentDigest, ReferencePath: intent.ReferencePath, ReferenceSHA256: intent.ReferenceSHA256, ReferenceBytes: intent.ReferenceBytes}
	if source.BindReviewedManualReference(pin, func(context.Context) (contract.SkillContent, error) {
		return contract.SkillContent{}, ErrTaskUnverified
	}, func(context.Context) (contract.SkillContent, string, error) {
		return contract.SkillContent{}, "", ErrTaskUnverified
	}) != nil {
		return refused()
	}
	starts := map[domain.OperationID]domain.Event{}
	exact := map[domain.OperationID]candidateSourceOperation{}
	// Only actual successful operations with a matching appended result can be
	// counted; a second success without an append must not be silently ignored.
	for _, e := range events {
		if e.RunID != events[0].RunID {
			return refused()
		}
		if e.Type == domain.EventOperationStarted && e.OperationID != nil {
			if _, ok := starts[*e.OperationID]; ok {
				return refused()
			}
			starts[*e.OperationID] = e
		}
	}
	for _, e := range events {
		if e.Type != domain.EventOperationSucceeded {
			continue
		}
		var payload struct {
			ToolName string `json:"tool_name"`
		}
		if json.Unmarshal(e.Payload, &payload) != nil {
			return refused()
		}
		if payload.ToolName != "skill" {
			continue
		}
		if e.OperationID == nil {
			return refused()
		}
		start := starts[*e.OperationID]
		var planned candidateSourceStart
		if start.Seq == 0 || json.Unmarshal(start.Payload, &planned) != nil || planned.ToolName != "skill" || (planned.SideEffectClass != "" && planned.SideEffectClass != "none") {
			return refused()
		}
		op, ok := candidateSourceOperationAt(events, start, "skill")
		if !ok || op.succeeded.Seq != e.Seq || op.succeeded.EventHash != e.EventHash {
			return refused()
		}
		if _, ok = exact[*e.OperationID]; ok {
			return refused()
		}
		exact[*e.OperationID] = op
	}
	if len(exact) != 2 {
		return refused()
	}
	history := skills.NewHistory(source)
	if history.BeginReplay(events) != nil {
		return refused()
	}
	var descriptors []contract.SkillResource
	for _, e := range events {
		if history.ReplayEvent(e) != nil {
			return refused()
		}
		if e.Type != domain.EventToolResultAppended || e.OperationID == nil {
			continue
		}
		op, ok := exact[*e.OperationID]
		if !ok {
			continue
		}
		if op.appended.Seq != e.Seq || op.appended.EventHash != e.EventHash {
			return refused()
		}
		var r skills.SkillResourceContent
		if json.Unmarshal(op.result.Data, &r) != nil || r.Name != intent.Name {
			return refused()
		}
		if r.File == "" {
			active := source.ActiveSkills()
			if main.OperationID != "" || reference.OperationID != "" || len(active) != 1 || verifyManualSkillContent(intent, active[0]) != nil || len(active[0].Resources) != 2 {
				return refused()
			}
			descriptors = active[0].Resources
			main, ok = referenceReuseEventWitness(op, descriptors[0])
			if !ok {
				return refused()
			}
		} else {
			if main.OperationID == "" || reference.OperationID != "" || r.File != intent.ReferencePath || r.SHA256 != intent.ReferenceSHA256 || len(descriptors) != 2 || main.AppendedSequence >= op.proposed.Seq || main.OperationID == *e.OperationID {
				return refused()
			}
			reference, ok = referenceReuseEventWitness(op, descriptors[1])
			if !ok {
				return refused()
			}
		}
	}
	if main.OperationID == "" || reference.OperationID == "" {
		return refused()
	}
	pkg, e := skills.ReviewedReferenceSkillDescriptorDigest(intent.Name, main.File, reference.File)
	if e != nil || pkg != intent.PackageDigest {
		return refused()
	}
	return main, reference, nil
}

// ReadAcceptedManualReferenceSkillReuse reads only the original independently
// accepted schema11 task. It refuses other proof modes without a fallback.
func (service Service) ReadAcceptedManualReferenceSkillReuse(ctx context.Context, input TaskScope, q AcceptedManualSkillReuseQuery) (AcceptedReferenceSkillReuseReceipt, error) {
	var main, ref AcceptedHistoricalSkillFileRead
	base, err := service.readAcceptedManualSkillReuse(ctx, input, q, true, func(intent *workflow.ManualSkillStartIntentV1, events []domain.Event) (acceptedManualSkillLoadWitness, error) {
		var e error
		main, ref, e = acceptedReferenceSkillReuseLoad(intent, events)
		if e != nil {
			return acceptedManualSkillLoadWitness{}, e
		}
		return acceptedManualSkillLoadWitness{operationID: main.OperationID, succeededSeq: main.SucceededSequence, appendedSeq: main.AppendedSequence, succeededHash: main.SucceededEventHash, appendedHash: main.AppendedEventHash, packageBytes: main.File.Bytes + ref.File.Bytes}, nil
	})
	if err != nil {
		return AcceptedReferenceSkillReuseReceipt{}, err
	}
	return AcceptedReferenceSkillReuseReceipt{HistoricalOnly: base.HistoricalOnly, EffectNotMeasured: base.EffectNotMeasured, Source: base.Source, WorkflowID: base.WorkflowID, WorkflowSequence: base.WorkflowSequence, Name: base.Name, PackageDigest: base.PackageDigest, PackageBytes: base.PackageBytes, SkillSHA256: base.SkillSHA256, ContentDigest: base.ContentDigest, SourceDigest: base.SourceDigest, WorkerRunID: base.WorkerRunID, ProgramRunID: base.ProgramRunID, ProgramEvidenceSHA256: base.ProgramEvidenceSHA256, CheckIDs: base.CheckIDs, Main: main, Reference: ref}, nil
}
