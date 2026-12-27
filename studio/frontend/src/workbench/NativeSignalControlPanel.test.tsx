import {beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeSignalTrackView,NativeSignalTrackActionReceipt} from "../desktop/types";
import NativeSignalControlPanel from "./NativeSignalControlPanel";
vi.mock("../desktop/client",()=>({desktop:{readSignalMandateStatusNative:vi.fn(),tickSignalMandateNative:vi.fn(),controlSignalMandateNative:vi.fn()}}));
const id="mandate_1_"+"a".repeat(22),other="mandate_2_"+"b".repeat(22),record="item_1_"+"c".repeat(22),url="https://example.org/news",sha="sha256:"+"d".repeat(64);
const iso=(n:number)=>new Date(n).toISOString();
let before:NativeSignalTrackView;
const btn=(name:string)=>screen.getByRole("button",{name});
const setID=(value:string)=>fireEvent.change(screen.getByLabelText("原委托编号"),{target:{value}});
function mount(){const v=render(<NativeSignalControlPanel/>);setID(id);return v;}
async function read(){fireEvent.click(btn("读取原委托状态"));await screen.findByText("当前状态 / 修订");}
function checked(result:NonNullable<NativeSignalTrackView["last_check"]>["result"]="same"):NativeSignalTrackView{return {...before,revision:before.revision!+1,phase:result==="changed"?"review_change":"waiting",tick_allowed:false,
  checks_performed:before.checks_performed!+1,next_at:iso(Date.now()+900000),last_check:{at:iso(Date.now()),digest:sha,result}};}
function result(action:NativeSignalTrackActionReceipt["action"],v:NativeSignalTrackView):NativeSignalTrackActionReceipt{return {status:"applied",action,mandate_id:id,base_revision:before.revision!,new_revision:v.revision,view:v};}
beforeEach(()=>{
  vi.resetAllMocks();const now=Date.now();before={mandate_id:id,status:"created",state:"active",phase:"due",revision:1,title:"公开公告",record_id:record,source_url:url,match:"公告",created_at:iso(now-5000),until:iso(now+3600000),next_at:iso(now-5000),interval_ns:900000000000,checks:3,checks_performed:0,tick_allowed:true};
  vi.mocked(desktop.readSignalMandateStatusNative).mockImplementation(async()=>before);
  vi.mocked(desktop.tickSignalMandateNative).mockImplementation(async()=>result("tick",checked()));
  vi.mocked(desktop.controlSignalMandateNative).mockImplementation(async q=>result(q.action,{...before,revision:before.revision!+1,state:q.action==="pause"?"paused":q.action==="resume"?"active":"revoked",phase:q.action==="pause"?"paused":q.action==="resume"?"due":"revoked",tick_allowed:false}));
});
describe("原委托明确检查与控制",()=>{
  it("手输→冷读→预览→单次显式确认；仅原编号与原修订，无自动冷读/重复检查",async()=>{
    mount();expect(desktop.readSignalMandateStatusNative).not.toHaveBeenCalled();expect(screen.queryByRole("button",{name:"预览单次公开检查"})).toBeNull();
    await read();expect(desktop.readSignalMandateStatusNative).toHaveBeenCalledWith(id);expect(screen.getByText(url,{exact:false})).toBeVisible();
    fireEvent.click(btn("预览单次公开检查"));expect(desktop.tickSignalMandateNative).not.toHaveBeenCalled();
    expect(screen.getByText(/先扣一次检查额度/)).toBeVisible();fireEvent.click(btn("确认公开检查（联网一次）"));
    await screen.findByText(/已核对本次单次检查/);
    expect(desktop.tickSignalMandateNative).toHaveBeenCalledWith({mandate_id:id,revision:1,allow_public_read:true});
    expect(desktop.tickSignalMandateNative).toHaveBeenCalledTimes(1);expect(desktop.readSignalMandateStatusNative).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("button",{name:"预览单次公开检查"})).toBeNull();expect(screen.getByText(/剩余 2 次/)).toBeVisible();
  });
  it.each(["../a","mandate_1_x","mandate_1_"+"a".repeat(22)+"/"])("非法编号不读取：%s",s=>{
    mount();setID(s);expect(btn("读取原委托状态")).toBeDisabled();expect(desktop.readSignalMandateStatusNative).not.toHaveBeenCalled();
  });
  it.each(["not_found","unconfirmed"] as const)("只读 %s 不产生动作入口",async status=>{
    mount();vi.mocked(desktop.readSignalMandateStatusNative).mockResolvedValueOnce({mandate_id:id,status});
    fireEvent.click(btn("读取原委托状态"));await screen.findByText(status==="not_found"?"未找到此编号的委托。":"未确认原委托状态。");expect(screen.queryByRole("button",{name:/预览/})).toBeNull();
  });
  it.each(["waiting","expired","exhausted","review_change","source_lost","clock_regressed","paused","revoked"])("不可检查的状态：%s",async phase=>{
    const state=phase==="paused"||phase==="revoked"?phase:"active";
    before={...before,phase,state,tick_allowed:false};mount();await read();
    expect(btn("预览单次公开检查")).toBeDisabled();expect(desktop.tickSignalMandateNative).not.toHaveBeenCalled();
  });
  it.each(["pause","resume","revoke"] as const)("控制 %s 只本机修改，历史与额度保留",async a=>{
    const label={pause:"暂停跟踪",resume:"恢复跟踪",revoke:"撤回跟踪"}[a];
    if(a==="resume")before={...before,phase:"paused",state:"paused",tick_allowed:false};
    mount();await read();fireEvent.click(btn("预览"+label));expect(desktop.controlSignalMandateNative).not.toHaveBeenCalled();
    fireEvent.click(btn("确认"+label+"（仅本机）"));await screen.findByText(/本机控制已生效/);
    expect(desktop.controlSignalMandateNative).toHaveBeenCalledWith({mandate_id:id,revision:1,action:a});
    expect(desktop.tickSignalMandateNative).not.toHaveBeenCalled();expect(desktop.readSignalMandateStatusNative).toHaveBeenCalledTimes(1);
  });
  it("待结算 pending 永久禁止新的检查，合法本机控制仍可明确预览",async()=>{
    before={...before,revision:2,checks_performed:1,last_check:{at:before.created_at!,result:"pending",digest:sha},tick_allowed:false};mount();await read();
    expect(btn("预览单次公开检查")).toBeDisabled();expect(btn("预览撤回跟踪")).toBeEnabled();expect(screen.getByText(/即使到下一次时间/)).toBeVisible();
    expect(desktop.tickSignalMandateNative).not.toHaveBeenCalled();
  });
  it("来源已失效无 URL/match，仍可撤回；不掩饰未知来源",async()=>{
    before={...before,tick_allowed:false,source_url:undefined,match:undefined};mount();await read();expect(btn("预览单次公开检查")).toBeDisabled();
    expect(btn("预览撤回跟踪")).toBeEnabled();expect(screen.queryByText(url,{exact:false})).toBeNull();
  });
  it("已结算 unavailable 的后续新间隔需明确冷读和新确认",async()=>{
    vi.mocked(desktop.tickSignalMandateNative).mockImplementationOnce(async()=>result("tick",checked("unavailable")));
    mount();await read();fireEvent.click(btn("预览单次公开检查"));fireEvent.click(btn("确认公开检查（联网一次）"));
    await screen.findByText(/已核对本次单次检查/);expect(screen.getByText(/来源未能核对/)).toBeVisible();
    before={...checked("unavailable"),phase:"due",next_at:iso(Date.now()-1),tick_allowed:true};
    await read();fireEvent.click(btn("预览单次公开检查"));expect(desktop.tickSignalMandateNative).toHaveBeenCalledTimes(1);
    fireEvent.click(btn("确认公开检查（联网一次）"));await screen.findByText(/已核对本次单次检查/);
    expect(desktop.tickSignalMandateNative).toHaveBeenLastCalledWith({mandate_id:id,revision:2,allow_public_read:true});expect(desktop.tickSignalMandateNative).toHaveBeenCalledTimes(2);
  });
  it("未知回执仅允许重新冷读原号，不自动查询或保留旧预览",async()=>{
    vi.mocked(desktop.tickSignalMandateNative).mockResolvedValueOnce({mandate_id:id,action:"tick",base_revision:1,status:"unconfirmed"});
    mount();await read();fireEvent.click(btn("预览单次公开检查"));fireEvent.click(btn("确认公开检查（联网一次）"));
    expect(await screen.findByRole("alert")).toHaveTextContent("请只读核对原编号");expect(screen.getByLabelText("原委托编号")).toHaveValue(id);
    expect(screen.queryByRole("button",{name:/预览/})).toBeNull();expect(desktop.readSignalMandateStatusNative).toHaveBeenCalledTimes(1);expect(desktop.tickSignalMandateNative).toHaveBeenCalledTimes(1);
  });
  it("错修订或错原号回执不能视为成功",async()=>{
    mount();await read();fireEvent.click(btn("预览单次公开检查"));vi.mocked(desktop.tickSignalMandateNative).mockResolvedValueOnce({...result("tick",checked()),new_revision:4});
    fireEvent.click(btn("确认公开检查（联网一次）"));expect(await screen.findByRole("alert")).toHaveTextContent("未能确认");
    vi.mocked(desktop.readSignalMandateStatusNative).mockResolvedValueOnce({...before,mandate_id:other});fireEvent.click(btn("读取原委托状态"));
    expect(await screen.findByRole("alert")).toHaveTextContent("原委托状态无法核对");expect(screen.queryByRole("button",{name:/预览/})).toBeNull();
  });
  it("取消或编辑输入会丢弃原预览；旧面板迟到的冷读不会进入新面板",async()=>{
    const v=mount();await read();fireEvent.click(btn("预览单次公开检查"));fireEvent.click(btn("取消本次预览"));
    expect(screen.queryByRole("button",{name:"确认公开检查（联网一次）"})).toBeNull();
    fireEvent.click(btn("预览单次公开检查"));setID(other);expect(screen.queryByRole("button",{name:/确认公开检查/})).toBeNull();expect(desktop.tickSignalMandateNative).not.toHaveBeenCalled();
    let finish!:(v:NativeSignalTrackView)=>void;vi.mocked(desktop.readSignalMandateStatusNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    fireEvent.click(btn("读取原委托状态"));v.unmount();mount();await act(async()=>finish({...before,mandate_id:other}));expect(screen.queryByRole("button",{name:/预览/})).toBeNull();
  });
  it("最后一个安全修订能显示实际回执，但冷读后不提供任何进一步操作",async()=>{
    before={...before,revision:Number.MAX_SAFE_INTEGER-1};
    mount();await read();fireEvent.click(btn("预览暂停跟踪"));fireEvent.click(btn("确认暂停跟踪（仅本机）"));
    await screen.findByText(/本机控制已生效/);expect(screen.getByText(new RegExp("修订 "+Number.MAX_SAFE_INTEGER))).toBeVisible();
    before={...before,revision:Number.MAX_SAFE_INTEGER,state:"paused",phase:"paused",tick_allowed:false};await read();
    for(const label of ["预览单次公开检查","预览暂停跟踪","预览恢复跟踪","预览撤回跟踪"])expect(btn(label)).toBeDisabled();
    expect(desktop.controlSignalMandateNative).toHaveBeenCalledTimes(1);expect(desktop.tickSignalMandateNative).not.toHaveBeenCalled();
  });
  it("源结果 pending 与 tick_allowed=true 矛盾时拒绝整个视图",async()=>{
    before={...before,revision:2,checks_performed:1,last_check:{at:before.created_at!,result:"pending",digest:sha}};mount();fireEvent.click(btn("读取原委托状态"));
    expect(await screen.findByRole("alert")).toHaveTextContent("不能继续检查或控制");expect(screen.queryByRole("button",{name:/预览/})).toBeNull();
  });
});
