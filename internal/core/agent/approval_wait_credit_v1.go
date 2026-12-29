package agent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

var errApprovalWaitCreditV1 = errors.New("approval wait credit does not match the active eligible approval")

// validateApprovalWaitResumeV1 必须先于任何历史修复或副作用。专属授权、普通脚本工具
// 和非批准恢复没有等待额度入口；宿主显式启用后，缺失原 Ask 回执同样失败关闭。
func (loop *Loop) validateApprovalWaitResumeV1(input RunInput, approval ports.Approval, events []domain.Event, projection domain.RunProjection, scripted bool, calls []ports.ToolCall) error {
	grant := input.ApprovalWaitCreditV1
	if !loop.ApprovalWaitCreditEnabledV1 {
		if grant != nil {
			return errApprovalWaitCreditV1
		}
		return nil
	}
	if grant == nil || grant.Validate() != nil || !approval.Approve || approval.Fingerprint == "" ||
		len(events) == 0 || projection.State != domain.RunRunning || projection.Cancelling() ||
		projection.PendingOperation != nil || len(projection.StartedOperations()) != 0 || projection.PendingApproval == nil || projection.CurrentTurn == nil ||
		projection.PendingApproval.Fingerprint != approval.Fingerprint {
		return errApprovalWaitCreditV1
	}
	ask := events[len(events)-1]
	pending := projection.PendingApproval
	if ask.Type != domain.EventApprovalRequested || ask.RunID != input.RunID || ask.WorkspaceHash != input.WorkspaceHash ||
		ask.Seq != grant.AskSequence || ask.Seq != projection.LastSeq || ask.EventHash != grant.AskEventHash ||
		ask.TurnID == nil || *ask.TurnID != *projection.CurrentTurn || ask.OperationID == nil || *ask.OperationID != pending.OperationID ||
		(input.ResumeFromSeq != 0 && input.ResumeFromSeq != ask.Seq) ||
		grant.CutoffAt.Before(ask.OccurredAt) || grant.CutoffAt.After(time.Now().UTC()) {
		return errApprovalWaitCreditV1
	}
	var payload struct {
		Fingerprint string `json:"fingerprint"`
	}
	if json.Unmarshal(ask.Payload, &payload) != nil || payload.Fingerprint != pending.Fingerprint {
		return errApprovalWaitCreditV1
	}
	if scripted {
		if len(calls) != 0 {
			return errApprovalWaitCreditV1
		}
		if _, ok := proposedVerificationCommand(events, pending.OperationID); !ok {
			return errApprovalWaitCreditV1
		}
		// Program 是原无模型固定验证运行，而非普通模型 Run 的验证分支。
		for _, event := range events {
			if event.Type == domain.EventModelRequestStarted || event.Type == domain.EventModelResponseFinished {
				return errApprovalWaitCreditV1
			}
		}
	} else {
		call, ok := proposedToolCall(events, pending.OperationID)
		response, responded := completedModelResponseForTurn(events, *projection.CurrentTurn)
		if !ok || !responded {
			return errApprovalWaitCreditV1
		}
		// 模型响应和工具提议必须同源。普通脚本工具不能通过 Resume 冒充 Worker。
		matches := 0
		for _, candidate := range response.ToolCalls {
			if candidate.ID == call.ID && candidate.Name == call.Name && equalVerificationArguments(candidate.Arguments, call.Arguments) {
				matches++
			}
		}
		if matches != 1 {
			return errApprovalWaitCreditV1
		}
	}
	return nil
}

// appendApprovalWaitGrantV1 再冷读原 Ask 并核对当前预算窗口后追加唯一普通 Grant。
// actor 的旧普通、固定验证两种字节形式严格不变。
func (loop *Loop) appendApprovalWaitGrantV1(ctx context.Context, projection *domain.RunProjection, input RunInput, turn domain.TurnID, op domain.OperationID, approval ports.Approval, scripted bool) error {
	actor := "user"
	if scripted {
		actor = ""
	}
	draft := domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventApprovalGranted, TurnID: &turn, OperationID: &op, Payload: mustJSON(struct {
		Fingerprint string                      `json:"fingerprint"`
		Actor       string                      `json:"actor,omitempty"`
		Credit      *domain.ApprovalWaitGrantV1 `json:"approval_wait_credit_v1,omitempty"`
	}{Fingerprint: approval.Fingerprint, Actor: actor, Credit: input.ApprovalWaitCreditV1})}
	if input.ApprovalWaitCreditV1 != nil || loop.ApprovalWaitCreditEnabledV1 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		events, err := loop.Journal.Load(context.WithoutCancel(ctx), input.RunID)
		if err != nil {
			return err
		}
		if err = loop.validateApprovalWaitResumeV1(input, approval, events, *projection, scripted, nil); err != nil {
			return err
		}
		if projection.CurrentTurn == nil || *projection.CurrentTurn != turn || projection.PendingApproval == nil || projection.PendingApproval.OperationID != op {
			return errApprovalWaitCreditV1
		}
		draft.OccurredAt = time.Now().UTC()
		if draft.OccurredAt.Before(input.ApprovalWaitCreditV1.CutoffAt) {
			return errApprovalWaitCreditV1
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return loop.append(ctx, projection, draft)
}
