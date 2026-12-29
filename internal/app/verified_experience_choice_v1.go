//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

const verifiedExperienceChoiceMaxV1 = 16 << 10

// Metadata only. This is not a Workflow intent, authenticated consent, memory
// application, permission or Task acceptance. A future native dispatch must
// independently revalidate the source and bind its own first-run receipt.
type verifiedExperienceChoiceMaterialV1 struct {
	Version   int                                  `json:"version"`
	Kind      string                               `json:"kind"`
	Boundary  string                               `json:"boundary"`
	Reference memory.VerifiedExperienceReferenceV1 `json:"reference"`
}
type verifiedExperienceChoiceReceiptV1 struct {
	ReferenceDigest string       `json:"reference_digest"`
	Artifact        contract.Ref `json:"artifact"`
	ReviewOnly      bool         `json:"review_only"`
}

type verifiedExperienceChoiceV1 struct {
	self                     *verifiedExperienceChoiceV1
	spent                    atomic.Bool
	scope                    TaskScope
	source                   AcceptedRunExperienceSelectionV1
	target                   TaskID
	anchor                   TaskPlanReviewAnchor
	criterion                string
	topic                    *verifiedExperienceTopicSelectionV1
	reviewed                 memory.VerifiedExperienceReferenceV1
	lockPin, rootPin, shaPin os.FileInfo
}

// Private synthetic/host-only choice constructor. A matching digest is a
// selection, not proof of human identity, authentication or effect approval.
func (service Service) newVerifiedExperienceChoiceV1(ctx context.Context, scope TaskScope, source AcceptedRunExperienceSelectionV1, target TaskID, anchor TaskPlanReviewAnchor, criterion string, topic *verifiedExperienceTopicSelectionV1, reviewed memory.VerifiedExperienceReferenceV1, expected string) (*verifiedExperienceChoiceV1, error) {
	if ctx == nil || ctx.Err() != nil || reviewed.Validate() != nil || expected == "" || expected != reviewed.Digest {
		return nil, ErrRunExperiencePreviewV1
	}
	if topic != nil {
		copy := *topic
		topic = &copy
	}
	fresh, e := service.reviewVerifiedExperienceRecallV1(ctx, scope, source, target, anchor, criterion, topic)
	if e != nil || !reviewed.MatchesCurrentV1(fresh, time.Now().UTC()) {
		return nil, ErrRunExperiencePreviewV1
	}
	// Retain exact existing physical lock and artifact roots across selection/use.
	project, e := ResolveRunExperienceProjectScopeV1(scope)
	if e != nil {
		return nil, ErrRunExperiencePreviewV1
	}
	lockPath := workspaceLockPath(scope.StateDir, project.WorkspaceHash)
	lockPin, e := os.Lstat(lockPath)
	if e != nil {
		return nil, ErrRunExperiencePreviewV1
	}
	root := manifestArtifactRoot(scope.StateDir, project.WorkspaceHash)
	rootPin, e := projectVerificationPairPrivateDir(root)
	if e != nil {
		return nil, ErrRunExperiencePreviewV1
	}
	shaPin, e := projectVerificationPairPrivateDir(filepath.Join(root, "sha256"))
	if e != nil {
		return nil, ErrRunExperiencePreviewV1
	}
	// Store a new independent immutable reference, not the caller's pointers.
	c := &verifiedExperienceChoiceV1{scope: scope, source: source, target: target, anchor: anchor, criterion: criterion, topic: topic, reviewed: fresh, lockPin: lockPin, rootPin: rootPin, shaPin: shaPin}
	c.self = c
	return c, nil
}

func (service Service) writeVerifiedExperienceChoiceV1(ctx context.Context, c *verifiedExperienceChoiceV1) (out verifiedExperienceChoiceReceiptV1, err error) {
	var zero verifiedExperienceChoiceReceiptV1
	fail := func() (verifiedExperienceChoiceReceiptV1, error) { return zero, ErrRunExperiencePreviewV1 }
	if c == nil || c.self != c || !c.spent.CompareAndSwap(false, true) || ctx == nil || ctx.Err() != nil {
		return fail()
	}
	scope := c.scope
	s, e := ResolveRunExperienceProjectScopeV1(scope)
	if e != nil {
		return fail()
	}
	lockPath := workspaceLockPath(scope.StateDir, s.WorkspaceHash)
	lockPin := c.lockPin
	if lockPin == nil {
		return fail()
	}
	held, e := lock.AcquireExistingPinned(lockPath, lockPin)
	if e != nil {
		return fail()
	}
	defer func() {
		if releaseErr := held.Release(); releaseErr != nil {
			out = zero
			err = errors.Join(err, ErrRunExperiencePreviewV1, releaseErr)
		}
	}()
	// All native cooperating writers of the same project must respect this
	// existing lock. Topic/evidence callbacks are private read-only fact sources.
	verify := func() bool {
		if ctx.Err() != nil || held.RequireExistingPinned(lockPath, lockPin) != nil {
			return false
		}
		fresh, e := service.reviewVerifiedExperienceRecallV1(ctx, scope, c.source, c.target, c.anchor, c.criterion, c.topic)
		return e == nil && c.reviewed.MatchesCurrentV1(fresh, time.Now().UTC())
	}
	if !verify() {
		return fail()
	}
	material := verifiedExperienceChoiceMaterialV1{Version: 1, Kind: "verified_experience_reference", Boundary: "historical evidence only; revalidate current task; no authority or acceptance", Reference: c.reviewed}
	raw, e := canonicaljson.Marshal(material)
	if e != nil || len(raw) == 0 || len(raw) > verifiedExperienceChoiceMaxV1 {
		return fail()
	}
	// The generic content-addressed store redacts on write. This bounded
	// metadata must survive exactly; do not silently reinterpret changed bytes.
	expected, e := contract.EncodeRedactedJSON(material)
	if e != nil || !bytes.Equal(raw, expected) {
		return fail()
	}
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256(expected))
	root := manifestArtifactRoot(scope.StateDir, s.WorkspaceHash)
	path, e := experienceWorkflowRefPathV1(root, digest)
	if e != nil {
		return fail()
	}
	rootPin, e := projectVerificationPairPrivateDir(root)
	if e != nil || c.rootPin == nil || !os.SameFile(c.rootPin, rootPin) {
		return fail()
	}
	shaPath := filepath.Join(root, "sha256")
	shaPin, e := projectVerificationPairPrivateDir(shaPath)
	if e != nil || c.shaPin == nil || !os.SameFile(c.shaPin, shaPin) {
		return fail()
	}
	prefix := filepath.Dir(path)
	var prefixPin os.FileInfo
	if v, e := os.Lstat(prefix); e == nil {
		prefixPin, e = projectVerificationPairPrivateDir(prefix)
		if e != nil || !os.SameFile(v, prefixPin) {
			return fail()
		}
	} else if !os.IsNotExist(e) {
		return fail()
	}
	store := artifact.Store{Root: root, PreviewSize: verifiedExperienceChoiceMaxV1, MaxBytes: verifiedExperienceChoiceMaxV1}
	want := contract.Ref{SHA256: digest, Bytes: int64(len(expected)), MediaType: "application/json"}
	var existingPin os.FileInfo
	if _, e = os.Lstat(path); e == nil {
		pin, e := experienceArtifactFileV1(path)
		if e != nil || pin.Size() != want.Bytes {
			return fail()
		}
		existingPin = pin
		existing, e := store.OpenBounded(want, verifiedExperienceChoiceMaxV1)
		if e != nil || !bytes.Equal(existing, expected) {
			return fail()
		}
	} else if !os.IsNotExist(e) {
		return fail()
	}
	rootCurrent := func() bool {
		a, e := projectVerificationPairPrivateDir(root)
		if e != nil || !os.SameFile(rootPin, a) {
			return false
		}
		b, e := projectVerificationPairPrivateDir(shaPath)
		if e != nil || !os.SameFile(shaPin, b) {
			return false
		}
		if prefixPin != nil {
			v, e := projectVerificationPairPrivateDir(prefix)
			if e != nil || !os.SameFile(prefixPin, v) {
				return false
			}
		}
		return held.RequireExistingPinned(lockPath, lockPin) == nil
	}
	// Serialize with native workspace state; revalidate immediately before
	// publishing. A later unknown/readback drift retains the orphan artifact
	// without returning a receipt, retry, deletion or execution authority.
	if !verify() || !rootCurrent() {
		return fail()
	}
	// Recheck the exact absence/original existing objects at the cooperative
	// publication boundary. Existing bytes need no write, chmod or overwrite.
	if prefixPin == nil {
		if _, e = os.Lstat(prefix); !os.IsNotExist(e) {
			return fail()
		}
	}
	var ref contract.Ref
	if existingPin != nil {
		same, e := experienceArtifactFileV1(path)
		if e != nil || !sameExperienceFileV1(existingPin, same) {
			return fail()
		}
		ref = want
	} else {
		if _, e = os.Lstat(path); !os.IsNotExist(e) {
			return fail()
		}
		ref, e = store.Put(expected, "application/json")
		if e != nil {
			return fail()
		}
	}
	if e != nil || ref.SHA256 != want.SHA256 || ref.Bytes != want.Bytes || ref.MediaType != want.MediaType || !rootCurrent() {
		return fail()
	}
	v, e := projectVerificationPairPrivateDir(prefix)
	if e != nil {
		return fail()
	}
	if prefixPin == nil {
		prefixPin = v
	}
	pin, e := experienceArtifactFileV1(path)
	if e != nil || pin.Size() != want.Bytes || (existingPin != nil && !sameExperienceFileV1(existingPin, pin)) {
		return fail()
	}
	body, e := store.OpenBounded(ref, verifiedExperienceChoiceMaxV1)
	if e != nil || !bytes.Equal(body, expected) || !verify() || !rootCurrent() {
		return fail()
	}
	after, e := experienceArtifactFileV1(path)
	if e != nil || !sameExperienceFileV1(pin, after) {
		return fail()
	}
	// Preserve the actual content addressing but suppress even the metadata
	// preview in the receipt; only the reviewed bounded body is stored.
	ref.TruncatedPreview = ""
	return verifiedExperienceChoiceReceiptV1{ReferenceDigest: c.reviewed.Digest, Artifact: ref, ReviewOnly: true}, nil
}
