package task

import (
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

func b378IssueFacts(t *testing.T) (Task, GoalDAGParentCapacityViewV1, GoalDAGParentScopedPermissionPinV1, contract.ScopedPermissionHeadV1) {
	t.Helper()
	_, p, v, r := b366Fixture(t)
	g := b373Grant(t, p, v, r)
	issue, e := PreviewGoalDAGNativeWindowScopeIssueV2(p, v.HeadDigest, g, b190At(37))
	if e != nil {
		t.Fatal(e)
	}
	p, e = RecordGoalDAGNativeWindowScopeIssueIntentV2(p, v.HeadDigest, issue, issue.IntentAt)
	if e != nil {
		t.Fatal(e)
	}
	v, e = ReadGoalDAGParentCapacityV1(p)
	if e != nil {
		t.Fatal(e)
	}
	h, e := contract.ScopedPermissionGenesisHeadV1(g)
	if e != nil {
		t.Fatal(e)
	}
	return p, v, GoalDAGParentScopedPermissionPinV1{Device: 1, Inode: 2, DirectoryDevice: 1, DirectoryInode: 3, ScopeKey: issue.ScopeKey, GrantDigest: issue.GrantDigest}, h
}
func TestB378ExactNativeGenesisFactsOnly(t *testing.T) {
	p, v, pin, h := b378IssueFacts(t)
	b, e := PreviewGoalDAGNativeWindowScopeBindV2(p, v.HeadDigest, pin, h, b190At(38))
	if e != nil {
		t.Fatal(e)
	}
	if b.PriorParentSequence != 5 || b.PriorParentRevision != p.Revision || b.IssueDigest != v.WindowScopeIssueV2.Issue.Digest || b.IssueEventHash != v.HeadDigest || b.ScopeKey != pin.ScopeKey || b.GrantDigest != pin.GrantDigest || b.GenesisHead != h || b.ExistingOwedEvents != 3 || b.AdditionalOwedScopeEvents != 7 || b.RemainingEventCapacity != v.WindowScopeIssueV2.Issue.RemainingEventCapacity {
		t.Fatal("wrong exact genesis facts")
	}
	next, e := BindGoalDAGNativeWindowScopeGenesisV2(p, v.HeadDigest, b, b.BoundAt)
	if e != nil {
		t.Fatal(e)
	}
	w, e := ReadGoalDAGParentCapacityV1(next)
	if e != nil || w.Sequence != 6 || w.WindowScopeBindV2 == nil || !reflect.DeepEqual(w.WindowScopeBindV2.Bind, b) || w.WindowScopeBindV2.EventHash != w.HeadDigest || !reflect.DeepEqual(w.WindowScopeIssueV2, v.WindowScopeIssueV2) || !reflect.DeepEqual(w.WindowClaimsV2, v.WindowClaimsV2) || w.ActiveSlots != v.ActiveSlots || w.ClaimedModelRequests != v.ClaimedModelRequests || w.NativeScope != nil || w.SharedOutput != nil || !w.ReviewOnly {
		t.Fatal("fact mutated scope", e)
	}
	if ValidateGoalDAGNativeWindowScopeBindTransitionV2(p, next, false) != nil || ValidateGoalDAGNativeWindowScopeBindTransitionV2(p, next, true) == nil || ValidateGoalDAGParentCapacityTransitionV1(p, next, false) == nil || ValidateGoalDAGNativeWindowScopeIssueTransitionV2(p, next, false) == nil {
		t.Fatal("old CAS partition")
	}
	if _, e = PreviewGoalDAGNativeWindowScopeBindV2(next, w.HeadDigest, pin, h, b190At(39)); e == nil {
		t.Fatal("duplicate bind")
	}
	b.Pin.Inode = 99
	w.WindowScopeBindV2.Bind.Pin.Inode = 90
	if next.ValidateSchema() != nil {
		t.Fatal("bind aliases original")
	}
}
func TestB378RehashedNativeGenesisMalformed(t *testing.T) {
	for _, name := range []string{"head", "parent", "prior revision", "issue digest", "issue event", "scope key", "grant digest", "pin key", "pin digest", "pin inode", "pin dev", "pin dir device", "genesis seq", "genesis hash", "owed", "scope owed", "remaining", "kind", "mixed issue", "mixed scope", "mixed claim", "mixed selection", "mixed declaration", "legacy task"} {
		t.Run(name, func(t *testing.T) {
			p, v, pin, h := b378IssueFacts(t)
			b, e := PreviewGoalDAGNativeWindowScopeBindV2(p, v.HeadDigest, pin, h, b190At(38))
			if e != nil {
				t.Fatal(e)
			}
			next, e := BindGoalDAGNativeWindowScopeGenesisV2(p, v.HeadDigest, b, b.BoundAt)
			if e != nil {
				t.Fatal(e)
			}
			row := &next.GoalDAGParentAuthority.Events[5]
			switch name {
			case "head":
				b.PriorParentHead = b190Digest(9980)
			case "parent":
				b.ParentID = v.WindowClaimsV2[0].Claim.TaskID
			case "prior revision":
				b.PriorParentRevision++
			case "issue digest":
				b.IssueDigest = b190Digest(9981)
			case "issue event":
				b.IssueEventHash = b190Digest(9982)
			case "scope key":
				b.ScopeKey = b190Digest(9983)
			case "grant digest":
				b.GrantDigest = b190Digest(9984)
			case "pin key":
				b.Pin.ScopeKey = b190Digest(9985)
			case "pin digest":
				b.Pin.GrantDigest = b190Digest(9986)
			case "pin inode":
				b.Pin.Inode = b.Pin.DirectoryInode
			case "pin dev":
				b.Pin.Device = 0
			case "pin dir device":
				b.Pin.DirectoryDevice = 9
			case "genesis seq":
				b.GenesisHead.Sequence++
			case "genesis hash":
				b.GenesisHead.Hash = b190Digest(9987)
			case "owed":
				b.ExistingOwedEvents--
			case "scope owed":
				b.AdditionalOwedScopeEvents--
			case "remaining":
				b.RemainingEventCapacity++
			case "kind":
				row.Kind = GoalDAGParentScopedPermissionBindV1
			case "mixed issue":
				row.WindowScopeIssueV2 = &v.WindowScopeIssueV2.Issue
			case "mixed scope":
				row.NativeScope = &GoalDAGParentScopedPermissionEvidenceV1{}
			case "mixed claim":
				row.WindowClaimV2 = &v.WindowClaimsV2[0].Claim
			case "mixed selection":
				row.WindowSelectionV2 = v.WindowSelectionV2
			case "mixed declaration":
				row.WindowV2 = v.WindowV2
			case "legacy task":
				row.TaskID = v.WindowClaimsV2[0].Claim.TaskID
			}
			b.Digest, _ = b.ExpectedDigest()
			row.WindowScopeBindV2 = &b
			row.EventHash, _ = row.expectedHash()
			if next.ValidateSchema() == nil || ValidateGoalDAGNativeWindowScopeBindTransitionV2(p, next, false) == nil {
				t.Fatal("rehashed malformed bind")
			}
		})
	}
}
func TestB378OriginalIssueHistoryAndNoUnissuedBind(t *testing.T) {
	p, v, pin, h := b378IssueFacts(t)
	b, e := PreviewGoalDAGNativeWindowScopeBindV2(p, v.HeadDigest, pin, h, b190At(38))
	if e != nil {
		t.Fatal(e)
	}
	for _, idx := range []int{0, 1, 2, 3, 4} {
		bad := cloneGoalDAGParentTaskV1(p)
		bad.GoalDAGParentAuthority.Events[idx].WindowScopeBindV2 = &b
		prev := bad.GoalDAGParentAuthority.Mandate.MandateDigest
		for i := range bad.GoalDAGParentAuthority.Events {
			q := &bad.GoalDAGParentAuthority.Events[i]
			q.PreviousHash = prev
			q.EventHash, _ = q.expectedHash()
			prev = q.EventHash
		}
		if bad.ValidateSchema() == nil {
			t.Fatal("mixed old history", idx)
		}
	}
	f, row, w, r := b366Fixture(t)
	if _, e = PreviewGoalDAGNativeWindowScopeBindV2(row, w.HeadDigest, pin, h, b190At(38)); e == nil {
		t.Fatal("binding without original issue")
	}
	if _, e = PreviewGoalDAGNativeWindowScopeBindV2(p, v.HeadDigest, pin, h, b190At(100)); e == nil {
		t.Fatal("expired issue bind")
	}
	// Existing original B373 issue-only replay remains unchanged.
	g := b373Grant(t, row, w, r)
	old, e := PreviewGoalDAGNativeWindowScopeIssueV2(row, w.HeadDigest, g, b190At(37))
	if e != nil || old.PolicyDigest != f.p.Digest {
		t.Fatal("old issue candidate changed", e)
	}
}
