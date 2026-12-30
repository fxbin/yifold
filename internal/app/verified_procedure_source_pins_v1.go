//go:build darwin || linux

package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"syscall"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/decision"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Selection holds bounded read-only descriptors, not locks across review.
// This prevents unlink/recreate inode reuse as well as simple path replacement.
// Old read-only preview accepts its previous broader evidence limits.
const verifiedProcedureSourceMaxFDsV1 = 128

type verifiedProcedureSourceObjectV1 struct {
	kind, path string
	info       os.FileInfo
	fd         *os.File
}

type verifiedProcedureSourcePinsV1 struct {
	selection          *verifiedProcedurePreparedSelectionV1
	selectedUsed       atomic.Bool
	selectedOwner      atomic.Pointer[verifiedProcedureSelectedSourceV1]
	materialOwner      atomic.Pointer[verifiedProcedureAssistMaterialV1]
	scope              TaskScope
	lockPath, taskPath string
	lockPin            os.FileInfo
	objects            map[string]verifiedProcedureSourceObjectV1
	topic              *verifiedExperienceTopicSelectionV1
	digest             string
}

func (p *verifiedProcedureSourcePinsV1) close() {
	if p == nil {
		return
	}
	if m := p.materialOwner.Load(); m != nil {
		m.close()
	}
	for _, o := range p.objects {
		_ = o.fd.Close()
	}
	p.objects = nil
}
func verifiedProcedureSourceIdentityV1(info os.FileInfo) string {
	if info == nil || (!info.IsDir() && !info.Mode().IsRegular()) {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Ino == 0 || uint32(st.Uid) != uint32(os.Geteuid()) || (info.Mode().IsRegular() && st.Nlink != 1) {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d", uint64(st.Dev), uint64(st.Ino), uint32(st.Uid), uint32(info.Mode()))
}
func verifiedProcedureSourceSameV1(a, b os.FileInfo, stable bool) bool {
	identity := verifiedProcedureSourceIdentityV1(a)
	return identity != "" && identity == verifiedProcedureSourceIdentityV1(b) && os.SameFile(a, b) && a.Mode() == b.Mode() && (!stable || (a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())))
}

func (p *verifiedProcedureSourcePinsV1) add(kind, path string, expected os.FileInfo) error {
	if expected == nil || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ErrRunExperiencePreviewV1
	}
	if old, ok := p.objects[path]; ok {
		if !verifiedProcedureSourceSameV1(old.info, expected, !expected.IsDir()) {
			return ErrRunExperiencePreviewV1
		}
		return nil
	}
	if len(p.objects) >= verifiedProcedureSourceMaxFDsV1 {
		return ErrRunExperiencePreviewV1
	}
	canonical, e := filepath.EvalSymlinks(path)
	if e != nil || canonical != path {
		return ErrRunExperiencePreviewV1
	}
	current, e := os.Lstat(path)
	if e != nil || !verifiedProcedureSourceSameV1(expected, current, !expected.IsDir()) {
		return ErrRunExperiencePreviewV1
	}
	fd, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return e
	}
	opened, e := fd.Stat()
	if e != nil || !verifiedProcedureSourceSameV1(expected, opened, !expected.IsDir()) {
		_ = fd.Close()
		return ErrRunExperiencePreviewV1
	}
	after, e := os.Lstat(path)
	if e != nil || !verifiedProcedureSourceSameV1(expected, after, !expected.IsDir()) {
		_ = fd.Close()
		return ErrRunExperiencePreviewV1
	}
	p.objects[path] = verifiedProcedureSourceObjectV1{kind, path, expected, fd}
	return nil
}

func (p *verifiedProcedureSourcePinsV1) current(ctx context.Context, held *lock.Lock, postTask os.FileInfo) bool {
	return p.currentWithSelectedWorkflowV1(ctx, held, postTask, nil)
}
func (p *verifiedProcedureSourcePinsV1) currentWithSelectedWorkflowV1(ctx context.Context, held *lock.Lock, postTask os.FileInfo, selected *verifiedProcedureSelectedSourceV1) bool {
	if p == nil || len(p.objects) == 0 || ctx == nil || ctx.Err() != nil || held.RequireExistingPinned(p.lockPath, p.lockPin) != nil {
		return false
	}
	var selectedWorkflowPath string
	if selected != nil {
		if selected.self != selected || p.selectedOwner.Load() != selected || !selected.exactMarker() || selected.pins != p || selected.selection != p.selection || selected.held != held || !p.selectedUsed.Load() || !verifiedProcedureSourceSameV1(selected.taskPin, postTask, true) || selected.workflowPin == nil {
			return false
		}
		selectedWorkflowPath = workflowDBPath(p.scope.StateDir, selected.actual.WorkspaceHash)
		if _, ok := p.objects[selectedWorkflowPath]; !ok {
			return false
		}
	}
	for _, o := range p.objects {
		expected := o.info
		if selected != nil && o.path == selectedWorkflowPath {
			if o.kind != "db" || !verifiedProcedureSourceSameV1(o.info, selected.workflowPin, false) {
				return false
			}
			expected = selected.workflowPin
		}
		if postTask != nil && o.path == p.taskPath {
			if !verifiedProcedureSourceSameV1(o.info, postTask, false) {
				return false
			}
			expected = postTask
		}
		canonical, e := filepath.EvalSymlinks(o.path)
		if e != nil || canonical != o.path {
			return false
		}
		current, e := os.Lstat(o.path)
		if e != nil || !verifiedProcedureSourceSameV1(expected, current, !expected.IsDir()) {
			return false
		}
		opened, e := o.fd.Stat()
		if e != nil || !verifiedProcedureSourceSameV1(expected, opened, !expected.IsDir()) {
			return false
		}
		switch o.kind {
		case "db":
			if !experienceFileUnchangedV1(o.path, expected) {
				return false
			}
		case "artifact":
			if !experienceArtifactHashV1(o.path, expected) {
				return false
			}
		}
	}
	if p.topic != nil {
		if p.topic.origin.verify() != nil {
			return false
		}
		for seq := p.topic.head.Seq + 1; seq <= decision.ProjectTopicMaxVersionsV1+1; seq++ {
			if _, e := p.topic.origin.root.Lstat(projectTopicEventNameV1(p.topic.topic, seq)); !os.IsNotExist(e) {
				return false
			}
		}
	}
	return ctx.Err() == nil
}

func (p *verifiedProcedureSourcePinsV1) fingerprint(scopeDigest string) (string, error) {
	type entry struct{ Kind, PathDigest, Physical string }
	entries := make([]entry, 0, len(p.objects))
	for path, o := range p.objects {
		pd, e := canonicaljson.Fingerprint("yifold.verified-procedure.source-object-path.v1", path)
		if e != nil {
			return "", e
		}
		physical := verifiedProcedureSourceIdentityV1(o.info)
		if physical == "" {
			return "", ErrRunExperiencePreviewV1
		}
		opaque, e := canonicaljson.Fingerprint("yifold.verified-procedure.source-object-identity.v1", physical)
		if e != nil {
			return "", e
		}
		entries = append(entries, entry{o.kind, pd, opaque})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].PathDigest < entries[j].PathDigest })
	return canonicaljson.Fingerprint("yifold.verified-procedure.live-source-pins.v1", struct {
		ScopeDigest string
		Objects     []entry
	}{scopeDigest, entries})
}

// Collect the exact pins from the SAME accepted proof, not a new caller
// supplied path list. Any extra evidence beyond the FD bound is a HOLD.
func (service Service) captureVerifiedProcedureSourcePinsV1(ctx context.Context, c *verifiedProcedurePreparedSelectionV1, observed goalDAGObservedScopeV1, held *lock.Lock, f acceptedRunCriterionColdV1, mp os.FileInfo, targetPath string, targetPin os.FileInfo, choicePath string, choicePin os.FileInfo) (out *verifiedProcedureSourcePinsV1, err error) {
	p := &verifiedProcedureSourcePinsV1{selection: c, scope: c.scope, lockPath: workspaceLockPath(c.scope.StateDir, observed.hash), taskPath: c.scope.databasePath(observed.hash), lockPin: c.lockPin, objects: map[string]verifiedProcedureSourceObjectV1{}, topic: c.topic}
	defer func() {
		if err != nil {
			p.close()
		}
	}()
	fail := func() (*verifiedProcedureSourcePinsV1, error) { return nil, ErrRunExperiencePreviewV1 }
	if !f.unchanged(ctx, c.scope) || held.RequireExistingPinned(p.lockPath, p.lockPin) != nil || len(f.dbPins) != 3 {
		return fail()
	}
	for path, pin := range f.dbPins {
		if e := p.add("db", path, pin); e != nil {
			return fail()
		}
	}
	if e := p.add("db", memoryDBPath(c.scope.StateDir, observed.hash), mp); e != nil {
		return fail()
	}
	if e := p.add("lock", p.lockPath, p.lockPin); e != nil {
		return fail()
	}
	for path, pin := range f.artifactPins {
		if e := p.add("artifact", path, pin); e != nil {
			return fail()
		}
	}
	if e := p.add("artifact", targetPath, targetPin); e != nil {
		return fail()
	}
	if e := p.add("artifact", choicePath, choicePin); e != nil {
		return fail()
	}
	root := manifestArtifactRoot(c.scope.StateDir, observed.hash)
	dirs := map[string]bool{c.scope.StateDir: true, filepath.Join(c.scope.StateDir, "workspaces"): true, filepath.Dir(p.taskPath): true, root: true, filepath.Join(root, "sha256"): true}
	for path, o := range p.objects {
		if o.kind == "artifact" {
			dirs[filepath.Dir(path)] = true
		}
	}
	for path := range dirs {
		pin, e := projectVerificationPairPrivateDir(path)
		if e != nil || p.add("dir", path, pin) != nil {
			return fail()
		}
	}
	if e := p.add("dir", observed.roots.paths[0], observed.roots.files[0]); e != nil {
		return fail()
	}
	// Topic has a separate original private root and append-only receipt pins.
	// Acquire its own lock only for exact observation and release before review.
	if c.topic != nil {
		t := c.topic
		if e := p.add("dir", t.origin.path, t.origin.info); e != nil {
			return fail()
		}
		proof, e := loadProjectTopicScopeV1(ctx, t.origin, t.scope)
		if e != nil {
			return fail()
		}
		lease, e := acquireProjectTopicLedgerV1(t.origin, proof)
		if e != nil {
			return fail()
		}
		ok := func() bool {
			defer lease.held.Release()
			r, e := readProjectTopicLedgerFactsV1(ctx, t.origin, proof, t.topic, lease, t.source)
			lp := filepath.Join(t.origin.path, lease.name)
			if e != nil || r.projection.Head != t.head || lease.held.RequireExistingPinned(lp, lease.info) != nil || p.add("topic_lock", lp, lease.info) != nil {
				return false
			}
			for _, pin := range r.pins {
				if p.add("topic_receipt", filepath.Join(t.origin.path, pin.Name), pin.Info) != nil {
					return false
				}
			}
			return recheckProjectTopicScopeV1(ctx, t.origin, t.scope, proof) == nil && verifyProjectTopicLedgerPinsV1(t.origin, t.topic, lease, r) == nil
		}()
		if !ok {
			return fail()
		}
	}
	digest, e := p.fingerprint(c.reference.ScopeDigest)
	if e != nil || !p.current(ctx, held, nil) {
		return fail()
	}
	p.digest = digest
	return p, nil
}
