//go:build e2e && (darwin || linux)

package e2e_test

import (
	"encoding/json"
	"github.com/fxbin/yifold/internal/domain"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
)

func TestB99AcceptedReferenceTransferActualE2E(t *testing.T) {
	proveB97AcceptedReferenceCandidateActual(t, proveB99ReferenceTransfer)
}

func proveB99ReferenceTransfer(t *testing.T, f taskCLI, scope app.TaskScope, proof app.WorkspaceSkillReferenceSourceReview, home string, bodies []string) {
	t.Helper()
	proveB99ReferenceTransferWith(t, f, scope, proof, home, bodies, nil)
}

type referenceTransferTarget struct {
	binary, workspace, state, home string
	proof                          app.WorkspaceSkillReferenceSourceReview
	bodies                         []string
	run                            func(int, ...string) []byte
}

func proveB99ReferenceTransferWith(t *testing.T, f taskCLI, scope app.TaskScope, proof app.WorkspaceSkillReferenceSourceReview, home string, bodies []string, after func(*testing.T, referenceTransferTarget)) {
	t.Helper()
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	targetWorkspace, targetState := physical(), physical()
	ctx := t.Context()
	svc := app.Service{}
	sourceTask, e := svc.GetTask(ctx, scope, proof.Source.TaskID)
	if e != nil {
		t.Fatal(e)
	}
	ids := []domain.RunID{proof.WorkerRunID, proof.ProgramRunID, domain.RunID(proof.Source.ReviewRunID)}
	var original [3]app.InspectResult
	for i, id := range ids {
		original[i], e = svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, id, true)
		if e != nil {
			t.Fatal(e)
		}
	}
	// Source config is not part of the new proof. Target explicitly supplies its independent copy.
	cfgBytes, e := os.ReadFile(f.config)
	if e != nil {
		t.Fatal(e)
	}
	targetConfig := filepath.Join(physical(), "target.yaml")
	if e = os.WriteFile(targetConfig, cfgBytes, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(f.config); e != nil {
		t.Fatal(e)
	}
	unrelated := filepath.Join(targetState, "unrelated.txt")
	if e = os.WriteFile(unrelated, []byte("target original sentinel"), 0600); e != nil {
		t.Fatal(e)
	}
	unrelatedInfo, e := os.Lstat(unrelated)
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(home, "transfer-proof.json")
	raw, e := json.Marshal(proof)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(p, raw, 0600); e != nil {
		t.Fatal(e)
	}
	run := func(want int, args ...string) []byte {
		t.Helper()
		c := exec.Command(f.binary, args...)
		c.Dir = targetWorkspace
		c.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		if args[0] != "skills" {
			c.Env = append(c.Env, "YIFOLD_E2E_SIGNAL_KEY=e2e-task-fixture")
		}
		out, e := c.Output()
		exit := 0
		if e != nil {
			if x, ok := e.(*exec.ExitError); ok {
				exit = x.ExitCode()
			} else {
				t.Fatal(e)
			}
		}
		if exit != want || want != 0 && args[0] == "skills" && len(out) != 0 {
			// A failed positive publication is never retried in this fixture.
			// Cold-read the original proof, source and target existence so an
			// intermittent refusal is distinguishable from an unknown publication.
			if want == 0 && len(args) > 2 && args[0] == "skills" && args[1] == "install-accepted-reference-transfer" {
				read, pe := app.ReadAcceptedReferenceCandidateReviewFile(args[2])
				q := app.WorkspaceSkillReferenceSourceQuery{WorkspaceSkillCandidateSourceQuery: app.WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: proof.WorkspaceSkillCandidateInstallSelection, SourceTaskID: proof.Source.TaskID, SourceTaskRevision: proof.Source.TaskRevision, SourceCriterionID: proof.Source.CriterionID}}
				cold, ce := svc.ReviewWorkspaceSkillReferenceSource(ctx, scope, q)
				_, te := os.Lstat(filepath.Join(targetWorkspace, ".agent", "skills", proof.Name))
				t.Logf("failed positive cold-only: original proof exact=%t error=%v, current source exact=%t error=%v, target absent=%t", pe == nil && reflect.DeepEqual(read, proof), pe, ce == nil && reflect.DeepEqual(cold, proof), ce, os.IsNotExist(te))
			}
			t.Fatalf("actual CLI %v exit=%d want=%d", args[:2], exit, want)
		}
		return out
	}
	args := []string{"skills", "install-accepted-transfer", p, "--confirm-package-digest", proof.PackageDigest, "--source-workspace", scope.Workspace, "--source-state-dir", scope.StateDir, "--workspace", targetWorkspace, "--state-dir", targetState, "--config", targetConfig, "--json"}
	target := filepath.Join(targetWorkspace, ".agent", "skills", proof.Name)
	absent := func() {
		t.Helper()
		if _, e := os.Lstat(target); !os.IsNotExist(e) {
			t.Fatal("unexpected target", e)
		}
	}
	run(cli.ExitFailed, args...)
	absent()
	t.Log("actual accepted two-document original, old single-document transfer rejects without publishing")
	args[1] = "install-accepted-reference-transfer"
	negative := func(index int, value string) {
		t.Helper()
		x := append([]string{}, args...)
		x[index] = value
		run(cli.ExitFailed, x...)
		absent()
	}
	negative(4, "sha256:"+strings.Repeat("a", 64))
	negative(6, targetWorkspace)
	negative(8, targetState)
	negative(10, scope.Workspace)
	negative(12, scope.StateDir)
	nested := filepath.Join(scope.Workspace, "nested-target")
	if e = os.Mkdir(nested, 0700); e != nil {
		t.Fatal(e)
	}
	negative(10, nested)
	if _, e = os.Lstat(filepath.Join(nested, ".agent")); !os.IsNotExist(e) {
		t.Fatal("nested target mutated")
	}
	alias := filepath.Join(physical(), "source-alias")
	if e = os.Symlink(scope.Workspace, alias); e != nil {
		t.Fatal(e)
	}
	negative(6, alias)
	forged := proof
	forged.Files = append([]app.WorkspaceSkillReferenceFileWitness(nil), proof.Files...)
	forged.Files[1].ReviewReadSequence++
	bad, e := json.Marshal(forged)
	if e != nil {
		t.Fatal(e)
	}
	badPath := filepath.Join(home, "forged-transfer.json")
	if e = os.WriteFile(badPath, bad, 0600); e != nil {
		t.Fatal(e)
	}
	negative(2, badPath)
	ref := filepath.Join(scope.Workspace, "candidate-skill", proof.Name, proof.Files[1].Path)
	if e = os.WriteFile(ref, []byte(bodies[1]+"drift"), 0600); e != nil {
		t.Fatal(e)
	}
	run(cli.ExitFailed, args...)
	absent()
	if e = os.WriteFile(ref, []byte(bodies[1]), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(ref, 0700); e != nil {
		t.Fatal(e)
	}
	run(cli.ExitFailed, args...)
	absent()
	if e = os.Chmod(ref, 0600); e != nil {
		t.Fatal(e)
	}
	extra := filepath.Join(filepath.Dir(ref), "extra.md")
	if e = os.WriteFile(extra, []byte("extra"), 0600); e != nil {
		t.Fatal(e)
	}
	run(cli.ExitFailed, args...)
	absent()
	if e = os.Remove(extra); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(nested); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Lstat(filepath.Join(scope.Workspace, ".agent", "skills")); !os.IsNotExist(e) {
		t.Fatal("source was installed")
	}

	var receipt struct {
		app.WorkspaceSkillCandidateInstallSelection
		OriginalSource app.AcceptedTaskCriterion `json:"original_source"`
		Disabled       bool                      `json:"disabled"`
	}
	if json.Unmarshal(run(0, args...), &receipt) != nil || !receipt.Disabled || receipt.WorkspaceHash == proof.WorkspaceHash || receipt.Name != proof.Name || receipt.PackageDigest != proof.PackageDigest || receipt.PackageFiles != proof.PackageFiles || receipt.PackageBytes != proof.PackageBytes || !reflect.DeepEqual(receipt.OriginalSource, proof.Source) {
		t.Fatal("new explicit reference transfer receipt not exact")
	}
	for i, file := range proof.Files {
		b, e := os.ReadFile(filepath.Join(target, file.Path))
		if e != nil || string(b) != bodies[i] || goalMemoryRefSHA(b) != file.SHA256 {
			t.Fatal("target bytes not exact", e)
		}
	}

	marker := filepath.Join(target, ".yifold-disabled")
	fi, e := os.Lstat(marker)
	if e != nil || !fi.Mode().IsRegular() || fi.Size() != 0 {
		t.Fatal("disabled marker missing", e)
	}
	run(cli.ExitFailed, args...)
	now, e := os.Lstat(marker)
	if e != nil || !os.SameFile(fi, now) {
		t.Fatal("repeat replaced original target", e)
	}
	status := func(disabled bool) {
		t.Helper()
		var v struct {
			Disabled      bool   `json:"disabled"`
			PackageDigest string `json:"package_digest"`
		}
		if json.Unmarshal(run(0, "skills", "status-reviewed", proof.Name, "--workspace", targetWorkspace, "--json"), &v) != nil || v.Disabled != disabled || v.PackageDigest != proof.PackageDigest {
			t.Fatal("cold target status mismatch")
		}
	}
	status(true)
	run(cli.ExitFailed, "skills", "enable-reviewed", proof.Name, "--workspace", targetWorkspace, "--expect-package-digest", "sha256:"+strings.Repeat("f", 64), "--json")
	status(true)
	run(0, "skills", "enable-reviewed", proof.Name, "--workspace", targetWorkspace, "--expect-package-digest", proof.PackageDigest, "--json")
	status(false)
	proveB98ReferenceSample(t, targetWorkspace, targetState, proof, bodies, run)
	if after != nil {
		after(t, referenceTransferTarget{f.binary, targetWorkspace, targetState, home, proof, bodies, run})
	}
	fresh, e := svc.GetTask(ctx, scope, proof.Source.TaskID)
	if e != nil || !reflect.DeepEqual(fresh, sourceTask) {
		t.Fatal("original Task changed", e)
	}
	for i, id := range ids {
		after, e := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, id, true)
		if e != nil || !reflect.DeepEqual(original[i].Events, after.Events) {
			t.Fatal("original source journal changed", e)
		}
	}
	for i, file := range proof.Files {
		b, e := os.ReadFile(filepath.Join(scope.Workspace, "candidate-skill", proof.Name, file.Path))
		if e != nil || string(b) != bodies[i] {
			t.Fatal("source changed", e)
		}
	}
	if _, e = os.Lstat(filepath.Join(scope.Workspace, ".agent", "skills")); !os.IsNotExist(e) {
		t.Fatal("source skill unexpectedly installed")
	}
	b, e := os.ReadFile(unrelated)
	afterInfo, e2 := os.Lstat(unrelated)
	if e != nil || e2 != nil || string(b) != "target original sentinel" || !os.SameFile(unrelatedInfo, afterInfo) {
		t.Fatal("unrelated target changed", e, e2)
	}
	t.Log("actual cross-workspace disabled exact candidate; source config absent, separate enable, exact reference read and new approved command in target; all three original journals, Task and unrelated target sentinel unchanged")
}
