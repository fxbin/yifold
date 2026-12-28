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
	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// Local expected DTO intentionally keeps this actual old command RED
// source-compilable before the production App names exist.
type failedReuseReceiptFixture struct {
	HistoricalOnly                  bool               `json:"historical_only"`
	ReviewOnly                      bool               `json:"review_only"`
	TaskNotAccepted                 bool               `json:"task_not_accepted"`
	IndependentReviewNotStarted     bool               `json:"independent_review_not_started"`
	EffectNotMeasured               bool               `json:"effect_not_measured"`
	CurrentCompatibilityNotVerified bool               `json:"current_compatibility_not_verified"`
	CausalUnfitnessNotEstablished   bool               `json:"causal_unfitness_not_established"`
	WorkspaceHash                   string             `json:"workspace_hash"`
	TaskID                          app.TaskID         `json:"task_id"`
	TaskRevision                    uint64             `json:"task_revision"`
	CriterionID                     string             `json:"criterion_id"`
	AcceptanceDigest                string             `json:"acceptance_digest"`
	WorkflowID                      string             `json:"workflow_id"`
	WorkflowSequence                uint64             `json:"workflow_sequence"`
	Name                            string             `json:"name"`
	PackageDigest                   string             `json:"package_digest"`
	PackageBytes                    int64              `json:"package_bytes"`
	SkillSHA256                     string             `json:"skill_sha256"`
	ContentDigest                   string             `json:"content_digest"`
	SourceDigest                    string             `json:"source_digest"`
	WorkerRunID                     domain.RunID       `json:"worker_run_id"`
	ProgramRunID                    domain.RunID       `json:"program_run_id"`
	WorkerTerminalSequence          uint64             `json:"worker_terminal_sequence"`
	WorkerTerminalEventHash         string             `json:"worker_terminal_event_hash"`
	ProgramTerminalSequence         uint64             `json:"program_terminal_sequence"`
	ProgramTerminalEventHash        string             `json:"program_terminal_event_hash"`
	LoadOperationID                 domain.OperationID `json:"load_operation_id"`
	LoadSucceededSequence           uint64             `json:"load_succeeded_sequence"`
	LoadSucceededEventHash          string             `json:"load_succeeded_event_hash"`
	LoadAppendedSequence            uint64             `json:"load_appended_sequence"`
	LoadAppendedEventHash           string             `json:"load_appended_event_hash"`
	FailedCheckID                   string             `json:"failed_check_id"`
	FindingID                       string             `json:"finding_id"`
	FailedOperationID               domain.OperationID `json:"failed_operation_id"`
	FailedSequence                  uint64             `json:"failed_sequence"`
	FailedEventHash                 string             `json:"failed_event_hash"`
	FailedResultSHA256              string             `json:"failed_result_sha256"`
	ExitCode                        int                `json:"exit_code"`
}

// Called only from established B93 actual stale selected Task after the
// independent fixed Program failure. No new model or fixture execution.
func proveFailedReuseHistoricalE2E(t *testing.T, f taskCLI, scope app.TaskScope, failed app.TaskView, source app.WorkspaceSkillCandidateSourceReview, wa, pa app.WorkflowApprovalView, worker, program app.InspectResult) {
	t.Helper()
	w := failed.Workflow
	if w == nil || w.Verification == nil || w.Verification.ReviewRunID != "" || len(w.Verification.Findings.Confirmed) != 1 || len(worker.Events) == 0 || len(program.Events) == 0 || failed.Completion != nil {
		t.Fatal("need exact prior actual failure")
	}
	finding := w.Verification.Findings.Confirmed[0]
	if finding.Category != "program_check_failed" || finding.CriterionID != compiledFormalCriterion || len(finding.EvidenceRefs) != 1 {
		t.Fatal("wrong confirmed required check")
	}
	var skill contract.SkillContent
	var load, appended, terminal domain.Event
	for _, ev := range worker.Events {
		if ev.Type == domain.EventOperationSucceeded {
			var r struct {
				ToolName string              `json:"tool_name"`
				Result   contract.ToolResult `json:"result"`
			}
			if json.Unmarshal(ev.Payload, &r) != nil {
				t.Fatal("malformed Worker result")
			}
			if r.ToolName == "skill" {
				if load.Seq != 0 || ev.OperationID == nil || !r.Result.OK || r.Result.Truncated || json.Unmarshal(r.Result.Data, &skill) != nil {
					t.Fatal("ambiguous actual original selected load")
				}
				load = ev
			}
		}
		if ev.Type == domain.EventToolResultAppended && load.OperationID != nil && ev.OperationID != nil && *ev.OperationID == *load.OperationID {
			var r contract.ToolResult
			var c contract.SkillContent
			if appended.Seq != 0 || json.Unmarshal(ev.Payload, &r) != nil || !r.OK || json.Unmarshal(r.Data, &c) != nil || !reflect.DeepEqual(c, skill) {
				t.Fatal("actual loaded material not appended")
			}
			appended = ev
		}
	}
	if load.Seq == 0 || appended.Seq <= load.Seq || skill.Name != source.Name || skill.SHA256 != source.SkillSHA256 || len(skill.Resources) != 1 || skill.Resources[0].Bytes != source.PackageBytes {
		t.Fatal("exact actual load absent")
	}
	content, e := skills.ReviewedManualContentDigest(skill)
	if e != nil {
		t.Fatal(e)
	}
	resultSHA := ""
	for _, ev := range program.Events {
		if ev.Type != domain.EventOperationFailed {
			continue
		}
		var r struct {
			ToolName  string              `json:"tool_name"`
			Result    contract.ToolResult `json:"result"`
			ResultRef *contract.Ref       `json:"result_ref"`
		}
		var out learnExecResult
		if terminal.Seq != 0 || ev.OperationID == nil || *ev.OperationID != pa.OperationID || json.Unmarshal(ev.Payload, &r) != nil || r.ToolName != "exec_command" || r.Result.OK || r.Result.Code != "nonzero_exit" || r.Result.Truncated || r.ResultRef == nil || json.Unmarshal(r.Result.Data, &out) != nil || out.ExitCode != 19 || out.Stderr != compiledChangedModeFailure || out.OutputCapped || r.ResultRef.SHA256 != finding.EvidenceRefs[0].SHA256 {
			t.Fatal("exact original direct failed check absent")
		}
		terminal, resultSHA = ev, r.ResultRef.SHA256
	}
	if terminal.Seq == 0 {
		t.Fatal("missing original failure")
	}
	wt, pt := worker.Events[len(worker.Events)-1], program.Events[len(program.Events)-1]
	want := failedReuseReceiptFixture{HistoricalOnly: true, ReviewOnly: true, TaskNotAccepted: true, IndependentReviewNotStarted: true, EffectNotMeasured: true, CurrentCompatibilityNotVerified: true, CausalUnfitnessNotEstablished: true,
		WorkspaceHash: failed.WorkspaceHash, TaskID: failed.ID, TaskRevision: failed.Revision, CriterionID: compiledFormalCriterion, AcceptanceDigest: failed.Definition.AcceptanceDigest, WorkflowID: w.WorkflowID, WorkflowSequence: w.Sequence,
		Name: source.Name, PackageDigest: source.PackageDigest, PackageBytes: source.PackageBytes, SkillSHA256: skill.SHA256, ContentDigest: content, SourceDigest: skill.SourceDigest,
		WorkerRunID: wa.RunID, ProgramRunID: pa.RunID, WorkerTerminalSequence: wt.Seq, WorkerTerminalEventHash: wt.EventHash, ProgramTerminalSequence: pt.Seq, ProgramTerminalEventHash: pt.EventHash,
		LoadOperationID: *load.OperationID, LoadSucceededSequence: load.Seq, LoadSucceededEventHash: load.EventHash, LoadAppendedSequence: appended.Seq, LoadAppendedEventHash: appended.EventHash,
		FailedCheckID: compiledFormalCriterion, FindingID: finding.ID, FailedOperationID: *terminal.OperationID, FailedSequence: terminal.Seq, FailedEventHash: terminal.EventHash, FailedResultSHA256: resultSHA, ExitCode: 19}
	home, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	readCLI := func(wantExit int, args []string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, f.binary, args...)
		cmd.Dir = scope.Workspace
		cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		raw, e := cmd.Output()
		code := 0
		if e != nil {
			var exit *exec.ExitError
			if !errors.As(e, &exit) {
				t.Fatal(e)
			}
			code = exit.ExitCode()
		}
		if code != wantExit || wantExit != 0 && len(raw) != 0 || wantExit == 0 && stderr.Len() != 0 {
			t.Fatalf("actual failed reuse CLI exit=%d want=%d: %s", code, wantExit, stderr.String())
		}
		return raw
	}
	args := []string{"skills", "review-failed-reuse", source.Name, "--workspace", scope.Workspace, "--state-dir", scope.StateDir, "--expect-workspace-hash", failed.WorkspaceHash, "--expect-package-digest", source.PackageDigest, "--task-id", string(failed.ID), "--task-revision", strconv.FormatUint(failed.Revision, 10), "--criterion-id", compiledFormalCriterion, "--json"}
	proof := func() []byte {
		t.Helper()
		raw := readCLI(cli.ExitOK, args)
		var got failedReuseReceiptFixture
		var fields, mapWant map[string]json.RawMessage
		body, e := json.Marshal(want)
		if e != nil || json.Unmarshal(body, &mapWant) != nil || json.Unmarshal(raw, &got) != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != len(mapWant) || bytes.Count(raw, []byte("\n")) != 1 || !reflect.DeepEqual(got, want) {
			t.Fatal("actual historical failure witness differs: ", string(raw))
		}
		for k := range fields {
			if _, ok := mapWant[k]; !ok {
				t.Fatal("extra/missing JSON key")
			}
		}
		for _, private := range []string{scope.Workspace, scope.StateDir, home, skill.Instructions, "G_MODE_REJECTED", "--canonical-", "./fixture-cli", "./verify-", "e2e-task-fixture"} {
			if strings.Contains(string(raw), private) {
				t.Fatal("unexpected private/raw data")
			}
		}
		return raw
	}
	original := proof()
	with := func(key, value string) []byte {
		t.Helper()
		a := append([]string{}, args...)
		for i, k := range a {
			if k == key && i+1 < len(a) {
				a[i+1] = value
				return readCLI(cli.ExitFailed, a)
			}
		}
		t.Fatal("missing flag")
		return nil
	}
	for _, x := range [][2]string{{"--task-id", string(domain.NewID("task"))}, {"--task-revision", strconv.FormatUint(failed.Revision+1, 10)}, {"--expect-package-digest", "sha256:" + strings.Repeat("f", 64)}, {"--expect-workspace-hash", "sha256:" + strings.Repeat("f", 64)}, {"--criterion-id", "unselected"}} {
		with(x[0], x[1])
	}
	wrong := append([]string{}, args...)
	wrong[2] = "other-fixture"
	readCLI(cli.ExitFailed, wrong)
	readCLI(cli.ExitUsage, append(append([]string{}, args...), "--config", "/not-required"))
	readCLI(cli.ExitUsage, append(append([]string{}, args...), "--json"))
	positiveRoute := append([]string{}, args...)
	positiveRoute[1] = "review-accepted-reuse"
	readCLI(cli.ExitFailed, positiveRoute)
	// Only the test's installed package is moved to a retained temporary path.
	// Compare exact cold proof while physically absent, restore its original
	// inode before the actual existing B93 enabled-package recheck.
	installed := filepath.Join(scope.Workspace, ".agent", "skills", source.Name)
	file := filepath.Join(installed, "SKILL.md")
	dirInfo, e := os.Lstat(installed)
	if e != nil || !dirInfo.IsDir() {
		t.Fatal("owned package absent", e)
	}
	fileInfo, e := os.Lstat(file)
	if e != nil || !fileInfo.Mode().IsRegular() {
		t.Fatal("owned skill absent", e)
	}
	oldRaw, e := os.ReadFile(file)
	if e != nil || goalMemoryRefSHA(oldRaw) != source.SkillSHA256 {
		t.Fatal("old raw package wrong", e)
	}
	retained := filepath.Join(t.TempDir(), "retained-original")
	if _, e = os.Lstat(retained); !os.IsNotExist(e) {
		t.Fatal("retain destination exists", e)
	}
	if e = os.Rename(installed, retained); e != nil {
		t.Fatal(e)
	}
	restored := false
	restore := func() {
		t.Helper()
		if restored {
			return
		}
		i, e := os.Lstat(retained)
		if e != nil || !os.SameFile(i, dirInfo) {
			t.Fatal("retained original identity differs", e)
		}
		if _, e = os.Lstat(installed); !os.IsNotExist(e) {
			t.Fatal("cold read created package")
		}
		if e = os.Rename(retained, installed); e != nil {
			t.Fatal(e)
		}
		restored = true
	}
	defer restore()
	if _, e = os.Lstat(installed); !os.IsNotExist(e) {
		t.Fatal("old package not actually absent", e)
	}
	if got := proof(); !bytes.Equal(got, original) {
		t.Fatal("historical evidence required current package")
	}
	if _, e = os.Lstat(installed); !os.IsNotExist(e) {
		t.Fatal("cold proof recreated original installed path", e)
	}
	restore()
	if got := proof(); !bytes.Equal(got, original) {
		t.Fatal("historical evidence changed after restore")
	}
	i, e := os.Lstat(file)
	if e != nil || !os.SameFile(fileInfo, i) || !i.ModTime().Equal(fileInfo.ModTime()) {
		t.Fatal("original raw inode/time changed", e)
	}
	now, e := os.ReadFile(file)
	if e != nil || !bytes.Equal(now, oldRaw) {
		t.Fatal("old actual skill bytes changed", e)
	}
	svc := app.Service{}
	current, e := svc.GetTask(t.Context(), scope, failed.ID)
	if e != nil || !reflect.DeepEqual(current, failed) {
		t.Fatal("read changed original task", e)
	}
	for _, v := range []app.InspectResult{worker, program} {
		cold, e := svc.Inspect(t.Context(), scope.Workspace, scope.StateDir, scope.Config, v.Projection.ID, true)
		if e != nil || !reflect.DeepEqual(cold.Events, v.Events) {
			t.Fatal("read changed original Journal", e)
		}
	}
	if files, e := os.ReadDir(home); e != nil || len(files) != 0 {
		t.Fatal("cold read unexpectedly created current HOME state", e)
	}
	t.Logf("actual failed selected package %s, exact prior independent Program exit19 and two original Runs, cold same with package physically absent/restored; no global invalidation or automatic selection", source.PackageDigest)
}
