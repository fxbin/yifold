//go:build e2e && (darwin || linux)

package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/domain"
)

// 原作者已另行采用，当前B68候选审阅不可用。历史证明不应要求当前包；
// 真实隔离测试暂移固定候选目录，仅测试其冷读，再恢复原inode用于独立采用。
func proveAcceptedAuthorHistoryE2E(t *testing.T, source, target app.TaskScope, expected app.WorkspaceSkillCandidateSourceReview, management func(int, ...string) []byte) app.WorkspaceSkillCandidateSourceReview {
	t.Helper()
	run := func(want int, p app.WorkspaceSkillCandidateSourceReview, workspace, state string) []byte {
		t.Helper()
		return management(want, "skills", "review-accepted-author-history", p.Name, "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", p.WorkspaceHash, "--expect-package-digest", p.PackageDigest, "--package-files", strconv.Itoa(p.PackageFiles), "--package-bytes", strconv.FormatInt(p.PackageBytes, 10), "--source-task-id", string(p.Source.TaskID), "--source-task-revision", strconv.FormatUint(p.Source.TaskRevision, 10), "--source-criterion-id", p.Source.CriterionID, "--json")
	}
	verify := func() app.WorkspaceSkillCandidateSourceReview {
		t.Helper()
		raw := run(0, expected, source.Workspace, source.StateDir)
		var got app.WorkspaceSkillCandidateSourceReview
		if json.Unmarshal(raw, &got) != nil || !reflect.DeepEqual(got, expected) {
			t.Fatal("direct historical original author not identical")
		}
		for _, s := range []string{source.Workspace, source.StateDir, target.Workspace, "e2e-task-fixture"} {
			if strings.Contains(string(raw), s) {
				t.Fatal("history exported private data")
			}
		}
		return got
	}
	verify()
	candidate := filepath.Dir(filepath.Join(source.Workspace, filepath.Join("candidate-skill", expected.Name, "SKILL.md")))
	retained := filepath.Join(filepath.Dir(candidate), "fixture-retained-for-history")
	info, e := os.Lstat(candidate)
	if e != nil || !info.IsDir() {
		t.Fatal("missing actual fixed source", e)
	}
	if _, e = os.Lstat(retained); !os.IsNotExist(e) {
		t.Fatal("fixture retained location must not exist", e)
	}
	if e = os.Rename(candidate, retained); e != nil {
		t.Fatal(e)
	}
	restored := false
	restore := func() {
		t.Helper()
		if restored {
			return
		}
		i, e := os.Lstat(retained)
		if e != nil || !os.SameFile(i, info) {
			t.Fatal("cannot restore original physical candidate", e)
		}
		if _, e = os.Lstat(candidate); !os.IsNotExist(e) {
			t.Fatal("cannot replace any other candidate", e)
		}
		if e = os.Rename(retained, candidate); e != nil {
			t.Fatal(e)
		}
		restored = true
	}
	defer restore()
	result := verify()
	for _, mut := range []func(*app.WorkspaceSkillCandidateSourceReview){
		func(v *app.WorkspaceSkillCandidateSourceReview) { v.Source.TaskID = app.TaskID(domain.NewID("task")) },
		func(v *app.WorkspaceSkillCandidateSourceReview) { v.Source.TaskRevision++ },
		func(v *app.WorkspaceSkillCandidateSourceReview) { v.Source.CriterionID = "other-criterion" },
		func(v *app.WorkspaceSkillCandidateSourceReview) {
			v.PackageDigest = "sha256:" + strings.Repeat("f", 64)
		},
		func(v *app.WorkspaceSkillCandidateSourceReview) { v.PackageBytes++ },
	} {
		p := expected
		mut(&p)
		run(cli.ExitFailed, p, source.Workspace, source.StateDir)
	}
	run(cli.ExitFailed, expected, source.Workspace, target.StateDir)
	if _, e = os.Lstat(candidate); !os.IsNotExist(e) {
		t.Fatal("historical read recreated candidate", e)
	}
	if !reflect.DeepEqual(result, verify()) {
		t.Fatal("cold historical proof drift")
	}
	restore()
	final, e := os.Lstat(candidate)
	if e != nil || !os.SameFile(info, final) {
		t.Fatal("original candidate identity changed", e)
	}
	t.Logf("original accepted historical author recovered without current candidate; exact original three Run witness for %s, cold proof matches before/absent/restored; wrong Task/revision/criterion/digest/bytes/state rejected; no current-state authority", expected.Source.TaskID)
	return result
}
