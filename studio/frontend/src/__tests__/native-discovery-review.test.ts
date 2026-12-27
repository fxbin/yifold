import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { DiscoveryReviewView, NativeDiscoveryChoiceRequest } from "../desktop/types";

const fixture = vi.hoisted(() => {
  const id = "study_" + "a".repeat(64);
  const digest = "sha256:" + "b".repeat(64);
  const dismissedDigest = "sha256:" + "c".repeat(64);
  const reopenedDigest = "sha256:" + "d".repeat(64);
  const report = {
    id, phase: "awaiting_choice", choice_revision: 0, report_digest: digest,
    input: { trial: "paper", evidence: [{ id: "evidence", kind: "case", text: "虚构纸卡", recorded_at: "2030-01-01T00:00:00Z" }] },
    options: [{ title: "纸卡", customer: "虚构家长", claim: "假设", experiment: "模拟", success: "愿意试用", stop: "无人愿意", case_id: "evidence", signal_id: "s" }],
    reviews: [{ title: "纸卡", verdict: "test", objection: "反例", gap: "未核实实际需求", counterexample_id: "c" }],
    eligibility: "current", can_dismiss: true, can_reopen: false,
  } satisfies DiscoveryReviewView;
  return { id, digest, dismissedDigest, reopenedDigest, report };
});
const raw = vi.hoisted(() => ({
  Health: vi.fn(async () => ({ ok: true })),
  ReadDiscoveryReportNative: vi.fn(async (_id: string): Promise<DiscoveryReviewView> => fixture.report),
  ChooseDiscoveryNative: vi.fn(async (q: NativeDiscoveryChoiceRequest): Promise<DiscoveryReviewView> =>
    q.action === "dismiss"
      ? { ...fixture.report, phase: "dismissed", choice_revision: 1, choice_reason: "not_now", report_digest: fixture.dismissedDigest, can_dismiss: false, can_reopen: true }
      : { ...fixture.report, choice_revision: 2, report_digest: fixture.reopenedDigest }),
}));
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js", () => raw);

type BridgeGlobals = {
  _wails?: unknown;
  wails?: unknown;
  __YIFOLD_HOST__?: string;
  __YIFOLD_BRIDGE__?: unknown;
  __YIFOLD_FORCE_DEMO__?: boolean;
};
const win = window as unknown as BridgeGlobals;
function clearGlobals() {
  delete win._wails;
  delete win.wails;
  delete win.__YIFOLD_HOST__;
  delete win.__YIFOLD_BRIDGE__;
  delete win.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({}, "", "/");
}
const dismiss: NativeDiscoveryChoiceRequest = {
  id: fixture.id, action: "dismiss", reason: "not_now", expected_revision: 0, confirm: fixture.digest,
};
const reopen: NativeDiscoveryChoiceRequest = {
  id: fixture.id, action: "reopen", expected_revision: 1, confirm: fixture.dismissedDigest,
};

describe("原生探索报告及显式搁置/重开桥接", () => {
  beforeEach(() => {
    vi.resetModules();
    vi.clearAllMocks();
    clearGlobals();
  });
  afterEach(clearGlobals);

  it("原生冷读窄报告，仅明确点击才按初始零版本和当前摘要传递选择", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeDiscoveryReviewAvailable()).toBe(true);
    const review = await desktop.readDiscoveryReportNative(fixture.id);
    expect(review).toEqual(fixture.report);
    expect(review.choice_revision).toBe(0);
    expect(raw.ReadDiscoveryReportNative).toHaveBeenCalledWith(fixture.id);
    expect(raw.ReadDiscoveryReportNative).toHaveBeenCalledTimes(1);
    expect(raw.ChooseDiscoveryNative).not.toHaveBeenCalled();
    const dismissed = await desktop.chooseDiscoveryNative(dismiss);
    expect(dismissed.report_digest).toBe(fixture.dismissedDigest);
    expect(dismissed.choice_revision).toBe(1);
    expect(raw.ChooseDiscoveryNative).toHaveBeenNthCalledWith(1, dismiss);
    const reopened = await desktop.chooseDiscoveryNative(reopen);
    expect(reopened.report_digest).toBe(fixture.reopenedDigest);
    expect(reopened.choice_revision).toBe(2);
    expect(raw.ChooseDiscoveryNative).toHaveBeenNthCalledWith(2, reopen);
    expect(raw.ChooseDiscoveryNative).toHaveBeenCalledTimes(2);
    expect(raw.ReadDiscoveryReportNative).toHaveBeenCalledTimes(1);
  });

  it("未完成报告保留无摘要及禁用动作，不自行推断结果", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    const incomplete: DiscoveryReviewView = {
      ...fixture.report, phase: "proposal_stopped", eligibility: "incomplete",
      report_digest: undefined, input: { trial: "", evidence: null }, options: null, reviews: null,
      can_dismiss: false, can_reopen: false,
    };
    raw.ReadDiscoveryReportNative.mockResolvedValueOnce(incomplete);
    expect(await desktop.readDiscoveryReportNative(fixture.id)).toEqual(incomplete);
    expect(raw.ChooseDiscoveryNative).not.toHaveBeenCalled();
  });

  it("拒绝无效编号、缺失/不精确版本、摘要、动作及原因，不接触原生绑定", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    await expect(desktop.readDiscoveryReportNative("../other")).rejects.toThrow();
    await expect(Bindings.ReadDiscoveryReportNative("study_" + "A".repeat(64))).rejects.toThrow();
    await expect(Bindings.ReadDiscoveryReportNative(fixture.id + "\n")).rejects.toThrow();
    const invalid: unknown[] = [
      { ...dismiss, id: "study_bad" },
      { ...dismiss, expected_revision: undefined },
      { ...dismiss, expected_revision: null },
      { ...dismiss, expected_revision: -1 },
      { ...dismiss, expected_revision: 1.5 },
      { ...dismiss, expected_revision: NaN },
      { ...dismiss, expected_revision: Infinity },
      { ...dismiss, expected_revision: Number.MAX_SAFE_INTEGER },
      { ...dismiss, expected_revision: Number.MAX_SAFE_INTEGER + 1 },
      { ...dismiss, confirm: undefined },
      { ...dismiss, confirm: "sha256:wrong" },
      { ...dismiss, confirm: fixture.digest + "\n" },
      { ...dismiss, action: "adopt" },
      { ...dismiss, reason: undefined },
      { ...dismiss, reason: "free text" },
      { ...reopen, reason: "not_now" },
      { ...reopen, reason: "" },
      { ...dismiss, workspace: "/other" },
    ];
    for (const q of invalid) {
      await expect(desktop.chooseDiscoveryNative(q as NativeDiscoveryChoiceRequest)).rejects.toThrow();
      await expect(Bindings.ChooseDiscoveryNative(q as NativeDiscoveryChoiceRequest)).rejects.toThrow();
    }
    const access = vi.fn(() => fixture.digest);
    const q = { ...dismiss };
    Object.defineProperty(q, "confirm", { enumerable: true, get: access });
    await expect(Bindings.ChooseDiscoveryNative(q)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled();
    expect(raw.ReadDiscoveryReportNative).not.toHaveBeenCalled();
    expect(raw.ChooseDiscoveryNative).not.toHaveBeenCalled();
  });

  it("仅接收精确数据属性，拒绝非普通对象但支持无原型的普通数据对象", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { Bindings } = await import("../desktop/wails-api");
    const nonPlain = Object.assign(Object.create({ workspace: "/other" }), dismiss) as NativeDiscoveryChoiceRequest;
    await expect(Bindings.ChooseDiscoveryNative(nonPlain)).rejects.toThrow();
    expect(raw.ChooseDiscoveryNative).not.toHaveBeenCalled();
    const plain = Object.assign(Object.create(null), dismiss) as NativeDiscoveryChoiceRequest;
    await Bindings.ChooseDiscoveryNative(plain);
    expect(raw.ChooseDiscoveryNative).toHaveBeenCalledWith(dismiss);
    expect(raw.ChooseDiscoveryNative).toHaveBeenCalledTimes(1);
  });

  it.each(["http", "demo"] as const)("%s 模式客户端与直接绑定均拒绝调用", async (mode) => {
    const fake = { ReadDiscoveryReportNative: vi.fn(), ChooseDiscoveryNative: vi.fn() };
    if (mode === "demo") win.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings, bridgeMode } = await import("../desktop/wails-api");
    expect(bridgeMode()).toBe(mode);
    expect(desktop.nativeDiscoveryReviewAvailable()).toBe(false);
    await expect(desktop.readDiscoveryReportNative(fixture.id)).rejects.toThrow();
    await expect(desktop.chooseDiscoveryNative(dismiss)).rejects.toThrow();
    await expect(Bindings.ReadDiscoveryReportNative(fixture.id)).rejects.toThrow();
    await expect(Bindings.ChooseDiscoveryNative(dismiss)).rejects.toThrow();
    expect(fake.ReadDiscoveryReportNative).not.toHaveBeenCalled();
    expect(fake.ChooseDiscoveryNative).not.toHaveBeenCalled();
    expect(raw.ReadDiscoveryReportNative).not.toHaveBeenCalled();
    expect(raw.ChooseDiscoveryNative).not.toHaveBeenCalled();
  });

  it("缓存函数逐次检查宿主，后端拒绝不自动重试或重新打开", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { desktop, DesktopError } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const cached = Bindings.ChooseDiscoveryNative;
    raw.ChooseDiscoveryNative.mockRejectedValueOnce({ code: "conflict", message: "选择版本已变" });
    await expect(desktop.chooseDiscoveryNative(dismiss)).rejects.toBeInstanceOf(DesktopError);
    expect(raw.ChooseDiscoveryNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadDiscoveryReportNative).not.toHaveBeenCalled();
    delete win.__YIFOLD_HOST__;
    await expect(cached(reopen)).rejects.toThrow();
    expect(raw.ChooseDiscoveryNative).toHaveBeenCalledTimes(1);
  });
});
