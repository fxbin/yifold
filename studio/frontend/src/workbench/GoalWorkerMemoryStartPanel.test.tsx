import {act,fireEvent,render,screen,waitFor,within} from "@testing-library/react";
import {beforeEach,describe,expect,it,vi} from "vitest";
import {desktop} from "../desktop/client";
import type {GoalHandoffInspection,GoalWorkerMemoryStartReview,NativeGoalWorkerMemoryStartAck} from "../desktop/types";
import GoalWorkerMemoryStartPanel from "./GoalWorkerMemoryStartPanel";
import GoalHandoffPanel from "./GoalHandoffPanel";
import TaskCenter from "./TaskCenter";
import {preparedGoalMemoryTarget} from "./ordinaryGoalTaskTarget";
import {claimGoalFirstStartAttempt,findGoalFirstStartAttempt,goalFirstStartAttemptLimit,type GoalFirstStartAttempts} from "./goalFirstStartAttempts";

vi.mock("../desktop/client",()=>({desktop:{
  nativeGoalWorkerMemoryStartAvailable:vi.fn(()=>true),goalWorkerMemoryStartAvailable:vi.fn(async()=>true),
  previewGoalWorkerMemoryStartNative:vi.fn(),confirmGoalWorkerMemoryStartNative:vi.fn(),
  nativeGoalDraftAvailable:vi.fn(()=>false),nativeGoalRemainingCheckAvailable:vi.fn(()=>false),inspectGoalHandoff:vi.fn(),
  listTasks:vi.fn(),getTask:vi.fn(),startPreparedTask:vi.fn(),taskCreationAvailable:vi.fn(()=>false)
}}));
const native=vi.mocked(desktop.nativeGoalWorkerMemoryStartAvailable),available=vi.mocked(desktop.goalWorkerMemoryStartAvailable);
const preview=vi.mocked(desktop.previewGoalWorkerMemoryStartNative),confirm=vi.mocked(desktop.confirmGoalWorkerMemoryStartNative),inspect=vi.mocked(desktop.inspectGoalHandoff);
const d=(v:string)=>"sha256:"+v.repeat(64),id=(prefix:string,i:number,v:string)=>prefix+"_"+i+"_"+v.repeat(22);
const workspace="/tmp/isolated",goal=id("task",1,"g"),source=id("task",2,"a"),targetTask=id("task",3,"b"),wf="wf_reviewed_limit_"+"c".repeat(64),
  reviewRun=id("run",4,"d"),oldWF=id("wf",5,"e"),current=d("1"),origin="https://fixture.invalid",criterion="cross-check",h='{"current":1}',prev='{"previous":1}';
const q={workspace,handoff:h,predecessor_handoff:prev,criterion_id:criterion};
const file=(content:string,name="synthetic.json")=>{const f=new File([content],name,{type:"application/json"});Object.defineProperty(f,"arrayBuffer",{value:async()=>new TextEncoder().encode(content).buffer});return f;};
const view:GoalHandoffInspection={progress:{preview:{goal_task_id:goal,goal_revision:1,sequence_version:1,sequence_digest:current,status:"blocked",accepted_prefix:1,total:2,task_id:targetTask,criterion_id:"current-standard",review_only:true},
  items:[{position:1,task_id:source,criterion_id:"old-standard",status:"accepted"},{position:2,task_id:targetTask,criterion_id:"current-standard",status:"blocked",
    blocker:{reason:"workflow_not_attached",task_state:"active",workflow_id:wf,next_review:{kind:"locate_prepared_start"}}}]},
  coverage:{goal_task_id:goal,goal_revision:1,sequence_version:1,sequence_digest:current,review_only:true,uncovered_criteria:0,uncovered_required_criteria:0,criteria:[
    {criterion_id:"old-standard",statement:"前批已验收",required:true,listed:1,verified_accepted:1,pending_in_view:0,review_required:0,blocked:0,not_evaluated:0,uncovered:false},
    {criterion_id:"current-standard",statement:"本批待处理",required:true,listed:1,verified_accepted:0,pending_in_view:1,review_required:0,blocked:1,not_evaluated:0,uncovered:false}
  ]}};
const target=preparedGoalMemoryTarget(view)!;
function result():GoalWorkerMemoryStartReview{
  const s={workspace_hash:d("2"),task_id:source,task_revision:4,criterion_id:criterion,review_run_id:reviewRun,review_sequence:5,review_event_hash:"3".repeat(64),acceptance_digest:d("4"),evidence_sha256:d("5")};
  const p={task_id:source,task_revision:4,workflow_id:oldWF,review_run_id:reviewRun,review_sequence:5,review_event_hash:"3".repeat(64),acceptance_digest:d("4"),evidence_sha256:d("5")};
  return {review_digest:d("6"),review_only:true,workspace_hash:d("2"),
    reference:{digest:d("7"),lineage:{previous_sequence_digest:d("8"),current_sequence_digest:current,accepted_prefix:1,predecessor:p},source:s,
      candidate_id:"mem_"+"9".repeat(64),expires_at:new Date(Date.now()+86400000).toISOString().slice(0,19)+"Z",
      source_reference_digest:d("a"),criterion_id:criterion,statement_sha256:d("b"),target_task_id:targetTask,target_prepared_revision:2,target_workflow_id:wf,
      target_plan:{task_revision:1,definition_revision:1,digest:d("c")},target_definition_sha256:d("d"),target_acceptance_digest:d("e"),target_config_fingerprint:d("f")},
    material_sha256:d("0").slice(0,-1)+"1",material_bytes:1234,guidance:{criterion_id:criterion,statement:"仅此标准重新核验",check_ids:["test","review"],required:true},
    max_model_requests:8,provider_origin:origin,provider_model:"fixture-model",provider_protocol:"openai-chat-completions",provider_admission:"required",provider_admission_status:"admitted",max_input_tokens:24000,max_output_tokens:4096,max_wall_time:"5m"};
}
const owner={workspace,workspaceHash:d("2"),taskId:targetTask,workflowId:wf,preparedRevision:2,definitionRevision:1};
function confirmQuery(r=result()){return {...q,workspace_hash:r.workspace_hash,task_id:targetTask,prepared_revision:2,workflow_id:wf,definition_revision:1,sequence_digest:current,reference_digest:r.reference.digest,material_sha256:r.material_sha256,review_digest:r.review_digest,allow_memory_send:true as const,allow_model_send:true as const};}
function receipt():NativeGoalWorkerMemoryStartAck {const c=confirmQuery();return {status:"returned",workspace_hash:c.workspace_hash,task_id:c.task_id,prepared_revision:c.prepared_revision,workflow_id:c.workflow_id,definition_revision:c.definition_revision,
  sequence_digest:c.sequence_digest,reference_digest:c.reference_digest,material_sha256:c.material_sha256,review_digest:c.review_digest,error_code:"waiting_approval"};}
function props(attempts:GoalFirstStartAttempts=new Map()){return {workspace,handoff:h,target,attempts,onAttemptsChanged:vi.fn(),onOpenOriginalTask:vi.fn()};}
const button="核对所选历史标准与原首启（只读）",start="确认带历史标准首次启动",region="本次历史参考与模型发送预览";
const tickPrevious=()=>fireEvent.change(screen.getByLabelText("上一批已验收交接文件"),{target:{files:[file(prev)]}});
const tickCriterion=(value=criterion)=>fireEvent.change(screen.getByLabelText("本次选择的历史标准编号"),{target:{value}});
const readPreview=async()=>{await screen.findByRole("button",{name:button});tickPrevious();tickCriterion();await act(async()=>fireEvent.click(screen.getByRole("button",{name:button})));};
const authorize=()=>{fireEvent.click(screen.getByRole("checkbox",{name:"允许本次携带上面这一条历史标准"}));fireEvent.click(screen.getByRole("checkbox",{name:"允许按上面模型配置和预算首次启动原任务"}));};
const send=async()=>act(async()=>fireEvent.click(screen.getByRole("button",{name:start})));
const deferred=<T,>()=>{let resolve!:(x:T)=>void;const promise=new Promise<T>(r=>{resolve=r;});return {promise,resolve};};
beforeEach(()=>{vi.resetAllMocks();native.mockReturnValue(true);available.mockResolvedValue(true);preview.mockResolvedValue(result());confirm.mockResolvedValue(receipt());inspect.mockResolvedValue(view);});
describe("原目标明确选择历史标准首次启动",()=>{
  it("不自动读取业务，不默认选标准或同意；原二文件和单标准 preview、双同意后只派一次，返回非验收",async()=>{
    const p=props();render(<GoalWorkerMemoryStartPanel {...p}/>);
    expect(await screen.findByRole("button",{name:button})).toBeDisabled();expect(screen.getByLabelText("本次选择的历史标准编号")).toHaveValue("");
    expect(preview).not.toHaveBeenCalled();expect(confirm).not.toHaveBeenCalled();
    await readPreview();expect(preview).toHaveBeenCalledTimes(1);expect(preview).toHaveBeenCalledWith(q);
    const r=await screen.findByRole("region",{name:region});expect(r).toHaveTextContent("仅此标准重新核验");expect(r).toHaveTextContent("非物理 HTTP 次数保证");expect(r).toHaveTextContent(origin);
    const check=within(r).getAllByRole("checkbox");expect(check[0]).not.toBeChecked();expect(check[1]).not.toBeChecked();expect(screen.getByRole("button",{name:start})).toBeDisabled();
    fireEvent.click(check[0]);expect(screen.getByRole("button",{name:start})).toBeDisabled();fireEvent.click(check[1]);
    await send();expect(confirm).toHaveBeenCalledTimes(1);expect(confirm).toHaveBeenCalledWith(confirmQuery());
    expect(await screen.findByText(/明确返回待人工审批/)).toBeVisible();expect(screen.getByText(/不代表任务完成或已验收/)).toBeVisible();expect(findGoalFirstStartAttempt(p.attempts,owner)?.state).toBe("returned");
    expect(screen.queryByRole("button",{name:start})).toBeNull();expect(preview).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button",{name:"查看原任务记录（不重启）"}));expect(p.onOpenOriginalTask).toHaveBeenCalledWith(targetTask);
  });
  it("错配的原target、前驱、批次/标准、期限、原proof、预算/准入、额外文字均不展示或发送",async()=>{
    render(<GoalWorkerMemoryStartPanel {...props()}/>);await screen.findByRole("button",{name:button});
    const bad=[{review_only:false},{review_digest:"bad"},{workspace_hash:d("b")},{max_model_requests:0},{max_output_tokens:-1},{max_wall_time:"0s"},{max_wall_time:"unknown"},{provider_admission_status:"not_admitted"},{provider_origin:"https://fixture.invalid/secret"},{extra:"SECRET"},
      {reference:{...result().reference,target_task_id:source}},{reference:{...result().reference,target_workflow_id:oldWF}},{reference:{...result().reference,expires_at:"2025-01-01T00:00:00Z"}},
      {reference:{...result().reference,criterion_id:"current-standard"}},{reference:{...result().reference,source:{...result().reference.source,task_id:targetTask}}},
      {reference:{...result().reference,lineage:{...result().reference.lineage,current_sequence_digest:d("a")}}},
      {reference:{...result().reference,statement_sha256:"bad"}},{guidance:{...result().guidance,criterion_id:"current-standard"}},
      {guidance:{...result().guidance,check_ids:["test","test"]}}];
    for(const patch of bad){preview.mockResolvedValueOnce({...result(),...patch} as GoalWorkerMemoryStartReview);await readPreview();expect(await screen.findByRole("alert")).toHaveTextContent("未发送模型请求");expect(screen.queryByRole("region",{name:region})).toBeNull();}
    expect(confirm).not.toHaveBeenCalled();
  });
  it("连续变更原前驱文件与手填标准清除预览/双同意，迟回 A→B→A 不恢复旧证明",async()=>{
    const p=props(),pending=deferred<GoalWorkerMemoryStartReview>();preview.mockReturnValueOnce(pending.promise);
    const ui=render(<GoalWorkerMemoryStartPanel {...p}/>);await readPreview();tickCriterion("another");tickCriterion();
    await act(async()=>pending.resolve(result()));expect(screen.queryByRole("region",{name:region})).toBeNull();
    await readPreview();authorize();
    fireEvent.change(screen.getByLabelText("上一批已验收交接文件"),{target:{files:[file('{"previous":2}')]}});expect(screen.queryByRole("region",{name:region})).toBeNull();
    await readPreview();expect(screen.getByRole("button",{name:start})).toBeDisabled();
    const slow=deferred<GoalWorkerMemoryStartReview>();preview.mockReturnValueOnce(slow.promise);await readPreview();
    ui.rerender(<GoalWorkerMemoryStartPanel {...p} handoff='{"current":2}'/>);ui.rerender(<GoalWorkerMemoryStartPanel {...p}/>);await act(async()=>slow.resolve(result()));
    expect(screen.queryByRole("region",{name:region})).toBeNull();expect(confirm).not.toHaveBeenCalled();
  });
  it("未知启动横跨卸载/重新进入仍保原身份且禁止普通或历史重复；迟回只结算原map不进入新owner",async()=>{
    const p=props(),pending=deferred<NativeGoalWorkerMemoryStartAck>();confirm.mockReturnValueOnce(pending.promise);
    const ui=render(<GoalWorkerMemoryStartPanel {...p}/>);await readPreview();authorize();await send();
    expect(findGoalFirstStartAttempt(p.attempts,owner)?.state).toBe("attempted");expect(claimGoalFirstStartAttempt(p.attempts,owner,"ordinary")).toBe(false);
    ui.unmount();const next=render(<GoalWorkerMemoryStartPanel {...p}/>);await screen.findByText(/正在等待原首次启动回执/);
    await act(async()=>pending.resolve({...receipt(),task_id:source}));next.rerender(<GoalWorkerMemoryStartPanel {...p}/>);expect(await screen.findByText(/原首次启动回执尚未核实/)).toBeVisible();
    expect(findGoalFirstStartAttempt(p.attempts,owner)?.state).toBe("unconfirmed");expect(screen.queryByRole("button",{name:button})).toBeNull();
    expect(confirm).toHaveBeenCalledTimes(1);expect(claimGoalFirstStartAttempt(p.attempts,owner,"ordinary")).toBe(false);
  });
  it("普通首启先提交或有界ledger已满时不提供新preview/confirm；未明确确认的普通预览不消费",async()=>{
    const p=props();const ui=render(<GoalWorkerMemoryStartPanel {...p}/>);await readPreview();expect(p.attempts.size).toBe(0);authorize();
    expect(claimGoalFirstStartAttempt(p.attempts,owner,"ordinary")).toBe(true);ui.rerender(<GoalWorkerMemoryStartPanel {...p}/>);expect(screen.queryByRole("button",{name:start})).toBeNull();expect(confirm).not.toHaveBeenCalled();
    const full=props();for(let i=0;i<goalFirstStartAttemptLimit;i++)full.attempts.set(String(i),{...owner,workflowId:String(i),state:"unconfirmed",kind:"memory"});
    render(<GoalWorkerMemoryStartPanel {...full} handoff='{"current":3}'/>);expect(await screen.findByText(/首次启动记录上限已达/)).toBeVisible();
  });
  it("无原生能力或平台拒绝时不显示入口，无业务调用；同文件不提交",async()=>{
    native.mockReturnValue(false);const p=props(),ui=render(<GoalWorkerMemoryStartPanel {...p}/>);expect(available).not.toHaveBeenCalled();
    available.mockResolvedValue(false);native.mockReturnValue(true);ui.rerender(<GoalWorkerMemoryStartPanel {...p}/>);await waitFor(()=>expect(available).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole("button",{name:button})).toBeNull();expect(preview).not.toHaveBeenCalled();
    available.mockResolvedValue(true);ui.rerender(<GoalWorkerMemoryStartPanel {...p} handoff='{"current":2}'/>);await screen.findByRole("button",{name:button});
    fireEvent.change(screen.getByLabelText("上一批已验收交接文件"),{target:{files:[file('{"current":2}')]}});tickCriterion();await act(async()=>fireEvent.click(screen.getByRole("button",{name:button})));
    expect(await screen.findByRole("alert")).toBeVisible();expect(preview).not.toHaveBeenCalled();expect(confirm).not.toHaveBeenCalled();
  });
  it("真实GoalHandoff只在用户明确读取当前预备交接后挂此单一面板，换当前文件、错阻塞、无前缀不提供入口",async()=>{
    const p=props();render(<GoalHandoffPanel workspace={workspace} firstStartAttempts={p.attempts} onFirstStartAttemptsChanged={p.onAttemptsChanged}/>);
    fireEvent.click(screen.getByText("目标任务与验收标准",{exact:true}));
    fireEvent.change(screen.getByLabelText("目标交接文件"),{target:{files:[file(h)]}});expect(preview).not.toHaveBeenCalled();
    await act(async()=>fireEvent.click(screen.getByRole("button",{name:"读取进度"})));await screen.findByRole("button",{name:button});
    expect(inspect).toHaveBeenCalledWith({workspace,handoff:h});expect(preview).not.toHaveBeenCalled();await readPreview();expect(preview).toHaveBeenCalledWith(q);
    fireEvent.change(screen.getByLabelText("目标交接文件"),{target:{files:[file('{"current":5}')]}});expect(screen.queryByRole("region",{name:region})).toBeNull();
    const wrong=structuredClone(view);wrong.progress.items[1].blocker!.next_review={kind:"inspect_pending_reconcile",step_id:"worker",run_id:reviewRun};inspect.mockResolvedValueOnce(wrong);
    await act(async()=>fireEvent.click(screen.getByRole("button",{name:"读取进度"})));expect(screen.queryByRole("button",{name:button})).toBeNull();
    expect(preparedGoalMemoryTarget({...view,progress:{...view.progress,preview:{...view.progress.preview,accepted_prefix:0}}})).toBeUndefined();
    expect(confirm).not.toHaveBeenCalled();
  });
  it("原当前文件含UTF-8 BOM时保留原只读核验结果，不允许首启预览或隐式去BOM后发送",async()=>{
    const p=props();render(<GoalHandoffPanel workspace={workspace} firstStartAttempts={p.attempts} onFirstStartAttemptsChanged={p.onAttemptsChanged}/>);
    fireEvent.click(screen.getByText("目标任务与验收标准",{exact:true}));
    fireEvent.change(screen.getByLabelText("目标交接文件"),{target:{files:[file("\uFEFF"+h)]}});
    await act(async()=>fireEvent.click(screen.getByRole("button",{name:"读取进度"})));
    expect(inspect).toHaveBeenCalledWith({workspace,handoff:h});
    expect(await screen.findByRole("region",{name:"目标核验结果"})).toBeVisible();
    expect(screen.getByText(/文件包含 UTF-8 BOM/)).toBeVisible();expect(screen.queryByRole("button",{name:button})).toBeNull();
    expect(preview).not.toHaveBeenCalled();expect(confirm).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText("目标交接文件"),{target:{files:[file(h)]}});
    await act(async()=>fireEvent.click(screen.getByRole("button",{name:"读取进度"})));expect(await screen.findByRole("button",{name:button})).toBeVisible();
    expect(preview).not.toHaveBeenCalled();
  });
  it("真实TaskCenter两个首启入口共用原owner；普通在途先消费，已有历史预览不能提交，跨TaskCenter重新进入仍阻止",async()=>{
    const attempts:GoalFirstStartAttempts=new Map();
    const row={id:targetTask,goal:"单一已准备任务",revision:2,state:"active" as const,source_state:"known" as const,workflow_id:wf};
    const detail={...row,workspace_hash:d("2"),definition:{goal:row.goal,acceptance:["原标准"]},assignments:[],
      workflow_binding:{workflow_id:wf,attached:false,reviewed_plan_digest:d("c"),definition_revision:1}};
    vi.mocked(desktop.listTasks).mockResolvedValue({tasks:[row]});vi.mocked(desktop.getTask).mockResolvedValue(detail);
    vi.mocked(desktop.startPreparedTask).mockReturnValue(new Promise(()=>{}));
    const p={workspace,runs:[],instances:[],historyError:"",approvalsInFlight:[],onControlWorkflow:vi.fn(async()=>{}),onOpenRun:vi.fn(),onOpenEvidence:vi.fn(),firstStartAttempts:attempts};
    const ui=render(<TaskCenter {...p}/>);
    await screen.findByRole("button",{name:"启动已准备计划…"});
    fireEvent.click(screen.getByText("目标任务与验收标准",{exact:true}));
    fireEvent.change(screen.getByLabelText("目标交接文件"),{target:{files:[file(h)]}});
    await act(async()=>fireEvent.click(screen.getByRole("button",{name:"读取进度"})));await readPreview();authorize();
    expect(screen.getByRole("button",{name:start})).toBeEnabled();
    fireEvent.click(screen.getByRole("button",{name:"启动已准备计划…"}));
    await act(async()=>fireEvent.click(screen.getByRole("button",{name:"确认首次启动"})));
    expect(desktop.startPreparedTask).toHaveBeenCalledTimes(1);expect(findGoalFirstStartAttempt(attempts,owner)?.kind).toBe("ordinary");
    expect(screen.queryByRole("button",{name:start})).toBeNull();expect(confirm).not.toHaveBeenCalled();
    ui.unmount();render(<TaskCenter {...p}/>);await screen.findByText(/本应用会话中原工作流已有首次启动记录/);
    expect(screen.queryByRole("button",{name:"启动已准备计划…"})).toBeNull();
    fireEvent.click(screen.getByText("目标任务与验收标准",{exact:true}));
    fireEvent.change(screen.getByLabelText("目标交接文件"),{target:{files:[file(h)]}});
    await act(async()=>fireEvent.click(screen.getByRole("button",{name:"读取进度"})));await screen.findByText(/正在等待原首次启动回执/);
    expect(screen.queryByRole("button",{name:button})).toBeNull();expect(desktop.startPreparedTask).toHaveBeenCalledTimes(1);expect(confirm).not.toHaveBeenCalled();
  });
});
