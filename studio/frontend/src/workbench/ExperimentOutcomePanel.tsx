/** 已立项实验的用户自述复盘；明确冷读、独立预览与确认，未知只核对原记录。 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { DiscoveryReviewView, ExperimentOutcomeNativeView, ExperimentOutcomeReviewPreview, NativeDiscoveryOutcomeReviewRequest } from "../desktop/types";

type Props = {report: DiscoveryReviewView; workspace: string; disabled?: boolean; onSaving: (value: boolean) => void | boolean; onChanged: (view: ExperimentOutcomeNativeView) => void};
type Decision = NativeDiscoveryOutcomeReviewRequest["decision"];
type Operation = "idle" | "read" | "preview" | "save";
type Frozen = {scope: string; request: NativeDiscoveryOutcomeReviewRequest; before: ExperimentOutcomeNativeView; view: ExperimentOutcomeReviewPreview};
const studyID = /^study_[0-9a-f]{64}$/;
const itemID = /^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const taskID = /^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const digest = /^sha256:[0-9a-f]{64}$/;
const control = /[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u2028-\u202e\u2066-\u2069]/u;
const labels: Record<Decision, string> = {continue: "继续观察", hold: "暂缓试验", stop: "停止试验"};
const taskStates: Record<string, string> = {active: "可安排（不表示执行中）", paused: "已暂停", cancelled: "已取消", completed: "已完成"};
const own = (obj: object, key: string) => Object.prototype.hasOwnProperty.call(obj, key);
function validWorkspace(path: string) {
  return !!path && path.trim() === path && !control.test(path) && !path.startsWith("//") && !path.startsWith("\\\\") &&
    (/^\/[^/]/.test(path) || /^[a-zA-Z]:[\\/][^\\/]/.test(path)) && !path.split(/[\\/]/).some(p => p === "." || p === "..") && path !== "/dev" && !path.startsWith("/dev/");
}
function eligible(r: DiscoveryReviewView, workspace: string) {
  return validWorkspace(workspace) && studyID.test(r.id) && !!r.report_digest && digest.test(r.report_digest) && r.phase === "adopted" && r.eligibility === "historical" &&
    Number.isSafeInteger(r.choice_revision) && r.choice_revision >= 0 && r.choice_revision % 2 === 0 && !r.choice_reason && Array.isArray(r.options) && r.options.length === 2 && Array.isArray(r.reviews) && r.reviews.length === 2;
}
function validView(v: ExperimentOutcomeNativeView, r: DiscoveryReviewView, allowSaved: boolean) {
  if (v.study_id !== r.id || v.report_digest !== r.report_digest || !validWorkspace(v.workspace) || !digest.test(v.workspace_hash) || (v.pick !== 1 && v.pick !== 2) ||
      r.reviews?.[v.pick - 1]?.verdict !== "test" || !taskID.test(v.task_id) || !Number.isSafeInteger(v.task_revision) || v.task_revision < 1 || !own(taskStates, v.task_state) ||
      v.report_authority !== "user_reported_unverified" || (!allowSaved && !!v.saved_record_id)) return false;
  if (v.report_state === "no_current_report") return !v.report && !v.saved_record_id;
  const x = v.report;
  return v.report_state === "reported" && !!x && itemID.test(x.id) && (x.kind === "signal" || x.kind === "counterexample") && typeof x.text === "string" && !!x.text.trim() &&
    Number.isFinite(Date.parse(x.created_at)) && Date.parse(x.created_at) <= Date.now() && Date.parse(x.expires_at) > Date.parse(x.created_at) && Date.parse(x.expires_at) > Date.now() &&
    (!v.saved_record_id || itemID.test(v.saved_record_id) && v.saved_record_id === x.id);
}
function sameRecord(a: ExperimentOutcomeNativeView["report"], b: ExperimentOutcomeNativeView["report"]) {
  if (!a || !b) return !a && !b;
  return a.id === b.id && a.kind === b.kind && a.text === b.text && a.created_at === b.created_at && a.expires_at === b.expires_at;
}
function sameAnchor(v: ExperimentOutcomeNativeView, old: ExperimentOutcomeNativeView) {
  return v.study_id === old.study_id && v.report_digest === old.report_digest && v.pick === old.pick && v.workspace === old.workspace && v.workspace_hash === old.workspace_hash && v.task_id === old.task_id;
}
function sameTask(v: ExperimentOutcomeNativeView, old: ExperimentOutcomeNativeView) {
  return sameAnchor(v, old) && v.task_revision === old.task_revision && v.task_state === old.task_state;
}
function compatibleCold(v: ExperimentOutcomeNativeView, old: ExperimentOutcomeNativeView) {
  return sameAnchor(v, old) && v.task_revision >= old.task_revision && (v.task_revision !== old.task_revision || v.task_state === old.task_state) &&
    (!v.report || !old.report || v.report.id !== old.report.id || sameRecord(v.report, old.report));
}
function fieldValid(value: string) {
  return value.trim() === value && !!value && !control.test(value) && [...value].every(ch => {const c = ch.codePointAt(0)!; return c < 0xd800 || c > 0xdfff;});
}
// Go fmt %q 对不可打印 Unicode 使用转义。UI 比对候选全文，而不是只信任决定枚举。
function quoted(value: string) {
  let out = '"';
  for (const ch of value) {
    const c = ch.codePointAt(0)!;
    if (ch === '"' || ch === "\\") out += "\\" + ch;
    else if (ch === " " || /[\p{L}\p{M}\p{N}\p{P}\p{S}]/u.test(ch)) out += ch;
    else if (c < 0x20 || c === 0x7f) out += "\\x" + c.toString(16).padStart(2, "0");
    else if (c <= 0xffff) out += "\\u" + c.toString(16).padStart(4, "0");
    else out += "\\U" + c.toString(16).padStart(8, "0");
  }
  return out + '"';
}
function expectedEntry(q: NativeDiscoveryOutcomeReviewRequest) {
  return `用户复盘（自述，未独立核实） ${q.decision} · ${q.minutes} 分钟 · 观察 ${quoted(q.text)} · 出处 ${quoted(q.source)}`;
}
function matchesPreview(v: ExperimentOutcomeReviewPreview, q: NativeDiscoveryOutcomeReviewRequest, old: ExperimentOutcomeNativeView, r: DiscoveryReviewView) {
  return validView(v, r, false) && sameTask(v, old) && sameRecord(v.report, old.report) && v.expected_report_id === q.expected_report_id &&
    v.decision === q.decision && v.minutes === q.minutes && v.entry_kind === (q.decision === "stop" ? "counterexample" : "signal") && v.entry_text === expectedEntry(q) &&
    digest.test(v.confirm_digest) && v.confirm_digest !== q.report_digest;
}
function candidateObserved(v: ExperimentOutcomeNativeView, f: Frozen) {
  return !!v.report && v.report.id !== f.request.expected_report_id && v.report.kind === f.view.entry_kind && v.report.text === f.view.entry_text &&
    (!f.before.report || v.report.expires_at === f.before.report.expires_at);
}

export default function ExperimentOutcomePanel({report, workspace, disabled = false, onSaving, onChanged}: Props) {
  const anchor = JSON.stringify([report.id, workspace]);
  const scope = JSON.stringify([anchor, report.phase, report.eligibility, report.choice_revision, report.report_digest]);
  const previousAnchor = useRef(anchor), generation = useRef(0), mounted = useRef(true), busy = useRef<Operation>("idle");
  const observed = useRef<{anchor: string; view: ExperimentOutcomeNativeView}>();
  const [current, setCurrent] = useState<{scope: string; view: ExperimentOutcomeNativeView}>();
  const [decision, setDecision] = useState<Decision | "">("");
  const [minutes, setMinutes] = useState("");
  const [text, setText] = useState("");
  const [source, setSource] = useState("");
  const [operation, setOperation] = useState<Operation>("idle");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [preview, setPreview] = useState<Frozen>();
  const [attempt, setAttempt] = useState<{anchor: string; frozen: Frozen}>();
  const clearForm = () => {setDecision(""); setMinutes(""); setText(""); setSource(""); setPreview(undefined);};
  useEffect(() => {mounted.current = true; return () => {mounted.current = false; ++generation.current;};}, []);
  useEffect(() => {
    ++generation.current; clearForm(); setCurrent(undefined);
    if (busy.current === "preview") {busy.current = "idle"; setOperation("idle");}
    if (previousAnchor.current !== anchor) {previousAnchor.current = anchor; observed.current = undefined; setAttempt(undefined); setError(""); setNotice("");}
    else if (attempt?.anchor === anchor) setError("原报告范围已变化，请手动核对原复盘；不会自动重试。");
  }, [scope]);
  const active = eligible(report, workspace);
  const status = current?.scope === scope ? current.view : undefined;
  const pending = attempt?.anchor === anchor ? attempt.frozen : undefined;
  const candidate = preview?.scope === scope ? preview : undefined;
  const locked = disabled || !!pending || operation === "read" || operation === "save";
  const edit = (setter: (v: string) => void, value: string) => {
    if (locked || busy.current === "save" || busy.current === "read") return;
    ++generation.current; busy.current = "idle"; setter(value); setOperation("idle"); setPreview(undefined); setError(""); setNotice("");
  };
  const observe = (v: ExperimentOutcomeNativeView, message: string) => {
    observed.current = {anchor, view: v}; setCurrent({scope, view: v}); setAttempt(undefined); clearForm(); setError(""); setNotice(message);
    onChanged(v);
  };
  const read = async () => {
    if (disabled || busy.current !== "idle" || !active && !pending) return;
    if (onSaving(true) === false) return;
    const f = pending, prior = observed.current?.anchor === anchor ? observed.current.view : undefined;
    const token = ++generation.current; busy.current = "read"; setOperation("read"); setPreview(undefined); setError(""); setNotice("");
    try {
      const v = await desktop.readDiscoveryOutcomeNative({id: f?.request.id ?? report.id, workspace: f?.request.workspace ?? workspace});
      if (token !== generation.current) return;
      if (!validView(v, report, false) || prior && !compatibleCold(v, prior) || f && !compatibleCold(v, f.before)) throw new Error("unverified outcome read");
      let message = "已冷读实际任务状态及当前用户自述；本次核对不启动或验收任务。";
      if (f) {
        message = candidateObserved(v, f) ? "当前有效复盘与此前冻结候选一致（仅用户自述）；不能据此判断写入者或实际效果。" :
          sameRecord(v.report, f.before.report) ? "未观察到此前候选的新记录；如需更正，必须重新预览并确认。不会自动重试。" :
          "当前复盘与此前候选不同；请按实际记录重新核对，不能确认此前写入结果。不会自动重试。";
      }
      observe(v, message);
    } catch { if (token === generation.current) {setCurrent(undefined); clearForm(); setError("原试验复盘目前无法核对，请保留原报告；不会自动重试。");} }
    finally {busy.current = "idle"; onSaving(false); if (mounted.current) setOperation("idle");}
  };
  const prepare = async () => {
    if (locked || busy.current !== "idle" || !active || !status || !decision || !own(labels, decision) || !/^[1-9][0-9]*$/.test(minutes) || !Number.isSafeInteger(Number(minutes)) || !fieldValid(text) || !fieldValid(source) || !report.report_digest) {
      if (!locked && busy.current === "idle") setError("请选择明确决定、正整数分钟及不含控制字符的单行观察和出处。");
      return;
    }
    const q: NativeDiscoveryOutcomeReviewRequest = {id: report.id, workspace, report_digest: report.report_digest, task_id: status.task_id,
      expected_task_revision: status.task_revision, expected_report_id: status.report?.id ?? "", decision, minutes: Number(minutes), text, source};
    if (new TextEncoder().encode(expectedEntry(q)).byteLength > 1024) {setError("复盘候选过长，请将观察和出处缩短至合计 1024 字节以内。"); return;}
    const token = ++generation.current; busy.current = "preview"; setOperation("preview"); setPreview(undefined); setError(""); setNotice("");
    try {
      const v = await desktop.previewDiscoveryOutcomeNative(q);
      if (token !== generation.current) return;
      if (!matchesPreview(v, q, status, report)) throw new Error("unverified outcome preview");
      setPreview({scope, request: q, before: status, view: v});
    } catch {if (token === generation.current) setError("复盘候选、任务或原记录已变化，无法确认；请重新核对原复盘。");}
    finally {if (token === generation.current) {busy.current = "idle"; setOperation("idle");}}
  };
  const confirm = async () => {
    const f = candidate;
    if (!f || locked || busy.current !== "idle" || !active || !status || !sameTask(status, f.before) || !sameRecord(status.report, f.before.report)) return;
    if (f.before.report && Date.parse(f.before.report.expires_at) <= Date.now()) {setPreview(undefined); setError("原复盘已失效，请重新核对。"); return;}
    if (onSaving(true) === false) return;
    const token = ++generation.current; busy.current = "save"; setOperation("save"); setAttempt({anchor, frozen: f}); setPreview(undefined); setError(""); setNotice("");
    try {
      const v = await desktop.confirmDiscoveryOutcomeNative({...f.request, confirm: f.view.confirm_digest});
      if (token !== generation.current) return;
      if (!validView(v, report, true) || !sameTask(v, f.before) || !v.saved_record_id || v.saved_record_id !== v.report?.id || !candidateObserved(v, f)) throw new Error("unverified outcome write");
      observe(v, "已核对新复盘的本地记录回执（用户自述，未独立核实）。本次记录不修改任务验收，也不自动推进下一轮。");
    } catch {if (token === generation.current) setError("复盘写入结果尚不明确，请手动核对原复盘；不会自动重试。");}
    finally {busy.current = "idle"; onSaving(false); if (mounted.current) setOperation("idle");}
  };

  if (!active && !pending) return null;
  return <div className="ah-signal-evidence" aria-label="用户实验复盘">
    <h3>记录一次用户复盘（可选）</h3>
    <p className="ah-empty">仅记实际投入、观察与用户选择；自述未独立核实，不证明真实收益，不修改任务、验收或自动开展下一轮。</p>
    <p className="ah-empty">原报告：<code>{report.id}</code> · 当前工作区 <code>{workspace}</code></p>
    <button type="button" onClick={() => void read()} disabled={disabled || operation !== "idle"}>{pending ? "重新核对原复盘" : "核对原试验复盘"}</button>
    {operation !== "idle" && <p role="status">{{read:"正在核对实际任务和复盘…", preview:"正在生成只读复盘预览…", save:"正在确认一次用户复盘…"}[operation]}</p>}
    {error && <p role="alert">{error}</p>}{notice && <p role="status">{notice}</p>}
    {status && <div className="ah-signal-confirm">
      <strong>{pending ? "此前冷读的事实（需重新核对）" : "实际冷读的任务与当前复盘"}</strong>
      <p>规范工作区：<code>{status.workspace}</code> · <code>{status.workspace_hash}</code></p>
      <p>方案 {status.pick} · 任务 <code>{status.task_id}</code> · 修订 {status.task_revision} · {taskStates[status.task_state]}</p>
      {status.report ? <><p>当前用户自述（未独立核实） · {status.report.kind === "counterexample" ? "反例" : "信号"}</p><p>{status.report.text}</p><p>记录 <code>{status.report.id}</code> · 期限 {status.report.expires_at}</p></> : <p>当前没有有效用户复盘；这不表示从未尝试或没有历史记录。</p>}
    </div>}
    {active && status && !pending && <>
      <label className="ah-signal-field">复盘决定<select value={decision} onChange={e => edit(v => setDecision(own(labels, v) ? v as Decision : ""), e.target.value)} disabled={locked}>
        <option value="">请选择明确决定</option>{(Object.keys(labels) as Decision[]).map(k => <option key={k} value={k}>{labels[k]}</option>)}
      </select></label>
      <label className="ah-signal-field">投入分钟<input type="number" min="1" step="1" value={minutes} onChange={e => edit(setMinutes, e.target.value)} disabled={locked}/></label>
      <label className="ah-signal-field">实际观察<input type="text" value={text} onChange={e => edit(setText, e.target.value)} disabled={locked}/></label>
      <label className="ah-signal-field">观察出处<input type="text" value={source} onChange={e => edit(setSource, e.target.value)} disabled={locked}/></label>
      <button type="button" onClick={() => void prepare()} disabled={locked || operation !== "idle" || !decision || !minutes || !text || !source}>预览用户复盘</button>
      {candidate && <div className="ah-signal-confirm">
        <strong>{candidate.before.report ? "确认更正现有复盘" : "确认新增用户复盘"}</strong>
        {candidate.before.report && <><p>将替换原记录 <code>{candidate.before.report.id}</code>，保留原有效期限，不延长：</p><p>{candidate.before.report.text}</p></>}
        <p>新候选（用户自述，未独立核实） · {candidate.view.entry_kind === "counterexample" ? "反例" : "信号"}</p><p>{candidate.view.entry_text}</p>
        <button type="button" onClick={() => void confirm()} disabled={locked || operation !== "idle"}>{candidate.before.report ? "确认更正用户复盘" : "确认保存用户复盘"}</button>
      </div>}
    </>}
    {pending && <div className="ah-signal-confirm"><strong>待核对原复盘</strong><p>原任务 <code>{pending.before.task_id}</code> · 所见修订 {pending.before.task_revision} · 规范工作区 <code>{pending.before.workspace}</code></p><p>原冻结候选：{pending.view.entry_text}</p></div>}
  </div>;
}
