import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { DiscoverySendPlan, NativeDiscoverySendPlanRequest } from "../desktop/types";

const f=vi.hoisted(()=>{
  const item=(s:string)=>"item_123456789_"+s.repeat(22);
  return {mandate:"mandate_123456789_"+"a".repeat(22),intent:item("b"),signal:item("c"),constraint:item("d"),caseID:item("e"),counter:item("f"),
    study:"study_"+"1".repeat(64),input:"sha256:"+"1".repeat(64),review:"sha256:"+"2".repeat(64),plan:"sha256:"+"3".repeat(64),endpoint:"sha256:"+"4".repeat(64)};
});
const raw=vi.hoisted(()=>{
  const blocked:DiscoverySendPlan={
    id:f.study,mandate_id:f.mandate,revision:3,decision_version:2,input_digest:f.input,review_digest:f.review,
    status:"blocked",reason:"missing_connector",connector_configured:false,credential_status:"not_checked",stages:[],total_max_cost_usd:0,
  };
  return {
    Health:vi.fn(async()=>({ok:true})),
    ReviewSelectedDiscoverySendPlanNative:vi.fn(async(_q:NativeDiscoverySendPlanRequest):Promise<DiscoverySendPlan>=>blocked),
    StartRun:vi.fn(), ProbeProvider:vi.fn(), ConfirmProviderAdmission:vi.fn(),
  };
});
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);

type Globals={_wails?:unknown,wails?:unknown,__YIFOLD_HOST__?:string,__YIFOLD_BRIDGE__?:unknown,__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
function clearGlobals(){
  delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({},"","/");
}
const request:NativeDiscoverySendPlanRequest={
  id:f.mandate,revision:3,intent_id:f.intent,signal_id:f.signal,constraint_id:f.constraint,decision_version:2,
  trial:"week_1",case_id:f.caseID,counterexample_id:f.counter,input_digest:f.input,review_digest:f.review,
};
function expectNoRun() {
  expect(raw.StartRun).not.toHaveBeenCalled();expect(raw.ProbeProvider).not.toHaveBeenCalled();expect(raw.ConfirmProviderAdmission).not.toHaveBeenCalled();
}

describe("原生只读模型发送计划",()=>{
  beforeEach(()=>{vi.resetModules();vi.clearAllMocks();clearGlobals()});
  afterEach(clearGlobals);
  it("缺配置明确阻断，没有发送摘要、不替代模型或探测",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    const view=await desktop.reviewSelectedDiscoverySendPlanNative(request);
    expect(view.status).toBe("blocked");expect(view.reason).toBe("missing_connector");expect(view.connector_configured).toBe(false);
    expect(view.credential_status).toBe("not_checked");expect(view.plan_review_digest).toBeUndefined();
    expect(raw.ReviewSelectedDiscoverySendPlanNative).toHaveBeenCalledWith(request);
    expect(raw.ReviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(1);expectNoRun();
  });
  it("实际两角色预算/独立摘要原样返回，即使reviewable也不调用模型",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    const view:DiscoverySendPlan={
      id:f.study,mandate_id:f.mandate,revision:3,decision_version:2,input_digest:f.input,review_digest:f.review,status:"reviewable",
      connector_configured:true,provider_id:"custom",model:"synthetic-model",protocol:"openai-chat-completions",
      endpoint_origin:"https://example.org:443",endpoint_digest:f.endpoint,credential_status:"not_checked",admission_mode:"required",admission_state:"admitted",
      stages:[{role_id:"discovery-planner",max_turns:1,input_token_budget:5000,output_token_budget:4000,generation_max_output_tokens:1024,
        effective_output_cap:1024,max_wall_time:"30s",max_cost_usd:0,tools:0},
        {role_id:"discovery-reviewer",max_turns:1,input_token_budget:5000,output_token_budget:4000,generation_max_output_tokens:1024,
          effective_output_cap:1024,max_wall_time:"30s",max_cost_usd:0,tools:0}],
      total_input_token_budget:10000,total_output_token_budget:8000,total_effective_output_cap:2048,
      outer_max_wall_time:"60s",total_max_cost_usd:0,plan_review_digest:f.plan,
    };
    raw.ReviewSelectedDiscoverySendPlanNative.mockResolvedValueOnce(view);
    const result=await desktop.reviewSelectedDiscoverySendPlanNative(request);
    expect(result).toEqual(view);expect(result.plan_review_digest).not.toBe(result.input_digest);expect(result.plan_review_digest).not.toBe(result.review_digest);
    expect(result.total_max_cost_usd).toBe(0);expect(result).not.toHaveProperty("confirm_digest");expectNoRun();
    expect(raw.ReviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(1);
    const notAdmitted: DiscoverySendPlan = {...view,status:"blocked",reason:"admission_required",admission_mode:"optional",admission_state:"missing",plan_review_digest:undefined};
    raw.ReviewSelectedDiscoverySendPlanNative.mockResolvedValueOnce(notAdmitted);
    expect(await desktop.reviewSelectedDiscoverySendPlanNative(request)).toEqual(notAdmitted);
    expect(raw.ReviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(2);
    expectNoRun();
  });
  it("拒绝缺失/错误选择、摘要、试验名及任何配置、密钥、发送字段",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const invalid:unknown[]=[{...request,id:"../other"},{...request,revision:0},{...request,decision_version:0},{...request,decision_version:undefined},
      {...request,revision:Number.MAX_SAFE_INTEGER+1},{...request,constraint_id:undefined},{...request,case_id:f.intent},{...request,counterexample_id:f.caseID},
      {...request,trial:"坏名字"},{...request,trial:"week\n"},{...request,input_digest:undefined},{...request,review_digest:undefined},
      {...request,input_digest:"sha256:bad"},{...request,review_digest:f.review+"\n"},{...request,provider:"other"},{...request,model:"other"},
      {...request,config:"/other"},{...request,path:"/other"},{...request,workspace:"/other"},{...request,state_dir:"/other"},
      {...request,role:"other"},{...request,api_key:"synthetic-key"},{...request,allow:"memory"},{...request,confirm:f.review},
      {...request,confirm_digest:f.review},{...request,plan_review_digest:f.plan},{...request,send:true}];
    for(const q of invalid){
      await expect(desktop.reviewSelectedDiscoverySendPlanNative(q as NativeDiscoverySendPlanRequest)).rejects.toThrow();
      await expect(Bindings.ReviewSelectedDiscoverySendPlanNative(q as NativeDiscoverySendPlanRequest)).rejects.toThrow();
    }
    const getter=vi.fn(()=>f.review);const withGetter={...request};Object.defineProperty(withGetter,"review_digest",{enumerable:true,get:getter});
    await expect(Bindings.ReviewSelectedDiscoverySendPlanNative(withGetter)).rejects.toThrow();expect(getter).not.toHaveBeenCalled();
    await expect(Bindings.ReviewSelectedDiscoverySendPlanNative(Object.assign(Object.create({provider:"other"}),request))).rejects.toThrow();
    expect(raw.ReviewSelectedDiscoverySendPlanNative).not.toHaveBeenCalled();expectNoRun();
    await Bindings.ReviewSelectedDiscoverySendPlanNative(Object.assign(Object.create(null),request));
    expect(raw.ReviewSelectedDiscoverySendPlanNative).toHaveBeenCalledWith(request);
  });
  it.each(["http","demo"] as const)("%s 客户端和直接绑定不读取用户模型计划",async(mode)=>{
    const fake={ReviewSelectedDiscoverySendPlanNative:vi.fn()};
    if(mode==="demo")win.__YIFOLD_BRIDGE__=fake;
    const {desktop}=await import("../desktop/client");const {Bindings,bridgeMode}=await import("../desktop/wails-api");
    expect(bridgeMode()).toBe(mode);
    await expect(desktop.reviewSelectedDiscoverySendPlanNative(request)).rejects.toThrow();
    await expect(Bindings.ReviewSelectedDiscoverySendPlanNative(request)).rejects.toThrow();
    expect(fake.ReviewSelectedDiscoverySendPlanNative).not.toHaveBeenCalled();expect(raw.ReviewSelectedDiscoverySendPlanNative).not.toHaveBeenCalled();expectNoRun();
  });
  it("配置或资料变化不自动重试，缓存函数逐次检查原生宿主",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop,DesktopError}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const cached=Bindings.ReviewSelectedDiscoverySendPlanNative;
    raw.ReviewSelectedDiscoverySendPlanNative.mockRejectedValueOnce({code:"conflict",message:"选材已变化"});
    await expect(desktop.reviewSelectedDiscoverySendPlanNative(request)).rejects.toBeInstanceOf(DesktopError);
    expect(raw.ReviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(1);expectNoRun();
    delete win.__YIFOLD_HOST__;await expect(cached(request)).rejects.toThrow();
    expect(raw.ReviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(1);expectNoRun();
  });
});
