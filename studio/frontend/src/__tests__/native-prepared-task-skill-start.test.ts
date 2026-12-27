import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 真实生成 Wails 方法，仅替代宿主传输；合成回执不表示实际模型执行。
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
const owner = {
  workspace_hash: sha("1"),
  task_id: "task_10_" + "a".repeat(22),
  prepared_revision: 2,
  workflow_id: "wf_reviewed_limit_" + "b".repeat(64),
  definition_revision: 1,
  name: "synthetic-check",
};
const q = { workspace: "/private/tmp/synthetic skill workspace", ...owner };
const proof = {
  package_digest: sha("2"), skill_sha256: sha("3"), content_digest: sha("4"),
  source_digest: sha("5"), review_digest: sha("6"),
};
const preview = {
  ...owner, ...proof,
  review_only: true, reviewed_task_revision: 1, reviewed_plan_digest: sha("7"),
  definition_sha256: sha("8"), config_fingerprint: sha("9"), acceptance_digest: sha("a"),
  package_files: 1, package_bytes: 4096, max_model_requests: 5,
  provider_origin: "http://127.0.0.1:12345", provider_model: "fixture-model",
  provider_protocol: "openai-chat-completions",
  provider_admission: "optional", provider_admission_status: "not_admitted",
  max_input_tokens: 4096, max_output_tokens: 1024, max_wall_time: "3m0s",
} as const;
const confirm = { ...q, ...proof, allow_skill_send: true, allow_model_send: true } as const;
const ack = { ...owner, ...proof, status: "returned", error_code: "waiting_approval" } as const;
const unknown = { ...ack, status: "unconfirmed", error_code: "manual_skill_first_dispatch_unconfirmed" } as const;
const availableID = 1316525965, previewID = 77853806, confirmID = 348086154;
function reply(value: unknown) {
  byID.mockResolvedValueOnce(true);
  byID.mockResolvedValueOnce(value);
}

describe("原生明确指定已审技能的 Task 首启桥", () => {
  beforeEach(() => {
    resetHost();
    vi.resetModules();
    byID.mockReset();
    byID.mockRejectedValue(new Error("意外RPC"));
  });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("分别预览并确认，只有实际生成编号与精确原绑定", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativePreparedTaskSkillStartAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);
    expect(await desktop.preparedTaskSkillStartAvailable()).toBe(true);
    reply(preview);
    expect(await desktop.previewPreparedTaskSkillStartNative(q)).toEqual(preview);
    reply(ack);
    expect(await desktop.confirmPreparedTaskSkillStartNative(confirm)).toEqual(ack);
    expect(byID.mock.calls).toEqual([
      [availableID], [availableID], [previewID, q], [availableID], [confirmID, confirm],
    ]);
  });

  it.each(["http", "demo", "cached"])("%s 禁止专用首启及回退", async mode => {
    if (mode === "cached") native();
    const fake = {
      NativePreparedTaskSkillStartAvailable: vi.fn(), PreviewPreparedTaskSkillStartNative: vi.fn(),
      ConfirmPreparedTaskSkillStartNative: vi.fn(), StartPreparedTask: vi.fn(), ListSkills: vi.fn(),
    };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativePreparedTaskSkillStartAvailable()).toBe(false);
    expect(await desktop.preparedTaskSkillStartAvailable()).toBe(false);
    await expect(desktop.previewPreparedTaskSkillStartNative(q)).rejects.toThrow();
    await expect(desktop.confirmPreparedTaskSkillStartNative(confirm)).rejects.toThrow();
    await expect(Bindings.PreviewPreparedTaskSkillStartNative(q)).rejects.toThrow();
    await expect(Bindings.ConfirmPreparedTaskSkillStartNative(confirm)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("原字段、原身份及双重明示许可，不读隐藏字段或授权额外范围", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const previewCall = desktop.previewPreparedTaskSkillStartNative as (...args: unknown[]) => Promise<unknown>;
    const confirmCall = Bindings.ConfirmPreparedTaskSkillStartNative as (...args: unknown[]) => Promise<unknown>;
    const availability = Bindings.NativePreparedTaskSkillStartAvailable as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    await expect(previewCall()).rejects.toThrow();
    await expect(confirmCall(confirm, undefined)).rejects.toThrow();
    await expect(availability(undefined)).rejects.toThrow();
    for (const value of [
      null, [], Object.create(q), Object.defineProperty({ ...q }, "name", { get: access }),
      { ...q, [Symbol("hidden")]: true }, { ...q, state_dir: "/tmp/elsewhere" },
      { ...q, provider: "other" }, { ...q, text: "not a name" }, { ...q, name: "../skill" },
      { ...q, name: "bad--skill" }, { ...q, name: "UPPER" }, { ...q, name: "a".repeat(65) },
      { ...q, workspace: "/tmp/../elsewhere" }, { ...q, workspace_hash: sha("0") },
      { ...q, task_id: "task_invalid" }, { ...q, prepared_revision: 1 },
      { ...q, definition_revision: Number.MAX_SAFE_INTEGER + 1 },
      { ...q, workflow_id: "wf_1_" + "a".repeat(22) }, { ...q, workflow_id: "wf_reviewed_limit_" + "0".repeat(64) },
    ]) await expect(previewCall(value)).rejects.toThrow();
    for (const value of [
      null, [], Object.create(confirm), { ...confirm, allow_skill_send: false },
      { ...confirm, allow_model_send: false }, { ...confirm, allow_model_send: 1 },
      { ...confirm, skill_sha256: sha("0") }, { ...confirm, content_digest: "a".repeat(64) },
      { ...confirm, source_digest: "bad" }, { ...confirm, package_digest: "bad" },
      { ...confirm, review_digest: "bad" }, { ...confirm, allow_memory_send: true },
      { ...confirm, skill_body: "synthetic hidden text" },
    ]) await expect(confirmCall(value)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled();
    expect(byID).not.toHaveBeenCalled();
  });

  it("预览须匹配原身份、安全预算、准入与包内容摘要，无正文", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const access = vi.fn();
    for (const value of [
      null, {}, Object.create(preview), Object.defineProperty({ ...preview }, "package_digest", { get: access }),
      { ...preview, workspace: q.workspace }, { ...preview, name: "different-skill" },
      { ...preview, workspace_hash: sha("e") }, { ...preview, task_id: "task_11_" + "a".repeat(22) },
      { ...preview, prepared_revision: 3 }, { ...preview, reviewed_task_revision: 2 },
      { ...preview, workflow_id: "wf_reviewed_limit_" + "f".repeat(64) },
      { ...preview, definition_revision: 2 }, { ...preview, review_only: false },
      { ...preview, reviewed_plan_digest: sha("0") }, { ...preview, definition_sha256: "bad" },
      { ...preview, config_fingerprint: "bad" }, { ...preview, acceptance_digest: "bad" },
      { ...preview, package_digest: "bad" }, { ...preview, skill_sha256: "bad" },
      { ...preview, content_digest: "bad" }, { ...preview, source_digest: "bad" },
      { ...preview, package_files: 2 }, { ...preview, package_bytes: 0 }, { ...preview, package_bytes: 65537 },
      { ...preview, provider_admission: "required" },
      { ...preview, provider_origin: "https://user@example.org/path" },
      { ...preview, provider_model: "a".repeat(257) }, { ...preview, provider_protocol: "unknown" },
      { ...preview, provider_admission_status: "not_checked" }, { ...preview, max_model_requests: 0 },
      { ...preview, max_input_tokens: -1 }, { ...preview, max_output_tokens: Number.MAX_SAFE_INTEGER + 1 },
      { ...preview, max_wall_time: "0s" }, { ...preview, raw_skill: "synthetic hidden text" },
    ]) {
      reply(value);
      await expect(desktop.previewPreparedTaskSkillStartNative(q)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === previewID)).toBe(true);
  });

  it("回执只认原身份与证明，未知固定原号，不自动重试或承诺验收", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    for (const value of [
      null, {}, Object.create(ack), { ...ack, task_id: "task_12_" + "b".repeat(22) },
      { ...ack, workspace_hash: sha("e") }, { ...ack, name: "another-skill" },
      { ...ack, package_digest: sha("f") }, { ...ack, skill_sha256: sha("f") },
      { ...ack, content_digest: sha("f") }, { ...ack, source_digest: sha("f") },
      { ...ack, review_digest: sha("f") }, { ...ack, status: "accepted" },
      { ...ack, view: { state: "completed" } }, { ...ack, error_code: "raw private error" },
      { ...ack, error_code: "manual_skill_first_dispatch_unconfirmed" },
      { ...unknown, error_code: "waiting_approval" }, { ...unknown, error_code: undefined },
    ]) {
      reply(value);
      await expect(desktop.confirmPreparedTaskSkillStartNative(confirm)).rejects.toThrow();
    }
    reply(unknown);
    expect(await desktop.confirmPreparedTaskSkillStartNative(confirm)).toEqual(unknown);
    byID.mockResolvedValueOnce(true);
    byID.mockRejectedValueOnce(new Error("连接丢失"));
    await expect(desktop.confirmPreparedTaskSkillStartNative(confirm)).rejects.toThrow("连接丢失");
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === confirmID)).toBe(true);
  });

  it("能力未通过或宿主返回畸形能力，不调用预览或确认", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false);
    expect(await desktop.preparedTaskSkillStartAvailable()).toBe(false);
    byID.mockResolvedValueOnce("true");
    await expect(desktop.preparedTaskSkillStartAvailable()).rejects.toThrow();
    byID.mockResolvedValueOnce(false);
    await expect(desktop.previewPreparedTaskSkillStartNative(q)).rejects.toThrow();
    byID.mockResolvedValueOnce(false);
    await expect(desktop.confirmPreparedTaskSkillStartNative(confirm)).rejects.toThrow();
    expect(byID.mock.calls).toEqual(Array.from({ length: 4 }, () => [availableID]));
  });

  it("等待能力探测时冻结原选择，宿主切换不发起", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    byID.mockResolvedValueOnce(ack);
    const original = { ...confirm };
    const pending = desktop.confirmPreparedTaskSkillStartNative(original);
    original.name = "another-skill";
    original.review_digest = sha("f");
    resolve(true);
    expect(await pending).toEqual(ack);
    expect(byID.mock.calls[1]).toEqual([confirmID, confirm]);
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const stale = desktop.confirmPreparedTaskSkillStartNative(confirm);
    delete host.__YIFOLD_HOST__;
    resolve(true);
    await expect(stale).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(3);
  });

  it.each([
    "Health", "ListSkills", "NativePreparedTaskSkillStartAvailable",
    "PreviewPreparedTaskSkillStartNative", "ConfirmPreparedTaskSkillStartNative",
  ])("旧绑定缺少 %s，关闭入口", async missing => {
    native();
    vi.doMock(servicePath, async () => ({
      ...(await vi.importActual<Record<string, unknown>>(servicePath)), [missing]: undefined,
    }));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativePreparedTaskSkillStartAvailable()).toBe(false);
    expect(await desktop.preparedTaskSkillStartAvailable()).toBe(false);
    await expect(desktop.confirmPreparedTaskSkillStartNative(confirm)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
