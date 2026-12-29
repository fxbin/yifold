//go:build darwin || linux

package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// The mock provider and non-compacting config are present before the original
// saved plan, graph review, scoped roster and birth; no post-review changes.
func b340PreviewFixture(t *testing.T, n int) goalDAGPreviewFixtureV1 {
	t.Helper()
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.BaseURL = "https://goal-dag-fixture.example.invalid/v1"
	cfg.Provider.Model = "offline-goal-dag-unused"
	cfg.Context.AutoCompact = false
	cfg.Context.AdaptiveProtectedPrefix = false
	cfg.Provider.Capability.StopReasons = []string{"tool_calls", "stop"}
	cfg.Policy.Write, cfg.Policy.Exec = "ask", "ask"
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/bin/true"}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}}
	return b340PreviewFixtureConfig(t, n, cfg)
}
func b340PreviewFixtureConfig(t *testing.T, n int, cfg config.Config) goalDAGPreviewFixtureV1 {
	t.Helper()
	newScope := func() TaskScope {
		w, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		s, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return TaskScope{Workspace: w, StateDir: s, Config: cfg}
	}
	f := goalDAGPreviewFixtureV1{svc: Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Error("preview must not construct Provider")
		return nil, errors.New("provider forbidden")
	}}, parent: newScope()}
	criteria := make([]contract.AcceptanceCriterion, n)
	for i := range criteria {
		criteria[i] = contract.AcceptanceCriterion{ID: fmt.Sprintf("criterion-%d", i), Statement: fmt.Sprintf("fixed synthetic verification %d", i), Required: true, Checks: []string{"check"}}
	}
	var err error
	f.goal, err = f.svc.CreateTask(t.Context(), f.parent, TaskDefinition{Goal: "Synthetic DAG parent", Criteria: criteria})
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range criteria {
		scope := newScope()
		childCriterion := c
		childCriterion.ID = fmt.Sprintf("child-%d", i)
		child, err := f.svc.CreateTask(t.Context(), scope, TaskDefinition{Goal: fmt.Sprintf("Synthetic child %d", i), Criteria: []contract.AcceptanceCriterion{childCriterion}})
		if err != nil {
			t.Fatal(err)
		}
		cap := uint64(i + 4)
		p, err := f.svc.PreviewTaskPlanWithWorkerProfile(t.Context(), scope, child.ID, 0, cap, WorkerCapabilityProfileFileEditOnly)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := f.svc.SaveTaskPlanWithWorkerProfile(t.Context(), scope, child.ID, child.Revision, 0, p.Digest, cap, WorkerCapabilityProfileFileEditOnly)
		if err != nil {
			t.Fatal(err)
		}
		f.items = append(f.items, GoalDAGPreviewItemV1{Scope: scope, TaskID: child.ID, GoalCriterionID: c.ID, Plan: TaskPlanReviewAnchor{TaskRevision: child.Revision, DefinitionRevision: saved.Revision, Digest: p.Digest}})
	}
	return f
}

func b340New(t *testing.T) b219Fixture {
	t.Helper()
	return b340NewFrom(t, b340PreviewFixture(t, 2))
}
func b340NewFrom(t *testing.T, f goalDAGPreviewFixtureV1) b219Fixture {
	t.Helper()
	for _, i := range f.items {
		if e := os.Chmod(i.Scope.StateDir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	a, g := b211Activate(t, f, 2)
	m := g.Current.GoalDAGParentAuthority.Mandate
	var members []task.GoalDAGParentNativeMemberV1
	for j, n := range m.Graph.Nodes {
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
		if j == 1 {
			raw := []byte("synthetic old\n")
			if e = os.WriteFile(filepath.Join(child.scope.Workspace, leaf.Path), raw, 0600); e != nil {
				t.Fatal(e)
			}
			leaf.Mode = "update"
			leaf.InitialPreimage = fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
		}
		d, _ := n.Digest()
		members = append(members, task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: "worker", ConfigFingerprint: fp, ToolManifestDigest: manifest}, CreationEventID: domain.NewID("evt"), NodeDigest: d, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: n.MaxModelRequests, PatchLeaf: leaf})
	}
	roster, e := task.NewGoalDAGParentNativeRosterV1(m, members)
	if e != nil {
		t.Fatal(e)
	}
	return b219Fixture{f, a, g, roster}
}

type b340FakeProvider struct {
	calls int
	mode  string
}

func (p *b340FakeProvider) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.calls++
	if p.calls != 1 {
		return errors.New("fake provider repeated")
	}
	if a, ok := ports.CurrentModelAttempt(ctx); !ok || a.RunID == "" || a.ID == "" || a.RemainingOutput <= 0 {
		return errors.New("missing original attempt")
	}
	var names []string
	for _, t := range r.Tools {
		names = append(names, t.Name)
	}
	if !reflect.DeepEqual(names, fileEditOnlyToolNames()) {
		return errors.New("wrong actual registry")
	}
	if p.mode == "provider_error" {
		return errors.New("synthetic response unavailable")
	}
	c := ports.ToolCall{ID: "one", Name: "apply_patch", Arguments: json.RawMessage(`{"path":"fixture.txt","mode":"create","expected_sha256":"absent","content":"synthetic"}`)}
	if p.mode == "old_three_field" {
		c.Arguments = json.RawMessage(`{"path":"fixture.txt","mode":"create","content":"synthetic"}`)
	}
	if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &c}); e != nil {
		return e
	}
	if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 3, CompletionTokens: 4, TotalTokens: 7}}); e != nil {
		return e
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "tool_calls"})
}
func b340Cold(t *testing.T, b b219Fixture, out goalDAGScopedNativeInitialAskOutcomeV1) journalsqlite.GoalDAGNativeSelectedAskObservationV1 {
	t.Helper()
	path := b287OriginalJournal(t, b, 0)
	f, e := os.Lstat(path)
	dir, de := os.Lstat(filepath.Dir(path))
	if e != nil || de != nil {
		t.Fatal(e, de)
	}
	pin := journalsqlite.GoalDAGNativeSelectedBirthPinV1{File: f, Directory: dir}
	birth := out.Birth.Pairs.Children[0].Attempted
	route := out.Birth.Pairs.Artifacts.Draft.Children[0].Route
	got, e := journalsqlite.ReadColdGoalDAGNativeSelectedAskV1(t.Context(), path, pin, pin, birth, route, out.AskHead)
	if e != nil {
		t.Fatal(e)
	}
	return got
}
func TestNativeScopedInitialAskB340Actual(t *testing.T) {
	b := b340New(t)
	o, calls := b312Owner(t, b)
	fake := &b340FakeProvider{}
	factories := 0
	var original map[string]string
	out, e := b.f.svc.observeOriginalNativeScopedInitialAskV1(t.Context(), o, func(cfg config.Config) (ports.Provider, error) {
		factories++
		if cfg.Fingerprint() != b.roster.Members[0].Subject.ConfigFingerprint {
			return nil, ErrTaskConflict
		}
		original = b198SnapshotV1(t, b.f.scopes()...)
		return fake, nil
	}, nil)
	if e != nil || !out.AskConfirmed || !out.Birth.ParentConfirmed || out.AskHead.Sequence != 8 || out.RunID != domain.RunID(b.roster.Members[0].Subject.RunID) || fake.calls != 1 || factories != 1 || *calls != 1 || o.held.Load() {
		t.Fatal("actual native Ask", e, out.AskConfirmed, fake.calls)
	}
	actual := b340Cold(t, b, out)
	if actual.ModelRequests != 1 || len(actual.Events) != 8 || actual.Projection.PendingApproval == nil {
		t.Fatal("actual cold Ask")
	}
	var proposal struct {
		Arguments json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(actual.Events[5].Payload, &proposal) != nil {
		t.Fatal("original proposal unavailable")
	}
	var exact map[string]json.RawMessage
	if json.Unmarshal(proposal.Arguments, &exact) != nil || len(exact) != 4 || string(exact["expected_sha256"]) != `"absent"` {
		t.Fatal("original explicit preimage missing or rewritten")
	}
	_, v := b312Parent(t, b)
	if v.Sequence != 6 || v.NativeScope.Birth == nil || v.NativeScope.Snapshot.Head != o.head || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
		t.Fatal("parent changed")
	}
	sib := b287OriginalJournal(t, b, 1)
	sf, e := os.Lstat(sib)
	sd, de := os.Lstat(filepath.Dir(sib))
	if e != nil || de != nil {
		t.Fatal(e, de)
	}
	sibling := out.Birth.Pairs.Children[1].Attempted
	sr := out.Birth.Pairs.Artifacts.Draft.Children[1].Route
	pair, e := journalsqlite.ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), sib, journalsqlite.GoalDAGNativeSelectedBirthPinV1{File: sf, Directory: sd}, sibling, sr)
	if e != nil || !reflect.DeepEqual(pair, sibling) {
		t.Fatal("untouched sibling", e)
	}
	first, sc := b232Child(t, b, task.ID(out.Birth.Pairs.Children[0].TaskID))
	if !first.WorkflowBinding.Attached {
		t.Fatal("task changed")
	}
	if _, e = os.Lstat(filepath.Join(sc.scope.Workspace, "fixture.txt")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("unexpected patch", e)
	}
	// All non-Journal bytes and original sibling identity remain unchanged; the
	// selected Journal hot sidecars have been removed by actual close.
	after := b198SnapshotV1(t, b.f.scopes()...)
	jp := b287OriginalJournal(t, b, 0)
	for _, path := range []string{jp, jp + "-wal", jp + "-shm", jp + "-journal", filepath.Dir(jp)} {
		delete(original, path)
		delete(after, path)
	}
	if !reflect.DeepEqual(original, after) {
		t.Fatal("non-Journal state changed")
	}
	if _, e = b.f.svc.observeOriginalNativeScopedInitialAskV1(t.Context(), o, func(config.Config) (ports.Provider, error) { t.Fatal("replayed factory"); return nil, nil }, nil); e == nil {
		t.Fatal("owner replay")
	}
}
func TestNativeScopedInitialAskB340Holds(t *testing.T) {
	for _, mode := range []string{"lost_ack_started", "lost_ack_ask", "provider_error", "sibling_drift", "old_three_field"} {
		t.Run(mode, func(t *testing.T) {
			b := b340New(t)
			o, _ := b312Owner(t, b)
			fake := &b340FakeProvider{mode: mode}
			out, e := b.f.svc.observeOriginalNativeScopedInitialAskV1(t.Context(), o, func(config.Config) (ports.Provider, error) { return fake, nil }, func(stage string, seq uint64) error {
				if stage != "after_exact_append" {
					return nil
				}
				if mode == "lost_ack_started" && seq == 4 || mode == "lost_ack_ask" && seq == 8 {
					return errors.New("synthetic App acknowledgement unavailable")
				}
				if mode == "sibling_drift" && seq == 3 {
					p := b287OriginalJournal(t, b, 1)
					raw, e := os.ReadFile(p)
					if e != nil {
						return e
					}
					if e = os.Rename(p, p+".original"); e != nil {
						return e
					}
					return os.WriteFile(p, raw, 0600)
				}
				return nil
			})
			if e == nil || out.AskConfirmed || !out.Birth.ParentConfirmed || !o.held.Load() {
				t.Fatal("unknown not held", e)
			}
			wantSend := 0
			if mode == "lost_ack_ask" || mode == "provider_error" || mode == "old_three_field" {
				wantSend = 1
			}
			if fake.calls != wantSend {
				t.Fatal("unexpected synthetic calls", fake.calls, wantSend)
			}
			_, v := b312Parent(t, b)
			if v.Sequence != 6 || v.NativeScope.Birth == nil || v.NativeScope.Snapshot.Head != o.head {
				t.Fatal("original parent changed")
			}
			_, scope := b232Child(t, b, task.ID(b.roster.Members[0].Subject.TaskID))
			if _, e = os.Lstat(filepath.Join(scope.scope.Workspace, "fixture.txt")); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("unexpected patch", e)
			}
			p := b287OriginalJournal(t, b, 0)
			pin, e := os.Lstat(p)
			if e != nil {
				t.Fatal(e)
			}
			j, e := journalsqlite.OpenBuilderJoinColdV1(t.Context(), p, pin)
			if e != nil {
				t.Fatal(e)
			}
			events, e := j.Load(t.Context(), out.RunID)
			ce := j.Close()
			want := 4
			if mode == "lost_ack_ask" {
				want = 8
			} else if mode == "sibling_drift" {
				want = 3
			}
			if e != nil || ce != nil || len(events) != want {
				t.Fatal("wrong retained actual tail", e, ce, len(events), want)
			}
		})
	}
}

// The reviewed endpoint and TLS fixture exist before any Task/plan/parent
// creation. Actual provider factory inside original owner uses no credential.
func TestNativeScopedInitialAskB351ActualLoopback(t *testing.T) {
	for _, old := range []bool{false, true} {
		name := "explicit4"
		if old {
			name = "old3"
		}
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int32
			var wireMu sync.Mutex
			var selectedState string
			var wireBody []byte
			var intent modelSendIntent
			ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				raw, e := io.ReadAll(r.Body)
				if e != nil {
					t.Error(e)
				}
				wireMu.Lock()
				defer wireMu.Unlock()
				wireBody = raw
				if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
					t.Error("wrong original request")
				}
				dir := filepath.Join(selectedState, modelSendsDir)
				names, e := os.ReadDir(dir)
				if e != nil || len(names) != 1 {
					t.Error("intent not present before real wire", e)
					return
				}
				in, e := os.ReadFile(filepath.Join(dir, names[0].Name()))
				if e != nil || json.Unmarshal(in, &intent) != nil || intent.BodySHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) {
					t.Error("actual wire intent mismatch")
				}
				b351SSE(w, old)
			}))
			defer ts.Close()
			cfg := b351WireCfg(ts.URL)
			cfg.Context.AutoCompact = false
			cfg.Context.AdaptiveProtectedPrefix = false
			cfg.Policy.Write, cfg.Policy.Exec = "ask", "ask"
			cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/bin/true"}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}}
			f := b340PreviewFixtureConfig(t, 2, cfg)
			b := b340NewFrom(t, f)
			member := b.roster.Members[0]
			var scope goalDAGObservedScopeV1
			var node GoalDAGNodeV1
			for j, it := range b.a.items {
				if string(it.TaskID) == member.Subject.TaskID {
					scope = b.a.children[j]
					break
				}
			}
			node, ok := goalDAGFindNodeV1(b.a.review.Graph, task.ID(member.Subject.TaskID))
			if !ok || scope.hash == "" {
				t.Fatal("original scope")
			}
			wireMu.Lock()
			selectedState = scope.scope.StateDir
			wireMu.Unlock()
			ref, e := workflowsqlite.ReadColdDefinition(t.Context(), workflowDBPath(selectedState, scope.hash), scope.hash, workflow.DefinitionID(node.Definition.ID))
			if e != nil {
				t.Fatal(e)
			}
			d, e := readWorkflowDefinitionArtifact(selectedState, scope.hash, ref)
			if e != nil {
				t.Fatal(e)
			}
			worker, e := workflowConfiguredNode(scope.scope.Config, &d, d.Nodes[0])
			if e != nil {
				t.Fatal(e)
			}
			review, e := newGoalDAGNativeInitialWireReviewV1(worker, ts.Certificate().Raw)
			if e != nil {
				t.Fatal(e)
			}
			o, calls := b312Owner(t, b)
			out, e := b.f.svc.observeOriginalNativeScopedInitialAskLoopbackV1(t.Context(), o, review, nil)
			wireMu.Lock()
			originalBody := append([]byte(nil), wireBody...)
			originalIntent := intent
			wireMu.Unlock()
			if hits.Load() != 1 || *calls != 1 || !out.Birth.ParentConfirmed || originalIntent.Run != out.RunID || originalIntent.Attempt == "" || originalIntent.Remaining != worker.Budget.MaxOutputTokens {
				t.Fatal("actual original physical wire", e, hits.Load(), *calls, originalIntent.Remaining)
			}
			if old {
				if e == nil || out.AskConfirmed || !o.held.Load() {
					t.Fatal("old3 permitted", e)
				}
			} else {
				if e != nil || !out.AskConfirmed || out.AskHead.Sequence != 8 || o.held.Load() {
					t.Fatal("explicit4 actual Ask", e, out.AskConfirmed)
				}
			}
			jpath := b287OriginalJournal(t, b, 0)
			pin, e := os.Lstat(jpath)
			if e != nil {
				t.Fatal(e)
			}
			j, e := journalsqlite.OpenBuilderJoinColdV1(t.Context(), jpath, pin)
			if e != nil {
				t.Fatal(e)
			}
			events, e := j.Load(t.Context(), out.RunID)
			ce := j.Close()
			want := 8
			if old {
				want = 4
			}
			if e != nil || ce != nil || len(events) != want || events[3].AttemptID == nil || *events[3].AttemptID != originalIntent.Attempt {
				t.Fatal("original exact tail", e, ce, len(events), want)
			}
			p, e := domain.Replay(events)
			if e != nil {
				t.Fatal(e)
			}
			var body struct {
				Model    string
				Messages []ports.Message
				Tools    []struct {
					Type     string
					Function struct{ Name string }
				}
				MaxTokens int `json:"max_tokens"`
			}
			if json.Unmarshal(originalBody, &body) != nil {
				t.Fatal("body decode")
			}
			if body.Model != worker.Provider.Model || body.MaxTokens != worker.Budget.MaxOutputTokens || !reflect.DeepEqual(body.Messages, []ports.Message{{Role: "system", Content: engineDefinition(worker).Instructions}, {Role: "user", Content: p.Task}}) {
				t.Fatal("actual physical messages differ")
			}
			var names []string
			for _, tool := range body.Tools {
				if tool.Type != "function" {
					t.Fatal("tool media")
				}
				names = append(names, tool.Function.Name)
			}
			if !reflect.DeepEqual(names, fileEditOnlyToolNames()) {
				t.Fatal("wire tools")
			}
			if old {
				if p.PendingApproval != nil {
					t.Fatal("old3 Ask")
				}
			} else {
				actual := b340Cold(t, b, out)
				if actual.Projection.PendingApproval == nil || actual.ModelRequests != 1 {
					t.Fatal("actual cold Ask")
				}
			}
			_, v := b312Parent(t, b)
			if v.Sequence != 6 || v.WindowV2 != nil || v.NativeScope.Birth == nil || v.NativeScope.Snapshot.Head != o.head || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
				t.Fatal("parent changed")
			}
			dir := filepath.Join(selectedState, modelSendsDir)
			records, e := os.ReadDir(dir)
			if e != nil || len(records) != 2 {
				t.Fatal("exact native receipts", e)
			}
			var observed modelHTTPObservation
			hpath := filepath.Join(dir, taskCoordinatorRecordNameV1(originalIntent.Attempt, "http"))
			raw, e := os.ReadFile(hpath)
			if e != nil || json.Unmarshal(raw, &observed) != nil || observed.Attempt != originalIntent.Attempt || observed.Status != http.StatusOK || observed.At.Before(originalIntent.At) {
				t.Fatal("actual HTTP receipt", e)
			}
			sibling := b287OriginalJournal(t, b, 1)
			sf, e := os.Lstat(sibling)
			sd, de := os.Lstat(filepath.Dir(sibling))
			if e != nil || de != nil {
				t.Fatal(e, de)
			}
			expected := out.Birth.Pairs.Children[1].Attempted
			sr := out.Birth.Pairs.Artifacts.Draft.Children[1].Route
			pair, e := journalsqlite.ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), sibling, journalsqlite.GoalDAGNativeSelectedBirthPinV1{File: sf, Directory: sd}, expected, sr)
			if e != nil || !reflect.DeepEqual(pair, expected) {
				t.Fatal("original sibling changed", e)
			}
			for _, c := range b.a.children {
				if c.hash != scope.hash && !goalDAGNativeInitialWireAbsentV1(c.scope.StateDir, c.roots.files[1]) {
					t.Fatal("sibling send directory")
				}
			}
			if _, e = os.Lstat(filepath.Join(scope.scope.Workspace, "fixture.txt")); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("unexpected patch", e)
			}
			if _, e = b.f.svc.observeOriginalNativeScopedInitialAskLoopbackV1(t.Context(), o, review, nil); e == nil || hits.Load() != 1 {
				t.Fatal("replay")
			}
		})
	}
}
