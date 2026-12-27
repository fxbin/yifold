// Only derives a local list snapshot after an already verified applied receipt.
// It neither calls the bridge nor refreshes the separate Today projection.
import type {NativeCalendarChangeReceipt,NativeCalendarItem,NativeCalendarList,NativeTodoChangeReceipt,NativeTodoItem,NativeTodoList} from "../desktop/types";

const idPattern=/^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const digestPattern=/^sha256:[0-9a-f]{64}$/;
const NS=1000000n;

function instant(v:unknown):bigint|undefined{
  if(typeof v!=="string")return;
  const m=/^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})$/.exec(v);
  if(!m||m[1].startsWith("0000")||m[3]==="-00:00")return;
  const n=Date.parse(m[1]+"Z");
  if(!Number.isFinite(n)||new Date(n).toISOString().slice(0,19)!==m[1])return;
  const zone=m[3],h=zone==="Z"?0:Number(zone.slice(1,3)),min=zone==="Z"?0:Number(zone.slice(4,6));
  if(h>23||min>59)return;
  const ms=n-(h*60+min)*(zone.startsWith("-")?-1:1)*60000,year=new Date(ms).getUTCFullYear();
  if(year<1||year>9999)return;
  return BigInt(ms)*NS+BigInt((m[2]??"").padEnd(9,"0"));
}
function sameTime(a:unknown,b:unknown){return a===undefined||b===undefined?a===b:instant(a)!==undefined&&instant(a)===instant(b);}
function cmp(a:unknown,b:unknown){const l=instant(a)!,r=instant(b)!;return l<r?-1:l>r?1:0;}
function strCmp(a:string,b:string){return a<b?-1:a>b?1:0;}
function validDigest(v:unknown):v is string{return typeof v==="string"&&digestPattern.test(v);}
function validID(v:unknown):v is string{return typeof v==="string"&&idPattern.test(v);}
function unique<T extends {id:string}>(items:T[]){return items.length<=256&&items.every(v=>!!v&&validID(v.id))&&new Set(items.map(v=>v.id)).size===items.length;}
function validAnchor(before:{base_digest:string;status:string;items:{id:string}[]},r:{status:string;base_digest:string;new_digest?:string;review_digest:string;record_id:string}){
  return (before.status==="checked"||before.status==="missing"&&before.items.length===0)&&unique(before.items)&&validDigest(before.base_digest)&&r.status==="applied"&&r.base_digest===before.base_digest&&validDigest(r.review_digest)&&r.review_digest!==r.base_digest&&validDigest(r.new_digest)&&r.new_digest!==r.base_digest&&r.new_digest!==r.review_digest&&validID(r.record_id);
}
function immutableTodo(a:NativeTodoItem,b:NativeTodoItem){
  return a.id===b.id&&a.displayable===b.displayable&&a.text===b.text&&sameTime(a.created_at,b.created_at)&&sameTime(a.due_at,b.due_at)&&
    (b.identity_digest!==undefined?a.identity_digest===b.identity_digest&&validDigest(b.identity_digest):b.displayable);
}
function todoTimeOK(v:NativeTodoItem){
  return instant(v.created_at)!==undefined&&(v.due_at===undefined||instant(v.due_at)!==undefined)&&
    (v.state==="open"?v.closed_at===undefined:v.state==="closed"&&instant(v.closed_at)!==undefined&&!v.can_complete&&cmp(v.closed_at,v.created_at)>=0);
}
function todoSort(a:NativeTodoItem,b:NativeTodoItem){
  if(a.state!==b.state)return a.state==="open"?-1:1;
  if(a.state==="open"){
    if((a.due_at===undefined)!==(b.due_at===undefined))return a.due_at===undefined?1:-1;
    if(a.due_at!==undefined&&b.due_at!==undefined){const due=cmp(a.due_at,b.due_at);if(due)return due;}
  }else{const closed=cmp(b.closed_at,a.closed_at);if(closed)return closed;}
  return cmp(b.created_at,a.created_at)||strCmp(a.id,b.id);
}

/**
 * Caller must first validate the receipt against its original preview/request.
 * Returns a snapshot at the confirmed write, not a fresh observation of other rows.
 */
export function projectTodoReceipt(before:NativeTodoList,r:NativeTodoChangeReceipt):NativeTodoList|undefined{
  const record=r.record;
  if(!validAnchor(before,r)||!record||record.id!==r.record_id||!todoTimeOK(record)||!before.items.every(todoTimeOK))return;
  const old=before.items.find(v=>v.id===record.id);
  if(r.action==="add"){
    if(old||record.state!=="open"||!record.displayable||!record.can_complete||before.items.length>=256)return;
  }else if(r.action==="complete"){
    if(!old||old.state!=="open"||record.state!=="closed"||!immutableTodo(record,old))return;
  }else return;
  const now=BigInt(Date.now())*NS;
  // Do not infer a newly available capability from elapsed time. A rollback
  // may only make a previously observed capability more restrictive.
  const rows=(old?before.items.map(v=>v.id===record.id?record:v):[...before.items,record]).map(v=>({...v,can_complete:v.state==="open"&&v.can_complete&&instant(v.created_at)!<=now}));
  if(!unique(rows))return;
  return {status:"checked",base_digest:r.new_digest!,items:rows.sort(todoSort)};
}

function calendarTimeOK(v:NativeCalendarItem){
  return instant(v.created_at)!==undefined&&instant(v.start_at)!==undefined&&instant(v.end_at)!==undefined&&cmp(v.start_at,v.end_at)<0&&
    (v.state==="open"?v.cancelled_at===undefined:v.state==="cancelled"&&instant(v.cancelled_at)!==undefined&&!v.can_cancel&&cmp(v.cancelled_at,v.created_at)>=0)&&
    (v.identity_digest===undefined||validDigest(v.identity_digest))&&Array.isArray(v.conflicts)&&v.conflicts.every(validID);
}
function immutableCalendar(a:NativeCalendarItem,b:NativeCalendarItem){
  return a.id===b.id&&a.displayable===b.displayable&&a.text===b.text&&sameTime(a.created_at,b.created_at)&&sameTime(a.start_at,b.start_at)&&sameTime(a.end_at,b.end_at)&&
    (b.identity_digest!==undefined?a.identity_digest===b.identity_digest&&validDigest(b.identity_digest):b.displayable);
}
type CalendarInterval={id:string;start:bigint;end:bigint};
function openIntervals(rows:NativeCalendarItem[]):CalendarInterval[]{
  return rows.filter(v=>v.state==="open").map(v=>({id:v.id,start:instant(v.start_at)!,end:instant(v.end_at)!}));
}
function calendarConflicts(row:NativeCalendarItem,open:CalendarInterval[]){
  if(row.state!=="open")return [];
  const start=instant(row.start_at)!,end=instant(row.end_at)!;
  return open.filter(other=>other.id!==row.id&&start<other.end&&other.start<end).map(other=>other.id).sort(strCmp);
}
function sameIDs(a:string[],b:string[]){return a.length===b.length&&a.every((id,index)=>id===b[index]);}
function calendarSort(a:NativeCalendarItem,b:NativeCalendarItem){
  if(a.state!==b.state)return a.state==="open"?-1:1;
  if(a.state==="cancelled"){const cancelled=cmp(b.cancelled_at,a.cancelled_at);if(cancelled)return cancelled;}
  return cmp(a.start_at,b.start_at)||cmp(a.end_at,b.end_at)||strCmp(a.id,b.id);
}

/** An applied event changes reciprocal conflict edges, not other stored records. */
export function projectCalendarReceipt(before:NativeCalendarList,r:NativeCalendarChangeReceipt):NativeCalendarList|undefined{
  const record=r.record;
  if(!validAnchor(before,r)||!record||record.id!==r.record_id||!calendarTimeOK(record))return;
  // Over-capacity append cannot be projected at all, so do not rescan a
  // quadratic conflict graph before returning to explicit manual reading.
  if(r.action==="add"&&before.items.length>=256)return;
  if(!before.items.every(calendarTimeOK))return;
  const oldOpen=openIntervals(before.items);
  if(!before.items.every(v=>sameIDs(v.conflicts,calendarConflicts(v,oldOpen))))return;
  const old=before.items.find(v=>v.id===record.id);
  if(r.action==="add"){
    if(old||record.state!=="open"||!record.displayable||!record.can_cancel||before.items.length>=256)return;
  }else if(r.action==="cancel"){
    if(!old||old.state!=="open"||record.state!=="cancelled"||!immutableCalendar(record,old))return;
  }else return;
  const all=old?before.items.map(v=>v.id===record.id?record:v):[...before.items,record];
  if(!unique(all))return;
  const currentOpen=openIntervals(all);
  if(!sameIDs(record.conflicts,calendarConflicts(record,currentOpen)))return;
  const now=BigInt(Date.now())*NS;
  const rows=all.map(v=>({...v,can_cancel:v.state==="open"&&v.can_cancel&&instant(v.created_at)!<=now,conflicts:calendarConflicts(v,currentOpen)}));
  return {status:"checked",base_digest:r.new_digest!,items:rows.sort(calendarSort)};
}
