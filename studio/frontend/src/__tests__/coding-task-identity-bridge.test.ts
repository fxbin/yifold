import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 使用真实生成的 GetTask 与现有传输解析器，仅替换底层 Call.ByID。
// 显式演示是独立夹具，所有回执均为合成数据，不读取真实工作区。
const byID = vi.hoisted(() => vi.fn<(...args: unknown[]) => Promise<unknown>>());
vi.mock("@wailsio/runtime", () => ({
  Call: { ByID: byID },
  CancellablePromise: Promise,
}));

type Globals = {
  _wails?: unknown;
  wails?: unknown;
  __YIFOLD_HOST__?: string;
  __YIFOLD_BRIDGE__?: unknown;
  __YIFOLD_FORCE_DEMO__?: boolean;
};

const host = window as unknown as Globals;
function reset() {
  delete host._wails;
  delete host.wails;
  delete host.__YIFOLD_HOST__;
  delete host.__YIFOLD_BRIDGE__;
  delete host.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({}, "", "/");
}

const method = 1331074995;
const taskID = "task_123_" + "a".repeat(22);
const other = "task_234_" + "b".repeat(22);
const hash = "sha256:" + "c".repeat(64);

// 路径别名、相对路径和状态目录由服务端规范化；前端不从原串猜测哈希。
const q = {
  workspace: "/tmp/example alias/../workspace",
  state_dir: "/tmp/example state/./user",
  task_id: taskID,
};
const detail = {
  id: taskID, schema_version: 1, workspace_hash: hash, revision: 7,
  state: "active", definition: { goal: "合成工程目标 A", acceptance: [] },
  assignments: [],
};
const wrong = {
  ...detail, id: other,
  definition: { goal: "同修订的其他任务 B", acceptance: [] },
};

describe("Coding GetTask 原编号跨传输绑定", () => {
  beforeEach(() => {
    reset();
    vi.resetModules();
    byID.mockReset();
    byID.mockRejectedValue(new Error("意外的 RPC"));
  });
  afterEach(reset);

  it.each(["native", "http"] as const)("%s 真实生成 ABI 拒绝同修订错误任务，不重读或落回其他通道", async mode => {
    if (mode === "native") host.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(wrong);

    await expect(desktop.getTask(q)).rejects.toThrow();
    expect(byID.mock.calls).toEqual([[method, q]]);
  });

  it.each(["native", "http"] as const)("%s 同 ID 的新修订获准读取，保留原 workspace/state_dir 及旧缺 hash 响应", async mode => {
    if (mode === "native") host.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    const newer = { ...detail, revision: 9 };
    byID.mockResolvedValueOnce(newer);
    expect(await desktop.getTask(q)).toEqual(newer);

    const q2 = { workspace: "C:\\synthetic\\linked project", task_id: taskID };
    const { workspace_hash: _hash, ...legacy } = detail;
    byID.mockResolvedValueOnce(legacy);
    expect(await desktop.getTask(q2)).toEqual(legacy);
    expect(byID.mock.calls).toEqual([[method, q], [method, q2]]);
  });

  it("显式注入演示 GetTask 合法可读，错误 ID 拒绝且无真实 Wails 传输", async () => {
    const fake = vi.fn().mockResolvedValueOnce(detail).mockResolvedValueOnce(wrong);
    host.__YIFOLD_BRIDGE__ = { GetTask: fake };
    const { desktop } = await import("../desktop/client");

    expect(await desktop.getTask(q)).toEqual(detail);
    await expect(desktop.getTask(q)).rejects.toThrow();
    expect(fake.mock.calls).toEqual([[q], [q]]);
    expect(byID).not.toHaveBeenCalled();
  });

  it("发出请求时固定原任务 ID 与路径，调用方后续改 DTO 不能认领另一任务", async () => {
    host.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    let settle!: (v: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { settle = r; }));
    const mutable = { ...q };
    const pending = desktop.getTask(mutable);
    expect(byID.mock.calls).toEqual([[method, q]]);

    mutable.task_id = other;
    mutable.workspace = "/tmp/unrelated";
    settle(wrong);
    await expect(pending).rejects.toThrow();
    expect(byID.mock.calls).toEqual([[method, q]]);
  });

  it("无 ID、错误修订、明确出现的坏 hash 不被当作任务；不修正请求或增加 RPC", async () => {
    host.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    const { id: _id, ...missing } = detail;
    const invalid = [
      null, missing, { ...detail, id: "" }, { ...detail, id: 1 },
      ...[0, -1, 1.5, Number.MAX_SAFE_INTEGER + 1, NaN, "7", null]
        .map(revision => ({ ...detail, revision })),
      ...["", "a".repeat(64), "sha256:bad", "SHA256:" + "a".repeat(64), "sha256:" + "A".repeat(64),
        "sha256:" + "a".repeat(64) + "\n", null, 42]
        .map(workspace_hash => ({ ...detail, workspace_hash })),
    ];
    for (const reply of invalid) {
      const count = byID.mock.calls.length;
      byID.mockResolvedValueOnce(reply);
      await expect(desktop.getTask(q)).rejects.toThrow();
      expect(byID.mock.calls.slice(count)).toEqual([[method, q]]);
    }
  });

  it("真实传输错误照旧传播一次，不补 GetTask、不触发任务控制", async () => {
    const { desktop } = await import("../desktop/client");
    const error = new Error("后端拒绝任务读取");
    // 延续既有 HTTP bridge 的后端错误判定，区别连接失败。
    (error as Error & { cause?: unknown }).cause = null;
    byID.mockRejectedValueOnce(error);
    await expect(desktop.getTask(q)).rejects.toThrow(error.message);
    expect(byID.mock.calls).toEqual([[method, q]]);

    byID.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    await expect(desktop.getTask(q)).rejects.toThrow(/桌面后端不可用/);
    expect(byID.mock.calls).toEqual([[method, q], [method, q]]);
  });
});
