//go:build e2e && !server && (darwin || linux)

// [INPUT]: 独立真实禁用安装、独立本机启用、当前精确启用状态与明确新的停用许可。
// [OUTPUT]: 原 native 空私有 marker 单次创建，其他原文件及锁身份不变。
// [POS]: 不执行、不删除、不取消已有 Run、不调用模型，不接触真实用户包。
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

func TestWorkspaceSkillCandidateNativeDisableE2E(t *testing.T) {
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
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_MAX_TURNS": "", "AGENT_MAX_TOOL_CALLS": "", "AGENT_MAX_INPUT_TOKENS": "", "AGENT_MAX_OUTPUT_TOKENS": "", "AGENT_MAX_WALL_TIME": "", "AGENT_MAX_COST_USD": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "YIFOLD_E2E_UNUSED_CANDIDATE_DISABLE_KEY": ""} {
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
			t.Fatal("unexpected new state, execution or marker", filepath.Base(path), err)
		}
	}
	cfgPath, err := config.UserConfigPath()
	must(err)
	if cfgPath != filepath.Join(home, ".yifold", "config.yaml") {
		t.Fatal("default config not isolated")
	}
	const cfgBody = "version: 2\npreset: coding\nprovider:\n  base_url: http://127.0.0.1:1/v1\n  model: candidate-disable-no-model\n  api_key_env: YIFOLD_E2E_UNUSED_CANDIDATE_DISABLE_KEY\nskills:\n  enabled: true\npolicy:\n  write: ask\n  exec: ask\n"
	write(cfgPath, cfgBody, 0600)
	if config.ResolveDefaultPath(workspace) != cfgPath {
		t.Fatal("native default config differs")
	}
	const name = "fixture-native-disable-candidate"
	const body = "---\nname: fixture-native-disable-candidate\ndescription: Independent disable fixture.\ndisable-model-invocation: true\nuser-invocable: true\n---\nNever execute bundled commands automatically.\n"
	const script = "#!/bin/sh\nprintf 'executed' > executed-marker\n"
	sourceParent := filepath.Join(workspace, "candidate-skill")
	source := filepath.Join(sourceParent, name)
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
			return nil, errors.New("disable must not construct provider")
		}}, nil, nil)
		t.Cleanup(func() {
			if err := api.Shutdown(5 * time.Second); err != nil {
				t.Error(err)
			}
		})
		n := desktop.NewService(api)
		if !n.NativeWorkspaceSkillCandidateReviewAvailable(ctx) || !n.NativeWorkspaceSkillCandidateInstallAvailable(ctx) || !n.NativeWorkspaceSkillCandidateEnableAvailable(ctx) || !n.NativeWorkspaceSkillCandidateDisableAvailable(ctx) {
			t.Fatal("actual native candidate lifecycle not available")
		}
		return n
	}
	n := newNative()
	review, err := n.ReviewWorkspaceSkillCandidateNative(ctx, desktop.NativeWorkspaceSkillCandidateReviewRequest{Workspace: workspace, Name: name})
	must(err)
	direct, err := (app.Service{}).ReviewSkillSourcePackage(ctx, source)
	must(err)
	if !review.ReviewOnly || review.WorkspaceHash != goalMemoryRefSHA([]byte(workspace)) || review.Name != name || review.PackageDigest != direct.PackageDigest || review.PackageFiles != direct.PackageFiles || review.PackageFiles != 3 || review.PackageBytes != direct.PackageBytes || review.PackageBytes != int64(len(body)+len("guide-a\n")+len(script)) {
		t.Fatal("original actual candidate review differs")
	}
	q := desktop.NativeWorkspaceSkillCandidateDisableRequest{Workspace: workspace, WorkspaceHash: review.WorkspaceHash, Name: name, PackageDigest: review.PackageDigest, PackageFiles: review.PackageFiles, PackageBytes: review.PackageBytes, AllowDisable: true}
	r := desktop.NativeWorkspaceSkillCandidateInstallReadRequest{Workspace: workspace, WorkspaceHash: review.WorkspaceHash, Name: name, PackageDigest: review.PackageDigest}
	install, err := n.InstallWorkspaceSkillCandidateDisabledNative(ctx, desktop.NativeWorkspaceSkillCandidateInstallRequest{Workspace: workspace, WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest, PackageFiles: q.PackageFiles, PackageBytes: q.PackageBytes, AllowInstallDisabled: true})
	if err != nil || install.Status != "installed_disabled" || install.PackageDigest != q.PackageDigest || install.Name != name || install.PackageFiles != q.PackageFiles || install.PackageBytes != q.PackageBytes {
		t.Fatal("real separate B64 disabled installation failed", install, err)
	}
	falseVal, trueVal := false, true
	cold := func(service *desktop.Service, query desktop.NativeWorkspaceSkillCandidateInstallReadRequest, want *bool) {
		t.Helper()
		got, err := service.ReadWorkspaceSkillCandidateInstallNative(ctx, query)
		if err != nil || got.WorkspaceHash != query.WorkspaceHash || got.Name != query.Name || got.PackageDigest != query.PackageDigest {
			t.Fatal("cold original identity differs", got, err)
		}
		if want == nil {
			if got.Status != "unconfirmed" || got.Enabled != nil || got.PackageFiles != 0 || got.PackageBytes != 0 {
				t.Fatal("cold unverifiable state guessed", got)
			}
		} else if got.Status != "present" || got.Enabled == nil || *got.Enabled != *want || got.PackageFiles != q.PackageFiles || got.PackageBytes != q.PackageBytes {
			t.Fatal("cold current enabled flag differs", got)
		}
		absent(state)
		absent(filepath.Join(workspace, "executed-marker"))
	}
	cold(n, r, &falseVal)
	// Already disabled must not claim a new operation or replace its marker.
	markerInitial := info(marker)
	if ack, err := n.DisableWorkspaceSkillCandidateNative(ctx, q); err == nil || ack != (desktop.NativeWorkspaceSkillCandidateDisableAck{}) {
		t.Fatal("already disabled false positive", ack, err)
	}
	if !os.SameFile(markerInitial, info(marker)) || read(marker) != "" {
		t.Fatal("already-disabled confirmation replaced marker")
	}
	enable, err := n.EnableWorkspaceSkillCandidateNative(ctx, desktop.NativeWorkspaceSkillCandidateEnableRequest{Workspace: workspace, WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest, PackageFiles: q.PackageFiles, PackageBytes: q.PackageBytes, AllowEnable: true})
	if err != nil || enable.Status != "enabled" || enable.PackageDigest != q.PackageDigest || enable.Name != name || enable.PackageFiles != q.PackageFiles || enable.PackageBytes != q.PackageBytes {
		t.Fatal("real independent B65 enable failed", enable, err)
	}
	cold(newNative(), r, &trueVal)
	absent(marker)
	raw, err := json.Marshal(q)
	must(err)
	var keys map[string]json.RawMessage
	must(json.Unmarshal(raw, &keys))
	if len(keys) != 7 {
		t.Fatal("native disable request must have exactly seven fields")
	}
	for _, key := range []string{"workspace", "workspace_hash", "name", "package_digest", "package_files", "package_bytes", "allow_disable"} {
		if _, ok := keys[key]; !ok {
			t.Fatal("missing native disable field", key)
		}
	}
	var parsed desktop.NativeWorkspaceSkillCandidateDisableRequest
	must(json.Unmarshal(raw, &parsed))
	if parsed != q {
		t.Fatal("exact disable request differs")
	}
	for _, extra := range []string{`,"source":"/outside"`, `,"scope":"user"`, `,"allow_disable":true`, `,"allow_enable":true`, `,"cancel_run":true`} {
		bad := append(append([]byte{}, raw[:len(raw)-1]...), []byte(extra+"}")...)
		if json.Unmarshal(bad, &parsed) == nil {
			t.Fatal("extra/duplicate/execute-or-cancel field accepted", extra)
		}
	}
	beforeSource, beforeHome, beforeStore := nativeSkillCandidateTree(t, sourceParent), nativeSkillCandidateTree(t, home), nativeSkillCandidateTree(t, storeRoot)
	deny := func(label string, bad desktop.NativeWorkspaceSkillCandidateDisableRequest) {
		t.Helper()
		oldWorkspace, oldHome, oldOutside := nativeSkillCandidateTree(t, workspace), nativeSkillCandidateTree(t, home), nativeSkillCandidateTree(t, outside)
		ack, err := n.DisableWorkspaceSkillCandidateNative(ctx, bad)
		if err == nil || ack != (desktop.NativeWorkspaceSkillCandidateDisableAck{}) {
			t.Fatalf("%s invalid disable reached acknowledgement %+v %v", label, ack, err)
		}
		if !reflect.DeepEqual(oldWorkspace, nativeSkillCandidateTree(t, workspace)) || !reflect.DeepEqual(oldHome, nativeSkillCandidateTree(t, home)) || !reflect.DeepEqual(oldOutside, nativeSkillCandidateTree(t, outside)) || providerConstructs.Load() != 0 {
			t.Fatalf("%s invalid disable changed physical package or state", label)
		}
		t.Logf("actual invalid disable denied: %s", label)
	}
	for _, test := range []struct {
		label  string
		mutate func(*desktop.NativeWorkspaceSkillCandidateDisableRequest)
	}{
		{"consent", func(v *desktop.NativeWorkspaceSkillCandidateDisableRequest) { v.AllowDisable = false }},
		{"workspace path", func(v *desktop.NativeWorkspaceSkillCandidateDisableRequest) { v.Workspace = outside }},
		{"workspace hash", func(v *desktop.NativeWorkspaceSkillCandidateDisableRequest) {
			v.WorkspaceHash = "sha256:" + strings.Repeat("a", 64)
		}},
		{"wrong name", func(v *desktop.NativeWorkspaceSkillCandidateDisableRequest) { v.Name = "not-installed" }},
		{"wrong digest", func(v *desktop.NativeWorkspaceSkillCandidateDisableRequest) {
			v.PackageDigest = "sha256:" + strings.Repeat("b", 64)
		}},
		{"wrong files", func(v *desktop.NativeWorkspaceSkillCandidateDisableRequest) { v.PackageFiles++ }},
		{"wrong bytes", func(v *desktop.NativeWorkspaceSkillCandidateDisableRequest) { v.PackageBytes++ }},
	} {
		bad := q
		test.mutate(&bad)
		deny(test.label, bad)
	}
	guide, scriptPath := filepath.Join(target, "guide.txt"), filepath.Join(target, "scripts", "run.sh")
	write(guide, "guide-b\n", 0600)
	deny("installed same-length drift", q)
	cold(n, r, nil)
	write(guide, "guide-a\n", 0600)
	must(os.Chmod(scriptPath, 0600))
	deny("installed execute-bit drift", q)
	cold(n, r, nil)
	must(os.Chmod(scriptPath, 0700))
	write(marker, "bad", 0600)
	deny("malformed competing marker", q)
	cold(n, r, nil)
	must(os.Remove(marker))
	must(os.Chmod(lockPath, 0644))
	deny("unsafe original lock", q)
	cold(n, r, nil)
	must(os.Chmod(lockPath, 0600))
	held, err := lock.AcquirePrivate(lockPath)
	must(err)
	deny("held original lock", q)
	cold(n, r, nil)
	must(held.Release())
	savedLock := filepath.Join(outside, "saved-lock")
	must(os.Rename(lockPath, savedLock))
	deny("missing original lock", q)
	cold(n, r, nil)
	absent(lockPath)
	must(os.Rename(savedLock, lockPath))
	workspaceAlias := filepath.Join(outside, "workspace-alias")
	must(os.Symlink(workspace, workspaceAlias))
	bad := q
	bad.Workspace = workspaceAlias
	deny("workspace symlink alias", bad)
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
	deny("physical package case alias", q)
	renameExact(alias, target, saved)
	aliasStore, tmpStore := filepath.Join(agentPath, "Skills"), filepath.Join(agentPath, "skills-save")
	renameExact(storeRoot, aliasStore, tmpStore)
	deny("physical skills directory case alias", q)
	renameExact(aliasStore, storeRoot, tmpStore)
	aliasAgent, tmpAgent := filepath.Join(workspace, ".Agent"), filepath.Join(workspace, "agent-save")
	renameExact(agentPath, aliasAgent, tmpAgent)
	deny("physical agent directory case alias", q)
	renameExact(aliasAgent, agentPath, tmpAgent)
	if !reflect.DeepEqual(beforeSource, nativeSkillCandidateTree(t, sourceParent)) || !reflect.DeepEqual(beforeHome, nativeSkillCandidateTree(t, home)) || !reflect.DeepEqual(beforeStore, nativeSkillCandidateTree(t, storeRoot)) {
		t.Fatal("restored exact active package differs")
	}
	cold(newNative(), r, &trueVal)
	absent(marker)
	// Exact withdrawal is intentionally independent of current coding/skill
	// configuration. First exercise an actual disabled-config withdrawal, then
	// separately re-enable via the existing explicit B65 operation.
	write(cfgPath, strings.Replace(cfgBody, "enabled: true", "enabled: false", 1), 0600)
	cold(n, r, &trueVal)
	disabledHome := nativeSkillCandidateTree(t, home)
	disabledConfigAck, err := n.DisableWorkspaceSkillCandidateNative(ctx, q)
	if err != nil || disabledConfigAck.Status != "disabled" || disabledConfigAck.WorkspaceHash != q.WorkspaceHash || disabledConfigAck.Name != q.Name || disabledConfigAck.PackageDigest != q.PackageDigest || disabledConfigAck.PackageFiles != q.PackageFiles || disabledConfigAck.PackageBytes != q.PackageBytes || disabledConfigAck.ErrorCode != "" {
		t.Fatal("exact local withdrawal with current skills-disabled config failed", disabledConfigAck, err)
	}
	cold(newNative(), r, &falseVal)
	disabledStore := nativeSkillCandidateTree(t, storeRoot)
	if len(disabledStore) != len(beforeStore)+1 || read(marker) != "" || info(marker).Mode().Perm() != 0600 {
		t.Fatal("skills-disabled config withdrawal did not create exactly original marker")
	}
	delete(disabledStore, filepath.Join(name, ".yifold-disabled"))
	if !reflect.DeepEqual(disabledStore, beforeStore) || !reflect.DeepEqual(disabledHome, nativeSkillCandidateTree(t, home)) {
		t.Fatal("withdrawal changed disabled configuration or original payload")
	}
	write(cfgPath, cfgBody, 0600)
	enable, err = n.EnableWorkspaceSkillCandidateNative(ctx, desktop.NativeWorkspaceSkillCandidateEnableRequest{Workspace: workspace, WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest, PackageFiles: q.PackageFiles, PackageBytes: q.PackageBytes, AllowEnable: true})
	if err != nil || enable.Status != "enabled" || enable.PackageDigest != q.PackageDigest || enable.Name != name || enable.PackageFiles != q.PackageFiles || enable.PackageBytes != q.PackageBytes {
		t.Fatal("separate explicit re-enable for independent missing-config case failed", enable, err)
	}
	cold(newNative(), r, &trueVal)
	absent(marker)
	t.Log("actual exact local withdrawal succeeds even with skills-disabled configuration; explicit B65 re-enable restores active fixture")
	// The currently installed package, not historical candidate content, is
	// what the user explicitly authorizes disabling.
	write(filepath.Join(source, "guide.txt"), "guide-b\n", 0600)
	identities := map[string]os.FileInfo{}
	for _, path := range []string{agentPath, storeRoot, target, filepath.Join(target, "SKILL.md"), guide, filepath.Join(target, "scripts"), scriptPath, lockPath} {
		identities[path] = info(path)
	}
	// A new lower-priority same-name package must not prevent withdrawing the
	// exact original local package. With no config present, no configured model
	// or provider is needed. Lower-root contents and identity remain untouched.
	lowerSkills := filepath.Join(home, ".yifold", "skills")
	lowerRoot := filepath.Join(lowerSkills, name)
	lowerFile := filepath.Join(lowerRoot, "SKILL.md")
	write(lowerFile, strings.Replace(body, "Independent disable fixture.", "Independent lower root fixture.", 1), 0600)
	lowerIdentity := info(lowerFile)
	lowerDirIdentity := info(lowerRoot)
	must(os.Remove(cfgPath))
	absent(cfgPath)
	missingConfigHome := nativeSkillCandidateTree(t, home)
	cold(newNative(), r, &trueVal)
	other := newNative()
	type result struct {
		ack desktop.NativeWorkspaceSkillCandidateDisableAck
		err error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	var group sync.WaitGroup
	for _, service := range []*desktop.Service{n, other} {
		group.Add(1)
		go func(s *desktop.Service) {
			defer group.Done()
			<-start
			ack, err := s.DisableWorkspaceSkillCandidateNative(ctx, q)
			results <- result{ack, err}
		}(service)
	}
	close(start)
	group.Wait()
	close(results)
	successes := 0
	for result := range results {
		if result.err == nil && result.ack.Status == "disabled" {
			if result.ack.WorkspaceHash != q.WorkspaceHash || result.ack.Name != q.Name || result.ack.PackageDigest != q.PackageDigest || result.ack.PackageFiles != q.PackageFiles || result.ack.PackageBytes != q.PackageBytes || result.ack.ErrorCode != "" {
				t.Fatal("actual disable ack differs from original", result.ack)
			}
			successes++
		} else if result.err == nil {
			if result.ack.Status != "unconfirmed" || result.ack.ErrorCode != "workspace_skill_candidate_disable_unconfirmed" || result.ack.WorkspaceHash != q.WorkspaceHash || result.ack.Name != q.Name || result.ack.PackageDigest != q.PackageDigest || result.ack.PackageFiles != q.PackageFiles || result.ack.PackageBytes != q.PackageBytes {
				t.Fatal("invalid losing concurrent acknowledgement", result.ack)
			}
		}
	}
	if successes != 1 {
		t.Fatal("actual concurrent disable must acknowledge exactly one marker creation", successes)
	}
	if read(marker) != "" || !info(marker).Mode().IsRegular() || info(marker).Mode().Perm() != 0600 {
		t.Fatal("exact empty private disabled marker missing")
	}
	markerIdentity := info(marker)
	if read(filepath.Join(source, "guide.txt")) != "guide-b\n" {
		t.Fatal("disable altered separate candidate source")
	}
	write(filepath.Join(source, "guide.txt"), "guide-a\n", 0600)
	assertOnlyMarker := func() {
		t.Helper()
		after := nativeSkillCandidateTree(t, storeRoot)
		if len(after) != len(beforeStore)+1 {
			t.Fatal("disable did not add exactly original marker")
		}
		delete(after, filepath.Join(name, ".yifold-disabled"))
		if !reflect.DeepEqual(after, beforeStore) {
			t.Fatal("disable modified more than original marker")
		}
		for path, identity := range identities {
			if !os.SameFile(identity, info(path)) {
				t.Fatal("disable replaced original payload/directory/lock inode", filepath.Base(path))
			}
		}
		if !os.SameFile(markerIdentity, info(marker)) || read(marker) != "" || info(marker).Mode().Perm() != 0600 {
			t.Fatal("original created marker replaced or changed")
		}
		absent(state)
		absent(filepath.Join(workspace, "executed-marker"))
		absent(filepath.Join(target, "executed-marker"))
	}
	assertOnlyMarker()
	fresh := newNative()
	cold(fresh, r, &falseVal)
	actual, err := (app.Service{}).ReadReviewedWorkspaceSkill(ctx, workspace, name)
	must(err)
	if actual.Enabled || actual.PackageDigest != q.PackageDigest || actual.PackageFiles != q.PackageFiles || actual.PackageBytes != q.PackageBytes {
		t.Fatal("B64 current native cold and App original state differ")
	}
	for _, service := range []*desktop.Service{n, other, fresh} {
		ack, err := service.DisableWorkspaceSkillCandidateNative(ctx, q)
		if err == nil && ack.Status == "disabled" {
			t.Fatal("repeat false-positive new disable")
		}
		cold(service, r, &falseVal)
		assertOnlyMarker()
	}
	wrong := r
	wrong.PackageDigest = "sha256:" + strings.Repeat("c", 64)
	cold(fresh, wrong, nil)
	if !reflect.DeepEqual(beforeSource, nativeSkillCandidateTree(t, sourceParent)) || !reflect.DeepEqual(missingConfigHome, nativeSkillCandidateTree(t, home)) || !os.SameFile(lowerIdentity, info(lowerFile)) || !os.SameFile(lowerDirIdentity, info(lowerRoot)) || providerConstructs.Load() != 0 {
		t.Fatal("native disable changed separate source, missing-config home, lower package or used model/cancel")
	}
	absent(cfgPath)
	absent(filepath.Join(lowerRoot, ".yifold-disabled"))
	t.Log("actual missing-config withdrawal succeeds with active lower same-name package untouched; only the exact local installed package is disabled")
	assertOnlyMarker()
	t.Logf("actual B64 disabled install -> B65 independent enable -> B69 separate disable %s; current exact cold before=true after=false, one real concurrent marker creation, original payload/root/lock unchanged; repeat rejects, zero model/Run/tool/cancel", q.PackageDigest)
}
