// [INPUT]: 原居留宿主 ID 和实际工作区、状态目录。
// [OUTPUT]: 原私有启动、领取及执行器返回的只读事实，不判定进程、任务或运行状态。
// [POS]: 独立 cold status，不取得租约、不加载配置或凭据、不授权重派。
package app

import "errors"

// ErrResidentHostStatusScope rejects an invalid or unsupported explicit local scope.
var ErrResidentHostStatusScope = errors.New("resident status requires an existing physical workspace, state directory, and original host identifier on macOS")

// ResidentHostDispatchStatus contains only the original durable receipt facts.
// OwnerRecorded is the historical owner record, not current ownership or liveness.
// ResultExitCode is the recorded executor return, not the process exit or task acceptance.
// ReceiptDiagnostic is a bounded inconsistency in a stable receipt sample, not authority or liveness.
type ResidentHostDispatchStatus struct {
	HostID            string                   `json:"host_id"`
	WorkspaceHash     string                   `json:"workspace_hash"`
	Status            string                   `json:"status"`
	Selection         *RuntimeHostSelectedTask `json:"selection,omitempty"`
	AttemptDigest     string                   `json:"attempt_digest,omitempty"`
	OwnerRecorded     bool                     `json:"owner_recorded"`
	ResultExitCode    *int                     `json:"result_exit_code,omitempty"`
	ReceiptDiagnostic string                   `json:"receipt_diagnostic,omitempty"`
}
