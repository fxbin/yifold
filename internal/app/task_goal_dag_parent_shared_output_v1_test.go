//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type b212Fixture struct {
	f          goalDAGPreviewFixtureV1
	a          *goalDAGParentActivationV1
	activation goalDAGParentActivationResultV1
	intent     *goalDAGParentBudgetIntentV1
	review     goalDAGParentBudgetReviewV1
	pins       map[task.ID]os.FileInfo
	mu         sync.Mutex
	cfg        map[string]config.Config
	calls      int
}

func b212New(t *testing.T) *b212Fixture {
	t.Helper()
	f := goalDAGPreviewFixture(t, 2)
	for _, item := range f.items {
		if e := os.Chmod(item.Scope.StateDir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	preview := b206Preview(t, f)
	a, r := b206Intent(t, f, preview, time.Hour, func(context.Context, goalDAGParentActivationReviewV1) error { return nil })
	out, e := f.svc.activateGoalDAGParentV1(t.Context(), a, r.ChallengeID, r.GraphDigest)
	if e != nil || !out.Confirmed {
		t.Fatal("native activation", e)
	}
	b := &b212Fixture{f: f, a: a, activation: out, pins: map[task.ID]os.FileInfo{}, cfg: map[string]config.Config{}}
	m := out.Current.GoalDAGParentAuthority.Mandate
	review := contract.SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: m.Graph.ParentScopeDigest, ReviewedPlanDigest: m.GraphDigest, GrantDigest: m.MandateDigest, TotalOutput: 65536, ReviewerReserve: 16384, AllowDownsize: true}
	members := []task.GoalDAGParentSharedOutputMemberV1{}
	for i, n := range m.Graph.Nodes {
		nd, e := n.Digest()
		if e != nil {
			t.Fatal(e)
		}
		for j, role := range []string{contract.SharedModelOutputWorkerV1, contract.SharedModelOutputReviewerV1} {
			id := b191Digest(string(rune('1' + i*2 + j)))
			cfg := withTestProvider(config.Defaults())
			cfg.Provider.Model = fmt.Sprintf("offline-%d-%d", i, j)
			cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
			cfg.Provider.APIKeyEnv = ""
			cfg.Provider.Capability.MaxOutputTokens = 32768
			cfg.Provider.Capability.ContextWindowTokens = 65536
			cfg.Provider.Generation = &config.ProviderGenerationConfig{MaxOutputTokens: b191Int(16384)}
			cfg.Budget.MaxOutputTokens = 65536
			cfg.Context.MaxPromptTokens = 4096
			b.cfg[id] = cfg
			cap := n.MaxModelRequests - 1
			if j == 1 {
				cap = 1
			}
			review.Participants = append(review.Participants, contract.SharedModelOutputParticipantV1{ID: id, Role: role, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), WorkspaceHash: n.WorkspaceHash, PhysicalScopeDigest: n.PhysicalScopeDigest, ConfigFingerprint: cfg.Fingerprint(), MaxRequestOutput: 16384, MinRequestOutput: 1})
			members = append(members, task.GoalDAGParentSharedOutputMemberV1{ParticipantID: id, TaskID: n.TaskID, NodeDigest: nd, NativeCoordinateDigest: b191Digest(string(rune('a' + i*2 + j))), MaxModelRequests: cap})
		}
	}
	sort.Slice(review.Participants, func(i, j int) bool { return review.Participants[i].ID < review.Participants[j].ID })
	sort.Slice(members, func(i, j int) bool { return members[i].ParticipantID < members[j].ParticipantID })
	b.intent, e = f.svc.newGoalDAGParentBudgetIntentV1(t.Context(), a, out, review, members, 30*time.Minute, func(ctx context.Context, x goalDAGParentBudgetReviewV1) error {
		b.calls++
		l, e := lock.AcquireExistingPinned(workspaceLockPath(a.parent.scope.StateDir, a.parent.hash), a.locker)
		if e != nil {
			return e
		}
		return l.Release()
	}, func(_ context.Context, id task.ID) (os.FileInfo, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.pins[id], nil
	})
	if e != nil {
		t.Fatal("budget intent", e)
	}
	b.review, e = b.intent.presentation()
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func (b *b212Fixture) parent(t *testing.T) task.Task {
	t.Helper()
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(b.a.parent.scope.databasePath(b.a.parent.hash), b.a.parent.databaseFiles[0])
	if e != nil {
		t.Fatal(e)
	}
	row, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(t.Context(), pin, b.activation.Current.ID, 0, "")
	if e != nil {
		t.Fatal(e)
	}
	return row
}
func (b *b212Fixture) path(t *testing.T) string {
	t.Helper()
	name, e := workflowsqlite.SharedModelOutputLedgerFilenameV1(string(b.activation.Current.ID), b.review.Review.OwnerScopeDigest)
	if e != nil {
		t.Fatal(e)
	}
	return filepath.Join(filepath.Dir(b.a.parent.scope.databasePath(b.a.parent.hash)), name)
}
func (b *b212Fixture) issue(t *testing.T, checkpoint goalDAGParentBudgetCheckpointV1) *goalDAGParentBudgetOwnerV1 {
	t.Helper()
	o, e := b.f.svc.issueGoalDAGParentBudgetV1(t.Context(), b.intent, b.review.Challenge, checkpoint)
	if e != nil || o == nil {
		t.Fatal("issue", e)
	}
	return o
}
func (b *b212Fixture) claim(t *testing.T, o *goalDAGParentBudgetOwnerV1, id task.ID) {
	t.Helper()
	e := o.withParentMutationV1(t.Context(), func(ctx context.Context) error {
		prior := *o.current.Load()
		v, e := task.ReadGoalDAGParentCapacityV1(prior)
		if e != nil {
			return e
		}
		next, e := task.AdvanceGoalDAGParentCapacityV1(prior, v.HeadDigest, task.GoalDAGParentCapacityClaimV1, id, nil, time.Now().UTC())
		if e != nil {
			return e
		}
		r, e := tasksqlite.CommitGoalDAGParentCapacityV1(ctx, o.parentPin, prior, next)
		if e != nil {
			return e
		}
		return o.adoptParentCapacityConfirmedV1(ctx, prior, r)
	})
	if e != nil {
		t.Fatal("claim adoption", e)
	}
}
func (b *b212Fixture) start(t *testing.T, o *goalDAGParentBudgetOwnerV1) (contract.SharedModelOutputParticipantV1, ports.ModelAttempt, goalDAGObservedScopeV1) {
	t.Helper()
	var p contract.SharedModelOutputParticipantV1
	var member task.GoalDAGParentSharedOutputMemberV1
	for i, m := range o.mandate.Members {
		if o.mandate.Review.Participants[i].Role == contract.SharedModelOutputWorkerV1 {
			p = o.mandate.Review.Participants[i]
			member = m
			break
		}
	}
	b.claim(t, o, member.TaskID)
	child, ok := o.child(member.TaskID)
	if !ok {
		t.Fatal("child")
	}
	path := goalDAGWorkerJournalPathV1(child)
	j, e := journalsqlite.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	turn, attempt := domain.NewTurnID(), domain.NewAttemptID()
	raw, _ := json.Marshal(map[string]string{"task": "synthetic original member", "workspace": child.scope.Workspace, "session_id": domain.NewID("session"), "config_fingerprint": p.ConfigFingerprint})
	cfg := b.cfg[p.ID]
	model, _ := json.Marshal(map[string]string{"provider": providerKindForProtocol(cfg.Provider.Protocol), "model": cfg.Provider.Model})
	for i, d := range []domain.EventDraft{{Type: domain.EventRunCreated, EventID: p.CreationEventID, Payload: raw}, {Type: domain.EventRunStarted}, {Type: domain.EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)}, {Type: domain.EventModelRequestStarted, TurnID: &turn, AttemptID: &attempt, Payload: model}} {
		d.RunID = p.RunID
		d.WorkspaceHash = p.WorkspaceHash
		if _, e = j.Append(t.Context(), uint64(i), d); e != nil {
			t.Fatal(e)
		}
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	pin, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	b.mu.Lock()
	b.pins[member.TaskID] = pin
	b.mu.Unlock()
	return p, ports.ModelAttempt{RunID: p.RunID, ID: attempt, RemainingOutput: 65536}, child
}
func TestGoalDAGParentSharedOutputB212OriginalNativeIssue(t *testing.T) {
	b := b212New(t)
	var seen []string
	o := b.issue(t, func(phase string) error {
		seen = append(seen, phase)
		row := b.parent(t)
		v, e := task.ReadGoalDAGParentSharedOutputV1(row)
		if e != nil || !v.Issued || (phase != goalDAGBudgetAfterBindV1 && (v.Pin != nil || v.Head != nil)) {
			t.Fatal("issue before create not durable", e)
		}
		if phase == goalDAGBudgetAfterIssueV1 {
			if _, e = os.Lstat(b.path(t)); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("ledger before tombstone", e)
			}
		}
		return nil
	})
	if b.calls != 1 || !reflect.DeepEqual(seen, []string{goalDAGBudgetAfterIssueV1, goalDAGBudgetAfterCreateV1, goalDAGBudgetAfterBindV1}) {
		t.Fatal(seen, b.calls)
	}
	row := b.parent(t)
	v, e := task.ReadGoalDAGParentSharedOutputV1(row)
	if e != nil || v.Pin == nil || v.Head == nil || v.Head.Sequence != 0 || row.Revision != b.activation.Current.Revision+2 {
		t.Fatal(v, e)
	}
	if !reflect.DeepEqual(row, *o.current.Load()) {
		t.Fatal("owner row not exact")
	}
	if e = o.verifySharedOutputHeadV1(t.Context(), o.identity, *v.Head); e != nil {
		t.Fatal(e)
	}
	l, e := lock.AcquireExistingPinned(o.parentPath(), b.a.locker)
	if e != nil {
		t.Fatal("parent not released after issue", e)
	}
	_ = l.Release()
	if again, e := b.f.svc.issueGoalDAGParentBudgetV1(t.Context(), b.intent, b.review.Challenge, nil); e == nil || again != nil {
		t.Fatal("same issue reissued")
	}
	if e = os.Remove(b.path(t)); e != nil {
		t.Fatal(e)
	}
	if e = o.verifySharedOutputHeadV1(t.Context(), o.identity, *v.Head); e == nil {
		t.Fatal("missing original physical ledger admitted")
	}
	if _, e = b.f.svc.newGoalDAGParentBudgetIntentV1(t.Context(), b.a, b.activation, b.review.Review, b.review.Members, time.Minute, func(context.Context, goalDAGParentBudgetReviewV1) error { return nil }, b.intent.sourceIdentity); e == nil {
		t.Fatal("cold deleted ledger reissued")
	}
}
func TestGoalDAGParentSharedOutputB212UnknownBoundaries(t *testing.T) {
	for _, phase := range []string{goalDAGBudgetAfterIssueV1, goalDAGBudgetAfterCreateV1, "after_ledger_bind_confirmed"} {
		t.Run(phase, func(t *testing.T) {
			b := b212New(t)
			o, e := b.f.svc.issueGoalDAGParentBudgetV1(t.Context(), b.intent, b.review.Challenge, func(p string) error {
				if p == phase {
					return errors.New("synthetic original acknowledgement lost")
				}
				return nil
			})
			if e == nil || o != nil {
				t.Fatal("ack loss returned owner", phase)
			}
			v, e := task.ReadGoalDAGParentSharedOutputV1(b.parent(t))
			if e != nil || !v.Issued {
				t.Fatal("tombstone absent", e)
			}
			_, fileErr := os.Lstat(b.path(t))
			switch phase {
			case goalDAGBudgetAfterIssueV1:
				if !errors.Is(fileErr, os.ErrNotExist) || v.Pin != nil {
					t.Fatal(fileErr, v)
				}
			case goalDAGBudgetAfterCreateV1:
				if fileErr != nil || v.Pin != nil {
					t.Fatal(fileErr, v)
				}
			default:
				if fileErr != nil || v.Pin == nil || v.Head == nil {
					t.Fatal(fileErr, v)
				}
			}
			if fileErr == nil {
				if e = os.Remove(b.path(t)); e != nil {
					t.Fatal(e)
				}
			}
			if _, e = b.f.svc.issueGoalDAGParentBudgetV1(t.Context(), b.intent, b.review.Challenge, nil); e == nil {
				t.Fatal("unknown issuance replayed")
			}
			if _, e = b.f.svc.newGoalDAGParentBudgetIntentV1(t.Context(), b.a, b.activation, b.review.Review, b.review.Members, time.Minute, func(context.Context, goalDAGParentBudgetReviewV1) error { return nil }, b.intent.sourceIdentity); e == nil {
				t.Fatal("fresh original activation replayed")
			}
			if _, e = os.Lstat(b.path(t)); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("deleted slot re-created", e)
			}
		})
	}
}
func TestGoalDAGParentSharedOutputB212NativePublish(t *testing.T) {
	for _, failure := range []string{"none", "before_publish", "after_publish"} {
		t.Run(failure, func(t *testing.T) {
			b := b212New(t)
			o := b.issue(t, func(phase string) error {
				if (failure == "before_publish" && phase == goalDAGBudgetBeforePublishV1) || (failure == "after_publish" && phase == goalDAGBudgetAfterPublishV1) {
					return errors.New("synthetic cross-store ack lost")
				}
				return nil
			})
			p, a, child := b.start(t, o)
			before := b.parent(t)
			v, e := task.ReadGoalDAGParentSharedOutputV1(before)
			if e != nil || v.Head == nil {
				t.Fatal(e)
			}
			gate, e := newSharedModelOutputGateV1(t.Context(), o.ledgerPath, string(before.ID), o.identity.Pin, o.mandate.Review, *v.Head, o.sources, o)
			if e != nil {
				t.Fatal("gate", e)
			}
			// Independently derive exact attempted B181 reservation from actual pinned
			// original native journal before withholding cross-store confirmation.
			sources, e := o.sources(t.Context())
			if e != nil {
				t.Fatal(e)
			}
			var runSources []contract.SharedModelOutputRunSourceV1
			for _, s := range sources {
				if s.State == workflowsqlite.SharedModelOutputLedgerSourcePresentV1 {
					runSources = append(runSources, contract.SharedModelOutputRunSourceV1{ParticipantID: s.ParticipantID, PhysicalScopeDigest: s.PhysicalScopeDigest, Events: s.Events})
				}
			}
			expected, e := contract.ReserveSharedModelOutputV1(o.mandate.Review, nil, *v.Head, runSources, p.ID, 16384)
			if e != nil {
				t.Fatal(e)
			}
			ctx := ports.WithModelAttempt(t.Context(), a)
			var permit *sharedModelOutputPermitV1
			permit, e = gate.reserveV1(ctx, p.ID, child.scope.StateDir, b.cfg[p.ID])
			if failure != "none" {
				if e == nil || permit != nil || !o.held.Load() {
					t.Fatal("cross-store unknown returned permit", e)
				}
				after := b.parent(t)
				if failure == "before_publish" {
					if !reflect.DeepEqual(before, after) {
						t.Fatal("parent falsely advanced")
					}
				} else {
					v, e := task.ReadGoalDAGParentSharedOutputV1(after)
					if e != nil || v.Head == nil || v.Head.Hash != expected.EventHash || after.Revision != before.Revision+1 {
						t.Fatal("actual committed parent head was not retained", e)
					}
				}
			} else {
				if e != nil || permit == nil || permit.clamped.RemainingOutput != 16384 {
					t.Fatal("native reserve/publish", e)
				}
				after := b.parent(t)
				head, e := task.ReadGoalDAGParentSharedOutputV1(after)
				if e != nil || head.Head == nil || head.Head.Hash != expected.EventHash || head.PendingRequests != 1 || after.Revision != before.Revision+1 {
					t.Fatal(head, e)
				}
			}
			exact := contract.SharedModelOutputBudgetHeadV1{Sequence: expected.Sequence, Hash: expected.EventHash}
			read, e := workflowsqlite.ReadSharedModelOutputLedgerV1(t.Context(), o.ledgerPath, o.identity.Pin, o.identity.ParentTaskID, o.mandate.Review, exact, func(context.Context) ([]workflowsqlite.SharedModelOutputLedgerSourceV1, error) { return sources, nil })
			if e != nil || len(read.Events) != 1 || read.Events[0].AttemptID != a.ID || read.Snapshot.WorkerCharged != 16384 {
				t.Fatal("original durable ledger", read, e)
			}
			l, e := lock.AcquireExistingPinned(o.parentPath(), b.a.locker)
			if e != nil {
				t.Fatal("short parent lock not released", e)
			}
			_ = l.Release()
			if failure != "none" {
				if e = o.withParentMutationV1(ctx, func(context.Context) error { return nil }); e == nil {
					t.Fatal("unknown global owner retried")
				}
			}
		})
	}
}

func TestGoalDAGParentSharedOutputB212SyntheticSettlementAndScopeHolds(t *testing.T) {
	b := b212New(t)
	o := b.issue(t, nil)
	p, a, child := b.start(t, o)
	before := b.parent(t)
	v, e := task.ReadGoalDAGParentSharedOutputV1(before)
	if e != nil {
		t.Fatal(e)
	}
	gate, e := newSharedModelOutputGateV1(t.Context(), o.ledgerPath, string(before.ID), o.identity.Pin, o.mandate.Review, *v.Head, o.sources, o)
	if e != nil {
		t.Fatal(e)
	}
	ctx := ports.WithModelAttempt(t.Context(), a)
	if _, e = gate.reserveV1(ctx, p.ID, child.scope.StateDir, b.cfg[p.ID]); e != nil {
		t.Fatal(e)
	}
	row := b.parent(t)
	v, e = task.ReadGoalDAGParentSharedOutputV1(row)
	if e != nil || v.PendingRequests != 1 {
		t.Fatal(v, e)
	}
	head := *v.Head
	// No actual model/physical transport. A synthetic native response is created
	// solely to exercise existing B185 settlement + exact B193 parent publication.
	if e = o.withParentMutationV1(ctx, func(ctx context.Context) error {
		_, e := workflowsqlite.SettleSharedModelOutputLedgerV1(ctx, o.ledgerPath, o.identity.Pin, o.identity.ParentTaskID, o.mandate.Review, head, o.sources, a.ID)
		return e
	}); !errors.Is(e, contract.ErrSharedModelOutputUnknownUsageV1) {
		t.Fatal("unknown usage changed", e)
	}
	if !reflect.DeepEqual(row, b.parent(t)) {
		t.Fatal("unknown parent head changed")
	}
	path := goalDAGWorkerJournalPathV1(child)
	j, e := journalsqlite.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	events, e := j.Load(t.Context(), p.RunID)
	if e != nil {
		t.Fatal(e)
	}
	last := events[len(events)-1]
	_, e = j.Append(t.Context(), last.Seq, domain.EventDraft{RunID: p.RunID, WorkspaceHash: p.WorkspaceHash, Type: domain.EventModelResponseFinished, TurnID: last.TurnID, AttemptID: last.AttemptID, Payload: json.RawMessage(`{"text":"synthetic no transport","usage":{"prompt_tokens":2,"completion_tokens":12000,"total_tokens":12002}}`)})
	if e = errors.Join(e, j.Close()); e != nil {
		t.Fatal(e)
	}
	pin, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	for _, m := range o.mandate.Members {
		if m.ParticipantID == p.ID {
			b.mu.Lock()
			b.pins[m.TaskID] = pin
			b.mu.Unlock()
		}
	}
	if e = o.withParentMutationV1(ctx, func(ctx context.Context) error {
		r, e := workflowsqlite.SettleSharedModelOutputLedgerV1(ctx, o.ledgerPath, o.identity.Pin, o.identity.ParentTaskID, o.mandate.Review, head, o.sources, a.ID)
		if e != nil {
			return e
		}
		return o.advanceSharedOutputHeadV1(ctx, o.identity, head, r)
	}); e != nil {
		t.Fatal("synthetic native settlement", e)
	}
	row = b.parent(t)
	v, e = task.ReadGoalDAGParentSharedOutputV1(row)
	if e != nil || v.PendingRequests != 0 || v.Head.Sequence != 2 {
		t.Fatal(v, e)
	}
	read, e := workflowsqlite.ReadSharedModelOutputLedgerV1(t.Context(), o.ledgerPath, o.identity.Pin, o.identity.ParentTaskID, o.mandate.Review, *v.Head, o.sources)
	if e != nil || read.Snapshot.WorkerCharged != 12000 || read.Snapshot.PendingReservations != 0 {
		t.Fatal(read, e)
	}
	// Forged member root and raw publication without the live mutation lease.
	wrong, e := os.Lstat(b.a.parent.scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	if e = o.verifySharedOutputMemberV1(t.Context(), o.identity, p, b.a.parent.scope.StateDir, wrong); e == nil {
		t.Fatal("foreign member root accepted")
	}
	if e = o.advanceSharedOutputHeadV1(t.Context(), o.identity, *v.Head, workflowsqlite.SharedModelOutputLedgerReceiptV1{}); e == nil {
		t.Fatal("no lease publication accepted")
	}
	if !reflect.DeepEqual(row, b.parent(t)) {
		t.Fatal("wrong source mutated parent")
	}
}

func TestGoalDAGParentSharedOutputB212PostBindOriginalLoss(t *testing.T) {
	b := b212New(t)
	o, e := b.f.svc.issueGoalDAGParentBudgetV1(t.Context(), b.intent, b.review.Challenge, func(phase string) error {
		if phase == goalDAGBudgetAfterBindV1 {
			return os.Remove(b.path(t))
		}
		return nil
	})
	if e == nil || o != nil {
		t.Fatal("post-bind physical ledger loss exposed live owner")
	}
	row := b.parent(t)
	v, e := task.ReadGoalDAGParentSharedOutputV1(row)
	if e != nil || v.Pin == nil || v.Head == nil {
		t.Fatal("original bound tombstone lost", e)
	}
	if _, e = os.Lstat(b.path(t)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("lost original recreated", e)
	}
}
