// [INPUT]: 原生窗口的工作区、明确选择、单轮文本或本次回合编号。
// [OUTPUT]: 本地启动项、发送回执、轮询快照与停止结果。
// [POS]: HTTP 构建在读取工作区前拒绝请求。进程只由 App 持有。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package desktop

import (
	"context"
	"github.com/fxbin/yifold/internal/app"
)

func (s *Service) acpAvailable(ctx context.Context) bool {
	return nativeACPEnabled && s != nil && s.api != nil && ctx != nil && ctx.Err() == nil
}

func (s *Service) ListACPAgentsNative(ctx context.Context, workspace string) ([]app.ACPAgent, error) {
	if !s.acpAvailable(ctx) {
		return nil, errInvalid("仅原生桌面可用")
	}
	return s.api.service.ACPAgents(workspace)
}
func (s *Service) StartACPNative(ctx context.Context, q app.ACPRequest) (app.ACPView, error) {
	if !s.acpAvailable(ctx) {
		return app.ACPView{}, errInvalid("仅原生桌面可用")
	}
	return s.api.acp.Start(q)
}
func (s *Service) ReadACPNative(ctx context.Context, id string) (app.ACPView, error) {
	if !s.acpAvailable(ctx) {
		return app.ACPView{}, errInvalid("仅原生桌面可用")
	}
	return s.api.acp.Read(id)
}
func (s *Service) StopACPNative(ctx context.Context, id string) error {
	if !s.acpAvailable(ctx) {
		return errInvalid("仅原生桌面可用")
	}
	return s.api.acp.Stop(id)
}
