import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import type { ComponentProps } from "react";
import { desktop } from "../desktop/client";
import type { DiscoveryReviewView, NativeDiscoveryChoiceRequest } from "../desktop/types";
import DiscoveryChoicePanel from "./DiscoveryChoicePanel";

vi.mock("../desktop/client", () => ({desktop: {chooseDiscoveryNative: vi.fn(), readDiscoveryReportNative: vi.fn()}}));
const id = "study_" + "a".repeat(64), digest = "sha256:" + "b".repeat(64);
const digestFor = (revision: number) => "sha256:" + "bcdef"[revision].repeat(64);
const item = (letter: string) => "item_1_" + letter.repeat(22);
const intent = item("a"), constraint = item("b"), caseID = item("c"), signalID = item("d"), counter = item("e");
const observation = (id: string, kind: string, text: string) => ({id, kind, text, recorded_at: "2026-01-01T09:00:00Z"});
function report(): DiscoveryReviewView {
  return {id, phase: "awaiting_choice", choice_revision: 0, report_digest: digest, eligibility: "current", can_dismiss: true, can_reopen: false,
    input: {trial: "fixture", evidence: [observation(intent, "intent", "目标"), observation(constraint,"constraint","约束"), observation(caseID,"case","案例"), observation(signalID,"signal","信号"), observation(counter,"counterexample","反例")]},
    options: ["样品", "问卷"].map(title => ({title, customer: "用户", claim: "假设" + title, experiment: "试验" + title, success: "有明确意愿", stop: "无明确意愿", case_id: caseID, signal_id: signalID})),
    reviews: ["样品", "问卷"].map((title, i) => ({title, verdict: i === 0 ? "test" : "hold", objection: "反例", gap: "尚缺证据", counterexample_id: counter}))};
}
const dismissed = (r = report()): DiscoveryReviewView => ({...r, phase: "dismissed", choice_revision: r.choice_revision + 1, report_digest: digestFor(r.choice_revision + 1), choice_reason: "not_now", can_dismiss: false, can_reopen: true});
const reopened = (r = dismissed()): DiscoveryReviewView => ({...r, phase: "awaiting_choice", choice_revision: r.choice_revision + 1, report_digest: digestFor(r.choice_revision + 1), choice_reason: undefined, can_dismiss: true, can_reopen: false});
function makePanel(overrides: Partial<ComponentProps<typeof DiscoveryChoicePanel>> = {}) {
  const props = {report: report(), onSaving: vi.fn(), onChanged: vi.fn(), ...overrides};
  const result = render(<DiscoveryChoicePanel {...props} />);
  return {...result, props};
}
function prepare(reason = "not_now") {
  fireEvent.change(screen.getByLabelText("搁置原因"), {target: {value: reason}});
  fireEvent.click(screen.getByRole("button", {name: "预览搁置"}));
}
const q: NativeDiscoveryChoiceRequest = {id, action: "dismiss", reason: "not_now", expected_revision: 0, confirm: digest};
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(desktop.chooseDiscoveryNative).mockResolvedValue(dismissed());
});

describe("完整探索报告的明确事件选择", () => {
  it("空原因无默认、预览纯本地，确认精确原报告与修订且防双击", async () => {
    let settle!: (r: DiscoveryReviewView) => void;
    vi.mocked(desktop.chooseDiscoveryNative).mockReturnValueOnce(new Promise(resolve => {settle = resolve;}));
    const {props, rerender} = makePanel();
    expect(screen.getByLabelText("搁置原因")).toHaveValue("");
    expect(screen.getByRole("button", {name: "预览搁置"})).toBeDisabled();
    expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();
    expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();
    prepare();
    expect(screen.getByText("此预览未写入任何记录；确认后仅修改这一份报告。")).toBeVisible();
    expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();
    const button = screen.getByRole("button", {name: "确认搁置报告"});
    fireEvent.click(button); fireEvent.click(button);
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledWith(q);
    expect(props.onSaving).toHaveBeenCalledWith(true);
    expect(screen.queryByRole("button", {name: "确认搁置报告"})).toBeNull();
    expect(screen.getByRole("button", {name: "重新核对原报告"})).toBeDisabled();
    const result = dismissed();
    await act(async () => settle(result));
    expect(props.onChanged).toHaveBeenCalledTimes(1);
    expect(props.onChanged).toHaveBeenCalledWith(result);
    expect(props.onSaving).toHaveBeenLastCalledWith(false);
    expect(screen.getByText(/已搁置原报告/)).toBeVisible();
    rerender(<DiscoveryChoicePanel {...props} report={result} />);
    expect(screen.getByRole("button", {name: "预览重开"})).toBeEnabled();
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
  });
  it("重开不带理由，仍需单独预览和确认报告原摘要与奇数修订", async () => {
    const original = dismissed();
    vi.mocked(desktop.chooseDiscoveryNative).mockResolvedValueOnce(reopened(original));
    const {props} = makePanel({report: original});
    expect(screen.queryByLabelText("搁置原因")).toBeNull();
    fireEvent.click(screen.getByRole("button", {name: "预览重开"}));
    expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", {name: "确认重开报告"}));
    expect(await screen.findByText(/已重开原报告/)).toBeVisible();
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledWith({id, action: "reopen", expected_revision: 1, confirm: digestFor(1)});
    expect(props.onChanged).toHaveBeenCalledWith(reopened(original));
  });
  it("修改原因或报告范围丢弃旧预览，过期 gate 不会授权重开", () => {
    const {props, rerender} = makePanel();
    prepare("irrelevant");
    expect(screen.getByRole("button", {name: "确认搁置报告"})).toBeEnabled();
    fireEvent.change(screen.getByLabelText("搁置原因"), {target: {value: "mistaken"}});
    expect(screen.queryByRole("button", {name: "确认搁置报告"})).toBeNull();
    prepare();
    rerender(<DiscoveryChoicePanel {...props} report={{...report(), choice_revision: 2, report_digest: digestFor(2)}} />);
    expect(screen.queryByRole("button", {name: "确认搁置报告"})).toBeNull();
    expect(screen.getByLabelText("搁置原因")).toHaveValue("");
    rerender(<DiscoveryChoicePanel {...props} report={{...dismissed(), eligibility: "stale", can_reopen: false}} />);
    expect(screen.queryByRole("button", {name: "预览重开"})).toBeNull();
    expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();
  });
  it("未知不重派，冷读错 ID/倒退/不同摘要不解锁，确认实际转换才更新", async () => {
    vi.mocked(desktop.chooseDiscoveryNative).mockRejectedValueOnce(new Error("private error detail"));
    const {props, rerender} = makePanel(); prepare();
    fireEvent.click(screen.getByRole("button", {name: "确认搁置报告"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("不会自动重试");
    expect(screen.getByText(id)).toBeVisible();
    expect(screen.queryByText("private error detail")).toBeNull();
    expect(screen.queryByRole("button", {name: "预览搁置"})).toBeNull();
    expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();
    // 同一 ID 的可用性改变不能默认为未知写入成功，也不能移除原状态冷读。
    rerender(<DiscoveryChoicePanel {...props} report={{...report(), eligibility: "stale", can_dismiss: false}} />);
    expect(screen.getByRole("button", {name: "重新核对原报告"})).toBeEnabled();
    vi.mocked(desktop.readDiscoveryReportNative)
      .mockResolvedValueOnce({...dismissed(), id: "study_" + "c".repeat(64)})
      .mockResolvedValueOnce({...report(), report_digest: digestFor(1)})
      .mockResolvedValueOnce({...dismissed(), report_digest: digest})
      .mockResolvedValueOnce({...report(), choice_revision: -1})
      .mockResolvedValueOnce(dismissed());
    const read = screen.getByRole("button", {name: "重新核对原报告"});
    for (let i = 0; i < 4; i++) {
      fireEvent.click(read);
      expect(await screen.findByRole("alert")).toHaveTextContent("目前无法核对");
      expect(screen.queryByRole("button", {name: "预览搁置"})).toBeNull();
    }
    fireEvent.click(read);
    expect(await screen.findByText(/已冷读确认当前报告为已搁置/)).toBeVisible();
    expect(props.onChanged).toHaveBeenCalledTimes(1);
    expect(props.onChanged).toHaveBeenCalledWith(dismissed());
    expect(vi.mocked(desktop.readDiscoveryReportNative).mock.calls).toEqual([[id], [id], [id], [id], [id]]);
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
  });
  it("冷读确认未观察到转换，只可由人重新预览并确认，绝不自动重复", async () => {
    vi.mocked(desktop.chooseDiscoveryNative).mockRejectedValueOnce(new Error("fixture"));
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(report());
    const {props} = makePanel(); prepare(); fireEvent.click(screen.getByRole("button", {name: "确认搁置报告"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确");
    fireEvent.click(screen.getByRole("button", {name: "重新核对原报告"}));
    expect(await screen.findByText(/未观察到这次转换/)).toBeVisible();
    expect(props.onChanged).toHaveBeenCalledTimes(1);
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("button", {name: "确认搁置报告"})).toBeNull();
    prepare();
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", {name: "确认搁置报告"}));
    expect(await screen.findByText(/已搁置原报告/)).toBeVisible();
    expect(vi.mocked(desktop.chooseDiscoveryNative).mock.calls).toEqual([[q], [q]]);
  });
  it("冷读跨多个选择修订只展示真实当前状态，不推断此前写入成功", async () => {
    vi.mocked(desktop.chooseDiscoveryNative).mockRejectedValueOnce(new Error("fixture"));
    const later = reopened(dismissed());
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(later);
    const {props, rerender} = makePanel(); prepare(); fireEvent.click(screen.getByRole("button", {name: "确认搁置报告"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确");
    fireEvent.click(screen.getByRole("button", {name: "重新核对原报告"}));
    expect(await screen.findByText(/不能据此推断此前写入结果/)).toBeVisible();
    expect(props.onChanged).toHaveBeenCalledWith(later);
    expect(screen.queryByRole("button", {name: "确认搁置报告"})).toBeNull();
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
    rerender(<DiscoveryChoicePanel {...props} report={later} />);
    prepare();
    expect(screen.getByRole("button", {name: "确认搁置报告"})).toBeEnabled();
    // 之后同报告的资格发生变化也不应被此前已收到的父回读永久锁死。
    rerender(<DiscoveryChoicePanel {...props} report={{...later, eligibility: "stale"}} />);
    prepare();
    expect(screen.getByRole("button", {name: "确认搁置报告"})).toBeEnabled();
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
  });
  it("冷读发现同修订已立项的历史报告，不能谎称搁置成功；变化证据回执仍拒绝", async () => {
    vi.mocked(desktop.chooseDiscoveryNative).mockRejectedValueOnce(new Error("fixture"));
    const adopted: DiscoveryReviewView = {...report(), phase: "adopted", eligibility: "historical", can_dismiss: false, can_reopen: false};
    const tampered = {...adopted, input: {...adopted.input, evidence: adopted.input.evidence!.map((r, i) => i === 0 ? {...r, text: "替换了冻结资料"} : r)}};
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(tampered).mockResolvedValueOnce(adopted);
    const {props, rerender} = makePanel(); prepare(); fireEvent.click(screen.getByRole("button", {name: "确认搁置报告"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确");
    const read = screen.getByRole("button", {name: "重新核对原报告"});
    fireEvent.click(read); expect(await screen.findByRole("alert")).toHaveTextContent("目前无法核对");
    expect(props.onChanged).not.toHaveBeenCalled();
    fireEvent.click(read); expect(await screen.findByText(/已重新核对原报告：已立项/)).toHaveTextContent("不能据此推断此前写入结果");
    expect(props.onChanged).toHaveBeenCalledWith(adopted);
    rerender(<DiscoveryChoicePanel {...props} report={adopted} />);
    expect(screen.queryByRole("button", {name: "预览搁置"})).toBeNull();
    expect(screen.queryByRole("button", {name: "预览重开"})).toBeNull();
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
  });
  it("共享父锁同步拒绝时保留确认与未知回执，不发第二路动作", async () => {
    const lock = vi.fn().mockReturnValueOnce(false).mockReturnValueOnce(true).mockReturnValueOnce(true).mockReturnValueOnce(false).mockReturnValue(true);
    vi.mocked(desktop.chooseDiscoveryNative).mockRejectedValueOnce(new Error("fixture"));
    vi.mocked(desktop.readDiscoveryReportNative).mockResolvedValueOnce(dismissed());
    makePanel({onSaving: lock}); prepare();
    const confirm = screen.getByRole("button", {name: "确认搁置报告"});
    fireEvent.click(confirm);
    expect(desktop.chooseDiscoveryNative).not.toHaveBeenCalled();
    expect(confirm).toBeEnabled();
    fireEvent.click(confirm); expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确");
    const read = screen.getByRole("button", {name: "重新核对原报告"});
    fireEvent.click(read); expect(desktop.readDiscoveryReportNative).not.toHaveBeenCalled();
    expect(read).toBeEnabled();
    fireEvent.click(read); expect(await screen.findByText(/已冷读确认当前报告为已搁置/)).toBeVisible();
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
    expect(desktop.readDiscoveryReportNative).toHaveBeenCalledTimes(1);
    expect(lock.mock.calls).toEqual([[true], [true], [false], [true], [true], [false]]);
  });
  it("无授权入口、错误回执和父级锁均失败关闭", async () => {
    const {props, rerender} = makePanel({report: {...report(), eligibility: "incomplete", input: {trial: "", evidence: null}, options: null, reviews: null, can_dismiss: false}});
    expect(screen.queryByRole("button", {name: "预览搁置"})).toBeNull();
    rerender(<DiscoveryChoicePanel {...props} report={{...report(), phase: "dismissed", choice_revision: 0, can_dismiss: false, can_reopen: true}} />);
    expect(screen.queryByRole("button", {name: "预览重开"})).toBeNull();
    rerender(<DiscoveryChoicePanel {...props} report={{...report(), eligibility: "historical"}} />);
    expect(screen.queryByRole("button", {name: "预览搁置"})).toBeNull();
    rerender(<DiscoveryChoicePanel {...props} report={report()} disabled />);
    expect(screen.getByLabelText("搁置原因")).toBeDisabled();
    rerender(<DiscoveryChoicePanel {...props} report={{...report(), eligibility: "stale"}} />);
    prepare();
    vi.mocked(desktop.chooseDiscoveryNative).mockResolvedValueOnce({...dismissed(), report_digest: digest});
    fireEvent.click(screen.getByRole("button", {name: "确认搁置报告"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确");
    expect(props.onChanged).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", {name: "预览搁置"})).toBeNull();
    expect(desktop.chooseDiscoveryNative).toHaveBeenCalledTimes(1);
  });
});
