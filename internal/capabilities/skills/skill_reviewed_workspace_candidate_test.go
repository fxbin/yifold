//go:build darwin || linux

package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
)

const reviewedCandidateTestName = "fixed-candidate"

func reviewedCandidateFixture(t *testing.T) (workspace string, info os.FileInfo, source string) {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(workspace, reviewedWorkspaceCandidateRoot)
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	source = writeTestSkill(t, parent, reviewedCandidateTestName, "", "explicit candidate body")
	if err := os.WriteFile(filepath.Join(source, "resource.txt"), []byte("alpha\n"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err = os.Lstat(workspace)
	if err != nil {
		t.Fatal(err)
	}
	return
}

func reviewedCandidateMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type reviewedCandidateObserveView struct {
	PackageView
	onResolve func(string) (string, string, error)
	reads     *atomic.Int32
}

func (v reviewedCandidateObserveView) Resolve(path string) (string, string, error) {
	if v.onResolve != nil {
		return v.onResolve(path)
	}
	return v.PackageView.Resolve(path)
}
func (v reviewedCandidateObserveView) ReadBoundedFile(path string, limit int64) ([]byte, error) {
	v.reads.Add(1)
	return nil, fmt.Errorf("unexpected view body read")
}

func TestReviewedWorkspaceSkillCandidateExactReadonly(t *testing.T) {
	workspace, info, source := reviewedCandidateFixture(t)
	want, err := ReviewSkillSource(source, testPackageView)
	reviewedCandidateMust(t, err)
	// 同级无效候选、外部目录别名及FIFO只作父元数据，不能扫描任何正文。
	parent := filepath.Dir(source)
	other := filepath.Join(parent, "unselected")
	reviewedCandidateMust(t, os.Mkdir(other, 0700))
	reviewedCandidateMust(t, syscall.Mkfifo(filepath.Join(other, "SKILL.md"), 0600))
	reviewedCandidateMust(t, os.Symlink(other, filepath.Join(parent, "alias")))
	reviewedCandidateMust(t, syscall.Mkfifo(filepath.Join(workspace, "unrelated"), 0600))
	original, err := os.ReadFile(filepath.Join(source, "resource.txt"))
	reviewedCandidateMust(t, err)
	modeBefore, err := os.Lstat(filepath.Join(source, "resource.txt"))
	reviewedCandidateMust(t, err)
	var calls, walked, reads atomic.Int32
	factory := func(path string) (PackageView, error) {
		calls.Add(1)
		if path != source {
			t.Fatalf("unexpected candidate root %q", path)
		}
		view, err := testPackageView(path)
		return reviewedCandidateObserveView{PackageView: view, reads: &reads, onResolve: func(relative string) (string, string, error) {
			if relative != "." {
				walked.Add(1)
			}
			return view.Resolve(relative)
		}}, err
	}
	got, err := ReviewWorkspaceSkillCandidate(workspace, info, reviewedCandidateTestName, factory)
	if err != nil || got != want || got.PackageFiles != 2 || got.PackageBytes <= 0 || calls.Load() != 1 || walked.Load() != 2 || reads.Load() != 0 {
		t.Fatalf("fixed exact review should equal old source digest using only pinned body reads: got=%+v want=%+v calls=%d walk=%d reads=%d err=%v", got, want, calls.Load(), walked.Load(), reads.Load(), err)
	}
	now, err := os.ReadFile(filepath.Join(source, "resource.txt"))
	reviewedCandidateMust(t, err)
	modeAfter, err := os.Lstat(filepath.Join(source, "resource.txt"))
	reviewedCandidateMust(t, err)
	if string(now) != string(original) || !os.SameFile(modeBefore, modeAfter) || modeBefore.Mode() != modeAfter.Mode() ||
		!modeBefore.ModTime().Equal(modeAfter.ModTime()) {
		t.Fatal("read-only changed original file")
	}
	if _, err := os.Lstat(filepath.Join(workspace, ".agent")); !os.IsNotExist(err) {
		t.Fatalf("review wrote management directory or lock: %v", err)
	}
	t.Logf("actual fixed candidate equals old portable digest %s, selected files=%d, sibling poison untouched", got.PackageDigest, got.PackageFiles)
}

func TestReviewedWorkspaceSkillCandidateRejectsUntrustedIdentity(t *testing.T) {
	for _, which := range []string{"missing-root", "missing-name", "wrong-case-root", "wrong-case-name", "symlink-root", "symlink-name", "wrong-workspace-identity", "hardlink-resource", "symlink-resource", "fifo-resource"} {
		t.Run(which, func(t *testing.T) {
			workspace, info, source := reviewedCandidateFixture(t)
			parent := filepath.Dir(source)
			switch which {
			case "missing-root":
				reviewedCandidateMust(t, os.Rename(parent, filepath.Join(workspace, "renamed")))
			case "missing-name":
				reviewedCandidateMust(t, os.Rename(source, filepath.Join(parent, "renamed")))
			case "wrong-case-root":
				reviewedCandidateMust(t, os.Rename(parent, filepath.Join(workspace, "renamed")))
				reviewedCandidateMust(t, os.Rename(filepath.Join(workspace, "renamed"), filepath.Join(workspace, "Candidate-Skill")))
			case "wrong-case-name":
				reviewedCandidateMust(t, os.Rename(source, filepath.Join(parent, "renamed")))
				reviewedCandidateMust(t, os.Rename(filepath.Join(parent, "renamed"), filepath.Join(parent, "Fixed-Candidate")))
			case "symlink-root":
				dest := filepath.Join(t.TempDir(), "outside")
				reviewedCandidateMust(t, os.Rename(parent, dest))
				reviewedCandidateMust(t, os.Symlink(dest, parent))
			case "symlink-name":
				dest := filepath.Join(t.TempDir(), "outside")
				reviewedCandidateMust(t, os.Rename(source, dest))
				reviewedCandidateMust(t, os.Symlink(dest, source))
			case "wrong-workspace-identity":
				var err error
				info, err = os.Lstat(t.TempDir())
				reviewedCandidateMust(t, err)
			case "hardlink-resource":
				reviewedCandidateMust(t, os.Link(filepath.Join(source, "resource.txt"), filepath.Join(t.TempDir(), "alias")))
			case "symlink-resource":
				target := filepath.Join(t.TempDir(), "outside.txt")
				reviewedCandidateMust(t, os.WriteFile(target, []byte("outside fixture"), 0600))
				reviewedCandidateMust(t, os.Remove(filepath.Join(source, "resource.txt")))
				reviewedCandidateMust(t, os.Symlink(target, filepath.Join(source, "resource.txt")))
			case "fifo-resource":
				reviewedCandidateMust(t, os.Remove(filepath.Join(source, "resource.txt")))
				reviewedCandidateMust(t, syscall.Mkfifo(filepath.Join(source, "resource.txt"), 0600))
			}
			calls := 0
			got, err := ReviewWorkspaceSkillCandidate(workspace, info, reviewedCandidateTestName, func(path string) (PackageView, error) { calls++; return testPackageView(path) })
			if err == nil || got != (ReviewedSkillPackage{}) {
				t.Fatalf("unsafe identity returned report %+v err=%v", got, err)
			}
			switch which {
			case "hardlink-resource", "symlink-resource", "fifo-resource":
				if calls != 1 {
					t.Fatalf("selected resource negative should reach pinned scan; calls=%d", calls)
				}
			default:
				if calls != 0 {
					t.Fatalf("outer identity should reject before opening view; calls=%d", calls)
				}
			}
			if _, e := os.Lstat(filepath.Join(workspace, ".agent")); !os.IsNotExist(e) {
				t.Fatalf("review wrote management directory: %v", e)
			}
		})
	}
	workspace, info, _ := reviewedCandidateFixture(t)
	for _, name := range []string{"../fixed-candidate", "Fixed-Candidate", "fixed-candidate/other", "fixed--candidate", ""} {
		if got, err := ReviewWorkspaceSkillCandidate(workspace, info, name, func(string) (PackageView, error) { t.Fatal("malformed name reached view"); return nil, nil }); err == nil || got != (ReviewedSkillPackage{}) {
			t.Fatal("malformed name accepted", name)
		}
	}
}

func TestReviewedWorkspaceSkillCandidateRejectsActualSwapBeforeWalk(t *testing.T) {
	for _, target := range []string{"parent-symlink", "candidate-new-inode", "workspace-new-inode"} {
		t.Run(target, func(t *testing.T) {
			workspace, info, source := reviewedCandidateFixture(t)
			foreign := filepath.Join(t.TempDir(), "outside")
			reviewedCandidateMust(t, os.Mkdir(foreign, 0700))
			writeTestSkill(t, foreign, reviewedCandidateTestName, "", "outside fixture")
			parent := filepath.Dir(source)
			var calls, walked, reads atomic.Int32
			got, err := ReviewWorkspaceSkillCandidate(workspace, info, reviewedCandidateTestName, func(path string) (PackageView, error) {
				calls.Add(1)
				view, e := testPackageView(path)
				if e != nil {
					t.Fatal(e)
				}
				switch target {
				case "parent-symlink":
					reviewedCandidateMust(t, os.Rename(parent, filepath.Join(workspace, "retained")))
					reviewedCandidateMust(t, os.Symlink(foreign, parent))
				case "candidate-new-inode":
					reviewedCandidateMust(t, os.Rename(source, filepath.Join(parent, "retained")))
					reviewedCandidateMust(t, os.Rename(filepath.Join(foreign, reviewedCandidateTestName), source))
				case "workspace-new-inode":
					// 准确同路径另一个工作区；旧 workspace 根句柄保持实际原inode。
					reviewedCandidateMust(t, os.Rename(workspace, workspace+"-retained"))
					t.Cleanup(func() { _ = os.RemoveAll(workspace + "-retained") })
					reviewedCandidateMust(t, os.Mkdir(workspace, 0700))
					reviewedCandidateMust(t, os.Rename(foreign, filepath.Join(workspace, reviewedWorkspaceCandidateRoot)))
				}
				// 模拟旧视图仍报告原逻辑路径；不能依赖视图单独证明 inode。
				return reviewedCandidateObserveView{PackageView: view, reads: &reads, onResolve: func(relative string) (string, string, error) {
					if relative != "." {
						walked.Add(1)
					}
					return filepath.Join(path, relative), relative, nil
				}}, nil
			})
			if err == nil || got != (ReviewedSkillPackage{}) || calls.Load() != 1 || walked.Load() != 0 || reads.Load() != 0 {
				t.Fatalf("replaced root reached walk/body view: report=%+v call=%d walk=%d body=%d err=%v", got, calls.Load(), walked.Load(), reads.Load(), err)
			}
			t.Log("actual directory replacement after initial pin rejected before first payload walk/resolve")
		})
	}
}

func TestReviewedWorkspaceSkillCandidateRejectsSwapDuringResolve(t *testing.T) {
	workspace, info, source := reviewedCandidateFixture(t)
	parent := filepath.Dir(source)
	foreign := filepath.Join(t.TempDir(), "outside")
	reviewedCandidateMust(t, os.Mkdir(foreign, 0700))
	writeTestSkill(t, foreign, reviewedCandidateTestName, "", "outside fixture")
	var walked, reads atomic.Int32
	got, err := ReviewWorkspaceSkillCandidate(workspace, info, reviewedCandidateTestName, func(path string) (PackageView, error) {
		view, e := testPackageView(path)
		if e != nil {
			t.Fatal(e)
		}
		return reviewedCandidateObserveView{PackageView: view, reads: &reads, onResolve: func(relative string) (string, string, error) {
			if relative == "." {
				return path, relative, nil
			}
			if walked.Add(1) == 1 {
				reviewedCandidateMust(t, os.Rename(parent, filepath.Join(workspace, "retained")))
				reviewedCandidateMust(t, os.Symlink(foreign, parent))
			}
			return filepath.Join(path, relative), relative, nil
		}}, nil
	})
	if err == nil || got != (ReviewedSkillPackage{}) || walked.Load() != 1 || reads.Load() != 0 {
		t.Fatalf("path swapped at first payload resolve but not stopped: got=%+v walk=%d reads=%d err=%v", got, walked.Load(), reads.Load(), err)
	}
}

func TestReviewedWorkspaceSkillCandidateParentEntryLimit(t *testing.T) {
	for _, kind := range []string{"workspace", "candidates"} {
		t.Run(kind, func(t *testing.T) {
			workspace, info, source := reviewedCandidateFixture(t)
			parent := workspace
			if kind == "candidates" {
				parent = filepath.Dir(source)
			}
			// 每一级含唯一目标，总计1024允许；不读取其余名称指向的内容。
			for i := 0; i < SkillMaxPackageEntries-1; i++ {
				reviewedCandidateMust(t, os.Mkdir(filepath.Join(parent, fmt.Sprintf("extra-%04d", i)), 0700))
			}
			if got, err := ReviewWorkspaceSkillCandidate(workspace, info, reviewedCandidateTestName, testPackageView); err != nil || got.PackageFiles != 2 {
				t.Fatalf("exact parent bound rejected %+v %v", got, err)
			}
			reviewedCandidateMust(t, os.Mkdir(filepath.Join(parent, "over-bound"), 0700))
			if got, err := ReviewWorkspaceSkillCandidate(workspace, info, reviewedCandidateTestName, func(string) (PackageView, error) { t.Fatal("overbound parent reached payload view"); return nil, nil }); err == nil || got != (ReviewedSkillPackage{}) {
				t.Fatal("overbound parent success")
			}
		})
	}
}
