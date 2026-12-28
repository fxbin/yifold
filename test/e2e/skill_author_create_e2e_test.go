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
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

func createActualReviewedAuthorTaskCLI(t *testing.T, binary, workspace, sourceState, targetState, home, configPath, commandDigest string, cfg config.Config, exploration formalExplorationEvidence, draft app.SkillAuthorDraft, variant ...*formalLearningVariant) formalAuthorPreparedInput {
	t.Helper()
	spec := chooseFormalLearningVariant(variant)
	hash, e := app.WorkspaceHash(workspace, cfg)
	if e != nil {
		t.Fatal(e)
	}
	accepted := time.Now().UTC().Format(time.RFC3339Nano)
	reason := "explicit isolated reviewed candidate author task"
	common := []string{string(exploration.RunID), "--workspace", workspace, "--source-state-dir", sourceState, "--state-dir", targetState, "--command-digest", commandDigest, "--json"}
	review := append([]string{"skills", "review-author-draft"}, common...)
	review = append(review, "--config", configPath, "--expect-workspace-hash", hash, "--candidate-name", spec.Name, "--check-id", formalLearningCriterionID, "--max-model-requests", "4")
	create := append([]string{"skills", "create-reviewed-author-task"}, common...)
	create = append(create, "--config", configPath, "--expect-workspace-hash", hash, "--candidate-name", spec.Name, "--check-id", formalLearningCriterionID, "--max-model-requests", "4", "--expect-review-digest", draft.ReviewDigest, "--accepted-at", accepted, "--reason", reason)
	cold := append([]string{"skills", "read-reviewed-author-task"}, common...)
	cold = append(cold, "--expect-review-digest", draft.ReviewDigest, "--accepted-at", accepted, "--reason", reason)
	run := func(want int, args []string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = workspace
		cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		var errOut bytes.Buffer
		cmd.Stderr = &errOut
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
			t.Fatalf("reviewed author Task CLI exit=%d want=%d stderr=%s", code, want, errOut.String())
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
		t.Fatal("test flag missing", flag)
		return nil
	}
	run(2, with(create, "--expect-review-digest", "sha256:"+strings.Repeat("0", 64)))
	run(4, with(create, "--expect-review-digest", "sha256:"+strings.Repeat("f", 64)))
	run(4, with(create, "--accepted-at", time.Now().UTC().Add(-16*time.Minute).Format(time.RFC3339Nano)))
	// Actual failure after durable claim but before SQLite create: a private isolated bad database path.
	faultState, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	faultReview := with(review, "--state-dir", faultState)
	var faultDraft app.SkillAuthorDraft
	if json.Unmarshal(run(0, faultReview), &faultDraft) != nil || faultDraft.ReviewDigest == draft.ReviewDigest {
		t.Fatal("distinct target review invalid")
	}
	badDB := filepath.Join(faultState, "workspaces", hash, "tasks.db")
	if e = os.MkdirAll(badDB, 0700); e != nil {
		t.Fatal(e)
	}
	faultCreate := with(with(create, "--state-dir", faultState), "--expect-review-digest", faultDraft.ReviewDigest)
	faultCold := with(with(cold, "--state-dir", faultState), "--expect-review-digest", faultDraft.ReviewDigest)
	run(4, faultCreate)
	var reserved app.SkillAuthorCreateObservation
	if json.Unmarshal(run(0, faultCold), &reserved) != nil || reserved.Status != "reserved" || reserved.TaskID == "" || reserved.Current != nil {
		t.Fatal("durable unknown author claim did not remain reserved")
	}
	if e = os.Remove(badDB); e != nil {
		t.Fatal(e)
	} // exact originally created empty test directory, no recursion.
	run(4, faultCreate)
	var after app.SkillAuthorCreateObservation
	if json.Unmarshal(run(0, faultCold), &after) != nil || !reflect.DeepEqual(after, reserved) {
		t.Fatal("unknown author claim retried after fault removed")
	}
	var result app.SkillAuthorCreateObservation
	if json.Unmarshal(run(0, create), &result) != nil || result.Status != "created" || result.TaskID == "" || result.Current == nil || result.Current.ID != result.TaskID || result.Current.Revision != 1 || !reflect.DeepEqual(result.Current.Definition, draft.Definition) || result.Current.WorkflowBinding != nil || result.Current.Completion != nil {
		t.Fatal("actual author task not exact review")
	}
	if _, e = os.Lstat(filepath.Join(workspace, spec.Relative())); !os.IsNotExist(e) {
		t.Fatal("creation wrote candidate", e)
	}
	var coldResult app.SkillAuthorCreateObservation
	if json.Unmarshal(run(0, cold), &coldResult) != nil || !reflect.DeepEqual(coldResult, result) {
		t.Fatal("exact original Task cold read mismatch")
	}
	run(4, create)
	// Same original observation and target with a differently valid reviewed candidate or ceiling cannot mint another claim.
	for _, x := range []struct{ flag, value string }{{"--candidate-name", "different-candidate"}, {"--max-model-requests", "5"}} {
		var changed app.SkillAuthorDraft
		if json.Unmarshal(run(0, with(review, x.flag, x.value)), &changed) != nil || changed.ReviewDigest == draft.ReviewDigest {
			t.Fatal("alternate valid review not distinct")
		}
		run(4, with(with(create, x.flag, x.value), "--expect-review-digest", changed.ReviewDigest))
	}
	// On case-insensitive filesystems real alternate path spellings refer to
	// exactly the same original source or target. A new valid review must not
	// grant a second claim, and cold read must not attribute that alias to the original.
	for _, tc := range []struct{ flag, path string }{{"--source-state-dir", sourceState}, {"--state-dir", targetState}} {
		orig, err := os.Stat(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		var alias string
		// TempDir's leaf is often a number. Change the nearest component
		// containing letters instead; require actual SameFile before use.
		for part := tc.path; part != filepath.Dir(part); part = filepath.Dir(part) {
			name := filepath.Base(part)
			alt := strings.ToUpper(name)
			if alt == name {
				alt = strings.ToLower(name)
			}
			if alt == name {
				continue
			}
			tail, err := filepath.Rel(part, tc.path)
			if err != nil {
				t.Fatal(err)
			}
			candidate := filepath.Join(filepath.Dir(part), alt, tail)
			other, err := os.Stat(candidate)
			if err == nil && os.SameFile(orig, other) {
				alias = candidate
				break
			}
		}
		if alias == "" {
			t.Logf("physical alias unavailable for %s", tc.flag)
			continue
		}
		var alternative app.SkillAuthorDraft
		if json.Unmarshal(run(0, with(review, tc.flag, alias)), &alternative) != nil || alternative.ReviewDigest == draft.ReviewDigest {
			t.Fatal("physical alias review not distinct")
		}
		run(4, with(with(create, tc.flag, alias), "--expect-review-digest", alternative.ReviewDigest))
		run(4, with(with(cold, tc.flag, alias), "--expect-review-digest", alternative.ReviewDigest))
		t.Logf("actual physical alias %s did not create second author Task", tc.flag)
	}
	if json.Unmarshal(run(0, cold), &coldResult) != nil || !reflect.DeepEqual(coldResult, result) {
		t.Fatal("original claim changed after duplicates")
	}
	t.Logf("original explicit author task %s; independently reserved fault original %s; no candidate/model/task retry", result.TaskID, reserved.TaskID)
	return prepareActualReviewedAuthorPlanCLI(t, binary, workspace, home, *result.Current, create, variant...)
}
