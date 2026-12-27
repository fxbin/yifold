import {beforeEach,describe,it,expect,vi} from "vitest";
import {act,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeTodoReminderView,NativeTodoReminderAckView,NativeTodoReminderAckPreview,NativeTodoReminderAckReceipt} from "../desktop/types";
import NativeTodoPanel from "./NativeTodoPanel";
vi.mock("../desktop/client",()=>({desktop:{nativePersonalTodoReminderAvailable:vi.fn(),nativePersonalTodoReminderAckAvailable:vi.fn(),nativePersonalTodoReminderWaitAvailable:vi.fn(),listPersonalTodosNative:vi.fn(),readPersonalTodoReminderStatusNative:vi.fn(),readPersonalTodoReminderAckStatusNative:vi.fn(),previewPersonalTodoReminderAckNative:vi.fn(),confirmPersonalTodoReminderAckNative:vi.fn(),checkPersonalTodoReminderNative:vi.fn(),controlPersonalTodoReminderNative:vi.fn(),confirmPersonalTodoCompleteNative:vi.fn()}}));
const todo="item_1_"+"a".repeat(22),rem="item_1_"+"b".repeat(22),other="item_1_"+"c".repeat(22),mid="mandate_"+todo.slice(5),sha=(c:string)=>"sha256:"+c.repeat(64),base=sha("a"),proof=sha("b"),newBase=sha("c");
const iso=(n:number)=>new Date(n).toISOString(),btn=(name:string)=>screen.getByRole("button",{name}),click=(name:string)=>fireEvent.click(btn(name)),input=(name:string,v:string)=>fireEvent.change(screen.getByLabelText(name),{target:{value:v}}),region=()=>screen.getByRole("region",{name:"原本机提醒已阅"});
let now:number,original:NativeTodoReminderView,v:NativeTodoReminderAckView,p:NativeTodoReminderAckPreview,r:NativeTodoReminderAckReceipt;
const q={mandate_id:mid,reminder_id:rem},request={...q,base_digest:base};
beforeEach(()=>{
  vi.resetAllMocks();now=Date.now();
  original={status:"checked",mandate_id:mid,record_id:todo,reminder_id:rem,created_at:iso(now-2*86400000),due_at:iso(now-2*86400000+1000),until:iso(now-86400000),updated_at:iso(now-2*86400000+2000),reminder_created_at:iso(now-2*86400000+2000),state:"created",phase:"created",revision:3,reminder_observation:"found"};
  v={...q,status:"open",todo_id:todo,base_digest:base,created_at:original.reminder_created_at};
  p={...request,status:"reviewable",view:v,reviewed_at:iso(now-2000),valid_until:iso(now-2000+300000),review_digest:proof};
  r={...request,status:"applied",review_digest:proof,new_digest:newBase,closed_at:iso(now-1000)};
  vi.mocked(desktop.nativePersonalTodoReminderAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodoReminderAckAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodoReminderWaitAvailable).mockReturnValue(true);
  vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockImplementation(async()=>original);vi.mocked(desktop.readPersonalTodoReminderAckStatusNative).mockImplementation(async()=>v);
  vi.mocked(desktop.previewPersonalTodoReminderAckNative).mockImplementation(async()=>p);vi.mocked(desktop.confirmPersonalTodoReminderAckNative).mockImplementation(async()=>r);
  vi.mocked(desktop.listPersonalTodosNative).mockResolvedValue({status:"checked",base_digest:base,items:[{id:todo,text:"原待办",state:"open",displayable:true,can_complete:true,created_at:original.created_at!,due_at:original.due_at}]});
});
async function coldOriginal(){input("原逾期提醒授权编号",mid);click("只读核对原提醒授权");await screen.findByRole("region",{name:"原本机提醒已阅"});}
async function read(){await coldOriginal();click("读取原本机提醒");await within(region()).findByText("未阅",{exact:true});}
async function preview(){await read();click("预览标记已阅");await within(region()).findByText("请核对这条原本机提醒");}
function confirm(){fireEvent.click(screen.getByLabelText("同意仅标记这条本机提醒已阅"));click("确认标记已阅");}
describe("原本机提醒已阅",()=>{
  it("原历史已创建且授权已过期仍可明确读→预览→同意→确认，原待办与授权不改变",async()=>{
    render(<NativeTodoPanel/>);expect(desktop.readPersonalTodoReminderAckStatusNative).not.toHaveBeenCalled();expect(screen.queryByRole("region",{name:"原本机提醒已阅"})).toBeNull();
    await coldOriginal();expect(desktop.readPersonalTodoReminderAckStatusNative).not.toHaveBeenCalled();click("读取原本机提醒");await within(region()).findByText("未阅",{exact:true});
    expect(desktop.readPersonalTodoReminderAckStatusNative).toHaveBeenCalledWith(q);click("预览标记已阅");await within(region()).findByText("请核对这条原本机提醒");expect(desktop.previewPersonalTodoReminderAckNative).toHaveBeenCalledWith(request);expect(btn("确认标记已阅")).toBeDisabled();
    confirm();await within(region()).findByText("原本机提醒已标记已阅");expect(desktop.confirmPersonalTodoReminderAckNative).toHaveBeenCalledWith({...request,reviewed_at:p.reviewed_at,valid_until:p.valid_until,review_digest:proof,allow_local_acknowledge:true});
    expect(within(region()).getByText(/实际已阅时间/)).toHaveTextContent(r.closed_at!);expect(screen.getByText(/这是历史已创建状态/)).toBeVisible();expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();expect(desktop.controlPersonalTodoReminderNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalTodoCompleteNative).not.toHaveBeenCalled();expect(desktop.readPersonalTodoReminderAckStatusNative).toHaveBeenCalledTimes(1);
  });
  it.each(["not_found","not_created","unconfirmed","closed"] as const)("原提醒 %s 只展示真实状态，无额外确认",async status=>{
    v=status==="closed"?{...v,status,closed_at:iso(now-1000)}:{...q,status};
    render(<NativeTodoPanel/>);await coldOriginal();click("读取原本机提醒");const expected=status==="not_found"?/本次未找到原提醒记录/:status==="not_created"?/未能核对为已创建/:status==="unconfirmed"?/原提醒状态未确认/:/实际已阅时间/;
    await within(region()).findByText(expected);expect(screen.queryByRole("button",{name:"预览标记已阅"})).toBeNull();expect(desktop.confirmPersonalTodoReminderAckNative).not.toHaveBeenCalled();
  });
  it("原授权pending即使观察found也不提供已阅入口",async()=>{
    original={...original,status:"unconfirmed",state:"pending",phase:"pending",revision:2};render(<NativeTodoPanel/>);input("原逾期提醒授权编号",mid);click("只读核对原提醒授权");await screen.findByText(/原授权结果未确认/);expect(screen.queryByRole("region",{name:"原本机提醒已阅"})).toBeNull();expect(desktop.readPersonalTodoReminderAckStatusNative).not.toHaveBeenCalled();
  });
  it.each(["wrong mandate","wrong reminder","wrong todo","wrong created","extra field","bare with metadata"])( "拒绝读错原提醒 %s",async kind=>{
    switch(kind){case "wrong mandate":v.mandate_id="mandate_"+other.slice(5);break;case "wrong reminder":v.reminder_id=other;break;case "wrong todo":v.todo_id=other;break;case "wrong created":v.created_at=iso(now-1000);break;case "extra field":Object.assign(v,{text:"unknown"});break;case "bare with metadata":v.status="unconfirmed";break;}
    render(<NativeTodoPanel/>);await coldOriginal();click("读取原本机提醒");expect(await within(region()).findByRole("alert")).toHaveTextContent("无法核对原本机提醒");expect(screen.queryByRole("button",{name:"预览标记已阅"})).toBeNull();
  });
  it.each(["wrong base","wrong review proof","wrong expiry","nanos mismatch","wrong ID","wrong view","extra field","wrong timezone"])( "拒绝坏预览 %s",async kind=>{
    switch(kind){case "wrong base":p.base_digest=proof;break;case "wrong review proof":p.review_digest=base;break;case "wrong expiry":p.valid_until=iso(now-1);break;case "nanos mismatch":p.valid_until=p.valid_until!.replace(/(\d{3})Z$/,"$1001Z");break;case "wrong ID":p.reminder_id=other;break;case "wrong view":p.view={...v,todo_id:other};break;case "extra field":Object.assign(p,{state:"closed"});break;case "wrong timezone":p.reviewed_at=p.reviewed_at!.replace(/Z$/,"+00:00");break;}
    render(<NativeTodoPanel/>);await read();click("预览标记已阅");expect(await within(region()).findByRole("alert")).toHaveTextContent("预览无法核对");expect(screen.queryByRole("button",{name:"确认标记已阅"})).toBeNull();expect(desktop.confirmPersonalTodoReminderAckNative).not.toHaveBeenCalled();
  });
  it("existing已阅回执只能显示历史，不写入",async()=>{
    p={...request,status:"existing",view:{...v,status:"closed",closed_at:iso(now-1000)}};render(<NativeTodoPanel/>);await read();click("预览标记已阅");await within(region()).findByText("原本机提醒已阅；没有重复写入。");expect(desktop.confirmPersonalTodoReminderAckNative).not.toHaveBeenCalled();
  });
  it("unknown保留同进程原双号，换页/重挂后只允许原冷读；当前open不推断前操作未发生",async()=>{
    const attempts=new Map<string,"pending"|"closed">();vi.mocked(desktop.confirmPersonalTodoReminderAckNative).mockResolvedValueOnce({...request,review_digest:proof,status:"unconfirmed"});
    const a=render(<NativeTodoPanel ackAttempts={attempts}/>);await preview();confirm();await within(region()).findByRole("alert");
    expect(attempts.get(mid+":"+rem)).toBe("pending");expect(desktop.readPersonalTodoReminderAckStatusNative).toHaveBeenCalledTimes(1);
    a.unmount();render(<NativeTodoPanel ackAttempts={attempts}/>);await read();expect(btn("预览标记已阅")).toBeDisabled();expect(within(region()).getByText(/不能据此确认先前操作没有执行/)).toBeVisible();
    v={...v,status:"closed",base_digest:newBase,closed_at:iso(now-1000)};click("读取原本机提醒");await within(region()).findByText(/实际已阅时间/);expect(attempts.get(mid+":"+rem)).toBe("closed");expect(desktop.confirmPersonalTodoReminderAckNative).toHaveBeenCalledTimes(1);
  });
  it("错误应用回执仍未知，仅原cold；不伪造成功",async()=>{
    r={...r,closed_at:iso(now-3000)};const attempts=new Map<string,"pending"|"closed">();render(<NativeTodoPanel ackAttempts={attempts}/>);await preview();confirm();expect(await within(region()).findByRole("alert")).toHaveTextContent("无法核对");expect(attempts.get(mid+":"+rem)).toBe("pending");expect(screen.queryByText("原本机提醒已标记已阅")).toBeNull();expect(desktop.confirmPersonalTodoReminderAckNative).toHaveBeenCalledTimes(1);
  });
  it("过程锁父提醒、普通待办、前台等待；旧实例迟到预览不进入新scope",async()=>{
    let done!:(r:NativeTodoReminderAckPreview)=>void;vi.mocked(desktop.previewPersonalTodoReminderAckNative).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));
    const a=render(<NativeTodoPanel/>);click("读取本机待办");await screen.findByRole("button",{name:"预览完成待办："+todo});await read();click("预览标记已阅");expect(btn("预览完成待办："+todo)).toBeDisabled();expect(btn("只读核对原提醒授权")).toBeDisabled();expect(btn("只读核对原前台等候")).toBeDisabled();a.unmount();render(<NativeTodoPanel/>);await act(async()=>done(p));expect(screen.queryByRole("button",{name:"确认标记已阅"})).toBeNull();expect(desktop.confirmPersonalTodoReminderAckNative).not.toHaveBeenCalled();
  });
  it("未知账本1024已满不淘汰旧记录，仍只读",async()=>{
    const attempts=new Map<string,"pending"|"closed">(Array.from({length:1024},(_,i)=>["old-"+i,"pending"]));
    render(<NativeTodoPanel ackAttempts={attempts}/>);await read();expect(btn("预览标记已阅")).toBeDisabled();expect(within(region()).getByText(/容量已达上限/)).toBeVisible();expect(attempts.size).toBe(1024);expect(desktop.confirmPersonalTodoReminderAckNative).not.toHaveBeenCalled();
  });
  it("无实际capability时保留既有created但没有已阅入口",async()=>{
    vi.mocked(desktop.nativePersonalTodoReminderAckAvailable).mockReturnValue(false);render(<NativeTodoPanel/>);input("原逾期提醒授权编号",mid);click("只读核对原提醒授权");await screen.findByText(/这是历史已创建状态/);expect(screen.queryByRole("region",{name:"原本机提醒已阅"})).toBeNull();
  });
});

describe("精确已阅实际回执的父摘要通知",()=>{
  it("原已阅精确成功一次通知；普通原cold不通知",async()=>{
    const onApplied=vi.fn(()=>{throw Error("fixture attention callback");});render(<NativeTodoPanel onApplied={onApplied}/>);await preview();expect(onApplied).not.toHaveBeenCalled();confirm();await within(region()).findByText("原本机提醒已标记已阅");expect(onApplied).toHaveBeenCalledTimes(1);
    v={...v,status:"closed",base_digest:newBase,closed_at:r.closed_at};click("读取原本机提醒");await within(region()).findByText(/实际已阅时间/);expect(onApplied).toHaveBeenCalledTimes(1);
  });
  it.each(["unknown","malformed"] as const)("%s已阅不通知，即使随后只读得到已阅",async outcome=>{
    const onApplied=vi.fn();vi.mocked(desktop.confirmPersonalTodoReminderAckNative).mockResolvedValueOnce(outcome==="unknown"?{...request,review_digest:proof,status:"unconfirmed"}:{...r,closed_at:iso(now-3000)});
    render(<NativeTodoPanel onApplied={onApplied}/>);await preview();confirm();await within(region()).findByRole("alert");expect(onApplied).not.toHaveBeenCalled();v={...v,status:"closed",base_digest:newBase,closed_at:iso(now-1000)};click("读取原本机提醒");await within(region()).findByText(/实际已阅时间/);expect(onApplied).not.toHaveBeenCalled();
  });
  it("已有已阅只展示历史，无父摘要通知",async()=>{
    const onApplied=vi.fn();p={...request,status:"existing",view:{...v,status:"closed",closed_at:iso(now-1000)}};render(<NativeTodoPanel onApplied={onApplied}/>);await read();click("预览标记已阅");await within(region()).findByText("原本机提醒已阅；没有重复写入。");expect(onApplied).not.toHaveBeenCalled();
  });
});
