package goal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app/internal/taskplan"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	GoalDAGVersionV1     = 1
	GoalDAGMaxNodesV1    = contract.MaxAcceptanceCriteria
	GoalDAGMaxParallelV1 = 16
	GoalDAGMaxBytesV1    = 128 << 10
	goalDAGMaxRequestsV1 = uint64(1<<53 - 1)
)

// GoalDAGPlanV1 冻结原目标、子任务及其直接依赖，不授予启动、共享或验收权限。
type GoalDAGPlanV1 struct {
	Version               int             `json:"version"`
	GoalID                task.ID         `json:"goal_id"`
	GoalRevision          uint64          `json:"goal_revision"`
	ParentScopeDigest     string          `json:"parent_scope_digest"`
	ParentTaskDigest      string          `json:"parent_task_digest"`
	AcceptanceDigest      string          `json:"acceptance_digest"`
	Nodes                 []GoalDAGNodeV1 `json:"nodes"`
	MaxParallel           int             `json:"max_parallel"`
	TotalMaxModelRequests uint64          `json:"total_max_model_requests"`
}

// GoalDAGDefinitionRefV1 仅是审阅计划中定义制品的不可变坐标；
// App 仍须通过原 Workflow 端口完整核验定义和正文，不跨能力层依赖。
type GoalDAGDefinitionRefV1 struct {
	ID       string       `json:"id"`
	Revision uint64       `json:"revision"`
	Artifact contract.Ref `json:"artifact"`
}

var goalDAGDefinitionIDV1 = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

func (r GoalDAGDefinitionRefV1) valid() bool {
	return goalDAGDefinitionIDV1.MatchString(r.ID) && taskplan.TextAllowed(r.ID) &&
		goalDAGValidRevision(r.Revision) && contract.ValidEvidenceDigest(r.Artifact.SHA256) &&
		r.Artifact.Bytes > 0 && r.Artifact.Bytes <= 512*1024 &&
		r.Artifact.MediaType == "application/json" && r.Artifact.TruncatedPreview == ""
}

// GoalDAGNodeV1 的依赖仅指原子任务的验收条件，不隐含数据传递或资源授权。
type GoalDAGNodeV1 struct {
	TaskID              task.ID                `json:"task_id"`
	GoalCriterionID     string                 `json:"goal_criterion_id"`
	ChildCriterionID    string                 `json:"child_criterion_id"`
	Plan                taskplan.ReviewAnchor  `json:"plan"`
	Definition          GoalDAGDefinitionRefV1 `json:"definition"`
	WorkspaceHash       string                 `json:"workspace_hash"`
	StateScopeHash      string                 `json:"state_scope_hash"`
	PhysicalScopeDigest string                 `json:"physical_scope_digest"`
	ConfigFingerprint   string                 `json:"config_fingerprint"`
	TaskDigest          string                 `json:"task_digest"`
	MaxModelRequests    uint64                 `json:"max_model_requests"`
	DependsOn           []task.ID              `json:"depends_on"`
}

func goalDAGInvalid(reason string) error {
	return fmt.Errorf("%w: goal DAG: %s", task.ErrConflict, reason)
}

func goalDAGValidID(id task.ID) bool {
	return contract.ValidAcceptanceIdentifier(string(id))
}

func goalDAGValidRevision(r uint64) bool {
	return r > 0 && r <= goalDAGMaxRequestsV1
}

// Normalize 返回深复制后的规范顺序；重复边不去重，必须拒绝。
func (p GoalDAGPlanV1) Normalize() (GoalDAGPlanV1, error) {
	if p.Version != GoalDAGVersionV1 || !goalDAGValidID(p.GoalID) || !goalDAGValidRevision(p.GoalRevision) ||
		!contract.ValidEvidenceDigest(p.ParentScopeDigest) || !contract.ValidEvidenceDigest(p.ParentTaskDigest) ||
		!contract.ValidEvidenceDigest(p.AcceptanceDigest) || len(p.Nodes) < 1 || len(p.Nodes) > GoalDAGMaxNodesV1 ||
		p.MaxParallel < 1 || p.MaxParallel > GoalDAGMaxParallelV1 || p.MaxParallel > len(p.Nodes) ||
		p.TotalMaxModelRequests == 0 || p.TotalMaxModelRequests > goalDAGMaxRequestsV1 {
		return GoalDAGPlanV1{}, goalDAGInvalid("invalid parent, capacity or request bound")
	}
	out := p
	out.Nodes = make([]GoalDAGNodeV1, len(p.Nodes))
	nodes := make(map[task.ID]GoalDAGNodeV1, len(p.Nodes))
	criteria := make(map[string]bool, len(p.Nodes))
	var total uint64
	for i, n := range p.Nodes {
		c, err := n.normalize()
		if err != nil || c.TaskID == p.GoalID || criteria[c.GoalCriterionID] {
			return GoalDAGPlanV1{}, goalDAGInvalid("invalid or duplicate node/criterion")
		}
		if _, exists := nodes[c.TaskID]; exists || c.MaxModelRequests > p.TotalMaxModelRequests-total {
			return GoalDAGPlanV1{}, goalDAGInvalid("duplicate node or request cap overflow")
		}
		total += c.MaxModelRequests
		nodes[c.TaskID] = c
		criteria[c.GoalCriterionID] = true
		out.Nodes[i] = c
	}
	if total != p.TotalMaxModelRequests {
		return GoalDAGPlanV1{}, goalDAGInvalid("request cap must equal exact node sum")
	}
	sort.Slice(out.Nodes, func(i, j int) bool { return out.Nodes[i].TaskID < out.Nodes[j].TaskID })
	visiting := make(map[task.ID]bool, len(nodes))
	ancestors := make(map[task.ID]map[task.ID]bool, len(nodes))
	var visit func(task.ID) (map[task.ID]bool, error)
	visit = func(id task.ID) (map[task.ID]bool, error) {
		if visiting[id] {
			return nil, goalDAGInvalid("dependency cycle")
		}
		if previous, ok := ancestors[id]; ok {
			return previous, nil
		}
		node, ok := nodes[id]
		if !ok {
			return nil, goalDAGInvalid("unknown dependency")
		}
		visiting[id] = true
		reached := make(map[task.ID]bool)
		for _, parent := range node.DependsOn {
			prior, err := visit(parent)
			if err != nil {
				return nil, err
			}
			reached[parent] = true
			for ancestor := range prior {
				reached[ancestor] = true
			}
		}
		delete(visiting, id)
		ancestors[id] = reached
		return reached, nil
	}
	for _, n := range out.Nodes {
		if _, err := visit(n.TaskID); err != nil {
			return GoalDAGPlanV1{}, err
		}
	}
	// 相同物理范围仅允许严格依赖顺序复用。实际路径重叠由 App 复核。
	for i, a := range out.Nodes {
		for _, b := range out.Nodes[i+1:] {
			samePhysical := a.PhysicalScopeDigest == b.PhysicalScopeDigest
			sameWorkspace := a.WorkspaceHash == b.WorkspaceHash
			sameState := a.StateScopeHash == b.StateScopeHash
			if samePhysical != (sameWorkspace && sameState) ||
				(!samePhysical && (sameWorkspace || sameState)) ||
				(samePhysical && !ancestors[a.TaskID][b.TaskID] && !ancestors[b.TaskID][a.TaskID]) {
				return GoalDAGPlanV1{}, goalDAGInvalid("ambiguous or concurrent shared resource scope")
			}
		}
	}
	return out, nil
}

func (n GoalDAGNodeV1) normalize() (GoalDAGNodeV1, error) {
	if !goalDAGValidID(n.TaskID) || !contract.ValidAcceptanceIdentifier(n.GoalCriterionID) ||
		!contract.ValidAcceptanceIdentifier(n.ChildCriterionID) || !goalDAGValidRevision(n.Plan.TaskRevision) ||
		!goalDAGValidRevision(n.Plan.DefinitionRevision) || !contract.ValidEvidenceDigest(n.Plan.Digest) ||
		!n.Definition.valid() || n.Definition.Revision != n.Plan.DefinitionRevision ||
		!contract.ValidEvidenceDigest(n.WorkspaceHash) || !contract.ValidEvidenceDigest(n.StateScopeHash) ||
		!contract.ValidEvidenceDigest(n.PhysicalScopeDigest) || !contract.ValidEvidenceDigest(n.ConfigFingerprint) ||
		!contract.ValidEvidenceDigest(n.TaskDigest) || n.MaxModelRequests == 0 || n.MaxModelRequests > goalDAGMaxRequestsV1 ||
		len(n.DependsOn) >= GoalDAGMaxNodesV1 {
		return GoalDAGNodeV1{}, goalDAGInvalid("invalid node anchors, scope, budget or edge count")
	}
	n.DependsOn = append(make([]task.ID, 0, len(n.DependsOn)), n.DependsOn...)
	sort.Slice(n.DependsOn, func(i, j int) bool { return n.DependsOn[i] < n.DependsOn[j] })
	for i, id := range n.DependsOn {
		if !goalDAGValidID(id) || id == n.TaskID || (i > 0 && n.DependsOn[i-1] == id) {
			return GoalDAGNodeV1{}, goalDAGInvalid("invalid dependency identity")
		}
	}
	return n, nil
}

// Validate 检查静态图自身的一致性；它不会读取实际作用域、计划或验收凭证。
func (p GoalDAGPlanV1) Validate() error {
	_, err := p.Normalize()
	return err
}

// Digest 按显式依赖而非输入排列裁定图的身份。
func (p GoalDAGPlanV1) Digest() (string, error) {
	c, err := p.Normalize()
	if err != nil {
		return "", err
	}
	return canonicaljson.Fingerprint("yifold.task.goal-dag.v1", c)
}

// Digest 冻结单个节点的原始锚点与直接依赖。
func (n GoalDAGNodeV1) Digest() (string, error) {
	c, err := n.normalize()
	if err != nil {
		return "", err
	}
	return canonicaljson.Fingerprint("yifold.task.goal-dag.node.v1", c)
}

// DecodeGoalDAGPlanV1 拒绝重复、缺失、别名、未知或非规范整数成员并返回规范图。
func DecodeGoalDAGPlanV1(raw []byte) (GoalDAGPlanV1, error) {
	var p GoalDAGPlanV1
	if len(raw) == 0 || len(raw) > GoalDAGMaxBytesV1 || !utf8.Valid(raw) {
		return p, goalDAGInvalid("invalid manifest bytes")
	}
	canonical, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil || json.Unmarshal(canonical, &p) != nil {
		return GoalDAGPlanV1{}, goalDAGInvalid("invalid manifest JSON")
	}
	typed, err := canonicaljson.Marshal(p)
	if err != nil || !bytes.Equal(canonical, typed) {
		return GoalDAGPlanV1{}, goalDAGInvalid("manifest members differ from exact schema")
	}
	for _, n := range p.Nodes {
		if n.DependsOn == nil {
			return GoalDAGPlanV1{}, goalDAGInvalid("edges must be an explicit array")
		}
	}
	return p.Normalize()
}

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
