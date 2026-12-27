import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { DiscoveryNativeRunView, NativeSelectedDiscoveryRunRequest } from "../desktop/types";

const f=vi.hoisted(()=>{
  const item=(s:string)=>"item_123456789_"+s.repeat(22);
  return {mandate:"mandate_123456789_"+"a".repeat(22),intent:item("b"),signal:item("c"),constraint:item("d"),caseID:item("e"),counter:item("f"),
    study:"study_"+"1".repeat(64),foreign:"study_"+"5".repeat(64),input:"sha256:"+"1".repeat(64),
    review:"sha256:"+"2".repeat(64),plan:"sha256:"+"3".repeat(64),report:"sha256:"+"4".repeat(64)};
});
const raw=vi.hoisted(()=>({
  Health:vi.fn(async()=>({ok:true})),
  ConfirmSelectedDiscoveryRunNative:vi.fn(async(q:NativeSelectedDiscoveryRunRequest):Promise<DiscoveryNativeRunView>=>{
    if(q.plan_review_digest!==f.plan)throw new Error("stale plan");
    return {study_id:f.study,input_digest:q.input_digest,review_digest:q.review_digest,plan_review_digest:q.plan_review_digest,
      state:"awaiting_choice",phase:"awaiting_choice",report_digest:f.report};
  }),
  ReadSelectedDiscoveryRunStatusNative:vi.fn(async(id:string):Promise<DiscoveryNativeRunView>=>({study_id:id,input_digest:"sha256:"+id.slice("study_".length),state:"not_started"})),
  PreviewSelectedDiscoveryNative:vi.fn(),ReviewSelectedDiscoverySendPlanNative:vi.fn(),ReadDiscoveryReportNative:vi.fn(),
  ChooseDiscoveryNative:vi.fn(),ConfirmDiscoveryAdoptionNative:vi.fn(),StartRun:vi.fn(),ProbeProvider:vi.fn(),ConfirmProviderAdmission:vi.fn(),
  ConfirmAssistantProbeNative:vi.fn(),ConfirmAssistantAdmissionNative:vi.fn(),
}));
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown,wails?:unknown,__YIFOLD_HOST__?:string,__YIFOLD_BRIDGE__?:unknown,__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
function clearGlobals(){
  delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({},"","/");
}
const q:NativeSelectedDiscoveryRunRequest={
  id:f.mandate,revision:3,intent_id:f.intent,signal_id:f.signal,constraint_id:f.constraint,decision_version:2,
  trial:"week_1",case_id:f.caseID,counterexample_id:f.counter,input_digest:f.input,review_digest:f.review,
  plan_review_digest:f.plan,allow_selected_memory:true,
};
function expectNoOtherActions(){
  for(const method of [raw.PreviewSelectedDiscoveryNative,raw.ReviewSelectedDiscoverySendPlanNative,raw.ReadDiscoveryReportNative,raw.ChooseDiscoveryNative,
    raw.ConfirmDiscoveryAdoptionNative,raw.StartRun,raw.ProbeProvider,raw.ConfirmProviderAdmission,raw.ConfirmAssistantProbeNative,raw.ConfirmAssistantAdmissionNative])
    expect(method).not.toHaveBeenCalled();
}
describe("原生探索明确授权五类资料及已核对发送计划",()=>{
  beforeEach(()=>{vi.resetModules();vi.clearAllMocks();clearGlobals()});
  afterEach(clearGlobals);
  it("精确三摘要和显式资料同意才确认原生发送，不自动读报告或采用",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    expect(desktop.nativeSelectedDiscoveryRunAvailable()).toBe(true);
    const result=await desktop.confirmSelectedDiscoveryRunNative(q);
    expect(raw.ConfirmSelectedDiscoveryRunNative).toHaveBeenCalledWith(q);
    expect(raw.ConfirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(1);
    expect(result).toEqual({study_id:f.study,input_digest:f.input,review_digest:f.review,plan_review_digest:f.plan,state:"awaiting_choice",phase:"awaiting_choice",report_digest:f.report});
    expect(raw.ReadSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
  it("冷读只针对明确study编号，未领取、旧CLI外部回执与不确定原生回执必须分离",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    const unknown:DiscoveryNativeRunView={study_id:f.study,input_digest:f.input,review_digest:f.review,plan_review_digest:f.plan,state:"unconfirmed",phase:"proposal_started"};
    const foreign:DiscoveryNativeRunView={study_id:f.foreign,input_digest:"sha256:"+f.foreign.slice("study_".length),state:"foreign_receipt"};
    raw.ReadSelectedDiscoveryRunStatusNative.mockResolvedValueOnce(unknown).mockResolvedValueOnce(foreign);
    expect(await desktop.readSelectedDiscoveryRunStatusNative(f.study)).toEqual(unknown);
    expect(await desktop.readSelectedDiscoveryRunStatusNative(f.foreign)).toEqual(foreign);
    expect(await desktop.readSelectedDiscoveryRunStatusNative(f.study)).toEqual({study_id:f.study,input_digest:f.input,state:"not_started"});
    expect(raw.ReadSelectedDiscoveryRunStatusNative).toHaveBeenNthCalledWith(1,f.study);
    expect(raw.ReadSelectedDiscoveryRunStatusNative).toHaveBeenNthCalledWith(2,f.foreign);
    expect(raw.ConfirmSelectedDiscoveryRunNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
  it("旧发送计划或未知传输结果不自动重核、重试、读取报告、采用；只可冷读原编号",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop,DesktopError}=await import("../desktop/client");
    const stale={...q,plan_review_digest:"sha256:"+"9".repeat(64)};
    await expect(desktop.confirmSelectedDiscoveryRunNative(stale)).rejects.toBeInstanceOf(DesktopError);
    raw.ConfirmSelectedDiscoveryRunNative.mockRejectedValueOnce({code:"conflict",message:"result not confirmed"});
    await expect(desktop.confirmSelectedDiscoveryRunNative(q)).rejects.toBeInstanceOf(DesktopError);
    expect(raw.ConfirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(2);
    expect(raw.ReadSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expectNoOtherActions();
    const stopped:DiscoveryNativeRunView={study_id:f.study,input_digest:f.input,review_digest:f.review,plan_review_digest:f.plan,state:"stopped",phase:"challenge_stopped"};
    raw.ReadSelectedDiscoveryRunStatusNative.mockResolvedValueOnce(stopped);
    expect(await desktop.readSelectedDiscoveryRunStatusNative(f.study)).toEqual(stopped);
    expect(raw.ConfirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(2);expectNoOtherActions();
  });
  it("拒绝缺失或错误的五类ID、版本、试验名、三摘要和literal true，不接受凭据/配置/旧确认等额外字段",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const missingConsent={...q} as Partial<NativeSelectedDiscoveryRunRequest>;delete missingConsent.allow_selected_memory;
    const missingPlan={...q} as Partial<NativeSelectedDiscoveryRunRequest>;delete missingPlan.plan_review_digest;
    const invalid:unknown[]=[null,missingConsent,missingPlan,{...q,allow_selected_memory:false},{...q,allow_selected_memory:"true"},{...q,allow_selected_memory:1},
      {...q,id:"../other"},{...q,revision:0},{...q,revision:Number.MAX_SAFE_INTEGER+1},{...q,decision_version:"2"},
      {...q,decision_version:0},{...q,trial:"../other"},{...q,trial:"week_1\n"},{...q,trial:"a".repeat(49)},
      {...q,intent_id:f.signal},{...q,case_id:f.counter},{...q,counterexample_id:f.constraint},{...q,constraint_id:undefined},
      {...q,intent_id:"item_bad"},{...q,signal_id:f.signal+"\n"},{...q,plan_review_digest:f.input},{...q,plan_review_digest:f.review},
      {...q,input_digest:f.review},{...q,plan_review_digest:"sha256:bad"},{...q,input_digest:f.input+"\n"},{...q,review_digest:f.review.toUpperCase()},
      ...["confirm","allow","confirm_digest","provider","provider_id","model","protocol","credentials","api_key","path","workspace","state_dir","config","role","prompt","study_id","report_digest","reason"].map(k=>({...q,[k]:f.review}))];
    for(const request of invalid){
      await expect(desktop.confirmSelectedDiscoveryRunNative(request as NativeSelectedDiscoveryRunRequest)).rejects.toThrow();
      await expect(Bindings.ConfirmSelectedDiscoveryRunNative(request as NativeSelectedDiscoveryRunRequest)).rejects.toThrow();
    }
    const getter=vi.fn(()=>true);const accessor={...q};Object.defineProperty(accessor,"allow_selected_memory",{enumerable:true,get:getter});
    await expect(Bindings.ConfirmSelectedDiscoveryRunNative(accessor)).rejects.toThrow();expect(getter).not.toHaveBeenCalled();
    await expect(Bindings.ConfirmSelectedDiscoveryRunNative(Object.assign(Object.create({provider:"other"}),q))).rejects.toThrow();
    const nonenum={...q};Object.defineProperty(nonenum,"plan_review_digest",{enumerable:false,value:f.plan});
    await expect(Bindings.ConfirmSelectedDiscoveryRunNative(nonenum)).rejects.toThrow();
    await expect(Bindings.ConfirmSelectedDiscoveryRunNative({...q,[Symbol()]:f.plan})).rejects.toThrow();
    const direct=Bindings.ConfirmSelectedDiscoveryRunNative as (...args:unknown[])=>Promise<DiscoveryNativeRunView>;
    const client=desktop.confirmSelectedDiscoveryRunNative as (...args:unknown[])=>Promise<DiscoveryNativeRunView>;
    await expect(direct(q,"extra")).rejects.toThrow();await expect(client(q,"extra")).rejects.toThrow();
    for(const id of ["",f.study+"\n",f.study.toUpperCase(),"study_bad","../other"]){
      await expect(desktop.readSelectedDiscoveryRunStatusNative(id)).rejects.toThrow();
      await expect(Bindings.ReadSelectedDiscoveryRunStatusNative(id)).rejects.toThrow();
    }
    const status=desktop.readSelectedDiscoveryRunStatusNative as (...args:unknown[])=>Promise<DiscoveryNativeRunView>;
    await expect(status()).rejects.toThrow();await expect(status(f.study,"extra")).rejects.toThrow();
    expect(raw.ConfirmSelectedDiscoveryRunNative).not.toHaveBeenCalled();expect(raw.ReadSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expectNoOtherActions();
    await Bindings.ConfirmSelectedDiscoveryRunNative(Object.assign(Object.create(null),q));
    expect(raw.ConfirmSelectedDiscoveryRunNative).toHaveBeenCalledWith(q);expectNoOtherActions();
  });
  it.each(["http","demo"] as const)("%s 客户端与底层桥都拒绝发送或查原回执",async(mode)=>{
    const fake={ConfirmSelectedDiscoveryRunNative:vi.fn(),ReadSelectedDiscoveryRunStatusNative:vi.fn()};
    if(mode==="demo")win.__YIFOLD_BRIDGE__=fake;
    const {desktop}=await import("../desktop/client");const {Bindings,bridgeMode}=await import("../desktop/wails-api");
    expect(bridgeMode()).toBe(mode);expect(desktop.nativeSelectedDiscoveryRunAvailable()).toBe(false);
    await expect(desktop.confirmSelectedDiscoveryRunNative(q)).rejects.toThrow();await expect(desktop.readSelectedDiscoveryRunStatusNative(f.study)).rejects.toThrow();
    await expect(Bindings.ConfirmSelectedDiscoveryRunNative(q)).rejects.toThrow();await expect(Bindings.ReadSelectedDiscoveryRunStatusNative(f.study)).rejects.toThrow();
    for(const method of Object.values(fake))expect(method).not.toHaveBeenCalled();
    expect(raw.ConfirmSelectedDiscoveryRunNative).not.toHaveBeenCalled();expect(raw.ReadSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
  it("即使缓存过原生绑定，也不能在宿主切换后调用",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {Bindings}=await import("../desktop/wails-api");
    const confirm=Bindings.ConfirmSelectedDiscoveryRunNative,status=Bindings.ReadSelectedDiscoveryRunStatusNative;
    expect((await status(f.study)).state).toBe("not_started");
    delete win.__YIFOLD_HOST__;
    await expect(confirm(q)).rejects.toThrow();await expect(status(f.study)).rejects.toThrow();
    expect(raw.ReadSelectedDiscoveryRunStatusNative).toHaveBeenCalledTimes(1);expect(raw.ConfirmSelectedDiscoveryRunNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
});
