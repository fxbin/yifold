//go:build darwin || linux

// Original prospectively reviewed scope-only cohort; birth facts only.
// No parent birth publication, first model send, Boot, acceptance or retry.
package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

var errGoalDAGScopedBirthPairHoldV1 = errors.New("original native scoped Journal birth retained; do not retry or dispatch")

type goalDAGScopedBirthPairChildReceiptV1 struct {
	TaskID                 task.ID
	RunID                  domain.RunID
	Initialized, Confirmed bool
	Attempted              [2]domain.Event
}
type goalDAGScopedBirthPairResultV1 struct {
	ReviewOnly, AllPairsBorn bool
	Artifacts                goalDAGScopedBirthArtifactResultV1
	Children                 []goalDAGScopedBirthPairChildReceiptV1
}
type goalDAGScopedBirthPairRequestV1 struct {
	out         *goalDAGScopedBirthPairResultV1
	original    *goalDAGParentScopedOwnerV1
	attempted   bool
	checkpoint  func(string, task.ID) error
	publication *goalDAGScopedBirthPublishRequestV1
}
type goalDAGScopedBirthPairChildV1 struct {
	pin       journalsqlite.GoalDAGNativeSelectedBirthPinV1
	fact      goalDAGScopedBirthDraftFactV1
	confirmed bool
}

func (s Service) claimPrepareAttachBindBirthNativeScopedCohortV1(ctx context.Context, o *goalDAGParentScopedOwnerV1) (goalDAGScopedBirthPairResultV1, error) {
	return s.claimPrepareAttachBindBirthNativeScopedCohortObservedV1(ctx, o, nil)
}
func (s Service) claimPrepareAttachBindBirthNativeScopedCohortObservedV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, checkpoint func(string, task.ID) error) (out goalDAGScopedBirthPairResultV1, err error) {
	out.ReviewOnly = true
	aout := &out.Artifacts
	aout.ReviewOnly = true
	aout.Draft.ReviewOnly = true
	aout.Draft.Binding.ReviewOnly = true
	aout.Draft.Binding.Attachment.ReviewOnly = true
	a := &goalDAGScopedBirthArtifactRequestV1{out: aout, original: o, pair: &goalDAGScopedBirthPairRequestV1{out: &out, original: o, checkpoint: checkpoint}}
	defer a.close()
	req := &goalDAGScopedNativeAttachRequestV1{out: &aout.Draft.Binding.Attachment, binding: &goalDAGScopedNativeBindRequestV1{out: &aout.Draft.Binding, draft: &goalDAGScopedBirthDraftRequestV1{out: &aout.Draft, artifact: a}}}
	aout.Draft.Binding.Attachment.Preparation, err = s.claimPrepareNativeScopedCohortInlineV1(ctx, o, nil, nil, req)
	return out, err
}
func goalDAGScopedPairRequestV1(req *goalDAGScopedNativeAttachRequestV1) *goalDAGScopedBirthPairRequestV1 {
	if req == nil || req.binding == nil || req.binding.draft == nil || req.binding.draft.artifact == nil {
		return nil
	}
	return req.binding.draft.artifact.pair
}
func (r *goalDAGScopedBirthPairRequestV1) observe(stage string, id task.ID) error {
	if r.checkpoint != nil {
		return r.checkpoint(stage, id)
	}
	return nil
}

// Every original namespace is observed, not inferred from one path. This
// preclaim observation does not initialize/allocate a Journal.
func (s Service) preflightNativeScopedBirthPairsV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, children []goalDAGNativeSelectedChildFactsV1, req *goalDAGScopedNativeAttachRequestV1) error {
	r := goalDAGScopedPairRequestV1(req)
	if r == nil || r.original != o || r.out == nil || r.attempted || r.out.AllPairsBorn || len(r.out.Children) != 0 || len(req.states) != len(children) {
		return ErrTaskConflict
	}
	for j, c := range children {
		st := &req.states[j]
		if st.taskID != c.original.ID || st.birth != nil || st.dirs[2] == nil || c.child.recheck() != nil || !goalDAGSelectedLockCurrentV1(c.lockPath(), c.locker) {
			return ErrTaskConflict
		}
		if e := journalsqlite.RequireAbsentGoalDAGNativeSelectedBirthJournalV1(ctx, filepath.Dir(goalDAGWorkerJournalPathV1(c.child)), st.dirs[2]); e != nil {
			return e
		}
	}
	return nil
}

// Original attachment checker retains its old no-Journal predicate for nil
// birth state. Only an inline complete all-bound cohort sets local birth state.
func goalDAGScopedBirthJournalCurrentV1(ctx context.Context, c *goalDAGNativeSelectedChildFactsV1, st *goalDAGScopedNativeAttachedChildFactsV1) error {
	if st.birth == nil {
		return goalDAGAttachmentNoJournalV1(c.child)
	}
	if st.started.Seq != 2 || st.attached.ID != c.original.ID {
		return ErrTaskConflict
	}
	path := goalDAGWorkerJournalPathV1(c.child)
	b := st.birth
	if b.pin.File == nil {
		if b.confirmed || b.pin.Directory != nil || b.fact.TaskID != "" {
			return ErrTaskConflict
		}
		return journalsqlite.RequireAbsentGoalDAGNativeSelectedBirthJournalV1(ctx, filepath.Dir(path), st.dirs[2])
	}
	if !goalDAGScopedSamePinsV1([3]os.FileInfo{st.dirs[0], st.dirs[1], b.pin.Directory}, st.dirs) {
		return ErrTaskConflict
	}
	if !b.confirmed {
		if b.fact.TaskID != "" {
			return ErrTaskConflict
		}
		return journalsqlite.RequireColdEmptyGoalDAGNativeSelectedBirthJournalV1(ctx, path, b.pin)
	}
	if b.fact.TaskID != st.taskID || validateGoalDAGScopedBirthDraftFactsV1(b.fact) != nil {
		return ErrTaskConflict
	}
	actual, e := journalsqlite.ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(ctx, path, b.pin, b.fact.Events, b.fact.Route)
	if e != nil || !reflect.DeepEqual(actual, b.fact.Events) {
		return errors.Join(ErrTaskConflict, e)
	}
	return nil
}

// A complete local birth prefix, at most one initialized empty Journal, then
// literal absence. An original attached-only prefix has all nil birth state.
func goalDAGScopedBirthPrefixV1(states []goalDAGScopedNativeAttachedChildFactsV1) error {
	if len(states) == 0 {
		return ErrTaskConflict
	}
	selected := states[0].birth != nil
	tail := false
	for _, st := range states {
		b := st.birth
		if (b != nil) != selected {
			return ErrTaskConflict
		}
		if b == nil {
			continue
		}
		if st.started.Seq != 2 || st.attached.ID == "" {
			return ErrTaskConflict
		}
		if b.confirmed {
			if tail || b.pin.File == nil {
				return ErrTaskConflict
			}
		} else {
			if tail && b.pin.File != nil {
				return ErrTaskConflict
			}
			tail = true
		}
	}
	return nil
}
func (s Service) recheckNativeScopedBirthPairsV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, req *goalDAGScopedNativeAttachRequestV1) error {
	r := goalDAGScopedPairRequestV1(req)
	if p == nil || r == nil || r.original != p.scopedOwner || !r.attempted || !req.binding.draft.artifact.out.Complete || goalDAGScopedBirthPrefixV1(req.states) != nil {
		return ErrTaskConflict
	}
	if e := s.recheckNativeScopedAttachmentChildrenV1(ctx, p, req.states); e != nil {
		return e
	}
	return s.recheckNativeScopedBirthArtifactsV1(ctx, p, req)
}
func (s Service) publishNativeScopedBirthPairsV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, req *goalDAGScopedNativeAttachRequestV1) (retErr error) {
	r := goalDAGScopedPairRequestV1(req)
	if r == nil || r.out == nil || p == nil || r.original != p.scopedOwner || r.attempted || r.out.AllPairsBorn || len(r.out.Children) != 0 || !req.binding.draft.artifact.out.Complete {
		return ErrTaskConflict
	}
	parent, _, _, n, e := goalDAGScopedNativeAttachParentV1(ctx, p)
	if e != nil || n != len(req.states) || n != len(req.binding.draft.artifact.states) || n != len(req.binding.draft.out.Children) {
		return ErrTaskConflict
	}
	// Set only local explicit phase; no saved/cold fact can create this request.
	for j := range req.states {
		if req.states[j].birth != nil || req.states[j].started.Seq != 2 {
			return ErrTaskConflict
		}
	}
	r.attempted = true
	defer func() {
		if !r.out.AllPairsBorn {
			retErr = errors.Join(retErr, errGoalDAGScopedBirthPairHoldV1)
		}
	}()
	for j := range req.states {
		req.states[j].birth = &goalDAGScopedBirthPairChildV1{}
	}
	checkAll := func() error { return s.recheckNativeScopedBirthPairsV1(ctx, p, req) }
	if e = checkAll(); e != nil {
		return e
	}
	if e = r.observe("before_all_pairs", ""); e != nil {
		return e
	}
	if e = checkAll(); e != nil {
		return e
	}
	for j := range req.states {
		c, st := p.child(j), &req.states[j]
		art := &req.binding.draft.artifact.states[j]
		original := req.binding.draft.out.Children[j]
		e = func() (err error) {
			wf, e := reacquireGoalDAGNativeSelectedWorkflowLockV1(ctx, c.child, st.created.WorkflowID, st.dirs, st.workflowLockDir, st.workflowLockFile)
			if e != nil {
				return e
			}
			defer func() { err = errors.Join(err, wf.Release()) }()
			lease, e := lock.AcquireExistingPinned(c.lockPath(), c.locker)
			if e != nil {
				return e
			}
			defer func() { err = errors.Join(err, lease.Release()) }()
			require := func() error { return errors.Join(wf.Require(ctx), lease.RequireExistingPinned(c.lockPath(), c.locker)) }
			if e = errors.Join(require(), checkAll()); e != nil {
				return e
			}
			r.out.Children = append(r.out.Children, goalDAGScopedBirthPairChildReceiptV1{TaskID: c.original.ID, RunID: domain.RunID(c.member.Subject.RunID)})
			out := &r.out.Children[len(r.out.Children)-1]
			path := goalDAGWorkerJournalPathV1(c.child)
			pin, e := journalsqlite.InitializeGoalDAGNativeSelectedBirthJournalV1(ctx, filepath.Dir(path), st.dirs[2])
			if e != nil {
				return e
			}
			st.birth.pin = pin
			if e = errors.Join(require(), checkAll()); e != nil {
				return e
			}
			out.Initialized = true
			if e = r.observe("after_init", c.original.ID); e != nil {
				return e
			}
			if e = errors.Join(require(), checkAll()); e != nil {
				return e
			}
			at := time.Now().UTC()
			fact, e := goalDAGScopedBirthDraftsV1(p, c, st, parent, at, at, original.Drafts[1].EventID)
			if e != nil || !reflect.DeepEqual(fact.Route, original.Route) || fact.ConfigRef != art.objects[0].Ref || fact.TaskRef != art.objects[1].Ref || !bytes.Equal(fact.ConfigJSON, art.objects[0].Raw) || !bytes.Equal(fact.TaskJSON, art.objects[1].Raw) || art.objects[0].FilePin == nil || art.objects[1].FilePin == nil {
				return errors.Join(ErrTaskConflict, e)
			}
			if e = errors.Join(require(), checkAll()); e != nil {
				return e
			}
			// B263 exclusively counts native schema empty in its own transaction and
			// returns the current post-append physical pin. Unknown retains original.
			res, e := journalsqlite.AppendGoalDAGNativeSelectedBirthPairV1(ctx, path, pin, fact.Drafts, fact.Route)
			out.Attempted = res.Events
			if e != nil || !reflect.DeepEqual(res.Events, fact.Events) || res.Pin.File == nil || res.Pin.Directory == nil {
				return errors.Join(ErrTaskConflict, e)
			}
			actual, e := journalsqlite.ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(ctx, path, res.Pin, fact.Events, fact.Route)
			if e != nil || !reflect.DeepEqual(actual, fact.Events) {
				return errors.Join(ErrTaskConflict, e)
			}
			st.birth.pin, st.birth.fact, st.birth.confirmed = res.Pin, fact, true
			if e = errors.Join(require(), checkAll()); e != nil {
				return e
			}
			out.Confirmed = true
			if e = r.observe("after_pair", c.original.ID); e != nil {
				return e
			}
			return errors.Join(require(), checkAll())
		}()
		if e != nil {
			return e
		}
	}
	if e = checkAll(); e != nil {
		return e
	}
	for _, st := range req.states {
		if !st.birth.confirmed {
			return ErrTaskConflict
		}
	}
	r.out.AllPairsBorn = true
	if r.publication != nil {
		if e = s.publishNativeScopedParentBirthV1(ctx, p, req); e != nil {
			return e
		}
		if r.publication.runtime != nil {
			return s.observeNativeScopedRuntimeOwnerV1(ctx, p, req, r.publication)
		}
	}
	return nil
}
