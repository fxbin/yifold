//go:build e2e && !server && (darwin || linux)

// [INPUT]: 固定候选真实审阅、明确停用安装授权和原包摘要，独立HOME与本地工作区。
// [OUTPUT]: 原native停用安装、竞争no-replace、原号cold状态及实际包身份。
// [POS]: 不执行、不启用、不调用模型、不安装到真实用户目录。
package e2e_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
	desktop "github.com/fxbin/yifold/studio/backend"
)

func TestWorkspaceSkillCandidateNativeDisabledInstallE2E(t *testing.T) {
	ctx := t.Context()
	temp := func() string {
		t.Helper()
		p, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	home, workspace, outside := temp(), temp(), temp()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_MAX_TURNS": "", "AGENT_MAX_TOOL_CALLS": "", "AGENT_MAX_INPUT_TOKENS": "", "AGENT_MAX_OUTPUT_TOKENS": "", "AGENT_MAX_WALL_TIME": "", "AGENT_MAX_COST_USD": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "YIFOLD_E2E_UNUSED_CANDIDATE_INSTALL_KEY": ""} {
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
	read := func(path string) string { t.Helper(); raw, err := os.ReadFile(path); must(err); return string(raw) }
	info := func(path string) os.FileInfo { t.Helper(); v, err := os.Lstat(path); must(err); return v }
	absent := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("unexpected installation, state or execution", filepath.Base(path), err)
		}
	}
	configPath, err := config.UserConfigPath()
	must(err)
	if configPath != filepath.Join(home, ".yifold", "config.yaml") {
		t.Fatal("nonisolated default config")
	}
	const cfgBody = "version: 2\npreset: coding\nprovider:\n  base_url: http://127.0.0.1:1/v1\n  model: candidate-install-no-model\n  api_key_env: YIFOLD_E2E_UNUSED_CANDIDATE_INSTALL_KEY\nskills:\n  enabled: true\npolicy:\n  write: ask\n  exec: ask\n"
	write(configPath, cfgBody, 0600)
	if config.ResolveDefaultPath(workspace) != configPath {
		t.Fatal("actual default config mismatch")
	}
	const name = "fixture-native-install-candidate"
	const body = "---\nname: fixture-native-install-candidate\ndescription: Isolated disabled adoption fixture.\ndisable-model-invocation: true\nuser-invocable: true\n---\nNever execute bundled commands automatically.\n"
	const script = "#!/bin/sh\nprintf 'executed' > executed-marker\n"
	parent := filepath.Join(workspace, "candidate-skill")
	source := filepath.Join(parent, name)
	guide, scriptPath := filepath.Join(source, "guide.txt"), filepath.Join(source, "scripts", "run.sh")
	write(filepath.Join(source, "SKILL.md"), body, 0600)
	write(guide, "guide-a\n", 0600)
	write(scriptPath, script, 0700)
	write(filepath.Join(parent, "unrelated-poison", "SKILL.md"), "invalid other candidate\n", 0600)
	storeRoot := filepath.Join(workspace, ".agent", "skills")
	target := filepath.Join(storeRoot, name)
	marker := filepath.Join(target, ".yifold-disabled")
	lockPath := filepath.Join(storeRoot, ".yifold-skills.lock")
	state := app.DefaultStateDir()
	absent(filepath.Join(workspace, ".agent"))
	absent(state)
	var providerConstructs atomic.Int32
	newNative := func() *desktop.Service {
		t.Helper()
		api := desktop.NewAPI(app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
			providerConstructs.Add(1)
			return nil, errors.New("disabled install must not construct provider")
		}}, nil, nil)
		t.Cleanup(func() {
			if err := api.Shutdown(5 * time.Second); err != nil {
				t.Error(err)
			}
		})
		n := desktop.NewService(api)
		if !n.NativeWorkspaceSkillCandidateInstallAvailable(ctx) || !n.NativeWorkspaceSkillCandidateReviewAvailable(ctx) {
			t.Fatal("actual native candidate review/install unavailable")
		}
		return n
	}
	n := newNative()
	previewQ := desktop.NativeWorkspaceSkillCandidateReviewRequest{Workspace: workspace, Name: name}
	original, err := n.ReviewWorkspaceSkillCandidateNative(ctx, previewQ)
	must(err)
	old, err := (app.Service{}).ReviewSkillSourcePackage(ctx, source)
	must(err)
	resources := []map[string]any{
		{"path": "SKILL.md", "bytes": len(body), "sha256": goalMemoryRefSHA([]byte(body)), "executable": false},
		{"path": "guide.txt", "bytes": len("guide-a\n"), "sha256": goalMemoryRefSHA([]byte("guide-a\n")), "executable": false},
		{"path": "scripts/run.sh", "bytes": len(script), "sha256": goalMemoryRefSHA([]byte(script)), "executable": true},
	}
	canonical, err := json.Marshal(map[string]any{"name": name, "resources": resources})
	must(err)
	digest := goalMemoryRefSHA(append([]byte("yifold.skill.reviewed-package.v1\x00"), canonical...))
	if !original.ReviewOnly || original.WorkspaceHash != goalMemoryRefSHA([]byte(workspace)) || original.Name != name || original.PackageDigest != digest || old.PackageDigest != digest || old.PackageFiles != 3 || original.PackageFiles != 3 || original.PackageBytes != int64(len(body)+len(script)+len("guide-a\n")) || old.PackageBytes != original.PackageBytes {
		t.Fatal("independent old portable proof mismatch")
	}
	q := desktop.NativeWorkspaceSkillCandidateInstallRequest{Workspace: workspace, WorkspaceHash: original.WorkspaceHash, Name: name, PackageDigest: original.PackageDigest, PackageFiles: original.PackageFiles, PackageBytes: original.PackageBytes, AllowInstallDisabled: true}
	coldQ := desktop.NativeWorkspaceSkillCandidateInstallReadRequest{Workspace: workspace, WorkspaceHash: q.WorkspaceHash, Name: name, PackageDigest: q.PackageDigest}
	// Install accepts only exact reviewed package coordinates and explicit literal consent.
	raw, err := json.Marshal(q)
	must(err)
	var keys map[string]json.RawMessage
	must(json.Unmarshal(raw, &keys))
	if len(keys) != 7 {
		t.Fatal("unexpected install request ABI", string(raw))
	}
	for _, key := range []string{"workspace", "workspace_hash", "name", "package_digest", "package_files", "package_bytes", "allow_install_disabled"} {
		if _, ok := keys[key]; !ok {
			t.Fatal("missing install field", key)
		}
	}
	var parsed desktop.NativeWorkspaceSkillCandidateInstallRequest
	must(json.Unmarshal(raw, &parsed))
	if parsed != q {
		t.Fatal("exact install request roundtrip differs")
	}
	for _, extra := range []string{`,"source":"/outside"`, `,"scope":"user"`, `,"state_dir":"maybe"`, `,"allow_enable":true`, `,"name":"another"`} {
		bad := append(append([]byte{}, raw[:len(raw)-1]...), []byte(extra+"}")...)
		if json.Unmarshal(bad, &parsed) == nil {
			t.Fatal("extra, duplicate or permission-expanding install field accepted", extra)
		}
	}
	beforeSource := nativeSkillCandidateTree(t, parent)
	beforeHome := nativeSkillCandidateTree(t, home)
	cold := func(service *desktop.Service, request desktop.NativeWorkspaceSkillCandidateInstallReadRequest, present bool) {
		t.Helper()
		got, err := service.ReadWorkspaceSkillCandidateInstallNative(ctx, request)
		if err != nil || got.WorkspaceHash != request.WorkspaceHash || got.Name != request.Name || got.PackageDigest != request.PackageDigest {
			t.Fatal("cold original identity invalid", got, err)
		}
		if present {
			if got.Status != "present" || got.Enabled == nil || *got.Enabled || got.PackageFiles != q.PackageFiles || got.PackageBytes != q.PackageBytes {
				t.Fatal("actual cold disabled package absent or mismatched", got)
			}
		} else if got.Status != "unconfirmed" || got.Enabled != nil || got.PackageFiles != 0 || got.PackageBytes != 0 {
			t.Fatal("cold absence/drift not proven; should remain original unconfirmed", got)
		}
		absent(state)
		absent(filepath.Join(workspace, "executed-marker"))
	}
	cold(n, coldQ, false)
	absent(filepath.Join(workspace, ".agent"))
	deny := func(label string, bad desktop.NativeWorkspaceSkillCandidateInstallRequest) {
		t.Helper()
		oldSource, oldOutside, oldHome := nativeSkillCandidateTree(t, parent), nativeSkillCandidateTree(t, outside), nativeSkillCandidateTree(t, home)
		got, err := n.InstallWorkspaceSkillCandidateDisabledNative(ctx, bad)
		if err == nil && got.Status == "installed_disabled" {
			t.Fatalf("%s returned installation success for invalid proof", label)
		}
		absent(target)
		absent(state)
		if !reflect.DeepEqual(oldSource, nativeSkillCandidateTree(t, parent)) || !reflect.DeepEqual(oldOutside, nativeSkillCandidateTree(t, outside)) || !reflect.DeepEqual(oldHome, nativeSkillCandidateTree(t, home)) || providerConstructs.Load() != 0 {
			t.Fatal("invalid installation modified candidate/outside/home or invoked provider", label)
		}
		t.Logf("actual invalid installation denied: %s", label)
	}
	for _, test := range []struct {
		label  string
		mutate func(*desktop.NativeWorkspaceSkillCandidateInstallRequest)
	}{
		{"consent", func(v *desktop.NativeWorkspaceSkillCandidateInstallRequest) { v.AllowInstallDisabled = false }},
		{"workspace path", func(v *desktop.NativeWorkspaceSkillCandidateInstallRequest) { v.Workspace = outside }},
		{"workspace hash", func(v *desktop.NativeWorkspaceSkillCandidateInstallRequest) {
			v.WorkspaceHash = "sha256:" + strings.Repeat("a", 64)
		}},
		{"wrong name", func(v *desktop.NativeWorkspaceSkillCandidateInstallRequest) { v.Name = "unrelated-poison" }},
		{"wrong digest", func(v *desktop.NativeWorkspaceSkillCandidateInstallRequest) {
			v.PackageDigest = "sha256:" + strings.Repeat("b", 64)
		}},
		{"wrong files", func(v *desktop.NativeWorkspaceSkillCandidateInstallRequest) { v.PackageFiles++ }},
		{"wrong bytes", func(v *desktop.NativeWorkspaceSkillCandidateInstallRequest) { v.PackageBytes++ }},
	} {
		bad := q
		test.mutate(&bad)
		deny(test.label, bad)
	}
	absent(filepath.Join(workspace, ".agent"))
	write(guide, "guide-b\n", 0600)
	deny("same-length payload change", q)
	write(guide, "guide-a\n", 0600)
	must(os.Chmod(scriptPath, 0600))
	deny("exec bit only", q)
	must(os.Chmod(scriptPath, 0700))
	saved := filepath.Join(parent, name+"-saved")
	must(os.Rename(source, saved))
	must(os.Symlink(saved, source))
	deny("candidate leaf symlink", q)
	must(os.Remove(source))
	must(os.Rename(saved, source))
	alias := filepath.Join(parent, strings.ToUpper(name))
	must(os.Rename(source, saved))
	must(os.Rename(saved, alias))
	deny("candidate physical name alias", q)
	must(os.Rename(alias, saved))
	must(os.Rename(saved, source))
	write(configPath, strings.Replace(cfgBody, "policy:\n", "  extra_dirs:\n    - "+parent+"\npolicy:\n", 1), 0600)
	deny("configured discovery root overlaps fixed candidate", q)
	write(configPath, cfgBody, 0600)
	// Original root conflict must not overwrite lower package.
	lower := filepath.Join(home, ".yifold", "skills", name, "SKILL.md")
	write(lower, body+"other original lower\n", 0600)
	deny("lower root same name", q)
	if read(lower) != body+"other original lower\n" {
		t.Fatal("existing lower skill changed")
	}
	must(os.Remove(lower))
	must(os.Remove(filepath.Dir(lower)))
	must(os.Remove(filepath.Dir(filepath.Dir(lower))))
	// 独立真实目标锁处于持有中，确认不能绕开、重建或发布。
	must(os.MkdirAll(storeRoot, 0700))
	write(lockPath, "", 0600)
	lease, err := lock.AcquirePrivate(lockPath)
	must(err)
	lockInfo := info(lockPath)
	deny("held store lock", q)
	if !os.SameFile(lockInfo, info(lockPath)) || read(lockPath) != "" {
		t.Fatal("held lock changed")
	}
	must(lease.Release())
	must(os.Remove(lockPath))
	must(os.Remove(storeRoot))
	must(os.Remove(filepath.Dir(storeRoot)))
	// 不安全目标根 alias 不得被跟随。
	must(os.Mkdir(filepath.Join(outside, "alias-target"), 0700))
	must(os.Symlink(filepath.Join(outside, "alias-target"), filepath.Join(workspace, ".agent")))
	deny("target root symlink", q)
	must(os.Remove(filepath.Join(workspace, ".agent")))
	if lenEntries, err := os.ReadDir(filepath.Join(outside, "alias-target")); err != nil || len(lenEntries) != 0 {
		t.Fatal("target alias modified", err)
	}
	if got, err := n.ReviewWorkspaceSkillCandidateNative(ctx, previewQ); err != nil || got != original {
		t.Fatal("restored current exact candidate proof drift", err)
	}
	if !reflect.DeepEqual(beforeSource, nativeSkillCandidateTree(t, parent)) || !reflect.DeepEqual(beforeHome, nativeSkillCandidateTree(t, home)) {
		t.Fatal("restored candidate/config changed")
	}
	// 两个独立真实原生API同时持相同审阅确认；只允许一个实际原子禁用发布。
	otherNative := newNative()
	type result struct {
		ack desktop.NativeWorkspaceSkillCandidateInstallAck
		err error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	var group sync.WaitGroup
	for _, service := range []*desktop.Service{n, otherNative} {
		group.Add(1)
		go func(s *desktop.Service) {
			defer group.Done()
			<-start
			ack, err := s.InstallWorkspaceSkillCandidateDisabledNative(ctx, q)
			results <- result{ack, err}
		}(service)
	}
	close(start)
	group.Wait()
	close(results)
	successes := 0
	for result := range results {
		if result.err == nil && result.ack.Status == "installed_disabled" {
			if result.ack.WorkspaceHash != q.WorkspaceHash || result.ack.Name != q.Name || result.ack.PackageDigest != q.PackageDigest || result.ack.PackageFiles != q.PackageFiles || result.ack.PackageBytes != q.PackageBytes {
				t.Fatal("install success not exact original package", result.ack)
			}
			successes++
		} else if result.err == nil && result.ack.Status != "unconfirmed" {
			t.Fatal("non-winning concurrent confirmation ambiguous false result", result.ack)
		}
	}
	if successes != 1 {
		t.Fatal("actual no-replace competition must result in exactly one acknowledged publication", successes)
	}
	// 获得真实持久结果后按原号在独立新Service冷读；不宣称人为制造传输丢包。
	newCold := newNative()
	cold(newCold, coldQ, true)
	actual, err := (app.Service{}).ReadReviewedWorkspaceSkill(ctx, workspace, name)
	must(err)
	if actual.Enabled || actual.PackageDigest != q.PackageDigest || actual.PackageFiles != 3 || actual.PackageBytes != q.PackageBytes {
		t.Fatal("native cold and original App disabled package disagree")
	}
	installedBytes := map[string]string{"SKILL.md": body, "guide.txt": "guide-a\n", "scripts/run.sh": script, ".yifold-disabled": ""}
	for rel, want := range installedBytes {
		path := filepath.Join(target, rel)
		mode := os.FileMode(0600)
		if rel == "scripts/run.sh" {
			mode = 0700
		}
		if i := info(path); !i.Mode().IsRegular() || i.Mode().Perm() != mode || read(path) != want {
			t.Fatal("published disabled package payload/mode mismatch", rel)
		}
	}
	if read(marker) != "" {
		t.Fatal("installed marker not empty")
	}
	if entries, err := os.ReadDir(storeRoot); err != nil || len(entries) != 2 || entries[0].Name() != ".yifold-skills.lock" || entries[1].Name() != name {
		t.Fatal("unexpected stage or extra published package", err)
	}
	// Repeated confirmation by a new host cannot replace or modify same-name installed identity.
	beforeTarget := nativeSkillCandidateTree(t, storeRoot)
	targetIdentity, markerIdentity, lockIdentity := info(target), info(marker), info(lockPath)
	for _, service := range []*desktop.Service{n, otherNative, newCold} {
		got, err := service.InstallWorkspaceSkillCandidateDisabledNative(ctx, q)
		if err == nil && got.Status == "installed_disabled" {
			t.Fatal("repeat claimed a second successful installation")
		}
		if !os.SameFile(targetIdentity, info(target)) || !os.SameFile(markerIdentity, info(marker)) || !os.SameFile(lockIdentity, info(lockPath)) || !reflect.DeepEqual(beforeTarget, nativeSkillCandidateTree(t, storeRoot)) {
			t.Fatal("repeat replaced exact disabled package inode or content")
		}
		cold(service, coldQ, true)
	}
	wrongDigest := coldQ
	wrongDigest.PackageDigest = "sha256:" + strings.Repeat("c", 64)
	cold(newCold, wrongDigest, false)
	installedGuide := filepath.Join(target, "guide.txt")
	write(installedGuide, "guide-b\n", 0600)
	cold(newCold, coldQ, false)
	if read(installedGuide) != "guide-b\n" {
		t.Fatal("cold read repaired installed drift")
	}
	write(installedGuide, "guide-a\n", 0600)
	cold(newCold, coldQ, true)
	write(marker, "bad", 0600)
	cold(newCold, coldQ, false)
	if read(marker) != "bad" {
		t.Fatal("cold read repaired bad marker")
	}
	write(marker, "", 0600)
	cold(newCold, coldQ, true)
	if !reflect.DeepEqual(beforeSource, nativeSkillCandidateTree(t, parent)) || !reflect.DeepEqual(beforeHome, nativeSkillCandidateTree(t, home)) || !reflect.DeepEqual(beforeTarget, nativeSkillCandidateTree(t, storeRoot)) || providerConstructs.Load() != 0 {
		t.Fatal("original source/home/target changed or model constructed")
	}
	absent(state)
	absent(filepath.Join(workspace, "executed-marker"))
	absent(filepath.Join(target, "executed-marker"))
	t.Logf("actual native disabled install package=%s, concurrent exact 1 published/1 rejected-or-unconfirmed, repeat no-replace inode stable, original cold exact or unknown distinct; zero activation/model/program", digest)
}
