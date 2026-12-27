import {beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeSignalTrackView,NativeSignalWatchRequest,NativeSignalWatchPreview,NativeSignalWatchView} from "../desktop/types";
import NativeSignalWatchPanel from "./NativeSignalWatchPanel";
vi.mock("../desktop/client",()=>({desktop:{readSignalMandateStatusNative:vi.fn(),previewSignalWatchNative:vi.fn(),startSignalWatchNative:vi.fn(),requestSignalWatchStopNative:vi.fn(),readSignalWatchStatusNative:vi.fn()}}));
const id="mandate_1_"+"a".repeat(22),wid="watch_"+"c".repeat(64),other="watch_"+"d".repeat(64),record="item_1_"+"b".repeat(22),sha="sha256:"+"e".repeat(64),url="https://example.org/news",rev=3;
const iso=(n:number)=>new Date(n).toISOString();
let snapshot:NativeSignalTrackView,preview:NativeSignalWatchPreview;
const q:NativeSignalWatchRequest={mandate_id:id,revision:rev,duration_minutes:60,max_checks:1};
const btn=(s:string)=>screen.getByRole("button",{name:s});
const input=(s:string,value:string)=>fireEvent.change(screen.getByLabelText(s),{target:{value}});
function plan(req=q):NativeSignalWatchPreview{
  const c=Date.now()-1000,end=Math.min(c+req.duration_minutes*60000,Date.parse(snapshot.until!));
  return {...req,watch_id:wid,status:"reviewable",record_id:record,source_url:url,match:"公告",created_at:iso(c),until:iso(end),valid_until:iso(Math.min(end,c+300000)),review_digest:sha,
    checks:snapshot.checks!,checks_performed:snapshot.checks_performed!,interval_ns:snapshot.interval_ns!,next_at:snapshot.next_at!,mandate_until:snapshot.until!};
}
function end(p=preview):NativeSignalWatchView{return {watch_id:p.watch_id,status:"ended",mandate_id:id,review_digest:sha,base_revision:p.revision,last_revision:p.revision+1,started_at:p.created_at,until:p.until,max_checks:p.max_checks,checks_attempted:1,checks_confirmed:1,reason:"budget",last_result:"same"};}
function panel(){const onActiveChange=vi.fn(),v=render(<NativeSignalWatchPanel onActiveChange={onActiveChange}/>);input("值守原委托编号",id);return {...v,onActiveChange};}
async function read(){fireEvent.click(btn("读取值守原委托"));await screen.findByLabelText("最长值守分钟数");}
async function prep(){fireEvent.click(btn("预览前台值守"));await screen.findByText("请确认精确值守窗口");}
beforeEach(()=>{
  vi.resetAllMocks();const now=Date.now();snapshot={mandate_id:id,status:"created",state:"active",phase:"due",revision:rev,title:"公告",record_id:record,source_url:url,match:"公告",created_at:iso(now-60000),until:iso(now+7200000),next_at:iso(now-1000),interval_ns:900000000000,checks:10,checks_performed:0,tick_allowed:true};preview=plan();
  vi.mocked(desktop.readSignalMandateStatusNative).mockImplementation(async()=>snapshot);vi.mocked(desktop.previewSignalWatchNative).mockImplementation(async()=>preview);
  vi.mocked(desktop.startSignalWatchNative).mockImplementation(async()=>end());vi.mocked(desktop.requestSignalWatchStopNative).mockResolvedValue({watch_id:wid,review_digest:sha,status:"stopping"});
  vi.mocked(desktop.readSignalWatchStatusNative).mockResolvedValue({watch_id:wid,status:"not_found"});
});
describe("原委托前台限时值守",()=>{
  it("手输→冷读→预览→一次确认：精确绝对窗口与授权，真实终态后才解锁",async()=>{
    const {onActiveChange}=panel();expect(desktop.readSignalMandateStatusNative).not.toHaveBeenCalled();await read();
    expect(desktop.previewSignalWatchNative).not.toHaveBeenCalled();await prep();expect(desktop.previewSignalWatchNative).toHaveBeenCalledWith(q);
    expect(desktop.startSignalWatchNative).not.toHaveBeenCalled();fireEvent.click(btn("确认启动前台值守（允许公开读取）"));
    await screen.findByText(/本次前台值守已结束/);
    expect(desktop.startSignalWatchNative).toHaveBeenCalledWith({...q,watch_id:wid,created_at:preview.created_at,until:preview.until,valid_until:preview.valid_until,review_digest:sha,allow_public_read:true});
    expect(onActiveChange.mock.calls).toEqual([[true],[false]]);expect(desktop.readSignalWatchStatusNative).not.toHaveBeenCalled();
    await read();expect(btn("预览前台值守")).toBeDisabled();expect(desktop.startSignalWatchNative).toHaveBeenCalledTimes(1);
  });
  it("Start长等待期间Stop独立，使用原ID+proof；停止请求不等于停止，父锁仅在Start settle释放",async()=>{
    let finish!:(v:NativeSignalWatchView)=>void;vi.mocked(desktop.startSignalWatchNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const {onActiveChange}=panel();await read();await prep();fireEvent.click(btn("确认启动前台值守（允许公开读取）"));
    expect(onActiveChange.mock.calls).toEqual([[true]]);expect(btn("读取值守原委托")).toBeDisabled();expect(btn("只读核对原值守状态")).toBeDisabled();expect(btn("请求停止原值守")).toBeEnabled();
    fireEvent.click(btn("请求停止原值守"));await screen.findByText(/已核对本次停止请求/);expect(desktop.requestSignalWatchStopNative).toHaveBeenCalledWith({watch_id:wid,review_digest:sha});
    expect(onActiveChange.mock.calls).toEqual([[true]]);expect(btn("请求停止原值守")).toBeDisabled();expect(screen.queryByText(/本次前台值守已结束/)).toBeNull();
    await act(async()=>finish({...end(),reason:"cancelled",checks_attempted:0,checks_confirmed:0,last_revision:rev,last_result:undefined}));
    expect(await screen.findByText(/本次前台值守已结束/)).toBeVisible();expect(onActiveChange.mock.calls).toEqual([[true],[false]]);
    expect(desktop.startSignalWatchNative).toHaveBeenCalledTimes(1);expect(desktop.readSignalWatchStatusNative).not.toHaveBeenCalled();
  });
  it("Stop拒绝或错编号时不显示已停、父锁继续保持；可再明确请求",async()=>{
    let finish!:(v:NativeSignalWatchView)=>void;vi.mocked(desktop.startSignalWatchNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));vi.mocked(desktop.requestSignalWatchStopNative).mockResolvedValueOnce({watch_id:other,review_digest:sha,status:"stopping"});
    const {onActiveChange}=panel();await read();await prep();fireEvent.click(btn("确认启动前台值守（允许公开读取）"));fireEvent.click(btn("请求停止原值守"));
    expect(await screen.findByText(/停止请求结果尚未确认/)).toBeVisible();expect(onActiveChange.mock.calls).toEqual([[true]]);
    expect(btn("请求停止原值守")).toBeEnabled();fireEvent.click(btn("请求停止原值守"));await screen.findByText(/已核对本次停止请求/);
    await act(async()=>finish(end()));expect(onActiveChange.mock.calls).toEqual([[true],[false]]);
  });
  it("waiting状态可值守，时长超原期限时预览明确截断",async()=>{
    snapshot={...snapshot,phase:"waiting",tick_allowed:false,next_at:iso(Date.now()+900000),until:iso(Date.now()+1800000)};preview=plan();
    panel();await read();await prep();expect(screen.getByText(new RegExp("绝对截止 "+snapshot.until))).toBeVisible();fireEvent.click(btn("确认启动前台值守（允许公开读取）"));
    await screen.findByText(/本次前台值守已结束/);expect(desktop.startSignalWatchNative).toHaveBeenCalledWith(expect.objectContaining({until:snapshot.until}));
  });
  it.each([["最长值守分钟数","0"],["最长值守分钟数","1441"],["本次最多检查次数","9"],["本次最多检查次数","1.5"]])("无效范围 %s=%s",async(name,value)=>{
    panel();await read();input(name,value);expect(btn("预览前台值守")).toBeDisabled();expect(desktop.previewSignalWatchNative).not.toHaveBeenCalled();
  });
  it("未来窗口没有到期检查，或剩余次数不足时不可预览",async()=>{
    snapshot={...snapshot,phase:"waiting",tick_allowed:false,next_at:iso(Date.now()+900000),checks:2,checks_performed:1,last_check:{at:snapshot.created_at!,result:"same",digest:sha}};
    panel();await read();input("最长值守分钟数","1");expect(btn("预览前台值守")).toBeDisabled();input("最长值守分钟数","60");input("本次最多检查次数","2");expect(btn("预览前台值守")).toBeDisabled();
  });
  it.each(["pending","invalid source","expired","review_change"])("不允许值守：%s",async kind=>{
    if(kind==="pending")snapshot={...snapshot,checks_performed:1,last_check:{at:snapshot.created_at!,result:"pending",digest:sha},tick_allowed:false};
    if(kind==="invalid source")snapshot.source_url="https://example.org?x=y";if(kind==="expired"){snapshot.until=iso(Date.now()-1);snapshot.phase="expired";}if(kind==="review_change")snapshot.phase="review_change";
    panel();fireEvent.click(btn("读取值守原委托"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对为可值守状态");expect(desktop.previewSignalWatchNative).not.toHaveBeenCalled();
  });
  it.each(["wrong source","wrong revision","wrong quota","wrong deadline","wrong id"])("错误预览拒绝启动：%s",async kind=>{
    if(kind==="wrong source")preview.source_url="https://example.org/other";if(kind==="wrong revision")preview.revision++;if(kind==="wrong quota")preview.max_checks++;
    if(kind==="wrong deadline")preview.until=iso(Date.now()+86400000);if(kind==="wrong id")preview.watch_id="other";
    panel();await read();fireEvent.click(btn("预览前台值守"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对这次值守窗口");expect(desktop.startSignalWatchNative).not.toHaveBeenCalled();
  });
  it("未知或拒绝启动只手动冷读原值守号；原编号保留且无自动重试",async()=>{
    const unknown:NativeSignalWatchView={watch_id:wid,status:"unconfirmed",mandate_id:id,review_digest:sha,base_revision:rev,reason:"unknown"};
    vi.mocked(desktop.startSignalWatchNative).mockResolvedValueOnce(unknown);const {onActiveChange}=panel();await read();await prep();fireEvent.click(btn("确认启动前台值守（允许公开读取）"));
    expect(await screen.findByRole("alert")).toHaveTextContent("尚未确认");expect(screen.getByLabelText("原值守编号（只读核对）")).toHaveValue(wid);expect(desktop.readSignalWatchStatusNative).not.toHaveBeenCalled();
    expect(screen.queryByText("已结算 / 已尝试 / 上限")).toBeNull();expect(onActiveChange.mock.calls).toEqual([[true],[false]]);
    vi.mocked(desktop.readSignalWatchStatusNative).mockResolvedValueOnce(unknown);fireEvent.click(btn("只读核对原值守状态"));expect(await screen.findByText(/原值守结果尚未确认/)).toBeVisible();
    expect(desktop.readSignalWatchStatusNative).toHaveBeenCalledWith(wid);expect(desktop.startSignalWatchNative).toHaveBeenCalledTimes(1);
  });
  it("重开后凭编号冷读实际live回执可显式Stop，但不能猜测已结束",async()=>{
    const {onActiveChange}=panel();input("原值守编号（只读核对）",wid);expect(desktop.readSignalWatchStatusNative).not.toHaveBeenCalled();
    vi.mocked(desktop.readSignalWatchStatusNative).mockResolvedValueOnce({watch_id:wid,review_digest:sha,status:"running"});
    fireEvent.click(btn("只读核对原值守状态"));await screen.findByText("值守运行中",{exact:false});fireEvent.click(btn("请求停止原值守"));
    await screen.findByText(/已核对本次停止请求/);expect(desktop.requestSignalWatchStopNative).toHaveBeenCalledWith({watch_id:wid,review_digest:sha});
    expect(desktop.startSignalWatchNative).not.toHaveBeenCalled();expect(onActiveChange.mock.calls).toEqual([[true]]);
    expect(screen.getByLabelText("原值守编号（只读核对）")).toBeDisabled();expect(btn("只读核对原值守状态")).toBeEnabled();
    vi.mocked(desktop.readSignalWatchStatusNative).mockResolvedValueOnce(end());fireEvent.click(btn("只读核对原值守状态"));await screen.findByText("值守已结束",{exact:false});
    expect(onActiveChange.mock.calls).toEqual([[true],[false]]);
  });
  it("cold已核实stopping后读取失败保留父锁，仅同ID真实未知终态才解除",async()=>{
    const {onActiveChange}=panel();input("原值守编号（只读核对）",wid);
    vi.mocked(desktop.readSignalWatchStatusNative).mockResolvedValueOnce({watch_id:wid,review_digest:sha,status:"stopping"});
    fireEvent.click(btn("只读核对原值守状态"));await screen.findByText("停止请求处理中",{exact:false});
    expect(onActiveChange.mock.calls).toEqual([[true]]);expect(btn("读取值守原委托")).toBeDisabled();expect(btn("只读核对原值守状态")).toBeEnabled();
    vi.mocked(desktop.readSignalWatchStatusNative).mockRejectedValueOnce(new Error());fireEvent.click(btn("只读核对原值守状态"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原值守编号");
    expect(onActiveChange.mock.calls).toEqual([[true]]);expect(screen.getByLabelText("原值守编号（只读核对）")).toBeDisabled();
    vi.mocked(desktop.readSignalWatchStatusNative).mockResolvedValueOnce({watch_id:wid,status:"unconfirmed"});fireEvent.click(btn("只读核对原值守状态"));await screen.findByText(/原值守结果尚未确认/);
    expect(onActiveChange.mock.calls).toEqual([[true],[false]]);expect(desktop.readSignalWatchStatusNative).toHaveBeenCalledTimes(3);
  });
  it("Start传输异常保留原owner锁和停止能力；只读失败不解锁，明确同ID not_found 方释放",async()=>{
    vi.mocked(desktop.startSignalWatchNative).mockRejectedValueOnce(new Error());const {onActiveChange}=panel();await read();await prep();
    fireEvent.click(btn("确认启动前台值守（允许公开读取）"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");
    expect(onActiveChange.mock.calls).toEqual([[true]]);expect(btn("请求停止原值守")).toBeEnabled();expect(btn("读取值守原委托")).toBeDisabled();
    expect(screen.getByLabelText("原值守编号（只读核对）")).toBeDisabled();input("原值守编号（只读核对）",other);expect(screen.getByLabelText("原值守编号（只读核对）")).toHaveValue(wid);
    vi.mocked(desktop.readSignalWatchStatusNative).mockResolvedValueOnce({watch_id:other,status:"not_found"});fireEvent.click(btn("只读核对原值守状态"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原值守编号");expect(onActiveChange.mock.calls).toEqual([[true]]);
    vi.mocked(desktop.readSignalWatchStatusNative).mockRejectedValueOnce(new Error());fireEvent.click(btn("只读核对原值守状态"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原值守编号");
    expect(onActiveChange.mock.calls).toEqual([[true]]);fireEvent.click(btn("请求停止原值守"));await screen.findByText(/已核对本次停止请求/);
    expect(desktop.requestSignalWatchStopNative).toHaveBeenCalledWith({watch_id:wid,review_digest:sha});expect(onActiveChange.mock.calls).toEqual([[true]]);
    fireEvent.click(btn("只读核对原值守状态"));await screen.findByText("未找到原值守",{exact:false});expect(onActiveChange.mock.calls).toEqual([[true],[false]]);
    expect(desktop.startSignalWatchNative).toHaveBeenCalledTimes(1);expect(desktop.readSignalWatchStatusNative).toHaveBeenCalledTimes(3);
  });
  it("终态回执中的已结算次数/修订矛盾时不视为成功且持续锁定",async()=>{
    vi.mocked(desktop.startSignalWatchNative).mockResolvedValueOnce({...end(),last_revision:rev+2});
    const {onActiveChange}=panel();await read();await prep();fireEvent.click(btn("确认启动前台值守（允许公开读取）"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(screen.queryByText(/本次前台值守已结束/)).toBeNull();expect(onActiveChange.mock.calls).toEqual([[true]]);expect(btn("请求停止原值守")).toBeEnabled();
  });
});
