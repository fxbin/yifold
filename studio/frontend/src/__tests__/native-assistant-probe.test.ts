import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AssistantProbePlan, AssistantProbeReceipt, NativeAssistantProbeConfirmRequest } from "../desktop/types";

const f=vi.hoisted(()=>({id:"probe_"+"a".repeat(32),digest:"sha256:"+"1".repeat(64),endpoint:"sha256:"+"2".repeat(64),evidence:"sha256:"+"3".repeat(64)}));
const raw=vi.hoisted(()=>{
  const bounds={credential_status:"not_checked" as const,max_requests:0 as const,per_request_max_output_tokens:0,total_max_output_tokens:0,
    per_request_max_input_tokens:0,total_max_input_tokens:0,max_wall_seconds:0,total_max_cost_usd:0};
  const blocked:AssistantProbePlan={probe_id:f.id,status:"blocked",reason:"missing_connector",...bounds};
  return {
    Health:vi.fn(async()=>({ok:true})),
    PreviewAssistantProbeNative:vi.fn(async():Promise<AssistantProbePlan>=>blocked),
    ConfirmAssistantProbeNative:vi.fn(async(q:NativeAssistantProbeConfirmRequest):Promise<AssistantProbeReceipt>=>({
      probe_id:q.probe_id,preview_digest:q.preview_digest,state:"completed",reserved_legs:2,
      observation:{result:"pass",request_count:2,legs:[
        {request:1,input_tokens:30,output_tokens:10,total_tokens:40,usage_known:true},
        {request:2,input_tokens:40,output_tokens:5,total_tokens:45,usage_known:true},
      ],evidence_fingerprint:f.evidence},
    })),
    ReadAssistantProbeStatusNative:vi.fn(async(id:string):Promise<AssistantProbeReceipt>=>({
      probe_id:id,preview_digest:"",state:"not_started",reserved_legs:0,
    })),
    ProbeProvider:vi.fn(),ConfirmProviderAdmission:vi.fn(),StartRun:vi.fn(),
  };
});
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);

type Globals={_wails?:unknown,wails?:unknown,__YIFOLD_HOST__?:string,__YIFOLD_BRIDGE__?:unknown,__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
function clearGlobals(){
  delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({},"","/");
}
const confirmation:NativeAssistantProbeConfirmRequest={probe_id:f.id,preview_digest:f.digest};
function expectNoOrdinaryActions(){
  expect(raw.ProbeProvider).not.toHaveBeenCalled();expect(raw.ConfirmProviderAdmission).not.toHaveBeenCalled();expect(raw.StartRun).not.toHaveBeenCalled();
}
describe("原生助手独立合成准入探测",()=>{
  beforeEach(()=>{vi.resetModules();vi.clearAllMocks();clearGlobals()});
  afterEach(clearGlobals);
  it("配置缺失只返回阻断预览，不探测或隐式选择模型",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    expect(desktop.nativeAssistantProbeAvailable()).toBe(true);
    const p=await desktop.previewAssistantProbeNative();
    expect(p.status).toBe("blocked");expect(p.reason).toBe("missing_connector");expect(p.credential_status).toBe("not_checked");
    expect(p.preview_digest).toBeUndefined();expect(p.max_requests).toBe(0);expect(raw.PreviewAssistantProbeNative).toHaveBeenCalledWith();
    expect(raw.ConfirmAssistantProbeNative).not.toHaveBeenCalled();expect(raw.ReadAssistantProbeStatusNative).not.toHaveBeenCalled();expectNoOrdinaryActions();
  });
  it("独立两程预览、明确确认和冷读分开传递，记录发送观察而不自动准入",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    const plan:AssistantProbePlan={probe_id:f.id,preview_digest:f.digest,status:"reviewable",provider_id:"custom",model:"synthetic-model",
      protocol:"anthropic-messages",endpoint_origin:"https://example.org",endpoint_identity:f.endpoint,credential_status:"not_checked",
      max_requests:2,per_request_max_output_tokens:1024,total_max_output_tokens:2048,per_request_max_input_tokens:4096,total_max_input_tokens:8192,
      max_wall_seconds:30,total_max_cost_usd:0};
    raw.PreviewAssistantProbeNative.mockResolvedValueOnce(plan);
    expect(await desktop.previewAssistantProbeNative()).toEqual(plan);
    expect(raw.ConfirmAssistantProbeNative).not.toHaveBeenCalled();
    const completed=await desktop.confirmAssistantProbeNative(confirmation);
    expect(raw.ConfirmAssistantProbeNative).toHaveBeenCalledWith(confirmation);
    expect(completed.state).toBe("completed");expect(completed.reserved_legs).toBe(2);
    expect(completed.observation?.request_count).toBe(2);expect(completed.observation?.evidence_fingerprint).toBe(f.evidence);
    expect(raw.ReadAssistantProbeStatusNative).not.toHaveBeenCalled();expectNoOrdinaryActions();
    const before=await desktop.readAssistantProbeStatusNative(f.id);
    expect(before.state).toBe("not_started");expect(before.preview_digest).toBe("");expect(before.observation).toBeUndefined();
    expect(raw.ReadAssistantProbeStatusNative).toHaveBeenCalledWith(f.id);
    expect(raw.ConfirmAssistantProbeNative).toHaveBeenCalledTimes(1);expectNoOrdinaryActions();
  });
  it("严格禁止额外配置、材料、路径、角色、摘要与访问器；无参数预览和精确编号冷读",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const directPreview=Bindings.PreviewAssistantProbeNative as (...args:unknown[])=>Promise<AssistantProbePlan>;
    await expect(directPreview({model:"other"})).rejects.toThrow();
    await expect(directPreview("unexpected")).rejects.toThrow();
    const clientPreview=desktop.previewAssistantProbeNative as (...args:unknown[])=>Promise<AssistantProbePlan>;
    await expect(clientPreview({model:"other"})).rejects.toThrow();
    const clientConfirm=desktop.confirmAssistantProbeNative as (...args:unknown[])=>Promise<AssistantProbeReceipt>;
    await expect(clientConfirm(confirmation,"unexpected")).rejects.toThrow();
    const clientStatus=desktop.readAssistantProbeStatusNative as (...args:unknown[])=>Promise<AssistantProbeReceipt>;
    await expect(clientStatus(f.id,"unexpected")).rejects.toThrow();
    for(const id of ["../other","probe_bad","probe_"+"A".repeat(32),f.id+"\n",""]) await expect(Bindings.ReadAssistantProbeStatusNative(id)).rejects.toThrow();
    const invalid:unknown[]=[{...confirmation,probe_id:"probe_bad"},{...confirmation,preview_digest:undefined},{...confirmation,preview_digest:"sha256:wrong"},
      {...confirmation,preview_digest:f.digest+"\n"},{...confirmation,provider:"other"},{...confirmation,model:"other"},{...confirmation,config:"/other"},
      {...confirmation,workspace:"/other"},{...confirmation,state_dir:"/other"},{...confirmation,role:"other"},{...confirmation,prompt:"personal"},
      {...confirmation,api_key:"synthetic"},{...confirmation,plan_review_digest:f.digest},{...confirmation,review_digest:f.digest},{...confirmation,allow:"memory"}];
    for(const q of invalid){
      await expect(desktop.confirmAssistantProbeNative(q as NativeAssistantProbeConfirmRequest)).rejects.toThrow();
      await expect(Bindings.ConfirmAssistantProbeNative(q as NativeAssistantProbeConfirmRequest)).rejects.toThrow();
    }
    const getter=vi.fn(()=>f.digest);const accessor={...confirmation};Object.defineProperty(accessor,"preview_digest",{enumerable:true,get:getter});
    await expect(Bindings.ConfirmAssistantProbeNative(accessor)).rejects.toThrow();expect(getter).not.toHaveBeenCalled();
    await expect(Bindings.ConfirmAssistantProbeNative(Object.assign(Object.create({provider:"other"}),confirmation))).rejects.toThrow();
    expect(raw.PreviewAssistantProbeNative).not.toHaveBeenCalled();expect(raw.ConfirmAssistantProbeNative).not.toHaveBeenCalled();expect(raw.ReadAssistantProbeStatusNative).not.toHaveBeenCalled();expectNoOrdinaryActions();
    await Bindings.ConfirmAssistantProbeNative(Object.assign(Object.create(null),confirmation));
    expect(raw.ConfirmAssistantProbeNative).toHaveBeenCalledWith(confirmation);expectNoOrdinaryActions();
  });
  it.each(["http","demo"] as const)("%s 客户端和直接绑定拒绝探测或读取回执",async(mode)=>{
    const fake={PreviewAssistantProbeNative:vi.fn(),ConfirmAssistantProbeNative:vi.fn(),ReadAssistantProbeStatusNative:vi.fn()};
    if(mode==="demo")win.__YIFOLD_BRIDGE__=fake;
    const {desktop}=await import("../desktop/client");const {Bindings,bridgeMode}=await import("../desktop/wails-api");
    expect(bridgeMode()).toBe(mode);expect(desktop.nativeAssistantProbeAvailable()).toBe(false);
    await expect(desktop.previewAssistantProbeNative()).rejects.toThrow();await expect(desktop.confirmAssistantProbeNative(confirmation)).rejects.toThrow();await expect(desktop.readAssistantProbeStatusNative(f.id)).rejects.toThrow();
    await expect(Bindings.PreviewAssistantProbeNative()).rejects.toThrow();await expect(Bindings.ConfirmAssistantProbeNative(confirmation)).rejects.toThrow();await expect(Bindings.ReadAssistantProbeStatusNative(f.id)).rejects.toThrow();
    for(const fn of Object.values(fake))expect(fn).not.toHaveBeenCalled();
    expect(raw.PreviewAssistantProbeNative).not.toHaveBeenCalled();expect(raw.ConfirmAssistantProbeNative).not.toHaveBeenCalled();expect(raw.ReadAssistantProbeStatusNative).not.toHaveBeenCalled();expectNoOrdinaryActions();
  });
  it("未知确认不自动重派，reserved intents不被推断为发送，缓存函数逐次核验宿主",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop,DesktopError}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const cached=Bindings.ConfirmAssistantProbeNative;
    raw.ConfirmAssistantProbeNative.mockRejectedValueOnce({code:"conflict",message:"确认未核对"});
    await expect(desktop.confirmAssistantProbeNative(confirmation)).rejects.toBeInstanceOf(DesktopError);
    expect(raw.ConfirmAssistantProbeNative).toHaveBeenCalledTimes(1);
    expect(raw.PreviewAssistantProbeNative).not.toHaveBeenCalled();expect(raw.ReadAssistantProbeStatusNative).not.toHaveBeenCalled();
    const unknown:AssistantProbeReceipt={probe_id:f.id,preview_digest:f.digest,state:"unconfirmed",reserved_legs:1};
    raw.ReadAssistantProbeStatusNative.mockResolvedValueOnce(unknown);
    expect(await desktop.readAssistantProbeStatusNative(f.id)).toEqual(unknown);
    expect(raw.ConfirmAssistantProbeNative).toHaveBeenCalledTimes(1);expectNoOrdinaryActions();
    delete win.__YIFOLD_HOST__;await expect(cached(confirmation)).rejects.toThrow();expect(raw.ConfirmAssistantProbeNative).toHaveBeenCalledTimes(1);
  });
});
