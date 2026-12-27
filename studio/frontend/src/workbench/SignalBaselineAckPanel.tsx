import {useEffect,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeSignalSourceHint,NativeSignalReviewChoice,NativeSignalBaselineRequest,NativeSignalBaselinePreview,NativeSignalBaselineReceipt} from "../desktop/types";
import {digest,itemID,mandateID,line,publicURL,usePanelOperation} from "./nativeCaptureFields";

type Props={id:string;revision:number;selectedSignal:NativeSignalReviewChoice;until:string;disabled:boolean;onBusy:(value:boolean)=>void;onAttempt:()=>void;onSaved:()=>void};
const at=(s:unknown)=>typeof s==="string"?Date.parse(s):NaN;
const bounded=(v:unknown,a:number,b:number)=>typeof v==="number"&&Number.isSafeInteger(v)&&v>=a&&v<=b;
function validSelection(s:NativeSignalReviewChoice,id:string,revision:number,until:string){
  return !!s&&mandateID.test(id)&&bounded(revision,1,Number.MAX_SAFE_INTEGER-1)&&itemID.test(s.id)&&line(s.text,512)&&
    at(s.created_at)<=Date.now()&&at(s.expires_at)>Date.now()&&at(until)>Date.now();
}
function validHint(h:NativeSignalSourceHint,p:Props){
  return !!h&&h.id===p.id&&h.revision===p.revision&&digest.test(h.digest)&&publicURL(h.url)&&line(h.match,512)&&at(h.check_started_at)<=at(p.selectedSignal.created_at)&&
    at(h.until)>Date.now()&&at(h.until)<=at(p.until)&&at(h.check_started_at)<=Date.now()&&at(h.until)-at(h.check_started_at)<=90*86400000;
}
function matchesPreview(v:NativeSignalBaselinePreview,h:NativeSignalSourceHint,p:Props){
  const s=p.selectedSignal;
  return !!v&&v.status==="reviewable"&&v.mandate_id===p.id&&v.revision===p.revision&&v.signal_id===s.id&&v.change_digest===h.digest&&
    digest.test(v.base_digest)&&digest.test(v.review_digest)&&digest.test(v.previous_baseline_digest)&&new Set([v.base_digest,v.review_digest,v.previous_baseline_digest,v.change_digest]).size===4&&
    itemID.test(v.original_record_id)&&v.original_record_id!==s.id&&v.source_url===h.url&&v.match===h.match&&line(v.excerpt,512)&&v.excerpt.startsWith(h.match)&&
    (s.truncated?v.excerpt.startsWith(s.text)&&v.excerpt.length>s.text.length:v.excerpt===s.text)&&v.check_started_at===h.check_started_at&&v.mandate_until===p.until&&
    v.signal_created_at===s.created_at&&v.signal_expires_at===s.expires_at&&at(v.until)===Math.min(at(h.until),at(s.expires_at))&&at(v.until)>Date.now()&&
    bounded(v.checks,1,512)&&bounded(v.checks_performed,1,v.checks)&&at(v.next_at)>=at(v.check_started_at);
}
function matchedReceipt(r:NativeSignalBaselineReceipt,p:NativeSignalBaselinePreview){
  const v=r.view;
  return r.status==="applied"&&r.new_revision===p.revision+1&&!!v&&v.status==="created"&&v.mandate_id===p.mandate_id&&v.revision===r.new_revision&&v.state==="active"&&
    v.record_id===p.original_record_id&&v.last_check?.result==="acknowledged"&&v.last_check.digest===p.change_digest&&v.last_check.at===p.check_started_at&&
    v.checks===p.checks&&v.checks_performed===p.checks_performed&&v.next_at===p.next_at&&v.until===p.mandate_until&&
    line(v.title,256)&&bounded(v.interval_ns,900000000000,2592000000000000)&&at(v.created_at)<=at(p.check_started_at)&&typeof v.tick_allowed==="boolean"&&
    ["due","waiting","exhausted","expired","clock_regressed"].includes(v.phase??"")&&
    (v.source_url===undefined&&v.match===undefined||v.source_url===p.source_url&&v.match===p.match);
}
export default function SignalBaselineAckPanel(p:Props){
  return <BaselineScope key={JSON.stringify([p.id,p.revision,p.selectedSignal,p.until])} {...p}/>;
}
function BaselineScope(p:Props){
  const {id,revision,selectedSignal,until,disabled,onBusy,onAttempt,onSaved}=p;
  const op=usePanelOperation();
  const [hint,setHint]=useState<NativeSignalSourceHint>(),[preview,setPreview]=useState<NativeSignalBaselinePreview>(),[receipt,setReceipt]=useState<NativeSignalBaselineReceipt>(),[error,setError]=useState(""),[consumed,setConsumed]=useState(false),[clock,setClock]=useState(0);
  const deadline=Math.min(...[at(until),at(selectedSignal.expires_at),at(hint?.until),at(preview?.until)].filter(t=>t>Date.now()));
  useEffect(()=>{if(Number.isFinite(deadline)){const timer=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,deadline-Date.now()+1)));return()=>clearTimeout(timer);}},[deadline,clock]);
  const valid=()=>validSelection(selectedSignal,id,revision,until);
  const busy=op.busy||disabled||consumed;
  const request=(h:NativeSignalSourceHint):NativeSignalBaselineRequest=>({mandate_id:id,revision,change_digest:h.digest,signal_id:selectedSignal.id});
  async function read(){
    if(disabled||consumed||!valid())return;const t=op.start();if(t===undefined)return;
    setHint(undefined);setPreview(undefined);setError("");onBusy(true);
    try{
      const h=await desktop.readSignalSourceHintNative(id,revision);if(!op.current(t))return;
      if(!valid()||!validHint(h,p))throw new Error();
      setHint(h);
    }catch{if(op.current(t))setError("无法核对本次待审变化；请重新读取原委托，不会推进基准。");}
    finally{op.finish(t);onBusy(false);}
  }
  async function prepare(){
    const h=hint;if(disabled||consumed||!valid()||!h||!validHint(h,p))return;
    const t=op.start();if(t===undefined)return;setPreview(undefined);setError("");onBusy(true);
    try{
      const v=await desktop.previewSignalBaselineNative(request(h));if(!op.current(t))return;
      if(!valid()||!validHint(h,p)||!matchesPreview(v,h,p))throw new Error();
      setPreview(v);
    }catch{if(op.current(t)){setHint(undefined);setError("未取得与所选新信号一致的本机预览；请重新核对原编号。");}}
    finally{op.finish(t);onBusy(false);}
  }
  async function confirm(){
    const h=hint,v=preview;if(disabled||consumed||!valid()||!h||!v||!validHint(h,p)||!matchesPreview(v,h,p))return;
    const t=op.start();if(t===undefined)return;setPreview(undefined);setHint(undefined);setError("");setConsumed(true);onBusy(true);onAttempt();
    try{
      const r=await desktop.confirmSignalBaselineNative({...request(h),base_digest:v.base_digest,review_digest:v.review_digest});
      if(!op.current(t))return;
      if(!r||r.mandate_id!==id||r.signal_id!==selectedSignal.id||r.change_digest!==h.digest||r.base_revision!==revision||r.base_digest!==v.base_digest||r.review_digest!==v.review_digest)throw new Error();
      if(r.status==="unconfirmed"){
        if(r.new_revision!==undefined||r.view!==undefined)throw new Error();
        setError("比较基准推进结果尚未确认。请只读核对原委托编号，不要重复确认。");return;
      }
      if(!matchedReceipt(r,v))throw new Error();
      setReceipt(r);onSaved();
    }catch{if(op.current(t))setError("比较基准推进结果无法核对，不能判断是否已保存。请只读核对原委托编号，不会重试。");}
    finally{op.finish(t);onBusy(false);}
  }
  return <section className="ah-signal-evidence" aria-label="推进比较基准" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h3>推进比较基准（可选）</h3>
    <p>确认后，只把本次变化作为后续检查的比较基准，并增加原委托修订；这是独立于事件选择的操作。</p>
    <p>旧修订的事件选择、尚未创建的跟进和探索资格将失效。需要这些操作时请先完成；已经创建的待办不会撤回。</p>
    <p>原委托编号：{id} · 原修订 {revision}</p><p>已明确选择的本次新信号：{selectedSignal.id} · {selectedSignal.text}</p>
    <button type="button" disabled={busy||!valid()} onClick={()=>void read()}>查看本次待审变化</button>
    {op.busy&&<p role="status">正在本机核对…</p>}{error&&<p role="alert">{error}</p>}
    {hint&&<><dl><dt>本次变化摘要</dt><dd>{hint.digest}</dd><dt>原绑定公开网址与定位词</dt><dd>{hint.url}<br/>{hint.match}</dd><dt>原检查时间 / 核对期限</dt><dd>{hint.check_started_at} · {hint.until}</dd></dl>
      <button type="button" disabled={busy||!!preview||!valid()||!validHint(hint,p)} onClick={()=>void prepare()}>预览推进比较基准</button></>}
    {preview&&<div className="ah-signal-confirm"><h4>请核对精确的比较基准变更</h4>
      <dl><dt>原比较基准摘要</dt><dd>{preview.previous_baseline_digest}</dd><dt>新比较基准摘要 / 所选原文</dt><dd>{preview.change_digest}<br/>{preview.excerpt}</dd><dt>原绑定记录 / 本次所选记录</dt><dd>{preview.original_record_id}<br/>{preview.signal_id}</dd><dt>新信号原创建时间 / 到期</dt><dd>{preview.signal_created_at} · {preview.signal_expires_at}</dd><dt>原委托期限 / 剩余检查次数</dt><dd>{preview.mandate_until} · {preview.checks-preview.checks_performed} 次（均不改变）</dd><dt>本次确认有效期限</dt><dd>{preview.until}</dd></dl>
      <p>不会再次读取网页，不延长资料或委托期限，不增加额度，不创建待办、不调用模型、不启动检查或执行任务。</p>
      <button type="button" disabled={busy||!hint||!valid()||!validHint(hint,p)||!matchesPreview(preview,hint,p)} onClick={()=>void confirm()}>确认推进比较基准（仅本机）</button>
      <button type="button" disabled={busy} onClick={()=>setPreview(undefined)}>取消基准预览</button>
    </div>}
    {receipt&&<p role="status">本机比较基准已推进，原委托 {receipt.mandate_id} 新修订 {receipt.new_revision}。原期限、额度、下次检查时间均不变。请手工读取原编号核对，不会自动启动后续操作。</p>}
  </section>;
}
