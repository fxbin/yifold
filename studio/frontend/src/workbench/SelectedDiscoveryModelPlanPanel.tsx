/** 只核对已选探索材料对应的本机连接、预算和在档准入；没有发送、联网或探测入口。 */
import { useEffect, useMemo, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import SelectedDiscoveryConsentPanel from "./SelectedDiscoveryConsentPanel";
import type { DiscoveryOfflinePreview, DiscoverySendPlan, DiscoveryNativeRunView, NativeDiscoverySendPlanRequest, NativeSelectedDiscoveryPreviewRequest } from "../desktop/types";

export type DiscoveryRunAnchor={study_id:string;input_digest:string;review_digest:string;plan_review_digest:string;stage_caps?:Array<{input:number;output:number}>};
export type DiscoveryStopState="requesting"|"stop_requested"|"not_running"|"unknown";
export type DiscoveryRunCallbacks={onBegin?:(studyID:string,anchor:DiscoveryRunAnchor)=>boolean;onResult?:(view:DiscoveryNativeRunView)=>void;onEnd?:(studyID:string)=>void;
  onStop?:(studyID:string,planReviewDigest:string)=>void;getStopState?:(studyID:string)=>DiscoveryStopState|undefined};
type Props={request:NativeSelectedDiscoveryPreviewRequest;preview:DiscoveryOfflinePreview;validUntil:string;disabled?:boolean}&DiscoveryRunCallbacks;
const hash=/^sha256:[0-9a-f]{64}$/;
const mandate=/^mandate_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const item=/^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const kinds=["intent","constraint","case","signal","counterexample"];
const roles=["discovery-planner","discovery-reviewer"];
const roleNames=["提案角色","独立审查角色"];
const reasons:Record<string,string>={missing_connector:"没有用户级模型连接配置",invalid_connector:"用户级连接配置不可核对或不安全",invalid_budget:"两阶段预算无效",admission_required:"该连接缺少有效准入或已被拒绝",admission_invalid:"本机准入记录无法核对"};
const admissions:Record<string,string>={admitted:"在档准入有效",missing:"没有匹配准入记录",rejected:"在档准入为拒绝",invalid:"准入记录无效"};
const protocols=new Set(["openai-chat-completions","anthropic-messages","openai-responses","gemini-generate-content"]);
const has=(o:Record<string,string>,k:unknown):k is string=>typeof k==="string" && Object.prototype.hasOwnProperty.call(o,k);
const positive=(n:unknown):n is number=>typeof n==="number" && Number.isSafeInteger(n) && n>0;
const cost=(n:unknown):n is number=>typeof n==="number" && Number.isFinite(n) && n>=0;
const safeName=(s:unknown):s is string=>typeof s==="string" && !!s && new TextEncoder().encode(s).byteLength<=256 && s.trim()===s && !/[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u.test(s);
const duration=(s:unknown):s is string=>typeof s==="string" && s.length<=64 && /^(?:\d+(?:\.\d+)?(?:h|m|s|ms|us|µs|μs|ns))+$/.test(s) && /[1-9]/.test(s);
function safeOrigin(value:unknown):value is string {
  if (!safeName(value) || !/^https?:\/\/[^\s\\/?#@]+$/i.test(value)) return false;
  try {const u=new URL(value);return (u.protocol==="https:" || u.protocol==="http:") && !!u.hostname && !u.username && !u.password && u.pathname==="/" && !u.search && !u.hash;}
  catch{return false;}
}
function validScope(q:NativeSelectedDiscoveryPreviewRequest,v:DiscoveryOfflinePreview,validUntil:string){
  const ids=[q.intent_id,q.constraint_id,q.case_id,q.signal_id,q.counterexample_id];
  return mandate.test(q.id) && positive(q.revision) && positive(q.decision_version) && ids.every(id=>item.test(id)) && new Set(ids).size===ids.length &&
    /^[A-Za-z0-9_-]{1,48}$/.test(q.trial) && v.mandate_id===q.id && v.revision===q.revision && v.decision_version===q.decision_version &&
    hash.test(v.input_digest) && hash.test(v.review_digest) && v.input_digest!==v.review_digest && v.id==="study_"+v.input_digest.slice(7) && v.input?.trial===q.trial &&
    Array.isArray(v.input.evidence) && v.input.evidence.length===5 && v.input.evidence.every((r,i)=>r.id===ids[i] && r.kind===kinds[i]) && Date.parse(validUntil)>Date.now();
}
function connection(v:DiscoverySendPlan) {
  return v.connector_configured && safeName(v.provider_id) && safeName(v.model) && !!v.protocol && protocols.has(v.protocol) && safeOrigin(v.endpoint_origin) && !!v.endpoint_digest && hash.test(v.endpoint_digest);
}
function noConnection(v:DiscoverySendPlan){return !v.provider_id && !v.model && !v.protocol && !v.endpoint_origin && !v.endpoint_digest;}
function validStages(v:DiscoverySendPlan) {
  if (v.stages.length!==2 || !duration(v.outer_max_wall_time)) return false;
  for (let i=0;i<2;i++) {
    const s=v.stages[i];
    if (!s || s.role_id!==roles[i] || s.max_turns!==1 || s.tools!==0 || !positive(s.input_token_budget) || !positive(s.output_token_budget) || !positive(s.effective_output_cap) || !duration(s.max_wall_time) || !cost(s.max_cost_usd)) return false;
    const cap=s.generation_max_output_tokens;
    if (cap!==undefined && cap!==0 && !positive(cap)) return false;
    if (s.effective_output_cap!==Math.min(s.output_token_budget,cap||s.output_token_budget)) return false;
  }
  return positive(v.total_input_token_budget) && v.total_input_token_budget===v.stages.reduce((sum,s)=>sum+s.input_token_budget,0) &&
    positive(v.total_output_token_budget) && v.total_output_token_budget===v.stages.reduce((sum,s)=>sum+s.output_token_budget,0) &&
    positive(v.total_effective_output_cap) && v.total_effective_output_cap===v.stages.reduce((sum,s)=>sum+s.effective_output_cap,0) &&
    cost(v.total_max_cost_usd) && v.total_max_cost_usd===v.stages.reduce((sum,s)=>sum+s.max_cost_usd,0);
}
function matchesPlan(v:DiscoverySendPlan,q:NativeDiscoverySendPlanRequest,p:DiscoveryOfflinePreview){
  if (!v || v.id!==p.id || v.mandate_id!==q.id || v.revision!==q.revision || v.decision_version!==q.decision_version || v.input_digest!==q.input_digest || v.review_digest!==q.review_digest ||
      v.credential_status!=="not_checked" || typeof v.connector_configured!=="boolean" || !Array.isArray(v.stages)) return false;
  if (v.status==="blocked") {
    if (v.plan_review_digest || !has(reasons,v.reason)) return false;
    if (v.reason==="missing_connector" || v.reason==="invalid_connector") return !v.connector_configured && noConnection(v) && !v.stages.length && !v.admission_mode && !v.admission_state && !v.total_input_token_budget && !v.total_output_token_budget && !v.total_effective_output_cap && !v.outer_max_wall_time && v.total_max_cost_usd===0;
    if (v.reason==="invalid_budget") return connection(v) && !v.stages.length && !v.admission_mode && !v.admission_state && !v.total_input_token_budget && !v.total_output_token_budget && !v.total_effective_output_cap && !v.outer_max_wall_time && v.total_max_cost_usd===0;
  } else if (v.status!=="reviewable" || v.reason || !v.plan_review_digest || !hash.test(v.plan_review_digest) || [p.input_digest,p.review_digest,v.endpoint_digest].includes(v.plan_review_digest)) return false;
  if (!connection(v) || !validStages(v) || (v.admission_mode!=="required" && v.admission_mode!=="optional") || !has(admissions,v.admission_state)) return false;
  return v.status==="reviewable" ? v.admission_state==="admitted" :
    v.reason==="admission_invalid" ? v.admission_state==="invalid" : v.reason==="admission_required" && (v.admission_state==="missing" || v.admission_state==="rejected");
}
const costLabel=(value:number)=>value===0?"未设置美元上限（不代表免费）":`${value} USD`;

export default function SelectedDiscoveryModelPlanPanel({request,preview,validUntil,disabled=false,onBegin,onResult,onEnd,onStop,getStopState}:Props){
  const q:NativeDiscoverySendPlanRequest={id:request.id,revision:request.revision,intent_id:request.intent_id,signal_id:request.signal_id,constraint_id:request.constraint_id,decision_version:request.decision_version,case_id:request.case_id,counterexample_id:request.counterexample_id,trial:request.trial,input_digest:preview.input_digest,review_digest:preview.review_digest};
  const scope=JSON.stringify([q,preview,validUntil,disabled]);const latest=useRef(scope);latest.current=scope;
  const generation=useRef(0), busy=useRef(false);
  const [loading,setLoading]=useState(false), [error,setError]=useState("");
  const [plan,setPlan]=useState<{scope:string;view:DiscoverySendPlan}>();const [clock,setClock]=useState(0);
  const active=!disabled && validScope(request,preview,validUntil);
  const current=active && plan?.scope===scope ? plan.view : undefined;
  const mounted=useRef(true), sendLease=useRef<{owner:symbol;id:string}>();
  const [sending,setSending]=useState(false);
  const sendOwner=useMemo(()=>Symbol("model-plan-send"),[scope,current?.plan_review_digest]);
  const activeOwner=useRef(sendOwner);activeOwner.current=sendOwner;
  useEffect(()=>{mounted.current=true;return()=>{mounted.current=false;};},[]);
  const begin=(studyID:string)=>{
    if(!mounted.current||activeOwner.current!==sendOwner||sendLease.current||busy.current||!validScope(request,preview,validUntil)||!current||current.status!=="reviewable"||studyID!==preview.id||!onBegin||!onResult||!onEnd||!current.plan_review_digest||!onBegin(studyID,{study_id:studyID,input_digest:preview.input_digest,review_digest:preview.review_digest,plan_review_digest:current.plan_review_digest,stage_caps:current.stages.map(s=>({input:s.input_token_budget,output:s.effective_output_cap}))}))return false;
    sendLease.current={owner:sendOwner,id:studyID};setSending(true);return true;
  };
  const result=(value:DiscoveryNativeRunView)=>{
    if(!mounted.current||activeOwner.current!==sendOwner||!current||value.study_id!==preview.id||!validScope(request,preview,validUntil))return;
    // 子回执已按原发送计划校验；只允许当前计划/材料范围上报。
    onResult?.(value);
  };
  const end=(studyID:string)=>{
    if(sendLease.current?.owner!==sendOwner||sendLease.current.id!==studyID)return;
    sendLease.current=undefined;if(mounted.current)setSending(false);onEnd?.(studyID);
  };

  useEffect(()=>{++generation.current;busy.current=false;setLoading(false);setError("");setPlan(undefined);return()=>{++generation.current;};},[scope]);
  useEffect(()=>{const until=Date.parse(validUntil);if(!Number.isFinite(until)||until<=Date.now())return;const timer=setTimeout(()=>setClock(n=>n+1),Math.min(2147483647,Math.max(1,until-Date.now()+1)));return()=>clearTimeout(timer);},[validUntil,clock]);
  const read=async()=>{
    if(disabled || sendLease.current || busy.current || !validScope(request,preview,validUntil)) return;
    const token=++generation.current;const still=()=>token===generation.current && latest.current===scope;
    busy.current=true;setLoading(true);setPlan(undefined);setError("");
    try {
      const result=await desktop.reviewSelectedDiscoverySendPlanNative(q);
      if(!still())return;
      if(!validScope(request,preview,validUntil) || !matchesPlan(result,q,preview)){setError("本机计划范围、预算或准入状态无法核对，请重新核对所选材料。");return;}
      setPlan({scope,view:result});
    } catch {if(still())setError("无法核对本机发送计划，请重新核对当前材料与本机连接配置。");}
    finally{if(still()){busy.current=false;setLoading(false);}}
  };
  return <section className="ah-signal-evidence" aria-label="模型发送计划只读核对">
    <h4>核对模型发送计划（不发送）</h4><p>只读当前用户级连接和在档准入，不读取凭据、不探测模型、不建立运行。任何模型发送仍需另行明确授权。</p>
    <button type="button" disabled={!active || loading || sending} onClick={()=>void read()}>核对模型发送计划（本机只读）</button>
    {!active && !disabled && <p>当前材料或有效期限已失效，请重新核对五类材料。</p>}
    {loading && <p role="status">正在核对本机配置、预算与准入…</p>}{error && <p role="alert">{error}</p>}
    {current && <div className="ah-signal-confirm">
      <h4>本机模型发送计划</h4>
      <p>{current.status==="reviewable"?"本机计划可供核对，不代表模型可用或已获发送授权。":"当前本机计划有阻断项，不能作为发送计划。"}</p>
      {current.status==="blocked" && current.reason && <p>{reasons[current.reason]}</p>}
      <p>凭据状态：未检查（不表示存在或有效）。</p>
      {connection(current) && <dl>
        <dt>用户级连接标识</dt><dd>{current.provider_id}</dd><dt>模型</dt><dd>{current.model}</dd><dt>模型协议</dt><dd>{current.protocol}</dd>
        <dt>连接目标（安全来源标识）</dt><dd style={{overflowWrap:"anywhere"}}>{current.endpoint_origin}<small>{current.endpoint_digest}</small></dd>
      </dl>}
      {has(admissions,current.admission_state) && <p>在档准入：{admissions[current.admission_state]} · 模式 {current.admission_mode==="required"?"必需":"可选"}。仅本机静态核对，未测试实际连接。</p>}
      {current.stages.length===2 && <>
        <p>仅计划先后两次独立角色请求；审查材料包含结构核验通过的提案。无工具调用、无任务执行。</p>
        {current.stages.map((s,i)=><dl key={s.role_id}>
          <dt>{roleNames[i]}</dt><dd>{s.role_id} · 1 轮 · 0 工具</dd>
          <dt>单阶段输入 / 输出 Token 预算</dt><dd>{s.input_token_budget} / {s.output_token_budget}</dd>
          <dt>模型生成参数上限</dt><dd>{s.generation_max_output_tokens||"未单独设置"}</dd><dt>实际单阶段有效输出上限</dt><dd>{s.effective_output_cap} Token</dd>
          <dt>阶段时限</dt><dd>{s.max_wall_time}</dd><dt>阶段费用上限</dt><dd>{costLabel(s.max_cost_usd)}</dd>
        </dl>)}
        <dl><dt>累计输入 / 输出 Token 预算</dt><dd>{current.total_input_token_budget} / {current.total_output_token_budget}</dd>
          <dt>累计有效输出上限</dt><dd>{current.total_effective_output_cap} Token</dd><dt>总体时限</dt><dd>{current.outer_max_wall_time}</dd><dt>累计费用上限</dt><dd>{costLabel(current.total_max_cost_usd)}</dd></dl>
        <p>预算是上限，不是实际用量或产生的费用。</p>
      </>}
      {current.plan_review_digest && <dl><dt>发送计划核对摘要（不授权发送）</dt><dd style={{overflowWrap:"anywhere"}}>{current.plan_review_digest}</dd></dl>}
      <p>本机计划核对不进行模型发送、连接测试或凭据检查。实际发送仅可通过下方独立授权确认。</p>
      {current.status==="reviewable"&&onBegin&&onResult&&onEnd&&typeof desktop.nativeSelectedDiscoveryRunAvailable==="function"&&desktop.nativeSelectedDiscoveryRunAvailable()&&
        <SelectedDiscoveryConsentPanel key={current.plan_review_digest} request={request} preview={preview} plan={current} validUntil={validUntil}
          disabled={!active||loading} onBegin={begin} onResult={result} onEnd={end}
          onStop={onStop} stopState={getStopState?.(preview.id)}/>}

    </div>}
  </section>;
}
