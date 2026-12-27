import {beforeEach,describe,it,expect,vi} from "vitest";
import {act,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativePersonalChatPreview,NativePersonalChatView} from "../desktop/types";
import NativePersonalChatPanel from "./NativePersonalChatPanel";

vi.mock("../desktop/client",()=>({desktop:{previewPersonalChatNative:vi.fn(),confirmPersonalChatNative:vi.fn(),readPersonalChatStatusNative:vi.fn(),requestPersonalChatStopNative:vi.fn()}}));
const id="chat_1_"+"a".repeat(22),other="chat_2_"+"d".repeat(22),rid="run_1_"+"b".repeat(22),sha=(c:string)=>"sha256:"+c.repeat(64),question="  今天\t如何规划？\n ";
const q={role:"organizer" as const,question},iso=(n:number)=>new Date(n).toISOString();
let plan:NativePersonalChatPreview,view:NativePersonalChatView;
const btn=(s:string)=>screen.getByRole("button",{name:s});
const input=(s:string,v:string)=>fireEvent.change(screen.getByLabelText(s),{target:{value:v}});
const approve=()=>fireEvent.click(screen.getByLabelText("我同意仅发送本次问题给上述模型"));
function panel(){const onActiveChange=vi.fn(),v=render(<NativePersonalChatPanel onActiveChange={onActiveChange}/>);return {...v,onActiveChange};}
function fill(){input("个人助手角色","organizer");input("本次问题",question);}
async function preview(){fireEvent.click(btn("预览个人对话发送计划"));await screen.findByText("本机模型发送计划");}
function send(){approve();fireEvent.click(btn("确认发送一次个人对话"));}
beforeEach(()=>{
  vi.resetAllMocks();const now=Date.now();plan={...q,status:"reviewable",chat_id:id,run_id:rid,provider_id:"synthetic-provider",model:"synthetic-model",protocol:"openai-chat-completions",endpoint_origin:"http://127.0.0.1:1234",endpoint_digest:sha("a"),
    admission_mode:"required",admission_state:"admitted",credential_status:"not_checked",max_requests:1,max_input_tokens:24000,max_prompt_tokens:12000,max_output_tokens:4000,max_wall_seconds:180,max_cost_usd:0,created_at:iso(now-1000),valid_until:iso(now+299000),review_digest:sha("b")};
  view={chat_id:id,run_id:rid,status:"completed",role:q.role,question,review_digest:sha("b"),answer:"替身回答 <script>demo</script>\n第二行",provider_id:plan.provider_id,model:plan.model,protocol:plan.protocol,verification:"synthetic",usage:{prompt_tokens:30,completion_tokens:10,total_tokens:40}};
  vi.mocked(desktop.previewPersonalChatNative).mockImplementation(async()=>plan);vi.mocked(desktop.confirmPersonalChatNative).mockImplementation(async()=>view);
  vi.mocked(desktop.requestPersonalChatStopNative).mockResolvedValue({chat_id:id,review_digest:sha("b"),status:"stopping"});vi.mocked(desktop.readPersonalChatStatusNative).mockResolvedValue({chat_id:id,status:"not_found"});
});
describe("原生个人对话明确一次发送",()=>{
  it("无mount读取；明确角色/原问题/计划/同意，一次确认精确chat+run，回答纯文本且合成标签明确",async()=>{
    const {container,onActiveChange}=panel();expect(btn("预览个人对话发送计划")).toBeDisabled();expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();
    fill();expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();await preview();expect(desktop.previewPersonalChatNative).toHaveBeenCalledWith(q);
    expect(btn("确认发送一次个人对话")).toBeDisabled();expect(screen.getByText(/未设置美元上限/)).toBeVisible();expect(desktop.confirmPersonalChatNative).not.toHaveBeenCalled();
    send();await screen.findByText("本次回答");expect(desktop.confirmPersonalChatNative).toHaveBeenCalledWith({...q,chat_id:id,run_id:rid,created_at:plan.created_at,valid_until:plan.valid_until,review_digest:sha("b"),allow_model_send:true});
    expect(screen.getByText(/合成替身验证/)).toBeVisible();expect(container.querySelector("script")).toBeNull();expect(screen.getByText(/实际在档 Token/)).toHaveTextContent("合计 40");
    expect(onActiveChange.mock.calls).toEqual([[true],[false]]);expect(btn("预览个人对话发送计划")).toBeDisabled();expect(desktop.readPersonalChatStatusNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalChatNative).toHaveBeenCalledTimes(1);
  });
  it("physical类型的合成UI夹具展示物理核验标签，不冒充synthetic",async()=>{
    view.verification="physical";panel();fill();await preview();send();await screen.findByText("本次回答");expect(screen.getByText(/实际模型返回/)).toBeVisible();expect(screen.queryByText(/合成替身验证/)).toBeNull();
  });
  it("缺模型配置只显示真实阻断，无发送或隐式准入请求",async()=>{
    plan={...q,status:"blocked",reason:"missing_connector",credential_status:"not_checked",max_cost_usd:0};panel();fill();await preview();
    expect(await screen.findByRole("alert")).toHaveTextContent("没有用户级模型连接配置");expect(screen.queryByRole("button",{name:"确认发送一次个人对话"})).toBeNull();expect(desktop.confirmPersonalChatNative).not.toHaveBeenCalled();
  });
  it("已配置但无效的连接可准确展示安全来源及阻断，不给发送入口",async()=>{
    const {chat_id,run_id,created_at,valid_until,review_digest,...p}=plan;plan={...p,status:"blocked",reason:"invalid_connector",admission_state:undefined};
    panel();fill();await preview();expect(await screen.findByRole("alert")).toHaveTextContent("用户级连接配置无法核对");expect(screen.getByText("http://127.0.0.1:1234")).toBeVisible();expect(screen.queryByRole("button",{name:"确认发送一次个人对话"})).toBeNull();
  });
  it("已配置但准入拒绝明确阻断",async()=>{
    const {chat_id,run_id,created_at,valid_until,review_digest,...p}=plan;plan={...p,status:"blocked",reason:"admission_required",admission_state:"rejected"};
    panel();fill();await preview();expect(await screen.findByRole("alert")).toHaveTextContent("缺少有效准入");expect(screen.queryByRole("button",{name:"确认发送一次个人对话"})).toBeNull();
  });
  it.each(["","  \n\t","x\u202e","A\u0000B","报".repeat(2731)])("拒绝空白/非法控制/超8192字节",value=>{
    panel();input("个人助手角色","explorer");input("本次问题",value);expect(btn("预览个人对话发送计划")).toBeDisabled();expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();
  });
  it.each(["role","question","ID","run","origin","proof","budget","prompt","output","wall","consent basis","deadline"])("错误计划 %s 禁止发送",async key=>{
    if(key==="role")plan.role="explorer";if(key==="question")plan.question="不同问题";if(key==="ID")plan.chat_id="chat_bad";if(key==="run")plan.run_id="run_bad";
    if(key==="origin")plan.endpoint_origin="https://user@example.org/path";if(key==="proof")plan.review_digest=plan.endpoint_digest;
    if(key==="budget")plan.max_input_tokens=24001;if(key==="prompt")plan.max_prompt_tokens=25000;if(key==="output")plan.max_output_tokens=4001;if(key==="wall")plan.max_wall_seconds=181;
    if(key==="consent basis")plan.admission_state="missing";if(key==="deadline")plan.valid_until=iso(Date.now()-1);
    panel();fill();fireEvent.click(btn("预览个人对话发送计划"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(screen.queryByRole("button",{name:"确认发送一次个人对话"})).toBeNull();
  });
  it("更改角色或原问题立即清除旧计划/同意；不自动发起新的预览",async()=>{
    panel();fill();await preview();approve();input("个人助手角色","explorer");expect(screen.queryByRole("button",{name:"确认发送一次个人对话"})).toBeNull();
    expect(desktop.previewPersonalChatNative).toHaveBeenCalledTimes(1);expect(desktop.confirmPersonalChatNative).not.toHaveBeenCalled();
  });
  it("长调用期间Stop独立且仅原chat ID+proof；直到可信终态才释放父锁",async()=>{
    let finish!:(v:NativePersonalChatView)=>void;vi.mocked(desktop.confirmPersonalChatNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const {onActiveChange}=panel();fill();await preview();send();expect(onActiveChange.mock.calls).toEqual([[true]]);expect(screen.getByLabelText("本次问题")).toBeDisabled();
    fireEvent.click(btn("请求停止原对话"));await screen.findByText(/已核对本次停止请求/);
    expect(desktop.requestPersonalChatStopNative).toHaveBeenCalledWith({chat_id:id,review_digest:sha("b")});expect(onActiveChange.mock.calls).toEqual([[true]]);
    expect(btn("请求停止原对话")).toBeDisabled();expect(screen.queryByText("本次回答")).toBeNull();
    await act(async()=>finish({chat_id:id,status:"unconfirmed",role:q.role,run_id:rid,review_digest:sha("b")}));
    expect(onActiveChange.mock.calls).toEqual([[true],[false]]);expect(screen.queryByText("本次回答")).toBeNull();expect(screen.queryByText(/实际在档 Token/)).toBeNull();expect(desktop.readPersonalChatStatusNative).not.toHaveBeenCalled();
  });
  it("Start传输异常保留原编号与停止能力，错号/读取失败均不解锁，只有同ID可信非live才释放",async()=>{
    vi.mocked(desktop.confirmPersonalChatNative).mockRejectedValueOnce(new Error());const {onActiveChange}=panel();fill();await preview();send();
    expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(onActiveChange.mock.calls).toEqual([[true]]);expect(btn("请求停止原对话")).toBeEnabled();
    expect(screen.getByLabelText("原对话编号（只读核对）")).toBeDisabled();input("原对话编号（只读核对）",other);expect(screen.getByLabelText("原对话编号（只读核对）")).toHaveValue(id);
    vi.mocked(desktop.readPersonalChatStatusNative).mockResolvedValueOnce({chat_id:other,status:"not_found"});fireEvent.click(btn("只读核对原对话状态"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对原对话编号");expect(onActiveChange.mock.calls).toEqual([[true]]);
    vi.mocked(desktop.readPersonalChatStatusNative).mockRejectedValueOnce(new Error());fireEvent.click(btn("只读核对原对话状态"));expect(await screen.findByRole("alert")).toBeVisible();expect(onActiveChange.mock.calls).toEqual([[true]]);
    fireEvent.click(btn("请求停止原对话"));await screen.findByText(/已核对本次停止请求/);expect(onActiveChange.mock.calls).toEqual([[true]]);
    fireEvent.click(btn("只读核对原对话状态"));await screen.findByText("本次未找到原对话");expect(onActiveChange.mock.calls).toEqual([[true],[false]]);expect(desktop.confirmPersonalChatNative).toHaveBeenCalledTimes(1);
  });
  it("重开后凭原chatID手工冷读live锁定，明确Stop+再次手工核对结束才释放",async()=>{
    const {onActiveChange}=panel();input("原对话编号（只读核对）",id);expect(desktop.readPersonalChatStatusNative).not.toHaveBeenCalled();
    vi.mocked(desktop.readPersonalChatStatusNative).mockResolvedValueOnce({chat_id:id,status:"running",review_digest:sha("b")});
    fireEvent.click(btn("只读核对原对话状态"));await screen.findByText("当前宿主有前台模型调用");expect(onActiveChange.mock.calls).toEqual([[true]]);
    fireEvent.click(btn("请求停止原对话"));await screen.findByText(/已核对本次停止请求/);expect(onActiveChange.mock.calls).toEqual([[true]]);
    vi.mocked(desktop.readPersonalChatStatusNative).mockResolvedValueOnce(view);fireEvent.click(btn("只读核对原对话状态"));await screen.findByText("本次回答");
    expect(onActiveChange.mock.calls).toEqual([[true],[false]]);expect(desktop.confirmPersonalChatNative).not.toHaveBeenCalled();
  });
  it.each(["ID","role","question","model","run","proof","usage absent","usage exceeds","total","unknown answer"])("不可信回执 %s 不显示回答或解锁",async key=>{
    if(key==="ID")view.chat_id=other;if(key==="role")view.role="explorer";if(key==="question")view.question="其他";if(key==="model")view.model="其他";if(key==="run")view.run_id="run_3_"+"d".repeat(22);
    if(key==="proof")view.review_digest=sha("e");if(key==="usage absent")delete view.usage;if(key==="usage exceeds")view.usage={prompt_tokens:12001,completion_tokens:10,total_tokens:12011};if(key==="total")view.usage!.total_tokens=41;
    if(key==="unknown answer")view.status="unconfirmed";
    const {onActiveChange}=panel();fill();await preview();send();expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(screen.queryByText("本次回答")).toBeNull();expect(onActiveChange.mock.calls).toEqual([[true]]);
  });
  it("旧实例迟到预览不污染新对话",async()=>{
    let finish!:(v:NativePersonalChatPreview)=>void;vi.mocked(desktop.previewPersonalChatNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const v=panel();fill();fireEvent.click(btn("预览个人对话发送计划"));v.unmount();panel();await act(async()=>finish(plan));expect(screen.queryByRole("button",{name:"确认发送一次个人对话"})).toBeNull();
  });
});
