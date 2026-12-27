import {beforeEach,describe,it,expect,vi} from "vitest";
import {act,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeSignalWatchHistory,NativeSignalWatchHistoryItem,NativeSignalWatchView} from "../desktop/types";
import SignalWatchHistoryPanel from "./SignalWatchHistoryPanel";
vi.mock("../desktop/client",()=>({desktop:{listSignalWatchHistoryNative:vi.fn(),readSignalWatchStatusNative:vi.fn(),requestSignalWatchStopNative:vi.fn(),startSignalWatchNative:vi.fn()}}));
const id=(s:string)=>"watch_"+s.repeat(64),u=id("a"),e=id("b"),other=id("c"),mid="mandate_1_"+"r".repeat(22),sha="sha256:"+"d".repeat(64);
const iso=(n:number)=>new Date(n).toISOString();
let ended:NativeSignalWatchHistoryItem,list:NativeSignalWatchHistory;
const btn=(s:string)=>screen.getByRole("button",{name:s});
const itemButton=(id:string)=>btn("查看原值守详情："+id);
const details=()=>screen.getByLabelText("原值守只读详情");
async function load(){fireEvent.click(btn("读取本机值守回执"));await screen.findByText("本次读取覆盖");}
beforeEach(()=>{
  vi.resetAllMocks();const now=Date.now();
  ended={watch_id:e,status:"ended",mandate_id:mid,base_revision:3,last_revision:4,started_at:iso(now-3600000),until:iso(now-1000),max_checks:1,checks_attempted:1,checks_confirmed:1,reason:"budget",last_result:"same"};
  list={coverage:"complete",observed_count:2,scanned_count:2,unconfirmed_count:1,ended_count:1,unconfirmed:[{watch_id:u,status:"unconfirmed"}],ended:[ended],gaps:[]};
  vi.mocked(desktop.listSignalWatchHistoryNative).mockImplementation(async()=>list);vi.mocked(desktop.readSignalWatchStatusNative).mockImplementation(async id=>id===u?{watch_id:u,status:"unconfirmed"}:{...ended,review_digest:sha});
});
describe("Today 原值守回执只读列表",()=>{
  it("明确点击后才读；unknown优先、已结束默认折叠，点击exact ID详情且无proof/执行调用",async()=>{
    const {container}=render(<SignalWatchHistoryPanel/>);expect(desktop.listSignalWatchHistoryNative).not.toHaveBeenCalled();
    await load();expect(desktop.listSignalWatchHistoryNative).toHaveBeenCalledWith();expect(screen.getByText(/已观测 2 个编号，扫描 2 个/)).toBeVisible();
    const collapsed=container.querySelector("details")!;expect(collapsed.open).toBe(false);expect(screen.getByText("未核对的原值守").compareDocumentPosition(collapsed)&Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(desktop.readSignalWatchStatusNative).not.toHaveBeenCalled();fireEvent.click(itemButton(u));await within(details()).findByText(/不代表正在运行/);
    expect(desktop.readSignalWatchStatusNative).toHaveBeenCalledWith(u);fireEvent.click(screen.getByText("已结束历史（本次展示 1）"));
    fireEvent.click(itemButton(e));await within(details()).findByText("最后已结算修订（非当前委托状态）");expect(desktop.readSignalWatchStatusNative).toHaveBeenLastCalledWith(e);
    expect(container.textContent).not.toContain(sha);expect(desktop.requestSignalWatchStopNative).not.toHaveBeenCalled();expect(desktop.startSignalWatchNative).not.toHaveBeenCalled();
    expect(desktop.listSignalWatchHistoryNative).toHaveBeenCalledTimes(1);
  });
  it("完整空列表明确0而不是未知；部分覆盖空列表明确视野有限",async()=>{
    render(<SignalWatchHistoryPanel/>);list={coverage:"complete",observed_count:0,scanned_count:0,unconfirmed_count:0,ended_count:0,unconfirmed:[],ended:[],gaps:[]};await load();expect(screen.getByText(/本次完整核对未发现未核对项/)).toBeVisible();
    list={coverage:"partial",observed_count:129,scanned_count:128,unconfirmed_count:0,ended_count:128,unconfirmed:[],ended:[ended],gaps:["仅核对最近更新的 128 份值守记录，旧记录未全部核对"]};
    fireEvent.click(btn("重新读取值守回执"));await screen.findByText("部分覆盖（存在缺口）");expect(screen.getByText(/本次展示没有未核对项；范围并不完整/)).toBeVisible();expect(screen.getByText("仅核对最近更新的 128 份值守记录，旧记录未全部核对")).toBeVisible();
  });
  it("unavailable 不渲染伪零计数",async()=>{
    list={coverage:"unavailable",unconfirmed:[],ended:[],gaps:["值守记录位置暂不可核对"]};render(<SignalWatchHistoryPanel/>);await load();expect(screen.getByText("本机回执暂不可核对")).toBeVisible();
    expect(screen.getByText(/计数暂无可信值/)).toBeVisible();expect(screen.queryByText(/已观测 0/)).toBeNull();
  });
  it.each(["重复ID","错分类","假完整","超上限","错误扫描计数","proof混入","假不可用","任意缺口"])("错误列表 %s 不显示可信历史",async key=>{
    if(key==="重复ID")list.ended=[{...ended,watch_id:u}];if(key==="错分类")list.unconfirmed=[{...ended}];
    if(key==="假完整")list.observed_count=3;if(key==="超上限")list.scanned_count=129;if(key==="错误扫描计数")list.unconfirmed_count=2;
    if(key==="proof混入")(list.unconfirmed[0] as NativeSignalWatchView).review_digest=sha;if(key==="假不可用")list.coverage="unavailable";if(key==="任意缺口"){list.coverage="partial";list.gaps=["/private/location "+sha];}
    render(<SignalWatchHistoryPanel/>);fireEvent.click(btn("读取本机值守回执"));expect(await screen.findByRole("alert")).toHaveTextContent("不能当作没有未核对记录");expect(screen.queryByText("本次读取覆盖")).toBeNull();
  });
  it("每列24截断真实计数、大于24的缺口必须展示",async()=>{
    const more=Array.from({length:24},(_,i)=>({watch_id:"watch_"+i.toString(16).padStart(64,"0"),status:"unconfirmed" as const}));
    list={coverage:"partial",observed_count:27,scanned_count:27,unconfirmed_count:26,ended_count:1,unconfirmed:more,ended:[ended],gaps:["每组最多展示24份回执，尚有本次已核对记录未展示"]};
    render(<SignalWatchHistoryPanel/>);await load();expect(screen.getByText(/未核对 26 个（展示 24）/)).toBeVisible();expect(screen.getByText("每组最多展示24份回执，尚有本次已核对记录未展示")).toBeVisible();
  });
  it("只读详情的真实宿主状态与持久unknown区分，proof不显示且无任何控制入口",async()=>{
    render(<SignalWatchHistoryPanel/>);await load();vi.mocked(desktop.readSignalWatchStatusNative).mockResolvedValueOnce({watch_id:u,status:"running",review_digest:sha});
    fireEvent.click(itemButton(u));await within(details()).findByText(/当前宿主有前台调用/);
    expect(screen.getByText(/不代表已有新检查结算/)).toBeVisible();expect(screen.getByText(/未核对的原值守/)).toBeVisible();
    expect(screen.queryByText(sha)).toBeNull();expect(screen.queryByRole("button",{name:/停止|启动/})).toBeNull();
    expect(desktop.requestSignalWatchStopNative).not.toHaveBeenCalled();expect(desktop.startSignalWatchNative).not.toHaveBeenCalled();
  });
  it("错原号/错身份/错误修订不显示详情；RPC错误不能等同不存在",async()=>{
    render(<SignalWatchHistoryPanel/>);await load();vi.mocked(desktop.readSignalWatchStatusNative).mockResolvedValueOnce({watch_id:other,status:"not_found"});fireEvent.click(itemButton(u));expect(await within(details()).findByRole("alert")).toHaveTextContent("不能判断为已结束或不存在");
    vi.mocked(desktop.readSignalWatchStatusNative).mockRejectedValueOnce(new Error());fireEvent.click(itemButton(u));expect(await within(details()).findByRole("alert")).toBeVisible();
    fireEvent.click(screen.getByText("已结束历史（本次展示 1）"));vi.mocked(desktop.readSignalWatchStatusNative).mockResolvedValueOnce({...ended,review_digest:sha,base_revision:5,last_revision:6});
    fireEvent.click(itemButton(e));expect(await within(details()).findByRole("alert")).toBeVisible();expect(within(details()).queryByText("最后已结算修订（非当前委托状态）")).toBeNull();
  });
  it("快速切换原编号后旧响应作废；刷新时不自动详情读取",async()=>{
    let finish!:(v:NativeSignalWatchView)=>void;
    vi.mocked(desktop.readSignalWatchStatusNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));render(<SignalWatchHistoryPanel/>);await load();
    fireEvent.click(itemButton(u));fireEvent.click(screen.getByText("已结束历史（本次展示 1）"));fireEvent.click(itemButton(e));await within(details()).findByText("最后已结算修订（非当前委托状态）");
    await act(async()=>finish({watch_id:u,status:"running",review_digest:sha}));expect(within(details()).queryByText(/当前宿主有前台调用/)).toBeNull();
    fireEvent.click(btn("重新读取值守回执"));await screen.findByText("本次读取覆盖");expect(screen.queryByLabelText("原值守只读详情")).toBeNull();expect(desktop.readSignalWatchStatusNative).toHaveBeenCalledTimes(2);
  });
  it("刷新导致迟到详情无效；历史 RPC失败不显示旧列表",async()=>{
    let finish!:(v:NativeSignalWatchView)=>void;vi.mocked(desktop.readSignalWatchStatusNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));render(<SignalWatchHistoryPanel/>);await load();fireEvent.click(itemButton(u));
    vi.mocked(desktop.listSignalWatchHistoryNative).mockRejectedValueOnce(new Error());fireEvent.click(btn("重新读取值守回执"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");
    await act(async()=>finish({watch_id:u,status:"running",review_digest:sha}));expect(screen.queryByLabelText("原值守只读详情")).toBeNull();expect(screen.queryByText("本次读取覆盖")).toBeNull();
  });
});
