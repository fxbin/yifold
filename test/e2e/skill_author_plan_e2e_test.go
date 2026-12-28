//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

type formalAuthorPreparedInput struct {
	Created  app.Task
	Plan     app.TaskPlan
	Prepared app.Task
}

func prepareActualReviewedAuthorPlanCLI(t *testing.T, binary, workspace, home string, created app.Task, originalCreateArgs []string, variant ...*formalLearningVariant) formalAuthorPreparedInput {
	t.Helper()
	spec := chooseFormalLearningVariant(variant)
	if len(originalCreateArgs) < 3 || originalCreateArgs[0] != "skills" || originalCreateArgs[1] != "create-reviewed-author-task" {
		t.Fatal("need exact original author creation CLI scope")
	}
	base := append([]string{}, originalCreateArgs[2:]...)
	run := func(want int, action string, args []string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, append([]string{"skills", action}, args...)...)
		cmd.Dir = workspace
		cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		raw, e := cmd.Output()
		code := 0
		if e != nil {
			var ee *exec.ExitError
			if !errors.As(e, &ee) {
				t.Fatal(e)
			}
			code = ee.ExitCode()
		}
		if code != want || want != 0 && len(raw) != 0 {
			t.Fatalf("original reviewed author plan %s exit=%d expected=%d %s", action, code, want, stderr.String())
		}
		return raw
	}
	with := func(a []string, flag, value string) []string {
		b := append([]string{}, a...)
		for i := range b {
			if b[i] == flag && i+1 < len(b) {
				b[i+1] = value
				return b
			}
		}
		t.Fatal("missing test flag", flag)
		return nil
	}
	var review app.SkillAuthorPlanReview
	if json.Unmarshal(run(0, "review-author-plan", base), &review) != nil || !review.ReviewOnly || !contract.ValidEvidenceDigest(review.ReviewDigest) || !contract.ValidEvidenceDigest(review.OriginalClaimDigest) || review.Plan.TaskID != created.ID || review.Plan.TaskRevision != 1 || review.Plan.ExpectedDefinitionRevision != 0 || review.Plan.Definition.MaxModelRequests != 4 || len(review.Plan.Definition.Nodes) != 4 {
		t.Fatal("exact original author plan review missing")
	}
	if !bytes.Equal(run(0, "review-author-plan", base), run(0, "review-author-plan", base)) {
		t.Fatal("unchanged author plan review not deterministic")
	}
	run(4, "review-author-plan", with(base, "--max-model-requests", "5"))
	raw := append(append([]string{}, base...), "--expect-plan-review-digest", review.ReviewDigest)
	run(4, "prepare-reviewed-author-plan", with(raw, "--expect-plan-review-digest", "sha256:"+strings.Repeat("f", 64)))
	var prepared app.SkillAuthorPlanObservation
	if json.Unmarshal(run(0, "prepare-reviewed-author-plan", raw), &prepared) != nil || prepared.Status != "prepared_observed" || prepared.TaskID != created.ID || prepared.PlanDigest != review.Plan.Digest || prepared.Current == nil || prepared.Current.WorkflowBinding == nil || prepared.Current.WorkflowBinding.Attached || prepared.Current.WorkflowBinding.MaxModelRequests != 4 || prepared.Current.WorkflowBinding.AuthorizedRevision != created.Revision || prepared.Current.WorkflowBinding.DefinitionRevision != 1 || prepared.Current.WorkflowBinding.ConfigFingerprint != review.ConfigFingerprint || prepared.Current.WorkflowBinding.ReviewedPlanDigest != review.Plan.Digest || prepared.Current.Completion != nil || !reflect.DeepEqual(prepared.Current.Definition, created.Definition) {
		t.Fatal("one explicit original prepare failed exact anchor")
	}
	coldBase := []string{}
	for i := 0; i < len(base); i++ {
		if base[i] == "--expect-workspace-hash" || base[i] == "--candidate-name" || base[i] == "--check-id" || base[i] == "--max-model-requests" {
			i++
			continue
		}
		coldBase = append(coldBase, base[i])
	}
	cold := append(coldBase, "--expect-plan-digest", review.Plan.Digest)
	var read app.SkillAuthorPlanObservation
	if json.Unmarshal(run(0, "read-author-plan", cold), &read) != nil || !reflect.DeepEqual(read, prepared) {
		t.Fatal("original cold plan proof drifted")
	}
	run(4, "prepare-reviewed-author-plan", raw)
	if _, e := os.Lstat(filepath.Join(workspace, spec.Relative())); !os.IsNotExist(e) {
		t.Fatal("author preparation wrote candidate", e)
	}
	t.Logf("original author Task %s reviewed and prepared with frozen max %s (no Run/model; ordinary separate run-reviewed-plan remains required)", created.ID, strconv.FormatUint(review.Plan.Definition.MaxModelRequests, 10))
	return formalAuthorPreparedInput{Created: created, Plan: review.Plan, Prepared: *prepared.Current}
}
