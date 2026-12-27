import { act, cleanup, render, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { desktop } from "../desktop/client";
import AttentionHome from "./AttentionHome";
import type { TodoChatDraftProposal } from "./NativePersonalChatPanel";

type TodoProps = {
  onOfferTodoChatDraft?: (question: string) => boolean;
  onReminderLocatorBusyChange?: (busy: boolean) => void;
  draftBlocked?: boolean;
};
type ChatProps = {
  todoDraftProposal?: TodoChatDraftProposal;
  onTodoDraftConsumed?: (serial: number) => boolean;
  draftBlocked?: boolean;
};

// 仅替换子面板以独立核对父层对象生命周期与迟到回调；完整用户路径由真实面板联测覆盖。
const capture = vi.hoisted(() => ({ todo: undefined as TodoProps | undefined, chat: undefined as ChatProps | undefined }));
vi.mock("./NativeTodoPanel", () => ({ default: (props: TodoProps) => { capture.todo = props; return <section aria-label="待办边界替身" />; } }));
vi.mock("./NativePersonalChatPanel", () => ({ default: (props: ChatProps) => { capture.chat = props; return <section aria-label="本机个人对话" />; } }));
vi.mock("../desktop/client", () => ({
  desktop: Object.fromEntries(["nativePersonalTodosAvailable", "nativePersonalChatAvailable", "readAttention",
    "listPersonalTodosNative", "previewPersonalChatNative", "confirmPersonalChatNative", "readPersonalChatStatusNative"].map(k => [k, vi.fn()])),
}));
const props = {
  workspace: "/synthetic/a", workspaceReady: true, runs: [], instances: [], workflowError: false,
  onRun: vi.fn(), onWorkflow: vi.fn(), onRefresh: vi.fn(async () => {}),
};
const a = "请拆解合成待办 A；仅提供建议。", b = "请拆解合成待办 B；仅提供建议。";
function noRPC() {
  expect(desktop.listPersonalTodosNative).not.toHaveBeenCalled();
  expect(desktop.previewPersonalChatNative).not.toHaveBeenCalled();
  expect(desktop.confirmPersonalChatNative).not.toHaveBeenCalled();
  expect(desktop.readPersonalChatStatusNative).not.toHaveBeenCalled();
  expect(desktop.readAttention).toHaveBeenCalledTimes(1);
  expect(props.onRefresh).not.toHaveBeenCalled();
}
async function ready() { await waitFor(() => expect(capture.todo?.draftBlocked).toBe(false)); }
function offer(question: string) {
  act(() => { expect(capture.todo?.onOfferTodoChatDraft?.(question)).toBe(true); });
  const current = capture.chat?.todoDraftProposal;
  expect(current?.question).toBe(question);
  return current!;
}

describe("待办问题草稿父层单次提议范围", () => {
  beforeEach(() => {
    vi.clearAllMocks(); capture.todo = undefined; capture.chat = undefined;
    vi.mocked(desktop.nativePersonalTodosAvailable).mockReturnValue(true);
    vi.mocked(desktop.nativePersonalChatAvailable).mockReturnValue(true);
    vi.mocked(desktop.readAttention).mockResolvedValue({ at: new Date().toISOString(), agenda: [], mandates: [], issues: [], opportunities: [], gaps: [] });
  });
  afterEach(cleanup);

  it("新明确选择仅替换未采用提议，旧序号失效；精确新序号只消费一次，无任何新增RPC", async () => {
    render(<AttentionHome {...props} />); await ready();
    const old = offer(a), oldConsume = capture.chat!.onTodoDraftConsumed!, current = offer(b);
    expect(current.serial).toBeGreaterThan(old.serial);
    act(() => { expect(oldConsume(old.serial)).toBe(false); });
    expect(capture.chat!.todoDraftProposal).toEqual(current);
    const consume = capture.chat!.onTodoDraftConsumed!;
    act(() => { expect(consume(current.serial)).toBe(true); expect(consume(current.serial)).toBe(false); });
    expect(capture.chat!.todoDraftProposal).toBeUndefined();
    noRPC();
  });

  it("来源变忙同步撤去提议，解锁不能复活旧回调；旧上下文A→B→A和卸载均不可消费", async () => {
    const page = render(<AttentionHome {...props} />); await ready();
    const offered = offer(a), staleOffer = capture.todo!.onOfferTodoChatDraft!, staleConsume = capture.chat!.onTodoDraftConsumed!;
    act(() => {
      capture.todo!.onReminderLocatorBusyChange!(true);
      expect(staleConsume(offered.serial)).toBe(false);
    });
    expect(capture.chat!.todoDraftProposal).toBeUndefined();
    act(() => { capture.todo!.onReminderLocatorBusyChange!(false); });
    await ready();
    act(() => { expect(staleOffer(a)).toBe(false); });
    const next = offer(b), lost = capture.chat!.onTodoDraftConsumed!, stale = capture.todo!.onOfferTodoChatDraft!;
    page.rerender(<AttentionHome {...props} workspace="/synthetic/b" />);
    expect(capture.chat!.todoDraftProposal).toBeUndefined();
    page.rerender(<AttentionHome {...props} />);
    await ready();
    act(() => { expect(lost(next.serial)).toBe(false); expect(stale(a)).toBe(false); });
    const fresh = offer(a), finalConsume = capture.chat!.onTodoDraftConsumed!, finalOffer = capture.todo!.onOfferTodoChatDraft!;
    noRPC();
    page.unmount();
    expect(finalConsume(fresh.serial)).toBe(false); expect(finalOffer(b)).toBe(false);
    noRPC();
  });

  it("能力丢失、活跃对话/工作区就绪变化清未采用提议；不触发对话或新查询", async () => {
    const page = render(<AttentionHome {...props} />); await ready();
    const first = offer(a), consume = capture.chat!.onTodoDraftConsumed!;
    page.rerender(<AttentionHome {...props} firstChatActive personalChatActive />);
    expect(capture.chat!.todoDraftProposal).toBeUndefined();
    act(() => { expect(consume(first.serial)).toBe(false); });
    page.rerender(<AttentionHome {...props} />); await ready();
    const second = offer(b), prior = capture.chat!.onTodoDraftConsumed!;
    vi.mocked(desktop.nativePersonalChatAvailable).mockReturnValue(false);
    page.rerender(<AttentionHome {...props} />);
    expect(capture.todo?.onOfferTodoChatDraft).toBeUndefined();
    act(() => { expect(prior(second.serial)).toBe(false); });
    vi.mocked(desktop.nativePersonalChatAvailable).mockReturnValue(true);
    page.rerender(<AttentionHome {...props} />); await ready();
    expect(capture.chat!.todoDraftProposal).toBeUndefined();
    const third = offer(a), oldConsume = capture.chat!.onTodoDraftConsumed!;
    page.rerender(<AttentionHome {...props} workspaceReady={false} />);
    expect(capture.chat!.todoDraftProposal).toBeUndefined();
    act(() => { expect(oldConsume(third.serial)).toBe(false); });
    noRPC();
  });
});
