import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),PreviewPersonalTodoReminderWaitNative:vi.fn(),StartPersonalTodoReminderWaitNative:vi.fn(),
  ReadPersonalTodoReminderWaitStatusNative:vi.fn(),RequestPersonalTodoReminderWaitStopNative:vi.fn(),
  ReadPersonalTodoReminderStatusNative:vi.fn(),CheckPersonalTodoReminderNative:vi.fn(),ControlPersonalTodoReminderNative:vi.fn(),
  ConfirmPersonalTodoReminderNative:vi.fn(),StartSignalWatchNative:vi.fn(),TickSignalMandateNative:vi.fn(),StartRun:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const mandate_id="mandate_123_"+"a".repeat(22),record_id="item_123_"+"a".repeat(22),reminder_id="item_456_"+"b".repeat(22),wait_id="wait_234_"+"c".repeat(22),review_digest="sha256:"+"1".repeat(64);
const q={mandate_id,revision:1,duration_minutes:60};
const created_at="2026-12-27T01:00:00.123456789Z",due_at="2026-12-27T01:30:00.123456789Z",until="2026-12-27T02:00:00.123456789Z",valid_until="2026-12-27T01:05:00.123456789Z";
const start={...q,wait_id,review_digest,created_at,until,valid_until,allow_local_reminder:true as const};const stop={wait_id,review_digest};
const plan={...q,status:"reviewable",wait_id,record_id,reminder_id,review_digest,due_at,mandate_until:until,created_at,until,valid_until};
const ended={wait_id,mandate_id,revision:1,record_id,reminder_id,review_digest,due_at,started_at:created_at,until,ended_at:due_at,status:"ended",reason:"created",check_attempted:true,result:{mandate_id,record_id,reminder_id,status:"checked",revision:3,state:"created",phase:"created",reminder_observation:"found"}};
const methods=["PreviewPersonalTodoReminderWaitNative","StartPersonalTodoReminderWaitNative","ReadPersonalTodoReminderWaitStatusNative","RequestPersonalTodoReminderWaitStopNative"] as const;
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noFallback(){for(const fn of [raw.CheckPersonalTodoReminderNative,raw.ControlPersonalTodoReminderNative,raw.ConfirmPersonalTodoReminderNative,raw.StartSignalWatchNative,raw.TickSignalMandateNative,raw.StartRun])expect(fn).not.toHaveBeenCalled()}
describe("原生一次提醒限时前台等待桥",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("预览只核对；明确同步等待、精确停止与原号冷读独立，不自动检查或撤销原委托",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalTodoReminderWaitAvailable()).toBe(true);
    raw.PreviewPersonalTodoReminderWaitNative.mockResolvedValueOnce(plan);expect(await desktop.previewPersonalTodoReminderWaitNative(q)).toEqual(plan);
    expect(raw.PreviewPersonalTodoReminderWaitNative).toHaveBeenCalledWith(q);expect(raw.PreviewPersonalTodoReminderWaitNative).toHaveBeenCalledTimes(1);
    expect(raw.StartPersonalTodoReminderWaitNative).not.toHaveBeenCalled();expect(raw.ReadPersonalTodoReminderWaitStatusNative).not.toHaveBeenCalled();noFallback();
    let resolve!:(v:unknown)=>void;raw.StartPersonalTodoReminderWaitNative.mockImplementationOnce(()=>new Promise(r=>{resolve=r}));
    const running=desktop.startPersonalTodoReminderWaitNative(start);expect(raw.StartPersonalTodoReminderWaitNative).toHaveBeenCalledWith(start);expect(raw.StartPersonalTodoReminderWaitNative).toHaveBeenCalledTimes(1);
    expect(raw.RequestPersonalTodoReminderWaitStopNative).not.toHaveBeenCalled();expect(raw.ReadPersonalTodoReminderWaitStatusNative).not.toHaveBeenCalled();
    const stopping={wait_id,review_digest,status:"stopping"};raw.RequestPersonalTodoReminderWaitStopNative.mockResolvedValueOnce(stopping);
    expect(await desktop.requestPersonalTodoReminderWaitStopNative(stop)).toEqual(stopping);expect(raw.RequestPersonalTodoReminderWaitStopNative).toHaveBeenCalledWith(stop);
    const stopped={...ended,status:"ended",reason:"stopped",check_attempted:false,result:undefined};resolve(stopped);expect(await running).toEqual(stopped);
    expect(raw.ReadPersonalTodoReminderWaitStatusNative).not.toHaveBeenCalled();expect(raw.StartPersonalTodoReminderWaitNative).toHaveBeenCalledTimes(1);
    raw.ReadPersonalTodoReminderWaitStatusNative.mockResolvedValueOnce(stopped);expect(await desktop.readPersonalTodoReminderWaitStatusNative(wait_id)).toEqual(stopped);
    expect(raw.ReadPersonalTodoReminderWaitStatusNative).toHaveBeenCalledWith(wait_id);expect(raw.ReadPersonalTodoReminderWaitStatusNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadPersonalTodoReminderStatusNative).not.toHaveBeenCalled();noFallback();
  });
  it("原授权等待结果unknown或错误不自动重启、重预览、重查或改原委托",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    raw.StartPersonalTodoReminderWaitNative.mockRejectedValueOnce(new Error("未核对"));
    await expect(desktop.startPersonalTodoReminderWaitNative(start)).rejects.toThrow("未核对");
    const unknown={wait_id,status:"unconfirmed"};
    raw.StartPersonalTodoReminderWaitNative.mockResolvedValueOnce(unknown);expect(await desktop.startPersonalTodoReminderWaitNative(start)).toEqual(unknown);
    expect(raw.StartPersonalTodoReminderWaitNative).toHaveBeenCalledTimes(2);expect(raw.ReadPersonalTodoReminderWaitStatusNative).not.toHaveBeenCalled();
    expect(raw.PreviewPersonalTodoReminderWaitNative).not.toHaveBeenCalled();expect(raw.RequestPersonalTodoReminderWaitStopNative).not.toHaveBeenCalled();
    raw.ReadPersonalTodoReminderWaitStatusNative.mockResolvedValueOnce(ended);expect(await desktop.readPersonalTodoReminderWaitStatusNative(wait_id)).toEqual(ended);
    expect(raw.ReadPersonalTodoReminderWaitStatusNative).toHaveBeenCalledTimes(1);expect(raw.StartPersonalTodoReminderWaitNative).toHaveBeenCalledTimes(2);noFallback();
  });
  it.each(["http","demo","cached"])("%s 客户端和缓存绑定逐次拒绝",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const cached=methods.map(m=>Bindings[m]) as Array<(v:unknown)=>Promise<unknown>>,clients=[desktop.previewPersonalTodoReminderWaitNative,desktop.startPersonalTodoReminderWaitNative,desktop.readPersonalTodoReminderWaitStatusNative,desktop.requestPersonalTodoReminderWaitStopNative] as Array<(v:unknown)=>Promise<unknown>>;
    delete win.__YIFOLD_HOST__;expect(desktop.nativePersonalTodoReminderWaitAvailable()).toBe(false);
    for(const [i,m] of methods.entries()){const value=[q,start,wait_id,stop][i];await expect(cached[i](value)).rejects.toThrow();await expect(clients[i](value)).rejects.toThrow();expect(raw[m]).not.toHaveBeenCalled();}noFallback();
  });
  it("原ID/rev、1..1440分钟有限窗口、精确UTC裁剪和单一许可，拒绝任意外部动作或旧watch ID",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    for(const [fn,dto] of [[Bindings.PreviewPersonalTodoReminderWaitNative,q],[Bindings.StartPersonalTodoReminderWaitNative,start],[Bindings.RequestPersonalTodoReminderWaitStopNative,stop]] as const){
      const call=fn as (...a:unknown[])=>Promise<unknown>;await expect(call()).rejects.toThrow();await expect(call(dto,{})).rejects.toThrow();
      const k=Object.keys(dto)[0],getter=vi.fn(),hidden=Object.defineProperty({...dto},k,{enumerable:false}),access=Object.defineProperty({...dto},k,{get:getter});
      for(const invalid of [Object.create(dto),hidden,access,{...dto,[Symbol()]:true},{...dto,role:"organizer"},{...dto,record_id},{...dto,reminder_id},{...dto,due_at},{...dto,mandate_until:until},{...dto,text:"fake"},{...dto,checks:1},{...dto,allow_public_read:true},{...dto,external_notification:true},{...dto,daemon:true},{...dto,auto_resume:true},{...dto,model:"example"},{...dto,path:"/tmp"}])await expect(call(invalid)).rejects.toThrow();
      expect(getter).not.toHaveBeenCalled();for(const key of Object.keys(dto)){const missing={...dto} as Record<string,unknown>;delete missing[key];await expect(call(missing)).rejects.toThrow();}
    }
    const p=desktop.previewPersonalTodoReminderWaitNative as (...a:unknown[])=>Promise<unknown>,s=desktop.startPersonalTodoReminderWaitNative as (...a:unknown[])=>Promise<unknown>;
    for(const invalid of [{mandate_id:record_id},{revision:0},{revision:1.1},{revision:"1"},{revision:Number.MAX_SAFE_INTEGER+1},{duration_minutes:0},{duration_minutes:1.1},{duration_minutes:1441},{allow_local_reminder:true}])await expect(p({...q,...invalid})).rejects.toThrow();
    for(const invalid of [{wait_id:"watch_"+"a".repeat(64)},{wait_id:mandate_id},{review_digest:"bad"},{allow_local_reminder:false},{allow_local_reminder:"true"},{created_at:"2026-12-27T01:00:00.123456789+00:00"},{until:"2026-12-27T02:00:00.12345679Z"},{until:created_at},{valid_until:"2026-12-27T01:05:00.123456788Z"},{valid_until:"2026-12-27T01:06:00.123456789Z"},{until:"2026-12-27T01:02:00.123456789Z"}])await expect(s({...start,...invalid})).rejects.toThrow();
    await expect(Bindings.ReadPersonalTodoReminderWaitStatusNative(mandate_id)).rejects.toThrow();
    await expect((Bindings.ReadPersonalTodoReminderWaitStatusNative as(...a:unknown[])=>Promise<unknown>)(wait_id,{})).rejects.toThrow();
    await expect(Bindings.RequestPersonalTodoReminderWaitStopNative({...stop,review_digest:"bad"})).rejects.toThrow();
    await expect(Bindings.RequestPersonalTodoReminderWaitStopNative({...stop,wait_id:mandate_id})).rejects.toThrow();
    for(const name of methods)expect(raw[name]).not.toHaveBeenCalled();noFallback();
    await p({...q,duration_minutes:1440});expect(raw.PreviewPersonalTodoReminderWaitNative).toHaveBeenCalledWith({...q,duration_minutes:1440});
    await s(start);expect(raw.StartPersonalTodoReminderWaitNative).toHaveBeenCalledWith(start);
    const edge={...start,until:"2026-12-27T02:00:00.123456788Z"};await s(edge);expect(raw.StartPersonalTodoReminderWaitNative).toHaveBeenCalledWith(edge);
    const clipped={...start,until:"2026-12-27T01:02:00.123456789Z",valid_until:"2026-12-27T01:02:00.123456789Z"};
    await s(clipped);expect(raw.StartPersonalTodoReminderWaitNative).toHaveBeenCalledWith(clipped);
    const nanosCut={...start,until:"2026-12-27T01:05:00.123456788Z",valid_until:"2026-12-27T01:05:00.123456788Z"};
    await s(nanosCut);expect(raw.StartPersonalTodoReminderWaitNative).toHaveBeenCalledWith(nanosCut);
  });
  it("原生缺任一独立等待方法或原委托状态能力，不显示该能力；不走旧watch/检查",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,RequestPersonalTodoReminderWaitStopNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalTodoReminderWaitAvailable()).toBe(false);
    await expect(desktop.requestPersonalTodoReminderWaitStopNative(stop)).rejects.toThrow();expect(raw.RequestPersonalTodoReminderWaitStopNative).not.toHaveBeenCalled();
    vi.resetModules();vi.doMock(path,()=>({...raw,ReadPersonalTodoReminderStatusNative:undefined}));expect((await import("../desktop/client")).desktop.nativePersonalTodoReminderWaitAvailable()).toBe(false);noFallback();
  });
});
