import {useEffect,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeTodoReminderView,NativeTodoReminderAckRequest,NativeTodoReminderAckView,NativeTodoReminderAckPreview,NativeTodoReminderAckPreviewRequest} from "../desktop/types";
import {digest,itemID,mandateID,usePanelOperation} from "./nativeCaptureFields";
import {exactHistoryKeys,historyInstant} from "./NativeTodoReminderWaitPanel";

export type TodoReminderAckAttempts=Map<string,"pending"|"closed">;
type Props={original:NativeTodoReminderView;disabled:boolean;attempts:TodoReminderAckAttempts;onBusyChange:(busy:boolean)=>void;parseTime:(value:unknown)=>bigint|undefined;onApplied?:(source?:"wait")=>void};
type Time=Props["parseTime"];
const same=(at:Time,a:unknown,b:unknown)=>at(a)!==undefined&&at(a)===at(b);
const now=()=>BigInt(Date.now())*1000000n;
const key=(q:NativeTodoReminderAckRequest)=>q.mandate_id+":"+q.reminder_id;
function validView(v:NativeTodoReminderAckView,q:NativeTodoReminderAckRequest,s:NativeTodoReminderView,at:Time){
  if(!v||v.mandate_id!==q.mandate_id||v.reminder_id!==q.reminder_id)return false;
  const fields=["mandate_id","reminder_id","status"];
  if(["not_found","not_created","unconfirmed"].includes(v.status))return exactHistoryKeys(v,fields);
  if(v.status!=="open"&&v.status!=="closed"||!exactHistoryKeys(v,[...fields,"base_digest","todo_id","created_at",...(v.status==="closed"?["closed_at"]:[])])||!v.base_digest||!digest.test(v.base_digest)||v.todo_id!==s.record_id||!same(at,v.created_at,s.reminder_created_at))return false;
  const closed=historyInstant(at,v.closed_at),created=historyInstant(at,v.created_at);
  return created!==undefined&&(v.status==="open"?v.closed_at===undefined:closed!==undefined&&closed>=created);
}
function validPlan(p:NativeTodoReminderAckPreview,q:NativeTodoReminderAckPreviewRequest,s:NativeTodoReminderView,at:Time){
  if(!p||p.mandate_id!==q.mandate_id||p.reminder_id!==q.reminder_id||p.base_digest!==q.base_digest||!validView(p.view,q,s,at)||p.view.base_digest!==q.base_digest)return false;
  const fields=["mandate_id","reminder_id","base_digest","status","view"];
  if(p.status==="existing")return p.view.status==="closed"&&exactHistoryKeys(p,fields);
  if(p.status!=="reviewable"||p.view.status!=="open"||!exactHistoryKeys(p,[...fields,"reviewed_at","valid_until","review_digest"])||!p.review_digest||!digest.test(p.review_digest)||p.review_digest===q.base_digest)return false;
  const reviewed=historyInstant(at,p.reviewed_at),until=historyInstant(at,p.valid_until),created=historyInstant(at,p.view.created_at);
  return reviewed!==undefined&&until!==undefined&&created!==undefined&&reviewed>=created&&reviewed/1000000n<=BigInt(Date.now())&&until>now()&&until-reviewed===300000000000n;
}
function OriginalRecord({v}:{v:NativeTodoReminderAckView}){
  return <dl><dt>原提醒编号</dt><dd>{v.reminder_id}</dd><dt>原待办 / 提醒内容</dt><dd>{v.todo_id}<br/>请核对逾期待办 {v.todo_id}</dd><dt>原创建时间（也是提醒时间）</dt><dd>{v.created_at}</dd><dt>原提醒当前状态</dt><dd>{v.status==="closed"?"已阅":"未阅"}{v.closed_at&&<><br/>实际已阅时间：{v.closed_at}</>}</dd></dl>;
}
export default function NativeTodoReminderAckPanel({original,disabled,attempts,onBusyChange,parseTime:at,onApplied}:Props){
  const op=usePanelOperation(),[view,setView]=useState<NativeTodoReminderAckView>(),[plan,setPlan]=useState<NativeTodoReminderAckPreview>(),[consent,setConsent]=useState(false),[notice,setNotice]=useState(""),[error,setError]=useState(""),[clock,setClock]=useState(0);
  const q:NativeTodoReminderAckRequest={mandate_id:original.mandate_id,reminder_id:original.reminder_id!},scope=key(q),locked=disabled||op.busy;
  const validOriginal=original.status==="checked"&&original.state==="created"&&original.phase==="created"&&mandateID.test(q.mandate_id)&&itemID.test(q.reminder_id)&&!!original.record_id&&itemID.test(original.record_id)&&q.mandate_id==="mandate_"+original.record_id.slice(5)&&q.reminder_id!==original.record_id&&at(original.reminder_created_at)!==undefined;
  const expiry=Date.parse(plan?.valid_until??"");
  useEffect(()=>{if(expiry>Date.now()){const t=setTimeout(()=>setClock(n=>n+1),Math.min(2147483647,Math.max(1,expiry-Date.now()+1)));return()=>clearTimeout(t);}},[expiry,clock]);
  function reset(){setPlan(undefined);setConsent(false);setNotice("");setError("");}
  function start(){if(disabled||!validOriginal)return;const t=op.start();if(t!==undefined)onBusyChange(true);return t;}
  function finish(t:number){if(op.current(t)){onBusyChange(false);op.finish(t);}}
  function accept(v:NativeTodoReminderAckView){
    if(v.status==="open"&&attempts.get(scope)==="closed")throw Error();
    if(v.status==="closed"&&(attempts.has(scope)||attempts.size<1024))attempts.set(scope,"closed");
    setView(v);
  }
  async function read(){
    const t=start();if(t===undefined)return;reset();setView(undefined);
    try{const v=await desktop.readPersonalTodoReminderAckStatusNative(q);if(!op.current(t))return;if(!validView(v,q,original,at))throw Error();accept(v);}
    catch{if(op.current(t))setError("无法核对原本机提醒，不能判断为未阅、已阅或不存在。");}
    finally{finish(t);}
  }
  function request():NativeTodoReminderAckPreviewRequest|undefined{
    if(!view||view.status!=="open"||!view.base_digest||!validView(view,q,original,at)||attempts.has(scope)||attempts.size>=1024)return;
    return {...q,base_digest:view.base_digest};
  }
  async function preview(){
    const req=request();if(!req)return;const t=start();if(t===undefined)return;reset();
    try{const p=await desktop.previewPersonalTodoReminderAckNative(req);if(!op.current(t))return;if(!validPlan(p,req,original,at))throw Error();
      if(p.status==="existing"){accept(p.view);setNotice("原本机提醒已阅；没有重复写入。");return;}setPlan(p);
    }catch{if(op.current(t)){setView(undefined);setError("已阅预览无法核对，请只读核对原提醒的当前状态。");}}
    finally{finish(t);}
  }
  async function confirm(){
    const req=request(),p=plan;if(!req||!p||!consent||p.status!=="reviewable"||!validPlan(p,req,original,at))return;
    const t=start();if(t===undefined)return;
    attempts.set(scope,"pending");reset();setView(undefined);
    try{const r=await desktop.confirmPersonalTodoReminderAckNative({...req,reviewed_at:p.reviewed_at!,valid_until:p.valid_until!,review_digest:p.review_digest!,allow_local_acknowledge:true});
      if(!op.current(t))return;const fields=["mandate_id","reminder_id","base_digest","review_digest","status"];
      if(!r||r.mandate_id!==req.mandate_id||r.reminder_id!==req.reminder_id||r.base_digest!==req.base_digest||r.review_digest!==p.review_digest)throw Error();
      if(r.status==="unconfirmed"&&exactHistoryKeys(r,fields)){setError("标记已阅结果尚未确认；仅只读核对原提醒编号，不会重复确认。");return;}
      const closed=historyInstant(at,r.closed_at);
      if(r.status!=="applied"||!exactHistoryKeys(r,[...fields,"new_digest","closed_at"])||!r.new_digest||!digest.test(r.new_digest)||r.new_digest===r.base_digest||r.new_digest===r.review_digest||closed===undefined||closed<at(p.reviewed_at)!||closed>=at(p.valid_until)!||closed/1000000n>BigInt(Date.now()))throw Error();
      const v:NativeTodoReminderAckView={...p.view,status:"closed",base_digest:r.new_digest,closed_at:r.closed_at};
      if(!validView(v,q,original,at))throw Error();accept(v);setNotice("原本机提醒已标记已阅");
      try{onApplied?.();}catch{/* 本次已阅成功独立于摘要通知。 */}
    }catch{if(op.current(t))setError("标记已阅结果无法核对；保留原提醒编号，只读核对，不会重复确认。");}
    finally{finish(t);}
  }
  if(!validOriginal)return null;
  return <section className="ah-signal-evidence" aria-label="原本机提醒已阅" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h4>原本机提醒已阅</h4><p>原授权：{q.mandate_id}<br/>原提醒：{q.reminder_id}。已阅只记录实际关闭时间，不完成原待办、不撤销原授权、不删除记录、也不重新执行检查。已阅后原授权仍是历史已创建。</p>
    <button type="button" disabled={locked} onClick={()=>void read()}>读取原本机提醒</button>
    {op.busy&&<p role="status">正在核对原本机提醒…</p>}{error&&<p role="alert">{error}</p>}{notice&&<p role="status">{notice}</p>}
    {attempts.get(scope)==="pending"&&<p>本次原提醒已阅结果仍待核对。即使本次读取为未阅，也不能据此确认先前操作没有执行；当前进程不重复预览或确认，只读核对原编号。</p>}
    {view&&(view.status==="open"||view.status==="closed"?<OriginalRecord v={view}/>:<p>{view.status==="not_found"?"本次未找到原提醒记录，不会重建或标记已阅。":view.status==="not_created"?"原授权未能核对为已创建，不可标记已阅。":"原提醒状态未确认，不能标记已阅。"}</p>)}
    {attempts.size>=1024&&!attempts.has(scope)&&<p>本进程核对回执容量已达上限，为保留未知记录，不开始新的已阅确认。仍可只读核对。</p>}
    {view?.status==="open"&&<button type="button" disabled={locked||!request()} onClick={()=>void preview()}>预览标记已阅</button>}
    {plan?.status==="reviewable"&&<div className="ah-signal-confirm"><h4>请核对这条原本机提醒</h4><OriginalRecord v={plan.view}/><p>确认期限：{plan.valid_until}。仅写入本机实际已阅时间，原待办、授权、原提醒身份和正文保持不变。</p>
      <label style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" disabled={locked} checked={consent} onChange={e=>setConsent(e.target.checked)}/>同意仅标记这条本机提醒已阅</label>
      <button type="button" disabled={locked||!consent||!request()||!validPlan(plan,request()!,original,at)} onClick={()=>void confirm()}>确认标记已阅</button><button type="button" disabled={locked} onClick={reset}>取消本次已阅预览</button>
    </div>}
  </section>;
}
