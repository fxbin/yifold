import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";
import {act,cleanup,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeTodoReminderView,NativeTodoReminderWaitPreview,NativeTodoReminderWaitView,NativeTodoReminderBackgroundWaitPreview,NativeTodoReminderBackgroundWaitReceipt,NativeTodoReminderBackgroundWaitView,NativeTodoReminderBackgroundWaitHistory} from "../desktop/types";
let NativeTodoReminderPanel:typeof import("./NativeTodoReminderPanel").default;
vi.mock("../desktop/client",()=>({desktop:Object.fromEntries([
  "nativePersonalTodoReminderAvailable","nativePersonalTodoReminderWaitAvailable","nativePersonalTodoReminderBackgroundWaitAvailable","nativePersonalTodoReminderAckAvailable","nativePersonalTodoReminderHistoryAvailable","nativePersonalTodoReminderWaitHistoryAvailable",
  "readPersonalTodoReminderStatusNative","checkPersonalTodoReminderNative","controlPersonalTodoReminderNative","previewPersonalTodoReminderWaitNative","startPersonalTodoReminderWaitNative","readPersonalTodoReminderWaitStatusNative","requestPersonalTodoReminderWaitStopNative",
  "previewPersonalTodoReminderBackgroundWaitNative","startPersonalTodoReminderBackgroundWaitNative","readPersonalTodoReminderBackgroundWaitStatusNative","listPersonalTodoReminderBackgroundWaitHistoryNative",
  "readPersonalTodoReminderAckStatusNative","previewPersonalTodoReminderAckNative","confirmPersonalTodoReminderAckNative",
].map(n=>[n,vi.fn()]))}));
const D=(c:string)=>"sha256:"+c.repeat(64),item=(c:string)=>"item_1_"+c.repeat(22),waitID=(c:string)=>"wait_1_"+c.repeat(22),todo=item("a"),rem=item("b"),mid="mandate_"+todo.slice(5),other="mandate_"+item("e").slice(5),wait=waitID("c"),oldWait=waitID("d"),proof=D("a");
const iso=(n:number)=>new Date(n).toISOString().replace(/(\.\d*?)0+Z$/,"$1Z").replace(".Z","Z");
let now:number,v:NativeTodoReminderView,p:NativeTodoReminderBackgroundWaitPreview,r:NativeTodoReminderBackgroundWaitReceipt,history:NativeTodoReminderBackgroundWaitHistory,fg:NativeTodoReminderWaitPreview;
const panel=()=>within(screen.getByRole("region",{name:"后台等候逾期提醒"})),btn=(name:string)=>screen.getByRole("button",{name}),click=(n:string)=>fireEvent.click(btn(n)),input=(n:string,value:string)=>fireEvent.change(screen.getByLabelText(n),{target:{value}});
const consent=()=>panel().getByLabelText("同意本次有限后台等候，关闭窗口后也可在原期限内最多创建一条本机提醒");
const start=()=>btn("确认启动有限后台等候"),preview=()=>btn("预览后台等候逾期"),cold=()=>btn("只读核对原后台等候"),orig=()=>panel().getByLabelText("原后台等候编号（只读核对）"),revision=()=>panel().getByLabelText("原后台等候修订");
const q3=()=>({mandate_id:mid,revision:p.revision,wait_id:p.wait_id});
const pending=(status:"launch_reserved"|"child_claimed"|"wait_claimed"="launch_reserved",revision=p.revision,w=p.wait_id):NativeTodoReminderBackgroundWaitView=>({mandate_id:mid,revision,wait_id:w,status,mode:"background",review_digest:proof,record_id:todo,reminder_id:rem,due_at:p.due_at,until:p.until,launched_at:iso(now-900),...(status==="wait_claimed"?{started_at:iso(now-800)}:{})} as NativeTodoReminderBackgroundWaitView);
const terminal=():NativeTodoReminderBackgroundWaitView=>({...pending("wait_claimed"),status:"ended",ended_at:iso(now-50),reason:"created",check_attempted:true,result:{...v,state:"created",phase:"created",revision:p.revision+2,updated_at:iso(now-100),reminder_created_at:iso(now-100),reminder_observation:"found"}} as NativeTodoReminderBackgroundWaitView);
const unknown=():NativeTodoReminderBackgroundWaitView=>({...q3(),status:"unconfirmed"});
function deferred<T>(){let resolve!:(v:T)=>void;return {promise:new Promise<T>(r=>{resolve=r;}),resolve};}
function mount(onApplied=vi.fn(),onWaitActiveChange=vi.fn()){return render(<NativeTodoReminderPanel onBusyChange={vi.fn()} onWaitActiveChange={onWaitActiveChange} onApplied={onApplied}/>);}
function noAuto(){
  for(const f of [desktop.checkPersonalTodoReminderNative,desktop.controlPersonalTodoReminderNative,desktop.startPersonalTodoReminderWaitNative,desktop.previewPersonalTodoReminderWaitNative,desktop.readPersonalTodoReminderWaitStatusNative,desktop.requestPersonalTodoReminderWaitStopNative,desktop.readPersonalTodoReminderAckStatusNative])expect(f).not.toHaveBeenCalled();
}
beforeEach(async()=>{
  vi.resetModules();NativeTodoReminderPanel=(await import("./NativeTodoReminderPanel")).default;vi.resetAllMocks();now=Date.now();
  v={mandate_id:mid,status:"checked",record_id:todo,reminder_id:rem,revision:1,created_at:iso(now-60000),updated_at:iso(now-60000),due_at:iso(now-5000),until:iso(now-60000+86400000),state:"armed",phase:"due"};
  p={mandate_id:mid,revision:1,duration_minutes:1,mode:"background",status:"reviewable",wait_id:wait,record_id:todo,reminder_id:rem,review_digest:proof,due_at:v.due_at!,mandate_until:v.until!,created_at:iso(now-1000),until:iso(now-1000+60000),valid_until:iso(now-1000+60000)};
  r={...q3(),mode:"background",review_digest:proof,status:"launch_requested"};
  history={mandate_id:mid,coverage:"complete",items:[{wait_id:wait,revision:1,launched_at:iso(now-900),until:p.until,status:"launch_reserved"}],gaps:[]};
  const {mode,...common}=p;void mode;fg={...common,review_digest:D("b"),wait_id:oldWait};
  vi.mocked(desktop.nativePersonalTodoReminderAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodoReminderWaitAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodoReminderBackgroundWaitAvailable).mockReturnValue(true);
  vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockImplementation(async()=>v);
  vi.mocked(desktop.previewPersonalTodoReminderBackgroundWaitNative).mockImplementation(async()=>p);vi.mocked(desktop.startPersonalTodoReminderBackgroundWaitNative).mockImplementation(async()=>r);vi.mocked(desktop.listPersonalTodoReminderBackgroundWaitHistoryNative).mockImplementation(async()=>history);vi.mocked(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).mockImplementation(async()=>pending());
  vi.mocked(desktop.previewPersonalTodoReminderWaitNative).mockImplementation(async()=>fg);
});
afterEach(cleanup);
async function read(){input("原逾期提醒授权编号",mid);click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");}
async function prepare(){await read();input("最长后台等待分钟数","1");fireEvent.click(preview());await panel().findByText("请核对有限后台等候窗口");}
function approve(){fireEvent.click(consent());fireEvent.click(start());}
describe("明确有限后台本机逾期提醒",()=>{
  it("原授权读取→精确预览→独立后台同意→启动请求仅历史fact；不自动读或刷新，原手动暂停撤回检查保留",async()=>{
    const onApplied=vi.fn(),owner=vi.fn();mount(onApplied,owner);
    expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();expect(desktop.listPersonalTodoReminderBackgroundWaitHistoryNative).not.toHaveBeenCalled();expect(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).not.toHaveBeenCalled();
    await prepare();expect(desktop.previewPersonalTodoReminderBackgroundWaitNative).toHaveBeenCalledWith({mandate_id:mid,revision:1,duration_minutes:1});expect(consent()).not.toBeChecked();expect(start()).toBeDisabled();noAuto();
    approve();await panel().findByText(/已请求启动有限后台等候/);expect(desktop.startPersonalTodoReminderBackgroundWaitNative).toHaveBeenCalledTimes(1);expect(desktop.startPersonalTodoReminderBackgroundWaitNative).toHaveBeenCalledWith({mandate_id:mid,revision:1,duration_minutes:1,mode:"background",wait_id:wait,review_digest:proof,created_at:p.created_at,until:p.until,valid_until:p.valid_until,allow_background_local_reminder:true});
    expect(orig()).toHaveValue(wait);expect(revision()).toHaveValue("1");expect(panel().queryByRole("button",{name:"确认启动有限后台等候"})).toBeNull();expect(preview()).toBeDisabled();expect(screen.queryByRole("button",{name:"预览前台等候逾期"})).toBeNull();
    expect(btn("本次手动检查逾期")).toBeEnabled();expect(btn("暂停提醒授权")).toBeEnabled();expect(btn("撤回提醒授权")).toBeEnabled();
    expect(onApplied).not.toHaveBeenCalled();expect(owner).not.toHaveBeenCalled();expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).not.toHaveBeenCalled();expect(desktop.listPersonalTodoReminderBackgroundWaitHistoryNative).not.toHaveBeenCalled();noAuto();
  });
  it.each(["mode","mandate","revision","due","wrong window","wrong reminder","expired","zero digest","extra"] as const)("拒绝后台预览错scope %s",async mode=>{
    if(mode==="mode")p={...p,mode:"foreground"} as unknown as NativeTodoReminderBackgroundWaitPreview;
    if(mode==="mandate")p={...p,mandate_id:other};
    if(mode==="revision")p={...p,revision:2};
    if(mode==="due")p={...p,due_at:iso(now-4000)};
    if(mode==="wrong window")p={...p,until:iso(now+120000)};
    if(mode==="wrong reminder")p={...p,reminder_id:todo};
    if(mode==="expired")p={...p,valid_until:iso(now-1)};
    if(mode==="zero digest")p={...p,review_digest:D("0")};
    if(mode==="extra")p={...p,launch_digest:D("7")} as NativeTodoReminderBackgroundWaitPreview;
    mount();await read();input("最长后台等待分钟数","1");fireEvent.click(preview());await panel().findByRole("alert");expect(panel().queryByRole("button",{name:"确认启动有限后台等候"})).toBeNull();expect(desktop.startPersonalTodoReminderBackgroundWaitNative).not.toHaveBeenCalled();noAuto();
  });
  it.each(["unknown","wrong proof","wrong wait","extra PID","transport"] as const)("原三坐标未知跨设置重挂，原修订禁双重等候但仍能手动控制 %s",async mode=>{
    if(mode==="unknown")r={...r,status:"unconfirmed"};
    if(mode==="wrong proof")r={...r,review_digest:D("7")};
    if(mode==="wrong wait")r={...r,wait_id:oldWait};
    if(mode==="extra PID")r={...r,pid:999} as NativeTodoReminderBackgroundWaitReceipt;
    if(mode==="transport")vi.mocked(desktop.startPersonalTodoReminderBackgroundWaitNative).mockRejectedValueOnce(Error("synthetic error"));
    const owner=vi.fn(),onApplied=vi.fn(),first=mount(onApplied,owner);await prepare();approve();await panel().findByText(/原后台启动结果/);
    first.unmount();mount(onApplied,owner);await read();expect(preview()).toBeDisabled();expect(screen.queryByRole("button",{name:"预览前台等候逾期"})).toBeNull();expect(btn("本次手动检查逾期")).toBeEnabled();expect(btn("暂停提醒授权")).toBeEnabled();expect(btn("撤回提醒授权")).toBeEnabled();
    expect(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).not.toHaveBeenCalled();fireEvent.click(panel().getByRole("button",{name:"选择本次会话原后台等候编号："+wait}));expect(revision()).toHaveValue("1");expect(orig()).toHaveValue(wait);expect(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).not.toHaveBeenCalled();
    vi.mocked(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).mockResolvedValueOnce(unknown());fireEvent.click(cold());await panel().findByText("原后台结果尚未确认");expect(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).toHaveBeenCalledWith(q3());expect(preview()).toBeDisabled();expect(desktop.startPersonalTodoReminderBackgroundWaitNative).toHaveBeenCalledTimes(1);expect(onApplied).not.toHaveBeenCalled();expect(owner).not.toHaveBeenCalled();noAuto();
  });
  it("背景窗口期限改变废弃旧预览同意；1..1440严格范围",async()=>{
    mount();await prepare();fireEvent.click(consent());input("最长后台等待分钟数","1441");expect(preview()).toBeDisabled();expect(panel().queryByRole("button",{name:"确认启动有限后台等候"})).toBeNull();input("最长后台等待分钟数","1");fireEvent.click(preview());await panel().findByText("请核对有限后台等候窗口");expect(consent()).not.toBeChecked();expect(start()).toBeDisabled();expect(desktop.startPersonalTodoReminderBackgroundWaitNative).not.toHaveBeenCalled();
  });
  it("历史只按手工原授权范围，跨修订用户选择只填写，明确之后q3冷读；不把launch/claim当活跃",async()=>{
    history={...history,items:[history.items[0],{wait_id:oldWait,revision:0+2,launched_at:iso(now-5000),until:iso(now+30000),status:"launch_reserved"}]};
    mount();await read();expect(desktop.listPersonalTodoReminderBackgroundWaitHistoryNative).not.toHaveBeenCalled();click("读取此原授权的后台等候记录");await panel().findByText("本次完整覆盖");expect(desktop.listPersonalTodoReminderBackgroundWaitHistoryNative).toHaveBeenCalledWith(mid);expect(preview()).toBeDisabled();expect(screen.queryByRole("button",{name:"预览前台等候逾期"})).toBeNull();
    fireEvent.click(panel().getByRole("button",{name:"选择原后台等候编号："+oldWait}));expect(revision()).toHaveValue("2");expect(orig()).toHaveValue(oldWait);expect(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).not.toHaveBeenCalled();
    vi.mocked(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).mockResolvedValueOnce({...pending("child_claimed",2,oldWait),launched_at:history.items[1].launched_at,until:history.items[1].until});
    fireEvent.click(cold());await panel().findByText("原子进程启动领取已核对");expect(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).toHaveBeenCalledWith({mandate_id:mid,revision:2,wait_id:oldWait});expect(panel().getByText(/这不是进程仍活跃/)).toBeVisible();expect(desktop.startPersonalTodoReminderBackgroundWaitNative).not.toHaveBeenCalled();noAuto();
  });
  it.each(["wrong scope","duplicate rev","wrong order","bad shape","unknown gap"] as const)("历史错绑定不给用户选择 %s",async mode=>{
    if(mode==="wrong scope")history={...history,mandate_id:other};
    if(mode==="duplicate rev")history={...history,items:[history.items[0],{...history.items[0],wait_id:oldWait}]};
    if(mode==="wrong order")history={...history,items:[history.items[0],{...history.items[0],revision:2,wait_id:oldWait,launched_at:iso(now-500)}]};
    if(mode==="bad shape")history={...history,items:[{...history.items[0],launch_digest:D("7")} as NativeTodoReminderBackgroundWaitHistory["items"][number]]};
    if(mode==="unknown gap")history={...history,coverage:"partial",gaps:["unsupported"]};
    mount();await read();click("读取此原授权的后台等候记录");await panel().findByRole("alert");expect(panel().queryByRole("button",{name:"选择原后台等候编号："+wait})).toBeNull();expect(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).not.toHaveBeenCalled();noAuto();
  });
  it("partial/unavailable历史不解释为没有记录；可手工原号冷查",async()=>{
    mount();await read();history={...history,coverage:"partial",gaps:["candidate_unverified"]};click("读取此原授权的后台等候记录");await panel().findByText("部分覆盖，仍可能存在未展示记录");history={mandate_id:mid,coverage:"unavailable",items:[],gaps:["root_unavailable"]};click("重新读取此原授权的后台等候记录");await panel().findByText("本机记录暂不可核对，不能当成没有记录");expect(panel().queryByText("本次完整核对没有可展示的历史记录。")).toBeNull();
    input("原后台等候修订","1");input("原后台等候编号（只读核对）",wait);fireEvent.click(cold());await panel().findByText("原后台启动已领取");expect(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).toHaveBeenCalledWith(q3());noAuto();
  });
  it.each(["launch_reserved","child_claimed","wait_claimed","ended","not_found","unconfirmed"] as const)("原三坐标冷查只展示历史可信状态 %s，不刷新或重派",async mode=>{
    const onApplied=vi.fn();mount(onApplied);await prepare();approve();await panel().findByText(/已请求启动有限后台等候/);
    const view=mode==="ended"?terminal():mode==="unconfirmed"||mode==="not_found"?{...q3(),status:mode}:pending(mode);
    vi.mocked(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).mockResolvedValueOnce(view as NativeTodoReminderBackgroundWaitView);
    fireEvent.click(cold());await panel().findByText(mode==="ended"?"原后台等待已结束":mode==="not_found"?"本次未找到这个原等候编号":mode==="unconfirmed"?"原后台结果尚未确认":mode==="child_claimed"?"原子进程启动领取已核对":mode==="wait_claimed"?"原本机等待领取已核对":"原后台启动已领取");
    expect(preview()).toBeDisabled();expect(onApplied).not.toHaveBeenCalled();expect(desktop.startPersonalTodoReminderBackgroundWaitNative).toHaveBeenCalledTimes(1);noAuto();
  });
  it.each(["wrong original","wrong outer","wrong window","wrong record","invalid terminal","raw PID"] as const)("冷查错证明拒绝且原已领取保持 %s",async mode=>{
    mount();await prepare();approve();await panel().findByText(/已请求启动有限后台等候/);let bad:NativeTodoReminderBackgroundWaitView=pending();
    if(mode==="wrong original")bad={...pending(),wait_id:oldWait};
    if(mode==="wrong outer")bad={...pending(),review_digest:D("7")} as NativeTodoReminderBackgroundWaitView;
    if(mode==="wrong window")bad={...pending(),until:iso(now+120000)} as NativeTodoReminderBackgroundWaitView;
    if(mode==="wrong record")bad={...pending(),reminder_id:todo} as NativeTodoReminderBackgroundWaitView;
    if(mode==="invalid terminal")bad={...terminal(),check_attempted:false} as NativeTodoReminderBackgroundWaitView;
    if(mode==="raw PID")bad={...pending(),pid:999} as NativeTodoReminderBackgroundWaitView;
    vi.mocked(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).mockResolvedValueOnce(bad);fireEvent.click(cold());await panel().findByRole("alert");expect(preview()).toBeDisabled();expect(desktop.startPersonalTodoReminderBackgroundWaitNative).toHaveBeenCalledTimes(1);
  });
  it("背景预览和start在途其它明确前台/手动控制阻断；start结算后不占前台active owner",async()=>{
    const owner=vi.fn(),onApplied=vi.fn();mount(onApplied,owner);await read();input("最长后台等待分钟数","1");
    const waitPreview=deferred<NativeTodoReminderBackgroundWaitPreview>();vi.mocked(desktop.previewPersonalTodoReminderBackgroundWaitNative).mockReturnValueOnce(waitPreview.promise);fireEvent.click(preview());
    expect(btn("预览前台等候逾期")).toBeDisabled();expect(btn("本次手动检查逾期")).toBeDisabled();expect(btn("暂停提醒授权")).toBeDisabled();await act(async()=>waitPreview.resolve(p));
    expect(btn("预览前台等候逾期")).toBeEnabled();const waitStart=deferred<NativeTodoReminderBackgroundWaitReceipt>();vi.mocked(desktop.startPersonalTodoReminderBackgroundWaitNative).mockReturnValueOnce(waitStart.promise);approve();
    expect(btn("暂停提醒授权")).toBeDisabled();expect(cold()).toBeDisabled();expect(btn("只读核对原提醒授权")).toBeDisabled();await act(async()=>waitStart.resolve(r));
    expect(btn("暂停提醒授权")).toBeEnabled();expect(btn("本次手动检查逾期")).toBeEnabled();expect(owner).not.toHaveBeenCalled();expect(onApplied).not.toHaveBeenCalled();noAuto();
  });
  it("前台领取后背景同修订无新preview，前台active锁依旧且原Stop入口可见",async()=>{
    mount();await read();const waitStart=deferred<NativeTodoReminderWaitView>();vi.mocked(desktop.startPersonalTodoReminderWaitNative).mockReturnValueOnce(waitStart.promise);
    input("最长前台等待分钟数","1");click("预览前台等候逾期");await screen.findByText("请核对精确前台等候窗口");fireEvent.click(screen.getByLabelText("同意本次前台到期后最多创建一条本机提醒"));click("确认启动前台等候");await screen.findByText("正在等待原前台等候结算");
    expect(cold()).toBeDisabled();expect(panel().queryByRole("button",{name:"预览后台等候逾期"})).toBeNull();expect(btn("请求停止原前台等候")).toBeEnabled();expect(desktop.previewPersonalTodoReminderBackgroundWaitNative).not.toHaveBeenCalled();
    await act(async()=>waitStart.resolve({wait_id:oldWait,mandate_id:mid,revision:1,record_id:todo,reminder_id:rem,review_digest:fg.review_digest,due_at:fg.due_at,started_at:iso(now-500),until:fg.until,status:"unconfirmed"}));click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");expect(panel().queryByRole("button",{name:"预览后台等候逾期"})).toBeNull();expect(desktop.startPersonalTodoReminderBackgroundWaitNative).not.toHaveBeenCalled();
  });
  it("会话map上限不淘汰、不扩大限制；满后确切当前历史领取暂时阻该前台，原手动控制保留",async()=>{
    mount();await read();
    for(let i=0;i<1024;i+=24){
      history={mandate_id:mid,coverage:"complete",gaps:[],items:Array.from({length:Math.min(24,1024-i)},(_,j)=>({revision:i+j+2,wait_id:"wait_1_"+String(i+j+2).padStart(22,"0"),status:"launch_reserved" as const,launched_at:iso(now-900-j),until:p.until}))};
      click(i===0?"读取此原授权的后台等候记录":"重新读取此原授权的后台等候记录");await panel().findByText("本次完整覆盖");
    }
    expect(panel().getByText(/已达原尝试记录上限/)).toBeVisible();expect(preview()).toBeDisabled();
    // 满容量并不阻止无相同领取证据的旧前台入口。
    expect(btn("预览前台等候逾期")).toBeEnabled();expect(btn("本次手动检查逾期")).toBeEnabled();
    history={mandate_id:mid,coverage:"complete",items:[{revision:1,wait_id:wait,launched_at:iso(now-900),until:p.until,status:"launch_reserved"}],gaps:[]};
    click("重新读取此原授权的后台等候记录");await panel().findByRole("button",{name:"选择原后台等候编号："+wait});
    expect(screen.queryByRole("button",{name:"预览前台等候逾期"})).toBeNull();expect(preview()).toBeDisabled();expect(btn("本次手动检查逾期")).toBeEnabled();expect(btn("撤回提醒授权")).toBeEnabled();
    fireEvent.click(panel().getByRole("button",{name:"选择原后台等候编号："+wait}));
    vi.mocked(desktop.readPersonalTodoReminderBackgroundWaitStatusNative).mockResolvedValueOnce({...pending(),launched_at:iso(now-800)} as NativeTodoReminderBackgroundWaitView);
    fireEvent.click(cold());await panel().findByRole("alert");expect(screen.queryByRole("button",{name:"预览前台等候逾期"})).toBeNull();expect(desktop.startPersonalTodoReminderBackgroundWaitNative).not.toHaveBeenCalled();noAuto();
  },15000);
  it("旧宿主没有背景native capability，原前台与手动控制保持，零新读取或启动",async()=>{
    vi.mocked(desktop.nativePersonalTodoReminderBackgroundWaitAvailable).mockReturnValue(false);mount();await read();expect(screen.queryByRole("region",{name:"后台等候逾期提醒"})).toBeNull();expect(btn("预览前台等候逾期")).toBeEnabled();expect(btn("本次手动检查逾期")).toBeEnabled();expect(desktop.previewPersonalTodoReminderBackgroundWaitNative).not.toHaveBeenCalled();
  });
});
