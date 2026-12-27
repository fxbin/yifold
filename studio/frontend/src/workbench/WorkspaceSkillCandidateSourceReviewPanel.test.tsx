import {act,fireEvent,render,screen,waitFor,within} from "@testing-library/react";
import {beforeEach,describe,expect,it,vi} from "vitest";
import {desktop} from "../desktop/client";
import type {WorkspaceSkillCandidateReview,WorkspaceSkillCandidateSourceReview} from "../desktop/types";
import WorkspaceSkillCandidateReviewPanel from "./WorkspaceSkillCandidateReviewPanel";

vi.mock("../desktop/client",()=>({desktop:{
 nativeWorkspaceSkillCandidateReviewAvailable:vi.fn(()=>true),workspaceSkillCandidateReviewAvailable:vi.fn(async()=>true),reviewWorkspaceSkillCandidateNative:vi.fn(),
 nativeWorkspaceSkillCandidateSourceReviewAvailable:vi.fn(()=>true),workspaceSkillCandidateSourceReviewAvailable:vi.fn(async()=>true),reviewWorkspaceSkillCandidateSourceNative:vi.fn(),
 nativeWorkspaceSkillCandidateInstallAvailable:vi.fn(()=>true),workspaceSkillCandidateInstallAvailable:vi.fn(async()=>true),installWorkspaceSkillCandidateDisabledNative:vi.fn(),readWorkspaceSkillCandidateInstallNative:vi.fn(),
 installSkill:vi.fn(),setSkillEnabled:vi.fn(),listSkills:vi.fn()
}}));
const review=vi.mocked(desktop.reviewWorkspaceSkillCandidateNative),source=vi.mocked(desktop.reviewWorkspaceSkillCandidateSourceNative),native=vi.mocked(desktop.nativeWorkspaceSkillCandidateSourceReviewAvailable),available=vi.mocked(desktop.workspaceSkillCandidateSourceReviewAvailable);
const W="/tmp/isolated-b68",W2="/tmp/isolated-b68-b",name="source-candidate",other="other-candidate",d=(c:string)=>"sha256:"+c.repeat(64),id=(p:string,n:number,c:string)=>p+"_"+n+"_"+c.repeat(22);
const tid=id("task",1,"a"),otherTask=id("task",2,"b"),worker=id("run",1,"a"),program=id("run",2,"b"),reviewRun=id("run",3,"c"),criterion="fixed-check",revision=4;
const candidate:WorkspaceSkillCandidateReview={workspace_hash:d("a"),name,package_digest:d("b"),package_files:1,package_bytes:301,review_only:true};
const proof:WorkspaceSkillCandidateSourceReview={
 ...candidate,package_files:1,source:{workspace_hash:candidate.workspace_hash,task_id:tid,task_revision:revision,criterion_id:criterion,review_run_id:reviewRun,review_sequence:12,review_event_hash:"1".repeat(64),acceptance_digest:d("c"),evidence_sha256:d("d")},
 worker_run_id:worker,program_run_id:program,program_evidence_sha256:d("e"),check_ids:["check-a","check_b"],skill_sha256:d("f"),worker_patch_sequence:6,worker_patch_event_hash:"2".repeat(64),review_read_sequence:4,review_read_event_hash:"3".repeat(64)
};
const q={workspace:W,workspace_hash:candidate.workspace_hash,name,package_digest:candidate.package_digest,package_files:1,package_bytes:301,source_task_id:tid,source_task_revision:revision,source_criterion_id:criterion};
const label="核对当前候选与原验收证据（只读）",panelName="原已验收技能来源核对",resultName="本次候选原验收来源证据";
const panel=()=>screen.getByRole("region",{name:panelName}),button=()=>within(panel()).getByRole("button",{name:label});
const field=(label:string)=>within(panel()).getByLabelText(label);
const fill=(label:string,value:string)=>fireEvent.change(field(label),{target:{value}});
async function click(){await act(async()=>fireEvent.click(button()));}
async function reviewCandidate(value=name){fireEvent.change(await screen.findByLabelText("候选技能名称"),{target:{value}});await act(async()=>fireEvent.click(screen.getByRole("button",{name:"核对候选内容身份（只读）"})));await screen.findByRole("region",{name:"本次候选内容核对结果"});}
async function fillProof(){await screen.findByRole("region",{name:panelName});fill("原已验收任务编号",tid);fill("原任务验收修订",String(revision));fill("原验收标准编号",criterion);}
const shown=()=>screen.queryByRole("region",{name:resultName});
function deferred<T>(){let resolve!:(value:T)=>void;const promise=new Promise<T>(r=>resolve=r);return {promise,resolve};}
beforeEach(()=>{vi.resetAllMocks();vi.mocked(desktop.nativeWorkspaceSkillCandidateReviewAvailable).mockReturnValue(true);vi.mocked(desktop.workspaceSkillCandidateReviewAvailable).mockResolvedValue(true);native.mockReturnValue(true);available.mockResolvedValue(true);review.mockResolvedValue(candidate);source.mockResolvedValue(proof);vi.mocked(desktop.nativeWorkspaceSkillCandidateInstallAvailable).mockReturnValue(true);vi.mocked(desktop.workspaceSkillCandidateInstallAvailable).mockResolvedValue(true);});
describe("当前单文件候选的明确原验收来源核对",()=>{
 it("先手动取得当前精确候选，再手工原任务三字段才可单次精确9字段读取；只显示来源证据，不自动采用或证明效果",async()=>{
  render(<WorkspaceSkillCandidateReviewPanel workspace={W}/>);expect(screen.queryByRole("region",{name:panelName})).toBeNull();expect(source).not.toHaveBeenCalled();expect(available).not.toHaveBeenCalled();
  await reviewCandidate();await screen.findByRole("region",{name:panelName});for(const f of ["原已验收任务编号","原任务验收修订","原验收标准编号"])expect(field(f)).toHaveValue("");expect(button()).toBeDisabled();
  await fillProof();expect(button()).toBeEnabled();expect(source).not.toHaveBeenCalled();
  const p=deferred<WorkspaceSkillCandidateSourceReview>();source.mockReturnValueOnce(p.promise);await click();fireEvent.click(button());expect(source).toHaveBeenCalledTimes(1);expect(source).toHaveBeenCalledWith(q);await act(async()=>p.resolve(proof));
  const result=await screen.findByRole("region",{name:resultName});for(const text of [tid,criterion,worker,program,reviewRun,"check-a","check_b",proof.skill_sha256,proof.package_digest,"原文件同字节曾由独立审查完整读取","原选中标准及固定程序检查通过并人工验收","不证明候选本身已单独通过行为测试、实际有效、有收益或未来安全"])expect(result).toHaveTextContent(text);
  expect(desktop.installWorkspaceSkillCandidateDisabledNative).not.toHaveBeenCalled();expect(desktop.readWorkspaceSkillCandidateInstallNative).not.toHaveBeenCalled();expect(desktop.installSkill).not.toHaveBeenCalled();expect(desktop.listSkills).not.toHaveBeenCalled();expect(desktop.setSkillEnabled).not.toHaveBeenCalled();
 });
 it("原任务/修订/标准不接受路径、空白、浮点、超过安全整数和其他非法输入，不自动搜索",async()=>{
  render(<WorkspaceSkillCandidateReviewPanel workspace={W}/>);await reviewCandidate();await fillProof();
  for(const v of ["../task","",tid+" "," "+tid,"run_1_aaaaaaaaaaaaaaaaaaaaaa"]){fill("原已验收任务编号",v);expect(button()).toBeDisabled();}
  fill("原已验收任务编号",tid);
  for(const v of ["0","04","-1","1.2","1e2","9007199254740992"," "]){fill("原任务验收修订",v);expect(button()).toBeDisabled();}
  fill("原任务验收修订",String(revision));
  for(const v of ["../criterion","A B","",criterion+" ","_first","x".repeat(65)]){fill("原验收标准编号",v);expect(button()).toBeDisabled();}
  fill("原验收标准编号",criterion);expect(button()).toBeEnabled();expect(source).not.toHaveBeenCalled();expect(desktop.listSkills).not.toHaveBeenCalled();
 });
 it("不接受同名不同候选、错原任务/修订/标准/工作区、错proof/run/sequence/checkIDs、秘密字段及未核验结果；失败不阻断独立安装入口",async()=>{
  render(<WorkspaceSkillCandidateReviewPanel workspace={W}/>);await reviewCandidate();await fillProof();
  const bad:unknown[]=[null,{...proof,review_only:false},{...proof,name:other},{...proof,package_digest:d("8")},{...proof,package_bytes:302},{...proof,package_files:2},{...proof,workspace_hash:d("8")},
    {...proof,source:{...proof.source,task_id:otherTask}},{...proof,source:{...proof.source,task_revision:5}},{...proof,source:{...proof.source,criterion_id:"wrong"}},{...proof,source:{...proof.source,workspace_hash:d("8")}},{...proof,source:{...proof.source,statement:"private source"}},
    {...proof,worker_run_id:reviewRun},{...proof,program_run_id:"bad"},{...proof,program_evidence_sha256:d("0")},{...proof,skill_sha256:"f".repeat(64)},{...proof,worker_patch_sequence:0},{...proof,review_read_sequence:12},
    {...proof,review_read_event_hash:proof.source.review_event_hash},{...proof,worker_patch_event_hash:"0".repeat(64)},{...proof,check_ids:[]},{...proof,check_ids:["a","a"]},{...proof,check_ids:["bad/check"]},{...proof,check_ids:Array.from({length:33},(_,i)=>"check"+i)},{...proof,raw_path:"private local path"}];
  const getter=vi.fn(()=>proof.source),accessor={...proof};Object.defineProperty(accessor,"source",{get:getter,enumerable:true});bad.push(accessor);
  for(const value of bad){source.mockResolvedValueOnce(value as WorkspaceSkillCandidateSourceReview);await click();expect(within(panel()).getByRole("alert")).toHaveTextContent("不代表原任务未验收、候选无效或已获授权");expect(shown()).toBeNull();}
  source.mockRejectedValueOnce(Error("private local path"));await click();expect(screen.queryByText("private local path")).toBeNull();expect(getter).not.toHaveBeenCalled();expect(source).toHaveBeenCalledTimes(bad.length+1);
  expect(screen.getByRole("checkbox",{name:"明确允许将上面这一个原摘要候选安装到当前工作区且保持停用"})).not.toBeChecked();
  await click();expect(shown()).toBeVisible();expect(desktop.installWorkspaceSkillCandidateDisabledNative).not.toHaveBeenCalled();
 });
 it("原任务输入 A→B→A 与原候选重核对同身份均同步作废旧结果及迟到回执",async()=>{
  render(<WorkspaceSkillCandidateReviewPanel workspace={W}/>);await reviewCandidate();await fillProof();
  const p=deferred<WorkspaceSkillCandidateSourceReview>();source.mockReturnValueOnce(p.promise);await click();fill("原已验收任务编号",otherTask);fill("原已验收任务编号",tid);await act(async()=>p.resolve(proof));expect(shown()).toBeNull();
  await click();expect(shown()).toBeVisible();fill("原验收标准编号","new");expect(shown()).toBeNull();fill("原验收标准编号",criterion);
  const p2=deferred<WorkspaceSkillCandidateSourceReview>();source.mockReturnValueOnce(p2.promise);await click();await reviewCandidate();await screen.findByRole("region",{name:panelName});expect(field("原已验收任务编号")).toHaveValue("");await act(async()=>p2.resolve(proof));expect(shown()).toBeNull();
 });
 it("工作区/候选名 A→B→A、旧宿主及多文件候选无法泄露旧证据；仍显示普通候选核对",async()=>{
  const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={W}/>);await reviewCandidate();await fillProof();const p=deferred<WorkspaceSkillCandidateSourceReview>();source.mockReturnValueOnce(p.promise);await click();
  ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={W2}/>);await screen.findByLabelText("候选技能名称");ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={W}/>);await reviewCandidate();
  await act(async()=>p.resolve(proof));expect(shown()).toBeNull();expect(field("原已验收任务编号")).toHaveValue("");
  const q=deferred<WorkspaceSkillCandidateSourceReview>();source.mockReturnValueOnce(q.promise);await fillProof();await click();fireEvent.change(screen.getByLabelText("候选技能名称"),{target:{value:other}});await reviewCandidate();await act(async()=>q.resolve(proof));expect(shown()).toBeNull();
  review.mockResolvedValueOnce({...candidate,package_files:2});await reviewCandidate();expect(screen.queryByRole("region",{name:panelName})).toBeNull();
  native.mockReturnValue(false);await reviewCandidate();expect(screen.queryByRole("region",{name:panelName})).toBeNull();
  native.mockReturnValue(true);available.mockResolvedValue(false);await reviewCandidate();await waitFor(()=>expect(available).toHaveBeenCalled());expect(screen.queryByRole("region",{name:panelName})).toBeNull();expect(screen.getByRole("region",{name:"本次候选内容核对结果"})).toBeVisible();
 });
});
