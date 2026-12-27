package skills

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/runtime/lock"
)

func reviewedSkillFixture(t *testing.T) string {
	t.Helper()
	source := writeTestSkill(t, t.TempDir(), "review-fixture", "", "same-size-v1")
	if err := os.Mkdir(filepath.Join(source, "references"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "references", "resource.txt"), []byte("alpha\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return source
}

func reviewedCheckName(string) error { return nil }

func reviewedStoreRoot(t *testing.T) string {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(workspace, ".agent", "skills")
}

func reviewedTestStore(t *testing.T, root string, factory PackageViewFactory) SkillStore {
	t.Helper()
	store, err := NewSkillStore(root, factory, testStoreLock)
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Dir(filepath.Dir(root))
	info, err := os.Lstat(workspace)
	if err != nil {
		t.Fatal(err)
	}
	store, err = store.WithReviewedWorkspaceRoot(workspace, info, func(path string, expected os.FileInfo) (StoreLock, error) {
		return lock.AcquireExistingPinned(path, expected)
	})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func reviewedMustReview(t *testing.T, source string) ReviewedSkillPackage {
	t.Helper()
	report, err := ReviewSkillSource(source, testPackageView)
	if err != nil || report.Name != "review-fixture" || report.PackageFiles != 2 || report.PackageBytes <= 0 {
		t.Fatal("原技能源审阅失败", report, err)
	}
	return report
}

func reviewedAssertAbsent(t *testing.T, root, name string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("未核实内容被发布", err)
	}
	if entries, err := os.ReadDir(root); err == nil {
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".skill-reviewed-") {
				t.Fatal("失败未清理本次私有暂存")
			}
		}
	}
}

func TestReviewedSkillPackageDigestAndDisabledPublication(t *testing.T) {
	if !reviewedSkillPublicationSupported() {
		t.Skip("此平台尚无已验证的独占发布；另测只读与写入拒绝")
	}
	source := reviewedSkillFixture(t)
	original := reviewedMustReview(t, source)
	// 原B55真RED：同长度的正文和资源替换后旧检查仍是相同的计数。
	body := filepath.Join(source, "SKILL.md")
	raw, err := os.ReadFile(body)
	if err != nil {
		t.Fatal(err)
	}
	resource := filepath.Join(source, "references", "resource.txt")
	oldInspection, err := InspectSkillSource(source, testPackageView)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(body, []byte(strings.ReplaceAll(string(raw), "v1", "v2")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resource, []byte("omega\n"), 0600); err != nil {
		t.Fatal(err)
	}
	newInspection, err := InspectSkillSource(source, testPackageView)
	if err != nil || oldInspection != newInspection {
		t.Fatal("原检查计数不应被这次新合同更改", oldInspection, newInspection, err)
	}
	changed := reviewedMustReview(t, source)
	if changed.PackageDigest == original.PackageDigest || changed.PackageBytes != original.PackageBytes {
		t.Fatal("相同长度的不同内容未进入新摘要")
	}
	root := reviewedStoreRoot(t)
	store := reviewedTestStore(t, root, testPackageView)
	if _, err := store.InstallReviewedDisabled(source, original.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("旧审阅摘要安装了变化后的包")
	}
	reviewedAssertAbsent(t, root, original.Name)
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("摘要不符时不应创建仓库", err)
	}

	// 来源位置、时间、非有效载荷的空禁用标记均不是内容版本。
	copySource := reviewedSkillFixture(t)
	if err := os.WriteFile(filepath.Join(copySource, "SKILL.md"), []byte(strings.ReplaceAll(string(raw), "v1", "v2")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copySource, "references", "resource.txt"), []byte("omega\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copySource, skillDisabledFile), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got := reviewedMustReview(t, copySource); got != changed {
		t.Fatal("同一实际包不能因位置或空禁用元数据变成另一版本", got, changed)
	}
	calls := 0
	report, err := store.InstallReviewedDisabled(copySource, changed.PackageDigest, func(name string) error {
		calls++
		if name != changed.Name {
			t.Fatal("包名漂移", name)
		}
		if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("碰撞复核期间已可发现候选", err)
		}
		if calls == 2 {
			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			stages := 0
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".skill-reviewed-") {
					stages++
					marker, err := os.Lstat(filepath.Join(root, e.Name(), skillDisabledFile))
					if err != nil || !marker.Mode().IsRegular() || marker.Size() != 0 {
						t.Fatal("发布前没有真实禁用标记", err)
					}
				}
			}
			if stages != 1 {
				t.Fatal("必须只有本次私有暂存", stages)
			}
		}
		return nil
	})
	if err != nil || report != changed || calls != 2 {
		t.Fatal("禁用发布未确认", report, err, calls)
	}
	path := filepath.Join(root, changed.Name)
	if actual := reviewedMustReview(t, path); actual != changed {
		t.Fatal("冷读实际目标包不等于审阅")
	}
	catalog, err := discoverTestSkills([]SkillRoot{{Path: root, Scope: "workspace"}})
	if err != nil || len(catalog.Entries()) != 1 || !catalog.Entries()[0].Disabled {
		t.Fatal("原生发现未观察到禁用", err)
	}
	if _, err := catalog.Load(changed.Name); err == nil {
		t.Fatal("禁用包仍可装配")
	}
	if _, err := store.InstallReviewedDisabled(copySource, changed.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("同名重领或覆盖")
	}
	cold := reviewedMustReview(t, path)
	if cold != changed {
		t.Fatal("拒绝重复改变原版本", cold)
	}
	if _, err := os.Lstat(filepath.Join(copySource, skillDisabledFile)); err != nil {
		t.Fatal("不应修改来源禁用元数据")
	}
	// 原明确旧安装行为仍为 enabled；新入口不能偷偷修改旧工作流。
	legacyRoot := reviewedStoreRoot(t)
	legacy := reviewedTestStore(t, legacyRoot, testPackageView)
	if _, err := legacy.Install(copySource); err != nil {
		t.Fatal(err)
	}
	legacyCatalog, err := discoverTestSkills([]SkillRoot{{Path: legacyRoot, Scope: "workspace"}})
	if err != nil || len(legacyCatalog.Entries()) != 1 || legacyCatalog.Entries()[0].Disabled {
		t.Fatal("旧安装行为被改变", err)
	}
}

func TestReviewedSkillRejectsSourceAndStageDrift(t *testing.T) {
	if !reviewedSkillPublicationSupported() {
		t.Skip("此平台尚无已验证的独占发布；另测只读与写入拒绝")
	}
	source := reviewedSkillFixture(t)
	expected := reviewedMustReview(t, source)
	resource := filepath.Join(source, "references", "resource.txt")
	if runtime.GOOS != "windows" {
		if err := os.Chmod(resource, 0700); err != nil {
			t.Fatal(err)
		}
		modeChanged := reviewedMustReview(t, source)
		if modeChanged.PackageDigest == expected.PackageDigest {
			t.Fatal("只改变可执行位没有改变审阅")
		}
		modeStore := reviewedTestStore(t, reviewedStoreRoot(t), testPackageView)
		if _, err := modeStore.InstallReviewedDisabled(source, expected.PackageDigest, reviewedCheckName); err == nil {
			t.Fatal("旧模式摘要接受可执行位变更")
		}
		if _, err := modeStore.InstallReviewedDisabled(source, modeChanged.PackageDigest, reviewedCheckName); err != nil {
			t.Fatal("明确模式摘要不得丢弃可执行位", err)
		}
		mode, err := os.Stat(filepath.Join(modeStore.Root, expected.Name, "references", "resource.txt"))
		if err != nil || mode.Mode().Perm() != 0700 {
			t.Fatal("目标可执行位未与审阅一致", err)
		}
		if err := os.Chmod(resource, 0600); err != nil {
			t.Fatal(err)
		}
	}
	root := reviewedStoreRoot(t)
	store := reviewedTestStore(t, root, testPackageView)
	count := 0
	if _, err := store.InstallReviewedDisabled(source, expected.PackageDigest, func(string) error {
		count++
		if count == 2 {
			return os.WriteFile(resource, []byte("omega\n"), 0600)
		}
		return nil
	}); err == nil {
		t.Fatal("锁内源变化仍被发布")
	}
	reviewedAssertAbsent(t, root, expected.Name)
	if err := os.WriteFile(resource, []byte("alpha\n"), 0600); err != nil {
		t.Fatal(err)
	}
	changed := false
	factory := func(path string) (PackageView, error) {
		if !changed && strings.HasPrefix(filepath.Base(path), ".skill-reviewed-") {
			changed = true
			if err := os.WriteFile(filepath.Join(path, "references", "resource.txt"), []byte("omega\n"), 0600); err != nil {
				return nil, err
			}
		}
		return testPackageView(path)
	}
	stageStore := reviewedTestStore(t, root, factory)
	if _, err := stageStore.InstallReviewedDisabled(source, expected.PackageDigest, reviewedCheckName); err == nil || !changed {
		t.Fatal("真实暂存文件变化未被独立检出", changed, err)
	}
	reviewedAssertAbsent(t, root, expected.Name)
}

func TestReviewedSkillRejectedAliasesAndMarkers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build func(*testing.T, string)
	}{
		{"nonempty-marker", func(t *testing.T, source string) {
			if err := os.WriteFile(filepath.Join(source, skillDisabledFile), []byte("not metadata"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"nested-marker", func(t *testing.T, source string) {
			if err := os.WriteFile(filepath.Join(source, "references", skillDisabledFile), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"marker-dir", func(t *testing.T, source string) {
			if err := os.Mkdir(filepath.Join(source, skillDisabledFile), 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"marker-case", func(t *testing.T, source string) {
			if err := os.WriteFile(filepath.Join(source, ".YIFOLD-DISABLED"), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"sensitive-alias", func(t *testing.T, source string) {
			if err := os.Mkdir(filepath.Join(source, ".SSH"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(source, ".SSH", "note.txt"), []byte("synthetic"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlink", func(t *testing.T, source string) {
			if err := os.Symlink(filepath.Join(source, "SKILL.md"), filepath.Join(source, "alias.txt")); err != nil {
				t.Skip(err)
			}
		}},
		{"hardlink", func(t *testing.T, source string) {
			if err := os.Link(filepath.Join(source, "SKILL.md"), filepath.Join(source, "alias.txt")); err != nil {
				t.Skip(err)
			}
		}},
		{"bidi", func(t *testing.T, source string) {
			if err := os.WriteFile(filepath.Join(source, "proof\u202e.txt"), nil, 0600); err != nil {
				t.Skip(err)
			}
		}},
		{"case-collision", func(t *testing.T, source string) {
			a := filepath.Join(source, "name.txt")
			b := filepath.Join(source, "NAME.txt")
			if err := os.WriteFile(a, nil, 0600); err != nil {
				t.Fatal(err)
			}
			f, err := os.OpenFile(b, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if errors.Is(err, os.ErrExist) {
				t.Skip("实际文件系统不允许此大小写别名共存")
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := reviewedSkillFixture(t)
			expected := reviewedMustReview(t, source)
			tc.build(t, source)
			if bad, err := ReviewSkillSource(source, testPackageView); err == nil || bad != (ReviewedSkillPackage{}) {
				t.Fatal("非便携或非法元数据被审阅", bad, err)
			}
			root := reviewedStoreRoot(t)
			store := reviewedTestStore(t, root, testPackageView)
			if _, err := store.InstallReviewedDisabled(source, expected.PackageDigest, reviewedCheckName); err == nil {
				t.Fatal("非法资源被发布")
			}
			reviewedAssertAbsent(t, root, expected.Name)
		})
	}
}

func TestReviewedSkillConcurrentSingleWinnerAndUnknownCold(t *testing.T) {
	if !reviewedSkillPublicationSupported() {
		t.Skip("此平台尚无已验证的独占发布；另测只读与写入拒绝")
	}
	source := reviewedSkillFixture(t)
	expected := reviewedMustReview(t, source)
	root := reviewedStoreRoot(t)
	store := reviewedTestStore(t, root, testPackageView)
	var count atomic.Int32
	var workers sync.WaitGroup
	for range 12 {
		workers.Go(func() {
			if report, err := store.InstallReviewedDisabled(source, expected.PackageDigest, reviewedCheckName); err == nil && report == expected {
				count.Add(1)
			}
		})
	}
	workers.Wait()
	if count.Load() != 1 {
		t.Fatal("同名竞争未保持单一成功", count.Load())
	}
	if got := reviewedMustReview(t, filepath.Join(root, expected.Name)); got != expected {
		t.Fatal("真实竞争后原包不一致")
	}
	root = reviewedStoreRoot(t)
	coldFactory := func(path string) (PackageView, error) {
		if filepath.Clean(path) == filepath.Join(root, expected.Name) {
			return nil, errors.New("injected cold read failure")
		}
		// macOS临时目录可能含/var→/private/var别名。
		if storeRoot, err := filepath.EvalSymlinks(root); err == nil && filepath.Clean(path) == filepath.Join(storeRoot, expected.Name) {
			return nil, errors.New("injected cold read failure")
		}
		return testPackageView(path)
	}
	store = reviewedTestStore(t, root, coldFactory)
	report, err := store.InstallReviewedDisabled(source, expected.PackageDigest, reviewedCheckName)
	if !errors.Is(err, ErrReviewedSkillInstallUnconfirmed) || report != (ReviewedSkillPackage{}) {
		t.Fatal("已发布但冷读失效必须报告未知", report, err)
	}
	if got := reviewedMustReview(t, filepath.Join(root, expected.Name)); got != expected {
		t.Fatal("冷读未知误删了原禁用包")
	}
	if _, err := store.InstallReviewedDisabled(source, expected.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("冷读未知被重复发布")
	}
	catalog, err := discoverTestSkills([]SkillRoot{{Path: root, Scope: "workspace"}})
	if err != nil || len(catalog.Entries()) != 1 || !catalog.Entries()[0].Disabled {
		t.Fatal("冷读未知时已发布原包不是禁用", err)
	}
}

func TestReviewedSkillPinnedWorkspaceRejectsAncestorReplacement(t *testing.T) {
	if !reviewedSkillPublicationSupported() {
		t.Skip("此平台尚无已验证的独占发布；另测只读与写入拒绝")
	}
	source := reviewedSkillFixture(t)
	expected := reviewedMustReview(t, source)
	root := reviewedStoreRoot(t)
	store := reviewedTestStore(t, root, testPackageView)
	workspace := filepath.Dir(filepath.Dir(root))
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(workspace, ".agent")); err != nil {
		t.Skip(err)
	}
	if _, err := store.InstallReviewedDisabled(source, expected.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("已核工作区祖先替换为外部链接仍能安装")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal("链接外部目录不应生成 skills/lock 或任何状态", entries, err)
	}

	root = reviewedStoreRoot(t)
	workspace = filepath.Dir(filepath.Dir(root))
	outside = t.TempDir()
	if err := os.Mkdir(filepath.Join(outside, "skills"), 0700); err != nil {
		t.Fatal(err)
	}
	unbound, err := NewSkillStore(root, testPackageView, testStoreLock)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(workspace)
	if err != nil {
		t.Fatal(err)
	}
	swapped := false
	store, err = unbound.WithReviewedWorkspaceRoot(workspace, info, func(path string, expected os.FileInfo) (StoreLock, error) {
		// 原锁已经由固定根创建，但实际接纳锁前发生真实祖先替换。
		if err := os.Rename(filepath.Join(workspace, ".agent"), filepath.Join(workspace, ".agent-held")); err != nil {
			return nil, err
		}
		if err := os.Symlink(outside, filepath.Join(workspace, ".agent")); err != nil {
			return nil, err
		}
		swapped = true
		return lock.AcquireExistingPinned(path, expected)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.InstallReviewedDisabled(source, expected.PackageDigest, reviewedCheckName); err == nil || !swapped {
		t.Fatal("原锁接纳时祖先替换不能继续", swapped, err)
	}
	entries, err = os.ReadDir(filepath.Join(outside, "skills"))
	if err != nil || len(entries) != 0 {
		t.Fatal("外部既有根不应创建任何锁或文件", entries, err)
	}
	entries, err = os.ReadDir(filepath.Join(workspace, ".agent-held", "skills"))
	if err != nil || len(entries) != 1 || entries[0].Name() != ".yifold-skills.lock" {
		t.Fatal("原固定目录只能保留实际既有原锁", entries, err)
	}
}

func TestReviewedSkillRejectsUnboundOrCollisionCallback(t *testing.T) {
	if !reviewedSkillPublicationSupported() {
		t.Skip("此平台尚无已验证的独占发布；另测只读与写入拒绝")
	}
	source := reviewedSkillFixture(t)
	expected := reviewedMustReview(t, source)
	root := reviewedStoreRoot(t)
	unbound, err := NewSkillStore(root, testPackageView, testStoreLock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unbound.InstallReviewedDisabled(source, expected.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("新安装缺少实际固定 workspace")
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("未绑定根时不得创建", err)
	}
	store := reviewedTestStore(t, root, testPackageView)
	for _, rejectAt := range []int{1, 2} {
		count := 0
		if _, err := store.InstallReviewedDisabled(source, expected.PackageDigest, func(string) error {
			count++
			if count == rejectAt {
				return errors.New("synthetic catalog collision")
			}
			return nil
		}); err == nil || count != rejectAt {
			t.Fatal("碰撞未在锁内阻断发布", rejectAt, count, err)
		}
		reviewedAssertAbsent(t, root, expected.Name)
	}
}

func TestReviewedSkillPlatformPublicationAvailability(t *testing.T) {
	if reviewedSkillPublicationSupported() {
		return
	}
	source := reviewedSkillFixture(t)
	review := reviewedMustReview(t, source)
	root := reviewedStoreRoot(t)
	store := reviewedTestStore(t, root, testPackageView)
	if actual, err := store.InstallReviewedDisabled(source, review.PackageDigest, reviewedCheckName); !errors.Is(err, ErrReviewedSkillInstallUnsupported) || actual != (ReviewedSkillPackage{}) {
		t.Fatal("未支持平台必须明确拒绝发布", actual, err)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("未支持平台创建了目标目录或锁", err)
	}
	if _, err := store.Install(source); err != nil {
		t.Fatal("旧明确安装语义不应受影响", err)
	}
}
