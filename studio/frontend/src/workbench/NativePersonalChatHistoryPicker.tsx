import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";

type Props={disabled:boolean;onSelect:(chatID:string)=>void};
type History=Awaited<ReturnType<typeof desktop.listPersonalChatHistoryNative>>;
type Item=History["items"][number];
const chatID=/^chat_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/,runID=/^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const roles={organizer:"日程整理助手",explorer:"探索助手"} as const;
const gapLabels={
  root_unavailable:"本机对话记录位置暂不可核对",
  root_limit:"本机对话记录所在范围超出扫描上限",
  candidate_limit:"候选对话超出本次扫描上限，旧记录未全部核对",
  candidate_unverified:"有候选的首次领取无法核对",
  changed:"读取期间对话记录发生变化，请重新查看",
  output_limit:"本次最多展示24项，尚有已核对记录未展示",
} as const;
const coverageLabels={complete:"本次完整覆盖",partial:"部分覆盖，仍可能存在未展示记录",unavailable:"本机记录暂不可核对，不能当成没有对话"} as const;
const has=(obj:object,k:unknown):k is string=>typeof k==="string"&&Object.prototype.hasOwnProperty.call(obj,k);
function timestamp(s:unknown){
  if(typeof s!=="string")return;
  const m=/^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?Z$/.exec(s);
  if(!m)return;
  const ms=Date.parse(m[1]+"Z"),fraction=Number((m[2]??"").padEnd(9,"0"));
  if(!Number.isFinite(ms)||new Date(ms).toISOString().slice(0,19)!==m[1]||m[1].slice(0,4)==="0000"||m[1]==="0001-01-01T00:00:00"&&fraction===0||ms+Math.floor(fraction/1000000)>Date.now())return;
  return {ms,fraction};
}
function validList(v:History){
  if(!v||!has(coverageLabels,v.coverage)||Object.keys(v).length!==3||!Object.keys(v).every(k=>["coverage","items","gaps"].includes(k))||!Array.isArray(v.gaps)||!Array.isArray(v.items)||v.items.length>24||
    new Set(v.gaps).size!==v.gaps.length||!v.gaps.every(g=>has(gapLabels,g)))return false;
  if(v.coverage==="complete"?v.gaps.length!==0:!v.gaps.length)return false;
  if(v.coverage==="unavailable"&&v.items.length!==0)return false;
  const seenChats=new Set<string>(),seenRuns=new Set<string>();
  let previous:{ms:number;fraction:number;id:string}|undefined;
  return v.items.every(r=>{
    if(!r||Object.keys(r).length!==5||!Object.keys(r).every(k=>["chat_id","role","first_run_id","created_at","status"].includes(k))||
      r.status!=="claimed"||typeof r.chat_id!=="string"||typeof r.first_run_id!=="string"||!chatID.test(r.chat_id)||!runID.test(r.first_run_id)||!has(roles,r.role)||seenChats.has(r.chat_id)||seenRuns.has(r.first_run_id))return false;
    const t=timestamp(r.created_at);if(!t)return false;
    // Go 时间戳可含九位小数，不能把同一毫秒的不同瞬时误作并列再按编号排列。
    if(previous&&(t.ms>previous.ms||t.ms===previous.ms&&(t.fraction>previous.fraction||t.fraction===previous.fraction&&r.chat_id<previous.id)))return false;
    seenChats.add(r.chat_id);seenRuns.add(r.first_run_id);previous={...t,id:r.chat_id};return true;
  });
}
export default function NativePersonalChatHistoryPicker({disabled,onSelect}:Props){
  const generation=useRef(0),inFlight=useRef(false),latestDisabled=useRef(disabled);latestDisabled.current=disabled;
  const [loading,setLoading]=useState(false),[result,setResult]=useState<History>(),[error,setError]=useState("");
  useEffect(()=>()=>{++generation.current;},[]);
  useEffect(()=>{
    if(disabled){
      ++generation.current;inFlight.current=false;setLoading(false);
    }
  },[disabled]);
  async function read(){
    if(latestDisabled.current||inFlight.current)return;
    const token=++generation.current;inFlight.current=true;setLoading(true);setResult(undefined);setError("");
    try{
      const v=await desktop.listPersonalChatHistoryNative();
      if(token!==generation.current||latestDisabled.current)return;
      if(!validList(v))throw new Error();
      setResult(v);
    }catch{if(token===generation.current&&!latestDisabled.current)setError("本机个人对话记录无法核对；仍可手动输入原对话编号。");}
    finally{
      if(token===generation.current){inFlight.current=false;setLoading(false);}
    }
  }
  function select(row:Item){
    if(latestDisabled.current||inFlight.current||!result||!result.items.includes(row))return;
    onSelect(row.chat_id);
  }
  return <section className="ah-signal-evidence" aria-label="本机个人对话记录" style={{overflowWrap:"anywhere",minWidth:0}}>
    <h4>本机个人对话记录</h4>
    <p>这里只显示已核对首次领取的记录，非运行、结算或续问资格。选择一个编号只填入原对话输入框，仍需手动读取原个人对话历史。</p>
    <button type="button" disabled={disabled||loading} onClick={()=>void read()}>{result?"重新读取本机个人对话记录":"读取本机个人对话记录"}</button>
    {loading&&<p role="status">正在核对本机对话记录…</p>}{error&&<p role="alert">{error}</p>}
    {result&&<>
      <p>{coverageLabels[result.coverage]}</p>{!!result.gaps.length&&<div><strong>覆盖缺口</strong><ul>{result.gaps.map(g=><li key={g}>{gapLabels[g as keyof typeof gapLabels]}</li>)}</ul></div>}
      {result.items.map(row=><div className="ah-signal-evidence" key={row.chat_id}><dl><dt>原对话编号</dt><dd>{row.chat_id}</dd><dt>角色 / 首次领取创建时间</dt><dd>{roles[row.role]} · {row.created_at}</dd><dt>首次运行编号</dt><dd>{row.first_run_id}</dd><dt>记录状态</dt><dd>已核对首次领取</dd></dl>
        <button type="button" aria-label={"选择原对话编号："+row.chat_id} disabled={disabled||loading} onClick={()=>select(row)}>选择原对话编号</button>
      </div>)}
      {result.items.length===0&&result.coverage==="complete"&&<p>本次完整覆盖没有可展示的首次领取记录。</p>}
    </>}
  </section>;
}
