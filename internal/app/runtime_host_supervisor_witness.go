package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
)

type SupervisorLaunchWitnessSlotV1 = host.SupervisorLaunchWitnessSlotV1
type SupervisorLaunchWitnessV1 = host.SupervisorLaunchWitnessV1
type SupervisorLaunchWitnessViewV1 = host.SupervisorLaunchWitnessViewV1

// SupervisorLaunchWitnessConfigV1只记下显式配置的原物理身份，不读取或传递配置正文。
type SupervisorLaunchWitnessConfigV1 struct {
	PathDigest string
	Identity   string
}

func CaptureSupervisorLaunchWitnessConfigV1(path string, info os.FileInfo) (SupervisorLaunchWitnessConfigV1, error) {
	p, i, e := host.SupervisorWitnessConfigIdentity(path, info)
	return SupervisorLaunchWitnessConfigV1{PathDigest: p, Identity: i}, e
}

// ReviewSupervisorLaunchWitnessSlotsV1在原有首启预检之外只冷核原准备与两段准入事实。
// 不创建宿主、Task或Run，返回值不构成派发权限。
func (service Service) ReviewSupervisorLaunchWitnessSlotsV1(ctx context.Context, input TaskScope, entries []RuntimeHostSupervisedAnchor) ([]SupervisorLaunchWitnessSlotV1, error) {
	if ctx == nil || ctx.Err() != nil || len(entries) < 1 || len(entries) > RuntimeHostSupervisedSlotMax || !goalDeferredConfigAllowed(input.Config) {
		return nil, ErrTaskConflict
	}
	scope, hash, e := input.resolve()
	if e != nil {
		return nil, e
	}
	slots := make([]SupervisorLaunchWitnessSlotV1, 0, len(entries))
	seenTask, seenWorkflow := map[string]bool{}, map[string]bool{}
	for _, entry := range entries {
		if seenTask[string(entry.Task)] || seenWorkflow[entry.Workflow] {
			return nil, ErrTaskConflict
		}
		seenTask[string(entry.Task)], seenWorkflow[entry.Workflow] = true, true
		budget, e := service.PreviewManualHostAcceptanceEntryV1(ctx, scope, entry)
		if e != nil {
			return nil, e
		}
		anchor := PreparedTaskBindingAnchor{TaskID: entry.Task, TaskRevision: entry.Revision, WorkflowID: workflow.ID(entry.Workflow), DefinitionRevision: entry.DefinitionRevision}
		read, e := service.ReadPreparedTaskBinding(ctx, scope, anchor)
		if e != nil || read.Status != "verified" || read.Facts == nil || read.Facts.PreparedTaskBindingAnchor != anchor || read.Facts.MaxModelRequests != budget || read.Facts.InstanceObservation != "not_observed" || !read.Facts.ConfigMatches {
			return nil, errors.Join(ErrTaskConflict, e)
		}
		v, e := service.GetTask(ctx, scope, entry.Task)
		if e != nil || !manualHostAcceptanceOrdinaryV1(v, scope, hash, entry, false) || v.Workflow != nil || v.WorkflowBinding.MaxModelRequests != budget ||
			v.WorkflowBinding.ReviewedPlanDigest != read.Facts.ReviewedPlanDigest || v.WorkflowBinding.DefinitionArtifact.SHA256 != read.Facts.FrozenArtifactDigest {
			return nil, errors.Join(ErrTaskConflict, e)
		}
		def, e := readWorkflowDefinitionArtifact(scope.StateDir, hash, taskWorkflowDefinitionRef(*v.WorkflowBinding))
		if e != nil {
			return nil, e
		}
		slot := SupervisorLaunchWitnessSlotV1{RuntimeHostSupervisedAnchor: entry, MaxModelRequests: budget,
			ReviewedPlanDigest: read.Facts.ReviewedPlanDigest, DefinitionArtifactSHA256: read.Facts.FrozenArtifactDigest, AcceptanceDigest: v.Definition.AcceptanceDigest}
		for _, node := range def.Nodes {
			if node.Kind != workflow.StepKindExecute && node.Kind != workflow.StepKindReview {
				continue
			}
			cfg, e := workflowConfiguredNode(scope.Config, &def, node)
			if e != nil {
				return nil, e
			}
			health, seal, e := checkAdmissionGateSnapshot(scope.StateDir, hash, cfg)
			if e != nil || !health.Admitted || !contract.ValidEvidenceDigest(seal.ProfileFingerprint) || !contract.ValidEvidenceDigest(seal.DecisionFingerprint) || !contract.ValidEvidenceDigest(seal.EvidenceFingerprint) {
				return nil, errors.Join(ErrTaskConflict, e)
			}
			digest, e := canonicaljson.Fingerprint("yifold.supervisor-witness-admission.v1", seal)
			if e != nil || !contract.ValidEvidenceDigest(digest) {
				return nil, errors.Join(ErrTaskConflict, e)
			}
			if node.Kind == workflow.StepKindExecute {
				if slot.WorkerAdmissionDigest != "" {
					return nil, ErrTaskConflict
				}
				slot.WorkerAdmissionDigest = digest
			} else {
				if slot.ReviewAdmissionDigest != "" {
					return nil, ErrTaskConflict
				}
				slot.ReviewAdmissionDigest = digest
			}
		}
		if slot.WorkerAdmissionDigest == "" || slot.ReviewAdmissionDigest == "" {
			return nil, ErrTaskConflict
		}
		latest, e := service.GetTask(ctx, scope, entry.Task)
		if e != nil || !reflect.DeepEqual(v, latest) {
			return nil, errors.Join(ErrTaskConflict, e)
		}
		slots = append(slots, slot)
	}
	return slots, ctx.Err()
}

// RecordSupervisorAcceptanceLaunchWitnessV1只将本次原已准备范围写入
// 已创建但尚未尝试任何槽的原宿主目录。原执行仍使用既有首启入口。
func (service Service) RecordSupervisorAcceptanceLaunchWitnessV1(ctx context.Context, input TaskScope, root *os.Root, hostID string, entries []RuntimeHostSupervisedAnchor, reviewed []SupervisorLaunchWitnessSlotV1, cfgPath string, cfgInfo os.FileInfo, configPin SupervisorLaunchWitnessConfigV1, started, deadline time.Time, timeout time.Duration) (string, error) {
	current, e := CaptureSupervisorLaunchWitnessConfigV1(cfgPath, cfgInfo)
	if e != nil || current != configPin || !contract.ValidEvidenceDigest(input.Config.Fingerprint()) {
		return "", ErrTaskConflict
	}
	slots, e := service.ReviewSupervisorLaunchWitnessSlotsV1(ctx, input, entries)
	if e != nil || !reflect.DeepEqual(reviewed, slots) {
		return "", errors.Join(ErrTaskConflict, e)
	}
	current, e = CaptureSupervisorLaunchWitnessConfigV1(cfgPath, cfgInfo)
	if e != nil || current != configPin {
		return "", ErrTaskConflict
	}
	control, e := ResolveRuntimeHostControlScope(input.Workspace, input.StateDir)
	if e != nil || control.Workspace != input.Workspace || control.StateDir != input.StateDir {
		return "", ErrTaskConflict
	}
	w := SupervisorLaunchWitnessV1{Version: 1, HostID: hostID, Mode: "wait_accepted", StartedAt: started.UTC(), Deadline: deadline.UTC(),
		RequestedTimeoutNS: int64(timeout), ConfigFingerprint: input.Config.Fingerprint(), ConfigIdentity: current.Identity, ConfigPathDigest: current.PathDigest, Slots: slots}
	return host.WriteSupervisorLaunchWitnessV1(ctx, control, root, w)
}

// ReadSupervisorAcceptanceLaunchWitnessV1只读取原宿主的历史发起见证。
func (Service) ReadSupervisorAcceptanceLaunchWitnessV1(ctx context.Context, workspace, state, id string) (SupervisorLaunchWitnessViewV1, error) {
	return host.ReadSupervisorLaunchWitnessV1(ctx, workspace, state, id)
}
