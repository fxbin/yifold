/** 用户级模型连接诊断：独立合成计划、明确一次发送、同号回执冷查；绝不自动准入。 */
import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {AssistantProbePlan,AssistantProbeReceipt} from "../desktop/types";
import AssistantUserSetupPanel from "./AssistantUserSetupPanel";

type Props={disabled?:boolean;onBusyChange?:(value:boolean)=>void;canStart?:()=>boolean;onLocateAdmission?:(probeId:string)=>void};
type Attempt={probe_id:string;preview_digest?:string;perInput?:number;perOutput?:number};
type Operation="idle"|"preview"|"confirm"|"lookup";
const idPattern=/^probe_[0-9a-f]{32}$/;
const digest=/^sha256:[0-9a-f]{64}$/;
const protocols=new Set(["openai-chat-completions","anthropic-messages","openai-responses","gemini-generate-content"]);
const reasons:Record<string,string>={missing_connector:"没有用户级模型连接配置",invalid_connector:"用户级连接配置无效或不安全",invalid_budget:"合成探测预算无效",pricing_unavailable:"配置费用上限但缺少有效模型计价",insufficient_budget:"现有预算不足以安全完成合成探测"};
const positive=(n:unknown):n is number=>typeof n==="number"&&Number.isSafeInteger(n)&&n>0;
const natural=(n:unknown):n is number=>typeof n==="number"&&Number.isSafeInteger(n)&&n>=0;
const cost=(n:unknown):n is number=>typeof n==="number"&&Number.isFinite(n)&&n>=0;
const label=(s:unknown):s is string=>typeof s==="string"&&!!s&&new TextEncoder().encode(s).byteLength<=256&&s.trim()===s&&!/[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u.test(s);
function origin(s:unknown):s is string {if(!label(s)||!/^https?:\/\/[^\s\\/?#@]+$/i.test(s))return false;try{const u=new URL(s);const loopback=u.hostname==="localhost"||u.hostname==="[::1]"||/^127(?:\.[0-9]{1,3}){3}$/.test(u.hostname);return !!u.hostname&&!u.username&&!u.password&&u.pathname==="/"&&!u.search&&!u.hash&&(u.protocol==="https:"||(u.protocol==="http:"&&loopback));}catch{return false;}}
function safeTarget(p:AssistantProbePlan){return label(p.provider_id)&&label(p.model)&&!!p.protocol&&protocols.has(p.protocol)&&origin(p.endpoint_origin)&&!!p.endpoint_identity&&digest.test(p.endpoint_identity);}
function noTarget(p:AssistantProbePlan){return !p.provider_id&&!p.model&&!p.protocol&&!p.endpoint_origin&&!p.endpoint_identity;}
function validPlan(p:AssistantProbePlan){
  if(!p||!idPattern.test(p.probe_id)||p.credential_status!=="not_checked"||!cost(p.total_max_cost_usd))return false;
  if(p.status==="blocked")return !p.preview_digest&&!!p.reason&&Object.prototype.hasOwnProperty.call(reasons,p.reason)&&
    ((p.reason==="missing_connector"||p.reason==="invalid_connector")?noTarget(p):safeTarget(p))&&p.max_requests===0&&p.per_request_max_output_tokens===0&&p.total_max_output_tokens===0&&p.per_request_max_input_tokens===0&&p.total_max_input_tokens===0&&p.max_wall_seconds===0&&p.total_max_cost_usd===0;
  return p.status==="reviewable"&&!p.reason&&!!p.preview_digest&&digest.test(p.preview_digest)&&p.preview_digest!==p.endpoint_identity&&safeTarget(p)&&p.max_requests===2&&
    positive(p.per_request_max_output_tokens)&&positive(p.total_max_output_tokens)&&p.total_max_output_tokens===p.per_request_max_output_tokens*2&&p.total_max_output_tokens<=2048&&
    positive(p.per_request_max_input_tokens)&&positive(p.total_max_input_tokens)&&p.total_max_input_tokens===p.per_request_max_input_tokens*2&&p.total_max_input_tokens<=8192&&positive(p.max_wall_seconds)&&p.max_wall_seconds<=180;
}
function validReceipt(v:AssistantProbeReceipt,a:Attempt,direct:boolean){
  if(!v||v.probe_id!==a.probe_id||!natural(v.reserved_legs)||v.reserved_legs>2||typeof v.preview_digest!=="string")return false;
  if(v.state==="not_started")return !direct&&!v.preview_digest&&v.reserved_legs===0&&!v.observation;
  if(v.state==="unconfirmed")return !v.observation&&(!v.preview_digest&&!direct||digest.test(v.preview_digest)&&(!a.preview_digest||v.preview_digest===a.preview_digest));
  if((v.state!=="completed"&&v.state!=="failed")||!digest.test(v.preview_digest)||(a.preview_digest&&v.preview_digest!==a.preview_digest))return false;
  const o=v.observation;
  if(!o)return false;
  if(!["pass","fail","inconclusive"].includes(o.result)||!natural(o.request_count)||o.request_count>v.reserved_legs||!Array.isArray(o.legs)||o.legs.length>o.request_count||
      (o.evidence_fingerprint!==undefined&&o.evidence_fingerprint!==""&&!digest.test(o.evidence_fingerprint)))return false;
  if(!o.legs.every((l,i)=>!!l&&positive(l.request)&&l.request<=o.request_count&&l.request>(i?o.legs[i-1].request:0)&&typeof l.usage_known==="boolean"&&natural(l.input_tokens)&&natural(l.output_tokens)&&natural(l.total_tokens)&&l.input_tokens===l.total_tokens-l.output_tokens&&(l.usage_known||l.total_tokens===0)))return false;
  return v.state==="completed"?o.result==="pass"&&v.reserved_legs===2&&o.request_count===2&&o.legs.length===2&&o.legs.every(l=>l.usage_known&&l.input_tokens<=(a.perInput??4096)&&l.output_tokens<=(a.perOutput??1024))&&!!o.evidence_fingerprint&&digest.test(o.evidence_fingerprint):o.result!=="pass";
}
// 导航只是定位，不替代服务端对原配置/证据的独立准入核验。
function canLocateReceipt(v:AssistantProbeReceipt|undefined,a:Attempt|undefined){
  const exactDigest=(s:unknown)=>typeof s==="string"&&digest.exec(s)?.[0]===s&&s!=="sha256:"+"0".repeat(64);
  return !!v&&!!a&&idPattern.exec(v.probe_id)?.[0]===v.probe_id&&validReceipt(v,a,false)&&v.state==="completed"&&
    exactDigest(v.preview_digest)&&exactDigest(v.observation?.evidence_fingerprint)&&v.preview_digest!==v.observation?.evidence_fingerprint&&
    v.observation?.legs.every((l,i)=>l.request===i+1&&l.usage_known&&positive(l.input_tokens)&&positive(l.output_tokens))===true;
}
const unknown=(v:AssistantProbeReceipt|undefined)=>!v||v.state==="unconfirmed"||v.state==="not_started";
function Receipt({receipt,onboarding=false}:{receipt:AssistantProbeReceipt;onboarding?:boolean}){
  const o=receipt.observation;
  return <div className="ah-signal-confirm">
    <h4>合成探测回执</h4><p>回执编号：{receipt.probe_id}</p>
    {receipt.preview_digest&&<p style={{overflowWrap:"anywhere"}}>原计划摘要：{receipt.preview_digest}</p>}
    <p>{receipt.state==="not_started"?"该编号未查到本机领取记录，不能据此确定网络请求或账单结果。":receipt.state==="unconfirmed"?"本机探测结果尚未明确；不会重新发送原编号。":receipt.state==="completed"?(onboarding?"合成探测通过；此回执不等于准入决定。":"合成探测通过，仍未进行准入决定。"):"合成探测记录未通过或未完成，不表示没有消耗额度。"}</p>
    <p>持久发送意图：{receipt.reserved_legs} / 2（本机保留的意图，不等于实际发送或计费次数）。</p>
    {o&&<><p>本机下游请求观察次数：{o.request_count} / 2（不是账单次数）。</p>
      <p>观察结论：{o.result==="pass"?"通过":o.result==="fail"?"未通过":"不确定"}</p>
      {o.legs.map(l=><p key={l.request}>第 {l.request} 程：{l.usage_known?`观察用量 输入 ${l.input_tokens} / 输出 ${l.output_tokens} / 合计 ${l.total_tokens} Token`:"用量未知，不将其计为零。"}</p>)}
      {o.evidence_fingerprint&&<p style={{overflowWrap:"anywhere"}}>本地证据摘要（并非准入决定）：{o.evidence_fingerprint}</p>}
    </>}
    <p>这里不会自动准入、执行任务或重试探测。</p>
  </div>;
}
export default function AssistantAdmissionProbePanel({disabled=false,onBusyChange,canStart,onLocateAdmission}:Props){
  const token=useRef(0),busy=useRef<Operation>("idle"),seen=useRef(new Set<string>()),active=useRef(true);
  const [operation,setOperation]=useState<Operation>("idle"),[error,setError]=useState("");
  const [plan,setPlan]=useState<AssistantProbePlan>(),[attempt,setAttempt]=useState<Attempt>(),[receipt,setReceipt]=useState<AssistantProbeReceipt>();
  const [lookupID,setLookupID]=useState("");
  const [setupBusy,setSetupBusy]=useState(false),setupBusyRef=useRef(false);
  const busyCallback=useRef(onBusyChange);busyCallback.current=onBusyChange;
  const onSetupBusyChange=(value:boolean)=>{setupBusyRef.current=value;setSetupBusy(value);busyCallback.current?.(value);};
  useEffect(()=>{active.current=true;return()=>{active.current=false;++token.current;if(busy.current!=="idle"){busy.current="idle";busyCallback.current?.(false);}};},[]);
  const still=(generation:number)=>active.current&&generation===token.current;
  const start=(op:Operation)=>{busy.current=op;setOperation(op);setError("");busyCallback.current?.(true);return ++token.current;};
  const done=(generation:number)=>{if(still(generation)){busy.current="idle";setOperation("idle");busyCallback.current?.(false);}};
  const prepare=async()=>{
    if(disabled||setupBusyRef.current||busy.current!=="idle"||canStart?.()===false)return;
    const generation=start("preview");setPlan(undefined);
    try{
      const p=await desktop.previewAssistantProbeNative();if(!still(generation))return;
      if(!validPlan(p)||seen.current.has(p.probe_id)){setError("探测计划绑定或预算不一致，不能确认发送。");return;}
      // 明确准备一个新编号不代表执行；原未知回执仍可冷查。
      setPlan(p);
    }catch{if(still(generation))setError("无法读取用户级合成探测计划。请核对本机配置，不会自动重试。");}finally{done(generation);}
  };
  const confirm=async()=>{
    if(disabled||setupBusyRef.current||busy.current!=="idle"||canStart?.()===false||!plan||plan.status!=="reviewable"||!plan.preview_digest||!validPlan(plan)||seen.current.has(plan.probe_id))return;
    const a:Attempt={probe_id:plan.probe_id,preview_digest:plan.preview_digest,perInput:plan.per_request_max_input_tokens,perOutput:plan.per_request_max_output_tokens};
    const generation=start("confirm");seen.current.add(a.probe_id);setPlan(undefined);setAttempt(a);setReceipt(undefined);
    try{
      const v=await desktop.confirmAssistantProbeNative({probe_id:a.probe_id,preview_digest:a.preview_digest!});if(!still(generation))return;
      if(!validReceipt(v,a,true))throw new Error("invalid receipt");setReceipt(v);
    }catch{if(still(generation))setError("原探测结果尚未明确。请查询原回执，不会重新发送原编号。");}finally{done(generation);}
  };
  const lookup=async(a:Attempt)=>{
    if(disabled||setupBusyRef.current||busy.current!=="idle"||canStart?.()===false||!idPattern.test(a.probe_id))return;
    const generation=start("lookup");seen.current.add(a.probe_id);setPlan(undefined);setAttempt(a);setReceipt(undefined);
    try{
      const v=await desktop.readAssistantProbeStatusNative(a.probe_id);if(!still(generation))return;
      if(!validReceipt(v,a,false))throw new Error("invalid receipt");
      setReceipt(v);if(!a.preview_digest&&v.preview_digest)setAttempt({...a,preview_digest:v.preview_digest});
    }catch{if(still(generation))setError("无法核对这一原探测回执；实际结果仍未知，不会自动重新发送。");}finally{done(generation);}
  };
  const locked=disabled||setupBusy||operation!=="idle";
  return <section className="wb-settings-section" aria-label="用户级助手合成准入探测">
    {(desktop.nativeAssistantUserSetupAvailable?.()===true||setupBusy)&&<AssistantUserSetupPanel disabled={disabled||operation!=="idle"} onBusyChange={onSetupBusyChange} canStart={canStart}/>}
    <h2 className="wb-settings-section-title">用户级助手合成准入探测</h2>
    <div className="wb-settings-card" style={{padding:16}}>
      <p>诊断用户级模型连接，不使用当前项目配置。预览只读本机；确认才发起网络探测，可能消耗模型额度。仅固定合成材料，不发送个人资料、项目内容或文件，不执行真实工具。</p>
      {attempt&&unknown(receipt)&&<p>原编号结果仍不确定。如确需另一次探测，必须重新明确预览新编号并独立确认。</p>}
      <button type="button" disabled={locked} onClick={()=>void prepare()}>{attempt&&unknown(receipt)?"预览另一独立探测（原结果仍未知）":"预览合成准入探测"}</button>
      {operation!=="idle"&&<p role="status">{operation==="preview"?"正在本机核对合成探测计划…":operation==="confirm"?"正在进行明确确认的合成探测，不会自动重发…":"正在冷读原探测回执…"}</p>}
      {error&&<p role="alert">{error}</p>}
      {plan&&<div className="ah-signal-confirm">
        <h3>合成探测计划</h3><p>凭据状态：尚未检查。</p>
        {plan.status==="blocked"&&plan.reason&&<p>{reasons[plan.reason]}。未发送，不可确认。</p>}
        {safeTarget(plan)&&<dl><dt>用户级连接标识</dt><dd>{plan.provider_id}</dd><dt>模型 / 协议</dt><dd>{plan.model} / {plan.protocol}</dd><dt>连接目标（安全来源标识）</dt><dd style={{overflowWrap:"anywhere"}}>{plan.endpoint_origin}<small>{plan.endpoint_identity}</small></dd></dl>}
        {plan.status==="reviewable"&&<>
          <p>计划编号：{plan.probe_id}</p><p style={{overflowWrap:"anywhere"}}>确认摘要：{plan.preview_digest}</p>
          <p>第 1 程发送固定合成指令，要求调用无副作用 contract_probe(value=7)；仅在回路核验通过时，第 2 程返回固定合成工具值并核对最终应答。最多 2 次物理请求，不自动重试，不产生真实任务。</p>
          <dl><dt>单次 / 累计输出 Token 上限</dt><dd>{plan.per_request_max_output_tokens} / {plan.total_max_output_tokens}</dd><dt>单次 / 累计输入 Token 观察上限</dt><dd>{plan.per_request_max_input_tokens} / {plan.total_max_input_tokens}（事后观察，不保证预先精确分词）</dd><dt>总时限</dt><dd>{plan.max_wall_seconds} 秒</dd><dt>累计费用上限</dt><dd>{plan.total_max_cost_usd===0?"未设置美元上限（不代表免费）":`${plan.total_max_cost_usd} USD`}</dd></dl>
          <p>确认仅授权此次合成探测，结果通过也不自动准入。</p>
          <button type="button" disabled={locked} onClick={()=>void confirm()}>确认发送合成探测（最多两次请求）</button>
        </>}
      </div>}
      {attempt&&<div className="ah-signal-evidence"><p>当前探测回执编号：{attempt.probe_id}</p><button type="button" disabled={locked} onClick={()=>void lookup(attempt)}>查询原探测回执</button>{receipt&&<Receipt receipt={receipt} onboarding={!!onBusyChange}/>}
        {onLocateAdmission&&canLocateReceipt(receipt,attempt)&&<><button type="button" disabled={locked} onClick={()=>{
          if(disabled||setupBusyRef.current||busy.current!=="idle"||canStart?.()===false||!canLocateReceipt(receipt,attempt))return;
          onLocateAdmission(receipt!.probe_id);
        }}>把此通过探测定位到准入</button><p>仅填写原通过探测编号；仍须独立点击预览并决定，不会自动探测或准入。</p></>}
      </div>}
      <div className="ah-signal-evidence"><label className="ah-signal-field">探测回执编号<input type="text" value={lookupID} onChange={e=>setLookupID(e.target.value)} placeholder="probe_…" disabled={locked} maxLength={38}/></label>
        <button type="button" disabled={locked||!idPattern.test(lookupID)} onClick={()=>void lookup(attempt?.probe_id===lookupID?attempt:{probe_id:lookupID})}>查询指定回执</button><p>只按明确编号冷读已保存回执，不自动查询最新记录，不发送模型请求。</p></div>
    </div>
  </section>;
}
