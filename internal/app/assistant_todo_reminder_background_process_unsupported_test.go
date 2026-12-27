//go:build server || (!darwin && !linux)

package app

import (
	"context"
	"reflect"
	"testing"
)

func TestNativeTodoReminderBackgroundProcessUnsupported(t *testing.T) {
	t.Setenv("HOME", "invalid")
	if state, err := NativeTodoReminderBackgroundWaitState(); err == nil || state != "" {
		t.Fatal("unsupported state resolved")
	}
	out, err := (Service{}).StartNativeTodoReminderBackgroundWait(context.Background(), "/not-used", NativeTodoReminderBackgroundWaitStartRequest{})
	if err == nil || !reflect.DeepEqual(out, NativeTodoReminderBackgroundWaitReceipt{}) {
		t.Fatal("unsupported process launch permitted")
	}
}
