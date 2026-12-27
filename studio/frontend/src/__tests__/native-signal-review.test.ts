import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { NativeSignalDecisionRequest, NativeSignalReviewRequest } from "../desktop/types";

const raw = vi.hoisted(() => ({
  Health: vi.fn(async () => ({ ok: true })),
  ReadSignalReviewChoices: vi.fn(async (_id: string) => ({ id: "mandate", revision: 2, intents: [], constraints: [], signals: [] })),
  ReviewSignalNative: vi.fn(async (_request: unknown) => ({ id: "mandate", revision: 2, assessment: "insufficient_evidence" })),
  SignalDecisionStatusNative: vi.fn(async (_request: unknown) => ({ state: "missing", version: 0 })),
  DecideSignalNative: vi.fn(async (_request: unknown) => ({ id: "mandate", revision: 2, version: 1, saved: false })),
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

const selection: NativeSignalReviewRequest = {
  id: "mandate",
  revision: 2,
  intent_id: "intent",
  signal_id: "signal",
  constraint_id: "constraint",
};
const decision: NativeSignalDecisionRequest = {
  ...selection,
  choice: "follow_up",
  until: "2030-01-01T00:00:00Z",
  expected_version: 0,
};
const confirm = { ...decision, confirm: "sha256:synthetic" };

describe("原生公开信号审阅与决定桥接", () => {
  beforeEach(() => {
    vi.resetModules();
    vi.clearAllMocks();
    clearGlobals();
  });
  afterEach(clearGlobals);

  it("原生客户端发出精确选择、显式零版本及确认，不自动补全权限", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeSignalReviewAvailable()).toBe(true);
    expect(await desktop.readSignalReviewChoices(selection.id)).toEqual({ id: "mandate", revision: 2, intents: [], constraints: [], signals: [] });
    expect(await desktop.reviewSignalNative(selection)).toEqual({ id: "mandate", revision: 2, assessment: "insufficient_evidence" });
    expect(await desktop.signalDecisionStatusNative(selection)).toEqual({ state: "missing", version: 0 });
    await desktop.decideSignalNative(decision);
    await desktop.decideSignalNative(confirm);
    expect(raw.ReadSignalReviewChoices).toHaveBeenCalledWith(selection.id);
    expect(raw.ReadSignalReviewChoices).toHaveBeenCalledTimes(1);
    expect(raw.ReviewSignalNative).toHaveBeenCalledWith(selection);
    expect(raw.ReviewSignalNative).toHaveBeenCalledTimes(1);
    expect(raw.SignalDecisionStatusNative).toHaveBeenCalledWith(selection);
    expect(raw.SignalDecisionStatusNative).toHaveBeenCalledTimes(1);
    expect(raw.DecideSignalNative).toHaveBeenNthCalledWith(1, decision);
    expect(raw.DecideSignalNative).toHaveBeenNthCalledWith(2, confirm);
    expect(raw.DecideSignalNative).toHaveBeenCalledTimes(2);
    expect(decision).not.toHaveProperty("confirm");
  });

  it("原生后端拒绝不会变成成功或改走备用桥", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { desktop, DesktopError } = await import("../desktop/client");
    raw.DecideSignalNative.mockRejectedValueOnce({ code: "conflict", message: "决定已变化" });
    await expect(desktop.decideSignalNative(confirm)).rejects.toBeInstanceOf(DesktopError);
    expect(raw.DecideSignalNative).toHaveBeenCalledWith(confirm);
    expect(raw.DecideSignalNative).toHaveBeenCalledTimes(1);
  });

  it.each(["http", "demo"] as const)("非原生 %s 拒绝客户端和直接绑定，未调用任何桥", async (mode) => {
    const fake = {
      ReadSignalReviewChoices: vi.fn(async () => ({})),
      ReviewSignalNative: vi.fn(async () => ({})),
      SignalDecisionStatusNative: vi.fn(async () => ({})),
      DecideSignalNative: vi.fn(async () => ({})),
    };
    if (mode === "demo") win.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings, bridgeMode } = await import("../desktop/wails-api");
    expect(bridgeMode()).toBe(mode);
    expect(desktop.nativeSignalReviewAvailable()).toBe(false);
    await expect(desktop.readSignalReviewChoices(selection.id)).rejects.toThrow();
    await expect(desktop.reviewSignalNative(selection)).rejects.toThrow();
    await expect(desktop.signalDecisionStatusNative(selection)).rejects.toThrow();
    await expect(desktop.decideSignalNative(confirm)).rejects.toThrow();
    await expect(Bindings.ReadSignalReviewChoices(selection.id)).rejects.toThrow();
    await expect(Bindings.ReviewSignalNative(selection)).rejects.toThrow();
    await expect(Bindings.SignalDecisionStatusNative(selection)).rejects.toThrow();
    await expect(Bindings.DecideSignalNative(confirm)).rejects.toThrow();
    for (const f of Object.values(fake)) expect(f).not.toHaveBeenCalled();
    expect(raw.ReadSignalReviewChoices).not.toHaveBeenCalled();
    expect(raw.ReviewSignalNative).not.toHaveBeenCalled();
    expect(raw.SignalDecisionStatusNative).not.toHaveBeenCalled();
    expect(raw.DecideSignalNative).not.toHaveBeenCalled();
  });

  it("直接绑定在每次调用检查原生模式，不通过旧函数引用绕过", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { Bindings } = await import("../desktop/wails-api");
    const cached = Bindings.DecideSignalNative;
    delete win.__YIFOLD_HOST__;
    await expect(cached(confirm)).rejects.toThrow();
    expect(raw.DecideSignalNative).not.toHaveBeenCalled();
  });
});
