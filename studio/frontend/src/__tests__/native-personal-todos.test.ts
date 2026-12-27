import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),ListPersonalTodosNative:vi.fn(),PreviewPersonalTodoAddNative:vi.fn(),ConfirmPersonalTodoAddNative:vi.fn(),
  PreviewPersonalTodoCompleteNative:vi.fn(),ConfirmPersonalTodoCompleteNative:vi.fn(),ReadPersonalTodoStatusNative:vi.fn(),
  StartRun:vi.fn(),PreviewPersonalMemoryChangeNative:vi.fn(),ConfirmPersonalMemoryChangeNative:vi.fn(),ListSignalWatchHistoryNative:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const digest=(s:string)=>"sha256:"+s.repeat(64),id="item_123_"+"a".repeat(22);
const at="2026-12-27T00:00:00.123456789Z",due="2026-12-28T10:00:00.123456789+08:00",limit="2026-12-27T00:05:00.123456789Z";
const add={base_digest:digest("a"),text:"原始待办 🧪",due_at:due};
const confirmAdd={...add,record_id:id,created_at:at,valid_until:limit,review_digest:digest("b")};
const complete={base_digest:digest("c"),record_id:id};
const confirmComplete={...complete,reviewed_at:at,valid_until:limit,review_digest:digest("d")};
const item={id,text:add.text,created_at:at,due_at:due,state:"open",displayable:true,can_complete:true};
const closed={...item,closed_at:"2026-12-27T00:04:59.123456789Z",state:"closed",can_complete:false};
const methods=["ListPersonalTodosNative","PreviewPersonalTodoAddNative","ConfirmPersonalTodoAddNative","PreviewPersonalTodoCompleteNative","ConfirmPersonalTodoCompleteNative","ReadPersonalTodoStatusNative"] as const;
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noOtherActions(){for(const fn of [raw.StartRun,raw.PreviewPersonalMemoryChangeNative,raw.ConfirmPersonalMemoryChangeNative,raw.ListSignalWatchHistoryNative])expect(fn).not.toHaveBeenCalled()}
describe("原生本机待办新增与完成隔离桥",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});afterEach(reset);
  it("列表/预览/确认/完成/冷读逐次显式，原文字、时间及ID不改写",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalTodosAvailable()).toBe(true);
    const list={base_digest:add.base_digest,status:"missing",items:[]};
    raw.ListPersonalTodosNative.mockResolvedValueOnce(list);expect(await desktop.listPersonalTodosNative()).toEqual(list);
    expect(raw.ListPersonalTodosNative).toHaveBeenCalledWith();
    const p={base_digest:add.base_digest,status:"reviewable",record_id:id,created_at:at,valid_until:limit,review_digest:confirmAdd.review_digest,candidate:item};
    raw.PreviewPersonalTodoAddNative.mockResolvedValueOnce(p);expect(await desktop.previewPersonalTodoAddNative(add)).toEqual(p);
    expect(raw.ConfirmPersonalTodoAddNative).not.toHaveBeenCalled();
    const receipt={action:"add",record_id:id,base_digest:add.base_digest,review_digest:confirmAdd.review_digest,status:"applied",new_digest:complete.base_digest,record:item};
    raw.ConfirmPersonalTodoAddNative.mockResolvedValueOnce(receipt);expect(await desktop.confirmPersonalTodoAddNative(confirmAdd)).toEqual(receipt);
    expect(raw.ReadPersonalTodoStatusNative).not.toHaveBeenCalled();expect(raw.ListPersonalTodosNative).toHaveBeenCalledTimes(1);
    const pc={base_digest:complete.base_digest,status:"reviewable",record:item,reviewed_at:at,valid_until:limit,review_digest:confirmComplete.review_digest};
    raw.PreviewPersonalTodoCompleteNative.mockResolvedValueOnce(pc);expect(await desktop.previewPersonalTodoCompleteNative(complete)).toEqual(pc);
    expect(raw.ConfirmPersonalTodoCompleteNative).not.toHaveBeenCalled();
    const rc={action:"complete",record_id:id,base_digest:complete.base_digest,review_digest:confirmComplete.review_digest,status:"applied",new_digest:digest("e"),record:closed};
    raw.ConfirmPersonalTodoCompleteNative.mockResolvedValueOnce(rc);expect(await desktop.confirmPersonalTodoCompleteNative(confirmComplete)).toEqual(rc);
    expect(raw.ReadPersonalTodoStatusNative).not.toHaveBeenCalled();
    const status={record_id:id,status:"found",base_digest:digest("e"),record:closed};
    raw.ReadPersonalTodoStatusNative.mockResolvedValueOnce(status);expect(await desktop.readPersonalTodoStatusNative(id)).toEqual(status);
    for(const [i,name] of methods.entries()){expect(raw[name]).toHaveBeenCalledTimes(1);if(i>0)expect(raw[name]).toHaveBeenCalledWith([undefined,add,confirmAdd,complete,confirmComplete,id][i]);}
    noOtherActions();
  });
  it("existing及未核对不自动再预览、确认、完成或冷读；不猜测成功",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    raw.PreviewPersonalTodoAddNative.mockResolvedValueOnce({base_digest:add.base_digest,status:"existing",record_id:id,existing:item});
    expect((await desktop.previewPersonalTodoAddNative(add)).review_digest).toBeUndefined();expect(raw.ConfirmPersonalTodoAddNative).not.toHaveBeenCalled();
    const unknown={action:"add",record_id:id,base_digest:add.base_digest,review_digest:confirmAdd.review_digest,status:"unconfirmed"};
    raw.ConfirmPersonalTodoAddNative.mockResolvedValueOnce(unknown);expect(await desktop.confirmPersonalTodoAddNative(confirmAdd)).toEqual(unknown);
    raw.PreviewPersonalTodoCompleteNative.mockResolvedValueOnce({base_digest:complete.base_digest,status:"existing",record:closed});
    expect((await desktop.previewPersonalTodoCompleteNative(complete)).review_digest).toBeUndefined();expect(raw.ConfirmPersonalTodoCompleteNative).not.toHaveBeenCalled();
    raw.ConfirmPersonalTodoCompleteNative.mockRejectedValueOnce(new Error("CAS drift"));
    await expect(desktop.confirmPersonalTodoCompleteNative(confirmComplete)).rejects.toThrow("CAS drift");
    for(const fn of [raw.PreviewPersonalTodoAddNative,raw.ConfirmPersonalTodoAddNative,raw.PreviewPersonalTodoCompleteNative,raw.ConfirmPersonalTodoCompleteNative])expect(fn).toHaveBeenCalledTimes(1);
    expect(raw.ReadPersonalTodoStatusNative).not.toHaveBeenCalled();expect(raw.ListPersonalTodosNative).not.toHaveBeenCalled();noOtherActions();
  });
  it.each(["http","demo","cached"])("%s 不可通过客户端或缓存绑定访问本机待办",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const client=[desktop.listPersonalTodosNative,desktop.previewPersonalTodoAddNative,desktop.confirmPersonalTodoAddNative,
      desktop.previewPersonalTodoCompleteNative,desktop.confirmPersonalTodoCompleteNative,desktop.readPersonalTodoStatusNative] as Array<(...q:unknown[])=>Promise<unknown>>;
    const cached=methods.map(m=>Bindings[m]) as Array<(...q:unknown[])=>Promise<unknown>>;
    delete win.__YIFOLD_HOST__;expect(desktop.nativePersonalTodosAvailable()).toBe(false);
    const args=[[],[add],[confirmAdd],[complete],[confirmComplete],[id]];
    for(const [i,m] of methods.entries()){await expect(client[i](...args[i])).rejects.toThrow();await expect(cached[i](...args[i])).rejects.toThrow();expect(raw[m]).not.toHaveBeenCalled();}
  });
  it("新增与完成互斥DTO、精确记录ID、摘要、时间及单行字节上限",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const list=desktop.listPersonalTodosNative as (...a:unknown[])=>Promise<unknown>;
    for(const bad of [null,undefined,{role:"organizer"},{path:"/tmp"}])await expect(list(bad)).rejects.toThrow();
    const calls=[[Bindings.PreviewPersonalTodoAddNative,add],[Bindings.ConfirmPersonalTodoAddNative,confirmAdd],[Bindings.PreviewPersonalTodoCompleteNative,complete],[Bindings.ConfirmPersonalTodoCompleteNative,confirmComplete]] as const;
    for(const [fn,dto] of calls){
      const call=fn as (...args:unknown[])=>Promise<unknown>;await expect(call()).rejects.toThrow();await expect(call(dto,{})).rejects.toThrow();
      const getter=vi.fn();const hidden=Object.defineProperty({...dto},"base_digest",{enumerable:false});const access=Object.defineProperty({...dto},"base_digest",{get:getter});
      for(const invalid of [Object.create(dto),hidden,access,{...dto,[Symbol()]:true},{...dto,base_digest:"bad"},{...dto,role:"organizer"},{...dto,path:"/tmp"},{...dto,kind:"todo"},{...dto,category:"todo"},{...dto,source:"a"},{...dto,action:"add"},{...dto,calendar:true},{...dto,model:"example"},{...dto,closed_at:at}])await expect(call(invalid)).rejects.toThrow();
      expect(getter).not.toHaveBeenCalled();
      for(const key of Object.keys(dto).filter(key=>key!=="due_at")){const missing={...dto} as Record<string,unknown>;delete missing[key];await expect(call(missing)).rejects.toThrow();}
    }
    for(const invalid of [{record_id:id},{text:""},{text:" 有空格"},{text:"甲\n乙"},{text:"汉".repeat(342)},{text:"\ud800"},{due_at:null},{due_at:undefined},{due_at:"2026-12-28"},{due_at:"0000-01-01T00:00:00Z"},{due_at:"0001-01-01T00:00:00Z"},{due_at:"9999-12-31T23:00:00-02:00"},{due_at:"bad"}])await expect((Bindings.PreviewPersonalTodoAddNative as (arg:unknown)=>Promise<unknown>)({...add,...invalid})).rejects.toThrow();
    for(const invalid of [{text:"伪造文字"},{due_at:due},{record_id:"../state"}])await expect((Bindings.PreviewPersonalTodoCompleteNative as (arg:unknown)=>Promise<unknown>)({...complete,...invalid})).rejects.toThrow();
    for(const bad of [{record_id:"bad"},{review_digest:confirmAdd.base_digest},{review_digest:"bad"},{created_at:"invalid"},{valid_until:"bad"}])await expect(Bindings.ConfirmPersonalTodoAddNative({...confirmAdd,...bad})).rejects.toThrow();
    for(const bad of [{record_id:"bad"},{review_digest:confirmComplete.base_digest},{review_digest:"bad"},{reviewed_at:"bad"},{valid_until:"bad"}])await expect(Bindings.ConfirmPersonalTodoCompleteNative({...confirmComplete,...bad})).rejects.toThrow();
    await expect(Bindings.ReadPersonalTodoStatusNative("../state")).rejects.toThrow();await expect((Bindings.ReadPersonalTodoStatusNative as (...a:unknown[])=>Promise<unknown>)(id,{})).rejects.toThrow();
    for(const m of methods)expect(raw[m]).not.toHaveBeenCalled();noOtherActions();
    const noDue={base_digest:add.base_digest,text:"汉".repeat(341)+"a"};
    const noDueItem={id,text:noDue.text,created_at:at,state:"open",displayable:true,can_complete:true};
    const preview={base_digest:noDue.base_digest,status:"reviewable",record_id:id,created_at:at,valid_until:limit,review_digest:confirmAdd.review_digest,candidate:noDueItem};
    raw.PreviewPersonalTodoAddNative.mockResolvedValueOnce(preview);
    await Bindings.PreviewPersonalTodoAddNative(noDue);expect(raw.PreviewPersonalTodoAddNative).toHaveBeenCalledWith(noDue);
    const smallest={...noDue,due_at:"0001-01-01T00:00:00.000000001Z"};
    raw.PreviewPersonalTodoAddNative.mockResolvedValueOnce({...preview,candidate:{...noDueItem,due_at:smallest.due_at}});
    await Bindings.PreviewPersonalTodoAddNative(smallest);expect(raw.PreviewPersonalTodoAddNative).toHaveBeenCalledWith(smallest);
  });
  it("旧原生缺任一待办方法不展示专属面板，绝不退回资料或其他入口",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,ConfirmPersonalTodoCompleteNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalTodosAvailable()).toBe(false);
    await expect(desktop.confirmPersonalTodoCompleteNative(confirmComplete)).rejects.toThrow();expect(raw.ConfirmPersonalTodoCompleteNative).not.toHaveBeenCalled();noOtherActions();
  });
});
