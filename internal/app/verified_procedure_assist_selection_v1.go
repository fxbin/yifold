//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Private host selection callback, not a public/client proof. No tool,
// model, effect, acceptance or automatic source authorization is produced.
type verifiedProcedureAssistReviewV1 func(context.Context, verifiedProcedurePreparedReceiptV1, string) (string, error)

type verifiedProcedureAssistSelectionOutcomeV1 struct {
	Attempted       bool
	Reserved        bool
	IntentDigest    string
	SourcePinDigest string
	Task            task.Task
}

// The private callback sees only the exact bounded reviewed material. It runs
// outside the original lease. The selection is burned even on denial/timeouts.
func (service Service) reserveVerifiedProcedureAssistV1(ctx context.Context, c *verifiedProcedurePreparedSelectionV1, review verifiedProcedureAssistReviewV1) (verifiedProcedureAssistSelectionOutcomeV1, error) {
	return service.reserveVerifiedProcedureAssistWithCreateV1(ctx, c, review, nil)
}
func (service Service) reserveVerifiedProcedureAssistWithCreateV1(ctx context.Context, c *verifiedProcedurePreparedSelectionV1, review verifiedProcedureAssistReviewV1, create *verifiedProcedureAssistCreateRequestV1) (out verifiedProcedureAssistSelectionOutcomeV1, err error) {
	fail := func(e error) (verifiedProcedureAssistSelectionOutcomeV1, error) {
		return out, errors.Join(ErrRunExperiencePreviewV1, e)
	}
	if c == nil || c.self != c || !c.used.CompareAndSwap(false, true) || review == nil || ctx == nil || ctx.Err() != nil {
		return fail(nil)
	}
	if create != nil && (create.self != create || create.selection != c || create.root != nil) {
		return fail(nil)
	}

	observed, e := observeGoalDAGScopeV1(c.scope)
	if e != nil || observed.pinDatabases(true) != nil || observed.configFingerprint != c.reference.Target.ConfigDigest {
		return fail(e)
	}
	tpath := c.scope.databasePath(observed.hash)
	wpath := workflowDBPath(c.scope.StateDir, observed.hash)
	lp := workspaceLockPath(c.scope.StateDir, observed.hash)
	initial, e := lock.AcquireExistingPinned(lp, c.lockPin)
	if e != nil {
		return fail(e)
	}
	var sourcePins *verifiedProcedureSourcePinsV1
	defer func() {
		if sourcePins != nil {
			sourcePins.close()
		}
	}()
	preview, material, tpin, wpin, e := func() (retReceipt verifiedProcedurePreparedReceiptV1, retMaterial string, retTaskPin, retWorkflowPin os.FileInfo, retErr error) {
		defer func() {
			if released := initial.Release(); released != nil {
				retErr = errors.Join(retErr, ErrRunExperiencePreviewV1, released)
			}
		}()
		var zero verifiedProcedurePreparedReceiptV1
		t, e := experienceColdFileV1(tpath)
		if e != nil {
			return zero, "", nil, nil, e
		}
		w, e := experienceColdFileV1(wpath)
		if e != nil {
			return zero, "", nil, nil, e
		}
		r, m, e := service.readVerifiedProcedurePreparedHeldV1(ctx, c, initial, nil, &sourcePins)
		if e != nil || initial.RequireExistingPinned(lp, c.lockPin) != nil || observed.recheck() != nil || !experienceFileUnchangedV1(tpath, t) || !experienceFileUnchangedV1(wpath, w) {
			return zero, "", nil, nil, errors.Join(ErrRunExperiencePreviewV1, e)
		}
		if create != nil && (!verifiedProcedureCreateWorkflowPrivateV1(wpath, w) || create.captureRoot(c, sourcePins, initial, r.WorkflowID) != nil) {
			return zero, "", nil, nil, ErrRunExperiencePreviewV1
		}
		return r, m, t, w, nil
	}()
	if e != nil || sourcePins == nil {
		return fail(e)
	}
	deadline := time.Now().UTC().Add(5 * time.Minute)
	if c.reference.CandidateExpiresAt.Before(deadline) {
		deadline = c.reference.CandidateExpiresAt
	}
	if c.reference.Topic != nil && c.reference.Topic.ExpiresAt.Before(deadline) {
		deadline = c.reference.Topic.ExpiresAt
	}
	if !deadline.After(time.Now().UTC()) {
		return fail(nil)
	}
	reviewCtx, cancel := context.WithDeadline(ctx, deadline)
	reviewed, e := review(reviewCtx, preview, material)
	reviewErr := reviewCtx.Err()
	cancel()
	selected := time.Now().UTC()
	if e != nil || reviewErr != nil || ctx.Err() != nil || reviewed != preview.Digest || !selected.Before(deadline) {
		return fail(e)
	}
	if create != nil {
		// An explicit selection has happened, but stale original source must
		// be rejected before creating the prospective workflow lock. This
		// read-only original workspace lease is released BEFORE acquiring
		// workflow→workspace in the established order.
		pre, e := lock.AcquireExistingPinned(lp, c.lockPin)
		if e != nil {
			return fail(e)
		}
		fresh := func() (valid bool) {
			defer func() {
				if pre.Release() != nil {
					valid = false
				}
			}()
			if pre.RequireExistingPinned(lp, c.lockPin) != nil || !create.rootCurrent() || observed.recheck() != nil || !experienceFileUnchangedV1(tpath, tpin) || !experienceFileUnchangedV1(wpath, wpin) || !sourcePins.current(ctx, pre, nil) || !time.Now().UTC().Before(deadline) {
				return false
			}
			r, m, e := service.readVerifiedProcedurePreparedHeldV1(ctx, c, pre, nil, nil)
			return e == nil && r == preview && m == material && sourcePins.current(ctx, pre, nil) && create.rootCurrent()
		}()
		if !fresh {
			return fail(nil)
		}
		wf, e := create.acquireWorkflow(ctx, deadline)
		if e != nil {
			return fail(e)
		}
		defer func() {
			if releaseErr := wf.Release(); releaseErr != nil {
				create.outcome.SourceReadbackConfirmed = false
				out.Reserved = false
				out.SourcePinDigest = ""
				out.Task = task.Task{}
				err = errors.Join(err, ErrRunExperiencePreviewV1, releaseErr)
			}
		}()
	}
	held, e := lock.AcquireExistingPinned(lp, c.lockPin)
	if e != nil {
		return fail(e)
	}
	defer func() {
		if releaseErr := held.Release(); releaseErr != nil {
			if create != nil {
				create.outcome.SourceReadbackConfirmed = false
			}
			out.Reserved = false
			out.SourcePinDigest = ""
			out.Task = task.Task{}
			err = errors.Join(err, ErrRunExperiencePreviewV1, releaseErr)
		}
	}()
	current := func() bool {
		return ctx.Err() == nil && held.RequireExistingPinned(lp, c.lockPin) == nil && observed.recheck() == nil && experienceFileUnchangedV1(wpath, wpin) && (create == nil || create.workflowCurrent(ctx, deadline))
	}
	if !current() || !experienceFileUnchangedV1(tpath, tpin) || !sourcePins.current(ctx, held, nil) {
		return fail(nil)
	}
	fresh, freshMaterial, e := service.readVerifiedProcedurePreparedHeldV1(ctx, c, held, nil, nil)
	if e != nil || fresh != preview || freshMaterial != material {
		return fail(e)
	}
	row, assignments, e := tasksqlite.ReadColdTask(ctx, tpath, c.target)
	if e != nil || len(assignments) != 0 || row.Revision != preview.PreparedRevision {
		return fail(e)
	}
	// Convert the byte-exact B204 wire receipt to the independent native
	// domain contract; validation re-derives both prior Task/binding digests.
	r := task.VerifiedProcedurePreparedReviewV1{Version: preview.Version, ReviewOnly: preview.ReviewOnly, TaskID: preview.TaskID, OriginalRevision: preview.OriginalRevision, PreparedRevision: preview.PreparedRevision, WorkflowID: string(preview.WorkflowID), PreparedTaskDigest: preview.PreparedTaskDigest, PreparedBindingDigest: preview.PreparedBindingDigest, PlanDigest: preview.PlanDigest, ReferenceDigest: preview.ReferenceDigest, ProcedureDigest: preview.ProcedureDigest, ChoiceArtifactDigest: preview.ChoiceArtifactDigest, MaterialSHA256: preview.MaterialSHA256, MaterialBytes: preview.MaterialBytes, Digest: preview.Digest}
	intent := task.VerifiedProcedureAssistIntentV1{Version: 1, Receipt: r, PreparedUpdatedAt: row.UpdatedAt, SelectedAt: selected, ExpiresAt: deadline, ScopeDigest: c.reference.ScopeDigest}
	// Actual original physical project membership has already been re-observed
	// in the held B204 source verifier; the scope hash is not a path grant.
	if e = row.ReserveVerifiedProcedureAssistV1(intent); e != nil {
		return fail(e)
	}
	if !current() || !experienceFileUnchangedV1(tpath, tpin) || !sourcePins.current(ctx, held, nil) || !time.Now().UTC().Before(deadline) {
		return fail(nil)
	}
	result, e := tasksqlite.CommitVerifiedProcedureAssistSelectionV1(ctx, tpath, tpin, row)
	out.Attempted = result.Attempted
	out.IntentDigest = result.IntentDigest
	if e != nil || !result.Confirmed {
		return fail(e)
	}
	// Re-read all accepted source evidence in the NEW committed Task DB state.
	// Never reuse old DB stability proof across a legitimate target CAS.
	post, e := experienceColdFileV1(tpath)
	if e != nil || !os.SameFile(post, tpin) || post.Mode() != tpin.Mode() || !current() || !sourcePins.current(ctx, held, post) {
		return fail(e)
	}
	actual := result.Current
	proof, actualMaterial, e := service.readVerifiedProcedurePreparedHeldV1(ctx, c, held, &actual, nil)
	if e != nil || proof != preview || actualMaterial != material || !current() || !experienceFileUnchangedV1(tpath, post) || !sourcePins.current(ctx, held, post) || !time.Now().UTC().Before(deadline) {
		return fail(e)
	}
	if !reflect.DeepEqual(actual.WorkflowBinding.VerifiedProcedureAssist, &intent) {
		return fail(nil)
	}
	out.Reserved = true
	out.SourcePinDigest = sourcePins.digest
	out.Task = actual
	if create != nil {
		if e = service.createVerifiedProcedureAssistHeldV1(ctx, create, c, sourcePins, held, actual, post, wpin, preview, material); e != nil {
			return fail(e)
		}
	}
	return out, nil
}
