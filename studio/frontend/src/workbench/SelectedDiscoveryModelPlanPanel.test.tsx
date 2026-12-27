import { afterEach,beforeEach,describe,expect,it,vi } from "vitest";
import { act,fireEvent,render,screen } from "@testing-library/react";
import type { ComponentProps } from "react";
import { desktop } from "../desktop/client";
import type { DiscoveryOfflinePreview,DiscoverySendPlan,NativeSelectedDiscoveryPreviewRequest } from "../desktop/types";
import SelectedDiscoveryModelPlanPanel from "./SelectedDiscoveryModelPlanPanel";
vi.mock("../desktop/client",()=>({desktop:{reviewSelectedDiscoverySendPlanNative:vi.fn()}}));
const hash=(c:string)=>"sha256:"+c.repeat(64),id="mandate_1_"+"a".repeat(22),item=(c:string)=>"item_1_"+c.repeat(22);
const request:NativeSelectedDiscoveryPreviewRequest={id,revision:7,decision_version:3,intent_id:item("a"),constraint_id:item("b"),case_id:item("c"),signal_id:item("d"),counterexample_id:item("e"),trial:"pilot-paper"};
function preview(q=request):DiscoveryOfflinePreview {return {id:"study_"+hash("a").slice(7),mandate_id:q.id,revision:q.revision,decision_version:q.decision_version,input_digest:hash("a"),review_digest:hash("b"),input:{trial:q.trial,evidence:[q.intent_id,q.constraint_id,q.case_id,q.signal_id,q.counterexample_id].map((id,i)=>({id,kind:["intent","constraint","case","signal","counterexample"][i],text:"合成记录",recorded_at:"2026-01-01T00:00:00Z"}))}};}
const identity=()=>({id:preview().id,mandate_id:id,revision:request.revision,decision_version:request.decision_version,input_digest:preview().input_digest,review_digest:preview().review_digest});
const connection={provider_id:"synthetic-provider",model:"synthetic-test",protocol:"anthropic-messages",endpoint_origin:"https://provider.test",endpoint_digest:hash("c")};
function ready():DiscoverySendPlan {return {...identity(),status:"reviewable",connector_configured:true,...connection,credential_status:"not_checked",admission_mode:"required",admission_state:"admitted",stages:["discovery-planner","discovery-reviewer"].map(role_id=>({role_id,max_turns:1,input_token_budget:24000,output_token_budget:4000,generation_max_output_tokens:1500,effective_output_cap:1500,max_wall_time:"5m0s",max_cost_usd:0,tools:0})),total_input_token_budget:48000,total_output_token_budget:8000,total_effective_output_cap:3000,outer_max_wall_time:"10m0s",total_max_cost_usd:0,plan_review_digest:hash("d")};}
function blocked(reason:DiscoverySendPlan["reason"]="missing_connector"):DiscoverySendPlan {return {...identity(),status:"blocked",reason,connector_configured:false,credential_status:"not_checked",stages:[],total_max_cost_usd:0};}
function denied(state:DiscoverySendPlan["admission_state"]="missing"):DiscoverySendPlan {return {...ready(),status:"blocked",reason:state==="invalid"?"admission_invalid":"admission_required",admission_state:state,plan_review_digest:undefined};}
const expected={...request,input_digest:preview().input_digest,review_digest:preview().review_digest};
function panel(overrides:Partial<ComponentProps<typeof SelectedDiscoveryModelPlanPanel>>={}) {const props={request,preview:preview(),validUntil:new Date(Date.now()+60_000).toISOString(),...overrides};return {...render(<SelectedDiscoveryModelPlanPanel {...props}/>),props};}
function button(){return screen.getByRole("button",{name:"核对模型发送计划（本机只读）"});}
function read(){fireEvent.click(button());}
beforeEach(()=>{vi.resetAllMocks();vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockImplementation(async()=>ready());});afterEach(()=>vi.useRealTimers());

describe("静态模型发送计划核对",()=>{
  it("只有明确手点本机核对，无自动探测/发送，安全目标和实际两阶段预算",async()=>{
    panel();expect(desktop.reviewSelectedDiscoverySendPlanNative).not.toHaveBeenCalled();expect(screen.queryByText("本机模型发送计划")).toBeNull();read();expect(await screen.findByText("本机模型发送计划")).toBeVisible();
    expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(1);expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledWith(expected);
    expect(screen.getByText("synthetic-provider")).toBeVisible();expect(screen.getByText("synthetic-test")).toBeVisible();expect(screen.getByText("anthropic-messages")).toBeVisible();
    expect(screen.getByText("https://provider.test",{exact:false})).toBeVisible();expect(screen.queryByRole("link")).toBeNull();expect(screen.getByText(/凭据状态：未检查/)).toBeVisible();
    expect(screen.getByText(/在档准入有效/)).toBeVisible();expect(screen.getByText(/discovery-planner · 1 轮 · 0 工具/)).toBeVisible();expect(screen.getByText(/discovery-reviewer · 1 轮 · 0 工具/)).toBeVisible();
    expect(screen.getAllByText("24000 / 4000")).toHaveLength(2);expect(screen.getAllByText("1500 Token")).toHaveLength(2);expect(screen.getByText("48000 / 8000")).toBeVisible();expect(screen.getByText("3000 Token")).toBeVisible();expect(screen.getAllByText(/未设置美元上限（不代表免费）/)).toHaveLength(3);
    expect(screen.getByText(hash("d"))).toBeVisible();expect(screen.getByText(/不代表模型可用或已获发送授权/)).toBeVisible();expect(screen.getByText(/预算是上限，不是实际用量/)).toBeVisible();expect(screen.getAllByRole("button")).toEqual([button()]);expect(Object.keys(desktop)).toEqual(["reviewSelectedDiscoverySendPlanNative"]);
  });
  it("缺配置或无效预算明确阻断、无计划摘要",async()=>{
    panel();vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockResolvedValueOnce(blocked());read();expect(await screen.findByText("没有用户级模型连接配置")).toBeVisible();expect(screen.queryByText(hash("d"))).toBeNull();expect(screen.queryByText("synthetic-test")).toBeNull();
    vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockResolvedValueOnce(blocked("invalid_connector"));read();expect(await screen.findByText(/用户级连接配置不可核对/)).toBeVisible();
    vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockResolvedValueOnce({...blocked("invalid_budget"),connector_configured:true,...connection});read();expect(await screen.findByText("两阶段预算无效")).toBeVisible();expect(screen.getByText("synthetic-test")).toBeVisible();expect(screen.queryByText(/累计有效输出上限/)).toBeNull();expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(3);
  });
  it("缺/拒绝/无效准入均只显示真实静态预算、没有核对摘要",async()=>{
    panel();for(const [state,label] of [["missing","没有匹配准入记录"],["rejected","在档准入为拒绝"],["invalid","准入记录无效"]] as const){vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockResolvedValueOnce(denied(state));read();expect(await screen.findByText(new RegExp(label))).toBeVisible();expect(screen.getByText("3000 Token")).toBeVisible();expect(screen.queryByText(hash("d"))).toBeNull();}expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(3);
  });
  it("明确美元预算及未设置单独生成参数时，以真实受限上限展示",async()=>{
    const r=ready();r.stages=r.stages.map(s=>({...s,generation_max_output_tokens:undefined,effective_output_cap:4000,max_cost_usd:0.5}));r.total_effective_output_cap=8000;r.total_max_cost_usd=1;vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockResolvedValueOnce(r);panel();read();expect(await screen.findByText("1 USD")).toBeVisible();expect(screen.getAllByText("0.5 USD")).toHaveLength(2);expect(screen.getByText("8000 Token")).toBeVisible();expect(screen.getAllByText("未单独设置")).toHaveLength(2);
  });
  it("跨scope、坏摘要、危险目标、不一致阶段或矛盾准入拒绝展示",async()=>{
    panel();const patchStage=(patch:Partial<DiscoverySendPlan["stages"][number]>)=>{const p=ready();p.stages[0]={...p.stages[0],...patch};return p;};
    const bad=[{...ready(),revision:99},{...ready(),decision_version:4},{...ready(),review_digest:hash("f")},{...ready(),plan_review_digest:hash("a")},{...ready(),protocol:"untrusted"},{...ready(),endpoint_origin:"https://secret:password@provider.test"},{...ready(),endpoint_origin:"https://provider.test/v1?key=secret"},{...ready(),model:"bad\u202evalue"},{...ready(),total_effective_output_cap:4000},{...ready(),total_max_cost_usd:1},{...ready(),admission_state:"missing"},{...denied(),plan_review_digest:hash("d")},{...blocked(),model:"do-not-show"},{...ready(),stages:[...ready().stages].reverse()},patchStage({effective_output_cap:2000}),patchStage({input_token_budget:NaN}),patchStage({max_cost_usd:-1}),patchStage({tools:1 as 0}),patchStage({max_turns:2})];
    for(const b of bad){vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockResolvedValueOnce(b as DiscoverySendPlan);read();expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(screen.queryByText("本机模型发送计划")).toBeNull();expect(screen.queryByText(/secret|do-not-show/)).toBeNull();}expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(bad.length);
  });
  it("双击只核对一回；范围切换、禁用或重新打开清掉回包和旧计划",async()=>{
    let finish!:(v:DiscoverySendPlan)=>void;vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));const {props,rerender}=panel();read();read();expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(1);
    const next={...request,decision_version:4};rerender(<SelectedDiscoveryModelPlanPanel {...props} request={next} preview={preview(next)}/>);await act(async()=>finish(ready()));expect(screen.queryByText("本机模型发送计划")).toBeNull();expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(1);
    rerender(<SelectedDiscoveryModelPlanPanel {...props}/>);read();expect(await screen.findByText("本机模型发送计划")).toBeVisible();rerender(<SelectedDiscoveryModelPlanPanel {...props} disabled/>);expect(button()).toBeDisabled();expect(screen.queryByText("本机模型发送计划")).toBeNull();rerender(<SelectedDiscoveryModelPlanPanel {...props}/>);expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(2);
  });
  it("计划期限到达只隐藏，不主动重查；失效材料不读",async()=>{
    vi.useFakeTimers();const {props,rerender}=panel({validUntil:new Date(Date.now()+10_000).toISOString()});await act(async()=>read());expect(screen.getByText("本机模型发送计划")).toBeVisible();await act(async()=>vi.advanceTimersByTimeAsync(10_100));expect(screen.queryByText("本机模型发送计划")).toBeNull();expect(button()).toBeDisabled();expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(1);
    rerender(<SelectedDiscoveryModelPlanPanel {...props} validUntil={new Date(Date.now()+10_000).toISOString()} preview={{...props.preview,decision_version:99}}/>);expect(button()).toBeDisabled();
  });
  it("错误不泄示后端文本，手工重新读取，不自动重试",async()=>{
    vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockRejectedValueOnce(new Error("private-config path"));panel();read();expect(await screen.findByRole("alert")).toHaveTextContent("无法核对本机发送计划");expect(screen.queryByText("private-config path")).toBeNull();expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(1);read();expect(await screen.findByText("本机模型发送计划")).toBeVisible();expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(2);
  });
});
