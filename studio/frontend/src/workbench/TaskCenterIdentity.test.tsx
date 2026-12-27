/**
 * [INPUT]: 完全合成的当前目录与独立详情回执，真实 TaskCenter 和子控件。
 * [OUTPUT]: 错任务、错普通绑定及迟到回执不得接管当前详情；合法更新待同修订目录。
 * [POS]: Mock 桥，仅验证组件动作参数，不访问真实任务、模型或外部服务。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { TaskDetail, TaskListItem, WorkflowInstanceView } from "../desktop/types";

const bridge = vi.hoisted(() => ({
  listTasks: vi.fn(), getTask: vi.fn(), controlTask: vi.fn(), startPreparedTask: vi.fn(),
  previewTaskPlan: vi.fn(), taskTimeline: vi.fn(), taskContext: vi.fn(), readPreparedTaskBinding: vi.fn(),
  nativeGoalDraftAvailable: vi.fn(() => false),
  taskCreationAvailable: vi.fn(() => false),
}));
vi.mock("../desktop/client", () => ({ desktop: bridge }));
import TaskCenter from "./TaskCenter";

const workspace = "/synthetic/workspace";
const hash = "sha256:" + "a".repeat(64);
const A = "task_1_" + "a".repeat(22), B = "task_2_" + "b".repeat(22);
const wfA = "wf_reviewed_" + "a".repeat(64), wfB = "wf_reviewed_" + "b".repeat(64);
const titleA = "独立合成任务 A", titleB = "独立合成任务 B";
const wrongText = "不应显示的错误验收正文";
const sameText = "原任务冻结验收正文";
const due = "2026-01-01T00:00:00Z";

const row = (id: string, goal: string, revision = 1, workflow_id?: string): TaskListItem =>
  ({ id, goal, revision, source_state: "known", state: "active", ...(workflow_id ? { workflow_id } : {}) });
const detail = (id: string, goal: string, revision = 1, acceptance = sameText): TaskDetail => ({
  id, workspace_hash: hash, schema_version: 1, revision, state: "active",
  definition: { goal, acceptance: [acceptance] },
  created_at: due, updated_at: due, progress: { remaining: [acceptance] }, assignments: [],
});
const props = () => ({
  workspace, runs: [], instances: [], historyError: "", approvalsInFlight: [],
  onControlWorkflow: vi.fn(async () => {}), onOpenRun: vi.fn(), onOpenEvidence: vi.fn(),
});

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((finish) => { resolve = finish; });
  return { promise, resolve };
}
function openIfPresent(label: string) {
  const summary = screen.queryByText(label, { selector: "summary" });
  if (summary) {
    const node = summary.parentElement as HTMLDetailsElement;
    node.open = true;
    fireEvent(node, new Event("toggle"));
  }
}
function clickIfEnabled(label: string) {
  const button = screen.queryByRole("button", { name: label }) as HTMLButtonElement | null;
  if (button && !button.disabled) fireEvent.click(button);
}
async function deliver(response: ReturnType<typeof deferred<TaskDetail>>, value: TaskDetail) {
  await act(async () => { response.resolve(value); await response.promise; });
}

beforeEach(() => {
  vi.clearAllMocks();
  bridge.nativeGoalDraftAvailable.mockReturnValue(false);
  bridge.taskCreationAvailable.mockReturnValue(false);
  bridge.listTasks.mockResolvedValue({ tasks: [row(A, titleA, 3)] });
  // 只允许测试代码明确生成回执；旧版错控件被点击也仅记录 Mock 调用。
  bridge.controlTask.mockImplementation(() => new Promise(() => {}));
  bridge.startPreparedTask.mockImplementation(() => new Promise(() => {}));
  bridge.previewTaskPlan.mockRejectedValue(new Error("合成子读：不返回任何计划"));
  bridge.taskTimeline.mockResolvedValue({ entries: [], gaps: [] });
  bridge.taskContext.mockResolvedValue({ summary: "合成上下文", context: { task_id: B } });
  bridge.readPreparedTaskBinding.mockResolvedValue({ status: "missing" });
});
afterEach(cleanup);

describe("TaskCenter 普通详情必须绑定选中的目录任务", () => {
  it("选 A 收到 B 同修订，不显示 B 正文，不开放子读或普通控制", async () => {
    const response = deferred<TaskDetail>();
    bridge.getTask.mockReturnValue(response.promise);
    render(<TaskCenter {...props()} />);
    await waitFor(() => expect(bridge.getTask).toHaveBeenCalledWith({ workspace, task_id: A }));
    await deliver(response, detail(B, titleB, 3, wrongText));
    expect.soft(screen.queryByRole("heading", { name: titleB })).not.toBeInTheDocument();
    expect.soft(screen.queryByText(wrongText)).not.toBeInTheDocument();
    expect.soft(screen.queryByRole("button", { name: "开始任务" })).not.toBeInTheDocument();
    expect.soft(screen.queryByRole("button", { name: "暂停任务" })).not.toBeInTheDocument();
    expect.soft(screen.queryByText("审阅任务计划预览")).not.toBeInTheDocument();
    expect.soft(screen.queryByText("任务时间线")).not.toBeInTheDocument();
    expect.soft(screen.queryByText("任务上下文")).not.toBeInTheDocument();
    // 若旧版错误暴露这些入口，实际模拟点击，从而检验会不会请求 B。
    await act(async () => {
      openIfPresent("审阅任务计划预览");
      openIfPresent("任务时间线");
      openIfPresent("任务上下文");
    });
    clickIfEnabled("暂停任务");
    expect.soft(bridge.previewTaskPlan).not.toHaveBeenCalled();
    expect.soft(bridge.taskTimeline).not.toHaveBeenCalled();
    expect.soft(bridge.taskContext).not.toHaveBeenCalled();
    expect.soft(bridge.controlTask).not.toHaveBeenCalled();
    expect(bridge.startPreparedTask).not.toHaveBeenCalled();
    expect(screen.queryByRole("alert")).toBeInTheDocument();
  });

  it("A 同修订但错误普通工作流绑定，不展示该绑定正文或首次启动", async () => {
    bridge.listTasks.mockResolvedValue({ tasks: [row(A, titleA, 3, wfA)] });
    const response = deferred<TaskDetail>();
    bridge.getTask.mockReturnValue(response.promise);
    render(<TaskCenter {...props()} />);
    await waitFor(() => expect(bridge.getTask).toHaveBeenCalledWith({ workspace, task_id: A }));
    await deliver(response, {
      ...detail(A, titleA, 3, wrongText),
      workflow_binding: { workflow_id: wfB, attached: false, reviewed_plan_digest: hash, definition_revision: 1 },
    });
    expect.soft(screen.queryByText(wrongText)).not.toBeInTheDocument();
    expect.soft(screen.queryByRole("button", { name: "核对冻结工作流（只读）" })).not.toBeInTheDocument();
    expect.soft(screen.queryByRole("button", { name: "启动已准备计划…" })).not.toBeInTheDocument();
    expect.soft(screen.queryByText("任务时间线")).not.toBeInTheDocument();
    expect.soft(screen.queryByText("任务上下文")).not.toBeInTheDocument();
    clickIfEnabled("核对冻结工作流（只读）");
    clickIfEnabled("启动已准备计划…");
    clickIfEnabled("确认首次启动");
    expect.soft(bridge.readPreparedTaskBinding).not.toHaveBeenCalled();
    expect.soft(bridge.startPreparedTask).not.toHaveBeenCalled();
    expect.soft(bridge.controlTask).not.toHaveBeenCalled();
    expect(bridge.previewTaskPlan).not.toHaveBeenCalled();
    expect(screen.queryByRole("alert")).toBeInTheDocument();
  });

  function attached(embedded: WorkflowInstanceView): TaskDetail {
    return {
      ...detail(A, titleA, 3),
      workflow_binding: { workflow_id: wfA, attached: true, reviewed_plan_digest: hash,
        definition_id: "task-plan-" + A, definition_revision: 1, config_fingerprint: hash,
        authorized_revision: 1, rework_attempts: 0, definition_artifact: { sha256: hash, bytes: 32, media_type: "application/json", truncated_preview: "" } },
      workflow: embedded,
    };
  }
  function activeWorkflow(overrides: Partial<WorkflowInstanceView> = {}): WorkflowInstanceView {
    return {
      workflow_id: wfA, task_id: A, workspace_hash: hash, task_state: "active", sequence: 5,
      phase: "ready", finished: false, resume_index: 0, created_at: due, config_fingerprint: hash,
      definition: { id: "task-plan-" + A, revision: 1, artifact: { sha256: hash, bytes: 32, media_type: "application/json", truncated_preview: "" } },
      steps: [{ id: "worker", kind: "execute", state: "pending" }], ...overrides,
    };
  }

  it.each([
    ["错误 embedded task_id", { task_id: B }],
    ["错误 embedded workspace_hash", { workspace_hash: "sha256:" + "b".repeat(64) }],
  ])("正确普通绑定但%s，不渲染其步骤或内容", async (_, mismatch) => {
    bridge.listTasks.mockResolvedValue({ tasks: [row(A, titleA, 3, wfA)] });
    const response = deferred<TaskDetail>();
    bridge.getTask.mockReturnValue(response.promise);
    const p = props();
    render(<TaskCenter {...p} />);
    await waitFor(() => expect(bridge.getTask).toHaveBeenCalledWith({ workspace, task_id: A }));
    await deliver(response, attached(activeWorkflow({
      ...mismatch, finish_reason: "错误工作流来源正文",
      steps: [{ id: "错误来源的工作流步骤", kind: "execute", state: "pending" }],
    })));
    expect.soft(screen.queryByText("错误工作流来源正文")).not.toBeInTheDocument();
    expect.soft(screen.queryByText("错误来源的工作流步骤")).not.toBeInTheDocument();
    clickIfEnabled("继续推进");
    expect(p.onControlWorkflow).not.toHaveBeenCalled();
    expect(bridge.controlTask).not.toHaveBeenCalled();
    expect(bridge.startPreparedTask).not.toHaveBeenCalled();
  });

  it("合法已附着的工作流在当前详情刷新期间不得发旧 sequence 控制", async () => {
    const live = activeWorkflow();
    bridge.listTasks.mockResolvedValue({ tasks: [row(A, titleA, 3, wfA)] });
    bridge.getTask.mockResolvedValue(attached(live));
    const p = { ...props(), instances: [live] };
    render(<TaskCenter {...p} />);
    await waitFor(() => expect(screen.getByRole("button", { name: "继续推进" })).toBeEnabled());
    const pending = deferred<TaskDetail>();
    bridge.getTask.mockReturnValue(pending.promise);
    const oldReads = bridge.getTask.mock.calls.length;
    fireEvent.click(screen.getByRole("button", { name: "刷新任务" }));
    await waitFor(() => expect(bridge.getTask.mock.calls.length).toBeGreaterThan(oldReads));
    const maybe = screen.queryByRole("button", { name: "继续推进" }) as HTMLButtonElement | null;
    expect.soft(!maybe || maybe.disabled).toBe(true);
    clickIfEnabled("继续推进");
    expect(p.onControlWorkflow).not.toHaveBeenCalled();
    expect(bridge.controlTask).not.toHaveBeenCalled();
    expect(bridge.startPreparedTask).not.toHaveBeenCalled();
  });

  it("同 ID 合法更高修订，目录未同步前不能操作；同步同修订后正常恢复", async () => {
    const response = deferred<TaskDetail>();
    bridge.getTask.mockReturnValue(response.promise);
    render(<TaskCenter {...props()} />);
    await waitFor(() => expect(bridge.getTask).toHaveBeenCalledWith({ workspace, task_id: A }));
    await deliver(response, detail(A, titleA, 4));
    clickIfEnabled("暂停任务");
    clickIfEnabled("开始任务");
    expect(bridge.controlTask).not.toHaveBeenCalled();
    expect(screen.queryByText("审阅任务计划预览")).not.toBeInTheDocument();
    expect(bridge.previewTaskPlan).not.toHaveBeenCalled();
    expect(bridge.startPreparedTask).not.toHaveBeenCalled();
    bridge.listTasks.mockResolvedValue({ tasks: [row(A, titleA, 4)] });
    bridge.getTask.mockResolvedValue(detail(A, titleA, 4));
    fireEvent.click(screen.getByRole("button", { name: "刷新任务" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "暂停任务" })).toBeEnabled());
    expect(screen.getByRole("heading", { name: titleA })).toBeInTheDocument();
    expect(screen.getByText(sameText)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "暂停任务" }));
    expect(bridge.controlTask).toHaveBeenCalledTimes(1);
    expect(bridge.controlTask).toHaveBeenCalledWith({ workspace, task_id: A, revision: 4, action: "pause", run_id: undefined });
  });

  it("切换到 B 后 A 的迟到错误回执不得覆盖当前 B", async () => {
    bridge.listTasks.mockResolvedValue({ tasks: [row(A, titleA, 3), row(B, titleB, 3)] });
    const first = deferred<TaskDetail>();
    bridge.getTask.mockImplementation(({ task_id }) => task_id === A ? first.promise : Promise.resolve(detail(B, titleB, 3)));
    render(<TaskCenter {...props()} />);
    await waitFor(() => expect(bridge.getTask).toHaveBeenCalledWith({ workspace, task_id: A }));
    fireEvent.click(screen.getByRole("button", { name: new RegExp(titleB) }));
    await screen.findByRole("heading", { name: titleB });
    await deliver(first, detail(A, "迟到错误的A正文", 3, wrongText));
    expect(screen.queryByText("迟到错误的A正文")).not.toBeInTheDocument();
    expect(screen.queryByText(wrongText)).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { name: titleB })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "暂停任务" })).toBeEnabled();
    expect(bridge.controlTask).not.toHaveBeenCalled();
  });
});
