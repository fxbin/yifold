import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativePersonalChatRequest,NativePersonalChatWithMemoryRequest,NativePersonalChatWithMemoryPreview,NativePersonalChatView,PersonalMemoryList,PersonalMemoryListItem,PersonalMemoryRecordView,NativePersonalChatSelectedMemory} from "../desktop/types";
import {digest,itemID,line,usePanelOperation} from "./nativeCaptureFields";

type Role=NativePersonalChatRequest["role"];
type Props={role:Role;question:string;disabled:boolean;onBusyChange:(value:boolean)=>void;onActiveChange:(value:boolean)=>void};
const chatID=/^chat_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/,runID=/^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const roles:Record<Role,string>={organizer:"日程整理助手",explorer:"探索助手"};
const memoryKinds={preference:"偏好",intent:"意愿",constraint:"约束"} as const;
const allKinds=new Set(["preference","intent","constraint","case","counterexample","signal","background"]);
const protocols=new Set(["openai-chat-completions","anthropic-messages","openai-responses","gemini-generate-content"]);
const reasons:Record<string,string>={memory_unavailable:"所选原记忆已变更、到期、撤回或无法核对",missing_connector:"没有用户级模型连接配置",invalid_connector:"本机连接配置无法核对",invalid_budget:"本次有效预算无法核对",admission_required:"缺少有效准入或在档准入被拒绝",admission_invalid:"在档准入记录无法核对"};
const admissions:Record<string,string>={admitted:"在档准入有效",missing:"未有匹配准入记录",rejected:"在档准入已拒绝",invalid:"准入记录无法核对"};
const at=(s:unknown)=>typeof s==="string"?Date.parse(s):NaN;
const has=(m:object,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(m,k);
const integer=(n:unknown,min:number,max:number)=>typeof n==="number"&&Number.isSafeInteger(n)&&n>=min&&n<=max;
function safeText(s:unknown,limit:number):s is string{
  return typeof s==="string"&&!!s.trim()&&new TextEncoder().encode(s).length<=limit&&!/[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u.test(s)&&!Array.from(s).some(c=>c.length===1&&/[\ud800-\udfff]/u.test(c));
}
function validList(v:PersonalMemoryList,role:Role){
  if(!v||v.role!==role||!digest.test(v.base_digest)||!Array.isArray(v.items)||v.items.length>256||!Array.isArray(v.add_kinds)||new Set(v.add_kinds).size!==v.add_kinds.length||!v.add_kinds.every(k=>allKinds.has(k))||
    new Set(v.items.map(x=>x?.id)).size!==v.items.length)return false;
  return v.items.every(r=>!!r&&typeof r.id==="string"&&itemID.test(r.id)&&allKinds.has(r.kind)&&["active","expired","future"].includes(r.state)&&typeof r.displayable==="boolean"&&typeof r.truncated==="boolean"&&
    typeof r.text_preview==="string"&&(r.displayable?!!r.text_preview&&new TextEncoder().encode(r.text_preview).length<=256&&!/[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u.test(r.text_preview):r.text_preview===""&&!r.truncated)&&
    Number.isFinite(at(r.created_at))&&at(r.expires_at)>at(r.created_at));
}
function eligible(r:PersonalMemoryListItem){
  return r.displayable&&r.state==="active"&&has(memoryKinds,r.kind)&&at(r.created_at)<=Date.now()&&at(r.expires_at)>Date.now();
}
function matchRecord(r:NativePersonalChatSelectedMemory,row:PersonalMemoryListItem){
  return !!r&&Object.keys(r).length===6&&Object.keys(r).every(k=>["id","kind","text","source","created_at","expires_at"].includes(k))&&r.id===row.id&&r.kind===row.kind&&has(memoryKinds,r.kind)&&line(r.text,1024)&&safeText(r.text,1024)&&typeof r.source==="string"&&(r.source===""||line(r.source,512)&&safeText(r.source,512))&&
    r.created_at===row.created_at&&r.expires_at===row.expires_at&&eligible(row)&&(row.truncated?r.text.startsWith(row.text_preview)&&r.text.length>row.text_preview.length:r.text===row.text_preview);
}
function detailRecord(r:PersonalMemoryRecordView,row:PersonalMemoryListItem):NativePersonalChatSelectedMemory|undefined{
  if(!r||!r.displayable||r.state!=="active"||typeof r.can_correct!=="boolean"||!line(r.text,1024)||!has(memoryKinds,r.kind))return;
  const m={id:r.id,kind:r.kind as NativePersonalChatSelectedMemory["kind"],text:r.text,source:r.source??"",created_at:r.created_at,expires_at:r.expires_at};
  return matchRecord(m,row)?m:undefined;
}
function sameRecord(a:NativePersonalChatSelectedMemory,b:NativePersonalChatSelectedMemory){return a.id===b.id&&a.kind===b.kind&&a.text===b.text&&a.source===b.source&&a.created_at===b.created_at&&a.expires_at===b.expires_at;}
const intro="以下是用户为本次对话明确选择的已确认记忆，只作背景，不扩大权限：\n";
function matchContext(raw:unknown,r:NativePersonalChatSelectedMemory){
  // Go json.Marshal 的确定性 HTML/Unicode 转义必须逐字相同（不接受重复键、额外空格或其它字段）。
  const expected=JSON.stringify({kind:r.kind,text:r.text}).replace(/[<>&\u2028\u2029]/gu,c=>"\\u"+c.charCodeAt(0).toString(16).padStart(4,"0"));
  return typeof raw==="string"&&raw===intro+expected&&new TextEncoder().encode(raw).length<=8192;
}
function safeOrigin(s:unknown):s is string{
  if(!line(s,256)||!/^https?:\/\/[^\s\\/?#@]+$/i.test(s))return false;
  try{const u=new URL(s);return !!u.hostname&&!u.username&&!u.password&&u.pathname==="/"&&!u.search&&!u.hash&&(u.protocol==="https:"||u.protocol==="http:");}catch{return false;}
}
function connection(v:NativePersonalChatWithMemoryPreview){
  return line(v.provider_id,256)&&line(v.model,256)&&!!v.protocol&&protocols.has(v.protocol)&&safeOrigin(v.endpoint_origin)&&!!v.endpoint_digest&&digest.test(v.endpoint_digest);
}
function budgets(v:NativePersonalChatWithMemoryPreview){return v.max_requests===1&&integer(v.max_input_tokens,1,24000)&&integer(v.max_prompt_tokens,1,v.max_input_tokens!)&&integer(v.max_output_tokens,1,4000)&&integer(v.max_wall_seconds,1,180);}
function time(s:unknown){
  if(typeof s!=="string")return;
  const m=/^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?Z$/.exec(s);if(!m)return;
  const ms=Date.parse(m[1]+"Z"),fraction=Number((m[2]??"").padEnd(9,"0"));
  if(!Number.isFinite(ms)||new Date(ms).toISOString().slice(0,19)!==m[1]||m[1].startsWith("0000")||m[1]==="0001-01-01T00:00:00"&&fraction===0)return;
  return {ms,fraction};
}
function validWindow(a:unknown,b:unknown){
  const start=time(a),end=time(b);return !!start&&!!end&&start.ms+Math.floor(start.fraction/1000000)<=Date.now()&&end.ms+Math.floor(end.fraction/1000000)>Date.now()&&end.ms-start.ms===300000&&end.fraction===start.fraction;
}
function matchPlan(v:NativePersonalChatWithMemoryPreview,q:NativePersonalChatWithMemoryRequest,row:PersonalMemoryListItem,detail?:NativePersonalChatSelectedMemory){
  if(!v||v.role!==q.role||v.question!==q.question||v.memory_id!==q.memory_id||v.base_digest!==q.base_digest||v.credential_status!=="not_checked"||typeof v.max_cost_usd!=="number"||!Number.isFinite(v.max_cost_usd)||v.max_cost_usd<0||!eligible(row))return false;
  if(v.status==="blocked")return has(reasons,v.reason)&&v.chat_id===undefined&&v.run_id===undefined&&v.review_digest===undefined&&v.created_at===undefined&&v.valid_until===undefined&&v.memory===undefined&&v.memory_digest===undefined&&v.memory_text===undefined;
  return v.status==="reviewable"&&!v.reason&&!!v.chat_id&&chatID.test(v.chat_id)&&!!v.run_id&&runID.test(v.run_id)&&connection(v)&&
    (v.admission_mode==="required"||v.admission_mode==="optional")&&v.admission_state==="admitted"&&budgets(v)&&validWindow(v.created_at,v.valid_until)&&
    !!v.review_digest&&digest.test(v.review_digest)&&!!v.memory_digest&&digest.test(v.memory_digest)&&new Set([v.review_digest,v.memory_digest,q.base_digest,v.endpoint_digest]).size===4&&
    !!v.memory&&matchRecord(v.memory,row)&&(!detail||sameRecord(v.memory,detail))&&at(v.created_at)>=at(v.memory.created_at)&&at(v.created_at)<at(v.memory.expires_at)&&matchContext(v.memory_text,v.memory);
}
function validView(v:NativePersonalChatView,id:string,p?:NativePersonalChatWithMemoryPreview){
  if(!v||v.chat_id!==id||!chatID.test(id))return false;
  if(v.status==="not_found")return Object.keys(v).every(k=>k==="chat_id"||k==="status");
  if(v.status==="running"||v.status==="stopping")return !!v.review_digest&&digest.test(v.review_digest)&&(!p||v.review_digest===p.review_digest)&&Object.keys(v).every(k=>["chat_id","status","review_digest"].includes(k));
  if(v.status==="unconfirmed"&&Object.keys(v).every(k=>["chat_id","status"].includes(k)))return true;
  if(!v.memory_id||!itemID.test(v.memory_id)||!v.memory_digest||!digest.test(v.memory_digest)||!has(roles,v.role)||!v.run_id||!runID.test(v.run_id)||!v.review_digest||!digest.test(v.review_digest)||
    !line(v.provider_id,256)||!line(v.model,256)||!v.protocol||!protocols.has(v.protocol)||p&&(v.role!==p.role||v.run_id!==p.run_id||v.review_digest!==p.review_digest||v.memory_id!==p.memory_id||v.memory_digest!==p.memory_digest||v.provider_id!==p.provider_id||v.model!==p.model||v.protocol!==p.protocol))return false;
  if(v.status==="unconfirmed")return v.answer===undefined&&v.usage===undefined&&v.verification===undefined&&(v.question===undefined||safeText(v.question,8192)&&(!p||v.question===p.question));
  return v.status==="completed"&&safeText(v.question,8192)&&safeText(v.answer,131072)&&(v.verification==="synthetic"||v.verification==="physical")&&
    !!v.usage&&integer(v.usage.prompt_tokens,1,24000)&&integer(v.usage.completion_tokens,1,4000)&&integer(v.usage.total_tokens,1,28000)&&v.usage.total_tokens===v.usage.prompt_tokens+v.usage.completion_tokens&&
    (!p||v.question===p.question&&v.usage.prompt_tokens<=p.max_prompt_tokens!&&v.usage.completion_tokens<=p.max_output_tokens!);
}
function Memory({v}:{v:NativePersonalChatSelectedMemory}){
  return <dl><dt>所选记忆编号 / 类型</dt><dd>{v.id} · {memoryKinds[v.kind]}</dd><dt>完整已确认记忆</dt><dd style={{whiteSpace:"pre-wrap"}}>{v.text}</dd><dt>原出处</dt><dd>{v.source||"未填写出处"}</dd><dt>创建 / 绝对到期时间</dt><dd>{v.created_at} · {v.expires_at}</dd></dl>;
}
export default function NativePersonalChatWithMemoryPanel(p:Props){return <MemoryScope key={p.role} {...p}/>;}
function MemoryScope({role,question,disabled,onBusyChange,onActiveChange}:Props){
  const op=usePanelOperation(),alive=useRef(true),active=useRef(false),stopBusy=useRef(false),activeID=useRef(""),latestQuestion=useRef(question);latestQuestion.current=question;
  const [list,setList]=useState<PersonalMemoryList>(),[selected,setSelected]=useState(""),[detail,setDetail]=useState<NativePersonalChatSelectedMemory>(),[plan,setPlan]=useState<NativePersonalChatWithMemoryPreview>(),
    [memoryConsent,setMemoryConsent]=useState(false),[modelConsent,setModelConsent]=useState(false),[sent,setSent]=useState(false),[current,setCurrent]=useState<NativePersonalChatWithMemoryPreview>(),[live,setLive]=useState<NativePersonalChatView>(),[result,setResult]=useState<NativePersonalChatView>(),
    [error,setError]=useState(""),[stopMessage,setStopMessage]=useState(""),[sending,setSending]=useState(false),[stopping,setStopping]=useState(false),[requested,setRequested]=useState(false),[manualID,setManualID]=useState(""),[clock,setClock]=useState(0);
  useEffect(()=>{alive.current=true;return()=>{alive.current=false;};},[]);
  useEffect(()=>{setPlan(undefined);setMemoryConsent(false);setModelConsent(false);setSent(false);setError("");},[question]);
  const row=list?.items.find(r=>r.id===selected),recordExpiry=at(row?.expires_at),planExpiry=at(plan?.valid_until),deadline=Math.min(...[recordExpiry,planExpiry].filter(t=>t>Date.now()));
  useEffect(()=>{if(Number.isFinite(deadline)){const t=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,deadline-Date.now()+1)));return()=>clearTimeout(t);}},[deadline,clock]);
  useEffect(()=>{
    if(row&&!eligible(row)){setSelected("");setDetail(undefined);setPlan(undefined);setMemoryConsent(false);setModelConsent(false);setError("所选原记忆已失效，请重新读取当前角色记忆。");}
    else if(plan?.status==="reviewable"&&planExpiry<=Date.now()){setPlan(undefined);setMemoryConsent(false);setModelConsent(false);setError("原发送计划已到期，请重新核对。");}
  },[clock,recordExpiry,planExpiry,row,plan]);
  const busy=op.busy||sending||stopping,locked=disabled||busy||!!live;
  function reset(){setPlan(undefined);setMemoryConsent(false);setModelConsent(false);setError("");}
  async function read(){
    if(locked)return;const t=op.start();if(t===undefined)return;reset();setList(undefined);setSelected("");setDetail(undefined);onBusyChange(true);
    try{
      const v=await desktop.readPersonalMemoryListNative(role);if(!op.current(t))return;if(!validList(v,role))throw new Error();setList(v);
    }catch{if(op.current(t))setError("同角色本机记忆无法核对；不能当作空记忆。");}
    finally{op.finish(t);onBusyChange(false);}
  }
  async function readDetail(){
    if(locked||!list||!row||!eligible(row))return;const t=op.start();if(t===undefined)return;reset();setDetail(undefined);onBusyChange(true);
    try{
      const v=await desktop.readPersonalMemoryDetailNative({role,base_digest:list.base_digest,id:row.id});if(!op.current(t))return;
      const d=v?.role===role&&v.base_digest===list.base_digest?detailRecord(v.record,row):undefined;if(!d)throw new Error();setDetail(d);
    }catch{if(op.current(t)){setList(undefined);setSelected("");setError("所选原记忆或版本无法核对，请重新读取该角色列表。");}}
    finally{op.finish(t);onBusyChange(false);}
  }
  function request():NativePersonalChatWithMemoryRequest|undefined{
    return list&&row&&eligible(row)&&safeText(question,8192)?{role,question,memory_id:row.id,base_digest:list.base_digest}:undefined;
  }
  async function preview(){
    const q=request(),r=row,d=detail;if(locked||sent||!q||!r)return;const t=op.start();if(t===undefined)return;reset();onBusyChange(true);
    try{
      const v=await desktop.previewPersonalChatWithMemoryNative(q);if(!op.current(t)||latestQuestion.current!==q.question)return;
      if(!matchPlan(v,q,r,d))throw new Error();setPlan(v);
    }catch{if(op.current(t)&&latestQuestion.current===q.question){setList(undefined);setSelected("");setDetail(undefined);setError("带记忆的发送计划无法核对，请重新读取原记忆，不会发送。");}}
    finally{op.finish(t);onBusyChange(false);}
  }
  async function send(){
    const p=plan,q=request(),r=row,d=detail;if(locked||sent||active.current||!p||p.status!=="reviewable"||!q||!r||!memoryConsent||!modelConsent||!matchPlan(p,q,r,d))return;
    const t=op.start();if(t===undefined)return;
    active.current=true;setSent(true);reset();setList(undefined);setSelected("");setDetail(undefined);setCurrent(p);setManualID(p.chat_id!);activeID.current=p.chat_id!;setResult(undefined);setStopMessage("");setRequested(false);setSending(true);onActiveChange(true);
    let terminal=false;
    try{
      const v=await desktop.confirmPersonalChatWithMemoryNative({...q,chat_id:p.chat_id!,run_id:p.run_id!,created_at:p.created_at!,valid_until:p.valid_until!,review_digest:p.review_digest!,memory_digest:p.memory_digest!,allow_model_send:true,allow_memory_send:true});
      if(!op.current(t))return;
      if(!validView(v,p.chat_id!,p)||(v.status!=="completed"&&v.status!=="unconfirmed")||v.memory_id!==p.memory_id||v.memory_digest!==p.memory_digest)throw new Error();
      terminal=true;setResult(v);if(v.status==="unconfirmed")setError("带记忆的对话结果尚未确认，可能已经发送。请只读核对原编号。");
    }catch{if(op.current(t))setError("带记忆的对话结果无法核对，不能判断是否已发送或完成。只可按原编号核对，不会重试。");}
    finally{
      active.current=false;if(alive.current){setSending(false);if(!terminal)setLive({chat_id:p.chat_id!,review_digest:p.review_digest!,status:"unconfirmed"});}
      op.finish(t);if(terminal)onActiveChange(false);
    }
  }
  async function cold(){
    if(disabled||!chatID.test(manualID)||live&&manualID!==live.chat_id)return;const t=op.start();if(t===undefined)return;const original=manualID;activeID.current=original;reset();setResult(undefined);setStopMessage("");setRequested(false);onBusyChange(true);
    const bound=current?.chat_id===original?current:undefined;if(!bound)setCurrent(undefined);
    try{
      const v=await desktop.readPersonalChatStatusNative(original);if(!op.current(t))return;
      if(!validView(v,original,bound)||live&&v.review_digest!==undefined&&v.review_digest!==live.review_digest||live?.status==="stopping"&&v.status==="running")throw new Error();
      if(v.status==="running"||v.status==="stopping"){if(!live)onActiveChange(true);setLive(v);}
      else if(live){setLive(undefined);onActiveChange(false);}
      setResult(v);
    }catch{if(op.current(t))setError("无法核对这个原对话编号，不代表未发送或已经结束。");}
    finally{op.finish(t);onBusyChange(false);}
  }
  const stopTarget=sending&&current?{chat_id:current.chat_id!,review_digest:current.review_digest!}:
    (live?.status==="running"||live?.status==="unconfirmed")&&live.review_digest?{chat_id:live.chat_id,review_digest:live.review_digest}:undefined;
  async function stop(){
    const target=stopTarget;if(disabled||!target||stopBusy.current||requested)return;stopBusy.current=true;setStopping(true);setStopMessage("");
    try{
      const v=await desktop.requestPersonalChatStopNative(target);if(!alive.current||activeID.current!==target.chat_id)return;
      if(!v||v.chat_id!==target.chat_id||v.review_digest!==target.review_digest||v.status!=="stopping")throw new Error();
      setRequested(true);if(live?.chat_id===target.chat_id)setLive({...live,status:"stopping"});setStopMessage("已核对本次停止请求；仅可信终态确认结束。");
    }catch{if(alive.current&&activeID.current===target.chat_id)setStopMessage("停止结果尚未确认，不会自动重试。");}
    finally{stopBusy.current=false;if(alive.current)setStopping(false);}
  }
  const rows=list?.items.filter(eligible)??[];
  return <section className="ah-signal-evidence" aria-label="本次明确使用的本机记忆" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h4>本次明确使用的本机记忆</h4><p>固定当前{roles[role]}及上方本次问题。只选一条有效偏好、意愿或约束，作为这次模型请求的背景，不扩大权限。不带入其他记忆、日程、历史或项目。</p>
    <button type="button" disabled={locked} onClick={()=>void read()}>读取该角色本机记忆</button>
    {list&&<><label className="ah-signal-field">选择一条有效记忆<select disabled={locked} value={selected} onChange={e=>{if(locked)return;reset();setDetail(undefined);setSelected(e.target.value);}}><option value="">请明确选择一条记忆</option>{rows.map(r=><option key={r.id} value={r.id}>{memoryKinds[r.kind as keyof typeof memoryKinds]} · {r.text_preview} · {r.id}</option>)}</select></label>{!rows.length&&<p>该角色当前没有可选的有效记忆。</p>}</>}
    {row&&eligible(row)&&<><p>原记忆编号 {row.id} · 原到期 {row.expires_at}</p><button type="button" disabled={locked} onClick={()=>void readDetail()}>查看所选记忆原文</button>{detail&&<Memory v={detail}/>}
      <button type="button" disabled={locked||sent||!request()} onClick={()=>void preview()}>预览带记忆的发送计划</button></>}
    {sent&&!locked&&<p>这次确认已消费，不重发原计划。新的独立问题需重新明确选择、核对及授权。</p>}
    {plan&&<div className="ah-signal-confirm"><h4>本次带记忆的发送计划</h4>
      {connection(plan)&&<p>供应商 {plan.provider_id} · 模型 {plan.model} · 协议 {plan.protocol} · 目标 {plan.endpoint_origin}</p>}{has(admissions,plan.admission_state)&&<p>本机在档准入：{admissions[plan.admission_state]}</p>}
      <p>本机静态核对，未检查实际凭据或发送请求，不代表连接可用。</p>
      {budgets(plan)&&<p>最多一次模型请求；输入上限 {plan.max_input_tokens} Token，提示预算 {plan.max_prompt_tokens} Token，输出上限 {plan.max_output_tokens} Token，时限 {plan.max_wall_seconds} 秒；费用上限 {plan.max_cost_usd===0?"未设置美元上限（不代表免费）":plan.max_cost_usd+" USD"}。</p>}
      {plan.status==="blocked"?<p role="alert">当前不能发送：{reasons[plan.reason!]}。</p>:<>
        <Memory v={plan.memory!}/><p>确认窗口 {plan.valid_until}；原记忆绝对到期 {plan.memory!.expires_at}。二者以较早时间为限。</p>
        <p>原对话编号：{plan.chat_id} · 运行编号：{plan.run_id}</p><h4>本次实际记忆上下文</h4><p style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{plan.memory_text}</p>
        <h4>本次实际问题</h4><p style={{whiteSpace:"pre-wrap"}}>{plan.question}</p><p>仅向上述供应商发送这一条明确记忆、本次问题和固定角色提示。记忆可能留在此次对话或回答中；今后撤回记忆不会撤销已经发送的信息。</p>
        <label className="ah-signal-field" style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" style={{width:"auto",flexShrink:0,marginTop:3}} disabled={locked||Math.min(recordExpiry,planExpiry)<=Date.now()} checked={memoryConsent} onChange={e=>setMemoryConsent(e.target.checked)}/>我同意仅发送上述一条本机记忆</label>
        <label className="ah-signal-field" style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" style={{width:"auto",flexShrink:0,marginTop:3}} disabled={locked||Math.min(recordExpiry,planExpiry)<=Date.now()} checked={modelConsent} onChange={e=>setModelConsent(e.target.checked)}/>我同意本次向上述模型发送问题</label>
        <button type="button" disabled={locked||!memoryConsent||!modelConsent||Math.min(recordExpiry,planExpiry)<=Date.now()} onClick={()=>void send()}>确认发送一次带记忆的对话</button>
      </>}
    </div>}
    {sending&&current&&<p role="status">正在等待原对话 {current.chat_id} · 原运行 {current.run_id} 结算，不自动再次发送。</p>}
    {live&&<p>原前台调用是否结束需核对：原对话 {live.chat_id}{current?.run_id?" · 原运行 "+current.run_id:""}。请只按这个原编号核对或明确停止，终态前不能离开。</p>}
    {stopTarget&&<button type="button" disabled={stopping||requested} onClick={()=>void stop()}>请求停止带记忆的原对话</button>}{stopMessage&&<p role="status">{stopMessage}</p>}{error&&<p role="alert">{error}</p>}
    {result&&<div className="ah-signal-confirm"><h4>{result.status==="completed"?"带记忆的对话已结算":result.status==="unconfirmed"?"带记忆的原对话结果尚未核对":result.status==="not_found"?"本次未找到原对话":result.status==="running"?"当前宿主有前台调用":"当前宿主正在请求停止"}</h4>
      <p>原对话：{result.chat_id}{result.run_id?" · 原运行 "+result.run_id:""}</p>{result.memory_id&&<p>该次明确选择的记忆编号：{result.memory_id}</p>}
      {result.status==="completed"?<><p>{result.verification==="synthetic"?"合成替身核验，不是真实模型回答":"实际模型返回，不保证事实正确或记忆提升效果"}</p><h4>原问题</h4><p style={{whiteSpace:"pre-wrap"}}>{result.question}</p><h4>本次回答</h4><p style={{whiteSpace:"pre-wrap"}}>{result.answer}</p><p>实际在档 Token：输入 {result.usage!.prompt_tokens} · 输出 {result.usage!.completion_tokens} · 合计 {result.usage!.total_tokens}。</p></>:<p>尚未核对不代表未发送；不能推断回答、用量或费用。</p>}
    </div>}
    <label className="ah-signal-field">带记忆的原对话编号（只读核对）<input value={manualID} disabled={locked} onChange={e=>{if(locked)return;setManualID(e.target.value);activeID.current=e.target.value;setResult(undefined);setStopMessage("");}}/></label>
    <button type="button" disabled={disabled||busy||!chatID.test(manualID)||!!live&&manualID!==live.chat_id} onClick={()=>void cold()}>只读核对带记忆的原对话</button>
  </section>;
}
