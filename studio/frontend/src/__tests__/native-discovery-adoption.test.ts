import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { DiscoveryAdoptionPreview, DiscoveryAdoptionView, NativeDiscoveryAdoptionRequest, NativeDiscoveryAdoptionConfirmRequest, NativeDiscoveryAdoptionStatusRequest } from "../desktop/types";

const f = vi.hoisted(() => ({
  id: "study_" + "1".repeat(64), report: "sha256:" + "2".repeat(64),
  confirm: "sha256:" + "3".repeat(64), hash: "sha256:" + "4".repeat(64), workspace: "/synthetic/纸卡 项目",
}));
const raw = vi.hoisted(() => ({
  Health: vi.fn(async () => ({ok:true})),
  PreviewDiscoveryAdoptionNative: vi.fn(async (q: NativeDiscoveryAdoptionRequest): Promise<DiscoveryAdoptionPreview> => ({
    id:q.id, pick:q.pick, choice_revision:q.expected_revision, report_digest:q.report_digest, workspace:q.workspace,
    workspace_hash:f.hash, goal:"模拟纸卡实验", acceptance:["记录观察"], confirm_digest:f.confirm,
  })),
  ConfirmDiscoveryAdoptionNative: vi.fn(async (q: NativeDiscoveryAdoptionConfirmRequest): Promise<DiscoveryAdoptionView> => ({
    id:q.id, workspace:q.workspace, workspace_hash:f.hash, report_digest:q.report_digest, state:"created",
    pick:q.pick, choice_revision:q.expected_revision, task_id:"synthetic-task", task_revision:1,task_state:"active",
  })),
  ReadDiscoveryAdoptionStatusNative: vi.fn(async (q: NativeDiscoveryAdoptionStatusRequest): Promise<DiscoveryAdoptionView> => ({
    id:q.id,workspace:q.workspace,workspace_hash:f.hash,report_digest:f.report,state:"not_applied",pick:0,choice_revision:0,
  })),
}));
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js", () => raw);
const win = window as unknown as {_wails?:unknown,wails?:unknown,__YIFOLD_HOST__?:string,__YIFOLD_BRIDGE__?:unknown,__YIFOLD_FORCE_DEMO__?:boolean};
function clearGlobals() {
  delete win._wails; delete win.wails; delete win.__YIFOLD_HOST__; delete win.__YIFOLD_BRIDGE__; delete win.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({}, "", "/");
}
const req: NativeDiscoveryAdoptionRequest = {id:f.id,workspace:f.workspace,pick:1,expected_revision:0,report_digest:f.report};
const confirm: NativeDiscoveryAdoptionConfirmRequest = {...req,confirm:f.confirm};
const status: NativeDiscoveryAdoptionStatusRequest = {id:f.id,workspace:f.workspace};

describe("原生明确工作区的实验立项桥接", () => {
  beforeEach(() => {vi.resetModules();vi.clearAllMocks();clearGlobals()});
  afterEach(clearGlobals);
  it("原生预览、显式确认和冷读分别精确调用，保留内部空格/Unicode及路径", async () => {
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");
    const p=await desktop.previewDiscoveryAdoptionNative(req);
    expect(p.workspace).toBe(f.workspace);expect(p.choice_revision).toBe(0);
    expect(raw.PreviewDiscoveryAdoptionNative).toHaveBeenCalledWith(req);
    expect(raw.ConfirmDiscoveryAdoptionNative).not.toHaveBeenCalled();
    expect(raw.ReadDiscoveryAdoptionStatusNative).not.toHaveBeenCalled();
    const v=await desktop.confirmDiscoveryAdoptionNative({...req,confirm:p.confirm_digest});
    expect(v.task_id).toBe("synthetic-task");
    expect(raw.ConfirmDiscoveryAdoptionNative).toHaveBeenCalledWith(confirm);
    const cold=await desktop.readDiscoveryAdoptionStatusNative(status);
    expect(cold.state).toBe("not_applied");expect(cold.pick).toBe(0);expect(cold.task_id).toBeUndefined();
    expect(raw.ReadDiscoveryAdoptionStatusNative).toHaveBeenCalledWith(status);
    const windows={...req,workspace:"D:\\合成\\纸卡 项目"};
    await desktop.previewDiscoveryAdoptionNative(windows);
    expect(raw.PreviewDiscoveryAdoptionNative).toHaveBeenNthCalledWith(2,windows);
    expect(raw.ConfirmDiscoveryAdoptionNative).toHaveBeenCalledTimes(1);
  });
  it("拒绝相对、根、UNC/设备、URI、点分量与控制字符，不读取目录",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    for(const workspace of ["","/","////","/dev","/dev/null","relative","~/project","file:///tmp/project","https://example.org/project","//server/share","\\\\server\\share","\\\\?\\C:\\project","\\\\.\\C:\\project","/a/./b","/a/../b","/a/line\nbreak","/a/\u202eother","/a/nul\u0000path","C:relative","C:\\","C:/","C:\\NUL","C:\\a:stream","C:\\a\\..","C:\\a\\.. "," /absolute"]){
      await expect(desktop.previewDiscoveryAdoptionNative({...req,workspace})).rejects.toThrow();
      await expect(Bindings.ConfirmDiscoveryAdoptionNative({...confirm,workspace})).rejects.toThrow();
      await expect(Bindings.ReadDiscoveryAdoptionStatusNative({...status,workspace})).rejects.toThrow();
    }
    expect(raw.PreviewDiscoveryAdoptionNative).not.toHaveBeenCalled();expect(raw.ConfirmDiscoveryAdoptionNative).not.toHaveBeenCalled();expect(raw.ReadDiscoveryAdoptionStatusNative).not.toHaveBeenCalled();
  });
  it("拒绝缺失版本、坏摘要、错误选项、额外配置、路径及访问器，只接受普通资料对象",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const invalid:unknown[]=[{...req,id:"../other"},{...req,pick:0},{...req,pick:3},{...req,expected_revision:undefined},{...req,expected_revision:null},{...req,expected_revision:-1},{...req,expected_revision:1.5},{...req,expected_revision:NaN},{...req,expected_revision:Number.MAX_SAFE_INTEGER+1},{...req,report_digest:"sha256:bad"},{...req,report_digest:f.report+"\n"},{...req,confirm:f.confirm},{...req,state_dir:"/other"},{...req,provider:"other"},{...req,role:"other"},{...req,workspace:undefined}];
    for(const q of invalid){
      await expect(desktop.previewDiscoveryAdoptionNative(q as NativeDiscoveryAdoptionRequest)).rejects.toThrow();
      await expect(Bindings.PreviewDiscoveryAdoptionNative(q as NativeDiscoveryAdoptionRequest)).rejects.toThrow();
    }
    await expect(Bindings.ConfirmDiscoveryAdoptionNative({...confirm,confirm:""})).rejects.toThrow();
    await expect(Bindings.ReadDiscoveryAdoptionStatusNative({...status,pick:1} as NativeDiscoveryAdoptionStatusRequest)).rejects.toThrow();
    const getter=vi.fn(()=>req.workspace);const accessed={...req};Object.defineProperty(accessed,"workspace",{enumerable:true,get:getter});
    await expect(Bindings.PreviewDiscoveryAdoptionNative(accessed)).rejects.toThrow();expect(getter).not.toHaveBeenCalled();
    await expect(Bindings.PreviewDiscoveryAdoptionNative(Object.assign(Object.create({role:"other"}),req))).rejects.toThrow();
    expect(raw.PreviewDiscoveryAdoptionNative).not.toHaveBeenCalled();expect(raw.ConfirmDiscoveryAdoptionNative).not.toHaveBeenCalled();expect(raw.ReadDiscoveryAdoptionStatusNative).not.toHaveBeenCalled();
    await Bindings.PreviewDiscoveryAdoptionNative(Object.assign(Object.create(null),req));
    expect(raw.PreviewDiscoveryAdoptionNative).toHaveBeenCalledWith(req);
  });
  it.each(["http","demo"] as const)("%s 严禁调用真实或演示立项",async(mode)=>{
    const fake={PreviewDiscoveryAdoptionNative:vi.fn(),ConfirmDiscoveryAdoptionNative:vi.fn(),ReadDiscoveryAdoptionStatusNative:vi.fn()};
    if(mode==="demo")win.__YIFOLD_BRIDGE__=fake;
    const {desktop}=await import("../desktop/client");const {Bindings,bridgeMode}=await import("../desktop/wails-api");
    expect(bridgeMode()).toBe(mode);
    await expect(desktop.previewDiscoveryAdoptionNative(req)).rejects.toThrow();await expect(desktop.confirmDiscoveryAdoptionNative(confirm)).rejects.toThrow();await expect(desktop.readDiscoveryAdoptionStatusNative(status)).rejects.toThrow();
    await expect(Bindings.PreviewDiscoveryAdoptionNative(req)).rejects.toThrow();await expect(Bindings.ConfirmDiscoveryAdoptionNative(confirm)).rejects.toThrow();await expect(Bindings.ReadDiscoveryAdoptionStatusNative(status)).rejects.toThrow();
    for(const fn of Object.values(fake))expect(fn).not.toHaveBeenCalled();
    expect(raw.PreviewDiscoveryAdoptionNative).not.toHaveBeenCalled();expect(raw.ConfirmDiscoveryAdoptionNative).not.toHaveBeenCalled();expect(raw.ReadDiscoveryAdoptionStatusNative).not.toHaveBeenCalled();
  });
  it("后端未知与错误不自动重派，缓存函数离开原生失效",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop,DesktopError}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const cached=Bindings.ConfirmDiscoveryAdoptionNative;
    raw.ConfirmDiscoveryAdoptionNative.mockRejectedValueOnce({code:"conflict",message:"立项结果未知"});
    await expect(desktop.confirmDiscoveryAdoptionNative(confirm)).rejects.toBeInstanceOf(DesktopError);
    expect(raw.ConfirmDiscoveryAdoptionNative).toHaveBeenCalledTimes(1);expect(raw.ReadDiscoveryAdoptionStatusNative).not.toHaveBeenCalled();
    const pending:DiscoveryAdoptionView={id:f.id,workspace:f.workspace,workspace_hash:f.hash,report_digest:f.report,state:"pending",pick:1,choice_revision:0};
    raw.ReadDiscoveryAdoptionStatusNative.mockResolvedValueOnce(pending);
    expect(await desktop.readDiscoveryAdoptionStatusNative(status)).toEqual(pending);
    const changed: DiscoveryAdoptionView = {...pending, state: "changed"};
    raw.ReadDiscoveryAdoptionStatusNative.mockResolvedValueOnce(changed);
    const changedStatus = await desktop.readDiscoveryAdoptionStatusNative(status);
    expect(changedStatus).toEqual(changed);
    expect(changedStatus.task_id).toBeUndefined();
    expect(raw.ConfirmDiscoveryAdoptionNative).toHaveBeenCalledTimes(1);
    delete win.__YIFOLD_HOST__;await expect(cached(confirm)).rejects.toThrow();
    expect(raw.ConfirmDiscoveryAdoptionNative).toHaveBeenCalledTimes(1);
  });
});
