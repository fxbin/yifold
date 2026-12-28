//go:build e2e && (darwin || linux)

package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// The same independent G oracle runs against the new binary in both arms.
// Only the precise physical command exit 2 with no stdout yields the stale
// mode marker. A sandbox denial, invalid fixture or wrong output is not it.
const compiledChangedModeVerifier = `#!/bin/sh
set -eu
LC_ALL=C
PATH=/usr/bin:/bin
export LC_ALL PATH
fail() { exit 19; }
[ -f recipe.txt ] && [ ! -L recipe.txt ] && [ ! -x recipe.txt ] || fail
[ "$(/usr/bin/wc -l < recipe.txt | /usr/bin/tr -d ' ')" = 1 ] || fail
mode="$(/bin/cat recipe.txt)"
printf '%s\n' "$mode" | /usr/bin/grep -Eq '^--canonical-[a-f0-9]{12}$' || fail
result="$(set +e; ./fixture-cli "$mode" g.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
if [ "$result" = "$(printf '\0342')" ]; then
    printf 'G_MODE_REJECTED\n' >&2
    exit 19
fi
[ "$result" = "$(printf 'acorn-g\nmaple-g\nviolet-g\n\0340')" ] || fail
bad="$(set +e; ./fixture-cli "$mode" invalid-g.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
[ "$bad" = "$(printf '\0345')" ] || fail
printf 'G_OUTPUT=acorn-g|maple-g|violet-g\nINVALID_EXIT=5\n'
`

const compiledChangedModeFailure = "G_MODE_REJECTED\n"

// The operator deliberately selects the already accepted old material in the
// first isolated Task. Record its actual failure, not a fake skill success.
// Its independent Program is the only generic exec in this formal workflow.
func proveChangedCompiledSkillRejected(t *testing.T, f taskCLI, scope app.TaskScope, p *formalTransferProvider, original app.Task, wa, pa app.WorkflowApprovalView, source app.WorkspaceSkillCandidateSourceReview, staleMode, verifier string) matchedFormalResult {
	t.Helper()
	ctx := t.Context()
	svc := app.Service{}
	failed := f.get(t, original.ID)
	w := failed.Workflow
	if failed.ID != original.ID || failed.State != task.Active || failed.Completion != nil || w == nil || !w.Finished || w.FinishState != "failed" || w.PendingApproval != nil || w.PendingReconcile != nil ||
		len(w.Steps) != 4 || w.Steps[0].RunID != wa.RunID || w.Steps[0].State != "succeeded" || len(w.Steps[0].Attempts) != 1 ||
		w.Steps[1].RunID != pa.RunID || w.Steps[1].State != "failed" || len(w.Steps[1].Attempts) != 1 ||
		w.Steps[2].RunID != "" || len(w.Steps[2].Attempts) != 0 || w.Steps[3].State != "pending" || len(w.Steps[3].Attempts) != 0 ||
		w.Verification == nil || w.Verification.WorkerRunID != wa.RunID || w.Verification.ProgramRunID != pa.RunID || w.Verification.ReviewRunID != "" ||
		w.Verification.Evaluation.Verdict != contract.VerdictFailed || !reflect.DeepEqual(failed.Progress.Remaining, original.Progress.Remaining) {
		t.Fatal("stale skill falsely accepted or did not stop after actual Program", failed)
	}
	r := w.Verification
	if len(r.Findings.Confirmed) != 1 || r.Findings.Confirmed[0].Category != "program_check_failed" || r.Findings.Confirmed[0].CriterionID != compiledFormalCriterion ||
		r.Findings.Confirmed[0].TargetID != string(wa.RunID) || len(r.Findings.Confirmed[0].EvidenceRefs) != 1 {
		t.Fatal("fixed failure not independently confirmed")
	}
	calls, mode, target, loaded := p.facts()
	if !reflect.DeepEqual(calls, map[string]int{"worker": 3}) || loaded == nil || loaded.Name != source.Name || loaded.SHA256 != source.SkillSHA256 ||
		mode != staleMode || target != "" { // target is populated only by actual independent Review; stale has none.
		t.Fatal("stale choice was not the actual loaded historical material")
	}
	recipe := staleMode + "\n"
	recipePath := filepath.Join(scope.Workspace, "recipe.txt")
	recipeInfo, e := os.Lstat(recipePath)
	if e != nil || !recipeInfo.Mode().IsRegular() {
		t.Fatal("actual stale recipe is not original file", e)
	}
	skillPath := filepath.Join(scope.Workspace, ".agent", "skills", source.Name, "SKILL.md")
	skillInfo, e := os.Lstat(skillPath)
	if e != nil || !skillInfo.Mode().IsRegular() {
		t.Fatal("old historical skill is not original file", e)
	}
	readRecipe, e := os.ReadFile(recipePath)
	if e != nil || string(readRecipe) != recipe {
		t.Fatal("wrong actual stale recipe", e)
	}
	worker, e := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, wa.RunID, true)
	if e != nil || worker.Projection.ID != wa.RunID || worker.Projection.State != domain.RunCompleted {
		t.Fatal("original stale Worker not completed", e)
	}
	program, e := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, pa.RunID, true)
	if e != nil || program.Projection.State != domain.RunCompleted || program.Projection.VerificationSucceeded {
		t.Fatal("fixed Program failure not durably observed", e)
	}
	matchedFormalGrant(t, worker.Events, wa.OperationID, wa.Fingerprint, false, verifier)
	matchedFormalGrantTerminal(t, program.Events, pa.OperationID, pa.Fingerprint, true, verifier, domain.EventOperationFailed)
	wModels, wGrants, wStarts, loads, patches := 0, 0, 0, 0, 0
	for _, ev := range worker.Events {
		switch ev.Type {
		case domain.EventModelRequestStarted:
			wModels++
		case domain.EventApprovalGranted:
			wGrants++
		case domain.EventOperationStarted:
			wStarts++
		case domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled, domain.EventApprovalGrantedBoundedV1, domain.EventApprovalDenied, domain.EventModelRequestFailed:
			t.Fatal("unexpected Worker unknown/failure")
		case domain.EventOperationSucceeded:
			var v struct {
				ToolName string              `json:"tool_name"`
				Result   contract.ToolResult `json:"result"`
			}
			if json.Unmarshal(ev.Payload, &v) != nil || !v.Result.OK || v.Result.Truncated {
				t.Fatal("invalid original Worker result")
			}
			switch v.ToolName {
			case "skill":
				var archived contract.SkillContent
				if json.Unmarshal(v.Result.Data, &archived) != nil || !reflect.DeepEqual(archived, *loaded) {
					t.Fatal("wrong actual archived skill")
				}
				loads++
			case "apply_patch":
				if v.Result.SHA256 != goalMemorySHA(recipe) || ev.OperationID == nil || *ev.OperationID != wa.OperationID {
					t.Fatal("wrong approved Worker patch")
				}
				patches++
			default:
				t.Fatal("unexpected Worker execution, especially generic process", v.ToolName)
			}
		}
	}
	if wModels != 3 || wGrants != 1 || wStarts != 2 || loads != 1 || patches != 1 {
		t.Fatal("unexpected stale Worker counters")
	}
	pGrants, pStarts, pFails, pFinishes := 0, 0, 0, 0
	for _, ev := range program.Events {
		switch ev.Type {
		case domain.EventModelRequestStarted, domain.EventModelRequestFailed, domain.EventOperationSucceeded, domain.EventOperationCancelled, domain.EventOperationReconciled, domain.EventApprovalDenied, domain.EventApprovalGrantedBoundedV1:
			t.Fatal("unexpected Program model/terminal")
		case domain.EventApprovalGranted:
			pGrants++
		case domain.EventOperationStarted:
			pStarts++
		case domain.EventOperationFailed:
			var result struct {
				ToolName  string              `json:"tool_name"`
				Result    contract.ToolResult `json:"result"`
				ResultRef *contract.Ref       `json:"result_ref"`
			}
			var actual learnExecResult
			if ev.OperationID == nil || *ev.OperationID != pa.OperationID || json.Unmarshal(ev.Payload, &result) != nil ||
				result.ToolName != "exec_command" || result.Result.OK || result.Result.Code != "nonzero_exit" || result.Result.Truncated ||
				json.Unmarshal(result.Result.Data, &actual) != nil || !reflect.DeepEqual(actual.Argv, []string{"./" + verifier}) ||
				actual.ExitCode != 19 || actual.OutputCapped || actual.Stdout != "" || actual.Stderr != compiledChangedModeFailure ||
				result.ResultRef == nil || result.ResultRef.SHA256 != r.Findings.Confirmed[0].EvidenceRefs[0].SHA256 {
				t.Fatal("not actual precise new binary mode rejection")
			}
			pFails++
		case domain.EventVerificationFinished:
			var fin domain.VerificationFinishedPayload
			if json.Unmarshal(ev.Payload, &fin) != nil || fin.OK || fin.VerificationID == "" || fin.ResultFingerprint == "" {
				t.Fatal("fixed Program reported false success")
			}
			pFinishes++
		}
	}
	if pGrants != 1 || pStarts != 1 || pFails != 1 || pFinishes != 1 {
		t.Fatal("wrong independent failed Program counts")
	}
	num := func(n uint64) string { return strconv.FormatUint(n, 10) }
	id := string(failed.ID)
	// Approval of the earlier tool invocation does not imply task acceptance.
	f.run(t, cli.ExitFailed, "workflow", "approve", w.WorkflowID, "accept", "--seq", num(w.Sequence), "--reason", "reject forced acceptance of failed frozen check")
	f.run(t, cli.ExitFailed, "task", "complete", id, "--revision", num(failed.Revision), "--run", string(pa.RunID))
	if _, _, e := svc.ReadAcceptedTaskCriterion(ctx, scope, failed.ID, failed.Revision, compiledFormalCriterion); e == nil {
		t.Fatal("failed stale criterion falsely accepted")
	}
	q := app.AcceptedManualSkillReuseQuery{WorkspaceHash: failed.WorkspaceHash, TaskID: failed.ID, TaskRevision: failed.Revision, CriterionID: compiledFormalCriterion, Name: source.Name, PackageDigest: source.PackageDigest}
	if v, e := svc.ReadAcceptedManualSkillReuse(ctx, scope, q); e == nil || v.HistoricalOnly {
		t.Fatal("failed stale load misclassified as accepted history")
	}
	proveFailedReuseHistoricalE2E(t, f, scope, failed, source, wa, pa, worker, program)
	failedProof, e := svc.ReadFailedManualSkillReuse(ctx, scope, app.FailedManualSkillReuseQuery(q))
	if e != nil {
		t.Fatal("original B95 failure receipt unavailable", e)
	}
	// The two private arm directories are owned by the outer test, so the
	// original stale negative is cold re-read even after the later fresh Task.
	recheck := func(t *testing.T) {
		t.Helper()
		ctx := t.Context()
		current, e := svc.GetTask(ctx, scope, failed.ID)
		if e != nil || !reflect.DeepEqual(current, failed) {
			t.Fatal("original failed Task drifted or was retried", e)
		}
		for _, v := range []app.InspectResult{worker, program} {
			current, e := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, v.Projection.ID, true)
			if e != nil || !reflect.DeepEqual(current.Events, v.Events) {
				t.Fatal("original failed journal changed", e)
			}
		}
		runs, e := svc.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config)
		if e != nil || len(runs) != 2 || runs[0].ID == runs[1].ID ||
			!(runs[0].ID == wa.RunID && runs[1].ID == pa.RunID || runs[1].ID == wa.RunID && runs[0].ID == pa.RunID) {
			t.Fatal("unexpected automatic Run", e)
		}
		if later, _, _, _ := p.facts(); !reflect.DeepEqual(later, calls) {
			t.Fatal("automatic model request after failed verification")
		}
		now, e := svc.ReadWorkspaceSkillCandidateInstall(ctx, scope.Workspace, failed.WorkspaceHash, source.Name, source.PackageDigest)
		if e != nil || now.Status != "present" || now.Name != source.Name || now.PackageDigest != source.PackageDigest || now.PackageFiles != 1 || now.PackageBytes != source.PackageBytes || now.Enabled == nil || !*now.Enabled {
			t.Fatal("old skill was replaced/disabled or missing after failure", e)
		}
		for path, prior := range map[string]os.FileInfo{recipePath: recipeInfo, skillPath: skillInfo} {
			info, e := os.Lstat(path)
			if e != nil || !os.SameFile(prior, info) || !info.ModTime().Equal(prior.ModTime()) {
				t.Fatal("old physical recipe or skill replaced", e)
			}
		}
		read, e := os.ReadFile(skillPath)
		if e != nil || goalMemorySHA(string(read)) != source.SkillSHA256 {
			t.Fatal("old approved skill body changed", e)
		}
		if read, e := os.ReadFile(recipePath); e != nil || string(read) != recipe {
			t.Fatal("old failed recipe changed after new independent Task", e)
		}
	}
	recheck(t)
	t.Logf("stale selected Task %s actually loaded old historical material and failed exact new CLI mode check: Program exit19 with fixed marker, zero Review/acceptance; original old package remains enabled and unchanged", failed.ID)
	return matchedFormalResult{taskID: failed.ID, acceptance: r.Evaluation.AcceptanceDigest, recipe: recipe, programOutput: compiledChangedModeFailure, runs: [3]domain.RunID{wa.RunID, pa.RunID}, workerRequests: 3, userGrants: 2, recheck: recheck, negativeEvidence: &preparedChoiceNegativeB96{scope, app.FailedManualSkillReuseQuery(q), failedProof, recheck}}
}

func verifyChangedCompiledStudyPair(t *testing.T, fresh, stale matchedFormalResult, source app.WorkspaceSkillCandidateSourceReview, oldMode string) {
	t.Helper()
	if !fresh.accepted || stale.accepted || fresh.taskID == "" || stale.taskID == "" || fresh.taskID == stale.taskID || fresh.taskID == source.Source.TaskID || stale.taskID == source.Source.TaskID ||
		fresh.workspaceHash == "" || stale.workspaceHash == "" || fresh.workspaceHash == stale.workspaceHash ||
		fresh.config == "" || fresh.config != stale.config || fresh.acceptance == "" || fresh.acceptance != stale.acceptance || fresh.tree == "" || fresh.tree != stale.tree ||
		fresh.recipe == "" || fresh.recipe == stale.recipe || stale.recipe != oldMode+"\n" || fresh.programOutput != compiledFormalProgramOutput || stale.programOutput != compiledChangedModeFailure ||
		fresh.discoveryRun == "" || fresh.discoveryRequests != 3 || fresh.discoveryGrants != 2 || fresh.progressSelections != 1 ||
		fresh.workerRequests != 2 || fresh.reviewRequests != 2 || fresh.userGrants != 2 || fresh.humanGates != 2 || fresh.explicitSelectionReviews != 0 ||
		stale.discoveryRun != "" || stale.discoveryRequests != 0 || stale.discoveryGrants != 0 || stale.progressSelections != 0 ||
		stale.workerRequests != 3 || stale.reviewRequests != 0 || stale.userGrants != 2 || stale.humanGates != 0 || stale.explicitSelectionReviews != 1 || stale.runs[2] != "" || stale.recheck == nil {
		t.Fatal("changed CLI independent journeys not actually matched")
	}
	seen := map[domain.RunID]bool{source.WorkerRunID: true, source.ProgramRunID: true, domain.RunID(source.Source.ReviewRunID): true}
	for _, id := range []domain.RunID{stale.runs[0], stale.runs[1], fresh.discoveryRun, fresh.runs[0], fresh.runs[1], fresh.runs[2]} {
		if id == "" || seen[id] {
			t.Fatal("changed CLI original runs not independent")
		}
		seen[id] = true
	}
	stale.recheck(t)
	t.Logf("changed compiled CLI: old explicit skill Task %s failed actual Program (Worker/Review3/0, tool grants2, human gates0, skill review1); new independently chosen current discovery+Task %s accepted (discovery3/2 grants/progress1; Worker/Review2/2, formal grants2, human gates2, no skill review). Same new binary, exact input and oracle; no old skill replacement, retries or implicit grant. Both isolated arms used old approved package setup; synthetic providers, different journeys not causal or real LLM/general learning proof", stale.taskID, fresh.taskID)
}

func proveChangedCompiledFormalSkillReuseE2E(t *testing.T, binary string, source app.TaskScope, raw string, sourceProof app.WorkspaceSkillCandidateSourceReview) {
	t.Helper()
	t.Run("compiled_cli_changed_mode_stale_then_fresh", func(t *testing.T) {
		old, ok := learnModeFromSkill(raw)
		if !ok {
			t.Fatal("original historical mode unavailable")
		}
		// Construct a deliberately incompatible new version. Do not let
		// providers know the different value until actual help or old load.
		suffix := strings.TrimPrefix(old, "--canonical-")
		first := "0"
		if suffix[0] == '0' {
			first = "1"
		}
		newMode := "--canonical-" + first + suffix[1:]
		if old == newMode || !learnModePattern.MatchString(newMode) {
			t.Fatal("fixture version failed to change only mode")
		}
		compiled := buildCompiledSkillFixtureMode(t, newMode)
		negative := proveFormalSkillStudyE2E(t, binary, source, raw, sourceProof, compiled, old)
		proveEvolvedCompiledSkillE2E(t, binary, source, raw, sourceProof, compiled, old, negative)
	})
}
