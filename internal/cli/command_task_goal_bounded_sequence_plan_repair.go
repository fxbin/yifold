// 原已过期 V3 长目标许可的只读计划修订建议，不能授权运行。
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

const goalBoundedSequencePlanRepairActionV1 = "review-goal-bounded-sequence-plan-repair"

func goalBoundedSequencePlanRepairUsageV1() string {
	return strings.Replace(goalSequenceUsageV3(goalSequenceReadActionV3), goalSequenceReadActionV3, goalBoundedSequencePlanRepairActionV1, 1)
}

func (command Command) taskGoalBoundedSequencePlanRepairV1(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, goalBoundedSequencePlanRepairUsageV1())
		return ExitOK
	}
	p, ok := parseGoalSequenceCLIArgsV3(goalSequenceReadActionV3, args)
	if !ok {
		fmt.Fprintln(command.Stderr, goalBoundedSequencePlanRepairUsageV1())
		return ExitUsage
	}
	fail := func(e error) int {
		fmt.Fprintln(command.Stderr, "original expired bounded sequence plan repair not confirmed; no grant renewal or dispatch")
		if ctx.Err() != nil || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return ExitCancelled
		}
		return ExitFailed
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) || !preparedSkillCLIConfigFile(p.file) || (p.configPath != "" && !preparedSkillCLIConfigFile(p.configPath)) {
		return fail(nil)
	}
	raw, e := readBoundedCandidate(p.file, goalDeferredReviewMaxBytes)
	if e != nil {
		return fail(e)
	}
	r, ok := decodeGoalSequenceReviewV3(raw, p.decision.ReviewDigest)
	if !ok {
		fmt.Fprintln(command.Stderr, "an exact original bounded sequence review and digest are required")
		return ExitUsage
	}
	if p.grantDigest == "" {
		p.grantDigest, e = app.GoalSequenceContinuationGrantDigestV3(r, p.decision)
		if e != nil {
			return fail(e)
		}
	}
	cfg, e := command.loadConfig(p.workspace, p.configPath, config.Overrides{})
	if e != nil {
		return fail(e)
	}
	v, e := command.Service.ReviewGoalBoundedSequencePlanRepairV1(ctx, app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}, r, p.grantDigest)
	if e != nil || ctx.Err() != nil || !validGoalBoundedSequencePlanRepairCLI(r, p.grantDigest, v) {
		return fail(e)
	}
	return command.writeJSONOutput("task "+goalBoundedSequencePlanRepairActionV1, v)
}

func validGoalBoundedSequencePlanRepairCLI(r app.GoalSequenceContinuationReviewV3, grant string, v app.GoalBoundedSequencePlanRepairReviewV1) bool {
	old, h := r.Original, v.Handoff
	n := len(old.Sequence.Candidates)
	prefix := len(v.AcceptedPrefixProof)
	if n < 2 || n > 8 || len(r.Tail) != n-1 || prefix < 1 || prefix >= n || len(v.OriginalStageClaimDigests) != prefix-1 || v.OriginalStageClaimDigests == nil || len(v.Changes) == 0 || len(v.Changes) > n-prefix ||
		v.Version != 1 || !v.ReviewOnly || !v.OriginalGrantExpiredAtReview || v.OriginalReviewDigest != r.Digest || v.OriginalGrantDigest != grant || v.OriginalExpiresAt.IsZero() || v.OriginalSequenceDigest != old.Checkpoint.SequenceDigest || v.OriginalTotalMaxModelRequests != r.TotalMaxModelRequests || v.ProposedTotalMaxModelRequests > r.TotalMaxModelRequests ||
		h.Version != old.Version || len(h.Sequence.Candidates) != n || h.Checkpoint.SequenceVersion != old.Checkpoint.SequenceVersion || h.Checkpoint.Total != n || h.Checkpoint.AcceptedPrefix != prefix || !h.Checkpoint.ReviewOnly || h.Checkpoint.Status != "review_required" || h.Checkpoint.GoalTaskID != old.Checkpoint.GoalTaskID || h.Checkpoint.GoalRevision != old.Checkpoint.GoalRevision || h.Checkpoint.TaskID != r.Tail[prefix-1].TaskID || h.Checkpoint.CriterionID != r.Tail[prefix-1].CriterionID || h.Checkpoint.SequenceDigest == v.OriginalSequenceDigest || !contract.ValidEvidenceDigest(h.Checkpoint.SequenceDigest) {
		return false
	}
	seenClaims := map[string]bool{}
	for _, d := range v.OriginalStageClaimDigests {
		if !contract.ValidEvidenceDigest(d) || seenClaims[d] {
			return false
		}
		seenClaims[d] = true
	}
	seen := map[domain.RunID]bool{}
	for i, p := range v.AcceptedPrefixProof {
		row := old.Sequence.Candidates[i]
		child := r.FirstChildCriterionID
		if i > 0 {
			child = r.Tail[i-1].ChildCriterionID
		}
		if p.Source.TaskID != row.TaskID || p.Source.ActiveRevision != row.Plan.TaskRevision+2 || p.ChildCriterionID != child || p.Source.WorkflowID == "" || p.Source.WorkerRunID == "" || p.Source.WorkerCreationEventID == "" || !contract.ValidEvidenceDigest(p.Source.BindingDigest) || !contract.ValidEvidenceDigest("sha256:"+p.Source.WorkerCreationEventHash) || !contract.ValidEvidenceDigest(p.TaskDigest) || p.WorkflowSequence == 0 || !contract.ValidEvidenceDigest("sha256:"+p.WorkflowHead) || p.Runs[0].RunID != p.Source.WorkerRunID || (i == 0 && p.Source != r.First) || h.Sequence.Candidates[i] != row {
			return false
		}
		for _, run := range p.Runs {
			if run.RunID == "" || seen[run.RunID] || run.Sequence == 0 || !contract.ValidEvidenceDigest("sha256:"+run.EventHash) {
				return false
			}
			seen[run.RunID] = true
		}
	}
	remaining := r.TotalMaxModelRequests
	if r.FirstMaxModelRequests == 0 || r.FirstMaxModelRequests > remaining {
		return false
	}
	remaining -= r.FirstMaxModelRequests
	change := 0
	for i := 1; i < n; i++ {
		b, a := old.Sequence.Candidates[i], h.Sequence.Candidates[i]
		cap := r.Tail[i-1].Admission.MaxModelRequests
		if b.TaskID != a.TaskID || b.CriterionID != a.CriterionID || b.Plan.TaskRevision != a.Plan.TaskRevision {
			return false
		}
		if b != a {
			if i < prefix || change >= len(v.Changes) {
				return false
			}
			c := v.Changes[change]
			change++
			if c.Ordinal != i+1 || c.TaskID != b.TaskID || c.CriterionID != b.CriterionID || c.OriginalPlan != b.Plan || c.CurrentPlan != a.Plan || a.Plan.DefinitionRevision <= b.Plan.DefinitionRevision || a.Plan.Digest == b.Plan.Digest || !contract.ValidEvidenceDigest(a.Plan.Digest) || c.OriginalMaxModelRequests != cap || c.CurrentMaxModelRequests == 0 || c.CurrentMaxModelRequests > cap {
				return false
			}
			cap = c.CurrentMaxModelRequests
		}
		if cap == 0 || cap > remaining {
			return false
		}
		remaining -= cap
	}
	if change != len(v.Changes) || v.ProposedTotalMaxModelRequests != r.TotalMaxModelRequests-remaining {
		return false
	}
	unsigned := v
	unsigned.Digest = ""
	d, e := canonicaljson.Fingerprint("yifold.goal-bounded-sequence-plan-repair.review.v1", unsigned)
	return e == nil && d == v.Digest && contract.ValidEvidenceDigest(d)
}
