package app

import (
	"github.com/fxbin/yifold/internal/config"
	"os"
)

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

// ResidentSafeTurnWatchResult has only the same original narrow recovery facts.
// It cannot imply Program/tail dispatch or approval.
type ResidentSafeTurnWatchResult ResidentTerminalWatchResult

// ResidentSafeTurnWatchConfigSupported is a conservative config/environment
// eligibility check, not a dispatch grant. The original resident child excludes
// ambient model credentials; a nonempty parent key reference would introduce
// different resolution precedence. Only its presence is tested, never returned.
func ResidentSafeTurnWatchConfigSupported(cfg config.Config) bool {
	return residentWorkerRecoveryConfig(cfg) && cfg.Provider.APIKeyEnv != "" && os.Getenv(cfg.Provider.APIKeyEnv) == ""
}
