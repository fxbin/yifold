import {act,fireEvent,render,screen,waitFor} from "@testing-library/react";
import {beforeEach,describe,expect,it,vi} from "vitest";
import {desktop} from "../desktop/client";
import type {NativeTaskDeliveryCheck,TaskDetail,WorkflowInstanceView} from "../desktop/types";
import TaskDeliveryCheckPanel from "./TaskDeliveryCheckPanel";

vi.mock("../desktop/client",()=>({desktop:{
  nativeTaskDeliveryCheckAvailable:vi.fn(()=>true),taskDeliveryCheckAvailable:vi.fn(async()=>true),checkTaskDeliveryNative:vi.fn()
}}));
const native=vi.mocked(desktop.nativeTaskDeliveryCheckAvailable),available=vi.mocked(desktop.taskDeliveryCheckAvailable),check=vi.mocked(desktop.checkTaskDeliveryNative);
const sha=(v:string)=>"sha256:"+v.repeat(64),head="a".repeat(40),other="b".repeat(40);
const workspace="/tmp/isolated-go",wid="wf_1_"+"a".repeat(22),tid="task_1_"+"b".repeat(22),worker="run_1_"+"c".repeat(22),program="run_2_"+"d".repeat(22),review="run_3_"+"e".repeat(22);
const ref=(v:string)=>({sha256:sha(v),bytes:12,media_type:"application/json",truncated_preview:""});
function fixture(autonomous=false,rework=0){
  const report={worker_run_id:worker,program_run_id:program,review_run_id:review,evaluation:{verdict:"passed",criteria:[]},
    scope:{objects:[{id:"program",kind:"program",version:sha("4")},{id:"review",kind:"review",version:sha("4")}]},
    coverage:{entries:[{object_id:"program",status:"completed",subject_version:sha("4"),evidence_ref:ref("5")},
      {object_id:"review",status:"completed",subject_version:sha("4"),evidence_ref:ref("6")}]},findings:{}};
  const steps=[{id:"worker",kind:"execute",run_id:worker,state:"succeeded"},{id:"program",kind:"verify",run_id:program,state:"succeeded"},
    {id:"review",kind:"review",run_id:review,state:"succeeded"}].map((s,i)=>({...s,attempts:Array.from({length:i<2?1+rework:1},(_,j)=>({number:j+1,state:"succeeded"}))}));
  const binding={workflow_id:wid,attached:true,rework_attempts:autonomous?2:0,definition_id:"wfl_task_fixture",definition_revision:1,definition_artifact:ref("2"),
    config_fingerprint:sha("3"),reviewed_plan_digest:autonomous?undefined:sha("7")};
  const workflow={workflow_id:wid,task_id:tid,task_state:"active",workspace_hash:sha("1"),sequence:14,created_at:"2026-12-27T12:00:00Z",
    config_fingerprint:sha("3"),definition:{id:binding.definition_id,revision:1,artifact:ref("2")},
    phase:autonomous?"completed":"waiting_human",finished:autonomous,finish_state:autonomous?"completed":undefined,resume_index:autonomous?-1:3,
    verification:report,steps:autonomous?steps:[...steps,{id:"accept",kind:"accept",state:"pending"}]} as unknown as WorkflowInstanceView;
  const task:TaskDetail={id:tid,workspace_hash:sha("1"),state:"active",revision:3,definition:{goal:"local Go",acceptance:["test"]},assignments:[],workflow_binding:binding,workflow};
  return {workspace,task,workflow,fresh:true};
}
function result(autonomous=false,rework=0):NativeTaskDeliveryCheck{return {
  head,tree:"c".repeat(40),parent:"d".repeat(40),workspace_observation:sha("4"),files:2,bytes:45,task_id:tid,task_revision:3,workflow_id:wid,sequence:14,
  phase:autonomous?"completed":"waiting_human",workspace_hash:sha("1"),config_fingerprint:sha("3"),reviewed_plan_digest:autonomous?"":sha("7"),
  definition_sha256:sha("2"),worker_run_id:worker,program_run_id:program,review_run_id:review,program_evidence_sha256:sha("5"),review_evidence_sha256:sha("6"),
  verification_digest:sha("8"),...(rework?{rework_attempts_used:rework}:{})
};}
const markedWorkflowID="wf_reviewed_limit_"+"1".repeat(64);
const managedProjection="reviewed_manual_skill_v1";
const selectedMarker="reviewed_manual_skill_selected_v1";
function markedFixture(autonomous=false,marker:unknown=true){
  const f=fixture(autonomous);
  const workflow={...f.workflow,workflow_id:markedWorkflowID,[selectedMarker]:marker} as WorkflowInstanceView;
  return {...f,workflow,task:{...f.task,workflow,workflow_binding:{...f.task.workflow_binding!,workflow_id:markedWorkflowID,max_model_requests:7}}};
}
function managedReceipt():NativeTaskDeliveryCheck{
  return {...result(),workflow_id:markedWorkflowID,projection:managedProjection} as NativeTaskDeliveryCheck;
}
const label="候选提交完整 SHA",button="核对指定本地提交（只读）",region="本地候选核验结果";
const input=async()=>screen.findByLabelText(label);
const click=()=>fireEvent.click(screen.getByRole("button",{name:button}));
async function submit(h=head){fireEvent.change(await input(),{target:{value:h}});await act(async()=>click());}
const pending=()=>{let settle!:(v:NativeTaskDeliveryCheck)=>void;const promise=new Promise<NativeTaskDeliveryCheck>(resolve=>{settle=resolve;});return {promise,settle};};
beforeEach(()=>{vi.resetAllMocks();native.mockReturnValue(true);available.mockResolvedValue(true);check.mockResolvedValue(result());});
describe("普通Task指定本地交付候选核验",()=>{
  it("人工门先手输精确 SHA 再单次只读核对，真实三Run与证据保持，非自动验收",async()=>{
    const busy=vi.fn();render(<TaskDeliveryCheckPanel {...fixture()} onBusyChange={busy}/>);
    expect(await input()).toHaveValue("");expect(check).not.toHaveBeenCalled();
    for(const v of ["HEAD",head.slice(0,39),head.toUpperCase(),head+" "]){fireEvent.change(await input(),{target:{value:v}});expect(screen.getByRole("button",{name:button})).toBeDisabled();}
    const p=pending();check.mockReturnValueOnce(p.promise);await submit();click();
    expect(check).toHaveBeenCalledTimes(1);expect(check).toHaveBeenCalledWith({workspace,workspace_hash:sha("1"),task_id:tid,task_revision:3,workflow_id:wid,sequence:14,head});
    expect(busy).toHaveBeenCalledWith(true);await act(async()=>p.settle(result()));
    expect(await screen.findByRole("region",{name:region})).toHaveTextContent("仍需另行人工验收");
    expect(screen.getByRole("region",{name:region})).toHaveTextContent(sha("5"));expect(screen.getByRole("region",{name:region})).toHaveTextContent(worker);
    expect(screen.getByRole("region",{name:region})).toHaveTextContent("实际返工次数0");
    expect(busy).toHaveBeenLastCalledWith(false);expect(check).toHaveBeenCalledTimes(1);
  });
  it.each([0,1])("普通自主已完成工作流仍须Task人工验收，实际返工%d",async n=>{
    check.mockResolvedValueOnce(result(true,n));render(<TaskDeliveryCheckPanel {...fixture(true,n)}/>);await submit();
    expect(await screen.findByRole("region",{name:region})).toHaveTextContent("实际返工次数"+n);
    expect(screen.getByRole("region",{name:region})).toHaveTextContent("仍需另行人工验收");
    expect(check).toHaveBeenCalledTimes(1);
  });
  it("不可核对错误候选、原Scope、原真实证据或实际返工；失败不泄露内部错误、不自动再读",async()=>{
    const bad=[{head:other},{task_id:"task_wrong"},{task_revision:4},{workflow_id:"wf_wrong"},{sequence:15},{workspace_hash:sha("9")},
      {phase:"completed"},{config_fingerprint:sha("9")},{definition_sha256:sha("9")},{reviewed_plan_digest:sha("9")},
      {worker_run_id:review},{program_run_id:review},{review_run_id:worker},{workspace_observation:sha("9")},{program_evidence_sha256:sha("9")},
      {review_evidence_sha256:sha("9")},{verification_digest:"bad"},{rework_attempts_used:1},{tree:"bad"},{parent:"bad"},{files:-1},{files:0},{files:2050},{bytes:16*1024*1024+1},{tree:head},{rework_attempts_used:0},{projection:"projected"},{projection:managedProjection},{unexpected:"data"}];
    render(<TaskDeliveryCheckPanel {...fixture()}/>);
    for(const patch of bad){check.mockResolvedValueOnce({...result(),...patch} as NativeTaskDeliveryCheck);await submit();await screen.findByRole("alert");expect(screen.queryByRole("region",{name:region})).toBeNull();}
    check.mockRejectedValueOnce(new Error("secret local path"));await submit();expect(await screen.findByRole("alert")).toHaveTextContent("未证明一致");
    expect(screen.queryByText("secret local path")).toBeNull();expect(check).toHaveBeenCalledTimes(bad.length+1);
    await submit();expect(await screen.findByRole("region",{name:region})).toBeVisible();
  });
  it("与实际Go有界Git索引一致接受2049文件及16MiB，零字节非零文件仍可核验",async()=>{
    render(<TaskDeliveryCheckPanel {...fixture()}/>);
    check.mockResolvedValueOnce({...result(),files:2049,bytes:16*1024*1024});await submit();
    expect(await screen.findByRole("region",{name:region})).toHaveTextContent("2049 个");
    check.mockResolvedValueOnce({...result(),files:1,bytes:0});await submit();
    expect(await screen.findByRole("region",{name:region})).toHaveTextContent("1 个 · 0 字节");
    expect(check).toHaveBeenCalledTimes(2);
  });
  it("输入变化使在途候选迟回失效，用户返回原SHA仍须主动再核验",async()=>{
    const p=pending();check.mockReturnValueOnce(p.promise);render(<TaskDeliveryCheckPanel {...fixture()}/>);await submit();
    fireEvent.change(await input(),{target:{value:other}});fireEvent.change(await input(),{target:{value:head}});await act(async()=>p.settle(result()));
    expect(screen.queryByRole("region",{name:region})).toBeNull();expect(check).toHaveBeenCalledTimes(1);
    await act(async()=>click());expect(await screen.findByRole("region",{name:region})).toBeVisible();expect(check).toHaveBeenCalledTimes(2);
    fireEvent.change(await input(),{target:{value:other}});expect(screen.queryByRole("region",{name:region})).toBeNull();
  });
  it("原任务/序号/当前性变化同步撤结果，A→B→A或refresh不恢复旧迟回",async()=>{
    const f=fixture(),busy=vi.fn(),p=pending();check.mockReturnValueOnce(p.promise);
    const ui=render(<TaskDeliveryCheckPanel {...f} onBusyChange={busy}/>);await submit();
    const b=fixture();b.workflow={...b.workflow,sequence:15};b.task={...b.task,workflow:b.workflow};
    ui.rerender(<TaskDeliveryCheckPanel {...b} onBusyChange={busy}/>);expect(await input()).toHaveValue("");
    ui.rerender(<TaskDeliveryCheckPanel {...f} onBusyChange={busy}/>);await act(async()=>p.settle(result()));
    expect(screen.queryByRole("region",{name:region})).toBeNull();expect(await input()).toHaveValue("");expect(busy).toHaveBeenLastCalledWith(false);
    await submit();expect(await screen.findByRole("region",{name:region})).toBeVisible();
    ui.rerender(<TaskDeliveryCheckPanel {...f} fresh={false} onBusyChange={busy}/>);expect(screen.queryByRole("region",{name:region})).toBeNull();
    ui.rerender(<TaskDeliveryCheckPanel {...f} onBusyChange={busy}/>);expect(await input()).toHaveValue("");expect(check).toHaveBeenCalledTimes(2);
  });
  it("普通相同scope对象刷新保持结果；真正证据错配、未知老投影、专属、非Git入口或未验收资格不显示",async()=>{
    const f=fixture();const ui=render(<TaskDeliveryCheckPanel {...f}/>);await submit();expect(await screen.findByRole("region",{name:region})).toBeVisible();
    ui.rerender(<TaskDeliveryCheckPanel {...fixture()}/>);expect(screen.getByRole("region",{name:region})).toBeVisible();
    const denied=[{task:{...f.task,revision:0}},{task:{...f.task,state:"completed" as const}},{task:{...f.task,definition:{...f.task.definition,issue_source:{}}}},
      {task:{...f.task,workflow_binding:{...f.task.workflow_binding!,recurring_series_id:"series"}}},{task:{...f.task,workflow_binding:{...f.task.workflow_binding!,plan_mode:"task-parallel-v2"}}},
      {workflow:{...f.workflow,sequence:15}},{workflow:{...f.workflow,paused:true}},{workflow:{...f.workflow,pending_reconcile:{run_id:worker,operation_id:"op",tool_name:"exec_command",side_effect_class:"process"}}},
      {workflow:{...f.workflow,verification:{...f.workflow.verification!,review_run_id:worker}}},{workflow:{...f.workflow,definition:undefined}},
      {task:{...f.task,workflow:undefined}},{workflow:{...f.workflow,requires_reconcile:[worker]}}];
    for(const bad of denied){ui.rerender(<TaskDeliveryCheckPanel {...f} {...bad as Partial<typeof f>}/>);expect(screen.queryByLabelText(label)).toBeNull();}
    expect(check).toHaveBeenCalledTimes(1);
  });
  it("已明确技能的当前有界Task只在主动核对后显示本机管理目录与零跟踪省略",async()=>{
    const f=markedFixture();check.mockResolvedValueOnce(managedReceipt());render(<TaskDeliveryCheckPanel {...f}/>);
    expect(await input()).toHaveValue("");expect(check).not.toHaveBeenCalled();
    expect(screen.queryByText(/本机技能管理目录不计入/)).toBeNull();
    await submit();const view=await screen.findByRole("region",{name:region});
    expect(check).toHaveBeenCalledTimes(1);expect(check).toHaveBeenCalledWith({workspace,workspace_hash:sha("1"),task_id:tid,task_revision:3,workflow_id:markedWorkflowID,sequence:14,head});
    expect(view).toHaveTextContent("本机技能管理目录不计入 Git 源码文件或字节");
    expect(view).toHaveTextContent("已跟踪文件省略 0");
    expect(view).toHaveTextContent("仍需另行人工验收");
    expect(view).toHaveTextContent("不代表远端 PR、CI 或合并许可");
    expect(view).toHaveTextContent("2 个 · 45 字节");
  });
  it("明确技能的真实候选不能接受旧回执、未知投影或任何已跟踪省略/额外字段",async()=>{
    render(<TaskDeliveryCheckPanel {...markedFixture()}/>);
    const {projection:_,...withoutProjection}=managedReceipt() as NativeTaskDeliveryCheck & {projection:string};
    void _;
    const bad:unknown[]=[withoutProjection,{...managedReceipt(),projection:"protected-absent-v1"},{...managedReceipt(),projection:null},
      {...managedReceipt(),omitted_tracked_files:0},{...managedReceipt(),omitted_tracked_files:1},{...managedReceipt(),rework_attempts_used:0},
      {...managedReceipt(),rework_attempts_used:1},{...managedReceipt(),phase:"completed"},{...managedReceipt(),worker_run_id:review},{...managedReceipt(),sequence:15}];
    for(const value of bad){
      check.mockResolvedValueOnce(value as NativeTaskDeliveryCheck);await submit();await screen.findByRole("alert");
      expect(screen.queryByRole("region",{name:region})).toBeNull();
    }
    expect(check).toHaveBeenCalledTimes(bad.length);
    check.mockResolvedValueOnce(managedReceipt());await submit();expect(await screen.findByRole("region",{name:region})).toBeVisible();
  });
  it("必须是live和cold相同原标记，畸形/非有限/非等待/非原普通绑定都不显示核对",async()=>{
    const f=markedFixture();const ui=render(<TaskDeliveryCheckPanel {...f}/>);await input();
    const denied=[markedFixture(true),markedFixture(false,false),markedFixture(false,null),markedFixture(false,"true"),{...f,workflow:{...f.workflow,[selectedMarker]:undefined},task:{...f.task,workflow:{...f.workflow,[selectedMarker]:undefined}}},
      {...f,workflow:fixture().workflow},{...f,task:{...f.task,workflow:fixture().workflow}},
      {...f,workflow:{...f.workflow,workflow_id:wid},task:{...f.task,workflow:{...f.workflow,workflow_id:wid},workflow_binding:{...f.task.workflow_binding!,workflow_id:wid}}},
      {...f,task:{...f.task,workflow_binding:{...f.task.workflow_binding!,max_model_requests:0}}},
      {...f,task:{...f.task,workflow_binding:{...f.task.workflow_binding!,goal_sequence_digest:sha("1")}}}];
    const getter=vi.fn(()=>true),bad={...f.workflow};Object.defineProperty(bad,selectedMarker,{get:getter,enumerable:true});
    denied.push({...f,workflow:bad,task:{...f.task,workflow:bad}});
    for(const value of denied){ui.rerender(<TaskDeliveryCheckPanel {...value}/>);expect(screen.queryByLabelText(label)).toBeNull();}
    expect(getter).not.toHaveBeenCalled();expect(check).not.toHaveBeenCalled();
  });
  it("标记改变时在途回执失效，同一坐标A→B→A不能恢复旧凭条",async()=>{
    const f=markedFixture(),p=pending();check.mockReturnValueOnce(p.promise);
    const ui=render(<TaskDeliveryCheckPanel {...f}/>);await submit();
    const clean={...f.workflow};delete (clean as unknown as Record<string,unknown>)[selectedMarker];
    ui.rerender(<TaskDeliveryCheckPanel {...f} workflow={clean} task={{...f.task,workflow:clean}}/>);
    expect(await input()).toHaveValue("");
    ui.rerender(<TaskDeliveryCheckPanel {...f}/>);await act(async()=>p.settle(managedReceipt()));
    expect(screen.queryByRole("region",{name:region})).toBeNull();expect(await input()).toHaveValue("");expect(check).toHaveBeenCalledTimes(1);
    check.mockResolvedValueOnce(managedReceipt());await submit();expect(await screen.findByRole("region",{name:region})).toBeVisible();
    ui.rerender(<TaskDeliveryCheckPanel {...f} workflow={clean}/>);expect(screen.queryByRole("region",{name:region})).toBeNull();
  });
  it("缺实际Wails/native能力仅隐藏控制，不读取业务或候选",async()=>{
    native.mockReturnValue(false);const ui=render(<TaskDeliveryCheckPanel {...fixture()}/>);expect(available).not.toHaveBeenCalled();expect(screen.queryByLabelText(label)).toBeNull();
    native.mockReturnValue(true);available.mockResolvedValue(false);ui.rerender(<TaskDeliveryCheckPanel {...fixture()}/>);
    await waitFor(()=>expect(available).toHaveBeenCalledTimes(1));expect(screen.queryByLabelText(label)).toBeNull();expect(check).not.toHaveBeenCalled();
  });
});
