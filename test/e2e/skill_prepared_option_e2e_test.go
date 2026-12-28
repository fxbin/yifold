//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// Only operator-selected J coordinates form the K query. The original receipt
// is the independent expectation, never passed as authority to the option API.
func provePreparedSkillOptionB98(t *testing.T, prior taskCLI, scope app.TaskScope, j app.TaskView, historical app.AcceptedManualSkillReuseReceipt, home string) {
	t.Helper()
	t.Run("accepted_task_identity_to_new_prepared_K", func(t *testing.T) {
		svc := app.Service{}
		ctx := t.Context()
		num := func(n uint64) string { return strconv.FormatUint(n, 10) }
		oldRaw := prior.run(t, 0, "task", "get", string(j.ID))
		var old struct {
			Workflow map[string]json.RawMessage `json:"workflow"`
		}
		if json.Unmarshal(oldRaw, &old) != nil || string(old.Workflow["reviewed_manual_skill_selected_v1"]) != "true" || bytes.Contains(oldRaw, []byte(historical.PackageDigest)) || bytes.Contains(oldRaw, []byte(historical.Name)) {
			t.Fatal("ordinary accepted Task detail no longer lacks historical selected identity")
		}
		historicalArgs := []string{"skills", "review-accepted-reuse", "--workspace", prior.workspace, "--state-dir", prior.state, "--expect-workspace-hash", historical.Source.WorkspaceHash, "--task-id", string(j.ID), "--task-revision", num(j.Revision), "--criterion-id", historical.Source.CriterionID, "--json"}
		run := func(want int, args ...string) []byte {
			t.Helper()
			cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(cctx, prior.binary, args...)
			cmd.Dir = prior.workspace
			cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			got := 0
			if err != nil {
				if x, ok := err.(*exec.ExitError); ok {
					got = x.ExitCode()
				} else {
					t.Fatal(err)
				}
			}
			if got != want || got != 0 && len(out) != 0 {
				t.Fatalf("actual %v exit=%d want=%d: %s", args[:2], got, want, stderr.String())
			}
			return out
		}
		run(cli.ExitUsage, historicalArgs...)
		t.Log("actual old Task detail has selection marker only, no name/digest; original exact historical CLI without those user coordinates refused")
		const goal = "为新的 K 样本记录明确选用的本机方式，不执行预先授权之外的动作。"
		const criterion = "current-k-behavior"
		const statement = "独立固定程序验证新 K 样本及错误输入，独立审查原记录。"
		var mu sync.Mutex
		calls := 0
		var material *contract.SkillContent
		provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			reject := func(reason string) { t.Error(reason); w.WriteHeader(400) }
			var q struct {
				Model    string
				Messages []ports.Message
				Tools    []struct{ Function struct{ Name string } }
			}
			if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(r.Body).Decode(&q) != nil || q.Model != "signal-model" || len(q.Messages) == 0 {
				reject("unexpected K request")
				return
			}
			calls++
			seenGoal := false
			var loaded []contract.SkillContent
			count := 0
			for _, m := range q.Messages {
				if m.Role != "user" {
					continue
				}
				if strings.Contains(m.Content, goal) {
					seenGoal = true
				}
				if strings.HasPrefix(m.Content, "以下技能说明来自此前已成功写入 Journal 的外部内容快照。") {
					_, raw, ok := strings.Cut(m.Content, "\n")
					if !ok || json.Unmarshal([]byte(raw), &loaded) != nil {
						reject("K wrong archived block")
						return
					}
					count++
				}
			}
			if !seenGoal {
				reject("K exact user goal absent")
				return
			}
			switch calls {
			case 1:
				if count != 0 {
					reject("K skill exposed before actual load")
					return
				}
				learnSSE(w, "worker", calls, "skill", encode(map[string]string{"name": historical.Name}), "")
			case 2:
				last := q.Messages[len(q.Messages)-1]
				var result contract.ToolResult
				if count != 1 || len(loaded) != 1 || last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Truncated || loaded[0].Name != historical.Name || loaded[0].SHA256 != historical.SkillSHA256 || loaded[0].Scope != "workspace" {
					reject("K actual chosen material absent")
					return
				}
				mode, ok := learnModeFromSkill(loaded[0].Instructions)
				if !ok {
					reject("K actual skill mode missing")
					return
				}
				material = &loaded[0]
				learnSSE(w, "worker", calls, "apply_patch", encode(map[string]string{"path": "recipe-k.txt", "mode": "create", "expected_sha256": "absent", "content": mode + "\n"}), "")
			default:
				reject("unexpected new K request")
			}
		}))
		defer provider.Close()
		// K has its own distinct frozen sample and fixed program; no program is run
		// because the option/selection experiment stops at original K's approval.
		files := map[string]string{"k.txt": "zebra-k\nash-k\nzebra-k\n", "invalid-k.txt": "bad=1\n", "verify-k": "#!/bin/sh\nset -eu\nmode=$(cat recipe-k.txt)\n[ $(printf '%s\\n' \"$mode\" | wc -l | tr -d ' ') -eq 1 ]\n./fixture-cli \"$mode\" k.txt | cmp - expected-k.txt\nset +e\n./fixture-cli \"$mode\" invalid-k.txt >/dev/null 2>&1\nbad=$?\nset -e\n[ \"$bad\" -eq 5 ]\n", "expected-k.txt": "ash-k\nzebra-k\n"}
		for n, b := range files {
			mode := os.FileMode(0600)
			if n == "verify-k" {
				mode = 0700
			}
			if e := os.WriteFile(filepath.Join(prior.workspace, n), []byte(b), mode); e != nil {
				t.Fatal(e)
			}
		}
		cp := filepath.Join(home, "current-k.yaml")
		if e := os.WriteFile(cp, []byte(baseSignalConfig(provider.URL)+"\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: "+criterion+"\n      argv: [./verify-k]\n      cwd: .\n"), 0600); e != nil {
			t.Fatal(e)
		}
		cfg, e := config.Load(cp, config.Overrides{})
		if e != nil {
			t.Fatal(e)
		}
		kScope := app.TaskScope{Workspace: prior.workspace, StateDir: prior.state, Config: cfg}
		f := taskCLI{prior.binary, prior.workspace, prior.state, cp}
		created := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", goal, "--accept", statement, "--criterion-id", criterion, "--check", criterion))
		if created.ID == j.ID {
			t.Fatal("same original Task")
		}
		id := string(created.ID)
		plan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "5"))
		saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", id, "--task-revision", num(created.Revision), "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "5"))
		a := []string{id, "--task-revision", num(created.Revision), "--definition-revision", num(saved.Revision), "--plan-digest", plan.Digest}
		adm := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, f.run(t, 0, append([]string{"task", "plan-admission"}, a...)...))
		f.run(t, 0, append([]string{"task", "prepare-reviewed-plan"}, append(a, "--config-fingerprint", adm.ConfigFingerprint)...)...)
		prepared := f.get(t, created.ID)
		if prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.Workflow != nil || prepared.Completion != nil || prepared.State != task.Active {
			t.Fatal("new K not prepared")
		}
		opt := app.PreparedTaskFirstStartOptions{Revision: prepared.Revision, WorkflowID: app.WorkflowID(prepared.WorkflowBinding.WorkflowID), DefinitionRevision: saved.Revision}
		args := []string{"task", "review-prepared-skill-option", id, "--prepared-revision", num(opt.Revision), "--workflow-id", string(opt.WorkflowID), "--definition-revision", num(opt.DefinitionRevision), "--workspace", prior.workspace, "--state-dir", prior.state, "--expect-workspace-hash", historical.Source.WorkspaceHash, "--source-state-dir", prior.state, "--source-task-id", string(j.ID), "--source-task-revision", num(j.Revision), "--source-criterion-id", historical.Source.CriterionID, "--config", cp, "--json"}
		priorRuns, e := svc.ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config)
		if e != nil || len(priorRuns) != 3 {
			t.Fatal("not original three Runs", e)
		}
		journals := map[domain.RunID][]domain.Event{}
		for _, r := range priorRuns {
			v, e := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, r.ID, true)
			if e != nil {
				t.Fatal(e)
			}
			journals[r.ID] = v.Events
		}
		historyQ := app.AcceptedManualSkillReuseQuery{WorkspaceHash: historical.Source.WorkspaceHash, TaskID: j.ID, TaskRevision: j.Revision, CriterionID: historical.Source.CriterionID, Name: historical.Name, PackageDigest: historical.PackageDigest}
		history := func() {
			t.Helper()
			v, e := svc.ReadAcceptedManualSkillReuse(ctx, scope, historyQ)
			if e != nil || !reflect.DeepEqual(v, historical) || !reflect.DeepEqual(prior.get(t, j.ID), j) {
				t.Fatal("original accepted historical identity changed", e)
			}
			for id, old := range journals {
				v, e := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, id, true)
				if e != nil || !reflect.DeepEqual(v.Events, old) {
					t.Fatal("original history changed", e)
				}
			}
		}
		noDispatch := func() {
			t.Helper()
			mu.Lock()
			n := calls
			mu.Unlock()
			runs, e := svc.ListRuns(ctx, kScope.Workspace, kScope.StateDir, kScope.Config)
			if e != nil || len(runs) != 3 || n != 0 || !reflect.DeepEqual(f.get(t, created.ID), prepared) {
				t.Fatal("option mutated current task or dispatched", n, e)
			}
			if _, e := os.Lstat(filepath.Join(prior.workspace, "recipe-k.txt")); !os.IsNotExist(e) {
				t.Fatal("unapproved K patch")
			}
		}
		noDispatch()
		// Actual old command fails here only after genuine J acceptance and K preparation.
		raw := run(0, args...)
		var option struct {
			Version                     int                                 `json:"version"`
			ReviewOnly                  bool                                `json:"review_only"`
			EffectNotMeasured           bool                                `json:"effect_not_measured"`
			ApplicabilityNotEstablished bool                                `json:"applicability_not_established"`
			SelectionNotAuthorized      bool                                `json:"selection_not_authorized"`
			Source                      app.AcceptedManualSkillReuseReceipt `json:"source"`
			Target                      app.PreparedTaskSkillStartReview    `json:"target"`
		}
		if json.Unmarshal(raw, &option) != nil || option.Version != 1 || !option.ReviewOnly || !option.EffectNotMeasured || !option.ApplicabilityNotEstablished || !option.SelectionNotAuthorized || !reflect.DeepEqual(option.Source, historical) || option.Target.TaskID != created.ID || option.Target.PreparedRevision != opt.Revision || option.Target.WorkflowID != opt.WorkflowID || option.Target.DefinitionRevision != opt.DefinitionRevision || option.Target.WorkspaceHash != historical.Source.WorkspaceHash || option.Target.Name != historical.Name || option.Target.PackageDigest != historical.PackageDigest || option.Target.SkillSHA256 != historical.SkillSHA256 || option.Target.PackageBytes != historical.PackageBytes || option.Target.PackageFiles != 1 || option.Target.ReviewDigest != "" || option.Target.AcceptanceDigest == historical.Source.AcceptanceDigest || option.Target.AcceptanceDigest != prepared.Definition.AcceptanceDigest || option.Target.MaxModelRequests != 5 {
			t.Fatal("option not exact historical+current evidence")
		}
		if bytes.Contains(raw, []byte("review_digest")) || bytes.Contains(raw, []byte(prior.workspace)) || bytes.Contains(raw, []byte(prior.state)) || bytes.Contains(raw, []byte("e2e-task-fixture")) {
			t.Fatal("option exposed current confirm digest/path/key")
		}
		noDispatch()
		replace := func(key, value string) []string {
			a := append([]string(nil), args...)
			for i := range a {
				if a[i] == key {
					a[i+1] = value
					return a
				}
			}
			t.Fatal("missing " + key)
			return nil
		}
		for _, b := range [][2]string{{"--source-task-revision", num(j.Revision + 1)}, {"--source-criterion-id", "wrong"}, {"--prepared-revision", num(opt.Revision + 1)}, {"--definition-revision", num(opt.DefinitionRevision + 1)}, {"--workflow-id", "wf_reviewed_limit_" + strings.Repeat("f", 64)}, {"--expect-workspace-hash", "sha256:" + strings.Repeat("a", 64)}} {
			run(cli.ExitFailed, replace(b[0], b[1])...)
		}
		run(cli.ExitUsage, replace("--source-task-id", id)...)
		run(cli.ExitUsage, append(args, "--source-task-id", string(j.ID))...)
		alias := filepath.Join(home, "k-state-alias")
		if e := os.Symlink(prior.state, alias); e != nil {
			t.Fatal(e)
		}
		run(cli.ExitFailed, replace("--source-state-dir", alias)...)
		if e := os.Remove(alias); e != nil {
			t.Fatal(e)
		}
		noDispatch()
		pkgDir := filepath.Join(prior.workspace, ".agent", "skills", historical.Name)
		body := filepath.Join(pkgDir, "SKILL.md")
		original, e := os.ReadFile(body)
		if e != nil || goalMemorySHA(string(original)) != historical.SkillSHA256 {
			t.Fatal("original package", e)
		}
		// Disable is a separate real user action. Historical source must still read.
		disabledArgs := []string{"skills", "disable-reviewed", historical.Name, "--workspace", prior.workspace, "--expect-workspace-hash", historical.Source.WorkspaceHash, "--expect-package-digest", historical.PackageDigest, "--package-files", "1", "--package-bytes", strconv.FormatInt(historical.PackageBytes, 10), "--json"}
		run(0, disabledArgs...)
		run(cli.ExitFailed, args...)
		history()
		noDispatch()
		run(0, "skills", "enable-reviewed", historical.Name, "--workspace", prior.workspace, "--expect-package-digest", historical.PackageDigest, "--json")
		// Move exact directory out of discovery only in this isolated fixture.
		moved := filepath.Join(prior.workspace, "isolated-original-package")
		if e := os.Rename(pkgDir, moved); e != nil {
			t.Fatal(e)
		}
		run(cli.ExitFailed, args...)
		history()
		noDispatch()
		if e := os.Rename(moved, pkgDir); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(body, append(append([]byte{}, original...), []byte("\nchanged literal\n")...), 0600); e != nil {
			t.Fatal(e)
		}
		run(cli.ExitFailed, args...)
		history()
		noDispatch()
		if e := os.WriteFile(body, original, 0600); e != nil {
			t.Fatal(e)
		}
		if again := run(0, args...); !bytes.Equal(raw, again) {
			t.Fatal("restored old exact candidate option changed")
		}
		noDispatch()
		// Existing explicit fresh B59 review/start only after separate command.
		selArgs := preparedSkillArgs(created.ID, opt, option.Target.Name, option.Target.PackageDigest)
		v := twoRoundJSON[app.PreparedTaskSkillStartReview](t, f.run(t, 0, append([]string{"task", "review-prepared-skill"}, selArgs...)...))
		if !v.ReviewOnly || v.Name != option.Target.Name || v.PackageDigest != option.Target.PackageDigest || !contract.ValidEvidenceDigest(v.ReviewDigest) {
			t.Fatal("separate explicit review missing")
		}
		noDispatch()
		f.run(t, cli.ExitApproval, append(append([]string{"task", "start-prepared-with-skill"}, selArgs...), "--expect-review-digest", v.ReviewDigest)...)
		current := f.get(t, created.ID)
		if current.Workflow == nil || current.Workflow.PendingApproval == nil || !current.Workflow.ReviewedManualSkillSelectedV1 || current.Workflow.ResumeIndex != 0 || current.Completion != nil {
			t.Fatal("K original patch Ask missing")
		}
		ask := current.Workflow.PendingApproval
		mu.Lock()
		n, loaded := calls, material
		mu.Unlock()
		if n != 2 || loaded == nil || loaded.Name != historical.Name || loaded.SHA256 != historical.SkillSHA256 || loaded.SourceDigest != v.SourceDigest {
			t.Fatal("K actual chosen material not loaded", n)
		}
		newRuns, e := svc.ListRuns(ctx, kScope.Workspace, kScope.StateDir, kScope.Config)
		if e != nil || len(newRuns) != 4 {
			t.Fatal("expected exactly one new Worker", e)
		}
		ins, e := svc.Inspect(ctx, kScope.Workspace, kScope.StateDir, kScope.Config, ask.RunID, true)
		if e != nil {
			t.Fatal(e)
		}
		succeeded, proposed := 0, 0
		for _, ev := range ins.Events {
			if ev.Type == domain.EventOperationSucceeded {
				var terminal struct {
					ToolName string              `json:"tool_name"`
					Result   contract.ToolResult `json:"result"`
				}
				var lc contract.SkillContent
				if json.Unmarshal(ev.Payload, &terminal) != nil || terminal.ToolName != "skill" || !terminal.Result.OK || json.Unmarshal(terminal.Result.Data, &lc) != nil || !reflect.DeepEqual(lc, *loaded) {
					t.Fatal("K durable actual selected load mismatch")
				}
				succeeded++
			}
			if ev.OperationID != nil && *ev.OperationID == ask.OperationID {
				if ev.Type == domain.EventOperationStarted {
					t.Fatal("K patch before grant")
				}
				if ev.Type == domain.EventToolCallProposed {
					var prop struct {
						ToolName string `json:"tool_name"`
						Args     struct {
							Path, Mode, Content string
							Expected            string `json:"expected_sha256"`
						} `json:"arguments"`
					}
					mode, ok := learnModeFromSkill(loaded.Instructions)
					if !ok || json.Unmarshal(ev.Payload, &prop) != nil || prop.ToolName != "apply_patch" || prop.Args.Path != "recipe-k.txt" || prop.Args.Mode != "create" || prop.Args.Expected != "absent" || prop.Args.Content != mode+"\n" {
						t.Fatal("K pending proposal not derived from actual new load")
					}
					proposed++
				}
			}
		}
		if succeeded != 1 || proposed != 1 {
			t.Fatal("K load/Ask count", succeeded, proposed)
		}
		if _, e := os.Lstat(filepath.Join(prior.workspace, "recipe-k.txt")); !os.IsNotExist(e) {
			t.Fatal("K patch before explicit approval")
		}
		run(cli.ExitFailed, args...)
		after, e := svc.Inspect(ctx, kScope.Workspace, kScope.StateDir, kScope.Config, ask.RunID, true)
		mu.Lock()
		afterCalls := calls
		mu.Unlock()
		if e != nil || !reflect.DeepEqual(after.Events, ins.Events) || afterCalls != 2 || !reflect.DeepEqual(f.get(t, created.ID), current) {
			t.Fatal("option on attached K mutated original Ask", e)
		}
		history()
		t.Logf("actual source J %s accepted original skill; current distinct K %s one review-only eligible option without caller name/digest, disabled/missing/drift and wrong scope rejected, history unchanged; separate B59 review/start, 2 local substitutes/one load/new original Ask, no write or prior authority, no causality", j.ID, created.ID)
	})
}
