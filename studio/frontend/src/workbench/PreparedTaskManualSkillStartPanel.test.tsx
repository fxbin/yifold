import {act,fireEvent,render,screen,waitFor} from "@testing-library/react";
import {beforeEach,describe,expect,it,vi} from "vitest";
import {desktop} from "../desktop/client";
import type {NativePreparedTaskSkillStartRequest,PreparedTaskSkillStartReview,NativePreparedTaskSkillStartConfirmRequest,NativePreparedTaskSkillStartAck,TaskDetail} from "../desktop/types";
import {claimGoalFirstStartAttempt,findGoalFirstStartAttempt,goalFirstStartAttemptLimit,type GoalFirstStartAttempts} from "./goalFirstStartAttempts";
import PreparedTaskManualSkillStartPanel from "./PreparedTaskManualSkillStartPanel";

vi.mock("../desktop/client",()=>({desktop:{
 nativePreparedTaskSkillStartAvailable:vi.fn(()=>true),preparedTaskSkillStartAvailable:vi.fn(async()=>true),
 listSkills:vi.fn(),previewPreparedTaskSkillStartNative:vi.fn(),confirmPreparedTaskSkillStartNative:vi.fn(),
}}));
const native=vi.mocked(desktop.nativePreparedTaskSkillStartAvailable),available=vi.mocked(desktop.preparedTaskSkillStartAvailable),
 list=vi.mocked(desktop.listSkills),preview=vi.mocked(desktop.previewPreparedTaskSkillStartNative),confirm=vi.mocked(desktop.confirmPreparedTaskSkillStartNative);
const sha=(c:string)=>"sha256:"+c.repeat(64),workspace="/tmp/isolated-skills",taskId="task_1_"+"a".repeat(22),workflowId="wf_reviewed_limit_"+"b".repeat(64);
const name="reviewed-helper",other="second-helper",head={workspace,workspaceHash:sha("1"),taskId,workflowId,preparedRevision:2,definitionRevision:1};
const req:NativePreparedTaskSkillStartRequest={workspace,workspace_hash:head.workspaceHash,task_id:taskId,prepared_revision:2,workflow_id:workflowId,definition_revision:1,name};
const review:PreparedTaskSkillStartReview={review_digest:sha("a"),review_only:true,workspace_hash:req.workspace_hash,task_id:taskId,prepared_revision:2,workflow_id:workflowId,definition_revision:1,
 reviewed_task_revision:1,reviewed_plan_digest:sha("2"),definition_sha256:sha("3"),config_fingerprint:sha("4"),acceptance_digest:sha("5"),
 name,package_digest:sha("6"),skill_sha256:sha("7"),content_digest:sha("8"),source_digest:sha("9"),package_files:1,package_bytes:301,max_model_requests:7,
 provider_origin:"http://127.0.0.1:1234",provider_model:"isolated-model",provider_protocol:"openai-chat-completions",provider_admission:"optional",provider_admission_status:"not_admitted",
 max_input_tokens:24000,max_output_tokens:4000,max_wall_time:"2m0s"};
const proof={package_digest:review.package_digest,skill_sha256:review.skill_sha256,content_digest:review.content_digest,source_digest:review.source_digest,review_digest:review.review_digest};
const confirmRequest:NativePreparedTaskSkillStartConfirmRequest={...req,...proof,allow_skill_send:true,allow_model_send:true};
const ack:NativePreparedTaskSkillStartAck={status:"returned",workspace_hash:req.workspace_hash,task_id:taskId,prepared_revision:2,workflow_id:workflowId,definition_revision:1,name,...proof,error_code:"waiting_approval"};
const skills=[
 {name,scope:"workspace",manual_only:true,disabled:false,description:"Sealed candidate; not yet qualified."},
 {name:other,scope:"workspace",manual_only:true,disabled:false},
 {name:"disabled",scope:"workspace",manual_only:true,disabled:true},
 {name:"automatic",scope:"workspace",manual_only:false,disabled:false},
 {name:"shared",scope:"user",manual_only:true,disabled:false},
];
const makeTask=():TaskDetail=>({id:taskId,state:"active",revision:2,workspace_hash:req.workspace_hash,assignments:[],definition:{goal:"isolated task",acceptance:["verify"],acceptance_digest:review.acceptance_digest},
 workflow_binding:{workflow_id:workflowId,attached:false,authorized_revision:1,max_model_requests:7,definition_id:"wfl_task_plan_"+taskId,definition_revision:1,definition_artifact:{sha256:review.definition_sha256,bytes:20,media_type:"application/json",truncated_preview:""},reviewed_plan_digest:review.reviewed_plan_digest,config_fingerprint:review.config_fingerprint,rework_attempts:0}});
const props=(attempts:GoalFirstStartAttempts=new Map())=>({workspace,task:makeTask(),workflowObserved:false,fresh:true,attempts,onAttemptsChanged:vi.fn()});
const btn=(s:string)=>screen.getByRole("button",{name:s}),listLabel="读取本机技能候选（只读）",previewLabel="核对所选技能与原首启（只读）",confirmLabel="确认带已审技能首次启动",region="本次技能与模型发送预览";
const choose=(s:string)=>fireEvent.change(screen.getByLabelText("本次选择的技能"),{target:{value:s}});
async function listThenChoose(s=name){await screen.findByRole("button",{name:listLabel});await act(async()=>fireEvent.click(btn(listLabel)));choose(s);}
async function show(){await listThenChoose();await act(async()=>fireEvent.click(btn(previewLabel)));await screen.findByRole("region",{name:region});}
const skillConsent=()=>screen.getByRole("checkbox",{name:"允许本次原首 Worker 按需加载上面这一条精确技能"}),
 modelConsent=()=>screen.getByRole("checkbox",{name:"允许按上面模型配置和预算首次启动原任务"});
function agree(){fireEvent.click(skillConsent());fireEvent.click(modelConsent());}
function deferred<T>(){let settle!:(v:T)=>void;const promise=new Promise<T>(resolve=>{settle=resolve;});return {promise,settle};}
beforeEach(()=>{vi.resetAllMocks();native.mockReturnValue(true);available.mockResolvedValue(true);list.mockResolvedValue(skills);preview.mockResolvedValue(review);confirm.mockResolvedValue(ack);});

describe("正式Task明确选择已审手动技能首启",()=>{
 it("只显示明确读取的工作区启用手动候选；手选、独立预览、双明确许可才发原首启",async()=>{
  const p=props();render(<PreparedTaskManualSkillStartPanel {...p}/>);
  await screen.findByRole("button",{name:listLabel});expect(list).not.toHaveBeenCalled();expect(preview).not.toHaveBeenCalled();expect(confirm).not.toHaveBeenCalled();
  await act(async()=>fireEvent.click(btn(listLabel)));expect(list).toHaveBeenCalledWith({workspace});expect(list).toHaveBeenCalledTimes(1);
  const select=screen.getByLabelText("本次选择的技能");expect(select).toHaveValue("");
  expect(screen.getByRole("option",{name})).toBeVisible();expect(screen.getByRole("option",{name:other})).toBeVisible();
  for(const excluded of ["disabled","automatic","shared"])expect(screen.queryByRole("option",{name:excluded})).toBeNull();
  expect(btn(previewLabel)).toBeDisabled();choose(name);expect(preview).not.toHaveBeenCalled();await act(async()=>fireEvent.click(btn(previewLabel)));
  expect(preview).toHaveBeenCalledWith(req);expect(preview).toHaveBeenCalledTimes(1);
  const shown=await screen.findByRole("region",{name:region});for(const value of [review.package_digest,review.skill_sha256,review.content_digest,review.source_digest,review.review_digest,review.provider_model,review.config_fingerprint,"非物理 HTTP 次数保证","不证明模型已使用"])expect(shown).toHaveTextContent(value);
  expect(skillConsent()).not.toBeChecked();expect(modelConsent()).not.toBeChecked();expect(btn(confirmLabel)).toBeDisabled();
  fireEvent.click(skillConsent());expect(btn(confirmLabel)).toBeDisabled();expect(confirm).not.toHaveBeenCalled();fireEvent.click(modelConsent());expect(btn(confirmLabel)).not.toBeDisabled();
  await act(async()=>fireEvent.click(btn(confirmLabel)));
  expect(confirm).toHaveBeenCalledTimes(1);expect(confirm).toHaveBeenCalledWith(confirmRequest);expect(list).toHaveBeenCalledTimes(1);expect(preview).toHaveBeenCalledTimes(1);
  expect(findGoalFirstStartAttempt(p.attempts,head)).toMatchObject({kind:"skill",state:"returned"});
  expect(screen.getByText(/原流程明确返回待人工审批/)).toBeVisible();expect(screen.queryByRole("button",{name:confirmLabel})).toBeNull();
  expect(claimGoalFirstStartAttempt(p.attempts,head,"ordinary")).toBe(false);expect(claimGoalFirstStartAttempt(p.attempts,head,"memory")).toBe(false);
 });
 it("无原生候选入口、当前原Task条件不匹配或已观察工作流不业务读取",async()=>{
  native.mockReturnValue(false);const p=props(),ui=render(<PreparedTaskManualSkillStartPanel {...p}/>);expect(available).not.toHaveBeenCalled();
  native.mockReturnValue(true);available.mockResolvedValue(false);ui.rerender(<PreparedTaskManualSkillStartPanel {...p}/>);await waitFor(()=>expect(available).toHaveBeenCalledTimes(1));
  expect(screen.queryByRole("button",{name:listLabel})).toBeNull();expect(list).not.toHaveBeenCalled();
  available.mockResolvedValue(true);
  for(const bad of [{...p,workflowObserved:true},{...p,fresh:false},{...p,task:{...p.task,revision:3}},{...p,task:{...p.task,workflow_binding:{...p.task.workflow_binding!,attached:true}}},{...p,task:{...p.task,workflow_binding:{...p.task.workflow_binding!,max_model_requests:0}}},{...p,task:{...p.task,workflow_binding:{...p.task.workflow_binding!,goal_sequence_digest:sha("f")}}},{...p,task:{...p.task,workflow_binding:{...p.task.workflow_binding!,recurring_series_id:"series"}}}]){ui.rerender(<PreparedTaskManualSkillStartPanel {...bad}/>);expect(screen.queryByRole("button",{name:listLabel})).toBeNull();}
  expect(list).not.toHaveBeenCalled();expect(preview).not.toHaveBeenCalled();expect(confirm).not.toHaveBeenCalled();
 });
 it("拒重复、未知/敏感字段或格式错误的目录；空筛选不默认任何技能",async()=>{
  render(<PreparedTaskManualSkillStartPanel {...props()}/>);await screen.findByRole("button",{name:listLabel});
  for(const bad of [[skills[0],skills[0]],[{...skills[0],body:"untrusted"}],[{...skills[0],disabled:"false"}],[{...skills[0],name:"../escape"}],null]){
   list.mockResolvedValueOnce(bad);await act(async()=>fireEvent.click(btn(listLabel)));expect(screen.getByRole("alert")).toHaveTextContent("未能核对");expect(screen.queryByLabelText("本次选择的技能")).toBeNull();
  }
  list.mockResolvedValueOnce(skills.slice(2));await act(async()=>fireEvent.click(btn(listLabel)));expect(screen.getByText("未发现符合目录筛选的候选。")).toBeVisible();expect(btn(previewLabel)).toBeDisabled();expect(preview).not.toHaveBeenCalled();expect(confirm).not.toHaveBeenCalled();
 });
 it("未显示的旧全局描述允许长、多行或方向格式字符，无关项不阻原候选",async()=>{
  const legacy="Legacy guidance \u202e\n"+"长".repeat(5000);
  list.mockResolvedValueOnce([...skills,{name:"legacy-global",scope:"external",manual_only:true,disabled:false,description:legacy}]);
  render(<PreparedTaskManualSkillStartPanel {...props()}/>);await listThenChoose();
  expect(screen.getByRole("option",{name})).toBeVisible();expect(screen.queryByRole("option",{name:"legacy-global"})).toBeNull();
  expect(screen.queryByText(/Legacy guidance/)).toBeNull();
  await act(async()=>fireEvent.click(btn(previewLabel)));expect(await screen.findByRole("region",{name:region})).toBeVisible();
  expect(preview).toHaveBeenCalledWith(req);expect(confirm).not.toHaveBeenCalled();
 });
 it("同原精确预览身份和真实包/模型边界不能被伪造; 切换候选清掉两项同意",async()=>{
  render(<PreparedTaskManualSkillStartPanel {...props()}/>);await listThenChoose();
  const changes=[{task_id:"task_2_"+"c".repeat(22)},{workspace_hash:sha("f")},{prepared_revision:3},{definition_revision:2},{workflow_id:"wf_wrong"},{name:other},
   {reviewed_task_revision:2},{reviewed_plan_digest:sha("f")},{definition_sha256:sha("f")},{config_fingerprint:sha("f")},{acceptance_digest:sha("f")},{max_model_requests:8},
   {package_files:2},{package_bytes:0},{package_bytes:65537},{package_digest:"wrong"},{skill_sha256:"wrong"},{content_digest:"wrong"},{source_digest:"wrong"},{review_digest:"wrong"},{review_only:false},
   {provider_origin:"https://user:pass@example.invalid"},{provider_admission:"required"},{provider_protocol:"unknown"},{max_input_tokens:0},{max_output_tokens:0},{max_wall_time:"0s"},{body:"hidden raw text"}];
  for(const patch of changes){preview.mockResolvedValueOnce({...review,...patch} as PreparedTaskSkillStartReview);await act(async()=>fireEvent.click(btn(previewLabel)));expect(screen.getByRole("alert")).toHaveTextContent("未能核对");expect(screen.queryByRole("region",{name:region})).toBeNull();}
  await act(async()=>fireEvent.click(btn(previewLabel)));await screen.findByRole("region",{name:region});agree();choose(other);expect(screen.queryByRole("region",{name:region})).toBeNull();
  preview.mockResolvedValueOnce({...review,name:other});await act(async()=>fireEvent.click(btn(previewLabel)));await screen.findByRole("region",{name:region});expect(skillConsent()).not.toBeChecked();expect(modelConsent()).not.toBeChecked();expect(btn(confirmLabel)).toBeDisabled();expect(confirm).not.toHaveBeenCalled();
 });
 it("在途预览应随换号/原Task或当前性失效；不自动读或启动",async()=>{
  const p=props(),delay=deferred<PreparedTaskSkillStartReview>();preview.mockReturnValueOnce(delay.promise);const ui=render(<PreparedTaskManualSkillStartPanel {...p}/>);
  await listThenChoose();await act(async()=>fireEvent.click(btn(previewLabel)));choose(other);choose(name);
  await act(async()=>delay.settle(review));expect(screen.queryByRole("region",{name:region})).toBeNull();
  const second=deferred<PreparedTaskSkillStartReview>();preview.mockReturnValueOnce(second.promise);await act(async()=>fireEvent.click(btn(previewLabel)));
  ui.rerender(<PreparedTaskManualSkillStartPanel {...p} fresh={false}/>);ui.rerender(<PreparedTaskManualSkillStartPanel {...p}/>);
  await act(async()=>second.settle(review));await screen.findByRole("button",{name:listLabel});
  expect(screen.queryByRole("region",{name:region})).toBeNull();expect(list).toHaveBeenCalledTimes(1);expect(preview).toHaveBeenCalledTimes(2);expect(confirm).not.toHaveBeenCalled();
 });
 it.each(["ordinary","memory"] as const)("另一种已领取的原首启(%s)不允许第二次带技能启动",async kind=>{
  const p=props();render(<PreparedTaskManualSkillStartPanel {...p}/>);await show();agree();
  expect(claimGoalFirstStartAttempt(p.attempts,head,kind)).toBe(true);await act(async()=>fireEvent.click(btn(confirmLabel)));
  expect(confirm).not.toHaveBeenCalled();expect(findGoalFirstStartAttempt(p.attempts,head)?.kind).toBe(kind);
 });
 it.each(["unknown","wrong-ack","transport"] as const)("原首启%s跨卸载保留原owner，不能普通fallback或再发",async mode=>{
  const p=props(),d=deferred<NativePreparedTaskSkillStartAck>();
  if(mode==="transport")confirm.mockRejectedValueOnce(Error("secret detail"));else confirm.mockReturnValueOnce(d.promise);
  const ui=render(<PreparedTaskManualSkillStartPanel {...p}/>);await show();agree();await act(async()=>fireEvent.click(btn(confirmLabel)));
  expect(confirm).toHaveBeenCalledTimes(1);expect(claimGoalFirstStartAttempt(p.attempts,head,"ordinary")).toBe(false);
  ui.unmount();
  if(mode!=="transport")await act(async()=>d.settle(mode==="unknown"?{...ack,status:"unconfirmed",error_code:"manual_skill_first_dispatch_unconfirmed"}:{...ack,package_digest:sha("f")}));
  expect(findGoalFirstStartAttempt(p.attempts,head)?.state).toBe("unconfirmed");
  render(<PreparedTaskManualSkillStartPanel {...props(p.attempts)}/>);await screen.findByText(/原首次启动回执尚未核实/);
  expect(screen.queryByRole("button",{name:listLabel})).toBeNull();expect(screen.queryByRole("button",{name:confirmLabel})).toBeNull();
  expect(list).toHaveBeenCalledTimes(1);expect(preview).toHaveBeenCalledTimes(1);expect(confirm).toHaveBeenCalledTimes(1);expect(screen.queryByText("secret detail")).toBeNull();
 });
 it("记录上限不新读取或发送，不能淘汰旧记录",async()=>{
  const p=props();for(let i=0;i<goalFirstStartAttemptLimit;i++)p.attempts.set(String(i),{...head,workflowId:String(i),kind:"memory",state:"unconfirmed"});
  render(<PreparedTaskManualSkillStartPanel {...p}/>);await screen.findByRole("alert");expect(screen.queryByRole("button",{name:listLabel})).toBeNull();
  expect(p.attempts.size).toBe(goalFirstStartAttemptLimit);expect(list).not.toHaveBeenCalled();expect(preview).not.toHaveBeenCalled();expect(confirm).not.toHaveBeenCalled();
 });
});
