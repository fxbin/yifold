import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { NativeTodoReminderControlRequest, NativeTodoReminderConfirmRequest, NativeTodoReminderWaitStartRequest } from "../desktop/types";

// 实际生成 Wails ByID，仅替换宿主传输；不创建或修改真实提醒，不模拟锁本身。
const byID = vi.hoisted(() => vi.fn<(...args: unknown[]) => Promise<unknown>>());
vi.mock("@wailsio/runtime", () => ({ Call: { ByID: byID }, CancellablePromise: Promise }));
const host = window as unknown as {
  __YIFOLD_HOST__?: string; __YIFOLD_BRIDGE__?: unknown; __YIFOLD_FORCE_DEMO__?: boolean;
  _wails?: unknown; wails?: unknown;
};
function resetHost() {
  delete host.__YIFOLD_HOST__; delete host.__YIFOLD_BRIDGE__; delete host.__YIFOLD_FORCE_DEMO__;
  delete host._wails; delete host.wails;
  window.history.replaceState({}, "", "/");
}
const native = () => { host.__YIFOLD_HOST__ = "wails"; };
const sha = (c: string) => "sha256:" + c.repeat(64);
const recordID = "item_1_" + "a".repeat(22), reminderID = "item_2_" + "b".repeat(22),
  mandateID = "mandate_" + recordID.slice(5), waitID = "wait_3_" + "c".repeat(22);
const control: NativeTodoReminderControlRequest = { mandate_id: mandateID, revision: 3, action: "revoke" };
const busy = { mandate_id: mandateID, revision: 3, status: "control_busy", control_action: "revoke" };
const check = { mandate_id: mandateID, revision: 3, allow_local_reminder: true as const };
const created = "2027-01-03T01:00:00.123456789Z", due = "2027-01-03T01:30:00.123456789Z", until = "2027-01-03T02:00:00.123456789Z", valid = "2027-01-03T01:05:00.123456789Z";
const previewQ = { base_digest: sha("a"), record_id: recordID, duration_hours: 1 };
const registration: NativeTodoReminderConfirmRequest = { ...previewQ, mandate_id: mandateID, reminder_id: reminderID,
  record_digest: sha("b"), review_digest: sha("c"), created_at: created, due_at: due, until, valid_until: valid, allow_local_reminder: true };
const waitStart: NativeTodoReminderWaitStartRequest = { mandate_id: mandateID, revision: 3, duration_minutes: 60,
  wait_id: waitID, created_at: created, until, valid_until: valid, review_digest: sha("d"), allow_local_reminder: true };
const checked = { mandate_id: mandateID, revision: 4, status: "checked", state: "revoked", phase: "revoked",
  record_id: recordID, reminder_id: reminderID, created_at: created, due_at: due, until, updated_at: valid };
const unknown = { mandate_id: mandateID, status: "unconfirmed" };
const waitEnded = { wait_id: waitID, status: "ended", check_attempted: true, reason: "invalidated", result: checked };
const controlID = 2001414306, readID = 3152111129, checkID = 2430865319, confirmID = 768575407, previewID = 2336417419,
  waitStartID = 2149108602, waitReadID = 3062957980, waitStopID = 1635416707;

describe("本机提醒控制等待耗尽的确切未写入回执", () => {
  beforeEach(() => { resetHost(); vi.resetModules(); byID.mockReset(); byID.mockRejectedValue(new Error("意外 RPC")); });
  afterEach(resetHost);

  it("仅原控制的同ID/修订/动作精确四字段可返回control_busy，不自动查询、重发或推断状态", async () => {
    native(); const { desktop } = await import("../desktop/client");
    for (const action of ["pause", "resume", "revoke"] as const) {
      const q = { ...control, action };
      const r = { ...busy, control_action: action };
      byID.mockResolvedValueOnce(r); expect(await desktop.controlPersonalTodoReminderNative(q)).toEqual(r);
      expect(byID.mock.calls[byID.mock.calls.length - 1]).toEqual([controlID, q]);
    }
    expect(byID).toHaveBeenCalledTimes(3);
  });

  it("错误原号/修订/动作及额外状态、访问器、继承字段或非busy控制提示一律拒绝", async () => {
    native(); const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    const { control_action: _ignored, ...missing } = busy;
    void _ignored;
    for (const value of [
      { ...busy, mandate_id: "mandate_9_" + "z".repeat(22) }, { ...busy, revision: 4 }, { ...busy, revision: "3" },
      { ...busy, control_action: "pause" }, { ...busy, control_action: "unknown" }, missing,
      { ...busy, state: "paused" }, { ...busy, phase: "waiting" }, { ...busy, due_at: due },
      { ...busy, revision: Number.MAX_SAFE_INTEGER + 1 }, { ...busy, [Symbol("hidden")]: true },
      Object.create(busy), Object.defineProperty({ ...busy }, "control_action", { get: access }),
      Object.defineProperty({ ...busy }, "status", { get: access }), Object.defineProperty({ ...busy }, "status", { enumerable: false }),
      { ...checked, control_action: "revoke" }, { ...busy, status: "checked" }, { ...busy, status: "unconfirmed" },
    ]) {
      byID.mockResolvedValueOnce(value);
      await expect(desktop.controlPersonalTodoReminderNative(control)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
    expect(byID.mock.calls.every(call => call[0] === controlID)).toBe(true);
  });

  it("普通原编号读取/检查/登记不得把control_busy或control_action解释为通用提醒View", async () => {
    native(); const { desktop } = await import("../desktop/client");
    for (const reply of [busy, { ...checked, control_action: "revoke" }]) {
      byID.mockResolvedValueOnce(reply); await expect(desktop.readPersonalTodoReminderStatusNative(mandateID)).rejects.toThrow();
      byID.mockResolvedValueOnce(reply); await expect(desktop.checkPersonalTodoReminderNative(check)).rejects.toThrow();
      byID.mockResolvedValueOnce(reply); await expect(desktop.confirmPersonalTodoReminderNative(registration)).rejects.toThrow();
    }
    expect(byID.mock.calls).toEqual([[readID, mandateID], [checkID, check], [confirmID, registration],
      [readID, mandateID], [checkID, check], [confirmID, registration]]);
  });

  it("旧登记预览/前台等待包含的通用提醒View不接受控制忙提示，也不把顶层控制忙当等待回执", async () => {
    native(); const { desktop } = await import("../desktop/client");
    const stop = { wait_id: waitID, review_digest: waitStart.review_digest };
    for (const bad of [busy, { ...checked, control_action: "revoke" }]) {
      byID.mockResolvedValueOnce({ ...previewQ, status: "existing", existing: bad });
      await expect(desktop.previewPersonalTodoReminderNative(previewQ)).rejects.toThrow();
      byID.mockResolvedValueOnce({ ...waitEnded, result: bad });
      await expect(desktop.startPersonalTodoReminderWaitNative(waitStart)).rejects.toThrow();
      byID.mockResolvedValueOnce({ ...waitEnded, result: bad });
      await expect(desktop.readPersonalTodoReminderWaitStatusNative(waitID)).rejects.toThrow();
      byID.mockResolvedValueOnce(bad);
      await expect(desktop.requestPersonalTodoReminderWaitStopNative(stop)).rejects.toThrow();
    }
    expect(byID.mock.calls).toEqual([[previewID, previewQ], [waitStartID, waitStart], [waitReadID, waitID], [waitStopID, stop],
      [previewID, previewQ], [waitStartID, waitStart], [waitReadID, waitID], [waitStopID, stop]]);
  });

  it("旧checked及unconfirmed、既有登记和等待普通形状保持，不附加提示或猜测复查", async () => {
    native(); const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(checked); expect(await desktop.controlPersonalTodoReminderNative(control)).toEqual(checked);
    byID.mockResolvedValueOnce(unknown); expect(await desktop.controlPersonalTodoReminderNative(control)).toEqual(unknown);
    byID.mockResolvedValueOnce(checked); expect(await desktop.readPersonalTodoReminderStatusNative(mandateID)).toEqual(checked);
    byID.mockResolvedValueOnce(unknown); expect(await desktop.checkPersonalTodoReminderNative(check)).toEqual(unknown);
    const existing = { ...previewQ, status: "existing", existing: checked };
    byID.mockResolvedValueOnce(existing); expect(await desktop.previewPersonalTodoReminderNative(previewQ)).toEqual(existing);
    byID.mockResolvedValueOnce(waitEnded); expect(await desktop.readPersonalTodoReminderWaitStatusNative(waitID)).toEqual(waitEnded);
    expect(byID).toHaveBeenCalledTimes(6);
  });

  it.each(["http", "demo", "cached"])("%s 仍仅原生控制入口，不退回HTTP或演示", async mode => {
    if (mode === "cached") native();
    const fake = { ControlPersonalTodoReminderNative: vi.fn(), CheckPersonalTodoReminderNative: vi.fn(), ReadPersonalTodoReminderStatusNative: vi.fn() };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client"); const { Bindings } = await import("../desktop/wails-api");
    const cached = Bindings.ControlPersonalTodoReminderNative; delete host.__YIFOLD_HOST__;
    await expect(cached(control)).rejects.toThrow(); await expect(desktop.controlPersonalTodoReminderNative(control)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled(); for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("未知传输失败保留未知、不自动读；在途调用固定原请求，不信任发起后被改的动作", async () => {
    native(); const { desktop } = await import("../desktop/client");
    byID.mockRejectedValueOnce(new Error("连接丢失"));
    await expect(desktop.controlPersonalTodoReminderNative(control)).rejects.toThrow("连接丢失");
    expect(byID.mock.calls).toEqual([[controlID, control]]);
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const mutable = { ...control }, pending = desktop.controlPersonalTodoReminderNative(mutable);
    mutable.action = "pause"; resolve(busy);
    expect(await pending).toEqual(busy);
    expect(byID.mock.calls).toEqual([[controlID, control], [controlID, control]]);
  });
});
