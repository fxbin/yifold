/** 一个原已准备目标的显式历史标准选择和首次启动，不读取别的记忆、不代替权限门。 */
import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {GoalWorkerMemoryStartReview,NativeGoalWorkerMemoryStartAck,NativeGoalWorkerMemoryStartRequest,NativeGoalWorkerMemoryStartConfirmRequest} from "../desktop/types";
import {findGoalFirstStartAttempt,claimGoalFirstStartAttempt,settleGoalFirstStartAttempt,goalFirstStartAttemptLimit,type GoalFirstStartAttempts,type GoalFirstStartIdentity} from "./goalFirstStartAttempts";
import type {PreparedGoalMemoryTarget} from "./ordinaryGoalTaskTarget";

type Props={workspace:string;handoff:string;target:PreparedGoalMemoryTarget;attempts:GoalFirstStartAttempts;onAttemptsChanged:()=>void;onOpenOriginalTask?:(taskId:string)=>void};
const maxBytes=16*1024;
const rec=(v:unknown):v is Record<string,unknown>=>!!v&&typeof v==="object"&&!Array.isArray(v);
const keys=(v:Record<string,unknown>,list:string[])=>Object.keys(v).length===list.length&&list.every(k=>Object.prototype.hasOwnProperty.call(v,k));
const matches=(v:unknown,pattern:RegExp):v is string=>typeof v==="string"&&pattern.exec(v)?.[0]===v;
const sha=(v:unknown):v is string=>matches(v,/^sha256:[a-f0-9]{64}$/)&&v!=="sha256:"+"0".repeat(64);
const eventHash=(v:unknown):v is string=>matches(v,/^[a-f0-9]{64}$/)&&v!=="0".repeat(64);
const runID=(v:unknown):v is string=>matches(v,/^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/);
const workflowID=(v:unknown):v is string=>matches(v,/^wf_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/)||(matches(v,/^wf_reviewed_limit_[a-f0-9]{64}$/)&&v!=="wf_reviewed_limit_"+"0".repeat(64));
const identifier=(v:unknown):v is string=>matches(v,/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/);
const pos=(v:unknown):v is number=>typeof v==="number"&&Number.isSafeInteger(v)&&v>0;
const text=(v:unknown,max:number):v is string=>typeof v==="string"&&v!==""&&v.trim()===v&&new TextEncoder().encode(v).length<=max;
const freshExpiry=(v:unknown):v is string=>matches(v,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,8}[1-9])?Z$/)&&
  Number.isFinite(Date.parse(v))&&new Date(Date.parse(v)).toISOString().slice(0,19)===v.slice(0,19)&&Date.parse(v)>Date.now();
function origin(v:unknown){
  if(!text(v,4096)||!matches(v,/^https?:\/\/[^\s/?#@]+$/u))return false;
  try{const url=new URL(v);return !!url.hostname&&url.pathname==="/"&&!url.search&&!url.hash&&!url.username&&!url.password;}catch{return false;}
}
const protocols=new Set(["openai-chat-completions","openai-responses","anthropic-messages","gemini-generate-content"]);
const sourceFields=["workspace_hash","task_id","task_revision","criterion_id","review_run_id","review_sequence","review_event_hash","acceptance_digest","evidence_sha256"];
const lineageFields=["previous_sequence_digest","current_sequence_digest","accepted_prefix","predecessor"];
const predecessorFields=["task_id","task_revision","workflow_id","review_run_id","review_sequence","review_event_hash","acceptance_digest","evidence_sha256"];
const referenceFields=["digest","lineage","source","candidate_id","expires_at","source_reference_digest","criterion_id","statement_sha256","target_task_id","target_prepared_revision","target_workflow_id","target_plan","target_definition_sha256","target_acceptance_digest","target_config_fingerprint"];
const previewFields=["review_digest","review_only","workspace_hash","reference","material_sha256","material_bytes","guidance","max_model_requests","provider_origin","provider_model","provider_protocol","provider_admission","provider_admission_status","max_input_tokens","max_output_tokens","max_wall_time"];
function exactReview(p:Props,q:NativeGoalWorkerMemoryStartRequest,v:unknown):v is GoalWorkerMemoryStartReview{
  if(!rec(v)||!keys(v,previewFields)||v.review_only!==true||!sha(v.review_digest)||!sha(v.workspace_hash)||!sha(v.material_sha256)||!pos(v.material_bytes)||v.material_bytes>maxBytes||
    !pos(v.max_model_requests)||!pos(v.max_input_tokens)||!pos(v.max_output_tokens)||!text(v.max_wall_time,64)||!matches(v.max_wall_time,/^(?:(?:\d+(?:\.\d+)?)(?:h|m|s|ms|µs|ns))+$/u)||!/[1-9]/u.test(v.max_wall_time)||
    !origin(v.provider_origin)||!text(v.provider_model,256)||typeof v.provider_protocol!=="string"||!protocols.has(v.provider_protocol)||
    (v.provider_admission!=="required"&&v.provider_admission!=="optional")||
    (v.provider_admission_status!=="admitted"&&(v.provider_admission_status!=="not_admitted"||v.provider_admission!=="optional")))return false;
  const r=v.reference,g=v.guidance;
  if(!rec(r)||!keys(r,referenceFields)||!sha(r.digest)||!sha(r.source_reference_digest)||!sha(r.statement_sha256)||
    r.target_task_id!==p.target.taskId||r.target_workflow_id!==p.target.workflowId||!pos(r.target_prepared_revision)||r.target_prepared_revision<2||
    !sha(r.target_definition_sha256)||!sha(r.target_acceptance_digest)||!sha(r.target_config_fingerprint)||r.criterion_id!==q.criterion_id||
    !matches(r.candidate_id,/^mem_[a-f0-9]{64}$/)||r.candidate_id==="mem_"+"0".repeat(64)||!freshExpiry(r.expires_at)||
    !rec(r.target_plan)||!keys(r.target_plan,["task_revision","definition_revision","digest"])||
    !pos(r.target_plan.task_revision)||r.target_plan.task_revision!==r.target_prepared_revision-1||!pos(r.target_plan.definition_revision)||!sha(r.target_plan.digest))return false;
  const l=r.lineage,s=r.source;
  if(!rec(l)||!keys(l,lineageFields)||!sha(l.previous_sequence_digest)||l.previous_sequence_digest===l.current_sequence_digest||
    l.current_sequence_digest!==p.target.sequenceDigest||l.accepted_prefix!==p.target.acceptedPrefix||!rec(l.predecessor)||!keys(l.predecessor,predecessorFields)||
    !rec(s)||!keys(s,sourceFields)||s.workspace_hash!==v.workspace_hash||s.task_id!==p.target.predecessorTaskId||s.criterion_id!==q.criterion_id||
    !pos(s.task_revision)||!runID(s.review_run_id)||!pos(s.review_sequence)||!eventHash(s.review_event_hash)||!sha(s.acceptance_digest)||!sha(s.evidence_sha256)||
    !workflowID(l.predecessor.workflow_id)||l.predecessor.workflow_id===r.target_workflow_id||
    predecessorFields.filter(x=>x!=="workflow_id").some(k=>(l.predecessor as Record<string,unknown>)[k]!==s[k]))return false;
  return rec(g)&&keys(g,["criterion_id","statement","required","check_ids"])&&g.criterion_id===q.criterion_id&&text(g.statement,2048)&&
    typeof g.required==="boolean"&&!/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f-\u009f]/u.test(g.statement)&&Array.isArray(g.check_ids)&&g.check_ids.length>0&&g.check_ids.length<=32&&
    g.check_ids.every(identifier)&&new Set(g.check_ids).size===g.check_ids.length;
}
const errorCodes=new Set(["invalid_request","waiting_approval","waiting_reconcile","config_drift","state_corrupt","session_continuation","active_run",
  "policy_denied","cancelled","conflict","workflow_control_required","not_found","unavailable","provider","budget","internal","reconcile_busy",
  "workflow_approval_stale","workflow_approval_busy","legacy_verification_unfinished","goal_worker_memory_first_dispatch_unconfirmed"]);
function exactAck(q:NativeGoalWorkerMemoryStartConfirmRequest,v:unknown):v is NativeGoalWorkerMemoryStartAck{
  if(!rec(v)||(v.status!=="returned"&&v.status!=="unconfirmed"))return false;
  const f=["workspace_hash","task_id","prepared_revision","workflow_id","definition_revision","sequence_digest","reference_digest","material_sha256","review_digest"] as const;
  return f.every(k=>v[k]===q[k])&&keys(v,[...f,"status",...(Object.prototype.hasOwnProperty.call(v,"error_code")?["error_code"]:[])])&&
    (v.error_code===undefined||(typeof v.error_code==="string"&&errorCodes.has(v.error_code)))&&
    (v.status!=="unconfirmed"||v.error_code==="goal_worker_memory_first_dispatch_unconfirmed");
}

export default function GoalWorkerMemoryStartPanel(p:Props){
  return desktop.nativeGoalWorkerMemoryStartAvailable?.()===true?
    <MemoryStartOwner key={JSON.stringify([p.workspace,p.handoff,p.target])} {...p}/>:null;
}

function MemoryStartOwner(p:Props){
  const [available,setAvailable]=useState(false),[previous,setPrevious]=useState<File|null>(null),[criterion,setCriterion]=useState("");
  const [shown,setShown]=useState<{query:NativeGoalWorkerMemoryStartRequest;review:GoalWorkerMemoryStartReview}|null>(null);
  const [allowMemory,setAllowMemory]=useState(false),[allowModel,setAllowModel]=useState(false);
  const [busy,setBusy]=useState<"preview"|"confirm"|null>(null),[error,setError]=useState(""),[ack,setAck]=useState<NativeGoalWorkerMemoryStartAck|null>(null);
  const generation=useRef(0),owner=useRef<symbol|null>(null),mounted=useRef(false);
  useLayoutEffect(()=>{mounted.current=true;return()=>{mounted.current=false;generation.current++;owner.current=null;};},[]);
  useEffect(()=>{let current=true;void desktop.goalWorkerMemoryStartAvailable().then(v=>{if(current)setAvailable(v===true);},()=>{if(current)setAvailable(false);});return()=>{current=false;};},[]);
  const attempt=findGoalFirstStartAttempt(p.attempts,{workspace:p.workspace,taskId:p.target.taskId,workflowId:p.target.workflowId});
  const capacity=p.attempts.size>=goalFirstStartAttemptLimit;
  const clear=()=>{generation.current++;owner.current=null;setShown(null);setAllowMemory(false);setAllowModel(false);setAck(null);setError("");setBusy(null);};
  const changeFile=(file:File|null)=>{clear();if(file&&(file.size===0||file.size>maxBytes)){setPrevious(null);setError("上一批交接文件必须非空且不超过 16 KiB。");}else setPrevious(file);};
  const changeCriterion=(v:string)=>{clear();setCriterion(v);};
  useEffect(()=>{
    if(!shown)return;
    let timer:number;let cancelled=false;
    const check=()=>{const delay=Date.parse(shown.review.reference.expires_at)-Date.now();if(cancelled)return;
      if(delay<=0){setShown(null);setAllowMemory(false);setAllowModel(false);setError("原候选已到期，不能按旧预览启动。请明确重新核对。");return;}
      timer=window.setTimeout(check,Math.min(delay,2147483647));};
    check();return()=>{cancelled=true;window.clearTimeout(timer);};
  },[shown]);
  const preview=async()=>{
    if(owner.current||!previous||!identifier(criterion)||attempt||capacity||!available||!desktop.nativeGoalWorkerMemoryStartAvailable?.())return;
    clear();const token=Symbol(),id=++generation.current;owner.current=token;setBusy("preview");
    try{
      const prior=new TextDecoder("utf-8",{fatal:true,ignoreBOM:true}).decode(await previous.arrayBuffer());
      if(id!==generation.current||owner.current!==token)return;
      if(!prior||prior===p.handoff||new TextEncoder().encode(prior).length>maxBytes)throw Error("invalid predecessor file");
      const query={workspace:p.workspace,handoff:p.handoff,predecessor_handoff:prior,criterion_id:criterion};
      const review=await desktop.previewGoalWorkerMemoryStartNative(query);
      if(id!==generation.current||owner.current!==token)return;
      if(!exactReview(p,query,review))throw Error("invalid review");
      setShown({query,review});
    }catch{
      if(id===generation.current&&owner.current===token)setError("未能核对同一原准备任务、上一批历史标准或本机模型配置与预算。未发送模型请求。");
    }finally{if(owner.current===token){owner.current=null;setBusy(null);}}
  };
  const confirm=async()=>{
    if(owner.current||!shown||!allowMemory||!allowModel||!available||!desktop.nativeGoalWorkerMemoryStartAvailable?.()||
      !exactReview(p,shown.query,shown.review))return;
    const r=shown.review.reference;
    const identity:GoalFirstStartIdentity={workspace:p.workspace,workspaceHash:shown.review.workspace_hash,taskId:r.target_task_id,workflowId:r.target_workflow_id,
      preparedRevision:r.target_prepared_revision,definitionRevision:r.target_plan.definition_revision};
    if(!claimGoalFirstStartAttempt(p.attempts,identity,"memory")){setError("原工作流已提交过首次启动或本会话记账达到上限；不会重复启动。");return;}
    const query:NativeGoalWorkerMemoryStartConfirmRequest={...shown.query,workspace_hash:shown.review.workspace_hash,task_id:r.target_task_id,
      prepared_revision:r.target_prepared_revision,workflow_id:r.target_workflow_id,definition_revision:r.target_plan.definition_revision,
      sequence_digest:r.lineage.current_sequence_digest,reference_digest:r.digest,material_sha256:shown.review.material_sha256,review_digest:shown.review.review_digest,
      allow_memory_send:true,allow_model_send:true};
    p.onAttemptsChanged();const token=Symbol();owner.current=token;setBusy("confirm");setShown(null);setAllowMemory(false);setAllowModel(false);setError("");
    let state:"returned"|"unconfirmed"="unconfirmed";
    try{
      const got=await desktop.confirmGoalWorkerMemoryStartNative(query);
      if(!exactAck(query,got))throw Error("mismatched receipt");
      state=got.status;
      if(mounted.current&&owner.current===token)setAck(got);
    }catch{
      if(mounted.current&&owner.current===token)setError("没有核实原首次启动回执；请检查原任务和工作流记录，不要重复启动。");
    }finally{
      settleGoalFirstStartAttempt(p.attempts,identity,state);p.onAttemptsChanged();
      if(mounted.current&&owner.current===token){owner.current=null;setBusy(null);}
    }
  };
  if(!available)return null;
  return <section aria-label="首次启动时明确选择一条历史标准" className="wb-wf-history-record" style={{minWidth:0,maxWidth:"100%",gridTemplateColumns:"minmax(0, 1fr)",overflowWrap:"anywhere"}}>
    <h3>首次启动时使用一条历史标准（可选）</h3>
    <p>当前交接已明确读取。仅使用你主动选择的上一批已验收交接与一个标准编号；不自动选择记忆、不增加运行权限，仍保留原审批和人工验收。</p>
    <p>原当前任务 <code>{p.target.taskId}</code> · 原工作流 <code>{p.target.workflowId}</code></p>
    {attempt?<div role="status">
      <p>已提交过本次原工作流首次启动（准备修订 {attempt.preparedRevision}、定义修订 {attempt.definitionRevision}）。{attempt.state==="returned"?"宿主已返回，但不代表任务完成或已验收。":attempt.state==="unconfirmed"?"原首次启动回执尚未核实。":"正在等待原首次启动回执。"}</p>
      {ack?.status==="returned"&&ack.error_code==="waiting_approval"&&<p>原流程明确返回待人工审批。请查看原任务，不在这里批准或验收。</p>}
      {ack?.status==="returned"&&ack.error_code==="waiting_reconcile"&&<p>原流程明确返回待人工对账。请核对原操作，不重复执行。</p>}
      {ack?.error_code==="goal_worker_memory_first_dispatch_unconfirmed"&&<p>原已选历史标准的首个 Worker 创建尚未核实。普通继续不能代替原参考首派发。</p>}
      {ack?.status==="returned"&&ack.error_code&&!["waiting_approval","waiting_reconcile","goal_worker_memory_first_dispatch_unconfirmed"].includes(ack.error_code)&&<p>原流程返回受阻；请核对原工作流及实际记录。</p>}
      <p>只核对原任务及工作流；不要重复启动、重新准备或改用普通启动。</p>
      {p.onOpenOriginalTask&&<button type="button" className="wb-ghost" onClick={()=>p.onOpenOriginalTask?.(attempt.taskId)}>查看原任务记录（不重启）</button>}
    </div>:capacity?<p role="alert">本应用会话的首次启动记录上限已达，不能开始新确认；原记录仍可手工核对。</p>:<>
      <label>上一批已验收交接文件 <input type="file" accept=".json,application/json" style={{minWidth:0,maxWidth:"100%"}} disabled={busy==="confirm"} onChange={e=>changeFile(e.currentTarget.files?.[0]??null)}/></label>
      <label>本次选择的历史标准编号 <input type="text" value={criterion} maxLength={64} style={{minWidth:0,maxWidth:"100%"}} spellCheck={false} autoComplete="off" disabled={busy==="confirm"} onChange={e=>changeCriterion(e.currentTarget.value)}/></label>
      <button type="button" className="wb-secondary" disabled={!previous||!identifier(criterion)||!!busy} onClick={()=>void preview()}>核对所选历史标准与原首启（只读）</button>
      {busy==="preview"&&<p role="status">正在核对所选两份交接和本机冻结配置…</p>}
      {shown&&<section aria-label="本次历史参考与模型发送预览" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere"}}>
        <p role="status">已核对本次唯一历史标准。此预览不是启动、模型发送或验收授权。</p>
        <p>目标 <code>{shown.review.reference.target_task_id}</code> · 准备修订 {shown.review.reference.target_prepared_revision} · 定义修订 {shown.review.reference.target_plan.definition_revision}</p>
        <p>工作流 <code>{shown.review.reference.target_workflow_id}</code> · 当前清单摘要 <code>{shown.review.reference.lineage.current_sequence_digest}</code></p>
        <p>上一批清单摘要 <code>{shown.review.reference.lineage.previous_sequence_digest}</code> · 已验收前缀 {shown.review.reference.lineage.accepted_prefix} 项</p>
        <p>来源任务 <code>{shown.review.reference.source.task_id}</code> · 修订 {shown.review.reference.source.task_revision} · 独立审查 Run <code>{shown.review.reference.source.review_run_id}</code></p>
        <p>来源通过证据 <code>{shown.review.reference.source.evidence_sha256}</code> · 候选编号 <code>{shown.review.reference.candidate_id}</code> · 有效截止 {shown.review.reference.expires_at}</p>
        <p><strong>本次将携带的标准：</strong><code>{shown.review.guidance.criterion_id}</code> · {shown.review.guidance.required?"必需":"非必需"}</p>
        <blockquote style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere",marginInline:"1rem"}}>{shown.review.guidance.statement}</blockquote>
        <p>检查编号：{shown.review.guidance.check_ids.join("、")}</p>
        <p>标准摘要 <code>{shown.review.reference.statement_sha256}</code> · 材料 <code>{shown.review.material_sha256}</code> · {shown.review.material_bytes} 字节</p>
        <p>引用 <code>{shown.review.reference.digest}</code> · 原计划 <code>{shown.review.reference.target_plan.digest}</code> · 冻结定义 <code>{shown.review.reference.target_definition_sha256}</code> · 配置 <code>{shown.review.reference.target_config_fingerprint}</code> · 本次审阅 <code>{shown.review.review_digest}</code></p>
        <p>模型发送目标：<code>{shown.review.provider_origin}</code> · <code>{shown.review.provider_model}</code> · {shown.review.provider_protocol}</p>
        <p>本机准入策略：{shown.review.provider_admission==="required"?"必需":"可选"} · {shown.review.provider_admission_status==="admitted"?"已有本机准入记录":"未记录准入（当前策略可选）"}</p>
        <p>冻结逻辑模型请求上限 {shown.review.max_model_requests} 次（非物理 HTTP 次数保证）；输入 {shown.review.max_input_tokens} tokens，输出 {shown.review.max_output_tokens} tokens，运行时长上限 {shown.review.max_wall_time}。</p>
        <p>只发送已选的一条历史标准作为本次背景，必须在当前任务重新验证，不证明经验收益；不移交权限或自动验收。</p>
        <label style={{display:"flex",gap:8,alignItems:"start"}}><input type="checkbox" checked={allowMemory} onChange={e=>setAllowMemory(e.currentTarget.checked)}/>允许本次携带上面这一条历史标准</label>
        <label style={{display:"flex",gap:8,alignItems:"start"}}><input type="checkbox" checked={allowModel} onChange={e=>setAllowModel(e.currentTarget.checked)}/>允许按上面模型配置和预算首次启动原任务</label>
        <button type="button" className="wb-secondary" disabled={!allowMemory||!allowModel||!!busy||!freshExpiry(shown.review.reference.expires_at)} onClick={()=>void confirm()}>确认带历史标准首次启动</button>
      </section>}
    </>}
    {error&&<p role="alert">{error}</p>}
  </section>;
}
