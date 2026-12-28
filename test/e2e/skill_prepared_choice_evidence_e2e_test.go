//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// 原真正失败任务的坐标与已独立核验回执，不是当前 J 的权限或输入。
type preparedChoiceNegativeB96 struct {
	scope   app.TaskScope
	query   app.FailedManualSkillReuseQuery
	receipt app.FailedManualSkillReuseReceipt
	recheck func(*testing.T)
}

// B96: use the existing three operator-facing commands on one new prepared
// ordinary Task. No recommendation service, historical receipt-as-authority,
// old package installation, or implicit model dispatch.
func provePreparedSkillChoiceEvidenceB96(t *testing.T, binary string, source app.TaskScope, approvedRaw string, sourceProof app.WorkspaceSkillCandidateSourceReview, variant *formalLearningVariant, negative *preparedChoiceNegativeB96, positiveScope app.TaskScope, positive app.AcceptedManualSkillReuseReceipt) {
	t.Helper()
	t.Run("current_prepared_choice_from_positive_and_negative_history_J", func(t *testing.T) {
		if negative == nil || negative.recheck == nil || variant == nil || !negative.query.Valid() || !negative.receipt.HistoricalOnly || !negative.receipt.TaskNotAccepted || negative.receipt.ExitCode != 19 || !negative.receipt.IndependentReviewNotStarted || !negative.receipt.CausalUnfitnessNotEstablished || !positive.HistoricalOnly || !positive.EffectNotMeasured || sourceProof.Name != positive.Name || sourceProof.PackageDigest != positive.PackageDigest || sourceProof.SkillSHA256 != positive.SkillSHA256 || sourceProof.PackageBytes != positive.PackageBytes || sourceProof.SkillSHA256 != goalMemorySHA(approvedRaw) || negative.receipt.Name == positive.Name || negative.receipt.PackageDigest == positive.PackageDigest {
			t.Fatal("need two original materially different selected historical outcomes")
		}
		nq, pq := negative.query, app.AcceptedManualSkillReuseQuery{WorkspaceHash: positive.Source.WorkspaceHash, TaskID: positive.Source.TaskID, TaskRevision: positive.Source.TaskRevision, CriterionID: positive.Source.CriterionID, Name: positive.Name, PackageDigest: positive.PackageDigest}
		if !pq.Valid() || nq.TaskID == pq.TaskID || nq.WorkspaceHash == pq.WorkspaceHash || sourceProof.WorkspaceHash == pq.WorkspaceHash || sourceProof.Source.TaskID == pq.TaskID {
			t.Fatal("original histories not independent")
		}
		svc := app.Service{}
		ctx := t.Context()
		negative.recheck(t)
		read := func(path string) []byte {
			t.Helper()
			b, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			return b
		}
		info := func(path string) os.FileInfo {
			t.Helper()
			i, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			return i
		}
		tmp := func() string {
			t.Helper()
			p, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			return p
		}
		home, workspace, state, coldHome := tmp(), tmp(), tmp(), tmp()
		for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
			t.Setenv(k, v)
		}
		// Independent current J: same actual changed executable, new fixed
		// sample and verifier. It will stop at the explicitly reached Ask.
		j := *variant
		j.TransferSubtest = "J"
		j.TransferFile = "j.txt"
		j.TransferInput = "larch-j\nbeech-j\nlarch-j\n"
		j.TransferOutput = "beech-j\nlarch-j\n"
		j.TransferProgramOutput = "J_OUTPUT=beech-j|larch-j\nINVALID_EXIT=5\n"
		j.TransferGoal = "为当前独立任务记录本机工具适用的命令行选项，等待用户实际批准写入并由已固定程序校验新 J 输入与错误输入。"
		j.TransferCriterion = "current-j-behavior"
		j.TransferStatement = "独立固定程序对当前 J 输入核对精确结果，并拒绝错误输入；独立审查核对原记录。"
		compiled := read(filepath.Join(source.Workspace, "fixture-cli"))
		if len(compiled) == 0 || !bytes.Equal(compiled, read(filepath.Join(positiveScope.Workspace, "fixture-cli"))) || !bytes.Equal(compiled, read(filepath.Join(negative.scope.Workspace, "fixture-cli"))) {
			t.Fatal("not the same actually changed compiled CLI")
		}
		files := map[string][]byte{"fixture-cli": compiled, j.TransferFile: []byte(j.TransferInput), "invalid-e.txt": []byte(transferInvalidInput), "verify-transfer": []byte(j.TransferVerifier())}
		for k, v := range files {
			mode := os.FileMode(0600)
			if k == "fixture-cli" || k == "verify-transfer" {
				mode = 0700
			}
			if e := os.WriteFile(filepath.Join(workspace, k), v, mode); e != nil {
				t.Fatal(e)
			}
		}
		formalLearningGit(t, workspace, "init", "-q", "-b", "main", "--template=")
		formalLearningGit(t, workspace, "add", "--", "fixture-cli", j.TransferFile, "invalid-e.txt", "verify-transfer")
		formalLearningGit(t, workspace, "commit", "-qm", "freeze independent current J")
		head, index := formalLearningGit(t, workspace, "rev-parse", "HEAD"), read(filepath.Join(workspace, ".git", "index"))
		frozen := func() {
			t.Helper()
			for k, v := range files {
				if !bytes.Equal(read(filepath.Join(workspace, k)), v) {
					t.Fatal("current frozen bytes changed", k)
				}
			}
			if formalLearningGit(t, workspace, "rev-parse", "HEAD") != head || formalLearningGit(t, workspace, "diff", "HEAD", "--") != "" || !bytes.Equal(read(filepath.Join(workspace, ".git", "index")), index) {
				t.Fatal("current tracked Git changed")
			}
		}
		absent := func(path string) {
			t.Helper()
			if _, e := os.Lstat(path); !os.IsNotExist(e) {
				t.Fatal("unexpected current file or package", filepath.Base(path), e)
			}
		}
		p := &formalTransferProvider{t: t, calls: map[string]int{}, rawSHA: sourceProof.SkillSHA256, transferVariant: &j}
		server := httptest.NewServer(http.HandlerFunc(p.serve))
		defer server.Close()
		cfgPath := filepath.Join(home, ".yifold", "config.yaml")
		if e := os.MkdirAll(filepath.Dir(cfgPath), 0700); e != nil {
			t.Fatal(e)
		}
		cfgRaw := baseSignalConfig(server.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: " + j.TransferCriterion + "\n      argv: [./verify-transfer]\n      cwd: .\n"
		if e := os.WriteFile(cfgPath, []byte(cfgRaw), 0600); e != nil {
			t.Fatal(e)
		}
		cfg, e := config.Load(cfgPath, config.Overrides{})
		if e != nil || cfg.Provider.BaseURL != server.URL || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "ask" || cfg.MCP != nil || cfg.Skills == nil || !cfg.Skills.Enabled {
			t.Fatal("current explicit config unavailable", e)
		}
		hash, e := app.WorkspaceHash(workspace, cfg)
		if e != nil || hash == nq.WorkspaceHash || hash == pq.WorkspaceHash || hash == sourceProof.WorkspaceHash {
			t.Fatal("current scope not independent", e)
		}
		f := taskCLI{binary, workspace, state, cfgPath}
		num := func(n uint64) string { return strconv.FormatUint(n, 10) }
		// Fresh historical invocations cannot read current config or key.
		shell := func(want int, envHome, dir string, args ...string) []byte {
			t.Helper()
			runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(runCtx, binary, args...)
			cmd.Dir = dir
			cmd.Env = []string{"HOME=" + envHome, "USERPROFILE=" + envHome, "XDG_CONFIG_HOME=" + filepath.Join(envHome, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			raw, e := cmd.Output()
			code := 0
			if e != nil {
				var x *exec.ExitError
				if !errors.As(e, &x) {
					t.Fatal(e)
				}
				code = x.ExitCode()
			}
			if runCtx.Err() != nil || code != want || want != 0 && len(raw) != 0 || want == 0 && (stderr.Len() != 0 || bytes.Count(raw, []byte("\n")) != 1) {
				t.Fatalf("actual %v exit=%d want=%d: %s", args[:2], code, want, stderr.String())
			}
			for _, secret := range []string{"e2e-task-fixture", approvedRaw, workspace, state, home, coldHome, negative.scope.Workspace, negative.scope.StateDir, positiveScope.Workspace, positiveScope.StateDir} {
				if strings.Contains(string(raw), secret) {
					t.Fatal("historical/management CLI returned raw private input")
				}
			}
			return raw
		}
		historicalArgs := func(action string, q app.AcceptedManualSkillReuseQuery, s app.TaskScope) []string {
			return []string{"skills", action, q.Name, "--workspace", s.Workspace, "--state-dir", s.StateDir, "--expect-workspace-hash", q.WorkspaceHash, "--expect-package-digest", q.PackageDigest, "--task-id", string(q.TaskID), "--task-revision", num(q.TaskRevision), "--criterion-id", q.CriterionID, "--json"}
		}
		negArgs := historicalArgs("review-failed-reuse", app.AcceptedManualSkillReuseQuery(nq), negative.scope)
		posArgs := historicalArgs("review-accepted-reuse", pq, positiveScope)
		history := func() {
			t.Helper()
			var a app.FailedManualSkillReuseReceipt
			var b app.AcceptedManualSkillReuseReceipt
			if json.Unmarshal(shell(0, coldHome, workspace, negArgs...), &a) != nil || !reflect.DeepEqual(a, negative.receipt) || json.Unmarshal(shell(0, coldHome, workspace, posArgs...), &b) != nil || !reflect.DeepEqual(b, positive) {
				t.Fatal("actual historical proofs not exact original independent facts")
			}
			if a.Name != nq.Name || a.PackageDigest != nq.PackageDigest || a.WorkspaceHash != nq.WorkspaceHash || a.TaskID != nq.TaskID || a.TaskRevision != nq.TaskRevision || a.CriterionID != nq.CriterionID || a.WorkerRunID == "" || a.ProgramRunID == "" || a.WorkerRunID == a.ProgramRunID || a.ExitCode != 19 || !a.TaskNotAccepted || !a.CurrentCompatibilityNotVerified || !a.CausalUnfitnessNotEstablished || b.Name != pq.Name || b.Source.TaskID != pq.TaskID || b.Source.WorkspaceHash != pq.WorkspaceHash || b.Source.CriterionID != pq.CriterionID || b.Source.TaskRevision != pq.TaskRevision || !b.HistoricalOnly || !b.EffectNotMeasured {
				t.Fatal("mistaken accepted/negative evidence")
			}
			seen := map[domain.RunID]bool{}
			for _, id := range []domain.RunID{a.WorkerRunID, a.ProgramRunID, b.WorkerRunID, b.ProgramRunID, domain.RunID(b.Source.ReviewRunID)} {
				if id == "" || seen[id] {
					t.Fatal("not five distinct original Runs")
				}
				seen[id] = true
			}
			if files, e := os.ReadDir(coldHome); e != nil || len(files) != 0 {
				t.Fatal("history created current HOME", e)
			}
		}
		positiveTask, e := svc.GetTask(ctx, positiveScope, pq.TaskID)
		if e != nil || positiveTask.State != task.Completed || positiveTask.Revision != pq.TaskRevision {
			t.Fatal("original positive Task absent", e)
		}
		positiveDir := filepath.Join(positiveScope.Workspace, ".agent", "skills", pq.Name)
		positiveBody := filepath.Join(positiveDir, "SKILL.md")
		positiveDirInfo, positiveBodyInfo := info(positiveDir), info(positiveBody)
		positiveRaw := read(positiveBody)
		checkPositivePackage := func() {
			t.Helper()
			v, e := svc.ReadWorkspaceSkillCandidateInstall(ctx, positiveScope.Workspace, pq.WorkspaceHash, pq.Name, pq.PackageDigest)
			if e != nil || v.Status != "present" || v.Enabled == nil || !*v.Enabled || v.Name != pq.Name || v.PackageDigest != pq.PackageDigest || v.PackageFiles != 1 || v.PackageBytes != positive.PackageBytes ||
				!os.SameFile(positiveDirInfo, info(positiveDir)) || !os.SameFile(positiveBodyInfo, info(positiveBody)) || !positiveBodyInfo.ModTime().Equal(info(positiveBody).ModTime()) || !bytes.Equal(positiveRaw, read(positiveBody)) || goalMemorySHA(string(positiveRaw)) != positive.SkillSHA256 {
				t.Fatal("original positive package changed", e)
			}
			absent(filepath.Join(positiveDir, ".yifold-disabled"))
		}
		checkPositivePackage()
		positiveRuns := map[domain.RunID][]domain.Event{}
		for _, r := range []domain.RunID{positive.WorkerRunID, positive.ProgramRunID, domain.RunID(positive.Source.ReviewRunID)} {
			v, e := svc.Inspect(ctx, positiveScope.Workspace, positiveScope.StateDir, positiveScope.Config, r, true)
			if e != nil || v.Projection.State != domain.RunCompleted {
				t.Fatal("original historical Run absent", e)
			}
			positiveRuns[r] = v.Events
		}
		// User separately adopts the actual accepted source into J. The
		// original historical failure is not an installation instruction.
		srcFile := filepath.Join(source.Workspace, filepath.FromSlash(j.Relative()))
		srcRaw, srcInfo := read(srcFile), info(srcFile)
		if string(srcRaw) != approvedRaw {
			t.Fatal("original accepted source changed")
		}
		histSourceQuery := app.WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: sourceProof.WorkspaceSkillCandidateInstallSelection, SourceTaskID: sourceProof.Source.TaskID, SourceTaskRevision: sourceProof.Source.TaskRevision, SourceCriterionID: sourceProof.Source.CriterionID}
		originalSource, e := svc.ReadAcceptedSkillAuthorHistory(ctx, source, histSourceQuery)
		if e != nil || !reflect.DeepEqual(originalSource, sourceProof) {
			t.Fatal("same original author history absent", e)
		}
		proofFile := filepath.Join(home, "original-reviewed-author.json")
		encoded, e := json.Marshal(originalSource)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(proofFile, encoded, 0600); e != nil {
			t.Fatal(e)
		}
		oldInstalled := filepath.Join(workspace, ".agent", "skills", nq.Name)
		installed := filepath.Join(workspace, ".agent", "skills", pq.Name)
		bodyPath := filepath.Join(installed, "SKILL.md")
		recipe := filepath.Join(workspace, "recipe.txt")
		absent(oldInstalled)
		absent(installed)
		absent(recipe)
		var adopted app.AcceptedTransferredSkillInstallReceipt
		raw := shell(0, home, workspace, "skills", "install-accepted-transfer", proofFile, "--confirm-package-digest", pq.PackageDigest, "--source-workspace", source.Workspace, "--source-state-dir", source.StateDir, "--workspace", workspace, "--state-dir", state, "--config", cfgPath, "--json")
		if json.Unmarshal(raw, &adopted) != nil || !adopted.Disabled || adopted.Name != pq.Name || adopted.PackageDigest != pq.PackageDigest || adopted.PackageBytes != int64(len(approvedRaw)) || adopted.WorkspaceHash != hash || !reflect.DeepEqual(adopted.OriginalSource, sourceProof.Source) || !bytes.Equal(read(bodyPath), srcRaw) {
			t.Fatal("separate actual adoption mismatch")
		}
		if marker := info(filepath.Join(installed, ".yifold-disabled")); !marker.Mode().IsRegular() || marker.Size() != 0 {
			t.Fatal("must be disabled before separate user enable")
		}
		shell(0, home, workspace, "skills", "enable-reviewed", pq.Name, "--workspace", workspace, "--expect-package-digest", pq.PackageDigest, "--json")
		absent(filepath.Join(installed, ".yifold-disabled"))
		physicalBody, physicalDir := info(bodyPath), info(installed)
		assertInstalled := func() {
			t.Helper()
			if !os.SameFile(physicalDir, info(installed)) || !os.SameFile(physicalBody, info(bodyPath)) || !physicalBody.ModTime().Equal(info(bodyPath).ModTime()) || !bytes.Equal(read(bodyPath), srcRaw) {
				t.Fatal("new exact current package changed")
			}
			absent(oldInstalled)
			absent(filepath.Join(installed, ".yifold-disabled"))
			absent(recipe)
		}
		assertInstalled()
		// Current exact ordinary Task and fixed reviewed plan, no provider.
		created := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", j.TransferGoal, "--accept", j.TransferStatement, "--criterion-id", j.TransferCriterion, "--check", j.TransferCriterion))
		id := string(created.ID)
		if created.ID == nq.TaskID || created.ID == pq.TaskID || created.ID == sourceProof.Source.TaskID {
			t.Fatal("current Task borrowed prior")
		}
		plan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "5"))
		saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", id, "--task-revision", num(created.Revision), "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "5"))
		anchor := []string{id, "--task-revision", num(created.Revision), "--definition-revision", num(saved.Revision), "--plan-digest", plan.Digest}
		admission := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, f.run(t, 0, append([]string{"task", "plan-admission"}, anchor...)...))
		f.run(t, 0, append([]string{"task", "prepare-reviewed-plan"}, append(anchor, "--config-fingerprint", admission.ConfigFingerprint)...)...)
		prepared := f.get(t, created.ID)
		if prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.Workflow != nil || prepared.State != task.Active || prepared.Completion != nil || admission.MaxModelRequests != 5 {
			t.Fatal("actual original current prepared Task missing")
		}
		opts := app.PreparedTaskFirstStartOptions{Revision: prepared.Revision, WorkflowID: app.WorkflowID(prepared.WorkflowBinding.WorkflowID), DefinitionRevision: saved.Revision}
		noDispatch := func() {
			t.Helper()
			runs, e := svc.ListRuns(ctx, workspace, state, cfg)
			counts, _, _, _ := p.facts()
			if e != nil || len(runs) != 0 || len(counts) != 0 || !reflect.DeepEqual(f.get(t, created.ID), prepared) {
				t.Fatal("read-only comparison dispatched or changed Task", e)
			}
			assertInstalled()
			frozen()
		}
		noDispatch()
		// Actual operator comparison via three existing command classes.
		history()
		bad := append([]string(nil), negArgs...)
		bad[len(bad)-2] = "not-original"
		shell(cli.ExitFailed, coldHome, workspace, bad...)
		bad = append([]string(nil), posArgs...)
		bad[len(bad)-2] = "not-original"
		shell(cli.ExitFailed, coldHome, workspace, bad...)
		oldArgs := preparedSkillArgs(created.ID, opts, nq.Name, nq.PackageDigest)
		newArgs := preparedSkillArgs(created.ID, opts, pq.Name, pq.PackageDigest)
		if raw := f.run(t, cli.ExitFailed, append([]string{"task", "review-prepared-skill"}, oldArgs...)...); len(raw) != 0 {
			t.Fatal("unavailable old current review produced a receipt")
		}
		check := func() app.PreparedTaskSkillStartReview {
			t.Helper()
			raw := f.run(t, 0, append([]string{"task", "review-prepared-skill"}, newArgs...)...)
			var v app.PreparedTaskSkillStartReview
			if json.Unmarshal(raw, &v) != nil || bytes.Count(raw, []byte("\n")) != 1 || !v.ReviewOnly || !contract.ValidEvidenceDigest(v.ReviewDigest) || v.TaskID != created.ID || v.PreparedRevision != opts.Revision || v.WorkflowID != opts.WorkflowID || v.DefinitionRevision != opts.DefinitionRevision || v.WorkspaceHash != hash || v.ReviewedPlanDigest != plan.Digest || v.DefinitionSHA256 != prepared.WorkflowBinding.DefinitionArtifact.SHA256 || v.ConfigFingerprint != admission.ConfigFingerprint || v.AcceptanceDigest != prepared.Definition.AcceptanceDigest || v.Name != pq.Name || v.PackageDigest != positive.PackageDigest || v.SkillSHA256 != positive.SkillSHA256 || v.PackageBytes != positive.PackageBytes || v.PackageFiles != 1 || v.MaxModelRequests != 5 || v.ProviderOrigin != server.URL || v.ProviderModel != cfg.Provider.Model || v.ProviderProtocol != string(cfg.Provider.Protocol) || v.MaxInputTokens <= 0 || v.MaxOutputTokens <= 0 || v.MaxWallTime == "" {
				t.Fatal("new option not current exact review with bounded admission")
			}
			// Source/content digests include current physical source. The old
			// scope's digest is not required to match nor asserted as lineage.
			if strings.Contains(string(raw), approvedRaw) || strings.Contains(string(raw), "e2e-task-fixture") {
				t.Fatal("current review leaked body/key")
			}
			return v
		}
		compared := check()
		staleOpts := opts
		staleOpts.Revision++
		f.run(t, cli.ExitFailed, append([]string{"task", "review-prepared-skill"}, preparedSkillArgs(created.ID, staleOpts, pq.Name, pq.PackageDigest)...)...)
		noDispatch()
		t.Logf("current actual J %s revision %d: old %s original check %s exit19, current pre-review not confirmed (no old package here); new %s original criterion %s accepted, current exact reviewable at %s / requests<=%d. No automatic selection, efficacy or current check claim.", created.ID, opts.Revision, nq.Name, negative.receipt.FailedCheckID, pq.Name, pq.CriterionID, compared.ReviewedPlanDigest, compared.MaxModelRequests)
		// Separate explicit user choice and existing fresh B59 review and
		// first-start confirmation. No auto action follows the comparison.
		selected := check()
		if !reflect.DeepEqual(compared, selected) {
			t.Fatal("not same current reviewed scope")
		}
		noDispatch()
		f.run(t, cli.ExitApproval, append(append([]string{"task", "start-prepared-with-skill"}, newArgs...), "--expect-review-digest", selected.ReviewDigest)...)
		current := f.get(t, created.ID)
		if current.ID != created.ID || current.State != task.Active || current.Completion != nil || current.Workflow == nil || current.Workflow.Finished || !current.Workflow.ReviewedManualSkillSelectedV1 || current.Workflow.ResumeIndex != 0 || current.Workflow.PendingApproval == nil || len(current.Workflow.Steps) != 4 || current.Workflow.WorkflowID != string(opts.WorkflowID) {
			t.Fatal("current explicit new choice did not reach original Ask")
		}
		ask := current.Workflow.PendingApproval
		runs, e := svc.ListRuns(ctx, workspace, state, cfg)
		if e != nil || len(runs) != 1 || runs[0].ID != ask.RunID {
			t.Fatal("unexpected current Program/Review or other Run", e)
		}
		counts, mode, _, loaded := p.facts()
		if !reflect.DeepEqual(counts, map[string]int{"worker": 2}) || loaded == nil || loaded.Name != pq.Name || loaded.SHA256 != positive.SkillSHA256 || loaded.SourceDigest != selected.SourceDigest || !learnModePattern.MatchString(mode) {
			t.Fatal("actual selected new material not loaded")
		}
		for _, s := range current.Workflow.Steps[1:] {
			if s.RunID != "" || len(s.Attempts) != 0 {
				t.Fatal("downstream action before approval")
			}
		}
		worker, e := svc.Inspect(ctx, workspace, state, cfg, ask.RunID, true)
		if e != nil || worker.Projection.PendingApproval == nil || worker.Projection.PendingApproval.OperationID != ask.OperationID || worker.Projection.PendingOperation != nil {
			t.Fatal("original current Worker not exact pending", e)
		}
		loads, appended, asks, calls, proposed := 0, 0, 0, 0, 0
		var loadOp domain.OperationID
		for _, ev := range worker.Events {
			switch ev.Type {
			case domain.EventModelRequestStarted:
				calls++
			case domain.EventOperationSucceeded:
				var body struct {
					ToolName string              `json:"tool_name"`
					Result   contract.ToolResult `json:"result"`
				}
				var skill contract.SkillContent
				if ev.OperationID == nil || json.Unmarshal(ev.Payload, &body) != nil || body.ToolName != "skill" || !body.Result.OK || json.Unmarshal(body.Result.Data, &skill) != nil || !reflect.DeepEqual(skill, *loaded) {
					t.Fatal("unexpected current successful operation")
				}
				loadOp = *ev.OperationID
				loads++
			case domain.EventToolResultAppended:
				if ev.OperationID != nil && *ev.OperationID == loadOp {
					var x contract.ToolResult
					var v contract.SkillContent
					if json.Unmarshal(ev.Payload, &x) != nil || !x.OK || json.Unmarshal(x.Data, &v) != nil || !reflect.DeepEqual(v, *loaded) {
						t.Fatal("new actual skill not accepted/appended")
					}
					appended++
				}
			case domain.EventToolCallProposed:
				if ev.OperationID != nil && *ev.OperationID == ask.OperationID {
					var x struct {
						ToolName  string          `json:"tool_name"`
						Arguments json.RawMessage `json:"arguments"`
					}
					var patch struct {
						Path, Mode, Content string
						Expected            string `json:"expected_sha256"`
					}
					if json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != "apply_patch" || json.Unmarshal(x.Arguments, &patch) != nil || patch.Path != "recipe.txt" || patch.Mode != "create" || patch.Expected != "absent" || patch.Content != mode+"\n" {
						t.Fatal("wrong current exact patch proposal")
					}
					proposed++
				}
			case domain.EventApprovalRequested:
				if ev.OperationID == nil || *ev.OperationID != ask.OperationID {
					t.Fatal("unexpected other approval")
				}
				asks++
			case domain.EventOperationStarted:
				if ev.OperationID != nil && *ev.OperationID == ask.OperationID {
					t.Fatal("patch started before approval")
				}
			}
		}
		if loads != 1 || appended != 1 || asks != 1 || calls != 2 || proposed != 1 {
			t.Fatal("wrong actual new choice lifecycle counts", loads, appended, asks, calls, proposed)
		}
		assertInstalled()
		frozen()
		history()
		negative.recheck(t)
		checkPositivePackage()
		if v, e := svc.GetTask(ctx, positiveScope, pq.TaskID); e != nil || !reflect.DeepEqual(v, positiveTask) {
			t.Fatal("original positive task changed", e)
		}
		for id, before := range positiveRuns {
			v, e := svc.Inspect(ctx, positiveScope.Workspace, positiveScope.StateDir, positiveScope.Config, id, true)
			if e != nil || !reflect.DeepEqual(before, v.Events) {
				t.Fatal("original positive journal changed", e)
			}
		}
		if v, e := svc.ReadAcceptedSkillAuthorHistory(ctx, source, histSourceQuery); e != nil || !reflect.DeepEqual(v, originalSource) || !os.SameFile(srcInfo, info(srcFile)) || !srcInfo.ModTime().Equal(info(srcFile).ModTime()) || !bytes.Equal(srcRaw, read(srcFile)) {
			t.Fatal("original author source changed", e)
		}
		if after, _, _, _ := p.facts(); !reflect.DeepEqual(after, counts) {
			t.Fatal("cold comparison triggered new provider")
		}
		t.Logf("operator separately chose %s in new J: exact 1 original Worker, 2 local synthetic requests, 1 recorded skill load and 1 pending patch Ask; no J patch/Program/Review/acceptance or old package install, old/positive original histories unchanged.", pq.Name)
	})
}
