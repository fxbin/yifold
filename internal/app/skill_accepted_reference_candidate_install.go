package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// ReadAcceptedReferenceCandidateReviewFile reads the explicitly chosen V1 two-file proof only.
// Old single-file proof decoding is unchanged.
func ReadAcceptedReferenceCandidateReviewFile(path string) (WorkspaceSkillReferenceSourceReview, error) {
	var z WorkspaceSkillReferenceSourceReview
	raw, e := readAcceptedCandidateReviewBytes(path, true)
	if e != nil {
		return z, e
	}
	normalized, e := canonicaljson.Marshal(json.RawMessage(raw))
	if e != nil {
		return z, ErrTaskConflict
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&z) != nil || dec.Decode(new(any)) != io.EOF {
		return WorkspaceSkillReferenceSourceReview{}, ErrTaskConflict
	}
	exact, e := canonicaljson.Marshal(z)
	if e != nil || !bytes.Equal(normalized, exact) || !referenceInstallQuery(z).Valid() || !z.ReviewOnly || z.Version != 1 || len(z.Files) != 2 {
		return WorkspaceSkillReferenceSourceReview{}, ErrTaskConflict
	}
	return z, nil
}
func referenceInstallQuery(original WorkspaceSkillReferenceSourceReview) WorkspaceSkillReferenceSourceQuery {
	return WorkspaceSkillReferenceSourceQuery{WorkspaceSkillCandidateSourceQuery: WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: original.WorkspaceSkillCandidateInstallSelection, SourceTaskID: original.Source.TaskID, SourceTaskRevision: original.Source.TaskRevision, SourceCriterionID: original.Source.CriterionID}}
}

// InstallAcceptedWorkspaceSkillReferenceCandidateDisabled rechecks the original V1 proof
// under the existing workspace and publication locks. It does not adopt implicit execution/enable authority.
func (service Service) InstallAcceptedWorkspaceSkillReferenceCandidateDisabled(ctx context.Context, input TaskScope, original WorkspaceSkillReferenceSourceReview, confirmPackage string) (WorkspaceSkillCandidateInstallSelection, error) {
	var zero WorkspaceSkillCandidateInstallSelection
	if ctx == nil || ctx.Err() != nil || !original.ReviewOnly || original.Version != 1 || len(original.Files) != 2 || !contract.ValidEvidenceDigest(confirmPackage) || confirmPackage != original.PackageDigest || config.Validate(input.Config) != nil || input.Config.Preset != config.PresetCoding || input.Config.Skills == nil || !input.Config.Skills.Enabled {
		return zero, ErrTaskConflict
	}
	q := referenceInstallQuery(original)
	if !q.Valid() {
		return zero, ErrTaskConflict
	}
	w, wi, e := reviewedSkillPhysicalDirectory(input.Workspace)
	if e != nil || w != input.Workspace {
		return zero, ErrTaskConflict
	}
	s, si, e := reviewedSkillPhysicalDirectory(input.StateDir)
	if e != nil || s != input.StateDir {
		return zero, ErrTaskConflict
	}
	scope, hash, e := taskMemoryScope(input)
	if e != nil || scope.Workspace != w || scope.StateDir != s || hash != q.WorkspaceHash {
		return zero, ErrTaskConflict
	}
	if e = rejectResidentMiniMaxReservedMutationV1(scope.StateDir); e != nil {
		return zero, e
	}
	check := func() error {
		if ctx.Err() != nil || !reviewedSkillSameDirectory(w, wi) || !reviewedSkillSameDirectory(s, si) {
			return ErrTaskConflict
		}
		fresh, e := service.ReviewWorkspaceSkillReferenceSource(ctx, scope, q)
		if e != nil || !reflect.DeepEqual(fresh, original) || !reviewedSkillSameDirectory(w, wi) || !reviewedSkillSameDirectory(s, si) {
			return ErrTaskConflict
		}
		return ctx.Err()
	}
	if e = check(); e != nil {
		return zero, e
	}
	lease, e := acquireWorkspaceLock(s, hash)
	if e != nil {
		return zero, e
	}
	defer lease.Release()
	if e = rejectResidentMiniMaxReservedMutationV1(scope.StateDir); e != nil {
		return zero, e
	}
	if e = check(); e != nil {
		return zero, e
	}
	return service.installWorkspaceSkillCandidateDisabledChecked(ctx, w, scope.Config, q.WorkspaceSkillCandidateInstallSelection, check)
}
