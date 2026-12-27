import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";
import {act,cleanup,fireEvent,render,screen} from "@testing-library/react";
import AttentionHome from "./AttentionHome";
import {desktop} from "../desktop/client";
import type {AttentionView} from "../desktop/types";

vi.mock("../desktop/client",()=>({desktop:{
  readAttention:vi.fn(),nativePersonalTodosAvailable:vi.fn(()=>true),nativePersonalCalendarAvailable:vi.fn(()=>true),
  nativeSignalReviewAvailable:vi.fn(()=>false),nativeDiscoveryReviewAvailable:vi.fn(()=>false),nativeSignalWatchHistoryAvailable:vi.fn(()=>false),
}}));
vi.mock("./NativeTodoPanel",()=>({default:({onApplied}:{onApplied?:(source?:"wait")=>void})=><><button onClick={()=>onApplied?.()}>合成已核待办回执</button><button onClick={()=>onApplied?.("wait")}>合成已核等待创建终态</button></>}));
vi.mock("./NativeCalendarPanel",()=>({default:({onApplied}:{onApplied?:()=>void})=><button onClick={()=>onApplied?.()}>合成已核日程回执</button>}));
function view(title:string):AttentionView{return {at:"2032-01-03T00:00:00Z",agenda:[{id:"item_1_"+"a".repeat(22),title,detail:"合成",status:"today"}],issues:[],opportunities:[],mandates:[],gaps:[]};}
function deferred<T>(){let resolve!:(v:T)=>void; const promise=new Promise<T>(r=>{resolve=r;});return {promise,resolve};}
function mount(onRefresh=vi.fn(async()=>{})){return {onRefresh,...render(<AttentionHome workspace="/synthetic" workflowError={false} runs={[]} instances={[]} onRun={vi.fn()} onWorkflow={vi.fn()} onRefresh={onRefresh}/>)};}

describe("明确已核本机变更后的在场今日关注读取",()=>{
 beforeEach(()=>{vi.clearAllMocks();vi.mocked(desktop.readAttention).mockReset();}); afterEach(cleanup);
 it("only updates the fixed local summary once, not the global workspace refresh",async()=>{
   vi.mocked(desktop.readAttention).mockResolvedValueOnce(view("之前的合成摘要")).mockResolvedValueOnce(view("确认待办后摘要")).mockResolvedValueOnce(view("确认日程后摘要"));
   const {onRefresh}=mount();await screen.findByText("之前的合成摘要");
   await act(async()=>fireEvent.click(screen.getByRole("button",{name:"合成已核待办回执"})));
   expect(await screen.findByText("确认待办后摘要")).toBeVisible();
   expect(desktop.readAttention).toHaveBeenCalledTimes(2);expect(onRefresh).not.toHaveBeenCalled();
   await act(async()=>fireEvent.click(screen.getByRole("button",{name:"合成已核日程回执"})));
   expect(await screen.findByText("确认日程后摘要")).toBeVisible();
   expect(desktop.readAttention).toHaveBeenCalledTimes(3);expect(onRefresh).not.toHaveBeenCalled();
 });
 it("does not retry a failed local read or pretend the prior summary is current",async()=>{
   vi.mocked(desktop.readAttention).mockResolvedValueOnce(view("旧摘要")).mockRejectedValueOnce(new Error("synthetic")).mockResolvedValueOnce(view("用户明确刷新"));
   const {onRefresh}=mount();await screen.findByText("旧摘要");
   await act(async()=>fireEvent.click(screen.getByRole("button",{name:"合成已核待办回执"})));
   expect(await screen.findByRole("alert")).toHaveTextContent(/本机操作已确认.*今日关注/);
   expect(screen.queryByText("旧摘要")).toBeNull();expect(desktop.readAttention).toHaveBeenCalledTimes(2);expect(onRefresh).not.toHaveBeenCalled();
   await act(async()=>fireEvent.click(screen.getByRole("button",{name:"刷新"})));
   expect(await screen.findByText("用户明确刷新")).toBeVisible();expect(onRefresh).toHaveBeenCalledTimes(1);expect(desktop.readAttention).toHaveBeenCalledTimes(3);
 });
 it("coalesces a later confirmed mutation while a local read is outstanding; drops the older response",async()=>{
   const older=deferred<AttentionView>(),next=deferred<AttentionView>();
   vi.mocked(desktop.readAttention).mockResolvedValueOnce(view("初始摘要")).mockReturnValueOnce(older.promise).mockReturnValueOnce(next.promise);
   const {onRefresh}=mount();await screen.findByText("初始摘要");
   await act(async()=>fireEvent.click(screen.getByRole("button",{name:"合成已核待办回执"})));
   expect(desktop.readAttention).toHaveBeenCalledTimes(2);
   await act(async()=>fireEvent.click(screen.getByRole("button",{name:"合成已核日程回执"})));
   expect(desktop.readAttention).toHaveBeenCalledTimes(2);
   await act(async()=>older.resolve(view("不得回显的旧摘要")));
   expect(screen.queryByText("不得回显的旧摘要")).toBeNull();expect(desktop.readAttention).toHaveBeenCalledTimes(3);
   await act(async()=>next.resolve(view("最后已核摘要")));
   expect(await screen.findByText("最后已核摘要")).toBeVisible();expect(onRefresh).not.toHaveBeenCalled();
 });
 it("defers only an exact wait terminal ticket until the actual parent owner releases",async()=>{
   vi.mocked(desktop.readAttention).mockResolvedValueOnce(view("原活跃提示")).mockResolvedValueOnce(view("已核等待后摘要"));
   const props={workspace:"/synthetic",workflowError:false,runs:[],instances:[],onRun:vi.fn(),onWorkflow:vi.fn(),onRefresh:vi.fn(async()=>{})};
   const {rerender}=render(<AttentionHome {...props} todoReminderWaitActive/>);
   await screen.findByText("原活跃提示");
   await act(async()=>fireEvent.click(screen.getByRole("button",{name:"合成已核等待创建终态"})));
   expect(desktop.readAttention).toHaveBeenCalledTimes(1);
   expect(screen.getByText("原活跃提示")).toBeVisible();
   rerender(<AttentionHome {...props} todoReminderWaitActive={false}/>);
   expect(await screen.findByText("已核等待后摘要")).toBeVisible();expect(desktop.readAttention).toHaveBeenCalledTimes(2);
   rerender(<AttentionHome {...props} todoReminderWaitActive={false}/>);
   expect(desktop.readAttention).toHaveBeenCalledTimes(2);expect(props.onRefresh).not.toHaveBeenCalled();
 });
 it("does not carry a confirmed wait ticket to a different mounted Today",async()=>{
   vi.mocked(desktop.readAttention).mockResolvedValueOnce(view("旧活跃摘要")).mockResolvedValueOnce(view("新页面正常摘要"));
   const props={workspace:"/synthetic",workflowError:false,runs:[],instances:[],onRun:vi.fn(),onWorkflow:vi.fn(),onRefresh:vi.fn(async()=>{})};
   const {unmount}=render(<AttentionHome {...props} todoReminderWaitActive/>);
   await screen.findByText("旧活跃摘要");
   await act(async()=>fireEvent.click(screen.getByRole("button",{name:"合成已核等待创建终态"})));unmount();
   render(<AttentionHome {...props} workspace="/different" todoReminderWaitActive={false}/>);
   await screen.findByText("新页面正常摘要");expect(desktop.readAttention).toHaveBeenCalledTimes(2);expect(props.onRefresh).not.toHaveBeenCalled();
 });
 it("discards queued reads on unmount instead of starting another request from a departed Today",async()=>{
   const older=deferred<AttentionView>();
   vi.mocked(desktop.readAttention).mockResolvedValueOnce(view("初始摘要")).mockReturnValueOnce(older.promise);
   const {unmount,onRefresh}=mount();await screen.findByText("初始摘要");
   await act(async()=>fireEvent.click(screen.getByRole("button",{name:"合成已核待办回执"})));
   await act(async()=>fireEvent.click(screen.getByRole("button",{name:"合成已核日程回执"})));
   unmount();await act(async()=>older.resolve(view("已离开的摘要")));
   expect(desktop.readAttention).toHaveBeenCalledTimes(2);expect(onRefresh).not.toHaveBeenCalled();
 });
});
