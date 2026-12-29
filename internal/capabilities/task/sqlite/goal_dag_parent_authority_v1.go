package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

// 旧信封不能隐藏新保留字段（包括 null、大小写变体及被后续键覆盖的原 schema10）。
func hasGoalDAGParentAuthorityJSONFieldV1(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, e := d.Token(); e != nil || token != json.Delim('{') {
		return true
	}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return true
		}
		key, ok := k.(string)
		if !ok {
			return true
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return true
		}
		if strings.EqualFold(key, "goal_dag_parent_authority_v1") {
			return true
		}
		if strings.EqualFold(key, "schema_version") {
			var v int
			if json.Unmarshal(value, &v) == nil && v == task.GoalDAGParentCapacitySchemaVersionV1 {
				return true
			}
		}
	}
	return false
}

// 文件 pin 是既有原路径的物理观察，不是授予或冷恢复执行许可。App 必须
// 提供已选择的原父作用域与持有的原 workspace 租约。
type GoalDAGParentCapacityPinV1 struct {
	path      string
	file, dir os.FileInfo
}

func ObserveGoalDAGParentCapacityPinV1(path string, expected os.FileInfo) (GoalDAGParentCapacityPinV1, error) {
	var zero GoalDAGParentCapacityPinV1
	if expected == nil || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return zero, task.ErrConflict
	}
	file, e := coldTaskFile(path)
	if e != nil || !os.SameFile(expected, file) || expected.Mode() != file.Mode() {
		return zero, errors.Join(task.ErrConflict, e)
	}
	dir, e := os.Lstat(filepath.Dir(path))
	if e != nil || !goalDAGParentPrivateIdentityV1(file, dir) {
		return zero, errors.Join(task.ErrConflict, e)
	}
	pin := GoalDAGParentCapacityPinV1{path: path, file: file, dir: dir}
	if e = pin.live(); e != nil {
		return zero, e
	}
	return pin, nil
}
func (p GoalDAGParentCapacityPinV1) live() error {
	if p.file == nil || p.dir == nil || p.path == "" {
		return task.ErrConflict
	}
	real, e := filepath.EvalSymlinks(p.path)
	if e != nil || real != p.path {
		return errors.Join(task.ErrConflict, e)
	}
	f, e := os.Lstat(p.path)
	if e != nil || !f.Mode().IsRegular() || !os.SameFile(p.file, f) || f.Mode() != p.file.Mode() {
		return errors.Join(task.ErrConflict, e)
	}
	d, e := os.Lstat(filepath.Dir(p.path))
	if e != nil || !d.IsDir() || !os.SameFile(p.dir, d) || d.Mode() != p.dir.Mode() || !goalDAGParentPrivateIdentityV1(f, d) {
		return errors.Join(task.ErrConflict, e)
	}
	return nil
}
func (p GoalDAGParentCapacityPinV1) cold() (os.FileInfo, error) {
	if e := p.live(); e != nil {
		return nil, e
	}
	f, e := coldTaskFile(p.path)
	if e != nil || !os.SameFile(p.file, f) || f.Mode() != p.file.Mode() || !goalDAGParentPrivateIdentityV1(f, p.dir) {
		return nil, errors.Join(task.ErrConflict, e)
	}
	return f, nil
}
func readGoalDAGParentCapacityRowV1(ctx context.Context, tx *sql.Tx, id task.ID) (task.Task, []byte, error) {
	var rev uint64
	var size int64
	var raw []byte
	e := tx.QueryRowContext(ctx, `SELECT revision,length(body),CASE WHEN typeof(body)='blob' AND length(body)<=? THEN body ELSE NULL END FROM tasks WHERE id=?`, goalAggregateMaxRowBytesV1, id).Scan(&rev, &size, &raw)
	if e != nil {
		return task.Task{}, nil, errors.Join(task.ErrConflict, e)
	}
	row, e := canonicalGoalAggregateRowV1(id, rev, size, raw)
	return row, raw, e
}

// ReadColdGoalDAGParentCapacityV1 returns the exact selected current canonical
// row for review. Optional revision+head must be both absent or both supplied.
// Even an exact cold match is not a dispatch/reacquire permit.
func ReadColdGoalDAGParentCapacityV1(ctx context.Context, pin GoalDAGParentCapacityPinV1, id task.ID, revision uint64, head string) (out task.Task, err error) {
	if ctx == nil || ctx.Err() != nil || id == "" || (revision == 0) != (head == "") || (head != "" && !contract.ValidEvidenceDigest(head)) {
		return out, task.ErrConflict
	}
	before, e := pin.cold()
	if e != nil {
		return out, e
	}
	db, e := sql.Open("sqlite", sqliteDSN(pin.path, "mode=ro&immutable=1"))
	if e != nil {
		return out, e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		ce := db.Close()
		after, ae := pin.cold()
		if ce != nil || ae != nil || ctx.Err() != nil || !os.SameFile(before, after) || before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
			out = task.Task{}
			err = errors.Join(err, task.ErrConflict, ce, ae, ctx.Err())
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e = verifyExistingTaskSchema(ctx, tx); e != nil {
		return out, e
	}
	current, _, e := readGoalDAGParentCapacityRowV1(ctx, tx, id)
	if e != nil || current.SchemaVersion != task.GoalDAGParentCapacitySchemaVersionV1 {
		return out, errors.Join(task.ErrConflict, e)
	}
	v, e := task.ReadGoalDAGParentCapacityV1(current)
	if e != nil || (revision != 0 && (current.Revision != revision || v.HeadDigest != head)) {
		return out, errors.Join(task.ErrConflict, e)
	}
	a := current.GoalDAGParentAuthority
	if e = requireGoalDAGParentTaskHistoryTxV1(ctx, tx, current.WorkspaceHash, id, a.Mandate.Graph.GoalRevision, a.Mandate.Graph.ParentTaskDigest, &current); e != nil {
		return out, e
	}
	if e = tx.Rollback(); e != nil {
		return out, e
	}
	return current, nil
}

var ErrGoalDAGParentCapacityCommitUnconfirmedV1 = errors.New("original parent capacity row commit unconfirmed; no retry or live permit")

type GoalDAGParentCapacityCommitV1 struct {
	AttemptedRevision uint64
	AttemptedHead     string
	Confirmed         bool
	Current           task.Task
}

func goalDAGParentCapacityFreshV1(t task.Task, now time.Time) bool {
	if t.GoalDAGParentAuthority == nil {
		return false
	}
	m := t.GoalDAGParentAuthority.Mandate
	return !now.Before(m.ApprovedAt) && now.Before(m.ExpiresAt) && !now.Before(t.UpdatedAt) && now.Sub(t.UpdatedAt) <= task.GoalDAGParentCapacityMaxActivationDelayV1 &&
		(len(t.GoalDAGParentAuthority.Events) != 0 || now.Sub(m.ApprovedAt) <= task.GoalDAGParentCapacityMaxActivationDelayV1)
}

// CommitGoalDAGParentCapacityV1 is the sole reserved parent row CAS. The
// candidate must be independently authenticated/observed by future App; this
// storage operation performs no child preparation, effect or acceptance.
func CommitGoalDAGParentCapacityV1(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGParentCapacityObservedV1(ctx, pin, prior, next, nil)
}
func commitGoalDAGParentCapacityObservedV1(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task, afterCommit func() error) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGParentCapacityModeV2(ctx, pin, prior, next, parentCapacityLegacyModeV2, afterCommit)
}

// CommitGoalDAGNativeWindowDeclarationV2 stores only the exact new parent mode.
// The structural candidate is not authenticated user consent or any child authority.
func CommitGoalDAGNativeWindowDeclarationV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGNativeWindowDeclarationObservedV2(ctx, pin, prior, next, nil)
}
func commitGoalDAGNativeWindowDeclarationObservedV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task, afterCommit func() error) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGParentCapacityModeV2(ctx, pin, prior, next, parentCapacityWindowDeclarationModeV2, afterCommit)
}

// CommitGoalDAGNativeWindowInitialSelectionV2 stores only the real deterministic
// selected window fact, not child or execution authority.
func CommitGoalDAGNativeWindowInitialSelectionV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGNativeWindowInitialSelectionObservedV2(ctx, pin, prior, next, nil)
}
func commitGoalDAGNativeWindowInitialSelectionObservedV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task, afterCommit func() error) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGParentCapacityModeV2(ctx, pin, prior, next, parentCapacityWindowInitialSelectionModeV2, afterCommit)
}

// CommitGoalDAGNativeWindowClaimV2 stores a single actual selected member reservation only.
func CommitGoalDAGNativeWindowClaimV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGNativeWindowClaimObservedV2(ctx, pin, prior, next, nil)
}
func commitGoalDAGNativeWindowClaimObservedV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task, afterCommit func() error) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGParentCapacityModeV2(ctx, pin, prior, next, parentCapacityWindowClaimModeV2, afterCommit)
}

// CommitGoalDAGNativeWindowScopeIssueIntentV2 stores a single factual
// selected-window issue intent. It authenticates no user, opens no scope
// ledger and grants no capability.
func CommitGoalDAGNativeWindowScopeIssueIntentV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGNativeWindowScopeIssueObservedV2(ctx, pin, prior, next, nil)
}
func commitGoalDAGNativeWindowScopeIssueObservedV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task, afterCommit func() error) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGParentCapacityModeV2(ctx, pin, prior, next, parentCapacityWindowScopeIssueModeV2, afterCommit)
}

// CommitGoalDAGNativeWindowScopeBindV2 records factual exact original
// genesis pin/head. The generic Task store never opens a workflow ledger;
// a future private App owner must independently prove that physical source.
func CommitGoalDAGNativeWindowScopeBindV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGNativeWindowScopeBindObservedV2(ctx, pin, prior, next, nil)
}
func commitGoalDAGNativeWindowScopeBindObservedV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task, afterCommit func() error) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGParentCapacityModeV2(ctx, pin, prior, next, parentCapacityWindowScopeBindModeV2, afterCommit)
}

// CommitGoalDAGNativeWindowBoundBirthV2 stores exactly the factual original
// first Window birth7 following bound6. It cannot authenticate child/ledger
// evidence, grant permission, or dispatch a Worker or Reviewer.
func CommitGoalDAGNativeWindowBoundBirthV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGNativeWindowBoundBirthObservedV2(ctx, pin, prior, next, nil)
}
func commitGoalDAGNativeWindowBoundBirthObservedV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task, afterCommit func() error) (GoalDAGParentCapacityCommitV1, error) {
	return commitGoalDAGParentCapacityModeV2(ctx, pin, prior, next, parentCapacityWindowBoundBirthModeV2, afterCommit)
}

type parentCapacityCASModeV2 uint8

const (
	parentCapacityLegacyModeV2 parentCapacityCASModeV2 = iota
	parentCapacityWindowDeclarationModeV2
	parentCapacityWindowInitialSelectionModeV2
	parentCapacityWindowClaimModeV2
	parentCapacityWindowScopeIssueModeV2
	parentCapacityWindowScopeBindModeV2
	parentCapacityWindowBoundBirthModeV2
)

// Explicit storage modes share the same pinned transaction and readback;
// callers cannot inject an arbitrary validator.
func commitGoalDAGParentCapacityModeV2(ctx context.Context, pin GoalDAGParentCapacityPinV1, prior, next task.Task, casMode parentCapacityCASModeV2, afterCommit func() error) (out GoalDAGParentCapacityCommitV1, err error) {
	validate := task.ValidateGoalDAGParentCapacityTransitionV1
	switch casMode {
	case parentCapacityLegacyModeV2:
	case parentCapacityWindowDeclarationModeV2:
		validate = task.ValidateGoalDAGNativeWindowDeclarationTransitionV2
	case parentCapacityWindowInitialSelectionModeV2:
		validate = task.ValidateGoalDAGNativeWindowInitialSelectionTransitionV2
	case parentCapacityWindowClaimModeV2:
		validate = task.ValidateGoalDAGNativeWindowClaimTransitionV2
	case parentCapacityWindowScopeIssueModeV2:
		validate = task.ValidateGoalDAGNativeWindowScopeIssueTransitionV2
	case parentCapacityWindowScopeBindModeV2:
		validate = task.ValidateGoalDAGNativeWindowScopeBindTransitionV2
	case parentCapacityWindowBoundBirthModeV2:
		validate = task.ValidateGoalDAGNativeWindowBoundBirthTransitionV2
	default:
		return out, task.ErrConflict
	}
	// The narrower reviewed policy must be live at every native CAS barrier;
	// the historical event remains readable after expiry, but cannot confirm or
	// restore a live declaration after an unconfirmed commit.
	fresh := func(now time.Time) bool {
		if !goalDAGParentCapacityFreshV1(next, now) {
			return false
		}
		if casMode == parentCapacityLegacyModeV2 {
			return true
		}
		a := next.GoalDAGParentAuthority
		if a == nil || len(a.Events) == 0 || a.Events[0].Kind != task.GoalDAGParentNativeWindowDeclaredV2 || a.Events[0].WindowV2 == nil {
			return false
		}
		policy := a.Events[0].WindowV2
		if now.Before(policy.ApprovedAt) || !now.Before(policy.ExpiresAt) {
			return false
		}
		switch casMode {
		case parentCapacityWindowDeclarationModeV2:
			return len(a.Events) == 1 && now.Sub(policy.ApprovedAt) <= task.GoalDAGParentCapacityMaxActivationDelayV1
		case parentCapacityWindowInitialSelectionModeV2:
			// The policy was already declared at its reviewed age. Deterministic
			// selection may use its still-active TTL, with a fresh native event.
			return len(a.Events) == 2 && a.Events[1].Kind == task.GoalDAGParentNativeWindowInitialSelectedV2 && a.Events[1].WindowSelectionV2 != nil
		case parentCapacityWindowClaimModeV2:
			return len(a.Events) >= 3 && a.Events[len(a.Events)-1].Kind == task.GoalDAGParentNativeWindowClaimedV2 && a.Events[len(a.Events)-1].WindowClaimV2 != nil
		case parentCapacityWindowScopeIssueModeV2:
			tail := a.Events[len(a.Events)-1]
			return tail.Kind == task.GoalDAGParentNativeWindowScopeIssueIntentV2 && tail.WindowScopeIssueV2 != nil && task.GoalDAGNativeWindowScopeIssueCurrentV2(*tail.WindowScopeIssueV2, now)
		case parentCapacityWindowScopeBindModeV2:
			if len(a.Events) < 5 {
				return false
			}
			tail, issue := a.Events[len(a.Events)-1], a.Events[len(a.Events)-2]
			return tail.Kind == task.GoalDAGParentNativeWindowScopeBoundV2 && tail.WindowScopeBindV2 != nil && issue.Kind == task.GoalDAGParentNativeWindowScopeIssueIntentV2 && issue.WindowScopeIssueV2 != nil && task.GoalDAGNativeWindowScopeIssueCurrentV2(*issue.WindowScopeIssueV2, now)
		case parentCapacityWindowBoundBirthModeV2:
			// Original bound age and reviewed scope issue/grant deadline
			// remain current on every existing CAS freshness barrier. A
			// newly timestamped factual birth cannot refresh either scope.
			if len(a.Events) != 7 || prior.GoalDAGParentAuthority == nil || len(prior.GoalDAGParentAuthority.Events) != 6 || now.Before(prior.UpdatedAt) || now.Sub(prior.UpdatedAt) > task.GoalDAGParentCapacityMaxActivationDelayV1 {
				return false
			}
			birth, bind, issue := a.Events[6], a.Events[5], a.Events[4]
			return birth.Kind == task.GoalDAGParentNativeWindowBoundBirthConfirmedV2 && birth.WindowBirthV2 != nil && bind.Kind == task.GoalDAGParentNativeWindowScopeBoundV2 && bind.WindowScopeBindV2 != nil && issue.Kind == task.GoalDAGParentNativeWindowScopeIssueIntentV2 && issue.WindowScopeIssueV2 != nil && task.GoalDAGNativeWindowScopeIssueCurrentV2(*issue.WindowScopeIssueV2, now)
		default:
			return false
		}
	}
	if ctx == nil || ctx.Err() != nil || validate(prior, next, false) != nil || !fresh(time.Now().UTC()) {
		return out, task.ErrConflict
	}
	before, e := pin.cold()
	if e != nil {
		return out, e
	}
	v, e := task.ReadGoalDAGParentCapacityV1(next)
	if e != nil {
		return out, e
	}
	if prior.HasGoalDAGParentAuthorityV1() {
		pv, pe := task.ReadGoalDAGParentCapacityV1(prior)
		if pe != nil {
			return out, pe
		}
		observed, pe := ReadColdGoalDAGParentCapacityV1(ctx, pin, prior.ID, prior.Revision, pv.HeadDigest)
		if pe != nil || !reflect.DeepEqual(observed, prior) {
			return out, errors.Join(task.ErrConflict, pe)
		}
	} else {
		d, de := task.GoalDAGChildTaskDigestV1(prior)
		if de != nil {
			return out, de
		}
		if e = RequireColdGoalDAGParentTaskHistoryClearV1(ctx, pin.path, before, prior.WorkspaceHash, prior.ID, prior.Revision, d); e != nil {
			return out, e
		}
	}
	want, e := json.Marshal(prior)
	if e != nil || len(want) > goalAggregateMaxRowBytesV1 {
		return out, errors.Join(task.ErrConflict, e)
	}
	body, e := json.Marshal(next)
	if e != nil || len(body) > goalAggregateMaxRowBytesV1 {
		return out, errors.Join(task.ErrConflict, e)
	}
	store, e := OpenExistingPinned(ctx, pin.path, before)
	if e != nil {
		return out, e
	}
	defer store.Close()
	tx, e := store.db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e = verifyExistingTaskSchema(ctx, tx); e != nil {
		return out, e
	}
	var mode string
	var syncLevel int
	if e = tx.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); e != nil || strings.ToLower(mode) != "delete" {
		return out, errors.Join(task.ErrConflict, e)
	}
	if e = tx.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&syncLevel); e != nil || syncLevel != 2 {
		return out, errors.Join(task.ErrConflict, e)
	}
	saved, raw, e := readGoalDAGParentCapacityRowV1(ctx, tx, prior.ID)
	if e != nil || !reflect.DeepEqual(saved, prior) || !bytes.Equal(raw, want) || validate(saved, next, false) != nil {
		return out, errors.Join(task.ErrConflict, e)
	}
	a := next.GoalDAGParentAuthority
	var reserved *task.Task
	if prior.HasGoalDAGParentAuthorityV1() {
		reserved = &saved
	}
	if e = requireGoalDAGParentTaskHistoryTxV1(ctx, tx, prior.WorkspaceHash, prior.ID, a.Mandate.Graph.GoalRevision, a.Mandate.Graph.ParentTaskDigest, reserved); e != nil {
		return out, e
	}
	if e = pin.live(); e != nil || ctx.Err() != nil || !fresh(time.Now().UTC()) {
		return out, errors.Join(task.ErrConflict, e, ctx.Err())
	}
	result, e := tx.ExecContext(ctx, `UPDATE tasks SET revision=?,body=? WHERE id=? AND revision=? AND body=?`, next.Revision, body, prior.ID, prior.Revision, raw)
	if e != nil {
		return out, e
	}
	n, e := result.RowsAffected()
	if e != nil || n != 1 {
		return out, errors.Join(task.ErrConflict, e)
	}
	if e = pin.live(); e != nil || ctx.Err() != nil || !fresh(time.Now().UTC()) {
		return out, errors.Join(task.ErrConflict, e, ctx.Err())
	}
	out.AttemptedRevision, out.AttemptedHead = next.Revision, v.HeadDigest
	if e = tx.Commit(); e != nil {
		return out, errors.Join(ErrGoalDAGParentCapacityCommitUnconfirmedV1, e)
	}
	if e = store.Close(); e != nil {
		return out, errors.Join(ErrGoalDAGParentCapacityCommitUnconfirmedV1, e)
	}
	if afterCommit != nil {
		if e = afterCommit(); e != nil {
			return out, errors.Join(ErrGoalDAGParentCapacityCommitUnconfirmedV1, e)
		}
	}
	cold, e := ReadColdGoalDAGParentCapacityV1(ctx, pin, next.ID, next.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, next) || !fresh(time.Now().UTC()) {
		return out, errors.Join(ErrGoalDAGParentCapacityCommitUnconfirmedV1, e)
	}
	out.Confirmed = true
	out.Current = cold
	return out, nil
}
