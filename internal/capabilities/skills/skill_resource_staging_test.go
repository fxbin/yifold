package skills

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

func stageFixture(t *testing.T, scope, extra string, raw []byte) (*Skill, string, SkillResourceStageRef, contract.ToolResult) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("physical staging resolver uses supported Unix file validation")
	}
	root := t.TempDir()
	name := "fixture-external"
	dir := writeTestSkill(t, root, name, extra, "Use documented local sample; the source script is an ordinary resource.")
	const relative = "scripts/normalize.awk"
	if err := os.Mkdir(filepath.Join(dir, "scripts"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, relative), raw, 0700); err != nil {
		t.Fatal(err)
	}
	catalog, err := discoverTestSkills([]SkillRoot{{Path: root, Scope: scope}})
	if err != nil {
		t.Fatal(err)
	}
	skill := &Skill{Catalog: catalog}
	skill.PrepareSkills("$" + name + " local sample")
	result := skill.Execute(context.Background(), json.RawMessage(`{"name":"fixture-external"}`))
	var content contract.SkillContent
	if !result.OK || json.Unmarshal(result.Data, &content) != nil {
		t.Fatal("actual skill manifest load failed", result.Code)
	}
	for _, r := range content.Resources {
		if r.Path == relative {
			return skill, dir, SkillResourceStageRef{Name: name, SourceDigest: content.SourceDigest, SkillSHA256: content.SHA256, Path: r.Path, SHA256: r.SHA256, Bytes: r.Bytes}, result
		}
	}
	t.Fatal("actual resource missing from activated candidate manifest")
	return nil, "", SkillResourceStageRef{}, contract.ToolResult{}
}

func TestActiveExternalSkillResourceStagingExact(t *testing.T) {
	original := []byte("{ print $0 }\r\n# trailing space \n")
	skill, dir, q, success := stageFixture(t, "external", "", original)
	if raw, err := skill.ResolveActiveResourceForStaging(q); err == nil || raw != nil {
		t.Fatal("unaccepted skill result granted source")
	}
	if err := skill.AcceptSkillResult("skill", success); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*SkillResourceStageRef){
		func(q *SkillResourceStageRef) { q.Name = "other" },
		func(q *SkillResourceStageRef) { q.SourceDigest = "sha256:" + strings.Repeat("a", 64) },
		func(q *SkillResourceStageRef) { q.SkillSHA256 = "sha256:" + strings.Repeat("a", 64) },
		func(q *SkillResourceStageRef) { q.SHA256 = "sha256:" + strings.Repeat("a", 64) },
		func(q *SkillResourceStageRef) { q.Bytes++ },
		func(q *SkillResourceStageRef) { q.Path = "../normalize.awk" },
		func(q *SkillResourceStageRef) { q.Path = "/scripts/normalize.awk" },
		func(q *SkillResourceStageRef) { q.Path = "SKILL.md" },
		func(q *SkillResourceStageRef) { q.Path = "scripts/.env" },
		func(q *SkillResourceStageRef) { q.Bytes = SkillStageMaxBytes + 1 },
	} {
		bad := q
		mutate(&bad)
		if raw, err := skill.ResolveActiveResourceForStaging(bad); err == nil || raw != nil {
			t.Fatal("different source selector accepted")
		}
	}
	check := func(s *Skill) {
		t.Helper()
		raw, err := s.ResolveActiveResourceForStaging(q)
		if err != nil || string(raw) != string(original) {
			t.Fatal("exact source raw bytes changed", err)
		}
	}
	check(skill)
	// Simulate existing replay acceptance API, NOT an actual Journal replay.
	replayed := &Skill{Catalog: skill.Catalog}
	replayed.PrepareSkills("ordinary sample")
	if err := replayed.AcceptSkillResult("skill", success); err != nil {
		t.Fatal(err)
	}
	check(replayed)
	pin := &ReviewedManualPin{}
	replayed.reviewedManual = pin
	if raw, err := replayed.ResolveActiveResourceForStaging(q); err == nil || raw != nil {
		t.Fatal("formal pin instance accepted generic staging")
	}
	replayed.reviewedManual = nil
	if err := os.WriteFile(filepath.Join(dir, skillDisabledFile), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if raw, err := skill.ResolveActiveResourceForStaging(q); err == nil || raw != nil {
		t.Fatal("live disabled marker ignored")
	}
	if err := os.Remove(filepath.Join(dir, skillDisabledFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, q.Path), []byte(strings.Repeat("x", len(original))), 0700); err != nil {
		t.Fatal(err)
	}
	if raw, err := skill.ResolveActiveResourceForStaging(q); err == nil || raw != nil {
		t.Fatal("same-size source drift accepted")
	}
}

func TestActiveResourceStagingRejectsUnsupportedSource(t *testing.T) {
	for _, tc := range []struct {
		name, scope, extra string
		raw                []byte
	}{
		{"workspace", "workspace", "", []byte("ordinary")},
		{"manual", "external", "disable-model-invocation: true\n", []byte("ordinary")},
		{"binary", "external", "", []byte{0, 1, 2}},
		{"invalid-utf8", "external", "", []byte{0xff, 0xfe}},
		{"credential-pattern", "external", "", []byte("DB_PASSWORD=fixture-value\n")},
		{"bidi", "external", "", []byte("line\u202e\n")},
		{"oversized", "external", "", []byte(strings.Repeat("x", SkillStageMaxBytes+1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, q, result := stageFixture(t, tc.scope, tc.extra, tc.raw)
			if err := s.AcceptSkillResult("skill", result); err != nil {
				t.Fatal(err)
			}
			if raw, err := s.ResolveActiveResourceForStaging(q); err == nil || raw != nil {
				t.Fatal("out-of-scope source accepted")
			}
		})
	}
}

func TestActiveResourceStagingRejectsSourceLinkAndMainDrift(t *testing.T) {
	for _, arm := range []string{"parent-link", "hardlink", "main-drift", "parent-case", "main-case"} {
		t.Run(arm, func(t *testing.T) {
			s, dir, q, result := stageFixture(t, "skillshare", "", []byte("exact text"))
			if err := s.AcceptSkillResult("skill", result); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ResolveActiveResourceForStaging(q); err != nil {
				t.Fatal("ordinary skillshare source rejected", err)
			}
			switch arm {
			case "parent-link":
				if err := os.Rename(filepath.Join(dir, "scripts"), filepath.Join(dir, "scripts-original")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("scripts-original", filepath.Join(dir, "scripts")); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(filepath.Join(dir, q.Path), filepath.Join(dir, "hardlink.awk")); err != nil {
					t.Fatal(err)
				}
			case "parent-case":
				if err := os.Rename(filepath.Join(dir, "scripts"), filepath.Join(dir, "scripts-original")); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(dir, "scripts-original"), filepath.Join(dir, "SCRIPTS")); err != nil {
					t.Fatal(err)
				}
			case "main-case":
				if err := os.Rename(filepath.Join(dir, "SKILL.md"), filepath.Join(dir, "skill-original.md")); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(dir, "skill-original.md"), filepath.Join(dir, "skill.md")); err != nil {
					t.Fatal(err)
				}

			case "main-drift":
				if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if raw, err := s.ResolveActiveResourceForStaging(q); err == nil || raw != nil {
				t.Fatal("changed source identity accepted")
			}
		})
	}
}

// stageWeakReadRecorder delegates to the real configured PackageView; it only
// observes successful weak body reads after the original activation.
type stageWeakReadRecorder struct {
	PackageView
	reads *[]string
}

func (r stageWeakReadRecorder) ReadBoundedFile(p string, n int64) ([]byte, error) {
	raw, err := r.PackageView.ReadBoundedFile(p, n)
	if err == nil {
		*r.reads = append(*r.reads, p)
	}
	return raw, err
}

func TestActiveResourceStagingHardlinkBeforeAnyWeakRead(t *testing.T) {
	for _, arm := range []string{"main", "resource"} {
		t.Run(arm, func(t *testing.T) {
			s, dir, q, result := stageFixture(t, "external", "", []byte("exact synthetic"))
			if err := s.AcceptSkillResult("skill", result); err != nil {
				t.Fatal(err)
			}
			p := q.Path
			if arm == "main" {
				p = "SKILL.md"
			}
			if err := os.Link(filepath.Join(dir, p), filepath.Join(dir, "hardlink-after-activation")); err != nil {
				t.Fatal(err)
			}
			var weakReads []string
			old := s.Catalog.openPackage
			s.Catalog.openPackage = func(path string) (PackageView, error) {
				view, err := old(path)
				if err != nil {
					return nil, err
				}
				return stageWeakReadRecorder{PackageView: view, reads: &weakReads}, nil
			}
			raw, err := s.ResolveActiveResourceForStaging(q)
			if err == nil || raw != nil {
				t.Fatal("hardlinked resource accepted")
			}
			if len(weakReads) != 0 {
				t.Fatalf("permitted physical body reads before strict single-link refusal: %d", len(weakReads))
			}
		})
	}
}

// The real factory resolves the canonical package before a stable ancestor
// replacement. Its existing ignore call is the deterministic test boundary;
// the returned view still reports the original logical source.
type stageAncestorSwapView struct {
	PackageView
	swap func()
}

func (v stageAncestorSwapView) Ignore(path string) bool {
	ignored := v.PackageView.Ignore(path)
	v.swap()
	return ignored
}

func TestActiveResourceStagingRejectsStableAncestorAlias(t *testing.T) {
	s, dir, q, result := stageFixture(t, "external", "", []byte("exact fixture\n"))
	if e := s.AcceptSkillResult("skill", result); e != nil {
		t.Fatal(e)
	}
	root := filepath.Dir(dir)
	outside := filepath.Join(t.TempDir(), "moved-root")
	original := s.Catalog.openPackage
	swapped := false
	defer func() {
		if swapped {
			if e := os.Remove(root); e != nil {
				t.Error(e)
				return
			}
			if e := os.Rename(outside, root); e != nil {
				t.Error(e)
			}
		}
	}()
	s.Catalog.openPackage = func(path string) (PackageView, error) {
		view, e := original(path)
		if e != nil {
			return nil, e
		}
		return stageAncestorSwapView{PackageView: view, swap: func() {
			if swapped {
				return
			}
			if e := os.Rename(root, outside); e != nil {
				t.Fatal(e)
			}
			if e := os.Symlink(outside, root); e != nil {
				_ = os.Rename(outside, root)
				t.Fatal(e)
			}
			swapped = true
		}}, nil
	}
	raw, err := s.ResolveActiveResourceForStaging(q)
	t.Logf("ancestor replaced=%v returned_source_bytes=%d", swapped, len(raw))
	if !swapped || raw != nil || err == nil {
		t.Fatal("stable ancestor alias was accepted after canonical package resolution")
	}
}
