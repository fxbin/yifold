package skills

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/runtime/lock"
)

func reviewedEnabledFixture(t *testing.T) (SkillStore, ReviewedSkillPackage, string) {
	t.Helper()
	store, expected, path := reviewedDisabledFixture(t)
	if got, err := store.EnableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); err != nil || got != expected {
		t.Fatal("original explicit enable failed", got, err)
	}
	return store, expected, path
}

func reviewedDisableMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestReviewedSkillDisableExactMarkerAndPreservedPayload(t *testing.T) {
	store, expected, path := reviewedEnabledFixture(t)
	marker := filepath.Join(path, skillDisabledFile)
	lockPath := filepath.Join(store.Root, ".yifold-skills.lock")
	paths := []string{store.Root, path, filepath.Join(path, "references"), lockPath, filepath.Join(path, "SKILL.md"), filepath.Join(path, "references/resource.txt")}
	infos := make([]os.FileInfo, len(paths))
	raws := make([][]byte, len(paths))
	for i, path := range paths {
		info, err := os.Lstat(path)
		reviewedDisableMust(t, err)
		infos[i] = info
		if !info.IsDir() {
			raws[i], err = os.ReadFile(path)
			reviewedDisableMust(t, err)
		}
	}
	oldCatalog, err := discoverTestSkills([]SkillRoot{{Path: store.Root, Scope: "workspace"}})
	reviewedDisableMust(t, err)
	content, err := oldCatalog.Load(expected.Name)
	reviewedDisableMust(t, err)
	callbacks := 0
	got, err := store.DisableReviewedInstalled(expected.Name, expected.PackageDigest, func(name string) error {
		callbacks++
		if name != expected.Name {
			t.Fatal("wrong original name")
		}
		if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("marker exists before explicit commit", err)
		}
		return nil
	})
	if err != nil || got != expected || callbacks != 2 {
		t.Fatal("disable failed", got, callbacks, err)
	}
	markerInfo, err := os.Lstat(marker)
	reviewedDisableMust(t, err)
	if !reviewedSkillModeOK(markerInfo) || markerInfo.Size() != 0 || markerInfo.Mode().Perm() != 0600 {
		t.Fatal("wrong newly added marker")
	}
	for i, path := range paths {
		info, err := os.Lstat(path)
		reviewedDisableMust(t, err)
		if !os.SameFile(infos[i], info) || infos[i].Mode() != info.Mode() {
			t.Fatal("disable replaced original inode/mode", path)
		}
		if !info.IsDir() {
			raw, err := os.ReadFile(path)
			reviewedDisableMust(t, err)
			if !bytes.Equal(raws[i], raw) || !infos[i].ModTime().Equal(info.ModTime()) {
				t.Fatal("disable rewrote original file", path)
			}
		}
	}
	if current, enabled, err := store.ReadReviewedInstalled(expected.Name); err != nil || enabled || current != expected {
		t.Fatal("actual cold disabled state was not exact", current, enabled, err)
	}
	newCatalog, err := discoverTestSkills([]SkillRoot{{Path: store.Root, Scope: "workspace"}})
	reviewedDisableMust(t, err)
	if len(newCatalog.Entries()) != 1 || !newCatalog.Entries()[0].Disabled {
		t.Fatal("fresh catalog did not observe local disabled state")
	}
	if _, err := newCatalog.Load(expected.Name); err == nil {
		t.Fatal("fresh catalog loaded local disabled package")
	}
	if content.Instructions != "same-size-v1" {
		t.Fatal("preexisting snapshot changed")
	}
	if got, err := store.DisableReviewedInstalled(expected.Name, expected.PackageDigest, func(string) error {
		t.Fatal("already disabled operation must not reach callback")
		return nil
	}); err == nil || got != (ReviewedSkillPackage{}) {
		t.Fatal("repeat falsely settled", got, err)
	}
	if actual, err := os.Lstat(marker); err != nil || !os.SameFile(actual, markerInfo) {
		t.Fatal("repeat altered exact marker inode", err)
	}
}

func TestReviewedSkillDisableExactManualReadRejectsFutureStart(t *testing.T) {
	store, expected, path := manualReviewedFixture(t, reviewedManualFlags, "Retain original loaded snapshot.")
	if got, err := store.EnableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); err != nil || got != expected {
		t.Fatal(got, err)
	}
	_, old, err := store.ReadReviewedManualInstalled(expected.Name)
	reviewedDisableMust(t, err)
	original, err := os.ReadFile(filepath.Join(path, "SKILL.md"))
	reviewedDisableMust(t, err)
	if got, err := store.DisableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); err != nil || got != expected {
		t.Fatal(got, err)
	}
	if _, _, err := store.ReadReviewedManualInstalled(expected.Name); err == nil {
		t.Fatal("future selected manual load accepted disabled package")
	}
	actual, err := os.ReadFile(filepath.Join(path, "SKILL.md"))
	reviewedDisableMust(t, err)
	if !bytes.Equal(actual, original) || old.Instructions != "Retain original loaded snapshot." {
		t.Fatal("local withdrawal modified original historical material")
	}
}

func TestReviewedSkillDisableRejectsStaleBytesAndModeAndLegacyIndependent(t *testing.T) {
	for _, modeOnly := range []bool{false, true} {
		name := "same-size-change"
		if modeOnly {
			name = "executable-change"
		}
		t.Run(name, func(t *testing.T) {
			store, expected, path := reviewedEnabledFixture(t)
			resource := filepath.Join(path, "references/resource.txt")
			if modeOnly {
				reviewedDisableMust(t, os.Chmod(resource, 0700))
			} else {
				reviewedDisableMust(t, os.WriteFile(resource, []byte("omega\n"), 0600))
			}
			current := reviewedMustReview(t, path)
			if current.PackageDigest == expected.PackageDigest || current.PackageBytes != expected.PackageBytes {
				t.Fatal("fixture did not produce real drift")
			}
			marker := filepath.Join(path, skillDisabledFile)
			if got, err := store.DisableReviewedInstalled(expected.Name, expected.PackageDigest, func(string) error {
				t.Fatal("stale digest reached callback")
				return nil
			}); err == nil || got != (ReviewedSkillPackage{}) {
				t.Fatal("stale digest disabled changed package")
			}
			if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("stale disable created a marker", err)
			}
			// 旧明确名称式停用是另一合同，不能当作已审阅摘要回执。
			reviewedDisableMust(t, store.SetEnabled(expected.Name, false))
			if actual, enabled, err := store.ReadReviewedInstalled(expected.Name); err != nil || enabled || actual != current {
				t.Fatal("legacy explicit operation semantics changed", actual, enabled, err)
			}
		})
	}
}

func TestReviewedSkillDisableRejectsLateMutationOrExistingMarker(t *testing.T) {
	for _, kind := range []string{"payload-change", "new-marker", "malformed-marker", "linked-marker", "package-replaced", "callback-error"} {
		t.Run(kind, func(t *testing.T) {
			store, expected, path := reviewedEnabledFixture(t)
			marker := filepath.Join(path, skillDisabledFile)
			rootInfo, err := os.Lstat(path)
			reviewedDisableMust(t, err)
			var markerInfo os.FileInfo
			foreign := filepath.Join(t.TempDir(), "outside")
			reviewedDisableMust(t, os.WriteFile(foreign, []byte("foreign fixture"), 0600))
			calls := 0
			result, err := store.DisableReviewedInstalled(expected.Name, expected.PackageDigest, func(string) error {
				calls++
				if calls != 2 {
					return nil
				}
				switch kind {
				case "payload-change":
					return os.WriteFile(filepath.Join(path, "references/resource.txt"), []byte("omega\n"), 0600)
				case "new-marker", "malformed-marker", "linked-marker":
					if kind == "linked-marker" {
						reviewedDisableMust(t, os.Symlink(foreign, marker))
					} else {
						var raw []byte
						if kind == "malformed-marker" {
							raw = []byte("invalid")
						}
						reviewedDisableMust(t, os.WriteFile(marker, raw, 0600))
					}
					markerInfo, err = os.Lstat(marker)
					return err
				case "package-replaced":
					held := filepath.Join(store.Root, ".held-package")
					reviewedDisableMust(t, os.Rename(path, held))
					reviewedDisableMust(t, os.MkdirAll(filepath.Join(path, "references"), 0700))
					for _, rel := range []string{"SKILL.md", "references/resource.txt"} {
						raw, err := os.ReadFile(filepath.Join(held, rel))
						reviewedDisableMust(t, err)
						reviewedDisableMust(t, os.WriteFile(filepath.Join(path, rel), raw, 0600))
					}
					return nil
				default:
					return errors.New("synthetic scope refusal")
				}
			})
			if err == nil || result != (ReviewedSkillPackage{}) || calls != 2 {
				t.Fatal("late change was not refused", result, calls, err)
			}
			if markerInfo != nil {
				actual, err := os.Lstat(marker)
				if err != nil || !os.SameFile(actual, markerInfo) || actual.Mode() != markerInfo.Mode() || actual.Size() != markerInfo.Size() {
					t.Fatal("pre-existing marker was clobbered or repaired", err)
				}
				outside, err := os.ReadFile(foreign)
				reviewedDisableMust(t, err)
				if string(outside) != "foreign fixture" {
					t.Fatal("outside marker target was modified")
				}
			} else if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("late refusal created marker", err)
			}
			if kind == "package-replaced" {
				held := filepath.Join(store.Root, ".held-package")
				info, err := os.Lstat(held)
				if err != nil || !os.SameFile(info, rootInfo) {
					t.Fatal("fixture failed original identity displacement", err)
				}
				if _, err := os.Lstat(filepath.Join(held, skillDisabledFile)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("refused old package modified", err)
				}
			}
		})
	}
}

func TestReviewedSkillDisableExistingOnlyAndHeldLock(t *testing.T) {
	source := reviewedSkillFixture(t)
	expected := reviewedMustReview(t, source)
	root := reviewedStoreRoot(t)
	store := reviewedTestStore(t, root, testPackageView)
	if _, err := store.DisableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("missing root accepted")
	}
	if _, err := os.Lstat(filepath.Dir(root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("disable created native parent", err)
	}
	reviewedDisableMust(t, os.MkdirAll(root, 0700))
	if _, err := store.DisableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("missing lock accepted")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatal("disable created lock", entries, err)
	}
	store, expected, path := reviewedEnabledFixture(t)
	lockPath := filepath.Join(store.Root, ".yifold-skills.lock")
	info, err := os.Lstat(lockPath)
	reviewedDisableMust(t, err)
	guard, err := lock.AcquireExistingPinned(lockPath, info)
	reviewedDisableMust(t, err)
	defer guard.Release()
	if _, err := store.DisableReviewedInstalled(expected.Name, expected.PackageDigest, func(string) error {
		t.Fatal("held original lock reached callback")
		return nil
	}); err == nil {
		t.Fatal("held lock disabled original package")
	}
	if _, err := os.Lstat(filepath.Join(path, skillDisabledFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("held lock produced marker", err)
	}
	if actual, err := os.Lstat(lockPath); err != nil || !os.SameFile(actual, info) {
		t.Fatal("held lock replaced", err)
	}
}

func TestReviewedSkillDisableColdUnknownAndSingleWinner(t *testing.T) {
	store, expected, path := reviewedEnabledFixture(t)
	normal := store
	marker := filepath.Join(path, skillDisabledFile)
	faults := 0
	store.openPackage = func(directory string) (PackageView, error) {
		if filepath.Clean(directory) == path {
			if info, err := os.Lstat(marker); err == nil && info.Mode().IsRegular() && info.Size() == 0 {
				faults++
				return nil, errors.New("synthetic cold failure after actual marker creation")
			}
		}
		return testPackageView(directory)
	}
	result, err := store.DisableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName)
	if !errors.Is(err, ErrReviewedSkillDisableUnconfirmed) || result != (ReviewedSkillPackage{}) || faults != 1 {
		t.Fatal("actual post-create failure not classified unknown", result, faults, err)
	}
	original, err := os.Lstat(marker)
	reviewedDisableMust(t, err)
	if current, enabled, err := normal.ReadReviewedInstalled(expected.Name); err != nil || enabled || current != expected {
		t.Fatal("unknown repaired or removed actual marker", current, enabled, err)
	}
	if _, err := normal.DisableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("actual disabled unknown retried")
	}
	if actual, err := os.Lstat(marker); err != nil || !os.SameFile(actual, original) {
		t.Fatal("unknown retry replaced marker", err)
	}

	store, expected, path = reviewedEnabledFixture(t)
	var winner atomic.Int32
	var workers sync.WaitGroup
	for range 12 {
		workers.Go(func() {
			if got, err := store.DisableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); err == nil && got == expected {
				winner.Add(1)
			}
		})
	}
	workers.Wait()
	if winner.Load() != 1 {
		t.Fatal("actual single transition not single winner", winner.Load())
	}
	if current, enabled, err := store.ReadReviewedInstalled(expected.Name); err != nil || enabled || current != expected {
		t.Fatal("concurrent disable did not preserve actual identity", current, enabled, err)
	}
	t.Logf("actual marker creation fault -> unknown, cold exact disabled; 12 concurrent requests, %d confirmed", winner.Load())
}

func TestReviewedSkillDisableUnsupportedNoWrite(t *testing.T) {
	if reviewedSkillPublicationSupported() {
		t.Skip("Mac/Linux actual exact disable path")
	}
	source := reviewedSkillFixture(t)
	expected := reviewedMustReview(t, source)
	root := reviewedStoreRoot(t)
	store := reviewedTestStore(t, root, testPackageView)
	if got, err := store.DisableReviewedInstalled(expected.Name, expected.PackageDigest, reviewedCheckName); !errors.Is(err, ErrReviewedSkillDisableUnsupported) || got != (ReviewedSkillPackage{}) {
		t.Fatal("unsupported platform was not refused", got, err)
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unsupported platform wrote root", err)
	}
}
