//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func reviewActualLearningAuthorDraftCLI(t *testing.T, binary, workspace, sourceState, targetState, home, configPath, commandDigest string, cfg config.Config, exploration formalExplorationEvidence) app.TaskDefinition {
	t.Helper()
	hash, err := app.WorkspaceHash(workspace, cfg)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"skills", "review-author-draft", string(exploration.RunID), "--workspace", workspace, "--source-state-dir", sourceState, "--state-dir", targetState, "--config", configPath, "--expect-workspace-hash", hash, "--command-digest", commandDigest, "--candidate-name", learnSkillName, "--check-id", formalLearningCriterionID, "--max-model-requests", "4", "--json"}
	if entries, err := os.ReadDir(targetState); err != nil || len(entries) != 0 {
		t.Fatal("target fixture state not empty before preview", err)
	}
	run := func(want int, a []string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, a...)
		cmd.Dir = workspace
		cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		raw, err := cmd.Output()
		code := 0
		if err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				t.Fatal(err)
			}
			code = ee.ExitCode()
		}
		if code != want || want != 0 && len(raw) != 0 {
			t.Fatalf("actual original-learning author draft CLI exit=%d expected=%d %s", code, want, stderr.String())
		}
		return raw
	}
	raw := run(0, args)
	var d struct {
		ReviewOnly        bool               `json:"review_only"`
		CandidateCreated  bool               `json:"candidate_created"`
		TaskCreated       bool               `json:"task_created"`
		ReviewDigest      string             `json:"review_digest"`
		CandidatePath     string             `json:"candidate_path"`
		ConfigFingerprint string             `json:"config_fingerprint"`
		MaxModelRequests  uint64             `json:"max_model_requests"`
		Definition        app.TaskDefinition `json:"task_definition"`
		ArgumentShape     []string           `json:"argument_shape"`
	}
	if json.Unmarshal(raw, &d) != nil || bytes.Count(raw, []byte("\n")) != 1 || !d.ReviewOnly || d.CandidateCreated || d.TaskCreated || !contract.ValidEvidenceDigest(d.ReviewDigest) || d.CandidatePath != learnSkillRelative || d.ConfigFingerprint != cfg.Fingerprint() || d.MaxModelRequests != 4 ||
		!reflect.DeepEqual(d.ArgumentShape, []string{"./fixture-cli", exploration.Mode, "<ARG_1>"}) || !strings.Contains(d.Definition.Goal, exploration.HelpRef.SHA256) || !strings.Contains(d.Definition.Goal, exploration.SuccessRef.SHA256) {
		t.Fatalf("author draft does not preserve only reviewed source coordinates and sanitized shape: %s", raw)
	}
	want := contract.AcceptanceCriterion{ID: formalLearningCriterionID, Statement: formalLearningCriterionStatement, Required: true, Checks: []string{formalLearningCriterionID}}
	if !reflect.DeepEqual(d.Definition.Criteria, []contract.AcceptanceCriterion{want}) || !reflect.DeepEqual(d.Definition.Acceptance, []string{formalLearningCriterionStatement}) {
		t.Fatal("author draft lacks independent fixed program acceptance")
	}
	for _, private := range []string{workspace, sourceState, targetState, home, "a.txt", "apple-a", "zebra-a", "e2e-task-fixture"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("author draft exposed original path, input or credential")
		}
	}
	if repeat := run(0, args); !bytes.Equal(raw, repeat) {
		t.Fatal("same original observation did not produce deterministic review draft")
	}
	for _, tc := range []struct {
		flag, value string
		exit        int
	}{
		{"--command-digest", "sha256:" + strings.Repeat("a", 64), 4},
		{"--source-state-dir", targetState, 4},
		{"--check-id", "not-configured", 4},
		{"--max-model-requests", "0", 2},
		{"--candidate-name", "../escape", 2},
	} {
		bad := append([]string{}, args...)
		for i := range bad {
			if bad[i] == tc.flag {
				bad[i+1] = tc.value
				break
			}
		}
		run(tc.exit, bad)
	}
	run(2, append(append([]string{}, args...), "--json"))
	if entries, err := os.ReadDir(targetState); err != nil || len(entries) != 0 {
		t.Fatal("author review created task/lock/state files", err)
	}
	if _, err := os.Lstat(filepath.Join(workspace, learnSkillRelative)); !os.IsNotExist(err) {
		t.Fatal("author review wrote candidate", err)
	}
	return d.Definition
}
