// 已过期原目标修订之后的独立显式有限尾部授权，非续期。
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

const (
	goalRepairedTailGrantActionV1 = "grant-goal-repaired-tail"
	goalRepairedTailWatchActionV1 = "watch-goal-repaired-tail"
	goalRepairedTailReadActionV1  = "read-goal-repaired-tail"
)

type goalRepairedTailCLIArgsV1 struct {
	goalDeferredCLIArgs
	oldReview, oldGrant, repairFile string
	max                             uint64
}

func goalRepairedTailUsageV1(action string) string {
	base := "Usage: yifold task " + action + " <original-review.json> --expect-original-review-digest <sha256> --expect-original-grant-digest <sha256> --repair <repair.json> --expect-repair-digest <sha256>"
	decision := " --tail-max-model-requests <exact-sum> --accepted-at <UTC-RFC3339Nano> --expires-at <UTC-RFC3339Nano> --reason <explicit-reason>"
	if action == goalRepairedTailGrantActionV1 {
		base += decision
	} else if action == goalRepairedTailReadActionV1 {
		base += " (--expect-tail-grant-digest <sha256> |" + decision + ")"
	} else {
		base += " --expect-tail-grant-digest <sha256>"
	}
	return base + " --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]"
}
func parseGoalRepairedTailCLIArgsV1(action string, args []string) (goalRepairedTailCLIArgsV1, bool) {
	var out goalRepairedTailCLIArgsV1
	oldAction := goalDeferredWaitAction
	if action == goalRepairedTailGrantActionV1 {
		oldAction = goalDeferredGrantAction
	} else if action == goalRepairedTailReadActionV1 {
		oldAction = goalDeferredReadAction
	} else if action != goalRepairedTailWatchActionV1 {
		return out, false
	}
	var rest []string
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		k := args[i]
		switch k {
		case "--expect-review-digest", "--expect-grant-digest":
			return out, false
		case "--expect-original-review-digest", "--expect-original-grant-digest", "--repair", "--tail-max-model-requests", "--expect-repair-digest", "--expect-tail-grant-digest":
			if seen[k] || i+1 >= len(args) || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
				return out, false
			}
			seen[k] = true
			i++
			v := args[i]
			switch k {
			case "--expect-original-review-digest":
				out.oldReview = v
			case "--expect-original-grant-digest":
				out.oldGrant = v
			case "--repair":
				out.repairFile = v
			case "--tail-max-model-requests":
				if action != goalRepairedTailGrantActionV1 && action != goalRepairedTailReadActionV1 {
					return out, false
				}
				n, ok := preparedSkillCLIRevision(v)
				if !ok {
					return out, false
				}
				out.max = n
			case "--expect-repair-digest":
				rest = append(rest, "--expect-review-digest", v)
			case "--expect-tail-grant-digest":
				if action == goalRepairedTailGrantActionV1 {
					return out, false
				}
				rest = append(rest, "--expect-grant-digest", v)
			}
		default:
			rest = append(rest, k)
		}
	}
	p, ok := parseGoalDeferredCLIArgs(oldAction, rest)
	out.goalDeferredCLIArgs = p
	if !ok || !contract.ValidEvidenceDigest(out.oldReview) || !contract.ValidEvidenceDigest(out.oldGrant) || !reviewedSkillAbsolutePath(out.repairFile) || out.repairFile == p.file || (action == goalRepairedTailGrantActionV1 && out.max == 0) || (action == goalRepairedTailReadActionV1 && ((p.grantDigest == "") != (out.max != 0))) {
		return goalRepairedTailCLIArgsV1{}, false
	}
	return out, true
}
func decodeGoalRepairedTailCLIReviewV1(raw []byte, r app.GoalSequenceContinuationReviewV3, oldGrant, expected string) (app.GoalBoundedSequencePlanRepairReviewV1, bool) {
	var zero app.GoalBoundedSequencePlanRepairReviewV1
	if !utf8.Valid(raw) || len(raw) == 0 || len(raw) > goalDeferredReviewMaxBytes || !contract.ValidEvidenceDigest(expected) {
		return zero, false
	}
	canon, e := canonicaljson.Marshal(json.RawMessage(raw))
	if e != nil {
		return zero, false
	}
	var v app.GoalBoundedSequencePlanRepairReviewV1
	decoder := json.NewDecoder(bytes.NewReader(canon))
	decoder.DisallowUnknownFields()
	if e = decoder.Decode(&v); e != nil {
		return zero, false
	}
	typed, e := canonicaljson.Marshal(v)
	if e != nil || !bytes.Equal(canon, typed) || v.Digest != expected || !validGoalBoundedSequencePlanRepairCLI(r, oldGrant, v) {
		return zero, false
	}
	return v, true
}
func validGoalRepairedTailObservationCLI(r app.GoalBoundedSequencePlanRepairReviewV1, old, newDigest string, v app.GoalRepairedTailObservationV1) bool {
	k, n := r.Handoff.Checkpoint.AcceptedPrefix, len(r.Handoff.Sequence.Candidates)
	if k < 1 || k >= n || len(v.Stages) != n-k || v.OriginalGrantDigest != old || v.RepairDigest != r.Digest || v.GrantDigest != newDigest || v.AcceptedPrefix != k || v.ExpiresAt.IsZero() {
		return false
	}
	count := 0
	unknown := false
	for j, row := range v.Stages {
		c := r.Handoff.Sequence.Candidates[k+j]
		if row.Ordinal != k+j+1 || row.TaskID != c.TaskID || row.CriterionID != c.CriterionID {
			return false
		}
		switch row.Status {
		case "original_claim_recorded":
			if j != count || !contract.ValidEvidenceDigest(row.StageDigest) {
				return false
			}
			count++
		case "not_claimed_at_read":
			if row.StageDigest != "" {
				return false
			}
		case "unconfirmed":
			if row.StageDigest != "" {
				return false
			}
			unknown = true
		default:
			return false
		}
	}
	if unknown {
		return v.Status == "unconfirmed"
	}
	if count > 0 {
		return v.Status == "claims_recorded"
	}
	return v.Status == "grant_recorded"
}
func (command Command) taskGoalRepairedTailContinuationV1(ctx context.Context, action string, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, goalRepairedTailUsageV1(action))
		return ExitOK
	}
	p, ok := parseGoalRepairedTailCLIArgsV1(action, args)
	if !ok {
		fmt.Fprintln(command.Stderr, goalRepairedTailUsageV1(action))
		return ExitUsage
	}
	fail := func(e error) int {
		fmt.Fprintln(command.Stderr, "repaired tail authorization or first dispatch not confirmed; read-goal-repaired-tail using exact original new grant; do not retry a claimed task")
		if ctx.Err() != nil || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return ExitCancelled
		}
		return ExitFailed
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) || !preparedSkillCLIConfigFile(p.file) || !preparedSkillCLIConfigFile(p.repairFile) || (p.configPath != "" && !preparedSkillCLIConfigFile(p.configPath)) {
		return fail(nil)
	}
	body, e := readBoundedCandidate(p.file, goalDeferredReviewMaxBytes)
	if e != nil {
		return fail(e)
	}
	r, ok := decodeGoalSequenceReviewV3(body, p.oldReview)
	if !ok {
		return ExitUsage
	}
	raw, e := readBoundedCandidate(p.repairFile, goalDeferredReviewMaxBytes)
	if e != nil {
		return fail(e)
	}
	repair, ok := decodeGoalRepairedTailCLIReviewV1(raw, r, p.oldGrant, p.decision.ReviewDigest)
	if !ok {
		fmt.Fprintln(command.Stderr, "exact original review and B97 repair are required")
		return ExitUsage
	}
	cfg, e := command.loadConfig(p.workspace, p.configPath, config.Overrides{})
	if e != nil {
		return fail(e)
	}
	scope := app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}
	switch action {
	case goalRepairedTailGrantActionV1:
		g, e := command.Service.GrantGoalRepairedTailV1(ctx, scope, r, repair, p.oldGrant, p.decision, p.max)
		unsigned := g
		unsigned.GrantDigest = ""
		d, de := canonicaljson.Fingerprint("yifold.goal-repaired-tail.grant.v1", unsigned)
		if e != nil || ctx.Err() != nil || de != nil || !contract.ValidEvidenceDigest(d) || g.GrantDigest != d || g.Version != 1 || g.OriginalReviewDigest != r.Digest || g.OriginalGrantDigest != p.oldGrant || g.RepairDigest != repair.Digest || g.SequenceDigest != repair.Handoff.Checkpoint.SequenceDigest || g.ScopeDigest != r.ScopeDigest || g.AcceptedPrefix != repair.Handoff.Checkpoint.AcceptedPrefix || g.TailMaxModelRequests != p.max || g.Decision != p.decision || len(g.Admissions) != repair.Handoff.Checkpoint.Total-g.AcceptedPrefix {
			return fail(e)
		}
		return command.writeJSONOutput("task "+action, g)
	case goalRepairedTailReadActionV1:
		var v app.GoalRepairedTailObservationV1
		if p.grantDigest == "" {
			v, e = command.Service.ReadGoalRepairedTailByDecisionV1(ctx, scope, r, repair, p.oldGrant, p.decision, p.max)
			if e != nil || !contract.ValidEvidenceDigest(v.GrantDigest) || !v.ExpiresAt.Equal(p.decision.ExpiresAt) {
				return fail(e)
			}
			p.grantDigest = v.GrantDigest
		} else {
			v, e = command.Service.ReadGoalRepairedTailV1(ctx, scope, r, repair, p.oldGrant, p.grantDigest)
		}
		if e != nil || ctx.Err() != nil || !validGoalRepairedTailObservationCLI(repair, p.oldGrant, p.grantDigest, v) {
			return fail(e)
		}
		return command.writeJSONOutput("task "+action, v)
	default:
		v, e := command.Service.WatchGoalRepairedTailV1(ctx, scope, r, repair, p.oldGrant, p.grantDigest, app.GoalSequenceContinuationWatchOptionsV2{ReloadConfigPath: &p.configPath, OnWaiting: func(id app.TaskID) { fmt.Fprintln(command.Stderr, "waiting for exact original Task acceptance:", id) }})
		var w *ports.WaitingApprovalError
		if ctx.Err() != nil || !errors.As(e, &w) || w == nil || v.ID == "" || v.Workflow == nil || v.WorkflowBinding == nil || v.Workflow.PendingApproval == nil {
			return fail(e)
		}
		last := repair.Handoff.Sequence.Candidates[len(repair.Handoff.Sequence.Candidates)-1]
		pending := v.Workflow.PendingApproval
		if v.ID != last.TaskID || v.WorkflowBinding.GoalSequenceDigest != repair.Handoff.Checkpoint.SequenceDigest || v.WorkflowBinding.ReviewedPlanDigest != last.Plan.Digest || pending.RunID != w.RunID || pending.OperationID != w.OperationID || pending.Fingerprint != w.Fingerprint || w.OperationID == "" || w.Fingerprint == "" {
			return fail(e)
		}
		cold, ce := command.Service.GetTask(ctx, scope, v.ID)
		o, oe := command.Service.ReadGoalRepairedTailV1(ctx, scope, r, repair, p.oldGrant, p.grantDigest)
		if ce != nil || oe != nil || ctx.Err() != nil || !reflect.DeepEqual(v, cold) || !validGoalRepairedTailObservationCLI(repair, p.oldGrant, p.grantDigest, o) || o.Status != "claims_recorded" {
			return fail(errors.Join(ce, oe))
		}
		for _, row := range o.Stages {
			if row.Status != "original_claim_recorded" {
				return fail(nil)
			}
		}
		return command.reportTaskExecution("task "+action, p.json, v, preparedSkillCLIError{cause: e, message: "original repaired final Task waiting for exact tool approval"})
	}
}
