import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeTodoReminderView,NativeTodoReminderWaitRequest,NativeTodoReminderWaitPreview,NativeTodoReminderWaitView,NativeTodoReminderWaitHistory} from "../desktop/types";
import {digest,itemID,mandateID,usePanelOperation} from "./nativeCaptureFields";

type Props={snapshot?:NativeTodoReminderView;sourceMandateID?:string;disabled?:boolean;onActiveChange:(active:boolean)=>void;onBusyChange:(busy:boolean)=>void;onAttempt:(mandate:string,revision:number)=>void;onNoAttempt:(mandate:string,revision:number)=>void;parseTime:(v:unknown)=>bigint|undefined;validReminder:(v:NativeTodoReminderView,id:string)=>boolean;onApplied?:(source?:"wait")=>void};
const waitID=/^wait_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const min=(a:bigint,b:bigint)=>a<b?a:b;
const now=()=>BigInt(Date.now())*1000000n;
const minute=60000000000n;
const num=(v:unknown,a:number,b:number):v is number=>typeof v==="number"&&Number.isSafeInteger(v)&&v>=a&&v<=b;
const keys=(v:object,allowed:string[])=>Object.keys(v).every(k=>allowed.includes(k));
const labels={running:"前台正在等候",stopping:"停止请求处理中",ended:"前台等候已结束",unconfirmed:"前台等候结果未确认",not_found:"未找到原等候编号"};
const reasons={created:"已核对历史提醒创建",invalidated:"原待办失效",stopped:"用户取消前台等待",elapsed:"等待窗口已到",mandate_changed:"原提醒授权变化",todo_changed:"原待办变化",clock_regressed:"本机时钟异常"};
const known=(map:object,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(map,k);
const historyGaps={
  root_unavailable:"本机记录位置暂不可核对",
  root_limit:"本机记录所在范围超出扫描上限",
  candidate_limit:"候选超出本次扫描上限，旧记录未全部核对",
  candidate_unverified:"有候选原记录无法核对",
  changed:"读取期间原记录发生变化，请重新读取",
  output_limit:"本次最多展示24项，尚有已核对记录未展示",
} as const;
const historyCoverage={complete:"本次完整覆盖",partial:"部分覆盖，仍可能存在未展示记录",unavailable:"本机记录暂不可核对，不能当成没有记录"} as const;
type HistoryEnvelope<T>={coverage:keyof typeof historyCoverage;items:T[];gaps:string[]};
export function exactHistoryKeys(v:object,fields:string[]){return Object.keys(v).length===fields.length&&keys(v,fields);}
export function historyEnvelope<T>(v:HistoryEnvelope<T>,fields:string[]){
  if(!v||!exactHistoryKeys(v,fields)||!known(historyCoverage,v.coverage)||!Array.isArray(v.items)||v.items.length>24||!Array.isArray(v.gaps)||new Set(v.gaps).size!==v.gaps.length||!v.gaps.every(g=>known(historyGaps,g)))return false;
  return (v.coverage==="complete"?v.gaps.length===0:v.gaps.length>0)&&(v.coverage!=="unavailable"||v.items.length===0);
}
export function historyInstant(at:Props["parseTime"],value:unknown){
  if(typeof value!=="string"||!value.endsWith("Z"))return;
  const t=at(value);
  if(t===undefined||t===-62135596800000000000n)return;
  return t;
}
export function historyOrder<T>(items:T[],id:(v:T)=>string,time:(v:T)=>bigint|undefined){
  const seen=new Set<string>();let previous:{id:string;at:bigint}|undefined;
  return items.every(item=>{
    const k=id(item),t=time(item);
    if(t===undefined||seen.has(k)||previous&&(t>previous.at||t===previous.at&&k<previous.id))return false;
    seen.add(k);previous={id:k,at:t};return true;
  });
}
export function useReminderHistory<T,V extends HistoryEnvelope<T>>(disabled:boolean,scope:string,load:(scope:string)=>Promise<V>,valid:(v:V,scope:string)=>boolean){
  const generation=useRef(0),pending=useRef(false),latest=useRef({disabled,scope});latest.current={disabled,scope};
  const [state,setState]=useState<{scope:string,result?:V,error?:string}>(),[loading,setLoading]=useState(false);
  useEffect(()=>()=>{++generation.current;},[]);
  useEffect(()=>{++generation.current;pending.current=false;setLoading(false);setState(undefined);},[scope]);
  useEffect(()=>{if(disabled){++generation.current;pending.current=false;setLoading(false);}},[disabled]);
  async function read(){
    const original=latest.current.scope;if(latest.current.disabled||!original||pending.current)return;
    const t=++generation.current;pending.current=true;setLoading(true);setState(undefined);
    const current=()=>t===generation.current&&!latest.current.disabled&&latest.current.scope===original;
    try{const r=await load(original);if(!current())return;if(!valid(r,original))throw Error();setState({scope:original,result:r});}
    catch{if(current())setState({scope:original,error:"本机历史记录无法核对；仍可手工输入原编号。"});}
    finally{if(t===generation.current){pending.current=false;setLoading(false);}}
  }
  const result=state?.scope===scope?state.result:undefined,error=state?.scope===scope?state.error:undefined;
  function select(row:T,fn:()=>void){if(!latest.current.disabled&&latest.current.scope===scope&&!pending.current&&result?.items.includes(row))fn();}
  return {result,error,loading,read,select};
}
export function ReminderHistoryCoverage<T>({v}:{v:HistoryEnvelope<T>}){
  return <><p>{historyCoverage[v.coverage]}</p>{v.gaps.length>0&&<><strong>覆盖缺口</strong><ul>{v.gaps.map(g=><li key={g}>{historyGaps[g as keyof typeof historyGaps]}</li>)}</ul><p>不能据此断言其余没有记录。</p></>}{v.coverage==="complete"&&v.items.length===0&&<p>本次完整核对没有可展示的历史记录。</p>}</>;
}
function validWaitHistory(v:NativeTodoReminderWaitHistory,scope:string,at:Props["parseTime"]){
  if(!v||v.mandate_id!==scope||!mandateID.test(scope)||!historyEnvelope(v,["mandate_id","coverage","items","gaps"]))return false;
  return v.items.every(r=>{
    if(!r||!exactHistoryKeys(r,["wait_id","revision","started_at","until","status"])||r.status!=="claimed"||typeof r.wait_id!=="string"||!waitID.test(r.wait_id)||!num(r.revision,1,Number.MAX_SAFE_INTEGER))return false;
    const a=historyInstant(at,r.started_at),b=historyInstant(at,r.until);
    return a!==undefined&&b!==undefined&&b>a&&b-a<=1440n*minute;
  })&&historyOrder(v.items,r=>r.wait_id,r=>historyInstant(at,r.started_at));
}

type Time=Props["parseTime"];
const same=(at:Time,a:unknown,b:unknown)=>at(a)!==undefined&&at(a)===at(b);
function watchable(v:NativeTodoReminderView|undefined,at:Time){
  if(!v||v.status!=="checked"||v.state!=="armed"||!["waiting","due"].includes(v.phase??"")||!mandateID.test(v.mandate_id)||!num(v.revision,1,Number.MAX_SAFE_INTEGER-2)||
    !v.record_id||!itemID.test(v.record_id)||!v.reminder_id||!itemID.test(v.reminder_id)||v.record_id===v.reminder_id)return false;
  const t=at(v.until),d=at(v.due_at),u=at(v.updated_at);
  return t!==undefined&&d!==undefined&&u!==undefined&&now()>=u&&t>now()&&t>d+1n&&min(now()+1440n*minute,t)>d+1n;
}
function planOK(p:NativeTodoReminderWaitPreview,q:NativeTodoReminderWaitRequest,s:NativeTodoReminderView,at:Time){
  if(!p||p.status!=="reviewable"||!keys(p,["mandate_id","revision","duration_minutes","status","wait_id","record_id","reminder_id","review_digest","due_at","mandate_until","created_at","until","valid_until"])||
    p.mandate_id!==q.mandate_id||p.revision!==q.revision||p.duration_minutes!==q.duration_minutes||!waitID.test(p.wait_id)||!digest.test(p.review_digest)||
    p.record_id!==s.record_id||p.reminder_id!==s.reminder_id||!same(at,p.due_at,s.due_at)||!same(at,p.mandate_until,s.until))return false;
  const c=at(p.created_at),u=at(p.until),v=at(p.valid_until),due=at(p.due_at),mu=at(p.mandate_until);
  return c!==undefined&&u!==undefined&&v!==undefined&&due!==undefined&&mu!==undefined&&c>=at(s.updated_at)!&&c<=now()&&v>now()&&u>now()&&u===min(c+BigInt(q.duration_minutes)*minute,mu)&&u>due+1n&&u>c&&v===min(c+5n*minute,u);
}
function viewOK(v:NativeTodoReminderWaitView,id:string,at:Time,validReminder:Props["validReminder"],p?:NativeTodoReminderWaitPreview){
  if(!v||v.wait_id!==id||!waitID.test(id)||!known(labels,v.status))return false;
  if(v.status==="running"||v.status==="stopping")return !!v.review_digest&&digest.test(v.review_digest)&&(!p||v.review_digest===p.review_digest)&&keys(v,["wait_id","status","review_digest"]);
  if(v.status==="not_found"||v.status==="unconfirmed"&&v.mandate_id===undefined)return keys(v,["wait_id","status"]);
  if(v.status!=="ended"&&v.status!=="unconfirmed"||!keys(v,["wait_id","status","mandate_id","revision","record_id","reminder_id","review_digest","due_at","started_at","until","ended_at","reason","check_attempted","result"])||!v.mandate_id||!mandateID.test(v.mandate_id)||!num(v.revision,1,Number.MAX_SAFE_INTEGER-2)||
    !v.record_id||!itemID.test(v.record_id)||"mandate_"+v.record_id.slice(5)!==v.mandate_id||!v.reminder_id||!itemID.test(v.reminder_id)||v.reminder_id===v.record_id||!v.review_digest||!digest.test(v.review_digest))return false;
  const start=at(v.started_at),until=at(v.until),due=at(v.due_at);
  if(start===undefined||until===undefined||due===undefined||start>=until||due+1n>=until||until-start>1440n*minute||
    p&&(v.mandate_id!==p.mandate_id||v.revision!==p.revision||v.record_id!==p.record_id||v.reminder_id!==p.reminder_id||v.review_digest!==p.review_digest||!same(at,v.due_at,p.due_at)||!same(at,v.until,p.until)||start<at(p.created_at)!||start>=at(p.valid_until)!))return false;
  if(v.status==="unconfirmed")return v.reason===undefined&&v.ended_at===undefined&&v.check_attempted===undefined&&v.result===undefined;
  const end=at(v.ended_at);
  if(end===undefined||!known(reasons,v.reason)||end<start&&v.reason!=="clock_regressed"||typeof v.check_attempted!=="boolean")return false;
  if(v.reason==="created"||v.reason==="invalidated"){
    const r=v.result;if(!v.check_attempted||!r||!validReminder(r,v.mandate_id)||r.status!=="checked"||r.state!==v.reason||r.revision!==v.revision+(v.reason==="created"?2:1)||r.record_id!==v.record_id||r.reminder_id!==v.reminder_id||!same(at,r.due_at,v.due_at)||p&&!same(at,r.until,p.mandate_until))return false;
    const updated=at(r.updated_at),created=at(r.reminder_created_at);
    return updated!==undefined&&updated>=start&&updated>due&&updated<=end&&(v.reason==="created"?created!==undefined&&created>=start&&created>due&&created<until:updated<until);
  }
  return !v.check_attempted&&v.result===undefined&&(v.reason!=="elapsed"||end>=until);
}
function Result({v}:{v:NativeTodoReminderWaitView}){
  return <div className="ah-signal-evidence"><h4>{labels[v.status]}</h4><p>原前台等候编号：{v.wait_id}</p>
    {v.mandate_id&&<dl><dt>原授权 / 修订</dt><dd>{v.mandate_id} · {v.revision}</dd><dt>原待办 / 提醒编号</dt><dd>{v.record_id}<br/>{v.reminder_id}</dd><dt>原截止 / 等候期限</dt><dd>{v.due_at}<br/>{v.started_at} 至 {v.until}</dd>{v.ended_at&&<><dt>实际结束时间</dt><dd>{v.ended_at}</dd></>}{v.reason&&<><dt>终结原因</dt><dd>{reasons[v.reason]}</dd></>}</dl>}
    {v.status==="ended"&&<p>{v.check_attempted?"原检查已结算。":"本次没有发起逾期检查；如仍需等候，请重新手工核对原授权，再明确授权新窗口。"}</p>}
    {v.status==="unconfirmed"&&<p>不能判断检查是否已发起或提醒是否已写入。只读核对原编号，不会重派。</p>}
    {v.result&&<p>原提醒结算：{v.result.state==="created"?"历史已创建":"原待办失效"}，修订 {v.result.revision}。{v.result.state==="created"&&<>原提醒当前观察：{v.result.reminder_observation==="found"?"存在":v.result.reminder_observation==="not_found"?"未找到":"尚未核对"}；不会再次创建。</>}</p>}
  </div>;
}
export default function NativeTodoReminderWaitPanel({snapshot,sourceMandateID,disabled=false,onActiveChange,onBusyChange,onAttempt,onNoAttempt,parseTime:at,validReminder,onApplied}:Props){
  const pendingApplied=useRef<()=>void>(),op=usePanelOperation(),alive=useRef(true),runningRef=useRef(false),stopBusy=useRef(false),ownerRef=useRef(false),idRef=useRef(""),used=useRef(new Set<string>());
  const [duration,setDuration]=useState("60"),[preview,setPreview]=useState<NativeTodoReminderWaitPreview>(),[consent,setConsent]=useState(false),[current,setCurrent]=useState<NativeTodoReminderWaitPreview>(),[manualID,setManualID]=useState(""),[result,setResult]=useState<NativeTodoReminderWaitView>(),[live,setLive]=useState<NativeTodoReminderWaitView>(),[running,setRunning]=useState(false),[stopping,setStopping]=useState(false),[requested,setRequested]=useState(false),[error,setError]=useState(""),[message,setMessage]=useState(""),[stopMessage,setStopMessage]=useState(""),[clock,setClock]=useState(0);
  useEffect(()=>{alive.current=true;return()=>{alive.current=false;};},[]);
  // Direct, verified Start terminal only. Wait until the foreground lock
  // has actually been released and the idle state committed before notifying.
  useEffect(()=>{
    if(!alive.current||running||op.busy||live||ownerRef.current||!pendingApplied.current)return;
    const notify=pendingApplied.current;pendingApplied.current=undefined;
    try{notify();}catch{/* 已核对创建；摘要通知异常不改变原等候终态。 */}
  },[running,op.busy,live]);

  const scope=snapshot?snapshot.mandate_id+":"+snapshot.revision:"";
  useEffect(()=>{setPreview(undefined);setConsent(false);if(snapshot){const ms=Date.parse(snapshot.due_at??"")-Date.now();setDuration(String(Math.max(1,Math.min(1440,Math.ceil(ms/60000)+1))));}},[scope]);
  const expiry=Date.parse(preview?.valid_until??"");
  useEffect(()=>{if(expiry>Date.now()){const timer=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,expiry-Date.now()+1)));return()=>clearTimeout(timer);}},[expiry,clock]);
  function lock(active:boolean){if(ownerRef.current!==active){ownerRef.current=active;onActiveChange(active);}}
  function begin(){if(disabled)return;const t=op.start();if(t!==undefined)onBusyChange(true);return t;}
  function finish(t:number){if(op.current(t)){onBusyChange(false);op.finish(t);}}
  function clear(){setPreview(undefined);setConsent(false);setError("");setMessage("");}
  function request():NativeTodoReminderWaitRequest|undefined{
    if(disabled||ownerRef.current||!snapshot||!watchable(snapshot,at)||!/^\d{1,4}$/.test(duration)||!num(Number(duration),1,1440)||min(now()+BigInt(duration)*minute,at(snapshot.until)!)<=at(snapshot.due_at)!+1n)return;
    return {mandate_id:snapshot.mandate_id,revision:snapshot.revision!,duration_minutes:Number(duration)};
  }
  async function prepare(){
    const q=request(),s=snapshot;if(!q||!s)return;const t=begin();if(t===undefined)return;clear();
    try{const p=await desktop.previewPersonalTodoReminderWaitNative(q);if(!op.current(t))return;if(!planOK(p,q,s,at)||used.current.has(p.wait_id))throw Error();setPreview(p);}
    catch{if(op.current(t))setError("无法核对精确前台等候窗口。没有启动等待或检查。");}finally{finish(t);}
  }
  function mark(v:NativeTodoReminderWaitView,bound:boolean){
    if(v.mandate_id&&v.revision!==undefined){
      if(v.status==="ended"&&v.check_attempted===false){if(bound)onNoAttempt(v.mandate_id,v.revision);}
      else onAttempt(v.mandate_id,v.revision);
    }
  }
  async function start(){
    const q=request(),p=preview,s=snapshot;if(!q||!p||!s||!consent||runningRef.current||used.current.has(p.wait_id)||!planOK(p,q,s,at))return;
    const t=begin();if(t===undefined)return;
    selectedHistory.current=undefined;runningRef.current=true;used.current.add(p.wait_id);idRef.current=p.wait_id;setManualID(p.wait_id);setCurrent(p);setResult(undefined);setLive(undefined);setRequested(false);setStopMessage("");clear();setRunning(true);
    lock(true);onAttempt(p.mandate_id,p.revision);let settled=false;
    try{const v=await desktop.startPersonalTodoReminderWaitNative({...q,wait_id:p.wait_id,created_at:p.created_at,until:p.until,valid_until:p.valid_until,review_digest:p.review_digest,allow_local_reminder:true});
      if(!op.current(t))return;if(!viewOK(v,p.wait_id,at,validReminder,p)||!["ended","unconfirmed"].includes(v.status)||!v.mandate_id)throw Error();
      settled=true;mark(v,true);setResult(v);setMessage(v.status==="ended"?"本次前台等候已结束；不会自动启动下一次。":"本次结束结果尚未确认；请人工核对原等候编号与原授权，不会重派。");
      if(onApplied&&v.status==="ended"&&v.reason==="created"&&v.check_attempted===true&&v.result?.status==="checked"&&v.result.state==="created"&&v.result.phase==="created"&&v.result.reminder_observation==="found")pendingApplied.current=()=>onApplied("wait");
    }catch{if(op.current(t))setError("无法确认本次前台等候是否已结束；请核对原编号或请求停止，不会重试。");}
    finally{runningRef.current=false;if(alive.current){setRunning(false);if(!settled)setLive({wait_id:p.wait_id,status:"unconfirmed",review_digest:p.review_digest});}
      if(settled)lock(false);finish(t);}
  }
  async function cold(){
    if(disabled||!waitID.test(manualID)||live&&manualID!==live.wait_id||runningRef.current)return;
    const t=begin();if(t===undefined)return;const original=manualID;idRef.current=original;
    const p=current?.wait_id===original?current:undefined,selected=selectedHistory.current?.row.wait_id===original?selectedHistory.current:undefined;clear();setResult(undefined);setStopMessage("");setRequested(false);if(!p)setCurrent(undefined);
    try{const v=await desktop.readPersonalTodoReminderWaitStatusNative(original);if(!op.current(t))return;
      if(!viewOK(v,original,at,validReminder,p)||selected&&v.mandate_id!==undefined&&(v.mandate_id!==selected.scope||v.revision!==selected.row.revision||!same(at,v.started_at,selected.row.started_at)||!same(at,v.until,selected.row.until))||live?.review_digest&&v.review_digest&&live.review_digest!==v.review_digest||live?.status==="stopping"&&v.status==="running")throw Error();
      if(v.status==="running"||v.status==="stopping"){setLive(v);lock(true);}
      else{setLive(undefined);mark(v,!!p);lock(false);}
      setResult(v);if(v.status==="unconfirmed")setError("原前台等候结果未确认，不会再次派发检查。");
    }catch{if(op.current(t))setError("无法核对原前台等候，不能当成不存在或已停止。");}finally{finish(t);}
  }
  const stopTarget=running&&current?{wait_id:current.wait_id,review_digest:current.review_digest}:live?.review_digest&&(live.status==="running"||live.status==="unconfirmed")?{wait_id:live.wait_id,review_digest:live.review_digest}:undefined;
  async function stop(){
    const target=stopTarget;if(!target||requested||stopBusy.current)return;
    stopBusy.current=true;setStopping(true);setStopMessage("");
    try{const v=await desktop.requestPersonalTodoReminderWaitStopNative(target);
      if(!alive.current||idRef.current!==target.wait_id||!ownerRef.current)return;
      if(!viewOK(v,target.wait_id,at,validReminder)||v.status!=="stopping"||v.review_digest!==target.review_digest)throw Error();
      setRequested(true);if(live?.wait_id===target.wait_id)setLive(v);setStopMessage("已核对停止请求；等待原调用终结，不撤销原提醒授权。");
    }catch{if(alive.current&&idRef.current===target.wait_id)setStopMessage("停止请求结果尚未确认；不会自动重试，不代表已停止。");}
    finally{stopBusy.current=false;if(alive.current)setStopping(false);}
  }
  const busy=disabled||op.busy||running||stopping,locked=busy||!!live;
  const historyScope=sourceMandateID&&mandateID.test(sourceMandateID)?sourceMandateID:"";
  const historyAvailable=desktop.nativePersonalTodoReminderWaitHistoryAvailable?.()===true;
  const selectedHistory=useRef<{scope:string;row:NativeTodoReminderWaitHistory["items"][number]}>();
  const history=useReminderHistory<NativeTodoReminderWaitHistory["items"][number],NativeTodoReminderWaitHistory>(locked||!historyAvailable,historyScope,scope=>desktop.listPersonalTodoReminderWaitHistoryNative(scope),(v,scope)=>validWaitHistory(v,scope,at));
  function chooseWait(value:string,fromScope?:string,row?:NativeTodoReminderWaitHistory["items"][number]){
    if(locked||ownerRef.current)return;
    selectedHistory.current=fromScope&&row?{scope:fromScope,row}:undefined;clear();setManualID(value);idRef.current=value;setResult(undefined);setCurrent(undefined);setRequested(false);setStopMessage("");
  }
  useEffect(()=>{
    if(selectedHistory.current&&selectedHistory.current.scope!==historyScope&&!ownerRef.current){selectedHistory.current=undefined;chooseWait("");}
  },[historyScope]);

  return <section className="ah-signal-evidence" aria-label="前台等候逾期提醒" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h4>前台等候逾期提醒</h4><p>只在本次明确核准窗口内等待原待办逾期，最多发起一次本机检查。不后台常驻、不自动恢复或重试，不发送外部通知。取消等待不撤销原提醒授权。</p>
    {snapshot&&watchable(snapshot,at)&&!live&&!running&&<><p>原授权：{snapshot.mandate_id} · 修订 {snapshot.revision}<br/>原待办 {snapshot.record_id}<br/>原截止 {snapshot.due_at}；原授权绝对截止 {snapshot.until}</p>
      <label className="ah-signal-field">最长前台等待分钟数<input type="number" min={1} max={1440} value={duration} disabled={locked} onChange={e=>{clear();setDuration(e.target.value);}}/></label>
      <p>1–1440 分钟（最多24小时）；以预览的绝对截止为准，必须覆盖原截止之后。</p><button type="button" disabled={locked||!request()} onClick={()=>void prepare()}>预览前台等候逾期</button></>}
    {preview&&<div className="ah-signal-confirm"><h4>请核对精确前台等候窗口</h4><p>原等候编号：{preview.wait_id}<br/>原授权 {preview.mandate_id} · 修订 {preview.revision}<br/>原待办 {preview.record_id}<br/>原提醒 {preview.reminder_id}</p>
      <p>原待办截止 {preview.due_at}；原授权截止 {preview.mandate_until}。本次窗口 {preview.created_at} 至 {preview.until}，确认期限 {preview.valid_until}。</p><p>只在严格逾期后且原待办仍符合有限授权时检查一次；提前停止或未知不自动恢复。</p>
      <label style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" checked={consent} disabled={locked} onChange={e=>setConsent(e.target.checked)}/>同意本次前台到期后最多创建一条本机提醒</label>
      <button type="button" disabled={locked||!consent||!snapshot||!request()||!planOK(preview,request()!,snapshot,at)} onClick={()=>void start()}>确认启动前台等候</button><button type="button" disabled={locked} onClick={clear}>取消本次等候预览</button></div>}
    {running&&current&&<div className="ah-signal-confirm"><h4>正在等待原前台等候结算</h4><p>原等候编号：{current.wait_id}；原待办截止 {current.due_at}，窗口截止 {current.until}。这不代表检查已执行。</p></div>}
    {live&&<p role="status">{live.status==="unconfirmed"?"无法确认原前台调用是否结束。":"最近核对到原前台调用仍活跃。"} 只能核对原等候编号或请求停止，终态核对前保持此页。</p>}
    {stopTarget&&<button type="button" disabled={stopping||requested} onClick={()=>void stop()}>请求停止原前台等候</button>}
    {stopMessage&&<p role="status">{stopMessage}</p>}{error&&<p role="alert">{error}</p>}{message&&<p role="status">{message}</p>}{result&&<Result v={result}/>}
    {historyAvailable&&<section className="ah-signal-evidence" aria-label="此原授权的前台等候记录" style={{overflowWrap:"anywhere",minWidth:0}}>
      <h4>此原授权的前台等候记录</h4><p>仅显示所选原提醒授权的已核对领取元数据，不代表正在运行、已经结算或可以再次检查。选择原编号仅填写下方输入框，仍须手动只读核对。</p>
      {historyScope?<p>原授权编号：{historyScope}</p>:<p>先手工输入或选择一个合法原逾期提醒授权编号。</p>}
      <button type="button" disabled={locked||!historyScope||history.loading} onClick={()=>void history.read()}>{history.result?"重新读取此原授权的前台等候记录":"读取此原授权的前台等候记录"}</button>
      {history.loading&&<p role="status">正在核对原授权的有限等候记录…</p>}{history.error&&<p role="alert">{history.error}</p>}
      {history.result&&<><ReminderHistoryCoverage v={history.result}/>{history.result.items.map(r=><div className="ah-signal-evidence" key={r.wait_id}><dl><dt>原等候编号 / 领取修订</dt><dd>{r.wait_id}<br/>{r.revision}</dd><dt>已核对领取时间 / 原窗口</dt><dd>{r.started_at} 至 {r.until}</dd></dl><button type="button" aria-label={"选择原前台等候编号："+r.wait_id} disabled={locked||history.loading} onClick={()=>history.select(r,()=>chooseWait(r.wait_id,historyScope,r))}>选择原前台等候编号</button></div>)}</>}
    </section>}
    <label className="ah-signal-field">原前台等候编号（只读核对）<input value={manualID} disabled={locked} onChange={e=>chooseWait(e.target.value)}/></label>
    <button type="button" disabled={busy||!waitID.test(manualID)||!!live&&manualID!==live.wait_id} onClick={()=>void cold()}>只读核对原前台等候</button>
  </section>;
}
