import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeTodoItem,NativeTodoReminderRequest,NativeTodoReminderPreview,NativeTodoReminderView,NativeTodoReminderHistory,NativeTodoReminderBackgroundWaitStatusRequest} from "../desktop/types";
import {digest,itemID,mandateID,line,usePanelOperation} from "./nativeCaptureFields";
import NativeTodoReminderAckPanel,{type TodoReminderAckAttempts} from "./NativeTodoReminderAckPanel";
import NativeTodoReminderWaitPanel,{exactHistoryKeys,historyEnvelope,historyInstant,historyOrder,useReminderHistory,ReminderHistoryCoverage} from "./NativeTodoReminderWaitPanel";
import NativeTodoReminderBackgroundWaitPanel,{hasNativeTodoReminderBackgroundWaitAttempt} from "./NativeTodoReminderBackgroundWaitPanel";

type Selection={base_digest:string;record:NativeTodoItem};
type Action="check"|"pause"|"resume"|"revoke";
export type TodoReminderLocator={id:string;serial:number;reminderId?:string};
type Props={selection?:Selection;disabled?:boolean;onBusyChange:(busy:boolean)=>void;onWaitActiveChange?:(active:boolean)=>void;ackAttempts?:TodoReminderAckAttempts;onApplied?:(source?:"wait")=>void;locator?:TodoReminderLocator;onLocatorConsumed?:(serial:number)=>void;onLocatorHistoryBusy?:(busy:boolean)=>void};
const actions:Record<Action,string>={check:"本次手动检查逾期",pause:"暂停提醒授权",resume:"恢复提醒授权",revoke:"撤回提醒授权"};
const states={armed:"已登记",paused:"已暂停",revoked:"已撤回",pending:"结果待核对",created:"曾创建本机提醒",invalidated:"原待办失效"};
const phases={waiting:"尚未逾期",due:"已逾期",expired:"授权期限已到",clock_regressed:"本机时钟异常",paused:"暂停",revoked:"撤回",pending:"结果未知",created:"历史已创建",invalidated:"原待办失效"};
const observations={found:"已核实原提醒存在",not_found:"当前未发现原提醒",unconfirmed:"原提醒状态未确认"};
const own=(m:object,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(m,k);
const keys=(v:object,allowed:string[])=>Object.keys(v).every(k=>allowed.includes(k));
const expectedID=(id:string)=>"mandate_"+id.slice("item_".length);
const NS=1000000n;
const HOUR=3600000000000n;
function instant(v:unknown):bigint|undefined{
  if(typeof v!=="string")return;
  const m=/^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})$/.exec(v);
  if(!m||m[1].startsWith("0000"))return;
  const t=Date.parse(m[1]+"Z");
  if(!Number.isFinite(t)||new Date(t).toISOString().slice(0,19)!==m[1])return;
  const z=m[3],h=z==="Z"?0:Number(z.slice(1,3)),min=z==="Z"?0:Number(z.slice(4,6));
  if(h>23||min>59)return;
  const offset=(h*60+min)*(z.startsWith("-")?-1:1);
  return BigInt(t-offset*60000)*NS+BigInt((m[2]??"").padEnd(9,"0"));
}
const now=()=>BigInt(Date.now())*NS;
const dateEqual=(a:unknown,b:unknown)=>instant(a)!==undefined&&instant(a)===instant(b);
const num=(v:unknown,min:number,max:number):v is number=>typeof v==="number"&&Number.isSafeInteger(v)&&v>=min&&v<=max;
function eligible(s:Selection){
  const r=s.record;
  return digest.test(s.base_digest)&&itemID.test(r.id)&&r.state==="open"&&r.displayable&&r.can_complete&&line(r.text,1024)&&instant(r.created_at)!==undefined&&instant(r.created_at)!<=now()&&instant(r.due_at)!==undefined;
}
function validReminderHistory(v:NativeTodoReminderHistory){
  if(!historyEnvelope(v,["coverage","items","gaps"]))return false;
  const records=new Set<string>(),reminders=new Set<string>();
  return v.items.every(r=>{
    if(!r||!exactHistoryKeys(r,["mandate_id","record_id","reminder_id","created_at","due_at","until","status"])||r.status!=="recorded"||typeof r.mandate_id!=="string"||typeof r.record_id!=="string"||typeof r.reminder_id!=="string"||!mandateID.test(r.mandate_id)||!itemID.test(r.record_id)||r.mandate_id!==expectedID(r.record_id)||!itemID.test(r.reminder_id)||r.reminder_id===r.record_id||records.has(r.record_id)||reminders.has(r.reminder_id))return false;
    const c=historyInstant(instant,r.created_at),d=historyInstant(instant,r.due_at),u=historyInstant(instant,r.until);
    if(c===undefined||d===undefined||u===undefined||d>=u||u-c<HOUR||u-c>2160n*HOUR||(u-c)%HOUR!==0n)return false;
    records.add(r.record_id);reminders.add(r.reminder_id);return true;
  })&&historyOrder(v.items,r=>r.mandate_id,r=>historyInstant(instant,r.created_at));
}
function sameRecord(r:NativeTodoItem,s:Selection){
  const a=s.record;
  return !!r&&keys(r,["id","text","created_at","due_at","state","displayable","can_complete","identity_digest"])&&(r.identity_digest===undefined||typeof r.identity_digest==="string"&&digest.test(r.identity_digest))&&(a.identity_digest===undefined||r.identity_digest===a.identity_digest)&&r.id===a.id&&r.text===a.text&&dateEqual(r.created_at,a.created_at)&&dateEqual(r.due_at,a.due_at)&&r.state==="open"&&r.displayable&&r.can_complete;
}
function viewOK(v:NativeTodoReminderView,id:string){
  if(!v||!mandateID.test(id)||v.mandate_id!==id||!keys(v,["mandate_id","status","record_id","reminder_id","revision","created_at","due_at","until","updated_at","reminder_created_at","state","phase","reminder_observation"]))return false;
  if(v.status==="not_found"||v.status==="unconfirmed"&&v.state===undefined)return keys(v,["mandate_id","status"]);
  if(v.status!=="checked"&&v.status!=="unconfirmed"||!v.record_id||!itemID.test(v.record_id)||expectedID(v.record_id)!==id||!v.reminder_id||!itemID.test(v.reminder_id)||v.reminder_id===v.record_id||!num(v.revision,1,Number.MAX_SAFE_INTEGER)||!own(states,v.state)||!own(phases,v.phase))return false;
  const created=instant(v.created_at),due=instant(v.due_at),until=instant(v.until),updated=instant(v.updated_at),rc=instant(v.reminder_created_at);
  if(created===undefined||due===undefined||until===undefined||updated===undefined||!(created<until&&due<until&&created<=updated)||until-created>2160n*HOUR||until-created<HOUR||(until-created)%HOUR!==0n)return false;
  if(v.revision===1&&(v.state!=="armed"||updated!==created))return false;
  if(v.state==="pending"||v.state==="created"){
    if(!own(observations,v.reminder_observation)||v.phase!==v.state||v.state==="pending"&&v.status!=="unconfirmed"||v.state==="created"&&v.status!=="checked")return false;
    return rc!==undefined&&rc>due&&rc>=created&&rc<until&&rc<=updated&&(v.state==="created"||rc===updated);
  }
  if(v.status!=="checked"||v.reminder_created_at!==undefined||v.reminder_observation!==undefined)return false;
  if(v.state==="armed")return ["waiting","due","expired","clock_regressed"].includes(v.phase!);
  if(v.state==="paused")return ["paused","expired","clock_regressed"].includes(v.phase!);
  return v.phase===v.state;
}
function planOK(p:NativeTodoReminderPreview,q:NativeTodoReminderRequest,s:Selection){
  if(!p||p.base_digest!==q.base_digest||p.record_id!==q.record_id||p.duration_hours!==q.duration_hours)return false;
  if(p.status==="existing")return keys(p,["base_digest","record_id","duration_hours","status","existing"])&&!!p.existing&&viewOK(p.existing,expectedID(q.record_id))&&p.existing.record_id===q.record_id;
  if(p.status!=="reviewable"||!keys(p,["base_digest","record_id","duration_hours","status","mandate_id","reminder_id","record_digest","review_digest","created_at","due_at","until","valid_until","record"])||
    p.mandate_id!==expectedID(q.record_id)||!p.reminder_id||!itemID.test(p.reminder_id)||p.reminder_id===q.record_id||
    !p.record_digest||!digest.test(p.record_digest)||!p.review_digest||!digest.test(p.review_digest)||new Set([p.base_digest,p.record_digest,p.review_digest]).size!==3||!p.record||!sameRecord(p.record,s))return false;
  const c=instant(p.created_at),u=instant(p.until),d=instant(p.due_at),valid=instant(p.valid_until);
  return c!==undefined&&u!==undefined&&d!==undefined&&valid!==undefined&&c>=instant(s.record.created_at)!&&c<=now()&&valid>now()&&valid-c===300000000000n&&u-c===BigInt(q.duration_hours)*HOUR&&u>d&&dateEqual(p.due_at,s.record.due_at)&&u>now();
}
function can(v:NativeTodoReminderView,a:Action){
  if(v.status!=="checked"||!v.revision||v.revision>=Number.MAX_SAFE_INTEGER||(a==="check"&&v.revision>=Number.MAX_SAFE_INTEGER-1)||!["armed","paused"].includes(v.state??"")||v.phase==="clock_regressed"||now()<instant(v.updated_at)!)return false;
  if(a==="revoke")return true;
  if(instant(v.until)!<=now())return false;
  if(a==="check")return v.state==="armed"&&v.phase==="due"&&instant(v.due_at)!<now();
  if(a==="pause")return v.state==="armed"&&["due","waiting"].includes(v.phase??"");
  return v.state==="paused"&&v.phase==="paused";
}
function sameScope(a:NativeTodoReminderView,b:NativeTodoReminderView){
  return a.record_id===b.record_id&&a.reminder_id===b.reminder_id&&dateEqual(a.created_at,b.created_at)&&dateEqual(a.due_at,b.due_at)&&dateEqual(a.until,b.until)&&instant(b.updated_at)!>=instant(a.updated_at)!;
}
function actionOK(v:NativeTodoReminderView,b:NativeTodoReminderView,a:Action){
  if(!viewOK(v,b.mandate_id)||!sameScope(b,v)||!v.revision||!b.revision)return false;
  if(a==="check")return v.state==="created"&&v.revision===b.revision+2||v.state==="pending"&&v.revision===b.revision+1||v.state==="invalidated"&&v.revision===b.revision+1;
  return v.revision===b.revision+1&&v.state===({pause:"paused",resume:"armed",revoke:"revoked"})[a];
}
function Snapshot({v}:{v:NativeTodoReminderView}){
  return <dl><dt>原授权编号</dt><dd>{v.mandate_id}</dd>{v.record_id&&<><dt>原待办 / 本机提醒编号</dt><dd>{v.record_id}<br/>{v.reminder_id}</dd><dt>当前状态 / 修订</dt><dd>{states[v.state!]} · {phases[v.phase!]} · 修订 {v.revision}</dd>
    <dt>原截止 / 有限授权</dt><dd>{v.due_at}<br/>{v.created_at} 至 {v.until}</dd><dt>最近状态时间</dt><dd>{v.updated_at}</dd>
    {v.reminder_created_at&&<><dt>{v.state==="pending"?"预先记录的拟创建时间（未确认）":"历史提醒创建时间"}</dt><dd>{v.reminder_created_at}</dd></>}{v.reminder_observation&&<><dt>原提醒观察</dt><dd>{observations[v.reminder_observation]}</dd></>}</>}
  </dl>;
}
export default function NativeTodoReminderPanel({selection,disabled=false,onBusyChange,onWaitActiveChange,ackAttempts,onApplied,locator,onLocatorConsumed,onLocatorHistoryBusy}:Props){
  const op=usePanelOperation(),nativeOpBusy=useRef(false),attempts=useRef(new Map<string,string>()),actionAttempts=useRef(new Set<string>());
  const [hours,setHours]=useState("24"),[plan,setPlan]=useState<NativeTodoReminderPreview>(),[consent,setConsent]=useState(false),[id,setID]=useState(""),[reminder,setReminder]=useState(""),[snapshot,setSnapshot]=useState<NativeTodoReminderView>(),[receipt,setReceipt]=useState<NativeTodoReminderView>(),[action,setAction]=useState<Action>(),[message,setMessage]=useState(""),[error,setError]=useState(""),[clock,setClock]=useState(0);
  const waitOwner=useRef(false),waitBusyRef=useRef(false);
  const [waitActive,setWaitActive]=useState(false),[waitBusy,setWaitBusy]=useState(false);
  const waitAvailable=desktop.nativePersonalTodoReminderWaitAvailable?.()===true;
  const ownAckAttempts=useRef<TodoReminderAckAttempts>(new Map()),ackLedger=ackAttempts??ownAckAttempts.current,ackBusyRef=useRef(false);
  const [ackBusy,setAckBusy]=useState(false);
  const ackAvailable=desktop.nativePersonalTodoReminderAckAvailable?.()===true;
  const backgroundBusyRef=useRef(false),[backgroundBusy,setBackgroundBusy]=useState(false);
  const [,setBackgroundObserved]=useState(0),[backgroundObservedScope,setBackgroundObservedScope]=useState<string>();
  const backgroundAvailable=desktop.nativePersonalTodoReminderBackgroundWaitAvailable?.()===true;
  const onBackgroundClaimObserved=(original:NativeTodoReminderBackgroundWaitStatusRequest)=>{
    setBackgroundObserved(n=>n+1);
    if(snapshot?.mandate_id===original.mandate_id&&snapshot.revision===original.revision)setBackgroundObservedScope(original.mandate_id+":"+original.revision);
    setAction(undefined);setPlan(undefined);setConsent(false);
  };
  useEffect(()=>{setBackgroundObservedScope(s=>s?.startsWith(id+":")?s:undefined);},[id]);
  const changeBackgroundBusy=(busy:boolean)=>{backgroundBusyRef.current=busy;setBackgroundBusy(busy);onBusyChange(busy||nativeOpBusy.current||waitOwner.current||waitBusyRef.current||ackBusyRef.current);};

  const locked=disabled||op.busy||waitActive||waitBusy||ackBusy||backgroundBusy;
  function changeAckBusy(busy:boolean){ackBusyRef.current=busy;setAckBusy(busy);onBusyChange(busy||waitOwner.current||waitBusyRef.current||backgroundBusyRef.current||nativeOpBusy.current);}

  const historyAvailable=desktop.nativePersonalTodoReminderHistoryAvailable?.()===true;
  const historySelection=useRef<NativeTodoReminderHistory["items"][number]>();
  const agendaExpectation=useRef<{id:string;reminderId:string}>();
  const history=useReminderHistory<NativeTodoReminderHistory["items"][number],NativeTodoReminderHistory>(locked||!historyAvailable,"organizer",()=>desktop.listPersonalTodoReminderHistoryNative(),validReminderHistory);
  const inputRef=useRef<HTMLInputElement>(null),consumedLocator=useRef<number>();
  const historyBusy=useRef(false),historyAlive=useRef(true),historyBusyCallback=useRef(onLocatorHistoryBusy);historyBusyCallback.current=onLocatorHistoryBusy;
  useEffect(()=>{historyAlive.current=true;return()=>{historyAlive.current=false;if(historyBusy.current){historyBusy.current=false;historyBusyCallback.current?.(false);}};},[]);
  async function readHistory(){
    if(historyBusy.current||locked)return;historyBusy.current=true;historyBusyCallback.current?.(true);
    try{await history.read();}finally{if(historyAlive.current){historyBusy.current=false;historyBusyCallback.current?.(false);}}
  }
  function chooseMandate(value:string,historyRow?:NativeTodoReminderHistory["items"][number]){
    if(locked||waitOwner.current||waitBusyRef.current||ackBusyRef.current||backgroundBusyRef.current)return;
    historySelection.current=historyRow;agendaExpectation.current=undefined;setID(value);setReminder(attempts.current.get(value)??"");clearReview();clearRead();
  }
  useLayoutEffect(()=>{
    if(!locator||consumedLocator.current===locator.serial)return;
    consumedLocator.current=locator.serial;
    const originalReminder=locator.reminderId;
    const pairOK=originalReminder===undefined||typeof originalReminder==="string"&&itemID.exec(originalReminder)?.[0]===originalReminder&&originalReminder!=="item_"+locator.id.slice("mandate_".length)&&ackAvailable;
    if(!locked&&!waitOwner.current&&!waitBusyRef.current&&!ackBusyRef.current&&!backgroundBusyRef.current&&!historyBusy.current&&mandateID.exec(locator.id)?.[0]===locator.id&&desktop.nativePersonalTodoReminderAvailable?.()===true&&pairOK){
      chooseMandate(locator.id);
      if(originalReminder!==undefined){
        agendaExpectation.current={id:locator.id,reminderId:originalReminder};
        setMessage("已定位今日原提醒授权，仅填写编号；请手动核对原授权及对应原提醒，再单独核对已阅。");
      }else setMessage("已定位原提醒授权，仅填写编号；请手动只读核对当前状态。");
      inputRef.current?.focus();inputRef.current?.scrollIntoView?.({block:"center"});
    }
    // Even a blocked click is consumed; never replay it when an operation settles.
    onLocatorConsumed?.(locator.serial);
  },[locator]);
  function changeWaitActive(active:boolean){waitOwner.current=active;setWaitActive(active);onWaitActiveChange?.(active);onBusyChange(active||waitBusyRef.current||ackBusyRef.current||backgroundBusyRef.current||nativeOpBusy.current);}
  function changeWaitBusy(busy:boolean){waitBusyRef.current=busy;setWaitBusy(busy);onBusyChange(waitOwner.current||busy||ackBusyRef.current||backgroundBusyRef.current||nativeOpBusy.current);}
  function waitAttempt(mandate:string,revision:number){
    actionAttempts.current.add(mandate+":"+revision);
    setSnapshot(v=>v?.mandate_id===mandate&&v.revision===revision?undefined:v);
    setAction(undefined);setPlan(undefined);setConsent(false);
  }
  function waitNoAttempt(mandate:string,revision:number){actionAttempts.current.delete(mandate+":"+revision);}

  const scope=selection?selection.base_digest+":"+selection.record.id:"";
  useEffect(()=>{setPlan(undefined);setConsent(false);if(selection){
    const due=Date.parse(selection.record.due_at??"");
    const h=Math.ceil((Math.max(Date.now(),due)+86400000-Date.now())/3600000);
    setHours(h<=2160?String(h):"");
    const old=attempts.current.get(expectedID(selection.record.id));if(old){setID(expectedID(selection.record.id));setReminder(old);}
  }},[scope]); // 原待办范围变化即废弃候选，不读取或写入任何资料。
  const expiry=Math.min(Date.parse(plan?.valid_until??""),Date.parse(plan?.until??""));
  const stateExpiry=Date.parse(snapshot?.until??"");
  useEffect(()=>{const next=[expiry,stateExpiry].filter(t=>t>Date.now()).sort((a,b)=>a-b)[0];if(next!==undefined){const t=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,next-Date.now()+1)));return()=>clearTimeout(t);}},[expiry,stateExpiry,clock]);
  function canStartBackground(){return !disabled&&!nativeOpBusy.current&&!waitOwner.current&&!waitBusyRef.current&&!ackBusyRef.current&&!historyBusy.current;}
  function start(){if(disabled||waitOwner.current||waitBusyRef.current||ackBusyRef.current||backgroundBusyRef.current)return;const t=op.start();if(t!==undefined){nativeOpBusy.current=true;onBusyChange(true);}return t;}
  function finish(t:number){if(op.current(t)){nativeOpBusy.current=false;onBusyChange(waitOwner.current||waitBusyRef.current||ackBusyRef.current||backgroundBusyRef.current);op.finish(t);}}
  function request():NativeTodoReminderRequest|undefined{
    if(!selection||!eligible(selection)||!/^\d{1,4}$/.test(hours)||!num(Number(hours),1,2160)||now()+BigInt(hours)*HOUR<=instant(selection.record.due_at)!||attempts.current.has(expectedID(selection.record.id)))return;
    return {base_digest:selection.base_digest,record_id:selection.record.id,duration_hours:Number(hours)};
  }
  function clearReview(){setPlan(undefined);setConsent(false);setAction(undefined);setMessage("");setError("");}
  function clearRead(){setSnapshot(undefined);setReceipt(undefined);setAction(undefined);setMessage("");setError("");}
  async function preview(){
    const q=request(),s=selection;if(!q||!s)return;const t=start();if(t===undefined)return;clearReview();clearRead();
    try{const p=await desktop.previewPersonalTodoReminderNative(q);if(!op.current(t))return;if(!planOK(p,q,s))throw Error();
      if(p.status==="existing"){const v=p.existing!;setID(v.mandate_id);setReminder(v.reminder_id!);setReceipt(v);setMessage("原待办已有授权；不会重复登记、延期或创建提醒。");return;}
      setPlan(p);
    }catch{if(op.current(t))setError("逾期提醒授权预览无法核对；未登记，也未检查。");}finally{finish(t);}
  }
  async function register(){
    const p=plan,q=request(),s=selection;if(!p||!q||!s||!consent||!planOK(p,q,s)||p.status!=="reviewable")return;
    const t=start();if(t===undefined)return;
    const mid=p.mandate_id!,rid=p.reminder_id!;attempts.current.set(mid,rid);setID(mid);setReminder(rid);clearReview();clearRead();
    try{const v=await desktop.confirmPersonalTodoReminderNative({...q,mandate_id:mid,reminder_id:rid,record_digest:p.record_digest!,review_digest:p.review_digest!,created_at:p.created_at!,due_at:p.due_at!,until:p.until!,valid_until:p.valid_until!,allow_local_reminder:true});
      if(!op.current(t))return;if(!viewOK(v,mid))throw Error();
      if(v.status==="unconfirmed"&&v.state===undefined){setError("登记结果尚未确认；只读核对原编号，不会重复登记。");return;}
      if(v.status!=="checked"||v.state!=="armed"||v.revision!==1||v.record_id!==q.record_id||v.reminder_id!==rid||!dateEqual(v.created_at,p.created_at)||!dateEqual(v.due_at,p.due_at)||!dateEqual(v.until,p.until)||!dateEqual(v.updated_at,p.created_at))throw Error();
      setReceipt(v);setMessage("已登记有限本机提醒授权；没有检查或创建提醒。");
    }catch{if(op.current(t))setError("登记结果无法核对；保留原编号，只读核对，不会重复登记。");}finally{finish(t);}
  }
  async function read(){
    if(!mandateID.test(id))return;const t=start();if(t===undefined)return;const original=id,selected=historySelection.current?.mandate_id===id?historySelection.current:undefined,expected=agendaExpectation.current?.id===id?agendaExpectation.current:undefined;clearReview();clearRead();
    try{const v=await desktop.readPersonalTodoReminderStatusNative(original);if(!op.current(t))return;if(!viewOK(v,original)||selected&&v.record_id!==undefined&&(v.record_id!==selected.record_id||v.reminder_id!==selected.reminder_id||!dateEqual(v.created_at,selected.created_at)||!dateEqual(v.due_at,selected.due_at)||!dateEqual(v.until,selected.until)))throw Error();
      // A created Agenda locator is a selected reminder pair, never a route to inspect/control another armed authorization.
      if(expected&&(v.reminder_id!==undefined&&v.reminder_id!==expected.reminderId||v.status==="checked"&&(v.state!=="created"||v.phase!=="created"||v.reminder_id!==expected.reminderId)))throw Error();
      const prior=attempts.current.get(original);if(prior&&v.reminder_id&&v.reminder_id!==prior)throw Error();
      if(v.reminder_id)setReminder(v.reminder_id);else setReminder(prior??"");setSnapshot(v);
      if(v.status==="not_found")setMessage("未找到原授权编号；不会自动重建或执行。");
      if(v.status==="unconfirmed")setMessage("原授权结果未确认；不能再次检查或控制。");
      if(expected&&v.status==="checked"&&v.state==="created"&&v.reminder_observation!=="found")setMessage("原授权曾创建提醒，但当前原提醒存在性未核实；此定位不能标记已阅，请手动重新核对。");
    }catch{if(op.current(t))setError("无法核对原提醒授权；不能判断为已存在或不存在。");}finally{finish(t);}
  }
  function allowed(v:NativeTodoReminderView,a:Action){return can(v,a)&&!actionAttempts.current.has(v.mandate_id+":"+v.revision);}
  async function confirmAction(){
    const v=snapshot,a=action;if(!v||!a||v.mandate_id!==id||!allowed(v,a))return;const t=start();if(t===undefined)return;
    actionAttempts.current.add(v.mandate_id+":"+v.revision);clearReview();clearRead();
    try{const n=a==="check"?await desktop.checkPersonalTodoReminderNative({mandate_id:v.mandate_id,revision:v.revision!,allow_local_reminder:true}):await desktop.controlPersonalTodoReminderNative({mandate_id:v.mandate_id,revision:v.revision!,action:a});
      if(!op.current(t))return;
      if(n?.status==="control_busy"){
        if(a==="check"||!exactHistoryKeys(n,["mandate_id","revision","control_action","status"])||n.mandate_id!==v.mandate_id||n.revision!==v.revision||n.control_action!==a)throw Error();
        // 原控制尚未写入。只释放这次原修订尝试；原快照已废弃，必须另行冷读并确认。
        actionAttempts.current.delete(v.mandate_id+":"+v.revision);
        setMessage("本次未写入；请手动冷读原授权，再明确确认。");return;
      }
      if(!viewOK(n,v.mandate_id))throw Error();
      if(n.status==="unconfirmed"&&n.state===undefined){setError("本次结果尚未确认；只读核对原编号，不会重试。");return;}
      if(a==="check"&&n.status==="checked"&&n.state==="armed"&&n.phase==="waiting"&&n.revision===v.revision&&sameScope(v,n)&&dateEqual(v.updated_at,n.updated_at)){actionAttempts.current.delete(v.mandate_id+":"+v.revision);setReceipt(n);setMessage("本机核对尚未逾期，本次没有创建提醒。请到期后重新核对。");return;}
      if(!actionOK(n,v,a))throw Error();setReceipt(n);
      setMessage(a==="check"?(n.state==="created"?"已核对历史本机提醒创建记录；不会再次创建。":n.state==="pending"?"本次结果未确认，不会再次检查。":"原待办已失效，不创建提醒。"):"本机控制已生效；没有执行检查。");
      if(a==="check"&&n.status==="checked"&&n.state==="created"&&n.phase==="created"&&n.reminder_observation==="found"){
        try{onApplied?.();}catch{/* 已核对创建，不因本机摘要通知异常改变实际回执。 */}
      }
    }catch{if(op.current(t))setError("本次操作结果无法核对；保留原编号，只读核对，不会重试。");}finally{finish(t);}
  }
  const shown=receipt??snapshot,agenda=agendaExpectation.current?.id===id?agendaExpectation.current:undefined;
  const ackPairOK=!agenda||!!shown&&shown.mandate_id===agenda.id&&shown.reminder_id===agenda.reminderId&&shown.reminder_observation==="found";
  return <section className="ah-signal-evidence" aria-label="待办逾期本机提醒" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h4>待办逾期本机提醒</h4><p>{backgroundAvailable?"可单独明确手动检查、限时前台等候或有限后台等候；后台没有自动启动。":waitAvailable?"仅明确手动检查或限时前台等候，未开启后台。":"本批仅手动检查，未开启后台。"}有限授权仅允许在原待办逾期且仍未完成时创建一条本机提醒，不发送外部通知，也不执行工作任务。</p>
    {selection&&<><p>已选择原待办：{selection.record.text}<br/>{selection.record.id}<br/>原截止：{selection.record.due_at}</p>
      <label className="ah-signal-field">有限授权时长（小时）<input value={hours} disabled={locked} inputMode="numeric" onChange={e=>{setHours(e.target.value);clearReview();}}/></label>
      <p>授权时长 1–2160 小时，从预览登记时间计算，必须覆盖原截止之后。期限不会自动延长。</p>
      {attempts.current.has(expectedID(selection.record.id))&&<p>已尝试登记此原授权，只能核对原编号，不会重复登记。</p>}
      <button type="button" disabled={locked||!request()} onClick={()=>void preview()}>预览逾期提醒授权</button></>}
    {plan?.status==="reviewable"&&<div className="ah-signal-confirm">
      <h4>请核对有限本机提醒授权</h4><p>原待办：{plan.record?.text}<br/>{plan.record_id}<br/>原截止：{plan.due_at}<br/>授权编号：{plan.mandate_id}<br/>预分配提醒编号：{plan.reminder_id}</p>
      <p>仅在原截止之后、原待办仍未完成且授权有效时，可创建一次「请核对逾期待办 {plan.record_id}」。授权绝对期限 {plan.created_at} 至 {plan.until}；本次确认期限 {plan.valid_until}。</p>
      <label style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" checked={consent} disabled={locked} onChange={e=>setConsent(e.target.checked)}/>同意仅创建一条本机逾期提醒</label>
      <button type="button" disabled={locked||!consent||!selection||!request()||!planOK(plan,request()!,selection)} onClick={()=>void register()}>确认登记逾期提醒授权</button>
      <button type="button" disabled={locked} onClick={clearReview}>取消本次提醒授权预览</button>
    </div>}
    {historyAvailable&&<section className="ah-signal-evidence" aria-label="本机逾期提醒授权记录" style={{overflowWrap:"anywhere",minWidth:0}}>
      <h4>本机逾期提醒授权记录</h4><p>仅显示已核对的原授权登记元数据，不代表已创建提醒、当前授权仍有效或可以检查。选择原编号仅填写下方输入框，仍须手动只读核对。</p>
      <button type="button" disabled={locked||history.loading} onClick={()=>void readHistory()}>{history.result?"重新读取本机逾期提醒授权记录":"读取本机逾期提醒授权记录"}</button>
      {history.loading&&<p role="status">正在核对本机有限授权记录…</p>}{history.error&&<p role="alert">{history.error}</p>}
      {history.result&&<><ReminderHistoryCoverage v={history.result}/>{history.result.items.map(r=><div className="ah-signal-evidence" key={r.mandate_id}><dl><dt>原授权编号</dt><dd>{r.mandate_id}</dd><dt>原待办 / 提醒编号</dt><dd>{r.record_id}<br/>{r.reminder_id}</dd><dt>原截止 / 授权登记窗口</dt><dd>{r.due_at}<br/>{r.created_at} 至 {r.until}</dd></dl><button type="button" aria-label={"选择原逾期提醒授权编号："+r.mandate_id} disabled={locked||history.loading} onClick={()=>history.select(r,()=>chooseMandate(r.mandate_id,r))}>选择原逾期提醒授权编号</button></div>)}</>}
    </section>}
    <label className="ah-signal-field">原逾期提醒授权编号<input ref={inputRef} value={id} disabled={locked} onChange={e=>chooseMandate(e.target.value)}/></label>
    <button type="button" disabled={locked||!mandateID.test(id)} onClick={()=>void read()}>只读核对原提醒授权</button>
    {agenda&&<p>今日原提醒编号：{agenda.reminderId}（仅定位，仍需核对）</p>}
    {reminder&&<p>原提醒编号：{reminder}</p>}{op.busy&&<p role="status">正在核对原提醒授权…</p>}{error&&<p role="alert">{error}</p>}{message&&<p role="status">{message}</p>}
    {shown&&<Snapshot v={shown}/>}
    {snapshot?.state==="created"&&<p>这是历史已创建状态；即使当前找不到原提醒，也不会再次创建。</p>}
    {snapshot?.state==="pending"&&<p>原检查结果仍未确认；不能再次检查或控制。</p>}
    {(ackAvailable||ackBusy)&&ackPairOK&&shown?.status==="checked"&&shown.state==="created"&&<NativeTodoReminderAckPanel key={shown.mandate_id+":"+shown.reminder_id+":"+shown.reminder_created_at} original={shown} disabled={disabled||op.busy||waitActive||waitBusy||backgroundBusy} attempts={ackLedger} onBusyChange={changeAckBusy} parseTime={instant} onApplied={onApplied}/>}

    {!agenda&&snapshot?.status==="checked"&&snapshot.state&&<div className="ah-signal-fields">{(Object.keys(actions) as Action[]).map(a=><button key={a} type="button" disabled={locked||!allowed(snapshot,a)} onClick={()=>{setPlan(undefined);setConsent(false);setAction(a);setError("");}}>{actions[a]}</button>)}</div>}
    {snapshot&&action&&<div className="ah-signal-confirm"><h4>请确认：{actions[action]}</h4><p>原授权 {snapshot.mandate_id} · 原修订 {snapshot.revision}。{action==="check"?"只在当前逾期且原待办未完成时创建至多一条本机提醒，不重试。":"仅改变本机授权状态，不触发检查、创建提醒或改变原期限。"}</p>
      <button type="button" disabled={locked||!allowed(snapshot,action)} onClick={()=>void confirmAction()}>确认{actions[action]}（仅本机）</button><button type="button" disabled={locked} onClick={()=>setAction(undefined)}>取消本次提醒操作</button></div>}
    {receipt&&<p>后续操作须手动核对原编号与最新修订。</p>}
    {(waitAvailable||waitActive||waitBusy)&&<NativeTodoReminderWaitPanel sourceMandateID={id} snapshot={!agenda&&snapshot&&!actionAttempts.current.has(snapshot.mandate_id+":"+snapshot.revision)&&!hasNativeTodoReminderBackgroundWaitAttempt(snapshot.mandate_id,snapshot.revision)&&backgroundObservedScope!==snapshot.mandate_id+":"+snapshot.revision?snapshot:undefined} disabled={disabled||op.busy||ackBusy||backgroundBusy} onActiveChange={changeWaitActive} onBusyChange={changeWaitBusy} onAttempt={waitAttempt} onNoAttempt={waitNoAttempt} parseTime={instant} validReminder={viewOK} onApplied={onApplied}/>}
    {(backgroundAvailable||backgroundBusy)&&<NativeTodoReminderBackgroundWaitPanel sourceMandateID={id} snapshot={!agenda&&snapshot&&!actionAttempts.current.has(snapshot.mandate_id+":"+snapshot.revision)?snapshot:undefined} disabled={disabled||op.busy||waitActive||waitBusy||ackBusy} canStart={canStartBackground} onBusyChange={changeBackgroundBusy} onClaimObserved={onBackgroundClaimObserved} parseTime={instant} validReminder={viewOK}/>}
  </section>;
}
