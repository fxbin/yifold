//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func b225CreateOppositeBudget(t *testing.T, a *goalDAGParentActivationV1, g goalDAGParentActivationResultV1) string {
	t.Helper()
	m := g.Current.GoalDAGParentAuthority.Mandate
	r := contract.SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: m.Graph.ParentScopeDigest, ReviewedPlanDigest: m.GraphDigest, GrantDigest: m.MandateDigest, TotalOutput: 262144, ReviewerReserve: 65536, AllowDownsize: true}
	for k, n := range m.Graph.Nodes {
		for j, role := range []string{contract.SharedModelOutputWorkerV1, contract.SharedModelOutputReviewerV1} {
			r.Participants = append(r.Participants, contract.SharedModelOutputParticipantV1{ID: b211Digest(8000 + k*2 + j), Role: role, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), WorkspaceHash: n.WorkspaceHash, PhysicalScopeDigest: n.PhysicalScopeDigest, ConfigFingerprint: b211Digest(8100 + k*2 + j), MinRequestOutput: 1, MaxRequestOutput: 32768})
		}
	}
	sort.Slice(r.Participants, func(i, j int) bool { return r.Participants[i].ID < r.Participants[j].ID })
	n, e := workflowsqlite.SharedModelOutputLedgerFilenameV1(string(g.Current.ID), a.parent.physical)
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(filepath.Dir(a.parent.scope.databasePath(a.parent.hash)), n)
	pin, head, e := workflowsqlite.CreateSharedModelOutputLedgerV1(t.Context(), p, a.dirs[2], string(g.Current.ID), r, func(c context.Context) ([]workflowsqlite.SharedModelOutputLedgerSourceV1, error) {
		var src []workflowsqlite.SharedModelOutputLedgerSourceV1
		for _, child := range a.children {
			if e := goalDAGAttachmentNoJournalV1(child); e != nil {
				return nil, e
			}
		}
		for _, p := range r.Participants {
			src = append(src, workflowsqlite.SharedModelOutputLedgerSourceV1{ParticipantID: p.ID, PhysicalScopeDigest: p.PhysicalScopeDigest, State: workflowsqlite.SharedModelOutputLedgerSourceNotCreatedV1})
		}
		return src, c.Err()
	})
	if e != nil || pin.Inode == 0 || head.Sequence != 0 {
		t.Fatal("actual counterpart B185", e)
	}
	return p
}
func b225CreateOppositeScope(t *testing.T, b *b217Fixture) string {
	t.Helper()
	m := b.genesis.Current.GoalDAGParentAuthority.Mandate
	owner, e := canonicaljson.Fingerprint("yifold-scoped-permission-local-owner-scope-v1", struct {
		Physical string
		UID      uint64
	}{b.a.parent.physical, uint64(os.Geteuid())})
	if e != nil {
		t.Fatal(e)
	}
	principal, e := canonicaljson.Fingerprint("yifold-scoped-permission-local-principal-v1", uint64(os.Geteuid()))
	if e != nil {
		t.Fatal(e)
	}
	anchor, e := b.roster.ScopeAnchorDigest(m)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	r := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: "goal", ScopeID: string(b.genesis.Current.ID), ScopeRevision: m.Graph.GoalRevision, ScopeAnchorDigest: anchor, IssuedAt: now, ExpiresAt: now.Add(time.Minute), Budget: contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}}
	for _, member := range b.roster.Members {
		if member.PatchLeaf != nil {
			r.Subjects = append(r.Subjects, member.Subject)
			r.PatchRoots = append(r.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: member.Subject.RunID, Path: member.PatchLeaf.Path})
		}
	}
	d, e := r.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	g := contract.ScopedPermissionGrantV1{Version: 1, GrantID: domain.NewID("grant"), OwnerScopeDigest: owner, PrincipalDigest: principal, Review: r, ReviewDigest: d, ConsentID: domain.NewID("consent"), ConsentProofDigest: b211Digest(8112), ApprovedAt: time.Now().UTC()}
	n, e := workflowsqlite.ScopedPermissionLedgerFilenameV1(g)
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(filepath.Dir(b.a.parent.scope.databasePath(b.a.parent.hash)), n)
	pin, head, e := workflowsqlite.CreateScopedPermissionLedgerV1(t.Context(), p, g)
	if e != nil || pin.Inode == 0 || head.Sequence != 0 {
		t.Fatal("actual counterpart B169", e)
	}
	return p
}
func b225Read(t *testing.T, p string) []byte {
	t.Helper()
	d, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func TestGoalDAGParentSelectionSlotsB225RealCounterpart(t *testing.T) {
	t.Run("scope_only_opposite_budget", func(t *testing.T) {
		b := b219New(t)
		calls := 0
		i, r := b.intent(t, func(context.Context, goalDAGParentScopedReviewV1) error { calls++; return nil })
		p := b225CreateOppositeBudget(t, b.a, b.g)
		before := b225Read(t, p)
		got, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, nil)
		if e == nil || got != nil || calls != 0 || !reflect.DeepEqual(b.current(t), b.g.Current) {
			t.Errorf("orphan opposite B185 admitted selected scope: callback=%d err=%v", calls, e)
		}
		if !reflect.DeepEqual(before, b225Read(t, p)) {
			t.Fatal("opposite ledger changed")
		}
		if _, e = os.Lstat(i.path); !errors.Is(e, os.ErrNotExist) {
			t.Error("selected ledger created")
		}
	})
	t.Run("budget_only_opposite_scope", func(t *testing.T) {
		b := b217New(t)
		calls := 0
		i, r, e := b223Intent(t, b, func(context.Context, goalDAGParentNativeBudgetReviewV1) error { calls++; return nil })
		if e != nil {
			t.Fatal(e)
		}
		p := b225CreateOppositeScope(t, b)
		before := b225Read(t, p)
		got, e := b.f.svc.issueGoalDAGParentNativeBudgetV1(t.Context(), i, r.Budget.Challenge, nil)
		row, _ := b223Row(t, b)
		if e == nil || got != nil || calls != 0 || !reflect.DeepEqual(row, b.genesis.Current) {
			t.Errorf("orphan opposite B169 admitted selected budget: callback=%d err=%v", calls, e)
		}
		if !reflect.DeepEqual(before, b225Read(t, p)) {
			t.Fatal("opposite ledger changed")
		}
		if _, e = os.Lstat(b223Path(t, b)); !errors.Is(e, os.ErrNotExist) {
			t.Error("selected ledger created")
		}
	})
}

func TestGoalDAGParentSelectionSlotsB225BeforeIntentAndSidecars(t *testing.T) {
	for _, mode := range []string{"scope", "budget"} {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			t.Run(mode+suffix, func(t *testing.T) {
				if mode == "scope" {
					b := b219New(t)
					name, e := workflowsqlite.SharedModelOutputLedgerFilenameV1(string(b.g.Current.ID), b.a.parent.physical)
					if e != nil {
						t.Fatal(e)
					}
					p := filepath.Join(filepath.Dir(b.a.parent.scope.databasePath(b.a.parent.hash)), name+suffix)
					if e = os.WriteFile(p, []byte{}, 0600); e != nil {
						t.Fatal(e)
					}
					i, e := b.f.svc.newGoalDAGParentScopedIntentV1(t.Context(), b.a, b.g, b.roster, contract.ScopedPermissionSmartV1, contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}, time.Minute, func(context.Context, goalDAGParentScopedReviewV1) error { t.Fatal("callback"); return nil })
					if e == nil || i != nil || !reflect.DeepEqual(b.current(t), b.g.Current) {
						t.Fatal("opposite sidecar admitted scope")
					}
					if len(b225Read(t, p)) != 0 {
						t.Fatal("opposite sidecar changed")
					}
					return
				}
				b := b217New(t)
				name, e := goalDAGParentSelectionSlotV1(b.a, true)
				if e != nil {
					t.Fatal(e)
				}
				p := filepath.Join(filepath.Dir(b.a.parent.scope.databasePath(b.a.parent.hash)), name+suffix)
				if e = os.WriteFile(p, []byte{}, 0600); e != nil {
					t.Fatal(e)
				}
				i, _, e := b223Intent(t, b, func(context.Context, goalDAGParentNativeBudgetReviewV1) error { t.Fatal("callback"); return nil })
				row, _ := b223Row(t, b)
				if e == nil || i != nil || !reflect.DeepEqual(row, b.genesis.Current) {
					t.Fatal("opposite sidecar admitted budget")
				}
				if len(b225Read(t, p)) != 0 {
					t.Fatal("opposite sidecar changed")
				}
			})
		}
	}
}
func TestGoalDAGParentSelectionSlotsB225DriftDuringAuthAndCAS(t *testing.T) {
	for _, when := range []string{"authentication", "declaration"} {
		t.Run("scope_"+when, func(t *testing.T) {
			b := b219New(t)
			var p string
			calls := 0
			i, r := b.intent(t, func(context.Context, goalDAGParentScopedReviewV1) error {
				calls++
				if when == "authentication" {
					p = b225CreateOppositeBudget(t, b.a, b.g)
				}
				return nil
			})
			o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, func(phase string) error {
				if when == "declaration" && phase == goalDAGParentScopedAfterDeclareV1 {
					p = b225CreateOppositeBudget(t, b.a, b.g)
				}
				return nil
			})
			row := b.current(t)
			v, ve := task.ReadGoalDAGParentCapacityV1(row)
			seq := uint64(0)
			if when == "declaration" {
				seq = 1
			}
			if e == nil || o != nil || calls != 1 || ve != nil || v.Sequence != seq || p == "" || len(b225Read(t, p)) == 0 {
				t.Fatal("opposite drift not held", v, e)
			}
			if _, e = os.Lstat(i.path); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("selected ledger created")
			}
		})
		t.Run("budget_"+when, func(t *testing.T) {
			b := b217New(t)
			var p string
			calls := 0
			i, r, e := b223Intent(t, b, func(context.Context, goalDAGParentNativeBudgetReviewV1) error {
				calls++
				if when == "authentication" {
					p = b225CreateOppositeScope(t, b)
				}
				return nil
			})
			if e != nil {
				t.Fatal(e)
			}
			o, e := b.f.svc.issueGoalDAGParentNativeBudgetV1(t.Context(), i, r.Budget.Challenge, func(phase string) error {
				if when == "declaration" && phase == goalDAGBudgetAfterNativeDeclareV1 {
					p = b225CreateOppositeScope(t, b)
				}
				return nil
			})
			_, v := b223Row(t, b)
			seq := uint64(0)
			if when == "declaration" {
				seq = 1
			}
			if e == nil || o != nil || calls != 1 || v.Sequence != seq || p == "" || len(b225Read(t, p)) == 0 {
				t.Fatal("opposite drift not held", v, e)
			}
			if _, e = os.Lstat(b223Path(t, b)); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("selected ledger created")
			}
		})
	}
}
