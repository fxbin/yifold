import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 冻结实际生成 ABI 的 Service 方法编号，仅替换 Wails Call.ByID；回执是隔离合成数据。
const byID = vi.hoisted(() => vi.fn<(...args: unknown[]) => Promise<unknown>>());
vi.mock("@wailsio/runtime", () => ({ Call: { ByID: byID }, CancellablePromise: Promise }));

type Host = { _wails?: unknown; wails?: unknown; __YIFOLD_HOST__?: string; __YIFOLD_BRIDGE__?: unknown; __YIFOLD_FORCE_DEMO__?: boolean };
const host = window as unknown as Host;
function reset() {
  delete host._wails;
  delete host.wails;
  delete host.__YIFOLD_HOST__;
  delete host.__YIFOLD_BRIDGE__;
  delete host.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({}, "", "/");
}

const sha = (c: string) => "sha256:" + c.repeat(64);
const id = (prefix: string, n: number, c: string) => prefix + "_" + n + "_" + c.repeat(22);
const q = {
  workspace: "/private/tmp/synthetic goal memory", workspace_hash: sha("1"),
  run_id: id("run", 20, "a"), creation_seq: 1, creation_event_hash: "b".repeat(64),
};
const reference = {
  source_task_id: id("task", 10, "a"), source_task_revision: 4, source_review_run_id: id("run", 12, "b"),
  source_criterion_id: "shared-regression", source_evidence_sha256: sha("2"),
  target_task_id: id("task", 15, "c"), target_workflow_id: "wf_reviewed_limit_" + "c".repeat(64),
  target_prepared_revision: 2, candidate_id: "mem_" + "d".repeat(64),
  expires_at: "2027-01-26T13:19:13.426842Z", reference_digest: sha("3"), material_sha256: sha("4"),
  material_bytes: 2786, previous_sequence_digest: sha("5"), current_sequence_digest: sha("6"),
  accepted_prefix: 1, statement_sha256: sha("7"), wire_proof: "not_bound_to_material",
};
const envelope = { workspace_hash: q.workspace_hash, run_id: q.run_id, creation_seq: q.creation_seq, creation_event_hash: q.creation_event_hash };
const receipt = { ...envelope, status: "recorded", reference };
const absent = { ...envelope, status: "not_applicable" };
const rawPath = "../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
const availableID = 4151109928;
const readID = 3049724143;
const native = () => { host.__YIFOLD_HOST__ = "wails"; };
const reply = (value: unknown) => { byID.mockResolvedValueOnce(true); byID.mockResolvedValueOnce(value); };

describe("原生历史参考 Run 创建回执的独立冷核对", () => {
  beforeEach(() => { reset(); vi.resetModules(); byID.mockReset(); byID.mockRejectedValue(new Error("意外 RPC")); });
  afterEach(() => { reset(); vi.doUnmock(rawPath); });

  it("真实原生能力门和一次明确原号冷读；两种状态均不宣称发送、现时记忆有效或验收", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeGoalWorkerMemoryReceiptAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);
    expect(await desktop.goalWorkerMemoryReceiptAvailable()).toBe(true);
    reply(receipt);
    expect(await desktop.readGoalWorkerMemoryReceiptNative(q)).toEqual(receipt);
    reply(absent);
    expect(await desktop.readGoalWorkerMemoryReceiptNative(q)).toEqual(absent);
    expect(byID.mock.calls).toEqual([[availableID], [availableID], [readID, q], [availableID], [readID, q]]);
  });

  it.each(["http", "demo", "cached"])("%s 禁止冷核对和回退", async mode => {
    if (mode === "cached") native();
    const demo = { ReadGoalWorkerMemoryReceiptNative: vi.fn(), NativeGoalWorkerMemoryReceiptAvailable: vi.fn() };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = demo;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativeGoalWorkerMemoryReceiptAvailable()).toBe(false);
    expect(await desktop.goalWorkerMemoryReceiptAvailable()).toBe(false);
    await expect(desktop.readGoalWorkerMemoryReceiptNative(q)).rejects.toThrow();
    await expect(Bindings.ReadGoalWorkerMemoryReceiptNative(q)).rejects.toThrow();
    await expect(Bindings.NativeGoalWorkerMemoryReceiptAvailable()).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    expect(demo.ReadGoalWorkerMemoryReceiptNative).not.toHaveBeenCalled();
    expect(demo.NativeGoalWorkerMemoryReceiptAvailable).not.toHaveBeenCalled();
  });

  it("假能力值或不支持的宿主拒绝，未触及原读操作", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false);
    expect(await desktop.goalWorkerMemoryReceiptAvailable()).toBe(false);
    for (const state of [false, "true", 1, null, {}]) {
      const count = byID.mock.calls.length;
      byID.mockResolvedValueOnce(state);
      await expect(desktop.readGoalWorkerMemoryReceiptNative(q)).rejects.toThrow();
      expect(byID.mock.calls.slice(count)).toEqual([[availableID]]);
    }
  });

  it("确认精确五自有字段，禁止状态目录、任意路径、材料引用、目标、正文和错创建坐标", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const accessor = vi.fn();
    const invalid = [
      null, [], Object.create(q), Object.defineProperty({...q}, "run_id", {get: accessor}),
      Object.defineProperty({...q}, "run_id", {enumerable: false}), {...q, [Symbol()]: true},
      ...Object.keys(q).map(key => { const copy = {...q} as Record<string, unknown>; delete copy[key]; return copy; }),
      ...[
        {state_dir: "/tmp/hidden"}, {path: "/tmp/raw"}, {ref: sha("a")}, {target_task_id: reference.target_task_id},
        {source: "secret"}, {material: "raw"}, {allow_memory_send: true}, {workspace: "relative"},
        {workspace: "/tmp/../work"}, {workspace: "/tmp//work"}, {workspace: "/tmp/work/"},
        {workspace: "/tmp/work\n"}, {workspace_hash: "a".repeat(64)}, {workspace_hash: sha("A")}, {workspace_hash: sha("0")},
        {run_id: reference.source_task_id}, {run_id: q.run_id + "\n"}, {creation_seq: 0},
        {creation_seq: 2}, {creation_seq: "1"}, {creation_event_hash: sha("a")}, {creation_event_hash: "A".repeat(64)},
        {creation_event_hash: "0".repeat(64)}, {creation_event_hash: q.creation_event_hash + "\n"},
      ].map(part => ({...q, ...part})),
    ];
    for (const invoke of [desktop.readGoalWorkerMemoryReceiptNative, Bindings.ReadGoalWorkerMemoryReceiptNative] as Array<(...args: unknown[]) => Promise<unknown>>) {
      await expect(invoke()).rejects.toThrow();
      await expect(invoke(q, {})).rejects.toThrow();
      for (const value of invalid) await expect(invoke(value)).rejects.toThrow();
    }
    await expect((Bindings.NativeGoalWorkerMemoryReceiptAvailable as (...args: unknown[]) => Promise<unknown>)(undefined)).rejects.toThrow();
    expect(accessor).not.toHaveBeenCalled();
    expect(byID).not.toHaveBeenCalled();
  });

  it("只接受与原坐标相同的已记录窄元数据；拒绝假证明、其他编号、错误摘要、时间、正文和状态", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const accessor = vi.fn();
    const invalidReference = [
      null, [], Object.create(reference), Object.defineProperty({...reference}, "material_bytes", {get: accessor}),
      ...Object.keys(reference).map(key => { const copy = {...reference} as Record<string, unknown>; delete copy[key]; return copy; }),
      ...[
        {source_task_id: reference.target_task_id}, {source_task_id: q.run_id}, {source_task_revision: 0},
        {source_task_revision: Number.MAX_SAFE_INTEGER+1}, {source_review_run_id: q.run_id},
        {source_criterion_id: "bad criterion"}, {source_criterion_id: "ok\n"}, {source_criterion_id: "a".repeat(65)},
        {source_evidence_sha256: "a".repeat(64)}, {target_workflow_id: reference.target_task_id},
        {target_workflow_id: "wf_parallel_v2_" + "f".repeat(64)}, {target_workflow_id: "wf_reviewed_limit_"+"0".repeat(64)},
        {target_prepared_revision: 1}, {target_prepared_revision: 1.5}, {candidate_id: "item_"+"f".repeat(64)}, {candidate_id: "mem_"+"A".repeat(64)},
        {candidate_id: "mem_"+"0".repeat(64)},
        {expires_at: "2027-02-30T00:00:00Z"}, {expires_at: "2027-01-26T00:00:00+00:00"}, {expires_at: "2027-01-26T00:00:00Z\n"},
        {reference_digest: sha("0")}, {material_sha256: "bad"}, {material_bytes: 0}, {material_bytes: 16385},
        {material_bytes: 1.5}, {previous_sequence_digest: reference.current_sequence_digest},
        {accepted_prefix: 0}, {accepted_prefix: 32}, {statement_sha256: sha("A")}, {wire_proof: "verified"},
        {statement: "原文"}, {material: "raw"}, {active: true}, {current_status: "active"}, {api_key: "secret"},
      ].map(part => ({ ...reference, ...part })),
    ];
    const invalid = [
      null, {}, Object.create(receipt), Object.defineProperty({...receipt}, "status", {get: accessor}),
      ...Object.keys(receipt).map(key => { const copy = {...receipt} as Record<string, unknown>; delete copy[key]; return copy; }),
      ...[
        {workspace_hash: sha("8")}, {run_id: reference.source_review_run_id}, {creation_seq: 2},
        {creation_event_hash: "f".repeat(64)}, {status: "unconfirmed"}, {status: "not_applicable"},
        {prior_context: "raw"}, {current_status: "active"}, {accepted: true}, {sent: true},
      ].map(part => ({ ...receipt, ...part })),
      ...invalidReference.map(value => ({...receipt, reference: value})),
      {...absent, reference: null}, {...absent, wire_proof: "verified"},
    ];
    for (const value of invalid) {
      const count = byID.mock.calls.length;
      reply(value);
      await expect(desktop.readGoalWorkerMemoryReceiptNative(q)).rejects.toThrow();
      expect(byID.mock.calls.slice(count)).toEqual([[availableID], [readID, q]]);
    }
    expect(accessor).not.toHaveBeenCalled();
    const ordinary = { ...receipt, reference: { ...reference, target_workflow_id: id("wf", 41, "e"), expires_at: "2020-01-01T00:00:00Z" } };
    reply(ordinary);
    expect(await desktop.readGoalWorkerMemoryReceiptNative(q)).toEqual(ordinary);
  });

  it("等待能力探测期间冻结原请求；连接变化拒绝读取，不转向其他宿主", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    byID.mockResolvedValueOnce(receipt);
    const input = {...q};
    const pending = desktop.readGoalWorkerMemoryReceiptNative(input);
    input.run_id = reference.source_review_run_id;
    input.creation_event_hash = "f".repeat(64);
    resolve(true);
    expect(await pending).toEqual(receipt);
    expect(byID.mock.calls[1][1]).toEqual(q);

    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const stale = desktop.readGoalWorkerMemoryReceiptNative(q);
    delete host.__YIFOLD_HOST__;
    resolve(true);
    await expect(stale).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(3);
  });

  it("原冷核对错误仅传播，不重试、不发送材料、不自动接受", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(true);
    byID.mockRejectedValueOnce(new Error("创建锚已改变"));
    await expect(desktop.readGoalWorkerMemoryReceiptNative(q)).rejects.toThrow("创建锚已改变");
    expect(byID.mock.calls).toEqual([[availableID], [readID, q]]);
  });

  it.each(["Health", "NativeGoalWorkerMemoryReceiptAvailable", "ReadGoalWorkerMemoryReceiptNative"])("旧宿主缺 %s 不能显示或回退", async missing => {
    native();
    vi.doMock(rawPath, async () => ({...(await vi.importActual<Record<string, unknown>>(rawPath)), [missing]: undefined}));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeGoalWorkerMemoryReceiptAvailable()).toBe(false);
    expect(await desktop.goalWorkerMemoryReceiptAvailable()).toBe(false);
    await expect(desktop.readGoalWorkerMemoryReceiptNative(q)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
