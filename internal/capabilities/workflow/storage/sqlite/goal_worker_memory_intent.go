// [INPUT]: 既有普通工作流的精确实例 ID 与追加事务。
// [OUTPUT]: 特殊历史参考创建链在后续 schema1 追加前保持完整可核验。
// [POS]: 仅对带 schema8 创建的实例增加原链验证，普通旧链不新增持久化格式。
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
)

// verifyOrdinaryCreationIntentAppend checks the original marked chain under the
// same append transaction; the other dedicated 2–7 schemas remain excluded by
// the existing reserved predicate before this helper.
func verifyOrdinaryCreationIntentAppend(ctx context.Context, tx *sql.Tx, id workflow.ID) error {
	// A mislabeled schema1 creation must not silently degrade to an ordinary
	// append. Read only the first row for ordinary legacy instances; no full
	// legacy chain replay is added. scanWorkflowEvent checks schema on that row.
	firstRows, err := tx.QueryContext(ctx, loadWorkflowEventsSQL+" LIMIT 1", id)
	if err != nil {
		return err
	}
	var first workflow.Event
	if firstRows.Next() {
		first, err = scanWorkflowEvent(firstRows)
	}
	if err = errors.Join(err, firstRows.Err(), firstRows.Close()); err != nil {
		return err
	}
	if first.Seq != 1 {
		return fmt.Errorf("%w: missing workflow creation", ErrPersistedContent)
	}
	var found int
	err = tx.QueryRowContext(ctx, "SELECT 1 FROM workflow_events WHERE workflow_id = ? AND schema_version IN (?, ?, ?) LIMIT 1",
		id, workflow.GoalWorkerMemoryIntentEventSchemaV1, workflow.ManualSkillStartIntentEventSchemaV1, workflow.ManualSkillReferenceStartIntentEventSchemaV1).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, loadWorkflowEventsSQL, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	var events []workflow.Event
	for rows.Next() {
		event, err := scanWorkflowEvent(rows)
		if err != nil {
			return err
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(events) == 0 || !workflow.IsOrdinaryCreationIntentSchema(events[0].SchemaVersion) {
		return fmt.Errorf("%w: misplaced ordinary workflow creation intent", ErrPersistedContent)
	}
	if err := workflow.VerifyChain(events); err != nil {
		return fmt.Errorf("%w: ordinary workflow creation intent chain: %v", ErrPersistedContent, err)
	}
	return nil
}
