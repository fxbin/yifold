// Private storage of the original child task only; real parent claim and graph
// verification happen in App before this dedicated prepared-only CAS.
package sqlite

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/task"
)

// CommitGoalDAGClaimPreparationV1 atomically checks an unassigned canonical
// original child and consumes its next revision. No parent row or Workflow is
// changed. The caller must independently verify the exact parent claim first.
func (store *Store) CommitGoalDAGClaimPreparationV1(ctx context.Context, current task.Task) error {
	if current.WorkflowBinding != nil && current.WorkflowBinding.GoalDAGClaim != nil && current.WorkflowBinding.GoalDAGClaim.NativeParent != nil {
		return task.ErrConflict
	}
	return store.commit(ctx, current, nil, task.GoalDAGClaimCASPrepareV1)
}

// CommitGoalDAGClaimAttachmentV1 writes only the exact prepared child→attached
// CAS after the App independently verified its original WorkflowCreated witness.
// No event, Run, start authority, acceptance or generic attachment is produced.
func (store *Store) CommitGoalDAGClaimAttachmentV1(ctx context.Context, current task.Task) error {
	if current.WorkflowBinding != nil && current.WorkflowBinding.GoalDAGClaim != nil && current.WorkflowBinding.GoalDAGClaim.NativeParent != nil {
		return task.ErrConflict
	}
	return store.commit(ctx, current, nil, task.GoalDAGClaimCASAttachV1)
}

// A schema1 row may not silently drop the reserved member even when null,
// case-variant, or hidden by a later duplicate workflow_binding key.
func hasGoalDAGClaimJSONFieldV1(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, e := d.Token(); e != nil || tok != json.Delim('{') {
		return false
	}
	for d.More() {
		key, e := d.Token()
		if e != nil {
			return false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return false
		}
		name, ok := key.(string)
		if !ok {
			continue
		}
		if strings.EqualFold(name, "goal_dag_claim_v1") || strings.EqualFold(name, "native_parent_v1") {
			return true
		}
		if strings.EqualFold(name, "schema_version") {
			var version int
			if json.Unmarshal(value, &version) == nil && version == task.GoalDAGClaimSchemaVersionV1 {
				return true
			}
		}
		if !strings.EqualFold(name, "workflow_binding") {
			continue
		}
		b := json.NewDecoder(bytes.NewReader(value))
		if tok, e := b.Token(); e != nil || tok != json.Delim('{') {
			continue
		}
		for b.More() {
			k, e := b.Token()
			if e != nil {
				break
			}
			field, ok := k.(string)
			if !ok {
				break
			}
			if strings.EqualFold(field, "goal_dag_claim_v1") || strings.EqualFold(field, "native_parent_v1") {
				return true
			}
			var v json.RawMessage
			if b.Decode(&v) != nil {
				break
			}
			if strings.EqualFold(field, "plan_mode") || strings.EqualFold(field, "workflow_id") {
				var s string
				if json.Unmarshal(v, &s) == nil {
					candidate := task.WorkflowBinding{}
					if strings.EqualFold(field, "plan_mode") {
						candidate.PlanMode = s
					} else {
						candidate.WorkflowID = s
					}
					if candidate.HasGoalDAGClaimV1() {
						return true
					}
				}
			}
		}
	}
	return false
}
