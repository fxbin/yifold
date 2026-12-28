//go:build darwin || linux

package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestAcceptedReferenceCandidateReviewFileExact(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "reference.json")
	d := "sha256:" + strings.Repeat("a", 64)
	// Typed syntactic fixture only; install independently replays original history.
	p := WorkspaceSkillReferenceSourceReview{WorkspaceSkillCandidateInstallSelection: WorkspaceSkillCandidateInstallSelection{WorkspaceHash: d, Name: "fixture", PackageDigest: d, PackageFiles: 2, PackageBytes: 32}, Version: 1, ReviewOnly: true, Source: AcceptedTaskCriterion{TaskID: TaskID("task_1_" + strings.Repeat("a", 22)), TaskRevision: 1, CriterionID: "fixture"}, Files: []WorkspaceSkillReferenceFileWitness{{Path: "SKILL.md"}, {Path: "references/guide.md"}}, CheckIDs: []string{"\uFFFD"}}
	raw, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	write := func(b []byte) {
		t.Helper()
		if e := os.WriteFile(path, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(raw)
	got, e := ReadAcceptedReferenceCandidateReviewFile(path)
	if e != nil || got.PackageDigest != p.PackageDigest || got.Version != 1 || len(got.Files) != 2 {
		t.Fatal("typed review not read", e)
	}
	for _, b := range [][]byte{
		bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":2`), 1),
		bytes.Replace(raw, []byte(`"review_only":true`), []byte(`"review_only":true,"review_only":true`), 1),
		bytes.Replace(raw, []byte(`"review_only"`), []byte(`"ReviewOnly"`), 1),
		bytes.Replace(raw, []byte("�"), []byte{0xff}, 1),
		bytes.Replace(raw, []byte(`"package_files":2`), []byte(`"package_files":1`), 1),
		append(append([]byte{}, raw...), []byte(" {}")...),
		append(append([]byte{}, raw...), bytes.Repeat([]byte(" "), acceptedCandidateReviewMaxBytes)...),
	} {
		if bytes.Equal(raw, b) {
			t.Fatal("fixture did not mutate")
		}
		write(b)
		if _, e := ReadAcceptedReferenceCandidateReviewFile(path); e == nil {
			t.Fatal("invalid new typed proof accepted")
		}
	}
	write(raw)
	if _, e := ReadAcceptedCandidateReviewFile(path); e == nil {
		t.Fatal("old single file reader accepted new version")
	}
	alias := filepath.Join(dir, "alias.json")
	if e = os.Symlink(path, alias); e != nil {
		t.Fatal(e)
	}
	if _, e := ReadAcceptedReferenceCandidateReviewFile(alias); e == nil {
		t.Fatal("alias accepted")
	}
	fifo := filepath.Join(dir, "ref.fifo")
	if e = syscall.Mkfifo(fifo, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := ReadAcceptedReferenceCandidateReviewFile(fifo); e == nil {
		t.Fatal("fifo accepted")
	}
}
