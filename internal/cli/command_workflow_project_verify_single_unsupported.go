//go:build !darwin && !linux

package cli

import (
	"context"
	"fmt"
)

// 未支持平台不读取 stdin，不回退普通工作流执行。
func (command Command) workflowProjectVerifySingle(_ context.Context, _ []string) int {
	fmt.Fprintln(command.Stderr, "workflow project-verify-single is unavailable on this platform")
	return ExitDenied
}
