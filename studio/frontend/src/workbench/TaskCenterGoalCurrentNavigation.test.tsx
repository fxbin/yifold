/**
 * [INPUT]: 独立合成交接、目录、Task详情与实时工作流回执；真实 TaskCenter。
 * [OUTPUT]: 当前子任务显式只读定位，拒绝跨来源、陈旧和迟到对象。
 * [POS]: 仅 mock desktop 运输，无真实任务、模型或外部服务。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { GoalHandoffInspection, RunHistoryView, TaskDetail, TaskListItem, WorkflowInstanceView } from "../desktop/types";

const bridge = vi.hoisted(() => ({
  listTasks: vi.fn(), getTask: vi.fn(), inspectGoalHandoff: vi.fn(),
  controlTask: vi.fn(), startPreparedTask: vi.fn(), startRun: vi.fn(), resumeRun: vi.fn(),
  previewTaskPlan: vi.fn(), taskTimeline: vi.fn(), taskContext: vi.fn(), readPreparedTaskBinding: vi.fn(),
  inspectRun: vi.fn(), resolveReconcile: vi.fn(), controlWorkflow: vi.fn(),
  nativeGoalDraftAvailable: vi.fn(() => false), taskCreationAvailable: vi.fn(() => false),
}));
vi.mock("../desktop/client", () => ({ desktop: bridge }));
import TaskCenter from "./TaskCenter";

const W = "/synthetic/workspace", W2 = "/synthetic/workspace-other";
const hash = "sha256:" + "a".repeat(64), hash2 = "sha256:" + "b".repeat(64), digest = "sha256:" + "c".repeat(64);
const G = "task_100_"+"g".repeat(22), A = "task_101_"+"a".repeat(22), B = "task_102_"+"b".repeat(22);
const WF = "wf_103_"+"w".repeat(22), BADWF = "wf_104_"+"x".repeat(22);
const REVIEW = "run_105_"+"r".repeat(22), WRONGRUN = "run_106_"+"z".repeat(22);
const WORKER = "run_107_"+"k".repeat(22), PROGRAM = "run_108_"+"p".repeat(22);
const titleA = "首项已人工验收 A", titleB = "原当前子任务 B", wrongTitle = "错误回执正文";
const due = "2026-12-27T01:00:00Z", criterion = "criterion";
const artifact = {sha256:hash,bytes:32,media_type:"application/json",truncated_preview:""};
const acceptanceDigest="sha256:"+"d".repeat(64);
type Mode = "review_required" | "inspect_workflow_acceptance" | "inspect_task_acceptance" | "inspect_pending_reconcile";

function inspection(mode: Mode = "review_required"): GoalHandoffInspection {
  const status = mode === "review_required" ? "review_required" : "blocked";
  const scope = {goal_task_id:G,goal_revision:1,sequence_version:1,sequence_digest:digest,review_only:true};
  const current = {
    position:2,task_id:B,criterion_id:criterion,status,
    ...(mode !== "review_required" ? { blocker:{ reason:"workflow_requires_follow_up",task_state:"active",workflow_id:WF,
      next_review:{kind:mode,
        step_id:mode === "inspect_workflow_acceptance" ? "accept" : mode === "inspect_pending_reconcile" ? "program" : "review",
        ...(mode === "inspect_task_acceptance" ? {run_id:REVIEW} : mode === "inspect_pending_reconcile" ? {run_id:PROGRAM} : {})
      } }} : {}),
  };
  return {
    progress:{preview:{...scope,accepted_prefix:1,total:2,status,task_id:B,criterion_id:criterion},
      items:[{position:1,task_id:A,criterion_id:criterion,status:"accepted"},current]},
    coverage:{...scope,uncovered_criteria:0,uncovered_required_criteria:0,
      criteria:[{criterion_id:criterion,statement:"合成冻结标准",required:true,listed:2,verified_accepted:1,
        pending_in_view:1,review_required:status === "review_required" ? 1 : 0,blocked:status === "blocked" ? 1 : 0,not_evaluated:0,uncovered:false}]},
  } as GoalHandoffInspection;
}

const rowA: TaskListItem = {id:A,goal:titleA,state:"completed",revision:4,source_state:"known"};
const rowB = (mode:Mode="review_required", overrides:Partial<TaskListItem>={}):TaskListItem => ({
  id:B,goal:titleB,state:"active",revision:3,source_state:"known",...(mode!=="review_required"?{workflow_id:WF}:{}),...overrides,
});
const detailA: TaskDetail = {id:A,workspace_hash:hash,schema_version:1,revision:4,state:"completed",
  definition:{goal:titleA,acceptance:["已验收首项"]},assignments:[],completion:{run_id:WORKER}};
const basicB = (overrides:Partial<TaskDetail> = {}): TaskDetail => ({
  id:B,workspace_hash:hash,schema_version:1,revision:3,state:"active",definition:{goal:titleB,acceptance:["当前原冻结验收标准"],acceptance_digest:acceptanceDigest},
  created_at:due,updated_at:due,progress:{remaining:["当前原冻结验收标准"]},assignments:[],...overrides,
});
function workflowB(mode:Mode, overrides:Partial<WorkflowInstanceView>={}):WorkflowInstanceView {
  const gate=mode==="inspect_workflow_acceptance", reconcile=mode==="inspect_pending_reconcile";
  const steps = [
    {id:"worker",kind:"execute",state:"succeeded",run_id:WORKER,attempts:[{number:1,run_id:WORKER,started_seq:2,state:"succeeded"}]},
    {id:"program",kind:"verify",state:reconcile?"uncertain":"succeeded",run_id:PROGRAM,run_phase:reconcile?"waiting_reconcile":"completed",
      attempts:[{number:1,run_id:PROGRAM,started_seq:5,state:reconcile?"uncertain":"succeeded"}]},
    {id:"review",kind:"review",state:reconcile?"pending":"succeeded",...(!reconcile?{run_id:REVIEW,attempts:[{number:1,run_id:REVIEW,started_seq:8,state:"succeeded"}]}:{})},
  ];
  return {workflow_id:WF,workspace_hash:hash,task_id:B,task_state:"active",phase:gate?"waiting_human":reconcile?"waiting_reconcile":"completed",
    sequence:12,authorization_source:"user:task-workflow",created_at:due,finished:!gate&&!reconcile,...(!gate&&!reconcile?{finish_state:"completed"}:{}),resume_index:gate?3:reconcile?1:-1,
    config_fingerprint:hash,definition:{id:"task-plan-"+B,revision:1,artifact},
    steps:reconcile?steps:[...steps,{id:"accept",kind:"accept",state:gate?"pending":"succeeded",attempts:gate?[]:[{number:1,started_seq:11,state:"succeeded",decision:"approve"}]}],
    ...(reconcile?{operation_liveness:"owner_lost" as const,pending_reconcile:{run_id:PROGRAM,operation_id:"op_100_"+"o".repeat(22),tool_name:"exec_command",side_effect_class:"process"}}:{
      verification:{worker_run_id:WORKER,program_run_id:PROGRAM,review_run_id:REVIEW,evaluation:{verdict:"passed",acceptance_digest:acceptanceDigest,criteria:[{criterion_id:criterion,verdict:"passed"}]},
        coverage:{entries:[{object_id:"program",status:"completed"},{object_id:"review",status:"completed"}]},findings:{}}
    }),...overrides};
}
function detailB(mode:Mode, overrides:Partial<TaskDetail>={}):TaskDetail {
  if(mode==="review_required")return basicB(overrides);
  const wf=workflowB(mode);
  return basicB({workflow_binding:{workflow_id:WF,attached:true,definition_id:"task-plan-"+B,definition_revision:1,
    reviewed_plan_digest:digest,authorized_revision:1,rework_attempts:0,config_fingerprint:hash,definition_artifact:artifact,goal_sequence_digest:digest},
    workflow:wf,...overrides});
}

const props = (workspace=W, instances:WorkflowInstanceView[]=[], runs:RunHistoryView[]=[]) => ({
  workspace,runs,instances,historyError:"",approvalsInFlight:[],
  onControlWorkflow:vi.fn(async()=>{}),onOpenRun:vi.fn(),onOpenEvidence:vi.fn(),
});
function deferred<T>(){
  let resolve!:(value:T)=>void;
  const promise=new Promise<T>(finish=>{resolve=finish;});
  return {promise,resolve};
}
function fileOf(text:string) {
  const file=new File([text],"fixture.json",{type:"application/json"});
  Object.defineProperty(file,"arrayBuffer",{value:async()=>new TextEncoder().encode(text).buffer});
  return file;
}
async function selectFile(text='{"synthetic":1}') {
  const input=screen.getByLabelText("目标交接文件");
  const details=input.closest("details");
  if(details)details.open=true;
  fireEvent.change(input,{target:{files:[fileOf(text)]}});
}
async function inspect(mode:Mode="review_required"){
  bridge.inspectGoalHandoff.mockResolvedValueOnce(inspection(mode));
  await selectFile();
  expect(bridge.inspectGoalHandoff).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button",{name:"读取进度"}));
  await waitFor(()=>expect(screen.getByText(/连续已验收 1\/2 项/)).toBeVisible());
  expect(bridge.inspectGoalHandoff).toHaveBeenCalledWith({workspace:W,handoff:'{"synthetic":1}'});
}
function assertNoControl(p:ReturnType<typeof props>){
  for(const action of [bridge.controlTask,bridge.startPreparedTask,bridge.startRun,bridge.resumeRun,bridge.controlWorkflow,bridge.resolveReconcile,bridge.previewTaskPlan,bridge.taskTimeline,bridge.taskContext,bridge.readPreparedTaskBinding,p.onControlWorkflow,p.onOpenEvidence,p.onOpenRun]) expect(action).not.toHaveBeenCalled();
}
beforeEach(()=>{
  vi.clearAllMocks();
  bridge.listTasks.mockResolvedValue({tasks:[rowA,rowB()]});
  bridge.getTask.mockImplementation(async({task_id}:{task_id:string})=>task_id===A?detailA:basicB());
  bridge.nativeGoalDraftAvailable.mockReturnValue(false);
  bridge.taskCreationAvailable.mockReturnValue(false);
});
afterEach(cleanup);
describe("TaskCenter 已核目标的当前普通子任务定位",()=>{
  it("读取目标交接不自动打开当前 B；明确点击后冷读原 B 而非 prefix A",async()=>{
    const p=props();
    render(<TaskCenter {...p}/>);
    await screen.findByRole("heading",{name:titleA});
    await inspect();
    expect(bridge.getTask.mock.calls.map(([q])=>q.task_id)).not.toContain(B);
    assertNoControl(p);
    const refreshes=bridge.listTasks.mock.calls.length;
    const refresh = deferred<{tasks:TaskListItem[]}>();
    bridge.listTasks.mockReturnValueOnce(refresh.promise);
    fireEvent.click(await screen.findByRole("button",{name:"查看当前子任务详情"}));
    await waitFor(()=>expect(bridge.listTasks.mock.calls.length).toBeGreaterThan(refreshes));
    expect(bridge.getTask.mock.calls.map(([q])=>q.task_id)).not.toContain(B);
    expect(screen.queryByRole("heading",{name:titleA})).not.toBeInTheDocument();
    await act(async()=>{refresh.resolve({tasks:[rowA,rowB()]});await refresh.promise;});
    await screen.findByRole("heading",{name:titleB});
    expect(screen.getByText(/已定位原子任务/)).toBeVisible();
    expect(bridge.getTask).toHaveBeenCalledWith({workspace:W,task_id:B});
    expect(within(screen.getByRole("complementary",{name:"持久任务列表"})).getByRole("button",{name:new RegExp(titleB)})).toHaveAttribute("aria-current","true");
    assertNoControl(p);
  });

  async function start(mode:Mode="review_required",live?:WorkflowInstanceView,bDetail?:TaskDetail){
    const wf=mode==="review_required"?[]:[live??workflowB(mode)];
    bridge.listTasks.mockResolvedValue({tasks:[rowA,rowB(mode)]});
    bridge.getTask.mockImplementation(async({task_id}:{task_id:string})=>task_id===A?detailA:bDetail??detailB(mode));
    const p=props(W,wf);
    const ui=render(<TaskCenter {...p}/>);
    await screen.findByRole("heading",{name:titleA});
    await inspect(mode);
    expect(bridge.getTask.mock.calls.map(([q])=>q.task_id)).not.toContain(B);
    return {p,ui};
  }
  async function clickCurrent(){
    fireEvent.click(await screen.findByRole("button",{name:"查看当前子任务详情"}));
  }
  function noTargetActions(){
    expect(screen.queryByRole("heading",{name:titleB})).not.toBeInTheDocument();
    expect(screen.queryByRole("button",{name:"开始任务"})).not.toBeInTheDocument();
    expect(screen.queryByRole("button",{name:"确认任务验收"})).not.toBeInTheDocument();
    expect(screen.queryByRole("button",{name:"通过"})).not.toBeInTheDocument();
  }
  it.each(["inspect_workflow_acceptance","inspect_task_acceptance"] as const)("准确旧目标 %s 经独立目录+live+详情，只显示原操作不自动发送",async(mode)=>{
    const {p}=await start(mode);
    await clickCurrent();
    await screen.findByRole("heading",{name:titleB});
    expect(screen.getByText(/已定位原子任务/)).toBeVisible();
    if(mode==="inspect_workflow_acceptance"){
      expect(screen.getByRole("button",{name:"通过"})).toBeDisabled(); // 明确原因仍待用户填写
      expect(screen.queryByRole("button",{name:"确认任务验收"})).not.toBeInTheDocument();
    }else{
      expect(screen.getByRole("button",{name:"确认任务验收"})).toBeEnabled();
    }
    expect(bridge.getTask).toHaveBeenCalledWith({workspace:W,task_id:B});
    assertNoControl(p);
  });
  it.each([
    ["缺失",[]],
    ["来源未知",[rowB("review_required",{source_state:"unknown"})]],
    ["本应无绑定却有绑定",[rowB("review_required",{workflow_id:BADWF})]],
  ] as const)("刷新目录%s，禁止原任务GET与落A",async(_name,rows)=>{
    const {p}=await start();
    const baseline=bridge.getTask.mock.calls.length;
    bridge.listTasks.mockResolvedValue({tasks:[rowA,...rows]});
    await clickCurrent();
    await screen.findByText(/当前目录还未核实原目标子任务和工作流/);
    noTargetActions();
    expect(screen.queryByRole("heading",{name:titleA})).not.toBeInTheDocument();
    expect(bridge.getTask.mock.calls.slice(baseline)).toEqual([]);
    assertNoControl(p);
  });
  it("阻塞目标目录同B但错误工作流，不读取或打开其他任务",async()=>{
    const {p}=await start("inspect_workflow_acceptance");
    const baseline=bridge.getTask.mock.calls.length;
    bridge.listTasks.mockResolvedValue({tasks:[rowA,rowB("inspect_workflow_acceptance",{workflow_id:BADWF})]});
    await clickCurrent();
    await screen.findByText(/当前目录还未核实原目标子任务和工作流/);
    expect(bridge.getTask.mock.calls.slice(baseline)).toEqual([]);
    noTargetActions();assertNoControl(p);
  });
  it.each([
    ["同修订错误task",basicB({id:A,definition:{goal:wrongTitle,acceptance:[wrongTitle]}})],
    ["详情高修订",basicB({revision:4})],
    ["同修订错误binding",basicB({workflow_binding:{workflow_id:BADWF,attached:false}})],
  ] as const)("读取详情%s，不展示目标动作或其他正文",async(_name,response)=>{
    const {p}=await start("review_required",undefined,response);
    await clickCurrent();
    await waitFor(()=>expect(bridge.getTask).toHaveBeenCalledWith({workspace:W,task_id:B}));
    await waitFor(()=>expect(screen.getByText(/原目标子任务的当前记录已变化或无法核实|等待任务目录同步|正在核对原目标子任务的当前记录/)).toBeVisible());
    noTargetActions();
    expect(screen.queryByText(wrongTitle)).not.toBeInTheDocument();
    assertNoControl(p);
  });
  it.each([
    ["live错误workspace",workflowB("inspect_workflow_acceptance",{workspace_hash:hash2})],
    ["live错误链序",workflowB("inspect_workflow_acceptance",{sequence:13})],
    ["live operation in-flight",workflowB("inspect_workflow_acceptance",{operation_liveness:"in_flight"})],
    ["live非当前Task",workflowB("inspect_workflow_acceptance",{task_id:A})],
  ] as const)("已审普通目标%s，不暴露原工作流操作",async(_name,live)=>{
    const {p}=await start("inspect_workflow_acceptance",live);
    await clickCurrent();
    await waitFor(()=>expect(screen.getByText(/原目标子任务的当前记录已变化或无法核实|当前目录还未核实原目标子任务和工作流/)).toBeVisible());
    noTargetActions();assertNoControl(p);
  });

  it("原B高修订等目录同步，用户明确刷新后才可显示新修订",async()=>{
    const updated=basicB({revision:4});
    const {p}=await start("review_required",undefined,updated);
    await clickCurrent();
    await waitFor(()=>expect(bridge.getTask).toHaveBeenCalledWith({workspace:W,task_id:B}));
    await waitFor(()=>expect(screen.getByText(/等待任务目录同步|正在核对原目标子任务的当前记录/)).toBeVisible());
    noTargetActions();
    bridge.listTasks.mockResolvedValue({tasks:[rowA,rowB("review_required",{revision:4})]});
    fireEvent.click(screen.getByRole("button",{name:"刷新任务"}));
    await screen.findByRole("heading",{name:titleB});
    expect(screen.getByText(/已定位原子任务/)).toBeVisible();
    const readCalls=bridge.getTask.mock.calls.filter(([q])=>q.task_id===B);
    expect(readCalls.length).toBeGreaterThanOrEqual(2);
    assertNoControl(p);
  });
  it.each(["missing-evaluation","empty-coverage","malformed-step"] as const)("冷读报告/步骤损坏 %s，失败关闭而不崩溃",async(kind)=>{
    const malformed=workflowB("inspect_workflow_acceptance");
    if(kind==="missing-evaluation") malformed.verification={...malformed.verification!,evaluation:undefined as unknown as NonNullable<WorkflowInstanceView["verification"]>["evaluation"]};
    if(kind==="empty-coverage") malformed.verification={...malformed.verification!,coverage:{entries:[]}};
    if(kind==="malformed-step") malformed.steps=[...malformed.steps.slice(0,3),null as unknown as WorkflowInstanceView["steps"][number]];
    const {p}=await start("inspect_workflow_acceptance",workflowB("inspect_workflow_acceptance"),detailB("inspect_workflow_acceptance",{workflow:malformed}));
    await clickCurrent();
    await waitFor(()=>expect(screen.getByText(/原目标子任务的当前记录已变化或无法核实/)).toBeVisible());
    noTargetActions();assertNoControl(p);
  });

  it.each(["digest-drift","wrong-authorization"] as const)("同冷读/实时都一致却%s，不开放原验收入口",async(kind)=>{
    const wrong=workflowB("inspect_task_acceptance");
    if(kind==="digest-drift") wrong.verification={...wrong.verification!,evaluation:{...wrong.verification!.evaluation,acceptance_digest:hash2}};
    else wrong.authorization_source="user:manual";
    const {p}=await start("inspect_task_acceptance",wrong,detailB("inspect_task_acceptance",{workflow:wrong}));
    await clickCurrent();
    await waitFor(()=>expect(screen.getByText(/原目标子任务的当前记录已变化或无法核实/)).toBeVisible());
    noTargetActions();assertNoControl(p);
  });
  it("Task验收报告与交接原Review Run不同，即使live/embedded一致也不可选",async()=>{
    const wrong=workflowB("inspect_task_acceptance");
    wrong.verification={...wrong.verification!,review_run_id:WRONGRUN};
    const {p}=await start("inspect_task_acceptance",wrong,detailB("inspect_task_acceptance",{workflow:wrong}));
    await clickCurrent();
    await waitFor(()=>expect(screen.getByText(/原目标子任务的当前记录已变化或无法核实/)).toBeVisible());
    noTargetActions();assertNoControl(p);
  });
  it("原B读取迟到时用户明确选A，旧B不得重接管",async()=>{
    const {p}=await start();
    const old=deferred<TaskDetail>();
    bridge.getTask.mockImplementation(({task_id}:{task_id:string})=>task_id===B?old.promise:Promise.resolve(detailA));
    await clickCurrent();
    await waitFor(()=>expect(bridge.getTask).toHaveBeenCalledWith({workspace:W,task_id:B}));
    const list=screen.getByRole("complementary",{name:"持久任务列表"});
    fireEvent.click(within(list).getByRole("button",{name:new RegExp(titleA)}));
    await screen.findByRole("heading",{name:titleA});
    await act(async()=>{old.resolve(basicB());await old.promise;});
    expect(screen.getByRole("heading",{name:titleA})).toBeVisible();
    expect(screen.queryByRole("heading",{name:titleB})).not.toBeInTheDocument();
    expect(screen.queryByText(/已定位原子任务/)).not.toBeInTheDocument();
    assertNoControl(p);
  });
  it("换交接文件使已开始目录请求失效，旧B不出现、不自动再落A",async()=>{
    const {p}=await start();
    const old=deferred<{tasks:TaskListItem[]}>();
    bridge.listTasks.mockReturnValueOnce(old.promise);
    const before=bridge.listTasks.mock.calls.length;
    await clickCurrent();
    await waitFor(()=>expect(bridge.listTasks.mock.calls.length).toBeGreaterThan(before));
    const reads=bridge.getTask.mock.calls.length;
    await selectFile('{"synthetic":2}');
    await act(async()=>{old.resolve({tasks:[rowA,rowB()]});await old.promise;});
    expect(bridge.getTask.mock.calls.slice(reads)).toEqual([]);
    expect(screen.queryByRole("heading",{name:titleA})).not.toBeInTheDocument();
    expect(screen.queryByRole("heading",{name:titleB})).not.toBeInTheDocument();
    expect(screen.queryByRole("button",{name:"查看当前子任务详情"})).not.toBeInTheDocument();
    assertNoControl(p);
  });
  it("切换工作区后旧B迟回不能打开另一个工作区B",async()=>{
    const {p,ui}=await start();
    const old=deferred<TaskDetail>();
    bridge.getTask.mockImplementation(({workspace,task_id}:{workspace:string;task_id:string})=>workspace===W&&task_id===B?old.promise:Promise.resolve({...detailA,workspace_hash:hash2}));
    await clickCurrent();
    await waitFor(()=>expect(bridge.getTask).toHaveBeenCalledWith({workspace:W,task_id:B}));
    bridge.listTasks.mockResolvedValue({tasks:[rowA,rowB()]});
    ui.rerender(<TaskCenter {...p} workspace={W2}/>);
    await waitFor(()=>expect(bridge.listTasks).toHaveBeenCalledWith({workspace:W2,cursor:undefined}));
    await act(async()=>{old.resolve(basicB());await old.promise;});
    expect(screen.queryByRole("heading",{name:titleB})).not.toBeInTheDocument();
    expect(bridge.getTask).not.toHaveBeenCalledWith({workspace:W2,task_id:B});
    expect(screen.queryByText(/已定位原子任务/)).not.toBeInTheDocument();
    assertNoControl(p);
  });
  it("原专属待对账入口仍只核对原Run，不开放普通当前任务入口",async()=>{
    const {p}=await start("inspect_pending_reconcile");
    expect(screen.queryByRole("button",{name:"查看当前子任务详情"})).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button",{name:"查看关联运行当前记录"}));
    await screen.findByRole("heading",{name:titleB});
    expect(screen.getByText(/本页不能提交对账或运行控制/)).toBeVisible();
    expect(within(screen.getByRole("heading",{name:titleB}).closest("article")!).getByText(PROGRAM,{exact:true})).toBeVisible();
    expect(screen.queryByRole("button",{name:"提交对账"})).not.toBeInTheDocument();
    assertNoControl(p);
  });
});
