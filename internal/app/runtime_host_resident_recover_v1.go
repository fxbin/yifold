// [INPUT]: 原居留宿主控制 ID、原实际作用域和已冻结的执行配置。
// [OUTPUT]: 同一已创建 Worker 的一次受限恢复事实，不启新 Run、尾步骤或授予审批。
package app

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

// ErrResidentWorkerRecoveryBlocked means the original safe recovery boundary was not established.
var ErrResidentWorkerRecoveryBlocked = errors.New("original resident worker recovery blocked; inspect the original run; do not retry an unknown operation")

// ResidentWorkerRecoveryResult describes only the original bound Run observation.
type ResidentWorkerRecoveryResult struct {
	HostID           string                  `json:"host_id"`
	WorkspaceHash    string                  `json:"workspace_hash"`
	Selection        RuntimeHostSelectedTask `json:"selection"`
	RunID            domain.RunID            `json:"run_id"`
	WorkflowSequence uint64                  `json:"workflow_sequence"`
	Status           string                  `json:"status"`
	RunPhase         string                  `json:"run_phase,omitempty"`
	ProgramRunID     domain.RunID            `json:"program_run_id,omitempty"`
	ProgramPhase     string                  `json:"program_phase,omitempty"`
}

// residentWorkerRecoveryConfig confines this first automatic recovery slice to original Ask/Deny side-effect policy.
// The configuration is never changed or relaxed; broader original configurations use explicit old controls.
func residentWorkerRecoveryConfig(cfg config.Config) bool {
	askOrDeny := func(s string) bool { return s == "ask" || s == "deny" }
	t := cfg.Tools
	return cfg.Preset == config.PresetCoding && cfg.Provider.Admission == config.ProviderAdmissionRequired &&
		cfg.Budget.MaxApprovalWaitSeconds == 0 &&
		askOrDeny(cfg.Policy.Write) && askOrDeny(cfg.Policy.Exec) && len(cfg.Hooks) == 0 && cfg.MCP == nil && !cfg.Telemetry.Enabled &&
		!t.Web && !t.Browser && !t.ExecSession && !t.RunTests && !t.LspDiagnostics && !t.DelegateAsync && !t.VerificationFilesOnly
}

// residentWorkerRecoveryBoundary validates the exact original completed model/read/tool turn.
// The original logical budget is a cap, not an estimate of physical HTTP attempts.
func residentWorkerRecoveryBoundary(events []domain.Event, run domain.RunProjection, cfg config.Config, limit uint64, now time.Time) error {
	if len(events) == 0 || run.ID == "" || run.State != domain.RunRunning || run.CurrentTurn != nil || run.PendingApproval != nil ||
		run.PendingOperation != nil || len(run.Children) != 0 || run.ParentRunID != "" || limit == 0 {
		return ErrResidentWorkerRecoveryBlocked
	}
	last := events[len(events)-1]
	var closed domain.TurnClosedPayload
	if last.Type != domain.EventTurnClosed || last.TurnID == nil || json.Unmarshal(last.Payload, &closed) != nil || closed.Outcome != "continue" ||
		last.Seq != run.LastSeq || now.Before(last.OccurredAt) || now.Before(run.CreatedAt) {
		return ErrResidentWorkerRecoveryBlocked
	}
	wall, e := cfg.WallTime()
	if e != nil || !now.Before(run.CreatedAt.Add(wall)) {
		return ErrResidentWorkerRecoveryBlocked
	}
	pending := map[domain.AttemptID]domain.TurnID{}
	seen := map[domain.AttemptID]bool{}
	var requests uint64
	var turns int
	lastResponse, lastToolResult := false, false
	for _, event := range events {
		switch event.Type {
		case domain.EventTurnOpened:
			turns++
		case domain.EventModelRequestStarted:
			if event.AttemptID == nil || event.TurnID == nil || *event.AttemptID == "" || seen[*event.AttemptID] {
				return ErrResidentWorkerRecoveryBlocked
			}
			seen[*event.AttemptID] = true
			pending[*event.AttemptID] = *event.TurnID
			requests++
		case domain.EventModelResponseFinished:
			if event.AttemptID == nil || event.TurnID == nil {
				return ErrResidentWorkerRecoveryBlocked
			}
			turn, ok := pending[*event.AttemptID]
			if !ok || turn != *event.TurnID {
				return ErrResidentWorkerRecoveryBlocked
			}
			delete(pending, *event.AttemptID)
			if turn == *last.TurnID {
				lastResponse = true
			}
		case domain.EventModelRequestFailed:
			// This first slice does not infer that a failed prior submission was unsent.
			return ErrResidentWorkerRecoveryBlocked
		case domain.EventToolResultAppended:
			if event.TurnID != nil && *event.TurnID == *last.TurnID {
				lastToolResult = true
			}
		}
	}
	if len(pending) != 0 || requests == 0 || requests >= limit || !lastResponse || !lastToolResult ||
		(cfg.Budget.MaxTurns > 0 && turns >= cfg.Budget.MaxTurns) {
		return ErrResidentWorkerRecoveryBlocked
	}
	return nil
}
