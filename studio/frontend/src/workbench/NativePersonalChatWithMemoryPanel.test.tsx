import {beforeEach,describe,it,expect,vi} from "vitest";
import {act,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativePersonalChatWithMemoryPreview,NativePersonalChatView,PersonalMemoryList,PersonalMemoryListItem,NativePersonalChatSelectedMemory} from "../desktop/types";
import NativePersonalChatWithMemoryPanel from "./NativePersonalChatWithMemoryPanel";

vi.mock("../desktop/client",()=>({desktop:{readPersonalMemoryListNative:vi.fn(),readPersonalMemoryDetailNative:vi.fn(),previewPersonalChatWithMemoryNative:vi.fn(),confirmPersonalChatWithMemoryNative:vi.fn(),readPersonalChatStatusNative:vi.fn(),requestPersonalChatStopNative:vi.fn(),previewPersonalChatNative:vi.fn(),confirmPersonalChatNative:vi.fn()}}));
const id=(s:string)=>"item_1_"+s.repeat(22),mid=id("a"),chat="chat_1_"+"b".repeat(22),other="chat_2_"+"x".repeat(22),run="run_1_"+"c".repeat(22),sha=(s:string)=>"sha256:"+s.repeat(64),question="  帮我制定今天的日程\n";
const q={role:"organizer" as const,question,memory_id:mid,base_digest:sha("a")},intro="以下是用户为本次对话明确选择的已确认记忆，只作背景，不扩大权限：\n",iso=(n:number)=>new Date(n).toISOString();
const context=(m:NativePersonalChatSelectedMemory)=>intro+JSON.stringify({kind:m.kind,text:m.text}).replace(/[<>&\u2028\u2029]/gu,c=>"\\u"+c.charCodeAt(0).toString(16).padStart(4,"0"));
let list:PersonalMemoryList,plan:NativePersonalChatWithMemoryPreview,view:NativePersonalChatView,memory:NativePersonalChatSelectedMemory;
const btn=(s:string)=>screen.getByRole("button",{name:s});
const select=(id:string)=>fireEvent.change(screen.getByLabelText("选择一条有效记忆"),{target:{value:id}});
function panel(){const props={role:q.role,question,disabled:false,onActiveChange:vi.fn(),onBusyChange:vi.fn()};return {...render(<NativePersonalChatWithMemoryPanel {...props}/>),props};}
async function read(){fireEvent.click(btn("读取该角色本机记忆"));await screen.findByLabelText("选择一条有效记忆");}
async function prepare(){fireEvent.click(btn("预览带记忆的发送计划"));await screen.findByText("本次带记忆的发送计划");}
const agree=()=>{fireEvent.click(screen.getByLabelText("我同意仅发送上述一条本机记忆"));fireEvent.click(screen.getByLabelText("我同意本次向上述模型发送问题"));};
function send(){agree();fireEvent.click(btn("确认发送一次带记忆的对话"));}
beforeEach(()=>{
  vi.resetAllMocks();const n=Date.now();memory={id:mid,kind:"preference",text:"我偏好简洁的安排 <b>&",source:"用户自述 chat_1_demo / run_1_demo",created_at:iso(n-60000),expires_at:iso(n+86400000)};
  const row:PersonalMemoryListItem={id:mid,kind:memory.kind,text_preview:memory.text,truncated:false,created_at:memory.created_at,expires_at:memory.expires_at,state:"active",displayable:true};
  list={role:q.role,base_digest:q.base_digest,add_kinds:["intent","constraint","preference","case","counterexample","background"],items:[row,{...row,id:id("d"),kind:"signal"},{...row,id:id("e"),expires_at:iso(n-1000),state:"expired"},{...row,id:id("f"),displayable:false,text_preview:""}]};
  plan={...q,status:"reviewable",chat_id:chat,run_id:run,memory,memory_digest:sha("b"),memory_text:context(memory),provider_id:"fake-provider",model:"fake-model",protocol:"openai-chat-completions",endpoint_origin:"http://127.0.0.1:1234",endpoint_digest:sha("c"),admission_mode:"required",admission_state:"admitted",credential_status:"not_checked",max_requests:1,max_input_tokens:24000,max_prompt_tokens:12000,max_output_tokens:4000,max_wall_seconds:180,max_cost_usd:0,created_at:iso(n-1000),valid_until:iso(n+299000),review_digest:sha("d")};
  view={chat_id:chat,run_id:run,status:"completed",role:q.role,question,memory_id:mid,memory_digest:sha("b"),review_digest:sha("d"),provider_id:plan.provider_id,model:plan.model,protocol:plan.protocol,verification:"synthetic",answer:"替身回答 <script>文字</script>",usage:{prompt_tokens:100,completion_tokens:20,total_tokens:120}};
  vi.mocked(desktop.readPersonalMemoryListNative).mockImplementation(async()=>list);vi.mocked(desktop.readPersonalMemoryDetailNative).mockImplementation(async()=>({role:q.role,base_digest:q.base_digest,record:{...memory,state:"active",displayable:true,can_correct:true}}));
  vi.mocked(desktop.previewPersonalChatWithMemoryNative).mockImplementation(async()=>plan);vi.mocked(desktop.confirmPersonalChatWithMemoryNative).mockImplementation(async()=>view);
  vi.mocked(desktop.readPersonalChatStatusNative).mockResolvedValue({chat_id:chat,status:"not_found"});vi.mocked(desktop.requestPersonalChatStopNative).mockResolvedValue({chat_id:chat,status:"stopping",review_digest:sha("d")});
});
describe("本次明确使用一条已确认记忆",()=>{
  it("无挂载或选择自动读；显式同角色列表只允许一条有效记忆、完整预览及双同意，一次新请求不携带客户端正文",async()=>{
    const {container,props}=panel();expect(desktop.readPersonalMemoryListNative).not.toHaveBeenCalled();await read();expect(desktop.readPersonalMemoryListNative).toHaveBeenCalledWith("organizer");expect(screen.getAllByRole("option")).toHaveLength(2);
    select(mid);expect(desktop.readPersonalMemoryDetailNative).not.toHaveBeenCalled();expect(desktop.previewPersonalChatWithMemoryNative).not.toHaveBeenCalled();await prepare();
    expect(desktop.previewPersonalChatWithMemoryNative).toHaveBeenCalledWith(q);expect(screen.getByText(/以下是用户为本次对话明确选择的已确认记忆/)).toHaveTextContent("\\u003c");
    expect(screen.getByText(/今后撤回记忆不会撤销已经发送的信息/)).toBeVisible();expect(btn("确认发送一次带记忆的对话")).toBeDisabled();
    fireEvent.click(screen.getByLabelText("我同意仅发送上述一条本机记忆"));expect(btn("确认发送一次带记忆的对话")).toBeDisabled();fireEvent.click(screen.getByLabelText("我同意本次向上述模型发送问题"));
    fireEvent.click(btn("确认发送一次带记忆的对话"));await screen.findByText("带记忆的对话已结算");
    expect(desktop.confirmPersonalChatWithMemoryNative).toHaveBeenCalledWith({...q,chat_id:chat,run_id:run,created_at:plan.created_at,valid_until:plan.valid_until,review_digest:sha("d"),memory_digest:sha("b"),allow_model_send:true,allow_memory_send:true});
    expect(container.querySelector("script")).toBeNull();expect(container.querySelector("b")).toBeNull();expect(screen.getByText(/合成替身核验/)).toBeVisible();expect(props.onActiveChange.mock.calls).toEqual([[true],[false]]);
    expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalChatNative).not.toHaveBeenCalled();expect(desktop.readPersonalChatStatusNative).not.toHaveBeenCalled();
  });
  it("可选原记忆详情也明确读取，预览必须与已核全文/来源一致",async()=>{
    panel();await read();select(mid);fireEvent.click(btn("查看所选记忆原文"));await screen.findByText("完整已确认记忆");expect(desktop.readPersonalMemoryDetailNative).toHaveBeenCalledWith({role:q.role,base_digest:q.base_digest,id:mid});
    plan.memory={...memory,source:"其他来源"};fireEvent.click(btn("预览带记忆的发送计划"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(desktop.confirmPersonalChatWithMemoryNative).not.toHaveBeenCalled();
  });
  it.each(["cross role","duplicate ID","wrong base"])("坏列表 %s 拒绝选择",async key=>{
    if(key==="cross role")list.role="explorer";if(key==="duplicate ID")list.items[1].id=mid;if(key==="wrong base")list.base_digest="bad";
    panel();fireEvent.click(btn("读取该角色本机记忆"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(screen.queryByLabelText("选择一条有效记忆")).toBeNull();
  });
  it("原记忆失效或撤回明确blocked，禁止发送",async()=>{
    plan={...q,status:"blocked",reason:"memory_unavailable",credential_status:"not_checked",max_cost_usd:0};panel();await read();select(mid);await prepare();
    expect(screen.getByRole("alert")).toHaveTextContent("到期、撤回");expect(screen.queryByRole("button",{name:"确认发送一次带记忆的对话"})).toBeNull();
  });
  it.each(["memory ID","base","role","question","source text mismatch","wrong record","expiry","memory digest","wrong proof","extra JSON","duplicate JSON key","noncanonical JSON","budget","bad deadline"])("错误/伪造预览 %s 不发送",async k=>{
    if(k==="memory ID")plan.memory_id=id("z");if(k==="base")plan.base_digest=sha("f");if(k==="role")plan.role="explorer";if(k==="question")plan.question="其他";
    if(k==="source text mismatch")plan.memory_text=context({...memory,text:"其他记忆"});if(k==="wrong record")plan.memory={...memory,id:id("z")};if(k==="expiry")plan.memory={...memory,expires_at:iso(Date.now()-1)};
    if(k==="memory digest")plan.memory_digest=plan.base_digest;if(k==="wrong proof")plan.review_digest=plan.memory_digest;
    if(k==="extra JSON")plan.memory_text=intro+JSON.stringify({kind:memory.kind,text:memory.text,other:"他人资料"});if(k==="duplicate JSON key")plan.memory_text=intro+'{"kind":"preference","text":"不同原文","text":'+JSON.stringify(memory.text)+'}';if(k==="noncanonical JSON")plan.memory_text=intro+JSON.stringify({kind:memory.kind,text:memory.text},null,2);
    if(k==="budget")plan.max_output_tokens=4001;if(k==="bad deadline")plan.valid_until=iso(Date.now()+86400000);
    panel();await read();select(mid);fireEvent.click(btn("预览带记忆的发送计划"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(screen.queryByRole("button",{name:"确认发送一次带记忆的对话"})).toBeNull();
  });
  it("原记忆期限早于5分钟时，仅较早截止；到期后丢弃旧计划和同意",async()=>{
    vi.useFakeTimers();try{
      const n=Date.now();memory.expires_at=iso(n+1500);list.items[0].expires_at=memory.expires_at;plan.memory=memory;plan.created_at=iso(n);plan.valid_until=iso(n+300000);
      panel();await act(async()=>{fireEvent.click(btn("读取该角色本机记忆"));});select(mid);await act(async()=>{fireEvent.click(btn("预览带记忆的发送计划"));});agree();
      expect(btn("确认发送一次带记忆的对话")).toBeEnabled();expect(screen.getByText(/二者以较早时间为限/)).toBeVisible();await act(async()=>{vi.advanceTimersByTime(2000);});
      expect(screen.queryByRole("button",{name:"确认发送一次带记忆的对话"})).toBeNull();expect(desktop.confirmPersonalChatWithMemoryNative).not.toHaveBeenCalled();
    }finally{vi.useRealTimers();}
  });
  it("修改本次问题清除旧计划和双同意，原选择仍需新预览",async()=>{
    const p=panel();await read();select(mid);await prepare();agree();p.rerender(<NativePersonalChatWithMemoryPanel {...p.props} question="另一个问题"/>);
    expect(screen.queryByRole("button",{name:"确认发送一次带记忆的对话"})).toBeNull();expect(desktop.previewPersonalChatWithMemoryNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalChatWithMemoryNative).not.toHaveBeenCalled();
  });
  it("真实等待中精确停止原chat+proof，Stop不解除父owner；可信unconfirmed只显示未知",async()=>{
    let finish!:(v:NativePersonalChatView)=>void;vi.mocked(desktop.confirmPersonalChatWithMemoryNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const {props}=panel();await read();select(mid);await prepare();send();expect(props.onActiveChange.mock.calls).toEqual([[true]]);fireEvent.click(btn("请求停止带记忆的原对话"));
    await screen.findByText(/已核对本次停止请求/);expect(desktop.requestPersonalChatStopNative).toHaveBeenCalledWith({chat_id:chat,review_digest:sha("d")});expect(props.onActiveChange.mock.calls).toEqual([[true]]);
    const {answer,usage,verification,question,...u}=view;await act(async()=>finish({...u,status:"unconfirmed"}));expect(await screen.findByText("带记忆的原对话结果尚未核对")).toBeVisible();expect(props.onActiveChange.mock.calls).toEqual([[true],[false]]);
    expect(screen.queryByText("本次回答")).toBeNull();expect(screen.queryByText(/实际在档 Token/)).toBeNull();expect(desktop.readPersonalChatStatusNative).not.toHaveBeenCalled();
  });
  it("直接确认返回无记忆绑定的bare未知不能解除锁；同原编号cold可信bare非live才释放",async()=>{
    vi.mocked(desktop.confirmPersonalChatWithMemoryNative).mockResolvedValueOnce({chat_id:chat,status:"unconfirmed"});
    const {props}=panel();await read();select(mid);await prepare();send();expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");
    expect(props.onActiveChange.mock.calls).toEqual([[true]]);expect(btn("请求停止带记忆的原对话")).toBeEnabled();expect(screen.getByLabelText("带记忆的原对话编号（只读核对）")).toHaveValue(chat);
    vi.mocked(desktop.readPersonalChatStatusNative).mockResolvedValueOnce({chat_id:chat,status:"unconfirmed"});fireEvent.click(btn("只读核对带记忆的原对话"));
    await screen.findByText("带记忆的原对话结果尚未核对");expect(props.onActiveChange.mock.calls).toEqual([[true],[false]]);expect(desktop.confirmPersonalChatWithMemoryNative).toHaveBeenCalledTimes(1);
  });
  it("传输异常保留原chat/run/proof和父锁，错编号/读失败不解锁，同原非live cold才释放",async()=>{
    vi.mocked(desktop.confirmPersonalChatWithMemoryNative).mockRejectedValueOnce(new Error());const {props}=panel();await read();select(mid);await prepare();send();expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");
    expect(props.onActiveChange.mock.calls).toEqual([[true]]);expect(screen.getByLabelText("带记忆的原对话编号（只读核对）")).toBeDisabled();fireEvent.change(screen.getByLabelText("带记忆的原对话编号（只读核对）"),{target:{value:other}});expect(screen.getByLabelText("带记忆的原对话编号（只读核对）")).toHaveValue(chat);
    vi.mocked(desktop.readPersonalChatStatusNative).mockResolvedValueOnce({chat_id:other,status:"not_found"});fireEvent.click(btn("只读核对带记忆的原对话"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(props.onActiveChange.mock.calls).toEqual([[true]]);
    vi.mocked(desktop.readPersonalChatStatusNative).mockRejectedValueOnce(new Error());fireEvent.click(btn("只读核对带记忆的原对话"));expect(await screen.findByRole("alert")).toBeVisible();
    fireEvent.click(btn("请求停止带记忆的原对话"));await screen.findByText(/已核对本次停止请求/);expect(props.onActiveChange.mock.calls).toEqual([[true]]);
    fireEvent.click(btn("只读核对带记忆的原对话"));await screen.findByText("本次未找到原对话");expect(props.onActiveChange.mock.calls).toEqual([[true],[false]]);expect(desktop.confirmPersonalChatWithMemoryNative).toHaveBeenCalledTimes(1);
  });
  it.each(["memory id","digest","no pair","wrong run","wrong proof","usage absent","unknown with answer"])("回执 %s 不匹配，不视作完成或解锁",async k=>{
    if(k==="memory id")view.memory_id=id("z");if(k==="digest")view.memory_digest=sha("f");if(k==="no pair"){delete view.memory_id;delete view.memory_digest;}if(k==="wrong run")view.run_id="run_2_"+"z".repeat(22);if(k==="wrong proof")view.review_digest=sha("f");
    if(k==="usage absent")delete view.usage;if(k==="unknown with answer")view.status="unconfirmed";
    const {props}=panel();await read();select(mid);await prepare();send();expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(props.onActiveChange.mock.calls).toEqual([[true]]);expect(screen.queryByText("本次回答")).toBeNull();
  });
  it("已切换角色或旧实例迟到的列表不串线",async()=>{
    let finish!:(v:PersonalMemoryList)=>void;vi.mocked(desktop.readPersonalMemoryListNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const p=panel();fireEvent.click(btn("读取该角色本机记忆"));p.rerender(<NativePersonalChatWithMemoryPanel {...p.props} role="explorer"/>);await act(async()=>finish(list));expect(screen.queryByLabelText("选择一条有效记忆")).toBeNull();expect(desktop.previewPersonalChatWithMemoryNative).not.toHaveBeenCalled();
  });
});
