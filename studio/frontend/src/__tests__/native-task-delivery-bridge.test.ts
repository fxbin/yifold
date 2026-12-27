import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 原生真实生成 ABI，仅替换 Call.ByID。合成回执不代表实际 Git/验证执行。
const byID = vi.hoisted(() => vi.fn<(...args: unknown[]) => Promise<unknown>>());
vi.mock("@wailsio/runtime", () => ({ Call: { ByID: byID }, CancellablePromise: Promise }));

type Host = { _wails?: unknown; wails?: unknown; __YIFOLD_HOST__?: string; __YIFOLD_BRIDGE__?: unknown; __YIFOLD_FORCE_DEMO__?: boolean };
const host = window as unknown as Host;
function reset() {
  delete host._wails; delete host.wails; delete host.__YIFOLD_HOST__;
  delete host.__YIFOLD_BRIDGE__; delete host.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({}, "", "/");
}

const sha = (c: string) => "sha256:" + c.repeat(64);
const id = (prefix: string, n: number, c: string) => prefix + "_" + n + "_" + c.repeat(22);
const q = {
  workspace: "/private/tmp/synthetic delivery", workspace_hash: sha("1"),
  task_id: id("task", 123, "a"), task_revision: 7, workflow_id: id("wf", 124, "b"),
  sequence: 15, head: "a".repeat(40),
};
const receipt = {
  head: q.head, tree: "b".repeat(40), parent: "c".repeat(40), workspace_observation: sha("2"),
  files: 3, bytes: 64, task_id: q.task_id, task_revision: q.task_revision,
  workflow_id: q.workflow_id, sequence: q.sequence, phase: "waiting_human",
  workspace_hash: q.workspace_hash, config_fingerprint: sha("3"), reviewed_plan_digest: sha("4"),
  definition_sha256: sha("5"), worker_run_id: id("run", 125, "c"), program_run_id: id("run", 126, "d"),
  review_run_id: id("run", 127, "e"), program_evidence_sha256: sha("6"),
  review_evidence_sha256: sha("7"), verification_digest: sha("8"),
};
const native = () => { host.__YIFOLD_HOST__ = "wails"; };
const reply = (value: unknown) => { byID.mockResolvedValueOnce(true); byID.mockResolvedValueOnce(value); };
const rawPath = "../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
// Wails 3.2.0 实际生成的两条 Service 方法编号。
const availableID = 3016051631;
const checkID = 4226657148;

describe("原生普通本地交付候选精确核对桥", () => {
  beforeEach(() => { reset(); vi.resetModules(); byID.mockReset(); byID.mockRejectedValue(new Error("意外 RPC")); });
  afterEach(() => { reset(); vi.doUnmock(rawPath); });

  it("本机显式核对仅通过真实ABI的能力门与一个原候选只读调用", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeTaskDeliveryCheckAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);
    expect(await desktop.taskDeliveryCheckAvailable()).toBe(true);
    reply(receipt);
    expect(await desktop.checkTaskDeliveryNative(q)).toEqual(receipt);
    const calls = byID.mock.calls;
    expect(calls).toEqual([[availableID],[availableID],[checkID,q]]);
  });

  it.each(["http", "demo", "cached"])("%s 禁止私有本地核对和能力回退", async mode => {
    if (mode === "cached") native();
    const demo = { CheckTaskDeliveryNative: vi.fn(), NativeTaskDeliveryCheckAvailable: vi.fn() };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = demo;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativeTaskDeliveryCheckAvailable()).toBe(false);
    expect(await desktop.taskDeliveryCheckAvailable()).toBe(false);
    await expect(desktop.checkTaskDeliveryNative(q)).rejects.toThrow();
    await expect(Bindings.CheckTaskDeliveryNative(q)).rejects.toThrow();
    await expect(Bindings.NativeTaskDeliveryCheckAvailable()).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    expect(demo.CheckTaskDeliveryNative).not.toHaveBeenCalled();
    expect(demo.NativeTaskDeliveryCheckAvailable).not.toHaveBeenCalled();
  });

  it("服务端不支持/畸形能力回执拒绝，不触及候选及其它入口", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false);
    expect(await desktop.taskDeliveryCheckAvailable()).toBe(false);
    for (const state of [false, "true", 1, null, {}]) {
      const count = byID.mock.calls.length;
      byID.mockResolvedValueOnce(state);
      await expect(desktop.checkTaskDeliveryNative(q)).rejects.toThrow();
      expect(byID.mock.calls.slice(count)).toHaveLength(1);
    }
  });

  it("未知字段、错误原号/修订、Git SHA1 与 SHA256 混淆不派发任何 RPC", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const accessor = vi.fn();
    const invalid = [
      null, [], Object.create(q), Object.defineProperty({...q}, "head", {get:accessor}),
      Object.defineProperty({...q}, "head", {enumerable:false}), {...q, [Symbol()]: true},
      ...Object.keys(q).map(key => {const copy = {...q} as Record<string, unknown>; delete copy[key]; return copy;}),
      ...[{state_dir:"/tmp/hidden"}, {projection:"protected"}, {projected_base:q.head}, {issue:1}, {commit:true}, {accept:true},
        {workspace:"relative"}, {workspace:"/tmp/../workspace"}, {workspace:"/tmp//workspace"},
        {workspace:"/tmp/workspace/"}, {workspace:"C:/workspace"}, {task_id:q.workflow_id}, {workflow_id:q.task_id},
        {workspace_hash:q.head}, {workspace_hash:sha("A")}, {workspace_hash:sha("0")},
        {workflow_id:"wf_reviewed_limit_"+"0".repeat(64)}, {workflow_id:"wf_parallel_v2_"+"f".repeat(64)},
        {task_revision:0}, {task_revision:1.5},
        {task_revision:Number.MAX_SAFE_INTEGER+1}, {sequence:"15"}, {sequence:0}, {head:sha("a")},
        {head:"AAAA".repeat(10)}, {head:"0".repeat(40)}, {head:q.head+"\n"}, {head:"a".repeat(39)}].map(part => ({...q,...part})),
    ];
    const invoke = desktop.checkTaskDeliveryNative as (...args: unknown[]) => Promise<unknown>;
    const raw = Bindings.CheckTaskDeliveryNative as (...args: unknown[]) => Promise<unknown>;
    for (const call of [invoke,raw]) {
      await expect(call()).rejects.toThrow();
      await expect(call(q,{})).rejects.toThrow();
      for (const value of invalid) await expect(call(value)).rejects.toThrow();
    }
    await expect((Bindings.NativeTaskDeliveryCheckAvailable as (...args:unknown[])=>Promise<unknown>)(undefined)).rejects.toThrow();
    expect(accessor).not.toHaveBeenCalled();
    expect(byID).not.toHaveBeenCalled();
  });

  it("原回执身份、摘要、Git 三对象、计数和三独立Run严格核对", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const accessor = vi.fn();
    const invalid = [
      null, {}, Object.create(receipt), Object.defineProperty({...receipt},"phase",{get:accessor}),
      ...Object.keys(receipt).map(key => {const copy={...receipt} as Record<string,unknown>;delete copy[key];return copy;}),
      ...[{task_id:id("task",500,"a")},{task_revision:8},{workflow_id:id("wf",500,"b")},{sequence:16},{head:"d".repeat(40)},
        {workspace_hash:sha("9")},{tree:sha("a")},{parent:"C".repeat(40)},{parent:q.head},{workspace_observation:q.head},
        {config_fingerprint:"a".repeat(64)},{definition_sha256:"sha256:bad"},{verification_digest:sha("A")},
        {program_evidence_sha256:""},{program_evidence_sha256:sha("0")},{review_evidence_sha256:receipt.head},
        {worker_run_id:receipt.review_run_id},{review_run_id:q.task_id},{program_run_id:""},
        {phase:"running"},{phase:"completed"},{reviewed_plan_digest:""},
        {files:0},{files:-1},{files:2050},{bytes:16*1024*1024+1},{bytes:1.5},
        {rework_attempts_used:1},{recurring_series_id:"series"},{issue_source_digest:sha("9")},
        {projection:"protected-absent-v1"},{omitted_tracked_files:1},{accepted:true},{url:"https://example.invalid"}].map(part=>({...receipt,...part})),
    ];
    for (const value of invalid) {
      const count = byID.mock.calls.length;
      reply(value);
      await expect(desktop.checkTaskDeliveryNative(q)).rejects.toThrow();
      expect(byID.mock.calls.slice(count)).toHaveLength(2);
    }
    expect(accessor).not.toHaveBeenCalled();
    const legacy = {...receipt, phase:"completed", reviewed_plan_digest:"", rework_attempts_used:2};
    reply(legacy);
    expect(await desktop.checkTaskDeliveryNative(q)).toEqual(legacy);
    const bounded = {...q, workflow_id:"wf_reviewed_limit_"+"e".repeat(64)};
    const boundedReceipt = {...receipt, workflow_id:bounded.workflow_id};
    reply(boundedReceipt);
    expect(await desktop.checkTaskDeliveryNative(bounded)).toEqual(boundedReceipt);
    reply({...legacy,workflow_id:bounded.workflow_id});
    await expect(desktop.checkTaskDeliveryNative(bounded)).rejects.toThrow();
  });

  it("受审手动技能仅在有限待人验原工作流接受精确管理目录投影", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const bounded = {...q, workflow_id:"wf_reviewed_limit_"+"e".repeat(64)};
    const selected = {...receipt, workflow_id:bounded.workflow_id, projection:"reviewed_manual_skill_v1"};
    reply(selected);
    expect(await desktop.checkTaskDeliveryNative(bounded)).toEqual(selected);
    expect(byID.mock.calls).toEqual([[availableID], [checkID,bounded]]);
  });

  it("受管投影不接受普通或完成态、遗漏字段、其它投影、伪标记与访问器", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const bounded = {...q, workflow_id:"wf_reviewed_limit_"+"e".repeat(64)};
    const selected = {...receipt, workflow_id:bounded.workflow_id, projection:"reviewed_manual_skill_v1"};
    const accessor = vi.fn(() => "reviewed_manual_skill_v1");
    const modified = [
      ...["", null, undefined, "protected-absent-v1", "reviewed_manual_skill_v1 ", "REVIEWED_MANUAL_SKILL_V1", 1, {}].map(projection => ({...selected, projection})),
      {...selected, phase:"completed", reviewed_plan_digest:""},
      {...selected, phase:"running"},
      {...selected, reviewed_plan_digest:""},
      {...selected, rework_attempts_used:0},
      {...selected, rework_attempts_used:1},
      {...selected, omitted_tracked_files:0},
      {...selected, omitted_tracked_files:1},
      {...selected, omitted_tracked_files:undefined},
      {...selected, reviewed_manual_skill_selected_v1:true},
      {...selected, head:"d".repeat(40)},
      {...selected, task_revision:8},
      {...selected, sequence:16},
      {...selected, [Symbol()]:true},
      Object.create(selected),
      Object.defineProperty({...selected}, "projection", {enumerable:true, get:accessor}),
      Object.defineProperty({...selected}, "projection", {enumerable:false}),
    ];
    for (const value of modified) {
      const count = byID.mock.calls.length;
      reply(value);
      await expect(desktop.checkTaskDeliveryNative(bounded)).rejects.toThrow();
      expect(byID.mock.calls.slice(count)).toEqual([[availableID], [checkID,bounded]]);
    }
    const ordinary = {...receipt, projection:"reviewed_manual_skill_v1"};
    reply(ordinary);
    await expect(desktop.checkTaskDeliveryNative(q)).rejects.toThrow();
    expect(accessor).not.toHaveBeenCalled();

    const count = byID.mock.calls.length;
    const invoke = desktop.checkTaskDeliveryNative as (...args: unknown[]) => Promise<unknown>;
    await expect(invoke({...bounded, projection:"reviewed_manual_skill_v1"})).rejects.toThrow();
    await expect(invoke({...bounded, reviewed_manual_skill_selected_v1:true})).rejects.toThrow();
    expect(byID.mock.calls).toHaveLength(count);
  });

  it("冻结原请求，异步能力返回期间调用者变更编号或连接不转交另一对象", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    let resolve!: (v: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve=r; }));
    byID.mockResolvedValueOnce(receipt);
    const input = {...q};
    const pending = desktop.checkTaskDeliveryNative(input);
    input.head="d".repeat(40); input.task_id=id("task",500,"a");
    resolve(true);
    expect(await pending).toEqual(receipt);
    expect(byID.mock.calls[1][1]).toEqual(q);

    byID.mockImplementationOnce(() => new Promise(r => { resolve=r; }));
    const stale = desktop.checkTaskDeliveryNative(q);
    delete host.__YIFOLD_HOST__;
    resolve(true);
    await expect(stale).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(3);
  });

  it("后端核对失败只传播原错误，不重查、不提交、不转入演示", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(true);
    byID.mockRejectedValueOnce(new Error("候选已变化"));
    await expect(desktop.checkTaskDeliveryNative(q)).rejects.toThrow("候选已变化");
    expect(byID).toHaveBeenCalledTimes(2);
  });

  it.each(["Health", "NativeTaskDeliveryCheckAvailable", "CheckTaskDeliveryNative"])("旧原生缺 %s 不能显示或回退", async missing => {
    native();
    vi.doMock(rawPath, async () => ({...(await vi.importActual<Record<string,unknown>>(rawPath)), [missing]:undefined}));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeTaskDeliveryCheckAvailable()).toBe(false);
    expect(await desktop.taskDeliveryCheckAvailable()).toBe(false);
    await expect(desktop.checkTaskDeliveryNative(q)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
