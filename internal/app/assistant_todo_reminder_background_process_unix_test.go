//go:build !server && (darwin || linux)

package app

import (
	"context"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestNativeTodoReminderBackgroundProcessEnvironmentStrict(t *testing.T) {
	mapping := map[string]string{"HOME": "/isolated/home", "XDG_STATE_HOME": "/isolated/state", "TZ": "Asia/Shanghai", "PATH": "/untrusted", "API_KEY": "synthetic-secret", "YIFOLD_STUDIO_AGENT_PROVIDER": "must-not-propagate", "XDG_CONFIG_HOME": "/not-used"}
	lookup := func(k string) (string, bool) { v, ok := mapping[k]; return v, ok }
	for _, goos := range []string{"darwin", "linux"} {
		spec, err := nativeTodoReminderBackgroundEnvironment(goos, lookup)
		want := "/isolated/state/yifold"
		if goos == "darwin" {
			want = "/isolated/home/Library/Application Support/YiFold"
		}
		if err != nil || spec.state != want || !slices.Equal(spec.env, []string{"HOME=/isolated/home", "XDG_STATE_HOME=/isolated/state", "TZ=Asia/Shanghai"}) {
			t.Fatalf("bad fixed environment: %v", err)
		}
	}
	delete(mapping, "XDG_STATE_HOME")
	spec, err := nativeTodoReminderBackgroundEnvironment("linux", lookup)
	if err != nil || spec.state != "/isolated/home/.local/state/yifold" || !slices.Equal(spec.env, []string{"HOME=/isolated/home", "TZ=Asia/Shanghai"}) {
		t.Fatal("Linux default state changed")
	}
	for _, bad := range []string{"", "relative", "/", "/tmp/../private", "/invalid\nroot", "/tmp//double", "/trailing/"} {
		mapping["HOME"] = bad
		if _, err = nativeTodoReminderBackgroundEnvironment(runtime.GOOS, lookup); err == nil {
			t.Fatal("malformed HOME accepted")
		}
	}
	mapping["HOME"] = "/isolated/home"
	mapping["XDG_STATE_HOME"] = "relative"
	if _, err = nativeTodoReminderBackgroundEnvironment(runtime.GOOS, lookup); err == nil {
		t.Fatal("relative XDG state accepted")
	}
	delete(mapping, "XDG_STATE_HOME")
	mapping["TZ"] = ":/untrusted/absolute-zone"
	spec, err = nativeTodoReminderBackgroundEnvironment(runtime.GOOS, lookup)
	if err != nil || !slices.Equal(spec.env, []string{"HOME=/isolated/home"}) {
		t.Fatal("unsafe timezone forwarded")
	}
}

func TestNativeTodoReminderBackgroundProcessCommandStrict(t *testing.T) {
	argv := nativeTodoReminderBackgroundChildArgv(NativeTodoReminderBackgroundChildArgs{MandateID: "mandate_1_" + strings.Repeat("a", 22), Revision: 1, WaitID: "wait_1_" + strings.Repeat("b", 22), ReviewDigest: "sha256:" + strings.Repeat("c", 64), LaunchDigest: "sha256:" + strings.Repeat("d", 64)})
	env := []string{"HOME=/isolated/home", "TZ=UTC"}
	exe := "/fixed/YiFold"
	cmd := nativeTodoReminderBackgroundProcessCommand(exe, argv, env)
	if cmd.Path != exe || !reflect.DeepEqual(cmd.Args, append([]string{exe}, argv...)) || !reflect.DeepEqual(cmd.Env, env) || cmd.Dir != "/" ||
		cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid || cmd.Stdin != nil || cmd.Stdout != nil || cmd.Stderr != nil || len(cmd.ExtraFiles) != 0 || cmd.Cancel != nil || cmd.Process != nil {
		t.Fatal("fixed executable, isolated environment or detach contract changed")
	}
	env[0] = "HOME=/changed"
	if cmd.Env[0] != "HOME=/isolated/home" {
		t.Fatal("command must own fixed environment")
	}
}

func TestNativeTodoReminderBackgroundProcessPreflightNoClaimOnWrongState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("TZ", "UTC")
	want, err := NativeTodoReminderBackgroundWaitState()
	if err != nil || want != DefaultStateDir() {
		t.Fatal("fixed current state mismatch")
	}
	for _, wrong := range []string{"relative", filepath.Join(home, "other"), want + string(filepath.Separator)} {
		out, err := (Service{}).StartNativeTodoReminderBackgroundWait(context.Background(), wrong, NativeTodoReminderBackgroundWaitStartRequest{})
		if err == nil || !reflect.DeepEqual(out, NativeTodoReminderBackgroundWaitReceipt{}) {
			t.Fatal("wrong state was not rejected")
		}
	}
	// 无论默认路径是否存在，错误scope必须不创建任何子目录或原授权文件。
	paths, err := filepath.Glob(filepath.Join(home, "*"))
	if err != nil || len(paths) != 0 {
		t.Fatal("preflight created state")
	}
}
