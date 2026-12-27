// Only the currently registered original study and exact plan may receive a
// user-requested cancellation. This is not a remote cancellation or billing receipt.
package desktop

import (
	"context"
	"sync"

	"github.com/fxbin/yifold/internal/contract"
)

type NativeSelectedDiscoveryStopRequest struct {
	StudyID          string `json:"study_id"`
	PlanReviewDigest string `json:"plan_review_digest"`
}
type DiscoveryNativeStopView struct {
	StudyID          string `json:"study_id"`
	PlanReviewDigest string `json:"plan_review_digest"`
	State            string `json:"state"`
}
type nativeDiscoveryRunControl struct {
	mu     sync.Mutex
	active map[string]*nativeDiscoveryRunTicket
}
type nativeDiscoveryRunTicket struct {
	study, plan string
	cancel      context.CancelFunc
	requested   bool
}

func (c *nativeDiscoveryRunControl) begin(ctx context.Context, study, plan string) (context.Context, *nativeDiscoveryRunTicket, error) {
	if ctx.Err() != nil || !nativeSelectedDiscoveryRunID.MatchString(study) || !contract.ValidEvidenceDigest(plan) {
		return nil, nil, errInvalid("原探索确认范围不可用")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active == nil {
		c.active = make(map[string]*nativeDiscoveryRunTicket)
	}
	if c.active[study] != nil {
		return nil, nil, errInvalid("原探索已在途；请核对原编号，不要重复发送")
	}
	runCtx, cancel := context.WithCancel(ctx)
	ticket := &nativeDiscoveryRunTicket{study: study, plan: plan, cancel: cancel}
	c.active[study] = ticket
	return runCtx, ticket, nil
}
func (c *nativeDiscoveryRunControl) end(ticket *nativeDiscoveryRunTicket) {
	if ticket == nil {
		return
	}
	c.mu.Lock()
	if c.active[ticket.study] == ticket {
		delete(c.active, ticket.study)
	}
	c.mu.Unlock()
	ticket.cancel()
}
func (c *nativeDiscoveryRunControl) stop(study, plan string) bool {
	c.mu.Lock()
	ticket := c.active[study]
	if ticket == nil || ticket.plan != plan {
		c.mu.Unlock()
		return false
	}
	first := !ticket.requested
	ticket.requested = true
	c.mu.Unlock()
	if first {
		ticket.cancel()
	}
	return true
}

// RequestSelectedDiscoveryRunStopNative requests cancellation of the exact
// active local call. No report is read, no external cancellation endpoint is
// invoked and no previously sent request is inferred unpaid.
func (service *Service) RequestSelectedDiscoveryRunStopNative(ctx context.Context, request NativeSelectedDiscoveryStopRequest) (DiscoveryNativeStopView, error) {
	if err := service.nativeSignalReviewAllowed(); err != nil {
		return DiscoveryNativeStopView{}, err
	}
	if err := ctx.Err(); err != nil {
		return DiscoveryNativeStopView{}, err
	}
	if !nativeSelectedDiscoveryRunID.MatchString(request.StudyID) || !contract.ValidEvidenceDigest(request.PlanReviewDigest) {
		return DiscoveryNativeStopView{}, errInvalid("原探索停止范围无效")
	}
	v := DiscoveryNativeStopView{StudyID: request.StudyID, PlanReviewDigest: request.PlanReviewDigest, State: "not_running"}
	if service.nativeDiscoveryRuns.stop(request.StudyID, request.PlanReviewDigest) {
		v.State = "stop_requested"
	}
	return v, nil
}
