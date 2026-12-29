// 有界人工等待账本：仅回放现有运行事实，不发放审批，不改变运行状态。
package domain

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

var (
	// ErrApprovalWaitInvalid 表示冻结配置、时钟、原审批或其账本不能独立核验。
	ErrApprovalWaitInvalid = errors.New("invalid approval wait evidence")
	// ErrApprovalWaitExpired 表示原活跃墙钟、累计人工等待或绝对期限已耗尽。
	ErrApprovalWaitExpired = errors.New("approval wait budget expired")
)

const (
	maxApprovalWaitV1  = 24 * time.Hour
	maxApprovalTotalV1 = 7 * 24 * time.Hour
)

// ApprovalWaitDecisionV1 只描述当前宿主已核验的显式同一审批身份，不授予执行。
type ApprovalWaitDecisionV1 struct {
	RunID       RunID
	OperationID OperationID
	Fingerprint string
}

// ApprovalWaitGrantV1 是普通 approval_granted 附带的等待会计锚点。截止时刻由
// 宿主在本次控制入口采样，而非在扫描工作区、执行或冷恢复后重新计算。
type ApprovalWaitGrantV1 struct {
	AskSequence  uint64    `json:"ask_sequence"`
	AskEventHash string    `json:"ask_event_hash"`
	CutoffAt     time.Time `json:"cutoff_at"`
}

func validApprovalWaitHashV1(value string) bool {
	b, err := hex.DecodeString(value)
	return err == nil && len(b) == 32 && hex.EncodeToString(b) == value && value != GenesisHash
}

func validApprovalWaitDigestV1(value string) bool {
	s, ok := strings.CutPrefix(value, "sha256:")
	return ok && validApprovalWaitHashV1(s)
}

// Validate 仅核对记录本身的形状，完整锚点和期限由回放校验。
func (g ApprovalWaitGrantV1) Validate() error {
	if g.AskSequence == 0 || !validApprovalWaitHashV1(g.AskEventHash) || g.CutoffAt.IsZero() || g.CutoffAt.Location() != time.UTC {
		return ErrApprovalWaitInvalid
	}
	return nil
}

// decodeApprovalWaitGrantV1 拒绝嵌套的重复键、别名、null 和额外字段，避免
// typed decode 将不同的等待凭据解释成同一会计记录。
func decodeApprovalWaitGrantV1(raw json.RawMessage) (ApprovalWaitGrantV1, error) {
	var g ApprovalWaitGrantV1
	decoder := json.NewDecoder(bytes.NewReader(raw))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return g, ErrApprovalWaitInvalid
	}
	seen := map[string]bool{}
	for decoder.More() {
		token, err := decoder.Token()
		name, ok := token.(string)
		if err != nil || !ok || seen[name] {
			return g, ErrApprovalWaitInvalid
		}
		seen[name] = true
		switch name {
		case "ask_sequence":
			err = decoder.Decode(&g.AskSequence)
		case "ask_event_hash":
			err = decoder.Decode(&g.AskEventHash)
		case "cutoff_at":
			err = decoder.Decode(&g.CutoffAt)
		default:
			return g, ErrApprovalWaitInvalid
		}
		if err != nil {
			return g, ErrApprovalWaitInvalid
		}
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || len(seen) != 3 {
		return g, ErrApprovalWaitInvalid
	}
	if _, err := decoder.Token(); err != io.EOF {
		return g, ErrApprovalWaitInvalid
	}
	return g, g.Validate()
}

type approvalWaitAskV1 struct {
	sequence    uint64
	hash        string
	at          time.Time
	operation   OperationID
	turn        TurnID
	fingerprint string
}

// ApprovalWaitDeadlineV1 仅供已选择该档位的新 Worker/Program 使用。旧路径
// 不进入此函数。先核对原哈希链、时间与配置，再累计明确授权的等待区间；
// 新等待只能由准确的显式原审批在原 Ask 链头计算一次。函数不访问时钟或存储。
func ApprovalWaitDeadlineV1(events []Event, expectedConfigFingerprint string, active, waitCap time.Duration, at time.Time, decision *ApprovalWaitDecisionV1) (time.Time, *ApprovalWaitGrantV1, error) {
	invalid := func(why string) (time.Time, *ApprovalWaitGrantV1, error) {
		return time.Time{}, nil, fmt.Errorf("%w: %s", ErrApprovalWaitInvalid, why)
	}
	expired := func(why string) (time.Time, *ApprovalWaitGrantV1, error) {
		return time.Time{}, nil, fmt.Errorf("%w: %s", ErrApprovalWaitExpired, why)
	}
	if active <= 0 || waitCap <= 0 || waitCap > maxApprovalWaitV1 || active > maxApprovalTotalV1-waitCap ||
		at.IsZero() || !validApprovalWaitDigestV1(expectedConfigFingerprint) || len(events) == 0 || events[0].Type != EventRunCreated {
		return invalid("invalid frozen budget, clock or creation")
	}
	if err := VerifyChain(events); err != nil || BoundedApprovalCreatedMediaV1(events[0]) != "" {
		return invalid("unverified or different approval family")
	}
	var creation RunCreatedPayload
	if json.Unmarshal(events[0].Payload, &creation) != nil || creation.ConfigFingerprint != expectedConfigFingerprint {
		return invalid("frozen run configuration differs")
	}
	created := events[0].OccurredAt
	if created.IsZero() || at.Before(created) {
		return invalid("invalid creation clock")
	}
	hard := created.Add(active + waitCap)
	var previous time.Time
	var credited time.Duration
	var pending *approvalWaitAskV1
	var projection RunProjection
	inFlight := map[AttemptID]TurnID{}
	completed := map[AttemptID]bool{}
	for i, event := range events {
		if event.OccurredAt.IsZero() || event.OccurredAt.Before(previous) || event.OccurredAt.After(at) {
			return invalid("nonmonotonic or future journal clock")
		}
		previous = event.OccurredAt
		if pending != nil && event.Type != EventApprovalGranted && event.Type != EventApprovalDenied && event.Type != EventScopedApprovalAttemptedV1 && event.Type != EventApprovalGrantedScopedV1 {
			return invalid("approval interval is not a sole direct parked Ask")
		}
		switch event.Type {
		case EventModelRequestStarted:
			if event.AttemptID == nil || event.TurnID == nil || completed[*event.AttemptID] || *event.AttemptID == "" {
				return invalid("unbound model attempt")
			}
			if _, exists := inFlight[*event.AttemptID]; exists {
				return invalid("duplicate model attempt")
			}
			inFlight[*event.AttemptID] = *event.TurnID
		case EventModelResponseFinished, EventModelRequestFailed:
			if event.AttemptID == nil || event.TurnID == nil {
				return invalid("unbound model outcome")
			}
			turn, exists := inFlight[*event.AttemptID]
			if !exists || turn != *event.TurnID {
				return invalid("unmatched model outcome")
			}
			delete(inFlight, *event.AttemptID)
			completed[*event.AttemptID] = true
		case EventApprovalRequested:
			if i == 0 || event.OperationID == nil || event.TurnID == nil || projection.CurrentTurn == nil ||
				*event.TurnID != *projection.CurrentTurn || projection.PendingApproval != nil || projection.PendingOperation != nil ||
				len(projection.StartedOperations()) != 0 || len(inFlight) != 0 || len(projection.Children) != 0 {
				return invalid("Ask overlaps an unfinished operation or model request")
			}
			before := events[i-1]
			var policy struct {
				Effect      string `json:"effect"`
				Fingerprint string `json:"fingerprint"`
			}
			var ask struct {
				Fingerprint string `json:"fingerprint"`
			}
			if before.Type != EventPolicyDecided || before.OperationID == nil || before.TurnID == nil ||
				*before.OperationID != *event.OperationID || *before.TurnID != *event.TurnID ||
				json.Unmarshal(before.Payload, &policy) != nil || json.Unmarshal(event.Payload, &ask) != nil ||
				policy.Effect != "ask" || !validApprovalWaitDigestV1(ask.Fingerprint) || policy.Fingerprint != ask.Fingerprint ||
				projection.operationFingerprints[*event.OperationID] != ask.Fingerprint {
				return invalid("Ask identity differs from policy")
			}
			for id, record := range projection.operations {
				if id != *event.OperationID && (record.state != operationTerminal || (record.requiresToolResult && !record.toolResultAppended)) {
					return invalid("another operation remains unsettled")
				}
			}
			if !event.OccurredAt.Before(created.Add(active + credited)) {
				return expired("Ask occurred after active budget")
			}
			pending = &approvalWaitAskV1{sequence: event.Seq, hash: event.EventHash, at: event.OccurredAt, operation: *event.OperationID, turn: *event.TurnID, fingerprint: ask.Fingerprint}
		case EventScopedApprovalAttemptedV1:
			if pending == nil || event.Seq != pending.sequence+1 || !event.OccurredAt.Before(created.Add(active+credited)) {
				return invalid("scoped attempt outside active budget or original Ask")
			}
		case EventApprovalGrantedScopedV1:
			if pending == nil || event.Seq != pending.sequence+2 || !event.OccurredAt.Before(created.Add(active+credited)) {
				return invalid("scoped grant outside active budget or original attempt")
			}
			// Scoped grant is same-invocation automation; it never credits parked human time.
			pending = nil
		case EventApprovalGrantedBoundedV1, EventApprovalDenied:
			return invalid("approval is denied or belongs to a separate grant family")
		case EventApprovalGranted:
			if pending == nil || event.OperationID == nil || event.TurnID == nil ||
				*event.OperationID != pending.operation || *event.TurnID != pending.turn || event.Seq != pending.sequence+1 {
				return invalid("grant lacks a sole matching Ask")
			}
			var grant struct {
				Fingerprint string          `json:"fingerprint"`
				Credit      json.RawMessage `json:"approval_wait_credit_v1"`
			}
			if json.Unmarshal(event.Payload, &grant) != nil || grant.Fingerprint != pending.fingerprint {
				return invalid("grant fingerprint differs from Ask")
			}
			receipt, err := decodeApprovalWaitGrantV1(grant.Credit)
			if err != nil || receipt.AskSequence != pending.sequence || receipt.AskEventHash != pending.hash ||
				receipt.CutoffAt.Before(pending.at) || receipt.CutoffAt.After(event.OccurredAt) {
				return invalid("missing or mismatched durable cutoff")
			}
			remaining := waitCap - credited
			if receipt.CutoffAt.After(pending.at.Add(remaining)) {
				return expired("cumulative approval wait exceeded")
			}
			credited += receipt.CutoffAt.Sub(pending.at)
			if !event.OccurredAt.Before(created.Add(active + credited)) {
				return expired("active budget expired before grant")
			}
			pending = nil
		}
		if err := projection.Apply(event); err != nil {
			return invalid("illegal run transition")
		}
	}
	if _, held := projection.UnresolvedScopedApprovalV1(); held {
		return invalid("scoped authorization unresolved")
	}
	if projection.ConfigFingerprint != expectedConfigFingerprint || projection.State != RunRunning && projection.State != RunCreated {
		return invalid("frozen run configuration or lifecycle differs")
	}
	if !at.Before(hard) {
		return expired("absolute run deadline exceeded")
	}
	if pending == nil {
		if decision != nil || projection.PendingApproval != nil || projection.PendingOperation != nil || len(projection.StartedOperations()) != 0 || len(inFlight) != 0 || len(projection.Children) != 0 {
			return invalid("no exact pending approval or unresolved operation")
		}
		deadline := created.Add(active + credited)
		if !at.Before(deadline) {
			return expired("active budget exhausted")
		}
		return deadline, nil, nil
	}
	if decision == nil || projection.PendingApproval == nil || projection.CurrentTurn == nil ||
		projection.PendingApproval.OperationID != pending.operation || projection.PendingApproval.Fingerprint != pending.fingerprint ||
		*projection.CurrentTurn != pending.turn || decision.RunID != projection.ID ||
		decision.OperationID != pending.operation || decision.Fingerprint != pending.fingerprint {
		return invalid("exact current explicit approval required")
	}
	if at.After(pending.at.Add(waitCap - credited)) {
		return expired("cumulative approval wait exceeded")
	}
	credited += at.Sub(pending.at)
	deadline := created.Add(active + credited)
	if !at.Before(deadline) {
		return expired("active budget exhausted")
	}
	receipt := &ApprovalWaitGrantV1{AskSequence: pending.sequence, AskEventHash: pending.hash, CutoffAt: at.UTC()}
	return deadline, receipt, nil
}
