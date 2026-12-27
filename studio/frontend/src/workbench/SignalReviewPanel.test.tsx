import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { desktop } from "../desktop/client";
import type { NativeSignalDecisionRequest, NativeSignalDecisionPreview, NativeSignalReview, NativeSignalReviewChoices, NativeSignalReviewRequest, DiscoveryEvidenceChoices, DiscoveryOfflinePreview, NativeSignalBaselineReceipt } from "../desktop/types";
import SignalReviewPanel from "./SignalReviewPanel";

vi.mock("../desktop/client", () => ({ desktop: {
  readSignalReviewChoices: vi.fn(), reviewSignalNative: vi.fn(), signalDecisionStatusNative: vi.fn(), decideSignalNative: vi.fn(),
  nativeSignalBaselineAvailable: vi.fn(), previewSignalBaselineNative: vi.fn(), confirmSignalBaselineNative: vi.fn(),
  nativeSignalChangeSourceAvailable: vi.fn(), previewSignalChangeSourceNative: vi.fn(), confirmSignalChangeSourceNative: vi.fn(),
  readSignalSourceHintNative: vi.fn(), readBoundSignalSourceNative: vi.fn(), prepareSignalFollowupNative: vi.fn(), readSignalFollowupStatusNative: vi.fn(),
  readSelectedDiscoveryChoicesNative: vi.fn(), previewSelectedDiscoveryNative: vi.fn(),
} }));
const id = "mandate_1_" + "a".repeat(22);
const item = (letter: string) => "item_1_" + letter.repeat(22);
const intent = item("b"), other = item("c"), constraint = item("d"), signal = item("e"), original = item("f");
const digest = "sha256:" + "a".repeat(64);
const expires = () => new Date(Date.now() + 60 * 60_000).toISOString();
const created = () => new Date(Date.now() - 60_000).toISOString();
const choice = (id: string, text: string) => ({id, text, created_at: created(), expires_at: expires()});
const choices = (): NativeSignalReviewChoices => ({id, revision: 7, until: expires(), intents: [choice(intent, "目标一"), choice(other, "目标二")], constraints: [choice(constraint, "约束")], signals: [choice(signal, "新摘录预览")]});
const record = (id: string, kind: string, text: string) => ({id, kind, text, created_at: created(), expires_at: expires(), source: kind === "signal" ? "https://example.org/course" : undefined});
const evidence = (q: NativeSignalReviewRequest): NativeSignalReview => ({
  id: q.id, revision: q.revision, agent_digest: digest, at: created(),
  intent: record(q.intent_id, "intent", "真实选定目标"), ...(q.constraint_id ? {constraint: record(q.constraint_id, "constraint", "真实约束")} : {}),
  original: record(original, "signal", "原摘录正文"), signal: record(q.signal_id, "signal", "<script>不执行</script> 新摘录正文"),
  change: {signal: "changed", at: created(), status: "attention", digest, count: 0, changed: true}, baseline_digest: digest,
  assessment: "insufficient_evidence", evidence: "观察与记录绑定一致", next_check: "人工核对适用条件", gaps: ["证据缺口"],
});
const receipt = (q: NativeSignalDecisionRequest): NativeSignalDecisionPreview => ({id: q.id, revision: q.revision, intent_id: q.intent_id, signal_id: q.signal_id,
  ...(q.constraint_id ? {constraint_id: q.constraint_id} : {}), choice: q.choice, until: q.until ?? "0001-01-01T00:00:00Z", version: q.expected_version + 1, digest, saved: !!q.confirm});
const q = {id, revision: 7, intent_id: intent, signal_id: signal};
function localFuture() {
  const d = new Date(Date.now() + 20 * 60_000);
  const n = (value: number) => String(value).padStart(2, "0");
  return `${d.getFullYear()}-${n(d.getMonth()+1)}-${n(d.getDate())}T${n(d.getHours())}:${n(d.getMinutes())}`;
}
function panel() {
  const onSaved = vi.fn(), onClose = vi.fn(), onSaving = vi.fn();
  const result = render(<SignalReviewPanel id={id} revision={7} title="课程信息" onSaved={onSaved} onClose={onClose} onSaving={onSaving} />);
  return {...result, onSaved, onClose, onSaving};
}
async function selectRecords(includeConstraint = false) {
  const select = await screen.findByLabelText("选择意愿") as HTMLSelectElement;
  expect(select.value).toBe("");
  fireEvent.change(select, {target: {value: intent}});
  fireEvent.change(screen.getByLabelText("选择本次新信号"), {target: {value: signal}});
  if (includeConstraint) fireEvent.change(screen.getByLabelText("选择约束（可选）"), {target: {value: constraint}});
}
async function reviewSelected() {
  fireEvent.click(screen.getByRole("button", {name: "核对所选资料"}));
  await screen.findByText("核对结果");
}
function chooseDefer() {
  fireEvent.change(screen.getByLabelText("事件选择"), {target: {value: "defer"}});
  const until = localFuture();
  fireEvent.change(screen.getByLabelText("选择截止时间（本机时区）"), {target: {value: until}});
  return new Date(until).toISOString();
}
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(desktop.nativeSignalChangeSourceAvailable).mockReturnValue(true);
  vi.mocked(desktop.readSignalReviewChoices).mockImplementation(async () => choices());
  vi.mocked(desktop.reviewSignalNative).mockImplementation(async q => evidence(q));
  vi.mocked(desktop.signalDecisionStatusNative).mockResolvedValue({state: "missing", version: 0, until: "0001-01-01T00:00:00Z"});
  vi.mocked(desktop.decideSignalNative).mockImplementation(async q => receipt(q));
});

describe("本机事件核对面板", () => {
  it("明确选择且可不选约束，证据纯文本，二次确认精确冻结请求", async () => {
    const {onSaved, onSaving, container} = panel();
    expect(screen.queryByText("原摘录正文")).toBeNull();
    await selectRecords();
    expect(desktop.reviewSignalNative).not.toHaveBeenCalled();
    expect(desktop.decideSignalNative).not.toHaveBeenCalled();
    await reviewSelected();
    expect(desktop.reviewSignalNative).toHaveBeenCalledWith(q);
    expect(desktop.signalDecisionStatusNative).toHaveBeenCalledWith(q);
    expect(screen.getByText("原摘录正文")).toBeVisible();
    expect(screen.getByText("<script>不执行</script> 新摘录正文")).toBeVisible();
    expect(container.querySelector("script")).toBeNull();
    expect(screen.getByText("未选择约束，不等于没有约束。")).toBeVisible();
    expect(screen.getByText("人工核对适用条件")).toBeVisible();
    const until = chooseDefer();
    fireEvent.click(screen.getByRole("button", {name: "预览事件选择"}));
    const confirm = await screen.findByRole("button", {name: "确认保存事件选择"});
    const expected = {...q, choice: "defer", expected_version: 0, until};
    expect(desktop.decideSignalNative).toHaveBeenCalledTimes(1);
    expect(desktop.decideSignalNative).toHaveBeenLastCalledWith(expected);
    fireEvent.click(confirm);
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(1));
    expect(desktop.decideSignalNative).toHaveBeenCalledTimes(2);
    expect(desktop.decideSignalNative).toHaveBeenLastCalledWith({...expected, confirm: digest});
    expect(onSaving).toHaveBeenCalledWith(true);
    expect(onSaving).toHaveBeenCalledWith(false);
  });
  it("切换记录丢弃迟到证据，改变选择丢弃迟到及已有预览", async () => {
    let finishReview!: (v: NativeSignalReview) => void;
    vi.mocked(desktop.reviewSignalNative).mockReturnValueOnce(new Promise(resolve => {finishReview = resolve;}));
    panel(); await selectRecords(true);
    fireEvent.click(screen.getByRole("button", {name: "核对所选资料"}));
    fireEvent.change(screen.getByLabelText("选择意愿"), {target: {value: other}});
    await act(async () => finishReview(evidence({...q, constraint_id: constraint})));
    expect(screen.queryByText("核对结果")).toBeNull();
    await reviewSelected();
    expect(desktop.reviewSignalNative).toHaveBeenLastCalledWith({...q, intent_id: other, constraint_id: constraint});
    let finishPreview!: (v: NativeSignalDecisionPreview) => void;
    vi.mocked(desktop.decideSignalNative).mockReturnValueOnce(new Promise(resolve => {finishPreview = resolve;}));
    chooseDefer(); fireEvent.click(screen.getByRole("button", {name: "预览事件选择"}));
    const pending = vi.mocked(desktop.decideSignalNative).mock.calls[0][0];
    fireEvent.change(screen.getByLabelText("事件选择"), {target: {value: "irrelevant"}});
    await act(async () => finishPreview(receipt(pending)));
    expect(screen.queryByRole("button", {name: "确认保存事件选择"})).toBeNull();
    fireEvent.click(screen.getByRole("button", {name: "预览事件选择"}));
    await screen.findByRole("button", {name: "确认保存事件选择"});
    fireEvent.change(screen.getByLabelText("选择约束（可选）"), {target: {value: ""}});
    expect(screen.queryByRole("button", {name: "确认保存事件选择"})).toBeNull();
    expect(screen.queryByText("核对结果")).toBeNull();
  });
  it("保存未知不重派，重新核对版本才可更正或撤回", async () => {
    const {onSaved} = panel(); await selectRecords(); await reviewSelected(); chooseDefer();
    vi.mocked(desktop.decideSignalNative).mockImplementationOnce(async q => receipt(q)).mockRejectedValueOnce(new Error("hidden detail"));
    fireEvent.click(screen.getByRole("button", {name: "预览事件选择"}));
    fireEvent.click(await screen.findByRole("button", {name: "确认保存事件选择"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("不会自动重试");
    expect(screen.queryByText("hidden detail")).toBeNull();
    expect(desktop.decideSignalNative).toHaveBeenCalledTimes(2);
    expect(onSaved).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", {name: "确认保存事件选择"})).toBeNull();
    vi.mocked(desktop.signalDecisionStatusNative).mockResolvedValue({state: "active", version: 1, choice: "defer", until: expires()});
    fireEvent.click(screen.getByRole("button", {name: "核对所选资料"}));
    await screen.findByText("记录一次事件选择（可选）");
    fireEvent.change(screen.getByLabelText("事件选择"), {target: {value: "withdraw"}});
    expect(screen.queryByLabelText("选择截止时间（本机时区）")).toBeNull();
    fireEvent.click(screen.getByRole("button", {name: "预览事件选择"}));
    fireEvent.click(await screen.findByRole("button", {name: "确认保存事件选择"}));
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(2));
    expect(desktop.decideSignalNative).toHaveBeenLastCalledWith({...q, choice: "withdraw", expected_version: 1, confirm: digest});
  });
  it("空候选、修订漂移、错误回执失败关闭", async () => {
    vi.mocked(desktop.readSignalReviewChoices).mockResolvedValueOnce({...choices(), intents: [], signals: [], constraints: []});
    const {unmount} = panel();
    expect(await screen.findByText(/没有本次变化后确认的同源新摘录/)).toBeVisible();
    expect(screen.getByRole("button", {name: "核对所选资料"})).toBeDisabled();
    expect(desktop.decideSignalNative).not.toHaveBeenCalled();
    vi.mocked(desktop.readSignalReviewChoices).mockResolvedValueOnce({...choices(), revision: 8});
    fireEvent.click(screen.getByRole("button", {name: "重新读取候选"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("修订或期限已变化");
    expect(screen.queryByLabelText("选择意愿")).toBeNull();
    unmount(); panel(); await selectRecords();
    vi.mocked(desktop.reviewSignalNative).mockResolvedValueOnce(evidence({...q, signal_id: original}));
    fireEvent.click(screen.getByRole("button", {name: "核对所选资料"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("所选资料无法核对");
    expect(screen.queryByText("原摘录正文")).toBeNull();
    await reviewSelected(); chooseDefer();
    vi.mocked(desktop.decideSignalNative).mockImplementationOnce(async q => ({...receipt(q), signal_id: original}));
    fireEvent.click(screen.getByRole("button", {name: "预览事件选择"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("预览范围或版本不一致");
    expect(screen.queryByRole("button", {name: "确认保存事件选择"})).toBeNull();
  });
  it("未手选新信号或未提供新版能力时不显示推进基准控件", async()=>{
    vi.mocked(desktop.nativeSignalBaselineAvailable).mockReturnValue(false);
    panel();await selectRecords();
    expect(screen.queryByRole("region",{name:"推进比较基准"})).toBeNull();
    expect(desktop.previewSignalBaselineNative).not.toHaveBeenCalled();
    expect(desktop.confirmSignalBaselineNative).not.toHaveBeenCalled();
    expect(desktop.readSignalSourceHintNative).not.toHaveBeenCalled();
  });
  it.each(["applied","unconfirmed"] as const)("正式基准确认尝试冻结旧决策与执行资格但保留原号回执：%s",async status=>{
    vi.mocked(desktop.nativeSignalBaselineAvailable).mockReturnValue(true);
    const until=expires(),check_started_at=new Date(Date.now()-180000).toISOString(),signal_created_at=new Date(Date.now()-120000).toISOString(),signal_expires_at=until;
    const source_url="https://example.org/course",match="新摘录",excerpt="新摘录预览",next_at=new Date(Date.now()+600000).toISOString();
    const base_digest="sha256:"+"b".repeat(64),review_digest="sha256:"+"c".repeat(64),previous_baseline_digest="sha256:"+"d".repeat(64);
    const candidate={id:signal,text:excerpt,created_at:signal_created_at,expires_at:signal_expires_at};
    vi.mocked(desktop.readSignalReviewChoices).mockResolvedValue({...choices(),until,signals:[candidate]});
    vi.mocked(desktop.signalDecisionStatusNative).mockResolvedValue({state:"active",version:3,choice:"follow_up",until});
    const req={mandate_id:id,revision:7,change_digest:digest,signal_id:signal};
    vi.mocked(desktop.readSignalSourceHintNative).mockResolvedValue({id,revision:7,url:source_url,match,digest,check_started_at,until});
    vi.mocked(desktop.previewSignalBaselineNative).mockResolvedValue({...req,base_digest,review_digest,status:"reviewable",check_started_at,until,signal_created_at,signal_expires_at,previous_baseline_digest,original_record_id:original,source_url,match,excerpt,checks:3,checks_performed:1,next_at,mandate_until:until});
    let finish!:(r:NativeSignalBaselineReceipt)=>void;
    vi.mocked(desktop.confirmSignalBaselineNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    const {onSaved,onClose,onSaving}=panel();
    await screen.findByLabelText("选择本次新信号");
    expect(screen.queryByRole("region",{name:"推进比较基准"})).toBeNull();
    await selectRecords(true);await reviewSelected();
    expect(screen.getByText("创建一次本地跟进待办（可选）")).toBeVisible();
    expect(screen.getByRole("button",{name:"准备精确探索材料"})).toBeEnabled();
    const ack=screen.getByRole("region",{name:"推进比较基准"});
    expect(desktop.readSignalSourceHintNative).not.toHaveBeenCalled();
    fireEvent.click(within(ack).getByRole("button",{name:"查看本次待审变化"}));
    const prep=await within(ack).findByRole("button",{name:"预览推进比较基准"});
    expect(desktop.readSignalSourceHintNative).toHaveBeenCalledWith(id,7);
    fireEvent.click(prep);
    const confirm=await within(ack).findByRole("button",{name:"确认推进比较基准（仅本机）"});
    expect(desktop.previewSignalBaselineNative).toHaveBeenCalledWith(req);
    expect(desktop.confirmSignalBaselineNative).not.toHaveBeenCalled();
    fireEvent.click(confirm);
    const frozen=screen.getByRole("region",{name:"推进比较基准"});
    expect(frozen).toBe(ack);
    expect(screen.queryByText("核对结果")).toBeNull();
    expect(screen.queryByLabelText("选择本次新信号")).toBeNull();
    expect(screen.queryByRole("button",{name:"重新读取候选"})).toBeNull();
    expect(screen.queryByRole("button",{name:"预览事件选择"})).toBeNull();
    expect(screen.queryByText("创建一次本地跟进待办（可选）")).toBeNull();
    expect(screen.queryByRole("button",{name:"准备精确探索材料"})).toBeNull();
    expect(screen.queryByRole("button",{name:"查看绑定公开来源"})).toBeNull();
    expect(screen.getByRole("button",{name:"关闭核对"})).toBeDisabled();
    expect(onSaving).toHaveBeenLastCalledWith(true);
    expect(desktop.confirmSignalBaselineNative).toHaveBeenCalledWith({...req,base_digest,review_digest});
    await act(async()=>finish({mandate_id:id,signal_id:signal,change_digest:digest,base_revision:7,base_digest,review_digest,status,...(status==="applied"?{new_revision:8,view:{mandate_id:id,status:"created",state:"active",phase:"waiting",revision:8,title:"合成跟踪",record_id:original,interval_ns:900000000000,checks:3,checks_performed:1,created_at:new Date(Date.now()-3600000).toISOString(),until,next_at,tick_allowed:false,last_check:{at:check_started_at,result:"acknowledged",digest}}}:{})}));
    if(status==="applied")expect(await within(frozen).findByText(/新修订 8/)).toBeVisible();
    else expect(await within(frozen).findByRole("alert")).toHaveTextContent("不要重复确认");
    expect(within(frozen).getByRole("button",{name:"查看本次待审变化"})).toBeDisabled();
    expect(desktop.readSignalReviewChoices).toHaveBeenCalledTimes(1);
    expect(desktop.confirmSignalBaselineNative).toHaveBeenCalledTimes(1);
    expect(desktop.decideSignalNative).not.toHaveBeenCalled();expect(desktop.prepareSignalFollowupNative).not.toHaveBeenCalled();expect(desktop.previewSelectedDiscoveryNative).not.toHaveBeenCalled();
    expect(onSaved).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button",{name:"关闭核对"}));expect(onClose).toHaveBeenCalledTimes(1);
  });
  it("严格待审取材能力缺失时保留本地候选核对，不显示旧取材入口", async()=>{
    vi.mocked(desktop.nativeSignalChangeSourceAvailable).mockReturnValue(false);
    panel();await selectRecords();
    expect(screen.queryByRole("button",{name:"查看绑定公开来源"})).toBeNull();
    expect(desktop.readSignalSourceHintNative).not.toHaveBeenCalled();
    expect(desktop.readBoundSignalSourceNative).not.toHaveBeenCalled();
    expect(desktop.previewSignalChangeSourceNative).not.toHaveBeenCalled();
    expect(desktop.confirmSignalChangeSourceNative).not.toHaveBeenCalled();
    await reviewSelected();
    expect(desktop.reviewSignalNative).toHaveBeenCalledWith(q);
  });
  it("源确认前锁定父范围，成功后必须明确刷新候选而不自动选择", async () => {
    const url="https://example.org/course", check_started_at=new Date(Date.now()-60_000).toISOString(), until=expires();
    const req={mandate_id:id,revision:7,change_digest:digest,allow_public_read:true as const};
    const base_digest="sha256:"+"b".repeat(64),review_digest="sha256:"+"c".repeat(64),new_digest="sha256:"+"d".repeat(64);
    const actual={mandate_id:id,revision:7,change_digest:digest,base_digest,review_digest,url,match:"报名",excerpt:"报名 新确认摘录",observed_at:created(),check_started_at,until,status:"reviewable" as const};
    const result={mandate_id:id,revision:7,change_digest:digest,base_digest,review_digest,new_digest,observed_at:actual.observed_at,expires_at:expires(),record_id:item("z"),state:"applied" as const};
    vi.mocked(desktop.readSignalSourceHintNative).mockResolvedValue({id,revision:7,url,match:"报名",check_started_at,digest,until});
    let finish!: (v: typeof actual)=>void;
    vi.mocked(desktop.previewSignalChangeSourceNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    vi.mocked(desktop.confirmSignalChangeSourceNative).mockResolvedValueOnce(result);
    panel(); await selectRecords(); await reviewSelected();
    expect(desktop.readSignalSourceHintNative).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button",{name:"查看绑定公开来源"}));
    await screen.findByText(url);
    fireEvent.click(screen.getByRole("button",{name:"读取公开摘录（联网一次）"}));
    expect(screen.getByLabelText("选择意愿")).toBeDisabled();
    expect(screen.getByRole("button",{name:"关闭核对"})).toBeDisabled();
    expect(desktop.previewSignalChangeSourceNative).toHaveBeenCalledWith(req);
    await act(async()=>finish(actual));
    expect(desktop.confirmSignalChangeSourceNative).not.toHaveBeenCalled();
    fireEvent.click(await screen.findByRole("button",{name:"确认并保存摘录（再次读取来源）"}));
    await screen.findByText(/本次新摘录已确认保存/);
    expect(desktop.confirmSignalChangeSourceNative).toHaveBeenCalledWith({...req,base_digest,review_digest});
    expect(desktop.readBoundSignalSourceNative).not.toHaveBeenCalled();
    expect(screen.queryByText("核对结果")).toBeNull();
    expect(screen.queryByLabelText("选择意愿")).toBeNull();
    expect(desktop.readSignalReviewChoices).toHaveBeenCalledTimes(1);
    expect(desktop.decideSignalNative).not.toHaveBeenCalled();
    vi.mocked(desktop.readSignalReviewChoices).mockResolvedValueOnce({...choices(),signals:[choice(result.record_id,"新ID实际候选")]});
    fireEvent.click(screen.getByRole("button",{name:"重新读取候选"}));
    const selected=await screen.findByLabelText("选择本次新信号") as HTMLSelectElement;
    expect(selected.value).toBe("");
    expect(desktop.readSignalReviewChoices).toHaveBeenCalledTimes(2);
    expect(Array.from(selected.options).map(o=>o.value)).toContain(result.record_id);
    expect(desktop.reviewSignalNative).toHaveBeenCalledTimes(1);
    expect(desktop.decideSignalNative).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText("选择意愿"),{target:{value:intent}});
    fireEvent.change(selected,{target:{value:result.record_id}});
    expect(desktop.reviewSignalNative).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button",{name:"核对所选资料"}));
    await waitFor(()=>expect(desktop.reviewSignalNative).toHaveBeenLastCalledWith({...q,signal_id:result.record_id}));
  });
  it("过期原绑定不能公开取材，失败不清除已选本机材料或触发旧入口",async()=>{
    const url="https://example.org/course",check_started_at=new Date(Date.now()-120000).toISOString(),until=new Date(Date.now()-60000).toISOString();
    vi.mocked(desktop.readSignalSourceHintNative).mockResolvedValue({id,revision:7,url,match:"报名",check_started_at,digest,until});
    panel();await selectRecords();
    fireEvent.click(screen.getByRole("button",{name:"查看绑定公开来源"}));
    await screen.findByRole("alert");
    expect(screen.queryByRole("button",{name:"读取公开摘录（联网一次）"})).toBeNull();
    expect(desktop.previewSignalChangeSourceNative).not.toHaveBeenCalled();expect(desktop.confirmSignalChangeSourceNative).not.toHaveBeenCalled();
    expect(desktop.readBoundSignalSourceNative).not.toHaveBeenCalled();
    expect(screen.getByLabelText("选择本次新信号")).toHaveValue(signal);
    expect(desktop.readSignalReviewChoices).toHaveBeenCalledTimes(1);
    expect(desktop.decideSignalNative).not.toHaveBeenCalled();
  });
  it("失配写入回执不确认新ID，清除旧复核与决定，必须手动重新读取候选",async()=>{
    const url="https://example.org/course",check_started_at=new Date(Date.now()-60000).toISOString(),until=expires();
    const base_digest="sha256:"+"b".repeat(64),review_digest="sha256:"+"c".repeat(64);
    const observed_at=created(),req={mandate_id:id,revision:7,change_digest:digest,allow_public_read:true};
    const actual={mandate_id:id,revision:7,change_digest:digest,base_digest,review_digest,url,match:"报名",excerpt:"报名 待审新摘录",observed_at,check_started_at,until,status:"reviewable" as const};
    vi.mocked(desktop.readSignalSourceHintNative).mockResolvedValue({id,revision:7,url,match:"报名",check_started_at,digest,until});
    vi.mocked(desktop.previewSignalChangeSourceNative).mockResolvedValue(actual);
    vi.mocked(desktop.confirmSignalChangeSourceNative).mockResolvedValue({mandate_id:id,revision:8,change_digest:digest,base_digest,review_digest,new_digest:"sha256:"+"d".repeat(64),record_id:item("z"),observed_at,expires_at:expires(),state:"applied"});
    panel();await selectRecords();await reviewSelected();
    fireEvent.click(screen.getByRole("button",{name:"查看绑定公开来源"}));await screen.findByText(url);
    fireEvent.click(screen.getByRole("button",{name:"读取公开摘录（联网一次）"}));
    fireEvent.click(await screen.findByRole("button",{name:"确认并保存摘录（再次读取来源）"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("不会自动重试");
    expect(screen.queryByText(/本次新摘录已确认保存/)).toBeNull();
    expect(screen.queryByText("核对结果")).toBeNull();
    expect(screen.queryByLabelText("选择本次新信号")).toBeNull();
    expect(desktop.readSignalReviewChoices).toHaveBeenCalledTimes(1);
    expect(vi.mocked(desktop.confirmSignalChangeSourceNative).mock.calls).toEqual([[{...req,base_digest,review_digest}]]);
    expect(desktop.readBoundSignalSourceNative).not.toHaveBeenCalled();expect(desktop.decideSignalNative).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button",{name:"重新读取候选"}));
    expect(await screen.findByLabelText("选择本次新信号")).toHaveValue("");
    expect(desktop.readSignalReviewChoices).toHaveBeenCalledTimes(2);expect(desktop.confirmSignalChangeSourceNative).toHaveBeenCalledTimes(1);
  });
  it("已有候选只读返回编号，不开启二次保存、不自动刷新候选或选择事件", async()=>{
    const url="https://example.org/course",check_started_at=new Date(Date.now()-60000).toISOString(),until=expires(),record_id=item("z");
    vi.mocked(desktop.readSignalSourceHintNative).mockResolvedValue({id,revision:7,url,match:"报名",check_started_at,digest,until});
    vi.mocked(desktop.previewSignalChangeSourceNative).mockResolvedValue({mandate_id:id,revision:7,change_digest:digest,base_digest:"sha256:"+"b".repeat(64),url,match:"报名",excerpt:"报名 已有候选",check_started_at,until,status:"existing",created_at:created(),record_id,expires_at:expires()});
    panel();await screen.findByLabelText("选择本次新信号");
    fireEvent.click(screen.getByRole("button",{name:"查看绑定公开来源"}));
    await screen.findByText(url);
    fireEvent.click(screen.getByRole("button",{name:"读取公开摘录（联网一次）"}));
    await screen.findByText(new RegExp(record_id));
    expect(screen.queryByRole("button",{name:"确认并保存摘录（再次读取来源）"})).toBeNull();
    expect(desktop.confirmSignalChangeSourceNative).not.toHaveBeenCalled();
    expect(desktop.readBoundSignalSourceNative).not.toHaveBeenCalled();
    expect(desktop.readSignalReviewChoices).toHaveBeenCalledTimes(1);
    expect(screen.getByLabelText("选择本次新信号")).toHaveValue("");
    expect(desktop.reviewSignalNative).not.toHaveBeenCalled();
    expect(desktop.decideSignalNative).not.toHaveBeenCalled();
  });

  it("只有有效继续核对决定加明确约束才开放精确探索；展开不自动读取，也不销毁已有跟进面板", async () => {
    vi.mocked(desktop.signalDecisionStatusNative).mockResolvedValue({state:"active",version:3,choice:"follow_up",until:expires()});
    panel(); await selectRecords(); await reviewSelected();
    expect(screen.queryByRole("button",{name:"准备精确探索材料"})).toBeNull();
    fireEvent.change(screen.getByLabelText("选择约束（可选）"),{target:{value:constraint}});
    await reviewSelected();
    const open=await screen.findByRole("button",{name:"准备精确探索材料"});
    const followup=screen.getByLabelText("明确待办内容");
    fireEvent.change(followup,{target:{value:"保留原待办草稿"}});
    expect(desktop.readSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();
    expect(desktop.previewSelectedDiscoveryNative).not.toHaveBeenCalled();
    fireEvent.click(open);
    expect(screen.getByRole("button",{name:"关闭探索材料预览"})).toBeVisible();
    expect(screen.getByRole("button",{name:"查看绑定公开来源"})).toBeDisabled();
    expect(followup).toBeDisabled();expect(followup).toHaveValue("保留原待办草稿");
    expect(desktop.readSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button",{name:"关闭探索材料预览"}));
    expect(followup).toBeEnabled();expect(followup).toHaveValue("保留原待办草稿");
    fireEvent.click(screen.getByRole("button",{name:"准备精确探索材料"}));
    fireEvent.change(screen.getByLabelText("事件选择"),{target:{value:"defer"}});
    expect(screen.queryByRole("button",{name:"关闭探索材料预览"})).toBeNull();
    expect(screen.queryByRole("button",{name:"准备精确探索材料"})).toBeNull();
    expect(desktop.readSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();
    expect(desktop.decideSignalNative).not.toHaveBeenCalled();
    expect(desktop.prepareSignalFollowupNative).not.toHaveBeenCalled();
  });
  it("手动精确五材料离线预览，外部工作区 A→B→A 使迟到响应作废并保留原核对", async () => {
    const selected={...q,constraint_id:constraint};
    const reviewed=evidence(selected);
    const currentDecision={state:"active",version:3,choice:"follow_up" as const,until:expires()};
    vi.mocked(desktop.reviewSignalNative).mockResolvedValue(reviewed);
    vi.mocked(desktop.signalDecisionStatusNative).mockResolvedValue(currentDecision);
    const caseID=item("g"), counterID=item("h"), tuple={...selected,decision_version:3};
    const candidate:DiscoveryEvidenceChoices={...tuple,until:new Date(Date.now()+20*60_000).toISOString(),cases:[choice(caseID,"合成参考案例")],counterexamples:[choice(counterID,"合成反例")]};
    vi.mocked(desktop.readSelectedDiscoveryChoicesNative).mockResolvedValue(candidate);
    const onSaved=vi.fn(), onClose=vi.fn(), onSaving=vi.fn();
    const props={id,revision:7,title:"课程信息",onSaved,onClose,onSaving};
    const {rerender,container}=render(<SignalReviewPanel {...props} workspaceContext="scope-A"/>);
    await selectRecords(true);await reviewSelected();
    fireEvent.click(await screen.findByRole("button",{name:"准备精确探索材料"}));
    const read=screen.getByRole("button",{name:"读取探索候选"});
    expect(desktop.readSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();
    fireEvent.click(read);
    const chooseCase=await screen.findByLabelText("选择参考案例"), chooseCounter=screen.getByLabelText("选择反例"), trial=screen.getByLabelText("探索试验名");
    expect(chooseCase).toHaveValue("");expect(chooseCounter).toHaveValue("");expect(trial).toHaveValue("");
    expect(desktop.readSelectedDiscoveryChoicesNative).toHaveBeenCalledTimes(1);expect(desktop.readSelectedDiscoveryChoicesNative).toHaveBeenCalledWith(tuple);
    fireEvent.change(chooseCase,{target:{value:caseID}});fireEvent.change(chooseCounter,{target:{value:counterID}});fireEvent.change(trial,{target:{value:"trial_exact"}});
    const material=(r:{id:string;text:string;created_at:string;source?:string},kind:string)=>({id:r.id,kind,text:r.text,source:r.source,recorded_at:r.created_at});
    const preview:DiscoveryOfflinePreview={id:"study_"+"1".repeat(64),mandate_id:id,revision:7,decision_version:3,input_digest:"sha256:"+"1".repeat(64),review_digest:"sha256:"+"2".repeat(64),input:{trial:"trial_exact",evidence:[material(reviewed.intent,"intent"),material(reviewed.constraint!,"constraint"),material(candidate.cases[0],"case"),material(reviewed.signal,"signal"),material(candidate.counterexamples[0],"counterexample")]}};
    let finish!:(v:DiscoveryOfflinePreview)=>void;
    vi.mocked(desktop.previewSelectedDiscoveryNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;})).mockResolvedValueOnce(preview);
    const expected={...tuple,trial:"trial_exact",case_id:caseID,counterexample_id:counterID};
    fireEvent.click(screen.getByRole("button",{name:"预览完整探索材料"}));
    expect(desktop.previewSelectedDiscoveryNative).toHaveBeenCalledWith(expected);
    rerender(<SignalReviewPanel {...props} workspaceContext="scope-B"/>);
    rerender(<SignalReviewPanel {...props} workspaceContext="scope-A"/>);
    await act(async()=>finish(preview));
    expect(screen.queryByText("本机完整探索材料")).toBeNull();
    expect(screen.queryByLabelText("选择参考案例")).toBeNull();
    expect(screen.getByText("核对结果")).toBeVisible();
    expect(screen.getByRole("button",{name:"查看绑定公开来源"})).toBeEnabled();
    fireEvent.click(screen.getByRole("button",{name:"准备精确探索材料"}));
    fireEvent.click(screen.getByRole("button",{name:"读取探索候选"}));
    const nextCase=await screen.findByLabelText("选择参考案例");expect(nextCase).toHaveValue("");
    fireEvent.change(nextCase,{target:{value:caseID}});fireEvent.change(screen.getByLabelText("选择反例"),{target:{value:counterID}});fireEvent.change(screen.getByLabelText("探索试验名"),{target:{value:"trial_exact"}});
    fireEvent.click(screen.getByRole("button",{name:"预览完整探索材料"}));
    expect(await screen.findByText("本机完整探索材料")).toBeVisible();
    expect(screen.getByText(preview.input_digest)).toBeVisible();expect(screen.getByText(preview.review_digest)).toBeVisible();
    expect(container.querySelector("script")).toBeNull();expect(container.querySelector("a[href]")).toBeNull();
    expect(desktop.readSelectedDiscoveryChoicesNative).toHaveBeenCalledTimes(2);expect(desktop.previewSelectedDiscoveryNative).toHaveBeenCalledTimes(2);
    expect(desktop.previewSelectedDiscoveryNative).toHaveBeenLastCalledWith(expected);
    expect(desktop.readBoundSignalSourceNative).not.toHaveBeenCalled();expect(desktop.decideSignalNative).not.toHaveBeenCalled();expect(desktop.prepareSignalFollowupNative).not.toHaveBeenCalled();
    expect(onSaving).not.toHaveBeenCalled();expect(onSaved).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText("选择本次新信号"),{target:{value:""}});
    expect(screen.queryByText("本机完整探索材料")).toBeNull();
  });
  it("打开只读探索不会丢弃未知待办原回执，关闭后只可冷读原编号", async () => {
    vi.mocked(desktop.signalDecisionStatusNative).mockResolvedValue({state:"active",version:3,choice:"follow_up",until:expires()});
    const receiptID="followup_"+"3".repeat(64);
    vi.mocked(desktop.prepareSignalFollowupNative).mockImplementationOnce(async r=>({id:receiptID,digest,state:"preview",decision_version:r.decision_version,due:r.due,text:r.text}))
      .mockRejectedValueOnce(new Error("unknown"));
    panel(); await selectRecords(true); await reviewSelected();
    fireEvent.change(screen.getByLabelText("明确待办内容"),{target:{value:"原待办"}});
    fireEvent.change(screen.getByLabelText("待办截止时间（本机时区）"),{target:{value:localFuture()}});
    fireEvent.click(screen.getByRole("button",{name:"预览跟进待办"}));
    fireEvent.click(await screen.findByRole("button",{name:"确认创建跟进待办"}));
    const original=await screen.findByText(receiptID);
    const lookup=screen.getByRole("button",{name:"查询原回执"});
    fireEvent.click(await screen.findByRole("button",{name:"准备精确探索材料"}));
    expect(original).toBeVisible();expect(lookup).toBeDisabled();
    expect(screen.queryByRole("button",{name:"确认创建跟进待办"})).toBeNull();
    fireEvent.click(screen.getByRole("button",{name:"关闭探索材料预览"}));
    expect(original).toBeVisible();expect(lookup).toBeEnabled();
    expect(desktop.prepareSignalFollowupNative).toHaveBeenCalledTimes(2);
    expect(desktop.readSignalFollowupStatusNative).not.toHaveBeenCalled();
    expect(desktop.readSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();
  });
  it("有效期终止自动关闭当前只读子范围，不自动读取或再执行", async () => {
    const deadline=new Date(Date.now()+15_000).toISOString();
    vi.mocked(desktop.signalDecisionStatusNative).mockResolvedValue({state:"active",version:3,choice:"follow_up",until:deadline});
    panel(); await selectRecords(true); await reviewSelected();
    const open=await screen.findByRole("button",{name:"准备精确探索材料"});
    vi.useFakeTimers();
    try {
      fireEvent.click(open);
      expect(screen.getByRole("button",{name:"关闭探索材料预览"})).toBeVisible();
      act(()=>{vi.advanceTimersByTime(16_000);});
      expect(screen.queryByRole("button",{name:"关闭探索材料预览"})).toBeNull();
      expect(screen.queryByRole("button",{name:"准备精确探索材料"})).toBeNull();
      expect(desktop.readSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();
      expect(desktop.previewSelectedDiscoveryNative).not.toHaveBeenCalled();
    } finally {vi.useRealTimers();}
  });
  it("非有效继续核对决定、无明确约束和到期选择均不开放探索", async () => {
    vi.mocked(desktop.signalDecisionStatusNative).mockResolvedValueOnce({state:"active",version:3,choice:"defer",until:expires()})
      .mockResolvedValueOnce({state:"active",version:3,choice:"follow_up",until:new Date(Date.now()-1000).toISOString()});
    panel(); await selectRecords(true); await reviewSelected();
    expect(screen.queryByRole("button",{name:"准备精确探索材料"})).toBeNull();
    await reviewSelected();
    expect(screen.queryByRole("button",{name:"准备精确探索材料"})).toBeNull();
    expect(desktop.readSelectedDiscoveryChoicesNative).not.toHaveBeenCalled();
  });
  it("follow_up 确认后保留核对面板并只提供显式跟进入口", async () => {
    const {onSaved} = panel(); await selectRecords(); await reviewSelected();
    expect(screen.queryByText("创建一次本地跟进待办（可选）")).toBeNull();
    fireEvent.change(screen.getByLabelText("事件选择"),{target:{value:"follow_up"}});
    fireEvent.change(screen.getByLabelText("选择截止时间（本机时区）"),{target:{value:localFuture()}});
    fireEvent.click(screen.getByRole("button",{name:"预览事件选择"}));
    fireEvent.click(await screen.findByRole("button",{name:"确认保存事件选择"}));
    expect(await screen.findByText("创建一次本地跟进待办（可选）")).toBeVisible();
    expect(onSaved).toHaveBeenCalledWith(1,true);
    expect(screen.getByText("核对结果")).toBeVisible();
    expect(desktop.prepareSignalFollowupNative).not.toHaveBeenCalled();
    expect(desktop.readSignalFollowupStatusNative).not.toHaveBeenCalled();
    expect(screen.getByRole("button",{name:"预览跟进待办"})).toBeDisabled();
    fireEvent.change(screen.getByLabelText("选择意愿"),{target:{value:other}});
    expect(screen.queryByText("创建一次本地跟进待办（可选）")).toBeNull();
  });
});
