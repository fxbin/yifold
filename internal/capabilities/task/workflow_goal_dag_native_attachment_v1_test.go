package task

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/domain"
)

func b245PreparedSelected(t *testing.T) Task {
	t.Helper()
	c, b := b229SelectedBinding(t, true, false)
	if e := c.PrepareGoalDAGNativeClaimV1(b); e != nil {
		t.Fatal(e)
	}
	c.Revision++
	if e := c.ValidateSchema(); e != nil {
		t.Fatal(e)
	}
	return c
}

func b245Attachment(t *testing.T, c Task) GoalDAGClaimAttachmentV1 {
	t.Helper()
	a := c.WorkflowBinding.GoalDAGClaim.NativeParent
	td, e := GoalDAGPreparedTaskDigestV1(c)
	bd, be := GoalDAGPreparedBindingDigestV1(*c.WorkflowBinding)
	if e != nil || be != nil {
		t.Fatal(e, be)
	}
	return GoalDAGClaimAttachmentV1{Version: 1, PreparedRevision: c.Revision, PreparedUpdatedAt: c.UpdatedAt, PreparedTaskDigest: td, BindingDigest: bd, CreatedSequence: 1, CreatedEventID: domain.NewID("wfe"), CreatedAt: c.UpdatedAt.Add(time.Second), CreatedEventHash: strings.TrimPrefix(b190Digest(1001), "sha256:"), CreatedMarkerDigest: b190Digest(1002), SessionID: a.Worker.SessionID, WorkerRunID: a.Worker.RunID, WorkerCreationEventID: a.Worker.CreationEventID, WorkerConfigFingerprint: a.Worker.ConfigFingerprint, NativeSelectedMode: a.SelectedMode, NativeSelectionDigest: a.SelectionDigest, NativeWorkerCoordinateDigest: a.NativeCoordinateDigest, NativeScopedPermissionPinDigest: b190Digest(1003), NativeWorkerRole: "worker"}
}

func TestGoalDAGNativeSelectedAttachmentB245ExactPreparedToAttached(t *testing.T) {
	c := b245PreparedSelected(t)
	a := b245Attachment(t, c)
	if e := c.AttachGoalDAGNativeSelectedClaimV1(a); e != nil {
		t.Fatal(e)
	}
	c.Revision++
	if e := c.ValidateSchema(); e != nil {
		t.Fatal(e)
	}
}

func TestGoalDAGNativeSelectedAttachmentB245ExactActionAndDigest(t *testing.T) {
	prior := b245PreparedSelected(t)
	a := b245Attachment(t, prior)
	old := prior
	if e := old.AttachGoalDAGClaimV1(a); e == nil {
		t.Fatal("legacy attachment accepted selected native")
	}
	if !reflect.DeepEqual(old, prior) {
		t.Fatal("legacy deny mutated selected prior")
	}
	c := prior
	if e := c.AttachGoalDAGNativeSelectedClaimV1(a); e != nil {
		t.Fatal(e)
	}
	if c.Revision != prior.Revision || !c.UpdatedAt.Equal(a.CreatedAt) || !c.WorkflowBinding.Attached || !reflect.DeepEqual(*c.WorkflowBinding.GoalDAGClaim.Attachment, a) {
		t.Fatal("wrong actual attach candidate")
	}
	c.Revision++
	if e := ValidateGoalParallelBatchTransitionForV1(prior, c, false, GoalDAGNativeSelectedClaimCASAttachV1); e != nil {
		t.Fatal(e)
	}
	for _, action := range []GoalParallelBatchCASActionV1{GoalDAGClaimCASAttachV1, GoalDAGClaimCASPrepareV1, GoalParallelBatchCASOrdinaryV1} {
		if e := ValidateGoalParallelBatchTransitionForV1(prior, c, false, action); e == nil {
			t.Fatal("selected attachment through old action", action)
		}
	}
	if e := ValidateGoalParallelBatchTransitionForV1(prior, c, true, GoalDAGNativeSelectedClaimCASAttachV1); e == nil {
		t.Fatal("selected attach with assignment")
	}
	exact, e := GoalDAGNativeSelectedAttachedTaskDigestV1(c)
	want, we := canonicaljson.Fingerprint("yifold.goal-dag.attached-task.v1", c)
	if e != nil || we != nil || exact != want {
		t.Fatal("attached factual digest", e, we)
	}
	if _, e = GoalDAGNativeSelectedAttachedTaskDigestV1(prior); e == nil {
		t.Fatal("prepared row promoted to attached proof")
	}
	if _, e = GoalDAGPreparedTaskDigestV1(c); e == nil {
		t.Fatal("attached row reused as prepared")
	}
	if e = c.AttachGoalDAGNativeSelectedClaimV1(a); e == nil {
		t.Fatal("selected attachment replay")
	}
}

func TestGoalDAGNativeSelectedAttachmentB245RejectDrift(t *testing.T) {
	for _, kind := range []string{"mode", "selection", "coordinate", "scope pin", "role", "prepared task digest", "prepared binding digest", "prepared at", "prepared rev", "created marker digest", "created hash", "created id", "created seq", "session", "run", "creation", "config", "expiry"} {
		t.Run(kind, func(t *testing.T) {
			prior := b245PreparedSelected(t)
			a := b245Attachment(t, prior)
			switch kind {
			case "mode":
				a.NativeSelectedMode = GoalDAGNativeCombinedV1
			case "selection":
				a.NativeSelectionDigest = b190Digest(9999)
			case "coordinate":
				a.NativeWorkerCoordinateDigest = b190Digest(9999)
			case "scope pin":
				a.NativeScopedPermissionPinDigest = ""
			case "role":
				a.NativeWorkerRole = "reviewer"
			case "prepared task digest":
				a.PreparedTaskDigest = b190Digest(9999)
			case "prepared binding digest":
				a.BindingDigest = b190Digest(9999)
			case "prepared at":
				a.PreparedUpdatedAt = a.PreparedUpdatedAt.Add(-time.Second)
			case "prepared rev":
				a.PreparedRevision++
			case "created marker digest":
				a.CreatedMarkerDigest = "bad"
			case "created hash":
				a.CreatedEventHash = "bad"
			case "created id":
				a.CreatedEventID = "wfe_bad"
			case "created seq":
				a.CreatedSequence++
			case "session":
				a.SessionID = domain.NewID("session")
			case "run":
				a.WorkerRunID = string(domain.NewRunID())
			case "creation":
				a.WorkerCreationEventID = domain.NewID("evt")
			case "config":
				a.WorkerConfigFingerprint = b190Digest(9999)
			case "expiry":
				a.CreatedAt = prior.WorkflowBinding.GoalDAGClaim.NativeParent.ExpiresAt
			}
			c := prior
			if e := c.AttachGoalDAGNativeSelectedClaimV1(a); e == nil || !reflect.DeepEqual(c, prior) {
				t.Fatal("wrong native receipt changed prior")
			}
		})
	}
}

func TestGoalDAGNativeSelectedAttachmentB245StaticAndLegacyOmissions(t *testing.T) {
	p, c, coords := b215Claimed(t)
	b := b215Binding(t, p, c, coords, nil, 23)
	if e := c.PrepareGoalDAGNativeClaimV1(b); e != nil {
		t.Fatal(e)
	}
	c.Revision++
	a := b245Attachment(t, c)
	if e := c.AttachGoalDAGNativeSelectedClaimV1(a); e == nil {
		t.Fatal("static native attach admitted without selected mode")
	}
	a.NativeSelectedMode = ""
	a.NativeSelectionDigest = ""
	a.NativeWorkerCoordinateDigest = ""
	a.NativeScopedPermissionPinDigest = ""
	a.NativeWorkerRole = ""
	old := struct {
		Version                 int       `json:"version"`
		PreparedRevision        uint64    `json:"prepared_revision"`
		PreparedUpdatedAt       time.Time `json:"prepared_updated_at"`
		PreparedTaskDigest      string    `json:"prepared_task_digest"`
		BindingDigest           string    `json:"binding_digest"`
		CreatedSequence         uint64    `json:"created_sequence"`
		CreatedEventID          string    `json:"created_event_id"`
		CreatedAt               time.Time `json:"created_at"`
		CreatedEventHash        string    `json:"created_event_hash"`
		CreatedMarkerDigest     string    `json:"created_marker_digest"`
		SessionID               string    `json:"session_id"`
		WorkerRunID             string    `json:"worker_run_id"`
		WorkerCreationEventID   string    `json:"worker_creation_event_id"`
		WorkerConfigFingerprint string    `json:"worker_config_fingerprint"`
	}{a.Version, a.PreparedRevision, a.PreparedUpdatedAt, a.PreparedTaskDigest, a.BindingDigest, a.CreatedSequence, a.CreatedEventID, a.CreatedAt, a.CreatedEventHash, a.CreatedMarkerDigest, a.SessionID, a.WorkerRunID, a.WorkerCreationEventID, a.WorkerConfigFingerprint}
	before, be := json.Marshal(old)
	after, ae := json.Marshal(a)
	if be != nil || ae != nil || !bytes.Equal(before, after) {
		t.Fatal("legacy attachment wire changed", be, ae)
	}
}

func TestGoalDAGNativeSelectedAttachmentB245SharedPinDigest(t *testing.T) {
	p, m, _, g := b213bDeclared(t, true, false)
	p = b213bBindScope(t, p, m, g)
	v := b213bView(t, p)
	if v.Pin == nil {
		t.Fatal("fixture pin missing")
	}
	exact, e := GoalDAGNativeScopedPermissionPinDigestV1(*v.Pin, g)
	want, we := canonicaljson.Fingerprint("yifold.goal-dag.native-scoped-permission-pin.v1", *v.Pin)
	if e != nil || we != nil || exact != want {
		t.Fatal("native scoped pin factual framing", e, we)
	}
	for _, kind := range []string{"scope key", "grant digest", "zero inode"} {
		pin := *v.Pin
		switch kind {
		case "scope key":
			pin.ScopeKey = b190Digest(9000)
		case "grant digest":
			pin.GrantDigest = b190Digest(9000)
		case "zero inode":
			pin.Inode = 0
		}
		if _, e = GoalDAGNativeScopedPermissionPinDigestV1(pin, g); e == nil {
			t.Fatal("bad scoped pin digest", kind)
		}
	}
}
