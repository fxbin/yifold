//go:build e2e && !server && (darwin || linux)

// [INPUT]: 独立B64真实禁用发布、原包冷读和明确新启用许可。
// [OUTPUT]: 原native marker单次移除，原文件、目录与锁身份保持，精确冷状态。
// [POS]: 仅合成临时HOME/工作区，不执行技能、调用模型或启用真实用户包。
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

func TestWorkspaceSkillCandidateNativeEnableE2E(t *testing.T) {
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
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_MAX_TURNS": "", "AGENT_MAX_TOOL_CALLS": "", "AGENT_MAX_INPUT_TOKENS": "", "AGENT_MAX_OUTPUT_TOKENS": "", "AGENT_MAX_WALL_TIME": "", "AGENT_MAX_COST_USD": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "YIFOLD_E2E_UNUSED_CANDIDATE_ENABLE_KEY": ""} {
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
			t.Fatal("unexpected activation/write/execution", filepath.Base(path), err)
		}
	}
	configPath, err := config.UserConfigPath()
	must(err)
	if configPath != filepath.Join(home, ".yifold", "config.yaml") {
		t.Fatal("nonisolated default config")
	}
	const cfgBody = "version: 2\npreset: coding\nprovider:\n  base_url: http://127.0.0.1:1/v1\n  model: candidate-enable-no-model\n  api_key_env: YIFOLD_E2E_UNUSED_CANDIDATE_ENABLE_KEY\nskills:\n  enabled: true\npolicy:\n  write: ask\n  exec: ask\n"
	write(configPath, cfgBody, 0600)
	if config.ResolveDefaultPath(workspace) != configPath {
		t.Fatal("actual default config mismatch")
	}
	const name = "fixture-native-enable-candidate"
	const body = "---\nname: fixture-native-enable-candidate\ndescription: Isolated independent enable fixture.\ndisable-model-invocation: true\nuser-invocable: true\n---\nNever execute bundled commands automatically.\n"
	const script = "#!/bin/sh\nprintf 'executed' > executed-marker\n"
	parent := filepath.Join(workspace, "candidate-skill")
	source := filepath.Join(parent, name)
	write(filepath.Join(source, "SKILL.md"), body, 0600)
	write(filepath.Join(source, "guide.txt"), "guide-a\n", 0600)
	write(filepath.Join(source, "scripts", "run.sh"), script, 0700)
	agentPath := filepath.Join(workspace, ".agent")
	storeRoot := filepath.Join(agentPath, "skills")
	target := filepath.Join(storeRoot, name)
	marker := filepath.Join(target, ".yifold-disabled")
	lockPath := filepath.Join(storeRoot, ".yifold-skills.lock")
	state := app.DefaultStateDir()
	absent(agentPath)
	absent(state)
	var providerConstructs atomic.Int32
	newNative := func() *desktop.Service {
		t.Helper()
		api := desktop.NewAPI(app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
			providerConstructs.Add(1)
			return nil, errors.New("native enable must not construct provider")
		}}, nil, nil)
		t.Cleanup(func() {
			if err := api.Shutdown(5 * time.Second); err != nil {
				t.Error(err)
			}
		})
		n := desktop.NewService(api)
		if !n.NativeWorkspaceSkillCandidateEnableAvailable(ctx) || !n.NativeWorkspaceSkillCandidateInstallAvailable(ctx) || !n.NativeWorkspaceSkillCandidateReviewAvailable(ctx) {
			t.Fatal("actual native candidate management unavailable")
		}
		return n
	}
	n := newNative()
	previewQ := desktop.NativeWorkspaceSkillCandidateReviewRequest{Workspace: workspace, Name: name}
	original, err := n.ReviewWorkspaceSkillCandidateNative(ctx, previewQ)
	must(err)
	direct, err := (app.Service{}).ReviewSkillSourcePackage(ctx, source)
	must(err)
	resources := []map[string]any{
		{"path": "SKILL.md", "bytes": len(body), "sha256": goalMemoryRefSHA([]byte(body)), "executable": false},
		{"path": "guide.txt", "bytes": len("guide-a\n"), "sha256": goalMemoryRefSHA([]byte("guide-a\n")), "executable": false},
		{"path": "scripts/run.sh", "bytes": len(script), "sha256": goalMemoryRefSHA([]byte(script)), "executable": true},
	}
	canonical, err := json.Marshal(map[string]any{"name": name, "resources": resources})
	must(err)
	digest := goalMemoryRefSHA(append([]byte("yifold.skill.reviewed-package.v1\x00"), canonical...))
	if !original.ReviewOnly || original.WorkspaceHash != goalMemoryRefSHA([]byte(workspace)) || original.Name != name || original.PackageDigest != digest || direct.PackageDigest != digest || direct.PackageFiles != 3 || original.PackageFiles != 3 || original.PackageBytes != int64(len(body)+len(script)+len("guide-a\n")) || direct.PackageBytes != original.PackageBytes {
		t.Fatal("independent original candidate digest mismatch")
	}
	installQ := desktop.NativeWorkspaceSkillCandidateInstallRequest{Workspace: workspace, WorkspaceHash: original.WorkspaceHash, Name: name, PackageDigest: digest, PackageFiles: original.PackageFiles, PackageBytes: original.PackageBytes, AllowInstallDisabled: true}
	installed, err := n.InstallWorkspaceSkillCandidateDisabledNative(ctx, installQ)
	if err != nil || installed.Status != "installed_disabled" || installed.WorkspaceHash != original.WorkspaceHash || installed.Name != name || installed.PackageDigest != digest || installed.PackageFiles != 3 || installed.PackageBytes != original.PackageBytes || installed.ErrorCode != "" {
		t.Fatal("real B64 separate disabled publication failed", installed, err)
	}
	coldQ := desktop.NativeWorkspaceSkillCandidateInstallReadRequest{Workspace: workspace, WorkspaceHash: original.WorkspaceHash, Name: name, PackageDigest: digest}
	cold := func(service *desktop.Service, q desktop.NativeWorkspaceSkillCandidateInstallReadRequest, want *bool) {
		t.Helper()
		got, err := service.ReadWorkspaceSkillCandidateInstallNative(ctx, q)
		if err != nil || got.WorkspaceHash != q.WorkspaceHash || got.Name != q.Name || got.PackageDigest != q.PackageDigest {
			t.Fatal("native cold exact original identity invalid", got, err)
		}
		if want == nil {
			if got.Status != "unconfirmed" || got.Enabled != nil || got.PackageFiles != 0 || got.PackageBytes != 0 {
				t.Fatal("cold damaged/missing identity must not claim enable or absence", got)
			}
		} else if got.Status != "present" || got.Enabled == nil || *got.Enabled != *want || got.PackageFiles != 3 || got.PackageBytes != original.PackageBytes {
			t.Fatal("native cold actual original enabled flag mismatch", got)
		}
		absent(state)
		absent(filepath.Join(workspace, "executed-marker"))
	}
	falseVal, trueVal := false, true
	cold(newNative(), coldQ, &falseVal)
	if read(marker) != "" || !info(marker).Mode().IsRegular() || info(marker).Mode().Perm() != 0600 {
		t.Fatal("B64 original empty private disabled marker absent")
	}
	q := desktop.NativeWorkspaceSkillCandidateEnableRequest{Workspace: workspace, WorkspaceHash: original.WorkspaceHash, Name: name, PackageDigest: digest, PackageFiles: original.PackageFiles, PackageBytes: original.PackageBytes, AllowEnable: true}
	reqRaw, err := json.Marshal(q)
	must(err)
	var keys map[string]json.RawMessage
	must(json.Unmarshal(reqRaw, &keys))
	if len(keys) != 7 {
		t.Fatal("unexpected native enable request ABI", string(reqRaw))
	}
	for _, key := range []string{"workspace", "workspace_hash", "name", "package_digest", "package_files", "package_bytes", "allow_enable"} {
		if _, ok := keys[key]; !ok {
			t.Fatal("missing exact enable field", key)
		}
	}
	var decoded desktop.NativeWorkspaceSkillCandidateEnableRequest
	must(json.Unmarshal(reqRaw, &decoded))
	if decoded != q {
		t.Fatal("enable original exact request decode mismatch")
	}
	for _, extra := range []string{`,"source":"/outside"`, `,"scope":"user"`, `,"state_dir":"other"`, `,"allow_install_disabled":true`, `,"allow_enable":true`} {
		bad := append(append([]byte{}, reqRaw[:len(reqRaw)-1]...), []byte(extra+"}")...)
		if json.Unmarshal(bad, &decoded) == nil {
			t.Fatal("extra/duplicate/permission-expanding native field accepted", extra)
		}
	}
	beforeSource, beforeHome, beforeTarget := nativeSkillCandidateTree(t, parent), nativeSkillCandidateTree(t, home), nativeSkillCandidateTree(t, storeRoot)
	markerIdentity := info(marker)
	// Every invalid pre-enable action must leave the independently installed exact marker/payload in place.
	deny := func(label string, bad desktop.NativeWorkspaceSkillCandidateEnableRequest) {
		t.Helper()
		oldSource, oldHome, oldOutside, oldWorkspace := nativeSkillCandidateTree(t, parent), nativeSkillCandidateTree(t, home), nativeSkillCandidateTree(t, outside), nativeSkillCandidateTree(t, workspace)
		got, err := n.EnableWorkspaceSkillCandidateNative(ctx, bad)
		if err == nil || got != (desktop.NativeWorkspaceSkillCandidateEnableAck{}) {
			t.Fatalf("%s: invalid confirmation reached actual enabling: %+v %v", label, got, err)
		}
		if !reflect.DeepEqual(oldSource, nativeSkillCandidateTree(t, parent)) || !reflect.DeepEqual(oldHome, nativeSkillCandidateTree(t, home)) || !reflect.DeepEqual(oldOutside, nativeSkillCandidateTree(t, outside)) || !reflect.DeepEqual(oldWorkspace, nativeSkillCandidateTree(t, workspace)) || providerConstructs.Load() != 0 {
			t.Fatal("invalid enable modified original bytes or used model", label)
		}
		t.Logf("actual invalid enable denied: %s", label)
	}
	for _, test := range []struct {
		label  string
		mutate func(*desktop.NativeWorkspaceSkillCandidateEnableRequest)
	}{
		{"consent", func(v *desktop.NativeWorkspaceSkillCandidateEnableRequest) { v.AllowEnable = false }},
		{"workspace path", func(v *desktop.NativeWorkspaceSkillCandidateEnableRequest) { v.Workspace = outside }},
		{"workspace hash", func(v *desktop.NativeWorkspaceSkillCandidateEnableRequest) {
			v.WorkspaceHash = "sha256:" + strings.Repeat("a", 64)
		}},
		{"wrong name", func(v *desktop.NativeWorkspaceSkillCandidateEnableRequest) { v.Name = "not-installed" }},
		{"wrong digest", func(v *desktop.NativeWorkspaceSkillCandidateEnableRequest) {
			v.PackageDigest = "sha256:" + strings.Repeat("b", 64)
		}},
		{"wrong files", func(v *desktop.NativeWorkspaceSkillCandidateEnableRequest) { v.PackageFiles++ }},
		{"wrong bytes", func(v *desktop.NativeWorkspaceSkillCandidateEnableRequest) { v.PackageBytes++ }},
	} {
		bad := q
		test.mutate(&bad)
		deny(test.label, bad)
	}
	if !os.SameFile(markerIdentity, info(marker)) {
		t.Fatal("precondition failure replaced original marker")
	}
	installedGuide, installedScript := filepath.Join(target, "guide.txt"), filepath.Join(target, "scripts", "run.sh")
	write(installedGuide, "guide-b\n", 0600)
	deny("same-length installed payload", q)
	cold(n, coldQ, nil)
	write(installedGuide, "guide-a\n", 0600)
	must(os.Chmod(installedScript, 0600))
	deny("installed exec bit", q)
	cold(n, coldQ, nil)
	must(os.Chmod(installedScript, 0700))
	write(marker, "bad", 0600)
	deny("malformed original marker", q)
	cold(n, coldQ, nil)
	write(marker, "", 0600)
	must(os.Chmod(marker, 0700))
	deny("executable original marker", q)
	must(os.Chmod(marker, 0600))
	must(os.Chmod(lockPath, 0644))
	deny("unsafe lock mode", q)
	cold(n, coldQ, nil)
	must(os.Chmod(lockPath, 0600))
	held, err := lock.AcquirePrivate(lockPath)
	must(err)
	deny("held original lock", q)
	cold(n, coldQ, nil)
	must(held.Release())
	savedLock := filepath.Join(outside, "saved-lock")
	must(os.Rename(lockPath, savedLock))
	deny("missing original lock", q)
	cold(n, coldQ, nil)
	absent(lockPath)
	must(os.Rename(savedLock, lockPath))
	lower := filepath.Join(home, ".yifold", "skills", name, "SKILL.md")
	write(lower, body+"existing lower fixture\n", 0600)
	deny("lower root same name", q)
	must(os.Remove(lower))
	must(os.Remove(filepath.Dir(lower)))
	must(os.Remove(filepath.Dir(filepath.Dir(lower))))
	write(configPath, strings.Replace(cfgBody, "enabled: true", "enabled: false", 1), 0600)
	deny("current disabled configuration", q)
	write(configPath, cfgBody, 0600)
	workspaceAlias := filepath.Join(outside, "workspace-alias")
	must(os.Symlink(workspace, workspaceAlias))
	bad := q
	bad.Workspace = workspaceAlias
	deny("workspace alias", bad)
	must(os.Remove(workspaceAlias))
	saved := filepath.Join(storeRoot, name+"-saved")
	must(os.Rename(target, saved))
	must(os.Symlink(saved, target))
	deny("target package symlink", q)
	must(os.Remove(target))
	must(os.Rename(saved, target))
	renameExact := func(from, to, temporary string) { must(os.Rename(from, temporary)); must(os.Rename(temporary, to)) }
	alias := filepath.Join(storeRoot, strings.ToUpper(name))
	renameExact(target, alias, saved)
	deny("physical installed package case alias", q)
	renameExact(alias, target, saved)
	aliasStore := filepath.Join(agentPath, "Skills")
	tmpStore := filepath.Join(agentPath, "skills-save")
	renameExact(storeRoot, aliasStore, tmpStore)
	deny("physical skill directory case alias", q)
	renameExact(aliasStore, storeRoot, tmpStore)
	aliasAgent := filepath.Join(workspace, ".Agent")
	tmpAgent := filepath.Join(workspace, "agent-save")
	renameExact(agentPath, aliasAgent, tmpAgent)
	deny("physical agent directory case alias", q)
	renameExact(aliasAgent, agentPath, tmpAgent)
	if !reflect.DeepEqual(beforeSource, nativeSkillCandidateTree(t, parent)) || !reflect.DeepEqual(beforeHome, nativeSkillCandidateTree(t, home)) || !reflect.DeepEqual(beforeTarget, nativeSkillCandidateTree(t, storeRoot)) || !os.SameFile(markerIdentity, info(marker)) {
		t.Fatal("restored original disabled package or source differs")
	}
	cold(newNative(), coldQ, &falseVal)
	// Candidate source is independent of the currently installed package. A subsequent
	// source-only change cannot change the user's exact approved installed digest.
	// This does not assert historical installation provenance.
	write(filepath.Join(source, "guide.txt"), "guide-b\n", 0600)
	// Deliberate source variation should not be read for enable; restore after actual confirmation.
	identities := map[string]os.FileInfo{}
	for _, path := range []string{agentPath, storeRoot, target, filepath.Join(target, "SKILL.md"), installedGuide, filepath.Join(target, "scripts"), installedScript, lockPath} {
		identities[path] = info(path)
	}
	otherNative := newNative()
	type result struct {
		ack desktop.NativeWorkspaceSkillCandidateEnableAck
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
			ack, err := s.EnableWorkspaceSkillCandidateNative(ctx, q)
			results <- result{ack, err}
		}(service)
	}
	close(start)
	group.Wait()
	close(results)
	successes := 0
	for result := range results {
		if result.err == nil && result.ack.Status == "enabled" {
			if result.ack.WorkspaceHash != q.WorkspaceHash || result.ack.Name != q.Name || result.ack.PackageDigest != q.PackageDigest || result.ack.PackageFiles != q.PackageFiles || result.ack.PackageBytes != q.PackageBytes || result.ack.ErrorCode != "" {
				t.Fatal("enable success not exact original", result.ack)
			}
			successes++
		} else if result.err == nil && result.ack.Status != "unconfirmed" {
			t.Fatal("non-winning enable produced unexpected false success", result.ack)
		}
	}
	if successes != 1 {
		t.Fatal("actual concurrent original marker removal must yield one acknowledged enable", successes)
	}
	absent(marker)
	if read(filepath.Join(source, "guide.txt")) != "guide-b\n" {
		t.Fatal("enable altered separate candidate source")
	}
	write(filepath.Join(source, "guide.txt"), "guide-a\n", 0600)
	assertOnlyMarkerRemoved := func() {
		t.Helper()
		after := nativeSkillCandidateTree(t, storeRoot)
		expected := make(map[string]nativeSkillCandidateObservedFile, len(beforeTarget)-1)
		for rel, observation := range beforeTarget {
			if rel != filepath.Join(name, ".yifold-disabled") {
				expected[rel] = observation
			}
		}
		if !reflect.DeepEqual(after, expected) {
			t.Fatal("enable modified more than original disabled marker")
		}
		for path, identity := range identities {
			if !os.SameFile(identity, info(path)) {
				t.Fatal("enable replaced original inode", filepath.Base(path))
			}
		}
		absent(marker)
		absent(state)
		absent(filepath.Join(workspace, "executed-marker"))
		absent(filepath.Join(target, "executed-marker"))
	}
	assertOnlyMarkerRemoved()
	fresh := newNative()
	cold(fresh, coldQ, &trueVal)
	different, err := (app.Service{}).ReadReviewedWorkspaceSkill(ctx, workspace, name)
	must(err)
	if !different.Enabled || different.PackageDigest != digest || different.PackageFiles != 3 || different.PackageBytes != q.PackageBytes {
		t.Fatal("actual native cold enabled and original App state differ")
	}
	for _, s := range []*desktop.Service{n, otherNative, fresh} {
		got, err := s.EnableWorkspaceSkillCandidateNative(ctx, q)
		if err == nil && got.Status == "enabled" {
			t.Fatal("repeat claimed new enable operation")
		}
		cold(s, coldQ, &trueVal)
		assertOnlyMarkerRemoved()
	}
	// Cold state observes the current installed artifact, never attributes its enablement.
	wrong := coldQ
	wrong.PackageDigest = "sha256:" + strings.Repeat("c", 64)
	cold(fresh, wrong, nil)
	write(configPath, strings.Replace(cfgBody, "enabled: true", "enabled: false", 1), 0600)
	cold(fresh, coldQ, &trueVal)
	write(configPath, cfgBody, 0600)
	if !reflect.DeepEqual(beforeSource, nativeSkillCandidateTree(t, parent)) || !reflect.DeepEqual(beforeHome, nativeSkillCandidateTree(t, home)) || providerConstructs.Load() != 0 {
		t.Fatal("enable altered separate source/config or invoked model")
	}
	assertOnlyMarkerRemoved()
	t.Logf("actual B64 disabled install then separate native enable %s; concurrent one marker removal, other refused-or-unknown, exact original file/directory/lock inode unchanged, repeated no operation; cold disabled/active/unconfirmed only, no enable attribution, model or script", digest)
}
