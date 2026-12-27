// [INPUT]: 明确选择一个本机工作区。
// [OUTPUT]: 已核原立项的有界只读索引及覆盖缺口。
// [POS]: 仅原生桌面，不接受状态目录、模型、权限或执行参数。

package desktop

import (
	"context"
	"encoding/json"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

type NativeDiscoveryAdoptionHistoryRequest struct {
	Workspace string `json:"workspace"`
}

func (q *NativeDiscoveryAdoptionHistoryRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("已立项历史需要明确一个原工作区")
	if len(raw) > 8192 || nativeGoalMemoryStartExactJSON(raw, []string{"workspace"}) != nil {
		return invalid
	}
	type plain NativeDiscoveryAdoptionHistoryRequest
	var decoded plain
	if json.Unmarshal(raw, &decoded) != nil || !app.ValidDiscoveryAdoptionHistoryWorkspace(decoded.Workspace) {
		return invalid
	}
	*q = NativeDiscoveryAdoptionHistoryRequest(decoded)
	return nil
}

// NativeDiscoveryAdoptionHistoryAvailable 只声明原生本机服务可用，不读取状态。
func (service *Service) NativeDiscoveryAdoptionHistoryAvailable(ctx context.Context) bool {
	return ctx != nil && ctx.Err() == nil && service.nativeSignalReviewAllowed() == nil
}

// ListDiscoveryAdoptionHistoryNative 只读取默认本地状态中的原立项回执。
// 返回不是工作流运行、复盘或当前采用许可，不自动打开任一报告。
func (service *Service) ListDiscoveryAdoptionHistoryNative(ctx context.Context, q NativeDiscoveryAdoptionHistoryRequest) (app.DiscoveryAdoptionHistory, error) {
	var empty app.DiscoveryAdoptionHistory
	if !service.NativeDiscoveryAdoptionHistoryAvailable(ctx) || !app.ValidDiscoveryAdoptionHistoryWorkspace(q.Workspace) {
		return empty, errInvalid("仅原生桌面可核对明确原工作区的已立项历史")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	view, err := service.api.service.ListDiscoveryAdoptionHistory(ctx, "", q.Workspace)
	if err != nil || ctx.Err() != nil || view.Workspace != q.Workspace || !contract.ValidEvidenceDigest(view.WorkspaceHash) ||
		view.Entries == nil || view.Gaps == nil || len(view.Entries) > 12 ||
		view.Coverage != "complete" && view.Coverage != "partial" && view.Coverage != "unavailable" ||
		(view.Coverage == "complete") != (len(view.Gaps) == 0) || view.Coverage == "unavailable" && len(view.Entries) != 0 {
		return empty, errInvalid("无法核对原工作区的已立项历史，请勿据此判断没有旧试验")
	}
	return view, nil
}
