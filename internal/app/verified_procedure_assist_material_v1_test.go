//go:build darwin || linux

package app

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type b262Native struct {
	svc      Service
	scope    TaskScope
	c        *verifiedProcedurePreparedSelectionV1
	pins     *verifiedProcedureSourcePinsV1
	held     *lock.Lock
	actual   task.Task
	postTask os.FileInfo
	reviewed verifiedProcedurePreparedReceiptV1
	material []byte
}

func b262NativeFixture(t *testing.T) b262Native {
	t.Helper()
	svc, scope, c, prepared := b254Prepare(t)
	if !c.used.CompareAndSwap(false, true) {
		t.Fatal("fixture selection already consumed")
	}
	h := c.source.Scope.WorkspaceHash
	held, e := lock.AcquireExistingPinned(workspaceLockPath(scope.StateDir, h), c.lockPin)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = held.Release() })
	var pins *verifiedProcedureSourcePinsV1
	receipt, material, e := svc.readVerifiedProcedurePreparedHeldV1(t.Context(), c, held, nil, &pins)
	if e != nil || pins == nil {
		t.Fatal("actual prior read proof", e)
	}
	t.Cleanup(pins.close)
	tpath := scope.databasePath(h)
	tpin, e := experienceColdFileV1(tpath)
	if e != nil {
		t.Fatal(e)
	}
	row := prepared.Task
	r := task.VerifiedProcedurePreparedReviewV1{Version: receipt.Version, ReviewOnly: receipt.ReviewOnly, TaskID: receipt.TaskID, OriginalRevision: receipt.OriginalRevision, PreparedRevision: receipt.PreparedRevision, WorkflowID: string(receipt.WorkflowID), PreparedTaskDigest: receipt.PreparedTaskDigest, PreparedBindingDigest: receipt.PreparedBindingDigest, PlanDigest: receipt.PlanDigest, ReferenceDigest: receipt.ReferenceDigest, ProcedureDigest: receipt.ProcedureDigest, ChoiceArtifactDigest: receipt.ChoiceArtifactDigest, MaterialSHA256: receipt.MaterialSHA256, MaterialBytes: receipt.MaterialBytes, Digest: receipt.Digest}
	now := time.Now().UTC()
	intent := task.VerifiedProcedureAssistIntentV1{Version: 1, Receipt: r, PreparedUpdatedAt: row.UpdatedAt, SelectedAt: now, ExpiresAt: now.Add(time.Minute), ScopeDigest: c.reference.ScopeDigest}
	if e = row.ReserveVerifiedProcedureAssistV1(intent); e != nil {
		t.Fatal(e)
	}
	result, e := tasksqlite.CommitVerifiedProcedureAssistSelectionV1(t.Context(), tpath, tpin, row)
	if e != nil || !result.Confirmed {
		t.Fatal("native selection CAS", e)
	}
	actual := result.Current
	postTask, e := experienceColdFileV1(tpath)
	if e != nil || !pins.current(t.Context(), held, postTask) {
		t.Fatal("post Task physical source proof", e)
	}
	return b262Native{svc: svc, scope: scope, c: c, pins: pins, held: held, actual: actual, postTask: postTask, reviewed: receipt, material: []byte(material)}
}
func (f b262Native) path() string {
	name := strings.TrimPrefix(f.reviewed.MaterialSHA256, "sha256:")
	return filepath.Join(manifestArtifactRoot(f.scope.StateDir, f.actual.WorkspaceHash), "sha256", name[:2], name)
}
func (f b262Native) publish(t *testing.T) (*verifiedProcedureAssistMaterialV1, error) {
	return f.svc.publishVerifiedProcedureAssistMaterialV1(t.Context(), f.c, f.pins, f.held, f.actual, f.postTask, f.reviewed, f.material)
}
func (f b262Native) prefix(t *testing.T) string {
	t.Helper()
	dir := filepath.Dir(f.path())
	if e := os.Mkdir(dir, 0700); e != nil && !errors.Is(e, os.ErrExist) {
		t.Fatal(e)
	}
	return dir
}
func (f b262Native) noWorkflowOrTaskMutation(t *testing.T, before []byte) {
	t.Helper()
	wpath := workflowDBPath(f.scope.StateDir, f.actual.WorkspaceHash)
	after, e := os.ReadFile(wpath)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("material publication changed Workflow DB", e)
	}
	row, a, e := tasksqlite.ReadColdTask(t.Context(), f.scope.databasePath(f.actual.WorkspaceHash), f.actual.ID)
	if e != nil || len(a) != 0 || !reflect.DeepEqual(row, f.actual) {
		t.Fatal("material publication changed original reserved Task", e)
	}
}
func TestVerifiedProcedureAssistMaterialExactPublicationB262(t *testing.T) {
	f := b262NativeFixture(t)
	before, e := os.ReadFile(workflowDBPath(f.scope.StateDir, f.actual.WorkspaceHash))
	if e != nil {
		t.Fatal(e)
	}
	sourceDigest := f.pins.digest
	if _, e = os.Lstat(f.path()); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("fixture target already exists", e)
	}
	p, e := f.publish(t)
	if e != nil || p == nil || p.ref.SHA256 != f.reviewed.MaterialSHA256 || p.ref.Bytes != f.reviewed.MaterialBytes || p.ref.MediaType != "text/plain" || p.ref.TruncatedPreview != "" || !p.physicalCurrent(t.Context(), f.held) {
		t.Fatal("exact private material receipt", e)
	}
	raw, e := os.ReadFile(f.path())
	if e != nil || !bytes.Equal(raw, f.material) {
		t.Fatal("actual final bytes", e)
	}
	digest, e := f.pins.fingerprint(f.c.reference.ScopeDigest)
	if e != nil || digest != sourceDigest || f.pins.digest != sourceDigest {
		t.Fatal("material changed original frozen source digest", e)
	}
	matches, e := filepath.Glob(filepath.Join(filepath.Dir(f.path()), ".yi-procedure-*.tmp"))
	if e != nil || len(matches) != 0 {
		t.Fatal("known successful temp not removed", matches, e)
	}
	if _, e = f.publish(t); e == nil {
		t.Fatal("duplicate material mode admitted")
	}
	f.noWorkflowOrTaskMutation(t, before)
	p.close()
	if p.physicalCurrent(t.Context(), f.held) {
		t.Fatal("closed material owner still available")
	}
}
func TestVerifiedProcedureAssistMaterialExistingExactReadOnlyB262(t *testing.T) {
	f := b262NativeFixture(t)
	f.prefix(t)
	if e := os.WriteFile(f.path(), f.material, 0600); e != nil {
		t.Fatal(e)
	}
	pin, e := os.Lstat(f.path())
	if e != nil {
		t.Fatal(e)
	}
	stable := b262Files(t, f.scope.StateDir)
	p, e := f.publish(t)
	if e != nil || !p.physicalCurrent(t.Context(), f.held) {
		t.Fatal("exact existing material unavailable", e)
	}
	current, e := os.Lstat(f.path())
	if e != nil || !os.SameFile(pin, current) || !reflect.DeepEqual(stable, b262Files(t, f.scope.StateDir)) {
		t.Fatal("existing exact material modified", e)
	}
}
func TestVerifiedProcedureAssistMaterialRejectsAliasAndDriftB262(t *testing.T) {
	for _, name := range []string{"prefix alias", "target alias", "hardlink", "wrong bytes", "wrong mode", "wrong receipt", "wrong material", "released lease"} {
		t.Run(name, func(t *testing.T) {
			f := b262NativeFixture(t)
			outside := t.TempDir()
			outsidePath := filepath.Join(outside, "material")
			if e := os.WriteFile(outsidePath, f.material, 0600); e != nil {
				t.Fatal(e)
			}
			switch name {
			case "prefix alias":
				dir := filepath.Dir(f.path())
				if _, e := os.Lstat(dir); e == nil {
					if e = os.Rename(dir, dir+".original"); e != nil {
						t.Fatal(e)
					}
				} else if !errors.Is(e, os.ErrNotExist) {
					t.Fatal(e)
				}
				if e := os.Symlink(outside, dir); e != nil {
					t.Fatal(e)
				}
			case "target alias":
				f.prefix(t)
				if e := os.Symlink(outsidePath, f.path()); e != nil {
					t.Fatal(e)
				}
			case "hardlink":
				f.prefix(t)
				if e := os.Link(outsidePath, f.path()); e != nil {
					t.Fatal(e)
				}
			case "wrong bytes":
				f.prefix(t)
				if e := os.WriteFile(f.path(), []byte("foreign"), 0600); e != nil {
					t.Fatal(e)
				}
			case "wrong mode":
				f.prefix(t)
				if e := os.WriteFile(f.path(), f.material, 0644); e != nil {
					t.Fatal(e)
				}
			case "wrong receipt":
				f.reviewed.Digest = "sha256:" + strings.Repeat("f", 64)
			case "wrong material":
				f.material = []byte("wrong")
			case "released lease":
				if e := f.held.Release(); e != nil {
					t.Fatal(e)
				}
			}
			stable := b262Files(t, f.scope.StateDir)
			outsideBefore, e := os.ReadFile(outsidePath)
			if e != nil {
				t.Fatal(e)
			}
			if _, e := f.publish(t); e == nil {
				t.Fatal("untrusted material publication admitted")
			}
			outsideAfter, e := os.ReadFile(outsidePath)
			if e != nil || !bytes.Equal(outsideBefore, outsideAfter) || !reflect.DeepEqual(stable, b262Files(t, f.scope.StateDir)) {
				t.Fatal("denied material path modified state", e)
			}
			if _, e = os.Lstat(filepath.Join(outside, filepath.Base(f.path()))); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("outside hash object created", e)
			}
		})
	}
}
func TestVerifiedProcedureAssistMaterialPhysicalReplacementB262(t *testing.T) {
	f := b262NativeFixture(t)
	p, e := f.publish(t)
	if e != nil {
		t.Fatal(e)
	}
	old, e := os.Lstat(f.path())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(f.path()+".replacement", f.material, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(f.path()+".replacement", f.path()); e != nil {
		t.Fatal(e)
	}
	current, e := os.Lstat(f.path())
	if e != nil || os.SameFile(old, current) {
		t.Fatal("fixture failed replacement", e)
	}
	if p.physicalCurrent(t.Context(), f.held) {
		t.Fatal("same-byte replacement trusted")
	}
	if _, e = f.publish(t); e == nil {
		t.Fatal("replacement granted retry")
	}
}
func TestVerifiedProcedureAssistMaterialConcurrentOwnerB262(t *testing.T) {
	f := b262NativeFixture(t)
	var wg sync.WaitGroup
	gate := make(chan struct{})
	results := make(chan *verifiedProcedureAssistMaterialV1, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			p, e := f.publish(t)
			if e != nil {
				results <- nil
			} else {
				results <- p
			}
		}()
	}
	close(gate)
	wg.Wait()
	close(results)
	winners := 0
	for p := range results {
		if p != nil {
			winners++
			if !p.physicalCurrent(t.Context(), f.held) {
				t.Fatal("confirmed owner lost")
			}
		}
	}
	if winners != 1 {
		t.Fatal("expected exactly one material owner", winners)
	}
}
func TestVerifiedProcedureAssistMaterialNoReplaceRaceB262(t *testing.T) {
	f := b262NativeFixture(t)
	dir := f.prefix(t)
	// The fixture owns this private state root. A competing exact target is
	// published only after the real private temp appears, while the same
	// native source is being revalidated before Link. No real target data.
	stop := make(chan struct{})
	observed := make(chan error, 1)
	go func() {
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				observed <- errors.New("no private stage observed")
				return
			case <-tick.C:
				matches, e := filepath.Glob(filepath.Join(dir, ".yi-procedure-*.tmp"))
				if e != nil {
					observed <- e
					return
				}
				if len(matches) == 0 {
					continue
				}
				competing, e := os.OpenFile(f.path(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
				if e == nil {
					_, e = competing.Write([]byte("competing exact name"))
					e = errors.Join(e, competing.Sync(), competing.Close())
				}
				observed <- e
				return
			}
		}
	}()
	p, e := f.publish(t)
	close(stop)
	if raceErr := <-observed; raceErr != nil {
		t.Fatal("fixture competing name unavailable", raceErr)
	}
	if e == nil || p != nil || !errors.Is(e, errVerifiedProcedureMaterialUnconfirmedV1) {
		t.Fatal("competing target did not consume material attempt", e)
	}
	raw, e := os.ReadFile(f.path())
	if e != nil || string(raw) != "competing exact name" {
		t.Fatal("competing target overwritten", e)
	}
	temp, e := filepath.Glob(filepath.Join(dir, ".yi-procedure-*.tmp"))
	if e != nil || len(temp) != 1 {
		t.Fatal("unknown stage was deleted or duplicated", temp, e)
	}
	if _, e = f.publish(t); e == nil {
		t.Fatal("unknown stage retried")
	}
}

func b262Files(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	e := filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		value := info.Mode().String() + info.ModTime().UTC().String()
		if info.Mode()&os.ModeSymlink != 0 {
			link, e := os.Readlink(path)
			if e != nil {
				return e
			}
			value += link
		} else if info.Mode().IsRegular() {
			body, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			value += fmt.Sprintf("%x", sha256.Sum256(body))
		}
		out[rel] = value
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return out
}

func TestVerifiedProcedureAssistMaterialNotSourceAuthorityB262(t *testing.T) {
	f := b262NativeFixture(t)
	p, e := f.publish(t)
	if e != nil {
		t.Fatal(e)
	}
	ref := p.ref
	p.ref.Bytes++
	if p.physicalCurrent(t.Context(), f.held) {
		t.Fatal("substituted material ref trusted")
	}
	p.ref = ref
	copyOwner := &verifiedProcedureAssistMaterialV1{selection: p.selection, pins: p.pins, held: p.held, expires: p.expires}
	copyOwner.self = copyOwner
	copyOwner.confirmed.Store(true)
	if copyOwner.physicalCurrent(t.Context(), f.held) {
		t.Fatal("copied material owner trusted")
	}
	// Material is still the same local content. The old source changes
	// independently and must block any subsequent selected creation.
	sourcePath := memoryDBPath(f.scope.StateDir, f.actual.WorkspaceHash)
	pin, e := os.Lstat(sourcePath)
	if e != nil {
		t.Fatal(e)
	}
	body, e := os.ReadFile(sourcePath)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(sourcePath+".replacement", body, pin.Mode().Perm()); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(sourcePath+".replacement", sourcePath); e != nil {
		t.Fatal(e)
	}
	if !p.physicalCurrent(t.Context(), f.held) || p.sourceCurrent(t.Context(), f.svc) {
		t.Fatal("material possession conflated with current source authority")
	}
}
