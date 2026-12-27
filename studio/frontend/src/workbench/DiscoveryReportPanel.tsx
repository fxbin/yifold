/** 原生用户明确打开一份探索报告；历史可读不等于当前有效或授权执行。 */
import { useEffect, useMemo, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { DiscoveryReviewView, DiscoveryAdoptionView, ExperimentOutcomeNativeView } from "../desktop/types";
import DiscoveryChoicePanel from "./DiscoveryChoicePanel";
import DiscoveryAdoptionPanel from "./DiscoveryAdoptionPanel";
import ExperimentOutcomePanel from "./ExperimentOutcomePanel";

const studyID = /^study_[0-9a-f]{64}$/;
const taskID = /^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const recordID = /^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const digest = /^sha256:[0-9a-f]{64}$/;
const fullPhases = new Set(["awaiting_choice", "dismissed", "adopting", "adopted"]);
const unfinishedPhases = new Set(["proposal_started", "proposal_complete", "proposal_stopped", "challenge_started", "challenge_complete", "challenge_stopped"]);
const phaseLabels: Record<string, string> = {
  awaiting_choice: "待人工选择", dismissed: "已搁置", adopting: "立项回执待核对", adopted: "曾记录立项",
  proposal_started: "提案阶段已开始", proposal_complete: "提案阶段已完成", proposal_stopped: "提案阶段已停止",
  challenge_started: "审查阶段已开始", challenge_complete: "审查阶段已完成", challenge_stopped: "审查阶段已停止",
};
const reasons: Record<string, string> = {irrelevant: "与目标无关", not_now: "暂不考虑", mistaken: "判断有误"};
const eligibilityLabels = {current: "当前资料仍匹配", stale: "当前资料已变化或无法核对", historical: "仅历史记录", incomplete: "报告尚未完整"};
const kinds: Record<string, string> = {intent: "用户意愿", constraint: "用户约束", case: "案例", signal: "信号", counterexample: "反例"};
const own = (o: object, key: string) => Object.prototype.hasOwnProperty.call(o, key);

/** 窄DTO由App验证历史，前端仍拒绝错身份、错阶段、错引用和矛盾的操作门。 */
function validReport(v: DiscoveryReviewView, id: string) {
  if (v.id !== id || !studyID.test(v.id) || !Number.isSafeInteger(v.choice_revision) || v.choice_revision < 0 ||
      typeof v.can_dismiss !== "boolean" || typeof v.can_reopen !== "boolean" || !own(eligibilityLabels, v.eligibility)) return false;
  const complete = fullPhases.has(v.phase);
  if (!complete) {
    return unfinishedPhases.has(v.phase) && v.choice_revision === 0 && !v.choice_reason && !v.report_digest && !v.can_dismiss && !v.can_reopen &&
      v.eligibility === "incomplete" && !v.input?.evidence?.length && !v.options?.length && !v.reviews?.length;
  }
  if (!digest.test(v.report_digest ?? "") || (v.phase === "dismissed" ? v.choice_revision % 2 !== 1 || !v.choice_reason || !own(reasons, v.choice_reason) : v.choice_revision % 2 !== 0 || !!v.choice_reason)) return false;
  if ((v.phase === "awaiting_choice" || v.phase === "dismissed") ? v.eligibility !== "current" && v.eligibility !== "stale" : v.eligibility !== "historical") return false;
  if (v.can_dismiss && v.phase !== "awaiting_choice" || v.can_reopen && (v.phase !== "dismissed" || v.eligibility !== "current") || v.can_dismiss && v.can_reopen) return false;
  if (!v.input || !/^[a-zA-Z0-9_-]{1,48}$/.test(v.input.trial) || !Array.isArray(v.input.evidence) || v.input.evidence.length !== 5 ||
      !Array.isArray(v.options) || v.options.length !== 2 || !Array.isArray(v.reviews) || v.reviews.length !== 2) return false;
  const refs = new Map<string, string>();
  const seenKinds = new Set<string>();
  for (const item of v.input.evidence) {
    if (!item || !recordID.test(item.id) || refs.has(item.id) || !own(kinds, item.kind) || seenKinds.has(item.kind) || typeof item.text !== "string" || !item.text.trim() ||
        !Number.isFinite(Date.parse(item.recorded_at)) || item.source !== undefined && typeof item.source !== "string") return false;
    refs.set(item.id, item.kind); seenKinds.add(item.kind);
  }
  return v.options.every((option, i) => {
    const review = v.reviews![i];
    return !!option && !!review && [option.title, option.customer, option.claim, option.experiment, option.success, option.stop, review.title, review.objection, review.gap].every(s => typeof s === "string" && !!s.trim()) &&
      option.title === review.title && (review.verdict === "test" || review.verdict === "hold") && refs.get(option.case_id) === "case" &&
      refs.get(option.signal_id) === "signal" && refs.get(review.counterexample_id) === "counterexample";
  });
}

type Props = {initialID?: string; workspace?: string; workspaceReady?: boolean; onClose: () => void; onSaving: (value: boolean) => boolean | void; onChanged: (view: DiscoveryReviewView) => void; onAdoptionChanged?: (receipt: DiscoveryAdoptionView) => void; onOutcomeChanged?: (view: ExperimentOutcomeNativeView) => void};
export default function DiscoveryReportPanel({initialID, workspace = "", workspaceReady = false, onClose, onSaving, onChanged, onAdoptionChanged, onOutcomeChanged}: Props) {
  const heading = useRef<HTMLHeadingElement>(null);
  const generation = useRef(0);
  const mounted = useRef(true);
  const initialRead = useRef<{id: string; result: Promise<DiscoveryReviewView>}>();
  const writing = useRef<symbol>();
  const currentWorkspace = useRef(workspace);
  currentWorkspace.current = workspace;
  const [draftID, setDraftID] = useState(initialID ?? "");
  const [report, setReport] = useState<DiscoveryReviewView>();
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [reportNeedsRefresh, setReportNeedsRefresh] = useState(false);
  const choiceOwner = useMemo(() => Symbol("choice"), [report?.id]);
  const adoptionOwner = useMemo(() => Symbol("adoption"), [report?.id, workspace, workspaceReady]);
  const outcomeOwner = useMemo(() => Symbol("outcome"), [report?.id, workspace, workspaceReady, report?.phase]);
  // 字符串相等不能证明当前仍是原操作的工作区（A→B→A）；记录本次活跃 owner 世代。
  const activeOwners = useRef({choiceOwner, adoptionOwner, outcomeOwner});
  activeOwners.current = {choiceOwner, adoptionOwner, outcomeOwner};
  const read = async (id: string, fromEntry = false) => {
    if (writing.current || !studyID.test(id)) return;
    const token = ++generation.current;
    setError(""); setReport(undefined); setReportNeedsRefresh(false); setLoading(true);
    try {
      // StrictMode 会在开发模式重放挂载 effect；复用这次显式入口的同一只读请求。
      if (fromEntry && initialRead.current?.id !== id) initialRead.current = {id, result: desktop.readDiscoveryReportNative(id)};
      const value = await (fromEntry ? initialRead.current!.result : desktop.readDiscoveryReportNative(id));
      if (token !== generation.current) return;
      if (!validReport(value, id)) throw new Error("unverified report");
      setReport(value);
    } catch { if (token === generation.current) setError("报告目前无法核对。请核对编号或稍后重新读取，不会自动重新探索。"); }
    finally { if (token === generation.current) setLoading(false); }
  };
  useEffect(() => {
    mounted.current = true;
    heading.current?.focus();
    if (initialID && studyID.test(initialID)) void read(initialID, true);
    return () => { mounted.current = false; ++generation.current; if (writing.current) { writing.current = undefined; onSaving(false); } };
  }, [initialID]);
  const edit = (value: string) => {
    if (writing.current) return;
    ++generation.current; setDraftID(value); setReport(undefined); setReportNeedsRefresh(false); setError(""); setLoading(false);
  };
  // 先同步获得独占所有权，再让子组件发起请求；不能只依赖下一帧 disabled。
  const saveLock = (owner: symbol, value: boolean) => {
    if (value) {
      if (!mounted.current || !Object.values(activeOwners.current).includes(owner) || writing.current || onSaving(true) === false) return false;
      writing.current = owner; setSaving(true); return true;
    }
    if (writing.current !== owner) return false;
    writing.current = undefined; setSaving(false); onSaving(false); return true;
  };
  const acceptedChange = (value: DiscoveryReviewView, owner: symbol) => {
    if (!mounted.current || activeOwners.current.choiceOwner !== owner || writing.current !== owner) return;
    if (!report || !validReport(value, report.id) || value.choice_revision < report.choice_revision) {
      setError("最新报告状态无法核对，请重新读取原报告；不会自动重派选择。"); setReport(undefined); return;
    }
    setReport(value); setError(""); onChanged(value);
  };
  const acceptedAdoption = async (receipt: DiscoveryAdoptionView, owner: symbol) => {
    // 子面板已验收原请求与规范化工作区摘要，父级只约束原所选项目和报告身份。
    // 合法的别名路径不一定与回执的规范化工作区字符串一致；不猜测新的历史阶段。
    if (!report || activeOwners.current.adoptionOwner !== owner || writing.current !== owner || currentWorkspace.current !== workspace || receipt.id !== report.id || !receipt.workspace ||
        !digest.test(receipt.report_digest) || !digest.test(receipt.workspace_hash) || !Number.isSafeInteger(receipt.choice_revision) || receipt.choice_revision < report.choice_revision ||
        !["not_applied", "pending", "created", "changed"].includes(receipt.state)) return;
    const id = report.id, token = ++generation.current;
    setReportNeedsRefresh(true); setLoading(true); setError(""); onAdoptionChanged?.(receipt);
    try {
      const value = await desktop.readDiscoveryReportNative(id);
      if (token !== generation.current || activeOwners.current.adoptionOwner !== owner || currentWorkspace.current !== workspace) return;
      if (!validReport(value, id) || value.choice_revision < report.choice_revision) throw new Error("unverified report after adoption");
      setReport(value); setReportNeedsRefresh(false);
    } catch { if (token === generation.current) setError("原立项回执仍可核对，但报告当前阶段无法重新确认；请手工读取原报告。"); }
    finally { if (token === generation.current) setLoading(false); }
  };
  const acceptedOutcome = (view: ExperimentOutcomeNativeView, owner: symbol) => {
    // 子级核验任务与规范工作区、冻结预览。父级不以别名字符串代替规范路径，也不根据正文推断验收。
    if (!report || report.phase !== "adopted" || reportNeedsRefresh || activeOwners.current.outcomeOwner !== owner || writing.current !== owner ||
        currentWorkspace.current !== workspace || view.study_id !== report.id || view.report_digest !== report.report_digest ||
        !view.workspace || !digest.test(view.workspace_hash) || !taskID.test(view.task_id) || !Number.isSafeInteger(view.task_revision) || view.task_revision <= 0 ||
        (view.pick !== 1 && view.pick !== 2) || report.reviews?.[view.pick - 1]?.verdict !== "test" || !["active", "paused", "cancelled", "completed"].includes(view.task_state) ||
        view.report_authority !== "user_reported_unverified" || !["reported", "no_current_report"].includes(view.report_state) ||
        (view.report_state === "reported" ? !view.report || !recordID.test(view.report.id) : !!view.report) ||
        (view.saved_record_id !== undefined && (view.report_state !== "reported" || view.saved_record_id !== view.report?.id))) return;
    onOutcomeChanged?.(view);
  };
  const complete = !!report && fullPhases.has(report.phase);
  const verifiedWorkspace = workspaceReady && !!workspace && workspace.trim() !== "";
  return <section className="ah-signal-panel ah-discovery-panel" aria-labelledby="ah-discovery-report-heading">
    <header><h2 ref={heading} tabIndex={-1} id="ah-discovery-report-heading">查看探索报告</h2><button type="button" disabled={saving} onClick={() => {if (!writing.current) onClose();}}>关闭报告</button></header>
    <p className="ah-empty">按明确编号冷读本机历史；不扫描报告、不重新探索，也不调用模型。</p>
    <label className="ah-signal-field">精确报告编号（study_id）<input type="text" autoComplete="off" spellCheck={false} placeholder="study_ 加64位小写十六进制" value={draftID} onChange={e => edit(e.target.value)} disabled={saving}/></label>
    {draftID && !studyID.test(draftID) && <p className="ah-empty">请输入完整的 study_ 编号，不含空格或路径。</p>}
    <button type="button" onClick={() => void read(draftID)} disabled={!studyID.test(draftID) || saving || loading}>查看此报告</button>
    {loading && <p role="status">正在核对本机报告…</p>}
    {error && <p role="alert">{error}</p>}
    {report && <div className="ah-signal-evidence">
      <h3>报告历史状态</h3>
      <p>{phaseLabels[report.phase]} · 选择修订 {report.choice_revision}{report.choice_reason ? ` · 原因：${reasons[report.choice_reason]}` : ""}</p>
      <h3>现在的资格</h3>
      {reportNeedsRefresh ? <p>当前资格尚待重新核对。以下显示此前报告快照，不能据此继续操作。</p> : <p>{eligibilityLabels[report.eligibility]}。历史事实可以冷读，不表示今时条件仍有效或已获执行授权。</p>}
      {!complete && <p>当前只有已持久化的阶段状态，没有完整的提案和独立审查，不能据此选择或执行。</p>}
      {complete && <>
        <details><summary>当时冻结的五类资料（历史记录）</summary>
          <p className="ah-empty">这些是当时提供的资料，记录时间不等于外部事件发生时间，未经独立核实。</p>
          <dl>{report.input.evidence!.map(item => <div key={item.id}><dt>{kinds[item.kind]}</dt><dd>{item.text}<small>{item.source ? `来源：${item.source} · ` : ""}记录于 {item.recorded_at}</small></dd></div>)}</dl>
        </details>
        <p className="ah-empty">试验名称：{report.input.trial}。以下独立审查结论是历史建议，不代表当前可立项。</p>
        {report.options!.map((option,i) => {
          const review = report.reviews![i];
          return <article key={i} className="ah-discovery-option">
            <h3>方案 {i+1} · {option.title}</h3>
            <p className="ah-empty">历史审查：{review.verdict === "test" ? "建议人工小试" : "待补证"}</p>
            <dl><dt>目标顾客</dt><dd>{option.customer}</dd><dt>需求假设</dt><dd>{option.claim}</dd><dt>低成本试验</dt><dd>{option.experiment}</dd>
              <dt>成功标准</dt><dd>{option.success}</dd><dt>停止条件</dt><dd>{option.stop}</dd><dt>独立反驳</dt><dd>{review.objection}</dd><dt>证据缺口</dt><dd>{review.gap}</dd></dl>
          </article>;
        })}
        <DiscoveryChoicePanel report={report} disabled={loading || saving || reportNeedsRefresh} onSaving={value => saveLock(choiceOwner, value)} onChanged={value => acceptedChange(value, choiceOwner)}/>
        {verifiedWorkspace ? <DiscoveryAdoptionPanel key={`${workspace}:${report.id}`} report={report} workspace={workspace}
          disabled={loading || saving || reportNeedsRefresh} onSaving={value => saveLock(adoptionOwner, value)} onChanged={receipt => void acceptedAdoption(receipt, adoptionOwner)}/>
          : <p className="ah-empty">立项或查询原工作区回执前，请先选择并核实当前项目；历史报告仍可查看。</p>}
        {report.phase === "adopted" && verifiedWorkspace && <ExperimentOutcomePanel key={`outcome:${workspace}:${report.id}`} report={report} workspace={workspace}
          disabled={loading || saving || reportNeedsRefresh} onSaving={value => saveLock(outcomeOwner, value)} onChanged={view => acceptedOutcome(view, outcomeOwner)}/>}
      </>}
    </div>}
  </section>;
}
