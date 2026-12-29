//go:build darwin || linux

package sqlite

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type b378Fixture struct {
	path, ledger string
	pin          GoalDAGParentCapacityPinV1
	row          task.Task
	grant        contract.ScopedPermissionGrantV1
	lp           workflowsqlite.ScopedPermissionLedgerPinV1
	h            contract.ScopedPermissionHeadV1
	ledgerBytes  []byte
	ledgerFile   os.FileInfo
}

func b378New(t *testing.T, ttl time.Duration) *b378Fixture {
	t.Helper()
	path, pin, parent, policy, _ := b347FourOriginal(t)
	row := b373Claimed(t, pin, parent, policy)
	at := time.Now().UTC()
	g := b373SyntheticGrant(t, row, at, at, at.Add(ttl))
	// Same existing native App owner/principal derivations for the explicitly
	// synthetic original parent physical descriptor. No actual human consent.
	var e error
	g.OwnerScopeDigest, e = canonicaljson.Fingerprint("yifold-scoped-permission-local-owner-scope-v1", struct {
		Physical string
		UID      uint64
	}{row.GoalDAGParentAuthority.Mandate.Graph.ParentScopeDigest, uint64(os.Geteuid())})
	if e != nil {
		t.Fatal(e)
	}
	g.PrincipalDigest, e = canonicaljson.Fingerprint("yifold-scoped-permission-local-principal-v1", uint64(os.Geteuid()))
	if e != nil {
		t.Fatal(e)
	}
	intent := b373Issue(t, row, g, at)
	out, e := CommitGoalDAGNativeWindowScopeIssueIntentV2(t.Context(), pin, row, intent)
	if e != nil || !out.Confirmed {
		t.Fatal("actual factual issue", e)
	}
	name, e := workflowsqlite.ScopedPermissionLedgerFilenameV1(g)
	if e != nil {
		t.Fatal(e)
	}
	ledger := filepath.Join(filepath.Dir(path), name)
	if _, e = os.Lstat(ledger); !os.IsNotExist(e) {
		t.Fatal("original scope namespace not absent", e)
	}
	return &b378Fixture{path: path, ledger: ledger, pin: pin, row: out.Current, grant: g}
}
func (f *b378Fixture) createGenesis(t *testing.T) {
	t.Helper()
	v := b193View(t, f.row)
	if v.WindowScopeIssueV2 == nil || f.pin.live() != nil {
		t.Fatal("original parent pin/issue")
	}
	before, e := os.ReadFile(f.path)
	if e != nil {
		t.Fatal(e)
	}
	cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), f.pin, f.row.ID, f.row.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, f.row) {
		t.Fatal("original exact issue", e)
	}
	f.lp, f.h, e = workflowsqlite.CreateScopedPermissionLedgerV1(t.Context(), f.ledger, f.grant)
	if e != nil {
		t.Fatal("actual one synthetic B169 genesis", e)
	}
	if after, e := os.ReadFile(f.path); e != nil || !bytes.Equal(before, after) {
		t.Fatal("genesis changed parent")
	}
	f.ledgerBytes, e = os.ReadFile(f.ledger)
	if e != nil {
		t.Fatal(e)
	}
	f.ledgerFile, e = os.Lstat(f.ledger)
	if e != nil {
		t.Fatal(e)
	}
	if f.pin.live() != nil || !f.ledgerFile.Mode().IsRegular() || f.ledgerFile.Mode().Perm() != 0600 {
		t.Fatal("actual physical ledger identity")
	}
	dir, e := os.Lstat(filepath.Dir(f.ledger))
	if e != nil || !os.SameFile(dir, f.pin.dir) {
		t.Fatal("not original physical directory")
	}
	ds, dok := dir.Sys().(*syscall.Stat_t)
	fs, fok := f.ledgerFile.Sys().(*syscall.Stat_t)
	if !dok || !fok || uint64(ds.Dev) != f.lp.DirectoryDevice || uint64(ds.Ino) != f.lp.DirectoryInode || uint64(fs.Dev) != f.lp.Device || uint64(fs.Ino) != f.lp.Inode || uint64(fs.Uid) != uint64(os.Geteuid()) || fs.Nlink != 1 || f.lp.ScopeKey != v.WindowScopeIssueV2.Issue.ScopeKey || f.lp.GrantDigest != v.WindowScopeIssueV2.Issue.GrantDigest {
		t.Fatal("original physical ledger pin")
	}
	f.checkGenesis(t)
}
func (f *b378Fixture) checkGenesis(t *testing.T) {
	t.Helper()
	read, e := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), f.ledger, f.lp, f.grant, f.h)
	if e != nil || len(read.Events) != 0 || read.Snapshot.Head != f.h || read.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) || !reflect.DeepEqual(read.Grant, f.grant) {
		t.Fatal("actual exact zero genesis", e)
	}
	data, e := os.ReadFile(f.ledger)
	st, se := os.Lstat(f.ledger)
	if e != nil || se != nil || !bytes.Equal(data, f.ledgerBytes) || !os.SameFile(st, f.ledgerFile) || st.Mode() != f.ledgerFile.Mode() || !st.ModTime().Equal(f.ledgerFile.ModTime()) {
		t.Fatal("original ledger mutated")
	}
	for _, p := range []string{f.ledger, f.path} {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, e := os.Lstat(p + suffix); !os.IsNotExist(e) {
				t.Fatal("left sidecar")
			}
		}
	}
}
func (f *b378Fixture) candidate(t *testing.T) task.Task {
	t.Helper()
	v := b193View(t, f.row)
	pin := task.GoalDAGParentScopedPermissionPinV1{Device: f.lp.Device, Inode: f.lp.Inode, DirectoryDevice: f.lp.DirectoryDevice, DirectoryInode: f.lp.DirectoryInode, ScopeKey: f.lp.ScopeKey, GrantDigest: f.lp.GrantDigest}
	at := time.Now().UTC()
	b, e := task.PreviewGoalDAGNativeWindowScopeBindV2(f.row, v.HeadDigest, pin, f.h, at)
	if e != nil {
		t.Fatal(e)
	}
	next, e := task.BindGoalDAGNativeWindowScopeGenesisV2(f.row, v.HeadDigest, b, at)
	if e != nil {
		t.Fatal(e)
	}
	return next
}
func TestB378ActualGenesisAndNativeBindOnly(t *testing.T) {
	f := b378New(t, 2*time.Minute)
	f.createGenesis(t)
	next := f.candidate(t)
	before, e := os.ReadFile(f.path)
	if e != nil {
		t.Fatal(e)
	}
	for _, op := range []func() error{
		func() error { _, e := CommitGoalDAGParentCapacityV1(t.Context(), f.pin, f.row, next); return e },
		func() error {
			_, e := CommitGoalDAGNativeWindowScopeIssueIntentV2(t.Context(), f.pin, f.row, next)
			return e
		},
	} {
		if op() == nil {
			t.Fatal("old CAS adopted bind")
		}
	}
	if after, e := os.ReadFile(f.path); e != nil || !bytes.Equal(before, after) {
		t.Fatal("old denial mutated parent")
	}
	f.checkGenesis(t)
	out, e := CommitGoalDAGNativeWindowScopeBindV2(t.Context(), f.pin, f.row, next)
	if e != nil || !out.Confirmed || !reflect.DeepEqual(out.Current, next) {
		t.Fatal("actual native bind CAS", e)
	}
	v := b193View(t, next)
	prev := b193View(t, f.row)
	if v.Sequence != 6 || v.WindowScopeBindV2 == nil || v.WindowScopeBindV2.EventHash != v.HeadDigest || v.WindowScopeBindV2.Bind.GenesisHead != f.h || v.WindowScopeBindV2.Bind.ScopeKey != f.lp.ScopeKey || v.ActiveSlots != prev.ActiveSlots || v.ClaimedModelRequests != prev.ClaimedModelRequests || !reflect.DeepEqual(v.WindowClaimsV2, prev.WindowClaimsV2) || v.NativeScope != nil || v.SharedOutput != nil || !v.ReviewOnly {
		t.Fatal("factual genesis bind view")
	}
	cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), f.pin, next.ID, next.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, next) {
		t.Fatal("original exact cold native bind", e)
	}
	after, e := os.ReadFile(f.path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = CommitGoalDAGNativeWindowScopeBindV2(t.Context(), f.pin, f.row, next); e == nil {
		t.Fatal("bind replay")
	}
	if current, e := os.ReadFile(f.path); e != nil || !bytes.Equal(current, after) {
		t.Fatal("bind replay mutated")
	}
	f.checkGenesis(t)
	entries, e := os.ReadDir(filepath.Dir(f.path))
	if e != nil || len(entries) != 2 {
		t.Fatal("unexpected child/extra ledger")
	}
	t.Log("actual one original B169 genesis seq0; native parent issue5→6 factual bind, zero ledger usage, no actual consent or effect")
}
func TestB378ActualOriginalNamespaceNoRefillOrAutoAdopt(t *testing.T) {
	f := b378New(t, 2*time.Minute)
	f.createGenesis(t)
	before, e := os.ReadFile(f.path)
	if e != nil {
		t.Fatal(e)
	}
	// Simulated stop after confirmed creation, no bind attempted. New grant ID
	// on original owner+Goal key cannot create a fresh allowance.
	changed := f.grant
	changed.GrantID = domain.NewID("grant")
	changed.ConsentID = domain.NewID("consent")
	key, e := changed.ScopeKey()
	if e != nil || key != f.lp.ScopeKey {
		t.Fatal("original stable scope key", e)
	}
	name, e := workflowsqlite.ScopedPermissionLedgerFilenameV1(changed)
	if e != nil || filepath.Join(filepath.Dir(f.path), name) != f.ledger {
		t.Fatal("namespace changed")
	}
	if _, _, e = workflowsqlite.CreateScopedPermissionLedgerV1(t.Context(), f.ledger, changed); e == nil {
		t.Fatal("original existing namespace refilled")
	}
	if after, e := os.ReadFile(f.path); e != nil || !bytes.Equal(before, after) {
		t.Fatal("stop/new grant altered parent")
	}
	cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), f.pin, f.row.ID, f.row.Revision, b193View(t, f.row).HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, f.row) || b193View(t, cold).WindowScopeBindV2 != nil {
		t.Fatal("genesis silently adopted", e)
	}
	f.checkGenesis(t)
}
func TestB378ActualBindUnknownAndExpiry(t *testing.T) {
	t.Run("lost ack exact original binding retained", func(t *testing.T) {
		f := b378New(t, 2*time.Minute)
		f.createGenesis(t)
		next := f.candidate(t)
		out, e := commitGoalDAGNativeWindowScopeBindObservedV2(t.Context(), f.pin, f.row, next, func() error { return errors.New("synthetic lost ack") })
		if !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != next.Revision {
			t.Fatal("unknown bind", e)
		}
		cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), f.pin, next.ID, next.Revision, out.AttemptedHead)
		if e != nil || !reflect.DeepEqual(cold, next) {
			t.Fatal("historical original bind unavailable", e)
		}
		b, e := os.ReadFile(f.path)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = CommitGoalDAGNativeWindowScopeBindV2(t.Context(), f.pin, f.row, next); e == nil {
			t.Fatal("unknown replay")
		}
		if a, e := os.ReadFile(f.path); e != nil || !bytes.Equal(a, b) {
			t.Fatal("unknown replay mutation")
		}
		f.checkGenesis(t)
	})
	t.Run("expiry before binding no adoption", func(t *testing.T) {
		f := b378New(t, 25*time.Second)
		f.createGenesis(t)
		next := f.candidate(t)
		b, e := os.ReadFile(f.path)
		if e != nil {
			t.Fatal(e)
		}
		if d := time.Until(f.grant.Review.ExpiresAt); d > 0 {
			time.Sleep(d + 20*time.Millisecond)
		}
		out, e := CommitGoalDAGNativeWindowScopeBindV2(t.Context(), f.pin, f.row, next)
		if a, re := os.ReadFile(f.path); e == nil || out.Confirmed || out.AttemptedRevision != 0 || re != nil || !bytes.Equal(a, b) {
			t.Fatal("expired bind admitted or changed original")
		}
		f.checkGenesis(t)
	})
}

func TestB378ActualBindPostCommitExpiry(t *testing.T) {
	f := b378New(t, 45*time.Second)
	f.createGenesis(t)
	next := f.candidate(t)
	expected := b193View(t, next).HeadDigest
	called, coldExact, ledgerExact := false, false, false
	var entered time.Time
	out, e := commitGoalDAGNativeWindowScopeBindObservedV2(t.Context(), f.pin, f.row, next, func() error {
		called = true
		entered = time.Now().UTC()
		if !entered.Before(f.grant.Review.ExpiresAt) {
			return errors.New("fixture expired before callback")
		}
		cold, ce := ReadColdGoalDAGParentCapacityV1(t.Context(), f.pin, next.ID, next.Revision, expected)
		coldExact = ce == nil && reflect.DeepEqual(cold, next)
		read, le := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), f.ledger, f.lp, f.grant, f.h)
		raw, re := os.ReadFile(f.ledger)
		ledgerExact = le == nil && re == nil && len(read.Events) == 0 && read.Snapshot.Head == f.h && read.Snapshot.Usage == (contract.ScopedPermissionUsageV1{}) && bytes.Equal(raw, f.ledgerBytes)
		if !coldExact || !ledgerExact {
			return errors.New("actual original parent/ledger cold proof unavailable")
		}
		t.Logf("actual bind postcommit callback elapsed=%s TTL=45s, exact parent6 and ledger0", entered.Sub(f.grant.Review.IssuedAt))
		if d := time.Until(f.grant.Review.ExpiresAt); d > 0 {
			time.Sleep(d + 20*time.Millisecond)
		}
		return nil
	})
	now := time.Now().UTC()
	if !called || !coldExact || !ledgerExact || !entered.Before(f.grant.Review.ExpiresAt) || now.Before(f.grant.Review.ExpiresAt) || !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != next.Revision || out.AttemptedHead != expected {
		t.Fatalf("actual postcommit bind expiry not observed called=%t parentExact=%t ledgerExact=%t elapsed=%s attemptedRevision=%d confirmed=%t err=%v", called, coldExact, ledgerExact, now.Sub(f.grant.Review.IssuedAt), out.AttemptedRevision, out.Confirmed, e)
	}
	cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), f.pin, next.ID, next.Revision, out.AttemptedHead)
	if e != nil || !reflect.DeepEqual(cold, next) {
		t.Fatal("historical bind missing", e)
	}
	before, e := os.ReadFile(f.path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = CommitGoalDAGNativeWindowScopeBindV2(t.Context(), f.pin, f.row, next); e == nil {
		t.Fatal("expired bind replay")
	}
	if after, e := os.ReadFile(f.path); e != nil || !bytes.Equal(before, after) {
		t.Fatal("expired replay changed parent")
	}
	f.checkGenesis(t)
	t.Logf("actual bind postcommit TTL crossed elapsed=%s; exact original binding retained unconfirmed, same ledger0", now.Sub(f.grant.Review.IssuedAt))
}
