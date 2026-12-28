// 独立后台观察只绑定原 V3 有限授权，不创建运行或恢复原未确认派发。
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

const goalWatchModeV1 = "detached_goal_watch_v1"

// GoalWatchReceiptV1 仅证明原后台启动、消费或停止记录，不表示进程存活。
type GoalWatchReceiptV1 struct {
	Status         string    `json:"status"`
	GoalID         TaskID    `json:"goal_id"`
	GoalRevision   uint64    `json:"goal_revision"`
	ReviewDigest   string    `json:"review_digest"`
	GrantDigest    string    `json:"grant_digest"`
	LaunchDigest   string    `json:"launch_digest"`
	ExpiresAt      time.Time `json:"expires_at"`
	TakeoverDigest string    `json:"takeover_digest,omitempty"`
}
type goalWatchLaunchV1 struct {
	Version               int       `json:"version"`
	Mode                  string    `json:"mode"`
	GoalID                TaskID    `json:"goal_id"`
	GoalRevision          uint64    `json:"goal_revision"`
	ReviewDigest          string    `json:"review_digest"`
	GrantDigest           string    `json:"grant_digest"`
	GrantRawDigest        string    `json:"grant_raw_digest"`
	GrantIdentity         string    `json:"grant_identity"`
	BaseIdentity          string    `json:"base_identity"`
	ScopeDigest           string    `json:"scope_digest"`
	ConfigFingerprint     string    `json:"config_fingerprint"`
	ConfigIdentity        string    `json:"config_identity"`
	ConfigPathDigest      string    `json:"config_path_digest"`
	HomeIdentity          string    `json:"home_identity"`
	HomePathDigest        string    `json:"home_path_digest"`
	CreatedAt             time.Time `json:"created_at"`
	ExpiresAt             time.Time `json:"expires_at"`
	TotalMaxModelRequests uint64    `json:"total_max_model_requests"`
	LaunchDigest          string    `json:"launch_digest"`
}
type goalWatchMarkerV1 struct {
	Mode         string    `json:"mode"`
	LaunchDigest string    `json:"launch_digest"`
	Action       string    `json:"action"`
	At           time.Time `json:"at"`
}
type goalWatchWitnessV1 struct {
	launch                goalWatchLaunchV1
	launchPin, consumePin goalSequenceFilePinV2
	configPath            string
	takeover              *goalWatchTakeoverWitnessV1
}

func goalWatchNamesV1(r GoalSequenceContinuationReviewV3) (string, string, string) {
	grant, _ := goalSequenceGrantNamesV3(r)
	prefix := strings.TrimSuffix(grant, "-grant.v1")
	return prefix + "-background-launch.v1", prefix + "-background-consume.v1", prefix + "-background-stop.v1"
}
func goalWatchFileAbsentV1(base *os.Root, name string) bool {
	_, e := base.Lstat(name)
	return errors.Is(e, os.ErrNotExist)
}
func goalWatchReadV1[T any](base *os.Root, name string) (T, goalSequenceFilePinV2, error) {
	var zero T
	got, raw, info, e := goalDeferredReceipt[T](base, name)
	if e != nil || !detachedObservationFileInfo(info) {
		return zero, goalSequenceFilePinV2{}, errors.Join(ErrTaskConflict, e)
	}
	return got, goalSequenceFilePinV2{Name: name, Raw: raw, Info: info}, nil
}
func goalWatchPinOKV1(base *os.Root, pin goalSequenceFilePinV2) bool {
	if !detachedObservationFileInfo(pin.Info) || pin.verify(base) != nil {
		return false
	}
	info, e := base.Lstat(pin.Name)
	return e == nil && detachedObservationFileInfo(info) && os.SameFile(info, pin.Info)
}
func goalWatchDigestV1(l goalWatchLaunchV1) (string, error) {
	l.LaunchDigest = ""
	return canonicaljson.Fingerprint("yifold.goal-bounded-watch.launch.v1", l)
}
func (l goalWatchLaunchV1) receipt(status string) GoalWatchReceiptV1 {
	return GoalWatchReceiptV1{Status: status, GoalID: l.GoalID, GoalRevision: l.GoalRevision, ReviewDigest: l.ReviewDigest, GrantDigest: l.GrantDigest, LaunchDigest: l.LaunchDigest, ExpiresAt: l.ExpiresAt}
}

// Only metadata of the two fixed legacy resolver paths. Never open/read
// credential files here; stable aliases/foreign or non-private files reject.
func goalWatchCredentialPathV1(rootPath, parentName string) bool {
	canonical, expected, e := reviewedSkillPhysicalDirectory(rootPath)
	if e != nil || canonical != rootPath || !goalWatchOwnDirV1(expected) {
		return false
	}
	root, e := os.OpenRoot(rootPath)
	if e != nil {
		return false
	}
	defer root.Close()
	rootOK := func() bool {
		i, e := root.Stat(".")
		actual, ae := os.Lstat(rootPath)
		return e == nil && ae == nil && goalWatchOwnDirV1(i) && goalWatchOwnDirV1(actual) && os.SameFile(expected, i) && os.SameFile(expected, actual) && actual.Mode() == expected.Mode()
	}
	if !rootOK() {
		return false
	}
	parent, e := root.Lstat(parentName)
	if errors.Is(e, os.ErrNotExist) {
		_, again := root.Lstat(parentName)
		return errors.Is(again, os.ErrNotExist) && rootOK()
	}
	if e != nil || !goalWatchOwnDirV1(parent) || !acceptedJoinLiteralNameV1(root, parentName) {
		return false
	}
	pr, e := root.OpenRoot(parentName)
	if e != nil {
		return false
	}
	defer pr.Close()
	parentOK := func() bool {
		p, e := root.Lstat(parentName)
		d, de := pr.Stat(".")
		return e == nil && de == nil && goalWatchOwnDirV1(p) && goalWatchOwnDirV1(d) && p.Mode() == parent.Mode() && os.SameFile(parent, p) && os.SameFile(parent, d) && acceptedJoinLiteralNameV1(root, parentName) && rootOK()
	}
	if !parentOK() {
		return false
	}
	const name = "keys.env"
	fi, e := pr.Lstat(name)
	if errors.Is(e, os.ErrNotExist) {
		_, again := pr.Lstat(name)
		return errors.Is(again, os.ErrNotExist) && parentOK()
	}
	if e != nil || !detachedObservationFileInfo(fi) || !acceptedJoinLiteralNameV1(pr, name) {
		return false
	}
	after, e := pr.Lstat(name)
	return e == nil && detachedObservationFileInfo(after) && os.SameFile(fi, after) && after.Mode() == fi.Mode() && after.Size() == fi.Size() && after.ModTime().Equal(fi.ModTime()) && acceptedJoinLiteralNameV1(pr, name) && parentOK()
}

func goalWatchConfigIdentityV1(scope TaskScope, path string) (string, string, string, string, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path || !goalWatchPlatformV1() || !goalDeferredConfigAllowed(scope.Config) || os.Getenv(scope.Config.Provider.APIKeyEnv) != "" {
		return "", "", "", "", ErrTaskConflict
	}
	actual, e := filepath.EvalSymlinks(path)
	fi, fe := os.Lstat(path)
	if e != nil || fe != nil || actual != path || !detachedObservationFileInfo(fi) {
		return "", "", "", "", ErrTaskConflict
	}
	if e = goalDeferredWaitConfigV1(scope, &path, scope.Config.Fingerprint()); e != nil {
		return "", "", "", "", e
	}
	after, e := os.Lstat(path)
	if e != nil || !detachedObservationFileInfo(after) || !os.SameFile(fi, after) || !fi.ModTime().Equal(after.ModTime()) || fi.Size() != after.Size() {
		return "", "", "", "", ErrTaskConflict
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return "", "", "", "", e
	}
	physical, hi, e := reviewedSkillPhysicalDirectory(home)
	if e != nil || physical != home || !goalWatchOwnDirV1(hi) {
		return "", "", "", "", ErrTaskConflict
	}
	if scope.Config.Provider.APIKeyEnv != "" && (!goalWatchCredentialPathV1(scope.Workspace, ".agent") || !goalWatchCredentialPathV1(home, ".yifold")) {
		return "", "", "", "", ErrTaskConflict
	}
	f, h := goalWatchObjectIdentityV1(fi), goalWatchObjectIdentityV1(hi)
	if !validResidentDigest(f) || !validResidentDigest(h) {
		return "", "", "", "", ErrTaskConflict
	}
	return f, residentDigest([]byte(path)), h, residentDigest([]byte(home)), nil
}
func goalWatchLaunchMatchesV1(l goalWatchLaunchV1, r GoalSequenceContinuationReviewV3, pin goalSequenceGrantPinV3, digest string) bool {
	actual, e := goalWatchDigestV1(l)
	cp := r.Original.Checkpoint
	return e == nil && l.Version == 1 && l.Mode == goalWatchModeV1 && l.GoalID == cp.GoalTaskID && l.GoalRevision == cp.GoalRevision && l.ReviewDigest == r.Digest && l.GrantDigest == pin.record.GrantDigest && l.GrantRawDigest == residentDigest(pin.file.Raw) && l.GrantIdentity == goalWatchObjectIdentityV1(pin.file.Info) && l.BaseIdentity == goalWatchObjectIdentityV1(pin.baseInfo) && l.ScopeDigest == r.ScopeDigest && l.ConfigFingerprint == r.Tail[0].Admission.ConfigFingerprint && validResidentDigest(l.ConfigIdentity) && validResidentDigest(l.ConfigPathDigest) && validResidentDigest(l.HomeIdentity) && validResidentDigest(l.HomePathDigest) && l.CreatedAt.Location() == time.UTC && !l.CreatedAt.Before(pin.record.Decision.AcceptedAt) && l.CreatedAt.Before(pin.record.Decision.ExpiresAt) && l.ExpiresAt.Equal(pin.record.Decision.ExpiresAt) && l.TotalMaxModelRequests == r.TotalMaxModelRequests && validResidentDigest(digest) && actual == digest && l.LaunchDigest == digest
}
func goalWatchConfigMatchesV1(l goalWatchLaunchV1, scope TaskScope, path string) bool {
	f, p, h, hp, e := goalWatchConfigIdentityV1(scope, path)
	return e == nil && f == l.ConfigIdentity && p == l.ConfigPathDigest && h == l.HomeIdentity && hp == l.HomePathDigest && scope.Config.Fingerprint() == l.ConfigFingerprint
}
func goalWatchMarkerMatchesV1(m goalWatchMarkerV1, l goalWatchLaunchV1, action string) bool {
	return m.Mode == goalWatchModeV1 && m.LaunchDigest == l.LaunchDigest && m.Action == action && m.At.Location() == time.UTC && !m.At.Before(l.CreatedAt) && !m.At.After(time.Now().UTC()) && (action != "consume" || m.At.Before(l.ExpiresAt))
}
func goalWatchModeAllowedV1(base *os.Root, scope TaskScope, r GoalSequenceContinuationReviewV3, pin goalSequenceGrantPinV3, w *goalWatchWitnessV1) error {
	ln, cn, sn := goalWatchNamesV1(r)
	tn := goalWatchTakeoverNameV1(r)
	if w == nil {
		if !goalWatchFileAbsentV1(base, ln) || !goalWatchFileAbsentV1(base, cn) || !goalWatchFileAbsentV1(base, sn) || !goalWatchFileAbsentV1(base, tn) {
			return ErrTaskConflict
		}
		return nil
	}
	l := w.launch
	if !goalWatchLaunchMatchesV1(l, r, pin, l.LaunchDigest) || !goalWatchConfigMatchesV1(l, scope, w.configPath) || time.Now().UTC().Before(l.CreatedAt) || !goalDeferredFresh(pin.record.Decision) || w.launchPin.Name != ln || !goalWatchPinOKV1(base, w.launchPin) {
		return ErrTaskConflict
	}
	if w.takeover != nil {
		if !w.takeoverAllowedV1(base, r) {
			return ErrTaskConflict
		}
		return nil
	}
	if w.consumePin.Name != cn || !goalWatchPinOKV1(base, w.consumePin) || !goalWatchFileAbsentV1(base, sn) || !goalWatchFileAbsentV1(base, tn) {
		return ErrTaskConflict
	}
	return nil
}
func goalWatchOriginalV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, digest string) (TaskScope, RuntimeHostControlScope, GoalSequenceContinuationReviewV3, *os.Root, goalSequenceGrantPinV3, error) {
	var zero goalSequenceGrantPinV3
	if ctx == nil || ctx.Err() != nil || !goalWatchPlatformV1() {
		return TaskScope{}, RuntimeHostControlScope{}, r, nil, zero, ErrTaskConflict
	}
	frozen, e := freezeGoalSequenceReviewV3(r)
	if e != nil {
		return TaskScope{}, RuntimeHostControlScope{}, r, nil, zero, e
	}
	scope, control, sd, e := goalContinuationScopeV1(input)
	if e != nil || sd != frozen.ScopeDigest {
		return scope, control, frozen, nil, zero, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return scope, control, frozen, nil, zero, e
	}
	pin, e := goalSequenceReadGrantV3(base, frozen, digest)
	if e != nil || !detachedObservationFileInfo(pin.file.Info) || !detachedObservationDirectoryInfo(pin.baseInfo) {
		_ = base.Close()
		return scope, control, frozen, nil, zero, errors.Join(ErrTaskConflict, e)
	}
	return scope, control, frozen, base, pin, nil
}
func goalWatchLeaseV1(scope TaskScope) (*lock.Lock, error) {
	_, hash, e := scope.resolve()
	if e != nil {
		return nil, e
	}
	path := workspaceLockPath(scope.StateDir, hash)
	info, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	return lock.AcquireExistingPinned(path, info)
}

func goalWatchOriginalBoundV1(scope TaskScope, r GoalSequenceContinuationReviewV3, pin goalSequenceGrantPinV3) bool {
	_, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != r.ScopeDigest {
		return false
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return false
	}
	defer base.Close()
	return pin.verify(base, r) == nil
}

// ReserveGoalWatchV1 consumes only the explicitly selected background launch;
// the original V3 grant and each original criterion slot remain untouched.
func (service Service) ReserveGoalWatchV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, digest, configPath string) (out GoalWatchReceiptV1, retErr error) {
	scope, _, r, base, pin, e := goalWatchOriginalV1(ctx, input, r, digest)
	if e != nil {
		return out, e
	}
	defer base.Close()
	lease, e := goalWatchLeaseV1(scope)
	if e != nil {
		return out, e
	}
	defer func() { retErr = errors.Join(retErr, lease.Release()) }()
	if !goalWatchOriginalBoundV1(scope, r, pin) || pin.verify(base, r) != nil || goalWatchModeAllowedV1(base, scope, r, pin, nil) != nil || !goalDeferredFresh(pin.record.Decision) || rejectResidentMiniMaxControlV1(scope.StateDir) != nil {
		return out, ErrTaskConflict
	}
	f, p, h, hp, e := goalWatchConfigIdentityV1(scope, configPath)
	if e != nil || scope.Config.Fingerprint() != r.Tail[0].Admission.ConfigFingerprint {
		return out, ErrTaskConflict
	}
	if _, e = service.goalSequenceWaitSampleV3(ctx, scope, r, pin, 1, r.First, nil, nil, nil); e != nil {
		return out, e
	}
	cp := r.Original.Checkpoint
	l := goalWatchLaunchV1{Version: 1, Mode: goalWatchModeV1, GoalID: cp.GoalTaskID, GoalRevision: cp.GoalRevision, ReviewDigest: r.Digest, GrantDigest: digest, GrantRawDigest: residentDigest(pin.file.Raw), GrantIdentity: goalWatchObjectIdentityV1(pin.file.Info), BaseIdentity: goalWatchObjectIdentityV1(pin.baseInfo), ScopeDigest: r.ScopeDigest, ConfigFingerprint: scope.Config.Fingerprint(), ConfigIdentity: f, ConfigPathDigest: p, HomeIdentity: h, HomePathDigest: hp, CreatedAt: time.Now().UTC(), ExpiresAt: pin.record.Decision.ExpiresAt, TotalMaxModelRequests: r.TotalMaxModelRequests}
	l.LaunchDigest, e = goalWatchDigestV1(l)
	if e != nil || !goalWatchLaunchMatchesV1(l, r, pin, l.LaunchDigest) || !goalDeferredFresh(pin.record.Decision) || ctx.Err() != nil || !goalWatchConfigMatchesV1(l, scope, configPath) || !goalWatchOriginalBoundV1(scope, r, pin) {
		return out, ErrTaskConflict
	}
	ln, _, _ := goalWatchNamesV1(r)
	raw, e := canonicaljson.Marshal(l)
	if e != nil {
		return out, e
	}
	if e = writeResidentReceipt(base, ln, raw); e != nil {
		return out, e
	}
	got, fp, e := goalWatchReadV1[goalWatchLaunchV1](base, ln)
	if e != nil || got != l || !goalWatchOriginalBoundV1(scope, r, pin) || !goalWatchPinOKV1(base, fp) || pin.verify(base, r) != nil || !goalDeferredFresh(pin.record.Decision) || ctx.Err() != nil {
		return out, ErrTaskConflict
	}
	return l.receipt("launch_reserved"), nil
}

// ServeGoalWatchV1 consumes the original child slot before acknowledging the
// private launch handshake. It never resumes an already claimed stage.
func (service Service) ServeGoalWatchV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, digest, launchDigest, configPath string, ack func(GoalWatchReceiptV1) error) (TaskView, error) {
	scope, _, r, base, pin, e := goalWatchOriginalV1(ctx, input, r, digest)
	if e != nil {
		return TaskView{}, errors.Join(ErrTaskConflict, e)
	}
	defer base.Close()
	if ack == nil {
		return TaskView{}, ErrTaskConflict
	}
	w, e := func() (out *goalWatchWitnessV1, retErr error) {
		lease, e := goalWatchLeaseV1(scope)
		if e != nil {
			return nil, e
		}
		defer func() { retErr = errors.Join(retErr, lease.Release()) }()
		ln, cn, sn := goalWatchNamesV1(r)
		l, lp, e := goalWatchReadV1[goalWatchLaunchV1](base, ln)
		if e != nil || !goalWatchLaunchMatchesV1(l, r, pin, launchDigest) || !goalWatchConfigMatchesV1(l, scope, configPath) || !goalWatchPinOKV1(base, lp) || pin.verify(base, r) != nil || !goalWatchFileAbsentV1(base, cn) || !goalWatchFileAbsentV1(base, sn) || !goalWatchFileAbsentV1(base, goalWatchTakeoverNameV1(r)) || !goalDeferredFresh(pin.record.Decision) || rejectResidentMiniMaxControlV1(scope.StateDir) != nil || !goalWatchOriginalBoundV1(scope, r, pin) {
			return nil, ErrTaskConflict
		}
		for i := 1; i <= len(r.Tail); i++ {
			if e = goalSequenceClaimAbsentV3(base, r, i); e != nil {
				return nil, e
			}
		}
		marker := goalWatchMarkerV1{goalWatchModeV1, l.LaunchDigest, "consume", time.Now().UTC()}
		raw, e := canonicaljson.Marshal(marker)
		if e != nil || !goalWatchMarkerMatchesV1(marker, l, "consume") || ctx.Err() != nil || !goalWatchOriginalBoundV1(scope, r, pin) {
			return nil, ErrTaskConflict
		}
		if e = writeResidentReceipt(base, cn, raw); e != nil {
			return nil, e
		}
		got, cp, e := goalWatchReadV1[goalWatchMarkerV1](base, cn)
		if e != nil || got != marker {
			return nil, ErrTaskConflict
		}
		witness := &goalWatchWitnessV1{launch: l, launchPin: lp, consumePin: cp, configPath: configPath}
		if e = goalWatchModeAllowedV1(base, scope, r, pin, witness); e != nil || !goalWatchOriginalBoundV1(scope, r, pin) {
			return nil, errors.Join(ErrTaskConflict, e)
		}
		return witness, nil
	}()
	if e != nil {
		return TaskView{}, e
	}
	if e = ack(w.launch.receipt("child_consumed")); e != nil {
		return TaskView{}, e
	}
	return service.watchGoalSequenceContinuationV3(ctx, scope, r, digest, GoalSequenceContinuationWatchOptionsV2{ReloadConfigPath: &configPath}, w)
}

func (service Service) readOrStopGoalWatchV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, digest, launchDigest string, stop bool) (out GoalWatchReceiptV1, retErr error) {
	scope, _, r, base, pin, e := goalWatchOriginalV1(ctx, input, r, digest)
	if e != nil {
		return out, e
	}
	defer base.Close()
	if stop {
		lease, e := goalWatchLeaseV1(scope)
		if e != nil {
			return out, e
		}
		defer func() { retErr = errors.Join(retErr, lease.Release()) }()
	}
	ln, cn, sn := goalWatchNamesV1(r)
	l, lp, e := goalWatchReadV1[goalWatchLaunchV1](base, ln)
	if !stop && launchDigest == "" {
		launchDigest = l.LaunchDigest
	}
	if e != nil || !goalWatchLaunchMatchesV1(l, r, pin, launchDigest) || !goalWatchPinOKV1(base, lp) || pin.verify(base, r) != nil || !goalWatchOriginalBoundV1(scope, r, pin) {
		return out, ErrTaskConflict
	}
	status := "launch_reserved"
	var consumed, stopped *goalSequenceFilePinV2
	if !goalWatchFileAbsentV1(base, cn) {
		m, cp, e := goalWatchReadV1[goalWatchMarkerV1](base, cn)
		if e != nil || !goalWatchMarkerMatchesV1(m, l, "consume") || !goalWatchPinOKV1(base, cp) {
			return out, ErrTaskConflict
		}
		consumed = &cp
		status = "child_consumed"
	}
	if stop && goalWatchFileAbsentV1(base, sn) {
		if !goalWatchFileAbsentV1(base, goalWatchTakeoverNameV1(r)) {
			return out, ErrTaskConflict
		}
		mark := goalWatchMarkerV1{goalWatchModeV1, l.LaunchDigest, "stop", time.Now().UTC()}
		raw, e := canonicaljson.Marshal(mark)
		if e != nil || !goalWatchMarkerMatchesV1(mark, l, "stop") || ctx.Err() != nil || !goalWatchOriginalBoundV1(scope, r, pin) {
			return out, ErrTaskConflict
		}
		if e = writeResidentReceipt(base, sn, raw); e != nil {
			return out, e
		}
	}
	if !goalWatchFileAbsentV1(base, sn) {
		m, sp, e := goalWatchReadV1[goalWatchMarkerV1](base, sn)
		if e != nil || !goalWatchMarkerMatchesV1(m, l, "stop") || !goalWatchPinOKV1(base, sp) {
			return out, ErrTaskConflict
		}
		stopped = &sp
		status = "stop_recorded"
	}
	sameSlot := func(name string, p *goalSequenceFilePinV2) bool {
		if p == nil {
			return goalWatchFileAbsentV1(base, name)
		}
		return p.Name == name && goalWatchPinOKV1(base, *p)
	}
	tn := goalWatchTakeoverNameV1(r)
	var takeover *goalSequenceFilePinV2
	out = l.receipt(status)
	if !goalWatchFileAbsentV1(base, tn) {
		m, tp, e := goalWatchReadV1[goalWatchTakeoverV1](base, tn)
		if e != nil || stopped == nil || !goalWatchPinOKV1(base, tp) || !goalWatchTakeoverMatchesV1(m, l, lp, *stopped, consumed) {
			return GoalWatchReceiptV1{}, ErrTaskConflict
		}
		takeover = &tp
		out.TakeoverDigest = m.TakeoverDigest
	}
	if ctx.Err() != nil || !sameSlot(cn, consumed) || !sameSlot(sn, stopped) || !sameSlot(tn, takeover) || !goalWatchPinOKV1(base, lp) || pin.verify(base, r) != nil || !goalWatchOriginalBoundV1(scope, r, pin) {
		return GoalWatchReceiptV1{}, ErrTaskConflict
	}
	return out, nil
}

// ReadGoalWatchV1 observes only original immutable background receipts.
func (service Service) ReadGoalWatchV1(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV3, digest, launch string) (GoalWatchReceiptV1, error) {
	return service.readOrStopGoalWatchV1(ctx, scope, r, digest, launch, false)
}

// StopGoalWatchV1 explicitly fences only future original claims. It never
// cancels already started Runs or signals an operating system process.
func (service Service) StopGoalWatchV1(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV3, digest, launch string) (GoalWatchReceiptV1, error) {
	return service.readOrStopGoalWatchV1(ctx, scope, r, digest, launch, true)
}
