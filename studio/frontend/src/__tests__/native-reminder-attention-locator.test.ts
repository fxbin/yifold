import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AttentionView } from "../desktop/types";

// 真实生成 Wails ABI，仅替换宿主传输。提醒定位是显示线索，不是已阅或检查许可。
const byID = vi.hoisted(() => vi.fn<(...args: unknown[]) => Promise<unknown>>());
vi.mock("@wailsio/runtime", () => ({ Call: { ByID: byID }, CancellablePromise: Promise }));
const host = window as unknown as {
  __YIFOLD_HOST__?: string; __YIFOLD_BRIDGE__?: unknown; __YIFOLD_FORCE_DEMO__?: boolean;
  _wails?: unknown; wails?: unknown;
};
function resetHost() {
  delete host.__YIFOLD_HOST__;
  delete host.__YIFOLD_BRIDGE__;
  delete host.__YIFOLD_FORCE_DEMO__;
  delete host._wails;
  delete host.wails;
  window.history.replaceState({}, "", "/");
}
const native = () => { host.__YIFOLD_HOST__ = "wails"; };
const at = "2027-01-03T00:40:01Z";
const recordID = "item_220_" + "a".repeat(22);
const pair = { mandate_id: "mandate_220_" + "a".repeat(22), reminder_id: "item_221_" + "b".repeat(22) };
const dueRow = {
  id: pair.reminder_id, title: "核对虚构旧书义卖清单", detail: "提醒", status: "due",
  reminder_locator: pair,
};
const legacyRow = { id: "item_222_" + "c".repeat(22), title: "旧提醒", detail: "旧关注记录", status: "due" };
const view: AttentionView = { at, agenda: [dueRow, legacyRow], mandates: [], issues: [], opportunities: [], gaps: [] };
const created = "2027-01-03T00:00:00Z", due = "2027-01-03T00:30:00Z", until = "2027-01-03T01:00:00Z";
const reminderCreated = "2027-01-03T00:30:01Z";
const cold = {
  ...pair, record_id: recordID, revision: 3, status: "checked", state: "created", phase: "created",
  created_at: created, due_at: due, until, updated_at: reminderCreated, reminder_created_at: reminderCreated,
  reminder_observation: "found",
};
const ack = { ...pair, todo_id: recordID, created_at: reminderCreated, status: "open", base_digest: "sha256:" + "a".repeat(64) };
const attentionID = 2293341864, coldID = 3152111129, ackID = 2867441364;

describe("创建提醒关注定位的既有原生零参显示桥", () => {
  beforeEach(() => {
    resetHost();
    vi.resetModules();
    byID.mockReset();
    byID.mockRejectedValue(new Error("意外 RPC"));
  });
  afterEach(resetHost);

  it("一次关注保留精确可选原提醒pair与旧无pair行；另外手动核对原号和已阅状态", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(view);
    const result = await desktop.readAttention();
    expect(result).toEqual(view);
    expect(result.agenda[0].reminder_locator).toEqual(pair);
    expect(result.agenda[1]).not.toHaveProperty("reminder_locator");
    expect(byID.mock.calls).toEqual([[attentionID]]);
    // 分别代表使用者打开原授权区后明确冷读原授权和已创建提醒状态。
    byID.mockResolvedValueOnce(cold);
    expect(await desktop.readPersonalTodoReminderStatusNative(pair.mandate_id)).toEqual(cold);
    expect(byID.mock.calls).toEqual([[attentionID], [coldID, pair.mandate_id]]);
    byID.mockResolvedValueOnce(ack);
    expect(await desktop.readPersonalTodoReminderAckStatusNative(pair)).toEqual(ack);
    expect(byID.mock.calls).toEqual([[attentionID], [coldID, pair.mandate_id], [ackID, pair]]);
  });

  it("畸形或错位的显示pair不自动产生读取/已阅；错误直接参数在原桥被拒", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const invalid = { ...view, agenda: [
      { ...dueRow, id: legacyRow.id },
      { ...dueRow, reminder_locator: { ...pair, reminder_id: "bad" } },
      { ...dueRow, reminder_locator: { ...pair, source: "not authority" } },
      { ...dueRow, status: "scheduled" },
      { ...dueRow, reminder_locator: { mandate_id: pair.mandate_id } },
    ], issues: [dueRow] };
    // 此DTO仍用于显示；只有UI严格验证due/agenda/id/pair后才能作为独立导航线索。
    byID.mockResolvedValueOnce(invalid);
    expect(await desktop.readAttention()).toEqual(invalid);
    const read = Bindings.ReadAttention as (...args: unknown[]) => Promise<unknown>;
    await expect(read(pair)).rejects.toThrow();
    await expect(desktop.readPersonalTodoReminderStatusNative(prefix(pair.mandate_id))).rejects.toThrow();
    const ackRead = Bindings.ReadPersonalTodoReminderAckStatusNative as (...args: unknown[]) => Promise<unknown>;
    for (const value of [
      pair.reminder_id, { mandate_id: pair.mandate_id }, { ...pair, reminder_id: "bad" },
      { ...pair, source: "not authority" }, { ...pair, allow_local_acknowledge: true },
    ]) await expect(ackRead(value)).rejects.toThrow();
    expect(byID.mock.calls).toEqual([[attentionID]]);
  });

  it.each(["http", "demo", "cached"])("%s 不从非原生通道返回定位并启动其它调用", async mode => {
    if (mode === "cached") native();
    const fake = { ReadAttention: vi.fn(), ReadPersonalTodoReminderStatusNative: vi.fn(), ReadPersonalTodoReminderAckStatusNative: vi.fn() };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const captured = Bindings.ReadAttention;
    delete host.__YIFOLD_HOST__;
    await expect(desktop.readAttention()).rejects.toThrow();
    await expect(captured()).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });
});

function prefix(id: string) { return "native-todo-reminder-" + id; }
