package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const taskCoordinatorStatusV1 = "builder-coordinator-status"
const taskCoordinatorStatusUsageV1 = "yifold task " + taskCoordinatorStatusV1 + " <original-review.json> --confirm-digest <sha256> --workspace <absolute> --state-dir <absolute> --json"

type taskCoordinatorStatusArgsV1 struct {
	reviewPath, expectedDigest, workspace, stateDir string
}

func parseTaskCoordinatorStatusArgsV1(args []string) (taskCoordinatorStatusArgsV1, bool) {
	var p taskCoordinatorStatusArgsV1
	if len(args) == 0 || !reviewedSkillAbsolutePath(args[0]) {
		return p, false
	}
	p.reviewPath = args[0]
	values := map[string]*string{"--confirm-digest": &p.expectedDigest, "--workspace": &p.workspace, "--state-dir": &p.stateDir}
	jsonOut := false
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "--json" {
			if jsonOut {
				return p, false
			}
			jsonOut = true
			continue
		}
		dst, ok := values[a]
		if !ok || *dst != "" || i+1 >= len(args) {
			return p, false
		}
		i++
		v := args[i]
		if v == "" || strings.HasPrefix(v, "-") || strings.TrimSpace(v) != v {
			return p, false
		}
		*dst = v
	}
	return p, jsonOut && contract.ValidEvidenceDigest(p.expectedDigest) && reviewedSkillAbsolutePath(p.workspace) && reviewedSkillAbsolutePath(p.stateDir)
}

// taskBuilderCoordinatorStatusV1 只核对原尝试的本机事实，不加载配置或重派。
func (command Command) taskBuilderCoordinatorStatusV1(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, taskCoordinatorStatusUsageV1)
		return ExitOK
	}
	p, ok := parseTaskCoordinatorStatusArgsV1(args)
	if !ok {
		fmt.Fprintln(command.Stderr, taskCoordinatorStatusUsageV1)
		return ExitUsage
	}
	label := "task " + taskCoordinatorStatusV1
	review, e := app.ReadTaskBuilderCoordinatorReviewFileV1(p.reviewPath, p.expectedDigest)
	if e != nil {
		fmt.Fprintln(command.Stderr, label+": original review unavailable or invalid; no model requested")
		return ExitUsage
	}
	scope := app.TaskScope{Workspace: p.workspace, StateDir: p.stateDir, Config: config.Defaults()}
	view, e := command.Service.ReadTaskBuilderCoordinatorStatusV1(ctx, scope, review, p.expectedDigest)
	if e != nil {
		fmt.Fprintln(command.Stderr, label+": original coordinator status not verified; no model requested; do not retry this review")
		return exitFor(e)
	}
	return command.writeJSONOutput(label, view)
}

// taskCoordinatorFailureObservationSuffixV1 只附加应用层已核对的固定词表；不输出任意错误、
// URL、响应、结束原因或文件内容。旧的未知/截止主提示仍由原入口给出。
func taskCoordinatorFailureObservationSuffixV1(err error) string {
	var failure *app.TaskBuilderCoordinatorFailureErrorV1
	if !errors.As(err, &failure) || failure == nil {
		return ""
	}
	v, ok := failure.SafeObservation()
	if !ok {
		return ""
	}
	switch v.Stage {
	case "provider_setup", "stream", "graph", "seal", "record", "guard":
	default:
		return ""
	}
	switch v.Reason {
	case "provider_setup_failed", "guard_rejected", "context_deadline", "context_cancelled", "unexpected_event",
		"invalid_usage", "usage_not_observed", "text_limit", "stop_length", "stop_not_accepted", "stream_incomplete",
		"empty_text", "transport", "invalid_response", "provider_rejected", "unknown",
		"candidate_validation_failed", "invalid_graph", "candidate_seal_failed", "candidate_record_failed":
	default:
		return ""
	}
	suffix := " (local observation: stage=" + v.Stage + ", reason=" + v.Reason
	// SafeObservation 已按原图阶段、显式模式及封闭领域词表校验 proposal_issue。
	if v.ProposalIssue != "" {
		if v.Stage != "graph" || v.Reason != "candidate_validation_failed" {
			return ""
		}
		suffix += ", proposal_issue=" + v.ProposalIssue
	}
	return suffix + ")"
}
