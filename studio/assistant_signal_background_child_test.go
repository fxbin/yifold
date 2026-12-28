package main

import (
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativeSignalBackgroundChildDispatchRejectsMalformedBeforeRoot(t *testing.T) {
	t.Setenv("HOME", "relative-invalid")
	marker := app.NativeSignalBackgroundChildFlag
	todoMarker := app.NativeTodoReminderBackgroundChildFlag
	valid := []string{marker, "mandate_1_" + strings.Repeat("a", 22), "1", "watch_" + strings.Repeat("b", 64), "sha256:" + strings.Repeat("c", 64), "sha256:" + strings.Repeat("d", 64)}
	for _, args := range [][]string{{marker}, {marker + "=true"}, {"unrelated", marker}, {marker, marker}, {marker, "malformed", "1", "watch_bad", "invalid", "invalid"}, {todoMarker, marker}, valid} {
		if status, handled := dispatchNativeSignalBackgroundChild(args); !handled || status != 2 {
			t.Fatal("dedicated signal child must terminate before normal startup")
		}
	}
	if status, handled := dispatchNativeSignalBackgroundChild([]string{"--unrelated"}); handled || status != 0 {
		t.Fatal("normal GUI/server launch intercepted")
	}
	if status, handled := dispatchNativeSignalBackgroundChild([]string{todoMarker}); handled || status != 0 {
		t.Fatal("independent todo marker intercepted")
	}
	if status, handled := dispatchNativeTodoReminderBackgroundChild([]string{marker, todoMarker}); !handled || status != 2 {
		t.Fatal("mixed reserved markers fell through todo dispatcher")
	}
}
