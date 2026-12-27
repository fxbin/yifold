import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 实际生成 Wails 方法，仅替换宿主传输；合成历史不代表实验结果或真实采用记录。
const byID = vi.hoisted(() => vi.fn<(...args: unknown[]) => Promise<unknown>>());
vi.mock("@wailsio/runtime", () => ({ Call: { ByID: byID }, CancellablePromise: Promise }));
const host = window as unknown as {
  __YIFOLD_HOST__?: string; __YIFOLD_BRIDGE__?: unknown; __YIFOLD_FORCE_DEMO__?: boolean;
  _wails?: unknown; wails?: unknown;
};
const servicePath = "../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
function resetHost() {
  delete host.__YIFOLD_HOST__;
  delete host.__YIFOLD_BRIDGE__;
  delete host.__YIFOLD_FORCE_DEMO__;
  delete host._wails;
  delete host.wails;
  window.history.replaceState({}, "", "/");
}
const native = () => { host.__YIFOLD_HOST__ = "wails"; };
const sha = (c: string) => "sha256:" + c.repeat(64);
const id = (n: number, c: string) => "task_" + n + "_" + c.repeat(22);
const study = (n: number) => "study_" + n.toString(16).padStart(64, "0");
const q = { workspace: "/private/tmp/synthetic discovery workspace" };
const entries = [
  { study_id: study(1), task_id: id(1, "a"), pick: 1, choice_revision: 0, report_digest: sha("1"), title: "合成社区访谈", task_revision: 1, task_state: "active" },
  { study_id: study(2), task_id: id(2, "b"), pick: 2, choice_revision: 2, report_digest: sha("2"), title: "合成小组访谈 👩‍💻", task_revision: 5, task_state: "completed" },
];
const complete = { ...q, workspace_hash: sha("a"), coverage: "complete", entries, gaps: [] };
const partial = { ...complete, coverage: "partial", entries: [entries[0]], gaps: ["invalid_receipt", "study_limit"] };
const unavailable = { ...complete, coverage: "unavailable", entries: [], gaps: ["root_unavailable"] };
const availableID = 2851553650, historyID = 1942425543;
function reply(value: unknown) {
  byID.mockResolvedValueOnce(true);
  byID.mockResolvedValueOnce(value);
}

describe("原生已采用实验的本机原工作区有界历史桥", () => {
  beforeEach(() => {
    resetHost();
    vi.resetModules();
    byID.mockReset();
    byID.mockRejectedValue(new Error("意外 RPC"));
  });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("明确查询才调用实际生成ABI，原历史选择0/2合法，覆盖及任务状态不代表结果", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeDiscoveryAdoptionHistoryAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);
    expect(await desktop.discoveryAdoptionHistoryAvailable()).toBe(true);
    for (const value of [complete, partial, unavailable, { ...complete, entries: [] }]) {
      reply(value);
      expect(await desktop.listDiscoveryAdoptionHistoryNative(q)).toEqual(value);
    }
    expect(byID.mock.calls).toEqual([[availableID], ...Array.from({ length: 4 }, () => [[availableID], [historyID, q]]).flat()]);
  });

  it("接受Windows规范原工作区及12项合法边界，所有四类任务状态", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const windows = { workspace: "C:\\YiFold\\Synthetic Workspace" };
    const states = ["active", "paused", "cancelled", "completed"];
    const maximum = {
      ...complete, workspace: windows.workspace, entries: Array.from({ length: 12 }, (_, i) => ({
        study_id: study(i + 1), task_id: id(i + 1, "a"), pick: i % 2 + 1, choice_revision: 2 * i,
        report_digest: sha("b"), title: "a".repeat(1024), task_revision: Number.MAX_SAFE_INTEGER, task_state: states[i % states.length],
      })),
    };
    reply(maximum);
    expect(await desktop.listDiscoveryAdoptionHistoryNative(windows)).toEqual(maximum);
    expect(byID.mock.calls).toEqual([[availableID], [historyID, windows]]);
  });

  it.each(["http", "demo", "cached"])("%s 禁止本机采用历史，不回退旧报告、复盘或新任务", async mode => {
    if (mode === "cached") native();
    const fake = {
      NativeDiscoveryAdoptionHistoryAvailable: vi.fn(), ListDiscoveryAdoptionHistoryNative: vi.fn(),
      ReadDiscoveryAdoptionStatusNative: vi.fn(), ReadDiscoveryOutcomeNative: vi.fn(), ConfirmDiscoveryAdoptionNative: vi.fn(),
      ListTasks: vi.fn(),
    };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativeDiscoveryAdoptionHistoryAvailable()).toBe(false);
    expect(await desktop.discoveryAdoptionHistoryAvailable()).toBe(false);
    await expect(desktop.listDiscoveryAdoptionHistoryNative(q)).rejects.toThrow();
    await expect(Bindings.ListDiscoveryAdoptionHistoryNative(q)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("严格原workspace单字段、不接受目录遍历、别名、配置或其他权限", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const call = desktop.listDiscoveryAdoptionHistoryNative as (...args: unknown[]) => Promise<unknown>;
    const direct = Bindings.ListDiscoveryAdoptionHistoryNative as (...args: unknown[]) => Promise<unknown>;
    const availability = Bindings.NativeDiscoveryAdoptionHistoryAvailable as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    await expect(call()).rejects.toThrow();
    await expect(direct(q, undefined)).rejects.toThrow();
    await expect(availability(undefined)).rejects.toThrow();
    for (const value of [
      null, [], Object.create(q), Object.defineProperty({ ...q }, "workspace", { get: access }),
      { ...q, [Symbol("hidden")]: true }, { workspace: "." }, { workspace: "/" }, { workspace: "/dev/test" },
      { workspace: "/tmp/../other" }, { workspace: "/tmp//other" }, { workspace: "/tmp/other/" },
      { workspace: " /tmp/other" }, { workspace: "//server/share" }, { workspace: "C:\\" },
      { workspace: "C:/YiFold" }, { workspace: "C:\\YiFold\\..\\other" },
      { workspace: "C:\\YiFold\\\\other" }, { workspace: "/tmp/\u202eother" },
      { ...q, state_dir: "/tmp/elsewhere" }, { ...q, env: "other" }, { ...q, cursor: "other" },
      { ...q, task_id: entries[0].task_id }, { ...q, allow_model_send: true },
    ]) await expect(call(value)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled();
    expect(byID).not.toHaveBeenCalled();
  });

  it("覆盖口径、有限条数、唯一顺序、固定缺口，不返回任意报告正文或状态", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    for (const value of [
      null, {}, Object.create(complete), Object.defineProperty({ ...complete }, "entries", { get: access }),
      { ...complete, workspace: "/tmp/other" }, { ...complete, workspace_hash: sha("0") },
      { ...complete, workspace_hash: "a".repeat(64) }, { ...complete, coverage: "unknown" },
      { ...complete, entries: null }, { ...complete, gaps: null }, { ...complete, gaps: ["root_limit"] },
      { ...partial, gaps: [] }, { ...partial, gaps: ["unknown"] },
      { ...partial, gaps: ["study_limit", "invalid_receipt"] }, { ...partial, gaps: ["root_limit", "root_limit"] },
      { ...unavailable, entries }, { ...unavailable, gaps: [] },
      { ...complete, entries: [entries[1], entries[0]] }, { ...complete, entries: [entries[0], entries[0]] },
      { ...complete, entries: Array.from({ length: 13 }, (_, i) => ({ ...entries[0], study_id: study(i + 1) })) },
      { ...complete, report: "private" }, { ...complete, entries: [{ ...entries[0], source: "private" }] },
    ]) {
      reply(value);
      await expect(desktop.listDiscoveryAdoptionHistoryNative(q)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === historyID)).toBe(true);
  });

  it("每项严格8字段、原Study与Task安全身份、已采用偶数修订、标题与实际Task状态", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    const item = entries[0];
    for (const candidate of [
      null, {}, Object.create(item), Object.defineProperty({ ...item }, "title", { get: access }),
      { ...item, study_id: "study_" + "0".repeat(64) }, { ...item, study_id: "study_bad" },
      { ...item, task_id: "task_bad" }, { ...item, pick: 0 }, { ...item, pick: 3 }, { ...item, pick: "1" },
      { ...item, choice_revision: -1 }, { ...item, choice_revision: 1 }, { ...item, choice_revision: 1.5 },
      { ...item, choice_revision: Number.MAX_SAFE_INTEGER + 1 }, { ...item, report_digest: sha("0") },
      { ...item, task_revision: 0 }, { ...item, task_revision: Number.MAX_SAFE_INTEGER + 1 },
      { ...item, task_state: "running" }, { ...item, task_state: "successful" },
      { ...item, title: "" }, { ...item, title: " padded " }, { ...item, title: "字".repeat(342) },
      { ...item, title: "unsafe\nline" }, { ...item, title: "unsafe\u202e" },
      { ...item, title: "Bearer " + "z".repeat(16) }, { ...item, title: "sk-" + "x".repeat(16) },
      { ...item, title: "API_KEY=synthetic" }, { ...item, title: 'token: "synthetic-value"' },
      { ...item, title: String.fromCharCode(0xd800) }, { ...item, outcome: "accepted" }, { ...item, workspace: q.workspace },
    ]) {
      reply({ ...complete, entries: [candidate] });
      await expect(desktop.listDiscoveryAdoptionHistoryNative(q)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
  });

  it("能力错误不查询历史；传输丢失不自动重试或调用旧报告接口", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false);
    expect(await desktop.discoveryAdoptionHistoryAvailable()).toBe(false);
    byID.mockResolvedValueOnce("true");
    await expect(desktop.discoveryAdoptionHistoryAvailable()).rejects.toThrow();
    byID.mockResolvedValueOnce(false);
    await expect(desktop.listDiscoveryAdoptionHistoryNative(q)).rejects.toThrow();
    expect(byID.mock.calls).toEqual(Array.from({ length: 3 }, () => [availableID]));
    byID.mockResolvedValueOnce(true);
    byID.mockRejectedValueOnce(new Error("连接丢失"));
    await expect(desktop.listDiscoveryAdoptionHistoryNative(q)).rejects.toThrow("连接丢失");
    expect(byID.mock.calls.slice(3)).toEqual([[availableID], [historyID, q]]);
  });

  it("等待能力探测固定原工作区，宿主切换拒绝发起", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    byID.mockResolvedValueOnce(complete);
    const changed = { ...q };
    const pending = desktop.listDiscoveryAdoptionHistoryNative(changed);
    changed.workspace = "/private/tmp/other";
    resolve(true);
    expect(await pending).toEqual(complete);
    expect(byID.mock.calls[1]).toEqual([historyID, q]);
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const stale = desktop.listDiscoveryAdoptionHistoryNative(q);
    delete host.__YIFOLD_HOST__;
    resolve(true);
    await expect(stale).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(3);
  });

  it.each(["Health", "NativeDiscoveryAdoptionHistoryAvailable", "ListDiscoveryAdoptionHistoryNative"])("旧绑定缺少 %s 即关闭入口", async missing => {
    native();
    vi.doMock(servicePath, async () => ({
      ...(await vi.importActual<Record<string, unknown>>(servicePath)), [missing]: undefined,
    }));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeDiscoveryAdoptionHistoryAvailable()).toBe(false);
    expect(await desktop.discoveryAdoptionHistoryAvailable()).toBe(false);
    await expect(desktop.listDiscoveryAdoptionHistoryNative(q)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
