// [INPUT]: 真实临时工作区固定候选、发现根及旧 CLI 内容核对。
// [OUTPUT]: 精确包身份、只读范围、名称冲突与路径别名拒绝。
// [POS]: 不使用用户实际技能、不安装、不发模型请求。
package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestWorkspaceSkillCandidateReviewExactScope(t *testing.T) {
	f := newReviewedSkillAppFixture(t)
	ctx := context.Background()
	parent := filepath.Join(f.workspace, "candidate-skill")
	candidate := filepath.Join(parent, f.review.Name)
	if err := os.MkdirAll(candidate, 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(f.source, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(candidate, "SKILL.md"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	// This unrelated sibling must not affect explicit candidate review.
	sibling := filepath.Join(parent, "not-selected")
	if err := os.Mkdir(sibling, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sibling, "SKILL.md"), []byte("invalid sibling"), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot := func() map[string]string {
		t.Helper()
		all := map[string]string{}
		for _, root := range []string{f.workspace, f.home, f.extra} {
			err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() {
					all[path] = "dir"
					return nil
				}
				if !entry.Type().IsRegular() {
					t.Fatal("unexpected extra file type")
				}
				b, err := os.ReadFile(path)
				if err == nil {
					all[path] = string(b)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		return all
	}
	before := snapshot()
	got, err := f.svc.ReviewWorkspaceSkillCandidate(ctx, f.workspace, f.cfg, f.review.Name)
	hash, hashErr := WorkspaceHash(f.workspace, f.cfg)
	if err != nil || hashErr != nil || got.WorkspaceHash != hash || !got.ReviewOnly || got.Name != f.review.Name ||
		got.PackageDigest != f.review.PackageDigest || got.PackageFiles != f.review.PackageFiles || got.PackageBytes != f.review.PackageBytes {
		t.Fatalf("fixed candidate/source parity failed: %+v %v %v", got, err, hashErr)
	}
	if again, err := f.svc.ReviewWorkspaceSkillCandidate(ctx, f.workspace, f.cfg, f.review.Name); err != nil || again != got {
		t.Fatal("unmodified candidate identity changed", err)
	}
	output, err := json.Marshal(got)
	if err != nil || strings.Contains(string(output), f.workspace) || strings.Contains(string(output), "先核验使用方式") ||
		strings.Contains(string(output), "installed") || strings.Contains(string(output), "review_digest") {
		t.Fatal("preview returned body/path/authority", err)
	}
	if f.calls != 0 || !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("candidate review constructed provider or modified workspace/home/roots")
	}
	deny := func(name string) {
		t.Helper()
		if got, err := f.svc.ReviewWorkspaceSkillCandidate(ctx, f.workspace, f.cfg, name); err == nil || got != (WorkspaceSkillCandidateReview{}) {
			t.Fatal("invalid source observed as candidate", err)
		}
	}
	for _, name := range []string{"", "../fixture-skill", "path/name", "sk-" + strings.Repeat("a", 32), "missing", "not-selected"} {
		deny(name)
	}
	lower := filepath.Join(f.extra, f.review.Name)
	if err := os.Mkdir(lower, 0700); err != nil {
		t.Fatal(err)
	}
	deny(f.review.Name)
	if err := os.Remove(lower); err != nil {
		t.Fatal(err)
	}
	originalCfg := f.cfg.Skills
	cfg := *originalCfg
	cfg.ExtraDirs = append(append([]string(nil), cfg.ExtraDirs...), parent)
	f.cfg.Skills = &cfg
	deny(f.review.Name)
	cfg.ExtraDirs[len(cfg.ExtraDirs)-1] = filepath.Join(candidate, "resources")
	deny(f.review.Name)
	f.cfg.Skills = originalCfg
	// Both aliases are rejected before the old external source path could be used.
	other := filepath.Join(parent, "unselected")
	if err := os.Rename(candidate, other); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, candidate); err != nil {
		t.Fatal(err)
	}
	deny(f.review.Name)
	if err := os.Remove(candidate); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, candidate); err != nil {
		t.Fatal(err)
	}
	movedParent := filepath.Join(f.workspace, "other-parent")
	if err := os.Rename(parent, movedParent); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(movedParent, parent); err != nil {
		t.Fatal(err)
	}
	deny(f.review.Name)
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(movedParent, parent); err != nil {
		t.Fatal(err)
	}
	if f.calls != 0 || !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("negative previews changed original data or constructed provider")
	}
	if _, err := os.Lstat(filepath.Join(f.workspace, ".agent")); !os.IsNotExist(err) {
		t.Fatal("preview created native skill directory", err)
	}
}
