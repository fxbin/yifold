import { afterEach,beforeEach,describe,expect,it,vi } from "vitest";
import type { DiscoveryNativeRunView,DiscoveryNativeStopView,NativeSelectedDiscoveryRunRequest,NativeSelectedDiscoveryStopRequest } from "../desktop/types";

const f=vi.hoisted(()=>{
  const item=(s:string)=>"item_123456789_"+s.repeat(22);
  return {mandate:"mandate_123456789_"+"a".repeat(22),intent:item("b"),signal:item("c"),constraint:item("d"),caseID:item("e"),counter:item("f"),
    study:"study_"+"1".repeat(64),input:"sha256:"+"1".repeat(64),review:"sha256:"+"2".repeat(64),plan:"sha256:"+"3".repeat(64),other:"sha256:"+"4".repeat(64)};
});
const raw=vi.hoisted(()=>({
  Health:vi.fn(async()=>({ok:true})),
  ConfirmSelectedDiscoveryRunNative:vi.fn(async(_q:NativeSelectedDiscoveryRunRequest):Promise<DiscoveryNativeRunView>=>({study_id:f.study,input_digest:f.input,state:"unconfirmed"})),
  ReadSelectedDiscoveryRunStatusNative:vi.fn(async(id:string):Promise<DiscoveryNativeRunView>=>({study_id:id,input_digest:"sha256:"+id.slice(6),state:"not_started"})),
  RequestSelectedDiscoveryRunStopNative:vi.fn(async(q:NativeSelectedDiscoveryStopRequest):Promise<DiscoveryNativeStopView>=>({...q,state:q.plan_review_digest===f.plan?"stop_requested":"not_running"})),
  PreviewSelectedDiscoveryNative:vi.fn(),ReviewSelectedDiscoverySendPlanNative:vi.fn(),ReadDiscoveryReportNative:vi.fn(),
  ConfirmDiscoveryAdoptionNative:vi.fn(),CancelRun:vi.fn(),StartRun:vi.fn(),ProbeProvider:vi.fn(),ConfirmAssistantProbeNative:vi.fn(),
}));
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);

type Globals={_wails?:unknown,wails?:unknown,__YIFOLD_HOST__?:string,__YIFOLD_BRIDGE__?:unknown,__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
function clearGlobals(){
  delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({},"","/");
}
const stop:NativeSelectedDiscoveryStopRequest={study_id:f.study,plan_review_digest:f.plan};
const run:NativeSelectedDiscoveryRunRequest={
  id:f.mandate,revision:3,intent_id:f.intent,signal_id:f.signal,constraint_id:f.constraint,decision_version:2,
  trial:"week_1",case_id:f.caseID,counterexample_id:f.counter,input_digest:f.input,review_digest:f.review,
  plan_review_digest:f.plan,allow_selected_memory:true,
};
function expectNoOtherActions(){
  for(const fn of [raw.PreviewSelectedDiscoveryNative,raw.ReviewSelectedDiscoverySendPlanNative,raw.ReadDiscoveryReportNative,
    raw.ConfirmDiscoveryAdoptionNative,raw.CancelRun,raw.StartRun,raw.ProbeProvider,raw.ConfirmAssistantProbeNative])expect(fn).not.toHaveBeenCalled();
}
describe("原生探索独立显式本机停止与已核实资源摘要",()=>{
  beforeEach(()=>{vi.resetModules();vi.clearAllMocks();clearGlobals()});afterEach(clearGlobals);
  it("原确认在途时只显式发送独立停止请求，不自动冷读或重发送，也不把Stop ACK当原结果",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    let finish!: (v:DiscoveryNativeRunView)=>void;
    const deferred=new Promise<DiscoveryNativeRunView>(resolve=>{finish=resolve;});
    raw.ConfirmSelectedDiscoveryRunNative.mockReturnValueOnce(deferred);
    let settled=false;
    const original=desktop.confirmSelectedDiscoveryRunNative(run).then(v=>{settled=true;return v;});
    await vi.waitFor(()=>expect(raw.ConfirmSelectedDiscoveryRunNative).toHaveBeenCalledWith(run));
    expect(raw.RequestSelectedDiscoveryRunStopNative).not.toHaveBeenCalled();
    const ack=await desktop.requestSelectedDiscoveryRunStopNative(stop);
    expect(ack).toEqual({...stop,state:"stop_requested"});expect(raw.RequestSelectedDiscoveryRunStopNative).toHaveBeenCalledWith(stop);expect(settled).toBe(false);
    expect(raw.ReadSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expect(raw.ConfirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(1);expectNoOtherActions();
    const prior:DiscoveryNativeRunView={study_id:f.study,input_digest:f.input,review_digest:f.review,plan_review_digest:f.plan,state:"unconfirmed",phase:"proposal_started"};
    finish(prior);expect(await original).toEqual(prior);expect(raw.RequestSelectedDiscoveryRunStopNative).toHaveBeenCalledTimes(1);expectNoOtherActions();
  });
  it("not_running或失败只表示本机ACK未确认；绝不猜测原运行、远端停止或费用",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop,DesktopError}=await import("../desktop/client");
    const mismatch={...stop,plan_review_digest:f.other};
    expect(await desktop.requestSelectedDiscoveryRunStopNative(mismatch)).toEqual({...mismatch,state:"not_running"});
    raw.RequestSelectedDiscoveryRunStopNative.mockRejectedValueOnce({code:"conflict",message:"stop unavailable"});
    await expect(desktop.requestSelectedDiscoveryRunStopNative(stop)).rejects.toBeInstanceOf(DesktopError);
    expect(raw.RequestSelectedDiscoveryRunStopNative).toHaveBeenCalledTimes(2);
    expect(raw.ReadSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expect(raw.ConfirmSelectedDiscoveryRunNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
  it("同原状态接口保留分别已核实与未知的两阶段资源；未知不存在，已核实零用量/耗时不被吞掉",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    const partial:DiscoveryNativeRunView={study_id:f.study,input_digest:f.input,review_digest:f.review,plan_review_digest:f.plan,state:"stopped",phase:"challenge_stopped",
      resources:{stages:[{role_id:"discovery-planner",ordinal:1,input_token_cap:4096,output_token_cap:1024,usage_status:"verified",actual_input_tokens:12,actual_output_tokens:3,actual_total_tokens:15,request_elapsed_ms:0},
        {role_id:"discovery-reviewer",ordinal:2,input_token_cap:4096,output_token_cap:1024,usage_status:"unknown"}],verified_stage_count:1,cost_status:"unknown"}};
    const full:DiscoveryNativeRunView={...partial,state:"awaiting_choice",phase:"awaiting_choice",report_digest:f.other,
      resources:{stages:[partial.resources!.stages[0],{...partial.resources!.stages[1],usage_status:"verified",actual_input_tokens:0,actual_output_tokens:0,actual_total_tokens:0,request_elapsed_ms:0}],verified_stage_count:2,total_input_tokens:12,total_output_tokens:3,total_tokens:15,cost_status:"unknown"}};
    raw.ReadSelectedDiscoveryRunStatusNative.mockResolvedValueOnce(partial).mockResolvedValueOnce(full);
    const observed=await desktop.readSelectedDiscoveryRunStatusNative(f.study);expect(observed).toEqual(partial);
    expect(observed.resources!.stages[1]).not.toHaveProperty("actual_total_tokens");expect(observed.resources).not.toHaveProperty("total_tokens");expect(observed.resources!.stages[0].request_elapsed_ms).toBe(0);
    const complete=await desktop.readSelectedDiscoveryRunStatusNative(f.study);expect(complete).toEqual(full);expect(complete.resources!.stages[1].actual_total_tokens).toBe(0);
    const missing=await desktop.readSelectedDiscoveryRunStatusNative(f.study);expect(missing.resources).toBeUndefined();
    expect(raw.ReadSelectedDiscoveryRunStatusNative).toHaveBeenNthCalledWith(1,f.study);expect(raw.ReadSelectedDiscoveryRunStatusNative).toHaveBeenCalledTimes(3);
    expect(raw.RequestSelectedDiscoveryRunStopNative).not.toHaveBeenCalled();expect(raw.ConfirmSelectedDiscoveryRunNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
  it("停止只接收两个显式own fields，不接受旧run_id、任意路径、原因或配置；拒绝缺参/额外实参",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const direct=Bindings.RequestSelectedDiscoveryRunStopNative as (...args:unknown[])=>Promise<DiscoveryNativeStopView>;
    const client=desktop.requestSelectedDiscoveryRunStopNative as (...args:unknown[])=>Promise<DiscoveryNativeStopView>;
    await expect(direct()).rejects.toThrow();await expect(direct(stop,"extra")).rejects.toThrow();
    await expect(client()).rejects.toThrow();await expect(client(stop,"extra")).rejects.toThrow();
    const invalid:unknown[]=[null,{study_id:f.study},{plan_review_digest:f.plan},{...stop,study_id:"study_bad"},{...stop,study_id:f.study+"\n"},
      {...stop,plan_review_digest:f.plan+"\n"},{...stop,plan_review_digest:f.plan.toUpperCase()},{...stop,plan_review_digest:undefined},
      ...["run_id","id","reason","provider","model","role","path","config","workspace","state_dir","input_digest","review_digest","allow_selected_memory","force","credential"].map(k=>({...stop,[k]:"other"}))];
    for(const q of invalid){
      await expect(Bindings.RequestSelectedDiscoveryRunStopNative(q as NativeSelectedDiscoveryStopRequest)).rejects.toThrow();
      await expect(desktop.requestSelectedDiscoveryRunStopNative(q as NativeSelectedDiscoveryStopRequest)).rejects.toThrow();
    }
    const getter=vi.fn(()=>f.plan);const accessor={...stop};Object.defineProperty(accessor,"plan_review_digest",{enumerable:true,get:getter});
    await expect(Bindings.RequestSelectedDiscoveryRunStopNative(accessor)).rejects.toThrow();expect(getter).not.toHaveBeenCalled();
    await expect(Bindings.RequestSelectedDiscoveryRunStopNative(Object.assign(Object.create({reason:"other"}),stop))).rejects.toThrow();
    const nonenum={...stop};Object.defineProperty(nonenum,"study_id",{enumerable:false,value:f.study});await expect(Bindings.RequestSelectedDiscoveryRunStopNative(nonenum)).rejects.toThrow();
    await expect(Bindings.RequestSelectedDiscoveryRunStopNative({...stop,[Symbol()]:f.plan})).rejects.toThrow();
    expect(raw.RequestSelectedDiscoveryRunStopNative).not.toHaveBeenCalled();expect(raw.ReadSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expect(raw.ConfirmSelectedDiscoveryRunNative).not.toHaveBeenCalled();expectNoOtherActions();
    await Bindings.RequestSelectedDiscoveryRunStopNative(Object.assign(Object.create(null),stop));expect(raw.RequestSelectedDiscoveryRunStopNative).toHaveBeenCalledWith(stop);
  });
  it.each(["http","demo"] as const)("%s桥拒绝Stop",async(mode)=>{
    const fake={RequestSelectedDiscoveryRunStopNative:vi.fn()};
    if(mode==="demo")win.__YIFOLD_BRIDGE__=fake;
    const {desktop}=await import("../desktop/client");const {Bindings,bridgeMode}=await import("../desktop/wails-api");
    expect(bridgeMode()).toBe(mode);expect(desktop.nativeSelectedDiscoveryRunAvailable()).toBe(false);
    await expect(desktop.requestSelectedDiscoveryRunStopNative(stop)).rejects.toThrow();await expect(Bindings.RequestSelectedDiscoveryRunStopNative(stop)).rejects.toThrow();
    expect(fake.RequestSelectedDiscoveryRunStopNative).not.toHaveBeenCalled();expect(raw.RequestSelectedDiscoveryRunStopNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
  it("已缓存Stop函数也逐次核对宿主",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {Bindings}=await import("../desktop/wails-api");const cached=Bindings.RequestSelectedDiscoveryRunStopNative;
    expect(await cached(stop)).toEqual({...stop,state:"stop_requested"});delete win.__YIFOLD_HOST__;
    await expect(cached(stop)).rejects.toThrow();expect(raw.RequestSelectedDiscoveryRunStopNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expect(raw.ConfirmSelectedDiscoveryRunNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
});
