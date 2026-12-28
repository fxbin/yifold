//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func TestB96TaskBuilderCoordinatorPhysicalE2E(t *testing.T) {
	b96TaskBuilderCoordinatorPhysicalE2E(t, nil)
}

type b97CoordinatorSaveFixture struct {
	Workspace, State, Tmp string
	Scope                 app.TaskScope
	Service               app.Service
	Candidate             app.TaskBuilderCoordinatorCandidateV1
	Original              app.Task
	NewCommand            func(context.Context, ...string) *exec.Cmd
	Invoke                func(bool, ...string) []byte
	Counts                func() (int32, int32)
	CheckOriginal         func()
}

func b96TaskBuilderCoordinatorPhysicalE2E(t *testing.T, after func(b97CoordinatorSaveFixture)) {
	physical := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Chmod(p, 0700); e != nil {
			t.Fatal(e)
		}
		return p
	}
	workspace, state, home, tmp := physical(), physical(), physical(), physical()
	for k, v := range map[string]string{"HOME": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state")} {
		t.Setenv(k, v)
	}
	for _, k := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_PROVIDER", "AGENT_PROFILE", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", b87KeyEnv} {
		t.Setenv(k, "")
	}
	const progressSentinel = "PRIVATE-ONLY-PROGRESS-SENTINEL"
	const otherSentinel = "UNRELATED-TASK-SENTINEL"
	const fileSentinel = "PRIVATE-WORKSPACE-FILE-SENTINEL"
	for _, n := range []string{"AGENTS.md", "unrelated.txt"} {
		if e := os.WriteFile(filepath.Join(workspace, n), []byte(fileSentinel), 0600); e != nil {
			t.Fatal(e)
		}
	}
	var probes, coord atomic.Int32
	var mu sync.Mutex
	mode, expectedIntent, expectedSystem := "", "", ""
	maxOutput := 0
	reached, disconnected := make(chan struct{}), make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire struct {
			b87BuilderWire
			MaxTokens int `json:"max_tokens"`
		}
		if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&wire) != nil || wire.Model != b87Model || len(wire.Messages) == 0 {
			t.Error("wrong actual TLS request")
			w.WriteHeader(400)
			return
		}
		if len(wire.Tools) == 1 && wire.Tools[0].Function.Name == "contract_probe" {
			n := probes.Add(1)
			if n == 1 {
				b87Stream(w, &ports.ToolCall{ID: "probe-id", Name: "contract_probe", Arguments: json.RawMessage(`{"value":7}`)}, "")
				return
			}
			if n == 2 {
				b87Stream(w, nil, "ok")
				return
			}
			t.Error("unexpected probe replay")
			w.WriteHeader(400)
			return
		}
		coord.Add(1)
		mu.Lock()
		m, intent, sys, cap := mode, expectedIntent, expectedSystem, maxOutput
		mu.Unlock()
		if m == "" || wire.MaxTokens != cap || len(wire.Tools) != 0 || len(wire.Messages) != 2 || wire.Messages[0].Role != "system" || wire.Messages[0].Content != sys || wire.Messages[1].Role != "user" || wire.Messages[1].Content != intent {
			t.Errorf("actual coordinator wire differs: mode=%s cap=%d len=%d tools=%d", m, wire.MaxTokens, len(wire.Messages), len(wire.Tools))
			w.WriteHeader(400)
			return
		}
		for _, msg := range wire.Messages {
			for _, forbidden := range []string{progressSentinel, otherSentinel, fileSentinel, workspace, state, "task_"} {
				if strings.Contains(msg.Content, forbidden) {
					t.Error("unreviewed private data sent")
					w.WriteHeader(400)
					return
				}
			}
		}
		switch m {
		case "normal":
			b87Stream(w, nil, b87Proposal)
		case "kill":
			close(reached)
			select {
			case <-r.Context().Done():
			case <-time.After(12 * time.Second):
				t.Error("killed physical request did not disconnect")
			}
			close(disconnected)
		case "tool":
			b87Stream(w, &ports.ToolCall{ID: "forbidden", Name: "read_file", Arguments: json.RawMessage(`{"path":"unrelated.txt"}`)}, "")
		default:
			t.Error("unexpected mode")
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	cert := filepath.Join(tmp, "fixture-ca.pem")
	if e := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	cfgPath := filepath.Join(tmp, "config.yaml")
	yaml := fmt.Sprintf("version: 2\nprovider:\n  use: b87-local\n  presets:\n    b87-local:\n      id: custom\n      admission: required\n      base_url: %q\n      model: %s\n      api_key_env: %s\n      capability:\n        tool_calls: true\n        streaming_usage: true\n      request_timeout: 10s\nbudget:\n  max_turns: 4\n  max_input_tokens: 12000\n  max_output_tokens: 512\nverification:\n  commands:\n    - id: inventory-audit\n      argv: [./never-execute]\n      cwd: .\n", server.URL, b87Model, b87KeyEnv)
	if e := os.WriteFile(cfgPath, []byte(yaml), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cfgPath, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	factory, e := b87BuilderProvider(server.URL, cert)
	if e != nil {
		t.Fatal(e)
	}
	svc := app.Service{NewProvider: factory}
	ctx := t.Context()
	probe, e := svc.CheckProvider(ctx, app.CheckProviderOptions{Config: cfg, Workspace: workspace, StateDir: state, ProbeTools: true})
	if e != nil || probe.Result != app.ProviderProbePass || probe.ToolRoundtrip != app.ToolRoundtripOK || probes.Load() != 2 {
		t.Fatal("actual original admission probe", probe, e)
	}
	if _, e = svc.ConfirmProviderAdmission(ctx, app.ConfirmProviderAdmissionOptions{Workspace: workspace, StateDir: state, Config: cfg, ConfigFingerprint: probe.ConfigFingerprint, RequestProfileFingerprint: probe.RequestProfileFingerprint, EvidenceFingerprint: probe.EvidenceFingerprint, Reason: "isolated synthetic TLS only"}); e != nil {
		t.Fatal(e)
	}
	scope := app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}
	criteria := []contract.AcceptanceCriterion{{ID: "inventory-match", Statement: "Compare east and west independently", Required: true, Checks: []string{"inventory-audit"}}, {ID: "report", Statement: "Report remaining gaps without deciding acceptance", Required: false, Checks: []string{"inventory-audit"}}}
	original, e := svc.CreateTask(ctx, scope, app.TaskDefinition{Goal: "Reconcile two inventory sources", Criteria: criteria})
	if e != nil {
		t.Fatal("actual original task create", e)
	}
	if _, e = svc.CreateTask(ctx, scope, app.TaskDefinition{Goal: otherSentinel, Acceptance: []string{"Unrelated"}}); e != nil {
		t.Fatal(e)
	}
	binary, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	newCommand := func(c context.Context, args ...string) *exec.Cmd {
		a := append(append([]string(nil), args...), "--workspace", workspace, "--state-dir", state, "--config", cfgPath, "--json")
		cmd := exec.CommandContext(c, binary, append([]string{"-test.run=^TestB87DynamicBuilderCLIChild$", "--"}, a...)...)
		cmd.Env = []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "HOME=" + home, "YIFOLD_HOME=" + filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "TMPDIR=" + tmp, "YIFOLD_B87_CHILD=1", "YIFOLD_B87_ENDPOINT=" + server.URL, "YIFOLD_B87_CA=" + cert}
		return cmd
	}
	invoke := func(success bool, args ...string) []byte {
		t.Helper()
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cmd := newCommand(c, args...)
		var errout bytes.Buffer
		cmd.Stderr = &errout
		raw, e := cmd.Output()
		if (e == nil) != success {
			t.Fatalf("CLI %v success=%v actual=%v stdout=%s stderr=%s", args[:2], success, e, raw, errout.String())
		}
		return raw
	}
	preview := func(rev uint64) app.TaskBuilderCoordinatorReviewV1 {
		t.Helper()
		var v app.TaskBuilderCoordinatorReviewV1
		raw := invoke(true, "task", "builder-coordinator-preview", string(original.ID), "--expected-revision", fmt.Sprint(rev), "--preset", "b87-local")
		if json.Unmarshal(raw, &v) != nil {
			t.Fatal("preview invalid JSON", string(raw))
		}
		return v
	}
	write := func(name string, v app.TaskBuilderCoordinatorReviewV1) string {
		t.Helper()
		p := filepath.Join(tmp, name)
		raw, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(p, raw, 0600); e != nil {
			t.Fatal(e)
		}
		return p
	}
	args := func(p string, v app.TaskBuilderCoordinatorReviewV1) []string {
		return []string{"task", "builder-coordinator-generate", p, "--confirm-digest", v.ReviewDigest, "--allow-task-goal-criteria-send"}
	}
	stale := preview(original.Revision)
	if coord.Load() != 0 {
		t.Fatal("preview sent model")
	}
	original, e = svc.UpdateTaskProgress(ctx, scope, original.ID, original.Revision, app.TaskProgress{Summary: progressSentinel, Remaining: original.Definition.Acceptance})
	if e != nil {
		t.Fatal(e)
	}
	invoke(false, args(write("stale.json", stale), stale)...)
	if coord.Load() != 0 {
		t.Fatal("stale Task revision sent model")
	}
	before, e := svc.GetTask(ctx, scope, original.ID)
	if e != nil {
		t.Fatal(e)
	}
	var dbPath string
	if e = filepath.WalkDir(state, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Name() == "tasks.db" {
			if dbPath != "" {
				return fmt.Errorf("duplicate task db")
			}
			dbPath = path
		}
		return nil
	}); e != nil || dbPath == "" {
		t.Fatal(dbPath, e)
	}
	dbBytes, e := os.ReadFile(dbPath)
	if e != nil {
		t.Fatal(e)
	}
	claimFiles := func(pattern string) []string {
		t.Helper()
		p, e := filepath.Glob(filepath.Join(state, "model-sends-v1", pattern))
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	checkOriginal := func() {
		t.Helper()
		after, e := svc.GetTask(ctx, scope, original.ID)
		if e != nil || !reflect.DeepEqual(before, after) || len(after.Assignments) != 0 {
			t.Fatal("original Task mutated", e)
		}
		raw, e := os.ReadFile(dbPath)
		if e != nil || !bytes.Equal(raw, dbBytes) {
			t.Fatal("Task DB bytes changed", e)
		}
		runs, e := svc.ListRuns(ctx, workspace, state, cfg)
		if e != nil || len(runs) != 0 {
			t.Fatal("Coordinator made a Run", runs, e)
		}
	}
	review := preview(original.Revision)
	independently, e := canonicaljson.Marshal(struct {
		Goal     string                         `json:"goal"`
		Criteria []contract.AcceptanceCriterion `json:"criteria"`
	}{original.Definition.Goal, original.Definition.Criteria})
	if e != nil || review.Mode != "task_bound_readonly_coordinator_v1" || review.TaskID != original.ID || review.TaskRevision != original.Revision || review.AcceptanceDigest != original.Definition.AcceptanceDigest || review.Goal != original.Definition.Goal || !reflect.DeepEqual(review.Criteria, original.Definition.Criteria) || review.Intent != string(independently) || review.Budget.MaxRequests != 1 || review.Budget.MaxOutputTokens != 512 || review.Destination != server.URL || review.Model != b87Model || review.IntentDigest != fmt.Sprintf("sha256:%x", sha256.Sum256(independently)) {
		t.Fatal("wrong original reviewed material or cap", review, e)
	}
	if len(claimFiles("*.task-builder-claim.json")) != 0 {
		t.Fatal("preview consumed claim")
	}
	checkOriginal()
	p := write("positive.json", review)
	invoke(false, args(p, review)[:5]...)
	bad := review
	bad.ScopeDigest = "sha256:" + strings.Repeat("f", 64)
	bad.ReviewDigest = ""
	bad.ReviewDigest, e = canonicaljson.Fingerprint("yifold.task-builder-coordinator.review.v1", bad)
	if e != nil {
		t.Fatal(e)
	}
	invoke(false, args(write("foreign.json", bad), bad)...)
	expired := review
	at := time.Now().UTC().Add(-10 * time.Minute)
	expired.ReviewedAt = at.Format(time.RFC3339Nano)
	expired.ValidUntil = at.Add(5 * time.Minute).Format(time.RFC3339Nano)
	expired.ReviewDigest = ""
	expired.ReviewDigest, e = canonicaljson.Fingerprint("yifold.task-builder-coordinator.review.v1", expired)
	if e != nil {
		t.Fatal(e)
	}
	invoke(false, args(write("expired.json", expired), expired)...)
	if coord.Load() != 0 || len(claimFiles("*.task-builder-claim.json")) != 0 {
		t.Fatal("denied proof consumed/sent")
	}
	mu.Lock()
	mode, expectedIntent, expectedSystem, maxOutput = "normal", review.Intent, review.Instructions, review.Budget.MaxOutputTokens
	mu.Unlock()
	type outcome struct {
		raw []byte
		err error
	}
	results := make(chan outcome, 12)
	start := make(chan struct{})
	for i := 0; i < 12; i++ {
		go func() {
			<-start
			c, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			cmd := newCommand(c, args(p, review)...)
			raw, e := cmd.Output()
			results <- outcome{raw, e}
		}()
	}
	close(start)
	var candidate app.TaskBuilderCoordinatorCandidateV1
	wins := 0
	for i := 0; i < 12; i++ {
		o := <-results
		if o.err == nil {
			wins++
			if json.Unmarshal(o.raw, &candidate) != nil {
				t.Fatal("bad actual candidate")
			}
		}
	}
	if wins != 1 || coord.Load() != 1 || !reflect.DeepEqual(candidate.Source, review) || candidate.CandidateDigest == "" || candidate.Candidate.Review.IntentDigest != review.IntentDigest || !candidate.Candidate.Review.ReviewOnly || len(candidate.Candidate.Review.Draft.Nodes) != 4 || candidate.Usage.TotalTokens != 2 {
		t.Fatal("one review original candidate mismatch", wins, coord.Load(), candidate)
	}
	expectedDraft, e := svc.PreviewWorkflowBuilder(ctx, app.WorkflowScope{Workspace: workspace, StateDir: state, Config: cfg}, review.Intent, []byte(b87Proposal))
	if e != nil || !reflect.DeepEqual(expectedDraft, candidate.Candidate.Review) {
		t.Fatal("actual candidate unrelated graph", e)
	}
	invoke(false, args(p, review)...)
	claims, receipts := claimFiles("*.task-builder-claim.json"), claimFiles("*.task-builder-candidate.json")
	if coord.Load() != 1 || len(claims) != 1 || len(receipts) != 1 {
		t.Fatal("claim/replay wrong", coord.Load(), claims, receipts)
	}
	for _, path := range append(claims, receipts...) {
		raw, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		for _, secret := range []string{progressSentinel, otherSentinel, fileSentinel, review.Goal, review.Intent, b87Proposal} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatal("raw private material stored in digest receipt")
			}
		}
	}
	checkOriginal()
	// A second, explicitly freshly reviewed attempt is independently consumed.
	kill := preview(original.Revision)
	killFile := write("kill.json", kill)
	mu.Lock()
	mode, expectedIntent, expectedSystem, maxOutput = "kill", kill.Intent, kill.Instructions, kill.Budget.MaxOutputTokens
	mu.Unlock()
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := newCommand(callCtx, args(killFile, kill)...)
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	waited := false
	defer func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	select {
	case <-reached:
	case <-time.After(8 * time.Second):
		t.Fatal("physical original kill attempt not reached")
	}
	if len(claimFiles("*.task-builder-claim.json")) != 2 || len(claimFiles("*.task-builder-candidate.json")) != 1 {
		t.Fatal("claim was not durable before physical send")
	}
	if e = cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	if e = cmd.Wait(); e == nil {
		t.Fatal("killed attempt success")
	}
	waited = true
	select {
	case <-disconnected:
	case <-time.After(6 * time.Second):
		t.Fatal("original request not disconnected")
	}
	invoke(false, args(killFile, kill)...)
	if coord.Load() != 2 || len(claimFiles("*.task-builder-candidate.json")) != 1 {
		t.Fatal("unknown re-dispatch or fabricated receipt")
	}
	checkOriginal()
	invalid := preview(original.Revision)
	invalidFile := write("tool.json", invalid)
	mu.Lock()
	mode, expectedIntent, expectedSystem, maxOutput = "tool", invalid.Intent, invalid.Instructions, invalid.Budget.MaxOutputTokens
	mu.Unlock()
	invoke(false, args(invalidFile, invalid)...)
	invoke(false, args(invalidFile, invalid)...)
	if coord.Load() != 3 || len(claimFiles("*.task-builder-claim.json")) != 3 || len(claimFiles("*.task-builder-candidate.json")) != 1 || probes.Load() != 2 {
		t.Fatal("forbidden tool/unknown replay", coord.Load())
	}
	checkOriginal()
	// No independent draft-store publication, command execution, source mutation or assignment.
	if e = filepath.WalkDir(state, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Name() == "workflow-builder-drafts.db" || d.Name() == "workflow.db" {
			return fmt.Errorf("candidate created execution/draft store")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	entries, e := os.ReadDir(workspace)
	if e != nil || len(entries) != 2 {
		t.Fatal("workspace changed", entries, e)
	}
	for _, n := range []string{"AGENTS.md", "unrelated.txt"} {
		raw, e := os.ReadFile(filepath.Join(workspace, n))
		if e != nil || string(raw) != fileSentinel {
			t.Fatal("workspace bytes changed", e)
		}
	}
	if after != nil {
		after(b97CoordinatorSaveFixture{workspace, state, tmp, scope, svc, candidate, original, newCommand, invoke, func() (int32, int32) { return coord.Load(), probes.Load() }, checkOriginal})
	}
	t.Logf("B96 actual original Task rev=%d no mutation or Runs, two admission probes, one successful coordinator in 12 physical CLI contenders, one killed and one rejected tool call no replay; 3 durable claims/1 digest receipt; loopback substitute only", original.Revision)
}
