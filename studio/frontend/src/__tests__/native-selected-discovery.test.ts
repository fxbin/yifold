import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type {
  DiscoveryEvidenceChoices, DiscoveryOfflinePreview,
  NativeDiscoverySelectionChoicesRequest, NativeSelectedDiscoveryPreviewRequest,
} from "../desktop/types";

const f=vi.hoisted(()=>{
  const item=(s:string)=>"item_123456789_"+s.repeat(22);
  return {id:"mandate_123456789_"+"a".repeat(22),intent:item("b"),signal:item("c"),constraint:item("d"),a:item("e"),b:item("f"),counter:item("g"),
    study:"study_"+"1".repeat(64),input:"sha256:"+"1".repeat(64),review:"sha256:"+"2".repeat(64),until:"2030-01-01T01:00:00Z"};
});
const raw=vi.hoisted(()=>{
  const summary=(id:string,text:string)=>({id,text,created_at:"2030-01-01T00:00:00Z",expires_at:f.until});
  return {
    Health:vi.fn(async()=>({ok:true})),
    ReadSelectedDiscoveryChoicesNative:vi.fn(async(q:NativeDiscoverySelectionChoicesRequest):Promise<DiscoveryEvidenceChoices>=>({
      ...q,until:f.until,cases:[{...summary(f.a,"合成较新案例"),truncated:true},summary(f.b,"明确选择的纸卡案例")],counterexamples:[summary(f.counter,"使用不代表购买")],
    })),
    PreviewSelectedDiscoveryNative:vi.fn(async(q:NativeSelectedDiscoveryPreviewRequest):Promise<DiscoveryOfflinePreview>=>({
      id:f.study,mandate_id:q.id,revision:q.revision,decision_version:q.decision_version,
      input:{trial:q.trial,evidence:[
        {id:q.intent_id,kind:"intent",text:"探索纸卡需求"}, {id:q.constraint_id,kind:"constraint",text:"只用免费模拟"},
        {id:q.case_id,kind:"case",text:"明确选择的纸卡案例"}, {id:q.signal_id,kind:"signal",text:"报名变化"},
        {id:q.counterexample_id,kind:"counterexample",text:"使用不代表购买"},
      ].map(x=>({...x,recorded_at:"2030-01-01T00:00:00Z"}))},
      input_digest:f.input,review_digest:f.review,
    })),
  };
});
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown,wails?:unknown,__YIFOLD_HOST__?:string,__YIFOLD_BRIDGE__?:unknown,__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
function clearGlobals(){
  delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({},"","/");
}
const choices:NativeDiscoverySelectionChoicesRequest={id:f.id,revision:3,intent_id:f.intent,signal_id:f.signal,constraint_id:f.constraint,decision_version:2};
const picked:NativeSelectedDiscoveryPreviewRequest={...choices,trial:"week_1",case_id:f.b,counterexample_id:f.counter};

describe("原生五类明确证据只读预览",()=>{
  beforeEach(()=>{vi.resetModules();vi.clearAllMocks();clearGlobals()});
  afterEach(clearGlobals);
  it("只列所绑定决定候选，不自动选择较新材料；明确五条后才离线预览",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    const c=await desktop.readSelectedDiscoveryChoicesNative(choices);
    expect(c.cases.map(x=>x.id)).toEqual([f.a,f.b]);
    expect(c.cases[0].truncated).toBe(true);
    expect(raw.ReadSelectedDiscoveryChoicesNative).toHaveBeenCalledWith(choices);
    expect(raw.PreviewSelectedDiscoveryNative).not.toHaveBeenCalled();
    const p=await desktop.previewSelectedDiscoveryNative(picked);
    expect(raw.PreviewSelectedDiscoveryNative).toHaveBeenCalledWith(picked);
    expect(p.input.evidence.map(x=>x.id)).toEqual([f.intent,f.constraint,f.b,f.signal,f.counter]);
    expect(p.input_digest).toBe(f.input);expect(p.review_digest).toBe(f.review);
    expect(p).not.toHaveProperty("confirm_digest");
    expect(raw.ReadSelectedDiscoveryChoicesNative).toHaveBeenCalledTimes(1);
    expect(raw.PreviewSelectedDiscoveryNative).toHaveBeenCalledTimes(1);
  });
  it("明确委托、三个不同角色记录和正整数版本均必需，不转交额外字段/访问器",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const invalid:unknown[]=[{...choices,id:"../other"},{...choices,id:f.id+"\n"},{...choices,revision:0},{...choices,revision:1.5},
      {...choices,decision_version:0},{...choices,decision_version:undefined},{...choices,decision_version:Number.MAX_SAFE_INTEGER+1},
      {...choices,constraint_id:undefined},{...choices,constraint_id:""},{...choices,intent_id:f.signal},{...choices,signal_id:"item_bad"},
      {...choices,role:"other"},{...choices,state_dir:"/other"},{...choices,provider:"other"},{...choices,model:"other"},{...choices,allow:"memory"}];
    for(const q of invalid){
      await expect(desktop.readSelectedDiscoveryChoicesNative(q as NativeDiscoverySelectionChoicesRequest)).rejects.toThrow();
      await expect(Bindings.ReadSelectedDiscoveryChoicesNative(q as NativeDiscoverySelectionChoicesRequest)).rejects.toThrow();
    }
    const access=vi.fn(()=>choices.constraint_id);const accessor={...choices};Object.defineProperty(accessor,"constraint_id",{enumerable:true,get:access});
    await expect(Bindings.ReadSelectedDiscoveryChoicesNative(accessor)).rejects.toThrow();expect(access).not.toHaveBeenCalled();
    await expect(Bindings.ReadSelectedDiscoveryChoicesNative(Object.assign(Object.create({state_dir:"/other"}),choices))).rejects.toThrow();
    expect(raw.ReadSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();
    expect(raw.PreviewSelectedDiscoveryNative).not.toHaveBeenCalled();
    await Bindings.ReadSelectedDiscoveryChoicesNative(Object.assign(Object.create(null),choices));
    expect(raw.ReadSelectedDiscoveryChoicesNative).toHaveBeenCalledWith(choices);
  });
  it("五条必须不同，试验名确切，预览不接收允许模型或运行的参数",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const invalid:unknown[]=[{...picked,trial:""},{...picked,trial:"中文"},{...picked,trial:"week 1"},{...picked,trial:"week\n"},{...picked,trial:"x".repeat(49)},
      {...picked,case_id:undefined},{...picked,case_id:f.intent},{...picked,counterexample_id:f.b},{...picked,counterexample_id:f.signal},
      {...picked,confirm:f.review},{...picked,confirm_digest:f.review},{...picked,review_digest:f.review},{...picked,input_digest:f.input},{...picked,allow:"memory"},{...picked,workspace:"/other"}, {...picked,provider:"other"},{...picked,model:"other"}];
    for(const q of invalid){
      await expect(desktop.previewSelectedDiscoveryNative(q as NativeSelectedDiscoveryPreviewRequest)).rejects.toThrow();
      await expect(Bindings.PreviewSelectedDiscoveryNative(q as NativeSelectedDiscoveryPreviewRequest)).rejects.toThrow();
    }
    expect(raw.ReadSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();
    expect(raw.PreviewSelectedDiscoveryNative).not.toHaveBeenCalled();
  });
  it.each(["http","demo"] as const)("%s 禁止真实或演示选材和预览",async(mode)=>{
    const fake={ReadSelectedDiscoveryChoicesNative:vi.fn(),PreviewSelectedDiscoveryNative:vi.fn()};
    if(mode==="demo")win.__YIFOLD_BRIDGE__=fake;
    const {desktop}=await import("../desktop/client");const {Bindings,bridgeMode}=await import("../desktop/wails-api");
    expect(bridgeMode()).toBe(mode);
    await expect(desktop.readSelectedDiscoveryChoicesNative(choices)).rejects.toThrow();
    await expect(desktop.previewSelectedDiscoveryNative(picked)).rejects.toThrow();
    await expect(Bindings.ReadSelectedDiscoveryChoicesNative(choices)).rejects.toThrow();
    await expect(Bindings.PreviewSelectedDiscoveryNative(picked)).rejects.toThrow();
    for(const fn of Object.values(fake))expect(fn).not.toHaveBeenCalled();
    expect(raw.ReadSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();
    expect(raw.PreviewSelectedDiscoveryNative).not.toHaveBeenCalled();
  });
  it("后端决定失效不自动改选或重试，旧绑定逐次检查原生宿主",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop,DesktopError}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const cached=Bindings.PreviewSelectedDiscoveryNative;
    raw.PreviewSelectedDiscoveryNative.mockRejectedValueOnce({code:"conflict",message:"明确选择已失效"});
    await expect(desktop.previewSelectedDiscoveryNative(picked)).rejects.toBeInstanceOf(DesktopError);
    expect(raw.PreviewSelectedDiscoveryNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();
    delete win.__YIFOLD_HOST__;await expect(cached(picked)).rejects.toThrow();
    expect(raw.PreviewSelectedDiscoveryNative).toHaveBeenCalledTimes(1);
  });
});
