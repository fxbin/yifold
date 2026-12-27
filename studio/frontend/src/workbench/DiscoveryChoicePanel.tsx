/** 原生完整探索报告的事件搁置/重开；本地预览，显式确认，未知后只冷读原报告。 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { DiscoveryReviewView, NativeDiscoveryChoiceRequest } from "../desktop/types";

type Props = {report: DiscoveryReviewView; disabled?: boolean; onSaving: (value: boolean) => void | boolean; onChanged: (report: DiscoveryReviewView) => void};
type Reason = NonNullable<NativeDiscoveryChoiceRequest["reason"]>;
type Frozen = {scope: string; request: NativeDiscoveryChoiceRequest; originalPhase: string; originalReason: string; evidence: string};
type Operation = "idle" | "save" | "read";
const studyID = /^study_[0-9a-f]{64}$/;
const digest = /^sha256:[0-9a-f]{64}$/;
const recordID = /^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const labels: Record<Reason, string> = {irrelevant: "与当前目标无关", not_now: "目前暂不考虑", mistaken: "认为这份探索有误"};
const phaseLabels: Record<string, string> = {awaiting_choice: "待选择", dismissed: "已搁置", adopting: "立项待核对", adopted: "已立项"};
const nonempty = (v: unknown) => typeof v === "string" && v.trim() !== "";
const validReason = (v: unknown): v is Reason => typeof v === "string" && Object.prototype.hasOwnProperty.call(labels, v);

// 父面板已验证完整报告，子选择入口仍失败关闭；搁置可适用于 stale，重开则须后端明确 current。
function complete(r: DiscoveryReviewView) {
  if (!studyID.test(r.id) || !r.report_digest || !digest.test(r.report_digest) || !Number.isSafeInteger(r.choice_revision) || r.choice_revision < 0 ||
      !Object.prototype.hasOwnProperty.call(phaseLabels, r.phase) || !["current", "stale", "historical"].includes(r.eligibility) ||
      typeof r.can_dismiss !== "boolean" || typeof r.can_reopen !== "boolean") return false;
  if (r.phase === "dismissed" ? r.choice_revision % 2 !== 1 || !validReason(r.choice_reason) : r.choice_revision % 2 !== 0 || !!r.choice_reason) return false;
  const selectable = r.phase === "awaiting_choice" || r.phase === "dismissed";
  if (selectable ? r.eligibility !== "current" && r.eligibility !== "stale" : r.eligibility !== "historical") return false;
  if (r.can_dismiss && (r.phase !== "awaiting_choice" || r.can_reopen) || r.can_reopen && (r.phase !== "dismissed" || r.eligibility !== "current")) return false;
  if (!r.input || !/^[a-zA-Z0-9_-]{1,48}$/.test(r.input.trial) || !Array.isArray(r.input.evidence) || r.input.evidence.length !== 5 ||
      !Array.isArray(r.options) || r.options.length !== 2 || !Array.isArray(r.reviews) || r.reviews.length !== 2) return false;
  const ids = new Map<string, string>();
  const kinds = new Set(["intent", "constraint", "case", "signal", "counterexample"]);
  for (const e of r.input.evidence) {
    if (!e || !kinds.has(e.kind) || ids.has(e.kind) || [...ids.values()].includes(e.id) || !recordID.test(e.id) || !nonempty(e.text) || !Number.isFinite(Date.parse(e.recorded_at))) return false;
    ids.set(e.kind, e.id);
  }
  return r.options.every((o, i) => {
    const v = r.reviews![i];
    return o && v && [o.title, o.customer, o.claim, o.experiment, o.success, o.stop, v.title, v.objection, v.gap].every(nonempty) &&
      o.case_id === ids.get("case") && o.signal_id === ids.get("signal") && v.title === o.title && v.counterexample_id === ids.get("counterexample") &&
      (v.verdict === "test" || v.verdict === "hold");
  });
}
function scopeOf(r: DiscoveryReviewView) {
  return JSON.stringify([r.id, r.phase, r.choice_revision, r.report_digest, r.choice_reason || "", r.eligibility, r.can_dismiss, r.can_reopen]);
}
function canChoose(r: DiscoveryReviewView) {
  if (!complete(r) || r.choice_revision >= Number.MAX_SAFE_INTEGER) return undefined;
  if (r.phase === "awaiting_choice" && r.can_dismiss) return "dismiss" as const;
  if (r.phase === "dismissed" && r.can_reopen) return "reopen" as const;
  return undefined;
}
// 选择修订会改变报告确认摘要，但不会改变冻结的资料、提案或反驳。
function evidenceOf(r: DiscoveryReviewView) {
  return JSON.stringify([r.input.trial,
    r.input.evidence?.map(e => [e.id, e.kind, e.text, e.source || "", e.recorded_at]),
    r.options?.map(o => [o.title, o.customer, o.claim, o.experiment, o.success, o.stop, o.case_id, o.signal_id]),
    r.reviews?.map(v => [v.title, v.verdict, v.objection, v.gap, v.counterexample_id])]);
}
function matchesTransition(r: DiscoveryReviewView, f: Frozen) {
  return complete(r) && r.id === f.request.id && r.report_digest !== f.request.confirm && r.choice_revision === f.request.expected_revision + 1 && evidenceOf(r) === f.evidence &&
    (f.request.action === "dismiss" ? r.phase === "dismissed" && r.choice_reason === f.request.reason : r.phase === "awaiting_choice" && !r.choice_reason);
}

export default function DiscoveryChoicePanel({report, disabled = false, onSaving, onChanged}: Props) {
  const scope = scopeOf(report);
  const previousID = useRef(report.id);
  const generation = useRef(0);
  const busy = useRef<Operation>("idle");
  const mounted = useRef(true);
  const [reason, setReason] = useState<Reason | "">("");
  const [operation, setOperation] = useState<Operation>("idle");
  const [preview, setPreview] = useState<Frozen>();
  const [attempt, setAttempt] = useState<Frozen>();
  const [awaitingParent, setAwaitingParent] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const attemptRef = useRef<Frozen>();
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; ++generation.current; }; }, []);
  useEffect(() => {
    ++generation.current; setReason(""); setPreview(undefined);
    if (previousID.current !== report.id) {
      previousID.current = report.id; attemptRef.current = undefined; setAttempt(undefined); setAwaitingParent(""); setError(""); setNotice("");
    } else if (attemptRef.current) {
      // 即使父级刷新后同报告的状态已变化，也不能将旧写入当成已知成功。
      setError("此报告状态已变化；请手动核对原报告，不会自动重试。");
    }
  }, [scope]);
  useEffect(() => {
    if (awaitingParent === scope) setAwaitingParent("");
  }, [awaitingParent, scope]);

  const action = canChoose(report);
  const currentPreview = preview?.scope === scope ? preview : undefined;
  const unresolved = attempt?.request.id === report.id ? attempt : undefined;
  const pendingParent = !!awaitingParent && awaitingParent !== scope;
  const locked = disabled || !!unresolved || pendingParent || operation !== "idle";
  const changeReason = (v: string) => {
    if (locked || busy.current !== "idle") return;
    setReason(validReason(v) ? v : ""); setPreview(undefined); setError(""); setNotice("");
  };
  const prepare = () => {
    if (locked || busy.current !== "idle" || !action || action === "dismiss" && !validReason(reason) || !report.report_digest) return;
    const request: NativeDiscoveryChoiceRequest = {id: report.id, expected_revision: report.choice_revision, confirm: report.report_digest, action,
      ...(action === "dismiss" && validReason(reason) ? {reason} : {})};
    setError(""); setNotice(""); setPreview({scope, request, originalPhase: report.phase, originalReason: report.choice_reason || "", evidence: evidenceOf(report)});
  };
  const finish = (result: DiscoveryReviewView, message: string) => {
    attemptRef.current = undefined; setAttempt(undefined); setPreview(undefined); setAwaitingParent(scopeOf(result)); setError(""); setReason(""); setNotice(message);
    onChanged(result);
  };
  const confirm = async () => {
    const f = currentPreview;
    if (!f || locked || busy.current !== "idle" || canChoose(report) !== f.request.action) return;
    if (onSaving(true) === false) return;
    busy.current = "save"; const token = ++generation.current;
    attemptRef.current = f; setAttempt(f); setPreview(undefined); setOperation("save"); setError(""); setNotice("");
    try {
      const result = await desktop.chooseDiscoveryNative(f.request);
      if (token !== generation.current) return;
      if (!matchesTransition(result, f)) throw new Error("unverified discovery choice");
      finish(result, `已${f.request.action === "dismiss" ? "搁置" : "重开"}原报告 · 选择修订 ${result.choice_revision}。未执行任务。`);
    } catch {
      if (token === generation.current) setError("写入结果尚不明确，请重新核对原报告。不会自动重试。");
    } finally {
      busy.current = "idle"; onSaving(false);
      if (mounted.current) setOperation("idle");
    }
  };
  const reconcile = async () => {
    const f = unresolved;
    if (!f || disabled || busy.current !== "idle") return;
    if (onSaving(true) === false) return;
    busy.current = "read"; const token = ++generation.current;
    setOperation("read"); setError(""); setNotice("");
    try {
      const result = await desktop.readDiscoveryReportNative(f.request.id);
      if (token !== generation.current) return;
      if (!complete(result) || result.id !== f.request.id || evidenceOf(result) !== f.evidence ||
          result.choice_revision < f.request.expected_revision || result.choice_revision < report.choice_revision ||
          (result.choice_revision === f.request.expected_revision ? result.report_digest !== f.request.confirm : result.report_digest === f.request.confirm) ||
          (result.choice_revision === report.choice_revision ? result.report_digest !== report.report_digest : result.report_digest === report.report_digest)) throw new Error("unverified report state");
      const sameChoice = result.choice_revision === f.request.expected_revision && result.phase === f.originalPhase && (result.choice_reason || "") === f.originalReason;
      const message = matchesTransition(result, f) ? `已冷读确认当前报告为${phaseLabels[result.phase]} · 选择修订 ${result.choice_revision}。` : sameChoice ?
        `已重新核对原报告，选择修订仍为 ${result.choice_revision}，未观察到这次转换；不会自动重试。` :
        `已重新核对原报告：${phaseLabels[result.phase]} · 选择修订 ${result.choice_revision}。不能据此推断此前写入结果。`;
      finish(result, message);
    } catch {
      if (token === generation.current) setError("原报告目前无法核对，仍不确定此次写入结果。不会自动重试。");
    } finally {
      busy.current = "idle"; onSaving(false);
      if (mounted.current) setOperation("idle");
    }
  };

  if (!action && !unresolved && !notice) return null;
  return <div className="ah-signal-evidence" aria-label="探索报告选择">
    <h3>记录对这份报告的选择</h3>
    {complete(report) && <p className="ah-empty">当前：{phaseLabels[report.phase]} · 选择修订 {report.choice_revision}{validReason(report.choice_reason) ? ` · 原因：${labels[report.choice_reason]}` : ""}</p>}
    <p className="ah-empty">搁置或重开只改变这份报告的选择状态，不立项、不调用模型、不执行任务。</p>
    {operation !== "idle" && <p role="status">{operation === "save" ? "正在保存一次报告选择…" : "正在核对原报告…"}</p>}
    {error && <p role="alert">{error}</p>}
    {notice && <p role="status">{notice}</p>}
    {unresolved ? <div className="ah-signal-confirm">
      <strong>待核对原报告</strong><p>编号：<code>{unresolved.request.id}</code> · 原选择修订 {unresolved.request.expected_revision}</p>
      <button type="button" onClick={() => void reconcile()} disabled={disabled || operation !== "idle"}>重新核对原报告</button>
    </div> : action && <>
      {action === "dismiss" && <label className="ah-signal-field">搁置原因<select value={reason} disabled={locked} onChange={e => changeReason(e.target.value)}>
        <option value="">请选择明确原因</option>
        {(Object.keys(labels) as Reason[]).map(k => <option key={k} value={k}>{labels[k]}</option>)}
      </select></label>}
      <button type="button" onClick={prepare} disabled={locked || action === "dismiss" && !reason}>{action === "dismiss" ? "预览搁置" : "预览重开"}</button>
      {currentPreview && <div className="ah-signal-confirm">
        <strong>请确认此次选择</strong><p>{currentPreview.request.action === "dismiss" ? `搁置 · ${labels[currentPreview.request.reason!]}` : "重开报告，重新进入待选择"} · 原选择修订 {currentPreview.request.expected_revision}</p>
        <p>此预览未写入任何记录；确认后仅修改这一份报告。</p>
        <button type="button" onClick={() => void confirm()} disabled={locked}>{currentPreview.request.action === "dismiss" ? "确认搁置报告" : "确认重开报告"}</button>
      </div>}
    </>}
  </div>;
}
