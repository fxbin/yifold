import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 实际生成 Wails 方法，仅替代宿主传输；虚构来源证据不表示实际任务或验收。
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
const identity = { workspace_hash: sha("a"), name: "synthetic-candidate", package_digest: sha("b"), package_files: 1 as const, package_bytes: 4096 };
const q = {
  workspace: "/private/tmp/synthetic skill workspace", ...identity,
  source_task_id: id("task", 1, "a"), source_task_revision: 4, source_criterion_id: "canonical-lines",
};
const source = {
  workspace_hash: q.workspace_hash, task_id: q.source_task_id, task_revision: q.source_task_revision,
  criterion_id: q.source_criterion_id, review_run_id: id("run", 2, "b"), review_sequence: 19,
  review_event_hash: "c".repeat(64), acceptance_digest: sha("d"), evidence_sha256: sha("e"),
};
const review = {
  ...identity, review_only: true, source,
  worker_run_id: id("run", 3, "a"), program_run_id: id("run", 4, "d"),
  program_evidence_sha256: sha("f"), check_ids: ["canonical-test", "negative-test"],
  skill_sha256: sha("1"), worker_patch_sequence: 11, worker_patch_event_hash: "2".repeat(64),
  review_read_sequence: 9, review_read_event_hash: "3".repeat(64),
};
const availableID = 1438418404, reviewID = 505760179;
function reply(value: unknown) {
  byID.mockResolvedValueOnce(true);
  byID.mockResolvedValueOnce(value);
}

describe("本机候选技能原验收来源只读核对桥", () => {
  beforeEach(() => {
    resetHost();
    vi.resetModules();
    byID.mockReset();
    byID.mockRejectedValue(new Error("意外 RPC"));
  });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("只核原候选和明确原任务标准，实际生成编号，不产生安装、启用或接受证据之外的权限", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeWorkspaceSkillCandidateSourceReviewAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);
    expect(await desktop.workspaceSkillCandidateSourceReviewAvailable()).toBe(true);
    reply(review);
    expect(await desktop.reviewWorkspaceSkillCandidateSourceNative(q)).toEqual(review);
    expect(byID.mock.calls).toEqual([[availableID], [availableID], [reviewID, q]]);
  });

  it.each(["http", "demo", "cached"])("%s 禁止专用原验收来源核对，不回退", async mode => {
    if (mode === "cached") native();
    const fake = {
      NativeWorkspaceSkillCandidateSourceReviewAvailable: vi.fn(), ReviewWorkspaceSkillCandidateSourceNative: vi.fn(),
      ReviewWorkspaceSkillCandidateNative: vi.fn(), InstallWorkspaceSkillCandidateDisabledNative: vi.fn(),
      EnableWorkspaceSkillCandidateNative: vi.fn(), ListSkills: vi.fn(), GetTask: vi.fn(),
    };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativeWorkspaceSkillCandidateSourceReviewAvailable()).toBe(false);
    expect(await desktop.workspaceSkillCandidateSourceReviewAvailable()).toBe(false);
    await expect(desktop.reviewWorkspaceSkillCandidateSourceNative(q)).rejects.toThrow();
    await expect(Bindings.ReviewWorkspaceSkillCandidateSourceNative(q)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("只接精确9字段，拒绝任意路径、畸形包或原任务标准及额外授权", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const call = desktop.reviewWorkspaceSkillCandidateSourceNative as (...args: unknown[]) => Promise<unknown>;
    const direct = Bindings.ReviewWorkspaceSkillCandidateSourceNative as (...args: unknown[]) => Promise<unknown>;
    const availability = Bindings.NativeWorkspaceSkillCandidateSourceReviewAvailable as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    await expect(call()).rejects.toThrow();
    await expect(direct(q, undefined)).rejects.toThrow();
    await expect(availability(undefined)).rejects.toThrow();
    for (const value of [
      null, [], Object.create(q), Object.defineProperty({ ...q }, "source_task_id", { get: access }),
      { ...q, [Symbol("hidden")]: true }, { ...q, workspace: "." }, { ...q, workspace: "/private/tmp/../other" },
      { ...q, name: "candidate-skill/other" }, { ...q, name: "../other" },
      { ...q, workspace_hash: sha("0") }, { ...q, package_digest: "a".repeat(64) },
      { ...q, package_files: 0 }, { ...q, package_files: 2 }, { ...q, package_bytes: 0 }, { ...q, package_bytes: 65537 },
      { ...q, source_task_id: "task_bad" }, { ...q, source_task_revision: 0 },
      { ...q, source_task_revision: Number.MAX_SAFE_INTEGER + 1 }, { ...q, source_criterion_id: "" },
      { ...q, source_criterion_id: "criterion/path" }, { ...q, source_criterion_id: "a".repeat(65) },
      { ...q, source_criterion_id: "sk-" + "a".repeat(16) },
      { ...q, state_dir: "/tmp/elsewhere" }, { ...q, source_path: "other" }, { ...q, review_run_id: source.review_run_id },
      { ...q, allow_install: true }, { ...q, allow_model_send: true }, { ...q, effect: "verified" },
    ]) await expect(call(value)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled();
    expect(byID).not.toHaveBeenCalled();
  });

  it("仅接受精确来源原身份、三个不同原Run、真实摘要及原检查ID，不暴露正文或新授权", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    const checkAccessor = ["canonical-test", "negative-test"];
    Object.defineProperty(checkAccessor, "0", { get: access, enumerable: true });
    for (const value of [
      null, {}, Object.create(review), Object.defineProperty({ ...review }, "source", { get: access }),
      { ...review, name: "other" }, { ...review, workspace_hash: sha("9") }, { ...review, package_digest: sha("9") },
      { ...review, package_files: 2 }, { ...review, package_bytes: 4097 }, { ...review, review_only: false },
      { ...review, source: { ...source, workspace_hash: sha("9") } }, { ...review, source: { ...source, task_id: id("task", 9, "x") } },
      { ...review, source: { ...source, task_revision: 5 } }, { ...review, source: { ...source, criterion_id: "other" } },
      { ...review, source: { ...source, review_sequence: 0 } }, { ...review, source: { ...source, review_event_hash: sha("a") } },
      { ...review, source: { ...source, review_event_hash: "0".repeat(64) } }, { ...review, source: { ...source, acceptance_digest: "bad" } },
      { ...review, source: { ...source, evidence_sha256: sha("0") } }, { ...review, source: { ...source, review_run_id: "run_bad" } },
      { ...review, source: { ...source, statement: "private" } }, { ...review, worker_run_id: source.review_run_id },
      { ...review, program_run_id: review.worker_run_id }, { ...review, program_run_id: "run_bad" },
      { ...review, program_evidence_sha256: "bad" }, { ...review, skill_sha256: "bad" },
      { ...review, worker_patch_sequence: 0 }, { ...review, worker_patch_event_hash: sha("a") },
      { ...review, review_read_sequence: 0 }, { ...review, review_read_sequence: source.review_sequence },
      { ...review, review_read_event_hash: "bad" }, { ...review, review_read_event_hash: source.review_event_hash }, { ...review, check_ids: [] },
      { ...review, check_ids: Array.from({ length: 33 }, (_, i) => "check-" + i) },
      { ...review, check_ids: ["duplicate", "duplicate"] }, { ...review, check_ids: checkAccessor },
      { ...review, check_ids: ["bad/path"] }, { ...review, check_ids: ["sk-" + "a".repeat(16)] },
      { ...review, skill_text: "private" }, { ...review, accepted: true }, { ...review, allow_enable: true },
    ]) {
      reply(value);
      await expect(desktop.reviewWorkspaceSkillCandidateSourceNative(q)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === reviewID)).toBe(true);
  });

  it("能力未通过拒绝核对，传输错误不自动重试或查询其他接口", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false);
    expect(await desktop.workspaceSkillCandidateSourceReviewAvailable()).toBe(false);
    byID.mockResolvedValueOnce("true");
    await expect(desktop.workspaceSkillCandidateSourceReviewAvailable()).rejects.toThrow();
    byID.mockResolvedValueOnce(false);
    await expect(desktop.reviewWorkspaceSkillCandidateSourceNative(q)).rejects.toThrow();
    expect(byID.mock.calls).toEqual(Array.from({ length: 3 }, () => [availableID]));
    byID.mockResolvedValueOnce(true);
    byID.mockRejectedValueOnce(new Error("连接丢失"));
    await expect(desktop.reviewWorkspaceSkillCandidateSourceNative(q)).rejects.toThrow("连接丢失");
    expect(byID.mock.calls.slice(3)).toEqual([[availableID], [reviewID, q]]);
  });

  it("等待能力探测冻结原候选和原任务标准，宿主切换不发起", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    byID.mockResolvedValueOnce(review);
    const changed = { ...q };
    const pending = desktop.reviewWorkspaceSkillCandidateSourceNative(changed);
    changed.source_criterion_id = "other";
    changed.package_digest = sha("9");
    resolve(true);
    expect(await pending).toEqual(review);
    expect(byID.mock.calls[1]).toEqual([reviewID, q]);
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const stale = desktop.reviewWorkspaceSkillCandidateSourceNative(q);
    delete host.__YIFOLD_HOST__;
    resolve(true);
    await expect(stale).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(3);
  });

  it.each(["Health", "NativeWorkspaceSkillCandidateSourceReviewAvailable", "ReviewWorkspaceSkillCandidateSourceNative"])("旧绑定缺少 %s 即关闭入口", async missing => {
    native();
    vi.doMock(servicePath, async () => ({
      ...(await vi.importActual<Record<string, unknown>>(servicePath)), [missing]: undefined,
    }));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeWorkspaceSkillCandidateSourceReviewAvailable()).toBe(false);
    expect(await desktop.workspaceSkillCandidateSourceReviewAvailable()).toBe(false);
    await expect(desktop.reviewWorkspaceSkillCandidateSourceNative(q)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
