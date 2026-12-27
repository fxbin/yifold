import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 真实生成 Wails 方法，仅替换宿主传输；合成回执不证明实际 Git 或程序验收。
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
const id = (p: string, n: number, c: string) => p + "_" + n + "_" + c.repeat(22);
const base = {
  workspace: "/private/tmp/synthetic delivery", workspace_hash: sha("1"),
  task_id: id("task", 123, "a"), task_revision: 7, workflow_id: "wf_reviewed_limit_" + "b".repeat(64),
  sequence: 15, head: "a".repeat(40),
};
const companions = [
  { name: "alpha-helper", package_digest: sha("a"), package_files: 1 as const, package_bytes: 301, enabled: true },
  { name: "beta-helper", package_digest: sha("b"), package_files: 1 as const, package_bytes: 402, enabled: false },
];
const q = { ...base, companions };
const original = {
  head: q.head, tree: "b".repeat(40), parent: "c".repeat(40), workspace_observation: sha("2"),
  files: 3, bytes: 64, task_id: q.task_id, task_revision: q.task_revision,
  workflow_id: q.workflow_id, sequence: q.sequence, phase: "waiting_human",
  workspace_hash: q.workspace_hash, config_fingerprint: sha("3"), reviewed_plan_digest: sha("4"),
  definition_sha256: sha("5"), worker_run_id: id("run", 125, "c"), program_run_id: id("run", 126, "d"),
  review_run_id: id("run", 127, "e"), program_evidence_sha256: sha("6"),
  review_evidence_sha256: sha("7"), verification_digest: sha("8"),
};
const receipt = { ...original, projection: "reviewed_manual_skills_v2", managed_skill_count: 3, managed_skill_set_digest: sha("9") };
const v1 = { ...original, projection: "reviewed_manual_skill_v1" };
const availableID = 2488906726, checkID = 2009962625, oldAvailableID = 3016051631, oldCheckID = 4226657148;
function reply(value: unknown) {
  byID.mockResolvedValueOnce(true);
  byID.mockResolvedValueOnce(value);
}

describe("明确伴随受管技能的原本地交付候选核对桥", () => {
  beforeEach(() => {
    resetHost();
    vi.resetModules();
    byID.mockReset();
    byID.mockRejectedValue(new Error("意外 RPC"));
  });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("实际生成独立能力与核对ABI，保留精确排序、启用值、原任务和新集合回执", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeTaskDeliveryManagedSkillsAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);
    expect(await desktop.taskDeliveryManagedSkillsAvailable()).toBe(true);
    reply(receipt);
    expect(await desktop.checkTaskDeliveryManagedSkillsNative(q)).toEqual(receipt);
    expect(byID.mock.calls).toEqual([[availableID], [availableID], [checkID, q]]);
    const maximum = { ...base, companions: Array.from({ length: 7 }, (_, i) => ({
      name: "helper-" + (i + 1), package_digest: sha(String(i + 1)), package_files: 1 as const, package_bytes: 65536, enabled: false,
    })) };
    const maxReceipt = { ...receipt, managed_skill_count: 8 };
    reply(maxReceipt);
    expect(await desktop.checkTaskDeliveryManagedSkillsNative(maximum)).toEqual(maxReceipt);
    expect(byID.mock.calls.slice(3)).toEqual([[availableID], [checkID, maximum]]);
  });

  it("旧七字段核对仍只认旧回执，v2不会回退或进入v1", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    reply(v1);
    expect(await desktop.checkTaskDeliveryNative(base)).toEqual(v1);
    reply(receipt);
    await expect(desktop.checkTaskDeliveryNative(base)).rejects.toThrow();
    reply(v1);
    await expect(desktop.checkTaskDeliveryManagedSkillsNative(q)).rejects.toThrow();
    expect(byID.mock.calls).toEqual([
      [oldAvailableID], [oldCheckID, base], [oldAvailableID], [oldCheckID, base], [availableID], [checkID, q],
    ]);
  });

  it.each(["http", "demo", "cached"])("%s 禁止本机集合核对，不走旧路径或其它服务", async mode => {
    if (mode === "cached") native();
    const fake = {
      NativeTaskDeliveryManagedSkillsAvailable: vi.fn(), CheckTaskDeliveryManagedSkillsNative: vi.fn(),
      NativeTaskDeliveryCheckAvailable: vi.fn(), CheckTaskDeliveryNative: vi.fn(),
      ListSkills: vi.fn(), InstallSkill: vi.fn(), SetSkillEnabled: vi.fn(),
    };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativeTaskDeliveryManagedSkillsAvailable()).toBe(false);
    expect(await desktop.taskDeliveryManagedSkillsAvailable()).toBe(false);
    await expect(desktop.checkTaskDeliveryManagedSkillsNative(q)).rejects.toThrow();
    await expect(Bindings.CheckTaskDeliveryManagedSkillsNative(q)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("严格八字段、伴随包嵌套自有数据/排序/数量/身份/显式布尔，不接受路径或其它权限", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const call = desktop.checkTaskDeliveryManagedSkillsNative as (...args: unknown[]) => Promise<unknown>;
    const direct = Bindings.CheckTaskDeliveryManagedSkillsNative as (...args: unknown[]) => Promise<unknown>;
    const availability = Bindings.NativeTaskDeliveryManagedSkillsAvailable as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    const arrayAccessor = [...companions];
    Object.defineProperty(arrayAccessor, "0", { get: access, enumerable: true });
    await expect(call()).rejects.toThrow();
    await expect(direct(q, undefined)).rejects.toThrow();
    await expect(availability(undefined)).rejects.toThrow();
    for (const value of [
      null, [], Object.create(q), Object.defineProperty({ ...q }, "companions", { get: access }),
      { ...q, [Symbol("hidden")]: true }, base, { ...q, workspace: "." }, { ...q, workspace_hash: sha("0") },
      { ...q, workflow_id: id("wf", 1, "a") }, { ...q, workflow_id: "wf_reviewed_limit_" + "0".repeat(64) },
      { ...q, task_revision: 0 }, { ...q, head: sha("a") }, { ...q, sequence: Number.MAX_SAFE_INTEGER + 1 },
      { ...q, state_dir: "/tmp/elsewhere" }, { ...q, selected_skill: companions[0] },
      { ...q, allow_install: true }, { ...q, omitted_tracked_files: 0 }, { ...q, base: "b".repeat(40) },
      { ...q, companions: [] }, { ...q, companions: arrayAccessor },
      { ...q, companions: Array.from({ length: 8 }, (_, i) => ({ ...companions[0], name: "helper-" + i })) },
      { ...q, companions: [companions[1], companions[0]] }, { ...q, companions: [companions[0], companions[0]] },
      { ...q, companions: [Object.create(companions[0])] },
      { ...q, companions: [Object.defineProperty({ ...companions[0] }, "enabled", { get: access })] },
      { ...q, companions: [{ ...companions[0], name: "../other" }] },
      { ...q, companions: [{ ...companions[0], name: "a".repeat(65) }] },
      { ...q, companions: [{ ...companions[0], name: "prefix-sk-" + "a".repeat(16) }] },
      { ...q, companions: [{ ...companions[0], name: "bad--skill" }] },
      { ...q, companions: [{ ...companions[0], package_digest: sha("0") }] },
      { ...q, companions: [{ ...companions[0], package_digest: "a".repeat(64) }] },
      { ...q, companions: [{ ...companions[0], package_files: 2 }] },
      { ...q, companions: [{ ...companions[0], package_bytes: 0 }] },
      { ...q, companions: [{ ...companions[0], package_bytes: 65537 }] },
      { ...q, companions: [{ ...companions[0], enabled: undefined }] },
      { ...q, companions: [{ ...companions[0], enabled: 0 }] },
      { ...q, companions: [{ ...companions[0], path: "/tmp/other" }] },
    ]) await expect(call(value)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled();
    expect(byID).not.toHaveBeenCalled();
  });

  it("原三Run、原候选/序号、精确v2摘要与集合数量，同时拒绝任何跟踪文件省略及额外状态", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    for (const value of [
      null, {}, Object.create(receipt), Object.defineProperty({ ...receipt }, "managed_skill_count", { get: access }),
      original, v1, { ...receipt, task_id: id("task", 999, "z") },
      { ...receipt, workflow_id: "wf_reviewed_limit_" + "f".repeat(64) }, { ...receipt, task_revision: 8 },
      { ...receipt, sequence: 16 }, { ...receipt, head: receipt.tree }, { ...receipt, workspace_hash: sha("9") },
      { ...receipt, worker_run_id: receipt.review_run_id }, { ...receipt, program_run_id: "bad" },
      { ...receipt, tree: receipt.parent }, { ...receipt, verification_digest: "bad" },
      { ...receipt, phase: "completed" }, { ...receipt, phase: "running" }, { ...receipt, reviewed_plan_digest: "" },
      { ...receipt, projection: "reviewed_manual_skill_v1" }, { ...receipt, projection: "protected-absent-v1" },
      { ...receipt, managed_skill_count: 2 }, { ...receipt, managed_skill_count: 4 }, { ...receipt, managed_skill_count: "3" },
      { ...receipt, managed_skill_set_digest: "a".repeat(64) }, { ...receipt, managed_skill_set_digest: sha("0") },
      { ...receipt, omitted_tracked_files: 0 }, { ...receipt, omitted_tracked_files: 1 },
      { ...receipt, rework_attempts_used: 0 }, { ...receipt, accepted: true }, { ...receipt, remote_url: "local" },
      { ...receipt, companions },
    ]) {
      reply(value);
      await expect(desktop.checkTaskDeliveryManagedSkillsNative(q)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === checkID)).toBe(true);
  });

  it("能力错误、传输丢失不自动再读或回退旧候选", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false);
    expect(await desktop.taskDeliveryManagedSkillsAvailable()).toBe(false);
    byID.mockResolvedValueOnce("true");
    await expect(desktop.taskDeliveryManagedSkillsAvailable()).rejects.toThrow();
    byID.mockResolvedValueOnce(false);
    await expect(desktop.checkTaskDeliveryManagedSkillsNative(q)).rejects.toThrow();
    expect(byID.mock.calls).toEqual(Array.from({ length: 3 }, () => [availableID]));
    byID.mockResolvedValueOnce(true);
    byID.mockRejectedValueOnce(new Error("连接丢失"));
    await expect(desktop.checkTaskDeliveryManagedSkillsNative(q)).rejects.toThrow("连接丢失");
    expect(byID.mock.calls.slice(3)).toEqual([[availableID], [checkID, q]]);
  });

  it("同步冻结原对象和嵌套伴随集合，宿主切换不发起", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    byID.mockResolvedValueOnce(receipt);
    const changed = { ...q, companions: q.companions.map(item => ({ ...item })) };
    const pending = desktop.checkTaskDeliveryManagedSkillsNative(changed);
    changed.workspace = "/private/tmp/other";
    changed.companions[0].package_digest = sha("c");
    changed.companions[1].enabled = true;
    changed.companions.reverse();
    resolve(true);
    expect(await pending).toEqual(receipt);
    expect(byID.mock.calls[1]).toEqual([checkID, q]);
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const stale = desktop.checkTaskDeliveryManagedSkillsNative(q);
    delete host.__YIFOLD_HOST__;
    resolve(true);
    await expect(stale).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(3);
  });

  it.each(["Health", "NativeTaskDeliveryManagedSkillsAvailable", "CheckTaskDeliveryManagedSkillsNative"])("旧绑定缺少 %s 即关闭入口", async missing => {
    native();
    vi.doMock(servicePath, async () => ({
      ...(await vi.importActual<Record<string, unknown>>(servicePath)), [missing]: undefined,
    }));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeTaskDeliveryManagedSkillsAvailable()).toBe(false);
    expect(await desktop.taskDeliveryManagedSkillsAvailable()).toBe(false);
    await expect(desktop.checkTaskDeliveryManagedSkillsNative(q)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
