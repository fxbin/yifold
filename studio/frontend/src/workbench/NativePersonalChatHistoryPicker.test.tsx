import {beforeEach,describe,expect,it,vi} from "vitest";
import {act,fireEvent,render,screen} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativePersonalChatHistory,NativePersonalChatHistoryItem} from "../desktop/types";
import NativePersonalChatHistoryPicker from "./NativePersonalChatHistoryPicker";

vi.mock("../desktop/client",()=>({desktop:{listPersonalChatHistoryNative:vi.fn(),readPersonalChatConversationNative:vi.fn(),previewPersonalChatContinuationNative:vi.fn(),confirmPersonalChatContinuationNative:vi.fn()}}));
const chat=(c:string)=>"chat_1_"+c.repeat(22),run=(c:string)=>"run_1_"+c.repeat(22),a=chat("a"),b=chat("b"),iso=(n:number)=>new Date(n).toISOString();
let view:NativePersonalChatHistory;
const btn=(s:string)=>screen.getByRole("button",{name:s});
const select=(id:string)=>btn("选择原对话编号："+id);
const row=(c:string,t:string):NativePersonalChatHistoryItem=>({chat_id:chat(c),first_run_id:run(c),role:"explorer",status:"claimed",created_at:t});
function panel(){const onSelect=vi.fn(),v=render(<NativePersonalChatHistoryPicker disabled={false} onSelect={onSelect}/>);return {...v,onSelect};}
async function load(){fireEvent.click(btn("读取本机个人对话记录"));await screen.findByText("本次完整覆盖");}
beforeEach(()=>{
  vi.resetAllMocks();const now=Date.now();
  view={coverage:"complete",items:[row("a",iso(now-1000)),{...row("b",iso(now-2000)),role:"organizer"}],gaps:[]};vi.mocked(desktop.listPersonalChatHistoryNative).mockImplementation(async()=>view);
});
describe("本机个人对话首次领取索引",()=>{
  it("挂载零调用，手点列表仅显示metadata，选择只填编号而不读取原链或发送",async()=>{
    const {onSelect}=panel();expect(desktop.listPersonalChatHistoryNative).not.toHaveBeenCalled();await load();
    expect(desktop.listPersonalChatHistoryNative).toHaveBeenCalledWith();expect(screen.getAllByText("已核对首次领取")).toHaveLength(2);
    expect(screen.getByText(/非运行、结算或续问资格/)).toBeVisible();expect(screen.getByText(a)).toBeVisible();expect(screen.getByText(run("a"))).toBeVisible();
    expect(screen.getByText(/探索助手/)).toBeVisible();expect(screen.getByText(/日程整理助手/)).toBeVisible();fireEvent.click(select(b));
    expect(onSelect).toHaveBeenCalledTimes(1);expect(onSelect).toHaveBeenCalledWith(b);expect(desktop.readPersonalChatConversationNative).not.toHaveBeenCalled();expect(desktop.previewPersonalChatContinuationNative).not.toHaveBeenCalled();expect(desktop.confirmPersonalChatContinuationNative).not.toHaveBeenCalled();
  });
  it("partial/unavailable分别展示固定缺口，绝不把它解释为空索引",async()=>{
    panel();view={coverage:"partial",items:[view.items[0]],gaps:["candidate_unverified","output_limit"]};fireEvent.click(btn("读取本机个人对话记录"));
    expect(await screen.findByText("部分覆盖，仍可能存在未展示记录")).toBeVisible();expect(screen.getByText(/有候选的首次领取无法核对/)).toBeVisible();
    expect(screen.getByText(/最多展示24项/)).toBeVisible();view={coverage:"unavailable",items:[],gaps:["root_unavailable"]};fireEvent.click(btn("重新读取本机个人对话记录"));
    expect(await screen.findByText("本机记录暂不可核对，不能当成没有对话")).toBeVisible();expect(screen.queryByText(/没有可展示的首次领取记录/)).toBeNull();expect(screen.queryByRole("button",{name:/选择原对话编号：/})).toBeNull();
  });
  it("确认完整空索引不伪造会话",async()=>{
    view={coverage:"complete",items:[],gaps:[]};panel();await load();expect(screen.getByText(/没有可展示的首次领取记录/)).toBeVisible();
  });
  it.each(["unknown list key","question","answer","proof","unknown role","unknown state","bad chat","bad run","bad date","future","nonUTC","duplicate chat","duplicate run","order","tie order","unknown gap","duplicate gap","complete gap","partial no gap","unavailable items","too many"])("拒绝异常DTO %s 且不渲染记录",async key=>{
    const r=view.items[0];switch(key){
      case "unknown list key":Object.assign(view,{body:"恶意正文"});break;case "question":Object.assign(r,{question:"恶意正文"});break;case "answer":Object.assign(r,{answer:"恶意正文"});break;case "proof":Object.assign(r,{review_digest:"恶意正文"});break;
      case "unknown role":Object.assign(r,{role:"coding"});break;case "unknown state":Object.assign(r,{status:"running"});break;case "bad chat":r.chat_id="../secret";break;case "bad run":r.first_run_id="run_x";break;
      case "bad date":r.created_at="2026-02-30T00:00:00Z";break;case "future":r.created_at=iso(Date.now()+60000);break;case "nonUTC":r.created_at="2026-01-01T00:00:00+08:00";break;
      case "duplicate chat":view.items[1].chat_id=r.chat_id;break;case "duplicate run":view.items[1].first_run_id=r.first_run_id;break;case "order":view.items.reverse();break;case "tie order":view.items[1].created_at=r.created_at;view.items.reverse();break;
      case "unknown gap":view.coverage="partial";Object.assign(view,{gaps:["恶意正文"]});break;case "duplicate gap":view.coverage="partial";view.gaps=["changed","changed"];break;
      case "complete gap":view.gaps=["changed"];break;case "partial no gap":view.coverage="partial";break;
      case "unavailable items":view.coverage="unavailable";view.gaps=["root_unavailable"];break;case "too many":view.items=Array.from({length:25},(_,i)=>row(String.fromCharCode(65+i),iso(Date.now()-1000-i)));break;
    }
    const {onSelect}=panel();fireEvent.click(btn("读取本机个人对话记录"));expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");expect(screen.queryByRole("button",{name:/选择原对话编号：/})).toBeNull();expect(screen.queryByText("恶意正文")).toBeNull();expect(onSelect).not.toHaveBeenCalled();
  });
  it("纳秒时间精确排序（同毫秒时按实际纳秒，真正相同再按编号）",async()=>{
    view.items=[row("b","2026-01-01T00:00:00.000000002Z"),row("a","2026-01-01T00:00:00.000000001Z")];panel();await load();expect(select(b)).toBeVisible();expect(select(a)).toBeVisible();
    view.items=[row("a","2026-01-01T00:00:00.000000002Z"),row("b","2026-01-01T00:00:00.000000002Z")];fireEvent.click(btn("重新读取本机个人对话记录"));await screen.findByText("本次完整覆盖");expect(select(a)).toBeVisible();
  });
  it("同次并发点击仅一次请求；禁用期间迟到结果丢弃，恢复后仍需手点",async()=>{
    let finish!:(v:NativePersonalChatHistory)=>void;vi.mocked(desktop.listPersonalChatHistoryNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const v=panel();fireEvent.click(btn("读取本机个人对话记录"));fireEvent.click(btn("读取本机个人对话记录"));expect(desktop.listPersonalChatHistoryNative).toHaveBeenCalledTimes(1);
    v.rerender(<NativePersonalChatHistoryPicker disabled onSelect={v.onSelect}/>);await act(async()=>finish(view));expect(screen.queryByText(a)).toBeNull();expect(btn("读取本机个人对话记录")).toBeDisabled();
    v.rerender(<NativePersonalChatHistoryPicker disabled={false} onSelect={v.onSelect}/>);expect(screen.queryByText(a)).toBeNull();expect(desktop.listPersonalChatHistoryNative).toHaveBeenCalledTimes(1);
    await load();expect(select(a)).toBeEnabled();expect(desktop.listPersonalChatHistoryNative).toHaveBeenCalledTimes(2);
  });
  it("短暂禁用保留已经完整核对的索引，但不可选择或自动读取，恢复后可明确选择",async()=>{
    const v=panel();await load();v.rerender(<NativePersonalChatHistoryPicker disabled onSelect={v.onSelect}/>);
    expect(screen.getByText(a)).toBeVisible();expect(select(a)).toBeDisabled();expect(btn("重新读取本机个人对话记录")).toBeDisabled();
    fireEvent.click(select(a));expect(v.onSelect).not.toHaveBeenCalled();v.rerender(<NativePersonalChatHistoryPicker disabled={false} onSelect={v.onSelect}/>);
    expect(select(a)).toBeEnabled();fireEvent.click(select(a));expect(v.onSelect).toHaveBeenCalledWith(a);expect(desktop.listPersonalChatHistoryNative).toHaveBeenCalledTimes(1);
  });
  it("刷新时旧列表立即清除；RPC失败不保留可选旧数据；可再次手动读取",async()=>{
    panel();await load();expect(select(a)).toBeEnabled();let reject!:(e:Error)=>void;vi.mocked(desktop.listPersonalChatHistoryNative).mockImplementationOnce(()=>new Promise((_,r)=>{reject=r;}));
    fireEvent.click(btn("重新读取本机个人对话记录"));expect(screen.queryByRole("button",{name:/选择原对话编号：/})).toBeNull();await act(async()=>reject(new Error()));expect(await screen.findByRole("alert")).toHaveTextContent("仍可手动输入");
    await load();expect(select(a)).toBeEnabled();
  });
  it("卸载后的迟到索引不会出现于新组件实例",async()=>{
    let finish!:(v:NativePersonalChatHistory)=>void;vi.mocked(desktop.listPersonalChatHistoryNative).mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    const v=panel();fireEvent.click(btn("读取本机个人对话记录"));v.unmount();panel();await act(async()=>finish(view));expect(screen.queryByText(a)).toBeNull();expect(desktop.listPersonalChatHistoryNative).toHaveBeenCalledTimes(1);
  });
});
