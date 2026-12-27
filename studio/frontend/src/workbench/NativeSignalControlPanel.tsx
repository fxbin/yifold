import {useEffect,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeSignalTrackView,NativeSignalTrackActionReceipt} from "../desktop/types";
import {digest,itemID,mandateID,line,publicURL,usePanelOperation} from "./nativeCaptureFields";

type Action="tick"|"pause"|"resume"|"revoke";
const actionLabels:Record<Action,string>={tick:"单次公开检查",pause:"暂停跟踪",resume:"恢复跟踪",revoke:"撤回跟踪"};
const phaseLabels:Record<string,string>={due:"已到检查时间",waiting:"等待下一次",paused:"已暂停",revoked:"已撤回",expired:"期限已到",exhausted:"额度用尽",review_change:"发现变化，待核对",source_lost:"原来源失效",needs_review:"待复核",clock_regressed:"时钟异常"};
const resultLabels:Record<string,string>={pending:"检查结果未知，禁止再次派发",unavailable:"来源未能核对（已扣次数）",source_lost:"原来源已失效",same:"摘录与比较基准一致",changed:"摘录变化，待核对",acknowledged:"变化已核对"};
const stateLabels:Record<string,string>={active:"有效",paused:"暂停",revoked:"撤回"};
const bounded=(v:unknown,a:number,b:number)=>typeof v==="number"&&Number.isSafeInteger(v)&&v>=a&&v<=b;
const labeled=(m:Record<string,string>,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(m,k);
const at=(s:unknown)=>typeof s==="string"?Date.parse(s):NaN;
function validView(v:NativeSignalTrackView,id:string){
  if(!v||v.status!=="created"||v.mandate_id!==id||!mandateID.test(id)||!v.record_id||!itemID.test(v.record_id)||!line(v.title,256)||
    !labeled(stateLabels,v.state)||!labeled(phaseLabels,v.phase)||!bounded(v.revision,1,Number.MAX_SAFE_INTEGER)||
    !bounded(v.checks,1,512)||!bounded(v.checks_performed,0,v.checks!)||!bounded(v.interval_ns,900000000000,2592000000000000)||
    !(at(v.created_at)<=at(v.next_at))||!(at(v.created_at)<at(v.until))||typeof v.tick_allowed!=="boolean")return false;
  if((v.state==="revoked")!==(v.phase==="revoked"))return false;
  if(v.phase==="paused"&&v.state!=="paused")return false;
  if((v.source_url!==undefined||v.match!==undefined)&&(!publicURL(v.source_url)||!line(v.match,512)))return false;
  if(v.checks_performed===0&&v.last_check!==undefined)return false;
  if(v.checks_performed!>0&&(!v.last_check||!labeled(resultLabels,v.last_check.result)||!digest.test(v.last_check.digest)||
     !(at(v.last_check.at)>=at(v.created_at)&&at(v.last_check.at)<at(v.until))))return false;
  if(v.tick_allowed&&(!publicURL(v.source_url)||!line(v.match,512)||v.phase!=="due"||v.state!=="active"||v.checks_performed!>=v.checks!||v.last_check?.result==="pending"))return false;
  return true;
}
function can(v:NativeSignalTrackView,a:Action){
  if(v.revision===Number.MAX_SAFE_INTEGER||v.state==="revoked"||v.phase==="clock_regressed")return false;
  if(a==="revoke")return true;
  if(!(at(v.until)>Date.now()))return false;
  if(a==="tick")return !!v.tick_allowed&&v.phase==="due"&&v.state==="active"&&at(v.next_at)<=Date.now()&&v.checks_performed!<v.checks!&&v.last_check?.result!=="pending"&&publicURL(v.source_url)&&line(v.match,512);
  if(a==="pause")return v.state==="active"&&(v.phase==="due"||v.phase==="waiting");
  return v.state==="paused"&&v.phase==="paused";
}
function sameCheck(a:NativeSignalTrackView["last_check"],b:NativeSignalTrackView["last_check"]){
  return a&&b?a.at===b.at&&a.result===b.result&&a.digest===b.digest:a===b;
}
function verified(r:NativeSignalTrackActionReceipt,v:NativeSignalTrackView,a:Action){
  const n=r.view;
  if(r.status!=="applied"||!n||!validView(n,v.mandate_id)||r.new_revision!==v.revision!+1||n.revision!==r.new_revision||
    n.record_id!==v.record_id||n.title!==v.title||n.interval_ns!==v.interval_ns||n.checks!==v.checks||n.created_at!==v.created_at||n.until!==v.until)return false;
  if(a==="tick")return n.state===v.state&&n.checks_performed===v.checks_performed!+1&&!!n.last_check&&n.last_check.result!=="pending"&&
    (!v.last_check||at(n.last_check.at)>=at(v.last_check.at))&&(!n.source_url||n.source_url===v.source_url&&n.match===v.match);
  return n.state===({pause:"paused",resume:"active",revoke:"revoked"})[a]&&n.checks_performed===v.checks_performed&&n.next_at===v.next_at&&sameCheck(n.last_check,v.last_check);
}
function Snapshot({view:v}:{view:NativeSignalTrackView}){
  return <dl><dt>委托编号 / 标题</dt><dd>{v.mandate_id}<br/>{v.title}</dd><dt>当前状态 / 修订</dt><dd>{stateLabels[v.state!]} · {phaseLabels[v.phase!]} · 修订 {v.revision}</dd>
    <dt>原信号编号</dt><dd>{v.record_id}</dd>{v.source_url&&<><dt>原绑定公开网址 / 定位词</dt><dd>{v.source_url}<br/>{v.match}</dd></>}
    <dt>原绝对期限</dt><dd>{v.created_at} 至 {v.until}</dd><dt>检查间隔 / 已用次数</dt><dd>每 {v.interval_ns!/60000000000} 分钟 · {v.checks_performed} / {v.checks} 次；剩余 {v.checks!-v.checks_performed!} 次</dd>
    <dt>下一次时间（不代表已运行）</dt><dd>{v.next_at}</dd>
    {v.last_check&&<><dt>最近一次观察</dt><dd>{resultLabels[v.last_check.result]}<br/>{v.last_check.at}<br/>{v.last_check.digest}</dd></>}
  </dl>;
}
export default function NativeSignalControlPanel(){
  const op=usePanelOperation();
  const [id,setID]=useState(""),[snapshot,setSnapshot]=useState<NativeSignalTrackView>(),[receipt,setReceipt]=useState<NativeSignalTrackView>(),[action,setAction]=useState<Action>(),[message,setMessage]=useState(""),[error,setError]=useState("");
  const [clock,setClock]=useState(0);
  const expiry=at(snapshot?.until);
  useEffect(()=>{if(expiry>Date.now()){const t=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,expiry-Date.now()+1)));return()=>clearTimeout(t);}},[expiry,clock]);
  function clear(){setSnapshot(undefined);setReceipt(undefined);setAction(undefined);setMessage("");setError("");}
  async function read(){
    if(!mandateID.test(id))return;const token=op.start();if(token===undefined)return;const original=id;clear();
    try{
      const v=await desktop.readSignalMandateStatusNative(original);
      if(!op.current(token))return;
      if(!v||v.mandate_id!==original)throw new Error();
      if(v.status==="not_found"||v.status==="unconfirmed"){
        if(Object.keys(v).some(k=>!["status","mandate_id"].includes(k)))throw new Error();
        setMessage(v.status==="not_found"?"未找到此编号的委托。":"未确认原委托状态。");return;
      }
      if(!validView(v,original))throw new Error();
      setSnapshot(v);
    }catch{if(op.current(token))setError("原委托状态无法核对；不能继续检查或控制。");}
    finally{op.finish(token);}
  }
  async function confirm(){
    if(!snapshot||!action||!can(snapshot,action)||snapshot.mandate_id!==id){setAction(undefined);setError("原委托或预览期限已变化，请先冷读原编号。");return;}
    const v=snapshot,a=action,token=op.start();if(token===undefined)return;clear();
    try{
      const r=a==="tick"?await desktop.tickSignalMandateNative({mandate_id:v.mandate_id,revision:v.revision!,allow_public_read:true}):
        await desktop.controlSignalMandateNative({mandate_id:v.mandate_id,revision:v.revision!,action:a});
      if(!op.current(token))return;
      if(!r||r.mandate_id!==v.mandate_id||r.action!==a||r.base_revision!==v.revision)throw new Error();
      if(r.status==="unconfirmed"){
        if(Object.keys(r).some(k=>!["mandate_id","action","base_revision","status"].includes(k)))throw new Error();
        setError(a==="tick"?"执行结果尚未核对，可能已消耗检查额度。请只读核对原编号，不会重试。":"控制结果尚未核对。请只读核对原编号，不会重试。");return;
      }
      if(!verified(r,v,a))throw new Error();
      setReceipt(r.view!);
      setMessage(a==="tick"?"已核对本次单次检查的实际记录；不会自动发起下一次检查。":"本机控制已生效；未联网，也没有启动检查。");
    }catch{if(op.current(token))setError("操作未能确认，不能判断是否已执行。请只读核对原编号，不会重试。");}
    finally{op.finish(token);}
  }
  const displayed=receipt??snapshot;
  return <section className="ah-signal-evidence" style={{overflowWrap:"anywhere",minWidth:0}} aria-label="原委托检查与控制">
    <h3>原委托检查与控制</h3><p>凭原编号明确读取状态与修订。以下每次操作需逐一核对和确认，不会自动联网、轮询、重试或启动后台服务。</p>
    <label className="ah-signal-field">原委托编号<input value={id} disabled={op.busy} onChange={e=>{setID(e.target.value);clear();}}/></label>
    <button type="button" disabled={op.busy||!mandateID.test(id)} onClick={()=>void read()}>读取原委托状态</button>
    {op.busy&&<p role="status">正在核对原委托…</p>}{error&&<p role="alert">{error}</p>}{message&&<p role="status">{message}</p>}
    {displayed&&<><Snapshot view={displayed}/>{displayed.last_check?.result==="pending"&&<p>原检查结果仍未知；即使到下一次时间，也不得再次派发检查。仍可按当前状态明确暂停、恢复或撤回。</p>}</>}
    {snapshot&&<>
      <div className="ah-signal-fields">{(Object.keys(actionLabels) as Action[]).map(a=><button type="button" key={a} disabled={op.busy||!can(snapshot,a)} onClick={()=>{setAction(a);setError("");}}>预览{actionLabels[a]}</button>)}</div>
      {action&&<div className="ah-signal-confirm"><h4>请确认：{actionLabels[action]}</h4><p>编号 {snapshot.mandate_id} · 原修订 {snapshot.revision}</p>
        {action==="tick"?<><p>将读取原绑定公开网址一次（{snapshot.source_url}），定位词为 {snapshot.match}；先扣一次检查额度，不调用模型。即使来源未能核对也可能已扣次。</p><p>绝对截止 {snapshot.until}；剩余 {snapshot.checks!-snapshot.checks_performed!} 次。本次不会改变原来源、自动保存新摘录或自动推进比较基准。</p></>:
          <><p>仅修改本机原委托状态，不读取网页、调用模型或执行检查。原绝对截止、间隔、历史及额度保持不变。</p>{action==="revoke"&&<p>撤回后无法恢复此委托，但历史不删除。</p>}</>}
        <button type="button" disabled={op.busy||!can(snapshot,action)} onClick={()=>void confirm()}>{action==="tick"?"确认公开检查（联网一次）":`确认${actionLabels[action]}（仅本机）`}</button>
        <button type="button" disabled={op.busy} onClick={()=>setAction(undefined)}>取消本次预览</button>
      </div>}
    </>}
    {receipt&&<p>后续操作请重新读取这个原编号，核对最新修订。</p>}
  </section>;
}
