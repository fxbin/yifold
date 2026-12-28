//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func reviewMatchedSkillReuseE2E(t *testing.T, binary, workspace, state, home string, cfg config.Config, baseline, variant app.RunResult, before, after []domain.Event, actual *contract.SkillContent) {
	t.Helper()
	var err error
	workspace, err = filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	state, err = filepath.EvalSymlinks(state)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := app.WorkspaceHash(workspace, cfg)
	if err != nil {
		t.Fatal(err)
	}
	q := app.SkillReuseRunComparisonQuery{WorkspaceHash: hash, BaselineRunID: baseline.ID, VariantRunID: variant.ID, SkillName: actual.Name, SkillSHA256: actual.SHA256, SkillSourceDigest: actual.SourceDigest}
	scope := app.TaskScope{Workspace: workspace, StateDir: state, Config: config.Defaults()}
	svc := app.Service{}
	got, err := svc.ReadSkillReuseRunComparison(t.Context(), scope, q)
	if err != nil {
		t.Fatal("actual historical comparison not confirmed", err)
	}
	if !got.ReviewOnly || !got.EffectNotMeasured || !got.InputEquivalenceNotProven || !got.IndependentCorrectnessNotEstablished || !got.SameObservedOutput || !got.SamePracticeApprovalBasis ||
		got.Baseline.RunID != baseline.ID || got.Variant.RunID != variant.ID || got.SkillName != actual.Name || got.SkillSHA256 != actual.SHA256 || got.SkillSourceDigest != actual.SourceDigest ||
		len(got.Baseline.HumanApprovals) != 2 || len(got.Variant.HumanApprovals) != 1 || got.HumanApprovalDelta != -1 || got.Baseline.RecordedModelAttempts != 3 || got.Variant.RecordedModelAttempts != 3 || got.RecordedModelAttemptDelta != 0 ||
		got.Baseline.ExternalCommands != 2 || got.Variant.ExternalCommands != 1 || got.StdoutSHA256 != goalMemoryRefSHA([]byte(learnBResult)) || got.StderrSHA256 != goalMemoryRefSHA(nil) || got.Baseline.Help == nil || got.Baseline.SkillLoad != nil || got.Variant.Help != nil || got.Variant.SkillLoad == nil {
		t.Fatalf("actual comparison differs from independent oracle: %+v", got)
	}
	verifyArm := func(arm app.SkillReuseRunArm, events []domain.Event) {
		t.Helper()
		tail := events[len(events)-1]
		if arm.TerminalSequence != tail.Seq || arm.TerminalEventHash != tail.EventHash {
			t.Fatal("wrong original terminal anchor")
		}
		for _, witness := range arm.HumanApprovals {
			ask, grant := events[witness.AskSequence-1], events[witness.GrantSequence-1]
			var ap, gp struct {
				Fingerprint string `json:"fingerprint"`
				Actor       string `json:"actor"`
			}
			if ask.Type != domain.EventApprovalRequested || grant.Type != domain.EventApprovalGranted || ask.OperationID == nil || grant.OperationID == nil || *ask.OperationID != witness.OperationID || *grant.OperationID != witness.OperationID ||
				ask.EventHash != witness.AskEventHash || grant.EventHash != witness.GrantEventHash || json.Unmarshal(ask.Payload, &ap) != nil || json.Unmarshal(grant.Payload, &gp) != nil || gp.Actor != "user" || ap.Fingerprint != gp.Fingerprint {
				t.Fatal("reported approval not bound to actual original user grant")
			}
		}
		for _, witness := range []*app.SkillLearningWitness{&arm.Practice, arm.Help, arm.SkillLoad} {
			if witness == nil {
				continue
			}
			terminal, appended := events[witness.TerminalSequence-1], events[witness.AppendedSequence-1]
			var body struct {
				ResultRef *contract.Ref `json:"result_ref"`
			}
			if terminal.Type != domain.EventOperationSucceeded || appended.Type != domain.EventToolResultAppended || terminal.EventHash != witness.TerminalEventHash || appended.EventHash != witness.AppendedEventHash ||
				terminal.OperationID == nil || appended.OperationID == nil || *terminal.OperationID != witness.OperationID || *appended.OperationID != witness.OperationID ||
				json.Unmarshal(terminal.Payload, &body) != nil || body.ResultRef == nil || body.ResultRef.SHA256 != witness.ResultSHA256 {
				t.Fatal("reported tool result does not bind original successful result")
			}
		}
	}
	verifyArm(got.Baseline, before)
	verifyArm(got.Variant, after)
	cliRead := func(query app.SkillReuseRunComparisonQuery, want int) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		args := []string{"skills", "compare-observed-reuse", "--baseline-run", string(query.BaselineRunID), "--variant-run", string(query.VariantRunID), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", query.WorkspaceHash, "--skill", query.SkillName, "--skill-sha256", query.SkillSHA256, "--skill-source-digest", query.SkillSourceDigest, "--json"}
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = workspace
		cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C", "AGENT_BASE_URL=invalid-current-provider"}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		raw, err := cmd.Output()
		code := 0
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatal(err)
			}
			code = exit.ExitCode()
		}
		if code != want || want != 0 && len(raw) != 0 || strings.Contains(stderr.String(), workspace) || strings.Contains(stderr.String(), home) {
			t.Fatalf("historical CLI exit=%d want=%d", code, want)
		}
		if want == 0 && stderr.Len() != 0 {
			t.Fatal("successful CLI emitted unexpected stderr")
		}
		return raw
	}
	raw := cliRead(q, cli.ExitOK)
	var receipt app.SkillReuseRunComparison
	if json.Unmarshal(raw, &receipt) != nil || !reflect.DeepEqual(receipt, got) || bytes.Count(raw, []byte("\n")) != 1 {
		t.Fatal("actual NDJSON differs from authoritative App")
	}
	for _, s := range []string{workspace, state, home, "./fixture-cli", "b.txt", "alpha-b", "market-b", "e2e-learn-fixture", actual.Instructions} {
		if strings.Contains(string(raw), s) {
			t.Fatal("raw/private data leaked")
		}
	}
	for _, change := range []func(*app.SkillReuseRunComparisonQuery){
		func(q *app.SkillReuseRunComparisonQuery) { q.WorkspaceHash = "sha256:" + strings.Repeat("a", 64) },
		func(q *app.SkillReuseRunComparisonQuery) { q.SkillName = "wrong-method" },
		func(q *app.SkillReuseRunComparisonQuery) { q.SkillSHA256 = "sha256:" + strings.Repeat("b", 64) },
		func(q *app.SkillReuseRunComparisonQuery) { q.SkillSourceDigest = "sha256:" + strings.Repeat("c", 64) },
		func(q *app.SkillReuseRunComparisonQuery) {
			q.BaselineRunID, q.VariantRunID = q.VariantRunID, q.BaselineRunID
		},
	} {
		bad := q
		change(&bad)
		if out, err := svc.ReadSkillReuseRunComparison(t.Context(), scope, bad); err == nil || !reflect.DeepEqual(out, app.SkillReuseRunComparison{}) {
			t.Fatal("mismatched pair returned evidence", err)
		}
		cliRead(bad, cli.ExitFailed)
	}
	bad := q
	bad.BaselineRunID = q.VariantRunID
	cliRead(bad, cli.ExitUsage)
	for i, id := range []domain.RunID{baseline.ID, variant.ID} {
		observed, err := svc.Inspect(t.Context(), workspace, state, cfg, id, true)
		want := before
		if i == 1 {
			want = after
		}
		if err != nil || !reflect.DeepEqual(observed.Events, want) {
			t.Fatal("historical comparison changed original Run", err)
		}
	}
	t.Log("actual CLI and App durable same observed B output; user grant count 2→1, recorded model attempts 3/3; no causal/independent correctness assertion")
}
