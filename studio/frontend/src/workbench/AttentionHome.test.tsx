/**
 * [INPUT]: 隔离的个人清单与工作区操作。
 * [OUTPUT]: 核对待决去重、导航以及刷新失败后的个人资料清除。
 * [POS]: 不连接外部服务。
 */
import { describe, expect, it, vi } from "vitest";
import { render, screen, fireEvent, within, act } from "@testing-library/react";
import { desktop } from "../desktop/client";
import {useState} from "react";
import type { DiscoveryReviewView, DiscoveryAdoptionView, ExperimentOutcomeNativeView, ExperimentOutcomeReviewPreview, NativeSignalReview, DiscoveryOfflinePreview, DiscoverySendPlan, DiscoveryNativeRunView } from "../desktop/types";
import AttentionHome, {type DiscoveryAttemptLedger} from "./AttentionHome";

vi.mock("../desktop/client", () => ({ desktop: { readAttention: vi.fn(), nativeSignalReviewAvailable: vi.fn(), nativeSignalWatchHistoryAvailable:vi.fn(), nativePersonalTodosAvailable:vi.fn(), listPersonalTodosNative:vi.fn(),previewPersonalTodoAddNative:vi.fn(),confirmPersonalTodoAddNative:vi.fn(),previewPersonalTodoCompleteNative:vi.fn(),confirmPersonalTodoCompleteNative:vi.fn(),readPersonalTodoStatusNative:vi.fn(), listSignalWatchHistoryNative:vi.fn(), readSignalWatchStatusNative:vi.fn(), startSignalWatchNative:vi.fn(), requestSignalWatchStopNative:vi.fn(), previewSignalWatchNative:vi.fn(), nativeSignalChangeSourceAvailable: vi.fn(), readSignalSourceHintNative: vi.fn(), previewSignalChangeSourceNative: vi.fn(), confirmSignalChangeSourceNative: vi.fn(), readBoundSignalSourceNative: vi.fn(), readSignalReviewChoices: vi.fn(), reviewSignalNative:vi.fn(), signalDecisionStatusNative:vi.fn(), readSelectedDiscoveryChoicesNative:vi.fn(), previewSelectedDiscoveryNative:vi.fn(), reviewSelectedDiscoverySendPlanNative:vi.fn(), nativeSelectedDiscoveryRunAvailable:vi.fn(), confirmSelectedDiscoveryRunNative:vi.fn(), readSelectedDiscoveryRunStatusNative:vi.fn(), requestSelectedDiscoveryRunStopNative:vi.fn(), nativeDiscoveryReviewAvailable: vi.fn(), readDiscoveryReportNative: vi.fn(), chooseDiscoveryNative: vi.fn(), previewDiscoveryAdoptionNative: vi.fn(), confirmDiscoveryAdoptionNative: vi.fn(), readDiscoveryAdoptionStatusNative: vi.fn(), readDiscoveryOutcomeNative: vi.fn(), previewDiscoveryOutcomeNative: vi.fn(), confirmDiscoveryOutcomeNative: vi.fn() } }));

function setupSelectedFlow(candidateMs=20_000) {
  const mandate="mandate_1_"+"x".repeat(22), item=(c:string)=>"item_1_"+c.repeat(22), hash=(c:string)=>"sha256:"+c.repeat(64);
  const intent=item("a"),constraint=item("b"),signal=item("c"),original=item("d"),case_id=item("e"),counterexample_id=item("f");
  const expires=new Date(Date.now()+120_000).toISOString(), created=new Date(Date.now()-60_000).toISOString();
  const record=(id:string,kind:string,text:string)=>({id,kind,text,created_at:created,expires_at:expires,source:kind==="signal"?"https://example.org/synthetic":undefined});
  const r:NativeSignalReview={id:mandate,revision:7,agent_digest:hash("7"),at:created,intent:record(intent,"intent","合成意愿"),constraint:record(constraint,"constraint","合成约束"),signal:record(signal,"signal","合成信号"),original:record(original,"signal","合成原记录"),change:{at:created,status:"attention",digest:hash("8"),count:1,changed:true},baseline_digest:hash("9"),assessment:"insufficient_evidence",evidence:"合成核对",next_check:"人工",gaps:[]};
  const choice=(id:string,text:string)=>({id,text,created_at:created,expires_at:expires});
  const tuple={id:mandate,revision:7,intent_id:intent,constraint_id:constraint,signal_id:signal,decision_version:3};
  const request={...tuple,case_id,counterexample_id,trial:"synthetic-test"};
  const input_digest=hash("1"),review_digest=hash("2"),plan_review_digest=hash("3"),study_id="study_"+"1".repeat(64);
  const material=(r:{id:string,text:string;created_at:string;source?:string},kind:string)=>({id:r.id,kind,text:r.text,recorded_at:r.created_at,source:r.source});
  const preview:DiscoveryOfflinePreview={id:study_id,mandate_id:mandate,revision:7,decision_version:3,input_digest,review_digest,input:{trial:request.trial,evidence:[material(r.intent,"intent"),material(r.constraint!,"constraint"),material(choice(case_id,"合成案例"),"case"),material(r.signal,"signal"),material(choice(counterexample_id,"合成反例"),"counterexample")]}};
  const plan:DiscoverySendPlan={id:study_id,mandate_id:mandate,revision:7,decision_version:3,input_digest,review_digest,status:"reviewable",connector_configured:true,provider_id:"synthetic",model:"fixture-model",protocol:"anthropic-messages",endpoint_origin:"https://provider.test",endpoint_digest:hash("4"),credential_status:"not_checked",admission_mode:"required",admission_state:"admitted",stages:["discovery-planner","discovery-reviewer"].map(role_id=>({role_id,max_turns:1,input_token_budget:24000,output_token_budget:4000,effective_output_cap:1500,generation_max_output_tokens:1500,max_wall_time:"5m0s",max_cost_usd:1,tools:0 as const})),total_input_token_budget:48000,total_output_token_budget:8000,total_effective_output_cap:3000,outer_max_wall_time:"10m0s",total_max_cost_usd:2,plan_review_digest};
  const expected={...request,input_digest,review_digest,plan_review_digest,allow_selected_memory:true};
  const receipt:DiscoveryNativeRunView={study_id,input_digest,review_digest,plan_review_digest,state:"awaiting_choice",phase:"awaiting_choice",report_digest:hash("5")};
  vi.mocked(desktop.nativeSignalReviewAvailable).mockReturnValue(true);vi.mocked(desktop.nativeDiscoveryReviewAvailable).mockReturnValue(true);vi.mocked(desktop.nativeSelectedDiscoveryRunAvailable).mockReturnValue(true);
  vi.mocked(desktop.readAttention).mockResolvedValue({at:new Date().toISOString(),issues:[{id:mandate,title:"合成原信号",status:"review",detail:"待核对",review_revision:7}],agenda:[],mandates:[],opportunities:[],gaps:[]});
  vi.mocked(desktop.readSignalReviewChoices).mockResolvedValue({id:mandate,revision:7,until:expires,intents:[choice(intent,"合成意愿")],constraints:[choice(constraint,"合成约束")],signals:[choice(signal,"合成信号")]});
  vi.mocked(desktop.reviewSignalNative).mockResolvedValue(r);vi.mocked(desktop.signalDecisionStatusNative).mockResolvedValue({state:"active",version:3,choice:"follow_up",until:expires});
  vi.mocked(desktop.readSelectedDiscoveryChoicesNative).mockImplementation(async()=>({...tuple,until:new Date(Date.now()+candidateMs).toISOString(),cases:[choice(case_id,"合成案例")],counterexamples:[choice(counterexample_id,"合成反例")]}));
  vi.mocked(desktop.previewSelectedDiscoveryNative).mockResolvedValue(preview);vi.mocked(desktop.reviewSelectedDiscoverySendPlanNative).mockResolvedValue(plan);
  vi.mocked(desktop.confirmSelectedDiscoveryRunNative).mockClear();vi.mocked(desktop.readSelectedDiscoveryRunStatusNative).mockClear();vi.mocked(desktop.requestSelectedDiscoveryRunStopNative).mockClear();vi.mocked(desktop.readDiscoveryReportNative).mockClear();vi.mocked(desktop.chooseDiscoveryNative).mockClear();vi.mocked(desktop.confirmDiscoveryAdoptionNative).mockClear();
  return {intent,constraint,signal,case_id,counterexample_id,study_id,expected,receipt};
}
async function openSelectedSignal(f:ReturnType<typeof setupSelectedFlow>){
  fireEvent.click(await screen.findByRole("button",{name:"核对公开信号：合成原信号"}));
  fireEvent.change(await screen.findByLabelText("选择意愿"),{target:{value:f.intent}});fireEvent.change(screen.getByLabelText("选择约束（可选）"),{target:{value:f.constraint}});fireEvent.change(screen.getByLabelText("选择本次新信号"),{target:{value:f.signal}});
  fireEvent.click(screen.getByRole("button",{name:"核对所选资料"}));await screen.findByRole("button",{name:"准备精确探索材料"});
}
async function fillSelectedPlan(f:ReturnType<typeof setupSelectedFlow>){
  fireEvent.click(screen.getByRole("button",{name:"准备精确探索材料"}));
  await act(async()=>fireEvent.click(screen.getByRole("button",{name:"读取探索候选"})));
  fireEvent.change(screen.getByLabelText("选择参考案例"),{target:{value:f.case_id}});fireEvent.change(screen.getByLabelText("选择反例"),{target:{value:f.counterexample_id}});fireEvent.change(screen.getByLabelText("探索试验名"),{target:{value:"synthetic-test"}});
  await act(async()=>fireEvent.click(screen.getByRole("button",{name:"预览完整探索材料"})));
  await act(async()=>fireEvent.click(screen.getByRole("button",{name:"核对模型发送计划（本机只读）"})));
}
const consentLabel="我同意仅本次将上述五类明确所选个人资料及模型提案发送给该供应商，在上述范围内进行探索。";
const sendLabel="确认发送一次探索（最多两次模型请求）";

describe("个人关注首页", () => {
  it("缺少严格原生待办能力时不展示卡片也不读取或写入",async()=>{
    vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(false);
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({at:new Date().toISOString(),issues:[],agenda:[],mandates:[],opportunities:[],gaps:[]});
    render(<AttentionHome workspace="/fixture" workflowError={false} runs={[]} instances={[]} onRun={vi.fn()} onWorkflow={vi.fn()} onRefresh={async()=>{}}/>);
    await screen.findByText(/尚无委托/);
    expect(screen.queryByRole("region",{name:"本机手工待办"})).toBeNull();
    expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();expect(desktop.previewPersonalTodoAddNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalTodoAddNative).not.toHaveBeenCalled();
  });
  it("旧关注异常下本机待办仍可手动读取，未知添加结果仅按原编号手动冷读，不自动刷新其它总览",async()=>{
    vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(true);
    try{
      const base_digest="sha256:"+"a".repeat(64),review_digest="sha256:"+"b".repeat(64),record_id="item_123_"+"c".repeat(22),text="合成手工待办";
      const created_at=new Date(Date.now()-1000).toISOString(),valid_until=new Date(Date.parse(created_at)+300000).toISOString();
      const candidate={id:record_id,text,created_at,state:"open" as const,displayable:true,can_complete:true};
      const req={base_digest,text};
      vi.mocked(desktop.readAttention).mockRejectedValueOnce(new Error("合成旧关注异常")).mockResolvedValueOnce({at:new Date().toISOString(),issues:[],agenda:[],mandates:[],opportunities:[],gaps:[]}).mockResolvedValueOnce({at:new Date().toISOString(),issues:[],agenda:[],mandates:[],opportunities:[],gaps:[]});
      vi.mocked(desktop.listPersonalTodosNative).mockResolvedValueOnce({base_digest,status:"checked",items:[]});
      vi.mocked(desktop.previewPersonalTodoAddNative).mockResolvedValueOnce({base_digest,status:"reviewable",record_id,created_at,valid_until,review_digest,candidate});
      vi.mocked(desktop.confirmPersonalTodoAddNative).mockResolvedValueOnce({base_digest,review_digest,record_id,action:"add",status:"unconfirmed"});
      vi.mocked(desktop.readPersonalTodoStatusNative).mockResolvedValueOnce({record_id,status:"unconfirmed"});
      const props={workspace:"/fixture",workflowError:false,runs:[],instances:[],onRun:vi.fn(),onWorkflow:vi.fn(),onRefresh:vi.fn(async()=>{})};
      const first=render(<AttentionHome {...props}/>);
      await screen.findByRole("alert");
      const todo=screen.getByRole("region",{name:"本机手工待办"});
      expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();
      fireEvent.click(within(todo).getByRole("button",{name:"读取本机待办"}));
      const field=await within(todo).findByLabelText("待办内容");
      fireEvent.change(field,{target:{value:text}});
      expect(desktop.previewPersonalTodoAddNative).not.toHaveBeenCalled();
      fireEvent.click(within(todo).getByRole("button",{name:"预览新增待办"}));expect(desktop.previewPersonalTodoAddNative).toHaveBeenCalledWith(req);
      const confirm=await within(todo).findByRole("button",{name:"确认新增待办"});
      expect(desktop.confirmPersonalTodoAddNative).not.toHaveBeenCalled();fireEvent.click(confirm);
      await within(todo).findByRole("alert");
      expect(desktop.confirmPersonalTodoAddNative).toHaveBeenCalledWith({...req,record_id,created_at,valid_until,review_digest});
      expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);expect(props.onRefresh).not.toHaveBeenCalled();
      expect(within(todo).getByLabelText("原待办编号（只读核对）")).toHaveValue(record_id);
      fireEvent.click(within(todo).getByRole("button",{name:"只读核对原待办"}));expect(await within(todo).findByText(/原记录状态尚未确认/)).toBeVisible();expect(desktop.readPersonalTodoStatusNative).toHaveBeenCalledWith(record_id);
      expect(desktop.confirmPersonalTodoAddNative).toHaveBeenCalledTimes(1);expect(desktop.previewPersonalTodoCompleteNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalTodoCompleteNative).not.toHaveBeenCalled();
      fireEvent.click(screen.getByRole("button",{name:"刷新"}));await screen.findByText(/尚无委托/);expect(props.onRefresh).toHaveBeenCalledTimes(1);
      expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalTodoStatusNative).toHaveBeenCalledTimes(1);
      first.unmount();render(<AttentionHome {...props} workspace="/other"/>);await screen.findByText(/尚无委托/);
      expect(within(screen.getByRole("region",{name:"本机手工待办"})).getByRole("button",{name:"读取本机待办"})).toBeVisible();
      expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalTodoAddNative).toHaveBeenCalledTimes(1);
    }finally{vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(false);}
  });

  it("未提供严格原生值守历史能力时不显示卡片、不自动读取",async()=>{
    vi.mocked(desktop.nativeSignalWatchHistoryAvailable).mockReturnValue(false);
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({at:new Date().toISOString(),issues:[],agenda:[],mandates:[],opportunities:[],gaps:[]});
    render(<AttentionHome workspace="/fixture" workflowError={false} runs={[]} instances={[]} onRun={vi.fn()} onWorkflow={vi.fn()} onRefresh={async()=>{}}/>);
    await screen.findByText(/尚无委托/);
    expect(screen.queryByRole("region",{name:"原值守回执"})).toBeNull();
    expect(desktop.listSignalWatchHistoryNative).not.toHaveBeenCalled();expect(desktop.readSignalWatchStatusNative).not.toHaveBeenCalled();
  });
  it("旧关注读取失败仍可手动读取原值守回执；普通刷新、重入不自动读取历史或控制值守",async()=>{
    vi.mocked(desktop.nativeSignalWatchHistoryAvailable).mockReturnValue(true);
    try{
      const watch_id="watch_"+"a".repeat(64);
      vi.mocked(desktop.readAttention).mockRejectedValueOnce(new Error("旧关注合成失败")).mockResolvedValueOnce({at:new Date().toISOString(),issues:[],agenda:[],mandates:[],opportunities:[],gaps:[]}).mockResolvedValueOnce({at:new Date().toISOString(),issues:[],agenda:[],mandates:[],opportunities:[],gaps:[]});
      vi.mocked(desktop.listSignalWatchHistoryNative).mockResolvedValueOnce({coverage:"complete",observed_count:1,scanned_count:1,unconfirmed_count:1,ended_count:0,unconfirmed:[{watch_id,status:"unconfirmed"}],ended:[],gaps:[]});
      vi.mocked(desktop.readSignalWatchStatusNative).mockResolvedValueOnce({watch_id,status:"unconfirmed"});
      const props={workspace:"/fixture",workflowError:false,runs:[],instances:[],onRun:vi.fn(),onWorkflow:vi.fn(),onRefresh:async()=>{}};
      const first=render(<AttentionHome {...props}/>);
      await screen.findByRole("alert");
      const history=screen.getByRole("region",{name:"原值守回执"});
      expect(desktop.listSignalWatchHistoryNative).not.toHaveBeenCalled();expect(desktop.readSignalWatchStatusNative).not.toHaveBeenCalled();
      fireEvent.click(within(history).getByRole("button",{name:"读取本机值守回执"}));
      const detail=await within(history).findByRole("button",{name:"查看原值守详情："+watch_id});
      expect(vi.mocked(desktop.listSignalWatchHistoryNative).mock.calls).toEqual([[]]);
      expect(desktop.readSignalWatchStatusNative).not.toHaveBeenCalled();
      fireEvent.click(detail);
      expect(vi.mocked(desktop.readSignalWatchStatusNative).mock.calls).toEqual([[watch_id]]);
      expect(desktop.previewSignalWatchNative).not.toHaveBeenCalled();expect(desktop.startSignalWatchNative).not.toHaveBeenCalled();expect(desktop.requestSignalWatchStopNative).not.toHaveBeenCalled();
      fireEvent.click(screen.getByRole("button",{name:"刷新"}));await screen.findByText(/尚无委托/);
      expect(desktop.listSignalWatchHistoryNative).toHaveBeenCalledTimes(1);expect(desktop.readSignalWatchStatusNative).toHaveBeenCalledTimes(1);
      first.unmount();render(<AttentionHome {...props} workspace="/other"/>);
      await screen.findByText(/尚无委托/);
      expect(within(screen.getByRole("region",{name:"原值守回执"})).getByRole("button",{name:"读取本机值守回执"})).toBeVisible();
      expect(desktop.listSignalWatchHistoryNative).toHaveBeenCalledTimes(1);expect(desktop.readSignalWatchStatusNative).toHaveBeenCalledTimes(1);
    }finally{vi.mocked(desktop.nativeSignalWatchHistoryAvailable).mockReturnValue(false);}
  });

  it("个人资料快入口只由用户明确点击，不自动导航",async()=>{
    const onOpenPersonalRecords=vi.fn();vi.mocked(desktop.readAttention).mockResolvedValueOnce({at:new Date().toISOString(),issues:[],agenda:[],mandates:[],opportunities:[],gaps:[]});
    render(<AttentionHome workspace="/fixture" workflowError={false} runs={[]} instances={[]} onRun={vi.fn()} onWorkflow={vi.fn()} onRefresh={async()=>{}} onOpenPersonalRecords={onOpenPersonalRecords}/>);
    const entry=await screen.findByRole("button",{name:"管理个人资料"});expect(onOpenPersonalRecords).not.toHaveBeenCalled();fireEvent.click(entry);expect(onOpenPersonalRecords).toHaveBeenCalledTimes(1);
  });
  it("合并同一运行的审批，刷新失败清除过时材料，不隐藏工作区异常", async () => {
    const onRun = vi.fn(), onWorkflow = vi.fn();
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({
      at: new Date().toISOString(), agenda: [], issues: [], mandates: [], gaps: ["提醒未录入"],
      opportunities: [{id: "study_one", title: "测试机会", detail: "先核对记录", status: "hold"}],
    }).mockRejectedValueOnce(new Error("private detail"));
    const run = {
      state: "waiting", phase: "waiting", task: "核对", created_at: "", updated_at: "",
      pinned: false, archived: false, waiting_approval: false, waiting_reconcile: false,
    };
    render(<AttentionHome workspace="/demo" workflowError={false}
      onRun={onRun} onWorkflow={onWorkflow} onRefresh={async () => {}}
      runs={[
        {...run, run_id: "r1", title: "重复审批", waiting_approval: true},
        {...run, run_id: "r2", title: "失败记录", state: "failed"},
        {...run, run_id: "r3", title: "正在执行", waiting_reconcile: true, operation_liveness: "in_flight"},
      ]}
      instances={[{workflow_id: "wf", definition_name: "发布审批", created_at: "", finished: false, resume_index: 0, steps: [],
        pending_approval: {run_id: "r1", operation_id: "op1", fingerprint: "test"}}]} />);
    fireEvent.click(await screen.findByText("测试机会"));
    expect(screen.getByText(/discover report --id study_one/)).toBeVisible();
    expect(screen.queryByText("重复审批")).toBeNull();
    expect(screen.queryByText("正在执行")).toBeNull();
    fireEvent.click(screen.getByText("发布审批"));
    expect(onWorkflow).toHaveBeenCalledWith("wf");
    fireEvent.click(screen.getByText("刷新"));
    expect(await screen.findByRole("alert")).toHaveTextContent("个人清单读取失败");
    expect(screen.queryByText("测试机会")).toBeNull();
    expect(screen.queryByText("private detail")).toBeNull();
    fireEvent.click(screen.getByText("失败记录"));
    expect(onRun).toHaveBeenCalledWith("r2");
  });

  it("事件选择只补充待核对行，且不误报没有委托", async () => {
    const onRun = vi.fn(), onWorkflow = vi.fn();
    const empty = {at: new Date().toISOString(), agenda: [], issues: [], mandates: [], gaps: [], opportunities: []};
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({
      ...empty,
      issues: [{id: "mandate_current", title: "关注公开资料", detail: "已记录事件选择：延后核对；这不是行动授权", status: "review"}],
    }).mockRejectedValueOnce(new Error("private detail")).mockResolvedValueOnce(empty);
    render(<AttentionHome workspace="/demo" workflowError={false}
      onRun={onRun} onWorkflow={onWorkflow} onRefresh={async () => {}}
      runs={[]} instances={[]} />);
    const issue = await screen.findByText("关注公开资料");
    const alerts = within(screen.getByRole("region", {name: "需要核对"}));
    expect(alerts.getByText(/已记录事件选择：延后核对/)).toBeVisible();
    expect(alerts.getByText("待核对")).toBeVisible();
    const mandates = within(screen.getByRole("region", {name: "长期委托"}));
    expect(mandates.getByText("当前委托均在「需要核对」中显示。")).toBeVisible();
    expect(mandates.queryByText(/尚无委托/)).toBeNull();
    fireEvent.click(issue);
    expect(alerts.getByText(/mandate status --id mandate_current/)).toBeVisible();
    expect(alerts.queryByRole("button")).toBeNull();
    expect(onRun).not.toHaveBeenCalled();
    expect(onWorkflow).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText("刷新"));
    expect(await screen.findByRole("alert")).toHaveTextContent("个人清单读取失败");
    expect(screen.queryByText(/已记录事件选择/)).toBeNull();
    expect(screen.queryByText("private detail")).toBeNull();
    fireEvent.click(screen.getByText("刷新"));
    expect(await screen.findByText(/尚无委托/)).toBeVisible();
  });

  it("待对账跟进使用本地回执查询，与委托控制命令分开", async () => {
    const onRun = vi.fn(), onWorkflow = vi.fn();
    const receipt = "followup_" + "a".repeat(64);
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({
      at: new Date().toISOString(), agenda: [], issues: [{id: receipt, title: "本地跟进待核对", detail: "已找到原待办；回执尚待对账，不要重派", status: "reconcile"}], mandates: [], opportunities: [], gaps: [],
    }).mockRejectedValueOnce(new Error("private receipt"));
    render(<AttentionHome workspace="/demo" workflowError={false}
      onRun={onRun} onWorkflow={onWorkflow} onRefresh={async () => {}}
      runs={[]} instances={[]} />);
    fireEvent.click(await screen.findByText("本地跟进待核对"));
    const row = within(screen.getByRole("region", {name: "需要核对"}));
    expect(row.getByText("待对账")).toBeVisible();
    expect(row.getByText("yifold assistant mandate follow-up-status --id " + receipt)).toBeVisible();
    expect(row.queryByRole("button")).toBeNull();
    expect(onRun).not.toHaveBeenCalled();
    expect(onWorkflow).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText("刷新"));
    expect(await screen.findByRole("alert")).toHaveTextContent("个人清单读取失败");
    expect(screen.queryByText("本地跟进待核对")).toBeNull();
    expect(screen.queryByText("private receipt")).toBeNull();
  });

  it("仅将明确 later 委托折叠，未知结果及过期选择仍优先展示", async () => {
    const onRun = vi.fn(), onWorkflow = vi.fn();
    const id = "mandate_1_" + "a".repeat(22);
    const later = {id, title: "已记录的长期关注", detail: "已记录事件选择：延后核对；不是行动授权", status: "review", priority: "later"};
    const invalid = {id: "mandate_invalid", title: "无效范围", detail: "核对原记录", status: "review", priority: "later"};
    const unknown = {id: "followup_" + "b".repeat(64), title: "待办写入结果未知", detail: "不要重派", status: "unknown", priority: "later"};
    const expired = {...later, title: "已到期选择", detail: "事件选择已到期", status: "review", priority: ""};
    const empty = {at: new Date().toISOString(), agenda: [], mandates: [], gaps: [], opportunities: []};
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({...empty, issues: [later, invalid, unknown]})
      .mockResolvedValueOnce({...empty, issues: [later]})
      .mockResolvedValueOnce({...empty, issues: [expired]});
    render(<AttentionHome workspace="/demo" workflowError={false}
      onRun={onRun} onWorkflow={onWorkflow} onRefresh={async () => {}}
      runs={[]} instances={[]} />);
    const title = await screen.findByText("已记录的长期关注");
    expect(title).not.toBeVisible();
    expect(screen.getByText("无效范围")).toBeVisible();
    expect(screen.getByText("待办写入结果未知")).toBeVisible();
    const group = screen.getByText("已记录选择，仍可核对");
    expect(group).toBeVisible();
    fireEvent.click(group);
    expect(title).toBeVisible();
    expect(screen.getAllByText("已记录的长期关注")).toHaveLength(1);
    expect(screen.getByText(/不会自动确认变化或推进比较基准，也不是行动授权/)).toBeVisible();
    fireEvent.click(title);
    expect(screen.getByText("yifold assistant mandate status --id " + id)).toBeVisible();
    expect(onRun).not.toHaveBeenCalled();
    expect(onWorkflow).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText("刷新"));
    expect(await screen.findByText(/当前没有优先核对项/)).toBeVisible();
    expect(screen.getByText("已记录的长期关注")).not.toBeVisible();
    fireEvent.click(screen.getByText("刷新"));
    expect(await screen.findByText("已到期选择")).toBeVisible();
    expect(screen.queryByText("已记录选择，仍可核对")).toBeNull();
  });

  it("仅点击原生有效修订入口才加载候选，刷新即关闭", async () => {
    const id = "mandate_1_" + "a".repeat(22);
    const empty = {at: new Date().toISOString(), agenda: [], mandates: [], gaps: [], opportunities: []};
    vi.mocked(desktop.nativeSignalReviewAvailable).mockReturnValue(true);
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({...empty, issues: [
      {id, title: "有效信号", detail: "待核对", status: "review", review_revision: 7},
      {id: "mandate_2_" + "b".repeat(22), title: "普通委托", detail: "待核对", status: "review"},
      {id: "mandate_3_" + "c".repeat(22), title: "失效信号", detail: "过期", status: "expired", review_revision: 2},
    ]}).mockResolvedValueOnce({...empty, issues: []});
    vi.mocked(desktop.readSignalReviewChoices).mockResolvedValueOnce({id, revision: 7, until: new Date(Date.now()+60_000).toISOString(), intents: [], constraints: [], signals: []});
    render(<AttentionHome workspace="/demo" workflowError={false} onRun={vi.fn()} onWorkflow={vi.fn()} onRefresh={async () => {}} runs={[]} instances={[]} />);
    const entry = await screen.findByRole("button", {name: "核对公开信号：有效信号"});
    expect(desktop.readSignalReviewChoices).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", {name: /核对公开信号：普通委托/})).toBeNull();
    expect(screen.queryByRole("button", {name: /核对公开信号：失效信号/})).toBeNull();
    fireEvent.click(entry);
    expect(await screen.findByText(/没有本次变化后确认的同源新摘录/)).toBeVisible();
    expect(desktop.readSignalReviewChoices).toHaveBeenCalledTimes(1);
    expect(desktop.readSignalReviewChoices).toHaveBeenCalledWith(id);
    expect(screen.queryByRole("button",{name:"查看绑定公开来源"})).toBeNull();
    expect(desktop.readSignalSourceHintNative).not.toHaveBeenCalled();expect(desktop.previewSignalChangeSourceNative).not.toHaveBeenCalled();expect(desktop.confirmSignalChangeSourceNative).not.toHaveBeenCalled();expect(desktop.readBoundSignalSourceNative).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText("刷新"));
    await screen.findByText(/尚无委托/);
    expect(screen.queryByText(/核对公开信号：有效信号/)).toBeNull();
  });

  it("原生机会行与手输历史编号均须明确点击，普通刷新关闭报告", async () => {
    const id="study_"+"a".repeat(64), other="study_"+"b".repeat(64);
    const empty={at:new Date().toISOString(),agenda:[],mandates:[],issues:[],gaps:[],opportunities:[]};
    vi.mocked(desktop.nativeDiscoveryReviewAvailable).mockReturnValue(true);
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({...empty,opportunities:[{id,title:"示例机会甲",detail:"历史小试",status:"test"},{id,title:"示例机会乙",detail:"历史补证",status:"hold"}]}).mockResolvedValueOnce(empty);
    const partial=(id:string)=>({id,phase:"proposal_started",choice_revision:0,eligibility:"incomplete" as const,can_dismiss:false,can_reopen:false,input:{trial:"",evidence:[]},options:[],reviews:[]});
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(partial(id)).mockResolvedValueOnce(partial(other));
    render(<AttentionHome workspace="/demo" workflowError={false} onRun={vi.fn()} onWorkflow={vi.fn()} onRefresh={async()=>{}} runs={[]} instances={[]} />);
    const row=await screen.findByRole("button",{name:"查看探索报告：示例机会甲"});
    expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();
    fireEvent.click(row);
    expect(await screen.findByText(/提案阶段已开始 · 选择修订 0/)).toBeVisible();
    expect(vi.mocked(desktop.readDiscoveryReportNative).mock.calls).toEqual([[id]]);
    fireEvent.click(screen.getByRole("button",{name:"按编号查看历史报告"}));
    const input=screen.getByLabelText("精确报告编号（study_id）");
    expect(input).toHaveValue(""); expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(1);
    fireEvent.change(input,{target:{value:other}}); fireEvent.click(screen.getByRole("button",{name:"查看此报告"}));
    await screen.findByText(/提案阶段已开始 · 选择修订 0/);
    expect(vi.mocked(desktop.readDiscoveryReportNative).mock.calls).toEqual([[id],[other]]);
    fireEvent.click(screen.getByRole("button",{name:"刷新"}));
    await screen.findByText(/尚无委托/);
    expect(screen.queryByLabelText("精确报告编号（study_id）")).toBeNull();
  });

  it("真实选择子面板保存互锁全局；结果未知只由原报告冷读恢复", async () => {
    const id="study_"+"a".repeat(64), digest="sha256:"+"a".repeat(64);
    const records=["intent","constraint","case","signal","counterexample"].map((kind,i)=>({id:"item_1_"+String(i).repeat(22),kind,text:"历史-"+kind,recorded_at:new Date().toISOString()}));
    const options=["选择试验甲","选择试验乙"].map(title=>({title,customer:"测试对象",claim:"假设",experiment:"人工试验",success:"观察结果",stop:"停止条件",case_id:records[2].id,signal_id:records[3].id}));
    const base:DiscoveryReviewView={id,phase:"awaiting_choice",choice_revision:0,report_digest:digest,eligibility:"current",can_dismiss:true,can_reopen:false,input:{trial:"synthetic",evidence:records},options,reviews:options.map(o=>({title:o.title,verdict:"test",objection:"反例",gap:"缺口",counterexample_id:records[4].id}))};
    const dismissed:DiscoveryReviewView={...base,phase:"dismissed",choice_revision:1,choice_reason:"not_now",report_digest:"sha256:"+"b".repeat(64),can_dismiss:false,can_reopen:true};
    const empty={at:new Date().toISOString(),agenda:[],mandates:[],issues:[],gaps:[],opportunities:[]};
    vi.mocked(desktop.readAttention).mockClear();
    vi.mocked(desktop.readDiscoveryReportNative).mockClear();
    vi.mocked(desktop.chooseDiscoveryNative).mockClear();
    vi.mocked(desktop.nativeDiscoveryReviewAvailable).mockReturnValue(true);
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({...empty,opportunities:[{id,title:"报告选择",detail:"历史小试",status:"test"}]}).mockResolvedValueOnce(empty);
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(base).mockResolvedValueOnce(dismissed);
    let reject!: (reason:unknown)=>void;
    vi.mocked(desktop.chooseDiscoveryNative).mockReturnValueOnce(new Promise((_,r)=>{reject=r;}));
    const onRefresh=vi.fn(async()=>{});
    render(<AttentionHome workspace="/demo" workflowError={false} onRun={vi.fn()} onWorkflow={vi.fn()} onRefresh={onRefresh} runs={[]} instances={[]} />);
    fireEvent.click(await screen.findByRole("button",{name:"查看探索报告：报告选择"}));
    fireEvent.change(await screen.findByLabelText("搁置原因"),{target:{value:"not_now"}});
    fireEvent.click(screen.getByRole("button",{name:"预览搁置"}));
    expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button",{name:"确认搁置报告"}));
    expect(screen.getByRole("button",{name:"刷新"})).toBeDisabled();
    expect(screen.getByRole("button",{name:"按编号查看历史报告"})).toBeDisabled();
    expect(screen.getByRole("button",{name:"关闭报告"})).toBeDisabled();
    expect(screen.getByLabelText("精确报告编号（study_id）")).toBeDisabled();
    fireEvent.click(screen.getByRole("button",{name:"刷新"}));
    expect(onRefresh).not.toHaveBeenCalled();
    await act(async()=>reject(new Error("synthetic unknown")));
    expect(await screen.findByText(/写入结果尚不明确/)).toBeVisible();
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(1);
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("button",{name:"确认搁置报告"})).toBeNull();
    fireEvent.click(screen.getByRole("button",{name:"重新核对原报告"}));
    expect(await screen.findByText(/已冷读确认当前报告为已搁置 · 选择修订 1/)).toBeVisible();
    expect(screen.getByText("已搁置 · 选择修订 1 · 原因：暂不考虑")).toBeVisible();
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(2);
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
    expect(screen.getByLabelText("精确报告编号（study_id）")).toBeVisible();
  });

  it("真实立项子面板只采用明确当前工作区与 test 方案，确认后刷新但不启动任务", async () => {
    const id="study_"+"a".repeat(64), digest="sha256:"+"a".repeat(64), confirm="sha256:"+"c".repeat(64);
    const workspace="/fixture/project-alias", canonical="/fixture/project-real", workspace_hash="sha256:"+"d".repeat(64);
    const records=["intent","constraint","case","signal","counterexample"].map((kind,i)=>({id:"item_1_"+String(i).repeat(22),kind,text:"历史-"+kind,recorded_at:new Date().toISOString()}));
    const options=["人工试验甲","人工试验乙"].map(title=>({title,customer:"测试对象",claim:"假设",experiment:"人工试验",success:"观察结果",stop:"停止条件",case_id:records[2].id,signal_id:records[3].id}));
    const base:DiscoveryReviewView={id,phase:"awaiting_choice",choice_revision:0,report_digest:digest,eligibility:"current",can_dismiss:true,can_reopen:false,input:{trial:"synthetic",evidence:records},options,reviews:options.map((o,i)=>({title:o.title,verdict:i===0?"test":"hold",objection:"反例",gap:"缺口",counterexample_id:records[4].id}))};
    const adopted:DiscoveryReviewView={...base,phase:"adopted",eligibility:"historical",can_dismiss:false,can_reopen:false};
    const empty={at:new Date().toISOString(),agenda:[],mandates:[],issues:[],gaps:[],opportunities:[]};
    vi.mocked(desktop.readAttention).mockClear(); vi.mocked(desktop.readDiscoveryReportNative).mockClear(); vi.mocked(desktop.chooseDiscoveryNative).mockClear();
    vi.mocked(desktop.nativeDiscoveryReviewAvailable).mockReturnValue(true);
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({...empty,opportunities:[{id,title:"立项试验入口",detail:"人工小试",status:"test"}]}).mockResolvedValueOnce(empty);
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(base).mockResolvedValueOnce(adopted);
    const preview={id,pick:1,choice_revision:0,report_digest:digest,workspace:canonical,workspace_hash,goal:`实验 人工试验甲｜对象 测试对象｜假设 假设｜行动 人工试验｜来源 ${id} 第 1 项`,acceptance:["记录实际结果并对照成功标准 观察结果","核对停止条件 停止条件","核对反例 反例","补充或明确标记证据缺口 缺口"],confirm_digest:confirm};
    vi.mocked(desktop.previewDiscoveryAdoptionNative).mockResolvedValueOnce(preview);
    let finish!: (v:DiscoveryAdoptionView)=>void;
    vi.mocked(desktop.confirmDiscoveryAdoptionNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    const onRefresh=vi.fn(async()=>{}), onRun=vi.fn(), onWorkflow=vi.fn();
    render(<AttentionHome workspace={workspace} workspaceReady workflowError={false} onRun={onRun} onWorkflow={onWorkflow} onRefresh={onRefresh} runs={[]} instances={[]} />);
    fireEvent.click(await screen.findByRole("button",{name:"查看探索报告：立项试验入口"}));
    const pick=await screen.findByLabelText("选择人工试验");
    expect(pick).toHaveValue(""); expect(screen.getByRole("option",{name:/方案 2.*待补证/})).toBeDisabled();
    expect(screen.getByText(workspace)).toBeVisible();
    expect(desktop.previewDiscoveryAdoptionNative).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText("搁置原因"),{target:{value:"not_now"}});
    expect(screen.getByRole("button",{name:"预览搁置"})).toBeEnabled();
    fireEvent.change(pick,{target:{value:"1"}}); fireEvent.click(screen.getByRole("button",{name:"预览手工立项"}));
    const button=await screen.findByRole("button",{name:"确认创建普通任务"});
    expect(screen.getByText(canonical)).toBeVisible();
    const exact={id,workspace,pick:1,expected_revision:0,report_digest:digest};
    expect(desktop.previewDiscoveryAdoptionNative).toHaveBeenCalledWith(exact);
    expect(desktop.confirmDiscoveryAdoptionNative).not.toHaveBeenCalled();
    fireEvent.click(button);
    expect(screen.getByRole("button",{name:"刷新"})).toBeDisabled();
    expect(screen.getByRole("button",{name:"预览搁置"})).toBeDisabled();
    expect(screen.getByRole("button",{name:"关闭报告"})).toBeDisabled();
    expect(desktop.confirmDiscoveryAdoptionNative).toHaveBeenCalledWith({...exact,confirm});
    const receipt:DiscoveryAdoptionView={id,workspace:canonical,workspace_hash,report_digest:digest,state:"created",pick:1,choice_revision:0,task_id:"task_1_"+"t".repeat(22),task_revision:1,task_state:"active",plan_digest:"sha256:"+"e".repeat(64)};
    await act(async()=>finish(receipt));
    expect(await screen.findByText("已核对人工试验立项记录，任务未自动启动。")).toBeVisible();
    expect(await screen.findByText(/曾记录立项 · 选择修订 0/)).toBeVisible();
    expect(screen.getByText(receipt.task_id!)).toBeVisible();
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(2);
    expect(desktop.confirmDiscoveryAdoptionNative).toHaveBeenCalledTimes(1);
    expect(desktop.readDiscoveryAdoptionStatusNative).not.toHaveBeenCalled();
    expect(desktop.readDiscoveryOutcomeNative).not.toHaveBeenCalled();
    expect(desktop.previewDiscoveryOutcomeNative).not.toHaveBeenCalled();
    expect(desktop.confirmDiscoveryOutcomeNative).not.toHaveBeenCalled();
    expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();
    expect(onRefresh).toHaveBeenCalledTimes(1); expect(onRun).not.toHaveBeenCalled(); expect(onWorkflow).not.toHaveBeenCalled();
  });

  it("真实复盘子面板显式冷读、独立预览确认，自述回执不改变任务或自动推进", async () => {
    const id="study_"+"a".repeat(64), digest="sha256:"+"a".repeat(64), confirm="sha256:"+"c".repeat(64);
    const workspace="/fixture/project-alias", canonical="/fixture/project-real", workspace_hash="sha256:"+"d".repeat(64);
    const records=["intent","constraint","case","signal","counterexample"].map((kind,i)=>({id:"item_1_"+String(i).repeat(22),kind,text:"历史-"+kind,recorded_at:new Date().toISOString()}));
    const options=["人工试验甲","人工试验乙"].map(title=>({title,customer:"测试对象",claim:"假设",experiment:"人工试验",success:"观察结果",stop:"停止条件",case_id:records[2].id,signal_id:records[3].id}));
    const adopted:DiscoveryReviewView={id,phase:"adopted",choice_revision:0,report_digest:digest,eligibility:"historical",can_dismiss:false,can_reopen:false,input:{trial:"synthetic",evidence:records},options,reviews:options.map((o,i)=>({title:o.title,verdict:i===0?"test":"hold",objection:"反例",gap:"缺口",counterexample_id:records[4].id}))};
    const empty={at:new Date().toISOString(),agenda:[],mandates:[],issues:[],gaps:[],opportunities:[]};
    vi.mocked(desktop.readAttention).mockClear(); vi.mocked(desktop.readDiscoveryReportNative).mockClear();
    vi.mocked(desktop.readDiscoveryOutcomeNative).mockClear(); vi.mocked(desktop.previewDiscoveryOutcomeNative).mockClear(); vi.mocked(desktop.confirmDiscoveryOutcomeNative).mockClear();
    vi.mocked(desktop.readDiscoveryAdoptionStatusNative).mockClear(); vi.mocked(desktop.confirmDiscoveryAdoptionNative).mockClear(); vi.mocked(desktop.chooseDiscoveryNative).mockClear();
    vi.mocked(desktop.nativeDiscoveryReviewAvailable).mockReturnValue(true);
    vi.mocked(desktop.readAttention).mockResolvedValue(empty);
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(adopted);
    const task_id="task_1_"+"t".repeat(22), task_revision=7;
    const base:ExperimentOutcomeNativeView={study_id:id,pick:1,report_digest:digest,workspace:canonical,workspace_hash,task_id,task_revision,task_state:"active",report_state:"no_current_report",report_authority:"user_reported_unverified"};
    const text="观察到合成反馈", source="合成记录", entry_text=`用户复盘（自述，未独立核实） continue · 12 分钟 · 观察 "${text}" · 出处 "${source}"`;
    const preview:ExperimentOutcomeReviewPreview={...base,expected_report_id:"",decision:"continue",minutes:12,entry_kind:"signal",entry_text,confirm_digest:confirm};
    vi.mocked(desktop.readDiscoveryOutcomeNative).mockResolvedValueOnce(base);
    vi.mocked(desktop.previewDiscoveryOutcomeNative).mockResolvedValueOnce(preview);
    let finish!:(value:ExperimentOutcomeNativeView)=>void;
    vi.mocked(desktop.confirmDiscoveryOutcomeNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    const onRefresh=vi.fn(async()=>{}), onRun=vi.fn(), onWorkflow=vi.fn();
    render(<AttentionHome workspace={workspace} workspaceReady workflowError={false} onRun={onRun} onWorkflow={onWorkflow} onRefresh={onRefresh} runs={[]} instances={[]} />);
    fireEvent.click(screen.getByRole("button",{name:"按编号查看历史报告"}));
    fireEvent.change(screen.getByLabelText("精确报告编号（study_id）"),{target:{value:id}});
    fireEvent.click(screen.getByRole("button",{name:"查看此报告"}));
    const outcome=await screen.findByRole("button",{name:"核对原试验复盘"});
    expect(desktop.readDiscoveryOutcomeNative).not.toHaveBeenCalled();
    expect(screen.queryByLabelText("复盘决定")).toBeNull();
    fireEvent.click(outcome);
    expect(await screen.findByText(/当前没有有效用户复盘/)).toBeVisible();
    expect(desktop.readDiscoveryOutcomeNative).toHaveBeenCalledWith({id,workspace});
    const decision=screen.getByLabelText("复盘决定");expect(decision).toHaveValue("");
    fireEvent.change(decision,{target:{value:"continue"}});
    fireEvent.change(screen.getByLabelText("投入分钟"),{target:{value:"12"}});
    fireEvent.change(screen.getByLabelText("实际观察"),{target:{value:text}});
    fireEvent.change(screen.getByLabelText("观察出处"),{target:{value:source}});
    fireEvent.click(screen.getByRole("button",{name:"预览用户复盘"}));
    const exact={id,workspace,report_digest:digest,task_id,expected_task_revision:task_revision,expected_report_id:"",decision:"continue",minutes:12,text,source};
    const commit=await screen.findByRole("button",{name:"确认保存用户复盘"});
    expect(desktop.previewDiscoveryOutcomeNative).toHaveBeenCalledWith(exact);
    expect(desktop.confirmDiscoveryOutcomeNative).not.toHaveBeenCalled();
    fireEvent.click(commit);
    expect(screen.getByRole("button",{name:"刷新"})).toBeDisabled();
    expect(screen.getByRole("button",{name:"关闭报告"})).toBeDisabled();
    expect(screen.getByRole("button",{name:"按编号查看历史报告"})).toBeDisabled();
    expect(desktop.confirmDiscoveryOutcomeNative).toHaveBeenCalledWith({...exact,confirm});
    const saved_record_id="item_1_"+"9".repeat(22);
    await act(async()=>finish({...base,report_state:"reported",saved_record_id,report:{id:saved_record_id,kind:"signal",text:entry_text,created_at:new Date().toISOString(),expires_at:new Date(Date.now()+60_000).toISOString()}}));
    expect(await screen.findByText("已记录本次人工复盘（用户自述，未经独立核验）；未改变任务状态或验收，也未执行任务。")).toBeVisible();
    expect(screen.getByText(entry_text)).toBeVisible();
    expect(screen.getByText(/曾记录立项 · 选择修订 0/)).toBeVisible();
    expect(desktop.readDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
    expect(desktop.previewDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
    expect(desktop.confirmDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(1);
    expect(desktop.readDiscoveryAdoptionStatusNative).not.toHaveBeenCalled();
    expect(desktop.confirmDiscoveryAdoptionNative).not.toHaveBeenCalled();
    expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();
    expect(onRefresh).not.toHaveBeenCalled(); expect(onRun).not.toHaveBeenCalled(); expect(onWorkflow).not.toHaveBeenCalled();
  });

  it("真实发送同帧防双击，锁原材料和导航；跨工作区A→B→A保留原ID、不认迟到结果，手动冷查与旧报告分离",async()=>{
    const f=setupSelectedFlow(), ledger:DiscoveryAttemptLedger=new Map();
    let finish!:(v:DiscoveryNativeRunView)=>void;vi.mocked(desktop.confirmSelectedDiscoveryRunNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    vi.mocked(desktop.requestSelectedDiscoveryRunStopNative).mockResolvedValueOnce({study_id:f.study_id,plan_review_digest:f.expected.plan_review_digest,state:"stop_requested"});
    vi.mocked(desktop.readSelectedDiscoveryRunStatusNative).mockResolvedValueOnce({study_id:f.study_id,input_digest:f.receipt.input_digest,state:"not_started"}).mockResolvedValueOnce(f.receipt);
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce({id:f.study_id,phase:"proposal_started",choice_revision:0,eligibility:"incomplete",can_dismiss:false,can_reopen:false,input:{trial:"",evidence:[]},options:[],reviews:[]});
    const onRefresh=vi.fn(async()=>{}),onRun=vi.fn(),onWorkflow=vi.fn(),onOpenPersonalRecords=vi.fn();
    function Harness({workspace}:{workspace:string}){const [,tick]=useState(0);return <AttentionHome key={workspace} workspace={workspace} workspaceReady workflowError={false} onRun={onRun} onWorkflow={onWorkflow} onRefresh={onRefresh} runs={[]} instances={[]} discoveryAttempts={ledger} onDiscoveryAttemptsChanged={()=>tick(n=>n+1)} onOpenPersonalRecords={onOpenPersonalRecords}/>;}
    const {rerender}=render(<Harness workspace="/fixture/A"/>);
    await openSelectedSignal(f);await fillSelectedPlan(f);
    expect(desktop.confirmSelectedDiscoveryRunNative).not.toHaveBeenCalled();expect(desktop.readSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();
    const button=screen.getByRole("button",{name:sendLabel});expect(button).toBeDisabled();
    fireEvent.click(screen.getByLabelText(consentLabel));fireEvent.click(button);fireEvent.click(button);
    expect(desktop.confirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(1);expect(desktop.confirmSelectedDiscoveryRunNative).toHaveBeenCalledWith(f.expected);
    expect(screen.getByRole("button",{name:"管理个人资料"})).toBeDisabled();fireEvent.click(screen.getByRole("button",{name:"管理个人资料"}));expect(onOpenPersonalRecords).not.toHaveBeenCalled();
    expect(screen.getByRole("button",{name:"刷新"})).toBeDisabled();expect(screen.getByRole("button",{name:"关闭核对"})).toBeDisabled();expect(screen.getByLabelText("选择意愿")).toBeDisabled();expect(screen.getByLabelText("探索试验名")).toBeDisabled();expect(screen.getByRole("button",{name:"核对模型发送计划（本机只读）"})).toBeDisabled();
    const runRegion=within(screen.getByRole("region",{name:"原探索发送回执"}));expect(runRegion.getByText(f.study_id)).toBeVisible();expect(runRegion.getByRole("button",{name:"查看原报告"})).toBeDisabled();
    await act(async()=>rerender(<Harness workspace="/fixture/B"/>));await act(async()=>rerender(<Harness workspace="/fixture/A"/>));
    expect(await screen.findByRole("button",{name:"刷新"})).toBeDisabled();expect(screen.getByText(f.study_id)).toBeVisible();
    fireEvent.click(within(screen.getByRole("region",{name:"原探索发送回执"})).getByRole("button",{name:"停止后续请求"}));
    expect(await screen.findByText(/已向本机请求停止后续请求/)).toBeVisible();
    expect(desktop.requestSelectedDiscoveryRunStopNative).toHaveBeenCalledWith({study_id:f.study_id,plan_review_digest:f.expected.plan_review_digest});
    expect(screen.getByRole("button",{name:"刷新"})).toBeDisabled();
    await act(async()=>finish(f.receipt));
    expect(await screen.findByText(/原发送结果尚待核对，不表示未发送/)).toBeVisible();
    expect(screen.queryByText(/已核对本次原生探索形成待人工选择报告/)).toBeNull();
    expect(desktop.readSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button",{name:"查询原发送回执"}));
    expect(await screen.findByText(/未找到本次领取记录，不能据此推断没有发送/)).toBeVisible();
    fireEvent.click(screen.getByRole("button",{name:"查询原发送回执"}));
    expect(await screen.findByText(/已核对本次原生探索形成待人工选择报告/)).toBeVisible();
    expect(desktop.readSelectedDiscoveryRunStatusNative).toHaveBeenCalledTimes(2);expect(desktop.readSelectedDiscoveryRunStatusNative).toHaveBeenLastCalledWith(f.study_id);
    expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button",{name:"查看原报告"}));
    expect(await screen.findByText(/提案阶段已开始/)).toBeVisible();expect(desktop.readDiscoveryReportNative).toHaveBeenCalledWith(f.study_id);
    expect(desktop.confirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(1);expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();expect(desktop.confirmDiscoveryAdoptionNative).not.toHaveBeenCalled();expect(onRun).not.toHaveBeenCalled();expect(onWorkflow).not.toHaveBeenCalled();expect(onRefresh).not.toHaveBeenCalled();
  });
  it("当前原范围的完成回执明确显示待人工选择，同编号再次重开不能重复发送或自动采用",async()=>{
    const f=setupSelectedFlow();let finish!:(v:DiscoveryNativeRunView)=>void, finishStop!:(v:{study_id:string;plan_review_digest:string;state:"not_running"})=>void;
    vi.mocked(desktop.confirmSelectedDiscoveryRunNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));vi.mocked(desktop.requestSelectedDiscoveryRunStopNative).mockReturnValueOnce(new Promise(resolve=>{finishStop=resolve;}));
    vi.mocked(desktop.readSelectedDiscoveryRunStatusNative).mockResolvedValueOnce({...f.receipt,plan_review_digest:"sha256:"+"f".repeat(64)}).mockResolvedValueOnce(f.receipt);
    const onRun=vi.fn(),onWorkflow=vi.fn(),onRefresh=vi.fn(async()=>{});
    render(<AttentionHome workspace="/fixture/A" workspaceReady workflowError={false} onRun={onRun} onWorkflow={onWorkflow} onRefresh={onRefresh} runs={[]} instances={[]}/>);
    await openSelectedSignal(f);await fillSelectedPlan(f);fireEvent.click(screen.getByLabelText(consentLabel));fireEvent.click(screen.getByRole("button",{name:sendLabel}));
    const receipts=within(screen.getByRole("region",{name:"原探索发送回执"}));fireEvent.click(receipts.getByRole("button",{name:"停止后续请求"}));
    await act(async()=>finish(f.receipt));expect(await receipts.findByText(/已核对本次原生探索形成待人工选择报告/)).toBeVisible();
    await act(async()=>finishStop({study_id:f.study_id,plan_review_digest:f.expected.plan_review_digest,state:"not_running"}));
    expect(receipts.getByText(/已核对本次原生探索形成待人工选择报告/)).toBeVisible();expect(receipts.getByText(/本机未找到与原编号及原计划匹配的在途控制/)).toBeVisible();
    expect(desktop.confirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(1);expect(desktop.readSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button",{name:"关闭核对"}));await openSelectedSignal(f);await fillSelectedPlan(f);
    fireEvent.click(screen.getByLabelText(consentLabel));fireEvent.click(screen.getByRole("button",{name:sendLabel}));
    expect(desktop.confirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(1);expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();
    fireEvent.click(receipts.getByRole("button",{name:"查询原发送回执"}));expect(await screen.findByText("原探索发送回执无法核对，不会自动重试。")).toBeVisible();
    fireEvent.click(receipts.getByRole("button",{name:"查询原发送回执"}));await act(async()=>{});
    expect(desktop.readSelectedDiscoveryRunStatusNative).toHaveBeenCalledTimes(2);expect(desktop.confirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(1);
    expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();expect(desktop.confirmDiscoveryAdoptionNative).not.toHaveBeenCalled();expect(onRun).not.toHaveBeenCalled();expect(onWorkflow).not.toHaveBeenCalled();expect(onRefresh).not.toHaveBeenCalled();
  });
  it("发送期间父子两处停止按钮共用一次exact Stop，停止回执不解除确认锁、失败仍只核对原编号",async()=>{
    const f=setupSelectedFlow();let fail!:(reason:unknown)=>void, finishStop!:(v:{study_id:string;plan_review_digest:string;state:"stop_requested"})=>void;
    vi.mocked(desktop.confirmSelectedDiscoveryRunNative).mockReturnValueOnce(new Promise((_,reject)=>{fail=reject;}));
    vi.mocked(desktop.requestSelectedDiscoveryRunStopNative).mockReturnValueOnce(new Promise(resolve=>{finishStop=resolve;}));
    render(<AttentionHome workspace="/fixture/A" workspaceReady workflowError={false} onRun={vi.fn()} onWorkflow={vi.fn()} onRefresh={async()=>{}} runs={[]} instances={[]}/>);
    await openSelectedSignal(f);await fillSelectedPlan(f);fireEvent.click(screen.getByLabelText(consentLabel));fireEvent.click(screen.getByRole("button",{name:sendLabel}));
    const stopButtons=screen.getAllByRole("button",{name:"停止后续请求"});expect(stopButtons).toHaveLength(2);
    fireEvent.click(stopButtons[0]);fireEvent.click(stopButtons[1]);
    expect(desktop.requestSelectedDiscoveryRunStopNative).toHaveBeenCalledTimes(1);expect(desktop.requestSelectedDiscoveryRunStopNative).toHaveBeenCalledWith({study_id:f.study_id,plan_review_digest:f.expected.plan_review_digest});
    expect(screen.getByRole("button",{name:"刷新"})).toBeDisabled();expect(screen.getByRole("button",{name:"关闭核对"})).toBeDisabled();
    await act(async()=>finishStop({study_id:f.study_id,plan_review_digest:f.expected.plan_review_digest,state:"stop_requested"}));
    const row=within(screen.getByRole("region",{name:"原探索发送回执"}));expect(row.getByText(/不保证已经发出的请求停止处理或不产生费用/)).toBeVisible();
    expect(screen.getByRole("button",{name:"刷新"})).toBeDisabled();expect(row.getByRole("button",{name:"查询原发送回执"})).toBeDisabled();
    expect(row.getByText(/原发送请求正在等待结果/)).toBeVisible();expect(desktop.readSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();
    await act(async()=>fail(new Error("synthetic cancellation")));
    expect(row.getByText(/原发送结果尚待核对，不表示未发送/)).toBeVisible();expect(row.getByRole("button",{name:"查询原发送回执"})).toBeEnabled();
    expect(row.getByText(/不保证已经发出的请求停止处理或不产生费用/)).toBeVisible();expect(row.queryByRole("button",{name:"停止后续请求"})).toBeNull();
    expect(desktop.confirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(1);expect(desktop.requestSelectedDiscoveryRunStopNative).toHaveBeenCalledTimes(1);expect(desktop.readSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();
  });
  it("停止后的严格原scope资源回执只展示实测阶段，另阶段未知不写零、不估费用",async()=>{
    const f=setupSelectedFlow();let finish!:(v:DiscoveryNativeRunView)=>void;
    vi.mocked(desktop.confirmSelectedDiscoveryRunNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    vi.mocked(desktop.requestSelectedDiscoveryRunStopNative).mockResolvedValueOnce({study_id:f.study_id,plan_review_digest:f.expected.plan_review_digest,state:"not_running"});
    render(<AttentionHome workspace="/fixture/A" workspaceReady workflowError={false} onRun={vi.fn()} onWorkflow={vi.fn()} onRefresh={async()=>{}} runs={[]} instances={[]}/>);
    await openSelectedSignal(f);await fillSelectedPlan(f);fireEvent.click(screen.getByLabelText(consentLabel));fireEvent.click(screen.getByRole("button",{name:sendLabel}));
    const row=within(screen.getByRole("region",{name:"原探索发送回执"}));fireEvent.click(row.getByRole("button",{name:"停止后续请求"}));
    expect(await row.findByText(/本机未找到与原编号及原计划匹配的在途控制/)).toBeVisible();expect(screen.getByRole("button",{name:"刷新"})).toBeDisabled();
    const resources:DiscoveryNativeRunView["resources"]={verified_stage_count:1,cost_status:"unknown",stages:[{role_id:"discovery-planner",ordinal:1,input_token_cap:24000,output_token_cap:1500,usage_status:"verified",actual_input_tokens:90,actual_output_tokens:40,actual_total_tokens:130,request_elapsed_ms:512},{role_id:"discovery-reviewer",ordinal:2,input_token_cap:24000,output_token_cap:1500,usage_status:"unknown"}]};
    const stopped:DiscoveryNativeRunView={...f.receipt,state:"stopped",phase:"proposal_stopped",report_digest:undefined,resources};await act(async()=>finish(stopped));
    expect(row.getByText(/原探索已停止，保留原报告与回执/)).toBeVisible();expect(row.getByText(/已核验用量的阶段：1 \/ 2/)).toBeVisible();expect(row.getByText(/输入 90 \/ 输出 40 \/ 合计 130 Token/)).toBeVisible();expect(row.getByText(/该阶段用量未知，不将其记为零/)).toBeVisible();expect(row.getByText(/整体用量未知，不展示不完整合计/)).toBeVisible();expect(row.getByText(/费用状态：未知/)).toBeVisible();
    expect(desktop.requestSelectedDiscoveryRunStopNative).toHaveBeenCalledTimes(1);expect(desktop.confirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(1);expect(desktop.readSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();
    // 结构合法、proof匹配，但资源cap不等于原计划：只剥离资源，不误改已核实 stopped。
    const drift={...resources,stages:[{...resources.stages[0],input_token_cap:23999},resources.stages[1]]};
    vi.mocked(desktop.readSelectedDiscoveryRunStatusNative).mockResolvedValueOnce({...stopped,resources:drift});
    fireEvent.click(row.getByRole("button",{name:"查询原发送回执"}));
    expect(await row.findByText(/未取得可严格核验的原探索资源记录，不表示用量为零/)).toBeVisible();
    expect(row.getByText(/原探索已停止，保留原报告与回执/)).toBeVisible();expect(row.queryByText(/输入 90 \/ 输出 40 \/ 合计 130 Token/)).toBeNull();
    expect(desktop.confirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(1);expect(desktop.requestSelectedDiscoveryRunStopNative).toHaveBeenCalledTimes(1);
  });
  it("候选期限到达且发送未返回时，原ID与锁保持，迟到不重新展示材料或自动读取",async()=>{
    const f=setupSelectedFlow(2000);let finish!:(v:DiscoveryNativeRunView)=>void;
    vi.mocked(desktop.confirmSelectedDiscoveryRunNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    vi.mocked(desktop.requestSelectedDiscoveryRunStopNative).mockResolvedValueOnce({study_id:f.study_id,plan_review_digest:"sha256:"+"f".repeat(64),state:"stop_requested"});
    render(<AttentionHome workspace="/fixture/A" workspaceReady workflowError={false} onRun={vi.fn()} onWorkflow={vi.fn()} onRefresh={async()=>{}} runs={[]} instances={[]}/>);
    await openSelectedSignal(f);vi.useFakeTimers();
    try{
      await fillSelectedPlan(f);fireEvent.click(screen.getByLabelText(consentLabel));fireEvent.click(screen.getByRole("button",{name:sendLabel}));
      expect(desktop.confirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(1);expect(screen.getByRole("button",{name:"刷新"})).toBeDisabled();
      await act(async()=>vi.advanceTimersByTimeAsync(2100));
      expect(screen.queryByText("本机完整探索材料")).toBeNull();expect(screen.getByRole("button",{name:"刷新"})).toBeDisabled();
      const row=within(screen.getByRole("region",{name:"原探索发送回执"}));expect(row.getByText(f.study_id)).toBeVisible();
      await act(async()=>fireEvent.click(row.getByRole("button",{name:"停止后续请求"})));
      expect(row.getByText(/停止请求结果尚未核对/)).toBeVisible();expect(desktop.requestSelectedDiscoveryRunStopNative).toHaveBeenCalledWith({study_id:f.study_id,plan_review_digest:f.expected.plan_review_digest});
      expect(screen.getByRole("button",{name:"刷新"})).toBeDisabled();
      await act(async()=>finish(f.receipt));
      expect(screen.getByText(/原发送结果尚待核对，不表示未发送/)).toBeVisible();expect(screen.getByRole("button",{name:"查看原报告"})).toBeEnabled();
      expect(desktop.readSelectedDiscoveryRunStatusNative).not.toHaveBeenCalled();expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();expect(desktop.confirmSelectedDiscoveryRunNative).toHaveBeenCalledTimes(1);
    }finally{vi.useRealTimers();}
  });
});
