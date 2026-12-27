// [INPUT]: 探索角色的五类明确资料、用户确认的摘要与配置预算。
// [OUTPUT]: 隔离的提案和审查运行、待人工选择的报告及可冷读的运行锚点。
// [POS]: 工作流依赖决定下一步。每个角色只调用一次，失败或中断不自动重派。

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

var studyID = regexp.MustCompile("^study_[0-9a-f]{64}$")

// DiscoveryPreview 显示进入两个模型请求的材料。缺项时不提供启动摘要。
type DiscoveryPreview struct {
	ID            string                   `json:"id,omitempty"`
	Input         assistant.DiscoveryInput `json:"input"`
	Missing       []string                 `json:"missing"`
	Digest        string                   `json:"digest,omitempty"`
	ConfirmDigest string                   `json:"confirm_digest,omitempty"`
}

// PreviewDiscovery 每类只选最近有效的一条。不会选择背景、偏好或其他角色资料。
func (Service) PreviewDiscovery(state, trial string) (DiscoveryPreview, error) {
	d, err := SelectAssistant("explorer", "")
	if err != nil {
		return DiscoveryPreview{}, err
	}
	rows, err := (PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityMemory}).List(false)
	if err != nil {
		return DiscoveryPreview{}, err
	}
	input := assistant.DiscoveryInput{Trial: trial, Evidence: []assistant.Observation{}}
	for _, kind := range assistant.DiscoveryKinds() {
		for _, r := range rows {
			if r.Kind != kind {
				continue
			}
			input.Evidence = append(input.Evidence, assistant.Observation{ID: r.ID, Kind: kind, Text: r.Text, Source: r.Source, RecordedAt: r.Created})
			break
		}
	}
	digest, err := input.Digest()
	if err != nil {
		return DiscoveryPreview{}, err
	}
	p := DiscoveryPreview{Input: input, Missing: input.Missing()}
	if len(p.Missing) == 0 {
		raw, err := discoveryQuestion(input, nil)
		if err != nil || len(raw) > AssistantQuestionLimit/2 {
			return DiscoveryPreview{}, errors.New("请精简本次五类材料，给审查保留回复空间")
		}
		p.Digest = digest
		p.ID = "study_" + strings.TrimPrefix(digest, "sha256:")
	}
	return p, nil
}

// DiscoveryRun 只持有实际运行及其身份，正文由 Journal 回放。
type DiscoveryRun struct {
	Session string       `json:"session"`
	ID      domain.RunID `json:"run_id"`
	Config  string       `json:"config_fingerprint"`
}

// DiscoveryReceipt 冻结跨会话交接和人工选择。每个外部动作前先记录意图。
type DiscoveryReceipt struct {
	ID               string                  `json:"id"`
	InputDigest      string                  `json:"input_digest"`
	Phase            string                  `json:"phase"`
	Planner          DiscoveryRun            `json:"planner"`
	Reviewer         DiscoveryRun            `json:"reviewer"`
	Pick             int                     `json:"pick,omitempty"`
	TaskID           TaskID                  `json:"task_id,omitempty"`
	WorkspaceHash    string                  `json:"workspace_hash,omitempty"`
	Selection        *DiscoverySelection     `json:"selection,omitempty"`
	SelectionConfirm string                  `json:"selection_confirm,omitempty"`
	ChoiceRevision   uint64                  `json:"choice_revision,omitempty"`
	ChoiceReason     string                  `json:"choice_reason,omitempty"`
	Native           *discoveryNativeReceipt `json:"native,omitempty"`
}

// DiscoveryReport 让用户在同一视图里核对原始证据、实验与反例。
type DiscoveryReport struct {
	DiscoveryReceipt
	Input assistant.DiscoveryInput `json:"input"`
	assistant.Proposals
	assistant.Challenges
	Digest          string `json:"report_digest,omitempty"`
	nativeResources *DiscoveryNativeResources
}

// DiscoveryRequest 是一次性授权。资料和模型选择都由调用方明确提供。
type DiscoveryRequest struct {
	StateDir    string
	Trial       string
	Confirm     string
	AllowMemory bool
	Config      config.Config
	Selection   *DiscoverySelection
	native      *nativeDiscoveryRunFence
}

// previewDiscoveryRequest 保留旧的最近资料入口，明确选择时绝不回退到它。
func (service Service) previewDiscoveryRequest(ctx context.Context, state, trial string, selection *DiscoverySelection) (DiscoveryPreview, error) {
	if selection == nil {
		return service.PreviewDiscovery(state, trial)
	}
	return service.PreviewSelectedDiscovery(ctx, state, trial, *selection)
}

func discoveryConfirmation(p DiscoveryPreview, selection *DiscoverySelection) string {
	if selection != nil {
		return p.ConfirmDigest
	}
	return p.Digest
}

func discoveryReceiptMatches(r DiscoveryReceipt, p DiscoveryPreview) bool {
	if p.Digest == "" || p.Digest != r.InputDigest {
		return false
	}
	if r.Selection != nil {
		return p.ConfirmDigest != "" && p.ConfirmDigest == r.SelectionConfirm
	}
	return p.ConfirmDigest == "" && r.SelectionConfirm == ""
}

// selectedDiscoveryProvider 是合成及注入 Provider 的最后请求边界；内置 HTTP
// 协议还在持久发送意图之后、下游 RoundTrip 之前复用同一只读检查。
type selectedDiscoveryProvider struct {
	next  ports.Provider
	guard func(context.Context) error
}

func (p selectedDiscoveryProvider) Stream(ctx context.Context, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if err := p.guard(ctx); err != nil {
		return err
	}
	return p.next.Stream(ctx, request, emit)
}

// discoveryQuestion 只向审查员转交已经通过结构校验的提案。
func discoveryQuestion(input assistant.DiscoveryInput, p *assistant.Proposals) (string, error) {
	raw, err := json.Marshal(struct {
		assistant.DiscoveryInput
		Proposal *assistant.Proposals `json:"proposal,omitempty"`
	}{input, p})
	if err != nil || len(raw) > AssistantQuestionLimit || string(contract.Redact(raw)) != string(raw) {
		return "", errors.New("探索材料超出限制或包含敏感值")
	}
	return string(raw), nil
}

// discoveryStageConfig 独立运行共享总上限。单阶段不得借用另一阶段的剩余额度。
func discoveryStageConfig(base config.Config, review bool) (config.Config, error) {
	if base.Budget.MaxTurns < 2 {
		return config.Config{}, errors.New("探索与审查需要至少两轮总预算")
	}
	base.Budget.MaxInputTokens /= 2
	base.Budget.MaxOutputTokens /= 2
	if base.Budget.MaxCostUSD > 0 && base.Budget.MaxCostUSD/2 == 0 {
		return config.Config{}, errors.New("invalid discovery cost budget")
	}
	base.Budget.MaxCostUSD /= 2
	base.Budget.MaxTurns = 1
	return AssistantConfig(base, assistant.DiscoveryRole(review))
}

// discoveryGraph 复用工作流依赖规则。人工选择不属于模型可执行的节点。
func discoveryGraph(hash string) (workflow.Definition, error) {
	nodes, err := builderAgentNodes([]workflow.BuilderNode{
		{ID: "proposal", Kind: "analyse", Goal: "提出两项有证据引用的试验"},
		{ID: "challenge", Kind: "analyse", Goal: "独立反驳并核对停止条件", DependsOn: []string{"proposal"}},
		{ID: "choose", Kind: "human", Goal: "人工选择是否立项", DependsOn: []string{"challenge"}},
	})
	if err != nil {
		return workflow.Definition{}, err
	}
	return workflow.NewDefinition(hash, workflow.DefinitionDraft{ID: "personal-discovery", Name: "机会探索", Nodes: nodes}, 1)
}

// discoveryStage 驱动一次真实助手运行，返回的正文必须能从持久化事实中重建。
func (service Service) discoveryStage(ctx context.Context, state string, cfg config.Config, input assistant.DiscoveryInput, p *assistant.Proposals) (DiscoveryRun, string, error) {
	question, err := discoveryQuestion(input, p)
	if err != nil {
		return DiscoveryRun{}, "", err
	}
	result, err := service.AskAssistant(ctx, AssistantScope{StateDir: state, Config: cfg}, AssistantMessage{Text: question})
	ref := DiscoveryRun{Session: result.SessionID, ID: result.ID, Config: cfg.Fingerprint()}
	if err != nil {
		return ref, "", err
	}
	turn, err := service.discoveryTurn(ctx, state, ref, p != nil)
	if err != nil || turn.Question != question {
		return ref, "", errors.Join(ErrStateCorrupt, err)
	}
	return ref, turn.Response, nil
}

// RunDiscovery 固定两次单轮调用。任一检查失败就停止，只有新试验名或新资料才有新身份。
func (service Service) RunDiscovery(ctx context.Context, req DiscoveryRequest) (result DiscoveryReport, err error) {
	if !req.AllowMemory || !contract.ValidEvidenceDigest(req.Confirm) {
		return result, errors.New("请核对预览并明确指定 --allow memory 和 --confirm")
	}
	if req.native != nil && req.Selection == nil {
		return result, errors.New("原生探索必须明确选材")
	}
	if req.Selection != nil {
		selection := *req.Selection
		req.Selection = &selection
	}
	preview, err := service.previewDiscoveryRequest(ctx, req.StateDir, req.Trial, req.Selection)
	if err != nil {
		return result, err
	}
	if preview.Digest == "" || discoveryConfirmation(preview, req.Selection) != req.Confirm {
		return result, errors.New("资料缺失或已改变，请重新预览")
	}
	planner, err := discoveryStageConfig(req.Config, false)
	if err != nil {
		return result, err
	}
	reviewer, err := discoveryStageConfig(req.Config, true)
	if err != nil {
		return result, err
	}
	wall, err := req.Config.WallTime()
	if err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, wall)
	defer cancel()
	root, err := (AssistantScope{StateDir: req.StateDir, Config: planner}).prepare()
	if err != nil {
		return result, err
	}
	hash, err := WorkspaceHash(root, planner)
	if err != nil {
		return result, err
	}
	if err = enforceAdmissionGate(root, hash, planner); err != nil {
		return result, err
	}
	graph, err := discoveryGraph(hash)
	if err != nil {
		return result, err
	}
	name := preview.ID + ".json"
	err = withAssistantState(req.StateDir, name, true, func(store *os.Root) error {
		if _, e := store.Lstat(name); !errors.Is(e, os.ErrNotExist) {
			return errors.New("此次探索已领取，请查询 report。不会重复派发")
		}
		receipt := DiscoveryReceipt{ID: preview.ID, InputDigest: preview.Digest}
		if req.Selection != nil {
			selection := *req.Selection
			selection.StateDir = ""
			if err := validateSelection(selection); err != nil || !contract.ValidEvidenceDigest(preview.ConfirmDigest) {
				return errors.Join(errors.New("无效的明确选材确认"), err)
			}
			receipt.Selection, receipt.SelectionConfirm = &selection, preview.ConfirmDigest
		}
		save := func() error {
			if req.native == nil {
				return saveCheckpoint(store, name, receipt)
			}
			if err := req.native.verifyRoot(store); err != nil {
				return err
			}
			return saveNativeDiscoveryCheckpoint(store, name, receipt)
		}
		if req.native != nil {
			if err := req.native.recheck(ctx, store); err != nil {
				return err
			}
			if preview.ID != req.native.plan.ID || preview.Digest != req.native.plan.InputDigest {
				return ErrStateCorrupt
			}
			marker := req.native.marker
			receipt.Native = &marker
			receipt.Phase = "proposal_started"
			if e := saveNativeDiscoveryClaim(store, name, receipt); e != nil {
				return e
			}
			req.native.claimed = true
			if err := req.native.verifyRoot(store); err != nil {
				return err
			}
		}
		states := map[string]workflow.StepState{"proposal": workflow.StepPending, "challenge": workflow.StepPending, "choose": workflow.StepPending}
		var p *assistant.Proposals
		for _, stage := range graph.Nodes {
			if e := ctx.Err(); e != nil {
				return e
			}
			wave, e := workflow.BuilderAgentReadyWave(graph, states)
			if e != nil {
				return e
			}
			current, e := service.previewDiscoveryRequest(ctx, req.StateDir, req.Trial, receipt.Selection)
			if e != nil || !discoveryReceiptMatches(receipt, current) || discoveryConfirmation(current, receipt.Selection) != req.Confirm {
				return errors.Join(errors.New("授权资料已失效，停止后续动作"), e)
			}
			if stage.Kind == workflow.StepKindAccept {
				if wave.HumanReview != stage.ID {
					return ErrStateCorrupt
				}
				receipt.Phase = "awaiting_choice"
				if e = save(); e != nil {
					return e
				}
				result, e = service.materializeDiscovery(ctx, req.StateDir, receipt)
				return e
			}
			if len(wave.ReadyWorkers) != 1 || wave.ReadyWorkers[0] != stage.ID {
				return ErrStateCorrupt
			}
			receipt.Phase = stage.ID + "_started"
			if e = save(); e != nil {
				return e
			}
			if receipt.Selection != nil {
				// 外部模型调用不占委托锁；持久化意图后、真正发起前重验明确选择。
				confirmed, e := service.previewDiscoveryRequest(ctx, req.StateDir, req.Trial, receipt.Selection)
				if e != nil || !discoveryReceiptMatches(receipt, confirmed) {
					return errors.Join(errors.New("已预留但资料或决定失效，停止发送，不会自动重派"), e)
				}
			}
			cfg := planner
			if p != nil {
				cfg = reviewer
			}
			runner := service
			nativeStage := 0
			if p != nil {
				nativeStage = 1
			}
			if req.native != nil {
				if err := req.native.recheck(ctx, store); err != nil {
					return err
				}
				proof := req.native.proof(nativeStage)
				if cfg.Fingerprint() != proof.ConfigFingerprint || cfg.Agent == nil || cfg.Agent.ID != proof.RoleID {
					return ErrStateCorrupt
				}
				question, err := discoveryQuestion(preview.Input, p)
				if err != nil {
					return err
				}
				runner.nativeDiscoveryWire = newNativeDiscoveryWire(req.native.plan.Stages[nativeStage], proof.Protocol, proof.Model, question)
			}
			if receipt.Selection != nil {
				frozen := receipt
				runner.selectedDiscoveryGuard = func(callCtx context.Context) error {
					if err := callCtx.Err(); err != nil {
						return err
					}
					current, err := service.previewDiscoveryRequest(callCtx, req.StateDir, req.Trial, frozen.Selection)
					if err != nil || !discoveryReceiptMatches(frozen, current) {
						return errors.New("明确选材或决定已失效，禁止发送本次模型请求")
					}
					if req.native != nil {
						return req.native.consume(callCtx, store, nativeStage)
					}
					return callCtx.Err()
				}
			}
			ref, raw, e := runner.discoveryStage(ctx, req.StateDir, cfg, preview.Input, p)
			if req.native != nil {
				if ref.Session == "" || ref.ID == "" {
					ref = DiscoveryRun{}
				}
				if e == nil {
					e = service.verifyNativeDiscoveryStage(ctx, req.StateDir, ref, req.native.proof(nativeStage), service.NewProvider != nil)
				}
			}
			if p == nil {
				receipt.Planner = ref
				if e == nil {
					var parsed assistant.Proposals
					parsed, e = preview.Input.ParseProposals(raw)
					p = &parsed
				}
			} else {
				receipt.Reviewer = ref
				if e == nil {
					_, e = preview.Input.ParseReviews(raw, *p)
				}
			}
			if e != nil {
				receipt.Phase = stage.ID + "_stopped"
				return errors.Join(e, save())
			}
			states[stage.ID] = workflow.StepSucceeded
			receipt.Phase = stage.ID + "_complete"
			if e = save(); e != nil {
				return e
			}
		}
		return ErrStateCorrupt
	})
	if err != nil {
		return DiscoveryReport{}, fmt.Errorf("探索 %s: %w", preview.ID, err)
	}
	return result, nil
}

// discoveryTurn 核对独立会话、单轮终态、定义和执行指纹。
func (service Service) discoveryTurn(ctx context.Context, state string, ref DiscoveryRun, review bool) (AssistantTurn, error) {
	turns, err := service.AssistantHistory(ctx, state, ref.Session)
	if err != nil {
		return AssistantTurn{}, err
	}
	if len(turns) != 1 || turns[0].RunID != ref.ID || turns[0].State != domain.RunCompleted || turns[0].ConfigFingerprint != ref.Config || turns[0].AgentDigest != assistant.DiscoveryRole(review).Fingerprint() {
		return AssistantTurn{}, ErrStateCorrupt
	}
	return turns[0], nil
}

// materializeDiscovery 逐字核对前后两条输入，再从原回执恢复用户看到的精确报告。
func (service Service) materializeDiscovery(ctx context.Context, state string, r DiscoveryReceipt) (DiscoveryReport, error) {
	out := DiscoveryReport{DiscoveryReceipt: r}
	if r.Phase != "awaiting_choice" && r.Phase != "dismissed" && r.Phase != "adopting" && r.Phase != "adopted" {
		return out, nil
	}
	if r.Native != nil {
		if err := verifyNativeDiscoveryReceipt(r); err != nil {
			return out, err
		}
		// Use the resource projection from the very same strict checks
		// that previously returned only success/failure; it is not serialized
		// into receipt/report bytes or their digest.
		out.nativeResources = service.nativeDiscoveryResources(ctx, state, r)
		if out.nativeResources == nil || out.nativeResources.VerifiedStageCount != 2 {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			return out, ErrStateCorrupt
		}
	}
	first, err := service.discoveryTurn(ctx, state, r.Planner, false)
	if err != nil {
		return out, err
	}
	if json.Unmarshal([]byte(first.Question), &out.Input) != nil {
		return out, ErrStateCorrupt
	}
	question, err := discoveryQuestion(out.Input, nil)
	if err != nil || question != first.Question {
		return out, ErrStateCorrupt
	}
	digest, err := out.Input.Digest()
	if err != nil || digest != r.InputDigest {
		return out, ErrStateCorrupt
	}
	if r.Selection != nil {
		// 历史报告保留原事实，即使决定后来失效；只核对实际冻结输入对应的明确选择。
		q := r.Selection
		ids := map[string]string{"intent": q.IntentID, "constraint": q.ConstraintID, "case": q.CaseID, "signal": q.SignalID, "counterexample": q.CounterexampleID}
		if len(out.Input.Evidence) != len(ids) {
			return DiscoveryReport{}, ErrStateCorrupt
		}
		for _, item := range out.Input.Evidence {
			if ids[item.Kind] == "" || ids[item.Kind] != item.ID {
				return DiscoveryReport{}, ErrStateCorrupt
			}
			delete(ids, item.Kind)
		}
	}
	out.Proposals, err = out.Input.ParseProposals(first.Response)
	if err != nil {
		return out, err
	}
	second, err := service.discoveryTurn(ctx, state, r.Reviewer, true)
	if err != nil {
		return out, err
	}
	expected, err := discoveryQuestion(out.Input, &out.Proposals)
	if err != nil || second.Question != expected {
		return out, ErrStateCorrupt
	}
	out.Challenges, err = out.Input.ParseReviews(second.Response, out.Proposals)
	if err != nil {
		return out, err
	}
	out.Digest, err = canonicaljson.Fingerprint("assistant-report-v1", struct {
		Input             string
		Planner, Reviewer DiscoveryRun
		Options           assistant.Proposals
		Reviews           assistant.Challenges
	}{digest, r.Planner, r.Reviewer, out.Proposals, out.Challenges})
	if err != nil {
		return out, err
	}
	if r.Selection != nil {
		// 旧报告摘要不变；明确选材报告的采用摘要同时绑定原决定确认。
		out.Digest, err = canonicaljson.Fingerprint("yifold-selected-discovery-report-v1", struct {
			Report    string
			Confirm   string
			Selection DiscoverySelection
		}{out.Digest, r.SelectionConfirm, *r.Selection})
		if err != nil {
			return out, err
		}
	}
	if r.Native != nil {
		out.Digest, err = canonicaljson.Fingerprint("yifold-native-discovery-report-v1", struct {
			Report string
			Native discoveryNativeReceipt
		}{out.Digest, *r.Native})
		if err != nil {
			return DiscoveryReport{}, err
		}
	}
	if r.ChoiceRevision != 0 {
		// 每次明确搁置/重开都更换确认摘要；既有历史证据和试验身份保持原样。
		out.Digest, err = canonicaljson.Fingerprint("yifold-discovery-choice-report-v1", struct {
			Report   string
			Revision uint64
			Reason   string
		}{out.Digest, r.ChoiceRevision, r.ChoiceReason})
	}
	return out, err
}
