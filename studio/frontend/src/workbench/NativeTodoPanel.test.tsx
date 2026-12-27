import {beforeEach,describe,it,expect,vi} from "vitest";
import {act,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeTodoList,NativeTodoItem,NativeTodoAddPreview,NativeTodoCompletePreview,NativeTodoChangeReceipt} from "../desktop/types";
import NativeTodoPanel from "./NativeTodoPanel";
vi.mock("../desktop/client",()=>({desktop:{listPersonalTodosNative:vi.fn(),previewPersonalTodoAddNative:vi.fn(),confirmPersonalTodoAddNative:vi.fn(),previewPersonalTodoCompleteNative:vi.fn(),confirmPersonalTodoCompleteNative:vi.fn(),readPersonalTodoStatusNative:vi.fn()}}));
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
    expect(screen.getByText("实际完成标记时间")).toBeVisible();expect(desktop.listPersonalTodosNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalTodoStatusNative).not.toHaveBeenCalled();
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
