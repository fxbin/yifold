// [INPUT]: two explicitly selected original accepted Task criteria and one reviewed package digest.
// [OUTPUT]: same recorded authored bytes and actual selected target load; independent historical acceptance.
// [POS]: read-only replay; no current candidate, installation, configuration, provider, authority or causal claim.
package app

import (
	"context"
	"os"
	"reflect"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
)

type AcceptedSkillTransferTask struct {
	WorkspaceHash string `json:"workspace_hash"`
	TaskID        TaskID `json:"task_id"`
	TaskRevision  uint64 `json:"task_revision"`
	CriterionID   string `json:"criterion_id"`
}

func (s AcceptedSkillTransferTask) reuseQuery(name, digest string) AcceptedManualSkillReuseQuery {
	return AcceptedManualSkillReuseQuery{WorkspaceHash: s.WorkspaceHash, TaskID: s.TaskID, TaskRevision: s.TaskRevision, CriterionID: s.CriterionID, Name: name, PackageDigest: digest}
}

func (s AcceptedSkillTransferTask) matches(c AcceptedTaskCriterion) bool {
	return s.WorkspaceHash == c.WorkspaceHash && s.TaskID == c.TaskID && s.TaskRevision == c.TaskRevision && s.CriterionID == c.CriterionID
}

// AcceptedSkillTransferQuery deliberately does not accept file paths, Run IDs,
// caller-supplied package bytes or assertions of benefit.
type AcceptedSkillTransferQuery struct {
	Name          string                    `json:"name"`
	PackageDigest string                    `json:"package_digest"`
	Source        AcceptedSkillTransferTask `json:"source"`
	Target        AcceptedSkillTransferTask `json:"target"`
}

func (q AcceptedSkillTransferQuery) Valid() bool {
	return q.Source.reuseQuery(q.Name, q.PackageDigest).Valid() && q.Target.reuseQuery(q.Name, q.PackageDigest).Valid() &&
		q.Source.WorkspaceHash != q.Target.WorkspaceHash && q.Source.TaskID != q.Target.TaskID
}

// AcceptedSkillTransferReceipt joins two independently verified historical
// observations. AuthorHistory is reconstructed from the original accepted
// author Task; it does not read or assert the current B68 candidate state or
// that a prior B68 review receipt was stored. Equal bytes do not prove the
// actual copy/install provenance, benefit, model receipt or future authority.
type AcceptedSkillTransferReceipt struct {
	HistoricalOnly           bool                                `json:"historical_only"`
	SameRecordedSkillBytes   bool                                `json:"same_recorded_skill_bytes"`
	EffectNotMeasured        bool                                `json:"effect_not_measured"`
	AdoptionLineageNotProven bool                                `json:"adoption_lineage_not_proven"`
	AuthorHistory            WorkspaceSkillCandidateSourceReview `json:"author_history"`
	TargetReuse              AcceptedManualSkillReuseReceipt     `json:"target_reuse"`
}

// MatchesQuery checks the structure of an already verified receipt, not
// evidence authenticity. Only the service below independently reads history.
func (r AcceptedSkillTransferReceipt) MatchesQuery(q AcceptedSkillTransferQuery) bool {
	a, b := r.AuthorHistory, r.TargetReuse
	if !q.Valid() || !r.HistoricalOnly || !r.SameRecordedSkillBytes || !r.EffectNotMeasured || !r.AdoptionLineageNotProven ||
		!a.ReviewOnly || !b.HistoricalOnly || !b.EffectNotMeasured || !q.Source.matches(a.Source) || !q.Target.matches(b.Source) ||
		a.WorkspaceHash != q.Source.WorkspaceHash || a.Name != q.Name || b.Name != q.Name || a.PackageDigest != q.PackageDigest || b.PackageDigest != q.PackageDigest ||
		a.PackageFiles != 1 || a.PackageBytes != b.PackageBytes || a.SkillSHA256 != b.SkillSHA256 {
		return false
	}
	digest, e := skills.ReviewedSingleFileSkillPackageDigest(q.Name, a.SkillSHA256, a.PackageBytes)
	if e != nil || digest != q.PackageDigest {
		return false
	}
	seen := map[string]bool{}
	for _, id := range []string{string(a.WorkerRunID), string(a.ProgramRunID), a.Source.ReviewRunID, string(b.WorkerRunID), string(b.ProgramRunID), b.Source.ReviewRunID} {
		if id == "" || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

type acceptedSkillTransferScope struct {
	scope                    TaskScope
	hash                     string
	workspaceInfo, stateInfo os.FileInfo
}

// Force historical Defaults; even a direct caller's supplied runtime config
// cannot turn this query into loading present-day config or selecting tools.
func pinAcceptedSkillTransferScope(input TaskScope, want string) (acceptedSkillTransferScope, error) {
	var zero acceptedSkillTransferScope
	workspace, wi, e := reviewedSkillPhysicalDirectory(input.Workspace)
	if e != nil || workspace != input.Workspace {
		return zero, ErrTaskUnverified
	}
	state, si, e := reviewedSkillPhysicalDirectory(input.StateDir)
	if e != nil || state != input.StateDir {
		return zero, ErrTaskUnverified
	}
	scope, hash, e := taskMemoryScope(TaskScope{Workspace: workspace, StateDir: state, Config: config.Defaults()})
	if e != nil || scope.Workspace != workspace || scope.StateDir != state || hash != want {
		return zero, ErrTaskUnverified
	}
	return acceptedSkillTransferScope{scope: scope, hash: hash, workspaceInfo: wi, stateInfo: si}, nil
}
func (s acceptedSkillTransferScope) current() bool {
	return reviewedSkillSameDirectory(s.scope.Workspace, s.workspaceInfo) && reviewedSkillSameDirectory(s.scope.StateDir, s.stateInfo)
}

// ReadAcceptedSkillTransfer verifies original author and target at both
// boundaries, using the target's actual historical load to derive exact bytes.
// Both evidence sets are sampled twice, not joined from caller-supplied facts.
func (service Service) ReadAcceptedSkillTransfer(ctx context.Context, sourceScope, targetScope TaskScope, q AcceptedSkillTransferQuery) (AcceptedSkillTransferReceipt, error) {
	var zero AcceptedSkillTransferReceipt
	if ctx == nil || ctx.Err() != nil || !q.Valid() {
		return zero, ErrTaskUnverified
	}
	a, e := pinAcceptedSkillTransferScope(sourceScope, q.Source.WorkspaceHash)
	if e != nil {
		return zero, ErrTaskUnverified
	}
	b, e := pinAcceptedSkillTransferScope(targetScope, q.Target.WorkspaceHash)
	if e != nil || os.SameFile(a.workspaceInfo, b.workspaceInfo) {
		return zero, ErrTaskUnverified
	}
	current := func() bool { return ctx.Err() == nil && a.current() && b.current() }
	sample := func() (AcceptedSkillTransferReceipt, error) {
		if !current() {
			return zero, ErrTaskUnverified
		}
		target, e := service.ReadAcceptedManualSkillReuse(ctx, b.scope, q.Target.reuseQuery(q.Name, q.PackageDigest))
		if e != nil || !current() {
			return zero, ErrTaskUnverified
		}
		sourceQuery := WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: WorkspaceSkillCandidateInstallSelection{
			WorkspaceHash: a.hash, Name: q.Name, PackageDigest: q.PackageDigest, PackageFiles: 1, PackageBytes: target.PackageBytes},
			SourceTaskID: q.Source.TaskID, SourceTaskRevision: q.Source.TaskRevision, SourceCriterionID: q.Source.CriterionID}
		if !sourceQuery.Valid() {
			return zero, ErrTaskUnverified
		}
		author, e := service.readWorkspaceSkillCandidateSourceEvidence(ctx, a.scope, a.scope.StateDir, a.hash, sourceQuery, current, current)
		if e != nil || !current() {
			return zero, ErrTaskUnverified
		}
		out := AcceptedSkillTransferReceipt{HistoricalOnly: true, SameRecordedSkillBytes: true, EffectNotMeasured: true, AdoptionLineageNotProven: true, AuthorHistory: author, TargetReuse: target}
		if !out.MatchesQuery(q) {
			return zero, ErrTaskUnverified
		}
		return out, nil
	}
	first, e := sample()
	if e != nil {
		return zero, ErrTaskUnverified
	}
	second, e := sample()
	if e != nil || !current() || !reflect.DeepEqual(first, second) {
		return zero, ErrTaskUnverified
	}
	return second, nil
}
