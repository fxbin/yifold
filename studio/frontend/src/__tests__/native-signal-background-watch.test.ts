import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { NativeSignalBackgroundWatchRequest, NativeSignalBackgroundWatchStartRequest, NativeSignalBackgroundWatchStatusRequest } from "../desktop/types";

// 仅替换宿主传输，真实生成 Wails 方法的 ByID 与原参数接受核对。没有实际网页访问。
const byID = vi.hoisted(() => vi.fn<(...args: unknown[]) => Promise<unknown>>());
vi.mock("@wailsio/runtime", () => ({ Call: { ByID: byID }, CancellablePromise: Promise }));
const host = window as unknown as { __YIFOLD_HOST__?: string; __YIFOLD_BRIDGE__?: unknown; __YIFOLD_FORCE_DEMO__?: boolean; _wails?: unknown; wails?: unknown };
const servicePath = "../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
function resetHost() {
  delete host.__YIFOLD_HOST__; delete host.__YIFOLD_BRIDGE__; delete host.__YIFOLD_FORCE_DEMO__;
  delete host._wails; delete host.wails;
  window.history.replaceState({}, "", "/");
}
const native = () => { host.__YIFOLD_HOST__ = "wails"; };
const sha = (c: string) => "sha256:" + c.repeat(64);
const mandateID = "mandate_1_" + "a".repeat(22), otherMandateID = "mandate_2_" + "b".repeat(22);
const watchID = "watch_" + "a".repeat(64), otherWatchID = "watch_" + "b".repeat(64);
const q: NativeSignalBackgroundWatchRequest = { mandate_id: mandateID, revision: 3, duration_minutes: 60, max_checks: 1 };
const pair: NativeSignalBackgroundWatchStatusRequest = { mandate_id: mandateID, revision: q.revision, watch_id: watchID };
const created = "2027-01-03T01:00:00.123456789Z", until = "2027-01-03T02:00:00.123456789Z",
  valid = "2027-01-03T01:05:00.123456789Z", next = "2027-01-03T01:30:00.123456789Z", mandateUntil = "2027-01-03T03:00:00.123456789Z";
const proof = { watch_id: watchID, created_at: created, until, valid_until: valid, review_digest: sha("a"), mode: "background" as const };
const start: NativeSignalBackgroundWatchStartRequest = { ...q, ...proof, allow_background_public_read: true };
const preview = { ...q, ...proof, status: "reviewable", record_id: "item_2_" + "b".repeat(22),
  source_url: "https://fixture.example.invalid/signal", match: "原公开信号", checks: 4, checks_performed: 1, next_at: next,
  interval_ns: 3600000000000, mandate_until: mandateUntil };
const receipt = { ...pair, mode: "background", review_digest: proof.review_digest, status: "launch_requested" };
const bare = { ...pair, status: "unconfirmed" };
const grant = { ...pair, mode: "background", review_digest: proof.review_digest, until,
  launched_at: "2027-01-03T01:00:01.123456789Z", max_checks: 1 };
const claim = { ...grant, status: "watch_claimed", started_at: "2027-01-03T01:00:02.123456789Z",
  last_revision: q.revision, checks_attempted: 1, checks_confirmed: 0, reason: "pending" };
const ended = { ...claim, status: "ended", last_revision: q.revision + 1, checks_confirmed: 1, reason: "budget", last_result: "same" };
const historyItem = { ...pair, launched_at: grant.launched_at, until, status: "launch_reserved" };
const historyItem2 = { ...historyItem, mandate_id: otherMandateID, watch_id: otherWatchID, launched_at: created };
const history = { coverage: "complete", items: [historyItem, historyItem2], gaps: [] };
const availableID = 4109284703, previewID = 1010110242, startID = 3898136038, readID = 1119418416, historyID = 2786663796;
function reply(value: unknown) { byID.mockResolvedValueOnce(true); byID.mockResolvedValueOnce(value); }

describe("原生单次后台公开信号的明确领取、历史及原三坐标冷读", () => {
  beforeEach(() => { resetHost(); vi.resetModules(); byID.mockReset(); byID.mockRejectedValue(new Error("意外 RPC")); });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("同步绑定能力不读取，预览、明确启动、无参历史、原三字段冷读分别执行，不产生额外RPC", async () => {
    native(); const { desktop } = await import("../desktop/client");
    expect(desktop.nativeSignalBackgroundWatchAvailable()).toBe(true); expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true); expect(await desktop.signalBackgroundWatchAvailable()).toBe(true);
    reply(preview); expect(await desktop.previewSignalBackgroundWatchNative(q)).toEqual(preview);
    reply(receipt); expect(await desktop.startSignalBackgroundWatchNative(start)).toEqual(receipt);
    expect(byID.mock.calls).toEqual([[availableID], [availableID], [previewID,q], [availableID], [startID,start]]);
    reply(history); expect(await desktop.listSignalBackgroundWatchHistoryNative()).toEqual(history);
    reply(ended); expect(await desktop.readSignalBackgroundWatchStatusNative(pair)).toEqual(ended);
    expect(byID.mock.calls.slice(5)).toEqual([[availableID], [historyID], [availableID], [readID,pair]]);
  });

  it("原公开来源可能提前过期，纳秒窗口严守原 next_at 与精确5分钟", async () => {
    native(); const { desktop } = await import("../desktop/client");
    const clipped = { ...preview, until: "2027-01-03T01:02:00.123456789Z", valid_until: "2027-01-03T01:02:00.123456789Z",
      next_at: "2027-01-03T01:02:00.123456788Z" };
    reply(clipped); expect(await desktop.previewSignalBackgroundWatchNative(q)).toEqual(clipped);
    const clippedStart = { ...start, until: clipped.until, valid_until: clipped.valid_until };
    reply(receipt); expect(await desktop.startSignalBackgroundWatchNative(clippedStart)).toEqual(receipt);
    for (const bad of [{ ...clipped, next_at: clipped.until }, { ...clipped, valid_until: "2027-01-03T01:02:00.12345679Z" },
      { ...preview, mandate_until: next }, { ...preview, checks_performed: preview.checks }, { ...preview, max_checks: 2 },
      { ...preview, source_url: "https://fixture.example.invalid:443/" }, { ...preview, source_url: "https://fixture.example.invalid/?q=1" },
      { ...preview, mode: "foreground" }, { ...preview, watch_id: "watch_bad" }, { ...preview, review_digest: sha("0") },
      { ...preview, body: "hidden" }]) {
      reply(bad); await expect(desktop.previewSignalBackgroundWatchNative(q)).rejects.toThrow();
    }
  });

  it.each(["http","demo","cached"])("%s 不允许后台公开读取，不退回旧前台、旧Tick或HTTP", async mode => {
    if (mode === "cached") native();
    const fake = { NativeSignalBackgroundWatchAvailable: vi.fn(), PreviewSignalBackgroundWatchNative: vi.fn(), StartSignalBackgroundWatchNative: vi.fn(),
      ReadSignalBackgroundWatchStatusNative: vi.fn(), ListSignalBackgroundWatchHistoryNative: vi.fn(), StartSignalWatchNative: vi.fn(), TickSignalMandateNative: vi.fn() };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client"); const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativeSignalBackgroundWatchAvailable()).toBe(false);
    expect(await desktop.signalBackgroundWatchAvailable()).toBe(false);
    await expect(desktop.previewSignalBackgroundWatchNative(q)).rejects.toThrow();
    await expect(desktop.startSignalBackgroundWatchNative(start)).rejects.toThrow();
    await expect(desktop.readSignalBackgroundWatchStatusNative(pair)).rejects.toThrow();
    await expect(desktop.listSignalBackgroundWatchHistoryNative()).rejects.toThrow();
    await expect(Bindings.StartSignalBackgroundWatchNative(start)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled(); for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("精确 q4/q11/q3/q0，只允许1次和独立后台同意，拒绝额外权限与任何路径", async () => {
    native(); const { desktop } = await import("../desktop/client");
    const call = desktop.previewSignalBackgroundWatchNative as (...args: unknown[]) => Promise<unknown>;
    const launch = desktop.startSignalBackgroundWatchNative as (...args: unknown[]) => Promise<unknown>;
    const read = desktop.readSignalBackgroundWatchStatusNative as (...args: unknown[]) => Promise<unknown>;
    const list = desktop.listSignalBackgroundWatchHistoryNative as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    await expect(call()).rejects.toThrow(); await expect(call(q, undefined)).rejects.toThrow(); await expect(launch()).rejects.toThrow();
    for (const value of [null, [], Object.create(q), Object.defineProperty({ ...q }, "revision", { get: access }), { ...q, [Symbol()]: true },
      { ...q, duration_minutes: 0 }, { ...q, duration_minutes: 1441 }, { ...q, revision: 0 }, { ...q, revision: Number.MAX_SAFE_INTEGER },
      { ...q, max_checks: 0 }, { ...q, max_checks: 2 }, { ...q, source_url: preview.source_url }])
      await expect(call(value)).rejects.toThrow();
    for (const value of [q, null, Object.create(start), { ...start, mode: "foreground" }, { ...start, allow_background_public_read: false },
      { ...start, allow_background_public_read: "true" }, { ...start, allow_public_read: true }, { ...start, pid: 1 },
      { ...start, state_dir: "/tmp/fixture" }, { ...start, path: "/tmp/fixture" }, { ...start, env: {} }, { ...start, allow_model_send: true },
      { ...start, match: "other" }, { ...start, watch_id: "watch_bad" }, { ...start, review_digest: sha("0") },
      { ...start, created_at: "2027-01-03T01:00:00.123456789+00:00" }, { ...start, valid_until: "2027-01-03T01:05:00.12345679Z" }])
      await expect(launch(value)).rejects.toThrow();
    for (const value of [watchID, Object.create(pair), { ...pair, revision: 0 }, { ...pair, watch_id: "watch_bad" }, { ...pair, review_digest: sha("a") }])
      await expect(read(value)).rejects.toThrow();
    await expect(read(pair, undefined)).rejects.toThrow(); await expect(list(undefined)).rejects.toThrow(); await expect(list({})).rejects.toThrow();
    expect(access).not.toHaveBeenCalled(); expect(byID).not.toHaveBeenCalled();
  });

  it("启动 ACK 只认原三坐标和原审阅，未知不是在线，不自动冷读或重发", async () => {
    native(); const { desktop } = await import("../desktop/client");
    for (const value of [receipt, { ...receipt, status: "unconfirmed" }]) {
      reply(value); expect(await desktop.startSignalBackgroundWatchNative(start)).toEqual(value);
    }
    for (const value of [{ ...receipt, status: "running" }, { ...receipt, status: "ended" }, { ...receipt, revision: q.revision + 1 },
      { ...receipt, watch_id: otherWatchID }, { ...receipt, mandate_id: otherMandateID }, { ...receipt, review_digest: sha("b") },
      { ...receipt, mode: "foreground" }, { ...receipt, pid: 4 }, { ...receipt, last_result: "same" }]) {
      reply(value); await expect(desktop.startSignalBackgroundWatchNative(start)).rejects.toThrow();
    }
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === startID)).toBe(true);
  });

  it("冷读仅已核持久阶段与单次结算；launch/child/watch claim 不是在线/完成", async () => {
    native(); const { desktop } = await import("../desktop/client");
    for (const value of [bare,{ ...bare,status:"not_found" },{ ...grant,status:"launch_reserved" },{ ...grant,status:"child_claimed" },claim,ended]) {
      reply(value); expect(await desktop.readSignalBackgroundWatchStatusNative(pair)).toEqual(value);
    }
    for (const value of [{ ...bare,mode:"background" },{ ...grant,status:"running" },{ ...grant,status:"stopping" },{ ...grant,status:"child_claimed",started_at:claim.started_at },
      { ...claim,status:"ended" },{ ...claim,checks_attempted:2 },{ ...claim,last_revision:q.revision+1 },{ ...claim,last_result:"same" },
      { ...ended,last_result:"unknown" },{ ...ended,last_revision:q.revision },{ ...ended,reason:"unknown" },{ ...ended,reason:"changed" },
      { ...ended,mode:"foreground" },{ ...ended,watch_id:otherWatchID },{ ...ended,review_digest:sha("0") },{ ...ended,source_url:preview.source_url }]) {
      reply(value); await expect(desktop.readSignalBackgroundWatchStatusNative(pair)).rejects.toThrow();
    }
  });

  it("全局启动索引仅可信覆盖及原三坐标；不同委托相同修订合法，同slot/同watch重复拒绝", async () => {
    native(); const { desktop } = await import("../desktop/client");
    for (const value of [history,{...history,items:[]},{...history,coverage:"partial",gaps:["output_limit"]},
      {...history,coverage:"unavailable",items:[],gaps:["root_unavailable"]},
      {...history,items:[historyItem,{...historyItem2,launched_at:historyItem.launched_at}]}]) {
      reply(value); expect(await desktop.listSignalBackgroundWatchHistoryNative()).toEqual(value);
    }
    for (const value of [{...history,coverage:"partial"},{...history,gaps:["changed"]},{...history,coverage:"unavailable",gaps:["root_unavailable"]},
      {...history,coverage:"partial",gaps:["unknown"]},{...history,coverage:"partial",gaps:["changed","changed"]},
      {...history,items:[historyItem2,historyItem]},{...history,items:[historyItem,{...historyItem2,mandate_id:mandateID}]},
      {...history,items:[historyItem,{...historyItem2,watch_id:watchID}]},{...history,items:[{...historyItem,status:"ended"}]},
      {...history,items:[{...historyItem,review_digest:sha("a")}]},{...history,items:[{...historyItem,until:historyItem.launched_at}]},
      {...history,items:Array.from({length:25},(_,i)=>({...historyItem,revision:i+1,watch_id:"watch_"+String(i+1).padStart(64,"0")}))}]) {
      reply(value); await expect(desktop.listSignalBackgroundWatchHistoryNative()).rejects.toThrow();
    }
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === historyID)).toBe(true);
  });

  it("平台不可用、接收者修改原对象、宿主中断和连接未知不增加RPC", async () => {
    native(); const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false); expect(await desktop.signalBackgroundWatchAvailable()).toBe(false);
    byID.mockResolvedValueOnce("true"); await expect(desktop.signalBackgroundWatchAvailable()).rejects.toThrow();
    byID.mockResolvedValueOnce(false); await expect(desktop.startSignalBackgroundWatchNative(start)).rejects.toThrow();
    expect(byID.mock.calls).toEqual([[availableID],[availableID],[availableID]]);
    byID.mockResolvedValueOnce(true); byID.mockRejectedValueOnce(new Error("连接未知"));
    await expect(desktop.startSignalBackgroundWatchNative(start)).rejects.toThrow("连接未知");
    expect(byID.mock.calls.slice(3)).toEqual([[availableID],[startID,start]]);
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(()=>new Promise(r=>{resolve=r;}));byID.mockResolvedValueOnce(receipt);
    const mutable={...start},pending=desktop.startSignalBackgroundWatchNative(mutable);
    mutable.watch_id=otherWatchID;resolve(true);expect(await pending).toEqual(receipt);
    expect(byID.mock.calls[byID.mock.calls.length-1]).toEqual([startID,start]);
    byID.mockImplementationOnce(()=>new Promise(r=>{resolve=r;}));
    const stale=desktop.readSignalBackgroundWatchStatusNative(pair);delete host.__YIFOLD_HOST__;resolve(true);
    await expect(stale).rejects.toThrow();expect(byID).toHaveBeenCalledTimes(8);
  });

  it.each(["Health","ReadSignalMandateStatusNative","NativeSignalBackgroundWatchAvailable","PreviewSignalBackgroundWatchNative",
    "StartSignalBackgroundWatchNative","ReadSignalBackgroundWatchStatusNative","ListSignalBackgroundWatchHistoryNative"])("旧绑定缺少%s关闭本机后台入口",async missing=>{
    native();vi.doMock(servicePath,async()=>({...await vi.importActual<Record<string,unknown>>(servicePath),[missing]:undefined}));
    const {desktop}=await import("../desktop/client");
    expect(desktop.nativeSignalBackgroundWatchAvailable()).toBe(false);
    expect(await desktop.signalBackgroundWatchAvailable()).toBe(false);
    await expect(desktop.previewSignalBackgroundWatchNative(q)).rejects.toThrow();await expect(desktop.startSignalBackgroundWatchNative(start)).rejects.toThrow();
    await expect(desktop.readSignalBackgroundWatchStatusNative(pair)).rejects.toThrow();await expect(desktop.listSignalBackgroundWatchHistoryNative()).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
