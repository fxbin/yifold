//go:build darwin || linux

package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

var ErrRunExperiencePreviewV1 = errors.New("run experience preview unavailable or source changed")

// RunExperiencePreviewSelectionV1 只能选择已由宿主绑定的当前项目内的原任务、Run 和精确链头；
// 不接收路径、主体名称、证据正文或任何调用方声明的事实。
type RunExperiencePreviewSelectionV1 struct {
	Scope               memory.RunExperienceScopeV1
	TaskID              TaskID
	CurrentTaskRevision uint64
	RunID               domain.RunID
	Head                memory.EventEvidenceRef
	CriterionID         string
}

// RunExperiencePreviewV1 仅供审阅，不授予召回、学习、共享或验收权限。
type RunExperiencePreviewV1 struct {
	Experience         memory.RunExperienceV1       `json:"experience"`
	Counts             memory.RunExperienceCountsV1 `json:"counts"`
	ReviewOnly         bool                         `json:"review_only"`
	AcceptanceEvidence string                       `json:"acceptance_evidence"`
	UsageEvidence      string                       `json:"usage_evidence"`
	TransportEvidence  string                       `json:"transport_evidence"`
}

// ResolveRunExperienceProjectScopeV1 由当前本地宿主调用，验证私有状态及本机有效用户。
// 项目身份仅为精确工作区，不是同项目名称、团队成员资格或远端身份。
func ResolveRunExperienceProjectScopeV1(current TaskScope) (memory.RunExperienceScopeV1, error) {
	scope, _, physical, err := goalContinuationScopeV1(current)
	if err != nil {
		return memory.RunExperienceScopeV1{}, ErrRunExperiencePreviewV1
	}
	_, hash, err := scope.resolve()
	if err != nil {
		return memory.RunExperienceScopeV1{}, ErrRunExperiencePreviewV1
	}
	for _, dir := range []string{scope.StateDir, filepath.Join(scope.StateDir, "workspaces"), filepath.Dir(scope.databasePath(hash))} {
		if _, err := projectVerificationPairPrivateDir(dir); err != nil {
			return memory.RunExperienceScopeV1{}, ErrRunExperiencePreviewV1
		}
	}
	project, err := canonicaljson.Fingerprint("yifold.run-experience.local-project.v1", hash)
	if err != nil {
		return memory.RunExperienceScopeV1{}, ErrRunExperiencePreviewV1
	}
	owner, err := canonicaljson.Fingerprint("yifold.run-experience.local-owner.v1", uint64(os.Geteuid()))
	if err != nil {
		return memory.RunExperienceScopeV1{}, ErrRunExperiencePreviewV1
	}
	return memory.RunExperienceScopeV1{Kind: memory.RunExperienceProjectScopeV1, WorkspaceHash: hash, StateScopeHash: physical, ProjectDigest: project, OwnerDigest: owner}, nil
}

// experienceColdFileV1 只接受原普通私有文件及无边车的冷快照；链接或有待回放日志时不降级。
func experienceColdFileV1(path string) (os.FileInfo, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return nil, ErrRunExperiencePreviewV1
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() == 0 {
		return nil, ErrRunExperiencePreviewV1
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return nil, ErrRunExperiencePreviewV1
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
			return nil, ErrRunExperiencePreviewV1
		}
	}
	return info, nil
}

func experienceFileUnchangedV1(path string, original os.FileInfo) bool {
	current, err := experienceColdFileV1(path)
	return err == nil && os.SameFile(current, original) && current.Mode() == original.Mode() && current.Size() == original.Size() && current.ModTime().Equal(original.ModTime())
}

// experienceArtifactsV1 先固定所选链声明的唯一普通制品，限制读取体积。
// 旧内容校验器会解引用路径；因此禁止链接、异常长度及非本机所有文件，
// 在后续原事实核对完成后重新观察相同实体。不会扫描其他 Run 的制品。
func experienceArtifactsV1(events []domain.Event, root string) (map[string]os.FileInfo, error) {
	pins := map[string]os.FileInfo{}
	var total int64
	for _, event := range events {
		refs, err := eventArtifactRefs(event)
		if err != nil {
			return nil, ErrRunExperiencePreviewV1
		}
		var extra struct {
			PlannedBefore *contract.Ref `json:"planned_before_ref"`
			Prior         *contract.Ref `json:"prior_context_ref"`
			Project       *contract.Ref `json:"project_instructions_ref"`
			Content       *contract.Ref `json:"content_ref"`
			Protocol      *contract.Ref `json:"protocol_blocks_ref"`
		}
		if json.Unmarshal(event.Payload, &extra) != nil {
			return nil, ErrRunExperiencePreviewV1
		}
		for _, ref := range []*contract.Ref{extra.PlannedBefore, extra.Prior, extra.Project, extra.Content, extra.Protocol} {
			if ref != nil {
				refs = append(refs, *ref)
			}
		}
		for _, ref := range refs {
			digest := strings.TrimPrefix(ref.SHA256, "sha256:")
			if len(digest) != 64 || ref.SHA256 != "sha256:"+digest || strings.ToLower(digest) != digest {
				return nil, ErrRunExperiencePreviewV1
			}
			if _, err := hex.DecodeString(digest); err != nil {
				return nil, ErrRunExperiencePreviewV1
			}
			path := filepath.Join(root, "sha256", digest[:2], digest)
			info, err := experienceArtifactFileV1(path)
			if err != nil || ref.Bytes != info.Size() {
				return nil, ErrRunExperiencePreviewV1
			}
			if prior, ok := pins[path]; ok {
				if !sameExperienceFileV1(prior, info) {
					return nil, ErrRunExperiencePreviewV1
				}
				continue
			}
			total += info.Size()
			if len(pins) >= memory.RunExperienceMaxEvidenceRefsV1 || total > 128<<20 {
				return nil, ErrRunExperiencePreviewV1
			}
			if !experienceArtifactHashV1(path, info) {
				return nil, ErrRunExperiencePreviewV1
			}
			pins[path] = info
		}
	}
	return pins, nil
}

func experienceArtifactFileV1(path string) (os.FileInfo, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return nil, ErrRunExperiencePreviewV1
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 10<<20 {
		return nil, ErrRunExperiencePreviewV1
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return nil, ErrRunExperiencePreviewV1
	}
	return info, nil
}

func sameExperienceFileV1(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func experienceArtifactHashV1(path string, pin os.FileInfo) bool {
	root := filepath.Dir(filepath.Dir(filepath.Dir(path)))
	store := artifact.Store{Root: root}
	body, err := store.OpenBounded(contract.Ref{SHA256: "sha256:" + filepath.Base(path), Bytes: pin.Size()}, 10<<20)
	if err != nil || int64(len(body)) != pin.Size() {
		return false
	}
	after, err := experienceArtifactFileV1(path)
	return err == nil && sameExperienceFileV1(pin, after)
}

func experienceArtifactsUnchangedV1(pins map[string]os.FileInfo) bool {
	for path, pin := range pins {
		info, err := experienceArtifactFileV1(path)
		if err != nil || !sameExperienceFileV1(pin, info) || !experienceArtifactHashV1(path, info) {
			return false
		}
	}
	return true
}

func experienceWorkflowAbsentV1(path string) bool {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

func experienceAnchorV1(e domain.Event) memory.EventEvidenceRef {
	return memory.EventEvidenceRef{RunID: string(e.RunID), EventSeq: e.Seq, EventHash: "sha256:" + e.EventHash, EventType: string(e.Type)}
}

// experienceAttemptsV1 只从完整、已重放的 Journal 提取逻辑元数据。提供方报告字段可能被适配器归一或补算；没有原始证明时保留未知；
// 该路径没有可独立证明物理发送的通用回执，故不从响应事件推断物理传输。
func experienceAttemptsV1(events []domain.Event) ([]memory.RunExperienceAttemptV1, error) {
	attempts := []memory.RunExperienceAttemptV1{}
	indices := map[domain.AttemptID]int{}
	for _, e := range events {
		switch e.Type {
		case domain.EventModelRequestStarted:
			if e.AttemptID == nil || len(attempts) >= memory.RunExperienceMaxAttemptsV1 {
				return nil, ErrRunExperiencePreviewV1
			}
			if _, exists := indices[*e.AttemptID]; exists {
				return nil, ErrRunExperiencePreviewV1
			}
			indices[*e.AttemptID] = len(attempts)
			attempts = append(attempts, memory.RunExperienceAttemptV1{AttemptID: string(*e.AttemptID), Started: experienceAnchorV1(e)})
		case domain.EventModelResponseFinished, domain.EventModelRequestFailed:
			if e.AttemptID == nil {
				return nil, ErrRunExperiencePreviewV1
			}
			idx, exists := indices[*e.AttemptID]
			if !exists || attempts[idx].Finished != nil {
				return nil, ErrRunExperiencePreviewV1
			}
			r := experienceAnchorV1(e)
			attempts[idx].Finished = &r

		}
	}
	return attempts, nil
}

// experienceCandidateV1 冷读唯一已捕获有效原候选并重核终态、完整证据及审计。
// 调用方须先读取独立原 Journal 并固定所有声明制品，结束时复核返回的数据库 pin。
func experienceCandidateV1(ctx context.Context, state, hash string, run domain.RunProjection, events []domain.Event) (*memory.Candidate, os.FileInfo, error) {
	if !run.Terminal() || len(events) == 0 {
		return nil, nil, ErrRunExperiencePreviewV1
	}
	memoryPath := memoryDBPath(state, hash)
	memoryPin, err := experienceColdFileV1(memoryPath)
	if err != nil {
		return nil, nil, ErrRunExperiencePreviewV1
	}
	store, err := openReadOnlyMemory(state, hash)
	if err != nil {
		return nil, nil, ErrRunExperiencePreviewV1
	}
	inspected, err := store.Inspect(ctx, memory.CandidateID(hash, string(run.ID)))
	if err = errors.Join(err, store.Close()); err != nil {
		return nil, nil, ErrRunExperiencePreviewV1
	}
	c := inspected.Candidate
	if c.Status != memory.StatusActive || c.CreatedAt.After(time.Now().UTC()) || !c.ExpiresAt.After(time.Now().UTC()) || !c.CreatedAt.Equal(events[len(events)-1].OccurredAt) ||
		len(inspected.Audit) != 1 || inspected.Audit[0].CandidateID != c.ID || inspected.Audit[0].Action != memory.AuditCaptured || inspected.Audit[0].Reason != "" || !inspected.Audit[0].OccurredAt.Equal(c.CreatedAt) ||
		c.TaskPromptDigest != contract.FreeformTaskSpec(run.Task).PromptDigest || c.Outcome != run.Phase() || c.FailureClass != contract.ClassifyTerminal(events) {
		return nil, nil, ErrRunExperiencePreviewV1
	}
	trusted, err := trustedRunEvidence(events, run, state, hash)
	if err != nil || trusted != c.TrustedVerification {
		return nil, nil, ErrRunExperiencePreviewV1
	}
	evidence, err := memoryEvidenceFromEvents(events, state, hash)
	if err != nil || !reflect.DeepEqual(c.Evidence, evidence) || verifyCandidateEvidence(c, events, state, hash) != nil {
		return nil, nil, ErrRunExperiencePreviewV1
	}
	return &c, memoryPin, nil
}

// PreviewRunExperienceV1 从本地宿主当前已选项目的冷事实源生成脱敏观察。
// P0 只支持普通原 Task 分配；无法安全检查专属工作流领取及原验收时明确拒绝，
// 不调用旧 mode=ro WAL 读取器，也不创建候选或重新激活过期候选。
func (Service) PreviewRunExperienceV1(ctx context.Context, current TaskScope, selection RunExperiencePreviewSelectionV1) (RunExperiencePreviewV1, error) {
	var zero RunExperiencePreviewV1
	fail := func() (RunExperiencePreviewV1, error) { return zero, ErrRunExperiencePreviewV1 }
	if ctx == nil || ctx.Err() != nil || selection.TaskID == "" || selection.CurrentTaskRevision == 0 || selection.RunID == "" || selection.CriterionID != "" {
		return fail()
	}
	scope, err := ResolveRunExperienceProjectScopeV1(current)
	if err != nil || !reflect.DeepEqual(scope, selection.Scope) {
		return fail()
	}
	hash := scope.WorkspaceHash
	state := current.StateDir
	workflowPath := workflowDBPath(state, hash)
	// 旧 reservation 读取会打开 WAL；未接入冷验证前不能忽略可能的专属领取。
	if !experienceWorkflowAbsentV1(workflowPath) {
		return fail()
	}
	taskPath := current.databasePath(hash)
	taskPin, err := experienceColdFileV1(taskPath)
	if err != nil {
		return fail()
	}
	journalPath := filepath.Join(filepath.Dir(taskPath), "runs.db")
	journalPin, err := experienceColdFileV1(journalPath)
	if err != nil {
		return fail()
	}
	row, assignments, err := tasksqlite.ReadColdTask(ctx, taskPath, selection.TaskID)
	if err != nil || row.ID != selection.TaskID || row.Revision != selection.CurrentTaskRevision || row.WorkspaceHash != hash || row.WorkflowBinding != nil || row.WorkerDecisionThroughReviewAcceptance != nil {
		return fail()
	}
	var assignmentIndex = -1
	for i, a := range assignments {
		if a.RunID == selection.RunID {
			if assignmentIndex != -1 {
				return fail()
			}
			assignmentIndex = i
		}
	}
	if assignmentIndex < 0 {
		return fail()
	}
	assignment := assignments[assignmentIndex]
	if assignment.Revision == 0 || assignment.Revision > row.Revision {
		return fail()
	}
	j, err := journalsqlite.OpenBuilderJoinColdV1(ctx, journalPath, journalPin)
	if err != nil {
		return fail()
	}
	events, err := j.Load(ctx, selection.RunID)
	if err = errors.Join(err, j.Close()); err != nil || len(events) == 0 {
		return fail()
	}
	run, err := domain.Replay(events)
	if err != nil || run.Workspace != current.Workspace || run.ParentRunID != "" || requireTaskAssignmentRun(assignment, run, events[0], hash) != nil || rejectTaskParallelDecisionDeliveryMediaV1(events) != nil {
		return fail()
	}
	head := experienceAnchorV1(events[len(events)-1])
	if head != selection.Head {
		return fail()
	}
	artifactPins, err := experienceArtifactsV1(events, manifestArtifactRoot(state, hash))
	if err != nil {
		return fail()
	}
	frozen, err := readFrozenRunConfig(events, state, hash)
	var cfg contract.FrozenRunConfig
	if err != nil || len(frozen) == 0 || json.Unmarshal(frozen, &cfg) != nil || cfg.Projection.Preset != config.PresetCoding {
		return fail()
	}
	if err := checkRunArtifactReferences(events, state, hash); err != nil {
		return fail()
	}
	attempts, err := experienceAttemptsV1(events)
	if err != nil {
		return fail()
	}
	source := memory.RunExperienceSourceV1{RunID: string(selection.RunID), Task: &memory.RunExperienceTaskRefV1{TaskID: string(row.ID), TaskRevision: assignment.Revision}, Created: experienceAnchorV1(events[0]), Head: head}
	var candidate *memory.Candidate
	memoryPath := memoryDBPath(state, hash)
	var memoryPin os.FileInfo
	if run.Terminal() {
		candidate, memoryPin, err = experienceCandidateV1(ctx, state, hash, run, events)
		if err != nil {
			return fail()
		}
	}

	x, err := memory.NewRunExperienceV1(scope, source, candidate, nil, attempts)
	if err != nil {
		return fail()
	}
	counts, err := x.CountsV1()
	if err != nil {
		return fail()
	}
	again, err := ResolveRunExperienceProjectScopeV1(current)
	if err != nil || !reflect.DeepEqual(scope, again) || !experienceFileUnchangedV1(taskPath, taskPin) || !experienceFileUnchangedV1(journalPath, journalPin) ||
		!experienceArtifactsUnchangedV1(artifactPins) || (memoryPin != nil && !experienceFileUnchangedV1(memoryPath, memoryPin)) || (candidate != nil && !candidate.ExpiresAt.After(time.Now().UTC())) || ctx.Err() != nil {
		return fail()
	}
	if !experienceWorkflowAbsentV1(workflowPath) {
		return fail()
	}
	return RunExperiencePreviewV1{Experience: x, Counts: counts, ReviewOnly: true, AcceptanceEvidence: "unavailable", UsageEvidence: "unavailable", TransportEvidence: "unavailable"}, nil
}
