import {beforeEach,describe,it,expect,vi} from "vitest";
import {act,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeCalendarList,NativeCalendarItem,NativeCalendarAddPreview,NativeCalendarCancelPreview,NativeCalendarChangeReceipt} from "../desktop/types";
import NativeCalendarPanel,{type NativeCalendarAttempt} from "./NativeCalendarPanel";
vi.mock("../desktop/client",()=>({desktop:{listPersonalCalendarNative:vi.fn(),previewPersonalCalendarAddNative:vi.fn(),confirmPersonalCalendarAddNative:vi.fn(),previewPersonalCalendarCancelNative:vi.fn(),confirmPersonalCalendarCancelNative:vi.fn(),readPersonalCalendarStatusNative:vi.fn()}}));
const id=(c:string)=>"item_1_"+c.repeat(22),aID=id("a"),closedID=id("b"),newID=id("c"),hiddenID=id("d"),sha=(c:string)=>"sha256:"+c.repeat(64),base=sha("a"),proof=sha("b"),newBase=sha("c");
const text="核对资料",rawStart="2027-02-03T09:00:00.000000001+08:00",rawEnd="2027-02-03T10:00:00+08:00",start="2027-02-03T01:00:00.000000001Z",end="2027-02-03T02:00:00Z",iso=(t:number)=>new Date(t).toISOString();
let now:number,open:NativeCalendarItem,hidden:NativeCalendarItem,closed:NativeCalendarItem,list:NativeCalendarList,add:NativeCalendarAddPreview,cancel:NativeCalendarCancelPreview;
const btn=(n:string)=>screen.getByRole("button",{name:n}),click=(n:string)=>fireEvent.click(btn(n)),input=(n:string,v:string)=>fireEvent.change(screen.getByLabelText(n),{target:{value:v}});
const select=(id:string)=>"预览取消日程："+id;
function added():NativeCalendarChangeReceipt{return {action:"add",record_id:newID,base_digest:base,review_digest:proof,status:"applied",new_digest:newBase,record:add.candidate};}
function cancelled():NativeCalendarChangeReceipt{return {action:"cancel",record_id:cancel.record_id,base_digest:base,review_digest:proof,status:"applied",new_digest:newBase,record:{...cancel.record,state:"cancelled",can_cancel:false,cancelled_at:iso(now-1000),conflicts:[]}};}
beforeEach(()=>{
  vi.resetAllMocks();now=Date.now();
  open={id:aID,text:"原日程",created_at:iso(now-60000),start_at:"2027-02-03T00:00:00Z",end_at:"2027-02-03T01:30:00Z",state:"open",displayable:true,can_cancel:true,conflicts:[]};
  hidden={id:hiddenID,created_at:iso(now-60000),start_at:"2027-02-03T02:00:00Z",end_at:"2027-02-03T03:00:00Z",state:"open",displayable:false,can_cancel:true,conflicts:[]};
  closed={...open,id:closedID,text,state:"cancelled",can_cancel:false,cancelled_at:iso(now-1000),conflicts:[]};
  list={base_digest:base,status:"checked",items:[open,hidden,closed]};
  add={status:"reviewable",base_digest:base,record_id:newID,created_at:iso(now-2000),valid_until:iso(now-2000+300000),review_digest:proof,candidate:{id:newID,text,created_at:iso(now-2000),start_at:start,end_at:end,state:"open",displayable:true,can_cancel:true,conflicts:[aID]}};
  cancel={status:"reviewable",base_digest:base,record_id:aID,record:open,reviewed_at:iso(now-2000),valid_until:iso(now-2000+300000),review_digest:proof};
  vi.mocked(desktop.listPersonalCalendarNative).mockImplementation(async()=>list);vi.mocked(desktop.previewPersonalCalendarAddNative).mockImplementation(async()=>add);vi.mocked(desktop.previewPersonalCalendarCancelNative).mockImplementation(async()=>cancel);vi.mocked(desktop.confirmPersonalCalendarAddNative).mockImplementation(async()=>added());vi.mocked(desktop.confirmPersonalCalendarCancelNative).mockImplementation(async()=>cancelled());vi.mocked(desktop.readPersonalCalendarStatusNative).mockImplementation(async id=>({record_id:id,status:"not_found",base_digest:base}));
});
async function read(){click("读取本机日程");await screen.findByLabelText("日程内容");}
function substitute(a=rawStart,b=rawEnd){input("日程内容",text);input("开始时间（带时区）",a);input("结束时间（带时区）",b);}
async function prepare(){await read();substitute();click("预览新增日程");await screen.findByText("请核对新增日程");}
function confirmAdd(){fireEvent.click(screen.getByLabelText("同意仅新增这条本机日程"));click("确认新增日程");}
function confirmCancel(){fireEvent.click(screen.getByLabelText("同意仅取消这条原本机日程"));click("确认取消日程");}
describe("本机手工日程",()=>{
  it("明确读→带时区纳秒输入→预览显示半开冲突→独立同意确认，原取消历史不阻新增",async()=>{
    render(<NativeCalendarPanel/>);expect(desktop.listPersonalCalendarNative).not.toHaveBeenCalled();expect(screen.queryByLabelText("日程内容")).toBeNull();await prepare();
    expect(desktop.previewPersonalCalendarAddNative).toHaveBeenCalledWith({base_digest:base,text,start_at:start,end_at:end});
    expect(screen.getByText(/你填写的起止时间/)).toHaveTextContent(rawStart);expect(screen.getByText("时间重叠提示（不阻止手工登记）")).toBeVisible();expect(btn("确认新增日程")).toBeDisabled();
    confirmAdd();await screen.findByText("本机日程已新增");expect(desktop.confirmPersonalCalendarAddNative).toHaveBeenCalledWith({base_digest:base,text,start_at:start,end_at:end,record_id:newID,created_at:add.created_at,valid_until:add.valid_until,review_digest:proof,allow_local_calendar:true});expect(desktop.listPersonalCalendarNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalCalendarStatusNative).not.toHaveBeenCalled();
  });
  it("已应用新增回执直接归约完整清单，立即用新版本预览取消原编号、对称冲突随之清除",async()=>{
    const attempts=new Map<string,NativeCalendarAttempt>(),nextBase=sha("d");
    render(<NativeCalendarPanel calendarAttempts={attempts}/>);await prepare();confirmAdd();await screen.findByText("本机日程已新增");
    expect(desktop.listPersonalCalendarNative).toHaveBeenCalledTimes(1);
    const row=(rid:string)=>within(btn(select(rid)).closest(".ah-signal-evidence") as HTMLElement);
    // The newly inserted interval overlaps the first one, not the adjacent hidden event.
    expect(row(newID).getByText(aID)).toBeVisible();expect(row(aID).getByText(newID)).toBeVisible();
    expect(row(hiddenID).queryByText(newID)).toBeNull();expect(attempts.get(newID)?.state).toBe("closed");
    expect(screen.getByText(/当前清单由本次已核对回执更新/)).toBeVisible();
    cancel={...cancel,base_digest:newBase,record_id:newID,record:add.candidate!,review_digest:sha("e")};
    vi.mocked(desktop.confirmPersonalCalendarCancelNative).mockImplementationOnce(async()=>({...cancelled(),base_digest:newBase,review_digest:cancel.review_digest!,new_digest:nextBase}));
    click(select(newID));await screen.findByText("请核对这条原日程");
    expect(desktop.previewPersonalCalendarCancelNative).toHaveBeenCalledWith({base_digest:newBase,record_id:newID});
    expect(btn("确认取消日程")).toBeDisabled();confirmCancel();await screen.findByText("原本机日程已取消");
    expect(desktop.confirmPersonalCalendarCancelNative).toHaveBeenCalledWith({base_digest:newBase,record_id:newID,reviewed_at:cancel.reviewed_at,valid_until:cancel.valid_until,review_digest:cancel.review_digest,allow_local_calendar:true});
    expect(screen.queryByRole("button",{name:select(newID)})).toBeNull();expect(row(aID).queryByText(newID)).toBeNull();expect(row(hiddenID).queryByText(newID)).toBeNull();
    expect(screen.getByText("已取消历史（2）")).toBeVisible();expect(attempts.get(newID)).toMatchObject({action:"cancel",state:"closed"});
    // Neither a new-version projection nor a cancelled event automatically reads status.
    expect(desktop.listPersonalCalendarNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalCalendarStatusNative).not.toHaveBeenCalled();
    cancel={...cancel,base_digest:nextBase,record_id:aID,record:open,review_digest:sha("f")};click(select(aID));await screen.findByText("请核对这条原日程");expect(desktop.previewPersonalCalendarCancelNative).toHaveBeenLastCalledWith({base_digest:nextBase,record_id:aID});
  });
  it("应用回执后外部CAS变化不猜当前状态，手动新版本预览失败清除归约清单",async()=>{
    render(<NativeCalendarPanel/>);await prepare();confirmAdd();await screen.findByText("本机日程已新增");
    vi.mocked(desktop.previewPersonalCalendarCancelNative).mockRejectedValueOnce(Error("stale base"));
    click(select(newID));expect(await screen.findByRole("alert")).toHaveTextContent("取消日程预览无法核对");
    expect(desktop.previewPersonalCalendarCancelNative).toHaveBeenCalledWith({base_digest:newBase,record_id:newID});
    expect(screen.queryByLabelText("日程内容")).toBeNull();expect(screen.queryByRole("button",{name:select(aID)})).toBeNull();
    expect(desktop.listPersonalCalendarNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalCalendarCancelNative).not.toHaveBeenCalled();expect(desktop.readPersonalCalendarStatusNative).not.toHaveBeenCalled();
  });
  it("错误应用回执的同ID或冲突图不归约、不自动刷新、保留pending",async()=>{
    const attempts=new Map<string,NativeCalendarAttempt>();
    vi.mocked(desktop.confirmPersonalCalendarAddNative).mockResolvedValueOnce({...added(),record:{...add.candidate!,conflicts:[]}});
    render(<NativeCalendarPanel calendarAttempts={attempts}/>);await prepare();confirmAdd();expect(await screen.findByRole("alert")).toHaveTextContent("结果无法核对");
    expect(screen.queryByText("本机日程已新增")).toBeNull();expect(screen.queryByLabelText("日程内容")).toBeNull();
    expect(attempts.get(newID)?.state).toBe("pending");expect(desktop.listPersonalCalendarNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalCalendarStatusNative).not.toHaveBeenCalled();
  });
  it("严格归约容量不足的已核应用仍保留回执，但不还原旧清单、不重新读取",async()=>{
    const items=Array.from({length:256},(_,i):NativeCalendarItem=>({...open,id:"item_"+(1000+i)+"_"+"z".repeat(22),
      start_at:iso(Date.UTC(2026,0,1)+i*120000),end_at:iso(Date.UTC(2026,0,1)+i*120000+60000),conflicts:[]}));
    list={base_digest:base,status:"checked",items};add.candidate={...add.candidate!,conflicts:[]};
    const attempts=new Map<string,NativeCalendarAttempt>();render(<NativeCalendarPanel calendarAttempts={attempts}/>);await prepare();confirmAdd();
    await screen.findByText("本机日程已新增");expect(attempts.get(newID)?.state).toBe("closed");
    expect(screen.queryByLabelText("日程内容")).toBeNull();expect(screen.getByText(/请手动重新读取/)).toBeVisible();expect(desktop.listPersonalCalendarNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalCalendarStatusNative).not.toHaveBeenCalled();
  });
  it.each(["2027-02-03T09:00:00","2027-02-30T09:00:00+08:00","2027-02-03T24:00:00Z","2027-02-03T09:00:60Z","2027-02-03T09:00:00+24:00","2027-02-03T09:00:00-00:00","0001-01-01T00:00:00Z","2027-02-03T09:00+08:00"])( "拒绝非法起始时间 %s",async value=>{
    render(<NativeCalendarPanel/>);await read();substitute(value,rawEnd);expect(btn("预览新增日程")).toBeDisabled();expect(desktop.previewPersonalCalendarAddNative).not.toHaveBeenCalled();
  });
  it("跨时区绝对结束等于或早于开始禁；跨日/过去允许记录，拒空白和超长",async()=>{
    render(<NativeCalendarPanel/>);await read();substitute("2027-02-03T09:00:00+08:00","2027-02-03T01:00:00Z");expect(btn("预览新增日程")).toBeDisabled();
    input("结束时间（带时区）","2027-02-03T09:00:00+09:00");expect(btn("预览新增日程")).toBeDisabled();
    substitute("2025-01-01T23:55:00+08:00","2025-01-02T00:05:00+08:00");expect(btn("预览新增日程")).toBeEnabled();input("日程内容"," "+text);expect(btn("预览新增日程")).toBeDisabled();input("日程内容","报".repeat(342));expect(btn("预览新增日程")).toBeDisabled();
  });
  it("missing清单允许明确新增，不视作已读现有记录",async()=>{
    list={status:"missing",base_digest:base,items:[]};add.candidate={...add.candidate!,conflicts:[]};render(<NativeCalendarPanel/>);await read();expect(screen.getByText(/日程清单尚未创建/)).toBeVisible();substitute();click("预览新增日程");await screen.findByText("请核对新增日程");confirmAdd();await screen.findByText("本机日程已新增");
  });
  it("已有相同未取消日程仅核已有，无确认或新写",async()=>{
    const row={...open,text,start_at:start,end_at:end};list.items=[row,hidden,closed];add={status:"existing",base_digest:base,record_id:aID,existing:row};render(<NativeCalendarPanel/>);await read();substitute();click("预览新增日程");await screen.findByText("已有相同未取消日程");expect(screen.queryByRole("button",{name:"确认新增日程"})).toBeNull();expect(desktop.confirmPersonalCalendarAddNative).not.toHaveBeenCalled();
  });
  it.each(["wrong base","wrong ID","wrong text","wrong start","wrong end","wrong proof","expired","nanos mismatch","wrong conflicts","unexpected"])( "拒坏新增候选 %s",async k=>{
    switch(k){case "wrong base":add.base_digest=proof;break;case "wrong ID":add.record_id=aID;break;case "wrong text":add.candidate!.text="其他";break;case "wrong start":add.candidate!.start_at="2027-02-03T01:00:00.000000002Z";break;case "wrong end":add.candidate!.end_at="2027-02-03T02:01:00Z";break;case "wrong proof":add.review_digest=base;break;case "expired":add.valid_until=iso(now-1);break;case "nanos mismatch":add.valid_until=add.valid_until!.replace(/(\d{3})Z$/,"$1001Z");break;case "wrong conflicts":add.candidate!.conflicts=[hiddenID];break;case "unexpected":Object.assign(add,{other:"unsafe"});break;}
    render(<NativeCalendarPanel/>);await read();substitute();click("预览新增日程");expect(await screen.findByRole("alert")).toHaveTextContent("预览无法核对");expect(desktop.confirmPersonalCalendarAddNative).not.toHaveBeenCalled();
  });
  it("原未取消日程按精确ID取消，只写实际取消时间，历史折叠",async()=>{
    render(<NativeCalendarPanel/>);await read();click(select(aID));await screen.findByText("请核对这条原日程");expect(desktop.previewPersonalCalendarCancelNative).toHaveBeenCalledWith({base_digest:base,record_id:aID});expect(btn("确认取消日程")).toBeDisabled();confirmCancel();await screen.findByText("原本机日程已取消");expect(desktop.confirmPersonalCalendarCancelNative).toHaveBeenCalledWith({base_digest:base,record_id:aID,reviewed_at:cancel.reviewed_at,valid_until:cancel.valid_until,review_digest:proof,allow_local_calendar:true});expect(desktop.listPersonalCalendarNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalCalendarStatusNative).not.toHaveBeenCalled();
  });
  it("不安全旧正文不回显，但可按原ID取消；未来创建不可取消",async()=>{
    cancel={...cancel,record_id:hiddenID,record:hidden};list.items=[{...open,created_at:iso(now+10000),can_cancel:false},hidden,closed];
    render(<NativeCalendarPanel/>);await read();expect(btn(select(aID))).toBeDisabled();click(select(hiddenID));await screen.findByText("请核对这条原日程");expect(screen.getAllByText(/原文不能安全展示/).length).toBeGreaterThan(0);confirmCancel();await screen.findByText("原本机日程已取消");
  });
  it("坏冲突关系或越界列表值不视为日程",async()=>{
    open.conflicts=[hiddenID];render(<NativeCalendarPanel/>);click("读取本机日程");expect(await screen.findByRole("alert")).toHaveTextContent("列表无法核对");expect(screen.queryByLabelText("日程内容")).toBeNull();
  });
  it("新增unknown保留原ID跨挂载；not_found不推断未执行，found精确原号后才结算",async()=>{
    const attempts=new Map<string,NativeCalendarAttempt>();vi.mocked(desktop.confirmPersonalCalendarAddNative).mockResolvedValueOnce({action:"add",record_id:newID,base_digest:base,review_digest:proof,status:"unconfirmed"});
    const mounted=render(<NativeCalendarPanel calendarAttempts={attempts}/>);await prepare();confirmAdd();await screen.findByRole("alert");expect(attempts.get(newID)).toMatchObject({action:"add",state:"pending",identity:{id:newID,text,start_at:start,end_at:end}});mounted.unmount();
    render(<NativeCalendarPanel calendarAttempts={attempts}/>);await read();substitute();expect(btn("预览新增日程")).toBeDisabled();click("选择待核对原日程编号："+newID);expect(screen.getByLabelText("原日程编号（只读核对）")).toHaveValue(newID);expect(desktop.readPersonalCalendarStatusNative).not.toHaveBeenCalled();
    click("只读核对原日程");await screen.findByText(/本次未找到原编号/);expect(attempts.get(newID)?.state).toBe("pending");
    vi.mocked(desktop.readPersonalCalendarStatusNative).mockResolvedValueOnce({record_id:newID,status:"found",base_digest:newBase,record:add.candidate});click("只读核对原日程");await screen.findByText(/这是当前本机记录/);expect(attempts.get(newID)?.state).toBe("closed");expect(desktop.confirmPersonalCalendarAddNative).toHaveBeenCalledTimes(1);
  });
  it("unknown新增同ID但不可变起止漂移不结算，不能解除新增阻断",async()=>{
    const attempts=new Map<string,NativeCalendarAttempt>();vi.mocked(desktop.confirmPersonalCalendarAddNative).mockResolvedValueOnce({action:"add",record_id:newID,base_digest:base,review_digest:proof,status:"unconfirmed"});
    render(<NativeCalendarPanel calendarAttempts={attempts}/>);await prepare();confirmAdd();await screen.findByRole("alert");vi.mocked(desktop.readPersonalCalendarStatusNative).mockResolvedValueOnce({record_id:newID,status:"found",base_digest:newBase,record:{...add.candidate!,start_at:"2027-02-03T01:00:00.000000002Z"}});
    click("只读核对原日程");expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原日程编号");expect(attempts.get(newID)?.state).toBe("pending");await read();substitute();expect(btn("预览新增日程")).toBeDisabled();
  });
  it("unknown取消同ID已取消但正文漂移不结算",async()=>{
    const attempts=new Map<string,NativeCalendarAttempt>();vi.mocked(desktop.confirmPersonalCalendarCancelNative).mockRejectedValueOnce(Error());render(<NativeCalendarPanel calendarAttempts={attempts}/>);await read();click(select(aID));await screen.findByText("请核对这条原日程");confirmCancel();await screen.findByRole("alert");
    vi.mocked(desktop.readPersonalCalendarStatusNative).mockResolvedValueOnce({record_id:aID,status:"found",base_digest:newBase,record:{...cancelled().record!,text:"不同原文"}});click("只读核对原日程");expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原日程编号");expect(attempts.get(aID)?.state).toBe("pending");
  });
  it("取消unknown冷读open不重试；精确已取消才能结算",async()=>{
    const attempts=new Map<string,NativeCalendarAttempt>();vi.mocked(desktop.confirmPersonalCalendarCancelNative).mockRejectedValueOnce(Error());render(<NativeCalendarPanel calendarAttempts={attempts}/>);await read();click(select(aID));await screen.findByText("请核对这条原日程");confirmCancel();await screen.findByRole("alert");
    vi.mocked(desktop.readPersonalCalendarStatusNative).mockResolvedValueOnce({record_id:aID,status:"found",base_digest:base,record:open});click("只读核对原日程");await screen.findByText(/这是当前本机记录/);expect(attempts.get(aID)?.state).toBe("pending");await read();expect(btn(select(aID))).toBeDisabled();
    input("原日程编号（只读核对）",aID);vi.mocked(desktop.readPersonalCalendarStatusNative).mockResolvedValueOnce({record_id:aID,status:"found",base_digest:newBase,record:cancelled().record});click("只读核对原日程");await screen.findByText(/实际取消时间/);expect(attempts.get(aID)?.state).toBe("closed");expect(desktop.confirmPersonalCalendarCancelNative).toHaveBeenCalledTimes(1);
  });
  it("错误应用回执改变原起止，不能确认为已取消",async()=>{
    vi.mocked(desktop.confirmPersonalCalendarCancelNative).mockResolvedValueOnce({...cancelled(),record:{...cancelled().record!,end_at:"2027-02-03T01:20:00Z"}});
    render(<NativeCalendarPanel/>);await read();click(select(aID));await screen.findByText("请核对这条原日程");confirmCancel();expect(await screen.findByRole("alert")).toHaveTextContent("结果无法核对");expect(screen.getByLabelText("原日程编号（只读核对）")).toHaveValue(aID);expect(screen.queryByText("原本机日程已取消")).toBeNull();
  });
  it("容量1024保留未知，不开始新确认；只读仍可用",async()=>{
    const attempts=new Map<string,NativeCalendarAttempt>(Array.from({length:1024},(_,i)=>["prior-"+i,{action:"cancel",state:"pending",identity:open}]));
    render(<NativeCalendarPanel calendarAttempts={attempts}/>);await read();substitute();expect(btn("预览新增日程")).toBeDisabled();expect(btn(select(aID))).toBeDisabled();expect(attempts.size).toBe(1024);expect(screen.getByLabelText("原日程编号（只读核对）")).toBeEnabled();expect(screen.getAllByRole("button",{name:/选择待核对原日程编号：/})).toHaveLength(24);click("下一页待核对日程");expect(screen.getByRole("button",{name:"选择待核对原日程编号：prior-24"})).toBeVisible();
  });
  it("独立日程操作锁及旧实例迟到，不污染新范围",async()=>{
    let done!:(v:NativeCalendarAddPreview)=>void;vi.mocked(desktop.previewPersonalCalendarAddNative).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));const busy=vi.fn();
    const first=render(<NativeCalendarPanel onBusyChange={busy}/>);await read();substitute();click("预览新增日程");expect(busy).toHaveBeenLastCalledWith(true);expect(btn(select(aID))).toBeDisabled();first.unmount();render(<NativeCalendarPanel/>);await act(async()=>done(add));expect(screen.queryByRole("button",{name:"确认新增日程"})).toBeNull();expect(desktop.confirmPersonalCalendarAddNative).not.toHaveBeenCalled();
  });
  it("原冷读错ID不接受；disabled不触发读取",async()=>{
    const {rerender}=render(<NativeCalendarPanel disabled/>);expect(btn("读取本机日程")).toBeDisabled();rerender(<NativeCalendarPanel/>);input("原日程编号（只读核对）",aID);vi.mocked(desktop.readPersonalCalendarStatusNative).mockResolvedValueOnce({record_id:hiddenID,status:"found",base_digest:base,record:hidden});click("只读核对原日程");expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原日程编号");
    vi.mocked(desktop.readPersonalCalendarStatusNative).mockResolvedValueOnce({record_id:aID,status:"found",base_digest:base,record:open});click("只读核对原日程");const detail=await screen.findByRole("region",{name:"原日程只读状态"});expect(within(detail).getByText(/不单独证明先前/)).toBeVisible();
  });
});

describe("原日程不可展示记录的完整身份核对",()=>{
  it("旧opaque缺摘要，取消unknown后即使同元数据cancelled也不能结算",async()=>{
    const attempts=new Map<string,NativeCalendarAttempt>();cancel={...cancel,record_id:hiddenID,record:hidden};vi.mocked(desktop.confirmPersonalCalendarCancelNative).mockRejectedValueOnce(Error());
    render(<NativeCalendarPanel calendarAttempts={attempts}/>);await read();click(select(hiddenID));await screen.findByText("请核对这条原日程");confirmCancel();await screen.findByRole("alert");
    vi.mocked(desktop.readPersonalCalendarStatusNative).mockResolvedValueOnce({record_id:hiddenID,status:"found",base_digest:newBase,record:cancelled().record});click("只读核对原日程");await screen.findByRole("region",{name:"原日程只读状态"});
    expect(attempts.get(hiddenID)?.state).toBe("pending");expect(screen.getByText(/缺少完整身份摘要/)).toBeVisible();
    vi.mocked(desktop.readPersonalCalendarStatusNative).mockResolvedValueOnce({record_id:hiddenID,status:"found",base_digest:newBase,record:{...cancelled().record!,identity_digest:sha("e")}});click("只读核对原日程");await screen.findByRole("region",{name:"原日程只读状态"});expect(attempts.get(hiddenID)?.state).toBe("pending");expect(desktop.confirmPersonalCalendarCancelNative).toHaveBeenCalledTimes(1);
  });
  it("新主机opaque合法原身份摘要进入预览，冷读摘要漂移不能结算，原摘要匹配才可",async()=>{
    Object.assign(hidden,{identity_digest:sha("e")});cancel={...cancel,record_id:hiddenID,record:hidden};const attempts=new Map<string,NativeCalendarAttempt>();vi.mocked(desktop.confirmPersonalCalendarCancelNative).mockRejectedValueOnce(Error());
    render(<NativeCalendarPanel calendarAttempts={attempts}/>);await read();click(select(hiddenID));await screen.findByText("请核对这条原日程");confirmCancel();await screen.findByRole("alert");
    vi.mocked(desktop.readPersonalCalendarStatusNative).mockResolvedValueOnce({record_id:hiddenID,status:"found",base_digest:newBase,record:Object.assign({...cancelled().record!},{identity_digest:sha("f")})});click("只读核对原日程");expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原日程编号");expect(attempts.get(hiddenID)?.state).toBe("pending");
    vi.mocked(desktop.readPersonalCalendarStatusNative).mockResolvedValueOnce({record_id:hiddenID,status:"found",base_digest:newBase,record:cancelled().record});click("只读核对原日程");await screen.findByRole("region",{name:"原日程只读状态"});expect(attempts.get(hiddenID)?.state).toBe("closed");
  });

  it("有摘要的opaque旧候选，直接明确取消成功仍可安全派生已取消清单",async()=>{
    hidden.identity_digest=sha("e");cancel={...cancel,record_id:hiddenID,record:hidden};const attempts=new Map<string,NativeCalendarAttempt>();
    render(<NativeCalendarPanel calendarAttempts={attempts}/>);await read();click(select(hiddenID));await screen.findByText("请核对这条原日程");confirmCancel();await screen.findByText("原本机日程已取消");
    expect(attempts.get(hiddenID)?.state).toBe("closed");expect(attempts.get(hiddenID)?.identity.identity_digest).toBe(sha("e"));expect(btn(select(aID))).toBeEnabled();expect(screen.queryByRole("button",{name:select(hiddenID)})).toBeNull();expect(desktop.listPersonalCalendarNative).toHaveBeenCalledTimes(1);
  });
  it("旧opaque无摘要直接明确取消成功，实际回执已结算但不派生完整清单",async()=>{
    cancel={...cancel,record_id:hiddenID,record:hidden};const attempts=new Map<string,NativeCalendarAttempt>();render(<NativeCalendarPanel calendarAttempts={attempts}/>);await read();click(select(hiddenID));await screen.findByText("请核对这条原日程");confirmCancel();await screen.findByText("原本机日程已取消");
    expect(attempts.get(hiddenID)?.state).toBe("closed");expect(screen.queryByLabelText("日程内容")).toBeNull();expect(btn("读取本机日程")).toBeEnabled();expect(desktop.listPersonalCalendarNative).toHaveBeenCalledTimes(1);
  });
  it.each(["missing","changed"] as const)("新原摘要%s的直接应用回执仍未知，不显示成功",async mode=>{
    open.identity_digest=sha("e");cancel={...cancel,record_id:aID,record:open};
    const r=cancelled();if(mode==="missing")delete r.record!.identity_digest;else r.record!.identity_digest=sha("f");
    vi.mocked(desktop.confirmPersonalCalendarCancelNative).mockResolvedValueOnce(r);const attempts=new Map<string,NativeCalendarAttempt>();render(<NativeCalendarPanel calendarAttempts={attempts}/>);await read();click(select(aID));await screen.findByText("请核对这条原日程");confirmCancel();expect(await screen.findByRole("alert")).toHaveTextContent("结果无法核对");expect(attempts.get(aID)?.state).toBe("pending");expect(screen.queryByText("原本机日程已取消")).toBeNull();
  });
  it("原新增成功后重新读同ID但身份摘要漂移，禁止取消新出现的记录",async()=>{
    add.candidate!.identity_digest=sha("e");const attempts=new Map<string,NativeCalendarAttempt>();render(<NativeCalendarPanel calendarAttempts={attempts}/>);await prepare();confirmAdd();await screen.findByText("本机日程已新增");expect(btn(select(newID))).toBeEnabled();
    list={base_digest:newBase,status:"checked",items:[{...open,conflicts:[newID]},{...add.candidate!,identity_digest:sha("f")},hidden,closed]};click("重新读取本机日程");await screen.findByRole("button",{name:select(newID)});expect(btn(select(newID))).toBeDisabled();expect(btn(select(aID))).toBeEnabled();expect(desktop.previewPersonalCalendarCancelNative).not.toHaveBeenCalled();
  });
});

describe("精确日程应用回执通知当前父摘要",()=>{
  it("新增只有实际成功通知一次；读/预览/原cold不通知",async()=>{
    const onApplied=vi.fn();render(<NativeCalendarPanel onApplied={onApplied}/>);await prepare();expect(onApplied).not.toHaveBeenCalled();confirmAdd();await screen.findByText("本机日程已新增");expect(onApplied).toHaveBeenCalledTimes(1);
    click("只读核对原日程");await screen.findByText(/本次未找到原编号/);expect(onApplied).toHaveBeenCalledTimes(1);expect(desktop.listPersonalCalendarNative).toHaveBeenCalledTimes(1);
  });
  it("精确取消回执通知一次，即使旧opaque无摘要不能局部派生",async()=>{
    cancel={...cancel,record_id:hiddenID,record:hidden};const onApplied=vi.fn();render(<NativeCalendarPanel onApplied={onApplied}/>);await read();click(select(hiddenID));await screen.findByText("请核对这条原日程");expect(onApplied).not.toHaveBeenCalled();confirmCancel();await screen.findByText("原本机日程已取消");expect(onApplied).toHaveBeenCalledTimes(1);expect(screen.queryByLabelText("日程内容")).toBeNull();
  });

  it.each(["unknown","malformed"] as const)("非精确日程回执 %s 不通知",async mode=>{
    const onApplied=vi.fn();vi.mocked(desktop.confirmPersonalCalendarAddNative).mockResolvedValueOnce(mode==="unknown"?{action:"add",record_id:newID,base_digest:base,review_digest:proof,status:"unconfirmed"}:{...added(),record_id:aID});
    render(<NativeCalendarPanel onApplied={onApplied}/>);await prepare();confirmAdd();await screen.findByRole("alert");expect(onApplied).not.toHaveBeenCalled();expect(desktop.confirmPersonalCalendarAddNative).toHaveBeenCalledTimes(1);
  });
  it("已存在原日程无写入、无父摘要通知",async()=>{
    const onApplied=vi.fn(),row={...open,text,start_at:start,end_at:end};list.items=[row,hidden,closed];add={status:"existing",base_digest:base,record_id:aID,existing:row};
    render(<NativeCalendarPanel onApplied={onApplied}/>);await read();substitute();click("预览新增日程");await screen.findByText("已有相同未取消日程");expect(onApplied).not.toHaveBeenCalled();expect(desktop.confirmPersonalCalendarAddNative).not.toHaveBeenCalled();
  });
  it("卸载后的迟到应用日程回执不通知任何页面，原账本仍待核对",async()=>{
    let done!:(r:NativeCalendarChangeReceipt)=>void;vi.mocked(desktop.confirmPersonalCalendarAddNative).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));const attempts=new Map<string,NativeCalendarAttempt>(),old=vi.fn(),next=vi.fn();
    const first=render(<NativeCalendarPanel calendarAttempts={attempts} onApplied={old}/>);await prepare();confirmAdd();first.unmount();render(<NativeCalendarPanel calendarAttempts={attempts} onApplied={next}/>);await act(async()=>done(added()));expect(old).not.toHaveBeenCalled();expect(next).not.toHaveBeenCalled();expect(attempts.get(newID)?.state).toBe("pending");
  });
  it("父通知异常不改变独立日程成功回执、已结算账本或当前派生快照",async()=>{
    const attempts=new Map<string,NativeCalendarAttempt>(),onApplied=vi.fn(()=>{throw Error("fixture summary");});
    render(<NativeCalendarPanel calendarAttempts={attempts} onApplied={onApplied}/>);await prepare();confirmAdd();await screen.findByText("本机日程已新增");expect(onApplied).toHaveBeenCalledTimes(1);expect(attempts.get(newID)?.state).toBe("closed");expect(screen.queryByRole("alert")).toBeNull();expect(btn(select(newID))).toBeEnabled();
  });
});
