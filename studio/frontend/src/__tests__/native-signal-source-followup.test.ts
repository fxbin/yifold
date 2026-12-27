import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { NativeBoundSignalSourceRequest, NativeSignalFollowupRequest } from "../desktop/types";

const raw = vi.hoisted(() => ({
  Health: vi.fn(async () => ({ ok: true })),
  ReadSignalSourceHintNative: vi.fn(async (id: string, revision: number) => ({
    id, revision, url: "https://example.org/course", match: "报名", check_started_at: "2030-01-01T00:00:00Z",
    digest: "sha256:change", until: "2030-01-01T01:00:00Z",
  })),
  ReadBoundSignalSourceNative: vi.fn(async (q: NativeBoundSignalSourceRequest) => ({
    observed_at: "2030-01-01T00:01:00Z",
    entry: { kind: "signal", text: "合成摘录", source: "https://example.org/course" },
    digest: "sha256:source", ...(q.confirm ? { record_id: "signal-record" } : {}),
  })),
  PrepareSignalFollowupNative: vi.fn(async (q: NativeSignalFollowupRequest) => ({
    id: "followup_receipt", digest: "sha256:todo", decision_version: q.decision_version, due: q.due,
    text: q.text, state: q.confirm ? "created" : "preview", ...(q.confirm ? { todo_id: "todo" } : {}),
  })),
  ReadSignalFollowupStatusNative: vi.fn(async (id: string) => ({
    id, digest: "sha256:todo", state: "created", decision_version: 1, due: "2030-01-01T00:30:00Z", todo_id: "todo", todo_status: "open",
  })),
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
const sourceRequest: NativeBoundSignalSourceRequest = { id: "mandate", revision: 3 };
const followup: NativeSignalFollowupRequest = {
  id: "mandate", revision: 3, intent_id: "intent", constraint_id: "constraint", signal_id: "signal",
  decision_version: 1, text: "核对报名适用条件", due: "2030-01-01T00:30:00Z",
};

describe("原生绑定来源与本地跟进桥接", () => {
  beforeEach(() => {
    vi.resetModules();
    vi.clearAllMocks();
    clearGlobals();
  });
  afterEach(clearGlobals);

  it("原生逐次显式打开来源提示、摘录预览和确认，不自动发送下一步", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeSignalReviewAvailable()).toBe(true);
    const hint = await desktop.readSignalSourceHintNative(sourceRequest.id, sourceRequest.revision);
    expect(hint.url).toBe("https://example.org/course");
    expect(hint.match).toBe("报名");
    expect(raw.ReadSignalSourceHintNative).toHaveBeenCalledWith("mandate", 3);
    expect(raw.ReadSignalSourceHintNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadBoundSignalSourceNative).not.toHaveBeenCalled();
    const preview = await desktop.readBoundSignalSourceNative(sourceRequest);
    expect(preview.record_id).toBeUndefined();
    expect(preview.entry.source).toBe(hint.url);
    expect(raw.ReadBoundSignalSourceNative).toHaveBeenCalledWith(sourceRequest);
    expect(raw.ReadBoundSignalSourceNative).toHaveBeenCalledTimes(1);
    const explicit = { ...sourceRequest, confirm: preview.digest };
    const result = await desktop.readBoundSignalSourceNative(explicit);
    expect(result.record_id).toBe("signal-record");
    expect(raw.ReadBoundSignalSourceNative).toHaveBeenNthCalledWith(2, explicit);
    expect(raw.ReadBoundSignalSourceNative).toHaveBeenCalledTimes(2);
    expect(raw.PrepareSignalFollowupNative).not.toHaveBeenCalled();
  });

  it("原生跟进仅传递所选决定版本、明确待办文字和绝对时间，确认与冷读分离", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    const preview = await desktop.prepareSignalFollowupNative(followup);
    expect(preview.state).toBe("preview");
    expect(preview.todo_id).toBeUndefined();
    expect(raw.PrepareSignalFollowupNative).toHaveBeenCalledTimes(1);
    const confirm = { ...followup, confirm: preview.digest };
    const saved = await desktop.prepareSignalFollowupNative(confirm);
    expect(raw.PrepareSignalFollowupNative).toHaveBeenNthCalledWith(1, followup);
    expect(raw.PrepareSignalFollowupNative).toHaveBeenNthCalledWith(2, confirm);
    expect(saved.todo_id).toBe("todo");
    const status = await desktop.readSignalFollowupStatusNative(saved.id);
    expect(raw.ReadSignalFollowupStatusNative).toHaveBeenCalledWith(saved.id);
    expect(raw.ReadSignalFollowupStatusNative).toHaveBeenCalledTimes(1);
    expect(status.text).toBeUndefined();
    expect(raw.PrepareSignalFollowupNative).toHaveBeenCalledTimes(2);
    expect(raw.ReadBoundSignalSourceNative).not.toHaveBeenCalled();
  });

  it("原生客户端与直接绑定拒绝附带 URL、匹配词、目录等未经许可的请求字段", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const forgedSource = { ...sourceRequest, url: "https://example.org/unselected", match: "other" };
    const forgedFollowup = { ...followup, state_dir: "/another", role: "other" };
    await expect(desktop.readBoundSignalSourceNative(forgedSource)).rejects.toThrow();
    await expect(Bindings.ReadBoundSignalSourceNative(forgedSource)).rejects.toThrow();
    await expect(desktop.prepareSignalFollowupNative(forgedFollowup)).rejects.toThrow();
    await expect(Bindings.PrepareSignalFollowupNative(forgedFollowup)).rejects.toThrow();
    expect(raw.ReadBoundSignalSourceNative).not.toHaveBeenCalled();
    expect(raw.PrepareSignalFollowupNative).not.toHaveBeenCalled();
  });

  it("原生请求必须为精确普通对象、具有必需字段及可精确表示的正整数版本", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { Bindings } = await import("../desktop/wails-api");
    const missing = { id: sourceRequest.id } as NativeBoundSignalSourceRequest;
    await expect(Bindings.ReadBoundSignalSourceNative(missing)).rejects.toThrow();
    for (const revision of [0, -1, 1.5, NaN, Infinity, Number.MAX_SAFE_INTEGER + 1]) {
      await expect(Bindings.ReadSignalSourceHintNative("mandate", revision)).rejects.toThrow();
      await expect(Bindings.ReadBoundSignalSourceNative({ ...sourceRequest, revision })).rejects.toThrow();
    }
    const missingDecisionVersion = { ...followup, decision_version: undefined } as unknown as NativeSignalFollowupRequest;
    await expect(Bindings.PrepareSignalFollowupNative(missingDecisionVersion)).rejects.toThrow();
    await expect(Bindings.PrepareSignalFollowupNative({ ...followup, decision_version: 0 })).rejects.toThrow();
    await expect(Bindings.PrepareSignalFollowupNative({ ...followup, due: "" })).rejects.toThrow();
    await expect(Bindings.ReadSignalFollowupStatusNative("")).rejects.toThrow();
    const accessor = vi.fn(() => "sha256:unexpected");
    const withAccessor = { ...sourceRequest };
    Object.defineProperty(withAccessor, "confirm", { enumerable: true, get: accessor });
    await expect(Bindings.ReadBoundSignalSourceNative(withAccessor)).rejects.toThrow();
    expect(accessor).not.toHaveBeenCalled();
    const nonPlain = Object.create({ role: "other" }, {
      id: { value: sourceRequest.id, enumerable: true },
      revision: { value: sourceRequest.revision, enumerable: true },
    }) as NativeBoundSignalSourceRequest;
    await expect(Bindings.ReadBoundSignalSourceNative(nonPlain)).rejects.toThrow();
    expect(raw.ReadSignalSourceHintNative).not.toHaveBeenCalled();
    expect(raw.ReadBoundSignalSourceNative).not.toHaveBeenCalled();
    expect(raw.PrepareSignalFollowupNative).not.toHaveBeenCalled();
    expect(raw.ReadSignalFollowupStatusNative).not.toHaveBeenCalled();
    const plain = Object.assign(Object.create(null), sourceRequest) as NativeBoundSignalSourceRequest;
    await Bindings.ReadBoundSignalSourceNative(plain);
    expect(raw.ReadBoundSignalSourceNative).toHaveBeenCalledWith(sourceRequest);
    expect(raw.ReadBoundSignalSourceNative).toHaveBeenCalledTimes(1);
  });

  it.each(["http", "demo"] as const)("%s 客户端与直接绑定都不接触真实或演示桥", async (mode) => {
    const fake = {
      ReadSignalSourceHintNative: vi.fn(),
      ReadBoundSignalSourceNative: vi.fn(),
      PrepareSignalFollowupNative: vi.fn(),
      ReadSignalFollowupStatusNative: vi.fn(),
    };
    if (mode === "demo") win.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings, bridgeMode } = await import("../desktop/wails-api");
    expect(bridgeMode()).toBe(mode);
    await expect(desktop.readSignalSourceHintNative("mandate", 3)).rejects.toThrow();
    await expect(desktop.readBoundSignalSourceNative(sourceRequest)).rejects.toThrow();
    await expect(desktop.prepareSignalFollowupNative(followup)).rejects.toThrow();
    await expect(desktop.readSignalFollowupStatusNative("receipt")).rejects.toThrow();
    await expect(Bindings.ReadSignalSourceHintNative("mandate", 3)).rejects.toThrow();
    await expect(Bindings.ReadBoundSignalSourceNative(sourceRequest)).rejects.toThrow();
    await expect(Bindings.PrepareSignalFollowupNative(followup)).rejects.toThrow();
    await expect(Bindings.ReadSignalFollowupStatusNative("receipt")).rejects.toThrow();
    for (const f of Object.values(fake)) expect(f).not.toHaveBeenCalled();
    expect(raw.ReadSignalSourceHintNative).not.toHaveBeenCalled();
    expect(raw.ReadBoundSignalSourceNative).not.toHaveBeenCalled();
    expect(raw.PrepareSignalFollowupNative).not.toHaveBeenCalled();
    expect(raw.ReadSignalFollowupStatusNative).not.toHaveBeenCalled();
  });

  it("缓存绑定逐次检查宿主，后端失败不自动重试或改用其他桥", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { desktop, DesktopError } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const cached = Bindings.ReadBoundSignalSourceNative;
    raw.PrepareSignalFollowupNative.mockRejectedValueOnce({ code: "conflict", message: "跟进未确认" });
    await expect(desktop.prepareSignalFollowupNative({ ...followup, confirm: "sha256:todo" })).rejects.toBeInstanceOf(DesktopError);
    expect(raw.PrepareSignalFollowupNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadSignalFollowupStatusNative).not.toHaveBeenCalled();
    delete win.__YIFOLD_HOST__;
    await expect(cached(sourceRequest)).rejects.toThrow();
    expect(raw.ReadBoundSignalSourceNative).not.toHaveBeenCalled();
  });
});
