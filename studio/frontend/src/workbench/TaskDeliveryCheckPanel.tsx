/** 只读核对真实普通任务的指定本地 Git 候选，不授予任务验收或远端操作。 */
import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeTaskDeliveryCheck,NativeTaskDeliveryCheckRequest,NativeTaskDeliveryManagedSkillsRequest,NativeTaskDeliveryManagedSkillsCheck,TaskDeliveryManagedSkillCompanion,TaskDetail,WorkflowInstanceView} from "../desktop/types";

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

const companionName=(v:string)=>v.length<=64&&/^[a-z0-9]+(-[a-z0-9]+)*$/.exec(v)?.[0]===v&&!/^sk-[a-z0-9_-]{12,}$/.test(v);
type CompanionDraft={id:number;name:string;digest:string;bytes:string;state:""|"enabled"|"disabled"};
const blankCompanion=(id:number):CompanionDraft=>({id,name:"",digest:"",bytes:"",state:""});
function companionSet(drafts:CompanionDraft[]):TaskDeliveryManagedSkillCompanion[]|undefined{
  if(!drafts.length||drafts.length>7)return;
  const rows:TaskDeliveryManagedSkillCompanion[]=[];
  for(const d of drafts){
    const n=Number(d.bytes);
    if(!companionName(d.name)||d.digest.length!==71||!sha(d.digest)||/^[1-9][0-9]{0,4}$/.exec(d.bytes)?.[0]!==d.bytes||!positive(n)||n>65536||(d.state!=="enabled"&&d.state!=="disabled"))return;
    rows.push({name:d.name,package_digest:d.digest,package_files:1,package_bytes:n,enabled:d.state==="enabled"});
  }
  if(new Set(rows.map(r=>r.name)).size!==rows.length)return;
  return rows.sort((a,b)=>a.name<b.name?-1:a.name>b.name?1:0);
}
function exactManagedReceipt(b:Basis,q:NativeTaskDeliveryManagedSkillsRequest,value:unknown):NativeTaskDeliveryManagedSkillsCheck|undefined{
  if(!b.reviewedManualSkill||b.phase!=="waiting_human"||b.rework!==0||!rec(value)||(Object.getPrototypeOf(value)!==Object.prototype&&Object.getPrototypeOf(value)!==null))return;
  const keys=["head","tree","parent","workspace_observation","files","bytes","task_id","task_revision","workflow_id","sequence","phase","workspace_hash","config_fingerprint","reviewed_plan_digest","definition_sha256","worker_run_id","program_run_id","review_run_id","program_evidence_sha256","review_evidence_sha256","verification_digest","projection","managed_skill_count","managed_skill_set_digest"];
  if(Reflect.ownKeys(value).length!==keys.length)return;
  const row:Record<string,unknown>={};
  for(const k of keys){const p=Object.getOwnPropertyDescriptor(value,k);if(!p?.enumerable||!("value" in p))return;row[k]=p.value;}
  if(row.projection!=="reviewed_manual_skills_v2"||row.managed_skill_count!==q.companions.length+1||!sha(row.managed_skill_set_digest)||(row.managed_skill_set_digest as string).length!==71)return;
  if(["workspace_hash","workspace_observation","config_fingerprint","reviewed_plan_digest","definition_sha256","program_evidence_sha256","review_evidence_sha256","verification_digest"].some(k=>!sha(row[k])||(row[k] as string).length!==71))return;
  if(["head","tree","parent"].some(k=>!oid(row[k])||(row[k] as string).length!==40))return;
  // 新回执必须先满足全旧原任务、Git 与三Run证据身份；这里不调用旧入口。
  const {managed_skill_count:_,managed_skill_set_digest:__,projection:___,...base}=row;void _;void __;void ___;
  if(!exactReceipt(b,q,{...base,projection:managedProjection}))return;
  return row as unknown as NativeTaskDeliveryManagedSkillsCheck;
}

/** 独立只读请求，不自动查 HEAD；作用域更换同步卸载旧候选与回执。 */
export default function TaskDeliveryCheckPanel({workspace,task,workflow,fresh,onBusyChange}:Props){
  const native=desktop.nativeTaskDeliveryCheckAvailable?.()===true;
  const rawBasis=fresh?basisFor(workspace,task,workflow):undefined;
  const managedNative=rawBasis?.reviewedManualSkill===true&&desktop.nativeTaskDeliveryManagedSkillsAvailable?.()===true;
  const [available,setAvailable]=useState(false),[managedAvailable,setManagedAvailable]=useState(false);
  useEffect(()=>{
    if(!native){setAvailable(false);return;}
    let mounted=true;
    void desktop.taskDeliveryCheckAvailable().then(v=>{if(mounted)setAvailable(v===true);},()=>{if(mounted)setAvailable(false);});
    return()=>{mounted=false;};
  },[native]);
  useEffect(()=>{
    if(!managedNative){setManagedAvailable(false);return;}
    let mounted=true;
    void desktop.taskDeliveryManagedSkillsAvailable().then(v=>{if(mounted)setManagedAvailable(v===true);},()=>{if(mounted)setManagedAvailable(false);});
    return()=>{mounted=false;};
  },[managedNative]);
  const oldReady=native&&available,managedReady=managedNative&&managedAvailable;
  return rawBasis&&(oldReady||managedReady)?<DeliveryCheck key={JSON.stringify([rawBasis,native,managedNative])} basis={rawBasis} oldReady={oldReady} managedReady={managedReady} onBusyChange={onBusyChange}/>:null;
}

function DeliveryCheck({basis,oldReady,managedReady,onBusyChange}:{basis:Basis;oldReady:boolean;managedReady:boolean;onBusyChange?:Props["onBusyChange"]}){
  const [head,setHead]=useState(""),[headVersion,setHeadVersion]=useState(0),[managedBusy,setManagedBusy]=useState(false);
  const [busy,setBusy]=useState(false);
  const [receipt,setReceipt]=useState<NativeTaskDeliveryCheck|null>(null);
  const [error,setError]=useState(false);
  const active=useRef<symbol|null>(null),generation=useRef(0);
  const busyCallback=useRef(onBusyChange);
  const notify=(value:boolean)=>{try{busyCallback.current?.(value);}catch{/* 只读结果与父提示独立。 */}};
  useLayoutEffect(()=>{busyCallback.current=onBusyChange;},[onBusyChange]);
  useLayoutEffect(()=>()=>{generation.current++;if(active.current){active.current=null;notify(false);}},[]);
  const change=(v:string)=>{generation.current++;setHeadVersion(n=>n+1);setManagedBusy(false);setHead(v);setReceipt(null);setError(false);};
  const inspect=async()=>{
    if(active.current||managedBusy||!oldReady||!oid(head)||!desktop.nativeTaskDeliveryCheckAvailable?.())return;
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
    {oldReady&&<button type="button" className="wb-secondary" disabled={busy||managedBusy||!oid(head)} onClick={()=>void inspect()}>核对指定本地提交（只读）</button>}
    {busy&&<p role="status">正在核对原候选与实际本机证据…</p>}
    {error&&<p role="alert">无法核对当前候选，未证明一致。请核对原任务或候选后手动再读；这不表示提交失败或已经验收。</p>}
    {oldReady&&receipt&&<section aria-label="本地候选核验结果">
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
    {managedReady&&<ManagedDeliveryCheck key={headVersion} basis={basis} head={head} otherBusy={busy} onBusyChange={v=>{setManagedBusy(v);notify(v);}}/>}
  </section>;
}


/** 其他本机技能只作为显式管理目录集合核对，不作为模型材料或任务权限。 */
function ManagedDeliveryCheck({basis,head,otherBusy,onBusyChange}:{basis:Basis;head:string;otherBusy:boolean;onBusyChange:(v:boolean)=>void}){
  const [open,setOpen]=useState(false),[drafts,setDrafts]=useState<CompanionDraft[]>([blankCompanion(1)]),[allow,setAllow]=useState(false);
  const [busy,setBusy]=useState(false),[result,setResult]=useState<NativeTaskDeliveryManagedSkillsCheck|null>(null),[error,setError]=useState(false);
  const next=useRef(2),owner=useRef<symbol|null>(null),epoch=useRef(0),mounted=useRef(false),callback=useRef(onBusyChange);
  useLayoutEffect(()=>{callback.current=onBusyChange;},[onBusyChange]);
  useLayoutEffect(()=>{mounted.current=true;return()=>{mounted.current=false;epoch.current++;if(owner.current){owner.current=null;callback.current(false);}};},[]);
  const actual=()=>desktop.nativeTaskDeliveryManagedSkillsAvailable?.()===true;
  const companions=companionSet(drafts);
  const clear=()=>{epoch.current++;owner.current=null;setAllow(false);setResult(null);setError(false);if(busy){setBusy(false);callback.current(false);}};
  const edit=(id:number,patch:Partial<CompanionDraft>)=>{clear();setDrafts(rows=>rows.map(row=>row.id===id?{...row,...patch}:row));};
  const add=()=>{if(drafts.length>=7)return;clear();setDrafts(rows=>[...rows,blankCompanion(next.current++)]);};
  const remove=(id:number)=>{if(drafts.length<=1)return;clear();setDrafts(rows=>rows.filter(r=>r.id!==id));};
  const inspect=async()=>{
    if(!basis.reviewedManualSkill||!oid(head)||head.length!==40||!companions||!allow||owner.current||busy||otherBusy||!actual())return;
    const q:NativeTaskDeliveryManagedSkillsRequest={...basis.request,head,companions},token=Symbol(),v=++epoch.current;
    owner.current=token;setBusy(true);setAllow(false);setResult(null);setError(false);callback.current(true);
    try{
      const response=await desktop.checkTaskDeliveryManagedSkillsNative(q);
      if(!mounted.current||owner.current!==token||epoch.current!==v)return;
      const checked=exactManagedReceipt(basis,q,response);if(!checked||!actual())throw Error("unverified original delivery");
      setResult(checked);
    }catch{if(mounted.current&&owner.current===token&&epoch.current===v)setError(true);}
    finally{if(mounted.current&&owner.current===token&&epoch.current===v){owner.current=null;setBusy(false);callback.current(false);}}
  };
  return <section aria-label="多技能管理目录本地核验" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere",marginTop:16,borderTop:"1px solid var(--wb-line)",paddingTop:12}}>
    <h4>同时核对其他原技能管理项（可选）</h4>
    <p>只在原任务已明确使用的技能之外，按当前手动冷读证明填写 1–7 个同工作区原单文件包。原任务实际选择的技能由本机原运行证据确定；不要重复填写它。其他技能仅作管理目录核对，不证明已使用或获得权限。</p>
    {!open?<button type="button" className="wb-secondary" disabled={!oid(head)||head.length!==40||otherBusy} onClick={()=>setOpen(true)}>填写其他已核技能</button>:<>
      <p>使用同一原本地候选 SHA；每个包须 1 个文件、1–65536 字节、当前启用状态与完整摘要均已明确冷读核实。此处不会自动读取技能列表、原包或 HEAD。</p>
      {drafts.map((d,i)=><fieldset key={d.id} aria-label={"其他技能 "+(i+1)} style={{minWidth:0,maxWidth:"100%",padding:8,margin:"8px 0",border:"1px solid var(--wb-line)"}}>
        <legend>其他技能 {i+1}（固定 1 文件）</legend>
        <label>原技能名称 {i+1} <input value={d.name} maxLength={64} autoComplete="off" spellCheck={false} onChange={e=>edit(d.id,{name:e.currentTarget.value})} style={{width:"100%",minWidth:0,maxWidth:"100%"}}/></label>
        <label>原完整包摘要 {i+1} <input value={d.digest} maxLength={71} autoComplete="off" spellCheck={false} placeholder="sha256:…" onChange={e=>edit(d.id,{digest:e.currentTarget.value})} style={{width:"100%",minWidth:0,maxWidth:"100%"}}/></label>
        <label>原文件字节 {i+1} <input value={d.bytes} inputMode="numeric" autoComplete="off" maxLength={5} onChange={e=>edit(d.id,{bytes:e.currentTarget.value})} style={{width:"100%",minWidth:0,maxWidth:"100%"}}/></label>
        <label>原当前状态 {i+1} <select value={d.state} onChange={e=>edit(d.id,{state:e.currentTarget.value as CompanionDraft["state"]})} style={{width:"100%",minWidth:0,maxWidth:"100%"}}>
          <option value="">请选择（不默认选择）</option><option value="enabled">当前启用</option><option value="disabled">当前停用</option>
        </select></label>
        {drafts.length>1&&<button type="button" className="wb-ghost" onClick={()=>remove(d.id)}>移除其他技能 {i+1}</button>}
      </fieldset>)}
      <button type="button" className="wb-secondary" disabled={drafts.length>=7} onClick={add}>添加其他已核技能</button>
      <button type="button" className="wb-ghost" onClick={()=>{clear();setOpen(false);setDrafts([blankCompanion(next.current++)]);}}>收起并清除本次集合</button>
      {!companions&&<p>请完整填写不同名称的原证明；按名称升序核对。错误、重复或不完整时不能提交。</p>}
      {companions&&<section aria-label="本次其他技能精确核对集合">
        <p>按名称升序确认以下 {companions.length} 个其他包；加上原任务技能共 {companions.length+1} 个，仅核对管理目录范围。</p>
        <ol>{companions.map(c=><li key={c.name}><code>{c.name}</code><br/><code>{c.package_digest}</code><br/>1 文件 · {c.package_bytes} 字节 · {c.enabled?"当前启用":"当前停用"}</li>)}</ol>
        <label style={{display:"flex",gap:8,alignItems:"flex-start"}}><input type="checkbox" checked={allow} disabled={otherBusy||busy} style={{width:"auto",flexShrink:0,marginTop:3}} onChange={e=>setAllow(e.currentTarget.checked)}/><span>明确允许只读核对同一原候选与上述精确其他技能集合</span></label>
      </section>}
      <button type="button" className="wb-secondary" disabled={!companions||!allow||busy||otherBusy} onClick={()=>void inspect()}>核对含其他技能的本地提交（只读）</button>
    </>}
    {busy&&<p role="status">正在核对原候选和明确管理目录集合…</p>}
    {error&&<p role="alert">无法核对该确切集合与原本地候选，未证明一致；不会自动改用单技能核对、执行或重试。</p>}
    {result&&<section aria-label="多技能管理目录本地核验结果" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere"}}>
      <p role="status">本次本地候选与已核验工作区、实际程序验证及独立审查证据一致，管理目录内全部原包范围已核对。仍需另行人工验收。</p>
      <p>仅经核对的技能管理目录不计入 Git 源码文件或字节；已跟踪文件省略 0。其他技能不证明本任务使用或授权，不代表远端 PR、CI、合并、提交或验收许可。</p>
      <dl>
        <dt>经核管理技能总数（含任务原技能）</dt><dd>{result.managed_skill_count}</dd>
        <dt>本机实际管理集合摘要</dt><dd><code>{result.managed_skill_set_digest}</code></dd>
        <dt>候选提交、Git 树、父提交</dt><dd><code>{result.head}</code><br/><code>{result.tree}</code><br/><code>{result.parent}</code></dd>
        <dt>工作区观察</dt><dd><code>{result.workspace_observation}</code></dd>
        <dt>已核对文件</dt><dd>{result.files} 个 · {result.bytes} 字节</dd>
        <dt>原写入、程序验证、独立审查 Run</dt><dd><code>{result.worker_run_id}</code><br/><code>{result.program_run_id}</code><br/><code>{result.review_run_id}</code></dd>
        <dt>程序验证摘要、独立审查摘要、验证证据摘要</dt><dd><code>{result.program_evidence_sha256}</code><br/><code>{result.review_evidence_sha256}</code><br/><code>{result.verification_digest}</code></dd>
      </dl>
      <p className="wb-hint">集合摘要由本机从实际证据核对，不由客户端猜测。仅表示本次本地观察，非实时保证；变化需另行明确核对，不自动读取或提交。</p>
    </section>}
  </section>;
}
