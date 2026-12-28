//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const b95FaultEnv = "YIFOLD_B95_ROOT_SETTLE_PROOF"

type b95FaultProof struct {
	Workspace, State, ReviewPath, ConfigPath, Digest string
	West                                             domain.RunID
	StopAtResponse                                   bool
}

func TestB95ParallelRootFinalChild(t *testing.T) {
	path := os.Getenv(b95FaultEnv)
	if path == "" {
		t.Skip("isolated final root fault only")
	}
	if !filepath.IsAbs(path) || filepath.Base(path) != "b95-root-fault.json" {
		t.Fatal("invalid fixture proof")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var q b95FaultProof
	if json.Unmarshal(raw, &q) != nil || !strings.HasPrefix(os.Getenv("YIFOLD_B87_ENDPOINT"), "https://127.0.0.1:") {
		t.Fatal("invalid test-only TLS fixture")
	}
	cfg, e := config.Load(q.ConfigPath, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	factory, e := b87BuilderProvider(os.Getenv("YIFOLD_B87_ENDPOINT"), os.Getenv("YIFOLD_B87_CA"))
	if e != nil {
		t.Fatal(e)
	}
	rev, e := app.ReadBuilderAgentParallelRootsReviewFileV1(q.ReviewPath, q.Digest)
	if e != nil || rev.Claim.Claims[1].RunID != q.West || rev.Workspace != q.Workspace {
		t.Fatal("wrong original review", e)
	}
	sink := func(ev domain.Event) {
		if ev.RunID != q.West {
			return
		}
		if q.StopAtResponse {
			if ev.Type != domain.EventModelResponseFinished {
				return
			}
			var r struct {
				Text      string            `json:"text"`
				ToolCalls []json.RawMessage `json:"tool_calls"`
				Stop      string            `json:"stop_reason"`
				Usage     *ports.Usage      `json:"usage"`
				Estimated bool              `json:"usage_estimated"`
			}
			if json.Unmarshal(ev.Payload, &r) != nil || r.Text != b87BAnswer || len(r.ToolCalls) != 0 || r.Stop != "stop" || r.Usage == nil || r.Estimated {
				return
			}
		} else {
			if ev.Type != domain.EventTurnClosed {
				return
			}
			var p domain.TurnClosedPayload
			if json.Unmarshal(ev.Payload, &p) != nil || p.Outcome != "final" {
				return
			}
		}
		if e := os.WriteFile(path+".ready", []byte(fmt.Sprintf("%d %s", ev.Seq, ev.EventHash)), 0600); e != nil {
			os.Exit(97)
		}
		for {
			time.Sleep(time.Second)
		} // only parent kills/reaps this owned child
	}
	_, e = (app.Service{NewProvider: factory}).StartBuilderAgentParallelRootsV1(t.Context(), app.WorkflowScope{Workspace: q.Workspace, StateDir: q.State, Config: cfg}, rev, q.Digest, sink)
	t.Fatal("did not reach original finalized West fault", e)
}

func TestB95ParallelRootSettlementActualE2E(t *testing.T) {
	for _, mode := range []string{"final", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			b90DynamicParallelBuilderTeamWithRootFault(t, func(f b95RootFaultFixture) { b95ActualRootFault(t, f, mode) })
		})
	}
}

// B96 extends only the actual test fixture's interruption point; old B95
// modes remain byte-identical checks. The physical TLS endpoints are the
// existing isolated test server and no production fault flag is introduced.
func TestB96ParallelRootFinishedResponseActualE2E(t *testing.T) {
	for _, mode := range []string{"response", "response-unknown"} {
		t.Run(mode, func(t *testing.T) {
			b90DynamicParallelBuilderTeamWithRootFault(t, func(f b95RootFaultFixture) { b95ActualRootFault(t, f, mode) })
		})
	}
}

func b95ActualRootFault(t *testing.T, f b95RootFaultFixture, mode string) {
	t.Helper()
	ctx := t.Context()
	svc := app.Service{}
	type fileFact struct {
		Mode os.FileMode
		Body string
		Info os.FileInfo
	}
	workspaceFacts := func() map[string]fileFact {
		t.Helper()
		facts := map[string]fileFact{}
		if e := filepath.WalkDir(f.Workspace, func(path string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			i, e := d.Info()
			if e != nil {
				return e
			}
			rel, e := filepath.Rel(f.Workspace, path)
			if e != nil {
				return e
			}
			v := fileFact{Mode: i.Mode(), Info: i}
			if !i.IsDir() {
				if !i.Mode().IsRegular() {
					return fmt.Errorf("unexpected workspace special file %s", rel)
				}
				raw, e := os.ReadFile(path)
				if e != nil {
					return e
				}
				v.Body = string(raw)
			}
			facts[rel] = v
			return nil
		}); e != nil {
			t.Fatal(e)
		}
		return facts
	}
	workspaceBefore := workspaceFacts()
	assertWorkspace := func() {
		t.Helper()
		after := workspaceFacts()
		if len(after) != len(workspaceBefore) {
			t.Fatal("workspace inventory drift")
		}
		for name, want := range workspaceBefore {
			got, ok := after[name]
			if !ok || want.Body != got.Body || want.Mode != got.Mode || !os.SameFile(want.Info, got.Info) || !want.Info.ModTime().Equal(got.Info.ModTime()) {
				t.Fatal("workspace original bytes/inode/mode drift", name)
			}
		}
	}
	runIDs := func() []domain.RunID {
		t.Helper()
		items, e := svc.ListRuns(ctx, f.Workspace, f.State, f.Config)
		if e != nil {
			t.Fatal(e)
		}
		ids := make([]domain.RunID, 0, len(items))
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		slices.Sort(ids)
		return ids
	}
	teamStatus := func() app.BuilderAgentParallelJoinViewV1 {
		t.Helper()
		var v app.BuilderAgentParallelJoinViewV1
		if e := json.Unmarshal(f.Invoke(true, false, "workflow", "builder-agent-parallel-join-status", f.Launch), &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	path := filepath.Join(f.TempDir, "b95-root-fault.json")
	responseMode := strings.HasPrefix(mode, "response")
	q := b95FaultProof{Workspace: f.Workspace, State: f.State, ReviewPath: f.ReviewFile, ConfigPath: f.ConfigPath, Digest: f.Review.Claim.ReviewDigest, West: f.Review.Claim.Claims[1].RunID, StopAtResponse: responseMode}
	raw, e := json.Marshal(q)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	cmd := f.NewCommand(ctx, true, "workflow", "builder-agent-parallel-roots-start", f.ReviewFile, "--confirm-digest", q.Digest)
	cmd.Args = []string{cmd.Path, "-test.run=^TestB95ParallelRootFinalChild$", "-test.v"}
	cmd.Env = append(cmd.Env, b95FaultEnv+"="+path)
	var childOut bytes.Buffer
	cmd.Stdout = &childOut
	cmd.Stderr = &childOut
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
	case <-f.BothReached:
	case <-time.After(8 * time.Second):
		t.Fatal("original simultaneous TLS roots not reached")
	}
	initial := f.Status()
	if initial.Roots[0].RunID != f.Review.Claim.Claims[0].RunID || initial.Roots[1].RunID != q.West || initial.Roots[0].ModelAttempts != 1 || initial.Roots[1].ModelAttempts != 1 || initial.Roots[0].Status != "run_unconfirmed" || initial.Roots[1].Status != "run_unconfirmed" {
		t.Fatal(initial)
	}
	close(f.ReleaseRoots)
	deadline := time.Now().Add(8 * time.Second)
	var partial app.BuilderAgentParallelRootsViewV1
	for {
		partial = f.Status()
		if partial.Roots[0].Status == "succeeded" && partial.Roots[1].ModelAttempts == 2 && len(f.Snapshot()) == len(f.Expected)+4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("one peer not completed + West final paid request blocked", partial, f.Snapshot())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if mode == "final" || mode == "response" {
		close(f.ReleaseWestFinal)
		for {
			marker, e := os.ReadFile(path + ".ready")
			if e == nil {
				partial = f.Status()
				if string(marker) != fmt.Sprintf("%d %s", partial.Roots[1].Sequence, partial.Roots[1].EventHash) {
					t.Fatal("actual original final journal head differs from EventSink")
				}
				break
			}
			if !os.IsNotExist(e) || time.Now().After(deadline) {
				t.Fatal("West did not reach actual final durable close", e)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	read := func(id domain.RunID) app.InspectResult {
		v, e := svc.Inspect(ctx, f.Workspace, f.State, f.Config, id, true)
		if e != nil || len(v.Events) == 0 {
			t.Fatal(id, e)
		}
		return v
	}
	east, west := read(partial.Roots[0].RunID), read(q.West)
	if east.Events[len(east.Events)-1].Type != domain.EventRunCompleted || east.Projection.LastAssistantMessage != b87AAnswer || partial.Roots[1].Status != "run_unconfirmed" || west.Projection.PendingApproval != nil || west.Projection.PendingOperation != nil {
		t.Fatal("invalid original peer/target proof")
	}
	last := west.Events[len(west.Events)-1]
	if mode == "final" {
		var p domain.TurnClosedPayload
		if last.Type != domain.EventTurnClosed || json.Unmarshal(last.Payload, &p) != nil || p.Outcome != "final" || west.Projection.LastAssistantMessage != b87BAnswer || west.Projection.CurrentTurn != nil {
			t.Fatal("no original full final answer")
		}
	} else if mode == "response" {
		var p struct {
			Text      string            `json:"text"`
			Calls     []json.RawMessage `json:"tool_calls"`
			Stop      string            `json:"stop_reason"`
			Usage     *ports.Usage      `json:"usage"`
			Estimated bool              `json:"usage_estimated"`
		}
		if last.Type != domain.EventModelResponseFinished || last.TurnID == nil || last.AttemptID == nil || west.Projection.CurrentTurn == nil || *last.TurnID != *west.Projection.CurrentTurn || json.Unmarshal(last.Payload, &p) != nil || p.Text != b87BAnswer || len(p.Calls) != 0 || p.Stop != "stop" || p.Usage == nil || p.Estimated || p.Usage.PromptTokens != 1 || p.Usage.CompletionTokens != 1 || p.Usage.TotalTokens != 2 {
			t.Fatal("actual original paid final response missing or incomplete", p)
		}
		for _, ev := range west.Events {
			if ev.TurnID != nil && *ev.TurnID == *last.TurnID && (ev.Type == domain.EventAssistantMessageAppended || ev.Type == domain.EventVerificationStarted || ev.Type == domain.EventVerificationFinished || ev.Type == domain.EventTurnClosed) {
				t.Fatal("fault was after original paid response cut", ev.Type)
			}
		}
	} else if last.Type != domain.EventModelRequestStarted {
		t.Fatal("unknown second model request missing")
	}
	args := []string{"workflow", "builder-agent-parallel-roots-settle", f.Launch, "--run-id", string(q.West), "--expected-seq", strconv.FormatUint(last.Seq, 10), "--expected-event-hash", last.EventHash}
	physical := f.Snapshot()
	priorRuns := runIDs()
	priorClaim := teamStatus()
	if priorClaim.Sequence != 1 || priorClaim.Join != nil || priorClaim.Decision != nil || priorClaim.AutoJoin != nil || priorClaim.Roots != partial.Roots {
		t.Fatal("wrong original manual reservation", priorClaim)
	}
	assertConserved := func() {
		t.Helper()
		now := teamStatus()
		if now.Sequence != priorClaim.Sequence || now.EventHash != priorClaim.EventHash || now.Join != nil || now.Decision != nil || now.AutoJoin != nil || !reflect.DeepEqual(priorRuns, runIDs()) || !reflect.DeepEqual(physical, f.Snapshot()) {
			t.Fatal("original claim/Run set/physical request drift", now)
		}
		assertWorkspace()
	}
	f.Invoke(false, true, args...) // existing workspace lock: original child still live
	if responseMode {
		f.Invoke(false, true, append(append([]string(nil), args...), "--from-finished-response")...)
	}
	if !reflect.DeepEqual(physical, f.Snapshot()) || !reflect.DeepEqual(west.Events, read(q.West).Events) {
		t.Fatal("live owner bypass")
	}
	if e = cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	var killed *exec.ExitError
	if e = cmd.Wait(); !errors.As(e, &killed) || killed.ProcessState.Exited() {
		t.Fatal("expected actual killed and reaped independent child", e)
	}
	waited = true
	if !reflect.DeepEqual(partial, f.Status()) || !reflect.DeepEqual(east.Events, read(partial.Roots[0].RunID).Events) || !reflect.DeepEqual(west.Events, read(q.West).Events) {
		t.Fatal("cold original heads changed")
	}
	// These old controls must really remain closed, not rerun either root.
	f.Invoke(false, true, "workflow", "builder-agent-parallel-roots-start", f.ReviewFile, "--confirm-digest", q.Digest)
	f.Invoke(false, true, "resume", string(q.West))
	f.Invoke(false, true, "workflow", "builder-agent-parallel-join-preview", f.Launch)
	if !reflect.DeepEqual(physical, f.Snapshot()) {
		t.Fatal("old route dispatched")
	}
	if mode == "final" {
		// New open-response mode must never accept the old closed cut.
		f.Invoke(false, true, append(append([]string(nil), args...), "--from-finished-response")...)
		if !reflect.DeepEqual(partial, f.Status()) || !reflect.DeepEqual(west.Events, read(q.West).Events) {
			t.Fatal("wrong open-response mode accepted closed head")
		}
	}
	if responseMode {
		f.Invoke(false, true, args...) // original B95 closed-only default
		if !reflect.DeepEqual(partial, f.Status()) || !reflect.DeepEqual(west.Events, read(q.West).Events) {
			t.Fatal("old settlement silently accepted open/unknown")
		}
		args = append(args, "--from-finished-response")
	}

	wrong := append([]string(nil), args...)
	wrong[6] = "1"
	f.Invoke(false, true, wrong...)
	wrong = append([]string(nil), args...)
	wrong[8] = strings.Repeat("c", 64)
	f.Invoke(false, true, wrong...)
	wrong = append([]string(nil), args...)
	wrong[4] = string(partial.Roots[0].RunID)
	f.Invoke(false, true, wrong...)
	if !reflect.DeepEqual(partial, f.Status()) || !reflect.DeepEqual(west.Events, read(q.West).Events) || !reflect.DeepEqual(physical, f.Snapshot()) {
		t.Fatal("wrong identity settlement changed facts")
	}
	// Real foreign state directory, not a duplicate flag/lexical rejection.
	foreign, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	foreignCmd := f.NewCommand(ctx, true, args...)
	for i := 0; i < len(foreignCmd.Args)-1; i++ {
		if foreignCmd.Args[i] == "--state-dir" {
			foreignCmd.Args[i+1] = foreign
		}
	}
	if out, e := foreignCmd.Output(); e == nil || len(out) != 0 {
		t.Fatal("scope mismatch admitted", e)
	}
	if entries, e := os.ReadDir(foreign); e != nil || len(entries) != 0 {
		t.Fatal("scope mismatch created state", entries, e)
	}
	assertConserved()
	if mode == "unknown" || mode == "response-unknown" {
		f.Invoke(false, true, args...)
		if !reflect.DeepEqual(partial, f.Status()) || !reflect.DeepEqual(west.Events, read(q.West).Events) || !reflect.DeepEqual(physical, f.Snapshot()) {
			t.Fatal("unknown model request falsely completed")
		}
		assertConserved()
		t.Logf("actual unknown West original seq=%d hash=%s refused, completed peer unchanged", last.Seq, last.EventHash)
		return
	}
	t.Logf("old actual cold roots: East terminal, West original %s seq=%d hash=%s; old generic resume/start/join blocked; no additional physical request", last.Type, last.Seq, last.EventHash)
	appendCount := 1
	if responseMode {
		appendCount = 5
	}
	var completed app.BuilderAgentParallelRootsViewV1
	if e = json.Unmarshal(f.Invoke(true, true, args...), &completed); e != nil {
		t.Fatal(e)
	}
	if completed.Status != "roots_succeeded" || completed.Roots[0] != partial.Roots[0] || completed.Roots[1].RunID != q.West || completed.Roots[1].Sequence != last.Seq+uint64(appendCount) || completed.Roots[1].ModelAttempts != 2 || completed.Roots[1].Reads != 1 {
		t.Fatal("wrong original settlement", completed)
	}
	after := read(q.West)
	if len(after.Events) != len(west.Events)+appendCount || !reflect.DeepEqual(after.Events[:len(west.Events)], west.Events) || after.Events[len(after.Events)-1].Type != domain.EventRunCompleted || after.Projection.LastAssistantMessage != b87BAnswer || !reflect.DeepEqual(east.Events, read(partial.Roots[0].RunID).Events) || !reflect.DeepEqual(completed, f.Status()) || !reflect.DeepEqual(physical, f.Snapshot()) {
		t.Fatal("original peer/target/prefix/request drift")
	}
	if responseMode {
		suffix := after.Events[len(west.Events):]
		want := []domain.EventType{domain.EventAssistantMessageAppended, domain.EventVerificationStarted, domain.EventVerificationFinished, domain.EventTurnClosed, domain.EventRunCompleted}
		for i, ev := range suffix {
			if ev.Type != want[i] || ev.RunID != q.West || ev.Seq != last.Seq+uint64(i+1) {
				t.Fatal("wrong actual recovery suffix", ev.Type, ev.Seq)
			}
			if i < 4 && (ev.TurnID == nil || *ev.TurnID != *last.TurnID) {
				t.Fatal("new event not original current turn")
			}
		}
		var a domain.AssistantMessagePayload
		var v struct {
			ID                  string        `json:"verification_id"`
			Ref                 *contract.Ref `json:"plan_ref"`
			Mutation            uint64        `json:"last_mutation_seq"`
			Observation         string        `json:"workspace_observation"`
			CommandsFingerprint string        `json:"commands_fingerprint"`
		}
		var result domain.VerificationFinishedPayload
		var close domain.TurnClosedPayload
		var done domain.RunCompletedPayload
		if json.Unmarshal(suffix[0].Payload, &a) != nil || a.Text != b87BAnswer ||
			json.Unmarshal(suffix[1].Payload, &v) != nil || v.Ref == nil || v.ID == "" || v.Mutation != 0 || !contract.ValidEvidenceDigest(v.Observation) ||
			json.Unmarshal(suffix[2].Payload, &result) != nil || result.VerificationID != v.ID || result.OK || len(result.EvidenceRef) != 0 ||
			json.Unmarshal(suffix[3].Payload, &close) != nil || close.Outcome != "final" ||
			json.Unmarshal(suffix[4].Payload, &done) != nil || done.FinalResponse != b87BAnswer || after.Projection.VerificationSucceeded || after.Projection.State != domain.RunCompleted {
			t.Fatal("false final verification or response reconstruction")
		}
		raw, e := svc.ReadRunArtifact(f.Workspace, f.State, f.Config, *v.Ref)
		if e != nil {
			t.Fatal(e)
		}
		var plan struct {
			ID          string            `json:"verification_id"`
			Commands    []json.RawMessage `json:"commands"`
			Mutation    uint64            `json:"last_mutation_seq"`
			Acceptance  json.RawMessage   `json:"acceptance"`
			Config      string            `json:"config_fingerprint"`
			Fingerprint string            `json:"commands_fingerprint"`
		}
		zero, e := contract.FingerprintVerificationCommands(nil)
		if e != nil || json.Unmarshal(raw, &plan) != nil || plan.ID != v.ID || len(plan.Commands) != 0 || len(plan.Acceptance) != 0 || plan.Config != f.Review.Claim.WorkerConfigFingerprint || plan.Mutation != 0 || plan.Fingerprint != zero || v.CommandsFingerprint != zero {
			t.Fatal("not actual zero-command frozen plan", plan, e)
		}
	}
	assertConserved()
	f.Invoke(false, true, args...) // original stale head / no repeat
	var join app.BuilderAgentParallelJoinReviewV1
	if e = json.Unmarshal(f.Invoke(true, true, "workflow", "builder-agent-parallel-join-preview", f.Launch), &join); e != nil {
		t.Fatal(e)
	}
	if join.Claim.Roots[0].RunID != completed.Roots[0].RunID || join.Claim.Roots[1].RunID != q.West || join.Claim.Roots[1].EventHash != completed.Roots[1].EventHash || !reflect.DeepEqual(physical, f.Snapshot()) {
		t.Fatal("read-only explicit Join review not original")
	}
	assertConserved()
	t.Logf("original suffix=%d events, one RunCompleted, East unchanged, West=%s, exact physical local TLS trace unchanged, subsequent explicit Join preview 0 sends", appendCount, q.West)
}
