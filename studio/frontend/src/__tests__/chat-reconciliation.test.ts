import { describe, expect, it } from "vitest";
import { buildChatBlocks, deriveLiveRunVital } from "../desktop/chatBlocks";
import type { DomainEvent } from "../desktop/types";

const ref = "/synthetic/private/receipt.log";
function ev(seq: number, type: string, operation_id?: string, payload: unknown = {}, run_id = "run-a"): DomainEvent {
  return { schema_version: 1, event_id: `${run_id}-event-${seq}`, run_id, workspace_hash: "workspace-fixture", seq,
    occurred_at: new Date(Date.UTC(2026, 11, 27, 1, 0, seq)).toISOString(), type, operation_id,
    payload, prev_hash: "", event_hash: "" };
}
const proposed = (seq = 1, op = "op-a", run = "run-a") =>
  ev(seq, "tool_call_proposed", op, { tool: "apply_patch", arguments: { path: "src/original.go" } }, run);
const started = (seq = 2, op = "op-a", run = "run-a") =>
  ev(seq, "operation_started", op, { tool_name: "apply_patch" }, run);
const reconciled = (seq = 3, op = "op-a", run = "run-a", payload: unknown = { actor: "human", verdict: "applied_success", evidence: ref }) =>
  ev(seq, "operation_reconciled", op, payload, run);
const toolsOf = (events: DomainEvent[]) => buildChatBlocks(events).filter((b) => b.kind === "tool");

describe("原操作对账的聊天投影（非实际机器执行）", () => {
  it.each([
    ["applied_success", "已生效并成功"],
    ["applied_failure", "已生效但失败"],
    ["not_applied", "未生效"],
    ["abort_run", "终止运行"],
  ])("%s 只结束原工具等待状态并保留原提议", (verdict, disposition) => {
    const prior = [proposed(), started()];
    const [before] = toolsOf(prior);
    const after = [...prior, reconciled(3, "op-a", "run-a", { actor: "human", verdict, evidence: ref, path: "wrong.go" }),
      ev(4, "tool_result_appended", "op-a", { result: { ok: true } })];
    const [tool] = toolsOf(after);
    expect.soft(tool).toMatchObject({ status: "reconciled", summary: before.summary, detail: before.detail, targetPath: "src/original.go" });
    expect.soft(JSON.stringify(tool)).toContain(disposition);
    expect.soft(JSON.stringify(tool)).toContain("人工");
    expect.soft(JSON.stringify(tool)).not.toContain(ref);
    expect.soft(deriveLiveRunVital(after).stageLabel).not.toBe("工具执行中");
    expect(deriveLiveRunVital(after).stageLabel).toContain("对账");
  });

  it("历史仅有开始事件时更新唯一原工具，不要求提议完整；旧字符串同样严格解析", () => {
    const events = [started(), reconciled(3, "op-a", "run-a", JSON.stringify({ actor: "Human", verdict: "invented-success", evidence: ref }))];
    const tools = toolsOf(events);
    expect.soft(tools).toHaveLength(1);
    expect.soft(tools[0]).toMatchObject({ status: "reconciled" });
    const visible = JSON.stringify(tools);
    expect.soft(visible).toMatch(/来源.*(?:未知|未确认|未记录)/);
    expect.soft(visible).toMatch(/结论.*(?:未知|未核实|未确认|无法确认)/);
    expect.soft(visible).not.toContain("invented-success");
    expect(visible).not.toContain(ref);
  });

  it.each([
    ["另一运行的同原号", [proposed(), started()], reconciled(3, "op-a", "run-b")],
    ["另一操作", [proposed(), started()], reconciled(3, "op-b")],
    ["没有操作号", [proposed(), started()], ev(3, "operation_reconciled", undefined, { actor: "human", verdict: "not_applied" })],
    ["未真实开始", [proposed()], reconciled()],
  ])("%s 不更新原卡片，但保留独立对账记录", (_label, events, record) => {
    const all = [...events, record];
    expect.soft(toolsOf(all)).toEqual(toolsOf(events));
    expect.soft(buildChatBlocks(all).filter((b) => b.kind === "status").map((b) => b.label).join(" ")).toContain("对账");
    expect(deriveLiveRunVital(all)).toEqual(deriveLiveRunVital(events));
  });

  it("同 operation_id 的不同 run 保留独立卡片；旧原号对账不清除另一运行的活动工具", () => {
    const events = [proposed(), started(), proposed(3, "op-a", "run-b"),
      started(4, "op-a", "run-b"), reconciled(5)];
    expect.soft(toolsOf(events).map((b) => b.status)).toEqual(["reconciled", "running"]);
    expect(deriveLiveRunVital(events).stageLabel).toBe("工具执行中");
  });

  it("真实机器终态保留自身凭证；晚来对账只保留独立记录", () => {
    const events = [proposed(), started(), ev(3, "operation_succeeded", "op-a"),
      reconciled(4), proposed(5, "op-b"), started(6, "op-b"), ev(7, "operation_failed", "op-b")];
    expect.soft(toolsOf(events).map((b) => b.status)).toEqual(["ok", "failed"]);
    expect.soft(buildChatBlocks(events).filter((b) => b.kind === "status").map((b) => b.label).join(" ")).toContain("对账");
    expect(deriveLiveRunVital(events).stageLabel).toBe("工具结果已持久化");
  });

  it("实时重复通知同持久化序号不会重复生成对账卡片", () => {
    const events = [proposed(), started(), reconciled()];
    expect(buildChatBlocks(events, [{ kind: "event", event: events[2] }])).toEqual(buildChatBlocks(events));
  });

  it("运行完成不是用户任务验收", () => {
    expect(buildChatBlocks([ev(1, "run_completed")])).toMatchObject([{ kind: "status", label: "运行完成" }]);
  });
});
