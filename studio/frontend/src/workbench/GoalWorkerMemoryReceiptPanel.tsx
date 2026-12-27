/** 当前已观测原 Run 创建锚的明确本机历史参考核对，不是记忆召回或送达证明。 */
import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {GoalWorkerMemoryReceipt,NativeGoalWorkerMemoryReceiptRequest} from "../desktop/types";

type Props={workspace:string;runId:string;workspaceHash:string;creationSeq:1;creationEventHash:string};
const rec=(v:unknown):v is Record<string,unknown>=>!!v&&typeof v==="object"&&!Array.isArray(v);
const keys=(v:Record<string,unknown>,list:string[])=>Object.keys(v).length===list.length&&list.every(k=>Object.prototype.hasOwnProperty.call(v,k));
const matches=(v:unknown,pattern:RegExp):v is string=>typeof v==="string"&&pattern.exec(v)?.[0]===v;
const hex=(v:unknown):v is string=>matches(v,/^[a-f0-9]{64}$/)&&v!=="0".repeat(64);
const digest=(v:unknown):v is string=>matches(v,/^sha256:[a-f0-9]{64}$/)&&v!=="sha256:"+"0".repeat(64);
const taskID=(v:unknown):v is string=>matches(v,/^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/);
const runID=(v:unknown):v is string=>matches(v,/^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/);
const workflowID=(v:unknown):v is string=>matches(v,/^wf_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/)||(matches(v,/^wf_reviewed_limit_[a-f0-9]{64}$/)&&v!=="wf_reviewed_limit_"+"0".repeat(64));
const positive=(v:unknown):v is number=>typeof v==="number"&&Number.isSafeInteger(v)&&v>0;
const criterion=(v:unknown):v is string=>matches(v,/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/);
const candidateID=(v:unknown):v is string=>matches(v,/^mem_[a-f0-9]{64}$/)&&v!=="mem_"+"0".repeat(64);
function date(v:unknown):boolean{
  if(!matches(v,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,8}[1-9])?Z$/)||v.slice(0,4)==="0000")return false;
  const t=Date.parse(v);
  return Number.isFinite(t)&&new Date(t).toISOString().slice(0,19)===v.slice(0,19)&&v!=="0001-01-01T00:00:00Z";
}

function request(p:Props):NativeGoalWorkerMemoryReceiptRequest|undefined{
  return typeof p.workspace==="string"&&p.workspace!==""&&p.workspace.trim()===p.workspace&&digest(p.workspaceHash)&&runID(p.runId)&&
    p.creationSeq===1&&hex(p.creationEventHash)?{workspace:p.workspace,workspace_hash:p.workspaceHash,run_id:p.runId,creation_seq:1,creation_event_hash:p.creationEventHash}:undefined;
}

/** 独立防御：错 scope、额外正文、漂移结果不进入渲染，即使其他入口已做过验证。 */
function exactReceipt(q:NativeGoalWorkerMemoryReceiptRequest,v:unknown):v is GoalWorkerMemoryReceipt{
  if(!rec(v)||v.workspace_hash!==q.workspace_hash||v.run_id!==q.run_id||v.creation_seq!==q.creation_seq||v.creation_event_hash!==q.creation_event_hash||
    (v.status!=="recorded"&&v.status!=="not_applicable"))return false;
  const envelope=["workspace_hash","run_id","creation_seq","creation_event_hash","status"];
  if(v.status==="not_applicable")return keys(v,envelope);
  const r=v.reference;
  if(!keys(v,[...envelope,"reference"])||!rec(r)||!keys(r,[
    "source_task_id","source_task_revision","source_review_run_id","source_criterion_id","source_evidence_sha256",
    "target_task_id","target_workflow_id","target_prepared_revision","candidate_id","expires_at","reference_digest","material_sha256",
    "material_bytes","previous_sequence_digest","current_sequence_digest","accepted_prefix","statement_sha256","wire_proof"
  ]))return false;
  return taskID(r.source_task_id)&&taskID(r.target_task_id)&&r.source_task_id!==r.target_task_id&&positive(r.source_task_revision)&&positive(r.target_prepared_revision)&&r.target_prepared_revision>=2&&
    runID(r.source_review_run_id)&&r.source_review_run_id!==q.run_id&&criterion(r.source_criterion_id)&&digest(r.source_evidence_sha256)&&
    workflowID(r.target_workflow_id)&&candidateID(r.candidate_id)&&date(r.expires_at)&&digest(r.reference_digest)&&digest(r.material_sha256)&&
    positive(r.material_bytes)&&r.material_bytes<=16*1024&&digest(r.previous_sequence_digest)&&digest(r.current_sequence_digest)&&
    r.previous_sequence_digest!==r.current_sequence_digest&&positive(r.accepted_prefix)&&r.accepted_prefix<32&&digest(r.statement_sha256)&&
    r.wire_proof==="not_bound_to_material";
}

export default function GoalWorkerMemoryReceiptPanel(props:Props){
  const q=request(props),native=desktop.nativeGoalWorkerMemoryReceiptAvailable?.()===true;
  return q&&native?<ReceiptOwner key={JSON.stringify(q)} query={q}/>:null;
}

function ReceiptOwner({query:q}:{query:NativeGoalWorkerMemoryReceiptRequest}){
  const [available,setAvailable]=useState(false),[busy,setBusy]=useState(false);
  const [receipt,setReceipt]=useState<GoalWorkerMemoryReceipt|null>(null),[error,setError]=useState(false);
  const active=useRef<symbol|null>(null),mounted=useRef(false);
  useLayoutEffect(()=>{mounted.current=true;return()=>{mounted.current=false;active.current=null;};},[]);
  useEffect(()=>{
    let current=true;
    // 仅探测平台能力，不读取业务记录。旧宿主、Web 与 Demo 无入口。
    void desktop.goalWorkerMemoryReceiptAvailable().then(x=>{if(current)setAvailable(x===true);},()=>{if(current)setAvailable(false);});
    return()=>{current=false;};
  },[]);
  const inspect=async()=>{
    if(!mounted.current||!available||active.current||desktop.nativeGoalWorkerMemoryReceiptAvailable?.()!==true)return;
    const token=Symbol();active.current=token;setBusy(true);setReceipt(null);setError(false);
    try{
      const result=await desktop.readGoalWorkerMemoryReceiptNative(q);
      if(!mounted.current||active.current!==token)return;
      if(!exactReceipt(q,result))throw new Error("unverified historical reference");
      setReceipt(result);
    }catch{
      if(mounted.current&&active.current===token)setError(true);
    }finally{
      if(mounted.current&&active.current===token){active.current=null;setBusy(false);}
    }
  };
  if(!available)return null;
  const r=receipt?.status==="recorded"?receipt.reference:undefined;
  return <section aria-label="本次历史参考记录" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h4>本次历史参考记录（可选）</h4>
    <p>仅核对当前原 Run 创建记录中是否绑定了一条跨批次历史标准。本次读取不选择记忆、不发送模型、不执行任务。</p>
    <p>原 Run <code>{q.run_id}</code> · 创建序号 {q.creation_seq} · 创建事件摘要 <code>{q.creation_event_hash}</code></p>
    <button className="wb-secondary" type="button" disabled={busy} onClick={()=>void inspect()}>核对本次历史参考记录（只读）</button>
    {busy&&<p role="status">正在核对原 Run 创建记录…</p>}
    {error&&<p role="alert">无法核对原 Run 的历史参考记录，未确认结果。请核对所选原 Run 后手动再读；不会自动重试或使用历史材料。</p>}
    {receipt?.status==="not_applicable"&&<p role="status">本次原 Run 创建记录不适用此类明确选用的历史参考。这不代表没有普通任务前情。</p>}
    {r&&<section aria-label="已核对历史参考记录">
      <p role="status">原 Run 创建记录中核验到这条历史参考；不证明模型收到、采用或产生收益，也不代表本任务已验收。当前候选有效性未核验，不能据此重新使用。</p>
      <dl>
        <dt>来源任务</dt><dd><code>{r.source_task_id}</code> · 修订 {r.source_task_revision}</dd>
        <dt>来源独立审查 Run</dt><dd><code>{r.source_review_run_id}</code></dd>
        <dt>来源通过标准编号</dt><dd><code>{r.source_criterion_id}</code></dd>
        <dt>来源证据摘要</dt><dd><code>{r.source_evidence_sha256}</code></dd>
        <dt>目标任务</dt><dd><code>{r.target_task_id}</code> · 原准备修订 {r.target_prepared_revision}</dd>
        <dt>目标工作流</dt><dd><code>{r.target_workflow_id}</code></dd>
        <dt>历史候选编号</dt><dd><code>{r.candidate_id}</code></dd>
        <dt>原记录有效截止</dt><dd><time dateTime={r.expires_at}>{r.expires_at}</time>（不是当前有效性）</dd>
        <dt>原参考摘要</dt><dd><code>{r.reference_digest}</code></dd>
        <dt>原材料摘要与大小</dt><dd><code>{r.material_sha256}</code> · {r.material_bytes} 字节</dd>
        <dt>标准文本摘要</dt><dd><code>{r.statement_sha256}</code>（不显示正文）</dd>
        <dt>上一批序列摘要</dt><dd><code>{r.previous_sequence_digest}</code></dd>
        <dt>本批序列摘要</dt><dd><code>{r.current_sequence_digest}</code></dd>
        <dt>已验收前缀</dt><dd>{r.accepted_prefix} 项（原跨批次记录）</dd>
      </dl>
      <p className="wb-hint">这是原创建记录的本机核对，不核验现有记忆、模型请求送达或后续执行。切换 Run 后需重新明确读取。</p>
    </section>}
  </section>;
}
