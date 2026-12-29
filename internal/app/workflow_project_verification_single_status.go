//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
)

type ProjectVerificationSingleStatus struct {
	Version                  int                                `json:"version"`
	LaunchID                 string                             `json:"launch_id"`
	ExpectedPlanDigest       string                             `json:"expected_plan_digest"`
	CriterionID              string                             `json:"criterion_id"`
	CheckID                  string                             `json:"check_id"`
	Status                   string                             `json:"status"`
	ObservationComplete      bool                               `json:"observation_complete"`
	IndexObserved            bool                               `json:"index_observed"`
	WorkspaceHash            string                             `json:"workspace_hash,omitempty"`
	StateScopeHash           string                             `json:"state_scope_hash,omitempty"`
	ClaimDigest              string                             `json:"claim_digest,omitempty"`
	ClaimRef                 *contract.Ref                      `json:"claim_ref,omitempty"`
	Terminal                 *ProjectVerificationSingleTerminal `json:"terminal,omitempty"`
	ReadOnly                 bool                               `json:"read_only"`
	HistoricalOnly           bool                               `json:"historical_only"`
	CurrentTaskVerified      bool                               `json:"current_task_verified"`
	CurrentWorkspaceVerified bool                               `json:"current_workspace_verified"`
	HostLiveness             string                             `json:"host_liveness"`
	ContainerLiveness        string                             `json:"container_liveness"`
	DispatchAuthorized       bool                               `json:"dispatch_authorized"`
	RecoveryAuthorized       bool                               `json:"recovery_authorized"`
	AcceptanceGranted        bool                               `json:"acceptance_granted"`
	TaskCompletionAuthorized bool                               `json:"task_completion_authorized"`
	MemoryWriteAuthorized    bool                               `json:"memory_write_authorized"`
}

func newProjectVerificationSingleStatusV1(req ProjectVerificationSingleReviewRequest) ProjectVerificationSingleStatus {
	v := ProjectVerificationSingleStatus{Version: 1, Status: "unavailable", ReadOnly: true, HistoricalOnly: true, HostLiveness: "not_observed", ContainerLiveness: "not_observed"}
	if validProjectVerificationSingleReviewRequestV1(req) {
		v.LaunchID = req.LaunchID
		v.ExpectedPlanDigest = req.ExpectedPlanDigest
		v.CriterionID = req.CriterionID
		v.CheckID = req.CheckID
	}
	return v
}

func projectVerificationSingleStatusSnapshotV1(ctx context.Context, reader projectVerificationPairReviewReader, scope TaskScope, hash, stateHash string, req ProjectVerificationSingleReviewRequest, records map[string]workflowsqlite.ScheduleContinuationRecord) (ProjectVerificationSingleStatus, error) {
	unavailable := newProjectVerificationSingleStatusV1(req)
	bad := func() (ProjectVerificationSingleStatus, error) { return unavailable, ErrStateCorrupt }
	if ctx == nil || ctx.Err() != nil || reader == nil || len(records) > workflowsqlite.ProjectVerificationPairReservationRecordLimit {
		return bad()
	}
	view := unavailable
	view.WorkspaceHash, view.StateScopeHash, view.Status = hash, stateHash, "not_observed"
	launches := map[string]bool{}
	for key := range records {
		prefix, id, ok := strings.Cut(key, ":")
		if !ok || (prefix != "start" && prefix != "result") || !workflow.DefinitionID(id).Valid() {
			return bad()
		}
		launches[id] = true
	}
	ids := make([]string, 0, len(launches))
	for id := range launches {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	containers, slots := map[string]bool{}, map[string]bool{}
	for _, id := range ids {
		if ctx.Err() != nil {
			return unavailable, ctx.Err()
		}
		start, found := records["start:"+id]
		if !found {
			return bad()
		}
		mode, e := projectVerificationReservationClaimModeV1(start)
		if e != nil {
			return bad()
		}
		_, settled := records["result:"+id]
		if mode != workflow.ProjectVerificationSingleModeV1 {
			claim, plan, ref, e := projectVerificationPairStatusHistoricalClaimV1(reader, start, id, hash, stateHash)
			if e != nil {
				return bad()
			}
			if settled {
				ev, e := readProjectVerificationPairReviewEvidence(reader, ProjectVerificationPairReviewRequest{LaunchID: id, ExpectedPlanDigest: claim.PlanDigest, CriterionID: plan.CriterionID}, hash, stateHash, records)
				if e != nil || ev.claimDigest != start.Digest || ev.terminal.ClaimRef != ref {
					return bad()
				}
				for _, cmd := range ev.results {
					if containers[cmd.Receipt.ContainerID] {
						return bad()
					}
					containers[cmd.Receipt.ContainerID] = true
				}
			}
			if id == req.LaunchID {
				return unavailable, ErrTaskConflict
			}
			continue
		}
		claim, plan, ref, e := projectVerificationSingleHistoricalClaimV1(reader, start, id, hash, stateHash)
		if e != nil || slots[claim.SlotDigest] {
			return bad()
		}
		slots[claim.SlotDigest] = true
		var terminal *ProjectVerificationSingleTerminal
		if settled {
			ev, e := readProjectVerificationSingleEvidenceV1(reader, ProjectVerificationSingleReviewRequest{LaunchID: id, ExpectedPlanDigest: claim.PlanDigest, CriterionID: claim.CriterionID, CheckID: claim.CheckID}, hash, stateHash, records)
			if e != nil || ev.claimDigest != start.Digest || ev.terminal.ClaimRef != ref || containers[ev.result.Receipt.ContainerID] {
				return bad()
			}
			containers[ev.result.Receipt.ContainerID] = true
			terminal = &ev.terminal
		}
		if id != req.LaunchID {
			continue
		}
		if claim.PlanDigest != req.ExpectedPlanDigest || claim.CriterionID != req.CriterionID || claim.CheckID != req.CheckID || plan.Baseline.ConfigFingerprint != scope.Config.Fingerprint() {
			return unavailable, ErrTaskConflict
		}
		commands, e := projectVerificationSingleCommandsV1(scope.Config)
		if e != nil || !reflect.DeepEqual(commands[claim.CheckID], plan.Command) {
			return unavailable, ErrTaskConflict
		}
		ask, e := projectVerificationSingleAskV1(scope, hash, plan)
		if e != nil || ask != claim.Approval {
			return unavailable, ErrTaskConflict
		}
		view.ClaimDigest, view.ClaimRef = start.Digest, &ref
		view.Status = "claim_recorded"
		if terminal != nil {
			view.Status = "results_recorded"
			view.Terminal = terminal
		}
	}
	if ctx.Err() != nil {
		return unavailable, ctx.Err()
	}
	view.ObservationComplete, view.IndexObserved = true, true
	return view, nil
}

// InspectWorkflowProjectVerificationSingleStatus may observe an unconfirmed
// claim; no result, liveness, recovery or acceptance is inferred from that.
func (Service) InspectWorkflowProjectVerificationSingleStatus(ctx context.Context, input TaskScope, req ProjectVerificationSingleReviewRequest) (out ProjectVerificationSingleStatus, err error) {
	unavailable := newProjectVerificationSingleStatusV1(req)
	if ctx == nil || ctx.Err() != nil || !validProjectVerificationSingleReviewRequestV1(req) {
		return unavailable, ErrTaskConflict
	}
	scope, hash, stateHash, e := projectVerificationPairScope(input)
	if e != nil {
		return unavailable, e
	}
	path, wi, e := reviewedSkillPhysicalDirectory(scope.Workspace)
	if e != nil || path != scope.Workspace {
		return unavailable, ErrTaskConflict
	}
	stable := func() bool {
		now, h, s, e := projectVerificationPairScope(input)
		canonical, actual, we := reviewedSkillPhysicalDirectory(scope.Workspace)
		return e == nil && we == nil && canonical == scope.Workspace && os.SameFile(wi, actual) && now.Workspace == scope.Workspace && now.StateDir == scope.StateDir && h == hash && s == stateHash && ctx.Err() == nil
	}
	db := filepath.Join(filepath.Dir(scope.databasePath(hash)), "project-verification-pair.db")
	before, e := projectVerificationPairPrivateFile(db)
	if errors.Is(e, os.ErrNotExist) {
		if projectVerificationPairStatusAbsentV1(scope, hash) != nil || !stable() || projectVerificationPairStatusAbsentV1(scope, hash) != nil {
			return unavailable, ErrTaskConflict
		}
		v := unavailable
		v.WorkspaceHash, v.StateScopeHash, v.Status, v.ObservationComplete = hash, stateHash, "not_observed", true
		return v, nil
	}
	if e != nil {
		return unavailable, e
	}
	store, e := openProjectVerificationPairStore(ctx, scope, hash, true)
	if e != nil {
		return unavailable, e
	}
	defer func() {
		if e := store.Close(); e != nil {
			out = unavailable
			err = errors.Join(err, e)
		}
	}()
	reader := projectVerificationPairReviewPrivateReader{scope: scope, hash: hash}
	first, e := store.ReadProjectVerificationPairReservationSnapshotV1(ctx)
	if e != nil || projectVerificationPairEmptyHistoryArtifactAbsentV1(scope, hash, first) != nil {
		return unavailable, ErrStateCorrupt
	}
	v, e := projectVerificationSingleStatusSnapshotV1(ctx, reader, scope, hash, stateHash, req, first)
	if e != nil {
		return unavailable, e
	}
	second, e := store.ReadProjectVerificationPairReservationSnapshotV1(ctx)
	if e != nil || !reflect.DeepEqual(first, second) || projectVerificationPairEmptyHistoryArtifactAbsentV1(scope, hash, second) != nil {
		return unavailable, ErrTaskConflict
	}
	confirmed, e := projectVerificationSingleStatusSnapshotV1(ctx, reader, scope, hash, stateHash, req, second)
	if e != nil || !reflect.DeepEqual(v, confirmed) || !stable() {
		return unavailable, ErrTaskConflict
	}
	after, e := projectVerificationPairPrivateFile(db)
	if e != nil || !projectVerificationPairStatusSameFileV1(before, after) {
		return unavailable, ErrTaskConflict
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(db + suffix); !errors.Is(e, os.ErrNotExist) {
			return unavailable, ErrStateCorrupt
		}
	}
	return confirmed, nil
}
