import {act,fireEvent,render,screen,waitFor,within} from "@testing-library/react";
import {beforeEach,describe,expect,it,vi} from "vitest";
import {desktop} from "../desktop/client";
import type {NativeTaskDeliveryCheck,NativeTaskDeliveryManagedSkillsCheck,TaskDetail,WorkflowInstanceView} from "../desktop/types";
import TaskDeliveryCheckPanel from "./TaskDeliveryCheckPanel";

vi.mock("../desktop/client",()=>({desktop:{
 nativeTaskDeliveryCheckAvailable:vi.fn(()=>true),taskDeliveryCheckAvailable:vi.fn(async()=>true),checkTaskDeliveryNative:vi.fn(),
 nativeTaskDeliveryManagedSkillsAvailable:vi.fn(()=>true),taskDeliveryManagedSkillsAvailable:vi.fn(async()=>true),checkTaskDeliveryManagedSkillsNative:vi.fn()
}}));
const old=vi.mocked(desktop.checkTaskDeliveryNative),managed=vi.mocked(desktop.checkTaskDeliveryManagedSkillsNative),native=vi.mocked(desktop.nativeTaskDeliveryManagedSkillsAvailable),available=vi.mocked(desktop.taskDeliveryManagedSkillsAvailable);
const d=(v:string)=>"sha256:"+v.repeat(64),head="a".repeat(40),other="b".repeat(40),workspace="/tmp/isolated-v2";
const wid="wf_reviewed_limit_"+"1".repeat(64),tid="task_1_"+"b".repeat(22),worker="run_1_"+"c".repeat(22),program="run_2_"+"d".repeat(22),review="run_3_"+"e".repeat(22);
const ref=(v:string)=>({sha256:d(v),bytes:12,media_type:"application/json",truncated_preview:""});
function fixture(marked=true,sequence=14){
  const report={worker_run_id:worker,program_run_id:program,review_run_id:review,evaluation:{verdict:"passed",criteria:[]},scope:{objects:[{id:"program",kind:"program",version:d("4")},{id:"review",kind:"review",version:d("4")}]},coverage:{entries:[{object_id:"program",status:"completed",subject_version:d("4"),evidence_ref:ref("5")},{object_id:"review",status:"completed",subject_version:d("4"),evidence_ref:ref("6")}]},findings:{}};
  const steps=[{id:"worker",kind:"execute",run_id:worker},{id:"program",kind:"verify",run_id:program},{id:"review",kind:"review",run_id:review}].map(s=>({...s,state:"succeeded",attempts:[{number:1,state:"succeeded",run_id:s.run_id}]}));
  const binding={workflow_id:wid,attached:true,rework_attempts:0,definition_id:"wfl_task_fixture",definition_revision:1,definition_artifact:ref("2"),config_fingerprint:d("3"),reviewed_plan_digest:d("7"),max_model_requests:7};
  const workflow={workflow_id:wid,task_id:tid,task_state:"active",workspace_hash:d("1"),sequence,created_at:"2026-12-27T12:00:00Z",config_fingerprint:d("3"),definition:{id:binding.definition_id,revision:1,artifact:ref("2")},phase:"waiting_human",finished:false,resume_index:3,verification:report,steps:[...steps,{id:"accept",kind:"accept",state:"pending"}],...(marked?{reviewed_manual_skill_selected_v1:true}:{})} as unknown as WorkflowInstanceView;
  const task:TaskDetail={id:tid,workspace_hash:d("1"),state:"active",revision:3,definition:{goal:"local Go",acceptance:["test"]},assignments:[],workflow_binding:binding,workflow};return {workspace,task,workflow,fresh:true};
}
const oldResult:NativeTaskDeliveryCheck={head,tree:"c".repeat(40),parent:"d".repeat(40),workspace_observation:d("4"),files:2,bytes:45,task_id:tid,task_revision:3,workflow_id:wid,sequence:14,phase:"waiting_human",workspace_hash:d("1"),config_fingerprint:d("3"),reviewed_plan_digest:d("7"),definition_sha256:d("2"),worker_run_id:worker,program_run_id:program,review_run_id:review,program_evidence_sha256:d("5"),review_evidence_sha256:d("6"),verification_digest:d("8"),projection:"reviewed_manual_skill_v1"};
const receipt:NativeTaskDeliveryManagedSkillsCheck={...oldResult,projection:"reviewed_manual_skills_v2",phase:"waiting_human",managed_skill_count:3,managed_skill_set_digest:d("9")};
const one={name:"alpha",package_digest:d("a"),package_files:1,package_bytes:101,enabled:false},two={name:"zebra",package_digest:d("b"),package_files:1,package_bytes:65536,enabled:true};
const headLabel="候选提交完整 SHA",oldButton="核对指定本地提交（只读）",panelName="多技能管理目录本地核验",resultName="多技能管理目录本地核验结果",setName="本次其他技能精确核对集合",openLabel="填写其他已核技能",confirmLabel="核对含其他技能的本地提交（只读）",allowLabel="明确允许只读核对同一原候选与上述精确其他技能集合";
const panel=()=>screen.getByRole("region",{name:panelName}),confirm=()=>within(panel()).getByRole("button",{name:confirmLabel}),box=()=>within(panel()).getByRole("checkbox",{name:allowLabel}),shown=()=>screen.queryByRole("region",{name:resultName});
const field=(label:string)=>within(panel()).getByLabelText(label);
const fill=(label:string,v:string)=>fireEvent.change(field(label),{target:{value:v}});
async function click(label:string){await act(async()=>fireEvent.click(screen.getByRole("button",{name:label}))); }
async function start(){fireEvent.change(await screen.findByLabelText(headLabel),{target:{value:head}});await screen.findByRole("button",{name:openLabel});await click(openLabel);}
function row(i:number,c:typeof one){fill("原技能名称 "+i,c.name);fill("原完整包摘要 "+i,c.package_digest);fill("原文件字节 "+i,String(c.package_bytes));fill("原当前状态 "+i,c.enabled?"enabled":"disabled");}
async function twoRows(){await start();row(1,two);await click("添加其他已核技能");row(2,one);}
async function submit(){fireEvent.click(box());await click(confirmLabel);}
function pending<T>(){let settle!:(v:T)=>void;const promise=new Promise<T>(r=>settle=r);return {promise,settle};}
beforeEach(()=>{vi.resetAllMocks();vi.mocked(desktop.nativeTaskDeliveryCheckAvailable).mockReturnValue(true);vi.mocked(desktop.taskDeliveryCheckAvailable).mockResolvedValue(true);native.mockReturnValue(true);available.mockResolvedValue(true);old.mockResolvedValue(oldResult);managed.mockResolvedValue(receipt);});
describe("原选择技能任务的明确多管理包本地交付核对",()=>{
 it("原HEAD、手工精确其他包与排序后的完整集合单独确认，exact8请求一次；不自动读取旧入口",async()=>{
  render(<TaskDeliveryCheckPanel {...fixture()}/>);await screen.findByRole("button",{name:openLabel});expect(screen.getByRole("button",{name:openLabel})).toBeDisabled();expect(managed).not.toHaveBeenCalled();
  await twoRows();const set=screen.getByRole("region",{name:setName});const items=within(set).getAllByRole("listitem");expect(items[0]).toHaveTextContent("alpha");expect(items[1]).toHaveTextContent("zebra");expect(items[0]).toHaveTextContent(one.package_digest);expect(items[1]).toHaveTextContent("当前启用");
  expect(box()).not.toBeChecked();expect(confirm()).toBeDisabled();fireEvent.click(box());expect(managed).not.toHaveBeenCalled();
  const p=pending<NativeTaskDeliveryManagedSkillsCheck>();managed.mockReturnValueOnce(p.promise);await click(confirmLabel);fireEvent.click(confirm());expect(managed).toHaveBeenCalledTimes(1);expect(managed).toHaveBeenCalledWith({workspace,workspace_hash:d("1"),task_id:tid,task_revision:3,workflow_id:wid,sequence:14,head,companions:[one,two]});
  await act(async()=>p.settle(receipt));expect(shown()).toBeVisible();for(const text of [receipt.managed_skill_set_digest,"已跟踪文件省略 0","其他技能不证明本任务使用或授权","仍需另行人工验收",worker,program,review])expect(shown()).toHaveTextContent(text);expect(old).not.toHaveBeenCalled();
 });
 it("不接受空状态、credential-like/路径/重复名/坏摘要/无效字节；只允许1–7个，不自动选取",async()=>{
  render(<TaskDeliveryCheckPanel {...fixture()}/>);await start();row(1,one);
  for(const v of ["../a","A","a--b","sk-"+"a".repeat(20)," a","a "]){fill("原技能名称 1",v);expect(confirm()).toBeDisabled();}
  row(1,one);for(const v of ["0","01","-1","65537","1e3"]){fill("原文件字节 1",v);expect(confirm()).toBeDisabled();}
  row(1,one);fill("原完整包摘要 1",d("0"));expect(confirm()).toBeDisabled();row(1,one);fill("原当前状态 1","");expect(confirm()).toBeDisabled();
  row(1,one);await click("添加其他已核技能");row(2,one);expect(screen.queryByRole("region",{name:setName})).toBeNull();expect(confirm()).toBeDisabled();
  row(2,two);for(let i=3;i<=7;i++){await click("添加其他已核技能");row(i,{...one,name:"extra-"+i});}
  expect(screen.getByRole("button",{name:"添加其他已核技能"})).toBeDisabled();expect(box()).not.toBeChecked();expect(managed).not.toHaveBeenCalled();
 });
 it("严格v2投影/总数/集合摘要和旧完整scope/3Run/Git证据；拒额外字段、getter、未知异常，无自动旧核对",async()=>{
  render(<TaskDeliveryCheckPanel {...fixture()}/>);await twoRows();const bad:unknown[]=[oldResult,{...receipt,projection:"reviewed_manual_skill_v1"},{...receipt,managed_skill_count:2},{...receipt,managed_skill_count:4},{...receipt,managed_skill_set_digest:d("0")},{...receipt,managed_skill_set_digest:d("9")+"\n"},{...receipt,omitted_tracked_files:0},{...receipt,rework_attempts_used:0},{...receipt,phase:"completed"},{...receipt,sequence:15},{...receipt,worker_run_id:review},{...receipt,head:other},{...receipt,program_evidence_sha256:d("7")},{...receipt,private_path:"secret"},null];
  const getter=vi.fn(()=>receipt.managed_skill_count),r={...receipt};Object.defineProperty(r,"managed_skill_count",{enumerable:true,get:getter});bad.push(r);
  for(const v of bad){managed.mockResolvedValueOnce(v as NativeTaskDeliveryManagedSkillsCheck);await submit();expect(within(panel()).getByRole("alert")).toHaveTextContent("不会自动改用单技能核对");expect(shown()).toBeNull();}
  expect(getter).not.toHaveBeenCalled();managed.mockRejectedValueOnce(Error("secret local path"));await submit();expect(screen.queryByText("secret local path")).toBeNull();expect(managed).toHaveBeenCalledTimes(bad.length+1);expect(old).not.toHaveBeenCalled();
  await submit();expect(shown()).toBeVisible();expect(old).not.toHaveBeenCalled();
 });
 it("其他包输入A→B→A、原HEAD A→B→A及原Task序号/刷新同步作废同意和迟到结果",async()=>{
  const f=fixture(),ui=render(<TaskDeliveryCheckPanel {...f}/>);await twoRows();const p=pending<NativeTaskDeliveryManagedSkillsCheck>();managed.mockReturnValueOnce(p.promise);await submit();
  fill("原技能名称 1","other");fill("原技能名称 1",two.name);await act(async()=>p.settle(receipt));expect(shown()).toBeNull();expect(box()).not.toBeChecked();
  const q=pending<NativeTaskDeliveryManagedSkillsCheck>();managed.mockReturnValueOnce(q.promise);await submit();fireEvent.change(screen.getByLabelText(headLabel),{target:{value:other}});fireEvent.change(screen.getByLabelText(headLabel),{target:{value:head}});await act(async()=>q.settle(receipt));expect(shown()).toBeNull();expect(screen.getByRole("button",{name:openLabel})).toBeVisible();
  await twoRows();const k=pending<NativeTaskDeliveryManagedSkillsCheck>();managed.mockReturnValueOnce(k.promise);await submit();ui.rerender(<TaskDeliveryCheckPanel {...fixture(true,15)}/>);ui.rerender(<TaskDeliveryCheckPanel {...f}/>);await act(async()=>k.settle(receipt));expect(shown()).toBeNull();expect(screen.getByLabelText(headLabel)).toHaveValue("");expect(managed).toHaveBeenCalledTimes(3);
 });
 it("普通无标记和旧宿主不显示新核验；旧单技能回执正常且不认v2，新能力可单独可用",async()=>{
  const ui=render(<TaskDeliveryCheckPanel {...fixture(false)}/>);await screen.findByLabelText(headLabel);expect(screen.queryByRole("region",{name:panelName})).toBeNull();expect(available).not.toHaveBeenCalled();
  native.mockReturnValue(false);ui.rerender(<TaskDeliveryCheckPanel {...fixture()}/>);fireEvent.change(await screen.findByLabelText(headLabel),{target:{value:head}});await click(oldButton);expect(screen.getByRole("region",{name:"本地候选核验结果"})).toBeVisible();expect(managed).not.toHaveBeenCalled();
  old.mockResolvedValueOnce(receipt as unknown as NativeTaskDeliveryCheck);await click(oldButton);expect(screen.getByRole("alert")).toHaveTextContent("未证明一致");expect(screen.queryByRole("region",{name:"本地候选核验结果"})).toBeNull();
  native.mockReturnValue(true);available.mockResolvedValue(false);ui.rerender(<TaskDeliveryCheckPanel {...fixture()}/>);await waitFor(()=>expect(available).toHaveBeenCalledTimes(1));expect(screen.queryByRole("region",{name:panelName})).toBeNull();
  ui.unmount();available.mockResolvedValue(true);vi.mocked(desktop.nativeTaskDeliveryCheckAvailable).mockReturnValue(false);render(<TaskDeliveryCheckPanel {...fixture()}/>);await twoRows();expect(screen.queryByRole("button",{name:oldButton})).toBeNull();await submit();expect(shown()).toBeVisible();
 });
 it("原单技能和多技能只读入口不自动相互触发，在途交互互斥；编辑后旧迟到被隔离",async()=>{
  render(<TaskDeliveryCheckPanel {...fixture()}/>);await twoRows();const p=pending<NativeTaskDeliveryCheck>();old.mockReturnValueOnce(p.promise);await click(oldButton);expect(confirm()).toBeDisabled();expect(managed).not.toHaveBeenCalled();await act(async()=>p.settle(oldResult));
  const q=pending<NativeTaskDeliveryManagedSkillsCheck>();managed.mockReturnValueOnce(q.promise);await submit();expect(screen.getByRole("button",{name:oldButton})).toBeDisabled();fill("原文件字节 1","10");await act(async()=>q.settle(receipt));expect(shown()).toBeNull();expect(old).toHaveBeenCalledTimes(1);expect(screen.getByRole("button",{name:oldButton})).toBeEnabled();
 });
});
