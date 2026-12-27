package app

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// 文档内的示例是用户的实际操作入口。将原样正文写入原样路径；
// 这里不执行文档命令，只通过真实用例核对候选能够被原生入口找到。
func TestSkillAcquisitionGuideCandidateContract(t *testing.T) {
	guide, err := os.ReadFile("../../guides/skills/skill-acquisition/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	_, sample, ok := strings.Cut(string(guide), "\x60\x60\x60markdown\n")
	if !ok {
		t.Fatal("guide missing candidate SKILL.md sample")
	}
	sample, _, ok = strings.Cut(sample, "\x60\x60\x60\n")
	if !ok || !strings.HasPrefix(sample, "---\n") {
		t.Fatal("guide missing complete markdown sample")
	}
	nameMatch := regexp.MustCompile("(?m)^name: ([a-z][a-z0-9-]*)$").FindStringSubmatch(sample)
	pathMatch := regexp.MustCompile("(?m)^yifold skills inspect-source ([a-z][a-z0-9-]*/[a-z][a-z0-9-]*) --json$").FindStringSubmatch(string(guide))
	if len(nameMatch) != 2 || len(pathMatch) != 2 || filepath.Base(pathMatch[1]) != nameMatch[1] {
		t.Fatal("guide missing matching explicit sample name and candidate path")
	}
	name, relative := nameMatch[1], pathMatch[1]
	f := newReviewedSkillAppFixture(t)
	ctx := context.Background()
	candidate := filepath.Join(f.workspace, filepath.FromSlash(relative))
	if err := os.MkdirAll(candidate, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(candidate, "SKILL.md"), []byte(sample), 0600); err != nil {
		t.Fatal(err)
	}

	snapshot := func() map[string]string {
		t.Helper()
		all := map[string]string{}
		for _, root := range []string{f.workspace, f.home, f.extra} {
			err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				info, err := entry.Info()
				if err != nil {
					return err
				}
				if entry.IsDir() {
					all[path] = info.Mode().String()
					return nil
				}
				if !info.Mode().IsRegular() {
					return fmt.Errorf("unexpected file type %s", info.Mode())
				}
				raw, err := os.ReadFile(path)
				if err == nil {
					all[path] = info.Mode().String() + ":" + string(raw)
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
	t.Cleanup(func() {
		if f.calls != 0 || !reflect.DeepEqual(before, snapshot()) {
			t.Error("guide review unexpectedly constructed a Provider or changed the isolated filesystem")
		}
	})

	explicit, err := f.svc.ReviewSkillSourcePackage(ctx, candidate)
	if err != nil || explicit.Name != name || explicit.PackageFiles != 1 || explicit.PackageBytes != int64(len(sample)) {
		t.Fatalf("documented explicit source review failed: %+v %v", explicit, err)
	}
	inspection, err := f.svc.InspectSkillSource(ctx, candidate)
	if err != nil || inspection.Name != name || inspection.PackageFiles != explicit.PackageFiles ||
		inspection.PackageBytes != explicit.PackageBytes || !inspection.ManualOnlyHint || !inspection.UserInvocableHint ||
		inspection.DeclaredUserInvocable == nil || !*inspection.DeclaredUserInvocable {
		t.Fatalf("documented source inspection failed: %+v %v", inspection, err)
	}
	textCheck, err := f.svc.CheckSkillSourceTextResources(ctx, candidate, []string{"SKILL.md"})
	if err != nil || textCheck.Required != 1 || textCheck.Matched != 1 || textCheck.Missing != 0 || textCheck.NonText != 0 {
		t.Fatalf("documented source text check failed: %+v %v", textCheck, err)
	}
	native, err := f.svc.ReviewWorkspaceSkillCandidate(ctx, f.workspace, f.cfg, name)
	workspaceHash, hashErr := WorkspaceHash(f.workspace, f.cfg)
	if err != nil || hashErr != nil || !native.ReviewOnly || native.WorkspaceHash != workspaceHash ||
		native.Name != explicit.Name || native.PackageDigest != explicit.PackageDigest ||
		native.PackageFiles != explicit.PackageFiles || native.PackageBytes != explicit.PackageBytes {
		t.Fatalf("documented path %q is not the native candidate: explicit review/inspection succeeded (%s, %d bytes); native=%+v err=%v hashErr=%v", relative, explicit.PackageDigest, explicit.PackageBytes, native, err, hashErr)
	}

	// 所有示例操作必须继续指向同一个包，不能在随后审阅/采用时切换路径。
	commands := map[string]int{"inspect-source": 0, "review-source": 0, "install-reviewed": 0}
	for _, line := range strings.Split(string(guide), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[0] != "yifold" || fields[1] != "skills" {
			continue
		}
		if _, supported := commands[fields[2]]; !supported {
			continue
		}
		want := relative
		if fields[2] != "inspect-source" {
			want = "/path/to/workspace/" + relative
		}
		if fields[3] != want {
			t.Fatalf("documented %s changed candidate path: %q instead of %q", fields[2], fields[3], want)
		}
		commands[fields[2]]++
	}
	if commands["inspect-source"] != 2 || commands["review-source"] != 1 || commands["install-reviewed"] != 1 {
		t.Fatalf("missing documented candidate commands: %v", commands)
	}
	t.Logf("documented candidate %s: exact explicit/native digest %s, one file, %d bytes; no behavior or installation claim", relative, explicit.PackageDigest, explicit.PackageBytes)
}
