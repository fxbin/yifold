//go:build e2e && !server && (darwin || linux)

// [INPUT]: 明确工作区内固定 candidate-skill/<name> 合成普通包。
// [OUTPUT]: 实际 native 只读完整包摘要，独立旧App字节与执行位摘要核对。
// [POS]: 无安装/启用/运行或模型调用，隔离HOME、仅合成目录。
package e2e_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
	desktop "github.com/fxbin/yifold/studio/backend"
)

type nativeSkillCandidateObservedFile struct {
	Mode     fs.FileMode
	Identity string
}

func nativeSkillCandidateTree(t *testing.T, root string) map[string]nativeSkillCandidateObservedFile {
	t.Helper()
	tree := map[string]nativeSkillCandidateObservedFile{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		row := nativeSkillCandidateObservedFile{Mode: info.Mode()}
		switch {
		case info.IsDir(), info.Mode()&os.ModeNamedPipe != 0:
		case info.Mode().IsRegular():
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			row.Identity = goalMemoryRefSHA(raw)
		case info.Mode()&os.ModeSymlink != 0:
			raw, err := os.Readlink(path)
			if err != nil {
				return err
			}
			row.Identity = raw
		default:
			return errors.New("unexpected isolated fixture special file")
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		tree[relative] = row
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestWorkspaceSkillCandidateNativeReviewE2E(t *testing.T) {
	physicalTemp := func() string {
		t.Helper()
		p, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	home, workspace, outside := physicalTemp(), physicalTemp(), physicalTemp()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_MAX_TURNS": "", "AGENT_MAX_TOOL_CALLS": "", "AGENT_MAX_INPUT_TOKENS": "", "AGENT_MAX_OUTPUT_TOKENS": "", "AGENT_MAX_WALL_TIME": "", "AGENT_MAX_COST_USD": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "YIFOLD_E2E_UNUSED_CANDIDATE_KEY": ""} {
		t.Setenv(k, v)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		must(os.MkdirAll(filepath.Dir(path), 0700))
		must(os.WriteFile(path, []byte(body), mode))
		must(os.Chmod(path, mode))
	}
	absent := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("read-only candidate review published/created unexpected root", filepath.Base(path), err)
		}
	}
	configPath, err := config.UserConfigPath()
	must(err)
	if configPath != filepath.Join(home, ".yifold", "config.yaml") {
		t.Fatal("fixture not isolated default HOME config")
	}
	const cfgBody = "version: 2\npreset: coding\nprovider:\n  base_url: http://127.0.0.1:1/v1\n  model: candidate-read-no-model\n  api_key_env: YIFOLD_E2E_UNUSED_CANDIDATE_KEY\nskills:\n  enabled: true\n"
	write(configPath, cfgBody, 0600)
	if config.ResolveDefaultPath(workspace) != configPath {
		t.Fatal("native default config drift")
	}
	const name = "fixture-native-candidate"
	bodyFor := func(n string) string {
		return "---\nname: " + n + "\ndescription: Isolated candidate read-only fixture.\ndisable-model-invocation: true\nuser-invocable: true\n---\nUse only the approved local procedure.\n"
	}
	body := bodyFor(name)
	const script = "#!/bin/sh\nprintf 'executed' > executed-marker\n"
	candidateParent := filepath.Join(workspace, "candidate-skill")
	source := filepath.Join(candidateParent, name)
	guide := filepath.Join(source, "guide.txt")
	scriptPath := filepath.Join(source, "scripts", "run.sh")
	write(filepath.Join(source, "SKILL.md"), body, 0600)
	write(guide, "guide-a\n", 0600)
	write(scriptPath, script, 0700)
	// 其它 sibling 故意不合法、另一个为物理链接，不能阻挡精确原候选。
	write(filepath.Join(candidateParent, "poison-other", "SKILL.md"), "not a skill package\n", 0600)
	must(os.Mkdir(filepath.Join(candidateParent, "unselected-pipe"), 0700))
	must(syscall.Mkfifo(filepath.Join(candidateParent, "unselected-pipe", "SKILL.md"), 0600))
	write(filepath.Join(outside, "SKILL.md"), bodyFor("unrelated-outside"), 0600)
	must(os.Symlink(outside, filepath.Join(candidateParent, "unrelated-linked")))
	targetRoot := filepath.Join(workspace, ".agent")
	state := app.DefaultStateDir()
	absent(targetRoot)
	absent(state)
	absent(filepath.Join(home, ".yifold", "skills"))
	cfg, err := config.Load(configPath, config.Overrides{})
	must(err)
	workspaceHash, err := app.WorkspaceHash(workspace, cfg)
	must(err)
	if workspaceHash != goalMemoryRefSHA([]byte(workspace)) {
		t.Fatal("independent canonical workspace hash differs")
	}
	var providerConstructs atomic.Int32
	api := desktop.NewAPI(app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		providerConstructs.Add(1)
		return nil, errors.New("candidate review attempted model")
	}}, nil, nil)
	t.Cleanup(func() {
		if err := api.Shutdown(5 * time.Second); err != nil {
			t.Error(err)
		}
	})
	native := desktop.NewService(api)
	if !native.NativeWorkspaceSkillCandidateReviewAvailable(t.Context()) {
		t.Fatal("native review capability unavailable")
	}
	q := desktop.NativeWorkspaceSkillCandidateReviewRequest{Workspace: workspace, Name: name}
	// 真请求ABI仅两个明确身份字段，禁任意源路径/state_dir/config等。
	reqRaw, err := json.Marshal(q)
	must(err)
	var reqFields map[string]json.RawMessage
	must(json.Unmarshal(reqRaw, &reqFields))
	if len(reqFields) != 2 || reqFields["workspace"] == nil || reqFields["name"] == nil {
		t.Fatal("exact native request shape differs")
	}
	var decoded desktop.NativeWorkspaceSkillCandidateReviewRequest
	must(json.Unmarshal(reqRaw, &decoded))
	if decoded != q {
		t.Fatal("native exact request decode changed selection")
	}
	for _, extra := range []string{`,"source":"/outside"`, `,"state_dir":"other"`, `,"scope":"user"`, `,"name":"fixture-native-candidate"`, `,"Name":"fixture-native-candidate"`} {
		bad := append(append([]byte{}, reqRaw[:len(reqRaw)-1]...), []byte(extra+"}")...)
		if json.Unmarshal(bad, &decoded) == nil {
			t.Fatal("extra or duplicate native request accepted", extra)
		}
	}
	wantDigest := func(guideValue string, executable bool) string {
		t.Helper()
		resources := []map[string]any{
			{"path": "SKILL.md", "bytes": len(body), "sha256": goalMemoryRefSHA([]byte(body)), "executable": false},
			{"path": "guide.txt", "bytes": len(guideValue), "sha256": goalMemoryRefSHA([]byte(guideValue)), "executable": false},
			{"path": "scripts/run.sh", "bytes": len(script), "sha256": goalMemoryRefSHA([]byte(script)), "executable": executable},
		}
		canonical, err := json.Marshal(map[string]any{"name": name, "resources": resources})
		must(err)
		return goalMemoryRefSHA(append([]byte("yifold.skill.reviewed-package.v1\x00"), canonical...))
	}
	// 旧B56 App权威包摘要和独立规范JSON/字节/exec-bit均须相同。
	review := func(guideValue string, executable bool) string {
		t.Helper()
		wBefore, hBefore, oBefore := nativeSkillCandidateTree(t, workspace), nativeSkillCandidateTree(t, home), nativeSkillCandidateTree(t, outside)
		actual, err := native.ReviewWorkspaceSkillCandidateNative(t.Context(), q)
		if err != nil {
			t.Fatal("actual fixed native review failed", err)
		}
		direct, err := (app.Service{}).ReviewSkillSourcePackage(t.Context(), source)
		must(err)
		if !actual.ReviewOnly || actual.WorkspaceHash != workspaceHash || actual.Name != name || actual.PackageDigest != wantDigest(guideValue, executable) || actual.PackageDigest != direct.PackageDigest || actual.PackageFiles != direct.PackageFiles || actual.PackageBytes != direct.PackageBytes || actual.PackageFiles != 3 || actual.PackageBytes != int64(len(body)+len(guideValue)+len(script)) || !contract.ValidEvidenceDigest(actual.PackageDigest) {
			t.Fatal("native result not bound to real B56 exact candidate materials", actual)
		}
		raw, err := json.Marshal(actual)
		must(err)
		var keys map[string]json.RawMessage
		must(json.Unmarshal(raw, &keys))
		wantKeys := []string{"workspace_hash", "name", "package_digest", "package_files", "package_bytes", "review_only"}
		if len(keys) != len(wantKeys) {
			t.Fatal("native response not exact minimal DTO", string(raw))
		}
		for _, key := range wantKeys {
			if _, ok := keys[key]; !ok {
				t.Fatal("missing exact receipt field", key)
			}
		}
		if bytes.Contains(raw, []byte("executed-marker")) || bytes.Contains(raw, []byte("guide-a")) || bytes.Contains(raw, []byte(workspace)) || bytes.Contains(raw, []byte("poison-other")) || bytes.Contains(raw, []byte("YIFOLD_E2E_UNUSED_CANDIDATE_KEY")) {
			t.Fatal("read-only DTO leaked package body/path/sibling/credential")
		}
		if !reflect.DeepEqual(wBefore, nativeSkillCandidateTree(t, workspace)) || !reflect.DeepEqual(hBefore, nativeSkillCandidateTree(t, home)) || !reflect.DeepEqual(oBefore, nativeSkillCandidateTree(t, outside)) {
			t.Fatal("native review changed physical fixture tree")
		}
		absent(targetRoot)
		absent(state)
		absent(filepath.Join(workspace, "executed-marker"))
		if providerConstructs.Load() != 0 {
			t.Fatal("native review constructed Provider")
		}
		return actual.PackageDigest
	}
	deny := func(label string, request desktop.NativeWorkspaceSkillCandidateReviewRequest) {
		t.Helper()
		wBefore, hBefore, oBefore := nativeSkillCandidateTree(t, workspace), nativeSkillCandidateTree(t, home), nativeSkillCandidateTree(t, outside)
		actual, err := native.ReviewWorkspaceSkillCandidateNative(t.Context(), request)
		if err == nil || actual.Name != "" || actual.PackageDigest != "" || actual.ReviewOnly {
			t.Fatalf("%s: invalid candidate got review %v", label, err)
		}
		if !reflect.DeepEqual(wBefore, nativeSkillCandidateTree(t, workspace)) || !reflect.DeepEqual(hBefore, nativeSkillCandidateTree(t, home)) || !reflect.DeepEqual(oBefore, nativeSkillCandidateTree(t, outside)) || providerConstructs.Load() != 0 {
			t.Fatalf("%s created or changed state", label)
		}
		t.Logf("strict native review negative %s", label)
	}
	initial := review("guide-a\n", true)
	if review("guide-a\n", true) != initial {
		t.Fatal("repeated read-only digest not stable")
	}
	write(guide, "guide-b\n", 0600)
	changed := review("guide-b\n", true)
	if changed == initial {
		t.Fatal("same-length body drift not included")
	}
	write(guide, "guide-a\n", 0600)
	must(os.Chmod(scriptPath, 0600))
	nonExec := review("guide-a\n", false)
	if nonExec == initial {
		t.Fatal("exec-bit-only drift not included")
	}
	must(os.Chmod(scriptPath, 0700))
	if review("guide-a\n", true) != initial {
		t.Fatal("restored exact bytes/modes changed digest")
	}
	for _, badName := range []string{"../" + name, "candidate-skill/" + name, "", strings.ToUpper(name), "sk-abcdefghijklmnop", "missing-candidate", "unrelated-linked", "poison-other"} {
		if badName == "sk-abcdefghijklmnop" {
			write(filepath.Join(candidateParent, badName, "SKILL.md"), bodyFor(badName), 0600)
		}
		bad := q
		bad.Name = badName
		deny("explicit invalid or unrelated name", bad)
	}
	bad := q
	bad.Workspace = "relative"
	deny("relative workspace", bad)
	bad = q
	bad.Workspace = outside
	deny("unrelated workspace with no fixed candidate", bad)
	workspaceAlias := filepath.Join(outside, "workspace-alias")
	must(os.Symlink(workspace, workspaceAlias))
	bad = q
	bad.Workspace = workspaceAlias
	deny("workspace symlink alias", bad)
	must(os.Remove(workspaceAlias))
	bad = q
	bad.Workspace = workspace + "/."
	deny("unclean workspace alias", bad)
	saved := filepath.Join(workspace, "candidate-save")
	must(os.Rename(source, saved))
	must(os.Symlink(saved, source))
	deny("candidate leaf is symlink", q)
	must(os.Remove(source))
	must(os.Rename(saved, source))
	savedParent := filepath.Join(workspace, "candidate-parent-save")
	must(os.Rename(candidateParent, savedParent))
	must(os.Symlink(savedParent, candidateParent))
	deny("candidate ancestor is symlink", q)
	must(os.Remove(candidateParent))
	must(os.Rename(savedParent, candidateParent))
	resource := filepath.Join(source, "guide.txt")
	must(os.Remove(resource))
	must(os.Symlink(filepath.Join(outside, "SKILL.md"), resource))
	deny("resource escapes via symlink", q)
	must(os.Remove(resource))
	write(resource, "guide-a\n", 0600)
	aliasName := filepath.Join(candidateParent, strings.ToUpper(name))
	must(os.Rename(source, saved))
	must(os.Rename(saved, aliasName))
	deny("physical package alias case", q)
	must(os.Rename(aliasName, saved))
	must(os.Rename(saved, source))
	aliasParent := filepath.Join(workspace, "Candidate-Skill")
	must(os.Rename(candidateParent, savedParent))
	must(os.Rename(savedParent, aliasParent))
	deny("physical ancestor alias case", q)
	must(os.Rename(aliasParent, savedParent))
	must(os.Rename(savedParent, candidateParent))
	// Configured discovery root lexical and physical overlap cannot authorize access.
	for _, root := range []string{workspace, candidateParent, source, filepath.Join(source, "scripts")} {
		write(configPath, cfgBody+"  extra_dirs:\n    - "+root+"\n", 0600)
		deny("configured discovery root overlap", q)
	}
	rootAlias := filepath.Join(outside, "discovery-root-alias")
	must(os.Symlink(candidateParent, rootAlias))
	write(configPath, cfgBody+"  extra_dirs:\n    - "+rootAlias+"\n", 0600)
	deny("physical discovery root alias", q)
	must(os.Remove(rootAlias))
	disjoint := filepath.Join(workspace, "disjoint-configured-skills")
	must(os.Mkdir(disjoint, 0700))
	write(configPath, cfgBody+"  extra_dirs:\n    - "+disjoint+"\n", 0600)
	if review("guide-a\n", true) != initial {
		t.Fatal("disjoint configured root changed selected candidate identity")
	}
	lower := filepath.Join(disjoint, name, "SKILL.md")
	write(lower, body, 0600)
	deny("configured disjoint root duplicate name", q)
	must(os.Remove(lower))
	must(os.Remove(filepath.Dir(lower)))
	must(os.Remove(disjoint))
	write(configPath, cfgBody, 0600)
	userLower := filepath.Join(home, ".yifold", "skills", name, "SKILL.md")
	write(userLower, body, 0600)
	deny("current user's exact lower root duplicate", q)
	must(os.Remove(userLower))
	must(os.Remove(filepath.Dir(userLower)))
	must(os.Remove(filepath.Dir(filepath.Dir(userLower))))
	write(configPath, strings.Replace(cfgBody, "enabled: true", "enabled: false", 1), 0600)
	deny("skills disabled config", q)
	write(configPath, strings.Replace(cfgBody, "preset: coding", "preset: assistant", 1), 0600)
	deny("noncoding config", q)
	write(configPath, cfgBody, 0600)
	if review("guide-a\n", true) != initial {
		t.Fatal("all restored exact candidate identity drift")
	}
	absent(targetRoot)
	absent(state)
	absent(filepath.Join(home, ".yifold", "skills"))
	t.Logf("actual native fixed candidate=%s package=%s files=3; parity with old B56 and independent digest oracle, same-size/exec drift separated, strict path/root negatives, poison siblings harmless; no target root/lock/state or provider calls", name, initial)
}
