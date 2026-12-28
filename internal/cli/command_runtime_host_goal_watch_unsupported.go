//go:build !darwin

package cli

import (
	"context"
	"fmt"
)

func (command Command) runtimeHostGoalWatch(context.Context, string, []string) int {
	fmt.Fprintln(command.Stderr, "resident Goal watch is supported on macOS only")
	return ExitDenied
}
func (command Command) runtimeHostGoalWatchChild(context.Context, []string) int { return ExitDenied }
