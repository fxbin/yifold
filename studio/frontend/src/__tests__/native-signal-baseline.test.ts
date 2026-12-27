import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

const raw=vi.hoisted(()=>({
  Health:vi.fn(),PreviewSignalBaselineNative:vi.fn(),ConfirmSignalBaselineNative:vi.fn(),
  ReadSignalMandateStatusNative:vi.fn(),PreviewSignalChangeSourceNative:vi.fn(),ConfirmSignalChangeSourceNative:vi.fn(),
  ReadBoundSignalSourceNative:vi.fn(),ReadSignalSourceHintNative:vi.fn(),DecideSignalNative:vi.fn(),
  TickSignalMandateNative:vi.fn(),ControlSignalMandateNative:vi.fn(),StartRun:vi.fn(),
}));
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js",()=>raw);
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const win=window as unknown as Globals;
const digest=(ch:string)=>"sha256:"+ch.repeat(64);
const id="mandate_123_"+"a".repeat(22),signal="item_456_"+"b".repeat(22),old="item_123_"+"c".repeat(22);
const q={mandate_id:id,revision:2,change_digest:digest("a"),signal_id:signal};
const c={...q,base_digest:digest("b"),review_digest:digest("c")};
const at="2026-12-27T01:00:00.123456789Z",until="2026-12-27T02:00:00.123456789Z";
const preview={...c,status:"reviewable",check_started_at:at,until,signal_created_at:at,signal_expires_at:until,
  original_record_id:old,previous_baseline_digest:digest("d"),source_url:"https://example.test/notices",match:"已核对",excerpt:"已核对 新变化",checks:3,checks_performed:1,next_at:at,mandate_until:until};
const receipt={mandate_id:id,signal_id:signal,change_digest:q.change_digest,base_revision:q.revision,new_revision:3,base_digest:c.base_digest,review_digest:c.review_digest,status:"applied",view:{mandate_id:id,revision:3,status:"created",last_check:{at,result:"acknowledged",digest:q.change_digest}}};
function clear(){delete win._wails;delete win.wails;delete win.__YIFOLD_HOST__;delete win.__YIFOLD_BRIDGE__;delete win.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/")}
function noOtherActions(){for(const fn of [raw.PreviewSignalChangeSourceNative,raw.ConfirmSignalChangeSourceNative,raw.ReadBoundSignalSourceNative,raw.ReadSignalSourceHintNative,raw.DecideSignalNative,raw.TickSignalMandateNative,raw.ControlSignalMandateNative,raw.StartRun])expect(fn).not.toHaveBeenCalled()}
describe("原生本机比较基准精确确认桥",()=>{
  beforeEach(()=>{vi.resetModules();vi.resetAllMocks();vi.doMock(path,()=>raw);clear()});
  afterEach(clear);
  it("明确候选预览、确认分别转发；不自动执行、取材、决策或冷读",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    expect(desktop.nativeSignalBaselineAvailable()).toBe(true);raw.PreviewSignalBaselineNative.mockResolvedValueOnce(preview);
    expect(await desktop.previewSignalBaselineNative(q)).toEqual(preview);
    expect(raw.PreviewSignalBaselineNative).toHaveBeenCalledWith(q);expect(raw.PreviewSignalBaselineNative).toHaveBeenCalledTimes(1);
    expect(raw.ConfirmSignalBaselineNative).not.toHaveBeenCalled();expect(raw.ReadSignalMandateStatusNative).not.toHaveBeenCalled();noOtherActions();
    raw.ConfirmSignalBaselineNative.mockResolvedValueOnce(receipt);expect(await desktop.confirmSignalBaselineNative(c)).toEqual(receipt);
    expect(raw.ConfirmSignalBaselineNative).toHaveBeenCalledWith(c);expect(raw.ConfirmSignalBaselineNative).toHaveBeenCalledTimes(1);
    expect(raw.PreviewSignalBaselineNative).toHaveBeenCalledTimes(1);expect(raw.ReadSignalMandateStatusNative).not.toHaveBeenCalled();noOtherActions();
  });
  it("错误与unconfirmed不会自动重新提交或冷读；手动原编号冷读单独发起",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");
    raw.PreviewSignalBaselineNative.mockRejectedValueOnce(new Error("已变化"));
    await expect(desktop.previewSignalBaselineNative(q)).rejects.toThrow("已变化");
    raw.ConfirmSignalBaselineNative.mockRejectedValueOnce(new Error("未核对"));
    await expect(desktop.confirmSignalBaselineNative(c)).rejects.toThrow("未核对");
    const unknown={mandate_id:id,signal_id:signal,change_digest:q.change_digest,base_revision:q.revision,base_digest:c.base_digest,review_digest:c.review_digest,status:"unconfirmed"};
    raw.ConfirmSignalBaselineNative.mockResolvedValueOnce(unknown);expect(await desktop.confirmSignalBaselineNative(c)).toEqual(unknown);
    expect(raw.PreviewSignalBaselineNative).toHaveBeenCalledTimes(1);expect(raw.ConfirmSignalBaselineNative).toHaveBeenCalledTimes(2);
    expect(raw.ReadSignalMandateStatusNative).not.toHaveBeenCalled();noOtherActions();
    raw.ReadSignalMandateStatusNative.mockResolvedValueOnce(receipt.view);
    expect(await desktop.readSignalMandateStatusNative(id)).toEqual(receipt.view);
    expect(raw.ReadSignalMandateStatusNative).toHaveBeenCalledWith(id);expect(raw.ReadSignalMandateStatusNative).toHaveBeenCalledTimes(1);
    expect(raw.ConfirmSignalBaselineNative).toHaveBeenCalledTimes(2);noOtherActions();
  });
  it.each(["http","demo","cached"] as const)("%s 不可访问绑定或客户端比较基准入口",async(mode)=>{
    if(mode==="cached")win.__YIFOLD_HOST__="wails";if(mode==="demo")win.__YIFOLD_BRIDGE__=raw;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const cached=Bindings.PreviewSignalBaselineNative,save=Bindings.ConfirmSignalBaselineNative;
    delete win.__YIFOLD_HOST__;
    expect(desktop.nativeSignalBaselineAvailable()).toBe(false);await expect(cached(q)).rejects.toThrow();await expect(save(c)).rejects.toThrow();
    await expect(desktop.previewSignalBaselineNative(q)).rejects.toThrow();await expect(desktop.confirmSignalBaselineNative(c)).rejects.toThrow();
    expect(raw.PreviewSignalBaselineNative).not.toHaveBeenCalled();expect(raw.ConfirmSignalBaselineNative).not.toHaveBeenCalled();noOtherActions();
  });
  it("只允许对应原编号、新信号编号、安全整数修订和精确摘要，拒绝任何网络许可或决策字段",async()=>{
    win.__YIFOLD_HOST__="wails";const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    for(const [fn,dto] of [[Bindings.PreviewSignalBaselineNative,q],[Bindings.ConfirmSignalBaselineNative,c]] as const){
      const call=fn as (...args:unknown[])=>Promise<unknown>;
      await expect(call()).rejects.toThrow();await expect(call(dto,"extra")).rejects.toThrow();
      const getter=vi.fn();const hidden=Object.defineProperty({...dto},"revision",{enumerable:false});const access=Object.defineProperty({...dto},"revision",{get:getter});
      for(const bad of [Object.create(dto),hidden,access,{...dto,[Symbol()]:true},{...dto,mandate_id:signal},{...dto,signal_id:id},{...dto,signal_id:"../private"},{...dto,revision:0},{...dto,revision:1.1},{...dto,revision:"1"},{...dto,revision:Number.MAX_SAFE_INTEGER+1},{...dto,change_digest:"bad"}])await expect(call(bad)).rejects.toThrow();
      expect(getter).not.toHaveBeenCalled();
      for(const key of Object.keys(dto)){const missing={...dto} as Record<string,unknown>;delete missing[key];await expect(call(missing)).rejects.toThrow();}
      for(const extra of [{allow_public_read:true},{url:preview.source_url},{source_url:preview.source_url},{match:preview.match},{role:"explorer"},{path:"/tmp"},{state:"/tmp"},{workspace:"/tmp"},{action:"ack"},{confirm:q.change_digest},{decision:"accept"},{expected_version:0},{checks:5}])await expect(call({...dto,...extra})).rejects.toThrow();
    }
    const p=desktop.previewSignalBaselineNative as (...a:unknown[])=>Promise<unknown>,save=desktop.confirmSignalBaselineNative as (...a:unknown[])=>Promise<unknown>;
    await expect(p(q,c)).rejects.toThrow();await expect(save(c,q)).rejects.toThrow();
    for(const invalid of [{...c,base_digest:q.change_digest},{...c,review_digest:q.change_digest},{...c,review_digest:c.base_digest},{...c,base_digest:"invalid"},{...c,review_digest:"invalid"}])await expect(Bindings.ConfirmSignalBaselineNative(invalid)).rejects.toThrow();
    expect(raw.PreviewSignalBaselineNative).not.toHaveBeenCalled();expect(raw.ConfirmSignalBaselineNative).not.toHaveBeenCalled();noOtherActions();
  });
  it("旧版本仅有取材能力仍不显示新基准能力，调用失败不降级",async()=>{
    win.__YIFOLD_HOST__="wails";vi.doMock(path,()=>({...raw,ConfirmSignalBaselineNative:undefined}));
    const {desktop}=await import("../desktop/client");expect(desktop.nativeSignalBaselineAvailable()).toBe(false);
    await expect(desktop.confirmSignalBaselineNative(c)).rejects.toThrow();expect(raw.ConfirmSignalBaselineNative).not.toHaveBeenCalled();noOtherActions();
    vi.resetModules();vi.doMock(path,()=>({...raw,ReadSignalSourceHintNative:undefined}));
    expect((await import("../desktop/client")).desktop.nativeSignalBaselineAvailable()).toBe(false);
    vi.resetModules();vi.doMock(path,()=>({...raw,ReadSignalMandateStatusNative:undefined}));
    expect((await import("../desktop/client")).desktop.nativeSignalBaselineAvailable()).toBe(false);
  });
});
