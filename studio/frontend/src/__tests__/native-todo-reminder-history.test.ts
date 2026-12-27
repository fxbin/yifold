import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),ListPersonalTodoReminderHistoryNative:vi.fn(),ListPersonalTodoReminderWaitHistoryNative:vi.fn(),
  ReadPersonalTodoReminderStatusNative:vi.fn(),ReadPersonalTodoReminderWaitStatusNative:vi.fn(),
  PreviewPersonalTodoReminderNative:vi.fn(),ConfirmPersonalTodoReminderNative:vi.fn(),CheckPersonalTodoReminderNative:vi.fn(),ControlPersonalTodoReminderNative:vi.fn(),
  ListPersonalTodosNative:vi.fn(),ReadPersonalTodoStatusNative:vi.fn(),
  PreviewPersonalTodoReminderWaitNative:vi.fn(),StartPersonalTodoReminderWaitNative:vi.fn(),RequestPersonalTodoReminderWaitStopNative:vi.fn(),StartRun:vi.fn(),ListSignalWatchHistoryNative:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const mandate_id="mandate_123_"+"a".repeat(22),record_id="item_123_"+"a".repeat(22),reminder_id="item_456_"+"b".repeat(22),wait_id="wait_234_"+"c".repeat(22);
const created_at="2026-12-27T01:00:00.123456789Z",due_at="2026-12-27T01:30:00.123456789Z",until="2026-12-27T02:00:00.123456789Z";
const reminder={mandate_id,record_id,reminder_id,created_at,due_at,until,status:"recorded"};
const wait={wait_id,revision:1,started_at:created_at,until,status:"claimed"};
const history={coverage:"complete",items:[reminder],gaps:[]};
const waits={mandate_id,coverage:"complete",items:[wait],gaps:[]};
const gap=["root_unavailable","root_limit","candidate_limit","candidate_unverified","changed","output_limit"];
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noActions(){for(const fn of [raw.ReadPersonalTodoReminderStatusNative,raw.ReadPersonalTodoReminderWaitStatusNative,raw.PreviewPersonalTodoReminderNative,raw.ConfirmPersonalTodoReminderNative,raw.CheckPersonalTodoReminderNative,raw.ControlPersonalTodoReminderNative,raw.ListPersonalTodosNative,raw.ReadPersonalTodoStatusNative,raw.PreviewPersonalTodoReminderWaitNative,raw.StartPersonalTodoReminderWaitNative,raw.RequestPersonalTodoReminderWaitStopNative,raw.StartRun,raw.ListSignalWatchHistoryNative])expect(fn).not.toHaveBeenCalled()}
describe("原生提醒授权目录和指定原委托等待索引",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("显式无参目录/指定委托等待索引仅返回窄元数据，不自动冷读、检查、停止或创建",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    expect(desktop.nativePersonalTodoReminderHistoryAvailable()).toBe(true);expect(desktop.nativePersonalTodoReminderWaitHistoryAvailable()).toBe(true);
    raw.ListPersonalTodoReminderHistoryNative.mockResolvedValueOnce(history);expect(await desktop.listPersonalTodoReminderHistoryNative()).toEqual(history);
    expect(raw.ListPersonalTodoReminderHistoryNative).toHaveBeenCalledWith();expect(raw.ListPersonalTodoReminderHistoryNative).toHaveBeenCalledTimes(1);
    expect(raw.ListPersonalTodoReminderWaitHistoryNative).not.toHaveBeenCalled();noActions();
    raw.ListPersonalTodoReminderWaitHistoryNative.mockResolvedValueOnce(waits);
    expect(await desktop.listPersonalTodoReminderWaitHistoryNative(mandate_id)).toEqual(waits);
    expect(raw.ListPersonalTodoReminderWaitHistoryNative).toHaveBeenCalledWith(mandate_id);expect(raw.ListPersonalTodoReminderWaitHistoryNative).toHaveBeenCalledTimes(1);noActions();
    expect(raw.ListPersonalTodoReminderHistoryNative).toHaveBeenCalledTimes(1);
  });
  it("完整/部分/不可用覆盖忠实，未核元数据不自动补齐或重试",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    for(const [coverage,items,gaps] of [["complete",[],[]],["partial",[reminder],gap],["unavailable",[],["root_unavailable"]]] as const){
      const partial={coverage,items,gaps};raw.ListPersonalTodoReminderHistoryNative.mockResolvedValueOnce(partial);expect(await desktop.listPersonalTodoReminderHistoryNative()).toEqual(partial);
      const w={mandate_id,coverage,items:coverage==="partial"?[wait]:[],gaps};raw.ListPersonalTodoReminderWaitHistoryNative.mockResolvedValueOnce(w);expect(await desktop.listPersonalTodoReminderWaitHistoryNative(mandate_id)).toEqual(w);
    }
    raw.ListPersonalTodoReminderWaitHistoryNative.mockRejectedValueOnce(new Error("未核对"));
    await expect(desktop.listPersonalTodoReminderWaitHistoryNative(mandate_id)).rejects.toThrow("未核对");
    expect(raw.ListPersonalTodoReminderHistoryNative).toHaveBeenCalledTimes(3);expect(raw.ListPersonalTodoReminderWaitHistoryNative).toHaveBeenCalledTimes(4);noActions();
  });
  it.each(["http","demo","cached"])("%s 非原生客户端和缓存绑定严格拒绝",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");const h=Bindings.ListPersonalTodoReminderHistoryNative,w=Bindings.ListPersonalTodoReminderWaitHistoryNative;delete win.__YIFOLD_HOST__;
    expect(desktop.nativePersonalTodoReminderHistoryAvailable()).toBe(false);expect(desktop.nativePersonalTodoReminderWaitHistoryAvailable()).toBe(false);
    await expect(h()).rejects.toThrow();await expect(w(mandate_id)).rejects.toThrow();await expect(desktop.listPersonalTodoReminderHistoryNative()).rejects.toThrow();await expect(desktop.listPersonalTodoReminderWaitHistoryNative(mandate_id)).rejects.toThrow();
    expect(raw.ListPersonalTodoReminderHistoryNative).not.toHaveBeenCalled();expect(raw.ListPersonalTodoReminderWaitHistoryNative).not.toHaveBeenCalled();noActions();
  });
  it("目录严格零参数、等待索引严格原委托单参数，不接受占位或任意范围过滤",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const h=desktop.listPersonalTodoReminderHistoryNative as (...a:unknown[])=>Promise<unknown>,w=desktop.listPersonalTodoReminderWaitHistoryNative as (...a:unknown[])=>Promise<unknown>;
    const hb=Bindings.ListPersonalTodoReminderHistoryNative as (...a:unknown[])=>Promise<unknown>,wb=Bindings.ListPersonalTodoReminderWaitHistoryNative as (...a:unknown[])=>Promise<unknown>;
    for(const invalid of [undefined,null,{},record_id,mandate_id,{mandate_id},{role:"organizer"},{path:"/tmp"},{limit:24},{allow_local_reminder:true}]){
      await expect(h(invalid)).rejects.toThrow();await expect(hb(invalid)).rejects.toThrow();
      if(invalid!==mandate_id){await expect(w(invalid)).rejects.toThrow();await expect(wb(invalid)).rejects.toThrow();}
    }
    await expect(w()).rejects.toThrow();await expect(wb()).rejects.toThrow();await expect(w(mandate_id,{})).rejects.toThrow();await expect(wb(mandate_id,{})).rejects.toThrow();
    expect(raw.ListPersonalTodoReminderHistoryNative).not.toHaveBeenCalled();expect(raw.ListPersonalTodoReminderWaitHistoryNative).not.toHaveBeenCalled();noActions();
  });
  it("授权目录回执逐层精确：不接受额外证明、本体、错误ID关联/时间/状态、重复或超24、缺口与覆盖矛盾",async()=>{
    win.__YIFOLD_HOST__="wails";const {Bindings}=await import("../desktop/wails-api");
    const other={...reminder,mandate_id:"mandate_456_"+"d".repeat(22),record_id:"item_456_"+"d".repeat(22)};
    const getter=vi.fn();const access=Object.defineProperty({...reminder},"record_id",{get:getter});
    const nonEnum=Object.defineProperty({...reminder},"record_id",{enumerable:false});
    const sparse=Array(1);
    for(const invalid of [null,{},Object.create(history),{...history,proof:"secret"},{...history,gaps:null},{...history,items:null},{...history,items:sparse},
      {...history,items:[access]},{...history,items:[nonEnum]},{...history,items:[{...reminder,review_digest:"secret"}]},{...history,items:[{...reminder,text:"private"}]},{...history,items:[{...reminder,status:"unconfirmed"}]},{...history,items:[{...reminder,record_id:reminder_id}]},{...history,items:[{...reminder,reminder_id:record_id}]},{...history,items:[{...reminder,created_at:"bad"}]},{...history,items:[{...reminder,created_at:"2026-02-30T00:00:00Z"}]},{...history,items:[{...reminder,due_at:until}]},{...history,items:[{...reminder,until:created_at}]},{...history,items:[reminder,reminder]},{...history,items:[reminder,other]},{...history,items:Array(25).fill(reminder)},{...history,gaps:["root_limit"]},{...history,coverage:"partial",gaps:[]},{...history,coverage:"unavailable",gaps:["root_unavailable"]},{...history,coverage:"partial",gaps:["unexpected"]},{...history,coverage:"partial",gaps:["changed","changed"]}]){
      raw.ListPersonalTodoReminderHistoryNative.mockResolvedValueOnce(invalid);await expect(Bindings.ListPersonalTodoReminderHistoryNative()).rejects.toThrow();
    }
    expect(getter).not.toHaveBeenCalled();noActions();
  });
  it("等待索引严格回显原mandate、只接受claimed和原waitID/安全修订/UTC窗口，拒绝多字段、重复、未知回执",async()=>{
    win.__YIFOLD_HOST__="wails";const {Bindings}=await import("../desktop/wails-api");
    const getter=vi.fn();const access=Object.defineProperty({...wait},"wait_id",{get:getter});
    for(const invalid of [null,{...waits,mandate_id:"mandate_999_"+"d".repeat(22)},{...waits,review_digest:"secret"},{...waits,items:[access]},
      {...waits,items:[{...wait,mandate_id}]},{...waits,items:[{...wait,review_digest:"secret"}]},{...waits,items:[{...wait,status:"running"}]},
      {...waits,items:[{...wait,wait_id:"watch_"+"c".repeat(64)}]},{...waits,items:[{...wait,revision:0}]},{...waits,items:[{...wait,revision:Number.MAX_SAFE_INTEGER+1}]},
      {...waits,items:[{...wait,started_at:"2026-12-27T01:00:00.123456789+00:00"}]},{...waits,items:[{...wait,until:created_at}]},{...waits,items:[wait,wait]},{...waits,items:Array(25).fill(wait)},
      {...waits,coverage:"unavailable",gaps:["root_unavailable"]},{...waits,coverage:"partial",gaps:[]}]){
      raw.ListPersonalTodoReminderWaitHistoryNative.mockResolvedValueOnce(invalid);await expect(Bindings.ListPersonalTodoReminderWaitHistoryNative(mandate_id)).rejects.toThrow();
    }
    expect(getter).not.toHaveBeenCalled();noActions();
  });
  it("缺少任一对应列表或旧原服务时该能力关闭，不能降级到旧signal/CLI",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,ListPersonalTodoReminderHistoryNative:undefined,ReadPersonalTodoReminderWaitStatusNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalTodoReminderHistoryAvailable()).toBe(false);expect(desktop.nativePersonalTodoReminderWaitHistoryAvailable()).toBe(false);
    await expect(desktop.listPersonalTodoReminderHistoryNative()).rejects.toThrow();expect(raw.ListPersonalTodoReminderHistoryNative).not.toHaveBeenCalled();noActions();
  });
});
