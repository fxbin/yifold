/** 仅把当前单文件候选与用户明确指定的原已验收任务证据关联，不授予采用/执行权限。 */
import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeWorkspaceSkillCandidateSourceReviewRequest,WorkspaceSkillCandidateReview,WorkspaceSkillCandidateSourceReview} from "../desktop/types";

const matches=(v:unknown,re:RegExp):v is string=>typeof v==="string"&&re.exec(v)?.[0]===v;
const digest=(v:unknown):v is string=>matches(v,/^sha256:[0-9a-f]{64}$/)&&v!=="sha256:"+"0".repeat(64);
const eventHash=(v:unknown):v is string=>matches(v,/^[0-9a-f]{64}$/)&&v!=="0".repeat(64);
const taskID=(v:unknown):v is string=>matches(v,/^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/);
const runID=(v:unknown):v is string=>matches(v,/^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/);
const criterionID=(v:unknown):v is string=>matches(v,/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/);
const positive=(v:unknown):v is number=>typeof v==="number"&&Number.isSafeInteger(v)&&v>0;
function exact(v:unknown,keys:string[]):Record<string,unknown>|undefined{
  if(!v||typeof v!=="object"||Array.isArray(v)||(Object.getPrototypeOf(v)!==Object.prototype&&Object.getPrototypeOf(v)!==null)||Reflect.ownKeys(v).length!==keys.length)return;
  const r:Record<string,unknown>={};
  for(const k of keys){const p=Object.getOwnPropertyDescriptor(v,k);if(!p?.enumerable||!("value" in p))return;r[k]=p.value;}
  return r;
}
function checkIDs(v:unknown):string[]|undefined{
  if(!Array.isArray(v)||Object.getPrototypeOf(v)!==Array.prototype||v.length<1||v.length>32||Reflect.ownKeys(v).length!==v.length+1)return;
  const out:string[]=[];
  for(let i=0;i<v.length;i++){const p=Object.getOwnPropertyDescriptor(v,String(i));if(!p?.enumerable||!("value" in p)||!criterionID(p.value))return;out.push(p.value);}
  return new Set(out).size===out.length?out:undefined;
}
function receipt(q:NativeWorkspaceSkillCandidateSourceReviewRequest,v:unknown):WorkspaceSkillCandidateSourceReview|undefined{
  const r=exact(v,["review_only","workspace_hash","name","package_digest","package_files","package_bytes","source","worker_run_id","program_run_id","program_evidence_sha256","check_ids","skill_sha256","worker_patch_sequence","worker_patch_event_hash","review_read_sequence","review_read_event_hash"]);
  if(!r||r.review_only!==true||r.workspace_hash!==q.workspace_hash||r.name!==q.name||r.package_digest!==q.package_digest||r.package_files!==q.package_files||r.package_bytes!==q.package_bytes)return;
  const s=exact(r.source,["workspace_hash","task_id","task_revision","criterion_id","review_run_id","review_sequence","review_event_hash","acceptance_digest","evidence_sha256"]),checks=checkIDs(r.check_ids);
  if(!s||s.workspace_hash!==q.workspace_hash||s.task_id!==q.source_task_id||s.task_revision!==q.source_task_revision||s.criterion_id!==q.source_criterion_id||
    !runID(s.review_run_id)||!runID(r.worker_run_id)||!runID(r.program_run_id)||new Set([s.review_run_id,r.worker_run_id,r.program_run_id]).size!==3||
    !positive(s.review_sequence)||!eventHash(s.review_event_hash)||!digest(s.acceptance_digest)||!digest(s.evidence_sha256)||
    !digest(r.program_evidence_sha256)||!digest(r.skill_sha256)||!positive(r.worker_patch_sequence)||!eventHash(r.worker_patch_event_hash)||
    !positive(r.review_read_sequence)||!eventHash(r.review_read_event_hash)||r.review_read_sequence>=s.review_sequence||new Set([s.review_event_hash,r.review_read_event_hash,r.worker_patch_event_hash]).size!==3||!checks)return;
  return {...r,source:s,check_ids:checks} as unknown as WorkspaceSkillCandidateSourceReview;
}
type Props={workspace:string;candidate:WorkspaceSkillCandidateReview};
export default function WorkspaceSkillCandidateSourceReviewPanel(props:Props){
  return props.candidate.package_files===1&&desktop.nativeWorkspaceSkillCandidateSourceReviewAvailable?.()===true?<SourceOwner {...props}/>:null;
}
function SourceOwner({workspace,candidate}:Props){
  const [available,setAvailable]=useState(false),[task,setTask]=useState(""),[revision,setRevision]=useState(""),[criterion,setCriterion]=useState("");
  const [busy,setBusy]=useState(false),[error,setError]=useState(false),[result,setResult]=useState<WorkspaceSkillCandidateSourceReview|null>(null);
  const mounted=useRef(false),owner=useRef<symbol|null>(null),generation=useRef(0);
  useLayoutEffect(()=>{mounted.current=true;return()=>{mounted.current=false;owner.current=null;generation.current++;};},[]);
  useEffect(()=>{let live=true;void desktop.workspaceSkillCandidateSourceReviewAvailable().then(v=>{if(live)setAvailable(v===true);},()=>{if(live)setAvailable(false);});return()=>{live=false;};},[]);
  const actual=()=>available&&desktop.nativeWorkspaceSkillCandidateSourceReviewAvailable?.()===true;
  const valid=taskID(task)&&matches(revision,/^[1-9][0-9]{0,15}$/)&&positive(Number(revision))&&criterionID(criterion);
  const edit=(set:(v:string)=>void,value:string)=>{generation.current++;owner.current=null;setBusy(false);setError(false);setResult(null);set(value);};
  const current=(token:symbol,id:number)=>mounted.current&&owner.current===token&&generation.current===id;
  const inspect=async()=>{
    if(!valid||owner.current||!actual()||candidate.package_files!==1)return;
    const q:NativeWorkspaceSkillCandidateSourceReviewRequest={workspace,workspace_hash:candidate.workspace_hash,name:candidate.name,package_digest:candidate.package_digest,package_files:1,package_bytes:candidate.package_bytes,source_task_id:task,source_task_revision:Number(revision),source_criterion_id:criterion};
    const token=Symbol(),id=++generation.current;owner.current=token;setBusy(true);setResult(null);setError(false);
    try{
      const response=await desktop.reviewWorkspaceSkillCandidateSourceNative(q);
      if(!current(token,id))return;
      const checked=receipt(q,response);
      if(!checked||!actual())throw Error("source receipt not verified");
      setResult(checked);
    }catch{if(current(token,id))setError(true);}
    finally{if(current(token,id)){owner.current=null;setBusy(false);}}
  };
  if(!available)return null;
  return <section aria-label="原已验收技能来源核对" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere",marginTop:16,borderTop:"1px solid var(--wb-line)",paddingTop:14}}>
    <h4>核对原已验收任务来源（可选，只读）</h4>
    <p>只核对上面这一份单文件候选是否与用户明确指定的原已验收普通任务证据相符；不搜索、安装、启用或发送模型请求。不具备此项证据仍可独立审阅候选及决定是否采用。</p>
    <label>原已验收任务编号 <input type="text" value={task} maxLength={48} autoComplete="off" spellCheck={false} onChange={e=>edit(setTask,e.currentTarget.value)} style={{width:"100%",maxWidth:"100%",minWidth:0}}/></label>
    <label>原任务验收修订 <input type="text" inputMode="numeric" value={revision} maxLength={16} autoComplete="off" spellCheck={false} onChange={e=>edit(setRevision,e.currentTarget.value)} style={{width:"100%",maxWidth:"100%",minWidth:0}}/></label>
    <label>原验收标准编号 <input type="text" value={criterion} maxLength={64} autoComplete="off" spellCheck={false} onChange={e=>edit(setCriterion,e.currentTarget.value)} style={{width:"100%",maxWidth:"100%",minWidth:0}}/></label>
    <button type="button" className="wb-secondary" disabled={!valid||busy} onClick={()=>void inspect()}>核对当前候选与原验收证据（只读）</button>
    {busy&&<p role="status">正在核对指定原任务与当前候选…</p>}
    {error&&<p role="alert">无法核对当前候选与指定原任务证据的精确关联。不代表原任务未验收、候选无效或已获授权；可另行明确核对。</p>}
    {result&&<section aria-label="本次候选原验收来源证据" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere"}}>
      <p role="status">原文件同字节曾由独立审查完整读取；原选中标准及固定程序检查通过并人工验收。</p>
      <dl>
        <dt>原任务与验收修订</dt><dd><code>{result.source.task_id}</code> · {result.source.task_revision}</dd>
        <dt>原验收标准与固定检查</dt><dd><code>{result.source.criterion_id}</code> · {result.check_ids.map((id,i)=><span key={id}>{i>0?"、":""}<code>{id}</code></span>)}</dd>
        <dt>原写入 Worker Run</dt><dd><code>{result.worker_run_id}</code></dd>
        <dt>原程序验证 Run</dt><dd><code>{result.program_run_id}</code></dd>
        <dt>原独立审查 Run</dt><dd><code>{result.source.review_run_id}</code></dd>
        <dt>原单文件 SHA-256</dt><dd><code>{result.skill_sha256}</code></dd>
        <dt>当前完整候选包摘要</dt><dd><code>{result.package_digest}</code> · {result.package_files} 文件 · {result.package_bytes} 字节</dd>
      </dl>
      <details>
        <summary>原事件与证据锚点</summary>
        <dl>
          <dt>原写入事件序号与哈希</dt><dd>{result.worker_patch_sequence} · <code>{result.worker_patch_event_hash}</code></dd>
          <dt>独立审查完整读取事件</dt><dd>{result.review_read_sequence} · <code>{result.review_read_event_hash}</code></dd>
          <dt>独立审查原验收证据事件</dt><dd>{result.source.review_sequence} · <code>{result.source.review_event_hash}</code></dd>
          <dt>原验收合同摘要</dt><dd><code>{result.source.acceptance_digest}</code></dd>
          <dt>原程序证据摘要</dt><dd><code>{result.program_evidence_sha256}</code></dd>
          <dt>原独立审查证据摘要</dt><dd><code>{result.source.evidence_sha256}</code></dd>
        </dl>
      </details>
      <p className="wb-hint">这是历史证据关联，不证明候选本身已单独通过行为测试、实际有效、有收益或未来安全，也不授权安装、启用、执行或发送。采用与权限仍是另外的明确决定。</p>
    </section>}
  </section>;
}
