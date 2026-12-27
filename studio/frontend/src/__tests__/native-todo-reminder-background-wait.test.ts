import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { NativeTodoReminderBackgroundWaitStartRequest, NativeTodoReminderBackgroundWaitStatusRequest } from "../desktop/types";

// 使用实际生成 Wails ByID，仅替换宿主传输；不运行真实后台进程或读取实际日程。
const byID = vi.hoisted(() => vi.fn<(...args: unknown[]) => Promise<unknown>>());
vi.mock("@wailsio/runtime", () => ({ Call: { ByID: byID }, CancellablePromise: Promise }));
const host = window as unknown as {
  __YIFOLD_HOST__?: string; __YIFOLD_BRIDGE__?: unknown; __YIFOLD_FORCE_DEMO__?: boolean;
  _wails?: unknown; wails?: unknown;
};
const servicePath = "../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
function resetHost() {
  delete host.__YIFOLD_HOST__; delete host.__YIFOLD_BRIDGE__; delete host.__YIFOLD_FORCE_DEMO__;
  delete host._wails; delete host.wails;
  window.history.replaceState({}, "", "/");
}
const native = () => { host.__YIFOLD_HOST__ = "wails"; };
const sha = (c: string) => "sha256:" + c.repeat(64);
const item = (n: string, c: string) => "item_" + n + "_" + c.repeat(22);
const wait = (n: string, c: string) => "wait_" + n + "_" + c.repeat(22);
const recordID = item("1", "a"), reminderID = item("2", "b"), mandateID = "mandate_" + recordID.slice(5), waitID = wait("3", "c");
const q = { mandate_id: mandateID, revision: 3, duration_minutes: 60 };
const pair: NativeTodoReminderBackgroundWaitStatusRequest = { mandate_id: mandateID, revision: q.revision, wait_id: waitID };
const created = "2027-01-03T01:00:00.123456789Z", until = "2027-01-03T02:00:00.123456789Z",
  valid = "2027-01-03T01:05:00.123456789Z", due = "2027-01-03T01:30:00.123456789Z", mandateUntil = "2027-01-03T03:00:00.123456789Z";
const proof = { wait_id: waitID, created_at: created, until, valid_until: valid, review_digest: sha("a"), mode: "background" as const };
const start: NativeTodoReminderBackgroundWaitStartRequest = { ...q, ...proof, allow_background_local_reminder: true };
const preview = { ...q, ...proof, status: "reviewable", record_id: recordID, reminder_id: reminderID, due_at: due, mandate_until: mandateUntil };
const receipt = { ...pair, mode: "background", review_digest: proof.review_digest, status: "launch_requested" };
const bare = { ...pair, status: "unconfirmed" };
const grant = { ...pair, mode: "background", review_digest: proof.review_digest, record_id: recordID, reminder_id: reminderID,
  due_at: due, until, launched_at: "2027-01-03T01:00:01.123456789Z" };
const claimed = { ...grant, status: "wait_claimed", started_at: "2027-01-03T01:00:02.123456789Z" };
const ended = { ...claimed, status: "ended", ended_at: "2027-01-03T01:30:02.123456789Z", reason: "created", check_attempted: true };
const result = { mandate_id: mandateID, record_id: recordID, reminder_id: reminderID, revision: q.revision + 2, status: "checked",
  state: "created", phase: "created", created_at: "2027-01-03T00:00:00.123456789Z", due_at: due, until: mandateUntil,
  updated_at: "2027-01-03T01:30:01.123456789Z", reminder_created_at: "2027-01-03T01:30:00.12345679Z", reminder_observation: "found" };
const invalidated = { mandate_id: mandateID, record_id: recordID, reminder_id: reminderID, revision: q.revision + 1, status: "checked",
  state: "invalidated", phase: "invalidated", created_at: result.created_at, due_at: due, until: mandateUntil, updated_at: result.updated_at };
const historyItem = { revision: q.revision, wait_id: waitID, launched_at: grant.launched_at, until, status: "launch_reserved" };
const historyItem2 = { ...historyItem, revision: 1, wait_id: wait("4", "d"), launched_at: "2027-01-03T01:00:00.123456789Z" };
const history = { mandate_id: mandateID, coverage: "complete", items: [historyItem, historyItem2], gaps: [] };
const availableID = 1674539249, previewID = 3802077610, startID = 4072484774, readID = 2109158000, historyID = 1102921996;
function reply(value: unknown) { byID.mockResolvedValueOnce(true); byID.mockResolvedValueOnce(value); }

describe("原生单次后台提醒的明确启动与原三字段证据", () => {
  beforeEach(() => { resetHost(); vi.resetModules(); byID.mockReset(); byID.mockRejectedValue(new Error("意外 RPC")); });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("能力核对不自动读取目录，预览不是启动，单次启动仅请求回执，目录及冷读各自明确", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativePersonalTodoReminderBackgroundWaitAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true); expect(await desktop.personalTodoReminderBackgroundWaitAvailable()).toBe(true);
    reply(preview); expect(await desktop.previewPersonalTodoReminderBackgroundWaitNative(q)).toEqual(preview);
    reply(receipt); expect(await desktop.startPersonalTodoReminderBackgroundWaitNative(start)).toEqual(receipt);
    expect(byID.mock.calls).toEqual([[availableID], [availableID], [previewID, q], [availableID], [startID, start]]);
    reply(history); expect(await desktop.listPersonalTodoReminderBackgroundWaitHistoryNative(mandateID)).toEqual(history);
    reply({ ...ended, result }); expect(await desktop.readPersonalTodoReminderBackgroundWaitStatusNative(pair)).toEqual({ ...ended, result });
    expect(byID.mock.calls.slice(5)).toEqual([[availableID], [historyID, mandateID], [availableID], [readID, pair]]);
  });

  it("允许期限裁剪以及截止后多于1ns的最小真实时隙，精确UTC不舍入", async () => {
    native(); const { desktop } = await import("../desktop/client");
    const clipped = { ...preview, mandate_until: "2027-01-03T01:02:00.123456789Z", until: "2027-01-03T01:02:00.123456789Z",
      valid_until: "2027-01-03T01:02:00.123456789Z", due_at: "2027-01-03T01:02:00.123456787Z" };
    reply(clipped); expect(await desktop.previewPersonalTodoReminderBackgroundWaitNative(q)).toEqual(clipped);
    const clippedStart = { ...start, until: clipped.until, valid_until: clipped.valid_until };
    reply(receipt); expect(await desktop.startPersonalTodoReminderBackgroundWaitNative(clippedStart)).toEqual(receipt);
    expect(byID.mock.calls).toEqual([[availableID], [previewID, q], [availableID], [startID, clippedStart]]);
  });

  it.each(["http", "demo", "cached"])("%s 禁止原生后台提醒，不退回前台等待、通用任务或演示", async mode => {
    if (mode === "cached") native();
    const fake = {
      NativePersonalTodoReminderBackgroundWaitAvailable: vi.fn(), PreviewPersonalTodoReminderBackgroundWaitNative: vi.fn(), StartPersonalTodoReminderBackgroundWaitNative: vi.fn(),
      ReadPersonalTodoReminderBackgroundWaitStatusNative: vi.fn(), ListPersonalTodoReminderBackgroundWaitHistoryNative: vi.fn(),
      StartPersonalTodoReminderWaitNative: vi.fn(), CheckPersonalTodoReminderNative: vi.fn(), StartRun: vi.fn(),
    };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativePersonalTodoReminderBackgroundWaitAvailable()).toBe(false);
    expect(await desktop.personalTodoReminderBackgroundWaitAvailable()).toBe(false);
    await expect(desktop.previewPersonalTodoReminderBackgroundWaitNative(q)).rejects.toThrow();
    await expect(desktop.startPersonalTodoReminderBackgroundWaitNative(start)).rejects.toThrow();
    await expect(desktop.readPersonalTodoReminderBackgroundWaitStatusNative(pair)).rejects.toThrow();
    await expect(desktop.listPersonalTodoReminderBackgroundWaitHistoryNative(mandateID)).rejects.toThrow();
    await expect(Bindings.StartPersonalTodoReminderBackgroundWaitNative(start)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled(); for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("预览仅原3字段，启动仅10字段独立后台许可，拒绝前台授权、外部字段或任意主机参数", async () => {
    native(); const { desktop } = await import("../desktop/client"); const { Bindings } = await import("../desktop/wails-api");
    const call = desktop.previewPersonalTodoReminderBackgroundWaitNative as (...args: unknown[]) => Promise<unknown>;
    const launch = desktop.startPersonalTodoReminderBackgroundWaitNative as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    await expect(call()).rejects.toThrow(); await expect(call(q, undefined)).rejects.toThrow();
    await expect(launch()).rejects.toThrow(); await expect(launch(start, undefined)).rejects.toThrow();
    for (const value of [null, [], Object.create(q), Object.defineProperty({ ...q }, "revision", { get: access }), { ...q, [Symbol()]: true },
      { ...q, role: "organizer" }, { ...q, duration_minutes: 0 }, { ...q, duration_minutes: 1441 }, { ...q, revision: 1.5 },
      { ...q, revision: Number.MAX_SAFE_INTEGER - 1 }, { ...q, mandate_id: recordID }, { ...q, allow_background_local_reminder: true }])
      await expect(call(value)).rejects.toThrow();
    for (const value of [q, null, Object.create(start), { ...start, mode: "foreground" }, { ...start, allow_background_local_reminder: false },
      { ...start, allow_background_local_reminder: "true" }, { ...start, allow_local_reminder: true }, { ...start, pid: 1 },
      { ...start, path: "/tmp/synthetic" }, { ...start, state_dir: "/tmp/synthetic" }, { ...start, env: {} }, { ...start, allow_model_send: true },
      { ...start, wait_id: mandateID }, { ...start, review_digest: sha("0") }, { ...start, created_at: "2027-01-03T01:00:00.123456789+00:00" },
      { ...start, until: "2027-01-03T02:00:00.12345679Z" }, { ...start, valid_until: "2027-01-03T01:05:00.12345679Z" },
      { ...start, until: "2027-01-03T01:02:00.123456789Z" }]) await expect(launch(value)).rejects.toThrow();
    await expect((Bindings.NativePersonalTodoReminderBackgroundWaitAvailable as (...a: unknown[]) => Promise<unknown>)(undefined)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled(); expect(byID).not.toHaveBeenCalled();
  });

  it("预览只接受严格14字段、原绑定ID/修订、外层摘要、截止后可执行时隙和真实裁剪", async () => {
    native(); const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    for (const value of [null, {}, Object.create(preview), Object.defineProperty({ ...preview }, "wait_id", { get: access }),
      { ...preview, mode: "foreground" }, { ...preview, mandate_id: "mandate_" + item("5", "d").slice(5) }, { ...preview, revision: 2 },
      { ...preview, duration_minutes: 59 }, { ...preview, status: "running" }, { ...preview, wait_id: "wait_bad" },
      { ...preview, review_digest: sha("0") }, { ...preview, record_id: reminderID }, { ...preview, reminder_id: recordID },
      { ...preview, due_at: "2027-01-03T02:00:00.123456788Z" },
      { ...preview, until: "2027-01-03T01:59:00.123456789Z" }, { ...preview, mandate_until: "2027-01-03T01:59:00.123456789Z" },
      { ...preview, valid_until: "2027-01-03T01:05:00.12345679Z" }, { ...preview, launch_digest: sha("b") }, { ...preview, pid: 123 }]) {
      reply(value); await expect(desktop.previewPersonalTodoReminderBackgroundWaitNative(q)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
  });

  it("启动回执严格六字段，同原编号、外层摘要，未知不自动重试/冷读", async () => {
    native(); const { desktop } = await import("../desktop/client");
    for (const value of [
      { ...receipt, status: "running" }, { ...receipt, status: "ended" }, { ...receipt, revision: 2 },
      { ...receipt, wait_id: historyItem2.wait_id }, { ...receipt, mode: "foreground" }, { ...receipt, review_digest: sha("b") },
      { ...receipt, pid: 123 }, { ...receipt, result }, { ...receipt, started_at: claimed.started_at },
    ]) {
      reply(value); await expect(desktop.startPersonalTodoReminderBackgroundWaitNative(start)).rejects.toThrow();
    }
    const unknown = { ...receipt, status: "unconfirmed" };
    reply(unknown); expect(await desktop.startPersonalTodoReminderBackgroundWaitNative(start)).toEqual(unknown);
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === startID)).toBe(true);
  });

  it("冷读独立历史阶段、仅真实 ended 检查证明；支持当前提醒观察未知而不冒称存活", async () => {
    native(); const { desktop } = await import("../desktop/client");
    for (const value of [
      bare, { ...bare, status: "not_found" }, { ...grant, status: "launch_reserved" }, { ...grant, status: "child_claimed" }, claimed,
      { ...ended, result }, { ...ended, result: { ...result, reminder_observation: "unconfirmed" } },
      { ...ended, reason: "invalidated", result: invalidated },
      { ...claimed, status: "ended", reason: "elapsed", ended_at: until, check_attempted: false },
      { ...claimed, status: "ended", reason: "clock_regressed", ended_at: created, check_attempted: false },
    ]) {
      reply(value); expect(await desktop.readPersonalTodoReminderBackgroundWaitStatusNative(pair)).toEqual(value);
    }
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === readID)).toBe(true);
  });

  it("拒绝伪造当前运行、额外证明、错原三字段、时序、结果修订和内层数据", async () => {
    native(); const { desktop } = await import("../desktop/client");
    for (const value of [
      { ...bare, mode: "background" }, { ...grant, status: "running" }, { ...claimed, wait_id: historyItem2.wait_id },
      { ...claimed, revision: 2 }, { ...claimed, pid: 123 }, { ...claimed, started_at: created }, { ...claimed, review_digest: sha("0") },
      { ...grant, status: "child_claimed", started_at: claimed.started_at }, { ...ended, check_attempted: false, result },
      { ...ended, result: { ...result, revision: q.revision + 1 } }, { ...ended, result: { ...result, record_id: reminderID } },
      { ...ended, result: { ...result, due_at: created } }, { ...ended, result: { ...result, reminder_created_at: due } },
      { ...ended, result: { ...result, reminder_observation: "pending" } }, { ...ended, result: { ...result, raw: "private" } },
      { ...ended, reason: "invalidated", result: { ...invalidated, reminder_observation: "found" } },
      { ...claimed, status: "ended", reason: "elapsed", ended_at: due, check_attempted: false },
      { ...claimed, status: "ended", reason: "stopped", ended_at: created, check_attempted: false },
    ]) {
      reply(value); await expect(desktop.readPersonalTodoReminderBackgroundWaitStatusNative(pair)).rejects.toThrow();
    }
  });

  it("明确原号目录覆盖、限24项、唯一修订和完整纳秒排序；历史不赋予启动权限", async () => {
    native(); const { desktop } = await import("../desktop/client");
    for (const value of [history, { ...history, items: [] }, { ...history, coverage: "partial", gaps: ["output_limit"] },
      { ...history, coverage: "unavailable", items: [], gaps: ["root_unavailable"] },
      { ...history, items: [{ ...historyItem, wait_id: wait("1", "b"), launched_at: historyItem.launched_at },
        { ...historyItem2, wait_id: wait("2", "c"), launched_at: historyItem.launched_at }] },
    ]) {
      reply(value); expect(await desktop.listPersonalTodoReminderBackgroundWaitHistoryNative(mandateID)).toEqual(value);
    }
    for (const value of [
      { ...history, mandate_id: "mandate_" + item("5", "d").slice(5) }, { ...history, coverage: "partial" }, { ...history, gaps: ["changed"] },
      { ...history, coverage: "unavailable", gaps: ["root_unavailable"] }, { ...history, coverage: "partial", gaps: ["unknown"] },
      { ...history, coverage: "partial", gaps: ["changed", "changed"] }, { ...history, items: [historyItem2, historyItem] },
      { ...history, items: [historyItem, { ...historyItem2, revision: q.revision }] },
      { ...history, items: [historyItem, { ...historyItem2, wait_id: waitID }] },
      { ...history, items: [{ ...historyItem, status: "running" }] }, { ...history, items: [{ ...historyItem, review_digest: sha("a") }] },
      { ...history, items: [{ ...historyItem, until: historyItem.launched_at }] },
      { ...history, items: Array.from({ length: 25 }, (_, i) => ({ ...historyItem, revision: i + 1, wait_id: wait(String(i+1), "z") })) },
    ]) {
      reply(value); await expect(desktop.listPersonalTodoReminderBackgroundWaitHistoryNative(mandateID)).rejects.toThrow();
    }
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === historyID)).toBe(true);
  });

  it("原三字段冷读及单编号历史不接受其他编号/参数，能力失败或连接丢失无重发", async () => {
    native(); const { desktop } = await import("../desktop/client");
    const read = desktop.readPersonalTodoReminderBackgroundWaitStatusNative as (...a: unknown[]) => Promise<unknown>;
    const list = desktop.listPersonalTodoReminderBackgroundWaitHistoryNative as (...a: unknown[]) => Promise<unknown>;
    for (const value of [waitID, { ...pair, revision: 0 }, { ...pair, wait_id: "wait_bad" }, { ...pair, review_digest: sha("a") }, Object.create(pair)])
      await expect(read(value)).rejects.toThrow();
    await expect(read(pair, undefined)).rejects.toThrow(); await expect(list()).rejects.toThrow(); await expect(list(waitID)).rejects.toThrow();
    await expect(list(mandateID, undefined)).rejects.toThrow(); expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(false); expect(await desktop.personalTodoReminderBackgroundWaitAvailable()).toBe(false);
    byID.mockResolvedValueOnce("true"); await expect(desktop.personalTodoReminderBackgroundWaitAvailable()).rejects.toThrow();
    byID.mockResolvedValueOnce(false); await expect(desktop.startPersonalTodoReminderBackgroundWaitNative(start)).rejects.toThrow();
    expect(byID.mock.calls).toEqual([[availableID], [availableID], [availableID]]);
    byID.mockResolvedValueOnce(true); byID.mockRejectedValueOnce(new Error("回执连接丢失"));
    await expect(desktop.startPersonalTodoReminderBackgroundWaitNative(start)).rejects.toThrow("回执连接丢失");
    expect(byID.mock.calls.slice(3)).toEqual([[availableID], [startID, start]]);
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; })); byID.mockResolvedValueOnce(receipt);
    const mutable = { ...start }, pending = desktop.startPersonalTodoReminderBackgroundWaitNative(mutable);
    mutable.wait_id = historyItem2.wait_id; resolve(true); expect(await pending).toEqual(receipt);
    expect(byID.mock.calls[byID.mock.calls.length - 1]).toEqual([startID, start]);
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const stale = desktop.readPersonalTodoReminderBackgroundWaitStatusNative(pair); delete host.__YIFOLD_HOST__; resolve(true);
    await expect(stale).rejects.toThrow(); expect(byID).toHaveBeenCalledTimes(8);
  });

  it.each(["Health", "ReadPersonalTodoReminderStatusNative", "NativePersonalTodoReminderBackgroundWaitAvailable",
    "PreviewPersonalTodoReminderBackgroundWaitNative", "StartPersonalTodoReminderBackgroundWaitNative",
    "ReadPersonalTodoReminderBackgroundWaitStatusNative", "ListPersonalTodoReminderBackgroundWaitHistoryNative"])("旧绑定缺少 %s 即关闭独立后台入口", async missing => {
    native(); vi.doMock(servicePath, async () => ({ ...(await vi.importActual<Record<string, unknown>>(servicePath)), [missing]: undefined }));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativePersonalTodoReminderBackgroundWaitAvailable()).toBe(false);
    expect(await desktop.personalTodoReminderBackgroundWaitAvailable()).toBe(false);
    await expect(desktop.previewPersonalTodoReminderBackgroundWaitNative(q)).rejects.toThrow();
    await expect(desktop.startPersonalTodoReminderBackgroundWaitNative(start)).rejects.toThrow();
    await expect(desktop.readPersonalTodoReminderBackgroundWaitStatusNative(pair)).rejects.toThrow();
    await expect(desktop.listPersonalTodoReminderBackgroundWaitHistoryNative(mandateID)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
