//go:build server || (!darwin && !linux)

package main

import "github.com/fxbin/yifold/internal/app"

func dispatchNativeSignalBackgroundChild(args []string) (code int, handled bool) {
	if app.HasNativeSignalBackgroundChildMarker(args) {
		return 2, true
	}
	return 0, false
}
