package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

var nativeWatchIDPattern = regexp.MustCompile("^watch_[a-f0-9]{64}$")

// Private classification only; old public single cold masks it to bare unknown.
var errNativeSignalWatchBackgroundMode = errors.New("native watch start belongs to background mode")

func nativeSignalWatchID(root, id string, rev uint64) (string, error) {
	if root == "" || !personal.ValidMandateID(id) || rev == 0 {
		return "", ErrTaskConflict
	}
	digest, e := canonicaljson.Fingerprint("yifold-native-watch-slot-v1", struct {
		Root, ID string
		Revision uint64
	}{root, id, rev})
	if e != nil {
		return "", e
	}
	return "watch_" + strings.TrimPrefix(digest, "sha256:"), nil
}

type nativeWatchClaim struct {
	WatchID, MandateID, ReviewDigest, SpecDigest, RecordDigest, InitialDigest string
	Revision                                                                  uint64
	InitialChecks, MaxChecks                                                  int
	StartedAt, Until                                                          time.Time
	Mode                                                                      string `json:",omitempty"`
}
type nativeWatchIntent struct {
	Index       int
	Revision    uint64
	PriorDigest string
	At          time.Time
}
type nativeWatchResult struct {
	Index                              int
	Revision                           uint64
	MandateDigest, Result, CheckDigest string
	At                                 time.Time
}
type nativeWatchFinal struct {
	Attempted, Confirmed int
	LastRevision         uint64
	LastResult, Reason   string
	At                   time.Time
}
type nativeSignalWatchHandle struct {
	path, canonical           string
	root, dir                 *os.Root
	rootInfo, dirInfo         os.FileInfo
	claim                     nativeWatchClaim
	claimBytes                []byte
	claimInfo, intentInfo     os.FileInfo
	intentBytes               []byte
	previous                  personal.Mandate
	previousInfo              os.FileInfo
	lastDigest                string
	attempted, confirmed      int
	lastResult                string
	closed, failed, finalized bool
	background                *nativeSignalBackgroundWatchLaunchHandle
}

func nativeWatchDigest(m personal.Mandate) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-watch-mandate-v1", m)
}
func nativeWatchSpecDigest(m personal.Mandate) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-watch-spec-v1", struct {
		Spec    personal.MandateSpec
		Role    string
		Created time.Time
	}{m.Spec, m.AgentDigest, m.Created})
}
func nativeWatchRecordDigest(r PersonalRecord) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-watch-record-v1", r)
}
func watchIntentName(i int) string { return fmt.Sprintf("step-%02d-intent.json", i) }
func watchResultName(i int) string { return fmt.Sprintf("step-%02d-result.json", i) }

func nativeWatchClaimValid(c nativeWatchClaim, canonical, id string) bool {
	expected, e := nativeSignalWatchID(canonical, c.MandateID, c.Revision)
	return e == nil && expected == id && c.WatchID == id && (c.Mode == "" || c.Mode == nativeSignalBackgroundWatchMode && c.MaxChecks == 1) && c.Revision < nativeMaxSignalRevision && c.MaxChecks >= 1 && c.MaxChecks <= 8 && c.InitialChecks >= 0 && c.InitialChecks+c.MaxChecks <= personal.MaxChecks && !c.StartedAt.IsZero() && c.Until.After(c.StartedAt) && c.Until.Sub(c.StartedAt) <= 24*time.Hour && contract.ValidEvidenceDigest(c.ReviewDigest) && contract.ValidEvidenceDigest(c.SpecDigest) && contract.ValidEvidenceDigest(c.RecordDigest) && contract.ValidEvidenceDigest(c.InitialDigest)
}
func (h *nativeSignalWatchHandle) current() bool {
	return h != nil && !h.closed && nativePersonalRootCurrent(h.root, h.path, h.canonical, h.rootInfo) && probeChildCurrent(h.root, h.dir, h.claim.WatchID, h.dirInfo) &&
		(h.background == nil || detachedObservationDirectoryInfo(h.dirInfo) && h.background.VerifyAgainst(h.root, h.canonical) == nil)
}
func (h *nativeSignalWatchHandle) verifyClaim() error {
	if !h.current() {
		return ErrStateCorrupt
	}
	info, e := h.dir.Lstat("start.json")
	if e != nil || !os.SameFile(info, h.claimInfo) || h.background != nil && !nativeTodoReminderBackgroundPrivateFile(info) {
		return ErrStateCorrupt
	}
	b, e := readAssistantProbeBytesPinned(h.dir, "start.json", h.claimInfo)
	if e != nil || !nativeWatchClaimValid(h.claim, h.canonical, h.claim.WatchID) || !bytes.Equal(b, h.claimBytes) || !h.current() {
		return ErrStateCorrupt
	}
	return nil
}
func (h *nativeSignalWatchHandle) Close() error {
	if h == nil || h.closed {
		return nil
	}
	h.closed = true
	var e error
	if h.dir != nil {
		e = h.dir.Close()
	}
	if h.root != nil {
		e = errors.Join(e, h.root.Close())
	}
	return e
}

func claimNativeSignalWatch(ctx context.Context, state string, plan NativeSignalWatchPreview) (*nativeSignalWatchHandle, error) {
	return claimNativeSignalWatchMode(ctx, state, plan, nil)
}
func claimNativeSignalBackgroundWatch(ctx context.Context, state string, plan NativeSignalWatchPreview, bg *nativeSignalBackgroundWatchLaunchHandle) (*nativeSignalWatchHandle, error) {
	if bg == nil || bg.claimReserve(nativeSignalBackgroundWatchGrantFromPlan(plan)) != nil {
		return nil, ErrTaskConflict
	}
	return claimNativeSignalWatchMode(ctx, state, plan, bg)
}
func claimNativeSignalWatchMode(ctx context.Context, state string, plan NativeSignalWatchPreview, background *nativeSignalBackgroundWatchLaunchHandle) (out *nativeSignalWatchHandle, err error) {
	if !nativeWatchIDPattern.MatchString(plan.WatchID) || !validNativeTrackAction(plan.MandateID, plan.Revision) || plan.MaxChecks < 1 || plan.MaxChecks > 8 || ctx.Err() != nil {
		return nil, ErrTaskConflict
	}
	_, seed, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		return nil, e
	}
	path, e := assistantRoot(state)
	if e != nil {
		return nil, e
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return nil, e
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		return nil, e
	}
	h := &nativeSignalWatchHandle{path: path, canonical: canonical, root: root, rootInfo: info, background: background}
	defer func() {
		if err != nil {
			err = errors.Join(err, h.Close())
			out = nil
		}
	}()
	current := func() bool {
		return nativePersonalRootCurrent(root, path, canonical, info) && nativeSignalBackgroundWatchFence(root, canonical, plan, background) == nil
	}
	if !current() {
		return nil, ErrTaskConflict
	}
	name := plan.MandateID + ".json"
	mi, e := root.Lstat(name)
	if e != nil || background != nil && !nativeSignalBackgroundPrivateData(mi) {
		if e == nil {
			e = ErrStateCorrupt
		}
		return nil, e
	}
	m, e := nativeTrackCheckpoint(root, plan.MandateID, mi)
	if e != nil {
		return nil, e
	}
	if background != nil {
		fi, fe := root.Lstat(seed.name())
		if fe != nil || !nativeSignalBackgroundPrivateData(fi) {
			return nil, ErrStateCorrupt
		}
	}
	f, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil {
		return nil, e
	}
	if f.absent || !current() || m.AgentDigest != seed.Agent || background != nil && !nativeSignalBackgroundPrivateData(f.info) {
		return nil, ErrTaskConflict
	}
	q := NativeSignalWatchRequest{MandateID: plan.MandateID, Revision: plan.Revision, DurationMinutes: plan.DurationMinutes, MaxChecks: plan.MaxChecks}
	initial, e := prepareNativeSignalWatch(canonical, m, f.file, f.baseDigest, q, plan.CreatedAt, time.Now())
	if e != nil || !reflect.DeepEqual(plan, initial) {
		return nil, ErrTaskConflict
	}
	// Use only the two already existing identities, preserving the original lock order.
	for _, file := range []string{name + ".lock", seed.name() + ".lock"} {
		observed, e := root.Lstat(file)
		if e != nil || !nativeTrackLockInfo(observed) || background != nil && !nativeSignalBackgroundPrivateData(observed) {
			return nil, ErrStateCorrupt
		}
		lease, e := lock.AcquireExistingPinned(filepath.Join(path, file), observed)
		if e != nil {
			return nil, e
		}
		defer func() {
			if re := lease.Release(); re != nil {
				err = errors.Join(err, re)
			}
		}()
		if !current() {
			return nil, ErrStateCorrupt
		}
	}
	latest, e := root.Lstat(name)
	if e != nil || !os.SameFile(latest, mi) || background != nil && !nativeSignalBackgroundPrivateData(latest) {
		return nil, ErrStateCorrupt
	}
	again, e := nativeTrackCheckpoint(root, plan.MandateID, latest)
	if e != nil || !reflect.DeepEqual(m, again) {
		return nil, ErrStateCorrupt
	}
	if background != nil {
		fi, fe := root.Lstat(seed.name())
		if fe != nil || !nativeSignalBackgroundPrivateData(fi) {
			return nil, ErrStateCorrupt
		}
	}
	after, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(f, after) || !current() || background != nil && !nativeSignalBackgroundPrivateData(after.info) {
		return nil, ErrStateCorrupt
	}
	now := time.Now().UTC()
	exact, e := prepareNativeSignalWatch(canonical, m, after.file, after.baseDigest, q, plan.CreatedAt, now)
	if e != nil || !reflect.DeepEqual(plan, exact) || ctx.Err() != nil {
		return nil, ErrTaskConflict
	}
	r, e := nativeBoundTrackRecord(after.file, m, now)
	if e != nil {
		return nil, e
	}
	sd, e := nativeWatchSpecDigest(m)
	if e != nil {
		return nil, e
	}
	rd, e := nativeWatchRecordDigest(r)
	if e != nil {
		return nil, e
	}
	md, e := nativeWatchDigest(m)
	if e != nil {
		return nil, e
	}
	receiptProof := plan.ReviewDigest
	if background != nil {
		receiptProof = background.launch.ReviewDigest
	}
	h.claim = nativeWatchClaim{WatchID: plan.WatchID, MandateID: plan.MandateID, ReviewDigest: receiptProof, SpecDigest: sd, RecordDigest: rd, InitialDigest: md, Revision: plan.Revision, InitialChecks: len(m.History), MaxChecks: plan.MaxChecks, StartedAt: now, Until: plan.Until}
	if background != nil {
		h.claim.Mode = nativeSignalBackgroundWatchMode
	}
	if !nativeWatchClaimValid(h.claim, canonical, plan.WatchID) {
		return nil, ErrStateCorrupt
	}
	if !current() {
		return nil, ErrTaskConflict
	}
	if e = root.Mkdir(plan.WatchID, 0700); e != nil {
		return nil, ErrTaskConflict
	}
	if e = syncAssistantProbeDir(root); e != nil {
		return nil, e
	}
	h.dir, h.dirInfo, e = openAssistantProbeChild(root, plan.WatchID)
	if e != nil || !h.current() {
		return nil, ErrStateCorrupt
	}
	h.claimBytes, e = writeAssistantProbeRecord(h.dir, "start.json", h.claim)
	if e != nil {
		return nil, e
	}
	h.claimInfo, e = h.dir.Lstat("start.json")
	if e != nil {
		return nil, e
	}
	h.previous, h.previousInfo, h.lastDigest = m, mi, md
	if e = h.verifyClaim(); e != nil {
		return nil, e
	}
	return h, nil
}

func (h *nativeSignalWatchHandle) BeginRound(ctx context.Context, expectedRev uint64) (err error) {
	if h == nil || h.closed || h.failed || h.finalized {
		return ErrTaskConflict
	}
	defer func() {
		if err != nil {
			h.failed = true
		}
	}()
	now := time.Now().UTC()
	if ctx.Err() != nil || !now.Before(h.claim.Until) || now.Before(h.claim.StartedAt) || h.attempted != h.confirmed || h.attempted >= h.claim.MaxChecks || expectedRev != h.claim.Revision+uint64(h.confirmed) || expectedRev != h.previous.Revision || h.confirmed > 0 && h.lastResult != personal.SignalSame {
		return ErrTaskConflict
	}
	if err = h.verifyClaim(); err != nil {
		return err
	}
	name := h.claim.MandateID + ".json"
	_, seed, err := nativePersonalMemoryScope(filepath.Dir(h.path), "explorer")
	if err != nil {
		return err
	}
	if seed.Agent != h.previous.AgentDigest {
		return ErrTaskConflict
	}
	// Pin and take the original locks briefly, without holding them during the actual check.
	for _, file := range []string{name + ".lock", seed.name() + ".lock"} {
		info, e := h.root.Lstat(file)
		if e != nil || !nativeTrackLockInfo(info) || h.background != nil && !nativeSignalBackgroundPrivateData(info) {
			return ErrStateCorrupt
		}
		lease, e := lock.AcquireExistingPinned(filepath.Join(h.path, file), info)
		if e != nil {
			return e
		}
		defer func() { err = errors.Join(err, lease.Release()) }()
		if err = h.verifyClaim(); err != nil {
			return err
		}
	}
	info, err := h.root.Lstat(name)
	if err != nil || !os.SameFile(info, h.previousInfo) || h.background != nil && !nativeSignalBackgroundPrivateData(info) {
		return ErrStateCorrupt
	}
	m, err := nativeTrackCheckpoint(h.root, h.claim.MandateID, info)
	if err != nil || !reflect.DeepEqual(m, h.previous) {
		return ErrStateCorrupt
	}
	now = time.Now().UTC()
	if !nativeSignalTickDue(m, now) || !now.Before(h.claim.Until) || ctx.Err() != nil {
		return ErrTaskConflict
	}
	if h.background != nil {
		fi, fe := h.root.Lstat(seed.name())
		if fe != nil || !nativeSignalBackgroundPrivateData(fi) {
			return ErrStateCorrupt
		}
	}
	f, err := readNativePersonalPinned(h.root, h.canonical, seed)
	if err != nil || f.absent || h.background != nil && !nativeSignalBackgroundPrivateData(f.info) {
		return ErrTaskConflict
	}
	r, err := nativeBoundTrackRecord(f.file, m, now)
	if err != nil {
		return err
	}
	digest, err := nativeWatchRecordDigest(r)
	if err != nil || digest != h.claim.RecordDigest {
		return ErrTaskConflict
	}
	if err = h.verifyClaim(); err != nil {
		return err
	}
	i := h.attempted + 1
	intent := nativeWatchIntent{Index: i, Revision: expectedRev, PriorDigest: h.lastDigest, At: now}
	if h.intentBytes, err = writeAssistantProbeRecord(h.dir, watchIntentName(i), intent); err != nil {
		return err
	}
	h.attempted = i
	h.intentInfo, err = h.dir.Lstat(watchIntentName(i))
	if err != nil {
		return err
	}
	return h.VerifyRound()
}

// VerifyRound 在真正发送前只核对本次持久领取及当前意图，而不去修改已进入 pending 的委托。
func (h *nativeSignalWatchHandle) VerifyRound() error {
	if h == nil || h.closed || h.failed || h.finalized || h.attempted != h.confirmed+1 || !time.Now().Before(h.claim.Until) {
		return ErrTaskConflict
	}
	if e := h.verifyClaim(); e != nil {
		return e
	}
	name := watchIntentName(h.attempted)
	info, e := h.dir.Lstat(name)
	if e != nil || !os.SameFile(info, h.intentInfo) || h.background != nil && !nativeTodoReminderBackgroundPrivateFile(info) {
		return ErrStateCorrupt
	}
	raw, e := readAssistantProbeBytesPinned(h.dir, name, h.intentInfo)
	if e != nil || !bytes.Equal(raw, h.intentBytes) || !h.current() {
		return ErrStateCorrupt
	}
	return nil
}

func (h *nativeSignalWatchHandle) FinishRound(ctx context.Context, receipt NativeSignalTrackActionReceipt) (err error) {
	if h == nil || h.closed || h.failed || h.finalized {
		return ErrTaskConflict
	}
	defer func() {
		if err != nil {
			h.failed = true
		}
	}()
	if ctx.Err() != nil || h.attempted != h.confirmed+1 || receipt.Status != "applied" || receipt.Action != "tick" || receipt.MandateID != h.claim.MandateID || receipt.BaseRevision != h.previous.Revision || receipt.NewRevision != receipt.BaseRevision+1 || receipt.View == nil || receipt.View.LastCheck == nil {
		return ErrTaskConflict
	}
	if err = h.VerifyRound(); err != nil {
		return err
	}
	intent, _, err := readAssistantProbeRecord[nativeWatchIntent](h.dir, watchIntentName(h.attempted))
	if err != nil || intent.Index != h.attempted || intent.Revision != h.previous.Revision || intent.PriorDigest != h.lastDigest {
		return ErrStateCorrupt
	}
	name := h.claim.MandateID + ".json"
	mi, err := h.root.Lstat(name)
	if err != nil || h.background != nil && !nativeSignalBackgroundPrivateData(mi) {
		if err == nil {
			err = ErrStateCorrupt
		}
		return err
	}
	m, err := nativeTrackCheckpoint(h.root, h.claim.MandateID, mi)
	if err != nil || m.Revision != receipt.NewRevision || len(m.History) != len(h.previous.History)+1 || !reflect.DeepEqual(m.History[:len(h.previous.History)], h.previous.History) || !reflect.DeepEqual(m.Spec, h.previous.Spec) || m.AgentDigest != h.previous.AgentDigest || m.State != h.previous.State {
		return ErrTaskConflict
	}
	last := m.History[len(m.History)-1]
	actual := receipt.View.LastCheck
	if receipt.View.Revision != m.Revision || actual.Result != last.Signal || actual.Digest != last.Digest || !actual.At.Equal(last.At) || last.At.Before(intent.At) || !last.At.Before(h.claim.Until) || !validNativeWatchResult(last.Signal) {
		return ErrTaskConflict
	}
	sd, err := nativeWatchSpecDigest(m)
	if err != nil || sd != h.claim.SpecDigest {
		return ErrStateCorrupt
	}
	md, err := nativeWatchDigest(m)
	if err != nil {
		return err
	}
	// Receipt must be built from the exact durable revision, not the caller's projection alone.
	latest, err := h.root.Lstat(name)
	if err != nil || !os.SameFile(mi, latest) || h.background != nil && !nativeSignalBackgroundPrivateData(latest) {
		return ErrStateCorrupt
	}
	again, err := nativeTrackCheckpoint(h.root, h.claim.MandateID, latest)
	if err != nil || !reflect.DeepEqual(again, m) {
		return ErrStateCorrupt
	}
	if err = h.verifyClaim(); err != nil {
		return err
	}
	rec := nativeWatchResult{Index: h.attempted, Revision: m.Revision, MandateDigest: md, Result: last.Signal, CheckDigest: last.Digest, At: last.At}
	if _, err = writeAssistantProbeRecord(h.dir, watchResultName(h.attempted), rec); err != nil {
		return err
	}
	h.confirmed = h.attempted
	h.previous, h.previousInfo, h.lastDigest, h.lastResult = m, mi, md, last.Signal
	return h.verifyClaim()
}
func validNativeWatchResult(s string) bool {
	switch s {
	case personal.SignalSame, personal.SignalChanged, personal.SignalLost, personal.SignalUnavailable:
		return true
	}
	return false
}
func validNativeWatchReason(s string) bool {
	switch s {
	case "elapsed", "budget", "changed", "source_lost", "unavailable", "control_changed", "pending", "cancelled", "unknown":
		return true
	}
	return false
}

func nativeWatchView(c nativeWatchClaim, a, b int, last, reason, status string) NativeSignalWatchView {
	return NativeSignalWatchView{WatchID: c.WatchID, MandateID: c.MandateID, ReviewDigest: c.ReviewDigest, Status: status, Reason: reason, LastResult: last, BaseRevision: c.Revision, LastRevision: c.Revision + uint64(b), StartedAt: &c.StartedAt, Until: &c.Until, MaxChecks: &c.MaxChecks, ChecksAttempted: &a, ChecksConfirmed: &b}
}
func validNativeWatchFinal(c nativeWatchClaim, r nativeWatchFinal, a, b int, last string) bool {
	if r.Attempted != a || r.Confirmed != b || r.LastRevision != c.Revision+uint64(b) || r.LastResult != last || !validNativeWatchReason(r.Reason) || r.At.Before(c.StartedAt) {
		return false
	}
	if a > b {
		return r.Reason == "unknown" || r.Reason == "pending" || r.Reason == "cancelled"
	}
	switch r.Reason {
	case "budget":
		return a == c.MaxChecks && a == b
	case "elapsed":
		return !r.At.Before(c.Until)
	case "changed":
		return last == personal.SignalChanged
	case "source_lost":
		return last == personal.SignalLost || b == 0 || last == personal.SignalSame
	case "unavailable":
		return last == personal.SignalUnavailable
	}
	return true
}

func (h *nativeSignalWatchHandle) Finish(reason string) (NativeSignalWatchView, error) {
	if h == nil || h.closed || h.finalized {
		return NativeSignalWatchView{}, ErrTaskConflict
	}
	h.finalized = true
	if h.failed || h.attempted != h.confirmed {
		reason = "unknown"
	}
	if e := h.verifyClaim(); e != nil {
		return NativeSignalWatchView{}, e
	}
	now := time.Now().UTC()
	r := nativeWatchFinal{Attempted: h.attempted, Confirmed: h.confirmed, LastRevision: h.claim.Revision + uint64(h.confirmed), LastResult: h.lastResult, Reason: reason, At: now}
	if !validNativeWatchFinal(h.claim, r, h.attempted, h.confirmed, h.lastResult) {
		return NativeSignalWatchView{}, ErrTaskConflict
	}
	if _, e := writeAssistantProbeRecord(h.dir, "final.json", r); e != nil {
		return NativeSignalWatchView{}, e
	}
	// Read through the independent cold path rather than relying on counters only.
	var v NativeSignalWatchView
	var e error
	if h.background == nil {
		v, e = readNativeSignalWatch(context.Background(), filepath.Dir(h.path), h.claim.WatchID)
	} else {
		v, e = readNativeSignalBackgroundWatchInnerPinned(context.Background(), h.background.anchor, h.claim.WatchID)
	}
	if e != nil || !h.current() {
		return NativeSignalWatchView{}, ErrStateCorrupt
	}
	return v, nil
}
func readNativeSignalWatch(ctx context.Context, state, id string) (NativeSignalWatchView, error) {
	unknown := NativeSignalWatchView{WatchID: id, Status: "unconfirmed"}
	missing := NativeSignalWatchView{WatchID: id, Status: "not_found"}
	if !nativeWatchIDPattern.MatchString(id) {
		return NativeSignalWatchView{}, ErrTaskConflict
	}
	if e := ctx.Err(); e != nil {
		return NativeSignalWatchView{}, e
	}
	path, e := assistantRoot(state)
	if e != nil {
		return unknown, nil
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return unknown, nil
	}
	root, info, e := openAssistantProbeRoot(path)
	if errors.Is(e, os.ErrNotExist) {
		if _, last := os.Lstat(path); errors.Is(last, os.ErrNotExist) {
			return missing, nil
		}
		return unknown, nil
	}
	if e != nil {
		return unknown, nil
	}
	defer root.Close()
	v, e := readNativeSignalWatchPinned(ctx, root, path, canonical, info, id, nil)
	if errors.Is(e, errNativeSignalWatchBackgroundMode) {
		return unknown, nil
	}
	return v, e
}

// The caller enumerating a root may supply the observed child identity.
// A disappeared candidate is not absence when it was already listed.
func readNativeSignalWatchPinned(ctx context.Context, root *os.Root, path, canonical string, info os.FileInfo, id string, expected os.FileInfo) (NativeSignalWatchView, error) {
	return readNativeSignalWatchPinnedForMode(ctx, root, path, canonical, info, id, expected, "")
}
func readNativeSignalWatchPinnedForMode(ctx context.Context, root *os.Root, path, canonical string, info os.FileInfo, id string, expected os.FileInfo, mode string) (NativeSignalWatchView, error) {
	unknown := NativeSignalWatchView{WatchID: id, Status: "unconfirmed"}
	missing := NativeSignalWatchView{WatchID: id, Status: "not_found"}
	if e := ctx.Err(); e != nil {
		return NativeSignalWatchView{}, e
	}
	if !nativeWatchIDPattern.MatchString(id) || !nativePersonalRootCurrent(root, path, canonical, info) {
		return unknown, nil
	}
	dir, di, e := openAssistantProbeChild(root, id)
	if errors.Is(e, os.ErrNotExist) {
		if _, last := root.Lstat(id); expected == nil && errors.Is(last, os.ErrNotExist) && nativePersonalRootCurrent(root, path, canonical, info) {
			return missing, nil
		}
		return unknown, nil
	}
	if e != nil {
		return unknown, nil
	}
	defer dir.Close()
	if expected != nil && !os.SameFile(expected, di) {
		return unknown, nil
	}
	current := func() bool {
		return nativePersonalRootCurrent(root, path, canonical, info) && probeChildCurrent(root, dir, id, di)
	}
	c, cb, e := readAssistantProbeRecord[nativeWatchClaim](dir, "start.json")
	if e != nil || !nativeWatchClaimValid(c, canonical, id) || !current() {
		return unknown, nil
	}
	// A proven background start cannot be called foreground even if both
	// auxiliary launch/consume paths are later absent. The legacy receipt
	// JSON stays byte-for-byte unchanged for empty mode.
	if c.Mode != mode {
		if mode == "" && c.Mode == nativeSignalBackgroundWatchMode {
			return unknown, errNativeSignalWatchBackgroundMode
		}
		return unknown, ErrStateCorrupt
	}
	names, e := dir.Open(".")
	if e != nil {
		return unknown, nil
	}
	entries, re := names.Readdirnames(20)
	ce := names.Close()
	if (re != nil && !errors.Is(re, io.EOF)) || ce != nil || len(entries) > 18 {
		return unknown, nil
	}
	allowed := map[string]bool{"start.json": true}
	a, b := 0, 0
	last, prior := "", c.InitialDigest
	previousAt := c.StartedAt
	proven := true
	for i := 1; i <= c.MaxChecks; i++ {
		iname := watchIntentName(i)
		in, _, ie := readAssistantProbeRecord[nativeWatchIntent](dir, iname)
		if errors.Is(ie, os.ErrNotExist) {
			break
		}
		if ie != nil || in.Index != i || in.Revision != c.Revision+uint64(b) || in.PriorDigest != prior || in.At.Before(previousAt) || !in.At.Before(c.Until) || last != "" && last != personal.SignalSame {
			proven = false
			break
		}
		allowed[iname] = true
		a++
		rname := watchResultName(i)
		result, _, rr := readAssistantProbeRecord[nativeWatchResult](dir, rname)
		if errors.Is(rr, os.ErrNotExist) {
			break
		}
		if rr != nil || result.Index != i || result.Revision != in.Revision+1 || !validNativeWatchResult(result.Result) || !contract.ValidEvidenceDigest(result.MandateDigest) || !contract.ValidEvidenceDigest(result.CheckDigest) || result.At.Before(in.At) || !result.At.Before(c.Until) {
			proven = false
			break
		}
		allowed[rname] = true
		b++
		last, prior, previousAt = result.Result, result.MandateDigest, result.At
	}
	v := nativeWatchView(c, a, b, last, "unknown", "unconfirmed")
	r, _, e := readAssistantProbeRecord[nativeWatchFinal](dir, "final.json")
	if e == nil {
		allowed["final.json"] = true
	}
	if len(entries) != len(allowed) {
		proven = false
	}
	for _, name := range entries {
		if !allowed[name] {
			proven = false
		}
	}
	if !proven || !current() {
		return unknown, nil
	}
	if e != nil {
		return v, nil
	}
	if !validNativeWatchFinal(c, r, a, b, last) {
		return unknown, nil
	}
	// Terminal is immutable. A second exact directory scan rejects a concurrent
	// change between reading the steps and returning the terminal projection.
	reopened, se := dir.Open(".")
	if se != nil {
		return unknown, nil
	}
	secondEntries, se := reopened.Readdirnames(20)
	closeErr := reopened.Close()
	if (se != nil && !errors.Is(se, io.EOF)) || closeErr != nil || len(secondEntries) != len(allowed) {
		return unknown, nil
	}
	for _, n := range secondEntries {
		if !allowed[n] {
			return unknown, nil
		}
	}
	c2, cb2, e := readAssistantProbeRecord[nativeWatchClaim](dir, "start.json")
	if e != nil || !reflect.DeepEqual(c, c2) || !bytes.Equal(cb, cb2) || !current() {
		return unknown, nil
	}
	status := "ended"
	if r.Reason == "unknown" || r.Reason == "pending" || a != b {
		status = "unconfirmed"
	}
	return nativeWatchView(c, a, b, last, r.Reason, status), nil
}
