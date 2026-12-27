import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";

const mock = vi.hoisted(() => ({
  health: vi.fn(async () => ({ok:true})),
  listRecentProjects: vi.fn(),
  rememberProject: vi.fn(),
  observeWorkspace: vi.fn(),
  listRuns: vi.fn(),
  inspectRun: vi.fn(),
  pickDirectory: vi.fn(),
  startRun: vi.fn(),
  resumeRun: vi.fn(),
  resolveReconcile: vi.fn(),
  abortRun: vi.fn(),
  cancelRun: vi.fn(),
  submitQueue: vi.fn(),
  listQueue: vi.fn(),
  confirmQueue: vi.fn(),
  cancelQueue: vi.fn(),
  submitSteering: vi.fn(),
  renameSession: vi.fn(async () => ({ ok: true })),
  setSessionFlags: vi.fn(async (_sessionId: string, _pinned: boolean, _archived: boolean) => ({ ok: true })),
  listChanges: vi.fn(),
  diffFile: vi.fn(),
  evidence: vi.fn(),
  saveReviewNote: vi.fn(),
  listReviewNotes: vi.fn(async () => []),
  listProviderPresets: vi.fn(),
  nativeAssistantProbeAvailable: vi.fn(),
  previewAssistantProbeNative: vi.fn(),
  confirmAssistantProbeNative: vi.fn(),
  readAssistantProbeStatusNative: vi.fn(),
  nativeAssistantAdmissionAvailable: vi.fn(),
  previewAssistantAdmissionNative: vi.fn(),
  confirmAssistantAdmissionNative: vi.fn(),
  readAssistantAdmissionStatusNative: vi.fn(),
  nativePersonalRecordsAvailable:vi.fn(),
  nativePublicSourceAvailable: vi.fn(),
  nativeSignalMandateAvailable: vi.fn(),
  nativeSignalMandateControlAvailable: vi.fn(),
  nativePersonalChatAvailable:vi.fn(), previewPersonalChatNative:vi.fn(), confirmPersonalChatNative:vi.fn(), readPersonalChatStatusNative:vi.fn(), requestPersonalChatStopNative:vi.fn(),
  nativePersonalChatContinuationAvailable:vi.fn(), readPersonalChatConversationNative:vi.fn(), previewPersonalChatContinuationNative:vi.fn(), confirmPersonalChatContinuationNative:vi.fn(), readPersonalChatTurnStatusNative:vi.fn(), requestPersonalChatTurnStopNative:vi.fn(),
  nativeSignalWatchAvailable: vi.fn(),
  previewSignalWatchNative: vi.fn(),
  startSignalWatchNative: vi.fn(),
  requestSignalWatchStopNative: vi.fn(),
  readSignalWatchStatusNative: vi.fn(),
  tickSignalMandateNative: vi.fn(),
  controlSignalMandateNative: vi.fn(),
  previewPublicSourceNative: vi.fn(),
  confirmPublicSourceNative: vi.fn(),
  previewSignalMandateNative: vi.fn(),
  confirmSignalMandateNative: vi.fn(),
  readSignalMandateStatusNative: vi.fn(),
  readAttention:vi.fn(),
  readPersonalMemoryListNative:vi.fn(),
  readPersonalMemoryDetailNative:vi.fn(),
  previewPersonalMemoryChangeNative:vi.fn(),
  confirmPersonalMemoryChangeNative:vi.fn(),
  listWorkflows: vi.fn(),
  listWorkflowInstances: vi.fn(),
  controlWorkflow: vi.fn(),
  onStream: vi.fn((_handler?: (event: unknown) => void) => () => {}),
}));
vi.mock("../desktop/client", () => ({ desktop: mock }));
import App from "../App";

import type { DomainEvent, RunDetail, WorkflowInstanceView } from "../desktop/types";
const workspace = "/tmp/yifold-reconcile-identity";
const hash = "sha256:" + "a".repeat(64);
const ts = "2026-12-27T00:00:00Z";
const runA = "run-history-A";
const runB = "run-current-B";
const opA = "op-history-A";
const opB = "op-current-B";
const titleA = "历史原运行 A";
const titleB = "当前原运行 B";

function row(run_id: string, title: string) {
  return {
    run_id, session_id: run_id, task: title, title,
    state: "running", phase: "waiting_reconcile", updated_at: ts, created_at: ts,
    waiting_approval: false, waiting_reconcile: true, operation_liveness: "owner_lost",
    pinned: false, archived: false,
  };
}
function detailOf(run_id: string, op: string): RunDetail {
  const events: DomainEvent[] = [
    { schema_version: 1, event_id: run_id + "-1", run_id, workspace_hash: hash, seq: 1,
      occurred_at: ts, type: "run_created", payload: { task: "隔离合成原运行", workspace },
      prev_hash: "genesis", event_hash: run_id + "-hash-1" },
    { schema_version: 1, event_id: run_id + "-2", run_id, workspace_hash: hash, seq: 2,
      occurred_at: ts, type: "run_started", payload: {}, prev_hash: run_id + "-hash-1", event_hash: run_id + "-hash-2" },
    { schema_version: 1, event_id: run_id + "-3", run_id, workspace_hash: hash, seq: 3, turn_id: "turn-1",
      occurred_at: ts, type: "turn_opened", payload: { turn: 1 }, prev_hash: run_id + "-hash-2", event_hash: run_id + "-hash-3" },
    { schema_version: 1, event_id: run_id + "-4", run_id, workspace_hash: hash, seq: 4, turn_id: "turn-1", operation_id: op,
      occurred_at: ts, type: "verification_command_proposed", payload: { verification_id: "verify-one", command_index: 0, arguments: { argv: ["true"] } },
      prev_hash: run_id + "-hash-3", event_hash: run_id + "-hash-4" },
    { schema_version: 1, event_id: run_id + "-5", run_id, workspace_hash: hash, seq: 5, turn_id: "turn-1", operation_id: op,
      occurred_at: ts, type: "operation_started", payload: { tool_name: "exec_command", side_effect_class: "process" },
      prev_hash: run_id + "-hash-4", event_hash: run_id + "-hash-5" },
  ];
  return {run_id, state: "running", phase: "waiting_reconcile", events, summary: {
    state: "running", phase: "waiting_reconcile", workspace_hash: hash, pending_operation: true, operation_liveness: "owner_lost",
  }};
}
function instance(op = opB): WorkflowInstanceView {
  return {
    workflow_id: "wf-review-original", workspace_hash: hash, definition_name: "隔离双轮验证历史",
    definition: {id: "definition-A", revision: 1}, created_at: ts, finished: false, sequence: 19,
    phase: "waiting_reconcile", resume_index: 0, operation_liveness: "owner_lost",
    pending_reconcile: {run_id: runB, operation_id: op, tool_name: "exec_command", side_effect_class: "process"},
    steps: [{id: "program", kind: "verify", state: "uncertain", run_id: runB, run_phase: "waiting_reconcile",
      attempts: [{number:1, started_seq:3, state:"failed", run_id:runA}, {number:2, started_seq:10, state:"uncertain", run_id:runB}]}],
  };
}
function setup() {
  mock.listRecentProjects.mockResolvedValue([{path:workspace, name:"isolated", pinned:true, archived:false, last_used:""}]);
  mock.rememberProject.mockResolvedValue({ok:true});
  mock.observeWorkspace.mockResolvedValue({path:workspace, exists:true, has_config:true, config_loaded:true, dirty:false});
  mock.listRuns.mockResolvedValue([row(runA,titleA),row(runB,titleB)]);
  mock.inspectRun.mockImplementation(async ({run_id}: {run_id: string}) => detailOf(run_id,run_id === runA ? opA : opB));
  mock.listChanges.mockResolvedValue({root:workspace,entries:[],added:0,deleted:0,modified:0,untracked:0});
  mock.evidence.mockResolvedValue({state:"completed",trusted:false});
  mock.listProviderPresets.mockResolvedValue([]);
  mock.nativeAssistantProbeAvailable.mockReturnValue(false);
  mock.nativeAssistantAdmissionAvailable.mockReturnValue(false);
  mock.nativePersonalRecordsAvailable.mockReturnValue(false);
  mock.nativePublicSourceAvailable.mockReturnValue(false);
  mock.nativeSignalMandateAvailable.mockReturnValue(false);
  mock.nativeSignalMandateControlAvailable.mockReturnValue(false);
  mock.nativePersonalChatAvailable.mockReturnValue(false);
  mock.nativePersonalChatContinuationAvailable.mockReturnValue(false);
  mock.nativeSignalWatchAvailable.mockReturnValue(false);
  mock.readAttention.mockResolvedValue({at:ts,issues:[],agenda:[],mandates:[],opportunities:[],gaps:[]});
  mock.listWorkflows.mockResolvedValue([]);
  mock.listQueue.mockResolvedValue([]);
  mock.listWorkflowInstances.mockResolvedValue([instance()]);
  mock.controlWorkflow.mockResolvedValue({error:{message:"fixture refuses all side effects"}});
  mock.onStream.mockReturnValue(() => {});
}
async function select(title: string, run_id: string) {
  await screen.findByRole("button",{name:new RegExp(title)});
  await waitFor(() => expect(mock.listWorkflowInstances).toHaveBeenCalledWith({workspace}));
  fireEvent.click(screen.getByRole("button",{name:new RegExp(title)}));
  await waitFor(() => expect(mock.inspectRun).toHaveBeenCalledWith({workspace,run_id,include_events:true}));
  await waitFor(() => expect(screen.getAllByText("隔离双轮验证历史").length).toBeGreaterThan(0));
}
function fillAndSubmitIfPresent() {
  const button=screen.queryByRole("button",{name:"提交对账"});
  if (!button) return;
  fireEvent.change(screen.getByLabelText("操作原因"),{target:{value:"仅原选中运行的核对"}});
  fireEvent.change(screen.getByLabelText("对账结论"),{target:{value:"applied_success"}});
  fireEvent.change(screen.getByLabelText("对账证据"),{target:{value:"fixture-original-only"}});
  fireEvent.click(button);
}
async function refreshWorkflow() {
  const handler=mock.onStream.mock.calls[mock.onStream.mock.calls.length-1]?.[0];
  expect(handler).toBeTypeOf("function");
  await act(async()=>{handler?.({kind:"workflow.status",workspace});});
}

// 实体 App 组件与真实表单渲染/点击；桌面桥全部替身，拒绝所有实际副作用。
describe("工作流会话对账身份",()=>{
  beforeEach(()=>{vi.clearAllMocks(); setup();});
  it("历史尝试 A 不能操控当前尝试 B",async()=>{
    render(<App/>);
    await select(titleA,runA);
    fillAndSubmitIfPresent();
    // 旧源会把正查看 A 的证据实际交给 B；新源没有任何这类请求。
    if(mock.controlWorkflow.mock.calls.length) console.info("old wrong workflow action", JSON.stringify(mock.controlWorkflow.mock.calls[0][0]));
    expect(mock.controlWorkflow).not.toHaveBeenCalled();
    expect(screen.queryByRole("button",{name:"提交对账"})).toBeNull();
    expect(screen.queryByTestId("reconcile-panel")).toBeNull();
    expect(mock.resolveReconcile).not.toHaveBeenCalled();
    expect(screen.getAllByText("隔离双轮验证历史").length).toBeGreaterThan(0);
  });
  it("本次精确原运行、步骤及操作可正常提交已明确输入",async()=>{
    render(<App/>);
    await select(titleB,runB);
    await screen.findByRole("button",{name:"提交对账"});
    fillAndSubmitIfPresent();
    await waitFor(()=>expect(mock.controlWorkflow).toHaveBeenCalledWith({
      workspace, workflow_id:"wf-review-original",sequence:19,action:"reconcile",
      step_id:"program",run_id:runB,operation_id:opB,verdict:"applied_success",
      reason:"仅原选中运行的核对",evidence:"fixture-original-only",
    }));
    expect(mock.resolveReconcile).not.toHaveBeenCalled();
  });
  it("当前实例缺原pending时只显示历史，不能转通用对账",async()=>{
    const item=instance();
    delete item.pending_reconcile;
    mock.listWorkflowInstances.mockResolvedValue([item]);
    render(<App/>);
    await select(titleB,runB);
    expect(screen.queryByRole("group",{name:"实例操作"})).toBeNull();
    expect(screen.queryByTestId("reconcile-panel")).toBeNull();
    expect(mock.controlWorkflow).not.toHaveBeenCalled();
  });
  it("同一run的新操作与已读原Journal不一致时不可提交",async()=>{
    mock.listWorkflowInstances.mockResolvedValue([instance("op-new-B")]);
    render(<App/>);
    await select(titleB,runB);
    fillAndSubmitIfPresent();
    expect(mock.controlWorkflow).not.toHaveBeenCalled();
    expect(screen.queryByRole("button",{name:"提交对账"})).toBeNull();
    expect(screen.queryByTestId("reconcile-panel")).toBeNull();
  });
  it("已读原工作区摘要不一致时仅查看原历史",async()=>{
    mock.listWorkflowInstances.mockResolvedValue([{...instance(),workspace_hash:"sha256:"+"b".repeat(64)}]);
    render(<App/>);
    await select(titleB,runB);
    fillAndSubmitIfPresent();
    expect(mock.controlWorkflow).not.toHaveBeenCalled();
    expect(screen.queryByRole("button",{name:"提交对账"})).toBeNull();
    expect(screen.queryByTestId("reconcile-panel")).toBeNull();
  });
  it.each(["omitted","empty"])("已读明确无待决操作时旧空事件形态 %s 不授权",async(shape)=>{
    mock.inspectRun.mockImplementation(async ({run_id}: {run_id: string}) => {
      const original=detailOf(run_id,opB);
      original.summary.pending_operation=false;
      if(shape==="omitted") delete original.events;
      else original.events=[];
      return original;
    });
    render(<App/>);
    await select(titleB,runB);
    await act(async()=>{});
    fillAndSubmitIfPresent();
    if(mock.controlWorkflow.mock.calls.length) console.info("explicit no pending wrong action",JSON.stringify(mock.controlWorkflow.mock.calls[0][0]));
    expect(mock.controlWorkflow).not.toHaveBeenCalled();
    expect(screen.queryByRole("button",{name:"提交对账"})).toBeNull();
    expect(screen.queryByTestId("reconcile-panel")).toBeNull();
  });
  it("旧桥省略pending_operation与events时精确当前原号仍可核对",async()=>{
    mock.inspectRun.mockImplementation(async ({run_id}: {run_id: string}) => {
      const original=detailOf(run_id,opB);
      delete original.summary.pending_operation;
      delete original.events;
      return original;
    });
    render(<App/>);
    await select(titleB,runB);
    await screen.findByRole("button",{name:"提交对账"});
    fillAndSubmitIfPresent();
    await waitFor(()=>expect(mock.controlWorkflow).toHaveBeenCalledWith(expect.objectContaining({
      workspace, workflow_id:"wf-review-original",sequence:19,action:"reconcile",
      step_id:"program",run_id:runB,operation_id:opB,
    })));
  });
  it("轮询读失败时不沿用旧控制，重新核对当前原运行后恢复",async()=>{
    render(<App/>);
    await select(titleB,runB);
    await screen.findByRole("button",{name:"提交对账"});
    mock.listWorkflowInstances.mockRejectedValue(new Error("fixture history unavailable"));
    await refreshWorkflow();
    // 控件必须消失或不可用，不得继续把旧表单交给桌面。
    fillAndSubmitIfPresent();
    expect(mock.controlWorkflow).not.toHaveBeenCalled();
    expect(screen.queryByRole("button",{name:"提交对账"})).toBeNull();
    expect(screen.queryByTestId("reconcile-panel")).toBeNull();
    mock.listWorkflowInstances.mockResolvedValue([instance()]);
    await refreshWorkflow();
    await screen.findByRole("button",{name:"提交对账"});
  });
});
