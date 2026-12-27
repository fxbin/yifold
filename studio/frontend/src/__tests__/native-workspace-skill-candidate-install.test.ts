import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 真实 Wails 生成函数，仅替换传输。模拟回执不证明实际发布或启用。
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
const install = { ...read, ...counts, allow_install_disabled: true } as const;
const ack = { ...identity, ...counts, status: "installed_disabled" } as const;
const unknown = { ...identity, ...counts, status: "unconfirmed", error_code: "workspace_skill_candidate_install_unconfirmed" } as const;
const present = { ...identity, ...counts, status: "present", enabled: false } as const;
const unconfirmed = { ...identity, status: "unconfirmed" } as const;
const availableID = 4197751874, installID = 501616343, readID = 456401003;
function reply(value: unknown) {
  byID.mockResolvedValueOnce(true);
  byID.mockResolvedValueOnce(value);
}

describe("明确受审候选停用安装及原目标手动核对桥", () => {
  beforeEach(() => {
    resetHost();
    vi.resetModules();
    byID.mockReset();
    byID.mockRejectedValue(new Error("意外RPC"));
  });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("实际生成编号，仅独立停用安装后用户明确冷读，不触发列表、重装或启用", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeWorkspaceSkillCandidateInstallAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);
    expect(await desktop.workspaceSkillCandidateInstallAvailable()).toBe(true);
    reply(ack);
    expect(await desktop.installWorkspaceSkillCandidateDisabledNative(install)).toEqual(ack);
    expect(byID.mock.calls).toEqual([[availableID], [availableID], [installID, install]]);
    reply(present);
    expect(await desktop.readWorkspaceSkillCandidateInstallNative(read)).toEqual(present);
    const enabledLater = { ...present, enabled: true };
    reply(enabledLater);
    expect(await desktop.readWorkspaceSkillCandidateInstallNative(read)).toEqual(enabledLater);
    expect(byID.mock.calls).toEqual([
      [availableID], [availableID], [installID, install], [availableID], [readID, read], [availableID], [readID, read],
    ]);
  });

  it.each(["http", "demo", "cached"])("%s 禁止专用停用安装、原目标核对及回退", async mode => {
    if (mode === "cached") native();
    const fake = {
      NativeWorkspaceSkillCandidateInstallAvailable: vi.fn(),
      InstallWorkspaceSkillCandidateDisabledNative: vi.fn(), ReadWorkspaceSkillCandidateInstallNative: vi.fn(),
      InstallSkill: vi.fn(), SetSkillEnabled: vi.fn(), ListSkills: vi.fn(),
      ReviewWorkspaceSkillCandidateNative: vi.fn(),
    };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativeWorkspaceSkillCandidateInstallAvailable()).toBe(false);
    expect(await desktop.workspaceSkillCandidateInstallAvailable()).toBe(false);
    await expect(desktop.installWorkspaceSkillCandidateDisabledNative(install)).rejects.toThrow();
    await expect(desktop.readWorkspaceSkillCandidateInstallNative(read)).rejects.toThrow();
    await expect(Bindings.InstallWorkspaceSkillCandidateDisabledNative(install)).rejects.toThrow();
    await expect(Bindings.ReadWorkspaceSkillCandidateInstallNative(read)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("严格原身份、确认规模、明确停用安装许可，不接受任意来源或额外授权", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const send = desktop.installWorkspaceSkillCandidateDisabledNative as (...args: unknown[]) => Promise<unknown>;
    const direct = Bindings.ReadWorkspaceSkillCandidateInstallNative as (...args: unknown[]) => Promise<unknown>;
    const availability = Bindings.NativeWorkspaceSkillCandidateInstallAvailable as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    await expect(send()).rejects.toThrow();
    await expect(send(install, undefined)).rejects.toThrow();
    await expect(direct(read, undefined)).rejects.toThrow();
    await expect(availability(undefined)).rejects.toThrow();
    for (const value of [
      null, [], Object.create(install), Object.defineProperty({ ...install }, "name", { get: access }),
      { ...install, [Symbol("hidden")]: true }, { ...install, workspace: "." },
      { ...install, workspace: "/private/tmp/../other" }, { ...install, workspace_hash: sha("0") },
      { ...install, package_digest: "a".repeat(64) }, { ...install, name: "../other" },
      { ...install, name: "candidate-skill/other" }, { ...install, name: "sk-" + "f".repeat(16) },
      { ...install, package_files: 0 }, { ...install, package_files: 513 }, { ...install, package_files: 1.5 },
      { ...install, package_bytes: 0 }, { ...install, package_bytes: 8 * 1024 * 1024 + 1 },
      { ...install, package_bytes: Number.MAX_SAFE_INTEGER + 1 }, { ...install, allow_install_disabled: false },
      { ...install, allow_install_disabled: 1 }, read, { ...install, source: "/tmp/elsewhere" },
      { ...install, scope: "user" }, { ...install, enable: true }, { ...install, allow_model_send: true },
    ]) await expect(send(value)).rejects.toThrow();
    for (const value of [
      null, {}, Object.create(read), { ...read, workspace: "relative" },
      { ...read, workspace_hash: sha("0") }, { ...read, package_digest: "bad" },
      { ...read, name: "/absolute" }, { ...read, package_files: 1 }, install,
    ]) await expect(direct(value)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled();
    expect(byID).not.toHaveBeenCalled();
  });

  it("安装回执匹配原身份和确认规模，仅认可精确停用成功或固定未知", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    for (const value of [
      null, {}, Object.create(ack), Object.defineProperty({ ...ack }, "package_digest", { get: access }),
      { ...ack, workspace_hash: sha("c") }, { ...ack, package_digest: sha("c") }, { ...ack, name: "other" },
      { ...ack, package_files: 3 }, { ...ack, package_bytes: 1 },
      { ...ack, status: "enabled" }, { ...ack, source: "/tmp/elsewhere" }, { ...ack, enabled: false },
      { ...ack, error_code: "workspace_skill_candidate_install_unconfirmed" },
      { ...unknown, error_code: undefined }, { ...unknown, error_code: "raw-error" },
      { ...unknown, package_files: undefined }, { ...unknown, installed: true },
    ]) {
      reply(value);
      await expect(desktop.installWorkspaceSkillCandidateDisabledNative(install)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
    reply(unknown);
    expect(await desktop.installWorkspaceSkillCandidateDisabledNative(install)).toEqual(unknown);
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === installID)).toBe(true);
  });

  it("原目标冷读只认当前原包身份；不推断不存在、安装归属或启用授权", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    for (const value of [
      null, {}, Object.create(present), Object.defineProperty({ ...present }, "enabled", { get: access }),
      { ...present, workspace_hash: sha("c") }, { ...present, package_digest: sha("c") }, { ...present, name: "other" },
      { ...present, package_files: 0 }, { ...present, package_files: 513 },
      { ...present, package_bytes: 0 }, { ...present, package_bytes: 8 * 1024 * 1024 + 1 },
      { ...present, enabled: "false" }, { ...present, installed: true }, { ...present, status: "installed_disabled" },
      { ...unconfirmed, status: "not_found" }, { ...unconfirmed, enabled: false }, { ...unconfirmed, package_files: 2 },
      { ...unconfirmed, error_code: "unknown" },
    ]) {
      reply(value);
      await expect(desktop.readWorkspaceSkillCandidateInstallNative(read)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
    reply(unconfirmed);
    expect(await desktop.readWorkspaceSkillCandidateInstallNative(read)).toEqual(unconfirmed);
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === readID)).toBe(true);
  });

  it("能力未通过不发动作；传输异常不自动重试或冷读", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false);
    expect(await desktop.workspaceSkillCandidateInstallAvailable()).toBe(false);
    byID.mockResolvedValueOnce("true");
    await expect(desktop.workspaceSkillCandidateInstallAvailable()).rejects.toThrow();
    byID.mockResolvedValueOnce(false);
    await expect(desktop.installWorkspaceSkillCandidateDisabledNative(install)).rejects.toThrow();
    byID.mockResolvedValueOnce(false);
    await expect(desktop.readWorkspaceSkillCandidateInstallNative(read)).rejects.toThrow();
    expect(byID.mock.calls).toEqual(Array.from({ length: 4 }, () => [availableID]));
    byID.mockResolvedValueOnce(true);
    byID.mockRejectedValueOnce(new Error("连接丢失"));
    await expect(desktop.installWorkspaceSkillCandidateDisabledNative(install)).rejects.toThrow("连接丢失");
    expect(byID.mock.calls.slice(4)).toEqual([[availableID], [installID, install]]);
  });

  it("能力探测时冻结原确认，宿主变化拒绝发起", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    byID.mockResolvedValueOnce(ack);
    const changed = { ...install };
    const pending = desktop.installWorkspaceSkillCandidateDisabledNative(changed);
    changed.workspace = "/private/tmp/other";
    changed.package_digest = sha("c");
    resolve(true);
    expect(await pending).toEqual(ack);
    expect(byID.mock.calls[1]).toEqual([installID, install]);
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const stale = desktop.readWorkspaceSkillCandidateInstallNative(read);
    delete host.__YIFOLD_HOST__;
    resolve(true);
    await expect(stale).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(3);
  });

  it.each([
    "Health", "NativeWorkspaceSkillCandidateInstallAvailable",
    "InstallWorkspaceSkillCandidateDisabledNative", "ReadWorkspaceSkillCandidateInstallNative",
  ])("旧绑定缺少 %s 即关闭入口", async missing => {
    native();
    vi.doMock(servicePath, async () => ({
      ...(await vi.importActual<Record<string, unknown>>(servicePath)), [missing]: undefined,
    }));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeWorkspaceSkillCandidateInstallAvailable()).toBe(false);
    expect(await desktop.workspaceSkillCandidateInstallAvailable()).toBe(false);
    await expect(desktop.installWorkspaceSkillCandidateDisabledNative(install)).rejects.toThrow();
    await expect(desktop.readWorkspaceSkillCandidateInstallNative(read)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
