// [INPUT]: 真实临时固定候选和原 B63 内容摘要。
// [OUTPUT]: 仅明确同摘要停用安装、原名冷核与漂移/重复/冲突拒绝。
// [POS]: 不调用模型，不启用技能，不修改其他工作区。
package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceSkillCandidateInstallDisabledExact(t *testing.T) {
	f := newReviewedSkillAppFixture(t)
	ctx := context.Background()
	source := filepath.Join(f.workspace, "candidate-skill", f.review.Name)
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(f.source, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	body := filepath.Join(source, "SKILL.md")
	if err := os.WriteFile(body, raw, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := f.svc.ReviewWorkspaceSkillCandidate(ctx, f.workspace, f.cfg, f.review.Name)
	if err != nil || !r.ReviewOnly || r.PackageDigest != f.review.PackageDigest {
		t.Fatal("fixed candidate review not exact", err)
	}
	expected := WorkspaceSkillCandidateInstallSelection{WorkspaceHash: r.WorkspaceHash, Name: r.Name, PackageDigest: r.PackageDigest,
		PackageFiles: r.PackageFiles, PackageBytes: r.PackageBytes}
	if !expected.Valid() {
		t.Fatal("review returned an invalid selection")
	}
	cold := func(digest string) WorkspaceSkillCandidateInstallObservation {
		t.Helper()
		v, err := f.svc.ReadWorkspaceSkillCandidateInstall(ctx, f.workspace, r.WorkspaceHash, r.Name, digest)
		if err != nil || v.WorkspaceHash != r.WorkspaceHash || v.Name != r.Name || v.PackageDigest != digest {
			t.Fatalf("cold original identity mismatch: %+v %v", v, err)
		}
		return v
	}
	unknown := func(v WorkspaceSkillCandidateInstallObservation) {
		t.Helper()
		if v.Status != "unconfirmed" || v.Enabled != nil || v.PackageFiles != 0 || v.PackageBytes != 0 {
			t.Fatalf("missing/mismatched status inferred facts: %+v", v)
		}
	}
	unknown(cold(r.PackageDigest))
	deny := func(q WorkspaceSkillCandidateInstallSelection) {
		t.Helper()
		if v, err := f.svc.InstallWorkspaceSkillCandidateDisabled(ctx, f.workspace, f.cfg, q); err == nil || v != (WorkspaceSkillCandidateInstallSelection{}) {
			t.Fatal("invalid candidate installation reported success", err)
		}
	}
	for _, alter := range []func(*WorkspaceSkillCandidateInstallSelection){
		func(x *WorkspaceSkillCandidateInstallSelection) {
			x.PackageDigest = "sha256:" + strings.Repeat("b", 64)
		},
		func(x *WorkspaceSkillCandidateInstallSelection) { x.PackageFiles++ },
		func(x *WorkspaceSkillCandidateInstallSelection) { x.PackageBytes++ },
		func(x *WorkspaceSkillCandidateInstallSelection) {
			x.WorkspaceHash = "sha256:" + strings.Repeat("b", 64)
		},
		func(x *WorkspaceSkillCandidateInstallSelection) { x.Name = "../other" },
	} {
		q := expected
		alter(&q)
		deny(q)
	}
	if err := os.WriteFile(body, append(append([]byte(nil), raw...), []byte("改版\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	deny(expected)
	if err := os.WriteFile(body, raw, 0600); err != nil {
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
	other := filepath.Join(filepath.Dir(source), "other")
	if err := os.Rename(source, other); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, source); err != nil {
		t.Fatal(err)
	}
	deny(expected)
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, source); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(f.workspace, ".agent")); !os.IsNotExist(err) {
		t.Fatal("invalid or read-only cases created native skill management directory", err)
	}
	got, err := f.svc.InstallWorkspaceSkillCandidateDisabled(ctx, f.workspace, f.cfg, expected)
	if err != nil || got != expected {
		t.Fatalf("approved original disabled install failed: %+v %v", got, err)
	}
	target := filepath.Join(f.workspace, ".agent", "skills", expected.Name)
	installed, err := os.ReadFile(filepath.Join(target, "SKILL.md"))
	if err != nil || string(installed) != string(raw) {
		t.Fatal("published package drift", err)
	}
	marker, err := os.Lstat(filepath.Join(target, ".yifold-disabled"))
	if err != nil || !marker.Mode().IsRegular() || marker.Size() != 0 {
		t.Fatal("published candidate not strictly disabled", err)
	}
	actual := cold(expected.PackageDigest)
	if actual.Status != "present" || actual.Enabled == nil || *actual.Enabled || actual.PackageFiles != expected.PackageFiles || actual.PackageBytes != expected.PackageBytes {
		t.Fatalf("cold disabled state failed: %+v", actual)
	}
	encoded, err := json.Marshal(actual)
	if err != nil || !strings.Contains(string(encoded), `"enabled":false`) || strings.Contains(string(encoded), f.workspace) || strings.Contains(string(encoded), "installed_disabled") {
		t.Fatal("cold status omitted literal flag or misattributed publication", err)
	}
	unknown(cold("sha256:" + strings.Repeat("c", 64)))
	deny(expected)
	after, err := os.ReadFile(filepath.Join(target, "SKILL.md"))
	original, sourceErr := os.ReadFile(body)
	afterMarker, markerErr := os.Lstat(filepath.Join(target, ".yifold-disabled"))
	if err != nil || sourceErr != nil || markerErr != nil || !os.SameFile(afterMarker, marker) ||
		string(after) != string(raw) || string(original) != string(raw) || f.calls != 0 {
		t.Fatal("duplicate or cold observation changed published or original package")
	}
}
