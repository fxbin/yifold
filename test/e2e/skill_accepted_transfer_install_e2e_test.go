//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/domain"
)

// Explicit original author proof, distinct target, no arbitrary source path.
// The outer formal sibling test checks physical source Git and original Task
// journals before/after, runs the installed target via separate approval, and
// verifies independent fixed Program/Review.
func proveAcceptedTransferInstallE2E(t *testing.T, source, target app.TaskScope, targetConfig string, sourceProof app.WorkspaceSkillCandidateSourceReview, management func(int, ...string) []byte) {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "original-author-review.json")
	sourceFile := filepath.Join(source.Workspace, filepath.Join("candidate-skill", sourceProof.Name, "SKILL.md"))
	original, e := os.ReadFile(sourceFile)
	if e != nil {
		t.Fatal(e)
	}
	info, e := os.Lstat(sourceFile)
	if e != nil || !info.Mode().IsRegular() {
		t.Fatal("missing original source", e)
	}
	installed := filepath.Join(target.Workspace, ".agent", "skills", sourceProof.Name)
	absent := func() {
		t.Helper()
		if _, e := os.Lstat(installed); !os.IsNotExist(e) {
			t.Fatal("refused original transfer published target", e)
		}
	}
	writeProof := func(p app.WorkspaceSkillCandidateSourceReview) {
		t.Helper()
		b, e := json.Marshal(p)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	run := func(want int, p app.WorkspaceSkillCandidateSourceReview, srcWS, srcState, dstWS, dstState string) []byte {
		t.Helper()
		writeProof(p)
		return management(want, "skills", "install-accepted-transfer", path, "--confirm-package-digest", sourceProof.PackageDigest, "--source-workspace", srcWS, "--source-state-dir", srcState, "--workspace", dstWS, "--state-dir", dstState, "--config", targetConfig, "--json")
	}
	wrong := sourceProof
	wrong.Source.TaskID = app.TaskID(domain.NewID("task"))
	run(cli.ExitFailed, wrong, source.Workspace, source.StateDir, target.Workspace, target.StateDir)
	absent()
	wrong = sourceProof
	wrong.Source.TaskRevision++
	run(cli.ExitFailed, wrong, source.Workspace, source.StateDir, target.Workspace, target.StateDir)
	absent()
	run(cli.ExitFailed, sourceProof, source.Workspace, target.StateDir, target.Workspace, target.StateDir)
	absent()
	run(cli.ExitFailed, sourceProof, source.Workspace, source.StateDir, source.Workspace, source.StateDir)
	absent()
	// Preserve original Git bytes after the synthetic same-size drift.
	drift := bytes.Replace(original, []byte("Canonical lines"), []byte("Canonical Lines"), 1)
	if len(drift) != len(original) || bytes.Equal(drift, original) {
		t.Fatal("drift must change exact source bytes only")
	}
	if e = os.WriteFile(sourceFile, drift, info.Mode().Perm()); e != nil {
		t.Fatal(e)
	}
	// Restore even if the negative assertion terminates this isolated fixture.
	restored := false
	defer func() {
		if !restored {
			if e := os.WriteFile(sourceFile, original, info.Mode().Perm()); e != nil {
				t.Error(e)
			}
		}
	}()
	run(cli.ExitFailed, sourceProof, source.Workspace, source.StateDir, target.Workspace, target.StateDir)
	absent()
	if e = os.WriteFile(sourceFile, original, info.Mode().Perm()); e != nil {
		t.Fatal(e)
	}
	restored = true
	raw := run(0, sourceProof, source.Workspace, source.StateDir, target.Workspace, target.StateDir)
	var receipt app.AcceptedTransferredSkillInstallReceipt
	wantHash, e := app.WorkspaceHash(target.Workspace, target.Config)
	want := sourceProof.WorkspaceSkillCandidateInstallSelection
	want.WorkspaceHash = wantHash
	if e != nil || json.Unmarshal(raw, &receipt) != nil || receipt.WorkspaceSkillCandidateInstallSelection != want || !receipt.Disabled || !reflect.DeepEqual(receipt.OriginalSource, sourceProof.Source) {
		t.Fatal("original portable accepted-source receipt mismatch", e)
	}
	marker, e := os.Lstat(filepath.Join(installed, ".yifold-disabled"))
	if e != nil || !marker.Mode().IsRegular() || marker.Size() != 0 {
		t.Fatal("target not disabled", e)
	}
	current, e := os.ReadFile(sourceFile)
	if e != nil || !bytes.Equal(current, original) {
		t.Fatal("source drift after target publication", e)
	}
	targetRaw, e := os.ReadFile(filepath.Join(installed, "SKILL.md"))
	if e != nil || !bytes.Equal(targetRaw, original) {
		t.Fatal("target bytes differ", e)
	}
	t.Logf("actual accepted-source portable disabled copy, independent original history %s and distinct target hash %s, exact original package %s; wrong source/target/Task/rev/drift rejected", sourceProof.Source.TaskID, wantHash, want.PackageDigest)
}
