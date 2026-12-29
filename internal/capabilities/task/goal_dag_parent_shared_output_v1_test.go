package task

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func b207Mandate(t *testing.T, m GoalDAGParentCapacityMandateV1) GoalDAGParentSharedOutputMandateV1 {
	t.Helper()
	r := contract.SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: m.Graph.ParentScopeDigest, ReviewedPlanDigest: m.GraphDigest, GrantDigest: m.MandateDigest, TotalOutput: 262144, ReviewerReserve: 65536, AllowDownsize: true}
	bindings := []GoalDAGParentSharedOutputMemberV1{}
	for i, n := range m.Graph.Nodes {
		d, e := n.Digest()
		if e != nil {
			t.Fatal(e)
		}
		for j, role := range []string{contract.SharedModelOutputWorkerV1, contract.SharedModelOutputReviewerV1} {
			id := b190Digest(3000 + i*2 + j)
			cap := n.MaxModelRequests - 1
			if j == 1 {
				cap = 1
			}
			r.Participants = append(r.Participants, contract.SharedModelOutputParticipantV1{ID: id, Role: role, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), WorkspaceHash: n.WorkspaceHash, PhysicalScopeDigest: n.PhysicalScopeDigest, ConfigFingerprint: b190Digest(3500 + i*2 + j), MaxRequestOutput: 32768, MinRequestOutput: 1})
			bindings = append(bindings, GoalDAGParentSharedOutputMemberV1{ParticipantID: id, TaskID: n.TaskID, NodeDigest: d, NativeCoordinateDigest: b190Digest(3600 + i*2 + j), MaxModelRequests: cap})
		}
	}
	sort.Slice(r.Participants, func(i, j int) bool { return r.Participants[i].ID < r.Participants[j].ID })
	sort.Slice(bindings, func(i, j int) bool { return bindings[i].ParticipantID < bindings[j].ParticipantID })
	b, e := NewGoalDAGParentSharedOutputMandateV1(m, r, bindings, m.Principal, b190Digest(5000), b190At(22), b190At(900))
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func b207Advance(t *testing.T, p Task, kind string, e GoalDAGParentSharedOutputEvidenceV1, at int64) Task {
	t.Helper()
	q, err := AdvanceGoalDAGParentSharedOutputV1(p, b190View(t, p).HeadDigest, kind, e, b190At(at))
	if err != nil || ValidateGoalDAGParentCapacityTransitionV1(p, q, false) != nil {
		t.Fatal(kind, err)
	}
	return q
}
func b207Pin(t *testing.T, p Task, b GoalDAGParentSharedOutputMandateV1) GoalDAGParentSharedOutputPinV1 {
	t.Helper()
	key, e := canonicaljson.Fingerprint("yifold-shared-model-output-parent-slot-v1", struct{ Parent, Owner string }{string(p.ID), b.Review.OwnerScopeDigest})
	if e != nil {
		t.Fatal(e)
	}
	d, e := b.Review.Digest()
	if e != nil {
		t.Fatal(e)
	}
	return GoalDAGParentSharedOutputPinV1{Device: 1, Inode: 2, DirectoryDevice: 1, DirectoryInode: 3, ParentTaskID: p.ID, ScopeKey: key, ReviewDigest: d}
}
func b207Source(t *testing.T, p contract.SharedModelOutputParticipantV1) contract.SharedModelOutputRunSourceV1 {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"task": "synthetic parent budget", "workspace": "/isolated/synthetic", "session_id": domain.NewID("session"), "config_fingerprint": p.ConfigFingerprint})
	turn, attempt := domain.NewTurnID(), domain.NewAttemptID()
	s := contract.SharedModelOutputRunSourceV1{ParticipantID: p.ID, PhysicalScopeDigest: p.PhysicalScopeDigest}
	for i, d := range []domain.EventDraft{{Type: domain.EventRunCreated, EventID: p.CreationEventID, Payload: raw}, {Type: domain.EventRunStarted}, {Type: domain.EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)}, {Type: domain.EventModelRequestStarted, TurnID: &turn, AttemptID: &attempt, Payload: json.RawMessage(`{"provider":"synthetic","model":"offline"}`)}} {
		d.RunID = p.RunID
		d.WorkspaceHash = p.WorkspaceHash
		d.OccurredAt = b190At(int64(i + 100))
		prev := domain.GenesisHash
		if i > 0 {
			prev = s.Events[i-1].EventHash
		}
		e, err := domain.NewEvent(d, uint64(i+1), prev)
		if err != nil {
			t.Fatal(err)
		}
		s.Events = append(s.Events, e)
	}
	return s
}
func b207Finish(t *testing.T, p contract.SharedModelOutputParticipantV1, s contract.SharedModelOutputRunSourceV1, raw string) contract.SharedModelOutputRunSourceV1 {
	t.Helper()
	last := s.Events[len(s.Events)-1]
	e, err := domain.NewEvent(domain.EventDraft{Type: domain.EventModelResponseFinished, RunID: p.RunID, WorkspaceHash: p.WorkspaceHash, TurnID: last.TurnID, AttemptID: last.AttemptID, OccurredAt: b190At(110), Payload: json.RawMessage(raw)}, last.Seq+1, last.EventHash)
	if err != nil {
		t.Fatal(err)
	}
	s.Events = append(s.Events, e)
	return s
}
func b207Head(e contract.SharedModelOutputBudgetEventV1) *contract.SharedModelOutputBudgetHeadV1 {
	return &contract.SharedModelOutputBudgetHeadV1{Sequence: e.Sequence, Hash: e.EventHash}
}
func TestGoalDAGParentSharedOutputB207NoRetroactiveIssue(t *testing.T) {
	p, m, ids := b190Fixture(t, 2)
	q, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	b := b207Mandate(t, m)
	q = b190Step(t, q, GoalDAGParentCapacityClaimV1, ids[0], nil, 22)
	if _, e = AdvanceGoalDAGParentSharedOutputV1(q, b190View(t, q).HeadDigest, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &b}, b190At(23)); e == nil {
		t.Fatal("retroactive shared budget issued after original child claim")
	}
}
func TestGoalDAGParentSharedOutputB207Lifecycle(t *testing.T) {
	p, m, ids := b190Fixture(t, 2)
	q, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	b := b207Mandate(t, m)
	initial := q
	q = b207Advance(t, q, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &b}, 22)
	v, e := ReadGoalDAGParentSharedOutputV1(q)
	if e != nil || !v.ReviewOnly || !v.Issued || v.Pin != nil || v.Head != nil || v.OwedParentSlots != 25 {
		t.Fatal(v, e)
	}
	head := b190View(t, q).HeadDigest

	// Issuance tombstone survives canonical JSON cold replay; never another issue.
	raw, _ := json.Marshal(q)
	var cold Task
	if json.Unmarshal(raw, &cold) != nil || cold.ValidateSchema() != nil {
		t.Fatal("cold row invalid")
	}
	if _, e = AdvanceGoalDAGParentSharedOutputV1(cold, head, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &b}, b190At(23)); e == nil {
		t.Fatal("cold tombstone reissued")
	}
	pin := b207Pin(t, q, b)
	g, e := contract.SharedModelOutputGenesisHeadV1(b.Review)
	if e != nil {
		t.Fatal(e)
	}
	q = b207Advance(t, q, GoalDAGParentSharedOutputBindV1, GoalDAGParentSharedOutputEvidenceV1{Pin: &pin, Head: &g}, 23)
	for _, id := range ids[:2] {
		q = b190Step(t, q, GoalDAGParentCapacityClaimV1, id, nil, 24)
	}
	var participant contract.SharedModelOutputParticipantV1
	for i, x := range b.Members {
		if x.TaskID == ids[0] && b.Review.Participants[i].Role == contract.SharedModelOutputWorkerV1 {
			participant = b.Review.Participants[i]
		}
	}
	source := b207Source(t, participant)
	r, e := contract.ReserveSharedModelOutputV1(b.Review, nil, g, []contract.SharedModelOutputRunSourceV1{source}, participant.ID, 32768)
	if e != nil {
		t.Fatal(e)
	}
	q = b207Advance(t, q, GoalDAGParentSharedOutputPublishV1, GoalDAGParentSharedOutputEvidenceV1{Head: b207Head(r), Publication: &r}, 25)
	v, e = ReadGoalDAGParentSharedOutputV1(q)
	if e != nil || v.PendingRequests != 1 || v.ReservedRequests != 1 || v.OwedParentSlots != 23 {
		t.Fatal(v, e)
	}
	// A pending unknown cannot release parent capacity by claiming a fake Ask.
	ask := b190Ask(t, q, ids[0], 1)
	if _, e = AdvanceGoalDAGParentCapacityV1(q, b190View(t, q).HeadDigest, GoalDAGParentCapacityParkV1, ids[0], &ask, b190At(26)); e == nil {
		t.Fatal("pending original accounting was parked")
	}
	if _, e = contract.SettleSharedModelOutputV1(b.Review, []contract.SharedModelOutputBudgetEventV1{r}, *b207Head(r), []contract.SharedModelOutputRunSourceV1{source}, r.AttemptID); e == nil {
		t.Fatal("unknown usage settled")
	}
	source = b207Finish(t, participant, source, `{"text":"synthetic","usage":{"prompt_tokens":1,"completion_tokens":15000,"total_tokens":15001}}`)
	s, e := contract.SettleSharedModelOutputV1(b.Review, []contract.SharedModelOutputBudgetEventV1{r}, *b207Head(r), []contract.SharedModelOutputRunSourceV1{source}, r.AttemptID)
	if e != nil {
		t.Fatal(e)
	}
	q = b207Advance(t, q, GoalDAGParentSharedOutputPublishV1, GoalDAGParentSharedOutputEvidenceV1{Head: b207Head(s), Publication: &s}, 26)
	v, e = ReadGoalDAGParentSharedOutputV1(q)
	if e != nil || v.PendingRequests != 0 || v.ReservedRequests != 1 || v.OwedParentSlots != 22 || v.Head.Hash != s.EventHash || v.Breached {
		t.Fatal(v, e)
	}
	cap := b190View(t, q)
	if cap.ActiveSlots != 2 || cap.ClaimedModelRequests != 8 || q.Revision != initial.Revision+6 {
		t.Fatal("capacity changed", cap, q.Revision, initial.Revision)
	}
	for _, kind := range []string{"duplicate bind", "duplicate settlement", "head mismatch", "stale parent head", "pin mismatch"} {
		t.Run(kind, func(t *testing.T) {
			k := GoalDAGParentSharedOutputPublishV1
			ev := GoalDAGParentSharedOutputEvidenceV1{Head: b207Head(s), Publication: &s}
			h := cap.HeadDigest
			switch kind {
			case "duplicate bind":
				k = GoalDAGParentSharedOutputBindV1
				ev = GoalDAGParentSharedOutputEvidenceV1{Pin: &pin, Head: &g}
			case "head mismatch":
				ev.Head.Hash = b190Digest(9999)
			case "stale parent head":
				h = head
			case "pin mismatch":
				k = GoalDAGParentSharedOutputBindV1
				bad := pin
				bad.Inode++
				ev = GoalDAGParentSharedOutputEvidenceV1{Pin: &bad, Head: &g}
			}
			if _, e = AdvanceGoalDAGParentSharedOutputV1(q, h, k, ev, b190At(27)); e == nil {
				t.Fatal(kind)
			}
		})
	}
	old, e := OriginalGoalDAGParentCapacityTaskV1(q)
	if e != nil || !reflect.DeepEqual(old, p) {
		t.Fatal("original changed", e)
	}
	oldRaw, _ := json.Marshal(initial)
	if strings.Contains(string(oldRaw), `"shared_output"`) {
		t.Fatal("old optional shape changed")
	}
}

func TestGoalDAGParentSharedOutputB207MandateStrict(t *testing.T) {
	p, m, _ := b190Fixture(t, 2)
	original, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	b := b207Mandate(t, m)
	for _, kind := range []string{"foreign owner", "foreign plan", "foreign parent mandate", "wrong principal", "same approval", "missing reviewer", "wrong physical", "wrong node", "duplicate coordinate", "logical shrink", "expired consent"} {
		t.Run(kind, func(t *testing.T) {
			q := *cloneGoalDAGParentSharedOutputEvidenceV1(&GoalDAGParentSharedOutputEvidenceV1{Mandate: &b}).Mandate
			switch kind {
			case "foreign owner":
				q.Review.OwnerScopeDigest = b190Digest(6000)
			case "foreign plan":
				q.Review.ReviewedPlanDigest = b190Digest(6000)
			case "foreign parent mandate":
				q.Review.GrantDigest = b190Digest(6000)
			case "wrong principal":
				q.Principal = "foreign"
			case "same approval":
				q.ApprovalReceiptDigest = m.ApprovalReceiptDigest
			case "missing reviewer":
				q.Members = q.Members[:len(q.Members)-1]
				q.Review.Participants = q.Review.Participants[:len(q.Review.Participants)-1]
			case "wrong physical":
				q.Review.Participants[0].PhysicalScopeDigest = b190Digest(6000)
			case "wrong node":
				q.Members[0].NodeDigest = b190Digest(6000)
			case "duplicate coordinate":
				q.Members[0].NativeCoordinateDigest = q.Members[1].NativeCoordinateDigest
			case "logical shrink":
				q.Members[0].MaxModelRequests--
			case "expired consent":
				q.ExpiresAt = b190At(22)
			}
			q.Digest, _ = q.digest()
			if _, e = AdvanceGoalDAGParentSharedOutputV1(original, b190View(t, original).HeadDigest, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &q}, b190At(22)); e == nil {
				t.Fatal("self-hashed invalid mandate accepted")
			}
		})
	}
	q := b207Advance(t, original, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &b}, 22)
	v := b190View(t, q)
	if _, e = AdvanceGoalDAGParentCapacityV1(q, v.HeadDigest, GoalDAGParentCapacityClaimV1, m.Graph.Nodes[0].TaskID, nil, b190At(23)); e == nil {
		t.Fatal("unbound tombstone claimed work")
	}
	p1 := b207Pin(t, q, b)
	genesis, _ := contract.SharedModelOutputGenesisHeadV1(b.Review)
	for _, kind := range []string{"foreign parent", "foreign slot", "foreign review", "zero inode", "wrong genesis"} {
		t.Run(kind, func(t *testing.T) {
			pin, h := p1, genesis
			switch kind {
			case "foreign parent":
				pin.ParentTaskID = ID(domain.NewID("task"))
			case "foreign slot":
				pin.ScopeKey = b190Digest(8000)
			case "foreign review":
				pin.ReviewDigest = b190Digest(8000)
			case "zero inode":
				pin.Inode = 0
			case "wrong genesis":
				h.Sequence = 1
			}
			if _, e = AdvanceGoalDAGParentSharedOutputV1(q, v.HeadDigest, GoalDAGParentSharedOutputBindV1, GoalDAGParentSharedOutputEvidenceV1{Pin: &pin, Head: &h}, b190At(23)); e == nil {
				t.Fatal(kind)
			}
		})
	}
}

func TestGoalDAGParentSharedOutputB207SlotCapacity(t *testing.T) {
	for _, total := range []uint64{126, 125, 124} {
		t.Run(fmt.Sprint(total), func(t *testing.T) {
			p, m, ids := b190Fixture(t, 2)
			g := m.Graph
			g.TotalMaxModelRequests = total
			for i := range g.Nodes {
				g.Nodes[i].MaxModelRequests = total / 3
				if uint64(i) < total%3 {
					g.Nodes[i].MaxModelRequests++
				}
			}
			m, e := NewGoalDAGParentCapacityMandateV1(g, m.Principal, m.ApprovalReceiptDigest, m.ApprovedAt, m.ExpiresAt)
			if e != nil {
				t.Fatal(e)
			}
			q, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
			if e != nil {
				t.Fatal(e)
			}
			b := b207Mandate(t, m)
			next, e := AdvanceGoalDAGParentSharedOutputV1(q, b190View(t, q).HeadDigest, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &b}, b190At(22))
			if total == 126 {
				if e == nil {
					t.Fatal("insufficient parent slots accepted")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			q = next
			pin := b207Pin(t, q, b)
			h, _ := contract.SharedModelOutputGenesisHeadV1(b.Review)
			q = b207Advance(t, q, GoalDAGParentSharedOutputBindV1, GoalDAGParentSharedOutputEvidenceV1{Pin: &pin, Head: &h}, 23)
			q = b190Step(t, q, GoalDAGParentCapacityClaimV1, ids[0], nil, 24)
			q = b190Step(t, q, GoalDAGParentCapacityClaimV1, ids[1], nil, 24)
			v, e := ReadGoalDAGParentSharedOutputV1(q)
			if e != nil || v.OwedClaimSlots != 1 || v.CapacityFreeSlots != 2*(125-total)+1 {
				t.Fatal(v, e)
			}
			a := b190Ask(t, q, ids[0], 1)
			for i, m := range b.Members {
				p := b.Review.Participants[i]
				if m.TaskID == ids[0] && p.Role == contract.SharedModelOutputWorkerV1 {
					a.RunID = string(p.RunID)
					a.CreationEventID = p.CreationEventID
				}
			}
			park, e := AdvanceGoalDAGParentCapacityV1(q, b190View(t, q).HeadDigest, GoalDAGParentCapacityParkV1, ids[0], &a, b190At(25))
			if total == 125 {
				if e == nil {
					t.Fatal("park consumed sole unreturnable slot")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			v, e = ReadGoalDAGParentSharedOutputV1(park)
			if e != nil || v.OwedReacquireSlots != 1 || v.CapacityFreeSlots != 1 {
				t.Fatal(v, e)
			}
			a.ObservationEpochDigest = b190Digest(9000)
			reacquire := b190Step(t, park, GoalDAGParentCapacityReacquireV1, ids[0], &a, 26)
			v, e = ReadGoalDAGParentSharedOutputV1(reacquire)
			if e != nil || v.OwedReacquireSlots != 0 || v.CapacityFreeSlots != 1 {
				t.Fatal(v, e)
			}
		})
	}
}

func TestGoalDAGParentSharedOutputB207BreachAndCanonicalCAS(t *testing.T) {
	p, m, ids := b190Fixture(t, 2)
	q, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	b := b207Mandate(t, m)
	q = b207Advance(t, q, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &b}, 22)
	pin := b207Pin(t, q, b)
	g, _ := contract.SharedModelOutputGenesisHeadV1(b.Review)
	q = b207Advance(t, q, GoalDAGParentSharedOutputBindV1, GoalDAGParentSharedOutputEvidenceV1{Pin: &pin, Head: &g}, 23)
	q = b190Step(t, q, GoalDAGParentCapacityClaimV1, ids[0], nil, 24)
	var member contract.SharedModelOutputParticipantV1
	for i, x := range b.Members {
		if x.TaskID == ids[0] && b.Review.Participants[i].Role == contract.SharedModelOutputWorkerV1 {
			member = b.Review.Participants[i]
		}
	}
	source := b207Source(t, member)
	r, e := contract.ReserveSharedModelOutputV1(b.Review, nil, g, []contract.SharedModelOutputRunSourceV1{source}, member.ID, 32768)
	if e != nil {
		t.Fatal(e)
	}
	// Caller-provided parent event hash alone cannot repair altered native B181 event.
	bad := r
	bad.ReservedOutput--
	if _, e = AdvanceGoalDAGParentSharedOutputV1(q, b190View(t, q).HeadDigest, GoalDAGParentSharedOutputPublishV1, GoalDAGParentSharedOutputEvidenceV1{Publication: &bad, Head: b207Head(bad)}, b190At(25)); e == nil {
		t.Fatal("noncanonical B181 changed event accepted")
	}
	q = b207Advance(t, q, GoalDAGParentSharedOutputPublishV1, GoalDAGParentSharedOutputEvidenceV1{Publication: &r, Head: b207Head(r)}, 25)
	source = b207Finish(t, member, source, `{"text":"synthetic overshoot","usage":{"prompt_tokens":1,"completion_tokens":40000,"total_tokens":40001}}`)
	x, e := contract.SettleSharedModelOutputV1(b.Review, []contract.SharedModelOutputBudgetEventV1{r}, *b207Head(r), []contract.SharedModelOutputRunSourceV1{source}, r.AttemptID)
	if e != nil || x.Kind != contract.SharedModelOutputBreachV1 {
		t.Fatal(x, e)
	}
	next := b207Advance(t, q, GoalDAGParentSharedOutputPublishV1, GoalDAGParentSharedOutputEvidenceV1{Publication: &x, Head: b207Head(x)}, 26)
	v, e := ReadGoalDAGParentSharedOutputV1(next)
	if e != nil || !v.Breached || v.PendingRequests != 0 {
		t.Fatal(v, e)
	}
	if _, e = AdvanceGoalDAGParentCapacityV1(next, b190View(t, next).HeadDigest, GoalDAGParentCapacityClaimV1, ids[1], nil, b190At(27)); e == nil {
		t.Fatal("breach allowed new slot")
	}
	if ValidateGoalDAGParentCapacityTransitionV1(q, next, true) == nil {
		t.Fatal("assigned original accepted")
	}
	forged := cloneGoalDAGParentTaskV1(next)
	tail := &forged.GoalDAGParentAuthority.Events[len(forged.GoalDAGParentAuthority.Events)-1]
	tail.SharedOutput.Head.Hash = b190Digest(9999)
	tail.EventHash, _ = tail.expectedHash()
	if forged.ValidateSchema() == nil || ValidateGoalDAGParentCapacityTransitionV1(q, forged, false) == nil {
		t.Fatal("rehash substituted budget head")
	}
	// View data is independent from stored row.
	v.Pin.Inode++
	v.Head.Hash = b190Digest(9998)
	if next.ValidateSchema() != nil {
		t.Fatal("review mutated source")
	}
}

func TestGoalDAGParentSharedOutputB207RowBudget(t *testing.T) {
	p, m, _ := b190Fixture(t, 2)
	p.Progress.Summary = strings.Repeat("x", 600000)
	digest, e := GoalDAGChildTaskDigestV1(p)
	if e != nil {
		t.Fatal(e)
	}
	g := m.Graph
	g.ParentTaskDigest = digest
	m, e = NewGoalDAGParentCapacityMandateV1(g, m.Principal, m.ApprovalReceiptDigest, m.ApprovedAt, m.ExpiresAt)
	if e != nil {
		t.Fatal(e)
	}
	q, e := ActivateGoalDAGParentCapacityV1(p, m, b190At(21))
	if e != nil {
		t.Fatal("legacy parent changed", e)
	}
	raw, _ := json.Marshal(q)
	if len(raw) >= goalDAGParentSharedOutputMaxRowBytesV1 {
		t.Fatal("legacy row not storage-sized")
	}
	b := b207Mandate(t, m)
	if _, e = AdvanceGoalDAGParentSharedOutputV1(q, b190View(t, q).HeadDigest, GoalDAGParentSharedOutputIssueV1, GoalDAGParentSharedOutputEvidenceV1{Mandate: &b}, b190At(22)); e == nil {
		t.Fatal("insufficient original row byte headroom accepted")
	}
}
