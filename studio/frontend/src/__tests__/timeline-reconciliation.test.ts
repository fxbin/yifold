/**
 * [INPUT]: 真实运行时间线投影与隔离合成的 Journal 对账载荷。
 * [OUTPUT]: 明确区分人工对账记录与机器执行回执，不泄漏证明引用。
 * [POS]: 仅读取事件并投影；不声称测试命令实际执行或通过验收。
 */
import { describe, expect, it } from "vitest";
import { filterTimelineByKind, runTimelineLabel, toTimeline } from "../desktop/timeline";

const reference = "/synthetic/private/fixture-receipt.log";
const note = "隔离脱敏核对说明";
const event = (payload: unknown, type = "operation_reconciled", seq = 9) => ({
  event_id: `fixture-event-${seq}`, run_id: "run-fixture", seq, type, payload,
});
const visible = (payload: unknown) => {
  const [item] = toTimeline([event(payload)]);
  return { item, text: `${item.label} ${item.detail}` };
};

describe("对账时间线保留判定来源而非机器执行凭证", () => {
  it.each([
    ["applied_success", "已生效并成功"],
    ["applied_failure", "已生效但失败"],
    ["not_applied", "未生效"],
    ["abort_run", "终止运行"],
  ])("%s 保留明确判定、人工对账来源和原有说明", (verdict, disposition) => {
    const { item, text } = visible({ verdict, actor: "human", note, evidence: reference });
    expect.soft(text).toContain(disposition);
    expect.soft(item.label).toBe("人工对账");
    expect.soft(text).toContain("人工判定");
    expect.soft(text).toContain("非机器执行结果或任务验收");
    expect.soft(text).toContain(note);
    expect.soft(text).toContain("证据引用已记录");
    expect.soft(text).not.toContain(reference);
    expect.soft(item.tone).not.toBe("ok");
    expect.soft(item.type).toBe("operation_reconciled");
    expect(item.label).not.toBe(runTimelineLabel("operation_succeeded"));
  });

  it.each([undefined, "Human", "machine", "untrusted"])("旧记录或未知 actor %s 不冒称人工或机器执行", (actor) => {
    const { item, text } = visible({ verdict: "not_applied", actor });
    expect.soft(text).toContain("未生效");
    expect.soft(text).toMatch(/来源.*(?:未知|未确认|未记录)/);
    expect.soft(item.tone).not.toBe("ok");
    expect.soft(item.label).toBe("操作对账");
    expect.soft(text).not.toContain("人工判定");
    expect.soft(text).toContain("未提供证据引用");
    expect.soft(text).not.toContain("证据引用已验证");
  });

  it("未知结论不推导已生效或成功，引用对象只表明存在", () => {
    const { item, text } = visible({ verdict: "invented-success", actor: "human", evidence_ref: { sha256: "sha256:" + "c".repeat(64), bytes: 48, media_type: "application/json", truncated_preview: reference } });
    expect.soft(text).toMatch(/结论.*(?:未知|未核实|未确认|无法确认)/);
    expect.soft(text).not.toContain("invented-success");
    expect.soft(text).not.toContain(reference);
    expect.soft(text).toContain("证据引用已记录");
    expect(item.tone).not.toBe("ok");
  });

  it("缺载荷保留操作对账类型，机器成功仍来自单独原生事件", () => {
    expect(runTimelineLabel("operation_reconciled")).toBe("操作对账");
    const items = toTimeline([event(undefined), event({ result: { ok: true } }, "operation_succeeded", 10)]);
    expect(items[0]).toMatchObject({ label: "操作对账", tone: "neutral" });
    expect(items[1]).toMatchObject({ type: "operation_succeeded", label: "操作成功", tone: "ok" });
    expect(filterTimelineByKind(items, "tool")).toEqual(items);
  });
});
