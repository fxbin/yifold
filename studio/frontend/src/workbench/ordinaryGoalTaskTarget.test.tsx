import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { GoalFacts } from "./GoalHandoffPanel";
import { ordinaryGoalTaskTarget } from "./ordinaryGoalTaskTarget";
import type { GoalHandoffInspection } from "../desktop/types";

const id = (prefix: string, n: number, ch: string) => `${prefix}_${n}_${ch.repeat(22)}`;
const goalTaskId = id("task", 1, "g");
const first = id("task", 2, "a");
const taskId = id("task", 3, "b");
const tail = id("task", 4, "c");
const sequenceDigest = "sha256:" + "a".repeat(64);
const workflowId = "wf_reviewed_limit_" + "e".repeat(64);
const runId = id("run", 5, "d");
const cta = "查看当前子任务详情";
type Kind = "review_required" | "inspect_workflow_acceptance" | "inspect_task_acceptance";
function fixture(kind: Kind) {
  const review = kind === "review_required";
  const status = review ? "review_required" : "blocked";
  const preview = {
    goal_task_id: goalTaskId, goal_revision: 2, sequence_version: 1, sequence_digest: sequenceDigest,
    accepted_prefix: 1, total: 3, task_id: taskId, criterion_id: "criterion-current", review_only: true, status,
  };
  const items: GoalHandoffInspection["progress"]["items"] = [
    { position: 1, task_id: first, criterion_id: "criterion-current", status: "accepted" },
    { position: 2, task_id: taskId, criterion_id: "criterion-current", status,
      ...(!review ? { blocker: { reason: "workflow_requires_follow_up", task_state: "active", workflow_id: workflowId,
        next_review: { kind, step_id: kind === "inspect_task_acceptance" ? "review" : "accept", ...(kind === "inspect_task_acceptance" ? { run_id: runId } : {}) } } } : {}) },
    { position: 3, task_id: tail, criterion_id: "criterion-future", status: "not_evaluated" },
  ];
  const criteria = [
    { criterion_id: "criterion-current", statement: "当前标准", required: true, listed: 2, verified_accepted: 1, pending_in_view: 1,
      review_required: review ? 1 : 0, blocked: review ? 0 : 1, not_evaluated: 0, uncovered: false },
    { criterion_id: "criterion-future", statement: "后续标准", required: true, listed: 1, verified_accepted: 0, pending_in_view: 1,
      review_required: 0, blocked: 0, not_evaluated: 1, uncovered: false },
    { criterion_id: "criterion-gap", statement: "未覆盖标准", required: true, listed: 0, verified_accepted: 0, pending_in_view: 0,
      review_required: 0, blocked: 0, not_evaluated: 0, uncovered: true },
  ];
  return { progress: { preview, items }, coverage: { goal_task_id: goalTaskId, goal_revision: 2, sequence_version: 1,
    sequence_digest: sequenceDigest, review_only: true, uncovered_criteria: 1, uncovered_required_criteria: 1, criteria } };
}
function expected(kind: Kind) {
  return { kind, taskId, goalTaskId, goalRevision: 2, sequenceDigest, sequenceVersion: 1, position: 2, criterionId: "criterion-current",
    ...(kind === "review_required" ? {} : { workflowId, stepId: kind === "inspect_task_acceptance" ? "review" : "accept" }),
    ...(kind === "inspect_task_acceptance" ? { runId } : {}) };
}
afterEach(cleanup);

describe("ordinary goal current child navigation", () => {
  it.each<Kind>(["review_required", "inspect_workflow_acceptance", "inspect_task_acceptance"])("only explicit current row click: %s", (kind) => {
    const onOpenCurrentTask = vi.fn();
    const onInspectReconcile = vi.fn();
    const view = fixture(kind);
    expect(ordinaryGoalTaskTarget(view)).toEqual(expected(kind));
    render(<GoalFacts {...{ view, onOpenCurrentTask, onInspectReconcile }} />);
    expect(onOpenCurrentTask).not.toHaveBeenCalled();
    const list = screen.getByRole("list", { name: "有序子任务" });
    const rows = within(list).getAllByRole("listitem");
    const button = within(rows[1]).getByRole("button", { name: cta });
    expect(within(rows[0]).queryByRole("button", { name: cta })).toBeNull();
    expect(within(rows[2]).queryByRole("button", { name: cta })).toBeNull();
    fireEvent.click(button);
    expect(onOpenCurrentTask).toHaveBeenCalledTimes(1);
    expect(onOpenCurrentTask).toHaveBeenCalledWith(expected(kind));
    expect(onInspectReconcile).not.toHaveBeenCalled();
  });
});

type Fixture = ReturnType<typeof fixture>;
const negatives: [string, (v: Fixture) => void][] = [
  ["not review only", v => { v.progress.preview.review_only = false; }],
  ["coverage not review only", v => { v.coverage.review_only = false; }],
  ["other goal", v => { v.coverage.goal_task_id = first; }],
  ["other goal revision", v => { v.coverage.goal_revision++; }],
  ["unsafe revision", v => { v.progress.preview.goal_revision = Number.MAX_SAFE_INTEGER + 1; v.coverage.goal_revision = v.progress.preview.goal_revision; }],
  ["other sequence digest", v => { v.coverage.sequence_digest = "sha256:" + "f".repeat(64); }],
  ["invalid sequence digest", v => { v.coverage.sequence_digest = v.progress.preview.sequence_digest = "sha256:short"; }],
  ["other sequence version", v => { v.coverage.sequence_version = 2; }],
  ["nonordinary sequence version", v => { v.coverage.sequence_version = v.progress.preview.sequence_version = 2; }],
  ["prefix outside total", v => { v.progress.preview.accepted_prefix = 3; }],
  ["fractional prefix", v => { v.progress.preview.accepted_prefix = 0.5; }],
  ["bad total", v => { v.progress.preview.total++; }],
  ["task ID trailing newline despite matching row", v => { v.progress.items[1].task_id = v.progress.preview.task_id = taskId + "\n"; }],
  ["goal ID trailing newline despite matching scope", v => { v.progress.preview.goal_task_id = v.coverage.goal_task_id = goalTaskId + "\n"; }],
  ["digest trailing newline despite matching scope", v => { v.progress.preview.sequence_digest = v.coverage.sequence_digest = sequenceDigest + "\n"; }],
  ["criterion trailing newline despite matching rows and scope", v => {
    const invalid = "criterion-current\n";
    v.progress.items[0].criterion_id = v.progress.items[1].criterion_id = v.progress.preview.criterion_id = v.coverage.criteria[0].criterion_id = invalid;
  }],
  ["wrong preview task", v => { v.progress.preview.task_id = first; }],
  ["wrong preview criterion", v => { v.progress.preview.criterion_id = "criterion-gap"; }],
  ["wrong current status", v => { v.progress.items[1].status = "not_evaluated"; }],
  ["duplicate position", v => { v.progress.items[2].position = 2; }],
  ["duplicate task", v => { v.progress.items[2].task_id = taskId; }],
  ["goal itself is child", v => { v.progress.items[1].task_id = v.progress.preview.task_id = goalTaskId; }],
  ["missing earlier row", v => { v.progress.items.shift(); }],
  ["prefix row not accepted", v => { v.progress.items[0].status = "not_evaluated"; }],
  ["later row claims accepted", v => { v.progress.items[2].status = "accepted"; }],
  ["prefix has blocker", v => { v.progress.items[0].blocker = { reason: "unknown", task_state: "active" }; }],
  ["later row has blocker", v => { v.progress.items[2].blocker = { reason: "unknown", task_state: "active" }; }],
  ["unlisted criterion", v => { v.progress.items[2].criterion_id = "criterion-missing"; }],
  ["duplicate coverage criterion", v => { v.coverage.criteria[2].criterion_id = "criterion-current"; }],
  ["listed count wrong", v => { v.coverage.criteria[0].listed++; }],
  ["accepted count wrong", v => { v.coverage.criteria[0].verified_accepted++; }],
  ["pending count wrong", v => { v.coverage.criteria[0].pending_in_view++; }],
  ["review count wrong", v => { v.coverage.criteria[0].review_required++; }],
  ["blocked count wrong", v => { v.coverage.criteria[0].blocked++; }],
  ["unevaluated count wrong", v => { v.coverage.criteria[1].not_evaluated++; }],
  ["uncovered bit wrong", v => { v.coverage.criteria[2].uncovered = false; }],
  ["uncovered total wrong", v => { v.coverage.uncovered_criteria = 0; }],
  ["required gap count wrong", v => { v.coverage.uncovered_required_criteria = 0; }],
  ["review_required with blocker", v => { v.progress.items[1].blocker = { reason: "workflow_not_attached", task_state: "active", workflow_id: workflowId }; }],
];

describe("ordinary goal action does not derive navigation from ambiguous inspection", () => {
  it.each(negatives)("%s", (_label, mutate) => {
    const view = fixture("review_required");
    mutate(view);
    expect(ordinaryGoalTaskTarget(view)).toBeUndefined();
    const onOpenCurrentTask = vi.fn();
    render(<GoalFacts {...{ view, onOpenCurrentTask }} />);
    expect(screen.queryByRole("button", { name: cta })).toBeNull();
    expect(onOpenCurrentTask).not.toHaveBeenCalled();
  });

  it.each([
    ["external_issue_task", "active"],
    ["workflow_not_attached", "active"],
    ["workflow_requires_follow_up", "completed"],
    ["workflow_requires_follow_up", "cancelled"],
  ])("rejects blocked reason %s / state %s", (reason, task_state) => {
    const view = fixture("inspect_workflow_acceptance");
    Object.assign(view.progress.items[1].blocker!, { reason, task_state });
    const onOpenCurrentTask = vi.fn();
    render(<GoalFacts {...{ view, onOpenCurrentTask }} />);
    expect(screen.queryByRole("button", { name: cta })).toBeNull();
  });

  it.each([
    ["workflow missing", (v: Fixture) => { delete v.progress.items[1].blocker!.workflow_id; }],
    ["workflow ID trailing newline", (v: Fixture) => { v.progress.items[1].blocker!.workflow_id = workflowId + "\n"; }],
    ["scheduled workflow", (v: Fixture) => { v.progress.items[1].blocker!.workflow_id = "wf_schedule_" + "a".repeat(64); }],
    ["parallel workflow", (v: Fixture) => { v.progress.items[1].blocker!.workflow_id = "wf_parallel_v2_" + "a".repeat(64); }],
    ["unrecognized hint", (v: Fixture) => { v.progress.items[1].blocker!.next_review!.kind = "inspect_failed_step"; }],
    ["workflow accept wrong step", (v: Fixture) => { v.progress.items[1].blocker!.next_review!.step_id = "worker"; }],
    ["workflow accept unexpected run", (v: Fixture) => { v.progress.items[1].blocker!.next_review!.run_id = runId; }],
  ] as [string, (v: Fixture) => void][])("rejects %s", (_label, mutate) => {
    const view = fixture("inspect_workflow_acceptance");
    mutate(view);
    render(<GoalFacts {...{ view, onOpenCurrentTask: vi.fn() }} />);
    expect(screen.queryByRole("button", { name: cta })).toBeNull();
  });

  it.each(["missing review run", "malformed review run", "review run trailing newline", "wrong review step"])("%s", which => {
    const view = fixture("inspect_task_acceptance");
    const hint = view.progress.items[1].blocker!.next_review!;
    if (which === "missing review run") delete hint.run_id;
    if (which === "malformed review run") hint.run_id = "not-a-run";
    if (which === "review run trailing newline") hint.run_id = runId + "\n";
    if (which === "wrong review step") hint.step_id = "worker";
    render(<GoalFacts {...{ view, onOpenCurrentTask: vi.fn() }} />);
    expect(screen.queryByRole("button", { name: cta })).toBeNull();
  });

  it("all listed accepted does not route even when accepted facts are consistent", () => {
    const view = fixture("review_required");
    Object.assign(view.progress.preview, { accepted_prefix: 3, status: "listed_tasks_accepted", task_id: undefined, criterion_id: undefined });
    view.progress.items.forEach(row => { row.status = "accepted"; delete row.blocker; });
    Object.assign(view.coverage.criteria[0], { verified_accepted: 2, pending_in_view: 0, review_required: 0 });
    Object.assign(view.coverage.criteria[1], { verified_accepted: 1, pending_in_view: 0, not_evaluated: 0 });
    render(<GoalFacts {...{ view, onOpenCurrentTask: vi.fn() }} />);
    expect(screen.queryByRole("button", { name: cta })).toBeNull();
  });

  it("Builder uses GoalFacts without callback and cannot navigate", () => {
    render(<GoalFacts view={fixture("review_required")} />);
    expect(screen.queryByRole("button", { name: cta })).toBeNull();
  });

  it("old pending reconcile remains a separate explicit read-only navigation", () => {
    const view = fixture("inspect_workflow_acceptance");
    view.progress.items[1].blocker!.next_review = { kind: "inspect_pending_reconcile", step_id: "program", run_id: runId };
    const onInspectReconcile = vi.fn(); const onOpenCurrentTask = vi.fn();
    render(<GoalFacts {...{ view, onInspectReconcile, onOpenCurrentTask }} />);
    expect(screen.queryByRole("button", { name: cta })).toBeNull();
    expect(onInspectReconcile).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "查看关联运行当前记录" }));
    expect(onInspectReconcile).toHaveBeenCalledTimes(1);
    expect(onInspectReconcile).toHaveBeenCalledWith({ taskId, workflowId, stepId: "program", runId });
    expect(onOpenCurrentTask).not.toHaveBeenCalled();
  });
});

describe("ordinary target parser fail-closed for partial older or malformed host envelope", () => {
  it.each([null, {}, [], { progress: null }, { progress: {}, coverage: {} }])("malformed envelope %j", raw => {
    expect(ordinaryGoalTaskTarget(raw as unknown as GoalHandoffInspection)).toBeUndefined();
  });
  it("old host without coverage anchors and counters remains display-only", () => {
    const view: GoalHandoffInspection = fixture("review_required");
    delete view.coverage.goal_task_id;
    delete view.coverage.review_only;
    delete view.coverage.criteria[0].pending_in_view;
    expect(ordinaryGoalTaskTarget(view)).toBeUndefined();
    render(<GoalFacts {...{ view, onOpenCurrentTask: vi.fn() }} />);
    expect(screen.getByText("当前标准", { exact: false })).toBeTruthy();
    expect(screen.queryByRole("button", { name: cta })).toBeNull();
  });
  it("prefix zero permits exact first active item and does not skip unverified suffix", () => {
    const view = fixture("review_required");
    Object.assign(view.progress.preview, { accepted_prefix: 0, task_id: first });
    view.progress.items[0].status = "review_required";
    view.progress.items[1].status = "not_evaluated";
    Object.assign(view.coverage.criteria[0], { verified_accepted: 0, pending_in_view: 2, not_evaluated: 1 });
    expect(ordinaryGoalTaskTarget(view)).toEqual({ ...expected("review_required"), taskId: first, position: 1 });
  });
});
