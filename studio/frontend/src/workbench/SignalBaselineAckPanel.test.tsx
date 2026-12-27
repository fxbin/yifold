import {beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeSignalSourceHint,NativeSignalReviewChoice,NativeSignalBaselinePreview,NativeSignalBaselineReceipt,NativeSignalTrackView} from "../desktop/types";
import SignalBaselineAckPanel from "./SignalBaselineAckPanel";

vi.mock("../desktop/client",()=>({desktop:{readSignalSourceHintNative:vi.fn(),previewSignalBaselineNative:vi.fn(),confirmSignalBaselineNative:vi.fn(),readSignalMandateStatusNative:vi.fn()}}));
const id="mandate_1_"+"m".repeat(22),sid="item_1_"+"n".repeat(22),old="item_1_"+"o".repeat(22),sha=(c:string)=>"sha256:"+c.repeat(64),url="https://example.org/article",rev=5;
let selectedSignal:NativeSignalReviewChoice,hint:NativeSignalSourceHint,preview:NativeSignalBaselinePreview,receipt:NativeSignalBaselineReceipt,until:string;
const btn=(name:string)=>screen.getByRole("button",{name});
const request={mandate_id:id,revision:rev,change_digest:sha("a"),signal_id:sid};
beforeEach(()=>{
  vi.resetAllMocks();const now=Date.now(),iso=(n:number)=>new Date(n).toISOString();until=iso(now+7200000);
  selectedSignal={id:sid,text:"报名 新资料",created_at:iso(now-2000),expires_at:iso(now+3600000)};
  hint={id,revision:rev,url,match:"报名",check_started_at:iso(now-6000),digest:sha("a"),until};
  preview={...request,base_digest:sha("b"),review_digest:sha("c"),status:"reviewable",check_started_at:hint.check_started_at,until:selectedSignal.expires_at,signal_created_at:selectedSignal.created_at,signal_expires_at:selectedSignal.expires_at,previous_baseline_digest:sha("d"),original_record_id:old,source_url:url,match:"报名",excerpt:selectedSignal.text,checks:4,checks_performed:1,next_at:iso(now+894000),mandate_until:until};
  const view:NativeSignalTrackView={mandate_id:id,status:"created",state:"active",phase:"waiting",revision:rev+1,title:"公告",created_at:iso(now-20000),record_id:old,interval_ns:900000000000,checks:4,checks_performed:1,next_at:preview.next_at,until,source_url:url,match:"报名",tick_allowed:false,last_check:{at:hint.check_started_at,result:"acknowledged",digest:sha("a")}};
  receipt={mandate_id:id,signal_id:sid,change_digest:sha("a"),base_revision:rev,new_revision:rev+1,base_digest:sha("b"),review_digest:sha("c"),status:"applied",view};
  vi.mocked(desktop.readSignalSourceHintNative).mockResolvedValue(hint);vi.mocked(desktop.previewSignalBaselineNative).mockResolvedValue(preview);vi.mocked(desktop.confirmSignalBaselineNative).mockResolvedValue(receipt);
});
function panel(){
  const props={id,revision:rev,selectedSignal,until,disabled:false,onBusy:vi.fn(),onAttempt:vi.fn(),onSaved:vi.fn()};
  return {...render(<SignalBaselineAckPanel {...props}/>),props};
}
async function read(){fireEvent.click(btn("查看本次待审变化"));await screen.findByText("本次变化摘要");}
async function prepare(){fireEvent.click(btn("预览推进比较基准"));await screen.findByText("请核对精确的比较基准变更");}
describe("比较基准显式本地确认",()=>{
  it("已明确所选新信号→手动只读提示→预览→确认，原绑定/额度/期限保持且不自动冷读",async()=>{
    const {props}=panel();expect(desktop.readSignalSourceHintNative).not.toHaveBeenCalled();
    expect(screen.getByText(/旧修订的事件选择/)).toHaveTextContent("已经创建的待办不会撤回");await read();
    expect(desktop.readSignalSourceHintNative).toHaveBeenCalledWith(id,rev);expect(desktop.previewSignalBaselineNative).not.toHaveBeenCalled();await prepare();
    expect(desktop.previewSignalBaselineNative).toHaveBeenCalledWith(request);expect(desktop.confirmSignalBaselineNative).not.toHaveBeenCalled();
    expect(screen.getByText(/不会再次读取网页/)).toBeVisible();fireEvent.click(btn("确认推进比较基准（仅本机）"));
    await screen.findByText(/本机比较基准已推进/);expect(desktop.confirmSignalBaselineNative).toHaveBeenCalledWith({...request,base_digest:sha("b"),review_digest:sha("c")});
    expect(props.onAttempt).toHaveBeenCalledTimes(1);expect(props.onSaved).toHaveBeenCalledTimes(1);expect(props.onBusy.mock.calls).toEqual([[true],[false],[true],[false],[true],[false]]);
    expect(desktop.readSignalMandateStatusNative).not.toHaveBeenCalled();expect(desktop.readSignalSourceHintNative).toHaveBeenCalledTimes(1);expect(btn("查看本次待审变化")).toBeDisabled();
    expect(screen.queryByRole("button",{name:/确认推进/})).toBeNull();
  });
  it("空/过期候选不得启动读取",()=>{
    selectedSignal={...selectedSignal,expires_at:new Date(Date.now()-1).toISOString()};panel();expect(btn("查看本次待审变化")).toBeDisabled();expect(desktop.readSignalSourceHintNative).not.toHaveBeenCalled();
  });
  it.each(["wrong id","wrong revision","wrong source","after selected","invalid digest"])("错误的绑定提示 %s 不构造预览",async kind=>{
    const h={...hint};if(kind==="wrong id")h.id="mandate_1_"+"x".repeat(22);if(kind==="wrong revision")h.revision++;if(kind==="wrong source")h.url="https://example.org?q=a";if(kind==="after selected")h.check_started_at=new Date(Date.now()+1).toISOString();if(kind==="invalid digest")h.digest="bad";
    vi.mocked(desktop.readSignalSourceHintNative).mockResolvedValueOnce(h);panel();fireEvent.click(btn("查看本次待审变化"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(desktop.previewSignalBaselineNative).not.toHaveBeenCalled();
  });
  it.each(["selected ID","revision","change digest","source","prefix","excerpt","previous digest","expiry","created","proof","original","checks"])("错误候选 %s 不提供确认",async key=>{
    const p={...preview};switch(key){
      case "selected ID":p.signal_id=old;break;case "revision":p.revision++;break;case "change digest":p.change_digest=sha("e");break;case "source":p.source_url="https://example.org/other";break;
      case "prefix":p.match="其他";break;case "excerpt":p.excerpt="报名 漂移";break;case "previous digest":p.previous_baseline_digest=p.change_digest;break;case "expiry":p.until=until;break;
      case "created":p.signal_created_at=hint.check_started_at;break;case "proof":p.review_digest=p.base_digest;break;case "original":p.original_record_id=sid;break;case "checks":p.checks_performed=5;break;
    }
    vi.mocked(desktop.previewSignalBaselineNative).mockResolvedValueOnce(p);panel();await read();fireEvent.click(btn("预览推进比较基准"));
    expect(await screen.findByRole("alert")).toHaveTextContent("未取得");expect(screen.queryByRole("button",{name:/确认推进/})).toBeNull();expect(desktop.confirmSignalBaselineNative).not.toHaveBeenCalled();
  });
  it("未知回执保留原号且已消费，既不重试也不自动读取",async()=>{
    const {props}=panel();await read();await prepare();
    const {new_revision,view,...r}=receipt;vi.mocked(desktop.confirmSignalBaselineNative).mockResolvedValueOnce({...r,status:"unconfirmed"});
    fireEvent.click(btn("确认推进比较基准（仅本机）"));expect(await screen.findByRole("alert")).toHaveTextContent("只读核对原委托编号");
    expect(screen.getByText(new RegExp("原委托编号："+id))).toBeVisible();expect(btn("查看本次待审变化")).toBeDisabled();expect(props.onAttempt).toHaveBeenCalledTimes(1);expect(props.onSaved).not.toHaveBeenCalled();
    expect(desktop.confirmSignalBaselineNative).toHaveBeenCalledTimes(1);expect(desktop.readSignalMandateStatusNative).not.toHaveBeenCalled();
  });
  it.each(["revision","checks","until","next","record","digest","result"])("错误实际状态 %s 不显示已确认",async key=>{
    const r={...receipt,view:{...receipt.view!}};switch(key){
      case "revision":r.new_revision=rev+2;break;case "checks":r.view.checks_performed=2;break;case "until":r.view.until=selectedSignal.expires_at;break;
      case "next":r.view.next_at=until;break;case "record":r.view.record_id=sid;break;case "digest":r.view.last_check={...r.view.last_check!,digest:sha("e")};break;case "result":r.view.last_check={...r.view.last_check!,result:"changed"};break;
    }
    const {props}=panel();await read();await prepare();vi.mocked(desktop.confirmSignalBaselineNative).mockResolvedValueOnce(r);
    fireEvent.click(btn("确认推进比较基准（仅本机）"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");
    expect(screen.queryByText(/本机比较基准已推进/)).toBeNull();expect(props.onSaved).not.toHaveBeenCalled();expect(desktop.confirmSignalBaselineNative).toHaveBeenCalledTimes(1);
  });
  it("取消候选与切换明确选择后不复用旧预览；迟到回执不污染新选择",async()=>{
    const v=panel();await read();await prepare();fireEvent.click(btn("取消基准预览"));expect(screen.queryByRole("button",{name:/确认推进/})).toBeNull();
    let finish!:(p:NativeSignalBaselinePreview)=>void;vi.mocked(desktop.previewSignalBaselineNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    fireEvent.click(btn("预览推进比较基准"));v.rerender(<SignalBaselineAckPanel {...v.props} selectedSignal={{...selectedSignal,id:"item_1_"+"z".repeat(22)}}/>);
    await act(async()=>finish(preview));expect(screen.queryByRole("button",{name:/确认推进/})).toBeNull();expect(desktop.confirmSignalBaselineNative).not.toHaveBeenCalled();
  });
});
