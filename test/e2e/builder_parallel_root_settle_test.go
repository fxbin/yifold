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
	"github.com/fxbin/yifold/internal/domain"
)

const b95FaultEnv = "YIFOLD_B95_ROOT_SETTLE_PROOF"

type b95FaultProof struct {
	Workspace, State, ReviewPath, ConfigPath, Digest string
	West                                             domain.RunID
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
		if ev.RunID != q.West || ev.Type != domain.EventTurnClosed {
			return
		}
		var p domain.TurnClosedPayload
		if json.Unmarshal(ev.Payload, &p) != nil || p.Outcome != "final" {
			return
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
	q := b95FaultProof{Workspace: f.Workspace, State: f.State, ReviewPath: f.ReviewFile, ConfigPath: f.ConfigPath, Digest: f.Review.Claim.ReviewDigest, West: f.Review.Claim.Claims[1].RunID}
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
	if mode == "final" {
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
	if mode == "unknown" {
		f.Invoke(false, true, args...)
		if !reflect.DeepEqual(partial, f.Status()) || !reflect.DeepEqual(west.Events, read(q.West).Events) || !reflect.DeepEqual(physical, f.Snapshot()) {
			t.Fatal("unknown model request falsely completed")
		}
		assertConserved()
		t.Logf("actual unknown West original seq=%d hash=%s refused, completed peer unchanged", last.Seq, last.EventHash)
		return
	}
	t.Logf("old actual cold roots: East terminal, West original final TurnClosed seq=%d hash=%s; old generic resume/start/join blocked; no additional physical request", last.Seq, last.EventHash)
	var completed app.BuilderAgentParallelRootsViewV1
	if e = json.Unmarshal(f.Invoke(true, true, args...), &completed); e != nil {
		t.Fatal(e)
	}
	if completed.Status != "roots_succeeded" || completed.Roots[0] != partial.Roots[0] || completed.Roots[1].RunID != q.West || completed.Roots[1].Sequence != last.Seq+1 || completed.Roots[1].ModelAttempts != 2 || completed.Roots[1].Reads != 1 {
		t.Fatal("wrong original settlement", completed)
	}
	after := read(q.West)
	if len(after.Events) != len(west.Events)+1 || !reflect.DeepEqual(after.Events[:len(west.Events)], west.Events) || after.Events[len(after.Events)-1].Type != domain.EventRunCompleted || after.Projection.LastAssistantMessage != b87BAnswer || !reflect.DeepEqual(east.Events, read(partial.Roots[0].RunID).Events) || !reflect.DeepEqual(completed, f.Status()) || !reflect.DeepEqual(physical, f.Snapshot()) {
		t.Fatal("original peer/target/prefix/request drift")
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
	t.Logf("only one original RunCompleted appended, East unchanged, West=%s, exact physical local TLS trace unchanged, subsequent explicit Join preview 0 sends", q.West)
}
