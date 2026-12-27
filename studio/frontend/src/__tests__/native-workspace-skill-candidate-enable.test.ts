import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 使用实际生成方法，仅替代宿主传输。合成回执不表示技能实际启用或执行。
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
const enable = { ...read, ...counts, allow_enable: true } as const;
const ack = { ...identity, ...counts, status: "enabled" } as const;
const unknown = { ...identity, ...counts, status: "unconfirmed", error_code: "workspace_skill_candidate_enable_unconfirmed" } as const;
const disabled = { ...identity, ...counts, status: "present", enabled: false } as const;
const enabled = { ...disabled, enabled: true };
const availableID = 1083191238, enableID = 3648029551, oldAvailableID = 4197751874, oldReadID = 456401003;
function reply(value: unknown) {
  byID.mockResolvedValueOnce(true);
  byID.mockResolvedValueOnce(value);
}

describe("原生明确启用原受审候选技能桥", () => {
  beforeEach(() => {
    resetHost();
    vi.resetModules();
    byID.mockReset();
    byID.mockRejectedValue(new Error("意外RPC"));
  });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("原目标冷读、明确另行启用、用户冷读分开完成，旧冷读 ABI 不变", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeWorkspaceSkillCandidateEnableAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);
    expect(await desktop.workspaceSkillCandidateEnableAvailable()).toBe(true);
    reply(disabled);
    expect(await desktop.readWorkspaceSkillCandidateInstallNative(read)).toEqual(disabled);
    reply(ack);
    expect(await desktop.enableWorkspaceSkillCandidateNative(enable)).toEqual(ack);
    expect(byID.mock.calls).toEqual([
      [availableID], [oldAvailableID], [oldReadID, read], [availableID], [enableID, enable],
    ]);
    reply(enabled);
    expect(await desktop.readWorkspaceSkillCandidateInstallNative(read)).toEqual(enabled);
    expect(byID.mock.calls.slice(5)).toEqual([[oldAvailableID], [oldReadID, read]]);
  });

  it.each(["http", "demo", "cached"])("%s 禁止专用启用及回退", async mode => {
    if (mode === "cached") native();
    const fake = {
      NativeWorkspaceSkillCandidateEnableAvailable: vi.fn(), EnableWorkspaceSkillCandidateNative: vi.fn(),
      ReadWorkspaceSkillCandidateInstallNative: vi.fn(), InstallWorkspaceSkillCandidateDisabledNative: vi.fn(),
      SetSkillEnabled: vi.fn(), ListSkills: vi.fn(),
    };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativeWorkspaceSkillCandidateEnableAvailable()).toBe(false);
    expect(await desktop.workspaceSkillCandidateEnableAvailable()).toBe(false);
    await expect(desktop.enableWorkspaceSkillCandidateNative(enable)).rejects.toThrow();
    await expect(Bindings.EnableWorkspaceSkillCandidateNative(enable)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("严格原包身份规模和另行许可，不接受停用安装许可、其他路径或任意授权", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const call = desktop.enableWorkspaceSkillCandidateNative as (...args: unknown[]) => Promise<unknown>;
    const direct = Bindings.EnableWorkspaceSkillCandidateNative as (...args: unknown[]) => Promise<unknown>;
    const availability = Bindings.NativeWorkspaceSkillCandidateEnableAvailable as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    await expect(call()).rejects.toThrow();
    await expect(direct(enable, undefined)).rejects.toThrow();
    await expect(availability(undefined)).rejects.toThrow();
    for (const value of [
      null, [], Object.create(enable), Object.defineProperty({ ...enable }, "name", { get: access }),
      { ...enable, [Symbol("hidden")]: true }, { ...enable, workspace: "." },
      { ...enable, workspace: "/private/tmp/../other" }, { ...enable, workspace_hash: sha("0") },
      { ...enable, package_digest: "a".repeat(64) }, { ...enable, name: "../other" },
      { ...enable, name: "candidate-skill/other" }, { ...enable, name: "sk-" + "f".repeat(16) },
      { ...enable, package_files: 0 }, { ...enable, package_files: 513 }, { ...enable, package_files: 1.5 },
      { ...enable, package_bytes: 0 }, { ...enable, package_bytes: 8 * 1024 * 1024 + 1 },
      { ...enable, package_bytes: Number.MAX_SAFE_INTEGER + 1 }, { ...enable, allow_enable: false },
      { ...enable, allow_enable: 1 }, { ...read, ...counts, allow_install_disabled: true }, read,
      { ...enable, source: "/tmp/elsewhere" }, { ...enable, scope: "user" },
      { ...enable, allow_install_disabled: true }, { ...enable, allow_model_send: true },
    ]) await expect(call(value)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled();
    expect(byID).not.toHaveBeenCalled();
  });

  it("回执只认原包原规模；成功与未知严格分隔，不自动冷读或重试", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    for (const value of [
      null, {}, Object.create(ack), Object.defineProperty({ ...ack }, "package_digest", { get: access }),
      { ...ack, workspace_hash: sha("c") }, { ...ack, package_digest: sha("c") }, { ...ack, name: "other" },
      { ...ack, package_files: 3 }, { ...ack, package_bytes: 1 },
      { ...ack, status: "installed_disabled" }, { ...ack, source: "/tmp/elsewhere" }, { ...ack, enabled: true },
      { ...ack, error_code: "workspace_skill_candidate_enable_unconfirmed" },
      { ...unknown, error_code: undefined }, { ...unknown, error_code: "raw-error" },
      { ...unknown, error_code: "workspace_skill_candidate_install_unconfirmed" },
      { ...unknown, package_files: undefined }, { ...unknown, enabled: true }, { ...unknown, executed: true },
    ]) {
      reply(value);
      await expect(desktop.enableWorkspaceSkillCandidateNative(enable)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
    reply(unknown);
    expect(await desktop.enableWorkspaceSkillCandidateNative(enable)).toEqual(unknown);
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === enableID)).toBe(true);
  });

  it("能力错误拒绝动作，传输异常不自动重试、安装或冷读", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false);
    expect(await desktop.workspaceSkillCandidateEnableAvailable()).toBe(false);
    byID.mockResolvedValueOnce("true");
    await expect(desktop.workspaceSkillCandidateEnableAvailable()).rejects.toThrow();
    byID.mockResolvedValueOnce(false);
    await expect(desktop.enableWorkspaceSkillCandidateNative(enable)).rejects.toThrow();
    expect(byID.mock.calls).toEqual(Array.from({ length: 3 }, () => [availableID]));
    byID.mockResolvedValueOnce(true);
    byID.mockRejectedValueOnce(new Error("连接丢失"));
    await expect(desktop.enableWorkspaceSkillCandidateNative(enable)).rejects.toThrow("连接丢失");
    expect(byID.mock.calls.slice(3)).toEqual([[availableID], [enableID, enable]]);
  });

  it("等待能力探测冻结原确认，宿主切换不发起", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    byID.mockResolvedValueOnce(ack);
    const changed = { ...enable };
    const pending = desktop.enableWorkspaceSkillCandidateNative(changed);
    changed.workspace = "/private/tmp/other";
    changed.package_digest = sha("c");
    resolve(true);
    expect(await pending).toEqual(ack);
    expect(byID.mock.calls[1]).toEqual([enableID, enable]);
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const stale = desktop.enableWorkspaceSkillCandidateNative(enable);
    delete host.__YIFOLD_HOST__;
    resolve(true);
    await expect(stale).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(3);
  });

  it.each([
    "Health", "NativeWorkspaceSkillCandidateEnableAvailable",
    "EnableWorkspaceSkillCandidateNative", "ReadWorkspaceSkillCandidateInstallNative",
  ])("旧绑定缺少 %s 即关闭入口", async missing => {
    native();
    vi.doMock(servicePath, async () => ({
      ...(await vi.importActual<Record<string, unknown>>(servicePath)), [missing]: undefined,
    }));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeWorkspaceSkillCandidateEnableAvailable()).toBe(false);
    expect(await desktop.workspaceSkillCandidateEnableAvailable()).toBe(false);
    await expect(desktop.enableWorkspaceSkillCandidateNative(enable)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
