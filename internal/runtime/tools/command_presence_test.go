package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestCommandPresenceStrictArguments(t *testing.T) {
	good := []string{"fixture-command", "git", "tool.v2+core"}
	b, _ := json.Marshal(map[string]any{"names": good})
	if names, ok := decodeCommandPresenceNames(b); !ok || !reflect.DeepEqual(names, good) {
		t.Fatal(names)
	}
	for _, raw := range []string{
		`{}`, `{"Names":["git"]}`, `{"names":[]}`, `{"names":null}`, `{"names":["git",null]}`, `{"names":["git","git"]}`, `{"names":["git"],"names":["other"]}`,
		`{"names":["git"],"env":{"PATH":"/fixture"}}`, `{"names":["git"],"argv":["--help"]}`, `{"names":["../git"]}`, `{"names":["/bin/git"]}`,
		`{"names":["git --help"]}`, `{"names":["git\\x"]}`, `{"names":["-git"]}`, `{"names":["sk-synthetic-only-abcdefghijklmnop"]}`,
		`{"names":["a","b","c","d","e","f","g","h","i"]}`, `{"names":["x"]}{}`, `{"names":["` + strings.Repeat("x", 65) + `"]}`,
	} {
		if _, ok := decodeCommandPresenceNames([]byte(raw)); ok {
			t.Fatalf("invalid accepted %q", raw)
		}
	}
	if _, ok := decodeCommandPresenceNames(make([]byte, 2049)); ok {
		t.Fatal("oversize input")
	}
}

func TestCommandPresenceBoundedPhysicalMetadata(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native physical metadata scope unavailable")
	}
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	trusted, private := filepath.Join(root, "trusted"), filepath.Join(root, "private-non-output")
	for _, p := range []string{filepath.Join(trusted, "bin"), filepath.Join(trusted, "cellar"), private} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, raw string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(raw), mode); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(trusted, "bin")
	marker := filepath.Join(root, "unexpected-process-marker")
	body := "#!/bin/sh\nprintf unexpected > " + marker + "\n"
	write(filepath.Join(bin, "present"), body, 0700)
	write(filepath.Join(bin, "not-exec"), body, 0600)
	write(filepath.Join(private, "private-candidate"), body, 0700)
	write(filepath.Join(trusted, "cellar", "target"), body, 0700)
	if err := os.Mkdir(filepath.Join(bin, "directory"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../cellar/target", filepath.Join(bin, "in-link")); err != nil {
		t.Skipf("real symlink fixture unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(private, "private-candidate"), filepath.Join(bin, "out-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../cellar/missing", filepath.Join(bin, "broken-link")); err != nil {
		t.Fatal(err)
	}
	// 测试注入目录集合仅在 package tools 内部的纯 helper 生效；生产固定目录不从调用参数取得。
	trustedDirs := map[string]commandPresenceDirectory{bin: {root: trusted, relative: "bin"}}
	names := []string{"present", "not-exec", "directory", "missing", "in-link", "private-candidate", "out-link", "broken-link"}
	all := observeCommandPresence(context.Background(), names, bin, trustedDirs)
	if all.Coverage != "partial" {
		t.Fatal(all)
	}
	want := []string{"candidate_found", "not_observed", "not_observed", "not_observed", "candidate_found", "not_observed", "unconfirmed", "unconfirmed"}
	for i, item := range all.Items {
		if item.Name != names[i] || item.Observation != want[i] {
			t.Fatal(item, want[i])
		}
	}
	withPrivate := observeCommandPresence(context.Background(), names, bin+string(os.PathListSeparator)+private, trustedDirs)
	if withPrivate.Coverage != "partial" || withPrivate.Items[0].Observation != "candidate_found" || withPrivate.Items[5].Observation != "unconfirmed" {
		t.Fatal(withPrivate)
	}
	for _, result := range []any{all, withPrivate} {
		raw, _ := json.Marshal(result)
		if strings.Contains(string(raw), root) || strings.Contains(string(raw), private) || strings.Contains(string(raw), body) {
			t.Fatal("raw path/body exposed")
		}
	}
	onlyKnown := observeCommandPresence(context.Background(), []string{"present", "missing"}, bin, trustedDirs)
	if onlyKnown.Coverage != "complete" || onlyKnown.Items[1].Observation != "not_observed" {
		t.Fatal(onlyKnown)
	}
	onlyPrivate := observeCommandPresence(context.Background(), []string{"private-candidate"}, private, trustedDirs)
	if onlyPrivate.Coverage != "unavailable" || onlyPrivate.Items[0].Observation != "unconfirmed" {
		t.Fatal(onlyPrivate)
	}
	// 相对、空、超界条目均不能制造可信存在/不存在结论。
	separator := string(os.PathListSeparator)
	for _, malformed := range []string{".", separator, strings.Repeat("x", 8193), strings.Repeat(bin+separator, 65)} {
		result := observeCommandPresence(context.Background(), []string{"present"}, malformed, trustedDirs)
		if result.Coverage != "unavailable" || result.Items[0].Observation != "unconfirmed" {
			t.Fatal("unsupported PATH was treated as known", result)
		}
	}
	// 伪造受信根的目录链接不允许读取真实私有候选。
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(private, alias); err != nil {
		t.Fatal(err)
	}
	result := observeCommandPresence(context.Background(), []string{"private-candidate"}, alias,
		map[string]commandPresenceDirectory{alias: {root: alias, relative: "."}})
	if result.Coverage != "unavailable" || result.Items[0].Observation != "unconfirmed" {
		t.Fatal("linked physical root accepted", result)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := NewCommandPresence(ExecCommand{Backend: ExecBackendHost}).Execute(ctx, json.RawMessage(`{"names":["present"]}`)); result.OK || result.Code != "cancelled" {
		t.Fatal("cancelled observation accepted", result)
	}
	if got, e := os.ReadFile(filepath.Join(bin, "present")); e != nil || string(got) != body {
		t.Fatal("observed executable modified", e)
	}
	if _, e := os.Stat(marker); !os.IsNotExist(e) {
		t.Fatal("observation started a command", e)
	}
}

func TestCommandPresenceDockerAndUnallowedPathNeverClaimHost(t *testing.T) {
	for _, tool := range []CommandPresence{
		NewCommandPresence(ExecCommand{Backend: ExecBackendDocker, EnvAllow: map[string]struct{}{"PATH": {}}}),
		NewCommandPresence(ExecCommand{Backend: ExecBackendHost}),
	} {
		result := tool.Execute(context.Background(), json.RawMessage(`{"names":["sh","git"]}`))
		if !result.OK || strings.Contains(string(result.Data), "candidate_found") || !strings.Contains(string(result.Data), "unavailable") {
			t.Fatal(result)
		}
	}
}
