package task

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

func b229SelectedBinding(t *testing.T, scoped, shared bool) (Task, WorkflowBinding) {
	t.Helper()
	p, m, children := b215NativeFixture(t)
	r, budget := b215Roster(t, m)
	p = b213bAdvance(t, p, GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionEvidenceV1{Selection: &GoalDAGParentNativeSelectionV1{Roster: r, ScopedPermission: scoped, SharedOutput: shared}}, 22)
	if scoped {
		grant := b213bGrant(t, b215ScopeReview(t, m, r))
		p = b213bBindScope(t, p, m, grant)
	}
	if shared {
		p = b207Advance(t, p, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &budget}, 26)
		pin := b207Pin(t, p, budget)
		genesis, _ := contract.SharedModelOutputGenesisHeadV1(budget.Review)
		p = b207Advance(t, p, GoalDAGParentSharedOutputBindV1, GoalDAGParentSharedOutputEvidenceV1{Pin: &pin, Head: &genesis}, 27)
	}
	for _, child := range children {
		p = b213bClaim(t, p, child.ID, 28)
	}
	c := children[0]
	return c, b215Binding(t, p, c, b215RosterCoords(t, r, c.ID), &r, 29)
}

func b229BindingWire(t *testing.T, b WorkflowBinding) map[string]any {
	t.Helper()
	raw, e := json.Marshal(b)
	if e != nil {
		t.Fatal(e)
	}
	var wire map[string]any
	if e = json.Unmarshal(raw, &wire); e != nil {
		t.Fatal(e)
	}
	return wire
}

func b229AnchorWire(wire map[string]any) map[string]any {
	return wire["goal_dag_claim_v1"].(map[string]any)["native_parent_v1"].(map[string]any)
}

func b229Decode(t *testing.T, w map[string]any) WorkflowBinding {
	t.Helper()
	raw, e := json.Marshal(w)
	if e != nil {
		t.Fatal(e)
	}
	var b WorkflowBinding
	if e = json.Unmarshal(raw, &b); e != nil {
		t.Fatal(e)
	}
	return b
}

func TestGoalDAGNativeSelectionB229OldSelectedShapeCannotPrepare(t *testing.T) {
	c, b := b229SelectedBinding(t, true, false)
	w := b229BindingWire(t, b)
	a := b229AnchorWire(w)
	w["plan_mode"] = "goal-dag-native-claim-v1"
	for _, k := range []string{"selected_mode", "scoped_grant_digest", "shared_output_mandate_digest", "selection_digest"} {
		delete(a, k)
	}
	old := b229Decode(t, w)
	if e := c.PrepareGoalDAGNativeClaimV1(old); e == nil {
		t.Fatal("old selected roster binding admitted under static native tag")
	}
}

func TestGoalDAGNativeSelectionB229ExactModes(t *testing.T) {
	for _, x := range []struct {
		mode           GoalDAGNativeSelectedModeV1
		scoped, shared bool
	}{{GoalDAGNativeScopedOnlyV1, true, false}, {GoalDAGNativeSharedOutputOnlyV1, false, true}, {GoalDAGNativeCombinedV1, true, true}} {
		t.Run(string(x.mode), func(t *testing.T) {
			c, b := b229SelectedBinding(t, x.scoped, x.shared)
			a := b.GoalDAGClaim.NativeParent
			if b.PlanMode != GoalDAGNativeSelectedClaimBindingModeV1 || a.SelectedMode != x.mode || x.scoped != (a.ScopedGrantDigest != "") || x.shared != (a.SharedOutputMandateDigest != "") || !contract.ValidEvidenceDigest(a.SelectionDigest) {
				t.Fatal("wrong exact persisted selected mode")
			}
			if e := c.PrepareGoalDAGNativeClaimV1(b); e != nil {
				t.Fatal(e)
			}
			c.Revision++
			if e := c.ValidateSchema(); e != nil {
				t.Fatal(e)
			}
			for _, key := range []string{"selected_mode", "scoped_grant_digest", "shared_output_mandate_digest", "selection_digest", "roster_digest", "native_coordinate_digest", "observed_parent_head"} {
				t.Run(key, func(t *testing.T) {
					w := b229BindingWire(t, b)
					aw := b229AnchorWire(w)
					aw[key] = b190Digest(6099)
					broken := b229Decode(t, w)
					if broken.ValidateGoalDAGClaimV1() == nil {
						t.Fatal("selected anchor substitution accepted")
					}
				})
			}
			for _, mode := range []string{GoalDAGNativeClaimBindingModeV1, GoalDAGClaimBindingModeV1, "ordinary"} {
				w := b229BindingWire(t, b)
				w["plan_mode"] = mode
				bad := b229Decode(t, w)
				if bad.ValidateGoalDAGClaimV1() == nil {
					t.Fatal("selected outer mode substitution accepted")
				}
			}
		})
	}
}

func TestGoalDAGNativeSelectionB229StaticWireUnchanged(t *testing.T) {
	p, c, coords := b215Claimed(t)
	b := b215Binding(t, p, c, coords, nil, 23)
	// Exact previous B215 static field order and the same Go field values.
	// The selected additions must not change the canonical bytes of old static
	// claims, which carry neither roster nor selected scope.
	anchor := b.GoalDAGClaim.NativeParent
	old := struct {
		Version                 int                              `json:"version"`
		MandateDigest           string                           `json:"mandate_digest"`
		ClaimSequence           uint64                           `json:"claim_sequence"`
		ClaimPreviousHash       string                           `json:"claim_previous_hash"`
		ClaimEventHash          string                           `json:"claim_event_hash"`
		ClaimedAt               time.Time                        `json:"claimed_at"`
		ObservedParentSequence  uint64                           `json:"observed_parent_sequence"`
		ObservedParentRevision  uint64                           `json:"observed_parent_revision"`
		ObservedParentHead      string                           `json:"observed_parent_head"`
		ObservedParentUpdatedAt time.Time                        `json:"observed_parent_updated_at"`
		PreparedAt              time.Time                        `json:"prepared_at"`
		ExpiresAt               time.Time                        `json:"expires_at"`
		Worker                  GoalDAGNativeWorkerCoordinatesV1 `json:"worker"`
		RosterDigest            string                           `json:"roster_digest,omitempty"`
		NativeCoordinateDigest  string                           `json:"native_coordinate_digest,omitempty"`
	}{anchor.Version, anchor.MandateDigest, anchor.ClaimSequence, anchor.ClaimPreviousHash, anchor.ClaimEventHash, anchor.ClaimedAt, anchor.ObservedParentSequence, anchor.ObservedParentRevision, anchor.ObservedParentHead, anchor.ObservedParentUpdatedAt, anchor.PreparedAt, anchor.ExpiresAt, anchor.Worker, anchor.RosterDigest, anchor.NativeCoordinateDigest}
	priorBytes, pe := json.Marshal(old)
	currentBytes, ce := json.Marshal(anchor)
	if pe != nil || ce != nil || !bytes.Equal(priorBytes, currentBytes) {
		t.Fatal("static B215 anchor bytes changed", pe, ce)
	}
	w := b229BindingWire(t, b)
	a := b229AnchorWire(w)
	if b.PlanMode != GoalDAGNativeClaimBindingModeV1 || len(a) != 13 {
		t.Fatalf("unexpected static wire %d", len(a))
	}
	for _, k := range []string{"selected_mode", "scoped_grant_digest", "shared_output_mandate_digest", "selection_digest", "native_coordinate_digest", "roster_digest"} {
		if _, ok := a[k]; ok {
			t.Fatal("static added selected field", k)
		}
	}
	if e := b.ValidateGoalDAGClaimV1(); e != nil {
		t.Fatal(e)
	}
	w["plan_mode"] = GoalDAGNativeSelectedClaimBindingModeV1
	bad := b229Decode(t, w)
	if !bad.HasGoalDAGClaimV1() || bad.ValidateGoalDAGClaimV1() == nil {
		t.Fatal("selected tag accepted with static anchor")
	}
	if !(&WorkflowBinding{PlanMode: GoalDAGNativeSelectedClaimBindingModeV1}).HasGoalDAGClaimV1() {
		t.Fatal("naked selected marker not reserved")
	}
}
