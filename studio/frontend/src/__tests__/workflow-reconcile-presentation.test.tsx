/** 真App工具卡与召回路标对账呈现验收；仅合成Journal和本地桥替身。 */
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";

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


import type { DomainEvent, RunDetail } from "../desktop/types";
import { buildChatBlocks } from "../desktop/chatBlocks";
import { buildSessionRecallStops } from "../workbench/SessionRecallRail";

const workspace = "/synthetic/reconcile-presentation";
const runID = "run_reconciled_fixture";
const opID = "op_reconciled_fixture";
const runTitle = "原隔离运行";
const stamp = "2026-12-27T00:00:00Z";
const hash = "sha256:" + "a".repeat(64);
const privateEvidence = "/synthetic/private-receipt.json#original";
type Verdict = "applied_success" | "applied_failure" | "not_applied" | "abort_run";

function history(tool: "exec_command" | "apply_patch", verdict?: Verdict, actor = "human"): DomainEvent[] {
  const result: DomainEvent[] = [];
  const append = (type: string, payload: Record<string, unknown>, operation_id?: string) => {
    const seq = result.length + 1;
    result.push({
      schema_version: 1, event_id: runID + ":" + seq, run_id: runID, workspace_hash: hash, seq,
      occurred_at: stamp, type, payload, operation_id,
      prev_hash: seq > 1 ? runID + ":hash-" + (seq - 1) : "", event_hash: runID + ":hash-" + seq,
    });
  };
  append("run_created", { task: "核对隔离源文件与程序验证" });
  append("run_started", {});
  append("turn_opened", { turn_index: 1 });
  append(tool === "exec_command" ? "verification_command_proposed" : "tool_call_proposed", {
    tool_name: tool,
    arguments: tool === "exec_command" ? { argv: ["go", "test", "./..."] } : { path: "double.go", mode: "update" },
  }, opID);
  append("operation_started", { tool_name: tool, side_effect_class: tool === "exec_command" ? "process" : "workspace" }, opID);
  if (verdict) {
    append("operation_reconciled", { actor, verdict, note: "原操作独立核查", evidence: privateEvidence, workspace_observation: hash }, opID);
  } else {
    append("operation_succeeded", { tool_name: tool, result: { ok: true, code: "ok" } }, opID);
  }
  append(verdict === "abort_run" ? "run_failed" : "run_completed", {});
  return result;
}

function setup(events: DomainEvent[], state = "completed") {
  mock.listRecentProjects.mockResolvedValue([{path:workspace, name:"isolated", pinned:true, archived:false, last_used:""}]);
  mock.rememberProject.mockResolvedValue({ok:true});
  mock.observeWorkspace.mockResolvedValue({path:workspace, exists:true, has_config:true, config_loaded:true, dirty:false});
  mock.listRuns.mockResolvedValue([{
    run_id: runID, session_id: runID, task: runTitle, title: runTitle, state, phase: state,
    updated_at: stamp, created_at: stamp, waiting_approval:false, waiting_reconcile:false, pinned:false, archived:false,
  }]);
  const detail: RunDetail = {run_id:runID, state, phase:state, events, summary:{}};
  mock.inspectRun.mockResolvedValue(detail);
  mock.listChanges.mockResolvedValue({root:workspace,entries:[],added:0,deleted:0,modified:0,untracked:0});
  mock.evidence.mockResolvedValue({state,trusted:false,verification:{verification_ok:false}});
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
  mock.readAttention.mockResolvedValue({at:stamp,issues:[],agenda:[],mandates:[],opportunities:[],gaps:[]});
  mock.listWorkflows.mockResolvedValue([]);
  mock.listQueue.mockResolvedValue([]);
  mock.listWorkflowInstances.mockResolvedValue([]);
}
async function openRun(tool: "exec_command" | "apply_patch", events: DomainEvent[], state = "completed") {
  setup(events, state);
  const app = render(<App />);
  fireEvent.click(await screen.findByRole("button",{name:/打开会话 原隔离运行/}));
  const name = await screen.findByText(tool,{selector:"strong",exact:true});
  const card = name.closest(tool === "exec_command" ? ".wb-tool" : ".wb-patch-card");
  expect(card).not.toBeNull();
  return { ...app, card: card as HTMLElement };
}

describe("真实App对账呈现：人工判定不是机器完成", () => {
  beforeEach(() => vi.clearAllMocks());
  it.each([
    ["exec_command", "applied_success", "已生效并成功"],
    ["apply_patch", "applied_failure", "已生效但失败"],
    ["exec_command", "not_applied", "未生效"],
    ["apply_patch", "abort_run", "终止运行"],
  ] as const)("%s %s 显示实际人证而不保留运行中或机器成功", async (tool, verdict, conclusion) => {
    const events = history(tool, verdict);
    const { card } = await openRun(tool, events, verdict === "abort_run" ? "failed" : "completed");
    expect.soft(card).not.toHaveTextContent("执行中");
    expect.soft(within(card).queryByText("完成",{exact:true})).not.toBeInTheDocument();
    expect.soft(within(card).queryByText("失败",{exact:true})).not.toBeInTheDocument();
    expect.soft(card).toHaveTextContent("人工对账");
    expect.soft(card).toHaveTextContent(conclusion);
    expect.soft(card).toHaveTextContent("证据引用已记录");
    expect.soft(card).toHaveTextContent("非机器执行结果或任务验收");
    expect.soft(card).not.toHaveTextContent(privateEvidence);
    expect(mock.resumeRun).not.toHaveBeenCalled();
    expect(mock.resolveReconcile).not.toHaveBeenCalled();
    expect(mock.controlWorkflow).not.toHaveBeenCalled();
  });

  it.each(["exec_command","apply_patch"] as const)("%s 机器实际成功仍是完成，非对账", async (tool) => {
    const { card } = await openRun(tool, history(tool));
    expect(within(card).getByText("完成",{exact:true})).toBeInTheDocument();
    expect(card).not.toHaveTextContent("人工对账");
    expect(card).not.toHaveTextContent("执行中");
  });

  it("写入召回路标展示人工判定，而不是正在执行或机器已完成", () => {
    const stops = buildSessionRecallStops(buildChatBlocks(history("apply_patch","applied_success")));
    const patch = stops.find(stop => stop.kind === "patch");
    expect(patch).toBeDefined();
    expect.soft(patch?.excerpt).not.toContain("正在执行");
    expect.soft(patch?.excerpt).not.toContain("已完成写入");
    expect.soft(patch?.excerpt).toContain("人工对账");
    expect.soft(patch?.excerpt).toContain("已生效并成功");
    expect(patch?.excerpt).not.toContain(privateEvidence);
  });
});
