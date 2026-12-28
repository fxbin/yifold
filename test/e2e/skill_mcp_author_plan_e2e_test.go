//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
)

// Called after the actual original Task claim and read-only ordinary plan proof.
// Preparation alone never starts model/worker/Program; the subsequent explicit
// author execution is checked separately and never installs the candidate.
func proveMCPAuthorPlanPreparationE2E(t *testing.T, fixture taskCLI, createArgs, readArgs []string, created app.SkillAuthorCreateObservation, plan app.TaskPlan, runDraft func(...string) (int, []byte), author *mcpAuthorProviderB95) {
	t.Helper()
	reviewArgs := append([]string{}, createArgs...)
	reviewArgs[1] = "review-mcp-author-plan"
	c, raw := runDraft(reviewArgs...)
	var review app.SkillAuthorPlanReview
	if c != cli.ExitOK || json.Unmarshal(raw, &review) != nil || !review.ReviewOnly || review.OriginalAuthorReviewDigest != created.ReviewDigest || !contract.ValidEvidenceDigest(review.ReviewDigest) || !contract.ValidEvidenceDigest(review.OriginalClaimDigest) || !reflect.DeepEqual(review.Plan, plan) || review.Plan.Definition.MaxModelRequests != 4 {
		t.Fatalf("original MCP-specific author plan review failed: %d", c)
	}
	if c, again := runDraft(reviewArgs...); c != cli.ExitOK || !bytes.Equal(raw, again) {
		t.Fatal("review changed original author plan", c)
	}
	replace := func(args []string, key, value string) []string {
		cp := append([]string{}, args...)
		for i, v := range cp {
			if v == key {
				cp[i+1] = value
				return cp
			}
		}
		t.Fatal("invalid fixture flag", key)
		return nil
	}
	wrong := replace(reviewArgs, "--max-model-requests", "5")
	if c, raw := runDraft(wrong...); c != cli.ExitFailed || len(bytes.TrimSpace(raw)) != 0 {
		t.Fatal("changed ceiling accepted", c)
	}
	wrong = replace(reviewArgs, "--mcp-observation-digest", "sha256:"+strings.Repeat("f", 64))
	if c, raw := runDraft(wrong...); c != cli.ExitFailed || len(bytes.TrimSpace(raw)) != 0 {
		t.Fatal("wrong observation accepted", c)
	}
	coldArgs := append([]string{}, readArgs...)
	coldArgs[1] = "read-mcp-author-plan"
	coldArgs = append(coldArgs, "--expect-plan-digest", plan.Digest)
	if c, raw := runDraft(coldArgs...); c != cli.ExitFailed || len(bytes.TrimSpace(raw)) != 0 {
		t.Fatal("unsaved plan reported", c)
	}
	prepareArgs := append([]string{}, reviewArgs...)
	prepareArgs[1] = "prepare-reviewed-mcp-author-plan"
	prepareArgs = append(prepareArgs, "--expect-plan-review-digest", review.ReviewDigest)
	wrong = replace(prepareArgs, "--expect-plan-review-digest", "sha256:"+strings.Repeat("f", 64))
	if c, raw := runDraft(wrong...); c != cli.ExitFailed || len(bytes.TrimSpace(raw)) != 0 {
		t.Fatal("wrong new plan review accepted", c)
	}
	if c, raw := runDraft(append(append([]string{}, prepareArgs...), "--command-digest", "sha256:"+strings.Repeat("a", 64))...); c != cli.ExitUsage || len(bytes.TrimSpace(raw)) != 0 {
		t.Fatal("mixed old/new scope flags accepted", c)
	}
	root := filepath.Join(fixture.workspace, "candidate-skill")
	path := filepath.Join(root, author.name())
	if author.manual {
		if info, e := os.Lstat(root); e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			t.Fatal("previous candidate root changed", e)
		}
	} else if e := os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
	drift := filepath.Join(path, "SKILL.md")
	if e := os.WriteFile(drift, []byte("synthetic unrelated drift"), 0600); e != nil {
		t.Fatal(e)
	}
	if c, raw := runDraft(prepareArgs...); c != cli.ExitFailed || len(bytes.TrimSpace(raw)) != 0 {
		t.Fatal("candidate drift accepted", c)
	}
	remove := []string{drift, path, root}
	if author.manual {
		remove = []string{drift, path}
	}
	for _, p := range remove {
		if e := os.Remove(p); e != nil {
			t.Fatal(e)
		}
	}
	before := fixture.get(t, created.TaskID)
	if !reflect.DeepEqual(before.Task, *created.Current) || len(before.Assignments) != 0 || before.Workflow != nil {
		t.Fatal("unreviewed plan changed task")
	}
	if c, again := runDraft(coldArgs...); c != cli.ExitFailed || len(bytes.TrimSpace(again)) != 0 {
		t.Fatal("failed prepare created saved definition", c)
	}
	c, raw = runDraft(prepareArgs...)
	var prepared app.SkillAuthorPlanObservation
	if c != cli.ExitOK || json.Unmarshal(raw, &prepared) != nil || prepared.Status != "prepared_observed" || prepared.TaskID != created.TaskID || prepared.PlanDigest != plan.Digest || prepared.OriginalAuthorReviewDigest != created.ReviewDigest || prepared.Definition == nil || prepared.Current == nil || prepared.Current.WorkflowBinding == nil || prepared.Current.WorkflowBinding.Attached || prepared.Current.WorkflowBinding.MaxModelRequests != 4 {
		t.Fatal("actual independent author plan preparation absent", c)
	}
	view := fixture.get(t, created.TaskID)
	if !reflect.DeepEqual(view.Task, *prepared.Current) || len(view.Assignments) != 0 || view.Workflow != nil {
		t.Fatal("preparation executed or attached original task")
	}
	if c, raw := runDraft(prepareArgs...); c != cli.ExitFailed || len(bytes.TrimSpace(raw)) != 0 {
		t.Fatal("duplicate author preparation accepted", c)
	}
	oldRead := append([]string{}, coldArgs...)
	oldRead[1] = "read-author-plan"
	for i, v := range oldRead {
		if v == "--mcp-observation-digest" {
			oldRead[i] = "--command-digest"
		}
	}
	oldRead = append(oldRead, "--config", fixture.config)
	if c, raw := runDraft(oldRead...); c != cli.ExitFailed || len(bytes.TrimSpace(raw)) != 0 {
		t.Fatal("legacy author plan read attributed MCP receipt", c)
	}
	// Original plan cold reads need no current config or provider; hide only this test's original config and restore exact inode.
	info, e := os.Stat(fixture.config)
	if e != nil {
		t.Fatal(e)
	}
	held := fixture.config + ".held-test-original"
	if _, e = os.Lstat(held); !os.IsNotExist(e) {
		t.Fatal("fixture hold path exists", e)
	}
	if e = os.Rename(fixture.config, held); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if _, err := os.Lstat(held); err == nil {
			if err := os.Rename(held, fixture.config); err != nil {
				t.Errorf("restore isolated original config: %v", err)
			}
		}
	})
	c, raw = runDraft(coldArgs...)
	if e = os.Rename(held, fixture.config); e != nil {
		t.Fatal(e)
	}
	var cold app.SkillAuthorPlanObservation
	afterInfo, e := os.Stat(fixture.config)
	if e != nil || !os.SameFile(info, afterInfo) || c != cli.ExitOK || json.Unmarshal(raw, &cold) != nil || !reflect.DeepEqual(cold, prepared) {
		t.Fatal("exact prepared plan cold read depended on present config", c, e)
	}
	absent := root
	if author.manual {
		absent = path
	}
	if _, e = os.Lstat(absent); !os.IsNotExist(e) {
		t.Fatal("plan preparation wrote candidate", e)
	}
	t.Logf("original MCP author plan %s explicit review and prepared exact cap4, cold config absent same original Task %s; no Run/model or candidate check execution", plan.Digest, created.TaskID)
	proveMCPAuthorExecutionB95(t, fixture, created, plan, prepared, author)
}
