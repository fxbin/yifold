import {beforeEach,describe,it,expect,vi} from "vitest";
import {act,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeTodoReminderPreview,NativeTodoReminderView,NativeTodoItem,NativeTodoList,NativeTodoReminderHistory} from "../desktop/types";
import NativeTodoPanel from "./NativeTodoPanel";
vi.mock("../desktop/client",()=>({desktop:{nativePersonalTodoReminderAvailable:vi.fn(),nativePersonalTodoReminderHistoryAvailable:vi.fn(),listPersonalTodoReminderHistoryNative:vi.fn(),listPersonalTodosNative:vi.fn(),previewPersonalTodoAddNative:vi.fn(),confirmPersonalTodoAddNative:vi.fn(),previewPersonalTodoCompleteNative:vi.fn(),confirmPersonalTodoCompleteNative:vi.fn(),readPersonalTodoStatusNative:vi.fn(),previewPersonalTodoReminderNative:vi.fn(),confirmPersonalTodoReminderNative:vi.fn(),readPersonalTodoReminderStatusNative:vi.fn(),checkPersonalTodoReminderNative:vi.fn(),controlPersonalTodoReminderNative:vi.fn()}}));
const item=(c:string)=>"item_1_"+c.repeat(22),todo=item("a"),rem=item("b"),other=item("c"),mid="mandate_"+todo.slice(5),sha=(c:string)=>"sha256:"+c.repeat(64),base=sha("a"),recordDigest=sha("b"),proof=sha("c");
const iso=(n:number)=>new Date(n).toISOString();
let now:number,row:NativeTodoItem,list:NativeTodoList,p:NativeTodoReminderPreview,v:NativeTodoReminderView;
const btn=(name:string)=>screen.getByRole("button",{name}),click=(name:string)=>fireEvent.click(btn(name)),input=(name:string,value:string)=>fireEvent.change(screen.getByLabelText(name),{target:{value}});
beforeEach(()=>{
  vi.resetAllMocks();now=Date.now();
  row={id:todo,text:"核对资料",state:"open",displayable:true,can_complete:true,created_at:iso(now-60000),due_at:iso(now-3000)};
  list={status:"checked",base_digest:base,items:[row,{...row,id:other,due_at:undefined},{...row,id:item("d"),state:"closed",can_complete:false,closed_at:iso(now-1000)},{...row,id:item("e"),displayable:false,text:undefined}]};
  p={status:"reviewable",base_digest:base,record_id:todo,duration_hours:24,mandate_id:mid,reminder_id:rem,record_digest:recordDigest,review_digest:proof,created_at:iso(now-2000),due_at:row.due_at,until:iso(now-2000+86400000),valid_until:iso(now-2000+300000),record:row};
  v={status:"checked",mandate_id:mid,record_id:todo,reminder_id:rem,created_at:p.created_at,due_at:p.due_at,until:p.until,updated_at:p.created_at,revision:1,state:"armed",phase:"due"};
  vi.mocked(desktop.nativePersonalTodoReminderAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodoReminderHistoryAvailable).mockReturnValue(false);vi.mocked(desktop.listPersonalTodosNative).mockImplementation(async()=>list);
  vi.mocked(desktop.previewPersonalTodoReminderNative).mockImplementation(async()=>p);
  vi.mocked(desktop.confirmPersonalTodoReminderNative).mockImplementation(async()=>v);vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockImplementation(async()=>v);
});
async function select(){click("读取本机待办");await screen.findByRole("button",{name:"设置逾期本机提醒："+todo});click("设置逾期本机提醒："+todo);}
async function preview(){await select();click("预览逾期提醒授权");await screen.findByText("请核对有限本机提醒授权");}
async function read(){input("原逾期提醒授权编号",mid);click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");}
const consent=()=>fireEvent.click(screen.getByLabelText("同意仅创建一条本机逾期提醒"));
describe("有限逾期本机提醒授权",()=>{
  it("显式原行→预览→同意→登记，不自动读取、检查或创建，普通待办不变",async()=>{
    render(<NativeTodoPanel/>);expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();await preview();
    expect(screen.queryByRole("button",{name:"设置逾期本机提醒："+other})).toBeNull();expect(screen.queryByRole("button",{name:"设置逾期本机提醒："+item("e")})).toBeNull();
    expect(desktop.previewPersonalTodoReminderNative).toHaveBeenCalledTimes(1);expect(desktop.previewPersonalTodoReminderNative).toHaveBeenCalledWith({base_digest:base,record_id:todo,duration_hours:24});
    expect(btn("确认登记逾期提醒授权")).toBeDisabled();consent();click("确认登记逾期提醒授权");await screen.findByText("已登记有限本机提醒授权；没有检查或创建提醒。");
    expect(desktop.confirmPersonalTodoReminderNative).toHaveBeenCalledWith({base_digest:base,record_id:todo,duration_hours:24,mandate_id:mid,reminder_id:rem,record_digest:recordDigest,review_digest:proof,created_at:p.created_at,due_at:p.due_at,until:p.until,valid_until:p.valid_until,allow_local_reminder:true});
    expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);
    expect(btn("预览逾期提醒授权")).toBeDisabled();expect(btn("预览完成待办："+todo)).toBeEnabled();
  });
  it.each(["wrong base","wrong record","wrong mandate","wrong reminder","wrong due","wrong scope","bad expiry","bad nanos","wrong text","unexpected field"])( "拒绝错绑定预览 %s",async k=>{
    switch(k){case "wrong base":p.base_digest=proof;break;case "wrong record":p.record_id=other;break;case "wrong mandate":p.mandate_id="mandate_"+other.slice(5);break;case "wrong reminder":p.reminder_id=todo;break;case "wrong due":p.due_at=iso(now-4000);break;case "wrong scope":p.until=iso(now+3600000);break;case "bad expiry":p.valid_until=iso(now-1);break;case "bad nanos":p.valid_until=p.valid_until!.replace(/(\d{3})Z$/,"$1001Z");break;case "wrong text":p.record={...row,text:"别的"};break;case "unexpected field":Object.assign(p,{extra:"secret"});break;}
    render(<NativeTodoPanel/>);await select();click("预览逾期提醒授权");expect(await screen.findByRole("alert")).toHaveTextContent("预览无法核对");expect(desktop.confirmPersonalTodoReminderNative).not.toHaveBeenCalled();
  });
  it("原待办带+08:00时区及纳秒，核对UTC proof的同一绝对截止",async()=>{
    const raw=iso(now-3000+8*3600000).replace(/Z$/,"123+08:00"),utc=iso(now-3000).replace(/Z$/,"123Z");
    row.due_at=raw;p.due_at=utc;p.record={...row};render(<NativeTodoPanel/>);await preview();consent();expect(btn("确认登记逾期提醒授权")).toBeEnabled();
  });
  it("新主机原待办摘要可进入既有提醒预览，且必须保持同一摘要",async()=>{
    row.identity_digest=sha("e");p.record={...row};render(<NativeTodoPanel/>);await preview();expect(screen.getByText("请核对有限本机提醒授权")).toBeVisible();
  });
  it("嵌套原待办同ID摘要漂移不能登记提醒",async()=>{
    row.identity_digest=sha("e");p.record={...row,identity_digest:sha("f")};render(<NativeTodoPanel/>);await select();click("预览逾期提醒授权");expect(await screen.findByRole("alert")).toHaveTextContent("预览无法核对");expect(desktop.confirmPersonalTodoReminderNative).not.toHaveBeenCalled();
  });
  it("已有原授权仅显示历史状态，不延期也不自动冷读",async()=>{
    p={status:"existing",base_digest:base,record_id:todo,duration_hours:24,existing:v};render(<NativeTodoPanel/>);await select();click("预览逾期提醒授权");await screen.findByText("原待办已有授权；不会重复登记、延期或创建提醒。");
    expect(screen.queryByRole("button",{name:"确认登记逾期提醒授权"})).toBeNull();expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalTodoReminderNative).not.toHaveBeenCalled();
  });
  it("登记结果未知保留两原号，原号读取不存在仍阻止重复登记",async()=>{
    vi.mocked(desktop.confirmPersonalTodoReminderNative).mockResolvedValueOnce({mandate_id:mid,status:"unconfirmed"});vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockResolvedValueOnce({mandate_id:mid,status:"not_found"});
    render(<NativeTodoPanel/>);await preview();consent();click("确认登记逾期提醒授权");await screen.findByRole("alert");expect(screen.getByLabelText("原逾期提醒授权编号")).toHaveValue(mid);expect(screen.getByText("原提醒编号："+rem)).toBeVisible();
    click("只读核对原提醒授权");await screen.findByText("未找到原授权编号；不会自动重建或执行。");expect(btn("预览逾期提醒授权")).toBeDisabled();expect(desktop.confirmPersonalTodoReminderNative).toHaveBeenCalledTimes(1);
  });
  it("冷读→明确原修订检查一次→created+2，原提醒当前缺失也不再派发",async()=>{
    const result:NativeTodoReminderView={...v,revision:3,state:"created",phase:"created",updated_at:iso(now-1000),reminder_created_at:iso(now-1000),reminder_observation:"not_found"};
    vi.mocked(desktop.checkPersonalTodoReminderNative).mockResolvedValueOnce(result);render(<NativeTodoPanel/>);await read();click("本次手动检查逾期");expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();click("确认本次手动检查逾期（仅本机）");await screen.findByText("已核对历史本机提醒创建记录；不会再次创建。");
    expect(desktop.checkPersonalTodoReminderNative).toHaveBeenCalledWith({mandate_id:mid,revision:1,allow_local_reminder:true});expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);
    vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockResolvedValueOnce(result);click("只读核对原提醒授权");await screen.findByText(/这是历史已创建状态/);expect(btn("本次手动检查逾期")).toBeDisabled();
  });
  it("等待与恰好截止均禁检查，暂停/恢复/撤回只控制本机原revision",async()=>{
    v={...v,due_at:iso(now+20000),phase:"waiting"};vi.mocked(desktop.controlPersonalTodoReminderNative).mockImplementation(async q=>({...v,revision:q.revision+1,state:"paused",phase:"paused",updated_at:iso(now-1000)}));
    render(<NativeTodoPanel/>);await read();expect(btn("本次手动检查逾期")).toBeDisabled();click("暂停提醒授权");click("确认暂停提醒授权（仅本机）");await screen.findByText("本机控制已生效；没有执行检查。");expect(desktop.controlPersonalTodoReminderNative).toHaveBeenCalledWith({mandate_id:mid,revision:1,action:"pause"});expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();
  });
  it("pending有拟创建时间而非实际完成，严禁任何操作",async()=>{
    v={...v,revision:2,status:"unconfirmed",state:"pending",phase:"pending",updated_at:iso(now-1000),reminder_created_at:iso(now-1000),reminder_observation:"found"};
    render(<NativeTodoPanel/>);await read();expect(screen.getByText("预先记录的拟创建时间（未确认）")).toBeVisible();expect(screen.queryByRole("button",{name:"本次手动检查逾期"})).toBeNull();expect(screen.queryByRole("button",{name:"撤回提醒授权"})).toBeNull();
  });
  it("检查未知同修订冷读不得重试，其他修订明确重新核对",async()=>{
    vi.mocked(desktop.checkPersonalTodoReminderNative).mockRejectedValueOnce(Error());render(<NativeTodoPanel/>);await read();click("本次手动检查逾期");click("确认本次手动检查逾期（仅本机）");await screen.findByRole("alert");click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");expect(btn("本次手动检查逾期")).toBeDisabled();expect(btn("撤回提醒授权")).toBeDisabled();expect(desktop.checkPersonalTodoReminderNative).toHaveBeenCalledTimes(1);
  });
  it("普通待办与提醒并发互斥、旧实例迟到预览不污染新实例",async()=>{
    let done!:(value:NativeTodoReminderPreview)=>void;vi.mocked(desktop.previewPersonalTodoReminderNative).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));
    const a=render(<NativeTodoPanel/>);await select();click("预览逾期提醒授权");expect(btn("预览完成待办："+todo)).toBeDisabled();expect(btn("重新读取本机待办")).toBeDisabled();a.unmount();render(<NativeTodoPanel/>);await act(async()=>done(p));expect(screen.queryByText("请核对有限本机提醒授权")).toBeNull();expect(desktop.confirmPersonalTodoReminderNative).not.toHaveBeenCalled();
  });
  it("缺少实际 native capability 不挂子面板，不影响普通待办",async()=>{
    vi.mocked(desktop.nativePersonalTodoReminderAvailable).mockReturnValue(false);render(<NativeTodoPanel/>);click("读取本机待办");await screen.findByRole("button",{name:"预览完成待办："+todo});expect(screen.queryByRole("region",{name:"待办逾期本机提醒"})).toBeNull();expect(within(screen.getByRole("region",{name:"本机手工待办"})).queryByText("设置逾期本机提醒")).toBeNull();
  });
});

describe("本机授权登记索引",()=>{
  const region=()=>screen.getByRole("region",{name:"本机逾期提醒授权记录"});
  const selectLabel=(id:string)=>"选择原逾期提醒授权编号："+id;
  const data=():NativeTodoReminderHistory=>({coverage:"complete",gaps:[],items:[{mandate_id:mid,record_id:todo,reminder_id:rem,created_at:p.created_at!,due_at:p.due_at!,until:p.until!,status:"recorded"}]});
  beforeEach(()=>{vi.mocked(desktop.nativePersonalTodoReminderHistoryAvailable).mockReturnValue(true);vi.mocked(desktop.listPersonalTodoReminderHistoryNative).mockImplementation(async()=>data());});
  it("明确读取选择原号，既不自动冷读也不检查；用户仍须另点旧原号入口",async()=>{
    render(<NativeTodoPanel/>);
    expect(desktop.listPersonalTodoReminderHistoryNative).not.toHaveBeenCalled();expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();
    click("读取本机逾期提醒授权记录");await within(region()).findByRole("button",{name:selectLabel(mid)});
    expect(within(region()).getByText(/不代表已创建提醒/)).toBeVisible();expect(desktop.listPersonalTodoReminderHistoryNative).toHaveBeenCalledTimes(1);
    click(selectLabel(mid));expect(screen.getByLabelText("原逾期提醒授权编号")).toHaveValue(mid);
    expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalTodoReminderNative).not.toHaveBeenCalled();
    click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledWith(mid);
    expect(within(region()).getByRole("button",{name:selectLabel(mid)})).toBeEnabled();expect(desktop.listPersonalTodoReminderHistoryNative).toHaveBeenCalledTimes(1);
  });
  it.each(["partial","unavailable","complete"] as const)("覆盖 %s 空列表诚实区分",async coverage=>{
    vi.mocked(desktop.listPersonalTodoReminderHistoryNative).mockResolvedValueOnce({coverage,items:[],gaps:coverage==="complete"?[]:[coverage==="partial"?"candidate_unverified":"root_unavailable"]});
    render(<NativeTodoPanel/>);click("读取本机逾期提醒授权记录");await within(region()).findByRole("button",{name:"重新读取本机逾期提醒授权记录"});
    expect(within(region()).queryByText("本次完整核对没有可展示的历史记录。")!==null).toBe(coverage==="complete");
    if(coverage!=="complete")expect(within(region()).getByText("不能据此断言其余没有记录。")).toBeVisible();
  });
  it.each(["wrong grant","wrong reminder","bad status","extra proof","bad duration","wrong time","unsupported gap","duplicate","order","too many"])( "拒不可信元数据 %s",async k=>{
    const h=data(),r=h.items[0];
    switch(k){case "wrong grant":r.mandate_id="mandate_"+other.slice(5);break;case "wrong reminder":r.reminder_id=todo;break;case "bad status":Object.assign(r,{status:"created"});break;case "extra proof":Object.assign(r,{review_digest:proof});break;case "bad duration":r.until=iso(now+1);break;case "wrong time":r.created_at=r.created_at.replace(/Z$/,"+08:00");break;case "unsupported gap":h.coverage="partial";h.gaps=["opaque path"];break;case "duplicate":h.items.push({...r});break;case "order":h.items.push({...r,mandate_id:"mandate_"+other.slice(5),record_id:other,reminder_id:item("z"),created_at:iso(now-1000),until:iso(now-1000+86400000)});break;case "too many":h.items=Array(25).fill(r);break;}
    vi.mocked(desktop.listPersonalTodoReminderHistoryNative).mockResolvedValueOnce(h);render(<NativeTodoPanel/>);click("读取本机逾期提醒授权记录");expect(await within(region()).findByRole("alert")).toHaveTextContent("无法核对");expect(within(region()).queryByRole("button",{name:selectLabel(mid)})).toBeNull();expect(desktop.readPersonalTodoReminderStatusNative).not.toHaveBeenCalled();
  });
  it("时钟回拨后的历史时间仍可核对、纳秒顺序不会错判",async()=>{
    const h=data(),r=h.items[0],c1=iso(now+1000).replace(/(\d{3})Z$/,"$1002Z"),c2=iso(now+1000).replace(/(\d{3})Z$/,"$1001Z");
    h.items=[{...r,created_at:c1,until:iso(now+1000+86400000).replace(/(\d{3})Z$/,"$1002Z"),mandate_id:"mandate_"+other.slice(5),record_id:other,reminder_id:item("z")},{...r,created_at:c2,until:iso(now+1000+86400000).replace(/(\d{3})Z$/,"$1001Z")}];
    vi.mocked(desktop.listPersonalTodoReminderHistoryNative).mockResolvedValueOnce(h);render(<NativeTodoPanel/>);click("读取本机逾期提醒授权记录");await within(region()).findByRole("button",{name:selectLabel(mid)});expect(within(region()).getAllByRole("button",{name:/选择原逾期提醒授权编号：/})).toHaveLength(2);
  });
  it("从历史选择后拒绝同ID但原提醒身份被替换的冷读；手填仍兼容",async()=>{
    vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockResolvedValueOnce({...v,reminder_id:item("z")});
    render(<NativeTodoPanel/>);click("读取本机逾期提醒授权记录");await within(region()).findByRole("button",{name:selectLabel(mid)});click(selectLabel(mid));click("只读核对原提醒授权");
    expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原提醒授权");expect(screen.queryByRole("button",{name:"本次手动检查逾期"})).toBeNull();
    input("原逾期提醒授权编号","");input("原逾期提醒授权编号",mid);click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");
  });
  it("重复点列表不发第二请求，旧实例迟到结果丢弃",async()=>{
    let done!:(h:NativeTodoReminderHistory)=>void;vi.mocked(desktop.listPersonalTodoReminderHistoryNative).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));
    const a=render(<NativeTodoPanel/>);click("读取本机逾期提醒授权记录");expect(btn("读取本机逾期提醒授权记录")).toBeDisabled();click("读取本机逾期提醒授权记录");
    expect(desktop.listPersonalTodoReminderHistoryNative).toHaveBeenCalledTimes(1);a.unmount();render(<NativeTodoPanel/>);await act(async()=>done(data()));expect(within(region()).queryByRole("button",{name:selectLabel(mid)})).toBeNull();
  });
});

describe("已确证原本机提醒创建的父摘要通知",()=>{
  it("原手动Check确证created+2且found，仅通知一次；后续只读不通知",async()=>{
    const onApplied=vi.fn(()=>{throw Error("fixture attention callback");}),result:NativeTodoReminderView={...v,revision:3,state:"created",phase:"created",updated_at:iso(now-1000),reminder_created_at:iso(now-1000),reminder_observation:"found"};
    vi.mocked(desktop.checkPersonalTodoReminderNative).mockResolvedValueOnce(result);render(<NativeTodoPanel onApplied={onApplied}/>);await read();click("本次手动检查逾期");expect(onApplied).not.toHaveBeenCalled();click("确认本次手动检查逾期（仅本机）");await screen.findByText("已核对历史本机提醒创建记录；不会再次创建。");expect(onApplied).toHaveBeenCalledTimes(1);
    vi.mocked(desktop.readPersonalTodoReminderStatusNative).mockResolvedValueOnce(result);click("只读核对原提醒授权");await screen.findByText(/这是历史已创建状态/);expect(onApplied).toHaveBeenCalledTimes(1);
  });
  it.each(["not_found","unconfirmed","invalidated","pending","waiting","malformed"] as const)("手动检查 %s 不通知父摘要",async outcome=>{
    const onApplied=vi.fn(),at=iso(now-1000);let result:NativeTodoReminderView;
    if(outcome==="not_found"||outcome==="unconfirmed")result={...v,revision:3,state:"created",phase:"created",updated_at:at,reminder_created_at:at,reminder_observation:outcome};
    else if(outcome==="invalidated")result={...v,revision:2,state:"invalidated",phase:"invalidated",updated_at:at};
    else if(outcome==="pending")result={...v,status:"unconfirmed",revision:2,state:"pending",phase:"pending",updated_at:at,reminder_created_at:at,reminder_observation:"unconfirmed"};
    else if(outcome==="waiting")result={...v,phase:"waiting"};
    else result={...v,revision:2,state:"created",phase:"created",updated_at:at,reminder_created_at:at,reminder_observation:"found"};
    vi.mocked(desktop.checkPersonalTodoReminderNative).mockResolvedValueOnce(result);render(<NativeTodoPanel onApplied={onApplied}/>);await read();click("本次手动检查逾期");click("确认本次手动检查逾期（仅本机）");
    await screen.findByText(outcome==="malformed"?/本次操作结果无法核对/:outcome==="invalidated"?/原待办已失效，不创建提醒/:outcome==="pending"?/本次结果未确认/:outcome==="waiting"?/本机核对尚未逾期/:/已核对历史本机提醒创建记录/);
    expect(onApplied).not.toHaveBeenCalled();
  });
  it("仅登记授权或本机控制，没有创建本机提醒，不通知",async()=>{
    const onApplied=vi.fn();render(<NativeTodoPanel onApplied={onApplied}/>);await preview();consent();click("确认登记逾期提醒授权");await screen.findByText(/已登记有限本机提醒授权/);expect(onApplied).not.toHaveBeenCalled();
    click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");vi.mocked(desktop.controlPersonalTodoReminderNative).mockResolvedValueOnce({...v,state:"paused",phase:"paused",revision:2,updated_at:iso(now-1000)});click("暂停提醒授权");click("确认暂停提醒授权（仅本机）");await screen.findByText(/本机控制已生效/);expect(onApplied).not.toHaveBeenCalled();
  });
});

describe("本机提醒控制锁占用的确定未写入回执",()=>{
  const noWrite="本次未写入；请手动冷读原授权，再明确确认。";
  const names={pause:"暂停提醒授权",resume:"恢复提醒授权",revoke:"撤回提醒授权"} as const;
  type Control=keyof typeof names;
  const busy=(action:Control)=>({mandate_id:mid,revision:v.revision!,control_action:action,status:"control_busy" as const});
  // 直接故意提供未核对的宿主回执；即使桥已独立拦截，组件仍不可错误释放尝试。
  function returnBusy(value:unknown){vi.mocked(desktop.controlPersonalTodoReminderNative).mockResolvedValueOnce(value as Awaited<ReturnType<typeof desktop.controlPersonalTodoReminderNative>>);}
  function chooseAndConfirm(action:Control){click(names[action]);click("确认"+names[action]+"（仅本机）");}
  it.each(["pause","resume","revoke"] as const)("合法 %s 未写入，必须重新冷读并独立确认才可控制",async action=>{
    if(action==="resume")v={...v,revision:2,state:"paused",phase:"paused",updated_at:iso(now-1000)};
    const q={mandate_id:mid,revision:v.revision!,action},onApplied=vi.fn();
    returnBusy(busy(action));
    vi.mocked(desktop.controlPersonalTodoReminderNative).mockResolvedValueOnce({...v,revision:v.revision!+1,state:action==="pause"?"paused":action==="resume"?"armed":"revoked",phase:action==="pause"?"paused":action==="resume"?"due":"revoked",updated_at:iso(now-500)});
    render(<NativeTodoPanel onApplied={onApplied}/>);await read();chooseAndConfirm(action);
    expect(await screen.findByText(noWrite)).toBeVisible();
    expect(screen.getByLabelText("原逾期提醒授权编号")).toHaveValue(mid);
    expect(screen.queryByRole("button",{name:names[action]})).toBeNull();
    expect(screen.queryByRole("button",{name:"确认"+names[action]+"（仅本机）"})).toBeNull();
    expect(desktop.controlPersonalTodoReminderNative).toHaveBeenCalledTimes(1);
    expect(desktop.controlPersonalTodoReminderNative).toHaveBeenNthCalledWith(1,q);
    expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);
    expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();
    expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();expect(onApplied).not.toHaveBeenCalled();
    click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");
    expect(btn(names[action])).toBeEnabled();expect(desktop.controlPersonalTodoReminderNative).toHaveBeenCalledTimes(1);
    click(names[action]);click("取消本次提醒操作");
    expect(desktop.controlPersonalTodoReminderNative).toHaveBeenCalledTimes(1);
    chooseAndConfirm(action);await screen.findByText("本机控制已生效；没有执行检查。");
    expect(desktop.controlPersonalTodoReminderNative).toHaveBeenCalledTimes(2);
    expect(desktop.controlPersonalTodoReminderNative).toHaveBeenNthCalledWith(2,q);
    expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(2);
    expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();expect(onApplied).not.toHaveBeenCalled();
  });
  it.each(["wrong mandate","wrong revision","wrong action","extra field","missing action","transport","unknown"] as const)("非精确 %s 保留原修订未知锁",async variant=>{
    const q=busy("pause");
    if(variant==="wrong mandate")returnBusy({...q,mandate_id:"mandate_"+other.slice(5)});
    else if(variant==="wrong revision")returnBusy({...q,revision:q.revision+1});
    else if(variant==="wrong action")returnBusy({...q,control_action:"revoke"});
    else if(variant==="extra field")returnBusy({...q,state:undefined});
    else if(variant==="missing action")returnBusy({mandate_id:q.mandate_id,revision:q.revision,status:q.status});
    else if(variant==="transport")vi.mocked(desktop.controlPersonalTodoReminderNative).mockRejectedValueOnce(Error());
    else returnBusy({mandate_id:mid,status:"unconfirmed"});
    render(<NativeTodoPanel/>);await read();chooseAndConfirm("pause");
    expect(await screen.findByRole("alert")).toHaveTextContent(/本次.*结果.*[核确]/);
    expect(screen.queryByText(noWrite)).toBeNull();
    expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);
    expect(desktop.controlPersonalTodoReminderNative).toHaveBeenCalledTimes(1);
    click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");
    expect(btn("暂停提醒授权")).toBeDisabled();expect(btn("撤回提醒授权")).toBeDisabled();expect(btn("本次手动检查逾期")).toBeDisabled();
    expect(desktop.controlPersonalTodoReminderNative).toHaveBeenCalledTimes(1);expect(desktop.checkPersonalTodoReminderNative).not.toHaveBeenCalled();
  });
  it("检查绝不接收控制占用的未写入回执",async()=>{
    vi.mocked(desktop.checkPersonalTodoReminderNative).mockResolvedValueOnce(busy("pause") as unknown as NativeTodoReminderView);
    render(<NativeTodoPanel/>);await read();click("本次手动检查逾期");click("确认本次手动检查逾期（仅本机）");
    expect(await screen.findByRole("alert")).toHaveTextContent("本次操作结果无法核对");
    expect(screen.queryByText(noWrite)).toBeNull();expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);
    click("只读核对原提醒授权");await screen.findByText("当前状态 / 修订");
    expect(btn("本次手动检查逾期")).toBeDisabled();expect(btn("撤回提醒授权")).toBeDisabled();
    expect(desktop.controlPersonalTodoReminderNative).not.toHaveBeenCalled();expect(desktop.checkPersonalTodoReminderNative).toHaveBeenCalledTimes(1);
  });
  it("旧面板迟到占用回执不替新面板填写结果或发请求",async()=>{
    let reply!:(r:Awaited<ReturnType<typeof desktop.controlPersonalTodoReminderNative>>)=>void;
    vi.mocked(desktop.controlPersonalTodoReminderNative).mockImplementationOnce(()=>new Promise(resolve=>{reply=resolve;}));
    const first=render(<NativeTodoPanel/>);await read();chooseAndConfirm("pause");first.unmount();
    render(<NativeTodoPanel/>);await act(async()=>reply(busy("pause") as unknown as Awaited<ReturnType<typeof desktop.controlPersonalTodoReminderNative>>));
    expect(screen.queryByText(noWrite)).toBeNull();expect(screen.getByLabelText("原逾期提醒授权编号")).toHaveValue("");
    expect(desktop.readPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);expect(desktop.controlPersonalTodoReminderNative).toHaveBeenCalledTimes(1);
  });
});
