import {useCallback,useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativePersonalChatRequest,NativePersonalChatPreview,NativePersonalChatView} from "../desktop/types";
import {digest,itemID,line,usePanelOperation} from "./nativeCaptureFields";
import NativePersonalChatWithMemoryPanel from "./NativePersonalChatWithMemoryPanel";
import {nativeChatTodoDraftCandidates,nativeChatTodoDraftTitle} from "./nativeChatTodoDraft";

export type TodoChatDraftProposal={serial:number;question:string};
type Props={onActiveChange:(active:boolean)=>void;todoDraftProposal?:TodoChatDraftProposal;onTodoDraftConsumed?:(serial:number)=>boolean;draftBlocked?:boolean;onOfferChatTodoDraft?:(text:string)=>boolean;onChatTodoDraftInvalidated?:()=>void};
type Role=NativePersonalChatRequest["role"];
const roles:Record<Role,string>={organizer:"日程整理助手",explorer:"探索助手"};
const chatID=/^chat_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/,runID=/^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const protocols=new Set(["openai-chat-completions","anthropic-messages","openai-responses","gemini-generate-content"]);
const reasonLabels:Record<string,string>={missing_connector:"没有用户级模型连接配置",invalid_connector:"用户级连接配置无法核对",invalid_budget:"本次有效预算无法核对",admission_required:"缺少有效准入或在档准入被拒绝",admission_invalid:"在档准入记录无法核对"};
const admissionLabels:Record<string,string>={admitted:"在档准入有效",missing:"未有匹配准入记录",rejected:"在档准入已拒绝",invalid:"准入记录无法核对"};
const at=(s:unknown)=>typeof s==="string"?Date.parse(s):NaN;
const integer=(n:unknown,min:number,max:number)=>typeof n==="number"&&Number.isSafeInteger(n)&&n>=min&&n<=max;
const has=(m:Record<string,string>,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(m,k);
function safeText(s:unknown,limit:number):s is string{
  return typeof s==="string"&&!!s.trim()&&new TextEncoder().encode(s).length<=limit&&!/[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u.test(s)&&!Array.from(s).some(c=>c.length===1&&/[\ud800-\udfff]/u.test(c));
}
function safeOrigin(s:unknown):s is string{
  if(!line(s,256)||!/^https?:\/\/[^\s\\/?#@]+$/i.test(s))return false;
  try{const u=new URL(s);return !!u.hostname&&!u.username&&!u.password&&u.pathname==="/"&&!u.search&&!u.hash&&(u.protocol==="https:"||u.protocol==="http:");}catch{return false;}
}
function connection(v:NativePersonalChatPreview){
  return line(v.provider_id,256)&&line(v.model,256)&&!!v.protocol&&protocols.has(v.protocol)&&safeOrigin(v.endpoint_origin)&&!!v.endpoint_digest&&digest.test(v.endpoint_digest);
}
function budgets(v:NativePersonalChatPreview){
  return v.max_requests===1&&integer(v.max_input_tokens,1,24000)&&integer(v.max_prompt_tokens,1,v.max_input_tokens!)&&integer(v.max_output_tokens,1,4000)&&integer(v.max_wall_seconds,1,180);
}
function validPlan(v:NativePersonalChatPreview,q:NativePersonalChatRequest){
  if(!v||v.role!==q.role||v.question!==q.question||!safeText(v.question,8192)||v.credential_status!=="not_checked"||typeof v.max_cost_usd!=="number"||!Number.isFinite(v.max_cost_usd)||v.max_cost_usd<0)return false;
  if(v.status==="blocked"){
    if(!has(reasonLabels,v.reason)||v.chat_id!==undefined||v.run_id!==undefined||v.review_digest!==undefined||v.created_at!==undefined||v.valid_until!==undefined)return false;
    const noConnection=v.provider_id===undefined&&v.model===undefined&&v.protocol===undefined&&v.endpoint_origin===undefined&&v.endpoint_digest===undefined;
    if(v.reason==="missing_connector")return noConnection;
    if(v.reason==="invalid_connector")return noConnection||connection(v);
    if(!connection(v))return false;
    if(v.reason==="invalid_budget")return true;
    return budgets(v)&&(v.admission_mode==="required"||v.admission_mode==="optional")&&(v.reason==="admission_required"?v.admission_state==="missing"||v.admission_state==="rejected":v.admission_state==="invalid"||v.admission_state==="admitted");
  }
  return v.status==="reviewable"&&!v.reason&&!!v.chat_id&&chatID.test(v.chat_id)&&!!v.run_id&&runID.test(v.run_id)&&connection(v)&&
    (v.admission_mode==="required"||v.admission_mode==="optional")&&v.admission_state==="admitted"&&budgets(v)&&
    at(v.created_at)<=Date.now()&&at(v.valid_until)>Date.now()&&at(v.valid_until)-at(v.created_at)===300000&&!!v.review_digest&&digest.test(v.review_digest)&&v.review_digest!==v.endpoint_digest;
}
function validView(v:NativePersonalChatView,id:string,p?:NativePersonalChatPreview){
  if(!v||v.chat_id!==id||!chatID.test(id))return false;
  if(v.memory_id!==undefined||v.memory_digest!==undefined){if(p||!v.memory_id||!itemID.test(v.memory_id)||!v.memory_digest||!digest.test(v.memory_digest))return false;}
  if(v.status==="not_found")return Object.keys(v).every(k=>["chat_id","status"].includes(k));
  if(v.status==="running"||v.status==="stopping")return !!v.review_digest&&digest.test(v.review_digest)&&(!p||v.review_digest===p.review_digest)&&Object.keys(v).every(k=>["chat_id","status","review_digest"].includes(k));
  if(v.status==="unconfirmed"){
    if(v.answer!==undefined||v.usage!==undefined||v.verification!==undefined)return false;
    if(v.role!==undefined&&!has(roles,v.role)||v.run_id!==undefined&&!runID.test(v.run_id)||v.review_digest!==undefined&&!digest.test(v.review_digest)||v.question!==undefined&&!safeText(v.question,8192)||
      v.provider_id!==undefined&&!line(v.provider_id,256)||v.model!==undefined&&!line(v.model,256)||v.protocol!==undefined&&!protocols.has(v.protocol))return false;
    return !p||(v.role===undefined||v.role===p.role)&&(v.run_id===undefined||v.run_id===p.run_id)&&(v.review_digest===undefined||v.review_digest===p.review_digest)&&
      (v.question===undefined||v.question===p.question)&&(v.provider_id===undefined||v.provider_id===p.provider_id)&&(v.model===undefined||v.model===p.model)&&(v.protocol===undefined||v.protocol===p.protocol);
  }
  if(v.status!=="completed"||!has(roles,v.role)||!v.run_id||!runID.test(v.run_id)||!v.review_digest||!digest.test(v.review_digest)||!safeText(v.question,8192)||!safeText(v.answer,131072)||
    !line(v.provider_id,256)||!line(v.model,256)||!v.protocol||!protocols.has(v.protocol)||(v.verification!=="physical"&&v.verification!=="synthetic"))return false;
  if(!v.usage||!integer(v.usage.prompt_tokens,1,24000)||!integer(v.usage.completion_tokens,1,4000)||!integer(v.usage.total_tokens,1,28000)||v.usage.total_tokens!==v.usage.prompt_tokens+v.usage.completion_tokens)return false;
  return !p||v.role===p.role&&v.run_id===p.run_id&&v.review_digest===p.review_digest&&v.question===p.question&&v.provider_id===p.provider_id&&v.model===p.model&&v.protocol===p.protocol&&
    v.usage.prompt_tokens<=p.max_prompt_tokens!&&v.usage.completion_tokens<=p.max_output_tokens!;
}
const statuses:Record<NativePersonalChatView["status"],string>={not_found:"本次未找到原对话",unconfirmed:"对话结果尚未核对",completed:"本次对话已结算",running:"当前宿主有前台模型调用",stopping:"当前宿主正在请求停止"};
function ChatView({v}:{v:NativePersonalChatView}){
  return <div className="ah-signal-confirm"><h4>{statuses[v.status]}</h4><p>原对话编号：{v.chat_id}</p>
    {v.memory_id&&<p>该次明确选择的记忆编号：{v.memory_id}</p>}{v.role&&<p>角色：{roles[v.role]}</p>}{v.question&&<><h4>原问题</h4><p style={{whiteSpace:"pre-wrap"}}>{v.question}</p></>}
    {v.status==="completed"&&<><p>供应商 {v.provider_id} · 模型 {v.model} · {v.protocol} · {v.verification==="synthetic"?"合成替身验证（不是真实模型回答）":"实际模型返回（非事实正确性的保证）"}</p>
      <h4>本次回答</h4><p style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{v.answer}</p>
      {v.usage?<p>实际在档 Token：输入 {v.usage.prompt_tokens} · 输出 {v.usage.completion_tokens} · 合计 {v.usage.total_tokens}。</p>:<p>没有可信的实际 Token 用量，不据此推断免费。</p>}</>}
    {v.status==="unconfirmed"&&<p>未核对不等于未发送，不能推断回答或计费。请仅按原编号冷读，不自动重发或续聊。</p>}
    {(v.status==="running"||v.status==="stopping")&&<p>当前是宿主调用状态，尚不能据此确认回答或计费。</p>}
  </div>;
}
export default function NativePersonalChatPanel({onActiveChange,todoDraftProposal,onTodoDraftConsumed,draftBlocked,onOfferChatTodoDraft,onChatTodoDraftInvalidated}:Props){
  const op=usePanelOperation(),alive=useRef(true),active=useRef(false),stopBusy=useRef(false),activeID=useRef("");
  const memoryBusyRef=useRef(false),memoryOwnerRef=useRef(false);
  const consumedTodoDraft=useRef(0),[consumedTodoSerial,setConsumedTodoSerial]=useState(0);
  const chatTodoSourceEpoch=useRef(Symbol("chat-todo-source")),selectedChatTodoRef=useRef(""),[selectedChatTodo,setSelectedChatTodo]=useState("");
  const clearChatTodoSelection=useCallback(()=>{selectedChatTodoRef.current="";setSelectedChatTodo("");},[]);
  const invalidateChatTodoDraft=useCallback(()=>{chatTodoSourceEpoch.current=Symbol("chat-todo-source");clearChatTodoSelection();onChatTodoDraftInvalidated?.();},[clearChatTodoSelection,onChatTodoDraftInvalidated]);
  const [memoryMode,setMemoryMode]=useState(false),[memoryBusy,setMemoryBusy]=useState(false),[memoryOwner,setMemoryOwner]=useState(false);
  const onMemoryBusyChange=useCallback((value:boolean)=>{if(value)invalidateChatTodoDraft();memoryBusyRef.current=value;setMemoryBusy(value);},[invalidateChatTodoDraft]);
  const onMemoryActiveChange=useCallback((value:boolean)=>{if(value)invalidateChatTodoDraft();const changed=memoryOwnerRef.current!==value;memoryOwnerRef.current=value;setMemoryOwner(value);if(changed&&!active.current)onActiveChange(value);},[onActiveChange,invalidateChatTodoDraft]);
  const [role,setRole]=useState<Role|"">(""),[question,setQuestion]=useState(""),[plan,setPlan]=useState<NativePersonalChatPreview>(),[consent,setConsent]=useState(false),[sent,setSent]=useState(false),
    [current,setCurrent]=useState<NativePersonalChatPreview>(),[live,setLive]=useState<NativePersonalChatView>(),[result,setResult]=useState<NativePersonalChatView>(),[error,setError]=useState(""),[stopMessage,setStopMessage]=useState(""),
    [sending,setSending]=useState(false),[stopping,setStopping]=useState(false),[requested,setRequested]=useState(false),[manualID,setManualID]=useState(""),[clock,setClock]=useState(0);
  useEffect(()=>{alive.current=true;return()=>{alive.current=false;};},[]);
  const expiry=at(plan?.valid_until);
  useEffect(()=>{if(expiry>Date.now()){const timer=setTimeout(()=>setClock(v=>v+1),Math.min(2147483647,Math.max(1,expiry-Date.now()+1)));return()=>clearTimeout(timer);}},[expiry,clock]);
  const busy=op.busy||sending||stopping,locked=busy||!!live||memoryBusy||memoryOwner;
  const memoryAvailable=desktop.nativePersonalChatWithMemoryAvailable?.()===true;
  function reset(){invalidateChatTodoDraft();setPlan(undefined);setConsent(false);setSent(false);setError("");}
  // 原回答须仍由本面板实际确认过的普通对话计划锚定；任意历史冷读不是这个入口。
  const chatTodoAvailable=!!onOfferChatTodoDraft&&desktop.nativePersonalChatAvailable?.()===true&&desktop.nativePersonalTodosAvailable?.()===true;
  const chatTodoSource=chatTodoAvailable&&!memoryMode&&current?.status==="reviewable"&&result?.status==="completed"&&
    current.chat_id===result.chat_id&&result.chat_id===manualID&&result.memory_id===undefined&&result.memory_digest===undefined&&
    validView(result,manualID,current)?result:undefined;
  const chatTodoBlocked=draftBlocked===true||locked||memoryMode;
  const chatTodoCandidates=chatTodoSource?nativeChatTodoDraftCandidates(chatTodoSource.answer):undefined,chatTodoOwner=chatTodoSourceEpoch.current;
  useEffect(()=>{if(chatTodoBlocked||!chatTodoSource)clearChatTodoSelection();},[chatTodoBlocked,chatTodoSource,clearChatTodoSelection]);
  function chooseChatTodo(text:string){
    if(chatTodoBlocked||!chatTodoSource||chatTodoOwner!==chatTodoSourceEpoch.current)return;
    if(text!==""&&(!nativeChatTodoDraftTitle(text)||!chatTodoCandidates?.lines.includes(text)))return;
    selectedChatTodoRef.current=text;setSelectedChatTodo(text);
  }
  function offerChatTodo(){
    if(chatTodoBlocked||!chatTodoSource||chatTodoOwner!==chatTodoSourceEpoch.current||!onOfferChatTodoDraft||active.current||stopBusy.current||memoryBusyRef.current||memoryOwnerRef.current)return;
    const text=selectedChatTodoRef.current;
    if(text!==selectedChatTodo||!nativeChatTodoDraftTitle(text)||!nativeChatTodoDraftCandidates(chatTodoSource.answer).lines.includes(text))return;
    if(onOfferChatTodoDraft(text)===true)clearChatTodoSelection();
  }
  // 仅显式采用本次本地草稿，不改变原对话回执或任何模型、记忆授权。
  const todoDraft=todoDraftProposal&&Object.keys(todoDraftProposal).length===2&&integer(todoDraftProposal.serial,1,Number.MAX_SAFE_INTEGER)&&
    todoDraftProposal.serial>consumedTodoSerial&&safeText(todoDraftProposal.question,8192)?todoDraftProposal:undefined;
  const todoDraftLocked=draftBlocked===true||locked||memoryMode||result?.status==="unconfirmed";
  const todoDraftReplaces=question!==""||role!==""||!!plan||consent;
  function consumeTodoDraft(serial:number,use:boolean){
    if(!todoDraft||todoDraft.serial!==serial||serial<=consumedTodoDraft.current)return;
    if(use&&(todoDraftLocked||active.current||stopBusy.current||memoryBusyRef.current||memoryOwnerRef.current))return;
    // 父级必须先核对本次仍为当前提案，拒绝迟到的页面/编号或忙碌状态。
    if(onTodoDraftConsumed?.(serial)!==true)return;
    consumedTodoDraft.current=serial;setConsumedTodoSerial(serial);
    if(use){reset();setRole("organizer");setQuestion(todoDraft.question);}
  }
  const request=():NativePersonalChatRequest|undefined=>role&&safeText(question,8192)?{role,question}:undefined;
  async function preview(){
    const q=request();if(!q||locked||memoryMode||memoryBusyRef.current||memoryOwnerRef.current||sent)return;const t=op.start();if(t===undefined)return;
    invalidateChatTodoDraft();setPlan(undefined);setConsent(false);setError("");
    try{
      const p=await desktop.previewPersonalChatNative(q);if(!op.current(t))return;
      if(!validPlan(p,q))throw new Error();setPlan(p);
    }catch{if(op.current(t))setError("无法核对本机个人对话发送计划，不能发送。");}
    finally{op.finish(t);}
  }
  async function send(){
    const p=plan,q=request();if(!q||!p||p.status!=="reviewable"||!consent||sent||locked||memoryMode||memoryBusyRef.current||memoryOwnerRef.current||active.current||!validPlan(p,q))return;
    const t=op.start();if(t===undefined)return;
    invalidateChatTodoDraft();active.current=true;setSent(true);setPlan(undefined);setConsent(false);setCurrent(p);setManualID(p.chat_id!);activeID.current=p.chat_id!;
    setError("");setStopMessage("");setRequested(false);setResult(undefined);setSending(true);onActiveChange(true);
    let terminal=false;
    try{
      const v=await desktop.confirmPersonalChatNative({...q,chat_id:p.chat_id!,run_id:p.run_id!,created_at:p.created_at!,valid_until:p.valid_until!,review_digest:p.review_digest!,allow_model_send:true});
      if(!op.current(t))return;
      if(!validView(v,p.chat_id!,p)||(v.status!=="completed"&&v.status!=="unconfirmed"))throw new Error();
      terminal=true;setResult(v);
      if(v.status==="unconfirmed")setError("结果尚未确认，可能已发生模型请求。请只读核对原对话编号。");
    }catch{if(op.current(t))setError("个人对话结果无法核对，不能判断是否已发送或完成。请保留原编号并只读核对，不会重试。");}
    finally{
      active.current=false;if(alive.current){setSending(false);if(!terminal)setLive({chat_id:p.chat_id!,review_digest:p.review_digest!,status:"unconfirmed"});}
      op.finish(t);if(terminal)onActiveChange(false);
    }
  }
  async function cold(){
    if(memoryMode||memoryBusyRef.current||memoryOwnerRef.current||!chatID.test(manualID)||live&&manualID!==live.chat_id)return;const t=op.start();if(t===undefined)return;const original=manualID;activeID.current=original;
    invalidateChatTodoDraft();setResult(undefined);setError("");setStopMessage("");setRequested(false);setPlan(undefined);setConsent(false);
    const bound=current?.chat_id===original?current:undefined;if(!bound)setCurrent(undefined);
    try{
      const v=await desktop.readPersonalChatStatusNative(original);if(!op.current(t))return;
      if(!validView(v,original,bound)||live&&v.review_digest!==undefined&&v.review_digest!==live.review_digest||live?.status==="stopping"&&v.status==="running")throw new Error();
      if(v.status==="running"||v.status==="stopping"){if(!live)onActiveChange(true);setLive(v);}
      else if(live){setLive(undefined);onActiveChange(false);}
      setResult(v);
    }catch{if(op.current(t))setError("无法核对原对话编号，不能判断为未发送、已完成或不存在。");}
    finally{op.finish(t);}
  }
  const stopTarget=sending&&current?{chat_id:current.chat_id!,review_digest:current.review_digest!}:
    (live?.status==="running"||live?.status==="unconfirmed")&&live.review_digest?{chat_id:live.chat_id,review_digest:live.review_digest}:undefined;
  async function stop(){
    const target=stopTarget;if(!target||stopBusy.current||requested)return;
    invalidateChatTodoDraft();stopBusy.current=true;setStopping(true);setStopMessage("");
    try{
      const v=await desktop.requestPersonalChatStopNative(target);if(!alive.current||activeID.current!==target.chat_id)return;
      if(!v||v.chat_id!==target.chat_id||v.review_digest!==target.review_digest||v.status!=="stopping")throw new Error();
      setRequested(true);if(live?.chat_id===target.chat_id)setLive({...live,status:"stopping"});setStopMessage("已核对本次停止请求；只有原对话终态才能确认结束。");
    }catch{if(alive.current&&activeID.current===target.chat_id)setStopMessage("停止请求结果尚未确认，不会自动重试。");}
    finally{stopBusy.current=false;if(alive.current)setStopping(false);}
  }
  return <section className="ah-signal-evidence" aria-label="本机个人对话" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h3>本机个人对话</h3><p>选择一个个人助手角色，明确一次向模型发送你本次的问题。与编码工作区独立，默认不带入个人记忆、日历、待办、提醒、项目文件、历史对话或外部工具；不自动保存为记忆、续聊或执行其他任务。</p>
    {todoDraft&&<section className="ah-signal-confirm" aria-label="待办问题草稿">
      <h4>待办问题草稿</h4><p>来自你明确选择的待办文字。只填写可编辑的问题，不读取其他待办、记忆或日程，不执行任务或发送模型。</p>
      <p style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{todoDraft.question}</p>
      {todoDraftReplaces&&<p>采用会替换当前问题、切换至日程整理助手，并清除未发送的旧计划和同意。</p>}
      {memoryMode&&<p>请先明确退出带记忆的对话模式，再使用普通待办草稿。</p>}
      {todoDraftLocked&&!memoryMode&&<p>当前原操作或对话尚待核对，暂不能采用新草稿。</p>}
      <button type="button" disabled={todoDraftLocked||!onTodoDraftConsumed} onClick={()=>consumeTodoDraft(todoDraft.serial,true)}>{todoDraftReplaces?"使用待办问题草稿（替换当前问题）":"使用待办问题草稿"}</button>
      <button type="button" disabled={!onTodoDraftConsumed} onClick={()=>consumeTodoDraft(todoDraft.serial,false)}>保留当前问题</button>
    </section>}
    <label className="ah-signal-field">个人助手角色<select value={role} disabled={locked} onChange={e=>{if(locked||memoryBusyRef.current||memoryOwnerRef.current)return;reset();if(!e.target.value)setMemoryMode(false);setRole(e.target.value as Role|"");}}><option value="">请明确选择角色</option>{Object.entries(roles).map(([k,v])=><option key={k} value={k}>{v}</option>)}</select></label>
    <label className="ah-signal-field">本次问题<textarea rows={4} style={{width:"100%",boxSizing:"border-box",resize:"vertical",border:"1px solid var(--wb-line-strong)",borderRadius:8,padding:8,color:"var(--wb-ink)",background:"var(--wb-card)",font:"inherit"}} disabled={locked} value={question} onChange={e=>{if(locked||memoryBusyRef.current||memoryOwnerRef.current)return;reset();setQuestion(e.target.value);}}/></label><p>最多 8192 UTF-8 字节，保留原换行和制表符；请勿输入凭据或不希望发送给模型的信息。</p>
    {(memoryAvailable||memoryMode)&&<button type="button" disabled={locked||!role} onClick={()=>{if(locked||memoryBusyRef.current||memoryOwnerRef.current||!memoryMode&&!memoryAvailable)return;reset();setMemoryMode(v=>!v);}}>{memoryMode?"不使用记忆，返回普通对话":"为本次问题选择一条本机记忆"}</button>}
    {memoryMode&&role?<NativePersonalChatWithMemoryPanel role={role} question={question} disabled={busy||!!live} onBusyChange={onMemoryBusyChange} onActiveChange={onMemoryActiveChange}/>:<>
    <button type="button" disabled={locked||sent||!request()} onClick={()=>void preview()}>预览个人对话发送计划</button>
    {sent&&!locked&&<p>本次确认已消费；不会重新发送原计划。如需新的独立对话，请明确输入新的问题并重新核对。</p>}
    {plan&&<div className="ah-signal-confirm"><h4>本机模型发送计划</h4><p>角色：{roles[plan.role]}</p>
      {connection(plan)&&<dl><dt>供应商 / 模型 / 协议</dt><dd>{plan.provider_id} · {plan.model} · {plan.protocol}</dd><dt>连接目标（安全来源标识）</dt><dd>{plan.endpoint_origin}</dd></dl>}
      {has(admissionLabels,plan.admission_state)&&<p>本机在档准入：{admissionLabels[plan.admission_state]}；模式 {plan.admission_mode==="required"?"必需":"可选"}。</p>}
      <p>这里只核对本机配置；未检查实际凭据或发送请求，不代表连接可用。</p>
      {budgets(plan)&&<><p>本次最多 1 次模型请求；输入上限 {plan.max_input_tokens} Token，提示预算 {plan.max_prompt_tokens} Token，输出上限 {plan.max_output_tokens} Token，时限 {plan.max_wall_seconds} 秒。</p><p>费用上限：{plan.max_cost_usd===0?"未设置美元上限（不代表免费）":plan.max_cost_usd+" USD"}。</p></>}
      {plan.status==="blocked"?<p role="alert">当前不能发送：{reasonLabels[plan.reason!]}</p>:<>
        <p>原对话编号：{plan.chat_id} · 运行编号：{plan.run_id}</p><p>本次确认有效至 {plan.valid_until}。</p>
        <h4>本次将发送的问题</h4><p style={{whiteSpace:"pre-wrap"}}>{plan.question}</p><p>仅本次问题和固定角色提示，不包含其他个人资料、历史、项目或工具。实际请求会访问上述供应商，可能消耗模型额度。</p>
        <label className="ah-signal-field" style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" style={{width:"auto",flexShrink:0,marginTop:3}} checked={consent} disabled={locked||at(plan.valid_until)<=Date.now()} onChange={e=>setConsent(e.target.checked)}/>我同意仅发送本次问题给上述模型</label>
        <button type="button" disabled={locked||!consent||at(plan.valid_until)<=Date.now()} onClick={()=>void send()}>确认发送一次个人对话</button>
      </>}
    </div>}
    {sending&&current&&<p role="status">正在等待本次原模型调用 {current.chat_id} 结算；不会自动发送第二次。</p>}
    {live&&<p>{live.status==="unconfirmed"?"无法确认原调用是否已结束。":"最近核对到当前宿主仍有前台调用。"} 原对话 {live.chat_id}；请只读核对此编号或明确请求停止。核对终态前不能离开。</p>}
    {stopTarget&&<button type="button" disabled={stopping||requested} onClick={()=>void stop()}>请求停止原对话</button>}
    {stopMessage&&<p role="status">{stopMessage}</p>}{error&&<p role="alert">{error}</p>}{result&&<ChatView v={result}/>}
    {chatTodoCandidates&&chatTodoCandidates.lines.length>0&&<section className="ah-signal-confirm" aria-label="从本次回答选择待办草稿">
      <h4>从本次回答选择待办草稿</h4><p>只选本次回答中一条符合单行格式的可见原文，不自动提取行动、安排截止、执行或新增待办。答案未必正确，请自行核对。</p>
      <label className="ah-signal-field">选择回答中的一行<select value={selectedChatTodo} disabled={chatTodoBlocked} onChange={e=>chooseChatTodo(e.target.value)}>
        <option value="">请明确选择一行原文</option>{chatTodoCandidates.lines.map(text=><option key={text} value={text}>{text}</option>)}
      </select></label>
      {chatTodoCandidates.limited&&<p>最多列出前12条不同且符合格式的原文；其余可自行手工填写。</p>}
      <button type="button" disabled={chatTodoBlocked||!chatTodoCandidates.lines.includes(selectedChatTodo)} onClick={offerChatTodo}>将所选原文作为待办草稿</button>
    </section>}
    <label className="ah-signal-field">原对话编号（只读核对）<input value={manualID} disabled={locked} onChange={e=>{if(locked)return;invalidateChatTodoDraft();setManualID(e.target.value);activeID.current=e.target.value;setCurrent(undefined);setResult(undefined);setStopMessage("");setRequested(false);}}/></label>
    <button type="button" disabled={busy||!chatID.test(manualID)||!!live&&manualID!==live.chat_id} onClick={()=>void cold()}>只读核对原对话状态</button><p>只能查询这个明确编号，不重启、重发或续聊。</p>
    </>}
  </section>;
}
