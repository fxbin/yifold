import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeTodoList,NativeTodoItem,NativeTodoAddRequest,NativeTodoAddPreview,NativeTodoCompleteRequest,NativeTodoCompletePreview,NativeTodoChangeReceipt,NativeTodoStatusView} from "../desktop/types";
import {digest,itemID,line,usePanelOperation} from "./nativeCaptureFields";
import NativeTodoReminderPanel,{type TodoReminderLocator} from "./NativeTodoReminderPanel";
import {projectTodoReceipt} from "./nativeReceiptProjection";
import {nativeTodoOrganizerDraft} from "./nativeTodoOrganizerDraft";
import {nativeChatTodoDraftTitle} from "./nativeChatTodoDraft";

const at=(v:unknown)=>typeof v==="string"?Date.parse(v):NaN;
type TodoIdentity=Pick<NativeTodoItem,"id"|"text"|"created_at"|"due_at"|"displayable"|"identity_digest">;
export type NativeTodoAttempt={action:"add"|"complete";state:"pending"|"closed";identity:TodoIdentity};
export type ChatTodoDraftProposal={serial:number;title:string};
const NS=1000000n,nsNow=()=>BigInt(Date.now())*NS;
// 原历史资料可能带时区偏移和纳秒，不能以浏览器毫秒精度核对身份。
function instant(v:unknown):bigint|undefined{
  if(typeof v!=="string")return;
  const m=/^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})$/.exec(v);
  if(!m||m[1].startsWith("0000"))return;
  const t=Date.parse(m[1]+"Z");if(!Number.isFinite(t)||new Date(t).toISOString().slice(0,19)!==m[1])return;
  const z=m[3],h=z==="Z"?0:Number(z.slice(1,3)),min=z==="Z"?0:Number(z.slice(4,6));if(h>23||min>59)return;
  const offset=(h*60+min)*(z.startsWith("-")?-1:1),ms=t-offset*60000,utc=new Date(ms).toISOString();
  if(!/^\d{4}-/.test(utc)||utc.startsWith("0000"))return;
  const result=BigInt(ms)*NS+BigInt((m[2]??"").padEnd(9,"0"));
  return result===-62135596800000000000n?undefined:result;
}
function identity(row:NativeTodoItem):TodoIdentity{return {id:row.id,text:row.displayable?row.text:undefined,created_at:row.created_at,due_at:row.due_at,displayable:row.displayable,identity_digest:row.identity_digest};}

function parseDue(s:string):string|undefined{
  const match=/^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2})(?:\.(\d{1,3}))?)?(Z|[+-]\d{2}:\d{2})$/.exec(s);
  if(!match||match[8]==="-00:00")return;
  const [,ys,ms,ds,hs,mins,secs="00",fraction="",zone]=match,y=Number(ys),m=Number(ms),d=Number(ds),h=Number(hs),minute=Number(mins),sec=Number(secs);
  const leap=(y%4===0&&y%100!==0)||y%400===0,days=[31,leap?29:28,31,30,31,30,31,31,30,31,30,31];
  if(y<1||m<1||m>12||d<1||d>days[m-1]||h>23||minute>59||sec>59||zone!=="Z"&&(Number(zone.slice(1,3))>23||Number(zone.slice(4))>59))return;
  const raw=`${ys}-${ms}-${ds}T${hs}:${mins}:${secs}${fraction?"."+fraction:""}${zone}`,t=at(raw);
  if(!Number.isFinite(t))return;const utc=new Date(t).toISOString();
  return /^\d{4}-/.test(utc)&&utc.slice(0,4)!=="0000"&&utc!=="0001-01-01T00:00:00.000Z"?utc:undefined;
}
function sameTime(a?:string,b?:string){return a===undefined||b===undefined?a===b:instant(a)!==undefined&&instant(a)===instant(b);}
function validItem(v:NativeTodoItem){
  if(!v||typeof v.id!=="string"||!itemID.test(v.id)||instant(v.created_at)===undefined||v.due_at!==undefined&&instant(v.due_at)===undefined||v.identity_digest!==undefined&&(typeof v.identity_digest!=="string"||!digest.test(v.identity_digest))||
    typeof v.displayable!=="boolean"||typeof v.can_complete!=="boolean"||Object.keys(v).some(k=>!["id","text","created_at","due_at","closed_at","state","displayable","can_complete","identity_digest"].includes(k)))return false;
  if(v.displayable?!line(v.text,1024):v.text!==undefined&&v.text!=="")return false;
  if(v.state==="closed")return !v.can_complete&&instant(v.closed_at)!==undefined&&instant(v.closed_at)!>=instant(v.created_at)!;
  return v.state==="open"&&v.closed_at===undefined&&(!v.can_complete||instant(v.created_at)!/NS<=BigInt(Date.now()));
}
function validList(v:NativeTodoList){
  return !!v&&digest.test(v.base_digest)&&(v.status==="missing"||v.status==="checked")&&Array.isArray(v.items)&&v.items.length<=256&&
    (v.status!=="missing"||v.items.length===0)&&new Set(v.items.map(r=>r?.id)).size===v.items.length&&v.items.every(validItem);
}
function sameOriginal(a:TodoIdentity,b:TodoIdentity){return a.id===b.id&&a.displayable===b.displayable&&(a.text??"")===(b.text??"")&&sameTime(a.created_at,b.created_at)&&sameTime(a.due_at,b.due_at)&&(b.identity_digest===undefined||a.identity_digest===b.identity_digest);}
const windowOK=(created:unknown,until:unknown)=>{const c=instant(created),u=instant(until);return c!==undefined&&u!==undefined&&c/NS<=BigInt(Date.now())&&u>nsNow()&&u-c===300000000000n;};
const proofOK=(proof:unknown,base:string)=>typeof proof==="string"&&digest.test(proof)&&proof!==base;
type Add={kind:"add";q:NativeTodoAddRequest;p:NativeTodoAddPreview;candidate:NativeTodoItem};
type Complete={kind:"complete";q:NativeTodoCompleteRequest;p:NativeTodoCompletePreview;candidate:NativeTodoItem};
type Review=Add|Complete;
function addMatch(p:NativeTodoAddPreview,q:NativeTodoAddRequest,list:NativeTodoList){
  if(!p||p.base_digest!==q.base_digest||!itemID.test(p.record_id))return false;
  if(p.status==="existing"){
    const r=p.existing,old=list.items.find(i=>i.id===p.record_id);
    return !!r&&!!old&&validItem(r)&&sameOriginal(r,old)&&r.state==="open"&&old.state==="open"&&r.displayable&&r.text===q.text&&sameTime(r.due_at,q.due_at)&&p.review_digest===undefined&&p.candidate===undefined&&p.created_at===undefined&&p.valid_until===undefined;
  }
  const r=p.candidate;
  return p.status==="reviewable"&&p.existing===undefined&&!!r&&validItem(r)&&r.state==="open"&&r.can_complete&&r.displayable&&r.id===p.record_id&&!list.items.some(i=>i.id===r.id)&&
    r.text===q.text&&sameTime(r.due_at,q.due_at)&&sameTime(r.created_at,p.created_at)&&windowOK(p.created_at,p.valid_until)&&proofOK(p.review_digest,q.base_digest);
}
function completeMatch(p:NativeTodoCompletePreview,q:NativeTodoCompleteRequest,row:NativeTodoItem){
  if(!p||p.base_digest!==q.base_digest||!validItem(p.record)||p.record.id!==q.record_id||!sameOriginal(p.record,row))return false;
  return p.status==="reviewable"&&p.record.state==="open"&&p.record.can_complete&&row.state==="open"&&row.can_complete&&instant(p.reviewed_at)!>=instant(row.created_at)!&&windowOK(p.reviewed_at,p.valid_until)&&proofOK(p.review_digest,q.base_digest);
}
function receiptMatch(r:NativeTodoChangeReceipt,f:Review){
  if(!r||r.status!=="applied"||r.action!==f.kind||r.base_digest!==f.q.base_digest||r.review_digest!==f.p.review_digest||r.record_id!==f.candidate.id||
    !r.new_digest||!digest.test(r.new_digest)||r.new_digest===r.base_digest||r.new_digest===r.review_digest||!r.record||!validItem(r.record)||!sameOriginal(r.record,f.candidate))return false;
  return f.kind==="add"?r.record.state==="open"&&r.record.can_complete:r.record.state==="closed"&&!r.record.can_complete&&instant(r.record.closed_at)!>=instant(f.p.reviewed_at)!&&instant(r.record.closed_at)!<instant(f.p.valid_until)!&&instant(r.record.closed_at)!/NS<=BigInt(Date.now());
}
function TodoRecord({v}:{v:NativeTodoItem}){
  return <dl><dt>原待办编号 / 状态</dt><dd>{v.id} · {v.state==="closed"?"已标记完成":"未完成"}</dd><dt>待办内容</dt><dd>{v.displayable?v.text:"原文不能安全展示，仅保留元数据。"}</dd>
    <dt>原创建时间 / 截止</dt><dd>{v.created_at}<br/>{v.due_at??"未设置截止时间"}</dd>{v.closed_at&&<><dt>实际完成标记时间</dt><dd>{v.closed_at}</dd></>}
    {v.state==="open"&&v.due_at&&at(v.due_at)<Date.now()&&<><dt>截止状态</dt><dd>已过截止时间（尚未完成）</dd></>}
  </dl>;
}
export default function NativeTodoPanel({onTodoReminderWaitActiveChange,ackAttempts,todoAttempts,onApplied,reminderLocator,onReminderLocatorConsumed,onReminderLocatorBusyChange,onOfferTodoChatDraft,draftBlocked=false,chatTodoDraftProposal,onChatTodoDraftConsumed}:{onTodoReminderWaitActiveChange?:(active:boolean)=>void;ackAttempts?:Map<string,"pending"|"closed">;todoAttempts?:Map<string,NativeTodoAttempt>;onApplied?:(source?:"wait")=>void;reminderLocator?:TodoReminderLocator;onReminderLocatorConsumed?:(serial:number)=>void;onReminderLocatorBusyChange?:(busy:boolean)=>void;onOfferTodoChatDraft?:(question:string)=>boolean;draftBlocked?:boolean;chatTodoDraftProposal?:ChatTodoDraftProposal;onChatTodoDraftConsumed?:(serial:number)=>boolean}={}){
  const op=usePanelOperation(),ownAttempts=useRef<Map<string,NativeTodoAttempt>>(new Map()),attempts=todoAttempts??ownAttempts.current;
  const [reminderRow,setReminderRow]=useState<string>(),[reminderBusy,setReminderBusy]=useState(false);
  const reminderBusyRef=useRef(false),ownBusyRef=useRef(false),locatorHistoryBusyRef=useRef(false);
  const waitActiveRef=useRef(false),[waitActive,setWaitActive]=useState(false);
  const locatorBusy=()=>ownBusyRef.current||reminderBusyRef.current||waitActiveRef.current||locatorHistoryBusyRef.current;
  function publishLocatorBusy(){onReminderLocatorBusyChange?.(locatorBusy());}
  function onReminderBusyChange(busy:boolean){reminderBusyRef.current=busy;setReminderBusy(busy);publishLocatorBusy();}
  function onWaitActiveChange(active:boolean){waitActiveRef.current=active;setWaitActive(active);onTodoReminderWaitActiveChange?.(active);publishLocatorBusy();}
  function locatorHistoryBusy(busy:boolean){locatorHistoryBusyRef.current=busy;publishLocatorBusy();}
  function start(){const t=op.start();if(t!==undefined){ownBusyRef.current=true;publishLocatorBusy();}return t;}
  function finish(t:number){if(op.current(t)){ownBusyRef.current=false;op.finish(t);publishLocatorBusy();}}
  const consumedLocator=useRef<number>();
  const [forwardedLocator,setForwardedLocator]=useState<TodoReminderLocator>();
  useLayoutEffect(()=>{
    if(!reminderLocator){setForwardedLocator(undefined);return;}
    if(consumedLocator.current===reminderLocator.serial)return;
    consumedLocator.current=reminderLocator.serial;
    if(locatorBusy()||desktop.nativePersonalTodoReminderAvailable?.()!==true){onReminderLocatorConsumed?.(reminderLocator.serial);return;}
    // Drop the previous registration selection without remounting the original owner or its ledgers.
    setReminderRow(undefined);setForwardedLocator(reminderLocator);
  },[reminderLocator]);
  function completeLocator(serial:number){setForwardedLocator(v=>v?.serial===serial?undefined:v);onReminderLocatorConsumed?.(serial);}
  const reminderAvailable=desktop.nativePersonalTodoReminderAvailable?.()===true;
  const blocked=op.busy||reminderBusy||waitActive;
  const [list,setList]=useState<NativeTodoList>(),[listProjected,setListProjected]=useState(false),[text,setText]=useState(""),[due,setDue]=useState(""),[review,setReview]=useState<Review>(),[existing,setExisting]=useState<NativeTodoItem>(),
    [receipt,setReceipt]=useState<NativeTodoChangeReceipt>(),[error,setError]=useState(""),[coldID,setColdID]=useState(""),[coldResult,setColdResult]=useState<NativeTodoStatusView>(),[clock,setClock]=useState(0),[pendingPage,setPendingPage]=useState(0);
  const consumedChatTodoDraft=useRef(0),[consumedChatTodoSerial,setConsumedChatTodoSerial]=useState(0),[adoptedChatTodo,setAdoptedChatTodo]=useState(false);
  const deadline=at(review?.p.valid_until);
  useEffect(()=>{if(deadline>Date.now()){const timer=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,deadline-Date.now()+1)));return()=>clearTimeout(timer);}},[deadline,clock]);
  function reset(){setReminderRow(undefined);setReview(undefined);setExisting(undefined);setReceipt(undefined);setError("");}
  async function read(){
    if(waitActiveRef.current||reminderBusyRef.current)return;const token=start();if(token===undefined)return;reset();setList(undefined);setListProjected(false);setColdResult(undefined);
    try{
      const v=await desktop.listPersonalTodosNative();if(!op.current(token))return;
      if(!validList(v))throw new Error();setList(v);
    }catch{if(op.current(token))setError("本机待办列表无法核对；不能当成没有待办。");}
    finally{finish(token);}
  }
  const pendingAdd=()=>Array.from(attempts.values()).some(a=>a.action==="add"&&a.state==="pending");
  const availableCapacity=(id?:string)=>id!==undefined&&attempts.has(id)||attempts.size<1024;
  const chatTodoAvailable=desktop.nativePersonalTodosAvailable?.()===true&&desktop.nativePersonalChatAvailable?.()===true;
  const incomingChatTodo=chatTodoAvailable&&chatTodoDraftProposal&&Object.keys(chatTodoDraftProposal).length===2&&
    Object.prototype.hasOwnProperty.call(chatTodoDraftProposal,"serial")&&Object.prototype.hasOwnProperty.call(chatTodoDraftProposal,"title")&&
    Number.isSafeInteger(chatTodoDraftProposal.serial)&&chatTodoDraftProposal.serial>consumedChatTodoSerial&&nativeChatTodoDraftTitle(chatTodoDraftProposal.title)?chatTodoDraftProposal:undefined;
  const chatTodoLocked=draftBlocked||blocked||locatorBusy()||pendingAdd()||!availableCapacity();
  const chatTodoReplaces=!!text||!!due||!!review;
  function consumeChatTodoDraft(serial:number,use:boolean){
    if(!incomingChatTodo||incomingChatTodo.serial!==serial||serial<=consumedChatTodoDraft.current||
      desktop.nativePersonalTodosAvailable?.()!==true||desktop.nativePersonalChatAvailable?.()!==true)return;
    if(use&&(chatTodoLocked||locatorBusy()||pendingAdd()||!availableCapacity()||!nativeChatTodoDraftTitle(incomingChatTodo.title)))return;
    if(onChatTodoDraftConsumed?.(serial)!==true)return;
    consumedChatTodoDraft.current=serial;setConsumedChatTodoSerial(serial);
    if(use){
      // This is only the new local form draft. Preserve prior receipts, history,
      // unknown ledgers and independent reminder state; no list or mutation RPC.
      setReview(undefined);setText(incomingChatTodo.title);setDue("");setAdoptedChatTodo(true);
    }
  }
  function rowAllowed(row:NativeTodoItem){
    const old=attempts.get(row.id);
    return row.state==="open"&&row.can_complete&&(!old||old.state!=="pending"&&old.action!=="complete"&&sameOriginal(row,old.identity));
  }
  function canComplete(row:NativeTodoItem){return rowAllowed(row)&&availableCapacity(row.id);}
  const todoChatDraftAvailable=!!onOfferTodoChatDraft&&desktop.nativePersonalTodosAvailable?.()===true&&desktop.nativePersonalChatAvailable?.()===true;
  function draftFor(row:NativeTodoItem){
    if(!todoChatDraftAvailable||list?.status!=="checked"||!list.items.includes(row)||!rowAllowed(row))return;
    return nativeTodoOrganizerDraft(row);
  }
  function offerTodoDraft(row:NativeTodoItem){
    if(draftBlocked||blocked||review||locatorBusy()||desktop.nativePersonalTodosAvailable?.()!==true||desktop.nativePersonalChatAvailable?.()!==true)return;
    const question=draftFor(row);
    if(question!==undefined)onOfferTodoChatDraft?.(question);
  }
  function chooseCold(value:string){if(blocked||waitActiveRef.current||reminderBusyRef.current)return;setColdID(value);setColdResult(undefined);setReview(undefined);setError("");}
  function addRequest():NativeTodoAddRequest|undefined{
    if(!list||pendingAdd()||!availableCapacity()||!line(text,1024))return;
    const normalized=due?parseDue(due):undefined;if(due&&!normalized)return;
    return {base_digest:list.base_digest,text,...(normalized?{due_at:normalized}:{})};
  }
  async function previewAdd(){
    if(waitActiveRef.current||reminderBusyRef.current)return;const q=addRequest(),base=list;if(!q||!base)return;const token=start();if(token===undefined)return;reset();
    try{
      const p=await desktop.previewPersonalTodoAddNative(q);if(!op.current(token))return;
      if(!addMatch(p,q,base))throw new Error();
      if(p.status==="existing"){setExisting(p.existing);return;}
      if(attempts.has(p.record_id))throw Error();
      setReview({kind:"add",q,p,candidate:p.candidate!});
    }catch{if(op.current(token)){setList(undefined);setError("待办新增预览无法核对。请重新读取当前本机待办，不会新增。");}}
    finally{finish(token);}
  }
  async function previewComplete(row:NativeTodoItem){
    if(waitActiveRef.current||reminderBusyRef.current||!list||!list.items.includes(row)||!canComplete(row))return;const q={base_digest:list.base_digest,record_id:row.id},token=start();if(token===undefined)return;reset();
    try{
      const p=await desktop.previewPersonalTodoCompleteNative(q);if(!op.current(token))return;
      if(!completeMatch(p,q,row))throw new Error();setReview({kind:"complete",q,p,candidate:p.record});
    }catch{if(op.current(token)){setList(undefined);setError("原待办完成预览无法核对，请重新读取当前列表。不会标记完成。");}}
    finally{finish(token);}
  }
  async function confirm(){
    if(waitActiveRef.current||reminderBusyRef.current)return;const f=review;if(!f||!list||f.q.base_digest!==list.base_digest||instant(f.p.valid_until)!<=nsNow())return;
    const before=list,original=before.items.find(r=>r.id===f.candidate.id);
    if(f.kind==="add"?pendingAdd()||!availableCapacity()||attempts.has(f.candidate.id)||!addMatch(f.p,f.q,list):!original||!canComplete(original)||!completeMatch(f.p,f.q,original))return;
    const token=start();if(token===undefined)return;attempts.set(f.candidate.id,{action:f.kind,state:"pending",identity:identity(f.candidate)});reset();setList(undefined);setListProjected(false);setColdID(f.candidate.id);setColdResult(undefined);
    try{
      const r=f.kind==="add"?await desktop.confirmPersonalTodoAddNative({...f.q,record_id:f.p.record_id,created_at:f.p.created_at!,valid_until:f.p.valid_until!,review_digest:f.p.review_digest!}):
        await desktop.confirmPersonalTodoCompleteNative({...f.q,reviewed_at:f.p.reviewed_at!,valid_until:f.p.valid_until!,review_digest:f.p.review_digest!});
      if(!op.current(token))return;
      if(!r||r.action!==f.kind||r.record_id!==f.candidate.id||r.base_digest!==f.q.base_digest||r.review_digest!==f.p.review_digest)throw new Error();
      if(r.status==="unconfirmed"){
        if(r.new_digest!==undefined||r.record!==undefined)throw new Error();
        setError("本次写入结果尚未确认。请只读核对原待办编号，不要重复提交。");return;
      }
      if(!receiptMatch(r,f))throw new Error();attempts.set(f.candidate.id,{action:f.kind,state:"closed",identity:identity(f.candidate)});setReceipt(r);
      // 已核对成功回执独立于是否能安全恢复完整清单快照。
      try{const projected=projectTodoReceipt(before,r);if(projected&&validList(projected)){setList(projected);setListProjected(true);}}catch{/* 保留已成功回执，手动重新读取完整清单。 */}
      if(f.kind==="add"){setText("");setDue("");}
      // The fixed local summary notification cannot change this settled receipt.
      try{onApplied?.();}catch{/* 本次写入已确认；父摘要通知失败不改变回执。 */}
    }catch{if(op.current(token))setError("本次写入结果无法核对，不能判断是否已保存。请只读核对原待办编号，不会重试。");}
    finally{finish(token);}
  }
  async function cold(){
    if(waitActiveRef.current||reminderBusyRef.current||!itemID.test(coldID))return;const original=coldID;setReminderRow(undefined);const token=start();if(token===undefined)return;setColdResult(undefined);setReview(undefined);setList(undefined);setListProjected(false);setError("");
    try{
      const v=await desktop.readPersonalTodoStatusNative(original);if(!op.current(token))return;
      if(!v||v.record_id!==original)throw new Error();
      if(v.status==="found"){
        if(!v.base_digest||!digest.test(v.base_digest)||!v.record||v.record.id!==original||!validItem(v.record))throw new Error();
        const prior=attempts.get(original);
        if(prior&&(!sameOriginal(v.record,prior.identity)||prior.state==="closed"&&prior.action==="complete"&&v.record.state==="open"))throw Error();
        if(prior?.state==="pending"&&(prior.identity.displayable||prior.identity.identity_digest!==undefined)&&(prior.action==="add"||v.record.state==="closed"))attempts.set(original,{...prior,state:"closed"});
      }else if(v.status==="not_found"){
        if(!v.base_digest||!digest.test(v.base_digest)||v.record!==undefined)throw new Error();
      }else if(v.status==="unconfirmed"){
        if(v.base_digest!==undefined||v.record!==undefined)throw new Error();
      }else throw new Error();
      setColdResult(v);
    }catch{if(op.current(token))setError("无法核对原待办编号，不能判断为已存在、已完成或不存在。");}
    finally{finish(token);}
  }
  const reminderRecord=list?.items.find(r=>r.id===reminderRow&&r.state==="open"&&r.displayable&&rowAllowed(r)&&r.due_at);
  const available=list?.items.filter(r=>r.state==="open")??[],closed=list?.items.filter(r=>r.state==="closed")??[];
  const unresolved=Array.from(attempts.entries()).filter(([,a])=>a.state==="pending"),pageCount=Math.max(1,Math.ceil(unresolved.length/24)),page=Math.min(pendingPage,pageCount-1);
  return <section className="ah-signal-evidence" aria-label="本机手工待办" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h3>本机手工待办</h3><p>固定本机日程整理助手的待办清单；明确新增或标记完成。完成只记录本机完成时间，不执行工作任务、不创建提醒或删除历史。</p>
    {incomingChatTodo&&<section className="ah-signal-confirm" aria-label="对话待办草稿">
      <h4>对话待办草稿</h4><p>你从原对话明确选择的一行文字。采用只填写本机待办草稿，不创建、不执行事项，也不推断截止时间。</p>
      <p style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{incomingChatTodo.title}</p>
      {chatTodoReplaces&&<p>替换会改写当前待办标题、清空原截止时间，并取消尚未确认的旧待办预览；保留则不改变原草稿。</p>}
      {pendingAdd()&&<p>原新增待办写入尚待核对；不能采用新草稿替代原未知确认。</p>}
      {!availableCapacity()&&<p>本进程待办回执容量已满，暂不能采用新草稿。</p>}
      <button type="button" disabled={chatTodoLocked||!onChatTodoDraftConsumed} onClick={()=>consumeChatTodoDraft(incomingChatTodo.serial,true)}>{chatTodoReplaces?"替换当前待办草稿":"采用为待办标题"}</button>
      <button type="button" disabled={!onChatTodoDraftConsumed} onClick={()=>consumeChatTodoDraft(incomingChatTodo.serial,false)}>保留当前待办草稿</button>
    </section>}
    {!list&&adoptedChatTodo&&text&&!pendingAdd()&&<p role="status">当前待办草稿：{text}。尚未核对本机待办清单，请另行手动读取，再编辑或预览；不会自动新增。</p>}
    <button type="button" disabled={blocked} onClick={()=>void read()}>{list?"重新读取本机待办":"读取本机待办"}</button>
    {op.busy&&<p role="status">正在核对本机待办…</p>}{error&&<p role="alert">{error}</p>}
    {list&&<>{listProjected&&<p>依上次完整读取与本次成功回执显示的本机快照，并非实时；可手动重新读取。</p>}<p>{listProjected?"已核对成功回执后的本机快照。":list.status==="missing"?"待办清单尚未创建。":"本机待办清单已核对。"} 未完成 {available.length} 条；已标记完成 {closed.length} 条。</p>
      {todoChatDraftAvailable&&<p>请助手帮我拆解仅准备所选待办的个人对话草稿；须另行采用、预览和明确发送，不执行待办。</p>}
      <h4>未完成待办</h4>{available.length?available.map(row=><div key={row.id} className="ah-signal-evidence"><TodoRecord v={row}/><button type="button" aria-label={"预览完成待办："+row.id} disabled={blocked||!canComplete(row)} onClick={()=>void previewComplete(row)}>预览完成待办</button>{draftFor(row)!==undefined&&<button type="button" aria-label={"请助手帮我拆解："+row.id} disabled={draftBlocked||blocked||!!review||locatorBusy()} onClick={()=>offerTodoDraft(row)}>请助手帮我拆解</button>}{reminderAvailable&&row.displayable&&row.can_complete&&row.due_at&&<button type="button" aria-label={"设置逾期本机提醒："+row.id} disabled={blocked||!rowAllowed(row)} onClick={()=>{if(waitActiveRef.current||reminderBusyRef.current||!rowAllowed(row))return;reset();setReminderRow(row.id);}}>设置逾期本机提醒</button>}</div>):<p>当前无未完成项。</p>}
      <details><summary>已完成历史（{closed.length}）</summary>{closed.map(row=><div key={row.id}><TodoRecord v={row}/></div>)}</details>
      <h4>手工新增待办</h4><label className="ah-signal-field">待办内容<input value={text} disabled={blocked} onChange={e=>{if(waitActiveRef.current||reminderBusyRef.current)return;reset();setText(e.target.value);}}/></label>
      <label className="ah-signal-field">截止时间（可选，带时区）<input placeholder="2027-01-03T09:00+08:00" value={due} disabled={blocked} onChange={e=>{if(waitActiveRef.current||reminderBusyRef.current)return;reset();setDue(e.target.value);}}/></label>
      <p>只接受单行文字（最多 1024 UTF-8 字节）。截止可留空；若填写，须带明确时区（例如 2027-01-03T09:00+08:00 或 Z）。已过去的时间会显示为逾期。</p>
      {due&&!parseDue(due)&&<p>截止时间须为真实日期，并且含时区。</p>}
      {pendingAdd()&&<p>有原新增待办结果尚待核对。当前进程不重复新增，先只读核对原编号。</p>}{!availableCapacity()&&<p>本进程回执容量已达上限，为保留未知记录，不开始新确认。</p>}
      <button type="button" disabled={blocked||!addRequest()} onClick={()=>void previewAdd()}>预览新增待办</button>
    </>}
    {existing&&<div className="ah-signal-confirm"><h4>已有相同未完成待办</h4><TodoRecord v={existing}/><p>不重复新增，也不改变原截止时间。</p></div>}
    {review&&<div className="ah-signal-confirm"><h4>{review.kind==="add"?"请核对新增待办":"请核对这条原待办"}</h4><TodoRecord v={review.candidate}/>
      {review.kind==="add"&&due&&<p>你填写的带时区截止：{due}</p>}
      <p>确认期限：{review.p.valid_until}。{review.kind==="add"?"仅新增这条本机待办。":"仅写入实际完成标记时间；原编号、正文、创建时间、截止均不变。"}</p>
      <button type="button" disabled={blocked||instant(review.p.valid_until)!<=nsNow()} onClick={()=>void confirm()}>{review.kind==="add"?"确认新增待办":"确认标记完成"}</button><button type="button" disabled={blocked} onClick={()=>{if(!waitActiveRef.current)setReview(undefined);}}>取消本次待办预览</button>
    </div>}
    {receipt?.record&&<div className="ah-signal-confirm" aria-label="本机待办成功回执"><h4>{receipt.action==="add"?"本机待办已新增":"原待办已标记完成"}</h4>{listProjected?<><p>原编号：{receipt.record.id}</p>{receipt.record.closed_at&&<p>实际完成标记时间：{receipt.record.closed_at}</p>}<p>已按成功回执更新上方本机快照；没有执行工作任务或创建提醒。</p></>:<><TodoRecord v={receipt.record}/><p>本次写入已核对成功，但未能安全形成完整清单，请手动重新读取待办；没有执行工作任务或创建提醒。</p></>}</div>}
    {unresolved.length>0&&<section aria-label="原待办写入待核对"><h4>原待办写入待核对</h4><p>本应用会话保留原编号与必要核对信息；选择仅填写原编号，不自动读取或重试。</p>{unresolved.slice(page*24,(page+1)*24).map(([id,v])=><div key={id}><p>{id} · {v.action==="add"?"新增":"完成"}结果待核对</p><button type="button" aria-label={"选择待核对原待办编号："+id} disabled={blocked} onClick={()=>chooseCold(id)}>选择原待办编号</button></div>)}{pageCount>1&&<><p>共 {unresolved.length} 条待核对，当前第 {page+1} / {pageCount} 页。</p><button type="button" disabled={blocked||page===0} onClick={()=>setPendingPage(page-1)}>上一页待核对待办</button><button type="button" disabled={blocked||page>=pageCount-1} onClick={()=>setPendingPage(page+1)}>下一页待核对待办</button></>}</section>}
    <label className="ah-signal-field">原待办编号（只读核对）<input value={coldID} disabled={blocked} onChange={e=>chooseCold(e.target.value)}/></label>
    <button type="button" disabled={blocked||!itemID.test(coldID)} onClick={()=>void cold()}>只读核对原待办</button>
    {coldResult&&<div className="ah-signal-evidence" aria-label="原待办只读状态"><h4>原待办只读状态</h4><p>原编号：{coldResult.record_id}</p>{coldResult.status==="found"&&coldResult.record?<><TodoRecord v={coldResult.record}/><p>这是当前本机记录，不单独证明先前是哪次操作写入。</p></>:<p>{coldResult.status==="not_found"?"本次未找到原编号，不会重建。":"原记录状态尚未确认，不会重试写入。"}</p>}{attempts.get(coldResult.record_id)?.state==="pending"&&<p>原写入结果仍待核对，不重新确认。{!attempts.get(coldResult.record_id)!.identity.displayable&&!attempts.get(coldResult.record_id)!.identity.identity_digest&&"旧记录缺少完整身份摘要，仅凭元数据不能结算旧写入。"}</p>}</div>}
    {(reminderAvailable||waitActive)&&<NativeTodoReminderPanel selection={list&&reminderRecord?{base_digest:list.base_digest,record:reminderRecord}:undefined} disabled={op.busy} onBusyChange={onReminderBusyChange} onWaitActiveChange={onWaitActiveChange} ackAttempts={ackAttempts} onApplied={onApplied}
      locator={reminderLocator?.serial===forwardedLocator?.serial?forwardedLocator:undefined} onLocatorConsumed={completeLocator} onLocatorHistoryBusy={locatorHistoryBusy}/>}
  </section>;
}
