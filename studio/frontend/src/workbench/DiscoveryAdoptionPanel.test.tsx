import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import type { ComponentProps } from "react";
import { desktop } from "../desktop/client";
import type { DiscoveryAdoptionPreview, DiscoveryAdoptionView, DiscoveryReviewView, NativeDiscoveryAdoptionRequest } from "../desktop/types";
import DiscoveryAdoptionPanel from "./DiscoveryAdoptionPanel";

vi.mock("../desktop/client", () => ({desktop: {previewDiscoveryAdoptionNative: vi.fn(), confirmDiscoveryAdoptionNative: vi.fn(), readDiscoveryAdoptionStatusNative: vi.fn()}}));
const id = "study_" + "a".repeat(64), reportDigest = "sha256:" + "b".repeat(64), workspaceHash = "sha256:" + "c".repeat(64), confirmDigest = "sha256:" + "d".repeat(64);
const workspace = "/tmp/chosen-course", canonical = "/private/tmp/chosen-course", task = "task_1_" + "a".repeat(22);
const item = (letter: string) => "item_1_" + letter.repeat(22);
const refs = ["intent", "constraint", "case", "signal", "counterexample"].map((kind, i) => ({id: item("abcde"[i]), kind, text: "证据" + i, recorded_at: "2026-01-01T09:00:00Z"}));
function report(both = false): DiscoveryReviewView {
  const titles = ["试听样品", "纸面问卷"];
  return {id, phase: "awaiting_choice", choice_revision: 0, report_digest: reportDigest, eligibility: "current", can_dismiss: true, can_reopen: false,
    input: {trial: "weekend-course", evidence: refs},
    options: titles.map(title => ({title, customer: "家长", claim: "需求" + title, experiment: "手工核实" + title, success: "明确试用意愿", stop: "没有试用意愿", case_id: refs[2].id, signal_id: refs[3].id})),
    reviews: titles.map((title, i) => ({title, verdict: i === 0 || both ? "test" : "hold", objection: "此前未有明确需求", gap: "缺实际观察", counterexample_id: refs[4].id}))};
}
function preview(q: NativeDiscoveryAdoptionRequest, r = report()): DiscoveryAdoptionPreview {
  const o = r.options![q.pick - 1], v = r.reviews![q.pick - 1];
  return {id: q.id, pick: q.pick, choice_revision: q.expected_revision, report_digest: q.report_digest,
    workspace: q.workspace === workspace ? canonical : q.workspace, workspace_hash: workspaceHash, confirm_digest: confirmDigest,
    goal: `实验 ${o.title}｜对象 ${o.customer}｜假设 ${o.claim}｜行动 ${o.experiment}｜来源 ${q.id} 第 ${q.pick} 项`,
    acceptance: ["记录实际结果并对照成功标准 " + o.success, "核对停止条件 " + o.stop, "核对反例 " + v.objection, "补充或明确标记证据缺口 " + v.gap]};
}
const view = (p: DiscoveryAdoptionPreview, state: DiscoveryAdoptionView["state"] = "created"): DiscoveryAdoptionView => ({
  id: p.id, workspace: p.workspace, workspace_hash: p.workspace_hash, report_digest: p.report_digest, choice_revision: p.choice_revision, state,
  pick: state === "not_applied" ? 0 : p.pick, ...(state === "created" ? {task_id: task, task_revision: 1, task_state: "active", plan_digest: "sha256:" + "e".repeat(64)} : {})});
const q: NativeDiscoveryAdoptionRequest = {id, workspace, pick: 1, expected_revision: 0, report_digest: reportDigest};
const old = preview(q);
function makePanel(overrides: Partial<ComponentProps<typeof DiscoveryAdoptionPanel>> = {}) {
  const props = {report: report(), workspace, onSaving: vi.fn(), onChanged: vi.fn(), ...overrides};
  const result = render(<DiscoveryAdoptionPanel {...props} />);
  return {...result, props};
}
function select(p = 1) { fireEvent.change(screen.getByLabelText("选择人工试验"), {target: {value: String(p)}}); }
function prepare() { fireEvent.click(screen.getByRole("button", {name: "预览手工立项"})); }
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(desktop.previewDiscoveryAdoptionNative).mockImplementation(async q => preview(q));
  vi.mocked(desktop.confirmDiscoveryAdoptionNative).mockImplementation(async q => view(preview(q)));
});

describe("明确工作区的一次普通任务立项", () => {
  it("仅 test 可选，不自动选取或预览，展示规范位置与任务定义，确认绑定独立摘要并防双击", async () => {
    let settle!: (v: DiscoveryAdoptionView) => void;
    vi.mocked(desktop.confirmDiscoveryAdoptionNative).mockReturnValueOnce(new Promise(resolve => {settle = resolve;}));
    const {props} = makePanel();
    expect(screen.getByLabelText("选择人工试验")).toHaveValue("");
    expect(screen.getByRole("option", {name: /纸面问卷/})).toBeDisabled();
    select(2); expect(screen.getByRole("button", {name: "预览手工立项"})).toBeDisabled();
    expect(desktop.previewDiscoveryAdoptionNative).not.toHaveBeenCalled();
    expect(desktop.confirmDiscoveryAdoptionNative).not.toHaveBeenCalled();
    expect(desktop.readDiscoveryAdoptionStatusNative).not.toHaveBeenCalled();
    select(); prepare();
    const confirm = await screen.findByRole("button", {name: "确认创建普通任务"});
    expect(desktop.previewDiscoveryAdoptionNative).toHaveBeenCalledWith(q);
    expect(screen.getByText(canonical)).toBeVisible();
    expect(screen.getByText(workspaceHash)).toBeVisible();
    expect(screen.getByText(old.goal)).toBeVisible();
    expect(screen.getByText(old.acceptance[0])).toBeVisible();
    fireEvent.click(confirm); fireEvent.click(confirm);
    expect(desktop.confirmDiscoveryAdoptionNative).toHaveBeenCalledTimes(1);
    expect(desktop.confirmDiscoveryAdoptionNative).toHaveBeenCalledWith({...q, confirm: confirmDigest});
    expect(props.onSaving).toHaveBeenCalledWith(true);
    expect(screen.getByRole("button", {name: "核对原立项回执"})).toBeDisabled();
    await act(async () => settle(view(old)));
    expect(screen.getByText(task)).toBeVisible();
    expect(screen.getByText(/实际方案 1/)).toBeVisible();
    expect(screen.queryByRole("button", {name: "预览手工立项"})).toBeNull();
    expect(props.onChanged).toHaveBeenCalledWith(view(old));
    expect(props.onSaving).toHaveBeenLastCalledWith(false);
  });
  it("空/相对工作区、历史/过期资料及 hold-only 无立项入口", () => {
    const {props, rerender} = makePanel({workspace: ""});
    expect(screen.queryByRole("button", {name: "预览手工立项"})).toBeNull();
    rerender(<DiscoveryAdoptionPanel {...props} workspace="relative"/>);
    expect(screen.queryByRole("button", {name: "预览手工立项"})).toBeNull();
    rerender(<DiscoveryAdoptionPanel {...props} workspace={workspace} report={{...report(), eligibility: "stale"}}/>);
    expect(screen.queryByRole("button", {name: "预览手工立项"})).toBeNull();
    rerender(<DiscoveryAdoptionPanel {...props} workspace={workspace} report={{...report(), reviews: report().reviews!.map(v => ({...v, verdict:"hold"}))}}/>);
    expect(screen.queryByRole("button", {name: "预览手工立项"})).toBeNull();
    expect(desktop.previewDiscoveryAdoptionNative).not.toHaveBeenCalled();
  });
  it("改选/切工作区或报告修订取消旧预览，迟到和错字段预览不可确认", async () => {
    let settle!: (p: DiscoveryAdoptionPreview) => void;
    vi.mocked(desktop.previewDiscoveryAdoptionNative).mockReturnValueOnce(new Promise(resolve => {settle = resolve;}));
    const r = report(true), {props, rerender} = makePanel({report:r});
    select(); prepare(); select(2); await act(async () => settle(old));
    expect(screen.queryByRole("button", {name: "确认创建普通任务"})).toBeNull();
    prepare(); await screen.findByRole("button", {name: "确认创建普通任务"});
    rerender(<DiscoveryAdoptionPanel {...props} workspace="/tmp/another"/>);
    expect(screen.queryByRole("button", {name: "确认创建普通任务"})).toBeNull();
    expect(screen.getByLabelText("选择人工试验")).toHaveValue("");
    select(); vi.mocked(desktop.previewDiscoveryAdoptionNative).mockImplementationOnce(async q => ({...preview(q), goal:"被替换"}));
    prepare(); expect(await screen.findByRole("alert")).toHaveTextContent("不能确认");
    expect(screen.queryByRole("button", {name: "确认创建普通任务"})).toBeNull();
    prepare(); await screen.findByRole("button", {name: "确认创建普通任务"});
    rerender(<DiscoveryAdoptionPanel {...props} workspace="/tmp/another" report={{...r, choice_revision:2, report_digest:"sha256:" + "f".repeat(64)}}/>);
    expect(screen.queryByRole("button", {name: "确认创建普通任务"})).toBeNull();
    expect(desktop.confirmDiscoveryAdoptionNative).not.toHaveBeenCalled();
  });
  it("未知写入只手动查同一原报告/原工作区，错 hash 拒、pending 不重派、exact created 才显示任务", async () => {
    vi.mocked(desktop.confirmDiscoveryAdoptionNative).mockRejectedValueOnce(new Error("private detail"));
    vi.mocked(desktop.readDiscoveryAdoptionStatusNative).mockResolvedValueOnce({...view(old), workspace_hash: reportDigest}).mockResolvedValueOnce(view(old, "pending")).mockResolvedValueOnce(view(old));
    const {props} = makePanel(); select(); prepare(); fireEvent.click(await screen.findByRole("button", {name: "确认创建普通任务"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("不会自动重试");
    expect(screen.queryByText("private detail")).toBeNull();
    expect(screen.queryByRole("button", {name: "预览手工立项"})).toBeNull();
    expect(desktop.readDiscoveryAdoptionStatusNative).not.toHaveBeenCalled();
    const read = screen.getByRole("button", {name: "核对原立项回执"});
    fireEvent.click(read); expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");
    expect(props.onChanged).not.toHaveBeenCalled();
    fireEvent.click(read); expect(await screen.findByText(/已有未确认的立项预留/)).toBeVisible();
    expect(screen.queryByText(task)).toBeNull();
    fireEvent.click(read); expect(await screen.findByText(task)).toBeVisible();
    expect(props.onChanged).toHaveBeenLastCalledWith(view(old));
    expect(vi.mocked(desktop.readDiscoveryAdoptionStatusNative).mock.calls).toEqual([[{id, workspace}], [{id, workspace}], [{id, workspace}]]);
    expect(desktop.confirmDiscoveryAdoptionNative).toHaveBeenCalledTimes(1);
  });
  it("not_applied 明确未领取后，仍需用户重新选择/预览/确认，不会自动重试", async () => {
    vi.mocked(desktop.confirmDiscoveryAdoptionNative).mockResolvedValueOnce(view(old,"not_applied"));
    makePanel(); select(); prepare(); fireEvent.click(await screen.findByRole("button", {name: "确认创建普通任务"}));
    expect(await screen.findByText(/尚未领取立项/)).toBeVisible();
    expect(screen.getByLabelText("选择人工试验")).toHaveValue("");
    expect(desktop.confirmDiscoveryAdoptionNative).toHaveBeenCalledTimes(1);
    select(); prepare(); expect(await screen.findByRole("button", {name: "确认创建普通任务"})).toBeEnabled();
    expect(desktop.confirmDiscoveryAdoptionNative).toHaveBeenCalledTimes(1);
  });
  it("另一实际方案被立项时明确显示真实 pick，不误认本次选项成功；历史查询不猜 pick", async () => {
    vi.mocked(desktop.confirmDiscoveryAdoptionNative).mockRejectedValueOnce(new Error("fixture"));
    const both = report(true), other = view(preview({...q,pick: 2}, both));
    const {props, rerender} = makePanel({report: both}); select(); prepare(); fireEvent.click(await screen.findByRole("button", {name:"确认创建普通任务"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确");
    vi.mocked(desktop.readDiscoveryAdoptionStatusNative).mockResolvedValueOnce(other);
    fireEvent.click(screen.getByRole("button", {name:"核对原立项回执"}));
    expect(await screen.findByText(/另一项立项/)).toBeVisible(); expect(screen.getByText(/实际方案 2/)).toBeVisible();
    expect(props.onChanged).toHaveBeenCalledWith(other);
    rerender(<DiscoveryAdoptionPanel key="history" {...props} report={{...both, phase:"adopted", eligibility:"historical",can_dismiss:false}}/>);
    expect(screen.queryByLabelText("选择人工试验")).toBeNull();
    vi.mocked(desktop.readDiscoveryAdoptionStatusNative).mockResolvedValueOnce(other);
    fireEvent.click(screen.getByRole("button", {name:"核对原立项回执"}));
    expect(await screen.findByText(/实际方案 2/)).toBeVisible();
    expect(desktop.readDiscoveryAdoptionStatusNative).toHaveBeenLastCalledWith({id,workspace});
    expect(desktop.confirmDiscoveryAdoptionNative).toHaveBeenCalledTimes(1);
  });
  it("历史冷读已观察的规范工作区发生别名漂移时持续拒绝，失败不取消原绑定", async () => {
    const historical = {...report(), phase:"adopted", eligibility:"historical" as const, can_dismiss:false};
    const other = {...view(old), workspace:"/private/tmp/changed", workspace_hash:"sha256:" + "f".repeat(64)};
    vi.mocked(desktop.readDiscoveryAdoptionStatusNative).mockResolvedValueOnce(view(old)).mockResolvedValueOnce(other).mockResolvedValueOnce(other);
    const {props} = makePanel({report:historical});
    const read = screen.getByRole("button", {name:"核对原立项回执"});
    fireEvent.click(read); expect(await screen.findByText(task)).toBeVisible();
    for (let i=0;i<2;i++) {
      fireEvent.click(read); expect(await screen.findByRole("alert")).toHaveTextContent("目前无法核对");
      expect(screen.queryByText(task)).toBeNull();
    }
    expect(props.onChanged).toHaveBeenCalledTimes(1);
    expect(desktop.confirmDiscoveryAdoptionNative).not.toHaveBeenCalled();
  });
  it("共享父锁同步拒绝会保留预览及未知回执，不发确认或冷读", async () => {
    const lock = vi.fn().mockReturnValueOnce(false).mockReturnValueOnce(true).mockReturnValueOnce(true).mockReturnValueOnce(false).mockReturnValue(true);
    vi.mocked(desktop.confirmDiscoveryAdoptionNative).mockRejectedValueOnce(new Error("fixture"));
    vi.mocked(desktop.readDiscoveryAdoptionStatusNative).mockResolvedValueOnce(view(old));
    makePanel({onSaving:lock}); select(); prepare(); const button = await screen.findByRole("button", {name:"确认创建普通任务"});
    fireEvent.click(button); expect(desktop.confirmDiscoveryAdoptionNative).not.toHaveBeenCalled(); expect(button).toBeEnabled();
    fireEvent.click(button); expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确");
    const read = screen.getByRole("button", {name:"核对原立项回执"}); fireEvent.click(read); expect(desktop.readDiscoveryAdoptionStatusNative).not.toHaveBeenCalled();
    fireEvent.click(read); expect(await screen.findByText(task)).toBeVisible();
    expect(lock.mock.calls).toEqual([[true],[true],[false],[true],[true],[false]]);
  });
  it("切换工作区的迟到确认不污染新范围，回执范围错误不报告成功", async () => {
    let settle!: (v: DiscoveryAdoptionView) => void;
    vi.mocked(desktop.confirmDiscoveryAdoptionNative).mockReturnValueOnce(new Promise(resolve => {settle = resolve;}));
    const {props, rerender} = makePanel(); select(); prepare(); fireEvent.click(await screen.findByRole("button", {name:"确认创建普通任务"}));
    rerender(<DiscoveryAdoptionPanel {...props} workspace="/tmp/other"/>); await act(async () => settle(view(old)));
    expect(screen.queryByText(task)).toBeNull(); expect(props.onChanged).not.toHaveBeenCalled();
    select(); prepare(); const button = await screen.findByRole("button", {name:"确认创建普通任务"});
    vi.mocked(desktop.confirmDiscoveryAdoptionNative).mockResolvedValueOnce(view(old));
    fireEvent.click(button); expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确");
    expect(props.onChanged).not.toHaveBeenCalled();
    expect(desktop.confirmDiscoveryAdoptionNative).toHaveBeenNthCalledWith(1,{...q,confirm:confirmDigest});
    expect(desktop.confirmDiscoveryAdoptionNative).toHaveBeenNthCalledWith(2,{...q,workspace:"/tmp/other",confirm:confirmDigest});
  });
});
