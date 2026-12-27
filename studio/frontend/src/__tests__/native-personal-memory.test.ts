import { afterEach,beforeEach,describe,expect,it,vi } from "vitest";
import type { PersonalMemoryList,PersonalMemoryDetail,PersonalMemoryDetailRequest,PersonalMemoryChangeRequest,PersonalMemoryChangePreview,PersonalMemoryChangeReceipt,NativePersonalMemoryConfirmRequest } from "../desktop/types";

const f=vi.hoisted(()=>({id:"item_123456789_"+"a".repeat(22),next:"item_123456789_"+"b".repeat(22),base:"sha256:"+"1".repeat(64),review:"sha256:"+"2".repeat(64),nextDigest:"sha256:"+"3".repeat(64),at:"2026-12-27T00:00:00Z",expires:"2027-01-26T00:00:00Z"}));
const raw=vi.hoisted(()=>({
  Health:vi.fn(async()=>({ok:true})),
  ReadPersonalMemoryListNative:vi.fn(async(role:"explorer"|"organizer"):Promise<PersonalMemoryList>=>({role,base_digest:f.base,add_kinds:["intent","constraint","case","counterexample","preference"],
    items:[{id:f.id,kind:"case",text_preview:"已核对的…",truncated:true,created_at:f.at,expires_at:f.expires,state:"active",displayable:true}]})),
  ReadPersonalMemoryDetailNative:vi.fn(async(q:PersonalMemoryDetailRequest):Promise<PersonalMemoryDetail>=>({role:q.role,base_digest:q.base_digest,record:{
    id:q.id,kind:"case",text:"已核对的完整案例",source:"公开案例",created_at:f.at,expires_at:f.expires,state:"active",displayable:true,can_correct:true}})),
  PreviewPersonalMemoryChangeNative:vi.fn(async(q:PersonalMemoryChangeRequest):Promise<PersonalMemoryChangePreview>=>({role:q.role,base_digest:q.base_digest,action:q.action,status:"reviewable",review_digest:f.review,
    candidate:q.action==="add"?{kind:q.kind,text:q.text,source:q.source,ttl_hours:q.ttl_hours}:undefined})),
  ConfirmPersonalMemoryChangeNative:vi.fn(async(q:NativePersonalMemoryConfirmRequest):Promise<PersonalMemoryChangeReceipt>=>{
    if(q.base_digest!==f.base||q.review_digest!==f.review)throw new Error("stale partition");
    return {role:q.role,action:q.action,record_id:q.action==="withdraw"?q.id:f.next,replaced_id:q.action==="correct"?q.id:undefined,
      base_digest:q.base_digest,new_digest:f.nextDigest,review_digest:q.review_digest,state:"applied"};
  }),
  InspectMemory:vi.fn(),RevokeMemory:vi.fn(),StartRun:vi.fn(),ProbeProvider:vi.fn(),ConfirmSelectedDiscoveryRunNative:vi.fn(),
}));
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown,wails?:unknown,__YIFOLD_HOST__?:string,__YIFOLD_BRIDGE__?:unknown,__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
function clearGlobals(){
  delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({},"","/");
}
const detail:PersonalMemoryDetailRequest={role:"explorer",base_digest:f.base,id:f.id};
const add:PersonalMemoryChangeRequest={role:"explorer",base_digest:f.base,action:"add",kind:"case",text:"已验证案例 甲乙🧪",source:"访谈记录 1",ttl_hours:720};
const correct:PersonalMemoryChangeRequest={role:"explorer",base_digest:f.base,action:"correct",id:f.id,text:"更正案例"};
const withdraw:PersonalMemoryChangeRequest={role:"explorer",base_digest:f.base,action:"withdraw",id:f.id};
function expectNoOtherActions(){
  for(const fn of [raw.InspectMemory,raw.RevokeMemory,raw.StartRun,raw.ProbeProvider,raw.ConfirmSelectedDiscoveryRunNative])expect(fn).not.toHaveBeenCalled();
}
describe("原生固定角色的人类显式资料管理",()=>{
  beforeEach(()=>{vi.resetModules();vi.clearAllMocks();clearGlobals()});afterEach(clearGlobals);
  it("列表摘要与显式原版本详情分别读取，不自动选择或读全文",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");expect(desktop.nativePersonalRecordsAvailable()).toBe(true);
    const list=await desktop.readPersonalMemoryListNative("explorer");
    expect(list.role).toBe("explorer");expect(list.items[0].text_preview).toBe("已核对的…");expect(list.items[0]).not.toHaveProperty("source");
    expect(raw.ReadPersonalMemoryListNative).toHaveBeenCalledWith("explorer");expect(raw.ReadPersonalMemoryDetailNative).not.toHaveBeenCalled();
    const record=await desktop.readPersonalMemoryDetailNative(detail);expect(record.record.text).toBe("已核对的完整案例");
    expect(raw.ReadPersonalMemoryDetailNative).toHaveBeenCalledWith(detail);expect(raw.PreviewPersonalMemoryChangeNative).not.toHaveBeenCalled();expect(raw.ConfirmPersonalMemoryChangeNative).not.toHaveBeenCalled();expectNoOtherActions();
    expect((await desktop.readPersonalMemoryListNative("organizer")).role).toBe("organizer");
  });
  it("人工新增、更正、撤回分开预览确认，原数据CAS和原文保留，无默认改写/TTL延长",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    for(const q of [add,correct,withdraw]){
      const result=await desktop.previewPersonalMemoryChangeNative(q);expect(result.review_digest).toBe(f.review);
      expect(raw.PreviewPersonalMemoryChangeNative).toHaveBeenLastCalledWith(q);
      const receipt=await desktop.confirmPersonalMemoryChangeNative({...q,review_digest:result.review_digest!});
      expect(raw.ConfirmPersonalMemoryChangeNative).toHaveBeenLastCalledWith({...q,review_digest:f.review});
      expect(receipt.action).toBe(q.action);expect(receipt.base_digest).toBe(f.base);expect(receipt.new_digest).toBe(f.nextDigest);
    }
    expect(raw.ReadPersonalMemoryListNative).not.toHaveBeenCalled();expect(raw.ReadPersonalMemoryDetailNative).not.toHaveBeenCalled();expectNoOtherActions();
    const optionalSource:PersonalMemoryChangeRequest={role:"organizer",base_digest:f.base,action:"add",kind:"background",text:"文字 按原样",ttl_hours:1};
    await desktop.previewPersonalMemoryChangeNative(optionalSource);expect(raw.PreviewPersonalMemoryChangeNative).toHaveBeenLastCalledWith(optionalSource);
  });
  it("duplicate(existing)无审核摘要，不自动保存；CAS失败无自动重新核对/重试",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop,DesktopError}=await import("../desktop/client");
    const existing:PersonalMemoryChangePreview={role:"explorer",base_digest:f.base,action:"add",status:"existing",existing_id:f.id};
    raw.PreviewPersonalMemoryChangeNative.mockResolvedValueOnce(existing);
    expect(await desktop.previewPersonalMemoryChangeNative(add)).toEqual(existing);expect(raw.ConfirmPersonalMemoryChangeNative).not.toHaveBeenCalled();
    await expect(desktop.confirmPersonalMemoryChangeNative({...add,base_digest:f.nextDigest,review_digest:f.review})).rejects.toBeInstanceOf(DesktopError);
    expect(raw.ConfirmPersonalMemoryChangeNative).toHaveBeenCalledTimes(1);expect(raw.PreviewPersonalMemoryChangeNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadPersonalMemoryListNative).not.toHaveBeenCalled();expect(raw.ReadPersonalMemoryDetailNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
  it("严禁自定义role/旧路径/额外实参，详情需原版digest与精确ID",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const callList=desktop.readPersonalMemoryListNative as (...args:unknown[])=>Promise<PersonalMemoryList>;
    await expect(callList()).rejects.toThrow();await expect(callList("explorer","other")).rejects.toThrow();
    for(const role of ["", "Explorer","custom","../explorer","explorer\n"]){
      await expect(callList(role)).rejects.toThrow();await expect((Bindings.ReadPersonalMemoryListNative as typeof callList)(role)).rejects.toThrow();
    }
    const invalid:unknown[]=[{},null,{...detail,role:"custom"},{...detail,id:"item_bad"},{...detail,id:f.id+"\n"},{...detail,base_digest:undefined},
      {...detail,base_digest:f.base+"\n"},{...detail,workspace:"/other"},{...detail,model:"other"},{...detail,source:"other"}];
    for(const q of invalid){
      await expect(desktop.readPersonalMemoryDetailNative(q as PersonalMemoryDetailRequest)).rejects.toThrow();
      await expect(Bindings.ReadPersonalMemoryDetailNative(q as PersonalMemoryDetailRequest)).rejects.toThrow();
    }
    expect(raw.ReadPersonalMemoryListNative).not.toHaveBeenCalled();expect(raw.ReadPersonalMemoryDetailNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
  it("严格动作字段/用户单行字节限制及TTL；禁止手工signal，不能更正出处/到期或指定系统身份字段",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const invalid:unknown[]=[null,{...add,role:"custom"},{...add,action:"replace"},{...add,kind:"signal"},{...add,kind:"background"},
      {...add,kind:"case",source:""},{...add,kind:"counterexample",source:undefined},{...add,ttl_hours:0},{...add,ttl_hours:2161},{...add,ttl_hours:1.5},
      {...add,text:""},{...add,text:" leading"},{...add,text:" trailing "},{...add,text:"line\nsecond"},{...add,text:"测试".repeat(180)},
      {...add,text:"\uD800"},{...add,text:"text\u202E"},{...add,source:"来源".repeat(86)},{...add,source:" leading"},
      {...add,id:f.id},{...correct,source:"other"},{...correct,kind:"case"},{...correct,ttl_hours:1},{...correct,id:"item_bad"},
      {...withdraw,text:"other"},{...withdraw,kind:"case"},{...withdraw,ttl_hours:1},{...withdraw,source:"other"},
      ...["state_dir","path","workspace","agent","definition","config","model","provider","credential","prompt","allow","expires_at","created_at","replaces","review_digest"].map(k=>({...add,[k]:"other"}))];
    for(const q of invalid){
      await expect(desktop.previewPersonalMemoryChangeNative(q as PersonalMemoryChangeRequest)).rejects.toThrow();
      await expect(Bindings.PreviewPersonalMemoryChangeNative(q as PersonalMemoryChangeRequest)).rejects.toThrow();
    }
    for(const q of [{...add},{...add,review_digest:"bad"},{...add,review_digest:f.review,kind:"signal"},{...withdraw,review_digest:f.review,text:"extra"}]){
      await expect(desktop.confirmPersonalMemoryChangeNative(q as NativePersonalMemoryConfirmRequest)).rejects.toThrow();
      await expect(Bindings.ConfirmPersonalMemoryChangeNative(q as NativePersonalMemoryConfirmRequest)).rejects.toThrow();
    }
    const getter=vi.fn(()=>add.text);const accessor={...add};Object.defineProperty(accessor,"text",{enumerable:true,get:getter});
    await expect(Bindings.PreviewPersonalMemoryChangeNative(accessor)).rejects.toThrow();expect(getter).not.toHaveBeenCalled();
    await expect(Bindings.PreviewPersonalMemoryChangeNative(Object.assign(Object.create({provider:"other"}),add))).rejects.toThrow();
    const hidden={...add};Object.defineProperty(hidden,"text",{enumerable:false,value:add.text});await expect(Bindings.PreviewPersonalMemoryChangeNative(hidden)).rejects.toThrow();
    await expect(Bindings.PreviewPersonalMemoryChangeNative({...add,[Symbol()]:f.base})).rejects.toThrow();
    const p=desktop.previewPersonalMemoryChangeNative as (...args:unknown[])=>Promise<PersonalMemoryChangePreview>;
    const c=desktop.confirmPersonalMemoryChangeNative as (...args:unknown[])=>Promise<PersonalMemoryChangeReceipt>;
    await expect(p(add,"extra")).rejects.toThrow();await expect(c({...add,review_digest:f.review},"extra")).rejects.toThrow();
    expect(raw.PreviewPersonalMemoryChangeNative).not.toHaveBeenCalled();expect(raw.ConfirmPersonalMemoryChangeNative).not.toHaveBeenCalled();expectNoOtherActions();
    await Bindings.PreviewPersonalMemoryChangeNative(Object.assign(Object.create(null),add));expect(raw.PreviewPersonalMemoryChangeNative).toHaveBeenCalledWith(add);
  });
  it.each(["http","demo"] as const)("%s桥严格拒绝私人管理",async(mode)=>{
    const fake={ReadPersonalMemoryListNative:vi.fn(),ReadPersonalMemoryDetailNative:vi.fn(),PreviewPersonalMemoryChangeNative:vi.fn(),ConfirmPersonalMemoryChangeNative:vi.fn()};
    if(mode==="demo")win.__YIFOLD_BRIDGE__=fake;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    expect(desktop.nativePersonalRecordsAvailable()).toBe(false);
    await expect(desktop.readPersonalMemoryListNative("explorer")).rejects.toThrow();await expect(desktop.readPersonalMemoryDetailNative(detail)).rejects.toThrow();
    await expect(desktop.previewPersonalMemoryChangeNative(add)).rejects.toThrow();await expect(desktop.confirmPersonalMemoryChangeNative({...add,review_digest:f.review})).rejects.toThrow();
    await expect(Bindings.ReadPersonalMemoryListNative("explorer")).rejects.toThrow();await expect(Bindings.ReadPersonalMemoryDetailNative(detail)).rejects.toThrow();
    await expect(Bindings.PreviewPersonalMemoryChangeNative(add)).rejects.toThrow();await expect(Bindings.ConfirmPersonalMemoryChangeNative({...add,review_digest:f.review})).rejects.toThrow();
    for(const fn of Object.values(fake))expect(fn).not.toHaveBeenCalled();
    for(const fn of [raw.ReadPersonalMemoryListNative,raw.ReadPersonalMemoryDetailNative,raw.PreviewPersonalMemoryChangeNative,raw.ConfirmPersonalMemoryChangeNative])expect(fn).not.toHaveBeenCalled();expectNoOtherActions();
  });
  it("缓存私人管理方法仍逐次核验宿主",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {Bindings}=await import("../desktop/wails-api");const cached=Bindings.ReadPersonalMemoryListNative,save=Bindings.ConfirmPersonalMemoryChangeNative;
    expect((await cached("explorer")).base_digest).toBe(f.base);delete win.__YIFOLD_HOST__;
    await expect(cached("explorer")).rejects.toThrow();await expect(save({...add,review_digest:f.review})).rejects.toThrow();
    expect(raw.ReadPersonalMemoryListNative).toHaveBeenCalledTimes(1);expect(raw.ConfirmPersonalMemoryChangeNative).not.toHaveBeenCalled();expectNoOtherActions();
  });
});
