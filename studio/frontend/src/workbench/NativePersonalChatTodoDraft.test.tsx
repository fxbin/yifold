import {act,fireEvent,render,screen} from "@testing-library/react";
import {beforeEach,describe,expect,it,vi} from "vitest";
import {desktop} from "../desktop/client";
import type {NativePersonalChatPreview,NativePersonalChatRequest,NativePersonalChatView} from "../desktop/types";
import NativePersonalChatPanel,{type TodoChatDraftProposal} from "./NativePersonalChatPanel";

vi.mock("../desktop/client",()=>({desktop:{
  nativePersonalChatWithMemoryAvailable:()=>true,previewPersonalChatNative:vi.fn(),confirmPersonalChatNative:vi.fn(),
  readPersonalChatStatusNative:vi.fn(),requestPersonalChatStopNative:vi.fn(),
  readPersonalMemoryListNative:vi.fn(),readPersonalMemoryDetailNative:vi.fn(),
  previewPersonalChatWithMemoryNative:vi.fn(),confirmPersonalChatWithMemoryNative:vi.fn(),
}}));

const id="chat_1_"+"a".repeat(22),run="run_1_"+"b".repeat(22),digest=(c:string)=>"sha256:"+c.repeat(64);
const question="请帮我把以下待办拆解成几个可执行的小步骤。只给建议，不执行任务。\n待办：筹备社区旧书义卖\n截止：2027-01-03T09:00:00+08:00";
const original="我自己写的问题";
const proposal:TodoChatDraftProposal={serial:1,question};
const button=(name:string)=>screen.getByRole("button",{name});
const input=()=>screen.getByLabelText("本次问题");
const setQuestion=(value:string)=>fireEvent.change(input(),{target:{value}});
const role=()=>screen.getByLabelText("个人助手角色");
const setRole=(value:string)=>fireEvent.change(role(),{target:{value}});
const consent=()=>screen.getByLabelText("我同意仅发送本次问题给上述模型");
const adopt="使用待办问题草稿",replace="使用待办问题草稿（替换当前问题）";
const preview="预览个人对话发送计划",confirm="确认发送一次个人对话";
function plan(q:NativePersonalChatRequest):NativePersonalChatPreview{
  const now=Date.now();
  return {...q,status:"reviewable",chat_id:id,run_id:run,
    provider_id:"synthetic-provider",model:"synthetic-model",protocol:"openai-chat-completions",endpoint_origin:"http://127.0.0.1:1234",endpoint_digest:digest("a"),
    admission_mode:"required",admission_state:"admitted",credential_status:"not_checked",max_requests:1,max_input_tokens:24000,max_prompt_tokens:12000,max_output_tokens:4000,max_wall_seconds:180,max_cost_usd:0,
    created_at:new Date(now-1000).toISOString(),valid_until:new Date(now+299000).toISOString(),review_digest:digest("b")};
}
function completed(q:NativePersonalChatRequest):NativePersonalChatView{return {
  role:q.role,question:q.question,chat_id:id,run_id:run,status:"completed",review_digest:digest("b"),answer:"原替身回答",
  provider_id:"synthetic-provider",model:"synthetic-model",protocol:"openai-chat-completions",verification:"synthetic",
  usage:{prompt_tokens:30,completion_tokens:10,total_tokens:40},
};}
function panel(initial?:TodoChatDraftProposal,blocked=false){
  const onActiveChange=vi.fn();let current=initial?.serial,parentBlocked=blocked;
  const onTodoDraftConsumed=vi.fn((serial:number)=>{
    if(parentBlocked||serial!==current)return false;
    current=undefined;return true;
  });
  const element=(draft?:TodoChatDraftProposal,draftBlocked=false)=><NativePersonalChatPanel onActiveChange={onActiveChange}
    todoDraftProposal={draft} onTodoDraftConsumed={onTodoDraftConsumed} draftBlocked={draftBlocked}/>;
  const ui=render(element(initial,blocked));
  return {...ui,onActiveChange,onTodoDraftConsumed,offer:(draft?:TodoChatDraftProposal,draftBlocked=false)=>{current=draft?.serial;parentBlocked=draftBlocked;ui.rerender(element(draft,draftBlocked));}};
}
async function review(){fireEvent.click(button(preview));await screen.findByText("本机模型发送计划");}
function noOtherCalls(){
  for(const method of [desktop.confirmPersonalChatNative,desktop.readPersonalChatStatusNative,desktop.requestPersonalChatStopNative,
    desktop.readPersonalMemoryListNative,desktop.readPersonalMemoryDetailNative,desktop.previewPersonalChatWithMemoryNative,desktop.confirmPersonalChatWithMemoryNative])
    expect(method).not.toHaveBeenCalled();
}
beforeEach(()=>{
  vi.resetAllMocks();
  vi.mocked(desktop.previewPersonalChatNative).mockImplementation(async q=>plan(q));
  vi.mocked(desktop.confirmPersonalChatNative).mockImplementation(async q=>completed(q));
});
describe("待办到普通个人对话：显式采用可编辑草稿",()=>{
  it("即使空草稿也先展示，不自动填入；采用后还能编辑，原预览和独立同意仍是必需",async()=>{
    const p=panel(proposal);
    expect(screen.getByRole("region",{name:"待办问题草稿"})).toBeVisible();
    expect(input()).toHaveValue("");expect(role()).toHaveValue("");
    expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();noOtherCalls();
    fireEvent.click(button(adopt));
    expect(input()).toHaveValue(question);expect(role()).toHaveValue("organizer");
    expect(p.onTodoDraftConsumed).toHaveBeenCalledTimes(1);expect(p.onTodoDraftConsumed).toHaveBeenCalledWith(1);
    expect(screen.queryByRole("region",{name:"待办问题草稿"})).toBeNull();
    // 父若尚未清除同一提案，也不再次采用。
    p.offer(proposal);expect(screen.queryByRole("button",{name:replace})).toBeNull();
    expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();noOtherCalls();
    const edited=question+"\n我有一小时。";setQuestion(edited);await review();
    expect(desktop.previewPersonalChatNative).toHaveBeenCalledTimes(1);expect(desktop.previewPersonalChatNative).toHaveBeenCalledWith({role:"organizer",question:edited});
    expect(button(confirm)).toBeDisabled();noOtherCalls();
    fireEvent.click(consent());fireEvent.click(button(confirm));await screen.findByText("原替身回答");
    expect(desktop.confirmPersonalChatNative).toHaveBeenCalledTimes(1);
    expect(desktop.confirmPersonalChatNative).toHaveBeenCalledWith(expect.objectContaining({role:"organizer",question:edited,allow_model_send:true}));
    expect(Object.keys(vi.mocked(desktop.confirmPersonalChatNative).mock.calls[0][0]).sort()).toEqual(
      ["allow_model_send","chat_id","created_at","question","review_digest","role","run_id","valid_until"].sort());
  });

  it("有旧问题和已勾选的发送计划时保留不改；只有新一份明确替换才清除旧计划与同意",async()=>{
    const p=panel();setRole("explorer");setQuestion(original);await review();fireEvent.click(consent());
    p.offer(proposal);expect(input()).toHaveValue(original);expect(role()).toHaveValue("explorer");
    expect(consent()).toBeChecked();expect(button(confirm)).toBeEnabled();
    fireEvent.click(button("保留当前问题"));
    expect(p.onTodoDraftConsumed).toHaveBeenCalledTimes(1);expect(p.onTodoDraftConsumed).toHaveBeenCalledWith(1);
    expect(consent()).toBeChecked();expect(button(confirm)).toBeEnabled();expect(input()).toHaveValue(original);
    p.offer({serial:2,question});expect(button(replace)).toBeEnabled();fireEvent.click(button(replace));
    expect(input()).toHaveValue(question);expect(role()).toHaveValue("organizer");
    expect(screen.queryByRole("button",{name:confirm})).toBeNull();expect(screen.queryByLabelText("我同意仅发送本次问题给上述模型")).toBeNull();
    expect(p.onTodoDraftConsumed.mock.calls).toEqual([[1],[2]]);
    expect(desktop.previewPersonalChatNative).toHaveBeenCalledTimes(1);noOtherCalls();
    await review();expect(desktop.previewPersonalChatNative).toHaveBeenLastCalledWith({role:"organizer",question});expect(button(confirm)).toBeDisabled();
  });

  it("父级拒绝已失效的提案时，替换和保留都不得清除原计划或消费本地草稿",async()=>{
    const p=panel();setRole("explorer");setQuestion(original);await review();fireEvent.click(consent());
    p.offer(proposal);p.onTodoDraftConsumed.mockReturnValueOnce(false).mockReturnValueOnce(false);
    fireEvent.click(button(replace));expect(input()).toHaveValue(original);expect(role()).toHaveValue("explorer");
    expect(consent()).toBeChecked();expect(button(confirm)).toBeEnabled();expect(button(replace)).toBeVisible();
    fireEvent.click(button("保留当前问题"));expect(input()).toHaveValue(original);expect(consent()).toBeChecked();
    expect(button(confirm)).toBeEnabled();expect(button(replace)).toBeVisible();
    expect(p.onTodoDraftConsumed.mock.calls).toEqual([[1],[1]]);
    expect(desktop.previewPersonalChatNative).toHaveBeenCalledTimes(1);noOtherCalls();
  });

  it("仅已选角色也必须明确替换；较新提案只采用最新原编号",()=>{
    const p=panel();setRole("explorer");p.offer(proposal);
    p.offer({serial:2,question:"最新这一条待办的草稿"});expect(role()).toHaveValue("explorer");expect(input()).toHaveValue("");
    fireEvent.click(button(replace));
    expect(input()).toHaveValue("最新这一条待办的草稿");expect(role()).toHaveValue("organizer");
    expect(p.onTodoDraftConsumed).toHaveBeenCalledTimes(1);expect(p.onTodoDraftConsumed).toHaveBeenCalledWith(2);
    p.offer(proposal);expect(screen.queryByRole("button",{name:replace})).toBeNull();
    expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();noOtherCalls();
  });

  it("预览和发送尚在等待时不改变原问题，回执未知后仍需人工核对原编号",async()=>{
    const p=panel();setRole("organizer");setQuestion(original);
    let finishPreview!:(p:NativePersonalChatPreview)=>void;
    vi.mocked(desktop.previewPersonalChatNative).mockImplementationOnce(()=>new Promise(resolve=>{finishPreview=resolve;}));
    fireEvent.click(button(preview));p.offer(proposal);expect(button(replace)).toBeDisabled();expect(input()).toHaveValue(original);
    await act(async()=>finishPreview(plan({role:"organizer",question:original})));
    expect(input()).toHaveValue(original);expect(button(confirm)).toBeDisabled();
    let finishSend!:(v:NativePersonalChatView)=>void;
    vi.mocked(desktop.confirmPersonalChatNative).mockImplementationOnce(()=>new Promise(resolve=>{finishSend=resolve;}));
    fireEvent.click(consent());fireEvent.click(button(confirm));expect(button(replace)).toBeDisabled();
    expect(screen.getByLabelText("原对话编号（只读核对）")).toHaveValue(id);
    await act(async()=>finishSend({chat_id:id,status:"unconfirmed",review_digest:digest("b")}));
    expect(button(replace)).toBeDisabled();expect(input()).toHaveValue(original);
    expect(p.onTodoDraftConsumed).not.toHaveBeenCalled();
    expect(desktop.readPersonalChatStatusNative).not.toHaveBeenCalled();
    vi.mocked(desktop.readPersonalChatStatusNative).mockResolvedValueOnce({chat_id:id,status:"not_found"});
    fireEvent.click(button("只读核对原对话状态"));await screen.findByText("本次未找到原对话");
    fireEvent.click(button(replace));expect(input()).toHaveValue(question);
    expect(screen.getByLabelText("原对话编号（只读核对）")).toHaveValue(id);
    expect(screen.getByText("本次未找到原对话")).toBeVisible();
    expect(desktop.previewPersonalChatNative).toHaveBeenCalledTimes(1);
    expect(desktop.confirmPersonalChatNative).toHaveBeenCalledTimes(1);
    expect(desktop.readPersonalChatStatusNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalChatStatusNative).toHaveBeenCalledWith(id);
  });

  it("已有普通终态结果和原编号保留，不重发也不清除历史回答",async()=>{
    const p=panel();setRole("organizer");setQuestion(original);await review();fireEvent.click(consent());fireEvent.click(button(confirm));
    await screen.findByText("原替身回答");p.offer(proposal);fireEvent.click(button(replace));
    expect(input()).toHaveValue(question);expect(screen.getByText("原替身回答")).toBeVisible();
    expect(screen.getByLabelText("原对话编号（只读核对）")).toHaveValue(id);
    expect(desktop.previewPersonalChatNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalChatNative).toHaveBeenCalledTimes(1);
    expect(desktop.readPersonalChatStatusNative).not.toHaveBeenCalled();
  });

  it("带记忆模式与父锁均只阻止采用，不重置角色/问题或自动切换模式",()=>{
    const p=panel();setRole("explorer");setQuestion(original);fireEvent.click(button("为本次问题选择一条本机记忆"));
    p.offer(proposal);expect(button(replace)).toBeDisabled();expect(input()).toHaveValue(original);expect(role()).toHaveValue("explorer");
    expect(button("不使用记忆，返回普通对话")).toBeVisible();
    fireEvent.click(button("不使用记忆，返回普通对话"));
    p.offer(proposal,true);expect(button(replace)).toBeDisabled();expect(input()).toHaveValue(original);
    p.offer(proposal,false);expect(button(replace)).toBeEnabled();fireEvent.click(button(replace));
    expect(role()).toHaveValue("organizer");expect(input()).toHaveValue(question);
    expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();noOtherCalls();
  });

  it.each([{serial:0,question},{serial:1.5,question},{serial:1,question:"  \t"},{serial:1,question:"伪\u202e"},{serial:1,question:"报".repeat(2731)}])("不接受无效草稿 %s",value=>{
    const p=panel(value);expect(screen.queryByRole("region",{name:"待办问题草稿"})).toBeNull();expect(input()).toHaveValue("");expect(role()).toHaveValue("");
    expect(p.onTodoDraftConsumed).not.toHaveBeenCalled();expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();noOtherCalls();
  });
});
