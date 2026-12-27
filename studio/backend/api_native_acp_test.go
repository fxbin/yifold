// [INPUT]: 同一组原生与 server 构建下的外部会话方法。
// [OUTPUT]: 验证服务模式、取消上下文及未知回合均不能启动或接管进程。
// [POS]: API 入口隔离测试，无模型或远端调用。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package desktop

import (
	"context"
	"github.com/fxbin/yifold/internal/app"
	"strings"
	"testing"
)

func TestACPRequiresNativeHost(t *testing.T) {
	service := NewService(NewAPI(app.Service{}, nil, nil))
	ctx, cancel := context.WithCancel(t.Context())
	if nativeACPEnabled {
		cancel()
	} else {
		defer cancel()
	}
	if _, err := service.ListACPAgentsNative(ctx, t.TempDir()); err == nil {
		t.Fatal("非原生或取消后仍能读取")
	}
	q := app.ACPRequest{Workspace: t.TempDir(), Agent: "codex", Digest: "sha256:" + strings.Repeat("a", 64), Probe: true}
	if _, err := service.StartACPNative(ctx, q); err == nil {
		t.Fatal("非原生或取消后仍能启动")
	}
	if _, err := service.ReadACPNative(t.Context(), "unknown"); err == nil {
		t.Fatal("读取未知回合")
	}
	if service.StopACPNative(t.Context(), "unknown") == nil {
		t.Fatal("停止未知回合")
	}
}
