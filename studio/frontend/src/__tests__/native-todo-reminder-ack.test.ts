import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),ReadPersonalTodoReminderAckStatusNative:vi.fn(),PreviewPersonalTodoReminderAckNative:vi.fn(),ConfirmPersonalTodoReminderAckNative:vi.fn(),
  ReadPersonalTodoReminderStatusNative:vi.fn(),CheckPersonalTodoReminderNative:vi.fn(),ControlPersonalTodoReminderNative:vi.fn(),
  ConfirmPersonalTodoReminderNative:vi.fn(),ConfirmPersonalTodoCompleteNative:vi.fn(),ReadPersonalTodoStatusNative:vi.fn(),
  StartPersonalTodoReminderWaitNative:vi.fn(),RequestPersonalTodoReminderWaitStopNative:vi.fn(),StartRun:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const digest=(s:string)=>"sha256:"+s.repeat(64);
const mandate_id="mandate_123_"+"a".repeat(22),todo_id="item_123_"+"a".repeat(22),reminder_id="item_456_"+"b".repeat(22);
const q={mandate_id,reminder_id},preview={...q,base_digest:digest("1")};
const created_at="2026-12-27T01:00:00.123456789Z",reviewed_at="2026-12-28T01:00:00.123456789Z",valid_until="2026-12-28T01:05:00.123456789Z",closed_at="2026-12-28T01:04:59.123456789Z";
const c={...preview,reviewed_at,valid_until,review_digest:digest("2"),allow_local_acknowledge:true as const};
const open={...preview,todo_id,created_at,status:"open"};
const closed={...open,status:"closed",closed_at};
const plan={...preview,status:"reviewable",view:open,reviewed_at,valid_until,review_digest:c.review_digest};
const existing={...preview,status:"existing",view:closed};
const receipt={...preview,review_digest:c.review_digest,status:"applied",new_digest:digest("3"),closed_at};
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noFallback(){for(const fn of [raw.ReadPersonalTodoReminderStatusNative,raw.CheckPersonalTodoReminderNative,raw.ControlPersonalTodoReminderNative,raw.ConfirmPersonalTodoReminderNative,raw.ConfirmPersonalTodoCompleteNative,raw.ReadPersonalTodoStatusNative,raw.StartPersonalTodoReminderWaitNative,raw.RequestPersonalTodoReminderWaitStopNative,raw.StartRun])expect(fn).not.toHaveBeenCalled()}
describe("原生精确已创建提醒的已阅桥",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("原提醒冷读→明确预览→另行确认，返回闭合元数据不完成待办或重新检查",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalTodoReminderAckAvailable()).toBe(true);
    raw.ReadPersonalTodoReminderAckStatusNative.mockResolvedValueOnce(open);expect(await desktop.readPersonalTodoReminderAckStatusNative(q)).toEqual(open);
    expect(raw.ReadPersonalTodoReminderAckStatusNative).toHaveBeenCalledWith(q);expect(raw.PreviewPersonalTodoReminderAckNative).not.toHaveBeenCalled();
    raw.PreviewPersonalTodoReminderAckNative.mockResolvedValueOnce(plan);expect(await desktop.previewPersonalTodoReminderAckNative(preview)).toEqual(plan);
    expect(raw.PreviewPersonalTodoReminderAckNative).toHaveBeenCalledWith(preview);expect(raw.ConfirmPersonalTodoReminderAckNative).not.toHaveBeenCalled();noFallback();
    raw.ConfirmPersonalTodoReminderAckNative.mockResolvedValueOnce(receipt);expect(await desktop.confirmPersonalTodoReminderAckNative(c)).toEqual(receipt);
    expect(raw.ConfirmPersonalTodoReminderAckNative).toHaveBeenCalledWith(c);expect(raw.ConfirmPersonalTodoReminderAckNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadPersonalTodoReminderAckStatusNative).toHaveBeenCalledTimes(1);expect(raw.PreviewPersonalTodoReminderAckNative).toHaveBeenCalledTimes(1);noFallback();
    const newClosed={...closed,base_digest:receipt.new_digest};raw.ReadPersonalTodoReminderAckStatusNative.mockResolvedValueOnce(newClosed);
    expect(await desktop.readPersonalTodoReminderAckStatusNative(q)).toEqual(newClosed);expect(raw.ReadPersonalTodoReminderAckStatusNative).toHaveBeenCalledTimes(2);noFallback();
  });
  it("已闭合/未知/错误不自动确认, 旧提醒或待办路径不被用作回退",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    for(const status of ["not_found","not_created","unconfirmed"] as const){raw.ReadPersonalTodoReminderAckStatusNative.mockResolvedValueOnce({...q,status});expect(await desktop.readPersonalTodoReminderAckStatusNative(q)).toEqual({...q,status});}
    raw.PreviewPersonalTodoReminderAckNative.mockResolvedValueOnce(existing);expect(await desktop.previewPersonalTodoReminderAckNative(preview)).toEqual(existing);
    expect(raw.ConfirmPersonalTodoReminderAckNative).not.toHaveBeenCalled();
    const unknown={...preview,review_digest:c.review_digest,status:"unconfirmed"};raw.ConfirmPersonalTodoReminderAckNative.mockResolvedValueOnce(unknown);expect(await desktop.confirmPersonalTodoReminderAckNative(c)).toEqual(unknown);
    raw.ConfirmPersonalTodoReminderAckNative.mockRejectedValueOnce(new Error("CAS drift"));await expect(desktop.confirmPersonalTodoReminderAckNative(c)).rejects.toThrow("CAS drift");
    expect(raw.ReadPersonalTodoReminderAckStatusNative).toHaveBeenCalledTimes(3);expect(raw.PreviewPersonalTodoReminderAckNative).toHaveBeenCalledTimes(1);expect(raw.ConfirmPersonalTodoReminderAckNative).toHaveBeenCalledTimes(2);noFallback();
  });
  it.each(["http","demo","cached"])("%s 缓存绑定和客户端逐次拒绝非原生",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const methods=[["ReadPersonalTodoReminderAckStatusNative",Bindings.ReadPersonalTodoReminderAckStatusNative,q,desktop.readPersonalTodoReminderAckStatusNative],["PreviewPersonalTodoReminderAckNative",Bindings.PreviewPersonalTodoReminderAckNative,preview,desktop.previewPersonalTodoReminderAckNative],["ConfirmPersonalTodoReminderAckNative",Bindings.ConfirmPersonalTodoReminderAckNative,c,desktop.confirmPersonalTodoReminderAckNative]] as const;
    delete win.__YIFOLD_HOST__;expect(desktop.nativePersonalTodoReminderAckAvailable()).toBe(false);
    for(const [name,bind,value,client] of methods){await expect((bind as(arg:unknown)=>Promise<unknown>)(value)).rejects.toThrow();await expect((client as(arg:unknown)=>Promise<unknown>)(value)).rejects.toThrow();expect(raw[name]).not.toHaveBeenCalled();}noFallback();
  });
  it("请求字段/原ID/摘要/UTC五分钟/明确已阅许可精确互斥，不允许改提醒内容或原委托",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    for(const [fn,dto] of [[Bindings.ReadPersonalTodoReminderAckStatusNative,q],[Bindings.PreviewPersonalTodoReminderAckNative,preview],[Bindings.ConfirmPersonalTodoReminderAckNative,c]] as const){
      const call=fn as (...a:unknown[])=>Promise<unknown>;await expect(call()).rejects.toThrow();await expect(call(dto,{})).rejects.toThrow();
      const getter=vi.fn(),hidden=Object.defineProperty({...dto},"mandate_id",{enumerable:false}),access=Object.defineProperty({...dto},"mandate_id",{get:getter});
      for(const invalid of [Object.create(dto),hidden,access,{...dto,[Symbol()]:true},{...dto,mandate_id:reminder_id},{...dto,reminder_id:mandate_id},{...dto,reminder_id:todo_id},{...dto,role:"organizer"},{...dto,action:"complete"},{...dto,text:"fake"},{...dto,closed_at},{...dto,todo_id},{...dto,revision:1},{...dto,allow_local_reminder:true},{...dto,path:"/tmp"},{...dto,model:"example"}])await expect(call(invalid)).rejects.toThrow();
      expect(getter).not.toHaveBeenCalled();for(const key of Object.keys(dto)){const missing={...dto} as Record<string,unknown>;delete missing[key];await expect(call(missing)).rejects.toThrow();}
    }
    const p=desktop.previewPersonalTodoReminderAckNative as (...a:unknown[])=>Promise<unknown>,s=desktop.confirmPersonalTodoReminderAckNative as (...a:unknown[])=>Promise<unknown>;
    await expect(p({...preview,base_digest:"bad"})).rejects.toThrow();await expect(p({...preview,allow_local_acknowledge:true})).rejects.toThrow();
    await expect(p(preview,{})).rejects.toThrow();await expect(s(c,{})).rejects.toThrow();
    for(const invalid of [{review_digest:"bad"},{review_digest:preview.base_digest},{allow_local_acknowledge:false},{allow_local_acknowledge:"true"},{reviewed_at:"bad"},{reviewed_at:"2026-12-28T01:00:00.123456789+00:00"},{valid_until:"2026-12-28T01:05:00.123456788Z"},{valid_until:"2026-12-28T01:05:00.12345679Z"}])await expect(s({...c,...invalid})).rejects.toThrow();
    for(const fn of [raw.ReadPersonalTodoReminderAckStatusNative,raw.PreviewPersonalTodoReminderAckNative,raw.ConfirmPersonalTodoReminderAckNative])expect(fn).not.toHaveBeenCalled();noFallback();
  });
  it("冷读响应严格原编号/同todo/日期及闭合元数据，未知状态拒绝额外内容或证明",async()=>{
    win.__YIFOLD_HOST__="wails";const {Bindings}=await import("../desktop/wails-api");
    const getter=vi.fn(),access=Object.defineProperty({...open},"todo_id",{get:getter}),hidden=Object.defineProperty({...open},"todo_id",{enumerable:false});
    for(const invalid of [null,{},Object.create(open),access,hidden,{...open,mandate_id:"mandate_999_"+"a".repeat(22)},{...open,reminder_id:"item_999_"+"a".repeat(22)},{...open,todo_id:reminder_id},{...open,todo_id:"item_999_"+"a".repeat(22)},{...open,text:"private"},{...open,proof:"secret"},{...open,closed_at},{...open,created_at:"bad"},{...closed,closed_at:"2026-12-26T01:00:00Z"},{...closed,closed_at:"2026-12-28T01:04:59.123456789+00:00"},{...q,status:"unconfirmed",base_digest:preview.base_digest},{...q,status:"not_found",todo_id},{...q,status:"pending"}]){
      raw.ReadPersonalTodoReminderAckStatusNative.mockResolvedValueOnce(invalid);await expect(Bindings.ReadPersonalTodoReminderAckStatusNative(q)).rejects.toThrow();
    }
    expect(getter).not.toHaveBeenCalled();noFallback();
    raw.ReadPersonalTodoReminderAckStatusNative.mockResolvedValueOnce(closed);expect(await Bindings.ReadPersonalTodoReminderAckStatusNative(q)).toEqual(closed);
  });
  it("预览/确认响应同原请求与证明、状态因果和最小字段；不信任跨编号、过期或假已阅",async()=>{
    win.__YIFOLD_HOST__="wails";const {Bindings}=await import("../desktop/wails-api");
    for(const invalid of [{...plan,base_digest:digest("9")},{...plan,view:{...open,base_digest:digest("9")}},{...plan,view:closed},{...plan,review_digest:preview.base_digest},{...plan,valid_until:"2026-12-28T01:05:00.123456788Z"},{...plan,reviewed_at:"2026-12-26T01:00:00Z"},{...existing,review_digest:c.review_digest},{...existing,view:open},{...plan,proof:"secret"}]){
      raw.PreviewPersonalTodoReminderAckNative.mockResolvedValueOnce(invalid);await expect(Bindings.PreviewPersonalTodoReminderAckNative(preview)).rejects.toThrow();
    }
    for(const invalid of [{...receipt,mandate_id:"mandate_999_"+"a".repeat(22)},{...receipt,base_digest:digest("9")},{...receipt,review_digest:digest("9")},{...receipt,new_digest:preview.base_digest},{...receipt,new_digest:c.review_digest},{...receipt,closed_at:valid_until},{...receipt,closed_at:"2026-12-28T00:59:59Z"},{...receipt,record:closed},{...receipt,status:"unconfirmed"},{...preview,review_digest:c.review_digest,status:"applied"}]){
      raw.ConfirmPersonalTodoReminderAckNative.mockResolvedValueOnce(invalid);await expect(Bindings.ConfirmPersonalTodoReminderAckNative(c)).rejects.toThrow();
    }noFallback();
  });
  it("旧原生缺专用方法或原委托cold能力不显示且不降级",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,ConfirmPersonalTodoReminderAckNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalTodoReminderAckAvailable()).toBe(false);
    await expect(desktop.confirmPersonalTodoReminderAckNative(c)).rejects.toThrow();expect(raw.ConfirmPersonalTodoReminderAckNative).not.toHaveBeenCalled();
    vi.resetModules();vi.doMock(path,()=>({...raw,ReadPersonalTodoReminderStatusNative:undefined}));expect((await import("../desktop/client")).desktop.nativePersonalTodoReminderAckAvailable()).toBe(false);noFallback();
  });
});
