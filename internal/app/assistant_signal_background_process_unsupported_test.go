//go:build server || (!darwin && !linux)

package app

import (
	"context"
	"reflect"
	"testing"
)

func TestNativeSignalBackgroundProcessUnsupported(t *testing.T) {
	t.Setenv("HOME", "relative-invalid")
	if state, e := NativeSignalBackgroundWatchState(); e == nil || state != "" {
		t.Fatal("unsupported state resolved")
	}
	out, e := (Service{}).StartNativeSignalBackgroundWatch(context.Background(), "/not-used", NativeSignalBackgroundWatchStartRequest{})
	if e == nil || !reflect.DeepEqual(out, NativeSignalBackgroundWatchReceipt{}) {
		t.Fatal("unsupported launch permitted")
	}
}
