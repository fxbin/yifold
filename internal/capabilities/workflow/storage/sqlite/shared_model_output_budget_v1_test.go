//go:build darwin || linux

package sqlite

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type b185Member struct {
	p       contract.SharedModelOutputParticipantV1
	path    string
	pin     os.FileInfo
	attempt domain.AttemptID
	turn    domain.TurnID
	head    domain.Event
}
type b185Fixture struct {
	root, path, parent string
	owner              os.FileInfo
	review             contract.SharedModelOutputBudgetReviewV1
	members            []b185Member
}

func b185Digest(c string) string { return "sha256:" + strings.Repeat(c, 64) }
func b185New(t *testing.T) b185Fixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parentDir := filepath.Join(root, "parent")
	if err = os.Mkdir(parentDir, 0700); err != nil {
		t.Fatal(err)
	}
	owner, err := os.Lstat(parentDir)
	if err != nil {
		t.Fatal(err)
	}
	f := b185Fixture{root: root, parent: domain.NewID("task"), owner: owner}
	f.review = contract.SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: b185Digest("a"), ReviewedPlanDigest: b185Digest("b"), GrantDigest: b185Digest("c"), TotalOutput: 64, ReviewerReserve: 16, AllowDownsize: true}
	for i := 0; i < 5; i++ {
		role := contract.SharedModelOutputWorkerV1
		if i == 3 {
			role = contract.SharedModelOutputReviewerV1
		}
		p := contract.SharedModelOutputParticipantV1{ID: b185Digest(string(rune('1' + i))), Role: role, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), WorkspaceHash: b185Digest("a"), PhysicalScopeDigest: b185Digest(string(rune('a' + i))), ConfigFingerprint: b185Digest("f"), MaxRequestOutput: 32, MinRequestOutput: 1}
		m := b185Member{p: p, path: filepath.Join(root, string(rune('A'+i)), "runs.db"), attempt: domain.NewAttemptID(), turn: domain.NewTurnID()}
		j, err := journalsqlite.Open(m.path)
		if err != nil {
			t.Fatal(err)
		}
		add := func(d domain.EventDraft) {
			d.RunID = p.RunID
			d.WorkspaceHash = p.WorkspaceHash
			m.head, err = j.Append(t.Context(), m.head.Seq, d)
			if err != nil {
				t.Fatal(err)
			}
		}
		body, _ := json.Marshal(map[string]string{"task": "isolated synthetic budget evidence", "workspace": "/synthetic/isolated", "session_id": domain.NewID("session"), "config_fingerprint": p.ConfigFingerprint})
		add(domain.EventDraft{Type: domain.EventRunCreated, EventID: p.CreationEventID, Payload: body})
		add(domain.EventDraft{Type: domain.EventRunStarted})
		add(domain.EventDraft{Type: domain.EventTurnOpened, TurnID: &m.turn, Payload: json.RawMessage(`{"turn":1}`)})
		add(domain.EventDraft{Type: domain.EventModelRequestStarted, TurnID: &m.turn, AttemptID: &m.attempt, Payload: json.RawMessage(`{"provider":"synthetic","model":"offline"}`)})
		if err = j.Close(); err != nil {
			t.Fatal(err)
		}
		if err = os.Chmod(m.path, 0600); err != nil {
			t.Fatal(err)
		}
		m.pin, err = os.Lstat(m.path)
		if err != nil {
			t.Fatal(err)
		}
		f.members = append(f.members, m)
		f.review.Participants = append(f.review.Participants, p)
	}
	name, err := SharedModelOutputLedgerFilenameV1(f.parent, f.review.OwnerScopeDigest)
	if err != nil {
		t.Fatal(err)
	}
	f.path = filepath.Join(parentDir, name)
	return f
}
func b185Hash(path string) (string, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return "", e
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}
func (f *b185Fixture) sources(ctx context.Context) ([]SharedModelOutputLedgerSourceV1, error) {
	out := make([]SharedModelOutputLedgerSourceV1, 0, len(f.members))
	for _, m := range f.members {
		b, err := b185Hash(m.path)
		if err != nil {
			return nil, err
		}
		j, err := journalsqlite.OpenBuilderJoinColdV1(ctx, m.path, m.pin)
		if err != nil {
			return nil, err
		}
		ev, err := j.Load(ctx, m.p.RunID)
		err = errors.Join(err, j.Close())
		if err != nil {
			return nil, err
		}
		a, err := os.Lstat(m.path)
		if err != nil {
			return nil, err
		}
		h, err := b185Hash(m.path)
		if err != nil || b != h || !os.SameFile(m.pin, a) || a.Mode() != m.pin.Mode() || !a.ModTime().Equal(m.pin.ModTime()) || a.Size() != m.pin.Size() {
			return nil, contract.ErrSharedModelOutputConflictV1
		}
		out = append(out, SharedModelOutputLedgerSourceV1{ParticipantID: m.p.ID, PhysicalScopeDigest: m.p.PhysicalScopeDigest, State: SharedModelOutputLedgerSourcePresentV1, Events: ev})
	}
	return out, nil
}
func (f *b185Fixture) finish(t *testing.T, i int, typ domain.EventType, raw string) {
	t.Helper()
	m := &f.members[i]
	j, err := journalsqlite.Open(m.path)
	if err != nil {
		t.Fatal(err)
	}
	m.head, err = j.AppendExactHead(t.Context(), m.head.Seq, m.head.EventHash, domain.EventDraft{RunID: m.p.RunID, WorkspaceHash: m.p.WorkspaceHash, Type: typ, TurnID: &m.turn, AttemptID: &m.attempt, Payload: json.RawMessage(raw)})
	err = errors.Join(err, j.Close())
	if err != nil {
		t.Fatal(err)
	}
	m.pin, err = os.Lstat(m.path)
	if err != nil {
		t.Fatal(err)
	}
}
func (f *b185Fixture) initial(t *testing.T) (SharedModelOutputLedgerPinV1, contract.SharedModelOutputBudgetHeadV1) {
	t.Helper()
	ctx := t.Context()
	pin, head, err := CreateSharedModelOutputLedgerV1(ctx, f.path, f.owner, f.parent, f.review, f.sources)
	if err != nil {
		t.Fatal(err)
	}
	e, err := ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources, f.members[0].p.ID, 32)
	if err != nil || !e.Confirmed || e.Attempted.ReservedOutput != 32 {
		t.Fatal(e, err)
	}
	f.finish(t, 0, domain.EventModelResponseFinished, `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":24,"total_tokens":25}}`)
	e, err = SettleSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, e.Head, f.sources, f.members[0].attempt)
	if err != nil || !e.Confirmed || e.Attempted.ActualOutput != 24 {
		t.Fatal(e, err)
	}
	return pin, e.Head
}
func TestB185SharedOutputLedgerNativeCAS(t *testing.T) {
	f := b185New(t)
	pin, head := f.initial(t)
	ctx := t.Context()
	type result struct {
		i   int
		r   SharedModelOutputLedgerReceiptV1
		err error
	}
	ready := make(chan struct{}, 2)
	goNow := make(chan struct{})
	ch := make(chan result, 2)
	var wg sync.WaitGroup
	for _, i := range []int{1, 2} {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ready <- struct{}{}
			<-goNow
			r, e := ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources, f.members[i].p.ID, 16)
			ch <- result{i, r, e}
		}(i)
	}
	<-ready
	<-ready
	close(goNow)
	wg.Wait()
	a, b := <-ch, <-ch
	win, lose := a, b
	if win.r.Attempted.EventHash == "" {
		win, lose = b, a
	}
	if win.r.Attempted.EventHash == "" || win.r.Attempted.ReservedOutput != 16 || lose.err == nil || lose.r.Attempted.EventHash != "" {
		t.Fatal("exact one real SQLite CAS", win, lose)
	}
	newHead := contract.SharedModelOutputBudgetHeadV1{Sequence: win.r.Attempted.Sequence, Hash: win.r.Attempted.EventHash}
	cold, err := ReadSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, newHead, f.sources)
	if err != nil || len(cold.Events) != 3 || cold.Snapshot.WorkerAvailable != 8 {
		t.Fatal(cold, err)
	}
	if _, err = ReadSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources); err == nil {
		t.Fatal("stale head")
	}
	next, err := ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, newHead, f.sources, f.members[lose.i].p.ID, 16)
	if err != nil || !next.Confirmed || next.Attempted.ReservedOutput != 8 {
		t.Fatal(next, err)
	}
	rev, err := ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, next.Head, f.sources, f.members[3].p.ID, 16)
	if err != nil || !rev.Confirmed || rev.Attempted.ReservedOutput != 16 {
		t.Fatal(rev, err)
	}
	head = rev.Head
	before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
	if _, err = SettleSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources, f.members[win.i].attempt); !errors.Is(err, contract.ErrSharedModelOutputUnknownUsageV1) {
		t.Fatal("unclosed usage refunded", err)
	}
	f.finish(t, lose.i, domain.EventModelRequestFailed, `{"error":"synthetic unknown"}`)
	if _, err = SettleSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources, f.members[lose.i].attempt); !errors.Is(err, contract.ErrSharedModelOutputUnknownUsageV1) {
		t.Fatal("failed usage refunded", err)
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
		t.Fatal("unknown changed parent store")
	}
	f.finish(t, win.i, domain.EventModelResponseFinished, `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":12,"total_tokens":13}}`)
	settled, err := SettleSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources, f.members[win.i].attempt)
	if err != nil || !settled.Confirmed || settled.Attempted.ActualOutput != 12 {
		t.Fatal(settled, err)
	}
	cold, err = ReadSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, settled.Head, f.sources)
	if err != nil || cold.Snapshot.WorkerCharged != 44 || cold.Snapshot.ReviewerCharged != 16 || cold.Snapshot.WorkerAvailable != 4 {
		t.Fatal(cold, err)
	}
	f.finish(t, 3, domain.EventModelResponseFinished, `{"text":"done","usage":{"prompt_tokens":1,"completion_tokens":17,"total_tokens":18}}`)
	breach, err := SettleSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, settled.Head, f.sources, f.members[3].attempt)
	if err != nil || !breach.Confirmed || breach.Attempted.Kind != contract.SharedModelOutputBreachV1 {
		t.Fatal(breach, err)
	}
	cold, err = ReadSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, breach.Head, f.sources)
	if err != nil || !cold.Snapshot.Breached || cold.Snapshot.WorkerAvailable != 0 || cold.Snapshot.ReviewerAvailable != 0 {
		t.Fatal(cold, err)
	}
	if _, err = ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, breach.Head, f.sources, f.members[4].p.ID, 1); !errors.Is(err, contract.ErrSharedModelOutputExhaustedV1) {
		t.Fatal("breach did not hold", err)
	}
}

func TestB185SharedOutputLedgerAckLossAndNoRollover(t *testing.T) {
	f := b185New(t)
	pin, head := f.initial(t)
	ctx := t.Context()
	r, err := appendSharedOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources, func(events []contract.SharedModelOutputBudgetEventV1, sources []contract.SharedModelOutputRunSourceV1) (contract.SharedModelOutputBudgetEventV1, error) {
		return contract.ReserveSharedModelOutputV1(f.review, events, head, sources, f.members[1].p.ID, 16)
	}, func() error { return errors.New("synthetic lost acknowledgement after durable commit") })
	if !errors.Is(err, ErrSharedModelOutputLedgerUnconfirmedV1) || r.Confirmed || r.Attempted.ReservedOutput != 16 || r.Head.Hash != "" {
		t.Fatal("original unknown commit identity missing", r, err)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
	if _, err = ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources, f.members[1].p.ID, 16); err == nil {
		t.Fatal("old head replayed")
	}
	observed := contract.SharedModelOutputBudgetHeadV1{Sequence: r.Attempted.Sequence, Hash: r.Attempted.EventHash}
	cold, err := ReadSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, observed, f.sources)
	if err != nil || len(cold.Events) != 3 || cold.Snapshot.WorkerCharged != 40 || cold.Snapshot.PendingReservations != 1 {
		t.Fatal(cold, err)
	}
	if _, err = ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, observed, f.sources, f.members[1].p.ID, 16); err == nil {
		t.Fatal("cold history replayed original reservation")
	}
	changed := f.review
	changed.GrantDigest = b185Digest("e")
	changed.ReviewedPlanDigest = b185Digest("d")
	changed.TotalOutput = 128
	name, err := SharedModelOutputLedgerFilenameV1(f.parent, changed.OwnerScopeDigest)
	if err != nil || filepath.Base(f.path) != name {
		t.Fatal("review change minted alternate ledger path", name, err)
	}
	if _, _, err = CreateSharedModelOutputLedgerV1(ctx, f.path, f.owner, f.parent, changed, f.sources); err == nil {
		t.Fatal("reissued incomplete original parent")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
		t.Fatal("read/denied replay/reissue changed parent bytes")
	}
}

func TestB185SharedOutputLedgerPinsSchemaAndSourceCoverage(t *testing.T) {
	for _, variant := range []string{"wrong pin", "wrong parent", "wrong owner", "wrong review", "missing member", "duplicate member", "wrong physical member", "absent reserved source", "source malformed", "hardlink", "wrong mode", "sidecar", "extra trigger"} {
		t.Run(variant, func(t *testing.T) {
			f := b185New(t)
			pin, head := f.initial(t)
			ctx := t.Context()
			reader := SharedModelOutputLedgerSourceReaderV1(f.sources)
			parent, review := f.parent, f.review
			switch variant {
			case "wrong pin":
				pin.Inode++
			case "wrong parent":
				parent = domain.NewID("task")
			case "wrong owner":
				review.OwnerScopeDigest = b185Digest("d")
			case "wrong review":
				review.GrantDigest = b185Digest("e")
			case "missing member", "duplicate member", "wrong physical member", "absent reserved source", "source malformed":
				reader = func(ctx context.Context) ([]SharedModelOutputLedgerSourceV1, error) {
					s, e := f.sources(ctx)
					if e != nil {
						return nil, e
					}
					switch variant {
					case "missing member":
						s = s[:len(s)-1]
					case "duplicate member":
						s[4] = s[0]
					case "wrong physical member":
						s[4].PhysicalScopeDigest = b185Digest("9")
					case "absent reserved source":
						s[0].State = SharedModelOutputLedgerSourceNotCreatedV1
						s[0].Events = nil
					case "source malformed":
						s[0].Events[4].EventHash = strings.Repeat("e", 64)
					}
					return s, nil
				}
			case "hardlink":
				if err := os.Link(f.path, f.path+".alias"); err != nil {
					t.Fatal(err)
				}
			case "wrong mode":
				if err := os.Chmod(f.path, 0644); err != nil {
					t.Fatal(err)
				}
			case "sidecar":
				if err := os.WriteFile(f.path+"-journal", []byte("isolated crash marker"), 0600); err != nil {
					t.Fatal(err)
				}
			case "extra trigger":
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: f.path}, "CREATE TRIGGER wrong AFTER INSERT ON shared_output_event_v1 BEGIN SELECT 1; END")
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
			if _, err := ReadSharedModelOutputLedgerV1(ctx, f.path, pin, parent, review, head, reader); err == nil {
				t.Fatal("invalid original accepted")
			}
			if r, err := ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, parent, review, head, reader, f.members[1].p.ID, 16); err == nil || r.Attempted.EventHash != "" {
				t.Fatal("invalid original reached write", r, err)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
				t.Fatal("invalid preflight touched parent store")
			}
		})
	}
}

func TestB185SharedOutputLedgerNoDownsizeAndPositiveColdOnly(t *testing.T) {
	f := b185New(t)
	f.review.AllowDownsize = false
	pin, head := f.initial(t)
	ctx := t.Context()
	r, err := ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources, f.members[1].p.ID, 16)
	if err != nil || !r.Confirmed {
		t.Fatal(r, err)
	}
	head = r.Head
	before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
	if _, err = ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources, f.members[2].p.ID, 16); !errors.Is(err, contract.ErrSharedModelOutputExhaustedV1) {
		t.Fatal("implicit downsizing", err)
	}
	f.finish(t, 1, domain.EventModelResponseFinished, `{"text":"done","usage_estimated":true,"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`)
	if _, err = SettleSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources, f.members[1].attempt); !errors.Is(err, contract.ErrSharedModelOutputUnknownUsageV1) {
		t.Fatal("estimated source credited", err)
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
		t.Fatal("invalid requests mutated parent store")
	}
	rev, err := ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources, f.members[3].p.ID, 16)
	if err != nil || !rev.Confirmed || rev.Attempted.ReservedOutput != 16 {
		t.Fatal("protected floor after unknown member", rev, err)
	}
}

func TestB185SharedOutputLedgerFreshSourceTxnRollback(t *testing.T) {
	for _, failAt := range []int{4, 5} {
		t.Run(map[int]string{4: "inside prior replay", 5: "after insert before commit"}[failAt], func(t *testing.T) {
			f := b185New(t)
			pin, head := f.initial(t)
			ctx := t.Context()
			before, err := b185Hash(f.path)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			reader := func(ctx context.Context) ([]SharedModelOutputLedgerSourceV1, error) {
				calls++
				s, e := f.sources(ctx)
				if e != nil {
					return nil, e
				}
				if calls == failAt {
					s[1].PhysicalScopeDigest = b185Digest("9")
				}
				return s, nil
			}
			r, err := ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, reader, f.members[1].p.ID, 16)
			if err == nil || calls != failAt || r.Attempted.EventHash != "" || r.Confirmed {
				t.Fatal("source drift not rejected before commit", calls, r, err)
			}
			after, err := b185Hash(f.path)
			if err != nil || after != before {
				t.Fatal("rolled back durable bytes changed", before, after, err)
			}
			if err = workerDecisionHandoffNoSidecarsV1(f.path); err != nil {
				t.Fatal("rollback sidecar", err)
			}
			cold, err := ReadSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources)
			if err != nil || len(cold.Events) != 2 || cold.Snapshot.WorkerCharged != 24 {
				t.Fatal(cold, err)
			}
		})
	}
}

func TestB185SharedOutputLedgerWrongOriginalOwnerAndReplacement(t *testing.T) {
	f := b185New(t)
	ctx := t.Context()
	wrong, err := os.Lstat(f.root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = CreateSharedModelOutputLedgerV1(ctx, f.path, wrong, f.parent, f.review, f.sources); err == nil {
		t.Fatal("wrong original owner directory allowed issuance")
	}
	if _, err = os.Lstat(f.path); !os.IsNotExist(err) {
		t.Fatal("wrong owner touched slot", err)
	}
	pin, head := f.initial(t)
	raw, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	original := f.path + ".original"
	if err = os.Rename(f.path, original); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(f.path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
	if _, err = ReadSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources); err == nil {
		t.Fatal("same bytes new inode accepted")
	}
	if _, err = ReserveSharedModelOutputLedgerV1(ctx, f.path, pin, f.parent, f.review, head, f.sources, f.members[1].p.ID, 16); err == nil {
		t.Fatal("replacement reached writer")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
		t.Fatal("replacement rejection changed bytes")
	}
}
