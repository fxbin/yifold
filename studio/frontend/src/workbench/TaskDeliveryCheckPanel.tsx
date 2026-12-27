/** 只读核对真实普通任务的指定本地 Git 候选，不授予任务验收或远端操作。 */
import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeTaskDeliveryCheck,NativeTaskDeliveryCheckRequest,TaskDetail,WorkflowInstanceView} from "../desktop/types";

type Props={workspace:string;task:TaskDetail;workflow:WorkflowInstanceView;fresh:boolean;onBusyChange?:(busy:boolean)=>void};
type Basis={request:Omit<NativeTaskDeliveryCheckRequest,"head">;phase:"completed"|"waiting_human";config:string;definition:string;plan:string;worker:string;program:string;review:string;observation:string;programEvidence:string;reviewEvidence:string;rework:number;reviewedManualSkill:boolean};

const oid=(v:unknown):v is string=>typeof v==="string"&&/^[a-f0-9]{40}$/.test(v)&&v!=="0".repeat(40);
const sha=(v:unknown):v is string=>typeof v==="string"&&/^sha256:[a-f0-9]{64}$/.test(v)&&v!=="sha256:"+"0".repeat(64);
const count=(v:unknown):v is number=>typeof v==="number"&&Number.isSafeInteger(v)&&v>=0;
const positive=(v:unknown):v is number=>count(v)&&v>0;
const text=(v:unknown):v is string=>typeof v==="string"&&v!==""&&v.trim()===v;
const rec=(v:unknown):v is Record<string,unknown>=>!!v&&typeof v==="object"&&!Array.isArray(v);
const owns=(v:object,key:string)=>Object.prototype.hasOwnProperty.call(v,key);
const special=(v:object,keys:string[])=>keys.some(k=>owns(v,k));
const taskID=(v:unknown):v is string=>typeof v==="string"&&/^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/.test(v);
const runID=(v:unknown):v is string=>typeof v==="string"&&/^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/.test(v);
const finiteWorkflowID=(v:unknown):v is string=>typeof v==="string"&&v.length===82&&/^wf_reviewed_limit_[a-f0-9]{64}$/.test(v)&&v!=="wf_reviewed_limit_"+"0".repeat(64);
const selectedSkillMarker="reviewed_manual_skill_selected_v1";
const managedProjection="reviewed_manual_skill_v1";
const workflowID=(v:unknown):v is string=>typeof v==="string"&&(/^wf_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/.test(v)||(/^wf_reviewed_limit_[a-f0-9]{64}$/.test(v)&&v!=="wf_reviewed_limit_"+"0".repeat(64)));

function reportProof(w:WorkflowInstanceView){
  const v=w.verification;
  if(!v||v.evaluation?.verdict!=="passed"||!runID(v.worker_run_id)||!runID(v.program_run_id)||!runID(v.review_run_id)||
    new Set([v.worker_run_id,v.program_run_id,v.review_run_id]).size!==3||special(v,["research_provenance","batch_research_provenance_v1","batch_second_research_provenance_v2"]))return undefined;
  const raw:unknown=v;
  if(!rec(raw)||!rec(raw.scope)||!Array.isArray(raw.scope.objects)||raw.scope.objects.length!==2||
    !Array.isArray(v.coverage?.entries)||v.coverage.entries.length!==2)return undefined;
  const objects=raw.scope.objects;
  const program=objects.find(x=>rec(x)&&x.id==="program"),review=objects.find(x=>rec(x)&&x.id==="review");
  if(!rec(program)||!rec(review)||program.kind!=="program"||review.kind!=="review"||!sha(program.version)||program.version!==review.version)return undefined;
  const evidence=(id:string)=>{
    const entry:unknown=v.coverage.entries.find(x=>x?.object_id===id);
    return rec(entry)&&entry.status==="completed"&&entry.subject_version===program.version&&rec(entry.evidence_ref)&&
      sha(entry.evidence_ref.sha256)&&positive(entry.evidence_ref.bytes)?entry.evidence_ref.sha256:undefined;
  };
  const programEvidence=evidence("program"),reviewEvidence=evidence("review");
  if(!programEvidence||!reviewEvidence)return undefined;
  return {worker:v.worker_run_id,program:v.program_run_id,review:v.review_run_id,observation:program.version,programEvidence,reviewEvidence};
}

/** 严格核对当前普通凭证，而不是由成功图标推测 Git 可核验资格。 */
function workflowBasis(task:TaskDetail,w:WorkflowInstanceView):Omit<Basis,"request">|undefined{
  const b=task.workflow_binding;
  if(!b||!workflowID(b.workflow_id)||b.plan_mode||w.plan_mode||special(b,["goal_parallel_batch_v1","worker_decision_delivery_v1","worker_decision_delivery_v2","worker_decision_delivery_bounded_v3"])||
    special(w,["parallel_v2","parallel_batch_v1","parallel_batch_second_v2"])||b.attached!==true||
    b.recurring_series_id||b.recurring_slot_index||!count(b.rework_attempts)||b.rework_attempts>3||!text(b.definition_id)||!positive(b.definition_revision)||
    !sha(b.definition_artifact?.sha256)||!sha(b.config_fingerprint)||w.workflow_id!==b.workflow_id||w.task_id!==task.id||
    w.workspace_hash!==task.workspace_hash||w.task_state!=="active"||!positive(w.sequence)||w.config_fingerprint!==b.config_fingerprint||
    w.definition?.id!==b.definition_id||w.definition.revision!==b.definition_revision||w.definition.artifact?.sha256!==b.definition_artifact.sha256||
    w.paused||w.pending_approval||w.pending_reconcile||!Array.isArray(w.steps))return undefined;
  const raw:unknown=w;
  if(rec(raw)&&owns(raw,"requires_reconcile")&&(!Array.isArray(raw.requires_reconcile)||raw.requires_reconcile.length>0))return undefined;
  // 可选的原生历史选择标记不证明实际技能已加载；成功回执才证明本次管理目录范围。
  // 旧宿主省略标记。不可把 false/null/继承或 accessor 误当作旧普通任务。
  const marker=Object.getOwnPropertyDescriptor(w,selectedSkillMarker);
  if(marker?(!marker.enumerable||!("value" in marker)||marker.value!==true):selectedSkillMarker in w)return undefined;
  const reviewedManualSkill=marker!==undefined;
  const plan=b.reviewed_plan_digest??"";
  let phase:Basis["phase"],rework=0;
  if(plan===""){
    if(w.finished!==true||w.phase!=="completed"||w.finish_state!=="completed"||w.resume_index!==-1||w.steps.length!==3)return undefined;
    phase="completed";
    const a=w.steps[0]?.attempts,p=w.steps[1]?.attempts,r=w.steps[2]?.attempts;
    if(!Array.isArray(a)||!a.length||!Array.isArray(p)||p.length!==a.length||!Array.isArray(r)||r.length!==1)return undefined;
    rework=a.length-1;
    if(rework>b.rework_attempts)return undefined;
  }else{
    const accept=w.steps[3];
    if(!sha(plan)||b.rework_attempts!==0||w.finished!==false||w.phase!=="waiting_human"||w.finish_state||w.resume_index!==3||
      w.steps.length!==4||accept?.id!=="accept"||accept.kind!=="accept"||accept.state!=="pending"||accept.run_id||
      (accept.attempts!==undefined&&(!Array.isArray(accept.attempts)||accept.attempts.length>0)))return undefined;
    phase="waiting_human";
  }
  if(reviewedManualSkill&&(!finiteWorkflowID(w.workflow_id)||phase!=="waiting_human"||rework!==0||
    !positive(b.max_model_requests)||b.prepared_goal_sequence_digest||b.goal_sequence_digest||owns(w,"host_launch_v1")||
    !w.steps.slice(0,3).every(step=>Array.isArray(step.attempts)&&step.attempts.length===1)))return undefined;
  const proof=reportProof(w);
  if(!proof)return undefined;
  const steps=[["worker","execute",proof.worker],["program","verify",proof.program],["review","review",proof.review]];
  if(!steps.every(([id,kind,run],i)=>w.steps[i]?.id===id&&w.steps[i].kind===kind&&w.steps[i].state==="succeeded"&&w.steps[i].run_id===run))return undefined;
  return {phase,config:b.config_fingerprint,definition:b.definition_artifact.sha256,plan,...proof,rework,reviewedManualSkill};
}

function basisFor(workspace:string,task:TaskDetail,w:WorkflowInstanceView):Basis|undefined{
  if(!text(workspace)||!taskID(task.id)||!sha(task.workspace_hash)||!positive(task.revision)||task.state!=="active"||task.completion||
    !Array.isArray(task.assignments)||task.assignments.length!==0||!task.definition||owns(task.definition,"issue_source")||!task.workflow)return undefined;
  const live=workflowBasis(task,w),cold=workflowBasis(task,task.workflow);
  if(!live||!cold||w.sequence!==task.workflow.sequence||JSON.stringify(live)!==JSON.stringify(cold))return undefined;
  return {request:{workspace,workspace_hash:task.workspace_hash,task_id:task.id,task_revision:task.revision,workflow_id:w.workflow_id,sequence:w.sequence!},...live};
}

function exactReceipt(b:Basis,q:NativeTaskDeliveryCheckRequest,value:unknown):value is NativeTaskDeliveryCheck{
  if(!rec(value))return false;
  const keys=["head","tree","parent","workspace_observation","files","bytes","task_id","task_revision","workflow_id","sequence","phase","workspace_hash","config_fingerprint","reviewed_plan_digest","definition_sha256","worker_run_id","program_run_id","review_run_id","program_evidence_sha256","review_evidence_sha256","verification_digest",...(b.rework>0?["rework_attempts_used"]:[]),...(b.reviewedManualSkill?["projection"]:[])];
  if(Object.keys(value).length!==keys.length||!keys.every(k=>owns(value,k)))return false;
  const projection=Object.getOwnPropertyDescriptor(value,"projection");
  if(b.reviewedManualSkill?(!projection?.enumerable||!("value" in projection)||projection.value!==managedProjection):"projection" in value)return false;
  return value.task_id===q.task_id&&value.task_revision===q.task_revision&&value.workflow_id===q.workflow_id&&value.sequence===q.sequence&&
    value.workspace_hash===q.workspace_hash&&value.head===q.head&&oid(value.tree)&&oid(value.parent)&&new Set([q.head,value.tree,value.parent]).size===3&&value.phase===b.phase&&
    value.config_fingerprint===b.config&&value.definition_sha256===b.definition&&value.reviewed_plan_digest===b.plan&&
    value.worker_run_id===b.worker&&value.program_run_id===b.program&&value.review_run_id===b.review&&
    value.workspace_observation===b.observation&&value.program_evidence_sha256===b.programEvidence&&value.review_evidence_sha256===b.reviewEvidence&&
    sha(value.verification_digest)&&positive(value.files)&&value.files<=2049&&count(value.bytes)&&value.bytes<=16*1024*1024&&(value.rework_attempts_used===undefined?0:value.rework_attempts_used)===b.rework&&
    !special(value,["omitted_tracked_files","issue_source_digest","recurring_series_id","recurring_slot_index"]);
}

/** 独立只读请求，不自动查 HEAD；作用域更换同步卸载旧候选与回执。 */
export default function TaskDeliveryCheckPanel({workspace,task,workflow,fresh,onBusyChange}:Props){
  const native=desktop.nativeTaskDeliveryCheckAvailable?.()===true;
  const [available,setAvailable]=useState(false);
  useEffect(()=>{
    if(!native){setAvailable(false);return;}
    let mounted=true;
    void desktop.taskDeliveryCheckAvailable().then(v=>{if(mounted)setAvailable(v===true);},()=>{if(mounted)setAvailable(false);});
    return()=>{mounted=false;};
  },[native]);
  const basis=fresh&&native&&available?basisFor(workspace,task,workflow):undefined;
  return basis?<DeliveryCheck key={JSON.stringify(basis)} basis={basis} onBusyChange={onBusyChange}/>:null;
}

function DeliveryCheck({basis,onBusyChange}:{basis:Basis;onBusyChange?:Props["onBusyChange"]}){
  const [head,setHead]=useState("");
  const [busy,setBusy]=useState(false);
  const [receipt,setReceipt]=useState<NativeTaskDeliveryCheck|null>(null);
  const [error,setError]=useState(false);
  const active=useRef<symbol|null>(null),generation=useRef(0);
  const busyCallback=useRef(onBusyChange);
  const notify=(value:boolean)=>{try{busyCallback.current?.(value);}catch{/* 只读结果与父提示独立。 */}};
  useLayoutEffect(()=>{busyCallback.current=onBusyChange;},[onBusyChange]);
  useLayoutEffect(()=>()=>{generation.current++;if(active.current){active.current=null;notify(false);}},[]);
  const change=(v:string)=>{generation.current++;setHead(v);setReceipt(null);setError(false);};
  const inspect=async()=>{
    if(active.current||!oid(head)||!desktop.nativeTaskDeliveryCheckAvailable?.())return;
    const token=Symbol(),id=++generation.current,q={...basis.request,head};
    active.current=token;setBusy(true);setReceipt(null);setError(false);notify(true);
    try{
      const result=await desktop.checkTaskDeliveryNative(q);
      if(active.current!==token||id!==generation.current)return;
      if(!exactReceipt(basis,q,result))throw new Error("unverified candidate");
      setReceipt(result);
    }catch{
      if(active.current===token&&id===generation.current)setError(true);
    }finally{
      if(active.current===token){active.current=null;setBusy(false);notify(false);}
    }
  };
  return <section aria-label="本地交付候选核验" style={{overflowWrap:"anywhere"}}>
    <h4>本地交付候选核验（可选）</h4>
    <p>输入你已准备的完整小写 Git 提交 SHA（40 位）。仅核对当前任务与工作流证据，不自动读取 HEAD、创建提交、执行程序或验收。</p>
    <p>任务 <code>{basis.request.task_id}</code> · 修订 {basis.request.task_revision}；工作流 <code>{basis.request.workflow_id}</code> · 序号 {basis.request.sequence}</p>
    <label>候选提交完整 SHA <input type="text" value={head} onChange={ev=>change(ev.currentTarget.value)} spellCheck={false} autoComplete="off" style={{maxWidth:"100%",width:"100%"}}/></label>
    <button type="button" className="wb-secondary" disabled={busy||!oid(head)} onClick={()=>void inspect()}>核对指定本地提交（只读）</button>
    {busy&&<p role="status">正在核对原候选与实际本机证据…</p>}
    {error&&<p role="alert">无法核对当前候选，未证明一致。请核对原任务或候选后手动再读；这不表示提交失败或已经验收。</p>}
    {receipt&&<section aria-label="本地候选核验结果">
      <p role="status">本次读取的本地候选与已核验工作区、程序验证及独立审查证据一致。仍需另行人工验收；不代表远端 PR、CI 或合并许可。</p>
      {basis.reviewedManualSkill&&<p className="wb-hint">原经核验的本机技能管理目录不计入 Git 源码文件或字节；已跟踪文件省略 0。该核对不是提交、远端核验或人工验收。</p>}
      <dl>
        <dt>候选提交</dt><dd><code>{receipt.head}</code></dd>
        <dt>Git 树</dt><dd><code>{receipt.tree}</code></dd>
        <dt>父提交</dt><dd><code>{receipt.parent}</code></dd>
        <dt>工作区观察</dt><dd><code>{receipt.workspace_observation}</code></dd>
        <dt>已核对文件</dt><dd>{receipt.files} 个 · {receipt.bytes} 字节</dd>
        <dt>实际返工次数</dt><dd>{receipt.rework_attempts_used??0}</dd>
        <dt>写入工作 Run</dt><dd><code>{receipt.worker_run_id}</code></dd>
        <dt>程序验证 Run</dt><dd><code>{receipt.program_run_id}</code></dd>
        <dt>程序证据摘要</dt><dd><code>{receipt.program_evidence_sha256}</code></dd>
        <dt>独立审查 Run</dt><dd><code>{receipt.review_run_id}</code></dd>
        <dt>独立审查摘要</dt><dd><code>{receipt.review_evidence_sha256}</code></dd>
        <dt>验证证据摘要</dt><dd><code>{receipt.verification_digest}</code></dd>
      </dl>
      <p className="wb-hint">这是本次本地观察，并非实时保证。任务、工作流或候选改变后需重新核验；不自动刷新或提交。</p>
    </section>}
  </section>;
}
