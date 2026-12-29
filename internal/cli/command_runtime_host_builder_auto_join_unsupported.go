//go:build !darwin

package cli

import (
	"context"
	"fmt"
)

func (command Command) runtimeHostBuilderAutoJoin(context.Context, string, []string) int {
	fmt.Fprintln(command.Stderr, "background Builder AutoJoin is supported on macOS only")
	return ExitDenied
}

func (command Command) runtimeHostBuilderAutoJoinChild(context.Context, []string) int {
	return ExitDenied
}
