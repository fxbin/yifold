import {beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen,waitFor,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {AttentionView,NativeSignalTrackView,NativeSignalBackgroundWatchPreview,NativeSignalBackgroundWatchRequest,NativeSignalBackgroundWatchReceipt,NativeSignalBackgroundWatchView,NativeSignalBackgroundWatchHistory,NativeSignalWatchHistory} from "../desktop/types";
import AttentionHome from "./AttentionHome";

// Actual Today parent and native panels; all desktop business responses are
// synthetic DTOs. No GET, model, native process, or backend action in this test.
const operations=[
  "readAttention","readSignalMandateStatusNative","previewSignalBackgroundWatchNative","startSignalBackgroundWatchNative",
  "readSignalBackgroundWatchStatusNative","listSignalBackgroundWatchHistoryNative",
  "listSignalWatchHistoryNative","readSignalWatchStatusNative","previewSignalWatchNative","startSignalWatchNative","requestSignalWatchStopNative",
  "tickSignalMandateNative","controlSignalMandateNative",
] as const;
vi.mock("../desktop/client",()=>({desktop:Object.fromEntries([
  "readAttention","readSignalMandateStatusNative","previewSignalBackgroundWatchNative","startSignalBackgroundWatchNative",
  "readSignalBackgroundWatchStatusNative","listSignalBackgroundWatchHistoryNative",
  "listSignalWatchHistoryNative","readSignalWatchStatusNative","previewSignalWatchNative","startSignalWatchNative","requestSignalWatchStopNative",
  "tickSignalMandateNative","controlSignalMandateNative",
  "nativeSignalBackgroundWatchAvailable","signalBackgroundWatchAvailable","nativeSignalWatchHistoryAvailable",
].map(k=>[k,vi.fn()]))}));
const id=(c:string)=>"mandate_1_"+c.repeat(22),watch=(c:string)=>"watch_"+c.repeat(64),sha=(c:string)=>"sha256:"+c.repeat(64);
const rev=3,mOld=id("b"),wOld=watch("b"),wFront=watch("c"),proof=sha("d");
let m:string,w:string,original:{mandate_id:string;revision:number;watch_id:string},scenario=0;
const record="item_1_"+"f".repeat(22),url="https://example.org/notices",sourceMatch="社区公告";
const iso=(n:number)=>new Date(n).toISOString().replace(/\.000Z$/,"Z").replace(/(\.\d*?[1-9])0+Z$/,"$1Z");
const onRefresh=vi.fn(async()=>{});
const props=()=>({workspace:"",workflowError:false,runs:[],instances:[],onRun:vi.fn(),onWorkflow:vi.fn(),onRefresh});
const calls=()=>Object.fromEntries(operations.map(n=>[n,vi.mocked(desktop[n]).mock.calls.length] as const).filter(([,n])=>n>0));
const panel=()=>within(screen.getByRole("region",{name:"后台一次公开检查"}));
const oldPanel=()=>within(screen.getByRole("region",{name:"原值守回执"}));
const btn=(name:string)=>panel().getByRole("button",{name});
const field=(name:string)=>panel().getByLabelText(name);
const readInput="后台检查原委托编号",durationInput="最长后台公开检查分钟数";
const coldMandate="原后台值守委托编号（只读核对）",coldRevision="原后台值守修订（只读核对）",coldWatch="原后台值守编号（只读核对）";
const consent="同意本次有限后台窗口最多读取原公开网址一次";
let snapshot:NativeSignalTrackView,preview:NativeSignalBackgroundWatchPreview,index:NativeSignalBackgroundWatchHistory,cold:NativeSignalBackgroundWatchView,legacy:NativeSignalWatchHistory;
function change(label:string,value:string){fireEvent.change(field(label),{target:{value}});}
function receipt(status:"launch_requested"|"unconfirmed"="launch_requested"):NativeSignalBackgroundWatchReceipt{
  return {...original,status,mode:"background",review_digest:proof};
}
async function initial(){await screen.findByText("本机暂无已录入的今日事项。");await screen.findByRole("region",{name:"后台一次公开检查"});}
async function readMandate(){change(readInput,m);fireEvent.click(btn("读取后台检查原委托"));await panel().findByLabelText(durationInput);}
async function prep(){await readMandate();change(durationInput,"30");await waitFor(()=>expect(btn("预览后台一次公开检查")).toBeEnabled());fireEvent.click(btn("预览后台一次公开检查"));await panel().findByLabelText(consent);}
function confirm(){fireEvent.click(field(consent));fireEvent.click(btn("确认启动后台一次公开检查"));}
function expectCold(id:string,r:number,wid:string){
  expect(field(coldMandate)).toHaveValue(id);
  // Input may be a text or number field, but the exact displayed revision
  // string and the later actual q3 both must agree.
  expect((field(coldRevision) as HTMLInputElement).value).toBe(String(r));
  expect(field(coldWatch)).toHaveValue(wid);
}
beforeEach(()=>{
  vi.resetAllMocks();onRefresh.mockImplementation(async()=>{});
  // Each independent case represents a different durable original; the
  // production module must retain prior attempts across Today remounts.
  const suffix=["a","d","e","f","1"][scenario++];
  m=id(suffix);w=watch(suffix);original={mandate_id:m,revision:rev,watch_id:w};
  const now=Date.now(),created=iso(now-1000),until=iso(now-1000+30*60000),valid=iso(now-1000+300000);
  snapshot={mandate_id:m,status:"created",state:"active",phase:"due",revision:rev,title:"核对社区公告",record_id:record,source_url:url,match:sourceMatch,
    created_at:iso(now-60000),until:iso(now+3600000),next_at:iso(now-2000),interval_ns:900000000000,checks:3,checks_performed:0,tick_allowed:true};
  preview={mandate_id:m,revision:rev,duration_minutes:30,max_checks:1,mode:"background",watch_id:w,status:"reviewable",record_id:record,source_url:url,match:sourceMatch,
    created_at:created,until,valid_until:valid,review_digest:proof,checks:3,checks_performed:0,interval_ns:snapshot.interval_ns!,
    next_at:snapshot.next_at!,mandate_until:snapshot.until!};
  index={coverage:"complete",items:[{...original,launched_at:iso(now-900),until,status:"launch_reserved"},
    {mandate_id:mOld,revision:1,watch_id:wOld,launched_at:iso(now-90000),until:iso(now+500000),status:"launch_reserved"}],gaps:[]};
  cold={...original,status:"ended",mode:"background",review_digest:proof,launched_at:index.items[0].launched_at,until,max_checks:1,
    started_at:iso(now-800),last_revision:rev+1,checks_attempted:1,checks_confirmed:1,reason:"budget",last_result:"same"};
  legacy={coverage:"complete",observed_count:1,scanned_count:1,ended_count:1,unconfirmed_count:0,unconfirmed:[],ended:[
    {watch_id:wFront,status:"ended",mandate_id:mOld,base_revision:1,last_revision:1,started_at:iso(now-60000),until:iso(now-1000),
      max_checks:1,checks_attempted:0,checks_confirmed:0,reason:"cancelled"}],gaps:[]};
  const empty:AttentionView={at:iso(now),agenda:[],issues:[],mandates:[],opportunities:[],gaps:[]};
  vi.mocked(desktop.readAttention).mockResolvedValue(empty);
  vi.mocked(desktop.nativeSignalBackgroundWatchAvailable).mockReturnValue(true);
  vi.mocked(desktop.signalBackgroundWatchAvailable).mockResolvedValue(true);
  vi.mocked(desktop.nativeSignalWatchHistoryAvailable).mockReturnValue(true);
  vi.mocked(desktop.readSignalMandateStatusNative).mockImplementation(async()=>snapshot);
  vi.mocked(desktop.previewSignalBackgroundWatchNative).mockImplementation(async()=>preview);
  vi.mocked(desktop.startSignalBackgroundWatchNative).mockImplementation(async()=>receipt());
  vi.mocked(desktop.readSignalBackgroundWatchStatusNative).mockImplementation(async()=>cold);
  vi.mocked(desktop.listSignalBackgroundWatchHistoryNative).mockImplementation(async()=>index);
  vi.mocked(desktop.listSignalWatchHistoryNative).mockImplementation(async()=>legacy);
  vi.mocked(desktop.readSignalWatchStatusNative).mockImplementation(async()=>({...legacy.ended[0],review_digest:sha("e")}));
});
describe("Today 后台一次公开检查：明确操作，原回执与旧前台历史隔离",()=>{
  it("普通挂载后台业务0；只显式读原委托、预览q4、单独同意，再精确确认q11，原冷读仍手动",async()=>{
    render(<AttentionHome {...props()}/>);await initial();expect(calls()).toEqual({readAttention:1});expect(onRefresh).not.toHaveBeenCalled();
    change(readInput,m);expect(calls()).toEqual({readAttention:1});await prep();
    const q:NativeSignalBackgroundWatchRequest={mandate_id:m,revision:rev,duration_minutes:30,max_checks:1};
    expect(vi.mocked(desktop.readSignalMandateStatusNative).mock.calls).toEqual([[m]]);
    expect(vi.mocked(desktop.previewSignalBackgroundWatchNative).mock.calls).toEqual([[q]]);
    expect(btn("确认启动后台一次公开检查")).toBeDisabled();expect(field(consent)).not.toBeChecked();
    expect(calls()).toEqual({readAttention:1,readSignalMandateStatusNative:1,previewSignalBackgroundWatchNative:1});
    confirm();await waitFor(()=>expectCold(m,rev,w));
    expect(vi.mocked(desktop.startSignalBackgroundWatchNative).mock.calls).toEqual([[{...q,watch_id:w,created_at:preview.created_at,until:preview.until,
      valid_until:preview.valid_until,review_digest:proof,mode:"background",allow_background_public_read:true}]]);
    expect(calls()).toEqual({readAttention:1,readSignalMandateStatusNative:1,previewSignalBackgroundWatchNative:1,startSignalBackgroundWatchNative:1});
    expect(panel().queryByRole("button",{name:/请求停止/})).toBeNull();
    const consumed=panel().queryByRole("button",{name:"确认启动后台一次公开检查"});if(consumed)expect(consumed).toBeDisabled();
    await waitFor(()=>expect(btn("只读核对原后台信号值守")).toBeEnabled());fireEvent.click(btn("只读核对原后台信号值守"));
    await panel().findByText("原后台值守已结束");
    expect(desktop.readSignalBackgroundWatchStatusNative).toHaveBeenCalledWith(original);
    expect(calls()).toEqual({readAttention:1,readSignalMandateStatusNative:1,previewSignalBackgroundWatchNative:1,startSignalBackgroundWatchNative:1,readSignalBackgroundWatchStatusNative:1});
    expect(onRefresh).not.toHaveBeenCalled();
  });
  it("重开Today后只历史list1；选择原三坐标0个调用；明确cold1；旧前台清单不出现/读取后台编号",async()=>{
    render(<AttentionHome {...props()}/>);await initial();expect(calls()).toEqual({readAttention:1});
    fireEvent.click(btn("读取本机后台信号值守记录"));
    const selectA=await panel().findByRole("button",{name:"选择原后台信号值守编号："+w});
    expect(panel().getByRole("button",{name:"选择原后台信号值守编号："+wOld})).toBeVisible();
    expect(calls()).toEqual({readAttention:1,listSignalBackgroundWatchHistoryNative:1});
    fireEvent.click(selectA);expectCold(m,rev,w);
    expect(calls()).toEqual({readAttention:1,listSignalBackgroundWatchHistoryNative:1});
    fireEvent.click(btn("只读核对原后台信号值守"));await panel().findByText("原后台值守已结束");expect(desktop.readSignalBackgroundWatchStatusNative).toHaveBeenCalledWith(original);
    await waitFor(()=>expect(panel().getByRole("button",{name:/^(重新)?读取本机后台信号值守记录$/})).toBeEnabled());
    expect(calls()).toEqual({readAttention:1,listSignalBackgroundWatchHistoryNative:1,readSignalBackgroundWatchStatusNative:1});
    fireEvent.click(oldPanel().getByRole("button",{name:"读取本机值守回执"}));
    fireEvent.click(await oldPanel().findByText("已结束历史（本次展示 1）"));
    await oldPanel().findByRole("button",{name:"查看原值守详情："+wFront});
    expect(oldPanel().queryByRole("button",{name:"查看原值守详情："+w})).toBeNull();
    expect(panel().queryByRole("button",{name:"选择原后台信号值守编号："+wFront})).toBeNull();
    expect(calls()).toEqual({readAttention:1,listSignalBackgroundWatchHistoryNative:1,readSignalBackgroundWatchStatusNative:1,listSignalWatchHistoryNative:1});
  });
  it("transport未知保留本会话原三坐标，选择和原cold不会启动或重试；当前同修订不得再次确认",async()=>{
    let reject!:(err:Error)=>void;
    vi.mocked(desktop.startSignalBackgroundWatchNative).mockImplementationOnce(()=>new Promise((_,r)=>{reject=r;}));
    render(<AttentionHome {...props()}/>);await initial();await prep();confirm();
    expect(screen.getByRole("button",{name:"刷新"})).toBeDisabled();
    await act(async()=>reject(new Error("synthetic start transport loss")));
    await waitFor(()=>expectCold(m,rev,w));
    expect(calls()).toEqual({readAttention:1,readSignalMandateStatusNative:1,previewSignalBackgroundWatchNative:1,startSignalBackgroundWatchNative:1});
    const row=await panel().findByRole("button",{name:"选择本会话原后台信号值守编号："+w});
    fireEvent.click(row);expectCold(m,rev,w);expect(desktop.readSignalBackgroundWatchStatusNative).not.toHaveBeenCalled();
    vi.mocked(desktop.readSignalBackgroundWatchStatusNative).mockResolvedValueOnce({...original,status:"unconfirmed"});
    fireEvent.click(btn("只读核对原后台信号值守"));await waitFor(()=>expect(desktop.readSignalBackgroundWatchStatusNative).toHaveBeenCalledWith(original));
    await waitFor(()=>expect(btn("读取后台检查原委托")).toBeEnabled());
    fireEvent.click(btn("读取后台检查原委托"));await waitFor(()=>expect(desktop.readSignalMandateStatusNative).toHaveBeenCalledTimes(2));
    await waitFor(()=>expect(btn("预览后台一次公开检查")).toBeDisabled());
    expect(calls()).toEqual({readAttention:1,readSignalMandateStatusNative:2,previewSignalBackgroundWatchNative:1,startSignalBackgroundWatchNative:1,readSignalBackgroundWatchStatusNative:1});
  });
  it("不可信列表/错误模式或外来原编号冷读保守阻断，不展示猜测的行",async()=>{
    vi.mocked(desktop.listSignalBackgroundWatchHistoryNative).mockResolvedValueOnce({...index,items:[{...index.items[0],status:"ended"}] as never});
    render(<AttentionHome {...props()}/>);await initial();fireEvent.click(btn("读取本机后台信号值守记录"));
    await panel().findByRole("alert");
    expect(panel().queryByRole("button",{name:"选择原后台信号值守编号："+w})).toBeNull();
    expect(desktop.readSignalBackgroundWatchStatusNative).not.toHaveBeenCalled();
    change(coldMandate,m);change(coldRevision,String(rev));change(coldWatch,w);
    vi.mocked(desktop.readSignalBackgroundWatchStatusNative).mockResolvedValueOnce({...cold,watch_id:wOld});
    fireEvent.click(btn("只读核对原后台信号值守"));await panel().findByText(/无法核对原后台三编号及回执/);expect(desktop.readSignalBackgroundWatchStatusNative).toHaveBeenCalledWith(original);
    expect(panel().queryByText("原后台值守已结束")).toBeNull();
    expect(calls()).toEqual({readAttention:1,listSignalBackgroundWatchHistoryNative:1,readSignalBackgroundWatchStatusNative:1});
    expect(desktop.startSignalBackgroundWatchNative).not.toHaveBeenCalled();
  });
  it("非原生/旧宿主缺 capability 时新入口及后台业务都不可用，既有前台历史仍明确可读",async()=>{
    vi.mocked(desktop.nativeSignalBackgroundWatchAvailable).mockReturnValue(false);
    render(<AttentionHome {...props()}/>);await screen.findByText("本机暂无已录入的今日事项。");
    expect(screen.queryByRole("region",{name:"后台一次公开检查"})).toBeNull();
    fireEvent.click(oldPanel().getByRole("button",{name:"读取本机值守回执"}));
    fireEvent.click(await oldPanel().findByText("已结束历史（本次展示 1）"));
    await oldPanel().findByRole("button",{name:"查看原值守详情："+wFront});
    expect(calls()).toEqual({readAttention:1,listSignalWatchHistoryNative:1});
  });
});
