/** 仅对当前待审变化取材，不自动确认变化、选择候选或调用模型。 */
import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeSignalSourceHint,NativeSignalChangeSourcePreview,NativeSignalChangeSourceReceipt,NativeSignalChangeSourceRequest} from "../desktop/types";
import {digest,itemID,mandateID,line,publicURL} from "./nativeCaptureFields";

type Props = {id:string;revision:number;disabled:boolean;onBusy:(value:boolean)=>void;onConfirmAttempt:()=>void;onSaved:()=>void};
const at=(s:unknown)=>typeof s==="string"?Date.parse(s):NaN;
function validHint(h:NativeSignalSourceHint,id:string,revision:number){
  return !!h&&mandateID.test(id)&&Number.isSafeInteger(revision)&&revision>0&&h.id===id&&h.revision===revision&&line(h.match,512)&&publicURL(h.url)&&
    digest.test(h.digest)&&at(h.check_started_at)<=Date.now()&&at(h.until)>Date.now()&&at(h.until)-at(h.check_started_at)<=90*86400000;
}
function matchedTime(value:unknown,h:NativeSignalSourceHint){const t=at(value);return t>=at(h.check_started_at)&&t<=Date.now()&&t<at(h.until);}
function matchesPreview(p:NativeSignalChangeSourcePreview,h:NativeSignalSourceHint){
  if(!p||p.mandate_id!==h.id||p.revision!==h.revision||p.change_digest!==h.digest||!digest.test(p.base_digest)||p.base_digest===h.digest||
    p.url!==h.url||p.match!==h.match||p.check_started_at!==h.check_started_at||p.until!==h.until||!line(p.excerpt,512)||!p.excerpt.startsWith(h.match))return false;
  if(p.status==="existing")return p.observed_at===undefined&&p.review_digest===undefined&&!!p.record_id&&itemID.test(p.record_id)&&matchedTime(p.created_at,h)&&at(p.expires_at)>Date.now();
  return p.status==="reviewable"&&matchedTime(p.observed_at,h)&&!!p.review_digest&&digest.test(p.review_digest)&&p.review_digest!==p.base_digest&&p.review_digest!==h.digest&&p.record_id===undefined&&p.created_at===undefined&&p.expires_at===undefined;
}
function matchesReceipt(r:NativeSignalChangeSourceReceipt,p:NativeSignalChangeSourcePreview,h:NativeSignalSourceHint){
  return !!r&&r.state==="applied"&&r.mandate_id===h.id&&r.revision===h.revision&&r.change_digest===h.digest&&r.base_digest===p.base_digest&&r.review_digest===p.review_digest&&
    digest.test(r.new_digest)&&r.new_digest!==r.base_digest&&r.new_digest!==r.review_digest&&r.new_digest!==r.change_digest&&itemID.test(r.record_id)&&
    matchedTime(r.observed_at,h)&&at(r.observed_at)>=at(p.observed_at)&&at(r.expires_at)>Date.now();
}
// key 隔离同组件位置上的旧编号/修订，迟到结果不得进入新范围。
export default function BoundSignalSourcePanel(props:Props){
  return <BoundSourceScope key={JSON.stringify([props.id,props.revision])} {...props}/>;
}
function BoundSourceScope({id,revision,disabled,onBusy,onConfirmAttempt,onSaved}:Props){
  const generation=useRef(0),inFlight=useRef(false);
  const [operation,setOperation]=useState<"hint"|"fetch"|"confirm"|"idle">("idle");
  const [hint,setHint]=useState<NativeSignalSourceHint>(),[preview,setPreview]=useState<NativeSignalChangeSourcePreview>(),[receipt,setReceipt]=useState<NativeSignalChangeSourceReceipt>(),[error,setError]=useState(""),[clock,setClock]=useState(0);
  useEffect(()=>()=>{++generation.current;},[]);
  const expiry=at(hint?.until);
  useEffect(()=>{if(expiry>Date.now()){const t=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,expiry-Date.now()+1)));return()=>clearTimeout(t);}},[expiry,clock]);
  const begin=(next:"hint"|"fetch"|"confirm")=>{
    if(inFlight.current||disabled)return undefined;const token=++generation.current;
    inFlight.current=true;setOperation(next);setError("");setPreview(undefined);setReceipt(undefined);
    if(next!=="hint")onBusy(true);return token;
  };
  const finish=(token:number,network:boolean)=>{
    inFlight.current=false;if(network)onBusy(false);if(generation.current===token)setOperation("idle");
  };
  const readHint=async()=>{
    const token=begin("hint");if(token===undefined)return;setHint(undefined);
    try{
      const h=await desktop.readSignalSourceHintNative(id,revision);
      if(token!==generation.current)return;
      if(!validHint(h,id,revision))throw new Error();
      setHint(h);
    }catch{if(token===generation.current)setError("原绑定来源或委托修订无法核对，请刷新原委托，不会联网。");}
    finally{finish(token,false);}
  };
  const request=(h:NativeSignalSourceHint):NativeSignalChangeSourceRequest=>({mandate_id:h.id,revision:h.revision,change_digest:h.digest,allow_public_read:true});
  const fetchPreview=async()=>{
    if(!hint||!validHint(hint,id,revision)){setHint(undefined);setPreview(undefined);setError("原绑定来源已失效，请重新核对。");return;}
    const h=hint,token=begin("fetch");if(token===undefined)return;
    try{
      const p=await desktop.previewSignalChangeSourceNative(request(h));
      if(token!==generation.current)return;
      if(!validHint(h,id,revision)||!matchesPreview(p,h))throw new Error();
      setPreview(p);
    }catch{if(token===generation.current){setHint(undefined);setError("未取得与本次变化一致的公开摘录，请重新核对绑定来源；不会自动保存或重试。");}}
    finally{finish(token,true);}
  };
  const confirm=async()=>{
    if(!hint||!preview||preview.status!=="reviewable"||!preview.review_digest||!validHint(hint,id,revision)||!matchesPreview(preview,hint)){setHint(undefined);setPreview(undefined);setError("摘录预览已失效，请重新核对。");return;}
    const h=hint,p=preview,proof=preview.review_digest,token=begin("confirm");if(token===undefined)return;
    onConfirmAttempt();
    try{
      const r=await desktop.confirmSignalChangeSourceNative({...request(h),base_digest:p.base_digest,review_digest:proof});
      if(token!==generation.current)return;
      if(!matchesReceipt(r,p,h))throw new Error();
      setReceipt(r);setHint(undefined);onSaved();
    }catch{if(token===generation.current){setHint(undefined);setError("摘录保存结果尚不明确，请先重新读取原委托或候选核对，不会自动重试。");}}
    finally{finish(token,true);}
  };
  const busy=operation!=="idle"||disabled;
  return <div className="ah-signal-evidence ah-source-review" style={{overflowWrap:"anywhere",minWidth:0}} aria-label="确认新摘录">
    <h3>核对并确认新摘录（可选）</h3>
    <p>仅使用委托当前变化的原绑定公开来源。先查看本机绑定，再明确操作；若已有本次有效摘录则直接核对，不会联网或续期。否则需要两次明确读取；不会自动确认变化、选择候选或推进比较基准。</p>
    <button type="button" onClick={()=>void readHint()} disabled={busy||!!receipt}>查看绑定公开来源</button>
    {operation!=="idle"&&<p role="status">{({hint:"正在核对本机绑定…",fetch:"正在核对本次摘录…",confirm:"正在再次读取并核对保存回执…"})[operation]}</p>}
    {error&&<p role="alert">{error}</p>}
    {hint&&<><dl><dt>已绑定的公开地址</dt><dd>{hint.url}</dd><dt>原定位词</dt><dd>{hint.match}</dd><dt>检查时刻与有效期限</dt><dd>{hint.check_started_at} · 截止 {hint.until}</dd><dt>本次变化摘要</dt><dd>{hint.digest}</dd></dl>
      <button type="button" disabled={busy||!!preview||!validHint(hint,id,revision)} onClick={()=>void fetchPreview()}>读取公开摘录（联网一次）</button></>}
    {preview&&<div className="ah-signal-confirm">
      {preview.status==="existing"?<><strong>本次已有有效同源摘录</strong><p>{preview.excerpt}</p><p>记录编号：{preview.record_id}；原创建时间：{preview.created_at}；原到期时间：{preview.expires_at}。</p><p>本次从本机读取，没有访问网页，不重复保存或延长有效期。请手工点击“重新读取候选”后选择。</p></>:
        <><strong>请核对本次实际摘录</strong><p>{preview.excerpt}</p><p>取得时间：{preview.observed_at}。确认后会再次读取原来源，仅在本次摘要和本机资料版本一致时保存摘录。</p>
        <button type="button" disabled={busy||!hint||!validHint(hint,id,revision)} onClick={()=>void confirm()}>确认并保存摘录（再次读取来源）</button></>}
    </div>}
    {receipt&&<p role="status">本次新摘录已确认保存。记录编号：{receipt.record_id}；到期时间：{receipt.expires_at}。请手工点击“重新读取候选”后选择，不会自动选择、确认变化或执行。</p>}
  </div>;
}
