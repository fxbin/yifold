//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"errors"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func b286ArtifactPath(t *testing.T, b b219Fixture, id task.ID, ref contract.Ref) string {
	t.Helper()
	_, c := b232Child(t, b, id)
	h := strings.TrimPrefix(ref.SHA256, "sha256:")
	return filepath.Join(manifestArtifactRoot(c.scope.StateDir, c.hash), "sha256", h[:2], h)
}
func b286NoJournal(t *testing.T, b b219Fixture, o *goalDAGParentScopedOwnerV1) {
	t.Helper()
	for _, m := range b.roster.Members {
		_, c := b232Child(t, b, task.ID(m.Subject.TaskID))
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			if _, e := os.Lstat(filepath.Join(filepath.Dir(c.scope.databasePath(c.hash)), "runs.db") + suffix); !os.IsNotExist(e) {
				t.Fatal("unexpected journal namespace", e)
			}
		}
	}
	if !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
		t.Fatal("original scope ledger changed")
	}
}
func TestGoalDAGNativeScopedBirthArtifactB286Actual(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	var trap atomic.Int32
	b.f.svc.NewProvider = func(config.Config) (ports.Provider, error) { trap.Add(1); return nil, errors.New("no provider") }
	out, e := b.f.svc.claimPrepareAttachBindPublishNativeScopedArtifactsV1(t.Context(), o)
	if e != nil || !out.Complete || !out.Draft.Complete || len(out.Children) != 2 || o.held.Load() {
		t.Fatalf("actual publication complete=%v draft=%v children=%+v: %v", out.Complete, out.Draft.Complete, out.Children, e)
	}
	b272Chain(t, b, out.Draft.Binding, 2)
	b286NoJournal(t, b, o)
	for j, c := range out.Children {
		f := out.Draft.Children[j]
		if !c.ConfigConfirmed || !c.TaskConfirmed || c.ConfigRef != f.ConfigRef || c.TaskRef != f.TaskRef {
			t.Fatal("unconfirmed artifact")
		}
		for _, x := range []struct {
			ref contract.Ref
			raw []byte
		}{{f.ConfigRef, f.ConfigJSON}, {f.TaskRef, f.TaskJSON}} {
			p := b286ArtifactPath(t, b, c.TaskID, x.ref)
			raw, e := os.ReadFile(p)
			pin, pe := os.Lstat(p)
			if e != nil || pe != nil || !nativeBirthArtifactPlainFileV1(pin, 1) || !bytes.Equal(raw, x.raw) || goalDAGScopedBirthExpectedRefV1(raw, x.ref.MediaType) != x.ref {
				t.Fatal("actual exact artifact mismatch", e, pe)
			}
			temps, e := filepath.Glob(filepath.Join(filepath.Dir(p), ".yi-native-birth-*.tmp"))
			if e != nil || len(temps) != 0 {
				t.Fatal("known stage cleanup", e)
			}
		}
	}
	before := b198SnapshotV1(t, b.f.scopes()...)
	if _, e = b.f.svc.claimPrepareAttachBindPublishNativeScopedArtifactsV1(t.Context(), o); e == nil || trap.Load() != 0 || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
		t.Fatal("replay or unexpected provider")
	}
}
func TestGoalDAGNativeScopedBirthArtifactB286AllTargetsAbsent(t *testing.T) {
	for _, mode := range []string{"foreign", "same-content", "symlink", "hardlink"} {
		t.Run(mode, func(t *testing.T) {
			b := b219New(t)
			o, _ := b264BirthOwner(t, b)
			var foreign, first string
			var own []byte
			targetID := task.ID(b.roster.Members[1].Subject.TaskID)
			_, targetChild := b232Child(t, b, targetID)
			node, ok := goalDAGFindNodeV1(b.a.review.Graph, targetID)
			if !ok {
				t.Fatal("missing original node")
			}
			refDef, e := workflowsqlite.ReadColdDefinition(t.Context(), workflowDBPath(targetChild.scope.StateDir, targetChild.hash), targetChild.hash, workflow.DefinitionID(node.Definition.ID))
			if e != nil {
				t.Fatal(e)
			}
			def, e := readWorkflowDefinitionArtifact(targetChild.scope.StateDir, targetChild.hash, refDef)
			if e != nil {
				t.Fatal(e)
			}
			cfg, e := workflowConfiguredNode(targetChild.scope.Config, &def, def.Nodes[0])
			if e != nil {
				t.Fatal(e)
			}
			raw, e := marshalFrozenRunConfig(cfg, cfg.Fingerprint())
			if e != nil {
				t.Fatal(e)
			}
			exactConfig := contract.RedactJSON(raw)
			known := goalDAGScopedBirthExpectedRefV1(exactConfig, "application/json")
			if e = os.MkdirAll(filepath.Dir(b286ArtifactPath(t, b, targetID, known)), 0700); e != nil {
				t.Fatal(e)
			}

			out, e := b.f.svc.claimPrepareAttachBindPublishNativeScopedArtifactsObservedV1(t.Context(), o, nil, func(stage string, id task.ID, ref contract.Ref) error {
				if stage != "before_all_publish" {
					return nil
				}
				if first == "" {
					first = b286ArtifactPath(t, b, id, ref)
				}
				if foreign != "" || string(id) != b.roster.Members[1].Subject.TaskID {
					return nil
				}
				if ref != known {
					return errors.New("fixture did not select original config ref")
				}
				foreign = b286ArtifactPath(t, b, id, ref)
				own = []byte("foreign")
				switch mode {
				case "same-content":
					// Exact content under the already preflight-pinned original prefix.
					own = exactConfig
				case "symlink":
					return os.Symlink(filepath.Join(t.TempDir(), "missing"), foreign)
				case "hardlink":
					other := filepath.Join(t.TempDir(), "donor")
					if e := os.WriteFile(other, own, 0600); e != nil {
						return e
					}
					return os.Link(other, foreign)
				}
				return os.WriteFile(foreign, own, 0600)
			})
			if e == nil || out.Complete || foreign == "" || !o.held.Load() {
				t.Fatal("preexisting target not held", e, out.Complete)
			}
			if _, e = os.Lstat(first); !os.IsNotExist(e) {
				t.Fatal("earlier target unexpectedly published", e)
			}
			if mode != "symlink" {
				raw, e := os.ReadFile(foreign)
				if e != nil || !bytes.Equal(raw, own) {
					t.Fatal("foreign artifact altered", e)
				}
			} else {
				st, e := os.Lstat(foreign)
				if e != nil || st.Mode()&os.ModeSymlink == 0 {
					t.Fatal("foreign symlink altered", e)
				}
			}
			b286NoJournal(t, b, o)
		})
	}
}
func TestGoalDAGNativeScopedBirthArtifactB286UnknownBoundaries(t *testing.T) {
	for _, stage := range []string{"before_link", "after_link", "after_confirm"} {
		t.Run(stage, func(t *testing.T) {
			b := b219New(t)
			o, _ := b264BirthOwner(t, b)
			var target string
			var count int
			out, e := b.f.svc.claimPrepareAttachBindPublishNativeScopedArtifactsObservedV1(t.Context(), o, nil, func(now string, id task.ID, ref contract.Ref) error {
				if now != stage {
					return nil
				}
				count++
				target = b286ArtifactPath(t, b, id, ref)
				if stage == "before_link" {
					return os.WriteFile(target, []byte("foreign competition"), 0600)
				}
				return errors.New("synthetic lost acknowledgement")
			})
			if e == nil || out.Complete || !o.held.Load() || count != 1 || target == "" {
				t.Fatal("ambiguous publication not held", e)
			}
			info, e := os.Lstat(target)
			raw, re := os.ReadFile(target)
			if e != nil || re != nil {
				t.Fatal("unknown target not retained", e, re)
			}
			temps, e := filepath.Glob(filepath.Join(filepath.Dir(target), ".yi-native-birth-*.tmp"))
			if e != nil {
				t.Fatal(e)
			}
			if stage == "before_link" {
				if string(raw) != "foreign competition" || len(temps) != 1 || !nativeBirthArtifactPlainFileV1(info, 1) {
					t.Fatal("no replace competition violated")
				}
			}
			if stage == "after_link" {
				if len(temps) != 1 || !nativeBirthArtifactPlainFileV1(info, 2) {
					t.Fatal("ambiguous same inode stage not retained")
				}
			}
			if stage == "after_confirm" {
				if len(temps) != 0 || !nativeBirthArtifactPlainFileV1(info, 1) {
					t.Fatal("known exact cleanup unexpected")
				}
			}
			before := b198SnapshotV1(t, b.f.scopes()...)
			if _, e = b.f.svc.claimPrepareAttachBindPublishNativeScopedArtifactsV1(t.Context(), o); e == nil || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("unknown retry accepted")
			}
			b286NoJournal(t, b, o)
		})
	}
}
func TestGoalDAGNativeScopedBirthArtifactB286RootDrift(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	var root, old string
	out, e := b.f.svc.claimPrepareAttachBindPublishNativeScopedArtifactsObservedV1(t.Context(), o, func() error {
		_, c := b232Child(t, b, task.ID(b.roster.Members[1].Subject.TaskID))
		root = manifestArtifactRoot(c.scope.StateDir, c.hash)
		old = root + ".original"
		if e := os.Rename(root, old); e != nil {
			return e
		}
		return os.Symlink(old, root)
	}, nil)
	if e == nil || out.Complete || !o.held.Load() || root == "" {
		t.Fatal("root replacement not held", e)
	}
	pin, e := os.Lstat(root)
	if e != nil || pin.Mode()&os.ModeSymlink == 0 {
		t.Fatal("replacement altered", e)
	}
	b286NoJournal(t, b, o)
}
func TestGoalDAGNativeScopedBirthArtifactB286LastBoundary(t *testing.T) {
	for _, mode := range []string{"cancel", "source-drift"} {
		t.Run(mode, func(t *testing.T) {
			b := b219New(t)
			o, _ := b264BirthOwner(t, b)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var target string
			out, e := b.f.svc.claimPrepareAttachBindPublishNativeScopedArtifactsObservedV1(ctx, o, nil, func(stage string, id task.ID, ref contract.Ref) error {
				if stage != "before_link" {
					return nil
				}
				target = b286ArtifactPath(t, b, id, ref)
				if mode == "cancel" {
					cancel()
					return nil
				}
				_, c := b232Child(t, b, task.ID(b.roster.Members[1].Subject.TaskID))
				return os.WriteFile(filepath.Join(c.scope.Workspace, b.roster.Members[1].PatchLeaf.Path), []byte("changed preimage\n"), 0600)
			})
			if e == nil || out.Complete || !o.held.Load() || target == "" {
				t.Fatal("last boundary not held", e)
			}
			if _, e = os.Lstat(target); !os.IsNotExist(e) {
				t.Fatal("target published after cancellation/source drift", e)
			}
			temps, e := filepath.Glob(filepath.Join(filepath.Dir(target), ".yi-native-birth-*.tmp"))
			if e != nil || len(temps) != 1 {
				t.Fatal("unknown temporary not retained", e)
			}
			b286NoJournal(t, b, o)
		})
	}
}

func TestGoalDAGNativeScopedBirthArtifactB286ExpiredBeforeClaims(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	before := b198SnapshotV1(t, b.f.scopes()...)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Millisecond))
	defer cancel()
	out, e := b.f.svc.claimPrepareAttachBindPublishNativeScopedArtifactsV1(ctx, o)
	if e == nil || out.Complete || o.claimUsed.Load() || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
		t.Fatal("expired owner changed original state", e)
	}
}
func TestGoalDAGNativeScopedBirthArtifactB286SameBytesRootReplacement(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	var root string
	var replacement os.FileInfo
	out, e := b.f.svc.claimPrepareAttachBindPublishNativeScopedArtifactsObservedV1(t.Context(), o, func() error {
		_, c := b232Child(t, b, task.ID(b.roster.Members[1].Subject.TaskID))
		root = manifestArtifactRoot(c.scope.StateDir, c.hash)
		old := root + ".original"
		if e := os.Rename(root, old); e != nil {
			return e
		}
		// Same path and all original content, but different physical directory and
		// file identities. B280 still can read the same frozen plan; B286 must HOLD.
		e := filepath.WalkDir(old, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, e := filepath.Rel(old, p)
			if e != nil {
				return e
			}
			dst := filepath.Join(root, rel)
			if d.IsDir() {
				return os.Mkdir(dst, 0700)
			}
			if !d.Type().IsRegular() {
				return errors.New("unexpected synthetic source")
			}
			raw, e := os.ReadFile(p)
			if e != nil {
				return e
			}
			return os.WriteFile(dst, raw, 0600)
		})
		if e != nil {
			return e
		}
		replacement, e = os.Lstat(root)
		return e
	}, nil)
	if e == nil || out.Complete || !out.Draft.Complete || !o.held.Load() || root == "" || replacement == nil {
		t.Fatal("same-content physical replacement not held after factual draft", e, out.Draft.Complete)
	}
	now, e := os.Lstat(root)
	if e != nil || !os.SameFile(now, replacement) {
		t.Fatal("replacement altered", e)
	}
	for _, f := range out.Draft.Children {
		for _, ref := range []contract.Ref{f.ConfigRef, f.TaskRef} {
			if _, e = os.Lstat(b286ArtifactPath(t, b, f.TaskID, ref)); !os.IsNotExist(e) {
				t.Fatal("artifact published after root replacement", e)
			}
		}
	}
	b286NoJournal(t, b, o)
}
