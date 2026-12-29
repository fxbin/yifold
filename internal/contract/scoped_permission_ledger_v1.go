package contract

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

const (
	ScopedPermissionMaxGrantBytesV1   = ScopedPermissionMaxScopeBytesV1 + 4096
	ScopedPermissionMaxEventBytesV1   = 8192
	ScopedPermissionMaxLedgerEventsV1 = ScopedPermissionMaxActionsV1 + 1
)

// ScopedPermissionGrantV1 is a durable record of a separately authenticated
// review, not itself an approval token. The trusted App must independently
// verify the physical owner scope, principal and original human decision.
type ScopedPermissionGrantV1 struct {
	Version            int                      `json:"version"`
	GrantID            string                   `json:"grant_id"`
	OwnerScopeDigest   string                   `json:"owner_scope_digest"`
	PrincipalDigest    string                   `json:"principal_digest"`
	Review             ScopedPermissionReviewV1 `json:"review"`
	ReviewDigest       string                   `json:"review_digest"`
	ConsentID          string                   `json:"consent_id"`
	ConsentProofDigest string                   `json:"consent_proof_digest"`
	ApprovedAt         time.Time                `json:"approved_at"`
}

func (g ScopedPermissionGrantV1) Validate() error {
	d, e := g.Review.ReviewDigest()
	if e != nil || g.Version != ScopedPermissionVersionV1 || !scopedPermissionIDV1.MatchString(g.GrantID) || !strings.HasPrefix(g.GrantID, "grant_") || !ValidEvidenceDigest(g.OwnerScopeDigest) || !ValidEvidenceDigest(g.PrincipalDigest) || g.ReviewDigest != d || !scopedPermissionIDV1.MatchString(g.ConsentID) || !strings.HasPrefix(g.ConsentID, "consent_") || !ValidEvidenceDigest(g.ConsentProofDigest) || g.ApprovedAt.Location() != time.UTC || !g.Review.ActiveAt(g.ApprovedAt) {
		return ErrScopedPermissionV1
	}
	return nil
}
func (g ScopedPermissionGrantV1) Digest() (string, error) {
	if g.Validate() != nil {
		return "", ErrScopedPermissionV1
	}
	return canonicaljson.Fingerprint("yifold-scoped-permission-grant-v1", g)
}

// ScopeKey intentionally omits GrantID, revision and review digest. Creating
// another grant ID or newer review cannot silently refill the shared P0 scope.
// A future explicit supersession protocol must preserve predecessor history.
func (g ScopedPermissionGrantV1) ScopeKey() (string, error) {
	if g.Validate() != nil {
		return "", ErrScopedPermissionV1
	}
	return canonicaljson.Fingerprint("yifold-scoped-permission-owner-scope-v1", struct {
		Owner, Kind, ID string
	}{g.OwnerScopeDigest, g.Review.ScopeKind, g.Review.ScopeID})
}
func EncodeScopedPermissionGrantV1(g ScopedPermissionGrantV1) ([]byte, error) {
	if g.Validate() != nil {
		return nil, ErrScopedPermissionV1
	}
	b, e := canonicaljson.Marshal(g)
	if e != nil || len(b) > ScopedPermissionMaxGrantBytesV1 {
		return nil, ErrScopedPermissionV1
	}
	return b, nil
}
func DecodeScopedPermissionGrantV1(b []byte) (ScopedPermissionGrantV1, error) {
	var g ScopedPermissionGrantV1
	if len(b) == 0 || len(b) > ScopedPermissionMaxGrantBytesV1 {
		return g, ErrScopedPermissionV1
	}
	n, e := canonicaljson.NormalizeObjectMembers(b)
	if e != nil || json.Unmarshal(n, &g) != nil {
		return ScopedPermissionGrantV1{}, ErrScopedPermissionV1
	}
	typed, e := EncodeScopedPermissionGrantV1(g)
	if e != nil || !bytes.Equal(n, typed) {
		return ScopedPermissionGrantV1{}, ErrScopedPermissionV1
	}
	return g, nil
}

// ScopedPermissionConsumptionV1 records the exact prior Ask, immediately following
// durable attempt-intent event, and reviewed
// selection. SourceProofDigest binds independently checked original event and
// argument evidence; this package cannot authenticate that physical source.
// Counts are burned before effects, regardless of unknown or failed results.
type ScopedPermissionConsumptionV1 struct {
	Subject              ScopedPermissionSubjectV1  `json:"subject"`
	TurnID               string                     `json:"turn_id"`
	OperationID          string                     `json:"operation_id"`
	AskSequence          uint64                     `json:"ask_sequence"`
	AskEventHash         string                     `json:"ask_event_hash"`
	AttemptSequence      uint64                     `json:"attempt_sequence"`
	AttemptEventHash     string                     `json:"attempt_event_hash"`
	OperationFingerprint string                     `json:"operation_fingerprint"`
	ArgumentsDigest      string                     `json:"arguments_digest"`
	SourceProofDigest    string                     `json:"source_proof_digest"`
	Tool                 string                     `json:"tool"`
	PatchPaths           []string                   `json:"patch_paths,omitempty"`
	PatchBytes           uint64                     `json:"patch_bytes,omitempty"`
	Program              *ScopedPermissionProgramV1 `json:"program,omitempty"`
}

func (c ScopedPermissionConsumptionV1) validate(g ScopedPermissionGrantV1) error {
	if !g.Review.ContainsSubject(c.Subject) || !scopedPermissionIDV1.MatchString(c.TurnID) || !scopedPermissionIDV1.MatchString(c.OperationID) || c.AskSequence == 0 || c.AskSequence >= 1<<53-1 || c.AttemptSequence != c.AskSequence+1 || !ValidEvidenceDigest(c.AskEventHash) || !ValidEvidenceDigest(c.AttemptEventHash) || c.AttemptEventHash == c.AskEventHash || !ValidEvidenceDigest(c.OperationFingerprint) || !ValidEvidenceDigest(c.ArgumentsDigest) || !ValidEvidenceDigest(c.SourceProofDigest) {
		return ErrScopedPermissionV1
	}
	switch c.Tool {
	case "apply_patch":
		if c.Program != nil || c.PatchBytes == 0 || len(c.PatchPaths) == 0 || len(c.PatchPaths) > 64 || c.PatchBytes > g.Review.Budget.MaxSinglePatchBytes {
			return ErrScopedPermissionV1
		}
		for i, p := range c.PatchPaths {
			if !g.Review.ContainsPatchPath(c.Subject.RunID, p) || (i > 0 && c.PatchPaths[i-1] >= p) {
				return ErrScopedPermissionV1
			}
		}
	case "exec_command":
		if c.Program == nil || len(c.PatchPaths) != 0 || c.PatchBytes != 0 || c.Program.SubjectRunID != c.Subject.RunID || c.Program.ArgumentsDigest != c.ArgumentsDigest || !g.Review.ContainsProgram(*c.Program) {
			return ErrScopedPermissionV1
		}
	default:
		return ErrScopedPermissionV1
	}
	return nil
}

type ScopedPermissionRevocationV1 struct {
	PrincipalDigest    string `json:"principal_digest"`
	ConsentID          string `json:"consent_id"`
	ConsentProofDigest string `json:"consent_proof_digest"`
}

func (r ScopedPermissionRevocationV1) validate(g ScopedPermissionGrantV1) bool {
	return r.PrincipalDigest == g.PrincipalDigest && scopedPermissionIDV1.MatchString(r.ConsentID) && strings.HasPrefix(r.ConsentID, "consent_") && r.ConsentID != g.ConsentID && ValidEvidenceDigest(r.ConsentProofDigest) && r.ConsentProofDigest != g.ConsentProofDigest
}

type ScopedPermissionHeadV1 struct {
	Sequence uint64 `json:"sequence"`
	Hash     string `json:"hash"`
}

func ScopedPermissionGenesisHeadV1(g ScopedPermissionGrantV1) (ScopedPermissionHeadV1, error) {
	d, e := g.Digest()
	if e != nil {
		return ScopedPermissionHeadV1{}, e
	}
	// Genesis is anchored to the original reviewed grant, not a shared empty hash.
	return ScopedPermissionHeadV1{Hash: d}, nil
}

type ScopedPermissionLedgerEventV1 struct {
	Version     int                            `json:"version"`
	GrantDigest string                         `json:"grant_digest"`
	Sequence    uint64                         `json:"sequence"`
	PrevHash    string                         `json:"prev_hash"`
	OccurredAt  time.Time                      `json:"occurred_at"`
	Consumption *ScopedPermissionConsumptionV1 `json:"consumption,omitempty"`
	Revocation  *ScopedPermissionRevocationV1  `json:"revocation,omitempty"`
	EventHash   string                         `json:"event_hash"`
}

func scopedPermissionEventHashV1(e ScopedPermissionLedgerEventV1) (string, error) {
	e.EventHash = ""
	return canonicaljson.Fingerprint("yifold-scoped-permission-ledger-event-v1", e)
}
func NewScopedPermissionLedgerEventV1(g ScopedPermissionGrantV1, head ScopedPermissionHeadV1, at time.Time, c *ScopedPermissionConsumptionV1, r *ScopedPermissionRevocationV1) (ScopedPermissionLedgerEventV1, error) {
	var zero ScopedPermissionLedgerEventV1
	digest, e := g.Digest()
	if e != nil || head.Sequence >= ScopedPermissionMaxLedgerEventsV1 || !ValidEvidenceDigest(head.Hash) || at.IsZero() || at.Location() != time.UTC || at.Before(g.ApprovedAt) || (c == nil) == (r == nil) {
		return zero, ErrScopedPermissionV1
	}
	if c != nil && (!g.Review.ActiveAt(at) || c.validate(g) != nil) || r != nil && !r.validate(g) {
		return zero, ErrScopedPermissionV1
	}
	ev := ScopedPermissionLedgerEventV1{Version: ScopedPermissionVersionV1, GrantDigest: digest, Sequence: head.Sequence + 1, PrevHash: head.Hash, OccurredAt: at, Consumption: c, Revocation: r}
	ev.EventHash, e = scopedPermissionEventHashV1(ev)
	if e != nil {
		return zero, e
	}
	// Strictly isolate caller aliases by round-tripping the exact typed event.
	b, e := EncodeScopedPermissionLedgerEventV1(ev)
	if e != nil {
		return zero, e
	}
	return DecodeScopedPermissionLedgerEventV1(b)
}
func EncodeScopedPermissionLedgerEventV1(e ScopedPermissionLedgerEventV1) ([]byte, error) {
	hash, err := scopedPermissionEventHashV1(e)
	if err != nil || e.Version != ScopedPermissionVersionV1 || e.Sequence == 0 || e.Sequence > ScopedPermissionMaxLedgerEventsV1 || !ValidEvidenceDigest(e.GrantDigest) || !ValidEvidenceDigest(e.PrevHash) || e.EventHash != hash || e.OccurredAt.IsZero() || e.OccurredAt.Location() != time.UTC || (e.Consumption == nil) == (e.Revocation == nil) {
		return nil, ErrScopedPermissionV1
	}
	b, err := canonicaljson.Marshal(e)
	if err != nil || len(b) > ScopedPermissionMaxEventBytesV1 {
		return nil, ErrScopedPermissionV1
	}
	return b, nil
}
func DecodeScopedPermissionLedgerEventV1(b []byte) (ScopedPermissionLedgerEventV1, error) {
	var e ScopedPermissionLedgerEventV1
	if len(b) == 0 || len(b) > ScopedPermissionMaxEventBytesV1 {
		return e, ErrScopedPermissionV1
	}
	n, err := canonicaljson.NormalizeObjectMembers(b)
	if err != nil || json.Unmarshal(n, &e) != nil {
		return ScopedPermissionLedgerEventV1{}, ErrScopedPermissionV1
	}
	typed, err := EncodeScopedPermissionLedgerEventV1(e)
	if err != nil || !bytes.Equal(n, typed) {
		return ScopedPermissionLedgerEventV1{}, ErrScopedPermissionV1
	}
	return e, nil
}

type ScopedPermissionLedgerSnapshotV1 struct {
	GrantDigest string                  `json:"grant_digest"`
	Head        ScopedPermissionHeadV1  `json:"head"`
	Usage       ScopedPermissionUsageV1 `json:"usage"`
}

// ProjectScopedPermissionLedgerV1 reconstructs only factual consumption and
// revocation. No cold projection can mint an affirmative approval.
func ProjectScopedPermissionLedgerV1(g ScopedPermissionGrantV1, events []ScopedPermissionLedgerEventV1) (ScopedPermissionLedgerSnapshotV1, error) {
	var zero ScopedPermissionLedgerSnapshotV1
	h, e := ScopedPermissionGenesisHeadV1(g)
	if e != nil || len(events) > ScopedPermissionMaxLedgerEventsV1 {
		return zero, ErrScopedPermissionV1
	}
	out := ScopedPermissionLedgerSnapshotV1{GrantDigest: h.Hash, Head: h}
	seenOperation := map[[2]string]bool{}
	seenJournalAnchors := map[string]bool{}
	seenProgram := map[[3]string]bool{}
	last := g.ApprovedAt
	for _, ev := range events {
		if _, e := EncodeScopedPermissionLedgerEventV1(ev); e != nil || ev.GrantDigest != out.GrantDigest || ev.Sequence != out.Head.Sequence+1 || ev.PrevHash != out.Head.Hash || ev.OccurredAt.Before(last) || out.Usage.Revoked {
			return zero, ErrScopedPermissionV1
		}
		if c := ev.Consumption; c != nil {
			if c.validate(g) != nil || !g.Review.ActiveAt(ev.OccurredAt) {
				return zero, ErrScopedPermissionV1
			}
			key := [2]string{c.Subject.RunID, c.OperationID}
			if seenOperation[key] || seenJournalAnchors[c.AskEventHash] || seenJournalAnchors[c.AttemptEventHash] {
				return zero, ErrScopedPermissionV1
			}
			seenOperation[key], seenJournalAnchors[c.AskEventHash], seenJournalAnchors[c.AttemptEventHash] = true, true, true
			var programs uint64
			if c.Program != nil {
				// A fixed selector is once-only even under a fresh Ask ID.
				p := *c.Program
				digest, err := canonicaljson.Fingerprint("yifold-scoped-permission-program-v1", p)
				if err != nil {
					return zero, err
				}
				k := [3]string{p.SubjectRunID, p.PlanDigest, digest}
				if seenProgram[k] {
					return zero, ErrScopedPermissionV1
				}
				seenProgram[k] = true
				programs = 1
			}
			if !g.Review.Budget.CanPreview(out.Usage, c.PatchBytes, programs) {
				return zero, ErrScopedPermissionV1
			}
			out.Usage.ConsumedActions++
			out.Usage.ConsumedPatchBytes += c.PatchBytes
			out.Usage.ConsumedPrograms += programs
		} else {
			if ev.Revocation == nil || !ev.Revocation.validate(g) {
				return zero, ErrScopedPermissionV1
			}
			out.Usage.Revoked = true
		}
		last = ev.OccurredAt
		out.Head = ScopedPermissionHeadV1{Sequence: ev.Sequence, Hash: ev.EventHash}
	}
	return out, nil
}
