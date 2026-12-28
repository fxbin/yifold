// 独立明确前台接续只使用原停止观察者未领取的有限 V3 尾部。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
)

const goalWatchTakeoverModeV1 = "stopped_goal_watch_foreground_takeover_v1"

type goalWatchTakeoverV1 struct {
	Version             int       `json:"version"`
	Mode                string    `json:"mode"`
	LaunchDigest        string    `json:"launch_digest"`
	LaunchRawDigest     string    `json:"launch_raw_digest"`
	LaunchIdentity      string    `json:"launch_identity"`
	StopRawDigest       string    `json:"stop_raw_digest"`
	StopIdentity        string    `json:"stop_identity"`
	ConsumeRawDigest    string    `json:"consume_raw_digest,omitempty"`
	ConsumeIdentity     string    `json:"consume_identity,omitempty"`
	AcceptedProofDigest string    `json:"accepted_proof_digest"`
	At                  time.Time `json:"at"`
	TakeoverDigest      string    `json:"takeover_digest"`
}
type goalWatchTakeoverWitnessV1 struct {
	record               goalWatchTakeoverV1
	stopPin, takeoverPin goalSequenceFilePinV2
}

func goalWatchTakeoverNameV1(r GoalSequenceContinuationReviewV3) string {
	g, _ := goalSequenceGrantNamesV3(r)
	return strings.TrimSuffix(g, "-grant.v1") + "-background-takeover.v1"
}
func goalWatchTakeoverDigestV1(v goalWatchTakeoverV1) (string, error) {
	v.TakeoverDigest = ""
	return canonicaljson.Fingerprint("yifold.goal-bounded-watch.takeover.v1", v)
}
func goalWatchTakeoverAcceptedDigestV1(proof goalSequenceAcceptedProofV2) (string, error) {
	return canonicaljson.Fingerprint("yifold.goal-bounded-watch.takeover.accepted.v1", proof)
}
func goalWatchTakeoverMarkerV1(l goalWatchLaunchV1, launch, stop goalSequenceFilePinV2, consume *goalSequenceFilePinV2, proof string, at time.Time) (goalWatchTakeoverV1, error) {
	v := goalWatchTakeoverV1{Version: 1, Mode: goalWatchTakeoverModeV1, LaunchDigest: l.LaunchDigest, LaunchRawDigest: residentDigest(launch.Raw), LaunchIdentity: goalWatchObjectIdentityV1(launch.Info), StopRawDigest: residentDigest(stop.Raw), StopIdentity: goalWatchObjectIdentityV1(stop.Info), AcceptedProofDigest: proof, At: at}
	if consume != nil {
		v.ConsumeRawDigest, v.ConsumeIdentity = residentDigest(consume.Raw), goalWatchObjectIdentityV1(consume.Info)
	}
	var e error
	v.TakeoverDigest, e = goalWatchTakeoverDigestV1(v)
	return v, e
}
func goalWatchTakeoverMatchesV1(v goalWatchTakeoverV1, l goalWatchLaunchV1, launch, stop goalSequenceFilePinV2, consume *goalSequenceFilePinV2) bool {
	var stopped goalWatchMarkerV1
	if !validResidentDigest(v.AcceptedProofDigest) || !validResidentDigest(v.TakeoverDigest) || !validResidentDigest(v.LaunchIdentity) || !validResidentDigest(v.StopIdentity) || v.At.Location() != time.UTC || v.At.Before(l.CreatedAt) || !v.At.Before(l.ExpiresAt) || v.At.After(time.Now().UTC()) ||
		json.Unmarshal(stop.Raw, &stopped) != nil || !goalWatchMarkerMatchesV1(stopped, l, "stop") || v.At.Before(stopped.At) {
		return false
	}
	if consume != nil {
		var consumed goalWatchMarkerV1
		if !validResidentDigest(v.ConsumeIdentity) || json.Unmarshal(consume.Raw, &consumed) != nil || !goalWatchMarkerMatchesV1(consumed, l, "consume") || consumed.At.After(stopped.At) {
			return false
		}
	}
	want, e := goalWatchTakeoverMarkerV1(l, launch, stop, consume, v.AcceptedProofDigest, v.At)
	return e == nil && want == v
}
func goalWatchTakeoverPinsV1(base *os.Root, r GoalSequenceContinuationReviewV3, launch, stop goalSequenceFilePinV2, consume *goalSequenceFilePinV2) bool {
	ln, cn, sn := goalWatchNamesV1(r)
	return launch.Name == ln && stop.Name == sn && goalWatchPinOKV1(base, launch) && goalWatchPinOKV1(base, stop) &&
		((consume == nil && goalWatchFileAbsentV1(base, cn)) || (consume != nil && consume.Name == cn && goalWatchPinOKV1(base, *consume)))
}
func (w *goalWatchWitnessV1) takeoverAllowedV1(base *os.Root, r GoalSequenceContinuationReviewV3) bool {
	t := w.takeover
	if t == nil || t.takeoverPin.Name != goalWatchTakeoverNameV1(r) || !goalWatchPinOKV1(base, t.takeoverPin) {
		return false
	}
	var consume *goalSequenceFilePinV2
	if w.consumePin.Info != nil {
		consume = &w.consumePin
	}
	return goalWatchTakeoverPinsV1(base, r, w.launchPin, t.stopPin, consume) &&
		goalWatchTakeoverMatchesV1(t.record, w.launch, w.launchPin, t.stopPin, consume) && !time.Now().UTC().Before(t.record.At)
}
func (w *goalWatchWitnessV1) takeoverAcceptsV1(proof goalSequenceAcceptedProofV2) bool {
	if w == nil || w.takeover == nil {
		return true
	}
	d, e := goalWatchTakeoverAcceptedDigestV1(proof)
	return e == nil && d == w.takeover.record.AcceptedProofDigest
}

// The first foreground handoff requires the original A already independently
// accepted (not merely a returned Worker Ask), and each original tail row
// still completely unprepared at the original reviewed revision.
func (service Service) goalWatchTakeoverPreflightV1(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV3) (string, error) {
	_, _, gd, e := service.goalDeferredParent(ctx, scope, r.Original.Checkpoint)
	if e != nil || gd != r.GoalDigest {
		return "", errors.Join(ErrTaskConflict, e)
	}
	raw, e := canonicaljson.Marshal(r.Original)
	if e != nil {
		return "", e
	}
	scan, e := service.scanGoalHandoff(ctx, scope, raw)
	item := r.Tail[0]
	if e != nil || scan.preview.AcceptedPrefix != 1 || scan.preview.Total != len(r.Original.Sequence.Candidates) || scan.preview.Status != goalNextReview || scan.preview.SequenceDigest != r.Original.Checkpoint.SequenceDigest || scan.preview.TaskID != item.TaskID || scan.preview.CriterionID != item.CriterionID || scan.admission == nil || !reflect.DeepEqual(*scan.admission, item.Admission) {
		return "", errors.Join(ErrTaskConflict, e)
	}
	a, e := r.accepted(ctx, service, scope, 0, r.First)
	if e != nil {
		return "", e
	}
	v, e := service.GetTask(ctx, scope, r.First.TaskID)
	if e != nil || v.State != task.Completed || v.Workflow == nil || v.Workflow.Verification == nil {
		return "", errors.Join(ErrTaskUnverified, e)
	}
	if e = requireCurrentWorkflowVerification(scope.Workspace, scope.Config, v.Workflow.Verification); e != nil {
		return "", e
	}
	for _, item := range r.Tail {
		v, e := service.GetTask(ctx, scope, item.TaskID)
		if e != nil || v.State != task.Active || v.Revision != item.Admission.Anchor.TaskRevision || len(v.Assignments) != 0 || v.WorkflowBinding != nil || v.Workflow != nil || v.Completion != nil {
			return "", errors.Join(ErrTaskConflict, e)
		}
		ad, e := service.CheckSingleTaskPlanAdmission(ctx, scope, item.TaskID, item.Admission.Anchor)
		if e != nil || !reflect.DeepEqual(ad, item.Admission) {
			return "", errors.Join(ErrTaskConflict, e)
		}
	}
	return goalWatchTakeoverAcceptedDigestV1(a)
}

// reserveStoppedGoalWatchTakeoverV1 writes only one independent foreground
// reservation. It never resumes a prior claim, creates a Run, or signals a PID.
func (service Service) reserveStoppedGoalWatchTakeoverV1(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV3, base *os.Root, pin goalSequenceGrantPinV3, launchDigest, configPath string) (out *goalWatchWitnessV1, retErr error) {
	lease, e := goalWatchLeaseV1(scope)
	if e != nil {
		return nil, e
	}
	defer func() { retErr = errors.Join(retErr, lease.Release()) }()
	ln, cn, sn := goalWatchNamesV1(r)
	tn := goalWatchTakeoverNameV1(r)
	l, lp, e := goalWatchReadV1[goalWatchLaunchV1](base, ln)
	if e != nil || !goalWatchLaunchMatchesV1(l, r, pin, launchDigest) || !goalWatchConfigMatchesV1(l, scope, configPath) || !goalDeferredFresh(pin.record.Decision) || !goalWatchOriginalBoundV1(scope, r, pin) || !goalWatchFileAbsentV1(base, tn) || rejectResidentMiniMaxControlV1(scope.StateDir) != nil {
		return nil, ErrTaskConflict
	}
	stop, sp, e := goalWatchReadV1[goalWatchMarkerV1](base, sn)
	if e != nil || !goalWatchMarkerMatchesV1(stop, l, "stop") {
		return nil, ErrTaskConflict
	}
	var cp *goalSequenceFilePinV2
	if !goalWatchFileAbsentV1(base, cn) {
		consume, p, e := goalWatchReadV1[goalWatchMarkerV1](base, cn)
		if e != nil || !goalWatchMarkerMatchesV1(consume, l, "consume") || consume.At.After(stop.At) {
			return nil, ErrTaskConflict
		}
		cp = &p
	}
	check := func() error {
		if ctx.Err() != nil || !goalDeferredFresh(pin.record.Decision) || !goalWatchConfigMatchesV1(l, scope, configPath) || !goalWatchOriginalBoundV1(scope, r, pin) || pin.verify(base, r) != nil || !goalWatchTakeoverPinsV1(base, r, lp, sp, cp) || !goalWatchFileAbsentV1(base, tn) {
			return ErrTaskConflict
		}
		for i := 1; i <= len(r.Tail); i++ {
			if e := goalSequenceClaimAbsentV3(base, r, i); e != nil {
				return e
			}
		}
		return nil
	}
	if e = check(); e != nil {
		return nil, e
	}
	proof, e := service.goalWatchTakeoverPreflightV1(ctx, scope, r)
	if e != nil || !validResidentDigest(proof) {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	if e = check(); e != nil {
		return nil, e
	}
	record, e := goalWatchTakeoverMarkerV1(l, lp, sp, cp, proof, time.Now().UTC())
	if e != nil || !goalWatchTakeoverMatchesV1(record, l, lp, sp, cp) {
		return nil, ErrTaskConflict
	}
	raw, e := canonicaljson.Marshal(record)
	if e != nil || ctx.Err() != nil || !goalDeferredFresh(pin.record.Decision) {
		return nil, ErrTaskConflict
	}
	if e = writeResidentReceipt(base, tn, raw); e != nil {
		return nil, e
	}
	got, tp, e := goalWatchReadV1[goalWatchTakeoverV1](base, tn)
	if e != nil || got != record {
		return nil, ErrTaskConflict
	}
	w := &goalWatchWitnessV1{launch: l, launchPin: lp, configPath: configPath, takeover: &goalWatchTakeoverWitnessV1{record: record, stopPin: sp, takeoverPin: tp}}
	if cp != nil {
		w.consumePin = *cp
	}
	if e = goalWatchModeAllowedV1(base, scope, r, pin, w); e != nil || !goalWatchOriginalBoundV1(scope, r, pin) || ctx.Err() != nil {
		return nil, errors.Join(ErrTaskConflict, e)
	}
	return w, nil
}

// TakeOverStoppedGoalWatchV1 starts one foreground observer only after the
// original explicitly stopped background launch and independently accepted A.
// It uses the same original grant, expiry, budget and shared criterion slots.
func (service Service) TakeOverStoppedGoalWatchV1(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV3, digest, launchDigest, configPath string, opt GoalSequenceContinuationWatchOptionsV2) (TaskView, error) {
	scope, _, r, base, pin, e := goalWatchOriginalV1(ctx, input, r, digest)
	if e != nil {
		return TaskView{}, errors.Join(ErrTaskConflict, e)
	}
	defer base.Close()
	w, e := service.reserveStoppedGoalWatchTakeoverV1(ctx, scope, r, base, pin, launchDigest, configPath)
	if e != nil {
		return TaskView{}, e
	}
	opt.ReloadConfigPath = &configPath
	return service.watchGoalSequenceContinuationV3(ctx, scope, r, digest, opt, w)
}
