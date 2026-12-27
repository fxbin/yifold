import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),PreviewPersonalChatWithMemoryNative:vi.fn(),ConfirmPersonalChatWithMemoryNative:vi.fn(),
  ReadPersonalMemoryListNative:vi.fn(),ReadPersonalMemoryDetailNative:vi.fn(),ReadPersonalChatStatusNative:vi.fn(),RequestPersonalChatStopNative:vi.fn(),
  PreviewPersonalChatNative:vi.fn(),ConfirmPersonalChatNative:vi.fn(),ReadPersonalChatConversationNative:vi.fn(),PreviewPersonalChatContinuationNative:vi.fn(),
  ConfirmPersonalChatContinuationNative:vi.fn(),ReadAttention:vi.fn(),StartRun:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const digest=(s:string)=>"sha256:"+s.repeat(64);
const memory_id="item_123_"+"a".repeat(22),chat_id="chat_234_"+"b".repeat(22),run_id="run_345_"+"c".repeat(22);
const created_at="2026-12-27T04:00:00.123456789Z",valid_until="2026-12-27T04:05:00.123456789Z";
const q={role:"organizer" as const,question:"请结合我选择的记忆\n\t原题 🧪",memory_id,base_digest:digest("1")};
const c={...q,chat_id,run_id,created_at,valid_until,review_digest:digest("2"),memory_digest:digest("3"),allow_model_send:true as const,allow_memory_send:true as const};
const memory={id:memory_id,kind:"preference",text:"我喜欢清淡口味。",source:"本人录入",created_at:"2026-12-20T00:00:00Z",expires_at:"2027-01-19T00:00:00Z"};
const selected={...memory,state:"active",displayable:true,can_correct:true};
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noFallback(){for(const fn of [raw.PreviewPersonalChatNative,raw.ConfirmPersonalChatNative,raw.ReadPersonalChatConversationNative,raw.PreviewPersonalChatContinuationNative,raw.ConfirmPersonalChatContinuationNative,raw.ReadAttention,raw.StartRun])expect(fn).not.toHaveBeenCalled()}
describe("原生明确选择一条同角色记忆的首轮对话桥",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("显式读取列表/选中详情/预览实际发送块/双同意/独立停止冷读；无隐式历史或其它模型入口",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalChatWithMemoryAvailable()).toBe(true);
    const list={role:q.role,base_digest:q.base_digest,add_kinds:["intent","constraint","preference"],items:[{id:memory_id,kind:"preference",text_preview:memory.text,truncated:false,created_at:memory.created_at,expires_at:memory.expires_at,state:"active",displayable:true}]};
    raw.ReadPersonalMemoryListNative.mockResolvedValueOnce(list);expect(await desktop.readPersonalMemoryListNative(q.role)).toEqual(list);
    expect(raw.ReadPersonalMemoryListNative).toHaveBeenCalledWith(q.role);expect(raw.ReadPersonalMemoryDetailNative).not.toHaveBeenCalled();
    const detail={role:q.role,base_digest:q.base_digest,id:memory_id};raw.ReadPersonalMemoryDetailNative.mockResolvedValueOnce({role:q.role,base_digest:q.base_digest,record:selected});
    expect((await desktop.readPersonalMemoryDetailNative(detail)).record).toEqual(selected);expect(raw.ReadPersonalMemoryDetailNative).toHaveBeenCalledWith(detail);
    expect(raw.PreviewPersonalChatWithMemoryNative).not.toHaveBeenCalled();
    const plan={...q,chat_id,run_id,created_at,valid_until,review_digest:c.review_digest,memory_digest:c.memory_digest,status:"reviewable",credential_status:"not_checked",max_cost_usd:0.001,max_requests:1,memory,memory_text:"已选记忆原样上下文"};
    raw.PreviewPersonalChatWithMemoryNative.mockResolvedValueOnce(plan);expect(await desktop.previewPersonalChatWithMemoryNative(q)).toEqual(plan);
    expect(raw.PreviewPersonalChatWithMemoryNative).toHaveBeenCalledTimes(1);expect(raw.PreviewPersonalChatWithMemoryNative).toHaveBeenCalledWith(q);
    expect(raw.ConfirmPersonalChatWithMemoryNative).not.toHaveBeenCalled();expect(raw.ReadPersonalMemoryListNative).toHaveBeenCalledTimes(1);expect(raw.ReadPersonalMemoryDetailNative).toHaveBeenCalledTimes(1);
    let resolve!:(v:unknown)=>void;raw.ConfirmPersonalChatWithMemoryNative.mockImplementationOnce(()=>new Promise(r=>{resolve=r}));
    const running=desktop.confirmPersonalChatWithMemoryNative(c);
    expect(raw.ConfirmPersonalChatWithMemoryNative).toHaveBeenCalledWith(c);expect(raw.ConfirmPersonalChatWithMemoryNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadPersonalChatStatusNative).not.toHaveBeenCalled();expect(raw.RequestPersonalChatStopNative).not.toHaveBeenCalled();
    raw.RequestPersonalChatStopNative.mockResolvedValueOnce({chat_id,review_digest:c.review_digest,status:"stopping"});
    expect(await desktop.requestPersonalChatStopNative({chat_id,review_digest:c.review_digest})).toEqual({chat_id,review_digest:c.review_digest,status:"stopping"});
    const done={chat_id,run_id,status:"completed",role:q.role,memory_id,memory_digest:c.memory_digest,question:q.question,answer:"合成答复",verification:"synthetic"};
    resolve(done);expect(await running).toEqual(done);expect(raw.ReadPersonalChatStatusNative).not.toHaveBeenCalled();
    raw.ReadPersonalChatStatusNative.mockResolvedValueOnce(done);expect(await desktop.readPersonalChatStatusNative(chat_id)).toEqual(done);
    expect(raw.ReadPersonalChatStatusNative).toHaveBeenCalledWith(chat_id);expect(raw.ReadPersonalChatStatusNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadPersonalMemoryListNative).toHaveBeenCalledTimes(1);expect(raw.ReadPersonalMemoryDetailNative).toHaveBeenCalledTimes(1);noFallback();
  });
  it("失效和未核对无自动刷新原资料、重发、重新选择或冷读，不借旧首轮扩大权限",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    const blocked={...q,status:"blocked",reason:"memory_unavailable",credential_status:"not_checked",max_cost_usd:0};
    raw.PreviewPersonalChatWithMemoryNative.mockResolvedValueOnce(blocked);expect(await desktop.previewPersonalChatWithMemoryNative(q)).toEqual(blocked);
    expect(raw.ConfirmPersonalChatWithMemoryNative).not.toHaveBeenCalled();
    raw.ConfirmPersonalChatWithMemoryNative.mockRejectedValueOnce(new Error("记忆已经变化"));
    await expect(desktop.confirmPersonalChatWithMemoryNative(c)).rejects.toThrow("记忆已经变化");
    const unknown={chat_id,memory_id,memory_digest:c.memory_digest,status:"unconfirmed"};
    raw.ConfirmPersonalChatWithMemoryNative.mockResolvedValueOnce(unknown);expect(await desktop.confirmPersonalChatWithMemoryNative(c)).toEqual(unknown);
    expect(raw.PreviewPersonalChatWithMemoryNative).toHaveBeenCalledTimes(1);expect(raw.ConfirmPersonalChatWithMemoryNative).toHaveBeenCalledTimes(2);
    for(const fn of [raw.ReadPersonalMemoryListNative,raw.ReadPersonalMemoryDetailNative,raw.ReadPersonalChatStatusNative,raw.RequestPersonalChatStopNative])expect(fn).not.toHaveBeenCalled();noFallback();
  });
  it.each(["http","demo","cached"])("%s 原生之外调用客户端或缓存绑定均拒绝",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");const p=Bindings.PreviewPersonalChatWithMemoryNative,s=Bindings.ConfirmPersonalChatWithMemoryNative;delete win.__YIFOLD_HOST__;
    expect(desktop.nativePersonalChatWithMemoryAvailable()).toBe(false);await expect(p(q)).rejects.toThrow();await expect(s(c)).rejects.toThrow();
    await expect(desktop.previewPersonalChatWithMemoryNative(q)).rejects.toThrow();await expect(desktop.confirmPersonalChatWithMemoryNative(c)).rejects.toThrow();
    expect(raw.PreviewPersonalChatWithMemoryNative).not.toHaveBeenCalled();expect(raw.ConfirmPersonalChatWithMemoryNative).not.toHaveBeenCalled();noFallback();
  });
  it("精确一条原记忆、同角色/原问题/base；确认原编号、独立摘要、双同意、规范UTC五分钟",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    for(const [fn,dto] of [[Bindings.PreviewPersonalChatWithMemoryNative,q],[Bindings.ConfirmPersonalChatWithMemoryNative,c]] as const){
      const call=fn as (...a:unknown[])=>Promise<unknown>;await expect(call()).rejects.toThrow();await expect(call(dto,{})).rejects.toThrow();
      const getter=vi.fn(),hidden=Object.defineProperty({...dto},"memory_id",{enumerable:false}),access=Object.defineProperty({...dto},"memory_id",{get:getter});
      for(const invalid of [Object.create(dto),hidden,access,{...dto,[Symbol()]:true},{...dto,role:"coding"},{...dto,memory_id:[memory_id]},{...dto,memory_id:run_id},{...dto,base_digest:"bad"},{...dto,question:""},{...dto,question:" \n\t"},{...dto,question:"甲\u202e乙"},{...dto,question:"\ud800"},{...dto,question:"字".repeat(2731)},{...dto,memory_ids:[memory_id]},{...dto,memory},{...dto,memory_text:"伪造文本"},{...dto,source:"fake"},{...dto,kind:"preference"},{...dto,history:[]},{...dto,allow_history_send:true},{...dto,agenda:true},{...dto,model:"other"},{...dto,provider:"other"},{...dto,path:"/tmp"},{...dto,workspace:"/tmp"}])await expect(call(invalid)).rejects.toThrow();
      expect(getter).not.toHaveBeenCalled();
      for(const key of Object.keys(dto)){const missing={...dto} as Record<string,unknown>;delete missing[key];await expect(call(missing)).rejects.toThrow();}
    }
    const p=desktop.previewPersonalChatWithMemoryNative as (...a:unknown[])=>Promise<unknown>,s=desktop.confirmPersonalChatWithMemoryNative as (...a:unknown[])=>Promise<unknown>;
    await expect(p({...q,allow_memory_send:true})).rejects.toThrow();await expect(p(q,{})).rejects.toThrow();await expect(s(c,{})).rejects.toThrow();
    for(const invalid of [{chat_id:run_id},{run_id:chat_id},{review_digest:c.base_digest},{review_digest:c.memory_digest},{review_digest:"bad"},{memory_digest:"bad"},{memory_digest:c.base_digest},{allow_model_send:false},{allow_model_send:"true"},{allow_memory_send:false},{allow_memory_send:"true"},{created_at:"0000-01-01T00:00:00Z"},{created_at:"2026-12-27T04:00:00.123456789+00:00"},{created_at:"2026-02-30T04:00:00Z"},{valid_until:"2026-12-27T04:05:00.123456788Z"},{valid_until:"2026-12-27T04:06:00.123456789Z"}])await expect(s({...c,...invalid})).rejects.toThrow();
    expect(raw.PreviewPersonalChatWithMemoryNative).not.toHaveBeenCalled();expect(raw.ConfirmPersonalChatWithMemoryNative).not.toHaveBeenCalled();noFallback();
    const exact={...q,role:"explorer",question:"字".repeat(2730)+"ab"};await p(exact);expect(raw.PreviewPersonalChatWithMemoryNative).toHaveBeenCalledWith(exact);
    await s(c);expect(raw.ConfirmPersonalChatWithMemoryNative).toHaveBeenCalledWith(c);
  });
  it("原生缺新方法或必要既有选择/状态方法均隐藏能力，旧无记忆方法仍不被调用",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,ConfirmPersonalChatWithMemoryNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalChatWithMemoryAvailable()).toBe(false);expect(desktop.nativePersonalChatAvailable()).toBe(true);
    await expect(desktop.confirmPersonalChatWithMemoryNative(c)).rejects.toThrow();expect(raw.ConfirmPersonalChatWithMemoryNative).not.toHaveBeenCalled();
    for(const name of ["ReadPersonalMemoryListNative","ReadPersonalMemoryDetailNative","ReadPersonalChatStatusNative","RequestPersonalChatStopNative"] as const){
      vi.resetModules();vi.doMock(path,()=>({...raw,[name]:undefined}));expect((await import("../desktop/client")).desktop.nativePersonalChatWithMemoryAvailable()).toBe(false);
    }
    noFallback();
  });
});
