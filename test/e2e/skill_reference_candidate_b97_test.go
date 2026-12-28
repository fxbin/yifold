//go:build e2e && (darwin || linux)

package e2e_test

import (
	"encoding/json"
	"fmt"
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

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestB97AcceptedReferenceCandidateActualE2E(t *testing.T) {
	proveB97AcceptedReferenceCandidateActual(t, nil)
}

func proveB97AcceptedReferenceCandidateActual(t *testing.T, after func(*testing.T, taskCLI, app.TaskScope, app.WorkspaceSkillReferenceSourceReview, string, []string)) {
	const name = "reference-practice-fixture"
	const criterion = "reference-procedure"
	paths := []string{"candidate-skill/" + name + "/SKILL.md", "candidate-skill/" + name + "/references/guide.md"}
	bodies := []string{"---\nname: " + name + "\ndescription: Review a local reference before practice.\ndisable-model-invocation: true\nuser-invocable: true\n---\nRead references/guide.md before the fixed local exercise.\n", "Use only the reviewed local exercise. Stop on unknown and do not reuse permission.\n"}
	goal := "Create only the two agreed candidate documents, then wait for independent verification."
	var mu sync.Mutex
	var worker, review int
	var digest string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var call struct {
			Model    string
			Messages []ports.Message
			Tools    []struct{ Function struct{ Name string } }
		}
		fail := func(s string) { t.Error(s); w.WriteHeader(400) }
		if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(r.Body).Decode(&call) != nil || call.Model != "signal-model" || len(call.Messages) == 0 {
			fail("invalid local request")
			return
		}
		role := "worker"
		frozen := ""
		for _, m := range call.Messages {
			if m.Role == "user" {
				if _, tail, ok := strings.Cut(m.Content, "冻结验证上下文：\n"); ok {
					frozen, _, _ = strings.Cut(tail, "\n仅输出")
					role = "review"
				}
			}
		}
		var n int
		if role == "worker" {
			worker++
			n = worker
			if !strings.Contains(fmt.Sprint(call.Messages), goal) {
				fail("original goal missing")
				return
			}
		} else {
			review++
			n = review
			var v struct {
				TargetRunID      string                       `json:"target_run_id"`
				AcceptanceDigest string                       `json:"acceptance_digest"`
				ProgramCriteria  []contract.CriterionEvidence `json:"program_criteria"`
			}
			if worker != 3 || json.Unmarshal([]byte(frozen), &v) != nil || v.TargetRunID == "" || v.AcceptanceDigest != digest || len(v.ProgramCriteria) != 1 || v.ProgramCriteria[0].Status != contract.CheckPassed {
				fail("independent fixed Program context missing")
				return
			}
		}
		if n > 3 {
			fail("extra request")
			return
		}
		if n > 1 {
			last := call.Messages[len(call.Messages)-1]
			var result contract.ToolResult
			if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Truncated || result.SHA256 != goalMemorySHA(bodies[n-2]) || result.Bytes != int64(len(bodies[n-2])) {
				fail("original bytes not proved")
				return
			}
			if role == "review" {
				var d struct {
					Path, Content string
					Offset, Limit int64
					TotalBytes    int64 `json:"total_bytes"`
				}
				if json.Unmarshal(result.Data, &d) != nil || d.Path != paths[n-2] || d.Content != bodies[n-2] || d.Offset != 0 || d.TotalBytes != int64(len(bodies[n-2])) || d.Limit < d.TotalBytes {
					fail("full read missing")
					return
				}
			}
		}
		if n == 3 {
			if role == "worker" {
				learnSSE(w, role, n, "", nil, "Created exact two candidate files; no adoption.")
			} else {
				learnSSE(w, role, n, "", nil, `{"findings":[]}`)
			}
			return
		}
		if role == "worker" {
			learnSSE(w, role, n, "apply_patch", encode(map[string]string{"path": paths[n-1], "mode": "create", "expected_sha256": "absent", "content": bodies[n-1]}), "")
		} else {
			learnSSE(w, role, n, "read_file", encode(map[string]any{"path": paths[n-1], "offset": 0, "limit": len(bodies[n-1])}), "")
		}
	}))
	defer provider.Close()
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	ws, state, cp := physical(), physical(), filepath.Join(physical(), "config.yaml")
	write := func(p, s string, mode os.FileMode) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(ws, p), []byte(s), mode); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.MkdirAll(filepath.Join(ws, filepath.Dir(paths[1])), 0700); e != nil {
		t.Fatal(e)
	}
	write("expected-main", bodies[0], 0600)
	write("expected-guide", bodies[1], 0600)
	verify := "#!/bin/sh\nset -eu\n[ \"$#\" = 0 ] || exit 5\n"
	for i, p := range paths {
		verify += "[ -f '" + p + "' ] && [ ! -L '" + p + "' ] && [ ! -x '" + p + "' ]\n"
		expected := []string{"expected-main", "expected-guide"}[i]
		verify += "cmp '" + p + "' " + expected + "\n"
	}
	verify += "[ \"$(find 'candidate-skill/" + name + "' -type f | wc -l | tr -d ' ')\" = 2 ]\n[ -z \"$(find 'candidate-skill/" + name + "' -type l -print)\" ]\nprintf 'TWO_REFERENCES_VERIFIED\\n'\n"
	write("verify-reference", verify, 0700)
	if e := os.WriteFile(cp, []byte(baseSignalConfig(provider.URL)+"\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: "+criterion+"\n      argv: [./verify-reference]\n      cwd: .\n"), 0600); e != nil {
		t.Fatal(e)
	}
	f := taskCLI{buildYiFoldBinary(t), ws, state, cp}
	num := func(v uint64) string { return strconv.FormatUint(v, 10) }
	created := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", goal, "--accept", "Two exact non-executable candidate documents checked independently", "--criterion-id", criterion, "--check", criterion))
	mu.Lock()
	digest = created.Definition.AcceptanceDigest
	mu.Unlock()
	id := string(created.ID)
	plan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "8"))
	saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", id, "--task-revision", num(created.Revision), "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "8"))
	a := []string{id, "--task-revision", num(created.Revision), "--definition-revision", num(saved.Revision), "--plan-digest", plan.Digest}
	admission := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, f.run(t, 0, append([]string{"task", "plan-admission"}, a...)...))
	a = append(a, "--config-fingerprint", admission.ConfigFingerprint)
	f.run(t, 0, append([]string{"task", "prepare-reviewed-plan"}, a...)...)
	f.run(t, cli.ExitApproval, append([]string{"task", "run-reviewed-plan"}, a...)...)
	cfg, e := config.Load(cp, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	svc := app.Service{}
	scope := app.TaskScope{Workspace: ws, StateDir: state, Config: cfg}
	for i := 0; i < 3; i++ {
		v := f.get(t, created.ID)
		w := v.Workflow
		if w == nil || w.PendingApproval == nil || (i < 2 && w.ResumeIndex != 0) || (i == 2 && w.ResumeIndex != 1) {
			t.Fatal("wrong pending stage", i)
		}
		p := w.PendingApproval
		run, e := svc.Inspect(t.Context(), ws, state, cfg, p.RunID, true)
		if e != nil {
			t.Fatal(e)
		}
		found := 0
		for _, ev := range run.Events {
			if ev.OperationID == nil || *ev.OperationID != p.OperationID {
				continue
			}
			if ev.Type == domain.EventOperationStarted {
				t.Fatal("started before grant")
			}
			if i < 2 && ev.Type == domain.EventToolCallProposed {
				var x struct {
					ToolName  string `json:"tool_name"`
					Arguments struct {
						Path, Mode, Content string
						Expected            string `json:"expected_sha256"`
					} `json:"arguments"`
				}
				if json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != "apply_patch" || x.Arguments.Path != paths[i] || x.Arguments.Mode != "create" || x.Arguments.Expected != "absent" || x.Arguments.Content != bodies[i] {
					t.Fatal("wrong exact patch")
				}
				found++
			}
			if i == 2 && ev.Type == domain.EventVerificationCommandProposed {
				found++
			}
		}
		if found != 1 {
			t.Fatal("missing exact proposed operation", i)
		}
		if i < 2 {
			if _, e := os.Lstat(filepath.Join(ws, paths[i])); !os.IsNotExist(e) {
				t.Fatal("preapproval write", e)
			}
			f.approve(t, v, cli.ExitApproval)
		} else {
			f.approve(t, v, 0)
		}
	}
	v := f.get(t, created.ID)
	w := v.Workflow
	if w == nil || w.Finished || w.Phase != "waiting_human" || w.Verification == nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed {
		t.Fatal("independent acceptance gate unavailable", v)
	}
	for i, p := range paths {
		raw, e := os.ReadFile(filepath.Join(ws, p))
		if e != nil || string(raw) != bodies[i] {
			t.Fatal("candidate bytes", e)
		}
	}
	f.run(t, cli.ExitFailed, "task", "complete", id, "--revision", num(v.Revision), "--run", string(w.Verification.ReviewRunID))
	f.run(t, 0, "workflow", "approve", w.WorkflowID, "accept", "--seq", num(w.Sequence), "--reason", "independently reviewed two exact documents")
	v = f.get(t, created.ID)
	f.run(t, 0, "task", "complete", id, "--revision", num(v.Revision), "--run", string(w.Verification.ReviewRunID))
	accepted := f.get(t, created.ID)
	if accepted.State != task.Completed || accepted.Completion == nil {
		t.Fatal("not independently accepted")
	}
	original := accepted
	program, e := svc.Inspect(t.Context(), ws, state, cfg, w.Verification.ProgramRunID, true)
	if e != nil || !program.Projection.VerificationSucceeded {
		t.Fatal("Program cold proof", e)
	}
	c := exec.Command(filepath.Join(ws, "verify-reference"), "invalid")
	c.Dir = ws
	if e := c.Run(); e == nil || e.(*exec.ExitError).ExitCode() != 5 {
		t.Fatal("invalid verification input not rejected", e)
	}
	candidate, e := svc.ReviewWorkspaceSkillCandidate(t.Context(), ws, cfg, name)
	if e != nil || candidate.PackageFiles != 2 || candidate.PackageBytes != int64(len(bodies[0])+len(bodies[1])) {
		t.Fatal("generic actual two-file review", candidate, e)
	}
	q := app.WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: app.WorkspaceSkillCandidateInstallSelection{WorkspaceHash: candidate.WorkspaceHash, Name: name, PackageDigest: candidate.PackageDigest, PackageFiles: 2, PackageBytes: candidate.PackageBytes}, SourceTaskID: accepted.ID, SourceTaskRevision: accepted.Revision, SourceCriterionID: criterion}
	if proof, e := svc.ReviewWorkspaceSkillCandidateSource(t.Context(), scope, q); e == nil || !reflect.DeepEqual(proof, app.WorkspaceSkillCandidateSourceReview{}) {
		t.Fatal("old single-file source contract expanded")
	}
	if !reflect.DeepEqual(original, f.get(t, created.ID)) {
		t.Fatal("read altered Task")
	}
	mu.Lock()
	wCount, rCount := worker, review
	mu.Unlock()
	if wCount != 3 || rCount != 3 {
		t.Fatal("unexpected requests", wCount, rCount)
	}
	t.Logf("actual accepted two-file candidate %s rev %d, original independent three runs, six local surrogate requests, generic package files=%d old accepted-source proof refused", id, accepted.Revision, candidate.PackageFiles)
	// Keep the old proof refusal above; the new version has a separate contract.
	newQ := app.WorkspaceSkillReferenceSourceQuery{WorkspaceSkillCandidateSourceQuery: q}
	proof, e := svc.ReviewWorkspaceSkillReferenceSource(t.Context(), scope, newQ)
	if e != nil || !proof.ReviewOnly || proof.Version != 1 || proof.Source.TaskID != accepted.ID || proof.Source.TaskRevision != accepted.Revision || len(proof.Files) != 2 || proof.WorkerRunID != w.Verification.WorkerRunID || proof.ProgramRunID != w.Verification.ProgramRunID || proof.Source.ReviewRunID != string(w.Verification.ReviewRunID) {
		t.Fatal("new exact accepted reference source unavailable", e)
	}
	for i, file := range proof.Files {
		if file.Path != strings.TrimPrefix(paths[i], "candidate-skill/"+name+"/") || file.SHA256 != goalMemorySHA(bodies[i]) || file.Bytes != int64(len(bodies[i])) || file.WorkerPatchSequence == 0 || file.ReviewReadSequence == 0 || file.ReviewReadSequence >= proof.Source.ReviewSequence {
			t.Fatal("wrong source coordinates", file)
		}
	}
	home := physical()
	if e := os.Mkdir(filepath.Join(home, ".yifold"), 0700); e != nil {
		t.Fatal(e)
	}
	cfgRaw, e := os.ReadFile(cp)
	if e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(home, ".yifold", "config.yaml"), cfgRaw, 0600); e != nil {
		t.Fatal(e)
	}
	args := []string{"skills", "review-reference-candidate-source", name, "--workspace", ws, "--state-dir", state, "--expect-workspace-hash", q.WorkspaceHash, "--expect-package-digest", q.PackageDigest, "--package-files", "2", "--package-bytes", strconv.FormatInt(q.PackageBytes, 10), "--source-task-id", string(q.SourceTaskID), "--source-task-revision", num(q.SourceTaskRevision), "--source-criterion-id", criterion, "--json"}
	readCLI := func(want int, args []string) []byte {
		t.Helper()
		c := exec.Command(f.binary, args...)
		c.Dir = ws
		c.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		out, e := c.Output()
		exit := 0
		if e != nil {
			if x, ok := e.(*exec.ExitError); ok {
				exit = x.ExitCode()
			} else {
				t.Fatal(e)
			}
		}
		if exit != want || want != 0 && len(out) != 0 {
			t.Fatalf("CLI got %d want %d", exit, want)
		}
		for _, body := range bodies {
			if strings.Contains(string(out), body) {
				t.Fatal("raw file leaked")
			}
		}
		return out
	}
	var cold app.WorkspaceSkillReferenceSourceReview
	if json.Unmarshal(readCLI(0, args), &cold) != nil || !reflect.DeepEqual(cold, proof) {
		t.Fatal("actual credential-free CLI not exact")
	}
	for _, field := range [][2]string{{"--expect-package-digest", "sha256:" + strings.Repeat("a", 64)}, {"--source-task-revision", num(q.SourceTaskRevision + 1)}, {"--source-criterion-id", "wrong"}, {"--package-bytes", strconv.FormatInt(q.PackageBytes+1, 10)}} {
		bad := append([]string{}, args...)
		for i := range bad {
			if bad[i] == field[0] {
				bad[i+1] = field[1]
				break
			}
		}
		readCLI(cli.ExitFailed, bad)
	}
	old := append([]string{}, args...)
	old[1] = "review-candidate-source"
	readCLI(cli.ExitUsage, old)
	badCount := append([]string{}, args...)
	for i := range badCount {
		if badCount[i] == "--package-files" {
			badCount[i+1] = "1"
			break
		}
	}
	readCLI(cli.ExitUsage, badCount)
	// The existing fixed Program and source proof independently reject actual mutations.
	notVerified := func() {
		t.Helper()
		if p, e := svc.ReviewWorkspaceSkillReferenceSource(t.Context(), scope, newQ); e == nil || !reflect.DeepEqual(p, app.WorkspaceSkillReferenceSourceReview{}) {
			t.Fatal("mutated package verified")
		}
		c := exec.Command(filepath.Join(ws, "verify-reference"))
		c.Dir = ws
		if e := c.Run(); e == nil {
			t.Fatal("fixed Program accepted mutated package")
		}
	}
	write(paths[1], bodies[1]+"changed", 0600)
	notVerified()
	write(paths[1], bodies[1], 0600)
	if e := os.Chmod(filepath.Join(ws, paths[1]), 0700); e != nil {
		t.Fatal(e)
	}
	notVerified()
	if e := os.Chmod(filepath.Join(ws, paths[1]), 0600); e != nil {
		t.Fatal(e)
	}
	extra := filepath.Join(filepath.Dir(paths[1]), "extra.md")
	write(extra, "extra", 0600)
	notVerified()
	if e := os.Remove(filepath.Join(ws, extra)); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(filepath.Join(ws, paths[1])); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(filepath.Join(ws, "expected-guide"), filepath.Join(ws, paths[1])); e != nil {
		t.Fatal(e)
	}
	notVerified()
	if e := os.Remove(filepath.Join(ws, paths[1])); e != nil {
		t.Fatal(e)
	}
	write(paths[1], bodies[1], 0600)
	if p, e := svc.ReviewWorkspaceSkillReferenceSource(t.Context(), scope, newQ); e != nil || !reflect.DeepEqual(p, proof) {
		t.Fatal("restored exact source proof", e)
	}
	if !reflect.DeepEqual(original, f.get(t, created.ID)) {
		t.Fatal("source review changed Task state")
	}
	if _, e := os.Lstat(filepath.Join(ws, ".agent", "skills")); !os.IsNotExist(e) {
		t.Fatal("reference proof unexpectedly installed")
	}
	mu.Lock()
	wCount, rCount = worker, review
	mu.Unlock()
	if wCount != 3 || rCount != 3 {
		t.Fatal("review sent requests")
	}
	t.Log("new v1 exact credential-free CLI and current source proof; four CLI mismatch and four actual package mutation negatives; unchanged original accepted Task")
	if after != nil {
		after(t, f, scope, proof, home, bodies)
	}
}
