import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";
import {act,cleanup,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeCalendarItem,NativeCalendarList,NativeCalendarReschedulePreview,NativeCalendarRescheduleReceipt,NativeCalendarRescheduleStatusView} from "../desktop/types";
import NativeCalendarPanel,{type NativeCalendarAttempt} from "./NativeCalendarPanel";
vi.mock("../desktop/client",()=>({desktop:Object.fromEntries([
  "nativePersonalCalendarRescheduleAvailable","listPersonalCalendarNative","previewPersonalCalendarAddNative","confirmPersonalCalendarAddNative","previewPersonalCalendarCancelNative","confirmPersonalCalendarCancelNative","readPersonalCalendarStatusNative",
  "previewPersonalCalendarRescheduleNative","confirmPersonalCalendarRescheduleNative","readPersonalCalendarRescheduleStatusNative",
].map(n=>[n,vi.fn()]))}));
const id=(c:string)=>"item_1_"+c.repeat(22),D=(c:string)=>"sha256:"+c.repeat(64),A=id("a"),B=id("b"),P=id("p"),base=D("a"),proof=D("b"),newBase=D("c"),oldHash=D("d"),newHash=D("e");
const oldStart="2027-04-02T00:00:00Z",oldEnd="2027-04-02T01:00:00Z",rawStart="2027-04-02T09:00:00.000000001+08:00",rawEnd="2027-04-02T10:00:00+08:00",start="2027-04-02T01:00:00.000000001Z",end="2027-04-02T02:00:00Z";
const iso=(n:number)=>new Date(n).toISOString();
let now:number,old:NativeCalendarItem,peer:NativeCalendarItem,candidate:NativeCalendarItem,list:NativeCalendarList,p:NativeCalendarReschedulePreview,r:NativeCalendarRescheduleReceipt,cold:NativeCalendarRescheduleStatusView;
const btn=(name:string)=>screen.getByRole("button",{name}),click=(name:string)=>fireEvent.click(btn(name)),change=(name:string,value:string)=>fireEvent.change(screen.getByLabelText(name),{target:{value}});
const select=(i=A)=>"选择改期日程："+i,choosePair="选择待核对原改期："+A,confirm=()=>btn("确认原日程改期"),consent=()=>screen.getByLabelText("同意只将此原日程原子改期为上述替代日程");
const noLegacy=()=>{for(const f of [desktop.previewPersonalCalendarAddNative,desktop.confirmPersonalCalendarAddNative,desktop.previewPersonalCalendarCancelNative,desktop.confirmPersonalCalendarCancelNative])expect(f).not.toHaveBeenCalled();};
const cancelled=(row:NativeCalendarItem,at=iso(now-1000)):NativeCalendarItem=>({...row,state:"cancelled",can_cancel:false,cancelled_at:at,conflicts:[]});
const applied=():Extract<NativeCalendarRescheduleReceipt,{status:"applied"}>=>({action:"reschedule",status:"applied",base_digest:base,review_digest:proof,record_id:A,replacement_id:B,new_digest:newBase,record:cancelled(old),replacement:candidate});
const unknown=():NativeCalendarRescheduleReceipt=>({action:"reschedule",status:"unconfirmed",base_digest:base,review_digest:proof,record_id:A,replacement_id:B});
const checked=():Extract<NativeCalendarRescheduleStatusView,{status:"checked"}>=>({record_id:A,replacement_id:B,status:"checked",base_digest:newBase,record:cancelled(old),replacement:candidate});
const req=()=>({base_digest:base,record_id:A,identity_digest:oldHash,start_at:start,end_at:end});
beforeEach(()=>{
  vi.resetAllMocks();now=Date.now();
  old={id:A,identity_digest:oldHash,text:"原合成预约",created_at:iso(now-60000),start_at:oldStart,end_at:oldEnd,state:"open",displayable:true,can_cancel:true,conflicts:[]};
  peer={id:P,text:"另一个安排",identity_digest:D("f"),created_at:iso(now-90000),start_at:"2027-04-02T01:30:00Z",end_at:"2027-04-02T02:30:00Z",state:"open",displayable:true,can_cancel:true,conflicts:[]};
  candidate={id:B,text:old.text,identity_digest:newHash,created_at:iso(now-2000),start_at:start,end_at:end,state:"open",displayable:true,can_cancel:true,conflicts:[P]};
  list={base_digest:base,status:"checked",items:[old,peer]};
  p={base_digest:base,record_id:A,replacement_id:B,status:"reviewable",reviewed_at:candidate.created_at,valid_until:iso(now-2000+300000),review_digest:proof,record:old,candidate};
  r=applied();cold=checked();
  vi.mocked(desktop.nativePersonalCalendarRescheduleAvailable).mockReturnValue(true);
  vi.mocked(desktop.listPersonalCalendarNative).mockImplementation(async()=>list);
  vi.mocked(desktop.previewPersonalCalendarRescheduleNative).mockImplementation(async()=>p);
  vi.mocked(desktop.confirmPersonalCalendarRescheduleNative).mockImplementation(async()=>r);
  vi.mocked(desktop.readPersonalCalendarRescheduleStatusNative).mockImplementation(async()=>cold);
  vi.mocked(desktop.readPersonalCalendarStatusNative).mockImplementation(async record_id=>({record_id,status:"found",base_digest:newBase,record:record_id===A?cancelled(old):candidate}));
});
afterEach(cleanup);
async function read(){click("读取本机日程");await screen.findByLabelText("日程内容");}
async function plan(){await read();click(select());change("改期开始时间（带时区）",rawStart);change("改期结束时间（带时区）",rawEnd);click("预览原日程改期");await screen.findByText("请核对原日程与替代日程");}
function approve(){fireEvent.click(consent());fireEvent.click(confirm());}
function addDraft(){change("日程内容","另一安排");change("开始时间（带时区）",rawStart);change("结束时间（带时区）",rawEnd);}
describe("本机日程原子改期（明确用户授权）",()=>{
  it("0自动读取、原时间不变不可预览、绝对纳秒改期同标题双记录及重叠，独立确认仅一次原子接口并提醒父一次",async()=>{
    const attempts=new Map<string,NativeCalendarAttempt>(),onApplied=vi.fn(),onBusyChange=vi.fn();render(<NativeCalendarPanel calendarAttempts={attempts} onApplied={onApplied} onBusyChange={onBusyChange}/>);
    expect(desktop.listPersonalCalendarNative).not.toHaveBeenCalled();expect(desktop.readPersonalCalendarRescheduleStatusNative).not.toHaveBeenCalled();await read();click(select());
    expect(screen.getByLabelText("改期开始时间（带时区）")).toHaveValue(oldStart);expect(btn("预览原日程改期")).toBeDisabled();change("改期开始时间（带时区）","2027-04-02T08:00:00+08:00");change("改期结束时间（带时区）","2027-04-02T09:00:00+08:00");expect(btn("预览原日程改期")).toBeDisabled();
    change("改期开始时间（带时区）",rawStart);change("改期结束时间（带时区）",rawEnd);click("预览原日程改期");await screen.findByText("请核对原日程与替代日程");
    expect(desktop.previewPersonalCalendarRescheduleNative).toHaveBeenCalledWith(req());expect(screen.getByText("拟替代日程（原编号保留历史）")).toBeVisible();expect(screen.getByText("时间重叠提示（不阻止手工登记）")).toBeVisible();expect(confirm()).toBeDisabled();expect(consent()).not.toBeChecked();expect(onApplied).not.toHaveBeenCalled();
    approve();await screen.findByText("原日程改期已核对应用");expect(desktop.confirmPersonalCalendarRescheduleNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalCalendarRescheduleNative).toHaveBeenCalledWith({...req(),replacement_id:B,reviewed_at:p.reviewed_at,valid_until:p.valid_until,review_digest:proof,allow_local_calendar:true});
    expect(attempts.get(A)).toMatchObject({action:"reschedule",state:"closed"});expect(attempts.get(B)).toMatchObject({action:"reschedule",state:"closed"});
    expect(onApplied).toHaveBeenCalledTimes(1);expect(onBusyChange.mock.calls.map(([v])=>v)).toEqual([true,false,true,false,true,false]);
    expect(desktop.listPersonalCalendarNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalCalendarRescheduleStatusNative).not.toHaveBeenCalled();expect(desktop.readPersonalCalendarStatusNative).not.toHaveBeenCalled();expect(screen.queryByLabelText("日程内容")).toBeNull();noLegacy();
  });
  it.each(["invalid timezone","end before","same instant"] as const)("非法或未改变改期不发请求：%s",async mode=>{
    render(<NativeCalendarPanel/>);await read();click(select());
    if(mode==="invalid timezone")change("改期开始时间（带时区）","2027-04-02T09:00:00-00:00");
    if(mode==="end before")change("改期开始时间（带时区）",rawEnd);
    if(mode==="same instant"){change("改期开始时间（带时区）","2027-04-02T08:00:00+08:00");change("改期结束时间（带时区）","2027-04-02T09:00:00+08:00");}
    expect(btn("预览原日程改期")).toBeDisabled();click("预览原日程改期");expect(desktop.previewPersonalCalendarRescheduleNative).not.toHaveBeenCalled();noLegacy();
  });
  it.each(["old hash","old interval","new ID","same ID","new text","new hash","new interval","created time","conflicts old","conflicts missing","expired","extra"] as const)("坏预览拒绝确认 %s",async mode=>{
    if(mode==="old hash")p={...p,record:{...old,identity_digest:D("1")}};
    if(mode==="old interval")p={...p,record:{...old,start_at:"2027-04-02T00:00:00.000000001Z"}};
    if(mode==="new ID")p={...p,replacement_id:P};
    if(mode==="same ID")p={...p,replacement_id:A,candidate:{...candidate,id:A}};
    if(mode==="new text")p={...p,candidate:{...candidate,text:"换成其他标题"}};
    if(mode==="new hash")p={...p,candidate:{...candidate,identity_digest:oldHash}};
    if(mode==="new interval")p={...p,candidate:{...candidate,start_at:"2027-04-02T01:00:00.000000002Z"}};
    if(mode==="created time")p={...p,candidate:{...candidate,created_at:iso(now-3000)}};
    if(mode==="conflicts old")p={...p,candidate:{...candidate,conflicts:[A,P]}};
    if(mode==="conflicts missing")p={...p,candidate:{...candidate,conflicts:[]}};
    if(mode==="expired")p={...p,reviewed_at:iso(now-400000),valid_until:iso(now-100000)};
    if(mode==="extra")p={...p,unexpected:"不得渲染"} as NativeCalendarReschedulePreview;
    render(<NativeCalendarPanel/>);await read();click(select());change("改期开始时间（带时区）",rawStart);change("改期结束时间（带时区）",rawEnd);click("预览原日程改期");expect(await screen.findByRole("alert")).toHaveTextContent(/改期预览无法核对/);expect(screen.queryByRole("button",{name:"确认原日程改期"})).toBeNull();expect(desktop.confirmPersonalCalendarRescheduleNative).not.toHaveBeenCalled();noLegacy();
  });
  it.each(["unknown","wrong pair","wrong replacement","wrong close","wrong proof","transport"] as const)("未确认原子改期保留两个原身份且绝不自动核对 %s",async mode=>{
    const attempts=new Map<string,NativeCalendarAttempt>(),onApplied=vi.fn();
    if(mode==="unknown")r=unknown();
    if(mode==="wrong pair")r={...applied(),replacement_id:P};
    if(mode==="wrong replacement")r={...applied(),replacement:{...candidate,identity_digest:D("1")}};
    if(mode==="wrong close")r={...applied(),record:cancelled(old,iso(now-3000))};
    if(mode==="wrong proof")r={...applied(),review_digest:D("1")};
    if(mode==="transport")vi.mocked(desktop.confirmPersonalCalendarRescheduleNative).mockRejectedValueOnce(Error("fixture"));
    const mounted=render(<NativeCalendarPanel calendarAttempts={attempts} onApplied={onApplied}/>);await plan();approve();await screen.findByRole("alert");
    expect(attempts.get(A)).toMatchObject({action:"reschedule",state:"pending"});expect(attempts.get(B)).toMatchObject({action:"reschedule",state:"pending"});expect(onApplied).not.toHaveBeenCalled();expect(desktop.readPersonalCalendarRescheduleStatusNative).not.toHaveBeenCalled();expect(desktop.readPersonalCalendarStatusNative).not.toHaveBeenCalled();noLegacy();
    mounted.unmount();render(<NativeCalendarPanel calendarAttempts={attempts} onApplied={onApplied}/>);expect(screen.getByText("原日程写入待核对")).toBeVisible();
    click(choosePair);expect(screen.getByLabelText("改期原日程编号")).toHaveValue(A);expect(screen.getByLabelText("改期替代日程编号")).toHaveValue(B);expect(desktop.readPersonalCalendarRescheduleStatusNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalCalendarRescheduleNative).toHaveBeenCalledTimes(1);
    await read();addDraft();expect(btn("预览新增日程")).toBeDisabled();expect(btn(select())).toBeDisabled();expect(btn("预览取消日程："+A)).toBeDisabled();expect(btn(select(P))).toBeEnabled();
    expect(onApplied).not.toHaveBeenCalled();noLegacy();
  });
  it.each(["no row","no replacement","unknown","bad pair","mismatch old","mismatch replacement","late close","match open","match later cancelled"] as const)("只读同一pair核对 %s，单号不能释放未知",async mode=>{
    const attempts=new Map<string,NativeCalendarAttempt>(),onApplied=vi.fn();r=unknown();render(<NativeCalendarPanel calendarAttempts={attempts} onApplied={onApplied}/>);await plan();approve();await screen.findByRole("alert");
    click("只读核对原日程");await screen.findByText("原日程只读状态");expect(attempts.get(A)?.state).toBe("pending");expect(attempts.get(B)?.state).toBe("pending");
    if(mode==="no row"){const {record,...rest}=checked();void record;cold=rest;}
    if(mode==="no replacement"){const {replacement,...rest}=checked();void replacement;cold=rest;}
    if(mode==="unknown")cold={status:"unconfirmed",record_id:A,replacement_id:B};
    if(mode==="bad pair")cold={...checked(),replacement_id:P};
    if(mode==="mismatch old")cold={...checked(),record:cancelled({...old,identity_digest:D("1")})};
    if(mode==="mismatch replacement")cold={...checked(),replacement:{...candidate,start_at:"2027-04-02T01:00:00.000000002Z"}};
    if(mode==="late close")cold={...checked(),record:cancelled(old,iso(now-3000))};
    if(mode==="match later cancelled")cold={...checked(),replacement:cancelled(candidate,iso(now-500))};
    click(choosePair);expect(desktop.readPersonalCalendarRescheduleStatusNative).not.toHaveBeenCalled();change("改期替代日程编号",P);expect(btn("只读同时核对原改期")).toBeDisabled();change("改期替代日程编号",B);click("只读同时核对原改期");
    if(mode==="bad pair")await screen.findByRole("alert");else await screen.findByText(mode==="unknown"?/原改期当前状态尚未确认/:/^当前原日程$/);
    expect(desktop.readPersonalCalendarRescheduleStatusNative).toHaveBeenCalledWith({record_id:A,replacement_id:B});
    const expected=mode.startsWith("match")?"closed":"pending";expect(attempts.get(A)?.state).toBe(expected);expect(attempts.get(B)?.state).toBe(expected);expect(onApplied).not.toHaveBeenCalled();expect(desktop.confirmPersonalCalendarRescheduleNative).toHaveBeenCalledTimes(1);noLegacy();
  });
  it("重开无本进程领取可手输两个原编号只读当前事实，仍无写入归因或自动操作",async()=>{
    render(<NativeCalendarPanel/>);change("改期原日程编号",A);change("改期替代日程编号",B);expect(desktop.readPersonalCalendarRescheduleStatusNative).not.toHaveBeenCalled();click("只读同时核对原改期");await screen.findByText(/以上仅为同一次本机当前核对，不能归因/);
    expect(desktop.readPersonalCalendarRescheduleStatusNative).toHaveBeenCalledWith({record_id:A,replacement_id:B});expect(desktop.confirmPersonalCalendarRescheduleNative).not.toHaveBeenCalled();expect(desktop.listPersonalCalendarNative).not.toHaveBeenCalled();
  });
  it("旧宿主、旧无身份原文或不可见原文不允许新改期，旧取消仍可独立明确",async()=>{
    vi.mocked(desktop.nativePersonalCalendarRescheduleAvailable).mockReturnValue(false);const mounted=render(<NativeCalendarPanel/>);await read();expect(screen.queryByRole("button",{name:select()})).toBeNull();expect(btn("预览取消日程："+A)).toBeEnabled();mounted.unmount();
    vi.mocked(desktop.nativePersonalCalendarRescheduleAvailable).mockReturnValue(true);list={...list,items:[{...old,identity_digest:undefined},{...peer,displayable:false,text:undefined}]};render(<NativeCalendarPanel/>);await read();expect(screen.queryByRole("button",{name:select()})).toBeNull();expect(screen.queryByRole("button",{name:select(P)})).toBeNull();expect(btn("预览取消日程："+A)).toBeEnabled();
  });
  it("改期完成当前回执清单未自动重读，替代日程可下次明确读后单独操作",async()=>{
    const attempts=new Map<string,NativeCalendarAttempt>();render(<NativeCalendarPanel calendarAttempts={attempts}/>);await plan();approve();await screen.findByText("原日程改期已核对应用");
    list={base_digest:newBase,status:"checked",items:[candidate,{...peer,conflicts:[B]},cancelled(old)]};await read();expect(btn(select(B))).toBeEnabled();expect(btn("预览取消日程："+B)).toBeEnabled();expect(screen.queryByRole("button",{name:select()})).toBeNull();
  });
  it("确认未结算跨卸载保留pair、迟到不通知父；复原仍需手动同pair核对",async()=>{
    let resolve!:(v:NativeCalendarRescheduleReceipt)=>void;vi.mocked(desktop.confirmPersonalCalendarRescheduleNative).mockReturnValueOnce(new Promise(r=>resolve=r));const map=new Map<string,NativeCalendarAttempt>(),onApplied=vi.fn();
    const oldPanel=render(<NativeCalendarPanel calendarAttempts={map} onApplied={onApplied}/>);await plan();approve();oldPanel.unmount();render(<NativeCalendarPanel calendarAttempts={map} onApplied={onApplied}/>);await act(async()=>resolve(applied()));
    expect(map.get(A)?.state).toBe("pending");expect(map.get(B)?.state).toBe("pending");expect(onApplied).not.toHaveBeenCalled();expect(desktop.readPersonalCalendarRescheduleStatusNative).not.toHaveBeenCalled();expect(screen.queryByText("原日程改期已核对应用")).toBeNull();
  });
});
