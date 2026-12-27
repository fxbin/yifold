// [INPUT]: 用户指定的委托修订、跟进决定版本和五条探索资料。
// [OUTPUT]: 与精确资料、决定和本机状态根绑定的只读探索预览。
// [POS]: 不追加资料、不调用模型、不授予执行权限；其他探索入口保持原行为。

package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
)

// DiscoverySelection 精确选择五类资料和一次跟进决定；StateDir 在持久引用中须为空。
// 决定仅表示值得跟进，不代表允许向模型发送资料。
type DiscoverySelection struct {
	SignalReviewRequest
	DecisionVersion  uint64 `json:"decision_version"`
	CaseID           string `json:"case_id"`
	CounterexampleID string `json:"counterexample_id"`
}

func validateSelection(q DiscoverySelection) error {
	if q.StateDir != "" || !personal.ValidMandateID(q.ID) || q.Revision == 0 || q.DecisionVersion == 0 {
		return errors.New("请选择准确的委托修订与决定版本")
	}
	seen := make(map[string]bool, 5)
	for _, id := range []string{q.IntentID, q.ConstraintID, q.CaseID, q.SignalID, q.CounterexampleID} {
		if !decisionRecordID.MatchString(id) || seen[id] {
			return errors.New("须明确指定五条不同种类的资料")
		}
		seen[id] = true
	}
	return nil
}

// PreviewSelectedDiscovery 仅取本次指定资料。较新但未选中的资料不替代用户选择，
// 不进入输入或确认摘要；同一读取期间的并发修改则保守要求重新核对。
func (s Service) PreviewSelectedDiscovery(ctx context.Context, state, trial string, q DiscoverySelection) (DiscoveryPreview, error) {
	if q.StateDir != "" && q.StateDir != state {
		return DiscoveryPreview{}, errors.New("所选资料的状态根不一致")
	}
	q.StateDir = ""
	if err := validateSelection(q); err != nil {
		return DiscoveryPreview{}, err
	}
	reviewRequest := q.SignalReviewRequest
	reviewRequest.StateDir = state
	key, dir, memory, err := decisionScope(reviewRequest)
	if err != nil {
		return DiscoveryPreview{}, err
	}
	var result DiscoveryPreview
	name := q.ID + ".json"
	err = withAssistantState(state, name, false, func(root *os.Root) error {
		followup := DiscoveryFollowupRequest{SignalReviewRequest: q.SignalReviewRequest, DecisionVersion: q.DecisionVersion}
		snapshot, err := s.readDiscoveryFollowupSnapshot(ctx, root, state, followup, key, memory)
		if err != nil {
			return err
		}
		now, memory, review, decision, binding := snapshot.now, snapshot.memory, snapshot.review, snapshot.decision, snapshot.binding
		ids := []string{q.IntentID, q.ConstraintID, q.CaseID, q.SignalID, q.CounterexampleID}
		input := assistant.DiscoveryInput{Trial: trial, Evidence: []assistant.Observation{}}
		selected := make([]PersonalRecord, 0, len(ids))
		rows := personal.Visible(memory.Records, now, false)
		for i, kind := range assistant.DiscoveryKinds() {
			found := false
			for _, r := range rows {
				if r.ID != ids[i] || r.Kind != kind || now.Before(r.Created) || r.Expires == nil || !now.Before(*r.Expires) || hasMemoryControl(r.Entry) {
					continue
				}
				selected = append(selected, r)
				input.Evidence = append(input.Evidence, assistant.Observation{ID: r.ID, Kind: r.Kind, Text: r.Text, Source: r.Source, RecordedAt: r.Created})
				found = true
				break
			}
			if !found {
				return errReviewRecordUnavailable
			}
		}
		if review.Constraint == nil || !reflect.DeepEqual(selected[0], review.Intent) || !reflect.DeepEqual(selected[1], *review.Constraint) || !reflect.DeepEqual(selected[3], review.Signal) {
			return errors.New("所选资料与变化核对结果不一致")
		}
		digest, err := input.Digest()
		if err != nil {
			return err
		}
		raw, err := discoveryQuestion(input, nil)
		if err != nil || len(raw) > AssistantQuestionLimit/2 {
			return errors.New("请精简本次五类材料，给审查保留回复空间")
		}
		confirm, err := canonicaljson.Fingerprint("yifold-selected-discovery-confirm-v1", struct {
			Root, Role, DecisionKey, Binding, Input string
			Version                                 uint64
			DecisionUntil                           time.Time
			Records                                 []PersonalRecord
		}{dir, memory.Agent, key, binding, digest, decision.Version, decision.Until, selected})
		if err != nil {
			return err
		}

		// 与案例/反例候选读取共享同一快照复核；跨调用摘要仍只绑已选资料。
		end, err := snapshot.verify(ctx, root)
		if err != nil {
			return err
		}
		for _, r := range selected {
			if !end.Before(*r.Expires) {
				return errReviewRecordUnavailable
			}
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		result = DiscoveryPreview{ID: "study_" + strings.TrimPrefix(digest, "sha256:"), Input: input, Missing: input.Missing(), Digest: digest, ConfirmDigest: confirm}
		return nil
	})
	if err != nil {
		return DiscoveryPreview{}, err
	}
	return result, nil
}
