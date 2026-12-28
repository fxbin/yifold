// [INPUT]: 明确原已验收交接、单独选定的下一项及新有限预算，或原审阅文件与明确决定。
// [OUTPUT]: 原审阅、一次性首启的原任务回执，或原领取冷核对。
// [POS]: 不替操作者选择、批准工具、复用授权或补跑未知；App 持久化仍是唯一权威。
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
	"github.com/fxbin/yifold/internal/ports"
)

const (
	goalContinuationReviewAction = "review-goal-continuation"
	goalContinuationStartAction  = "start-reviewed-goal-continuation"
	goalContinuationReadAction   = "read-goal-continuation"
	// 两份有界交接和原计划准入的少量结构化元数据。
	goalContinuationReviewMaxBytes = 4 * app.GoalHandoffMaxBytes
)

type goalContinuationCLIArgs struct {
	file, workspace, state, config string
	next                           app.GoalSequenceItem
	budget                         uint64
	decision                       app.GoalContinuationDecisionV1
	json                           bool
}

func goalContinuationUsage(action string) string {
	common := " --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]"
	base := "Usage: yifold task " + action
	switch action {
	case goalContinuationReviewAction:
		return base + " <accepted-handoff.json> --next-task <task-id> --task-revision <n> --definition-revision <n> --max-model-requests <n>" + common
	case goalContinuationStartAction:
		return base + " <review.json> --expect-review-digest <sha256> --accepted-at <UTC-RFC3339Nano> --reason <explicit-reason>" + common
	default:
		return base + " <review.json> --expect-review-digest <sha256>" + common
	}
}

// parseGoalContinuationCLIArgs 拒绝不明确或重复的选项；作用域必须显式，每个动作独立。
func parseGoalContinuationCLIArgs(action string, args []string) (goalContinuationCLIArgs, bool) {
	var out goalContinuationCLIArgs
	required := map[string]bool{"--workspace": true, "--state-dir": true, "--config": false}
	switch action {
	case goalContinuationReviewAction:
		for _, name := range []string{"--next-task", "--task-revision", "--definition-revision", "--max-model-requests"} {
			required[name] = true
		}
	case goalContinuationStartAction:
		required["--expect-review-digest"], required["--accepted-at"], required["--reason"] = true, true, true
	case goalContinuationReadAction:
		required["--expect-review-digest"] = true
	default:
		return out, false
	}
	values := map[string]string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--json" {
			if out.json {
				return goalContinuationCLIArgs{}, false
			}
			out.json = true
			continue
		}
		if _, known := required[arg]; known {
			if i+1 >= len(args) || values[arg] != "" || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
				return goalContinuationCLIArgs{}, false
			}
			values[arg] = args[i+1]
			i++
			continue
		}
		if strings.HasPrefix(arg, "-") || out.file != "" || !reviewedSkillAbsolutePath(arg) {
			return goalContinuationCLIArgs{}, false
		}
		out.file = arg
	}
	for name, require := range required {
		if require && values[name] == "" {
			return goalContinuationCLIArgs{}, false
		}
	}
	out.workspace, out.state, out.config = values["--workspace"], values["--state-dir"], values["--config"]
	if out.file == "" || !reviewedSkillAbsolutePath(out.workspace) || !reviewedSkillAbsolutePath(out.state) || out.config != "" && !reviewedSkillAbsolutePath(out.config) {
		return goalContinuationCLIArgs{}, false
	}
	if action == goalContinuationReviewAction {
		rev, okRev := preparedSkillCLIRevision(values["--task-revision"])
		def, okDef := preparedSkillCLIRevision(values["--definition-revision"])
		budget, okBudget := preparedSkillCLIRevision(values["--max-model-requests"])
		if !okRev || !okDef || !okBudget || !preparedSkillCLITaskID.MatchString(values["--next-task"]) {
			return goalContinuationCLIArgs{}, false
		}
		out.next = app.GoalSequenceItem{TaskID: app.TaskID(values["--next-task"]), TaskRevision: rev, DefinitionRevision: def}
		out.budget = budget
		return out, true
	}
	out.decision.ReviewDigest = values["--expect-review-digest"]
	if !contract.ValidEvidenceDigest(out.decision.ReviewDigest) {
		return goalContinuationCLIArgs{}, false
	}
	if action == goalContinuationStartAction {
		raw := values["--accepted-at"]
		at, err := time.Parse(time.RFC3339Nano, raw)
		reason := values["--reason"]
		if err != nil || at.IsZero() || at.UTC().Format(time.RFC3339Nano) != raw || !utf8.ValidString(reason) || strings.TrimSpace(reason) == "" || len(reason) > 512 || strings.ContainsFunc(reason, unicode.IsControl) || string(contract.Redact([]byte(reason))) != reason {
			return goalContinuationCLIArgs{}, false
		}
		out.decision.AcceptedAt, out.decision.Reason = at.UTC(), reason
	}
	return out, true
}

// decodeGoalContinuationReview 只接受原输出 DTO 的等价完整 JSON：拒绝重复键、未知字段、
// 大小写别名/省略或额外字段、非规范数值及尾部数据。App 另做真实摘要和验收重核。
func decodeGoalContinuationReview(raw []byte, expected string) (app.GoalContinuationReviewV1, bool) {
	var result app.GoalContinuationReviewV1
	if !utf8.Valid(raw) || len(raw) == 0 || len(raw) > goalContinuationReviewMaxBytes || !contract.ValidEvidenceDigest(expected) {
		return result, false
	}
	normalized, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return result, false
	}
	decoder := json.NewDecoder(bytes.NewReader(normalized))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&result); err != nil {
		return app.GoalContinuationReviewV1{}, false
	}
	canonical, err := canonicaljson.Marshal(result)
	if err != nil || !bytes.Equal(canonical, normalized) || result.Version != 1 || result.Digest != expected || !contract.ValidEvidenceDigest(result.ScopeDigest) {
		return app.GoalContinuationReviewV1{}, false
	}
	// App 使用同一版本域验证完整审阅；先拒绝用户文件中的篡改，不读取其他状态。
	withoutDigest := result
	withoutDigest.Digest = ""
	digest, err := canonicaljson.Fingerprint("yifold.goal-continuation.review.v1", withoutDigest)
	if err != nil || digest != expected {
		return app.GoalContinuationReviewV1{}, false
	}
	return result, true
}

func (command Command) goalContinuationFailure(action string, err error) int {
	if action == goalContinuationStartAction {
		fmt.Fprintln(command.Stderr, "reviewed goal continuation not confirmed; use read-goal-continuation with the original review and scope; do not retry or start another task automatically")
	} else {
		fmt.Fprintln(command.Stderr, "goal continuation review or original claim not confirmed")
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return ExitCancelled
	}
	if err == nil {
		return ExitFailed
	}
	return exitFor(err)
}

func (command Command) taskGoalContinuation(ctx context.Context, action string, args []string) int {
	label := "task " + action
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, goalContinuationUsage(action))
		return ExitOK
	}
	p, valid := parseGoalContinuationCLIArgs(action, args)
	if !valid {
		fmt.Fprintln(command.Stderr, goalContinuationUsage(action))
		return ExitUsage
	}
	if ctx.Err() != nil {
		return ExitCancelled
	}
	if !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) || !preparedSkillCLIConfigFile(p.file) || (p.config != "" && !preparedSkillCLIConfigFile(p.config)) {
		return command.goalContinuationFailure(action, nil)
	}
	limit := int64(goalContinuationReviewMaxBytes)
	if action == goalContinuationReviewAction {
		limit = app.GoalHandoffMaxBytes
	}
	body, err := readBoundedCandidate(p.file, limit)
	if err != nil {
		return command.goalContinuationFailure(action, err)
	}
	var review app.GoalContinuationReviewV1
	if action != goalContinuationReviewAction {
		review, valid = decodeGoalContinuationReview(body, p.decision.ReviewDigest)
		if !valid {
			fmt.Fprintln(command.Stderr, "an exact original goal continuation review and digest are required")
			return ExitUsage
		}
	}
	cfg, err := command.loadConfig(p.workspace, p.config, config.Overrides{})
	if err != nil {
		return command.goalContinuationFailure(action, err)
	}
	scope := app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}
	if action == goalContinuationReviewAction {
		review, err = command.Service.ReviewGoalContinuationV1(ctx, scope, body, p.next, p.budget)
		if err != nil || ctx.Err() != nil || review.Version != 1 || !contract.ValidEvidenceDigest(review.Digest) || !review.Accepted.Checkpoint.ReviewOnly || !review.Next.Checkpoint.ReviewOnly ||
			review.Next.Checkpoint.TaskID != p.next.TaskID || review.Admission.TaskID != p.next.TaskID || review.Admission.Anchor.TaskRevision != p.next.TaskRevision || review.Admission.Anchor.DefinitionRevision != p.next.DefinitionRevision || review.Admission.MaxModelRequests != p.budget {
			if err == nil {
				err = ctx.Err()
			}
			return command.goalContinuationFailure(action, err)
		}
		// 始终输出可另存的原审阅 JSON，不生成 shell、授权或执行下一项。
		return command.writeJSONOutput(label, review)
	}
	if action == goalContinuationReadAction {
		observed, err := command.Service.ReadGoalContinuationV1(ctx, scope, review)
		if err != nil || ctx.Err() != nil || !observed.AttemptRecorded || observed.ReviewDigest != review.Digest || observed.Current.ID != review.Next.Checkpoint.TaskID {
			if err == nil {
				err = ctx.Err()
			}
			return command.goalContinuationFailure(action, err)
		}
		return command.writeJSONOutput(label, observed)
	}
	view, err := command.Service.StartReviewedGoalContinuationV1(ctx, scope, review, p.decision, nil)
	return command.reportGoalContinuationStart(ctx, p.json, review, view, err)
}

// 未知错误仅提示冷核对；不从部分 View 推断成功或自动转普通首启。
func (command Command) reportGoalContinuationStart(ctx context.Context, jsonOutput bool, review app.GoalContinuationReviewV1, view app.TaskView, err error) int {
	const action = goalContinuationStartAction
	var pending *ports.WaitingApprovalError
	waiting := errors.As(err, &pending)
	// 原调用已取消时，不能把同时返回的待审批错误当作仍可交互的成功回执。
	if contextErr := ctx.Err(); contextErr != nil {
		return command.goalContinuationFailure(action, contextErr)
	}
	if err != nil && !waiting {
		return command.goalContinuationFailure(action, err)
	}
	b, w := view.WorkflowBinding, view.Workflow
	if view.ID != review.Next.Checkpoint.TaskID || b == nil || w == nil || !b.Attached || b.GoalSequenceDigest != review.Next.Checkpoint.SequenceDigest ||
		b.AuthorizedRevision != review.Admission.Anchor.TaskRevision || b.DefinitionRevision != review.Admission.Anchor.DefinitionRevision || b.ReviewedPlanDigest != review.Admission.Anchor.Digest ||
		b.ConfigFingerprint != review.Admission.ConfigFingerprint || w.WorkflowID != b.WorkflowID || w.TaskID != string(view.ID) ||
		(waiting && (pending == nil || pending.RunID == "" || pending.OperationID == "" || pending.Fingerprint == "" || w.PendingApproval == nil ||
			w.PendingApproval.RunID != pending.RunID || w.PendingApproval.OperationID != pending.OperationID || w.PendingApproval.Fingerprint != pending.Fingerprint)) {
		return command.goalContinuationFailure(action, nil)
	}
	if waiting {
		err = preparedSkillCLIError{cause: err, message: "original next task waiting for exact tool approval"}
	}
	return command.reportTaskExecution("task "+action, jsonOutput, view, err)
}
