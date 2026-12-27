import {useEffect,useState} from "react";
import {desktop} from "../desktop/client";
import type {PersonalMemoryList,PersonalMemoryListItem,PersonalMemoryRecordView,NativeSignalTrackRequest,NativeSignalTrackConfirmRequest,NativeSignalTrackPreview,NativeSignalTrackView} from "../desktop/types";
import {digest,itemID,mandateID,line,publicURL,usePanelOperation} from "./nativeCaptureFields";

const hour=3600000,minute=60000;
const positive=(s:string,min:number,max:number)=>/^[1-9][0-9]*$/.test(s)&&Number(s)>=min&&Number(s)<=max;
function active(r:PersonalMemoryListItem|PersonalMemoryRecordView){
  return itemID.test(r.id)&&r.kind==="signal"&&r.displayable===true&&r.state==="active"&&Date.parse(r.created_at)<=Date.now()&&Date.parse(r.expires_at)>Date.now();
}
const finite=(x:unknown,min:number,max:number)=>typeof x==="number"&&Number.isSafeInteger(x)&&x>=min&&x<=max;
function actual(v:NativeSignalTrackView,record?:string){
  return !!v && v.status==="created" && mandateID.test(v.mandate_id) && !!v.record_id && itemID.test(v.record_id) && (!record||v.record_id===record) &&
    line(v.title,256) && line(v.state,64) && line(v.phase,64) && finite(v.revision,1,Number.MAX_SAFE_INTEGER) &&
    finite(v.checks,1,512) && finite(v.checks_performed,0,v.checks!) && finite(v.interval_ns,15*minute*1e6,30*24*hour*1e6) &&
    !!v.created_at && !!v.until && Date.parse(v.created_at)<Date.parse(v.until) && (!v.next_at||Number.isFinite(Date.parse(v.next_at)));
}
function matchPlan(q:NativeSignalTrackRequest,r:PersonalMemoryRecordView,p:NativeSignalTrackPreview):NativeSignalTrackConfirmRequest|undefined{
  if(!p||p.status!=="reviewable"||p.existing||p.base_digest!==q.base_digest||p.record_id!==q.record_id||p.url!==r.source||p.match!==q.match||p.title!==q.title||
     p.every_minutes!==q.every_minutes||p.duration_hours!==q.duration_hours||p.checks!==q.checks||!p.mandate_id||!mandateID.test(p.mandate_id)||
     !p.created_at||!p.until||!p.valid_until||!p.review_digest||!digest.test(p.review_digest)||p.review_digest===p.base_digest)return;
  const c=Date.parse(p.created_at),u=Date.parse(p.until),end=Date.parse(p.valid_until),now=Date.now();
  if(!(active(r)&&c<=now&&u-c===q.duration_hours*hour&&u<=Date.parse(r.expires_at)&&end>now&&end<=Math.min(u,c+5*minute)))return;
  return {...q,mandate_id:p.mandate_id,created_at:p.created_at,until:p.until,valid_until:p.valid_until,review_digest:p.review_digest};
}
function TrackingView({v}:{v:NativeSignalTrackView}){
  return <dl><dt>委托编号</dt><dd>{v.mandate_id}</dd><dt>实际标题</dt><dd>{v.title}</dd><dt>状态 / 阶段</dt><dd>{v.state} / {v.phase}（修订 {v.revision}）</dd>
    <dt>绑定的原信号</dt><dd>{v.record_id}</dd><dt>实际间隔与检查次数</dt><dd>每 {v.interval_ns!/(minute*1e6)} 分钟 · 已检查 {v.checks_performed} / {v.checks} 次</dd>
    <dt>创建 / 截止</dt><dd>{v.created_at} 至 {v.until}</dd>{v.next_at&&<><dt>下一次预计时间（非运行证明）</dt><dd>{v.next_at}</dd></>}</dl>;
}
export default function SignalMandateCreatePanel(){
  const op=usePanelOperation();
  const [list,setList]=useState<PersonalMemoryList>(),[record,setRecord]=useState<PersonalMemoryRecordView>(),[selected,setSelected]=useState("");
  const [title,setTitle]=useState(""),[match,setMatch]=useState(""),[every,setEvery]=useState("60"),[duration,setDuration]=useState("24"),[checks,setChecks]=useState("1");
  const [plan,setPlan]=useState<NativeSignalTrackConfirmRequest>(),[verified,setVerified]=useState<NativeSignalTrackView>(),[message,setMessage]=useState(""),[error,setError]=useState("");
  const [original,setOriginal]=useState<{id:string;record:string}>(),[clock,setClock]=useState(0),[manualID,setManualID]=useState("");
  const deadline=Math.min(...[...(list?.items??[]).map(r=>Date.parse(r.expires_at)),Date.parse(plan?.valid_until??"")].filter(t=>t>Date.now()));
  useEffect(()=>{if(Number.isFinite(deadline)){const t=setTimeout(()=>setClock(v=>v+1),Math.min(2147483647,Math.max(1,deadline-Date.now()+1)));return()=>clearTimeout(t);}},[deadline,clock]);
  function reset(){setPlan(undefined);setVerified(undefined);setError("");setMessage("");}
  async function load(){
    const t=op.start();if(t===undefined)return;
    reset();setList(undefined);setRecord(undefined);setSelected("");setOriginal(undefined);
    try{
      const v=await desktop.readPersonalMemoryListNative("explorer");
      if(!op.current(t))return;
      if(!v||v.role!=="explorer"||!digest.test(v.base_digest)||!Array.isArray(v.items)||v.items.length>256 ||
        new Set(v.items.map(r=>r.id)).size!==v.items.length||!v.items.every(r=>itemID.test(r.id)&&(!active(r)||line(r.text_preview,256))))throw new Error();
      setList(v);
    }catch{if(op.current(t))setError("未能读取探索助手的资料；不能将错误当作没有信号。");}
    finally{op.finish(t);}
  }
  async function choose(id:string){
    const row=list?.items.find(r=>r.id===id);
    if(op.busy)return;
    reset();setRecord(undefined);setSelected(id);setOriginal(undefined);setTitle("");setMatch("");
    if(!row||!list||!active(row))return;
    const t=op.start();if(t===undefined)return;
    try{
      const d=await desktop.readPersonalMemoryDetailNative({role:"explorer",base_digest:list.base_digest,id});
      if(!op.current(t))return;
      const r=d?.record;
      if(d?.role!=="explorer"||d.base_digest!==list.base_digest||!r||r.id!==id||!active(r)||r.created_at!==row.created_at||
        r.expires_at!==row.expires_at||!publicURL(r.source)||!line(r.text,512)||!(row.truncated?r.text.startsWith(row.text_preview)&&r.text.length>row.text_preview.length:r.text===row.text_preview))throw new Error();
      setRecord(r);
    }catch{if(op.current(t))setError("原信号、公开出处或资料版本无法核对，请重新读取列表。");}
    finally{op.finish(t);}
  }
  function request():NativeSignalTrackRequest|undefined{
    if(!record||!list||record.id!==selected||!active(record)||!line(title,256)||!line(match,512)||!record.text?.startsWith(match)||
      !positive(every,15,43200)||!positive(duration,1,2160)||Date.now()+Number(duration)*hour>Date.parse(record.expires_at)||!positive(checks,1,512))return;
    return {base_digest:list.base_digest,record_id:record.id,title,match,every_minutes:Number(every),duration_hours:Number(duration),checks:Number(checks)};
  }
  async function preview(){
    const q=request();if(!q||!record)return;const t=op.start();if(t===undefined)return;reset();setOriginal(undefined);
    try{
      const p=await desktop.previewSignalMandateNative(q);
      if(!op.current(t))return;
      if(!active(record)||!p||p.base_digest!==q.base_digest)throw new Error();
      if(p.status==="existing"){
        if(!p.existing||Object.keys(p).some(k=>!["status","base_digest","existing"].includes(k))||!actual(p.existing,q.record_id))throw new Error();
        setVerified(p.existing);setOriginal({id:p.existing.mandate_id,record:q.record_id});setMessage("该信号已有跟踪，以下是实际委托。未新建或修改。");return;
      }
      const c=matchPlan(q,record,p);if(!c)throw new Error();
      setPlan(c);setOriginal({id:c.mandate_id,record:q.record_id});
    }catch{if(op.current(t))setError("委托预览无法核对。请重新读取原信号；不会自动创建。");}
    finally{op.finish(t);}
  }
  async function confirm(){
    const c=plan;if(!c||!record||!active(record)||Date.parse(c.valid_until)<=Date.now()){setPlan(undefined);setError("预览已失效，请重新核对原信号。");return;}
    const t=op.start();if(t===undefined)return;reset();
    try{
      const v=await desktop.confirmSignalMandateNative(c);
      if(!op.current(t))return;
      if(!actual(v,c.record_id)||v.mandate_id!==c.mandate_id||v.title!==c.title||v.interval_ns!==c.every_minutes*minute*1e6||
        v.checks!==c.checks||v.checks_performed!==0||v.created_at!==c.created_at||v.until!==c.until)throw new Error();
      setVerified(v);setMessage("本机已创建跟踪委托。尚未执行检查，也未启动后台服务。");
    }catch{if(op.current(t))setError("创建结果尚未确认。请只读核对原委托编号，不要重试旧确认。");}
    finally{op.finish(t);}
  }
  async function cold(id:string){
    if(!mandateID.test(id))return;const bound=original?.id===id?original.record:undefined;const t=op.start();if(t===undefined)return;reset();
    try{
      const v=await desktop.readSignalMandateStatusNative(id);
      if(!op.current(t))return;
      if(v.mandate_id!==id)throw new Error();
      if(v.status==="not_found"||v.status==="unconfirmed"){
        if(Object.keys(v).some(k=>k!=="mandate_id"&&k!=="status"))throw new Error();
        setMessage(v.status==="not_found"?"未找到此编号的委托；没有执行或重试创建。":"原委托状态尚未确认；没有重试创建。");return;}
      if(!actual(v,bound))throw new Error();
      setVerified(v);setMessage(bound?"已从本机重新读取原委托状态。":"已按输入的编号读取本机委托，不代表它与当前草稿相同。");
    }catch{if(op.current(t))setError("原编号状态无法核对，不能判断为已创建或不存在。");}
    finally{op.finish(t);}
  }
  const rows=list?.items.filter(active)??[];
  return <section className="ah-signal-evidence" style={{overflowWrap:"anywhere",minWidth:0}} aria-label="从已存信号建立跟踪"><h3>从已存信号建立跟踪</h3><p>先选一条已保存且有效的公开信号，再核对跟踪范围。此处只在本机登记，不联网、不调用模型、不启动后台检查。</p>
    <button type="button" disabled={op.busy} onClick={()=>void load()}>读取探索助手的信号列表</button>
    {list&&(!rows.length?<p>此列表中没有可选的有效信号。</p>:<label className="ah-signal-field">原信号<select value={selected} disabled={op.busy} onChange={e=>void choose(e.target.value)}><option value="">请选择原信号</option>{rows.map(r=><option key={r.id} value={r.id}>{r.text_preview} · {r.id}</option>)}</select></label>)}
    {record&&<><p>原文：{record.text}</p><p>原公开网址：{record.source}</p><p>信号原到期时间：{record.expires_at}</p>
      <label className="ah-signal-field">跟踪标题<input disabled={op.busy} value={title} onChange={e=>{reset();setTitle(e.target.value);}}/></label>
      <label className="ah-signal-field">跟踪定位词（原文前缀）<input disabled={op.busy} value={match} onChange={e=>{reset();setMatch(e.target.value);}}/></label>
      <label className="ah-signal-field">检查间隔（分钟）<input type="number" min="15" max="43200" value={every} disabled={op.busy} onChange={e=>{reset();setEvery(e.target.value);}}/></label>
      <label className="ah-signal-field">跟踪期限（小时）<input type="number" min="1" max="2160" value={duration} disabled={op.busy} onChange={e=>{reset();setDuration(e.target.value);}}/></label>
      <label className="ah-signal-field">最多检查次数<input type="number" min="1" max="512" value={checks} disabled={op.busy} onChange={e=>{reset();setChecks(e.target.value);}}/></label>
      <p>间隔至少 15 分钟，最多 512 次，截止时间不超过原信号有效期。</p>
      <button type="button" disabled={op.busy||!request()} onClick={()=>void preview()}>预览跟踪委托（仅本机）</button></>}
    {plan&&<div className="ah-signal-confirm"><h4>拟创建的跟踪委托</h4><p>{plan.title} · {plan.record_id} · {record?.source}</p><p>定位词：{plan.match} · 每 {plan.every_minutes} 分钟 · 最多 {plan.checks} 次</p><p>原委托编号：{plan.mandate_id}</p><p>固定起止：{plan.created_at} 至 {plan.until}</p><p>确认截止：{plan.valid_until}</p>
      <button type="button" disabled={op.busy||Date.parse(plan.valid_until)<=Date.now()} onClick={()=>void confirm()}>确认创建跟踪（不执行检查）</button></div>}
    {error&&<p role="alert">{error}</p>}{message&&<p role="status">{message}</p>}{verified&&<TrackingView v={verified}/>}
    {original&&<div><p>可核对的原编号：{original.id}</p><button type="button" disabled={op.busy} onClick={()=>void cold(original.id)}>只读核对原委托状态</button></div>}
    <details><summary>重新打开后，凭编号核对已有委托</summary>
      <label className="ah-signal-field">已留存的委托编号<input disabled={op.busy} value={manualID} onChange={e=>{setManualID(e.target.value);setVerified(undefined);setMessage("");setError("");}}/></label>
      <button type="button" disabled={op.busy||!mandateID.test(manualID)} onClick={()=>void cold(manualID)}>按输入编号只读核对</button>
      <p>不读取信号列表，不推断它与当前草稿相同，也不会新建委托或执行检查。</p></details>
  </section>;
}
