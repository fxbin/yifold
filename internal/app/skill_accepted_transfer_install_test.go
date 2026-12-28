//go:build darwin || linux

package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestAcceptedTransferDistinctPhysicalDirectories(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	dir := func(p string) acceptedTransferDir {
		t.Helper()
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
		i, e := os.Lstat(p)
		if e != nil {
			t.Fatal(e)
		}
		return acceptedTransferDir{p, i}
	}
	a := dir(filepath.Join(root, "Original"))
	b := dir(filepath.Join(root, "Target"))
	child := dir(filepath.Join(a.path, "nested"))
	if !distinctAcceptedTransferDirectories(a, b) || !distinctAcceptedTransferDirectories(b, a) {
		t.Fatal("distinct sibling paths rejected")
	}
	for _, pair := range [][2]acceptedTransferDir{{a, a}, {a, child}, {child, a}, {a, {filepath.Join(root, "original"), a.identity}}, {a, {b.path, nil}}} {
		if distinctAcceptedTransferDirectories(pair[0], pair[1]) {
			t.Fatal("alias/ancestor accepted")
		}
	}
}

// 实际大小写别名不能把同一原候选伪装为目标发现根之外。
func TestAcceptedTransferRejectsPhysicalAliasOfTargetDiscoveryRoot(t *testing.T) {
	f := newReviewedSkillAppFixture(t)
	parent, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	source := filepath.Join(parent, "OriginalSource")
	candidate := filepath.Join(source, "candidate-skill", f.review.Name)
	if e = os.MkdirAll(candidate, 0700); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(filepath.Join(f.source, "SKILL.md"))
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(candidate, "SKILL.md"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	sourceInfo, e := os.Lstat(source)
	if e != nil {
		t.Fatal(e)
	}
	alias := filepath.Join(parent, "originalsource", "candidate-skill", f.review.Name)
	a, e := os.Lstat(alias)
	if e != nil {
		t.Skip("case-sensitive filesystem")
	}
	c, e := os.Lstat(candidate)
	if e != nil || !os.SameFile(a, c) {
		t.Fatal("alias fixture not same actual candidate", e)
	}
	f.cfg.Skills.ExtraDirs = append(f.cfg.Skills.ExtraDirs, alias)
	hash, e := WorkspaceHash(f.workspace, f.cfg)
	if e != nil {
		t.Fatal(e)
	}
	want := WorkspaceSkillCandidateInstallSelection{WorkspaceHash: hash, Name: f.review.Name, PackageDigest: f.review.PackageDigest, PackageFiles: f.review.PackageFiles, PackageBytes: f.review.PackageBytes}
	calls := 0
	got, e := f.svc.installWorkspaceSkillCandidateFromChecked(context.Background(), f.workspace, f.cfg, want, &acceptedTransferDir{source, sourceInfo}, func() error { calls++; return nil })
	if e == nil || got != (WorkspaceSkillCandidateInstallSelection{}) || calls != 0 {
		t.Fatalf("actual discovery root alias allowed cross-publication: got=%+v checks=%d err=%v", got, calls, e)
	}
	if _, e = os.Lstat(filepath.Join(f.workspace, ".agent")); !os.IsNotExist(e) || f.calls != 0 {
		t.Fatal("rejected source alias mutated target or provider", e)
	}
}
