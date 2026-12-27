/**
 * [INPUT]: 真实对账表单、四种人工判定、完全合成的原工作流坐标。
 * [OUTPUT]: 提交前可见且供辅助技术读取的执行影响；仅明确点击才发原请求。
 * [POS]: 桌面桥与工作流控制回调是记录型替身，不执行实际命令或模型。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { WorkflowControlRequest, WorkflowInstanceView } from "../desktop/types";

const bridge = vi.hoisted(()=>({resolveReconcile:vi.fn(async (_request: unknown)=>({}))}));
vi.mock("../desktop/client",()=>({desktop:bridge}));
import { ReconciliationPanel } from "./RecoveryPanel";
import { WorkflowInstanceControls } from "./WorkflowInstanceControls";

const verdicts = ["applied_success","applied_failure","not_applied","abort_run"] as const;
type Verdict = typeof verdicts[number];
const workspace="/synthetic/reconciliation-consent";
const run="run_original";
const operation="op_original";
const reason="依据原运行证据作出人工判定";
const evidence="fixture:original-receipt";
const workflow: WorkflowInstanceView = {
  workflow_id:"wf_original",sequence:12,created_at:"2026-12-27T00:00:00Z",
  phase:"waiting_reconcile",finished:false,resume_index:0,operation_liveness:"owner_lost",
  pending_reconcile:{run_id:run,operation_id:operation,tool_name:"exec_command",side_effect_class:"process"},
  steps:[{id:"program",kind:"verify",state:"uncertain",run_id:run,run_phase:"waiting_reconcile",
    attempts:[{number:1,started_seq:5,state:"uncertain",run_id:run}]}],
};

function submitDescription(button: HTMLElement) {
  const ids = (button.getAttribute("aria-describedby") || "").split(/\s+/).filter(Boolean);
  const nodes = ids.map(id=>document.getElementById(id)).filter((item):item is HTMLElement=>!!item);
  return {nodes,text:nodes.map(item=>item.textContent || "").join(" ")};
}
function assertImpact(button: HTMLElement, verdict: Verdict, isWorkflow: boolean) {
  const description=submitDescription(button);
  if (!description.text) console.info("old submit has no described impact",verdict,isWorkflow ? "workflow" : "standalone");
  expect(description.nodes.length).toBeGreaterThan(0);
  for(const node of description.nodes) expect(node).toBeVisible();
  expect(button).toHaveAccessibleDescription(description.text.trim());
  if(verdict==="abort_run"){
    expect(description.text).toContain("终止当前运行");
    expect(description.text).toContain("不恢复该运行");
    expect(description.text).toContain("不撤销");
    expect(description.text).toContain("不等于验收");
    expect(description.text).not.toContain("尝试恢复当前运行");
    if(isWorkflow) expect(description.text).toContain("不等于取消整个工作流");
  }else{
    for(const fact of ["记录人工对账结论","尝试恢复当前运行","命令","模型","权限","预算","审批","冻结工作区","不保证完成"]){
      expect(description.text).toContain(fact);
    }
    expect(description.text).not.toContain("不会自动继续执行");
    if(isWorkflow){
      expect(description.text).toContain("原规则");
      expect(description.text).toContain("后续步骤");
    }
  }
}

// 一次界面操作就是原有提交；选择结论、填写证据、读取说明均不是派发。
describe("人工对账提交前明确影响",()=>{
  beforeEach(()=>vi.clearAllMocks());
  afterEach(cleanup);
  it.each(verdicts)("独立运行 %s：原请求一次，提交前有匹配结论的影响说明",async(verdict)=>{
    render(<ReconciliationPanel workspace={workspace} runId={run} events={[]} onDone={vi.fn()} onError={vi.fn()}/>);
    const button=screen.getByRole("button",{name:"提交人工对账"});
    expect(button).toBeDisabled();
    fireEvent.change(screen.getByLabelText("操作 ID"),{target:{value:operation}});
    fireEvent.change(screen.getByLabelText("人工核查说明"),{target:{value:reason}});
    fireEvent.change(screen.getByLabelText("证据引用"),{target:{value:evidence}});
    // 各用例明确切换选择，abort 也先切非终止再切回。
    fireEvent.change(screen.getByLabelText("对账结论"),{target:{value:verdict==="abort_run" ? "applied_success":"abort_run"}});
    fireEvent.change(screen.getByLabelText("对账结论"),{target:{value:verdict}});
    expect(bridge.resolveReconcile).not.toHaveBeenCalled();
    const oldClaim=screen.queryByText(/亦不会自动继续执行/);
    if(oldClaim) console.info("old misleading statement",oldClaim.textContent);
    const before=submitDescription(button);
    // 先真实点击原按钮并核实际替身请求，避免只判断静态文本。
    fireEvent.click(button);
    await waitFor(()=>expect(bridge.resolveReconcile).toHaveBeenCalledTimes(1));
    expect(bridge.resolveReconcile).toHaveBeenCalledWith({
      workspace,run_id:run,operation_id:operation,verdict,note:reason,evidence,
    });
    expect(oldClaim).toBeNull();
    expect(before.text).toBe(submitDescription(button).text);
    assertImpact(button,verdict,false);
  });
  it.each(verdicts)("工作流 %s：原请求一次，提交前有匹配结论的影响说明",async(verdict)=>{
    const onControl=vi.fn(async (_request: WorkflowControlRequest)=>{});
    render(<WorkflowInstanceControls workspace={workspace} instance={workflow} onControl={onControl}/>);
    const button=screen.getByRole("button",{name:"提交对账"});
    expect(button).toBeDisabled();
    fireEvent.change(screen.getByLabelText("操作原因"),{target:{value:reason}});
    fireEvent.change(screen.getByLabelText("对账证据"),{target:{value:evidence}});
    fireEvent.change(screen.getByLabelText("对账结论"),{target:{value:verdict==="abort_run" ? "applied_success":"abort_run"}});
    fireEvent.change(screen.getByLabelText("对账结论"),{target:{value:verdict}});
    expect(onControl).not.toHaveBeenCalled();
    const before=submitDescription(button);
    fireEvent.click(button);
    await waitFor(()=>expect(onControl).toHaveBeenCalledTimes(1));
    expect(onControl).toHaveBeenCalledWith({
      workspace,workflow_id:workflow.workflow_id,sequence:12,action:"reconcile",
      step_id:"program",run_id:run,operation_id:operation,verdict,reason,evidence,
    });
    expect(bridge.resolveReconcile).not.toHaveBeenCalled();
    expect(before.text).toBe(submitDescription(button).text);
    assertImpact(button,verdict,true);
  });
});
