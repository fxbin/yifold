//go:build !server && (darwin || linux)

package app

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNativeSignalBackgroundProcessPreflightAndCommandStrict(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("TZ", "UTC")
	t.Setenv("SYNTHETIC_TEST_TOKEN", "test-only-never-forward")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	want, err := NativeSignalBackgroundWatchState()
	if err != nil || want != DefaultStateDir() {
		t.Fatal("fixed native state mismatch")
	}
	for _, wrong := range []string{"relative", filepath.Join(home, "other"), want + string(filepath.Separator)} {
		out, e := (Service{}).StartNativeSignalBackgroundWatch(context.Background(), wrong, NativeSignalBackgroundWatchStartRequest{})
		if e == nil || !reflect.DeepEqual(out, NativeSignalBackgroundWatchReceipt{}) {
			t.Fatal("wrong state must not claim")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if out, e := (Service{}).StartNativeSignalBackgroundWatch(ctx, want, NativeSignalBackgroundWatchStartRequest{}); e != context.Canceled || !reflect.DeepEqual(out, NativeSignalBackgroundWatchReceipt{}) {
		t.Fatal("cancelled start must not claim")
	}
	paths, err := filepath.Glob(filepath.Join(home, "*"))
	if err != nil || len(paths) != 0 {
		t.Fatal("signal preflight created state")
	}
	p, err := prepareNativeBackgroundProcess(context.Background(), want)
	if err != nil || p.environment.state != want || p.original == nil {
		t.Fatal("fixed executable preflight failed")
	}
	argv := nativeSignalBackgroundChildArgv(NativeSignalBackgroundChildArgs{MandateID: "mandate_1_" + strings.Repeat("a", 22), Revision: 1, WatchID: "watch_" + strings.Repeat("b", 64), ReviewDigest: "sha256:" + strings.Repeat("c", 64), LaunchDigest: "sha256:" + strings.Repeat("d", 64)})
	cmd := nativeTodoReminderBackgroundProcessCommand(p.executable, argv, p.environment.env)
	expectedEnv := []string{"HOME=" + home, "XDG_STATE_HOME=" + filepath.Join(home, "state"), "TZ=UTC"}
	if !reflect.DeepEqual(cmd.Env, expectedEnv) || !reflect.DeepEqual(cmd.Args, append([]string{p.executable}, argv...)) || cmd.Dir != "/" || cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid || cmd.Stdin != nil || cmd.Stdout != nil || cmd.Stderr != nil || len(cmd.ExtraFiles) != 0 || cmd.Cancel != nil || cmd.Process != nil {
		t.Fatal("signal child must not inherit proxy, credentials, shell, logs or process group")
	}
}
