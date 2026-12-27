import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeSignalWatchHistory,NativeSignalWatchHistoryItem,NativeSignalWatchView} from "../desktop/types";
import {digest,mandateID} from "./nativeCaptureFields";

const watchID=/^watch_[0-9a-f]{64}$/;
const at=(s:unknown)=>typeof s==="string"?Date.parse(s):NaN;
const count=(v:unknown,min:number,max:number)=>typeof v==="number"&&Number.isSafeInteger(v)&&v>=min&&v<=max;
const coverageLabels={complete:"完整（本次有界核对）",partial:"部分覆盖（存在缺口）",unavailable:"本机回执暂不可核对"};
const statusLabels:Record<string,string>={ended:"已结束",unconfirmed:"未核对",not_found:"本次未找到",running:"当前宿主有前台调用",stopping:"当前宿主正在停止"};
const reasonLabels:Record<string,string>={elapsed:"到达绝对截止",budget:"达到本次额度",changed:"发现变化",source_lost:"原来源失效",unavailable:"未能核对来源",control_changed:"原授权或控制变化",pending:"检查结果仍未知",cancelled:"本次值守已取消",unknown:"结果尚未核对"};
const resultLabels:Record<string,string>={same:"与基准一致",changed:"发现变化",source_lost:"原来源失效",unavailable:"来源未核对"};
const has=(obj:Record<string,string>,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(obj,k);
// App 只产生固定的覆盖缺口说明，不显示来自文件或外部的任意字符串。
const gapLabels=new Set(["值守记录位置暂不可核对","值守记录所在目录超出本次扫描上限","仅核对最近更新的 128 份值守记录，旧记录未全部核对","部分值守记录位置或内容未核对","读取期间值守记录发生变化，请重新查看","每组最多展示24份回执，尚有本次已核对记录未展示"]);
const fields=["watch_id","status","mandate_id","base_revision","last_revision","started_at","until","max_checks","checks_attempted","checks_confirmed","reason","last_result"];
function validItem(v:NativeSignalWatchHistoryItem,status:"unconfirmed"|"ended"){
  if(!v||v.status!==status||!watchID.test(v.watch_id)||Object.keys(v).some(k=>!fields.includes(k)))return false;
  if(status==="unconfirmed"&&v.mandate_id===undefined)return Object.keys(v).every(k=>["watch_id","status"].includes(k));
  if(status==="unconfirmed"&&v.last_revision===undefined)return !!v.mandate_id&&mandateID.test(v.mandate_id)&&count(v.base_revision,1,Number.MAX_SAFE_INTEGER)&&v.reason==="unknown"&&Object.keys(v).every(k=>["watch_id","status","mandate_id","base_revision","reason"].includes(k));
  return !!v.mandate_id&&mandateID.test(v.mandate_id)&&count(v.base_revision,1,Number.MAX_SAFE_INTEGER-1)&&count(v.last_revision,v.base_revision!,Number.MAX_SAFE_INTEGER)&&count(v.max_checks,1,8)&&
    count(v.checks_attempted,0,v.max_checks!)&&count(v.checks_confirmed,0,v.checks_attempted!)&&v.last_revision===v.base_revision!+v.checks_confirmed!&&at(v.started_at)<at(v.until)&&at(v.until)-at(v.started_at)<=86400000&&
    has(reasonLabels,v.reason)&&(v.checks_confirmed===0?v.last_result===undefined:has(resultLabels,v.last_result))&&
    (status!=="ended"||v.checks_attempted===v.checks_confirmed&&!["unknown","pending"].includes(v.reason!)&&(v.reason!=="budget"||v.checks_confirmed===v.max_checks)&&
      (v.reason!=="changed"||v.last_result==="changed")&&(v.reason!=="unavailable"||v.last_result==="unavailable"));
}
function validList(v:NativeSignalWatchHistory){
  if(!v||!has(coverageLabels,v.coverage)||!Array.isArray(v.unconfirmed)||!Array.isArray(v.ended)||!Array.isArray(v.gaps)||
    Object.keys(v).some(k=>!["coverage","observed_count","scanned_count","unconfirmed_count","ended_count","unconfirmed","ended","gaps"].includes(k))||
    v.unconfirmed.length>24||v.ended.length>24||v.gaps.length>gapLabels.size||new Set(v.gaps).size!==v.gaps.length||!v.gaps.every(g=>gapLabels.has(g)))return false;
  const ids=[...v.unconfirmed,...v.ended].map(i=>i?.watch_id);
  if(new Set(ids).size!==ids.length||!v.unconfirmed.every(i=>validItem(i,"unconfirmed"))||!v.ended.every(i=>validItem(i,"ended")))return false;
  if(v.coverage==="unavailable")return v.observed_count===undefined&&v.scanned_count===undefined&&v.unconfirmed_count===undefined&&v.ended_count===undefined&&ids.length===0&&v.gaps.length>0;
  if(!count(v.observed_count,0,4096)||!count(v.scanned_count,0,Math.min(v.observed_count!,128))||!count(v.unconfirmed_count,v.unconfirmed.length,v.scanned_count!)||
    !count(v.ended_count,v.ended.length,v.scanned_count!)||v.unconfirmed_count!+v.ended_count! !==v.scanned_count)return false;
  return v.coverage==="partial"?v.gaps.length>0:v.gaps.length===0&&v.observed_count===v.scanned_count&&v.unconfirmed.length===v.unconfirmed_count&&v.ended.length===v.ended_count;
}
// 持久列表与当前宿主的短暂调用状态不能混为一谈；回执证明不进入展示。
function detailFor(v:NativeSignalWatchView,row:NativeSignalWatchHistoryItem):NativeSignalWatchHistoryItem|{watch_id:string;status:"not_found"|"running"|"stopping"}|undefined{
  if(!v||v.watch_id!==row.watch_id||!watchID.test(v.watch_id)||!has(statusLabels,v.status))return;
  if(v.status==="not_found")return Object.keys(v).every(k=>k==="watch_id"||k==="status")?{watch_id:v.watch_id,status:v.status}:undefined;
  if(v.status==="running"||v.status==="stopping")return row.status==="unconfirmed"&&!!v.review_digest&&digest.test(v.review_digest)&&Object.keys(v).every(k=>["watch_id","status","review_digest"].includes(k))?{watch_id:v.watch_id,status:v.status}:undefined;
  if(v.review_digest!==undefined&&!digest.test(v.review_digest)||v.mandate_id!==undefined&&!v.review_digest)return;
  const {review_digest:_,...projection}=v;
  const d=projection as NativeSignalWatchHistoryItem;
  if(!validItem(d,v.status))return;
  if(d.mandate_id!==undefined&&row.mandate_id!==undefined&&(d.mandate_id!==row.mandate_id||d.base_revision!==row.base_revision))return;
  if(d.last_revision!==undefined&&row.last_revision!==undefined){
    if(d.started_at!==row.started_at||d.until!==row.until||d.max_checks!==row.max_checks||d.last_revision<row.last_revision||d.checks_attempted!<row.checks_attempted!||d.checks_confirmed!<row.checks_confirmed!)return;
    if(row.status==="ended"&&(d.status!=="ended"||fields.some(k=>d[k as keyof NativeSignalWatchHistoryItem]!==row[k as keyof NativeSignalWatchHistoryItem])))return;
  }
  return d;
}
type Detail=NonNullable<ReturnType<typeof detailFor>>;
function Summary({v}:{v:Detail}){
  return <dl><dt>原值守编号 / 状态</dt><dd>{v.watch_id}<br/>{statusLabels[v.status]}</dd>
    {"mandate_id" in v&&v.mandate_id&&<><dt>原委托 / 起始修订</dt><dd>{v.mandate_id} · {v.base_revision}</dd></>}
    {"last_revision" in v&&v.last_revision!==undefined&&<><dt>最后已结算修订（非当前委托状态）</dt><dd>{v.last_revision}</dd></>}
    {"checks_confirmed" in v&&v.checks_confirmed!==undefined&&<><dt>已结算 / 已尝试 / 本次上限</dt><dd>{v.checks_confirmed} / {v.checks_attempted} / {v.max_checks}</dd><dt>实际启动 / 原绝对截止</dt><dd>{v.started_at} 至 {v.until}</dd></>}
    {"last_result" in v&&v.last_result&&<><dt>最后已结算结果</dt><dd>{resultLabels[v.last_result]}</dd></>}
    {"reason" in v&&v.reason&&<><dt>结算或未知原因</dt><dd>{reasonLabels[v.reason]}</dd></>}
  </dl>;
}
export default function SignalWatchHistoryPanel(){
  const generation=useRef(0),pending=useRef<"list"|string>(),[operation,setOperation]=useState<"list"|string>(),[list,setList]=useState<NativeSignalWatchHistory>(),
    [selected,setSelected]=useState<string>(),[detail,setDetail]=useState<Detail>(),[error,setError]=useState(""),[detailError,setDetailError]=useState("");
  useEffect(()=>()=>{++generation.current;},[]);
  async function load(){
    if(pending.current==="list")return;const token=++generation.current;pending.current="list";setOperation("list");setError("");setDetailError("");setList(undefined);setSelected(undefined);setDetail(undefined);
    try{
      const v=await desktop.listSignalWatchHistoryNative();if(token!==generation.current)return;
      if(!validList(v))throw new Error();
      setList(v);
    }catch{if(token===generation.current)setError("本机值守回执列表无法核对；不能当作没有未核对记录。");}
    finally{if(token===generation.current){pending.current=undefined;setOperation(undefined);}}
  }
  async function inspect(row:NativeSignalWatchHistoryItem){
    if(pending.current==="list"||pending.current===row.watch_id||!list||![...list.unconfirmed,...list.ended].some(r=>r===row))return;
    const token=++generation.current;pending.current=row.watch_id;setOperation(row.watch_id);setSelected(row.watch_id);setDetail(undefined);setDetailError("");
    try{
      const raw=await desktop.readSignalWatchStatusNative(row.watch_id);if(token!==generation.current)return;
      const v=detailFor(raw,row);if(!v)throw new Error();
      setDetail(v);
    }catch{if(token===generation.current)setDetailError("无法核对这一原编号的详情；不能判断为已结束或不存在。");}
    finally{if(token===generation.current){pending.current=undefined;setOperation(undefined);}}
  }
  const rows=(items:NativeSignalWatchHistoryItem[])=>items.map(row=><div key={row.watch_id} className="ah-signal-evidence"><Summary v={row}/><button type="button" aria-label={"查看原值守详情："+row.watch_id} disabled={operation===row.watch_id} onClick={()=>void inspect(row)}>查看原值守详情</button></div>);
  return <section className="ah-signal-evidence" aria-label="原值守回执" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h3>原值守回执</h3><p>只读核对原前台值守的持久回执。未核对不等于仍在运行；历史不会自动刷新、恢复、执行或发起停止。</p>
    <button type="button" disabled={operation==="list"} onClick={()=>void load()}>{list?"重新读取值守回执":"读取本机值守回执"}</button>
    {operation==="list"&&<p role="status">正在本机核对有限回执…</p>}{error&&<p role="alert">{error}</p>}
    {list&&<><h4>本次读取覆盖</h4><p>{coverageLabels[list.coverage]}</p>
      {list.observed_count!==undefined?<p>已观测 {list.observed_count} 个编号，扫描 {list.scanned_count} 个；未核对 {list.unconfirmed_count} 个（展示 {list.unconfirmed.length}），已结束 {list.ended_count} 个（展示 {list.ended.length}）。</p>:<p>覆盖与分类计数暂无可信值，不视作零。</p>}
      {!!list.gaps.length&&<div><h4>覆盖缺口</h4><ul>{list.gaps.map((gap,i)=><li key={i}>{gap}</li>)}</ul><p>不能据此断言其余没有未核对记录。</p></div>}
      <h4>未核对的原值守</h4>{list.unconfirmed.length?rows(list.unconfirmed):<p>{list.coverage==="complete"?"本次完整核对未发现未核对项。":"本次展示没有未核对项；范围并不完整。"}</p>}
      <details><summary>已结束历史（本次展示 {list.ended.length}）</summary>{rows(list.ended)}{!list.ended.length&&<p>本次未展示已结束项。</p>}</details>
    </>}
    {selected&&<div className="ah-signal-confirm" aria-label="原值守只读详情"><h4>原值守只读详情</h4><p>所选原编号：{selected}</p>
      {operation===selected&&<p role="status">正在读取该原编号…</p>}{detailError&&<p role="alert">{detailError}</p>}{detail&&<><Summary v={detail}/>
        {detail.status==="running"||detail.status==="stopping"?<p>这是当前宿主调用状态，不代表已有新检查结算。这里只读，不提供启动或停止操作。</p>:detail.status==="unconfirmed"?<p>回执尚未核对，不代表正在运行，不能据此推断当前委托修订。</p>:detail.status==="not_found"?<p>本次按原编号未找到；不改变上方读取时的历史记录。</p>:null}
      </>}
    </div>}
  </section>;
}
