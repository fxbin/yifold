/** 只准备并明确保存首份用户级本机连接配置；不调用目录、凭据、模型或准入。 */
import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeAssistantUserSetupRequest} from "../desktop/types";

type Props={disabled:boolean;onBusyChange:(value:boolean)=>void;canStart?:()=>boolean};
type Preview=Awaited<ReturnType<typeof desktop.previewAssistantUserSetupNative>>;
type Receipt=Awaited<ReturnType<typeof desktop.confirmAssistantUserSetupNative>>;
type Cold=Awaited<ReturnType<typeof desktop.readAssistantUserSetupStatusNative>>;
type Review={q:NativeAssistantUserSetupRequest;plan:Preview};
type Operation="idle"|"preview"|"confirm"|"cold";
// Fixed user config is a singleton, independent of the coding workspace. Keep
// only the current attempted identity and a bounded set of consumed proofs in
// this JS Studio session, never persist them or implicitly read configuration.
type SessionClaim={digest:string;reviewDigest:string;inFlight:boolean};
let sessionClaim:SessionClaim|undefined;
const consumedReviews=new Set<string>(),maxConsumedReviews=128;
const protocols=["openai-chat-completions","openai-responses","anthropic-messages","gemini-generate-content"] as const;
const reasons={existing:"当前已有用户级配置；本入口仅用于首次创建，不覆盖。请另行手工维护既有配置。",invalid:"本次填写的连接配置无法核对。",unsupported:"当前宿主不支持安全首次创建。"} as const;
const coldLabels={matching:"当前本机配置与原摘要匹配；不证明它由先前某次尝试写入，也不证明连接可用。",other:"当前本机配置并非该原摘要；不覆盖或重新创建。",absent:"本次未找到用户级配置；不证明先前尝试没有执行，不自动重试。",unconfirmed:"当前用户级配置状态仍不确定；不自动重试。"} as const;
const receiptLabels={created:"已保存首份本机用户级连接配置；没有探测模型或准入。请独立明确预览下方合成探测。",unconfirmed:"本次保存结果尚未明确，只能手动核对原配置摘要，不会重复保存。"} as const;
const own=(v:object,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(v,k);
const exact=(v:unknown,keys:string[])=>!!v&&typeof v==="object"&&!Array.isArray(v)&&Object.keys(v).length===keys.length&&keys.every(k=>own(v,k));
const matches=(v:unknown,p:RegExp)=>typeof v==="string"&&p.exec(v)?.[0]===v;
const sha=(v:unknown)=>matches(v,/^sha256:[0-9a-f]{64}$/)&&v!=="sha256:"+"0".repeat(64);
function origin(raw:string){
  if(raw.length>2048||!matches(raw,/^https?:\/\/[^\s\\%?#@/]+(?:\/[A-Za-z0-9_./~-]*)?$/))return;
  const m=/^(https?):\/\/([^/]+)(.*)$/.exec(raw);if(!m)return;
  const [,scheme,authority,p]=m;
  if(p.includes("//")||p.split("/").some(s=>s==="."||s===".."))return;
  const host=/^(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9.-]+)(?::([0-9]{1,5}))?$/.exec(authority);
  if(!host||host[0]!==authority||host[2]!==undefined&&(Number(host[2])<1||Number(host[2])>65535))return;
  try{
    const parsed=new URL(raw);
    if(!parsed.hostname||parsed.username||parsed.password||parsed.search||parsed.hash)return;
    if(scheme==="http"){
      const h=host[1],loop=parsed.hostname==="[::1]"&&h.startsWith("[")||/^127(?:\.[0-9]{1,3}){3}$/.test(h)&&parsed.hostname===h;
      if(!loop)return;
    }
    return scheme+"://"+authority; // Go retains explicit default ports and host case; do not rewrite entered URL.
  }catch{return;}
}
const positive=(s:string,max:number)=>matches(s,/^[1-9][0-9]*$/)&&Number.isSafeInteger(Number(s))&&Number(s)<=max?Number(s):undefined;
function monetary(s:string){
  if(!matches(s,/^(?:0|[1-9][0-9]*)(?:\.[0-9]+)?$/))return;
  const n=Number(s);return Number.isFinite(n)&&!Object.is(n,-0)&&(n!==0||!/[1-9]/.test(s))?n:undefined;
}
function instant(v:unknown){
  if(typeof v!=="string")return;
  const m=/^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?Z$/.exec(v);
  if(!m||m[0]!==v||m[1].startsWith("0000")||m[2]?.endsWith("0"))return;
  const t=Date.parse(m[1]+"Z");if(!Number.isFinite(t)||new Date(t).toISOString().slice(0,19)!==m[1])return;
  return BigInt(t)*1000000n+BigInt((m[2]??"").padEnd(9,"0"));
}
function validPreview(p:Preview,q:NativeAssistantUserSetupRequest){
  if(!p)return false;
  if(p.status==="blocked")return exact(p,["status","reason"])&&own(reasons,p.reason);
  if(p.status!=="reviewable"||!exact(p,["status","config_digest","review_digest","reviewed_at","valid_until","endpoint_origin"])||!sha(p.config_digest)||!sha(p.review_digest)||p.config_digest===p.review_digest||p.endpoint_origin!==origin(q.base_url))return false;
  const created=instant(p.reviewed_at),until=instant(p.valid_until),now=BigInt(Date.now())*1000000n;
  return created!==undefined&&until!==undefined&&created<=now+999999n&&until>now&&until-created===300000000000n;
}
function validResult(v:Receipt|Cold,configDigest:string,fromCold:boolean){
  return !!v&&exact(v,["status","config_digest"])&&v.config_digest===configDigest&&sha(v.config_digest)&&(fromCold?own(coldLabels,v.status):own(receiptLabels,v.status));
}
type Form={base_url:string;model:string;protocol:string;api_key_env:string;max_input_tokens:string;max_output_tokens:string;max_wall_seconds:string;max_cost_usd:string;input_usd_per_million:string;output_usd_per_million:string};
const defaults:Form={base_url:"",model:"",protocol:"",api_key_env:"",max_input_tokens:"32768",max_output_tokens:"16384",max_wall_seconds:"180",max_cost_usd:"0",input_usd_per_million:"0",output_usd_per_million:"0"};
function request(f:Form):NativeAssistantUserSetupRequest|undefined{
  if(!origin(f.base_url)||!matches(f.model,/^[A-Za-z0-9][A-Za-z0-9._:/+@-]{0,255}$/)||!matches(f.api_key_env,/^[A-Za-z_][A-Za-z0-9_]{0,127}$/)||!protocols.includes(f.protocol as typeof protocols[number]))return;
  const max_input_tokens=positive(f.max_input_tokens,1000000),max_output_tokens=positive(f.max_output_tokens,1000000),max_wall_seconds=positive(f.max_wall_seconds,1800),max_cost_usd=monetary(f.max_cost_usd),input_usd_per_million=monetary(f.input_usd_per_million),output_usd_per_million=monetary(f.output_usd_per_million);
  if(max_input_tokens===undefined||max_input_tokens<2||max_output_tokens===undefined||max_output_tokens<2||max_wall_seconds===undefined||max_cost_usd===undefined||input_usd_per_million===undefined||output_usd_per_million===undefined)return;
  const inPrice=input_usd_per_million/1000000,outPrice=output_usd_per_million/1000000;
  const probeIn=2*Math.min(4096,Math.floor(max_input_tokens/2)),probeOut=2*Math.min(1024,Math.floor(max_output_tokens/2));
  if(input_usd_per_million>0&&inPrice===0||output_usd_per_million>0&&outPrice===0||max_cost_usd>0&&(!inPrice||!outPrice||probeIn*inPrice+probeOut*outPrice>max_cost_usd))return;
  return {base_url:f.base_url,model:f.model,protocol:f.protocol as typeof protocols[number],api_key_env:f.api_key_env,max_input_tokens,max_output_tokens,max_wall_seconds,max_cost_usd,input_usd_per_million,output_usd_per_million};
}
const same=(a:NativeAssistantUserSetupRequest,b:NativeAssistantUserSetupRequest)=>JSON.stringify(a)===JSON.stringify(b);

export default function AssistantUserSetupPanel({disabled,onBusyChange,canStart}:Props){
  const [form,setForm]=useState<Form>(defaults),[operation,setOperation]=useState<Operation>("idle"),[review,setReview]=useState<Review>(),[consent,setConsent]=useState(false),[error,setError]=useState(""),[clock,setClock]=useState(0);
  const [attempt,setAttempt]=useState<string|undefined>(()=>sessionClaim?.digest),[receipt,setReceipt]=useState<Receipt>(),[coldID,setColdID]=useState(()=>sessionClaim?.digest??""),[cold,setCold]=useState<Cold>();
  const [allowFresh,setAllowFresh]=useState(false),absentClaim=useRef<SessionClaim>();
  const alive=useRef(true),generation=useRef(0),busy=useRef<Operation>("idle"),attemptRef=useRef<string|undefined>(sessionClaim?.digest),disabledRef=useRef(disabled),callback=useRef(onBusyChange);disabledRef.current=disabled;callback.current=onBusyChange;
  useEffect(()=>{alive.current=true;return()=>{alive.current=false;++generation.current;if(busy.current!=="idle"){busy.current="idle";callback.current(false);}};},[]);
  const capable=()=>desktop.nativeAssistantUserSetupAvailable?.()===true;
  const q=request(form),locked=disabled||operation==="confirm"||operation==="cold"||!!attempt;
  const expiry=review?.plan.status==="reviewable"?Date.parse(review.plan.valid_until):NaN;
  useEffect(()=>{if(expiry>Date.now()){const t=setTimeout(()=>setClock(n=>n+1),Math.max(1,expiry-Date.now()+1));return()=>clearTimeout(t);}},[expiry,clock]);
  function start(op:Operation){
    if(!alive.current||disabledRef.current||busy.current!=="idle"||!capable()||canStart?.()===false)return;
    busy.current=op;setOperation(op);callback.current(true);return ++generation.current;
  }
  const current=(n:number)=>alive.current&&generation.current===n;
  function done(n:number){if(current(n)){busy.current="idle";setOperation("idle");callback.current(false);}}
  function revokeDraft(){setReview(undefined);setConsent(false);setError("");}
  function observeSessionAttempt(){
    // A second mounted renderer cannot issue a new preview/confirm while this
    // fixed configuration has already been attempted elsewhere.
    const original=sessionClaim?.digest;if(!original)return false;
    if(attemptRef.current!==original){
      attemptRef.current=original;setAttempt(original);setColdID(original);setCold(undefined);setReceipt(undefined);setAllowFresh(false);absentClaim.current=undefined;revokeDraft();
    }
    return true;
  }
  function edit(k:keyof Form,value:string){
    if(disabledRef.current||attemptRef.current||busy.current==="confirm"||busy.current==="cold")return;
    if(busy.current==="preview"){++generation.current;busy.current="idle";setOperation("idle");callback.current(false);}
    setForm(v=>({...v,[k]:value}));revokeDraft();
  }
  async function preview(){
    const selected=request(form);if(!selected||observeSessionAttempt()||attemptRef.current||consumedReviews.size>=maxConsumedReviews)return;const n=start("preview");if(n===undefined)return;revokeDraft();
    try{const p=await desktop.previewAssistantUserSetupNative(selected);if(!current(n)||disabledRef.current||!capable()||observeSessionAttempt())return;if(!validPreview(p,selected)||p.status==="reviewable"&&consumedReviews.has(p.review_digest))throw Error();setReview({q:selected,plan:p});}
    catch{if(current(n))setError("本次本机配置预览无法核对，未保存配置或探测。");}finally{done(n);}
  }
  async function save(){
    const frozen=review,selected=request(form);if(observeSessionAttempt()||!frozen||!selected||!same(frozen.q,selected)||!consent||attemptRef.current||frozen.plan.status!=="reviewable"||!validPreview(frozen.plan,selected)||consumedReviews.has(frozen.plan.review_digest)||consumedReviews.size>=maxConsumedReviews)return;
    const n=start("confirm");if(n===undefined)return;const p=frozen.plan,original=p.config_digest;
    const claim:SessionClaim={digest:original,reviewDigest:p.review_digest,inFlight:true};sessionClaim=claim;consumedReviews.add(p.review_digest);
    attemptRef.current=original;setAttempt(original);setColdID(original);setCold(undefined);setReceipt(undefined);setAllowFresh(false);absentClaim.current=undefined;revokeDraft();
    try{
      const v=await desktop.confirmAssistantUserSetupNative({...selected,config_digest:original,review_digest:p.review_digest,reviewed_at:p.reviewed_at,valid_until:p.valid_until,allow_local_setup:true});
      if(!current(n))return;if(!validResult(v,original,false))throw Error();setReceipt(v);
    }catch{if(current(n))setError("本次保存结果尚未明确，请只读核对原配置摘要，不会重复保存。");}finally{claim.inFlight=false;done(n);}
  }
  async function lookup(){
    observeSessionAttempt();
    const original=attemptRef.current??coldID;if(!sha(original))return;const n=start("cold");if(n===undefined)return;
    const claim=sessionClaim?.digest===original?sessionClaim:undefined,settledAtStart=!!claim&&!claim.inFlight;
    setCold(undefined);setError("");setAllowFresh(false);absentClaim.current=undefined;revokeDraft();
    try{
      const v=await desktop.readAssistantUserSetupStatusNative(original);if(!current(n))return;if(!validResult(v,original,true))throw Error();setCold(v);
      if(v.status==="absent"&&settledAtStart&&claim&&sessionClaim===claim&&!claim.inFlight){absentClaim.current=claim;setAllowFresh(true);}
    }
    catch{if(current(n))setError("无法核对原配置摘要；当前状态尚未明确，不会自动重试。");}finally{done(n);}
  }
  function fresh(){
    const claim=absentClaim.current;
    if(!allowFresh||!claim||sessionClaim!==claim||claim.inFlight||cold?.status!=="absent"||cold.config_digest!==claim.digest||attemptRef.current!==claim.digest||disabledRef.current||busy.current!=="idle"||!capable()||consumedReviews.size>=maxConsumedReviews)return;
    // Explicitly allow entering a fresh draft only. No automatic preview,
    // save or replay of any previously consumed proof.
    sessionClaim=undefined;attemptRef.current=undefined;setAttempt(undefined);setReceipt(undefined);setCold(undefined);setColdID("");setAllowFresh(false);absentClaim.current=undefined;revokeDraft();
  }
  if(!capable()&&operation==="idle")return null;
  return <section className="wb-settings-section" aria-label="个人助手用户级连接" style={{minWidth:0,overflowWrap:"anywhere"}}>
    <h2 className="wb-settings-section-title">个人助手用户级连接</h2>
    <div className="wb-settings-card" style={{padding:16,minWidth:0}}>
      <p>首次连接不需要工作区，只准备并保存本机新用户级配置；不覆盖已有配置，不读取实际密钥，不访问模型目录或自动探测。工具调用、流式用量等为拟保存的能力声明，并非实际验证。</p>
      <label className="ah-signal-field">服务 Base URL<input value={form.base_url} disabled={locked} onChange={e=>edit("base_url",e.target.value)} placeholder="https://provider.example/v1" style={{minWidth:0}}/></label>
      <label className="ah-signal-field">模型 ID<input value={form.model} disabled={locked} onChange={e=>edit("model",e.target.value)} style={{minWidth:0}}/></label>
      <label className="ah-signal-field">用户级连接协议<select value={form.protocol} disabled={locked} onChange={e=>edit("protocol",e.target.value)} style={{minWidth:0}}><option value="">请选择实际协议</option>{protocols.map(p=><option key={p} value={p}>{p}</option>)}</select></label>
      <label className="ah-signal-field">API Key 环境变量名（不是密钥）<input value={form.api_key_env} disabled={locked} onChange={e=>edit("api_key_env",e.target.value)} placeholder="YOUR_API_KEY" autoComplete="off" style={{minWidth:0}}/></label>
      <p>仅填写环境变量名称；请勿输入密钥值。实际凭据由本机独立管理。</p>
      {(["max_input_tokens","max_output_tokens","max_wall_seconds","max_cost_usd","input_usd_per_million","output_usd_per_million"] as const).map((k,i)=><label className="ah-signal-field" key={k}>{["配置输入上限（Token）","配置输出上限（Token）","配置时限（秒）","配置费用上限（USD）","声明输入单价（USD / 百万 Token）","声明输出单价（USD / 百万 Token）"][i]}<input value={form[k]} disabled={locked} inputMode={i<3?"numeric":"decimal"} onChange={e=>edit(k,e.target.value)} style={{minWidth:0}}/></label>)}
      <p>上限为 0 表示未配置美元费用上限，不代表免费；Token 和时间仍受限制。正数费用上限须同时提供有效计价，并足以覆盖之后独立合成探测的两程上限；不等于所有后续操作已获授权。实际个人助手操作另有更窄预算。</p>
      {consumedReviews.size>=maxConsumedReviews&&<p>当前应用会话已用完本机确认记录上限；为保留原证明，不再开始新的保存确认，可只读核对原摘要。</p>}
      <button type="button" disabled={disabled||operation!=="idle"||!!attempt||!q||consumedReviews.size>=maxConsumedReviews} onClick={()=>void preview()}>预览首份用户级连接配置（只读）</button>
      {operation!=="idle"&&<p role="status">{operation==="preview"?"正在本机核对拟保存配置…":operation==="confirm"?"正在尝试首次保存本机配置…":"正在只读核对原配置摘要…"}</p>}
      {error&&<p role="alert">{error}</p>}
      {review?.plan.status==="blocked"&&<p>{reasons[review.plan.reason as keyof typeof reasons]}</p>}
      {review?.plan.status==="reviewable"&&<div className="ah-signal-confirm">
        <h3>请核对拟保存的本机用户级连接配置</h3>
        <dl><dt>输入的服务地址 / 本机核对原站</dt><dd>{review.q.base_url}<br/>{review.plan.endpoint_origin}</dd><dt>模型 / 协议</dt><dd>{review.q.model} · {review.q.protocol}</dd>
          <dt>仅环境变量名</dt><dd>{review.q.api_key_env}</dd><dt>输入 / 输出预算与时间</dt><dd>{review.q.max_input_tokens} / {review.q.max_output_tokens} Token · {review.q.max_wall_seconds} 秒</dd>
          <dt>配置费用上限</dt><dd>{review.q.max_cost_usd===0?"未配置美元上限（不代表免费）":review.q.max_cost_usd+" USD"}</dd><dt>声明输入 / 输出单价 USD / 百万 Token</dt><dd>{review.q.input_usd_per_million} / {review.q.output_usd_per_million}</dd>
          <dt>拟配置摘要</dt><dd><code>{review.plan.config_digest}</code></dd><dt>确认摘要 / 有效至</dt><dd><code>{review.plan.review_digest}</code><br/>{review.plan.valid_until}</dd></dl>
        <p>确认仅尝试首次写入本机配置，不探测、不发送资料、不授权模型或准入。已存在配置不会覆盖。</p>
        <label style={{display:"flex",alignItems:"flex-start",gap:8}}><input type="checkbox" style={{width:"auto"}} checked={consent} disabled={locked||operation!=="idle"||!validPreview(review.plan,review.q)} onChange={e=>setConsent(e.target.checked)}/>同意仅保存首份本机用户级配置，不探测模型</label>
        <button type="button" disabled={locked||operation!=="idle"||!consent||!q||!same(review.q,q)||!validPreview(review.plan,review.q)} onClick={()=>void save()}>确认仅保存本机用户级连接配置</button>{" "}
        <button type="button" disabled={locked||operation!=="idle"} onClick={revokeDraft}>取消本次配置预览</button>
      </div>}
      {attempt&&<div className="ah-signal-evidence"><p>原拟配置摘要：<code>{attempt}</code></p><p>{receipt?receiptLabels[receipt.status]:"本次原配置保存已领取或尚待核对；不重新保存。"}</p></div>}
      <label className="ah-signal-field">原用户级配置摘要（只读核对）<input value={coldID} disabled={disabled||operation!=="idle"||!!attempt} onChange={e=>{setColdID(e.target.value);setCold(undefined);setError("");}} style={{minWidth:0}}/></label>
      <button type="button" disabled={disabled||operation!=="idle"||!sha(attempt??coldID)} onClick={()=>void lookup()}>核对原用户级配置摘要（只读）</button>
      {cold&&<div className="ah-signal-evidence"><p>本次核对原配置摘要：<code>{cold.config_digest}</code></p><p>{coldLabels[cold.status]}</p>
        {allowFresh&&cold.status==="absent"&&<><p>本次明确只读核对时没有发现用户级配置。若确需新的首次保存，请先明确开启新草稿，然后另行预览新证明、确认；不重发原证明。</p><button type="button" disabled={disabled||operation!=="idle"||consumedReviews.size>=maxConsumedReviews} onClick={fresh}>重新准备新配置（需另行预览）</button></>}
      </div>}
    </div>
  </section>;
}
