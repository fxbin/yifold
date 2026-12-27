import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const methods = ["TickSignalMandateNative", "ControlSignalMandateNative"] as const;
const raw=vi.hoisted(()=>({
  Health:vi.fn(), PreviewPublicSourceNative:vi.fn(), ConfirmPublicSourceNative:vi.fn(),
  PreviewSignalMandateNative:vi.fn(), ConfirmSignalMandateNative:vi.fn(), ReadSignalMandateStatusNative:vi.fn(),
  TickSignalMandateNative:vi.fn(), ControlSignalMandateNative:vi.fn(), StartRun:vi.fn(), PrepareSignalFollowupNative:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown; wails?:unknown; __YIFOLD_HOST__?:string; __YIFOLD_BRIDGE__?:unknown; __YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const id="mandate_123_"+"a".repeat(22);
const tick={mandate_id:id,revision:1,allow_public_read:true as const};
const control={mandate_id:id,revision:2,action:"pause" as const};
function reset(){
  delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({},"","/");
}
describe("原生信号委托一次执行、控制及冷读",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});
  afterEach(reset);
  it("同一编号和修订精确传递，未知结果仅返回不自动重试或读状态",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    expect(desktop.nativeSignalMandateControlAvailable()).toBe(true);
    const unknown={mandate_id:id,action:"tick",base_revision:tick.revision,status:"unconfirmed"};
    raw.TickSignalMandateNative.mockResolvedValue(unknown);
    expect(await desktop.tickSignalMandateNative(tick)).toEqual(unknown);
    expect(raw.TickSignalMandateNative).toHaveBeenCalledTimes(1);expect(raw.TickSignalMandateNative).toHaveBeenCalledWith(tick);
    expect(raw.ControlSignalMandateNative).not.toHaveBeenCalled();
    expect(raw.ReadSignalMandateStatusNative).not.toHaveBeenCalled();
    raw.ReadSignalMandateStatusNative.mockResolvedValue({mandate_id:id,status:"created",revision:2,last_check:{at:"2026-12-27T01:00:00.123456789Z",result:"pending",digest:"sha256:"+"a".repeat(64)},tick_allowed:false});
    expect((await desktop.readSignalMandateStatusNative(id)).last_check?.result).toBe("pending");
    expect(raw.ReadSignalMandateStatusNative).toHaveBeenCalledTimes(1);expect(raw.ReadSignalMandateStatusNative).toHaveBeenCalledWith(id);
    expect(raw.TickSignalMandateNative).toHaveBeenCalledTimes(1);
    expect(raw.StartRun).not.toHaveBeenCalled();expect(raw.PrepareSignalFollowupNative).not.toHaveBeenCalled();
  });
  it("控制操作不传公开读取许可；冲突错误不自动续跑",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    for(const action of ["pause","resume","revoke"] as const){
      const q={...control,action};const receipt={mandate_id:id,action,base_revision:2,new_revision:3,status:"applied"};
      raw.ControlSignalMandateNative.mockResolvedValueOnce(receipt);
      expect(await desktop.controlSignalMandateNative(q)).toEqual(receipt);expect(raw.ControlSignalMandateNative).toHaveBeenLastCalledWith(q);
    }
    raw.ControlSignalMandateNative.mockRejectedValueOnce(new Error("revision drift"));
    await expect(desktop.controlSignalMandateNative(control)).rejects.toThrow("revision drift");
    expect(raw.ControlSignalMandateNative).toHaveBeenCalledTimes(4);
    expect(raw.ReadSignalMandateStatusNative).not.toHaveBeenCalled();expect(raw.TickSignalMandateNative).not.toHaveBeenCalled();
    expect(raw.PreviewPublicSourceNative).not.toHaveBeenCalled();expect(raw.ConfirmPublicSourceNative).not.toHaveBeenCalled();
  });
  it.each(["demo","http","cached"] as const)("%s 模式拒绝客户端与直接绑定",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const calls=[Bindings.TickSignalMandateNative,Bindings.ControlSignalMandateNative] as Array<(q:unknown)=>Promise<unknown>>;
    delete win.__YIFOLD_HOST__;
    expect(desktop.nativeSignalMandateControlAvailable()).toBe(false);
    await expect(desktop.tickSignalMandateNative(tick)).rejects.toThrow();await expect(desktop.controlSignalMandateNative(control)).rejects.toThrow();
    await expect(calls[0](tick)).rejects.toThrow();await expect(calls[1](control)).rejects.toThrow();
    for(const name of methods)expect(raw[name]).not.toHaveBeenCalled();
  });
  it("每条固定 DTO 拒绝多余字段、缺字段、错误原编号与不精确修订",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    for(const [name,q] of [[methods[0],tick],[methods[1],control]] as const){
      const invoke=Bindings[name] as (...args:unknown[])=>Promise<unknown>;
      await expect(invoke()).rejects.toThrow();await expect(invoke(q,{})).rejects.toThrow();
      for(const key of Object.keys(q)){const missing={...q} as Record<string,unknown>;delete missing[key];await expect(invoke(missing)).rejects.toThrow();}
      const getter=vi.fn();const access=Object.defineProperty({...q},"revision",{get:getter});
      const hidden=Object.defineProperty({...q},"revision",{enumerable:false,value:1});
      for(const bad of [Object.create(q),access,hidden,{...q,[Symbol()]:true},{...q,role:"explorer"},{...q,url:"https://example.test"}, {...q,match:"x"}, {...q,workspace:"/tmp"}, {...q,checks:1}, {...q,mandate_id:"../state"}])await expect(invoke(bad)).rejects.toThrow();
      expect(getter).not.toHaveBeenCalled();
      for(const revision of [0,-1,0.1,"1",NaN,Infinity,Number.MAX_SAFE_INTEGER+1])await expect(invoke({...q,revision})).rejects.toThrow();
      expect(raw[name]).not.toHaveBeenCalled();
    }
    const direct=desktop.tickSignalMandateNative as (...args:unknown[])=>Promise<unknown>;
    const ctrl=desktop.controlSignalMandateNative as (...args:unknown[])=>Promise<unknown>;
    await expect(direct(tick,control)).rejects.toThrow();await expect(ctrl(control,tick)).rejects.toThrow();
    for(const p of [false,"true",1,null,undefined])await expect(direct({...tick,allow_public_read:p})).rejects.toThrow();
    await expect(direct({...tick,action:"tick"})).rejects.toThrow();
    await expect(ctrl({...control,action:"tick"})).rejects.toThrow();await expect(ctrl({...control,allow_public_read:true})).rejects.toThrow();
    expect(raw.TickSignalMandateNative).not.toHaveBeenCalled();expect(raw.ControlSignalMandateNative).not.toHaveBeenCalled();
    await direct({...tick,revision:Number.MAX_SAFE_INTEGER});expect(raw.TickSignalMandateNative).toHaveBeenLastCalledWith({...tick,revision:Number.MAX_SAFE_INTEGER});
  });
  it("旧版原生缺方法时独立隐藏对应入口，且不回退 HTTP 或演示",async()=>{
    win.__YIFOLD_HOST__="wails";
    vi.doMock(path,()=>({...raw, ConfirmPublicSourceNative:undefined, ControlSignalMandateNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativePublicSourceAvailable()).toBe(false);
    expect(desktop.nativeSignalMandateAvailable()).toBe(true);
    expect(desktop.nativeSignalMandateControlAvailable()).toBe(false);
    await expect(desktop.controlSignalMandateNative(control)).rejects.toThrow();
    expect(raw.ControlSignalMandateNative).not.toHaveBeenCalled();
  });
});
