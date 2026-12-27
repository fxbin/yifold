/** 原已准备任务的唯一显式技能选择；不安装、启用、改变权限或重复领取原首启。 */
import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativePreparedTaskSkillStartRequest,PreparedTaskSkillStartReview,NativePreparedTaskSkillStartConfirmRequest,NativePreparedTaskSkillStartAck,TaskDetail} from "../desktop/types";
import {claimGoalFirstStartAttempt,findGoalFirstStartAttempt,settleGoalFirstStartAttempt,goalFirstStartAttemptLimit,type GoalFirstStartAttempts,type GoalFirstStartIdentity} from "./goalFirstStartAttempts";

type Props={workspace:string;task:TaskDetail;workflowObserved:boolean;fresh:boolean;attempts:GoalFirstStartAttempts;onAttemptsChanged:()=>void};
type Basis={request:Omit<NativePreparedTaskSkillStartRequest,"name">;reviewedTaskRevision:number;plan:string;definition:string;config:string;acceptance:string;limit:number;identity:GoalFirstStartIdentity};
const owns=(v:object,k:string)=>Object.prototype.hasOwnProperty.call(v,k);
const rec=(v:unknown):v is Record<string,unknown>=>!!v&&typeof v==="object"&&!Array.isArray(v);
const matches=(v:unknown,p:RegExp):v is string=>typeof v==="string"&&p.exec(v)?.[0]===v;
const sha=(v:unknown):v is string=>matches(v,/^sha256:[a-f0-9]{64}$/)&&v!=="sha256:"+"0".repeat(64);
const positive=(v:unknown):v is number=>typeof v==="number"&&Number.isSafeInteger(v)&&v>0;
const skillName=(v:unknown):v is string=>matches(v,/^[a-z0-9]+(-[a-z0-9]+)*$/)&&v.length<=64;
const taskID=(v:unknown):v is string=>matches(v,/^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/);
const workflowID=(v:unknown):v is string=>matches(v,/^wf_reviewed_limit_[a-f0-9]{64}$/)&&v!=="wf_reviewed_limit_"+"0".repeat(64);
const text=(v:unknown,max:number):v is string=>typeof v==="string"&&v!==""&&v.trim()===v&&new TextEncoder().encode(v).length<=max&&!/[\u0000-\u001f\u007f-\u009f\u202a-\u202e\u2066-\u2069]/u.test(v);
function workspaceOK(v:unknown){return text(v,4096)&&v.startsWith("/")&&(v==="/"||v.slice(1).split("/").every(p=>p!==""&&p!=="."&&p!==".."));}
function origin(v:unknown){if(!text(v,4096)||!matches(v,/^https?:\/\/[^\s/?#@]+$/u))return false;try{const u=new URL(v);return !!u.hostname&&u.pathname==="/"&&!u.search&&!u.hash&&!u.username&&!u.password;}catch{return false;}}
function wallTime(v:unknown){return text(v,64)&&matches(v,/^(?:(?:\d+(?:\.\d+)?)(?:h|m|s|ms|µs|ns))+$/u)&&/[1-9]/u.test(v);}
const protocols=new Set(["openai-chat-completions","openai-responses","anthropic-messages","gemini-generate-content"]);
/** 精确、自有、普通数据字段；拒绝附加字段、getter、符号或原型材料。 */
function exactObject(value:unknown,keys:string[]):Record<string,unknown>|undefined{
  if(!rec(value)||(Object.getPrototypeOf(value)!==Object.prototype&&Object.getPrototypeOf(value)!==null)||Reflect.ownKeys(value).length!==keys.length)return undefined;
  const out:Record<string,unknown>={};
  for(const key of keys){const d=Object.getOwnPropertyDescriptor(value,key);if(!d?.enumerable||!("value" in d))return undefined;out[key]=d.value;}
  return out;
}
function basisFor(p:Props):Basis|undefined{
  const t=p.task,b=t.workflow_binding;
  if(!p.fresh||p.workflowObserved||!workspaceOK(p.workspace)||!taskID(t.id)||!sha(t.workspace_hash)||!positive(t.revision)||t.revision<2||
    t.state!=="active"||t.completion||t.workflow||!Array.isArray(t.assignments)||t.assignments.length!==0||
    !rec(t.definition)||owns(t.definition,"issue_source")||!sha(t.definition.acceptance_digest)||
    !b||b.attached!==false||!workflowID(b.workflow_id)||b.plan_mode||b.prepared_goal_sequence_digest||b.goal_sequence_digest||b.recurring_series_id||b.recurring_slot_index||
    ["goal_parallel_batch_v1","goal_parallel_batch_second_v2","decision_delivery","decision_through_review","decision_through_review_bounded"].some(k=>owns(b,k))||
    !positive(b.authorized_revision)||b.authorized_revision!==t.revision-1||!positive(b.definition_revision)||!text(b.definition_id,256)||
    b.rework_attempts!==0||!positive(b.max_model_requests)||!sha(b.reviewed_plan_digest)||!sha(b.definition_artifact?.sha256)||!sha(b.config_fingerprint))return undefined;
  const request={workspace:p.workspace,workspace_hash:t.workspace_hash,task_id:t.id,prepared_revision:t.revision,workflow_id:b.workflow_id,definition_revision:b.definition_revision};
  return {request,reviewedTaskRevision:b.authorized_revision,plan:b.reviewed_plan_digest,definition:b.definition_artifact.sha256,config:b.config_fingerprint,acceptance:t.definition.acceptance_digest,limit:b.max_model_requests,
    identity:{workspace:p.workspace,workspaceHash:t.workspace_hash,taskId:t.id,workflowId:b.workflow_id,preparedRevision:t.revision,definitionRevision:b.definition_revision}};
}
/** ListSkills只给候选元数据，不证明单文件、明确手动调用或包的审阅身份。 */
function candidates(value:unknown):string[]|undefined{
  if(!Array.isArray(value)||Object.getPrototypeOf(value)!==Array.prototype||value.length>128||Reflect.ownKeys(value).length!==value.length+1)return undefined;
  const found=new Set<string>(),out:string[]=[];
  for(let i=0;i<value.length;i++){
    const d=Object.getOwnPropertyDescriptor(value,String(i));if(!d?.enumerable||!("value" in d)||!rec(d.value))return undefined;
    const row=d.value,keys=["name","disabled","manual_only",...(owns(row,"scope")?["scope"]:[]),...(owns(row,"description")?["description"]:[])];
    const item=exactObject(row,keys);
    if(!item||!skillName(item.name)||found.has(item.name)||typeof item.disabled!=="boolean"||typeof item.manual_only!=="boolean"||
      (owns(item,"scope")&&(typeof item.scope!=="string"||item.scope.length>128))||
      (owns(item,"description")&&(typeof item.description!=="string"||item.description.length>64*1024)))return undefined;
    // 描述不是本次资格材料，旧目录中合法的描述样式不影响候选筛选，且绝不显示。
    found.add(item.name);
    if(item.scope==="workspace"&&item.disabled===false&&item.manual_only===true)out.push(item.name);
  }
  return out.sort();
}
const reviewKeys=["review_digest","review_only","workspace_hash","task_id","prepared_revision","workflow_id","definition_revision","reviewed_task_revision","reviewed_plan_digest","definition_sha256","config_fingerprint","acceptance_digest","name","package_digest","skill_sha256","content_digest","source_digest","package_files","package_bytes","max_model_requests","provider_origin","provider_model","provider_protocol","provider_admission","provider_admission_status","max_input_tokens","max_output_tokens","max_wall_time"];
const pinKeys=["package_digest","skill_sha256","content_digest","source_digest","review_digest"] as const;
const boundKeys=["workspace_hash","task_id","prepared_revision","workflow_id","definition_revision","name"] as const;
function exactReview(b:Basis,q:NativePreparedTaskSkillStartRequest,value:unknown):PreparedTaskSkillStartReview|undefined{
  const r=exactObject(value,reviewKeys);
  if(!r||r.review_only!==true||boundKeys.some(k=>r[k]!==q[k])||
    r.reviewed_task_revision!==b.reviewedTaskRevision||r.reviewed_plan_digest!==b.plan||r.definition_sha256!==b.definition||
    r.config_fingerprint!==b.config||r.acceptance_digest!==b.acceptance||r.max_model_requests!==b.limit||
    !pinKeys.every(k=>sha(r[k]))||r.package_files!==1||!positive(r.package_bytes)||r.package_bytes>64*1024||
    !origin(r.provider_origin)||!text(r.provider_model,256)||typeof r.provider_protocol!=="string"||!protocols.has(r.provider_protocol)||
    (r.provider_admission!=="required"&&r.provider_admission!=="optional")||
    (r.provider_admission_status!=="admitted"&&(r.provider_admission_status!=="not_admitted"||r.provider_admission!=="optional"))||
    !positive(r.max_input_tokens)||!positive(r.max_output_tokens)||!wallTime(r.max_wall_time))return undefined;
  return r as unknown as PreparedTaskSkillStartReview;
}
const unknownCode="manual_skill_first_dispatch_unconfirmed";
const errors=new Set(["invalid_request","waiting_approval","waiting_reconcile","config_drift","state_corrupt","session_continuation","active_run","policy_denied","cancelled","conflict","workflow_control_required","not_found","unavailable","provider","budget","internal","reconcile_busy","workflow_approval_stale","workflow_approval_busy","legacy_verification_unfinished","goal_worker_memory_first_dispatch_unconfirmed"]);
function exactAck(q:NativePreparedTaskSkillStartConfirmRequest,value:unknown):NativePreparedTaskSkillStartAck|undefined{
  if(!rec(value))return undefined;
  const r=exactObject(value,[...boundKeys,...pinKeys,"status",...(owns(value,"error_code")?["error_code"]:[])]);
  if(!r||[...boundKeys,...pinKeys].some(k=>r[k]!==q[k]))return undefined;
  if(r.status==="unconfirmed"){if(r.error_code!==unknownCode)return undefined;}
  else if(r.status!=="returned"||(owns(r,"error_code")&&(typeof r.error_code!=="string"||!errors.has(r.error_code))))return undefined;
  return r as unknown as NativePreparedTaskSkillStartAck;
}

export default function PreparedTaskManualSkillStartPanel(p:Props){
  const b=basisFor(p);
  return b&&desktop.nativePreparedTaskSkillStartAvailable?.()===true?
    <ManualSkillOwner key={JSON.stringify(b)} basis={b} attempts={p.attempts} onAttemptsChanged={p.onAttemptsChanged}/>:null;
}
function ManualSkillOwner({basis:b,attempts,onAttemptsChanged}:{basis:Basis;attempts:GoalFirstStartAttempts;onAttemptsChanged:()=>void}){
  const [available,setAvailable]=useState(false);
  const [names,setNames]=useState<string[]|null>(null),[selected,setSelected]=useState("");
  const [shown,setShown]=useState<{query:NativePreparedTaskSkillStartRequest;review:PreparedTaskSkillStartReview}|null>(null);
  const [allowSkill,setAllowSkill]=useState(false),[allowModel,setAllowModel]=useState(false),[busy,setBusy]=useState<"list"|"preview"|"confirm"|null>(null);
  const [error,setError]=useState(""),[ack,setAck]=useState<NativePreparedTaskSkillStartAck|null>(null);
  const owner=useRef<symbol|null>(null),generation=useRef(0),mounted=useRef(false);
  const notify=()=>{try{onAttemptsChanged();}catch{/* 已领取原身份不受提示异常影响。 */}};
  useLayoutEffect(()=>{mounted.current=true;return()=>{mounted.current=false;generation.current++;owner.current=null;};},[]);
  useEffect(()=>{
    let live=true;
    void desktop.preparedTaskSkillStartAvailable().then(v=>{if(live)setAvailable(v===true);},()=>{if(live)setAvailable(false);});
    return()=>{live=false;};
  },[]);
  const attempt=findGoalFirstStartAttempt(attempts,b.identity),capacity=attempts.size>=goalFirstStartAttemptLimit;
  const actual=()=>available&&desktop.nativePreparedTaskSkillStartAvailable?.()===true;
  const current=(token:symbol,id:number)=>mounted.current&&owner.current===token&&generation.current===id;
  const clear=()=>{generation.current++;owner.current=null;setBusy(null);setShown(null);setAllowSkill(false);setAllowModel(false);setAck(null);setError("");};
  const choose=(v:string)=>{clear();setSelected(names?.includes(v)?v:"");};
  const list=async()=>{
    if(owner.current||attempt||capacity||!actual())return;
    clear();setNames(null);setSelected("");
    const token=Symbol(),id=++generation.current;owner.current=token;setBusy("list");
    try{
      const value=await desktop.listSkills({workspace:b.request.workspace});
      if(!current(token,id))return;
      const found=candidates(value);
      if(!actual()||!found)throw Error("unverified candidates");
      setNames(found);
    }catch{if(current(token,id))setError("未能核对当前工作区技能候选。没有安装、启用或发送模型请求。");}
    finally{if(current(token,id)){owner.current=null;setBusy(null);}}
  };
  const preview=async()=>{
    if(owner.current||!names?.includes(selected)||!skillName(selected)||attempt||capacity||!actual())return;
    clear();const query={...b.request,name:selected},token=Symbol(),id=++generation.current;owner.current=token;setBusy("preview");
    try{
      const value=await desktop.previewPreparedTaskSkillStartNative(query);
      if(!current(token,id))return;
      const review=exactReview(b,query,value);
      if(!actual()||!review)throw Error("unverified selected skill");
      setShown({query,review});
    }catch{if(current(token,id))setError("未能核对同一原准备任务、所选技能的当前精确包或本机模型配置与预算。未发送模型请求。");}
    finally{if(current(token,id)){owner.current=null;setBusy(null);}}
  };
  const confirm=async()=>{
    if(owner.current||!shown||!allowSkill||!allowModel||!actual()||!exactReview(b,shown.query,shown.review))return;
    if(!claimGoalFirstStartAttempt(attempts,b.identity,"skill")){setError("原工作流已提交首次启动或本会话记录达到上限；不会重复启动。");return;}
    const r=shown.review,query:NativePreparedTaskSkillStartConfirmRequest={...shown.query,package_digest:r.package_digest,skill_sha256:r.skill_sha256,content_digest:r.content_digest,source_digest:r.source_digest,review_digest:r.review_digest,allow_skill_send:true,allow_model_send:true};
    const token=Symbol();owner.current=token;setBusy("confirm");setShown(null);setAllowSkill(false);setAllowModel(false);setError("");notify();
    let state:"returned"|"unconfirmed"="unconfirmed";
    try{
      const got=exactAck(query,await desktop.confirmPreparedTaskSkillStartNative(query));
      if(!got||!actual())throw Error("unverified original receipt");
      state=got.status;
      if(mounted.current&&owner.current===token)setAck(got);
    }catch{if(mounted.current&&owner.current===token)setError("原首次启动回执尚未核实。请核对原任务和工作流记录，不要重复启动。");}
    finally{settleGoalFirstStartAttempt(attempts,b.identity,state);notify();if(mounted.current&&owner.current===token){owner.current=null;setBusy(null);}}
  };
  if(!available)return null;
  return <section aria-label="首次启动时明确选择一条已审技能" className="wb-wf-history-record" style={{minWidth:0,maxWidth:"100%",gridTemplateColumns:"minmax(0, 1fr)",overflowWrap:"anywhere"}}>
    <h3>首次启动时使用一条已审技能（可选）</h3>
    <p>只在你明确选择并核对当前原包后才提供给原首 Worker 按需加载。不自动选取、安装、启用或授予工具权限；原审批和人工验收不变。</p>
    {attempt?<div role="status">
      <p>本应用会话中原工作流已有首次启动记录（准备修订 {attempt.preparedRevision}、定义修订 {attempt.definitionRevision}）。{attempt.state==="returned"?"宿主已返回，但不代表技能已加载、任务完成或已验收。":attempt.state==="unconfirmed"?"原首次启动回执尚未核实。":"正在等待原首次启动回执。"}</p>
      {ack?.status==="returned"&&ack.error_code==="waiting_approval"&&<p>原流程明确返回待人工审批。请查看原任务，不在这里批准。</p>}
      {ack?.status==="returned"&&ack.error_code==="waiting_reconcile"&&<p>原流程明确返回待人工对账。请核对原操作。</p>}
      {ack?.status==="returned"&&ack.error_code&&!["waiting_approval","waiting_reconcile"].includes(ack.error_code)&&<p>原流程返回受阻，请核对原工作流与实际运行记录。</p>}
      <p>请手动核对原任务与工作流，不重复启动、重新准备或改用普通启动。</p>
    </div>:capacity?<p role="alert">本应用会话的首次启动记录已达上限，不能开始新确认。</p>:<>
      <button type="button" className="wb-secondary" disabled={!!busy} onClick={()=>void list()}>读取本机技能候选（只读）</button>
      {busy==="list"&&<p role="status">正在读取本机工作区技能候选…</p>}
      {names!==null&&<><p>这些名称仅表示当前目录中的启用、手动工作区候选；尚未核实精确包或本次使用资格。</p>
        {names.length===0?<p>未发现符合目录筛选的候选。</p>:<label>本次选择的技能 <select value={selected} onChange={e=>choose(e.currentTarget.value)} style={{minWidth:0,maxWidth:"100%",width:"100%"}}>
          <option value="">请选择（不默认选取）</option>{names.map(name=><option key={name} value={name}>{name}</option>)}
        </select></label>}
        <button type="button" className="wb-secondary" disabled={!selected||!!busy} onClick={()=>void preview()}>核对所选技能与原首启（只读）</button>
      </>}
      {busy==="preview"&&<p role="status">正在核对所选单一原包、准备任务、模型与预算…</p>}
      {shown&&<section aria-label="本次技能与模型发送预览" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere"}}>
        <p role="status">已核对当前所选精确单正文包及原首启。此预览不是模型发送、技能加载或验收授权。</p>
        <p>原任务 <code>{shown.review.task_id}</code> · 准备修订 {shown.review.prepared_revision} · 已审任务修订 {shown.review.reviewed_task_revision} · 定义修订 {shown.review.definition_revision}</p>
        <p>原工作流 <code>{shown.review.workflow_id}</code> · 工作区摘要 <code>{shown.review.workspace_hash}</code></p>
        <p>技能 <strong>{shown.review.name}</strong> · 已核对单一非可执行 SKILL.md，{shown.review.package_files} 文件 · {shown.review.package_bytes} 字节</p>
        <p>完整包 <code>{shown.review.package_digest}</code> · 原正文 <code>{shown.review.skill_sha256}</code></p>
        <p>内容快照 <code>{shown.review.content_digest}</code> · 本机来源 <code>{shown.review.source_digest}</code></p>
        <p>原计划 <code>{shown.review.reviewed_plan_digest}</code> · 冻结定义 <code>{shown.review.definition_sha256}</code></p>
        <p>验收合同 <code>{shown.review.acceptance_digest}</code> · 配置 <code>{shown.review.config_fingerprint}</code> · 本次审阅 <code>{shown.review.review_digest}</code></p>
        <p>模型发送目标：<code>{shown.review.provider_origin}</code> · <code>{shown.review.provider_model}</code> · {shown.review.provider_protocol}</p>
        <p>本机准入策略：{shown.review.provider_admission==="required"?"必需":"可选"} · {shown.review.provider_admission_status==="admitted"?"已有本机准入记录":"未记录准入（当前策略可选）"}</p>
        <p>冻结逻辑模型请求上限 {shown.review.max_model_requests} 次（非物理 HTTP 次数保证）；输入 {shown.review.max_input_tokens} tokens，输出 {shown.review.max_output_tokens} tokens，运行时长上限 {shown.review.max_wall_time}。</p>
        <p>只允许原首 Worker 按需明确加载上面这一份已核身份的技能；首次实际加载再次核验。技能说明是背景，不移交执行权限、不证明模型已使用或取得收益。</p>
        <label style={{display:"flex",gap:8,alignItems:"start"}}><input type="checkbox" style={{width:"auto"}} checked={allowSkill} onChange={e=>setAllowSkill(e.currentTarget.checked)}/>允许本次原首 Worker 按需加载上面这一条精确技能</label>
        <label style={{display:"flex",gap:8,alignItems:"start"}}><input type="checkbox" style={{width:"auto"}} checked={allowModel} onChange={e=>setAllowModel(e.currentTarget.checked)}/>允许按上面模型配置和预算首次启动原任务</label>
        <button type="button" className="wb-secondary" disabled={!allowSkill||!allowModel||!!busy} onClick={()=>void confirm()}>确认带已审技能首次启动</button>
      </section>}
    </>}
    {error&&<p role="alert">{error}</p>}
  </section>;
}
