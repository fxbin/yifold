//go:build darwin || linux

package tools

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"golang.org/x/sys/unix"
)

type scopedPatchFixtureB180 struct {
	root, lockPath   string
	workspace        Workspace
	rootPin, lockPin os.FileInfo
	lease            *lock.Lock
}

func scopedPatchFixtureNewB180(t *testing.T) scopedPatchFixtureB180 {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	state, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	lockPath := filepath.Join(state, "workspace.lock")
	lease, e := lock.Acquire(lockPath)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = lease.Release() })
	lp, e := os.Lstat(lockPath)
	if e != nil {
		t.Fatal(e)
	}
	rp, e := os.Lstat(root)
	if e != nil {
		t.Fatal(e)
	}
	w, e := NewWorkspace(root, nil, 1024, 100, 4096)
	if e != nil {
		t.Fatal(e)
	}
	return scopedPatchFixtureB180{root, lockPath, w, rp, lp, lease}
}
func (f scopedPatchFixtureB180) prepare(t *testing.T, raw json.RawMessage) *ScopedPatchTargetV1 {
	t.Helper()
	p, e := PrepareScopedPatchV1(t.Context(), f.workspace, f.rootPin, f.lease, f.lockPath, f.lockPin, raw, 1024)
	if e != nil {
		t.Fatal("prepare scoped physical pin", e)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}
func scopedCreateB180(path string) json.RawMessage {
	return json.RawMessage(`{"path":"` + path + `","mode":"create","expected_sha256":"absent","content":"new"}`)
}
func scopedUpdateB180(path string) json.RawMessage {
	return json.RawMessage(`{"path":"` + path + `","mode":"update","expected_sha256":"` + sha256Reference([]byte("old")) + `","replacements":[{"old":"old","new":"new"}]}`)
}
func TestScopedPatchB180Create(t *testing.T) {
	f := scopedPatchFixtureNewB180(t)
	p := f.prepare(t, scopedCreateB180("a.txt"))
	if !p.Current() || p.Metadata().PatchBytes != 3 {
		t.Fatal("physical pin unavailable")
	}
	if _, e := os.Lstat(filepath.Join(f.root, "a.txt")); !os.IsNotExist(e) {
		t.Fatal("prepare wrote")
	}
	r, e := p.PublishScopedPatchV1(t.Context(), p.Metadata().BindingDigest, func() bool { return true })
	if e != nil || !r.OK || r.SHA256 != sha256Reference([]byte("new")) {
		t.Fatal(r, e)
	}
	info, e := os.Lstat(filepath.Join(f.root, "a.txt"))
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || !stageTargetSingleLink(info) {
		t.Fatal(info, e)
	}
	if _, ok := p.RetiredMetadata(); ok {
		t.Fatal("create reported retired original")
	}
	if _, e = p.PublishScopedPatchV1(t.Context(), p.Metadata().BindingDigest, func() bool { return true }); e == nil {
		t.Fatal("reused single pin")
	}
}
func TestScopedPatchB180UpdateRetainsOriginal(t *testing.T) {
	f := scopedPatchFixtureNewB180(t)
	target := filepath.Join(f.root, "a.txt")
	if e := os.WriteFile(target, []byte("old"), 0640); e != nil {
		t.Fatal(e)
	}
	prior, e := os.Lstat(target)
	if e != nil {
		t.Fatal(e)
	}
	p := f.prepare(t, scopedUpdateB180("a.txt"))
	if p.Metadata().PatchBytes != 6 {
		t.Fatal("before/after bytes omitted")
	}
	r, e := p.PublishScopedPatchV1(t.Context(), p.Metadata().BindingDigest, func() bool { return true })
	if e != nil || !r.OK {
		t.Fatal(r, e)
	}
	newInfo, e := os.Lstat(target)
	if e != nil || os.SameFile(prior, newInfo) || newInfo.Mode().Perm() != 0640 {
		t.Fatal("atomic mode-preserving replacement missing", newInfo, e)
	}
	retired, ok := p.RetiredMetadata()
	if !ok || retired.SHA256 != sha256Reference([]byte("old")) || retired.Mode != 0640 || !strings.HasPrefix(retired.Name, ".yifold-scoped-patch-") {
		t.Fatal(retired, ok)
	}
	oldPath := filepath.Join(f.root, retired.Name)
	oldInfo, e := os.Lstat(oldPath)
	body, re := os.ReadFile(oldPath)
	if e != nil || re != nil || !os.SameFile(oldInfo, prior) || string(body) != "old" {
		t.Fatal("original retired inode missing", e, re)
	}
	if e = p.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Lstat(oldPath); e != nil {
		t.Fatal("Close removed original")
	}
}

// Keep old actual RED in evidence; the new scoped contract must never overwrite
// a competing target discovered at final admission or at the no-replace link.
func TestScopedPatchB180NoReplaceRace(t *testing.T) {
	f := scopedPatchFixtureNewB180(t)
	p := f.prepare(t, scopedCreateB180("a.txt"))
	target := filepath.Join(f.root, "a.txt")
	r, e := p.publish(t.Context(), p.Metadata().BindingDigest, func() bool { return true }, scopedPatchPublishOpsV1{link: func(root *os.Root, from, to string) error {
		if e := os.WriteFile(target, []byte("foreign new target"), 0600); e != nil {
			return e
		}
		return root.Link(from, to)
	}, exchange: scopedPatchExchangeV1, sync: syncSkillStageDir})
	b, re := os.ReadFile(target)
	if e == nil || r.OK || re != nil || string(b) != "foreign new target" {
		t.Fatal("foreign target changed", r, e, string(b), re)
	}
}
func TestScopedPatchB180RejectsAliasAndStale(t *testing.T) {
	for _, mode := range []string{"symlink", "hardlink", "ancestor", "same-content-inode", "changed-content", "lock-replaced", "wrong-binding", "denied-final"} {
		t.Run(mode, func(t *testing.T) {
			f := scopedPatchFixtureNewB180(t)
			if e := os.Mkdir(filepath.Join(f.root, "src"), 0700); e != nil {
				t.Fatal(e)
			}
			target := filepath.Join(f.root, "src/a.txt")
			if e := os.WriteFile(target, []byte("old"), 0600); e != nil {
				t.Fatal(e)
			}
			p := f.prepare(t, scopedUpdateB180("src/a.txt"))
			binding := p.Metadata().BindingDigest
			gate := func() bool { return true }
			switch mode {
			case "symlink":
				if e := os.Rename(target, target+".original"); e != nil {
					t.Fatal(e)
				}
				if e := os.Symlink(target+".original", target); e != nil {
					t.Fatal(e)
				}
			case "hardlink":
				if e := os.Link(target, target+".other"); e != nil {
					t.Fatal(e)
				}
			case "ancestor":
				if e := os.Rename(filepath.Join(f.root, "src"), filepath.Join(f.root, "old-src")); e != nil {
					t.Fatal(e)
				}
				if e := os.Mkdir(filepath.Join(f.root, "src"), 0700); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(target, []byte("old"), 0600); e != nil {
					t.Fatal(e)
				}
			case "same-content-inode":
				if e := os.Rename(target, target+".original"); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(target, []byte("old"), 0600); e != nil {
					t.Fatal(e)
				}
			case "changed-content":
				if e := os.WriteFile(target, []byte("different"), 0600); e != nil {
					t.Fatal(e)
				}
			case "lock-replaced":
				if e := os.Rename(f.lockPath, f.lockPath+".old"); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(f.lockPath, nil, 0600); e != nil {
					t.Fatal(e)
				}
			case "wrong-binding":
				binding = "sha256:" + strings.Repeat("1", 64)
			case "denied-final":
				gate = func() bool { return false }
			}
			r, e := p.PublishScopedPatchV1(t.Context(), binding, gate)
			if e == nil || r.OK {
				t.Fatal("stale physical pin wrote", r, e)
			}
			b, e := os.ReadFile(target)
			if e != nil || string(b) == "new" {
				t.Fatal("target altered by scoped patch", string(b), e)
			}
		})
	}
}
func TestScopedPatchB180ExchangeUnknownRetainsBoth(t *testing.T) {
	f := scopedPatchFixtureNewB180(t)
	target := filepath.Join(f.root, "a.txt")
	if e := os.WriteFile(target, []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	old, e := os.Lstat(target)
	if e != nil {
		t.Fatal(e)
	}
	p := f.prepare(t, scopedUpdateB180("a.txt"))
	r, e := p.publish(t.Context(), p.Metadata().BindingDigest, func() bool { return true }, scopedPatchPublishOpsV1{link: skillStageLink, exchange: func(root *os.Root, left, right string) (bool, error) {
		ok, e := scopedPatchExchangeV1(root, left, right)
		if e != nil {
			return ok, e
		}
		return ok, errors.New("synthetic exchange ack lost")
	}, sync: syncSkillStageDir})
	if !errors.Is(e, ErrScopedPatchUnconfirmedV1) || r.Code != contract.CodeWorkspacePublicationUnconfirmed {
		t.Fatal(r, e)
	}
	if _, ok := p.RetiredMetadata(); ok {
		t.Fatal("unknown exposes success cleanup metadata")
	}
	entries, e := os.ReadDir(f.root)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".yifold-scoped-patch-") {
			info, e := entry.Info()
			if e == nil && os.SameFile(info, old) {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("unknown lost original inode")
	}
}

func TestScopedPatchB180MetadataAndBudget(t *testing.T) {
	f := scopedPatchFixtureNewB180(t)
	target := filepath.Join(f.root, "a.txt")
	if e := os.WriteFile(target, []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	file, e := os.OpenFile(target, os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	if e = unix.Fsetxattr(int(file.Fd()), "user.yifold_scoped_fixture", []byte("fixture"), 0); e != nil {
		file.Close()
		t.Fatal("fixture xattr unsupported", e)
	}
	file.Close()
	if p, e := PrepareScopedPatchV1(t.Context(), f.workspace, f.rootPin, f.lease, f.lockPath, f.lockPin, scopedUpdateB180("a.txt"), 1024); e == nil || p != nil {
		t.Fatal("unknown metadata allowed")
	}
	if e = unix.Removexattr(target, "user.yifold_scoped_fixture"); e != nil {
		t.Fatal(e)
	}
	if p, e := PrepareScopedPatchV1(t.Context(), f.workspace, f.rootPin, f.lease, f.lockPath, f.lockPin, scopedUpdateB180("a.txt"), 5); e == nil || p != nil {
		t.Fatal("before+after budget ignored")
	}
	raw := json.RawMessage(`{"path":"a.txt","mode":"update","expected_sha256":"` + sha256Reference([]byte("old")) + `","replacements":[{"old":"old","new":"` + strings.Repeat("x", 1024) + `"}]}`)
	if p, e := PrepareScopedPatchV1(t.Context(), f.workspace, f.rootPin, f.lease, f.lockPath, f.lockPin, raw, 10); e == nil || p != nil {
		t.Fatal("intermediate allocation not bounded")
	}
	if e = os.Link(target, target+".other"); e != nil {
		t.Fatal(e)
	}
	if p, e := PrepareScopedPatchV1(t.Context(), f.workspace, f.rootPin, f.lease, f.lockPath, f.lockPin, scopedUpdateB180("a.txt"), 1024); e == nil || p != nil {
		t.Fatal("preexisting hardlink allowed")
	}
}
func TestScopedPatchB180TempDriftAndSyncUnknown(t *testing.T) {
	t.Run("temp changed at final gate", func(t *testing.T) {
		f := scopedPatchFixtureNewB180(t)
		p := f.prepare(t, scopedCreateB180("a.txt"))
		r, e := p.PublishScopedPatchV1(t.Context(), p.Metadata().BindingDigest, func() bool {
			entries, _ := os.ReadDir(f.root)
			for _, v := range entries {
				if strings.HasPrefix(v.Name(), ".yifold-scoped-patch-") {
					_ = os.WriteFile(filepath.Join(f.root, v.Name()), []byte("tampered"), 0600)
				}
			}
			return true
		})
		if e == nil || r.OK {
			t.Fatal("mutated temp published")
		}
		if _, e = os.Lstat(filepath.Join(f.root, "a.txt")); !os.IsNotExist(e) {
			t.Fatal("destination created")
		}
	})
	t.Run("update post-exchange sync unknown", func(t *testing.T) {
		f := scopedPatchFixtureNewB180(t)
		target := filepath.Join(f.root, "a.txt")
		if e := os.WriteFile(target, []byte("old"), 0600); e != nil {
			t.Fatal(e)
		}
		old, e := os.Lstat(target)
		if e != nil {
			t.Fatal(e)
		}
		p := f.prepare(t, scopedUpdateB180("a.txt"))
		r, e := p.publish(t.Context(), p.Metadata().BindingDigest, func() bool { return true }, scopedPatchPublishOpsV1{link: skillStageLink, exchange: scopedPatchExchangeV1, sync: func(*os.Root) error { return errors.New("injected durability error") }})
		if !errors.Is(e, ErrScopedPatchUnconfirmedV1) || r.Code != contract.CodeWorkspacePublicationUnconfirmed {
			t.Fatal(r, e)
		}
		if _, ok := p.RetiredMetadata(); ok {
			t.Fatal("unknown exposed cleanup receipt")
		}
		entries, _ := os.ReadDir(f.root)
		found := false
		for _, v := range entries {
			if strings.HasPrefix(v.Name(), ".yifold-scoped-patch-") {
				info, e := v.Info()
				if e == nil && os.SameFile(info, old) {
					found = true
				}
			}
		}
		if !found {
			t.Fatal("retired original lost")
		}
	})
}

func TestScopedPatchB180NoSweepAndMetadataDrift(t *testing.T) {
	t.Run("do not sweep prior temp", func(t *testing.T) {
		f := scopedPatchFixtureNewB180(t)
		old := filepath.Join(f.root, ".yifold-patch-unrelated")
		if e := os.WriteFile(old, []byte("preserve"), 0600); e != nil {
			t.Fatal(e)
		}
		p := f.prepare(t, scopedCreateB180("a.txt"))
		if _, e := p.PublishScopedPatchV1(t.Context(), p.Metadata().BindingDigest, func() bool { return true }); e != nil {
			t.Fatal(e)
		}
		b, e := os.ReadFile(old)
		if e != nil || string(b) != "preserve" {
			t.Fatal("unrelated temporary swept", e)
		}
	})
	t.Run("metadata changed after prepare", func(t *testing.T) {
		f := scopedPatchFixtureNewB180(t)
		target := filepath.Join(f.root, "a.txt")
		if e := os.WriteFile(target, []byte("old"), 0600); e != nil {
			t.Fatal(e)
		}
		p := f.prepare(t, scopedUpdateB180("a.txt"))
		fd, e := os.OpenFile(target, os.O_RDWR, 0)
		if e != nil {
			t.Fatal(e)
		}
		e = unix.Fsetxattr(int(fd.Fd()), "user.yifold_scoped_fixture", []byte("changed"), 0)
		fd.Close()
		if e != nil {
			t.Fatal(e)
		}
		if _, e = p.PublishScopedPatchV1(t.Context(), p.Metadata().BindingDigest, func() bool { return true }); e == nil {
			t.Fatal("metadata scope drift allowed")
		}
		b, e := os.ReadFile(target)
		if e != nil || string(b) != "old" {
			t.Fatal("changed metadata target overwritten")
		}
	})
}

// Actual Darwin ACL fixture: the OS command only adds/removes an ACL on a
// newly created synthetic test file, never on user project material.
func TestScopedPatchB180DarwinActualACL(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Darwin ACL fixture")
	}
	f := scopedPatchFixtureNewB180(t)
	target := filepath.Join(f.root, "acl.txt")
	if e := os.WriteFile(target, []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := exec.Command("/bin/chmod", "+a", "everyone deny write", target).Run(); e != nil {
		t.Fatal("create synthetic ACL", e)
	}
	defer exec.Command("/bin/chmod", "-N", target).Run()
	if p, e := PrepareScopedPatchV1(t.Context(), f.workspace, f.rootPin, f.lease, f.lockPath, f.lockPin, scopedUpdateB180("acl.txt"), 1024); e == nil || p != nil {
		t.Fatal("actual ACL admitted")
	}
	raw, e := os.ReadFile(target)
	if e != nil || string(raw) != "old" {
		t.Fatal("ACL file changed")
	}
}

func TestScopedPatchB210PublishedUpdateReceipt(t *testing.T) {
	f := scopedPatchFixtureNewB180(t)
	parent := filepath.Join(f.root, "nested")
	if e := os.Mkdir(parent, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(parent, "a.txt")
	if e := os.WriteFile(path, []byte("old"), 0640); e != nil {
		t.Fatal(e)
	}
	parentPin, e := os.Lstat(parent)
	if e != nil {
		t.Fatal(e)
	}
	old, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	raw := scopedUpdateB180("nested/a.txt")
	p := f.prepare(t, raw)
	if x, ok := p.PublishedUpdateMetadata(); ok || x != (ScopedPatchPublishedUpdateV1{}) {
		t.Fatal("preparation exposed publication", x)
	}
	before := time.Now().UTC()
	result, e := p.PublishScopedPatchV1(t.Context(), p.Metadata().BindingDigest, func() bool { return true })
	after := time.Now().UTC()
	if e != nil || !result.OK {
		t.Fatal(result, e)
	}
	receipt, ok := p.PublishedUpdateMetadata()
	retired, rok := p.RetiredMetadata()
	if !ok || !rok || receipt.Version != 1 || receipt.Disposition != "retained_unresolved" || receipt.PatchPath != "nested/a.txt" || receipt.PatchMode != "update" || receipt.RetainedName != retired.Name || receipt.ExecutionArgumentsDigest != sha256Reference(raw) || receipt.PhysicalBindingDigest != p.Metadata().BindingDigest || receipt.PhysicalRootDigest != stageTargetIdentityDigest([]os.FileInfo{f.rootPin}) || receipt.ParentIdentityDigest != stageTargetIdentityDigest([]os.FileInfo{parentPin}) || receipt.PublishedAt.Before(before) || receipt.PublishedAt.After(after) || receipt.PublishedAt.Location() != time.UTC {
		t.Fatalf("wrong closed receipt %+v", receipt)
	}
	oldPath := filepath.Join(parent, receipt.RetainedName)
	oldNow, e := os.Lstat(oldPath)
	if e != nil || !os.SameFile(old, oldNow) {
		t.Fatal("retired old inode missing", e)
	}
	newNow, e := os.Lstat(path)
	if e != nil || os.SameFile(oldNow, newNow) {
		t.Fatal("new inode missing", e)
	}
	for _, x := range []struct {
		path, want  string
		info        os.FileInfo
		observation ScopedPatchPublishedObjectV1
	}{{oldPath, "old", oldNow, receipt.Before}, {path, "new", newNow, receipt.After}} {
		body, e := os.ReadFile(x.path)
		if e != nil || string(body) != x.want {
			t.Fatal("unexpected literal bytes", e)
		}
		fd, e := os.Open(x.path)
		if e != nil {
			t.Fatal(e)
		}
		meta, ok := scopedPatchPlainMetadataV1(fd, true)
		ce := fd.Close()
		v := x.observation
		if !ok || ce != nil || v.IdentityDigest != stageTargetIdentityDigest([]os.FileInfo{x.info}) || v.SHA256 != sha256Reference(body) || v.Bytes != uint64(len(body)) || v.Mode != uint32(x.info.Mode().Perm()) || v.OwnerUID != meta.UID || v.GroupGID != meta.GID || v.MetadataDigest != meta.AuxDigest {
			t.Fatalf("receipt differs from independently read literal: %+v %v", v, ce)
		}
	}
	if receipt.Before.IdentityDigest == receipt.After.IdentityDigest || receipt.Before.SHA256 == receipt.After.SHA256 || receipt.Before.MetadataDigest != receipt.After.MetadataDigest || receipt.Before.IdentityDigest != retired.IdentityDigest || receipt.Before.Bytes != retired.Bytes {
		t.Fatal("old/new witness not exact")
	}
	copyValue := receipt
	copyValue.RetainedName = "not-original"
	if actual, ok := p.PublishedUpdateMetadata(); !ok || actual != receipt {
		t.Fatal("returned copy was mutable authority")
	}
	if _, e = p.PublishScopedPatchV1(t.Context(), p.Metadata().BindingDigest, func() bool { return true }); e == nil {
		t.Fatal("used physical operation replayed")
	}
	if actual, ok := p.PublishedUpdateMetadata(); !ok || actual != receipt {
		t.Fatal("replay refusal changed original observation")
	}
	if e = p.Close(); e != nil {
		t.Fatal(e)
	}
	if actual, ok := p.PublishedUpdateMetadata(); !ok || actual != receipt {
		t.Fatal("closing original FDs erased historical receipt")
	}
	if i, e := os.Lstat(oldPath); e != nil || !os.SameFile(i, old) {
		t.Fatal("Close removed retained inode", e)
	}
}

func TestScopedPatchB210NoReceiptWithoutKnownUpdate(t *testing.T) {
	for _, kind := range []string{"create", "refused", "exchange-ack-lost", "sync-unknown", "retired-same-bytes-foreign"} {
		t.Run(kind, func(t *testing.T) {
			f := scopedPatchFixtureNewB180(t)
			path := filepath.Join(f.root, "a.txt")
			if kind != "create" {
				if e := os.WriteFile(path, []byte("old"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			raw := scopedUpdateB180("a.txt")
			if kind == "create" {
				raw = scopedCreateB180("a.txt")
			}
			p := f.prepare(t, raw)
			gate := func() bool { return true }
			ops := scopedPatchPublishOpsV1{link: skillStageLink, exchange: scopedPatchExchangeV1, sync: syncSkillStageDir}
			switch kind {
			case "refused":
				gate = func() bool { return false }
			case "exchange-ack-lost":
				ops.exchange = func(root *os.Root, from, to string) (bool, error) {
					ok, e := scopedPatchExchangeV1(root, from, to)
					if e != nil {
						return ok, e
					}
					return ok, errors.New("injected native swap acknowledgement loss")
				}
			case "sync-unknown":
				ops.sync = func(*os.Root) error { return errors.New("injected native directory sync error") }
			case "retired-same-bytes-foreign":
				ops.sync = func(root *os.Root) error {
					entries, e := os.ReadDir(f.root)
					if e != nil {
						return e
					}
					for _, x := range entries {
						if strings.HasPrefix(x.Name(), ".yifold-scoped-patch-") {
							retired := filepath.Join(f.root, x.Name())
							if e = os.Rename(retired, retired+".preserved"); e != nil {
								return e
							}
							if e = os.WriteFile(retired, []byte("old"), 0600); e != nil {
								return e
							}
							return syncSkillStageDir(root)
						}
					}
					return errors.New("expected original retained inode")
				}
			}
			result, e := p.publish(t.Context(), p.Metadata().BindingDigest, gate, ops)
			if kind == "create" {
				if e != nil || !result.OK {
					t.Fatal(result, e)
				}
			} else if kind == "refused" {
				if !errors.Is(e, ErrScopedPatchRejectedV1) || result.OK {
					t.Fatal(result, e)
				}
			} else if !errors.Is(e, ErrScopedPatchUnconfirmedV1) || result.Code != contract.CodeWorkspacePublicationUnconfirmed {
				t.Fatal(result, e)
			}
			if x, ok := p.PublishedUpdateMetadata(); ok || x != (ScopedPatchPublishedUpdateV1{}) {
				t.Fatal("unknown or create upgraded to known update receipt", x)
			}
			if _, ok := p.RetiredMetadata(); ok {
				t.Fatal("unknown or create exposed old success observation")
			}
			body, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			want := "new"
			if kind == "refused" {
				want = "old"
			}
			if string(body) != want {
				t.Fatalf("actual effect boundary wrong: %q want %q", body, want)
			}
		})
	}
}

// The historical B180 runtime permits a byte-identical atomic update. Report
// the actual distinct physical identities faithfully; later marked host policy
// must refuse a no-op before publication if its native durable contract requires
// changed before/after content hashes.
func TestScopedPatchB210SameBytesPhysicalReceipt(t *testing.T) {
	f := scopedPatchFixtureNewB180(t)
	path := filepath.Join(f.root, "a.txt")
	if e := os.WriteFile(path, []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	raw := json.RawMessage(`{"path":"a.txt","mode":"update","expected_sha256":"` + sha256Reference([]byte("old")) + `","replacements":[{"old":"old","new":"old"}]}`)
	p := f.prepare(t, raw)
	result, e := p.PublishScopedPatchV1(t.Context(), p.Metadata().BindingDigest, func() bool {
		if _, ok := p.PublishedUpdateMetadata(); ok {
			t.Error("receipt became available before effect")
		}
		return true
	})
	if e != nil || !result.OK {
		t.Fatal("legacy no-op changed", result, e)
	}
	v, ok := p.PublishedUpdateMetadata()
	if !ok || v.Before.SHA256 != v.After.SHA256 || v.Before.IdentityDigest == v.After.IdentityDigest || v.Disposition != "retained_unresolved" {
		t.Fatal("physical fact invented distinct content", v, ok)
	}
}
