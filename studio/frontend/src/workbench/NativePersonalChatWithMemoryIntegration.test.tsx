import {beforeEach,describe,it,expect,vi} from "vitest";
import {act,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativePersonalChatWithMemoryPreview,NativePersonalChatView,NativePersonalChatSelectedMemory,PersonalMemoryList} from "../desktop/types";
import NativePersonalChatPanel from "./NativePersonalChatPanel";
vi.mock("../desktop/client",()=>({desktop:{nativePersonalChatWithMemoryAvailable:vi.fn(),previewPersonalChatNative:vi.fn(),confirmPersonalChatNative:vi.fn(),readPersonalMemoryListNative:vi.fn(),readPersonalMemoryDetailNative:vi.fn(),previewPersonalChatWithMemoryNative:vi.fn(),confirmPersonalChatWithMemoryNative:vi.fn(),readPersonalChatStatusNative:vi.fn(),requestPersonalChatStopNative:vi.fn()}}));
const id="item_1_"+"a".repeat(22),chat="chat_1_"+"b".repeat(22),run="run_1_"+"c".repeat(22),sha=(s:string)=>"sha256:"+s.repeat(64),question="  制定本周安排\n",iso=(n:number)=>new Date(n).toISOString(),q={role:"organizer" as const,question,memory_id:id,base_digest:sha("a")};
const intro="以下是用户为本次对话明确选择的已确认记忆，只作背景，不扩大权限：\n";
let memory:NativePersonalChatSelectedMemory,list:PersonalMemoryList,plan:NativePersonalChatWithMemoryPreview,view:NativePersonalChatView;
const btn=(s:string)=>screen.getByRole("button",{name:s}),child=()=>screen.getByRole("region",{name:"本次明确使用的本机记忆"});
const input=(s:string,v:string)=>fireEvent.change(screen.getByLabelText(s),{target:{value:v}});
function panel(){const onActiveChange=vi.fn(),v=render(<NativePersonalChatPanel onActiveChange={onActiveChange}/>);input("个人助手角色",q.role);input("本次问题",question);return {...v,onActiveChange};}
async function prepare(){
  fireEvent.click(btn("为本次问题选择一条本机记忆"));expect(desktop.readPersonalMemoryListNative).not.toHaveBeenCalled();
  fireEvent.click(within(child()).getByRole("button",{name:"读取该角色本机记忆"}));await within(child()).findByLabelText("选择一条有效记忆");
  fireEvent.change(within(child()).getByLabelText("选择一条有效记忆"),{target:{value:id}});fireEvent.click(within(child()).getByRole("button",{name:"预览带记忆的发送计划"}));await within(child()).findByText("本次带记忆的发送计划");
}
function send(){fireEvent.click(within(child()).getByLabelText("我同意仅发送上述一条本机记忆"));fireEvent.click(within(child()).getByLabelText("我同意本次向上述模型发送问题"));fireEvent.click(within(child()).getByRole("button",{name:"确认发送一次带记忆的对话"}));}
beforeEach(()=>{
  vi.resetAllMocks();const n=Date.now();memory={id,kind:"intent",text:"我希望每周核对进度",source:"",created_at:iso(n-2000),expires_at:iso(n+3600000)};
  list={role:q.role,base_digest:q.base_digest,add_kinds:["intent","constraint","preference","case","counterexample","background"],items:[{id,kind:memory.kind,text_preview:memory.text,truncated:false,created_at:memory.created_at,expires_at:memory.expires_at,state:"active",displayable:true}]};
  plan={...q,status:"reviewable",chat_id:chat,run_id:run,memory,memory_digest:sha("b"),memory_text:intro+JSON.stringify({kind:memory.kind,text:memory.text}),provider_id:"fake",model:"fake",protocol:"openai-chat-completions",endpoint_origin:"http://127.0.0.1:1234",endpoint_digest:sha("c"),admission_mode:"required",admission_state:"admitted",credential_status:"not_checked",max_requests:1,max_input_tokens:24000,max_prompt_tokens:12000,max_output_tokens:4000,max_wall_seconds:180,max_cost_usd:0,created_at:iso(n-1000),valid_until:iso(n+299000),review_digest:sha("d")};
  view={chat_id:chat,run_id:run,status:"completed",role:q.role,question,memory_id:id,memory_digest:sha("b"),review_digest:sha("d"),provider_id:plan.provider_id,model:plan.model,protocol:plan.protocol,verification:"synthetic",answer:"替身答复",usage:{prompt_tokens:20,completion_tokens:10,total_tokens:30}};
  vi.mocked(desktop.nativePersonalChatWithMemoryAvailable).mockReturnValue(true);vi.mocked(desktop.readPersonalMemoryListNative).mockImplementation(async()=>list);vi.mocked(desktop.previewPersonalChatWithMemoryNative).mockImplementation(async()=>plan);
  vi.mocked(desktop.confirmPersonalChatWithMemoryNative).mockImplementation(async()=>view);vi.mocked(desktop.readPersonalChatStatusNative).mockResolvedValue({chat_id:chat,status:"not_found"});vi.mocked(desktop.requestPersonalChatStopNative).mockResolvedValue({chat_id:chat,status:"stopping",review_digest:sha("d")});
});
describe("既有个人对话内部明确带记忆模式",()=>{
  it("默认旧入口可用且无记忆自动读取；显式切换后只用新接口",async()=>{
    panel();expect(btn("预览个人对话发送计划")).toBeEnabled();expect(screen.queryByRole("region",{name:"本次明确使用的本机记忆"})).toBeNull();
    expect(desktop.readPersonalMemoryListNative).not.toHaveBeenCalled();await prepare();expect(screen.queryByRole("button",{name:"预览个人对话发送计划"})).toBeNull();send();await within(child()).findByText("带记忆的对话已结算");
    expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalChatNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalChatWithMemoryNative).toHaveBeenCalledWith(expect.objectContaining({...q,allow_model_send:true,allow_memory_send:true}));
    fireEvent.click(btn("不使用记忆，返回普通对话"));expect(btn("预览个人对话发送计划")).toBeEnabled();expect(screen.queryByRole("region",{name:"本次明确使用的本机记忆"})).toBeNull();
  });
  it("native guard关闭时仍是旧首轮，无入口或自动读取",()=>{
    vi.mocked(desktop.nativePersonalChatWithMemoryAvailable).mockReturnValue(false);panel();expect(screen.queryByRole("button",{name:"为本次问题选择一条本机记忆"})).toBeNull();expect(btn("预览个人对话发送计划")).toBeEnabled();expect(desktop.readPersonalMemoryListNative).not.toHaveBeenCalled();
  });
  it("显式修改共用问题后计划和双同意清空，无自动重预览",async()=>{
    panel();await prepare();fireEvent.click(within(child()).getByLabelText("我同意仅发送上述一条本机记忆"));fireEvent.click(within(child()).getByLabelText("我同意本次向上述模型发送问题"));input("本次问题","另一个明确问题");
    expect(within(child()).queryByRole("button",{name:"确认发送一次带记忆的对话"})).toBeNull();expect(desktop.previewPersonalChatWithMemoryNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalChatWithMemoryNative).not.toHaveBeenCalled();
  });
  it("等待真实带记忆请求时父角色/问题/切换锁住，Stop仍可点，终态才释放",async()=>{
    let finish!:(v:NativePersonalChatView)=>void;vi.mocked(desktop.confirmPersonalChatWithMemoryNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));const {onActiveChange}=panel();await prepare();send();expect(onActiveChange.mock.calls).toEqual([[true]]);
    expect(screen.getByLabelText("个人助手角色")).toBeDisabled();expect(screen.getByLabelText("本次问题")).toBeDisabled();expect(btn("不使用记忆，返回普通对话")).toBeDisabled();
    fireEvent.click(within(child()).getByRole("button",{name:"请求停止带记忆的原对话"}));await within(child()).findByText(/已核对本次停止请求/);expect(onActiveChange.mock.calls).toEqual([[true]]);expect(desktop.requestPersonalChatStopNative).toHaveBeenCalledWith({chat_id:chat,review_digest:sha("d")});
    await act(async()=>finish(view));await within(child()).findByText("带记忆的对话已结算");expect(onActiveChange.mock.calls).toEqual([[true],[false]]);expect(btn("不使用记忆，返回普通对话")).toBeEnabled();
  });
  it("未知传输异常父owner保留且可精确cold，同原编号确认非live后才可返回旧模式",async()=>{
    vi.mocked(desktop.confirmPersonalChatWithMemoryNative).mockRejectedValueOnce(new Error());const {onActiveChange}=panel();await prepare();send();expect(await within(child()).findByRole("alert")).toHaveTextContent("无法核对");
    expect(onActiveChange.mock.calls).toEqual([[true]]);expect(btn("不使用记忆，返回普通对话")).toBeDisabled();expect(screen.getByLabelText("本次问题")).toBeDisabled();
    fireEvent.click(within(child()).getByRole("button",{name:"只读核对带记忆的原对话"}));await within(child()).findByText("本次未找到原对话");
    expect(onActiveChange.mock.calls).toEqual([[true],[false]]);expect(btn("不使用记忆，返回普通对话")).toBeEnabled();expect(desktop.readPersonalChatStatusNative).toHaveBeenCalledWith(chat);expect(desktop.confirmPersonalChatWithMemoryNative).toHaveBeenCalledTimes(1);
  });
});
