//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	"github.com/fxbin/yifold/internal/ports"
)

func TestLearningCompletionReviewActualCLI(t *testing.T) {
	binary := buildYiFoldBinary(t)
	for _, arm := range []struct {
		name                                string
		option, intermediate, hidden, drift bool
	}{
		{"legacy", false, false, false, false},
		{"explicit_completion_draft", true, false, false, false},
		{"intermediate_approval", true, true, false, false},
		{"undocumented_success", true, false, true, false},
		{"target_changed_after_approval", true, false, false, true},
		{"physical_source_replaced_after_review", true, false, false, false},
	} {
		t.Run(arm.name, func(t *testing.T) {
			home, ws, state, author := subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t)
			for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
				t.Setenv(k, v)
			}
			f := subcommandCLIEnvB97{t, binary, home, ws}
			mode := buildSubcommandFixtureB97(t, ws)
			for n, b := range map[string]string{subcommandProbeB97: "zebra-a\nplum-a\nacorn-a\nzebra-a\n", "check-b.txt": "market-b\nalpha-b\nmarket-b\n", "invalid-b.txt": "bad=1\n", "reuse-c.txt": "oak-c\nbirch-c\nwillow-c\noak-c\n"} {
				if e := os.WriteFile(filepath.Join(ws, n), []byte(b), 0600); e != nil {
					t.Fatal(e)
				}
			}
			if e := os.WriteFile(filepath.Join(ws, "verify-candidate"), []byte(subcommandVerifierB97), 0700); e != nil {
				t.Fatal(e)
			}
			p := &documentedPracticeProviderB98{t: t, hidden: arm.hidden}
			candidate := filepath.Join(ws, "candidate-skill", subcommandSkillB97, "SKILL.md")
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Physical test-owned destination drift only after original practice has
				// happened; the source provider/Run contract itself is unchanged.
				p.mu.Lock()
				n := p.calls
				p.mu.Unlock()
				if arm.drift && n == 2 {
					if e := os.MkdirAll(filepath.Dir(candidate), 0700); e != nil {
						t.Error(e)
						w.WriteHeader(500)
						return
					}
					if e := os.WriteFile(candidate, []byte("operator fixture made destination unavailable"), 0600); e != nil {
						t.Error(e)
						w.WriteHeader(500)
						return
					}
				}
				p.serve(w, r)
			}))
			defer provider.Close()
			cp := filepath.Join(home, "source.yaml")
			if e := os.WriteFile(cp, []byte(baseSignalConfig(provider.URL)+"\npolicy:\n  write: ask\n  exec: ask\n"), 0600); e != nil {
				t.Fatal(e)
			}
			cfg, e := config.Load(cp, config.Overrides{})
			if e != nil {
				t.Fatal(e)
			}
			authorModel := &subcommandAuthorProviderB97{t: t}
			authorProvider := httptest.NewServer(http.HandlerFunc(authorModel.serve))
			defer authorProvider.Close()
			ap := filepath.Join(home, "author.yaml")
			if e := os.WriteFile(ap, []byte(baseSignalConfig(authorProvider.URL)+"\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: "+formalLearningCriterionID+"\n      argv: [./verify-candidate]\n      cwd: .\n"), 0600); e != nil {
				t.Fatal(e)
			}
			acfg, e := config.Load(ap, config.Overrides{})
			if e != nil {
				t.Fatal(e)
			}
			svc := app.Service{}
			hash, e := app.WorkspaceHash(ws, cfg)
			if e != nil {
				t.Fatal(e)
			}
			base := func(cmd string, rest ...string) []string {
				return append([]string{cmd, "--workspace", ws, "--state-dir", state, "--config", cp, "--json"}, rest...)
			}
			flags := []string{"--learn-candidate-name", subcommandSkillB97, "--learn-target-state-dir", author, "--learn-target-config", ap, "--learn-check-id", formalLearningCriterionID, "--learn-max-model-requests", "4"}
			with := func(args []string) []string { return append(append([]string{}, args...), flags...) }
			f.require(cli.ExitApproval, true, base("run", "Discover real local help first; only use the documented practice after exact approval.")...)
			runs, e := svc.ListRuns(t.Context(), ws, state, cfg)
			if e != nil || len(runs) != 1 {
				t.Fatal("actual source Run", e)
			}
			id := runs[0].ID
			cold := func() app.InspectResult {
				t.Helper()
				v, e := svc.Inspect(t.Context(), ws, state, cfg, id, true)
				if e != nil || v.Projection.ID != id {
					t.Fatal("original cold", e)
				}
				return v
			}
			calls := func() int { p.mu.Lock(); defer p.mu.Unlock(); return p.calls }
			initial := cold()
			a := initial.Projection.PendingApproval
			if a == nil || calls() != 1 {
				t.Fatal("actual first Ask")
			}
			firstArgs := base("resume", string(id), "--approve", a.Fingerprint)
			if arm.intermediate {
				firstArgs = with(firstArgs)
			}
			o := f.require(cli.ExitApproval, true, firstArgs...)
			if bytes.Contains(o, []byte("\"learning_author_review\"")) {
				t.Fatal("learning emitted before original Run completion")
			}
			pending := cold()
			a = pending.Projection.PendingApproval
			if a == nil || calls() != 2 || a.OperationID == initial.Projection.PendingApproval.OperationID {
				t.Fatal("actual distinct practice Ask")
			}
			if arm.name == "physical_source_replaced_after_review" {
				witness, e := svc.PrepareLearningCompletionReview(t.Context(), app.TaskScope{Workspace: ws, StateDir: state, Config: cfg}, app.TaskScope{Workspace: ws, StateDir: author, Config: acfg}, id, a.Fingerprint, app.LearningCompletionReviewSelection{CandidateName: subcommandSkillB97, CheckID: formalLearningCriterionID, MaxModelRequests: 4, SourceConfigPath: cp, TargetConfigPath: ap})
				if e != nil || witness == nil {
					t.Fatal("physical original review unavailable", e)
				}
				old, e := os.Stat(state)
				moved := state + "-original"
				if e != nil || os.Rename(state, moved) != nil || os.Mkdir(state, 0700) != nil || os.CopyFS(state, os.DirFS(moved)) != nil {
					t.Fatal("could not build replacement of isolated actual fixture", e)
				}
				replacement, e := os.Stat(state)
				if e != nil || os.SameFile(old, replacement) || !reflect.DeepEqual(cold().Events, pending.Events) {
					t.Fatal("replacement did not present the identical actual historical prefix", e)
				}
				_, e = svc.ResumeWithLearningCompletionReview(t.Context(), app.ResumeOptions{RunID: id, Workspace: ws, StateDir: state, Config: cfg, Approval: ports.Approval{Fingerprint: a.Fingerprint, Approve: true}, ExpectedApprovalOperationID: witness.ApprovalOperationID()}, witness)
				if !errors.Is(e, app.ErrTaskUnverified) || !reflect.DeepEqual(cold().Events, pending.Events) || calls() != 2 {
					t.Fatal("different physical source reached original execution", e)
				}
				original, e := svc.Inspect(t.Context(), ws, moved, cfg, id, true)
				if e != nil || !reflect.DeepEqual(original.Events, pending.Events) {
					t.Fatal("original physical journal changed", e)
				}
				t.Log("real identical-prefix replacement of isolated state refused before original approval/provider; both pending histories exact")
				return
			}
			finalArgs := base("resume", string(id), "--approve", a.Fingerprint)
			if arm.option {
				bad := append(append([]string{}, finalArgs...), flags[:2]...)
				f.require(cli.ExitUsage, true, bad...)
				f.require(cli.ExitUsage, true, append(with(finalArgs), "--learn-check-id", formalLearningCriterionID)...)
				wrong := "sha256:" + strings.Repeat("a", 64)
				if wrong == a.Fingerprint {
					wrong = "sha256:" + strings.Repeat("b", 64)
				}
				f.require(cli.ExitFailed, true, with(base("resume", string(id), "--approve", wrong))...)
				overlapping := with(finalArgs)
				for i, arg := range overlapping {
					if arg == "--learn-target-state-dir" {
						overlapping[i+1] = state
						break
					}
				}
				f.require(cli.ExitFailed, true, overlapping...)
				if v := cold(); !reflect.DeepEqual(v.Events, pending.Events) || calls() != 2 {
					t.Fatal("invalid learning request mutated original")
				}
				finalArgs = with(finalArgs)
			}
			code, out, stderr := f.invoke(true, finalArgs...)
			if code != 0 {
				if v := cold(); !reflect.DeepEqual(v.Events, pending.Events) || calls() != 2 {
					t.Fatal("failed final invocation changed actual original")
				}
				t.Fatalf("actual final original practice approval with learning request exit=%d want=0 stderr=%s (actual original pending unchanged)", code, stderr)
			}
			done := cold()
			if done.Projection.State != domain.RunCompleted || calls() != 3 {
				t.Fatal("source did not finish exactly")
			}
			// Keep the ordinary terminal result unchanged except explicitly optional field.
			lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
			var envelope map[string]json.RawMessage
			if json.Unmarshal(lines[len(lines)-1], &envelope) != nil || string(envelope["type"]) != "\"result\"" || string(envelope["run_id"]) != fmt.Sprintf("%q", id) {
				t.Fatal("original terminal result absent")
			}
			if entries, e := os.ReadDir(author); e != nil || len(entries) != 0 {
				t.Fatal("learning created author state", e)
			}
			if x, y := authorModel.counts(); x != 0 || y != 0 {
				t.Fatal("learning requested author model")
			}
			grants, starts := 0, 0
			evidence := formalExplorationEvidence{RunID: id, Mode: mode, Events: done.Events}
			for _, ev := range done.Events {
				switch ev.Type {
				case domain.EventOperationStarted:
					starts++
				case domain.EventApprovalGranted:
					grants++
				case domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled:
					t.Fatal("manufactured failure/unknown")
				case domain.EventOperationSucceeded:
					var x struct {
						ToolName  string              `json:"tool_name"`
						Result    contract.ToolResult `json:"result"`
						ResultRef *contract.Ref       `json:"result_ref"`
					}
					var d learnExecResult
					if json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != "exec_command" || !x.Result.OK || x.ResultRef == nil || json.Unmarshal(x.Result.Data, &d) != nil || d.ExitCode != 0 || d.OutputCapped {
						t.Fatal("actual successful tool missing")
					}
					if len(d.Argv) == 2 && d.Argv[1] == "--help" {
						evidence.HelpRef = *x.ResultRef
					} else {
						evidence.SuccessRef = *x.ResultRef
					}
				}
			}
			if starts != 2 || grants != 2 || !contract.ValidEvidenceDigest(evidence.HelpRef.SHA256) || !contract.ValidEvidenceDigest(evidence.SuccessRef.SHA256) {
				t.Fatal("expected actual two original approvals")
			}
			raw := envelope["learning_author_review"]
			if !arm.option {
				if raw != nil {
					t.Fatal("old absent flag JSON changed")
				}
				t.Log("actual prior ordinary success no learning field, two real grants/three local requests")
				return
			}
			var v struct {
				Version           int                   `json:"version"`
				ReviewOnly        bool                  `json:"review_only"`
				EffectNotMeasured bool                  `json:"effect_not_measured"`
				RunID             domain.RunID          `json:"run_id"`
				WorkspaceHash     string                `json:"workspace_hash"`
				Status            string                `json:"status"`
				Draft             *app.SkillAuthorDraft `json:"draft"`
			}
			if json.Unmarshal(raw, &v) != nil || v.Version != 1 || !v.ReviewOnly || !v.EffectNotMeasured || v.RunID != id || v.WorkspaceHash != hash {
				t.Fatal("missing exact automatic review envelope")
			}
			want := "reviewable"
			if arm.hidden {
				want = "none_observed"
			}
			if arm.drift {
				want = "unconfirmed"
			}
			if v.Status != want {
				t.Fatalf("learning status=%s want=%s", v.Status, want)
			}
			if bytes.Contains(raw, []byte(ws)) || bytes.Contains(raw, []byte(home)) || bytes.Contains(raw, []byte(subcommandProbeB97)) || bytes.Contains(raw, []byte("e2e-task-fixture")) {
				t.Fatal("new learning metadata leaked path/input/key")
			}
			if arm.hidden || arm.drift {
				if v.Draft != nil {
					t.Fatal("unsafe source/target selected a draft")
				}
				if arm.drift {
					b, e := os.ReadFile(candidate)
					if e != nil || string(b) != "operator fixture made destination unavailable" {
						t.Fatal("failed auto preview wrote destination", e)
					}
				} else if _, e := os.Lstat(candidate); !os.IsNotExist(e) {
					t.Fatal("none observation created candidate")
				}
				if !reflect.DeepEqual(done.Events, cold().Events) || calls() != 3 {
					t.Fatal("failed learning retried or changed original")
				}
				return
			}
			if v.Draft == nil || !v.Draft.ReviewOnly || v.Draft.TaskCreated || v.Draft.CandidateCreated || v.Draft.DocumentedPractice == nil || v.Draft.DocumentedPractice.Help.ResultSHA256 != evidence.HelpRef.SHA256 || v.Draft.DocumentedPractice.Practice.ResultSHA256 != evidence.SuccessRef.SHA256 || v.Draft.SourceRunID != id || !reflect.DeepEqual(v.Draft.ArgumentShape, []string{"./fixture-cli", mode, "<ARG_1>"}) {
				t.Fatal("wrong automatic original draft")
			}
			if _, e := os.Lstat(candidate); !os.IsNotExist(e) {
				t.Fatal("auto review created candidate")
			}
			// Independent actual existing manual read and review must return same bytes.
			reviewArgs := []string{"skills", "review-author-draft", string(id), "--workspace", ws, "--source-state-dir", state, "--state-dir", author, "--config", ap, "--expect-workspace-hash", hash, "--command-digest", v.Draft.DocumentedPractice.CommandDigest, "--candidate-name", subcommandSkillB97, "--check-id", formalLearningCriterionID, "--max-model-requests", "4", "--json"}
			manualRaw := f.require(0, false, reviewArgs...)
			var manual app.SkillAuthorDraft
			if json.Unmarshal(manualRaw, &manual) != nil || !reflect.DeepEqual(*v.Draft, manual) {
				t.Fatal("automatic and independent old explicit manual draft not same")
			}
			var newFields map[string]json.RawMessage
			if json.Unmarshal(raw, &newFields) != nil || !bytes.Equal(bytes.TrimSpace(manualRaw), newFields["draft"]) {
				t.Fatal("auto actual draft bytes differ from independent CLI")
			}
			if !reflect.DeepEqual(done.Events, cold().Events) || calls() != 3 {
				t.Fatal("extra actual source model or Run mutation")
			}
			if r, e := svc.ListRuns(t.Context(), ws, state, cfg); e != nil || len(r) != 1 {
				t.Fatal("new Run added", e)
			}
			if !arm.intermediate {
				// Ordinary independent adoption pipeline remains a separate explicit user
				// decision, not an action of the completion-time option.
				spec := &formalLearningVariant{Name: subcommandSkillB97, ProbeFile: subcommandProbeB97, ProbeInput: "zebra-a\nplum-a\nacorn-a\nzebra-a\n", ProbeOutput: subcommandOutputB97}
				prepared := createActualReviewedAuthorTaskCLI(t, binary, ws, state, author, home, ap, manual.DocumentedPractice.CommandDigest, acfg, evidence, manual, spec)
				authorModel.bind(manual)
				accepted, body, proof := executeSubcommandAuthorB97(t, f, author, ap, acfg, prepared, authorModel)
				proveSubcommandAdoptAndReuseB97(t, f, accepted, proof, body, mode)
				if !reflect.DeepEqual(done.Events, cold().Events) || calls() != 3 {
					t.Fatal("later explicit author/adoption changed original source")
				}
			}
			t.Log("actual first-success original completed with one opt-in author draft; zero additional model/operation, exact existing manual review bytes; no automatic Task/Skill/install/authority")
		})
	}
}
