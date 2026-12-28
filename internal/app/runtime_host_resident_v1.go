// [INPUT]: 宿主控制用例提供本机身份核验。原手动首启的精确任务、配置、工作区和状态范围；已建立的私有宿主控制根。
// [OUTPUT]: 有界启动意图、唯一派发尝试与关闭结果回执，不授予或接管任务。
// [POS]: 居留宿主单次启动的持久事实；原 App 与 Journal 仍负责真正首启及所有副作用。

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
)

const (
	residentLaunchReceipt   = "resident-launch-v1.json"
	residentDispatchReceipt = "resident-dispatch-v1.json"
	residentResultReceipt   = "resident-result-v1.json"
	residentReceiptMax      = 1024
)

// ResidentHostLaunchAttempt 仅附着原准备坐标、配置指纹和私有范围摘要；没有批准或执行令牌。
type ResidentHostLaunchAttempt struct {
	Version           int                     `json:"version"`
	HostID            string                  `json:"host_id"`
	Selection         RuntimeHostSelectedTask `json:"selection"`
	ScopeDigest       string                  `json:"scope_digest"`
	ConfigFingerprint string                  `json:"config_fingerprint"`
	MaxModelRequests  uint64                  `json:"max_model_requests"`
	PilotDigest       string                  `json:"pilot_digest,omitempty"`
}

// residentDigest 返回对原规范回执的定长摘要。
func residentDigest(encoded []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(encoded))
}

// validResidentDigest 仅接受规范的定长十六进制摘要。
func validResidentDigest(value string) bool {
	if len(value) != 71 || value[:7] != "sha256:" {
		return false
	}
	decoded, err := hex.DecodeString(value[7:])
	return err == nil && len(decoded) == 32 && hex.EncodeToString(decoded) == value[7:]
}

// PreviewResidentHostLaunch 在父子两端重新复核原手动首启，返回不可变的窄启动意图。
func (service Service) PreviewResidentHostLaunch(ctx context.Context, scope TaskScope, control RuntimeHostControlScope, hostID string, selection RuntimeHostSelectedTask) (ResidentHostLaunchAttempt, error) {
	if err := rejectResidentMiniMaxControlV1(scope.StateDir); err != nil {
		return ResidentHostLaunchAttempt{}, err
	}
	return service.previewResidentHostLaunch(ctx, scope, control, hostID, selection)
}
func (service Service) previewResidentHostLaunch(ctx context.Context, scope TaskScope, control RuntimeHostControlScope, hostID string, selection RuntimeHostSelectedTask) (ResidentHostLaunchAttempt, error) {
	if scope.Workspace != control.Workspace || scope.StateDir != control.StateDir || !control.RuntimeHostWorkspaceUnchanged() || !ValidRuntimeHostControlID(hostID) || !hostctrl.ValidSelection(selection) {
		return ResidentHostLaunchAttempt{}, ErrTaskConflict
	}
	limit, err := service.PreviewManualHostPreparedTask(ctx, scope, RuntimeHostSupervisedAnchor(selection))
	if err != nil {
		return ResidentHostLaunchAttempt{}, err
	}
	if limit == 0 {
		return ResidentHostLaunchAttempt{}, ErrTaskTransition
	}
	return ResidentHostLaunchAttempt{
		Version: 1, HostID: hostID, Selection: selection,
		ScopeDigest:       residentDigest([]byte("yifold-resident-scope-v1\x00" + control.Workspace + "\x00" + control.StateDir)),
		ConfigFingerprint: scope.Config.Fingerprint(), MaxModelRequests: limit,
	}, nil
}

// residentAttemptBytes 验证原坐标和所有冻结摘要，仅返回规范、有界回执。
func residentAttemptBytes(attempt ResidentHostLaunchAttempt) ([]byte, error) {
	if attempt.Version != 1 || !ValidRuntimeHostControlID(attempt.HostID) || !hostctrl.ValidSelection(attempt.Selection) ||
		!validResidentDigest(attempt.ScopeDigest) || !validResidentDigest(attempt.ConfigFingerprint) || attempt.MaxModelRequests == 0 || (attempt.PilotDigest != "" && (!validResidentDigest(attempt.PilotDigest) || attempt.MaxModelRequests != residentMiniMaxRequestCapV1)) {
		return nil, errors.New("invalid resident launch attempt")
	}
	body, err := json.Marshal(attempt)
	if err != nil || len(body) > residentReceiptMax {
		return nil, errors.New("resident launch attempt exceeds boundary")
	}
	return body, nil
}

// ResidentHostLaunchDigest 为握手和冷读生成相同的启动回执摘要。
func ResidentHostLaunchDigest(attempt ResidentHostLaunchAttempt) (string, error) {
	body, err := residentAttemptBytes(attempt)
	if err != nil {
		return "", err
	}
	return residentDigest(body), nil
}

// writeResidentReceipt 独占写入并同步文件和目录；不覆盖未知或历史结果。
func writeResidentReceipt(root *os.Root, name string, body []byte) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := file.Write(body)
	if err == nil && n != len(body) {
		err = errors.New("incomplete resident receipt")
	}
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// WriteResidentHostLaunchAttempt 保存从未使用过的宿主意图，必须核对原宿主选择。
func WriteResidentHostLaunchAttempt(root *os.Root, attempt ResidentHostLaunchAttempt) (string, error) {
	body, err := residentAttemptBytes(attempt)
	if err != nil {
		return "", err
	}
	selection, err := hostctrl.ReadSelection(root, attempt.HostID)
	if err != nil || selection == nil || *selection != attempt.Selection {
		return "", errors.New("resident launch selection changed")
	}
	if err := writeResidentReceipt(root, residentLaunchReceipt, body); err != nil {
		return "", err
	}
	return residentDigest(body), nil
}

// ReadResidentHostLaunchAttempt 再核对规范原始意图和原选择；缺失或损坏不补造。
func ReadResidentHostLaunchAttempt(root *os.Root, expected ResidentHostLaunchAttempt) (string, error) {
	want, err := residentAttemptBytes(expected)
	if err != nil {
		return "", err
	}
	body, err := hostctrl.ReadReceipt(root, residentLaunchReceipt, residentReceiptMax)
	if err != nil || !bytes.Equal(body, want) {
		return "", errors.New("resident launch receipt changed")
	}
	selection, err := hostctrl.ReadSelection(root, expected.HostID)
	if err != nil || selection == nil || *selection != expected.Selection {
		return "", errors.New("resident launch selection changed")
	}
	return residentDigest(body), nil
}

// residentSelectionClaimName 由原任务坐标派生稳定的同范围派发槽；新宿主或配置不重置它。
func residentSelectionClaimName(selection RuntimeHostSelectedTask) string {
	body, _ := json.Marshal(selection)
	return fmt.Sprintf("resident-selection-%x.v1", sha256.Sum256(body))
}

// RequireResidentHostUnclaimed 在物理 lease 内预检原任务坐标仍可首次登记。
// 存在、损坏或无法观察的槽均不产生新宿主记录；该只读检查不替代后续独占写入。
func RequireResidentHostUnclaimed(base *os.Root, selection RuntimeHostSelectedTask) error {
	if base == nil || !hostctrl.ValidSelection(selection) {
		return errors.New("resident selection unavailable")
	}
	if _, err := base.Lstat(residentSelectionClaimName(selection)); !errors.Is(err, os.ErrNotExist) {
		return errors.New("resident selection already claimed or unknown")
	}
	return nil
}

// recordResidentHostDispatch 在原工作区锁和确切 GO 后先独占烧录范围内的原任务坐标，再登记本宿主尝试。
// 即使后续文件写入或 ACK 失败也不删除槽，不以新宿主绕过未知结果。
func recordResidentHostDispatch(base, root *os.Root, attempt ResidentHostLaunchAttempt, digest string) error {
	read, err := ReadResidentHostLaunchAttempt(root, attempt)
	if err != nil || read != digest {
		return errors.New("resident launch receipt mismatch")
	}
	if err := writeResidentReceipt(base, residentSelectionClaimName(attempt.Selection), []byte(digest)); err != nil {
		return err
	}
	return writeResidentReceipt(root, residentDispatchReceipt, []byte(digest))
}

// ErrResidentHostFirstDispatchUnconfirmed 表示原居留派发已领取，不能从普通入口补派首个 Worker。
var ErrResidentHostFirstDispatchUnconfirmed = errors.New("resident host first dispatch unconfirmed; inspect original host and task; do not retry")

type residentHostFirstStartPermit struct {
	control    RuntimeHostControlScope
	lease      *ResidentHostLease
	base, host *os.Root
	attempt    ResidentHostLaunchAttempt
	digest     string
}

// originalResidentSelection 只从原冻结绑定恢复领取坐标；任务暂停等后续修订不能改变原领取槽。
func originalResidentSelection(current Task) (RuntimeHostSelectedTask, bool) {
	b := current.WorkflowBinding
	if b == nil || b.PlanMode != "" || b.MaxModelRequests == 0 || b.RecurringSeriesID != "" ||
		b.ReviewedPlanDigest == "" || b.AuthorizedRevision == 0 || b.AuthorizedRevision == ^uint64(0) ||
		b.WorkflowID != limitedReviewedWorkflowID(*b) {
		return RuntimeHostSelectedTask{}, false
	}
	return RuntimeHostSelectedTask{Task: current.ID, Revision: b.AuthorizedRevision + 1, Workflow: b.WorkflowID, DefinitionRevision: b.DefinitionRevision}, true
}

// residentClaimedSelection reads only exact hash-derived names for revisions of the
// one frozen binding. Older resident code admitted the then-current prepared Task
// revision, including after pause/resume; never interpret a later revision as a new grant.
func residentClaimedSelection(base *os.Root, first RuntimeHostSelectedTask, currentRevision uint64) (RuntimeHostSelectedTask, bool, error) {
	const residentRevisionObservationsMax = 128
	if base == nil || currentRevision < first.Revision || currentRevision-first.Revision >= residentRevisionObservationsMax {
		return RuntimeHostSelectedTask{}, false, ErrResidentHostFirstDispatchUnconfirmed
	}
	var found RuntimeHostSelectedTask
	for rev := first.Revision; ; rev++ {
		candidate := first
		candidate.Revision = rev
		_, err := base.Lstat(residentSelectionClaimName(candidate))
		if err == nil {
			if found.Revision != 0 {
				return RuntimeHostSelectedTask{}, false, ErrResidentHostFirstDispatchUnconfirmed
			}
			found = candidate
		} else if !errors.Is(err, os.ErrNotExist) {
			return RuntimeHostSelectedTask{}, false, ErrResidentHostFirstDispatchUnconfirmed
		}
		if rev == currentRevision {
			break
		}
	}
	return found, found.Revision != 0, nil
}

func residentHostRootsMatch(control RuntimeHostControlScope, base, host *os.Root, hostID string) bool {
	if base == nil || host == nil || !control.RuntimeHostWorkspaceUnchanged() {
		return false
	}
	opened, err := control.OpenRuntimeHostControlBase(false)
	if err != nil {
		return false
	}
	defer opened.Close()
	original, err := opened.Stat(".")
	actual, actualErr := base.Stat(".")
	if err != nil || actualErr != nil || !os.SameFile(original, actual) {
		return false
	}
	child, info, err := OpenRuntimeHostPrivateDirectory(opened, hostID)
	if err != nil {
		return false
	}
	defer child.Close()
	actualChild, err := host.Stat(".")
	return err == nil && os.SameFile(info, actualChild)
}

func (p *residentHostFirstStartPermit) verify(scope TaskScope, selection RuntimeHostSelectedTask, maxRequests uint64, dispatched bool) error {
	if p == nil || p.lease == nil || p.attempt.Selection != selection || p.attempt.ConfigFingerprint != scope.Config.Fingerprint() ||
		p.attempt.MaxModelRequests != maxRequests || p.control.Workspace != scope.Workspace || p.control.StateDir != scope.StateDir ||
		p.attempt.ScopeDigest != residentDigest([]byte("yifold-resident-scope-v1\x00"+scope.Workspace+"\x00"+scope.StateDir)) ||
		!p.lease.matchesControl(p.control, p.base) || !residentHostRootsMatch(p.control, p.base, p.host, p.attempt.HostID) ||
		p.lease.ValidateOwner(p.attempt.HostID, selection, p.digest) != nil {
		return ErrResidentHostFirstDispatchUnconfirmed
	}
	if dispatched && VerifyResidentHostDispatch(p.base, p.host, p.attempt, p.digest) != nil {
		return ErrResidentHostFirstDispatchUnconfirmed
	}
	return nil
}

// RecordResidentHostDispatch serializes the durable GO claim with every ordinary task attachment.
func (service Service) RecordResidentHostDispatch(ctx context.Context, scope TaskScope, control RuntimeHostControlScope, lease *ResidentHostLease, base, host *os.Root, attempt ResidentHostLaunchAttempt, digest string) error {
	scope, hash, err := scope.resolve()
	if err != nil {
		return err
	}
	lock, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return err
	}
	defer lock.Release()
	view, err := service.GetTask(ctx, scope, attempt.Selection.Task)
	if err != nil {
		return err
	}
	selection, ok := originalResidentSelection(view.Task)
	if !ok || view.State != task.Active || view.Revision < selection.Revision {
		return ErrTaskConflict
	}
	first := selection
	selection.Revision = view.Revision
	if selection != attempt.Selection {
		return ErrTaskConflict
	}
	options := PreparedTaskFirstStartOptions{Revision: selection.Revision, WorkflowID: workflow.ID(selection.Workflow), DefinitionRevision: selection.DefinitionRevision, manualHost: true}
	if err := checkPreparedTaskFirstStart(ctx, scope, hash, view, options); err != nil {
		return err
	}
	p := &residentHostFirstStartPermit{control: control, lease: lease, base: base, host: host, attempt: attempt, digest: digest}
	if err := p.verify(scope, selection, view.WorkflowBinding.MaxModelRequests, false); err != nil {
		return err
	}
	// The legacy preview allowed the exact current prepared revision, not only the
	// first revision after preparation. Fence all observable slots under the pinned base.
	if _, claimed, err := residentClaimedSelection(base, first, view.Revision); err != nil || claimed {
		return ErrResidentHostFirstDispatchUnconfirmed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return recordResidentHostDispatch(base, host, attempt, digest)
}

// StartResidentPreparedTaskWithLaunchRecord permits only the still-held original resident owner.
func (service Service) StartResidentPreparedTaskWithLaunchRecord(ctx context.Context, scope TaskScope, control RuntimeHostControlScope, lease *ResidentHostLease, base, host *os.Root, attempt ResidentHostLaunchAttempt, digest string) (TaskView, error) {
	return service.startResidentPreparedTaskWithLaunchRecord(ctx, scope, control, lease, base, host, attempt, digest, nil)
}

func (service Service) startResidentPreparedTaskWithLaunchRecord(ctx context.Context, scope TaskScope, control RuntimeHostControlScope, lease *ResidentHostLease, base, host *os.Root, attempt ResidentHostLaunchAttempt, digest string, onEvent EventSink) (TaskView, error) {
	if attempt.PilotDigest != "" || service.residentHostFirstStart != nil {
		return TaskView{}, ErrTaskConflict
	}
	p := &residentHostFirstStartPermit{control: control, lease: lease, base: base, host: host, attempt: attempt, digest: digest}
	if err := p.verify(scope, attempt.Selection, attempt.MaxModelRequests, true); err != nil {
		return TaskView{}, err
	}
	service.residentHostFirstStart = p
	s := attempt.Selection
	return service.StartManualHostPreparedTaskWithLaunchRecord(ctx, scope, s.Task, PreparedTaskFirstStartOptions{Revision: s.Revision, WorkflowID: workflow.ID(s.Workflow), DefinitionRevision: s.DefinitionRevision, OnEvent: onEvent}, attempt.HostID)
}

// requireResidentPreparedAuthority is read-only; no control directory is created when no resident claim exists.
func (service Service) requireResidentPreparedAuthority(scope TaskScope, current Task) error {
	selection, ok := originalResidentSelection(current)
	if !ok {
		if service.residentHostFirstStart != nil {
			return ErrTaskConflict
		}
		return nil
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil
	}
	workspace, _, we := hostctrl.ResolveDirectory(scope.Workspace)
	state, _, se := hostctrl.ResolveDirectory(scope.StateDir)
	if we != nil || se != nil {
		return ErrResidentHostFirstDispatchUnconfirmed
	}
	// An overlapping scope cannot have been a valid resident-host selection.
	if hostctrl.PathWithin(workspace, state) || hostctrl.PathWithin(state, workspace) {
		if service.residentHostFirstStart != nil {
			return ErrResidentHostFirstDispatchUnconfirmed
		}
		return nil
	}
	control, err := ResolveRuntimeHostControlScope(workspace, state)
	if err != nil {
		return ErrResidentHostFirstDispatchUnconfirmed
	}
	base, err := control.OpenRuntimeHostControlBase(false)
	p := service.residentHostFirstStart
	if errors.Is(err, os.ErrNotExist) && p == nil {
		return nil
	}
	if err != nil {
		return ErrResidentHostFirstDispatchUnconfirmed
	}
	defer base.Close()
	claimed, found, err := residentClaimedSelection(base, selection, current.Revision)
	if err != nil {
		return err
	}
	if !found && p == nil {
		return nil
	}
	if !found || p == nil {
		return ErrResidentHostFirstDispatchUnconfirmed
	}
	return p.verify(scope, claimed, current.WorkflowBinding.MaxModelRequests, true)
}

func (execution workflowExecution) requireResidentFirstDispatch(ctx context.Context, snapshot *workflow.Snapshot) error {
	if snapshot.TaskID == "" || len(snapshot.Steps) == 0 || snapshot.Steps[0].ID != taskWorkerStepID ||
		len(snapshot.Attempts[taskWorkerStepID]) != 0 || snapshot.Finished {
		return nil
	}
	if execution.definition == nil || execution.definition.MaxModelRequests == 0 {
		return nil
	}
	current, err := execution.taskWorkflowOwner(ctx, snapshot, execution.definition)
	if err != nil {
		return err
	}
	scope := TaskScope{Workspace: execution.workspacePath, StateDir: execution.stateDir, Config: execution.configuration}
	if err := execution.service.requireResidentPreparedAuthority(scope, current); err != nil {
		return err
	}
	p := execution.service.residentHostFirstStart
	if p != nil && (snapshot.LastSeq != firstDispatchSequence || snapshot.Paused || snapshot.ResumeIndex != 0 ||
		snapshot.Steps[0].State != workflow.StepPending || snapshot.HostLaunch == nil ||
		snapshot.HostLaunch.PreparedRevision != p.attempt.Selection.Revision ||
		snapshot.HostLaunch.LaunchSHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-host-launch-v1:"+p.attempt.HostID)))) {
		return ErrResidentHostFirstDispatchUnconfirmed
	}
	return nil
}

// VerifyResidentHostDispatch 重读范围内的唯一槽与原宿主尝试，任何读回差异均拒绝继续。
func VerifyResidentHostDispatch(base, root *os.Root, attempt ResidentHostLaunchAttempt, digest string) error {
	read, err := ReadResidentHostLaunchAttempt(root, attempt)
	global, globalErr := hostctrl.ReadReceipt(base, residentSelectionClaimName(attempt.Selection), residentReceiptMax)
	local, localErr := hostctrl.ReadReceipt(root, residentDispatchReceipt, residentReceiptMax)
	if err != nil || globalErr != nil || localErr != nil || read != digest || string(global) != digest || string(local) != digest {
		return errors.New("resident dispatch receipt mismatch")
	}
	return nil
}

// residentHostResult 表示启动执行器已经返回，不等同于 Task 或 Goal 已验收。
type residentHostResult struct {
	AttemptDigest string `json:"attempt_digest"`
	ExitCode      int    `json:"exit_code"`
}

// WriteResidentHostResult 仅在同一派发意图仍存在时记录执行器返回；不回填未知结果。
func WriteResidentHostResult(base, root *os.Root, attempt ResidentHostLaunchAttempt, digest string, code int) error {
	if err := VerifyResidentHostDispatch(base, root, attempt, digest); err != nil || code < 0 || code > 8 {
		return errors.New("resident result source mismatch")
	}
	body, err := json.Marshal(residentHostResult{AttemptDigest: digest, ExitCode: code})
	if err != nil {
		return err
	}
	return writeResidentReceipt(root, residentResultReceipt, body)
}
