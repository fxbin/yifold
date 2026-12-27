import {beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeTodoReminderView,NativeTodoReminderWaitPreview,NativeTodoReminderWaitView} from "../desktop/types";
import NativeTodoPanel from "./NativeTodoPanel";
vi.mock("../desktop/client",()=>({desktop:{nativePersonalTodoReminderAvailable:vi.fn(),nativePersonalTodoReminderWaitAvailable:vi.fn(),listPersonalTodosNative:vi.fn(),readPersonalTodoReminderStatusNative:vi.fn(),previewPersonalTodoReminderWaitNative:vi.fn(),startPersonalTodoReminderWaitNative:vi.fn(),readPersonalTodoReminderWaitStatusNative:vi.fn(),requestPersonalTodoReminderWaitStopNative:vi.fn(),checkPersonalTodoReminderNative:vi.fn(),controlPersonalTodoReminderNative:vi.fn()}}));
const todo="item_1_"+"a".repeat(22),rem="item_1_"+"b".repeat(22),mid="mandate_"+todo.slice(5),wait="wait_1_"+"a".repeat(22),other="wait_1_"+"b".repeat(22),proof="sha256:"+"c".repeat(64),base="sha256:"+"a".repeat(64);
const iso=(t:number)=>new Date(t).toISOString(),btn=(n:string)=>screen.getByRole("button",{name:n}),click=(n:string)=>fireEvent.click(btn(n)),input=(n:string,v:string)=>fireEvent.change(screen.getByLabelText(n),{target:{value:v}});
let now:number,v:NativeTodoReminderView,p:NativeTodoReminderWaitPreview,end:NativeTodoReminderWaitView;
const consent=()=>fireEvent.click(screen.getByLabelText("同意本次前台到期后最多创建一条本机提醒"));
beforeEach(()=>{
  vi.resetAllMocks();now=Date.now();
  v={status:"checked",mandate_id:mid,record_id:todo,reminder_id:rem,created_at:iso(now-60000),due_at:iso(now+30000),until:iso(now-60000+86400000),updated_at:iso(now-60000),revision:1,state:"armed",phase:"waiting"};
  p={status:"reviewable",mandate_id:mid,revision:1,duration_minutes:2,wait_id:wait,record_id:todo,reminder_id:rem,review_digest:proof,due_at:v.due_at!,mandate_until:v.until!,created_at:iso(now-2000),until:iso(now-2000+120000),valid_until:iso(now-2000+120000)};
  end={wait_id:wait,status:"ended",mandate_id:mid,revision:1,record_id:todo,reminder_id:rem,review_digest:proof,due_at:p.due_at,started_at:iso(now-1000),until:p.until,ended_at:iso(now-500),reason:"stopped",check_attempted:false};
  vi.mocked(desktop.nativePersonalTodoReminderAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodoReminderWaitAvailable).mockReturnValue(true);
  vi.mocked(desktop.listPersonalTodosNative).mockResolvedValue({status:"checked",base_digest:base,items:[{id:todo,text:"核对原资料",created_at:v.created_at!,due_at:v.due_at,state:"open",displayable:true,can_complete:true}]});
  vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockImplementation(async()=>v);vi.mocked(desktop.previewPersonalTodoReminderWaitNative).mockImplementation(async()=>p);
  vi.mocked(desktop.startPersonalTodoReminderWaitNative).mockImplementation(async()=>end);
  vi.mocked(desktop.readPersonalTodoReminderWaitStatusNative).mockResolvedValue({wait_id:wait,status:"not_found"});
  vi.mocked(desktop.requestPersonalTodoReminderWaitStopNative).mockResolvedValue({wait_id:wait,status:"stopping",review_digest:proof});
});
async function read(){
  input("原逾期提醒授权编号",mid);click("只读核对原提醒授权");
  await screen.findByRole("button",{name:"预览前台等候逾期"});input("最长前台等待分钟数","2");
}
async function prepare(){await read();click("预览前台等候逾期");await screen.findByText("请核对精确前台等候窗口");}
function confirm(){consent();click("确认启动前台等候");}
describe("明确限时前台等候逾期",()=>{
  it("原授权冷读→预览→同意→一次启动；Stop独立且原Start结算前保持锁，明确停止后同修订可重新预览",async()=>{
    let resolve!:(v:NativeTodoReminderWaitView)=>void;vi.mocked(desktop.startPersonalTodoReminderWaitNative).mockImplementationOnce(()=>new Promise(r=>{resolve=r;}));
    const owner=vi.fn();render(<NativeTodoPanel onTodoReminderWaitActiveChange={owner}/>);expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();expect(desktop.readPersonalTodoReminderWaitStatusNative).not.toHaveBeenCalled();expect(screen.queryByRole("button",{name:"预览前台等候逾期"})).toBeNull();
    await prepare();expect(desktop.previewPersonalTodoReminderWaitNative).toHaveBeenCalledWith({mandate_id:mid,revision:1,duration_minutes:2});expect(btn("确认启动前台等候")).toBeDisabled();confirm();
    await screen.findByText("正在等待原前台等候结算");expect(owner).toHaveBeenLastCalledWith(true);expect(btn("读取本机待办")).toBeDisabled();expect(btn("只读核对原提醒授权")).toBeDisabled();
    expect(desktop.startPersonalTodoReminderWaitNative).toHaveBeenCalledWith({mandate_id:mid,revision:1,duration_minutes:2,wait_id:wait,created_at:p.created_at,until:p.until,valid_until:p.valid_until,review_digest:proof,allow_local_reminder:true});
    click("请求停止原前台等候");await screen.findByText("已核对停止请求；等待原调用终结，不撤销原提醒授权。");expect(desktop.requestPersonalTodoReminderWaitStopNative).toHaveBeenCalledTimes(1);expect(desktop.requestPersonalTodoReminderWaitStopNative).toHaveBeenCalledWith({wait_id:wait,review_digest:proof});expect(owner).toHaveBeenLastCalledWith(true);
    await act(async()=>resolve(end));await screen.findByText("本次前台等候已结束；不会自动启动下一次。");expect(owner).toHaveBeenLastCalledWith(false);expect(desktop.readPersonalTodoReminderWaitStatusNative).not.toHaveBeenCalled();expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();expect(desktop.controlPersonalTodoReminderNative).not.toHaveBeenCalled();
    p={...p,wait_id:other};await read();click("预览前台等候逾期");await screen.findByText("请核对精确前台等候窗口");expect(desktop.startPersonalTodoReminderWaitNative).toHaveBeenCalledTimes(1);
  });
  it.each(["wrong mandate","wrong revision","wrong reminder","wrong due","wrong original window","wrong wait id","wrong duration","wrong expiry","wrong nanos","unexpected"])( "拒错候选 %s",async k=>{
    switch(k){case "wrong mandate":p.mandate_id="mandate_"+rem.slice(5);break;case "wrong revision":p.revision=2;break;case "wrong reminder":p.reminder_id=todo;break;case "wrong due":p.due_at=iso(now);break;case "wrong original window":p.mandate_until=iso(now+1000);break;case "wrong wait id":p.wait_id=todo;break;case "wrong duration":p.duration_minutes=5;break;case "wrong expiry":p.valid_until=iso(now-1);break;case "wrong nanos":p.until=p.until.replace(/(\d{3})Z$/,"$1001Z");break;case "unexpected":Object.assign(p,{other:"secret"});break;}
    render(<NativeTodoPanel/>);await read();click("预览前台等候逾期");expect(await screen.findByRole("alert")).toHaveTextContent("无法核对精确");expect(desktop.startPersonalTodoReminderWaitNative).not.toHaveBeenCalled();
  });
  it("1..1440分钟范围且窗口必须覆盖原截止之后，改变时长废弃同意",async()=>{
    render(<NativeTodoPanel/>);await prepare();consent();input("最长前台等待分钟数","1441");expect(btn("预览前台等候逾期")).toBeDisabled();expect(screen.queryByRole("button",{name:"确认启动前台等候"})).toBeNull();
    input("最长前台等待分钟数","2");click("预览前台等候逾期");await screen.findByText("请核对精确前台等候窗口");expect(btn("确认启动前台等候")).toBeDisabled();expect(desktop.startPersonalTodoReminderWaitNative).not.toHaveBeenCalled();
  });
  it("截止后仅剩1ns窗口或超过24h时不可预览，绝不启动",async()=>{
    const limit=Date.parse(v.until!);v.due_at=iso(limit-1).replace(/(\d{3})Z$/,"$1999999Z");
    render(<NativeTodoPanel/>);input("原逾期提醒授权编号",mid);click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");
    expect(screen.queryByRole("button",{name:"预览前台等候逾期"})).toBeNull();expect(desktop.previewPersonalTodoReminderWaitNative).not.toHaveBeenCalled();
  });
  it("transport未知锁定原号，错误cold不释放，同号确认非live才释放；旧修订无再次检查",async()=>{
    vi.mocked(desktop.startPersonalTodoReminderWaitNative).mockRejectedValueOnce(Error());vi.mocked(desktop.readPersonalTodoReminderWaitStatusNative).mockRejectedValueOnce(Error());
    const owner=vi.fn();render(<NativeTodoPanel onTodoReminderWaitActiveChange={owner}/>);await prepare();confirm();await screen.findByText(/无法确认本次前台等候是否已结束/);
    expect(owner).toHaveBeenLastCalledWith(true);expect(screen.getByLabelText("原前台等候编号（只读核对）")).toBeDisabled();expect(screen.getByLabelText("原前台等候编号（只读核对）")).toHaveValue(wait);expect(btn("请求停止原前台等候")).toBeEnabled();
    click("只读核对原前台等候");await screen.findByText(/无法核对原前台等候，不能当成/);expect(owner).toHaveBeenLastCalledWith(true);
    click("只读核对原前台等候");await screen.findByText("未找到原等候编号");expect(owner).toHaveBeenLastCalledWith(false);expect(desktop.readPersonalTodoReminderWaitStatusNative).toHaveBeenCalledWith(wait);
    click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");expect(btn("本次手动检查逾期")).toBeDisabled();expect(screen.queryByRole("button",{name:"预览前台等候逾期"})).toBeNull();expect(desktop.startPersonalTodoReminderWaitNative).toHaveBeenCalledTimes(1);
  });
  it("可信完整unknown非live释放但不冒充没有写入或允许重复原修订",async()=>{
    const unknown:NativeTodoReminderWaitView={wait_id:wait,status:"unconfirmed",mandate_id:mid,revision:1,record_id:todo,reminder_id:rem,review_digest:proof,due_at:p.due_at,started_at:end.started_at,until:p.until};
    vi.mocked(desktop.startPersonalTodoReminderWaitNative).mockResolvedValueOnce(unknown);const owner=vi.fn();render(<NativeTodoPanel onTodoReminderWaitActiveChange={owner}/>);await prepare();confirm();
    await screen.findByText("前台等候结果未确认");expect(owner).toHaveBeenLastCalledWith(false);expect(screen.getByText(/不能判断检查是否已发起/)).toBeVisible();
    click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");expect(screen.queryByRole("button",{name:"预览前台等候逾期"})).toBeNull();expect(btn("本次手动检查逾期")).toBeDisabled();
  });
  it("手工cold原实际live锁定宿主，Stop请求不代表结束；同号终态释放",async()=>{
    const owner=vi.fn();vi.mocked(desktop.readPersonalTodoReminderWaitStatusNative).mockResolvedValueOnce({wait_id:wait,status:"running",review_digest:proof}).mockResolvedValueOnce(end);
    render(<NativeTodoPanel onTodoReminderWaitActiveChange={owner}/>);input("原前台等候编号（只读核对）",wait);expect(desktop.readPersonalTodoReminderWaitStatusNative).not.toHaveBeenCalled();click("只读核对原前台等候");
    await screen.findByText("前台正在等候");expect(owner).toHaveBeenLastCalledWith(true);click("请求停止原前台等候");await screen.findByText(/已核对停止请求/);expect(owner).toHaveBeenLastCalledWith(true);
    click("只读核对原前台等候");await screen.findByText("前台等候已结束");expect(owner).toHaveBeenLastCalledWith(false);expect(desktop.startPersonalTodoReminderWaitNative).not.toHaveBeenCalled();
  });
  it("真实结算语义：created+2，当前提醒未找到仍不重新发起",async()=>{
    v={...v,due_at:iso(now-3000),phase:"due"};p={...p,due_at:v.due_at!};end={...end,due_at:p.due_at,reason:"created",check_attempted:true,result:{...v,state:"created",phase:"created",revision:3,updated_at:iso(now-600),reminder_created_at:iso(now-700),reminder_observation:"not_found"}};
    render(<NativeTodoPanel/>);await prepare();confirm();await screen.findByText(/原提醒结算：历史已创建/);expect(screen.getByText(/原提醒当前观察：未找到/)).toBeVisible();expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();
  });
  it("畸形终态错原号或把attempted冒充未执行不释放",async()=>{
    const owner=vi.fn();vi.mocked(desktop.startPersonalTodoReminderWaitNative).mockResolvedValueOnce({...end,wait_id:other});render(<NativeTodoPanel onTodoReminderWaitActiveChange={owner}/>);await prepare();confirm();
    await screen.findByText(/无法确认本次前台等候是否已结束/);expect(owner).toHaveBeenLastCalledWith(true);expect(btn("请求停止原前台等候")).toBeEnabled();expect(screen.queryByText("前台等候已结束")).toBeNull();
  });
  it("缺实际能力无等候；普通提醒照常",async()=>{
    vi.mocked(desktop.nativePersonalTodoReminderWaitAvailable).mockReturnValue(false);render(<NativeTodoPanel/>);input("原逾期提醒授权编号",mid);click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");
    expect(screen.queryByRole("region",{name:"前台等候逾期提醒"})).toBeNull();expect(within(screen.getByRole("region",{name:"待办逾期本机提醒"})).getByRole("button",{name:"暂停提醒授权"})).toBeEnabled();
  });
});
