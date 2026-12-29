package memory

import (
	"bytes"
	"encoding/json"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/domain"
	"reflect"
	"time"
	"unicode/utf8"
)

const VerifiedProcedureReadBeforeUpdateV1 = "read_before_reviewed_update_v1"

// Closed vocabulary, not an executable script, tool call, policy, permission,
// or raw source guidance. A successful observation is not proof of benefit.
func verifiedProcedureStepsV1() []string {
	return []string{
		"inspect_current_target",
		"bind_current_preimage",
		"make_only_current_reviewed_update",
		"run_current_frozen_checks",
		"require_independent_review",
		"stop_on_unknown",
	}
}

type VerifiedProcedureEvidenceV1 struct {
	ReadSucceeded   EventEvidenceRef `json:"read_succeeded"`
	UpdateSucceeded EventEvidenceRef `json:"update_succeeded"`
	ProgramVerified EventEvidenceRef `json:"program_verified"`
	ReviewHead      EventEvidenceRef `json:"review_head"`
}
type VerifiedProcedureV1 struct {
	Version         int                         `json:"version"`
	Kind            string                      `json:"kind"`
	ReviewOnly      bool                        `json:"review_only"`
	ReferenceDigest string                      `json:"reference_digest"`
	ScopeDigest     string                      `json:"scope_digest"`
	Evidence        VerifiedProcedureEvidenceV1 `json:"evidence"`
	Steps           []string                    `json:"steps"`
	Digest          string                      `json:"digest"`
}

func (p VerifiedProcedureV1) fingerprint() (string, error) {
	p.Digest = ""
	return canonicaljson.Fingerprint("yifold.verified-procedure.v1", p)
}
func NewVerifiedProcedureV1(r VerifiedExperienceReferenceV1, evidence VerifiedProcedureEvidenceV1, at time.Time) (VerifiedProcedureV1, error) {
	var zero VerifiedProcedureV1
	if !r.MatchesCurrentV1(r, at) || evidence.ReviewHead != r.Accepted.ReviewHead {
		return zero, ErrRunExperienceV1
	}
	p := VerifiedProcedureV1{Version: 1, Kind: VerifiedProcedureReadBeforeUpdateV1, ReviewOnly: true, ReferenceDigest: r.Digest, ScopeDigest: r.ScopeDigest, Evidence: evidence, Steps: verifiedProcedureStepsV1()}
	var err error
	p.Digest, err = p.fingerprint()
	if err != nil {
		return zero, err
	}
	if err = p.Validate(); err != nil {
		return zero, err
	}
	return p, nil
}
func (p VerifiedProcedureV1) Validate() error {
	e := p.Evidence
	if p.Version != 1 || p.Kind != VerifiedProcedureReadBeforeUpdateV1 || !p.ReviewOnly || !experienceDigest(p.ReferenceDigest) || !experienceDigest(p.ScopeDigest) || !reflect.DeepEqual(p.Steps, verifiedProcedureStepsV1()) {
		return ErrRunExperienceV1
	}
	for _, ref := range []EventEvidenceRef{e.ReadSucceeded, e.UpdateSucceeded, e.ProgramVerified, e.ReviewHead} {
		if !experienceNativeID(ref.RunID, "run") || !experienceEvent(ref, ref.RunID) {
			return ErrRunExperienceV1
		}
	}
	if e.ReadSucceeded.EventType != string(domain.EventOperationSucceeded) || e.UpdateSucceeded.EventType != string(domain.EventOperationSucceeded) || e.ProgramVerified.EventType != string(domain.EventVerificationFinished) || e.ReviewHead.EventType != string(domain.EventRunCompleted) || e.ReadSucceeded.RunID != e.UpdateSucceeded.RunID || e.ReadSucceeded.EventSeq >= e.UpdateSucceeded.EventSeq || e.ReadSucceeded.EventHash == e.UpdateSucceeded.EventHash || e.ProgramVerified.RunID == e.ReadSucceeded.RunID || e.ReviewHead.RunID == e.ReadSucceeded.RunID || e.ReviewHead.RunID == e.ProgramVerified.RunID {
		return ErrRunExperienceV1
	}
	d, err := p.fingerprint()
	if err != nil || d != p.Digest {
		return ErrRunExperienceV1
	}
	return nil
}
func DecodeVerifiedProcedureV1(raw []byte) (VerifiedProcedureV1, error) {
	var zero, p VerifiedProcedureV1
	if len(raw) == 0 || len(raw) > 16384 || !utf8.Valid(raw) {
		return zero, ErrRunExperienceV1
	}
	c, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil || json.Unmarshal(c, &p) != nil {
		return zero, ErrRunExperienceV1
	}
	typed, err := canonicaljson.Marshal(p)
	if err != nil || !bytes.Equal(c, typed) || p.Validate() != nil {
		return zero, ErrRunExperienceV1
	}
	return p, nil
}
func (p VerifiedProcedureV1) MatchesCurrentV1(r VerifiedExperienceReferenceV1, e VerifiedProcedureEvidenceV1, at time.Time) bool {
	current, err := NewVerifiedProcedureV1(r, e, at)
	return err == nil && p.Validate() == nil && reflect.DeepEqual(p, current)
}
