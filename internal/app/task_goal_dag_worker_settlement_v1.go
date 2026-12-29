// [INPUT]: 原同次 Worker 派发完成后持有的私有证据，原 Journal 与已附着 Task。
// [OUTPUT]: 原 schema12 Workflow 的一次成功 Worker StepFinished seq3。
// [POS]: 无冷恢复 mint、无后续 Program、Review 或 Task 验收权限。
package app

import (
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// A completion witness never leaves the private controller and cannot be
// reconstructed from a Task/Run ID, public outcome or serialized event chain.
const goalDAGLiveSettlingWorkerV1 uint32 = goalDAGLiveWorkerConsumedV1 + 1
const goalDAGLiveSettlementConsumedV1 uint32 = goalDAGLiveWorkerConsumedV1 + 2
const goalDAGLiveWorkerSettledV1 uint32 = goalDAGLiveSettlementConsumedV1 + 1

type goalDAGWorkerJournalPinsV1 struct{ db, wal, shm os.FileInfo }

type goalDAGWorkerCompletionV1 struct {
	self       *goalDAGWorkerCompletionV1
	permit     *goalDAGFirstWorkerPermitV1
	journalPin goalDAGWorkerJournalPinsV1
	started    workflow.Event
	terminal   workflow.RunAnchor
}

func goalDAGWorkerJournalPathV1(child goalDAGObservedScopeV1) string {
	return filepath.Join(filepath.Dir(child.scope.databasePath(child.hash)), "runs.db")
}
func goalDAGWorkerJournalObjectV1(child goalDAGObservedScopeV1) (os.FileInfo, error) {
	path := goalDAGWorkerJournalPathV1(child)
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil || resolved != path {
		return nil, ErrTaskConflict
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() == 0 {
		return nil, ErrTaskConflict
	}
	for _, other := range child.databaseFiles {
		if os.SameFile(info, other) {
			return nil, ErrTaskConflict
		}
	}
	return info, nil
}
func newGoalDAGWorkerCompletionV1(p *goalDAGFirstWorkerPermitV1, original os.FileInfo, started workflow.Event, run domain.RunProjection, last domain.Event) *goalDAGWorkerCompletionV1 {
	if p == nil || !p.live() || original == nil || run.State != domain.RunCompleted || last.Type != domain.EventRunCompleted || last.Seq == 0 || last.EventHash == "" || started.Seq != 2 || run.ID != p.token.coords.RunID {
		return nil
	}
	current, e := goalDAGWorkerColdPinV1(p.child)
	if e != nil || !os.SameFile(current.db, original) || current.db.Mode() != original.Mode() {
		return nil
	}
	c := &goalDAGWorkerCompletionV1{permit: p, journalPin: current, started: started, terminal: workflow.RunAnchor{Sequence: last.Seq, EventHash: last.EventHash}}
	c.self = c
	return c
}

// Private successor authority only from the explicitly selected same invocation
// after exact successful seq3 readback. No persisted constructor.
type goalDAGWorkerSettledV1 struct {
	self       *goalDAGWorkerSettledV1
	completion *goalDAGWorkerCompletionV1
	finished   workflow.Event
}

type goalDAGWorkerSettlementOutcomeV1 struct {
	Worker   goalDAGFirstWorkerOutcomeV1
	Settled  bool
	Finished workflow.Event
	settled  *goalDAGWorkerSettledV1
}
