import {act,fireEvent,render,screen} from "@testing-library/react";
import {beforeEach,describe,expect,it,vi} from "vitest";
import {desktop} from "../desktop/client";
import type {NativePersonalChatPreview,NativePersonalChatRequest,NativePersonalChatView} from "../desktop/types";
import NativePersonalChatPanel from "./NativePersonalChatPanel";

vi.mock("../desktop/client",()=>({desktop:{
  nativePersonalChatAvailable:vi.fn(),nativePersonalTodosAvailable:vi.fn(),nativePersonalChatWithMemoryAvailable:()=>true,
  previewPersonalChatNative:vi.fn(),confirmPersonalChatNative:vi.fn(),readPersonalChatStatusNative:vi.fn(),requestPersonalChatStopNative:vi.fn(),
  readPersonalMemoryListNative:vi.fn(),readPersonalMemoryDetailNative:vi.fn(),previewPersonalChatWithMemoryNative:vi.fn(),confirmPersonalChatWithMemoryNative:vi.fn(),
  listPersonalTodosNative:vi.fn(),previewPersonalTodoAddNative:vi.fn(),confirmPersonalTodoAddNative:vi.fn(),
}}));
const id="chat_1_"+"a".repeat(22),run="run_1_"+"b".repeat(22),sha=(c:string)=>"sha256:"+c.repeat(64);
const q={role:"organizer" as const,question:"怎样筹备社区旧书义卖？"};
const lineA="1. 核对场地",lineB="- 联系义工",answer=[lineA,"  不应修剪",lineB,lineA,"含\t制表符",""].join("\n");
const btn=(name:string)=>screen.getByRole("button",{name}),sel=()=>screen.getByLabelText("选择回答中的一行");
const offer="将所选原文作为待办草稿",preview="预览个人对话发送计划",confirm="确认发送一次个人对话",region="从本次回答选择待办草稿";
function plan(req:NativePersonalChatRequest):NativePersonalChatPreview{
  const now=Date.now();return {...req,status:"reviewable",chat_id:id,run_id:run,provider_id:"synthetic-provider",model:"synthetic-model",
    protocol:"openai-chat-completions",endpoint_origin:"http://127.0.0.1:1234",endpoint_digest:sha("a"),admission_mode:"required",admission_state:"admitted",
    credential_status:"not_checked",max_requests:1,max_input_tokens:24000,max_prompt_tokens:12000,max_output_tokens:4000,max_wall_seconds:180,max_cost_usd:0,
    created_at:new Date(now-1000).toISOString(),valid_until:new Date(now+299000).toISOString(),review_digest:sha("b")};
}
function completed(body=answer):NativePersonalChatView{return {...q,chat_id:id,run_id:run,status:"completed",review_digest:sha("b"),answer:body,
  provider_id:"synthetic-provider",model:"synthetic-model",protocol:"openai-chat-completions",verification:"synthetic",
  usage:{prompt_tokens:30,completion_tokens:10,total_tokens:40}};}
function panel(){
  const onActiveChange=vi.fn(),onOfferChatTodoDraft=vi.fn((_line:string)=>true),onChatTodoDraftInvalidated=vi.fn();
  const element=(draftBlocked=false)=><NativePersonalChatPanel onActiveChange={onActiveChange} onOfferChatTodoDraft={onOfferChatTodoDraft}
    onChatTodoDraftInvalidated={onChatTodoDraftInvalidated} draftBlocked={draftBlocked}/>;
  const ui=render(element());return {...ui,onOfferChatTodoDraft,onChatTodoDraftInvalidated,block:(value:boolean)=>ui.rerender(element(value))};
}
async function send(){
  fireEvent.change(screen.getByLabelText("个人助手角色"),{target:{value:q.role}});
  fireEvent.change(screen.getByLabelText("本次问题"),{target:{value:q.question}});
  fireEvent.click(btn(preview));await screen.findByText("本机模型发送计划");
  fireEvent.click(screen.getByLabelText("我同意仅发送本次问题给上述模型"));await act(async()=>{fireEvent.click(btn(confirm));});
}
function choose(text:string){fireEvent.change(sel(),{target:{value:text}});}
function noTodoOrOtherReads(){
  for(const f of [desktop.listPersonalTodosNative,desktop.previewPersonalTodoAddNative,desktop.confirmPersonalTodoAddNative,desktop.requestPersonalChatStopNative,
    desktop.readPersonalMemoryListNative,desktop.readPersonalMemoryDetailNative,desktop.previewPersonalChatWithMemoryNative,desktop.confirmPersonalChatWithMemoryNative])expect(f).not.toHaveBeenCalled();
}
beforeEach(()=>{
  vi.resetAllMocks();
  vi.mocked(desktop.nativePersonalChatAvailable).mockReturnValue(true);vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(true);
  vi.mocked(desktop.previewPersonalChatNative).mockImplementation(async req=>plan(req));
  vi.mocked(desktop.confirmPersonalChatNative).mockResolvedValue(completed());
});
describe("已绑定普通个人对话的原答单行转待办草稿",()=>{
  it("不自动选行或生成待办；明确选择原标点原文后只向父交付该文字，旧聊天与回执保留",async()=>{
    const p=panel();await send();await screen.findByRole("region",{name:region});
    expect(screen.getByText("本次回答")).toBeVisible();expect(sel()).toHaveValue("");expect(btn(offer)).toBeDisabled();
    expect(Array.from((sel() as HTMLSelectElement).options).map(x=>x.value)).toEqual(["",lineA,lineB]);
    expect(p.onOfferChatTodoDraft).not.toHaveBeenCalled();expect(desktop.readPersonalChatStatusNative).not.toHaveBeenCalled();noTodoOrOtherReads();
    choose(lineB);expect(btn(offer)).toBeEnabled();fireEvent.click(btn(offer));
    expect(p.onOfferChatTodoDraft.mock.calls).toEqual([[lineB]]);expect(sel()).toHaveValue("");expect(btn(offer)).toBeDisabled();
    expect(screen.getByLabelText("本次问题")).toHaveValue(q.question);expect(screen.getByLabelText("原对话编号（只读核对）")).toHaveValue(id);
    expect(screen.getByText("本次回答")).toBeVisible();expect(screen.getByText(/合成替身验证/)).toBeVisible();
    expect(desktop.previewPersonalChatNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalChatNative).toHaveBeenCalledTimes(1);noTodoOrOtherReads();
  });
  it("同原号手动冷读仍绑定原计划；调用前同步撤销待采用提案，原回答重新核对后需重新选行",async()=>{
    const p=panel();await send();await screen.findByRole("region",{name:region});choose(lineA);fireEvent.click(btn(offer));choose(lineB);
    const count=p.onChatTodoDraftInvalidated.mock.calls.length;
    let finish!:(v:NativePersonalChatView)=>void;
    vi.mocked(desktop.readPersonalChatStatusNative).mockImplementationOnce(()=>new Promise(resolve=>{expect(p.onChatTodoDraftInvalidated).toHaveBeenCalledTimes(count+1);finish=resolve;}));
    fireEvent.click(btn("只读核对原对话状态"));expect(screen.queryByRole("region",{name:region})).toBeNull();
    await act(async()=>finish(completed()));
    expect(sel()).toHaveValue("");expect(btn(offer)).toBeDisabled();expect(p.onOfferChatTodoDraft.mock.calls).toEqual([[lineA]]);
    choose(lineB);fireEvent.click(btn(offer));expect(p.onOfferChatTodoDraft.mock.calls).toEqual([[lineA],[lineB]]);
    expect(desktop.readPersonalChatStatusNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalChatStatusNative).toHaveBeenCalledWith(id);noTodoOrOtherReads();
  });
  it("没有原发送计划的任意历史冷读即使能显示完整结果，亦不能走该草稿入口",async()=>{
    const p=panel();vi.mocked(desktop.readPersonalChatStatusNative).mockResolvedValueOnce(completed());
    fireEvent.change(screen.getByLabelText("原对话编号（只读核对）"),{target:{value:id}});
    fireEvent.click(btn("只读核对原对话状态"));await screen.findByText("本次回答");
    expect(screen.queryByRole("region",{name:region})).toBeNull();expect(p.onOfferChatTodoDraft).not.toHaveBeenCalled();
    expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalChatNative).not.toHaveBeenCalled();noTodoOrOtherReads();
  });
  it.each(["unknown","memory","wrong_run","bad_usage"] as const)("不可信/非普通回执 %s 不可派生待办",async kind=>{
    let v=completed();
    if(kind==="unknown")v={chat_id:id,status:"unconfirmed",review_digest:sha("b")};
    if(kind==="memory"){v.memory_id="item_1_"+"c".repeat(22);v.memory_digest=sha("c");}
    if(kind==="wrong_run")v.run_id="run_2_"+"d".repeat(22);
    if(kind==="bad_usage")v.usage={prompt_tokens:30,completion_tokens:10,total_tokens:41};
    vi.mocked(desktop.confirmPersonalChatNative).mockResolvedValueOnce(v);const p=panel();await send();
    await screen.findByRole("alert");expect(screen.queryByRole("region",{name:region})).toBeNull();expect(p.onOfferChatTodoDraft).not.toHaveBeenCalled();noTodoOrOtherReads();
  });
  it("父级拒绝保留原选择但无副作用，父锁禁止选择/提交；重新明确选择后才允许",async()=>{
    const p=panel();await send();await screen.findByRole("region",{name:region});choose(lineB);
    p.onOfferChatTodoDraft.mockReturnValueOnce(false);fireEvent.click(btn(offer));expect(sel()).toHaveValue(lineB);
    p.block(true);expect(sel()).toBeDisabled();expect(btn(offer)).toBeDisabled();expect(p.onOfferChatTodoDraft.mock.calls).toEqual([[lineB]]);
    p.block(false);expect(sel()).toHaveValue("");expect(btn(offer)).toBeDisabled();choose(lineA);fireEvent.click(btn(offer));
    expect(p.onOfferChatTodoDraft.mock.calls).toEqual([[lineB],[lineA]]);noTodoOrOtherReads();
  });
  it("新问题编辑、退出原编号或者进入记忆模式，都同步失效且绝不自动再次选行",async()=>{
    const p=panel();await send();await screen.findByRole("region",{name:region});choose(lineA);
    const n=p.onChatTodoDraftInvalidated.mock.calls.length;
    fireEvent.change(screen.getByLabelText("本次问题"),{target:{value:"新问题"}});
    expect(p.onChatTodoDraftInvalidated).toHaveBeenCalledTimes(n+1);expect(sel()).toHaveValue("");
    choose(lineB);fireEvent.click(btn("为本次问题选择一条本机记忆"));
    expect(screen.queryByRole("region",{name:region})).toBeNull();
    fireEvent.click(btn("不使用记忆，返回普通对话"));expect(sel()).toHaveValue("");
    choose(lineA);fireEvent.change(screen.getByLabelText("原对话编号（只读核对）"),{target:{value:""}});
    expect(screen.queryByRole("region",{name:region})).toBeNull();expect(p.onOfferChatTodoDraft).not.toHaveBeenCalled();
    expect(desktop.previewPersonalChatNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalChatNative).toHaveBeenCalledTimes(1);noTodoOrOtherReads();
  });
  it("最多12条不同安全原文，明确剩余未列；无原生待办能力不提供入口",async()=>{
    const lines=Array.from({length:13},(_,i)=>"原第"+i+"行");
    vi.mocked(desktop.confirmPersonalChatNative).mockResolvedValueOnce(completed(lines.join("\n")));const p=panel();await send();
    await screen.findByRole("region",{name:region});expect(Array.from((sel() as HTMLSelectElement).options).map(x=>x.value)).toEqual(["",...lines.slice(0,12)]);
    expect(screen.getByText(/最多列出前12条/)).toBeVisible();
    vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(false);p.block(false);
    expect(screen.queryByRole("region",{name:region})).toBeNull();expect(p.onOfferChatTodoDraft).not.toHaveBeenCalled();noTodoOrOtherReads();
  });
});
