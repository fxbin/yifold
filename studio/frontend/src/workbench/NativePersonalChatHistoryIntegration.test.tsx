import {beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativePersonalChatConversationView,NativePersonalChatContinuationPreview,NativePersonalChatHistory,NativePersonalChatTurnView} from "../desktop/types";
import NativePersonalChatContinuePanel from "./NativePersonalChatContinuePanel";

vi.mock("../desktop/client",()=>({desktop:{nativePersonalChatHistoryAvailable:vi.fn(),listPersonalChatHistoryNative:vi.fn(),readPersonalChatConversationNative:vi.fn(),previewPersonalChatContinuationNative:vi.fn(),confirmPersonalChatContinuationNative:vi.fn(),readPersonalChatTurnStatusNative:vi.fn(),requestPersonalChatTurnStopNative:vi.fn()}}));
const chat=(c:string)=>"chat_1_"+c.repeat(22),run=(c:string)=>"run_1_"+c.repeat(22),a=chat("a"),b=chat("b"),first=run("a"),next=run("z"),sha=(c:string)=>"sha256:"+c.repeat(64),question="  明确的新问题\n";
const historyIntro="以下本会话前情供背景参考，由上一任务的事件投影生成：\n",iso=(n:number)=>new Date(n).toISOString();
let history:NativePersonalChatHistory,conversation:NativePersonalChatConversationView,plan:NativePersonalChatContinuationPreview;
const btn=(s:string)=>screen.getByRole("button",{name:s});
const picker=()=>screen.getByLabelText("本机个人对话记录");
const choose=(id:string)=>within(picker()).getByRole("button",{name:"选择原对话编号："+id});
function panel(){const onActiveChange=vi.fn(),v=render(<NativePersonalChatContinuePanel onActiveChange={onActiveChange}/>);return {...v,onActiveChange};}
const input=(s:string,v:string)=>fireEvent.change(screen.getByLabelText(s),{target:{value:v}});
async function load(){fireEvent.click(within(picker()).getByRole("button",{name:"读取本机个人对话记录"}));await within(picker()).findByText("本次完整覆盖");}
async function read(){fireEvent.click(btn("读取原个人对话历史"));await screen.findByText("已核验的原对话");}
async function prepare(){input("本次续问",question);fireEvent.click(btn("预览续问发送计划"));await screen.findByText("本次续问发送计划");}
const agree=()=>{fireEvent.click(screen.getByLabelText("我同意发送上述完整原对话历史"));fireEvent.click(screen.getByLabelText("我同意本次向上述模型发送续问"));};
beforeEach(()=>{
  vi.resetAllMocks();const n=Date.now(),turn:NativePersonalChatTurnView={chat_id:a,run_id:first,status:"completed",role:"organizer",question:"原问题",answer:"原回答",review_digest:sha("a"),provider_id:"fake-provider",model:"fake-model",protocol:"openai-chat-completions",verification:"synthetic",usage:{prompt_tokens:30,completion_tokens:20,total_tokens:50}};
  history={coverage:"complete",gaps:[],items:[{chat_id:a,first_run_id:first,status:"claimed",role:"organizer",created_at:iso(n-1000)},{chat_id:b,first_run_id:run("b"),status:"claimed",role:"explorer",created_at:iso(n-2000)}]};
  conversation={chat_id:a,status:"verified",role:"organizer",tail_run_id:first,history_digest:sha("b"),turns:[turn]};
  plan={chat_id:a,tail_run_id:first,status:"reviewable",role:"organizer",question,run_id:next,history_digest:sha("b"),history_turns:1,history_text:historyIntro+JSON.stringify({history:[{question:turn.question,answer:turn.answer}]}),provider_id:turn.provider_id,model:turn.model,protocol:turn.protocol,
    endpoint_origin:"http://127.0.0.1:1234",endpoint_digest:sha("c"),admission_mode:"required",admission_state:"admitted",credential_status:"not_checked",max_requests:1,max_input_tokens:24000,max_prompt_tokens:12000,max_output_tokens:4000,max_wall_seconds:180,max_cost_usd:0,created_at:iso(n-1000),valid_until:iso(n+299000),review_digest:sha("d")};
  vi.mocked(desktop.nativePersonalChatHistoryAvailable).mockReturnValue(true);vi.mocked(desktop.listPersonalChatHistoryNative).mockImplementation(async()=>history);vi.mocked(desktop.readPersonalChatConversationNative).mockImplementation(async()=>conversation);vi.mocked(desktop.previewPersonalChatContinuationNative).mockImplementation(async()=>plan);
  vi.mocked(desktop.confirmPersonalChatContinuationNative).mockResolvedValue({chat_id:a,run_id:next,status:"unconfirmed",previous_run_id:first,history_digest:sha("b")});
});
describe("索引选择与旧续问作用域的隔离",()=>{
  it("无可用guard时不展示索引，原手填路径保持可用",async()=>{
    vi.mocked(desktop.nativePersonalChatHistoryAvailable).mockReturnValue(false);panel();expect(screen.queryByLabelText("本机个人对话记录")).toBeNull();input("续问原对话编号",a);await read();expect(desktop.listPersonalChatHistoryNative).not.toHaveBeenCalled();expect(screen.getByText(/当前可续尾轮/)).toBeVisible();
  });
  it("用户手点读取索引再手选，只填原ID；仍须第二次明确读取原会话",async()=>{
    panel();expect(desktop.listPersonalChatHistoryNative).not.toHaveBeenCalled();await load();fireEvent.click(choose(a));
    expect(screen.getByLabelText("续问原对话编号")).toHaveValue(a);expect(desktop.readPersonalChatConversationNative).not.toHaveBeenCalled();expect(desktop.previewPersonalChatContinuationNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalChatContinuationNative).not.toHaveBeenCalled();
    await read();expect(desktop.readPersonalChatConversationNative).toHaveBeenCalledWith(a);expect(desktop.previewPersonalChatContinuationNative).not.toHaveBeenCalled();
  });
  it("已有原链/发送计划/双同意时手选另一ID，清空旧草稿与权限；不读取新链",async()=>{
    panel();input("续问原对话编号",a);await read();await prepare();agree();expect(btn("确认发送一次续问")).toBeEnabled();
    await load();fireEvent.click(choose(b));expect(screen.getByLabelText("续问原对话编号")).toHaveValue(b);expect(screen.queryByRole("button",{name:"确认发送一次续问"})).toBeNull();expect(screen.queryByLabelText("本次续问")).toBeNull();
    expect(desktop.readPersonalChatConversationNative).toHaveBeenCalledTimes(1);expect(desktop.previewPersonalChatContinuationNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalChatContinuationNative).not.toHaveBeenCalled();
    input("续问原对话编号",a);await read();expect(screen.getByLabelText("本次续问")).toHaveValue("");expect(screen.queryByLabelText("我同意发送上述完整原对话历史")).toBeNull();expect(screen.queryByLabelText("我同意本次向上述模型发送续问")).toBeNull();
  });
  it("索引RPC异常不妨碍原手填；旧列表不复用",async()=>{
    vi.mocked(desktop.listPersonalChatHistoryNative).mockRejectedValueOnce(new Error());panel();fireEvent.click(within(picker()).getByRole("button",{name:"读取本机个人对话记录"}));
    expect(await within(picker()).findByRole("alert")).toHaveTextContent("仍可手动输入");input("续问原对话编号",a);await read();
    expect(desktop.readPersonalChatConversationNative).toHaveBeenCalledWith(a);expect(desktop.confirmPersonalChatContinuationNative).not.toHaveBeenCalled();
  });
  it("发送等待时索引禁止读取/选择；未知结果同原ID手选仍不能绕过待核对新run阻断",async()=>{
    let finish!:(v:NativePersonalChatTurnView)=>void;vi.mocked(desktop.confirmPersonalChatContinuationNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const {onActiveChange}=panel();input("续问原对话编号",a);await read();await prepare();await load();agree();
    fireEvent.click(btn("确认发送一次续问"));expect(onActiveChange.mock.calls).toEqual([[true]]);expect(within(picker()).getByRole("button",{name:"重新读取本机个人对话记录"})).toBeDisabled();expect(choose(a)).toBeDisabled();
    await act(async()=>finish({chat_id:a,run_id:next,status:"unconfirmed",previous_run_id:first,history_digest:sha("b")}));expect(onActiveChange.mock.calls).toEqual([[true],[false]]);
    expect(choose(a)).toBeEnabled();fireEvent.click(choose(a));expect(screen.getByLabelText("续问原对话编号")).toHaveValue(a);expect(btn("读取原个人对话历史")).toBeDisabled();expect(screen.getByText(/有一次结果尚未核对/)).toBeVisible();
    expect(screen.getByLabelText("续问原对话编号（只读核对）")).toHaveValue(a);expect(screen.getByLabelText("原续问运行编号（只读核对）")).toHaveValue(next);expect(desktop.readPersonalChatConversationNative).toHaveBeenCalledTimes(1);
  });
});
