package main

import (
	"testing"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativeTodoReminderBackgroundChildDispatchRejectsMalformedBeforeRoot(t *testing.T) {
	t.Setenv("HOME", "relative-invalid")
	marker := app.NativeTodoReminderBackgroundChildFlag
	for _, args := range [][]string{{marker}, {marker + "=true"}, {"unrelated", marker}, {marker, marker}, {marker, "malformed", "2", "wait_bad", "invalid", "invalid"}} {
		if status, handled := dispatchNativeTodoReminderBackgroundChild(args); !handled || status != 2 {
			t.Fatal("malformed dedicated child must terminate before normal startup")
		}
	}
	if status, handled := dispatchNativeTodoReminderBackgroundChild([]string{"--unrelated"}); handled || status != 0 {
		t.Fatal("normal GUI or server startup incorrectly intercepted")
	}
}
