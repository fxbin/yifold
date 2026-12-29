//go:build darwin || linux

package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func TestGoalDAGNativeSelectedWorkflowMatchB251ActualPreparedPayload(t *testing.T) {
	b := b219New(t)
	o, _ := b224Issue(t, b)
	out, e := b.f.svc.claimAndPrepareGoalDAGParentScopedCohortV1(t.Context(), o)
	if e != nil || !out.Prepared {
		t.Fatal("actual prepared cohort", e)
	}
	current, child := b232Child(t, b, task.ID(b.roster.Members[0].Subject.TaskID))
	raw, e := goalDAGAttachmentDefinitionBytesV1(child, current)
	if e != nil {
		t.Fatal(e)
	}
	payload, e := b.f.svc.goalDAGNativeSelectedPreparedWorkflowPayloadV1(t.Context(), o, b.current(t), current, raw)
	if e != nil || payload.GoalDAGClaimIntent == nil || !payload.GoalDAGClaimIntent.HasNativeSelectedClaimV1() {
		t.Fatal("selected native creator payload unavailable without legacy witness", e)
	}
}

func b251ActualPrepared(t *testing.T) (b219Fixture, *goalDAGParentScopedOwnerV1, task.Task) {
	t.Helper()
	b := b219New(t)
	o, _ := b224Issue(t, b)
	out, e := b.f.svc.claimAndPrepareGoalDAGParentScopedCohortV1(t.Context(), o)
	if e != nil || !out.Prepared {
		t.Fatal("actual two original prepared rows", e)
	}
	return b, o, b.current(t)
}
func b251Event(t *testing.T, row task.Task, p workflow.RunCreatedPayload) workflow.Event {
	t.Helper()
	body, e := canonicaljson.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	ev, e := workflow.NewEvent(workflow.EventDraft{WorkflowID: workflow.ID(row.WorkflowBinding.WorkflowID), WorkspaceHash: row.WorkspaceHash, Type: workflow.EventRunCreated, OccurredAt: time.Now().UTC(), Payload: body}, 1, workflow.GenesisHash)
	if e != nil {
		t.Fatal("exact in-memory native event", e)
	}
	return ev
}
func TestGoalDAGNativeSelectedWorkflowMatchB251ActualTwoInMemoryCandidates(t *testing.T) {
	b, o, parent := b251ActualPrepared(t)
	before := b198SnapshotV1(t, b.f.scopes()...)
	v, e := task.ReadGoalDAGParentCapacityV1(parent)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := task.GoalDAGNativeScopedPermissionPinDigestV1(*v.NativeScope.Pin, *v.NativeScope.Grant)
	if e != nil {
		t.Fatal(e)
	}
	events := map[workflow.ID]bool{}
	for _, member := range b.roster.Members {
		current, child := b232Child(t, b, task.ID(member.Subject.TaskID))
		raw, e := goalDAGAttachmentDefinitionBytesV1(child, current)
		if e != nil {
			t.Fatal(e)
		}
		p, e := b.f.svc.goalDAGNativeSelectedPreparedWorkflowPayloadV1(t.Context(), o, parent, current, raw)
		if e != nil || p.GoalDAGClaimIntent == nil || !p.GoalDAGClaimIntent.HasNativeSelectedClaimV1() {
			t.Fatal("actual original prepared marker matcher", e)
		}
		m, n := p.GoalDAGClaimIntent, current.WorkflowBinding.GoalDAGClaim.NativeParent
		if m.SelectedMode != workflow.GoalDAGNativeScopedOnlyModeV1 || m.SelectionDigest != n.SelectionDigest || m.NativeCoordinateDigest != n.NativeCoordinateDigest || m.ScopedGrantDigest != n.ScopedGrantDigest || m.ScopedPermissionPinDigest != pin || m.ObservedParentHead != v.HeadDigest || m.ObservedParentRevision != parent.Revision || m.ClaimEventHash != n.ClaimEventHash || m.WorkerRunID != member.Subject.RunID || m.WorkerCreationEventID != member.CreationEventID || m.WorkerConfigFingerprint != member.Subject.ConfigFingerprint || m.WorkerToolManifestDigest != member.Subject.ToolManifestDigest || m.WorkerMaxModelRequests != member.MaxModelRequests || p.SessionID != member.Subject.SessionID {
			t.Fatal("original selected marker tuple differs")
		}
		ev := b251Event(t, current, p)
		if events[ev.WorkflowID] {
			t.Fatal("duplicate original Workflow")
		}
		events[ev.WorkflowID] = true
		a, e := b.f.svc.goalDAGNativeSelectedAttachmentCandidateV1(t.Context(), o, parent, current, ev, raw)
		markerDigest, me := canonicaljson.Fingerprint("yifold.goal-dag.workflow-created-marker.v1", *m)
		if e != nil || me != nil || a.CreatedMarkerDigest != markerDigest || a.CreatedEventHash != ev.EventHash || a.NativeSelectedMode != task.GoalDAGNativeScopedOnlyV1 || a.NativeSelectionDigest != n.SelectionDigest || a.NativeWorkerCoordinateDigest != n.NativeCoordinateDigest || a.NativeScopedPermissionPinDigest != pin || a.NativeWorkerRole != "worker" {
			t.Fatal("actual selected in-memory candidate", e, me)
		}
		draft := current
		if e = draft.AttachGoalDAGNativeSelectedClaimV1(a); e != nil {
			t.Fatal(e)
		}
		draft.Revision++
		if e = draft.ValidateSchema(); e != nil || draft.Revision != member.Subject.TaskRevision || !draft.WorkflowBinding.Attached {
			t.Fatal("pure selected next row", e)
		}
		if _, e = task.GoalDAGNativeSelectedAttachedTaskDigestV1(draft); e != nil {
			t.Fatal(e)
		}
		if goalDAGAttachmentChildHistoryClearV1(t.Context(), child) != nil || goalDAGAttachmentNoJournalV1(child) != nil {
			t.Fatal("matcher created actual Workflow/Run")
		}
	}
	if !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) || o.held.Load() {
		t.Fatal("read-only matcher changed original sources")
	}
}

func TestGoalDAGNativeSelectedWorkflowMatchB251ValidAlternateMarkerDenied(t *testing.T) {
	b, o, parent := b251ActualPrepared(t)
	row, child := b232Child(t, b, task.ID(b.roster.Members[0].Subject.TaskID))
	raw, e := goalDAGAttachmentDefinitionBytesV1(child, row)
	if e != nil {
		t.Fatal(e)
	}
	p, e := b.f.svc.goalDAGNativeSelectedPreparedWorkflowPayloadV1(t.Context(), o, parent, row, raw)
	if e != nil {
		t.Fatal(e)
	}
	before := b198SnapshotV1(t, b.f.scopes()...)
	for _, kind := range []string{"foreign scope pin", "foreign prepared digest", "foreign binding digest", "strip selected mode", "future event", "other original child"} {
		t.Run(kind, func(t *testing.T) {
			r, payload := row, p
			m := *p.GoalDAGClaimIntent
			payload.GoalDAGClaimIntent = &m
			switch kind {
			case "foreign scope pin":
				m.ScopedPermissionPinDigest = b191Digest("f")
			case "foreign prepared digest":
				m.PreparedTaskDigest = b191Digest("f")
			case "foreign binding digest":
				m.BindingDigest = b191Digest("f")
			case "strip selected mode":
				m.GoalDAGNativeSelectedClaimV1 = workflow.GoalDAGNativeSelectedClaimV1{}
			case "other original child":
				var other goalDAGObservedScopeV1
				r, other = b232Child(t, b, task.ID(b.roster.Members[1].Subject.TaskID))
				rr, e := goalDAGAttachmentDefinitionBytesV1(other, r)
				if e != nil {
					t.Fatal(e)
				}
				payload, e = b.f.svc.goalDAGNativeSelectedPreparedWorkflowPayloadV1(t.Context(), o, parent, r, rr)
				if e != nil {
					t.Fatal(e)
				}
			}
			at := time.Now().UTC()
			if kind == "future event" {
				at = row.WorkflowBinding.GoalDAGClaim.NativeParent.ExpiresAt.Add(-time.Millisecond)
			}
			body, e := canonicaljson.Marshal(payload)
			if e != nil {
				t.Fatal(e)
			}
			ev, e := workflow.NewEvent(workflow.EventDraft{WorkflowID: workflow.ID(r.WorkflowBinding.WorkflowID), WorkspaceHash: r.WorkspaceHash, Type: workflow.EventRunCreated, OccurredAt: at, Payload: body}, 1, workflow.GenesisHash)
			if e != nil {
				t.Fatal("alternate exact shape fixture", e)
			}
			if _, e = b.f.svc.goalDAGNativeSelectedAttachmentCandidateV1(t.Context(), o, parent, row, ev, raw); e == nil {
				t.Fatal("alternate marker accepted exact original row")
			}
		})
	}
	if !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
		t.Fatal("alternate in-memory marker mutated scope")
	}
}

func TestGoalDAGNativeSelectedWorkflowMatchB251OriginalSourceDrift(t *testing.T) {
	for _, kind := range []string{"actual scope ledger replaced", "unselected slot appears", "literal leaf replaced", "copied owner", "altered parent row", "actual parent head advanced", "other original DB replaced", "edited definition bytes", "wrong child revision"} {
		t.Run(kind, func(t *testing.T) {
			b, o, parent := b251ActualPrepared(t)
			row, child := b232Child(t, b, task.ID(b.roster.Members[0].Subject.TaskID))
			raw, e := goalDAGAttachmentDefinitionBytesV1(child, row)
			if e != nil {
				t.Fatal(e)
			}
			switch kind {
			case "actual scope ledger replaced":
				if e = os.Rename(o.intent.path, o.intent.path+".retained"); e != nil {
					t.Fatal(e)
				}
			case "unselected slot appears":
				if e = os.WriteFile(b224Counterpart(t, o)+"-journal", []byte("foreign"), 0600); e != nil {
					t.Fatal(e)
				}
			case "literal leaf replaced":
				leaf := b.roster.Members[0].PatchLeaf
				if e = os.WriteFile(filepath.Join(child.scope.Workspace, leaf.Path), []byte("changed"), 0600); e != nil {
					t.Fatal(e)
				}
			case "copied owner":
				o = &goalDAGParentScopedOwnerV1{self: o, intent: o.intent, current: o.current, grant: o.grant, pin: o.pin, head: o.head}
			case "altered parent row":
				body, _ := json.Marshal(parent)
				var changed task.Task
				if e = json.Unmarshal(body, &changed); e != nil {
					t.Fatal(e)
				}
				changed.GoalDAGParentAuthority.Events[len(changed.GoalDAGParentAuthority.Events)-1].EventHash = b191Digest("f")
				parent = changed
			case "actual parent head advanced":
				v, e := task.ReadGoalDAGParentCapacityV1(parent)
				if e != nil {
					t.Fatal(e)
				}
				revoke := contract.ScopedPermissionRevocationV1{PrincipalDigest: o.grant.PrincipalDigest, ConsentID: domain.NewID("consent"), ConsentProofDigest: b191Digest("f")}
				at := time.Now().UTC()
				ev, e := contract.NewScopedPermissionLedgerEventV1(o.grant, o.head, at, nil, &revoke)
				if e != nil {
					t.Fatal(e)
				}
				h := contract.ScopedPermissionHeadV1{Sequence: ev.Sequence, Hash: ev.EventHash}
				next, e := task.AdvanceGoalDAGParentScopedPermissionV1(parent, v.HeadDigest, task.GoalDAGParentScopedPermissionIntentV1, task.GoalDAGParentScopedPermissionEvidenceV1{Head: &h, LedgerEvent: &ev}, at)
				if e != nil {
					t.Fatal(e)
				}
				res, e := tasksqlite.CommitGoalDAGParentCapacityV1(t.Context(), o.intent.parentPin, parent, next)
				if e != nil || !res.Confirmed {
					t.Fatal("actual native parent drift fixture", e)
				}
			case "other original DB replaced":
				_, other := b232Child(t, b, task.ID(b.roster.Members[1].Subject.TaskID))
				path := other.scope.databasePath(other.hash)
				body, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				mode, e := os.Stat(path)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(path, path+".retained"); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, body, mode.Mode().Perm()); e != nil {
					t.Fatal(e)
				}
			case "edited definition bytes":
				raw = append(raw, ' ')
			case "wrong child revision":
				row.Revision--
			}
			before := b198SnapshotV1(t, b.f.scopes()...)
			if _, e = b.f.svc.goalDAGNativeSelectedPreparedWorkflowPayloadV1(t.Context(), o, parent, row, raw); e == nil {
				t.Fatal("drifted original accepted")
			}
			if !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("drifted matcher wrote source")
			}
		})
	}
}

func TestGoalDAGNativeSelectedWorkflowMatchB251NoNewLegacyCoordinates(t *testing.T) {
	b, o, parent := b251ActualPrepared(t)
	row, child := b232Child(t, b, task.ID(b.roster.Members[0].Subject.TaskID))
	raw, e := goalDAGAttachmentDefinitionBytesV1(child, row)
	if e != nil {
		t.Fatal(e)
	}
	p, e := b.f.svc.goalDAGNativeSelectedPreparedWorkflowPayloadV1(t.Context(), o, parent, row, raw)
	if e != nil {
		t.Fatal(e)
	}
	fake := goalDAGFirstWorkerCoordinatesV1{RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session")}
	if _, e = goalDAGPreparedWorkflowPayloadV1(row, raw, child.scope.Config, nil, fake); e == nil {
		t.Fatal("legacy matcher accepted fake native coordinates")
	}
	if p.GoalDAGClaimIntent.WorkerRunID == string(fake.RunID) || p.GoalDAGClaimIntent.WorkerCreationEventID == fake.CreationEventID || p.SessionID == fake.SessionID {
		t.Fatal("native matcher used replacement IDs")
	}
}
