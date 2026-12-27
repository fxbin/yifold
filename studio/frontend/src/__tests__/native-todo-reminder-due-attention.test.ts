import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 使用真实生成 Wails 调用，仅替代传输。关注条目是显示/导航线索，不是提醒执行授权。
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
const prefix = "native-todo-reminder-";
const original = (n: number, c: string) => "mandate_" + n + "_" + c.repeat(22);
const dueID = original(220, "a"), pendingID = original(221, "b");
const dueRow = {
  id: prefix + dueID, title: "核对虚构旧书义卖清单",
  detail: "原授权已到核对时间 · 原截止 2027-01-03T08:30:00+08:00 · 请手动核对原编号",
  status: "due",
};
const pendingRow = {
  id: prefix + pendingID, title: "本机提醒结果待核对",
  detail: "原授权 " + pendingID + " · 请在本机提醒授权区手动核对原编号，不重复检查",
  status: "check_host",
};
const oldMandate = { id: original(222, "c"), title: "既有虚构信号", detail: "原委托", status: "due" };
const view = {
  at, agenda: [{ id: "item_9_" + "a".repeat(22), title: "虚构过期待办", detail: "待办", status: "overdue" }],
  mandates: [dueRow, oldMandate], issues: [pendingRow], opportunities: [], gaps: [],
};
const attentionID = 2293341864, coldID = 3152111129;
const created = "2027-01-03T00:00:00Z", due = "2027-01-03T00:30:00Z", until = "2027-01-03T01:00:00Z";
const dueStatus = {
  mandate_id: dueID, record_id: "item_220_" + "a".repeat(22), reminder_id: "item_223_" + "a".repeat(22),
  revision: 1, status: "checked", state: "armed", phase: "due",
  created_at: created, due_at: due, until, updated_at: created,
};
const pendingStatus = {
  mandate_id: pendingID, record_id: "item_221_" + "b".repeat(22), reminder_id: "item_224_" + "b".repeat(22),
  revision: 2, status: "unconfirmed", state: "pending", phase: "pending",
  created_at: created, due_at: due, until, updated_at: at, reminder_observation: "unconfirmed",
};

describe("关注中原提醒到期与未核对线索的实际原生桥", () => {
  beforeEach(() => {
    resetHost();
    vi.resetModules();
    byID.mockReset();
    byID.mockRejectedValue(new Error("意外 RPC"));
  });
  afterEach(resetHost);

  it("一次原生零参关注同时保留新增到期、旧委托及既有待核对问题，不发其它调用", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(view);
    expect(await desktop.readAttention()).toEqual(view);
    expect(byID.mock.calls).toEqual([[attentionID]]);
    // 此处代表使用者在原提醒授权区另外明确冷读，而非关注条目自动触发。
    byID.mockResolvedValueOnce(dueStatus);
    expect(await desktop.readPersonalTodoReminderStatusNative(dueID)).toEqual(dueStatus);
    byID.mockResolvedValueOnce(pendingStatus);
    expect(await desktop.readPersonalTodoReminderStatusNative(pendingID)).toEqual(pendingStatus);
    expect(byID.mock.calls).toEqual([[attentionID], [coldID, dueID], [coldID, pendingID]]);
  });

  it("畸形显示前缀、状态、附加修订都不自动触发原记录冷读或检查，直接传显示编号拒绝", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const malformed = {
      ...view, mandates: [
        { ...dueRow, id: prefix + dueID + "-extra" },
        { ...dueRow, id: dueID },
        { ...dueRow, status: "created", review_revision: 99 },
      ],
      issues: [{ ...pendingRow, status: "due" }],
    };
    // ReadAttention 本身仍是旧显示DTO；导航资格由实际UI按精确状态和ID单独判定。
    byID.mockResolvedValueOnce(malformed);
    expect(await desktop.readAttention()).toEqual(malformed);
    const read = Bindings.ReadAttention as (...args: unknown[]) => Promise<unknown>;
    await expect(read(undefined)).rejects.toThrow();
    await expect(read({ mandate_id: dueID })).rejects.toThrow();
    await expect(desktop.readPersonalTodoReminderStatusNative(dueRow.id)).rejects.toThrow();
    await expect(desktop.readPersonalTodoReminderStatusNative(dueID + "-extra")).rejects.toThrow();
    const check = desktop.checkPersonalTodoReminderNative as (...args: unknown[]) => Promise<unknown>;
    await expect(check({ mandate_id: dueID, revision: 99 })).rejects.toThrow();
    await expect(check({ mandate_id: dueID, revision: 99, allow_local_reminder: false })).rejects.toThrow();
    expect(byID.mock.calls).toEqual([[attentionID]]);
  });

  it.each(["http", "demo", "cached"])("%s 不从非原生通道读关注原提醒线索或再调用", async mode => {
    if (mode === "cached") native();
    const fake = { ReadAttention: vi.fn(), ReadPersonalTodoReminderStatusNative: vi.fn(), CheckPersonalTodoReminderNative: vi.fn() };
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
