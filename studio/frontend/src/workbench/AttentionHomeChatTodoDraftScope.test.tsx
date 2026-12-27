import { act, cleanup, render, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { desktop } from "../desktop/client";
import AttentionHome from "./AttentionHome";
import type { TodoChatDraftProposal } from "./NativePersonalChatPanel";

type TodoProps = {
  onOfferTodoChatDraft?: (question: string) => boolean;
  onReminderLocatorBusyChange?: (busy: boolean) => void;
  chatTodoDraftProposal?: { serial: number; title: string };
  onChatTodoDraftConsumed?: (serial: number) => boolean;
  draftBlocked?: boolean;
};
type ChatProps = {
  todoDraftProposal?: TodoChatDraftProposal;
  onTodoDraftConsumed?: (serial: number) => boolean;
  onOfferChatTodoDraft?: (title: string) => boolean;
  onChatTodoDraftInvalidated?: () => void;
  draftBlocked?: boolean;
};

// 仅子面板边界替身：独立核对真实父层的双向单槽、旧回调、原序号与来源失效。
// 用户选择原回答行及采用后的真实待办表单由独立真实子面板整合测试核验。
const capture = vi.hoisted(() => ({ todo: undefined as TodoProps | undefined, chat: undefined as ChatProps | undefined }));
vi.mock("./NativeTodoPanel", () => ({ default: (props: TodoProps) => { capture.todo = props; return <section aria-label="本机手工待办" />; } }));
vi.mock("./NativePersonalChatPanel", () => ({ default: (props: ChatProps) => { capture.chat = props; return <section aria-label="本机个人对话" />; } }));
vi.mock("../desktop/client", () => ({
  desktop: Object.fromEntries(["nativePersonalTodosAvailable", "nativePersonalChatAvailable", "readAttention", "listPersonalTodosNative",
    "previewPersonalTodoAddNative", "confirmPersonalTodoAddNative", "previewPersonalChatNative",
    "confirmPersonalChatNative", "readPersonalChatStatusNative"].map(k => [k, vi.fn()])),
}));
const props = {
  workspace: "/synthetic/a", workspaceReady: true, runs: [], instances: [], workflowError: false,
  onRun: vi.fn(), onWorkflow: vi.fn(), onRefresh: vi.fn(async () => {}),
};
const question = "请拆解合成待办；仅提供建议。";
const titleA = "核对旧书目录", titleB = "安排志愿者分工";
function noRPC() {
  expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();
  expect(desktop.previewPersonalTodoAddNative).not.toHaveBeenCalled();
  expect(desktop.confirmPersonalTodoAddNative).not.toHaveBeenCalled();
  expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();
  expect(desktop.confirmPersonalChatNative).not.toHaveBeenCalled();
  expect(desktop.readPersonalChatStatusNative).not.toHaveBeenCalled();
  expect(desktop.readAttention).toHaveBeenCalledTimes(1);
  expect(props.onRefresh).not.toHaveBeenCalled();
}
async function ready() { await waitFor(() => expect(capture.todo?.draftBlocked).toBe(false)); }
function offerTitle(title: string) {
  act(() => { expect(capture.chat?.onOfferChatTodoDraft?.(title)).toBe(true); });
  const current = capture.todo?.chatTodoDraftProposal;
  expect(current?.title).toBe(title);
  expect(capture.chat?.todoDraftProposal).toBeUndefined();
  return current!;
}
function offerQuestion() {
  act(() => { expect(capture.todo?.onOfferTodoChatDraft?.(question)).toBe(true); });
  const current = capture.chat?.todoDraftProposal;
  expect(current?.question).toBe(question);
  expect(capture.todo?.chatTodoDraftProposal).toBeUndefined();
  return current!;
}
describe("从对话原回答到待办草稿的父层双向互斥提议", () => {
  beforeEach(() => {
    vi.clearAllMocks(); capture.todo = undefined; capture.chat = undefined;
    vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(true);
    vi.mocked(desktop.nativePersonalChatAvailable).mockReturnValue(true);
    vi.mocked(desktop.readAttention).mockResolvedValue({ at: new Date().toISOString(), agenda: [], mandates: [], issues: [], opportunities: [], gaps: [] });
  });
  afterEach(cleanup);

  it("共享唯一槽和递增序号，新明确方向替换旧提议，另一目的地或旧序号不得消费", async () => {
    render(<AttentionHome {...props} />); await ready();
    const a = offerTitle(titleA), oldConsume = capture.todo!.onChatTodoDraftConsumed!;
    expect(Object.keys(a).sort()).toEqual(["serial", "title"]);
    const b = offerQuestion(), oldChatConsume = capture.chat!.onTodoDraftConsumed!;
    expect(b.serial).toBeGreaterThan(a.serial);
    expect(Object.keys(b).sort()).toEqual(["question", "serial"]);
    act(() => {
      expect(oldConsume(a.serial)).toBe(false);
      expect(capture.todo!.onChatTodoDraftConsumed!(b.serial)).toBe(false);
    });
    const c = offerTitle(titleB);
    expect(c.serial).toBeGreaterThan(b.serial);
    act(() => {
      expect(oldChatConsume(b.serial)).toBe(false);
      expect(capture.chat!.onTodoDraftConsumed!(c.serial)).toBe(false);
      expect(capture.todo!.onChatTodoDraftConsumed!(a.serial)).toBe(false);
      expect(capture.todo!.onChatTodoDraftConsumed!(c.serial)).toBe(true);
      expect(capture.todo!.onChatTodoDraftConsumed!(c.serial)).toBe(false);
    });
    expect(capture.todo!.chatTodoDraftProposal).toBeUndefined();
    expect(capture.chat!.todoDraftProposal).toBeUndefined();
    noRPC();
  });

  it("对话原回答失效同步撤去反向提议，不能误清已经另行选择的B80问题草稿", async () => {
    render(<AttentionHome {...props} />); await ready();
    const a = offerTitle(titleA), oldConsume = capture.todo!.onChatTodoDraftConsumed!, oldOffer = capture.chat!.onOfferChatTodoDraft!;
    act(() => {
      capture.chat!.onChatTodoDraftInvalidated!();
      expect(oldConsume(a.serial)).toBe(false);
    });
    expect(capture.todo!.chatTodoDraftProposal).toBeUndefined();
    act(() => { expect(oldOffer(titleA)).toBe(false); });
    const b = offerQuestion();
    act(() => { capture.chat!.onChatTodoDraftInvalidated!(); });
    expect(capture.chat!.todoDraftProposal).toEqual(b);
    act(() => { expect(capture.chat!.onTodoDraftConsumed!(b.serial)).toBe(true); });
    expect(capture.chat!.todoDraftProposal).toBeUndefined();
    noRPC();
  });

  it("反向提议经由同一忙、工作区A→B→A、能力和卸载防线；残留回调不复活且不影响新槽", async () => {
    const page = render(<AttentionHome {...props} />); await ready();
    const a = offerTitle(titleA), oldConsume = capture.todo!.onChatTodoDraftConsumed!, oldOffer = capture.chat!.onOfferChatTodoDraft!,
      staleInvalidation = capture.chat!.onChatTodoDraftInvalidated!;
    act(() => {
      capture.todo!.onReminderLocatorBusyChange!(true);
      expect(oldConsume(a.serial)).toBe(false);
    });
    expect(capture.todo!.chatTodoDraftProposal).toBeUndefined();
    act(() => { capture.todo!.onReminderLocatorBusyChange!(false); });
    await ready();
    act(() => { expect(oldOffer(titleA)).toBe(false); });
    const b = offerTitle(titleB), scopedConsume = capture.todo!.onChatTodoDraftConsumed!;
    page.rerender(<AttentionHome {...props} workspace="/synthetic/b" />);
    expect(capture.todo!.chatTodoDraftProposal).toBeUndefined();
    page.rerender(<AttentionHome {...props} />);
    await ready();
    const c = offerTitle(titleA);
    act(() => { staleInvalidation(); expect(scopedConsume(b.serial)).toBe(false); });
    expect(capture.todo!.chatTodoDraftProposal).toEqual(c);
    vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(false);
    page.rerender(<AttentionHome {...props} />);
    expect(capture.chat!.onOfferChatTodoDraft).toBeUndefined();
    vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(true);
    page.rerender(<AttentionHome {...props} />); await ready();
    expect(capture.todo!.chatTodoDraftProposal).toBeUndefined();
    act(() => {
      for (const bad of ["", " padded ", "多行\n标题", "x".repeat(1025)]) expect(capture.chat!.onOfferChatTodoDraft!(bad)).toBe(false);
    });
    const d = offerTitle(titleB), finalConsume = capture.todo!.onChatTodoDraftConsumed!, finalOffer = capture.chat!.onOfferChatTodoDraft!;
    noRPC(); page.unmount();
    expect(finalConsume(d.serial)).toBe(false); expect(finalOffer(titleA)).toBe(false);
    noRPC();
  });
});
