//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// Both independent journeys use the exact same real local executable and input
// fixture. This measures separate operator-issued draft queries, not inferred
// cost, elapsed time, model quality or reduced approvals.
func TestLearningCompletionMatchedAuthorJourneyActualCLI(t *testing.T) {
	binary := buildYiFoldBinary(t)
	fixture := subcommandPhysicalB97(t)
	mode := buildSubcommandFixtureB97(t, fixture)
	compiled, e := os.ReadFile(filepath.Join(fixture, "fixture-cli"))
	if e != nil || len(compiled) == 0 {
		t.Fatal("shared fixture executable unavailable", e)
	}
	inputs := map[string]string{
		subcommandProbeB97: "zebra-a\nplum-a\nacorn-a\nzebra-a\n",
		"check-b.txt":      "market-b\nalpha-b\nmarket-b\n",
		"invalid-b.txt":    "bad=1\n",
		"reuse-c.txt":      "oak-c\nbirch-c\nwillow-c\noak-c\n",
	}
	type observed struct {
		workspace, packageDigest, skillSHA, body string
		taskID                                   app.TaskID
		runs                                     []domain.RunID
		queries                                  []string
	}
	results := map[string]observed{}
	for _, arm := range []string{"manual", "composite"} {
		t.Run(arm, func(t *testing.T) {
			home, ws, state, author := subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t)
			for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
				t.Setenv(k, v)
			}
			if e := os.WriteFile(filepath.Join(ws, "fixture-cli"), compiled, 0700); e != nil {
				t.Fatal(e)
			}
			if b, e := os.ReadFile(filepath.Join(ws, "fixture-cli")); e != nil || !bytes.Equal(b, compiled) {
				t.Fatal("not the same native CLI bytes", e)
			}
			for n, b := range inputs {
				if e := os.WriteFile(filepath.Join(ws, n), []byte(b), 0600); e != nil {
					t.Fatal(e)
				}
			}
			if e := os.WriteFile(filepath.Join(ws, "verify-candidate"), []byte(subcommandVerifierB97), 0700); e != nil {
				t.Fatal(e)
			}
			f := subcommandCLIEnvB97{t, binary, home, ws}
			p := &documentedPracticeProviderB98{t: t}
			provider := httptest.NewServer(http.HandlerFunc(p.serve))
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
			action := func(cmd string, rest ...string) []string {
				return append([]string{cmd, "--workspace", ws, "--state-dir", state, "--config", cp, "--json"}, rest...)
			}
			f.require(cli.ExitApproval, true, action("run", "Discover real local help first; only use the documented practice after exact approval.")...)
			runs, e := svc.ListRuns(t.Context(), ws, state, cfg)
			if e != nil || len(runs) != 1 {
				t.Fatal("exact source Run", e)
			}
			id := runs[0].ID
			cold := func() app.InspectResult {
				t.Helper()
				v, e := svc.Inspect(t.Context(), ws, state, cfg, id, true)
				if e != nil || v.Projection.ID != id {
					t.Fatal("exact original source", e)
				}
				return v
			}
			calls := func() int { p.mu.Lock(); defer p.mu.Unlock(); return p.calls }
			first := cold()
			a := first.Projection.PendingApproval
			if a == nil || calls() != 1 {
				t.Fatal("actual initial help Ask")
			}
			f.require(cli.ExitApproval, true, action("resume", string(id), "--approve", a.Fingerprint)...)
			pending := cold()
			a = pending.Projection.PendingApproval
			if a == nil || a.OperationID == first.Projection.PendingApproval.OperationID || calls() != 2 {
				t.Fatal("actual distinct practice Ask")
			}
			finalArgs := action("resume", string(id), "--approve", a.Fingerprint)
			if arm == "composite" {
				finalArgs = append(finalArgs, "--learn-candidate-name", subcommandSkillB97, "--learn-target-state-dir", author, "--learn-target-config", ap, "--learn-check-id", formalLearningCriterionID, "--learn-max-model-requests", "4")
			}
			raw := f.require(cli.ExitOK, true, finalArgs...)
			done := cold()
			if calls() != 3 || done.Projection.State != domain.RunCompleted || done.Projection.PendingApproval != nil {
				t.Fatal("original Run didn't complete exactly")
			}
			// Verify actual source grants and terminal artifacts independent of the
			// returned draft, including raw result and exact selected fixture mode.
			exploration := formalExplorationEvidence{RunID: id, Mode: mode, Events: done.Events}
			grants, starts, models := 0, 0, 0
			for _, ev := range done.Events {
				switch ev.Type {
				case domain.EventApprovalGranted:
					grants++
				case domain.EventOperationStarted:
					starts++
				case domain.EventModelRequestStarted:
					models++
				case domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled:
					t.Fatal("unexpected failure/unknown")
				case domain.EventOperationSucceeded:
					var x struct {
						ToolName  string              `json:"tool_name"`
						Result    contract.ToolResult `json:"result"`
						ResultRef *contract.Ref       `json:"result_ref"`
					}
					var d learnExecResult
					if json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != "exec_command" || !x.Result.OK || x.Result.Truncated || x.ResultRef == nil || json.Unmarshal(x.Result.Data, &d) != nil || d.ExitCode != 0 || d.OutputCapped {
						t.Fatal("missing exact actual source tool result")
					}
					switch {
					case reflect.DeepEqual(d.Argv, []string{"./fixture-cli", "--help"}):
						if exploration.HelpRef.SHA256 != "" || d.Stdout != "Usage: fixture-cli COMMAND INPUT\nCommands:\n  "+mode+"  Sort unique lines\n" {
							t.Fatal("wrong actual help")
						}
						exploration.HelpRef = *x.ResultRef
					case reflect.DeepEqual(d.Argv, []string{"./fixture-cli", mode, subcommandProbeB97}):
						if exploration.SuccessRef.SHA256 != "" || d.Stdout != subcommandOutputB97 {
							t.Fatal("wrong actual practice")
						}
						exploration.SuccessRef = *x.ResultRef
					default:
						t.Fatal("unrelated source effect")
					}
				}
			}
			if grants != 2 || starts != 2 || models != 3 || !contract.ValidEvidenceDigest(exploration.HelpRef.SHA256) || !contract.ValidEvidenceDigest(exploration.SuccessRef.SHA256) {
				t.Fatal("wrong actual source operation counts", grants, starts, models)
			}
			lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
			var envelope struct {
				Type     string                              `json:"type"`
				RunID    domain.RunID                        `json:"run_id"`
				Learning *app.LearningCompletionAuthorReview `json:"learning_author_review"`
			}
			if json.Unmarshal(lines[len(lines)-1], &envelope) != nil || envelope.Type != "result" || envelope.RunID != id {
				t.Fatal("missing original terminal response")
			}
			var draft app.SkillAuthorDraft
			var reviewFileBody json.RawMessage
			var queryTrace []string
			// The only counted work is the separately issued user draft handoff
			// queries. None are needed in the composite arm. Later explicit author,
			// adoption, and security/cold checks are identical and not counted here.
			query := func(name string, rest ...string) []byte {
				t.Helper()
				r := f.require(cli.ExitOK, false, append([]string{"skills", name}, rest...)...)
				queryTrace = append(queryTrace, name)
				return r
			}
			if arm == "manual" {
				if envelope.Learning != nil {
					t.Fatal("old default emitted new field")
				}
				var review app.SkillLearningReview
				if json.Unmarshal(query("review-learning-opportunities", string(id), "--workspace", ws, "--state-dir", state, "--expect-workspace-hash", hash, "--include-documented-practice", "--json"), &review) != nil || review.RunID != id || review.WorkspaceHash != hash || review.Coverage != "complete" || len(review.Observations) != 0 || review.DocumentedPractice == nil || review.DocumentedPractice.Coverage != "complete" || len(review.DocumentedPractice.Observations) != 1 {
					t.Fatal("manual actual unique observed source unavailable")
				}
				witness := review.DocumentedPractice.Observations[0]
				if witness.Help.ResultSHA256 != exploration.HelpRef.SHA256 || witness.Practice.ResultSHA256 != exploration.SuccessRef.SHA256 || !contract.ValidEvidenceDigest(witness.CommandDigest) {
					t.Fatal("manual witness does not refer to actual original")
				}
				if json.Unmarshal(query("review-author-draft", string(id), "--workspace", ws, "--source-state-dir", state, "--state-dir", author, "--config", ap, "--expect-workspace-hash", hash, "--command-digest", witness.CommandDigest, "--candidate-name", subcommandSkillB97, "--check-id", formalLearningCriterionID, "--max-model-requests", "4", "--json"), &draft) != nil {
					t.Fatal("actual manual draft unavailable")
				}
			} else {
				v := envelope.Learning
				if v == nil || v.Version != 1 || !v.ReviewOnly || !v.EffectNotMeasured || v.Status != "reviewable" || v.RunID != id || v.WorkspaceHash != hash || v.Draft == nil {
					t.Fatal("composite draft unavailable")
				}
				draft = *v.Draft
				// Explicit operator extraction of exactly the original returned typed object.
				var rawEnvelope struct {
					Learning struct {
						Draft json.RawMessage `json:"draft"`
					} `json:"learning_author_review"`
				}
				if json.Unmarshal(lines[len(lines)-1], &rawEnvelope) != nil || len(rawEnvelope.Learning.Draft) == 0 {
					t.Fatal("missing original draft object bytes")
				}
				reviewFileBody = rawEnvelope.Learning.Draft
			}
			if !draft.ReviewOnly || draft.CandidateCreated || draft.TaskCreated || draft.SourceRunID != id || draft.DocumentedPractice == nil || draft.DocumentedPractice.Help.ResultSHA256 != exploration.HelpRef.SHA256 || draft.DocumentedPractice.Practice.ResultSHA256 != exploration.SuccessRef.SHA256 || !reflect.DeepEqual(draft.ArgumentShape, []string{"./fixture-cli", mode, "<ARG_1>"}) || !contract.ValidEvidenceDigest(draft.ReviewDigest) || draft.MaxModelRequests != 4 {
				t.Fatal("wrong exact draft")
			}
			if entries, e := os.ReadDir(author); e != nil || len(entries) != 0 {
				t.Fatal("draft handoff created author state", e)
			}
			if x, y := authorModel.counts(); x != 0 || y != 0 {
				t.Fatal("draft handoff used author model")
			}
			if _, e := os.Lstat(filepath.Join(ws, subcommandCandidateB97)); !os.IsNotExist(e) {
				t.Fatal("draft handoff created candidate")
			}
			if calls() != 3 || !reflect.DeepEqual(done.Events, cold().Events) {
				t.Fatal("draft handoff changed original")
			}
			// Actual positive author create consumes the returned proof directly:
			// unlike the old fault/alias helper, don't issue extra review-author-draft
			// queries here. Existing separate B99 test still covers those oracles.
			spec := &formalLearningVariant{Name: subcommandSkillB97, ProbeFile: subcommandProbeB97, ProbeInput: inputs[subcommandProbeB97], ProbeOutput: subcommandOutputB97}
			prepared, finalFileCold := createMatchedCompletionAuthorB100(t, f, state, author, ap, hash, id, draft, spec, reviewFileBody)
			authorModel.bind(draft)
			accepted, body, proof := executeSubcommandAuthorB97(t, f, author, ap, acfg, prepared, authorModel)
			proveSubcommandAdoptAndReuseB97(t, f, accepted, proof, body, mode)
			finalFileCold(accepted.Task)
			if calls() != 3 || !reflect.DeepEqual(done.Events, cold().Events) {
				t.Fatal("later author/adoption changed original")
			}
			if b, e := os.ReadFile(filepath.Join(ws, "fixture-cli")); e != nil || !bytes.Equal(b, compiled) {
				t.Fatal("tool bytes changed", e)
			}
			for n, b := range inputs {
				if raw, e := os.ReadFile(filepath.Join(ws, n)); e != nil || string(raw) != b {
					t.Fatal("fixed input changed", n, e)
				}
			}
			if x, y := authorModel.counts(); x != 2 || y != 2 {
				t.Fatal("independent author actual model count drift")
			}
			results[arm] = observed{workspace: ws, packageDigest: proof.PackageDigest, skillSHA: proof.SkillSHA256, body: body, taskID: accepted.ID, runs: []domain.RunID{id, proof.WorkerRunID, proof.ProgramRunID, domain.RunID(proof.Source.ReviewRunID)}, queries: queryTrace}
			t.Logf("%s: actual separately issued draft queries=%v; source grants/models=2/3, author tool grants/worker+review models/human gates=2/2+2/2, fresh C selected grant/local requests=1/3 (independent fixed oracle passed)", arm, queryTrace)
		})
	}
	m, c := results["manual"], results["composite"]
	if len(results) != 2 || m.workspace == c.workspace || m.taskID == "" || c.taskID == "" || m.taskID == c.taskID || m.packageDigest != c.packageDigest || m.skillSHA != c.skillSHA || m.body != c.body || !contract.ValidEvidenceDigest(m.packageDigest) || !contract.ValidEvidenceDigest(m.skillSHA) || !reflect.DeepEqual(m.queries, []string{"review-learning-opportunities", "review-author-draft"}) || len(c.queries) != 0 {
		t.Fatal("matched journey outcome or external handoff count differs")
	}
	seen := map[domain.RunID]bool{}
	for _, r := range append(m.runs, c.runs...) {
		if r == "" || seen[r] {
			t.Fatal("shared source/author Run identity", r)
		}
		seen[r] = true
	}
	t.Logf("matched real CLI bytes=%s; same accepted skill bytes=%s; eight distinct source/author Runs; two external draft queries vs zero, identical explicit gates and fresh C fixed result (not causal/model quality or cost)", goalMemorySHA(string(compiled)), m.skillSHA)
}

func createMatchedCompletionAuthorB100(t *testing.T, f subcommandCLIEnvB97, source, target, configPath, hash string, id domain.RunID, draft app.SkillAuthorDraft, spec *formalLearningVariant, reviewFileBody json.RawMessage) (formalAuthorPreparedInput, func(app.Task)) {
	t.Helper()
	accepted := time.Now().UTC().Format(time.RFC3339Nano)
	reason := "explicit isolated matched author task"
	common := []string{string(id), "--workspace", f.workspace, "--source-state-dir", source, "--state-dir", target, "--command-digest", draft.DocumentedPractice.CommandDigest, "--json"}
	create := append([]string{"skills", "create-reviewed-author-task"}, common...)
	create = append(create, "--config", configPath, "--expect-workspace-hash", hash, "--candidate-name", spec.Name, "--check-id", formalLearningCriterionID, "--max-model-requests", strconv.FormatUint(draft.MaxModelRequests, 10), "--expect-review-digest", draft.ReviewDigest, "--accepted-at", accepted, "--reason", reason)
	selectedCreate := create
	var selectedCold []string
	fileCold := func(app.Task) {}
	if len(reviewFileBody) != 0 {
		// User explicitly saves the one reviewed draft object; the product never
		// writes or searches for it. Missing new mode is a real public CLI RED.
		path := filepath.Join(f.home, "accepted-author-draft.json")
		if e := os.WriteFile(path, reviewFileBody, 0600); e != nil {
			t.Fatal(e)
		}
		selectedCreate = []string{"skills", "create-reviewed-author-task", "--review-file", path, "--workspace", f.workspace, "--source-state-dir", source, "--state-dir", target, "--config", configPath, "--expect-review-digest", draft.ReviewDigest, "--accepted-at", accepted, "--reason", reason, "--json"}
		selectedCold = []string{"skills", "read-reviewed-author-task", "--review-file", path, "--workspace", f.workspace, "--source-state-dir", source, "--state-dir", target, "--expect-review-digest", draft.ReviewDigest, "--accepted-at", accepted, "--reason", reason, "--json"}
		with := func(a []string, k, val string) []string {
			b := append([]string{}, a...)
			for i := 0; i < len(b)-1; i++ {
				if b[i] == k {
					b[i+1] = val
					return b
				}
			}
			t.Fatal("missing fixture flag", k)
			return nil
		}
		deny := func(code int, a []string) {
			t.Helper()
			got, out, errOut := f.invoke(false, a...)
			if got != code || len(out) != 0 || strings.Contains(errOut, path) || strings.Contains(errOut, source) || strings.Contains(errOut, target) || strings.Contains(errOut, f.workspace) {
				t.Fatal("unsafe or wrong rejection", got, code)
			}
		}
		deny(cli.ExitFailed, with(selectedCreate, "--expect-review-digest", "sha256:"+strings.Repeat("f", 64)))
		deny(cli.ExitFailed, with(selectedCreate, "--source-state-dir", subcommandPhysicalB97(t)))
		otherTarget := subcommandPhysicalB97(t)
		deny(cli.ExitFailed, with(selectedCreate, "--state-dir", otherTarget))
		deny(cli.ExitFailed, with(selectedCreate, "--config", filepath.Join(f.home, "source.yaml")))
		deny(cli.ExitFailed, with(selectedCreate, "--accepted-at", time.Now().UTC().Add(-16*time.Minute).Format(time.RFC3339Nano)))
		deny(cli.ExitUsage, append(append([]string{}, selectedCreate...), string(id)))
		deny(cli.ExitUsage, append(append([]string{}, selectedCreate...), "--command-digest", draft.DocumentedPractice.CommandDigest))
		deny(cli.ExitUsage, append(append([]string{}, selectedCold...), "--config", configPath))
		bad := filepath.Join(f.home, "modified-draft.json")
		raw := bytes.Replace(reviewFileBody, []byte("candidate-behavior"), []byte("wrong-check"), 1)
		if bytes.Equal(raw, reviewFileBody) {
			t.Fatal("fixture tamper did not change original")
		}
		for _, body := range [][]byte{raw, append([]byte(`{"review_only":true,`), reviewFileBody[1:]...), append(append([]byte{}, reviewFileBody...), []byte("\n{}")...), bytes.Repeat([]byte(" "), 32<<10+1)} {
			if e := os.WriteFile(bad, body, 0600); e != nil {
				t.Fatal(e)
			}
			deny(cli.ExitFailed, with(selectedCreate, "--review-file", bad))
		}
		// A coherent rehashed file still is not the exact independently
		// re-derived original draft. It must not become arbitrary Task input.
		forged := draft
		forged.Definition.Goal += " Independently altered goal."
		forged.ReviewDigest = ""
		unsigned, e := json.Marshal(forged)
		if e != nil {
			t.Fatal(e)
		}
		forged.ReviewDigest = goalMemorySHA("yifold-skill-author-draft-v1\x00" + string(unsigned))
		forgedBody, e := json.Marshal(forged)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(bad, forgedBody, 0600); e != nil {
			t.Fatal(e)
		}
		if v, e := app.ReadSkillAuthorDraftFile(bad, forged.ReviewDigest); e != nil || !reflect.DeepEqual(v, forged) {
			t.Fatal("coherent structural fixture did not reach live-proof guard", e)
		}
		deny(cli.ExitFailed, with(with(selectedCreate, "--review-file", bad), "--expect-review-digest", forged.ReviewDigest))
		link := filepath.Join(f.home, "linked-draft.json")
		if e := os.Symlink(path, link); e != nil {
			t.Fatal(e)
		}
		deny(cli.ExitFailed, with(selectedCreate, "--review-file", link))
		fifo := filepath.Join(f.home, "fifo-draft.json")
		if e := syscall.Mkfifo(fifo, 0600); e != nil {
			t.Fatal(e)
		}
		deny(cli.ExitFailed, with(selectedCreate, "--review-file", fifo))
		alias := filepath.Join(f.home, "ACCEPTED-AUTHOR-DRAFT.json")
		if a, e := os.Stat(alias); e == nil {
			b, e := os.Stat(path)
			if e != nil || !os.SameFile(a, b) {
				t.Fatal("unexpected alias identity", e)
			}
			deny(cli.ExitFailed, with(selectedCreate, "--review-file", alias))
		}
		for _, dir := range []string{target, otherTarget} {
			if entries, e := os.ReadDir(dir); e != nil || len(entries) != 0 {
				t.Fatal("refused file mutated author target", e)
			}
		}
		if b, e := os.ReadFile(path); e != nil || !bytes.Equal(b, reviewFileBody) {
			t.Fatal("original operator file changed", e)
		}
		t.Log("actual wrong proof, scope/config/time, mixed selectors, tampered/rehashed arbitrary goal/duplicate/trailing/oversize, symlink/FIFO and actual alias refuse before author state")
	}
	var v app.SkillAuthorCreateObservation
	if json.Unmarshal(f.require(cli.ExitOK, false, selectedCreate...), &v) != nil || v.Status != "created" || v.TaskID == "" || v.Current == nil || v.Current.ID != v.TaskID || v.Current.Revision != 1 || !reflect.DeepEqual(v.Current.Definition, draft.Definition) || v.Current.Completion != nil || v.Current.WorkflowBinding != nil {
		t.Fatal("matched actual author create did not consume original draft")
	}
	cold := append([]string{"skills", "read-reviewed-author-task"}, common...)
	cold = append(cold, "--expect-review-digest", draft.ReviewDigest, "--accepted-at", accepted, "--reason", reason)
	var after app.SkillAuthorCreateObservation
	if json.Unmarshal(f.require(cli.ExitOK, false, cold...), &after) != nil || !reflect.DeepEqual(v, after) {
		t.Fatal("matched actual author create cold mismatch")
	}
	if len(selectedCold) != 0 {
		var fileRead app.SkillAuthorCreateObservation
		if json.Unmarshal(f.require(cli.ExitOK, false, selectedCold...), &fileRead) != nil || !reflect.DeepEqual(v, fileRead) {
			t.Fatal("file and old receipt cold disagree")
		}
		f.require(cli.ExitFailed, false, selectedCreate...)
		f.require(cli.ExitFailed, false, create...)
		claims := filepath.Join(target, "skill-author-claims-"+strings.TrimPrefix(hash, "sha256:"))
		if rows, e := os.ReadDir(claims); e != nil || len(rows) != 1 {
			t.Fatal("old and file routes did not share one durable original slot", e)
		}
		fileCold = func(acceptedTask app.Task) {
			t.Helper()
			// No current author config or candidate prerequisite for historical read.
			moved := configPath + ".temporarily-absent"
			if e := os.Rename(configPath, moved); e != nil {
				t.Fatal(e)
			}
			defer func() {
				if e := os.Rename(moved, configPath); e != nil {
					t.Fatal(e)
				}
			}()
			var now, old app.SkillAuthorCreateObservation
			if json.Unmarshal(f.require(cli.ExitOK, false, selectedCold...), &now) != nil || json.Unmarshal(f.require(cli.ExitOK, false, cold...), &old) != nil || !reflect.DeepEqual(now, old) || now.Status != "created" || now.TaskID != v.TaskID || now.Current == nil || !reflect.DeepEqual(*now.Current, acceptedTask) {
				t.Fatal("original historical Task not exact after adoption and config absence")
			}
			if rows, e := os.ReadDir(claims); e != nil || len(rows) != 1 {
				t.Fatal("historical read changed original claim", e)
			}
			t.Log("actual exact file/old cold after independent author acceptance, install/enable and fresh C; original config absent, one original claim, no extra authority")
		}
		t.Log("actual file creation drops six copied selector fields; one explicitly accepted original Task, old/file replay refused, old/file cold exact")
	}
	return prepareActualReviewedAuthorPlanCLI(t, f.binary, f.workspace, f.home, *v.Current, create, spec), fileCold
}
