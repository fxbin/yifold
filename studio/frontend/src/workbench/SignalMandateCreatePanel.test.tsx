import {beforeEach,describe,it,expect,vi} from "vitest";
import {act,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeSignalTrackRequest,NativeSignalTrackConfirmRequest,NativeSignalTrackPreview,NativeSignalTrackView,PersonalMemoryList,PersonalMemoryDetail} from "../desktop/types";
import SignalMandateCreatePanel from "./SignalMandateCreatePanel";

vi.mock("../desktop/client",()=>({desktop:{readPersonalMemoryListNative:vi.fn(),readPersonalMemoryDetailNative:vi.fn(),previewSignalMandateNative:vi.fn(),confirmSignalMandateNative:vi.fn(),readSignalMandateStatusNative:vi.fn()}}));
const id="item_1_"+"a".repeat(22),mid="mandate_1_"+"b".repeat(22),other="mandate_2_"+"c".repeat(22),sha=(c:string)=>"sha256:"+c.repeat(64),url="https://example.org/news";
const base=sha("a"),hour=3600000,iso=(n:number)=>new Date(n).toISOString(),q:NativeSignalTrackRequest={base_digest:base,record_id:id,title:"核对新公告",match:"新公告",every_minutes:60,duration_hours:24,checks:1};
let list:PersonalMemoryList,detail:PersonalMemoryDetail;
function preview():NativeSignalTrackPreview{const n=Date.now()-1000;return {...q,base_digest:base,status:"reviewable",url,mandate_id:mid,review_digest:sha("c"),created_at:iso(n),until:iso(n+24*hour),valid_until:iso(n+300000)};}
function view(c:NativeSignalTrackConfirmRequest):NativeSignalTrackView{return {mandate_id:c.mandate_id,status:"created",state:"active",phase:"due",title:c.title,revision:1,record_id:id,checks:c.checks,checks_performed:0,interval_ns:c.every_minutes*60000000000,created_at:c.created_at,until:c.until,next_at:c.created_at};}
const input=(s:string,value:string)=>fireEvent.change(screen.getByLabelText(s),{target:{value}});
const btn=(s:string)=>screen.getByRole("button",{name:s});
const show=()=>{render(<SignalMandateCreatePanel/>);return btn("读取探索助手的信号列表");};
async function choose(){fireEvent.click(btn("读取探索助手的信号列表"));await screen.findByLabelText("原信号");expect(desktop.readPersonalMemoryDetailNative).not.toHaveBeenCalled();input("原信号",id);await screen.findByLabelText("跟踪标题");input("跟踪标题",q.title);input("跟踪定位词（原文前缀）",q.match);}
async function plan(){fireEvent.click(btn("预览跟踪委托（仅本机）"));await screen.findByText("拟创建的跟踪委托");}
beforeEach(()=>{
  vi.resetAllMocks();const n=Date.now();
  const row={id,kind:"signal" as const,state:"active" as const,displayable:true,created_at:iso(n-3600000),expires_at:iso(n+48*hour),text_preview:"新公告 内容",truncated:false};
  list={role:"explorer",base_digest:base,add_kinds:[],items:[row,{...row,id:"item_2_"+"e".repeat(22),state:"expired",expires_at:iso(n-10)},{...row,id:"item_3_"+"f".repeat(22),kind:"intent"}]};
  detail={role:"explorer",base_digest:base,record:{...row,text:row.text_preview,source:url,can_correct:false}};
  vi.mocked(desktop.readPersonalMemoryListNative).mockResolvedValue(list);vi.mocked(desktop.readPersonalMemoryDetailNative).mockResolvedValue(detail);
  vi.mocked(desktop.previewSignalMandateNative).mockImplementation(async()=>preview());vi.mocked(desktop.confirmSignalMandateNative).mockImplementation(async c=>view(c));vi.mocked(desktop.readSignalMandateStatusNative).mockResolvedValue({mandate_id:mid,status:"not_found"});
});
describe("建立信号跟踪",()=>{
  it("加载与原信号手选独立，预览锁定编号/期限，确认不执行，原编号仅手点回读",async()=>{
    show();expect(desktop.readPersonalMemoryListNative).not.toHaveBeenCalled();await choose();
    expect(screen.getAllByRole("option")).toHaveLength(2);expect(desktop.readPersonalMemoryDetailNative).toHaveBeenCalledWith({role:"explorer",base_digest:base,id});
    const p=preview();vi.mocked(desktop.previewSignalMandateNative).mockResolvedValueOnce(p);await plan();expect(desktop.previewSignalMandateNative).toHaveBeenCalledWith(q);expect(desktop.confirmSignalMandateNative).not.toHaveBeenCalled();
    fireEvent.click(btn("确认创建跟踪（不执行检查）"));await screen.findByText(/本机已创建跟踪委托/);expect(desktop.confirmSignalMandateNative).toHaveBeenCalledWith({...q,mandate_id:mid,created_at:p.created_at,until:p.until,valid_until:p.valid_until,review_digest:p.review_digest});
    expect(desktop.readSignalMandateStatusNative).not.toHaveBeenCalled();fireEvent.click(btn("只读核对原委托状态"));await screen.findByText(/未找到此编号/);expect(desktop.readSignalMandateStatusNative).toHaveBeenCalledWith(mid);expect(desktop.confirmSignalMandateNative).toHaveBeenCalledTimes(1);
  });
  it.each([["跟踪定位词（原文前缀）","内容"],["检查间隔（分钟）","14"],["检查间隔（分钟）","43201"],["跟踪期限（小时）","49"],["最多检查次数","513"],["最多检查次数","1.5"]])("拒绝越界或错前缀：%s=%s",async(label,val)=>{
    show();await choose();input(label,val);expect(btn("预览跟踪委托（仅本机）")).toBeDisabled();expect(desktop.previewSignalMandateNative).not.toHaveBeenCalled();
  });
  it("已存在时仅陈列实际委托，拒绝候选参数回显",async()=>{
    show();await choose();const p=preview(),v=view({...q,mandate_id:other,created_at:p.created_at!,until:p.until!,valid_until:p.valid_until!,review_digest:p.review_digest!});v.title="既有的标题";v.interval_ns=1800e9;
    vi.mocked(desktop.previewSignalMandateNative).mockResolvedValueOnce({status:"existing",base_digest:base,existing:v});fireEvent.click(btn("预览跟踪委托（仅本机）"));
    await screen.findByText(v.title);expect(screen.getByText(/每 30 分钟/)).toBeVisible();expect(screen.queryByRole("button",{name:/确认创建/})).toBeNull();
    vi.mocked(desktop.previewSignalMandateNative).mockResolvedValueOnce({status:"existing",base_digest:base,title:q.title,existing:v});fireEvent.click(btn("预览跟踪委托（仅本机）"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(desktop.confirmSignalMandateNative).not.toHaveBeenCalled();
  });
  it("错误资料版本、错误预览以及未知创建结果不重试，不把错编号的状态当成功",async()=>{
    show();vi.mocked(desktop.readPersonalMemoryDetailNative).mockResolvedValueOnce({...detail,base_digest:sha("b")});
    fireEvent.click(btn("读取探索助手的信号列表"));await screen.findByLabelText("原信号");input("原信号",id);expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(screen.queryByLabelText("跟踪标题")).toBeNull();
    input("原信号","");input("原信号",id);await screen.findByLabelText("跟踪标题");input("跟踪标题",q.title);input("跟踪定位词（原文前缀）",q.match);
    vi.mocked(desktop.previewSignalMandateNative).mockResolvedValueOnce({...preview(),url:"https://example.org/other"});fireEvent.click(btn("预览跟踪委托（仅本机）"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");
    await plan();vi.mocked(desktop.confirmSignalMandateNative).mockRejectedValueOnce(new Error());fireEvent.click(btn("确认创建跟踪（不执行检查）"));expect(await screen.findByRole("alert")).toHaveTextContent("请只读核对原委托编号");
    expect(desktop.readSignalMandateStatusNative).not.toHaveBeenCalled();vi.mocked(desktop.readSignalMandateStatusNative).mockResolvedValueOnce({mandate_id:other,status:"not_found"});
    fireEvent.click(btn("只读核对原委托状态"));expect(await screen.findByRole("alert")).toHaveTextContent("不能判断");expect(desktop.confirmSignalMandateNative).toHaveBeenCalledTimes(1);
  });
  it("编辑后废止旧确认，已过期计划也不接受",async()=>{
    show();await choose();await plan();input("跟踪标题","修改后");expect(screen.queryByRole("button",{name:/确认创建/})).toBeNull();const old=preview();old.valid_until=iso(Date.now()-10000);old.title="修改后";
    vi.mocked(desktop.previewSignalMandateNative).mockResolvedValueOnce(old);fireEvent.click(btn("预览跟踪委托（仅本机）"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(desktop.confirmSignalMandateNative).not.toHaveBeenCalled();
  });
  it("重新打开后手工输入既有编号，仅在点击后冷读真实委托，不读信号列表或创建",async()=>{
    show();fireEvent.click(screen.getByText("重新打开后，凭编号核对已有委托"));expect(btn("按输入编号只读核对")).toBeDisabled();
    input("已留存的委托编号","../other");expect(btn("按输入编号只读核对")).toBeDisabled();
    input("已留存的委托编号",mid);expect(desktop.readSignalMandateStatusNative).not.toHaveBeenCalled();
    const p=preview();const v=view({...q,mandate_id:mid,created_at:p.created_at!,until:p.until!,valid_until:p.valid_until!,review_digest:p.review_digest!});
    vi.mocked(desktop.readSignalMandateStatusNative).mockResolvedValueOnce({...v,title:"原始委托标题",revision:2,checks_performed:1});
    fireEvent.click(btn("按输入编号只读核对"));await screen.findByText("原始委托标题");expect(screen.getByText(/不代表它与当前草稿相同/)).toBeVisible();expect(desktop.readSignalMandateStatusNative).toHaveBeenCalledWith(mid);
    expect(desktop.readPersonalMemoryListNative).not.toHaveBeenCalled();expect(desktop.confirmSignalMandateNative).not.toHaveBeenCalled();
  });
  it("卸载后迟到的原信号不会在新面板中自动选择",async()=>{
    let finish!:(v:PersonalMemoryDetail)=>void;vi.mocked(desktop.readPersonalMemoryDetailNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const a=render(<SignalMandateCreatePanel/>);fireEvent.click(btn("读取探索助手的信号列表"));await screen.findByLabelText("原信号");input("原信号",id);a.unmount();show();await act(async()=>finish(detail));expect(screen.queryByLabelText("跟踪标题")).toBeNull();expect(desktop.readPersonalMemoryListNative).toHaveBeenCalledTimes(1);
  });
});
