import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AssistantAdmissionPreview, AssistantAdmissionView, NativeAssistantAdmissionConfirmRequest } from "../desktop/types";

const f=vi.hoisted(()=>({id:"probe_"+"a".repeat(32),other:"probe_"+"b".repeat(32),
  probe:"sha256:"+"1".repeat(64),review:"sha256:"+"2".repeat(64),evidence:"sha256:"+"3".repeat(64),
  decision:"sha256:"+"4".repeat(64),head:"sha256:"+"5".repeat(64),endpoint:"sha256:"+"6".repeat(64)}));
const raw=vi.hoisted(()=>({
  Health:vi.fn(async()=>({ok:true})),
  PreviewAssistantAdmissionNative:vi.fn(async(id:string):Promise<AssistantAdmissionPreview>=>({
    probe_id:id,status:"reviewable",probe_preview_digest:f.probe,evidence_fingerprint:f.evidence,
    provider_id:"custom",model:"synthetic",protocol:"anthropic-messages",endpoint_origin:"https://example.org",
    endpoint_identity:f.endpoint,admission_mode:"required",current_decision:"none",review_digest:f.review,
  })),
  ConfirmAssistantAdmissionNative:vi.fn(async(q:NativeAssistantAdmissionConfirmRequest):Promise<AssistantAdmissionView>=>{
    if(q.review_digest!==f.review)throw new Error("stale admission review");
    return {probe_id:q.probe_id,review_digest:q.review_digest,state:"admitted",decision_fingerprint:f.decision,
      head_fingerprint:f.decision,head_decision:"admitted"};
  }),
  ReadAssistantAdmissionStatusNative:vi.fn(async(id:string):Promise<AssistantAdmissionView>=>({probe_id:id,state:"not_applied",head_decision:"none"})),
  PreviewAssistantProbeNative:vi.fn(),ConfirmAssistantProbeNative:vi.fn(),ReadAssistantProbeStatusNative:vi.fn(),
  ProbeProvider:vi.fn(),ConfirmProviderAdmission:vi.fn(),StartRun:vi.fn(),
}));
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);

type Globals={_wails?:unknown,wails?:unknown,__YIFOLD_HOST__?:string,__YIFOLD_BRIDGE__?:unknown,__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
function clearGlobals(){
  delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({},"","/");
}
const q:NativeAssistantAdmissionConfirmRequest={probe_id:f.id,review_digest:f.review};
function expectNoOtherActions(){
  for(const method of [raw.PreviewAssistantProbeNative,raw.ConfirmAssistantProbeNative,raw.ReadAssistantProbeStatusNative,raw.ProbeProvider,raw.ConfirmProviderAdmission,raw.StartRun])expect(method).not.toHaveBeenCalled();
}
describe("原生助手明确选择原探测的独立准入",()=>{
  beforeEach(()=>{vi.resetModules();vi.clearAllMocks();clearGlobals()});
  afterEach(clearGlobals);
  it("只预览明确编号，独立准入摘要与探测摘要分离；不隐式确认",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    expect(desktop.nativeAssistantAdmissionAvailable()).toBe(true);
    const preview=await desktop.previewAssistantAdmissionNative(f.id);
    expect(raw.PreviewAssistantAdmissionNative).toHaveBeenCalledWith(f.id);
    expect(preview.probe_id).toBe(f.id);expect(preview.review_digest).toBe(f.review);
    expect(preview.probe_preview_digest).toBe(f.probe);expect(preview.review_digest).not.toBe(preview.probe_preview_digest);
    expect(raw.ConfirmAssistantAdmissionNative).not.toHaveBeenCalled();expect(raw.ReadAssistantAdmissionStatusNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
  it("只确认新审核摘要，原决定冷读只查指定编号；历史不触发探测或执行",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    const result=await desktop.confirmAssistantAdmissionNative(q);
    expect(result.state).toBe("admitted");expect(result.decision_fingerprint).toBe(f.decision);
    expect(raw.ConfirmAssistantAdmissionNative).toHaveBeenCalledWith(q);
    expect(raw.PreviewAssistantAdmissionNative).not.toHaveBeenCalled();expect(raw.ReadAssistantAdmissionStatusNative).not.toHaveBeenCalled();
    const historical:AssistantAdmissionView={probe_id:f.id,review_digest:f.review,state:"superseded",
      decision_fingerprint:f.decision,head_fingerprint:f.head,head_decision:"rejected"};
    raw.ReadAssistantAdmissionStatusNative.mockResolvedValueOnce(historical);
    expect(await desktop.readAssistantAdmissionStatusNative(f.id)).toEqual(historical);
    expect(await desktop.readAssistantAdmissionStatusNative(f.other)).toEqual({probe_id:f.other,state:"not_applied",head_decision:"none"});
    expect(raw.ReadAssistantAdmissionStatusNative).toHaveBeenNthCalledWith(1,f.id);
    expect(raw.ReadAssistantAdmissionStatusNative).toHaveBeenNthCalledWith(2,f.other);
    expect(raw.ConfirmAssistantAdmissionNative).toHaveBeenCalledTimes(1);expectNoOtherActions();
  });
  it("旧探测摘要、旧审阅、并发未知不升级也不自动续，冷读保留原编号",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop,DesktopError}=await import("../desktop/client");
    await expect(desktop.confirmAssistantAdmissionNative({...q,review_digest:f.probe})).rejects.toBeInstanceOf(DesktopError);
    expect(raw.ConfirmAssistantAdmissionNative).toHaveBeenCalledWith({...q,review_digest:f.probe});
    raw.ConfirmAssistantAdmissionNative.mockRejectedValueOnce({code:"conflict",message:"chain changed"});
    await expect(desktop.confirmAssistantAdmissionNative(q)).rejects.toBeInstanceOf(DesktopError);
    expect(raw.ConfirmAssistantAdmissionNative).toHaveBeenCalledTimes(2);
    expect(raw.PreviewAssistantAdmissionNative).not.toHaveBeenCalled();expect(raw.ReadAssistantAdmissionStatusNative).not.toHaveBeenCalled();
    const unknown:AssistantAdmissionView={probe_id:f.id,review_digest:f.review,state:"unconfirmed"};
    raw.ReadAssistantAdmissionStatusNative.mockResolvedValueOnce(unknown);
    expect(await desktop.readAssistantAdmissionStatusNative(f.id)).toEqual(unknown);
    expect(raw.ConfirmAssistantAdmissionNative).toHaveBeenCalledTimes(2);expectNoOtherActions();
  });
  it("拒绝任意证据、链头、配置、路径、角色、原因、访问器和额外实参",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const direct=Bindings.PreviewAssistantAdmissionNative as (...args:unknown[])=>Promise<AssistantAdmissionPreview>;
    const client=desktop.previewAssistantAdmissionNative as (...args:unknown[])=>Promise<AssistantAdmissionPreview>;
    await expect(direct()).rejects.toThrow();await expect(direct(f.id,{provider:"other"})).rejects.toThrow();
    await expect(client()).rejects.toThrow();await expect(client(f.id,{provider:"other"})).rejects.toThrow();
    for(const id of ["",f.id+"\n",f.id.toUpperCase(),"probe_bad","../other"]){
      await expect(desktop.previewAssistantAdmissionNative(id)).rejects.toThrow();
      await expect(Bindings.ReadAssistantAdmissionStatusNative(id)).rejects.toThrow();
    }
    const clientStatus=desktop.readAssistantAdmissionStatusNative as (...args:unknown[])=>Promise<AssistantAdmissionView>;
    await expect(clientStatus(f.id,"other")).rejects.toThrow();
    const clientConfirm=desktop.confirmAssistantAdmissionNative as (...args:unknown[])=>Promise<AssistantAdmissionView>;
    await expect(clientConfirm(q,"other")).rejects.toThrow();
    const invalid:unknown[]=[null,{probe_id:f.id},{...q,probe_id:"other"},{...q,review_digest:undefined},{...q,review_digest:f.review+"\n"},{...q,review_digest:"sha256:bad"},
      ...["evidence_fingerprint","head_fingerprint","supersedes","decision_fingerprint","preview_digest","probe_preview_digest","config","workspace","state_dir","path","role","reason","provider_id","model","protocol","credential","api_key","prompt","allow"].map(k=>({...q,[k]:f.evidence}))];
    for(const request of invalid){
      await expect(desktop.confirmAssistantAdmissionNative(request as NativeAssistantAdmissionConfirmRequest)).rejects.toThrow();
      await expect(Bindings.ConfirmAssistantAdmissionNative(request as NativeAssistantAdmissionConfirmRequest)).rejects.toThrow();
    }
    const getter=vi.fn(()=>f.review);const accessor={...q};Object.defineProperty(accessor,"review_digest",{enumerable:true,get:getter});
    await expect(Bindings.ConfirmAssistantAdmissionNative(accessor)).rejects.toThrow();expect(getter).not.toHaveBeenCalled();
    await expect(Bindings.ConfirmAssistantAdmissionNative(Object.assign(Object.create({head_fingerprint:f.head}),q))).rejects.toThrow();
    const nonenum={...q};Object.defineProperty(nonenum,"review_digest",{enumerable:false,value:f.review});await expect(Bindings.ConfirmAssistantAdmissionNative(nonenum)).rejects.toThrow();
    await expect(Bindings.ConfirmAssistantAdmissionNative({...q,[Symbol()]:f.evidence})).rejects.toThrow();
    expect(raw.PreviewAssistantAdmissionNative).not.toHaveBeenCalled();expect(raw.ConfirmAssistantAdmissionNative).not.toHaveBeenCalled();expect(raw.ReadAssistantAdmissionStatusNative).not.toHaveBeenCalled();expectNoOtherActions();
    await Bindings.ConfirmAssistantAdmissionNative(Object.assign(Object.create(null),q));
    expect(raw.ConfirmAssistantAdmissionNative).toHaveBeenCalledWith(q);expectNoOtherActions();
  });
  it.each(["http","demo"] as const)("%s 客户端和底层绑定均禁止准入操作",async(mode)=>{
    const fake={PreviewAssistantAdmissionNative:vi.fn(),ConfirmAssistantAdmissionNative:vi.fn(),ReadAssistantAdmissionStatusNative:vi.fn()};
    if(mode==="demo")win.__YIFOLD_BRIDGE__=fake;
    const {desktop}=await import("../desktop/client");const {Bindings,bridgeMode}=await import("../desktop/wails-api");
    expect(bridgeMode()).toBe(mode);expect(desktop.nativeAssistantAdmissionAvailable()).toBe(false);
    await expect(desktop.previewAssistantAdmissionNative(f.id)).rejects.toThrow();await expect(desktop.confirmAssistantAdmissionNative(q)).rejects.toThrow();await expect(desktop.readAssistantAdmissionStatusNative(f.id)).rejects.toThrow();
    await expect(Bindings.PreviewAssistantAdmissionNative(f.id)).rejects.toThrow();await expect(Bindings.ConfirmAssistantAdmissionNative(q)).rejects.toThrow();await expect(Bindings.ReadAssistantAdmissionStatusNative(f.id)).rejects.toThrow();
    for(const method of Object.values(fake))expect(method).not.toHaveBeenCalled();
    expect(raw.PreviewAssistantAdmissionNative).not.toHaveBeenCalled();expect(raw.ConfirmAssistantAdmissionNative).not.toHaveBeenCalled();expect(raw.ReadAssistantAdmissionStatusNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
  it("缓存函数也每次复核宿主能力，不落到HTTP或演示",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {Bindings}=await import("../desktop/wails-api");
    const preview=Bindings.PreviewAssistantAdmissionNative,confirm=Bindings.ConfirmAssistantAdmissionNative,status=Bindings.ReadAssistantAdmissionStatusNative;
    expect((await preview(f.id)).review_digest).toBe(f.review);
    delete win.__YIFOLD_HOST__;
    await expect(preview(f.id)).rejects.toThrow();await expect(confirm(q)).rejects.toThrow();await expect(status(f.id)).rejects.toThrow();
    expect(raw.PreviewAssistantAdmissionNative).toHaveBeenCalledTimes(1);expect(raw.ConfirmAssistantAdmissionNative).not.toHaveBeenCalled();expect(raw.ReadAssistantAdmissionStatusNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
});
