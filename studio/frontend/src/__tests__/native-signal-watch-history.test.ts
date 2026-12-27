import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),ListSignalWatchHistoryNative:vi.fn(),ReadSignalWatchStatusNative:vi.fn(),
  PreviewSignalWatchNative:vi.fn(),StartSignalWatchNative:vi.fn(),RequestSignalWatchStopNative:vi.fn(),
  ReadSignalMandateStatusNative:vi.fn(),TickSignalMandateNative:vi.fn(),ControlSignalMandateNative:vi.fn(),StartRun:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const endedID="watch_"+"a".repeat(64),unknownID="watch_"+"b".repeat(64),mandate="mandate_123_"+"c".repeat(22);
const unknown={watch_id:unknownID,status:"unconfirmed"};
const ended={watch_id:endedID,status:"ended",mandate_id:mandate,base_revision:3,last_revision:4,started_at:"2026-12-27T00:00:00Z",
  until:"2026-12-27T01:00:00Z",max_checks:1,checks_attempted:1,checks_confirmed:1,reason:"budget",last_result:"same"};
const complete={coverage:"complete",observed_count:2,scanned_count:2,unconfirmed_count:1,ended_count:1,unconfirmed:[unknown],ended:[ended],gaps:[]};
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noOtherActions(){for(const fn of [raw.PreviewSignalWatchNative,raw.StartSignalWatchNative,raw.RequestSignalWatchStopNative,raw.ReadSignalMandateStatusNative,raw.TickSignalMandateNative,raw.ControlSignalMandateNative,raw.StartRun])expect(fn).not.toHaveBeenCalled()}
describe("原生有限值守历史窄回执",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("零参显式列出回执，用户另行按原编号冷读；无授权证明或自动操作",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");expect(desktop.nativeSignalWatchHistoryAvailable()).toBe(true);
    raw.ListSignalWatchHistoryNative.mockResolvedValueOnce(complete);const result=await desktop.listSignalWatchHistoryNative();
    expect(result).toEqual(complete);expect(result.ended[0]).not.toHaveProperty("review_digest");expect(result.unconfirmed[0]).not.toHaveProperty("source_url");
    expect(raw.ListSignalWatchHistoryNative).toHaveBeenCalledWith();expect(raw.ListSignalWatchHistoryNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadSignalWatchStatusNative).not.toHaveBeenCalled();noOtherActions();
    raw.ReadSignalWatchStatusNative.mockResolvedValueOnce(unknown);expect(await desktop.readSignalWatchStatusNative(result.unconfirmed[0].watch_id)).toEqual(unknown);
    expect(raw.ReadSignalWatchStatusNative).toHaveBeenCalledWith(unknownID);expect(raw.ReadSignalWatchStatusNative).toHaveBeenCalledTimes(1);
    expect(raw.ListSignalWatchHistoryNative).toHaveBeenCalledTimes(1);noOtherActions();
  });
  it("覆盖不完全或不可用保持原计数与缺口，不补齐、不自动重试",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    const rows={coverage:"partial",observed_count:40,scanned_count:40,unconfirmed_count:29,ended_count:11,unconfirmed:[unknown],ended:[ended],gaps:["只回显每类24项"]};
    const unavailable={coverage:"unavailable",unconfirmed:[],ended:[],gaps:["本机目录暂无法核对"]};
    raw.ListSignalWatchHistoryNative.mockResolvedValueOnce(rows).mockResolvedValueOnce(unavailable).mockRejectedValueOnce(new Error("unavailable"));
    expect(await desktop.listSignalWatchHistoryNative()).toEqual(rows);
    expect(await desktop.listSignalWatchHistoryNative()).toEqual(unavailable);
    await expect(desktop.listSignalWatchHistoryNative()).rejects.toThrow("unavailable");
    expect(raw.ListSignalWatchHistoryNative).toHaveBeenCalledTimes(3);
    expect(raw.ReadSignalWatchStatusNative).not.toHaveBeenCalled();noOtherActions();
  });
  it.each(["http","demo","cached"])("%s 拒绝客户端、直接绑定和缓存引用",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");const cached=Bindings.ListSignalWatchHistoryNative;
    delete win.__YIFOLD_HOST__;
    expect(desktop.nativeSignalWatchHistoryAvailable()).toBe(false);await expect(cached()).rejects.toThrow();await expect(desktop.listSignalWatchHistoryNative()).rejects.toThrow();
    expect(raw.ListSignalWatchHistoryNative).not.toHaveBeenCalled();expect(raw.ReadSignalWatchStatusNative).not.toHaveBeenCalled();noOtherActions();
  });
  it("严格零参数，拒绝undefined占位、任意目录/角色/过滤器/证明、分页控制",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const client=desktop.listSignalWatchHistoryNative as (...args:unknown[])=>Promise<unknown>,binding=Bindings.ListSignalWatchHistoryNative as (...args:unknown[])=>Promise<unknown>;
    for(const value of [undefined,null,{},endedID,{path:"/tmp"},{role:"explorer"},{watch_id:endedID},{filter:"recent",limit:5,offset:0},{review_digest:"sha256:"+"d".repeat(64)},{allow_public_read:true}]){
      await expect(binding(value)).rejects.toThrow();await expect(client(value)).rejects.toThrow();
    }
    expect(raw.ListSignalWatchHistoryNative).not.toHaveBeenCalled();expect(raw.ReadSignalWatchStatusNative).not.toHaveBeenCalled();noOtherActions();
  });
  it("旧原生绑定缺历史或冷读方法独立关闭入口，无其他桥降级",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,ListSignalWatchHistoryNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativeSignalWatchHistoryAvailable()).toBe(false);
    await expect(desktop.listSignalWatchHistoryNative()).rejects.toThrow();expect(raw.ListSignalWatchHistoryNative).not.toHaveBeenCalled();
    vi.resetModules();vi.doMock(path,()=>({...raw,ReadSignalWatchStatusNative:undefined}));
    expect((await import("../desktop/client")).desktop.nativeSignalWatchHistoryAvailable()).toBe(false);noOtherActions();
  });
});
