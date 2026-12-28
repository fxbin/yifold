package app

import "github.com/fxbin/yifold/internal/config"

// ResidentTerminalWatchResult is an observation of the original selected host
// and at most one existing terminal recovery. It is not a liveness/acceptance claim.
type ResidentTerminalWatchResult struct {
	HostID   string                        `json:"host_id"`
	Status   string                        `json:"status"`
	Recovery *ResidentWorkerRecoveryResult `json:"recovery,omitempty"`
}

// ResidentTerminalWatchConfigSupported is a pure conservative prelaunch check,
// not original task/host or admission authorization.
func ResidentTerminalWatchConfigSupported(cfg config.Config) bool {
	return residentWorkerRecoveryConfig(cfg) && cfg.Policy.Exec == "ask" && len(cfg.Verification.Commands) == 1
}
