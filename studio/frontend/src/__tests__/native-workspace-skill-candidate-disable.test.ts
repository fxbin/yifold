import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 使用实际生成方法，仅替代宿主传输。合成回执不表示实际停用或终止任何 Run。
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
const identity = { workspace_hash: sha("a"), name: "synthetic-candidate", package_digest: sha("b") };
const counts = { package_files: 2, package_bytes: 4096 };
const read = { workspace: "/private/tmp/synthetic skill workspace", ...identity };
const disable = { ...read, ...counts, allow_disable: true } as const;
const ack = { ...identity, ...counts, status: "disabled" } as const;
const unknown = { ...identity, ...counts, status: "unconfirmed", error_code: "workspace_skill_candidate_disable_unconfirmed" } as const;
const enabled = { ...identity, ...counts, status: "present", enabled: true } as const;
const disabled = { ...enabled, enabled: false };
const availableID = 173543527, disableID = 3204241642, oldAvailableID = 4197751874, oldReadID = 456401003;
function reply(value: unknown) {
  byID.mockResolvedValueOnce(true);
  byID.mockResolvedValueOnce(value);
}

describe("原生明确停用原受审候选技能桥", () => {
  beforeEach(() => {
    resetHost();
    vi.resetModules();
    byID.mockReset();
    byID.mockRejectedValue(new Error("意外RPC"));
  });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("原目标冷读、明确另行停用、用户冷读独立操作，原ABI不变", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeWorkspaceSkillCandidateDisableAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);
    expect(await desktop.workspaceSkillCandidateDisableAvailable()).toBe(true);
    reply(enabled);
    expect(await desktop.readWorkspaceSkillCandidateInstallNative(read)).toEqual(enabled);
    reply(ack);
    expect(await desktop.disableWorkspaceSkillCandidateNative(disable)).toEqual(ack);
    expect(byID.mock.calls).toEqual([
      [availableID], [oldAvailableID], [oldReadID, read], [availableID], [disableID, disable],
    ]);
    reply(disabled);
    expect(await desktop.readWorkspaceSkillCandidateInstallNative(read)).toEqual(disabled);
    expect(byID.mock.calls.slice(5)).toEqual([[oldAvailableID], [oldReadID, read]]);
  });

  it.each(["http", "demo", "cached"])("%s 禁止专用停用及回退", async mode => {
    if (mode === "cached") native();
    const fake = {
      NativeWorkspaceSkillCandidateDisableAvailable: vi.fn(), DisableWorkspaceSkillCandidateNative: vi.fn(),
      ReadWorkspaceSkillCandidateInstallNative: vi.fn(), InstallWorkspaceSkillCandidateDisabledNative: vi.fn(),
      EnableWorkspaceSkillCandidateNative: vi.fn(), SetSkillEnabled: vi.fn(), RemoveSkill: vi.fn(),
      ListSkills: vi.fn(), StopRun: vi.fn(),
    };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativeWorkspaceSkillCandidateDisableAvailable()).toBe(false);
    expect(await desktop.workspaceSkillCandidateDisableAvailable()).toBe(false);
    await expect(desktop.disableWorkspaceSkillCandidateNative(disable)).rejects.toThrow();
    await expect(Bindings.DisableWorkspaceSkillCandidateNative(disable)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("严格原包身份规模及另行停用许可，不混同安装、启用、删除或取消 Run", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const call = desktop.disableWorkspaceSkillCandidateNative as (...args: unknown[]) => Promise<unknown>;
    const direct = Bindings.DisableWorkspaceSkillCandidateNative as (...args: unknown[]) => Promise<unknown>;
    const availability = Bindings.NativeWorkspaceSkillCandidateDisableAvailable as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    await expect(call()).rejects.toThrow();
    await expect(direct(disable, undefined)).rejects.toThrow();
    await expect(availability(undefined)).rejects.toThrow();
    for (const value of [
      null, [], Object.create(disable), Object.defineProperty({ ...disable }, "name", { get: access }),
      { ...disable, [Symbol("hidden")]: true }, { ...disable, workspace: "." },
      { ...disable, workspace: "/private/tmp/../other" }, { ...disable, workspace_hash: sha("0") },
      { ...disable, package_digest: "a".repeat(64) }, { ...disable, name: "../other" },
      { ...disable, name: "candidate-skill/other" }, { ...disable, name: "sk-" + "f".repeat(16) },
      { ...disable, package_files: 0 }, { ...disable, package_files: 513 }, { ...disable, package_files: 1.5 },
      { ...disable, package_bytes: 0 }, { ...disable, package_bytes: 8 * 1024 * 1024 + 1 },
      { ...disable, package_bytes: Number.MAX_SAFE_INTEGER + 1 }, { ...disable, allow_disable: false },
      { ...disable, allow_disable: 1 }, { ...read, ...counts, allow_install_disabled: true },
      { ...read, ...counts, allow_enable: true }, read,
      { ...disable, source: "/tmp/elsewhere" }, { ...disable, scope: "user" },
      { ...disable, allow_enable: true }, { ...disable, allow_install_disabled: true },
      { ...disable, allow_remove: true }, { ...disable, cancel_run: true },
      { ...disable, allow_model_send: true },
    ]) await expect(call(value)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled();
    expect(byID).not.toHaveBeenCalled();
  });

  it("回执匹配原包和规模；停用与未知分开，不自动冷读、重复或宣称Run已停止", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    for (const value of [
      null, {}, Object.create(ack), Object.defineProperty({ ...ack }, "package_digest", { get: access }),
      { ...ack, workspace_hash: sha("c") }, { ...ack, package_digest: sha("c") }, { ...ack, name: "other" },
      { ...ack, package_files: 3 }, { ...ack, package_bytes: 1 },
      { ...ack, status: "enabled" }, { ...ack, status: "installed_disabled" },
      { ...ack, enabled: false }, { ...ack, removed: true }, { ...ack, run_stopped: true },
      { ...ack, error_code: "workspace_skill_candidate_disable_unconfirmed" },
      { ...unknown, error_code: undefined }, { ...unknown, error_code: "raw-error" },
      { ...unknown, error_code: "workspace_skill_candidate_enable_unconfirmed" },
      { ...unknown, package_files: undefined }, { ...unknown, enabled: false },
    ]) {
      reply(value);
      await expect(desktop.disableWorkspaceSkillCandidateNative(disable)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
    reply(unknown);
    expect(await desktop.disableWorkspaceSkillCandidateNative(disable)).toEqual(unknown);
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === disableID)).toBe(true);
  });

  it("能力错误拒绝动作，传输异常无自动重试、启用或冷读", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false);
    expect(await desktop.workspaceSkillCandidateDisableAvailable()).toBe(false);
    byID.mockResolvedValueOnce("true");
    await expect(desktop.workspaceSkillCandidateDisableAvailable()).rejects.toThrow();
    byID.mockResolvedValueOnce(false);
    await expect(desktop.disableWorkspaceSkillCandidateNative(disable)).rejects.toThrow();
    expect(byID.mock.calls).toEqual(Array.from({ length: 3 }, () => [availableID]));
    byID.mockResolvedValueOnce(true);
    byID.mockRejectedValueOnce(new Error("连接丢失"));
    await expect(desktop.disableWorkspaceSkillCandidateNative(disable)).rejects.toThrow("连接丢失");
    expect(byID.mock.calls.slice(3)).toEqual([[availableID], [disableID, disable]]);
  });

  it("等待能力探测冻结原确认，宿主切换后不发起", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    byID.mockResolvedValueOnce(ack);
    const changed = { ...disable };
    const pending = desktop.disableWorkspaceSkillCandidateNative(changed);
    changed.workspace = "/private/tmp/other";
    changed.package_digest = sha("c");
    resolve(true);
    expect(await pending).toEqual(ack);
    expect(byID.mock.calls[1]).toEqual([disableID, disable]);
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const stale = desktop.disableWorkspaceSkillCandidateNative(disable);
    delete host.__YIFOLD_HOST__;
    resolve(true);
    await expect(stale).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(3);
  });

  it.each([
    "Health", "NativeWorkspaceSkillCandidateDisableAvailable",
    "DisableWorkspaceSkillCandidateNative", "ReadWorkspaceSkillCandidateInstallNative",
  ])("旧绑定缺少 %s 即关闭入口", async missing => {
    native();
    vi.doMock(servicePath, async () => ({
      ...(await vi.importActual<Record<string, unknown>>(servicePath)), [missing]: undefined,
    }));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeWorkspaceSkillCandidateDisableAvailable()).toBe(false);
    expect(await desktop.workspaceSkillCandidateDisableAvailable()).toBe(false);
    await expect(desktop.disableWorkspaceSkillCandidateNative(disable)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
