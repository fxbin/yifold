package task

import (
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func b373Grant(t *testing.T, p Task, v GoalDAGParentCapacityViewV1, r GoalDAGNativeWindowSelectedRosterV2) contract.ScopedPermissionGrantV1 {
	t.Helper()
	f, e := PreviewGoalDAGNativeWindowScopeFeasibilityV2(p, v.HeadDigest, r, b366Budget(), b190At(35), b190At(100))
	if e != nil {
		t.Fatal(e)
	}
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: f.ScopeKind, ScopeID: f.ScopeID, ScopeRevision: f.ScopeRevision, ScopeAnchorDigest: f.ScopeAnchorDigest, IssuedAt: f.IssuedAt, ExpiresAt: f.ExpiresAt, Subjects: f.Subjects, PatchRoots: f.PatchRoots, Budget: f.Budget}
	d, e := review.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	return contract.ScopedPermissionGrantV1{Version: 1, GrantID: domain.NewID("grant"), OwnerScopeDigest: b190Digest(9301), PrincipalDigest: b190Digest(9302), Review: review, ReviewDigest: d, ConsentID: domain.NewID("consent"), ConsentProofDigest: b190Digest(9303), ApprovedAt: b190At(36)}
}
func TestB373ExactOriginalScopeIssueFactsOnly(t *testing.T) {
	_, p, v, r := b366Fixture(t)
	g := b373Grant(t, p, v, r)
	key, e := g.ScopeKey()
	if e != nil {
		t.Fatal(e)
	}
	issue, e := PreviewGoalDAGNativeWindowScopeIssueV2(p, v.HeadDigest, g, b190At(37))
	if e != nil {
		t.Fatal(e)
	}
	if issue.ParentID != p.ID || issue.PriorParentRevision != p.Revision || issue.PriorParentSequence != 4 || issue.PriorParentHead != v.HeadDigest || issue.RosterDigest != r.Digest || issue.SelectionEventHash != r.SelectionEventHash || issue.ScopeKey != key || issue.ScopeAnchorDigest != g.Review.ScopeAnchorDigest || issue.ExistingOwedEvents != 3 || issue.AdditionalOwedScopeEvents != 8 || !reflect.DeepEqual(issue.Grant, g) {
		t.Fatal("wrong original issue facts")
	}
	next, e := RecordGoalDAGNativeWindowScopeIssueIntentV2(p, v.HeadDigest, issue, issue.IntentAt)
	if e != nil {
		t.Fatal(e)
	}
	w, e := ReadGoalDAGParentCapacityV1(next)
	if e != nil || w.Sequence != 5 || w.ActiveSlots != v.ActiveSlots || w.ClaimedModelRequests != v.ClaimedModelRequests || !reflect.DeepEqual(w.WindowClaimsV2, v.WindowClaimsV2) || w.NativeScope != nil || w.SharedOutput != nil || !w.ReviewOnly || w.WindowScopeIssueV2 == nil || !reflect.DeepEqual(w.WindowScopeIssueV2.Issue, issue) || w.WindowScopeIssueV2.EventHash != w.HeadDigest {
		t.Fatal("factual issue altered authority", e)
	}
	if ValidateGoalDAGNativeWindowScopeIssueTransitionV2(p, next, false) != nil || ValidateGoalDAGNativeWindowScopeIssueTransitionV2(p, next, true) == nil || ValidateGoalDAGParentCapacityTransitionV1(p, next, false) == nil || ValidateGoalDAGNativeWindowClaimTransitionV2(p, next, false) == nil {
		t.Fatal("old CAS or new partition invalid")
	}
	g.GrantID = domain.NewID("grant")
	g.ConsentID = domain.NewID("consent")
	key2, e := g.ScopeKey()
	if e != nil || key2 != key {
		t.Fatal("same original goal namespace unexpectedly refilled", e)
	}
	if _, e = PreviewGoalDAGNativeWindowScopeIssueV2(next, w.HeadDigest, g, b190At(38)); e == nil {
		t.Fatal("second issue/grant")
	}
	issue.Grant.Review.PatchRoots[0].Path = "mutated"
	w.WindowScopeIssueV2.Issue.Grant.Review.Subjects[0].RunID = "mutated"
	if next.ValidateSchema() != nil {
		t.Fatal("mutable candidate aliases parent")
	}
}
func TestB373RehashedScopeIssueForged(t *testing.T) {
	for _, name := range []string{"head", "parent revision", "scope key", "roster", "selection event", "grant digest", "owed", "extra owed", "remaining", "kind", "mixed scope", "mixed claim", "mixed selection", "mixed declaration", "legacy task", "consent graph", "consent policy", "foreign goal", "anchor", "subject", "leaf", "reviewer", "program", "autonomous", "approved after event", "expired"} {
		t.Run(name, func(t *testing.T) {
			f, p, v, r := b366Fixture(t)
			g := b373Grant(t, p, v, r)
			issue, e := PreviewGoalDAGNativeWindowScopeIssueV2(p, v.HeadDigest, g, b190At(37))
			if e != nil {
				t.Fatal(e)
			}
			next, e := RecordGoalDAGNativeWindowScopeIssueIntentV2(p, v.HeadDigest, issue, issue.IntentAt)
			if e != nil {
				t.Fatal(e)
			}
			row := &next.GoalDAGParentAuthority.Events[4]
			switch name {
			case "head":
				issue.PriorParentHead = f.m.MandateDigest
			case "parent revision":
				issue.PriorParentRevision++
			case "scope key":
				issue.ScopeKey = b190Digest(9310)
			case "roster":
				issue.RosterDigest = b190Digest(9311)
			case "selection event":
				issue.SelectionEventHash = b190Digest(9312)
			case "grant digest":
				issue.GrantDigest = b190Digest(9313)
			case "owed":
				issue.ExistingOwedEvents--
			case "extra owed":
				issue.AdditionalOwedScopeEvents--
			case "remaining":
				issue.RemainingEventCapacity++
			case "kind":
				row.Kind = GoalDAGParentScopedPermissionIssueV1
			case "mixed scope":
				row.NativeScope = &GoalDAGParentScopedPermissionEvidenceV1{}
			case "mixed claim":
				row.WindowClaimV2 = &v.WindowClaimsV2[0].Claim
			case "mixed selection":
				row.WindowSelectionV2 = v.WindowSelectionV2
			case "mixed declaration":
				row.WindowV2 = v.WindowV2
			case "legacy task":
				row.TaskID = f.ids[0]
			default:
				switch name {
				case "consent graph":
					g.ConsentProofDigest = r.OriginalApprovalReceiptDigest
				case "consent policy":
					g.ConsentProofDigest = r.PolicyApprovalReceiptDigest
				case "foreign goal":
					g.Review.ScopeID = string(f.ids[3])
				case "anchor":
					g.Review.ScopeAnchorDigest = b190Digest(9314)
				case "subject":
					g.Review.Subjects[0].TaskID = string(f.ids[3])
				case "leaf":
					g.Review.PatchRoots[0].Path = "foreign.txt"
				case "reviewer":
					g.Review.Subjects[0].Role = "reviewer"
				case "program":
					g.Review.Budget.MaxPrograms = 1
				case "autonomous":
					g.Review.Mode = contract.ScopedPermissionAutonomousV1
				case "approved after event":
					g.ApprovedAt = b190At(38)
				case "expired":
					g.Review.ExpiresAt = b190At(37)
				}
				g.ReviewDigest, _ = g.Review.ReviewDigest()
				issue.Grant = g
				issue.GrantDigest, _ = g.Digest()
				issue.ScopeKey, _ = g.ScopeKey()
			}
			issue.Digest, _ = issue.ExpectedDigest()
			row.WindowScopeIssueV2 = &issue
			row.EventHash, _ = row.expectedHash()
			if next.ValidateSchema() == nil || ValidateGoalDAGNativeWindowScopeIssueTransitionV2(p, next, false) == nil {
				t.Fatal("rehashed forged scope intent")
			}
		})
	}
}
func TestB373MalformedNewPayloadCannotMixEarlierOrLegacyModes(t *testing.T) {
	f, p, v, r := b366Fixture(t)
	issue, e := PreviewGoalDAGNativeWindowScopeIssueV2(p, v.HeadDigest, b373Grant(t, p, v, r), b190At(37))
	if e != nil {
		t.Fatal(e)
	}
	for _, idx := range []int{0, 1, 2, 3} {
		// Rehash complete original persisted-style chain prefix after adding the
		// new payload to an old event discriminator; mixed facts must fail.
		bad := cloneGoalDAGParentTaskV1(p)
		bad.GoalDAGParentAuthority.Events[idx].WindowScopeIssueV2 = &issue
		prev := bad.GoalDAGParentAuthority.Mandate.MandateDigest
		for i := range bad.GoalDAGParentAuthority.Events {
			q := &bad.GoalDAGParentAuthority.Events[i]
			q.PreviousHash = prev
			q.EventHash, _ = q.expectedHash()
			prev = q.EventHash
		}
		if bad.ValidateSchema() == nil {
			t.Fatal("mixed earlier event", idx)
		}
	}
	legacy, e := AdvanceGoalDAGParentCapacityV1(f.parent, f.m.MandateDigest, GoalDAGParentCapacityClaimV1, f.ids[0], nil, b190At(30))
	if e != nil {
		t.Fatal(e)
	}
	row := &legacy.GoalDAGParentAuthority.Events[0]
	row.WindowScopeIssueV2 = &issue
	row.EventHash, _ = row.expectedHash()
	if legacy.ValidateSchema() == nil {
		t.Fatal("legacy new payload")
	}
}
