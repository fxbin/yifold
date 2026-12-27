import {useCallback,useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativePersonalChatConversationView,NativePersonalChatContinuationRequest,NativePersonalChatContinuationPreview,NativePersonalChatTurnView} from "../desktop/types";
import {digest,line,usePanelOperation} from "./nativeCaptureFields";
import NativePersonalChatHistoryPicker from "./NativePersonalChatHistoryPicker";
import NativePersonalChatMemoryPanel,{type PersonalChatMemoryAttempt} from "./NativePersonalChatMemoryPanel";

type Props={onActiveChange:(active:boolean)=>void;memoryAttempts?:Map<string,PersonalChatMemoryAttempt>};
const roles:Record<string,string>={organizer:"日程整理助手",explorer:"探索助手"};
const chatID=/^chat_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/,runID=/^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const protocols=new Set(["openai-chat-completions","anthropic-messages","openai-responses","gemini-generate-content"]);
const reasonLabels:Record<string,string>={history_invalid:"原对话链无法完整核验",history_limit:"原对话历史超出本次限制，不截断历史",config_drift:"原会话与当前模型配置不一致",continuation_claimed:"原尾轮已有续问领取或未决请求",missing_connector:"没有用户级模型连接配置",invalid_connector:"本机连接配置无法核对",invalid_budget:"完整历史及新问题无法在本次预算内发送",admission_required:"缺少有效准入或在档准入被拒绝",admission_invalid:"在档准入无法核对"};
const admissions:Record<string,string>={admitted:"在档准入有效",missing:"没有匹配准入",rejected:"在档准入被拒绝",invalid:"准入记录无法核对"};
const at=(s:unknown)=>typeof s==="string"?Date.parse(s):NaN;
const has=(m:Record<string,string>,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(m,k);
const integer=(n:unknown,a:number,b:number)=>typeof n==="number"&&Number.isSafeInteger(n)&&n>=a&&n<=b;
function safeText(s:unknown,limit:number):s is string{
  return typeof s==="string"&&!!s.trim()&&new TextEncoder().encode(s).length<=limit&&!/[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u.test(s)&&!Array.from(s).some(c=>c.length===1&&/[\ud800-\udfff]/u.test(c));
}
function safeOrigin(s:unknown):s is string{
  if(!line(s,256)||!/^https?:\/\/[^\s\\/?#@]+$/i.test(s))return false;
  try{const u=new URL(s);return !!u.hostname&&!u.username&&!u.password&&u.pathname==="/"&&!u.search&&!u.hash&&(u.protocol==="https:"||u.protocol==="http:");}catch{return false;}
}
function completed(v:NativePersonalChatTurnView,id:string){
  return !!v&&v.chat_id===id&&chatID.test(id)&&v.status==="completed"&&!!v.run_id&&runID.test(v.run_id)&&has(roles,v.role)&&!!v.review_digest&&digest.test(v.review_digest)&&
    (v.previous_run_id===undefined?v.history_digest===undefined:runID.test(v.previous_run_id)&&v.previous_run_id!==v.run_id&&!!v.history_digest&&digest.test(v.history_digest))&&
    safeText(v.question,8192)&&safeText(v.answer,131072)&&line(v.provider_id,256)&&line(v.model,256)&&!!v.protocol&&protocols.has(v.protocol)&&
    (v.verification==="synthetic"||v.verification==="physical")&&!!v.usage&&integer(v.usage.prompt_tokens,1,24000)&&integer(v.usage.completion_tokens,1,4000)&&
    integer(v.usage.total_tokens,1,28000)&&v.usage.total_tokens===v.usage.prompt_tokens+v.usage.completion_tokens;
}
function validConversation(v:NativePersonalChatConversationView,id:string){
  if(!v||v.chat_id!==id||!chatID.test(id)||!Array.isArray(v.turns)||v.turns.length>5||new Set(v.turns.map(t=>t?.run_id)).size!==v.turns.length)return false;
  const first=v.turns[0],last=v.turns[v.turns.length-1];
  if(!v.turns.every((t,i)=>completed(t,id)&&t.previous_run_id===(i?v.turns[i-1].run_id:undefined)&&t.role===first.role&&t.provider_id===first.provider_id&&t.model===first.model&&t.protocol===first.protocol&&t.verification===first.verification))return false;
  if(v.role!==undefined&&!has(roles,v.role)||first&&v.role!==undefined&&v.role!==first.role)return false;
  if(v.status==="verified")return v.turns.length>=1&&v.turns.length<=4&&v.role===first.role&&v.tail_run_id===last.run_id&&!!v.history_digest&&digest.test(v.history_digest)&&v.reason===undefined;
  if(v.tail_run_id!==undefined||v.history_digest!==undefined)return false;
  if(v.status==="not_found")return v.turns.length===0&&v.reason===undefined&&v.role===undefined;
  if(v.status==="unconfirmed")return v.reason===undefined||has(reasonLabels,v.reason);
  return v.status==="blocked"&&has(reasonLabels,v.reason);
}
const historyIntro="以下本会话前情供背景参考，由上一任务的事件投影生成：\n";
function exactHistory(raw:unknown,turns:NativePersonalChatTurnView[]){
  if(typeof raw!=="string"||!raw.startsWith(historyIntro)||new TextEncoder().encode(raw).length>24*1024)return false;
  try{
    const parsed=JSON.parse(raw.slice(historyIntro.length));
    return !!parsed&&Object.keys(parsed).length===1&&Array.isArray(parsed.history)&&parsed.history.length===turns.length&&parsed.history.every((r:unknown,i:number)=>{
      if(!r||typeof r!=="object"||Object.keys(r).length!==2)return false;
      const pair=r as {question?:unknown;answer?:unknown};return pair.question===turns[i].question&&pair.answer===turns[i].answer;
    });
  }catch{return false;}
}
function connection(v:NativePersonalChatContinuationPreview){
  return line(v.provider_id,256)&&line(v.model,256)&&!!v.protocol&&protocols.has(v.protocol)&&safeOrigin(v.endpoint_origin)&&!!v.endpoint_digest&&digest.test(v.endpoint_digest);
}
function budgets(v:NativePersonalChatContinuationPreview){return v.max_requests===1&&integer(v.max_input_tokens,1,24000)&&integer(v.max_prompt_tokens,1,v.max_input_tokens!)&&integer(v.max_output_tokens,1,4000)&&integer(v.max_wall_seconds,1,180);}
function validPlan(v:NativePersonalChatContinuationPreview,q:NativePersonalChatContinuationRequest,h:NativePersonalChatConversationView){
  if(!v||v.chat_id!==q.chat_id||v.tail_run_id!==q.tail_run_id||v.question!==q.question||!safeText(v.question,8192)||v.credential_status!=="not_checked"||typeof v.max_cost_usd!=="number"||!Number.isFinite(v.max_cost_usd)||v.max_cost_usd<0)return false;
  if(v.status==="blocked"){
    const blockedRole:string|undefined=(v as {role?:string}).role;
    if(blockedRole&&blockedRole!==h.role||!has(reasonLabels,v.reason)||v.run_id!==undefined||v.review_digest!==undefined||v.created_at!==undefined||v.valid_until!==undefined)return false;
    if(v.history_digest!==undefined&&v.history_digest!==h.history_digest||v.history_turns!==undefined&&v.history_turns!==h.turns.length||v.history_text!==undefined&&!exactHistory(v.history_text,h.turns))return false;
    return true;
  }
  return v.status==="reviewable"&&v.role===h.role&&!v.reason&&!!v.run_id&&runID.test(v.run_id)&&!h.turns.some(t=>t.run_id===v.run_id)&&!!v.history_digest&&v.history_digest===h.history_digest&&
    v.history_turns===h.turns.length&&exactHistory(v.history_text,h.turns)&&connection(v)&&v.provider_id===h.turns[0].provider_id&&v.model===h.turns[0].model&&v.protocol===h.turns[0].protocol&&(v.admission_mode==="required"||v.admission_mode==="optional")&&v.admission_state==="admitted"&&budgets(v)&&
    at(v.created_at)<=Date.now()&&at(v.valid_until)>Date.now()&&at(v.valid_until)-at(v.created_at)===300000&&!!v.review_digest&&digest.test(v.review_digest)&&v.review_digest!==v.endpoint_digest&&v.review_digest!==v.history_digest;
}
function validTurn(v:NativePersonalChatTurnView,chat:string,run:string,p?:NativePersonalChatContinuationPreview){
  if(!v||v.chat_id!==chat||v.run_id!==run||!chatID.test(chat)||!runID.test(run))return false;
  if(v.status==="not_found")return Object.keys(v).every(k=>["chat_id","run_id","status"].includes(k));
  if(v.status==="running"||v.status==="stopping")return !!v.review_digest&&digest.test(v.review_digest)&&(!p||v.review_digest===p.review_digest)&&Object.keys(v).every(k=>["chat_id","run_id","status","review_digest"].includes(k));
  if(v.status==="unconfirmed"){
    if(v.answer!==undefined||v.usage!==undefined||v.verification!==undefined||v.previous_run_id!==undefined&&!runID.test(v.previous_run_id)||v.history_digest!==undefined&&!digest.test(v.history_digest))return false;
    if(v.role!==undefined&&!has(roles,v.role)||v.review_digest!==undefined&&!digest.test(v.review_digest)||v.question!==undefined&&!safeText(v.question,8192)||v.provider_id!==undefined&&!line(v.provider_id,256)||v.model!==undefined&&!line(v.model,256)||v.protocol!==undefined&&!protocols.has(v.protocol))return false;
    return !p||(v.role===undefined||v.role===p.role)&&(v.review_digest===undefined||v.review_digest===p.review_digest)&&(v.question===undefined||v.question===p.question)&&
      (v.provider_id===undefined||v.provider_id===p.provider_id)&&(v.model===undefined||v.model===p.model)&&(v.protocol===undefined||v.protocol===p.protocol)&&(v.previous_run_id===undefined||v.previous_run_id===p.tail_run_id)&&(v.history_digest===undefined||v.history_digest===p.history_digest);
  }
  return completed(v,chat)&&(!p||v.previous_run_id===p.tail_run_id&&v.history_digest===p.history_digest&&v.role===p.role&&v.review_digest===p.review_digest&&v.question===p.question&&v.provider_id===p.provider_id&&v.model===p.model&&v.protocol===p.protocol&&v.usage!.prompt_tokens<=p.max_prompt_tokens!&&v.usage!.completion_tokens<=p.max_output_tokens!);
}
function Turn({v}:{v:NativePersonalChatTurnView}){
  return <div className="ah-signal-evidence"><p>运行编号：{v.run_id}</p>{v.previous_run_id&&<p>前一轮运行：{v.previous_run_id}</p>}
    {v.status==="completed"&&<><p>{v.verification==="synthetic"?"合成替身验证（不是实际模型回答）":"实际模型返回（不保证事实正确）"}</p><h4>原问题</h4><p style={{whiteSpace:"pre-wrap"}}>{v.question}</p><h4>原回答</h4><p style={{whiteSpace:"pre-wrap"}}>{v.answer}</p>
      <p>实际在档 Token：输入 {v.usage!.prompt_tokens} · 输出 {v.usage!.completion_tokens} · 合计 {v.usage!.total_tokens}。</p></>}
  </div>;
}
export default function NativePersonalChatContinuePanel({onActiveChange,memoryAttempts:sharedMemoryAttempts}:Props){
  const op=usePanelOperation(),alive=useRef(true),active=useRef(false),stopBusy=useRef(false),activeID=useRef("");
  const memoryBusyRef=useRef(false),ownMemoryAttempts=useRef(new Map<string,PersonalChatMemoryAttempt>());
  const memoryAttempts=sharedMemoryAttempts??ownMemoryAttempts.current;
  const [memoryBusy,setMemoryBusy]=useState(false);
  const onMemoryBusyChange=useCallback((value:boolean)=>{const changed=memoryBusyRef.current!==value;memoryBusyRef.current=value;setMemoryBusy(value);if(changed&&!active.current)onActiveChange(value);},[onActiveChange]);
  const [chat,setChat]=useState(""),[conversation,setConversation]=useState<NativePersonalChatConversationView>(),[question,setQuestion]=useState(""),[plan,setPlan]=useState<NativePersonalChatContinuationPreview>(),
    [historyConsent,setHistoryConsent]=useState(false),[modelConsent,setModelConsent]=useState(false),[current,setCurrent]=useState<NativePersonalChatContinuationPreview>(),[live,setLive]=useState<NativePersonalChatTurnView>(),
    [result,setResult]=useState<NativePersonalChatTurnView>(),[error,setError]=useState(""),[stopMessage,setStopMessage]=useState(""),[sending,setSending]=useState(false),[stopping,setStopping]=useState(false),[requested,setRequested]=useState(false),
    [manualChat,setManualChat]=useState(""),[manualRun,setManualRun]=useState(""),[unresolved,setUnresolved]=useState<Record<string,string>>({}),[clock,setClock]=useState(0);
  useEffect(()=>{alive.current=true;return()=>{alive.current=false;};},[]);
  const expiry=at(plan?.valid_until);
  useEffect(()=>{if(expiry>Date.now()){const t=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,expiry-Date.now()+1)));return()=>clearTimeout(t);}},[expiry,clock]);
  const busy=op.busy||sending||stopping,locked=busy||!!live||memoryBusy;
  function reset(){setPlan(undefined);setHistoryConsent(false);setModelConsent(false);setError("");}
  function selectChat(id:string){if(locked||memoryBusyRef.current)return;reset();setConversation(undefined);setQuestion("");setChat(id);}
  function key(chat:string,run:string){return chat+":"+run;}
  async function read(){
    if(!chatID.test(chat)||locked||memoryBusyRef.current||!!unresolved[chat])return;const t=op.start();if(t===undefined)return;
    reset();setConversation(undefined);
    try{
      const h=await desktop.readPersonalChatConversationNative(chat);if(!op.current(t))return;
      if(!validConversation(h,chat))throw new Error();setConversation(h);
    }catch{if(op.current(t))setError("原对话历史无法完整核对，不能续问。");}
    finally{op.finish(t);}
  }
  function request():NativePersonalChatContinuationRequest|undefined{
    const h=conversation;if(!h||h.status!=="verified"||h.chat_id!==chat||!h.tail_run_id||!safeText(question,8192)||!!unresolved[chat])return;
    return {chat_id:chat,tail_run_id:h.tail_run_id,question};
  }
  async function preview(){
    const q=request(),h=conversation;if(!q||!h||locked||memoryBusyRef.current)return;const t=op.start();if(t===undefined)return;reset();
    try{
      const v=await desktop.previewPersonalChatContinuationNative(q);if(!op.current(t))return;
      if(!validPlan(v,q,h))throw new Error();
      setPlan(v);
    }catch{if(op.current(t)){setConversation(undefined);setError("无法核对完整原对话与新问题的发送计划。请重新读取原会话，不会发送。");}}
    finally{op.finish(t);}
  }
  async function send(){
    const p=plan,q=request(),h=conversation;if(!q||!h||!p||p.status!=="reviewable"||!historyConsent||!modelConsent||locked||memoryBusyRef.current||active.current||!validPlan(p,q,h))return;
    const t=op.start();if(t===undefined)return;
    active.current=true;setCurrent(p);setManualChat(q.chat_id);setManualRun(p.run_id!);activeID.current=key(q.chat_id,p.run_id!);
    setUnresolved(u=>({...u,[q.chat_id]:p.run_id!}));setConversation(undefined);reset();setResult(undefined);setStopMessage("");setRequested(false);setSending(true);onActiveChange(true);
    let terminal=false;
    try{
      const v=await desktop.confirmPersonalChatContinuationNative({...q,run_id:p.run_id!,history_digest:p.history_digest!,review_digest:p.review_digest!,created_at:p.created_at!,valid_until:p.valid_until!,allow_model_send:true,allow_history_send:true});
      if(!op.current(t))return;
      if(!validTurn(v,q.chat_id,p.run_id!,p)||(v.status!=="completed"&&v.status!=="unconfirmed"))throw new Error();
      terminal=true;setResult(v);
      if(v.status==="completed"){setUnresolved(u=>{const next={...u};delete next[q.chat_id];return next;});setQuestion("");}
      else setError("续问结果尚未确认。请只读核对原对话与本次运行编号，不能重复发送。");
    }catch{if(op.current(t))setError("续问结果无法核对，不能判断是否已发送或完成。请只读核对原对话与本次运行编号，不会重试。");}
    finally{active.current=false;if(alive.current){setSending(false);if(!terminal)setLive({chat_id:q.chat_id,run_id:p.run_id!,review_digest:p.review_digest!,status:"unconfirmed"});}op.finish(t);if(terminal)onActiveChange(false);}
  }
  async function cold(){
    if(memoryBusyRef.current||!chatID.test(manualChat)||!runID.test(manualRun)||live&&key(manualChat,manualRun)!==key(live.chat_id,live.run_id!))return;
    const t=op.start();if(t===undefined)return;const pair={chat_id:manualChat,run_id:manualRun};activeID.current=key(pair.chat_id,pair.run_id);
    setError("");setResult(undefined);setStopMessage("");setRequested(false);setPlan(undefined);setHistoryConsent(false);setModelConsent(false);setConversation(undefined);
    const bound=current?.chat_id===pair.chat_id&&current?.run_id===pair.run_id?current:undefined;if(!bound)setCurrent(undefined);
    try{
      const v=await desktop.readPersonalChatTurnStatusNative(pair);if(!op.current(t))return;
      if(!validTurn(v,pair.chat_id,pair.run_id,bound)||live&&v.review_digest!==undefined&&v.review_digest!==live.review_digest||live?.status==="stopping"&&v.status==="running")throw new Error();
      if(v.status==="running"||v.status==="stopping"){if(!live)onActiveChange(true);setLive(v);}
      else if(live){setLive(undefined);onActiveChange(false);}
      if(v.status==="completed"&&unresolved[pair.chat_id]===pair.run_id){setUnresolved(u=>{const next={...u};delete next[pair.chat_id];return next;});if(chat===pair.chat_id)setQuestion("");}
      setResult(v);
    }catch{if(op.current(t))setError("无法核对这两个原编号的续问状态，不能判断为未发送或已经完成。");}
    finally{op.finish(t);}
  }
  const stopTarget=sending&&current?{chat_id:current.chat_id!,run_id:current.run_id!,review_digest:current.review_digest!}:
    (live?.status==="running"||live?.status==="unconfirmed")&&live.review_digest&&live.run_id?{chat_id:live.chat_id,run_id:live.run_id,review_digest:live.review_digest}:undefined;
  async function stop(){
    const target=stopTarget;if(!target||stopBusy.current||requested)return;stopBusy.current=true;setStopping(true);setStopMessage("");
    try{
      const v=await desktop.requestPersonalChatTurnStopNative(target);if(!alive.current||activeID.current!==key(target.chat_id,target.run_id))return;
      if(!v||v.chat_id!==target.chat_id||v.run_id!==target.run_id||v.review_digest!==target.review_digest||v.status!=="stopping")throw new Error();
      setRequested(true);if(live?.chat_id===target.chat_id&&live.run_id===target.run_id)setLive({...live,status:"stopping"});setStopMessage("已核对本次停止请求；只有原续问终态才能确认结束。");
    }catch{if(alive.current&&activeID.current===key(target.chat_id,target.run_id))setStopMessage("停止请求结果尚未确认，不会自动重试。");}
    finally{stopBusy.current=false;if(alive.current)setStopping(false);}
  }
  return <section className="ah-signal-evidence" aria-label="继续原个人对话" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h3>继续原个人对话</h3><p>凭明确输入的原对话编号读取完整已核验链，使用同一角色和本次新问题。不会自动带入首轮、其他对话、记忆、日程、项目或工具。</p>
    {desktop.nativePersonalChatHistoryAvailable?.()===true&&<NativePersonalChatHistoryPicker disabled={locked} onSelect={selectChat}/>}
    <label className="ah-signal-field">续问原对话编号<input value={chat} disabled={locked} onChange={e=>selectChat(e.target.value)}/></label>
    <button type="button" disabled={locked||!chatID.test(chat)||!!unresolved[chat]} onClick={()=>void read()}>读取原个人对话历史</button>
    {!!unresolved[chat]&&<p>原对话有一次结果尚未核对的明确续问。请先按原对话及新运行编号只读核对，不重发。</p>}
    {conversation&&<><h4>已核验的原对话</h4><p>{conversation.role?roles[conversation.role]:"角色未核对"} · 已证实 {conversation.turns.length} 轮</p>
      {conversation.status==="verified"?<p>当前可续尾轮：{conversation.tail_run_id}</p>:<p role="alert">当前不可续问：{conversation.reason?reasonLabels[conversation.reason]:conversation.status==="not_found"?"未找到原对话":"原链尚未核对"}。以下仅显示已证实的前缀，不代表完整历史。</p>}
      <details open><summary>原对话已核验问答（{conversation.turns.length} 轮）</summary>{conversation.turns.map(t=><Turn key={t.run_id} v={t}/>)}</details>
      {conversation.status==="verified"&&desktop.nativePersonalChatMemoryAvailable?.()===true&&<NativePersonalChatMemoryPanel chat_id={conversation.chat_id} role={conversation.role!} history_digest={conversation.history_digest!} turns={conversation.turns.map(t=>({run_id:t.run_id!,question:t.question!}))} disabled={busy||!!live} attempts={memoryAttempts} onBusyChange={onMemoryBusyChange}/>}
      {conversation.status==="verified"&&<><label className="ah-signal-field">本次续问<textarea rows={4} style={{width:"100%",boxSizing:"border-box",resize:"vertical",border:"1px solid var(--wb-line-strong)",borderRadius:8,padding:8,color:"var(--wb-ink)",background:"var(--wb-card)",font:"inherit"}} disabled={locked} value={question} onChange={e=>{if(locked)return;reset();setQuestion(e.target.value);}}/></label>
        <p>最多 8192 UTF-8 字节，保留原换行、空格与制表符。完整历史若超出预算会阻断，不会裁切或摘要替换。</p><button type="button" disabled={locked||!request()} onClick={()=>void preview()}>预览续问发送计划</button></>}
    </>}
    {plan&&<div className="ah-signal-confirm"><h4>本次续问发送计划</h4><p>原对话 {plan.chat_id} · 原尾轮 {plan.tail_run_id}</p>
      {connection(plan)&&<p>供应商 {plan.provider_id} · 模型 {plan.model} · 协议 {plan.protocol} · 目标 {plan.endpoint_origin}</p>}{has(admissions,plan.admission_state)&&<p>本机准入：{admissions[plan.admission_state]}</p>}
      <p>本机静态核对尚未检查实际凭据，不代表连接可用。</p>
      {budgets(plan)&&<p>最多一次模型请求。输入上限 {plan.max_input_tokens} Token，提示预算 {plan.max_prompt_tokens} Token，输出上限 {plan.max_output_tokens} Token，时限 {plan.max_wall_seconds} 秒；费用上限 {plan.max_cost_usd===0?"未设置美元上限（不代表免费）":plan.max_cost_usd+" USD"}。</p>}
      {plan.status==="blocked"?<p role="alert">当前不能续问：{reasonLabels[plan.reason!]}。不会删减历史。</p>:<>
        <p>本次新运行编号：{plan.run_id}；确认期限 {plan.valid_until}。</p><h4>本次即将发送的完整原对话历史（{plan.history_turns} 轮）</h4><p style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{plan.history_text}</p>
        <h4>本次新问题</h4><p style={{whiteSpace:"pre-wrap"}}>{plan.question}</p><p>发送范围仅为上述完整原对话问答、新问题和固定角色提示；不包含其他个人资料、编码工作区或工具。会访问上述供应商，可能消耗模型额度。</p>
        <label className="ah-signal-field" style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" style={{width:"auto",flexShrink:0,marginTop:3}} disabled={locked||at(plan.valid_until)<=Date.now()} checked={historyConsent} onChange={e=>setHistoryConsent(e.target.checked)}/>我同意发送上述完整原对话历史</label>
        <label className="ah-signal-field" style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" style={{width:"auto",flexShrink:0,marginTop:3}} disabled={locked||at(plan.valid_until)<=Date.now()} checked={modelConsent} onChange={e=>setModelConsent(e.target.checked)}/>我同意本次向上述模型发送续问</label>
        <button type="button" disabled={locked||!historyConsent||!modelConsent||at(plan.valid_until)<=Date.now()} onClick={()=>void send()}>确认发送一次续问</button>
      </>}
    </div>}
    {sending&&current&&<p role="status">正在等待原对话 {current.chat_id} · 本次运行 {current.run_id} 结算；不自动发送下一轮。</p>}
    {live&&<p>原前台调用是否结束尚需核对：对话 {live.chat_id} · 运行 {live.run_id}。仅可按这两个原编号查询或明确停止，核对终态前不能离开。</p>}
    {stopTarget&&<button type="button" disabled={stopping||requested} onClick={()=>void stop()}>请求停止原续问</button>}{stopMessage&&<p role="status">{stopMessage}</p>}{error&&<p role="alert">{error}</p>}
    {result&&<div className="ah-signal-confirm"><h4>{result.status==="completed"?"原续问已结算":result.status==="unconfirmed"?"原续问结果尚未确认":result.status==="not_found"?"本次未找到原续问":result.status==="running"?"当前宿主有前台续问调用":"当前宿主正在请求停止"}</h4><p>对话：{result.chat_id} · 运行：{result.run_id}</p>
      {result.status==="completed"?<><Turn v={result}/><p>如需下一轮，重新明确读取原对话完整历史。不会自动续问。</p></>:<p>未核对不代表未发送，不能推断回答或计费。</p>}</div>}
    <label className="ah-signal-field">续问原对话编号（只读核对）<input value={manualChat} disabled={locked} onChange={e=>{if(locked)return;setManualChat(e.target.value);activeID.current=key(e.target.value,manualRun);setResult(undefined);setStopMessage("");}}/></label>
    <label className="ah-signal-field">原续问运行编号（只读核对）<input value={manualRun} disabled={locked} onChange={e=>{if(locked)return;setManualRun(e.target.value);activeID.current=key(manualChat,e.target.value);setResult(undefined);setStopMessage("");}}/></label>
    <button type="button" disabled={busy||memoryBusy||!chatID.test(manualChat)||!runID.test(manualRun)||!!live&&key(manualChat,manualRun)!==key(live.chat_id,live.run_id!)} onClick={()=>void cold()}>只读核对原续问状态</button>
  </section>;
}
