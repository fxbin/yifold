import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),PreviewPersonalChatNative:vi.fn(),ConfirmPersonalChatNative:vi.fn(),ReadPersonalChatStatusNative:vi.fn(),
  RequestPersonalChatStopNative:vi.fn(),StartRun:vi.fn(),PreviewAssistantProbeNative:vi.fn(),ConfirmAssistantProbeNative:vi.fn(),
  ReadPersonalMemoryListNative:vi.fn(),ListPersonalTodosNative:vi.fn(),ReadAttention:vi.fn(),ReviewSelectedDiscoverySendPlanNative:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const chat_id="chat_123_"+"a".repeat(22),run_id="run_123_"+"b".repeat(22),review_digest="sha256:"+"c".repeat(64);
const q={role:"organizer" as const,question:"计划 🧪\n\t只问本轮"};
const created_at="2026-12-27T01:00:00.123456789Z",valid_until="2026-12-27T01:05:00.123456789Z";
const confirm={...q,chat_id,run_id,created_at,valid_until,review_digest,allow_model_send:true as const};
const stop={chat_id,review_digest};
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noOtherActions(){for(const fn of [raw.StartRun,raw.PreviewAssistantProbeNative,raw.ConfirmAssistantProbeNative,raw.ReadPersonalMemoryListNative,raw.ListPersonalTodosNative,raw.ReadAttention,raw.ReviewSelectedDiscoverySendPlanNative])expect(fn).not.toHaveBeenCalled()}
describe("原生个人首轮对话桥",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("预览只核对，一次明确发送与显式停止，原编号冷读单独发生",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalChatAvailable()).toBe(true);
    const blocked={role:q.role,question:q.question,status:"blocked",reason:"missing_connector",credential_status:"not_checked",max_cost_usd:0};
    raw.PreviewPersonalChatNative.mockResolvedValueOnce(blocked);expect(await desktop.previewPersonalChatNative(q)).toEqual(blocked);
    expect(raw.ConfirmPersonalChatNative).not.toHaveBeenCalled();expect(raw.ReadPersonalChatStatusNative).not.toHaveBeenCalled();
    const reviewable={...q,chat_id,run_id,created_at,valid_until,review_digest,status:"reviewable",provider_id:"custom",model:"synthetic",protocol:"openai-chat-completions",credential_status:"not_checked",max_requests:1,max_output_tokens:100,max_cost_usd:.001};
    raw.PreviewPersonalChatNative.mockResolvedValueOnce(reviewable);expect(await desktop.previewPersonalChatNative(q)).toEqual(reviewable);
    expect(raw.PreviewPersonalChatNative).toHaveBeenCalledTimes(2);expect(raw.PreviewPersonalChatNative).toHaveBeenCalledWith(q);
    expect(raw.ConfirmPersonalChatNative).not.toHaveBeenCalled();noOtherActions();
    let resolve!:(v:unknown)=>void;raw.ConfirmPersonalChatNative.mockImplementationOnce(()=>new Promise(r=>{resolve=r}));
    const pending=desktop.confirmPersonalChatNative(confirm);
    expect(raw.ConfirmPersonalChatNative).toHaveBeenCalledTimes(1);expect(raw.ConfirmPersonalChatNative).toHaveBeenCalledWith(confirm);
    expect(raw.RequestPersonalChatStopNative).not.toHaveBeenCalled();expect(raw.ReadPersonalChatStatusNative).not.toHaveBeenCalled();
    const stopping={chat_id,review_digest,status:"stopping"};
    raw.RequestPersonalChatStopNative.mockResolvedValueOnce(stopping);expect(await desktop.requestPersonalChatStopNative(stop)).toEqual(stopping);
    expect(raw.RequestPersonalChatStopNative).toHaveBeenCalledWith(stop);expect(raw.RequestPersonalChatStopNative).toHaveBeenCalledTimes(1);
    const done={chat_id,run_id,review_digest,status:"completed",role:q.role,verification:"synthetic",question:q.question,answer:"合成答复",usage:{prompt_tokens:10,completion_tokens:2,total_tokens:12}};
    resolve(done);expect(await pending).toEqual(done);expect(raw.ReadPersonalChatStatusNative).not.toHaveBeenCalled();
    raw.ReadPersonalChatStatusNative.mockResolvedValueOnce(done);expect(await desktop.readPersonalChatStatusNative(chat_id)).toEqual(done);
    expect(raw.ReadPersonalChatStatusNative).toHaveBeenCalledWith(chat_id);expect(raw.ReadPersonalChatStatusNative).toHaveBeenCalledTimes(1);
    expect(raw.ConfirmPersonalChatNative).toHaveBeenCalledTimes(1);noOtherActions();
  });
  it("确认未知或失败无自动重试、自动重新预览或自动冷读取；模型测试始终合成",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    raw.ConfirmPersonalChatNative.mockRejectedValueOnce(new Error("unknown"));
    await expect(desktop.confirmPersonalChatNative(confirm)).rejects.toThrow("unknown");
    raw.ConfirmPersonalChatNative.mockResolvedValueOnce({chat_id,status:"unconfirmed"});
    expect(await desktop.confirmPersonalChatNative(confirm)).toEqual({chat_id,status:"unconfirmed"});
    expect(raw.ConfirmPersonalChatNative).toHaveBeenCalledTimes(2);
    expect(raw.ReadPersonalChatStatusNative).not.toHaveBeenCalled();expect(raw.PreviewPersonalChatNative).not.toHaveBeenCalled();
    expect(raw.RequestPersonalChatStopNative).not.toHaveBeenCalled();noOtherActions();
  });
  it.each(["http","demo","cached"])("%s 模式严格拒绝原生个人对话绑定",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const methods=[["PreviewPersonalChatNative",Bindings.PreviewPersonalChatNative,q,desktop.previewPersonalChatNative],["ConfirmPersonalChatNative",Bindings.ConfirmPersonalChatNative,confirm,desktop.confirmPersonalChatNative],
      ["ReadPersonalChatStatusNative",Bindings.ReadPersonalChatStatusNative,chat_id,desktop.readPersonalChatStatusNative],["RequestPersonalChatStopNative",Bindings.RequestPersonalChatStopNative,stop,desktop.requestPersonalChatStopNative]] as const;
    delete win.__YIFOLD_HOST__;expect(desktop.nativePersonalChatAvailable()).toBe(false);
    for(const [name,bind,value,client] of methods){await expect((bind as(q:unknown)=>Promise<unknown>)(value)).rejects.toThrow();await expect((client as(q:unknown)=>Promise<unknown>)(value)).rejects.toThrow();expect(raw[name]).not.toHaveBeenCalled();}
    noOtherActions();
  });
  it("请求严格白名单：内置角色、原始安全UTF8问题、精确编号、时间、摘要和字面授权",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    for(const [fn,dto] of [[Bindings.PreviewPersonalChatNative,q],[Bindings.ConfirmPersonalChatNative,confirm],[Bindings.RequestPersonalChatStopNative,stop]] as const){
      const call=fn as (...args:unknown[])=>Promise<unknown>;await expect(call()).rejects.toThrow();await expect(call(dto,"extra")).rejects.toThrow();
      const k=Object.keys(dto)[0],getter=vi.fn(),hidden=Object.defineProperty({...dto},k,{enumerable:false}),access=Object.defineProperty({...dto},k,{get:getter});
      for(const invalid of [Object.create(dto),hidden,access,{...dto,[Symbol()]:true},{...dto,model:"fake"},{...dto,provider_id:"custom"},{...dto,endpoint:"https://example.test"},{...dto,credential:"fake"},{...dto,workspace:"/tmp"},{...dto,path:"/tmp"},{...dto,memory:true},{...dto,agenda:true},{...dto,tools:["shell"]},{...dto,history:[]},{...dto,max_output_tokens:20}])await expect(call(invalid)).rejects.toThrow();
      expect(getter).not.toHaveBeenCalled();
      for(const key of Object.keys(dto)){const missing={...dto} as Record<string,unknown>;delete missing[key];await expect(call(missing)).rejects.toThrow();}
    }
    const p=desktop.previewPersonalChatNative as (...a:unknown[])=>Promise<unknown>,c=desktop.confirmPersonalChatNative as (...a:unknown[])=>Promise<unknown>;
    await expect(p(q,{})).rejects.toThrow();await expect(c(confirm,{})).rejects.toThrow();
    for(const invalid of [{role:"coding"},{role:"custom"},{question:""},{question:" \t\n"},{question:"甲\r乙"},{question:"甲\u0000乙"},{question:"甲\u202e乙"},{question:"\ud800"},{question:"字".repeat(2731)},{allow_model_send:true}])await expect(p({...q,...invalid})).rejects.toThrow();
    for(const invalid of [{chat_id:run_id},{run_id:chat_id},{review_digest:"bad"},{created_at:"bad"},{valid_until:"bad"},{allow_model_send:false},{allow_model_send:"true"}])await expect(c({...confirm,...invalid})).rejects.toThrow();
    await expect(Bindings.ReadPersonalChatStatusNative(run_id)).rejects.toThrow();await expect((Bindings.ReadPersonalChatStatusNative as (...a:unknown[])=>Promise<unknown>)(chat_id,{})).rejects.toThrow();
    await expect(Bindings.RequestPersonalChatStopNative({...stop,chat_id:run_id})).rejects.toThrow();await expect(Bindings.RequestPersonalChatStopNative({...stop,review_digest:"bad"})).rejects.toThrow();
    for(const fn of [raw.PreviewPersonalChatNative,raw.ConfirmPersonalChatNative,raw.RequestPersonalChatStopNative,raw.ReadPersonalChatStatusNative])expect(fn).not.toHaveBeenCalled();noOtherActions();
    const exact={role:"explorer" as const,question:"字".repeat(2730)+"ab"};
    await p(exact);expect(raw.PreviewPersonalChatNative).toHaveBeenCalledWith(exact);
    const rawWhitespace={role:"organizer" as const,question:" \n\t甲🧪 \n"};
    await p(rawWhitespace);expect(raw.PreviewPersonalChatNative).toHaveBeenCalledWith(rawWhitespace);
  });
  it("旧原生版本缺任何专用方法均不显示个人对话，不降级使用旧编码或探测入口",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,ConfirmPersonalChatNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalChatAvailable()).toBe(false);
    await expect(desktop.confirmPersonalChatNative(confirm)).rejects.toThrow();expect(raw.ConfirmPersonalChatNative).not.toHaveBeenCalled();noOtherActions();
  });
});
