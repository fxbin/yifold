import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeTodoReminderView,NativeTodoReminderBackgroundWaitRequest,NativeTodoReminderBackgroundWaitPreview,NativeTodoReminderBackgroundWaitReceipt,NativeTodoReminderBackgroundWaitStatusRequest,NativeTodoReminderBackgroundWaitView,NativeTodoReminderBackgroundWaitHistory,NativeTodoReminderBackgroundWaitHistoryItem} from "../desktop/types";
import {digest,itemID,mandateID,usePanelOperation} from "./nativeCaptureFields";
import {exactHistoryKeys,historyEnvelope,historyOrder,ReminderHistoryCoverage} from "./NativeTodoReminderWaitPanel";

type Time=(v:unknown)=>bigint|undefined;
type Props={snapshot?:NativeTodoReminderView;sourceMandateID?:string;disabled?:boolean;onBusyChange:(busy:boolean)=>void;canStart?:()=>boolean;onClaimObserved?:(original:NativeTodoReminderBackgroundWaitStatusRequest)=>void;parseTime:Time;validReminder:(v:NativeTodoReminderView,id:string)=>boolean};
type Attempt={original:NativeTodoReminderBackgroundWaitStatusRequest;preview?:NativeTodoReminderBackgroundWaitPreview;launchedAt?:string;until?:string};
const waitID=/^wait_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const minute=60000000000n,ns=1000000n,now=()=>BigInt(Date.now())*ns;
const min=(a:bigint,b:bigint)=>a<b?a:b;
const matches=(v:unknown,p:RegExp):v is string=>typeof v==="string"&&p.exec(v)?.[0]===v;
const sha=(v:unknown):v is string=>matches(v,digest)&&v!=="sha256:"+"0".repeat(64);
const num=(v:unknown,a:number,b:number):v is number=>typeof v==="number"&&Number.isSafeInteger(v)&&v>=a&&v<=b;
const rev=(v:unknown)=>num(v,1,Number.MAX_SAFE_INTEGER-2);
const exact=(v:object,fields:string[])=>!!v&&exactHistoryKeys(v,fields);
function utc(at:Time,v:unknown){
  if(!matches(v,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,8}[1-9])?Z$/))return;
  const value=at(v);return value===-62135596800000000000n?undefined:value;
}
const same=(at:Time,a:unknown,b:unknown)=>utc(at,a)!==undefined&&utc(at,a)===utc(at,b);
const key=(mandate:string,revision:number)=>mandate+":"+revision;
const attempts=new Map<string,Attempt>(),maxAttempts=1024;
export function hasNativeTodoReminderBackgroundWaitAttempt(mandate:string,revision:number|undefined){
  return revision!==undefined&&attempts.has(key(mandate,revision));
}
function sameOriginal(a:NativeTodoReminderBackgroundWaitStatusRequest,b:NativeTodoReminderBackgroundWaitStatusRequest){
  return a.mandate_id===b.mandate_id&&a.revision===b.revision&&a.wait_id===b.wait_id;
}
function originalOf(p:NativeTodoReminderBackgroundWaitPreview):NativeTodoReminderBackgroundWaitStatusRequest{return {mandate_id:p.mandate_id,revision:p.revision,wait_id:p.wait_id};}
function ids(m:string,record:unknown,reminder:unknown){
  return matches(record,itemID)&&m==="mandate_"+record.slice(5)&&matches(reminder,itemID)&&reminder!==record;
}
function watchable(v:NativeTodoReminderView|undefined,at:Time){
  if(!v||v.status!=="checked"||v.state!=="armed"||!["waiting","due"].includes(v.phase??"")||!matches(v.mandate_id,mandateID)||!rev(v.revision)||!ids(v.mandate_id,v.record_id,v.reminder_id))return false;
  const t=utc(at,v.until),d=utc(at,v.due_at),u=utc(at,v.updated_at);
  return t!==undefined&&d!==undefined&&u!==undefined&&now()>=u&&t>now()&&min(now()+1440n*minute,t)>d+1n;
}
function planOK(p:NativeTodoReminderBackgroundWaitPreview,q:NativeTodoReminderBackgroundWaitRequest,s:NativeTodoReminderView,at:Time){
  if(!p||!exact(p,["mandate_id","revision","duration_minutes","mode","status","wait_id","record_id","reminder_id","review_digest","due_at","mandate_until","created_at","until","valid_until"])||
    p.mode!=="background"||p.status!=="reviewable"||p.mandate_id!==q.mandate_id||p.revision!==q.revision||p.duration_minutes!==q.duration_minutes||
    !matches(p.wait_id,waitID)||!sha(p.review_digest)||p.record_id!==s.record_id||p.reminder_id!==s.reminder_id||!same(at,p.due_at,s.due_at)||!same(at,p.mandate_until,s.until))return false;
  const c=utc(at,p.created_at),u=utc(at,p.until),v=utc(at,p.valid_until),d=utc(at,p.due_at),mu=utc(at,p.mandate_until);
  return c!==undefined&&u!==undefined&&v!==undefined&&d!==undefined&&mu!==undefined&&c>=utc(at,s.updated_at)!&&c<=now()+ns-1n&&v>now()&&u>now()&&u===min(c+BigInt(q.duration_minutes)*minute,mu)&&u>d+1n&&u>c&&v===min(c+5n*minute,u);
}
function receiptOK(v:NativeTodoReminderBackgroundWaitReceipt,p:NativeTodoReminderBackgroundWaitPreview){
  return !!v&&exact(v,["mandate_id","revision","wait_id","mode","review_digest","status"])&&sameOriginal(v,originalOf(p))&&v.mode==="background"&&v.review_digest===p.review_digest&&["launch_requested","unconfirmed"].includes(v.status);
}
const reasonLabels={created:"原本机提醒已创建（历史结算）",invalidated:"原待办失效",stopped:"原等候终止",elapsed:"原窗口期限届满",mandate_changed:"原提醒授权变化",todo_changed:"原待办变化",clock_regressed:"本机时钟异常"} as const;
const statuses={launch_reserved:"原后台启动已领取",child_claimed:"原子进程启动领取已核对",wait_claimed:"原本机等待领取已核对",ended:"原后台等待已结束",not_found:"本次未找到这个原等候编号",unconfirmed:"原后台结果尚未确认"} as const;
const own=(v:object,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(v,k);
function matchesKnown(a:Attempt|undefined,row:NativeTodoReminderBackgroundWaitHistoryItem,at:Time){
  if(!a)return true;
  const p=a.preview,launched=utc(at,row.launched_at);
  return a.original.wait_id===row.wait_id&&(!a.launchedAt||same(at,a.launchedAt,row.launched_at))&&(!a.until||same(at,a.until,row.until))&&
    (!p||same(at,p.until,row.until)&&launched!==undefined&&launched>=utc(at,p.created_at)!&&launched<utc(at,p.valid_until)!);
}
function validHistory(v:NativeTodoReminderBackgroundWaitHistory,scope:string,at:Time){
  if(!v||v.mandate_id!==scope||!matches(scope,mandateID)||!historyEnvelope(v,["mandate_id","coverage","items","gaps"]))return false;
  const revisions=new Set<number>();
  return v.items.every(r=>{
    if(!r||!exact(r,["revision","wait_id","launched_at","until","status"])||r.status!=="launch_reserved"||!rev(r.revision)||!matches(r.wait_id,waitID)||revisions.has(r.revision))return false;
    revisions.add(r.revision);
    const a=utc(at,r.launched_at),b=utc(at,r.until);
    return a!==undefined&&b!==undefined&&b>a&&b-a<=1440n*minute&&matchesKnown(attempts.get(key(scope,r.revision)),r,at);
  })&&historyOrder(v.items,r=>r.wait_id,r=>utc(at,r.launched_at));
}
function validView(v:NativeTodoReminderBackgroundWaitView,q:NativeTodoReminderBackgroundWaitStatusRequest,at:Time,validReminder:Props["validReminder"],a?:Attempt){
  if(!v||!sameOriginal(v,q)||!own(statuses,v.status))return false;
  const common=["mandate_id","revision","wait_id","status"];
  if(v.status==="not_found"||v.status==="unconfirmed")return exact(v,common);
  if(v.mode!=="background"||!sha(v.review_digest)||!ids(v.mandate_id,v.record_id,v.reminder_id))return false;
  const due=utc(at,v.due_at),until=utc(at,v.until),launch=utc(at,v.launched_at);
  if(due===undefined||until===undefined||launch===undefined||launch>=until||due+1n>=until||until-launch>1440n*minute)return false;
  const p=a?.preview;
  if(a&&(!sameOriginal(a.original,q)||a.launchedAt&&!same(at,a.launchedAt,v.launched_at)||a.until&&!same(at,a.until,v.until)))return false;
  if(p&&(v.review_digest!==p.review_digest||v.record_id!==p.record_id||v.reminder_id!==p.reminder_id||!same(at,v.due_at,p.due_at)||!same(at,v.until,p.until)||launch<utc(at,p.created_at)!||launch>=utc(at,p.valid_until)!))return false;
  const fields=[...common,"mode","review_digest","record_id","reminder_id","due_at","until","launched_at"];
  if(v.status==="launch_reserved"||v.status==="child_claimed")return exact(v,fields);
  const start=utc(at,v.started_at);
  if(start===undefined||start<launch||start>=until)return false;
  fields.push("started_at");
  if(v.status==="wait_claimed")return exact(v,fields);
  if(v.status!=="ended"||typeof v.check_attempted!=="boolean"||!own(reasonLabels,v.reason))return false;
  const end=utc(at,v.ended_at);
  if(end===undefined||v.reason!=="clock_regressed"&&end<start||end<until&&v.reason==="elapsed")return false;
  fields.push("ended_at","reason","check_attempted");
  if(v.reason==="created"||v.reason==="invalidated"){
    const r=v.result;if(!v.check_attempted||!r||!validReminder(r,v.mandate_id)||r.status!=="checked"||r.state!==v.reason||r.phase!==v.reason||
      r.revision!==v.revision+(v.reason==="created"?2:1)||r.record_id!==v.record_id||r.reminder_id!==v.reminder_id||!same(at,r.due_at,v.due_at)||p&&!same(at,r.until,p.mandate_until))return false;
    const updated=utc(at,r.updated_at),created=utc(at,r.reminder_created_at);
    return updated!==undefined&&updated>=start&&updated>due&&updated<=end&&(v.reason==="created"?created!==undefined&&created>=start&&created>due&&created<until:updated<until)&&exact(v,[...fields,"result"]);
  }
  return !v.check_attempted&&exact(v,fields);
}
function BackgroundResult({v}:{v:NativeTodoReminderBackgroundWaitView}){
  return <div className="ah-signal-confirm"><h4>{statuses[v.status]}</h4><p>原授权 {v.mandate_id} · 修订 {v.revision}<br/>原后台等候编号：{v.wait_id}</p>
    {"launched_at" in v&&v.launched_at&&<><p>原启动领取：{v.launched_at}；原窗口截止：{v.until}。<br/>原待办：{v.record_id} · 原截止：{v.due_at}<br/>原提醒编号：{v.reminder_id}</p></>}
    {"started_at" in v&&v.started_at&&<p>原等待领取时间：{v.started_at}</p>}
    {v.status==="ended"?<><p>实际结束时间：{v.ended_at}；终结原因：{reasonLabels[v.reason as keyof typeof reasonLabels]}。{v.check_attempted?"原检查已有结算证据。":"原检查未发起。"}</p>{v.result&&<p>原提醒修订 {v.result.revision}；{v.result.state==="created"?"历史已创建，当前原提醒观察："+(v.result.reminder_observation==="found"?"存在":v.result.reminder_observation==="not_found"?"未找到":"尚未确认"):"原待办失效"}。不会再次创建。</p>}</>:<p>这不是进程仍活跃、已经逾期检查或提醒已写入的证明。不得据此重启原窗口。</p>}
    <p>只读核对原回执；不自动恢复、重派或续期。</p>
  </div>;
}

export default function NativeTodoReminderBackgroundWaitPanel({snapshot,sourceMandateID,disabled=false,onBusyChange,canStart,onClaimObserved,parseTime:at,validReminder}:Props){
  const op=usePanelOperation(),scope=matches(sourceMandateID,mandateID)?sourceMandateID:"",scopeRef=useRef(scope);scopeRef.current=scope;
  const sessionScope=snapshot?key(snapshot.mandate_id,snapshot.revision??0):"",snapshotScopeRef=useRef(sessionScope);snapshotScopeRef.current=sessionScope;
  const [duration,setDuration]=useState("60"),[preview,setPreview]=useState<NativeTodoReminderBackgroundWaitPreview>(),[consent,setConsent]=useState(false),[clock,setClock]=useState(0);
  const [revision,setRevision]=useState(""),[wait,setWait]=useState(""),[history,setHistory]=useState<NativeTodoReminderBackgroundWaitHistory>(),[result,setResult]=useState<NativeTodoReminderBackgroundWaitView>(),[receipt,setReceipt]=useState<NativeTodoReminderBackgroundWaitReceipt>(),[error,setError]=useState(""),[message,setMessage]=useState("");
  const [claimed,setClaimed]=useState(0),[attemptPage,setAttemptPage]=useState(0),selectedHistory=useRef<Attempt>();
  const capable=()=>desktop.nativePersonalTodoReminderBackgroundWaitAvailable?.()===true;
  const locked=disabled||op.busy;
  useLayoutEffect(()=>{setPreview(undefined);setConsent(false);setHistory(undefined);setResult(undefined);setReceipt(undefined);setError("");setMessage("");setRevision("");setWait("");setAttemptPage(0);selectedHistory.current=undefined;},[scope]);
  useLayoutEffect(()=>{setPreview(undefined);setConsent(false);if(snapshot){const ms=Date.parse(snapshot.due_at??"")-Date.now();setDuration(String(Math.max(1,Math.min(1440,Math.ceil(ms/60000)+1))));}},[sessionScope]);
  const expiry=Date.parse(preview?.valid_until??"");
  useEffect(()=>{if(expiry>Date.now()){const timer=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,expiry-Date.now()+1)));return()=>clearTimeout(timer);}},[expiry,clock]);
  function begin(){if(disabled||!capable()||canStart?.()===false)return;const t=op.start();if(t!==undefined)onBusyChange(true);return t;}
  function finish(t:number){if(op.current(t)){onBusyChange(false);op.finish(t);}}
  const current=(t:number,original:string)=>op.current(t)&&scopeRef.current===original;
  function clear(){setPreview(undefined);setConsent(false);setError("");setMessage("");}
  function remember(a:Attempt){
    const k=key(a.original.mandate_id,a.original.revision),old=attempts.get(k);
    if(old&&!sameOriginal(old.original,a.original))return false;
    if(!old&&attempts.size>=maxAttempts){onClaimObserved?.(a.original);return false;}
    attempts.set(k,{...old,...a});setClaimed(x=>x+1);onClaimObserved?.(a.original);return true;
  }
  function request():NativeTodoReminderBackgroundWaitRequest|undefined{
    if(!scope||disabled||!capable()||!snapshot||snapshot.mandate_id!==scope||!watchable(snapshot,at)||hasNativeTodoReminderBackgroundWaitAttempt(scope,snapshot.revision)||attempts.size>=maxAttempts||!matches(duration,/^[1-9]\d{0,3}$/)||!num(Number(duration),1,1440)||min(now()+BigInt(duration)*minute,utc(at,snapshot.until)!)<=utc(at,snapshot.due_at)!+1n)return;
    return {mandate_id:scope,revision:snapshot.revision!,duration_minutes:Number(duration)};
  }
  async function prepare(){
    const q=request(),s=snapshot,version=sessionScope;if(!q||!s)return;const t=begin();if(t===undefined)return;clear();setReceipt(undefined);setResult(undefined);
    try{const p=await desktop.previewPersonalTodoReminderBackgroundWaitNative(q);if(!current(t,q.mandate_id)||snapshotScopeRef.current!==version)return;
      if(!planOK(p,q,s,at)||[...attempts.values()].some(a=>a.original.wait_id===p.wait_id)||hasNativeTodoReminderBackgroundWaitAttempt(scope,q.revision))throw Error();
      setPreview(p);
    }catch{if(current(t,q.mandate_id))setError("无法核对本次精确后台等候窗口。未启动进程或检查。");}finally{finish(t);}
  }
  async function start(){
    const q=request(),p=preview,s=snapshot;if(!q||!p||!s||!consent||!planOK(p,q,s,at))return;const t=begin();if(t===undefined)return;
    const original=originalOf(p);if(!remember({original,preview:p,until:p.until})){finish(t);return;}
    setRevision(String(p.revision));setWait(p.wait_id);selectedHistory.current=undefined;clear();setReceipt(undefined);setResult(undefined);setMessage("原后台启动已尝试；未确认进程、检查或提醒结果，不会重派。");
    try{const v=await desktop.startPersonalTodoReminderBackgroundWaitNative({...q,mode:"background",wait_id:p.wait_id,created_at:p.created_at,until:p.until,valid_until:p.valid_until,review_digest:p.review_digest,allow_background_local_reminder:true});
      if(!current(t,original.mandate_id))return;if(!receiptOK(v,p))throw Error();setReceipt(v);setMessage(v.status==="launch_requested"?"已请求启动有限后台等候；不证明子进程仍活跃、检查或提醒已经完成。":"原后台启动结果尚未确认；只读核对原三个编号，不会重派。");
    }catch{if(current(t,original.mandate_id))setError("无法核对原后台启动结果；只读核对原编号与修订，不会重试。");}finally{finish(t);}
  }
  async function listHistory(){
    if(!scope)return;const t=begin();if(t===undefined)return;clear();setHistory(undefined);
    try{const v=await desktop.listPersonalTodoReminderBackgroundWaitHistoryNative(scope);if(!current(t,scope))return;
      if(!validHistory(v,scope,at))throw Error();
      for(const row of v.items)remember({original:{mandate_id:scope,revision:row.revision,wait_id:row.wait_id},launchedAt:row.launched_at,until:row.until});
      setHistory(v);
    }catch{if(current(t,scope))setError("原后台等候记录无法核对，仍可手工填写原修订和等候编号。");}finally{finish(t);}
  }
  function choose(i:number,w:string,row?:NativeTodoReminderBackgroundWaitHistoryItem){if(locked||canStart?.()===false)return;selectedHistory.current=row?{original:{mandate_id:scope,revision:i,wait_id:w},launchedAt:row.launched_at,until:row.until}:undefined;clear();setReceipt(undefined);setResult(undefined);setRevision(String(i));setWait(w);}
  function manual(k:"revision"|"wait",value:string){if(locked||canStart?.()===false)return;selectedHistory.current=undefined;clear();setReceipt(undefined);setResult(undefined);if(k==="revision")setRevision(value);else setWait(value);}
  function coldRequest():NativeTodoReminderBackgroundWaitStatusRequest|undefined{
    if(!scope||!matches(revision,/^[1-9]\d{0,15}$/)||!rev(Number(revision))||!matches(wait,waitID))return;
    const a=attempts.get(key(scope,Number(revision)));if(a&&a.original.wait_id!==wait)return;
    return {mandate_id:scope,revision:Number(revision),wait_id:wait};
  }
  async function cold(){
    const q=coldRequest();if(!q)return;const t=begin();if(t===undefined)return;clear();setResult(undefined);setReceipt(undefined);
    try{const selected=selectedHistory.current,a=attempts.get(key(q.mandate_id,q.revision))??(selected&&sameOriginal(selected.original,q)?selected:undefined),v=await desktop.readPersonalTodoReminderBackgroundWaitStatusNative(q);if(!current(t,q.mandate_id))return;
      if(!validView(v,q,at,validReminder,a))throw Error();
      if(v.status!=="unconfirmed"&&v.status!=="not_found")remember({original:q,launchedAt:v.launched_at,until:v.until});
      setResult(v);
    }catch{if(current(t,q.mandate_id))setError("原后台等待状态无法核对；不能判断为不存在、已停止或已结算。");}finally{finish(t);}
  }
  const originalAttempts=[...attempts.values()].filter(a=>a.original.mandate_id===scope).sort((a,b)=>b.original.revision-a.original.revision);
  const pageCount=Math.max(1,Math.ceil(originalAttempts.length/24)),page=Math.min(attemptPage,pageCount-1);
  const currentAttempt=snapshot&&hasNativeTodoReminderBackgroundWaitAttempt(scope,snapshot.revision);
  // Reading this generation ensures in-place authoritative ledger observations are reflected.
  void claimed;
  return <section className="ah-signal-evidence" aria-label="后台等候逾期提醒" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h4>后台等候逾期提醒（有限本机）</h4><p>可明确同意关闭 YiFold 窗口后仍在本机有限时间内等候原待办逾期，最多检查一次并创建一条本机提醒。不是系统通知、常驻服务或自动恢复；本机休眠/关机或子进程结束可能无法执行，不会重新启动。</p>
    <p>若不再需要，请手动核对上方原授权并使用暂停或撤回；这改变原授权，不保证停止某个进程，也不会撤销已创建提醒。</p>
    {snapshot&&watchable(snapshot,at)&&<><p>原授权 {snapshot.mandate_id} · 修订 {snapshot.revision}<br/>原待办截止 {snapshot.due_at}；原授权截止 {snapshot.until}</p>
      <label className="ah-signal-field">最长后台等待分钟数<input type="number" min={1} max={1440} value={duration} disabled={locked||!!currentAttempt} onChange={e=>{clear();setDuration(e.target.value);}}/></label>
      <p>1–1440 分钟（最多24小时），以预览绝对窗口为准，必须覆盖原待办严格逾期之后。</p><button type="button" disabled={locked||!request()} onClick={()=>void prepare()}>预览后台等候逾期</button></>}
    {currentAttempt&&<p>这条原授权当前修订已有后台领取或尝试；不重复启动前台或后台窗口。手动检查或暂停、撤回仍需另行明确核对原授权。</p>}
    {attempts.size>=maxAttempts&&<p>当前应用会话已达原尝试记录上限，不开始新后台确认；原编号仍可只读核对。</p>}
    {preview&&<div className="ah-signal-confirm"><h4>请核对有限后台等候窗口</h4><p>原后台等候编号 {preview.wait_id}<br/>原授权 {preview.mandate_id} · 修订 {preview.revision}<br/>原待办 {preview.record_id}<br/>原提醒 {preview.reminder_id}</p><p>原截止 {preview.due_at}；原授权截止 {preview.mandate_until}。本次绝对窗口 {preview.created_at} 至 {preview.until}，确认期限 {preview.valid_until}。</p><p>本次同意独立于前台等候；可在关闭窗口后继续有限等待，不安装系统服务、不自动续期或恢复。</p>
      <label style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" style={{width:"auto"}} checked={consent} disabled={locked} onChange={e=>setConsent(e.target.checked)}/>同意本次有限后台等候，关闭窗口后也可在原期限内最多创建一条本机提醒</label>
      <button type="button" disabled={locked||!consent||!snapshot||!request()||!planOK(preview,request()!,snapshot,at)} onClick={()=>void start()}>确认启动有限后台等候</button><button type="button" disabled={locked} onClick={clear}>取消本次后台等候预览</button></div>}
    {op.busy&&<p role="status">正在核对本机后台等候…</p>}{error&&<p role="alert">{error}</p>}{message&&<p role="status">{message}</p>}
    {receipt&&<p>原授权 {receipt.mandate_id} · 修订 {receipt.revision}<br/>原等候编号：{receipt.wait_id}</p>}
    {originalAttempts.length>0&&<details open={originalAttempts.length<=3}><summary>本应用会话原后台等候编号（{originalAttempts.length}）</summary><p>仅保留已尝试或核对的原编号，不代表活跃。选择仅填写，不会自动读取。</p>{originalAttempts.slice(page*24,(page+1)*24).map(a=><div key={a.original.wait_id}><p>修订 {a.original.revision} · {a.original.wait_id}</p><button type="button" aria-label={"选择本次会话原后台等候编号："+a.original.wait_id} disabled={locked} onClick={()=>choose(a.original.revision,a.original.wait_id)}>选择原修订与编号</button></div>)}{pageCount>1&&<><p>共 {originalAttempts.length} 条，当前第 {page+1} / {pageCount} 页。</p><button type="button" disabled={locked||page===0} onClick={()=>setAttemptPage(page-1)}>上一页原后台编号</button><button type="button" disabled={locked||page>=pageCount-1} onClick={()=>setAttemptPage(page+1)}>下一页原后台编号</button></>}</details>}
    <h4>此原授权的后台等候记录</h4><p>只显示有限领取记录，包括未确认子进程的原启动领取。需要明确选择原授权、读取列表，不能当作活跃或结算证明。</p>
    {scope?<p>当前选择原授权：{scope}</p>:<p>请先在上方手工选择或填写原提醒授权编号。</p>}
    <button type="button" disabled={locked||!scope} onClick={()=>void listHistory()}>{history?"重新读取此原授权的后台等候记录":"读取此原授权的后台等候记录"}</button>
    {history&&<><ReminderHistoryCoverage v={history}/>{history.items.map(r=><div className="ah-signal-evidence" key={r.wait_id}><p>原修订 {r.revision} · 原后台等候 {r.wait_id}<br/>原启动领取 {r.launched_at}；原截止 {r.until}</p><button type="button" aria-label={"选择原后台等候编号："+r.wait_id} disabled={locked} onClick={()=>choose(r.revision,r.wait_id,r)}>选择原修订与编号（仅填写）</button></div>)}</>}
    <label className="ah-signal-field">原后台等候修订<input inputMode="numeric" value={revision} disabled={locked} onChange={e=>manual("revision",e.target.value)}/></label>
    <label className="ah-signal-field">原后台等候编号（只读核对）<input value={wait} disabled={locked} onChange={e=>manual("wait",e.target.value)}/></label>
    <button type="button" disabled={locked||!coldRequest()} onClick={()=>void cold()}>只读核对原后台等候</button>
    {result&&<BackgroundResult v={result}/>}
  </section>;
}
