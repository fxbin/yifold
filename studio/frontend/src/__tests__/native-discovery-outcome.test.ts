import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type {
  ExperimentOutcomeNativeView, ExperimentOutcomeReviewPreview,
  NativeDiscoveryOutcomeStatusRequest, NativeDiscoveryOutcomeReviewRequest, NativeDiscoveryOutcomeConfirmRequest,
} from "../desktop/types";

const f = vi.hoisted(() => ({
  id: "study_" + "1".repeat(64), report: "sha256:" + "2".repeat(64),
  confirm: "sha256:" + "3".repeat(64), hash: "sha256:" + "4".repeat(64), workspace: "/synthetic/纸卡 项目",
  task: "task_123456789_" + "a".repeat(22), record: "item_123456789_" + "b".repeat(22),
}));
const raw = vi.hoisted(() => {
  const view: ExperimentOutcomeNativeView = {
    study_id: f.id, pick: 1, report_digest: f.report, workspace: f.workspace, workspace_hash: f.hash,
    task_id: f.task, task_revision: 1, task_state: "active", report_state: "no_current_report",
    report_authority: "user_reported_unverified",
  };
  return {
    Health: vi.fn(async () => ({ok: true})),
    ReadDiscoveryOutcomeNative: vi.fn(async (_q: NativeDiscoveryOutcomeStatusRequest): Promise<ExperimentOutcomeNativeView> => view),
    PreviewDiscoveryOutcomeNative: vi.fn(async (q: NativeDiscoveryOutcomeReviewRequest): Promise<ExperimentOutcomeReviewPreview> => ({
      ...view, expected_report_id: q.expected_report_id, decision: q.decision, minutes: q.minutes,
      entry_kind: q.decision === "stop" ? "counterexample" : "signal",
      entry_text: "用户自述，未核实 · " + q.text + " · " + q.source, confirm_digest: f.confirm,
    })),
    ConfirmDiscoveryOutcomeNative: vi.fn(async (q: NativeDiscoveryOutcomeConfirmRequest): Promise<ExperimentOutcomeNativeView> => ({
      ...view, report_state: "reported", saved_record_id: f.record,
      report: {id: f.record, kind: q.decision === "stop" ? "counterexample" : "signal",
        text: q.text, created_at: "2030-01-01T00:00:00Z", expires_at: "2030-02-01T00:00:00Z"},
    })),
  };
});
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js", () => raw);
type Globals = {_wails?:unknown,wails?:unknown,__YIFOLD_HOST__?:string,__YIFOLD_BRIDGE__?:unknown,__YIFOLD_FORCE_DEMO__?:boolean};
const win = window as unknown as Globals;
function clearGlobals() {
  delete win._wails; delete win.wails; delete win.__YIFOLD_HOST__; delete win.__YIFOLD_BRIDGE__; delete win.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({}, "", "/");
}
const status: NativeDiscoveryOutcomeStatusRequest = {id: f.id, workspace: f.workspace};
const review: NativeDiscoveryOutcomeReviewRequest = {
  ...status, report_digest: f.report, task_id: f.task, expected_task_revision: 1, expected_report_id: "",
  decision: "stop", minutes: 15, text: "  模拟访谈无试用承诺，零成交  ", source: "  模拟访谈 01 · 02 😀  ",
};
const confirm: NativeDiscoveryOutcomeConfirmRequest = {...review, confirm: f.confirm};

describe("原生实验复盘仅作为用户自述", () => {
  beforeEach(() => {vi.resetModules();vi.clearAllMocks();clearGlobals()});
  afterEach(clearGlobals);

  it("明确原任务和空复盘身份，分别冷读、预览、确认，不修改文字或推断验收", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const {desktop} = await import("../desktop/client");
    const cold = await desktop.readDiscoveryOutcomeNative(status);
    expect(cold.task_state).toBe("active");
    expect(cold.report_state).toBe("no_current_report");
    expect(cold.report_authority).toBe("user_reported_unverified");
    expect(raw.ReadDiscoveryOutcomeNative).toHaveBeenCalledWith(status);
    expect(raw.PreviewDiscoveryOutcomeNative).not.toHaveBeenCalled();
    expect(raw.ConfirmDiscoveryOutcomeNative).not.toHaveBeenCalled();
    const p = await desktop.previewDiscoveryOutcomeNative(review);
    expect(p.expected_report_id).toBe("");
    expect(p.entry_kind).toBe("counterexample");
    expect(p.entry_text).toContain(review.text);
    expect(p.entry_text).toContain(review.source);
    expect(raw.PreviewDiscoveryOutcomeNative).toHaveBeenCalledWith(review);
    expect(raw.ConfirmDiscoveryOutcomeNative).not.toHaveBeenCalled();
    const saved = await desktop.confirmDiscoveryOutcomeNative({...review, confirm:p.confirm_digest});
    expect(raw.ConfirmDiscoveryOutcomeNative).toHaveBeenCalledWith(confirm);
    expect(saved.saved_record_id).toBe(f.record);
    expect(saved.task_revision).toBe(cold.task_revision);
    expect(saved.task_state).toBe(cold.task_state);
    expect(raw.ConfirmDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
  });

  it("历史/更正文本原样自述，不从内容解析决定；明确引用当前记录才能预览替换", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const {desktop} = await import("../desktop/client");
    const legacy: ExperimentOutcomeNativeView = {
      study_id: f.id, pick: 1, report_digest: f.report, workspace: f.workspace, workspace_hash: f.hash,
      task_id: f.task, task_revision: 2, task_state: "active", report_state: "reported", report_authority: "user_reported_unverified",
      report: {id:f.record,kind:"signal",text:"用户更正：仍未知",created_at:"2030-01-01T00:00:00Z",expires_at:"2030-02-01T00:00:00Z"},
    };
    raw.ReadDiscoveryOutcomeNative.mockResolvedValueOnce(legacy);
    expect(await desktop.readDiscoveryOutcomeNative(status)).toEqual(legacy);
    const replacement = {...review, expected_report_id: f.record, expected_task_revision: 2, decision: "hold" as const};
    await desktop.previewDiscoveryOutcomeNative(replacement);
    expect(raw.PreviewDiscoveryOutcomeNative).toHaveBeenCalledWith(replacement);
    expect(raw.ConfirmDiscoveryOutcomeNative).not.toHaveBeenCalled();
  });

  it("拒绝错误身份、缺失 own 记录、非正整数、额外字段、控制字符及非法确认", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const {desktop} = await import("../desktop/client");
    const {Bindings} = await import("../desktop/wails-api");
    const {expected_report_id: _omitted, ...absent} = review;
    const invalid: unknown[] = [
      absent, {...review,expected_report_id:undefined}, {...review,expected_report_id:null}, {...review,expected_report_id:"other"},
      {...review,id:"../other"}, {...review,workspace:"relative"}, {...review,task_id:"../task"},
      {...review,expected_task_revision:0}, {...review,expected_task_revision:undefined}, {...review,expected_task_revision:1.5},
      {...review,expected_task_revision:Number.MAX_SAFE_INTEGER+1}, {...review,minutes:0}, {...review,minutes:-1},
      {...review,minutes:1.25}, {...review,minutes:Infinity}, {...review,report_digest:"sha256:wrong"},
      {...review,decision:"accept"}, {...review,text:" "}, {...review,text:"多\n行"}, {...review,text:"\ud800"},
      {...review,source:"\u202e来源"}, {...review,source:""}, {...review,provider:"other"}, {...review,state_dir:"/other"},
      {...review,confirm:f.confirm},
    ];
    for (const q of invalid) {
      await expect(desktop.previewDiscoveryOutcomeNative(q as NativeDiscoveryOutcomeReviewRequest)).rejects.toThrow();
      await expect(Bindings.PreviewDiscoveryOutcomeNative(q as NativeDiscoveryOutcomeReviewRequest)).rejects.toThrow();
    }
    await expect(Bindings.ConfirmDiscoveryOutcomeNative({...confirm,confirm:""})).rejects.toThrow();
    await expect(Bindings.ConfirmDiscoveryOutcomeNative({...confirm,confirm:undefined} as unknown as NativeDiscoveryOutcomeConfirmRequest)).rejects.toThrow();
    const missingRecord = {...confirm, expected_report_id: undefined} as unknown as NativeDiscoveryOutcomeConfirmRequest;
    await expect(Bindings.ConfirmDiscoveryOutcomeNative(missingRecord)).rejects.toThrow();
    await expect(Bindings.ReadDiscoveryOutcomeNative({...status,task_id:f.task} as NativeDiscoveryOutcomeStatusRequest)).rejects.toThrow();
    const get = vi.fn(() => "");
    const accessor = {...review}; Object.defineProperty(accessor,"expected_report_id",{enumerable:true,get});
    await expect(Bindings.PreviewDiscoveryOutcomeNative(accessor)).rejects.toThrow();
    expect(get).not.toHaveBeenCalled();
    await expect(Bindings.PreviewDiscoveryOutcomeNative(Object.assign(Object.create({expected_report_id:""}),absent))).rejects.toThrow();
    expect(raw.ReadDiscoveryOutcomeNative).not.toHaveBeenCalled();
    expect(raw.PreviewDiscoveryOutcomeNative).not.toHaveBeenCalled();
    expect(raw.ConfirmDiscoveryOutcomeNative).not.toHaveBeenCalled();
    await Bindings.PreviewDiscoveryOutcomeNative(Object.assign(Object.create(null),review));
    expect(raw.PreviewDiscoveryOutcomeNative).toHaveBeenCalledWith(review);
  });

  it.each(["http","demo"] as const)("%s 客户端、直接绑定和演示均不接触复盘", async (mode) => {
    const fake={ReadDiscoveryOutcomeNative:vi.fn(),PreviewDiscoveryOutcomeNative:vi.fn(),ConfirmDiscoveryOutcomeNative:vi.fn()};
    if(mode==="demo") win.__YIFOLD_BRIDGE__=fake;
    const {desktop}=await import("../desktop/client");const {Bindings,bridgeMode}=await import("../desktop/wails-api");
    expect(bridgeMode()).toBe(mode);
    await expect(desktop.readDiscoveryOutcomeNative(status)).rejects.toThrow();
    await expect(desktop.previewDiscoveryOutcomeNative(review)).rejects.toThrow();
    await expect(desktop.confirmDiscoveryOutcomeNative(confirm)).rejects.toThrow();
    await expect(Bindings.ReadDiscoveryOutcomeNative(status)).rejects.toThrow();
    await expect(Bindings.PreviewDiscoveryOutcomeNative(review)).rejects.toThrow();
    await expect(Bindings.ConfirmDiscoveryOutcomeNative(confirm)).rejects.toThrow();
    for(const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
    expect(raw.ReadDiscoveryOutcomeNative).not.toHaveBeenCalled();
    expect(raw.PreviewDiscoveryOutcomeNative).not.toHaveBeenCalled();
    expect(raw.ConfirmDiscoveryOutcomeNative).not.toHaveBeenCalled();
  });

  it("确认未知不自动重发或宣称保存，缓存函数每次检查原生模式",async()=>{
    win.__YIFOLD_HOST__="wails";
    const {desktop,DesktopError}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const cached=Bindings.ConfirmDiscoveryOutcomeNative;
    raw.ConfirmDiscoveryOutcomeNative.mockRejectedValueOnce({code:"conflict",message:"复盘未确认"});
    await expect(desktop.confirmDiscoveryOutcomeNative(confirm)).rejects.toBeInstanceOf(DesktopError);
    expect(raw.ConfirmDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
    expect(raw.ReadDiscoveryOutcomeNative).not.toHaveBeenCalled();
    expect(raw.PreviewDiscoveryOutcomeNative).not.toHaveBeenCalled();
    const checked=await desktop.readDiscoveryOutcomeNative(status);
    expect(checked.saved_record_id).toBeUndefined();
    delete win.__YIFOLD_HOST__;
    await expect(cached(confirm)).rejects.toThrow();
    expect(raw.ConfirmDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
  });
});
