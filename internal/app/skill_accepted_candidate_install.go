package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"unicode/utf8"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const acceptedCandidateReviewMaxBytes = 32 << 10

// ReadAcceptedCandidateReviewFile reads only the explicitly named original proof.
func ReadAcceptedCandidateReviewFile(path string) (WorkspaceSkillCandidateSourceReview, error) {
	var z WorkspaceSkillCandidateSourceReview
	raw, e := readAcceptedCandidateReviewBytes(path, false)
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
		return WorkspaceSkillCandidateSourceReview{}, ErrTaskConflict
	}
	exact, e := canonicaljson.Marshal(z)
	if e != nil || !bytes.Equal(normalized, exact) || !z.ReviewOnly || !z.WorkspaceSkillCandidateInstallSelection.Valid() {
		return WorkspaceSkillCandidateSourceReview{}, ErrTaskConflict
	}
	return z, nil
}

func readAcceptedCandidateReviewBytes(path string, literal bool) ([]byte, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ErrTaskConflict
	}
	parent, pi, e := reviewedSkillPhysicalDirectory(filepath.Dir(path))
	if e != nil || parent != filepath.Dir(path) {
		return nil, ErrTaskConflict
	}
	root, e := os.OpenRoot(parent)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	ri, e := root.Stat(".")
	if e != nil || !os.SameFile(ri, pi) {
		return nil, ErrTaskConflict
	}
	name := filepath.Base(path)
	if literal {
		actual, e := acceptedJoinLiteralDirectoryV1(parent)
		if e != nil || !os.SameFile(actual, pi) || !acceptedJoinLiteralNameV1(root, name) {
			return nil, ErrTaskConflict
		}
	}
	before, e := root.Lstat(name)
	if e != nil || !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > acceptedCandidateReviewMaxBytes {
		return nil, ErrTaskConflict
	}
	f, e := hostctrl.OpenReceipt(root, name)
	if e != nil {
		return nil, e
	}
	opened, e := f.Stat()
	if e != nil || !os.SameFile(before, opened) || opened.Mode() != before.Mode() || opened.Size() != before.Size() {
		f.Close()
		return nil, ErrTaskConflict
	}
	raw, e := io.ReadAll(io.LimitReader(f, acceptedCandidateReviewMaxBytes+1))
	e = errors.Join(e, f.Close())
	after, ae := root.Lstat(name)
	if e != nil || ae != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) || int64(len(raw)) != before.Size() || !utf8.Valid(raw) || !reviewedSkillSameDirectory(parent, pi) {
		return nil, ErrTaskConflict
	}
	if literal {
		actual, e := acceptedJoinLiteralDirectoryV1(parent)
		if e != nil || !os.SameFile(actual, pi) || !acceptedJoinLiteralNameV1(root, name) {
			return nil, ErrTaskConflict
		}
	}
	return raw, nil
}

// InstallAcceptedWorkspaceSkillCandidateDisabled requires explicit original
// accepted-source proof, holds normal workspace coordination during publication,
// and never runs or enables the skill.
func (service Service) InstallAcceptedWorkspaceSkillCandidateDisabled(ctx context.Context, input TaskScope, original WorkspaceSkillCandidateSourceReview, confirmPackage string) (WorkspaceSkillCandidateInstallSelection, error) {
	var z WorkspaceSkillCandidateInstallSelection
	if ctx == nil || ctx.Err() != nil || !original.ReviewOnly || !contract.ValidEvidenceDigest(confirmPackage) || confirmPackage != original.PackageDigest || config.Validate(input.Config) != nil || input.Config.Preset != config.PresetCoding || input.Config.Skills == nil || !input.Config.Skills.Enabled {
		return z, ErrTaskConflict
	}
	q := WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: original.WorkspaceSkillCandidateInstallSelection, SourceTaskID: original.Source.TaskID, SourceTaskRevision: original.Source.TaskRevision, SourceCriterionID: original.Source.CriterionID}
	if !q.Valid() {
		return z, ErrTaskConflict
	}
	w, wi, e := reviewedSkillPhysicalDirectory(input.Workspace)
	if e != nil || w != input.Workspace {
		return z, ErrTaskConflict
	}
	s, si, e := reviewedSkillPhysicalDirectory(input.StateDir)
	if e != nil || s != input.StateDir {
		return z, ErrTaskConflict
	}
	scope, hash, e := taskMemoryScope(input)
	if e != nil || scope.Workspace != w || scope.StateDir != s || hash != q.WorkspaceHash {
		return z, ErrTaskConflict
	}
	if e = rejectResidentMiniMaxReservedMutationV1(scope.StateDir); e != nil {
		return z, e
	}
	check := func() error {
		if ctx.Err() != nil || !reviewedSkillSameDirectory(w, wi) || !reviewedSkillSameDirectory(s, si) {
			return ErrTaskConflict
		}
		fresh, e := service.ReviewWorkspaceSkillCandidateSource(ctx, scope, q)
		if e != nil || !reflect.DeepEqual(fresh, original) || !reviewedSkillSameDirectory(w, wi) || !reviewedSkillSameDirectory(s, si) {
			return ErrTaskConflict
		}
		return ctx.Err()
	}
	// Read-only reject before acquiring an operational lock.
	if e = check(); e != nil {
		return z, e
	}
	lease, e := acquireWorkspaceLock(s, hash)
	if e != nil {
		return z, e
	}
	defer lease.Release()
	if e = rejectResidentMiniMaxReservedMutationV1(scope.StateDir); e != nil {
		return z, e
	}
	if e = check(); e != nil {
		return z, e
	}
	return service.installWorkspaceSkillCandidateDisabledChecked(ctx, w, scope.Config, q.WorkspaceSkillCandidateInstallSelection, check)
}
