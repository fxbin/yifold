//go:build e2e && (darwin || linux)

package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/domain"
)

type formalAcceptedInstallFixture struct {
	StateDir    string
	ConfigPath  string
	SourceProof app.WorkspaceSkillCandidateSourceReview
}

func acceptedCandidateInstallCLI(t *testing.T, cli func(int, ...string) []byte, workspace string, f formalAcceptedInstallFixture) (func(int, app.WorkspaceSkillCandidateSourceReview, string) []byte, func([]byte)) {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	reviewPath := filepath.Join(dir, "original-source-review.json")
	write := func(v app.WorkspaceSkillCandidateSourceReview) {
		t.Helper()
		raw, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(reviewPath, raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	run := func(want int, v app.WorkspaceSkillCandidateSourceReview, digest string) []byte {
		t.Helper()
		write(v)
		return cli(want, "skills", "install-accepted-candidate", reviewPath, "--workspace", workspace, "--state-dir", f.StateDir, "--config", f.ConfigPath, "--confirm-package-digest", digest, "--json")
	}
	assertReceipt := func(raw []byte) {
		t.Helper()
		var out struct {
			app.WorkspaceSkillCandidateInstallSelection
			Disabled       bool                      `json:"disabled"`
			OriginalSource app.AcceptedTaskCriterion `json:"original_source"`
		}
		if json.Unmarshal(raw, &out) != nil || !out.Disabled || out.WorkspaceSkillCandidateInstallSelection != f.SourceProof.WorkspaceSkillCandidateInstallSelection || !reflect.DeepEqual(out.OriginalSource, f.SourceProof.Source) {
			t.Fatal("original accepted-source disabled receipt does not match actual proof")
		}
	}
	wrong := f.SourceProof
	wrong.Source.TaskID = app.TaskID(domain.NewID("task"))
	run(4, wrong, f.SourceProof.PackageDigest)
	wrong = f.SourceProof
	wrong.Source.TaskRevision++
	run(4, wrong, f.SourceProof.PackageDigest)
	run(4, f.SourceProof, "sha256:"+strings.Repeat("f", 64))
	return run, assertReceipt
}
