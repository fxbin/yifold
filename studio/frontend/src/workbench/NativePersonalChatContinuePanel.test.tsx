import {beforeEach,describe,it,expect,vi} from "vitest";
import {act,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativePersonalChatConversationView,NativePersonalChatContinuationPreview,NativePersonalChatTurnView} from "../desktop/types";
import NativePersonalChatContinuePanel from "./NativePersonalChatContinuePanel";
vi.mock("../desktop/client",()=>({desktop:{readPersonalChatConversationNative:vi.fn(),previewPersonalChatContinuationNative:vi.fn(),confirmPersonalChatContinuationNative:vi.fn(),readPersonalChatTurnStatusNative:vi.fn(),requestPersonalChatTurnStopNative:vi.fn()}}));
const chat="chat_1_"+"a".repeat(22),otherChat="chat_2_"+"a".repeat(22),run=(c:string)=>"run_1_"+c.repeat(22),first=run("a"),tail=run("b"),next=run("c"),sha=(c:string)=>"sha256:"+c.repeat(64),question="  新的问题\n\t";
const historyIntro="以下本会话前情供背景参考，由上一任务的事件投影生成：\n",iso=(n:number)=>new Date(n).toISOString();
let conversation:NativePersonalChatConversationView,plan:NativePersonalChatContinuationPreview,result:NativePersonalChatTurnView;
const request={chat_id:chat,tail_run_id:tail,question};
const btn=(s:string)=>screen.getByRole("button",{name:s});
const input=(s:string,value:string)=>fireEvent.change(screen.getByLabelText(s),{target:{value}});
function panel(){const onActiveChange=vi.fn(),v=render(<NativePersonalChatContinuePanel onActiveChange={onActiveChange}/>);input("续问原对话编号",chat);return {...v,onActiveChange};}
async function read(){fireEvent.click(btn("读取原个人对话历史"));await screen.findByText("已核验的原对话");}
async function prepare(){input("本次续问",question);fireEvent.click(btn("预览续问发送计划"));await screen.findByText("本次续问发送计划");}
const agree=()=>{fireEvent.click(screen.getByLabelText("我同意发送上述完整原对话历史"));fireEvent.click(screen.getByLabelText("我同意本次向上述模型发送续问"));};
function send(){agree();fireEvent.click(btn("确认发送一次续问"));}
beforeEach(()=>{
  vi.resetAllMocks();const now=Date.now(),t:NativePersonalChatTurnView={chat_id:chat,run_id:first,status:"completed",role:"explorer",question:"  第一个问题\n",answer:"原答案 <b>文本</b>\n",review_digest:sha("a"),provider_id:"fake-provider",model:"fake-model",protocol:"openai-chat-completions",verification:"synthetic",usage:{prompt_tokens:30,completion_tokens:20,total_tokens:50}};
  const t2:NativePersonalChatTurnView={...t,run_id:tail,review_digest:sha("b"),previous_run_id:first,history_digest:sha("c"),question:"第二问",answer:"第二答"};
  conversation={chat_id:chat,status:"verified",role:"explorer",tail_run_id:tail,history_digest:sha("d"),turns:[t,t2]};
  plan={...request,status:"reviewable",role:"explorer",run_id:next,history_digest:sha("d"),history_turns:2,history_text:historyIntro+JSON.stringify({history:conversation.turns.map(t=>({question:t.question,answer:t.answer}))}),provider_id:t.provider_id,model:t.model,protocol:t.protocol,
    endpoint_origin:"http://127.0.0.1:1234",endpoint_digest:sha("e"),admission_mode:"required",admission_state:"admitted",credential_status:"not_checked",max_requests:1,max_input_tokens:24000,max_prompt_tokens:12000,max_output_tokens:4000,max_wall_seconds:180,max_cost_usd:0,created_at:iso(now-1000),valid_until:iso(now+299000),review_digest:sha("f")};
  result={...t2,run_id:next,previous_run_id:tail,history_digest:sha("d"),question,answer:"新回答 <script>文本</script>",review_digest:sha("f")};
  vi.mocked(desktop.readPersonalChatConversationNative).mockImplementation(async()=>conversation);vi.mocked(desktop.previewPersonalChatContinuationNative).mockImplementation(async()=>plan);vi.mocked(desktop.confirmPersonalChatContinuationNative).mockImplementation(async()=>result);
  vi.mocked(desktop.readPersonalChatTurnStatusNative).mockResolvedValue({chat_id:chat,run_id:next,status:"not_found"});vi.mocked(desktop.requestPersonalChatTurnStopNative).mockResolvedValue({chat_id:chat,run_id:next,review_digest:sha("f"),status:"stopping"});
});
describe("原个人对话续问",()=>{
  it("无mount读取；原chat/tail明确历史，双独立同意后新run一次发送；完整Q/A正义和纯文本",async()=>{
    const {container,onActiveChange}=panel();expect(desktop.readPersonalChatConversationNative).not.toHaveBeenCalled();await read();
    expect(desktop.readPersonalChatConversationNative).toHaveBeenCalledWith(chat);expect(screen.getByText(/当前可续尾轮/)).toHaveTextContent(tail);expect(desktop.previewPersonalChatContinuationNative).not.toHaveBeenCalled();
    await prepare();expect(desktop.previewPersonalChatContinuationNative).toHaveBeenCalledWith(request);expect(screen.getByText(/以下本会话前情供背景参考/)).toHaveTextContent("第二答");
    expect(btn("确认发送一次续问")).toBeDisabled();fireEvent.click(screen.getByLabelText("我同意发送上述完整原对话历史"));expect(btn("确认发送一次续问")).toBeDisabled();
    fireEvent.click(screen.getByLabelText("我同意本次向上述模型发送续问"));fireEvent.click(btn("确认发送一次续问"));await screen.findByText("原续问已结算");
    expect(desktop.confirmPersonalChatContinuationNative).toHaveBeenCalledWith({...request,run_id:next,history_digest:sha("d"),review_digest:sha("f"),created_at:plan.created_at,valid_until:plan.valid_until,allow_model_send:true,allow_history_send:true});
    expect(onActiveChange.mock.calls).toEqual([[true],[false]]);expect(container.querySelector("script")).toBeNull();expect(container.querySelector("b")).toBeNull();
    expect(screen.queryByRole("button",{name:"确认发送一次续问"})).toBeNull();expect(desktop.readPersonalChatConversationNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalChatTurnStatusNative).not.toHaveBeenCalled();
  });
  it("第五轮达到历史上限仍可查看已核验5轮，但无续问入口",async()=>{
    const turns=[...conversation.turns];for(const c of ["c","d","e"]){const previous=turns[turns.length-1];turns.push({...previous,run_id:run(c),previous_run_id:previous.run_id,history_digest:sha(c),review_digest:sha("f")});}
    conversation={chat_id:chat,status:"blocked",role:"explorer",reason:"history_limit",turns};panel();await read();expect(screen.getByRole("alert")).toHaveTextContent("历史超出本次限制");expect(screen.queryByLabelText("本次续问")).toBeNull();expect(desktop.previewPersonalChatContinuationNative).not.toHaveBeenCalled();
  });
  it.each(["wrong chat","fork","wrong tail","mixed role","missing usage","unknown tail"])("坏链 %s 不提供续问",async key=>{
    if(key==="wrong chat")conversation.chat_id=otherChat;if(key==="fork")conversation.turns[1].previous_run_id=run("e");if(key==="wrong tail")conversation.tail_run_id=first;
    if(key==="mixed role")conversation.turns[1].role="organizer";if(key==="missing usage")delete conversation.turns[1].usage;if(key==="unknown tail"){conversation.turns[1].status="unconfirmed";delete conversation.turns[1].answer;}
    panel();fireEvent.click(btn("读取原个人对话历史"));expect(await screen.findByRole("alert")).toHaveTextContent("无法完整核对");expect(screen.queryByLabelText("本次续问")).toBeNull();
  });
  it("超历史预算明确阻断，不裁剪文本或给发送入口",async()=>{
    const {run_id,review_digest,created_at,valid_until,history_text,...p}=plan;plan={...p,status:"blocked",reason:"invalid_budget"};
    panel();await read();await prepare();expect(screen.getByRole("alert")).toHaveTextContent("完整历史及新问题无法");expect(screen.queryByRole("button",{name:"确认发送一次续问"})).toBeNull();
  });
  it.each(["history digest","truncated","changed Q/A","wrong order","extra property","missing prefix","wrong tail","same run","provider","model","protocol","role","over budget"])("错发送预览 %s，不能确认",async key=>{
    if(key==="history digest")plan.history_digest=sha("e");if(key==="truncated")plan.history_text=historyIntro+JSON.stringify({history:[{question:conversation.turns[0].question,answer:conversation.turns[0].answer}]});
    if(key==="changed Q/A")plan.history_text=historyIntro+JSON.stringify({history:conversation.turns.map(t=>({question:t.question,answer:"修改"}))});
    if(key==="wrong order")plan.history_text=historyIntro+JSON.stringify({history:[...conversation.turns].reverse().map(t=>({question:t.question,answer:t.answer}))});
    if(key==="extra property")plan.history_text=historyIntro+JSON.stringify({history:conversation.turns.map(t=>({question:t.question,answer:t.answer,extra:"其他资料"}))});
    if(key==="missing prefix")plan.history_text=plan.history_text!.slice(historyIntro.length);if(key==="wrong tail")plan.tail_run_id=first;if(key==="same run")plan.run_id=tail;
    if(key==="provider")plan.provider_id="other-provider";if(key==="model")plan.model="other-model";if(key==="protocol")plan.protocol="anthropic-messages";if(key==="role")plan.role="organizer";if(key==="over budget")plan.max_output_tokens=4001;
    panel();await read();input("本次续问",question);fireEvent.click(btn("预览续问发送计划"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对完整原对话");expect(screen.queryByRole("button",{name:"确认发送一次续问"})).toBeNull();expect(desktop.confirmPersonalChatContinuationNative).not.toHaveBeenCalled();
  });
  it("尾轮变化后的blocked允许无原角色可核，不发送，切换chat清除旧问题草稿",async()=>{
    const {run_id,review_digest,created_at,valid_until,history_text,history_digest,history_turns,...p}=plan;plan={...p,status:"blocked",reason:"history_invalid",role:"" as NativePersonalChatContinuationPreview["role"]};
    panel();await read();await prepare();expect(screen.getByRole("alert")).toHaveTextContent("原对话链无法完整核验");expect(screen.queryByRole("button",{name:"确认发送一次续问"})).toBeNull();
    input("续问原对话编号",otherChat);input("续问原对话编号",chat);await read();expect(screen.getByLabelText("本次续问")).toHaveValue("");
  });
  it("编辑新问题清掉旧两项同意，不自动发起预览",async()=>{
    panel();await read();await prepare();agree();expect(btn("确认发送一次续问")).toBeEnabled();input("本次续问","不同内容");expect(screen.queryByRole("button",{name:"确认发送一次续问"})).toBeNull();expect(desktop.previewPersonalChatContinuationNative).toHaveBeenCalledTimes(1);
  });
  it("Send长等待中Stop仅原chat+newrun+proof，可信终态才释放父锁",async()=>{
    let finish!:(v:NativePersonalChatTurnView)=>void;vi.mocked(desktop.confirmPersonalChatContinuationNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const {onActiveChange}=panel();await read();await prepare();send();expect(onActiveChange.mock.calls).toEqual([[true]]);fireEvent.click(btn("请求停止原续问"));
    await screen.findByText(/已核对本次停止请求/);expect(desktop.requestPersonalChatTurnStopNative).toHaveBeenCalledWith({chat_id:chat,run_id:next,review_digest:sha("f")});
    expect(onActiveChange.mock.calls).toEqual([[true]]);await act(async()=>finish({chat_id:chat,run_id:next,status:"unconfirmed",previous_run_id:tail,history_digest:sha("d")}));
    expect(onActiveChange.mock.calls).toEqual([[true],[false]]);expect(btn("读取原个人对话历史")).toBeDisabled();expect(desktop.readPersonalChatTurnStatusNative).not.toHaveBeenCalled();
  });
  it("unknown新run只许精确冷读，旧尾回答不能当成本次完成；核实完成后才可手动读取新尾",async()=>{
    vi.mocked(desktop.confirmPersonalChatContinuationNative).mockResolvedValueOnce({chat_id:chat,run_id:next,status:"unconfirmed"});
    panel();await read();await prepare();send();expect(await screen.findByRole("alert")).toHaveTextContent("尚未确认");expect(btn("读取原个人对话历史")).toBeDisabled();
    vi.mocked(desktop.readPersonalChatTurnStatusNative).mockResolvedValueOnce(conversation.turns[1]);fireEvent.click(btn("只读核对原续问状态"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(btn("读取原个人对话历史")).toBeDisabled();
    vi.mocked(desktop.readPersonalChatTurnStatusNative).mockResolvedValueOnce(result);fireEvent.click(btn("只读核对原续问状态"));await screen.findByText("原续问已结算");
    expect(desktop.readPersonalChatTurnStatusNative).toHaveBeenLastCalledWith({chat_id:chat,run_id:next});expect(btn("读取原个人对话历史")).toBeEnabled();expect(desktop.readPersonalChatConversationNative).toHaveBeenCalledTimes(1);
  });
  it("传输异常维持父锁和两原号，错号/读取失败不解除，Stop结果不等于结束",async()=>{
    vi.mocked(desktop.confirmPersonalChatContinuationNative).mockRejectedValueOnce(new Error());const {onActiveChange}=panel();await read();await prepare();send();expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");
    expect(onActiveChange.mock.calls).toEqual([[true]]);expect(screen.getByLabelText("原续问运行编号（只读核对）")).toBeDisabled();input("原续问运行编号（只读核对）",tail);expect(screen.getByLabelText("原续问运行编号（只读核对）")).toHaveValue(next);
    vi.mocked(desktop.readPersonalChatTurnStatusNative).mockResolvedValueOnce({chat_id:chat,run_id:tail,status:"not_found"});fireEvent.click(btn("只读核对原续问状态"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(onActiveChange.mock.calls).toEqual([[true]]);
    fireEvent.click(btn("请求停止原续问"));await screen.findByText(/已核对本次停止请求/);expect(onActiveChange.mock.calls).toEqual([[true]]);
    fireEvent.click(btn("只读核对原续问状态"));await screen.findByText("本次未找到原续问");expect(onActiveChange.mock.calls).toEqual([[true],[false]]);expect(btn("读取原个人对话历史")).toBeDisabled();
  });
  it("重开后原chat+run冷读live需先锁父，停止后再明确冷读非live方解锁",async()=>{
    const {onActiveChange}=panel();input("续问原对话编号（只读核对）",chat);input("原续问运行编号（只读核对）",next);
    vi.mocked(desktop.readPersonalChatTurnStatusNative).mockResolvedValueOnce({chat_id:chat,run_id:next,review_digest:sha("f"),status:"running"});fireEvent.click(btn("只读核对原续问状态"));await screen.findByText("当前宿主有前台续问调用");
    expect(onActiveChange.mock.calls).toEqual([[true]]);fireEvent.click(btn("请求停止原续问"));await screen.findByText(/已核对本次停止请求/);
    vi.mocked(desktop.readPersonalChatTurnStatusNative).mockResolvedValueOnce(result);fireEvent.click(btn("只读核对原续问状态"));await screen.findByText("原续问已结算");expect(onActiveChange.mock.calls).toEqual([[true],[false]]);
  });
  it.each(["history digest","previous run","wrong run","wrong question","missing usage","unknown answer"])("不可信续问回执 %s 不能结算或解锁",async key=>{
    if(key==="history digest")result.history_digest=sha("e");if(key==="previous run")result.previous_run_id=first;if(key==="wrong run")result.run_id=tail;if(key==="wrong question")result.question="不同问题";if(key==="missing usage")delete result.usage;if(key==="unknown answer")result.status="unconfirmed";
    const {onActiveChange}=panel();await read();await prepare();send();expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(screen.queryByText("原续问已结算")).toBeNull();expect(onActiveChange.mock.calls).toEqual([[true]]);
  });
  it("旧组件迟到历史/预览不会污染新作用域",async()=>{
    let finish!:(v:NativePersonalChatContinuationPreview)=>void;vi.mocked(desktop.previewPersonalChatContinuationNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const v=panel();await read();input("本次续问",question);fireEvent.click(btn("预览续问发送计划"));v.unmount();panel();await act(async()=>finish(plan));expect(screen.queryByRole("button",{name:"确认发送一次续问"})).toBeNull();
  });
});
