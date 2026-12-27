import {beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeTodoReminderView,NativeTodoReminderWaitPreview,NativeTodoReminderWaitView,NativeTodoReminderWaitHistory} from "../desktop/types";
import NativeTodoPanel from "./NativeTodoPanel";
vi.mock("../desktop/client",()=>({desktop:{nativePersonalTodoReminderAvailable:vi.fn(),nativePersonalTodoReminderWaitAvailable:vi.fn(),nativePersonalTodoReminderWaitHistoryAvailable:vi.fn(),listPersonalTodoReminderWaitHistoryNative:vi.fn(),listPersonalTodosNative:vi.fn(),readPersonalTodoReminderStatusNative:vi.fn(),previewPersonalTodoReminderWaitNative:vi.fn(),startPersonalTodoReminderWaitNative:vi.fn(),readPersonalTodoReminderWaitStatusNative:vi.fn(),requestPersonalTodoReminderWaitStopNative:vi.fn(),checkPersonalTodoReminderNative:vi.fn(),controlPersonalTodoReminderNative:vi.fn()}}));
const todo="item_1_"+"a".repeat(22),rem="item_1_"+"b".repeat(22),mid="mandate_"+todo.slice(5),wait="wait_1_"+"a".repeat(22),other="wait_1_"+"b".repeat(22),proof="sha256:"+"c".repeat(64),base="sha256:"+"a".repeat(64);
const iso=(t:number)=>new Date(t).toISOString(),btn=(n:string)=>screen.getByRole("button",{name:n}),click=(n:string)=>fireEvent.click(btn(n)),input=(n:string,v:string)=>fireEvent.change(screen.getByLabelText(n),{target:{value:v}});
let now:number,v:NativeTodoReminderView,p:NativeTodoReminderWaitPreview,end:NativeTodoReminderWaitView;
const consent=()=>fireEvent.click(screen.getByLabelText("同意本次前台到期后最多创建一条本机提醒"));
beforeEach(()=>{
  vi.resetAllMocks();now=Date.now();
  v={status:"checked",mandate_id:mid,record_id:todo,reminder_id:rem,created_at:iso(now-60000),due_at:iso(now+30000),until:iso(now-60000+86400000),updated_at:iso(now-60000),revision:1,state:"armed",phase:"waiting"};
  p={status:"reviewable",mandate_id:mid,revision:1,duration_minutes:2,wait_id:wait,record_id:todo,reminder_id:rem,review_digest:proof,due_at:v.due_at!,mandate_until:v.until!,created_at:iso(now-2000),until:iso(now-2000+120000),valid_until:iso(now-2000+120000)};
  end={wait_id:wait,status:"ended",mandate_id:mid,revision:1,record_id:todo,reminder_id:rem,review_digest:proof,due_at:p.due_at,started_at:iso(now-1000),until:p.until,ended_at:iso(now-500),reason:"stopped",check_attempted:false};
  vi.mocked(desktop.nativePersonalTodoReminderAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodoReminderWaitAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodoReminderWaitHistoryAvailable).mockReturnValue(false);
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

describe("此原授权的前台等候领取索引",()=>{
  const otherMandate="mandate_"+rem.slice(5);
  const region=()=>screen.getByRole("region",{name:"此原授权的前台等候记录"});
  const selectLabel=(id:string)=>"选择原前台等候编号："+id;
  const data=(scope=mid):NativeTodoReminderWaitHistory=>({mandate_id:scope,coverage:"complete",gaps:[],items:[{wait_id:wait,revision:1,started_at:end.started_at!,until:p.until,status:"claimed"}]});
  beforeEach(()=>{vi.mocked(desktop.nativePersonalTodoReminderWaitHistoryAvailable).mockReturnValue(true);vi.mocked(desktop.listPersonalTodoReminderWaitHistoryNative).mockImplementation(async scope=>data(scope));});
  async function list(){input("原逾期提醒授权编号",mid);click("读取此原授权的前台等候记录");await within(region()).findByRole("button",{name:selectLabel(wait)});}
  it("原授权手填只定索引范围、明确列表与选择，原等候仍须单独冷读",async()=>{
    render(<NativeTodoPanel/>);expect(btn("读取此原授权的前台等候记录")).toBeDisabled();expect(desktop.listPersonalTodoReminderWaitHistoryNative).not.toHaveBeenCalled();await list();
    expect(desktop.listPersonalTodoReminderWaitHistoryNative).toHaveBeenCalledWith(mid);expect(within(region()).getByText(/不代表正在运行/)).toBeVisible();click(selectLabel(wait));expect(screen.getByLabelText("原前台等候编号（只读核对）")).toHaveValue(wait);
    expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();expect(desktop.readPersonalTodoReminderWaitStatusNative).not.toHaveBeenCalled();expect(desktop.startPersonalTodoReminderWaitNative).not.toHaveBeenCalled();
    click("只读核对原前台等候");await screen.findByText("未找到原等候编号");expect(desktop.readPersonalTodoReminderWaitStatusNative).toHaveBeenCalledWith(wait);expect(desktop.listPersonalTodoReminderWaitHistoryNative).toHaveBeenCalledTimes(1);
  });
  it("更换原授权清除历史选中ID、旧列表和在途结果；不自动读取新授权",async()=>{
    let done!:(h:NativeTodoReminderWaitHistory)=>void;render(<NativeTodoPanel/>);await list();click(selectLabel(wait));
    input("原逾期提醒授权编号",otherMandate);expect(screen.getByLabelText("原前台等候编号（只读核对）")).toHaveValue("");expect(within(region()).queryByRole("button",{name:selectLabel(wait)})).toBeNull();expect(desktop.listPersonalTodoReminderWaitHistoryNative).toHaveBeenCalledTimes(1);
    vi.mocked(desktop.listPersonalTodoReminderWaitHistoryNative).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));click("读取此原授权的前台等候记录");input("原逾期提醒授权编号",mid);await act(async()=>done(data(otherMandate)));
    expect(within(region()).queryByRole("button",{name:selectLabel(wait)})).toBeNull();expect(desktop.listPersonalTodoReminderWaitHistoryNative).toHaveBeenCalledTimes(2);expect(desktop.readPersonalTodoReminderWaitStatusNative).not.toHaveBeenCalled();
  });
  it("历史选择后完整cold错原授权或领取修订不核对、不标记运行；手填原号仍可用",async()=>{
    const wrong:NativeTodoReminderWaitView={...end,mandate_id:otherMandate,record_id:rem,reminder_id:todo};
    vi.mocked(desktop.readPersonalTodoReminderWaitStatusNative).mockResolvedValueOnce(wrong).mockResolvedValueOnce({...end,revision:2});
    render(<NativeTodoPanel/>);await list();click(selectLabel(wait));click("只读核对原前台等候");expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原前台等候");
    click("只读核对原前台等候");expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原前台等候");expect(screen.queryByText("前台等候已结束")).toBeNull();
    input("原前台等候编号（只读核对）","");input("原前台等候编号（只读核对）",wait);vi.mocked(desktop.readPersonalTodoReminderWaitStatusNative).mockResolvedValueOnce(end);click("只读核对原前台等候");await screen.findByText("前台等候已结束");
  });
  it.each(["other scope","invalid ID","extra status","extra proof","bad revision","bad duration","duplicate","wrong order","unknown gap","bad coverage"])( "拒错历史 %s",async k=>{
    const h=data(),r=h.items[0];switch(k){case "other scope":h.mandate_id=otherMandate;break;case "invalid ID":r.wait_id=todo;break;case "extra status":Object.assign(r,{status:"running"});break;case "extra proof":Object.assign(r,{review_digest:proof});break;case "bad revision":r.revision=0;break;case "bad duration":r.until=iso(now+2*86400000);break;case "duplicate":h.items.push({...r});break;case "wrong order":h.items.push({...r,wait_id:other,started_at:iso(now)});break;case "unknown gap":h.coverage="partial";h.gaps=["raw"];break;case "bad coverage":h.coverage="unavailable";h.gaps=["root_unavailable"];break;}
    vi.mocked(desktop.listPersonalTodoReminderWaitHistoryNative).mockResolvedValueOnce(h);render(<NativeTodoPanel/>);input("原逾期提醒授权编号",mid);click("读取此原授权的前台等候记录");expect(await within(region()).findByRole("alert")).toHaveTextContent("无法核对");expect(within(region()).queryByRole("button",{name:selectLabel(wait)})).toBeNull();expect(desktop.readPersonalTodoReminderWaitStatusNative).not.toHaveBeenCalled();
  });
  it("partial空/不可用空不视为没有等候记录，原手填不受影响",async()=>{
    vi.mocked(desktop.listPersonalTodoReminderWaitHistoryNative).mockResolvedValueOnce({mandate_id:mid,coverage:"partial",gaps:["candidate_unverified"],items:[]}).mockResolvedValueOnce({mandate_id:mid,coverage:"unavailable",gaps:["root_unavailable"],items:[]});
    render(<NativeTodoPanel/>);input("原逾期提醒授权编号",mid);click("读取此原授权的前台等候记录");await within(region()).findByText("不能据此断言其余没有记录。");click("重新读取此原授权的前台等候记录");await within(region()).findByText("本机记录暂不可核对，不能当成没有记录");expect(within(region()).queryByText("本次完整核对没有可展示的历史记录。")).toBeNull();expect(screen.getByLabelText("原前台等候编号（只读核对）")).toBeEnabled();
  });
  it("活跃/未知原等候锁期间历史选择和读取禁用，原同号cold/Stop不受影响",async()=>{
    vi.mocked(desktop.startPersonalTodoReminderWaitNative).mockRejectedValueOnce(Error());render(<NativeTodoPanel/>);await list();await prepare();confirm();await screen.findByText(/无法确认本次前台等候是否已结束/);
    expect(btn("重新读取此原授权的前台等候记录")).toBeDisabled();expect(within(region()).getByRole("button",{name:selectLabel(wait)})).toBeDisabled();expect(btn("只读核对原前台等候")).toBeEnabled();expect(btn("请求停止原前台等候")).toBeEnabled();expect(desktop.listPersonalTodoReminderWaitHistoryNative).toHaveBeenCalledTimes(1);
  });
});

describe("前台原直接终态真创建的父摘要通知",()=>{
  it("Stop竞争也只有Start原确证created+2、found且释放owner后通知一次",async()=>{
    v={...v,due_at:iso(now-3000),phase:"due"};p={...p,due_at:v.due_at!};end={...end,due_at:p.due_at,reason:"created",check_attempted:true,result:{...v,state:"created",phase:"created",revision:3,updated_at:iso(now-600),reminder_created_at:iso(now-700),reminder_observation:"found"}};
    let done!:(v:NativeTodoReminderWaitView)=>void;vi.mocked(desktop.startPersonalTodoReminderWaitNative).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));
    const events:Array<boolean|string>=[],onApplied=vi.fn(()=>{events.push("applied");throw Error("fixture attention callback");});render(<NativeTodoPanel onTodoReminderWaitActiveChange={v=>events.push(v)} onApplied={onApplied}/>);
    await prepare();confirm();await screen.findByText("正在等待原前台等候结算");expect(onApplied).not.toHaveBeenCalled();click("请求停止原前台等候");await screen.findByText(/已核对停止请求/);expect(onApplied).not.toHaveBeenCalled();
    await act(async()=>done(end));await screen.findByText(/原提醒结算：历史已创建/);expect(onApplied).toHaveBeenCalledTimes(1);expect(onApplied).toHaveBeenCalledWith("wait");expect(events).toEqual([true,false,"applied"]);
    vi.mocked(desktop.readPersonalTodoReminderWaitStatusNative).mockResolvedValueOnce(end);click("只读核对原前台等候");await screen.findByText("前台等候已结束");expect(onApplied).toHaveBeenCalledTimes(1);
  });
  it.each(["not_found","unconfirmed","invalidated","stopped","unknown","malformed"] as const)("直接Start终态 %s 不通知，即使没有后续重派",async outcome=>{
    const onApplied=vi.fn();v={...v,due_at:iso(now-3000),phase:"due"};p={...p,due_at:v.due_at!};end={...end,due_at:p.due_at};
    if(outcome==="not_found"||outcome==="unconfirmed")end={...end,reason:"created",check_attempted:true,result:{...v,state:"created",phase:"created",revision:3,updated_at:iso(now-600),reminder_created_at:iso(now-700),reminder_observation:outcome}};
    else if(outcome==="invalidated")end={...end,reason:"invalidated",check_attempted:true,result:{...v,state:"invalidated",phase:"invalidated",revision:2,updated_at:iso(now-600)}};
    else if(outcome==="unknown"){vi.mocked(desktop.startPersonalTodoReminderWaitNative).mockResolvedValueOnce({wait_id:wait,status:"unconfirmed",mandate_id:mid,revision:1,record_id:todo,reminder_id:rem,review_digest:proof,due_at:p.due_at,started_at:end.started_at,until:p.until});}
    else if(outcome==="malformed")end={...end,wait_id:other};
    render(<NativeTodoPanel onApplied={onApplied}/>);await prepare();confirm();
    await screen.findByText(outcome==="unknown"?/本次结束结果尚未确认/:outcome==="malformed"?/无法确认本次前台等候是否已结束/:/本次前台等候已结束/);expect(onApplied).not.toHaveBeenCalled();expect(desktop.startPersonalTodoReminderWaitNative).toHaveBeenCalledTimes(1);
  });
  it("手工cold一个历史created+found原等候只显示结果，不能触发写入通知",async()=>{
    const onApplied=vi.fn();v={...v,due_at:iso(now-3000),phase:"due"};end={...end,due_at:v.due_at,reason:"created",check_attempted:true,result:{...v,state:"created",phase:"created",revision:3,updated_at:iso(now-600),reminder_created_at:iso(now-700),reminder_observation:"found"}};
    vi.mocked(desktop.readPersonalTodoReminderWaitStatusNative).mockResolvedValueOnce(end);render(<NativeTodoPanel onApplied={onApplied}/>);input("原前台等候编号（只读核对）",wait);click("只读核对原前台等候");await screen.findByText(/原提醒结算：历史已创建/);expect(onApplied).not.toHaveBeenCalled();expect(desktop.startPersonalTodoReminderWaitNative).not.toHaveBeenCalled();
  });
  it("旧前台调用已卸载后迟到真创建终态不能通知新页面",async()=>{
    v={...v,due_at:iso(now-3000),phase:"due"};p={...p,due_at:v.due_at!};end={...end,due_at:p.due_at,reason:"created",check_attempted:true,result:{...v,state:"created",phase:"created",revision:3,updated_at:iso(now-600),reminder_created_at:iso(now-700),reminder_observation:"found"}};
    let done!:(v:NativeTodoReminderWaitView)=>void;vi.mocked(desktop.startPersonalTodoReminderWaitNative).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));
    const old=vi.fn(),next=vi.fn(),a=render(<NativeTodoPanel onApplied={old}/>);await prepare();confirm();await screen.findByText("正在等待原前台等候结算");a.unmount();render(<NativeTodoPanel onApplied={next}/>);await act(async()=>done(end));expect(old).not.toHaveBeenCalled();expect(next).not.toHaveBeenCalled();
  });
});
