import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),ListPersonalCalendarNative:vi.fn(),ReadPersonalCalendarStatusNative:vi.fn(),PreviewPersonalCalendarAddNative:vi.fn(),ConfirmPersonalCalendarAddNative:vi.fn(),PreviewPersonalCalendarCancelNative:vi.fn(),ConfirmPersonalCalendarCancelNative:vi.fn(),
  ListPersonalTodosNative:vi.fn(),ConfirmPersonalTodoCompleteNative:vi.fn(),CheckPersonalTodoReminderNative:vi.fn(),ReadAttention:vi.fn(),StartRun:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const digest=(s:string)=>"sha256:"+s.repeat(64);
const id="item_123_"+"a".repeat(22),other="item_234_"+"b".repeat(22),adjacent="item_345_"+"c".repeat(22);
const created_at="2026-12-27T01:00:00.123456789Z",valid_until="2026-12-27T01:05:00.123456789Z";
const start_at="2026-12-23T23:00:00.000000001+08:00",end_at="2026-12-24T01:00:00.000000001+08:00";
const q={base_digest:digest("1"),text:"旧日期跨日事件",start_at,end_at};
const add={...q,record_id:id,created_at,valid_until,review_digest:digest("2"),allow_local_calendar:true as const};
const cancelQ={base_digest:digest("3"),record_id:id},reviewed_at="2026-12-27T01:10:00.123456789Z",cancelValid="2026-12-27T01:15:00.123456789Z";
const cancel={...cancelQ,reviewed_at,valid_until:cancelValid,review_digest:digest("4"),allow_local_calendar:true as const};
const first={id,text:q.text,created_at,start_at:"2026-12-23T15:00:00.000000001Z",end_at:"2026-12-23T17:00:00.000000001Z",state:"open",displayable:true,can_cancel:true,conflicts:[other]};
const overlap={...first,id:other,text:"交叠",start_at:"2026-12-23T16:00:00Z",end_at:"2026-12-23T16:30:00Z",conflicts:[id]};
const after={...first,id:adjacent,text:"相邻",start_at:first.end_at,end_at:"2026-12-23T18:00:00Z",conflicts:[]};
const cancelled_at="2026-12-27T01:11:00.123456789Z",closed={...first,state:"cancelled",can_cancel:false,cancelled_at,conflicts:[]};
const list={base_digest:q.base_digest,status:"checked",items:[first,overlap,after]};
const pAdd={base_digest:q.base_digest,status:"reviewable",record_id:id,created_at,valid_until,review_digest:add.review_digest,candidate:first};
const pCancel={...cancelQ,status:"reviewable",record:first,reviewed_at,valid_until:cancelValid,review_digest:cancel.review_digest};
const rAdd={action:"add",record_id:id,base_digest:q.base_digest,review_digest:add.review_digest,status:"applied",new_digest:cancelQ.base_digest,record:first};
const rCancel={action:"cancel",record_id:id,base_digest:cancel.base_digest,review_digest:cancel.review_digest,status:"applied",new_digest:digest("5"),record:closed};
const methods=["ListPersonalCalendarNative","ReadPersonalCalendarStatusNative","PreviewPersonalCalendarAddNative","ConfirmPersonalCalendarAddNative","PreviewPersonalCalendarCancelNative","ConfirmPersonalCalendarCancelNative"] as const;
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noFallback(){for(const fn of [raw.ListPersonalTodosNative,raw.ConfirmPersonalTodoCompleteNative,raw.CheckPersonalTodoReminderNative,raw.ReadAttention,raw.StartRun])expect(fn).not.toHaveBeenCalled()}
describe("原生固定本机日历精确新增/取消桥",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("显式列表、UTC预览、保留原offset确认、另行原ID取消及冷读；显示真实重叠不自动处理",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalCalendarAvailable()).toBe(true);
    raw.ListPersonalCalendarNative.mockResolvedValueOnce(list);expect(await desktop.listPersonalCalendarNative()).toEqual(list);expect(raw.ListPersonalCalendarNative).toHaveBeenCalledWith();
    expect(raw.PreviewPersonalCalendarAddNative).not.toHaveBeenCalled();
    raw.PreviewPersonalCalendarAddNative.mockResolvedValueOnce(pAdd);expect(await desktop.previewPersonalCalendarAddNative(q)).toEqual(pAdd);
    expect(raw.PreviewPersonalCalendarAddNative).toHaveBeenCalledWith(q);expect(raw.ConfirmPersonalCalendarAddNative).not.toHaveBeenCalled();
    raw.ConfirmPersonalCalendarAddNative.mockResolvedValueOnce(rAdd);expect(await desktop.confirmPersonalCalendarAddNative(add)).toEqual(rAdd);
    expect(raw.ConfirmPersonalCalendarAddNative).toHaveBeenCalledWith(add);expect(raw.ReadPersonalCalendarStatusNative).not.toHaveBeenCalled();
    const found={record_id:id,status:"found",base_digest:cancelQ.base_digest,record:first};
    raw.ReadPersonalCalendarStatusNative.mockResolvedValueOnce(found);expect(await desktop.readPersonalCalendarStatusNative(id)).toEqual(found);
    raw.PreviewPersonalCalendarCancelNative.mockResolvedValueOnce(pCancel);expect(await desktop.previewPersonalCalendarCancelNative(cancelQ)).toEqual(pCancel);
    expect(raw.ConfirmPersonalCalendarCancelNative).not.toHaveBeenCalled();
    raw.ConfirmPersonalCalendarCancelNative.mockResolvedValueOnce(rCancel);expect(await desktop.confirmPersonalCalendarCancelNative(cancel)).toEqual(rCancel);
    expect(raw.ConfirmPersonalCalendarCancelNative).toHaveBeenCalledWith(cancel);for(const m of methods)expect(raw[m]).toHaveBeenCalledTimes(1);noFallback();
  });
  it("已存在/未核对/错误不自动确认、新建、取消、刷新或连接外部",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    const existing={base_digest:q.base_digest,status:"existing",record_id:id,existing:first};
    raw.PreviewPersonalCalendarAddNative.mockResolvedValueOnce(existing);expect(await desktop.previewPersonalCalendarAddNative(q)).toEqual(existing);expect(raw.ConfirmPersonalCalendarAddNative).not.toHaveBeenCalled();
    const unknown={action:"add",record_id:id,base_digest:q.base_digest,review_digest:add.review_digest,status:"unconfirmed"};
    raw.ConfirmPersonalCalendarAddNative.mockResolvedValueOnce(unknown);expect(await desktop.confirmPersonalCalendarAddNative(add)).toEqual(unknown);
    raw.PreviewPersonalCalendarCancelNative.mockResolvedValueOnce({...cancelQ,status:"existing",record:closed});
    expect((await desktop.previewPersonalCalendarCancelNative(cancelQ)).review_digest).toBeUndefined();
    raw.ConfirmPersonalCalendarCancelNative.mockRejectedValueOnce(new Error("CAS"));await expect(desktop.confirmPersonalCalendarCancelNative(cancel)).rejects.toThrow("CAS");
    for(const m of ["PreviewPersonalCalendarAddNative","ConfirmPersonalCalendarAddNative","PreviewPersonalCalendarCancelNative","ConfirmPersonalCalendarCancelNative"] as const)expect(raw[m]).toHaveBeenCalledTimes(1);
    expect(raw.ReadPersonalCalendarStatusNative).not.toHaveBeenCalled();expect(raw.ListPersonalCalendarNative).not.toHaveBeenCalled();noFallback();
  });
  it.each(["http","demo","cached"])("%s 客户端和缓存绑定非原生拒绝",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");const cached=methods.map(m=>Bindings[m]) as Array<(...a:unknown[])=>Promise<unknown>>;
    const client=[desktop.listPersonalCalendarNative,desktop.readPersonalCalendarStatusNative,desktop.previewPersonalCalendarAddNative,desktop.confirmPersonalCalendarAddNative,desktop.previewPersonalCalendarCancelNative,desktop.confirmPersonalCalendarCancelNative] as Array<(...a:unknown[])=>Promise<unknown>>;
    delete win.__YIFOLD_HOST__;expect(desktop.nativePersonalCalendarAvailable()).toBe(false);
    const values=[[],[id],[q],[add],[cancelQ],[cancel]];
    for(const [i,m] of methods.entries()){await expect(cached[i](...values[i])).rejects.toThrow();await expect(client[i](...values[i])).rejects.toThrow();expect(raw[m]).not.toHaveBeenCalled();}noFallback();
  });
  it("严格DTO与显式时区、真实日期和纳秒 start<end；拒绝额外字段/外部授权",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    for(const [fn,dto] of [[Bindings.PreviewPersonalCalendarAddNative,q],[Bindings.ConfirmPersonalCalendarAddNative,add],[Bindings.PreviewPersonalCalendarCancelNative,cancelQ],[Bindings.ConfirmPersonalCalendarCancelNative,cancel]] as const){
      const call=fn as (...a:unknown[])=>Promise<unknown>;await expect(call()).rejects.toThrow();await expect(call(dto,{})).rejects.toThrow();
      const getter=vi.fn(),access=Object.defineProperty({...dto},"base_digest",{get:getter}),hidden=Object.defineProperty({...dto},"base_digest",{enumerable:false});
      for(const invalid of [Object.create(dto),access,hidden,{...dto,[Symbol()]:true},{...dto,role:"organizer"},{...dto,location:"x"},{...dto,participants:["x"]},{...dto,calendar_url:"https://example.test"},{...dto,sync:true},{...dto,source:"fake"},{...dto,recurrence:"weekly"},{...dto,model:"other"},{...dto,path:"/tmp"}])await expect(call(invalid)).rejects.toThrow();
      expect(getter).not.toHaveBeenCalled();for(const key of Object.keys(dto)){const missing={...dto} as Record<string,unknown>;delete missing[key];await expect(call(missing)).rejects.toThrow();}
    }
    const p=desktop.previewPersonalCalendarAddNative as (...a:unknown[])=>Promise<unknown>,s=desktop.confirmPersonalCalendarAddNative as (...a:unknown[])=>Promise<unknown>;
    for(const bad of [{start_at:"2026-12-23T15:00:00"},{start_at:"2026-12-23T15:00:00-00:00"},{start_at:"2026-12-23T15:00:00+24:00"},{start_at:"2026-12-23T15:00:00+01:60"},{start_at:"2026-02-30T00:00:00Z"},{start_at:"2026-12-23T15:59:60Z"},{start_at:"2026-12-23T15:00:00.0000000001Z"},{end_at:"2026-12-23T15:00:00.000000001Z"},{end_at:"2026-12-23T15:00:00Z"},{text:"甲\n乙"},{record_id:id}])await expect(p({...q,...bad})).rejects.toThrow();
    for(const bad of [{allow_local_calendar:false},{allow_local_calendar:"true"},{review_digest:q.base_digest},{record_id:"bad"},{created_at:"2026-12-27T01:00:00.123456789+00:00"},{valid_until:"2026-12-27T01:05:00.123456788Z"}])await expect(s({...add,...bad})).rejects.toThrow();
    await expect((Bindings.ListPersonalCalendarNative as (...a:unknown[])=>Promise<unknown>)(undefined)).rejects.toThrow();await expect(Bindings.ReadPersonalCalendarStatusNative("bad")).rejects.toThrow();
    for(const m of methods)expect(raw[m]).not.toHaveBeenCalled();noFallback();
    const edge={...q,start_at:"2026-12-23T15:00:00.000000001Z",end_at:"2026-12-23T16:00:00.000000002+01:00"};
    const edgePlan={...pAdd,candidate:{...first,start_at:"2026-12-23T15:00:00.000000001Z",end_at:"2026-12-23T15:00:00.000000002Z"}};
    raw.PreviewPersonalCalendarAddNative.mockResolvedValueOnce(edgePlan);expect(await p(edge)).toEqual(edgePlan);expect(raw.PreviewPersonalCalendarAddNative).toHaveBeenCalledWith(edge);
  });
  it("列表严格身份/字段/UTC/图一致性（半开区间相邻不冲突；取消空图）；重复及超256拒绝",async()=>{
    win.__YIFOLD_HOST__="wails";const {Bindings}=await import("../desktop/wails-api");const getter=vi.fn(),access=Object.defineProperty({...first},"text",{get:getter});
    for(const invalid of [null,{...list,extra:"bad"},{...list,status:"missing"},{...list,items:null},{...list,items:[first,first]},{...list,items:Array(257).fill(first)},{...list,items:[access]},{...list,items:[{...first,source:"private"}]},{...list,items:[{...first,displayable:false}]},{...list,items:[{...first,conflicts:[id]},overlap]},{...list,items:[{...first,conflicts:[]},overlap]},{...list,items:[{...first,conflicts:[adjacent,other]},overlap,after]},{...list,items:[{...closed,conflicts:[other]},overlap]},{...list,items:[{...first,start_at:"2026-12-23T23:00:00.000000001+08:00"},overlap]},{...list,items:[{...first,end_at:first.start_at},overlap]}]){
      raw.ListPersonalCalendarNative.mockResolvedValueOnce(invalid);await expect(Bindings.ListPersonalCalendarNative()).rejects.toThrow();
    }
    expect(getter).not.toHaveBeenCalled();noFallback();
    raw.ListPersonalCalendarNative.mockResolvedValueOnce({...list,items:[closed,{...overlap,conflicts:[]},after]});
    expect((await Bindings.ListPersonalCalendarNative()).items).toHaveLength(3);
  });
  it("预览/确认/冷读响应同原base/编号、绝对时间、摘要及状态因果；坏候选不可确认",async()=>{
    win.__YIFOLD_HOST__="wails";const {Bindings}=await import("../desktop/wails-api");
    for(const bad of [{...pAdd,base_digest:digest("9")},{...pAdd,candidate:{...first,text:"改写"}},{...pAdd,candidate:{...first,id:other}},{...pAdd,candidate:{...first,end_at:after.end_at}},{...pAdd,review_digest:q.base_digest},{...pAdd,valid_until:"2026-12-27T01:05:00.123456788Z"},{...pAdd,existing:first}]){
      raw.PreviewPersonalCalendarAddNative.mockResolvedValueOnce(bad);await expect(Bindings.PreviewPersonalCalendarAddNative(q)).rejects.toThrow();
    }
    for(const bad of [{...rAdd,record_id:other},{...rAdd,record:{...first,text:"改变"}},{...rAdd,new_digest:q.base_digest},{...rAdd,new_digest:add.review_digest},{...rAdd,status:"unconfirmed"},{...rAdd,action:"cancel"}]){
      raw.ConfirmPersonalCalendarAddNative.mockResolvedValueOnce(bad);await expect(Bindings.ConfirmPersonalCalendarAddNative(add)).rejects.toThrow();
    }
    for(const bad of [{...pCancel,record:closed},{...pCancel,status:"existing"},{...pCancel,record:{...first,id:other}},{...pCancel,review_digest:cancelQ.base_digest}]){
      raw.PreviewPersonalCalendarCancelNative.mockResolvedValueOnce(bad);await expect(Bindings.PreviewPersonalCalendarCancelNative(cancelQ)).rejects.toThrow();
    }
    for(const bad of [{...rCancel,record:first},{...rCancel,record:{...closed,cancelled_at:cancelValid}},{...rCancel,record:{...closed,cancelled_at:created_at}},{...rCancel,new_digest:cancel.review_digest}]){
      raw.ConfirmPersonalCalendarCancelNative.mockResolvedValueOnce(bad);await expect(Bindings.ConfirmPersonalCalendarCancelNative(cancel)).rejects.toThrow();
    }
    for(const bad of [{record_id:id,status:"found",base_digest:q.base_digest,record:overlap},{record_id:other,status:"not_found"},{record_id:id,status:"not_found",record:first}]){
      raw.ReadPersonalCalendarStatusNative.mockResolvedValueOnce(bad);await expect(Bindings.ReadPersonalCalendarStatusNative(id)).rejects.toThrow();
    }noFallback();
  });
  it("旧原生缺任一日历方法独立隐藏，拒绝旧CLI或待办回退",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,ConfirmPersonalCalendarCancelNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalCalendarAvailable()).toBe(false);
    await expect(desktop.confirmPersonalCalendarCancelNative(cancel)).rejects.toThrow();expect(raw.ConfirmPersonalCalendarCancelNative).not.toHaveBeenCalled();noFallback();
  });
});
