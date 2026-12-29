//go:build darwin || linux

// One original selected hot Journal, exactly one bounded first Ask history.
// This adapter authenticates physical facts, not App ownership or permission.
package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	modernsqlite "modernc.org/sqlite"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

var ErrGoalDAGNativeSelectedHotJournalHoldV1 = errors.New("original selected hot Journal unconfirmed; no retry")

// The original child lease is held by the private App owner for the complete
// lifetime of this adapter. The callback only rechecks that already-held
// physical lease; it never grants a Run or returns an authorization.
type GoalDAGNativeSelectedHotJournalV1 struct {
	self           *GoalDAGNativeSelectedHotJournalV1
	mu             sync.Mutex
	path, dir      string
	original       GoalDAGNativeSelectedBirthPinV1
	route          domain.GoalDAGPermissionRouteV1
	requireLease   func(context.Context) error
	root           *os.Root
	file, wal, shm *os.File
	walPin, shmPin os.FileInfo
	journal        *Journal
	connector      *legacyFamilySingleConnectorV1
	events         []domain.Event
	closed, held   bool
}

func cloneNativeSelectedHotEventV1(e domain.Event) domain.Event {
	e.Payload = append(json.RawMessage(nil), e.Payload...)
	if e.TurnID != nil {
		x := *e.TurnID
		e.TurnID = &x
	}
	if e.OperationID != nil {
		x := *e.OperationID
		e.OperationID = &x
	}
	if e.AttemptID != nil {
		x := *e.AttemptID
		e.AttemptID = &x
	}
	return e
}
func cloneNativeSelectedHotEventsV1(in []domain.Event) []domain.Event {
	out := make([]domain.Event, len(in))
	for i, e := range in {
		out[i] = cloneNativeSelectedHotEventV1(e)
	}
	return out
}
func nativeSelectedHotNamesV1(root *os.Root) error {
	d, e := root.Open(".")
	if e != nil {
		return e
	}
	rows, re := d.ReadDir(4097)
	ce := d.Close()
	if ce != nil || re != nil && !errors.Is(re, io.EOF) || len(rows) > 4096 {
		return errors.Join(ErrConflict, re, ce)
	}
	seen := map[string]bool{}
	for _, row := range rows {
		for _, name := range []string{"runs.db", "runs.db-wal", "runs.db-shm", "runs.db-journal"} {
			if strings.EqualFold(row.Name(), name) {
				if row.Name() != name || name == "runs.db-journal" || seen[name] {
					return ErrConflict
				}
				seen[name] = true
			}
		}
	}
	if !seen["runs.db"] || !seen["runs.db-wal"] || !seen["runs.db-shm"] {
		return ErrConflict
	}
	return nil
}
func nativeSelectedHotSideV1(root *os.Root, name string, fd *os.File, expected os.FileInfo, shm bool) bool {
	if fd == nil || expected == nil {
		return false
	}
	actual, e := fd.Stat()
	if e != nil || actual == nil || actual.Mode() != 0600 || !os.SameFile(actual, expected) || !verifiedProcedureMarkerOwnerV1(fd, actual) || shm && actual.Size() != 32768 {
		return false
	}
	current, e := root.Lstat(name)
	return e == nil && current.Mode() == actual.Mode() && os.SameFile(actual, current) && current.Size() == actual.Size()
}
func (h *GoalDAGNativeSelectedHotJournalV1) physical(ctx context.Context) error {
	if h == nil || h.self != h || h.closed || h.held || ctx == nil || ctx.Err() != nil || h.requireLease == nil || h.requireLease(ctx) != nil || h.route.NativeSelectedScope == nil || !time.Now().Before(h.route.NativeSelectedScope.ExpiresAt) || h.root == nil || h.file == nil || h.journal == nil || h.connector == nil || h.connector.physicalConnects.Load() != 1 {
		return ErrConflict
	}
	if !nativeSelectedInitDirV1(h.dir, h.original.Directory, h.root) || !nativeSelectedInitFileV1(h.dir, h.original.Directory, h.root, h.file, false) {
		return ErrConflict
	}
	leaf, e := h.file.Stat()
	if e != nil || !os.SameFile(leaf, h.original.File) || leaf.Mode() != h.original.File.Mode() || nativeSelectedHotNamesV1(h.root) != nil || !nativeSelectedHotSideV1(h.root, "runs.db-wal", h.wal, h.walPin, false) || !nativeSelectedHotSideV1(h.root, "runs.db-shm", h.shm, h.shmPin, true) {
		return ErrConflict
	}
	if ctx.Err() != nil || h.requireLease(ctx) != nil {
		return ErrConflict
	}
	return nil
}
func (h *GoalDAGNativeSelectedHotJournalV1) hold(e error) error {
	h.held = true
	return errors.Join(ErrGoalDAGNativeSelectedHotJournalHoldV1, e)
}

// Open only the exact original cold pair. No migration, new file, generic
// open, recovery mode, or connection fallback. SQLite's actual live WAL/SHM
// are then pinned for this original existing connection's lifetime.
func OpenGoalDAGNativeSelectedHotJournalV1(ctx context.Context, path string, pin GoalDAGNativeSelectedBirthPinV1, pair [2]domain.Event, route domain.GoalDAGPermissionRouteV1, requireOriginalLease func(context.Context) error) (out *GoalDAGNativeSelectedHotJournalV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || requireOriginalLease == nil || requireOriginalLease(ctx) != nil || !validNativeSelectedBirthObservationPathV1(path) || route.NativeSelectedScope == nil || route.NativeSelectedScope.LiteralMode != "create" || route.NativeSelectedScope.InitialPreimage != "absent" || route.Mode != domain.GoalDAGPermissionSmartV1 || route.Execution != domain.GoalDAGPermissionPatchV1 {
		return nil, ErrConflict
	}
	if _, e := ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(ctx, path, pin, pair, route); e != nil {
		return nil, e
	}
	if requireOriginalLease(ctx) != nil {
		return nil, ErrConflict
	}
	n := *route.NativeSelectedScope
	route.NativeSelectedScope = &n
	h := &GoalDAGNativeSelectedHotJournalV1{path: path, dir: filepath.Dir(path), original: pin, route: route, requireLease: requireOriginalLease, events: cloneNativeSelectedHotEventsV1(pair[:])}
	h.self = h
	defer func() {
		if out == nil {
			retErr = errors.Join(retErr, h.closeResources())
		}
	}()
	var e error
	h.root, e = os.OpenRoot(h.dir)
	if e != nil {
		return nil, e
	}
	if !nativeSelectedInitDirV1(h.dir, pin.Directory, h.root) || nativeSelectedInitNamesV1(h.root, true) != nil {
		return nil, ErrConflict
	}
	h.file, e = h.root.Open("runs.db")
	if e != nil {
		return nil, e
	}
	initial, e := h.file.Stat()
	if e != nil || !nativeSelectedBirthSameV1(GoalDAGNativeSelectedBirthPinV1{File: initial, Directory: pin.Directory}, pin, true) || !nativeSelectedInitFileV1(h.dir, pin.Directory, h.root, h.file, false) {
		return nil, ErrConflict
	}
	// Reuse the already-proved one-connection connector with an existing
	// original FD. Unlike legacy-family initialization, never call migrate.
	ro := readOnlyDSN(path)
	if !strings.HasSuffix(ro, "?mode=ro") {
		return nil, ErrConflict
	}
	raw, e := modernsqlite.NewConnector(strings.TrimSuffix(ro, "?mode=ro") + "?mode=rw&_txlock=immediate")
	if e != nil {
		return nil, e
	}
	oldOwner := &LegacyFamilyPinnedJournalV1{file: h.file, path: path, pin: pin.File}
	h.connector = &legacyFamilySingleConnectorV1{Connector: raw, owner: oldOwner}
	db := sql.OpenDB(h.connector)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	h.journal = &Journal{db: db}
	if e = db.PingContext(ctx); e != nil {
		return nil, e
	}
	for _, cmd := range []string{"PRAGMA synchronous = FULL", "PRAGMA foreign_keys = ON", "PRAGMA busy_timeout = 5000"} {
		if _, e = db.ExecContext(ctx, cmd); e != nil {
			return nil, e
		}
	}
	// Initial read engages real WAL mode on this original connection. Then
	// capture its actual sidecars, never take over a previously existing pair.
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, e
	}
	e = h.exactTx(ctx, tx, h.events, false)
	e = errors.Join(e, tx.Rollback())
	if e != nil {
		return nil, e
	}
	h.wal, e = h.root.Open("runs.db-wal")
	if e != nil {
		return nil, e
	}
	h.walPin, e = h.wal.Stat()
	if e != nil {
		return nil, e
	}
	h.shm, e = h.root.Open("runs.db-shm")
	if e != nil {
		return nil, e
	}
	h.shmPin, e = h.shm.Stat()
	if e != nil {
		return nil, e
	}
	if e = h.currentLocked(ctx); e != nil {
		return nil, e
	}
	return h, nil
}

func (h *GoalDAGNativeSelectedHotJournalV1) exactTx(ctx context.Context, tx *sql.Tx, want []domain.Event, write bool) error {
	if len(want) < 2 || len(want) > 8 {
		return ErrConflict
	}
	if e := nativeSelectedBirthSchemaV1(ctx, tx, write); e != nil {
		return e
	}
	if e := nativeSelectedBirthCountV1(ctx, tx, len(want)); e != nil {
		return e
	}
	snap := RunReadSnapshot{tx: tx}
	actual, e := snap.LoadBuilderParallelTeamEvidenceV1(ctx, h.route.WorkerRunID)
	if e != nil || !reflect.DeepEqual(actual, want) {
		return errors.Join(ErrConflict, e)
	}
	p, e := domain.Replay(actual)
	if e != nil || p.ID != h.route.WorkerRunID || p.WorkspaceHash != h.route.WorkspaceHash || p.LastSeq != uint64(len(want)) {
		return errors.Join(ErrConflict, e)
	}
	return nil
}
func (h *GoalDAGNativeSelectedHotJournalV1) currentLocked(ctx context.Context) error {
	if e := h.physical(ctx); e != nil {
		return e
	}
	tx, e := h.journal.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	e = h.exactTx(ctx, tx, h.events, false)
	return errors.Join(e, tx.Rollback(), h.physical(ctx))
}
func (h *GoalDAGNativeSelectedHotJournalV1) RequireCurrentV1(ctx context.Context) error {
	if h == nil || h.self != h {
		return ErrConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.currentLocked(ctx); e != nil {
		return h.hold(e)
	}
	return nil
}
func (h *GoalDAGNativeSelectedHotJournalV1) Load(ctx context.Context, id domain.RunID) ([]domain.Event, error) {
	if h == nil || h.self != h {
		return nil, ErrConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if id != h.route.WorkerRunID {
		return nil, h.hold(ErrConflict)
	}
	if e := h.currentLocked(ctx); e != nil {
		return nil, h.hold(e)
	}
	return cloneNativeSelectedHotEventsV1(h.events), nil
}
func (h *GoalDAGNativeSelectedHotJournalV1) Append(context.Context, uint64, domain.EventDraft) (domain.Event, error) {
	if h == nil || h.self != h {
		return domain.Event{}, ErrConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return domain.Event{}, h.hold(ErrConflict)
}
func (h *GoalDAGNativeSelectedHotJournalV1) NonTerminalRuns(context.Context, string) ([]domain.RunProjection, error) {
	return nil, ErrConflict
}
func (h *GoalDAGNativeSelectedHotJournalV1) Check(ctx context.Context) error {
	return h.RequireCurrentV1(ctx)
}

var nativeSelectedHotTypesV1 = []domain.EventType{domain.EventTurnOpened, domain.EventModelRequestStarted, domain.EventModelResponseFinished, domain.EventToolCallProposed, domain.EventPolicyDecided, domain.EventApprovalRequested}

// Only the exact bounded initial sequence may be recorded; this is factual
// syntax/lifecycle validation, not independent patch or policy permission.
func nativeSelectedHotCandidateV1(events []domain.Event, r domain.GoalDAGPermissionRouteV1, d domain.EventDraft) (domain.Event, error) {
	var zero domain.Event
	if len(events) < 2 || len(events) >= 8 || d.Type != nativeSelectedHotTypesV1[len(events)-2] || d.EventID == "" || d.RunID != r.WorkerRunID || d.WorkspaceHash != r.WorkspaceHash || d.OccurredAt.IsZero() || d.OccurredAt.Location() != time.UTC || d.OccurredAt.Before(events[len(events)-1].OccurredAt) || d.OccurredAt.After(time.Now().UTC()) || !d.OccurredAt.Before(r.NativeSelectedScope.ExpiresAt) || len(d.Payload) == 0 || len(d.Payload) > builderTeamMaxEventPayloadV1 {
		return zero, ErrConflict
	}
	if _, e := canonicaljson.NormalizeObjectMembers(d.Payload); e != nil {
		return zero, ErrConflict
	}
	p, e := domain.Replay(events)
	if e != nil || p.ValidateDraft(d) != nil {
		return zero, errors.Join(ErrConflict, e)
	}
	candidate, e := domain.NewEvent(d, uint64(len(events)+1), events[len(events)-1].EventHash)
	if e != nil {
		return zero, e
	}
	next := append(cloneNativeSelectedHotEventsV1(events), candidate)
	p, e = domain.Replay(next)
	if e != nil {
		return zero, e
	}
	if d.TurnID == nil || *d.TurnID == "" || len(next) > 3 && !reflect.DeepEqual(d.TurnID, events[2].TurnID) {
		return zero, ErrConflict
	}
	if len(next) == 4 || len(next) == 5 {
		if d.AttemptID == nil || *d.AttemptID == "" || d.OperationID != nil || len(next) == 5 && !reflect.DeepEqual(d.AttemptID, events[3].AttemptID) {
			return zero, ErrConflict
		}
	} else if d.AttemptID != nil {
		return zero, ErrConflict
	}
	if len(next) <= 5 && d.OperationID != nil || len(next) >= 6 && (d.OperationID == nil || *d.OperationID == "") || len(next) >= 7 && !reflect.DeepEqual(d.OperationID, events[5].OperationID) {
		return zero, ErrConflict
	}
	switch len(next) {
	case 3:
		var body struct {
			Turn int `json:"turn"`
		}
		if json.Unmarshal(candidate.Payload, &body) != nil || body.Turn != 1 {
			return zero, ErrConflict
		}
	case 5:
		var body struct {
			Calls []struct {
				ID, Name  string
				Arguments json.RawMessage
			} `json:"tool_calls"`
			Stop  string `json:"stop_reason"`
			Usage *struct {
				Prompt     int `json:"prompt_tokens"`
				Completion int `json:"completion_tokens"`
				Total      int `json:"total_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(candidate.Payload, &body) != nil || len(body.Calls) != 1 || body.Calls[0].ID == "" || body.Calls[0].Name != "apply_patch" || body.Stop != "tool_calls" || body.Usage == nil || body.Usage.Prompt < 0 || body.Usage.Completion <= 0 || body.Usage.Total < 0 || uint64(body.Usage.Prompt) >= 1<<53 || uint64(body.Usage.Completion) >= 1<<53 || uint64(body.Usage.Total) >= 1<<53 || body.Usage.Total != body.Usage.Prompt+body.Usage.Completion || !nativeSelectedHotPatchV1(body.Calls[0].Arguments, r) {
			return zero, ErrConflict
		}
	case 6:
		var model struct {
			Calls []struct {
				ID, Name  string
				Arguments json.RawMessage
			} `json:"tool_calls"`
		}
		var q struct {
			CallID    string `json:"call_id"`
			ToolName  string `json:"tool_name"`
			Arguments json.RawMessage
		}
		if json.Unmarshal(events[4].Payload, &model) != nil || len(model.Calls) != 1 || json.Unmarshal(candidate.Payload, &q) != nil || q.CallID != model.Calls[0].ID || q.ToolName != "apply_patch" || !nativeSelectedHotPatchV1(q.Arguments, r) {
			return zero, ErrConflict
		}
		x, xe := canonicaljson.NormalizeObjectMembers(model.Calls[0].Arguments)
		y, ye := canonicaljson.NormalizeObjectMembers(q.Arguments)
		if xe != nil || ye != nil || !bytes.Equal(x, y) {
			return zero, ErrConflict
		}
	case 7:
		var q struct{ Effect, Rule, Fingerprint string }
		if json.Unmarshal(candidate.Payload, &q) != nil || q.Effect != "ask" || q.Rule != "workspace_write" || !contract.ValidEvidenceDigest(q.Fingerprint) {
			return zero, ErrConflict
		}
	case 8:
		count, e := nativeSelectedInitialAskFactsV1(next, p, r)
		if e != nil || count != 1 {
			return zero, errors.Join(ErrConflict, e)
		}
	}
	return candidate, nil
}
func nativeSelectedHotPatchV1(raw []byte, r domain.GoalDAGPermissionRouteV1) bool {
	normalized, e := canonicaljson.NormalizeObjectMembers(raw)
	if e != nil {
		return false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(normalized, &fields) != nil || len(fields) != 4 {
		return false
	}
	var path, mode, expected string
	var content *string
	return json.Unmarshal(fields["path"], &path) == nil && json.Unmarshal(fields["mode"], &mode) == nil && json.Unmarshal(fields["expected_sha256"], &expected) == nil && expected == "absent" && json.Unmarshal(fields["content"], &content) == nil && content != nil && path == r.NativeSelectedScope.LiteralPath && mode == "create" && max(1, uint64(len([]byte(*content)))) <= r.NativeSelectedScope.MaxFootprintBytes
}

// Dedicated exact-head CAS additionally proves the whole selected scope in
// the same immediate native transaction. It uses the existing insert and
// domain chain primitives, never generic Append or a fresh writer.
func (h *GoalDAGNativeSelectedHotJournalV1) AppendExactHead(ctx context.Context, expectedSeq uint64, expectedHash string, d domain.EventDraft) (domain.Event, error) {
	return h.appendObservedV1(ctx, expectedSeq, expectedHash, d, nil)
}

// afterCommit is private to actual synthetic lost-ack observation.
func (h *GoalDAGNativeSelectedHotJournalV1) appendObservedV1(ctx context.Context, expectedSeq uint64, expectedHash string, d domain.EventDraft, afterCommit func() error) (out domain.Event, retErr error) {
	if h == nil || h.self != h {
		return out, ErrConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	defer func() {
		if retErr != nil {
			out = domain.Event{}
			retErr = h.hold(retErr)
		}
	}()
	if e := h.physical(ctx); e != nil {
		return out, e
	}
	if len(h.events) < 2 || expectedSeq != uint64(len(h.events)) || expectedHash != h.events[len(h.events)-1].EventHash {
		return out, ErrConflict
	}
	candidate, e := nativeSelectedHotCandidateV1(h.events, h.route, d)
	if e != nil {
		return out, e
	}
	tx, e := h.journal.db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e = h.exactTx(ctx, tx, h.events, true); e != nil {
		return out, e
	}
	if e = h.physical(ctx); e != nil {
		return out, e
	}
	if e = insertJournalEvent(ctx, tx, candidate); e != nil {
		return out, e
	}
	next := append(cloneNativeSelectedHotEventsV1(h.events), candidate)
	if e = h.exactTx(ctx, tx, next, true); e != nil {
		return out, e
	}
	if e = h.physical(ctx); e != nil {
		return out, e
	}
	if e = tx.Commit(); e != nil {
		return out, e
	}
	if afterCommit != nil {
		if e = afterCommit(); e != nil {
			return out, e
		}
	}
	h.events = cloneNativeSelectedHotEventsV1(next)
	if e = h.currentLocked(ctx); e != nil {
		return out, e
	}
	return cloneNativeSelectedHotEventV1(candidate), nil
}

func (h *GoalDAGNativeSelectedHotJournalV1) closeResources() error {
	var e error
	if h.journal != nil {
		e = h.journal.Close()
		h.journal = nil
	}
	// Additional descriptors may affect process-scoped SQLite locks; never
	// close them before the actual owning SQLite connection is closed.
	for _, f := range []*os.File{h.shm, h.wal, h.file} {
		if f != nil {
			e = errors.Join(e, f.Close())
		}
	}
	h.shm = nil
	h.wal = nil
	h.file = nil
	if h.root != nil {
		e = errors.Join(e, h.root.Close())
		h.root = nil
	}
	return e
}

// Always close the actual connection first. A cold pin is returned only
// after a complete confirmed original birth or exact first Ask readback;
// partial/unknown states remain preserved and may not be resumed here.
func (h *GoalDAGNativeSelectedHotJournalV1) CloseAndObserveV1(ctx context.Context) (pin GoalDAGNativeSelectedBirthPinV1, retErr error) {
	if h == nil || h.self != h {
		return pin, ErrConflict
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return pin, ErrConflict
	}
	e := h.currentLocked(ctx)
	if len(h.events) != 2 && len(h.events) != 8 {
		e = errors.Join(e, ErrConflict)
	}
	h.closed = true
	ce := h.closeResources()
	if e != nil || ce != nil {
		return pin, h.hold(errors.Join(e, ce))
	}
	if ctx == nil || ctx.Err() != nil || h.requireLease(ctx) != nil {
		return pin, h.hold(ErrConflict)
	}
	now, e := nativeSelectedBirthObserveV1(h.path, true)
	if e != nil || !nativeSelectedBirthSameV1(h.original, now, false) {
		return pin, h.hold(errors.Join(ErrConflict, e))
	}
	pair := [2]domain.Event{h.events[0], h.events[1]}
	if len(h.events) == 2 {
		actual, e := ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(ctx, h.path, now, pair, h.route)
		if e != nil || !reflect.DeepEqual(actual, pair) {
			return pin, h.hold(errors.Join(ErrConflict, e))
		}
	} else {
		last := h.events[len(h.events)-1]
		actual, e := ReadColdGoalDAGNativeSelectedAskV1(ctx, h.path, h.original, now, pair, h.route, GoalDAGNativeSelectedAskHeadV1{Sequence: last.Seq, EventHash: last.EventHash})
		if e != nil || !reflect.DeepEqual(actual.Events, h.events) {
			return pin, h.hold(errors.Join(ErrConflict, e))
		}
	}
	if h.requireLease(ctx) != nil {
		return pin, h.hold(ErrConflict)
	}
	return now, nil
}
func (h *GoalDAGNativeSelectedHotJournalV1) Close() error {
	_, e := h.CloseAndObserveV1(context.Background())
	return e
}
