package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func nativePersonalStorageSeed(t *testing.T, state, role string) (PersonalScope, personalFile) {
	t.Helper()
	for _, r := range assistant.Roles() {
		if r.ID != role {
			continue
		}
		d, e := config.ResolveAssistantDefinition(r)
		if e != nil {
			t.Fatal(e)
		}
		scope := PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityMemory}
		_, seed, e := scope.locate()
		if e != nil {
			t.Fatal(e)
		}
		return scope, seed
	}
	t.Fatal("unknown fixture role")
	return PersonalScope{}, personalFile{}
}

func nativePersonalStorageAdd(text string) func(*personalFile, time.Time) (PersonalRecord, error) {
	return func(f *personalFile, now time.Time) (PersonalRecord, error) {
		_, r, e := personal.Add(nil, contract.CapabilityMemory, PersonalEntry{Kind: "intent", Text: text}, time.Hour, now)
		if e != nil {
			return PersonalRecord{}, e
		}
		f.Records = append(f.Records, r)
		return r, nil
	}
}

func TestNativePersonalStorageCASAndCLISharedLock(t *testing.T) {
	state := filepath.Join(t.TempDir(), "initially-missing")
	explorer, seed := nativePersonalStorageSeed(t, state, "explorer")
	_, organizerSeed := nativePersonalStorageSeed(t, state, "organizer")
	initial, digest, e := readNativePersonalFile(state, seed)
	if e != nil || digest == "" || len(initial.Records) != 0 || initial.Digest != "" {
		t.Fatal(initial, e)
	}
	_, otherDigest, e := readNativePersonalFile(state, organizerSeed)
	if e != nil || digest == otherDigest {
		t.Fatal("role CAS not isolated", e)
	}
	if _, e = os.Lstat(state); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("preview created state", e)
	}
	if _, _, _, e = withNativePersonalMutation(state, organizerSeed, digest, nativePersonalStorageAdd("cross-role")); e == nil {
		t.Fatal("cross-role CAS accepted")
	}
	if _, e = os.Lstat(state); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("rejected CAS created state", e)
	}
	// Twelve competing independent callers with the original CAS; one write.
	var winners atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if f, r, d, e := withNativePersonalMutation(state, seed, digest, nativePersonalStorageAdd("same simultaneous fixture")); e == nil {
				if len(f.Records) != 1 || f.Records[0].ID != r.ID || d == digest {
					t.Error("incorrect winning receipt")
				}
				winners.Add(1)
			}
		}()
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatal("winner count", winners.Load())
	}
	file, firstDigest, e := readNativePersonalFile(state, seed)
	if e != nil || len(file.Records) != 1 || file.Revision == "" || firstDigest == digest {
		t.Fatal(file, e)
	}
	first := file.Records[0]
	o, d, e := readNativePersonalFile(state, organizerSeed)
	if e != nil || len(o.Records) != 0 || d != otherDigest {
		t.Fatal("other role changed", o, e)
	}
	root, e := assistantRoot(state)
	if e != nil {
		t.Fatal(e)
	}
	// Actual legacy lock on the same inode must block the native writer.
	lease, e := lock.Acquire(filepath.Join(root, seed.name()+".lock"))
	if e != nil {
		t.Fatal(e)
	}
	_, _, _, e = withNativePersonalMutation(state, seed, firstDigest, nativePersonalStorageAdd("held"))
	releaseErr := lease.Release()
	if e == nil || releaseErr != nil {
		t.Fatal("native did not respect legacy lock", e, releaseErr)
	}
	// A real ordinary CLI-style update invalidates the native CAS.
	legacy, e := explorer.Add(PersonalEntry{Kind: "constraint", Text: "legacy fixture"}, time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = withNativePersonalMutation(state, seed, firstDigest, nativePersonalStorageAdd("old CAS")); e == nil {
		t.Fatal("legacy update did not invalidate old CAS")
	}
	f, latest, e := readNativePersonalFile(state, seed)
	if e != nil || len(f.Records) != 2 || f.Records[0].ID != first.ID || f.Records[1].ID != legacy.ID || latest == firstDigest {
		t.Fatal(f, e)
	}
	// No arbitrary change/claimed receipt, even from a trusted private callback.
	before := followupStateSnapshot(t, state)
	if _, _, _, e = withNativePersonalMutation(state, seed, latest, func(p *personalFile, now time.Time) (PersonalRecord, error) {
		p.Records = nil
		return PersonalRecord{ID: first.ID, Category: contract.CapabilityMemory}, nil
	}); e == nil {
		t.Fatal("multiple removals accepted")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("rejected callback changed persistent file")
	}
}

func TestNativePersonalStorageExactTTLAndExpiredRetention(t *testing.T) {
	state := t.TempDir()
	scope, seed := nativePersonalStorageSeed(t, state, "organizer")
	expired, e := scope.Add(PersonalEntry{Kind: "intent", Text: "expired fixture"}, time.Nanosecond)
	if e != nil {
		t.Fatal(e)
	}
	// Use native add (not legacy Add, which intentionally prunes expired rows).
	_, base, e := readNativePersonalFile(state, seed)
	if e != nil {
		t.Fatal(e)
	}
	f, active, base, e := withNativePersonalMutation(state, seed, base, nativePersonalStorageAdd("active fixture"))
	if e != nil || len(f.Records) != 2 || f.Records[0].ID != expired.ID {
		t.Fatal(f, e)
	}
	newFile, corrected, latest, e := withNativePersonalMutation(state, seed, base, func(p *personalFile, now time.Time) (PersonalRecord, error) {
		entry := active.Entry
		entry.Text = "only corrected fixture"
		_, r, e := personal.Add(nil, contract.CapabilityMemory, entry, active.Expires.Sub(now), now)
		if e != nil {
			return PersonalRecord{}, e
		}
		r.Replaces = active.ID
		p.Records = []PersonalRecord{p.Records[0], r}
		return r, nil
	})
	if e != nil || len(newFile.Records) != 2 || newFile.Records[0].ID != expired.ID || corrected.Replaces != active.ID ||
		corrected.ID == active.ID || !corrected.Expires.Equal(*active.Expires) || latest == base {
		t.Fatal(newFile, corrected, e)
	}
	// A revision cannot be used to extend expiry or forge a claimed result.
	before := followupStateSnapshot(t, state)
	if _, _, _, e = withNativePersonalMutation(state, seed, latest, func(p *personalFile, now time.Time) (PersonalRecord, error) {
		entry := corrected.Entry
		entry.Text = "extended"
		_, r, e := personal.Add(nil, contract.CapabilityMemory, entry, time.Hour, now)
		if e != nil {
			return PersonalRecord{}, e
		}
		r.Replaces = corrected.ID
		p.Records = []PersonalRecord{p.Records[0], r}
		return r, nil
	}); e == nil {
		t.Fatal("TTL extension accepted")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("rejected extension changed state")
	}
	f, _, _, e = withNativePersonalMutation(state, seed, latest, func(p *personalFile, now time.Time) (PersonalRecord, error) {
		rows, r, e := personal.Close(p.Records, expired.ID, true, now)
		p.Records = rows
		return r, e
	})
	if e != nil || len(f.Records) != 1 || f.Records[0].ID != corrected.ID {
		t.Fatal(f, e)
	}
}

type nativePersonalStorageChildFixture struct{ State, Digest string }

func TestNativePersonalStorageProcessExitAfterWrite(t *testing.T) {
	if raw := os.Getenv("YIFOLD_NATIVE_PERSONAL_STORAGE_CHILD"); raw != "" {
		var fixture nativePersonalStorageChildFixture
		if json.Unmarshal([]byte(raw), &fixture) != nil {
			os.Exit(91)
		}
		_, seed := nativePersonalStorageSeed(t, fixture.State, "explorer")
		_, _, _, e := withNativePersonalMutation(fixture.State, seed, fixture.Digest, nativePersonalStorageAdd("child durable fixture"))
		if e != nil {
			os.Exit(92)
		}
		// Actual commit and lock release, but no caller response. No production hook.
		os.Exit(79)
	}
	state := filepath.Join(t.TempDir(), "child-empty-state")
	_, seed := nativePersonalStorageSeed(t, state, "explorer")
	_, base, e := readNativePersonalFile(state, seed)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(nativePersonalStorageChildFixture{State: state, Digest: base})
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativePersonalStorageProcessExitAfterWrite$")
	cmd.Env = append(os.Environ(), "YIFOLD_NATIVE_PERSONAL_STORAGE_CHILD="+string(raw))
	out, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 79 || ctx.Err() != nil {
		t.Fatalf("fixture child did not exit after commit: %v %s", e, out)
	}
	f, newDigest, e := readNativePersonalFile(state, seed)
	if e != nil || len(f.Records) != 1 || f.Records[0].Text != "child durable fixture" || newDigest == base {
		t.Fatal(f, e)
	}
	before := followupStateSnapshot(t, state)
	if _, _, _, e = withNativePersonalMutation(state, seed, base, nativePersonalStorageAdd("child durable fixture")); e == nil {
		t.Fatal("old acknowledgement replay accepted")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("replay changed state")
	}
}

func TestNativePersonalStorageWithdrawKeepsHistoricalReport(t *testing.T) {
	fixture := setupSelectedCourse(t)
	req := fixture.request()
	report, e := fixture.svc.RunDiscovery(t.Context(), req)
	if e != nil || report.Phase != "awaiting_choice" || report.Digest == "" || len(fixture.model.requests) != 2 {
		t.Fatal(report, e)
	}
	_, seed := nativePersonalStorageSeed(t, req.StateDir, "explorer")
	_, base, e := readNativePersonalFile(req.StateDir, seed)
	if e != nil {
		t.Fatal(e)
	}
	_, _, _, e = withNativePersonalMutation(req.StateDir, seed, base, func(f *personalFile, now time.Time) (PersonalRecord, error) {
		rows, r, e := personal.Close(f.Records, fixture.selection.CaseID, true, now)
		f.Records = rows
		return r, e
	})
	if e != nil {
		t.Fatal(e)
	}
	svc := Service{}
	historical, e := svc.DiscoveryHistory(t.Context(), req.StateDir, report.ID)
	if e != nil || !reflect.DeepEqual(historical, report) {
		t.Fatal("historical report changed", historical, e)
	}
	review, e := svc.ReviewDiscoveryReport(t.Context(), req.StateDir, report.ID)
	if e != nil || review.Eligibility != "stale" || review.ReportDigest != report.Digest {
		t.Fatal(review, e)
	}
	if _, e = svc.PreviewSelectedDiscovery(t.Context(), req.StateDir, req.Trial, fixture.selection); e == nil {
		t.Fatal("withdrawn case still selectable")
	}
	if _, e = svc.AdoptDiscovery(t.Context(), Adoption{ID: report.ID, StateDir: req.StateDir, Workspace: t.TempDir(), Pick: 1, Confirm: report.Digest}); e == nil {
		t.Fatal("historical report used as current authorization")
	}
	if len(fixture.model.requests) != 2 {
		t.Fatal("unexpected extra model fixture calls")
	}
}
