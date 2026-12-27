import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),PreviewPersonalChatMemoryNative:vi.fn(),ConfirmPersonalChatMemoryNative:vi.fn(),
  PreviewPersonalMemoryChangeNative:vi.fn(),ConfirmPersonalMemoryChangeNative:vi.fn(),ReadPersonalMemoryListNative:vi.fn(),ReadPersonalMemoryDetailNative:vi.fn(),
  ReadPersonalChatConversationNative:vi.fn(),ReadPersonalChatTurnStatusNative:vi.fn(),ConfirmPersonalChatNative:vi.fn(),ConfirmPersonalChatContinuationNative:vi.fn(),StartRun:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const digest=(s:string)=>"sha256:"+s.repeat(64);
const chat_id="chat_123_"+"a".repeat(22),run_id="run_234_"+"b".repeat(22),record_id="item_345_"+"c".repeat(22);
const reviewed_at="2026-12-27T04:00:00.123456789Z",valid_until="2026-12-27T04:05:00.123456789Z";
const q={chat_id,run_id,role:"organizer" as const,history_digest:digest("1")};
const c={...q,base_digest:digest("2"),record_id,review_digest:digest("3"),reviewed_at,valid_until,allow_memory_save:true as const};
const candidate={kind:"preference",text:"我喜欢清淡口味。",source:"用户自述 chat_123 / run_234",ttl_hours:720};
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noFallback(){for(const fn of [raw.PreviewPersonalMemoryChangeNative,raw.ConfirmPersonalMemoryChangeNative,raw.ReadPersonalMemoryListNative,raw.ReadPersonalMemoryDetailNative,raw.ReadPersonalChatConversationNative,raw.ReadPersonalChatTurnStatusNative,raw.ConfirmPersonalChatNative,raw.ConfirmPersonalChatContinuationNative,raw.StartRun])expect(fn).not.toHaveBeenCalled()}
describe("原生已核用户原话入记忆专用桥",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("显式预览原话固定类型/时间，另行明确同意仅返回窄回执，不自动读取或泛化新增",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalChatMemoryAvailable()).toBe(true);
    const preview={...q,base_digest:c.base_digest,record_id,reviewed_at,valid_until,review_digest:c.review_digest,status:"reviewable",candidate};
    raw.PreviewPersonalChatMemoryNative.mockResolvedValueOnce(preview);expect(await desktop.previewPersonalChatMemoryNative(q)).toEqual(preview);
    expect(raw.PreviewPersonalChatMemoryNative).toHaveBeenCalledWith(q);expect(raw.PreviewPersonalChatMemoryNative).toHaveBeenCalledTimes(1);
    expect(raw.ConfirmPersonalChatMemoryNative).not.toHaveBeenCalled();noFallback();
    const receipt={...q,base_digest:c.base_digest,record_id,review_digest:c.review_digest,state:"applied",new_digest:digest("4"),created_at:reviewed_at,expires_at:"2027-01-26T04:00:00.123456789Z"};
    raw.ConfirmPersonalChatMemoryNative.mockResolvedValueOnce(receipt);const saved=await desktop.confirmPersonalChatMemoryNative(c);
    expect(saved).toEqual(receipt);expect(saved).not.toHaveProperty("candidate");expect(saved).not.toHaveProperty("text");
    expect(raw.ConfirmPersonalChatMemoryNative).toHaveBeenCalledWith(c);expect(raw.ConfirmPersonalChatMemoryNative).toHaveBeenCalledTimes(1);
    expect(raw.PreviewPersonalChatMemoryNative).toHaveBeenCalledTimes(1);noFallback();
  });
  it("明确阻断/未知/错误无自动重试、冷读或尝试旧角色资料新增",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    for(const reason of ["history_invalid","not_statement","role_drift","already_reviewed","state_unavailable","limit"]){
      const blocked={...q,status:"blocked",reason};raw.PreviewPersonalChatMemoryNative.mockResolvedValueOnce(blocked);
      expect(await desktop.previewPersonalChatMemoryNative(q)).toEqual(blocked);
    }
    expect(raw.PreviewPersonalChatMemoryNative).toHaveBeenCalledTimes(6);expect(raw.ConfirmPersonalChatMemoryNative).not.toHaveBeenCalled();
    const unknown={...q,base_digest:c.base_digest,record_id,review_digest:c.review_digest,state:"unconfirmed"};
    raw.ConfirmPersonalChatMemoryNative.mockResolvedValueOnce(unknown);expect(await desktop.confirmPersonalChatMemoryNative(c)).toEqual(unknown);
    raw.ConfirmPersonalChatMemoryNative.mockRejectedValueOnce(new Error("资料发生变化"));await expect(desktop.confirmPersonalChatMemoryNative(c)).rejects.toThrow("资料发生变化");
    expect(raw.ConfirmPersonalChatMemoryNative).toHaveBeenCalledTimes(2);expect(raw.PreviewPersonalChatMemoryNative).toHaveBeenCalledTimes(6);noFallback();
  });
  it.each(["http","demo","cached"])("%s 客户端及缓存绑定拒绝专用原生入口",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const p=Bindings.PreviewPersonalChatMemoryNative,s=Bindings.ConfirmPersonalChatMemoryNative;delete win.__YIFOLD_HOST__;
    expect(desktop.nativePersonalChatMemoryAvailable()).toBe(false);
    await expect(p(q)).rejects.toThrow();await expect(s(c)).rejects.toThrow();
    await expect(desktop.previewPersonalChatMemoryNative(q)).rejects.toThrow();await expect(desktop.confirmPersonalChatMemoryNative(c)).rejects.toThrow();
    expect(raw.PreviewPersonalChatMemoryNative).not.toHaveBeenCalled();expect(raw.ConfirmPersonalChatMemoryNative).not.toHaveBeenCalled();noFallback();
  });
  it("字段完全固定：原chat/run/角色/历史证据；不可添加原话、答案、分类、改写或任意资料选项",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    for(const [fn,dto] of [[Bindings.PreviewPersonalChatMemoryNative,q],[Bindings.ConfirmPersonalChatMemoryNative,c]] as const){
      const call=fn as (...a:unknown[])=>Promise<unknown>;await expect(call()).rejects.toThrow();await expect(call(dto,{})).rejects.toThrow();
      const getter=vi.fn(),hidden=Object.defineProperty({...dto},"chat_id",{enumerable:false}),access=Object.defineProperty({...dto},"chat_id",{get:getter});
      for(const invalid of [Object.create(dto),hidden,access,{...dto,[Symbol()]:true},{...dto,chat_id:run_id},{...dto,run_id:chat_id},{...dto,role:"coding"},{...dto,history_digest:"bad"},{...dto,quote:"raw"},{...dto,question:"raw"},{...dto,answer:"fake"},{...dto,text:"rewritten"},{...dto,source:"fake"},{...dto,kind:"case"},{...dto,ttl_hours:720},{...dto,path:"/tmp"},{...dto,model:"example"},{...dto,workspace:"/tmp"},{...dto,allow_model_send:true}]){
        await expect(call(invalid)).rejects.toThrow();
      }
      expect(getter).not.toHaveBeenCalled();
      for(const key of Object.keys(dto)){const missing={...dto} as Record<string,unknown>;delete missing[key];await expect(call(missing)).rejects.toThrow();}
    }
    const p=desktop.previewPersonalChatMemoryNative as (...a:unknown[])=>Promise<unknown>,s=desktop.confirmPersonalChatMemoryNative as (...a:unknown[])=>Promise<unknown>;
    await expect(p({...q,allow_memory_save:true})).rejects.toThrow();
    await expect(p(q,{})).rejects.toThrow();await expect(s(c,{})).rejects.toThrow();
    for(const bad of [{record_id:chat_id},{base_digest:"bad"},{review_digest:"bad"},{review_digest:c.base_digest},{review_digest:c.history_digest},{allow_memory_save:false},{allow_memory_save:"true"}])await expect(s({...c,...bad})).rejects.toThrow();
    for(const bad of [{reviewed_at:"bad"},{reviewed_at:"2026-12-27T04:00:00.123456789+00:00"},{reviewed_at:"2026-12-27T04:00:00.1234567890Z"},{reviewed_at:"2026-12-27T04:00:00.123456780Z"},{reviewed_at:"2026-02-30T04:00:00Z"},{valid_until:"2026-12-27T04:04:59.123456789Z"},{valid_until:"2026-12-27T04:05:00.123456788Z"},{valid_until:"2026-12-27T04:05:00.12345679Z"},{valid_until:"2026-12-27T04:06:00.123456789Z"}])await expect(s({...c,...bad})).rejects.toThrow();
    for(const fn of [raw.PreviewPersonalChatMemoryNative,raw.ConfirmPersonalChatMemoryNative])expect(fn).not.toHaveBeenCalled();noFallback();
    await p({...q,role:"explorer"});expect(raw.PreviewPersonalChatMemoryNative).toHaveBeenCalledWith({...q,role:"explorer"});
    await s(c);expect(raw.ConfirmPersonalChatMemoryNative).toHaveBeenCalledWith(c);
    const noFraction={...c,reviewed_at:"2026-12-27T04:00:00Z",valid_until:"2026-12-27T04:05:00Z"};
    await s(noFraction);expect(raw.ConfirmPersonalChatMemoryNative).toHaveBeenCalledWith(noFraction);
  });
  it("旧原生缺专用方法不展示入口，也不退回普通手工记忆或对话方法",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,ConfirmPersonalChatMemoryNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalChatMemoryAvailable()).toBe(false);
    await expect(desktop.confirmPersonalChatMemoryNative(c)).rejects.toThrow();expect(raw.ConfirmPersonalChatMemoryNative).not.toHaveBeenCalled();noFallback();
  });
});
