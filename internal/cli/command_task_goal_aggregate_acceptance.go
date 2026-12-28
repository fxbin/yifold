package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	goalAggregateReviewActionV1  = "review-goal-aggregate-acceptance"
	goalAggregateConfirmActionV1 = "confirm-goal-aggregate-acceptance"
	goalAggregateReadActionV1    = "read-goal-aggregate-acceptance"
)

type goalAggregateCLIArgsV1 struct {
	file, workspace, state, config string
	taskID                         app.TaskID
	lineage                        []string
	reviewDigest, decisionDigest   string
	decision                       app.GoalAggregateAcceptanceDecisionV1
	json                           bool
}

func goalAggregateUsageV1(action string) string {
	suffix := " --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]"
	var args string
	switch action {
	case goalAggregateReviewActionV1:
		args = "<final-handoff.json> [--lineage <prior-handoff.json> ...] --integration-task <task-id>"
	case goalAggregateConfirmActionV1:
		args = "<review.json> --expect-review-digest <sha256> --accepted-at <UTC-RFC3339Nano> --reason <reason> --allow-complete"
	case goalAggregateReadActionV1:
		args = "<parent-task-id> --result-revision 2 --expect-review-digest <sha256> --expect-decision-digest <sha256>"
	}
	return "Usage: yifold task " + action + " " + args + suffix
}
func parseGoalAggregateCLIArgsV1(action string, args []string) (goalAggregateCLIArgsV1, bool) {
	var out, zero goalAggregateCLIArgsV1
	keys := map[string]bool{"--workspace": true, "--state-dir": true, "--config": false}
	switch action {
	case goalAggregateReviewActionV1:
		keys["--integration-task"] = true
	case goalAggregateConfirmActionV1:
		keys["--expect-review-digest"] = true
		keys["--accepted-at"] = true
		keys["--reason"] = true
	case goalAggregateReadActionV1:
		keys["--expect-review-digest"] = true
		keys["--expect-decision-digest"] = true
		keys["--result-revision"] = true
	default:
		return zero, false
	}
	vals := map[string]string{}
	var position string
	seenLineage := map[string]bool{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--json":
			if out.json {
				return zero, false
			}
			out.json = true
			continue
		case "--allow-complete":
			if action != goalAggregateConfirmActionV1 || out.decision.AllowComplete {
				return zero, false
			}
			out.decision.AllowComplete = true
			continue
		case "--lineage":
			if action != goalAggregateReviewActionV1 || i+1 >= len(args) || len(out.lineage) >= app.GoalAggregateMaxChildrenV1-1 {
				return zero, false
			}
			i++
			path := args[i]
			if !reviewedSkillAbsolutePath(path) || seenLineage[path] {
				return zero, false
			}
			seenLineage[path] = true
			out.lineage = append(out.lineage, path)
			continue
		}
		if _, known := keys[arg]; known {
			if i+1 >= len(args) || vals[arg] != "" || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
				return zero, false
			}
			i++
			vals[arg] = args[i]
			continue
		}
		if position != "" || strings.HasPrefix(arg, "-") {
			return zero, false
		}
		position = arg
	}
	for k, need := range keys {
		if need && vals[k] == "" {
			return zero, false
		}
	}
	out.workspace, out.state, out.config = vals["--workspace"], vals["--state-dir"], vals["--config"]
	if !reviewedSkillAbsolutePath(out.workspace) || !reviewedSkillAbsolutePath(out.state) || (out.config != "" && !reviewedSkillAbsolutePath(out.config)) {
		return zero, false
	}
	if action == goalAggregateReadActionV1 {
		if !preparedSkillCLITaskID.MatchString(position) || vals["--result-revision"] != "2" {
			return zero, false
		}
		out.taskID = app.TaskID(position)
		out.decisionDigest = vals["--expect-decision-digest"]
		if !contract.ValidEvidenceDigest(out.decisionDigest) {
			return zero, false
		}
	} else {
		if !reviewedSkillAbsolutePath(position) || seenLineage[position] {
			return zero, false
		}
		out.file = position
	}
	if action == goalAggregateReviewActionV1 {
		id := vals["--integration-task"]
		if !preparedSkillCLITaskID.MatchString(id) {
			return zero, false
		}
		out.taskID = app.TaskID(id)
		return out, true
	}
	out.reviewDigest = vals["--expect-review-digest"]
	if !contract.ValidEvidenceDigest(out.reviewDigest) {
		return zero, false
	}
	if action == goalAggregateConfirmActionV1 {
		raw, reason := vals["--accepted-at"], vals["--reason"]
		at, e := time.Parse(time.RFC3339Nano, raw)
		if !out.decision.AllowComplete || e != nil || at.IsZero() || at.UTC().Format(time.RFC3339Nano) != raw ||
			!utf8.ValidString(reason) || strings.TrimSpace(reason) != reason || reason == "" || len(reason) > 1024 || strings.ContainsFunc(reason, unicode.IsControl) ||
			string(contract.Redact([]byte(reason))) != reason {
			return zero, false
		}
		out.decision.ReviewDigest = out.reviewDigest
		out.decision.AcceptedAt = at.UTC()
		out.decision.Reason = reason
	}
	return out, true
}
func decodeGoalAggregateReviewV1(raw []byte, digest string) (app.GoalAggregateAcceptanceReviewV1, bool) {
	var r, zero app.GoalAggregateAcceptanceReviewV1
	if len(raw) == 0 || len(raw) > app.GoalAggregateReviewMaxBytesV1 || !utf8.Valid(raw) || !contract.ValidEvidenceDigest(digest) {
		return zero, false
	}
	normal, e := canonicaljson.Marshal(json.RawMessage(raw))
	if e != nil {
		return zero, false
	}
	d := json.NewDecoder(bytes.NewReader(normal))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil {
		return zero, false
	}
	typed, e := canonicaljson.Marshal(r)
	if e != nil || !bytes.Equal(typed, normal) || r.Version != 1 || !r.ReviewOnly || r.Digest != digest || !contract.ValidEvidenceDigest(r.ScopeDigest) {
		return zero, false
	}
	unsigned := r
	unsigned.Digest = ""
	actual, e := canonicaljson.Fingerprint("yifold.goal-aggregate.review.v1", unsigned)
	if e != nil || actual != digest {
		return zero, false
	}
	return r, true
}
func (command Command) taskGoalAggregateAcceptanceV1(ctx context.Context, action string, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, goalAggregateUsageV1(action))
		return ExitOK
	}
	p, ok := parseGoalAggregateCLIArgsV1(action, args)
	if !ok {
		fmt.Fprintln(command.Stderr, goalAggregateUsageV1(action))
		return ExitUsage
	}
	fail := func(err error) int {
		if action == goalAggregateConfirmActionV1 {
			fmt.Fprintln(command.Stderr, "original parent aggregate completion not confirmed; use the exact original parent/review/decision cold read; do not retry or start a Run")
		} else {
			fmt.Fprintln(command.Stderr, "original parent aggregate evidence not confirmed")
		}
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return ExitCancelled
		}
		return ExitFailed
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) || (action != goalAggregateReadActionV1 && p.config != "" && !preparedSkillCLIConfigFile(p.config)) || (p.file != "" && !preparedSkillCLIConfigFile(p.file)) {
		return fail(nil)
	}
	// Historical cold read uses only the original persisted configuration
	// fingerprints. The optional config path is not opened in this action.
	configuration := config.Defaults()
	if action != goalAggregateReadActionV1 {
		var e error
		configuration, e = command.loadConfig(p.workspace, p.config, config.Overrides{})
		if e != nil {
			return fail(e)
		}
	}
	scope := app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: configuration}
	label := "task " + action
	switch action {
	case goalAggregateReviewActionV1:
		raw, e := readBoundedCandidate(p.file, app.GoalHandoffMaxBytes)
		if e != nil {
			return fail(e)
		}
		prior := make([][]byte, 0, len(p.lineage))
		for _, f := range p.lineage {
			if !preparedSkillCLIConfigFile(f) {
				return fail(nil)
			}
			raw, e := readBoundedCandidate(f, app.GoalHandoffMaxBytes)
			if e != nil {
				return fail(e)
			}
			prior = append(prior, raw)
		}
		r, e := command.Service.ReviewGoalAggregateAcceptanceV1(ctx, scope, raw, prior, p.taskID)
		if e != nil || ctx.Err() != nil || r.Version != 1 || !r.ReviewOnly || r.IntegrationTaskID != p.taskID || !contract.ValidEvidenceDigest(r.Digest) {
			return fail(e)
		}
		return command.writeJSONOutput(label, r)
	case goalAggregateConfirmActionV1:
		raw, e := readBoundedCandidate(p.file, app.GoalAggregateReviewMaxBytesV1)
		if e != nil {
			return fail(e)
		}
		r, ok := decodeGoalAggregateReviewV1(raw, p.reviewDigest)
		if !ok {
			fmt.Fprintln(command.Stderr, "exact original aggregate review and digest required")
			return ExitUsage
		}
		digest, e := canonicaljson.Fingerprint("yifold.goal-aggregate.decision.v1", p.decision)
		if e != nil {
			return fail(e)
		}
		v, e := command.Service.ConfirmGoalAggregateAcceptanceV1(ctx, scope, r, p.decision)
		a := v.GoalAggregateAcceptance
		if e != nil || ctx.Err() != nil || v.ID != r.ParentTaskID || v.Revision != 2 || v.State != "completed" || v.SchemaVersion != app.GoalAggregateAcceptedSchemaVersionV1 ||
			v.Completion != nil || v.WorkflowBinding != nil || len(v.Assignments) != 0 || a == nil || a.ReviewDigest != r.Digest || a.DecisionDigest != digest ||
			!a.AcceptedAt.Equal(p.decision.AcceptedAt) {
			fmt.Fprintf(command.Stderr, "original parent %s revision 2 review %s decision %s\n", r.ParentTaskID, r.Digest, digest)
			return fail(e)
		}
		return command.writeJSONOutput(label, v)
	case goalAggregateReadActionV1:
		r, e := command.Service.ReadGoalAggregateAcceptanceV1(ctx, scope, p.taskID, 2, p.reviewDigest, p.decisionDigest)
		if e != nil || ctx.Err() != nil || r.Version != 1 || r.Review.ParentTaskID != p.taskID || r.Review.Digest != p.reviewDigest || r.DecisionDigest != p.decisionDigest {
			return fail(e)
		}
		return command.writeJSONOutput(label, r)
	}
	return ExitUsage
}
