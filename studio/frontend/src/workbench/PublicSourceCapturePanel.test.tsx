import {beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import PublicSourceCapturePanel from "./PublicSourceCapturePanel";
import type {NativePublicSourcePreview} from "../desktop/types";
vi.mock("../desktop/client",()=>({desktop:{previewPublicSourceNative:vi.fn(),confirmPublicSourceNative:vi.fn()}}));
const src="https://example.org/news",sha=(c:string)=>"sha256:"+c.repeat(64),id="item_1_"+"a".repeat(22);
const q={url:src,match:"公告",kind:"signal" as const,allow_public_read:true as const};
function p():NativePublicSourcePreview{return {url:src,match:q.match,kind:q.kind,base_digest:sha("a"),source_digest:sha("b"),observed_at:new Date(Date.now()-1000).toISOString(),excerpt:"公告 <b>新内容</b>",status:"reviewable",review_digest:sha("c")};}
const input=(name:string,value:string)=>fireEvent.change(screen.getByLabelText(name),{target:{value}});
const read=()=>screen.getByRole("button",{name:"读取公开摘录（联网一次）"});
const save=()=>screen.getByRole("button",{name:"确认保存摘录（再次联网）"});
function fields(){input("公开网址",src);input("摘录定位词",q.match);input("摘录类型","signal");}
beforeEach(()=>{vi.resetAllMocks();vi.mocked(desktop.previewPublicSourceNative).mockImplementation(async()=>p());
  vi.mocked(desktop.confirmPublicSourceNative).mockImplementation(async v=>({record_id:id,kind:v.kind,url:v.url,base_digest:v.base_digest,new_digest:sha("d"),source_digest:v.source_digest,review_digest:v.review_digest,
    observed_at:new Date().toISOString(),expires_at:new Date(Date.now()+86400000).toISOString(),state:"applied"}));});
describe("首次公开取材",()=>{
  it("无挂载读取、无输入读取；两次点击绑定来源和三个摘要；摘录仅作文本",async()=>{
    const {container}=render(<PublicSourceCapturePanel/>);expect(read()).toBeDisabled();fields();
    expect(desktop.previewPublicSourceNative).not.toHaveBeenCalled();expect(desktop.confirmPublicSourceNative).not.toHaveBeenCalled();
    fireEvent.click(read());await screen.findByText(p().excerpt);expect(container.querySelector("b")).toBeNull();
    expect(desktop.previewPublicSourceNative).toHaveBeenCalledTimes(1);expect(desktop.previewPublicSourceNative).toHaveBeenCalledWith(q);expect(desktop.confirmPublicSourceNative).not.toHaveBeenCalled();
    fireEvent.click(save());await screen.findByText(/摘录已保存/);expect(desktop.confirmPublicSourceNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPublicSourceNative).toHaveBeenCalledWith({...q,base_digest:sha("a"),source_digest:sha("b"),review_digest:sha("c")});
    expect(screen.queryByRole("button",{name:/确认保存/})).toBeNull();
  });
  it.each(["http://example.org","https://example.org:443/","https://name@example.org/","https://example.org/path?","https://example.org/path#","https://127.0.0.1","https://10.0.0.1"])("非法网址不产生读取：%s",value=>{
    render(<PublicSourceCapturePanel/>);fields();input("公开网址",value);expect(read()).toBeDisabled();fireEvent.click(read());expect(desktop.previewPublicSourceNative).not.toHaveBeenCalled();
  });
  it("已有记录仅展示原期限，没有确认，也不生成跟踪",async()=>{
    const v=p();delete v.review_digest;vi.mocked(desktop.previewPublicSourceNative).mockResolvedValueOnce({...v,status:"existing",record_id:id,expires_at:new Date(Date.now()+60000).toISOString()});
    render(<PublicSourceCapturePanel/>);fields();fireEvent.click(read());await screen.findByText(/已有相同有效记录/);expect(screen.queryByRole("button",{name:/确认保存/})).toBeNull();expect(desktop.confirmPublicSourceNative).not.toHaveBeenCalled();
  });
  it("变更定位词清除原确认；错误响应与未知结果不重试",async()=>{
    render(<PublicSourceCapturePanel/>);fields();fireEvent.click(read());await screen.findByText(p().excerpt);
    input("摘录定位词","公告二");expect(screen.queryByRole("button",{name:/确认保存/})).toBeNull();fireEvent.click(read());
    expect(await screen.findByRole("alert")).toHaveTextContent("未取得");input("摘录定位词","公告");fireEvent.click(read());await screen.findByText(p().excerpt);
    vi.mocked(desktop.confirmPublicSourceNative).mockRejectedValueOnce(new Error());fireEvent.click(save());expect(await screen.findByRole("alert")).toHaveTextContent("未能确认保存结果");expect(desktop.confirmPublicSourceNative).toHaveBeenCalledTimes(1);expect(screen.queryByRole("button",{name:/确认保存/})).toBeNull();
  });
  it("新挂载不接收上一实例的迟到预览",async()=>{
    let finish!:(v:NativePublicSourcePreview)=>void;
    vi.mocked(desktop.previewPublicSourceNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const panel=render(<PublicSourceCapturePanel/>);fields();fireEvent.click(read());panel.unmount();render(<PublicSourceCapturePanel/>);await act(async()=>finish(p()));
    expect(read()).toBeDisabled();expect(screen.queryByText(p().excerpt)).toBeNull();expect(desktop.previewPublicSourceNative).toHaveBeenCalledTimes(1);
  });
});
