/** 只读核对当前工作区固定候选目录的内容身份；不采用、不启用、不执行。 */
import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import WorkspaceSkillCandidateInstallPanel from "./WorkspaceSkillCandidateInstallPanel";
import WorkspaceSkillCandidateSourceReviewPanel from "./WorkspaceSkillCandidateSourceReviewPanel";
import type {NativeWorkspaceSkillCandidateReviewRequest,WorkspaceSkillCandidateReview} from "../desktop/types";

const candidateName=(v:unknown):v is string=>typeof v==="string"&&v.length<=64&&/^[a-z0-9]+(-[a-z0-9]+)*$/.exec(v)?.[0]===v;
const matches=(v:unknown,re:RegExp):v is string=>typeof v==="string"&&re.exec(v)?.[0]===v;
const sha=(v:unknown):v is string=>matches(v,/^sha256:[a-f0-9]{64}$/)&&v!=="sha256:"+"0".repeat(64);
const inRange=(v:unknown,min:number,max:number):v is number=>typeof v==="number"&&Number.isSafeInteger(v)&&v>=min&&v<=max;
function workspaceOK(v:unknown):v is string{
  return typeof v==="string"&&v.startsWith("/")&&v.trim()===v&&new TextEncoder().encode(v).length<=4096&&
    !/[\u0000-\u001f\u007f-\u009f\u202a-\u202e\u2066-\u2069]/u.test(v)&&
    (v==="/"||v.slice(1).split("/").every(part=>part!==""&&part!=="."&&part!==".."));
}
const reviewKeys=["workspace_hash","name","package_digest","package_files","package_bytes","review_only"];
function exactReview(name:string,v:unknown):WorkspaceSkillCandidateReview|undefined{
  if(!v||typeof v!=="object"||Array.isArray(v)||(Object.getPrototypeOf(v)!==Object.prototype&&Object.getPrototypeOf(v)!==null)||Reflect.ownKeys(v).length!==reviewKeys.length)return undefined;
  const r:Record<string,unknown>={};
  for(const key of reviewKeys){const property=Object.getOwnPropertyDescriptor(v,key);if(!property?.enumerable||!("value" in property))return undefined;r[key]=property.value;}
  if(r.name!==name||r.review_only!==true||!sha(r.workspace_hash)||!sha(r.package_digest)||
    !inRange(r.package_files,1,512)||!inRange(r.package_bytes,1,8*1024*1024))return undefined;
  return r as unknown as WorkspaceSkillCandidateReview;
}

export default function WorkspaceSkillCandidateReviewPanel({workspace}:{workspace:string}){
  return workspaceOK(workspace)&&desktop.nativeWorkspaceSkillCandidateReviewAvailable?.()===true?
    <CandidateOwner key={workspace} workspace={workspace}/>:null;
}
function CandidateOwner({workspace}:{workspace:string}){
  const [available,setAvailable]=useState(false),[name,setName]=useState(""),[busy,setBusy]=useState(false);
  const [result,setResult]=useState<WorkspaceSkillCandidateReview|null>(null),[error,setError]=useState(false);
  const owner=useRef<symbol|null>(null),generation=useRef(0),mounted=useRef(false);
  useLayoutEffect(()=>{mounted.current=true;return()=>{mounted.current=false;owner.current=null;generation.current++;};},[]);
  useEffect(()=>{let live=true;void desktop.workspaceSkillCandidateReviewAvailable().then(v=>{if(live)setAvailable(v===true);},()=>{if(live)setAvailable(false);});return()=>{live=false;};},[]);
  const actual=()=>available&&desktop.nativeWorkspaceSkillCandidateReviewAvailable?.()===true;
  const current=(token:symbol,id:number)=>mounted.current&&owner.current===token&&generation.current===id;
  const change=(v:string)=>{generation.current++;owner.current=null;setName(v);setBusy(false);setResult(null);setError(false);};
  const review=async()=>{
    if(owner.current||!candidateName(name)||!actual())return;
    const token=Symbol(),id=++generation.current,q:NativeWorkspaceSkillCandidateReviewRequest={workspace,name};
    owner.current=token;setBusy(true);setResult(null);setError(false);
    try{
      const got=await desktop.reviewWorkspaceSkillCandidateNative(q);
      if(!current(token,id))return;
      const checked=exactReview(q.name,got);
      if(!actual()||!checked)throw Error("candidate identity unconfirmed");
      setResult(checked);
    }catch{if(current(token,id))setError(true);}
    finally{if(current(token,id)){owner.current=null;setBusy(false);}}
  };
  if(!available)return null;
  return <section className="wb-settings-section" aria-label="本机候选技能核对" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere"}}>
    <h3 className="wb-settings-section-title">核对本机候选技能（只读）</h3>
    <div className="wb-settings-card wb-settings-card-pad" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere"}}>
      <p>本步骤只核对当前工作区固定的 <code>candidate-skill/&lt;技能名&gt;/</code>，不搜索其他目录，不采用候选，也不安装、启用、运行技能或发送模型请求。</p>
      <label>候选技能名称 <input type="text" value={name} maxLength={64} autoComplete="off" spellCheck={false} placeholder="example-query" onChange={e=>change(e.currentTarget.value)} style={{width:"100%",maxWidth:"100%",minWidth:0}}/></label>
      <p>本次固定相对目录：<code>candidate-skill/{candidateName(name)?name:"<技能名>"}/</code></p>
      <button type="button" className="wb-secondary" disabled={busy||!candidateName(name)} onClick={()=>void review()}>核对候选内容身份（只读）</button>
      {busy&&<p role="status">正在核对原候选包的当前内容…</p>}
      {error&&<p role="alert">未能核对当前候选的精确内容身份。未安装、启用或采用；请检查原名称和目录后手动重新核对。</p>}
      {result&&<section aria-label="本次候选内容核对结果" style={{minWidth:0,maxWidth:"100%",overflowWrap:"anywhere"}}>
        <p role="status">本次核对到的候选仅是内容身份记录。</p>
        <dl><dt>候选技能</dt><dd><code>{result.name}</code></dd>
          <dt>完整包摘要（SHA-256）</dt><dd><code>{result.package_digest}</code></dd>
          <dt>文件与字节</dt><dd>{result.package_files} 个文件 · {result.package_bytes} 字节</dd>
          <dt>本机工作区摘要</dt><dd><code>{result.workspace_hash}</code></dd></dl>
        <p className="wb-hint">这不是实际效果、独立评估、安装或启用的证明，不授予任何执行、文件或网络权限；也不保证此后内容不变。核对与采用是独立操作，本次核对不安装、启用或运行。</p>
      </section>}
      {result?.package_files===1&&<WorkspaceSkillCandidateSourceReviewPanel key={generation.current} workspace={workspace} candidate={result}/>}
      <WorkspaceSkillCandidateInstallPanel workspace={workspace} review={result} scopeVersion={generation.current}/>
    </div>
  </section>;
}
