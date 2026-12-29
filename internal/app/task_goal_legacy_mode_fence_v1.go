// [INPUT]: 原工作区锁内已固定的 Goal 和修订。
// [OUTPUT]: 拒绝 DAG 模式和未知/损坏共享授权回执，不消费任何领取。
// [POS]: 保留旧版真实共享授权格式；不存在回执时不建立控制目录。
package app

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
)

var errLegacyGoalGrantModeV1 = fmt.Errorf("%w: goal grant mode blocks legacy execution", ErrTaskConflict)

// rejectLegacyGoalGrantModeV1 must be called under the same parent workspace
// lock used by DAG grant publication. The receipt filename is shared with
// deferred/sequence V1-V3. Do not infer a new mode from absence of a DAG claim.
func rejectLegacyGoalGrantModeV1(scope TaskScope, hash string, goal TaskID, revision uint64) error {
	if !validResidentDigest(hash) || goal == "" || revision == 0 {
		return errLegacyGoalGrantModeV1
	}
	state, err := os.OpenRoot(scope.StateDir)
	if err != nil {
		return errors.Join(errLegacyGoalGrantModeV1, err)
	}
	defer state.Close()
	// The canonical workspace hash is also the host control directory key.
	// Read via the host private directory helper, without applying the newer
	// host launch platform/independent-root requirement to legacy commands.
	name := "runtime-host-" + strings.TrimPrefix(hash, "sha256:")
	initial, err := state.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errors.Join(errLegacyGoalGrantModeV1, err)
	}
	base, info, err := hostctrl.OpenRuntimeHostPrivateDirectory(state, name)
	if err != nil {
		return errors.Join(errLegacyGoalGrantModeV1, err)
	}
	defer base.Close()
	if !os.SameFile(initial, info) {
		return errLegacyGoalGrantModeV1
	}
	grant, _ := goalDeferredNamesForGoalV1(goal, revision)
	initialGrant, err := base.Lstat(grant)
	if !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return errors.Join(errLegacyGoalGrantModeV1, err)
		}
		rec, _, current, err := goalDeferredReceipt[goalDeferredGrantRecord](base, grant)
		if err != nil || !os.SameFile(initialGrant, current) || !legacyGoalGrantRecordValidV1(rec) {
			return errors.Join(errLegacyGoalGrantModeV1, err)
		}
	}
	// Confirm the name continues to denote the original pinned directory.
	fresh, e := state.Lstat(name)
	if e != nil || !os.SameFile(info, fresh) {
		return errors.Join(errLegacyGoalGrantModeV1, e)
	}
	return nil
}

func legacyGoalGrantRecordValidV1(rec goalDeferredGrantRecord) bool {
	d := rec.Decision
	if !validResidentDigest(rec.GrantDigest) || !validResidentDigest(d.ReviewDigest) || d.AcceptedAt.IsZero() || d.AcceptedAt.Location() != time.UTC || d.ExpiresAt.Location() != time.UTC || !d.ExpiresAt.Equal(d.AcceptedAt.Add(goalContinuationTTL)) || !taskPlannerTextAllowed(d.Reason) {
		return false
	}
	var namespace string
	switch rec.Version {
	case 1:
		namespace = "yifold.goal-deferred-continuation.grant.v1"
	case 2:
		namespace = "yifold.goal-sequence-continuation.grant.v2"
	case 3:
		if len(d.Reason) > 512 {
			return false
		}
		namespace = "yifold.goal-sequence-continuation.grant.v3"
	default:
		return false
	}
	got := rec.GrantDigest
	rec.GrantDigest = ""
	want, e := canonicaljson.Fingerprint(namespace, rec)
	return e == nil && got == want
}
