import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";
import {act,cleanup,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {AttentionView,DiscoveryAdoptionHistory,DiscoveryReviewView} from "../desktop/types";
import HistoryPanel from "./DiscoveryAdoptionHistoryPanel";
import AttentionHome from "./AttentionHome";

vi.mock("../desktop/client",()=>({desktop:{
  nativeDiscoveryAdoptionHistoryAvailable:vi.fn(),listDiscoveryAdoptionHistoryNative:vi.fn(),nativeDiscoveryReviewAvailable:vi.fn(),nativeSignalReviewAvailable:vi.fn(),
  readAttention:vi.fn(),readDiscoveryReportNative:vi.fn(),readDiscoveryAdoptionStatusNative:vi.fn(),readDiscoveryOutcomeNative:vi.fn(),
  previewDiscoveryAdoptionNative:vi.fn(),confirmDiscoveryAdoptionNative:vi.fn(),chooseDiscoveryNative:vi.fn(),previewDiscoveryOutcomeNative:vi.fn(),confirmDiscoveryOutcomeNative:vi.fn(),
  confirmSelectedDiscoveryRunNative:vi.fn(),
}}));
const ws="/synthetic-adopted",other="/synthetic-other",study=(c:string)=>"study_"+c.repeat(64),task=(c:string)=>"task_1_"+c.repeat(22),sha=(c:string)=>"sha256:"+c.repeat(64);
const a=study("a"),b=study("b");
const row=(c:string,title:string,state:DiscoveryAdoptionHistory["entries"][number]["task_state"],choice_revision=0)=>({study_id:study(c),task_id:task(c),pick:1 as const,choice_revision,report_digest:sha(c),title,task_revision:3,task_state:state});
const observed=(workspace=ws):DiscoveryAdoptionHistory=>({workspace,workspace_hash:sha("9"),coverage:"complete",entries:[row("a","旧书义卖小试","active"),{...row("b","访谈复盘","completed",2),pick:2}],gaps:[]});
const empty:AttentionView={at:new Date().toISOString(),issues:[],opportunities:[],agenda:[],mandates:[],gaps:[]};
const button=(s:string)=>screen.getByRole("button",{name:s});
const load=()=>fireEvent.click(button("查看本工作区已立项实验"));
const select=(s:string)=>button("查看原报告："+s);
const panel=(disabled=false)=>{
  const onOpenReport=vi.fn();
  return {...render(<HistoryPanel workspace={ws} disabled={disabled} onOpenReport={onOpenReport}/>),onOpenReport};
};
function deferred<T>(){let resolve!:(value:T)=>void;return {promise:new Promise<T>(r=>{resolve=r;}),resolve};}
let data:DiscoveryAdoptionHistory;
beforeEach(()=>{
  vi.resetAllMocks();data=observed();
  vi.mocked(desktop.nativeDiscoveryAdoptionHistoryAvailable).mockReturnValue(true);
  vi.mocked(desktop.nativeDiscoveryReviewAvailable).mockReturnValue(true);
  vi.mocked(desktop.readAttention).mockResolvedValue(empty);
  vi.mocked(desktop.listDiscoveryAdoptionHistoryNative).mockImplementation(async()=>data);
});
afterEach(cleanup);

describe("明确读取本工作区已立项实验",()=>{
  it("不自动读取或选中；手点一次只列真实窄元数据，选择只打开原报告编号",async()=>{
    const v=panel();expect(desktop.listDiscoveryAdoptionHistoryNative).not.toHaveBeenCalled();load();
    expect(await screen.findByText("旧书义卖小试")).toBeVisible();
    expect(desktop.listDiscoveryAdoptionHistoryNative).toHaveBeenCalledTimes(1);
    expect(desktop.listDiscoveryAdoptionHistoryNative).toHaveBeenCalledWith({workspace:ws});
    expect(screen.getByText(/原选项 1 · 可安排（不表示执行中）/)).toBeVisible();
    expect(screen.getByText(/原选项 2 · 已完成（任务状态）/)).toBeVisible();
    expect(screen.getByText(/不证明已复盘、试验有效或产生收益/)).toBeVisible();
    expect(v.onOpenReport).not.toHaveBeenCalled();expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();fireEvent.click(select(b));
    expect(v.onOpenReport).toHaveBeenCalledTimes(1);expect(v.onOpenReport).toHaveBeenCalledWith(b);
    expect(desktop.readDiscoveryOutcomeNative).not.toHaveBeenCalled();expect(desktop.confirmDiscoveryAdoptionNative).not.toHaveBeenCalled();expect(desktop.confirmSelectedDiscoveryRunNative).not.toHaveBeenCalled();
  });
  it("部分/不可用不等同无立项；完整空单独明确",async()=>{
    panel();data={...data,coverage:"partial",entries:[data.entries[0]],gaps:["invalid_receipt","results_limit"]};load();
    expect(await screen.findByText(/部分覆盖，仍可能存在未展示的立项/)).toBeVisible();expect(select(a)).toBeEnabled();expect(screen.getByText(/最多展示12项/)).toBeVisible();expect(screen.queryByText(/没有可展示的已立项实验/)).toBeNull();
    data={...data,coverage:"unavailable",entries:[],gaps:["root_unavailable"]};fireEvent.click(button("重新读取本工作区已立项实验"));
    expect(await screen.findByText(/不能当成没有立项/)).toBeVisible();expect(screen.queryByText(/没有可展示的已立项实验/)).toBeNull();expect(screen.queryByRole("button",{name:/查看原报告：/})).toBeNull();
    data={...data,coverage:"complete",entries:[],gaps:[]};fireEvent.click(button("重新读取本工作区已立项实验"));expect(await screen.findByText(/没有可展示的已立项实验/)).toBeVisible();
  });
  it.each(["wrong workspace","bad workspace hash","extra top","unknown gap","unsorted gap","duplicate gap","complete gap","partial empty gap","unavailable rows","oversize","extra row","zero study","bad study","task id","duplicate task","duplicate study","order","pick","odd choice revision","unsafe choice revision","zero task revision","bad report digest","unknown task state","bad title","long title"])("拒绝异常结果 %s",async which=>{
    const r=data.entries[0];
    switch(which){
      case "wrong workspace":data.workspace=other;break;
      case "bad workspace hash":data.workspace_hash=sha("0");break;
      case "extra top":Object.assign(data,{body:"不得展示的正文"});break;
      case "unknown gap":data.coverage="partial";Object.assign(data,{gaps:["raw-secret"]});break;
      case "unsorted gap":data.coverage="partial";data.gaps=["study_limit","root_limit"];break;
      case "duplicate gap":data.coverage="partial";data.gaps=["root_limit","root_limit"];break;
      case "complete gap":data.gaps=["root_limit"];break;
      case "partial empty gap":data.coverage="partial";break;
      case "unavailable rows":data.coverage="unavailable";data.gaps=["root_unavailable"];break;
      case "oversize":data.entries=Array.from({length:13},(_,i)=>row((i+1).toString(16),"超量","active"));break;
      case "extra row":Object.assign(r,{secret:"不得展示的正文"});break;
      case "zero study":r.study_id=study("0");break;
      case "bad study":r.study_id=a+"\n";break;
      case "task id":r.task_id=task("a")+"\n";break;
      case "duplicate task":data.entries[1].task_id=r.task_id;break;
      case "duplicate study":data.entries[1].study_id=r.study_id;break;
      case "order":data.entries.reverse();break;
      case "pick":Object.assign(r,{pick:3});break;
      case "odd choice revision":r.choice_revision=1;break;
      case "unsafe choice revision":r.choice_revision=Number.MAX_SAFE_INTEGER+1;break;
      case "zero task revision":r.task_revision=0;break;
      case "bad report digest":r.report_digest=sha("a")+"\n";break;
      case "unknown task state":Object.assign(r,{task_state:"running"});break;
      case "bad title":r.title="不得展示的正文\u202E";break;
      case "long title":r.title="长".repeat(400);break;
    }
    const v=panel();load();expect(await screen.findByRole("alert")).toHaveTextContent(/无法核对.*原报告编号/);
    expect(screen.queryByRole("button",{name:/查看原报告：/})).toBeNull();expect(screen.queryByText("旧书义卖小试")).toBeNull();
    expect(screen.queryByText("不得展示的正文")).toBeNull();expect(v.onOpenReport).not.toHaveBeenCalled();
  });
  it("在途重复点击仅一次，A→B→A旧结果丢弃，之后仍需手点",async()=>{
    const pending=deferred<DiscoveryAdoptionHistory>();
    vi.mocked(desktop.listDiscoveryAdoptionHistoryNative).mockReturnValueOnce(pending.promise);
    const v=panel();load();load();expect(desktop.listDiscoveryAdoptionHistoryNative).toHaveBeenCalledTimes(1);
    v.rerender(<HistoryPanel workspace={other} disabled={false} onOpenReport={v.onOpenReport}/>);
    v.rerender(<HistoryPanel workspace={ws} disabled={false} onOpenReport={v.onOpenReport}/>);
    await act(async()=>pending.resolve(data));
    expect(screen.queryByText("旧书义卖小试")).toBeNull();expect(v.onOpenReport).not.toHaveBeenCalled();expect(desktop.listDiscoveryAdoptionHistoryNative).toHaveBeenCalledTimes(1);
    load();expect(await screen.findByText("旧书义卖小试")).toBeVisible();expect(desktop.listDiscoveryAdoptionHistoryNative).toHaveBeenCalledTimes(2);
  });
  it("操作忙期间丢弃在途结果，恢复后无自动读取",async()=>{
    const old=deferred<DiscoveryAdoptionHistory>();vi.mocked(desktop.listDiscoveryAdoptionHistoryNative).mockReturnValueOnce(old.promise);
    const v=panel();load();v.rerender(<HistoryPanel workspace={ws} disabled onOpenReport={v.onOpenReport}/>);
    await act(async()=>old.resolve(data));expect(screen.queryByText("旧书义卖小试")).toBeNull();expect(button("查看本工作区已立项实验")).toBeDisabled();
    v.rerender(<HistoryPanel workspace={ws} disabled={false} onOpenReport={v.onOpenReport}/>);
    expect(desktop.listDiscoveryAdoptionHistoryNative).toHaveBeenCalledTimes(1);expect(v.onOpenReport).not.toHaveBeenCalled();load();await screen.findByText("旧书义卖小试");
  });
  it("明确刷新使旧列表不可选择；错误不自动重试；已核列表在忙时不能选择",async()=>{
    const v=panel();load();await screen.findByText("旧书义卖小试");
    v.rerender(<HistoryPanel workspace={ws} disabled onOpenReport={v.onOpenReport}/>);expect(select(a)).toBeDisabled();fireEvent.click(select(a));expect(v.onOpenReport).not.toHaveBeenCalled();
    v.rerender(<HistoryPanel workspace={ws} disabled={false} onOpenReport={v.onOpenReport}/>);
    const pending=deferred<DiscoveryAdoptionHistory>();vi.mocked(desktop.listDiscoveryAdoptionHistoryNative).mockReturnValueOnce(pending.promise);
    fireEvent.click(button("重新读取本工作区已立项实验"));expect(screen.queryByRole("button",{name:/查看原报告：/})).toBeNull();
    await act(async()=>pending.resolve({...data,workspace:other}));
    expect(await screen.findByRole("alert")).toBeVisible();expect(desktop.listDiscoveryAdoptionHistoryNative).toHaveBeenCalledTimes(2);
    load();await screen.findByText("旧书义卖小试");
  });
});

function report():DiscoveryReviewView{
  const records=["intent","constraint","case","signal","counterexample"].map((kind,i)=>({id:"item_1_"+String(i).repeat(22),kind,text:"合成-"+kind,recorded_at:empty.at}));
  const options=["旧书义卖小试","另一小试"].map(title=>({title,customer:"合成对象",claim:"合成假设",experiment:"人工试验",success:"观察结果",stop:"停止条件",case_id:records[2].id,signal_id:records[3].id}));
  return {id:a,phase:"adopted",choice_revision:0,report_digest:sha("a"),eligibility:"historical",can_dismiss:false,can_reopen:false,input:{trial:"synthetic",evidence:records},options,reviews:options.map(o=>({title:o.title,verdict:"test",objection:"反例",gap:"缺口",counterexample_id:records[4].id}))};
}
function today(ready=true,workspace=ws){
  const props={workspace,workspaceReady:ready,workflowError:false,runs:[],instances:[],onRun:vi.fn(),onWorkflow:vi.fn(),onRefresh:vi.fn(async()=>{})};
  return {...render(<AttentionHome {...props}/>),props};
}
describe("真实今日关注入口",()=>{
  it("从已立项索引选择原编号只读取真实原报告，复盘仍单独人工核对",async()=>{
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValue(report());today();
    expect(desktop.listDiscoveryAdoptionHistoryNative).not.toHaveBeenCalled();expect(button("按编号查看历史报告")).toBeVisible();
    load();await screen.findByText("旧书义卖小试");expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();
    fireEvent.click(select(a));expect(await screen.findByText(/曾记录立项 · 选择修订 0/)).toBeVisible();
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(1);expect(desktop.readDiscoveryReportNative).toHaveBeenCalledWith(a);
    expect(desktop.readDiscoveryOutcomeNative).not.toHaveBeenCalled();expect(desktop.readDiscoveryAdoptionStatusNative).not.toHaveBeenCalled();
    expect(desktop.confirmDiscoveryAdoptionNative).not.toHaveBeenCalled();expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();
    expect(screen.getByRole("button",{name:"核对原试验复盘"})).toBeVisible();
  });
  it("不具新native能力或未确认workspace时，保留原手输入口，不查索引",async()=>{
    vi.mocked(desktop.nativeDiscoveryAdoptionHistoryAvailable).mockReturnValue(false);const v=today();
    await screen.findByText(/尚无委托/);
    expect(screen.queryByRole("button",{name:"查看本工作区已立项实验"})).toBeNull();expect(button("按编号查看历史报告")).toBeVisible();
    v.unmount();vi.mocked(desktop.nativeDiscoveryAdoptionHistoryAvailable).mockReturnValue(true);today(false);
    await screen.findByText(/尚无委托/);
    expect(screen.queryByRole("button",{name:"查看本工作区已立项实验"})).toBeNull();expect(button("按编号查看历史报告")).toBeVisible();
    expect(desktop.listDiscoveryAdoptionHistoryNative).not.toHaveBeenCalled();
  });
});
