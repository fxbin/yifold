// [INPUT]: 真实临时固定候选、B64原停用包、明确启用摘要。
// [OUTPUT]: 仅原已核停用标记被移除，原字节不变；路径换位/同摘要外部替代拒绝。
// [POS]: 仅隔离fixture本机写入，不加载/调用技能或模型。
package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceSkillCandidateEnableExactOriginal(t *testing.T) {
	f := newReviewedSkillAppFixture(t)
	ctx := context.Background()
	// The legacy source contract rejects a leaf symlink but canonicalizes
	// an intermediate one. Use a real nested workspace for that boundary.
	container, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.workspace = filepath.Join(container, "workspace")
	if err := os.Mkdir(f.workspace, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(f.workspace, "candidate-skill", f.review.Name)
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(f.source, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "SKILL.md"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := f.svc.ReviewWorkspaceSkillCandidate(ctx, f.workspace, f.cfg, f.review.Name)
	if err != nil || !r.ReviewOnly {
		t.Fatal(err)
	}
	expected := WorkspaceSkillCandidateInstallSelection{WorkspaceHash: r.WorkspaceHash, Name: r.Name, PackageDigest: r.PackageDigest, PackageFiles: r.PackageFiles, PackageBytes: r.PackageBytes}
	if got, err := f.svc.InstallWorkspaceSkillCandidateDisabled(ctx, f.workspace, f.cfg, expected); err != nil || got != expected {
		t.Fatal("original install", err)
	}
	cold := func() WorkspaceSkillCandidateInstallObservation {
		t.Helper()
		v, err := f.svc.ReadWorkspaceSkillCandidateInstall(ctx, f.workspace, expected.WorkspaceHash, expected.Name, expected.PackageDigest)
		if err != nil || v.Status != "present" || v.Enabled == nil || v.PackageFiles != expected.PackageFiles || v.PackageBytes != expected.PackageBytes {
			t.Fatal("original cold state", err)
		}
		return v
	}
	if *cold().Enabled {
		t.Fatal("initial package enabled without separate permission")
	}
	target := filepath.Join(f.workspace, ".agent", "skills", r.Name)
	markerPath := filepath.Join(target, ".yifold-disabled")
	marker, err := os.Lstat(markerPath)
	if err != nil || !marker.Mode().IsRegular() {
		t.Fatal(err)
	}
	bodyPath := filepath.Join(target, "SKILL.md")
	deny := func(q WorkspaceSkillCandidateInstallSelection) {
		t.Helper()
		if got, err := f.svc.EnableWorkspaceSkillCandidate(ctx, f.workspace, f.cfg, q); err == nil || got != (WorkspaceSkillCandidateInstallSelection{}) {
			t.Fatal("invalid original enable reported success", err)
		}
	}
	for _, mutate := range []func(*WorkspaceSkillCandidateInstallSelection){
		func(q *WorkspaceSkillCandidateInstallSelection) {
			q.WorkspaceHash = "sha256:" + strings.Repeat("a", 64)
		},
		func(q *WorkspaceSkillCandidateInstallSelection) {
			q.PackageDigest = "sha256:" + strings.Repeat("b", 64)
		},
		func(q *WorkspaceSkillCandidateInstallSelection) { q.PackageFiles++ },
		func(q *WorkspaceSkillCandidateInstallSelection) { q.PackageBytes++ },
		func(q *WorkspaceSkillCandidateInstallSelection) { q.Name = "../other" },
	} {
		q := expected
		mutate(&q)
		deny(q)
	}
	if err := os.WriteFile(bodyPath, append(append([]byte(nil), raw...), []byte("changed\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	deny(expected)
	if err := os.WriteFile(bodyPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	lower := filepath.Join(f.extra, expected.Name)
	if err := os.Mkdir(lower, 0700); err != nil {
		t.Fatal(err)
	}
	deny(expected)
	if err := os.Remove(lower); err != nil {
		t.Fatal(err)
	}

	// Test literal spelling independent of the volume's case sensitivity.
	originalAgent := filepath.Join(f.workspace, ".agent")
	temporary := filepath.Join(f.workspace, "native-dir-held")
	caseAlias := filepath.Join(f.workspace, ".Agent")
	if err := os.Rename(originalAgent, temporary); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temporary, caseAlias); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if err := os.Rename(caseAlias, temporary); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(temporary, originalAgent); err != nil {
				t.Fatal(err)
			}
		}()
		deny(expected)
		aliasedMarker, err := os.Lstat(filepath.Join(caseAlias, "skills", r.Name, ".yifold-disabled"))
		if err != nil || !os.SameFile(marker, aliasedMarker) {
			t.Fatal("case-only alias enabled a package", err)
		}
	}()

	// Deterministic workspace substitution at the boundary between the new
	// original capture and B57 mutation. The external fixture contains the
	// same bytes/digest and a genuine disabled marker; a path-only guard
	// would instead target it.
	original, err := f.svc.reviewedExistingWorkspaceSkill(f.workspace, expected.Name)
	if err != nil || !reviewedWorkspaceCandidateEnableSelectionCurrent(f.workspace, original) {
		t.Fatal("original capture", err)
	}
	outsideRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(outsideRoot, "workspace")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	if report, err := f.svc.InstallReviewedWorkspaceSkill(ctx, outside, f.cfg, f.source, expected.PackageDigest); err != nil || report != expected.packageReport() {
		t.Fatal("external synthetic decoy preparation", err)
	}
	outsideMarker := filepath.Join(outside, ".agent", "skills", expected.Name, ".yifold-disabled")
	outsideInfo, err := os.Lstat(outsideMarker)
	if err != nil {
		t.Fatal(err)
	}
	moved := container + ".held-original"
	if err := os.Rename(container, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideRoot, container); err != nil {
		_ = os.Rename(moved, container)
		t.Fatal(err)
	}
	func() {
		defer func() {
			if err := os.Remove(container); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(moved, container); err != nil {
				t.Fatal(err)
			}
		}()
		if report, err := f.svc.enableReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, expected.Name, expected.PackageDigest, &original); err == nil || report.Name != "" {
			_, markerErr := os.Lstat(outsideMarker)
			t.Fatalf("pinned B57 branch accepted external same-digest package: external_marker_removed=%v, err=%v", os.IsNotExist(markerErr), err)
		}
		after, err := os.Lstat(outsideMarker)
		if err != nil || !os.SameFile(outsideInfo, after) {
			t.Fatal("external marker changed", err)
		}
		heldMarker, err := os.Lstat(filepath.Join(moved, "workspace", ".agent", "skills", expected.Name, ".yifold-disabled"))
		if err != nil || !os.SameFile(marker, heldMarker) {
			t.Fatal("original held marker changed", err)
		}
	}()
	current, err := os.Lstat(markerPath)
	if err != nil || !os.SameFile(marker, current) || *cold().Enabled {
		t.Fatal("negative enable changed original marker", err)
	}
	if got, err := f.svc.EnableWorkspaceSkillCandidate(ctx, f.workspace, f.cfg, expected); err != nil || got != expected {
		t.Fatalf("explicit original enable failed: %+v %v", got, err)
	}
	if _, err := os.Lstat(markerPath); !os.IsNotExist(err) {
		t.Fatal("original disabled marker not removed", err)
	}
	if !*cold().Enabled {
		t.Fatal("cold status did not observe enabled package")
	}
	deny(expected) // already enabled must not return new enable success
	gotBody, err := os.ReadFile(bodyPath)
	gotSource, sourceErr := os.ReadFile(filepath.Join(source, "SKILL.md"))
	afterOutside, externalErr := os.Lstat(outsideMarker)
	if err != nil || sourceErr != nil || externalErr != nil || string(gotBody) != string(raw) || string(gotSource) != string(raw) || !os.SameFile(outsideInfo, afterOutside) || f.calls != 0 {
		t.Fatal("explicit enable changed raw package/candidate, outside marker or provider count")
	}
}
