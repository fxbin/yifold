package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// WorkspaceSkillReferenceSourceQuery names one accepted task and an exact two-file package.
// The reference path is derived from original events, not a caller-provided path.
type WorkspaceSkillReferenceSourceQuery struct {
	WorkspaceSkillCandidateSourceQuery
}

func (q WorkspaceSkillReferenceSourceQuery) Valid() bool {
	a := q.WorkspaceSkillCandidateSourceQuery
	return a.WorkspaceSkillCandidateInstallSelection.Valid() && a.PackageFiles == 2 && a.PackageBytes <= 2*skills.SkillMaxInstructionsBytes &&
		taskDeliverySelectionTaskID.MatchString(string(a.SourceTaskID)) && a.SourceTaskRevision > 0 && a.SourceTaskRevision <= taskDeliverySelectionMaxJSInteger && skillCandidateSourceIdentifier(a.SourceCriterionID)
}

// WorkspaceSkillReferenceFileWitness contains only the relative path and original durable coordinates.
type WorkspaceSkillReferenceFileWitness struct {
	Path                 string `json:"path"`
	SHA256               string `json:"sha256"`
	Bytes                int64  `json:"bytes"`
	WorkerPatchSequence  uint64 `json:"worker_patch_sequence"`
	WorkerPatchEventHash string `json:"worker_patch_event_hash"`
	ReviewReadSequence   uint64 `json:"review_read_sequence"`
	ReviewReadEventHash  string `json:"review_read_event_hash"`
}

// WorkspaceSkillReferenceSourceReview is a separate read-only proof, not an install/activation token.
type WorkspaceSkillReferenceSourceReview struct {
	WorkspaceSkillCandidateInstallSelection
	Version               int                                  `json:"version"`
	ReviewOnly            bool                                 `json:"review_only"`
	Source                AcceptedTaskCriterion                `json:"source"`
	WorkerRunID           domain.RunID                         `json:"worker_run_id"`
	ProgramRunID          domain.RunID                         `json:"program_run_id"`
	ProgramEvidenceSHA256 string                               `json:"program_evidence_sha256"`
	CheckIDs              []string                             `json:"check_ids"`
	Files                 []WorkspaceSkillReferenceFileWitness `json:"files"`
}

// ReviewWorkspaceSkillReferenceSource verifies the exact current original two-file package
// against an independently accepted ordinary task. No installation, model or task mutation.
func (service Service) ReviewWorkspaceSkillReferenceSource(ctx context.Context, input TaskScope, q WorkspaceSkillReferenceSourceQuery) (WorkspaceSkillReferenceSourceReview, error) {
	var zero WorkspaceSkillReferenceSourceReview
	if ctx == nil || ctx.Err() != nil || !q.Valid() {
		return zero, ErrTaskUnverified
	}
	workspace, wi, err := reviewedSkillPhysicalDirectory(input.Workspace)
	if err != nil || workspace != input.Workspace {
		return zero, ErrTaskUnverified
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil || scope.Workspace != workspace || hash != q.WorkspaceHash {
		return zero, ErrTaskUnverified
	}
	state, si, err := reviewedSkillPhysicalDirectory(scope.StateDir)
	if err != nil || state != scope.StateDir {
		return zero, ErrTaskUnverified
	}
	parent := filepath.Join(workspace, "candidate-skill")
	pkg := filepath.Join(parent, q.Name)
	refdir := filepath.Join(pkg, "references")
	pp, pi, err := reviewedSkillPhysicalDirectory(parent)
	if err != nil || pp != parent {
		return zero, ErrTaskUnverified
	}
	kp, ki, err := reviewedSkillPhysicalDirectory(pkg)
	if err != nil || kp != pkg {
		return zero, ErrTaskUnverified
	}
	rp, ri, err := reviewedSkillPhysicalDirectory(refdir)
	if err != nil || rp != refdir {
		return zero, ErrTaskUnverified
	}
	current := func() bool {
		return ctx.Err() == nil && reviewedSkillSameDirectory(workspace, wi) && reviewedSkillSameDirectory(state, si) && reviewedSkillSameDirectory(parent, pi) && reviewedSkillSameDirectory(pkg, ki) && reviewedSkillSameDirectory(refdir, ri)
	}
	checkPackage := func() bool {
		if !current() {
			return false
		}
		r, e := service.ReviewWorkspaceSkillCandidate(ctx, workspace, scope.Config, q.Name)
		if e != nil || !q.matchesReview(r) || !current() {
			return false
		}
		strict, e := skills.ReviewWorkspaceReferenceSkillCandidate(workspace, wi, q.Name, openSkillPackageView)
		return e == nil && strict == q.packageReport() && current()
	}
	return service.readWorkspaceReferenceCandidateSourceEvidence(ctx, scope, state, hash, q, current, checkPackage)
}

// 已核对的物理源与包由调用方固定，历史核验不重新解释当前源配置。
func (service Service) readWorkspaceReferenceCandidateSourceEvidence(ctx context.Context, scope TaskScope, state, hash string, q WorkspaceSkillReferenceSourceQuery, current, checkPackage func() bool) (WorkspaceSkillReferenceSourceReview, error) {
	var zero WorkspaceSkillReferenceSourceReview
	if !checkPackage() {
		return zero, ErrTaskUnverified
	}
	core, err := service.readCandidateSourceCore(ctx, scope, state, hash, q.WorkspaceSkillCandidateSourceQuery, current)
	if err != nil {
		return zero, err
	}
	defer core.release()
	files, digest, ok := referenceCandidateWitnesses(q.Name, core.histories[0], core.histories[2], core.source.ReviewSequence)
	if !ok || digest != q.PackageDigest || files[0].Bytes+files[1].Bytes != q.PackageBytes {
		return zero, ErrTaskUnverified
	}
	fresh, err := service.GetTask(ctx, scope, q.SourceTaskID)
	if err != nil || !reflect.DeepEqual(core.view, fresh) || !checkPackage() {
		return zero, ErrTaskUnverified
	}
	return WorkspaceSkillReferenceSourceReview{WorkspaceSkillCandidateInstallSelection: q.WorkspaceSkillCandidateInstallSelection, Version: 1, ReviewOnly: true, Source: core.source, WorkerRunID: core.ids[0], ProgramRunID: core.ids[1], ProgramEvidenceSHA256: core.programSHA, CheckIDs: core.checks, Files: files}, nil
}

func referenceCandidateWitnesses(name string, worker, review []domain.Event, reviewTail uint64) ([]WorkspaceSkillReferenceFileWitness, string, bool) {
	prefix := "candidate-skill/" + name + "/"
	type entry struct {
		w   WorkspaceSkillReferenceFileWitness
		raw string
	}
	entries := map[string]entry{}
	for _, ev := range worker {
		if ev.Type == domain.EventOperationReconciled {
			return nil, "", false
		}
		if ev.Type != domain.EventOperationStarted {
			continue
		}
		if len(entries) >= 2 || ev.OperationID == nil {
			return nil, "", false
		}
		var p candidateSourceStart
		if json.Unmarshal(ev.Payload, &p) != nil || !strings.HasPrefix(p.PlannedPath, prefix) {
			return nil, "", false
		}
		rel := strings.TrimPrefix(p.PlannedPath, prefix)
		if rel != "SKILL.md" && !skills.ValidReviewedReferenceSkillPath(rel) {
			return nil, "", false
		}
		if _, exists := entries[rel]; exists {
			return nil, "", false
		}
		op, ok := candidateSourceOperationAt(worker, ev, "apply_patch")
		if !ok {
			return nil, "", false
		}
		var a struct {
			Arguments struct {
				Content *string `json:"content"`
			} `json:"arguments"`
		}
		if json.Unmarshal(op.proposed.Payload, &a) != nil || a.Arguments.Content == nil {
			return nil, "", false
		}
		raw := *a.Arguments.Content
		// The old single-operation verifier is reused on the complete original
		// operation subset after the full history has independently been verified.
		var subset []domain.Event
		for _, x := range worker {
			if x.OperationID != nil && *x.OperationID == *ev.OperationID {
				subset = append(subset, x)
			}
		}
		patch, sha, ok := candidateSourceWorkerPatch(subset, p.PlannedPath, int64(len(raw)))
		if !ok {
			return nil, "", false
		}
		read, ok := candidateSourceReviewRead(review, p.PlannedPath, sha, int64(len(raw)))
		if !ok || read.Seq >= reviewTail {
			return nil, "", false
		}
		entries[rel] = entry{WorkspaceSkillReferenceFileWitness{Path: rel, SHA256: sha, Bytes: int64(len(raw)), WorkerPatchSequence: patch.Seq, WorkerPatchEventHash: patch.EventHash, ReviewReadSequence: read.Seq, ReviewReadEventHash: read.EventHash}, raw}
	}
	main, ok := entries["SKILL.md"]
	if !ok || len(entries) != 2 {
		return nil, "", false
	}
	var ref entry
	for k, e := range entries {
		if k != "SKILL.md" {
			ref = e
		}
	}
	digest, err := skills.ReviewedReferenceSkillPackageDigest(name, main.raw, ref.w.Path, ref.raw)
	if err != nil || !contract.ValidEvidenceDigest(digest) {
		return nil, "", false
	}
	return []WorkspaceSkillReferenceFileWitness{main.w, ref.w}, digest, true
}
