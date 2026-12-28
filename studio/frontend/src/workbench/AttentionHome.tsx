/**
 * [INPUT]: 原生个人清单、当前工作区的会话与流程观察。
 * [OUTPUT]: 今日决策、异常、承诺、机会与委托的只读首页。
 * [POS]: 复用工作台导航。外部文本按纯文本显示，不解释为链接或指令。
 */
import { useEffect, useMemo, useRef, useState } from "react";
import { desktop } from "../desktop/client";
import type { AttentionItem, AttentionView, DiscoveryNativeRunView, RunHistoryView, WorkflowInstanceView } from "../desktop/types";
import SignalReviewPanel from "./SignalReviewPanel";
import SignalWatchHistoryPanel from "./SignalWatchHistoryPanel";
import NativeSignalBackgroundWatchPanel from "./NativeSignalBackgroundWatchPanel";
import NativeTodoPanel, {type NativeTodoAttempt} from "./NativeTodoPanel";
import type {TodoReminderLocator} from "./NativeTodoReminderPanel";
import {itemID,mandateID,line} from "./nativeCaptureFields";
import NativeCalendarPanel, {type NativeCalendarAttempt} from "./NativeCalendarPanel";
import NativePersonalChatPanel, {type TodoChatDraftProposal} from "./NativePersonalChatPanel";
import NativePersonalChatContinuePanel from "./NativePersonalChatContinuePanel";
import type {PersonalChatMemoryAttempt} from "./NativePersonalChatMemoryPanel";
import type { DiscoveryRunAnchor, DiscoveryStopState } from "./SelectedDiscoveryModelPlanPanel";
import DiscoveryStopControl from "./DiscoveryStopControl";
import DiscoveryNativeResources, {validDiscoveryNativeResources} from "./DiscoveryNativeResources";
import DiscoveryReportPanel from "./DiscoveryReportPanel";
import DiscoveryAdoptionHistoryPanel from "./DiscoveryAdoptionHistoryPanel";
import "./attention.css";

export type DiscoveryAttempt = {anchor:DiscoveryRunAnchor;owner:symbol;pending:boolean;state:DiscoveryNativeRunView["state"]|"in_flight";stopState?:DiscoveryStopState;stopToken?:symbol;resources?:DiscoveryNativeRunView["resources"]};
export type DiscoveryAttemptLedger = Map<string,DiscoveryAttempt>;
const studyIDPattern=/^study_[0-9a-f]{64}$/;
const proofDigest=/^sha256:[0-9a-f]{64}$/;
const runStates = new Set(["not_started","unconfirmed","awaiting_choice","stopped","historical","foreign_receipt"]);
const runPhases = new Set(["proposal_started","proposal_complete","proposal_stopped","challenge_started","challenge_complete","challenge_stopped","awaiting_choice","dismissed","adopting","adopted"]);
const runStatusText: Record<DiscoveryAttempt["state"],string> = {
  in_flight:"原发送请求正在等待结果，不会自动重复发送。",
  unconfirmed:"原发送结果尚待核对，不表示未发送；不会自动重试。",
  not_started:"未找到本次领取记录，不能据此推断没有发送或计费。",
  awaiting_choice:"已核对本次原生探索形成待人工选择报告；尚未采用或执行任务。",
  stopped:"原探索已停止，保留原报告与回执，不自动重试。",
  historical:"原编号已有历史状态，不能据此认定为本次新发送。",
  foreign_receipt:"原编号有其他来源或不匹配的历史回执，不能证明本次发送。",
};
function validRunAnchor(a:DiscoveryRunAnchor,id:string){return a.study_id===id&&studyIDPattern.test(id)&&id==="study_"+a.input_digest.slice(7)&&[a.input_digest,a.review_digest,a.plan_review_digest].every(x=>proofDigest.test(x))&&new Set([a.input_digest,a.review_digest,a.plan_review_digest]).size===3;}
function matchedResources(v:DiscoveryNativeRunView,a:DiscoveryRunAnchor){
  if(v.review_digest!==a.review_digest||v.plan_review_digest!==a.plan_review_digest||!validDiscoveryNativeResources(v.resources)||a.stage_caps?.length!==2||!v.resources.stages.every((s,i)=>s.input_token_cap===a.stage_caps![i].input&&s.output_token_cap===a.stage_caps![i].output))return undefined;
  return v.resources;
}
function matchingRunView(v:DiscoveryNativeRunView,a:DiscoveryRunAnchor){
  if(!v||v.study_id!==a.study_id||v.input_digest!==a.input_digest||!runStates.has(v.state)||(v.phase&&!runPhases.has(v.phase))||(v.report_digest&&!proofDigest.test(v.report_digest)))return false;
  const bound=v.review_digest===a.review_digest&&v.plan_review_digest===a.plan_review_digest;
  const absent=!v.review_digest&&!v.plan_review_digest;
  if(v.state==="awaiting_choice")return bound&&v.phase==="awaiting_choice"&&!!v.report_digest;
  if(v.state==="historical")return bound&&["dismissed","adopting","adopted"].includes(v.phase??"")&&!!v.report_digest;
  if(v.state==="stopped")return bound&&["proposal_stopped","challenge_stopped"].includes(v.phase??"")&&!v.report_digest;
  if(v.state==="not_started")return absent&&!v.phase&&!v.report_digest;
  if(v.state==="foreign_receipt")return absent;
  return v.state==="unconfirmed"&&(bound||absent)&&!v.report_digest;
}

type Props = {
  workspace: string;
  workspaceReady?: boolean;
  discoveryAttempts?: DiscoveryAttemptLedger;
  personalChatMemoryAttempts?: Map<string,PersonalChatMemoryAttempt>;
  todoReminderAckAttempts?:Map<string,"pending"|"closed">;
  calendarAttempts?:Map<string,NativeCalendarAttempt>;
  todoAttempts?:Map<string,NativeTodoAttempt>;
  onDiscoveryAttemptsChanged?: ()=>void;
  onOpenPersonalRecords?: ()=>void;
  personalChatActive?:boolean;
  firstChatActive?:boolean;
  continuationChatActive?:boolean;
  todoReminderWaitActive?:boolean;
  onTodoReminderWaitActiveChange?:(active:boolean)=>void;
  onPersonalChatActiveChange?:(active:boolean)=>void;
  onPersonalChatContinuationActiveChange?:(active:boolean)=>void;
  runs: RunHistoryView[];
  instances: WorkflowInstanceView[];
  workflowError: boolean;
  onRun: (id: string) => void;
  onWorkflow: (id: string) => void;
  onRefresh: () => Promise<void>;
};
type Row = AttentionItem & { open?: () => void; actionLabel?: string; actionText?: string; disabled?: boolean };
type ReviewEntry = {id: string; revision: number; title: string};
type ReportEntry = {id?: string; serial: number};
type AttentionDraftProposal =
  | {destination:"chat";proposal:TodoChatDraftProposal}
  | {destination:"todo";proposal:{serial:number;title:string}};
type AttentionReadQueue = {version:number;running:boolean;reason:"manual"|"applied"};
const newAttentionReadQueue=():AttentionReadQueue=>({version:0,running:false,reason:"manual"});

const labels: Record<string, string> = {
  conflict: "时间冲突", overdue: "已逾期", scheduled: "已安排", today: "今天到期",
  undated: "未定日期", due: "已到期", in_progress: "进行中", review: "待核对",
  attention: "需关注", clear: "已核对", unknown: "尚不确定", paused: "已暂停",
  expired: "已过期", exhausted: "次数用完", test: "可试验", hold: "待补证",
  stale: "资料变化", unavailable: "无法读取", check_host: "需检查",
  approval: "待审批", reconcile: "待对账", failed: "失败",
};

function nativeReminderID(id:string){
  return /^native-todo-reminder-(mandate_[0-9]{1,20}_[A-Za-z0-9_-]{22})$/.exec(id)?.[0]===id?id.slice("native-todo-reminder-".length):undefined;
}
function createdReminderPair(row:AttentionItem){
  const v=row.reminder_locator;
  if(row.status!=="due"||typeof row.id!=="string"||itemID.exec(row.id)?.[0]!==row.id||!v||typeof v!=="object"||Array.isArray(v)||
    Object.keys(v).length!==2||!Object.prototype.hasOwnProperty.call(v,"mandate_id")||!Object.prototype.hasOwnProperty.call(v,"reminder_id")||
    typeof v.mandate_id!=="string"||mandateID.exec(v.mandate_id)?.[0]!==v.mandate_id||v.reminder_id!==row.id||row.id==="item_"+v.mandate_id.slice("mandate_".length))return;
  return v;
}
function sourceCommand(id: string) {
  const local=nativeReminderID(id);if(local)return "在本机提醒授权区手动核对原编号：" + local;
  if (/^followup_[0-9a-f]{64}$/.test(id)) return "yifold assistant mandate follow-up-status --id " + id;
  if (id.startsWith("study_")) return "yifold assistant discover report --id " + id;
  if (id.startsWith("mandate_")) return "yifold assistant mandate status --id " + id;
  return id;
}

function isLaterIssue(row: Row) {
  return row.priority === "later" && row.status === "review" && /^mandate_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/.test(row.id);
}

function Section({ title, rows, secondary = [], empty, tone = "neutral" }: {
  title: string; rows: Row[]; secondary?: Row[]; empty: string; tone?: "neutral" | "alert" | "opportunity";
}) {
  const renderRows = (items: Row[]) => items.map((row, index) => {
    const content = <>
      <span className="ah-text"><strong>{row.title}</strong><small>{row.detail}{row.actionText&&" · "+row.actionText}</small></span>
      <span className={"ah-label ah-" + row.status}>{labels[row.status] ?? row.status}</span>
    </>;
    const key = row.id + "-" + index;
    return row.open ? (
      <button key={key} className="ah-row" type="button" onClick={row.open} aria-label={row.actionLabel} disabled={row.disabled}>{content}<span aria-hidden="true">→</span></button>
    ) : (
      <details key={key}>
        <summary className="ah-row">{content}<span className="ah-chevron" aria-hidden="true">⌄</span></summary>
        <code dir="ltr">{sourceCommand(row.id)}</code>
      </details>
    );
  });
  return (
    <section className={"ah-section ah-" + tone} aria-label={title}>
      <h2>{title} <span>{rows.length + secondary.length}</span></h2>
      {rows.length === 0 && <p className="ah-empty">{empty}</p>}
      {renderRows(rows)}
      {secondary.length > 0 && <details className="ah-later">
        <summary className="ah-row">
          <span className="ah-text"><strong>已记录选择，仍可核对</strong></span>
          <span className="ah-label">{secondary.length}</span>
          <span className="ah-chevron" aria-hidden="true">⌄</span>
        </summary>
        <p className="ah-empty">仅降低展示优先级，不会自动确认变化或推进比较基准，也不是行动授权。刷新后会按当前资料重新核对。</p>
        {renderRows(secondary)}
      </details>}
    </section>
  );
}

/** 按操作归属合并重复提醒。进行中的操作不提供对账建议。 */
function workspaceRows({ runs, instances, onWorkflow, onRun }: Props) {
  const decisions: Row[] = [];
  const issues: Row[] = [];
  const covered = new Set<string>();
  for (const wf of instances) {
    if (wf.finished) continue;
    const pending = wf.pending_reconcile ?? wf.pending_approval;
    if (!pending) continue;
    covered.add(pending.run_id);
    if (wf.pending_reconcile && wf.operation_liveness === "in_flight") continue;
    const reconcile = Boolean(wf.pending_reconcile);
    (reconcile ? issues : decisions).push({
      id: wf.workflow_id, title: wf.definition_name || wf.workflow_id, detail: "工作流 · 查看步骤与证据",
      status: reconcile ? "reconcile" : "approval", open: () => onWorkflow(wf.definition?.id || wf.workflow_id),
    });
  }
  for (const run of runs) {
    if (covered.has(run.run_id)) continue;
    if (run.waiting_reconcile && run.operation_liveness === "in_flight") continue;
    const status = run.waiting_reconcile ? "reconcile" : run.waiting_approval ? "approval" : "failed";
    (status === "approval" ? decisions : issues).push({
      id: run.run_id, title: run.title || run.task || run.run_id, detail: "会话 · 查看运行记录",
      status, open: () => onRun(run.run_id),
    });
  }
  return { decisions, issues };
}

export default function AttentionHome(props: Props) {
  const [version, setVersion] = useState(0);
  const [view, setView] = useState<AttentionView>();
  const [error, setError] = useState(false);
  const [appliedReadFailure,setAppliedReadFailure]=useState(false);
  const attentionReadQueue=useRef(newAttentionReadQueue());
  const canReadApplied=useRef<()=>boolean>(()=>false);
  const pendingConfirmedWaitRead=useRef(false);
  const waitOwnerActive=useRef(false);
  waitOwnerActive.current=props.todoReminderWaitActive===true;
  const [workspaceError, setWorkspaceError] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [busy, setBusy] = useState(true);
  const [reviewEntry, setReviewEntry] = useState<ReviewEntry>();
  const [reportEntry, setReportEntry] = useState<ReportEntry>();
  const [personalSaving, setSavingReview] = useState(false);
  const [calendarBusy,setCalendarBusy]=useState(false);
  const calendarBusyRef=useRef(false);
  const [todoLocatorBusy,setTodoLocatorBusy]=useState(false),todoLocatorBusyRef=useRef(false);
  const [reminderLocator,setReminderLocator]=useState<TodoReminderLocator>(),locatorSerial=useRef(0);
  const locatorWorkspace=useRef(props.workspace);
  if(locatorWorkspace.current!==props.workspace){locatorWorkspace.current=props.workspace;if(reminderLocator)setReminderLocator(undefined);}
  // 两个方向共用一个待采用的本机提议槽，不预览、不发送、不保存。
  // 已明确采用的普通问题或待办标题仍由用户编辑。
  const [todoDraftProposal,setTodoDraftProposal]=useState<AttentionDraftProposal>();
  const todoDraftProposalRef=useRef<AttentionDraftProposal>(),todoDraftSerial=useRef(0);
  const todoDraftEpoch=useRef(Symbol("todo-draft")),todoDraftChat=useRef<HTMLFieldSetElement>(null),todoDraftTodo=useRef<HTMLFieldSetElement>(null);
  const todoDraftContext=useMemo(()=>Symbol("todo-draft-context"),[props.workspace,props.workspaceReady]);
  const todoDraftContextRef=useRef(todoDraftContext);
  function clearTodoDraftProposal(){
    todoDraftEpoch.current=Symbol("todo-draft");
    if(todoDraftProposalRef.current){todoDraftProposalRef.current=undefined;setTodoDraftProposal(undefined);}
  }
  if(todoDraftContextRef.current!==todoDraftContext){
    todoDraftContextRef.current=todoDraftContext;clearTodoDraftProposal();
  }
  const onTodoLocatorBusyChange=(value:boolean)=>{
    todoLocatorBusyRef.current=value;setTodoLocatorBusy(value);
    if(value){setReminderLocator(undefined);if(todoDraftContextRef.current===todoDraftContext)clearTodoDraftProposal();}
  };
  const consumeReminderLocator=(serial:number)=>setReminderLocator(v=>v?.serial===serial?undefined:v);
  const onCalendarBusyChange=(v:boolean)=>{calendarBusyRef.current=v;setCalendarBusy(v);if(v&&todoDraftContextRef.current===todoDraftContext)clearTodoDraftProposal();};
  const savingRef = useRef<symbol>();
  const reviewOwner=useMemo(()=>Symbol("attention-signal"),[reviewEntry]);
  const reportOwner=useMemo(()=>Symbol("attention-report"),[reportEntry]);
  const backgroundSignalOwner=useMemo(()=>Symbol("attention-background-signal"),[]);
  const activeOwners=useRef({reviewOwner,reportOwner,backgroundSignalOwner});activeOwners.current={reviewOwner,reportOwner,backgroundSignalOwner};
  const mounted=useRef(true);
  const localAttempts=useRef<DiscoveryAttemptLedger>(new Map());
  const attempts=props.discoveryAttempts??localAttempts.current;
  const [,setAttemptRevision]=useState(0);
  const [checkingReceipt,setCheckingReceipt]=useState("");
  const checkingRef=useRef("");
  const hasInFlight=()=>Array.from(attempts.values()).some(a=>a.pending);
  const isLocked=()=>calendarBusyRef.current||!!savingRef.current||hasInFlight()||(props.personalChatActive===true||props.todoReminderWaitActive===true);
  const savingReview=calendarBusy||personalSaving||hasInFlight()||props.personalChatActive===true||props.todoReminderWaitActive===true;
  // The calendar operation itself may still be completing its UI callback.
  // Other existing active/unknown operations do not grant a new read.
  canReadApplied.current=()=>!savingRef.current&&!hasInFlight()&&props.personalChatActive!==true&&props.todoReminderWaitActive!==true;
  const changedAttempts=()=>{if(mounted.current)setAttemptRevision(n=>n+1);props.onDiscoveryAttemptsChanged?.();};
  useEffect(()=>{mounted.current=true;attentionReadQueue.current=newAttentionReadQueue();pendingConfirmedWaitRead.current=false;return()=>{
    mounted.current=false;attentionReadQueue.current=newAttentionReadQueue();pendingConfirmedWaitRead.current=false;
    todoDraftProposalRef.current=undefined;todoDraftEpoch.current=Symbol("todo-draft-unmounted");
  };},[]);
  const setPersonalSaving = (owner:symbol,value: boolean) => {
    if(value){if(!mounted.current||isLocked()||!Object.values(activeOwners.current).includes(owner))return false;savingRef.current=owner;clearTodoDraftProposal();if(mounted.current)setSavingReview(true);return true;}
    if(savingRef.current!==owner)return false;savingRef.current=undefined;if(mounted.current)setSavingReview(false);return true;
  };
  const beginDiscovery=(owner:symbol,id:string,anchor:DiscoveryRunAnchor)=>{
    if(owner!==activeOwners.current.reviewOwner||attempts.has(id)||!validRunAnchor(anchor,id)||!setPersonalSaving(owner,true))return false;
    attempts.set(id,{anchor,owner,pending:true,state:"in_flight"});changedAttempts();return true;
  };
  const recordDiscovery=(owner:symbol,value:DiscoveryNativeRunView)=>{
    const attempt=attempts.get(value.study_id);
    if(!mounted.current||owner!==activeOwners.current.reviewOwner||attempt?.owner!==owner||!matchingRunView(value,attempt.anchor))return;
    attempts.set(value.study_id,{...attempt,state:value.state,resources:matchedResources(value,attempt.anchor)});changedAttempts();
  };
  const endDiscovery=(owner:symbol,id:string)=>{
    const attempt=attempts.get(id);if(attempt?.owner!==owner)return;
    if(attempt.pending){attempts.set(id,{...attempt,pending:false,state:attempt.state==="in_flight"?"unconfirmed":attempt.state});changedAttempts();}
    setPersonalSaving(owner,false);
  };
  // Stop完全独立于确认发送Promise。两个UI入口共享同一App ledger，先占用原号stop意图，最多一次。
  const stopDiscovery=async(id:string,planReviewDigest:string)=>{
    const attempt=attempts.get(id);
    if(!attempt?.pending||attempt.stopState||attempt.anchor.plan_review_digest!==planReviewDigest||!proofDigest.test(planReviewDigest)||
      typeof desktop.nativeSelectedDiscoveryRunAvailable!=="function"||!desktop.nativeSelectedDiscoveryRunAvailable())return;
    const token=Symbol("one-stop");attempts.set(id,{...attempt,stopState:"requesting",stopToken:token});changedAttempts();
    let stopState:DiscoveryStopState="unknown";
    try{
      const result=await desktop.requestSelectedDiscoveryRunStopNative({study_id:id,plan_review_digest:planReviewDigest});
      if(result?.study_id===id&&result.plan_review_digest===planReviewDigest&&(result.state==="stop_requested"||result.state==="not_running"))stopState=result.state;
    }catch{/* Unknown: do not retry or treat as stopped. */}
    const original=attempts.get(id);
    if(original?.stopToken===token&&original.owner===attempt.owner&&original.anchor.plan_review_digest===planReviewDigest){
      attempts.set(id,{...original,stopState});changedAttempts();
    }
  };
  const lookupDiscovery=async(id:string)=>{
    const attempt=attempts.get(id);if(!attempt||isLocked()||checkingRef.current||typeof desktop.nativeSelectedDiscoveryRunAvailable!=="function"||!desktop.nativeSelectedDiscoveryRunAvailable())return;
    checkingRef.current=id;setCheckingReceipt(id);
    try{const result=await desktop.readSelectedDiscoveryRunStatusNative(id);if(mounted.current&&checkingRef.current===id&&attempts.get(id)===attempt){if(matchingRunView(result,attempt.anchor)){attempts.set(id,{...attempt,state:result.state,resources:matchedResources(result,attempt.anchor)});changedAttempts();}else{setReviewNotice("原探索发送回执无法核对，不会自动重试。");}}}
    catch{if(mounted.current&&checkingRef.current===id)setReviewNotice("原探索发送回执目前无法核对，不会自动重试。");}
    finally{if(checkingRef.current===id){checkingRef.current="";if(mounted.current)setCheckingReceipt("");}}
  };
  const [reviewNotice, setReviewNotice] = useState("");
  // One current local-only attention read. A later explicit successful
  // write invalidates the earlier response; coalesce to one trailing read
  // rather than issuing a parallel request. The mounted scope cannot follow
  // a person to another page/workspace.
  function pumpAttention(queue:AttentionReadQueue){
    if(!mounted.current||attentionReadQueue.current!==queue||queue.running)return;
    const token=queue.version,reason=queue.reason;
    queue.running=true;
    const latest=()=>mounted.current&&attentionReadQueue.current===queue&&queue.version===token;
    const fail=()=>{
      if(!latest())return;
      setError(true);setAppliedReadFailure(reason==="applied");setView(undefined);setReviewEntry(undefined);
    };
    void Promise.resolve().then(async()=>{
      if(!latest())return;
      if(reason==="applied"&&!canReadApplied.current()){fail();return;}
      try{
        const next=await desktop.readAttention();
        if(latest()){
          setView(next);
          setReviewEntry(entry => entry && next.issues.some(row => row.id === entry.id && row.status === "review" && row.review_revision === entry.revision) ? entry : undefined);
        }
      }catch{fail();}
    }).finally(()=>{
      queue.running=false;
      if(!mounted.current||attentionReadQueue.current!==queue)return;
      if(queue.version!==token)pumpAttention(queue);
      else setBusy(false);
    });
  }
  function requestAttention(reason:"manual"|"applied"){
    if(!mounted.current)return;
    const queue=attentionReadQueue.current;
    queue.version++;queue.reason=reason;
    setReminderLocator(undefined);clearTodoDraftProposal();setBusy(true);setError(false);setAppliedReadFailure(false);setView(undefined);
    pumpAttention(queue);
  }
  // Called only after the child has verified the exact applied local
  // receipt. It is not the global refresh and cannot execute anything.
  const onLocalApplied=(source?:"wait")=>{
    if(!mounted.current)return;
    // A Start-created terminal receipt may arrive while React has not yet
    // published the owner release. Preserve just this in-place success
    // ticket; only the real owner=false render can consume it, never Stop
    // or cold read. Leaving this Today discards the ticket.
    if(source==="wait"&&waitOwnerActive.current){pendingConfirmedWaitRead.current=true;return;}
    requestAttention("applied");
  };
  useEffect(() => {
    if(!props.todoReminderWaitActive&&pendingConfirmedWaitRead.current&&mounted.current){
      pendingConfirmedWaitRead.current=false;requestAttention("applied");
    }
  },[props.todoReminderWaitActive]);
  useEffect(() => {requestAttention("manual");}, [version]);

  const { decisions, issues } = workspaceRows(props);
  const nativeReview = typeof desktop.nativeSignalReviewAvailable === "function" && desktop.nativeSignalReviewAvailable();
  const nativeDiscovery = typeof desktop.nativeDiscoveryReviewAvailable === "function" && desktop.nativeDiscoveryReviewAvailable();
  const nativeWatchHistory = desktop.nativeSignalWatchHistoryAvailable?.() === true;
  const nativeBackgroundSignal = desktop.nativeSignalBackgroundWatchAvailable?.() === true;
  const nativePersonalTodos = desktop.nativePersonalTodosAvailable?.() === true;
  const nativeTodoLocator=nativePersonalTodos&&desktop.nativePersonalTodoReminderAvailable?.()===true;
  const nativeCreatedReminderLocator=nativeTodoLocator&&desktop.nativePersonalTodoReminderAckAvailable?.()===true;
  const locatorBlocked=busy||refreshing||savingReview||todoLocatorBusy;
  if(reminderLocator&&(!nativeTodoLocator||locatorBlocked||reminderLocator.reminderId!==undefined&&!nativeCreatedReminderLocator))setReminderLocator(undefined);
  const locatorVersion=attentionReadQueue.current.version;
  function locatorRow(row:AttentionItem,id:string,reminderId?:string):Row{
    const actionText=reminderId===undefined?"定位原提醒授权":"定位原提醒授权（待已阅核对）";
    return {...row,actionLabel:actionText+"："+(reminderId??id),actionText,disabled:locatorBlocked,open:()=>{
      if(!mounted.current||isLocked()||todoLocatorBusyRef.current||busy||refreshing||attentionReadQueue.current.running||attentionReadQueue.current.version!==locatorVersion||
        desktop.nativePersonalTodosAvailable?.()!==true||desktop.nativePersonalTodoReminderAvailable?.()!==true||reminderId!==undefined&&desktop.nativePersonalTodoReminderAckAvailable?.()!==true)return;
      setReminderLocator({id,serial:++locatorSerial.current,...(reminderId===undefined?{}:{reminderId})});
    }};
  }
  function reminderLocatorRow(row:AttentionItem,status:"due"|"check_host"):Row{
    const id=nativeReminderID(row.id);
    return nativeTodoLocator&&row.status===status&&id?locatorRow(row,id):row;
  }
  function agendaLocatorRow(row:AttentionItem):Row{
    const pair=createdReminderPair(row);
    return nativeCreatedReminderLocator&&pair?locatorRow(row,pair.mandate_id,pair.reminder_id):row;
  }
  const nativePersonalChat = desktop.nativePersonalChatAvailable?.() === true;
  const nativePersonalChatContinuation = desktop.nativePersonalChatContinuationAvailable?.() === true;
  const todoDraftAvailable=nativePersonalTodos&&nativePersonalChat;
  const draftBlocked=!todoDraftAvailable||busy||refreshing||savingReview||todoLocatorBusy||props.firstChatActive===true||props.continuationChatActive===true;
  const draftBlockedRef=useRef(draftBlocked);
  if(draftBlockedRef.current!==draftBlocked){draftBlockedRef.current=draftBlocked;clearTodoDraftProposal();}
  if(draftBlocked&&todoDraftProposalRef.current)clearTodoDraftProposal();
  const todoDraftOwner=todoDraftEpoch.current;
  function todoDraftCurrent(){
    return mounted.current&&todoDraftEpoch.current===todoDraftOwner&&todoDraftContextRef.current===todoDraftContext&&
      !draftBlockedRef.current&&!isLocked()&&!todoLocatorBusyRef.current&&!attentionReadQueue.current.running&&
      desktop.nativePersonalTodosAvailable?.()===true&&desktop.nativePersonalChatAvailable?.()===true;
  }
  function publishDraftProposal(next:AttentionDraftProposal){
    todoDraftProposalRef.current=next;setTodoDraftProposal(next);
    // 仅定位已有目标面板，不改变问题、标题、角色或截止时间，不触发任何 RPC。
    const chat=next.destination==="chat";
    (chat?todoDraftChat:todoDraftTodo).current?.querySelector<HTMLElement>(chat?'section[aria-label="本机个人对话"]':'section[aria-label="本机手工待办"]')?.scrollIntoView?.({block:"start"});
    return true;
  }
  function offerTodoChatDraft(question:string){
    if(!todoDraftCurrent()||typeof question!=="string"||!question.trim()||new TextEncoder().encode(question).length>8192||
      /[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u.test(question))return false;
    return publishDraftProposal({destination:"chat",proposal:{serial:++todoDraftSerial.current,question}});
  }
  function offerChatTodoDraft(title:string){
    if(!todoDraftCurrent()||!line(title,1024))return false;
    return publishDraftProposal({destination:"todo",proposal:{serial:++todoDraftSerial.current,title}});
  }
  function consumeDraftProposal(destination:AttentionDraftProposal["destination"],serial:number){
    const pending=todoDraftProposalRef.current;
    if(!todoDraftCurrent()||pending?.destination!==destination||pending.proposal.serial!==serial)return false;
    todoDraftProposalRef.current=undefined;setTodoDraftProposal(undefined);return true;
  }
  function consumeTodoDraft(serial:number){return consumeDraftProposal("chat",serial);}
  function consumeChatTodoDraft(serial:number){return consumeDraftProposal("todo",serial);}
  function invalidateChatTodoDraft(){
    // 对话结果改变只撤去从原回答提出的待办，不能悄悄丢弃另一方向的未采用问题草稿。
    if(mounted.current&&todoDraftEpoch.current===todoDraftOwner&&todoDraftContextRef.current===todoDraftContext&&
      todoDraftProposalRef.current?.destination==="todo")clearTodoDraftProposal();
  }
  const openReport = (id?: string) => {
    if (isLocked() || !nativeDiscovery) return;
    setReviewEntry(undefined); setReviewNotice("");
    setReportEntry(previous => ({id, serial: (previous?.serial ?? 0) + 1}));
  };
  const opportunityRows: Row[] = (view?.opportunities ?? []).map(row => nativeDiscovery && /^study_[0-9a-f]{64}$/.test(row.id) && (row.status === "test" || row.status === "hold")
    ? {...row, disabled: savingReview, actionLabel: "查看探索报告：" + row.title, open: () => openReport(row.id)} : row);
  const personalIssues: Row[] = (view?.issues ?? []).map(row => {
    const local=reminderLocatorRow(row,"check_host");if(local.open)return local;
    const revision = row.review_revision;
    if (!nativeReview || row.status !== "review" || !/^mandate_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/.test(row.id) || revision === undefined || !Number.isSafeInteger(revision) || revision <= 0) return row;
    return {...row, actionLabel: "核对公开信号：" + row.title, disabled: savingReview, open: () => {
      if (isLocked()) return;
      setReviewNotice(""); setReportEntry(undefined); setReviewEntry({id: row.id, revision, title: row.title});
    }};
  });
  const secondary = personalIssues.filter(isLaterIssue);
  const primary = [...issues, ...personalIssues.filter(row => !isLaterIssue(row))];
  const refreshed = view && new Date(view.at);
  const refresh = () => {
    if (isLocked()) return;
    clearTodoDraftProposal();setReviewEntry(undefined); setReportEntry(undefined); setReviewNotice("");
    setVersion((current) => current + 1);
    setRefreshing(true);
    void props.onRefresh().then(() => setWorkspaceError(false)).catch(() => setWorkspaceError(true)).finally(() => setRefreshing(false));
  };
  const incomplete = workspaceError || props.workflowError;
  return (
    <section className="wb-content-page ah-page" aria-label="今日关注">
      <div className="ah-wrap">
        <header className="ah-header">
          <div>
            <div className="ah-date">{(refreshed || new Date()).toLocaleDateString("zh-CN", {month: "long", day: "numeric", weekday: "long"})}</div>
            <h1>今日关注</h1>
          </div>
          <button type="button" onClick={refresh} disabled={busy || refreshing || savingReview}>
            <svg aria-hidden="true" viewBox="0 0 20 20" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round"><path d="M17 4v5h-5M3 16v-5h5M16.6 8A7 7 0 0 0 4 6m-.6 6A7 7 0 0 0 16 14"/></svg>
            {busy || refreshing ? "核对中" : "刷新"}
          </button>
        </header>
        {error && <p role="alert">{appliedReadFailure?"本机操作已确认，但今日关注尚未核对。请手动刷新。":"个人清单读取失败。请核对本机资料后刷新。"}</p>}
        {reviewNotice && <p role="status" className="ah-review-notice">{reviewNotice}</p>}
        {incomplete && <p role="alert">工作区记录未能全部更新。请在操作前核对原始状态。</p>}
        <div className="ah-grid">
          <div>
            {props.todoReminderWaitActive && <p role="status">原待办前台等候仍在运行或核对；请在原提醒授权区请求停止或只读核对原等候编号。终态前不能切换页面或工作区。</p>}
            {props.personalChatActive && !props.todoReminderWaitActive && <p role="status">原个人对话调用仍在核对；若在保存本机自述，请等待回执；若为模型运行，可请求停止或按原对话编号核对。原操作完成前不能切换页面或工作区。</p>}
            {(nativePersonalChat || props.firstChatActive) && <fieldset ref={todoDraftChat} disabled={calendarBusy||props.todoReminderWaitActive===true || props.continuationChatActive===true && !props.firstChatActive} style={{display:"contents"}}>
              <NativePersonalChatPanel onActiveChange={props.onPersonalChatActiveChange??(()=>{})}
                todoDraftProposal={!draftBlocked&&todoDraftProposal?.destination==="chat"?todoDraftProposal.proposal:undefined}
                onTodoDraftConsumed={consumeTodoDraft} draftBlocked={draftBlocked}
                onOfferChatTodoDraft={todoDraftAvailable?offerChatTodoDraft:undefined} onChatTodoDraftInvalidated={invalidateChatTodoDraft}/>
            </fieldset>}
            {(nativePersonalChatContinuation || props.continuationChatActive) && <fieldset disabled={calendarBusy||props.todoReminderWaitActive===true || props.firstChatActive===true && !props.continuationChatActive} style={{display:"contents"}}>
              <NativePersonalChatContinuePanel onActiveChange={props.onPersonalChatContinuationActiveChange??(()=>{})} memoryAttempts={props.personalChatMemoryAttempts}/>
            </fieldset>}
            <fieldset disabled={calendarBusy||props.todoReminderWaitActive===true} style={{display:"contents"}}>
            <Section title="等你决定" rows={decisions} empty={!props.workspace ? "选择项目后可在这里查看审批。" : incomplete ? "审批状态待核对。" : "当前工作区暂无待审批事项。"} />
            <Section key={`issues-${version}`} title="需要核对" tone="alert" rows={primary} secondary={secondary}
              empty={error || incomplete ? "部分记录不可用。" : busy ? "正在核对…" : secondary.length ? "当前没有优先核对项，仍有已记录选择可展开核对。" : "已读取的记录中没有待处理异常。"} />
            {reviewEntry && <SignalReviewPanel key={`${reviewEntry.id}:${reviewEntry.revision}`} {...reviewEntry}
              workspaceContext={JSON.stringify([props.workspace, props.workspaceReady === true])} onSaving={value=>setPersonalSaving(reviewOwner,value)}
              onBegin={(id,anchor)=>beginDiscovery(reviewOwner,id,anchor)} onResult={receipt=>recordDiscovery(reviewOwner,receipt)} onEnd={id=>endDiscovery(reviewOwner,id)}
              onStop={stopDiscovery} getStopState={id=>attempts.get(id)?.stopState} onClose={() => setReviewEntry(undefined)} onSaved={(version, keepOpen) => {
                if (!keepOpen) setReviewEntry(undefined);
                setReviewNotice(`已保存事件选择（版本 ${version}）。未确认变化，也未执行任务。`); setVersion(current => current + 1);
              }} onFollowupSaved={receipt => {
                setReviewNotice(receipt.state === "created" ? "本地跟进写入回执已确认。未执行任务。" : "本地跟进结果仍需核对，不会自动重派。");
                setVersion(current => current + 1);
              }} />}
            {view && <Section title="值得探索" tone="opportunity" rows={opportunityRows}
              empty="暂无待选方案。完成探索审查后，可在这里核对实验和证据缺口。" />}
            {attempts.size>0&&<section className="ah-section" aria-label="原探索发送回执">
              <h2>原探索发送回执</h2>
              {Array.from(attempts.values()).map(a=><div className="ah-signal-confirm" key={a.anchor.study_id}>
                <p><code>{a.anchor.study_id}</code></p><p>{runStatusText[a.state]}</p>
                {typeof desktop.nativeSelectedDiscoveryRunAvailable==="function"&&desktop.nativeSelectedDiscoveryRunAvailable()&&<DiscoveryStopControl studyID={a.anchor.study_id} planReviewDigest={a.anchor.plan_review_digest} pending={a.pending} stopState={a.stopState} onStop={stopDiscovery}/>}
                <DiscoveryNativeResources resources={a.resources}/>
                {typeof desktop.nativeSelectedDiscoveryRunAvailable==="function"&&desktop.nativeSelectedDiscoveryRunAvailable()&&<button type="button" disabled={savingReview||!!checkingReceipt} onClick={()=>void lookupDiscovery(a.anchor.study_id)}>查询原发送回执</button>}
                {nativeDiscovery&&<button type="button" disabled={savingReview} onClick={()=>openReport(a.anchor.study_id)}>查看原报告</button>}
                <p className="ah-empty">历史报告本身不证明本次发送成功，不会自动采用或执行任务。</p>
              </div>)}
            </section>}
            {nativeDiscovery && <button className="ah-report-entry" type="button" onClick={() => openReport()} disabled={savingReview}>按编号查看历史报告</button>}
            {nativeDiscovery && props.workspaceReady===true && desktop.nativeDiscoveryAdoptionHistoryAvailable?.()===true &&
              <DiscoveryAdoptionHistoryPanel workspace={props.workspace} disabled={savingReview} onOpenReport={id=>openReport(id)}/>}
            {nativeDiscovery && reportEntry && <DiscoveryReportPanel key={`report-${reportEntry.serial}`} initialID={reportEntry.id}
              workspace={props.workspace} workspaceReady={props.workspaceReady === true}
              onClose={() => setReportEntry(undefined)} onSaving={value=>setPersonalSaving(reportOwner,value)} onChanged={report => {
                setReviewNotice(`已核对探索报告当前状态（选择修订 ${report.choice_revision}）。未执行任务。`); setVersion(current => current + 1);
              }} onAdoptionChanged={receipt => {
                const state = receipt.state;
                setReviewNotice(state === "created" ? "已核对人工试验立项记录，任务未自动启动。" : state === "pending" ? "立项回执待核对，不会自动重派。" : "已核对原报告立项状态，未自动启动或重试任务。");
                setVersion(current => current + 1);
                if (state === "created") void props.onRefresh().then(() => setWorkspaceError(false)).catch(() => setWorkspaceError(true));
              }} onOutcomeChanged={outcome => {
                if (outcome.saved_record_id) {
                  setReviewNotice("已记录本次人工复盘（用户自述，未经独立核验）；未改变任务状态或验收，也未执行任务。");
                  setVersion(current => current + 1);
                } else {
                  setReviewNotice("已核对原实验复盘状态；用户自述不代表独立验收，未自动执行任务。");
                }
              }} />}
            </fieldset>
          </div>
          <div>
            {view && <Section title="今天的安排" rows={view.agenda.map(agendaLocatorRow)} empty="本机暂无已录入的今日事项。" />}
            {(calendarBusy||typeof desktop.nativePersonalCalendarAvailable==="function"&&desktop.nativePersonalCalendarAvailable())&&<NativeCalendarPanel calendarAttempts={props.calendarAttempts} disabled={props.todoReminderWaitActive===true||props.personalChatActive===true||personalSaving||hasInFlight()} onBusyChange={onCalendarBusyChange} onApplied={onLocalApplied}/>}
            {(nativePersonalTodos||props.todoReminderWaitActive) && <fieldset ref={todoDraftTodo} disabled={!props.todoReminderWaitActive&&(props.personalChatActive===true||personalSaving||hasInFlight()||calendarBusy)} style={{display:"contents"}}>
              <NativeTodoPanel onTodoReminderWaitActiveChange={props.onTodoReminderWaitActiveChange} ackAttempts={props.todoReminderAckAttempts} todoAttempts={props.todoAttempts} onApplied={onLocalApplied}
                reminderLocator={nativeTodoLocator&&!busy&&!refreshing&&!savingReview?reminderLocator:undefined} onReminderLocatorConsumed={consumeReminderLocator} onReminderLocatorBusyChange={onTodoLocatorBusyChange}
                onOfferTodoChatDraft={todoDraftAvailable?offerTodoChatDraft:undefined} draftBlocked={draftBlocked}
                chatTodoDraftProposal={!draftBlocked&&todoDraftProposal?.destination==="todo"?todoDraftProposal.proposal:undefined}
                onChatTodoDraftConsumed={consumeChatTodoDraft}/>
            </fieldset>}
            {nativeWatchHistory && <fieldset disabled={calendarBusy||props.todoReminderWaitActive===true} style={{display:"contents"}}><SignalWatchHistoryPanel /></fieldset>}
            {nativeBackgroundSignal&&<NativeSignalBackgroundWatchPanel disabled={busy||refreshing||calendarBusy||todoLocatorBusy||hasInFlight()||props.personalChatActive===true||props.todoReminderWaitActive===true||personalSaving&&savingRef.current!==backgroundSignalOwner}
              canStart={()=>mounted.current&&!isLocked()&&!todoLocatorBusyRef.current&&!attentionReadQueue.current.running&&!busy&&!refreshing}
              onBusyChange={value=>{setPersonalSaving(backgroundSignalOwner,value);}}/>}
            {view && <>
              <Section title="长期委托" rows={view.mandates.map(row=>reminderLocatorRow(row,"due"))}
                empty={view.issues.some(row => row.id.startsWith("mandate_")) ? "当前委托均在「需要核对」中显示。" : "尚无委托。创建后可在这里查看检查次数和下次时间。"} />
              <aside className="ah-meta">
                <strong>个人资料 · 本机</strong>
                {props.onOpenPersonalRecords&&<button type="button" className="ah-report-entry" disabled={savingReview} onClick={()=>{if(!isLocked())props.onOpenPersonalRecords?.();}}>管理个人资料</button>}
                <span>{refreshed?.toLocaleTimeString("zh-CN", {hour: "2-digit", minute: "2-digit"})} 核对</span>
                {view.gaps.length > 0 && <p>{view.gaps.join(" · ")}</p>}
              </aside>
            </>}
          </div>
        </div>
      </div>
    </section>
  );
}
