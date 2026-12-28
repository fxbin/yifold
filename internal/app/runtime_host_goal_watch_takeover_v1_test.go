//go:build darwin

package app

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

func TestGoalWatchTakeoverPhysicalMarkerV1(t *testing.T) {
	base, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	r := GoalSequenceContinuationReviewV3{}
	r.Original.Checkpoint.GoalTaskID, r.Original.Checkpoint.GoalRevision = "task_goal", 1
	ln, cn, sn := goalWatchNamesV1(r)
	tn := goalWatchTakeoverNameV1(r)
	at := time.Now().UTC().Add(-time.Minute)
	l := goalWatchLaunchV1{LaunchDigest: residentDigest([]byte("original-launch")), CreatedAt: at, ExpiresAt: at.Add(15 * time.Minute)}
	pin := func(name string, value any) goalSequenceFilePinV2 {
		t.Helper()
		raw, e := canonicaljson.Marshal(value)
		if e != nil {
			t.Fatal(e)
		}
		if e = writeResidentReceipt(base, name, raw); e != nil {
			t.Fatal(e)
		}
		body, e := base.ReadFile(name)
		info, se := base.Lstat(name)
		if e != nil || se != nil || !reflect.DeepEqual(body, raw) || !detachedObservationFileInfo(info) {
			t.Fatal(e, se)
		}
		return goalSequenceFilePinV2{Name: name, Raw: body, Info: info}
	}
	// The physical marker tests do not assert these synthetic launch coordinates
	// are sufficient for the actual public grant/scope/Task admission.
	lp := pin(ln, l)
	sp := pin(sn, goalWatchMarkerV1{goalWatchModeV1, l.LaunchDigest, "stop", at.Add(10 * time.Second)})
	proof := goalSequenceAcceptedProofV2{TaskDigest: residentDigest([]byte("source"))}
	d, e := goalWatchTakeoverAcceptedDigestV1(proof)
	if e != nil {
		t.Fatal(e)
	}
	v, e := goalWatchTakeoverMarkerV1(l, lp, sp, nil, d, at.Add(20*time.Second))
	if e != nil || !goalWatchTakeoverMatchesV1(v, l, lp, sp, nil) {
		t.Fatal("exact launch-only stop marker refused", e)
	}
	tp := pin(tn, v)
	w := &goalWatchWitnessV1{launch: l, launchPin: lp, takeover: &goalWatchTakeoverWitnessV1{record: v, stopPin: sp, takeoverPin: tp}}
	if !w.takeoverAllowedV1(base, r) || !w.takeoverAcceptsV1(proof) {
		t.Fatal("valid durable launch-only foreground marker rejected")
	}
	proof.TaskDigest = residentDigest([]byte("different"))
	if w.takeoverAcceptsV1(proof) || goalWatchModeAllowedV1(base, TaskScope{}, r, goalSequenceGrantPinV3{}, nil) == nil {
		t.Fatal("changed A or ordinary incompatible mode accepted")
	}
	for _, candidate := range []goalWatchTakeoverV1{
		func() goalWatchTakeoverV1 {
			x := v
			x.At = at
			x.TakeoverDigest, _ = goalWatchTakeoverDigestV1(x)
			return x
		}(),
		func() goalWatchTakeoverV1 {
			x := v
			x.At = l.ExpiresAt
			x.TakeoverDigest, _ = goalWatchTakeoverDigestV1(x)
			return x
		}(),
		func() goalWatchTakeoverV1 {
			x := v
			x.Mode = goalWatchModeV1
			x.TakeoverDigest, _ = goalWatchTakeoverDigestV1(x)
			return x
		}(),
		func() goalWatchTakeoverV1 {
			x := v
			x.StopIdentity = residentDigest([]byte("foreign"))
			x.TakeoverDigest, _ = goalWatchTakeoverDigestV1(x)
			return x
		}(),
	} {
		if goalWatchTakeoverMatchesV1(candidate, l, lp, sp, nil) {
			t.Fatal("wrong time/mode/stop identity accepted")
		}
	}
	cp := pin(cn, goalWatchMarkerV1{goalWatchModeV1, l.LaunchDigest, "consume", at.Add(5 * time.Second)})
	if w.takeoverAllowedV1(base, r) {
		t.Fatal("original absence of consume changed")
	}
	consumed, e := goalWatchTakeoverMarkerV1(l, lp, sp, &cp, d, at.Add(20*time.Second))
	if e != nil || !goalWatchTakeoverMatchesV1(consumed, l, lp, sp, &cp) || goalWatchTakeoverMatchesV1(consumed, l, lp, sp, nil) {
		t.Fatal("exact consumed vs absent fork")
	}
	if e = base.Remove(cn); e != nil {
		t.Fatal(e)
	}
	if e = base.Rename(sn, sn+".old"); e != nil {
		t.Fatal(e)
	}
	if e = writeResidentReceipt(base, sn, sp.Raw); e != nil {
		t.Fatal(e)
	}
	if w.takeoverAllowedV1(base, r) {
		t.Fatal("same-byte replaced stop file accepted")
	}
}
