import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ComponentProps } from "react";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { desktop } from "../desktop/client";
import type { NativeSignalDecisionStatus, NativeSignalFollowupRequest, NativeSignalFollowupView, NativeSignalReviewRequest } from "../desktop/types";
import SignalFollowupPanel from "./SignalFollowupPanel";

vi.mock("../desktop/client", () => ({desktop: {prepareSignalFollowupNative: vi.fn(), readSignalFollowupStatusNative: vi.fn()}}));
const item = (letter: string) => "item_1_" + letter.repeat(22);
const selection: NativeSignalReviewRequest = {id: "mandate_1_" + "a".repeat(22), revision: 7, intent_id: item("b"), signal_id: item("c"), constraint_id: item("d")};
const future = (minutes = 60) => new Date(Date.now() + minutes * 60_000).toISOString();
const decision = (): NativeSignalDecisionStatus => ({state: "active", choice: "follow_up", version: 3, until: future()});
const id = "followup_" + "a".repeat(64), digest = "sha256:" + "b".repeat(64), todo = item("e");
const text = "核实周末体验课公开条件，不报名、不付费";
function localFuture(minutes = 20) {
  const d = new Date(Date.now() + minutes * 60_000);
  const n = (v: number) => String(v).padStart(2, "0");
  return `${d.getFullYear()}-${n(d.getMonth()+1)}-${n(d.getDate())}T${n(d.getHours())}:${n(d.getMinutes())}`;
}
const preview = (q: NativeSignalFollowupRequest): NativeSignalFollowupView => ({id, digest, decision_version: q.decision_version, due: q.due, text: q.text, state: "preview"});
const created = (q: NativeSignalFollowupRequest): NativeSignalFollowupView => ({...preview(q), state: "created", todo_id: todo, todo_status: "open"});
function makePanel(overrides: Partial<ComponentProps<typeof SignalFollowupPanel>> = {}) {
  const props = {selection, decision: decision(), validUntil: future(50), onSaving: vi.fn(), onSaved: vi.fn(), ...overrides};
  const result = render(<SignalFollowupPanel {...props} />);
  return {...result, props};
}
function fill(value = text, due = localFuture()) {
  fireEvent.change(screen.getByLabelText("明确待办内容"), {target: {value}});
  fireEvent.change(screen.getByLabelText("待办截止时间（本机时区）"), {target: {value: due}});
  return new Date(due).toISOString();
}
function startPreview() {fireEvent.click(screen.getByRole("button", {name: "预览跟进待办"}));}
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(desktop.prepareSignalFollowupNative).mockImplementation(async q => q.confirm ? created(q) : preview(q));
});

describe("本机一次性跟进待办", () => {
  it("没有默认选择，不自动调用；严格同一冻结请求二次确认并防双击", async () => {
    let settle!: (v: NativeSignalFollowupView) => void;
    vi.mocked(desktop.prepareSignalFollowupNative).mockImplementationOnce(async q => preview(q)).mockReturnValueOnce(new Promise(resolve => {settle = resolve;}));
    const {props} = makePanel();
    expect(screen.getByLabelText("明确待办内容")).toHaveValue("");
    expect(screen.getByLabelText("待办截止时间（本机时区）")).toHaveValue("");
    expect(screen.getByRole("button", {name: "预览跟进待办"})).toBeDisabled();
    expect(desktop.prepareSignalFollowupNative).not.toHaveBeenCalled();
    expect(desktop.readSignalFollowupStatusNative).not.toHaveBeenCalled();
    const due = fill(); startPreview();
    const button = await screen.findByRole("button", {name: "确认创建跟进待办"});
    const request = {...selection, decision_version: 3, text, due};
    expect(desktop.prepareSignalFollowupNative).toHaveBeenNthCalledWith(1, request);
    fireEvent.click(button); fireEvent.click(button);
    expect(desktop.prepareSignalFollowupNative).toHaveBeenCalledTimes(2);
    expect(desktop.prepareSignalFollowupNative).toHaveBeenNthCalledWith(2, {...request, confirm: digest});
    expect(props.onSaving).toHaveBeenCalledWith(true);
    expect(screen.queryByRole("button", {name: "确认创建跟进待办"})).toBeNull();
    expect(screen.getByRole("button", {name: "查询原回执"})).toBeDisabled();
    await act(async () => settle(created(request)));
    expect(screen.getByText("原待办创建回执")).toBeVisible();
    expect(screen.getByText(todo)).toBeVisible();
    expect(props.onSaved).toHaveBeenCalledTimes(1);
    expect(props.onSaved).toHaveBeenCalledWith(created(request));
    expect(props.onSaving).toHaveBeenLastCalledWith(false);
    expect(screen.queryByRole("button", {name: "预览跟进待办"})).toBeNull();
  });
  it("编辑和范围变化使已有及迟到预览失效，错误预览不能确认", async () => {
    let settle!: (v: NativeSignalFollowupView) => void;
    vi.mocked(desktop.prepareSignalFollowupNative).mockReturnValueOnce(new Promise(resolve => {settle = resolve;}));
    const {props, rerender} = makePanel(); fill(); startPreview();
    const q = vi.mocked(desktop.prepareSignalFollowupNative).mock.calls[0][0];
    fireEvent.change(screen.getByLabelText("明确待办内容"), {target: {value: "另一条明确待办"}});
    await act(async () => settle(preview(q)));
    expect(screen.queryByRole("button", {name: "确认创建跟进待办"})).toBeNull();
    startPreview(); await screen.findByRole("button", {name: "确认创建跟进待办"});
    rerender(<SignalFollowupPanel {...props} selection={{...selection, intent_id: item("f")}} />);
    expect(screen.queryByRole("button", {name: "确认创建跟进待办"})).toBeNull();
    expect(screen.getByLabelText("明确待办内容")).toHaveValue("");
    fill();
    vi.mocked(desktop.prepareSignalFollowupNative).mockImplementationOnce(async x => ({...preview(x), text: "被替换"}));
    startPreview(); expect(await screen.findByRole("alert")).toHaveTextContent("不能确认");
    expect(screen.queryByRole("button", {name: "确认创建跟进待办"})).toBeNull();
    expect(props.onSaved).not.toHaveBeenCalled();
  });
  it("未知写入保留原编号，禁止重派，只按用户点击冷读 pending 与 created", async () => {
    const {props} = makePanel();
    const due = fill();
    vi.mocked(desktop.prepareSignalFollowupNative).mockImplementationOnce(async q => preview(q)).mockRejectedValueOnce(new Error("private implementation detail"));
    startPreview(); fireEvent.click(await screen.findByRole("button", {name: "确认创建跟进待办"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("不会自动重试");
    expect(screen.getByText(id)).toBeVisible();
    expect(screen.queryByText("private implementation detail")).toBeNull();
    expect(desktop.prepareSignalFollowupNative).toHaveBeenCalledTimes(2);
    expect(desktop.readSignalFollowupStatusNative).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", {name: "预览跟进待办"})).toBeNull();
    expect(props.onSaved).not.toHaveBeenCalled();
    const pending: NativeSignalFollowupView = {id, digest, decision_version: 3, due, state: "pending", todo_id: todo, todo_status: "missing"};
    vi.mocked(desktop.readSignalFollowupStatusNative).mockRejectedValueOnce(new Error("private status detail")).mockResolvedValueOnce(pending).mockResolvedValueOnce({...pending, state: "created", todo_status: "closed"});
    const lookup = screen.getByRole("button", {name: "查询原回执"});
    fireEvent.click(lookup); expect(await screen.findByRole("alert")).toHaveTextContent("目前无法核对");
    expect(screen.queryByText("private status detail")).toBeNull();
    fireEvent.click(lookup); expect(await screen.findByRole("alert")).toHaveTextContent("仍待人工对账");
    expect(props.onSaved).not.toHaveBeenCalled();
    fireEvent.click(lookup); await screen.findByText("原待办创建回执");
    expect(screen.getByText(/曾确认创建 · 待办 已完成/)).toBeVisible();
    expect(props.onSaved).toHaveBeenCalledTimes(1);
    expect(props.onSaved).toHaveBeenCalledWith({...pending, state: "created", todo_status: "closed"});
    expect(vi.mocked(desktop.readSignalFollowupStatusNative).mock.calls).toEqual([[id], [id], [id]]);
    expect(desktop.prepareSignalFollowupNative).toHaveBeenCalledTimes(2);
  });
  it("错误创建回执或冷读回执不报告成功，不泄露替换内容", async () => {
    const {props} = makePanel(); const due = fill();
    vi.mocked(desktop.prepareSignalFollowupNative).mockImplementationOnce(async q => preview(q)).mockImplementationOnce(async q => ({...created(q), id: "followup_" + "c".repeat(64), text: "秘密替换"}));
    startPreview(); fireEvent.click(await screen.findByRole("button", {name: "确认创建跟进待办"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确");
    expect(screen.queryByText("秘密替换")).toBeNull();
    vi.mocked(desktop.readSignalFollowupStatusNative).mockResolvedValueOnce({id, digest: "sha256:" + "c".repeat(64), decision_version: 3, due, state: "created", todo_id: todo, todo_status: "open"});
    fireEvent.click(screen.getByRole("button", {name: "查询原回执"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("目前无法核对");
    expect(props.onSaved).not.toHaveBeenCalled();
    expect(desktop.readSignalFollowupStatusNative).toHaveBeenCalledTimes(1);
    expect(desktop.readSignalFollowupStatusNative).toHaveBeenCalledWith(id);
    expect(screen.getByText(id)).toBeVisible();
  });
  it("非继续核对、过期、父编辑锁及越界内容均不得发送", async () => {
    const {props, rerender} = makePanel({decision: {...decision(), choice: "defer"}});
    expect(screen.queryByLabelText("明确待办内容")).toBeNull();
    rerender(<SignalFollowupPanel {...props} decision={{...decision(), until: future(-5)}} />);
    expect(screen.queryByLabelText("明确待办内容")).toBeNull();
    rerender(<SignalFollowupPanel {...props} decision={decision()} disabled />);
    expect(screen.getByLabelText("明确待办内容")).toBeDisabled();
    expect(screen.getByRole("button", {name: "预览跟进待办"})).toBeDisabled();
    rerender(<SignalFollowupPanel {...props} decision={decision()} validUntil={future(10)} />);
    fill(text, localFuture(30)); startPreview(); expect(await screen.findByRole("alert")).toHaveTextContent("截止时间");
    fill("过长".repeat(400), localFuture(5)); startPreview(); expect(await screen.findByRole("alert")).toHaveTextContent("1024 字节");
    expect(desktop.prepareSignalFollowupNative).not.toHaveBeenCalled();
  });
});
