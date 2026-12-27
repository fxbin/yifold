// [INPUT]: 外部保存的作业、运行和检查关联。
// [OUTPUT]: 兼容既有离线检出包的字段和作业名校验。
// [POS]: 仅供离线比对，输入中的声明不构成认证。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package review

// PRCIObservation 表示外部声明的元数据，不是任务、分支保护或 CI 实测树的认证。
type PRCIObservation struct {
	Repository             string             `json:"repository"`
	Pull                   uint64             `json:"pull"`
	Head                   string             `json:"head"`
	Base                   string             `json:"base"`
	Workflow               uint64             `json:"workflow"`
	Run                    uint64             `json:"run"`
	Attempt                uint64             `json:"attempt"`
	Status                 string             `json:"status"`
	Conclusion             string             `json:"conclusion"`
	Jobs                   []JobCIObservation `json:"jobs"`
	RunAssociationVerified bool               `json:"run_association_verified"`
	TestedCheckoutVerified bool               `json:"tested_checkout_verified"`
}

// JobCIObservation 只携带本次尝试下的作业身份和状态。
type JobCIObservation struct {
	Head       string `json:"head_sha"`
	ID         uint64 `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Run        uint64 `json:"run_id"`
	Attempt    uint64 `json:"run_attempt"`
}

// PRCheckRunLink 只绑定同轮 Actions 作业与 GitHub Checks 记录。
type PRCheckRunLink struct {
	Job        string `json:"job"`
	JobID      uint64 `json:"job_id"`
	CheckRunID uint64 `json:"check_run_id"`
}

// PRCheckRunObservation 不会把检查关联提升为 PR 绑定或检出证明。
type PRCheckRunObservation struct {
	PRCIObservation
	CheckSuiteID uint64           `json:"check_suite_id"`
	Checks       []PRCheckRunLink `json:"checks"`
}

// knownAuditJob 只认可已知工作流的作业名称。
func knownAuditJob(name string) bool {
	switch name {
	case "gate", "frontend", "desktop", "bwrap-e2e", "extended":
		return true
	default:
		return false
	}
}
