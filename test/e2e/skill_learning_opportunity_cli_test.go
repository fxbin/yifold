//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

func reviewActualLearningOpportunityCLI(t *testing.T, binary, workspace, state, home string, cfg config.Config, exploration formalExplorationEvidence, variant ...*formalLearningVariant) string {
	t.Helper()
	spec := chooseFormalLearningVariant(variant)
	hash, err := app.WorkspaceHash(workspace, cfg)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"skills", "review-learning-opportunities", string(exploration.RunID), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", hash, "--json"}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = workspace
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("actual headless learning opportunity command: %v, %s", err, stderr.String())
	}
	var receipt struct {
		RunID             string `json:"run_id"`
		WorkspaceHash     string `json:"workspace_hash"`
		Status            string `json:"status"`
		ReviewOnly        bool   `json:"review_only"`
		EffectNotMeasured bool   `json:"effect_not_measured"`
		CandidateCreated  bool   `json:"candidate_created"`
		Observations      []struct {
			CommandDigest string `json:"command_digest"`
			Failure       struct {
				ResultSHA256 string `json:"result_sha256"`
			} `json:"failure"`
			Help struct {
				ResultSHA256 string `json:"result_sha256"`
			} `json:"help"`
			Practice struct {
				ResultSHA256 string `json:"result_sha256"`
			} `json:"practice"`
		} `json:"observations"`
	}
	if json.Unmarshal(out, &receipt) != nil || bytes.Count(out, []byte("\n")) != 1 || receipt.RunID != string(exploration.RunID) || receipt.WorkspaceHash != hash || receipt.Status != "observed_needs_independent_review" || !receipt.ReviewOnly || !receipt.EffectNotMeasured || receipt.CandidateCreated || len(receipt.Observations) != 1 {
		t.Fatalf("actual observed learning receipt incomplete: %s", out)
	}
	o := receipt.Observations[0]
	if o.Help.ResultSHA256 != exploration.HelpRef.SHA256 || o.Practice.ResultSHA256 != exploration.SuccessRef.SHA256 || o.Failure.ResultSHA256 == "" || o.Failure.ResultSHA256 != exploration.FailureRef.SHA256 || o.CommandDigest == "" {
		t.Fatal("actual original tool receipts not bound")
	}
	for _, secret := range append([]string{workspace, state, home, exploration.Mode, "./fixture-cli", "a.txt", "e2e-task-fixture"}, spec.PrivateProbeData()...) {
		if strings.Contains(string(out), secret) {
			t.Fatalf("learning observation unexpectedly exposed private/raw data")
		}
	}
	return o.CommandDigest
}

// Check exact accepted-task binding even when the accepted author Worker has
// no qualifying help→practice sequence; an unrelated standalone Run cannot
// acquire the accepted task's proof.
func reviewAcceptedLearningAnchorCLI(t *testing.T, binary, workspace, state, home string, accepted app.TaskView, exploration formalExplorationEvidence) {
	t.Helper()
	args := []string{"skills", "review-learning-opportunities", string(accepted.Workflow.Verification.WorkerRunID), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", accepted.WorkspaceHash, "--task-id", string(accepted.ID), "--task-revision", strconv.FormatUint(accepted.Revision, 10), "--criterion-id", formalLearningCriterionID, "--json"}
	cli := func(want int, cmdArgs []string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, binary, cmdArgs...)
		c.Dir = workspace
		c.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C"}
		var errOut bytes.Buffer
		c.Stderr = &errOut
		out, err := c.Output()
		code := 0
		if err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				t.Fatal(err)
			}
			code = ee.ExitCode()
		}
		if code != want || want != 0 && len(out) != 0 {
			t.Fatalf("want %d got %d: %s", want, code, errOut.String())
		}
		return out
	}
	raw := cli(0, args)
	var r app.SkillLearningReview
	if json.Unmarshal(raw, &r) != nil || r.Source == nil || r.Source.TaskID != accepted.ID || r.Source.TaskRevision != accepted.Revision || r.Status != "none_observed" || len(r.Observations) != 0 || r.CandidateCreated {
		t.Fatalf("accepted author without learning sequence forged a candidate: %s", raw)
	}
	bad := append([]string{}, args...)
	bad[2] = string(exploration.RunID)
	cli(4, bad)
	bad = append([]string{}, args...)
	for i := range bad {
		if bad[i] == "--criterion-id" {
			bad[i+1] = "unknown-criterion"
		}
	}
	cli(4, bad)
	bad = append([]string{}, args...)
	for i := range bad {
		if bad[i] == "--expect-workspace-hash" {
			bad[i+1] = "sha256:" + strings.Repeat("a", 64)
		}
	}
	cli(4, bad)
	bad = append(append([]string{}, args...), "--json")
	cli(2, bad)
}
