import {useState} from "react";
import {desktop} from "../desktop/client";
import type {NativePublicSourceRequest,NativePublicSourcePreview,NativePublicSourceReceipt} from "../desktop/types";
import {digest,itemID,line,publicURL,usePanelOperation} from "./nativeCaptureFields";

const names = {case:"案例",signal:"信号",counterexample:"反例"} as const;
type Kind=keyof typeof names;
type Review={q:NativePublicSourceRequest;p:NativePublicSourcePreview};

function checked(q:NativePublicSourceRequest,p:NativePublicSourcePreview){
  if(!p || p.url!==q.url || p.kind!==q.kind || p.match!==q.match || !digest.test(p.base_digest) || !digest.test(p.source_digest) ||
    !line(p.excerpt,512) || !p.excerpt.startsWith(q.match) || !(Date.parse(p.observed_at)<=Date.now()))return false;
  return p.status==="reviewable" ? !!p.review_digest && digest.test(p.review_digest) && p.review_digest!==p.base_digest && p.review_digest!==p.source_digest && !p.record_id && !p.expires_at :
    p.status==="existing" && !p.review_digest && !!p.record_id && itemID.test(p.record_id) && !!p.expires_at && Date.parse(p.expires_at)>Date.now();
}

export default function PublicSourceCapturePanel(){
  const op=usePanelOperation();
  const [url,setURL]=useState(""),[match,setMatch]=useState(""),[kind,setKind]=useState<Kind|"">("");
  const [review,setReview]=useState<Review>(),[receipt,setReceipt]=useState<NativePublicSourceReceipt>(),[error,setError]=useState("");
  function reset(){setReview(undefined);setReceipt(undefined);setError("");}
  async function preview(){
    if(!publicURL(url)||!line(match,512)||!kind)return;
    const token=op.start(); if(token===undefined)return;
    const q:NativePublicSourceRequest={url,match,kind,allow_public_read:true};
    reset();
    try{
      const p=await desktop.previewPublicSourceNative(q);
      if(!op.current(token))return;
      if(!checked(q,p))throw new Error("预览不匹配");
      setReview({q,p});
    }catch{if(op.current(token))setError("未取得与网址、定位词和类别相符的摘录。没有保存，也不会自动重试。");}
    finally{op.finish(token);}
  }
  async function confirm(){
    if(!review||review.p.status!=="reviewable"||!review.p.review_digest||!checked(review.q,review.p))return;
    const token=op.start();if(token===undefined)return;
    const {p,q}=review;const proof=review.p.review_digest;
    setReview(undefined);setError("");
    try{
      const r=await desktop.confirmPublicSourceNative({...q,base_digest:p.base_digest,source_digest:p.source_digest,review_digest:proof});
      if(!op.current(token))return;
      if(!r||r.state!=="applied"||r.kind!==q.kind||r.url!==q.url||r.base_digest!==p.base_digest||r.review_digest!==proof||r.source_digest!==p.source_digest||
        !digest.test(r.new_digest)||r.new_digest===p.base_digest||r.new_digest===proof||!itemID.test(r.record_id)||!(Date.parse(r.observed_at)>=Date.parse(p.observed_at))||
        !(Date.parse(r.observed_at)<=Date.now()&&Date.parse(r.expires_at)>Date.now()))throw new Error("回执不匹配");
      setReceipt(r);
    }catch{if(op.current(token))setError("未能确认保存结果。请手动读取探索助手的资料核对，不要重复提交旧预览。");}
    finally{op.finish(token);}
  }
  return <section className="ah-signal-evidence" style={{overflowWrap:"anywhere",minWidth:0}} aria-label="采集公开来源">
    <h3>采集公开来源</h3><p>指定一个公开网页，从定位词开始摘录，存入探索助手的资料。读取不调用模型；网页上的陈述不等于已经核实的事实。</p>
    <label className="ah-signal-field">公开网址<input type="url" spellCheck={false} placeholder="https://example.org/news" value={url} disabled={op.busy} onChange={e=>{reset();setURL(e.target.value);}}/></label>
    <label className="ah-signal-field">摘录定位词<input value={match} disabled={op.busy} onChange={e=>{reset();setMatch(e.target.value);}}/></label>
    <label className="ah-signal-field">摘录类型<select value={kind} disabled={op.busy} onChange={e=>{reset();setKind(e.target.value as Kind|"");}}><option value="">请选择类型</option>{Object.entries(names).map(([k,n])=><option key={k} value={k}>{n}</option>)}</select></label>
    <p>仅支持不含端口、账号、查询参数或片段的公开 HTTPS 网址。点击后，来源网站会收到一次读取请求。</p>
    <button type="button" disabled={op.busy||!publicURL(url)||!line(match,512)||!kind} onClick={()=>void preview()}>读取公开摘录（联网一次）</button>
    {op.busy&&<p role="status">正在核对公开摘录…</p>}{error&&<p role="alert">{error}</p>}
    {review&&<div className="ah-signal-confirm"><h4>实际读取的摘录</h4><blockquote>{review.p.excerpt}</blockquote><p>来源：{review.p.url}</p><p>类型：{names[review.q.kind as Kind]} · 读取时间：{review.p.observed_at}</p>
      {review.p.status==="existing"?<p>已有相同有效记录：{review.p.record_id}。原到期时间：{review.p.expires_at}；不重复写入，也不延长期限。</p>:<>
        <p>确认时会再读一次原网页。只有摘录和本机资料版本仍相符才保存，不创建跟踪。</p>
        <button type="button" disabled={op.busy} onClick={()=>void confirm()}>确认保存摘录（再次联网）</button></>}
    </div>}
    {receipt&&<p role="status">摘录已保存，记录编号：{receipt.record_id}；到期时间：{receipt.expires_at}。未创建跟踪。</p>}
  </section>;
}
