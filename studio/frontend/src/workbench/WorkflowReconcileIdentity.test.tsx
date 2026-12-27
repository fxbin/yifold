/**
 * [INPUT]: 真实 WorkflowInstanceControls，各次完全合成的待对账投影。
 * [OUTPUT]: 人工三字段只属于明确核对的同一待决身份，不可随新投影迁移。
 * [POS]: 只替换 onControl 回调记录实际请求，不访问真实后端、模型或资料。
 */
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import type { WorkflowControlRequest, WorkflowInstanceView } from "../desktop/types";
import { WorkflowInstanceControls } from "./WorkflowInstanceControls";

const workspaceA = "/synthetic/workspace-a";
const workspaceB = "/synthetic/workspace-b";
const workflowA = "wf_reconcile_fixture_a";
const runA = "run_reconcile_fixture_a";
const runB = "run_reconcile_fixture_b";
const opA = "op_reconcile_fixture_a";
const opB = "op_reconcile_fixture_b";
const oldReason = "仅核实 A 的实际程序退出";
const oldEvidence = "sha256:" + "a".repeat(64);
const newReason = "重新核实 B 的实际程序退出";
const newEvidence = "sha256:" + "b".repeat(64);

type Identity = {
  workflow?: string;
  sequence?: number;
  step?: string;
  run?: string;
  operation?: string;
  nodeRun?: string;
};

function view({
  workflow = workflowA, sequence = 7, step = "verify-a", run = runA,
  operation = opA, nodeRun = run,
}: Identity = {}): WorkflowInstanceView {
  return {
    workflow_id: workflow,
    sequence,
    created_at: "2026-01-01T00:00:00Z",
    finished: false,
    resume_index: 0,
    phase: "waiting_reconcile",
    operation_liveness: "owner_lost",
    pending_reconcile: { run_id: run, operation_id: operation, tool_name: "exec_command", side_effect_class: "process" },
    steps: [{
      id: step, kind: "verify", state: "uncertain", run_id: nodeRun, run_phase: "waiting_reconcile",
      attempts: [{ number: 1, started_seq: 4, run_id: nodeRun, state: "uncertain" }],
    }],
  };
}

function controls(workspace: string, instance: WorkflowInstanceView, onControl: (request: WorkflowControlRequest) => Promise<void>) {
  return <WorkflowInstanceControls workspace={workspace} instance={instance} onControl={onControl} />;
}

function form() {
  return {
    reason: screen.queryByLabelText("操作原因") as HTMLInputElement | null,
    verdict: screen.queryByLabelText("对账结论") as HTMLSelectElement | null,
    evidence: screen.queryByLabelText("对账证据") as HTMLInputElement | null,
    submit: screen.queryByRole("button", { name: "提交对账" }) as HTMLButtonElement | null,
  };
}

function fill(reason: string, evidence: string) {
  const fields = form();
  expect(fields.reason).not.toBeNull();
  expect(fields.verdict).not.toBeNull();
  expect(fields.evidence).not.toBeNull();
  fireEvent.change(fields.reason!, { target: { value: reason } });
  fireEvent.change(fields.verdict!, { target: { value: "applied_success" } });
  fireEvent.change(fields.evidence!, { target: { value: evidence } });
}

function permitted(button: HTMLButtonElement | null): boolean {
  return Boolean(button && !button.disabled && !button.closest("fieldset[disabled]"));
}

async function submitIfPermitted() {
  const submit = form().submit;
  if (submit && permitted(submit)) {
    await act(async () => { fireEvent.click(submit); });
  }
}

function request(workspace: string, instance: WorkflowInstanceView, reason: string, evidence: string): WorkflowControlRequest {
  return {
    workspace, workflow_id: instance.workflow_id, sequence: instance.sequence!,
    action: "reconcile", step_id: instance.steps[instance.resume_index].id,
    run_id: instance.pending_reconcile!.run_id, operation_id: instance.pending_reconcile!.operation_id,
    reason, verdict: "applied_success", evidence,
  };
}

// 后端替身永远不执行。若旧版错误发出请求，只记录它并模拟没有实质动作的返回。
const recordOnly = () => vi.fn(async (_request: WorkflowControlRequest) => {});

function assertEmptyOrUnavailable() {
  const fields = form();
  for (const input of [fields.reason, fields.verdict, fields.evidence]) {
    if (input) expect.soft(input).toHaveValue("");
  }
  expect.soft(permitted(fields.submit)).toBe(false);
}

afterEach(cleanup);

describe("同一人工对账三字段必须绑定原待决身份", () => {
  it("完全相同坐标的独立对象刷新保留原核查，用户显式提交仍绑定原操作", async () => {
    const onControl = recordOnly();
    const { rerender } = render(controls(workspaceA, view(), onControl));
    fill(oldReason, oldEvidence);
    rerender(controls(workspaceA, view(), onControl));
    expect(form().reason).toHaveValue(oldReason);
    expect(form().verdict).toHaveValue("applied_success");
    expect(form().evidence).toHaveValue(oldEvidence);
    expect(permitted(form().submit)).toBe(true);
    await submitIfPermitted();
    expect(onControl.mock.calls).toEqual([[request(workspaceA, view(), oldReason, oldEvidence)]]);
  });

  const changes: Array<{ name: string; workspace: string; next: Identity }> = [
    { name: "同工作流同序号换操作", workspace: workspaceA, next: { operation: opB } },
    { name: "同工作流同序号换运行", workspace: workspaceA, next: { run: runB } },
    { name: "同工作流同序号换当前步骤", workspace: workspaceA, next: { step: "verify-b" } },
    { name: "同工作流同身份字符串换工作区", workspace: workspaceB, next: {} },
    { name: "同原操作但工作流序号更新", workspace: workspaceA, next: { sequence: 8 } },
    { name: "同序号但换工作流", workspace: workspaceA, next: { workflow: "wf_reconcile_fixture_b" } },
  ];
  it.each(changes)("$name 不允许把旧人工输入提交新目标", async ({ workspace, next }) => {
    const onControl = recordOnly();
    const { rerender } = render(controls(workspaceA, view(), onControl));
    fill(oldReason, oldEvidence);
    expect(permitted(form().submit)).toBe(true);
    rerender(controls(workspace, view(next), onControl));

    // 不以控件外观替代真正的行为证据：旧版若仍能点，就实际触发回调。
    assertEmptyOrUnavailable();
    await submitIfPermitted();
    expect(onControl).not.toHaveBeenCalled();
  });

  it("A→B→A 不复活旧输入；新明确输入仅提交当前身份", async () => {
    const onControl = recordOnly();
    const { rerender } = render(controls(workspaceA, view(), onControl));
    fill(oldReason, oldEvidence);
    rerender(controls(workspaceA, view({ operation: opB }), onControl));
    assertEmptyOrUnavailable();
    rerender(controls(workspaceA, view(), onControl));
    assertEmptyOrUnavailable();
    await submitIfPermitted();
    expect.soft(onControl).not.toHaveBeenCalled();

    const current = view({ run: runB, operation: opB });
    rerender(controls(workspaceA, current, onControl));
    fill(newReason, newEvidence);
    expect(permitted(form().submit)).toBe(true);
    await submitIfPermitted();
    expect(onControl.mock.calls).toEqual([[request(workspaceA, current, newReason, newEvidence)]]);
  });

  it("待对账运行与当前步骤的原运行不一致，不允许产生对账请求", async () => {
    const onControl = recordOnly();
    const { rerender } = render(controls(workspaceA, view(), onControl));
    fill(oldReason, oldEvidence);
    rerender(controls(workspaceA, view({ run: runB, operation: opB, nodeRun: runA }), onControl));
    expect.soft(permitted(form().submit)).toBe(false);
    await submitIfPermitted();
    expect(onControl).not.toHaveBeenCalled();
  });

  it("A 提交在途时换到 B，原回执不恢复旧证明，也不替 B 提交", async () => {
    let release!: () => void;
    const pending = new Promise<void>((resolve) => { release = resolve; });
    const onControl = vi.fn(async (_request: WorkflowControlRequest) => {});
    onControl.mockImplementationOnce(() => pending);
    const { rerender } = render(controls(workspaceA, view(), onControl));
    fill(oldReason, oldEvidence);
    fireEvent.click(form().submit!);
    expect(onControl.mock.calls).toEqual([[request(workspaceA, view(), oldReason, oldEvidence)]]);

    const current = view({ operation: opB });
    rerender(controls(workspaceA, current, onControl));
    expect(permitted(form().submit)).toBe(false);
    await submitIfPermitted();
    expect(onControl).toHaveBeenCalledTimes(1);

    await act(async () => { release(); await pending; });
    assertEmptyOrUnavailable();
    await submitIfPermitted();
    expect.soft(onControl).toHaveBeenCalledTimes(1);

    fill(newReason, newEvidence);
    await submitIfPermitted();
    expect(onControl.mock.calls).toEqual([
      [request(workspaceA, view(), oldReason, oldEvidence)],
      [request(workspaceA, current, newReason, newEvidence)],
    ]);
  });
});
