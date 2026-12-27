/** 仅本机候选的明确停用安装及原证明冷读；不会启用、运行、刷新其他列表或重派。 */
import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import WorkspaceSkillCandidateEnablePanel from "./WorkspaceSkillCandidateEnablePanel";
import type {NativeWorkspaceSkillCandidateInstallRequest,NativeWorkspaceSkillCandidateInstallReadRequest,WorkspaceSkillCandidateReview,WorkspaceSkillCandidateInstallObservation} from "../desktop/types";

type Attempt={request:NativeWorkspaceSkillCandidateInstallRequest;state:"installed_disabled"|"unconfirmed"};
const attempts=new Map<string,Attempt>(),maxAttempts=1024;
const keyFor=(workspace:string,r:WorkspaceSkillCandidateReview)=>JSON.stringify([workspace,r.name,r.package_digest]);
const fixedUnknown="workspace_skill_candidate_install_unconfirmed";
function ownRecord(v:unknown,keys:string[]):Record<string,unknown>|undefined{
  if(!v||typeof v!=="object"||Array.isArray(v)||(Object.getPrototypeOf(v)!==Object.prototype&&Object.getPrototypeOf(v)!==null)||Reflect.ownKeys(v).length!==keys.length)return;
  const r:Record<string,unknown>={};
  for(const k of keys){const p=Object.getOwnPropertyDescriptor(v,k);if(!p?.enumerable||!("value" in p))return;r[k]=p.value;}
  return r;
}
const common=["workspace_hash","name","package_digest"];
const countKeys=["package_files","package_bytes"];
function echoes(r:Record<string,unknown>,q:NativeWorkspaceSkillCandidateInstallRequest){
  return r.workspace_hash===q.workspace_hash&&r.name===q.name&&r.package_digest===q.package_digest;
}
function counts(r:Record<string,unknown>,q:NativeWorkspaceSkillCandidateInstallRequest){
  return r.package_files===q.package_files&&r.package_bytes===q.package_bytes;
}
function exactAck(v:unknown,q:NativeWorkspaceSkillCandidateInstallRequest):Attempt["state"]|undefined{
  const good=ownRecord(v,["status",...common,...countKeys]);
  if(good&&good.status==="installed_disabled"&&echoes(good,q)&&counts(good,q))return "installed_disabled";
  const bad=ownRecord(v,["status",...common,...countKeys,"error_code"]);
  if(bad&&bad.status==="unconfirmed"&&bad.error_code===fixedUnknown&&echoes(bad,q)&&counts(bad,q))return "unconfirmed";
}
function exactObservation(v:unknown,q:NativeWorkspaceSkillCandidateInstallRequest):WorkspaceSkillCandidateInstallObservation|undefined{
  const good=ownRecord(v,["status",...common,...countKeys,"enabled"]);
  if(good&&good.status==="present"&&typeof good.enabled==="boolean"&&echoes(good,q)&&counts(good,q))return good as unknown as WorkspaceSkillCandidateInstallObservation;
  const bad=ownRecord(v,["status",...common]);
  if(bad&&bad.status==="unconfirmed"&&echoes(bad,q))return bad as unknown as WorkspaceSkillCandidateInstallObservation;
}
type Props={workspace:string;review:WorkspaceSkillCandidateReview|null;scopeVersion:number};
export default function WorkspaceSkillCandidateInstallPanel(props:Props){
  return desktop.nativeWorkspaceSkillCandidateInstallAvailable?.()===true?<InstallAvailability key={props.workspace} {...props}/>:<WorkspaceSkillCandidateEnablePanel key={props.scopeVersion} workspace={props.workspace}/>;
}
function InstallAvailability(props:Props){
  const [available,setAvailable]=useState<boolean|null>(null);
  useEffect(()=>{let current=true;void desktop.workspaceSkillCandidateInstallAvailable().then(v=>{if(current)setAvailable(v===true);},()=>{if(current)setAvailable(false);});return()=>{current=false;};},[]);
  return available===null?null:available?<InstallOwner key={props.scopeVersion} {...props}/>:<WorkspaceSkillCandidateEnablePanel key={props.scopeVersion} workspace={props.workspace}/>;
}
function InstallOwner({workspace,review}:Props){
  const [allow,setAllow]=useState(false),[busy,setBusy]=useState(false),[selected,setSelected]=useState("");
  const [reading,setReading]=useState(false),[observation,setObservation]=useState<WorkspaceSkillCandidateInstallObservation|null>(null);
  const [readFailed,setReadFailed]=useState(false);
  const [enableBusy,setEnableBusy]=useState(false),[enableGeneration,setEnableGeneration]=useState(0);
  const mount=useRef(false),installOwner=useRef<symbol|null>(null),coldOwner=useRef<symbol|null>(null);
  useLayoutEffect(()=>{mount.current=true;return()=>{mount.current=false;installOwner.current=null;coldOwner.current=null;};},[]);
  const actual=()=>desktop.nativeWorkspaceSkillCandidateInstallAvailable?.()===true;
  const originalKey=review?keyFor(workspace,review):"";
  const prior=originalKey?attempts.get(originalKey):undefined;
  const owned=[...attempts].filter(([,a])=>a.request.workspace===workspace);
  const chosen=selected?attempts.get(selected):undefined;
  const chosenHere=chosen?.request.workspace===workspace?chosen:undefined;
  const select=(value:string)=>{setEnableBusy(false);setEnableGeneration(v=>v+1);coldOwner.current=null;setReading(false);setObservation(null);setReadFailed(false);setSelected(value);};
  const install=async()=>{
    if(!review||!allow||!actual()||!originalKey||attempts.has(originalKey)||attempts.size>=maxAttempts||installOwner.current||busy||enableBusy)return;
    const q:NativeWorkspaceSkillCandidateInstallRequest={workspace,workspace_hash:review.workspace_hash,name:review.name,package_digest:review.package_digest,package_files:review.package_files,package_bytes:review.package_bytes,allow_install_disabled:true};
    const attempt:Attempt={request:q,state:"unconfirmed"};
    attempts.set(originalKey,attempt); // 原证明先占据本会话账位；未知也绝不重派。
    const token=Symbol();installOwner.current=token;setBusy(true);setAllow(false);select(originalKey);
    try{
      const response=await desktop.installWorkspaceSkillCandidateDisabledNative(q);
      if(mount.current&&installOwner.current===token&&actual()){
        const checked=exactAck(response,q);
        if(checked)attempt.state=checked;
      }
    }catch{/* 传输或格式不明时仅保留原证明，不声称失败、未安装或重派。 */}
    finally{if(mount.current&&installOwner.current===token){installOwner.current=null;setBusy(false);}}
  };
  const read=async()=>{
    if(!chosenHere||!actual()||coldOwner.current||busy||reading||enableBusy)return;
    setEnableGeneration(v=>v+1);
    const original=chosenHere.request,q:NativeWorkspaceSkillCandidateInstallReadRequest={workspace,workspace_hash:original.workspace_hash,name:original.name,package_digest:original.package_digest};
    const token=Symbol();coldOwner.current=token;setReading(true);setObservation(null);setReadFailed(false);
    try{
      const response=await desktop.readWorkspaceSkillCandidateInstallNative(q);
      if(!mount.current||coldOwner.current!==token)return;
      const checked=exactObservation(response,original);
      if(!checked||!actual())throw Error("original observation unconfirmed");
      setObservation(checked);
    }catch{if(mount.current&&coldOwner.current===token)setReadFailed(true);}
    finally{if(mount.current&&coldOwner.current===token){coldOwner.current=null;setReading(false);}}
  };
  const enablePanel=<WorkspaceSkillCandidateEnablePanel key={enableGeneration} workspace={workspace} original={chosenHere?.request} observed={observation} otherBusy={busy||reading} onConsumeOriginalObservation={()=>setObservation(null)} onBusyChange={setEnableBusy}/>;
  if(!review&&!owned.length)return enablePanel;
  return <section aria-label="明确停用安装候选技能" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere",marginTop:16,borderTop:"1px solid var(--wb-line)",paddingTop:14}}>
    <h4>单独批准停用安装</h4>
    <p>独立于上面的只读核对。仅把完全相同的候选包安装到当前工作区并保持停用；已有同名不得替换。内容摘要不证明实际效果或独立评估。不会启用、执行或发送模型请求，也不授予其他权限。</p>
    {review&&!prior&&attempts.size<maxAttempts&&<div>
      <p>本次原候选：<code>{review.name}</code> · <code>{review.package_digest}</code> · {review.package_files} 个文件 · {review.package_bytes} 字节</p>
      <label style={{display:"flex",gap:8,alignItems:"flex-start"}}>
        <input type="checkbox" checked={allow} onChange={e=>setAllow(e.currentTarget.checked)} style={{width:"auto",flexShrink:0,marginTop:3}}/>
        <span>明确允许将上面这一个原摘要候选安装到当前工作区且保持停用</span>
      </label>
      <button type="button" className="wb-secondary" disabled={!allow||busy||enableBusy} onClick={()=>void install()}>确认停用安装本次候选</button>
    </div>}
    {review&&prior&&<p role="status">本应用会话已提交该原候选的停用安装请求，不能重复派发。{prior.state==="installed_disabled"?"原直接回执确认停用安装。":"原回执尚未核实，不证明未安装。"}请明确选择原证明冷读当前事实。</p>}
    {review&&!prior&&attempts.size>=maxAttempts&&<p role="alert">本应用会话已有过多安装核对记录；为避免遗失未知记录，不再提交新安装。</p>}
    {busy&&<p role="status">等待原停用安装回执…</p>}
    {owned.length>0&&<div>
      <label>选择原停用安装证明
        <select value={selected} onChange={e=>select(e.currentTarget.value)} style={{width:"100%",maxWidth:"100%",minWidth:0}}>
          <option value="">请选择原证明（不自动读取）</option>
          {owned.map(([key,a])=><option key={key} value={key}>{a.request.name} · {a.request.package_digest}</option>)}
        </select>
      </label>
      {chosenHere&&<div style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere"}}>
        <p>原工作区摘要：<code>{chosenHere.request.workspace_hash}</code><br/>原技能：<code>{chosenHere.request.name}</code><br/>原完整包摘要：<code>{chosenHere.request.package_digest}</code><br/>{chosenHere.request.package_files} 个文件 · {chosenHere.request.package_bytes} 字节</p>
        <p>原直接安装回执：{chosenHere.state==="installed_disabled"?"停用安装已确认（历史事实，非当前状态）。":"尚未核实，不能认定未安装或失败。"}</p>
        <button className="wb-secondary" type="button" disabled={reading||busy||enableBusy} onClick={()=>void read()}>手动核对原安装证明的当前状态（只读）</button>
        {reading&&<p role="status">正在冷读原摘要的当前事实…</p>}
        {readFailed&&<p role="alert">原摘要当前状态无法核对；这不证明缺失或未安装。不得据此重复安装。</p>}
        {observation&&<section aria-label="原候选安装当前核对结果" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere"}}>
          {observation.status==="present"?<p role="status">当前核对到原精确摘要存在：{observation.enabled?"当前已启用":"当前已停用"}。只表示本次观察到的当前状态，不证明由上次安装产生。</p>:<p role="status">原精确摘要当前状态尚未核实，不证明缺失或未安装，也不证明前次失败。</p>}
          <p>核对原事实不会开启新的安装、启用或运行。旧已安装技能列表是另一次读取，不自动刷新。</p>
        </section>}
      </div>}
    </div>}
    {enablePanel}
  </section>;
}
