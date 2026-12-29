//go:build darwin || linux

package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func b363NewFrom(t *testing.T, f goalDAGPreviewFixtureV1) b219Fixture {
	t.Helper()
	for _, i := range f.items {
		if e := os.Chmod(i.Scope.StateDir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	a, g := b211Activate(t, f, 2)
	m := g.Current.GoalDAGParentAuthority.Mandate
	var members []task.GoalDAGParentNativeMemberV1
	for _, n := range m.Graph.Nodes {
		var child goalDAGObservedScopeV1
		for k, it := range a.items {
			if it.TaskID == n.TaskID {
				child = a.children[k]
				break
			}
		}
		fp, manifest, e := goalDAGParentScopedWorkerCoordinatesV1(t.Context(), child, n)
		if e != nil {
			t.Fatal("worker config", e)
		}
		leaf := &task.GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}

		d, _ := n.Digest()
		members = append(members, task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: "worker", ConfigFingerprint: fp, ToolManifestDigest: manifest}, CreationEventID: domain.NewID("evt"), NodeDigest: d, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: n.MaxModelRequests, PatchLeaf: leaf})
	}
	roster, e := task.NewGoalDAGParentNativeRosterV1(m, members)
	if e != nil {
		t.Fatal(e)
	}
	return b219Fixture{f, a, g, roster}
}

func TestNativeScopedDualInitialAskB363Actual(t *testing.T) { b363Actual(t, "positive") }
func TestNativeScopedDualInitialAskB363Holds(t *testing.T) {
	for _, mode := range []string{"unknown_before_peer", "http429_before_peer", "old3_after_both"} {
		t.Run(mode, func(t *testing.T) { b363Actual(t, mode) })
	}
}
func b363Actual(t *testing.T, mode string) {
	var hit atomic.Int32
	var mu sync.Mutex
	var states [2]string
	var runs [2]domain.RunID
	var durable [2]bool
	var seen [2]bool
	var intents [2]modelSendIntent
	both := make(chan struct{})
	secondDurable := make(chan struct{})
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, e := io.ReadAll(r.Body)
		if e != nil {
			t.Error(e)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected wire")
			return
		}
		digest := fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
		mu.Lock()
		index := -1
		for i, state := range states {
			ns, e := os.ReadDir(filepath.Join(state, modelSendsDir))
			if e != nil {
				continue
			}
			for _, n := range ns {
				b, e := os.ReadFile(filepath.Join(state, modelSendsDir, n.Name()))
				var intent modelSendIntent
				if e == nil && json.Unmarshal(b, &intent) == nil && intent.Run == runs[i] && intent.BodySHA256 == digest {
					index = i
					intents[i] = intent
				}
			}
		}
		if index < 0 || seen[index] || !durable[index] {
			mu.Unlock()
			t.Error("no independent durable original attempt")
			return
		}
		seen[index] = true
		if hit.Add(1) == 2 {
			close(both)
		}
		mu.Unlock()
		if mode != "unknown_before_peer" && mode != "http429_before_peer" {
			select {
			case <-both:
			case <-time.After(20 * time.Second):
				t.Error("requests did not overlap")
				return
			}
		}
		if mode == "unknown_before_peer" || mode == "http429_before_peer" {
			select {
			case <-secondDurable:
			case <-time.After(25 * time.Second):
				t.Error("second original seq4 not durable")
				return
			}
			if mode == "http429_before_peer" {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
		}
		b351SSE(w, index == 0 && mode != "positive")
	}))
	defer ts.Close()
	cfg := b351WireCfg(ts.URL)
	cfg.Context.AutoCompact = false
	cfg.Context.AdaptiveProtectedPrefix = false
	cfg.Policy.Write, cfg.Policy.Exec = "ask", "ask"
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/bin/true"}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}}
	b := b363NewFrom(t, b340PreviewFixtureConfig(t, 2, cfg))
	o, calls := b312Owner(t, b)
	var reviews [2]*goalDAGNativeInitialWireReviewV1
	var checkpoints [2]goalDAGScopedNativeInitialAskCheckpointV1
	for i, m := range b.roster.Members {
		var c goalDAGObservedScopeV1
		for j, it := range b.a.items {
			if string(it.TaskID) == m.Subject.TaskID {
				c = b.a.children[j]
				break
			}
		}
		n, ok := goalDAGFindNodeV1(b.a.review.Graph, task.ID(m.Subject.TaskID))
		if !ok || c.hash == "" {
			t.Fatal("missing original member")
		}
		ref, e := workflowsqlite.ReadColdDefinition(t.Context(), workflowDBPath(c.scope.StateDir, c.hash), c.hash, workflow.DefinitionID(n.Definition.ID))
		if e != nil {
			t.Fatal(e)
		}
		def, e := readWorkflowDefinitionArtifact(c.scope.StateDir, c.hash, ref)
		if e != nil {
			t.Fatal(e)
		}
		worker, e := workflowConfiguredNode(c.scope.Config, &def, def.Nodes[0])
		if e != nil {
			t.Fatal(e)
		}
		reviews[i], e = newGoalDAGNativeInitialWireReviewV1(worker, ts.Certificate().Raw)
		if e != nil {
			t.Fatal(e)
		}
		states[i] = c.scope.StateDir
		runs[i] = domain.RunID(m.Subject.RunID)
		checkpoints[i] = func(stage string, seq uint64) error {
			if stage == "after_exact_append" && seq == 4 {
				mu.Lock()
				durable[i] = true
				mu.Unlock()
				if (mode == "unknown_before_peer" || mode == "http429_before_peer") && i == 1 {
					close(secondDurable)
					deadline := time.Now().Add(25 * time.Second)
					for !o.held.Load() && time.Now().Before(deadline) {
						time.Sleep(10 * time.Millisecond)
					}
					if !o.held.Load() {
						return errors.New("first member did not HOLD")
					}
					return ErrTaskConflict
				}
			}
			return nil
		}
	}
	// The same physical review pointer cannot reserve two original members.
	if _, e := b.f.svc.observeOriginalNativeScopedDualInitialAskLoopbackV1(t.Context(), o, [2]*goalDAGNativeInitialWireReviewV1{reviews[0], reviews[0]}, checkpoints); e == nil || o.claimUsed.Load() || o.held.Load() || hit.Load() != 0 {
		t.Fatal("duplicate review consumed original cohort")
	}
	out, e := b.f.svc.observeOriginalNativeScopedDualInitialAskLoopbackV1(t.Context(), o, reviews, checkpoints)
	if mode != "positive" {
		want := int32(2)
		if mode == "unknown_before_peer" || mode == "http429_before_peer" {
			want = 1
		}
		if e == nil || out.BothAskConfirmed || !out.Birth.ParentConfirmed || !o.held.Load() || hit.Load() != want || *calls != 1 {
			t.Fatal("uncertain cohort not held", e, hit.Load(), want)
		}
		for i, m := range b.roster.Members {
			row, c := b232Child(t, b, task.ID(m.Subject.TaskID))
			if !row.WorkflowBinding.Attached {
				t.Fatal("Task drift")
			}
			if _, e = os.Lstat(filepath.Join(c.scope.Workspace, "fixture.txt")); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("unexpected effect", e)
			}
			path := b287OriginalJournal(t, b, i)
			pin, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			j, e := journalsqlite.OpenBuilderJoinColdV1(t.Context(), path, pin)
			if e != nil {
				t.Fatal(e)
			}
			rows, e := j.Load(t.Context(), runs[i])
			ce := j.Close()
			if e != nil || ce != nil || len(rows) < 4 || len(rows) > 8 || i == 0 && len(rows) != 4 || (mode == "unknown_before_peer" || mode == "http429_before_peer") && len(rows) != 4 {
				t.Fatal("wrong preserved tail", i, len(rows), e, ce)
			}
		}
		for i := range states {
			entries, e := os.ReadDir(filepath.Join(states[i], modelSendsDir))
			if e != nil {
				t.Fatal(e)
			}
			if !seen[i] {
				if len(entries) != 0 {
					t.Fatal("unadmitted peer intent exists")
				}
				continue
			}
			if len(entries) != 2 {
				t.Fatal("physical receipt count", i, len(entries))
			}
			var observation modelHTTPObservation
			found := false
			for _, entry := range entries {
				raw, e := os.ReadFile(filepath.Join(states[i], modelSendsDir, entry.Name()))
				if e == nil && json.Unmarshal(raw, &observation) == nil && observation.Attempt == intents[i].Attempt && observation.Status != 0 {
					found = true
					break
				}
			}
			wantStatus := 200
			if mode == "http429_before_peer" {
				wantStatus = 429
			}
			if !found || observation.Status != wantStatus {
				t.Fatal("physical receipt lost", i, observation.Status)
			}
		}
		_, v := b312Parent(t, b)
		if v.Sequence != 6 || v.NativeScope.Snapshot.Head != o.head || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
			t.Fatal("parent/ledger changed")
		}
		if _, e = b.f.svc.observeOriginalNativeScopedDualInitialAskLoopbackV1(context.Background(), o, reviews, checkpoints); e == nil || hit.Load() != want {
			t.Fatal("uncertain cohort replayed")
		}
		return
	}
	if e != nil || !out.BothAskConfirmed || hit.Load() != 2 || *calls != 1 || o.held.Load() {
		t.Fatal("dual original Ask", e, out.BothAskConfirmed, hit.Load())
	}
	if intents[0].Attempt == intents[1].Attempt || intents[0].BodySHA256 == intents[1].BodySHA256 {
		t.Fatal("wire identities not independent")
	}
	for i, m := range b.roster.Members {
		q := out.Members[i]
		if !q.AskConfirmed || q.RunID != runs[i] || q.AskHead.Sequence != 8 {
			t.Fatal("missing final original Ask", i)
		}
		path := b287OriginalJournal(t, b, i)
		f, e := os.Lstat(path)
		dir, de := os.Lstat(filepath.Dir(path))
		if e != nil || de != nil {
			t.Fatal(e, de)
		}
		pin := journalsqlite.GoalDAGNativeSelectedBirthPinV1{File: f, Directory: dir}
		birth := out.Birth.Pairs.Children[i].Attempted
		route := out.Birth.Pairs.Artifacts.Draft.Children[i].Route
		cold, e := journalsqlite.ReadColdGoalDAGNativeSelectedAskV1(t.Context(), path, pin, pin, birth, route, q.AskHead)
		if e != nil || cold.ModelRequests != 1 || cold.Projection.PendingApproval == nil || cold.Events[3].AttemptID == nil || *cold.Events[3].AttemptID != intents[i].Attempt {
			t.Fatal("cold original", i, e)
		}
		row, c := b232Child(t, b, task.ID(m.Subject.TaskID))
		if !row.WorkflowBinding.Attached {
			t.Fatal("Task binding changed")
		}
		if _, e = os.Lstat(filepath.Join(c.scope.Workspace, "fixture.txt")); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("unexpected effect", e)
		}
		if !reflect.DeepEqual(cold.Events[:2], birth[:]) {
			t.Fatal("birth pair changed")
		}
	}
	_, v := b312Parent(t, b)
	if v.Sequence != 6 || v.NativeScope.Birth == nil || v.NativeScope.Snapshot.Head != o.head || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
		t.Fatal("parent/ledger changed")
	}
	if _, e = b.f.svc.observeOriginalNativeScopedDualInitialAskLoopbackV1(context.Background(), o, reviews, checkpoints); e == nil || hit.Load() != 2 {
		t.Fatal("replayed cohort")
	}
}

// Direct malformed private owner input is denied at pre-claim union,
// independently of the public/synthetic entry wrappers.
func TestNativeInitialModeB377MixedHold(t *testing.T) {
	for _, kind := range []string{"both_runtime_modes", "dual_attempt", "single_wire_attempt"} {
		t.Run(kind, func(t *testing.T) {
			b := b340New(t)
			o, _ := b312Owner(t, b)
			before := b198SnapshotV1(t, b.f.scopes()...)
			callbacks := 0
			req := &goalDAGScopedRuntimeOwnerRequestV1{original: o, observe: func(context.Context, *goalDAGNativeScopedRuntimeOwnerV1) error {
				callbacks++
				return errors.New("unexpected observation")
			}}
			req.self = req
			out := &goalDAGScopedNativeInitialAskOutcomeV1{}
			one := &goalDAGScopedNativeInitialAskRequestV1{original: o, out: out, factory: func(config.Config) (ports.Provider, error) { callbacks++; return nil, errors.New("unexpected factory") }}
			one.self = one
			dualOut := &goalDAGScopedNativeDualInitialAskOutcomeV1{}
			d := &goalDAGScopedNativeDualInitialAskV1{original: o, out: dualOut, failedCh: make(chan struct{})}
			d.self = d
			for i := range d.requests {
				d.readyCh[i] = make(chan struct{})
				q := &goalDAGScopedNativeInitialAskRequestV1{original: o, out: &dualOut.Members[i], wireReview: &goalDAGNativeInitialWireReviewV1{}, dual: d}
				q.self = q
				d.requests[i] = q
			}
			switch kind {
			case "both_runtime_modes":
				req.initialAsk, req.dualAsk = one, d
			case "dual_attempt":
				req.dualAsk = d
				d.requests[0].attemptMode = true
			case "single_wire_attempt":
				req.initialAsk = one
				one.factory = nil
				one.wireReview = &goalDAGNativeInitialWireReviewV1{}
				one.attemptMode = true
			}
			got, e := b.f.svc.claimPrepareAttachBindBirthPublishNativeScopedCohortInlineV1(t.Context(), o, nil, req)
			if e == nil || got.ParentConfirmed || o.claimUsed.Load() || o.held.Load() || callbacks != 0 || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("mixed mode reached original claim/publication", e, callbacks)
			}
		})
	}
}
