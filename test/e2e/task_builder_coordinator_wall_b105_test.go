//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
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
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/provider/openaicompat"
	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// 沿用实际 B87 TLS 代身的证书/目标限制，不沿用其专用 10 秒传输上限。
// HTTP 客户端直接服从本次真实配置；待测的更短应用截止期限不由测试替换。
func b105CoordinatorProvider(endpoint, ca string) (func(config.Config) (ports.Provider, error), error) {
	factory, err := b87BuilderProvider(endpoint, ca)
	if err != nil {
		return nil, err
	}
	return func(cfg config.Config) (ports.Provider, error) {
		p, err := factory(cfg)
		if err != nil {
			return nil, err
		}
		client, ok := p.(openaicompat.Client)
		timeout, te := cfg.RequestTimeout()
		if !ok || te != nil || timeout <= 0 {
			return nil, errors.New("invalid isolated coordinator timeout")
		}
		client.HTTPClient.Timeout = timeout
		return client, nil
	}, nil
}

func TestB105TaskBuilderCoordinatorReviewedWallActualCLI(t *testing.T) {
	// 新真实 CLI 子进程，复用公开 CLI 接口；此标记仅在合成测试二进制有效。
	if os.Getenv("YIFOLD_B105_CHILD") == "1" {
		f, e := b105CoordinatorProvider(os.Getenv("YIFOLD_B105_ENDPOINT"), os.Getenv("YIFOLD_B105_CA"))
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		for i, a := range os.Args {
			if a == "--" {
				os.Exit((cli.Command{Service: app.Service{NewProvider: f}, Stdout: os.Stdout, Stderr: os.Stderr}).Run(context.Background(), os.Args[i+1:]))
			}
		}
		os.Exit(1)
	}
	physical := func() string {
		t.Helper()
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
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state")} {
		t.Setenv(k, v)
	}
	for _, k := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_PROVIDER", "AGENT_PROFILE", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy", b87KeyEnv, "YIFOLD_B105_CHILD"} {
		t.Setenv(k, "")
	}
	const private = "B105-PRIVATE-CONTENT-NOT-AUTHORIZED"
	const eastPath = "data/east-reviewed.txt"
	const westPath = "data/west-reviewed.txt"
	if e := os.Mkdir(filepath.Join(workspace, "data"), 0700); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{eastPath, westPath, "AGENTS.md", "unrelated.txt"} {
		if e := os.WriteFile(filepath.Join(workspace, p), []byte(private), 0600); e != nil {
			t.Fatal(e)
		}
	}
	proposal := strings.NewReplacer("Examine east inventory independently.", "Examine "+eastPath+" independently.", "Examine west inventory independently.", "Examine "+westPath+" independently.").Replace(b87Proposal)
	var probes, coords atomic.Int32
	type wireExpectation struct {
		mode, intent, instructions string
		cap                        int
		reached, finished          chan time.Duration
	}
	var mu sync.Mutex
	var expected wireExpectation
	setExpected := func(mode string, v app.TaskBuilderCoordinatorReviewV1) wireExpectation {
		mu.Lock()
		defer mu.Unlock()
		expected = wireExpectation{mode, v.Intent, v.Instructions, v.Budget.MaxOutputTokens, make(chan time.Duration, 1), make(chan time.Duration, 1)}
		return expected
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire struct {
			b87BuilderWire
			MaxTokens int `json:"max_tokens"`
		}
		if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&wire) != nil || wire.Model != b87Model || len(wire.Messages) == 0 {
			t.Error("invalid actual isolated TLS request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(wire.Tools) == 1 && wire.Tools[0].Function.Name == "contract_probe" {
			switch probes.Add(1) {
			case 1:
				b87Stream(w, &ports.ToolCall{ID: "probe-id", Name: "contract_probe", Arguments: json.RawMessage(`{"value":7}`)}, "")
				return
			case 2:
				b87Stream(w, nil, "ok")
				return
			}
			t.Error("unexpected admission replay")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		n := coords.Add(1)
		mu.Lock()
		exp := expected
		mu.Unlock()
		if exp.mode == "" || wire.MaxTokens != exp.cap || len(wire.Tools) != 0 || len(wire.Messages) != 2 || wire.Messages[0].Role != "system" || wire.Messages[0].Content != exp.instructions || wire.Messages[1].Role != "user" || wire.Messages[1].Content != exp.intent {
			t.Error("actual coordinator exceeded exact reviewed data envelope")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for _, m := range wire.Messages {
			if strings.Contains(m.Content, private) || strings.Contains(m.Content, workspace) || strings.Contains(m.Content, state) || strings.Contains(m.Content, "task_") {
				t.Error("unreviewed material sent")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		start := time.Now()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		exp.reached <- time.Since(start)
		switch exp.mode {
		case "legacy":
			if n != 1 {
				t.Error("unexpected legacy replay")
			}
			select {
			case <-r.Context().Done():
				exp.finished <- time.Since(start)
			case <-time.After(27 * time.Second):
				t.Error("legacy did not cancel under old wall cap")
				exp.finished <- time.Since(start)
			}
		case "extended":
			if n != 2 {
				t.Error("unexpected extended request ordinal")
			}
			select {
			case <-r.Context().Done():
				t.Error("extended context cancelled before old 20 second bound was exceeded")
				exp.finished <- time.Since(start)
			case <-time.After(21 * time.Second):
				b87Stream(w, nil, proposal)
				exp.finished <- time.Since(start)
			}
		case "cancel":
			if n != 3 {
				t.Error("unexpected cancel attempt ordinal")
			}
			select {
			case <-r.Context().Done():
				exp.finished <- time.Since(start)
			case <-time.After(10 * time.Second):
				t.Error("explicit caller kill did not disconnect")
				exp.finished <- time.Since(start)
			}
		default:
			t.Error("unexpected coordinator mode")
		}
	}))
	defer server.Close()
	cert := filepath.Join(tmp, "fixture-ca.pem")
	if e := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	cfgPath := filepath.Join(tmp, "config.yaml")
	yaml := fmt.Sprintf("version: 2\nprovider:\n  use: b87-local\n  presets:\n    b87-local:\n      id: custom\n      admission: required\n      base_url: %q\n      model: %s\n      api_key_env: %s\n      capability:\n        tool_calls: true\n        streaming_usage: true\n      request_timeout: 45s\nbudget:\n  max_turns: 4\n  max_input_tokens: 12000\n  max_output_tokens: 512\n  max_wall_time: 45s\nverification:\n  commands:\n    - id: inventory-audit\n      argv: [./never-execute]\n      cwd: .\n", server.URL, b87Model, b87KeyEnv)
	if e := os.WriteFile(cfgPath, []byte(yaml), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cfgPath, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	wall, e := cfg.WallTime()
	timeout, te := cfg.RequestTimeout()
	if e != nil || te != nil || wall != 45*time.Second || timeout != 45*time.Second {
		t.Fatal("base fixture wall bounds", wall, timeout, e, te)
	}
	factory, e := b105CoordinatorProvider(server.URL, cert)
	if e != nil {
		t.Fatal(e)
	}
	svc := app.Service{NewProvider: factory}
	ctx := t.Context()
	probe, e := svc.CheckProvider(ctx, app.CheckProviderOptions{Config: cfg, Workspace: workspace, StateDir: state, ProbeTools: true})
	if e != nil || probe.Result != app.ProviderProbePass || probe.ToolRoundtrip != app.ToolRoundtripOK || probes.Load() != 2 {
		t.Fatal("actual isolated admission probe", probe, e)
	}
	if _, e = svc.ConfirmProviderAdmission(ctx, app.ConfirmProviderAdmissionOptions{Workspace: workspace, StateDir: state, Config: cfg, ConfigFingerprint: probe.ConfigFingerprint, RequestProfileFingerprint: probe.RequestProfileFingerprint, EvidenceFingerprint: probe.EvidenceFingerprint, Reason: "isolated synthetic TLS"}); e != nil {
		t.Fatal(e)
	}
	scope := app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}
	original, e := svc.CreateTask(ctx, scope, app.TaskDefinition{Goal: "Reconcile " + eastPath + " and " + westPath, Criteria: []contract.AcceptanceCriterion{{ID: "inventory-match", Statement: "Compare " + eastPath + " and " + westPath + " independently", Required: true, Checks: []string{"inventory-audit"}}}})
	if e != nil {
		t.Fatal(e)
	}
	before, e := svc.GetTask(ctx, scope, original.ID)
	if e != nil || before.ID != original.ID || before.Revision != original.Revision || before.WorkspaceHash != original.WorkspaceHash || before.Definition.Goal != original.Definition.Goal || before.Definition.AcceptanceDigest != original.Definition.AcceptanceDigest || len(before.Assignments) != 0 {
		t.Fatal("original cold baseline identity differs", e)
	}
	var dbPath string
	if e = filepath.WalkDir(state, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Name() == "tasks.db" {
			if dbPath != "" {
				return errors.New("duplicate task database")
			}
			dbPath = p
		}
		return nil
	}); e != nil || dbPath == "" {
		t.Fatal("original database absent", e)
	}
	dbBytes, e := os.ReadFile(dbPath)
	if e != nil {
		t.Fatal(e)
	}
	dbInfo, e := os.Lstat(dbPath)
	if e != nil {
		t.Fatal(e)
	}
	sourceInfos := map[string]os.FileInfo{}
	for _, p := range []string{eastPath, westPath, "AGENTS.md", "unrelated.txt"} {
		sourceInfos[p], e = os.Lstat(filepath.Join(workspace, p))
		if e != nil {
			t.Fatal(e)
		}
	}
	binary, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	newCommand := func(c context.Context, a ...string) *exec.Cmd {
		a = append(append([]string{}, a...), "--workspace", workspace, "--state-dir", state, "--config", cfgPath, "--json")
		cmd := exec.CommandContext(c, binary, append([]string{"-test.run=^TestB105TaskBuilderCoordinatorReviewedWallActualCLI$", "--"}, a...)...)
		cmd.Env = []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "HOME=" + home, "YIFOLD_HOME=" + filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "TMPDIR=" + tmp, "YIFOLD_B105_CHILD=1", "YIFOLD_B105_ENDPOINT=" + server.URL, "YIFOLD_B105_CA=" + cert}
		return cmd
	}
	invoke := func(a ...string) (int, []byte, string) {
		t.Helper()
		c, stop := context.WithTimeout(ctx, 42*time.Second)
		defer stop()
		cmd := newCommand(c, a...)
		var errBuf bytes.Buffer
		cmd.Stderr = &errBuf
		out, e := cmd.Output()
		if c.Err() != nil {
			t.Fatal("test wrapper expired", c.Err())
		}
		code := 0
		if e != nil {
			var failure *exec.ExitError
			if !errors.As(e, &failure) {
				t.Fatal(e)
			}
			code = failure.ExitCode()
		}
		t.Logf("actual CLI %v exit=%d", a[:2], code)
		return code, out, errBuf.String()
	}
	require := func(want int, a ...string) []byte {
		t.Helper()
		code, raw, diag := invoke(a...)
		if code != want || want != 0 && len(raw) != 0 {
			t.Fatalf("expected CLI %d, actual %d: %s", want, code, diag)
		}
		return raw
	}
	decode := func(raw []byte, dst any) {
		t.Helper()
		if e := json.Unmarshal(raw, dst); e != nil {
			t.Fatal(e)
		}
	}
	previewArgs := []string{"task", "builder-coordinator-preview", string(original.ID), "--expected-revision", strconv.FormatUint(original.Revision, 10), "--preset", "b87-local"}
	preview := func(extra ...string) (app.TaskBuilderCoordinatorReviewV1, map[string]json.RawMessage) {
		t.Helper()
		var v app.TaskBuilderCoordinatorReviewV1
		var fields map[string]json.RawMessage
		raw := require(0, append(append([]string(nil), previewArgs...), extra...)...)
		decode(raw, &v)
		decode(raw, &fields)
		return v, fields
	}
	write := func(n string, v app.TaskBuilderCoordinatorReviewV1) string {
		t.Helper()
		p := filepath.Join(tmp, n)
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
	recordPath := func(v app.TaskBuilderCoordinatorReviewV1, suffix string) string {
		return filepath.Join(state, "model-sends-v1", fmt.Sprintf("%x.%s.json", sha256.Sum256([]byte(v.AttemptID)), suffix))
	}
	record := func(v app.TaskBuilderCoordinatorReviewV1, suffix string) []byte {
		t.Helper()
		raw, e := os.ReadFile(recordPath(v, suffix))
		if e != nil {
			t.Fatal("original receipt absent", suffix, e)
		}
		var fields map[string]json.RawMessage
		decode(raw, &fields)
		if suffix == "task-builder-candidate" {
			decode(fields["claim"], &fields)
		}
		var attempt, digest string
		decode(fields["attempt_id"], &attempt)
		decode(fields["review_digest"], &digest)
		if attempt != string(v.AttemptID) || digest != v.ReviewDigest || bytes.Contains(raw, []byte(v.Intent)) || bytes.Contains(raw, []byte(private)) {
			t.Fatal("original digest-only receipt mismatch", suffix)
		}
		return raw
	}
	absent := func(v app.TaskBuilderCoordinatorReviewV1, suffix string) {
		t.Helper()
		if _, e := os.Lstat(recordPath(v, suffix)); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("unexpected receipt", suffix, e)
		}
	}
	checkOriginal := func() {
		t.Helper()
		v, e := svc.GetTask(ctx, scope, original.ID)
		if e != nil || !reflect.DeepEqual(v, before) || len(v.Assignments) != 0 {
			t.Fatal("original Task mutated", e)
		}
		info, e := os.Lstat(dbPath)
		raw, re := os.ReadFile(dbPath)
		if e != nil || re != nil || !os.SameFile(info, dbInfo) || !bytes.Equal(raw, dbBytes) {
			t.Fatal("original Task DB changed", e, re)
		}
		runs, e := svc.ListRuns(ctx, workspace, state, cfg)
		if e != nil || len(runs) != 0 {
			t.Fatal("coordinator created Run", runs, e)
		}
		for p, old := range sourceInfos {
			info, e := os.Lstat(filepath.Join(workspace, p))
			raw, re := os.ReadFile(filepath.Join(workspace, p))
			if e != nil || re != nil || !os.SameFile(info, old) || info.Mode() != old.Mode() || !info.ModTime().Equal(old.ModTime()) || string(raw) != private {
				t.Fatal("original input changed", p, e, re)
			}
		}
		if e = filepath.WalkDir(state, func(_ string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.Name() == "workflow-builder-drafts.db" || d.Name() == "workflow.db" {
				return errors.New("coordinator published draft/workflow")
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
	legacy, legacyFields := preview()
	extended, extendedFields := preview("--max-wall-seconds", "30", "--preserve-reviewed-paths")
	if legacy.Budget.MaxWallSeconds != 20 || extended.Budget.MaxWallSeconds != 30 || legacyFields["requested_max_wall_seconds"] != nil || legacyFields["preserve_reviewed_paths"] != nil || string(extendedFields["requested_max_wall_seconds"]) != "30" || string(extendedFields["preserve_reviewed_paths"]) != "true" || extended.Instructions != legacy.Instructions+"\n仅对用户本次目标或验收标准中已明确给出的工作区相对文件路径，可原样保留为 analyse 节点目标中的文本引用。不得生成、猜测、补全、扩展、改写任何路径，不得引入绝对路径、命令或权限；仍不读取文件、不请求工具、不执行。" || extended.Intent != legacy.Intent || extended.IntentDigest != legacy.IntentDigest || extended.TaskID != original.ID || extended.TaskRevision != original.Revision || extended.AttemptID == legacy.AttemptID || extended.ReviewDigest == legacy.ReviewDigest || extended.Budget.MaxRequests != 1 || extended.Budget.MaxOutputTokens != legacy.Budget.MaxOutputTokens || !strings.Contains(extended.Intent, eastPath) || !strings.Contains(extended.Intent, westPath) {
		t.Fatal("exact original wall/path opt-in review not bound")
	}
	for _, extra := range [][]string{{"--max-wall-seconds", "0"}, {"--max-wall-seconds", "30", "--max-wall-seconds", "30"}, {"--preserve-reviewed-paths", "--preserve-reviewed-paths"}} {
		require(cli.ExitUsage, append(append([]string{}, previewArgs...), extra...)...)
	}
	// 46 超过已配置请求及运行墙时，无论全局新上限如何均不得批准。
	if code, raw, _ := invoke(append(append([]string{}, previewArgs...), "--max-wall-seconds", "46")...); code == 0 || len(raw) != 0 {
		t.Fatal("review exceeded configured wall cap")
	}
	legacyFile, extendedFile := write("legacy.json", legacy), write("extended.json", extended)
	require(cli.ExitUsage, args(extendedFile, extended)[:5]...)
	require(cli.ExitUsage, append(args(extendedFile, extended), "--max-wall-seconds", "30")...)
	tampered := extended
	tampered.Budget.MaxWallSeconds = 31
	tampered.ReviewDigest = ""
	tampered.ReviewDigest, e = canonicaljson.Fingerprint("yifold.task-builder-coordinator.review.v1", tampered)
	if e != nil {
		t.Fatal(e)
	}
	if code, raw, _ := invoke(args(write("tampered.json", tampered), tampered)...); code == 0 || len(raw) != 0 {
		t.Fatal("resigned inconsistent wall review accepted")
	}
	if coords.Load() != 0 || probes.Load() != 2 {
		t.Fatal("preview/denial sent new request")
	}
	absent(legacy, "task-builder-claim")
	absent(extended, "task-builder-claim")
	checkOriginal()
	waitDuration := func(ch <-chan time.Duration) time.Duration {
		t.Helper()
		select {
		case got := <-ch:
			return got
		case <-time.After(8 * time.Second):
			t.Fatal("physical request/disconnect evidence absent")
			return 0
		}
	}
	legacyWire := setExpected("legacy", legacy)
	code, raw, diag := invoke(args(legacyFile, legacy)...)
	if code == 0 || len(raw) != 0 || !strings.Contains(diag, "original coordinator deadline reached; attempt consumed or unconfirmed; do not retry this review") {
		t.Fatal("legacy did not stop as original unknown", code, diag)
	}
	waitDuration(legacyWire.reached)
	legacyElapsed := waitDuration(legacyWire.finished)
	if legacyElapsed < 18*time.Second || legacyElapsed > 23*time.Second {
		t.Fatal("actual legacy disconnect outside original bound", legacyElapsed)
	}
	legacyClaim := record(legacy, "task-builder-claim")
	absent(legacy, "task-builder-candidate")
	if code, raw, _ = invoke(args(legacyFile, legacy)...); code == 0 || len(raw) != 0 || coords.Load() != 1 {
		t.Fatal("old timed-out attempt replayed")
	}
	if !bytes.Equal(record(legacy, "task-builder-claim"), legacyClaim) {
		t.Fatal("legacy original claim changed")
	}
	checkOriginal()
	extendedWire := setExpected("extended", extended)
	var candidate app.TaskBuilderCoordinatorCandidateV1
	decode(require(0, args(extendedFile, extended)...), &candidate)
	waitDuration(extendedWire.reached)
	expandedElapsed := waitDuration(extendedWire.finished)
	if expandedElapsed <= 20*time.Second || expandedElapsed >= 30*time.Second || coords.Load() != 2 || !reflect.DeepEqual(candidate.Source, extended) || candidate.CandidateDigest == "" || candidate.Usage.TotalTokens != 2 || candidate.Usage.PromptTokens != 1 || candidate.Usage.CompletionTokens != 1 || !candidate.Candidate.Review.ReviewOnly || len(candidate.Candidate.Review.Draft.Nodes) != 4 || !strings.Contains(candidate.Candidate.Review.Draft.Nodes[0].Goal, eastPath) || !strings.Contains(candidate.Candidate.Review.Draft.Nodes[1].Goal, westPath) {
		t.Fatal("extended actual complete candidate mismatch", expandedElapsed)
	}
	wantGraph, e := svc.PreviewWorkflowBuilder(ctx, app.WorkflowScope{Workspace: workspace, StateDir: state, Config: cfg}, extended.Intent, []byte(proposal))
	if e != nil || !reflect.DeepEqual(wantGraph, candidate.Candidate.Review) {
		t.Fatal("actual completed candidate graph differs", e)
	}
	extendedClaim := record(extended, "task-builder-claim")
	receipt := record(extended, "task-builder-candidate")
	if code, raw, _ = invoke(args(extendedFile, extended)...); code == 0 || len(raw) != 0 || coords.Load() != 2 {
		t.Fatal("successful attempt replayed")
	}
	if !bytes.Equal(record(extended, "task-builder-claim"), extendedClaim) || !bytes.Equal(record(extended, "task-builder-candidate"), receipt) {
		t.Fatal("original receipt changed")
	}
	checkOriginal()
	cancelReview, _ := preview("--max-wall-seconds", "30", "--preserve-reviewed-paths")
	cancelFile := write("cancel.json", cancelReview)
	cancelWire := setExpected("cancel", cancelReview)
	callCtx, stop := context.WithTimeout(ctx, 35*time.Second)
	defer stop()
	cmd := newCommand(callCtx, args(cancelFile, cancelReview)...)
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
	waitDuration(cancelWire.reached)
	cancelClaim := record(cancelReview, "task-builder-claim")
	if e = cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	if e = cmd.Wait(); e == nil {
		t.Fatal("cancelled child completed")
	}
	waited = true
	waitDuration(cancelWire.finished)
	absent(cancelReview, "task-builder-candidate")
	if code, raw, _ = invoke(args(cancelFile, cancelReview)...); code == 0 || len(raw) != 0 || coords.Load() != 3 || !bytes.Equal(record(cancelReview, "task-builder-claim"), cancelClaim) {
		t.Fatal("cancel unknown replay/claim mismatch")
	}
	checkOriginal()
	if probes.Load() != 2 {
		t.Fatal("additional physical probe")
	}
	t.Logf("B105 actual original legacy 20s disconnect=%v, explicit 30s completed valid SSE=%v; 3 distinct durable attempts, 1 completed original candidate, 0 Run/source mutation/auto replay; 2 admission+3 coordinator TLS substitute calls; no real model", legacyElapsed, expandedElapsed)
}
