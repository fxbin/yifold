import {beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeSignalSourceHint,NativeSignalChangeSourcePreview,NativeSignalChangeSourceReceipt} from "../desktop/types";
import BoundSignalSourcePanel from "./BoundSignalSourcePanel";

vi.mock("../desktop/client",()=>({desktop:{readSignalSourceHintNative:vi.fn(),readBoundSignalSourceNative:vi.fn(),previewSignalChangeSourceNative:vi.fn(),confirmSignalChangeSourceNative:vi.fn()}}));
const id="mandate_1_"+"a".repeat(22),revision=7,sha=(c:string)=>"sha256:"+c.repeat(64),source="https://example.org/course",record="item_1_"+"r".repeat(22);
let hint:NativeSignalSourceHint,preview:NativeSignalChangeSourcePreview,receipt:NativeSignalChangeSourceReceipt;
const btn=(s:string)=>screen.getByRole("button",{name:s});
const request={mandate_id:id,revision,change_digest:sha("a"),allow_public_read:true as const};
function panel(){
  const onBusy=vi.fn(),onSaved=vi.fn(),onConfirmAttempt=vi.fn(),props={id,revision,disabled:false,onBusy,onSaved,onConfirmAttempt};
  return {...render(<BoundSignalSourcePanel {...props}/>),...props};
}
async function showHint(){fireEvent.click(btn("查看绑定公开来源"));await screen.findByText(source);}
async function fetch(){fireEvent.click(btn("读取公开摘录（联网一次）"));await screen.findByText("请核对本次实际摘录");}
beforeEach(()=>{
  vi.resetAllMocks();const now=Date.now(),iso=(n:number)=>new Date(n).toISOString();
  hint={id,revision,url:source,match:"报名",check_started_at:iso(now-60000),digest:sha("a"),until:iso(now+60000)};
  preview={mandate_id:id,revision,change_digest:hint.digest,base_digest:sha("b"),url:source,match:hint.match,check_started_at:hint.check_started_at,until:hint.until,status:"reviewable",review_digest:sha("c"),observed_at:iso(now-1000),excerpt:"报名 <b>新摘录</b>"};
  receipt={mandate_id:id,revision,change_digest:hint.digest,base_digest:sha("b"),review_digest:sha("c"),new_digest:sha("d"),record_id:record,observed_at:iso(now),expires_at:iso(now+30*86400000),state:"applied"};
  vi.mocked(desktop.readSignalSourceHintNative).mockResolvedValue(hint);
  vi.mocked(desktop.previewSignalChangeSourceNative).mockResolvedValue(preview);
  vi.mocked(desktop.confirmSignalChangeSourceNative).mockResolvedValue(receipt);
});
describe("待审变化的精确取材与确认",()=>{
  it("只读提示后两次明确读取；绑定原摘要与本机版本，无旧桥fallback或自动选择",async()=>{
    const {onBusy,onSaved,onConfirmAttempt,container}=panel();expect(desktop.readSignalSourceHintNative).not.toHaveBeenCalled();
    expect(desktop.previewSignalChangeSourceNative).not.toHaveBeenCalled();await showHint();
    expect(desktop.readSignalSourceHintNative).toHaveBeenCalledWith(id,revision);
    expect(screen.getByText("报名")).toBeVisible();expect(desktop.previewSignalChangeSourceNative).not.toHaveBeenCalled();
    await fetch();expect(desktop.previewSignalChangeSourceNative).toHaveBeenCalledWith(request);expect(desktop.previewSignalChangeSourceNative).toHaveBeenCalledTimes(1);
    expect(screen.getByText(preview.excerpt)).toBeVisible();expect(container.querySelector("b")).toBeNull();
    expect(desktop.confirmSignalChangeSourceNative).not.toHaveBeenCalled();expect(onSaved).not.toHaveBeenCalled();
    fireEvent.click(btn("确认并保存摘录（再次读取来源）"));await screen.findByText(/本次新摘录已确认保存/);
    expect(desktop.confirmSignalChangeSourceNative).toHaveBeenCalledWith({...request,base_digest:sha("b"),review_digest:sha("c")});
    expect(desktop.confirmSignalChangeSourceNative).toHaveBeenCalledTimes(1);expect(desktop.readBoundSignalSourceNative).not.toHaveBeenCalled();
    expect(onBusy.mock.calls).toEqual([[true],[false],[true],[false]]);expect(onConfirmAttempt).toHaveBeenCalledTimes(1);expect(onSaved).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("button",{name:/确认并保存摘录/})).toBeNull();expect(btn("查看绑定公开来源")).toBeDisabled();
  });
  it("已有本次有效同源记录，仅展示原创建时间和到期，无GET时间、无确认、无保存回调",async()=>{
    const {onSaved,onConfirmAttempt}=panel();await showHint();
    const {observed_at,review_digest,...p}=preview;
    const existing={...p,status:"existing" as const,created_at:hint.check_started_at,expires_at:receipt.expires_at,record_id:record};
    vi.mocked(desktop.previewSignalChangeSourceNative).mockResolvedValueOnce(existing);
    fireEvent.click(btn("读取公开摘录（联网一次）"));await screen.findByText("本次已有有效同源摘录");
    expect(screen.getByText(/原创建时间/)).toHaveTextContent(hint.check_started_at);expect(screen.getByText(/原到期时间/)).toHaveTextContent(receipt.expires_at);
    expect(screen.queryByText(/取得时间/)).toBeNull();expect(screen.queryByRole("button",{name:/确认并保存/})).toBeNull();
    expect(onSaved).not.toHaveBeenCalled();expect(onConfirmAttempt).not.toHaveBeenCalled();expect(desktop.confirmSignalChangeSourceNative).not.toHaveBeenCalled();
  });
  it.each(["wrong time","wrong source","empty match","wrong id","wrong revision"])("无效的只读提示不联网：%s",kind=>{
    const bad={...hint};if(kind==="wrong time")bad.until="invalid";if(kind==="wrong source")bad.url="https://example.org?q=a";if(kind==="empty match")bad.match="";if(kind==="wrong id")bad.id="mandate_1_"+"z".repeat(22);if(kind==="wrong revision")bad.revision=8;
    vi.mocked(desktop.readSignalSourceHintNative).mockResolvedValueOnce(bad);panel();fireEvent.click(btn("查看绑定公开来源"));
    return screen.findByRole("alert").then(alert=>{expect(alert).toHaveTextContent("不会联网");expect(desktop.previewSignalChangeSourceNative).not.toHaveBeenCalled();});
  });
  it.each(["digest","revision","base","url","match","text","until","observed","proof","wrong existing"])("错预览不提供确认：%s",async which=>{
    const bad={...preview};switch(which){
      case "digest":bad.change_digest=sha("f");break;case "revision":bad.revision++;break;case "base":bad.base_digest="bad";break;
      case "url":bad.url="https://example.org/other";break;case "match":bad.match="其他";break;case "text":bad.excerpt="其他";break;
      case "until":bad.until=receipt.expires_at;break;case "observed":bad.observed_at=new Date(Date.now()-86400000).toISOString();break;case "proof":bad.review_digest=bad.base_digest;break;
      case "wrong existing":bad.status="existing";bad.record_id=record;bad.created_at=hint.check_started_at;bad.expires_at=receipt.expires_at;break;
    }
    panel();await showHint();vi.mocked(desktop.previewSignalChangeSourceNative).mockResolvedValueOnce(bad);fireEvent.click(btn("读取公开摘录（联网一次）"));
    expect(await screen.findByRole("alert")).toHaveTextContent("不会自动保存");expect(screen.queryByRole("button",{name:/确认并保存/})).toBeNull();expect(desktop.confirmSignalChangeSourceNative).not.toHaveBeenCalled();
  });
  it("未知保存或错误回执不会重复确认，也不读取旧桥",async()=>{
    const {onSaved,onConfirmAttempt}=panel();await showHint();await fetch();vi.mocked(desktop.confirmSignalChangeSourceNative).mockRejectedValueOnce(new Error());
    fireEvent.click(btn("确认并保存摘录（再次读取来源）"));expect(await screen.findByRole("alert")).toHaveTextContent("保存结果尚不明确");expect(onSaved).not.toHaveBeenCalled();
    expect(screen.queryByRole("button",{name:/确认并保存/})).toBeNull();expect(desktop.readSignalSourceHintNative).toHaveBeenCalledTimes(1);expect(desktop.confirmSignalChangeSourceNative).toHaveBeenCalledTimes(1);
    await showHint();await fetch();vi.mocked(desktop.confirmSignalChangeSourceNative).mockResolvedValueOnce({...receipt,review_digest:sha("f")});
    fireEvent.click(btn("确认并保存摘录（再次读取来源）"));expect(await screen.findByRole("alert")).toHaveTextContent("保存结果尚不明确");
    expect(onConfirmAttempt).toHaveBeenCalledTimes(2);expect(onSaved).not.toHaveBeenCalled();expect(desktop.readBoundSignalSourceNative).not.toHaveBeenCalled();
  });
  it("旧编号/修订迟到的本机提示不出现在新范围",async()=>{
    let finish!:(h:NativeSignalSourceHint)=>void;vi.mocked(desktop.readSignalSourceHintNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    const v=panel();fireEvent.click(btn("查看绑定公开来源"));
    v.rerender(<BoundSignalSourcePanel id={id} revision={revision+1} disabled={false} onBusy={v.onBusy} onSaved={v.onSaved} onConfirmAttempt={v.onConfirmAttempt}/>);
    await act(async()=>finish(hint));expect(screen.queryByText(source)).toBeNull();expect(desktop.previewSignalChangeSourceNative).not.toHaveBeenCalled();
  });
  it("旧范围迟到的取材回执不能产生新范围的确认入口",async()=>{
    let finish!:(p:NativeSignalChangeSourcePreview)=>void;vi.mocked(desktop.previewSignalChangeSourceNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    const v=panel();await showHint();fireEvent.click(btn("读取公开摘录（联网一次）"));v.unmount();panel();
    await act(async()=>finish(preview));expect(screen.queryByText(preview.excerpt)).toBeNull();expect(desktop.confirmSignalChangeSourceNative).not.toHaveBeenCalled();
  });
});
