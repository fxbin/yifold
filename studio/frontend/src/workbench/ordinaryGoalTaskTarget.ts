/** 仅从同一次真实普通目标交接核对中导出当前子任务的只读导航定位。 */
import type {GoalHandoffInspection} from "../desktop/types";

type Identity={taskId:string;goalTaskId:string;goalRevision:number;sequenceDigest:string;sequenceVersion:1;position:number;criterionId:string};
export type OrdinaryGoalTaskTarget=Identity&(
  {kind:"review_required";workflowId?:never;stepId?:never;runId?:never}|
  {kind:"inspect_workflow_acceptance";workflowId:string;stepId:"accept";runId?:never}|
  {kind:"inspect_task_acceptance";workflowId:string;stepId:"review";runId:string}
);
const rec=(v:unknown):v is Record<string,unknown>=>!!v&&typeof v==="object"&&!Array.isArray(v);
const own=(o:object,k:string)=>Object.prototype.hasOwnProperty.call(o,k);
const pos=(v:unknown):v is number=>typeof v==="number"&&Number.isSafeInteger(v)&&v>0;
const nonneg=(v:unknown):v is number=>typeof v==="number"&&Number.isSafeInteger(v)&&v>=0;
const matches=(v:unknown,pattern:RegExp):v is string=>typeof v==="string"&&pattern.exec(v)?.[0]===v;
const taskID=(v:unknown):v is string=>matches(v,/^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/);
const runID=(v:unknown):v is string=>matches(v,/^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/);
const workflowID=(v:unknown):v is string=>matches(v,/^wf_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/)||(matches(v,/^wf_reviewed_limit_[a-f0-9]{64}$/)&&v!=="wf_reviewed_limit_"+"0".repeat(64));
const digest=(v:unknown):v is string=>matches(v,/^sha256:[a-f0-9]{64}$/)&&v!=="sha256:"+"0".repeat(64);
const criterion=(v:unknown):v is string=>matches(v,/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/);
type Counts={listed:number;verified_accepted:number;review_required:number;blocked:number;not_evaluated:number}
const emptyCounts=():Counts=>({listed:0,verified_accepted:0,review_required:0,blocked:0,not_evaluated:0});

/** 拒绝跨版本、坏位置、重复任务或覆盖不一致；不用未核验的后缀推断当前项。 */
function verifiedGoalCurrent(view:GoalHandoffInspection){
  const raw:unknown=view;
  if(!rec(raw)||!rec(raw.progress)||!rec(raw.coverage)||!rec(raw.progress.preview)||!Array.isArray(raw.progress.items))return undefined;
  const p=raw.progress.preview,c=raw.coverage,items:unknown[]=raw.progress.items;
  if(p.review_only!==true||c.review_only!==true||p.sequence_version!==1||c.sequence_version!==1||
    !taskID(p.goal_task_id)||!pos(p.goal_revision)||!digest(p.sequence_digest)||p.goal_task_id!==c.goal_task_id||
    p.goal_revision!==c.goal_revision||p.sequence_digest!==c.sequence_digest||!pos(p.total)||p.total>32||
    !nonneg(p.accepted_prefix)||p.accepted_prefix>=p.total||items.length!==p.total||!taskID(p.task_id)||p.task_id===p.goal_task_id||
    !criterion(p.criterion_id)||(p.status!=="review_required"&&p.status!=="blocked"))return undefined;
  const position=p.accepted_prefix+1,seen=new Set([p.goal_task_id]),counts=new Map<string,Counts>();
  let current:Record<string,unknown>|undefined;
  for(let i=0;i<items.length;i++){
    const item=items[i],status=i<p.accepted_prefix?"accepted":i===p.accepted_prefix?p.status:"not_evaluated";
    if(!rec(item)||item.position!==i+1||!taskID(item.task_id)||seen.has(item.task_id)||!criterion(item.criterion_id)||
      item.status!==status||(i!==p.accepted_prefix&&own(item,"blocker")))return undefined;
    seen.add(item.task_id);
    const row=counts.get(item.criterion_id)??emptyCounts();
    row.listed++;row[status==="accepted"?"verified_accepted":status]++;
    counts.set(item.criterion_id,row);
    if(i===p.accepted_prefix)current=item;
  }
  if(!current||current.task_id!==p.task_id||current.criterion_id!==p.criterion_id)return undefined;
  if(!Array.isArray(c.criteria)||!c.criteria.length||c.criteria.length>32||!nonneg(c.uncovered_criteria)||!nonneg(c.uncovered_required_criteria))return undefined;
  const criteria=new Set<string>();let uncovered=0,required=0,uncoveredRequired=0;
  for(const entry of c.criteria){
    if(!rec(entry)||!criterion(entry.criterion_id)||criteria.has(entry.criterion_id)||typeof entry.required!=="boolean"||
      typeof entry.statement!=="string"||entry.statement.trim()===""||new TextEncoder().encode(entry.statement).length>2048)return undefined;
    criteria.add(entry.criterion_id);
    const row=counts.get(entry.criterion_id)??emptyCounts();
    if(Object.entries(row).some(([key,value])=>entry[key]!==value)||entry.pending_in_view!==row.listed-row.verified_accepted||entry.uncovered!==(row.listed===0))return undefined;
    if(entry.required)required++;
    if(!row.listed){uncovered++;if(entry.required)uncoveredRequired++;}
  }
  if(!required||uncovered!==c.uncovered_criteria||uncoveredRequired!==c.uncovered_required_criteria||[...counts.keys()].some(k=>!criteria.has(k)))return undefined;
  const identity:Identity={taskId:p.task_id,goalTaskId:p.goal_task_id,goalRevision:p.goal_revision,sequenceDigest:p.sequence_digest,sequenceVersion:1,position,criterionId:p.criterion_id};
  return {identity,current,preview:p,items};
}

/** 只允许本次原生已核普通准备目标，返回绑定和最近已验收前驱，不开放新的导航路由。 */
export function preparedGoalMemoryTarget(view:GoalHandoffInspection){
  const v=verifiedGoalCurrent(view);
  if(!v||v.preview.status!=="blocked"||!pos(v.preview.accepted_prefix))return undefined;
  const b=v.current.blocker;
  if(!rec(b)||b.reason!=="workflow_not_attached"||b.task_state!=="active"||!workflowID(b.workflow_id)||
    !rec(b.next_review)||b.next_review.kind!=="locate_prepared_start"||own(b.next_review,"run_id")||own(b.next_review,"step_id"))return undefined;
  const previous=v.items[v.preview.accepted_prefix-1];
  if(!rec(previous)||!taskID(previous.task_id)||previous.status!=="accepted")return undefined;
  return {...v.identity,acceptedPrefix:v.preview.accepted_prefix,predecessorTaskId:previous.task_id,workflowId:b.workflow_id};
}
export type PreparedGoalMemoryTarget=NonNullable<ReturnType<typeof preparedGoalMemoryTarget>>;

export function ordinaryGoalTaskTarget(view:GoalHandoffInspection):OrdinaryGoalTaskTarget|undefined{
  const v=verifiedGoalCurrent(view);
  if(!v)return undefined;
  const {identity,current,preview:p}=v;
  if(p.status==="review_required")return own(current,"blocker")?undefined:{...identity,kind:"review_required"};
  const b=current.blocker;
  if(!rec(b)||b.reason!=="workflow_requires_follow_up"||b.task_state!=="active"||!workflowID(b.workflow_id)||!rec(b.next_review))return undefined;
  const n=b.next_review;
  if(n.kind==="inspect_workflow_acceptance"&&n.step_id==="accept"&&!own(n,"run_id"))return {...identity,kind:"inspect_workflow_acceptance",workflowId:b.workflow_id,stepId:"accept"};
  if(n.kind==="inspect_task_acceptance"&&n.step_id==="review"&&runID(n.run_id))return {...identity,kind:"inspect_task_acceptance",workflowId:b.workflow_id,stepId:"review",runId:n.run_id};
  return undefined;
}
