import {beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativePersonalChatMemoryPreview,NativePersonalChatMemoryReceipt} from "../desktop/types";
import NativePersonalChatMemoryPanel,{type PersonalChatMemoryAttempt} from "./NativePersonalChatMemoryPanel";

vi.mock("../desktop/client",()=>({desktop:{previewPersonalChatMemoryNative:vi.fn(),confirmPersonalChatMemoryNative:vi.fn(),readPersonalMemoryListNative:vi.fn(),readPersonalMemoryDetailNative:vi.fn(),previewPersonalChatContinuationNative:vi.fn(),confirmPersonalChatContinuationNative:vi.fn()}}));
const chat="chat_1_"+"a".repeat(22),run=(c:string)=>"run_1_"+c.repeat(22),first=run("a"),second=run("b"),id="item_1_"+"c".repeat(22),sha=(c:string)=>"sha256:"+c.repeat(64),source=`用户自述 ${chat} / ${first}`;
const q={chat_id:chat,run_id:first,role:"explorer" as const,history_digest:sha("a")},iso=(n:number)=>new Date(n).toISOString();let now:number,preview:NativePersonalChatMemoryPreview,receipt:NativePersonalChatMemoryReceipt;
const btn=(s:string)=>screen.getByRole("button",{name:s});
const select=(id:string)=>fireEvent.change(screen.getByLabelText("选择原对话本人发言"),{target:{value:id}});
function panel(question="  我偏好简洁的日程 。  "){
  const props={chat_id:chat,role:q.role,history_digest:q.history_digest,turns:[{run_id:first,question},{run_id:second,question:"我的目标是每月学习"}],disabled:false,attempts:new Map<string,PersonalChatMemoryAttempt>(),onBusyChange:vi.fn()};
  return {...render(<NativePersonalChatMemoryPanel {...props}/>),props};
}
async function prepare(){fireEvent.click(btn("核对本人自述候选"));await screen.findByText("本机本人自述候选");}
function confirm(){fireEvent.click(screen.getByLabelText("我确认仅将上述本人自述保存到该角色的本机记忆"));fireEvent.click(btn("确认保存本人自述"));}
beforeEach(()=>{
  vi.resetAllMocks();now=Date.now();preview={...q,status:"reviewable",base_digest:sha("b"),record_id:id,review_digest:sha("c"),reviewed_at:iso(now-1000),valid_until:iso(now+299000),candidate:{kind:"preference",text:"我偏好简洁的日程",source,ttl_hours:720}};
  receipt={...q,state:"applied",base_digest:sha("b"),record_id:id,review_digest:sha("c"),new_digest:sha("d"),created_at:iso(now),expires_at:iso(now+720*3600000)};
  vi.mocked(desktop.previewPersonalChatMemoryNative).mockImplementation(async()=>preview);vi.mocked(desktop.confirmPersonalChatMemoryNative).mockImplementation(async()=>receipt);
});
describe("已核对原话的明确本机记忆确认",()=>{
  it("无挂载/选轮读取，预览exact chat/run/role/history，原句/来源/30天和同意后才保存，真实期限不自动查询",async()=>{
    const {props}=panel();expect(btn("核对本人自述候选")).toBeDisabled();select(first);expect(desktop.previewPersonalChatMemoryNative).not.toHaveBeenCalled();
    await prepare();expect(desktop.previewPersonalChatMemoryNative).toHaveBeenCalledWith(q);expect(screen.getByText(new RegExp("用户自述 "+chat))).toBeVisible();expect(screen.getByText(/默认30天/)).toBeVisible();
    expect(btn("确认保存本人自述")).toBeDisabled();expect(desktop.confirmPersonalChatMemoryNative).not.toHaveBeenCalled();confirm();await screen.findByText("本人自述已保存");
    expect(desktop.confirmPersonalChatMemoryNative).toHaveBeenCalledWith({...q,base_digest:sha("b"),record_id:id,review_digest:sha("c"),reviewed_at:preview.reviewed_at,valid_until:preview.valid_until,allow_memory_save:true});
    expect(screen.getByText(/实际创建时间/)).toHaveTextContent(receipt.expires_at!);expect(btn("核对本人自述候选")).toBeDisabled();expect(screen.queryByRole("button",{name:"确认保存本人自述"})).toBeNull();
    expect(desktop.readPersonalMemoryListNative).not.toHaveBeenCalled();expect(desktop.readPersonalMemoryDetailNative).not.toHaveBeenCalled();expect(desktop.previewPersonalChatContinuationNative).not.toHaveBeenCalled();expect(props.onBusyChange.mock.calls).toEqual([[true],[false],[true],[false]]);
  });
  it.each(["history_invalid","not_statement","role_drift","already_reviewed","state_unavailable","limit"] as const)("固定阻断 %s 无可调用保存入口",async reason=>{
    preview={...q,status:"blocked",reason};panel();select(first);fireEvent.click(btn("核对本人自述候选"));expect(await screen.findByRole("alert")).toHaveTextContent("当前不能保存自述");expect(screen.queryByRole("button",{name:"确认保存本人自述"})).toBeNull();expect(desktop.confirmPersonalChatMemoryNative).not.toHaveBeenCalled();
  });
  it.each(["chat","run","role","history","body","kind","source","ttl","record_id","proof","base","expiry","extra","blocked with proof"])("拒绝错误/伪造候选 %s",async k=>{
    if(k==="chat")preview.chat_id="chat_1_"+"x".repeat(22);if(k==="run")preview.run_id=second;if(k==="role")preview.role="organizer";if(k==="history")preview.history_digest=sha("f");
    if(k==="body")preview.candidate!.text="我偏好模型编写的另一句";if(k==="kind")preview.candidate!.kind="intent";if(k==="source")preview.candidate!.source="其他来源";if(k==="ttl")Object.assign(preview.candidate!,{ttl_hours:721});
    if(k==="record_id")preview.record_id="bad";if(k==="proof")preview.review_digest=preview.base_digest;if(k==="base")preview.base_digest="bad";if(k==="expiry")preview.valid_until=iso(now-1);
    if(k==="extra")Object.assign(preview.candidate!,{answer:"模型回答"});if(k==="blocked with proof"){preview.status="blocked";preview.reason="already_reviewed";}
    panel();select(first);fireEvent.click(btn("核对本人自述候选"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对，不会保存");expect(screen.queryByRole("button",{name:"确认保存本人自述"})).toBeNull();expect(desktop.confirmPersonalChatMemoryNative).not.toHaveBeenCalled();
  });
  it.each(["我偏好简洁的日程。另一个限定条件","我偏好简洁的日程？","我偏好简洁的日程！！","我偏好简洁的日程\t附加条件","我偏好简洁的日程\n但是"] )("整句要求，不允许隐去其他字句：%s",async question=>{
    panel(question);select(first);fireEvent.click(btn("核对本人自述候选"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(desktop.confirmPersonalChatMemoryNative).not.toHaveBeenCalled();
  });
  it("纳秒有效期限必须恰好相差5分钟；不同纳秒不当成相等",async()=>{
    preview.reviewed_at=preview.reviewed_at!.replace(/\.\d{3}Z$/,".000000001Z");preview.valid_until=new Date(Date.parse(preview.reviewed_at)+300000).toISOString().replace(/\.\d{3}Z$/,".000000002Z");
    panel();select(first);fireEvent.click(btn("核对本人自述候选"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");
  });
  it("选另轮和返回原轮均不复用预览和同意",async()=>{
    panel();select(first);await prepare();fireEvent.click(screen.getByLabelText("我确认仅将上述本人自述保存到该角色的本机记忆"));select(second);
    expect(screen.queryByRole("button",{name:"确认保存本人自述"})).toBeNull();select(first);expect(screen.queryByRole("button",{name:"确认保存本人自述"})).toBeNull();expect(desktop.confirmPersonalChatMemoryNative).not.toHaveBeenCalled();
  });
  it("未知回执消费原proof，保留原chat/run/record/role，跨选择甚至history digest刷新仍不允许同run重试",async()=>{
    const {props,rerender}=panel();select(first);await prepare();const {new_digest,created_at,expires_at,...u}=receipt;
    vi.mocked(desktop.confirmPersonalChatMemoryNative).mockResolvedValueOnce({...u,state:"unconfirmed"});confirm();await screen.findByText("本人自述结果尚未确认");
    expect(screen.getByText(/原角色：/)).toHaveTextContent(id);expect(btn("核对本人自述候选")).toBeDisabled();
    select(second);select(first);expect(btn("核对本人自述候选")).toBeDisabled();
    rerender(<NativePersonalChatMemoryPanel {...props} history_digest={sha("e")}/>);select(first);expect(btn("核对本人自述候选")).toBeDisabled();
    expect(screen.getByText(/按原记录编号核对/)).toBeVisible();expect(desktop.confirmPersonalChatMemoryNative).toHaveBeenCalledTimes(1);expect(desktop.readPersonalMemoryListNative).not.toHaveBeenCalled();
  });
  it.each(["record","proof","expiry","new base","unknown with body"])("错误回执 %s 不当作已保存，禁止重试",async key=>{
    if(key==="record")receipt.record_id="item_1_"+"z".repeat(22);if(key==="proof")receipt.review_digest=sha("f");if(key==="expiry")receipt.expires_at=iso(now+3600000);if(key==="new base")receipt.new_digest=receipt.base_digest;if(key==="unknown with body")receipt.state="unconfirmed";
    panel();select(first);await prepare();confirm();await screen.findByText("本人自述结果尚未确认");expect(btn("核对本人自述候选")).toBeDisabled();expect(screen.queryByText("本人自述已保存")).toBeNull();
  });
  it("宿主回执Map满1024时不淘汰未知，禁止新保存",()=>{
    const v=panel();for(let i=0;i<1024;i++)v.props.attempts.set("old"+i,{chat_id:chat,run_id:second,role:q.role,record_id:id,state:"unconfirmed"});
    v.rerender(<NativePersonalChatMemoryPanel {...v.props}/>);select(first);expect(btn("核对本人自述候选")).toBeDisabled();expect(screen.getByText(/已达上限/)).toBeVisible();expect(v.props.attempts.size).toBe(1024);expect(desktop.previewPersonalChatMemoryNative).not.toHaveBeenCalled();
  });
  it("旧scope迟到预览不出现新历史编号，不触发保存",async()=>{
    let finish!:(v:NativePersonalChatMemoryPreview)=>void;vi.mocked(desktop.previewPersonalChatMemoryNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const v=panel();select(first);fireEvent.click(btn("核对本人自述候选"));v.rerender(<NativePersonalChatMemoryPanel {...v.props} history_digest={sha("e")}/>);await act(async()=>finish(preview));
    expect(screen.queryByRole("button",{name:"确认保存本人自述"})).toBeNull();expect(desktop.confirmPersonalChatMemoryNative).not.toHaveBeenCalled();
  });
});
