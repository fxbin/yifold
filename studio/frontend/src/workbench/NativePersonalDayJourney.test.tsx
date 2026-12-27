import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen,waitFor,within} from "@testing-library/react";
import {useState} from "react";
import {desktop} from "../desktop/client";
import type {AttentionItem,AttentionView,NativeCalendarItem,NativeTodoItem,NativeTodoReminderView,NativeTodoReminderWaitView} from "../desktop/types";
import AttentionHome from "./AttentionHome";
import type {NativeCalendarAttempt} from "./NativeCalendarPanel";

// A single fictional, entirely offline day. The adapter fixture records explicit
// user requests and returns deterministic native DTOs; it is not backend proof.
const businessNames=[
  "readAttention","listPersonalCalendarNative","previewPersonalCalendarAddNative","confirmPersonalCalendarAddNative","readPersonalCalendarStatusNative","previewPersonalCalendarCancelNative","confirmPersonalCalendarCancelNative",
  "listPersonalTodosNative","previewPersonalTodoAddNative","confirmPersonalTodoAddNative","previewPersonalTodoCompleteNative","confirmPersonalTodoCompleteNative","readPersonalTodoStatusNative",
  "previewPersonalTodoReminderNative","confirmPersonalTodoReminderNative","readPersonalTodoReminderStatusNative","checkPersonalTodoReminderNative","controlPersonalTodoReminderNative",
  "readPersonalTodoReminderAckStatusNative","previewPersonalTodoReminderAckNative","confirmPersonalTodoReminderAckNative","listPersonalTodoReminderHistoryNative","listPersonalTodoReminderWaitHistoryNative","previewPersonalTodoReminderWaitNative","startPersonalTodoReminderWaitNative","readPersonalTodoReminderWaitStatusNative","requestPersonalTodoReminderWaitStopNative",
  "previewPersonalChatNative","confirmPersonalChatNative","readPersonalChatStatusNative","readSignalReviewChoices","reviewSignalNative","listSignalWatchHistoryNative",
] as const;
vi.mock("../desktop/client",()=>({desktop:Object.fromEntries([
  "readAttention","listPersonalCalendarNative","previewPersonalCalendarAddNative","confirmPersonalCalendarAddNative","readPersonalCalendarStatusNative","previewPersonalCalendarCancelNative","confirmPersonalCalendarCancelNative",
  "listPersonalTodosNative","previewPersonalTodoAddNative","confirmPersonalTodoAddNative","previewPersonalTodoCompleteNative","confirmPersonalTodoCompleteNative","readPersonalTodoStatusNative",
  "previewPersonalTodoReminderNative","confirmPersonalTodoReminderNative","readPersonalTodoReminderStatusNative","checkPersonalTodoReminderNative","controlPersonalTodoReminderNative",
  "readPersonalTodoReminderAckStatusNative","previewPersonalTodoReminderAckNative","confirmPersonalTodoReminderAckNative","listPersonalTodoReminderHistoryNative","listPersonalTodoReminderWaitHistoryNative","previewPersonalTodoReminderWaitNative","startPersonalTodoReminderWaitNative","readPersonalTodoReminderWaitStatusNative","requestPersonalTodoReminderWaitStopNative",
  "previewPersonalChatNative","confirmPersonalChatNative","readPersonalChatStatusNative","readSignalReviewChoices","reviewSignalNative","listSignalWatchHistoryNative",
  "nativePersonalCalendarAvailable","nativePersonalTodosAvailable","nativePersonalTodoReminderAvailable","nativePersonalTodoReminderAckAvailable","nativePersonalTodoReminderWaitAvailable","nativePersonalTodoReminderHistoryAvailable","nativePersonalTodoReminderWaitHistoryAvailable","nativePersonalChatAvailable","nativeSignalReviewAvailable","nativeSignalWatchHistoryAvailable","nativeDiscoveryReviewAvailable",
].map(k=>[k,vi.fn()]))}));
const id=(c:string)=>"item_1_"+c.repeat(22),sha=(c:string)=>"sha256:"+c.repeat(64);
const calendarID=id("a"),todoID=id("b"),reminderID=id("c"),mandateID="mandate_"+todoID.slice(5),waitID="wait_1_"+"d".repeat(22);
const calendarTitle="社区旧书义卖筹备沟通",todoTitle="核对旧书数量及箱贴",reminderTitle="请核对逾期待办 "+todoID;
const cb=sha("a"),cb2=sha("b"),tb=sha("c"),tb2=sha("d"),tb3=sha("e"),rb=sha("f"),rb2=sha("1"),cp=sha("2"),tp=sha("3"),rp=sha("4"),rd=sha("5"),ap=sha("6"),dp=sha("7"),wp=sha("8");
const iso=(n:number)=>new Date(n).toISOString();
let now:number,t0:number,calendar:NativeCalendarItem,todo:NativeTodoItem,armed:NativeTodoReminderView,created:NativeTodoReminderView;
let storedCalendar:NativeCalendarItem|undefined,storedTodo:NativeTodoItem|undefined,storedGrant:NativeTodoReminderView|undefined,reminderAcknowledged:boolean;
let actions:number,entries:number;
const onRefresh=vi.fn(async()=>{});
const props=()=>({workspace:"",workflowError:false,runs:[],instances:[],onRun:vi.fn(),onWorkflow:vi.fn(),onRefresh});
const btn=(name:string)=>screen.getByRole("button",{name});
function click(name:string){actions++;fireEvent.click(btn(name));}
function input(name:string,value:string){entries++;fireEvent.change(screen.getByLabelText(name),{target:{value}});}
function consent(name:string){actions++;fireEvent.click(screen.getByLabelText(name));}
function counts(){
  const calls=businessNames.map((n):[string,number]=>[n,vi.mocked(desktop[n]).mock.calls.length]);
  return Object.fromEntries(calls.filter(([,n])=>n>0));
}
function agendaIDs(){return Array.from(screen.getByRole("region",{name:"今天的安排"}).querySelectorAll("code")).map(n=>n.textContent);}
function empty(at=iso(now)):AttentionView{return {at,agenda:[],issues:[],opportunities:[],mandates:[],gaps:[]};}
function viewFixture():AttentionView{
  // Independent small fixture for a fictional target: the assertions below
  // separately list the IDs expected at each user checkpoint.
  const agenda:AttentionItem[]=[];
  if(storedCalendar?.state==="open"&&now<Date.parse(storedCalendar.end_at))agenda.push({id:calendarID,title:calendarTitle,detail:"日历 · "+storedCalendar.start_at+" – "+storedCalendar.end_at,status:"in_progress"});
  if(storedTodo?.state==="open")agenda.push({id:todoID,title:todoTitle,detail:"待办 · 原截止",status:"overdue"});
  if(storedGrant?.state==="created"&&!reminderAcknowledged)agenda.push({id:reminderID,title:reminderTitle,detail:"提醒 · 本机",status:"due"});
  return {...empty(),agenda};
}
beforeEach(()=>{
  vi.resetAllMocks();onRefresh.mockImplementation(async()=>{});t0=Date.now();now=t0;vi.spyOn(Date,"now").mockImplementation(()=>now);actions=entries=0;
  storedCalendar=undefined;storedTodo=undefined;storedGrant=undefined;reminderAcknowledged=false;
  calendar={id:calendarID,text:calendarTitle,created_at:iso(now-6000),start_at:iso(now-60000),end_at:iso(now+3600000),state:"open",displayable:true,can_cancel:true,conflicts:[]};
  todo={id:todoID,text:todoTitle,created_at:iso(now-5000),due_at:iso(now-30000),state:"open",displayable:true,can_complete:true};
  armed={status:"checked",mandate_id:mandateID,record_id:todoID,reminder_id:reminderID,revision:1,created_at:iso(now-4000),due_at:todo.due_at,until:iso(now-4000+86400000),updated_at:iso(now-4000),state:"armed",phase:"due"};
  created={...armed,state:"created",phase:"created",revision:3,updated_at:iso(now-3000),reminder_created_at:iso(now-3000),reminder_observation:"found"};
  vi.mocked(desktop.nativePersonalCalendarAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(true);
  vi.mocked(desktop.nativePersonalTodoReminderAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodoReminderAckAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodoReminderWaitAvailable).mockReturnValue(true);
  vi.mocked(desktop.nativePersonalTodoReminderHistoryAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodoReminderWaitHistoryAvailable).mockReturnValue(true);
  vi.mocked(desktop.nativePersonalChatAvailable).mockReturnValue(true);vi.mocked(desktop.nativeSignalReviewAvailable).mockReturnValue(true);vi.mocked(desktop.nativeSignalWatchHistoryAvailable).mockReturnValue(true);
  vi.mocked(desktop.readAttention).mockImplementation(async()=>viewFixture());
  vi.mocked(desktop.listPersonalCalendarNative).mockImplementation(async()=>({base_digest:storedCalendar?cb2:cb,status:storedCalendar?"checked":"missing",items:storedCalendar?[storedCalendar]:[]}));
  vi.mocked(desktop.previewPersonalCalendarAddNative).mockResolvedValue({base_digest:cb,status:"reviewable",record_id:calendarID,created_at:calendar.created_at,valid_until:iso(t0-6000+300000),review_digest:cp,candidate:calendar});
  vi.mocked(desktop.confirmPersonalCalendarAddNative).mockImplementation(async()=>{storedCalendar=calendar;return {action:"add",record_id:calendarID,base_digest:cb,review_digest:cp,status:"applied",new_digest:cb2,record:calendar};});
  vi.mocked(desktop.listPersonalTodosNative).mockImplementation(async()=>({base_digest:storedTodo?.state==="closed"?tb3:storedTodo?tb2:tb,status:storedTodo?"checked":"missing",items:storedTodo?[storedTodo]:[]}));
  vi.mocked(desktop.previewPersonalTodoAddNative).mockResolvedValue({base_digest:tb,status:"reviewable",record_id:todoID,created_at:todo.created_at,valid_until:iso(t0-5000+300000),review_digest:tp,candidate:todo});
  vi.mocked(desktop.confirmPersonalTodoAddNative).mockImplementation(async()=>{storedTodo=todo;return {action:"add",record_id:todoID,base_digest:tb,review_digest:tp,status:"applied",new_digest:tb2,record:todo};});
  vi.mocked(desktop.previewPersonalTodoReminderNative).mockResolvedValue({base_digest:tb2,record_id:todoID,duration_hours:24,status:"reviewable",mandate_id:mandateID,reminder_id:reminderID,record_digest:rd,review_digest:rp,created_at:armed.created_at,due_at:todo.due_at,until:armed.until,valid_until:iso(t0-4000+300000),record:todo});
  vi.mocked(desktop.confirmPersonalTodoReminderNative).mockImplementation(async()=>{storedGrant=armed;return armed;});
  vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockImplementation(async()=>storedGrant??armed);
  vi.mocked(desktop.checkPersonalTodoReminderNative).mockImplementation(async()=>{storedGrant=created;return created;});
  vi.mocked(desktop.readPersonalTodoReminderAckStatusNative).mockImplementation(async()=>({mandate_id:mandateID,reminder_id:reminderID,status:reminderAcknowledged?"closed":"open",base_digest:reminderAcknowledged?rb2:rb,todo_id:todoID,created_at:created.reminder_created_at,...(reminderAcknowledged?{closed_at:iso(t0-1000)}:{})}));
  vi.mocked(desktop.previewPersonalTodoReminderAckNative).mockResolvedValue({mandate_id:mandateID,reminder_id:reminderID,base_digest:rb,status:"reviewable",view:{mandate_id:mandateID,reminder_id:reminderID,status:"open",base_digest:rb,todo_id:todoID,created_at:created.reminder_created_at},reviewed_at:iso(t0-2000),valid_until:iso(t0-2000+300000),review_digest:ap});
  vi.mocked(desktop.confirmPersonalTodoReminderAckNative).mockImplementation(async()=>{reminderAcknowledged=true;return {mandate_id:mandateID,reminder_id:reminderID,base_digest:rb,review_digest:ap,status:"applied",new_digest:rb2,closed_at:iso(t0-1000)};});
  vi.mocked(desktop.previewPersonalTodoCompleteNative).mockResolvedValue({base_digest:tb2,status:"reviewable",record:todo,reviewed_at:iso(t0-2000),valid_until:iso(t0-2000+300000),review_digest:dp});
  vi.mocked(desktop.confirmPersonalTodoCompleteNative).mockImplementation(async()=>{storedTodo={...todo,state:"closed",can_complete:false,closed_at:iso(t0-500)};return {action:"complete",record_id:todoID,base_digest:tb2,review_digest:dp,status:"applied",new_digest:tb3,record:storedTodo};});
});
afterEach(()=>vi.restoreAllMocks());
async function initial(){await screen.findByText("本机暂无已录入的今日事项。");expect(agendaIDs()).toEqual([]);}
async function refresh(expected:string[]){
  click("刷新");await waitFor(()=>expect(agendaIDs()).toEqual(expected));await waitFor(()=>expect(btn("刷新")).toBeEnabled());
}
async function prepareCalendar(){
  click("读取本机日程");await screen.findByLabelText("日程内容");input("日程内容",calendarTitle);input("开始时间（带时区）",calendar.start_at);input("结束时间（带时区）",calendar.end_at);
  click("预览新增日程");await screen.findByText("请核对新增日程");consent("同意仅新增这条本机日程");
}
describe("社区旧书义卖筹备：联合作业的合成原生用户旅程",()=>{
  it("安静日→明确日程/todo/提醒→一次检查→提醒已阅且待办仍在→另行完成→日程过后安静",async()=>{
    render(<AttentionHome {...props()}/>);await initial();expect(counts()).toEqual({readAttention:1});
    expect(within(screen.getByRole("region",{name:"等你决定"})).getByText(/当前未选择项目|选择项目后/)).toBeVisible();
    expect(within(screen.getByRole("region",{name:"需要核对"})).getByText(/暂无|没有待处理异常/)).toBeVisible();
    await prepareCalendar();click("确认新增日程");await screen.findByText("本机日程已新增");await waitFor(()=>expect(agendaIDs()).toEqual([calendarID]));expect(desktop.readAttention).toHaveBeenCalledTimes(2);
    click("读取本机待办");await screen.findByLabelText("待办内容");input("待办内容",todoTitle);input("截止时间（可选，带时区）",todo.due_at!);click("预览新增待办");await screen.findByText("请核对新增待办");click("确认新增待办");await screen.findByText("本机待办已新增");
    await screen.findByRole("button",{name:"设置逾期本机提醒："+todoID});click("设置逾期本机提醒："+todoID);click("预览逾期提醒授权");await screen.findByText("请核对有限本机提醒授权");consent("同意仅创建一条本机逾期提醒");click("确认登记逾期提醒授权");await screen.findByText(/已登记有限本机提醒授权/);
    expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();await waitFor(()=>expect(agendaIDs()).toEqual([calendarID,todoID]));expect(desktop.readAttention).toHaveBeenCalledTimes(3);
    click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");click("本次手动检查逾期");click("确认本次手动检查逾期（仅本机）");await screen.findByText(/已核对历史本机提醒创建记录/);
    await waitFor(()=>expect(agendaIDs()).toEqual([calendarID,todoID,reminderID]));
    click("读取原本机提醒");await within(screen.getByRole("region",{name:"原本机提醒已阅"})).findByText("未阅");click("预览标记已阅");await screen.findByText("请核对这条原本机提醒");consent("同意仅标记这条本机提醒已阅");click("确认标记已阅");await screen.findByText("原本机提醒已标记已阅");
    expect(storedTodo?.state).toBe("open");expect(storedGrant?.state).toBe("created");await waitFor(()=>expect(agendaIDs()).toEqual([calendarID,todoID]));expect(within(screen.getByRole("region",{name:"今天的安排"})).getByText(todoTitle)).toBeVisible();
    click("预览完成待办："+todoID);await screen.findByText("请核对这条原待办");click("确认标记完成");await screen.findByText("原待办已标记完成");await waitFor(()=>expect(agendaIDs()).toEqual([calendarID]));now=Date.parse(calendar.end_at)+1;await refresh([]);
    expect(within(screen.getByRole("region",{name:"今天的安排"})).getByText("本机暂无已录入的今日事项。")).toBeVisible();
    expect(storedCalendar?.state).toBe("open");expect(storedTodo?.state).toBe("closed");expect(reminderAcknowledged).toBe(true);
    expect(actions).toBe(21);expect(entries).toBe(5);expect(onRefresh).toHaveBeenCalledTimes(1);
    expect(counts()).toEqual({readAttention:7,listPersonalCalendarNative:1,previewPersonalCalendarAddNative:1,confirmPersonalCalendarAddNative:1,listPersonalTodosNative:1,previewPersonalTodoAddNative:1,confirmPersonalTodoAddNative:1,previewPersonalTodoCompleteNative:1,confirmPersonalTodoCompleteNative:1,previewPersonalTodoReminderNative:1,confirmPersonalTodoReminderNative:1,readPersonalTodoReminderStatusNative:1,checkPersonalTodoReminderNative:1,readPersonalTodoReminderAckStatusNative:1,previewPersonalTodoReminderAckNative:1,confirmPersonalTodoReminderAckNative:1});
    expect(Object.values(counts()).reduce((a,b)=>a+b,0)).toBe(22);
    expect(desktop.checkPersonalTodoReminderNative).toHaveBeenCalledWith({mandate_id:mandateID,revision:1,allow_local_reminder:true});
    expect(desktop.confirmPersonalTodoReminderAckNative).toHaveBeenCalledWith({mandate_id:mandateID,reminder_id:reminderID,base_digest:rb,reviewed_at:iso(t0-2000),valid_until:iso(t0-2000+300000),review_digest:ap,allow_local_acknowledge:true});
  });
  it("日程确认在途互锁其他入口；unknown仅原编号冷读，结算未知也不重复确认",async()=>{
    const attempts=new Map<string,NativeCalendarAttempt>();
    let resolve!:(r:Awaited<ReturnType<typeof desktop.confirmPersonalCalendarAddNative>>)=>void;
    vi.mocked(desktop.confirmPersonalCalendarAddNative).mockImplementationOnce(()=>new Promise(r=>{resolve=r;}));
    vi.mocked(desktop.readPersonalCalendarStatusNative).mockResolvedValueOnce({record_id:calendarID,status:"unconfirmed"});
    render(<AttentionHome {...props()} calendarAttempts={attempts}/>);await initial();await prepareCalendar();click("确认新增日程");
    expect(btn("读取本机待办")).toBeDisabled();expect(screen.getByLabelText("个人助手角色")).toBeDisabled();expect(btn("刷新")).toBeDisabled();expect(btn("读取本机值守回执")).toBeDisabled();
    await act(async()=>resolve({action:"add",record_id:calendarID,base_digest:cb,review_digest:cp,status:"unconfirmed"}));await within(screen.getByRole("region",{name:"本机手工日程"})).findByRole("alert");
    expect(btn("读取本机待办")).toBeEnabled();expect(screen.getByLabelText("个人助手角色")).toBeEnabled();
    expect(screen.getByLabelText("原日程编号（只读核对）")).toHaveValue(calendarID);click("只读核对原日程");await screen.findByText(/原日程状态尚未确认/);
    expect(attempts.get(calendarID)?.state).toBe("pending");expect(desktop.confirmPersonalCalendarAddNative).toHaveBeenCalledTimes(1);
    click("读取本机待办");await screen.findByLabelText("待办内容");expect(counts()).toEqual({readAttention:1,listPersonalCalendarNative:1,previewPersonalCalendarAddNative:1,confirmPersonalCalendarAddNative:1,readPersonalCalendarStatusNative:1,listPersonalTodosNative:1});expect(onRefresh).not.toHaveBeenCalled();
  });
  it("明确前台等候期间跨面板互锁且Stop独立；可信原终态才恢复操作",async()=>{
    const future=iso(t0+30000);storedGrant={...armed,due_at:future,phase:"waiting"};const waitStart=iso(t0-1000),until=iso(t0-1000+120000);
    vi.mocked(desktop.previewPersonalTodoReminderWaitNative).mockResolvedValue({mandate_id:mandateID,revision:1,duration_minutes:2,status:"reviewable",wait_id:waitID,record_id:todoID,reminder_id:reminderID,review_digest:wp,due_at:future,mandate_until:armed.until!,created_at:waitStart,until,valid_until:until});
    let resolve!:(r:NativeTodoReminderWaitView)=>void;vi.mocked(desktop.startPersonalTodoReminderWaitNative).mockImplementationOnce(()=>new Promise(r=>{resolve=r;}));
    vi.mocked(desktop.requestPersonalTodoReminderWaitStopNative).mockResolvedValue({wait_id:waitID,status:"stopping",review_digest:wp});
    function Harness(){const [active,setActive]=useState(false);return <AttentionHome {...props()} todoReminderWaitActive={active} onTodoReminderWaitActiveChange={setActive}/>;}
    render(<Harness/>);await initial();input("原逾期提醒授权编号",mandateID);click("只读核对原提醒授权");await screen.findByRole("button",{name:"预览前台等候逾期"});input("最长前台等待分钟数","2");click("预览前台等候逾期");await screen.findByText("请核对精确前台等候窗口");consent("同意本次前台到期后最多创建一条本机提醒");click("确认启动前台等候");await screen.findByText("正在等待原前台等候结算");
    expect(btn("读取本机日程")).toBeDisabled();expect(btn("读取本机待办")).toBeDisabled();expect(btn("刷新")).toBeDisabled();expect(screen.getByLabelText("个人助手角色")).toBeDisabled();expect(btn("请求停止原前台等候")).toBeEnabled();expect(btn("读取此原授权的前台等候记录")).toBeDisabled();
    click("请求停止原前台等候");await screen.findByText(/已核对停止请求/);expect(btn("读取本机日程")).toBeDisabled();
    await act(async()=>resolve({wait_id:waitID,status:"ended",mandate_id:mandateID,revision:1,record_id:todoID,reminder_id:reminderID,review_digest:wp,due_at:future,started_at:iso(t0),until,ended_at:iso(t0),reason:"stopped",check_attempted:false}));
    await screen.findByText(/本次前台等候已结束/);expect(btn("读取本机日程")).toBeEnabled();expect(btn("刷新")).toBeEnabled();expect(screen.getByLabelText("个人助手角色")).toBeEnabled();
    expect(counts()).toEqual({readAttention:1,readPersonalTodoReminderStatusNative:1,previewPersonalTodoReminderWaitNative:1,startPersonalTodoReminderWaitNative:1,requestPersonalTodoReminderWaitStopNative:1});expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();expect(onRefresh).not.toHaveBeenCalled();
  });
  it("跨日摘要完整端点可读；未决本机提醒不伪装公开信号或自动冷读",async()=>{
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({...empty(),agenda:[{id:calendarID,title:calendarTitle,detail:"日历 · 01/10 23:00 – 01/11 01:00",status:"scheduled"}],issues:[{id:"native-todo-reminder-"+mandateID,title:"本机提醒结果待核对",detail:"原授权 "+mandateID+" · 请在本机提醒授权区手动核对原编号，不重复检查",status:"check_host"}]});
    render(<AttentionHome {...props()}/>);await screen.findByText("本机提醒结果待核对");expect(within(screen.getByRole("region",{name:"今天的安排"})).getByText("日历 · 01/10 23:00 – 01/11 01:00")).toBeVisible();
    expect(within(screen.getByRole("region",{name:"需要核对"})).getByText("需检查")).toBeVisible();expect(screen.queryByRole("button",{name:/核对公开信号：本机提醒/})).toBeNull();expect(within(screen.getByRole("region",{name:"需要核对"})).getByText(/原授权 .*手动核对原编号，不重复检查/)).toBeVisible();const issues=within(screen.getByRole("region",{name:"需要核对"}));expect(issues.getByRole("button",{name:"定位原提醒授权："+mandateID})).toBeVisible();expect(issues.getByText(/原授权 .*定位原提醒授权/)).toBeVisible();expect(screen.getByRole("region",{name:"需要核对"})).not.toHaveTextContent("yifold assistant mandate status");expect(counts()).toEqual({readAttention:1});
  });
});
