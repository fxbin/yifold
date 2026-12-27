import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { TaskDetail, TaskListItem, WorkflowInstanceView } from "../desktop/types";

const bridge = vi.hoisted(() => ({
  listTasks: vi.fn(), getTask: vi.fn(), controlTask: vi.fn(), startPreparedTask: vi.fn(),
  previewTaskPlan: vi.fn(), taskTimeline: vi.fn(), taskContext: vi.fn(), readPreparedTaskBinding: vi.fn(),
  nativeGoalDraftAvailable: vi.fn(() => false), taskCreationAvailable: vi.fn(() => false),
  nativeTaskDeliveryCheckAvailable: vi.fn(() => true), taskDeliveryCheckAvailable: vi.fn(async () => true), checkTaskDeliveryNative: vi.fn(),
}));
vi.mock("../desktop/client", () => ({ desktop: bridge }));
import TaskCenter from "./TaskCenter";

const workspace = "/synthetic/local-delivery";
const digest = (ch: string) => "sha256:" + ch.repeat(64);
const hash = digest("a"), config = digest("b"), definitionHash = digest("c"), observation = digest("d");
const programEvidence = digest("e"), reviewEvidence = digest("f");
const time = "2026-12-27T00:00:00Z";
const id = (prefix: string, num: number, ch: string) => `${prefix}_${num}_${ch.repeat(22)}`;
const head = "1".repeat(40), tree = "2".repeat(40), parent = "3".repeat(40);
function fixture(num: number, reviewed = false) {
  const ch = num === 1 ? "a" : "b";
  const taskId = id("task", num, ch), workflowId = reviewed ? "wf_reviewed_limit_" + ch.repeat(64) : id("wf", num, ch);
  const worker = id("run", num * 10 + 1, ch), program = id("run", num * 10 + 2, ch), review = id("run", num * 10 + 3, ch);
  const definitionId = "task-plan-" + taskId;
  const artifact = { sha256: definitionHash, bytes: 32, media_type: "application/json", truncated_preview: "" };
  const report = {
    worker_run_id: worker, program_run_id: program, review_run_id: review,
    scope: { version: 1, acceptance_digest: digest("4"), digest: digest("5"), objects: [
      { id: "program", version: observation, kind: "program" }, { id: "review", version: observation, kind: "review" },
    ] },
    evaluation: { verdict: "passed", criteria: [{ criterion_id: "criterion", verdict: "passed" }] },
    coverage: { entries: [
      { object_id: "program", status: "completed", subject_version: observation, evidence_ref: { sha256: programEvidence, bytes: 12 } },
      { object_id: "review", status: "completed", subject_version: observation, evidence_ref: { sha256: reviewEvidence, bytes: 14 } },
    ] }, findings: { confirmed: [], inconclusive: [] },
  };
  const instance: WorkflowInstanceView = { workflow_id: workflowId, task_id: taskId, workspace_hash: hash, task_state: "active", sequence: 12, phase: reviewed ? "waiting_human" : "completed", config_fingerprint: config,
    created_at: time, finished: !reviewed, ...(reviewed ? {} : { finish_state: "completed" }), resume_index: reviewed ? 3 : -1,
    definition: { id: definitionId, revision: 1, artifact }, verification: report,
    verification_criteria: [{ id: "criterion", statement: "隔离程序与独审通过" }],
    steps: [ { id: "worker", kind: "execute", state: "succeeded", run_id: worker, attempts: [{ number: 1, started_seq: 1, state: "succeeded", run_id: worker }] }, { id: "program", kind: "verify", state: "succeeded", run_id: program, attempts: [{ number: 1, started_seq: 1, state: "succeeded", run_id: program }] }, { id: "review", kind: "review", state: "succeeded", run_id: review, attempts: [{ number: 1, started_seq: 1, state: "succeeded", run_id: review }] }, ...(reviewed ? [{ id: "accept", kind: "accept", state: "pending", attempts: [] }] : []) ],
  };
  const task: TaskDetail = { id: taskId, workspace_hash: hash, state: "active", revision: 3, definition: { goal: `原任务 ${num}`, acceptance: ["隔离程序与独审通过"] }, assignments: [],
    workflow_binding: { workflow_id: workflowId, attached: true, reviewed_plan_digest: reviewed ? digest("6") : "", definition_revision: 1, definition_id: definitionId, definition_artifact: artifact, config_fingerprint: config, rework_attempts: 0 }, workflow: instance };
  const row: TaskListItem = { id: taskId, goal: task.definition.goal, state: "active", source_state: "known", revision: 3, workflow_id: workflowId };
  const req = { workspace, workspace_hash: hash, task_id: taskId, task_revision: 3, workflow_id: workflowId, sequence: 12, head };
  const result = { task_id: taskId, workspace_hash: hash, task_revision: 3, workflow_id: workflowId, sequence: 12, head, tree, parent, phase: instance.phase, config_fingerprint: config, definition_sha256: definitionHash,
    reviewed_plan_digest: reviewed ? digest("6") : "", worker_run_id: worker, program_run_id: program, review_run_id: review,
    program_evidence_sha256: programEvidence, review_evidence_sha256: reviewEvidence, verification_digest: digest("7"), workspace_observation: observation, files: 2, bytes: 30 };
  return { task,row,instance,req,result };
}
const makeProps = (instances: WorkflowInstanceView[]) => ({ workspace, instances, runs: [], historyError: "", approvalsInFlight: [], onControlWorkflow: vi.fn(async () => {}), onOpenRun: vi.fn(), onOpenEvidence: vi.fn() });
beforeEach(() => {
  vi.clearAllMocks();
  bridge.nativeTaskDeliveryCheckAvailable.mockReturnValue(true);
  bridge.taskDeliveryCheckAvailable.mockResolvedValue(true);
  bridge.taskTimeline.mockResolvedValue({ entries: [], gaps: [] });
  bridge.taskContext.mockResolvedValue({ summary: "合成上下文", context: {} });
  bridge.readPreparedTaskBinding.mockResolvedValue({ status: "missing" });
  bridge.controlTask.mockResolvedValue({});
});
afterEach(cleanup);

describe("任务工作台本地交付候选明确只读核验", () => {
  it.each([false, true])("只允许当前普通已核工作流，手填候选后明确读取（reviewed=%s）", async (reviewed) => {
    const f = fixture(1, reviewed);
    bridge.listTasks.mockResolvedValue({ tasks: [f.row] }); bridge.getTask.mockResolvedValue(f.task);
    bridge.checkTaskDeliveryNative.mockResolvedValue(f.result);
    const props = makeProps([f.instance]);
    render(<TaskCenter {...props} />);
    await screen.findByRole("heading", { name: f.task.definition.goal });
    expect(bridge.checkTaskDeliveryNative).not.toHaveBeenCalled();
    const input = await screen.findByLabelText("候选提交完整 SHA");
    fireEvent.change(input, { target: { value: head } });
    fireEvent.click(screen.getByRole("button", { name: "核对指定本地提交（只读）" }));
    await waitFor(() => expect(bridge.checkTaskDeliveryNative).toHaveBeenCalledWith(f.req));
    expect(bridge.checkTaskDeliveryNative).toHaveBeenCalledTimes(1);
    expect(bridge.controlTask).not.toHaveBeenCalled(); expect(props.onControlWorkflow).not.toHaveBeenCalled();
    expect(await screen.findByRole("region", { name: "本地候选核验结果" })).toHaveTextContent("仍需另行人工验收");
  });
  it("只有嵌入旧记录未获得当前独立工作流时不提供候选核验", async () => {
    const f = fixture(1);
    bridge.listTasks.mockResolvedValue({ tasks: [f.row] }); bridge.getTask.mockResolvedValue(f.task);
    render(<TaskCenter {...makeProps([])} />);
    await screen.findByRole("heading", { name: f.task.definition.goal });
    expect(screen.queryByRole("button", { name: "核对指定本地提交（只读）" })).not.toBeInTheDocument();
    expect(bridge.checkTaskDeliveryNative).not.toHaveBeenCalled();
  });
  it("切换到B不继承A迟到回执，不触发任何控制", async () => {
    const a = fixture(1), b = fixture(2);
    bridge.listTasks.mockResolvedValue({ tasks: [a.row, b.row] }); bridge.getTask.mockImplementation(async (r) => r.task_id === a.task.id ? a.task : b.task);
    let release!: (value: typeof a.result) => void; const pending = new Promise<typeof a.result>((resolve) => { release = resolve; });
    bridge.checkTaskDeliveryNative.mockReturnValue(pending);
    const props = makeProps([a.instance, b.instance]);
    render(<TaskCenter {...props} />);
    const input = await screen.findByLabelText("候选提交完整 SHA");
    fireEvent.change(input, { target: { value: head } }); fireEvent.click(screen.getByRole("button", { name: "核对指定本地提交（只读）" }));
    await waitFor(() => expect(bridge.checkTaskDeliveryNative).toHaveBeenCalledWith(a.req));
    fireEvent.click(screen.getByRole("button", { name: /原任务 2/ }));
    await screen.findByRole("heading", { name: b.task.definition.goal });
    await act(async () => { release(a.result); await pending; });
    expect(screen.queryByText(a.result.head, { exact: true })).not.toBeInTheDocument();
    expect(bridge.checkTaskDeliveryNative).toHaveBeenCalledTimes(1); expect(bridge.controlTask).not.toHaveBeenCalled(); expect(props.onControlWorkflow).not.toHaveBeenCalled();
  });
});
