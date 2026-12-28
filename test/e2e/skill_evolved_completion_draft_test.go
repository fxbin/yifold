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
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// Reuse the original changed-binary H case, but exercise the actual public
// completion-time CLI rather than the older in-process App exploration. The
// stale option, every approval, and the three terminal artifacts remain real
// original facts. The returned draft itself grants no author or tool authority.
func runEvolvedCompletionDraftB101(t *testing.T, binary, home, workspace, state, authorState, sourceConfigPath, authorConfigPath string, cfg config.Config, p *formalLearningProvider) (formalExplorationEvidence, app.SkillAuthorDraft, []byte) {
	t.Helper()
	spec := p.variant.value()
	f := subcommandCLIEnvB97{t, binary, home, workspace}
	svc := app.Service{}
	hash, err := app.WorkspaceHash(workspace, cfg)
	if err != nil {
		t.Fatal(err)
	}
	action := func(cmd string, rest ...string) []string {
		return append([]string{cmd, "--workspace", workspace, "--state-dir", state, "--config", sourceConfigPath, "--json"}, rest...)
	}
	if listing, err := os.ReadDir(authorState); err != nil || len(listing) != 0 {
		t.Fatal("author scope was not originally empty", err)
	}
	f.require(cli.ExitApproval, true, action("run", spec.ExploreTask)...)
	runs, err := svc.ListRuns(t.Context(), workspace, state, cfg)
	if err != nil || len(runs) != 1 {
		t.Fatal("expected one original actual H Run", err)
	}
	witness := formalExplorationEvidence{RunID: runs[0].ID}
	cold := func() app.InspectResult {
		t.Helper()
		v, err := svc.Inspect(t.Context(), workspace, state, cfg, witness.RunID, true)
		if err != nil || v.Projection.ID != witness.RunID || v.Projection.WorkspaceHash != hash || v.Projection.ConfigFingerprint != cfg.Fingerprint() {
			t.Fatal("original H cold scope differs", err)
		}
		return v
	}
	type terminalResult struct {
		ToolName  string              `json:"tool_name"`
		Result    contract.ToolResult `json:"result"`
		ResultRef *contract.Ref       `json:"result_ref"`
	}
	readTerminal := func(event domain.Event) (terminalResult, learnExecResult) {
		t.Helper()
		var x terminalResult
		var data learnExecResult
		if event.OperationID == nil || json.Unmarshal(event.Payload, &x) != nil || x.ToolName != "exec_command" || json.Unmarshal(x.Result.Data, &data) != nil || x.Result.Truncated || data.OutputCapped || x.ResultRef == nil || !contract.ValidEvidenceDigest(x.ResultRef.SHA256) {
			t.Fatal("original H actual result incomplete", event.Seq)
		}
		return x, data
	}
	ops := [3]domain.OperationID{}
	fps := map[string]bool{}
	fingerprints := [3]string{}
	var raw []byte
	for i := range ops {
		current := cold()
		waiting := current.Projection.PendingApproval
		if current.Projection.State != domain.RunRunning || waiting == nil || waiting.OperationID == "" || !contract.ValidEvidenceDigest(waiting.Fingerprint) || fps[waiting.Fingerprint] {
			t.Fatal("expected distinct original H approval", i)
		}
		for _, prior := range ops[:i] {
			if prior == waiting.OperationID {
				t.Fatal("reused original H operation", i)
			}
		}
		ops[i], fps[waiting.Fingerprint], fingerprints[i] = waiting.OperationID, true, waiting.Fingerprint
		if i == 2 {
			// Independently recover the new option from the original actual root
			// help artifact, not from the local surrogate's internal state.
			for _, ev := range current.Events {
				if ev.Type != domain.EventOperationSucceeded || ev.OperationID == nil || *ev.OperationID != ops[1] {
					continue
				}
				x, data := readTerminal(ev)
				observed, ok := learnModeFromHelp(data.Stdout)
				if !ok || observed == spec.OldMode || !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", "--help"}) || !x.Result.OK || data.ExitCode != 0 || witness.Mode != "" {
					t.Fatal("actual help did not document distinct corrected option")
				}
				witness.Mode, witness.HelpRef = observed, *x.ResultRef
			}
			if witness.Mode == "" {
				t.Fatal("terminal help evidence absent")
			}
		}
		want := [][]string{{"./fixture-cli", spec.OldMode, spec.ProbeFile}, {"./fixture-cli", "--help"}, {"./fixture-cli", witness.Mode, spec.ProbeFile}}[i]
		proposals, asks := 0, 0
		for _, event := range current.Events {
			if event.OperationID == nil || *event.OperationID != waiting.OperationID {
				continue
			}
			switch event.Type {
			case domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventApprovalGranted:
				t.Fatal("H original operation dispatched before its explicit approval", i)
			case domain.EventApprovalRequested:
				asks++
			case domain.EventToolCallProposed:
				var q struct {
					ToolName  string          `json:"tool_name"`
					Arguments json.RawMessage `json:"arguments"`
				}
				var cmd contract.ExecArguments
				if json.Unmarshal(event.Payload, &q) != nil || q.ToolName != "exec_command" || json.Unmarshal(q.Arguments, &cmd) != nil || !reflect.DeepEqual(cmd.Argv, want) || cmd.CWD != "." || len(cmd.Env) != 0 || len(cmd.EnvRefs) != 0 {
					t.Fatal("H actual original command proposal differs", i)
				}
				proposals++
			}
		}
		if proposals != 1 || asks != 1 {
			t.Fatal("H actual approval must bind one exact proposal", i)
		}
		if counts, _, _, _ := p.stats(); !reflect.DeepEqual(counts, map[string]int{"explore": i + 1}) {
			t.Fatal("unexpected actual H calls before approval", counts)
		}
		args := action("resume", string(witness.RunID), "--approve", waiting.Fingerprint)
		exit := cli.ExitApproval
		if i == 2 {
			exit = cli.ExitOK
			args = append(args, "--learn-candidate-name", spec.Name, "--learn-target-state-dir", authorState, "--learn-target-config", authorConfigPath, "--learn-check-id", formalLearningCriterionID, "--learn-max-model-requests", "4")
			// Reject the exact previous help fingerprint on the current practice
			// without publishing or consuming a new source approval.
			wrong := append([]string{}, args...)
			for j := range wrong {
				if wrong[j] == "--approve" {
					wrong[j+1] = fingerprints[1]
					break
				}
			}
			f.require(cli.ExitFailed, true, wrong...)
			if !reflect.DeepEqual(current.Events, cold().Events) {
				t.Fatal("old H approval changed current practice before explicit grant")
			}
			if counts, _, _, _ := p.stats(); !reflect.DeepEqual(counts, map[string]int{"explore": 3}) {
				t.Fatal("wrong original H approval sent model traffic", counts)
			}
		}
		raw = f.require(exit, true, args...)
		if i < 2 && bytes.Contains(raw, []byte(`"learning_author_review"`)) {
			t.Fatal("intermediate approval emitted learning draft")
		}
	}
	done := cold()
	if done.Projection.State != domain.RunCompleted || done.Projection.PendingApproval != nil || done.Projection.PendingOperation != nil {
		t.Fatal("original H did not actually finish")
	}
	witness.Events = done.Events
	starts, grants, models := 0, 0, 0
	facts := [3]app.SkillLearningWitness{}
	terminals := [3]contract.ToolResult{}
	for _, event := range done.Events {
		idx := -1
		if event.OperationID != nil {
			for j, id := range ops {
				if id == *event.OperationID {
					idx = j
					break
				}
			}
			if idx < 0 {
				t.Fatal("unrelated original H operation", event.Type)
			}
		}
		switch event.Type {
		case domain.EventModelRequestStarted:
			models++
		case domain.EventOperationStarted:
			starts++
		case domain.EventApprovalGranted:
			grants++
			var grant struct {
				Actor       string `json:"actor"`
				Fingerprint string `json:"fingerprint"`
			}
			if idx < 0 || json.Unmarshal(event.Payload, &grant) != nil || grant.Actor != "user" || grant.Fingerprint != fingerprints[idx] {
				t.Fatal("original H approval not actual user fingerprint")
			}
		case domain.EventOperationCancelled, domain.EventOperationReconciled, domain.EventApprovalDenied:
			t.Fatal("unexpected H unknown/denial")
		case domain.EventOperationSucceeded, domain.EventOperationFailed:
			if idx < 0 || facts[idx].OperationID != "" {
				t.Fatal("duplicate or unrelated H terminal")
			}
			x, data := readTerminal(event)
			switch idx {
			case 0:
				if event.Type != domain.EventOperationFailed || x.Result.OK || data.ExitCode != 2 || !spec.FailureMatches(data) || !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", spec.OldMode, spec.ProbeFile}) {
					t.Fatal("old selected option did not actually fail as expected")
				}
				witness.FailureRef = *x.ResultRef
			case 1:
				if event.Type != domain.EventOperationSucceeded || !x.Result.OK || data.ExitCode != 0 || *x.ResultRef != witness.HelpRef || !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", "--help"}) {
					t.Fatal("actual root help evidence changed")
				}
			case 2:
				if event.Type != domain.EventOperationSucceeded || !x.Result.OK || data.ExitCode != 0 || data.Stdout != spec.ProbeOutput || !reflect.DeepEqual(data.Argv, []string{"./fixture-cli", witness.Mode, spec.ProbeFile}) {
					t.Fatal("actual corrected H procedure did not succeed on the same sample")
				}
				witness.SuccessRef = *x.ResultRef
			}
			facts[idx] = app.SkillLearningWitness{OperationID: ops[idx], TerminalSequence: event.Seq, TerminalEventHash: event.EventHash, ResultSHA256: x.ResultRef.SHA256}
			terminals[idx] = x.Result
		case domain.EventToolResultAppended:
			var tr contract.ToolResult
			if idx < 0 || facts[idx].TerminalSequence == 0 || facts[idx].AppendedSequence != 0 || json.Unmarshal(event.Payload, &tr) != nil || !reflect.DeepEqual(tr, terminals[idx]) {
				t.Fatal("original H exact terminal result not uniquely appended")
			}
			facts[idx].AppendedSequence, facts[idx].AppendedEventHash = event.Seq, event.EventHash
		}
	}
	if starts != 3 || grants != 3 || models != 4 {
		t.Fatal("expected exactly 3 original operations/approvals and 4 model substitute calls", starts, grants, models)
	}
	for _, fact := range facts {
		if fact.OperationID == "" || fact.TerminalSequence == 0 || fact.AppendedSequence <= fact.TerminalSequence || fact.TerminalEventHash == "" || fact.AppendedEventHash == "" || !contract.ValidEvidenceDigest(fact.ResultSHA256) {
			t.Fatal("actual H witness incomplete")
		}
	}
	if !(facts[0].AppendedSequence < facts[1].TerminalSequence && facts[1].AppendedSequence < facts[2].TerminalSequence) {
		t.Fatal("original H evidence order differs")
	}
	if counts, _, _, _ := p.stats(); !reflect.DeepEqual(counts, map[string]int{"explore": 4}) {
		t.Fatal("original H actual physical call count differs", counts)
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	var envelope struct {
		Type     string          `json:"type"`
		RunID    domain.RunID    `json:"run_id"`
		Response string          `json:"response"`
		Learning json.RawMessage `json:"learning_author_review"`
	}
	if json.Unmarshal(lines[len(lines)-1], &envelope) != nil || envelope.Type != "result" || envelope.RunID != witness.RunID || envelope.Response == "" {
		t.Fatal("actual H terminal result not the original")
	}
	var reviewed app.LearningCompletionAuthorReview
	if json.Unmarshal(envelope.Learning, &reviewed) != nil || reviewed.Version != 1 || !reviewed.ReviewOnly || !reviewed.EffectNotMeasured || reviewed.Status != "reviewable" || reviewed.RunID != witness.RunID || reviewed.WorkspaceHash != hash || reviewed.Draft == nil {
		t.Fatal("actual H completion did not return one reviewable author draft", reviewed.Status)
	}
	draft := *reviewed.Draft
	if !draft.ReviewOnly || draft.TaskCreated || draft.CandidateCreated || draft.SourceRunID != witness.RunID || draft.Source != nil || draft.DocumentedPractice != nil || !contract.ValidEvidenceDigest(draft.ReviewDigest) || !contract.ValidEvidenceDigest(draft.Original.CommandDigest) || draft.Original.Failure != facts[0] || draft.Original.Help != facts[1] || draft.Original.Practice != facts[2] || draft.CandidatePath != spec.Relative() || draft.MaxModelRequests != 4 || !reflect.DeepEqual(draft.ArgumentShape, []string{"./fixture-cli", witness.Mode, "<ARG_1>"}) {
		t.Fatal("H actual completion draft did not bind the single original failure/help/corrected-success triple")
	}
	for _, private := range append([]string{workspace, state, authorState, home, spec.OldMode, "e2e-task-fixture"}, spec.PrivateProbeData()...) {
		if strings.Contains(string(envelope.Learning), private) {
			t.Fatal("completion draft exposed old option, input, physical path or key")
		}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(envelope.Learning, &fields) != nil || len(fields["draft"]) == 0 {
		t.Fatal("actual H raw draft missing")
	}
	if listing, err := os.ReadDir(authorState); err != nil || len(listing) != 0 {
		t.Fatal("completion draft wrote author state", err)
	}
	for _, path := range []string{filepath.Join(workspace, spec.Relative()), filepath.Join(workspace, ".agent", "skills")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("completion draft created candidate or active registry", err)
		}
	}
	if runs, err := svc.ListRuns(t.Context(), workspace, state, cfg); err != nil || len(runs) != 1 || !reflect.DeepEqual(done.Events, cold().Events) {
		t.Fatal("learning added/rewrote original H Run", err)
	}
	t.Logf("B101 actual same H source Run %s, stale approved operation %s Exit2 -> actual approved help %s -> corrected approved practice %s Exit0; exact 3 original grants/4 local substitute requests; final original public CLI returned one uncommitted review-only draft, old option/input/permission absent, author state empty", witness.RunID, ops[0], ops[1], ops[2])
	return witness, draft, fields["draft"]
}
