//go:build darwin || linux

// [INPUT]: the same original prospectively reviewed scoped owner and inline B264 attached cohort.
// [OUTPUT]: factual exact original Workflow seq2 bindings, no Journal or Run.
// [POS]: only existing original lock identity, no remint, no replay or model authority.
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type goalDAGScopedNativeBindingChildReceiptV1 struct {
	TaskID                                             task.ID
	WorkflowID                                         workflow.ID
	AttemptedStartedEventID, AttemptedStartedEventHash string
	BindingConfirmed                                   bool
}
type goalDAGScopedNativeBindingV1 struct {
	ReviewOnly, AllBound bool
	Attachment           goalDAGScopedNativeAttachmentV1
	Children             []goalDAGScopedNativeBindingChildReceiptV1
}
type goalDAGScopedNativeBindRequestV1 struct {
	out        *goalDAGScopedNativeBindingV1
	beforeBind func() error
	afterBind  func(task.ID, int) error
	draft      *goalDAGScopedBirthDraftRequestV1
}

func (s Service) claimPrepareAttachBindNativeScopedCohortV1(ctx context.Context, o *goalDAGParentScopedOwnerV1) (goalDAGScopedNativeBindingV1, error) {
	return s.claimPrepareAttachBindNativeScopedCohortObservedV1(ctx, o, nil, nil)
}
func (s Service) claimPrepareAttachBindNativeScopedCohortObservedV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, beforeBind func() error, afterBind func(task.ID, int) error) (out goalDAGScopedNativeBindingV1, err error) {
	out.ReviewOnly = true
	out.Attachment.ReviewOnly = true
	req := &goalDAGScopedNativeAttachRequestV1{out: &out.Attachment, binding: &goalDAGScopedNativeBindRequestV1{out: &out, beforeBind: beforeBind, afterBind: afterBind}}
	out.Attachment.Preparation, err = s.claimPrepareNativeScopedCohortInlineV1(ctx, o, nil, nil, req)
	return out, err
}

// Reacquire only the known exact B259 original lock identities established in
// this same invocation; there is no Mkdir, OpenFile/O_CREATE or generic lock.
func reacquireGoalDAGNativeSelectedWorkflowLockV1(ctx context.Context, child goalDAGObservedScopeV1, id workflow.ID, dirs [3]os.FileInfo, knownDir, knownFile os.FileInfo) (out *goalDAGNativeSelectedWorkflowLeaseV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || child.recheck() != nil || len(child.databaseFiles) != 2 || !workflow.IsGoalDAGClaimWorkflowIDV1(id) || workflow.GoalDAGClaimWorkflowIDV1("sha256:"+strings.TrimPrefix(string(id), workflow.GoalDAGClaimWorkflowIDPrefixV1)) != id || knownDir == nil || !knownDir.IsDir() || !goalDAGNativeWorkflowLockPrivateFileV1(knownFile) {
		return nil, ErrTaskConflict
	}
	dbDir := filepath.Dir(workflowDBPath(child.scope.StateDir, child.hash))
	path := workflowInstanceLockPath(child.scope.StateDir, child.hash, id)
	name := filepath.Base(path)
	if dbDir != filepath.Dir(child.scope.databasePath(child.hash)) || path != filepath.Join(dbDir, "workflow-locks", name) || name == "" || name == "." {
		return nil, ErrTaskConflict
	}
	current, e := goalDAGScopedParentDirsV1(child)
	if e != nil || !goalDAGScopedSamePinsV1(dirs, current) {
		return nil, ErrTaskConflict
	}
	root, e := os.OpenRoot(dbDir)
	if e != nil {
		return nil, e
	}
	p := &goalDAGNativeSelectedWorkflowLeaseV1{child: child, id: id, dirs: dirs, parentRoot: root, path: path, name: name, dbDir: dbDir}
	p.self = p
	defer func() {
		if out == nil {
			retErr = errors.Join(retErr, p.Release())
		}
	}()
	if e = p.requireDirs(ctx); e != nil {
		return nil, e
	}
	d, e := root.Lstat("workflow-locks")
	observed, pe := projectVerificationPairPrivateDir(filepath.Dir(path))
	if e != nil || pe != nil || !goalDAGNativeWorkflowSameV1(knownDir, d) || !goalDAGNativeWorkflowSameV1(knownDir, observed) {
		return nil, ErrTaskConflict
	}
	p.dirRoot, e = root.OpenRoot("workflow-locks")
	if e != nil {
		return nil, e
	}
	p.dirInfo = knownDir
	p.fileInfo = knownFile
	if e = p.requireFile(ctx); e != nil {
		return nil, e
	}
	p.lease, e = lock.AcquireExistingPinned(path, knownFile)
	if e != nil {
		return nil, e
	}
	if e = p.Require(ctx); e != nil {
		return nil, e
	}
	return p, nil
}

// The original all-attached proof is kept entirely inside claim→prepare→attach.
// Existing B264 parent/child facts are rechecked across each seq2 mutation.
func (s Service) bindNativeScopedSelectedChildrenV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, req *goalDAGScopedNativeAttachRequestV1) error {
	if req == nil || req.out == nil || !req.out.AllAttached || req.binding == nil || req.binding.out == nil || req.binding.out.AllBound || len(req.binding.out.Children) != 0 {
		return ErrTaskConflict
	}
	_, _, _, n, e := goalDAGScopedNativeAttachParentV1(ctx, p)
	if e != nil || len(req.states) != n {
		return ErrTaskConflict
	}
	checkAll := func() error { return s.recheckNativeScopedAttachmentChildrenV1(ctx, p, req.states) }
	if e = checkAll(); e != nil {
		return e
	}
	for _, st := range req.states {
		if st.attached.ID == "" || st.started.Seq != 0 {
			return ErrTaskConflict
		}
	}
	if req.binding.beforeBind != nil {
		if e = req.binding.beforeBind(); e != nil {
			return e
		}
	}
	if e = checkAll(); e != nil {
		return e
	}
	for j := 0; j < n; j++ {
		c, st := p.child(j), &req.states[j]
		e = func() (err error) {
			id := st.created.WorkflowID
			wfLease, e := reacquireGoalDAGNativeSelectedWorkflowLockV1(ctx, c.child, id, st.dirs, st.workflowLockDir, st.workflowLockFile)
			if e != nil {
				return e
			}
			defer func() { err = errors.Join(err, wfLease.Release()) }()
			childLease, e := lock.AcquireExistingPinned(c.lockPath(), c.locker)
			if e != nil {
				return e
			}
			defer func() { err = errors.Join(err, childLease.Release()) }()
			require := func() error {
				return errors.Join(wfLease.Require(ctx), childLease.RequireExistingPinned(c.lockPath(), c.locker))
			}
			if e = require(); e != nil {
				return e
			}
			if e = checkAll(); e != nil {
				return e
			}
			if st.started.Seq != 0 || st.attached.ID == "" {
				return ErrTaskConflict
			}
			payload := workflow.StepStartedPayload{StepID: taskWorkerStepID, Attempt: 1, RunID: c.member.Subject.RunID, CreationEventID: c.member.CreationEventID, ConfigFingerprint: c.member.Subject.ConfigFingerprint}
			raw, e := canonicaljson.Marshal(payload)
			if e != nil {
				return e
			}
			if e = require(); e != nil {
				return e
			}
			req.binding.out.Children = append(req.binding.out.Children, goalDAGScopedNativeBindingChildReceiptV1{TaskID: c.original.ID, WorkflowID: id})
			out := &req.binding.out.Children[len(req.binding.out.Children)-1]
			path := workflowDBPath(c.child.scope.StateDir, c.child.hash)
			info, e := os.Lstat(path)
			if e != nil || !goalDAGNativeWorkflowSameV1(c.child.databaseFiles[1], info) {
				return ErrTaskConflict
			}
			started, e := workflowsqlite.AppendGoalDAGNativeSelectedFirstWorkerV1(ctx, path, info, workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: st.created.EventHash}, workflow.EventDraft{WorkflowID: id, WorkspaceHash: c.child.hash, Type: workflow.EventStepStarted, OccurredAt: time.Now().UTC(), Payload: raw}, st.definitionJSON)
			out.AttemptedStartedEventID, out.AttemptedStartedEventHash = started.EventID, started.EventHash
			if e != nil {
				return e
			}
			st.started = started
			if e = goalDAGNativeScopedCreatedExactV1(ctx, c, st); e != nil {
				return e
			}
			out.BindingConfirmed = true
			if req.binding.afterBind != nil {
				if e = req.binding.afterBind(c.original.ID, j+1); e != nil {
					return e
				}
			}
			if e = checkAll(); e != nil {
				return e
			}
			return require()
		}()
		if e != nil {
			return e
		}
	}
	if e = checkAll(); e != nil {
		return e
	}
	for _, st := range req.states {
		if st.started.Seq != 2 {
			return ErrTaskConflict
		}
	}
	req.binding.out.AllBound = true
	if req.binding.draft != nil {
		return s.buildNativeScopedBoundBirthDraftsV1(ctx, p, req)
	}
	return nil
}
