/** 只在明确 follow_up 决定内预览并确认一条本地待办；未知结果只冷读原回执。 */
import { useEffect, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { NativeSignalDecisionStatus, NativeSignalFollowupRequest, NativeSignalFollowupView, NativeSignalReviewRequest } from "../desktop/types";

type Props = {
  selection: NativeSignalReviewRequest;
  decision: NativeSignalDecisionStatus;
  validUntil: string;
  disabled?: boolean;
  onSaving: (value: boolean) => void;
  onSaved: (receipt: NativeSignalFollowupView) => void;
};
type Frozen = {scope: string; request: NativeSignalFollowupRequest; view: NativeSignalFollowupView};
type Operation = "idle" | "preview" | "save" | "lookup";
const recordID = /^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const mandateID = /^mandate_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const receiptID = /^followup_[0-9a-f]{64}$/;
const digest = /^sha256:[0-9a-f]{64}$/;
const controlText = /[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u;
const todoLabels: Record<string, string> = {open: "尚未完成", closed: "已完成", missing: "当前未找到"};

function usableScope(selection: NativeSignalReviewRequest, decision: NativeSignalDecisionStatus, validUntil: string, now = Date.now()) {
  const limit = Math.min(Date.parse(validUntil), Date.parse(decision.until));
  return mandateID.test(selection.id) && Number.isSafeInteger(selection.revision) && selection.revision > 0 &&
    recordID.test(selection.intent_id) && recordID.test(selection.signal_id) &&
    (!selection.constraint_id || recordID.test(selection.constraint_id)) &&
    new Set([selection.intent_id, selection.signal_id, selection.constraint_id].filter(Boolean)).size === (selection.constraint_id ? 3 : 2) &&
    decision.state === "active" && decision.choice === "follow_up" && Number.isSafeInteger(decision.version) && decision.version > 0 &&
    Number.isFinite(limit) && limit > now;
}

function validText(text: string) {
  return !!text && text.trim() === text && !controlText.test(text) && new TextEncoder().encode(text).byteLength <= 1024;
}

function matchesPreview(v: NativeSignalFollowupView, q: NativeSignalFollowupRequest) {
  return v.state === "preview" && receiptID.test(v.id) && digest.test(v.digest) && v.decision_version === q.decision_version &&
    Date.parse(v.due) === Date.parse(q.due) && v.text === q.text && !v.todo_id && !v.todo_status;
}

function matchesReceipt(v: NativeSignalFollowupView, f: Frozen, direct: boolean) {
  if (v.id !== f.view.id || v.digest !== f.view.digest || v.decision_version !== f.request.decision_version ||
      Date.parse(v.due) !== Date.parse(f.request.due) || !v.todo_id || !recordID.test(v.todo_id) ||
      !v.todo_status || !Object.prototype.hasOwnProperty.call(todoLabels, v.todo_status)) return false;
  return direct ? v.state === "created" && v.todo_status === "open" && v.text === f.request.text :
    (v.state === "created" || v.state === "pending") && !v.text;
}

export default function SignalFollowupPanel({selection, decision, validUntil, disabled = false, onSaving, onSaved}: Props) {
  const scope = JSON.stringify([selection.id, selection.revision, selection.intent_id, selection.signal_id, selection.constraint_id || "",
    decision.state, decision.choice, decision.version, decision.until, validUntil]);
  const generation = useRef(0);
  const busy = useRef<Operation>("idle");
  const reported = useRef("");
  const [text, setText] = useState("");
  const [due, setDue] = useState("");
  const [operation, setOperation] = useState<Operation>("idle");
  const [error, setError] = useState("");
  const [preview, setPreview] = useState<Frozen>();
  const [attempt, setAttempt] = useState<Frozen>();
  const [receipt, setReceipt] = useState<NativeSignalFollowupView>();
  // 所选范围或决定版本改变时，旧的候选和迟到响应均不得进入新操作。
  useEffect(() => {
    ++generation.current;
    if (busy.current === "preview") busy.current = "idle";
    reported.current = "";
    setText(""); setDue(""); setError(""); setPreview(undefined); setAttempt(undefined); setReceipt(undefined); setOperation("idle");
    return () => { ++generation.current; };
  }, [scope]);
  const currentPreview = preview?.scope === scope ? preview : undefined;
  const currentAttempt = attempt?.scope === scope ? attempt : undefined;
  const active = usableScope(selection, decision, validUntil);
  const locked = disabled || !!currentAttempt || operation === "save" || operation === "lookup";

  const edit = (setter: (value: string) => void, value: string) => {
    if (locked || busy.current === "save" || busy.current === "lookup") return;
    ++generation.current; busy.current = "idle";
    setter(value); setPreview(undefined); setOperation("idle"); setError("");
  };
  const prepare = async () => {
    if (disabled || currentAttempt || busy.current !== "idle") return;
    const now = Date.now(), at = Date.parse(due), limit = Math.min(Date.parse(validUntil), Date.parse(decision.until));
    if (!usableScope(selection, decision, validUntil, now) || !validText(text) || !Number.isFinite(at) || at <= now || at > limit) {
      setError("请填写不超过 1024 字节的单行待办，并选择未来且不超过有效决定和资料期限的截止时间。");
      return;
    }
    const q: NativeSignalFollowupRequest = {id: selection.id, revision: selection.revision, intent_id: selection.intent_id,
      signal_id: selection.signal_id, ...(selection.constraint_id ? {constraint_id: selection.constraint_id} : {}),
      decision_version: decision.version, text, due: new Date(at).toISOString()};
    const token = ++generation.current;
    busy.current = "preview"; setOperation("preview"); setPreview(undefined); setError("");
    try {
      const result = await desktop.prepareSignalFollowupNative(q);
      if (token !== generation.current) return;
      if (!matchesPreview(result, q)) { setError("跟进预览与所选范围、文字或期限不一致，不能确认。"); return; }
      setPreview({scope, request: q, view: result});
    } catch {
      if (token === generation.current) setError("无法生成跟进预览，请先核对有效决定和资料。");
    } finally {
      if (token === generation.current) { busy.current = "idle"; setOperation("idle"); }
    }
  };

  const report = (result: NativeSignalFollowupView) => {
    if (result.state === "created" && reported.current !== result.id) {
      reported.current = result.id;
      onSaved(result);
    }
  };
  const confirm = async () => {
    const f = currentPreview;
    if (!f || currentAttempt || disabled || busy.current !== "idle") return;
    const now = Date.now(), limit = Math.min(Date.parse(validUntil), Date.parse(decision.until));
    if (!usableScope(selection, decision, validUntil, now) || Date.parse(f.request.due) <= now || Date.parse(f.request.due) > limit) {
      setPreview(undefined); setError("跟进预览期限已过或所选决定已变化，请重新核对。"); return;
    }
    // 同步锁先于异步调用。发起后保留原回执编号，不再提供重新提交入口。
    busy.current = "save"; onSaving(true);
    const token = ++generation.current;
    setOperation("save"); setAttempt(f); setPreview(undefined); setReceipt(undefined); setError("");
    try {
      const result = await desktop.prepareSignalFollowupNative({...f.request, confirm: f.view.digest});
      if (token !== generation.current) return;
      if (!matchesReceipt(result, f, true)) throw new Error("unverified followup receipt");
      setReceipt(result); report(result);
    } catch {
      if (token === generation.current) setError("写入结果尚不明确。请查询原回执核对，不会自动重试或创建另一条待办。");
    } finally {
      busy.current = "idle"; onSaving(false);
      if (token === generation.current) setOperation("idle");
    }
  };
  const lookup = async () => {
    const f = currentAttempt;
    if (!f || disabled || busy.current !== "idle") return;
    busy.current = "lookup"; onSaving(true);
    const token = ++generation.current;
    setOperation("lookup"); setError("");
    try {
      const result = await desktop.readSignalFollowupStatusNative(f.view.id);
      if (token !== generation.current) return;
      if (!matchesReceipt(result, f, false)) throw new Error("unverified followup status");
      setReceipt(result); report(result);
      if (result.state === "pending") setError("原回执仍待人工对账。不会自动重试，也不能据此确认写入成功。");
    } catch {
      if (token === generation.current) {
        setReceipt(undefined);
        setError("原回执目前无法核对。结果仍不明确，请保留编号；不会自动重试。");
      }
    } finally {
      busy.current = "idle"; onSaving(false);
      if (token === generation.current) setOperation("idle");
    }
  };

  if (!active && !currentAttempt) return null;
  return <div className="ah-signal-evidence" aria-label="创建一次本地跟进待办">
    <h3>创建一次本地跟进待办（可选）</h3>
    <p className="ah-empty">仅为已核对的继续核对决定（版本 {decision.version}）记录待办，不确认变化、不执行任务，也不调用模型。</p>
    {operation !== "idle" && <p role="status">{{preview: "正在生成跟进预览…", save: "正在保存一次本地待办…", lookup: "正在查询原回执…"}[operation]}</p>}
    {error && <p role="alert">{error}</p>}
    {!currentAttempt && <>
      <label className="ah-signal-field">明确待办内容<input type="text" value={text} disabled={locked} onChange={e => edit(setText, e.target.value)} /></label>
      <label className="ah-signal-field">待办截止时间（本机时区）<input type="datetime-local" value={due} disabled={locked} onChange={e => edit(setDue, e.target.value)} /></label>
      <button type="button" onClick={() => void prepare()} disabled={locked || operation !== "idle" || !text || !due || !active}>预览跟进待办</button>
      {currentPreview && <div className="ah-signal-confirm">
        <strong>请确认此次待办</strong>
        <p>{currentPreview.view.text}</p><p>截止 {currentPreview.view.due} · 决定版本 {currentPreview.view.decision_version}</p>
        <p>仅保存这一条本地待办，不报名、不支付、不发送外部消息。</p>
        <button type="button" onClick={() => void confirm()} disabled={locked || operation !== "idle"}>确认创建跟进待办</button>
      </div>}
    </>}
    {currentAttempt && <div className="ah-signal-confirm">
      <strong>{receipt?.state === "created" ? "原待办创建回执" : "原待办回执待核对"}</strong>
      <p>原回执编号：<code>{currentAttempt.view.id}</code></p>
      {receipt && <p>{receipt.state === "created" ? "曾确认创建" : "已预留，写入未确认"} · 待办 {receipt.todo_status && todoLabels[receipt.todo_status]} · <code>{receipt.todo_id}</code></p>}
      <button type="button" onClick={() => void lookup()} disabled={disabled || operation !== "idle"}>查询原回执</button>
    </div>}
  </div>;
}
