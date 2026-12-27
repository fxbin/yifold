import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),ReadPersonalChatConversationNative:vi.fn(),PreviewPersonalChatContinuationNative:vi.fn(),ConfirmPersonalChatContinuationNative:vi.fn(),
  ReadPersonalChatTurnStatusNative:vi.fn(),RequestPersonalChatTurnStopNative:vi.fn(),PreviewPersonalChatNative:vi.fn(),ConfirmPersonalChatNative:vi.fn(),
  ReadPersonalChatStatusNative:vi.fn(),RequestPersonalChatStopNative:vi.fn(),ReadPersonalMemoryListNative:vi.fn(),ListPersonalTodosNative:vi.fn(),ReadAttention:vi.fn(),StartRun:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const chat_id="chat_123_"+"a".repeat(22),tail_run_id="run_123_"+"b".repeat(22),run_id="run_234_"+"c".repeat(22);
const history_digest="sha256:"+"1".repeat(64),review_digest="sha256:"+"2".repeat(64),created_at="2026-12-27T02:00:00.123456789Z",valid_until="2026-12-27T02:05:00.123456789Z";
const q={chat_id,tail_run_id,question:"继续核对\n\t保留原题 🧪"};
const confirm={...q,run_id,history_digest,review_digest,created_at,valid_until,allow_model_send:true as const,allow_history_send:true as const};
const status={chat_id,run_id},stop={...status,review_digest};
const previous={chat_id,run_id:tail_run_id,status:"completed",role:"organizer",question:"原问题",answer:"合成答复",verification:"synthetic",usage:{prompt_tokens:3,completion_tokens:2,total_tokens:5}};
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noFallback(){for(const fn of [raw.PreviewPersonalChatNative,raw.ConfirmPersonalChatNative,raw.ReadPersonalChatStatusNative,raw.RequestPersonalChatStopNative,raw.ReadPersonalMemoryListNative,raw.ListPersonalTodosNative,raw.ReadAttention,raw.StartRun])expect(fn).not.toHaveBeenCalled()}
describe("原生同一会话主动续问桥",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("明确原会话链、独立历史预览、双同意单次发送、原新轮停止与冷读，每步显式",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalChatContinuationAvailable()).toBe(true);
    const chain={chat_id,status:"verified",tail_run_id,role:"organizer",history_digest,turns:[previous]};
    raw.ReadPersonalChatConversationNative.mockResolvedValueOnce(chain);expect(await desktop.readPersonalChatConversationNative(chat_id)).toEqual(chain);
    expect(raw.ReadPersonalChatConversationNative).toHaveBeenCalledWith(chat_id);expect(raw.PreviewPersonalChatContinuationNative).not.toHaveBeenCalled();
    const plan={...q,run_id,history_digest,review_digest,history_text:"本轮确定性历史块",history_turns:1,created_at,valid_until,status:"reviewable",role:"organizer",credential_status:"not_checked",max_cost_usd:0.001,max_requests:1};
    raw.PreviewPersonalChatContinuationNative.mockResolvedValueOnce(plan);expect(await desktop.previewPersonalChatContinuationNative(q)).toEqual(plan);
    expect(raw.PreviewPersonalChatContinuationNative).toHaveBeenCalledWith(q);expect(raw.ConfirmPersonalChatContinuationNative).not.toHaveBeenCalled();
    let resolve!:(v:unknown)=>void;raw.ConfirmPersonalChatContinuationNative.mockImplementationOnce(()=>new Promise(r=>{resolve=r}));
    const running=desktop.confirmPersonalChatContinuationNative(confirm);
    expect(raw.ConfirmPersonalChatContinuationNative).toHaveBeenCalledWith(confirm);expect(raw.ConfirmPersonalChatContinuationNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadPersonalChatTurnStatusNative).not.toHaveBeenCalled();expect(raw.RequestPersonalChatTurnStopNative).not.toHaveBeenCalled();
    raw.RequestPersonalChatTurnStopNative.mockResolvedValueOnce({...status,review_digest,status:"stopping"});
    expect(await desktop.requestPersonalChatTurnStopNative(stop)).toEqual({...status,review_digest,status:"stopping"});
    expect(raw.RequestPersonalChatTurnStopNative).toHaveBeenCalledWith(stop);expect(raw.RequestPersonalChatTurnStopNative).toHaveBeenCalledTimes(1);
    const done={...status,previous_run_id:tail_run_id,history_digest,status:"completed",question:q.question,answer:"合成续问结果",verification:"synthetic"};
    resolve(done);expect(await running).toEqual(done);expect(raw.ReadPersonalChatTurnStatusNative).not.toHaveBeenCalled();
    raw.ReadPersonalChatTurnStatusNative.mockResolvedValueOnce(done);expect(await desktop.readPersonalChatTurnStatusNative(status)).toEqual(done);
    expect(raw.ReadPersonalChatTurnStatusNative).toHaveBeenCalledWith(status);expect(raw.ReadPersonalChatTurnStatusNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadPersonalChatConversationNative).toHaveBeenCalledTimes(1);expect(raw.ConfirmPersonalChatContinuationNative).toHaveBeenCalledTimes(1);noFallback();
  });
  it("确认未知和旧tail错误均不重试或刷新原链，不采用旧首轮入口",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    raw.ConfirmPersonalChatContinuationNative.mockRejectedValueOnce(new Error("stale tail"));
    await expect(desktop.confirmPersonalChatContinuationNative(confirm)).rejects.toThrow("stale tail");
    const unknown={...status,status:"unconfirmed"};
    raw.ConfirmPersonalChatContinuationNative.mockResolvedValueOnce(unknown);expect(await desktop.confirmPersonalChatContinuationNative(confirm)).toEqual(unknown);
    expect(raw.ConfirmPersonalChatContinuationNative).toHaveBeenCalledTimes(2);
    for(const fn of [raw.PreviewPersonalChatContinuationNative,raw.ReadPersonalChatConversationNative,raw.ReadPersonalChatTurnStatusNative,raw.RequestPersonalChatTurnStopNative])expect(fn).not.toHaveBeenCalled();
    noFallback();
  });
  it.each(["http","demo","cached"])("%s 客户端以及缓存绑定严格拒绝续问",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const methods=[["ReadPersonalChatConversationNative",Bindings.ReadPersonalChatConversationNative,chat_id,desktop.readPersonalChatConversationNative],
      ["PreviewPersonalChatContinuationNative",Bindings.PreviewPersonalChatContinuationNative,q,desktop.previewPersonalChatContinuationNative],["ConfirmPersonalChatContinuationNative",Bindings.ConfirmPersonalChatContinuationNative,confirm,desktop.confirmPersonalChatContinuationNative],
      ["ReadPersonalChatTurnStatusNative",Bindings.ReadPersonalChatTurnStatusNative,status,desktop.readPersonalChatTurnStatusNative],["RequestPersonalChatTurnStopNative",Bindings.RequestPersonalChatTurnStopNative,stop,desktop.requestPersonalChatTurnStopNative]] as const;
    delete win.__YIFOLD_HOST__;expect(desktop.nativePersonalChatContinuationAvailable()).toBe(false);
    for(const [name,bind,value,client] of methods){await expect((bind as(q:unknown)=>Promise<unknown>)(value)).rejects.toThrow();await expect((client as(q:unknown)=>Promise<unknown>)(value)).rejects.toThrow();expect(raw[name]).not.toHaveBeenCalled();}
    noFallback();
  });
  it("精确原chat、尾轮、预分新轮、双同意与摘要，禁止任何自由角色、历史或额外选择",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    for(const [fn,dto] of [[Bindings.PreviewPersonalChatContinuationNative,q],[Bindings.ConfirmPersonalChatContinuationNative,confirm],[Bindings.ReadPersonalChatTurnStatusNative,status],[Bindings.RequestPersonalChatTurnStopNative,stop]] as const){
      const call=fn as (...a:unknown[])=>Promise<unknown>;await expect(call()).rejects.toThrow();await expect(call(dto,{})).rejects.toThrow();
      const k=Object.keys(dto)[0],getter=vi.fn(),hidden=Object.defineProperty({...dto},k,{enumerable:false}),access=Object.defineProperty({...dto},k,{get:getter});
      for(const invalid of [Object.create(dto),hidden,access,{...dto,[Symbol()]:true},{...dto,role:"organizer"},{...dto,history:[]},{...dto,history_text:"别的历史"},{...dto,provider_id:"custom"},{...dto,model:"other"},{...dto,endpoint:"https://example.test"},{...dto,credentials:"fake"},{...dto,workspace:"/tmp"},{...dto,memory:true},{...dto,agenda:true},{...dto,tools:["shell"]}])await expect(call(invalid)).rejects.toThrow();
      expect(getter).not.toHaveBeenCalled();
      for(const key of Object.keys(dto)){const missing={...dto} as Record<string,unknown>;delete missing[key];await expect(call(missing)).rejects.toThrow();}
    }
    const p=desktop.previewPersonalChatContinuationNative as (...a:unknown[])=>Promise<unknown>,c=desktop.confirmPersonalChatContinuationNative as (...a:unknown[])=>Promise<unknown>;
    await expect(p(q,{})).rejects.toThrow();await expect(c(confirm,{})).rejects.toThrow();
    for(const invalid of [{chat_id:run_id},{tail_run_id:chat_id},{question:""},{question:" \t\n"},{question:"甲\r乙"},{question:"甲\u202e乙"},{question:"\ud800"},{question:"字".repeat(2731)},{allow_history_send:true}])await expect(p({...q,...invalid})).rejects.toThrow();
    for(const invalid of [{run_id:tail_run_id},{run_id:chat_id},{history_digest:"invalid"},{review_digest:"bad"},{history_digest:review_digest},{created_at:"bad"},{valid_until:"bad"},{allow_model_send:false},{allow_model_send:"true"},{allow_history_send:false},{allow_history_send:"true"}])await expect(c({...confirm,...invalid})).rejects.toThrow();
    await expect(Bindings.ReadPersonalChatConversationNative(run_id)).rejects.toThrow();await expect((Bindings.ReadPersonalChatConversationNative as (...a:unknown[])=>Promise<unknown>)(chat_id,{})).rejects.toThrow();
    await expect(Bindings.ReadPersonalChatTurnStatusNative({...status,run_id:chat_id})).rejects.toThrow();
    await expect(Bindings.RequestPersonalChatTurnStopNative({...stop,review_digest:"bad"})).rejects.toThrow();
    for(const fn of [raw.ReadPersonalChatConversationNative,raw.PreviewPersonalChatContinuationNative,raw.ConfirmPersonalChatContinuationNative,raw.ReadPersonalChatTurnStatusNative,raw.RequestPersonalChatTurnStopNative])expect(fn).not.toHaveBeenCalled();noFallback();
    const exact={...q,question:"字".repeat(2730)+"ab"};await p(exact);expect(raw.PreviewPersonalChatContinuationNative).toHaveBeenCalledWith(exact);
    const whitespace={...q,question:" \n\t甲🧪 \n"};await p(whitespace);expect(raw.PreviewPersonalChatContinuationNative).toHaveBeenCalledWith(whitespace);
  });
  it("旧原生缺新链/续问能力则独立关闭，旧首轮仍可用但不自动降级",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,ConfirmPersonalChatContinuationNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalChatContinuationAvailable()).toBe(false);expect(desktop.nativePersonalChatAvailable()).toBe(true);
    await expect(desktop.confirmPersonalChatContinuationNative(confirm)).rejects.toThrow();expect(raw.ConfirmPersonalChatContinuationNative).not.toHaveBeenCalled();noFallback();
  });
});
