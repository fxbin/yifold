// [INPUT]: 用户已经核对的当前跟进决定和明确选定的资料。
// [OUTPUT]: 最小案例/反例候选，以及与发送确认隔离的五类资料离线预览。
// [POS]: 只读本机资料；没有写、网络、模型或发送授权。

package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/contract"
)

// DiscoveryFollowupRequest 明确选出当前信号核对范围与跟进决定版本。
type DiscoveryFollowupRequest struct {
	SignalReviewRequest
	DecisionVersion uint64 `json:"decision_version"`
}

// DiscoveryEvidenceChoices 只展示指定范围下可另行选择的案例与反例，无来源网址。
type DiscoveryEvidenceChoices struct {
	ID              string               `json:"id"`
	Revision        uint64               `json:"revision"`
	IntentID        string               `json:"intent_id"`
	ConstraintID    string               `json:"constraint_id"`
	SignalID        string               `json:"signal_id"`
	DecisionVersion uint64               `json:"decision_version"`
	Until           time.Time            `json:"until"`
	Cases           []SignalReviewChoice `json:"cases"`
	Counterexamples []SignalReviewChoice `json:"counterexamples"`
}

// DiscoveryOfflinePreview 只含明确选择的五类证据。InputDigest 是原材料身份；
// 若旧 CLI 的最近五类资料恰好完全相同，它也等于该旧材料的确认摘要，
// 但旧 CLI 仍要求明确 --allow memory 与配置；精确选材 CLI 使用原独立 ConfirmDigest。
// ReviewDigest 是本地独立核对摘要，不能用于发送；原生离线入口没有发送能力。
type DiscoveryOfflinePreview struct {
	ID              string                   `json:"id"`
	MandateID       string                   `json:"mandate_id"`
	Revision        uint64                   `json:"revision"`
	DecisionVersion uint64                   `json:"decision_version"`
	Input           assistant.DiscoveryInput `json:"input"`
	InputDigest     string                   `json:"input_digest"`
	ReviewDigest    string                   `json:"review_digest"`
}

func validateDiscoveryFollowup(q DiscoveryFollowupRequest) error {
	if q.StateDir != "" || !personal.ValidMandateID(q.ID) || q.Revision == 0 || q.DecisionVersion == 0 {
		return errors.New("请选择当前委托及跟进决定版本")
	}
	seen := map[string]bool{}
	for _, id := range []string{q.IntentID, q.ConstraintID, q.SignalID} {
		if !decisionRecordID.MatchString(id) || seen[id] {
			return errors.New("请明确选择意愿、约束和变化信号")
		}
		seen[id] = true
	}
	return nil
}

type discoveryFollowupSnapshot struct {
	now          time.Time
	mandate      personal.Mandate
	decision     signalDecisionEntry
	memory       personalFile
	review       SignalReview
	key, binding string
}

// 原精确五类预览和新候选读取复用同一原始绑定、选定资料和决定核验。
func (s Service) readDiscoveryFollowupSnapshot(ctx context.Context, root *os.Root, state string, q DiscoveryFollowupRequest, key string, memory personalFile) (discoveryFollowupSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return discoveryFollowupSnapshot{}, err
	}
	now := time.Now().UTC()
	m, err := loadCheckpoint[personal.Mandate](root, q.ID+".json")
	if err != nil {
		return discoveryFollowupSnapshot{}, err
	}
	if m.ID != q.ID || m.Validate() != nil {
		return discoveryFollowupSnapshot{}, ErrStateCorrupt
	}
	if m.AgentDigest != memory.Agent {
		return discoveryFollowupSnapshot{}, ErrConfigDrift
	}
	if m.Revision != q.Revision || m.Phase(now) != personal.SignalReview || !now.Before(m.Spec.Until) {
		return discoveryFollowupSnapshot{}, errors.New("委托修订或有效期已变化")
	}
	book, err := readSignalDecisions(root, q.ID, memory.Agent)
	if err != nil {
		return discoveryFollowupSnapshot{}, err
	}
	decision, exists := book.Entries[key]
	if !exists || decision.Version != q.DecisionVersion || decision.Choice != "follow_up" || !now.Before(decision.Until) {
		return discoveryFollowupSnapshot{}, errors.New("需要有效的 follow_up 决定及其准确版本")
	}
	if err = memory.read(root); err != nil {
		return discoveryFollowupSnapshot{}, err
	}
	req := q.SignalReviewRequest
	req.StateDir = state
	review, err := s.ReviewSignal(ctx, req)
	if err != nil {
		return discoveryFollowupSnapshot{}, err
	}
	binding, err := decisionBinding(review)
	if err != nil || decision.Binding != binding {
		return discoveryFollowupSnapshot{}, errors.Join(errors.New("决定所绑定的资料已变化"), err)
	}
	if review.Constraint == nil {
		return discoveryFollowupSnapshot{}, errors.New("请明确选择约束")
	}
	rows := personal.Visible(memory.Records, now, false)
	for _, expected := range []PersonalRecord{review.Original, review.Intent, *review.Constraint, review.Signal} {
		item, err := findSignalReviewRecord(rows, now, expected.ID, expected.Kind)
		if err != nil || !reflect.DeepEqual(item, expected) {
			return discoveryFollowupSnapshot{}, errors.Join(errors.New("所选资料与变化核对结果不一致"), err)
		}
	}
	return discoveryFollowupSnapshot{now: now, mandate: m, decision: decision, memory: memory, review: review, key: key, binding: binding}, nil
}

func (v discoveryFollowupSnapshot) checkTime(end time.Time) error {
	if end.Before(v.now) || !end.Before(v.decision.Until) || !end.Before(v.mandate.Spec.Until) {
		return errors.New("预览期间决定或委托资料已失效")
	}
	for _, r := range []PersonalRecord{v.review.Original, v.review.Intent, *v.review.Constraint, v.review.Signal} {
		if !end.Before(*r.Expires) {
			return errReviewRecordUnavailable
		}
	}
	return nil
}

// 二次读取全部资料快照和同一个决定，不把候选或此前看到的状态当长期授权。
func (v discoveryFollowupSnapshot) verify(ctx context.Context, root *os.Root) (time.Time, error) {
	latest, err := loadCheckpoint[personal.Mandate](root, v.mandate.ID+".json")
	if err != nil {
		return time.Time{}, err
	}
	if !reflect.DeepEqual(latest, v.mandate) {
		return time.Time{}, errors.New("预览期间委托发生变化")
	}
	current := personalFile{Version: personalFormat, Agent: v.memory.Agent, Category: contract.CapabilityMemory, Records: []personal.Record{}}
	if err = current.read(root); err != nil {
		return time.Time{}, err
	}
	if current.Digest != v.memory.Digest {
		return time.Time{}, errors.New("预览期间资料发生变化")
	}
	book, err := readSignalDecisions(root, v.mandate.ID, v.memory.Agent)
	if err != nil {
		return time.Time{}, err
	}
	if e, ok := book.Entries[v.key]; !ok || !reflect.DeepEqual(e, v.decision) {
		return time.Time{}, errors.New("预览期间决定发生变化")
	}
	end := time.Now().UTC()
	if err = v.checkTime(end); err != nil {
		return time.Time{}, err
	}
	if err = ctx.Err(); err != nil {
		return time.Time{}, err
	}
	return end, nil
}

func (s Service) SelectedDiscoveryChoices(ctx context.Context, state string, q DiscoveryFollowupRequest) (DiscoveryEvidenceChoices, error) {
	if q.StateDir != "" && q.StateDir != state {
		return DiscoveryEvidenceChoices{}, errors.New("所选资料的状态根不一致")
	}
	q.StateDir = ""
	if err := validateDiscoveryFollowup(q); err != nil {
		return DiscoveryEvidenceChoices{}, err
	}
	req := q.SignalReviewRequest
	req.StateDir = state
	key, _, memory, err := decisionScope(req)
	if err != nil {
		return DiscoveryEvidenceChoices{}, err
	}
	var result DiscoveryEvidenceChoices
	err = withAssistantState(state, q.ID+".json", false, func(root *os.Root) error {
		v, err := s.readDiscoveryFollowupSnapshot(ctx, root, state, q, key, memory)
		if err != nil {
			return err
		}
		out := DiscoveryEvidenceChoices{ID: q.ID, Revision: q.Revision, IntentID: q.IntentID, ConstraintID: q.ConstraintID, SignalID: q.SignalID, DecisionVersion: q.DecisionVersion, Until: v.decision.Until, Cases: []SignalReviewChoice{}, Counterexamples: []SignalReviewChoice{}}
		for _, r := range personal.Visible(v.memory.Records, v.now, false) {
			if !signalReviewRecordUsable(r, v.now) {
				continue
			}
			switch r.Kind {
			case "case":
				out.Cases = append(out.Cases, signalReviewChoice(r))
			case "counterexample":
				out.Counterexamples = append(out.Counterexamples, signalReviewChoice(r))
			}
		}
		end, err := v.verify(ctx, root)
		if err != nil {
			return err
		}
		trim := func(rows []SignalReviewChoice) []SignalReviewChoice {
			active := rows[:0]
			for _, r := range rows {
				if end.Before(r.Expires) {
					active = append(active, r)
				}
			}
			return active
		}
		out.Cases, out.Counterexamples = trim(out.Cases), trim(out.Counterexamples)
		finished := time.Now().UTC()
		if finished.Before(end) {
			return errors.New("读取候选期间系统时钟发生变化")
		}
		if err = v.checkTime(finished); err != nil {
			return err
		}
		end = finished
		out.Cases, out.Counterexamples = trim(out.Cases), trim(out.Counterexamples)
		if err = ctx.Err(); err != nil {
			return err
		}
		result = out
		return nil
	})
	if err != nil {
		return DiscoveryEvidenceChoices{}, err
	}
	return result, nil
}

// PreviewSelectedDiscoveryOffline 保留原 input 身份，但绝不暴露其发送确认摘要。
func (s Service) PreviewSelectedDiscoveryOffline(ctx context.Context, state, trial string, q DiscoverySelection) (DiscoveryOfflinePreview, error) {
	raw, err := s.PreviewSelectedDiscovery(ctx, state, trial, q)
	if err != nil {
		return DiscoveryOfflinePreview{}, err
	}
	digest, err := discoveryOfflineReviewDigest(raw, q)
	if err != nil {
		return DiscoveryOfflinePreview{}, err
	}
	if err = ctx.Err(); err != nil {
		return DiscoveryOfflinePreview{}, err
	}
	return DiscoveryOfflinePreview{ID: raw.ID, MandateID: q.ID, Revision: q.Revision, DecisionVersion: q.DecisionVersion, Input: raw.Input, InputDigest: raw.Digest, ReviewDigest: digest}, nil
}

func discoveryOfflineReviewDigest(raw DiscoveryPreview, q DiscoverySelection) (string, error) {
	q.StateDir = ""
	if !contract.ValidEvidenceDigest(raw.Digest) || !contract.ValidEvidenceDigest(raw.ConfirmDigest) {
		return "", ErrStateCorrupt
	}
	return canonicaljson.Fingerprint("yifold-native-discovery-offline-preview-v1", struct {
		InputDigest, OriginalConfirmation string
		Selection                         DiscoverySelection
	}{raw.Digest, raw.ConfirmDigest, q})
}
