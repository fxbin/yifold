//go:build darwin || linux

// Read-only exact selected native initial Worker Ask facts, no lease, process
// quiescence, permission, parent capacity mutation or recovery authority.
package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type GoalDAGNativeSelectedAskHeadV1 struct {
	Sequence  uint64
	EventHash string // raw native Journal hash, not prefixed
}
type GoalDAGNativeSelectedAskObservationV1 struct {
	Events        []domain.Event
	Projection    domain.RunProjection
	Ask           domain.Event
	ModelRequests uint64
}

// Observe the caller's exact original birth inode and expected current cold
// post-run pin, not an arbitrary latest Journal or earlier prefix. The
// original birth bytes must remain the first two events; subsequent native
// append legitimately changes DB metadata, never its physical identity.
func ReadColdGoalDAGNativeSelectedAskV1(ctx context.Context, path string, original, current GoalDAGNativeSelectedBirthPinV1, pair [2]domain.Event, route domain.GoalDAGPermissionRouteV1, head GoalDAGNativeSelectedAskHeadV1) (out GoalDAGNativeSelectedAskObservationV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || !validNativeSelectedBirthObservationPathV1(path) ||
		!nativeSelectedBirthSameV1(original, current, false) || !nativeSelectedBirthFactsV1(pair, route) ||
		head.Sequence <= 2 || head.Sequence > builderTeamMaxEventsV1 || len(head.EventHash) != 64 || head.EventHash == domain.GenesisHash || !contract.ValidEvidenceDigest("sha256:"+head.EventHash) || strings.ToLower(head.EventHash) != head.EventHash ||
		!nativeSelectedBirthCurrentV1(ctx, pair, route) {
		return out, ErrConflict
	}
	retErr = withNativeSelectedBirthNamespaceV1(ctx, filepath.Dir(path), current.Directory, true, func() (err error) {
		before, e := nativeSelectedBirthObserveV1(path, true)
		if e != nil || !nativeSelectedBirthSameV1(before, current, true) || !nativeSelectedBirthSameV1(before, original, false) {
			return errors.Join(ErrConflict, e)
		}
		j, e := OpenBuilderJoinColdV1(ctx, path, before.File)
		if e != nil {
			return e
		}
		defer func() {
			err = errors.Join(err, j.Close())
			after, oe := nativeSelectedBirthObserveV1(path, true)
			if oe != nil || !nativeSelectedBirthSameV1(before, after, true) || !nativeSelectedBirthSameV1(after, current, true) || ctx.Err() != nil || !nativeSelectedBirthCurrentV1(ctx, pair, route) {
				err = errors.Join(err, ErrConflict, oe, ctx.Err())
			}
		}()
		tx, e := j.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if e != nil {
			return e
		}
		defer func() { err = errors.Join(err, tx.Rollback()) }()
		// Bounded whole database count excludes all foreign/orphan/queue Run rows.
		if e = nativeSelectedBirthSchemaV1(ctx, tx, false); e != nil {
			return e
		}
		if e = nativeSelectedBirthCountV1(ctx, tx, int(head.Sequence)); e != nil {
			return e
		}
		snap := RunReadSnapshot{tx: tx}
		events, e := snap.LoadBuilderParallelTeamEvidenceV1(ctx, route.WorkerRunID)
		if e != nil || uint64(len(events)) != head.Sequence || !reflect.DeepEqual(events[:2], pair[:]) || events[len(events)-1].EventHash != head.EventHash {
			return errors.Join(ErrConflict, e)
		}
		p, e := domain.Replay(events)
		if e != nil {
			return errors.Join(ErrConflict, e)
		}
		models, e := nativeSelectedInitialAskFactsV1(events, p, route)
		if e != nil {
			return e
		}
		out = GoalDAGNativeSelectedAskObservationV1{Events: events, Projection: p, Ask: events[len(events)-1], ModelRequests: models}
		return nil
	})
	if retErr != nil {
		return GoalDAGNativeSelectedAskObservationV1{}, retErr
	}
	return out, nil
}

// P0 first Ask only. Every model attempt and earlier read-only operation
// has exact terminal result; no failed/retried model, prior mutation, approval
// attempt/decision, cancellation, delegated work, or alternate pending effect.
// The App independently proves original route/policy/patch leaf and a joined
// live runner. A valid event sequence alone does not establish quiescence.
func nativeSelectedInitialAskFactsV1(events []domain.Event, p domain.RunProjection, route domain.GoalDAGPermissionRouteV1) (uint64, error) {
	if len(events) < 8 || p.ID != route.WorkerRunID || p.WorkspaceHash != route.WorkspaceHash || p.SessionID != route.SessionID || p.ConfigFingerprint != route.ConfigFingerprint || p.State != domain.RunRunning || p.CurrentTurn == nil || p.PendingApproval == nil || p.PendingOperation != nil || p.LastMutationSeq != 0 || p.LastVerificationSeq != 0 || len(p.StartedOperations()) != 0 || len(p.Children) != 0 || p.PrevRunID != "" || p.ParentRunID != "" || p.ForkSource != nil {
		return 0, ErrConflict
	}
	last := events[len(events)-1]
	op, turn := p.PendingApproval.OperationID, *p.CurrentTurn
	if last.Type != domain.EventApprovalRequested || last.OperationID == nil || *last.OperationID != op || last.TurnID == nil || *last.TurnID != turn || !contract.ValidEvidenceDigest(p.PendingApproval.Fingerprint) {
		return 0, ErrConflict
	}
	r, a, ok := p.GoalDAGPermissionFactsV1()
	if !ok || !reflect.DeepEqual(r, route) || a.NativeSelectedScope == nil {
		return 0, ErrConflict
	}
	var open domain.TurnID
	var active domain.AttemptID
	attempts := map[domain.AttemptID]bool{}
	turns := map[domain.TurnID]bool{}
	type readState struct {
		tool  string
		stage int
	}
	reads := map[domain.OperationID]readState{}
	var response, proposal, decision *domain.Event
	var proposed struct {
		CallID    string          `json:"call_id"`
		ToolName  string          `json:"tool_name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	now := time.Now().UTC()
	for j := range events {
		e := &events[j]
		if e.RunID != r.WorkerRunID || e.WorkspaceHash != r.WorkspaceHash || e.OccurredAt.After(now) || !e.OccurredAt.Before(r.NativeSelectedScope.ExpiresAt) || j > 0 && e.OccurredAt.Before(events[j-1].OccurredAt) {
			return 0, ErrConflict
		}
		switch e.Type {
		case domain.EventRunCreated, domain.EventRunStarted:
			if j > 1 {
				return 0, ErrConflict
			}
		case domain.EventTurnOpened:
			if e.TurnID == nil || *e.TurnID == "" || open != "" || turns[*e.TurnID] {
				return 0, ErrConflict
			}
			open = *e.TurnID
			turns[open] = true
		case domain.EventModelRequestStarted:
			if e.TurnID == nil || *e.TurnID != open || open == "" || active != "" || e.AttemptID == nil || *e.AttemptID == "" {
				return 0, ErrConflict
			}
			if _, exists := attempts[*e.AttemptID]; exists {
				return 0, ErrConflict
			}
			active = *e.AttemptID
			attempts[active] = false
		case domain.EventModelResponseFinished:
			if e.TurnID == nil || *e.TurnID != open || e.AttemptID == nil || *e.AttemptID != active || active == "" || attempts[active] {
				return 0, ErrConflict
			}
			attempts[active] = true
			if open == turn {
				if response != nil {
					return 0, ErrConflict
				}
				response = e
			}
		case domain.EventToolCallProposed:
			if e.OperationID == nil || e.TurnID == nil || *e.TurnID != open || active == "" || !attempts[active] {
				return 0, ErrConflict
			}
			var q struct {
				CallID    string          `json:"call_id"`
				ToolName  string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal(e.Payload, &q) != nil || q.CallID == "" || !json.Valid(q.Arguments) {
				return 0, ErrConflict
			}
			if *e.OperationID == op {
				if proposal != nil || open != turn || q.ToolName != "apply_patch" {
					return 0, ErrConflict
				}
				proposal = e
				proposed = q
			} else {
				if open == turn || reads[*e.OperationID].tool != "" || (q.ToolName != "read_file" && q.ToolName != "list_files" && q.ToolName != "search_text") {
					return 0, ErrConflict
				}
				reads[*e.OperationID] = readState{q.ToolName, 1}
			}
		case domain.EventPolicyDecided:
			if e.OperationID == nil || e.TurnID == nil || *e.TurnID != open {
				return 0, ErrConflict
			}
			var q struct{ Effect, Rule, Fingerprint string }
			if json.Unmarshal(e.Payload, &q) != nil {
				return 0, ErrConflict
			}
			if *e.OperationID == op {
				if proposal == nil || decision != nil || open != turn || q.Effect != "ask" || q.Rule != "workspace_write" || q.Fingerprint != p.PendingApproval.Fingerprint {
					return 0, ErrConflict
				}
				decision = e
			} else {
				x := reads[*e.OperationID]
				if x.stage != 1 || q.Effect != "allow" {
					return 0, ErrConflict
				}
				x.stage = 2
				reads[*e.OperationID] = x
			}
		case domain.EventOperationStarted:
			if e.OperationID == nil || e.TurnID == nil || *e.TurnID != open || *e.OperationID == op {
				return 0, ErrConflict
			}
			x := reads[*e.OperationID]
			var q struct {
				ToolName   string `json:"tool_name"`
				SideEffect string `json:"side_effect_class"`
				Mutation   bool   `json:"mutation_barrier"`
			}
			if json.Unmarshal(e.Payload, &q) != nil || x.stage != 2 || q.ToolName != x.tool || q.SideEffect != "none" || q.Mutation {
				return 0, ErrConflict
			}
			x.stage = 3
			reads[*e.OperationID] = x
		case domain.EventOperationSucceeded, domain.EventToolResultAppended:
			if e.OperationID == nil || e.TurnID == nil || *e.TurnID != open {
				return 0, ErrConflict
			}
			x := reads[*e.OperationID]
			want := 3
			if e.Type == domain.EventToolResultAppended {
				want = 4
			}
			if x.stage != want {
				return 0, ErrConflict
			}
			x.stage++
			reads[*e.OperationID] = x
		case domain.EventTurnClosed:
			if e.TurnID == nil || *e.TurnID != open || open == turn || active == "" || !attempts[active] {
				return 0, ErrConflict
			}
			for _, x := range reads {
				if x.stage != 5 {
					return 0, ErrConflict
				}
			}
			open = ""
			active = ""
		case domain.EventApprovalRequested:
			if j != len(events)-1 || open != turn || decision == nil {
				return 0, ErrConflict
			}
		case domain.EventAssistantMessageAppended:
			// No verification/final response path; exact parent App policy rechecks.
		default:
			return 0, ErrConflict
		}
	}
	if open != turn || active == "" || !attempts[active] || len(attempts) != len(turns) || len(attempts) == 0 || uint64(len(attempts)) > r.NativeSelectedScope.MaxModelRequests || response == nil || proposal == nil || decision == nil || !(response.Seq < proposal.Seq && proposal.Seq < decision.Seq && decision.Seq < last.Seq) {
		return 0, ErrConflict
	}
	for _, done := range attempts {
		if !done {
			return 0, ErrConflict
		}
	}
	for _, x := range reads {
		if x.stage != 5 {
			return 0, ErrConflict
		}
	}
	var body struct {
		Calls []struct {
			ID, Name  string
			Arguments json.RawMessage
		} `json:"tool_calls"`
	}
	if json.Unmarshal(response.Payload, &body) != nil || len(body.Calls) != 1 || body.Calls[0].ID != proposed.CallID || body.Calls[0].Name != proposed.ToolName {
		return 0, ErrConflict
	}
	x, e := canonicaljson.NormalizeObjectMembers(body.Calls[0].Arguments)
	y, ye := canonicaljson.NormalizeObjectMembers(proposed.Arguments)
	if e != nil || ye != nil || !bytes.Equal(x, y) {
		return 0, ErrConflict
	}
	return uint64(len(attempts)), nil
}
