/** 已冷读的同一原包仅按当前状态另行明确启用或停用；不安装、不执行、不扩大权限。 */
import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeWorkspaceSkillCandidateEnableRequest,NativeWorkspaceSkillCandidateDisableRequest,NativeWorkspaceSkillCandidateInstallReadRequest,WorkspaceSkillCandidateInstallObservation} from "../desktop/types";

type ReadQ=NativeWorkspaceSkillCandidateInstallReadRequest;
type EnableQ=NativeWorkspaceSkillCandidateEnableRequest;
type Attempt={request:EnableQ;state:"enabled"|"unconfirmed"};
type DisableQ=NativeWorkspaceSkillCandidateDisableRequest;
type DisableAttempt={request:DisableQ;state:"disabled"|"unconfirmed"};
const attempts=new Map<string,Attempt>(),disableAttempts=new Map<string,DisableAttempt>(),limit=1024;
const key=(q:ReadQ)=>JSON.stringify([q.workspace,q.name,q.package_digest]);
const exact=(v:unknown,re:RegExp):v is string=>typeof v==="string"&&re.exec(v)?.[0]===v;
const sha=(v:unknown):v is string=>exact(v,/^sha256:[0-9a-f]{64}$/)&&v!=="sha256:"+"0".repeat(64);
const nameOK=(v:unknown):v is string=>exact(v,/^[a-z0-9]+(-[a-z0-9]+)*$/)&&v.length<=64;
const inRange=(n:unknown,a:number,b:number):n is number=>typeof n==="number"&&Number.isSafeInteger(n)&&n>=a&&n<=b;
const idFields=["workspace_hash","name","package_digest"],countFields=["package_files","package_bytes"];
function fields(v:unknown,keys:string[]):Record<string,unknown>|undefined{
  if(!v||typeof v!=="object"||Array.isArray(v)||(Object.getPrototypeOf(v)!==Object.prototype&&Object.getPrototypeOf(v)!==null)||Reflect.ownKeys(v).length!==keys.length)return;
  const r:Record<string,unknown>={};
  for(const k of keys){const d=Object.getOwnPropertyDescriptor(v,k);if(!d?.enumerable||!("value" in d))return;r[k]=d.value;}
  return r;
}
function same(r:Record<string,unknown>,q:ReadQ){return r.workspace_hash===q.workspace_hash&&r.name===q.name&&r.package_digest===q.package_digest;}
function toRead(q:ReadQ):ReadQ{return {workspace:q.workspace,workspace_hash:q.workspace_hash,name:q.name,package_digest:q.package_digest};}
function observation(v:unknown,q:ReadQ):WorkspaceSkillCandidateInstallObservation|undefined{
  const p=fields(v,["status",...idFields,...countFields,"enabled"]);
  if(p&&p.status==="present"&&same(p,q)&&typeof p.enabled==="boolean"&&inRange(p.package_files,1,512)&&inRange(p.package_bytes,1,8*1024*1024))
    return p as unknown as WorkspaceSkillCandidateInstallObservation;
  const u=fields(v,["status",...idFields]);
  if(u&&u.status==="unconfirmed"&&same(u,q))return u as unknown as WorkspaceSkillCandidateInstallObservation;
}
function ack(v:unknown,q:EnableQ):Attempt["state"]|undefined{
  const ok=fields(v,["status",...idFields,...countFields]);
  if(ok&&ok.status==="enabled"&&same(ok,q)&&ok.package_files===q.package_files&&ok.package_bytes===q.package_bytes)return "enabled";
  const u=fields(v,["status",...idFields,...countFields,"error_code"]);
  if(u&&u.status==="unconfirmed"&&u.error_code==="workspace_skill_candidate_enable_unconfirmed"&&same(u,q)&&u.package_files===q.package_files&&u.package_bytes===q.package_bytes)return "unconfirmed";
}
function disableAck(v:unknown,q:DisableQ):DisableAttempt["state"]|undefined{
  const ok=fields(v,["status",...idFields,...countFields]);
  if(ok&&ok.status==="disabled"&&same(ok,q)&&ok.package_files===q.package_files&&ok.package_bytes===q.package_bytes)return "disabled";
  const u=fields(v,["status",...idFields,...countFields,"error_code"]);
  if(u&&u.status==="unconfirmed"&&u.error_code==="workspace_skill_candidate_disable_unconfirmed"&&same(u,q)&&u.package_files===q.package_files&&u.package_bytes===q.package_bytes)return "unconfirmed";
}
type Original=ReadQ&{package_files:number;package_bytes:number};
type Props={
  workspace:string;original?:Original;observed?:WorkspaceSkillCandidateInstallObservation|null;
  otherBusy?:boolean;onConsumeOriginalObservation?:()=>void;onBusyChange?:(busy:boolean)=>void;
};
export default function WorkspaceSkillCandidateEnablePanel(props:Props){
  const mayEnable=desktop.nativeWorkspaceSkillCandidateEnableAvailable?.()===true,mayDisable=desktop.nativeWorkspaceSkillCandidateDisableAvailable?.()===true;
  return mayEnable||mayDisable?<StateAvailability key={props.workspace} {...props} mayEnable={mayEnable} mayDisable={mayDisable}/>:null;
}
function StateAvailability({mayEnable,mayDisable,...props}:Props&{mayEnable:boolean;mayDisable:boolean}){
  const [enableReady,setEnableReady]=useState(false),[disableReady,setDisableReady]=useState(false);
  useEffect(()=>{let live=true;setEnableReady(false);if(mayEnable)void desktop.workspaceSkillCandidateEnableAvailable().then(v=>{if(live)setEnableReady(v===true);},()=>{if(live)setEnableReady(false);});return()=>{live=false;};},[mayEnable]);
  useEffect(()=>{let live=true;setDisableReady(false);if(mayDisable)void desktop.workspaceSkillCandidateDisableAvailable().then(v=>{if(live)setDisableReady(v===true);},()=>{if(live)setDisableReady(false);});return()=>{live=false;};},[mayDisable]);
  return (mayEnable&&enableReady)||(mayDisable&&disableReady)?<EnableOwner {...props} enableReady={mayEnable&&enableReady} disableReady={mayDisable&&disableReady}/>:null;
}
function EnableOwner({workspace,original,observed,otherBusy=false,onConsumeOriginalObservation,onBusyChange,enableReady,disableReady}:Props&{enableReady:boolean;disableReady:boolean}){
  const [manual,setManual]=useState(false),[hash,setHash]=useState(""),[name,setName]=useState(""),[digest,setDigest]=useState("");
  const [selected,setSelected]=useState(""),[allow,setAllow]=useState(false),[reading,setReading]=useState(false),[enabling,setEnabling]=useState(false);
  const [selectedDisable,setSelectedDisable]=useState(""),[allowDisable,setAllowDisable]=useState(false),[disabling,setDisabling]=useState(false);
  const [view,setView]=useState<WorkspaceSkillCandidateInstallObservation|null>(null),[readFailed,setReadFailed]=useState(false);
  const mounted=useRef(false),readOwner=useRef<symbol|null>(null),mutationOwner=useRef<symbol|null>(null);
  useLayoutEffect(()=>{mounted.current=true;return()=>{mounted.current=false;readOwner.current=null;mutationOwner.current=null;};},[]);
  const actualEnable=()=>enableReady&&desktop.nativeWorkspaceSkillCandidateEnableAvailable?.()===true;
  const actualDisable=()=>disableReady&&desktop.nativeWorkspaceSkillCandidateDisableAvailable?.()===true;
  const actual=()=>actualEnable()||actualDisable();
  const originalHere=original?.workspace===workspace&&sha(original.workspace_hash)&&nameOK(original.name)&&sha(original.package_digest)?original:undefined;
  const originalView=originalHere?observation(observed,toRead(originalHere)):undefined;
  const verifiedOriginal=originalView?.status==="present"&&(originalView.package_files!==originalHere?.package_files||originalView.package_bytes!==originalHere?.package_bytes)?undefined:originalView;
  const q:ReadQ|undefined=manual?(sha(hash)&&nameOK(name)&&sha(digest)?{workspace,workspace_hash:hash,name,package_digest:digest}:undefined):originalHere?toRead(originalHere):undefined;
  const current=manual?view:verifiedOriginal;
  const present=current?.status==="present"&&q&&same(current as unknown as Record<string,unknown>,q)?current:undefined;
  const activeKey=q?key(q):"",prior=q?attempts.get(activeKey):undefined;
  const exactPrior=prior&&q&&prior.request.workspace_hash===q.workspace_hash?prior:undefined;
  const own=[...attempts].filter(([,entry])=>entry.request.workspace===workspace);
  const priorDisable=q?disableAttempts.get(activeKey):undefined,exactPriorDisable=priorDisable&&q&&priorDisable.request.workspace_hash===q.workspace_hash?priorDisable:undefined;
  const ownDisable=[...disableAttempts].filter(([,entry])=>entry.request.workspace===workspace);
  const clear=()=>{readOwner.current=null;mutationOwner.current=null;setReading(false);setEnabling(false);setDisabling(false);setAllow(false);setAllowDisable(false);setView(null);setReadFailed(false);onBusyChange?.(false);};
  const chooseManual=(value:boolean)=>{clear();setSelected("");setSelectedDisable("");setManual(value);};
  const edit=(f:(v:string)=>void,v:string)=>{clear();setManual(true);setSelected("");setSelectedDisable("");f(v);};
  const restore=(id:string,kind:"enable"|"disable"="enable")=>{
    clear();setManual(true);setSelected(kind==="enable"?id:"");setSelectedDisable(kind==="disable"?id:"");
    const entry=kind==="enable"?attempts.get(id):disableAttempts.get(id);if(entry?.request.workspace===workspace){setHash(entry.request.workspace_hash);setName(entry.request.name);setDigest(entry.request.package_digest);}
    else{setHash("");setName("");setDigest("");}
  };
  const read=async()=>{
    if(!manual||!q||!actual()||otherBusy||reading||enabling||disabling||readOwner.current||mutationOwner.current)return;
    const originalQ=toRead(q),token=Symbol();readOwner.current=token;setReading(true);setAllow(false);setAllowDisable(false);setView(null);setReadFailed(false);onBusyChange?.(true);
    try{const result=await desktop.readWorkspaceSkillCandidateInstallNative(originalQ);
      if(!mounted.current||readOwner.current!==token)return;
      const checked=observation(result,originalQ);if(!checked||!actual())throw Error("original observation unconfirmed");
      setView(checked);
    }catch{if(mounted.current&&readOwner.current===token)setReadFailed(true);}
    finally{if(mounted.current&&readOwner.current===token){readOwner.current=null;setReading(false);onBusyChange?.(false);}}
  };
  const enable=async()=>{
    if(!q||!present||present.enabled!==false||!allow||!actualEnable()||otherBusy||reading||enabling||disabling||readOwner.current||mutationOwner.current||attempts.has(activeKey)||attempts.size>=limit)return;
    const request:EnableQ={...toRead(q),package_files:present.package_files,package_bytes:present.package_bytes,allow_enable:true};
    const attempt:Attempt={request,state:"unconfirmed"};attempts.set(activeKey,attempt);
    const token=Symbol();mutationOwner.current=token;setEnabling(true);setAllow(false);setAllowDisable(false);onBusyChange?.(true);
    // 不能在已派发后仍把启用前的观测标成当前，也不能凭回执自动刷新。
    setView(null);if(originalHere&&request.workspace_hash===originalHere.workspace_hash&&request.name===originalHere.name&&request.package_digest===originalHere.package_digest)onConsumeOriginalObservation?.();
    try{
      const result=await desktop.enableWorkspaceSkillCandidateNative(request);
      if(mounted.current&&mutationOwner.current===token&&actualEnable()){
        const checked=ack(result,request);if(checked)attempt.state=checked;
      }
    }catch{/* 原证明留在会话账内，只能再明确冷读。 */}
    finally{if(mounted.current&&mutationOwner.current===token){mutationOwner.current=null;setEnabling(false);onBusyChange?.(false);}}
  };
  const disable=async()=>{
    if(!q||!present||present.enabled!==true||!allowDisable||!actualDisable()||otherBusy||reading||enabling||disabling||readOwner.current||mutationOwner.current||disableAttempts.has(activeKey)||disableAttempts.size>=limit)return;
    const request:DisableQ={...toRead(q),package_files:present.package_files,package_bytes:present.package_bytes,allow_disable:true};
    const attempt:DisableAttempt={request,state:"unconfirmed"};disableAttempts.set(activeKey,attempt);
    const token=Symbol();mutationOwner.current=token;setDisabling(true);setAllow(false);setAllowDisable(false);onBusyChange?.(true);
    setView(null);if(originalHere&&request.workspace_hash===originalHere.workspace_hash&&request.name===originalHere.name&&request.package_digest===originalHere.package_digest)onConsumeOriginalObservation?.();
    try{
      const result=await desktop.disableWorkspaceSkillCandidateNative(request);
      if(mounted.current&&mutationOwner.current===token&&actualDisable()){
        const checked=disableAck(result,request);if(checked)attempt.state=checked;
      }
    }catch{/* 只保原证明；当前事实必须再明确冷读，绝不盲目重派。 */}
    finally{if(mounted.current&&mutationOwner.current===token){mutationOwner.current=null;setDisabling(false);onBusyChange?.(false);}}
  };
  return <section aria-label="单独明确启用已核技能" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere",marginTop:16,borderTop:"1px solid var(--wb-line)",paddingTop:14}}>
    <h4>{disableReady?"原技能启用或停用（各自单独批准）":"单独批准启用原技能"}</h4>
    <p>只有明确冷读确认当前原摘要存在、且读取到所需当前状态，再单独批准，才可以{enableReady&&disableReady?"启用或停用":disableReady?"停用":"启用"}同一原包。安装、内容摘要、旧回执或当前状态均不证明实际效果、独立评估或任何工具权限；不会安装、运行技能或发送模型请求。</p>
    {originalHere&&!manual&&<p>沿用上面明确冷读的原证明：<code>{originalHere.name}</code> · <code>{originalHere.package_digest}</code></p>}
    {!manual&&<button type="button" className="wb-secondary" disabled={otherBusy||enabling||disabling} onClick={()=>chooseManual(true)}>手工输入原证明（重启恢复或另核）</button>}
    {manual&&<div>
      {originalHere&&<button type="button" className="wb-secondary" disabled={otherBusy||enabling||disabling} onClick={()=>chooseManual(false)}>返回上面原停用安装证明</button>}
      <p>从原回执复制工作区摘要、名称与完整包摘要；实际当前工作区由本机重新核验，不凭输入认定安装归属。</p>
      {own.length>0&&<label>选择本应用会话原启用证明
        <select value={selected} onChange={e=>restore(e.currentTarget.value)} style={{width:"100%",maxWidth:"100%",minWidth:0}}>
          <option value="">请选择原证明（不自动读取）</option>
          {own.map(([k,e])=><option key={k} value={k}>{e.request.name} · {e.request.package_digest}</option>)}
        </select>
      </label>}
      {ownDisable.length>0&&<label>选择本应用会话原停用证明
        <select value={selectedDisable} onChange={e=>restore(e.currentTarget.value,"disable")} style={{width:"100%",maxWidth:"100%",minWidth:0}}>
          <option value="">请选择原证明（不自动读取）</option>
          {ownDisable.map(([k,e])=><option key={k} value={k}>{e.request.name} · {e.request.package_digest}</option>)}
        </select>
      </label>}
      {(own.length>0||ownDisable.length>0)&&<p>选原证明只填入字段，不能自动读取或重派状态操作。</p>}
      <label>原回执工作区摘要 <input type="text" value={hash} maxLength={71} autoComplete="off" spellCheck={false} placeholder="sha256:…" onChange={e=>edit(setHash,e.currentTarget.value)} style={{width:"100%",maxWidth:"100%",minWidth:0}}/></label>
      <label>原回执技能名称 <input type="text" value={name} maxLength={64} autoComplete="off" spellCheck={false} onChange={e=>edit(setName,e.currentTarget.value)} style={{width:"100%",maxWidth:"100%",minWidth:0}}/></label>
      <label>原回执完整包摘要 <input type="text" value={digest} maxLength={71} autoComplete="off" spellCheck={false} placeholder="sha256:…" onChange={e=>edit(setDigest,e.currentTarget.value)} style={{width:"100%",maxWidth:"100%",minWidth:0}}/></label>
      <button type="button" className="wb-secondary" disabled={!q||otherBusy||reading||enabling||disabling} onClick={()=>void read()}>明确冷读手工原证明（只读）</button>
      {reading&&<p role="status">正在核对当前原摘要…</p>}
      {readFailed&&<p role="alert">原摘要当前无法核对；不证明缺失、未安装或未启用，不能据此重派。</p>}
      {view&&<section aria-label="手工原技能证明当前事实">
        {present?<p role="status">本次当前原摘要存在：{present.enabled?"当前已启用":"当前已停用"}；{present.package_files} 个文件 · {present.package_bytes} 字节。只表示当前事实，不证明由哪个操作产生。</p>:<p role="status">原摘要当前尚未核实，不证明缺失或未启用。</p>}
      </section>}
    </div>}
    {prior&&<p role="status">本应用会话已为同一名称和摘要提交启用请求，不得重复启用。{!exactPrior?"输入的工作区摘要与原记录不同，不核定为同一回执；请选择原证明。":exactPrior.state==="enabled"?"原直接回执确认已启用（历史事实，非当前状态）。":"原启用回执尚未核实，不证明未启用或失败。"}请另行明确冷读原摘要。</p>}
    {enableReady&&present?.enabled===false&&!prior&&attempts.size<limit&&<div>
      <p>允许启用的原证明：<code>{q?.name}</code><br/><code>{q?.package_digest}</code><br/>原工作区摘要：<code>{q?.workspace_hash}</code><br/>{present.package_files} 个文件 · {present.package_bytes} 字节</p>
      <label style={{display:"flex",gap:8,alignItems:"flex-start"}}>
        <input type="checkbox" checked={allow} disabled={otherBusy} onChange={e=>setAllow(e.currentTarget.checked)} style={{width:"auto",flexShrink:0,marginTop:3}}/>
        <span>明确允许启用当前已核停用且摘要完全相同的这一个原技能</span>
      </label>
      <button type="button" className="wb-secondary" disabled={!allow||otherBusy||reading||enabling||disabling} onClick={()=>void enable()}>确认启用本次原技能</button>
    </div>}
    {enableReady&&present?.enabled===false&&!prior&&attempts.size>=limit&&<p role="alert">本应用会话已达到启用记录上限，不丢弃未知记录、不提交新启用。</p>}
    {enabling&&<p role="status">等待原启用回执…</p>}
    {(priorDisable||disableReady&&present?.enabled===true)&&<section aria-label="单独明确停用已核技能" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere",marginTop:12,borderTop:"1px solid var(--wb-line)",paddingTop:12}}>
      <h4>单独批准停用原技能</h4>
      <p>停用只改变当前工作区这一原包的停用标记，不影响其他作用域同名技能；不删除包，不停止、取消或撤回已经启动的运行及已加载的历史内容，不撤回已发送的内容。</p>
      {priorDisable&&<p role="status">本应用会话已为同一名称和摘要提交停用请求，不得重复停用。{!exactPriorDisable?"输入的工作区摘要与原记录不同，不核定为同一回执；请选择原证明确认。":exactPriorDisable.state==="disabled"?"原直接回执确认已停用（历史事实，非当前状态）。":"原停用回执尚未核实，不证明未停用或失败。"}请另行明确冷读原摘要。</p>}
      {disableReady&&present?.enabled===true&&!priorDisable&&disableAttempts.size<limit&&<div>
        <p>允许停用的原证明：<code>{q?.name}</code><br/><code>{q?.package_digest}</code><br/>原工作区摘要：<code>{q?.workspace_hash}</code><br/>{present.package_files} 个文件 · {present.package_bytes} 字节</p>
        <label style={{display:"flex",gap:8,alignItems:"flex-start"}}>
          <input type="checkbox" checked={allowDisable} disabled={otherBusy} onChange={e=>setAllowDisable(e.currentTarget.checked)} style={{width:"auto",flexShrink:0,marginTop:3}}/>
          <span>明确允许停用当前已核启用且摘要完全相同的这一个原技能</span>
        </label>
        <button type="button" className="wb-secondary" disabled={!allowDisable||otherBusy||reading||enabling||disabling} onClick={()=>void disable()}>确认停用本次原技能</button>
      </div>}
      {disableReady&&present?.enabled===true&&!priorDisable&&disableAttempts.size>=limit&&<p role="alert">本应用会话已达到停用记录上限，不丢弃未知记录、不提交新停用。</p>}
      {disabling&&<p role="status">等待原停用回执…</p>}
    </section>}
  </section>;
}
