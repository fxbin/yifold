import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import type { ComponentProps } from "react";
import { desktop } from "../desktop/client";
import type { DiscoveryEvidenceChoices, DiscoveryOfflinePreview, DiscoverySendPlan, NativeSelectedDiscoveryPreviewRequest, NativeSignalReview } from "../desktop/types";
import SelectedDiscoveryPreviewPanel from "./SelectedDiscoveryPreviewPanel";

vi.mock("../desktop/client",()=>({desktop:{readSelectedDiscoveryChoicesNative:vi.fn(),previewSelectedDiscoveryNative:vi.fn(),reviewSelectedDiscoverySendPlanNative:vi.fn()}}));
const id="mandate_1_"+"a".repeat(22), item=(letter:string)=>"item_1_"+letter.repeat(22);
const hex=(c:string)=>"sha256:"+c.repeat(64), inputDigest=hex("a"), reviewDigest=hex("b");
const selection={id,revision:7,intent_id:item("a"),constraint_id:item("b"),signal_id:item("c")};
const base={...selection,decision_version:3};
const request={...base,case_id:item("e"),counterexample_id:item("g"),trial:"paper-course-v2"};
const created="2026-02-01T09:00:00.123456789Z", recent="2026-02-02T09:00:00Z";
const expiration=()=>new Date(Date.now()+100_000).toISOString();
const casePrefix="参考案例："+"甲".repeat(164); // 小于 512 UTF-8 字节，可完整显示独立后缀。
const caseFull=casePrefix+"<script>普通文本，不执行</script> 完整原文";
const bounded=()=>new Date(Date.now()+40_000).toISOString();
function record(id:string,kind:string,text:string,expires_at=expiration()) {return {id,kind,text,created_at:created,expires_at,source:kind==="signal"?"https://example.org/isolated":"合成笔记"};}
function review(exp=expiration()):NativeSignalReview {return {id,revision:7,agent_digest:hex("c"),at:recent,intent:record(item("a"),"intent","已明确的课程意愿",exp),constraint:record(item("b"),"constraint","限制成本和时间",exp),signal:record(item("c"),"signal","本次确认摘录",exp),original:record(item("h"),"signal","原摘录不进入五类输入",exp),change:{at:recent,status:"attention",digest:hex("d"),count:1,changed:true},baseline_digest:hex("e"),assessment:"insufficient_evidence",evidence:"匹配同源材料",next_check:"人工核对",gaps:[]};}
function choices(until=bounded()):DiscoveryEvidenceChoices {const r=(id:string,text:string,created_at:string,truncated=false)=>({id,text,created_at,expires_at:expiration(),...(truncated?{truncated}:{})});return {...base,until,cases:[r(item("d"),"较新但未选的案例",recent),r(item("e"),casePrefix,created,true)],counterexamples:[r(item("f"),"较新但未选的反例",recent),r(item("g"),"旧反例也可能相关",created)]};}
function preview(q:NativeSelectedDiscoveryPreviewRequest=request):DiscoveryOfflinePreview {const r=review(), row=(id:string,kind:string,text:string,source?:string,recorded_at=created)=>({id,kind,text,source,recorded_at});return {id:"study_"+inputDigest.slice(7),mandate_id:q.id,revision:q.revision,decision_version:q.decision_version,input:{trial:q.trial,evidence:[row(q.intent_id,"intent",r.intent.text,r.intent.source),row(q.constraint_id,"constraint",r.constraint!.text,r.constraint!.source),row(q.case_id,"case",caseFull,"本机合成记录出处"),row(q.signal_id,"signal",r.signal.text,r.signal.source),row(q.counterexample_id,"counterexample","旧反例也可能相关")]},input_digest:inputDigest,review_digest:reviewDigest};}
const planRequest={...request,input_digest:inputDigest,review_digest:reviewDigest};
function plan(overrides:Partial<DiscoverySendPlan>={}):DiscoverySendPlan {
  const stages=["discovery-planner","discovery-reviewer"].map(role_id=>({role_id,max_turns:1,input_token_budget:24000,output_token_budget:4000,generation_max_output_tokens:1500,effective_output_cap:1500,max_wall_time:"5m0s",max_cost_usd:1,tools:0 as const}));
  return {id:preview().id,mandate_id:id,revision:7,decision_version:3,input_digest:inputDigest,review_digest:reviewDigest,status:"reviewable",connector_configured:true,provider_id:"custom",model:"synthetic-model",protocol:"openai-chat-completions",endpoint_origin:"https://provider.test",endpoint_digest:hex("f"),credential_status:"not_checked",admission_mode:"required",admission_state:"admitted",stages,total_input_token_budget:48000,total_output_token_budget:8000,total_effective_output_cap:3000,outer_max_wall_time:"5m0s",total_max_cost_usd:2,plan_review_digest:hex("9"),...overrides};
}
function makePanel(overrides:Partial<ComponentProps<typeof SelectedDiscoveryPreviewPanel>>={}) {const limit=expiration();const props={selection,review:review(limit),decision:{state:"active",choice:"follow_up" as const,version:3,until:limit},validUntil:limit,...overrides};return {...render(<SelectedDiscoveryPreviewPanel {...props}/>),props};}
async function read() {fireEvent.click(screen.getByRole("button",{name:"读取探索候选"}));await screen.findByLabelText("选择参考案例");}
function fill(trial=request.trial) {fireEvent.change(screen.getByLabelText("选择参考案例"),{target:{value:request.case_id}});fireEvent.change(screen.getByLabelText("选择反例"),{target:{value:request.counterexample_id}});fireEvent.change(screen.getByLabelText("探索试验名"),{target:{value:trial}});}
function prepare(){fireEvent.click(screen.getByRole("button",{name:"预览完整探索材料"}));}
beforeEach(()=>{vi.resetAllMocks();vi.mocked(desktop.readSelectedDiscoveryChoicesNative).mockImplementation(async()=>choices());vi.mocked(desktop.previewSelectedDiscoveryNative).mockImplementation(async q=>preview(q));});
afterEach(()=>vi.useRealTimers());

describe("只读精确探索材料预览",()=>{
  it("无自动读取或默认选项，手选较早资料，原文/出处/记录时间与摘要均明确且不发送",async()=>{
    const {container}=makePanel();expect(desktop.readSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();expect(desktop.previewSelectedDiscoveryNative).not.toHaveBeenCalled();
    expect(screen.queryByLabelText("探索试验名")).toBeNull();expect(screen.queryByRole("button",{name:"核对模型发送计划（本机只读）"})).toBeNull();await read();expect(desktop.readSelectedDiscoveryChoicesNative).toHaveBeenCalledWith(base);
    expect(screen.getByLabelText("选择参考案例")).toHaveValue("");expect(screen.getByLabelText("选择反例")).toHaveValue("");expect(screen.getByLabelText("探索试验名")).toHaveValue("");
    expect(screen.getByRole("button",{name:"预览完整探索材料"})).toBeDisabled();fill("不允许的试验名");expect(screen.getByRole("button",{name:"预览完整探索材料"})).toBeDisabled();
    fireEvent.change(screen.getByLabelText("探索试验名"),{target:{value:request.trial}});prepare();expect(await screen.findByText("本机完整探索材料")).toBeVisible();expect(desktop.previewSelectedDiscoveryNative).toHaveBeenCalledTimes(1);expect(desktop.previewSelectedDiscoveryNative).toHaveBeenCalledWith(request);
    expect(screen.getByText(caseFull,{exact:false})).toBeVisible();expect(container.querySelector("script")).toBeNull();expect(screen.getByText(/来源：本机合成记录出处/)).toBeVisible();
    expect(screen.getAllByText(/记录时间：2026-02-01T09:00:00.123456789Z/)).toHaveLength(5);expect(screen.getByText(inputDigest)).toBeVisible();expect(screen.getByText(reviewDigest)).toBeVisible();
    expect(screen.getByText(/材料摘要仅标识本次输入；独立核对摘要不能替代发送确认。本次离线核对不发送。任何发送仍需独立明确授权。/)).toBeVisible();expect(screen.queryByText("原摘录不进入五类输入")).toBeNull();
    expect(screen.getByRole("button",{name:"核对模型发送计划（本机只读）"})).toBeVisible();
    expect(screen.getAllByRole("button",{name:/确认|发送|执行|保存/}).map(button=>button.textContent)).toEqual(["核对模型发送计划（本机只读）"]);
    expect(desktop.reviewSelectedDiscoverySendPlanNative).not.toHaveBeenCalled();
    expect(Object.keys(desktop).sort()).toEqual(["previewSelectedDiscoveryNative","readSelectedDiscoveryChoicesNative","reviewSelectedDiscoverySendPlanNative"]);
    fireEvent.change(screen.getByLabelText("探索试验名"),{target:{value:"new-trial"}});expect(screen.queryByText("本机完整探索材料")).toBeNull();expect(desktop.previewSelectedDiscoveryNative).toHaveBeenCalledTimes(1);
  });
  it("完整五材料后明确点击才静态核对计划，角色预算和准入阻断不授权发送",async()=>{
    makePanel();await read();fill();prepare();await screen.findByText("本机完整探索材料");
    expect(desktop.reviewSelectedDiscoverySendPlanNative).not.toHaveBeenCalled();
    const button=screen.getByRole("button",{name:"核对模型发送计划（本机只读）"});
    vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockResolvedValueOnce(plan({status:"blocked",reason:"admission_required",admission_state:"missing",plan_review_digest:undefined})).mockResolvedValueOnce(plan());
    fireEvent.click(button);
    expect(await screen.findByText("本机模型发送计划")).toBeVisible();
    expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(1);
    expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledWith(planRequest);
    expect(screen.getByText("该连接缺少有效准入或已被拒绝")).toBeVisible();
    expect(screen.getByText("discovery-planner · 1 轮 · 0 工具")).toBeVisible();expect(screen.getByText("discovery-reviewer · 1 轮 · 0 工具")).toBeVisible();
    expect(screen.getByText("48000 / 8000")).toBeVisible();expect(screen.getByText("3000 Token")).toBeVisible();
    expect(screen.getByText("凭据状态：未检查（不表示存在或有效）。")).toBeVisible();
    fireEvent.click(button);
    expect(await screen.findByText(/本机计划可供核对，不代表模型可用或已获发送授权/)).toBeVisible();
    expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(2);
    expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenLastCalledWith(planRequest);
    expect(screen.getAllByText(/synthetic-model/).length).toBeGreaterThan(0);
    expect(screen.getAllByRole("button",{name:/确认|发送|执行|保存/}).map(button=>button.textContent)).toEqual(["核对模型发送计划（本机只读）"]);
  });
  it("静态计划迟到时修改试验名、父决定或到期均卸载旧计划，不自动重读",async()=>{
    const {props,rerender}=makePanel();await read();fill();prepare();await screen.findByText("本机完整探索材料");
    let finish!:(v:DiscoverySendPlan)=>void;
    vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    fireEvent.click(screen.getByRole("button",{name:"核对模型发送计划（本机只读）"}));
    fireEvent.change(screen.getByLabelText("探索试验名"),{target:{value:"new-trial"}});
    await act(async()=>finish(plan()));
    expect(screen.queryByText("本机模型发送计划")).toBeNull();expect(screen.queryByRole("button",{name:"核对模型发送计划（本机只读）"})).toBeNull();
    fireEvent.change(screen.getByLabelText("探索试验名"),{target:{value:request.trial}});prepare();await screen.findByText("本机完整探索材料");
    expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(1);
    vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    fireEvent.click(screen.getByRole("button",{name:"核对模型发送计划（本机只读）"}));
    rerender(<SelectedDiscoveryPreviewPanel {...props} decision={{...props.decision,version:4}}/>);
    await act(async()=>finish(plan()));
    expect(screen.queryByText("本机模型发送计划")).toBeNull();expect(screen.queryByRole("button",{name:"核对模型发送计划（本机只读）"})).toBeNull();
    expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(2);
  });
  it("跨决定、重复、错误时间与越界候选都拒绝，无自动重试",async()=>{
    makePanel();const malformed:DiscoveryEvidenceChoices[]=[{...choices(),decision_version:8},{...choices(),until:new Date(Date.now()+500_000).toISOString()},
      {...choices(),cases:[{...choices().cases[0],id:selection.intent_id}]},{...choices(),counterexamples:[choices().cases[0]]},{...choices(),cases:[{...choices().cases[0],created_at:"2999-01-01T00:00:00Z"}]},
      {...choices(),cases:[{...choices().cases[0],expires_at:"2026-02-01T00:00:00Z"}]},{...choices(),cases:[{...choices().cases[0],text:"x".repeat(513)}]}];
    for(const result of malformed){vi.mocked(desktop.readSelectedDiscoveryChoicesNative).mockResolvedValueOnce(result);fireEvent.click(screen.getByRole("button",{name:"读取探索候选"}));expect(await screen.findByRole("alert")).toHaveTextContent("不一致");expect(screen.queryByLabelText("选择参考案例")).toBeNull();}
    expect(desktop.readSelectedDiscoveryChoicesNative).toHaveBeenCalledTimes(malformed.length);expect(desktop.previewSelectedDiscoveryNative).not.toHaveBeenCalled();
  });
  it("完整材料跨scope、换kind/记录/正文/来源/时间、错误摘要或多一条时不展示",async()=>{
    makePanel();await read();fill();const alter=(index:number,patch:Partial<DiscoveryOfflinePreview["input"]["evidence"][number]>)=>{const p=preview();p.input.evidence[index]={...p.input.evidence[index],...patch};return p;};
    const wrong=[{...preview(),mandate_id:"mandate_9_"+"x".repeat(22)},{...preview(),decision_version:4},{...preview(),revision:8},{...preview(),id:"study_"+"f".repeat(64)},{...preview(),review_digest:inputDigest},
      alter(0,{text:"其他意愿"}),alter(1,{source:"替代来源"}),alter(2,{text:"其他完整案例"}),alter(2,{text:casePrefix}),alter(3,{recorded_at:"2026-02-01T09:00:00.123456788Z"}),alter(4,{id:item("f")}),alter(4,{kind:"signal"}),
      {...preview(),input:{...preview().input,trial:"other"}},{...preview(),input:{...preview().input,evidence:[...preview().input.evidence,preview().input.evidence[0]]}}];
    for(const bad of wrong){vi.mocked(desktop.previewSelectedDiscoveryNative).mockResolvedValueOnce(bad);prepare();expect(await screen.findByRole("alert")).toHaveTextContent("不一致");expect(screen.queryByText("本机完整探索材料")).toBeNull();}
    expect(desktop.previewSelectedDiscoveryNative).toHaveBeenCalledTimes(wrong.length);expect(desktop.readSelectedDiscoveryChoicesNative).toHaveBeenCalledTimes(1);
  });
  it("预览在途时重新选材或父改决定范围，迟到响应不进入新范围",async()=>{
    const {props,rerender}=makePanel();await read();fill();let finish!:(r:DiscoveryOfflinePreview)=>void;
    vi.mocked(desktop.previewSelectedDiscoveryNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));prepare();fireEvent.change(screen.getByLabelText("选择参考案例"),{target:{value:item("d")}});
    await act(async()=>finish(preview()));expect(screen.queryByText("本机完整探索材料")).toBeNull();
    fireEvent.change(screen.getByLabelText("选择参考案例"),{target:{value:item("e")}});vi.mocked(desktop.previewSelectedDiscoveryNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));prepare();
    rerender(<SelectedDiscoveryPreviewPanel {...props} decision={{...props.decision,version:4}}/>);await act(async()=>finish(preview()));
    expect(screen.queryByLabelText("选择参考案例")).toBeNull();expect(screen.queryByText("本机完整探索材料")).toBeNull();expect(desktop.readSelectedDiscoveryChoicesNative).toHaveBeenCalledTimes(1);
  });
  it("候选在途时关闭或锁定父，仅手动重新读取并保持空白",async()=>{
    let finish!:(r:DiscoveryEvidenceChoices)=>void;vi.mocked(desktop.readSelectedDiscoveryChoicesNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    const {props,rerender}=makePanel();fireEvent.click(screen.getByRole("button",{name:"读取探索候选"}));rerender(<SelectedDiscoveryPreviewPanel {...props} disabled/>);await act(async()=>finish(choices()));
    expect(screen.getByRole("button",{name:"读取探索候选"})).toBeDisabled();expect(screen.queryByLabelText("选择参考案例")).toBeNull();rerender(<SelectedDiscoveryPreviewPanel {...props}/>);
    expect(desktop.readSelectedDiscoveryChoicesNative).toHaveBeenCalledTimes(1);await read();expect(screen.getByLabelText("选择参考案例")).toHaveValue("");
  });
  it("缺约束、已撤回或过期父决定、防止读取与预览",()=>{
    const {props,rerender}=makePanel({selection:{...selection,constraint_id:undefined}});const button=()=>screen.getByRole("button",{name:"读取探索候选"});expect(button()).toBeDisabled();
    rerender(<SelectedDiscoveryPreviewPanel {...props} selection={selection} decision={{...props.decision,state:"withdrawn"}}/>);expect(button()).toBeDisabled();
    rerender(<SelectedDiscoveryPreviewPanel {...props} selection={selection} decision={{...props.decision,until:"2026-02-01T00:00:00Z"}}/>);expect(button()).toBeDisabled();
    expect(desktop.readSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();expect(desktop.previewSelectedDiscoveryNative).not.toHaveBeenCalled();
  });
  it("到期隐藏已经核对的材料，不自动读取或预览",async()=>{
    vi.useFakeTimers(); const {props}=makePanel();
    const until=new Date(Date.now()+10_000).toISOString();vi.mocked(desktop.readSelectedDiscoveryChoicesNative).mockResolvedValueOnce(choices(until));
    await act(async()=>fireEvent.click(screen.getByRole("button",{name:"读取探索候选"})));fill();await act(async()=>prepare());expect(screen.getByText("本机完整探索材料")).toBeVisible();
    expect(screen.getByRole("button",{name:"核对模型发送计划（本机只读）"})).toBeVisible();
    let finish!:(v:DiscoverySendPlan)=>void;vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    fireEvent.click(screen.getByRole("button",{name:"核对模型发送计划（本机只读）"}));
    await act(async()=>vi.advanceTimersByTimeAsync(10_100));await act(async()=>finish(plan()));
    expect(screen.queryByRole("button",{name:"核对模型发送计划（本机只读）"})).toBeNull();expect(screen.queryByText("本机模型发送计划")).toBeNull();expect(desktop.reviewSelectedDiscoverySendPlanNative).toHaveBeenCalledTimes(1);expect(screen.queryByText("本机完整探索材料")).toBeNull();expect(screen.getByText(/候选已失效/)).toBeVisible();
    expect(Date.parse(props.validUntil)).toBeGreaterThan(Date.now());expect(desktop.readSelectedDiscoveryChoicesNative).toHaveBeenCalledTimes(1);expect(desktop.previewSelectedDiscoveryNative).toHaveBeenCalledTimes(1);
  });
  it("空候选或读取失败没有后续，失败细节不泄露，无模型或自动重试",async()=>{
    vi.mocked(desktop.readSelectedDiscoveryChoicesNative).mockRejectedValueOnce(new Error("private path"));makePanel();fireEvent.click(screen.getByRole("button",{name:"读取探索候选"}));expect(await screen.findByRole("alert")).toHaveTextContent("无法读取");expect(screen.queryByText("private path")).toBeNull();
    vi.mocked(desktop.readSelectedDiscoveryChoicesNative).mockResolvedValueOnce({...choices(),cases:[],counterexamples:[]});await read();expect(screen.getByLabelText("选择参考案例")).toBeDisabled();expect(screen.getByLabelText("选择反例")).toBeDisabled();expect(screen.getByRole("button",{name:"预览完整探索材料"})).toBeDisabled();expect(desktop.previewSelectedDiscoveryNative).not.toHaveBeenCalled();
  });
});
