//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/decision"
)

func projectTopicTestDigestV1(ch string) string { return "sha256:" + strings.Repeat(ch, 64) }

type projectTopicTestFixtureV1 struct {
	origin  projectTopicPrivateOriginV1
	proof   projectTopicScopeProofV1
	topic   string
	sources map[string]decision.ProjectTopicSourceV1
}

func newProjectTopicTestFixtureV1(t *testing.T) projectTopicTestFixtureV1 {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	origin, err := openProjectTopicOriginV1(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = origin.root.Close() })
	// 两个实际临时工作区及独立 state 目录；可信宿主注入的身份来自原物理对象而非名称。
	members := make([]decision.ProjectMemberV1, 2)
	for i := range members {
		id := func(role string) string {
			path, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			physical, err := builderParallelPhysicalIdentityV1(info)
			if err != nil {
				t.Fatal(err)
			}
			digest, err := canonicaljson.Fingerprint("yifold-synthetic-topic-member-v1", struct{ Role, Path, Physical string }{role, path, physical})
			if err != nil {
				t.Fatal(err)
			}
			return digest
		}
		members[i] = decision.ProjectMemberV1{WorkspaceID: id("workspace"), StateScopeID: id("state")}
	}
	reg, err := decision.NewProjectRegistrationV1("principal_"+strings.Repeat("1", 64), projectTopicTestDigestV1("2"), 1, members)
	if err != nil {
		t.Fatal(err)
	}
	topic, err := decision.NewProjectTopicIDV1(reg.ProjectID, projectTopicTestDigestV1("3"))
	if err != nil {
		t.Fatal(err)
	}
	return projectTopicTestFixtureV1{origin: origin, proof: projectTopicScopeProofV1{Registration: reg, Principal: reg.OwnerID, Member: reg.Members[0], OriginDigest: origin.digest}, topic: topic, sources: map[string]decision.ProjectTopicSourceV1{}}
}
func (f projectTopicTestFixtureV1) scope(_ context.Context) (projectTopicScopeProofV1, error) {
	return f.proof, nil
}
func (f projectTopicTestFixtureV1) source(_ context.Context, b decision.ProjectTopicReviewBindingV1, h decision.ProjectTopicHumanReviewV1) (decision.ProjectTopicSourceV1, error) {
	r, ok := f.sources[b.CandidateID]
	if !ok || r.HumanReview != h {
		return decision.ProjectTopicSourceV1{}, decision.ErrProjectTopicV1
	}
	return r, nil
}
func (f projectTopicTestFixtureV1) proposal(t *testing.T, head decision.ProjectTopicHeadV1, ordinal int, prior, action string, found bool) (decision.ProjectTopicReviewBindingV1, decision.ProjectTopicHumanReviewV1) {
	t.Helper()
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC).Add(time.Duration(ordinal) * time.Hour)
	candidate, err := decision.NewProposal(decision.Proposal{Project: f.proof.Registration.ProjectID, Owner: f.proof.Principal, Kind: decision.KindAuthoritative, Context: "synthetic topic context", Decision: fmt.Sprintf("synthetic decision version %d", ordinal), Rationale: "synthetic rationale", Evidence: []decision.EvidenceRef{{Kind: decision.EvidenceKindJournalEvent, RunID: "run_fixture", EventSeq: 1, EventHash: strings.Repeat("a", 64)}}, Now: now, Supersedes: prior})
	if err != nil {
		t.Fatal(err)
	}
	status := decision.EvidenceStatus{RecordID: candidate.ID, Ref: candidate.Evidence[0], Status: decision.EvidenceResolutionMissing}
	report := decision.EvidenceReport{CheckedAt: now.Add(time.Minute), Unresolved: 1}
	if found {
		status.Status = decision.EvidenceResolutionFound
		status.Digest = status.Ref.EventHash
		report.Unresolved = 0
		report.Resolved = 1
	}
	report.Statuses = []decision.EvidenceStatus{status}
	binding, err := decision.PreviewProjectTopicReviewV1(f.proof.Registration, f.topic, f.proof.Member, head, candidate, report)
	if err != nil {
		t.Fatal(err)
	}
	ref := sha256.Sum256([]byte(fmt.Sprintf("synthetic-human-review-%d", ordinal)))
	review := decision.ProjectTopicHumanReviewV1{BindingDigest: binding.Digest, ActorID: f.proof.Principal, Action: action, DecisionRef: fmt.Sprintf("sha256:%x", ref), At: now.Add(2 * time.Minute)}
	f.sources[candidate.ID] = decision.ProjectTopicSourceV1{Candidate: candidate, Evidence: report, HumanReview: review}
	return binding, review
}
func projectTopicTestSnapshotV1(t *testing.T, path string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		i, err := d.Info()
		if err != nil {
			return err
		}
		s := fmt.Sprintf("%v|%v", i.Mode(), i.ModTime())
		if i.Mode().IsRegular() {
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			s += fmt.Sprintf("|%x", sha256.Sum256(raw))
		}
		out[p] = s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestProjectTopicLedgerV1ColdCrossWorktree(t *testing.T) {
	f := newProjectTopicTestFixtureV1(t)
	zero := decision.ProjectTopicHeadV1{}
	before := projectTopicTestSnapshotV1(t, f.origin.path)
	if _, err := readProjectTopicLedgerV1(t.Context(), f.origin, f.topic, zero, f.scope, f.source); err == nil {
		t.Fatal("read auto initialized absent registration")
	}
	if !reflect.DeepEqual(before, projectTopicTestSnapshotV1(t, f.origin.path)) {
		t.Fatal("absent read created state")
	}
	if err := initializeProjectTopicLedgerV1(t.Context(), f.origin, f.scope); err != nil {
		t.Fatal(err)
	}
	if err := initializeProjectTopicLedgerV1(t.Context(), f.origin, f.scope); err == nil {
		t.Fatal("registration overwritten")
	}
	b, h := f.proposal(t, zero, 1, "", decision.ActionConfirmed, true)
	e, p, err := appendProjectTopicLedgerV1(t.Context(), f.origin, f.topic, zero, b, h, f.scope, f.source)
	if err != nil || e.Binding != b || p.Head.Seq != 1 || p.LastRecordedConfirmation != b.CandidateID {
		t.Fatal(e, p, err)
	}
	second := f
	second.proof.Member = f.proof.Registration.Members[1]
	coldOrigin, err := openProjectTopicOriginV1(f.origin.path)
	if err != nil {
		t.Fatal(err)
	}
	defer coldOrigin.root.Close()
	before = projectTopicTestSnapshotV1(t, f.origin.path)
	r, err := readProjectTopicLedgerV1(t.Context(), coldOrigin, f.topic, p.Head, second.scope, second.source)
	if err != nil || r != p {
		t.Fatal(r, err)
	}
	if !reflect.DeepEqual(before, projectTopicTestSnapshotV1(t, f.origin.path)) {
		t.Fatal("cross-worktree read mutated state")
	}
	b2, h2 := second.proposal(t, p.Head, 2, b.CandidateID, decision.ActionRejected, false)
	_, p2, err := appendProjectTopicLedgerV1(t.Context(), coldOrigin, f.topic, p.Head, b2, h2, second.scope, second.source)
	if err != nil || p2.Head.Seq != 2 || p2.LastRecordedConfirmation != b.CandidateID {
		t.Fatal(p2, err)
	}
	r, err = readProjectTopicLedgerV1(t.Context(), f.origin, f.topic, p2.Head, f.scope, f.source)
	if err != nil || r != p2 {
		t.Fatal(r, err)
	}
	if f.sources[b.CandidateID].Candidate.Status != decision.StatusProposed {
		t.Fatal("topic activated candidate")
	}
	for _, name := range []string{projectTopicRegistrationNameV1(f.proof.Registration), projectTopicEventNameV1(f.topic, 1), projectTopicEventNameV1(f.topic, 2)} {
		raw, err := os.ReadFile(filepath.Join(f.origin.path, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{"synthetic topic context", "synthetic decision version", "synthetic rationale", f.origin.path} {
			if strings.Contains(string(raw), text) {
				t.Fatal("raw body/path persisted")
			}
		}
	}
}

func TestProjectTopicLedgerV1ConcurrentCAS(t *testing.T) {
	f := newProjectTopicTestFixtureV1(t)
	if err := initializeProjectTopicLedgerV1(t.Context(), f.origin, f.scope); err != nil {
		t.Fatal(err)
	}
	head := decision.ProjectTopicHeadV1{}
	b, h := f.proposal(t, head, 1, "", decision.ActionConfirmed, true)
	b2, h2 := f.proposal(t, head, 2, "", decision.ActionConfirmed, true)
	type result struct {
		p   decision.ProjectTopicProjectionV1
		err error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, v := range []struct {
		b decision.ProjectTopicReviewBindingV1
		h decision.ProjectTopicHumanReviewV1
	}{{b, h}, {b2, h2}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, p, err := appendProjectTopicLedgerV1(t.Context(), f.origin, f.topic, head, v.b, v.h, f.scope, f.source)
			results <- result{p, err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	winners := 0
	var projection decision.ProjectTopicProjectionV1
	for r := range results {
		if r.err == nil {
			winners++
			projection = r.p
		}
	}
	if winners != 1 || projection.Head.Seq != 1 {
		t.Fatal("CAS winner count", winners)
	}
	cold, err := readProjectTopicLedgerV1(t.Context(), f.origin, f.topic, projection.Head, f.scope, f.source)
	if err != nil || cold != projection {
		t.Fatal(cold, err)
	}
	if _, _, err := appendProjectTopicLedgerV1(t.Context(), f.origin, f.topic, head, b, h, f.scope, f.source); err == nil {
		t.Fatal("old head accepted")
	}
}

func TestProjectTopicLedgerV1RejectsForeignAndDrift(t *testing.T) {
	f := newProjectTopicTestFixtureV1(t)
	if err := initializeProjectTopicLedgerV1(t.Context(), f.origin, f.scope); err != nil {
		t.Fatal(err)
	}
	zero := decision.ProjectTopicHeadV1{}
	b, h := f.proposal(t, zero, 1, "", decision.ActionConfirmed, true)
	_, p, err := appendProjectTopicLedgerV1(t.Context(), f.origin, f.topic, zero, b, h, f.scope, f.source)
	if err != nil {
		t.Fatal(err)
	}
	before := projectTopicTestSnapshotV1(t, f.origin.path)
	for _, row := range []struct {
		name   string
		mutate func(*projectTopicScopeProofV1)
	}{
		{"wrong principal", func(s *projectTopicScopeProofV1) { s.Principal = "principal_" + strings.Repeat("9", 64) }},
		{"wrong member", func(s *projectTopicScopeProofV1) { s.Member.StateScopeID = projectTopicTestDigestV1("9") }},
		{"wrong origin", func(s *projectTopicScopeProofV1) { s.OriginDigest = projectTopicTestDigestV1("9") }},
		{"new generation", func(s *projectTopicScopeProofV1) {
			s.Registration, _ = decision.NewProjectRegistrationV1(s.Registration.OwnerID, s.Registration.RegistrationDigest, 2, s.Registration.Members)
		}},
		{"old generation invalid", func(s *projectTopicScopeProofV1) { s.Registration.Generation = 0 }},
	} {
		t.Run(row.name, func(t *testing.T) {
			wrong := f
			row.mutate(&wrong.proof)
			if _, err := readProjectTopicLedgerV1(t.Context(), f.origin, f.topic, p.Head, wrong.scope, wrong.source); err == nil {
				t.Fatal("wrong scope accepted")
			}
		})
	}
	if _, err := readProjectTopicLedgerV1(t.Context(), f.origin, f.topic, zero, f.scope, f.source); err == nil {
		t.Fatal("stale expected read head")
	}
	badSource := func(ctx context.Context, b decision.ProjectTopicReviewBindingV1, h decision.ProjectTopicHumanReviewV1) (decision.ProjectTopicSourceV1, error) {
		s, err := f.source(ctx, b, h)
		s.Evidence.Statuses = append([]decision.EvidenceStatus{}, s.Evidence.Statuses...)
		s.Evidence.Statuses[0].Digest = strings.Repeat("b", 64)
		return s, err
	}
	if _, err := readProjectTopicLedgerV1(t.Context(), f.origin, f.topic, p.Head, f.scope, badSource); err == nil {
		t.Fatal("drifted original evidence accepted")
	}
	b2, h2 := f.proposal(t, p.Head, 2, b.CandidateID, decision.ActionConfirmed, true)
	calls := 0
	source := func(ctx context.Context, b decision.ProjectTopicReviewBindingV1, h decision.ProjectTopicHumanReviewV1) (decision.ProjectTopicSourceV1, error) {
		r, err := f.source(ctx, b, h)
		if b.CandidateID == b2.CandidateID {
			calls++
			if calls >= 2 {
				r.HumanReview.DecisionRef = projectTopicTestDigestV1("9")
			}
		}
		return r, err
	}
	if _, _, err := appendProjectTopicLedgerV1(t.Context(), f.origin, f.topic, p.Head, b2, h2, f.scope, source); err == nil {
		t.Fatal("new original review drift accepted")
	}
	if !reflect.DeepEqual(before, projectTopicTestSnapshotV1(t, f.origin.path)) {
		t.Fatal("failed replay or append changed ledger")
	}
}

func TestProjectTopicLedgerV1TamperedReceipts(t *testing.T) {
	for _, name := range []string{"corrupt event", "missing last event", "gap", "partial receipt", "copied origin", "foreign topic", "missing lock", "replaced lock"} {
		t.Run(name, func(t *testing.T) {
			f := newProjectTopicTestFixtureV1(t)
			if err := initializeProjectTopicLedgerV1(t.Context(), f.origin, f.scope); err != nil {
				t.Fatal(err)
			}
			z := decision.ProjectTopicHeadV1{}
			b, h := f.proposal(t, z, 1, "", decision.ActionConfirmed, true)
			_, p, err := appendProjectTopicLedgerV1(t.Context(), f.origin, f.topic, z, b, h, f.scope, f.source)
			if err != nil {
				t.Fatal(err)
			}
			eventPath := filepath.Join(f.origin.path, projectTopicEventNameV1(f.topic, 1))
			topic := f.topic
			origin := f.origin
			switch name {
			case "corrupt event":
				if err := os.WriteFile(eventPath, []byte(`{"damaged":true}`), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing last event":
				if err := os.Remove(eventPath); err != nil {
					t.Fatal(err)
				}
			case "gap":
				if err := os.Rename(eventPath, filepath.Join(f.origin.path, projectTopicEventNameV1(f.topic, 2))); err != nil {
					t.Fatal(err)
				}
			case "partial receipt":
				if err := os.WriteFile(filepath.Join(f.origin.path, projectTopicEventNameV1(f.topic, 2)), []byte(`{`), 0600); err != nil {
					t.Fatal(err)
				}
			case "copied origin":
				g := newProjectTopicTestFixtureV1(t)
				origin = g.origin
				for _, n := range []string{projectTopicRegistrationNameV1(f.proof.Registration), projectTopicLockNameV1(f.proof.Registration), projectTopicEventNameV1(f.topic, 1)} {
					raw, err := os.ReadFile(filepath.Join(f.origin.path, n))
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(origin.path, n), raw, 0600); err != nil {
						t.Fatal(err)
					}
				}
				f.proof.OriginDigest = origin.digest
			case "missing lock":
				if err := os.Remove(filepath.Join(f.origin.path, projectTopicLockNameV1(f.proof.Registration))); err != nil {
					t.Fatal(err)
				}
			case "replaced lock":
				lockPath := filepath.Join(f.origin.path, projectTopicLockNameV1(f.proof.Registration))
				if err := os.Rename(lockPath, lockPath+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(lockPath, nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "foreign topic":
				topic, err = decision.NewProjectTopicIDV1(f.proof.Registration.ProjectID, projectTopicTestDigestV1("9"))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(eventPath, filepath.Join(f.origin.path, projectTopicEventNameV1(topic, 1))); err != nil {
					t.Fatal(err)
				}
			}
			before := projectTopicTestSnapshotV1(t, origin.path)
			if _, err := readProjectTopicLedgerV1(t.Context(), origin, topic, p.Head, f.scope, f.source); err == nil {
				t.Fatal("tampered ledger accepted")
			}
			if !reflect.DeepEqual(before, projectTopicTestSnapshotV1(t, origin.path)) {
				t.Fatal("tampered read repaired state")
			}
		})
	}
}

func TestProjectTopicLedgerV1ReadCannotObserveUnsettledWriter(t *testing.T) {
	f := newProjectTopicTestFixtureV1(t)
	if err := initializeProjectTopicLedgerV1(t.Context(), f.origin, f.scope); err != nil {
		t.Fatal(err)
	}
	lease, err := acquireProjectTopicLedgerV1(f.origin, f.proof)
	if err != nil {
		t.Fatal(err)
	}
	before := projectTopicTestSnapshotV1(t, f.origin.path)
	if _, err := readProjectTopicLedgerV1(t.Context(), f.origin, f.topic, decision.ProjectTopicHeadV1{}, f.scope, f.source); err == nil {
		t.Fatal("read bypassed active writer lease")
	}
	if !reflect.DeepEqual(before, projectTopicTestSnapshotV1(t, f.origin.path)) {
		t.Fatal("busy cold reader changed state")
	}
	if err := lease.held.Release(); err != nil {
		t.Fatal(err)
	}
	got, err := readProjectTopicLedgerV1(t.Context(), f.origin, f.topic, decision.ProjectTopicHeadV1{}, f.scope, f.source)
	if err != nil || got.Head.Seq != 0 {
		t.Fatal(got, err)
	}
}

// Simulate an independent source replacement only after the O_EXCL event exists.
// Neither the prior nor new original evidence may drift across the durable write.
func TestProjectTopicLedgerV1PostWriteSourceDrift(t *testing.T) {
	for _, mode := range []string{"prior", "new"} {
		t.Run(mode, func(t *testing.T) {
			f := newProjectTopicTestFixtureV1(t)
			ctx := t.Context()
			zero := decision.ProjectTopicHeadV1{}
			if err := initializeProjectTopicLedgerV1(ctx, f.origin, f.scope); err != nil {
				t.Fatal(err)
			}
			b1, h1 := f.proposal(t, zero, 1, "", decision.ActionConfirmed, true)
			e1, p1, err := appendProjectTopicLedgerV1(ctx, f.origin, f.topic, zero, b1, h1, f.scope, f.source)
			if err != nil {
				t.Fatal(err)
			}
			b2, h2 := f.proposal(t, p1.Head, 2, b1.CandidateID, decision.ActionConfirmed, true)
			e2, p2, err := decision.AppendProjectTopicV1(f.proof.Registration, f.topic, f.proof.Principal,
				[]decision.ProjectTopicEventV1{e1}, []decision.ProjectTopicSourceV1{f.sources[b1.CandidateID]},
				p1.Head, f.proof.Member, f.sources[b2.CandidateID])
			if err != nil {
				t.Fatal(err)
			}
			before := projectTopicTestSnapshotV1(t, f.origin.path)
			name := projectTopicEventNameV1(f.topic, e2.Seq)
			drifted := b2.CandidateID
			if mode == "prior" {
				drifted = b1.CandidateID
			}
			postWriteObserved := false
			source := func(ctx context.Context, binding decision.ProjectTopicReviewBindingV1, review decision.ProjectTopicHumanReviewV1) (decision.ProjectTopicSourceV1, error) {
				s, err := f.source(ctx, binding, review)
				if err != nil {
					return s, err
				}
				// O_EXCL creates the exact new event before the final replay.
				if _, statErr := f.origin.root.Lstat(name); statErr == nil && binding.CandidateID == drifted {
					postWriteObserved = true
					s.Evidence.Statuses = append([]decision.EvidenceStatus(nil), s.Evidence.Statuses...)
					s.Evidence.Statuses[0].Digest = strings.Repeat("b", 64)
				}
				return s, nil
			}
			got, projection, err := appendProjectTopicLedgerV1(ctx, f.origin, f.topic, p1.Head, b2, h2, f.scope, source)
			if err == nil || got != (decision.ProjectTopicEventV1{}) || projection != (decision.ProjectTopicProjectionV1{}) || !postWriteObserved {
				t.Fatalf("post-fsync source drift not reported as consumed HOLD: err=%v observed=%v", err, postWriteObserved)
			}
			saved, err := os.ReadFile(filepath.Join(f.origin.path, name))
			if err != nil {
				t.Fatal("consumed event removed", err)
			}
			want, err := canonicaljson.Marshal(e2)
			if err != nil || !bytes.Equal(saved, want) {
				t.Fatal("consumed event changed", err)
			}
			after := projectTopicTestSnapshotV1(t, f.origin.path)
			for path, value := range before {
				if path != f.origin.path && after[path] != value {
					t.Fatal("existing prior file changed")
				}
			}
			if _, _, err := appendProjectTopicLedgerV1(ctx, f.origin, f.topic, p1.Head, b2, h2, f.scope, f.source); err == nil {
				t.Fatal("previous head replayed after consumed HOLD")
			}
			// Restoring only the synthetic independent source permits a historical read
			// at the exact committed head; this does not authorize a retry.
			cold, err := readProjectTopicLedgerV1(ctx, f.origin, f.topic, p2.Head, f.scope, f.source)
			if err != nil || cold != p2 {
				t.Fatal("consumed event cannot be recovered by exact cold read", err)
			}
		})
	}
}

func TestProjectTopicLedgerV1PrivateReceiptsAndEarlySourceFence(t *testing.T) {
	for _, mode := range []string{"registration hardlink", "event hardlink", "oversized event", "foreign member", "wrong actor", "invalid digest", "candidate id"} {
		t.Run(mode, func(t *testing.T) {
			f := newProjectTopicTestFixtureV1(t)
			ctx := t.Context()
			z := decision.ProjectTopicHeadV1{}
			if err := initializeProjectTopicLedgerV1(ctx, f.origin, f.scope); err != nil {
				t.Fatal(err)
			}
			b, h := f.proposal(t, z, 1, "", decision.ActionConfirmed, true)
			event, p, err := appendProjectTopicLedgerV1(ctx, f.origin, f.topic, z, b, h, f.scope, f.source)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(f.origin.path, projectTopicEventNameV1(f.topic, 1))
			switch mode {
			case "registration hardlink":
				if err := os.Link(filepath.Join(f.origin.path, projectTopicRegistrationNameV1(f.proof.Registration)), filepath.Join(t.TempDir(), "alias")); err != nil {
					t.Fatal(err)
				}
			case "event hardlink":
				if err := os.Link(path, filepath.Join(t.TempDir(), "alias")); err != nil {
					t.Fatal(err)
				}
			case "oversized event":
				if err := os.WriteFile(path, []byte(strings.Repeat(" ", projectTopicReceiptLimitV1+1)), 0600); err != nil {
					t.Fatal(err)
				}
			default:
				switch mode {
				case "foreign member":
					event.Binding.Member.StateScopeID = projectTopicTestDigestV1("9")
				case "wrong actor":
					event.Review.ActorID = "principal_" + strings.Repeat("9", 64)
				case "invalid digest":
					event.Binding.EvidenceDigest = "not-a-digest"
				case "candidate id":
					event.Binding.CandidateID = "foreign-path"
				}
				// Recompute the structural digests so admission must reject the
				// malformed scope/identifier rather than relying on hash mismatch.
				event.Binding.Digest = ""
				event.Binding.Digest, err = canonicaljson.Fingerprint("yifold-project-topic-review-v1", event.Binding)
				if err != nil {
					t.Fatal(err)
				}
				event.Review.BindingDigest = event.Binding.Digest
				event.Hash = ""
				event.Hash, err = canonicaljson.Fingerprint("yifold-project-topic-event-v1", event)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := canonicaljson.Marshal(event)
				if err != nil || os.WriteFile(path, raw, 0600) != nil {
					t.Fatal("fixture mutation failed", err)
				}
				p.Head.Hash = event.Hash
			}
			before := projectTopicTestSnapshotV1(t, f.origin.path)
			calls := 0
			source := func(ctx context.Context, b decision.ProjectTopicReviewBindingV1, h decision.ProjectTopicHumanReviewV1) (decision.ProjectTopicSourceV1, error) {
				calls++
				return f.source(ctx, b, h)
			}
			if _, err := readProjectTopicLedgerV1(ctx, f.origin, f.topic, p.Head, f.scope, source); err == nil || calls != 0 {
				t.Fatalf("invalid private receipt/source coordinate reached resolver: err=%v calls=%d", err, calls)
			}
			if !reflect.DeepEqual(before, projectTopicTestSnapshotV1(t, f.origin.path)) {
				t.Fatal("rejected read altered ledger")
			}
		})
	}
}
