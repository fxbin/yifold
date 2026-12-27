import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 使用真实生成的 Wails 编号，只替换宿主传输，不读取实际候选或调用模型。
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
const q = { workspace: "/private/tmp/synthetic skill workspace", name: "synthetic-candidate" };
const review = {
  workspace_hash: sha("a"), name: q.name, package_digest: sha("b"),
  package_files: 2, package_bytes: 4096, review_only: true,
} as const;
const availableID = 129146495, reviewID = 738977066;
function reply(value: unknown) {
  byID.mockResolvedValueOnce(true);
  byID.mockResolvedValueOnce(value);
}

describe("本机固定工作区候选技能只读核对桥", () => {
  beforeEach(() => {
    resetHost();
    vi.resetModules();
    byID.mockReset();
    byID.mockRejectedValue(new Error("意外RPC"));
  });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("只传原工作区与明确名称，能力和一次核对各自实际生成 ABI，无安装", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeWorkspaceSkillCandidateReviewAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);
    expect(await desktop.workspaceSkillCandidateReviewAvailable()).toBe(true);
    reply(review);
    expect(await desktop.reviewWorkspaceSkillCandidateNative(q)).toEqual(review);
    expect(byID.mock.calls).toEqual([[availableID], [availableID], [reviewID, q]]);
  });

  it.each(["http", "demo", "cached"])("%s 禁止候选专用核对及回退", async mode => {
    if (mode === "cached") native();
    const fake = {
      NativeWorkspaceSkillCandidateReviewAvailable: vi.fn(),
      ReviewWorkspaceSkillCandidateNative: vi.fn(),
      InstallSkill: vi.fn(), SetSkillEnabled: vi.fn(), ListSkills: vi.fn(),
    };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativeWorkspaceSkillCandidateReviewAvailable()).toBe(false);
    expect(await desktop.workspaceSkillCandidateReviewAvailable()).toBe(false);
    await expect(desktop.reviewWorkspaceSkillCandidateNative(q)).rejects.toThrow();
    await expect(Bindings.ReviewWorkspaceSkillCandidateNative(q)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("严格两个字段，拒绝任意路径、别名、安装与额外授权", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const call = desktop.reviewWorkspaceSkillCandidateNative as (...args: unknown[]) => Promise<unknown>;
    const direct = Bindings.ReviewWorkspaceSkillCandidateNative as (...args: unknown[]) => Promise<unknown>;
    const availability = Bindings.NativeWorkspaceSkillCandidateReviewAvailable as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    await expect(call()).rejects.toThrow();
    await expect(direct(q, undefined)).rejects.toThrow();
    await expect(availability(undefined)).rejects.toThrow();
    for (const value of [
      null, [], Object.create(q), Object.defineProperty({ ...q }, "name", { get: access }),
      { ...q, [Symbol("hidden")]: true }, { ...q, workspace: "." },
      { ...q, workspace: "/private/tmp/../other" }, { ...q, workspace: "/private/tmp//other" },
      { ...q, workspace: " /private/tmp/other" }, { ...q, name: "" },
      { ...q, name: "candidate-skill/other" }, { ...q, name: "../other" }, { ...q, name: "/tmp/other" },
      { ...q, name: "name\\other" }, { ...q, name: "UPPER" }, { ...q, name: "bad--name" },
      { ...q, name: "a".repeat(65) }, { ...q, name: "sk-" + "f".repeat(16) },
      { ...q, candidate_path: "outside" }, { ...q, source: "/tmp/elsewhere" },
      { ...q, workspace_hash: sha("a") }, { ...q, package_digest: sha("b") },
      { ...q, scope: "user" }, { ...q, allow_install: true }, { ...q, allow_model_send: true },
    ]) await expect(call(value)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled();
    expect(byID).not.toHaveBeenCalled();
  });

  it("只读结果严格六字段、原名称、有界包摘要，不宣称批准、安装或执行", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    for (const value of [
      null, {}, Object.create(review), Object.defineProperty({ ...review }, "package_digest", { get: access }),
      { ...review, name: "other-candidate" }, { ...review, workspace_hash: sha("0") },
      { ...review, package_digest: "b".repeat(64) }, { ...review, package_digest: sha("0") },
      { ...review, package_files: 0 }, { ...review, package_files: 513 }, { ...review, package_files: 1.5 },
      { ...review, package_bytes: 0 }, { ...review, package_bytes: 8 * 1024 * 1024 + 1 },
      { ...review, package_bytes: Number.MAX_SAFE_INTEGER + 1 }, { ...review, review_only: false },
      { ...review, source: "/tmp/private" }, { ...review, skill_text: "raw" },
      { ...review, installed: true }, { ...review, enabled: false }, { ...review, approved: true },
      { ...review, status: "accepted" },
    ]) {
      reply(value);
      await expect(desktop.reviewWorkspaceSkillCandidateNative(q)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === reviewID)).toBe(true);
  });

  it("能力未通过及非布尔响应不发核对；传输错误无重试", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false);
    expect(await desktop.workspaceSkillCandidateReviewAvailable()).toBe(false);
    byID.mockResolvedValueOnce("true");
    await expect(desktop.workspaceSkillCandidateReviewAvailable()).rejects.toThrow();
    byID.mockResolvedValueOnce(false);
    await expect(desktop.reviewWorkspaceSkillCandidateNative(q)).rejects.toThrow();
    expect(byID.mock.calls).toEqual(Array.from({ length: 3 }, () => [availableID]));
    byID.mockResolvedValueOnce(true);
    byID.mockRejectedValueOnce(new Error("连接丢失"));
    await expect(desktop.reviewWorkspaceSkillCandidateNative(q)).rejects.toThrow("连接丢失");
    expect(byID.mock.calls.slice(3)).toEqual([[availableID], [reviewID, q]]);
  });

  it("能力探测时固定原选择，宿主变化后不发起", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    byID.mockResolvedValueOnce(review);
    const changed = { ...q };
    const pending = desktop.reviewWorkspaceSkillCandidateNative(changed);
    changed.workspace = "/private/tmp/other";
    changed.name = "other-candidate";
    resolve(true);
    expect(await pending).toEqual(review);
    expect(byID.mock.calls[1]).toEqual([reviewID, q]);
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const stale = desktop.reviewWorkspaceSkillCandidateNative(q);
    delete host.__YIFOLD_HOST__;
    resolve(true);
    await expect(stale).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(3);
  });

  it.each(["Health", "NativeWorkspaceSkillCandidateReviewAvailable", "ReviewWorkspaceSkillCandidateNative"])("旧绑定缺少 %s 即关闭", async missing => {
    native();
    vi.doMock(servicePath, async () => ({
      ...(await vi.importActual<Record<string, unknown>>(servicePath)), [missing]: undefined,
    }));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeWorkspaceSkillCandidateReviewAvailable()).toBe(false);
    expect(await desktop.workspaceSkillCandidateReviewAvailable()).toBe(false);
    await expect(desktop.reviewWorkspaceSkillCandidateNative(q)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
