package goal

import (
	"fmt"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

// 保持原 App 路径的类型身份及序列化合同；共享原生 Task 领域拥有唯一图解析器。
const (
	GoalDAGVersionV1     = task.GoalDAGVersionV1
	GoalDAGMaxNodesV1    = task.GoalDAGMaxNodesV1
	GoalDAGMaxParallelV1 = task.GoalDAGMaxParallelV1
	GoalDAGMaxBytesV1    = task.GoalDAGMaxBytesV1
)

type GoalDAGPlanV1 = task.GoalDAGPlanV1
type GoalDAGNodeV1 = task.GoalDAGNodeV1
type GoalDAGDefinitionRefV1 = task.GoalDAGDefinitionRefV1

func DecodeGoalDAGPlanV1(raw []byte) (GoalDAGPlanV1, error) { return task.DecodeGoalDAGPlanV1(raw) }
func goalDAGInvalid(reason string) error {
	return fmt.Errorf("%w: goal DAG: %s", task.ErrConflict, reason)
}
func goalDAGValidRevision(r uint64) bool { return r > 0 && r <= task.GoalDAGMaxRequestsV1 }

const (
	GoalDAGObservedAdmitted         = "admitted"
	GoalDAGObservedAccepted         = "accepted"
	GoalDAGObservedFailed           = "failed"
	GoalDAGObservedUnknown          = "unknown"
	GoalDAGObservedClaimedUnknown   = "claimed_unknown"
	GoalDAGObservedRunning          = "running"
	GoalDAGObservedWaitingApproval  = "waiting_approval"
	GoalDAGObservedWaitingReconcile = "waiting_reconcile"
	GoalDAGObservedWaitingHuman     = "waiting_human"
	GoalDAGObservedResourceBlocked  = "resource_blocked"
	GoalDAGReady                    = "ready"
	GoalDAGDependencyBlocked        = "dependency_blocked"
)

// GoalDAGAcceptedProofV1 仅供 App 独立核验原运行链后传入。摘要本身不是验收权。
type GoalDAGAcceptedProofV1 struct {
	TaskRevision uint64 `json:"task_revision"`
	CriterionID  string `json:"criterion_id"`
	ProofDigest  string `json:"proof_digest"`
}

// GoalDAGObservationV1 是内部冷读投影的输入，不提供面向操作者的解码或授权接口。
type GoalDAGObservationV1 struct {
	TaskID        task.ID
	GraphDigest   string
	NodeDigest    string
	Status        string
	AcceptedProof *GoalDAGAcceptedProofV1
}

type GoalDAGItemV1 struct {
	TaskID          task.ID   `json:"task_id"`
	GoalCriterionID string    `json:"goal_criterion_id"`
	Status          string    `json:"status"`
	ObservedStatus  string    `json:"observed_status"`
	BlockedBy       []task.ID `json:"blocked_by"`
}

type GoalDAGProgressV1 struct {
	GraphDigest       string          `json:"graph_digest"`
	MaxParallel       int             `json:"max_parallel"`
	ReviewOnly        bool            `json:"review_only"`
	AllListedAccepted bool            `json:"all_listed_accepted"`
	Items             []GoalDAGItemV1 `json:"items"`
}

// ProjectGoalDAGV1 不读取事实源、发起任务或自动验收。就绪只表示已提供的
// 原节点准入及祖先验收观察一致；资源占用和并行限额仍由后续调度器确定。
func ProjectGoalDAGV1(p GoalDAGPlanV1, observations []GoalDAGObservationV1) (GoalDAGProgressV1, error) {
	plan, err := p.Normalize()
	if err != nil {
		return GoalDAGProgressV1{}, err
	}
	digest, err := plan.Digest()
	if err != nil {
		return GoalDAGProgressV1{}, err
	}
	if len(observations) > len(plan.Nodes) {
		return GoalDAGProgressV1{}, goalDAGInvalid("too many observed nodes")
	}
	nodes := make(map[task.ID]GoalDAGNodeV1, len(plan.Nodes))
	for _, n := range plan.Nodes {
		nodes[n.TaskID] = n
	}
	observed := make(map[task.ID]string, len(observations))
	proofs := make(map[string]bool)
	for _, o := range observations {
		n, known := nodes[o.TaskID]
		nd, err := n.Digest()
		if !known || err != nil || o.GraphDigest != digest || o.NodeDigest != nd || observed[o.TaskID] != "" {
			return GoalDAGProgressV1{}, goalDAGInvalid("observation identity drift or duplicate")
		}
		switch o.Status {
		case GoalDAGObservedAdmitted, GoalDAGObservedFailed, GoalDAGObservedUnknown, GoalDAGObservedClaimedUnknown,
			GoalDAGObservedRunning, GoalDAGObservedWaitingApproval, GoalDAGObservedWaitingReconcile, GoalDAGObservedWaitingHuman, GoalDAGObservedResourceBlocked:
			if o.AcceptedProof != nil {
				return GoalDAGProgressV1{}, goalDAGInvalid("non-accepted observation has acceptance proof")
			}
		case GoalDAGObservedAccepted:
			a := o.AcceptedProof
			if a == nil || !goalDAGValidRevision(a.TaskRevision) || a.TaskRevision <= n.Plan.TaskRevision ||
				a.CriterionID != n.ChildCriterionID || !contract.ValidEvidenceDigest(a.ProofDigest) || proofs[a.ProofDigest] {
				return GoalDAGProgressV1{}, goalDAGInvalid("missing or mismatched accepted proof")
			}
			proofs[a.ProofDigest] = true
		default:
			return GoalDAGProgressV1{}, goalDAGInvalid("unknown observation status")
		}
		observed[o.TaskID] = o.Status
	}
	items := make(map[task.ID]GoalDAGItemV1, len(plan.Nodes))
	var project func(task.ID) GoalDAGItemV1
	project = func(id task.ID) GoalDAGItemV1 {
		if item, ok := items[id]; ok {
			return item
		}
		n := nodes[id]
		status := observed[id]
		if status == "" {
			status = GoalDAGObservedUnknown
		}
		item := GoalDAGItemV1{TaskID: id, GoalCriterionID: n.GoalCriterionID, Status: status, ObservedStatus: status, BlockedBy: make([]task.ID, 0, len(n.DependsOn))}
		for _, dep := range n.DependsOn {
			if project(dep).Status != GoalDAGObservedAccepted {
				item.BlockedBy = append(item.BlockedBy, dep)
			}
		}
		if len(item.BlockedBy) > 0 {
			item.Status = GoalDAGDependencyBlocked
		} else if status == GoalDAGObservedAdmitted {
			item.Status = GoalDAGReady
		}
		items[id] = item
		return item
	}
	result := GoalDAGProgressV1{GraphDigest: digest, MaxParallel: plan.MaxParallel, ReviewOnly: true, AllListedAccepted: true, Items: make([]GoalDAGItemV1, 0, len(plan.Nodes))}
	for _, n := range plan.Nodes {
		i := project(n.TaskID)
		result.Items = append(result.Items, i)
		if i.Status != GoalDAGObservedAccepted {
			result.AllListedAccepted = false
		}
	}
	return result, nil
}
