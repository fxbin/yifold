/** 仅在用户已选择的工作区预览、确认一项人工试验；立项结果只依赖原报告回执。 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { DiscoveryAdoptionPreview, DiscoveryAdoptionView, DiscoveryReviewView, NativeDiscoveryAdoptionRequest } from "../desktop/types";

type Props = {report: DiscoveryReviewView; workspace: string; disabled?: boolean; onSaving: (value: boolean) => void | boolean; onChanged: (receipt: DiscoveryAdoptionView) => void};
type Pick = 1 | 2;
type Operation = "idle" | "preview" | "save" | "read";
type Frozen = {scope: string; request: NativeDiscoveryAdoptionRequest; view: DiscoveryAdoptionPreview};
const studyID = /^study_[0-9a-f]{64}$/;
const digest = /^sha256:[0-9a-f]{64}$/;
const taskID = /^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const recordID = /^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const control = /[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u;
const taskStates: Record<string, string> = {active: "可安排（不表示执行中）", paused: "已暂停", cancelled: "已取消", completed: "已完成"};
const pickValue = (p: number): p is Pick => p === 1 || p === 2;
const nonempty = (v: unknown) => typeof v === "string" && v.trim() !== "";
function validWorkspace(path: string) {
  return !!path && path.trim() === path && !control.test(path) && !path.startsWith("//") && !path.startsWith("\\\\") &&
    (/^\/[^/]/.test(path) || /^[a-zA-Z]:[\\/][^\\/]/.test(path)) && !path.split(/[\\/]/).some(p => p === "." || p === "..") && path !== "/dev" && !path.startsWith("/dev/");
}
function completeReport(r: DiscoveryReviewView) {
  if (!studyID.test(r.id) || !r.report_digest || !digest.test(r.report_digest) || !Number.isSafeInteger(r.choice_revision) || r.choice_revision < 0 ||
      !["awaiting_choice", "adopting", "adopted"].includes(r.phase) || r.choice_revision % 2 !== 0 || !!r.choice_reason ||
      (r.phase === "awaiting_choice" ? r.eligibility !== "current" && r.eligibility !== "stale" : r.eligibility !== "historical") ||
      !r.input || !/^[a-zA-Z0-9_-]{1,48}$/.test(r.input.trial) || !Array.isArray(r.input.evidence) || r.input.evidence.length !== 5 || !Array.isArray(r.options) || r.options.length !== 2 || !Array.isArray(r.reviews) || r.reviews.length !== 2) return false;
  const refs = new Map<string, string>();
  const kinds = new Set(["intent", "constraint", "case", "signal", "counterexample"]);
  for (const e of r.input.evidence) {
    if (!e || !recordID.test(e.id) || !kinds.has(e.kind) || refs.has(e.kind) || [...refs.values()].includes(e.id) || !nonempty(e.text) || !Number.isFinite(Date.parse(e.recorded_at))) return false;
    refs.set(e.kind, e.id);
  }
  return r.options.every((o, i) => {
    const v = r.reviews![i];
    return o && v && [o.title, o.customer, o.claim, o.experiment, o.success, o.stop, v.title, v.objection, v.gap].every(nonempty) &&
      o.case_id === refs.get("case") && o.signal_id === refs.get("signal") && v.title === o.title && v.counterexample_id === refs.get("counterexample") && (v.verdict === "test" || v.verdict === "hold");
  });
}
function adoptable(r: DiscoveryReviewView, workspace: string) {
  return validWorkspace(workspace) && completeReport(r) && r.phase === "awaiting_choice" && r.eligibility === "current";
}
function sameDefinition(v: DiscoveryAdoptionPreview, r: DiscoveryReviewView) {
  if (!pickValue(v.pick) || !r.options || !r.reviews) return false;
  const o = r.options[v.pick - 1], review = r.reviews[v.pick - 1];
  const goal = `实验 ${o.title}｜对象 ${o.customer}｜假设 ${o.claim}｜行动 ${o.experiment}｜来源 ${r.id} 第 ${v.pick} 项`;
  const acceptance = ["记录实际结果并对照成功标准 " + o.success, "核对停止条件 " + o.stop, "核对反例 " + review.objection, "补充或明确标记证据缺口 " + review.gap];
  return v.goal === goal && Array.isArray(v.acceptance) && v.acceptance.length === acceptance.length && v.acceptance.every((s, i) => s === acceptance[i]);
}
function matchesPreview(v: DiscoveryAdoptionPreview, q: NativeDiscoveryAdoptionRequest, r: DiscoveryReviewView) {
  return v.id === q.id && v.pick === q.pick && v.choice_revision === q.expected_revision && v.report_digest === q.report_digest && validWorkspace(v.workspace) && digest.test(v.workspace_hash) &&
    digest.test(v.confirm_digest) && v.confirm_digest !== q.report_digest && sameDefinition(v, r);
}
function validView(v: DiscoveryAdoptionView, id: string) {
  if (v.id !== id || !studyID.test(v.id) || !validWorkspace(v.workspace) || !digest.test(v.workspace_hash) || !digest.test(v.report_digest) ||
      !Number.isSafeInteger(v.choice_revision) || v.choice_revision < 0 || !["not_applied", "pending", "created", "changed"].includes(v.state)) return false;
  const taskFields = !!v.task_id || !!v.task_revision || !!v.task_state || !!v.plan_digest;
  if (v.state === "created") return v.choice_revision % 2 === 0 && pickValue(v.pick) && !!v.task_id && taskID.test(v.task_id) && Number.isSafeInteger(v.task_revision) && v.task_revision! > 0 &&
    !!v.task_state && Object.prototype.hasOwnProperty.call(taskStates, v.task_state) && (!v.plan_digest || digest.test(v.plan_digest));
  if (taskFields) return false;
  return v.state === "not_applied" ? v.pick === 0 : v.state === "pending" ? v.choice_revision % 2 === 0 && pickValue(v.pick) : v.pick === 0 || pickValue(v.pick);
}
function exactScope(v: DiscoveryAdoptionView, f: Frozen) {
  return v.id === f.request.id && v.workspace === f.view.workspace && v.workspace_hash === f.view.workspace_hash &&
    v.choice_revision === f.request.expected_revision && v.report_digest === f.request.report_digest;
}
function compatibleRevision(v: DiscoveryAdoptionView, revision: number, originalDigest: string | undefined) {
  return !!originalDigest && v.choice_revision >= revision && (v.choice_revision === revision ? v.report_digest === originalDigest : v.report_digest !== originalDigest);
}
function sameWorkspace(v: DiscoveryAdoptionView, f: Frozen) {
  return v.id === f.request.id && v.workspace === f.view.workspace && v.workspace_hash === f.view.workspace_hash;
}

export default function DiscoveryAdoptionPanel({report, workspace, disabled = false, onSaving, onChanged}: Props) {
  const anchor = JSON.stringify([report.id, workspace]);
  const scope = JSON.stringify([anchor, report.phase, report.eligibility, report.choice_revision, report.report_digest, report.options, report.reviews]);
  const previousAnchor = useRef(anchor);
  const observedWorkspace = useRef<{anchor: string; path: string; hash: string}>();
  const generation = useRef(0), mounted = useRef(true), busy = useRef<Operation>("idle");
  const [pick, setPick] = useState<Pick | 0>(0);
  const [operation, setOperation] = useState<Operation>("idle");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [preview, setPreview] = useState<Frozen>();
  const [attempt, setAttempt] = useState<{anchor: string; frozen: Frozen}>();
  const [receipt, setReceipt] = useState<{anchor: string; value: DiscoveryAdoptionView}>();
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; ++generation.current; }; }, []);
  useEffect(() => {
    ++generation.current; setPick(0); setPreview(undefined);
    if (busy.current === "preview") {busy.current = "idle"; setOperation("idle");}
    if (previousAnchor.current !== anchor) {
      previousAnchor.current = anchor; observedWorkspace.current = undefined; setAttempt(undefined); setReceipt(undefined); setError(""); setNotice("");
    } else if (attempt?.anchor === anchor && (busy.current === "save" || busy.current === "read")) {
      setError("报告状态已变化，请手动核对原立项回执；不会自动重试。");
    }
  }, [scope]);
  const currentPreview = preview?.scope === scope ? preview : undefined;
  const currentAttempt = attempt?.anchor === anchor ? attempt.frozen : undefined;
  const currentReceipt = receipt?.anchor === anchor ? receipt.value : undefined;
  const allowed = adoptable(report, workspace);
  const historical = validWorkspace(workspace) && completeReport(report) && (report.phase === "adopting" || report.phase === "adopted");
  const hasTest = allowed && report.reviews!.some(v => v.verdict === "test");
  const locked = disabled || !!currentAttempt || (!!currentReceipt && currentReceipt.state !== "not_applied") || operation === "save" || operation === "read";
  const edit = (value: string) => {
    if (locked) return;
    ++generation.current; busy.current = "idle"; setOperation("idle"); setError(""); setNotice(""); setPreview(undefined);
    const p = Number(value);
    setPick(pickValue(p) && report.reviews?.[p - 1]?.verdict === "test" ? p : 0);
  };
  const prepare = async () => {
    if (locked || busy.current !== "idle" || !allowed || !pickValue(pick) || report.reviews?.[pick - 1]?.verdict !== "test" || !report.report_digest) return;
    const q: NativeDiscoveryAdoptionRequest = {id: report.id, workspace, pick, expected_revision: report.choice_revision, report_digest: report.report_digest};
    const token = ++generation.current; busy.current = "preview"; setOperation("preview"); setPreview(undefined); setError(""); setNotice("");
    try {
      const value = await desktop.previewDiscoveryAdoptionNative(q);
      if (token !== generation.current) return;
      if (!matchesPreview(value, q, report)) throw new Error("unverified adoption preview");
      setPreview({scope, request: q, view: value});
    } catch { if (token === generation.current) setError("无法核对立项预览的方案、报告或规范工作区，不能确认。"); }
    finally { if (token === generation.current) {busy.current = "idle"; setOperation("idle");} }
  };
  const observe = (v: DiscoveryAdoptionView, f?: Frozen) => {
    observedWorkspace.current = {anchor, path: v.workspace, hash: v.workspace_hash};
    setReceipt({anchor, value: v}); setPreview(undefined); setError("");
    const exact = !f || exactScope(v, f) && (v.pick === 0 || v.pick === f.request.pick);
    if (v.state === "created" && exact) {
      setNotice("已核对原报告的普通任务立项回执；本次核对不会启动任务。");
    } else if (v.state === "created") {
      setNotice("原报告实际关联另一项立项，不能确认此前请求创建成功；不会重新立项。");
    } else if (v.state === "pending") {
      setNotice("原报告已有未确认的立项预留，不会猜测任务编号或重新立项。");
    } else if (v.state === "not_applied" && exact) {
      setAttempt(undefined); setPick(0); setNotice("原报告尚未领取立项；如需继续，必须重新选择、预览并确认，不会自动重试。");
    } else {
      setNotice("报告、方案或工作区已变化，不能确认原立项结果；不会重新立项。");
    }
    onChanged(v);
  };
  const confirm = async () => {
    const f = currentPreview;
    if (!f || locked || busy.current !== "idle" || !allowed) return;
    if (onSaving(true) === false) return;
    busy.current = "save"; const token = ++generation.current; setOperation("save"); setAttempt({anchor, frozen: f}); setPreview(undefined); setReceipt(undefined); setError(""); setNotice("");
    try {
      const v = await desktop.confirmDiscoveryAdoptionNative({...f.request, confirm: f.view.confirm_digest});
      if (token !== generation.current) return;
      if (!validView(v, f.request.id) || !sameWorkspace(v, f) || !compatibleRevision(v, f.request.expected_revision, f.request.report_digest) || (v.state !== "changed" && (!exactScope(v, f) || v.pick !== 0 && v.pick !== f.request.pick))) throw new Error("unverified adoption response");
      observe(v, f);
    } catch { if (token === generation.current) setError("立项结果尚不明确，请手动核对原报告及原工作区；不会自动重试。"); }
    finally {busy.current = "idle"; onSaving(false); if (mounted.current) setOperation("idle");}
  };
  const lookup = async () => {
    if (disabled || busy.current !== "idle" || !currentAttempt && !historical && !currentReceipt) return;
    const f = currentAttempt;
    const prior = observedWorkspace.current?.anchor === anchor ? observedWorkspace.current : undefined;
    if (onSaving(true) === false) return;
    const token = ++generation.current; busy.current = "read"; setOperation("read"); setError(""); setNotice("");
    try {
      const v = await desktop.readDiscoveryAdoptionStatusNative({id: f?.request.id ?? report.id, workspace: f?.request.workspace ?? workspace});
      if (token !== generation.current) return;
      if (!validView(v, report.id) || f && !sameWorkspace(v, f) || !f && prior && (v.workspace !== prior.path || v.workspace_hash !== prior.hash) || !compatibleRevision(v, report.choice_revision, report.report_digest) ||
          f && !compatibleRevision(v, f.request.expected_revision, f.request.report_digest) ||
          (v.pick !== 0 && report.reviews?.[v.pick - 1]?.verdict !== "test")) throw new Error("unverified historical adoption");
      observe(v, f);
    } catch { if (token === generation.current) {setReceipt(undefined); setError("原立项回执目前无法核对，结果仍不明确；不会自动重试。");} }
    finally {busy.current = "idle"; onSaving(false); if (mounted.current) setOperation("idle");}
  };

  if (!hasTest && !historical && !currentAttempt && !currentReceipt) return null;
  return <div className="ah-signal-evidence" aria-label="人工立项">
    <h3>选一项人工试验立项（可选）</h3>
    <p className="ah-empty">只创建普通本地任务，不保存或运行工作流、不调用模型、不执行试验。</p>
    <p className="ah-empty">当前工作区：<code>{workspace}</code></p>
    {operation !== "idle" && <p role="status">{{preview: "正在生成只读立项预览…", save: "正在确认一次立项…", read: "正在核对原立项回执…"}[operation]}</p>}
    {error && <p role="alert">{error}</p>}{notice && <p role="status">{notice}</p>}
    {hasTest && !currentAttempt && (!currentReceipt || currentReceipt.state === "not_applied") && <>
      <label className="ah-signal-field">选择人工试验<select value={pick || ""} onChange={e => edit(e.target.value)} disabled={locked}>
        <option value="">请选择一项</option>
        {report.options!.map((o, i) => <option key={i} value={i + 1} disabled={report.reviews![i].verdict !== "test"}>方案 {i + 1} · {o.title}{report.reviews![i].verdict !== "test" ? "（待补证）" : ""}</option>)}
      </select></label>
      <button type="button" onClick={() => void prepare()} disabled={locked || operation !== "idle" || !pick}>预览手工立项</button>
      {currentPreview && <div className="ah-signal-confirm">
        <strong>请确认这次立项</strong><p>方案 {currentPreview.view.pick} · 原报告选择修订 {currentPreview.view.choice_revision}</p>
        <p>规范工作区：<code>{currentPreview.view.workspace}</code></p><p>工作区摘要：<code>{currentPreview.view.workspace_hash}</code></p>
        <p>{currentPreview.view.goal}</p><ul>{currentPreview.view.acceptance.map((s,i) => <li key={i}>{s}</li>)}</ul>
        <button type="button" onClick={() => void confirm()} disabled={locked || operation !== "idle"}>确认创建普通任务</button>
      </div>}
    </>}
    {(currentAttempt || historical || currentReceipt) && <div className="ah-signal-confirm">
      <strong>原立项回执</strong><p>报告：<code>{report.id}</code></p>
      {currentAttempt && <p>原预览目标：方案 {currentAttempt.view.pick} · 规范工作区 <code>{currentAttempt.view.workspace}</code></p>}
      {currentReceipt && <>
        <p>核对结果：{currentReceipt.state === "created" ? "曾确认立项" : currentReceipt.state === "pending" ? "待对账" : currentReceipt.state === "not_applied" ? "未领取" : "范围已变化"} · 选择修订 {currentReceipt.choice_revision}{currentReceipt.pick > 0 ? ` · 实际方案 ${currentReceipt.pick}` : ""}</p>
        <p>规范工作区：<code>{currentReceipt.workspace}</code> · <code>{currentReceipt.workspace_hash}</code></p>
        {currentReceipt.state === "created" && <p>任务：<code>{currentReceipt.task_id}</code> · 当前任务状态 {currentReceipt.task_state && taskStates[currentReceipt.task_state]} · 修订 {currentReceipt.task_revision}</p>}
      </>}
      <button type="button" onClick={() => void lookup()} disabled={disabled || operation !== "idle"}>核对原立项回执</button>
    </div>}
  </div>;
}
