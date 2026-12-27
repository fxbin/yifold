import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),ListPersonalChatHistoryNative:vi.fn(),ReadPersonalChatConversationNative:vi.fn(),
  PreviewPersonalChatNative:vi.fn(),ConfirmPersonalChatNative:vi.fn(),ReadPersonalChatStatusNative:vi.fn(),RequestPersonalChatStopNative:vi.fn(),
  PreviewPersonalChatContinuationNative:vi.fn(),ConfirmPersonalChatContinuationNative:vi.fn(),ReadPersonalChatTurnStatusNative:vi.fn(),RequestPersonalChatTurnStopNative:vi.fn(),StartRun:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const chat_id="chat_123_"+"a".repeat(22),first_run_id="run_123_"+"b".repeat(22),created_at="2026-12-27T03:00:00.123456789Z";
const claimed={chat_id,role:"organizer",first_run_id,created_at,status:"claimed"};
const list={coverage:"complete",items:[claimed],gaps:[]};
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noOtherActions(){for(const fn of [raw.ReadPersonalChatConversationNative,raw.PreviewPersonalChatNative,raw.ConfirmPersonalChatNative,raw.ReadPersonalChatStatusNative,raw.RequestPersonalChatStopNative,raw.PreviewPersonalChatContinuationNative,raw.ConfirmPersonalChatContinuationNative,raw.ReadPersonalChatTurnStatusNative,raw.RequestPersonalChatTurnStopNative,raw.StartRun])expect(fn).not.toHaveBeenCalled()}
describe("原生个人会话目录仅显式窄读",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("零参列出已领取元数据；不承诺对话完成或暴露问答、摘要、不自动打开会话",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    expect(desktop.nativePersonalChatHistoryAvailable()).toBe(true);
    raw.ListPersonalChatHistoryNative.mockResolvedValueOnce(list);const result=await desktop.listPersonalChatHistoryNative();
    expect(result).toEqual(list);
    expect(Object.keys(result.items[0]).sort()).toEqual(["chat_id","created_at","first_run_id","role","status"]);
    expect(result.items[0].status).toBe("claimed");
    expect(raw.ListPersonalChatHistoryNative).toHaveBeenCalledWith();expect(raw.ListPersonalChatHistoryNative).toHaveBeenCalledTimes(1);noOtherActions();
    // 只能由用户另行选择原会话编号才读取完整链。
    raw.ReadPersonalChatConversationNative.mockResolvedValueOnce({chat_id,status:"unconfirmed",turns:[]});
    expect(await desktop.readPersonalChatConversationNative(result.items[0].chat_id)).toEqual({chat_id,status:"unconfirmed",turns:[]});
    expect(raw.ReadPersonalChatConversationNative).toHaveBeenCalledTimes(1);expect(raw.ReadPersonalChatConversationNative).toHaveBeenCalledWith(chat_id);
    expect(raw.ListPersonalChatHistoryNative).toHaveBeenCalledTimes(1);expect(raw.ConfirmPersonalChatNative).not.toHaveBeenCalled();expect(raw.ConfirmPersonalChatContinuationNative).not.toHaveBeenCalled();
  });
  it("部分覆盖、不可用与错误原样返回且不自动扫描、冷读、续问或重试",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    const partial={coverage:"partial",items:[claimed],gaps:["root_limit","candidate_limit","candidate_unverified","changed","output_limit"]};
    const unavailable={coverage:"unavailable",items:[],gaps:["root_unavailable"]};
    raw.ListPersonalChatHistoryNative.mockResolvedValueOnce(partial).mockResolvedValueOnce(unavailable).mockRejectedValueOnce(new Error("不可核对"));
    expect(await desktop.listPersonalChatHistoryNative()).toEqual(partial);
    expect(await desktop.listPersonalChatHistoryNative()).toEqual(unavailable);
    await expect(desktop.listPersonalChatHistoryNative()).rejects.toThrow("不可核对");
    expect(raw.ListPersonalChatHistoryNative).toHaveBeenCalledTimes(3);noOtherActions();
  });
  it.each(["http","demo","cached"])("%s 非原生时客户端及缓存绑定均严格拒绝",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const cached=Bindings.ListPersonalChatHistoryNative;delete win.__YIFOLD_HOST__;
    expect(desktop.nativePersonalChatHistoryAvailable()).toBe(false);await expect(cached()).rejects.toThrow();await expect(desktop.listPersonalChatHistoryNative()).rejects.toThrow();
    expect(raw.ListPersonalChatHistoryNative).not.toHaveBeenCalled();noOtherActions();
  });
  it("精确零参数同时拒绝undefined占位与任意对象、个人角色过滤/路径/历史选择等额外字段",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const client=desktop.listPersonalChatHistoryNative as (...args:unknown[])=>Promise<unknown>,
      bind=Bindings.ListPersonalChatHistoryNative as (...args:unknown[])=>Promise<unknown>;
    for(const value of [undefined,null,{},chat_id,{chat_id},{path:"/tmp"},{role:"organizer"},{history:true},{limit:24,offset:1},{question:"private"},{allow_model_send:true}]){
      await expect(client(value)).rejects.toThrow();await expect(bind(value)).rejects.toThrow();
    }
    expect(raw.ListPersonalChatHistoryNative).not.toHaveBeenCalled();noOtherActions();
  });
  it("缺少独立目录方法或真实Health标记时拒绝，即使旧原生对话可用也不降级",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,ListPersonalChatHistoryNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalChatHistoryAvailable()).toBe(false);expect(desktop.nativePersonalChatAvailable()).toBe(true);
    await expect(desktop.listPersonalChatHistoryNative()).rejects.toThrow();expect(raw.ListPersonalChatHistoryNative).not.toHaveBeenCalled();
    vi.resetModules();vi.doMock(path,()=>({...raw,Health:undefined}));
    const older=(await import("../desktop/client")).desktop;expect(older.nativePersonalChatHistoryAvailable()).toBe(false);
    await expect(older.listPersonalChatHistoryNative()).rejects.toThrow();expect(raw.ListPersonalChatHistoryNative).not.toHaveBeenCalled();noOtherActions();
  });
});
