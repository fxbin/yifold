/** 明确同意一次所选个人资料外发；绑定原静态计划、原编号冷读，绝不自动采用或重试。 */
import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import DiscoveryStopControl, {type DiscoveryStopState} from "./DiscoveryStopControl";
import DiscoveryNativeResources, {validDiscoveryNativeResources} from "./DiscoveryNativeResources";
import type {DiscoveryNativeRunView,DiscoveryOfflinePreview,DiscoverySendPlan,NativeSelectedDiscoveryPreviewRequest,NativeSelectedDiscoveryRunRequest} from "../desktop/types";

type Props={request:NativeSelectedDiscoveryPreviewRequest;preview:DiscoveryOfflinePreview;plan:DiscoverySendPlan;validUntil:string;disabled?:boolean;onBegin:(studyID:string,anchor:{study_id:string;input_digest:string;review_digest:string;plan_review_digest:string})=>boolean;onResult:(view:DiscoveryNativeRunView)=>void;onEnd:(studyID:string)=>void;onStop?:(studyID:string,planReviewDigest:string)=>void;stopState?:DiscoveryStopState};
const digest=/^sha256:[0-9a-f]{64}$/;
const item=/^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const mandate=/^mandate_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const kinds=["intent","constraint","case","signal","counterexample"];
const labels=["用户意愿","用户约束","参考案例","本次确认摘录","反例"];
const protocols=new Set(["openai-chat-completions","anthropic-messages","openai-responses","gemini-generate-content"]);
const pendingPhases=new Set(["proposal_started","proposal_complete","challenge_started","challenge_complete"]);
const stoppedPhases=new Set(["proposal_stopped","challenge_stopped"]);
const historicalPhases=new Set(["dismissed","adopting","adopted"]);
const allPhases=new Set([...pendingPhases,...stoppedPhases,...historicalPhases,"awaiting_choice"]);
const positive=(n:unknown):n is number=>typeof n==="number"&&Number.isSafeInteger(n)&&n>0;
const cost=(n:unknown):n is number=>typeof n==="number"&&Number.isFinite(n)&&n>=0;
const safeDigest=(d:unknown):d is string=>typeof d==="string"&&digest.test(d);
const safeLabel=(s:unknown):s is string=>typeof s==="string"&&!!s&&new TextEncoder().encode(s).byteLength<=256&&s.trim()===s&&!/[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u.test(s);
function safeOrigin(s:unknown):s is string{if(!safeLabel(s)||!/^https?:\/\/[^\s\\/?#@]+$/i.test(s))return false;try{const u=new URL(s);return !!u.hostname&&!u.username&&!u.password&&u.pathname==="/"&&!u.search&&!u.hash;}catch{return false;}}
function validBinding(q:NativeSelectedDiscoveryPreviewRequest,p:DiscoveryOfflinePreview,v:DiscoverySendPlan,validUntil:string,checkTime=true){
  const ids=[q.intent_id,q.constraint_id,q.case_id,q.signal_id,q.counterexample_id];
  if(!mandate.test(q.id)||!positive(q.revision)||!positive(q.decision_version)||ids.some(id=>!item.test(id))||new Set(ids).size!==5||!/^[A-Za-z0-9_-]{1,48}$/.test(q.trial)||
     p.mandate_id!==q.id||p.revision!==q.revision||p.decision_version!==q.decision_version||!safeDigest(p.input_digest)||!safeDigest(p.review_digest)||p.input_digest===p.review_digest||p.id!=="study_"+p.input_digest.slice(7)||p.input?.trial!==q.trial||
     !Array.isArray(p.input.evidence)||p.input.evidence.length!==5||!p.input.evidence.every((r,i)=>r&&r.id===ids[i]&&r.kind===kinds[i]&&typeof r.text==="string"&&!!r.text&&(r.source===undefined||typeof r.source==="string")&&Number.isFinite(Date.parse(r.recorded_at)))||(checkTime&&!(Date.parse(validUntil)>Date.now())))return false;
  if(v.status!=="reviewable"||v.reason||v.id!==p.id||v.mandate_id!==q.id||v.revision!==q.revision||v.decision_version!==q.decision_version||v.input_digest!==p.input_digest||v.review_digest!==p.review_digest||!safeDigest(v.plan_review_digest)||[p.input_digest,p.review_digest,v.endpoint_digest].includes(v.plan_review_digest)||!v.connector_configured||v.credential_status!=="not_checked"||v.admission_state!=="admitted"||(v.admission_mode!=="required"&&v.admission_mode!=="optional")||!safeLabel(v.provider_id)||!safeLabel(v.model)||!v.protocol||!protocols.has(v.protocol)||!safeOrigin(v.endpoint_origin)||!safeDigest(v.endpoint_digest)||!Array.isArray(v.stages)||v.stages.length!==2||!safeLabel(v.outer_max_wall_time))return false;
  if(!v.stages.every((s,i)=>!!s&&s.role_id===(i===0?"discovery-planner":"discovery-reviewer")&&s.max_turns===1&&s.tools===0&&positive(s.input_token_budget)&&positive(s.output_token_budget)&&positive(s.effective_output_cap)&&(s.generation_max_output_tokens===undefined||s.generation_max_output_tokens===0||positive(s.generation_max_output_tokens))&&s.effective_output_cap===Math.min(s.output_token_budget,s.generation_max_output_tokens||s.output_token_budget)&&safeLabel(s.max_wall_time)&&cost(s.max_cost_usd)))return false;
  return positive(v.total_input_token_budget)&&v.total_input_token_budget===v.stages.reduce((n,s)=>n+s.input_token_budget,0)&&positive(v.total_output_token_budget)&&v.total_output_token_budget===v.stages.reduce((n,s)=>n+s.output_token_budget,0)&&positive(v.total_effective_output_cap)&&v.total_effective_output_cap===v.stages.reduce((n,s)=>n+s.effective_output_cap,0)&&cost(v.total_max_cost_usd)&&v.total_max_cost_usd===v.stages.reduce((n,s)=>n+s.max_cost_usd,0);
}
function matchingView(v:DiscoveryNativeRunView,p:DiscoveryOfflinePreview,plan:DiscoverySendPlan){
  if(!v||v.study_id!==p.id||v.input_digest!==p.input_digest||(v.phase&&!allPhases.has(v.phase))||(v.report_digest&&!safeDigest(v.report_digest)))return false;
  const bound=v.review_digest===p.review_digest&&v.plan_review_digest===plan.plan_review_digest;
  const absent=!v.review_digest&&!v.plan_review_digest;
  const report=safeDigest(v.report_digest)&&![p.input_digest,p.review_digest,plan.plan_review_digest].includes(v.report_digest);
  if(v.state==="awaiting_choice")return bound&&v.phase==="awaiting_choice"&&report;
  if(v.state==="historical")return bound&&!!v.phase&&historicalPhases.has(v.phase)&&report;
  if(v.state==="stopped")return bound&&!!v.phase&&stoppedPhases.has(v.phase)&&!v.report_digest;
  if(v.state==="not_started")return absent&&!v.phase&&!v.report_digest;
  if(v.state==="foreign_receipt")return absent; // Existing legacy/non-native receipt, never attributed to this attempt.
  if(v.state==="unconfirmed")return (bound||absent)&&!v.report_digest;
  return false;
}
function verifiedResourcesView(v:DiscoveryNativeRunView,p:DiscoveryOfflinePreview,plan:DiscoverySendPlan){
  if(v.review_digest===p.review_digest&&v.plan_review_digest===plan.plan_review_digest&&validDiscoveryNativeResources(v.resources)&&v.resources.stages.every((stage,i)=>stage.input_token_cap===plan.stages[i].input_token_budget&&stage.output_token_cap===plan.stages[i].effective_output_cap))return v;
  const clean={...v};delete clean.resources;return clean;
}
const viewText:Record<DiscoveryNativeRunView["state"],string>={
  awaiting_choice:"已核对本次原生探索形成报告，等待人工选择；尚未采用、立项或执行。",
  stopped:"原生探索在本机记录为已停止；不能据此断定没有网络请求或费用，不会重发。",
  historical:"原生探索后续状态已有变化，这里仅呈现历史记录；不代表本次确认形成待选报告。",
  foreign_receipt:"该材料编号存在旧式或其他非本次原生绑定回执，不能认定为本次发送成功。",
  not_started:"原编号尚未查到启动记录；不能据此断定未发送或无费用，不会重发。",
  unconfirmed:"原生探索结果尚未确认，只能继续查询原编号，不会重新发送。",
};

export default function SelectedDiscoveryConsentPanel({request,preview,plan,validUntil,disabled=false,onBegin,onResult,onEnd,onStop,stopState}:Props){
  const scope=JSON.stringify([request,preview,plan,validUntil]);const latest=useRef(scope);latest.current=scope;
  const generation=useRef(0),busy=useRef<"idle"|"send"|"lookup">("idle"),seen=useRef(new Set<string>()),alive=useRef(true);
  const [accepted,setAccepted]=useState<{scope:string;checked:boolean}>(),[attempt,setAttempt]=useState<{scope:string;studyID:string}>();
  const [receipt,setReceipt]=useState<{scope:string;view:DiscoveryNativeRunView}>(),[operation,setOperation]=useState<"idle"|"send"|"lookup">("idle"),[error,setError]=useState("");
  const [clock,setClock]=useState(0);
  const structural=validBinding(request,preview,plan,validUntil,false);
  const active=!disabled&&structural&&Date.parse(validUntil)>Date.now();
  const consent=accepted?.scope===scope&&accepted.checked;
  const original=attempt?.scope===scope?attempt:undefined;
  const result=receipt?.scope===scope?receipt.view:undefined;
  useEffect(()=>{alive.current=true;++generation.current;setAccepted(undefined);setAttempt(undefined);setReceipt(undefined);setError("");if(busy.current==="idle")setOperation("idle");return()=>{alive.current=false;++generation.current;};},[scope]);
  useEffect(()=>{const deadline=Date.parse(validUntil);if(!Number.isFinite(deadline)||deadline<=Date.now())return;const timer=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,deadline-Date.now()+1)));return()=>clearTimeout(timer);},[validUntil,clock]);
  const still=(token:number)=>alive.current&&generation.current===token&&latest.current===scope;
  const send=async()=>{
    if(disabled||busy.current!=="idle"||!consent||original||seen.current.has(preview.id)||!validBinding(request,preview,plan,validUntil)||!plan.plan_review_digest)return;
    const studyID=preview.id;
    const q:NativeSelectedDiscoveryRunRequest={id:request.id,revision:request.revision,intent_id:request.intent_id,signal_id:request.signal_id,constraint_id:request.constraint_id,decision_version:request.decision_version,case_id:request.case_id,counterexample_id:request.counterexample_id,trial:request.trial,input_digest:preview.input_digest,review_digest:preview.review_digest,plan_review_digest:plan.plan_review_digest,allow_selected_memory:true};
    busy.current="send";
    let acquired=false;try{acquired=onBegin(studyID,{study_id:studyID,input_digest:q.input_digest,review_digest:q.review_digest,plan_review_digest:q.plan_review_digest});}catch{/* 父级没有确认领取，本面板不得发出请求。 */}
    if(!acquired){busy.current="idle";setError("当前有其他操作或原编号已有发送记录；请核对原编号，不会重复发送。");return;}
    const token=++generation.current;seen.current.add(studyID);setAttempt({scope,studyID});setAccepted(undefined);setReceipt(undefined);setError("");setOperation("send");
    try{
      const v=await desktop.confirmSelectedDiscoveryRunNative(q);if(!still(token))return;
      if(!matchingView(v,preview,plan))throw new Error("unverified discovery receipt");const verified=verifiedResourcesView(v,preview,plan);setReceipt({scope,view:verified});onResult(verified);
    }catch{if(still(token))setError("本次探索结果尚未明确，请按原编号查询。不会重新发送这一探索。");}
    finally{busy.current="idle";onEnd(studyID);if(alive.current)setOperation("idle");}
  };
  const lookup=async()=>{
    if(disabled||busy.current!=="idle"||!original)return;
    const token=++generation.current;busy.current="lookup";setOperation("lookup");setReceipt(undefined);setError("");
    try{
      const v=await desktop.readSelectedDiscoveryRunStatusNative(original.studyID);if(!still(token))return;
      if(!matchingView(v,preview,plan))throw new Error("unverified discovery status");const verified=verifiedResourcesView(v,preview,plan);setReceipt({scope,view:verified});onResult(verified);
    }catch{if(still(token))setError("无法核对原编号探索状态；实际结果仍未知，不会重新发送。");}
    finally{busy.current="idle";if(alive.current)setOperation("idle");}
  };
  if(!structural)return <section className="ah-signal-evidence" aria-label="一次性探索模型发送同意"><p>模型发送计划与所选材料无法核对，不提供发送入口。</p></section>;
  return <section className="ah-signal-evidence" aria-label="一次性探索模型发送同意">
    <h4>明确同意本次探索模型发送</h4>
    <p>实际发送为外部网络请求，使用当前核对的用户级供应商，可能消耗模型额度。仅这次明确所选的五类个人资料（完整正文、来源、记录编号及时间）与试验名；先由提案角色请求，独立审查角色还会接收核验过的模型生成提案。不会将其他个人资料、项目文件、历史会话或凭据正文放入模型消息。</p>
    <p>供应商 {plan.provider_id} · 模型 {plan.model} · 协议 {plan.protocol} · 目标 {plan.endpoint_origin}。凭据此前未检查，实际连接或执行结果不保证成功。</p>
    <ul>{preview.input.evidence.map((e,i)=><li key={e.id}>{labels[i]} · {e.id}</li>)}</ul>
    <p>最多两次模型请求，两个独立角色各一轮、无工具调用。累计输入 / 输出预算 {plan.total_input_token_budget} / {plan.total_output_token_budget} Token，累计有效输出上限 {plan.total_effective_output_cap} Token，总时限 {plan.outer_max_wall_time}；费用上限 {plan.total_max_cost_usd===0?"未设置美元上限（不代表免费）":`${plan.total_max_cost_usd} USD`}。</p>
    <p style={{overflowWrap:"anywhere"}}>原探索编号：{preview.id}</p>
    <p style={{overflowWrap:"anywhere"}}>原计划核对摘要：{plan.plan_review_digest}</p>
    {!original&&!seen.current.has(preview.id)&&<>
      <label className="ah-signal-field"><input type="checkbox" checked={!!consent} disabled={!active||operation!=="idle"} onChange={e=>setAccepted({scope,checked:e.target.checked})}/>我同意仅本次将上述五类明确所选个人资料及模型提案发送给该供应商，在上述范围内进行探索。</label>
      <p>探索仅形成待人工核对的报告，不自动采用假设、不立项、不启动任务，也不会自动重试。</p>
      <button type="button" disabled={!active||!consent||operation!=="idle"} onClick={()=>void send()}>确认发送一次探索（最多两次模型请求）</button>
    </>}
    {!original&&seen.current.has(preview.id)&&<p>原编号已经明确确认过，不会重复发送；请使用原编号查询入口核对结果。</p>}
    {!active&&!disabled&&!original&&<p>本次核对范围或有效期限已失效，不能发送。请重新核对当前材料和模型计划。</p>}
    {operation!=="idle"&&<p role="status">{operation==="send"?"正在进行本次明确同意的模型探索，不会自动重发…":"正在冷读原探索编号状态…"}</p>}
    {error&&<p role="alert">{error}</p>}
    {original&&<div className="ah-signal-confirm">
      <p>本次原编号：{original.studyID}。仅可继续查询原编号结果，未获确认时不要重新发送。</p>
      {onStop&&plan.plan_review_digest&&<DiscoveryStopControl studyID={original.studyID} planReviewDigest={plan.plan_review_digest} pending={operation==="send"} stopState={stopState} onStop={onStop}/>}
      <button type="button" disabled={disabled||operation!=="idle"} onClick={()=>void lookup()}>查询原探索状态</button>
      {result&&<><h4>原探索回执</h4><p>{viewText[result.state]}</p>{(result.state==="awaiting_choice"||result.state==="historical")&&result.report_digest&&<p style={{overflowWrap:"anywhere"}}>在档报告摘要：{result.report_digest}。请手动打开原编号报告入口核对。</p>}<DiscoveryNativeResources resources={result.resources}/></>}
      <p>不自动打开报告、不采用假设、不启动任务。</p>
    </div>}
  </section>;
}
