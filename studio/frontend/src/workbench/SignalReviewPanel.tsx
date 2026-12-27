/** 原生用户显式选择资料、核对证据，再确认一次事件选择；没有执行端口。 */
import { useEffect, useMemo, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import BoundSignalSourcePanel from "./BoundSignalSourcePanel";
import SignalBaselineAckPanel from "./SignalBaselineAckPanel";
import SignalFollowupPanel from "./SignalFollowupPanel";
import SelectedDiscoveryPreviewPanel from "./SelectedDiscoveryPreviewPanel";
import type { DiscoveryRunAnchor, DiscoveryRunCallbacks } from "./SelectedDiscoveryModelPlanPanel";
import type {
  NativeSignalReviewChoice, NativeSignalReviewChoices, NativeSignalReviewRequest, NativeSignalReview,
  DiscoveryNativeRunView, NativeSignalDecisionChoice, NativeSignalDecisionRequest, NativeSignalDecisionStatus, NativeSignalDecisionPreview, NativeSignalFollowupView,
} from "../desktop/types";

type Props = {id: string; revision: number; title: string; workspaceContext?: string; onClose: () => void; onSaving: (value: boolean) => void; onSaved: (version: number, keepOpen?: boolean) => void; onFollowupSaved?: (receipt: NativeSignalFollowupView) => void}&DiscoveryRunCallbacks;
const recordID = /^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const decisionLabels: Record<NativeSignalDecisionChoice, string> = {
  follow_up: "继续核对", defer: "延后核对", irrelevant: "与所选意愿无关", mistaken: "认为观察有误", withdraw: "撤回原选择",
};
const stateLabels: Record<string, string> = {missing: "尚未记录", active: "仍有效", expired: "已到期", withdrawn: "已撤回", stale: "已失效"};
const blankSelection = {intent: "", constraint: "", signal: ""};
type Selection = typeof blankSelection;
type Frozen = {request: NativeSignalDecisionRequest; result: NativeSignalDecisionPreview};

function validChoices(v: NativeSignalReviewChoices, id: string, revision: number) {
  return v.id === id && v.revision === revision && Date.parse(v.until) > Date.now() &&
    [v.intents, v.constraints, v.signals].every(rows => Array.isArray(rows) && rows.every(r => recordID.test(r.id) && typeof r.text === "string")) &&
    v.intents.length + v.constraints.length + v.signals.length <= 256;
}
function matchesReview(v: NativeSignalReview, q: NativeSignalReviewRequest) {
  return v.id === q.id && v.revision === q.revision && v.intent?.id === q.intent_id && v.intent.kind === "intent" &&
    v.signal?.id === q.signal_id && v.signal.kind === "signal" && v.original?.kind === "signal" && v.original.id !== v.signal.id &&
    (v.constraint?.id || "") === (q.constraint_id || "") && (!v.constraint || v.constraint.kind === "constraint") &&
    Array.isArray(v.gaps) && typeof v.evidence === "string" && typeof v.next_check === "string";
}
function validDecision(v: NativeSignalDecisionStatus) {
  if (!Number.isSafeInteger(v.version) || v.version < 0 || !Object.prototype.hasOwnProperty.call(stateLabels, v.state)) return false;
  if (v.state === "missing") return v.version === 0;
  if (v.state === "active") return v.version > 0 && !!v.choice && v.choice !== "withdraw" && Object.prototype.hasOwnProperty.call(decisionLabels, v.choice) && Number.isFinite(Date.parse(v.until));
  return v.version > 0;
}
function matchesPreview(v: NativeSignalDecisionPreview, q: NativeSignalDecisionRequest, saved: boolean) {
  const untilMatches = q.choice === "withdraw" ? !v.until || /^0001-01-01T00:00:00/.test(v.until) : Date.parse(v.until) === Date.parse(q.until ?? "");
  return v.id === q.id && v.revision === q.revision && v.intent_id === q.intent_id && v.signal_id === q.signal_id &&
    (v.constraint_id || "") === (q.constraint_id || "") && v.choice === q.choice && untilMatches &&
    v.version === q.expected_version + 1 && Number.isSafeInteger(v.version) && v.saved === saved && /^sha256:[0-9a-f]{64}$/.test(v.digest) &&
    (!saved || q.confirm === v.digest);
}

function RecordPicker({label, list, value, onChange, optional, disabled}: {
  label: string; list: NativeSignalReviewChoice[]; value: string; onChange: (value: string) => void; optional?: boolean; disabled: boolean;
}) {
  return <label className="ah-signal-field">{label}
    <select value={value} disabled={disabled || (!optional && list.length === 0)} onChange={e => onChange(e.target.value)}>
      <option value="">{optional ? "不选择约束（不等于没有约束）" : "请明确选择"}</option>
      {list.map(item => <option key={item.id} value={item.id}>{item.text}{item.truncated ? "…（核对时查看完整记录）" : ""} · {item.created_at}</option>)}
    </select>
  </label>;
}

export default function SignalReviewPanel(props:Props) {
  return <SignalReviewScope key={JSON.stringify([props.id,props.revision])} {...props}/>;
}
function SignalReviewScope({id, revision, title, workspaceContext = "", onClose, onSaving, onSaved, onFollowupSaved, onBegin,onResult,onEnd,onStop,getStopState}: Props) {
  const heading = useRef<HTMLHeadingElement>(null);
  const generation = useRef(0);
  const saving = useRef(false);
  const [operation, setOperation] = useState<"choices" | "review" | "preview" | "save" | "idle">("choices");
  const [error, setError] = useState("");
  const [choices, setChoices] = useState<NativeSignalReviewChoices>();
  const [selection, setSelection] = useState<Selection>(blankSelection);
  const [review, setReview] = useState<NativeSignalReview>();
  const [decision, setDecision] = useState<NativeSignalDecisionStatus>();
  const [choice, setChoice] = useState<NativeSignalDecisionChoice | "">("");
  const [until, setUntil] = useState("");
  const [preview, setPreview] = useState<Frozen>();
  const [externalBusy, setExternalBusy] = useState(false);
  const [sourceEpoch, setSourceEpoch] = useState(0);
  const ackAttempted = useRef(false);
  const [ackScope,setAckScope] = useState<{signal:NativeSignalReviewChoice;until:string}>();
  const [discoveryScope, setDiscoveryScope] = useState("");
  const [discoverySending, setDiscoverySending] = useState(false);
  const sendLease=useRef<{owner:symbol;id:string}>();
  const mounted=useRef(true);
  useEffect(()=>{mounted.current=true;return()=>{mounted.current=false;};},[]);
  const closeDiscovery = () => setDiscoveryScope("");
  // 个人信号不绑定工作区；工作区只作为此只读面板的 UI 代次，绝不发给本机探索接口。
  useEffect(() => { closeDiscovery(); }, [workspaceContext]);
  const externalSaving = (value: boolean) => { if (value) closeDiscovery(); saving.current = value; setExternalBusy(value); onSaving(value); };
  const clearReviewed = () => { closeDiscovery(); setReview(undefined); setDecision(undefined); setChoice(""); setUntil(""); setPreview(undefined); };
  const loadChoices = async () => {
    if (saving.current || ackAttempted.current) return;
    const token = ++generation.current;
    setSourceEpoch(current => current + 1);
    setOperation("choices"); setError(""); setChoices(undefined); setSelection(blankSelection); clearReviewed();
    try {
      const result = await desktop.readSignalReviewChoices(id);
      if (token !== generation.current) return;
      if (!validChoices(result, id, revision)) { setError("委托修订或期限已变化，请关闭后刷新关注清单。"); return; }
      setChoices(result);
    } catch { if (token === generation.current) setError("目前无法核对本机候选资料，请刷新或核对原委托状态。"); }
    finally { if (token === generation.current) setOperation("idle"); }
  };
  useEffect(() => {
    heading.current?.focus();
    void loadChoices();
    return () => { ++generation.current; if (saving.current) onSaving(false); };
  }, [id, revision]);

  const select = (key: keyof Selection, value: string) => {
    if (saving.current || ackAttempted.current) return;
    ++generation.current; setSelection(previous => ({...previous, [key]: value})); clearReviewed(); setError(""); setOperation("idle");
  };
  const request = (): NativeSignalReviewRequest | undefined => {
    if (ackAttempted.current || !choices || Date.parse(choices.until) <= Date.now() || !choices.intents.some(r => r.id === selection.intent) || !choices.signals.some(r => r.id === selection.signal) ||
        (selection.constraint && !choices.constraints.some(r => r.id === selection.constraint))) return undefined;
    return {id, revision, intent_id: selection.intent, signal_id: selection.signal, ...(selection.constraint ? {constraint_id: selection.constraint} : {})};
  };
  const reviewSelected = async () => {
    if (saving.current) return;
    const q = request();
    if (!q) { setError("所选资料或委托期限无效，请重新读取候选。"); return; }
    const token = ++generation.current;
    clearReviewed(); setError(""); setOperation("review");
    const [evidence, status] = await Promise.allSettled([desktop.reviewSignalNative(q), desktop.signalDecisionStatusNative(q)]);
    if (token !== generation.current) return;
    setOperation("idle");
    if (evidence.status !== "fulfilled" || !matchesReview(evidence.value, q)) {
      setError("所选资料无法核对或已经变化，请重新选择。"); return;
    }
    setReview(evidence.value);
    if (status.status !== "fulfilled" || !validDecision(status.value)) {
      setError("当前事件选择状态无法核对，不能预览或保存新选择。"); return;
    }
    setDecision(status.value);
  };
  const changeChoice = (value: NativeSignalDecisionChoice | "") => {
    if (saving.current) return;
    ++generation.current; closeDiscovery(); setChoice(value); if (value === "withdraw") setUntil(""); setPreview(undefined); setOperation("idle"); setError("");
  };
  const changeUntil = (value: string) => {
    if (saving.current) return;
    ++generation.current; closeDiscovery(); setUntil(value); setPreview(undefined); setOperation("idle"); setError("");
  };
  const canWithdraw = !!decision && decision.version > 0 && decision.state !== "withdrawn";
  const prepare = async () => {
    if (saving.current) return;
    const q = request();
    if (!q || !review || !matchesReview(review, q) || !decision || !choice || (choice === "withdraw" && !canWithdraw)) return;
    let absolute: string | undefined;
    if (choice !== "withdraw") {
      const at = Date.parse(until);
      const limit = Math.min(Date.parse(choices!.until), ...[review.original, review.intent, review.signal, review.constraint].filter(Boolean).map(r => Date.parse(r!.expires_at)));
      if (!Number.isFinite(at) || !Number.isFinite(limit) || at <= Date.now() || at > limit) { setError("请选择未来且不超过委托及所选资料有效期的截止时间。"); return; }
      absolute = new Date(at).toISOString();
    }
    const frozen: NativeSignalDecisionRequest = {...q, choice, expected_version: decision.version, ...(absolute ? {until: absolute} : {})};
    closeDiscovery(); const token = ++generation.current; setError(""); setPreview(undefined); setOperation("preview");
    try {
      const result = await desktop.decideSignalNative(frozen);
      if (token !== generation.current) return;
      if (!matchesPreview(result, frozen, false)) { setError("预览范围或版本不一致，不能确认。"); return; }
      setPreview({request: frozen, result});
    } catch { if (token === generation.current) setError("选择预览失败，请重新核对当前资料和版本。"); }
    finally { if (token === generation.current) setOperation("idle"); }
  };
  const confirm = async () => {
    if (!preview || saving.current || ackAttempted.current || operation !== "idle") return;
    const frozen = preview;
    if (frozen.request.choice !== "withdraw" && Date.parse(frozen.request.until ?? "") <= Date.now()) { setPreview(undefined); setError("预览期限已过，请重新核对。"); return; }
    closeDiscovery(); saving.current = true; onSaving(true);
    const token = ++generation.current; setPreview(undefined); setError(""); setOperation("save");
    const q = {...frozen.request, confirm: frozen.result.digest};
    try {
      const result = await desktop.decideSignalNative(q);
      if (token !== generation.current) return;
      if (!matchesPreview(result, q, true)) throw new Error("unverified receipt");
      if (result.choice === "follow_up" && Date.parse(result.until) > Date.now()) {
        // 已精确核验的保存回执可继续显示当前选择；跟进仍需单独预览与确认。
        setDecision({state: "active", version: result.version, choice: "follow_up", until: result.until});
        setChoice(""); setUntil(""); onSaved(result.version, true);
      } else onSaved(result.version);
    } catch {
      if (token === generation.current) {
        setDecision(undefined); setChoice(""); setUntil("");
        setError("保存结果尚不明确，请重新核对当前版本，不会自动重试。");
      }
    } finally {
      saving.current = false; onSaving(false);
      if (token === generation.current) setOperation("idle");
    }
  };
  const pendingSave = operation === "save" || externalBusy || discoverySending;
  // 期限过后保留已打开的回执查询范围，不能因父级重绘丢掉未知回执编号。
  // 子面板独立检查有效期限，已到期时只允许冷读既有回执。
  const followupSelection = review ? {id, revision, intent_id: selection.intent, signal_id: selection.signal, ...(selection.constraint ? {constraint_id: selection.constraint} : {})} : undefined;
  const followupLimit = choices && review && decision?.state === "active" && decision.choice === "follow_up" && followupSelection && matchesReview(review, followupSelection)
    ? Math.min(Date.parse(choices.until), Date.parse(decision.until), ...[review.original, review.intent, review.signal, review.constraint].filter(Boolean).map(r => Date.parse(r!.expires_at))) : NaN;
  const canFollowup = Number.isFinite(followupLimit);
  // 精确探索材料必须来自明确的意愿、约束、本次新信号和仍有效的继续核对决定。
  const canPreviewDiscovery = canFollowup && followupLimit > Date.now() && !!followupSelection?.constraint_id && !!review && !!decision &&
    !externalBusy && operation === "idle" && !choice && !preview;
  const discoveryKey = canPreviewDiscovery ? JSON.stringify([workspaceContext, sourceEpoch, id, revision, followupSelection!.intent_id,
    followupSelection!.constraint_id, followupSelection!.signal_id, review!.baseline_digest, review!.change?.digest, decision!.version, decision!.until, followupLimit]) : "";
  const discoveryOpen = !!discoveryKey && discoveryScope === discoveryKey;
  const sendOwner=useMemo(()=>Symbol("signal-discovery-send"),[discoveryKey,discoveryScope]);
  const activeOwner=useRef(sendOwner);activeOwner.current=sendOwner;
  const beginDiscoveryRun=(studyID:string,anchor:DiscoveryRunAnchor)=>{
    if(!mounted.current||activeOwner.current!==sendOwner||sendLease.current||saving.current||ackAttempted.current||!discoveryOpen||followupLimit<=Date.now()||!onBegin||!onResult||!onEnd||!onBegin(studyID,anchor))return false;
    sendLease.current={owner:sendOwner,id:studyID};saving.current=true;setDiscoverySending(true);return true;
  };
  const discoveryResult=(value:DiscoveryNativeRunView)=>{
    if(mounted.current&&activeOwner.current===sendOwner&&discoveryOpen&&followupLimit>Date.now())onResult?.(value);
  };
  const endDiscoveryRun=(studyID:string)=>{
    if(sendLease.current?.owner!==sendOwner||sendLease.current.id!==studyID)return;
    sendLease.current=undefined;saving.current=false;if(mounted.current)setDiscoverySending(false);onEnd?.(studyID);
  };

  useEffect(() => {
    if (!discoveryOpen) return;
    let timer: ReturnType<typeof setTimeout>;
    const check = () => {
      const remaining = followupLimit - Date.now();
      if (remaining <= 0) closeDiscovery();
      else timer = setTimeout(check, Math.min(remaining, 2_147_483_647));
    };
    check();
    return () => clearTimeout(timer);
  }, [discoveryOpen, followupLimit]);
  const openDiscovery = () => {
    if (!saving.current && !ackAttempted.current && canPreviewDiscovery && followupLimit > Date.now()) setDiscoveryScope(discoveryKey);
  };
  const nativeChangeSourceAvailable = desktop.nativeSignalChangeSourceAvailable?.() === true;
  const sourceConfirmAttempt = () => {
    if (ackAttempted.current) return;
    ++generation.current;
    setChoices(undefined); setSelection(blankSelection); clearReviewed(); setError("");
  };
  const nativeBaselineAvailable = desktop.nativeSignalBaselineAvailable?.() === true;
  const selectedSignal = choices?.signals.find(candidate=>candidate.id===selection.signal);
  const currentAckScope = selectedSignal && choices ? {signal:selectedSignal,until:choices.until} : undefined;
  const baselineScope = ackScope ?? currentAckScope;
  const baselineAttempt = () => {
    if (!currentAckScope || ackAttempted.current) return;
    // 先同步冻结旧修订操作，再清理其候选与决策，保留子控件的原记录范围和回执。
    ackAttempted.current = true;
    setAckScope(currentAckScope);
    ++generation.current;
    setChoices(undefined); setSelection(blankSelection); clearReviewed(); setError(""); setOperation("idle");
  };
  return <section className="ah-signal-panel" aria-labelledby="ah-signal-review-heading">
    <header><h2 ref={heading} tabIndex={-1} id="ah-signal-review-heading">核对公开信号：{title}</h2><button type="button" onClick={()=>{if(!saving.current)onClose();}} disabled={pendingSave}>关闭核对</button></header>
    <p className="ah-empty">修订 {revision} · 资料核对只读本机。仅在你明确点击来源读取时访问已绑定公开地址，不会自动发送模型、确认变化或执行任务。推进比较基准需另行明确确认。</p>
    {operation !== "idle" && <p role="status">{{choices:"正在读取候选…", review:"正在核对所选资料…", preview:"正在生成选择预览…", save:"正在保存一次事件选择…"}[operation]}</p>}
    {error && <p role="alert">{error}</p>}
    {!pendingSave && !ackScope && <button type="button" onClick={() => void loadChoices()} disabled={operation === "choices"}>重新读取候选</button>}
    {choices && <>
      <p className="ah-empty">委托有效期至 {choices.until}</p>
      {!choices.intents.length && <p>没有有效的意愿记录，请先在本机添加明确意愿。</p>}
      {!choices.constraints.length && <p>没有可选约束；不能据此假定没有限制。</p>}
      {!choices.signals.length && <p>没有本次变化后确认的同源新摘录。{nativeChangeSourceAvailable ? "请先在下方查看绑定公开来源，确认新摘录后重新读取候选。" : "当前客户端不支持严格的待审取材。请使用支持此能力的原生客户端。"} </p>}
      <div className="ah-signal-fields">
        <RecordPicker label="选择意愿" list={choices.intents} value={selection.intent} onChange={v => select("intent", v)} disabled={pendingSave} />
        <RecordPicker label="选择约束（可选）" list={choices.constraints} value={selection.constraint} onChange={v => select("constraint", v)} optional disabled={pendingSave} />
        <RecordPicker label="选择本次新信号" list={choices.signals} value={selection.signal} onChange={v => select("signal", v)} disabled={pendingSave} />
      </div>
      <button type="button" onClick={() => void reviewSelected()} disabled={!request() || pendingSave || operation === "review"}>核对所选资料</button>
    </>}
    {nativeChangeSourceAvailable && !ackScope && <BoundSignalSourcePanel key={sourceEpoch} id={id} revision={revision} disabled={operation !== "idle" || pendingSave || discoveryOpen}
      onBusy={externalSaving} onConfirmAttempt={sourceConfirmAttempt} onSaved={() => {}} />}
    {nativeBaselineAvailable && baselineScope && <SignalBaselineAckPanel key={`${id}:${revision}:${baselineScope.signal.id}`}
      id={id} revision={revision} selectedSignal={baselineScope.signal} until={baselineScope.until}
      disabled={operation!=="idle" || pendingSave || discoveryOpen || !!ackScope}
      onBusy={externalSaving} onAttempt={baselineAttempt} onSaved={()=>{}} />}
    {ackScope && <p>原修订已冻结。无论结果成功或尚待核对，请关闭后手动刷新今日关注，或在个人资料库中按原委托编号核对状态。不会自动刷新或撤回已经创建的待办和任务。</p>}
    {review && <div className="ah-signal-evidence">
      <h3>核对结果</h3>
      <dl><dt>用户意愿</dt><dd>{review.intent.text}</dd><dt>用户约束</dt><dd>{review.constraint?.text ?? "未选择约束，不等于没有约束。"}</dd>
        <dt>原绑定摘录</dt><dd>{review.original.text}<small>来源：{review.original.source} · {review.original.created_at}</small></dd>
        <dt>本次确认摘录</dt><dd>{review.signal.text}<small>来源：{review.signal.source} · {review.signal.created_at}</small></dd>
        <dt>评估</dt><dd>{review.assessment === "insufficient_evidence" ? "证据尚不足" : review.assessment}</dd>
        <dt>证据</dt><dd>{review.evidence}</dd><dt>下一步核对</dt><dd>{review.next_check}</dd></dl>
      {!!review.gaps.length && <><h4>证据缺口</h4><ul>{review.gaps.map((gap, i) => <li key={i}>{gap}</li>)}</ul></>}
    </div>}
    {review && decision && <div className="ah-signal-evidence">
      <h3>记录一次事件选择（可选）</h3>
      <p>当前选择：{stateLabels[decision.state]} · 版本 {decision.version}{decision.state === "active" && decision.choice ? ` · ${decisionLabels[decision.choice]} · 截止 ${decision.until}` : ""}</p>
      <label className="ah-signal-field">事件选择<select value={choice} onChange={e => changeChoice(e.target.value as NativeSignalDecisionChoice | "")} disabled={pendingSave}>
        <option value="">暂不决定</option>{(Object.keys(decisionLabels) as NativeSignalDecisionChoice[]).filter(k => k !== "withdraw" || canWithdraw).map(k => <option key={k} value={k}>{decisionLabels[k]}</option>)}
      </select></label>
      {choice && choice !== "withdraw" && <label className="ah-signal-field">选择截止时间（本机时区）<input type="datetime-local" value={until} onChange={e => changeUntil(e.target.value)} disabled={pendingSave} /></label>}
      <button type="button" onClick={() => void prepare()} disabled={!choice || (choice !== "withdraw" && !until) || operation !== "idle" || pendingSave}>预览事件选择</button>
      {preview && <div className="ah-signal-confirm"><strong>请确认这次记录</strong><p>{decisionLabels[preview.result.choice]} · 新版本 {preview.result.version}{preview.result.choice !== "withdraw" ? ` · 截止 ${preview.result.until}` : ""}</p>
        <p>仅记录这一事件选择，不确认变化、创建待办、调用模型或执行任务。</p>
        <button type="button" onClick={() => void confirm()} disabled={operation !== "idle" || pendingSave}>确认保存事件选择</button>
      </div>}
    </div>}
    {canFollowup && followupSelection && decision && <SignalFollowupPanel selection={followupSelection} decision={decision}
      key={`${followupSelection.intent_id}:${followupSelection.constraint_id || ""}:${followupSelection.signal_id}:${decision.version}`}
      validUntil={new Date(followupLimit).toISOString()} disabled={pendingSave || operation !== "idle" || !!choice || !!preview || discoveryOpen}
      onSaving={externalSaving} onSaved={receipt => onFollowupSaved?.(receipt)} />}
    {canPreviewDiscovery && !discoveryOpen && <button type="button" onClick={openDiscovery}>准备精确探索材料</button>}
    {discoveryOpen && followupSelection && review && decision && <div className="ah-signal-evidence">
      <button type="button" disabled={pendingSave} onClick={()=>{if(!saving.current)closeDiscovery();}}>关闭探索材料预览</button>
      <SelectedDiscoveryPreviewPanel key={discoveryKey} selection={followupSelection} review={review} decision={decision}
        validUntil={new Date(followupLimit).toISOString()} disabled={!canPreviewDiscovery}
        onBegin={onBegin?beginDiscoveryRun:undefined} onResult={onResult?discoveryResult:undefined} onEnd={onEnd?endDiscoveryRun:undefined}
        onStop={onStop} getStopState={getStopState}/>
    </div>}
  </section>;
}
