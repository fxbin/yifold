//go:build darwin || linux

package sqlite

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

func scopedGrantFixtureV1(t *testing.T, lifetime time.Duration) (string, contract.ScopedPermissionGrantV1, contract.ScopedPermissionConsumptionV1, contract.ScopedPermissionConsumptionV1, contract.ScopedPermissionRevocationV1) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	s1 := contract.ScopedPermissionSubjectV1{WorkspaceHash: dagMarkerDigestV1("1"), TaskID: "task_alpha", TaskRevision: 3, SessionID: "session_alpha", RunID: "run_alpha", Role: "worker", ConfigFingerprint: dagMarkerDigestV1("2"), ToolManifestDigest: dagMarkerDigestV1("3")}
	s2 := s1
	s2.WorkspaceHash = dagMarkerDigestV1("4")
	s2.TaskID = "task_beta"
	s2.SessionID = "session_beta"
	s2.RunID = "run_beta"
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionAutonomousV1, ScopeKind: "goal", ScopeID: "goal_original", ScopeRevision: 7, ScopeAnchorDigest: dagMarkerDigestV1("5"), IssuedAt: now.Add(-time.Second), ExpiresAt: now.Add(lifetime), Subjects: []contract.ScopedPermissionSubjectV1{s1, s2}, PatchRoots: []contract.ScopedPermissionPatchRootV1{{SubjectRunID: s1.RunID, Path: "src"}, {SubjectRunID: s2.RunID, Path: "tests"}}, Budget: contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 10, MaxSinglePatchBytes: 6}}
	digest, err := review.ReviewDigest()
	if err != nil {
		t.Fatal(err)
	}
	g := contract.ScopedPermissionGrantV1{Version: 1, GrantID: "grant_original", OwnerScopeDigest: dagMarkerDigestV1("6"), PrincipalDigest: dagMarkerDigestV1("7"), Review: review, ReviewDigest: digest, ConsentID: "consent_fixture_issue", ConsentProofDigest: dagMarkerDigestV1("8"), ApprovedAt: now}
	name, err := ScopedPermissionLedgerFilenameV1(g)
	if err != nil {
		t.Fatal(err)
	}
	a := contract.ScopedPermissionConsumptionV1{Subject: s1, TurnID: "turn_a", OperationID: "operation_a", AskSequence: 6, AskEventHash: dagMarkerDigestV1("9"), AttemptSequence: 7, AttemptEventHash: dagMarkerDigestV1("1"), OperationFingerprint: dagMarkerDigestV1("a"), ArgumentsDigest: dagMarkerDigestV1("b"), SourceProofDigest: dagMarkerDigestV1("c"), Tool: "apply_patch", PatchPaths: []string{"src/a.go"}, PatchBytes: 6}
	b := a
	b.Subject = s2
	b.TurnID = "turn_b"
	b.OperationID = "operation_b"
	b.AskEventHash = dagMarkerDigestV1("d")
	b.AttemptEventHash = dagMarkerDigestV1("2")
	b.PatchPaths = []string{"tests/b.go"}
	b.PatchBytes = 4
	r := contract.ScopedPermissionRevocationV1{PrincipalDigest: g.PrincipalDigest, ConsentID: "consent_fixture_revoke", ConsentProofDigest: dagMarkerDigestV1("e")}
	return filepath.Join(root, name), g, a, b, r
}

func TestScopedPermissionLedgerV1SharedCAS(t *testing.T) {
	ctx := t.Context()
	path, g, a, b, revoke := scopedGrantFixtureV1(t, time.Minute)
	pin, head, err := CreateScopedPermissionLedgerV1(ctx, path, g)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := ReadScopedPermissionLedgerV1(ctx, path, pin, g, head)
	if err != nil || len(empty.Events) != 0 || empty.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) {
		t.Fatal(empty, err)
	}
	// Same physical ledger, independent child subjects and independent connections.
	type result struct {
		c contract.ScopedPermissionConsumptionV1
		r ScopedPermissionLedgerReceiptV1
		e error
	}
	ch := make(chan result, 2)
	start := make(chan struct{})
	var wait sync.WaitGroup
	for _, c := range []contract.ScopedPermissionConsumptionV1{a, b} {
		wait.Add(1)
		go func(c contract.ScopedPermissionConsumptionV1) {
			defer wait.Done()
			<-start
			r, e := ConsumeScopedPermissionLedgerV1(ctx, path, pin, g, head, c)
			ch <- result{c, r, e}
		}(c)
	}
	close(start)
	wait.Wait()
	close(ch)
	wins := 0
	var first result
	var other contract.ScopedPermissionConsumptionV1
	for r := range ch {
		if r.r.Attempted.EventHash != "" && (r.e == nil && r.r.Confirmed || errors.Is(r.e, ErrScopedPermissionLedgerUnconfirmedV1)) {
			wins++
			first = r
		} else {
			other = r.c
		}
	}
	if wins != 1 {
		t.Fatalf("expected exactly one confirmed CAS, got %d", wins)
	}
	firstHead := contract.ScopedPermissionHeadV1{Sequence: first.r.Attempted.Sequence, Hash: first.r.Attempted.EventHash}
	if _, e := ReadScopedPermissionLedgerV1(ctx, path, pin, g, firstHead); e != nil {
		t.Fatal("committed first receipt unavailable", e)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	if _, e := ConsumeScopedPermissionLedgerV1(ctx, path, pin, g, firstHead, first.c); e == nil {
		t.Fatal("replayed Ask consumed")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("replay mutated ledger")
	}
	forged := other
	forged.AttemptEventHash = first.c.AttemptEventHash
	if _, e := ConsumeScopedPermissionLedgerV1(ctx, path, pin, g, firstHead, forged); e == nil {
		t.Fatal("duplicate attempt anchor under other child accepted")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("duplicate attempt rejection mutated ledger")
	}
	next, e := ConsumeScopedPermissionLedgerV1(ctx, path, pin, g, firstHead, other)
	if e != nil || !next.Confirmed {
		t.Fatal(next, e)
	}
	read, e := ReadScopedPermissionLedgerV1(ctx, path, pin, g, next.Head)
	if e != nil || read.Snapshot.Usage.ConsumedActions != 2 || read.Snapshot.Usage.ConsumedPatchBytes != 10 {
		t.Fatal(read, e)
	}
	if _, e = ConsumeScopedPermissionLedgerV1(ctx, path, pin, g, next.Head, a); e == nil {
		t.Fatal("exhausted budget accepted")
	}
	revoked, e := RevokeScopedPermissionLedgerV1(ctx, path, pin, g, next.Head, revoke)
	if e != nil || !revoked.Confirmed {
		t.Fatal(revoked, e)
	}
	r, e := ReadScopedPermissionLedgerV1(ctx, path, pin, g, revoked.Head)
	if e != nil || !r.Snapshot.Usage.Revoked || r.Snapshot.Usage.ConsumedPatchBytes != 10 {
		t.Fatal(r, e)
	}
	before = coldWorkflowSnapshotV1(t, filepath.Dir(path))
	if _, e = ConsumeScopedPermissionLedgerV1(ctx, path, pin, g, revoked.Head, a); e == nil {
		t.Fatal("revoked permission consumed")
	}
	if _, e = ReadScopedPermissionLedgerV1(ctx, path, pin, g, next.Head); e == nil {
		t.Fatal("accepted old head")
	}
	newGrant := g
	newGrant.GrantID = "grant_alternate"
	name, e := ScopedPermissionLedgerFilenameV1(newGrant)
	if e != nil || name != filepath.Base(path) {
		t.Fatal("grant ID minted alternate ledger", name, e)
	}
	if _, _, e = CreateScopedPermissionLedgerV1(ctx, path, newGrant); e == nil {
		t.Fatal("reissued consumed ledger")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("revoke/stale/reissue rejection mutated ledger")
	}
}

func TestScopedPermissionLedgerV1InvalidAndCold(t *testing.T) {
	for _, name := range []string{"foreign owner", "wrong original pin", "foreign subject", "wrong task revision", "wrong config", "wrong tool manifest", "outside paths", "wrong tool", "zero bytes", "over bytes", "wrong ask hash", "wrong attempt hash", "wrong attempt seq", "same attempt ask hash", "wrong source proof", "foreign revoker", "fake head", "trigger", "corrupt row", "sidecar", "suffix deletion", "clone inode"} {
		t.Run(name, func(t *testing.T) {
			path, g, a, _, revoke := scopedGrantFixtureV1(t, time.Minute)
			ctx := t.Context()
			pin, head, e := CreateScopedPermissionLedgerV1(ctx, path, g)
			if e != nil {
				t.Fatal(e)
			}
			switch name {
			case "foreign owner":
				g.OwnerScopeDigest = dagMarkerDigestV1("f")
			case "wrong original pin":
				pin.Inode++
			case "foreign subject":
				a.Subject.RunID = "foreign_run"
			case "wrong task revision":
				a.Subject.TaskRevision++
			case "wrong config":
				a.Subject.ConfigFingerprint = dagMarkerDigestV1("f")
			case "wrong tool manifest":
				a.Subject.ToolManifestDigest = dagMarkerDigestV1("f")
			case "outside paths":
				a.PatchPaths = []string{"tests/no.go"}
			case "wrong tool":
				a.Tool = "git_commit"
			case "zero bytes":
				a.PatchBytes = 0
			case "over bytes":
				a.PatchBytes = 7
			case "wrong ask hash":
				a.AskEventHash = "invalid"
			case "wrong attempt hash":
				a.AttemptEventHash = "invalid"
			case "wrong attempt seq":
				a.AttemptSequence++
			case "same attempt ask hash":
				a.AttemptEventHash = a.AskEventHash
			case "wrong source proof":
				a.SourceProofDigest = "invalid"
			case "foreign revoker":
				revoke.PrincipalDigest = dagMarkerDigestV1("f")
			case "fake head":
				head.Hash = dagMarkerDigestV1("f")
			case "trigger":
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `CREATE TRIGGER bad AFTER INSERT ON scoped_permission_event_v1 BEGIN SELECT 1; END`)
			case "corrupt row":
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `UPDATE scoped_permission_grant_v1 SET digest=?`, dagMarkerDigestV1("f"))
			case "sidecar":
				if e = os.WriteFile(path+"-wal", []byte("hot"), 0600); e != nil {
					t.Fatal(e)
				}
			case "suffix deletion":
				r, e := ConsumeScopedPermissionLedgerV1(ctx, path, pin, g, head, a)
				if e != nil {
					t.Fatal(e)
				}
				head = r.Head
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `DELETE FROM scoped_permission_event_v1`)
			case "clone inode":
				raw, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(path, path+".old"); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, raw, 0600); e != nil {
					t.Fatal(e)
				}
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			if name == "foreign revoker" {
				if _, e = RevokeScopedPermissionLedgerV1(ctx, path, pin, g, head, revoke); e == nil {
					t.Fatal("invalid revocation")
				}
			} else {
				if _, e = ConsumeScopedPermissionLedgerV1(ctx, path, pin, g, head, a); e == nil {
					t.Fatal("invalid consume")
				}
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("rejected request changed ledger")
			}
		})
	}
}

func TestScopedPermissionLedgerV1ExpiryAndMissing(t *testing.T) {
	path, g, a, _, r := scopedGrantFixtureV1(t, 4*time.Second)
	ctx := t.Context()
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	if _, e := ReadScopedPermissionLedgerV1(ctx, path, ScopedPermissionLedgerPinV1{}, g, contract.ScopedPermissionHeadV1{Hash: dagMarkerDigestV1("f")}); e == nil {
		t.Fatal("missing ledger read")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("cold missing initialized state")
	}
	pin, head, e := CreateScopedPermissionLedgerV1(ctx, path, g)
	if e != nil {
		t.Fatal(e)
	}
	time.Sleep(time.Until(g.Review.ExpiresAt) + 20*time.Millisecond)
	before = coldWorkflowSnapshotV1(t, filepath.Dir(path))
	if _, e = ConsumeScopedPermissionLedgerV1(context.Background(), path, pin, g, head, a); e == nil {
		t.Fatal("expired grant consumed")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("expired check mutated ledger")
	}
	rev, e := RevokeScopedPermissionLedgerV1(ctx, path, pin, g, head, r)
	if e != nil || !rev.Confirmed {
		t.Fatal(rev, e)
	}
	if _, _, e = CreateScopedPermissionLedgerV1(ctx, path, g); e == nil || !errors.Is(e, contract.ErrScopedPermissionV1) && !strings.Contains(e.Error(), "exist") {
		t.Fatal("expired reissue", e)
	}
}

func TestScopedPermissionLedgerV1ConsumedUnknownNoRefund(t *testing.T) {
	path, g, a, b, _ := scopedGrantFixtureV1(t, time.Minute)
	ctx := t.Context()
	pin, head, e := CreateScopedPermissionLedgerV1(ctx, path, g)
	if e != nil {
		t.Fatal(e)
	}
	out, e := appendScopedPermissionLedgerWithObservationV1(ctx, path, pin, g, head, &a, nil, func() error { return errors.New("synthetic lost confirmation after committed append") })
	if !errors.Is(e, ErrScopedPermissionLedgerUnconfirmedV1) || out.Confirmed || out.Attempted.EventHash == "" {
		t.Fatal(out, e)
	}
	current := contract.ScopedPermissionHeadV1{Sequence: out.Attempted.Sequence, Hash: out.Attempted.EventHash}
	read, e := ReadScopedPermissionLedgerV1(ctx, path, pin, g, current)
	if e != nil || read.Snapshot.Usage.ConsumedActions != 1 || read.Snapshot.Usage.ConsumedPatchBytes != 6 || len(read.Events) != 1 || read.Events[0].Consumption == nil || read.Events[0].Consumption.AskEventHash != a.AskEventHash || read.Events[0].Consumption.AttemptEventHash != a.AttemptEventHash || read.Events[0].Consumption.AttemptSequence != a.AttemptSequence {
		t.Fatal(read, e)
	}
	if _, e = ConsumeScopedPermissionLedgerV1(ctx, path, pin, g, head, a); e == nil {
		t.Fatal("unknown original head retry")
	}
	if _, e = ConsumeScopedPermissionLedgerV1(ctx, path, pin, g, current, a); e == nil {
		t.Fatal("unknown consumed Ask refund/retry")
	}
	next, e := ConsumeScopedPermissionLedgerV1(ctx, path, pin, g, current, b)
	if e != nil || !next.Confirmed {
		t.Fatal(next, e)
	}
	final, e := ReadScopedPermissionLedgerV1(ctx, path, pin, g, next.Head)
	if e != nil || final.Snapshot.Usage.ConsumedPatchBytes != 10 {
		t.Fatal(final, e)
	}
}
