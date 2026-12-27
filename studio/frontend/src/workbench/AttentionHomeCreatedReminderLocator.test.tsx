import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";
import {act,cleanup,fireEvent,render,screen,waitFor,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {AttentionItem,AttentionView,NativeTodoReminderView,NativeTodoReminderAckView,NativeTodoReminderAckPreview,NativeTodoReminderAckReceipt} from "../desktop/types";
import AttentionHome from "./AttentionHome";

vi.mock("../desktop/client",()=>({desktop:Object.fromEntries([
  "nativePersonalTodosAvailable","nativePersonalTodoReminderAvailable","nativePersonalTodoReminderHistoryAvailable","nativePersonalTodoReminderWaitAvailable","nativePersonalTodoReminderAckAvailable",
  "nativeSignalReviewAvailable","nativeDiscoveryReviewAvailable","readAttention","listPersonalTodosNative","previewPersonalTodoReminderNative","confirmPersonalTodoReminderNative","readPersonalTodoReminderStatusNative",
  "checkPersonalTodoReminderNative","controlPersonalTodoReminderNative","previewPersonalTodoReminderWaitNative","startPersonalTodoReminderWaitNative","readPersonalTodoReminderWaitStatusNative","requestPersonalTodoReminderWaitStopNative","readPersonalTodoReminderAckStatusNative","confirmPersonalTodoReminderAckNative","previewPersonalTodoReminderAckNative","confirmPersonalTodoCompleteNative",
].map(k=>[k,vi.fn()]))}));
const id=(p:string,c:string)=>p+"_1_"+c.repeat(22),sha=(c:string)=>"sha256:"+c.repeat(64),iso=(n:number)=>new Date(n).toISOString();
const a=id("mandate","a"),b=id("mandate","b"),remA=id("item","x"),remB=id("item","y"),todoA=id("item","a"),todoB=id("item","b");
const legacy=id("item","z"),q={mandate_id:a,reminder_id:remA},base=sha("a"),proof=sha("b"),next=sha("c");
let now:number,A:NativeTodoReminderView,B:NativeTodoReminderView,open:NativeTodoReminderAckView,plan:NativeTodoReminderAckPreview,receipt:NativeTodoReminderAckReceipt;
const makeRow=(m:string,r:string,title:string):AttentionItem=>({id:r,title,status:"due",detail:"提醒 · 本机",reminder_locator:{mandate_id:m,reminder_id:r}});
const rowA=()=>makeRow(a,remA,"请核对逾期待办 "+todoA),rowB=()=>makeRow(b,remB,"请核对逾期待办 "+todoB);
const legacyRow:AttentionItem={id:legacy,title:"旧CLI提醒",status:"due",detail:"提醒 · 本机"};
function view():AttentionView{return {at:iso(now),agenda:[rowA(),rowB(),legacyRow],mandates:[{id:"native-todo-reminder-"+a,title:"旧B72授权到期行",detail:"原授权",status:"due"}],issues:[],opportunities:[],gaps:[]};}
const btn=(label:string)=>screen.getByRole("button",{name:label}),loc=(r:string)=>btn("定位原提醒授权（待已阅核对）："+r);
const field=()=>screen.getByLabelText("原逾期提醒授权编号"),ack=()=>screen.getByRole("region",{name:"原本机提醒已阅"});
const manualRead=()=>fireEvent.click(btn("只读核对原提醒授权"));
const manualID=(id:string)=>fireEvent.change(field(),{target:{value:id}});
function noWrite(){for(const f of [desktop.previewPersonalTodoReminderAckNative,desktop.confirmPersonalTodoReminderAckNative,desktop.checkPersonalTodoReminderNative,desktop.controlPersonalTodoReminderNative,desktop.startPersonalTodoReminderWaitNative,desktop.confirmPersonalTodoReminderNative,desktop.confirmPersonalTodoCompleteNative])expect(f).not.toHaveBeenCalled();}
function noAck(){expect(screen.queryByRole("region",{name:"原本机提醒已阅"})).toBeNull();expect(desktop.readPersonalTodoReminderAckStatusNative).not.toHaveBeenCalled();noWrite();}
function props(){return {workspace:"/synthetic",workflowError:false,workspaceReady:true,runs:[],instances:[],onRun:vi.fn(),onWorkflow:vi.fn(),onRefresh:vi.fn(async()=>{}),todoReminderAckAttempts:new Map<string,"pending"|"closed">()};}
async function mount(){const p=props(),v=render(<AttentionHome {...p}/>);await screen.findByText(rowA().title);return {...v,props:p};}
function deferred<T>(){let resolve!:(v:T)=>void;return {promise:new Promise<T>(r=>{resolve=r;}),resolve};}
function created(mid:string,todo:string,rem:string):NativeTodoReminderView{return {status:"checked",mandate_id:mid,record_id:todo,reminder_id:rem,created_at:iso(now-20000),due_at:iso(now-18000),until:iso(now+86400000-20000),updated_at:iso(now-10000),reminder_created_at:iso(now-10000),state:"created",phase:"created",revision:3,reminder_observation:"found"};}
beforeEach(()=>{
  vi.resetAllMocks();now=Date.now();A=created(a,todoA,remA);B=created(b,todoB,remB);
  open={...q,status:"open",todo_id:todoA,base_digest:base,created_at:A.reminder_created_at};
  plan={...q,base_digest:base,status:"reviewable",view:open,reviewed_at:iso(now-2000),valid_until:iso(now-2000+300000),review_digest:proof};
  receipt={...q,base_digest:base,status:"applied",review_digest:proof,new_digest:next,closed_at:iso(now-1000)};
  for(const f of [desktop.nativePersonalTodosAvailable,desktop.nativePersonalTodoReminderAvailable,desktop.nativePersonalTodoReminderAckAvailable,desktop.nativePersonalTodoReminderWaitAvailable])vi.mocked(f).mockReturnValue(true);
  vi.mocked(desktop.readAttention).mockImplementation(async()=>view());vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockImplementation(async id=>id===a?A:B);
  vi.mocked(desktop.readPersonalTodoReminderAckStatusNative).mockResolvedValue(open);vi.mocked(desktop.previewPersonalTodoReminderAckNative).mockResolvedValue(plan);vi.mocked(desktop.confirmPersonalTodoReminderAckNative).mockResolvedValue(receipt);
});
afterEach(cleanup);

describe("今日已创建的原本机提醒定位",()=>{
  it("原报文保持原题，点击0RPC；精确pair手动授权cold，再独立提醒cold/预览/明确确认，已阅局部摘要更新",async()=>{
    await mount();const agenda=within(screen.getByRole("region",{name:"今天的安排"}));expect(agenda.getByText(rowA().title)).toBeVisible();expect(agenda.getByText("旧CLI提醒")).toBeVisible();
    fireEvent.click(loc(remA));expect(field()).toHaveValue(a);expect(field()).toHaveFocus();expect(screen.getByText("今日原提醒编号："+remA+"（仅定位，仍需核对）")).toBeVisible();
    expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();noAck();
    manualRead();await screen.findByRole("region",{name:"原本机提醒已阅"});
    expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledWith(a);
    expect(desktop.readPersonalTodoReminderAckStatusNative).not.toHaveBeenCalled();noWrite();
    expect(screen.queryByRole("button",{name:"本次手动检查逾期"})).toBeNull();
    fireEvent.click(within(ack()).getByRole("button",{name:"读取原本机提醒"}));await screen.findByRole("button",{name:"预览标记已阅"});
    expect(desktop.readPersonalTodoReminderAckStatusNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalTodoReminderAckStatusNative).toHaveBeenCalledWith(q);
    fireEvent.click(btn("预览标记已阅"));await screen.findByText("请核对这条原本机提醒");
    expect(desktop.previewPersonalTodoReminderAckNative).toHaveBeenCalledWith({...q,base_digest:base});expect(btn("确认标记已阅")).toBeDisabled();expect(desktop.confirmPersonalTodoReminderAckNative).not.toHaveBeenCalled();
    vi.mocked(desktop.readAttention).mockResolvedValueOnce({...view(),agenda:[rowB(),legacyRow]});
    fireEvent.click(screen.getByLabelText("同意仅标记这条本机提醒已阅"));fireEvent.click(btn("确认标记已阅"));
    await screen.findByText("原本机提醒已标记已阅");expect(desktop.confirmPersonalTodoReminderAckNative).toHaveBeenCalledTimes(1);
    expect(desktop.confirmPersonalTodoReminderAckNative).toHaveBeenCalledWith({...q,base_digest:base,reviewed_at:plan.reviewed_at,valid_until:plan.valid_until,review_digest:proof,allow_local_acknowledge:true});
    await waitFor(()=>{const current=within(screen.getByRole("region",{name:"今天的安排"}));expect(current.queryByRole("button",{name:"定位原提醒授权（待已阅核对）："+remA})).toBeNull();expect(current.getByRole("button",{name:"定位原提醒授权（待已阅核对）："+remB})).toBeVisible();});
    expect(desktop.readAttention).toHaveBeenCalledTimes(2);expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalTodoCompleteNative).not.toHaveBeenCalled();expect(desktop.controlPersonalTodoReminderNative).not.toHaveBeenCalled();
  });
  it.each(["wrong reminder","wrong mandate","armed","pending","unknown","not found","historical missing","historical unknown"])("exact Agenda pair 不误开启已阅/检查/等待 %s",async mode=>{
    const changed=mode==="wrong reminder"?{...A,reminder_id:remB}:mode==="wrong mandate"?B:mode==="armed"?{...A,state:"armed",phase:"due",revision:1,updated_at:A.created_at,reminder_created_at:undefined,reminder_observation:undefined}:mode==="pending"?{...A,status:"unconfirmed",state:"pending",phase:"pending",revision:2,reminder_observation:"unconfirmed"}:mode==="unknown"?{mandate_id:a,status:"unconfirmed"}:mode==="not found"?{mandate_id:a,status:"not_found"}:mode==="historical missing"?{...A,reminder_observation:"not_found"}:{...A,reminder_observation:"unconfirmed"};
    vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockResolvedValueOnce(changed as NativeTodoReminderView);await mount();fireEvent.click(loc(remA));manualRead();
    if(mode==="wrong reminder"||mode==="wrong mandate"||mode==="armed")expect(await screen.findByRole("alert")).toBeVisible();
    else if(mode==="pending"||mode==="unknown")await screen.findByText("原授权结果未确认；不能再次检查或控制。");
    else if(mode==="not found")await screen.findByText("未找到原授权编号；不会自动重建或执行。");
    else await screen.findByText(/当前原提醒存在性未核实/);
    noAck();expect(screen.queryByRole("button",{name:"本次手动检查逾期"})).toBeNull();expect(screen.queryByRole("button",{name:"撤回提醒授权"})).toBeNull();expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);
  });
  it("错误旧/任意附加字段/非法pair不提供动作，普通B72授权与手填仍兼容",async()=>{
    const r=(m:unknown,rem:unknown)=>({...legacyRow,reminder_locator:{mandate_id:m,reminder_id:rem}} as AttentionItem);
    vi.mocked(desktop.readAttention).mockResolvedValue({...view(),agenda:[legacyRow,r(a,remA),r(a+"\n",legacy),r("bad",legacy),r(a,legacy+"\n"),{...r(a,legacy),status:"scheduled"}, {...r(a,legacy),reminder_locator:{mandate_id:a,reminder_id:legacy,extra:"bad"} as AttentionItem["reminder_locator"]},{...rowA(),id:todoA,reminder_locator:{mandate_id:a,reminder_id:todoA}}]});
    render(<AttentionHome {...props()}/>);await screen.findByText(rowA().title);
    expect(within(screen.getByRole("region",{name:"今天的安排"})).queryByRole("button",{name:/定位原提醒授权（待已阅核对）/})).toBeNull();expect(btn("定位原提醒授权："+a)).toBeVisible();
    fireEvent.click(btn("定位原提醒授权："+a));expect(field()).toHaveValue(a);expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();noAck();
  });
  it("没有真实Ack能力不新增已阅定位，既有due入口仍可用",async()=>{
    vi.mocked(desktop.nativePersonalTodoReminderAckAvailable).mockReturnValue(false);await mount();
    expect(screen.queryByRole("button",{name:/定位原提醒授权（待已阅核对）/})).toBeNull();expect(btn("定位原提醒授权："+a)).toBeVisible();expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();noAck();
  });
  it("换pair clears旧状态/独立同意；busy时禁用且无排队",async()=>{
    const pending=deferred<NativeTodoReminderView>();vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockReturnValueOnce(pending.promise);
    await mount();fireEvent.click(loc(remA));manualRead();expect(loc(remB)).toBeDisabled();fireEvent.click(loc(remB));expect(field()).toHaveValue(a);
    await act(async()=>pending.resolve(A));expect(loc(remB)).toBeEnabled();expect(field()).toHaveValue(a);expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);
    fireEvent.click(btn("读取原本机提醒"));await screen.findByRole("button",{name:"预览标记已阅"});fireEvent.click(btn("预览标记已阅"));await screen.findByLabelText("同意仅标记这条本机提醒已阅");
    fireEvent.click(screen.getByLabelText("同意仅标记这条本机提醒已阅"));fireEvent.click(loc(remB));expect(field()).toHaveValue(b);expect(screen.queryByRole("region",{name:"原本机提醒已阅"})).toBeNull();
    expect(screen.queryByLabelText("同意仅标记这条本机提醒已阅")).toBeNull();expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalTodoReminderAckNative).not.toHaveBeenCalled();
  });
  it("原已阅未知ledger 在定位往返後保留，同一pair不重派",async()=>{
    vi.mocked(desktop.confirmPersonalTodoReminderAckNative).mockResolvedValueOnce({...q,base_digest:base,status:"unconfirmed",review_digest:proof});
    await mount();fireEvent.click(loc(remA));manualRead();await screen.findByRole("region",{name:"原本机提醒已阅"});fireEvent.click(btn("读取原本机提醒"));await screen.findByRole("button",{name:"预览标记已阅"});fireEvent.click(btn("预览标记已阅"));await screen.findByLabelText("同意仅标记这条本机提醒已阅");fireEvent.click(screen.getByLabelText("同意仅标记这条本机提醒已阅"));fireEvent.click(btn("确认标记已阅"));await screen.findByText(/本次原提醒已阅结果仍待核对/);
    fireEvent.click(loc(remB));fireEvent.click(loc(remA));manualRead();await screen.findByRole("region",{name:"原本机提醒已阅"});fireEvent.click(btn("读取原本机提醒"));await screen.findByRole("button",{name:"预览标记已阅"});
    expect(btn("预览标记已阅")).toBeDisabled();expect(desktop.confirmPersonalTodoReminderAckNative).toHaveBeenCalledTimes(1);
  });
  it("明确普通手输清除Agenda pair，仍对手工原号进行独立核对",async()=>{
    vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockResolvedValue({...A,reminder_id:remB});await mount();
    fireEvent.click(loc(remA));manualRead();await screen.findByRole("alert");expect(screen.queryByRole("region",{name:"原本机提醒已阅"})).toBeNull();
    manualID("");manualID(a);manualRead();await screen.findByRole("region",{name:"原本机提醒已阅"});
    expect(screen.queryByText(/今日原提醒编号/)).toBeNull();expect(within(ack()).getByText(new RegExp(remB))).toBeVisible();expect(desktop.readPersonalTodoReminderAckStatusNative).not.toHaveBeenCalled();noWrite();
  });
  it("离开Today/换工作区后旧cold不得生成已阅",async()=>{
    const d=deferred<NativeTodoReminderView>();vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockReturnValueOnce(d.promise);
    const v=await mount();fireEvent.click(loc(remA));manualRead();v.unmount();render(<AttentionHome {...v.props} workspace="/synthetic-b"/>);await screen.findByText(rowA().title);
    await act(async()=>d.resolve(A));expect(field()).toHaveValue("");noAck();expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);
  });
});
