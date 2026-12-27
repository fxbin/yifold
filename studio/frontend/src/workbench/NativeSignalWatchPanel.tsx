import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeSignalTrackView,NativeSignalWatchRequest,NativeSignalWatchPreview,NativeSignalWatchView} from "../desktop/types";
import {digest,itemID,mandateID,line,publicURL,usePanelOperation} from "./nativeCaptureFields";

type Props={onActiveChange:(value:boolean)=>void};
const watchID=/^watch_[0-9a-f]{64}$/;
const at=(s:unknown)=>typeof s==="string"?Date.parse(s):NaN;
const bounded=(v:unknown,a:number,b:number)=>typeof v==="number"&&Number.isSafeInteger(v)&&v>=a&&v<=b;
const integer=(s:string,min:number,max:number)=>/^[1-9][0-9]*$/.test(s)&&bounded(Number(s),min,max);
const labels:Record<string,string>={not_found:"未找到原值守",ended:"值守已结束",unconfirmed:"值守结果尚未核对",running:"值守运行中",stopping:"停止请求处理中"};
const lastLabels:Record<string,string>={same:"摘录与基准一致",changed:"发现变化，停止值守",unavailable:"未能核对来源，停止值守",source_lost:"原来源失效，停止值守",pending:"结果未知，停止值守",acknowledged:"变化已核对"};
const reasons:Record<string,string>={elapsed:"到达绝对截止",budget:"达到本次额度",changed:"发现变化",source_lost:"原来源失效",unavailable:"未能核对来源",control_changed:"原授权或控制发生变化",pending:"检查结果仍未知",cancelled:"本次值守已取消",unknown:"结果尚未核对"};
const has=(map:Record<string,string>,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(map,k);
function watchable(v:NativeSignalTrackView,id:string){
  return !!v&&v.status==="created"&&v.mandate_id===id&&mandateID.test(id)&&v.state==="active"&&(v.phase==="waiting"||v.phase==="due"&&v.tick_allowed===true)&&
    bounded(v.revision,1,Number.MAX_SAFE_INTEGER-1)&&!!v.record_id&&itemID.test(v.record_id)&&line(v.title,256)&&publicURL(v.source_url)&&line(v.match,512)&&
    bounded(v.interval_ns,900000000000,2592000000000000)&&bounded(v.checks,1,512)&&bounded(v.checks_performed,0,v.checks!-1)&&at(v.until)>Date.now()&&
    at(v.next_at)<at(v.until)&&at(v.next_at)>=at(v.created_at)&&typeof v.tick_allowed==="boolean"&&v.last_check?.result!=="pending"&&
    (v.checks_performed===0?!v.last_check:!!v.last_check&&has(lastLabels,v.last_check.result)&&digest.test(v.last_check.digest)&&at(v.last_check.at)<=Date.now());
}
function matched(v:NativeSignalWatchPreview,q:NativeSignalWatchRequest,s:NativeSignalTrackView){
  const created=at(v.created_at),until=at(v.until),valid=at(v.valid_until);
  return !!v&&v.status==="reviewable"&&watchID.test(v.watch_id)&&v.mandate_id===q.mandate_id&&v.revision===q.revision&&v.record_id===s.record_id&&v.source_url===s.source_url&&v.match===s.match&&
    digest.test(v.review_digest)&&v.duration_minutes===q.duration_minutes&&v.max_checks===q.max_checks&&v.checks===s.checks&&v.checks_performed===s.checks_performed&&v.interval_ns===s.interval_ns&&v.next_at===s.next_at&&v.mandate_until===s.until&&
    created<=Date.now()&&until>created&&until-created<=q.duration_minutes*60000&&until<=at(s.until)&&until>at(s.next_at)&&valid>Date.now()&&valid===Math.min(until,created+300000);
}
function validView(v:NativeSignalWatchView,id:string,p?:NativeSignalWatchPreview){
  if(!v||v.watch_id!==id||!watchID.test(id)||!has(labels,v.status))return false;
  if(v.status==="not_found")return Object.keys(v).every(k=>k==="watch_id"||k==="status");
  if(v.status==="running"||v.status==="stopping")return !!v.review_digest&&digest.test(v.review_digest)&&(!p||v.review_digest===p.review_digest)&&Object.keys(v).every(k=>["watch_id","status","review_digest"].includes(k));
  if(v.status==="unconfirmed"&&v.mandate_id===undefined)return Object.keys(v).every(k=>k==="watch_id"||k==="status");
  if(v.status==="unconfirmed"&&v.last_revision===undefined)return !!v.mandate_id&&mandateID.test(v.mandate_id)&&!!v.review_digest&&digest.test(v.review_digest)&&bounded(v.base_revision,1,Number.MAX_SAFE_INTEGER)&&v.reason==="unknown"&&
    (!p||v.mandate_id===p.mandate_id&&v.review_digest===p.review_digest&&v.base_revision===p.revision)&&Object.keys(v).every(k=>["watch_id","status","mandate_id","review_digest","base_revision","reason"].includes(k));
  return !!v.mandate_id&&mandateID.test(v.mandate_id)&&!!v.review_digest&&digest.test(v.review_digest)&&
    bounded(v.base_revision,1,Number.MAX_SAFE_INTEGER)&&bounded(v.last_revision,v.base_revision!,Number.MAX_SAFE_INTEGER)&&bounded(v.max_checks,1,8)&&
    bounded(v.checks_attempted,0,v.max_checks!)&&bounded(v.checks_confirmed,0,v.checks_attempted!)&&v.last_revision===v.base_revision!+v.checks_confirmed!&&at(v.started_at)<=at(v.until)&&
    has(reasons,v.reason)&&(v.checks_confirmed===0?v.last_result===undefined:!!v.last_result&&["same","changed","source_lost","unavailable"].includes(v.last_result))&&
    (v.status!=="ended"||v.checks_confirmed===v.checks_attempted&&!["unknown","pending"].includes(v.reason!)&&(v.reason!=="budget"||v.checks_confirmed===v.max_checks)&&(v.reason!=="changed"||v.last_result==="changed")&&(v.reason!=="unavailable"||v.last_result==="unavailable"))&&
    (!p||v.mandate_id===p.mandate_id&&v.review_digest===p.review_digest&&v.base_revision===p.revision&&v.max_checks===p.max_checks&&v.until===p.until&&
      at(v.started_at)>=at(p.created_at)&&at(v.started_at)<=at(p.valid_until)&&v.last_revision!<=p.revision+p.max_checks);
}
function View({v}:{v:NativeSignalWatchView}){
  return <dl><dt>原值守编号 / 实际状态</dt><dd>{v.watch_id}<br/>{labels[v.status]}</dd>
    {v.mandate_id&&<><dt>原委托 / 修订</dt><dd>{v.mandate_id} · {v.base_revision}{v.last_revision!==undefined?" → "+v.last_revision:"（最终修订未知）"}</dd></>}
    {v.checks_confirmed!==undefined&&<><dt>已结算 / 已尝试 / 上限</dt><dd>{v.checks_confirmed} / {v.checks_attempted} / {v.max_checks}</dd><dt>实际启动与绝对截止</dt><dd>{v.started_at} 至 {v.until}</dd></>}
    {v.last_result&&<><dt>最后一次结果</dt><dd>{lastLabels[v.last_result]}</dd></>}{v.reason&&<><dt>停止或状态原因</dt><dd>{reasons[v.reason]}</dd></>}
  </dl>;
}
export default function NativeSignalWatchPanel({onActiveChange}:Props){
  const op=usePanelOperation(),alive=useRef(true),stopBusy=useRef(false),active=useRef(false),watchRef=useRef("");
  const consumed=useRef(new Set<string>());
  const [live,setLive]=useState<NativeSignalWatchView>();
  const [id,setID]=useState(""),[snapshot,setSnapshot]=useState<NativeSignalTrackView>(),[duration,setDuration]=useState("60"),[checks,setChecks]=useState("1"),[preview,setPreview]=useState<NativeSignalWatchPreview>(),
    [current,setCurrent]=useState<NativeSignalWatchPreview>(),[result,setResult]=useState<NativeSignalWatchView>(),[error,setError]=useState(""),[message,setMessage]=useState(""),
    [stopMessage,setStopMessage]=useState(""),[stopping,setStopping]=useState(false),[requested,setRequested]=useState(false),[running,setRunning]=useState(false),[manualID,setManualID]=useState(""),[clock,setClock]=useState(0);
  useEffect(()=>{alive.current=true;return()=>{alive.current=false;};},[]);
  const deadline=Math.min(...[at(snapshot?.until),at(preview?.valid_until)].filter(t=>t>Date.now()));
  useEffect(()=>{if(Number.isFinite(deadline)){const t=setTimeout(()=>setClock(v=>v+1),Math.min(2147483647,Math.max(1,deadline-Date.now()+1)));return()=>clearTimeout(t);}},[deadline,clock]);
  const busy=op.busy||running||stopping;
  function reset(){setPreview(undefined);setError("");setMessage("");}
  function revisionKey(v:NativeSignalTrackView){return v.mandate_id+":"+v.revision;}
  async function read(){
    if(live||!mandateID.test(id))return;const t=op.start();if(t===undefined)return;reset();setSnapshot(undefined);
    try{
      const v=await desktop.readSignalMandateStatusNative(id);if(!op.current(t))return;
      if(!watchable(v,id))throw new Error();
      setSnapshot(v);
      if(consumed.current.has(revisionKey(v)))setError("这次原修订的值守窗口已消费。不能再启动；需先冷读并由用户明确控制产生新修订。");
    }catch{if(op.current(t))setError("原委托目前无法核对为可值守状态。请核对原编号；不会联网或启动。");}
    finally{op.finish(t);}
  }
  function request():NativeSignalWatchRequest|undefined{
    const s=snapshot,n=Date.now();
    if(live||!s||!watchable(s,id)||result?.status==="running"||result?.status==="stopping"||consumed.current.has(revisionKey(s))||!integer(duration,1,1440)||!integer(checks,1,Math.min(8,s.checks!-s.checks_performed!,Number.MAX_SAFE_INTEGER-s.revision!))||
      Math.min(n+Number(duration)*60000,at(s.until))<=at(s.next_at))return;
    return {mandate_id:s.mandate_id,revision:s.revision!,duration_minutes:Number(duration),max_checks:Number(checks)};
  }
  async function prepare(){
    const q=request(),s=snapshot;if(!q||!s)return;const t=op.start();if(t===undefined)return;reset();
    try{
      const p=await desktop.previewSignalWatchNative(q);if(!op.current(t))return;
      if(!matched(p,q,s))throw new Error();
      setPreview(p);
    }catch{if(op.current(t))setError("无法核对这次值守窗口，请重新读取原委托。没有启动值守。");}
    finally{op.finish(t);}
  }
  async function start(){
    const p=preview,q=request(),s=snapshot;if(!p||!q||!s||!matched(p,q,s)||active.current)return;
    const t=op.start();if(t===undefined)return;
    active.current=true;consumed.current.add(revisionKey(s));setPreview(undefined);setSnapshot(undefined);setCurrent(p);setManualID(p.watch_id);watchRef.current=p.watch_id;
    setResult(undefined);setError("");setMessage("");setStopMessage("");setRequested(false);setRunning(true);onActiveChange(true);
    let settled=false;
    try{
      const v=await desktop.startSignalWatchNative({...q,watch_id:p.watch_id,created_at:p.created_at,until:p.until,valid_until:p.valid_until,review_digest:p.review_digest,allow_public_read:true});
      if(!op.current(t))return;
      if(!validView(v,p.watch_id,p)||(v.status!=="ended"&&v.status!=="unconfirmed"))throw new Error();
      settled=true;setResult(v);if(v.status==="ended")setMessage("本次前台值守已结束。不会自动启动下一窗口。");
      else setError("本次值守结果尚未确认。请只读核对原值守编号，不能重复启动该修订。");
    }catch{if(op.current(t))setError("值守结果无法核对，不能判断是否已启动或终止。请只读核对原值守编号，不会重试。");}
    finally{
      active.current=false;
      if(alive.current){setRunning(false);if(!settled)setLive({watch_id:p.watch_id,review_digest:p.review_digest,status:"unconfirmed"});}
      op.finish(t);if(settled)onActiveChange(false);
    }
  }
  async function cold(){
    if(!watchID.test(manualID)||live&&manualID!==live.watch_id)return;const t=op.start();if(t===undefined)return;const original=manualID;watchRef.current=original;
    setError("");setMessage("");setStopMessage("");setRequested(false);setPreview(undefined);setSnapshot(undefined);setResult(undefined);
    const bound=current?.watch_id===original?current:undefined;if(!bound)setCurrent(undefined);
    try{
      const v=await desktop.readSignalWatchStatusNative(original);if(!op.current(t))return;
      if(!validView(v,original,bound)||live&&v.review_digest!==undefined&&v.review_digest!==live.review_digest||
        live?.status==="stopping"&&v.status==="running")throw new Error();
      if(v.status==="running"||v.status==="stopping"){
        if(!live)onActiveChange(true);
        setLive(v);
      }else if(live){
        setLive(undefined);onActiveChange(false);
      }
      setResult(v);
      if(v.mandate_id&&v.base_revision!==undefined)consumed.current.add(v.mandate_id+":"+v.base_revision);
      if(v.status==="unconfirmed")setError("原值守结果尚未确认。不会自动续跑或重试。");
    }catch{if(op.current(t))setError("无法核对原值守编号，不能当成不存在或已停止。");}
    finally{op.finish(t);}
  }
  const stopTarget=running&&current?{watch_id:current.watch_id,review_digest:current.review_digest}:(live?.status==="running"||live?.status==="unconfirmed")&&live.review_digest?{watch_id:live.watch_id,review_digest:live.review_digest}:undefined;
  async function stop(){
    const target=stopTarget;if(!target||stopBusy.current||requested)return;
    stopBusy.current=true;setStopping(true);setStopMessage("");
    try{
      const v=await desktop.requestSignalWatchStopNative(target);
      if(!alive.current||watchRef.current!==target.watch_id)return;
      if(!v||v.watch_id!==target.watch_id||v.review_digest!==target.review_digest)throw new Error();
      if(v.status==="stopping"){
        setRequested(true);if(live?.watch_id===target.watch_id)setLive({...live,status:"stopping"});setStopMessage("已核对本次停止请求；只有原值守终结回执才能确认已结束。");
      }else setStopMessage("停止请求尚未核对；请核对原值守状态，不会自动重试。");
    }catch{if(alive.current&&watchRef.current===target.watch_id)setStopMessage("停止请求结果尚未确认，不会自动重试。");}
    finally{stopBusy.current=false;if(alive.current)setStopping(false);}
  }
  return <section className="ah-signal-evidence" aria-label="前台限时值守" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h3>前台限时值守</h3><p>在本次明确授权的绝对截止和额度内，前台按原固定间隔检查同一公开来源。出现变化、失败、未知或权限变化即停止；不安装常驻服务、不自动续跑或恢复。</p>
    <label className="ah-signal-field">值守原委托编号<input value={id} disabled={busy||!!live} onChange={e=>{reset();setSnapshot(undefined);setID(e.target.value);}}/></label>
    <button type="button" disabled={busy||!!live||!mandateID.test(id)} onClick={()=>void read()}>读取值守原委托</button>
    {snapshot&&<><dl><dt>原委托 / 修订</dt><dd>{snapshot.mandate_id} · {snapshot.revision}</dd><dt>原公开网址 / 定位词</dt><dd>{snapshot.source_url}<br/>{snapshot.match}</dd><dt>原截止 / 剩余次数</dt><dd>{snapshot.until} · {snapshot.checks!-snapshot.checks_performed!} 次</dd><dt>固定间隔 / 下次时间</dt><dd>每 {snapshot.interval_ns!/60000000000} 分钟 · {snapshot.next_at}</dd></dl>
      <label className="ah-signal-field">最长值守分钟数<input type="number" min={1} max={1440} value={duration} disabled={busy} onChange={e=>{reset();setDuration(e.target.value);}}/></label>
      <label className="ah-signal-field">本次最多检查次数<input type="number" min={1} max={8} value={checks} disabled={busy} onChange={e=>{reset();setChecks(e.target.value);}}/></label>
      <p>最多 24 小时、8 次；绝对截止可能被原授权截短，以预览为准。窗口内必须至少有一次到期检查。</p><button type="button" disabled={busy||!request()} onClick={()=>void prepare()}>预览前台值守</button>
    </>}
    {preview&&<div className="ah-signal-confirm"><h4>请确认精确值守窗口</h4><p>原值守编号：{preview.watch_id}</p><p>原委托 {preview.mandate_id} · 修订 {preview.revision} · 原来源 {preview.source_url} · 定位词 {preview.match}</p>
      <p>绝对截止 {preview.until} · 最多 {preview.max_checks} 次 · 固定间隔 {preview.interval_ns/60000000000} 分钟；本预览需在 {preview.valid_until} 前确认。</p>
      <p>开始后每次到期检查会访问这个原公开网址，先扣原额度。提前停止或未知结果后也不得重新启动同一个原修订的值守窗口。</p>
      <button type="button" disabled={busy||!snapshot||!request()||at(preview.valid_until)<=Date.now()} onClick={()=>void start()}>确认启动前台值守（允许公开读取）</button><button type="button" disabled={busy} onClick={()=>setPreview(undefined)}>取消值守预览</button>
    </div>}
    {running&&current&&<div className="ah-signal-confirm"><h4>正在等待原前台值守结算</h4><p>原值守编号：{current.watch_id}；截止 {current.until}，最多 {current.max_checks} 次。</p><p>此次等待不代表每次检查均已执行；要提前结束，请请求停止并等待原值守结算。</p></div>}
    {live&&<p>{live.status==="unconfirmed"?"无法确认原前台调用是否已经结束。":"最近已核对原值守仍有前台调用。"} 原值守 {live.watch_id}；请手动只读此编号核对状态，或明确请求停止。核对终态前不能离开。</p>}
    {stopTarget&&<button type="button" disabled={stopping||requested} onClick={()=>void stop()}>请求停止原值守</button>}
    {stopMessage&&<p role="status">{stopMessage}</p>}
    {error&&<p role="alert">{error}</p>}{message&&<p role="status">{message}</p>}{result&&<View v={result}/>}
    <label className="ah-signal-field">原值守编号（只读核对）<input value={manualID} disabled={busy||!!live} onChange={e=>{if(live||busy)return;setManualID(e.target.value);watchRef.current=e.target.value;setResult(undefined);setCurrent(undefined);setStopMessage("");setRequested(false);}}/></label>
    <button type="button" disabled={busy||!watchID.test(manualID)||!!live&&manualID!==live.watch_id} onClick={()=>void cold()}>只读核对原值守状态</button><p>结束或未知后可根据这个编号手工核对，不会再次启动。要开始新值守需明确产生新修订并重新授权。</p>
  </section>;
}
