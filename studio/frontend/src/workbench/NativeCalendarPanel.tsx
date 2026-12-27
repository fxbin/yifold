import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeCalendarList,NativeCalendarItem,NativeCalendarAddRequest,NativeCalendarAddPreview,NativeCalendarCancelRequest,NativeCalendarCancelPreview,NativeCalendarChangeReceipt,NativeCalendarStatusView,NativeCalendarRescheduleRequest,NativeCalendarReschedulePreview,NativeCalendarRescheduleReceipt,NativeCalendarRescheduleStatusView} from "../desktop/types";
import {digest,itemID,line,usePanelOperation} from "./nativeCaptureFields";
import {projectCalendarReceipt} from "./nativeReceiptProjection";

type CalendarIdentity=Pick<NativeCalendarItem,"id"|"text"|"created_at"|"start_at"|"end_at"|"displayable"|"identity_digest">;
type CalendarReschedulePair={original:CalendarIdentity;replacement:CalendarIdentity;reviewedAt:string;validUntil:string};
export type NativeCalendarAttempt={action:"add"|"cancel";state:"pending"|"closed";identity:CalendarIdentity}|{action:"reschedule";state:"pending"|"closed";identity:CalendarIdentity;pair:CalendarReschedulePair};
type Props={calendarAttempts?:Map<string,NativeCalendarAttempt>;disabled?:boolean;onBusyChange?:(busy:boolean)=>void;onApplied?:()=>void};
const NS=1000000n,now=()=>BigInt(Date.now())*NS;
function exact(v:object,fields:string[]){return Object.keys(v).length===fields.length&&Object.keys(v).every(k=>fields.includes(k));}
function parseTime(value:unknown){
  if(typeof value!=="string")return;
  const m=/^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})$/.exec(value);
  if(!m||m[1].startsWith("0000")||m[3]==="-00:00")return;
  const ms=Date.parse(m[1]+"Z");if(!Number.isFinite(ms)||new Date(ms).toISOString().slice(0,19)!==m[1])return;
  const z=m[3],h=z==="Z"?0:Number(z.slice(1,3)),min=z==="Z"?0:Number(z.slice(4,6));
  if(h>23||min>59)return;
  const offset=(h*60+min)*(z.startsWith("-")?-1:1),t=ms-offset*60000,utc=new Date(t).toISOString();
  if(!/^\d{4}-/.test(utc)||utc.startsWith("0000"))return;
  const fraction=(m[2]??"").replace(/0+$/,""),instant=BigInt(t)*NS+BigInt((m[2]??"").padEnd(9,"0"));
  if(instant===-62135596800000000000n)return;
  return {instant,utc:utc.slice(0,19)+(fraction?"."+fraction:"")+"Z"};
}
const at=(v:unknown)=>typeof v==="string"&&v.endsWith("Z")?parseTime(v)?.instant:undefined;
const sameTime=(a:unknown,b:unknown)=>at(a)!==undefined&&at(a)===parseTime(b)?.instant;
const sameIDs=(a:string[],b:string[])=>a.length===b.length&&a.every((x,i)=>x===b[i]);
type CalendarTimes={row:NativeCalendarItem;created:bigint;start:bigint;end:bigint;closed?:bigint};
function validatedTimes(v:NativeCalendarItem):CalendarTimes|undefined{
  if(!v||typeof v.id!=="string"||!itemID.test(v.id)||typeof v.displayable!=="boolean"||typeof v.can_cancel!=="boolean"||v.identity_digest!==undefined&&(typeof v.identity_digest!=="string"||!digest.test(v.identity_digest))||!Array.isArray(v.conflicts)||v.conflicts.length>255||v.conflicts.some((id,i)=>typeof id!=="string"||!itemID.test(id)||id===v.id||i>0&&id<=v.conflicts[i-1])||
    !Object.keys(v).every(k=>["id","text","created_at","start_at","end_at","cancelled_at","state","displayable","can_cancel","conflicts","identity_digest"].includes(k)))return;
  if(v.displayable?!line(v.text,1024):v.text!==undefined&&v.text!=="")return;
  const created=at(v.created_at),start=at(v.start_at),end=at(v.end_at),closed=at(v.cancelled_at);
  if(created===undefined||start===undefined||end===undefined||end<=start)return;
  if(v.state==="cancelled"){
    if(v.can_cancel||closed===undefined||closed<created||v.conflicts.length!==0)return;
  }else if(v.state!=="open"||v.cancelled_at!==undefined||v.can_cancel&&created/NS>BigInt(Date.now()))return;
  return {row:v,created,start,end,closed};
}
function validItem(v:NativeCalendarItem){return validatedTimes(v)!==undefined;}
function expectedConflicts(row:NativeCalendarItem,items:NativeCalendarItem[]){
  if(row.state!=="open")return [];
  const start=at(row.start_at)!,end=at(row.end_at)!;
  return items.filter(i=>i.id!==row.id&&i.state==="open"&&start<at(i.end_at)!&&at(i.start_at)!<end).map(i=>i.id).sort();
}
function ordered(a:CalendarTimes,b:CalendarTimes){
  if(a.row.state!==b.row.state)return a.row.state==="open";
  if(a.row.state==="cancelled"&&a.closed!==b.closed)return a.closed!>b.closed!;
  if(a.start!==b.start)return a.start<b.start;
  if(a.end!==b.end)return a.end<b.end;
  return a.row.id<b.row.id;
}
function validList(v:NativeCalendarList){
  if(!v||!exact(v,["base_digest","status","items"])||!digest.test(v.base_digest)||!["checked","missing"].includes(v.status)||!Array.isArray(v.items)||v.items.length>256||(v.status==="missing"&&v.items.length!==0)||
    new Set(v.items.map(i=>i?.id)).size!==v.items.length)return false;
  const parsed=v.items.map(validatedTimes);
  if(parsed.some(i=>i===undefined))return false;
  const rows=parsed as CalendarTimes[];
  if(!rows.every((r,i)=>i===0||ordered(rows[i-1],r)))return false;
  // Compare each half-open pair once, with already validated nanosecond
  // endpoints. Both reciprocal edges must match the complete received list.
  const edges:string[][]=rows.map(()=>[]);
  for(let i=0;i<rows.length;i++){
    const a=rows[i];if(a.row.state!=="open")continue;
    for(let j=i+1;j<rows.length;j++){
      const b=rows[j];
      if(b.row.state==="open"&&a.start<b.end&&b.start<a.end){
        edges[i].push(b.row.id);edges[j].push(a.row.id);
      }
    }
  }
  return rows.every((r,i)=>sameIDs(r.row.conflicts,edges[i].sort()));
}
function identity(row:NativeCalendarItem):CalendarIdentity{return {id:row.id,text:row.displayable?row.text:undefined,created_at:row.created_at,start_at:row.start_at,end_at:row.end_at,displayable:row.displayable,identity_digest:row.identity_digest};}
function sameOriginal(a:CalendarIdentity,b:CalendarIdentity){
  return a.id===b.id&&a.displayable===b.displayable&&(a.text??"")===(b.text??"")&&sameTime(a.created_at,b.created_at)&&sameTime(a.start_at,b.start_at)&&sameTime(a.end_at,b.end_at)&&(b.identity_digest===undefined||a.identity_digest===b.identity_digest);
}
function proofWindow(reviewed:unknown,until:unknown,base:string,proof:unknown){
  const r=at(reviewed),u=at(until);return r!==undefined&&u!==undefined&&r/NS<=BigInt(Date.now())&&u>now()&&u-r===300000000000n&&typeof proof==="string"&&digest.test(proof)&&proof!==base;
}
type Add={kind:"add";q:NativeCalendarAddRequest;p:NativeCalendarAddPreview;row:NativeCalendarItem};
type Cancel={kind:"cancel";q:NativeCalendarCancelRequest;p:NativeCalendarCancelPreview;row:NativeCalendarItem};
type OrdinaryReview=Add|Cancel;
type Reschedule={kind:"reschedule";q:NativeCalendarRescheduleRequest;p:NativeCalendarReschedulePreview;row:NativeCalendarItem};
type Review=OrdinaryReview|Reschedule;
type RescheduleDraft={row:NativeCalendarItem;start:string;end:string};
const exactDigest=(v:unknown):v is string=>typeof v==="string"&&digest.exec(v)?.[0]===v&&v!=="sha256:"+"0".repeat(64);
const exactID=(v:unknown):v is string=>typeof v==="string"&&itemID.exec(v)?.[0]===v;
function samePairRecord(actual:NativeCalendarItem,expected:CalendarIdentity){
  return validItem(actual)&&exactID(actual.id)&&exactDigest(expected.identity_digest)&&exactDigest(actual.identity_digest)&&actual.identity_digest===expected.identity_digest&&sameOriginal(actual,expected);
}
function rescheduleMatch(p:NativeCalendarReschedulePreview,q:NativeCalendarRescheduleRequest,list:NativeCalendarList){
  const old=list.items.find(i=>i.id===q.record_id);
  if(!p||!old||!exact(p,["base_digest","record_id","replacement_id","status","reviewed_at","valid_until","review_digest","record","candidate"])||
    p.status!=="reviewable"||p.base_digest!==q.base_digest||p.record_id!==q.record_id||!exactID(p.replacement_id)||p.replacement_id===q.record_id||list.items.some(i=>i.id===p.replacement_id)||
    !exactDigest(q.base_digest)||!exactDigest(q.identity_digest)||q.identity_digest!==old.identity_digest||!exactDigest(p.review_digest)||!proofWindow(p.reviewed_at,p.valid_until,q.base_digest,p.review_digest)||
    !p.record||!p.candidate||!samePairRecord(p.record,old)||p.record.state!=="open"||!p.record.can_cancel||!p.record.displayable||old.state!=="open"||!old.can_cancel||!old.displayable||
    !sameIDs(p.record.conflicts,old.conflicts)||at(p.reviewed_at)!<at(old.created_at)!)return false;
  const r=p.candidate;
  return validItem(r)&&exactID(r.id)&&r.id===p.replacement_id&&exactDigest(r.identity_digest)&&r.identity_digest!==q.identity_digest&&r.state==="open"&&r.can_cancel&&r.displayable&&r.text===old.text&&
    sameTime(r.created_at,p.reviewed_at)&&sameTime(r.start_at,q.start_at)&&sameTime(r.end_at,q.end_at)&&
    (!sameTime(old.start_at,q.start_at)||!sameTime(old.end_at,q.end_at))&&sameIDs(r.conflicts,expectedConflicts(r,list.items.filter(i=>i.id!==old.id)));
}
function pairMatch(v:NativeCalendarItem,other:NativeCalendarItem,p:CalendarReschedulePair){
  if(!samePairRecord(v,p.original)||!samePairRecord(other,p.replacement)||v.state!=="cancelled")return false;
  const closed=at(v.cancelled_at),reviewed=at(p.reviewedAt),until=at(p.validUntil);
  return closed!==undefined&&reviewed!==undefined&&until!==undefined&&closed>=reviewed&&closed<until&&closed/NS<=BigInt(Date.now());
}
function rescheduleReceiptMatch(r:NativeCalendarRescheduleReceipt,f:Reschedule,pair:CalendarReschedulePair){
  return !!r&&exact(r,["action","record_id","replacement_id","base_digest","review_digest","status","new_digest","record","replacement"])&&
    r.action==="reschedule"&&r.status==="applied"&&r.record_id===f.q.record_id&&r.replacement_id===f.p.replacement_id&&r.base_digest===f.q.base_digest&&r.review_digest===f.p.review_digest&&
    exactDigest(r.new_digest)&&r.new_digest!==r.base_digest&&r.new_digest!==r.review_digest&&!!r.record&&!!r.replacement&&pairMatch(r.record,r.replacement,pair)&&
    r.replacement.state==="open"&&r.replacement.can_cancel&&sameIDs(r.replacement.conflicts,f.p.candidate.conflicts);
}
function addMatch(p:NativeCalendarAddPreview,q:NativeCalendarAddRequest,list:NativeCalendarList){
  if(!p||p.base_digest!==q.base_digest||typeof p.record_id!=="string"||!itemID.test(p.record_id))return false;
  const common=["base_digest","status","record_id"];
  if(p.status==="existing"){
    const r=p.existing,old=list.items.find(i=>i.id===p.record_id);
    return exact(p,[...common,"existing"])&&!!r&&!!old&&validItem(r)&&sameOriginal(r,old)&&r.state==="open"&&old.state==="open"&&r.displayable&&r.text===q.text&&sameTime(r.start_at,q.start_at)&&sameTime(r.end_at,q.end_at)&&sameIDs(r.conflicts,old.conflicts);
  }
  const r=p.candidate;
  return p.status==="reviewable"&&exact(p,[...common,"created_at","valid_until","review_digest","candidate"])&&!!r&&validItem(r)&&r.state==="open"&&r.can_cancel&&r.displayable&&r.id===p.record_id&&!list.items.some(i=>i.id===r.id)&&
    r.text===q.text&&sameTime(r.start_at,q.start_at)&&sameTime(r.end_at,q.end_at)&&sameTime(r.created_at,p.created_at)&&proofWindow(p.created_at,p.valid_until,q.base_digest,p.review_digest)&&sameIDs(r.conflicts,expectedConflicts(r,list.items));
}
function cancelMatch(p:NativeCalendarCancelPreview,q:NativeCalendarCancelRequest,s:NativeCalendarItem){
  if(!p||p.base_digest!==q.base_digest||p.record_id!==q.record_id||!validItem(p.record)||p.record.id!==q.record_id||!sameOriginal(p.record,s))return false;
  const common=["base_digest","record_id","status","record"];
  if(p.status==="existing")return exact(p,common)&&p.record.state==="cancelled"&&s.state==="cancelled"&&sameTime(p.record.cancelled_at,s.cancelled_at);
  return p.status==="reviewable"&&exact(p,[...common,"reviewed_at","valid_until","review_digest"])&&p.record.state==="open"&&p.record.can_cancel&&s.state==="open"&&s.can_cancel&&sameIDs(p.record.conflicts,s.conflicts)&&at(p.reviewed_at)!>=at(s.created_at)!&&proofWindow(p.reviewed_at,p.valid_until,q.base_digest,p.review_digest);
}
function receiptMatch(r:NativeCalendarChangeReceipt,f:OrdinaryReview){
  if(!r||!exact(r,["action","record_id","base_digest","review_digest","status","new_digest","record"])||r.status!=="applied"||r.action!==f.kind||r.record_id!==f.row.id||r.base_digest!==f.q.base_digest||r.review_digest!==f.p.review_digest||!r.new_digest||!digest.test(r.new_digest)||r.new_digest===r.base_digest||r.new_digest===r.review_digest||!r.record||!validItem(r.record)||!sameOriginal(r.record,f.row))return false;
  if(f.kind==="add")return r.record.state==="open"&&r.record.can_cancel&&sameIDs(r.record.conflicts,f.row.conflicts);
  const closed=at(r.record.cancelled_at);
  return r.record.state==="cancelled"&&closed!==undefined&&closed>=at(f.p.reviewed_at)!&&closed<at(f.p.valid_until)!&&closed/NS<=BigInt(Date.now());
}
function CalendarRecord({v}:{v:NativeCalendarItem}){
  return <dl><dt>原日程编号 / 状态</dt><dd>{v.id} · {v.state==="cancelled"?"已取消":"未取消"}</dd><dt>日程内容</dt><dd>{v.displayable?v.text:"原文不能安全展示，仅保留元数据。"}</dd>
    <dt>绝对开始 / 结束（UTC）</dt><dd>{v.start_at}<br/>{v.end_at}</dd><dt>原创建时间</dt><dd>{v.created_at}</dd>{v.cancelled_at&&<><dt>实际取消时间</dt><dd>{v.cancelled_at}</dd></>}
    {v.state==="open"&&at(v.end_at)!<=now()&&<><dt>时间状态</dt><dd>已过结束时间（记录仍未取消）</dd></>}
    {v.conflicts.length>0&&<><dt>时间重叠提示（不阻止手工登记）</dt><dd>{v.conflicts.map(id=><div key={id}>{id}</div>)}仅提示本机原日程时间重叠，不会修改其他记录或自动调度。</dd></>}
  </dl>;
}
export default function NativeCalendarPanel({calendarAttempts,disabled=false,onBusyChange,onApplied}:Props={}){
  const ownAttempts=useRef<Map<string,NativeCalendarAttempt>>(new Map()),attempts=calendarAttempts??ownAttempts.current,op=usePanelOperation();
  const [list,setList]=useState<NativeCalendarList>(),[text,setText]=useState(""),[startAt,setStartAt]=useState(""),[endAt,setEndAt]=useState(""),[review,setReview]=useState<Review>(),[consent,setConsent]=useState(false),[existing,setExisting]=useState<NativeCalendarItem>(),[receipt,setReceipt]=useState<NativeCalendarChangeReceipt>(),[error,setError]=useState(""),[coldID,setColdID]=useState(""),[coldResult,setColdResult]=useState<NativeCalendarStatusView>(),[clock,setClock]=useState(0),[pendingPage,setPendingPage]=useState(0);
  const [projectedBase,setProjectedBase]=useState<string>();
  const [rescheduleDraft,setRescheduleDraft]=useState<RescheduleDraft>(),[rescheduleReceipt,setRescheduleReceipt]=useState<NativeCalendarRescheduleReceipt>();
  const [pairOriginal,setPairOriginal]=useState(""),[pairReplacement,setPairReplacement]=useState(""),[pairResult,setPairResult]=useState<NativeCalendarRescheduleStatusView>();
  const rescheduleAvailable=desktop.nativePersonalCalendarRescheduleAvailable?.()===true;
  const locked=disabled||op.busy;
  const deadline=Date.parse(review?.p.valid_until??"");
  useEffect(()=>{if(deadline>Date.now()){const timer=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,deadline-Date.now()+1)));return()=>clearTimeout(timer);}},[deadline,clock]);
  function begin(){if(disabled)return;const t=op.start();if(t!==undefined)onBusyChange?.(true);return t;}
  function finish(t:number){if(op.current(t)){onBusyChange?.(false);op.finish(t);}}
  function clearReview(){setReview(undefined);setConsent(false);setExisting(undefined);setReceipt(undefined);setRescheduleReceipt(undefined);setError("");}
  function reset(){clearReview();setRescheduleDraft(undefined);setPairResult(undefined);}
  function chooseCold(id:string){if(locked)return;setColdID(id);setColdResult(undefined);reset();}
  async function read(){
    const t=begin();if(t===undefined)return;reset();setList(undefined);setProjectedBase(undefined);setColdResult(undefined);
    try{const v=await desktop.listPersonalCalendarNative();if(!op.current(t))return;if(!validList(v))throw Error();setList(v);}
    catch{if(op.current(t))setError("本机日程列表无法核对；不能视为没有日程。");}finally{finish(t);}
  }
  const pendingAdd=()=>Array.from(attempts.values()).some(a=>a.action==="add"&&a.state==="pending");
  const pendingPair=()=>Array.from(attempts.values()).some(a=>a.action==="reschedule"&&a.state==="pending");
  const pendingNew=()=>pendingAdd()||pendingPair();
  const availableCapacity=(id?:string)=>id!==undefined&&attempts.has(id)||attempts.size<1024;
  function addRequest():NativeCalendarAddRequest|undefined{
    const a=parseTime(startAt),b=parseTime(endAt);
    if(!list||pendingNew()||!availableCapacity()||!line(text,1024)||!a||!b||b.instant<=a.instant)return;
    return {base_digest:list.base_digest,text,start_at:a.utc,end_at:b.utc};
  }
  function canCancel(row:NativeCalendarItem){
    const old=attempts.get(row.id);
    return row.state==="open"&&row.can_cancel&&availableCapacity(row.id)&&old?.state!=="pending"&&old?.action!=="cancel"&&!(old?.action==="reschedule"&&old.pair.original.id===row.id)&&(!old||sameOriginal(row,old.identity));
  }
  const pairCapacity=(id:string)=>attempts.size+(attempts.has(id)?1:2)<=1024;
  function canReschedule(row:NativeCalendarItem){
    return rescheduleAvailable&&row.displayable&&exactDigest(row.identity_digest)&&canCancel(row)&&!!list&&list.items.length<256&&pairCapacity(row.id);
  }
  function chooseReschedule(row:NativeCalendarItem){
    if(locked||!list?.items.includes(row)||!canReschedule(row))return;
    reset();setRescheduleDraft({row,start:row.start_at,end:row.end_at});
  }
  function editReschedule(k:"start"|"end",value:string){
    if(locked||!rescheduleDraft)return;clearReview();setRescheduleDraft({...rescheduleDraft,[k]:value});
  }
  function rescheduleRequest():NativeCalendarRescheduleRequest|undefined{
    const d=rescheduleDraft,a=parseTime(d?.start),b=parseTime(d?.end);
    if(!list||!d||!list.items.includes(d.row)||!canReschedule(d.row)||!exactDigest(d.row.identity_digest)||!a||!b||b.instant<=a.instant||
      (sameTime(d.row.start_at,a.utc)&&sameTime(d.row.end_at,b.utc)))return;
    return {base_digest:list.base_digest,record_id:d.row.id,identity_digest:d.row.identity_digest,start_at:a.utc,end_at:b.utc};
  }
  async function previewReschedule(){
    const q=rescheduleRequest(),s=list;if(!q||!s||!rescheduleAvailable)return;const t=begin();if(t===undefined)return;clearReview();
    try{const p=await desktop.previewPersonalCalendarRescheduleNative(q);if(!op.current(t))return;
      if(!rescheduleMatch(p,q,s)||attempts.has(p.replacement_id))throw Error();setReview({kind:"reschedule",q,p,row:p.record});}
    catch{if(op.current(t)){setList(undefined);setRescheduleDraft(undefined);setError("改期预览无法核对，请重新读取当前日程。未改期。");}}
    finally{finish(t);}
  }
  function reservePair(pair:CalendarReschedulePair,state:"pending"|"closed"){
    attempts.set(pair.original.id,{action:"reschedule",state,identity:pair.original,pair});
    attempts.set(pair.replacement.id,{action:"reschedule",state,identity:pair.replacement,pair});
  }
  async function confirmReschedule(f:Reschedule){
    if(!list||!consent||!rescheduleAvailable||f.q.base_digest!==list.base_digest||!rescheduleMatch(f.p,f.q,list)||attempts.has(f.p.replacement_id)||!pairCapacity(f.q.record_id))return;
    const s=list.items.find(i=>i.id===f.q.record_id),current=rescheduleRequest();
    if(!s||!canReschedule(s)||!current||current.record_id!==f.q.record_id||current.start_at!==f.q.start_at||current.end_at!==f.q.end_at||current.identity_digest!==f.q.identity_digest)return;
    const t=begin();if(t===undefined)return;
    const pair:CalendarReschedulePair={original:identity(f.p.record),replacement:identity(f.p.candidate),reviewedAt:f.p.reviewed_at,validUntil:f.p.valid_until};
    reservePair(pair,"pending");reset();setList(undefined);setProjectedBase(undefined);setColdID(f.q.record_id);setColdResult(undefined);setPairOriginal(f.q.record_id);setPairReplacement(f.p.replacement_id);
    try{
      const r=await desktop.confirmPersonalCalendarRescheduleNative({...f.q,replacement_id:f.p.replacement_id,reviewed_at:f.p.reviewed_at,valid_until:f.p.valid_until,review_digest:f.p.review_digest,allow_local_calendar:true});
      if(!op.current(t))return;
      if(!r||r.action!=="reschedule"||r.record_id!==pair.original.id||r.replacement_id!==pair.replacement.id||r.base_digest!==f.q.base_digest||r.review_digest!==f.p.review_digest)throw Error();
      if(r.status==="unconfirmed"&&exact(r,["action","record_id","replacement_id","base_digest","review_digest","status"])){setError("原改期结果尚未确认；只读核对原编号与替代编号，不会重复确认。");return;}
      if(!rescheduleReceiptMatch(r,f,pair))throw Error();
      reservePair(pair,"closed");setRescheduleReceipt(r);
      try{onApplied?.();}catch{/* 两条原回执已确认；摘要通知不改变事实。 */}
    }catch{if(op.current(t))setError("原改期结果无法核对；保留两个原编号，只读核对，不会重复确认。");}
    finally{finish(t);}
  }
  function choosePair(original:string,replacement:string){
    if(locked)return;reset();setPairOriginal(original);setPairReplacement(replacement);setPairResult(undefined);setColdResult(undefined);
  }
  function knownPair(){
    const old=attempts.get(pairOriginal),next=attempts.get(pairReplacement);
    const pair=old?.action==="reschedule"?old.pair:next?.action==="reschedule"?next.pair:undefined;
    if(!pair)return;
    return pair.original.id===pairOriginal&&pair.replacement.id===pairReplacement?pair:undefined;
  }
  function canColdPair(){
    if(!rescheduleAvailable||!exactID(pairOriginal)||!exactID(pairReplacement)||pairOriginal===pairReplacement)return false;
    const old=attempts.get(pairOriginal),next=attempts.get(pairReplacement);
    // 若已有未知的一对，不得通过带错另一个编号来冒认原对；未见过的手输编号仍支持只读。
    return !(old?.action==="reschedule"&&old.state==="pending"||next?.action==="reschedule"&&next.state==="pending")||!!knownPair();
  }
  async function coldPair(){
    if(!canColdPair())return;const t=begin();if(t===undefined)return;
    const record_id=pairOriginal,replacement_id=pairReplacement,pair=knownPair();reset();setList(undefined);setProjectedBase(undefined);setColdResult(undefined);
    try{const v=await desktop.readPersonalCalendarRescheduleStatusNative({record_id,replacement_id});if(!op.current(t))return;
      if(!v||v.record_id!==record_id||v.replacement_id!==replacement_id)throw Error();
      const common=["record_id","replacement_id","status"];
      if(v.status==="unconfirmed"){if(!exact(v,common))throw Error();}
      else if(v.status==="checked"){
        const fields=[...common,"base_digest",...(v.record?["record"]:[]),...(v.replacement?["replacement"]:[])];
        if(!exact(v,fields)||!exactDigest(v.base_digest)||v.record&&(!validItem(v.record)||v.record.id!==record_id)||v.replacement&&(!validItem(v.replacement)||v.replacement.id!==replacement_id))throw Error();
        const old=attempts.get(record_id),next=attempts.get(replacement_id);
        if(pair&&old?.action==="reschedule"&&next?.action==="reschedule"&&old.state==="pending"&&next.state==="pending"&&v.record&&v.replacement&&pairMatch(v.record,v.replacement,pair))reservePair(pair,"closed");
      }else throw Error();
      setPairResult(v);
    }catch{if(op.current(t))setError("无法同时核对原日程与替代日程；保留未知，不重新确认。");}
    finally{finish(t);}
  }
  async function previewAdd(){
    const q=addRequest(),s=list;if(!q||!s)return;const t=begin();if(t===undefined)return;reset();
    try{const p=await desktop.previewPersonalCalendarAddNative(q);if(!op.current(t))return;if(!addMatch(p,q,s))throw Error();
      if(p.status==="existing"){setExisting(p.existing);return;}if(attempts.has(p.record_id))throw Error();setReview({kind:"add",q,p,row:p.candidate!});}
    catch{if(op.current(t)){setList(undefined);setError("新增日程预览无法核对，请重新读取当前本机日程。未新增。");}}
    finally{finish(t);}
  }
  async function previewCancel(row:NativeCalendarItem){
    if(!list||!list.items.includes(row)||!canCancel(row))return;
    const q={base_digest:list.base_digest,record_id:row.id},t=begin();if(t===undefined)return;reset();
    try{const p=await desktop.previewPersonalCalendarCancelNative(q);if(!op.current(t))return;if(!cancelMatch(p,q,row))throw Error();
      if(p.status==="existing"){setExisting(p.record);return;}setReview({kind:"cancel",q,p,row:p.record});}
    catch{if(op.current(t)){setList(undefined);setError("取消日程预览无法核对，请重新读取当前日程。未取消。");}}
    finally{finish(t);}
  }
  async function confirm(){
    const f=review;if(!f||!consent||!list||f.q.base_digest!==list.base_digest||at(f.p.valid_until)!<=now())return;
    if(f.kind==="reschedule"){await confirmReschedule(f);return;}
    const old=list.items.find(i=>i.id===f.row.id);
    if(f.kind==="add"?pendingNew()||!availableCapacity()||attempts.has(f.row.id)||!addMatch(f.p,f.q,list):!old||!canCancel(old)||!cancelMatch(f.p,f.q,old))return;
    const before=list,t=begin();if(t===undefined)return;attempts.set(f.row.id,{action:f.kind,state:"pending",identity:identity(f.row)});reset();setList(undefined);setProjectedBase(undefined);setColdID(f.row.id);setColdResult(undefined);
    try{const r=f.kind==="add"?await desktop.confirmPersonalCalendarAddNative({...f.q,record_id:f.p.record_id,created_at:f.p.created_at!,valid_until:f.p.valid_until!,review_digest:f.p.review_digest!,allow_local_calendar:true}):await desktop.confirmPersonalCalendarCancelNative({...f.q,reviewed_at:f.p.reviewed_at!,valid_until:f.p.valid_until!,review_digest:f.p.review_digest!,allow_local_calendar:true});
      if(!op.current(t))return;
      if(!r||r.action!==f.kind||r.record_id!==f.row.id||r.base_digest!==f.q.base_digest||r.review_digest!==f.p.review_digest)throw Error();
      if(r.status==="unconfirmed"&&exact(r,["action","record_id","base_digest","review_digest","status"])){setError("本次写入结果尚未确认；只读核对原日程编号，不会重复确认。");return;}
      if(!receiptMatch(r,f))throw Error();attempts.set(f.row.id,{action:f.kind,state:"closed",identity:identity(f.row)});setReceipt(r);
      // A verified applied receipt is settled even if the optional display projection is unsafe.
      try{const projected=projectCalendarReceipt(before,r);if(projected&&validList(projected)){setList(projected);setProjectedBase(projected.base_digest);}}catch{/* 保留已核对成功回执，仅手动重新读取完整清单。 */}
      if(f.kind==="add"){setText("");setStartAt("");setEndAt("");}
      // The fixed local summary notification cannot change this settled receipt.
      try{onApplied?.();}catch{/* 本次写入已确认；父摘要通知失败不改变回执。 */}
    }catch{if(op.current(t))setError("本次日程写入结果无法核对；保留原编号，只读核对，不会重复确认。");}
    finally{finish(t);}
  }
  async function cold(){
    if(!itemID.test(coldID))return;
    const t=begin();if(t===undefined)return;const original=coldID;reset();setColdResult(undefined);setList(undefined);setProjectedBase(undefined);
    try{const v=await desktop.readPersonalCalendarStatusNative(original);if(!op.current(t))return;
      if(!v||v.record_id!==original)throw Error();
      if(v.status==="found"){
        if(!exact(v,["record_id","status","base_digest","record"])||!v.base_digest||!digest.test(v.base_digest)||!v.record||!validItem(v.record)||v.record.id!==original)throw Error();
        const prior=attempts.get(original);
        if(prior&&(!prior.identity||!sameOriginal(v.record,prior.identity)||prior.action==="cancel"&&prior.state==="closed"&&v.record.state==="open"))throw Error();
        if(prior?.action!=="reschedule"&&prior?.state==="pending"&&(prior.identity.displayable||prior.identity.identity_digest!==undefined)&&(prior.action==="add"||v.record.state==="cancelled"))attempts.set(original,{...prior,state:"closed"});
      }else if(v.status==="not_found"){
        if(!exact(v,["record_id","status","base_digest"])||!v.base_digest||!digest.test(v.base_digest))throw Error();
      }else if(v.status==="unconfirmed"){
        if(!exact(v,["record_id","status"]))throw Error();
      }else throw Error();setColdResult(v);
    }catch{if(op.current(t))setError("无法核对原日程编号；不能判断为存在、已取消或不存在。");}
    finally{finish(t);}
  }
  const open=list?.items.filter(i=>i.state==="open")??[],cancelled=list?.items.filter(i=>i.state==="cancelled")??[],unresolved=Array.from(attempts.entries()).filter(([id,v])=>v.state==="pending"&&(v.action!=="reschedule"||v.pair.original.id===id));
  const pageCount=Math.max(1,Math.ceil(unresolved.length/24)),page=Math.min(pendingPage,pageCount-1);
  const a=parseTime(startAt),b=parseTime(endAt);
  const pairPending=knownPair()&&attempts.get(pairOriginal)?.state==="pending";
  return <section className="ah-signal-evidence" aria-label="本机手工日程" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h3>本机手工日程</h3><p>固定本机日程整理助手的日程记录。明确新增、取消或原子改期；取消只记录本机实际取消时间，保留原编号和历史。不自动调度、创建提醒、调用模型或同步外部日历。</p>
    <button type="button" disabled={locked} onClick={()=>void read()}>{list?"重新读取本机日程":"读取本机日程"}</button>
    {op.busy&&<p role="status">正在核对本机日程…</p>}{error&&<p role="alert">{error}</p>}
    {list&&<><p>{list.status==="missing"?"本机日程清单尚未创建。":projectedBase===list.base_digest?"日程清单依据已核写入回执更新（不是实时读取）。":"本机日程已核对。"} 未取消 {open.length} 条；已取消 {cancelled.length} 条。</p>
      <h4>未取消日程</h4>{open.length?open.map(row=><div key={row.id} className="ah-signal-evidence"><CalendarRecord v={row}/><button type="button" aria-label={"预览取消日程："+row.id} disabled={locked||!canCancel(row)} onClick={()=>void previewCancel(row)}>预览取消日程</button>{rescheduleAvailable&&row.displayable&&exactDigest(row.identity_digest)&&<button type="button" aria-label={"选择改期日程："+row.id} disabled={locked||!canReschedule(row)} onClick={()=>chooseReschedule(row)}>选择改期</button>}</div>):<p>当前无未取消日程。</p>}
      {rescheduleDraft&&rescheduleAvailable&&<div className="ah-signal-confirm"><h4>原日程改期（标题保持不变）</h4><CalendarRecord v={rescheduleDraft.row}/>
        <label className="ah-signal-field">改期开始时间（带时区）<input value={rescheduleDraft.start} disabled={locked} onChange={e=>editReschedule("start",e.target.value)}/></label>
        <label className="ah-signal-field">改期结束时间（带时区）<input value={rescheduleDraft.end} disabled={locked} onChange={e=>editReschedule("end",e.target.value)}/></label>
        <p>原记录保留历史；改期必须实际改变起止、绝对结束严格晚于开始。预览展示新的重叠提示，不自动调整其他日程。</p>
        <button type="button" disabled={locked||!rescheduleRequest()} onClick={()=>void previewReschedule()}>预览原日程改期</button><button type="button" disabled={locked} onClick={reset}>取消改期选择</button>
      </div>}
      <details><summary>已取消历史（{cancelled.length}）</summary>{cancelled.map(row=><CalendarRecord key={row.id} v={row}/>)}</details>
      <h4>手工新增日程</h4><label className="ah-signal-field">日程内容<input value={text} disabled={locked} onChange={e=>{reset();setText(e.target.value);}}/></label>
      <label className="ah-signal-field">开始时间（带时区）<input placeholder="2027-01-03T09:00:00+08:00" value={startAt} disabled={locked} onChange={e=>{reset();setStartAt(e.target.value);}}/></label>
      <label className="ah-signal-field">结束时间（带时区）<input placeholder="2027-01-03T10:00:00+08:00" value={endAt} disabled={locked} onChange={e=>{reset();setEndAt(e.target.value);}}/></label>
      <p>单行文字最多1024 UTF-8字节。起止均须真实日期、时分秒与明确时区（Z 或 ±HH:MM），结束必须严格晚于开始；允许跨天或记录过去的日期。时间重叠仅提示。</p>
      {(startAt&&!a||endAt&&!b)&&<p>起止时间须为真实日期并含明确时区，拒绝未知时区 -00:00。</p>}
      {a&&b&&b.instant<=a.instant&&<p>结束时间必须严格晚于开始时间（按绝对时间比较）。</p>}
      {pendingAdd()&&<p>有原新增日程结果尚待核对。当前进程不重复新增，先只读核对原编号。</p>}{pendingPair()&&<p>有原改期结果待核对。当前进程禁止新增及操作这两个原编号；先只读同时核对原日程与替代日程。</p>}
      {!availableCapacity()&&<p>本进程回执容量已达上限，为保留未知记录，不开始新确认。</p>}
      <button type="button" disabled={locked||!addRequest()} onClick={()=>void previewAdd()}>预览新增日程</button>
    </>}
    {existing&&<div className="ah-signal-confirm"><h4>{existing.state==="cancelled"?"原日程已取消":"已有相同未取消日程"}</h4><CalendarRecord v={existing}/><p>不会重复写入或改变原起止时间。</p></div>}
    {review&&review.kind!=="reschedule"&&<div className="ah-signal-confirm"><h4>{review.kind==="add"?"请核对新增日程":"请核对这条原日程"}</h4><CalendarRecord v={review.row}/>
      {review.kind==="add"&&<p>你填写的起止时间：{startAt}<br/>{endAt}</p>}
      <p>确认期限：{review.p.valid_until}。{review.kind==="add"?"仅新增这一条本机日程。":"仅写入实际取消时间；原正文、编号、创建和起止不变。"}</p>
      <label style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" checked={consent} disabled={locked} onChange={e=>setConsent(e.target.checked)}/>{review.kind==="add"?"同意仅新增这条本机日程":"同意仅取消这条原本机日程"}</label>
      <button type="button" disabled={locked||!consent||at(review.p.valid_until)!<=now()} onClick={()=>void confirm()}>{review.kind==="add"?"确认新增日程":"确认取消日程"}</button><button type="button" disabled={locked} onClick={reset}>取消本次日程预览</button>
    </div>}
    {review?.kind==="reschedule"&&<div className="ah-signal-confirm"><h4>请核对原日程与替代日程</h4><h5>原未取消日程</h5><CalendarRecord v={review.p.record}/><h5>拟替代日程（原编号保留历史）</h5><CalendarRecord v={review.p.candidate}/>
      <p>确认期限：{review.p.valid_until}。只在同一次本机原子写入中取消原日程并新增此同标题替代日程，不另行取消或新增，不触发提醒、模型或外部同步。</p>
      <label style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" style={{width:"auto"}} checked={consent} disabled={locked} onChange={e=>setConsent(e.target.checked)}/>同意只将此原日程原子改期为上述替代日程</label>
      <button type="button" disabled={locked||!consent||at(review.p.valid_until)!<=now()} onClick={()=>void confirm()}>确认原日程改期</button><button type="button" disabled={locked} onClick={reset}>取消本次日程预览</button>
    </div>}
    {rescheduleReceipt?.status==="applied"&&rescheduleReceipt.record&&rescheduleReceipt.replacement&&<div className="ah-signal-confirm"><h4>原日程改期已核对应用</h4><h5>已取消的原日程</h5><CalendarRecord v={rescheduleReceipt.record}/><h5>新增的替代日程</h5><CalendarRecord v={rescheduleReceipt.replacement}/><p>两条回执已确认。请手动重新读取完整日程；没有触发提醒或外部同步。</p></div>}
    {receipt?.record&&<div className="ah-signal-confirm"><h4>{receipt.action==="add"?"本机日程已新增":"原本机日程已取消"}</h4><CalendarRecord v={receipt.record}/><p>{list&&projectedBase===list.base_digest?"当前清单由本次已核对回执更新，并非实时读取；可继续明确操作，或手动重新读取。":"日程已应用，当前清单未能安全更新，请手动重新读取。"}没有触发提醒或同步外部日历。</p></div>}
    {unresolved.length>0&&<div><h4>原日程写入待核对</h4><p>本应用会话保留原编号与必要核对信息；选择仅填写原编号，不自动读取或重试。</p>{unresolved.slice(page*24,(page+1)*24).map(([id,v])=><div key={id}>{v.action==="reschedule"?<><p>{v.pair.original.id} → {v.pair.replacement.id} · 改期结果待核对</p><button type="button" aria-label={"选择待核对原改期："+id} disabled={locked||!rescheduleAvailable} onClick={()=>choosePair(v.pair.original.id,v.pair.replacement.id)}>选择原改期两编号</button></>:<><p>{id} · {v.action==="add"?"新增":"取消"}结果待核对</p><button type="button" aria-label={"选择待核对原日程编号："+id} disabled={locked} onClick={()=>chooseCold(id)}>选择原日程编号</button></>}</div>)}{pageCount>1&&<><p>共 {unresolved.length} 条待核对，当前第 {page+1} / {pageCount} 页。</p><button type="button" disabled={locked||page===0} onClick={()=>setPendingPage(page-1)}>上一页待核对日程</button><button type="button" disabled={locked||page>=pageCount-1} onClick={()=>setPendingPage(page+1)}>下一页待核对日程</button></>}</div>}
    {rescheduleAvailable&&<div className="ah-signal-evidence" aria-label="原改期两编号只读核对"><h4>原改期两编号只读核对</h4><p>同一次明确读取同时核对原日程与替代日程，不据此归因先前写入，不自动重新确认。缺任一记录、身份不符或结果未知时不释放原改期限制。</p>
      <label className="ah-signal-field">改期原日程编号<input value={pairOriginal} disabled={locked} onChange={e=>choosePair(e.target.value,pairReplacement)}/></label>
      <label className="ah-signal-field">改期替代日程编号<input value={pairReplacement} disabled={locked} onChange={e=>choosePair(pairOriginal,e.target.value)}/></label>
      <button type="button" disabled={locked||!canColdPair()} onClick={()=>void coldPair()}>只读同时核对原改期</button>
      {pairResult&&<div className="ah-signal-confirm" aria-label="原改期当前状态"><p>原号：{pairResult.record_id}<br/>替代号：{pairResult.replacement_id}</p>
        {pairResult.status==="checked"?<><h5>当前原日程</h5>{pairResult.record?<CalendarRecord v={pairResult.record}/>:<p>本次未找到原日程。</p>}<h5>当前替代日程</h5>{pairResult.replacement?<CalendarRecord v={pairResult.replacement}/>:<p>本次未找到替代日程。</p>}<p>以上仅为同一次本机当前核对，不能归因先前写入。</p></>:<p>原改期当前状态尚未确认。</p>}
        {pairPending&&<p>原改期结果仍待核对，不重复确认。</p>}
      </div>}
    </div>}
    <label className="ah-signal-field">原日程编号（只读核对）<input value={coldID} disabled={locked} onChange={e=>chooseCold(e.target.value)}/></label>
    <button type="button" disabled={locked||!itemID.test(coldID)} onClick={()=>void cold()}>只读核对原日程</button>
    {coldResult&&<section className="ah-signal-evidence" aria-label="原日程只读状态"><h4>原日程只读状态</h4><p>原编号：{coldResult.record_id}</p>{coldResult.status==="found"&&coldResult.record?<><CalendarRecord v={coldResult.record}/><p>这是当前本机记录，不单独证明先前是哪次操作写入。</p></>:<p>{coldResult.status==="not_found"?"本次未找到原编号；不会重建或推断先前写入未执行。":"原日程状态尚未确认，不会重复写入。"}</p>}{attempts.get(coldResult.record_id)?.state==="pending"&&<p>原写入结果仍未知；不重新确认。{!attempts.get(coldResult.record_id)!.identity.displayable&&!attempts.get(coldResult.record_id)!.identity.identity_digest&&"旧记录缺少完整身份摘要，仅凭元数据不能结算旧写入。"}</p>}</section>}
  </section>;
}
