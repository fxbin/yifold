/** 本机个人资料：角色手选，列表/详情分别读取，显式候选及 CAS 确认，不自动取资料或调用模型。 */
import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {PersonalMemoryList,PersonalMemoryDetail,PersonalMemoryRecordView,PersonalMemoryChangeRequest,PersonalMemoryChangePreview,PersonalMemoryChangeReceipt} from "../desktop/types";

type Role="explorer"|"organizer";
type Item=PersonalMemoryList["items"][number];
type Frozen={request:PersonalMemoryChangeRequest;view:PersonalMemoryChangePreview};
type Operation="idle"|"list"|"detail"|"preview"|"confirm";
const recordID=/^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const digest=/^sha256:[0-9a-f]{64}$/;
const roles:Record<Role,string>={explorer:"探索助手",organizer:"日程整理助手"};
const kindLabels:Record<string,string>={intent:"意愿",constraint:"约束",case:"参考案例",counterexample:"反例",preference:"偏好",background:"背景",signal:"信号"};
const stateLabels:Record<string,string>={active:"有效",expired:"已到期",future:"未来记录"};
const kinds=(role:Role)=>["intent","constraint","case","counterexample","preference",...(role==="organizer"?["background"]:[])];
const has=(obj:Record<string,string>,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(obj,k);
const control=/[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u;
const textOK=(s:unknown,limit:number,required=true):s is string=>typeof s==="string"&&(!required||!!s)&&s.trim()===s&&!control.test(s)&&new TextEncoder().encode(s).byteLength<=limit;
const requiredSource=(kind:string)=>kind==="case"||kind==="counterexample"||kind==="signal";
const reservedSource=(source:string)=>source.startsWith("实验 study_")||source.startsWith("用户自述 chat_");
const activeNow=(row:{state:string;created_at:string;expires_at:string})=>row.state==="active"&&Date.parse(row.created_at)<=Date.now()&&Date.parse(row.expires_at)>Date.now();
function validMeta(r:Item|PersonalMemoryRecordView){return !!r&&recordID.test(r.id)&&has(kindLabels,r.kind)&&has(stateLabels,r.state)&&typeof r.displayable==="boolean"&&Number.isFinite(Date.parse(r.created_at))&&Number.isFinite(Date.parse(r.expires_at))&&Date.parse(r.created_at)<=Date.parse(r.expires_at);}
function validList(v:PersonalMemoryList,role:Role){
  const allowed=kinds(role);if(!v||v.role!==role||!digest.test(v.base_digest)||!Array.isArray(v.add_kinds)||v.add_kinds.length!==allowed.length||new Set(v.add_kinds).size!==allowed.length||!v.add_kinds.every(k=>allowed.includes(k))||!Array.isArray(v.items)||v.items.length>256)return false;
  const seen=new Set<string>();return v.items.every(r=>{if(!validMeta(r)||seen.has(r.id)||typeof r.truncated!=="boolean"||typeof r.text_preview!=="string")return false;seen.add(r.id);return r.displayable?!!r.text_preview&&!control.test(r.text_preview)&&new TextEncoder().encode(r.text_preview).byteLength<=256:r.text_preview===""&&!r.truncated;});
}
function recordMatches(r:PersonalMemoryRecordView,row:Item,allowHidden:boolean){
  if(!validMeta(r)||r.id!==row.id||r.kind!==row.kind||r.created_at!==row.created_at||r.expires_at!==row.expires_at||r.displayable!==row.displayable||typeof r.can_correct!=="boolean")return false;
  if(!r.displayable)return allowHidden&&!r.can_correct&&(r.text===undefined||r.text==="")&&(r.source===undefined||r.source==="");
  if(!textOK(r.text,1024)||!textOK(r.source??"",512,requiredSource(r.kind))||!(row.truncated?r.text.startsWith(row.text_preview)&&r.text.length>row.text_preview.length:r.text===row.text_preview))return false;
  return !r.can_correct||(r.kind!=="signal"&&r.state==="active");
}
function matchesDetail(v:PersonalMemoryDetail,list:PersonalMemoryList,row:Item){return !!v&&v.role===list.role&&v.base_digest===list.base_digest&&recordMatches(v.record,row,false)&&(!v.record.can_correct||(list.add_kinds.some(k=>k===v.record.kind)&&!v.record.source?.startsWith("实验 study_")));}
function sameOriginal(a:PersonalMemoryRecordView,b:PersonalMemoryRecordView){return a.id===b.id&&a.kind===b.kind&&a.text===b.text&&(a.source??"")===(b.source??"")&&a.created_at===b.created_at&&a.expires_at===b.expires_at&&a.displayable===b.displayable;}
function matchesPreview(p:PersonalMemoryChangePreview,q:PersonalMemoryChangeRequest,list:PersonalMemoryList,detail?:PersonalMemoryRecordView){
  if(!p||p.role!==q.role||p.base_digest!==q.base_digest||p.action!==q.action)return false;
  if(p.status==="existing"){
    if(p.review_digest||!p.existing_id||!p.previous||p.candidate||q.action==="withdraw")return false;
    const row=list.items.find(r=>r.id===p.existing_id&&r.displayable&&activeNow(r));
    if(!row||!recordMatches(p.previous,row,false)||!activeNow(p.previous)||p.previous.text!==q.text)return false;
    if(q.action==="correct")return p.existing_id===q.id&&!!detail&&sameOriginal(p.previous,detail)&&p.previous.can_correct;
    return row.kind===q.kind&&(p.previous.source??"")===(q.source??"");
  }
  if(p.status!=="reviewable"||!p.review_digest||!digest.test(p.review_digest)||p.review_digest===q.base_digest||p.existing_id)return false;
  if(q.action==="add")return !p.previous&&!!p.candidate&&p.candidate.kind===q.kind&&p.candidate.text===q.text&&(p.candidate.source??"")===(q.source??"")&&p.candidate.ttl_hours===q.ttl_hours&&!p.candidate.expires_at;
  const row=list.items.find(r=>r.id===q.id);
  if(!row||!p.previous||!recordMatches(p.previous,row,q.action==="withdraw"))return false;
  if(q.action==="withdraw")return !p.candidate;
  const old=p.previous,c=p.candidate;
  return !!detail&&sameOriginal(old,detail)&&old.can_correct&&activeNow(old)&&!!c&&c.kind===old.kind&&c.text===q.text&&(c.source??"")===(old.source??"")&&c.expires_at===old.expires_at&&(c.ttl_hours===undefined||c.ttl_hours===0);
}
function matchesReceipt(r:PersonalMemoryChangeReceipt,f:Frozen,list:PersonalMemoryList){
  const q=f.request;
  if(!r||r.role!==q.role||r.action!==q.action||r.state!=="applied"||r.base_digest!==q.base_digest||r.review_digest!==f.view.review_digest||!digest.test(r.new_digest)||(r.new_digest===q.base_digest||r.new_digest===r.review_digest)||!recordID.test(r.record_id))return false;
  if(q.action==="withdraw")return r.record_id===q.id&&!r.replaced_id;
  return !list.items.some(row=>row.id===r.record_id)&&(q.action==="correct"?r.replaced_id===q.id:!r.replaced_id);
}
const rowState=(r:Item|PersonalMemoryRecordView)=>Date.parse(r.expires_at)<=Date.now()?"已到期":stateLabels[r.state];
function RecordView({record:r}:{record:PersonalMemoryRecordView}){return <dl>
  <dt>记录编号</dt><dd>{r.id}</dd><dt>类型 / 状态</dt><dd>{kindLabels[r.kind]} · {rowState(r)}</dd>
  {r.displayable?<><dt>完整原文</dt><dd style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{r.text}</dd><dt>出处</dt><dd style={{overflowWrap:"anywhere"}}>{r.source||"未提供出处"}</dd></>:<><dt>安全展示</dt><dd>这条旧记录原文无法安全展示；仍可明确按编号撤回。</dd></>}
  <dt>记录时间</dt><dd>{r.created_at}</dd><dt>绝对到期时间</dt><dd>{r.expires_at}</dd>
</dl>;}
export default function PersonalMemoryPanel(){
  const alive=useRef(true),generation=useRef(0),busy=useRef<Operation>("idle"),roleRef=useRef<Role|"">("");
  const consumed=useRef(new Set<string>());
  const [role,setRole]=useState<Role|"">(""),[operation,setOperation]=useState<Operation>("idle"),[error,setError]=useState("");
  const [list,setList]=useState<PersonalMemoryList>(),[detail,setDetail]=useState<PersonalMemoryRecordView>();
  const [kind,setKind]=useState(""),[text,setText]=useState(""),[source,setSource]=useState(""),[days,setDays]=useState("30"),[correction,setCorrection]=useState("");
  const [review,setReview]=useState<Frozen>(),[receipt,setReceipt]=useState<PersonalMemoryChangeReceipt>();
  const [unknown,setUnknown]=useState<PersonalMemoryChangeRequest>(),[clock,setClock]=useState(0);
  useEffect(()=>{alive.current=true;return()=>{alive.current=false;++generation.current;};},[]);
  const now=Date.now(),deadline=Math.min(...(list?.items??[]).map(r=>Date.parse(r.expires_at)).filter(t=>t>now));
  useEffect(()=>{if(!Number.isFinite(deadline)||deadline<=Date.now())return;const timer=setTimeout(()=>setClock(c=>c+1),Math.min(2147483647,Math.max(1,deadline-Date.now()+1)));return()=>clearTimeout(timer);},[clock,deadline]);
  const still=(token:number,scope:Role)=>alive.current&&generation.current===token&&roleRef.current===scope;
  const start=(op:Operation)=>{busy.current=op;setOperation(op);setError("");return ++generation.current;};
  const done=(token:number,scope:Role)=>{if(still(token,scope)){busy.current="idle";setOperation("idle");}};
  const changedRole=(v:Role|"")=>{if(busy.current==="confirm")return;++generation.current;busy.current="idle";roleRef.current=v;setRole(v);setList(undefined);setDetail(undefined);setReview(undefined);setReceipt(undefined);setUnknown(undefined);setKind("");setText("");setSource("");setDays("30");setCorrection("");setError("");setOperation("idle");};
  const readList=async()=>{
    if(!role||busy.current!=="idle")return;const scope=role,token=start("list");setList(undefined);setDetail(undefined);setReview(undefined);setCorrection("");setKind("");setText("");setSource("");setDays("30");
    try{const v=await desktop.readPersonalMemoryListNative(scope);if(!still(token,scope))return;if(!validList(v,scope)){setError("所选角色资料列表或版本无法核对，请重新读取。");return;}setList(v);}catch{if(still(token,scope))setError("无法读取该角色本机资料，不能将错误当成空资料。");}finally{done(token,scope);}
  };
  const readDetail=async(row:Item)=>{
    if(!role||!list||busy.current!=="idle"||!row.displayable||!list.items.some(r=>r.id===row.id))return;const scope=role,base=list,token=start("detail");setDetail(undefined);setReview(undefined);setCorrection("");
    try{const v=await desktop.readPersonalMemoryDetailNative({role:scope,base_digest:base.base_digest,id:row.id});if(!still(token,scope))return;if(!matchesDetail(v,base,row)){setError("原资料、角色或列表修订已变化，请重新读取列表。");return;}setDetail(v.record);}catch{if(still(token,scope))setError("无法安全读取指定资料详情，请重新读取列表。");}finally{done(token,scope);}
  };
  const edit=(setter:(value:string)=>void,value:string)=>{
    if(busy.current==="confirm"||busy.current==="list"||busy.current==="detail")return;++generation.current;busy.current="idle";setter(value);setReview(undefined);setError("");setOperation("idle");
  };
  const validDays=/^(?:[1-9]|[1-8][0-9]|90)$/.test(days);
  const validAdd=!!list&&list.add_kinds.some(k=>k===kind)&&textOK(text,1024)&&textOK(source,512,requiredSource(kind))&&!reservedSource(source)&&validDays;
  const canCorrect=!!detail&&detail.can_correct&&activeNow(detail)&&textOK(correction,1024);
  const prepare=async(q:PersonalMemoryChangeRequest)=>{
    if(!role||!list||busy.current!=="idle"||q.role!==role||q.base_digest!==list.base_digest)return;const scope=role,base=list,token=start("preview");setReview(undefined);
    try{const v=await desktop.previewPersonalMemoryChangeNative(q);if(!still(token,scope))return;if(!matchesPreview(v,q,base,detail)){setError("候选资料、原编号、期限或版本不一致，需要重新核对。");return;}if(v.review_digest&&consumed.current.has(`${scope}:${v.review_digest}`)){setError("这个核对摘要已提交过，请核对原角色列表，不再重复提交原摘要。");return;}setReview({request:q,view:v});}catch{if(still(token,scope))setError("无法生成本机资料变更预览，请重新读取原角色资料。");}finally{done(token,scope);}
  };
  const add=()=>{const selected=list?.add_kinds.find(k=>k===kind);if(role&&list&&selected&&validAdd)void prepare({role,base_digest:list.base_digest,action:"add",kind:selected,text,...(source?{source}:{}),ttl_hours:Number(days)*24});};
  const correct=()=>{if(role&&list&&detail&&canCorrect)void prepare({role,base_digest:list.base_digest,action:"correct",id:detail.id,text:correction});};
  const withdraw=(id:string)=>{if(role&&list&&list.items.some(r=>r.id===id))void prepare({role,base_digest:list.base_digest,action:"withdraw",id});};
  const confirm=async()=>{
    if(!role||!list||!review||review.view.status!=="reviewable"||!review.view.review_digest||busy.current!=="idle"||!matchesPreview(review.view,review.request,list,detail))return;
    const scope=role,f=review,base=list,reviewDigest=f.view.review_digest,key=`${scope}:${reviewDigest}`;if(consumed.current.has(key))return;
    const token=start("confirm");consumed.current.add(key);setReview(undefined);setReceipt(undefined);setUnknown(undefined);
    try{const r=await desktop.confirmPersonalMemoryChangeNative({...f.request,review_digest:reviewDigest!});if(!still(token,scope))return;if(!matchesReceipt(r,f,base))throw new Error("invalid receipt");setReceipt(r);}catch{if(still(token,scope)){setUnknown(f.request);setError("原资料变更结果尚未明确，请手动读取原角色列表核对，不会自动重试或重复提交原摘要。");}}finally{if(still(token,scope)){setList(undefined);setDetail(undefined);setCorrection("");setKind("");setText("");setSource("");setDays("30");}done(token,scope);}
  };
  const locked=operation==="confirm"||operation==="list"||operation==="detail";
  return <section className="wb-settings-section" aria-label="个人资料库">
    <h2 className="wb-settings-section-title">个人资料库</h2>
    <div className="wb-settings-card" style={{padding:16}}>
      <p>资料存放在明确选定的本机助手角色中，不会跨角色读取，不自动发送给模型。这里只管理用户明确整理的个人资料，不改任务、旧报告或对话。</p>
      <label className="ah-signal-field">选择资料角色<select value={role} onChange={e=>changedRole(e.target.value as Role|"")} disabled={operation==="confirm"}><option value="">请明确选择角色</option>{Object.entries(roles).map(([id,name])=><option value={id} key={id}>{name}（{id}）</option>)}</select></label>
      <button type="button" disabled={!role||operation!=="idle"} onClick={()=>void readList()}>读取所选角色资料</button>
      {operation!=="idle"&&<p role="status">{operation==="list"?"正在读取明确角色的资料列表…":operation==="detail"?"正在安全读取指定资料详情…":operation==="preview"?"正在核对本机资料变更…":"正在保存一次明确资料变更…"}</p>}
      {error&&<p role="alert">{error}</p>}
      {unknown&&<p>原{unknown.action==="add"?"新增":unknown.action==="correct"?"更正":"撤回"}结果未核实。请手动读取当前角色列表；当前在档资料不一定证明本次写入者或结果。</p>}
      {receipt&&<div className="ah-signal-confirm"><h3>本机资料变更回执</h3><p>{receipt.action==="add"?"已新增":receipt.action==="correct"?"已更正，旧编号已经失效":"已撤回"} · {receipt.record_id}</p>{receipt.replaced_id&&<p>原编号：{receipt.replaced_id}</p>}<p>资料版本已经更新，请手动重新读取当前角色列表。旧报告及对话没有删除。</p></div>}
      {list&&list.role===role&&<>
        <h3>{roles[list.role as Role]}资料列表</h3><p style={{overflowWrap:"anywhere"}}>当前资料修订摘要：{list.base_digest}</p>
        {!list.items.length&&<p>这一明确角色当前没有资料记录。</p>}
        <ul className="ah-signal-fields">{list.items.map(row=><li key={row.id}>
          <strong>{kindLabels[row.kind]} · {rowState(row)}</strong><p style={{overflowWrap:"anywhere"}}>{row.displayable?row.text_preview+(row.truncated?"…（详情查看完整文字）":""):"原文无法安全展示，仅显示元数据。"}</p>
          <small>编号：{row.id} · 到期：{row.expires_at}</small><br/>
          {row.displayable&&<button type="button" disabled={operation!=="idle"} onClick={()=>void readDetail(row)}>查看资料详情</button>}{" "}<button type="button" disabled={operation!=="idle"} onClick={()=>withdraw(row.id)}>撤回这条资料</button>
        </li>)}</ul>
        {detail&&<div className="ah-signal-evidence"><h3>原资料详情</h3><RecordView record={detail}/>
          {detail.can_correct&&activeNow(detail)?<><label className="ah-signal-field">更正后正文<input type="text" value={correction} disabled={locked} onChange={e=>edit(setCorrection,e.target.value)}/></label><p>更正仅更新正文；类型、出处及绝对到期时间保持不变，旧编号失效。</p><button type="button" disabled={!canCorrect||operation!=="idle"} onClick={correct}>预览更正资料</button></>:<p>此资料当前不能通过通用更正修改。信号由绑定公开来源核对，实验复盘请通过专用复盘面板更正。</p>}
        </div>}
        <div className="ah-signal-evidence"><h3>手工新增资料</h3>
          <label className="ah-signal-field">资料类型<select value={kind} disabled={locked} onChange={e=>edit(setKind,e.target.value)}><option value="">请明确选择类型</option>{list.add_kinds.map(k=><option key={k} value={k}>{kindLabels[k]}</option>)}</select></label>
          <label className="ah-signal-field">资料正文<input type="text" value={text} disabled={locked} onChange={e=>edit(setText,e.target.value)}/></label>
          <label className="ah-signal-field">资料出处{requiredSource(kind)?"（必填）":""}<input type="text" value={source} disabled={locked} onChange={e=>edit(setSource,e.target.value)}/></label>
          <label className="ah-signal-field">有效天数<input type="number" min={1} max={90} step={1} value={days} disabled={locked} onChange={e=>edit(setDays,e.target.value)}/></label>
          <p>正文为单行，最多 1024 UTF-8 字节；出处最多 512 字节，案例及反例必填。资料默认 30 天、最长 90 天，信号不在本面板手工录入；会话及实验的内部出处由对应专属入口记录。</p>
          <button type="button" disabled={!validAdd||operation!=="idle"} onClick={add}>预览新增资料</button>
        </div>
        {review&&<div className="ah-signal-confirm"><h3>本机资料变更预览</h3>
          {review.view.status==="existing"?<p>已有相同有效资料（编号 {review.view.existing_id}），不重复新增、不延长有效期。</p>:<>
            {review.view.previous&&<><h4>原资料</h4><RecordView record={review.view.previous}/></>}
            {review.view.candidate&&<><h4>明确候选资料</h4><dl><dt>类型</dt><dd>{kindLabels[review.view.candidate.kind]}</dd><dt>候选正文</dt><dd style={{overflowWrap:"anywhere"}}>{review.view.candidate.text}</dd><dt>出处</dt><dd style={{overflowWrap:"anywhere"}}>{review.view.candidate.source||"未提供出处"}</dd>{review.view.candidate.expires_at?<><dt>原绝对到期时间（不延长）</dt><dd>{review.view.candidate.expires_at}</dd></>:<><dt>有效期限（保存后起算）</dt><dd>{review.view.candidate.ttl_hours! /24} 天</dd></>}</dl></>}
            <p>{review.request.action==="withdraw"?"确认后仅撤回这条本机资料，原编号不能再供以后选择。旧报告和对话不会删除。":review.request.action==="correct"?"确认后生成新资料编号并使原编号失效，类型、出处及绝对到期时间不变。":"确认后仅新增这一明确角色的本机资料，不调用模型。"}</p>
            <button type="button" disabled={operation!=="idle"||(review.request.action==="correct"&&!activeNow(review.view.previous!))} onClick={()=>void confirm()}>{review.request.action==="add"?"确认保存资料":review.request.action==="correct"?"确认更正资料":"确认撤回原资料"}</button>
          </>}
        </div>}
      </>}
    </div>
  </section>;
}
