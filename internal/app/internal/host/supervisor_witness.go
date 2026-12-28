package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

const (
	SupervisorLaunchWitnessFileV1 = "supervisor-wait-accepted-launch-v1.json"
	supervisorLaunchWitnessMax    = 16 * 1024
	supervisorLaunchTimeoutMax    = 2 * time.Hour
)

var errSupervisorWitness = errors.New("original supervisor launch witness unavailable")

// SupervisorLaunchWitnessSlotV1 preserves the exact initial prepared coordinates,
// budget and admission evidence seals; these are historical facts, not authority.
type SupervisorLaunchWitnessSlotV1 struct {
	RuntimeHostSupervisedAnchor
	MaxModelRequests         uint64 `json:"max_model_requests"`
	ReviewedPlanDigest       string `json:"reviewed_plan_digest"`
	DefinitionArtifactSHA256 string `json:"definition_artifact_sha256"`
	AcceptanceDigest         string `json:"acceptance_digest"`
	WorkerAdmissionDigest    string `json:"worker_admission_digest"`
	ReviewAdmissionDigest    string `json:"review_admission_digest"`
}

// SupervisorLaunchWitnessV1 records one explicitly selected foreground launch.
// It does not represent a current permission, execution proof or process owner.
type SupervisorLaunchWitnessV1 struct {
	Version             int                             `json:"version"`
	HostID              string                          `json:"host_id"`
	Mode                string                          `json:"mode"`
	StartedAt           time.Time                       `json:"started_at"`
	Deadline            time.Time                       `json:"deadline"`
	RequestedTimeoutNS  int64                           `json:"requested_timeout_ns"`
	ConfigFingerprint   string                          `json:"config_fingerprint"`
	ScopeSHA256         string                          `json:"scope_sha256"`
	ScopeDigest         string                          `json:"scope_digest"`
	WorkspaceIdentity   string                          `json:"workspace_identity"`
	StateIdentity       string                          `json:"state_identity"`
	ControlBaseIdentity string                          `json:"control_base_identity"`
	HostIdentity        string                          `json:"host_identity"`
	ConfigPathDigest    string                          `json:"config_path_digest"`
	ConfigIdentity      string                          `json:"config_identity"`
	ScopeIdentity       string                          `json:"scope_identity"`
	WitnessIdentity     string                          `json:"witness_identity"`
	Slots               []SupervisorLaunchWitnessSlotV1 `json:"slots"`
}

// SupervisorLaunchWitnessViewV1 is a bounded historical observation.
type SupervisorLaunchWitnessViewV1 struct {
	HostID              string                     `json:"host_id"`
	Status              string                     `json:"status"`
	LaunchDigest        string                     `json:"launch_digest,omitempty"`
	DeadlineObservation string                     `json:"deadline_observation,omitempty"`
	Witness             *SupervisorLaunchWitnessV1 `json:"witness,omitempty"`
}

func supervisorWitnessDigest(body []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(body))
}
func supervisorWitnessLaunchDigest(body []byte) string {
	return supervisorWitnessDigest(append([]byte("yifold.supervisor-wait-accepted-launch.v1\x00"), body...))
}
func supervisorWitnessScopeDigest(scope RuntimeHostControlScope) string {
	return supervisorWitnessDigest([]byte("yifold-supervisor-witness-scope-v1\x00" + scope.Workspace + "\x00" + scope.StateDir))
}

func supervisorWitnessSamePath(path string, info os.FileInfo) bool {
	if info == nil || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	canonical, e := filepath.EvalSymlinks(path)
	current, ce := os.Lstat(path)
	return e == nil && ce == nil && canonical == path && os.SameFile(info, current) && supervisorWitnessObjectIdentity(info) != "" &&
		supervisorWitnessObjectIdentity(info) == supervisorWitnessObjectIdentity(current)
}

// SupervisorWitnessConfigIdentity checks only metadata of the already resolved
// literal explicit config path. No key values or config bytes are read here.
func SupervisorWitnessConfigIdentity(path string, info os.FileInfo) (string, string, error) {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || !supervisorWitnessSamePath(path, info) {
		return "", "", errSupervisorWitness
	}
	return supervisorWitnessDigest([]byte("yifold-supervisor-witness-config-path-v1\x00" + path)), supervisorWitnessObjectIdentity(info), nil
}

func supervisorWitnessAnchors(slots []SupervisorLaunchWitnessSlotV1) ([]RuntimeHostSupervisedAnchor, error) {
	if len(slots) < 1 || len(slots) > RuntimeHostSupervisedSlotMax {
		return nil, errSupervisorWitness
	}
	anchors := make([]RuntimeHostSupervisedAnchor, 0, len(slots))
	tasks, workflows := map[string]bool{}, map[string]bool{}
	for _, s := range slots {
		a := s.RuntimeHostSupervisedAnchor
		if !ValidSelection(RuntimeHostSelectedTask(a)) || tasks[string(a.Task)] || workflows[a.Workflow] || s.MaxModelRequests == 0 || s.MaxModelRequests > 9007199254740991 || !bytes.Equal(contract.Redact([]byte(a.Task)), []byte(a.Task)) || !bytes.Equal(contract.Redact([]byte(a.Workflow)), []byte(a.Workflow)) {
			return nil, errSupervisorWitness
		}
		for _, d := range []string{s.ReviewedPlanDigest, s.DefinitionArtifactSHA256, s.AcceptanceDigest, s.WorkerAdmissionDigest, s.ReviewAdmissionDigest} {
			if !contract.ValidEvidenceDigest(d) {
				return nil, errSupervisorWitness
			}
		}
		tasks[string(a.Task)], workflows[a.Workflow] = true, true
		anchors = append(anchors, a)
	}
	return anchors, nil
}

func supervisorWitnessBytes(w SupervisorLaunchWitnessV1) ([]byte, error) {
	if w.Version != 1 || !ValidRuntimeHostControlID(w.HostID) || w.Mode != "wait_accepted" ||
		w.StartedAt.IsZero() || w.StartedAt.Location() != time.UTC || w.Deadline.Location() != time.UTC ||
		w.RequestedTimeoutNS <= 0 || w.RequestedTimeoutNS > int64(supervisorLaunchTimeoutMax) ||
		!w.Deadline.After(w.StartedAt) || w.Deadline.After(w.StartedAt.Add(time.Duration(w.RequestedTimeoutNS))) {
		return nil, errSupervisorWitness
	}
	for _, d := range []string{w.ConfigFingerprint, w.ScopeSHA256, w.ScopeDigest, w.WorkspaceIdentity, w.StateIdentity, w.ControlBaseIdentity, w.HostIdentity, w.ConfigPathDigest, w.ConfigIdentity, w.ScopeIdentity, w.WitnessIdentity} {
		if !contract.ValidEvidenceDigest(d) {
			return nil, errSupervisorWitness
		}
	}
	if _, e := supervisorWitnessAnchors(w.Slots); e != nil {
		return nil, e
	}
	body, e := json.Marshal(w)
	if e != nil || len(body) > supervisorLaunchWitnessMax {
		return nil, errSupervisorWitness
	}
	return body, nil
}

// 返回缺失只在真实 Lstat 不存在时；所有其它不确定情况拒绝。
func readSupervisorWitnessReceipt(root *os.Root, name string, limit int64) ([]byte, os.FileInfo, error) {
	info, e := root.Lstat(name)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil, nil
	}
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() < 0 || info.Size() > limit || supervisorWitnessObjectIdentity(info) == "" {
		return nil, nil, errSupervisorWitness
	}
	f, e := OpenReceipt(root, name)
	if e != nil {
		return nil, nil, errSupervisorWitness
	}
	opened, e := f.Stat()
	if e != nil || !os.SameFile(info, opened) || supervisorWitnessObjectIdentity(info) != supervisorWitnessObjectIdentity(opened) || opened.Size() != info.Size() || !opened.ModTime().Equal(info.ModTime()) {
		_ = f.Close()
		return nil, nil, errSupervisorWitness
	}
	body, re := io.ReadAll(io.LimitReader(f, limit+1))
	afterFD, fe := f.Stat()
	closeErr := f.Close()
	after, ae := root.Lstat(name)
	if re != nil || fe != nil || closeErr != nil || ae != nil || int64(len(body)) != info.Size() {
		return nil, nil, errSupervisorWitness
	}
	for _, a := range []os.FileInfo{afterFD, after} {
		if !os.SameFile(info, a) || supervisorWitnessObjectIdentity(info) != supervisorWitnessObjectIdentity(a) || a.Size() != info.Size() || !a.ModTime().Equal(info.ModTime()) {
			return nil, nil, errSupervisorWitness
		}
	}
	return body, info, nil
}

type supervisorWitnessScopeSample struct {
	raw     []byte
	info    os.FileInfo
	anchors []RuntimeHostSupervisedAnchor
}

func readSupervisorWitnessScope(root *os.Root) (supervisorWitnessScopeSample, error) {
	if _, e := root.Lstat(SelectionFile); !errors.Is(e, os.ErrNotExist) {
		return supervisorWitnessScopeSample{}, errSupervisorWitness
	}
	for _, name := range []string{HostControlDispatchLock, RuntimeHostSlotStopMarker} {
		body, info, e := readSupervisorWitnessReceipt(root, name, 0)
		if e != nil || info == nil || len(body) != 0 {
			return supervisorWitnessScopeSample{}, errSupervisorWitness
		}
	}
	body, info, e := readSupervisorWitnessReceipt(root, RuntimeHostSupervisorScopeFile, runtimeHostControlScopeMax)
	if e != nil || info == nil {
		return supervisorWitnessScopeSample{}, errSupervisorWitness
	}
	var anchors []RuntimeHostSupervisedAnchor
	if json.Unmarshal(body, &anchors) != nil || len(anchors) < 1 || len(anchors) > RuntimeHostSupervisedSlotMax {
		return supervisorWitnessScopeSample{}, errSupervisorWitness
	}
	encoded, e := json.Marshal(anchors)
	if e != nil || !bytes.Equal(encoded, body) {
		return supervisorWitnessScopeSample{}, errSupervisorWitness
	}
	tasks, workflows := map[string]bool{}, map[string]bool{}
	for _, a := range anchors {
		if !ValidSelection(RuntimeHostSelectedTask(a)) || tasks[string(a.Task)] || workflows[a.Workflow] {
			return supervisorWitnessScopeSample{}, errSupervisorWitness
		}
		tasks[string(a.Task)], workflows[a.Workflow] = true, true
	}
	return supervisorWitnessScopeSample{body, info, anchors}, nil
}

func supervisorWitnessScopeCurrent(scope RuntimeHostControlScope, base, root *os.Root, id string) (os.FileInfo, os.FileInfo, error) {
	if !supervisorWitnessSamePath(scope.Workspace, scope.workspaceInfo) || !supervisorWitnessSamePath(scope.StateDir, scope.stateInfo) {
		return nil, nil, errSupervisorWitness
	}
	b, e := base.Stat(".")
	r, re := root.Stat(".")
	if e != nil || re != nil || !b.IsDir() || !r.IsDir() || b.Mode().Perm() != 0700 || r.Mode().Perm() != 0700 ||
		!supervisorWitnessSamePath(filepath.Join(scope.StateDir, scope.dir), b) || !supervisorWitnessSamePath(filepath.Join(scope.StateDir, scope.dir, id), r) {
		return nil, nil, errSupervisorWitness
	}
	return b, r, nil
}

func supervisorWitnessNoAttempt(root *os.Root) bool {
	names := []string{RuntimeHostCancelMarker, RuntimeHostClosedMarker, RuntimeHostSupervisorOutcomeFile}
	for i := 1; i <= RuntimeHostSupervisedSlotMax; i++ {
		names = append(names, fmt.Sprintf("slot-%02d.attempting", i), fmt.Sprintf("slot-%02d.outcome", i))
	}
	for _, name := range names {
		if _, e := root.Lstat(name); !errors.Is(e, os.ErrNotExist) {
			return false
		}
	}
	return true
}

func supervisorWitnessTimeValid(ctx context.Context, w SupervisorLaunchWitnessV1, now time.Time) bool {
	deadline, ok := ctx.Deadline()
	return ctx.Err() == nil && ok && deadline.Equal(w.Deadline) && !now.Before(w.StartedAt) && now.Before(w.Deadline)
}

// WriteSupervisorLaunchWitnessV1 is used only by the already created explicit
// supervisor host before exposing its control ID. Never overwrite or recover.
func WriteSupervisorLaunchWitnessV1(ctx context.Context, scope RuntimeHostControlScope, root *os.Root, w SupervisorLaunchWitnessV1) (string, error) {
	if ctx == nil || root == nil || !ValidRuntimeHostControlID(w.HostID) || !supervisorWitnessTimeValid(ctx, w, time.Now()) || !supervisorWitnessNoAttempt(root) {
		return "", errSupervisorWitness
	}
	base, e := scope.OpenRuntimeHostControlBase(false)
	if e != nil {
		return "", errSupervisorWitness
	}
	defer base.Close()
	b, r, e := supervisorWitnessScopeCurrent(scope, base, root, w.HostID)
	if e != nil {
		return "", e
	}
	observed, e := readSupervisorWitnessScope(root)
	anchors, ae := supervisorWitnessAnchors(w.Slots)
	if e != nil || ae != nil || !reflect.DeepEqual(anchors, observed.anchors) {
		return "", errSupervisorWitness
	}
	w.ScopeSHA256, w.ScopeDigest = supervisorWitnessDigest(observed.raw), supervisorWitnessScopeDigest(scope)
	w.WorkspaceIdentity, w.StateIdentity = supervisorWitnessObjectIdentity(scope.workspaceInfo), supervisorWitnessObjectIdentity(scope.stateInfo)
	w.ControlBaseIdentity, w.HostIdentity = supervisorWitnessObjectIdentity(b), supervisorWitnessObjectIdentity(r)
	w.ScopeIdentity = supervisorWitnessObjectIdentity(observed.info)
	// Validate the whole known shape before creating the exclusive file.
	// Its actual physical identity replaces this unpersisted shape placeholder.
	w.WitnessIdentity = supervisorWitnessDigest([]byte("unpublished-witness-shape-v1"))
	if _, e := supervisorWitnessBytes(w); e != nil || !supervisorWitnessTimeValid(ctx, w, time.Now()) || !supervisorWitnessNoAttempt(root) {
		return "", errSupervisorWitness
	}
	f, e := root.OpenFile(SupervisorLaunchWitnessFileV1, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return "", errSupervisorWitness
	}
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		_ = f.Close()
		return "", errSupervisorWitness
	}
	w.WitnessIdentity = supervisorWitnessObjectIdentity(info)
	body, e := supervisorWitnessBytes(w)
	if e != nil || !supervisorWitnessTimeValid(ctx, w, time.Now()) {
		_ = f.Close()
		return "", errSupervisorWitness
	}
	n, we := f.Write(body)
	if we == nil && n != len(body) {
		we = io.ErrShortWrite
	}
	if errors.Join(we, f.Sync(), f.Close()) != nil {
		return "", errSupervisorWitness
	}
	dir, e := root.Open(".")
	if e != nil {
		return "", errSupervisorWitness
	}
	if errors.Join(dir.Sync(), dir.Close()) != nil {
		return "", errSupervisorWitness
	}
	observed2, readErr := readSupervisorWitnessSample(scope, base, root, w.HostID)
	if readErr != nil || observed2.witness == nil || !bytes.Equal(observed2.body, body) || !supervisorWitnessNoAttempt(root) || !supervisorWitnessTimeValid(ctx, w, time.Now()) {
		return "", errSupervisorWitness
	}
	return supervisorWitnessLaunchDigest(body), nil
}

type supervisorWitnessSample struct {
	scopeIdentity string
	scopeRaw      []byte
	witness       *SupervisorLaunchWitnessV1
	body          []byte
}

func readSupervisorWitnessSample(scope RuntimeHostControlScope, base, root *os.Root, id string) (supervisorWitnessSample, error) {
	b, r, e := supervisorWitnessScopeCurrent(scope, base, root, id)
	if e != nil {
		return supervisorWitnessSample{}, e
	}
	observed, e := readSupervisorWitnessScope(root)
	if e != nil {
		return supervisorWitnessSample{}, e
	}
	x := supervisorWitnessSample{scopeIdentity: supervisorWitnessObjectIdentity(observed.info), scopeRaw: observed.raw}
	body, info, e := readSupervisorWitnessReceipt(root, SupervisorLaunchWitnessFileV1, supervisorLaunchWitnessMax)
	if e != nil {
		return supervisorWitnessSample{}, e
	}
	if info == nil {
		return x, nil
	}
	var w SupervisorLaunchWitnessV1
	if json.Unmarshal(body, &w) != nil {
		return supervisorWitnessSample{}, errSupervisorWitness
	}
	canonical, e := supervisorWitnessBytes(w)
	anchors, ae := supervisorWitnessAnchors(w.Slots)
	if e != nil || ae != nil || !bytes.Equal(canonical, body) || w.HostID != id || w.ScopeSHA256 != supervisorWitnessDigest(observed.raw) ||
		w.ScopeDigest != supervisorWitnessScopeDigest(scope) || w.WorkspaceIdentity != supervisorWitnessObjectIdentity(scope.workspaceInfo) ||
		w.StateIdentity != supervisorWitnessObjectIdentity(scope.stateInfo) || w.ControlBaseIdentity != supervisorWitnessObjectIdentity(b) || w.HostIdentity != supervisorWitnessObjectIdentity(r) ||
		w.ScopeIdentity != x.scopeIdentity || w.WitnessIdentity != supervisorWitnessObjectIdentity(info) || !reflect.DeepEqual(anchors, observed.anchors) {
		return supervisorWitnessSample{}, errSupervisorWitness
	}
	x.witness, x.body = &w, body
	return x, nil
}

// ReadSupervisorLaunchWitnessV1 reports original facts only. Missing older
// metadata cannot be interpreted as a wait mode, deadline, permission or liveness.
func ReadSupervisorLaunchWitnessV1(ctx context.Context, workspace, state, id string) (SupervisorLaunchWitnessViewV1, error) {
	unknown := SupervisorLaunchWitnessViewV1{HostID: id, Status: "unconfirmed"}
	if ctx == nil || ctx.Err() != nil || !ValidRuntimeHostControlID(id) || !filepath.IsAbs(workspace) || !filepath.IsAbs(state) {
		return SupervisorLaunchWitnessViewV1{}, errSupervisorWitness
	}
	scope, e := ResolveRuntimeHostControlScope(workspace, state)
	if e != nil || scope.Workspace != workspace || scope.StateDir != state {
		return SupervisorLaunchWitnessViewV1{}, errSupervisorWitness
	}
	base, e := scope.OpenRuntimeHostControlBase(false)
	if e != nil {
		// Only a genuinely absent path is not_found.
		if errors.Is(e, os.ErrNotExist) && supervisorWitnessSamePath(scope.StateDir, scope.stateInfo) && supervisorWitnessSamePath(scope.Workspace, scope.workspaceInfo) {
			if _, currentErr := os.Lstat(filepath.Join(scope.StateDir, scope.dir)); errors.Is(currentErr, os.ErrNotExist) && ctx.Err() == nil {
				return SupervisorLaunchWitnessViewV1{HostID: id, Status: "not_found"}, nil
			}
		}
		return unknown, nil
	}
	defer base.Close()
	root, info, e := OpenRuntimeHostPrivateDirectory(base, id)
	if e != nil {
		if errors.Is(e, os.ErrNotExist) {
			b, be := base.Stat(".")
			_, ce := base.Lstat(id)
			if be == nil && errors.Is(ce, os.ErrNotExist) && supervisorWitnessSamePath(filepath.Join(scope.StateDir, scope.dir), b) &&
				supervisorWitnessSamePath(scope.StateDir, scope.stateInfo) && supervisorWitnessSamePath(scope.Workspace, scope.workspaceInfo) && ctx.Err() == nil {
				return SupervisorLaunchWitnessViewV1{HostID: id, Status: "not_found"}, nil
			}
		}
		return unknown, nil
	}
	defer root.Close()
	first, e := readSupervisorWitnessSample(scope, base, root, id)
	if e != nil {
		return unknown, nil
	}
	second, e := readSupervisorWitnessSample(scope, base, root, id)
	if e != nil || !reflect.DeepEqual(first, second) || ctx.Err() != nil {
		return unknown, ctx.Err()
	}
	b, r, e := supervisorWitnessScopeCurrent(scope, base, root, id)
	if e != nil || !os.SameFile(info, r) || b == nil {
		return unknown, nil
	}
	if second.witness == nil {
		return SupervisorLaunchWitnessViewV1{HostID: id, Status: "not_recorded"}, nil
	}
	w := second.witness
	now := time.Now().UTC()
	observation := "deadline_not_reached"
	if now.Before(w.StartedAt) {
		observation = "clock_unconfirmed"
	} else if !now.Before(w.Deadline) {
		observation = "deadline_reached"
	}
	return SupervisorLaunchWitnessViewV1{HostID: id, Status: "recorded", LaunchDigest: supervisorWitnessLaunchDigest(second.body), DeadlineObservation: observation, Witness: w}, nil
}
