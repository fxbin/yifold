//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestB98AcceptedReferenceAdoptionActualE2E(t *testing.T) {
	proveB97AcceptedReferenceCandidateActual(t, proveB98ReferenceAdoption)
}
func proveB98ReferenceAdoption(t *testing.T, f taskCLI, scope app.TaskScope, proof app.WorkspaceSkillReferenceSourceReview, home string, bodies []string) {
	t.Helper()
	ctx := t.Context()
	svc := app.Service{}
	oldTask, e := svc.GetTask(ctx, scope, proof.Source.TaskID)
	if e != nil {
		t.Fatal(e)
	}
	ids := []domain.RunID{proof.WorkerRunID, proof.ProgramRunID, domain.RunID(proof.Source.ReviewRunID)}
	var old [3]app.InspectResult
	for i, id := range ids {
		old[i], e = svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, id, true)
		if e != nil {
			t.Fatal(e)
		}
	}
	p := filepath.Join(home, "original-reference-proof.json")
	raw, e := json.Marshal(proof)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(p, raw, 0600); e != nil {
		t.Fatal(e)
	}
	run := func(want int, args ...string) []byte {
		t.Helper()
		c := exec.Command(f.binary, args...)
		c.Dir = f.workspace
		c.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "PATH=/usr/bin:/bin", "LC_ALL=C", "YIFOLD_E2E_SIGNAL_KEY=e2e-task-fixture"}
		out, e := c.Output()
		exit := 0
		if e != nil {
			if x, ok := e.(*exec.ExitError); ok {
				exit = x.ExitCode()
			} else {
				t.Fatal(e)
			}
		}
		if exit != want || want != 0 && args[0] == "skills" && len(out) != 0 {
			t.Fatalf("actual CLI %v got=%d want=%d", args[:2], exit, want)
		}
		return out
	}
	args := []string{"skills", "install-accepted-candidate", p, "--confirm-package-digest", proof.PackageDigest, "--workspace", f.workspace, "--state-dir", f.state, "--config", f.config, "--json"}
	target := filepath.Join(f.workspace, ".agent", "skills", proof.Name)
	absent := func() {
		t.Helper()
		if _, e := os.Lstat(target); !os.IsNotExist(e) {
			t.Fatal("unapproved installation published", e)
		}
	}
	run(cli.ExitFailed, args...)
	absent()
	t.Log("actual original accepted two-file source and new proof: old accepted-candidate install rejected, target absent")
	args[1] = "install-accepted-reference-candidate"
	wrong := append([]string{}, args...)
	wrong[4] = "sha256:" + strings.Repeat("a", 64)
	run(cli.ExitFailed, wrong...)
	absent()
	bad := filepath.Join(home, "bad-proof.json")
	writeBad := func(b []byte) {
		t.Helper()
		if e := os.WriteFile(bad, b, 0600); e != nil {
			t.Fatal(e)
		}
		x := append([]string{}, args...)
		x[2] = bad
		run(cli.ExitFailed, x...)
		absent()
	}
	forged := proof
	forged.Files = append([]app.WorkspaceSkillReferenceFileWitness(nil), proof.Files...)
	forged.Files[1].ReviewReadSequence++
	b, _ := json.Marshal(forged)
	writeBad(b)
	forged = proof
	forged.Version = 2
	b, _ = json.Marshal(forged)
	writeBad(b)
	writeBad(append(append([]byte{}, bytes.TrimSuffix(raw, []byte("}"))...), []byte(`,"version":1}`)...))
	writeBad(append(append([]byte{}, bytes.TrimSuffix(raw, []byte("}"))...), []byte(",\"unknown\":true}")...))
	alias := filepath.Join(home, "alias.json")
	if e = os.Symlink(p, alias); e != nil {
		t.Fatal(e)
	}
	x := append([]string{}, args...)
	x[2] = alias
	run(cli.ExitFailed, x...)
	absent()
	ref := filepath.Join(f.workspace, "candidate-skill", proof.Name, proof.Files[1].Path)
	if e = os.WriteFile(ref, []byte(bodies[1]+"drift"), 0600); e != nil {
		t.Fatal(e)
	}
	run(cli.ExitFailed, args...)
	absent()
	if e = os.WriteFile(ref, []byte(bodies[1]), 0600); e != nil {
		t.Fatal(e)
	}
	reread, e := app.ReadAcceptedReferenceCandidateReviewFile(p)
	if e != nil || !reflect.DeepEqual(reread, proof) {
		t.Fatal("preinstall exact original review file", e)
	}
	q := app.WorkspaceSkillReferenceSourceQuery{WorkspaceSkillCandidateSourceQuery: app.WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: proof.WorkspaceSkillCandidateInstallSelection, SourceTaskID: proof.Source.TaskID, SourceTaskRevision: proof.Source.TaskRevision, SourceCriterionID: proof.Source.CriterionID}}
	current, e := svc.ReviewWorkspaceSkillReferenceSource(ctx, scope, q)
	if e != nil || !reflect.DeepEqual(current, proof) {
		t.Fatal("preinstall exact current proof after negatives", e)
	}
	t.Log("negative inputs left original exact proof and candidate readable")
	var result struct {
		app.WorkspaceSkillCandidateInstallSelection
		Disabled       bool                      `json:"disabled"`
		OriginalSource app.AcceptedTaskCriterion `json:"original_source"`
	}
	if json.Unmarshal(run(0, args...), &result) != nil || !result.Disabled || result.WorkspaceSkillCandidateInstallSelection != proof.WorkspaceSkillCandidateInstallSelection || !reflect.DeepEqual(result.OriginalSource, proof.Source) {
		t.Fatal("disabled exact installation receipt missing")
	}
	marker := filepath.Join(target, ".yifold-disabled")
	fi, e := os.Lstat(marker)
	if e != nil || !fi.Mode().IsRegular() || fi.Size() != 0 {
		t.Fatal("disabled marker missing", e)
	}
	for i, file := range proof.Files {
		b, e := os.ReadFile(filepath.Join(target, file.Path))
		if e != nil || string(b) != bodies[i] || goalMemoryRefSHA(b) != file.SHA256 {
			t.Fatal("installed original bytes differ", file.Path, e)
		}
	}
	run(cli.ExitFailed, args...)
	if now, e := os.Lstat(marker); e != nil || !os.SameFile(fi, now) {
		t.Fatal("repeat replaced disabled package")
	}
	status := func(disabled bool) {
		t.Helper()
		var v struct {
			Disabled      bool   `json:"disabled"`
			PackageDigest string `json:"package_digest"`
		}
		if json.Unmarshal(run(0, "skills", "status-reviewed", proof.Name, "--workspace", f.workspace, "--json"), &v) != nil || v.Disabled != disabled || v.PackageDigest != proof.PackageDigest {
			t.Fatal("cold exact status missing")
		}
	}
	status(true)
	run(cli.ExitFailed, "skills", "enable-reviewed", proof.Name, "--workspace", f.workspace, "--expect-package-digest", "sha256:"+strings.Repeat("f", 64), "--json")
	status(true)
	run(0, "skills", "enable-reviewed", proof.Name, "--workspace", f.workspace, "--expect-package-digest", proof.PackageDigest, "--json")
	status(false)
	if _, e = os.Lstat(marker); !os.IsNotExist(e) {
		t.Fatal("enable didn't remove original marker", e)
	}

	proveB98ReferenceSample(t, f.workspace, "", proof, bodies, run)
	fresh, e := svc.GetTask(ctx, scope, proof.Source.TaskID)
	if e != nil || !reflect.DeepEqual(oldTask, fresh) {
		t.Fatal("accepted author Task changed", e)
	}
	for i, id := range ids {
		after, e := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, id, true)
		if e != nil || !reflect.DeepEqual(old[i].Events, after.Events) {
			t.Fatal("author journal changed", e)
		}
	}
	for i, file := range proof.Files {
		b, e := os.ReadFile(filepath.Join(f.workspace, "candidate-skill", proof.Name, file.Path))
		if e != nil || string(b) != bodies[i] {
			t.Fatal("source candidate changed", e)
		}
	}
	t.Log("explicit disabled two-file exact installation, cold record and explicit enable; new standalone selected skill descriptor+actual exact resource read and independently approved physical sample; original Task and three journals unchanged")
}

func proveB98ReferenceSample(t *testing.T, workspace, newState string, proof app.WorkspaceSkillReferenceSourceReview, bodies []string, run func(int, ...string) []byte) {
	t.Helper()
	ctx := t.Context()
	svc := app.Service{}
	// New standalone explicit selection, not the old formal B59 pinned single-file path.
	var mu sync.Mutex
	calls := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		fail := func(x string) { t.Error(x); w.WriteHeader(400) }
		var in struct {
			Model    string
			Messages []ports.Message
			Tools    []struct {
				Function struct{ Name, Description string }
			}
		}
		if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(r.Body).Decode(&in) != nil || in.Model != "signal-model" || len(in.Messages) == 0 {
			fail("unexpected isolated sample request")
			return
		}
		calls++
		n := calls
		if n == 1 {
			found := false
			for _, x := range in.Tools {
				if x.Function.Name == "skill" && strings.Contains(x.Function.Description, proof.Name) {
					found = true
				}
			}
			if !found || !strings.Contains(in.Messages[len(in.Messages)-1].Content, "$"+proof.Name) {
				fail("missing explicit selected skill")
				return
			}
			learnSSE(w, "reference-practice", n, "skill", encode(map[string]string{"name": proof.Name}), "")
			return
		}
		last := in.Messages[len(in.Messages)-1]
		var v contract.ToolResult
		if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &v) != nil || !v.OK || v.Truncated {
			fail("previous tool result unavailable")
			return
		}
		switch n {
		case 2:
			// Body snapshot appears independently in the frozen skill context. Resource content is not read until next tool.
			found := 0
			for _, m := range in.Messages {
				if m.Role == "user" && strings.HasPrefix(m.Content, "以下技能说明来自此前已成功写入 Journal 的外部内容快照。") {
					_, data, ok := strings.Cut(m.Content, "\n")
					var rows []contract.SkillContent
					if !ok || json.Unmarshal([]byte(data), &rows) != nil {
						fail("bad frozen skill")
						return
					}
					for _, row := range rows {
						if row.Name == proof.Name && row.SHA256 == proof.Files[0].SHA256 && strings.Contains(row.Instructions, "references/guide.md") {
							for _, ref := range row.Resources {
								if ref.Path == proof.Files[1].Path && ref.SHA256 == proof.Files[1].SHA256 && ref.Bytes == proof.Files[1].Bytes {
									found++
								}
							}
						}
					}
				}
			}
			if found != 1 {
				fail("current exact one reference descriptor missing")
				return
			}
			learnSSE(w, "reference-practice", n, "skill", encode(map[string]string{"name": proof.Name, "file": proof.Files[1].Path}), "")
		case 3:
			var resource struct{ Name, File, Content, SHA256 string }
			if v.SHA256 != proof.Files[1].SHA256 || v.Bytes != proof.Files[1].Bytes || json.Unmarshal(v.Data, &resource) != nil || resource.Name != proof.Name || resource.File != proof.Files[1].Path || resource.Content != bodies[1] || resource.SHA256 != proof.Files[1].SHA256 {
				fail("actual reference body/digest does not match accepted file")
				return
			}
			learnSSE(w, "reference-practice", n, "exec_command", encode(map[string]any{"argv": []string{"./reference-practice", "sample-C"}, "cwd": "."}), "")
		case 4:
			var out learnExecResult
			if json.Unmarshal(v.Data, &out) != nil || out.ExitCode != 0 || out.Stdout != "REFERENCE_SAMPLE=C\n" || !reflect.DeepEqual(out.Argv, []string{"./reference-practice", "sample-C"}) {
				fail("new approved local exercise not exact")
				return
			}
			learnSSE(w, "reference-practice", n, "", nil, "New sample independently completed.")
		default:
			fail("extra sample model request")
		}
	}))
	defer model.Close()
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	cfgPath := filepath.Join(physical(), "practice.yaml")
	if newState == "" {
		newState = physical()
	}
	if e := os.WriteFile(cfgPath, []byte(baseSignalConfig(model.URL)+"\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(workspace, "reference-practice"), []byte("#!/bin/sh\nset -eu\n[ \"$#\" -eq 1 ] && [ \"$1\" = sample-C ] || exit 5\nprintf 'REFERENCE_SAMPLE=C\\n'\n"), 0700); e != nil {
		t.Fatal(e)
	}
	action := func(want int, a ...string) []byte {
		return run(want, append(a, "--workspace", workspace, "--state-dir", newState, "--config", cfgPath, "--json")...)
	}
	action(cli.ExitApproval, "run", "$"+proof.Name+" Read the exact reference and run the separate sample-C exercise.")
	cfg, e := config.Load(cfgPath, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	runs, e := svc.ListRuns(ctx, workspace, newState, cfg)
	if e != nil || len(runs) != 1 {
		t.Fatal("new Run missing")
	}
	id := runs[0].ID
	view, e := svc.Inspect(ctx, workspace, newState, cfg, id, true)
	if e != nil || view.Projection.PendingApproval == nil {
		t.Fatal("new genuine exec Ask absent", e)
	}
	pending := view.Projection.PendingApproval
	resourceReads, starts := 0, 0
	for _, ev := range view.Events {
		if ev.Type == domain.EventOperationSucceeded {
			var x struct {
				ToolName string `json:"tool_name"`
				Result   contract.ToolResult
			}
			if json.Unmarshal(ev.Payload, &x) != nil {
				t.Fatal("bad durable step")
			}
			if x.ToolName == "skill" && x.Result.SHA256 == proof.Files[1].SHA256 {
				resourceReads++
			}
		}
		if ev.Type == domain.EventOperationStarted && ev.OperationID != nil && *ev.OperationID == pending.OperationID {
			starts++
		}
	}
	if resourceReads != 1 || starts != 0 {
		t.Fatal("reference or preapproval boundary not exact")
	}
	action(cli.ExitFailed, "resume", string(id), "--approve", "sha256:"+strings.Repeat("a", 64))
	unchanged, e := svc.Inspect(ctx, workspace, newState, cfg, id, true)
	mu.Lock()
	beforeGrantCalls := calls
	mu.Unlock()
	if e != nil || !reflect.DeepEqual(unchanged.Events, view.Events) || beforeGrantCalls != 3 {
		t.Fatal("wrong approval changed original evidence or dispatch", e)
	}
	action(0, "resume", string(id), "--approve", pending.Fingerprint)
	final, e := svc.Inspect(ctx, workspace, newState, cfg, id, true)
	if e != nil || final.Projection.State != domain.RunCompleted {
		t.Fatal("new sample failed", e)
	}
	mu.Lock()
	count := calls
	mu.Unlock()
	if count != 4 {
		t.Fatal("sample physical calls", count)
	}
}
