import {beforeEach,describe,it,expect,vi} from "vitest";
import {act,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeTodoList,NativeTodoItem,NativeTodoAddPreview,NativeTodoCompletePreview,NativeTodoChangeReceipt} from "../desktop/types";
import NativeTodoPanel,{type NativeTodoAttempt} from "./NativeTodoPanel";
vi.mock("../desktop/client",()=>({desktop:{nativePersonalTodosAvailable:vi.fn(),nativePersonalChatAvailable:vi.fn(),nativePersonalTodoReminderAvailable:vi.fn(),listPersonalTodosNative:vi.fn(),previewPersonalTodoAddNative:vi.fn(),confirmPersonalTodoAddNative:vi.fn(),previewPersonalTodoCompleteNative:vi.fn(),confirmPersonalTodoCompleteNative:vi.fn(),readPersonalTodoStatusNative:vi.fn()}}));
const id=(c:string)=>"item_1_"+c.repeat(22),openID=id("a"),closedID=id("b"),newID=id("c"),hiddenID=id("d"),sha=(c:string)=>"sha256:"+c.repeat(64);
const iso=(n:number)=>new Date(n).toISOString(),base=sha("a"),proof=sha("b"),newBase=sha("c"),text="检查公告",due="2027-02-03T09:00+08:00",utc="2027-02-03T01:00:00.000Z";
let list:NativeTodoList,open:NativeTodoItem,closed:NativeTodoItem,hidden:NativeTodoItem,add:NativeTodoAddPreview,complete:NativeTodoCompletePreview,now:number;
const btn=(name:string)=>screen.getByRole("button",{name});
const input=(name:string,value:string)=>fireEvent.change(screen.getByLabelText(name),{target:{value}});
const completeBtn=(id:string)=>btn("预览完成待办："+id);
function added(p=add):NativeTodoChangeReceipt{return {status:"applied",action:"add",record_id:p.record_id,base_digest:base,review_digest:proof,new_digest:newBase,record:p.candidate};}
function completed(p=complete):NativeTodoChangeReceipt{return {status:"applied",action:"complete",record_id:p.record.id,base_digest:base,review_digest:proof,new_digest:newBase,record:{...p.record,state:"closed",can_complete:false,closed_at:iso(now)}};}
beforeEach(()=>{
  vi.resetAllMocks();now=Date.now();open={id:openID,text:"整理日程",created_at:iso(now-60000),state:"open",due_at:iso(now+86400000),displayable:true,can_complete:true};
  closed={...open,id:closedID,closed_at:iso(now-1000),state:"closed",can_complete:false,text};
  hidden={id:hiddenID,created_at:iso(now-60000),state:"open",displayable:false,can_complete:true};
  list={base_digest:base,status:"checked",items:[open,hidden,closed]};
  add={base_digest:base,status:"reviewable",record_id:newID,created_at:iso(now-1000),valid_until:iso(now+299000),review_digest:proof,candidate:{id:newID,text,created_at:iso(now-1000),due_at:utc,state:"open",displayable:true,can_complete:true}};
  complete={base_digest:base,status:"reviewable",record:open,reviewed_at:iso(now-1000),valid_until:iso(now+299000),review_digest:proof};
  vi.mocked(desktop.listPersonalTodosNative).mockImplementation(async()=>list);vi.mocked(desktop.previewPersonalTodoAddNative).mockImplementation(async()=>add);
  vi.mocked(desktop.confirmPersonalTodoAddNative).mockImplementation(async()=>added());vi.mocked(desktop.previewPersonalTodoCompleteNative).mockImplementation(async()=>complete);vi.mocked(desktop.confirmPersonalTodoCompleteNative).mockImplementation(async()=>completed());
  vi.mocked(desktop.readPersonalTodoStatusNative).mockImplementation(async id=>({record_id:id,status:"not_found",base_digest:base}));
});
async function read(){fireEvent.click(btn("读取本机待办"));await screen.findByLabelText("待办内容");}
function fill(){input("待办内容",text);input("截止时间（可选，带时区）",due);}
async function prep(){fireEvent.click(btn("预览新增待办"));await screen.findByText("请核对新增待办");}
describe("手工本机待办",()=>{
  it("明确读取→手填文本和时区→预览固定ID→确认原候选；已完成同文本不阻止新增",async()=>{
    const {container}=render(<NativeTodoPanel/>);expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();await read();
    expect(container.querySelector("details")?.open).toBe(false);expect(screen.queryByRole("button",{name:"预览完成待办："+closedID})).toBeNull();
    fill();expect(desktop.previewPersonalTodoAddNative).not.toHaveBeenCalled();await prep();expect(desktop.previewPersonalTodoAddNative).toHaveBeenCalledWith({base_digest:base,text,due_at:utc});
    expect(screen.getByText(/你填写的带时区截止/)).toHaveTextContent(due);expect(desktop.confirmPersonalTodoAddNative).not.toHaveBeenCalled();
    fireEvent.click(btn("确认新增待办"));await screen.findByText("本机待办已新增");
    expect(desktop.confirmPersonalTodoAddNative).toHaveBeenCalledWith({base_digest:base,text,due_at:utc,record_id:newID,created_at:add.created_at,valid_until:add.valid_until,review_digest:proof});
    expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();expect(screen.queryByRole("button",{name:"确认新增待办"})).toBeNull();
  });
  it("missing列表明确可新增无截止，不能伪装为空已核对文件",async()=>{
    list={status:"missing",base_digest:base,items:[]};delete add.candidate!.due_at;
    render(<NativeTodoPanel/>);await read();expect(screen.getByText(/待办清单尚未创建/)).toBeVisible();
    input("待办内容",text);await prep();expect(desktop.previewPersonalTodoAddNative).toHaveBeenCalledWith({base_digest:base,text});fireEvent.click(btn("确认新增待办"));await screen.findByText("本机待办已新增");
  });
  it.each(["2027-02-03T09:00","2027-02-30T09:00+08:00","2027-01-03T24:15Z","2027-01-03T09:00+25:00","2027-01-03T09:00-00:00","0001-01-01T00:00:00Z"])("拒绝非法或未明确时区：%s",async value=>{
    render(<NativeTodoPanel/>);await read();input("待办内容",text);input("截止时间（可选，带时区）",value);expect(btn("预览新增待办")).toBeDisabled();expect(desktop.previewPersonalTodoAddNative).not.toHaveBeenCalled();
  });
  it("拒绝空白与超1024字节正文",async()=>{
    render(<NativeTodoPanel/>);await read();input("待办内容"," "+text);expect(btn("预览新增待办")).toBeDisabled();
    input("待办内容","报".repeat(342));expect(btn("预览新增待办")).toBeDisabled();expect(desktop.previewPersonalTodoAddNative).not.toHaveBeenCalled();
  });
  it("已有同一未完成待办可核对原记录，不新增或续期",async()=>{
    const original={...open,text,due_at:utc};list.items=[original,closed];add={base_digest:base,status:"existing",record_id:openID,existing:original};
    render(<NativeTodoPanel/>);await read();fill();fireEvent.click(btn("预览新增待办"));await screen.findByText("已有相同未完成待办");
    expect(screen.queryByRole("button",{name:"确认新增待办"})).toBeNull();expect(desktop.confirmPersonalTodoAddNative).not.toHaveBeenCalled();
  });
  it.each(["wrong base","wrong ID","wrong text","wrong due","wrong proof","expired"])("错误新增候选 %s 不确认",async key=>{
    if(key==="wrong base")add.base_digest=sha("d");if(key==="wrong ID")add.record_id=openID;if(key==="wrong text")add.candidate!.text="其他";if(key==="wrong due")add.candidate!.due_at=due.replace("09:00","10:00");
    if(key==="wrong proof")add.review_digest=base;if(key==="expired")add.valid_until=iso(now-1);
    render(<NativeTodoPanel/>);await read();fill();fireEvent.click(btn("预览新增待办"));expect(await screen.findByRole("alert")).toHaveTextContent("预览无法核对");expect(desktop.confirmPersonalTodoAddNative).not.toHaveBeenCalled();
  });
  it("原active按ID完成，保留原ID/文字/创建/截止及真实ClosedAt",async()=>{
    render(<NativeTodoPanel/>);await read();fireEvent.click(completeBtn(openID));await screen.findByText("请核对这条原待办");
    expect(desktop.previewPersonalTodoCompleteNative).toHaveBeenCalledWith({base_digest:base,record_id:openID});expect(desktop.confirmPersonalTodoCompleteNative).not.toHaveBeenCalled();
    fireEvent.click(btn("确认标记完成"));await screen.findByText("原待办已标记完成");expect(desktop.confirmPersonalTodoCompleteNative).toHaveBeenCalledWith({base_digest:base,record_id:openID,reviewed_at:complete.reviewed_at,valid_until:complete.valid_until,review_digest:proof});
    expect(within(screen.getByLabelText("本机待办成功回执")).getByText(/实际完成标记时间/)).toBeVisible();expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();
  });
  it("不安全的旧原文不显示但可明确按原编号完成",async()=>{
    complete={...complete,record:hidden};render(<NativeTodoPanel/>);await read();fireEvent.click(completeBtn(hiddenID));await screen.findByText("请核对这条原待办");
    expect(screen.getAllByText(/原文不能安全展示/).length).toBeGreaterThan(0);fireEvent.click(btn("确认标记完成"));await screen.findByText("原待办已标记完成");
    expect(desktop.confirmPersonalTodoCompleteNative).toHaveBeenCalledWith(expect.objectContaining({record_id:hiddenID}));
  });
  it("未来创建时间的遗留待办不能提前标为完成",async()=>{
    list.items=[{...open,created_at:iso(now+3600000),can_complete:false}];render(<NativeTodoPanel/>);await read();expect(completeBtn(openID)).toBeDisabled();expect(desktop.previewPersonalTodoCompleteNative).not.toHaveBeenCalled();
  });
  it("错误完成回执改变原文/截止无法视为完成，旧base失效，只留原号",async()=>{
    vi.mocked(desktop.confirmPersonalTodoCompleteNative).mockResolvedValueOnce({...completed(),record:{...completed().record!,due_at:due}});
    render(<NativeTodoPanel/>);await read();fireEvent.click(completeBtn(openID));await screen.findByText("请核对这条原待办");fireEvent.click(btn("确认标记完成"));
    expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(screen.getByLabelText("原待办编号（只读核对）")).toHaveValue(openID);
    expect(screen.queryByRole("button",{name:"确认标记完成"})).toBeNull();expect(screen.queryByLabelText("待办内容")).toBeNull();expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();
  });
  it("新增未知保留预分配原ID，手工cold明确不存在但不重建",async()=>{
    vi.mocked(desktop.confirmPersonalTodoAddNative).mockResolvedValueOnce({action:"add",record_id:newID,base_digest:base,review_digest:proof,status:"unconfirmed"});
    render(<NativeTodoPanel/>);await read();fill();await prep();fireEvent.click(btn("确认新增待办"));expect(await screen.findByRole("alert")).toHaveTextContent("尚未确认");
    expect(screen.getByLabelText("原待办编号（只读核对）")).toHaveValue(newID);expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();
    fireEvent.click(btn("只读核对原待办"));await screen.findByText(/本次未找到原编号/);expect(desktop.readPersonalTodoStatusNative).toHaveBeenCalledWith(newID);expect(desktop.confirmPersonalTodoAddNative).toHaveBeenCalledTimes(1);
  });
  it("重开后可手输原编号只读，错原号回执不能视作当前状态",async()=>{
    render(<NativeTodoPanel/>);input("原待办编号（只读核对）",openID);expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();
    vi.mocked(desktop.readPersonalTodoStatusNative).mockResolvedValueOnce({record_id:closedID,status:"found",base_digest:base,record:closed});
    fireEvent.click(btn("只读核对原待办"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");
    vi.mocked(desktop.readPersonalTodoStatusNative).mockResolvedValueOnce({record_id:openID,status:"found",base_digest:base,record:open});fireEvent.click(btn("只读核对原待办"));
    const detail=await screen.findByLabelText("原待办只读状态");expect(within(detail).getByText(/不单独证明先前/)).toBeVisible();expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();
  });
  it("更改正文取消候选；旧实例迟到预览不能进入新范围",async()=>{
    const v=render(<NativeTodoPanel/>);await read();fill();await prep();input("待办内容","其他");expect(screen.queryByRole("button",{name:"确认新增待办"})).toBeNull();let done!:(p:NativeTodoAddPreview)=>void;
    vi.mocked(desktop.previewPersonalTodoAddNative).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));fireEvent.click(btn("预览新增待办"));v.unmount();render(<NativeTodoPanel/>);
    await act(async()=>done(add));expect(screen.queryByRole("button",{name:"确认新增待办"})).toBeNull();expect(desktop.confirmPersonalTodoAddNative).not.toHaveBeenCalled();
  });
});

describe("待办应用会话未知回执账本",()=>{
  const pendingLabel=(id:string)=>"选择待核对原待办编号："+id;
  it("新增unknown跨重挂仍找回原号；禁止另一新增，not_found也不能解除，精确found才结算",async()=>{
    const attempts=new Map<string,NativeTodoAttempt>();vi.mocked(desktop.confirmPersonalTodoAddNative).mockResolvedValueOnce({action:"add",record_id:newID,base_digest:base,review_digest:proof,status:"unconfirmed"});
    const first=render(<NativeTodoPanel todoAttempts={attempts}/>);await read();fill();await prep();fireEvent.click(btn("确认新增待办"));await screen.findByRole("alert");expect(screen.getByLabelText("原待办编号（只读核对）")).toHaveValue(newID);first.unmount();
    render(<NativeTodoPanel todoAttempts={attempts}/>);await read();fill();expect(btn("预览新增待办")).toBeDisabled();expect(btn(pendingLabel(newID))).toBeEnabled();fireEvent.click(btn(pendingLabel(newID)));expect(screen.getByLabelText("原待办编号（只读核对）")).toHaveValue(newID);expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();
    fireEvent.click(btn("只读核对原待办"));await screen.findByText(/本次未找到原编号/);expect(attempts.get(newID)?.state).toBe("pending");vi.mocked(desktop.readPersonalTodoStatusNative).mockResolvedValueOnce({record_id:newID,status:"found",base_digest:newBase,record:add.candidate});fireEvent.click(btn("只读核对原待办"));await screen.findByLabelText("原待办只读状态");expect(attempts.get(newID)?.state).toBe("closed");expect(desktop.confirmPersonalTodoAddNative).toHaveBeenCalledTimes(1);
  });
  it("完成unknown跨重挂原open不结算，禁同原完成及登记新提醒",async()=>{
    const attempts=new Map<string,NativeTodoAttempt>();vi.mocked(desktop.nativePersonalTodoReminderAvailable).mockReturnValue(true);vi.mocked(desktop.confirmPersonalTodoCompleteNative).mockRejectedValueOnce(Error());
    const first=render(<NativeTodoPanel todoAttempts={attempts}/>);await read();fireEvent.click(completeBtn(openID));await screen.findByText("请核对这条原待办");fireEvent.click(btn("确认标记完成"));await screen.findByRole("alert");first.unmount();
    render(<NativeTodoPanel todoAttempts={attempts}/>);await read();expect(completeBtn(openID)).toBeDisabled();expect(btn("设置逾期本机提醒："+openID)).toBeDisabled();expect(completeBtn(hiddenID)).toBeEnabled();
    fireEvent.click(btn(pendingLabel(openID)));vi.mocked(desktop.readPersonalTodoStatusNative).mockResolvedValueOnce({record_id:openID,status:"found",base_digest:base,record:open});fireEvent.click(btn("只读核对原待办"));await screen.findByLabelText("原待办只读状态");expect(attempts.get(openID)?.state).toBe("pending");expect(desktop.confirmPersonalTodoCompleteNative).toHaveBeenCalledTimes(1);
  });
  it("同ID但due只差1ns的已完成回执不解除pending",async()=>{
    open.due_at="2027-02-03T01:00:00.000000001Z";complete.record=open;const attempts=new Map<string,NativeTodoAttempt>();vi.mocked(desktop.confirmPersonalTodoCompleteNative).mockRejectedValueOnce(Error());
    render(<NativeTodoPanel todoAttempts={attempts}/>);await read();fireEvent.click(completeBtn(openID));await screen.findByText("请核对这条原待办");fireEvent.click(btn("确认标记完成"));await screen.findByRole("alert");
    vi.mocked(desktop.readPersonalTodoStatusNative).mockResolvedValueOnce({record_id:openID,status:"found",base_digest:newBase,record:{...completed().record!,due_at:"2027-02-03T09:00:00.000000002+08:00"}});
    fireEvent.click(btn("只读核对原待办"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原待办编号");expect(attempts.get(openID)?.state).toBe("pending");
    vi.mocked(desktop.readPersonalTodoStatusNative).mockResolvedValueOnce({record_id:openID,status:"found",base_digest:newBase,record:{...completed().record!,due_at:"2027-02-03T09:00:00.000000001+08:00"}});fireEvent.click(btn("只读核对原待办"));await screen.findByLabelText("原待办只读状态");expect(attempts.get(openID)?.state).toBe("closed");
  });
  it("legacy opaque的完整身份摘要漂移不结算，匹配原摘要且closed才结算",async()=>{
    Object.assign(hidden,{identity_digest:sha("e")});complete={...complete,record:hidden};const attempts=new Map<string,NativeTodoAttempt>();vi.mocked(desktop.confirmPersonalTodoCompleteNative).mockRejectedValueOnce(Error());
    render(<NativeTodoPanel todoAttempts={attempts}/>);await read();fireEvent.click(completeBtn(hiddenID));await screen.findByText("请核对这条原待办");fireEvent.click(btn("确认标记完成"));await screen.findByRole("alert");
    vi.mocked(desktop.readPersonalTodoStatusNative).mockResolvedValueOnce({record_id:hiddenID,status:"found",base_digest:newBase,record:Object.assign({...completed().record!},{identity_digest:sha("f")})});fireEvent.click(btn("只读核对原待办"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原待办编号");expect(attempts.get(hiddenID)?.state).toBe("pending");
    vi.mocked(desktop.readPersonalTodoStatusNative).mockResolvedValueOnce({record_id:hiddenID,status:"found",base_digest:newBase,record:completed().record});fireEvent.click(btn("只读核对原待办"));await screen.findByLabelText("原待办只读状态");expect(attempts.get(hiddenID)?.state).toBe("closed");expect(attempts.get(hiddenID)?.identity.text).toBeUndefined();
  });

  it("old opaque无完整摘要的unknown，即使closed冷读也仅显示状态、不结算",async()=>{
    complete={...complete,record:hidden};const attempts=new Map<string,NativeTodoAttempt>();vi.mocked(desktop.confirmPersonalTodoCompleteNative).mockRejectedValueOnce(Error());
    render(<NativeTodoPanel todoAttempts={attempts}/>);await read();fireEvent.click(completeBtn(hiddenID));await screen.findByText("请核对这条原待办");fireEvent.click(btn("确认标记完成"));await screen.findByRole("alert");
    vi.mocked(desktop.readPersonalTodoStatusNative).mockResolvedValueOnce({record_id:hiddenID,status:"found",base_digest:newBase,record:completed().record});fireEvent.click(btn("只读核对原待办"));await screen.findByText(/旧记录缺少完整身份摘要/);expect(attempts.get(hiddenID)?.state).toBe("pending");expect(desktop.confirmPersonalTodoCompleteNative).toHaveBeenCalledTimes(1);
  });
  it("有摘要的可展示原候选，响应摘要缺失或改变均不能认领",async()=>{
    Object.assign(open,{identity_digest:sha("e")});complete={...complete,record:open};const attempts=new Map<string,NativeTodoAttempt>();vi.mocked(desktop.confirmPersonalTodoCompleteNative).mockRejectedValueOnce(Error());
    render(<NativeTodoPanel todoAttempts={attempts}/>);await read();fireEvent.click(completeBtn(openID));await screen.findByText("请核对这条原待办");fireEvent.click(btn("确认标记完成"));await screen.findByRole("alert");
    const stripped={...completed().record!};delete stripped.identity_digest;
    vi.mocked(desktop.readPersonalTodoStatusNative).mockResolvedValueOnce({record_id:openID,status:"found",base_digest:newBase,record:stripped});fireEvent.click(btn("只读核对原待办"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原待办编号");expect(attempts.get(openID)?.state).toBe("pending");
  });
  it("1024项会话账本不淘汰未知，24条分页并保留明确只读",async()=>{
    const attempts=new Map<string,NativeTodoAttempt>(Array.from({length:1024},(_,i)=>{const original="item_"+(i+10)+"_"+"x".repeat(22);return [original,{action:"complete",state:"pending",identity:{...open,id:original}}];}));
    render(<NativeTodoPanel todoAttempts={attempts}/>);await read();fill();expect(btn("预览新增待办")).toBeDisabled();expect(completeBtn(openID)).toBeDisabled();expect(screen.getAllByRole("button",{name:/选择待核对原待办编号：/})).toHaveLength(24);fireEvent.click(btn("下一页待核对待办"));const original="item_34_"+"x".repeat(22);expect(btn(pendingLabel(original))).toBeEnabled();fireEvent.click(btn(pendingLabel(original)));expect(screen.getByLabelText("原待办编号（只读核对）")).toHaveValue(original);expect(attempts.size).toBe(1024);expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();
  });
  it("五分钟proof精确到纳秒，不能把偏移1ns的确认窗口视为有效",async()=>{
    add.valid_until=add.valid_until!.replace(/(\d{3})Z$/,"$1001Z");render(<NativeTodoPanel/>);await read();fill();fireEvent.click(btn("预览新增待办"));expect(await screen.findByRole("alert")).toHaveTextContent("预览无法核对");expect(desktop.confirmPersonalTodoAddNative).not.toHaveBeenCalled();
  });
});

describe("成功回执派生本机待办快照",()=>{
  it("精确applied新增后直接可用新行，并以新base预览后续完成，不重复读取",async()=>{
    open.due_at="2027-02-03T00:00:00Z";render(<NativeTodoPanel/>);await read();fill();await prep();fireEvent.click(btn("确认新增待办"));await screen.findByText("本机待办已新增");
    expect(completeBtn(newID)).toBeEnabled();expect(completeBtn(openID)).toBeEnabled();expect(completeBtn(hiddenID)).toBeEnabled();expect(screen.getAllByRole("button",{name:/预览完成待办：/}).map(b=>b.getAttribute("aria-label"))).toEqual(["预览完成待办："+openID,"预览完成待办："+newID,"预览完成待办："+hiddenID]);expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);
    vi.mocked(desktop.previewPersonalTodoCompleteNative).mockResolvedValueOnce({base_digest:newBase,status:"reviewable",record:add.candidate!,reviewed_at:iso(now-500),valid_until:iso(now-500+300000),review_digest:sha("d")});
    fireEvent.click(completeBtn(newID));await screen.findByText("请核对这条原待办");expect(desktop.previewPersonalTodoCompleteNative).toHaveBeenCalledWith({base_digest:newBase,record_id:newID});expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();
  });
  it("新回执快照非实时；下一次新base预览若拒绝则清除旧快照，不误写或自动读",async()=>{
    render(<NativeTodoPanel/>);await read();fill();await prep();fireEvent.click(btn("确认新增待办"));await screen.findByText("本机待办已新增");
    expect(screen.getByText("依上次完整读取与本次成功回执显示的本机快照，并非实时；可手动重新读取。")).toBeVisible();
    vi.mocked(desktop.previewPersonalTodoCompleteNative).mockRejectedValueOnce(Error());fireEvent.click(completeBtn(newID));expect(await screen.findByRole("alert")).toHaveTextContent("预览无法核对");
    expect(desktop.previewPersonalTodoCompleteNative).toHaveBeenCalledWith({base_digest:newBase,record_id:newID});expect(screen.queryByRole("button",{name:"预览完成待办："+newID})).toBeNull();expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalTodoCompleteNative).not.toHaveBeenCalled();
  });
  it("旧行原先观察为不可完成，不因回执合并时钟推进而推断新权限",async()=>{
    open.created_at=iso(now+1000);open.can_complete=false;render(<NativeTodoPanel/>);await read();expect(completeBtn(openID)).toBeDisabled();fill();await prep();
    const clock=vi.spyOn(Date,"now").mockReturnValue(now+2000);try{fireEvent.click(btn("确认新增待办"));await screen.findByText("本机待办已新增");expect(completeBtn(openID)).toBeDisabled();expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);}finally{clock.mockRestore();}
  });
  it("成功回执但旧完整清单无法安全派生时保留成功状态、不给旧版本继续操作",async()=>{
    const rows=Array.from({length:256},(_,i)=>({...open,id:"item_"+(i+10)+"_"+"x".repeat(22)}));list={base_digest:base,status:"checked",items:rows};
    render(<NativeTodoPanel/>);await read();fill();await prep();fireEvent.click(btn("确认新增待办"));await screen.findByText("本机待办已新增");
    expect(screen.getByText(/未能安全形成完整清单/)).toBeVisible();expect(screen.queryByLabelText("待办内容")).toBeNull();expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);
  });
  it("精确完成回执局部移至已完成历史，保留其他行；新base下一次新增预览，不自动读",async()=>{
    render(<NativeTodoPanel/>);await read();fireEvent.click(completeBtn(openID));await screen.findByText("请核对这条原待办");fireEvent.click(btn("确认标记完成"));await screen.findByText("原待办已标记完成");
    expect(screen.queryByRole("button",{name:"预览完成待办："+openID})).toBeNull();expect(completeBtn(hiddenID)).toBeEnabled();expect(screen.getByText("已完成历史（2）")).toBeVisible();
    expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);fill();vi.mocked(desktop.previewPersonalTodoAddNative).mockResolvedValueOnce({...add,base_digest:newBase});fireEvent.click(btn("预览新增待办"));await screen.findByText("请核对新增待办");
    expect(desktop.previewPersonalTodoAddNative).toHaveBeenCalledWith({base_digest:newBase,text,due_at:utc});expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);
  });
});

describe("精确待办应用回执通知当前父摘要",()=>{
  it("新增从preview到实际成功才通知一次；普通读取/原冷读均不通知",async()=>{
    const onApplied=vi.fn();render(<NativeTodoPanel onApplied={onApplied}/>);await read();fill();await prep();expect(onApplied).not.toHaveBeenCalled();fireEvent.click(btn("确认新增待办"));await screen.findByText("本机待办已新增");expect(onApplied).toHaveBeenCalledTimes(1);
    fireEvent.click(btn("只读核对原待办"));await screen.findByText(/本次未找到原编号/);expect(onApplied).toHaveBeenCalledTimes(1);expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);
  });
  it("精确完成回执一次通知，即使旧opaque缺摘要不能局部派生完整清单",async()=>{
    complete={...complete,record:hidden};const onApplied=vi.fn();render(<NativeTodoPanel onApplied={onApplied}/>);await read();fireEvent.click(completeBtn(hiddenID));await screen.findByText("请核对这条原待办");expect(onApplied).not.toHaveBeenCalled();fireEvent.click(btn("确认标记完成"));await screen.findByText("原待办已标记完成");expect(onApplied).toHaveBeenCalledTimes(1);expect(screen.getByText(/未能安全形成完整清单/)).toBeVisible();
  });

  it.each(["unknown","malformed"] as const)("非精确回执 %s 不通知",async mode=>{
    const onApplied=vi.fn();vi.mocked(desktop.confirmPersonalTodoAddNative).mockResolvedValueOnce(mode==="unknown"?{action:"add",record_id:newID,base_digest:base,review_digest:proof,status:"unconfirmed"}:{...added(),record_id:openID});
    render(<NativeTodoPanel onApplied={onApplied}/>);await read();fill();await prep();fireEvent.click(btn("确认新增待办"));await screen.findByRole("alert");expect(onApplied).not.toHaveBeenCalled();expect(desktop.confirmPersonalTodoAddNative).toHaveBeenCalledTimes(1);
  });
  it("已有相同记录仅展示，无成功写入通知",async()=>{
    const onApplied=vi.fn(),original={...open,text,due_at:utc};list.items=[original,closed];add={base_digest:base,status:"existing",record_id:openID,existing:original};
    render(<NativeTodoPanel onApplied={onApplied}/>);await read();fill();fireEvent.click(btn("预览新增待办"));await screen.findByText("已有相同未完成待办");expect(onApplied).not.toHaveBeenCalled();expect(desktop.confirmPersonalTodoAddNative).not.toHaveBeenCalled();
  });
  it("旧页面卸载后迟到的已应用回执不通知新页面，原账本仍待核对",async()=>{
    let done!:(r:NativeTodoChangeReceipt)=>void;vi.mocked(desktop.confirmPersonalTodoAddNative).mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));const attempts=new Map<string,NativeTodoAttempt>(),old=vi.fn(),next=vi.fn();
    const first=render(<NativeTodoPanel todoAttempts={attempts} onApplied={old}/>);await read();fill();await prep();fireEvent.click(btn("确认新增待办"));first.unmount();render(<NativeTodoPanel todoAttempts={attempts} onApplied={next}/>);await act(async()=>done(added()));expect(old).not.toHaveBeenCalled();expect(next).not.toHaveBeenCalled();expect(attempts.get(newID)?.state).toBe("pending");
  });
  it("通知抛错不改变成功收据及已结算账本，后续新行仍可操作",async()=>{
    const attempts=new Map<string,NativeTodoAttempt>(),onApplied=vi.fn(()=>{throw Error("fixture summary");});
    render(<NativeTodoPanel todoAttempts={attempts} onApplied={onApplied}/>);await read();fill();await prep();fireEvent.click(btn("确认新增待办"));await screen.findByText("本机待办已新增");expect(onApplied).toHaveBeenCalledTimes(1);expect(attempts.get(newID)?.state).toBe("closed");expect(screen.queryByRole("alert")).toBeNull();expect(completeBtn(newID)).toBeEnabled();
  });
});

describe("明确把已核对待办内容交给普通个人对话草稿",()=>{
  const offerBtn=(id:string)=>btn("请助手帮我拆解："+id);
  const queryOffer=(id:string)=>screen.queryByRole("button",{name:"请助手帮我拆解："+id});
  beforeEach(()=>{
    vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(true);
    vi.mocked(desktop.nativePersonalChatAvailable).mockReturnValue(true);
  });
  function noMutationOrRead(){
    expect(desktop.previewPersonalTodoAddNative).not.toHaveBeenCalled();
    expect(desktop.confirmPersonalTodoAddNative).not.toHaveBeenCalled();
    expect(desktop.previewPersonalTodoCompleteNative).not.toHaveBeenCalled();
    expect(desktop.confirmPersonalTodoCompleteNative).not.toHaveBeenCalled();
    expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();
  }
  it("仅在明确读取并点击选定原行后交草稿，精确可见标题和截止之外的字段不传",async()=>{
    open.text='联系 "旧书" 店';
    open.due_at="2031-02-03T09:00:00.123456789+08:00";
    open.identity_digest=sha("e");
    const sibling={...open,id:newID,text:"不要带入的其他待办"};
    list.items=[open,sibling,hidden,closed];
    const offer=vi.fn((_question:string)=>true);
    render(<NativeTodoPanel onOfferTodoChatDraft={offer}/>);
    expect(queryOffer(openID)).toBeNull();expect(offer).not.toHaveBeenCalled();expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();
    await read();expect(offer).not.toHaveBeenCalled();
    expect(queryOffer(hiddenID)).toBeNull();expect(queryOffer(closedID)).toBeNull();
    fireEvent.click(offerBtn(openID));expect(offer).toHaveBeenCalledTimes(1);
    const question=offer.mock.calls[0][0];
    expect(question).toContain(JSON.stringify(open.text));expect(question).toContain(open.due_at);
    for(const other of [open.id,open.created_at,open.identity_digest,sibling.id,sibling.text,closed.text,base])expect(question).not.toContain(other!);
    expect(offer.mock.calls[0]).toHaveLength(1);
    expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);noMutationOrRead();
  });
  it("无截止仍只交原可见标题，未来和旧不透明项不提供动作",async()=>{
    delete open.due_at;
    const future={...open,id:newID,created_at:iso(now+3600000),can_complete:false,text:"未来记录"};
    list.items=[open,future,hidden,closed];
    const offer=vi.fn((_question:string)=>true);render(<NativeTodoPanel onOfferTodoChatDraft={offer}/>);await read();
    expect(queryOffer(newID)).toBeNull();expect(queryOffer(hiddenID)).toBeNull();
    fireEvent.click(offerBtn(openID));const question=offer.mock.calls[0][0];
    expect(question).toContain(JSON.stringify(open.text));expect(question).not.toContain("未来记录");expect(question).not.toContain(open.created_at);
    noMutationOrRead();
  });
  it.each(["todo","chat","parent"] as const)("缺少 %s 真能力或父回调，不展示草稿入口",async missing=>{
    if(missing==="todo")vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(false);
    if(missing==="chat")vi.mocked(desktop.nativePersonalChatAvailable).mockReturnValue(false);
    const offer=vi.fn((_question:string)=>true);render(<NativeTodoPanel onOfferTodoChatDraft={missing==="parent"?undefined:offer}/>);await read();
    expect(queryOffer(openID)).toBeNull();expect(offer).not.toHaveBeenCalled();noMutationOrRead();
  });
  it.each(["pending","drift","completed"] as const)("旧原行 %s 不传草稿，独立可见行仍可准备",async variant=>{
    const other={...open,id:newID,text:"另一独立可见行"};
    list.items=[open,other];
    const attempts=new Map<string,NativeTodoAttempt>([[openID,{state:variant==="pending"?"pending":"closed",action:variant==="completed"?"complete":"add",identity:{...open,text:variant==="drift"?"旧原题":open.text}}]]);
    const offer=vi.fn((_question:string)=>true);render(<NativeTodoPanel todoAttempts={attempts} onOfferTodoChatDraft={offer}/>);await read();
    expect(queryOffer(openID)).toBeNull();expect(offerBtn(newID)).toBeEnabled();fireEvent.click(offerBtn(newID));expect(offer).toHaveBeenCalledTimes(1);noMutationOrRead();
  });
  it("父忙只禁草稿动作，不改待办；解除后仍需重新明确点击",async()=>{
    const offer=vi.fn((_question:string)=>true),v=render(<NativeTodoPanel draftBlocked onOfferTodoChatDraft={offer}/>);await read();
    expect(offerBtn(openID)).toBeDisabled();fireEvent.click(offerBtn(openID));expect(offer).not.toHaveBeenCalled();
    expect(completeBtn(openID)).toBeEnabled();v.rerender(<NativeTodoPanel onOfferTodoChatDraft={offer}/>);expect(offerBtn(openID)).toBeEnabled();expect(offer).not.toHaveBeenCalled();
    fireEvent.click(offerBtn(openID));expect(offer).toHaveBeenCalledTimes(1);noMutationOrRead();
  });
  it("已有待办变更预览期间不准备；取消后不排队，刷新时旧原行消失",async()=>{
    const offer=vi.fn((_question:string)=>true),busy=vi.fn();render(<NativeTodoPanel onOfferTodoChatDraft={offer} onReminderLocatorBusyChange={busy}/>);await read();
    fireEvent.click(completeBtn(openID));await screen.findByText("请核对这条原待办");
    expect(offerBtn(openID)).toBeDisabled();fireEvent.click(offerBtn(openID));expect(offer).not.toHaveBeenCalled();
    fireEvent.click(btn("取消本次待办预览"));expect(offerBtn(openID)).toBeEnabled();expect(offer).not.toHaveBeenCalled();
    let done!:(v:NativeTodoList)=>void;vi.mocked(desktop.listPersonalTodosNative).mockImplementationOnce(()=>new Promise(r=>{done=r;}));
    fireEvent.click(btn("重新读取本机待办"));expect(queryOffer(openID)).toBeNull();expect(busy).toHaveBeenLastCalledWith(true);
    await act(async()=>done({status:"checked",base_digest:newBase,items:[closed]}));expect(queryOffer(openID)).toBeNull();expect(offer).not.toHaveBeenCalled();expect(busy).toHaveBeenLastCalledWith(false);
    expect(desktop.confirmPersonalTodoCompleteNative).not.toHaveBeenCalled();expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();
  });
});

describe("明确采用原对话一行作为本机待办草稿",()=>{
  const title="联系二手书店",prop={serial:1,title};
  const offer=()=>screen.getByRole("region",{name:"对话待办草稿"});
  const absent=()=>screen.queryByRole("region",{name:"对话待办草稿"});
  const adopt=()=>within(offer()).getByRole("button",{name:"采用为待办标题"});
  const replace=()=>within(offer()).getByRole("button",{name:"替换当前待办草稿"});
  const keep=()=>within(offer()).getByRole("button",{name:"保留当前待办草稿"});
  beforeEach(()=>{
    vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(true);
    vi.mocked(desktop.nativePersonalChatAvailable).mockReturnValue(true);
  });
  function noWrite(){
    expect(desktop.confirmPersonalTodoAddNative).not.toHaveBeenCalled();
    expect(desktop.previewPersonalTodoCompleteNative).not.toHaveBeenCalled();
    expect(desktop.confirmPersonalTodoCompleteNative).not.toHaveBeenCalled();
    expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();
  }
  it("未读列表先明确采用，草稿可见且绝不自动读取/预览/新增；手动读取后才编辑",async()=>{
    const consume=vi.fn((_serial:number)=>true);render(<NativeTodoPanel chatTodoDraftProposal={prop} onChatTodoDraftConsumed={consume}/>);
    expect(offer()).toHaveTextContent(title);expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();expect(consume).not.toHaveBeenCalled();
    fireEvent.click(adopt());expect(consume).toHaveBeenCalledWith(1);expect(absent()).toBeNull();
    expect(screen.getByText(/当前待办草稿：联系二手书店/)).toBeVisible();expect(screen.queryByLabelText("待办内容")).toBeNull();
    expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();expect(desktop.previewPersonalTodoAddNative).not.toHaveBeenCalled();noWrite();
    await read();expect(screen.getByLabelText("待办内容")).toHaveValue(title);expect(screen.getByLabelText("截止时间（可选，带时区）")).toHaveValue("");
    expect(desktop.previewPersonalTodoAddNative).not.toHaveBeenCalled();
    const edited=title+"，明天电话";input("待办内容",edited);add.candidate={...add.candidate!,text:edited,due_at:undefined};await prep();
    expect(desktop.previewPersonalTodoAddNative).toHaveBeenCalledWith({base_digest:base,text:edited});noWrite();
    fireEvent.click(btn("确认新增待办"));await screen.findByText("本机待办已新增");
    expect(desktop.confirmPersonalTodoAddNative).toHaveBeenCalledTimes(1);
    expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);
  });
  it.each(["保留","替换"] as const)("已有标题/日期/原待办预览：明确%s，不自动写",async action=>{
    const consume=vi.fn((_serial:number)=>true),v=render(<NativeTodoPanel onChatTodoDraftConsumed={consume}/>);await read();fill();await prep();
    v.rerender(<NativeTodoPanel chatTodoDraftProposal={prop} onChatTodoDraftConsumed={consume}/>);
    expect(offer()).toHaveTextContent("清空原截止时间");expect(screen.getByLabelText("待办内容")).toHaveValue(text);expect(screen.getByLabelText("截止时间（可选，带时区）")).toHaveValue(due);
    expect(btn("确认新增待办")).toBeEnabled();expect(consume).not.toHaveBeenCalled();fireEvent.click(action==="保留"?keep():replace());
    expect(consume).toHaveBeenCalledTimes(1);expect(absent()).toBeNull();
    if(action==="保留"){expect(screen.getByLabelText("待办内容")).toHaveValue(text);expect(screen.getByLabelText("截止时间（可选，带时区）")).toHaveValue(due);expect(btn("确认新增待办")).toBeEnabled();}
    else{expect(screen.getByLabelText("待办内容")).toHaveValue(title);expect(screen.getByLabelText("截止时间（可选，带时区）")).toHaveValue("");expect(screen.queryByRole("button",{name:"确认新增待办"})).toBeNull();}
    expect(desktop.previewPersonalTodoAddNative).toHaveBeenCalledTimes(1);expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);noWrite();
  });
  it("已确认原新增回执不被草稿采用抹掉，仍有原历史和清单",async()=>{
    const consume=vi.fn((_serial:number)=>true),v=render(<NativeTodoPanel onChatTodoDraftConsumed={consume}/>);await read();fill();await prep();fireEvent.click(btn("确认新增待办"));await screen.findByText("本机待办已新增");
    v.rerender(<NativeTodoPanel chatTodoDraftProposal={prop} onChatTodoDraftConsumed={consume}/>);fireEvent.click(adopt());
    expect(screen.getByLabelText("本机待办成功回执")).toBeVisible();expect(screen.getByRole("button",{name:"预览完成待办："+newID})).toBeVisible();
    expect(screen.getByLabelText("待办内容")).toHaveValue(title);expect(desktop.confirmPersonalTodoAddNative).toHaveBeenCalledTimes(1);
  });
  it("父拒绝陈旧原serial时不改输入，已消费原serial不复活",async()=>{
    const consume=vi.fn((_serial:number)=>false),v=render(<NativeTodoPanel onChatTodoDraftConsumed={consume}/>);await read();fill();
    v.rerender(<NativeTodoPanel chatTodoDraftProposal={prop} onChatTodoDraftConsumed={consume}/>);fireEvent.click(replace());
    expect(screen.getByLabelText("待办内容")).toHaveValue(text);expect(screen.getByLabelText("截止时间（可选，带时区）")).toHaveValue(due);expect(offer()).toBeVisible();
    consume.mockReturnValue(true);fireEvent.click(replace());expect(absent()).toBeNull();
    const newer={serial:2,title:"另一明确行"};v.rerender(<NativeTodoPanel chatTodoDraftProposal={newer} onChatTodoDraftConsumed={consume}/>);fireEvent.click(keep());expect(absent()).toBeNull();
    v.rerender(<NativeTodoPanel chatTodoDraftProposal={prop} onChatTodoDraftConsumed={consume}/>);expect(absent()).toBeNull();expect(screen.getByLabelText("待办内容")).toHaveValue(title);
    expect(desktop.previewPersonalTodoAddNative).not.toHaveBeenCalled();noWrite();
  });
  it.each(["pending","capacity","parent"] as const)("原%s锁保留；不采用，不排队",async kind=>{
    const attempts=new Map<string,NativeTodoAttempt>();
    if(kind==="pending")attempts.set(newID,{action:"add",state:"pending",identity:{...open,id:newID}});
    if(kind==="capacity")for(let n=0;n<1024;n++){const id="item_"+(n+1)+"_"+"j".repeat(22);attempts.set(id,{action:"complete",state:"closed",identity:{...open,id}});}
    const count=attempts.size,consume=vi.fn((_serial:number)=>true),v=render(<NativeTodoPanel todoAttempts={attempts} draftBlocked={kind==="parent"} chatTodoDraftProposal={prop} onChatTodoDraftConsumed={consume}/>);
    expect(adopt()).toBeDisabled();fireEvent.click(adopt());expect(consume).not.toHaveBeenCalled();expect(attempts.size).toBe(count);
    expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();expect(desktop.previewPersonalTodoAddNative).not.toHaveBeenCalled();noWrite();
    if(kind==="parent"){v.rerender(<NativeTodoPanel todoAttempts={attempts} chatTodoDraftProposal={prop} onChatTodoDraftConsumed={consume}/>);expect(adopt()).toBeEnabled();expect(consume).not.toHaveBeenCalled();}
  });
  it("手动清单读取在途不采用，结算仍不自动填",async()=>{
    let done!:(v:NativeTodoList)=>void;vi.mocked(desktop.listPersonalTodosNative).mockImplementationOnce(()=>new Promise(r=>{done=r;}));
    const consume=vi.fn((_serial:number)=>true);render(<NativeTodoPanel chatTodoDraftProposal={prop} onChatTodoDraftConsumed={consume}/>);
    fireEvent.click(btn("读取本机待办"));expect(adopt()).toBeDisabled();fireEvent.click(adopt());expect(consume).not.toHaveBeenCalled();
    await act(async()=>done(list));expect(adopt()).toBeEnabled();expect(screen.getByLabelText("待办内容")).toHaveValue("");expect(consume).not.toHaveBeenCalled();noWrite();
  });
  it.each(["control","unsafe multiline","invalid serial","extra field","missing native"] as const)("畸形原%s不展示或采用",kind=>{
    let input:unknown=prop;
    if(kind==="control")input={...prop,title:title+"\u202e"};
    if(kind==="unsafe multiline")input={...prop,title:title+"\n其他"};
    if(kind==="invalid serial")input={...prop,serial:0};
    if(kind==="extra field")input={...prop,reference:openID};
    if(kind==="missing native")vi.mocked(desktop.nativePersonalChatAvailable).mockReturnValue(false);
    const consume=vi.fn((_serial:number)=>true);render(<NativeTodoPanel chatTodoDraftProposal={input as typeof prop} onChatTodoDraftConsumed={consume}/>);
    expect(absent()).toBeNull();expect(consume).not.toHaveBeenCalled();expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();noWrite();
  });
});
