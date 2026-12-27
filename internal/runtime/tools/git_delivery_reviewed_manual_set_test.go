//go:build darwin || linux

package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/fxbin/yifold/internal/runtime/lock"
)

const reviewedCompanionFixtureName = "companion-skill"
const reviewedCompanionFixtureBody = "---\nname: companion-skill\ndescription: Another isolated fixture\ndisable-model-invocation: true\nuser-invocable: true\n---\nNot selected for this task.\n"

func reviewedCompanionFixture(t *testing.T, f reviewedManualGitFixture, enabled bool) ReviewedManualGitCompanion {
	t.Helper()
	pkg := f.path(".agent", "skills", reviewedCompanionFixtureName)
	reviewedManualGitMust(t, os.Mkdir(pkg, 0700))
	reviewedManualGitWrite(t, filepath.Join(pkg, "SKILL.md"), reviewedCompanionFixtureBody, 0600)
	if !enabled {
		reviewedManualGitWrite(t, filepath.Join(pkg, reviewedManualGitSetMarker), "", 0600)
	}
	return ReviewedManualGitCompanion{Name: reviewedCompanionFixtureName, SkillSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(reviewedCompanionFixtureBody))),
		Bytes: int64(len(reviewedCompanionFixtureBody)), Enabled: enabled}
}

func reviewedManualGitSetReject(t *testing.T, f reviewedManualGitFixture, companions []ReviewedManualGitCompanion) {
	t.Helper()
	got, observation, err := f.ws.CheckGitDeliveryWithReviewedManualSkills(context.Background(), f.head, f.selection, companions)
	if err == nil || got != (LocalGitDelivery{}) || observation.Same(observation) {
		t.Fatalf("expected no explicit set proof, got=%+v observation-valid=%t err=%v", got, observation.Same(observation), err)
	}
}

func TestReviewedManualGitSetDeliveryExactFixture(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("companion-enabled-%t", enabled), func(t *testing.T) {
			ctx := context.Background()
			f := newReviewedManualGitFixture(t, "")
			old, _, err := f.check()
			reviewedManualGitMust(t, err)
			if old.Projection != "reviewed_manual_skill_v1" || old.ManagedSkillCount != 0 || old.ManagedSkillSetDigest != "" {
				t.Fatal("old single-package receipt changed", old)
			}
			c := reviewedCompanionFixture(t, f, enabled)
			companions := []ReviewedManualGitCompanion{c}
			// Existing actual physical proof refuses even this valid additional layout.
			f.reject(t)
			if got, err := f.ws.CheckGitDelivery(ctx, f.head); err == nil || got != (LocalGitDelivery{}) {
				t.Fatal("ordinary path widened", got, err)
			}
			if got, err := f.ws.CheckProjectedGitDelivery(ctx, f.head, f.parent); err == nil || got != (LocalGitDelivery{}) {
				t.Fatal("old projected path widened", got, err)
			}
			pkg := f.path(".agent", "skills", c.Name)
			paths := []string{f.path(".git", "index"), f.lock(), f.skill(), filepath.Join(pkg, "SKILL.md")}
			if !enabled {
				paths = append(paths, filepath.Join(pkg, reviewedManualGitSetMarker))
			}
			type sample struct {
				raw  []byte
				info os.FileInfo
			}
			before := make([]sample, len(paths))
			for i, p := range paths {
				raw, err := os.ReadFile(p)
				reviewedManualGitMust(t, err)
				info, err := os.Lstat(p)
				reviewedManualGitMust(t, err)
				before[i] = sample{raw, info}
			}
			got, a, err := f.ws.CheckGitDeliveryWithReviewedManualSkills(ctx, f.head, f.selection, companions)
			reviewedManualGitMust(t, err)
			second, b, err := f.ws.CheckGitDeliveryWithReviewedManualSkills(ctx, f.head, f.selection, companions)
			reviewedManualGitMust(t, err)
			expected, err := ReviewedManualGitSetDigest(f.selection, companions)
			reviewedManualGitMust(t, err)
			if got != second || !a.Same(b) || got.Projection != "reviewed_manual_skills_v2" ||
				got.ManagedSkillSetDigest != expected || got.ManagedSkillCount != 2 || got.Omitted != 0 {
				t.Fatal("explicit set proof mismatch", got, second)
			}
			if got.Head != old.Head || got.Tree != old.Tree || got.Parent != old.Parent || got.Observation != old.Observation ||
				got.Bytes != old.Bytes || got.Files != old.Files || got.Omitted != old.Omitted {
				t.Fatal("management package changed ordinary Git evidence", got, old)
			}
			workspaceInfo, err := os.Lstat(f.ws.Root)
			reviewedManualGitMust(t, err)
			selectedInfo, err := os.Lstat(filepath.Dir(f.skill()))
			reviewedManualGitMust(t, err)
			companionInfo, err := os.Lstat(pkg)
			reviewedManualGitMust(t, err)
			if !a.MatchesWorkspacePackage(f.selection.Name, workspaceInfo, selectedInfo) || !a.MatchesWorkspacePackage(c.Name, workspaceInfo, companionInfo) ||
				a.MatchesWorkspacePackage(c.Name, workspaceInfo, selectedInfo) || a.MatchesWorkspacePackage("other", workspaceInfo, companionInfo) ||
				a.MatchesWorkspacePackage(c.Name, nil, companionInfo) || (ReviewedManualGitSetObservation{}).MatchesWorkspacePackage(c.Name, workspaceInfo, companionInfo) {
				t.Fatal("set physical observations failed exact name/matching")
			}
			for i, p := range paths {
				raw, err := os.ReadFile(p)
				reviewedManualGitMust(t, err)
				info, err := os.Lstat(p)
				reviewedManualGitMust(t, err)
				if !bytes.Equal(raw, before[i].raw) || !reviewedManualGitSame(info, before[i].info) {
					t.Fatal("read-only set proof wrote candidate state", p)
				}
			}
			t.Logf("old v1 rejects real two-package layout; explicit v2 count=%d enabled-companion=%t managed-digest=%s files=%d bytes=%d Git and all management file identities unchanged",
				got.ManagedSkillCount, enabled, got.ManagedSkillSetDigest, got.Files, got.Bytes)
		})
	}
}

func TestReviewedManualGitSetRejectsUnknownAndDrift(t *testing.T) {
	type mutate func(*testing.T, reviewedManualGitFixture, *ReviewedManualGitCompanion)
	for name, change := range map[string]mutate{
		"same-size-companion": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) {
			reviewedManualGitWrite(t, f.path(".agent", "skills", c.Name, "SKILL.md"), strings.Replace(reviewedCompanionFixtureBody, "Another", "Changed", 1), 0600)
		},
		"companion-mode": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) {
			reviewedManualGitMust(t, os.Chmod(f.path(".agent", "skills", c.Name, "SKILL.md"), 0700))
		},
		"unexpected-disabled": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) {
			reviewedManualGitWrite(t, f.path(".agent", "skills", c.Name, reviewedManualGitSetMarker), "", 0600)
		},
		"missing-disabled": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) { c.Enabled = false },
		"nonempty-disabled": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) {
			c.Enabled = false
			reviewedManualGitWrite(t, f.path(".agent", "skills", c.Name, reviewedManualGitSetMarker), "unexpected", 0600)
		},
		"unexpected-other-package": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) {
			pkg := f.path(".agent", "skills", "unselected")
			reviewedManualGitMust(t, os.Mkdir(pkg, 0700))
			reviewedManualGitMust(t, syscall.Mkfifo(filepath.Join(pkg, "SKILL.md"), 0600))
		},
		"extra-resource": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) {
			reviewedManualGitWrite(t, f.path(".agent", "skills", c.Name, "other.txt"), "extra", 0600)
		},
		"config": func(t *testing.T, f reviewedManualGitFixture, _ *ReviewedManualGitCompanion) {
			reviewedManualGitWrite(t, f.path(".agent", "config.yaml"), "extra", 0600)
		},
		"selected-disabled": func(t *testing.T, f reviewedManualGitFixture, _ *ReviewedManualGitCompanion) {
			reviewedManualGitWrite(t, filepath.Join(filepath.Dir(f.skill()), reviewedManualGitSetMarker), "", 0600)
		},
		"alias-companion": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) {
			orig := f.path(".agent", "skills", c.Name)
			saved := f.path(".agent", "skills", "rename-tmp")
			reviewedManualGitMust(t, os.Rename(orig, saved))
			reviewedManualGitMust(t, os.Rename(saved, f.path(".agent", "skills", strings.ToUpper(c.Name))))
		},
		"linked-companion": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) {
			orig := f.path(".agent", "skills", c.Name)
			out := filepath.Join(t.TempDir(), "outside")
			reviewedManualGitMust(t, os.Rename(orig, out))
			reviewedManualGitMust(t, os.Symlink(out, orig))
		},
		"hardlink-companion-body": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) {
			reviewedManualGitMust(t, os.Link(f.path(".agent", "skills", c.Name, "SKILL.md"), filepath.Join(t.TempDir(), "alias")))
		},
		"fifo-companion-body": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) {
			p := f.path(".agent", "skills", c.Name, "SKILL.md")
			reviewedManualGitMust(t, os.Remove(p))
			reviewedManualGitMust(t, syscall.Mkfifo(p, 0600))
		},
		"linked-marker": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) {
			c.Enabled = false
			target := filepath.Join(t.TempDir(), "empty")
			reviewedManualGitWrite(t, target, "", 0600)
			reviewedManualGitMust(t, os.Symlink(target, f.path(".agent", "skills", c.Name, reviewedManualGitSetMarker)))
		},
		"staged-managed": func(t *testing.T, f reviewedManualGitFixture, c *ReviewedManualGitCompanion) {
			reviewedManualGitFixtureRun(t, f.ws.Root, "add", "-f", filepath.ToSlash(".agent/skills/"+c.Name+"/SKILL.md"))
		},
		"missing-lock": func(t *testing.T, f reviewedManualGitFixture, _ *ReviewedManualGitCompanion) {
			reviewedManualGitMust(t, os.Remove(f.lock()))
		},
		"dirty-code": func(t *testing.T, f reviewedManualGitFixture, _ *ReviewedManualGitCompanion) {
			reviewedManualGitWrite(t, f.path("source.txt"), "dirty\n", 0600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReviewedManualGitFixture(t, "")
			c := reviewedCompanionFixture(t, f, true)
			change(t, f, &c)
			before, err := os.ReadFile(f.path(".git", "index"))
			reviewedManualGitMust(t, err)
			reviewedManualGitSetReject(t, f, []ReviewedManualGitCompanion{c})
			after, err := os.ReadFile(f.path(".git", "index"))
			reviewedManualGitMust(t, err)
			if !bytes.Equal(before, after) {
				t.Fatal("refusal modified Git index")
			}
			if name == "missing-lock" {
				if _, err := os.Lstat(f.lock()); !os.IsNotExist(err) {
					t.Fatal("missing lock created", err)
				}
			}
		})
	}
}

func TestReviewedManualGitSetRejectsTrackingAndHeldLock(t *testing.T) {
	for _, parent := range []string{".agent", ".AGENT"} {
		t.Run("parent-"+parent, func(t *testing.T) {
			f := newReviewedManualGitFixture(t, parent)
			c := reviewedCompanionFixture(t, f, false)
			reviewedManualGitSetReject(t, f, []ReviewedManualGitCompanion{c})
		})
	}
	t.Run("candidate", func(t *testing.T) {
		f := newReviewedManualGitFixture(t, "")
		c := reviewedCompanionFixture(t, f, true)
		reviewedManualGitFixtureRun(t, f.ws.Root, "add", "-f", ".agent")
		reviewedManualGitFixtureRun(t, f.ws.Root, "commit", "-qm", "managed prohibited")
		f.head = reviewedManualGitFixtureRun(t, f.ws.Root, "rev-parse", "HEAD")
		reviewedManualGitSetReject(t, f, []ReviewedManualGitCompanion{c})
	})
	t.Run("held-lock", func(t *testing.T) {
		f := newReviewedManualGitFixture(t, "")
		c := reviewedCompanionFixture(t, f, false)
		held, err := lock.AcquireExisting(f.lock())
		reviewedManualGitMust(t, err)
		defer held.Release()
		reviewedManualGitSetReject(t, f, []ReviewedManualGitCompanion{c})
	})
}

func TestReviewedManualGitSetPinsAllPhysicalSamples(t *testing.T) {
	f := newReviewedManualGitFixture(t, "")
	c := reviewedCompanionFixture(t, f, false)
	companions := []ReviewedManualGitCompanion{c}
	ctx := context.Background()
	_, first, err := f.ws.CheckGitDeliveryWithReviewedManualSkills(ctx, f.head, f.selection, companions)
	reviewedManualGitMust(t, err)
	pkg := f.path(".agent", "skills", c.Name)
	p := filepath.Join(pkg, reviewedManualGitSetMarker)
	reviewedManualGitMust(t, os.Rename(p, filepath.Join(t.TempDir(), "saved-marker")))
	reviewedManualGitWrite(t, p, "", 0600)
	_, second, err := f.ws.CheckGitDeliveryWithReviewedManualSkills(ctx, f.head, f.selection, companions)
	reviewedManualGitMust(t, err)
	if first.Same(second) || second.Same(first) || (ReviewedManualGitSetObservation{}).Same(ReviewedManualGitSetObservation{}) {
		t.Fatal("marker identity replacement appeared same")
	}
	root, err := os.OpenRoot(f.ws.Root)
	reviewedManualGitMust(t, err)
	defer root.Close()
	digest, err := ReviewedManualGitSetDigest(f.selection, companions)
	reviewedManualGitMust(t, err)
	g, err := openReviewedManualGitSetGuard(f.ws.Root, root, f.selection, companions, digest)
	reviewedManualGitMust(t, err)
	defer g.close()
	saved := filepath.Join(t.TempDir(), "saved-package")
	reviewedManualGitMust(t, os.Rename(pkg, saved))
	reviewedManualGitMust(t, os.Mkdir(pkg, 0700))
	reviewedManualGitWrite(t, filepath.Join(pkg, "SKILL.md"), reviewedCompanionFixtureBody, 0600)
	reviewedManualGitWrite(t, filepath.Join(pkg, reviewedManualGitSetMarker), "", 0600)
	if g.verify() == nil {
		t.Fatal("same-content companion package replacement passed original pinned guard")
	}
}

func TestReviewedManualGitSetDigestExactSelectionAndBound(t *testing.T) {
	f := newReviewedManualGitFixture(t, "")
	first := reviewedCompanionFixture(t, f, true)
	selection := f.selection
	valid, err := ReviewedManualGitSetDigest(selection, []ReviewedManualGitCompanion{first})
	reviewedManualGitMust(t, err)
	swapped, err := ReviewedManualGitSetDigest(ReviewedManualGitSelection{Name: first.Name, SkillSHA256: first.SkillSHA256, Bytes: first.Bytes},
		[]ReviewedManualGitCompanion{{Name: selection.Name, SkillSHA256: selection.SkillSHA256, Bytes: selection.Bytes, Enabled: true}})
	reviewedManualGitMust(t, err)
	if swapped == valid {
		t.Fatal("same set with different selected identity was not bound")
	}
	second := first
	second.Name = "other-companion"
	for _, cases := range [][]ReviewedManualGitCompanion{
		nil,
		{first, first},
		{second, first},
		{{Name: selection.Name, SkillSHA256: selection.SkillSHA256, Bytes: selection.Bytes, Enabled: true}},
		{{Name: "../bad", SkillSHA256: first.SkillSHA256, Bytes: first.Bytes, Enabled: true}},
		{{Name: first.Name, SkillSHA256: "sha256:" + strings.Repeat("0", 64), Bytes: first.Bytes, Enabled: true}},
		{{Name: first.Name, SkillSHA256: first.SkillSHA256, Bytes: 0, Enabled: true}},
		{{Name: first.Name, SkillSHA256: first.SkillSHA256, Bytes: 65537, Enabled: true}},
		{first, second, second, second, second, second, second, second},
	} {
		if got, err := ReviewedManualGitSetDigest(selection, cases); err == nil || got != "" {
			t.Fatal("invalid explicit set digest returned")
		}
		reviewedManualGitSetReject(t, f, cases)
	}
	max := make([]ReviewedManualGitCompanion, 7)
	for i := range max {
		max[i] = first
		max[i].Name = fmt.Sprintf("extra-%d", i)
	}
	if got, err := ReviewedManualGitSetDigest(selection, max); err != nil || got == "" {
		t.Fatal("maximum bounded set denied", err)
	}
	first.Enabled = false
	changed, err := ReviewedManualGitSetDigest(selection, []ReviewedManualGitCompanion{first})
	reviewedManualGitMust(t, err)
	if changed == valid {
		t.Fatal("marker state missing from exact set digest")
	}
	plain, err := NewWorkspace(f.ws.Root, nil, 0, 0, 0)
	reviewedManualGitMust(t, err)
	f.ws = plain
	reviewedManualGitSetReject(t, f, []ReviewedManualGitCompanion{first})
}
