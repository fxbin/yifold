import {useEffect,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativePersonalChatMemoryRequest,NativePersonalChatMemoryPreview,NativePersonalChatMemoryReceipt} from "../desktop/types";
import {digest,itemID,line,usePanelOperation} from "./nativeCaptureFields";

type Role=NativePersonalChatMemoryRequest["role"];
type Turn={run_id:string;question:string};
export type PersonalChatMemoryAttempt={chat_id:string;run_id:string;role:Role;record_id:string;state:"pending"|"unconfirmed"|"applied";created_at?:string;expires_at?:string};
type Props={chat_id:string;role:Role;history_digest:string;turns:Turn[];disabled:boolean;attempts:Map<string,PersonalChatMemoryAttempt>;onBusyChange:(value:boolean)=>void};
const chatID=/^chat_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/,runID=/^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const roles:Record<Role,string>={organizer:"日程整理助手",explorer:"探索助手"};
const kinds={preference:"偏好",intent:"意愿",constraint:"约束"} as const;
const reasons:Record<string,string>={history_invalid:"原对话完整历史无法核对",not_statement:"原发言不是可确定的单句自述",role_drift:"原会话角色与当前角色不一致",already_reviewed:"这条本人原话已经处理过",state_unavailable:"该角色本机资料暂不可核对",limit:"已达本机资料上限"};
const has=(obj:object,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(obj,k);
const key=(q:NativePersonalChatMemoryRequest)=>JSON.stringify([q.role,q.chat_id,q.run_id]);
const sameRequest=(a:NativePersonalChatMemoryRequest,b:NativePersonalChatMemoryRequest)=>a.chat_id===b.chat_id&&a.run_id===b.run_id&&a.role===b.role&&a.history_digest===b.history_digest;
const fields=["chat_id","run_id","role","history_digest"];
const attemptLimit=1024;
function exactKeys(v:object,keys:string[]){return Object.keys(v).length===keys.length&&Object.keys(v).every(k=>keys.includes(k));}
function instant(s:unknown){
  if(typeof s!=="string")return;
  const m=/^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?Z$/.exec(s);
  if(!m)return;
  const ms=Date.parse(m[1]+"Z"),fraction=Number((m[2]??"").padEnd(9,"0"));
  if(!Number.isFinite(ms)||new Date(ms).toISOString().slice(0,19)!==m[1]||m[1].startsWith("0000")||m[1]==="0001-01-01T00:00:00"&&fraction===0)return;
  return {ms,fraction};
}
function compare(a:NonNullable<ReturnType<typeof instant>>,b:NonNullable<ReturnType<typeof instant>>){return a.ms-b.ms||a.fraction-b.fraction;}
function epoch(v:NonNullable<ReturnType<typeof instant>>){return v.ms+Math.floor(v.fraction/1000000);}
function windowOK(a:unknown,b:unknown){
  const start=instant(a),end=instant(b);return !!start&&!!end&&epoch(start)<=Date.now()&&epoch(end)>Date.now()&&end.ms-start.ms===300000&&start.fraction===end.fraction;
}
function originalStatement(question:string){
  const trim=(s:string)=>s.replace(/^\p{White_Space}+|\p{White_Space}+$/gu,"");
  const text=trim(trim(question).replace(/[。！!；;]$/u,""));
  if(!line(text,1024)||/[。！？!?；;]/u.test(text))return;
  const kind=/^(我偏好|我更喜欢|我习惯)/u.test(text)?"preference":/^(我希望|我的目标是)/u.test(text)?"intent":/^(我只能|我的限制是|我的预算是)/u.test(text)?"constraint":undefined;
  return kind?{kind,text}:undefined;
}
function validPreview(v:NativePersonalChatMemoryPreview,q:NativePersonalChatMemoryRequest,turn:Turn){
  if(!v||!sameRequest(v,q))return false;
  if(v.status==="blocked")return has(reasons,v.reason)&&exactKeys(v,[...fields,"status","reason"]);
  const candidate=v.candidate,original=originalStatement(turn.question);
  return v.status==="reviewable"&&exactKeys(v,[...fields,"status","base_digest","record_id","review_digest","reviewed_at","valid_until","candidate"])&&
    !!v.base_digest&&digest.test(v.base_digest)&&v.base_digest!==q.history_digest&&!!v.record_id&&itemID.test(v.record_id)&&!!v.review_digest&&digest.test(v.review_digest)&&v.review_digest!==v.base_digest&&v.review_digest!==q.history_digest&&
    windowOK(v.reviewed_at,v.valid_until)&&!!candidate&&!!original&&exactKeys(candidate,["kind","text","source","ttl_hours"])&&candidate.kind===original.kind&&candidate.text===original.text&&
    candidate.source===`用户自述 ${q.chat_id} / ${q.run_id}`&&candidate.ttl_hours===720;
}
function validReceipt(r:NativePersonalChatMemoryReceipt,q:NativePersonalChatMemoryRequest,p:NativePersonalChatMemoryPreview){
  if(!r||!sameRequest(r,q)||r.base_digest!==p.base_digest||r.record_id!==p.record_id||r.review_digest!==p.review_digest)return false;
  const keys=[...fields,"base_digest","record_id","review_digest","state"];
  if(r.state==="unconfirmed")return exactKeys(r,keys);
  const created=instant(r.created_at),expires=instant(r.expires_at),reviewed=instant(p.reviewed_at),deadline=instant(p.valid_until);
  return r.state==="applied"&&exactKeys(r,[...keys,"new_digest","created_at","expires_at"])&&!!r.new_digest&&digest.test(r.new_digest)&&r.new_digest!==r.base_digest&&r.new_digest!==r.review_digest&&
    !!created&&!!expires&&!!reviewed&&!!deadline&&compare(created,reviewed)>=0&&compare(created,deadline)<0&&epoch(created)<=Date.now()&&expires.ms-created.ms===720*3600000&&expires.fraction===created.fraction;
}
export default function NativePersonalChatMemoryPanel(p:Props){
  return <MemoryScope key={JSON.stringify([p.chat_id,p.role,p.history_digest,p.turns.map(t=>t.run_id)])} {...p}/>;
}
function MemoryScope({chat_id,role,history_digest,turns,disabled,attempts,onBusyChange}:Props){
  const op=usePanelOperation();
  const [selected,setSelected]=useState(""),[preview,setPreview]=useState<NativePersonalChatMemoryPreview>(),[consent,setConsent]=useState(false),[error,setError]=useState(""),[clock,setClock]=useState(0);
  const expires=preview?.valid_until?Date.parse(preview.valid_until):NaN;
  useEffect(()=>{if(expires>Date.now()){const timer=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,expires-Date.now()+1)));return()=>clearTimeout(timer);}},[expires,clock]);
  const turn=turns.find(t=>t.run_id===selected),busy=disabled||op.busy;
  function request():NativePersonalChatMemoryRequest|undefined{
    return turn&&chatID.test(chat_id)&&runID.test(turn.run_id)&&has(roles,role)&&digest.test(history_digest)&&typeof turn.question==="string"&&new TextEncoder().encode(turn.question).length<=8192?
      {chat_id,run_id:turn.run_id,role,history_digest}:undefined;
  }
  const q=request(),attempt=q?attempts.get(key(q)):undefined,capacityReached=attempts.size>=attemptLimit;
  function reset(){setPreview(undefined);setConsent(false);setError("");}
  async function prepare(){
    const q=request(),t=turn;if(!q||!t||disabled||attempts.has(key(q))||attempts.size>=attemptLimit)return;
    const token=op.start();if(token===undefined)return;reset();onBusyChange(true);
    try{
      const p=await desktop.previewPersonalChatMemoryNative(q);if(!op.current(token))return;
      if(!validPreview(p,q,t))throw new Error();
      setPreview(p);
    }catch{if(op.current(token))setError("原自述候选无法核对，不会保存。");}
    finally{op.finish(token);onBusyChange(false);}
  }
  async function confirm(){
    const q=request(),t=turn,p=preview;if(!q||!t||!p||p.status!=="reviewable"||disabled||!consent||attempts.has(key(q))||attempts.size>=attemptLimit||!validPreview(p,q,t))return;
    const token=op.start();if(token===undefined)return;
    const original:PersonalChatMemoryAttempt={chat_id:q.chat_id,run_id:q.run_id,role:q.role,record_id:p.record_id!,state:"pending"};
    attempts.set(key(q),original);reset();onBusyChange(true);
    try{
      const r=await desktop.confirmPersonalChatMemoryNative({...q,base_digest:p.base_digest!,record_id:p.record_id!,review_digest:p.review_digest!,reviewed_at:p.reviewed_at!,valid_until:p.valid_until!,allow_memory_save:true});
      if(!validReceipt(r,q,p))throw new Error();
      attempts.set(key(q),r.state==="applied"?{...original,state:"applied",created_at:r.created_at,expires_at:r.expires_at}:{...original,state:"unconfirmed"});
      if(op.current(token)&&r.state==="unconfirmed")setError("结果尚未确认；不会重试。");
    }catch{
      attempts.set(key(q),{...original,state:"unconfirmed"});
      if(op.current(token))setError("本人自述保存结果无法核对；不会重试。");
    }
    finally{op.finish(token);onBusyChange(false);}
  }
  return <section className="ah-signal-evidence" aria-label="保存本人自述" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h4>保存本人自述（可选）</h4><p>固定原会话的{roles[role]}。本机确定性规则只核对你选择的一句本人原话，不使用模型回答或模型推理。保存的是你的自述，并非独立核实的事实。</p>
    <label className="ah-signal-field">选择原对话本人发言<select value={selected} disabled={busy} onChange={e=>{if(busy)return;reset();setSelected(e.target.value);}}>
      <option value="">请明确选择原发言</option>{turns.map(t=><option value={t.run_id} key={t.run_id}>{t.run_id}</option>)}
    </select></label>
    {turn&&<><p>本轮本人原话：</p><p style={{whiteSpace:"pre-wrap"}}>{turn.question}</p></>}
    <button type="button" disabled={busy||!q||!!attempt||capacityReached} onClick={()=>void prepare()}>核对本人自述候选</button>
    {capacityReached&&!attempt&&<p>本次宿主跟踪的本人自述回执已达上限，不再新保存；已有未核对编号不会被淘汰。请手动核对该角色资料库。</p>}
    {op.busy&&<p role="status">正在核对本机本人自述…</p>}{error&&<p role="alert">{error}</p>}
    {preview?.status==="blocked"&&<p role="alert">当前不能保存自述：{reasons[preview.reason!]}。不会调用模型或写入其他资料。</p>}
    {preview?.status==="reviewable"&&preview.candidate&&<div className="ah-signal-confirm">
      <h4>本机本人自述候选</h4><dl><dt>角色 / 类型</dt><dd>{roles[role]} · {kinds[preview.candidate.kind]}</dd><dt>候选原句</dt><dd>{preview.candidate.text}</dd><dt>来源 / 原记录编号</dt><dd>{preview.candidate.source}<br/>{preview.record_id}</dd>
        <dt>资料版本 / 核对摘要</dt><dd>{preview.base_digest}<br/>{preview.review_digest}</dd><dt>期限</dt><dd>默认30天（实际保存后起算）；确认截止 {preview.valid_until}</dd></dl>
      <p>仅保存上述本人自述到同一角色本机记忆。不发送给模型，不替换其他资料，不自动召回、续期或执行任务。</p>
      <label className="ah-signal-field" style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" style={{width:"auto",flexShrink:0,marginTop:3}} disabled={busy||expires<=Date.now()} checked={consent} onChange={e=>setConsent(e.target.checked)}/>我确认仅将上述本人自述保存到该角色的本机记忆</label>
      <button type="button" disabled={busy||!consent||capacityReached||expires<=Date.now()} onClick={()=>void confirm()}>确认保存本人自述</button>
    </div>}
    {attempt&&<div className="ah-signal-confirm">
      <h4>{attempt.state==="applied"?"本人自述已保存":attempt.state==="pending"?"本人自述结果待核对":"本人自述结果尚未确认"}</h4>
      <p>原角色：{roles[attempt.role]}；原对话：{attempt.chat_id}；原运行：{attempt.run_id}；原记录编号：{attempt.record_id}。</p>
      {attempt.state==="applied"&&<p>实际创建时间：{attempt.created_at}；到期时间：{attempt.expires_at}。</p>}
      <p>如需核对或管理，请手动进入设置中的个人资料库，选择{roles[attempt.role]}，按原记录编号核对。不自动查询、重试、召回或续期。</p>
    </div>}
  </section>;
}
