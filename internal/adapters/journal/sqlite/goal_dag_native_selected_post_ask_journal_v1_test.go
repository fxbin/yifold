//go:build darwin || linux

package sqlite

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func b350Attempt(t *testing.T, events []domain.Event, r domain.GoalDAGPermissionRouteV1) domain.EventDraft {
	t.Helper()
	var call struct {
		Args json.RawMessage `json:"arguments"`
	}
	if e := json.Unmarshal(events[5].Payload, &call); e != nil {
		t.Fatal(e)
	}
	var q struct {
		Content string `json:"content"`
	}
	if e := json.Unmarshal(call.Args, &q); e != nil {
		t.Fatal(e)
	}
	ask := events[7]
	p, e := domain.Replay(events)
	if e != nil {
		t.Fatal(e)
	}
	g := r.NativeSelectedScope.Grant
	v := domain.ScopedApprovalAttemptedPayloadV1{AuthorizationSource: domain.ScopedApprovalSourceV1, GrantDigest: g.GrantDigest, ReviewDigest: g.ReviewDigest, OwnerScopeDigest: g.OwnerScopeDigest, ConsentProofDigest: g.ConsentProofDigest, ExecutionBindingDigest: "sha256:" + strings.Repeat("a", 64), ScopeKind: "goal", ScopeID: r.GoalID, ScopeRevision: r.GoalRevision, ScopeAnchorDigest: g.ScopeAnchorDigest, TaskID: r.TaskID, TaskRevision: r.TaskRevision, SessionID: r.SessionID, Role: "worker", ToolManifestDigest: r.ToolManifestDigest, ConfigFingerprint: r.ConfigFingerprint, AskSequence: ask.Seq, AskEventHash: "sha256:" + ask.EventHash, Fingerprint: p.PendingApproval.Fingerprint, ArgumentsDigest: fmt.Sprintf("sha256:%x", sha256.Sum256(call.Args)), ArgumentsBytes: uint64(len(call.Args)), Tool: "apply_patch", PatchPath: r.NativeSelectedScope.LiteralPath, PatchBefore: "absent", PatchAfter: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(q.Content))), PatchBytes: max(1, uint64(len([]byte(q.Content)))), GrantExpiresAt: g.ExpiresAt}
	if v.Validate() != nil {
		t.Fatal("fixture candidate shape invalid")
	}
	return domain.EventDraft{EventID: domain.NewID("evt"), RunID: r.WorkerRunID, WorkspaceHash: r.WorkspaceHash, OccurredAt: time.Now().UTC(), Type: domain.EventScopedApprovalAttemptedV1, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: b263Payload(t, v)}
}

// Synthetic route/admission and binding digest are fixture metadata only.
// No actual parent ledger or physical effect is authorized by this test.
func b350Fresh(t *testing.T) (*b339Fixture, []domain.Event, GoalDAGNativeSelectedAskHeadV1, domain.EventDraft) {
	t.Helper()
	x := b339New(t)
	for _, d := range x.drafts(t) {
		x.append(t, d)
	}
	events, e := x.owner.Load(t.Context(), x.route.WorkerRunID)
	if e != nil {
		t.Fatal(e)
	}
	return x, events, GoalDAGNativeSelectedAskHeadV1{Sequence: 8, EventHash: events[7].EventHash}, b350Attempt(t, events, x.route)
}
func b350Transfer(t *testing.T, x *b339Fixture, head GoalDAGNativeSelectedAskHeadV1, d domain.EventDraft) *goalDAGNativeSelectedPostAskJournalV1 {
	t.Helper()
	old := x.owner
	owner, e := transferGoalDAGNativeSelectedPostAskJournalV1(t.Context(), old, head, d)
	if e != nil {
		t.Fatal("transfer", e)
	}
	t.Cleanup(func() {
		if !owner.closed {
			_, _ = owner.closeAndObserveAttemptV1(context.Background())
		}
	})
	return owner
}
func TestNativeSelectedPostAskB350ActualTransfer(t *testing.T) {
	x, events, head, d := b350Fresh(t)
	old := x.owner
	conn, root, file, wal, shm, j := old.connector, old.root, old.file, old.wal, old.shm, old.journal
	owner := b350Transfer(t, x, head, d)
	if !old.closed || old.root != nil || old.file != nil || old.wal != nil || old.shm != nil || old.journal != nil || old.connector != nil || owner.hot.connector != conn || owner.hot.root != root || owner.hot.file != file || owner.hot.wal != wal || owner.hot.shm != shm || owner.hot.journal != j || conn.physicalConnects.Load() != 1 {
		t.Fatal("physical handles or single ownership not preserved")
	}
	if _, e := old.Load(t.Context(), x.route.WorkerRunID); e == nil {
		t.Fatal("old Load reachable")
	}
	if _, e := old.AppendExactHead(t.Context(), 8, head.EventHash, d); e == nil {
		t.Fatal("old append reachable")
	}
	if _, e := old.CloseAndObserveV1(t.Context()); e == nil {
		t.Fatal("old close reachable")
	}
	if _, e := transferGoalDAGNativeSelectedPostAskJournalV1(t.Context(), old, head, d); e == nil {
		t.Fatal("old transfer reusable")
	}
	ev, e := owner.appendScopedAttemptExactHeadV1(t.Context(), head, d)
	if e != nil || ev.Seq != 9 || ev.Type != domain.EventScopedApprovalAttemptedV1 || ev.PrevHash != head.EventHash || ev.EventID != d.EventID {
		t.Fatal("actual exact9", ev.Seq, e)
	}
	got, e := owner.loadExactAttemptV1(t.Context())
	if e != nil || !reflect.DeepEqual(got[:8], events) || !reflect.DeepEqual(got[8], ev) {
		t.Fatal("hot exact evidence", e)
	}
	p, e := domain.Replay(got)
	op, held := p.UnresolvedScopedApprovalV1()
	if e != nil || !held || op != *d.OperationID || p.PendingApproval == nil || p.PendingOperation != nil || len(p.StartedOperations()) != 0 || p.LastMutationSeq != 0 {
		t.Fatal("attempt not mere unresolved fact", e)
	}
	got[0].Payload[0] = '!'
	out, e := owner.closeAndObserveAttemptV1(t.Context())
	if e != nil || !nativeSelectedBirthSameV1(out.Pin, x.born.Pin, false) || !reflect.DeepEqual(out.Events, append(cloneNativeSelectedHotEventsV1(events), ev)) || !reflect.DeepEqual(out.Attempt, ev) || conn.physicalConnects.Load() != 1 {
		t.Fatal("cold exact9", e)
	}
	if actual := b339ColdEvents(t, x.path, x.route.WorkerRunID); !reflect.DeepEqual(actual, out.Events) {
		t.Fatal("physical cold readback differs")
	}
	if _, e = owner.appendScopedAttemptExactHeadV1(t.Context(), head, d); e == nil {
		t.Fatal("closed attempt reused")
	}
	if _, e = owner.closeAndObserveAttemptV1(t.Context()); e == nil {
		t.Fatal("second close")
	}
}
func TestNativeSelectedPostAskB350FrozenCandidateAndFailure(t *testing.T) {
	for _, kind := range []string{"alternate-id", "alternate-binding", "alternate-time", "wrong-hash", "wrong-seq", "wrong-op", "wrong-turn", "wrong-grant", "wrong-role", "wrong-path", "wrong-before", "wrong-content", "wrong-footprint", "wrong-arguments", "wrong-fingerprint", "wrong-scope", "wrong-config", "wrong-event", "cancelled", "lease-lost", "copy"} {
		t.Run(kind, func(t *testing.T) {
			x, events, head, d := b350Fresh(t)
			original := d
			owner := b350Transfer(t, x, head, original)
			var body domain.ScopedApprovalAttemptedPayloadV1
			if e := json.Unmarshal(d.Payload, &body); e != nil {
				t.Fatal(e)
			}
			switch kind {
			case "alternate-id":
				d.EventID = domain.NewID("evt")
			case "alternate-binding":
				body.ExecutionBindingDigest = "sha256:" + strings.Repeat("0", 64)
			case "alternate-time":
				d.OccurredAt = time.Now().UTC()
			case "wrong-hash":
				head.EventHash = strings.Repeat("0", 64)
			case "wrong-seq":
				head.Sequence = 7
			case "wrong-op":
				op := domain.OperationID(domain.NewID("op"))
				d.OperationID = &op
			case "wrong-turn":
				turn := domain.TurnID(domain.NewID("turn"))
				d.TurnID = &turn
			case "wrong-grant":
				body.GrantDigest = "sha256:" + strings.Repeat("0", 64)
			case "wrong-role":
				body.Role = "standalone"
			case "wrong-path":
				body.PatchPath = "src/other"
			case "wrong-before":
				body.PatchBefore = "sha256:" + strings.Repeat("0", 64)
			case "wrong-content":
				body.PatchAfter = "sha256:" + strings.Repeat("0", 64)
			case "wrong-footprint":
				body.PatchBytes++
			case "wrong-arguments":
				body.ArgumentsDigest = "sha256:" + strings.Repeat("0", 64)
			case "wrong-fingerprint":
				body.Fingerprint = "sha256:" + strings.Repeat("0", 64)
			case "wrong-scope":
				body.ScopeID = "goal_other"
			case "wrong-config":
				body.ConfigFingerprint = "sha256:" + strings.Repeat("0", 64)
			case "wrong-event":
				d.Type = domain.EventApprovalGrantedScopedV1
			case "lease-lost":
				if e := x.lease.Release(); e != nil {
					t.Fatal(e)
				}
			case "copy":
				copyHolder := &goalDAGNativeSelectedPostAskJournalV1{self: owner, hot: owner.hot}
				if _, e := copyHolder.appendScopedAttemptExactHeadV1(t.Context(), head, d); e == nil {
					t.Fatal("copy admitted")
				}
				if _, e := owner.appendScopedAttemptExactHeadV1(t.Context(), head, d); e != nil {
					t.Fatal("copy poisoned genuine owner", e)
				}
				if _, e := owner.closeAndObserveAttemptV1(t.Context()); e != nil {
					t.Fatal(e)
				}
				return
			}
			d.Payload = b263Payload(t, body)
			ctx := t.Context()
			if kind == "cancelled" {
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			}
			if ev, e := owner.appendScopedAttemptExactHeadV1(ctx, head, d); e == nil || ev.Seq != 0 {
				t.Fatal("invalid/frozen alternate attempted", ev.Seq, e)
			}
			if _, e := owner.appendScopedAttemptExactHeadV1(t.Context(), GoalDAGNativeSelectedAskHeadV1{Sequence: 8, EventHash: events[7].EventHash}, original); e == nil {
				t.Fatal("failed owner rearmed")
			}
			if _, e := owner.closeAndObserveAttemptV1(t.Context()); e == nil {
				t.Fatal("unconfirmed close returned pin")
			}
			if actual := b339ColdEvents(t, x.path, x.route.WorkerRunID); !reflect.DeepEqual(actual, events) {
				t.Fatal("precommit failure advanced", len(actual))
			}
		})
	}
}
func TestNativeSelectedPostAskB350LostAckAndDuplicate(t *testing.T) {
	for _, kind := range []string{"lost_ack", "duplicate_live"} {
		t.Run(kind, func(t *testing.T) {
			x, events, head, d := b350Fresh(t)
			owner := b350Transfer(t, x, head, d)
			if kind == "lost_ack" {
				ev, e := owner.appendScopedAttemptObservedV1(t.Context(), head, d, func() error { return errors.New("synthetic lost after commit observation") })
				if e == nil || ev.Seq != 0 {
					t.Fatal("lost observation returned authority")
				}
			} else {
				if _, e := owner.appendScopedAttemptExactHeadV1(t.Context(), head, d); e != nil {
					t.Fatal(e)
				}
			}
			if _, e := owner.appendScopedAttemptExactHeadV1(t.Context(), head, d); e == nil {
				t.Fatal("duplicate admitted")
			}
			if _, e := owner.closeAndObserveAttemptV1(t.Context()); e == nil {
				t.Fatal("held close returned pin")
			}
			actual := b339ColdEvents(t, x.path, x.route.WorkerRunID)
			if len(actual) != 9 || !reflect.DeepEqual(actual[:8], events) || actual[8].Type != domain.EventScopedApprovalAttemptedV1 || actual[8].EventID != d.EventID {
				t.Fatal("original committed attempt not retained", len(actual))
			}
		})
	}
}
func TestNativeSelectedPostAskB350TransferDeniedAndPhysicalAlias(t *testing.T) {
	for _, kind := range []string{"wrong_transfer_head", "copy_old", "old_closed", "sidecar_alias", "same_head_alternate", "foreign_row"} {
		t.Run(kind, func(t *testing.T) {
			x, events, head, d := b350Fresh(t)
			old := x.owner
			if kind == "wrong_transfer_head" || kind == "copy_old" || kind == "old_closed" {
				tried := old
				if kind == "wrong_transfer_head" {
					head.EventHash = strings.Repeat("0", 64)
				}
				if kind == "copy_old" {
					tried = &GoalDAGNativeSelectedHotJournalV1{self: old}
				}
				if kind == "old_closed" {
					if _, e := old.CloseAndObserveV1(t.Context()); e != nil {
						t.Fatal(e)
					}
				}
				if owner, e := transferGoalDAGNativeSelectedPostAskJournalV1(t.Context(), tried, head, d); e == nil || owner != nil {
					t.Fatal("wrong old source transferred")
				}
				if !old.closed {
					_, _ = old.CloseAndObserveV1(t.Context())
				}
				if actual := b339ColdEvents(t, x.path, x.route.WorkerRunID); !reflect.DeepEqual(actual, events) {
					t.Fatal("transfer hold mutated")
				}
				return
			}
			owner := b350Transfer(t, x, head, d)
			switch kind {
			case "sidecar_alias":
				alias := filepath.Join(filepath.Dir(x.path), "wal-alias")
				if e := os.Link(x.path+"-wal", alias); e != nil {
					t.Fatal(e)
				}
				if _, e := owner.appendScopedAttemptExactHeadV1(t.Context(), head, d); e == nil {
					t.Fatal("WAL alias admitted")
				}
				if e := os.Remove(alias); e != nil {
					t.Fatal(e)
				}
			case "same_head_alternate":
				last := events[7]
				alt, e := domain.NewEvent(domain.EventDraft{EventID: domain.NewID("evt"), RunID: last.RunID, WorkspaceHash: last.WorkspaceHash, OccurredAt: last.OccurredAt, Type: last.Type, Payload: last.Payload, TurnID: last.TurnID, OperationID: last.OperationID}, 8, last.PrevHash)
				if e != nil {
					t.Fatal(e)
				}
				r, e := owner.hot.journal.db.ExecContext(t.Context(), "UPDATE events SET event_id=?,event_hash=? WHERE run_id=? AND seq=8 AND event_hash=?", alt.EventID, alt.EventHash, last.RunID, last.EventHash)
				if e != nil {
					t.Fatal(e)
				}
				n, e := r.RowsAffected()
				if e != nil || n != 1 {
					t.Fatal("same head alternate fixture", n, e)
				}
				if _, e := owner.appendScopedAttemptExactHeadV1(t.Context(), head, d); e == nil {
					t.Fatal("alternate original head adopted")
				}
				events[7] = alt
			case "foreign_row":
				j, e := OpenExistingReadWriteContext(t.Context(), x.path, x.born.Pin.File)
				if e != nil {
					t.Fatal(e)
				}
				_, e = j.Append(t.Context(), 0, domain.EventDraft{RunID: domain.NewRunID(), WorkspaceHash: x.route.WorkspaceHash, Type: domain.EventRunCreated, OccurredAt: time.Now().UTC(), Payload: b263Payload(t, domain.RunCreatedPayload{Task: "synthetic foreign", Workspace: "/fixture"})})
				ce := j.Close()
				if e != nil || ce != nil {
					t.Fatal(e, ce)
				}
				if _, e := owner.appendScopedAttemptExactHeadV1(t.Context(), head, d); e == nil {
					t.Fatal("foreign row adopted")
				}
			}
			if _, e := owner.closeAndObserveAttemptV1(t.Context()); e == nil {
				t.Fatal("changed physical scope confirmed")
			}
			if actual := b339ColdEvents(t, x.path, x.route.WorkerRunID); !reflect.DeepEqual(actual, events) {
				t.Fatal("held original was appended", len(actual))
			}
		})
	}
}

func TestNativeSelectedPostAskB350InvalidCandidateBeforeTransfer(t *testing.T) {
	x, events, head, d := b350Fresh(t)
	var body domain.ScopedApprovalAttemptedPayloadV1
	if e := json.Unmarshal(d.Payload, &body); e != nil {
		t.Fatal(e)
	}
	body.ArgumentsDigest = "sha256:" + strings.Repeat("0", 64)
	d.Payload = b263Payload(t, body)
	old := x.owner
	connector := old.connector
	if owner, e := transferGoalDAGNativeSelectedPostAskJournalV1(t.Context(), old, head, d); e == nil || owner != nil {
		t.Fatal("invalid candidate moved live owner")
	}
	if old.closed || old.connector != connector || !old.held {
		t.Fatal("failed transfer dropped or rearmed original connection")
	}
	if _, e := old.CloseAndObserveV1(t.Context()); e == nil {
		t.Fatal("held original returned confirmed pin")
	}
	if actual := b339ColdEvents(t, x.path, x.route.WorkerRunID); !reflect.DeepEqual(actual, events) {
		t.Fatal("failed candidate appended", len(actual))
	}
}

func TestNativeSelectedPostAskB350ConcurrentTransferOneWinner(t *testing.T) {
	x, events, head, d := b350Fresh(t)
	type result struct {
		owner *goalDAGNativeSelectedPostAskJournalV1
		err   error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			o, e := transferGoalDAGNativeSelectedPostAskJournalV1(t.Context(), x.owner, head, d)
			results <- result{o, e}
		}()
	}
	wg.Wait()
	close(results)
	var winner *goalDAGNativeSelectedPostAskJournalV1
	for r := range results {
		if r.err == nil {
			if winner != nil || r.owner == nil {
				t.Fatal("multiple/empty transfer winner")
			}
			winner = r.owner
		} else if r.owner != nil {
			t.Fatal("failed transfer returned owner")
		}
	}
	if winner == nil {
		t.Fatal("no transfer winner")
	}
	t.Cleanup(func() {
		if !winner.closed {
			_, _ = winner.closeAndObserveAttemptV1(context.Background())
		}
	})
	ev, e := winner.appendScopedAttemptExactHeadV1(t.Context(), head, d)
	if e != nil {
		t.Fatal(e)
	}
	observed, e := winner.closeAndObserveAttemptV1(t.Context())
	if e != nil || !reflect.DeepEqual(observed.Events, append(cloneNativeSelectedHotEventsV1(events), ev)) {
		t.Fatal("one winner exact9", e)
	}
}

// Real expiry crossing after the original nine facts are committed and the
// sole connection has closed. Lease is still physically held; no time mock.
func TestNativeSelectedPostAskB350ExpiryDuringClose(t *testing.T) {
	dir, _ := b274Dir(t)
	lp := filepath.Join(dir, "workspace.lock")
	f, e := os.OpenFile(lp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	li := b339Pin(t, lp)
	lease, e := lock.AcquireExistingPinned(lp, li)
	if e != nil {
		t.Fatal(e)
	}
	x := &b339Fixture{path: filepath.Join(dir, "runs.db"), lockPath: lp, lease: lease, lockPin: li}
	t.Cleanup(func() {
		if x.owner != nil && !x.owner.closed {
			_ = x.owner.Close()
		}
		_ = lease.Release()
	})
	pin, e := InitializeGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, b339Pin(t, dir))
	if e != nil {
		t.Fatal(e)
	}
	drafts, r := b263Drafts(t)
	expiry := time.Now().UTC().Add(8 * time.Second)
	r.NativeSelectedScope.ExpiresAt = expiry
	r.NativeSelectedScope.Grant.ExpiresAt = expiry
	var first map[string]json.RawMessage
	if e = json.Unmarshal(drafts[0].Payload, &first); e != nil {
		t.Fatal(e)
	}
	first[domain.GoalDAGPermissionRouteFieldV1] = b263Payload(t, r)
	drafts[0].Payload = b263Payload(t, first)
	ev1, e := domain.NewEvent(drafts[0], 1, domain.GenesisHash)
	if e != nil {
		t.Fatal(e)
	}
	var second map[string]json.RawMessage
	if e = json.Unmarshal(drafts[1].Payload, &second); e != nil {
		t.Fatal(e)
	}
	var admission domain.GoalDAGPermissionAdmissionV1
	if e = json.Unmarshal(second[domain.GoalDAGPermissionAdmissionFieldV1], &admission); e != nil {
		t.Fatal(e)
	}
	rd, e := r.Digest()
	if e != nil {
		t.Fatal(e)
	}
	admission.RouteDigest = rd
	admission.CreationEventHash = "sha256:" + ev1.EventHash
	g := r.NativeSelectedScope.Grant
	admission.ScopedGrant = &g
	second[domain.GoalDAGPermissionAdmissionFieldV1] = b263Payload(t, admission)
	drafts[1].Payload = b263Payload(t, second)
	x.route = r
	x.born, e = AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), x.path, pin, drafts, r)
	if e != nil {
		t.Fatal(e)
	}
	var phase *goalDAGNativeSelectedPostAskJournalV1
	crossed := false
	checkLease := func(ctx context.Context) error {
		if phase != nil && phase.closed && !crossed {
			crossed = true
			wait := time.NewTimer(max(0, time.Until(expiry.Add(10*time.Millisecond))))
			defer wait.Stop()
			select {
			case <-wait.C:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return x.requireLease(ctx)
	}
	x.owner, e = OpenGoalDAGNativeSelectedHotJournalV1(t.Context(), x.path, x.born.Pin, x.born.Events, r, checkLease)
	if e != nil {
		t.Fatal(e)
	}
	for _, d := range x.drafts(t) {
		x.append(t, d)
	}
	events, e := x.owner.Load(t.Context(), r.WorkerRunID)
	if e != nil {
		t.Fatal(e)
	}
	d := b350Attempt(t, events, r)
	head := GoalDAGNativeSelectedAskHeadV1{Sequence: 8, EventHash: events[7].EventHash}
	phase = b350Transfer(t, x, head, d)
	ev, e := phase.appendScopedAttemptExactHeadV1(t.Context(), head, d)
	if e != nil {
		t.Fatal(e)
	}
	if !time.Now().Before(expiry) {
		t.Fatal("fixture expired before close")
	}
	result, e := phase.closeAndObserveAttemptV1(t.Context())
	if e == nil || result.Pin.File != nil || len(result.Events) != 0 || !crossed || time.Now().Before(expiry) {
		t.Fatalf("live handoff confirmed after expiry: confirmed=%t crossed=%t err=%v", result.Pin.File != nil, crossed, e)
	}
	if actual := b339ColdEvents(t, x.path, r.WorkerRunID); !reflect.DeepEqual(actual, append(cloneNativeSelectedHotEventsV1(events), ev)) {
		t.Fatal("expired facts modified")
	}
	// Current-only cold fact reader cannot return a current observation
	// even though separate historical evidence proves original9 still exists.
	current, e := nativeSelectedBirthObserveV1(x.path, true)
	if e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(x.path)
	if e != nil {
		t.Fatal(e)
	}
	if e = x.lease.Release(); e != nil {
		t.Fatal(e)
	}
	frozen := append(cloneNativeSelectedHotEventsV1(events), ev)
	cold, e := ReadColdGoalDAGNativeSelectedAttemptV1(t.Context(), x.path, x.born.Pin, current, x.born.Events, r, frozen)
	if e == nil || cold.Pin.File != nil || len(cold.Events) != 0 {
		t.Fatal("expired factual current read confirmed")
	}
	after, e := os.ReadFile(x.path)
	if e != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("expired read mutated", e)
	}
	if _, e = phase.appendScopedAttemptExactHeadV1(t.Context(), head, d); e == nil {
		t.Fatal("expired owner rearmed")
	}
}

func TestNativeSelectedPostAskB354ColdAfterOriginalRelease(t *testing.T) {
	x, prefix, head, d := b350Fresh(t)
	old := x.owner
	conn := old.connector
	owner, e := TransferGoalDAGNativeSelectedPostAskJournalV1(t.Context(), old, head, d)
	if e != nil || owner.hot.connector != conn || !old.closed {
		t.Fatal("same original transferred owner", e)
	}
	t.Cleanup(func() {
		if !owner.closed {
			_, _ = owner.CloseAndObserveAttemptV1(context.Background())
		}
	})
	ev, e := owner.AppendScopedAttemptExactHeadV1(t.Context(), head, d)
	if e != nil {
		t.Fatal(e)
	}
	expected := append(cloneNativeSelectedHotEventsV1(prefix), ev)
	live, e := owner.LoadExactAttemptV1(t.Context())
	if e != nil || !reflect.DeepEqual(live, expected) {
		t.Fatal("live exact9", e)
	}
	closed, e := owner.CloseAndObserveAttemptV1(t.Context())
	if e != nil || !reflect.DeepEqual(closed.Events, expected) || conn.physicalConnects.Load() != 1 {
		t.Fatal("original close", e)
	}
	if e = x.lease.Release(); e != nil {
		t.Fatal(e)
	}
	if e = x.lease.RequireExistingPinned(x.lockPath, x.lockPin); e == nil {
		t.Fatal("original lease still active")
	}
	before, e := os.ReadFile(x.path)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := nativeSelectedBirthObserveV1(x.path, true)
	if e != nil {
		t.Fatal(e)
	}
	if actual := b339ColdEvents(t, x.path, x.route.WorkerRunID); !reflect.DeepEqual(actual, expected) {
		t.Fatal("original physical9 not present")
	}
	got, e := ReadColdGoalDAGNativeSelectedAttemptV1(t.Context(), x.path, x.born.Pin, closed.Pin, x.born.Events, x.route, expected)
	if e != nil || !reflect.DeepEqual(got.Events, expected) || !reflect.DeepEqual(got.Attempt, ev) || !nativeSelectedBirthSameV1(got.Pin, pin, true) {
		t.Fatal("immutable exact9 after original lease release", e)
	}
	got.Events[0].Payload[0] = '!'
	got.Attempt.Payload[0] = '!'
	again, e := ReadColdGoalDAGNativeSelectedAttemptV1(t.Context(), x.path, x.born.Pin, closed.Pin, x.born.Events, x.route, expected)
	if e != nil || !reflect.DeepEqual(again.Events, expected) {
		t.Fatal("fact observation aliases caller", e)
	}
	for _, kind := range []string{"old-pin", "wrong-pair", "wrong-route", "short", "wrong-head", "alternate-head", "wrong-path", "cancelled", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			original, current, pair, route, want, path, ctx := x.born.Pin, closed.Pin, x.born.Events, x.route, cloneNativeSelectedHotEventsV1(expected), x.path, t.Context()
			switch kind {
			case "old-pin":
				current = original
			case "wrong-pair":
				pair[1] = cloneNativeSelectedHotEventV1(pair[1])
				pair[1].EventID = domain.NewID("evt")
			case "wrong-route":
				route.WorkerRunID = domain.NewRunID()
			case "short":
				want = want[:8]
			case "wrong-head":
				want[8].EventHash = strings.Repeat("0", 64)
			case "alternate-head":
				a := want[8]
				a.EventID = domain.NewID("evt")
				alt, e := domain.NewEvent(domain.EventDraft{EventID: a.EventID, RunID: a.RunID, WorkspaceHash: a.WorkspaceHash, OccurredAt: a.OccurredAt, Type: a.Type, TurnID: a.TurnID, OperationID: a.OperationID, Payload: a.Payload}, 9, a.PrevHash)
				if e != nil {
					t.Fatal(e)
				}
				want[8] = alt
			case "wrong-path":
				path = filepath.Join(filepath.Dir(path), "other.db")
			case "oversized":
				want[4].Payload = make(json.RawMessage, builderTeamMaxEventPayloadV1+1)

			case "cancelled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			}
			o, e := ReadColdGoalDAGNativeSelectedAttemptV1(ctx, path, original, current, pair, route, want)
			if e == nil || o.Pin.File != nil || len(o.Events) != 0 {
				t.Fatalf("invalid cold evidence confirmed: %s %v", kind, e)
			}
		})
	}
	after, e := os.ReadFile(x.path)
	if e != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("cold observation changed DB", e)
	}
	ap, e := nativeSelectedBirthObserveV1(x.path, true)
	if e != nil || !nativeSelectedBirthSameV1(pin, ap, true) {
		t.Fatal("cold observation changed inode/mode/mtime", e)
	}
	// Deliberate fixture-side alias creation changes directory metadata;
	// separately compare the unchanged namespace and DB while it exists.
	alias := x.path + "-wal"
	f, e := os.OpenFile(alias, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = os.Remove(alias) })
	di, e := os.Stat(filepath.Dir(x.path))
	if e != nil {
		t.Fatal(e)
	}
	ai, e := os.Stat(alias)
	if e != nil {
		t.Fatal(e)
	}
	denied, e := ReadColdGoalDAGNativeSelectedAttemptV1(t.Context(), x.path, x.born.Pin, closed.Pin, x.born.Events, x.route, expected)
	if e == nil || denied.Pin.File != nil || len(denied.Events) != 0 {
		t.Fatal("cold sidecar accepted")
	}
	d2, e := os.Stat(filepath.Dir(x.path))
	if e != nil || !os.SameFile(di, d2) || !di.ModTime().Equal(d2.ModTime()) {
		t.Fatal("sidecar denial changed dir", e)
	}
	a2, e := os.Stat(alias)
	if e != nil || !os.SameFile(ai, a2) || !ai.ModTime().Equal(a2.ModTime()) || ai.Size() != a2.Size() {
		t.Fatal("sidecar denial changed file", e)
	}
	aliased, e := os.ReadFile(x.path)
	if e != nil || !reflect.DeepEqual(before, aliased) {
		t.Fatal("sidecar denial changed DB", e)
	}
	if _, e = TransferGoalDAGNativeSelectedPostAskJournalV1(t.Context(), old, head, d); e == nil {
		t.Fatal("closed source reopened")
	}
	if _, e = owner.AppendScopedAttemptExactHeadV1(t.Context(), head, d); e == nil {
		t.Fatal("closed holder rearmed")
	}
}

func TestNativeSelectedPostAskB354ColdExtraRow(t *testing.T) {
	x, _, head, d := b350Fresh(t)
	owner := b350Transfer(t, x, head, d)
	if _, e := owner.AppendScopedAttemptExactHeadV1(t.Context(), head, d); e != nil {
		t.Fatal(e)
	}
	closed, e := owner.CloseAndObserveAttemptV1(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	if e = x.lease.Release(); e != nil {
		t.Fatal(e)
	}
	j, e := OpenExistingReadWriteContext(t.Context(), x.path, closed.Pin.File)
	if e != nil {
		t.Fatal(e)
	}
	_, e = j.Append(t.Context(), 0, domain.EventDraft{RunID: domain.NewRunID(), WorkspaceHash: x.route.WorkspaceHash, Type: domain.EventRunCreated, OccurredAt: time.Now().UTC(), Payload: b263Payload(t, domain.RunCreatedPayload{Task: "synthetic foreign", Workspace: "/fixture"})})
	ce := j.Close()
	if e != nil || ce != nil {
		t.Fatal(e, ce)
	}
	current, e := nativeSelectedBirthObserveV1(x.path, true)
	if e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(x.path)
	if e != nil {
		t.Fatal(e)
	}
	out, e := ReadColdGoalDAGNativeSelectedAttemptV1(t.Context(), x.path, x.born.Pin, current, x.born.Events, x.route, closed.Events)
	if e == nil || out.Pin.File != nil || len(out.Events) != 0 {
		t.Fatal("extra physical row accepted using repinned DB")
	}
	after, e := os.ReadFile(x.path)
	if e != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("extra row denial wrote DB", e)
	}
}
