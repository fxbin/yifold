/** 仅明确核对当前工作区的历史立项；选择原报告不代表复盘、执行或新的权限。 */
import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {DiscoveryAdoptionHistory} from "../desktop/types";

type Props={workspace:string;disabled:boolean;onOpenReport:(id:string)=>void};
const taskStates={active:"可安排（不表示执行中）",paused:"已暂停",completed:"已完成（任务状态）",cancelled:"已取消"} as const;
const gaps={
  root_limit:"本机记录范围超过扫描上限",
  study_limit:"探索记录超过本次扫描上限",
  invalid_receipt:"有原立项回执无法核对",
  root_changed:"读取期间记录发生变化",
  root_unavailable:"本机记录位置暂不可核对",
  verification_failed:"有原报告或任务当前状态无法核对",
  results_limit:"本次最多展示12项，尚有未展示记录",
} as const;
const coverage={complete:"本次完整覆盖",partial:"部分覆盖，仍可能存在未展示的立项",unavailable:"本机记录暂不可核对，不能当成没有立项"} as const;
const own=(o:object,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(o,k);
function exact(v:unknown,keys:string[]){
  return !!v&&typeof v==="object"&&!Array.isArray(v)&&Object.keys(v).length===keys.length&&keys.every(k=>own(v,k));
}
const matches=(v:unknown,p:RegExp)=>typeof v==="string"&&p.exec(v)?.[0]===v;
const sha=(v:unknown)=>matches(v,/^sha256:[0-9a-f]{64}$/)&&v!=="sha256:"+"0".repeat(64);
const study=(v:unknown)=>matches(v,/^study_[0-9a-f]{64}$/)&&v!=="study_"+"0".repeat(64);
const revision=(v:number)=>Number.isSafeInteger(v)&&v>0;
const choice=(v:number)=>Number.isSafeInteger(v)&&v>=0&&v%2===0;
function validTitle(s:unknown){
  return typeof s==="string"&&s.trim()===s&&!!s&&new TextEncoder().encode(s).length<=1024&&!/[\p{Cc}\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u.test(s);
}
function validList(v:DiscoveryAdoptionHistory,workspace:string){
  if(!exact(v,["workspace","workspace_hash","coverage","entries","gaps"])||v.workspace!==workspace||!sha(v.workspace_hash)||!own(coverage,v.coverage)||!Array.isArray(v.entries)||v.entries.length>12||
    !Array.isArray(v.gaps)||!v.gaps.every((g,i)=>own(gaps,g)&&(i===0||v.gaps[i-1]<g))||
    (v.coverage==="complete"?v.gaps.length!==0:v.gaps.length===0)||v.coverage==="unavailable"&&v.entries.length!==0)return false;
  const tasks=new Set<string>();
  return v.entries.every((r,i)=>{
    if(!exact(r,["study_id","task_id","pick","choice_revision","report_digest","title","task_revision","task_state"])||
      !study(r.study_id)||!matches(r.task_id,/^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/)||tasks.has(r.task_id)||
      (i>0&&v.entries[i-1].study_id>=r.study_id)||(r.pick!==1&&r.pick!==2)||!choice(r.choice_revision)||!revision(r.task_revision)||!sha(r.report_digest)||
      !validTitle(r.title)||!own(taskStates,r.task_state))return false;
    tasks.add(r.task_id);return true;
  });
}

// Unmount the original owner on every workspace change, including A -> B -> A.
export default function DiscoveryAdoptionHistoryPanel(props:Props){
  return <WorkspaceHistory key={props.workspace} {...props}/>;
}
function WorkspaceHistory({workspace,disabled,onOpenReport}:Props){
  const generation=useRef(0),inFlight=useRef(false),mounted=useRef(false);
  const stateScope=useRef(disabled);
  if(stateScope.current!==disabled){
    stateScope.current=disabled;
    if(disabled){++generation.current;inFlight.current=false;}
  }
  const [result,setResult]=useState<DiscoveryAdoptionHistory>();
  const [loading,setLoading]=useState(false);
  const [error,setError]=useState("");
  useEffect(()=>{mounted.current=true;return()=>{mounted.current=false;++generation.current;inFlight.current=false;};},[]);
  useEffect(()=>{if(disabled)setLoading(false);},[disabled]);
  const capable=()=>desktop.nativeDiscoveryAdoptionHistoryAvailable?.()===true;
  async function read(){
    if(!mounted.current||stateScope.current||inFlight.current||!capable())return;
    const token=++generation.current;
    inFlight.current=true;setLoading(true);setResult(undefined);setError("");
    const current=()=>mounted.current&&generation.current===token&&!stateScope.current&&capable();
    try{
      const v=await desktop.listDiscoveryAdoptionHistoryNative({workspace});
      if(!current())return;
      if(!validList(v,workspace))throw new Error();
      setResult(v);
    }catch{
      if(current())setError("本工作区已立项实验无法核对；仍可手动输入原报告编号。");
    }finally{
      if(mounted.current&&generation.current===token){inFlight.current=false;setLoading(false);}
    }
  }
  function open(id:string){
    if(!mounted.current||stateScope.current||inFlight.current||!capable()||!result?.entries.some(r=>r.study_id===id))return;
    onOpenReport(id);
  }
  if(!capable())return null;
  return <section className="ah-signal-evidence" aria-label="本工作区已立项实验" style={{overflowWrap:"anywhere",minWidth:0}}>
    <button className="ah-report-entry" type="button" disabled={disabled||loading} onClick={()=>void read()}>
      {result?"重新读取本工作区已立项实验":"查看本工作区已立项实验"}
    </button>
    {loading&&<p role="status">正在核对本工作区已立项实验…</p>}
    {error&&<p role="alert">{error}</p>}
    {result&&<>
      <p>{coverage[result.coverage]}</p>
      <p>仅核对本次读取时的原立项与当前任务状态；不证明已复盘、试验有效或产生收益。选择原报告后仍须独立核对原试验复盘。</p>
      {result.gaps.length>0&&<div><strong>覆盖缺口</strong><ul>{result.gaps.map(g=><li key={g}>{gaps[g as keyof typeof gaps]}</li>)}</ul></div>}
      {result.entries.map(row=><div className="ah-signal-evidence" key={row.study_id}>
        <strong>{row.title}</strong><p>原选项 {row.pick} · {taskStates[row.task_state as keyof typeof taskStates]} · 任务修订 {row.task_revision}</p>
        <button type="button" aria-label={"查看原报告："+row.study_id} disabled={disabled||loading} onClick={()=>open(row.study_id)}>查看原报告</button>
        <details><summary>原记录编号</summary><dl><dt>报告编号</dt><dd><code>{row.study_id}</code></dd><dt>任务编号</dt><dd><code>{row.task_id}</code></dd></dl></details>
      </div>)}
      {!result.entries.length&&result.coverage==="complete"&&<p>本次完整覆盖没有可展示的已立项实验。</p>}
    </>}
  </section>;
}
