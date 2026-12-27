//go:build darwin || linux

package skills

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func reviewedCandidateInstallFixture(t *testing.T) (workspace, source, root string, report ReviewedSkillPackage) {
	t.Helper()
	workspace, info, source := reviewedCandidateFixture(t)
	var err error
	report, err = ReviewWorkspaceSkillCandidate(workspace, info, reviewedCandidateTestName, testPackageView)
	reviewedCandidateMust(t, err)
	return workspace, source, filepath.Join(workspace, ".agent", "skills"), report
}

func TestInstallReviewedWorkspaceCandidateExactDisabled(t *testing.T) {
	workspace, source, root, expected := reviewedCandidateInstallFixture(t)
	store := reviewedTestStore(t, root, testPackageView)
	for _, mutate := range []func(*ReviewedSkillPackage){
		func(p *ReviewedSkillPackage) { p.Name = "other" },
		func(p *ReviewedSkillPackage) { p.PackageDigest = "sha256:" + strings.Repeat("a", 64) },
		func(p *ReviewedSkillPackage) { p.PackageFiles++ },
		func(p *ReviewedSkillPackage) { p.PackageBytes++ },
	} {
		bad := expected
		mutate(&bad)
		got, err := store.InstallReviewedWorkspaceCandidateDisabled(reviewedCandidateTestName, bad, reviewedCheckName)
		if err == nil || got != (ReviewedSkillPackage{}) {
			t.Fatalf("wrong exact preview published %+v err=%v", got, err)
		}
		if _, e := os.Lstat(root); !os.IsNotExist(e) {
			t.Fatalf("preview mismatch created target root: %v", e)
		}
	}
	sourceInfo, err := os.Lstat(source)
	reviewedCandidateMust(t, err)
	raw, err := os.ReadFile(filepath.Join(source, "resource.txt"))
	reviewedCandidateMust(t, err)
	calls := 0
	got, err := store.InstallReviewedWorkspaceCandidateDisabled(reviewedCandidateTestName, expected, func(name string) error {
		calls++
		if name != expected.Name {
			t.Fatal("fixed source name drift")
		}
		if _, e := os.Lstat(filepath.Join(root, name)); !os.IsNotExist(e) {
			t.Fatalf("target prematurely published %v", e)
		}
		return nil
	})
	if err != nil || got != expected || calls != 2 {
		t.Fatalf("disabled exact publication %+v want %+v calls=%d error=%v", got, expected, calls, err)
	}
	current, enabled, err := store.ReadReviewedInstalled(expected.Name)
	if err != nil || enabled || current != expected {
		t.Fatalf("cold fixed package not exact disabled %+v enabled=%v err=%v", current, enabled, err)
	}
	installed := filepath.Join(root, expected.Name)
	marker, err := os.Lstat(filepath.Join(installed, skillDisabledFile))
	reviewedCandidateMust(t, err)
	installedInfo, err := os.Lstat(installed)
	reviewedCandidateMust(t, err)
	if !marker.Mode().IsRegular() || marker.Mode().Perm() != 0600 || marker.Size() != 0 {
		t.Fatal("original disabled marker missing")
	}
	if got, err := store.InstallReviewedWorkspaceCandidateDisabled(expected.Name, expected, reviewedCheckName); err == nil || got != (ReviewedSkillPackage{}) {
		t.Fatal("same already published proof replay accepted")
	}
	still, err := os.Lstat(installed)
	reviewedCandidateMust(t, err)
	if !os.SameFile(installedInfo, still) {
		t.Fatal("same-name original overwritten")
	}
	srcNow, err := os.Lstat(source)
	reviewedCandidateMust(t, err)
	bodyNow, err := os.ReadFile(filepath.Join(source, "resource.txt"))
	reviewedCandidateMust(t, err)
	if !os.SameFile(sourceInfo, srcNow) || string(raw) != string(bodyNow) {
		t.Fatal("source changed")
	}
	if _, err := os.Lstat(filepath.Join(workspace, reviewedWorkspaceCandidateRoot, expected.Name, skillDisabledFile)); !os.IsNotExist(err) {
		t.Fatal("source must not acquire target marker")
	}
}

func TestInstallReviewedWorkspaceCandidateRejectsSourceSwapAcrossReads(t *testing.T) {
	for _, phase := range []string{"initial", "fresh", "final", "after-final-before-rename"} {
		t.Run(phase, func(t *testing.T) {
			workspace, source, root, expected := reviewedCandidateInstallFixture(t)
			parent := filepath.Dir(source)
			foreign := filepath.Join(t.TempDir(), "outside")
			reviewedCandidateMust(t, os.Mkdir(foreign, 0700))
			writeTestSkill(t, foreign, reviewedCandidateTestName, "", "outside fixture")
			sourceCalls := 0
			swapped := false
			var reads, walked atomic.Int32
			swap := func() {
				if swapped {
					t.Fatal("duplicate swap")
				}
				swapped = true
				reviewedCandidateMust(t, os.Rename(parent, filepath.Join(workspace, "retained")))
				reviewedCandidateMust(t, os.Symlink(foreign, parent))
			}
			store := reviewedTestStore(t, root, func(path string) (PackageView, error) {
				if path == source {
					sourceCalls++
					view, e := testPackageView(path)
					if e != nil {
						return nil, e
					}
					if phase == "initial" && sourceCalls == 1 || phase == "fresh" && sourceCalls == 2 || phase == "final" && sourceCalls == 3 {
						swap()
						// 视图谎报原逻辑路径也不能改变真正固定的内容来源。
						return reviewedCandidateObserveView{PackageView: view, reads: &reads, onResolve: func(relative string) (string, string, error) {
							if relative != "." {
								walked.Add(1)
							}
							return filepath.Join(path, relative), relative, nil
						}}, nil
					}
					return view, nil
				}
				if phase == "after-final-before-rename" && strings.HasPrefix(filepath.Base(path), ".skill-reviewed-") {
					if sourceCalls != 3 {
						t.Fatalf("stage read did not follow final source %d", sourceCalls)
					}
					swap()
				}
				return testPackageView(path)
			})
			got, err := store.InstallReviewedWorkspaceCandidateDisabled(expected.Name, expected, reviewedCheckName)
			if err == nil || got != (ReviewedSkillPackage{}) || !swapped || walked.Load() != 0 || reads.Load() != 0 {
				t.Fatalf("changed source path published or reached replacement payload: %+v calls=%d walked=%d reads=%d error=%v", got, sourceCalls, walked.Load(), reads.Load(), err)
			}
			reviewedAssertAbsent(t, root, expected.Name)
			if _, e := os.Lstat(filepath.Join(foreign, reviewedCandidateTestName, skillDisabledFile)); !os.IsNotExist(e) {
				t.Fatal("outside candidate mutated")
			}
			t.Logf("actual parent replaced at %s, rejected without public package or outside body view", phase)
		})
	}
}

func TestInstallReviewedWorkspaceCandidateRejectsSameBytesNewSourceInode(t *testing.T) {
	workspace, source, root, expected := reviewedCandidateInstallFixture(t)
	parent := filepath.Dir(source)
	foreign := filepath.Join(t.TempDir(), "outside")
	reviewedCandidateMust(t, os.Mkdir(foreign, 0700))
	replacement := writeTestSkill(t, foreign, reviewedCandidateTestName, "", "explicit candidate body")
	reviewedCandidateMust(t, os.WriteFile(filepath.Join(replacement, "resource.txt"), []byte("alpha\n"), 0600))
	copyReport, err := ReviewSkillSource(replacement, testPackageView)
	reviewedCandidateMust(t, err)
	if copyReport != expected {
		t.Fatalf("replacement fixture must have same portable digest: %+v", copyReport)
	}
	calls := 0
	store := reviewedTestStore(t, root, func(path string) (PackageView, error) {
		if path == source {
			calls++
			if calls == 2 {
				reviewedCandidateMust(t, os.Rename(source, filepath.Join(parent, "retained")))
				reviewedCandidateMust(t, os.Rename(replacement, source))
			}
		}
		return testPackageView(path)
	})
	got, err := store.InstallReviewedWorkspaceCandidateDisabled(expected.Name, expected, reviewedCheckName)
	if err == nil || got != (ReviewedSkillPackage{}) || calls != 2 {
		t.Fatalf("same digest different package inode accepted %+v err=%v", got, err)
	}
	reviewedAssertAbsent(t, root, expected.Name)
	info, err := os.Lstat(workspace)
	reviewedCandidateMust(t, err)
	now, err := ReviewWorkspaceSkillCandidate(workspace, info, expected.Name, testPackageView)
	if err != nil || now != expected {
		t.Fatalf("new explicit review may observe same byte identity, current attempted install still must reject %+v %v", now, err)
	}
}

func TestInstallReviewedWorkspaceCandidateRejectsPayloadDrift(t *testing.T) {
	for _, which := range []string{"same-size", "executable-mode"} {
		t.Run(which, func(t *testing.T) {
			_, source, root, expected := reviewedCandidateInstallFixture(t)
			calls := 0
			store := reviewedTestStore(t, root, func(path string) (PackageView, error) {
				if path == source {
					calls++
					if calls == 3 {
						p := filepath.Join(source, "resource.txt")
						if which == "same-size" {
							reviewedCandidateMust(t, os.WriteFile(p, []byte("omega\n"), 0600))
						} else {
							reviewedCandidateMust(t, os.Chmod(p, 0700))
						}
					}
				}
				return testPackageView(path)
			})
			got, err := store.InstallReviewedWorkspaceCandidateDisabled(expected.Name, expected, reviewedCheckName)
			if err == nil || got != (ReviewedSkillPackage{}) || calls != 3 {
				t.Fatalf("payload or mode drift accepted %+v err=%v", got, err)
			}
			reviewedAssertAbsent(t, root, expected.Name)
		})
	}
}

func TestInstallReviewedWorkspaceCandidateConcurrentAndOriginalTarget(t *testing.T) {
	_, _, root, expected := reviewedCandidateInstallFixture(t)
	store := reviewedTestStore(t, root, testPackageView)
	start := make(chan struct{})
	var wg sync.WaitGroup
	var wins atomic.Int32
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			got, err := store.InstallReviewedWorkspaceCandidateDisabled(expected.Name, expected, reviewedCheckName)
			if err == nil {
				if got != expected {
					t.Errorf("wrong winner report %+v", got)
				}
				wins.Add(1)
			} else if got != (ReviewedSkillPackage{}) {
				t.Error("failed competing call returned report")
			}
		}()
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("native store concurrent published %d times", wins.Load())
	}
	cold, enabled, err := store.ReadReviewedInstalled(expected.Name)
	if err != nil || enabled || cold != expected {
		t.Fatalf("cold single winner not disabled %+v enabled=%v err=%v", cold, enabled, err)
	}
	_, _, root2, expected2 := reviewedCandidateInstallFixture(t)
	target := filepath.Join(root2, expected2.Name)
	reviewedCandidateMust(t, os.MkdirAll(target, 0700))
	before, err := os.Lstat(target)
	reviewedCandidateMust(t, err)
	store2 := reviewedTestStore(t, root2, testPackageView)
	got, err := store2.InstallReviewedWorkspaceCandidateDisabled(expected2.Name, expected2, reviewedCheckName)
	if err == nil || got != (ReviewedSkillPackage{}) {
		t.Fatal("preexisting target accepted")
	}
	after, err := os.Lstat(target)
	reviewedCandidateMust(t, err)
	children, err := os.ReadDir(target)
	reviewedCandidateMust(t, err)
	if !os.SameFile(before, after) || len(children) != 0 {
		t.Fatal("preexisting empty directory overwritten")
	}
}

func TestInstallReviewedWorkspaceCandidatePostPublishUnknownCold(t *testing.T) {
	_, _, root, expected := reviewedCandidateInstallFixture(t)
	published := filepath.Join(root, expected.Name)
	var observed os.FileInfo
	store := reviewedTestStore(t, root, func(path string) (PackageView, error) {
		if path == published {
			var e error
			observed, e = os.Lstat(published)
			reviewedCandidateMust(t, e)
			marker, e := os.Lstat(filepath.Join(published, skillDisabledFile))
			reviewedCandidateMust(t, e)
			if marker.Size() != 0 || !marker.Mode().IsRegular() {
				t.Fatal("publication must already have disabled marker")
			}
			return nil, fmt.Errorf("synthetic failure after actual published marker")
		}
		return testPackageView(path)
	})
	report, err := store.InstallReviewedWorkspaceCandidateDisabled(expected.Name, expected, reviewedCheckName)
	if !errors.Is(err, ErrReviewedSkillInstallUnconfirmed) || report != (ReviewedSkillPackage{}) || observed == nil {
		t.Fatalf("post-publication fault looked like confirmed install/absence %+v %v", report, err)
	}
	coldStore := reviewedTestStore(t, root, testPackageView)
	current, enabled, err := coldStore.ReadReviewedInstalled(expected.Name)
	if err != nil || enabled || current != expected {
		t.Fatalf("actual cold package after lost response not exact disabled %+v enabled=%v err=%v", current, enabled, err)
	}
	if report, err := coldStore.InstallReviewedWorkspaceCandidateDisabled(expected.Name, expected, reviewedCheckName); err == nil || report != (ReviewedSkillPackage{}) {
		t.Fatal("unknown attempt replay overwrote target")
	}
	after, err := os.Lstat(published)
	reviewedCandidateMust(t, err)
	if !os.SameFile(observed, after) {
		t.Fatal("published inode changed on replay")
	}
}
