// 显式后台 Builder 启动只执行原未领取的 AutoJoin；不接管、重试或延长期限。
package app

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func builderAutoJoinHostInputPinsV1(s builderParallelScopeV1, c workflow.BuilderAgentParallelRootsClaimV1, reviewPath, configPath string) (rp, cp builderAutoJoinHostFilePinV1, homeIdentity, homePath string, err error) {
	if !goalWatchPlatformV1() || !s.unchanged() || !goalWatchOwnDirV1(s.workspaceInfo) ||
		!detachedObservationDirectoryInfo(s.stateInfo) || s.scope.Config.Fingerprint() != c.ConfigFingerprint ||
		hostctrl.PathWithin(s.scope.Workspace, reviewPath) || hostctrl.PathWithin(s.scope.Workspace, configPath) ||
		s.scope.Config.Provider.APIKeyEnv == "" || os.Getenv(s.scope.Config.Provider.APIKeyEnv) != "" {
		err = ErrTaskConflict
		return
	}
	var reviewed BuilderAgentParallelRootsReviewV1
	rp, reviewed, err = builderAutoJoinHostReviewedFileV1(reviewPath, c.ReviewDigest)
	if err != nil || !reflect.DeepEqual(reviewed.Claim, c) || reviewed.Workspace != s.scope.Workspace {
		err = ErrTaskConflict
		return
	}
	cp, _, err = builderAutoJoinHostFileV1(configPath, builderAutoJoinHostConfigLimitV1)
	if err != nil {
		return
	}
	reloaded, e := config.Load(configPath, config.Overrides{})
	again, _, ae := builderAutoJoinHostFileV1(configPath, builderAutoJoinHostConfigLimitV1)
	if e != nil || ae != nil || again != cp || reloaded.Fingerprint() != c.ConfigFingerprint ||
		!reflect.DeepEqual(reloaded, s.scope.Config) {
		err = ErrTaskConflict
		return
	}
	home, e := os.UserHomeDir()
	if e != nil {
		err = ErrTaskConflict
		return
	}
	physical, hi, e := reviewedSkillPhysicalDirectory(home)
	if e != nil || physical != home || !goalWatchOwnDirV1(hi) ||
		!goalWatchCredentialPathV1(s.scope.Workspace, ".agent") || !goalWatchCredentialPathV1(home, ".yifold") {
		err = ErrTaskConflict
		return
	}
	homeIdentity, homePath = goalWatchObjectIdentityV1(hi), residentDigest([]byte(home))
	againReview, _, e := builderAutoJoinHostReviewedFileV1(reviewPath, c.ReviewDigest)
	if e != nil || againReview != rp || !contract.ValidEvidenceDigest(homeIdentity) || !s.unchanged() {
		err = ErrTaskConflict
	}
	return
}

func builderAutoJoinHostBaseV1(s builderParallelScopeV1, create bool) (*os.Root, error) {
	if !goalWatchPlatformV1() || !s.unchanged() || !goalWatchOwnDirV1(s.workspaceInfo) || !detachedObservationDirectoryInfo(s.stateInfo) {
		return nil, ErrTaskConflict
	}
	control, e := ResolveRuntimeHostControlScope(s.scope.Workspace, s.scope.StateDir)
	if e != nil {
		return nil, e
	}
	base, e := control.OpenRuntimeHostControlBase(create)
	if e != nil {
		return nil, e
	}
	info, e := base.Stat(".")
	if e != nil || !detachedObservationDirectoryInfo(info) || !s.unchanged() {
		_ = base.Close()
		return nil, ErrTaskConflict
	}
	return base, nil
}

func builderAutoJoinHostPhysicalV1(base *os.Root, s builderParallelScopeV1, l builderAutoJoinHostLaunchV1) bool {
	if !s.unchanged() {
		return false
	}
	info, e := base.Stat(".")
	li, le := os.Lstat(workspaceLockPath(s.scope.StateDir, s.hash))
	if e != nil || le != nil || !detachedObservationDirectoryInfo(info) || !detachedObservationFileInfo(li) ||
		goalWatchObjectIdentityV1(info) != l.BaseIdentity || goalWatchObjectIdentityV1(li) != l.LockIdentity {
		return false
	}
	current, e := builderAutoJoinHostBaseV1(s, false)
	if e != nil {
		return false
	}
	defer current.Close()
	actual, e := current.Stat(".")
	return e == nil && detachedObservationDirectoryInfo(actual) && os.SameFile(info, actual) && s.unchanged()
}

func builderAutoJoinHostLeaseV1(s builderParallelScopeV1) (*lock.Lock, os.FileInfo, error) {
	path := workspaceLockPath(s.scope.StateDir, s.hash)
	info, e := os.Lstat(path)
	if e != nil || !detachedObservationFileInfo(info) || !s.unchanged() {
		return nil, nil, ErrTaskConflict
	}
	lease, e := lock.AcquireExistingPinned(path, info)
	return lease, info, e
}

// 原尚未派发的三个身份必须确实为空；不在这里创建任何 Run 或 Workflow。
func builderAutoJoinHostUnclaimedV1(ctx context.Context, s builderParallelScopeV1, c workflow.BuilderAgentParallelRootsClaimV1) error {
	st, e := openWorkflowStoreReadOnly(s.scope.StateDir, s.hash)
	if e != nil {
		_, le := os.Lstat(workflowDBPath(s.scope.StateDir, s.hash))
		if !errors.Is(e, ErrWorkflowNotFound) || !errors.Is(le, os.ErrNotExist) {
			return ErrTaskConflict
		}
	} else {
		_, re := st.ReadBuilderAgentParallelRootsV1(ctx, s.hash, c.LaunchID)
		ce := st.Close()
		if !errors.Is(re, sql.ErrNoRows) || ce != nil {
			return ErrTaskConflict
		}
	}
	j, e := openReadOnlyJournalContext(ctx, s.scope.StateDir, s.hash)
	if e != nil {
		_, le := os.Lstat(filepath.Join(filepath.Dir(workspaceLockPath(s.scope.StateDir, s.hash)), "runs.db"))
		if !errors.Is(e, os.ErrNotExist) || !errors.Is(le, os.ErrNotExist) {
			return ErrTaskConflict
		}
		return nil
	}
	defer j.Close()
	active, e := j.NonTerminalRuns(ctx, s.hash)
	if e != nil || len(active) != 0 {
		return ErrTaskConflict
	}
	for _, member := range []workflow.BuilderAgentParallelRootClaimV1{c.Claims[0], c.Claims[1], c.AutoJoin.Join} {
		events, e := j.Load(ctx, member.RunID)
		if e != nil || len(events) != 0 {
			return ErrTaskConflict
		}
	}
	return nil
}

func (service Service) builderAutoJoinHostReviewV1(ctx context.Context, input WorkflowScope, requested BuilderAgentParallelRootsReviewV1, expected string) (builderParallelScopeV1, error) {
	c := requested.Claim
	if !goalWatchPlatformV1() || ctx == nil || ctx.Err() != nil || c.AutoJoin == nil || c.ReviewDigest != expected ||
		!contract.ValidEvidenceDigest(expected) || !builderParallelAutoGrantLiveV1(ctx, c) {
		return builderParallelScopeV1{}, ErrTaskConflict
	}
	selection := BuilderAgentSelection{DraftID: c.DraftID, Revision: c.DraftRevision, Preset: c.ProviderPreset, LaunchID: c.LaunchID, ParallelBudget: c.Budget}
	again, s, _, e := service.prepareBuilderParallelRootsV1(ctx, input, selection, &c, true)
	if e != nil || !reflect.DeepEqual(again, requested) || !s.unchanged() ||
		rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir) != nil {
		return s, ErrTaskConflict
	}
	return s, nil
}

// ReserveBuilderAutoJoinHostV1 仅独占登记原后台启动；不领取三份原 Run 或发出模型请求。
func (service Service) ReserveBuilderAutoJoinHostV1(ctx context.Context, input WorkflowScope, requested BuilderAgentParallelRootsReviewV1, expectedReviewDigest, reviewPath, configPath, nonce string) (out BuilderAutoJoinHostReceiptV1, retErr error) {
	c := requested.Claim
	nonceDigest, e := builderAutoJoinHostNonceV1(nonce)
	if e != nil {
		return out, e
	}
	s, e := service.builderAutoJoinHostReviewV1(ctx, input, requested, expectedReviewDigest)
	if e != nil {
		return out, e
	}
	lease, li, e := builderAutoJoinHostLeaseV1(s)
	if e != nil {
		return out, e
	}
	defer func() { retErr = errors.Join(retErr, lease.Release()) }()
	if _, e = service.builderAutoJoinHostReviewV1(ctx, input, requested, expectedReviewDigest); e != nil ||
		builderAutoJoinHostAllowedV1(ctx, s, c, nil) != nil || builderAutoJoinHostUnclaimedV1(ctx, s, c) != nil {
		return out, ErrTaskConflict
	}
	rp, cp, home, hp, e := builderAutoJoinHostInputPinsV1(s, c, reviewPath, configPath)
	_, actual, re := builderAutoJoinHostReviewedFileV1(reviewPath, expectedReviewDigest)
	if e != nil || re != nil || !reflect.DeepEqual(actual, requested) {
		return out, ErrTaskConflict
	}
	base, e := builderAutoJoinHostBaseV1(s, true)
	if e != nil {
		return out, e
	}
	defer base.Close()
	bi, e := base.Stat(".")
	deadline, de := workflow.BuilderAgentParallelAutoJoinDeadlineV1(c)
	if e != nil || de != nil {
		return out, ErrTaskConflict
	}
	l := builderAutoJoinHostLaunchV1{Version: 1, Mode: builderAutoJoinHostModeV1, WorkspaceHash: s.hash, ScopeDigest: s.digest, LaunchID: c.LaunchID,
		ReviewDigest: expectedReviewDigest, ConfigFingerprint: c.ConfigFingerprint, WorkerConfigFingerprint: c.WorkerConfigFingerprint,
		AdmissionDigest: c.AdmissionDigest, BaseIdentity: goalWatchObjectIdentityV1(bi), LockIdentity: goalWatchObjectIdentityV1(li),
		HomeIdentity: home, HomePathDigest: hp, Review: rp, Config: cp, RootClaims: c.Claims, Join: c.AutoJoin.Join,
		TotalMaxModelRequests: c.AutoJoin.TotalMaxModelRequests, NonceDigest: nonceDigest, CreatedAt: time.Now().UTC(), ExpiresAt: deadline}
	l.LaunchDigest, e = builderAutoJoinHostDigestV1(l)
	ln, cn := builderAutoJoinHostNamesV1(c.LaunchID)
	existing, le := builderAutoJoinHostLiteralStateV1(base, ln)
	consumed, ce := builderAutoJoinHostLiteralStateV1(base, cn)
	rp2, cp2, home2, hp2, pe := builderAutoJoinHostInputPinsV1(s, c, reviewPath, configPath)
	if e != nil || le != nil || ce != nil || existing || consumed || pe != nil || rp != rp2 || cp != cp2 || home != home2 || hp != hp2 ||
		!builderAutoJoinHostRecordValidV1(l, s, c.LaunchID, expectedReviewDigest, l.LaunchDigest) ||
		!builderAutoJoinHostClaimMatchesV1(l, c) || !builderAutoJoinHostPhysicalV1(base, s, l) || !builderParallelAutoGrantLiveV1(ctx, c) {
		return out, ErrTaskConflict
	}
	raw, e := canonicaljson.Marshal(l)
	if e != nil {
		return out, e
	}
	if e = writeResidentReceipt(base, ln, raw); e != nil {
		return out, ErrTaskConflict
	}
	got, pin, e := builderAutoJoinHostReadPinV1[builderAutoJoinHostLaunchV1](base, ln)
	if e != nil || got != l || !builderAutoJoinHostPinCurrentV1(base, pin) || !builderAutoJoinHostPhysicalV1(base, s, l) ||
		!builderParallelAutoGrantLiveV1(ctx, c) {
		return out, ErrTaskConflict
	}
	return l.receipt("launch_reserved"), nil
}

// ServeBuilderAutoJoinHostV1 先在原工作区租约内独占消费后台领取，释放该短租约并 ACK，
// 然后同一子进程只调用一次原首启。新首启在其自己的原执行租约内再次核实不可变 witness。
func (service Service) ServeBuilderAutoJoinHostV1(ctx context.Context, input WorkflowScope, requested BuilderAgentParallelRootsReviewV1, expectedReviewDigest, launchDigest, reviewPath, configPath, nonce string, ack func(BuilderAutoJoinHostReceiptV1) error, sink EventSink) (BuilderAgentParallelJoinViewV1, error) {
	var zero BuilderAgentParallelJoinViewV1
	c := requested.Claim
	nonceDigest, ne := builderAutoJoinHostNonceV1(nonce)
	if ne != nil || ack == nil || !contract.ValidEvidenceDigest(launchDigest) {
		return zero, ErrTaskConflict
	}
	s, e := service.builderAutoJoinHostReviewV1(ctx, input, requested, expectedReviewDigest)
	if e != nil {
		return zero, e
	}
	w, e := func() (out *builderAutoJoinHostWitnessV1, retErr error) {
		lease, _, e := builderAutoJoinHostLeaseV1(s)
		if e != nil {
			return nil, e
		}
		defer func() { retErr = errors.Join(retErr, lease.Release()) }()
		if _, e = service.builderAutoJoinHostReviewV1(ctx, input, requested, expectedReviewDigest); e != nil ||
			builderAutoJoinHostUnclaimedV1(ctx, s, c) != nil {
			return nil, ErrTaskConflict
		}
		base, e := builderAutoJoinHostBaseV1(s, false)
		if e != nil {
			return nil, e
		}
		defer base.Close()
		ln, cn := builderAutoJoinHostNamesV1(c.LaunchID)
		l, lp, e := builderAutoJoinHostReadPinV1[builderAutoJoinHostLaunchV1](base, ln)
		existing, ce := builderAutoJoinHostLiteralStateV1(base, cn)
		rp, cp, home, hp, pe := builderAutoJoinHostInputPinsV1(s, c, reviewPath, configPath)
		_, actual, re := builderAutoJoinHostReviewedFileV1(reviewPath, expectedReviewDigest)
		if e != nil || ce != nil || existing || pe != nil || re != nil || !reflect.DeepEqual(actual, requested) ||
			!builderAutoJoinHostRecordValidV1(l, s, c.LaunchID, expectedReviewDigest, launchDigest) || l.NonceDigest != nonceDigest ||
			!builderAutoJoinHostClaimMatchesV1(l, c) || rp != l.Review || cp != l.Config || home != l.HomeIdentity || hp != l.HomePathDigest ||
			!builderAutoJoinHostPhysicalV1(base, s, l) || !builderAutoJoinHostPinCurrentV1(base, lp) || !builderParallelAutoGrantLiveV1(ctx, c) {
			return nil, ErrTaskConflict
		}
		m := builderAutoJoinHostConsumeV1{builderAutoJoinHostModeV1, l.LaunchDigest, time.Now().UTC()}
		raw, e := canonicaljson.Marshal(m)
		if e != nil || !builderAutoJoinHostConsumeMatchesV1(m, l) {
			return nil, ErrTaskConflict
		}
		if e = writeResidentReceipt(base, cn, raw); e != nil {
			return nil, ErrTaskConflict
		}
		got, pin, e := builderAutoJoinHostReadPinV1[builderAutoJoinHostConsumeV1](base, cn)
		if e != nil || got != m {
			return nil, ErrTaskConflict
		}
		witness := &builderAutoJoinHostWitnessV1{launch: l, launchPin: lp, consumePin: pin, reviewPath: reviewPath, configPath: configPath}
		if e = builderAutoJoinHostAllowedV1(ctx, s, c, witness); e != nil {
			return nil, e
		}
		return witness, nil
	}()
	if e != nil {
		return zero, e
	}
	if e = ack(w.launch.receipt("child_consumed")); e != nil {
		return zero, e
	}
	return service.startBuilderParallelAutoJoinWithHostV1(ctx, input, requested, expectedReviewDigest, sink, w)
}

// ReadBuilderAutoJoinHostV1 不读取审阅、当前配置文件或凭据，不等待，不宣称后台存活。
// optionalLaunchDigest 为空时以原已知 launchID + review digest 定位原不可变记录。
func (service Service) ReadBuilderAutoJoinHostV1(ctx context.Context, input WorkflowScope, launchID, expectedReviewDigest, optionalLaunchDigest string) (out BuilderAutoJoinHostReceiptV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || !goalWatchPlatformV1() || !workflow.DefinitionID(launchID).Valid() ||
		!contract.ValidEvidenceDigest(expectedReviewDigest) || optionalLaunchDigest != "" && !contract.ValidEvidenceDigest(optionalLaunchDigest) {
		return out, ErrTaskConflict
	}
	input.Config = config.Defaults()
	s, e := resolveBuilderParallelScopeV1(input)
	if e != nil {
		return out, e
	}
	base, e := builderAutoJoinHostBaseV1(s, false)
	if e != nil {
		return out, e
	}
	defer func() { retErr = errors.Join(retErr, base.Close()) }()
	ln, cn := builderAutoJoinHostNamesV1(launchID)
	l, lp, e := builderAutoJoinHostReadPinV1[builderAutoJoinHostLaunchV1](base, ln)
	if e != nil || !builderAutoJoinHostRecordValidV1(l, s, launchID, expectedReviewDigest, optionalLaunchDigest) ||
		!builderAutoJoinHostPhysicalV1(base, s, l) {
		return out, ErrTaskConflict
	}
	present, e := builderAutoJoinHostLiteralStateV1(base, cn)
	if e != nil {
		return out, e
	}
	status := "launch_reserved"
	var cp goalSequenceFilePinV2
	if present {
		m, pin, e := builderAutoJoinHostReadPinV1[builderAutoJoinHostConsumeV1](base, cn)
		if e != nil || !builderAutoJoinHostConsumeMatchesV1(m, l) {
			return out, ErrTaskConflict
		}
		cp, status = pin, "child_consumed"
	}
	out = l.receipt(status)
	// The team may be changing independently while status is read. Only include
	// a positively verified current team; omission never means no dispatch.
	if present {
		if view, _, r, _, _, e := readBuilderParallelJoinV1(ctx, input, launchID); e == nil {
			if !builderAutoJoinHostClaimMatchesV1(l, r.Claim) || view.Roots[0].RunID != l.RootClaims[0].RunID ||
				view.Roots[1].RunID != l.RootClaims[1].RunID || view.AutoJoin == nil || view.AutoJoin.RunID != l.Join.RunID ||
				view.Join != nil && view.Join.RunID != l.Join.RunID {
				return BuilderAutoJoinHostReceiptV1{}, ErrTaskConflict
			}
			out.Team = &view
		}
	}
	again, ae := builderAutoJoinHostLiteralStateV1(base, cn)
	if ae != nil || again != present || present && !builderAutoJoinHostPinCurrentV1(base, cp) ||
		!builderAutoJoinHostPinCurrentV1(base, lp) || !builderAutoJoinHostPhysicalV1(base, s, l) || ctx.Err() != nil {
		return BuilderAutoJoinHostReceiptV1{}, ErrTaskConflict
	}
	return out, nil
}
