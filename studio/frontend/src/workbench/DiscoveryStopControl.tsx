/** 原探索停止控制：只通知唯一父控制点，不自己发送请求，也不宣称远端停止。 */
import {useRef,useState} from "react";

export type DiscoveryStopState="requesting"|"stop_requested"|"not_running"|"unknown";
type Props={studyID:string;planReviewDigest:string;pending:boolean;stopState?:DiscoveryStopState;onStop:(studyID:string,planReviewDigest:string)=>void};
const valid=(studyID:string,planReviewDigest:string)=>/^study_[0-9a-f]{64}$/.test(studyID)&&/^sha256:[0-9a-f]{64}$/.test(planReviewDigest);
const text:Record<DiscoveryStopState,string>={
  requesting:"正在等待本机停止请求回执。",
  stop_requested:"已向本机请求停止后续请求；这不保证已经发出的请求停止处理或不产生费用。",
  not_running:"本机未找到与原编号及原计划匹配的在途控制；这不表示未发送、已停止或没有费用。",
  unknown:"停止请求结果尚未核对；既有请求可能仍处理或计费。",
};
export default function DiscoveryStopControl({studyID,planReviewDigest,pending,stopState,onStop}:Props){
  const scope=JSON.stringify([studyID,planReviewDigest]);const fired=useRef(new Set<string>());const [attempted,setAttempted]=useState("");
  if(!valid(studyID,planReviewDigest))return null;
  const state=stopState??(attempted===scope?"requesting":undefined);
  const stop=()=>{if(!pending||state||fired.current.has(scope))return;fired.current.add(scope);setAttempted(scope);onStop(studyID,planReviewDigest);};
  if(!pending&&!state)return null;
  return <div className="ah-signal-evidence" aria-label="原探索停止控制">
    {pending&&!state&&<>
      <button type="button" onClick={stop}>停止后续请求</button>
      <p>停止只针对这一原探索编号和原发送计划，已经发出的模型请求可能仍被处理或计费。</p>
    </>}
    {state&&Object.prototype.hasOwnProperty.call(text,state)&&<p role="status">{text[state]} 请等待并手动核对原探索回执，不会自动重发或重新确认。</p>}
  </div>;
}
