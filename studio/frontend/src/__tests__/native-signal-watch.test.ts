import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),PreviewSignalWatchNative:vi.fn(),StartSignalWatchNative:vi.fn(),
  RequestSignalWatchStopNative:vi.fn(),ReadSignalWatchStatusNative:vi.fn(),ReadSignalMandateStatusNative:vi.fn(),
  TickSignalMandateNative:vi.fn(),ControlSignalMandateNative:vi.fn(),StartRun:vi.fn(),PreviewSignalChangeSourceNative:vi.fn(),ConfirmSignalBaselineNative:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const id="mandate_123_"+"a".repeat(22),watch_id="watch_"+"1".repeat(64),review_digest="sha256:"+"2".repeat(64);
const q={mandate_id:id,revision:1,duration_minutes:60,max_checks:4};
const created_at="2026-12-27T01:00:00.123456789Z",until="2026-12-27T02:00:00.123456789Z",valid_until="2026-12-27T01:05:00.123456789Z";
const start={...q,watch_id,created_at,until,valid_until,review_digest,allow_public_read:true as const};
const stop={watch_id,review_digest};
const view={...q,watch_id,created_at,until,valid_until,review_digest,status:"reviewable",record_id:"item_123_"+"c".repeat(22),
  source_url:"https://example.test/notices",match:"已核对",checks:5,checks_performed:1,next_at:created_at,interval_ns:900000000000,mandate_until:until};
const ended={watch_id,mandate_id:id,review_digest,status:"ended",base_revision:1,last_revision:2,started_at:created_at,until,max_checks:4,checks_attempted:1,checks_confirmed:1,reason:"cancelled",last_result:"same"};
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noOtherActions(){for(const fn of [raw.TickSignalMandateNative,raw.ControlSignalMandateNative,raw.StartRun,raw.PreviewSignalChangeSourceNative,raw.ConfirmSignalBaselineNative,raw.ReadSignalMandateStatusNative])expect(fn).not.toHaveBeenCalled()}
describe("原生一次有限前台值守桥",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("预览、同步前台启动、显式停止与冷读独立，绝不自动重启或调用旧检查",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    expect(desktop.nativeSignalWatchAvailable()).toBe(true);raw.PreviewSignalWatchNative.mockResolvedValueOnce(view);
    expect(await desktop.previewSignalWatchNative(q)).toEqual(view);
    expect(raw.PreviewSignalWatchNative).toHaveBeenCalledWith(q);expect(raw.PreviewSignalWatchNative).toHaveBeenCalledTimes(1);
    expect(raw.StartSignalWatchNative).not.toHaveBeenCalled();expect(raw.ReadSignalWatchStatusNative).not.toHaveBeenCalled();expect(raw.RequestSignalWatchStopNative).not.toHaveBeenCalled();noOtherActions();
    let resolve!:(v:unknown)=>void;raw.StartSignalWatchNative.mockImplementationOnce(()=>new Promise(r=>{resolve=r}));
    const running=desktop.startSignalWatchNative(start);
    expect(raw.StartSignalWatchNative).toHaveBeenCalledWith(start);expect(raw.StartSignalWatchNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadSignalWatchStatusNative).not.toHaveBeenCalled();expect(raw.RequestSignalWatchStopNative).not.toHaveBeenCalled();
    raw.RequestSignalWatchStopNative.mockResolvedValueOnce({watch_id,review_digest,status:"stopping"});
    expect(await desktop.requestSignalWatchStopNative(stop)).toEqual({watch_id,review_digest,status:"stopping"});
    expect(raw.RequestSignalWatchStopNative).toHaveBeenCalledWith(stop);expect(raw.RequestSignalWatchStopNative).toHaveBeenCalledTimes(1);
    resolve(ended);expect(await running).toEqual(ended);expect(raw.ReadSignalWatchStatusNative).not.toHaveBeenCalled();
    raw.ReadSignalWatchStatusNative.mockResolvedValueOnce(ended);expect(await desktop.readSignalWatchStatusNative(watch_id)).toEqual(ended);
    expect(raw.ReadSignalWatchStatusNative).toHaveBeenCalledWith(watch_id);expect(raw.ReadSignalWatchStatusNative).toHaveBeenCalledTimes(1);
    expect(raw.StartSignalWatchNative).toHaveBeenCalledTimes(1);noOtherActions();
  });
  it("unknown/error结果不自动再次启动、停止、取新状态或新预览",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    raw.StartSignalWatchNative.mockRejectedValueOnce(new Error("lost result"));
    await expect(desktop.startSignalWatchNative(start)).rejects.toThrow("lost result");
    raw.ReadSignalWatchStatusNative.mockResolvedValueOnce({watch_id,status:"unconfirmed"});
    expect(await desktop.readSignalWatchStatusNative(watch_id)).toEqual({watch_id,status:"unconfirmed"});
    raw.RequestSignalWatchStopNative.mockRejectedValueOnce(new Error("unknown"));
    await expect(desktop.requestSignalWatchStopNative(stop)).rejects.toThrow("unknown");
    for(const fn of [raw.StartSignalWatchNative,raw.ReadSignalWatchStatusNative,raw.RequestSignalWatchStopNative])expect(fn).toHaveBeenCalledTimes(1);
    expect(raw.PreviewSignalWatchNative).not.toHaveBeenCalled();noOtherActions();
  });
  it.each(["demo","http","cached"])("%s 非原生客户端及缓存绑定拒绝",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const methods=[["PreviewSignalWatchNative",Bindings.PreviewSignalWatchNative,q,desktop.previewSignalWatchNative],
      ["StartSignalWatchNative",Bindings.StartSignalWatchNative,start,desktop.startSignalWatchNative],
      ["RequestSignalWatchStopNative",Bindings.RequestSignalWatchStopNative,stop,desktop.requestSignalWatchStopNative],
      ["ReadSignalWatchStatusNative",Bindings.ReadSignalWatchStatusNative,watch_id,desktop.readSignalWatchStatusNative]] as const;
    delete win.__YIFOLD_HOST__;expect(desktop.nativeSignalWatchAvailable()).toBe(false);
    for(const [name,bind,value,client] of methods){
      await expect((bind as (q:unknown)=>Promise<unknown>)(value)).rejects.toThrow();await expect((client as (q:unknown)=>Promise<unknown>)(value)).rejects.toThrow();
      expect(raw[name]).not.toHaveBeenCalled();
    }
  });
  it("严格DTO限定原委托、时长与次数、确定性watch ID、原绝对时间、明确许可及原证明",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const methods=[["PreviewSignalWatchNative",Bindings.PreviewSignalWatchNative,q],["StartSignalWatchNative",Bindings.StartSignalWatchNative,start],
      ["RequestSignalWatchStopNative",Bindings.RequestSignalWatchStopNative,stop],["ReadSignalWatchStatusNative",Bindings.ReadSignalWatchStatusNative,watch_id]] as const;
    for(const [name,bind,value] of methods){
      const call=bind as (...args:unknown[])=>Promise<unknown>;
      await expect(call()).rejects.toThrow();await expect(call(value,"extra")).rejects.toThrow();
      if(typeof value==="object"){
        const k=Object.keys(value)[0];const getter=vi.fn();const hidden=Object.defineProperty({...value},k,{enumerable:false});const access=Object.defineProperty({...value},k,{get:getter});
        for(const invalid of [Object.create(value),hidden,access,{...value,[Symbol()]:true},{...value,url:view.source_url},{...value,match:view.match},{...value,role:"explorer"},{...value,workspace:"/tmp"},{...value,path:"/tmp"},{...value,daemon:true},{...value,auto_resume:true},{...value,model:"example"}])await expect(call(invalid)).rejects.toThrow();
        expect(getter).not.toHaveBeenCalled();
        for(const key of Object.keys(value)){const missing={...value} as Record<string,unknown>;delete missing[key];await expect(call(missing)).rejects.toThrow();}
      }
      expect(raw[name]).not.toHaveBeenCalled();
    }
    for(const bad of [{revision:0},{revision:1.1},{revision:"1"},{revision:Number.MAX_SAFE_INTEGER+1},{revision:Number.MAX_SAFE_INTEGER},{revision:Number.MAX_SAFE_INTEGER-3},{mandate_id:"../state"},{duration_minutes:0},{duration_minutes:1441},{duration_minutes:1.1},{max_checks:0},{max_checks:9},{max_checks:1.1},{allow_public_read:true}]){
      await expect((Bindings.PreviewSignalWatchNative as (arg:unknown)=>Promise<unknown>)({...q,...bad})).rejects.toThrow();
    }
    for(const bad of [{watch_id:id},{watch_id:"watch_"+"A".repeat(64)},{review_digest:"invalid"},{allow_public_read:false},{allow_public_read:"true"},{created_at:"bad"},{until:"2026-01-01"},{valid_until:"2026-01-01"}])await expect((Bindings.StartSignalWatchNative as (arg:unknown)=>Promise<unknown>)({...start,...bad})).rejects.toThrow();
    await expect(Bindings.RequestSignalWatchStopNative({...stop,watch_id:id})).rejects.toThrow();await expect(Bindings.RequestSignalWatchStopNative({...stop,review_digest:"bad"})).rejects.toThrow();await expect(Bindings.ReadSignalWatchStatusNative(id)).rejects.toThrow();
    for(const invoke of [desktop.previewSignalWatchNative,desktop.startSignalWatchNative,desktop.requestSignalWatchStopNative,desktop.readSignalWatchStatusNative] as Array<(...args:unknown[])=>Promise<unknown>>)await expect(invoke(q,"extra")).rejects.toThrow();
    for(const [name] of methods)expect(raw[name]).not.toHaveBeenCalled();noOtherActions();
    await Bindings.PreviewSignalWatchNative({...q,duration_minutes:1440,max_checks:8,revision:Number.MAX_SAFE_INTEGER-8});
    expect(raw.PreviewSignalWatchNative).toHaveBeenCalledWith({...q,duration_minutes:1440,max_checks:8,revision:Number.MAX_SAFE_INTEGER-8});
  });
  it("旧原生缺任何新方法时不显示有限前台值守，拒绝降级到旧CLI/检查入口",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,RequestSignalWatchStopNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativeSignalWatchAvailable()).toBe(false);
    await expect(desktop.requestSignalWatchStopNative(stop)).rejects.toThrow();expect(raw.RequestSignalWatchStopNative).not.toHaveBeenCalled();noOtherActions();
    vi.resetModules();vi.doMock(path,()=>({...raw,ReadSignalMandateStatusNative:undefined}));
    expect((await import("../desktop/client")).desktop.nativeSignalWatchAvailable()).toBe(false);
  });
});
