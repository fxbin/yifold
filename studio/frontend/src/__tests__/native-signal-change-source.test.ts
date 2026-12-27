import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),PreviewSignalChangeSourceNative:vi.fn(),ConfirmSignalChangeSourceNative:vi.fn(),
  ReadBoundSignalSourceNative:vi.fn(),ReadSignalSourceHintNative:vi.fn(),ReadSignalMandateStatusNative:vi.fn(),
  DecideSignalNative:vi.fn(),TickSignalMandateNative:vi.fn(),ControlSignalMandateNative:vi.fn(),StartRun:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const digest=(ch:string)=>"sha256:"+ch.repeat(64);
const id="mandate_123_"+"a".repeat(22);
const q={mandate_id:id,revision:2,change_digest:digest("a"),allow_public_read:true as const};
const c={...q,base_digest:digest("b"),review_digest:digest("c")};
const at="2026-12-27T01:00:00.123456789Z",until="2026-12-27T02:00:00.123456789Z",created="2026-12-27T01:15:00Z";
const view={mandate_id:id,revision:q.revision,change_digest:q.change_digest,base_digest:c.base_digest,check_started_at:at,until,url:"https://example.test/notices",match:"已核对 ",excerpt:"已核对 变化"};
const record_id="item_123_"+"b".repeat(22);
const expires_at="2027-01-26T01:15:00Z";
function reset(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noFallback(){for(const fn of [raw.ReadBoundSignalSourceNative,raw.ReadSignalSourceHintNative,raw.ReadSignalMandateStatusNative,raw.DecideSignalNative,raw.TickSignalMandateNative,raw.ControlSignalMandateNative,raw.StartRun])expect(fn).not.toHaveBeenCalled()}
describe("待审变化取材精确原生桥",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);reset()});
  afterEach(reset);
  it("已有实际记录仅展示，预览不自动确认/读取；明确再次读取时准确转发原摘要CAS",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    expect(desktop.nativeSignalChangeSourceAvailable()).toBe(true);
    const existing={...view,status:"existing",record_id,created_at:created,expires_at};
    raw.PreviewSignalChangeSourceNative.mockResolvedValueOnce(existing);
    expect(await desktop.previewSignalChangeSourceNative(q)).toEqual(existing);
    expect(raw.PreviewSignalChangeSourceNative).toHaveBeenCalledTimes(1);
    expect(raw.PreviewSignalChangeSourceNative).toHaveBeenCalledWith(q);expect(raw.ConfirmSignalChangeSourceNative).not.toHaveBeenCalled();
    noFallback();
    const reviewable={...view,status:"reviewable",observed_at:created,review_digest:c.review_digest};
    raw.PreviewSignalChangeSourceNative.mockResolvedValueOnce(reviewable);
    expect(await desktop.previewSignalChangeSourceNative(q)).toEqual(reviewable);
    expect(raw.ConfirmSignalChangeSourceNative).not.toHaveBeenCalled();
    const receipt={mandate_id:id,revision:q.revision,change_digest:q.change_digest,base_digest:c.base_digest,new_digest:digest("d"),review_digest:c.review_digest,record_id,observed_at:created,expires_at,state:"applied"};
    raw.ConfirmSignalChangeSourceNative.mockResolvedValueOnce(receipt);
    expect(await desktop.confirmSignalChangeSourceNative(c)).toEqual(receipt);
    expect(raw.ConfirmSignalChangeSourceNative).toHaveBeenCalledTimes(1);expect(raw.ConfirmSignalChangeSourceNative).toHaveBeenCalledWith(c);
    expect(raw.PreviewSignalChangeSourceNative).toHaveBeenCalledTimes(2);noFallback();
  });
  it("失败与结果未知均不自动重试、重新取材或读取旧入口",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    raw.PreviewSignalChangeSourceNative.mockRejectedValueOnce(new Error("变化已经失效"));
    await expect(desktop.previewSignalChangeSourceNative(q)).rejects.toThrow("变化已经失效");
    raw.ConfirmSignalChangeSourceNative.mockRejectedValueOnce(new Error("未核对"));
    await expect(desktop.confirmSignalChangeSourceNative(c)).rejects.toThrow("未核对");
    for(const fn of [raw.PreviewSignalChangeSourceNative,raw.ConfirmSignalChangeSourceNative])expect(fn).toHaveBeenCalledTimes(1);
    noFallback();
  });
  it.each(["demo","http","cached"] as const)("%s模式拒绝原生方法和缓存引用",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const preview=Bindings.PreviewSignalChangeSourceNative,confirm=Bindings.ConfirmSignalChangeSourceNative;
    delete win.__YIFOLD_HOST__;
    expect(desktop.nativeSignalChangeSourceAvailable()).toBe(false);
    await expect(preview(q)).rejects.toThrow();await expect(confirm(c)).rejects.toThrow();
    await expect(desktop.previewSignalChangeSourceNative(q)).rejects.toThrow();await expect(desktop.confirmSignalChangeSourceNative(c)).rejects.toThrow();
    expect(raw.PreviewSignalChangeSourceNative).not.toHaveBeenCalled();expect(raw.ConfirmSignalChangeSourceNative).not.toHaveBeenCalled();noFallback();
  });
  it("原编号、精确修订、明确同意、摘要及精确自有字段守卫",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    for(const [run,dto] of [[Bindings.PreviewSignalChangeSourceNative,q],[Bindings.ConfirmSignalChangeSourceNative,c]] as const){
      const call=run as (...args:unknown[])=>Promise<unknown>;
      await expect(call()).rejects.toThrow();await expect(call(dto,"extra")).rejects.toThrow();
      const getter=vi.fn();const invisible=Object.defineProperty({...dto},"revision",{enumerable:false});
      const access=Object.defineProperty({...dto},"revision",{get:getter});
      for(const extra of [{url:view.url},{match:view.match},{role:"explorer"},{confirm:c.change_digest},{path:"/tmp"},{workspace:"/tmp"},{export:"anything"},{action:"ack"},{decision:"approve"},{[Symbol()]:true}]){
        await expect(call({...dto,...extra})).rejects.toThrow();
      }
      for(const invalid of [Object.create(dto),invisible,access,{...dto,mandate_id:"../state"},{...dto,change_digest:"bad"},{...dto,allow_public_read:"true"},{...dto,allow_public_read:false},{...dto,revision:0},{...dto,revision:1.1},{...dto,revision:"1"},{...dto,revision:Number.MAX_SAFE_INTEGER+1}]){
        await expect(call(invalid)).rejects.toThrow();
      }
      expect(getter).not.toHaveBeenCalled();
      for(const key of Object.keys(dto)){const absent={...dto} as Record<string,unknown>;delete absent[key];await expect(call(absent)).rejects.toThrow();}
    }
    const run=desktop.previewSignalChangeSourceNative as (...a:unknown[])=>Promise<unknown>;
    const save=desktop.confirmSignalChangeSourceNative as (...a:unknown[])=>Promise<unknown>;
    await expect(run(q,c)).rejects.toThrow();await expect(save(c,q)).rejects.toThrow();
    for(const invalid of [{...c,review_digest:c.change_digest},{...c,review_digest:c.base_digest},{...c,review_digest:"no"},{...c,base_digest:""},{...c,base_digest:c.change_digest}])await expect(Bindings.ConfirmSignalChangeSourceNative(invalid)).rejects.toThrow();
    expect(raw.PreviewSignalChangeSourceNative).not.toHaveBeenCalled();expect(raw.ConfirmSignalChangeSourceNative).not.toHaveBeenCalled();noFallback();
  });
  it("旧原生版本仅有旧接口时独立功能关闭，不转发给旧接口",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,ConfirmSignalChangeSourceNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativeSignalChangeSourceAvailable()).toBe(false);
    await expect(desktop.confirmSignalChangeSourceNative(c)).rejects.toThrow();expect(raw.ConfirmSignalChangeSourceNative).not.toHaveBeenCalled();
    vi.resetModules();vi.doMock(path,()=>({...raw,ReadSignalSourceHintNative:undefined}));
    const legacy=await import("../desktop/client");expect(legacy.desktop.nativeSignalChangeSourceAvailable()).toBe(false);
    noFallback();
  });
});
