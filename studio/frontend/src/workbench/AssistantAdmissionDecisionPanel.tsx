/** 独立用户级模型准入：明确原探测、只读核对旧链头、二次人工决定、原号冷查。 */
import {useEffect,useLayoutEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {AssistantAdmissionPreview,AssistantAdmissionView} from "../desktop/types";

export type AssistantAdmissionLocator={probeId:string;serial:number};
type Props={disabled?:boolean;onBusyChange?:(value:boolean)=>void;canStart?:()=>boolean;locator?:AssistantAdmissionLocator};
type Operation="idle"|"preview"|"confirm"|"lookup";
type Pin={review?:string;oldHead?:string;decision?:string};
const probeID=/^probe_[0-9a-f]{32}$/;
const digest=/^sha256:[0-9a-f]{64}$/;
const protocols=new Set(["openai-chat-completions","anthropic-messages","openai-responses","gemini-generate-content"]);
const reasons:Record<string,string>={missing_connector:"没有用户级模型连接配置",invalid_connector:"当前用户级连接配置无效或不安全",probe_not_completed:"原编号没有可核验的完整合成探测证据",probe_changed:"当前配置或原探测证据已经变化，请重新核对",admission_invalid:"在档准入链无法核对",admission_consumed:"原探测准入决定已经领取，请查询原准入状态"};
const labels:Record<string,string>={none:"尚无准入决定",admitted:"已准入",rejected:"已拒绝"};
const label=(s:unknown):s is string=>typeof s==="string"&&!!s&&new TextEncoder().encode(s).byteLength<=256&&s.trim()===s&&!/[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u.test(s);
function origin(s:unknown):s is string {if(!label(s)||!/^https?:\/\/[^\s\\/?#@]+$/i.test(s))return false;try{const u=new URL(s),loopback=u.hostname==="localhost"||u.hostname==="[::1]"||/^127(?:\.[0-9]{1,3}){3}$/.test(u.hostname);return !!u.hostname&&!u.username&&!u.password&&u.pathname==="/"&&!u.search&&!u.hash&&(u.protocol==="https:"||(u.protocol==="http:"&&loopback));}catch{return false;}}
const safeDigest=(s:unknown):s is string=>typeof s==="string"&&digest.test(s);
function validPreview(p:AssistantAdmissionPreview,id:string){
  if(!p||p.probe_id!==id)return false;
  if(p.status==="blocked")return !!p.reason&&Object.prototype.hasOwnProperty.call(reasons,p.reason)&&!p.probe_preview_digest&&!p.evidence_fingerprint&&!p.provider_id&&!p.model&&!p.protocol&&!p.endpoint_origin&&!p.endpoint_identity&&!p.admission_mode&&!p.current_decision&&!p.supersedes&&!p.review_digest;
  if(p.reason||!safeDigest(p.probe_preview_digest)||!safeDigest(p.evidence_fingerprint)||p.probe_preview_digest===p.evidence_fingerprint||!label(p.provider_id)||!label(p.model)||!p.protocol||!protocols.has(p.protocol)||!origin(p.endpoint_origin)||!safeDigest(p.endpoint_identity)||
    (p.admission_mode!=="required"&&p.admission_mode!=="optional")||!p.current_decision||!Object.prototype.hasOwnProperty.call(labels,p.current_decision))return false;
  if(p.current_decision==="none"?!!p.supersedes:!safeDigest(p.supersedes))return false;
  if(p.status==="already_admitted")return p.current_decision==="admitted"&&!p.review_digest;
  return p.status==="reviewable"&&safeDigest(p.review_digest)&&![p.probe_preview_digest,p.evidence_fingerprint,p.endpoint_identity,p.supersedes].includes(p.review_digest);
}
function validView(v:AssistantAdmissionView,id:string,pin:Pin|undefined,direct:boolean){
  if(!v||v.probe_id!==id||(direct&&v.state!=="admitted"))return false;
  const knownHead=(v.head_decision==="admitted"||v.head_decision==="rejected")&&safeDigest(v.head_fingerprint);
  const absentHead=(!v.head_decision||v.head_decision==="none")&&!v.head_fingerprint;
  if(!knownHead&&!absentHead)return false;
  if(v.state==="not_applied")return !direct&&!pin?.decision&&!v.review_digest&&!v.decision_fingerprint;
  if(v.state==="unconfirmed")return !v.decision_fingerprint&&(!v.review_digest&&!direct||safeDigest(v.review_digest)&&(!pin?.review||pin.review===v.review_digest));
  if(!safeDigest(v.review_digest)||(pin?.review&&v.review_digest!==pin.review)||!safeDigest(v.decision_fingerprint)||v.decision_fingerprint===pin?.oldHead||(pin?.decision&&v.decision_fingerprint!==pin.decision)||!knownHead)return false;
  if(v.state==="admitted")return v.decision_fingerprint===v.head_fingerprint&&v.head_decision==="admitted";
  return v.state==="superseded"&&v.decision_fingerprint!==v.head_fingerprint;
}
function AdmissionStatus({v}:{v:AssistantAdmissionView}){
  return <div className="ah-signal-confirm">
    <h4>本机准入决定状态</h4><p>原探测编号：{v.probe_id}</p>
    {v.review_digest&&<p style={{overflowWrap:"anywhere"}}>原准入核对摘要：{v.review_digest}</p>}
    {v.state==="not_applied"?<p>该编号未查到匹配的本机准入决定记录。不得据此推断写入结果或自动重发原确认。</p>:v.state==="unconfirmed"?<p>原准入决定结果仍不明确，只能继续查询原状态，不会重新发送确认。</p>:v.state==="admitted"?<p>原准入决定在档且是其链头；本次状态查询未验证当前用户级配置是否仍匹配。</p>:<p>原准入决定已被后续决定取代，是历史记录，不代表当前准入。</p>}
    {v.decision_fingerprint&&<p style={{overflowWrap:"anywhere"}}>原决定指纹：{v.decision_fingerprint}</p>}
    {v.head_fingerprint&&<p style={{overflowWrap:"anywhere"}}>在档链头指纹：{v.head_fingerprint}（{labels[v.head_decision??""]}）</p>}
    {v.head_decision==="none"&&<p>原请求画像在档链头：尚无准入决定。</p>}
    <p>原号状态只核查原请求画像的在档记录，不核查当前用户级配置。</p>
    <p>准入记录本身不会调用模型、发送个人资料或触发任务执行，后续实际模型发送需另行明确授权。</p>
  </div>;
}

export default function AssistantAdmissionDecisionPanel({disabled=false,onBusyChange,canStart,locator}:Props){
  const alive=useRef(true),generation=useRef(0),busy=useRef<Operation>("idle"),idRef=useRef("");
  const busyCallback=useRef(onBusyChange),inputRef=useRef<HTMLInputElement>(null),seenSerial=useRef(locator?.serial);
  busyCallback.current=onBusyChange;
  // 一旦确认发出或冷读发现已有/未知领取，该原号只保留查询入口，严禁再确认。
  const consumed=useRef(new Map<string,Pin>());
  const [id,setID]=useState(""),[operation,setOperation]=useState<Operation>("idle"),[error,setError]=useState("");
  const [preview,setPreview]=useState<AssistantAdmissionPreview>(),[view,setView]=useState<AssistantAdmissionView>();
  useEffect(()=>{alive.current=true;return()=>{alive.current=false;++generation.current;if(busy.current!=="idle"){busy.current="idle";busyCallback.current?.(false);}};},[]);
  const still=(token:number,scope:string)=>alive.current&&generation.current===token&&idRef.current===scope;
  const start=(op:Operation)=>{busy.current=op;setOperation(op);setError("");busyCallback.current?.(true);return ++generation.current;};
  const done=(token:number,scope:string)=>{if(still(token,scope)){busy.current="idle";setOperation("idle");busyCallback.current?.(false);}};
  const locked=disabled||operation==="confirm"||operation==="lookup";
  const used=consumed.current.has(id);
  const edit=(value:string)=>{
    if(disabled||busy.current==="confirm"||busy.current==="lookup")return;
    const wasBusy=busy.current!=="idle";++generation.current;busy.current="idle";if(wasBusy)busyCallback.current?.(false);idRef.current=value;setID(value);setOperation("idle");setPreview(undefined);setView(undefined);setError("");
  };
  // 只接收当前在场的一次显式定位；拒绝繁忙时到达的 serial，
  // 不在随后解锁时排队重播。原领取 Map 原样保留。
  useLayoutEffect(()=>{
    if(!locator||seenSerial.current===locator.serial)return;
    seenSerial.current=locator.serial;
    if(disabled||busy.current!=="idle"||canStart?.()===false||!Number.isSafeInteger(locator.serial)||locator.serial<=0||probeID.exec(locator.probeId)?.[0]!==locator.probeId)return;
    ++generation.current;idRef.current=locator.probeId;setID(locator.probeId);setPreview(undefined);setView(undefined);setError("");
    inputRef.current?.focus();
  },[locator,disabled,canStart]);
  const prepare=async()=>{
    if(disabled||busy.current!=="idle"||canStart?.()===false||!probeID.test(id)||consumed.current.has(id))return;
    const scope=id,token=start("preview");setPreview(undefined);setView(undefined);
    try{
      const p=await desktop.previewAssistantAdmissionNative(scope);if(!still(token,scope))return;
      if(!validPreview(p,scope)){setError("原探测、当前连接或准入链头的核对结果不一致，不能确认。");return;}
      if(p.status==="blocked"&&p.reason==="admission_consumed")consumed.current.set(scope,{});
      setPreview(p);
    }catch{if(still(token,scope))setError("无法核对原探测与当前准入，未提交任何准入决定。");}finally{done(token,scope);}
  };
  const confirm=async()=>{
    if(disabled||busy.current!=="idle"||canStart?.()===false||!preview||preview.status!=="reviewable"||!preview.review_digest||!validPreview(preview,id)||consumed.current.has(id))return;
    const scope=id,expected=preview.review_digest,token=start("confirm"),pin:Pin={review:expected,oldHead:preview.supersedes};consumed.current.set(scope,pin);setPreview(undefined);setView(undefined);
    try{
      const v=await desktop.confirmAssistantAdmissionNative({probe_id:scope,review_digest:expected});if(!still(token,scope))return;
      if(!validView(v,scope,pin,true))throw new Error("bad admission view");if(v.decision_fingerprint)consumed.current.set(scope,{...pin,decision:v.decision_fingerprint});setView(v);
    }catch{if(still(token,scope))setError("原准入决定结果尚未明确。请查询原准入状态，不会重新提交确认。");}finally{done(token,scope);}
  };
  const lookup=async()=>{
    if(disabled||busy.current!=="idle"||canStart?.()===false||!probeID.test(id))return;
    const scope=id,pin=consumed.current.get(scope),token=start("lookup");setPreview(undefined);setView(undefined);
    try{
      const v=await desktop.readAssistantAdmissionStatusNative(scope);if(!still(token,scope))return;
      if(!validView(v,scope,pin,false))throw new Error("bad admission view");
      if(v.state!=="not_applied")consumed.current.set(scope,{...pin,review:v.review_digest||pin?.review,decision:v.decision_fingerprint||pin?.decision});setView(v);
    }catch{if(still(token,scope))setError("无法核对原准入状态；实际结果仍未知，不会自动重新提交确认。");}finally{done(token,scope);}
  };
  return <section className="wb-settings-section" aria-label="用户级模型准入决定">
    <h2 className="wb-settings-section-title">用户级模型准入决定</h2>
    <div className="wb-settings-card" style={{padding:16}}>
      <p>合成探测通过不等于准入。请明确填写原通过探测的回执编号，独立核对当前用户级连接与在档决定后，人工确认一次。这里不会自动探测、发送个人资料、执行任务或准入。</p>
      <label className="ah-signal-field">原探测回执编号<input ref={inputRef} type="text" value={id} onChange={e=>edit(e.target.value)} maxLength={38} placeholder="probe_…" disabled={locked}/></label>
      <button type="button" disabled={disabled||operation!=="idle"||!probeID.test(id)||used} onClick={()=>void prepare()}>预览模型准入</button>{" "}
      <button type="button" disabled={disabled||operation!=="idle"||!probeID.test(id)} onClick={()=>void lookup()}>查询原准入状态</button>
      {used&&<p>这一原号已经领取或决定结果存在，之后应查询原状态，不会再次提交确认。</p>}
      {operation!=="idle"&&<p role="status">{operation==="preview"?"正在核对本机原探测、当前连接及准入链…":operation==="confirm"?"正在记录一次明确的本机准入决定…":"正在冷读原准入状态…"}</p>}{error&&<p role="alert">{error}</p>}
      {preview?.probe_id===id&&<div className="ah-signal-confirm">
        <h3>本机准入核对预览</h3>
        {preview.status==="blocked"&&preview.reason?<p>{reasons[preview.reason]}，不可确认。</p>:<>
          <p>本次预览已在本机核对原完成探测及当前用户级配置的一致性；尚未发起实际模型请求。</p>
          <dl><dt>原探测回执编号</dt><dd>{preview.probe_id}</dd><dt>原探测预览摘要</dt><dd style={{overflowWrap:"anywhere"}}>{preview.probe_preview_digest}</dd><dt>原探测证据摘要</dt><dd style={{overflowWrap:"anywhere"}}>{preview.evidence_fingerprint}</dd><dt>用户级连接标识</dt><dd>{preview.provider_id}</dd><dt>模型 / 协议</dt><dd>{preview.model} / {preview.protocol}</dd><dt>连接目标（安全来源标识）</dt><dd style={{overflowWrap:"anywhere"}}>{preview.endpoint_origin}<small>{preview.endpoint_identity}</small></dd><dt>准入模式</dt><dd>{preview.admission_mode==="required"?"必需":"可选"}</dd><dt>本次核对的旧链头</dt><dd>{labels[preview.current_decision??""]}{preview.supersedes&&<small style={{overflowWrap:"anywhere"}}>{preview.supersedes}</small>}</dd></dl>
          {preview.status==="already_admitted"?<p>本次已核对存在与原探测证据及当前配置匹配的准入链头，无需重复记录。</p>:<>
            <p>{preview.current_decision==="none"?"本次拟记录首个模型准入决定。":"本次拟以这条明确原探测证据替换上方的旧准入链头。"}</p>
            <p style={{overflowWrap:"anywhere"}}>独立准入核对摘要：{preview.review_digest}</p>
            <p>确认时仍须核对原探测、当前连接和旧链头；仅保存本机准入决定，不发模型请求，不发送个人资料或触发任务。实际模型发送需另行明确授权。</p>
            <button type="button" disabled={disabled||operation!=="idle"||used} onClick={()=>void confirm()}>{preview.current_decision==="none"?"确认首个模型准入":"确认替换当前模型准入"}</button>
          </>}
        </>}
      </div>}
      {view?.probe_id===id&&<AdmissionStatus v={view}/>}
    </div>
  </section>;
}
