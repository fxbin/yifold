import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AssistantProbePlan, AssistantProbeReceipt, AssistantAdmissionPreview, AssistantAdmissionView } from "../desktop/types";

// 使用真实生成 Wails ABI，仅替换 ByID 宿主；不是模型、准入或用户配置的实际效果证明。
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
const id = "probe_" + "a".repeat(32);
const probeQ = { probe_id: id, preview_digest: sha("1") };
const reviewQ = { probe_id: id, review_digest: sha("2") };
const plan: AssistantProbePlan = {
  ...probeQ, status: "reviewable", provider_id: "custom", model: "synthetic-model", protocol: "openai-chat-completions",
  endpoint_origin: "https://synthetic.example", endpoint_identity: sha("3"), credential_status: "not_checked",
  max_requests: 2, per_request_max_input_tokens: 4096, total_max_input_tokens: 8192,
  per_request_max_output_tokens: 1024, total_max_output_tokens: 2048, max_wall_seconds: 30, total_max_cost_usd: 0,
};
const completed: AssistantProbeReceipt = {
  ...probeQ, state: "completed", reserved_legs: 2,
  observation: { result: "pass", request_count: 2, legs: [
    { request: 1, input_tokens: 30, output_tokens: 10, total_tokens: 40, usage_known: true },
    { request: 2, input_tokens: 20, output_tokens: 5, total_tokens: 25, usage_known: true },
  ], evidence_fingerprint: sha("4") },
};
const review: AssistantAdmissionPreview = {
  ...reviewQ, status: "reviewable", probe_preview_digest: probeQ.preview_digest,
  evidence_fingerprint: completed.observation?.evidence_fingerprint, provider_id: plan.provider_id, model: plan.model,
  protocol: plan.protocol, endpoint_origin: plan.endpoint_origin, endpoint_identity: plan.endpoint_identity,
  admission_mode: "required", current_decision: "none",
};
const admitted: AssistantAdmissionView = {
  ...reviewQ, state: "admitted", decision_fingerprint: sha("5"), head_fingerprint: sha("5"), head_decision: "admitted",
};
const probePreviewID = 1975794463, probeConfirmID = 560609683, probeReadID = 3449065189;
const admissionPreviewID = 3042942476, admissionConfirmID = 1444021776, admissionReadID = 1826130442;

describe("原生探测与独立准入的现有实际 ABI 链", () => {
  beforeEach(() => { resetHost(); vi.resetModules(); byID.mockReset(); byID.mockRejectedValue(new Error("意外 RPC")); });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("明确完成探测只是观察；原编号单独预览、确认不同审核摘要，冷读仍需明确调用", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(plan);
    expect(await desktop.previewAssistantProbeNative()).toEqual(plan);
    expect(byID.mock.calls).toEqual([[probePreviewID]]);
    byID.mockResolvedValueOnce(completed);
    expect(await desktop.confirmAssistantProbeNative(probeQ)).toEqual(completed);
    expect(byID.mock.calls).toEqual([[probePreviewID], [probeConfirmID, probeQ]]);
    // 仅在调用方明确传入原编号后才预览准入，不从探测回执自动调用。
    byID.mockResolvedValueOnce(review);
    expect(await desktop.previewAssistantAdmissionNative(id)).toEqual(review);
    expect(byID.mock.calls).toEqual([[probePreviewID], [probeConfirmID, probeQ], [admissionPreviewID, id]]);
    expect(reviewQ.review_digest).not.toBe(probeQ.preview_digest);
    byID.mockResolvedValueOnce(admitted);
    expect(await desktop.confirmAssistantAdmissionNative(reviewQ)).toEqual(admitted);
    expect(byID.mock.calls).toEqual([[probePreviewID], [probeConfirmID, probeQ], [admissionPreviewID, id], [admissionConfirmID, reviewQ]]);
    byID.mockResolvedValueOnce(completed);
    expect(await desktop.readAssistantProbeStatusNative(id)).toEqual(completed);
    byID.mockResolvedValueOnce(admitted);
    expect(await desktop.readAssistantAdmissionStatusNative(id)).toEqual(admitted);
    expect(byID.mock.calls.slice(4)).toEqual([[probeReadID, id], [admissionReadID, id]]);
  });

  it("失败/未知及旧审阅被宿主拒绝时，不自动准入、重发或读取", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const unknown = { ...probeQ, state: "unconfirmed", reserved_legs: 1 };
    byID.mockResolvedValueOnce(unknown);
    expect(await desktop.confirmAssistantProbeNative(probeQ)).toEqual(unknown);
    byID.mockResolvedValueOnce({ ...probeQ, state: "failed", reserved_legs: 0 });
    await desktop.readAssistantProbeStatusNative(id);
    byID.mockResolvedValueOnce({ probe_id: id, status: "blocked", reason: "probe_not_completed" });
    await desktop.previewAssistantAdmissionNative(id); // 用户另行明确核对才调用。
    // 摘要对应性由原宿主确认；桥只运输用户明示的原请求，不生成或替换摘要。
    const stale = { probe_id: id, review_digest: probeQ.preview_digest };
    byID.mockRejectedValueOnce({ code: "conflict", message: "原审核失效" });
    await expect(desktop.confirmAssistantAdmissionNative(stale)).rejects.toThrow();
    expect(byID.mock.calls).toEqual([[probeConfirmID, probeQ], [probeReadID, id], [admissionPreviewID, id], [admissionConfirmID, stale]]);
    byID.mockRejectedValueOnce(new Error("回执连接丢失"));
    await expect(desktop.confirmAssistantAdmissionNative(reviewQ)).rejects.toThrow();
    expect(byID.mock.calls[4]).toEqual([admissionConfirmID, reviewQ]);
    expect(byID).toHaveBeenCalledTimes(5);
    const unconfirmed = { ...reviewQ, state: "unconfirmed" };
    byID.mockResolvedValueOnce(unconfirmed);
    expect(await desktop.readAssistantAdmissionStatusNative(id)).toEqual(unconfirmed);
    expect(byID.mock.calls[5]).toEqual([admissionReadID, id]);
    expect(byID).toHaveBeenCalledTimes(6);
  });

  it("错误编号/字段/访问器/额外参数拒绝于传输前", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const directPreview = Bindings.PreviewAssistantAdmissionNative as (...args: unknown[]) => Promise<unknown>;
    const directConfirm = Bindings.ConfirmAssistantAdmissionNative as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    await expect(directPreview()).rejects.toThrow();
    await expect(directPreview(id, probeQ)).rejects.toThrow();
    await expect(desktop.previewAssistantAdmissionNative("probe_bad")).rejects.toThrow();
    for (const request of [
      probeQ, { ...reviewQ, probe_id: "probe_bad" }, { ...reviewQ, evidence_fingerprint: sha("4") },
      { ...reviewQ, config_digest: sha("5") }, { ...reviewQ, allow_model_send: true },
      Object.defineProperty({ ...reviewQ }, "review_digest", { get: access }),
    ]) await expect(directConfirm(request)).rejects.toThrow();
    await expect(directConfirm(reviewQ, undefined)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled();
    expect(byID).not.toHaveBeenCalled();
  });

  it.each(["http", "demo", "cached"])("%s 拒绝明确独立准入，不回退普通或演示模型入口", async mode => {
    if (mode === "cached") native();
    const fake = {
      PreviewAssistantAdmissionNative: vi.fn(), ConfirmAssistantAdmissionNative: vi.fn(), ReadAssistantAdmissionStatusNative: vi.fn(),
      ProbeProvider: vi.fn(), ConfirmProviderAdmission: vi.fn(),
    };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const cached = Bindings.PreviewAssistantAdmissionNative;
    delete host.__YIFOLD_HOST__;
    await expect(cached(id)).rejects.toThrow();
    await expect(desktop.confirmAssistantAdmissionNative(reviewQ)).rejects.toThrow();
    await expect(desktop.readAssistantAdmissionStatusNative(id)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("旧生成绑定缺少本次预览原方法，直接请求失败且不会发送或退回普通准入", async () => {
    native();
    vi.doMock(servicePath, async () => ({
      ...(await vi.importActual<Record<string, unknown>>(servicePath)), PreviewAssistantAdmissionNative: undefined,
    }));
    const { desktop } = await import("../desktop/client");
    await expect(desktop.previewAssistantAdmissionNative(id)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
