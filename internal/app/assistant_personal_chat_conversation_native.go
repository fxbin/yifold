package app

import (
	"context"
	"reflect"
	"slices"

	"github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/domain"
)

type nativePersonalChatConversationSnapshot struct {
	view    NativePersonalChatConversationView
	first   nativePersonalChatClaim
	pending *nativePersonalChatContinuationClaim
	runIDs  []domain.RunID
}

func nativePersonalChatRunSetMatches(ids []domain.RunID, turns []NativePersonalChatTurnView, extra domain.RunID) bool {
	if len(ids) != len(turns) && (extra == "" || len(ids) != len(turns)+1) {
		return false
	}
	for _, t := range turns {
		if !slices.Contains(ids, domain.RunID(t.RunID)) {
			return false
		}
	}
	if len(ids) == len(turns)+1 && !slices.Contains(ids, extra) {
		return false
	}
	return true
}
func nativePersonalChatRunIDs(ctx context.Context, state, id string) ([]domain.RunID, error) {
	root, e := assistantRoot(state)
	if e != nil {
		return nil, e
	}
	dir, hash, e := assistantStorage(root, id)
	if e != nil {
		return nil, e
	}
	journal, e := openReadOnlyJournalContext(ctx, dir, hash)
	if e != nil {
		return nil, e
	}
	defer journal.Close()
	var ids []domain.RunID
	e = journal.WithRunReadSnapshot(ctx, func(s *sqlite.RunReadSnapshot) error { var e error; ids, e = s.RunIDs(ctx); return e })
	if e != nil {
		return nil, e
	}
	slices.Sort(ids)
	return ids, nil
}

// ReadNativePersonalChatConversation reads only the explicitly selected native
// conversation. An old CLI turn or consumed-but-unresolved continuation never becomes history.
func (s Service) ReadNativePersonalChatConversation(ctx context.Context, state, id string) (NativePersonalChatConversationView, error) {
	snap, e := s.readNativePersonalChatConversation(ctx, state, id)
	return snap.view, e
}
func (s Service) readNativePersonalChatConversation(ctx context.Context, state, id string) (out nativePersonalChatConversationSnapshot, err error) {
	out.view = NativePersonalChatConversationView{ChatID: id, Status: "unconfirmed", Turns: []NativePersonalChatTurnView{}}
	if !assistantSessionID.MatchString(id) {
		return out, errNativePersonalChat
	}
	blocked := func(reason string) {
		out.view.Status = "blocked"
		out.view.Reason = reason
		out.view.TailRunID = ""
		out.view.HistoryDigest = ""
	}
	found, e := withNativePersonalChatClaimRead(ctx, state, id, func(first nativePersonalChatClaim, verify func() error) error {
		if e := verify(); e != nil {
			return e
		}
		if first.Synthetic && s.NewProvider == nil {
			return ErrStateCorrupt
		}
		v, e := s.verifyNativePersonalChatJournal(ctx, state, first)
		if e != nil {
			return e
		}
		out.first = first
		out.view.Role = first.Role
		out.view.Turns = append(out.view.Turns, NativePersonalChatTurnView{NativePersonalChatView: v})
		ids, e := nativePersonalChatRunIDs(ctx, state, id)
		if e != nil {
			return e
		}
		out.runIDs = ids
		if !slices.Contains(ids, first.RunID) {
			return ErrStateCorrupt
		}
		previous := first.RunID
		for {
			if len(out.view.Turns) > nativePersonalChatMaxPriorTurns {
				blocked("history_limit")
				break
			}
			c, exists, e := readNativePersonalChatContinuationForPrevious(ctx, state, id, previous)
			if e != nil {
				blocked("continuation_claimed")
				break
			}
			if !exists {
				if !nativePersonalChatRunSetMatches(ids, out.view.Turns, "") {
					blocked("history_invalid")
					break
				}
				_, _, digest, e := nativePersonalChatHistory(out.view.Turns)
				if e != nil {
					blocked("history_limit")
					break
				}
				out.view.Status = "verified"
				out.view.Reason = ""
				out.view.TailRunID = string(previous)
				out.view.HistoryDigest = digest
				break
			}
			if c.PreviousRunID != previous || c.FirstReviewDigest != first.ReviewDigest || !nativePersonalChatSameSetup(c.nativePersonalChatClaim, first) || c.RunID == previous {
				blocked("history_invalid")
				break
			}
			prior, _, history, e := nativePersonalChatHistory(out.view.Turns)
			if e != nil {
				blocked("history_limit")
				break
			}
			pd, e := nativePersonalChatPriorDigest(prior)
			if e != nil || history != c.HistoryDigest || pd != c.PriorContextDigest {
				blocked("history_invalid")
				break
			}
			// A verified claim may exist before its Journal is created. Keep the prior
			// prefix visible but never treat this slot as a completed turn.
			out.pending = &c
			if !slices.Contains(ids, c.RunID) {
				blocked("continuation_claimed")
				break
			}
			var next NativePersonalChatTurnView
			present, e := withNativePersonalChatContinuationRead(ctx, state, id, c.RunID, func(actual nativePersonalChatContinuationClaim, check func() error) error {
				if !reflect.DeepEqual(actual, c) {
					return ErrStateCorrupt
				}
				if e := check(); e != nil {
					return e
				}
				v, e := s.verifyNativePersonalChatRun(ctx, state, c.nativePersonalChatClaim, c.PreviousRunID, c.PriorContextDigest)
				if e != nil {
					return e
				}
				if e = check(); e != nil {
					return e
				}
				next = NativePersonalChatTurnView{NativePersonalChatView: v, PreviousRunID: string(previous), HistoryDigest: history}
				return nil
			})
			if e != nil || !present || next.Status != "completed" {
				blocked("continuation_claimed")
				break
			}
			out.pending = nil
			out.view.Turns = append(out.view.Turns, next)
			previous = c.RunID
		}
		after, e := nativePersonalChatRunIDs(ctx, state, id)
		if e != nil || !slices.Equal(ids, after) {
			return ErrStateCorrupt
		}
		return verify()
	})
	if ce := ctx.Err(); ce != nil {
		return nativePersonalChatConversationSnapshot{view: NativePersonalChatConversationView{ChatID: id, Status: "unconfirmed", Turns: []NativePersonalChatTurnView{}}}, ce
	}
	if e != nil {
		// A changed chain or unreadable answer is never presented as a continuation authority.
		out.view = NativePersonalChatConversationView{ChatID: id, Status: "unconfirmed", Reason: "history_invalid", Turns: []NativePersonalChatTurnView{}}
		return out, nil
	}
	if !found {
		out.view.Status = "not_found"
		out.view.Reason = ""
	}
	return out, nil
}

// ReadNativePersonalChatTurnStatus locates only the exact native run. If its
// claim exists but result does not yet verify, retain the original ID for manual reconciliation.
func (s Service) ReadNativePersonalChatTurnStatus(ctx context.Context, state, id, run string) (NativePersonalChatTurnView, error) {
	if !assistantSessionID.MatchString(id) || !nativePersonalChatRunID.MatchString(run) {
		return NativePersonalChatTurnView{}, errNativePersonalChat
	}
	unknown := NativePersonalChatTurnView{NativePersonalChatView: NativePersonalChatView{ChatID: id, RunID: run, Status: "unconfirmed"}}
	first, found, e := readNativePersonalChatClaim(ctx, state, id)
	if ce := ctx.Err(); ce != nil {
		return NativePersonalChatTurnView{}, ce
	}
	if e != nil {
		return unknown, nil
	}
	if !found {
		return NativePersonalChatTurnView{NativePersonalChatView: NativePersonalChatView{ChatID: id, RunID: run, Status: "not_found"}}, nil
	}
	if string(first.RunID) == run {
		v, e := s.ReadNativePersonalChatStatus(ctx, state, id)
		return NativePersonalChatTurnView{NativePersonalChatView: v}, e
	}
	found, e = withNativePersonalChatContinuationRead(ctx, state, id, domain.RunID(run), func(c nativePersonalChatContinuationClaim, verify func() error) error {
		if e := verify(); e != nil {
			return e
		}
		unknown = nativePersonalChatTurnUnknown(c)
		return nil
	})
	if ce := ctx.Err(); ce != nil {
		return NativePersonalChatTurnView{}, ce
	}
	if e != nil {
		return unknown, nil
	}
	if !found {
		return NativePersonalChatTurnView{NativePersonalChatView: NativePersonalChatView{ChatID: id, RunID: run, Status: "not_found"}}, nil
	}
	snap, e := s.readNativePersonalChatConversation(ctx, state, id)
	if e != nil {
		return unknown, e
	}
	for _, t := range snap.view.Turns {
		if t.RunID == run && t.Status == "completed" {
			return t, nil
		}
	}
	return unknown, nil
}
