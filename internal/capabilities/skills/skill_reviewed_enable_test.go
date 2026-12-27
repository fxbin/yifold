package skills

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/runtime/lock"
)

func TestReviewedSkillEnableRejectsChangedPhysicalPayload(t *testing.T) {
	if !reviewedSkillPublicationSupported() {
		t.Skip("此平台尚无已验证的禁用发布")
	}
	for _, modeOnly := range []bool{false, true} {
		name := "bytes"
		if modeOnly {
			name = "executable-mode"
		}
		t.Run(name, func(t *testing.T) {
			if modeOnly && runtime.GOOS == "windows" {
				t.Skip("该平台不使用POSIX可执行位")
			}
			source := reviewedSkillFixture(t)
			expected := reviewedMustReview(t, source)
			root := reviewedStoreRoot(t)
			store := reviewedTestStore(t, root, testPackageView)
			if report, err := store.InstallReviewedDisabled(source, expected.PackageDigest, reviewedCheckName); err != nil || report != expected {
				t.Fatal("原实际禁用安装失败", report, err)
			}
			path := filepath.Join(root, expected.Name)
			markerPath := filepath.Join(path, skillDisabledFile)
			before, err := os.Lstat(markerPath)
			if err != nil {
				t.Fatal(err)
			}
			resource := filepath.Join(path, "references", "resource.txt")
			if modeOnly {
				err = os.Chmod(resource, 0700)
			} else {
				err = os.WriteFile(resource, []byte("omega\n"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			actual := reviewedMustReview(t, path)
			if actual.PackageDigest == expected.PackageDigest || actual.PackageBytes != expected.PackageBytes {
				t.Fatal("真实同长或仅权限变化未引起摘要变化")
			}
			// 与真实旧操作的同一合成场景，现在必须在解除原标记前拒绝。
			result, enableErr := store.EnableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName)
			after, markerErr := os.Lstat(markerPath)
			same := markerErr == nil && os.SameFile(before, after)
			t.Logf("reviewed enable with stale digest: error=%v same_marker_inode=%t marker_missing=%t changed_digest=%t", enableErr, same, errors.Is(markerErr, os.ErrNotExist), actual.PackageDigest != expected.PackageDigest)
			if enableErr == nil || result != (ReviewedSkillPackage{}) || !same {
				t.Fatal("原摘要变化时不得启用或移除禁用标记")
			}
		})
	}
}

func reviewedDisabledFixture(t *testing.T) (SkillStore, ReviewedSkillPackage, string) {
	t.Helper()
	if !reviewedSkillPublicationSupported() {
		t.Skip("此平台尚无已验证的禁用发布")
	}
	source := reviewedSkillFixture(t)
	expected := reviewedMustReview(t, source)
	root := reviewedStoreRoot(t)
	store := reviewedTestStore(t, root, testPackageView)
	if got, err := store.InstallReviewedDisabled(source, expected.PackageDigest, reviewedCheckName); err != nil || got != expected {
		t.Fatal("原禁用安装失败", got, err)
	}
	return store, expected, filepath.Join(root, expected.Name)
}

func TestReviewedSkillEnableExactReadAndLegacyDisable(t *testing.T) {
	store, expected, path := reviewedDisabledFixture(t)
	body := filepath.Join(path, "SKILL.md")
	resource := filepath.Join(path, "references", "resource.txt")
	bodyBefore, err := os.Lstat(body)
	if err != nil {
		t.Fatal(err)
	}
	resBefore, err := os.Lstat(resource)
	if err != nil {
		t.Fatal(err)
	}
	markerPath := filepath.Join(path, skillDisabledFile)
	markerBefore, err := os.Lstat(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	if record, enabled, err := store.ReadReviewedInstalled(expected.Name); err != nil || enabled || record != expected {
		t.Fatal("已审安装冷读应为原禁用身份", record, enabled, err)
	}
	if actual, err := os.Lstat(markerPath); err != nil || !os.SameFile(markerBefore, actual) {
		t.Fatal("只读状态改变标记", err)
	}
	callbacks := 0
	report, err := store.EnableReviewedInstalled(expected.Name, expected.PackageDigest, func(name string) error {
		callbacks++
		marker, err := os.Lstat(markerPath)
		if name != expected.Name || err != nil || !os.SameFile(markerBefore, marker) {
			t.Fatal("目录核验时原禁用标记已变化", name, err)
		}
		return nil
	})
	if err != nil || report != expected || callbacks != 2 {
		t.Fatal("原精确启用未确认", report, callbacks, err)
	}
	if _, err := os.Lstat(markerPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("明确启用后仍存在原标记", err)
	}
	if record, enabled, err := store.ReadReviewedInstalled(expected.Name); err != nil || !enabled || record != expected {
		t.Fatal("已启用原包冷读不一致", record, enabled, err)
	}
	bodyAfter, err := os.Lstat(body)
	if err != nil || !os.SameFile(bodyBefore, bodyAfter) || bodyAfter.Mode() != bodyBefore.Mode() || !bodyAfter.ModTime().Equal(bodyBefore.ModTime()) {
		t.Fatal("启用改写正文或模式", err)
	}
	resAfter, err := os.Lstat(resource)
	if err != nil || !os.SameFile(resBefore, resAfter) || resAfter.Mode() != resBefore.Mode() || !resAfter.ModTime().Equal(resBefore.ModTime()) {
		t.Fatal("启用改写资源或模式", err)
	}
	catalog, err := discoverTestSkills([]SkillRoot{{Path: store.Root, Scope: "workspace"}})
	if err != nil || len(catalog.Entries()) != 1 || catalog.Entries()[0].Disabled {
		t.Fatal("当前装配没有观察新的明确启用状态", err)
	}
	content, err := catalog.Load(expected.Name)
	if err != nil || len(content.Resources) != 2 || content.Instructions != "same-size-v1" {
		t.Fatal("当前明确目标的原内容不可读取", err)
	}
	if _, err := store.EnableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("已启用状态不能伪称本次重复启用成功")
	}
	if err := store.SetEnabled(expected.Name, false); err != nil {
		t.Fatal("旧独立禁用回退语义不应受影响", err)
	}
	if record, enabled, err := store.ReadReviewedInstalled(expected.Name); err != nil || enabled || record != expected {
		t.Fatal("明确旧回退没有保留原内容/禁用状态", record, enabled, err)
	}
}

func TestReviewedSkillEnableExistingReadAndLockNoCreate(t *testing.T) {
	source := reviewedSkillFixture(t)
	expected := reviewedMustReview(t, source)
	root := reviewedStoreRoot(t)
	store := reviewedTestStore(t, root, testPackageView)
	if record, enabled, err := store.ReadReviewedInstalled(expected.Name); err == nil || enabled || record != (ReviewedSkillPackage{}) {
		t.Fatal("缺失安装根被猜为状态", record, enabled, err)
	}
	if _, err := store.EnableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("缺失安装根误启用")
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("缺失根状态读取或启用新建了目录", err)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ReadReviewedInstalled(expected.Name); err == nil {
		t.Fatal("缺原锁被猜为已核实")
	}
	if _, err := store.EnableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("缺原锁误启用")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatal("冷读取或启用在缺锁时新建了锁", entries, err)
	}
	store, expected, path := reviewedDisabledFixture(t)
	original, err := os.Lstat(filepath.Join(path, skillDisabledFile))
	if err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(store.Root, ".yifold-skills.lock")
	info, err := os.Lstat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	guard, err := lock.AcquireExistingPinned(lockPath, info)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Release()
	if _, _, err := store.ReadReviewedInstalled(expected.Name); err == nil {
		t.Fatal("原锁被占用时不应猜测状态")
	}
	if _, err := store.EnableReviewedInstalled(expected.Name, expected.PackageDigest, func(string) error {
		t.Fatal("原锁未取得却执行了目录回调")
		return nil
	}); err == nil {
		t.Fatal("原锁被占用时启用")
	}
	if actual, err := os.Lstat(filepath.Join(path, skillDisabledFile)); err != nil || !os.SameFile(original, actual) {
		t.Fatal("锁拒绝时有标记副作用", err)
	}
	if actual, err := os.Lstat(lockPath); err != nil || !os.SameFile(info, actual) {
		t.Fatal("同一原锁被替换", err)
	}
}

func TestReviewedSkillEnableRejectsMutationAndMarkerReplacement(t *testing.T) {
	for _, kind := range []string{"payload-change", "marker-replaced", "package-replaced", "callback-conflict"} {
		t.Run(kind, func(t *testing.T) {
			store, expected, path := reviewedDisabledFixture(t)
			marker := filepath.Join(path, skillDisabledFile)
			firstMarker, err := os.Lstat(marker)
			if err != nil {
				t.Fatal(err)
			}
			originalRoot, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			report, err := store.EnableReviewedInstalled(expected.Name, expected.PackageDigest, func(string) error {
				calls++
				if calls != 2 {
					return nil
				}
				switch kind {
				case "payload-change":
					return os.WriteFile(filepath.Join(path, "references", "resource.txt"), []byte("omega\n"), 0600)
				case "marker-replaced":
					// 保存原 inode，避免实际文件系统立即重用标记 inode。
					if err := os.Rename(marker, filepath.Join(store.Root, ".marker-held")); err != nil {
						return err
					}
					return os.WriteFile(marker, nil, 0600)
				case "package-replaced":
					held := filepath.Join(store.Root, ".package-held")
					if err := os.Rename(path, held); err != nil {
						return err
					}
					if err := os.MkdirAll(filepath.Join(path, "references"), 0700); err != nil {
						return err
					}
					for _, rel := range []string{"SKILL.md", "references/resource.txt", skillDisabledFile} {
						raw, err := os.ReadFile(filepath.Join(held, filepath.FromSlash(rel)))
						if err != nil {
							return err
						}
						if err := os.WriteFile(filepath.Join(path, filepath.FromSlash(rel)), raw, 0600); err != nil {
							return err
						}
					}
					return nil
				default:
					return errors.New("synthetic external name collision")
				}
			})
			if err == nil || report != (ReviewedSkillPackage{}) || calls != 2 {
				t.Fatal("最后原目标/marker/内容/配置冲突未拒绝", kind, report, err, calls)
			}
			current, err := os.Lstat(marker)
			if err != nil || !current.Mode().IsRegular() || current.Size() != 0 {
				t.Fatal("失败改变了当前禁用标记", err)
			}
			if kind == "marker-replaced" {
				if os.SameFile(firstMarker, current) {
					t.Fatal("测试标记实际未置换")
				}
				old, err := os.Lstat(filepath.Join(store.Root, ".marker-held"))
				if err != nil || !os.SameFile(old, firstMarker) {
					t.Fatal("失败删除了原标记", err)
				}
			} else if kind == "package-replaced" {
				held, err := os.Lstat(filepath.Join(store.Root, ".package-held"))
				if err != nil || !os.SameFile(held, originalRoot) {
					t.Fatal("失败删除或替换了原包", err)
				}
				if _, err := os.Lstat(filepath.Join(store.Root, ".package-held", skillDisabledFile)); err != nil {
					t.Fatal("失败移除了原包标记", err)
				}
			} else if !os.SameFile(firstMarker, current) {
				t.Fatal("无marker置换的失败改变了原标记身份")
			}
		})
	}
}

func TestReviewedSkillEnableColdUnknownAndSingleWinner(t *testing.T) {
	store, expected, path := reviewedDisabledFixture(t)
	normal := store
	store.openPackage = func(directory string) (PackageView, error) {
		if filepath.Clean(directory) == path {
			if _, err := os.Lstat(filepath.Join(path, skillDisabledFile)); errors.Is(err, os.ErrNotExist) {
				return nil, errors.New("synthetic cold read failure after unlink")
			}
		}
		return testPackageView(directory)
	}
	report, err := store.EnableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName)
	if !errors.Is(err, ErrReviewedSkillEnableUnconfirmed) || report != (ReviewedSkillPackage{}) {
		t.Fatal("实际解除标记后的不可读取必须是未知", report, err)
	}
	if actual, enabled, err := normal.ReadReviewedInstalled(expected.Name); err != nil || !enabled || actual != expected {
		t.Fatal("未知不应补造标记或回退已存在实际状态", actual, enabled, err)
	}
	if _, err := normal.EnableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("实际已启用的未知结果被重新执行")
	}

	store, expected, _ = reviewedDisabledFixture(t)
	var count atomic.Int32
	var workers sync.WaitGroup
	for range 12 {
		workers.Go(func() {
			if report, err := store.EnableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); err == nil && report == expected {
				count.Add(1)
			}
		})
	}
	workers.Wait()
	if count.Load() != 1 {
		t.Fatal("同一原禁用包并行启用不是单胜", count.Load())
	}
	if actual, enabled, err := store.ReadReviewedInstalled(expected.Name); err != nil || !enabled || actual != expected {
		t.Fatal("并发后实际摘要状态漂移", actual, enabled, err)
	}
}

func TestReviewedSkillEnableLegacyExplicitRemainsIndependent(t *testing.T) {
	store, expected, path := reviewedDisabledFixture(t)
	if err := os.WriteFile(filepath.Join(path, "references", "resource.txt"), []byte("omega\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.SetEnabled(expected.Name, true); err != nil {
		t.Fatal("不应改变旧明确名称式启用", err)
	}
	if actual, enabled, err := store.ReadReviewedInstalled(expected.Name); err != nil || !enabled || actual.PackageDigest == expected.PackageDigest {
		t.Fatal("旧显式启用不构成原摘要证明", actual, enabled, err)
	}
}

func TestReviewedSkillEnableUnsupportedDoesNotCreate(t *testing.T) {
	if reviewedSkillPublicationSupported() {
		t.Skip("Mac/Linux实际精确启用路径；非支持平台另行运行")
	}
	source := reviewedSkillFixture(t)
	expected := reviewedMustReview(t, source)
	root := reviewedStoreRoot(t)
	store := reviewedTestStore(t, root, testPackageView)
	if report, err := store.EnableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); !errors.Is(err, ErrReviewedSkillEnableUnsupported) || report != (ReviewedSkillPackage{}) {
		t.Fatal("未支持平台未明确拒绝", report, err)
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("未支持平台创建了目录或锁", err)
	}
}
