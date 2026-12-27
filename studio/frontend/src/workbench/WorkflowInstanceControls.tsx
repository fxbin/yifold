/**
 * [INPUT]: App 实例、审批提交状态、对账与返工投影。
 * [OUTPUT]: 从显式用户输入提交实例控制请求。
 * [POS]: 工作流目录使用同一请求和权威状态，界面不执行步骤。
 */
import { useId, useRef, useState } from "react";
import type { WorkflowAction, WorkflowControlRequest, WorkflowInstanceView } from "../desktop/types";
import { workflowPhaseLabel } from "./workflowConversation";
import { isParallelV2Workflow } from "./ParallelV2StatusPanel";
import { isParallelBatchV1Workflow } from "./ParallelBatchV1StatusPanel";

export type WorkflowControl = (request: WorkflowControlRequest) => Promise<void>;

interface WorkflowInstanceControlsProps {
  workspace: string;
  instance: WorkflowInstanceView;
  onControl: WorkflowControl;
  onOpenRun?: (runID: string) => void;
  approvalInFlight?: boolean;
}

const exactID = (value: string | undefined): value is string => typeof value === "string" && value.length > 0 && value.trim() === value;
const reconciliationVerdicts = new Set(["applied_success", "applied_failure", "not_applied", "abort_run"]);

/** 只对同一当前工作流步骤的原运行和原操作提供对账入口。 */
function currentReconciliation(workspace: string, instance: WorkflowInstanceView): boolean {
  const pending = instance.pending_reconcile;
  const node = instance.steps?.[instance.resume_index];
  const attempts = node?.attempts;
  return Boolean(pending && workspace.trim() && exactID(instance.workflow_id) &&
    Number.isSafeInteger(instance.sequence) && (instance.sequence ?? 0) > 0 &&
    node && exactID(node.id) && (node.state === "running" || node.state === "uncertain") &&
    exactID(node.run_id) && node.run_id === pending.run_id &&
    (!attempts?.length || attempts[attempts.length - 1].run_id === pending.run_id) &&
    exactID(pending.operation_id) && exactID(pending.tool_name) &&
    (pending.side_effect_class === "workspace" || pending.side_effect_class === "process") &&
    instance.operation_liveness !== "in_flight");
}

/** 同一父控制器未结算的提交继续持锁；其对账草稿不能随新坐标迁移。 */
export function WorkflowInstanceControls(props: WorkflowInstanceControlsProps) {
  const { workspace, instance, onControl } = props;
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const node = instance.steps?.[instance.resume_index];
  const pending = instance.pending_reconcile;
  const current = currentReconciliation(workspace, instance);
  const draftKey = pending ? JSON.stringify([workspace, instance.workflow_id, instance.sequence,
    node?.id, node?.run_id, pending.run_id, pending.operation_id, pending.tool_name, pending.side_effect_class, current]) : "ordinary";

  const submit = async (request: WorkflowControlRequest) => {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    try {
      await onControl(request);
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  };

  // 以原身份同步替换表单（而非提交后或 effect 中清空），A→B→A 也不会还原旧核查。
  return <WorkflowControlDraft key={draftKey} {...props} onControl={submit} busy={busy} />;
}

function WorkflowControlDraft({
  workspace, instance, onControl, onOpenRun, approvalInFlight = false, busy,
}: WorkflowInstanceControlsProps & { busy: boolean }) {
  const [reason, setReason] = useState("");
  const [target, setTarget] = useState("");
  const [verdict, setVerdict] = useState("");
  const [evidence, setEvidence] = useState("");
  const impactId = useId();
  if (isParallelBatchV1Workflow(instance)) return <p role="status">并行批次 V1 仅供查看；普通工作流操作不可用。</p>;
  if (isParallelV2Workflow(instance)) return <p role="status">并行 V2 仅供查看；普通工作流操作不可用。</p>;
  const node = instance.steps[instance.resume_index];
  const approval = instance.pending_approval;
  const reconcile = instance.pending_reconcile;
  const gate = !instance.paused && instance.phase === "waiting_human";
  const canDecide = gate || (!instance.paused && Boolean(approval));
  const retryTargets = instance.retry_targets ?? [];
  const retryTarget = retryTargets.includes(target) ? target : retryTargets[0];
  const reconcileMatches = !reconcile || currentReconciliation(workspace, instance);
  const canControl = Boolean(!approvalInFlight && instance.sequence && !instance.finished && node && instance.phase !== "binding_unconfirmed" && reconcileMatches);
  const validReconciliation = Boolean(reconcile && reconcileMatches && reason.trim() && reconciliationVerdicts.has(verdict) &&
    (!instance.paused || verdict === "abort_run") && (reconcile.side_effect_class !== "process" || evidence.trim()));

  const submit = async (action: WorkflowAction) => {
    if (!instance.sequence || busy || !canControl || (action !== "advance" && !reason.trim())) return;
    const request: WorkflowControlRequest = {
      workspace, workflow_id: instance.workflow_id, sequence: instance.sequence, action,
      reason: reason.trim() || undefined,
    };
    if (action === "approve" || action === "reject") {
      request.step_id = node.id;
      request.run_id = approval?.run_id;
      request.operation_id = approval?.operation_id;
      request.fingerprint = approval?.fingerprint;
    } else if (action === "retry") {
      request.step_id = retryTarget;
    } else if (action === "reconcile") {
      if (!reconcile || !validReconciliation || !currentReconciliation(workspace, instance)) return;
      request.step_id = node.id;
      request.run_id = reconcile.run_id;
      request.operation_id = reconcile.operation_id;
      request.verdict = verdict;
      request.evidence = evidence.trim() || undefined;
    }
    await onControl(request);
  };

  return (
    <div className="wb-wf-attempts">
      <details>
        <summary>阶段尝试</summary>
        <ol>
          {instance.steps.map((step) => (
            <li key={step.id}>
              <strong>{step.id}</strong>
              {(step.attempts ?? []).map((attempt) => (
                <div key={attempt.number}>
                  第 {attempt.number} 次 · {workflowPhaseLabel(attempt.state === "succeeded" ? "completed" : attempt.state)}
                  {attempt.error_class && <span> · {attempt.error_class}</span>}
                  {attempt.decision && <span> · {attempt.decision === "approve" ? "通过" : "拒绝"}</span>}
                  {attempt.run_id && onOpenRun && (
                    <button type="button" className="wb-ghost" onClick={() => onOpenRun(attempt.run_id!)}>
                      查看运行 {attempt.run_id}
                    </button>
                  )}
                </div>
              ))}
            </li>
          ))}
        </ol>
      </details>
      {instance.finish_reason && <p>{instance.finish_reason}</p>}
      {!reconcileMatches && <p role="alert">原待对账操作与当前工作流步骤或运行无法核对，请刷新后重新核实，不提交对账。</p>}
      {canControl && (
        <fieldset disabled={busy} aria-label="实例操作">
          {canDecide && <p>{approval?.summary || `确认人工门「${node.id}」`}</p>}
          {reconcile && <p style={{ overflowWrap: "anywhere" }}>工作流 <code>{instance.workflow_id}</code> · 序号 {instance.sequence} · 步骤 <code>{node.id}</code> · 运行 <code>{reconcile.run_id}</code> · 操作 <code>{reconcile.operation_id}</code> · {reconcile.tool_name}（{reconcile.side_effect_class}）</p>}
          <label>操作原因 <input value={reason} onChange={(event) => setReason(event.target.value)} maxLength={256} /></label>
          <div className="wb-wf-history-actions">
            {canDecide && (
              <>
                <button type="button" disabled={!reason.trim()} onClick={() => void submit("approve")}>通过</button>
                <button type="button" disabled={!reason.trim()} onClick={() => void submit("reject")}>拒绝</button>
              </>
            )}
            {retryTarget && (
              <>
                <label>返工起点
                  <select value={retryTarget} onChange={(event) => setTarget(event.target.value)}>
                    {retryTargets.map((item) => <option key={item}>{item}</option>)}
                  </select>
                </label>
                <button type="button" disabled={!reason.trim()} onClick={() => void submit("retry")}>确认返工</button>
              </>
            )}
            {reconcile && (
              <>
                <label>对账结论
                  <select value={verdict} onChange={(event) => setVerdict(event.target.value)}>
                    <option value="">选择结论</option>
                    {!instance.paused && (
                      <>
                        <option value="applied_success">已生效并成功</option>
                        <option value="applied_failure">已生效但失败</option>
                        <option value="not_applied">未生效</option>
                      </>
                    )}
                    <option value="abort_run">终止运行</option>
                  </select>
                </label>
                <label>对账证据 <input value={evidence} onChange={(event) => setEvidence(event.target.value)} /></label>
                <p id={impactId} aria-live="polite" style={{ flexBasis: "100%" }}>
                  {verdict === "abort_run"
                    ? "提交将记录人工对账结论并终止当前运行，不恢复该运行，不撤销已发生的副作用，也不等于验收。工作流仍按原规则处理，不等于取消整个工作流。"
                    : reconciliationVerdicts.has(verdict)
                      ? "提交将记录人工对账结论并尝试恢复当前运行，可能继续执行命令或调用模型，工作流可能按原规则推进后续步骤。仍受原有权限、预算、审批和冻结工作区条件约束，可能停下，不保证完成。"
                      : "选择对账结论后核对提交影响：非终止结论可能恢复当前运行，终止则只结束当前运行，不等于取消整个工作流。"}
                </p>
                <button type="button" aria-describedby={impactId} disabled={!validReconciliation} onClick={() => void submit("reconcile")}>提交对账</button>
              </>
            )}
            {instance.paused ? (
              <button type="button" disabled={!reason.trim()} onClick={() => void submit("resume")}>解除暂停</button>
            ) : (
              <>
                {!canDecide && !reconcile && !retryTarget && <button type="button" onClick={() => void submit("advance")}>继续推进</button>}
                <button type="button" disabled={!reason.trim()} onClick={() => void submit("pause")}>暂停</button>
              </>
            )}
            {!reconcile && <button type="button" disabled={!reason.trim()} onClick={() => void submit("cancel")}>取消实例</button>}
          </div>
        </fieldset>
      )}
    </div>
  );
}
