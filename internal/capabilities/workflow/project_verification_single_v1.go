package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	ProjectVerificationSingleVersionV1 = 1
	// ProjectVerificationSingleModeV1 仅标识原本地普通任务的独立单检查证据。
	ProjectVerificationSingleModeV1         = "offline-project-verification-local-single-v1"
	ProjectVerificationSingleReadScopeV1    = ProjectVerificationPairReadScopeV1
	ProjectVerificationSingleMaxCommandsV1  = 1
	ProjectVerificationSingleMaxPlanBytesV1 = ProjectVerificationPairMaxPlanBytesV1

	projectVerificationSingleDomainV1 = "yifold.workflow.offline-project-verification-single.v1"
)

// ErrProjectVerificationSinglePlanV1 不回显可能含敏感信息的输入。
var ErrProjectVerificationSinglePlanV1 = errors.New("invalid reviewed offline project verification single plan")

// ProjectVerificationSinglePlanV1 冻结一条明确选择的独立验证命令及其原任务、投影和本机隔离声明。
// Command.ID 为选定 Check ID；实际原标准恰含此一检查、保存的普通任务计划和完整配置由 App 核验。
// Files 为基线证据而非读取 ACL。本计划不是执行、人工批准或 Task/Workflow 验收证明。
type ProjectVerificationSinglePlanV1 struct {
	Version          int                              `json:"version"`
	Mode             string                           `json:"mode"`
	LaunchID         string                           `json:"launch_id"`
	WorkspaceHash    string                           `json:"workspace_hash"`
	StateScopeHash   string                           `json:"state_scope_hash"`
	TaskID           string                           `json:"task_id"`
	TaskRevision     uint64                           `json:"task_revision"`
	AcceptanceDigest string                           `json:"acceptance_digest"`
	CriterionID      string                           `json:"criterion_id"`
	ReadScope        string                           `json:"read_scope"`
	Baseline         ProjectedPlanBaseline            `json:"baseline"`
	Program          ProjectVerificationPairProgramV1 `json:"program"`
	Command          contract.VerificationCommandSpec `json:"command"`
	Files            []ProjectVerificationPairFileV1  `json:"files"`
	MaxCommands      int                              `json:"max_commands"`
}

// Validate 检查同一冻结单检查声明的类型、预算及规范形状，不能核验实际来源或执行结果。
func (p ProjectVerificationSinglePlanV1) Validate() error {
	if p.Version != ProjectVerificationSingleVersionV1 || p.Mode != ProjectVerificationSingleModeV1 ||
		p.ReadScope != ProjectVerificationSingleReadScopeV1 || p.MaxCommands != ProjectVerificationSingleMaxCommandsV1 ||
		!validDefinitionID(p.LaunchID) || !parallelDigest(p.WorkspaceHash) || !parallelDigest(p.StateScopeHash) ||
		!validDefinitionID(p.TaskID) || !strings.HasPrefix(p.TaskID, "task_") || len(p.TaskID) <= len("task_") ||
		p.TaskRevision == 0 || p.TaskRevision > math.MaxInt64 || !parallelDigest(p.AcceptanceDigest) ||
		!contract.ValidAcceptanceIdentifier(p.CriterionID) || string(contract.Redact([]byte(p.CriterionID))) != p.CriterionID ||
		p.Baseline.validate() != nil || !parallelDigest(p.Baseline.Observation) ||
		!parallelDigest(p.Baseline.ProtectedDigest) || !parallelDigest(p.Baseline.ConfigFingerprint) ||
		p.Program.validate() != nil ||
		len(p.Files) == 0 || len(p.Files) > projectVerificationPairMaxFilesV1 || len(p.Files) > p.Baseline.Files {
		return ErrProjectVerificationSinglePlanV1
	}
	// 使用原双检查完全相同的单命令参数边界，不复制或放宽已有命令合同。
	if _, err := ProjectVerificationPairCommandArgumentsV1(p.Command); err != nil {
		return ErrProjectVerificationSinglePlanV1
	}
	var total int64
	seen := make(map[string]bool, len(p.Files))
	for i, f := range p.Files {
		key := strings.ToLower(f.Path)
		if !projectVerificationPairRelativePathV1(f.Path) || !parallelDigest(f.SHA256) ||
			f.Bytes < 0 || f.Bytes > projectVerificationPairMaxPinnedBytesV1 ||
			(f.Mode != "100644" && f.Mode != "100755") || seen[key] ||
			(i > 0 && p.Files[i-1].Path >= f.Path) {
			return ErrProjectVerificationSinglePlanV1
		}
		seen[key] = true
		total += f.Bytes
	}
	if total > p.Baseline.Bytes {
		return ErrProjectVerificationSinglePlanV1
	}
	raw, err := canonicaljson.Marshal(p)
	if err != nil || len(raw) == 0 || len(raw) > ProjectVerificationSingleMaxPlanBytesV1 {
		return ErrProjectVerificationSinglePlanV1
	}
	return nil
}

// EncodeProjectVerificationSinglePlanV1 返回唯一规范字节，不产生或持久化授权。
func EncodeProjectVerificationSinglePlanV1(p ProjectVerificationSinglePlanV1) ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return canonicaljson.Marshal(p)
}

// DecodeProjectVerificationSinglePlanV1 要求原字节精确匹配规范编码；拒绝旧模式、未知成员、别名和重复键。
func DecodeProjectVerificationSinglePlanV1(raw []byte) (ProjectVerificationSinglePlanV1, error) {
	var p ProjectVerificationSinglePlanV1
	if len(raw) == 0 || len(raw) > ProjectVerificationSingleMaxPlanBytesV1 || !utf8.Valid(raw) ||
		json.Unmarshal(raw, &p) != nil {
		return ProjectVerificationSinglePlanV1{}, ErrProjectVerificationSinglePlanV1
	}
	encoded, err := EncodeProjectVerificationSinglePlanV1(p)
	if err != nil || !bytes.Equal(encoded, raw) {
		return ProjectVerificationSinglePlanV1{}, ErrProjectVerificationSinglePlanV1
	}
	return p, nil
}

// Digest 只绑定已选定单检查声明；绝不作为实际审批或验收事实。
func (p ProjectVerificationSinglePlanV1) Digest() (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	return canonicaljson.Fingerprint(projectVerificationSingleDomainV1, p)
}
