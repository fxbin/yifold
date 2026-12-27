//go:build darwin || linux

package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/fxbin/yifold/internal/runtime/lock"
)

const reviewedManualGitFixtureName = "fixture-manual"
const reviewedManualGitFixtureSkill = "---\nname: fixture-manual\ndescription: Local fixture\ndisable-model-invocation: true\nuser-invocable: true\n---\nUse only the reviewed local operation.\n"

type reviewedManualGitFixture struct {
	ws           Workspace
	head, parent string
	selection    ReviewedManualGitSelection
}

func (f reviewedManualGitFixture) path(parts ...string) string {
	return filepath.Join(append([]string{f.ws.Root}, parts...)...)
}
func (f reviewedManualGitFixture) skill() string {
	return f.path(".agent", "skills", reviewedManualGitFixtureName, "SKILL.md")
}
func (f reviewedManualGitFixture) lock() string {
	return f.path(".agent", "skills", reviewedManualGitLockName)
}

func reviewedManualGitFixtureRun(t *testing.T, path string, args ...string) string {
	t.Helper()
	cmd := exec.Command("/usr/bin/git", append([]string{"-c", "user.name=Fixture", "-c", "user.email=local@example.invalid", "-c", "core.hooksPath=/dev/null", "-c", "diff.autoRefreshIndex=false"}, args...)...)
	cmd.Dir = path
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

func reviewedManualGitWrite(t *testing.T, path string, data string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}
func reviewedManualGitMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newReviewedManualGitFixture(t *testing.T, parentManaged string) reviewedManualGitFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	reviewedManualGitMust(t, err)
	ws, err := NewWorkspace(root, nil, 0, 0, 0)
	reviewedManualGitMust(t, err)
	f := reviewedManualGitFixture{ws: ws.ObservationView(nil), selection: ReviewedManualGitSelection{Name: reviewedManualGitFixtureName, SkillSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(reviewedManualGitFixtureSkill))), Bytes: int64(len(reviewedManualGitFixtureSkill))}}
	git := func(args ...string) string { return reviewedManualGitFixtureRun(t, root, args...) }
	git("init", "-q", "-b", "main")
	reviewedManualGitWrite(t, f.path("source.txt"), "old\n", 0600)
	git("add", "source.txt")
	if parentManaged != "" {
		reviewedManualGitMust(t, os.Mkdir(f.path(parentManaged), 0700))
		reviewedManualGitWrite(t, f.path(parentManaged, "retired.txt"), "parent managed material\n", 0600)
		git("add", parentManaged)
	}
	git("commit", "-qm", "parent")
	f.parent = git("rev-parse", "HEAD")
	if parentManaged != "" {
		git("rm", "-r", parentManaged)
	}
	reviewedManualGitWrite(t, f.path("source.txt"), "new\n", 0600)
	git("add", "source.txt")
	git("commit", "-qm", "candidate")
	f.head = git("rev-parse", "HEAD")
	reviewedManualGitMust(t, os.MkdirAll(filepath.Dir(f.skill()), 0700))
	reviewedManualGitWrite(t, f.lock(), "", 0600)
	reviewedManualGitWrite(t, f.skill(), reviewedManualGitFixtureSkill, 0600)
	return f
}

func (f reviewedManualGitFixture) check() (LocalGitDelivery, ReviewedManualGitObservation, error) {
	return f.ws.CheckGitDeliveryWithReviewedManualSkill(context.Background(), f.head, f.selection)
}

func (f reviewedManualGitFixture) reject(t *testing.T) {
	t.Helper()
	a, b, err := f.check()
	if err == nil || a != (LocalGitDelivery{}) || b.Same(b) {
		t.Fatalf("expected no delivery proof, got %+v, observed=%v error=%v", a, b.Same(b), err)
	}
}

func TestReviewedManualGitDeliveryExactFixture(t *testing.T) {
	f := newReviewedManualGitFixture(t, "")
	ctx := context.Background()
	if candidate, err := f.ws.CheckGitDelivery(ctx, f.head); err == nil || candidate != (LocalGitDelivery{}) {
		t.Fatalf("old generic path must reject actual managed layout: %+v %v", candidate, err)
	}
	if candidate, err := f.ws.CheckProjectedGitDelivery(ctx, f.head, f.parent); err == nil || candidate != (LocalGitDelivery{}) {
		t.Fatalf("projected path must reject: %+v %v", candidate, err)
	}
	// 兼容旧已存在的同用户普通非组写祖先；发布包本身仍私有0700。
	reviewedManualGitMust(t, os.Chmod(f.path(".agent"), 0755))
	reviewedManualGitMust(t, os.Chmod(f.path(".agent", "skills"), 0755))
	indexBefore, err := os.ReadFile(f.path(".git", "index"))
	reviewedManualGitMust(t, err)
	modeBefore, err := os.Lstat(f.skill())
	reviewedManualGitMust(t, err)
	expected, err := f.ws.Observation()
	reviewedManualGitMust(t, err)
	a, first, err := f.check()
	reviewedManualGitMust(t, err)
	b, second, err := f.check()
	reviewedManualGitMust(t, err)
	if a != b || !first.Same(second) || a.Head != f.head || a.Parent != f.parent || a.Observation != expected || a.Projection != "reviewed_manual_skill_v1" || a.Omitted != 0 || a.Files != 1 || a.Bytes != 4 || a.Tree != reviewedManualGitFixtureRun(t, f.ws.Root, "rev-parse", "HEAD^{tree}") {
		t.Fatalf("wrong exact local candidate %+v vs %+v (expected observation %q)", a, b, expected)
	}
	indexAfter, err := os.ReadFile(f.path(".git", "index"))
	reviewedManualGitMust(t, err)
	body, err := os.ReadFile(f.skill())
	reviewedManualGitMust(t, err)
	modeAfter, err := os.Lstat(f.skill())
	reviewedManualGitMust(t, err)
	if !bytes.Equal(indexBefore, indexAfter) || string(body) != reviewedManualGitFixtureSkill || !reviewedManualGitSame(modeBefore, modeAfter) || reviewedManualGitFixtureRun(t, f.ws.Root, "rev-parse", "HEAD") != f.head {
		t.Fatal("read-only delivery wrote fixture state")
	}
	// 去掉本机管理目录后普通路径保持原合同，专属入口不当作空目录成功。
	reviewedManualGitMust(t, os.RemoveAll(f.path(".agent")))
	ordinary, err := f.ws.CheckGitDelivery(ctx, f.head)
	reviewedManualGitMust(t, err)
	if ordinary.Projection != "" || ordinary.Observation != a.Observation || ordinary.Tree != a.Tree || ordinary.Files != a.Files {
		t.Fatalf("ordinary changed: %+v", ordinary)
	}
	f.reject(t)
	t.Logf("old ordinary and projected reject managed layout; specialized exact candidate head=%s files=%d bytes=%d; index/skill/HEAD unchanged", a.Head, a.Files, a.Bytes)
}

func TestReviewedManualGitDeliveryRejectsExtrasAndUnsafeIdentity(t *testing.T) {
	cases := map[string]func(*testing.T, reviewedManualGitFixture){
		"config": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitWrite(t, f.path(".agent", "config.yaml"), "synthetic forbidden auxiliary material", 0600)
		},
		"other-package": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitMust(t, os.Mkdir(f.path(".agent", "skills", "other"), 0700))
		},
		"extra-resource": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitWrite(t, f.path(".agent", "skills", f.selection.Name, "resource.txt"), "extra", 0600)
		},
		"disabled": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitWrite(t, f.path(".agent", "skills", f.selection.Name, ".yifold-disabled"), "", 0600)
		},
		"wrong-case-root": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitMust(t, os.Rename(f.path(".agent"), f.path("old-agent")))
			reviewedManualGitMust(t, os.Rename(f.path("old-agent"), f.path(".AGENT")))
		},
		"wrong-case-skill": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitMust(t, os.Rename(f.skill(), filepath.Join(filepath.Dir(f.skill()), "old")))
			reviewedManualGitMust(t, os.Rename(filepath.Join(filepath.Dir(f.skill()), "old"), filepath.Join(filepath.Dir(f.skill()), "skill.md")))
		},
		"mode":        func(t *testing.T, f reviewedManualGitFixture) { reviewedManualGitMust(t, os.Chmod(f.skill(), 0700)) },
		"public-mode": func(t *testing.T, f reviewedManualGitFixture) { reviewedManualGitMust(t, os.Chmod(f.skill(), 0644)) },
		"writable-agent": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitMust(t, os.Chmod(f.path(".agent"), 0777))
		},
		"writable-skills": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitMust(t, os.Chmod(f.path(".agent", "skills"), 0777))
		},
		"package-mode": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitMust(t, os.Chmod(filepath.Dir(f.skill()), 0755))
		},
		"bytes-same-size": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitWrite(t, f.skill(), strings.Replace(reviewedManualGitFixtureSkill, "Local", "Other", 1), 0600)
		},
		"nonempty-lock": func(t *testing.T, f reviewedManualGitFixture) { reviewedManualGitWrite(t, f.lock(), "x", 0600) },
		"missing-lock":  func(t *testing.T, f reviewedManualGitFixture) { reviewedManualGitMust(t, os.Remove(f.lock())) },
		"hardlink-skill": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitMust(t, os.Link(f.skill(), filepath.Join(t.TempDir(), "alias")))
		},
		"hardlink-lock": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitMust(t, os.Link(f.lock(), filepath.Join(t.TempDir(), "alias")))
		},
		"symlink-skill": func(t *testing.T, f reviewedManualGitFixture) {
			target := filepath.Join(t.TempDir(), "alias")
			reviewedManualGitMust(t, os.Rename(f.skill(), target))
			reviewedManualGitMust(t, os.Symlink(target, f.skill()))
		},
		"symlink-agent": func(t *testing.T, f reviewedManualGitFixture) {
			target := filepath.Join(t.TempDir(), "alias")
			reviewedManualGitMust(t, os.Rename(f.path(".agent"), target))
			reviewedManualGitMust(t, os.Symlink(target, f.path(".agent")))
		},
		"fifo-skill": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitMust(t, os.Remove(f.skill()))
			reviewedManualGitMust(t, syscall.Mkfifo(f.skill(), 0600))
		},
		"fifo-lock": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitMust(t, os.Remove(f.lock()))
			reviewedManualGitMust(t, syscall.Mkfifo(f.lock(), 0600))
		},
		"dirty-code": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitWrite(t, f.path("source.txt"), "different\n", 0600)
		},
		"untracked-root": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitWrite(t, f.path("not-reviewed.txt"), "extra", 0600)
		},
		"staged-managed": func(t *testing.T, f reviewedManualGitFixture) {
			reviewedManualGitFixtureRun(t, f.ws.Root, "add", "-f", filepath.ToSlash(".agent/skills/"+f.selection.Name+"/SKILL.md"))
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newReviewedManualGitFixture(t, "")
			mutate(t, f)
			indexBefore, err := os.ReadFile(f.path(".git", "index"))
			reviewedManualGitMust(t, err)
			f.reject(t)
			indexAfter, err := os.ReadFile(f.path(".git", "index"))
			reviewedManualGitMust(t, err)
			if !bytes.Equal(indexBefore, indexAfter) {
				t.Fatal("rejection modified index")
			}
			if name == "missing-lock" {
				if _, err := os.Lstat(f.lock()); !os.IsNotExist(err) {
					t.Fatalf("missing lock created %v", err)
				}
			}
		})
	}
}

func TestReviewedManualGitDeliveryRejectsCandidateAndParentTracked(t *testing.T) {
	for _, parentName := range []string{".agent", ".AGENT"} {
		t.Run("parent-"+parentName, func(t *testing.T) { f := newReviewedManualGitFixture(t, parentName); f.reject(t) })
	}
	t.Run("candidate", func(t *testing.T) {
		f := newReviewedManualGitFixture(t, "")
		reviewedManualGitFixtureRun(t, f.ws.Root, "add", "-f", ".agent")
		reviewedManualGitFixtureRun(t, f.ws.Root, "commit", "-qm", "managed prohibited")
		f.head = reviewedManualGitFixtureRun(t, f.ws.Root, "rev-parse", "HEAD")
		f.reject(t)
	})
}

func TestReviewedManualGitDeliveryExistingLockAndPhysicalObservation(t *testing.T) {
	f := newReviewedManualGitFixture(t, "")
	held, err := lock.AcquireExisting(f.lock())
	reviewedManualGitMust(t, err)
	f.reject(t)
	reviewedManualGitMust(t, held.Release())
	_, first, err := f.check()
	reviewedManualGitMust(t, err)
	workspaceInfo, err := os.Lstat(f.ws.Root)
	reviewedManualGitMust(t, err)
	packageInfo, err := os.Lstat(filepath.Dir(f.skill()))
	reviewedManualGitMust(t, err)
	foreignInfo, err := os.Lstat(t.TempDir())
	reviewedManualGitMust(t, err)
	if !first.MatchesWorkspacePackage(workspaceInfo, packageInfo) ||
		first.MatchesWorkspacePackage(foreignInfo, packageInfo) ||
		first.MatchesWorkspacePackage(workspaceInfo, foreignInfo) ||
		first.MatchesWorkspacePackage(nil, packageInfo) ||
		(ReviewedManualGitObservation{}).MatchesWorkspacePackage(workspaceInfo, packageInfo) {
		t.Fatal("physical sample did not match exactly the original workspace and package")
	}
	// 同名字节与权限相同，但换了 inode；两次独立有效采样不能假装同一观察。
	original := f.skill()
	saved := filepath.Join(t.TempDir(), "original")
	reviewedManualGitMust(t, os.Rename(original, saved))
	reviewedManualGitWrite(t, original, reviewedManualGitFixtureSkill, 0600)
	_, second, err := f.check()
	reviewedManualGitMust(t, err)
	if first.Same(second) || second.Same(first) || (ReviewedManualGitObservation{}).Same(ReviewedManualGitObservation{}) {
		t.Fatal("same bytes replacement not a same physical observation")
	}
	// 已经固定原目录和锁后替换原包，真实核验必须失败。
	root, err := os.OpenRoot(f.ws.Root)
	reviewedManualGitMust(t, err)
	defer root.Close()
	g, err := openReviewedManualGitGuard(f.ws.Root, root, f.selection)
	reviewedManualGitMust(t, err)
	defer g.close()
	pkg := filepath.Dir(f.skill())
	reviewedManualGitMust(t, os.Rename(pkg, filepath.Join(t.TempDir(), "saved-package")))
	reviewedManualGitMust(t, os.Mkdir(pkg, 0700))
	reviewedManualGitWrite(t, f.skill(), reviewedManualGitFixtureSkill, 0600)
	if g.verify() == nil {
		t.Fatal("replaced package verified under old pin")
	}
}

func TestReviewedManualGitDeliveryRejectsWrongSelectionAndWorkspaceView(t *testing.T) {
	f := newReviewedManualGitFixture(t, "")
	for _, mutate := range []func(*ReviewedManualGitSelection){
		func(s *ReviewedManualGitSelection) { s.Name = "other" },
		func(s *ReviewedManualGitSelection) { s.Name = "../fixture-manual" },
		func(s *ReviewedManualGitSelection) { s.SkillSHA256 = "sha256:" + strings.Repeat("a", 64) },
		func(s *ReviewedManualGitSelection) { s.Bytes++ },
		func(s *ReviewedManualGitSelection) { s.Bytes = 1 << 20 },
	} {
		bad := f
		mutate(&bad.selection)
		bad.reject(t)
	}
	plain, err := NewWorkspace(f.ws.Root, nil, 0, 0, 0)
	reviewedManualGitMust(t, err)
	f.ws = plain
	f.reject(t)
}
