//go:build darwin || linux

package skills

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallReviewedWorkspaceCandidateFromDistinctPhysicalSource(t *testing.T) {
	workspace, info, source := reviewedCandidateFixture(t)
	expected, e := ReviewWorkspaceSkillCandidate(workspace, info, reviewedCandidateTestName, testPackageView)
	reviewedCandidateMust(t, e)
	target, e := filepath.EvalSymlinks(t.TempDir())
	reviewedCandidateMust(t, e)
	root := filepath.Join(target, ".agent", "skills")
	// A same-name target-local candidate is not the selected source.
	poisonParent := filepath.Join(target, reviewedWorkspaceCandidateRoot)
	reviewedCandidateMust(t, os.Mkdir(poisonParent, 0700))
	poison := writeTestSkill(t, poisonParent, reviewedCandidateTestName, "", "different unselected target-local candidate")
	store := reviewedTestStore(t, root, testPackageView)
	other, e := os.Lstat(target)
	reviewedCandidateMust(t, e)
	if got, e := store.InstallReviewedWorkspaceCandidateFromDisabled(workspace, other, expected.Name, expected, reviewedCheckName); e == nil || got != (ReviewedSkillPackage{}) {
		t.Fatal("wrong source identity accepted")
	}
	if _, e = os.Lstat(root); !os.IsNotExist(e) {
		t.Fatal("wrong source identity created target")
	}
	calls := 0
	got, e := store.InstallReviewedWorkspaceCandidateFromDisabled(workspace, info, expected.Name, expected, func(name string) error { calls++; return reviewedCheckName(name) })
	if e != nil || got != expected || calls != 2 {
		t.Fatal("fixed distinct source publish", e)
	}
	actual, enabled, e := store.ReadReviewedInstalled(expected.Name)
	if e != nil || enabled || actual != expected {
		t.Fatal("target not exact disabled", e)
	}
	sourceBody, e := os.ReadFile(filepath.Join(source, "SKILL.md"))
	reviewedCandidateMust(t, e)
	targetBody, e := os.ReadFile(filepath.Join(root, expected.Name, "SKILL.md"))
	reviewedCandidateMust(t, e)
	poisonBody, e := os.ReadFile(filepath.Join(poison, "SKILL.md"))
	reviewedCandidateMust(t, e)
	if string(sourceBody) != string(targetBody) || string(sourceBody) == string(poisonBody) {
		t.Fatal("wrong source body published")
	}
	if _, e = os.Lstat(filepath.Join(source, skillDisabledFile)); !os.IsNotExist(e) {
		t.Fatal("source was modified")
	}
	if _, e = os.Lstat(filepath.Join(workspace, ".agent")); !os.IsNotExist(e) {
		t.Fatal("source management state created")
	}
}

func TestInstallReviewedWorkspaceCandidateFromDistinctSourceSwap(t *testing.T) {
	workspace, info, source := reviewedCandidateFixture(t)
	expected, e := ReviewWorkspaceSkillCandidate(workspace, info, reviewedCandidateTestName, testPackageView)
	reviewedCandidateMust(t, e)
	target, e := filepath.EvalSymlinks(t.TempDir())
	reviewedCandidateMust(t, e)
	root := filepath.Join(target, ".agent", "skills")
	store := reviewedTestStore(t, root, testPackageView)
	calls := 0
	got, e := store.InstallReviewedWorkspaceCandidateFromDisabled(workspace, info, expected.Name, expected, func(name string) error {
		calls++
		if calls == 2 {
			old := filepath.Join(workspace, "retained")
			reviewedCandidateMust(t, os.Rename(filepath.Dir(source), old))
			reviewedCandidateMust(t, os.Mkdir(filepath.Dir(source), 0700))
			writeTestSkill(t, filepath.Dir(source), expected.Name, "", "unapproved replacement")
		}
		return reviewedCheckName(name)
	})
	if e == nil || got != (ReviewedSkillPackage{}) || calls != 2 {
		t.Fatal("source parent swap published", e)
	}
	reviewedAssertAbsent(t, root, expected.Name)
}
