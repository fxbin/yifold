package sqlite

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/domain"
)

func b245StoredPrepared(t *testing.T) (string, os.FileInfo, task.Task) {
	t.Helper()
	path, pin, prior, _, _ := b215StoredChild(t)
	draft := b229ScopedDraft(t, prior)
	res, e := CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft)
	if e != nil || !res.Confirmed {
		t.Fatal("original selected preparation", e)
	}
	pin, e = os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	return path, pin, res.Current
}

func b245StorageReceipt(t *testing.T, c task.Task) task.GoalDAGClaimAttachmentV1 {
	t.Helper()
	n := c.WorkflowBinding.GoalDAGClaim.NativeParent
	td, e := task.GoalDAGPreparedTaskDigestV1(c)
	bd, be := task.GoalDAGPreparedBindingDigestV1(*c.WorkflowBinding)
	if e != nil || be != nil {
		t.Fatal(e, be)
	}
	return task.GoalDAGClaimAttachmentV1{Version: 1, PreparedRevision: c.Revision, PreparedUpdatedAt: c.UpdatedAt, PreparedTaskDigest: td, BindingDigest: bd, CreatedSequence: 1, CreatedEventID: domain.NewID("wfe"), CreatedAt: time.Now().UTC(), CreatedEventHash: strings.TrimPrefix(b193Digest(1001), "sha256:"), CreatedMarkerDigest: b193Digest(1002), SessionID: n.Worker.SessionID, WorkerRunID: n.Worker.RunID, WorkerCreationEventID: n.Worker.CreationEventID, WorkerConfigFingerprint: n.Worker.ConfigFingerprint, NativeSelectedMode: n.SelectedMode, NativeSelectionDigest: n.SelectionDigest, NativeWorkerCoordinateDigest: n.NativeCoordinateDigest, NativeScopedPermissionPinDigest: b193Digest(1003), NativeWorkerRole: "worker"}
}

func TestGoalDAGNativeSelectedAttachmentB245OldActionCannotAttach(t *testing.T) {
	path, pin, prior := b245StoredPrepared(t)
	draft := prior
	if e := draft.AttachGoalDAGNativeSelectedClaimV1(b245StorageReceipt(t, prior)); e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	store, e := OpenExistingPinned(t.Context(), path, pin)
	if e != nil {
		t.Fatal(e)
	}
	e = store.commit(t.Context(), draft, nil, task.GoalDAGClaimCASAttachV1)
	if ce := store.Close(); ce != nil {
		t.Fatal(ce)
	}
	if e == nil {
		t.Error("old internal CAS action actually attached selected native child")
	}
	after, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(before, after) {
		t.Error("old action changed original child DB", e)
	}
	row, assign, e := ReadColdTask(t.Context(), path, prior.ID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(row, prior) {
		t.Fatal("old action altered original child", e)
	}
}

func b245Draft(t *testing.T, prior task.Task) task.Task {
	t.Helper()
	draft := prior
	if e := draft.AttachGoalDAGNativeSelectedClaimV1(b245StorageReceipt(t, prior)); e != nil {
		t.Fatal(e)
	}
	return draft
}

func TestGoalDAGNativeSelectedAttachmentB245ExactStorage(t *testing.T) {
	path, pin, prior := b245StoredPrepared(t)
	draft := b245Draft(t, prior)
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	store, e := OpenExistingPinned(t.Context(), path, pin)
	if e != nil {
		t.Fatal(e)
	}
	if e = store.CommitGoalDAGClaimAttachmentV1(t.Context(), draft); e == nil {
		store.Close()
		t.Fatal("old public selected attach")
	}
	if e = store.Commit(t.Context(), draft, nil); e == nil {
		store.Close()
		t.Fatal("generic attached selected")
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	unchanged, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(before, unchanged) {
		t.Fatal("old/generic denied attach wrote original", e)
	}
	res, e := CommitGoalDAGNativeSelectedClaimAttachmentV1(t.Context(), path, pin, prior, draft)
	if e != nil || !res.Confirmed || res.AttemptedRevision != prior.Revision+1 || res.Current.Revision != prior.Revision+1 || res.Current.ID != prior.ID || res.Current.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || !res.Current.WorkflowBinding.Attached {
		t.Fatal("actual native selected attach", e)
	}
	a := res.Current.WorkflowBinding.GoalDAGClaim.Attachment
	if a == nil || a.NativeSelectedMode != task.GoalDAGNativeScopedOnlyV1 || !res.Current.UpdatedAt.Equal(a.CreatedAt) || res.AttemptedMarkerDigest != a.CreatedMarkerDigest || res.AttemptedCreatedEventHash != a.CreatedEventHash {
		t.Fatal("wrong factual selected attach receipt")
	}
	digest, de := task.GoalDAGNativeSelectedAttachedTaskDigestV1(res.Current)
	if de != nil || digest != res.AttemptedTaskDigest {
		t.Fatal("exact attached digest", de)
	}
	after, e := os.ReadFile(path)
	if e != nil || bytes.Equal(before, after) {
		t.Fatal("actual commit unchanged", e)
	}
	fresh, e := os.Lstat(path)
	if e != nil || !os.SameFile(fresh, pin) {
		t.Fatal("original DB replaced", e)
	}
	row, assign, e := ReadColdTask(t.Context(), path, prior.ID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(row, res.Current) {
		t.Fatal("exact attached row readback", e)
	}
	if _, e = CommitGoalDAGNativeSelectedClaimAttachmentV1(t.Context(), path, fresh, prior, draft); e == nil {
		t.Fatal("selected attach replay")
	}
	unchanged, e = os.ReadFile(path)
	if e != nil || !bytes.Equal(after, unchanged) {
		t.Fatal("replay changed original", e)
	}
	entries, e := os.ReadDir(filepath.Dir(path))
	if e != nil || len(entries) != 1 || entries[0].Name() != "tasks.db" {
		t.Fatal("unexpected sidecar", e)
	}
}

func TestGoalDAGNativeSelectedAttachmentB245NoWriteOnDrift(t *testing.T) {
	for _, kind := range []string{"mode", "selection", "coordinate", "pin", "role", "run", "marker digest", "expiry", "future creation", "foreign physical pin"} {
		t.Run(kind, func(t *testing.T) {
			path, pin, prior := b245StoredPrepared(t)
			draft := b245Draft(t, prior)
			a := draft.WorkflowBinding.GoalDAGClaim.Attachment
			switch kind {
			case "mode":
				a.NativeSelectedMode = task.GoalDAGNativeSharedOutputOnlyV1
			case "selection":
				a.NativeSelectionDigest = b193Digest(9000)
			case "coordinate":
				a.NativeWorkerCoordinateDigest = b193Digest(9000)
			case "pin":
				a.NativeScopedPermissionPinDigest = ""
			case "role":
				a.NativeWorkerRole = "reviewer"
			case "run":
				a.WorkerRunID = string(domain.NewRunID())
			case "marker digest":
				a.CreatedMarkerDigest = "bad"
			case "expiry":
				a.CreatedAt = prior.WorkflowBinding.GoalDAGClaim.NativeParent.ExpiresAt
				draft.UpdatedAt = a.CreatedAt
			case "future creation":
				a.CreatedAt = time.Now().UTC().Add(30 * time.Second)
				draft.UpdatedAt = a.CreatedAt
			case "foreign physical pin":
				_, pin, _ = b245StoredPrepared(t)
			}
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			res, e := CommitGoalDAGNativeSelectedClaimAttachmentV1(t.Context(), path, pin, prior, draft)
			if e == nil || res.Confirmed || res.AttemptedRevision != 0 {
				t.Fatal("invalid selected attach attempted original write", e, res)
			}
			after, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("invalid selected attach wrote DB", e)
			}
		})
	}
}

func TestGoalDAGNativeSelectedAttachmentB245UnknownAndConcurrency(t *testing.T) {
	t.Run("postcommit acknowledgement lost", func(t *testing.T) {
		path, pin, prior := b245StoredPrepared(t)
		draft := b245Draft(t, prior)
		res, e := commitGoalDAGNativeSelectedClaimAttachmentObservedV1(t.Context(), path, pin, prior, draft, func() error { return errors.New("synthetic lost attached acknowledgement") })
		if !errors.Is(e, ErrGoalDAGNativeSelectedChildAttachUnconfirmedV1) || res.Confirmed || res.Current.ID != "" || res.AttemptedRevision != prior.Revision+1 || res.AttemptedTaskDigest == "" || res.AttemptedMarkerDigest == "" {
			t.Fatal("unknown not held", e, res)
		}
		row, assign, e := ReadColdTask(t.Context(), path, prior.ID)
		if e != nil || len(assign) != 0 || !row.WorkflowBinding.Attached || row.Revision != res.AttemptedRevision {
			t.Fatal("actual attached row missing", e)
		}
		td, de := task.GoalDAGNativeSelectedAttachedTaskDigestV1(row)
		if de != nil || td != res.AttemptedTaskDigest {
			t.Fatal("unknown digest mismatch", de)
		}
		if _, e = CommitGoalDAGNativeSelectedClaimAttachmentV1(t.Context(), path, pin, prior, draft); e == nil {
			t.Fatal("unknown attach retried")
		}
	})
	t.Run("one original CAS winner", func(t *testing.T) {
		path, pin, prior := b245StoredPrepared(t)
		draft := b245Draft(t, prior)
		var wins atomic.Int32
		var wg sync.WaitGroup
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r, e := CommitGoalDAGNativeSelectedClaimAttachmentV1(t.Context(), path, pin, prior, draft)
				if e == nil && r.Confirmed {
					wins.Add(1)
				}
			}()
		}
		wg.Wait()
		row, assign, e := ReadColdTask(t.Context(), path, prior.ID)
		if e != nil || len(assign) != 0 || wins.Load() != 1 || row.Revision != prior.Revision+1 || !row.WorkflowBinding.Attached {
			t.Fatal("selected attach CAS not singular", wins.Load(), e)
		}
	})
}

func TestGoalDAGNativeSelectedAttachmentB245RawDowngrade(t *testing.T) {
	for _, kind := range []string{"strip scope marker", "old mode", "role alias"} {
		t.Run(kind, func(t *testing.T) {
			path, pin, prior := b245StoredPrepared(t)
			draft := b245Draft(t, prior)
			res, e := CommitGoalDAGNativeSelectedClaimAttachmentV1(t.Context(), path, pin, prior, draft)
			if e != nil || !res.Confirmed {
				t.Fatal(e)
			}
			row := res.Current
			switch kind {
			case "strip scope marker":
				row.WorkflowBinding.GoalDAGClaim.Attachment.NativeScopedPermissionPinDigest = ""
			case "old mode":
				row.WorkflowBinding.PlanMode = task.GoalDAGNativeClaimBindingModeV1
			case "role alias":
				row.WorkflowBinding.GoalDAGClaim.Attachment.NativeWorkerRole = "reviewer"
			}
			raw, e := json.Marshal(row)
			if e != nil {
				t.Fatal(e)
			}
			pin, e = os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			store, e := OpenExistingPinned(t.Context(), path, pin)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = store.db.ExecContext(t.Context(), "UPDATE tasks SET body=? WHERE id=?", raw, prior.ID); e != nil {
				store.Close()
				t.Fatal(e)
			}
			if e = store.Close(); e != nil {
				t.Fatal(e)
			}
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if _, _, e = ReadColdTask(t.Context(), path, prior.ID); e == nil {
				t.Fatal("raw selected attach downgrade loaded")
			}
			after, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("cold invalid read mutated DB", e)
			}
		})
	}
}
