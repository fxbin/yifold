import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { NativeCalendarRescheduleRequest, NativeCalendarRescheduleConfirmRequest, NativeCalendarItem } from "../desktop/types";

// 使用真实生成 Wails ABI，仅替换 ByID 传输。原编号、审阅、回执均为合成。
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
const id = (n: string, c: string) => "item_" + n + "_" + c.repeat(22);
const recordID = id("1", "a"), replacementID = id("2", "b"), otherID = id("3", "c");
const reviewed = "2027-01-03T01:00:00.123456789Z", until = "2027-01-03T01:05:00.123456789Z";
const q: NativeCalendarRescheduleRequest = {
  base_digest: sha("1"), record_id: recordID, identity_digest: sha("2"),
  start_at: "2027-01-03T12:00:00.123456789+08:00", end_at: "2027-01-03T13:00:00.123456790+08:00",
};
const record: NativeCalendarItem = {
  id: recordID, identity_digest: q.identity_digest, text: "合成社区旧书义卖", created_at: "2027-01-03T00:00:00Z",
  start_at: "2027-01-03T02:00:00Z", end_at: "2027-01-03T03:00:00Z",
  state: "open", displayable: true, can_cancel: true, conflicts: [otherID],
};
const candidate: NativeCalendarItem = {
  ...record, id: replacementID, identity_digest: sha("3"), created_at: reviewed,
  start_at: "2027-01-03T04:00:00.123456789Z", end_at: "2027-01-03T05:00:00.12345679Z", conflicts: [],
};
const proof = { replacement_id: replacementID, reviewed_at: reviewed, valid_until: until, review_digest: sha("4") };
const confirm: NativeCalendarRescheduleConfirmRequest = { ...q, ...proof, allow_local_calendar: true };
const pair = { record_id: recordID, replacement_id: replacementID };
const preview = { ...pair, base_digest: q.base_digest, status: "reviewable", ...proof, record, candidate };
const cancelled: NativeCalendarItem = { ...record, state: "cancelled", can_cancel: false, conflicts: [], cancelled_at: "2027-01-03T01:01:00.123456789Z" };
const unknown = { action: "reschedule", ...pair, base_digest: q.base_digest, review_digest: confirm.review_digest, status: "unconfirmed" };
const applied = { ...unknown, status: "applied", new_digest: sha("5"), record: cancelled, replacement: candidate };
const checked = { ...pair, status: "checked", base_digest: applied.new_digest };
const availableID = 3700689082, previewID = 1210816339, confirmID = 297838383, readID = 3052777753;
function reply(value: unknown) { byID.mockResolvedValueOnce(true); byID.mockResolvedValueOnce(value); }

describe("本机日程双记录原子改期的原生桥", () => {
  beforeEach(() => { resetHost(); vi.resetModules(); byID.mockReset(); byID.mockRejectedValue(new Error("意外 RPC")); });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("明确原记录与纳秒时区，预览、一次确认、手动双编号冷读，绝不拆成旧新增/取消", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativePersonalCalendarRescheduleAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);
    expect(await desktop.personalCalendarRescheduleAvailable()).toBe(true);
    reply(preview); expect(await desktop.previewPersonalCalendarRescheduleNative(q)).toEqual(preview);
    reply(applied); expect(await desktop.confirmPersonalCalendarRescheduleNative(confirm)).toEqual(applied);
    const actual = { ...checked, record: cancelled, replacement: candidate };
    reply(actual); expect(await desktop.readPersonalCalendarRescheduleStatusNative(pair)).toEqual(actual);
    expect(byID.mock.calls).toEqual([[availableID], [availableID], [previewID, q], [availableID], [confirmID, confirm],
      [availableID], [readID, pair]]);
  });

  it.each(["http", "demo", "cached"])("%s 拒绝原生改期，不回退普通新增、取消、历史或演示", async mode => {
    if (mode === "cached") native();
    const fake = {
      NativePersonalCalendarRescheduleAvailable: vi.fn(), PreviewPersonalCalendarRescheduleNative: vi.fn(), ConfirmPersonalCalendarRescheduleNative: vi.fn(),
      ReadPersonalCalendarRescheduleStatusNative: vi.fn(), ListPersonalCalendarNative: vi.fn(), ConfirmPersonalCalendarAddNative: vi.fn(),
      ConfirmPersonalCalendarCancelNative: vi.fn(),
    };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativePersonalCalendarRescheduleAvailable()).toBe(false);
    expect(await desktop.personalCalendarRescheduleAvailable()).toBe(false);
    await expect(desktop.previewPersonalCalendarRescheduleNative(q)).rejects.toThrow();
    await expect(desktop.confirmPersonalCalendarRescheduleNative(confirm)).rejects.toThrow();
    await expect(desktop.readPersonalCalendarRescheduleStatusNative(pair)).rejects.toThrow();
    await expect(Bindings.PreviewPersonalCalendarRescheduleNative(q)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("预览仅原5字段；拒绝原身份缺失/额外文本或授权、无效相对与局部时间", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const call = desktop.previewPersonalCalendarRescheduleNative as (...args: unknown[]) => Promise<unknown>;
    const direct = Bindings.PreviewPersonalCalendarRescheduleNative as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    await expect(call()).rejects.toThrow(); await expect(direct(q, undefined)).rejects.toThrow();
    for (const value of [
      null, [], Object.create(q), Object.defineProperty({ ...q }, "identity_digest", { get: access }),
      { ...q, [Symbol("hidden")]: true }, { ...q, text: record.text }, { ...q, role: "organizer" },
      { ...q, workspace: "/tmp/synthetic" }, { ...q, identity_digest: sha("0") }, { ...q, identity_digest: q.base_digest },
      { ...q, record_id: "item_bad" }, { ...q, start_at: "2027-01-03T12:00:00" },
      { ...q, start_at: "2027-01-03T12:00:00-00:00" }, { ...q, start_at: "2027-02-30T00:00:00Z" },
      { ...q, start_at: "2027-01-03T12:00:00+24:00" }, { ...q, end_at: q.start_at },
      { ...q, end_at: "2027-01-03T04:00:00.123456788Z" }, { ...q, allow_local_calendar: true },
    ]) await expect(call(value)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled(); expect(byID).not.toHaveBeenCalled();
  });

  it("预览严格原开放身份与独立新候选；拒绝错号/重文案/旧原重叠/未授权状态和纳秒偏差", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    for (const value of [
      null, {}, Object.create(preview), Object.defineProperty({ ...preview }, "candidate", { get: access }),
      { ...preview, record_id: otherID }, { ...preview, replacement_id: recordID }, { ...preview, status: "existing" },
      { ...preview, base_digest: sha("0") }, { ...preview, review_digest: q.identity_digest }, { ...preview, valid_until: "2027-01-03T01:05:00.123456788Z" },
      { ...preview, record: { ...record, identity_digest: undefined } }, { ...preview, record: { ...record, identity_digest: sha("9") } },
      { ...preview, record: cancelled }, { ...preview, record: { ...record, can_cancel: false } },
      { ...preview, record: { ...record, displayable: false } }, { ...preview, candidate: { ...candidate, id: otherID } },
      { ...preview, candidate: { ...candidate, identity_digest: record.identity_digest } },
      { ...preview, candidate: { ...candidate, created_at: "2027-01-03T01:00:00.123456788Z" } },
      { ...preview, candidate: { ...candidate, text: "错正文" } }, { ...preview, candidate: { ...candidate, can_cancel: false } },
      { ...preview, candidate: { ...candidate, start_at: "2027-01-03T04:00:00.123456788Z" } },
      { ...preview, candidate: { ...candidate, conflicts: [recordID] } },
      { ...preview, record: { ...record, start_at: candidate.start_at, end_at: candidate.end_at } }, { ...preview, link: "arbitrary" },
    ]) {
      reply(value); await expect(desktop.previewPersonalCalendarRescheduleNative(q)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === previewID)).toBe(true);
  });

  it("确认仅原10字段，两个独立ID、绑定原证明和精确UTC5分钟，未明确同意拒绝", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const call = desktop.confirmPersonalCalendarRescheduleNative as (...args: unknown[]) => Promise<unknown>;
    for (const value of [
      q, null, { ...confirm, replacement_id: recordID }, { ...confirm, allow_local_calendar: false },
      { ...confirm, allow_local_calendar: "true" }, { ...confirm, review_digest: q.base_digest },
      { ...confirm, reviewed_at: "2027-01-03T01:00:00.123456789+00:00" },
      { ...confirm, valid_until: "2027-01-03T01:05:00.12345679Z" }, { ...confirm, identity_digest: sha("0") },
      { ...confirm, replacement: candidate }, { ...confirm, text: record.text },
    ]) await expect(call(value)).rejects.toThrow();
    await expect(call(confirm, undefined)).rejects.toThrow(); expect(byID).not.toHaveBeenCalled();
  });

  it("真正 applied 必须原记录已取消且新原号开放；不接受单边/错误身份/时间或虚构未知结果", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    for (const value of [
      { ...unknown, new_digest: applied.new_digest }, { ...unknown, record: cancelled }, { ...applied, replacement: undefined },
      { ...applied, record: undefined }, { ...applied, action: "add" }, { ...applied, replacement_id: otherID },
      { ...applied, review_digest: sha("9") }, { ...applied, new_digest: q.base_digest }, { ...applied, record },
      { ...applied, record: { ...cancelled, identity_digest: sha("9") } },
      { ...applied, record: { ...cancelled, cancelled_at: until } },
      { ...applied, record: { ...cancelled, cancelled_at: "2027-01-03T01:00:00.123456788Z" } },
      { ...applied, replacement: { ...candidate, conflicts: [recordID] } },
      { ...applied, replacement: { ...candidate, text: "错正文" } },
      { ...applied, replacement: { ...candidate, id: otherID } },
      { ...applied, replacement: { ...candidate, end_at: "2027-01-03T05:00:00.123456789Z" } },
    ]) {
      reply(value); await expect(desktop.confirmPersonalCalendarRescheduleNative(confirm)).rejects.toThrow();
    }
    reply(unknown); expect(await desktop.confirmPersonalCalendarRescheduleNative(confirm)).toEqual(unknown);
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === confirmID)).toBe(true);
  });

  it("同快照冷读允许原两项各自存在/缺失/未知甚至互不相关；不归因改期、自动重试或写入", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const unrelated = { ...candidate, text: "无关其他日程", created_at: record.created_at };
    const overlapNext = { ...unrelated, start_at: record.start_at, end_at: record.end_at, conflicts: [recordID] };
    const overlapRecord = { ...record, conflicts: [replacementID, otherID] };
    for (const value of [
      { ...pair, status: "unconfirmed" }, checked, { ...checked, record }, { ...checked, replacement: unrelated },
      { ...checked, record: cancelled, replacement: candidate }, { ...checked, record, replacement: unrelated },
      { ...checked, record: overlapRecord, replacement: overlapNext },
    ]) {
      reply(value); expect(await desktop.readPersonalCalendarRescheduleStatusNative(pair)).toEqual(value);
    }
    const get = vi.fn();
    for (const value of [
      { ...pair, status: "unconfirmed", base_digest: checked.base_digest }, { ...checked, status: "applied" },
      { ...checked, base_digest: sha("0") }, { ...checked, replacement_id: otherID }, { ...checked, record: null },
      { ...checked, record: candidate }, { ...checked, replacement: record },
      { ...checked, record: { ...record, identity_digest: sha("0") } }, { ...checked, record: overlapRecord },
      { ...checked, record, replacement: overlapNext }, { ...checked, attribution: true },
      Object.defineProperty({ ...checked }, "record", { get }),
    ]) {
      reply(value); await expect(desktop.readPersonalCalendarRescheduleStatusNative(pair)).rejects.toThrow();
    }
    expect(get).not.toHaveBeenCalled();
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === readID)).toBe(true);
  });

  it("冷读两个原编号不可重复、不可额外输入或借旧单编号入口", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const read = desktop.readPersonalCalendarRescheduleStatusNative as (...args: unknown[]) => Promise<unknown>;
    for (const value of [recordID, { record_id: recordID }, { ...pair, replacement_id: recordID }, { ...pair, record_id: "item_bad" },
      { ...pair, allow_local_calendar: true }, { ...pair, base_digest: q.base_digest }, Object.create(pair)])
      await expect(read(value)).rejects.toThrow();
    await expect(read(pair, undefined)).rejects.toThrow(); expect(byID).not.toHaveBeenCalled();
  });

  it("能力失败/确认丢失不自动拆成新旧操作；等待期间固定原请求、宿主变化不发送", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false); expect(await desktop.personalCalendarRescheduleAvailable()).toBe(false);
    byID.mockResolvedValueOnce("true"); await expect(desktop.personalCalendarRescheduleAvailable()).rejects.toThrow();
    byID.mockResolvedValueOnce(false); await expect(desktop.confirmPersonalCalendarRescheduleNative(confirm)).rejects.toThrow();
    expect(byID.mock.calls).toEqual([[availableID], [availableID], [availableID]]);
    byID.mockResolvedValueOnce(true); byID.mockRejectedValueOnce(new Error("回执连接丢失"));
    await expect(desktop.confirmPersonalCalendarRescheduleNative(confirm)).rejects.toThrow("回执连接丢失");
    expect(byID.mock.calls.slice(3)).toEqual([[availableID], [confirmID, confirm]]);
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    byID.mockResolvedValueOnce(applied);
    const mutable = { ...confirm }, pending = desktop.confirmPersonalCalendarRescheduleNative(mutable);
    mutable.replacement_id = otherID; resolve(true); expect(await pending).toEqual(applied);
    expect(byID.mock.calls[byID.mock.calls.length - 1]).toEqual([confirmID, confirm]);
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const stale = desktop.previewPersonalCalendarRescheduleNative(q); delete host.__YIFOLD_HOST__; resolve(true);
    await expect(stale).rejects.toThrow(); expect(byID).toHaveBeenCalledTimes(8);
  });

  it.each(["Health", "ListPersonalCalendarNative", "NativePersonalCalendarRescheduleAvailable", "PreviewPersonalCalendarRescheduleNative", "ConfirmPersonalCalendarRescheduleNative", "ReadPersonalCalendarRescheduleStatusNative"])("旧绑定缺少 %s 即关闭新入口，旧普通接口不猜测", async missing => {
    native();
    vi.doMock(servicePath, async () => ({ ...(await vi.importActual<Record<string, unknown>>(servicePath)), [missing]: undefined }));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativePersonalCalendarRescheduleAvailable()).toBe(false);
    expect(await desktop.personalCalendarRescheduleAvailable()).toBe(false);
    await expect(desktop.previewPersonalCalendarRescheduleNative(q)).rejects.toThrow();
    await expect(desktop.confirmPersonalCalendarRescheduleNative(confirm)).rejects.toThrow();
    await expect(desktop.readPersonalCalendarRescheduleStatusNative(pair)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
