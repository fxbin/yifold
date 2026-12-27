import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";
import {act,cleanup,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {AttentionView,NativeTodoItem,NativeTodoList,NativeTodoReminderHistory,NativeTodoReminderPreview,NativeTodoReminderView} from "../desktop/types";
import AttentionHome from "./AttentionHome";

vi.mock("../desktop/client",()=>({desktop:Object.fromEntries([
  "nativePersonalTodosAvailable","nativePersonalTodoReminderAvailable","nativePersonalTodoReminderHistoryAvailable","nativePersonalTodoReminderWaitAvailable","nativePersonalTodoReminderAckAvailable",
  "nativeSignalReviewAvailable","nativeDiscoveryReviewAvailable","readAttention","listPersonalTodosNative","previewPersonalTodoReminderNative","confirmPersonalTodoReminderNative","readPersonalTodoReminderStatusNative",
  "checkPersonalTodoReminderNative","controlPersonalTodoReminderNative","listPersonalTodoReminderHistoryNative","listPersonalTodoReminderWaitHistoryNative","previewPersonalTodoReminderWaitNative","startPersonalTodoReminderWaitNative","readPersonalTodoReminderWaitStatusNative","requestPersonalTodoReminderWaitStopNative","readPersonalTodoReminderAckStatusNative","confirmPersonalTodoReminderAckNative","previewPersonalTodoReminderAckNative","confirmPersonalTodoCompleteNative",
].map(key=>[key,vi.fn()]))}));
const mid=(c:string)=>"mandate_1_"+c.repeat(22),item=(c:string)=>"item_1_"+c.repeat(22),a=mid("a"),b=mid("b"),sha=(c:string)=>"sha256:"+c.repeat(64);
let t:number,A:NativeTodoReminderView,B:NativeTodoReminderView,row:NativeTodoItem,list:NativeTodoList,plan:NativeTodoReminderPreview;
const iso=(n:number)=>new Date(n).toISOString();
function due(id:string,title:string){return {id:"native-todo-reminder-"+id,title,status:"due",detail:"原授权 · 到期可能需要核对"};}
function pending(id:string,title:string){return {id:"native-todo-reminder-"+id,title,status:"check_host",detail:"原授权待核对"};}
function attention():AttentionView{return {at:iso(t),issues:[pending(b,"原结果未确认")],mandates:[due(a,"原授权到期")],opportunities:[],agenda:[],gaps:[]};}
function nativeView(id:string,record:string,reminder:string):NativeTodoReminderView{return {mandate_id:id,status:"checked",record_id:record,reminder_id:reminder,created_at:iso(t-5000),due_at:iso(t-3000),until:iso(t+86400000-5000),updated_at:iso(t-5000),revision:1,state:"armed",phase:"due"};}
const btn=(s:string)=>screen.getByRole("button",{name:s});
const locate=(id:string)=>btn("定位原提醒授权："+id);
const field=()=>screen.getByLabelText("原逾期提醒授权编号");
const read=()=>fireEvent.click(btn("只读核对原提醒授权"));
const writeId=(id:string)=>fireEvent.change(field(),{target:{value:id}});
const checkCalls=()=>[desktop.checkPersonalTodoReminderNative,desktop.controlPersonalTodoReminderNative,desktop.confirmPersonalTodoReminderNative,desktop.startPersonalTodoReminderWaitNative,desktop.confirmPersonalTodoReminderAckNative,desktop.confirmPersonalTodoCompleteNative];
function noWrites(){for(const f of checkCalls())expect(f).not.toHaveBeenCalled();}
const props=()=>({workspace:"/synthetic",workspaceReady:true,workflowError:false,runs:[],instances:[],onRun:vi.fn(),onWorkflow:vi.fn(),onRefresh:vi.fn(async()=>{})});
async function mount(){const p=props();const v=render(<AttentionHome {...p}/>);await screen.findByRole("button",{name:"定位原提醒授权："+a});return {...v,props:p};}
function defer<T>(){let resolve!:(value:T)=>void;return {promise:new Promise<T>(r=>{resolve=r;}),resolve};}
beforeEach(()=>{
  vi.resetAllMocks();t=Date.now();A=nativeView(a,item("a"),item("x"));B=nativeView(b,item("b"),item("y"));
  row={id:item("a"),text:"社区义卖回访",state:"open",displayable:true,can_complete:true,created_at:iso(t-10000),due_at:A.due_at};
  list={status:"checked",base_digest:sha("a"),items:[row]};
  plan={status:"reviewable",base_digest:list.base_digest,record_id:row.id,duration_hours:24,mandate_id:a,reminder_id:A.reminder_id,record_digest:sha("b"),review_digest:sha("c"),created_at:A.created_at,due_at:A.due_at,until:A.until,valid_until:iso(t-5000+300000),record:row};
  vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodoReminderAvailable).mockReturnValue(true);
  vi.mocked(desktop.readAttention).mockImplementation(async()=>attention());vi.mocked(desktop.listPersonalTodosNative).mockResolvedValue(list);
  vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockImplementation(async id=>id===a?A:B);
  vi.mocked(desktop.previewPersonalTodoReminderNative).mockResolvedValue(plan);
});
afterEach(cleanup);

describe("今日关注定位原本机提醒授权",()=>{
  it("已到期普通 row 点击仅填写精准编号并聚焦；继续明确只读一次，无自动操作",async()=>{
    await mount();expect(field()).toHaveValue("");expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();
    const oldInput=field();fireEvent.click(locate(a));expect(field()).toBe(oldInput);expect(field()).toHaveValue(a);expect(field()).toHaveFocus();
    expect(screen.getByText(/已定位原提醒授权，仅填写编号/)).toBeVisible();expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();noWrites();
    expect(screen.queryByRole("button",{name:"本次手动检查逾期"})).toBeNull();
    read();await screen.findByText("当前状态 / 修订");expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledWith(a);noWrites();
    expect(btn("本次手动检查逾期")).toBeEnabled();
  });
  it("原未知结果 locator 仍须人工冷读，真实pending不显示检查、撤回或已阅",async()=>{
    vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockResolvedValueOnce({...B,status:"unconfirmed",state:"pending",phase:"pending",revision:2,reminder_created_at:iso(t-1000),updated_at:iso(t-1000),reminder_observation:"unconfirmed"});
    await mount();fireEvent.click(locate(b));expect(field()).toHaveValue(b);expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();
    read();await screen.findByText("原检查结果仍未确认；不能再次检查或控制。");expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledWith(b);
    expect(screen.queryByRole("button",{name:"本次手动检查逾期"})).toBeNull();expect(screen.queryByRole("button",{name:"撤回提醒授权"})).toBeNull();noWrites();
  });
  it("同编号重复定位或换编号均作废旧已核状态与已选动作，保留原组件",async()=>{
    await mount();fireEvent.click(locate(a));read();await screen.findByText("当前状态 / 修订");fireEvent.click(btn("本次手动检查逾期"));
    expect(btn("确认本次手动检查逾期（仅本机）")).toBeVisible();fireEvent.click(locate(a));expect(field()).toHaveValue(a);
    expect(screen.queryByRole("button",{name:"确认本次手动检查逾期（仅本机）"})).toBeNull();
    expect(screen.queryByText("当前状态 / 修订")).toBeNull();expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);
    fireEvent.click(locate(b));expect(field()).toHaveValue(b);expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);noWrites();
  });
  it("定位取消尚未登记的旧待办授权预览与同意，但不影响原已读清单",async()=>{
    await mount();fireEvent.click(btn("读取本机待办"));await screen.findByRole("button",{name:"设置逾期本机提醒："+row.id});
    fireEvent.click(btn("设置逾期本机提醒："+row.id));fireEvent.click(btn("预览逾期提醒授权"));await screen.findByText("请核对有限本机提醒授权");
    fireEvent.click(screen.getByLabelText("同意仅创建一条本机逾期提醒"));
    fireEvent.click(locate(b));expect(field()).toHaveValue(b);
    expect(screen.queryByRole("button",{name:"确认登记逾期提醒授权"})).toBeNull();expect(screen.queryByLabelText("同意仅创建一条本机逾期提醒")).toBeNull();
    expect(screen.getByText("社区义卖回访")).toBeVisible();expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();noWrites();
  });
  it("未知检查经过定位往返仍保留原修订一次领取，不能重派",async()=>{
    vi.mocked(desktop.checkPersonalTodoReminderNative).mockRejectedValueOnce(Error());
    await mount();fireEvent.click(locate(a));read();await screen.findByText("当前状态 / 修订");
    fireEvent.click(btn("本次手动检查逾期"));fireEvent.click(btn("确认本次手动检查逾期（仅本机）"));await screen.findByRole("alert");
    fireEvent.click(locate(b));fireEvent.click(locate(a));expect(field()).toHaveValue(a);read();await screen.findByText("当前状态 / 修订");
    expect(btn("本次手动检查逾期")).toBeDisabled();expect(btn("撤回提醒授权")).toBeDisabled();expect(desktop.checkPersonalTodoReminderNative).toHaveBeenCalledTimes(1);expect(desktop.controlPersonalTodoReminderNative).not.toHaveBeenCalled();
  });
  it("正在读取待办时locator disabled且无排队；新空闲点击才定位",async()=>{
    const d=defer<NativeTodoList>();vi.mocked(desktop.listPersonalTodosNative).mockReturnValueOnce(d.promise);
    await mount();fireEvent.click(btn("读取本机待办"));expect(locate(a)).toBeDisabled();fireEvent.click(locate(a));expect(field()).toHaveValue("");
    await act(async()=>d.resolve(list));expect(locate(a)).toBeEnabled();expect(field()).toHaveValue("");expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();
    fireEvent.click(locate(a));expect(field()).toHaveValue(a);noWrites();
  });
  it("正在读取原授权时不定位其它ID，结果到达不会触发迟来locator",async()=>{
    const d=defer<NativeTodoReminderView>();vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockReturnValueOnce(d.promise);
    await mount();writeId(a);read();expect(locate(b)).toBeDisabled();fireEvent.click(locate(b));expect(field()).toHaveValue(a);
    await act(async()=>d.resolve(A));expect(locate(b)).toBeEnabled();expect(field()).toHaveValue(a);expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);noWrites();
  });
  it("授权历史只读在途同样禁止locator，完成后不自动填入",async()=>{
    vi.mocked(desktop.nativePersonalTodoReminderHistoryAvailable).mockReturnValue(true);
    const d=defer<NativeTodoReminderHistory>();vi.mocked(desktop.listPersonalTodoReminderHistoryNative).mockReturnValueOnce(d.promise);
    await mount();fireEvent.click(btn("读取本机逾期提醒授权记录"));expect(locate(a)).toBeDisabled();fireEvent.click(locate(a));expect(field()).toHaveValue("");
    await act(async()=>d.resolve({coverage:"complete",items:[],gaps:[]}));expect(locate(a)).toBeEnabled();expect(field()).toHaveValue("");noWrites();
  });
  it("全局活跃等待持锁不可定位，解除后不补派",async()=>{
    const v=await mount();v.rerender(<AttentionHome {...v.props} todoReminderWaitActive/>);expect(locate(a)).toBeDisabled();expect(locate(b)).toBeDisabled();
    fireEvent.click(locate(a));v.rerender(<AttentionHome {...v.props} todoReminderWaitActive={false}/>);expect(field()).toHaveValue("");expect(locate(a)).toBeEnabled();noWrites();
  });
  it("刷新清除旧入口，迟到前不自动定位，普通手填仍保留",async()=>{
    const d=defer<AttentionView>();await mount();vi.mocked(desktop.readAttention).mockReturnValueOnce(d.promise);
    writeId(b);fireEvent.click(btn("刷新"));expect(screen.queryByRole("button",{name:"定位原提醒授权："+a})).toBeNull();
    await act(async()=>d.resolve(attention()));await screen.findByRole("button",{name:"定位原提醒授权："+a});expect(field()).toHaveValue(b);expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();
  });
  it("能力缺失、旧CLI、错ID尾换行、错status不提供入口",async()=>{
    vi.mocked(desktop.readAttention).mockResolvedValue({...attention(),mandates:[due(a,"合法原记录"),{id:b,title:"旧CLI提醒",status:"due",detail:"旧机制"},due(a+"\n","错误格式"),{...due(b,"非到期"),status:"clear"}]});
    const v=await mount();expect(screen.getAllByRole("button",{name:/定位原提醒授权：/})).toHaveLength(2);
    expect(within(screen.getByRole("region",{name:"长期委托"})).getAllByRole("button",{name:/定位原提醒授权：/})).toHaveLength(1);
    vi.mocked(desktop.nativePersonalTodoReminderAvailable).mockReturnValue(false);v.rerender(<AttentionHome {...v.props}/>);expect(screen.queryByRole("button",{name:/定位原提醒授权：/})).toBeNull();expect(screen.getByText("旧CLI提醒")).toBeVisible();expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();noWrites();
  });
});
