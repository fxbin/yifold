import {beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativePersonalChatConversationView,NativePersonalChatMemoryPreview,NativePersonalChatMemoryReceipt,NativePersonalChatTurnView} from "../desktop/types";
import type {PersonalChatMemoryAttempt} from "./NativePersonalChatMemoryPanel";
import NativePersonalChatContinuePanel from "./NativePersonalChatContinuePanel";

vi.mock("../desktop/client",()=>({desktop:{nativePersonalChatMemoryAvailable:vi.fn(),previewPersonalChatMemoryNative:vi.fn(),confirmPersonalChatMemoryNative:vi.fn(),readPersonalChatConversationNative:vi.fn(),previewPersonalChatContinuationNative:vi.fn(),confirmPersonalChatContinuationNative:vi.fn(),readPersonalChatTurnStatusNative:vi.fn(),readPersonalMemoryListNative:vi.fn(),readPersonalMemoryDetailNative:vi.fn(),requestPersonalChatTurnStopNative:vi.fn()}}));
const chat="chat_1_"+"a".repeat(22),other="chat_2_"+"b".repeat(22),run="run_1_"+"c".repeat(22),rid="item_1_"+"d".repeat(22),sha=(c:string)=>"sha256:"+c.repeat(64),iso=(n:number)=>new Date(n).toISOString();
const q={chat_id:chat,run_id:run,role:"organizer" as const,history_digest:sha("a")},source=`用户自述 ${chat} / ${run}`;
let conversation:NativePersonalChatConversationView,preview:NativePersonalChatMemoryPreview,applied:NativePersonalChatMemoryReceipt;
const btn=(name:string)=>screen.getByRole("button",{name});
const memory=()=>screen.getByRole("region",{name:"保存本人自述"});
function mount(attempts=new Map<string,PersonalChatMemoryAttempt>()){
  const onActiveChange=vi.fn(),v=render(<NativePersonalChatContinuePanel onActiveChange={onActiveChange} memoryAttempts={attempts}/>);fireEvent.change(screen.getByLabelText("续问原对话编号"),{target:{value:chat}});return {...v,onActiveChange,attempts};
}
async function read(){fireEvent.click(btn("读取原个人对话历史"));await screen.findByText("已核验的原对话");}
function choose(){fireEvent.change(within(memory()).getByLabelText("选择原对话本人发言"),{target:{value:run}});}
async function prepare(){fireEvent.click(within(memory()).getByRole("button",{name:"核对本人自述候选"}));await within(memory()).findByText("本机本人自述候选");}
function confirm(){fireEvent.click(within(memory()).getByLabelText("我确认仅将上述本人自述保存到该角色的本机记忆"));fireEvent.click(within(memory()).getByRole("button",{name:"确认保存本人自述"}));}
beforeEach(()=>{
  vi.resetAllMocks();const n=Date.now(),t:NativePersonalChatTurnView={chat_id:chat,run_id:run,status:"completed",role:q.role,question:"我希望每周整理进度。",answer:"MODEL_ANSWER_NOT_A_CANDIDATE",review_digest:sha("b"),provider_id:"fake",model:"fake",protocol:"openai-chat-completions",verification:"synthetic",usage:{prompt_tokens:10,completion_tokens:10,total_tokens:20}};
  conversation={chat_id:chat,status:"verified",role:q.role,tail_run_id:run,history_digest:q.history_digest,turns:[t]};
  preview={...q,status:"reviewable",base_digest:sha("c"),review_digest:sha("d"),record_id:rid,reviewed_at:iso(n-1000),valid_until:iso(n+299000),candidate:{kind:"intent",text:"我希望每周整理进度",source,ttl_hours:720}};
  applied={...q,state:"applied",base_digest:sha("c"),review_digest:sha("d"),record_id:rid,new_digest:sha("e"),created_at:iso(n),expires_at:iso(n+720*3600000)};
  vi.mocked(desktop.nativePersonalChatMemoryAvailable).mockReturnValue(true);vi.mocked(desktop.readPersonalChatConversationNative).mockImplementation(async()=>conversation);vi.mocked(desktop.previewPersonalChatMemoryNative).mockImplementation(async()=>preview);
  vi.mocked(desktop.confirmPersonalChatMemoryNative).mockImplementation(async()=>applied);
});
describe("原续问面板的本人自述隔离接入",()=>{
  it("必须先明确载入verified原链且选原run，模型回答不传给本人自述预览",async()=>{
    mount();expect(screen.queryByRole("region",{name:"保存本人自述"})).toBeNull();expect(desktop.previewPersonalChatMemoryNative).not.toHaveBeenCalled();
    await read();expect(within(memory()).queryByText("MODEL_ANSWER_NOT_A_CANDIDATE")).toBeNull();expect(desktop.previewPersonalChatMemoryNative).not.toHaveBeenCalled();choose();
    expect(desktop.previewPersonalChatMemoryNative).not.toHaveBeenCalled();await prepare();expect(desktop.previewPersonalChatMemoryNative).toHaveBeenCalledWith(q);expect(within(memory()).queryByText("MODEL_ANSWER_NOT_A_CANDIDATE")).toBeNull();
    expect(desktop.confirmPersonalChatMemoryNative).not.toHaveBeenCalled();
  });
  it.each(["blocked conversation","missing guard"])("不满足原verified scope或guard时，%s 不出现保存入口",async key=>{
    if(key==="blocked conversation")conversation={chat_id:chat,status:"blocked",role:q.role,reason:"history_limit",turns:conversation.turns};
    else vi.mocked(desktop.nativePersonalChatMemoryAvailable).mockReturnValue(false);
    mount();await read();expect(screen.queryByRole("region",{name:"保存本人自述"})).toBeNull();
  });
  it("本机保存等待锁原会话和续问控件，不影响子控件实际完成；不模型/资料自动查询",async()=>{
    let finish!:(r:NativePersonalChatMemoryReceipt)=>void;vi.mocked(desktop.confirmPersonalChatMemoryNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const {onActiveChange}=mount();await read();choose();await prepare();expect(onActiveChange.mock.calls).toEqual([[true],[false]]);
    fireEvent.change(screen.getByLabelText("本次续问"),{target:{value:"另一个明确问题"}});confirm();
    expect(onActiveChange.mock.calls).toEqual([[true],[false],[true]]);expect(screen.getByLabelText("续问原对话编号")).toBeDisabled();expect(btn("读取原个人对话历史")).toBeDisabled();expect(btn("预览续问发送计划")).toBeDisabled();
    fireEvent.change(screen.getByLabelText("续问原对话编号"),{target:{value:other}});expect(screen.getByLabelText("续问原对话编号")).toHaveValue(chat);expect(desktop.previewPersonalChatContinuationNative).not.toHaveBeenCalled();
    await act(async()=>finish(applied));await within(memory()).findByText("本人自述已保存");expect(onActiveChange.mock.calls).toEqual([[true],[false],[true],[false]]);
    expect(screen.getByLabelText("续问原对话编号")).toBeEnabled();expect(desktop.readPersonalMemoryListNative).not.toHaveBeenCalled();expect(desktop.readPersonalMemoryDetailNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalChatContinuationNative).not.toHaveBeenCalled();
  });
  it("未知写入后原记录ID保留，跨同一父Map卸载重挂仍拒绝同轮再预览",async()=>{
    const {new_digest,created_at,expires_at,...u}=applied;vi.mocked(desktop.confirmPersonalChatMemoryNative).mockResolvedValueOnce({...u,state:"unconfirmed"});const v=mount();
    await read();choose();await prepare();confirm();await within(memory()).findByText("本人自述结果尚未确认");
    expect(within(memory()).getByText(/原角色：/)).toHaveTextContent(rid);expect(within(memory()).getByRole("button",{name:"核对本人自述候选"})).toBeDisabled();
    v.unmount();const v2=mount(v.attempts);await read();choose();expect(await within(memory()).findByText("本人自述结果尚未确认")).toBeVisible();
    expect(within(memory()).getByText(/原角色：/)).toHaveTextContent(rid);expect(within(memory()).getByRole("button",{name:"核对本人自述候选"})).toBeDisabled();
    expect(v2.attempts.size).toBe(1);expect(desktop.previewPersonalChatMemoryNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalChatMemoryNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalMemoryListNative).not.toHaveBeenCalled();
  });
});
