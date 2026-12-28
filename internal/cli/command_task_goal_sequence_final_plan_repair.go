// [INPUT]: Original V2 review+grant or exact old decision and explicit scope.
// [OUTPUT]: A review-only final saved plan repair after actual accepted A/B.
// [POS]: No claim creation, resume, dispatch or renewed authority.
package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const goalSequenceFinalPlanRepairActionV1 = "review-goal-sequence-final-plan-repair"

func goalSequenceFinalRepairUsageV1() string {
	return strings.Replace(goalSequenceUsageV2(goalSequenceReadActionV2), goalSequenceReadActionV2, goalSequenceFinalPlanRepairActionV1, 1)
}

// The exact existing cold read input shape is reused to recover a historical digest. The
// output/caller are separate, preserving the previous B90 default behavior.
func (command Command) taskGoalSequenceFinalPlanRepairV1(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, goalSequenceFinalRepairUsageV1())
		return ExitOK
	}
	p, ok := parseGoalSequenceCLIArgsV2(goalSequenceReadActionV2, args)
	if !ok {
		fmt.Fprintln(command.Stderr, goalSequenceFinalRepairUsageV1())
		return ExitUsage
	}
	fail := func(e error) int {
		fmt.Fprintln(command.Stderr, "original expired three-stage final plan repair not confirmed; no grant renewal or dispatch")
		if ctx.Err() != nil || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return ExitCancelled
		}
		return ExitFailed
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) || !preparedSkillCLIConfigFile(p.file) ||
		(p.configPath != "" && !preparedSkillCLIConfigFile(p.configPath)) {
		return fail(nil)
	}
	raw, e := readBoundedCandidate(p.file, goalDeferredReviewMaxBytes)
	if e != nil {
		return fail(e)
	}
	r, ok := decodeGoalSequenceReviewV2(raw, p.decision.ReviewDigest)
	if !ok {
		fmt.Fprintln(command.Stderr, "an exact original three-stage review and digest are required")
		return ExitUsage
	}
	if p.grantDigest == "" {
		p.grantDigest, e = app.GoalSequenceContinuationGrantDigestV2(r, p.decision)
		if e != nil {
			return fail(e)
		}
	}
	cfg, e := command.loadConfig(p.workspace, p.configPath, config.Overrides{})
	if e != nil {
		return fail(e)
	}
	scope := app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}
	got, e := command.Service.ReviewGoalSequenceFinalPlanRepairV1(ctx, scope, r, p.grantDigest)
	if e != nil || ctx.Err() != nil || !validGoalSequenceFinalPlanRepairCLI(r, p.grantDigest, got) {
		return fail(e)
	}
	return command.writeJSONOutput("task "+goalSequenceFinalPlanRepairActionV1, got)
}

func validGoalSequenceFinalPlanRepairCLI(r app.GoalSequenceContinuationReviewV2, grant string, v app.GoalSequenceFinalPlanRepairReviewV1) bool {
	old, h, c := r.Original, v.Handoff, v.Change
	if v.Version != 1 || !v.ReviewOnly || !v.OriginalGrantExpiredAtReview || v.OriginalReviewDigest != r.Digest || v.OriginalGrantDigest != grant ||
		v.OriginalExpiresAt.IsZero() || v.OriginalSequenceDigest != old.Checkpoint.SequenceDigest || !contract.ValidEvidenceDigest(v.OriginalBClaimDigest) ||
		v.OriginalTotalMaxModelRequests != r.TotalMaxModelRequests || v.ProposedTotalMaxModelRequests > r.TotalMaxModelRequests ||
		len(old.Sequence.Candidates) != 3 || len(h.Sequence.Candidates) != 3 || h.Version != old.Version ||
		h.Checkpoint.SequenceVersion != old.Checkpoint.SequenceVersion || h.Checkpoint.Total != 3 || h.Checkpoint.AcceptedPrefix != 2 || !h.Checkpoint.ReviewOnly || h.Checkpoint.Status != "review_required" ||
		h.Checkpoint.GoalTaskID != old.Checkpoint.GoalTaskID || h.Checkpoint.GoalRevision != old.Checkpoint.GoalRevision || h.Checkpoint.TaskID != r.Tail[1].TaskID ||
		h.Checkpoint.CriterionID != r.Tail[1].CriterionID || h.Checkpoint.SequenceDigest == v.OriginalSequenceDigest || !contract.ValidEvidenceDigest(h.Checkpoint.SequenceDigest) ||
		h.Sequence.Candidates[0] != old.Sequence.Candidates[0] || h.Sequence.Candidates[1] != old.Sequence.Candidates[1] {
		return false
	}
	before, after := old.Sequence.Candidates[2], h.Sequence.Candidates[2]
	cap := r.Tail[1].Admission.MaxModelRequests
	if before.TaskID != after.TaskID || before.CriterionID != after.CriterionID || before.Plan.TaskRevision != after.Plan.TaskRevision ||
		c.Ordinal != 3 || c.TaskID != before.TaskID || c.CriterionID != before.CriterionID || c.OriginalPlan != before.Plan || c.CurrentPlan != after.Plan ||
		c.CurrentPlan.DefinitionRevision <= before.Plan.DefinitionRevision || c.CurrentPlan.Digest == before.Plan.Digest || !contract.ValidEvidenceDigest(c.CurrentPlan.Digest) ||
		c.OriginalMaxModelRequests != cap || c.CurrentMaxModelRequests == 0 || c.CurrentMaxModelRequests > cap {
		return false
	}
	// Use subtraction so malformed output cannot pass via overflow.
	total := v.OriginalTotalMaxModelRequests
	a, b := r.FirstMaxModelRequests, r.Tail[0].Admission.MaxModelRequests
	if a == 0 || b == 0 || a > total || b > total-a || c.CurrentMaxModelRequests > total-a-b || v.ProposedTotalMaxModelRequests != a+b+c.CurrentMaxModelRequests {
		return false
	}
	seen := map[domain.RunID]bool{}
	for i, p := range v.AcceptedPrefixProof {
		row := old.Sequence.Candidates[i]
		child := r.FirstChildCriterionID
		if i == 1 {
			child = r.Tail[0].ChildCriterionID
		}
		if p.Source.TaskID != row.TaskID || p.Source.ActiveRevision != row.Plan.TaskRevision+2 || p.ChildCriterionID != child ||
			p.Source.WorkflowID == "" || p.Source.WorkerRunID == "" || p.Source.WorkerCreationEventID == "" || !contract.ValidEvidenceDigest(p.Source.BindingDigest) ||
			!contract.ValidEvidenceDigest("sha256:"+p.Source.WorkerCreationEventHash) || !contract.ValidEvidenceDigest(p.TaskDigest) ||
			p.WorkflowSequence == 0 || !contract.ValidEvidenceDigest("sha256:"+p.WorkflowHead) || p.Runs[0].RunID != p.Source.WorkerRunID ||
			(i == 0 && p.Source != r.First) {
			return false
		}
		for _, run := range p.Runs {
			if run.RunID == "" || seen[run.RunID] || run.Sequence == 0 || !contract.ValidEvidenceDigest("sha256:"+run.EventHash) {
				return false
			}
			seen[run.RunID] = true
		}
	}
	unsigned := v
	unsigned.Digest = ""
	digest, e := canonicaljson.Fingerprint("yifold.goal-sequence-final-plan-repair.review.v1", unsigned)
	return e == nil && digest == v.Digest && contract.ValidEvidenceDigest(v.Digest)
}
