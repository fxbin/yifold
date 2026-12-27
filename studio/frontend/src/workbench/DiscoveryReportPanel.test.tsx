import { StrictMode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { desktop } from "../desktop/client";
import type { DiscoveryReviewView, DiscoveryAdoptionView, ExperimentOutcomeNativeView } from "../desktop/types";
import DiscoveryReportPanel from "./DiscoveryReportPanel";

const observed = vi.hoisted(() => ({choice: [] as (boolean|void)[], adoption: [] as (boolean|void)[], outcome: [] as (boolean|void)[], outcomeCallbacks: [] as {save:(value:boolean)=>boolean|void;changed:(value:ExperimentOutcomeNativeView)=>void}[], callbacks: [] as {save:(value:boolean)=>boolean|void;changed:(value:unknown)=>void}[]}));
vi.mock("../desktop/client", () => ({desktop: {readDiscoveryReportNative: vi.fn(), chooseDiscoveryNative: vi.fn()}}));
// 单独测试父级的数据范围和子组件接线；子级真实二次确认另有独立 DOM 套件。
vi.mock("./DiscoveryChoicePanel", () => ({default: ({report,onSaving,onChanged}: {report:DiscoveryReviewView;onSaving:(value:boolean)=>void|boolean;onChanged:(value:DiscoveryReviewView)=>void}) => <div data-testid="choice-child">
  {report.can_dismiss && <button onClick={()=>{if(onSaving(true)!==false){onChanged({...report,phase:"dismissed",choice_revision:report.choice_revision+1,choice_reason:"not_now",report_digest:"sha256:"+"b".repeat(64),can_dismiss:false,can_reopen:report.eligibility==="current"});onSaving(false);}}}>测试选择回执</button>}
  {report.can_reopen && <span>允许明确重开</span>}
  <button onClick={()=>observed.choice.push(onSaving(true))}>测试子级保存锁</button><button onClick={()=>observed.choice.push(onSaving(false))}>测试子级解除锁</button>
</div>}));
vi.mock("./DiscoveryAdoptionPanel", () => ({default: ({report,workspace,onSaving,onChanged}: {report:DiscoveryReviewView;workspace:string;onSaving:(value:boolean)=>void|boolean;onChanged:(receipt:DiscoveryAdoptionView)=>void}) => {
  const emit=()=>onChanged({id:report.id,workspace,workspace_hash:"sha256:"+"d".repeat(64),report_digest:report.report_digest!,state:"created",pick:1,choice_revision:report.choice_revision,task_id:"task_fixture",task_revision:1,task_state:"draft",plan_digest:"sha256:"+"e".repeat(64)});
  observed.callbacks.push({save:onSaving,changed: value=>onChanged(value as DiscoveryAdoptionView)});
  return <div data-testid="adoption-child"><span data-testid="adoption-workspace">{workspace}</span>
    <button onClick={()=>observed.adoption.push(onSaving(true))}>测试立项锁</button><button onClick={()=>observed.adoption.push(onSaving(false))}>测试立项解除锁</button>
    <button onClick={emit}>测试立项回执</button></div>;
}}));
vi.mock("./ExperimentOutcomePanel", () => ({default: ({workspace,onSaving,onChanged}: {workspace:string;onSaving:(value:boolean)=>void|boolean;onChanged:(value:ExperimentOutcomeNativeView)=>void}) => {
  observed.outcomeCallbacks.push({save:onSaving,changed:onChanged});
  return <div data-testid="outcome-child"><span data-testid="outcome-workspace">{workspace}</span>
    <button onClick={()=>observed.outcome.push(onSaving(true))}>测试复盘锁</button><button onClick={()=>observed.outcome.push(onSaving(false))}>测试复盘解除锁</button></div>;
}}));
const id="study_"+"a".repeat(64), second="study_"+"b".repeat(64);
const digest="sha256:"+"c".repeat(64);
const record=(c:string)=>"item_1_"+c.repeat(22);
const kinds=["intent","constraint","case","signal","counterexample"];
const refs=kinds.map((_,i)=>record(String(i)));
const stamp=new Date().toISOString();
function full(overrides:Partial<DiscoveryReviewView>={}):DiscoveryReviewView {
  const options=["纸面试验一","纸面试验二"].map(title=>({title,customer:"人工核对对象",claim:"低成本假设",experiment:"先纸面核对",success:"观察明确意愿",stop:"证据缺失则停止",case_id:refs[2],signal_id:refs[3]}));
  return {id,phase:"awaiting_choice",choice_revision:0,report_digest:digest,eligibility:"current",can_dismiss:true,can_reopen:false,
    input:{trial:"synthetic",evidence:kinds.map((kind,i)=>({id:refs[i],kind,text:i===2?"<script>私人历史材料</script>":"历史资料-"+kind,source:i===3?"https://example.org/private-history":undefined,recorded_at:stamp}))},
    options,reviews:options.map((o,i)=>({title:o.title,verdict:i===0?"test":"hold",objection:"历史反驳",gap:"缺少观察",counterexample_id:refs[4]})),...overrides};
}
function outcome(overrides:Partial<ExperimentOutcomeNativeView>={}):ExperimentOutcomeNativeView {
  const record_id=record("9");
  return {study_id:id,pick:1,report_digest:digest,workspace:"/fixture/canonical-one",workspace_hash:"sha256:"+"d".repeat(64),task_id:"task_1_"+"t".repeat(22),task_revision:7,task_state:"active",report_state:"reported",report_authority:"user_reported_unverified",
    report:{id:record_id,kind:"signal",text:"用户自述：合成复盘",created_at:stamp,expires_at:new Date(Date.now()+60_000).toISOString()},saved_record_id:record_id,...overrides};
}
function incomplete(idValue=id):DiscoveryReviewView {return {id:idValue,phase:"challenge_started",choice_revision:0,eligibility:"incomplete",can_dismiss:false,can_reopen:false,input:{trial:"",evidence:null},options:null,reviews:null};}
function mount(initialID?:string) {
  const onClose=vi.fn(),onSaving=vi.fn(),onChanged=vi.fn();
  return {...render(<DiscoveryReportPanel initialID={initialID} onClose={onClose} onSaving={onSaving} onChanged={onChanged}/>),onClose,onSaving,onChanged};
}
beforeEach(()=>{vi.resetAllMocks();observed.choice.length=0;observed.adoption.length=0;observed.callbacks.length=0;observed.outcome.length=0;observed.outcomeCallbacks.length=0;});
describe("原生探索报告只读查看",()=>{
  it("精确打开完整报告，历史材料折叠且纯文本，资格与历史审查分开",async()=>{
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(full({eligibility:"stale"}));
    const {container}=mount(id);
    expect(await screen.findByText("报告历史状态")).toBeVisible();
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(1);
    expect(desktop.readDiscoveryReportNative).toHaveBeenLastCalledWith(id);
    expect(screen.getByText(/当前资料已变化或无法核对/)).toBeVisible();
    expect(screen.getByText(/历史审查：建议人工小试/)).toBeVisible();
    expect(screen.getByText(/历史审查：待补证/)).toBeVisible();
    const privateText=screen.getByText("<script>私人历史材料</script>");
    expect(privateText).not.toBeVisible();
    fireEvent.click(screen.getByText("当时冻结的五类资料（历史记录）"));
    expect(privateText).toBeVisible();
    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("a[href]")).toBeNull();
    expect(screen.getByText(/https:\/\/example.org\/private-history/)).toBeVisible();
    expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();
  });
  it("StrictMode 重放挂载仍复用这次明确入口的唯一冷读请求",async()=>{
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(full());
    render(<StrictMode><DiscoveryReportPanel initialID={id} onClose={vi.fn()} onSaving={vi.fn()} onChanged={vi.fn()}/></StrictMode>);
    expect(await screen.findByText("报告历史状态")).toBeVisible();
    expect(vi.mocked(desktop.readDiscoveryReportNative).mock.calls).toEqual([[id]]);
  });
  it("手输精确编号才查询，编辑编号时丢弃旧请求，不自动重开搁置报告",async()=>{
    let finish!: (v:DiscoveryReviewView)=>void;
    vi.mocked(desktop.readDiscoveryReportNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;})).mockResolvedValueOnce(full({id:second,phase:"dismissed",choice_revision:1,choice_reason:"not_now",can_dismiss:false,can_reopen:true}));
    mount();
    const field=screen.getByLabelText("精确报告编号（study_id）"), button=screen.getByRole("button",{name:"查看此报告"});
    expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();
    fireEvent.change(field,{target:{value:"study_../other"}});
    expect(button).toBeDisabled();
    fireEvent.change(field,{target:{value:id}}); fireEvent.click(button);
    fireEvent.change(field,{target:{value:second}}); fireEvent.click(button);
    expect(await screen.findByText(/已搁置 · 选择修订 1/)).toBeVisible();
    await act(async()=>finish(full()));
    expect(screen.getByText(/已搁置 · 选择修订 1/)).toBeVisible();
    expect(screen.queryByText(/待人工选择 · 选择修订 0/)).toBeNull();
    expect(vi.mocked(desktop.readDiscoveryReportNative).mock.calls).toEqual([[id],[second]]);
    expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();
  });
  it("部分报告只展示阶段，错身份、错引用和矛盾资格均失败关闭",async()=>{
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(incomplete()); mount(id);
    expect(await screen.findByText(/审查阶段已开始 · 选择修订 0/)).toBeVisible();
    expect(screen.getByText(/没有完整的提案和独立审查/)).toBeVisible();
    expect(screen.queryByTestId("choice-child")).toBeNull();
    for(const bad of [full({id:second}),full({report_digest:"bad"}),full({can_reopen:true}),{...full(),options:[{...full().options![0],case_id:refs[0]},full().options![1]]}]){
      vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(bad);
      fireEvent.click(screen.getByRole("button",{name:"查看此报告"}));
      expect(await screen.findByRole("alert")).toHaveTextContent("报告目前无法核对");
      expect(screen.queryByText("纸面试验一",{exact:false})).toBeNull();
      expect(screen.queryByTestId("choice-child")).toBeNull();
    }
  });
  it("接收子级已核验选择后保持历史报告，不重复查询；保存锁住切换与关闭",async()=>{
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(full());
    const {onChanged,onSaving,onClose}=mount(id);
    fireEvent.click(await screen.findByRole("button",{name:"测试子级保存锁"}));
    expect(onSaving).toHaveBeenCalledWith(true);
    expect(screen.getByLabelText("精确报告编号（study_id）")).toBeDisabled();
    expect(screen.getByRole("button",{name:"关闭报告"})).toBeDisabled();
    fireEvent.click(screen.getByRole("button",{name:"关闭报告"})); expect(onClose).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button",{name:"测试子级解除锁"}));
    fireEvent.click(screen.getByRole("button",{name:"测试选择回执"}));
    expect(screen.getByText(/已搁置 · 选择修订 1/)).toBeVisible();
    expect(screen.getByText("允许明确重开")).toBeVisible();
    expect(onChanged).toHaveBeenCalledTimes(1);
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(1);
  });
  it("未核实工作区不开放立项；切换到明确项目重置子级范围，历史仍可见",async()=>{
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(full());
    const callbacks={onClose:vi.fn(),onSaving:vi.fn(),onChanged:vi.fn(),onAdoptionChanged:vi.fn()};
    const {rerender}=render(<DiscoveryReportPanel initialID={id} workspace="/fixture/one" workspaceReady={false} {...callbacks}/>);
    expect(await screen.findByText(/历史审查：建议人工小试/)).toBeVisible();
    expect(screen.getByText(/请先选择并核实当前项目/)).toBeVisible();
    expect(screen.queryByTestId("adoption-child")).toBeNull();
    rerender(<DiscoveryReportPanel initialID={id} workspace="/fixture/one" workspaceReady {...callbacks}/>);
    const child=screen.getByTestId("adoption-child");
    expect(screen.getByTestId("adoption-workspace")).toHaveTextContent("/fixture/one");
    rerender(<DiscoveryReportPanel initialID={id} workspace="/fixture/two" workspaceReady {...callbacks}/>);
    expect(screen.getByTestId("adoption-workspace")).toHaveTextContent("/fixture/two");
    expect(screen.getByTestId("adoption-child")).not.toBe(child);
    expect(screen.getByText(/历史审查：建议人工小试/)).toBeVisible();
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(1);
  });
  it("选择和立项共享同步 owner 锁，非持有者不能领取或解除",async()=>{
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(full());
    const onSaving=vi.fn();
    render(<DiscoveryReportPanel initialID={id} workspace="/fixture/one" workspaceReady onClose={vi.fn()} onSaving={onSaving} onChanged={vi.fn()}/>);
    fireEvent.click(await screen.findByRole("button",{name:"测试子级保存锁"}));
    // 模拟同帧错误调用，即使子级没遵循 disabled 仍被同步锁阻止。
    fireEvent.click(screen.getByRole("button",{name:"测试立项锁"}));
    fireEvent.click(screen.getByRole("button",{name:"测试立项解除锁"}));
    expect(observed.choice).toEqual([true]); expect(observed.adoption).toEqual([false,false]);
    expect(screen.getByRole("button",{name:"关闭报告"})).toBeDisabled();
    fireEvent.click(screen.getByRole("button",{name:"测试子级解除锁"}));
    fireEvent.click(screen.getByRole("button",{name:"测试立项锁"}));
    fireEvent.click(screen.getByRole("button",{name:"测试子级保存锁"}));
    expect(observed.choice).toEqual([true,true,false]); expect(observed.adoption).toEqual([false,false,true]);
    fireEvent.click(screen.getByRole("button",{name:"测试立项解除锁"}));
    expect(onSaving.mock.calls).toEqual([[true],[false],[true],[false]]);
    expect(screen.getByRole("button",{name:"关闭报告"})).toBeEnabled();
  });
  it("明确立项回执后只冷读同报告、更新历史，保留原回执子面板",async()=>{
    const adopted=full({phase:"adopted",eligibility:"historical",can_dismiss:false});
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(full()).mockResolvedValueOnce(adopted);
    const onAdoptionChanged=vi.fn(),onChanged=vi.fn();
    render(<DiscoveryReportPanel initialID={id} workspace="/fixture/one" workspaceReady onClose={vi.fn()} onSaving={vi.fn()} onChanged={onChanged} onAdoptionChanged={onAdoptionChanged}/>);
    const child=await screen.findByTestId("adoption-child");
    fireEvent.click(screen.getByRole("button",{name:"测试立项锁"}));
    const current=observed.callbacks[observed.callbacks.length-1];
    // 子级已核验原别名工作区与 preview 的规范路径；父级不能要求这两个字符串完全相同。
    act(()=>current.changed({id,workspace:"/fixture/canonical-one",workspace_hash:"sha256:"+"d".repeat(64),report_digest:digest,state:"created",pick:1,choice_revision:0}));
    fireEvent.click(screen.getByRole("button",{name:"测试立项解除锁"}));
    expect(await screen.findByText(/曾记录立项 · 选择修订/)).toBeVisible();
    expect(screen.getByTestId("adoption-child")).toBe(child);
    expect(onAdoptionChanged).toHaveBeenCalledTimes(1);
    expect(onChanged).not.toHaveBeenCalled();
    expect(vi.mocked(desktop.readDiscoveryReportNative).mock.calls).toEqual([[id],[id]]);
  });
  it("A→B→A 后旧所有者不能回填原立项回执或夺取新锁",async()=>{
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(full());
    const callbacks={onClose:vi.fn(),onSaving:vi.fn(),onChanged:vi.fn(),onAdoptionChanged:vi.fn()};
    const {rerender}=render(<DiscoveryReportPanel initialID={id} workspace="/fixture/one" workspaceReady {...callbacks}/>);
    await screen.findByTestId("adoption-child");
    const previous=observed.callbacks[observed.callbacks.length-1];
    act(()=>{expect(previous.save(true)).toBe(true);});
    rerender(<DiscoveryReportPanel initialID={id} workspace="/fixture/two" workspaceReady {...callbacks}/>);
    rerender(<DiscoveryReportPanel initialID={id} workspace="/fixture/one" workspaceReady {...callbacks}/>);
    const current=observed.callbacks[observed.callbacks.length-1];
    act(()=>previous.changed({id,workspace:"/fixture/one",workspace_hash:"sha256:"+"d".repeat(64),report_digest:digest,state:"created",pick:1,choice_revision:0}));
    expect(callbacks.onAdoptionChanged).not.toHaveBeenCalled();
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(1);
    act(()=>{expect(previous.save(false)).toBe(true);expect(previous.save(true)).toBe(false);expect(current.save(true)).toBe(true);expect(previous.save(false)).toBe(false);});
    expect(screen.getByRole("button",{name:"关闭报告"})).toBeDisabled();
    act(()=>{expect(current.save(false)).toBe(true);});
  });
  it("仅已立项完整报告+明确当前项目挂载复盘，三 owner 同步互锁且精确回执才上报",async()=>{
    const adopted=full({phase:"adopted",eligibility:"historical",can_dismiss:false});
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(full()).mockResolvedValueOnce(adopted);
    const callbacks={onClose:vi.fn(),onSaving:vi.fn(),onChanged:vi.fn(),onAdoptionChanged:vi.fn(),onOutcomeChanged:vi.fn()};
    const {rerender}=render(<DiscoveryReportPanel initialID={id} workspace="/fixture/one" workspaceReady {...callbacks}/>);
    await screen.findByTestId("adoption-child");
    expect(screen.queryByTestId("outcome-child")).toBeNull();
    fireEvent.click(screen.getByRole("button",{name:"查看此报告"}));
    expect(await screen.findByTestId("outcome-child")).toBeVisible();
    rerender(<DiscoveryReportPanel initialID={id} workspace="/fixture/one" workspaceReady={false} {...callbacks}/>);
    expect(screen.queryByTestId("outcome-child")).toBeNull();
    expect(screen.getByText(/曾记录立项/)).toBeVisible();
    rerender(<DiscoveryReportPanel initialID={id} workspace="/fixture/one" workspaceReady {...callbacks}/>);
    const current=observed.outcomeCallbacks[observed.outcomeCallbacks.length-1];
    act(()=>{expect(current.save(true)).toBe(true);});
    fireEvent.click(screen.getByRole("button",{name:"测试立项锁"}));
    fireEvent.click(screen.getByRole("button",{name:"测试子级保存锁"}));
    fireEvent.click(screen.getByRole("button",{name:"测试立项解除锁"}));
    expect(observed.adoption).toEqual([false,false]);expect(observed.choice).toEqual([false]);
    expect(screen.getByRole("button",{name:"关闭报告"})).toBeDisabled();
    act(()=>{current.changed(outcome({study_id:second}));current.changed(outcome({saved_record_id:record("8")}));current.changed(outcome({pick:2}));});
    expect(callbacks.onOutcomeChanged).not.toHaveBeenCalled();
    const exact=outcome();act(()=>current.changed(exact));
    expect(callbacks.onOutcomeChanged).toHaveBeenCalledTimes(1);expect(callbacks.onOutcomeChanged).toHaveBeenCalledWith(exact);
    act(()=>{expect(current.save(false)).toBe(true);});
    expect(screen.getByRole("button",{name:"关闭报告"})).toBeEnabled();
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(2); // 父不自动重读、执行或重新探索
  });
  it("复盘 A→B→A 迟到回执及旧 owner 释放仅影响原锁，不更新新选择",async()=>{
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(full({phase:"adopted",eligibility:"historical",can_dismiss:false}));
    const callbacks={onClose:vi.fn(),onSaving:vi.fn(),onChanged:vi.fn(),onOutcomeChanged:vi.fn()};
    const {rerender}=render(<DiscoveryReportPanel initialID={id} workspace="/fixture/one" workspaceReady {...callbacks}/>);
    await screen.findByTestId("outcome-child");
    const previous=observed.outcomeCallbacks[observed.outcomeCallbacks.length-1];
    act(()=>{expect(previous.save(true)).toBe(true);});
    rerender(<DiscoveryReportPanel initialID={id} workspace="/fixture/two" workspaceReady {...callbacks}/>);
    rerender(<DiscoveryReportPanel initialID={id} workspace="/fixture/one" workspaceReady {...callbacks}/>);
    const current=observed.outcomeCallbacks[observed.outcomeCallbacks.length-1];
    act(()=>{previous.changed(outcome());expect(previous.save(false)).toBe(true);expect(previous.save(true)).toBe(false);expect(current.save(true)).toBe(true);expect(previous.save(false)).toBe(false);});
    expect(callbacks.onOutcomeChanged).not.toHaveBeenCalled();
    expect(screen.getByRole("button",{name:"关闭报告"})).toBeDisabled();
    act(()=>{current.changed(outcome());expect(current.save(false)).toBe(true);});
    expect(callbacks.onOutcomeChanged).toHaveBeenCalledTimes(1);
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(1);
  });
  it("旧工作区迟到回执不能更新新工作区的报告或摘要",async()=>{
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(full());
    const callbacks={onClose:vi.fn(),onSaving:vi.fn(),onChanged:vi.fn(),onAdoptionChanged:vi.fn()};
    const {rerender}=render(<DiscoveryReportPanel initialID={id} workspace="/fixture/one" workspaceReady {...callbacks}/>);
    await screen.findByTestId("adoption-child");
    const old=observed.callbacks[observed.callbacks.length-1];
    act(()=>{old.save(true);});
    rerender(<DiscoveryReportPanel initialID={id} workspace="/fixture/two" workspaceReady {...callbacks}/>);
    act(()=>old.changed({id,workspace:"/fixture/one",workspace_hash:"sha256:"+"d".repeat(64),report_digest:digest,state:"created",pick:1,choice_revision:0}));
    expect(callbacks.onAdoptionChanged).not.toHaveBeenCalled();
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(1);
    act(()=>{old.save(false);});
    expect(screen.getByTestId("adoption-workspace")).toHaveTextContent("/fixture/two");
    expect(screen.queryByText(/曾记录立项/)).toBeNull();
  });
});
