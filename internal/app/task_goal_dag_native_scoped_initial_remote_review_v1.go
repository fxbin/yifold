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
	"reflect"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/provider"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// The caller's reviewed trial manifest is a factual input. This slice cannot
// verify external binary/source approval, create an admission, resolve a key,
// launch a provider, or turn a review into a live send permit.
type goalDAGNativeScopedRemoteTrialFactsV1 struct {
	TrialID, SourceDigest, BinaryDigest, FixtureDigest, HumanReviewDigest string
	ReviewedAt, ExpiresAt                                                 time.Time
}
type goalDAGNativeScopedRemoteReviewAuthV1 func(context.Context, goalDAGNativeInitialRemoteReviewV1) error

type goalDAGNativeScopedRemoteReviewObservationV1 struct {
	self                    *goalDAGNativeScopedRemoteReviewObservationV1
	original                *goalDAGParentScopedOwnerV1
	trial                   goalDAGNativeScopedRemoteTrialFactsV1
	review                  goalDAGNativeInitialRemoteReviewV1
	childIndex              int
	childLock, providerLock os.FileInfo
	observed                atomic.Bool
}

func goalDAGNativeScopedRemoteAdmissionLockPathV1(child goalDAGObservedScopeV1) string {
	return filepath.Join(child.scope.StateDir, "workspaces", safeWorkspaceDir(child.hash), "provider-admission.lock")
}

// Maintainer decisions can supersede while the workspace lease is held.
// Reuse this existing mutation lock, never create a directory or lock file
// for prospective review. Actual decision/evidence remain the native store.
func goalDAGNativeScopedRemoteAdmissionSealV1(ctx context.Context, child goalDAGObservedScopeV1, cfg config.Config, lease *lock.Lock, pin os.FileInfo) (admissionCheckSeal, error) {
	var zero admissionCheckSeal
	path := goalDAGNativeScopedRemoteAdmissionLockPathV1(child)
	if ctx == nil || ctx.Err() != nil || child.recheck() != nil || !goalDAGNativeInitialWireFileV1(pin) ||
		lease == nil || lease.RequireExistingPinned(path, pin) != nil || cfg.Provider.Admission != config.ProviderAdmissionRequired {
		return zero, ErrTaskConflict
	}
	profile, pf, e := admissionProfile(cfg)
	if e != nil {
		return zero, ErrTaskConflict
	}
	rows, e := readProviderAdmissionPartitionPinned(child.scope.StateDir, child.hash, pf)
	if e != nil || len(rows) == 0 {
		return zero, ErrTaskConflict
	}
	head, e := provider.ResolveChainHead(rows)
	if e != nil || head == nil || head.Decision != provider.DecisionAdmitted ||
		head.Binding.RequestProfileFingerprint != pf || head.Binding.ConfigFingerprint != cfg.Fingerprint() ||
		!contract.ValidEvidenceDigest(head.DecisionFingerprint) || !contract.ValidEvidenceDigest(head.EvidenceFingerprint) {
		return zero, ErrTaskConflict
	}
	ev, e := readProviderAdmissionEvidencePinned(child.scope.StateDir, child.hash, head.EvidenceFingerprint)
	if e != nil || ev.Selection != profile.Selection || ev.EvidenceFingerprint != head.EvidenceFingerprint ||
		ev.Outcome != provider.EvidenceOutcomeCompleted || ev.Observations.ToolRoundtrip != provider.RoundtripOK ||
		ev.Observations.UsageStreamed != provider.ObservationObservedTrue || ev.Observations.StopReasonsState != provider.StateObserved ||
		len(ev.Observations.StopReasons) == 0 || ev.ProbedAt.After(head.DecidedAt) || head.DecidedAt.After(time.Now().UTC()) {
		return zero, ErrTaskConflict
	}
	// Original current partition remains exact while the native mutation lock
	// is held. Old weaker admitted records are still visible, not upgraded.
	again, e := readProviderAdmissionPartitionPinned(child.scope.StateDir, child.hash, pf)
	if e != nil || !reflect.DeepEqual(again, rows) || ctx.Err() != nil || head.DecidedAt.After(time.Now().UTC()) || child.recheck() != nil || lease.RequireExistingPinned(path, pin) != nil {
		return zero, ErrTaskConflict
	}
	return admissionCheckSeal{ProfileFingerprint: pf, DecisionFingerprint: head.DecisionFingerprint, EvidenceFingerprint: head.EvidenceFingerprint}, nil
}

func (s Service) goalDAGNativeScopedRemoteProspectiveParentV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, deadline time.Time) (retErr error) {
	if ctx == nil || ctx.Err() != nil || o == nil || o.self != o || o.claimUsed.Load() || o.held.Load() || !o.cohortBirthReviewedV1() ||
		o.intent == nil || o.intent.activation == nil || o.current.GoalDAGParentAuthority == nil {
		return ErrTaskConflict
	}
	a := o.intent.activation
	v, e := task.ReadGoalDAGParentCapacityV1(o.current)
	if e != nil || v.WindowV2 != nil || v.NativeScope == nil || !v.NativeScope.Selection.CohortBirthRequired || v.NativeScope.Birth != nil ||
		len(o.intent.review.Roster.Members) != 2 || v.Sequence != 3 || !time.Now().Before(deadline) ||
		!goalDAGNativeInitialWireAbsentV1(a.parent.scope.StateDir, a.parent.roots.files[1]) {
		return ErrTaskConflict
	}
	for _, child := range a.children {
		if !goalDAGNativeInitialWireAbsentV1(child.scope.StateDir, child.roots.files[1]) {
			return ErrTaskConflict
		}
	}
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	l, e := lock.AcquireExistingPinned(lp, a.locker)
	if e != nil {
		return ErrTaskConflict
	}
	defer func() { retErr = errors.Join(retErr, l.Release()) }()
	if o.checkCohortStageV1(ctx, s, l, o.current, 0, deadline) != nil || o.claimUsed.Load() || o.held.Load() {
		return ErrTaskConflict
	}
	return nil
}

func goalDAGNativeScopedRemoteOriginalMemberV1(o *goalDAGParentScopedOwnerV1) (goalDAGObservedScopeV1, GoalDAGNodeV1, task.GoalDAGParentNativeMemberV1, int, error) {
	var z goalDAGObservedScopeV1
	var zn GoalDAGNodeV1
	var zm task.GoalDAGParentNativeMemberV1
	if o == nil || o.intent == nil || o.intent.activation == nil || o.current.GoalDAGParentAuthority == nil || len(o.intent.review.Roster.Members) != 2 {
		return z, zn, zm, -1, ErrTaskConflict
	}
	a := o.intent.activation
	m := o.intent.review.Roster.Members[0]
	n, ok := goalDAGFindNodeV1(a.review.Graph, task.ID(m.Subject.TaskID))
	if !ok || m.Subject.Role != "worker" || m.PatchLeaf == nil || m.PatchLeaf.Mode != "create" || m.PatchLeaf.InitialPreimage != "absent" || len(a.items) != len(a.children) {
		return z, zn, zm, -1, ErrTaskConflict
	}
	for j, it := range a.items {
		if it.TaskID == n.TaskID {
			c := a.children[j]
			nd, e := n.Digest()
			if e != nil || nd != m.NodeDigest || c.hash != m.Subject.WorkspaceHash || c.physical != m.PhysicalScopeDigest || n.Plan.Digest != m.ReviewedPlanDigest || m.Subject.TaskRevision != n.Plan.TaskRevision+2 || c.recheck() != nil {
				return z, zn, zm, -1, ErrTaskConflict
			}
			return c, n, m, j, nil
		}
	}
	return z, zn, zm, -1, ErrTaskConflict
}

// Child, then the existing provider mutation lease. No parent lease is held;
// parent native review is checked independently before and after this phase.
func (s Service) goalDAGNativeScopedRemoteChildReviewV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, trial goalDAGNativeScopedRemoteTrialFactsV1, j int, childPin, providerPin os.FileInfo) (review goalDAGNativeInitialRemoteReviewV1, retErr error) {
	return s.goalDAGNativeScopedChildWireReviewV1(ctx, o, trial, j, childPin, providerPin, nil)
}

func (s Service) goalDAGNativeScopedChildWireReviewV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, trial goalDAGNativeScopedRemoteTrialFactsV1, j int, childPin, providerPin os.FileInfo, fixture *goalDAGNativeInitialCredentialedLoopbackV1) (review goalDAGNativeInitialRemoteReviewV1, retErr error) {
	child, n, m, k, e := goalDAGNativeScopedRemoteOriginalMemberV1(o)
	if e != nil || j != k || !goalDAGNativeInitialWireFileV1(childPin) || !goalDAGNativeInitialWireFileV1(providerPin) ||
		!goalDAGNativeInitialWireDirV1(child.roots.files[1]) {
		return review, ErrTaskConflict
	}
	lp := workspaceLockPath(child.scope.StateDir, child.hash)
	l, e := lock.AcquireExistingPinned(lp, childPin)
	if e != nil {
		return review, ErrTaskConflict
	}
	defer func() { retErr = errors.Join(retErr, l.Release()) }()
	dp := goalDAGNativeScopedRemoteAdmissionLockPathV1(child)
	dl, e := lock.AcquireExistingPinned(dp, providerPin)
	if e != nil {
		return review, ErrTaskConflict
	}
	defer func() { retErr = errors.Join(retErr, dl.Release()) }()
	if l.RequireExistingPinned(lp, childPin) != nil || child.recheck() != nil ||
		goalDAGAttachmentChildHistoryClearV1(ctx, child) != nil || goalDAGAttachmentNoJournalV1(child) != nil ||
		!goalDAGNativeInitialWireAbsentV1(child.scope.StateDir, child.roots.files[1]) {
		return review, ErrTaskConflict
	}
	ref, e := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(child.scope.StateDir, child.hash), child.hash, workflow.DefinitionID(n.Definition.ID))
	if e != nil || ref.Revision != n.Definition.Revision || !reflect.DeepEqual(ref.Artifact, n.Definition.Artifact) {
		return review, ErrTaskConflict
	}
	def, e := readWorkflowDefinitionArtifact(child.scope.StateDir, child.hash, ref)
	if e != nil || len(def.Nodes) != 4 || def.Nodes[0].CapabilityProfile != WorkerCapabilityProfileFileEditOnly {
		return review, ErrTaskConflict
	}
	cfg, e := workflowConfiguredNode(child.scope.Config, &def, def.Nodes[0])
	if e != nil || cfg.Fingerprint() != m.Subject.ConfigFingerprint || nativeScopedInitialAskConfigCompatibleV1(cfg) != nil {
		return review, ErrTaskConflict
	}
	work, hash, e := workspaceFor(child.scope.Workspace, cfg)
	if e != nil || hash != child.hash || work.Root != child.scope.Workspace {
		return review, ErrTaskConflict
	}
	registry, e := tools.NewRegistry(presetTools(work, tools.ExecCommand{}, cfg.Preset, cfg.Tools)...)
	if e != nil {
		return review, ErrTaskConflict
	}
	fp, e := registry.Fingerprint()
	if e != nil || fp != m.Subject.ToolManifestDigest || !reflect.DeepEqual(registry.Names(), fileEditOnlyToolNames()) {
		return review, ErrTaskConflict
	}
	seal, e := goalDAGNativeScopedRemoteAdmissionSealV1(ctx, child, cfg, dl, providerPin)
	if e != nil {
		return review, ErrTaskConflict
	}
	system, user := engineDefinition(cfg).Instructions, workflowAgentPrompt(def.Nodes[0].Prompt, nil, nil)
	// B280 RunCreated applies native redaction before passing the original
	// task into Core. The prospective reviewed Task must be unchanged, not
	// retrospectively modified to match a digest.
	if system == "" || user == "" || !bytes.Equal(contract.Redact([]byte(system)), []byte(system)) || !bytes.Equal(contract.Redact([]byte(user)), []byte(user)) {
		return review, ErrTaskConflict
	}
	req := ports.ModelRequest{Model: cfg.Provider.Model, Messages: []ports.Message{{Role: "system", Content: system}, {Role: "user", Content: user}}, Tools: registry.Specs()}
	// The prospective body has no AttemptID in its wire JSON. The eventual
	// durable seq4 Attempt is independently rechecked at actual launch.
	attempt := ports.ModelAttempt{RunID: domain.RunID(m.Subject.RunID), ID: domain.AttemptID("attempt_prospective_only"), RemainingOutput: cfg.Budget.MaxOutputTokens}
	raw, e := goalDAGNativeInitialWireExpectedV1(cfg, req, attempt, system, user, registry.Specs())
	if e != nil {
		return review, ErrTaskConflict
	}
	digest := func(raw []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) }
	maxReq := cfg.Budget.MaxOutputTokens
	if g := cfg.Provider.Generation; g != nil && g.MaxOutputTokens != nil {
		maxReq = min(maxReq, *g.MaxOutputTokens)
	}
	a := o.intent.activation
	mandate := o.current.GoalDAGParentAuthority.Mandate
	f := goalDAGNativeInitialRemoteReviewFactsV1{Version: 1, TrialID: trial.TrialID, SourceDigest: trial.SourceDigest, BinaryDigest: trial.BinaryDigest, FixtureDigest: trial.FixtureDigest,
		GraphDigest: a.review.GraphDigest, MandateDigest: mandate.MandateDigest, RosterDigest: o.intent.review.Roster.Digest,
		// This is the prospective B258 selected review, NOT the dynamic
		// B229 claim+head selection digest formed after native claim.
		SelectionDigest: o.intent.review.SelectionReviewDigest,
		Subject:         m.Subject, CreationEventID: m.CreationEventID, ReviewedPlanDigest: m.ReviewedPlanDigest, PhysicalScopeDigest: m.PhysicalScopeDigest,
		LiteralPath: m.PatchLeaf.Path, LiteralMode: m.PatchLeaf.Mode, InitialPreimage: m.PatchLeaf.InitialPreimage,
		MaxRequests: 1, MaxInputTokens: cfg.Budget.MaxInputTokens, MaxOutputTokens: cfg.Budget.MaxOutputTokens, MaxRequestOutputTokens: maxReq,
		ReviewedAt: trial.ReviewedAt, ExpiresAt: trial.ExpiresAt, HumanReviewDigest: trial.HumanReviewDigest,
		SystemPromptDigest: digest([]byte(system)), TaskPromptDigest: digest([]byte(user)), RequestCanonicalBodyDigest: digest(raw), RequestCanonicalBodyBytes: len(raw)}
	review, e = newGoalDAGNativeInitialReviewedWireFactsV1(cfg, f, seal, time.Now().UTC(), fixture)
	if e != nil || !review.matchesInitialRequest(cfg, req, attempt, system, user, registry.Specs()) {
		return goalDAGNativeInitialRemoteReviewV1{}, ErrTaskConflict
	}
	second, e := goalDAGNativeScopedRemoteAdmissionSealV1(ctx, child, cfg, dl, providerPin)
	if e != nil || second != seal || l.RequireExistingPinned(lp, childPin) != nil || child.recheck() != nil ||
		goalDAGAttachmentChildHistoryClearV1(ctx, child) != nil || goalDAGAttachmentNoJournalV1(child) != nil {
		return goalDAGNativeInitialRemoteReviewV1{}, ErrTaskConflict
	}
	return review, nil
}

func (s Service) newGoalDAGNativeScopedRemoteReviewObservationV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, trial goalDAGNativeScopedRemoteTrialFactsV1) (*goalDAGNativeScopedRemoteReviewObservationV1, error) {
	deadline, e := o.cohortDeadlineV1()
	if e != nil || trial.ReviewedAt.Before(o.grant.ApprovedAt) || trial.ExpiresAt.After(o.grant.Review.ExpiresAt) ||
		s.goalDAGNativeScopedRemoteProspectiveParentV1(ctx, o, deadline) != nil {
		return nil, ErrTaskConflict
	}
	child, _, _, j, e := goalDAGNativeScopedRemoteOriginalMemberV1(o)
	if e != nil {
		return nil, ErrTaskConflict
	}
	cl, e := scopedPermissionExistingLockV1(workspaceLockPath(child.scope.StateDir, child.hash))
	if e != nil {
		return nil, ErrTaskConflict
	}
	pl, e := scopedPermissionExistingLockV1(goalDAGNativeScopedRemoteAdmissionLockPathV1(child))
	if e != nil {
		return nil, ErrTaskConflict
	}
	x := &goalDAGNativeScopedRemoteReviewObservationV1{original: o, trial: trial, childIndex: j, childLock: cl, providerLock: pl}
	x.self = x
	x.review, e = s.goalDAGNativeScopedRemoteChildReviewV1(ctx, o, trial, j, cl, pl)
	if e != nil || s.goalDAGNativeScopedRemoteProspectiveParentV1(ctx, o, deadline) != nil {
		return nil, ErrTaskConflict
	}
	return x, nil
}

// Only returns the same re-observed facts. It does not create or expose a
// dispatch token. Callback is outside all leases, and a rejected/unknown or
// stale review cannot be replayed. Actual remote admission needs a later
// explicit private mode with a separate live dispatch owner.
func (s Service) confirmGoalDAGNativeScopedRemoteReviewObservationV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, x *goalDAGNativeScopedRemoteReviewObservationV1, digest string, auth goalDAGNativeScopedRemoteReviewAuthV1) (goalDAGNativeInitialRemoteReviewV1, error) {
	var zero goalDAGNativeInitialRemoteReviewV1
	if ctx == nil || ctx.Err() != nil || x == nil || x.self != x || o == nil || x.original != o || !contract.ValidEvidenceDigest(digest) || digest != x.review.Digest || auth == nil || !x.observed.CompareAndSwap(false, true) {
		return zero, ErrTaskConflict
	}
	// Snapshot the already reviewed values before the external callback.
	// A coherent recomputed review is not the original approved challenge.
	baseline, trial, childIndex, childPin, providerPin := x.review, x.trial, x.childIndex, x.childLock, x.providerLock
	defer x.observed.Store(true)
	unchanged := func() bool {
		return x.self == x && x.original == o && x.observed.Load() &&
			x.review.Digest == digest && baseline.Digest == digest &&
			reflect.DeepEqual(x.review, baseline) && x.trial == trial && x.childIndex == childIndex &&
			goalDAGParentScopedSameObjectV1(x.childLock, childPin) && goalDAGParentScopedSameObjectV1(x.providerLock, providerPin)
	}
	deadline, e := o.cohortDeadlineV1()
	if e != nil || !unchanged() {
		return zero, ErrTaskConflict
	}
	current := func() bool {
		if !unchanged() || s.goalDAGNativeScopedRemoteProspectiveParentV1(ctx, o, deadline) != nil {
			return false
		}
		r, e := s.goalDAGNativeScopedRemoteChildReviewV1(ctx, o, trial, childIndex, childPin, providerPin)
		return e == nil && reflect.DeepEqual(r, baseline) && s.goalDAGNativeScopedRemoteProspectiveParentV1(ctx, o, deadline) == nil && unchanged()
	}
	if !current() || auth(ctx, baseline) != nil || !current() {
		return zero, ErrTaskConflict
	}
	return baseline, nil
}
