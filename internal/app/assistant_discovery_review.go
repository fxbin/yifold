// [INPUT]: 用户明确打开的一份探索报告编号，以及历史报告的本机记录。
// [OUTPUT]: 最小历史证据投影、当前资料有效性及可请求的选择状态。
// [POS]: 只读核对，不暴露运行配置/会话/内部选择摘要；不能替代原选择写入门。

package app

import (
	"context"
	"errors"
	"reflect"

	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/contract"
)

// DiscoveryReviewView 将历史事实和当前可重开性分开。没有内部运行或任务标识。
type DiscoveryReviewView struct {
	ID             string                   `json:"id"`
	Phase          string                   `json:"phase"`
	ChoiceRevision uint64                   `json:"choice_revision"`
	ChoiceReason   string                   `json:"choice_reason,omitempty"`
	ReportDigest   string                   `json:"report_digest,omitempty"`
	Input          assistant.DiscoveryInput `json:"input"`
	assistant.Proposals
	assistant.Challenges
	Eligibility string `json:"eligibility"`
	CanDismiss  bool   `json:"can_dismiss"`
	CanReopen   bool   `json:"can_reopen"`
}

// ReviewDiscoveryReport 不因原资料过期而删除历史。当无法复核现时资料时，
// 只显示历史并禁止重开；搁置仍可显式记录。选择动作必须另过 ChooseDiscovery 的锁内校验。
func (s Service) ReviewDiscoveryReport(ctx context.Context, state, id string) (DiscoveryReviewView, error) {
	if err := ctx.Err(); err != nil {
		return DiscoveryReviewView{}, err
	}
	r, err := s.DiscoveryHistory(ctx, state, id)
	if err != nil {
		return DiscoveryReviewView{}, err
	}
	out := DiscoveryReviewView{ID: r.ID, Phase: r.Phase, ChoiceRevision: r.ChoiceRevision, ChoiceReason: r.ChoiceReason,
		ReportDigest: r.Digest, Input: r.Input, Proposals: r.Proposals, Challenges: r.Challenges}
	switch r.Phase {
	case "awaiting_choice", "dismissed":
		if !contract.ValidEvidenceDigest(r.Digest) {
			return DiscoveryReviewView{}, ErrStateCorrupt
		}
		out.Eligibility = "stale"
		p, err := s.previewDiscoveryRequest(ctx, state, r.Input.Trial, r.Selection)
		if err == nil && discoveryReceiptMatches(r.DiscoveryReceipt, p) {
			out.Eligibility = "current"
		}
		out.CanDismiss = r.Phase == "awaiting_choice"
		out.CanReopen = r.Phase == "dismissed" && out.Eligibility == "current"
	case "adopting", "adopted":
		if !contract.ValidEvidenceDigest(r.Digest) {
			return DiscoveryReviewView{}, ErrStateCorrupt
		}
		out.Eligibility = "historical"
	default:
		// 没有完整的双角色报告，不呈现任何近似证据或可操作摘要。
		if r.Digest != "" {
			return DiscoveryReviewView{}, ErrStateCorrupt
		}
		out.Eligibility = "incomplete"
		out.Input.Evidence = []assistant.Observation{}
		out.Options = []assistant.Hypothesis{}
		out.Reviews = []assistant.Challenge{}
	}
	if err = s.verifyDiscoveryReviewSnapshot(ctx, state, id, r); err != nil {
		return DiscoveryReviewView{}, err
	}
	return out, nil
}

// 读取当前资料期间用户可能已搁置、重开或采用；不能投影旧的可操作选择。
func (s Service) verifyDiscoveryReviewSnapshot(ctx context.Context, state, id string, first DiscoveryReport) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	last, err := s.DiscoveryHistory(ctx, state, id)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(last, first) {
		return errors.New("读取期间报告发生变化，请重新核对")
	}
	return ctx.Err()
}
