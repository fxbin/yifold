/** 显式选择五类探索材料并离线核对；本面板没有发送、保存或执行入口。 */
import { useEffect, useMemo, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import SelectedDiscoveryModelPlanPanel, {type DiscoveryRunCallbacks,type DiscoveryRunAnchor} from "./SelectedDiscoveryModelPlanPanel";
import type {
  DiscoveryEvidenceChoices, DiscoveryOfflinePreview, DiscoveryNativeRunView, NativeDiscoverySelectionChoicesRequest,
  NativeSelectedDiscoveryPreviewRequest, NativeSignalDecisionStatus, NativeSignalReview,
  NativeSignalReviewChoice, NativeSignalReviewRequest,
} from "../desktop/types";

type Props = {selection: NativeSignalReviewRequest; review: NativeSignalReview; decision: NativeSignalDecisionStatus; validUntil: string; disabled?: boolean}&DiscoveryRunCallbacks;
type Frozen = {scope: string; request: NativeSelectedDiscoveryPreviewRequest; view: DiscoveryOfflinePreview};
type Operation = "idle" | "choices" | "preview";
const mandateID = /^mandate_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const recordID = /^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const digest = /^sha256:[0-9a-f]{64}$/;
const trialName = /^[A-Za-z0-9_-]{1,48}$/;
const kinds = ["intent", "constraint", "case", "signal", "counterexample"] as const;
const labels = {intent:"用户意愿", constraint:"用户约束", case:"参考案例", signal:"本次确认摘录", counterexample:"反例"};
const baseTuple = (selection: NativeSignalReviewRequest, decision: NativeSignalDecisionStatus): NativeDiscoverySelectionChoicesRequest | undefined =>
  selection.constraint_id ? {id:selection.id, revision:selection.revision, intent_id:selection.intent_id, signal_id:selection.signal_id,
    constraint_id:selection.constraint_id, decision_version:decision.version} : undefined;
function endsAt(review: NativeSignalReview, decision: NativeSignalDecisionStatus, validUntil: string) {
  return Math.min(Date.parse(validUntil), Date.parse(decision.until), ...[review.intent,review.constraint,review.signal,review.original].map(r=>Date.parse(r?.expires_at??"")));
}
function validScope(q: NativeDiscoverySelectionChoicesRequest | undefined, review: NativeSignalReview, decision: NativeSignalDecisionStatus, validUntil: string, now=Date.now()) {
  if (!q || !mandateID.test(q.id) || !Number.isSafeInteger(q.revision) || q.revision<=0 || !Number.isSafeInteger(q.decision_version) || q.decision_version<=0 ||
      decision.state!=="active" || decision.choice!=="follow_up" || review.id!==q.id || review.revision!==q.revision) return false;
  const records=[review.intent,review.constraint,review.signal,review.original], ids=[q.intent_id,q.constraint_id,q.signal_id,review.original?.id];
  const want=["intent","constraint","signal","signal"];
  return new Set(ids).size===ids.length && records.every((r,i)=>!!r && r.id===ids[i] && recordID.test(r.id) && r.kind===want[i] &&
    typeof r.text==="string" && !!r.text && (r.source===undefined || typeof r.source==="string") && Date.parse(r.created_at)<=now && Date.parse(r.created_at)<Date.parse(r.expires_at)) &&
    endsAt(review,decision,validUntil)>now;
}
function matchesTuple(v: DiscoveryEvidenceChoices, q: NativeDiscoverySelectionChoicesRequest) {
  return v.id===q.id && v.revision===q.revision && v.intent_id===q.intent_id && v.constraint_id===q.constraint_id && v.signal_id===q.signal_id && v.decision_version===q.decision_version;
}
function validCandidate(r: NativeSignalReviewChoice, now: number) {
  return !!r && recordID.test(r.id) && typeof r.text==="string" && !!r.text && new TextEncoder().encode(r.text).byteLength<=512 &&
    (r.truncated===undefined || typeof r.truncated==="boolean") && Date.parse(r.created_at)<=now && Date.parse(r.expires_at)>now;
}
function validChoices(v: DiscoveryEvidenceChoices, q: NativeDiscoverySelectionChoicesRequest, review: NativeSignalReview, limit: number, now=Date.now()) {
  if (!v || !matchesTuple(v,q) || !Array.isArray(v.cases) || !Array.isArray(v.counterexamples) || v.cases.length+v.counterexamples.length>256 ||
      !(Date.parse(v.until)>now && Date.parse(v.until)<=limit)) return false;
  const ids=new Set([q.intent_id,q.constraint_id,q.signal_id,review.original.id]);
  for (const r of [...v.cases,...v.counterexamples]) {
    if (!validCandidate(r,now) || ids.has(r.id)) return false;
    ids.add(r.id);
  }
  return true;
}
function matchesPreview(v: DiscoveryOfflinePreview, q: NativeSelectedDiscoveryPreviewRequest, review: NativeSignalReview, cs: NativeSignalReviewChoice, co: NativeSignalReviewChoice) {
  if (!v || v.mandate_id!==q.id || v.revision!==q.revision || v.decision_version!==q.decision_version || !digest.test(v.input_digest) ||
      !digest.test(v.review_digest) || v.review_digest===v.input_digest || v.id!=="study_"+v.input_digest.slice(7) || v.input?.trial!==q.trial ||
      !Array.isArray(v.input.evidence) || v.input.evidence.length!==kinds.length) return false;
  const expected=[review.intent,review.constraint,cs,review.signal,co];
  const ids=[q.intent_id,q.constraint_id,q.case_id,q.signal_id,q.counterexample_id];
  if (new Set(ids).size!==5) return false;
  return v.input.evidence.every((e,i)=>{
    const r=expected[i];
    if (!r || !e || e.kind!==kinds[i] || e.id!==ids[i] || e.id!==r.id || typeof e.text!=="string" || !e.text ||
        (e.source!==undefined && typeof e.source!=="string") || e.recorded_at!==r.created_at) return false;
    if (i===2 || i===4) {
      const candidate=i===2?cs:co;
      return candidate.truncated ? e.text.startsWith(candidate.text) && e.text.length>candidate.text.length : e.text===candidate.text;
    }
    return "kind" in r && e.text===r.text && (e.source??"")===(r.source??"");
  });
}
function Picker({label,rows,value,disabled,onChange}:{label:string;rows:NativeSignalReviewChoice[];value:string;disabled:boolean;onChange:(v:string)=>void}) {
  return <label className="ah-signal-field">{label}<select value={value} disabled={disabled || !rows.length} onChange={e=>onChange(e.target.value)}>
    <option value="">请明确选择</option>
    {rows.map(r=><option key={r.id} value={r.id}>{r.text}{r.truncated?"…（核对完整材料时显示全文）":""} · {r.created_at} · {r.id}</option>)}
  </select></label>;
}

export default function SelectedDiscoveryPreviewPanel({selection,review,decision,validUntil,disabled=false,onBegin,onResult,onEnd,onStop,getStopState}:Props) {
  const q=baseTuple(selection,decision);
  // 内容和有效期也属于范围；相同编号却不同材料不能复用旧稿。
  const scope=JSON.stringify([q,decision.state,decision.choice,decision.until,validUntil,review.id,review.revision,review.intent,review.constraint,review.signal,review.original,disabled]);
  const latest=useRef(scope); latest.current=scope;
  const generation=useRef(0), busy=useRef<Operation>("idle");
  const [operation,setOperation]=useState<Operation>("idle");
  const [choices,setChoices]=useState<{scope:string;value:DiscoveryEvidenceChoices}>();
  const [caseID,setCaseID]=useState("");
  const [counterID,setCounterID]=useState("");
  const [trial,setTrial]=useState("");
  const [preview,setPreview]=useState<Frozen>();
  const [error,setError]=useState("");
  const [clock,setClock]=useState(0);
  const now=Date.now();
  const limit=endsAt(review,decision,validUntil);
  const active=!disabled && validScope(q,review,decision,validUntil,now);
  const current=choices?.scope===scope && q && active && validChoices(choices.value,q,review,limit,now) ? choices.value : undefined;
  const cs=current?.cases.find(r=>r.id===caseID), co=current?.counterexamples.find(r=>r.id===counterID);
  const shown=active && current && cs && co && trialName.test(trial) && preview?.scope===scope && preview.request.case_id===caseID && preview.request.counterexample_id===counterID && preview.request.trial===trial ? preview.view : undefined;
  const canPreview=!!(active && current && cs && co && trialName.test(trial));
  const mounted=useRef(true), sendLease=useRef<{owner:symbol;id:string}>();
  const [sending,setSending]=useState(false);
  const sendOwner=useMemo(()=>Symbol("selected-material-send"),[scope,preview,shown]);
  const activeOwner=useRef(sendOwner);activeOwner.current=sendOwner;
  useEffect(()=>{mounted.current=true;return()=>{mounted.current=false;};},[]);
  const begin=(studyID:string,anchor:DiscoveryRunAnchor)=>{
    if(!mounted.current||activeOwner.current!==sendOwner||sendLease.current||busy.current!=="idle"||!shown||shown.id!==studyID||!q||!current||!validScope(q,review,decision,validUntil)||!validChoices(current,q,review,limit)||!onBegin||!onResult||!onEnd||anchor.study_id!==studyID||anchor.input_digest!==shown.input_digest||anchor.review_digest!==shown.review_digest||!onBegin(studyID,anchor))return false;
    sendLease.current={owner:sendOwner,id:studyID};setSending(true);return true;
  };
  const result=(value:DiscoveryNativeRunView)=>{
    if(mounted.current&&activeOwner.current===sendOwner&&shown?.id===value.study_id&&q&&current&&validScope(q,review,decision,validUntil)&&validChoices(current,q,review,limit))onResult?.(value);
  };
  const end=(studyID:string)=>{
    if(sendLease.current?.owner!==sendOwner||sendLease.current.id!==studyID)return;
    sendLease.current=undefined;if(mounted.current)setSending(false);onEnd?.(studyID);
  };

  useEffect(()=>{
    ++generation.current; busy.current="idle"; setOperation("idle"); setChoices(undefined); setCaseID(""); setCounterID(""); setTrial(""); setPreview(undefined); setError("");
    return ()=>{++generation.current;};
  },[scope]);
  // 临界过期后及时隐藏材料；计时仅重绘，不发起任何请求。候选中任一过期使本次列表需重新手动读取。
  const deadline=Math.min(limit,Date.parse(choices?.value.until??validUntil),...(choices?.value.cases??[]).map(r=>Date.parse(r.expires_at)),...(choices?.value.counterexamples??[]).map(r=>Date.parse(r.expires_at)));
  useEffect(()=>{
    if (!Number.isFinite(deadline) || deadline<=Date.now()) return;
    const timer=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,deadline-Date.now()+1)));
    return ()=>clearTimeout(timer);
  },[deadline,clock]);
  const still=(token:number)=>token===generation.current && latest.current===scope;
  const readChoices=async()=>{
    if (disabled || sendLease.current || busy.current!=="idle" || !q || !validScope(q,review,decision,validUntil)) return;
    const token=++generation.current;
    busy.current="choices"; setOperation("choices"); setChoices(undefined); setCaseID(""); setCounterID(""); setTrial(""); setPreview(undefined); setError("");
    try {
      const result=await desktop.readSelectedDiscoveryChoicesNative(q);
      if (!still(token)) return;
      if (!validScope(q,review,decision,validUntil) || !validChoices(result,q,review,limit)) {setError("候选范围、决定版本或有效期不一致，请重新核对。"); return;}
      setChoices({scope,value:result});
    } catch {if(still(token)) setError("无法读取本机探索候选，请先核对当前决定及资料。");}
    finally {if(still(token)){busy.current="idle";setOperation("idle");}}
  };
  const edit=(setter:(v:string)=>void,value:string)=>{
    if (!active || !current || sendLease.current || busy.current==="choices") return;
    ++generation.current; busy.current="idle";setOperation("idle");setter(value);setPreview(undefined);setError("");
  };
  const prepare=async()=>{
    if (disabled || sendLease.current || busy.current!=="idle" || !q || !current || !cs || !co || !trialName.test(trial) ||
        !validScope(q,review,decision,validUntil) || !validChoices(current,q,review,limit)) return;
    const request:NativeSelectedDiscoveryPreviewRequest={...q,trial,case_id:cs.id,counterexample_id:co.id};
    const token=++generation.current;
    busy.current="preview";setOperation("preview");setPreview(undefined);setError("");
    try {
      const result=await desktop.previewSelectedDiscoveryNative(request);
      if(!still(token)) return;
      if(!validScope(q,review,decision,validUntil) || !validChoices(current,q,review,limit) || !matchesPreview(result,request,review,cs,co)) {setError("完整材料与明确选择、版本或有效期不一致，请重新核对。");return;}
      setPreview({scope,request,view:result});
    } catch {if(still(token)) setError("无法生成离线材料预览，请重新核对当前决定与所选资料。");}
    finally {if(still(token)){busy.current="idle";setOperation("idle");}}
  };
  return <section className="ah-signal-evidence" aria-label="离线探索材料预览">
    <h3>核对探索材料（离线）</h3>
    <p>仅核对五类用户所选材料，不写记录、不联网、不向模型发送，不执行任务。候选与来源均未独立核实。</p>
    {!active && !disabled && <p>须有当前有效的继续核对决定，并明确选择意愿、约束和本次新信号。</p>}
    {q && <p>委托 {q.id} · 修订 {q.revision} · 决定版本 {q.decision_version}</p>}
    <button type="button" onClick={()=>void readChoices()} disabled={!active || operation!=="idle" || sending}>读取探索候选</button>
    {operation!=="idle" && <p role="status">{operation==="choices"?"正在离线读取候选…":"正在离线核对完整五类材料…"}</p>}
    {error && <p role="alert">{error}</p>}
    {active && choices && !current && <p>候选已失效，请手动重新读取候选。</p>}
    {current && <>
      <p>候选有效范围至 {current.until}；请选择明确记录，不默认最新。</p>
      {!current.cases.length && <p>没有有效案例候选，请先明确补充资料。</p>}
      {!current.counterexamples.length && <p>没有有效反例候选，请先明确补充资料。</p>}
      <div className="ah-signal-fields">
        <Picker label="选择参考案例" rows={current.cases} value={caseID} disabled={!active || sending} onChange={v=>edit(setCaseID,v)} />
        <Picker label="选择反例" rows={current.counterexamples} value={counterID} disabled={!active || sending} onChange={v=>edit(setCounterID,v)} />
        <label className="ah-signal-field">探索试验名<input type="text" value={trial} onChange={e=>edit(setTrial,e.target.value)} disabled={!active || sending} maxLength={48}/></label>
      </div>
      <p>试验名只接受 1–48 位字母、数字、下划线或连字符。</p>
      <button type="button" onClick={()=>void prepare()} disabled={!canPreview || operation!=="idle" || sending}>预览完整探索材料</button>
    </>}
    {shown && <div className="ah-signal-confirm">
      <h4>本机完整探索材料</h4><p>试验 {shown.input.trial} · 材料编号 {shown.id}。只读核对，仍无发送或执行授权。</p>
      <dl>{shown.input.evidence.map((e,i)=><div key={e.id}><dt>{labels[kinds[i]]}</dt><dd style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{e.text}<small>引用：{e.id}</small><small>来源：{e.source||"未提供"}</small><small>记录时间：{e.recorded_at}（不表示外部事件发生时间）</small></dd></div>)}</dl>
      <dl><dt>材料摘要（只读）</dt><dd style={{overflowWrap:"anywhere"}}>{shown.input_digest}</dd><dt>核对摘要（非发送授权）</dt><dd style={{overflowWrap:"anywhere"}}>{shown.review_digest}</dd></dl>
      <p>材料摘要仅标识本次输入；独立核对摘要不能替代发送确认。本次离线核对不发送。任何发送仍需独立明确授权。</p>
      {preview && Number.isFinite(deadline) && deadline > now && <SelectedDiscoveryModelPlanPanel
        key={JSON.stringify([preview.request,shown.input_digest,shown.review_digest,deadline])} request={preview.request} preview={shown}
        validUntil={new Date(deadline).toISOString()} disabled={!active || operation!=="idle"}
        onBegin={onBegin?begin:undefined} onResult={onResult?result:undefined} onEnd={onEnd?end:undefined}
        onStop={onStop} getStopState={getStopState}/>}
    </div>}
  </section>;
}
