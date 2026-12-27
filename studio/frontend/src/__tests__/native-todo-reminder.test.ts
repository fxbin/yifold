import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),PreviewPersonalTodoReminderNative:vi.fn(),ConfirmPersonalTodoReminderNative:vi.fn(),
  ReadPersonalTodoReminderStatusNative:vi.fn(),CheckPersonalTodoReminderNative:vi.fn(),ControlPersonalTodoReminderNative:vi.fn(),
  ListPersonalTodosNative:vi.fn(),ReadPersonalTodoStatusNative:vi.fn(),PreviewPersonalTodoAddNative:vi.fn(),ConfirmPersonalTodoCompleteNative:vi.fn(),
  PreviewSignalMandateNative:vi.fn(),TickSignalMandateNative:vi.fn(),ControlSignalMandateNative:vi.fn(),StartSignalWatchNative:vi.fn(),StartRun:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const digest=(s:string)=>"sha256:"+s.repeat(64);
const record_id="item_123_"+"a".repeat(22),mandate_id="mandate_123_"+"a".repeat(22),reminder_id="item_234_"+"b".repeat(22);
const created_at="2026-12-27T01:00:00.123456789Z",due_at="2026-12-27T01:30:00.123456789Z",until="2026-12-27T02:00:00.123456789Z",valid_until="2026-12-27T01:05:00.123456789Z";
const q={base_digest:digest("1"),record_id,duration_hours:1};
const c={...q,mandate_id,reminder_id,record_digest:digest("2"),review_digest:digest("3"),created_at,due_at,until,valid_until,allow_local_reminder:true as const};
const check={mandate_id,revision:1,allow_local_reminder:true as const},control={mandate_id,revision:1,action:"pause" as const};
const item={id:record_id,text:"本机待办",created_at,due_at,state:"open",displayable:true,can_complete:true};
const armed={mandate_id,record_id,reminder_id,revision:1,created_at,due_at,until,updated_at:created_at,state:"armed",phase:"waiting",status:"checked"};
const methods=["PreviewPersonalTodoReminderNative","ConfirmPersonalTodoReminderNative","ReadPersonalTodoReminderStatusNative","CheckPersonalTodoReminderNative","ControlPersonalTodoReminderNative"] as const;
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noFallback(){for(const fn of [raw.PreviewPersonalTodoAddNative,raw.ConfirmPersonalTodoCompleteNative,raw.PreviewSignalMandateNative,raw.TickSignalMandateNative,raw.ControlSignalMandateNative,raw.StartSignalWatchNative,raw.StartRun])expect(fn).not.toHaveBeenCalled()}
describe("原生一次到期待办提醒精确桥",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("用户选定原待办，预览、确认、原编号查/控/检查各自显式，不自动提醒或读取新资料",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalTodoReminderAvailable()).toBe(true);
    const plan={...q,status:"reviewable",mandate_id,reminder_id,record_digest:c.record_digest,review_digest:c.review_digest,created_at,due_at,until,valid_until,record:item};
    raw.PreviewPersonalTodoReminderNative.mockResolvedValueOnce(plan);expect(await desktop.previewPersonalTodoReminderNative(q)).toEqual(plan);
    expect(raw.PreviewPersonalTodoReminderNative).toHaveBeenCalledWith(q);expect(raw.ConfirmPersonalTodoReminderNative).not.toHaveBeenCalled();
    expect(raw.CheckPersonalTodoReminderNative).not.toHaveBeenCalled();expect(raw.ReadPersonalTodoReminderStatusNative).not.toHaveBeenCalled();
    raw.ConfirmPersonalTodoReminderNative.mockResolvedValueOnce(armed);expect(await desktop.confirmPersonalTodoReminderNative(c)).toEqual(armed);
    expect(raw.ConfirmPersonalTodoReminderNative).toHaveBeenCalledTimes(1);expect(raw.ConfirmPersonalTodoReminderNative).toHaveBeenCalledWith(c);
    expect(raw.CheckPersonalTodoReminderNative).not.toHaveBeenCalled();expect(raw.ReadPersonalTodoReminderStatusNative).not.toHaveBeenCalled();
    raw.ReadPersonalTodoReminderStatusNative.mockResolvedValueOnce(armed);expect(await desktop.readPersonalTodoReminderStatusNative(mandate_id)).toEqual(armed);
    expect(raw.ReadPersonalTodoReminderStatusNative).toHaveBeenCalledWith(mandate_id);expect(raw.ReadPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);
    const paused={...armed,revision:2,state:"paused",phase:"paused"};
    raw.ControlPersonalTodoReminderNative.mockResolvedValueOnce(paused);expect(await desktop.controlPersonalTodoReminderNative(control)).toEqual(paused);expect(raw.ControlPersonalTodoReminderNative).toHaveBeenCalledWith(control);
    const final={...armed,revision:4,state:"created",phase:"created",reminder_created_at:due_at,reminder_observation:"found"};
    const dueCheck={...check,revision:3};raw.CheckPersonalTodoReminderNative.mockResolvedValueOnce(final);
    expect(await desktop.checkPersonalTodoReminderNative(dueCheck)).toEqual(final);expect(raw.CheckPersonalTodoReminderNative).toHaveBeenCalledTimes(1);expect(raw.CheckPersonalTodoReminderNative).toHaveBeenCalledWith(dueCheck);
    expect(raw.ReadPersonalTodoReminderStatusNative).toHaveBeenCalledTimes(1);expect(raw.ListPersonalTodosNative).not.toHaveBeenCalled();expect(raw.ReadPersonalTodoStatusNative).not.toHaveBeenCalled();noFallback();
  });
  it("existing和pending/unknown不自动再次确认、检查或读取，局部失败不走旧命令",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    raw.PreviewPersonalTodoReminderNative.mockResolvedValueOnce({...q,status:"existing",existing:armed});
    expect((await desktop.previewPersonalTodoReminderNative(q)).review_digest).toBeUndefined();expect(raw.ConfirmPersonalTodoReminderNative).not.toHaveBeenCalled();
    raw.CheckPersonalTodoReminderNative.mockResolvedValueOnce({...armed,status:"unconfirmed",state:"pending",phase:"pending",reminder_observation:"unconfirmed"});
    const pending=await desktop.checkPersonalTodoReminderNative(check);
    expect(pending).toMatchObject({mandate_id,status:"unconfirmed",phase:"pending",reminder_observation:"unconfirmed"});
    const unknown={mandate_id,status:"unconfirmed"};
    raw.CheckPersonalTodoReminderNative.mockResolvedValueOnce(unknown);expect(await desktop.checkPersonalTodoReminderNative(check)).toEqual(unknown);
    raw.ControlPersonalTodoReminderNative.mockRejectedValueOnce(new Error("revision changed"));await expect(desktop.controlPersonalTodoReminderNative(control)).rejects.toThrow("revision changed");
    expect(raw.CheckPersonalTodoReminderNative).toHaveBeenCalledTimes(2);expect(raw.PreviewPersonalTodoReminderNative).toHaveBeenCalledTimes(1);expect(raw.ReadPersonalTodoReminderStatusNative).not.toHaveBeenCalled();expect(raw.ConfirmPersonalTodoReminderNative).not.toHaveBeenCalled();noFallback();
  });
  it.each(["http","demo","cached"])("%s 非原生客户端及缓存绑定均拒绝",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const clients=[desktop.previewPersonalTodoReminderNative,desktop.confirmPersonalTodoReminderNative,desktop.readPersonalTodoReminderStatusNative,desktop.checkPersonalTodoReminderNative,desktop.controlPersonalTodoReminderNative] as Array<(v:unknown)=>Promise<unknown>>;
    const cached=methods.map(m=>Bindings[m]) as Array<(v:unknown)=>Promise<unknown>>;const values=[q,c,mandate_id,check,control];
    delete win.__YIFOLD_HOST__;expect(desktop.nativePersonalTodoReminderAvailable()).toBe(false);
    for(const [i,name] of methods.entries()){await expect(clients[i](values[i])).rejects.toThrow();await expect(cached[i](values[i])).rejects.toThrow();expect(raw[name]).not.toHaveBeenCalled();}
    noFallback();
  });
  it("精确单次授权、原ID及确定性同待办委托、绝对UTC期限、原修订和分离摘要",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    for(const [fn,dto] of [[Bindings.PreviewPersonalTodoReminderNative,q],[Bindings.ConfirmPersonalTodoReminderNative,c],[Bindings.CheckPersonalTodoReminderNative,check],[Bindings.ControlPersonalTodoReminderNative,control]] as const){
      const call=fn as (...a:unknown[])=>Promise<unknown>;await expect(call()).rejects.toThrow();await expect(call(dto,{})).rejects.toThrow();
      const k=Object.keys(dto)[0],getter=vi.fn(),hidden=Object.defineProperty({...dto},k,{enumerable:false}),access=Object.defineProperty({...dto},k,{get:getter});
      for(const invalid of [Object.create(dto),hidden,access,{...dto,[Symbol()]:true},{...dto,role:"organizer"},{...dto,text:"任意提醒"},{...dto,title:"任意标题"},{...dto,source:"fake"},{...dto,every_minutes:15},{...dto,checks:2},{...dto,os_notification:true},{...dto,external:true},{...dto,model:"other"},{...dto,workspace:"/tmp"}])await expect(call(invalid)).rejects.toThrow();
      expect(getter).not.toHaveBeenCalled();
      for(const key of Object.keys(dto)){const missing={...dto} as Record<string,unknown>;delete missing[key];await expect(call(missing)).rejects.toThrow();}
    }
    const p=desktop.previewPersonalTodoReminderNative as (...a:unknown[])=>Promise<unknown>,s=desktop.confirmPersonalTodoReminderNative as (...a:unknown[])=>Promise<unknown>;
    for(const invalid of [{record_id:mandate_id},{base_digest:"bad"},{duration_hours:0},{duration_hours:1.1},{duration_hours:2161},{allow_local_reminder:true}])await expect(p({...q,...invalid})).rejects.toThrow();
    for(const invalid of [{mandate_id:"mandate_999_"+"a".repeat(22)},{reminder_id:mandate_id},{reminder_id:record_id},{review_digest:c.base_digest},{record_digest:c.base_digest},{review_digest:c.record_digest},{review_digest:"bad"},{allow_local_reminder:false},{allow_local_reminder:"true"},{created_at:"2026-12-27T01:00:00.123456789+00:00"},{due_at:until},{due_at:"2026-12-27T02:00:00.12345679Z"},{due_at:"bad"},{until:"2026-12-27T02:00:00.123456788Z"},{until:"2026-12-27T03:00:00.123456789Z"},{valid_until:"2026-12-27T01:05:00.123456788Z"}])await expect(s({...c,...invalid})).rejects.toThrow();
    for(const revision of [0,-1,1.1,"1",Number.MAX_SAFE_INTEGER+1]){await expect((Bindings.CheckPersonalTodoReminderNative as(a:unknown)=>Promise<unknown>)({...check,revision})).rejects.toThrow();await expect((Bindings.ControlPersonalTodoReminderNative as(a:unknown)=>Promise<unknown>)({...control,revision})).rejects.toThrow();}
    await expect((Bindings.CheckPersonalTodoReminderNative as(a:unknown)=>Promise<unknown>)({...check,allow_local_reminder:false})).rejects.toThrow();
    await expect((Bindings.ControlPersonalTodoReminderNative as(a:unknown)=>Promise<unknown>)({...control,action:"check"})).rejects.toThrow();
    await expect((Bindings.ControlPersonalTodoReminderNative as(a:unknown)=>Promise<unknown>)({...control,allow_local_reminder:true})).rejects.toThrow();
    await expect(Bindings.ReadPersonalTodoReminderStatusNative(record_id)).rejects.toThrow();await expect((Bindings.ReadPersonalTodoReminderStatusNative as(...a:unknown[])=>Promise<unknown>)(mandate_id,{})).rejects.toThrow();
    for(const m of methods)expect(raw[m]).not.toHaveBeenCalled();noFallback();
    await p({...q,duration_hours:2160});expect(raw.PreviewPersonalTodoReminderNative).toHaveBeenCalledWith({...q,duration_hours:2160});
    await s(c);expect(raw.ConfirmPersonalTodoReminderNative).toHaveBeenCalledWith(c);
    const edge={...c,due_at:"2026-12-27T02:00:00.123456788Z"};await s(edge);expect(raw.ConfirmPersonalTodoReminderNative).toHaveBeenCalledWith(edge);
  });
  it("旧版缺专属方法不显示该能力，不调用旧CLI/信号路径",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,CheckPersonalTodoReminderNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalTodoReminderAvailable()).toBe(false);
    await expect(desktop.checkPersonalTodoReminderNative(check)).rejects.toThrow();expect(raw.CheckPersonalTodoReminderNative).not.toHaveBeenCalled();noFallback();
  });
});
