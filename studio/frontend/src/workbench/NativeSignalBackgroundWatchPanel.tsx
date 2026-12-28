import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeSignalTrackView,NativeSignalBackgroundWatchRequest,NativeSignalBackgroundWatchPreview,NativeSignalBackgroundWatchReceipt,NativeSignalBackgroundWatchStatusRequest,NativeSignalBackgroundWatchView,NativeSignalBackgroundWatchHistory,NativeSignalBackgroundWatchHistoryItem} from "../desktop/types";
import {digest,itemID,mandateID,line,publicURL,usePanelOperation} from "./nativeCaptureFields";
import {exactHistoryKeys,historyEnvelope,historyOrder,ReminderHistoryCoverage} from "./NativeTodoReminderWaitPanel";

type Props={disabled?:boolean;onBusyChange?:(busy:boolean)=>void;canStart?:()=>boolean};
type Original=NativeSignalBackgroundWatchStatusRequest;
type Attempt={original:Original;preview?:NativeSignalBackgroundWatchPreview;launchedAt?:string;until?:string;proof?:string};
const watchID=/^watch_[0-9a-f]{64}$/;
const ns=1000000n,minute=60000000000n,now=()=>BigInt(Date.now())*ns;
const min=(a:bigint,b:bigint)=>a<b?a:b;
const matches=(v:unknown,p:RegExp):v is string=>typeof v==="string"&&p.exec(v)?.[0]===v;
const sha=(v:unknown):v is string=>matches(v,digest)&&v!=="sha256:"+"0".repeat(64);
const num=(v:unknown,a:number,b:number):v is number=>typeof v==="number"&&Number.isSafeInteger(v)&&v>=a&&v<=b;
const rev=(v:unknown)=>num(v,1,Number.MAX_SAFE_INTEGER-1);
const own=(v:object,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(v,k);
const exact=(v:object,fields:string[])=>!!v&&exactHistoryKeys(v,fields);
const integer=(s:string,a:number,b:number)=>matches(s,/^[1-9][0-9]*$/)&&num(Number(s),a,b);
function instant(v:unknown):bigint|undefined{
  if(typeof v!=="string")return;
  const m=/^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?(Z|[+-]\d\d:\d\d)$/.exec(v);
  if(!m||m[0]!==v||m[1].startsWith("0000"))return;
  const t=Date.parse(m[1]+"Z");if(!Number.isFinite(t)||new Date(t).toISOString().slice(0,19)!==m[1])return;
  const z=m[3],h=z==="Z"?0:Number(z.slice(1,3)),u=z==="Z"?0:Number(z.slice(4,6));if(h>23||u>59)return;
  const ms=t-(h*60+u)*(z.startsWith("-")?-1:1)*60000;
  const normalized=new Date(ms).toISOString();if(!/^\d{4}-/.test(normalized)||normalized.startsWith("0000"))return;
  const value=BigInt(ms)*ns+BigInt((m[2]??"").padEnd(9,"0"));
  return value===-62135596800000000000n?undefined:value;
}
function utc(v:unknown){return matches(v,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,8}[1-9])?Z$/)?instant(v):undefined;}
const sameTime=(a:unknown,b:unknown)=>instant(a)!==undefined&&instant(a)===instant(b);
const key=(q:Pick<Original,"mandate_id"|"revision">)=>q.mandate_id+":"+q.revision;
const sameOriginal=(a:Original,b:Original)=>a.mandate_id===b.mandate_id&&a.revision===b.revision&&a.watch_id===b.watch_id;
const original=(q:Original):Original=>({mandate_id:q.mandate_id,revision:q.revision,watch_id:q.watch_id});
const attempts=new Map<string,Attempt>(),limit=1024;
function knownWatchScope(q:Original){return !Array.from(attempts.values()).some(a=>a.original.watch_id===q.watch_id&&!sameOriginal(a.original,q));}
const lastResults={same:"与比较基准一致",changed:"发现变化，待核对",source_lost:"原来源失效",unavailable:"来源未能核对"} as const;
const reasons={elapsed:"到达原截止",budget:"本次一次检查额度结束",changed:"发现变化",source_lost:"原来源失效",unavailable:"来源未能核对",control_changed:"原委托或控制变化",pending:"原检查结果仍未知",cancelled:"原值守取消",unknown:"原结果未核对"} as const;
const statuses={launch_reserved:"原后台启动领取已核对",child_claimed:"原子进程启动领取已核对",watch_claimed:"原后台值守领取已核对",ended:"原后台值守已结束",not_found:"本次未找到原后台值守",unconfirmed:"原后台结果尚未确认"} as const;
function validOriginal(q:Original){return !!q&&matches(q.mandate_id,mandateID)&&rev(q.revision)&&matches(q.watch_id,watchID);}
function watchable(v:NativeSignalTrackView|undefined,id:string){
  if(!v||v.status!=="created"||v.mandate_id!==id||!matches(id,mandateID)||v.state!=="active"||!["waiting","due"].includes(v.phase??"")||!rev(v.revision)||
    !matches(v.record_id,itemID)||!line(v.title,256)||!publicURL(v.source_url)||!line(v.match,512)||!num(v.interval_ns,900000000000,2592000000000000)||
    !num(v.checks,1,512)||!num(v.checks_performed,0,v.checks!-1)||typeof v.tick_allowed!=="boolean"||(v.phase==="due")!==v.tick_allowed)return false;
  const c=instant(v.created_at),next=instant(v.next_at),u=instant(v.until);
  if(c===undefined||next===undefined||u===undefined||c>now()+ns-1n||next<c||u<=next||u<=now())return false;
  if(v.checks_performed===0)return v.last_check===undefined;
  const h=v.last_check,t=instant(h?.at);
  return !!h&&exact(h,["at","result","digest"])&&(own(lastResults,h.result)||h.result==="acknowledged")&&sha(h.digest)&&t!==undefined&&t>=c&&t<u&&t<=now()+ns-1n;
}
function planOK(p:NativeSignalBackgroundWatchPreview,q:NativeSignalBackgroundWatchRequest,s:NativeSignalTrackView){
  if(!p||!exact(p,["mandate_id","revision","duration_minutes","max_checks","mode","status","watch_id","record_id","source_url","match","created_at","until","valid_until","review_digest","checks","checks_performed","next_at","interval_ns","mandate_until"])||
    !validOriginal(p)||!knownWatchScope(p)||p.mandate_id!==q.mandate_id||p.revision!==q.revision||p.duration_minutes!==q.duration_minutes||p.max_checks!==1||p.mode!=="background"||p.status!=="reviewable"||!sha(p.review_digest)||
    p.record_id!==s.record_id||p.source_url!==s.source_url||p.match!==s.match||p.checks!==s.checks||p.checks_performed!==s.checks_performed||p.interval_ns!==s.interval_ns||
    !sameTime(p.next_at,s.next_at)||!sameTime(p.mandate_until,s.until))return false;
  const c=utc(p.created_at),u=utc(p.until),valid=utc(p.valid_until),next=utc(p.next_at),end=utc(p.mandate_until);
  // 原来源保存期限可能进一步截短窗口，非前端可见字段；不能自行延长。
  return c!==undefined&&u!==undefined&&valid!==undefined&&next!==undefined&&end!==undefined&&c>=instant(s.created_at)!&&
    (!s.last_check||c>=instant(s.last_check.at)!)&&c<=now()+ns-1n&&u>c&&u>next&&u<=min(c+BigInt(q.duration_minutes)*minute,end)&&valid===min(c+5n*minute,u)&&valid>now();
}
function receiptOK(v:NativeSignalBackgroundWatchReceipt,p:NativeSignalBackgroundWatchPreview){
  return !!v&&exact(v,["mandate_id","revision","watch_id","mode","review_digest","status"])&&sameOriginal(v,p)&&v.mode==="background"&&v.review_digest===p.review_digest&&["launch_requested","unconfirmed"].includes(v.status);
}
function matchesKnown(a:Attempt|undefined,q:Original,launched:string,until:string,proof?:string){
  if(!a)return true;
  const p=a.preview,t=utc(launched);
  return sameOriginal(a.original,q)&&(!a.launchedAt||sameTime(a.launchedAt,launched))&&(!a.until||sameTime(a.until,until))&&(!proof||!a.proof||a.proof===proof)&&
    (!p||(!proof||p.review_digest===proof)&&sameTime(p.until,until)&&t!==undefined&&t>=utc(p.created_at)!&&t<utc(p.valid_until)!);
}
function validHistory(v:NativeSignalBackgroundWatchHistory){
  if(!v||!historyEnvelope(v,["coverage","items","gaps"]))return false;
  const keys=new Set<string>();
  return v.items.every(r=>{
    if(!r||!exact(r,["mandate_id","revision","watch_id","launched_at","until","status"])||!validOriginal(r)||!knownWatchScope(r)||r.status!=="launch_reserved"||keys.has(key(r)))return false;
    const a=utc(r.launched_at),b=utc(r.until);keys.add(key(r));
    return a!==undefined&&b!==undefined&&a<b&&b-a<=1440n*minute&&matchesKnown(attempts.get(key(r)),r,r.launched_at,r.until);
  })&&historyOrder(v.items,r=>r.watch_id,r=>utc(r.launched_at));
}
function viewOK(v:NativeSignalBackgroundWatchView,q:Original,bound?:Attempt){
  if(!v||!sameOriginal(v,q)||!knownWatchScope(q)||!own(statuses,v.status)||bound&&!sameOriginal(bound.original,q))return false;
  const common=["mandate_id","revision","watch_id","status"];
  if(v.status==="not_found"||v.status==="unconfirmed")return exact(v,common);
  if(v.mode!=="background"||!sha(v.review_digest)||v.max_checks!==1)return false;
  const launch=utc(v.launched_at),u=utc(v.until);
  if(launch===undefined||u===undefined||launch>=u||u-launch>1440n*minute||!matchesKnown(bound,q,v.launched_at!,v.until!,v.review_digest))return false;
  const fields=[...common,"mode","review_digest","launched_at","until","max_checks"];
  if(v.status==="launch_reserved"||v.status==="child_claimed")return exact(v,fields);
  const st=utc(v.started_at),a=v.checks_attempted,b=v.checks_confirmed,p=bound?.preview;
  if(st===undefined||st<launch||st>=u||p&&st>=utc(p.valid_until)!||!num(a,0,1)||!num(b,0,a)||v.last_revision!==q.revision+b||!own(reasons,v.reason))return false;
  if(b===0?v.last_result!==undefined:!own(lastResults,v.last_result))return false;
  if(v.status==="ended"&&(a!==b||["pending","unknown"].includes(v.reason!)||v.reason==="budget"&&b!==1||v.reason==="changed"&&v.last_result!=="changed"||v.reason==="unavailable"&&v.last_result!=="unavailable"))return false;
  return exact(v,[...fields,"started_at","last_revision","checks_attempted","checks_confirmed","reason",...(b===1?["last_result"]:[])]);
}
function remember(a:Attempt){
  const k=key(a.original),old=attempts.get(k);
  if(!old&&attempts.size>=limit)return;
  if(old&&!sameOriginal(old.original,a.original))return;
  attempts.set(k,{...old,...a,preview:a.preview??old?.preview,launchedAt:a.launchedAt??old?.launchedAt,until:a.until??old?.until,proof:a.proof??old?.proof});
}
function BackgroundResult({v}:{v:NativeSignalBackgroundWatchView}){
  return <div className="ah-signal-confirm"><h4>{statuses[v.status]}</h4>
    <p>原委托 {v.mandate_id} · 修订 {v.revision}<br/>原后台值守编号：{v.watch_id}</p>
    {v.launched_at&&<p>原启动领取：{v.launched_at}；原绝对截止：{v.until}。最多一次检查。</p>}
    {v.started_at&&<p>原值守领取：{v.started_at}<br/>已尝试 {v.checks_attempted} / 已结算 {v.checks_confirmed}；最后已结算修订 {v.last_revision}（非当前委托状态）。</p>}
    {v.last_result&&<p>最后已结算结果：{lastResults[v.last_result as keyof typeof lastResults]}</p>}
    {v.reason&&<p>结算或未知原因：{reasons[v.reason as keyof typeof reasons]}</p>}
    <p>只读核对历史事实，不表示子进程仍活跃或已发出网页请求；不会自动恢复、重派、续期。</p>
  </div>;
}
export default function NativeSignalBackgroundWatchPanel({disabled=false,onBusyChange,canStart}:Props){
  const bound=desktop.nativeSignalBackgroundWatchAvailable?.()===true,[platform,setPlatform]=useState(false);
  // Bindings alone do not establish the local OS capability. This is a single
  // read-only availability probe, not a mandate/history/source read.
  useEffect(()=>{
    let alive=true;setPlatform(false);
    if(bound)void Promise.resolve().then(()=>alive?desktop.signalBackgroundWatchAvailable?.():false)
      .then(v=>{if(alive)setPlatform(v===true);},()=>{if(alive)setPlatform(false);});
    return()=>{alive=false;};
  },[bound]);
  const op=usePanelOperation(),busyRef=useRef(false),busyCallback=useRef(onBusyChange);busyCallback.current=onBusyChange;
  useEffect(()=>()=>{if(busyRef.current){busyRef.current=false;busyCallback.current?.(false);}},[]);
  const [id,setID]=useState(""),[snapshot,setSnapshot]=useState<NativeSignalTrackView>(),[duration,setDuration]=useState("60"),[plan,setPlan]=useState<NativeSignalBackgroundWatchPreview>(),[consent,setConsent]=useState(false),
    [coldMandate,setColdMandate]=useState(""),[coldRevision,setColdRevision]=useState(""),[coldWatch,setColdWatch]=useState(""),[result,setResult]=useState<NativeSignalBackgroundWatchView>(),[message,setMessage]=useState(""),[error,setError]=useState(""),
    [history,setHistory]=useState<NativeSignalBackgroundWatchHistory>(),[historyError,setHistoryError]=useState(""),[page,setPage]=useState(0),[clock,setClock]=useState(0);
  const selectedHistory=useRef<Attempt>(),locked=disabled||op.busy||!bound||!platform;
  const deadline=[instant(snapshot?.until),utc(plan?.valid_until)].filter((v):v is bigint=>v!==undefined&&v>now()).sort((a,b)=>a<b?-1:a>b?1:0)[0];
  useEffect(()=>{if(deadline!==undefined){const t=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,Number((deadline-now())/ns)+1)));return()=>clearTimeout(t);}},[deadline,clock]);
  function start(){
    if(disabled||busyRef.current||!platform||desktop.nativeSignalBackgroundWatchAvailable?.()!==true||canStart?.()===false)return;
    const token=op.start();if(token!==undefined){busyRef.current=true;busyCallback.current?.(true);}return token;
  }
  function finish(t:number){if(op.current(t)){busyRef.current=false;op.finish(t);busyCallback.current?.(false);}}
  function resetPlan(){setPlan(undefined);setConsent(false);}
  function clearResult(){setResult(undefined);setMessage("");setError("");}
  function setColdFields(q:Original,a?:Attempt){selectedHistory.current=a;setColdMandate(q.mandate_id);setColdRevision(String(q.revision));setColdWatch(q.watch_id);clearResult();resetPlan();}
  function editCold(set:(v:string)=>void,value:string){if(locked||busyRef.current)return;selectedHistory.current=undefined;set(value);clearResult();resetPlan();}
  async function readMandate(){
    if(!matches(id,mandateID))return;const t=start();if(t===undefined)return;const owned=id;resetPlan();setSnapshot(undefined);clearResult();
    try{const v=await desktop.readSignalMandateStatusNative(owned);if(!op.current(t))return;
      if(!watchable(v,owned))throw new Error();setSnapshot(v);
      if(attempts.has(key({mandate_id:v.mandate_id,revision:v.revision!})))setMessage("这个原修订已有后台启动尝试或领取；不再重新启动。");
    }catch{if(op.current(t))setError("原委托无法核对为可进行后台一次公开检查的状态。尚未启动或联网。");}finally{finish(t);}
  }
  function request():NativeSignalBackgroundWatchRequest|undefined{
    if(!snapshot||!watchable(snapshot,id)||attempts.size>=limit||!integer(duration,1,1440))return;
    const q={mandate_id:snapshot.mandate_id,revision:snapshot.revision!,duration_minutes:Number(duration),max_checks:1 as const};
    if(attempts.has(key(q))||history?.items.some(r=>key(r)===key(q))||min(now()+BigInt(q.duration_minutes)*minute,instant(snapshot.until)!)<=instant(snapshot.next_at)!)return;
    return q;
  }
  async function preview(){
    const q=request(),s=snapshot;if(!q||!s)return;const t=start();if(t===undefined)return;resetPlan();clearResult();
    try{const p=await desktop.previewSignalBackgroundWatchNative(q);if(!op.current(t))return;if(!planOK(p,q,s))throw new Error();setPlan(p);}
    catch{if(op.current(t))setError("本次后台窗口无法核对；未启动或联网。")}finally{finish(t);}
  }
  async function launch(){
    const p=plan,q=request(),s=snapshot;if(!p||!q||!s||!consent||!planOK(p,q,s))return;const t=start();if(t===undefined)return;
    const o=original(p);remember({original:o,preview:p});setColdFields(o);setSnapshot(undefined);
    try{const r=await desktop.startSignalBackgroundWatchNative({...q,mode:"background",watch_id:p.watch_id,created_at:p.created_at,until:p.until,valid_until:p.valid_until,review_digest:p.review_digest,allow_background_public_read:true});
      if(!op.current(t))return;if(!receiptOK(r,p))throw new Error();
      if(r.status==="launch_requested")setMessage("已请求启动后台一次公开检查；不证明子进程仍活跃、已联网或已结算。");
      else setError("原后台启动结果尚未确认；只读核对原三个编号，不会重派。");
    }catch{if(op.current(t))setError("原后台启动结果无法核对；保留原三个编号，不会重派。");}finally{finish(t);}
  }
  async function loadHistory(){
    const t=start();if(t===undefined)return;setHistory(undefined);setHistoryError("");resetPlan();
    try{const h=await desktop.listSignalBackgroundWatchHistoryNative();if(!op.current(t))return;if(!validHistory(h))throw new Error();
      for(const r of h.items)remember({original:original(r),launchedAt:r.launched_at,until:r.until});setHistory(h);
    }catch{if(op.current(t))setHistoryError("本机后台信号值守记录无法核对；仍可手工输入原三个编号。");}finally{finish(t);}
  }
  function selectHistory(r:NativeSignalBackgroundWatchHistoryItem){
    if(locked||busyRef.current||!history?.items.includes(r))return;
    setColdFields(original(r),{original:original(r),launchedAt:r.launched_at,until:r.until});
  }
  function coldRequest():Original|undefined{
    if(!matches(coldMandate,mandateID)||!integer(coldRevision,1,Number.MAX_SAFE_INTEGER-1)||!matches(coldWatch,watchID))return;
    return {mandate_id:coldMandate,revision:Number(coldRevision),watch_id:coldWatch};
  }
  async function cold(){
    const q=coldRequest();if(!q)return;const t=start();if(t===undefined)return;resetPlan();clearResult();
    const known=attempts.get(key(q)),chosen=selectedHistory.current;
    // 用户手工输入错误的同修订编号不能挪用旧领取证明。
    const a=known??chosen;
    try{const v=await desktop.readSignalBackgroundWatchStatusNative(q);if(!op.current(t))return;
      if(!viewOK(v,q,a)||chosen&&!viewOK(v,q,chosen))throw new Error();
      if(v.launched_at&&v.until&&v.review_digest)remember({original:q,launchedAt:v.launched_at,until:v.until,proof:v.review_digest});
      setResult(v);
    }catch{if(op.current(t))setError("无法核对原后台三编号及回执；不能推断未启动、已联网或已结算。");}finally{finish(t);}
  }
  if(!bound||!platform)return null;
  const entries=Array.from(attempts.values()).reverse(),pages=Math.max(1,Math.ceil(entries.length/24)),currentPage=Math.min(page,pages-1);
  return <section className="ah-signal-evidence" aria-label="后台一次公开检查" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h3>后台一次公开检查</h3><p>可明确同意关闭 YiFold 窗口后仍在本机有限时间内等候原公开信号，最多读取原绑定网址一次，先扣原检查额度。不调用模型、不安排常驻服务、不自动重启或恢复；本机休眠、关机或中断可能没有完成。</p>
    <p>若不再需要，请在设置 → 个人资料 → 原委托检查与控制手动核对并明确暂停或撤回。控制不保证撤回已发生的公开读取，也不会自动终止某个子进程。</p>
    <label className="ah-signal-field">后台检查原委托编号<input value={id} disabled={locked} onChange={e=>{if(busyRef.current)return;setID(e.target.value);setSnapshot(undefined);resetPlan();clearResult();}}/></label>
    <button type="button" disabled={locked||!matches(id,mandateID)} onClick={()=>void readMandate()}>读取后台检查原委托</button>
    {snapshot&&<><dl><dt>原委托 / 修订</dt><dd>{snapshot.mandate_id} · {snapshot.revision}</dd><dt>原公开网址 / 定位词</dt><dd>{snapshot.source_url}<br/>{snapshot.match}</dd><dt>原截止 / 剩余次数</dt><dd>{snapshot.until} · {snapshot.checks!-snapshot.checks_performed!} 次</dd><dt>原下次时间</dt><dd>{snapshot.next_at}</dd></dl>
      <label className="ah-signal-field">最长后台公开检查分钟数<input value={duration} inputMode="numeric" disabled={locked} onChange={e=>{if(busyRef.current)return;setDuration(e.target.value);resetPlan();}}/></label>
      <p>1–1440 分钟，绝对窗口可能被原授权或原来源期限截短，必须包含下一次检查时间。最多一次，非后续轮询。</p>
      {attempts.has(key({mandate_id:snapshot.mandate_id,revision:snapshot.revision!}))&&<p>此原修订已有启动尝试或领取，不再启动后台窗口。</p>}
      {attempts.size>=limit&&<p>本会话原回执容量已满，不再启动新的后台窗口；仍可只读核对原编号。</p>}
      <button type="button" disabled={locked||!request()} onClick={()=>void preview()}>预览后台一次公开检查</button></>}
    {plan&&<div className="ah-signal-confirm"><h4>请核对后台一次公开检查窗口</h4>
      <p>原委托 {plan.mandate_id} · 修订 {plan.revision}<br/>原后台值守编号：{plan.watch_id}<br/>原来源 {plan.source_url}<br/>定位词 {plan.match}</p>
      <p>原下次时间 {plan.next_at}；本次绝对窗口 {plan.created_at} 至 {plan.until}；确认期限 {plan.valid_until}。原额度只允许本次最多一次访问。</p>
      <label style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" checked={consent} disabled={locked} onChange={e=>setConsent(e.target.checked)}/>同意本次有限后台窗口最多读取原公开网址一次</label>
      <button type="button" disabled={locked||!consent||!request()||!snapshot||!planOK(plan,request()!,snapshot)} onClick={()=>void launch()}>确认启动后台一次公开检查</button>
      <button type="button" disabled={locked} onClick={resetPlan}>取消后台检查预览</button></div>}
    {op.busy&&<p role="status">正在核对原后台值守…</p>}{error&&<p role="alert">{error}</p>}{message&&<p role="status">{message}</p>}
    {entries.length>0&&<details open={entries.length===1}><summary>本会话原后台值守编号（{entries.length}）</summary><p>仅保留已尝试或已核对的原三个编号，不表示活跃；选择仅填写原编号。</p>{entries.slice(currentPage*24,(currentPage+1)*24).map(a=><div key={key(a.original)}><p>{a.original.mandate_id} · 修订 {a.original.revision}<br/>{a.original.watch_id}</p><button type="button" aria-label={"选择本会话原后台信号值守编号："+a.original.watch_id} disabled={locked} onClick={()=>{if(!busyRef.current)setColdFields(a.original,a);}}>选择原三个编号（仅填写）</button></div>)}
      {pages>1&&<><p>第 {currentPage+1} / {pages} 页</p><button type="button" disabled={locked||currentPage===0} onClick={()=>setPage(currentPage-1)}>上一页后台原编号</button><button type="button" disabled={locked||currentPage>=pages-1} onClick={()=>setPage(currentPage+1)}>下一页后台原编号</button></>}</details>}
    <section className="ah-signal-evidence" aria-label="本机后台信号值守记录"><h4>本机后台信号值守记录</h4><p>本机有限领取索引，包含仅启动领取的原编号。它不是活跃、访问或结算证明；选中只填写原三个编号。</p>
      <button type="button" disabled={locked} onClick={()=>void loadHistory()}>{history?"重新读取本机后台信号值守记录":"读取本机后台信号值守记录"}</button>
      {historyError&&<p role="alert">{historyError}</p>}{history&&<><ReminderHistoryCoverage v={history}/>{history.items.map(r=><div key={r.watch_id} className="ah-signal-evidence"><p>{r.mandate_id} · 原修订 {r.revision}<br/>{r.watch_id}<br/>原启动领取 {r.launched_at}；原截止 {r.until}</p><button type="button" aria-label={"选择原后台信号值守编号："+r.watch_id} disabled={locked} onClick={()=>selectHistory(r)}>选择原编号（仅填写）</button></div>)}</>}
    </section>
    <label className="ah-signal-field">原后台值守委托编号（只读核对）<input value={coldMandate} disabled={locked} onChange={e=>editCold(setColdMandate,e.target.value)}/></label>
    <label className="ah-signal-field">原后台值守修订（只读核对）<input inputMode="numeric" value={coldRevision} disabled={locked} onChange={e=>editCold(setColdRevision,e.target.value)}/></label>
    <label className="ah-signal-field">原后台值守编号（只读核对）<input value={coldWatch} disabled={locked} onChange={e=>editCold(setColdWatch,e.target.value)}/></label>
    <button type="button" disabled={locked||!coldRequest()} onClick={()=>void cold()}>只读核对原后台信号值守</button>
    {result&&<BackgroundResult v={result}/>}
  </section>;
}
