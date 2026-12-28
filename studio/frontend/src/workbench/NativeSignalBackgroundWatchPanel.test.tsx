import {beforeEach,describe,it,expect,vi} from "vitest";
import {act,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeSignalTrackView,NativeSignalBackgroundWatchPreview,NativeSignalBackgroundWatchView,NativeSignalBackgroundWatchHistory,NativeSignalBackgroundWatchReceipt} from "../desktop/types";
import NativeSignalBackgroundWatchPanel from "./NativeSignalBackgroundWatchPanel";
vi.mock("../desktop/client",()=>({desktop:{nativeSignalBackgroundWatchAvailable:vi.fn(),signalBackgroundWatchAvailable:vi.fn(),readSignalMandateStatusNative:vi.fn(),previewSignalBackgroundWatchNative:vi.fn(),startSignalBackgroundWatchNative:vi.fn(),readSignalBackgroundWatchStatusNative:vi.fn(),listSignalBackgroundWatchHistoryNative:vi.fn(),tickSignalMandateNative:vi.fn(),startSignalWatchNative:vi.fn(),controlSignalMandateNative:vi.fn()}}));
const iso=(n:number)=>new Date(n).toISOString().replace(/(\.\d*?)0+Z$/,"$1Z").replace(".Z","Z"),sha=(c:string)=>"sha256:"+c.repeat(64);
let count=0,now:number,id:string,wid:string,s:NativeSignalTrackView,p:NativeSignalBackgroundWatchPreview,r:NativeSignalBackgroundWatchReceipt,v:NativeSignalBackgroundWatchView,h:NativeSignalBackgroundWatchHistory;
const midLabel="后台检查原委托编号",readLabel="读取后台检查原委托",previewLabel="预览后台一次公开检查",confirmLabel="确认启动后台一次公开检查",consentLabel="同意本次有限后台窗口最多读取原公开网址一次",coldM="原后台值守委托编号（只读核对）",coldR="原后台值守修订（只读核对）",coldW="原后台值守编号（只读核对）",coldLabel="只读核对原后台信号值守",historyLabel="读取本机后台信号值守记录";
const btn=(name:string)=>screen.getByRole("button",{name}),click=(name:string)=>fireEvent.click(btn(name)),input=(name:string,value:string)=>fireEvent.change(screen.getByLabelText(name,{exact:true}),{target:{value}}),region=()=>screen.getByRole("region",{name:"本机后台信号值守记录"});
const q=()=>({mandate_id:id,revision:1,duration_minutes:60,max_checks:1 as const}),orig=()=>({mandate_id:id,revision:1,watch_id:wid});
beforeEach(()=>{
  vi.resetAllMocks();now=Date.now();count++;id="mandate_"+count+"_"+"a".repeat(22);wid="watch_"+count.toString(16).padStart(64,"0");
  s={mandate_id:id,status:"created",state:"active",phase:"due",revision:1,record_id:"item_"+count+"_"+"b".repeat(22),title:"隔离公开信号",source_url:"https://example.org/public",match:"合成定位词",checks:5,checks_performed:0,interval_ns:900000000000,created_at:iso(now-60000),next_at:iso(now-5000),until:iso(now+86400000),tick_allowed:true};
  p={...q(),mode:"background",status:"reviewable",watch_id:wid,record_id:s.record_id!,source_url:s.source_url!,match:s.match!,checks:5,checks_performed:0,interval_ns:s.interval_ns!,created_at:iso(now-1000),until:iso(now-1000+3600000),valid_until:iso(now-1000+300000),next_at:s.next_at!,mandate_until:s.until!,review_digest:sha("a")};
  r={...orig(),mode:"background",review_digest:p.review_digest,status:"launch_requested"};
  v={...orig(),status:"ended",mode:"background",review_digest:p.review_digest,launched_at:iso(now-900),until:p.until,max_checks:1,started_at:iso(now-800),last_revision:2,checks_attempted:1,checks_confirmed:1,reason:"budget",last_result:"same"};
  h={coverage:"complete",items:[{...orig(),launched_at:iso(now-900),until:p.until,status:"launch_reserved"}],gaps:[]};
  vi.mocked(desktop.nativeSignalBackgroundWatchAvailable).mockReturnValue(true);vi.mocked(desktop.signalBackgroundWatchAvailable).mockResolvedValue(true);vi.mocked(desktop.readSignalMandateStatusNative).mockImplementation(async()=>s);
  vi.mocked(desktop.previewSignalBackgroundWatchNative).mockImplementation(async()=>p);vi.mocked(desktop.startSignalBackgroundWatchNative).mockImplementation(async()=>r);
  vi.mocked(desktop.readSignalBackgroundWatchStatusNative).mockImplementation(async()=>v);vi.mocked(desktop.listSignalBackgroundWatchHistoryNative).mockImplementation(async()=>h);
});
async function ready(panel:Parameters<typeof render>[0]){const view=render(panel);await screen.findByRole("region",{name:"后台一次公开检查"});return view;}
async function read(){input(midLabel,id);click(readLabel);await screen.findByRole("button",{name:previewLabel});}
async function prep(){await read();click(previewLabel);await screen.findByLabelText(consentLabel);}
function approve(){fireEvent.click(screen.getByLabelText(consentLabel));click(confirmLabel);}
function untouched(){
  expect(desktop.tickSignalMandateNative).not.toHaveBeenCalled();expect(desktop.controlSignalMandateNative).not.toHaveBeenCalled();expect(desktop.startSignalWatchNative).not.toHaveBeenCalled();
}
describe("有限后台一次公开信号检查",()=>{
  it("用户明确读原委托、预览、独立同意，仅启动请求；原三号手动冷读才有历史结算，无自动API",async()=>{
    const busy=vi.fn();await ready(<NativeSignalBackgroundWatchPanel onBusyChange={busy}/>);
    expect(desktop.readSignalMandateStatusNative).not.toHaveBeenCalled();expect(desktop.listSignalBackgroundWatchHistoryNative).not.toHaveBeenCalled();expect(desktop.readSignalBackgroundWatchStatusNative).not.toHaveBeenCalled();
    expect(desktop.signalBackgroundWatchAvailable).toHaveBeenCalledTimes(1);await prep();expect(desktop.previewSignalBackgroundWatchNative).toHaveBeenCalledWith(q());expect(btn(confirmLabel)).toBeDisabled();expect(screen.getByLabelText(consentLabel)).not.toBeChecked();expect(desktop.startSignalBackgroundWatchNative).not.toHaveBeenCalled();
    approve();await screen.findByText(/已请求启动后台一次公开检查/);
    expect(desktop.startSignalBackgroundWatchNative).toHaveBeenCalledWith({...q(),mode:"background",watch_id:wid,created_at:p.created_at,until:p.until,valid_until:p.valid_until,review_digest:p.review_digest,allow_background_public_read:true});
    expect(screen.getByLabelText(coldM)).toHaveValue(id);expect(screen.getByLabelText(coldR)).toHaveValue("1");expect(screen.getByLabelText(coldW)).toHaveValue(wid);
    expect(desktop.readSignalBackgroundWatchStatusNative).not.toHaveBeenCalled();expect(desktop.listSignalBackgroundWatchHistoryNative).not.toHaveBeenCalled();
    click(coldLabel);await screen.findByText("原后台值守已结束");expect(desktop.readSignalBackgroundWatchStatusNative).toHaveBeenCalledWith(orig());expect(desktop.readSignalMandateStatusNative).toHaveBeenCalledTimes(1);expect(desktop.startSignalBackgroundWatchNative).toHaveBeenCalledTimes(1);expect(busy.mock.calls).toEqual([[true],[false],[true],[false],[true],[false],[true],[false]]);untouched();
  });
  it.each(["wrong mode","wrong source","wrong match","wrong revision","wrong count","wrong digest","wrong valid","wrong after due","extra field"] as const)("错预览 %s 禁启动",async k=>{
    if(k==="wrong mode")Object.assign(p,{mode:"foreground"});if(k==="wrong source")p.source_url="https://example.org/different";if(k==="wrong match")p.match="错词";if(k==="wrong revision")p.revision=2;if(k==="wrong count")Object.assign(p,{max_checks:2});if(k==="wrong digest")p.review_digest=sha("0");if(k==="wrong valid")p.valid_until=iso(now+300001);if(k==="wrong after due")p.until=iso(now-5000);if(k==="extra field")Object.assign(p,{allow_public_read:true});
    await ready(<NativeSignalBackgroundWatchPanel/>);await read();click(previewLabel);expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(screen.queryByRole("button",{name:confirmLabel})).toBeNull();expect(desktop.startSignalBackgroundWatchNative).not.toHaveBeenCalled();untouched();
  });
  it("原来源可合法进一步截短窗口；确定UTC纳秒proof不可漂移",async()=>{
    p.created_at=p.created_at.replace(/(?:\.\d+)?Z$/,".000000123Z");const c=Date.parse(p.created_at);
    p.until=new Date(c+60000).toISOString().replace(".000Z",".000000123Z");p.valid_until=p.until;
    await ready(<NativeSignalBackgroundWatchPanel/>);await prep();expect(btn(confirmLabel)).toBeDisabled();fireEvent.click(screen.getByLabelText(consentLabel));expect(btn(confirmLabel)).toBeEnabled();expect(desktop.startSignalBackgroundWatchNative).not.toHaveBeenCalled();
  });
  it.each(["revoked","invalid source","pending","exhausted","expired"] as const)("原授权%s无后台预览",async k=>{
    if(k==="revoked")s.state="revoked";if(k==="invalid source")s.source_url="http://127.0.0.1/a";if(k==="pending"){s.checks_performed=1;s.last_check={at:iso(now-1000),result:"pending",digest:sha("a")};}if(k==="exhausted")s.checks_performed=s.checks;if(k==="expired")s.until=iso(now-1);
    await ready(<NativeSignalBackgroundWatchPanel/>);input(midLabel,id);click(readLabel);expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(screen.queryByRole("button",{name:previewLabel})).toBeNull();expect(desktop.startSignalBackgroundWatchNative).not.toHaveBeenCalled();
  });
  it.each(["unknown","transport","wrong proof","extra field"] as const)("启动 %s 保留原三个编号，重挂也只手动冷读、不重派",async k=>{
    if(k==="unknown")r.status="unconfirmed";if(k==="transport")vi.mocked(desktop.startSignalBackgroundWatchNative).mockRejectedValueOnce(Error());if(k==="wrong proof")r.review_digest=sha("b");if(k==="extra field")Object.assign(r,{pid:123});
    v={...orig(),status:"not_found"};const first=await ready(<NativeSignalBackgroundWatchPanel/>);await prep();approve();await screen.findByRole("alert");first.unmount();
    await ready(<NativeSignalBackgroundWatchPanel/>);await read();expect(btn(previewLabel)).toBeDisabled();
    const details=screen.getByText(/本会话原后台值守编号/).parentElement as HTMLDetailsElement;if(!details.open)fireEvent.click(within(details).getByText(/本会话原后台值守编号/));
    click("选择本会话原后台信号值守编号："+wid);expect(screen.getByLabelText(coldM)).toHaveValue(id);expect(desktop.readSignalBackgroundWatchStatusNative).not.toHaveBeenCalled();
    click(coldLabel);await screen.findByText("本次未找到原后台值守");expect(btn(previewLabel)).toBeDisabled();expect(desktop.startSignalBackgroundWatchNative).toHaveBeenCalledTimes(1);untouched();
  });
  it.each(["launch_reserved","child_claimed","watch_claimed","ended"] as const)("原全局历史选择只填三号，%s不表示实时运行",async status=>{
    const historical={...orig(),status:"launch_reserved" as const,launched_at:iso(now-900),until:p.until};
    const other={mandate_id:id,revision:2,watch_id:"watch_"+count.toString(16).padStart(64,"f"),launched_at:iso(now-5000),until:p.until,status:"launch_reserved" as const};h.items=[historical,other];
    if(status==="launch_reserved"||status==="child_claimed")v={...orig(),status,mode:"background",review_digest:p.review_digest,launched_at:historical.launched_at,until:p.until,max_checks:1};
    else v={...v,status,...(status==="watch_claimed"?{checks_attempted:1,checks_confirmed:0,last_revision:1,reason:"pending",last_result:undefined}:{})};if(status==="watch_claimed")delete v.last_result;
    await ready(<NativeSignalBackgroundWatchPanel/>);click(historyLabel);await within(region()).findByRole("button",{name:"选择原后台信号值守编号："+wid});
    expect(desktop.listSignalBackgroundWatchHistoryNative).toHaveBeenCalledWith();expect(desktop.readSignalMandateStatusNative).not.toHaveBeenCalled();expect(desktop.readSignalBackgroundWatchStatusNative).not.toHaveBeenCalled();
    click("选择原后台信号值守编号："+wid);expect(screen.getByLabelText(coldM)).toHaveValue(id);expect(screen.getByLabelText(coldR)).toHaveValue("1");expect(screen.getByLabelText(coldW)).toHaveValue(wid);expect(desktop.readSignalBackgroundWatchStatusNative).not.toHaveBeenCalled();
    click(coldLabel);await screen.findByText(/只读核对历史事实，不表示子进程仍活跃/);expect(desktop.readSignalBackgroundWatchStatusNative).toHaveBeenCalledWith(orig());expect(desktop.startSignalBackgroundWatchNative).not.toHaveBeenCalled();untouched();
  });
  it.each(["partial","unavailable","complete"] as const)("历史 %s 保留覆盖事实",async coverage=>{
    h={coverage,items:[],gaps:coverage==="complete"?[]:[coverage==="partial"?"candidate_unverified":"root_unavailable"]};await ready(<NativeSignalBackgroundWatchPanel/>);click(historyLabel);await within(region()).findByRole("button",{name:"重新读取本机后台信号值守记录"});
    expect(within(region()).queryByText("本次完整核对没有可展示的历史记录。")!==null).toBe(coverage==="complete");
    if(coverage!=="complete")expect(within(region()).getByText("不能据此断言其余没有记录。")).toBeVisible();
    expect(desktop.readSignalBackgroundWatchStatusNative).not.toHaveBeenCalled();
  });
  it.each(["duplicate coordinate","wrong watch","extra field","wrong order","unknown gap","wrong time","partial empty gap"] as const)("无可信全局历史 %s 不提供选择",async k=>{
    const row=h.items[0];
    if(k==="duplicate coordinate")h.items.push({...row,watch_id:"watch_"+"e".repeat(64)});if(k==="wrong watch")row.watch_id="wait_x";if(k==="extra field")Object.assign(row,{source_url:"https://example.org"});if(k==="wrong order")h.items.push({...row,revision:2,watch_id:"watch_"+"e".repeat(64),launched_at:iso(now-500)});if(k==="unknown gap"){h.coverage="partial";Object.assign(h,{gaps:["untrusted/path"]});}if(k==="wrong time")row.launched_at=row.launched_at.replace("Z","+08:00");if(k==="partial empty gap")h.coverage="partial";
    await ready(<NativeSignalBackgroundWatchPanel/>);click(historyLabel);expect(await within(region()).findByRole("alert")).toHaveTextContent("无法核对");expect(within(region()).queryByRole("button",{name:"选择原后台信号值守编号："+wid})).toBeNull();expect(desktop.readSignalBackgroundWatchStatusNative).not.toHaveBeenCalled();
  });
  it.each(["wrong proof","wrong revision","wrong launch","wrong count","wrong end","extra field"] as const)("原已领取历史 %s 不冒称结算",async k=>{
    if(k==="wrong proof")v.review_digest=sha("b");if(k==="wrong revision")v.revision=2;if(k==="wrong launch")v.launched_at=iso(now-2000);if(k==="wrong count")v.checks_attempted=2;if(k==="wrong end")v.checks_confirmed=0;if(k==="extra field")Object.assign(v,{pid:7});
    await ready(<NativeSignalBackgroundWatchPanel/>);await prep();approve();await screen.findByText(/已请求启动后台一次公开检查/);click(coldLabel);expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原后台三编号");expect(screen.queryByText("原后台值守已结束")).toBeNull();expect(desktop.startSignalBackgroundWatchNative).toHaveBeenCalledTimes(1);
  });
  it("短在途事务互斥、卸载丢弃旧预览，无自动发送",async()=>{
    let done!:(x:NativeSignalBackgroundWatchPreview)=>void;vi.mocked(desktop.previewSignalBackgroundWatchNative).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));const busy=vi.fn(),first=await ready(<NativeSignalBackgroundWatchPanel onBusyChange={busy}/>);await read();click(previewLabel);expect(btn(readLabel)).toBeDisabled();expect(btn(historyLabel)).toBeDisabled();first.unmount();
    await ready(<NativeSignalBackgroundWatchPanel/>);await act(async()=>done(p));expect(screen.queryByRole("button",{name:confirmLabel})).toBeNull();expect(desktop.startSignalBackgroundWatchNative).not.toHaveBeenCalled();expect(busy).toHaveBeenLastCalledWith(false);
  });
  it("原生绑定缺、实际平台不支持或探测拒绝均隐藏，不调用任何业务",async()=>{
    vi.mocked(desktop.nativeSignalBackgroundWatchAvailable).mockReturnValue(false);
    const first=render(<NativeSignalBackgroundWatchPanel/>);await act(async()=>{});expect(screen.queryByRole("region",{name:"后台一次公开检查"})).toBeNull();expect(desktop.signalBackgroundWatchAvailable).not.toHaveBeenCalled();first.unmount();
    vi.mocked(desktop.nativeSignalBackgroundWatchAvailable).mockReturnValue(true);vi.mocked(desktop.signalBackgroundWatchAvailable).mockResolvedValueOnce(false);
    const second=render(<NativeSignalBackgroundWatchPanel/>);await act(async()=>{});expect(screen.queryByRole("region",{name:"后台一次公开检查"})).toBeNull();expect(desktop.signalBackgroundWatchAvailable).toHaveBeenCalledTimes(1);second.unmount();
    vi.mocked(desktop.signalBackgroundWatchAvailable).mockRejectedValueOnce(Error());
    render(<NativeSignalBackgroundWatchPanel/>);await act(async()=>{});expect(screen.queryByRole("region",{name:"后台一次公开检查"})).toBeNull();expect(desktop.signalBackgroundWatchAvailable).toHaveBeenCalledTimes(2);
    expect(desktop.readSignalMandateStatusNative).not.toHaveBeenCalled();expect(desktop.listSignalBackgroundWatchHistoryNative).not.toHaveBeenCalled();expect(desktop.previewSignalBackgroundWatchNative).not.toHaveBeenCalled();expect(desktop.startSignalBackgroundWatchNative).not.toHaveBeenCalled();expect(desktop.readSignalBackgroundWatchStatusNative).not.toHaveBeenCalled();
  });
  it("平台探测卸载迟回不显示旧入口，新挂载仍按新的实际结果",async()=>{
    let done!:(result:boolean)=>void;vi.mocked(desktop.signalBackgroundWatchAvailable).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));
    const first=render(<NativeSignalBackgroundWatchPanel/>);await act(async()=>{});expect(screen.queryByRole("region",{name:"后台一次公开检查"})).toBeNull();first.unmount();
    vi.mocked(desktop.signalBackgroundWatchAvailable).mockResolvedValueOnce(false);render(<NativeSignalBackgroundWatchPanel/>);await act(async()=>done(true));
    expect(screen.queryByRole("region",{name:"后台一次公开检查"})).toBeNull();expect(desktop.signalBackgroundWatchAvailable).toHaveBeenCalledTimes(2);expect(desktop.listSignalBackgroundWatchHistoryNative).not.toHaveBeenCalled();expect(desktop.startSignalBackgroundWatchNative).not.toHaveBeenCalled();
  });
  it("实际平台有效但父owner禁止，不调用任何业务",async()=>{
    await ready(<NativeSignalBackgroundWatchPanel canStart={()=>false}/>);input(midLabel,id);click(readLabel);click(historyLabel);expect(desktop.readSignalMandateStatusNative).not.toHaveBeenCalled();expect(desktop.listSignalBackgroundWatchHistoryNative).not.toHaveBeenCalled();
  });
  it("同一watch编号改绑其他委托的全局历史不可信，已尝试原三号仍保留",async()=>{
    await ready(<NativeSignalBackgroundWatchPanel/>);await prep();approve();await screen.findByText(/已请求启动后台一次公开检查/);
    h.items[0].mandate_id="mandate_9999_"+"z".repeat(22);
    click(historyLabel);expect(await within(region()).findByRole("alert")).toHaveTextContent("无法核对");
    expect(screen.getByLabelText(coldM)).toHaveValue(id);expect(screen.getByLabelText(coldW)).toHaveValue(wid);
    expect(desktop.readSignalBackgroundWatchStatusNative).not.toHaveBeenCalled();expect(desktop.startSignalBackgroundWatchNative).toHaveBeenCalledTimes(1);
  });
  it("有界1024原编号容量满不淘汰、不启动新后台，独立历史读取和原三号冷读仍可用",async()=>{
    const n=100000;
    const rows=(batch:number)=>Array.from({length:24},(_,i)=>{const k=n+batch*24+i;return {mandate_id:"mandate_"+k+"_"+"z".repeat(22),revision:1,watch_id:"watch_"+k.toString(16).padStart(64,"b"),launched_at:iso(now-1000),until:iso(now+60000),status:"launch_reserved" as const};});
    await ready(<NativeSignalBackgroundWatchPanel/>);
    const historyRegion=region(),load=within(historyRegion).getByRole("button",{name:historyLabel});
    for(let i=0;i<43;i++){
      h={coverage:"complete",items:rows(i),gaps:[]};
      // Every page is still a real explicit click and awaited React update.
      // Avoid 43 whole-DOM accessible-name/visibility scans under the full
      // parallel suite; the fixed original button and exact row labels bind
      // each page without relaxing any capacity or action-count assertions.
      expect(load).toBeEnabled();await act(async()=>{fireEvent.click(load);});
      expect(historyRegion.querySelector('button[aria-label="选择原后台信号值守编号：'+h.items[0].watch_id+'"]')).not.toBeNull();
    }
    expect(screen.getByText("本会话原后台值守编号（1024）")).toBeVisible();
    await read();expect(screen.getByText(/本会话原回执容量已满/)).toBeVisible();expect(btn(previewLabel)).toBeDisabled();
    const selected=h.items[23];click("选择原后台信号值守编号："+selected.watch_id);
    vi.mocked(desktop.readSignalBackgroundWatchStatusNative).mockResolvedValueOnce({mandate_id:selected.mandate_id,revision:selected.revision,watch_id:selected.watch_id,status:"launch_reserved",mode:"background",review_digest:sha("a"),max_checks:1,launched_at:selected.launched_at,until:selected.until});
    click(coldLabel);await screen.findByText("原后台启动领取已核对");expect(desktop.listSignalBackgroundWatchHistoryNative).toHaveBeenCalledTimes(43);expect(desktop.startSignalBackgroundWatchNative).not.toHaveBeenCalled();untouched();
  });
});
