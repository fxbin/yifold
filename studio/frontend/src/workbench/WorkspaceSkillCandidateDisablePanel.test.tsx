import {act,fireEvent,render,screen,waitFor,within} from "@testing-library/react";
import {beforeEach,describe,expect,it,vi} from "vitest";
import {desktop} from "../desktop/client";
import type {WorkspaceSkillCandidateReview,NativeWorkspaceSkillCandidateInstallAck,NativeWorkspaceSkillCandidateEnableAck,NativeWorkspaceSkillCandidateDisableAck,WorkspaceSkillCandidateInstallObservation} from "../desktop/types";
import WorkspaceSkillCandidateReviewPanel from "./WorkspaceSkillCandidateReviewPanel";

vi.mock("../desktop/client",()=>({desktop:{
 nativeWorkspaceSkillCandidateReviewAvailable:vi.fn(()=>true),workspaceSkillCandidateReviewAvailable:vi.fn(async()=>true),reviewWorkspaceSkillCandidateNative:vi.fn(),
 nativeWorkspaceSkillCandidateInstallAvailable:vi.fn(()=>true),workspaceSkillCandidateInstallAvailable:vi.fn(async()=>true),installWorkspaceSkillCandidateDisabledNative:vi.fn(),readWorkspaceSkillCandidateInstallNative:vi.fn(),
 nativeWorkspaceSkillCandidateEnableAvailable:vi.fn(()=>true),workspaceSkillCandidateEnableAvailable:vi.fn(async()=>true),enableWorkspaceSkillCandidateNative:vi.fn(),
 nativeWorkspaceSkillCandidateDisableAvailable:vi.fn(()=>true),workspaceSkillCandidateDisableAvailable:vi.fn(async()=>true),disableWorkspaceSkillCandidateNative:vi.fn(),
 installSkill:vi.fn(),setSkillEnabled:vi.fn(),removeSkill:vi.fn(),listSkills:vi.fn()
}}));
const d=(c:string)=>"sha256:"+c.repeat(64),hash=d("1"),digest=d("2"),name="candidate-query",other="different-candidate";
const proof:WorkspaceSkillCandidateReview={workspace_hash:hash,name,package_digest:digest,package_files:3,package_bytes:301,review_only:true};
const installed:NativeWorkspaceSkillCandidateInstallAck={status:"installed_disabled",workspace_hash:hash,name,package_digest:digest,package_files:3,package_bytes:301};
const ack:NativeWorkspaceSkillCandidateDisableAck={...installed,status:"disabled"};
const ackEnable:NativeWorkspaceSkillCandidateEnableAck={...installed,status:"enabled"};
const unknown:NativeWorkspaceSkillCandidateDisableAck={...ack,status:"unconfirmed",error_code:"workspace_skill_candidate_disable_unconfirmed"};
const present:WorkspaceSkillCandidateInstallObservation={...installed,status:"present",enabled:true};
const absent:WorkspaceSkillCandidateInstallObservation={status:"unconfirmed",workspace_hash:hash,name,package_digest:digest};
const review=vi.mocked(desktop.reviewWorkspaceSkillCandidateNative),install=vi.mocked(desktop.installWorkspaceSkillCandidateDisabledNative),enable=vi.mocked(desktop.enableWorkspaceSkillCandidateNative),disable=vi.mocked(desktop.disableWorkspaceSkillCandidateNative),read=vi.mocked(desktop.readWorkspaceSkillCandidateInstallNative);
const guard=vi.mocked(desktop.nativeWorkspaceSkillCandidateDisableAvailable),available=vi.mocked(desktop.workspaceSkillCandidateDisableAvailable);
const W=(n:number)=>"/tmp/synthetic-b69-"+n;
const panel=()=>screen.getByRole("region",{name:"单独明确启用已核技能"});
const disableRegion=()=>screen.getByRole("region",{name:"单独明确停用已核技能"});
const disableLabel="确认停用本次原技能",consentLabel="明确允许停用当前已核启用且摘要完全相同的这一个原技能",manualLabel="手工输入原证明（重启恢复或另核）",manualReadLabel="明确冷读手工原证明（只读）";
const button=()=>within(disableRegion()).getByRole("button",{name:disableLabel}),box=()=>within(disableRegion()).getByRole("checkbox",{name:consentLabel});
const noDisable=()=>expect(screen.queryByRole("button",{name:disableLabel})).toBeNull();
const qRead=(workspace:string)=>({workspace,workspace_hash:hash,name,package_digest:digest});
const qDisable=(workspace:string)=>({...qRead(workspace),package_files:3,package_bytes:301,allow_disable:true});
function deferred<T>(){let resolve!:(v:T)=>void;const promise=new Promise<T>(r=>resolve=r);return {promise,resolve};}
async function click(label:string){await act(async()=>fireEvent.click(screen.getByRole("button",{name:label}))); }
async function openManual(){await screen.findByRole("button",{name:manualLabel});await click(manualLabel);}
function fill(label:string,value:string){fireEvent.change(within(panel()).getByLabelText(label),{target:{value}});}
async function manualInputs(){await openManual();fill("原回执工作区摘要",hash);fill("原回执技能名称",name);fill("原回执完整包摘要",digest);}
async function manualRead(){await click(manualReadLabel);}
async function consentAndDisable(){fireEvent.click(box());await click(disableLabel);}
async function beginInstall(){
 fireEvent.change(await screen.findByLabelText("候选技能名称"),{target:{value:name}});await click("核对候选内容身份（只读）");await screen.findByRole("region",{name:"本次候选内容核对结果"});
 fireEvent.click(screen.getByRole("checkbox",{name:"明确允许将上面这一个原摘要候选安装到当前工作区且保持停用"}));await click("确认停用安装本次候选");
}
beforeEach(()=>{vi.resetAllMocks();vi.mocked(desktop.nativeWorkspaceSkillCandidateReviewAvailable).mockReturnValue(true);vi.mocked(desktop.workspaceSkillCandidateReviewAvailable).mockResolvedValue(true);
 vi.mocked(desktop.nativeWorkspaceSkillCandidateInstallAvailable).mockReturnValue(true);vi.mocked(desktop.workspaceSkillCandidateInstallAvailable).mockResolvedValue(true);
 vi.mocked(desktop.nativeWorkspaceSkillCandidateEnableAvailable).mockReturnValue(true);vi.mocked(desktop.workspaceSkillCandidateEnableAvailable).mockResolvedValue(true);
 guard.mockReturnValue(true);available.mockResolvedValue(true);review.mockResolvedValue(proof);install.mockResolvedValue(installed);enable.mockResolvedValue(ackEnable);disable.mockResolvedValue(ack);read.mockResolvedValue(present);});
describe("对当前明确冷读已启用原包的独立停用",()=>{
 it("手工三字段无默认、明确q4当前启用才显示默认未批准的停用，exact7一次提交后旧当前观察清空，直接回执历史且不停止旧运行",async()=>{
  render(<WorkspaceSkillCandidateReviewPanel workspace={W(1)}/>);await manualInputs();noDisable();expect(read).not.toHaveBeenCalled();expect(disable).not.toHaveBeenCalled();
  await manualRead();expect(read).toHaveBeenCalledWith(qRead(W(1)));expect(box()).not.toBeChecked();expect(button()).toBeDisabled();expect(screen.queryByRole("button",{name:"确认启用本次原技能"})).toBeNull();
  expect(disableRegion()).toHaveTextContent("不删除包，不停止、取消或撤回已经启动的运行及已加载的历史内容");
  fireEvent.click(box());expect(disable).not.toHaveBeenCalled();await click(disableLabel);expect(disable).toHaveBeenCalledTimes(1);expect(disable).toHaveBeenCalledWith(qDisable(W(1)));
  expect(disableRegion()).toHaveTextContent("原直接回执确认已停用（历史事实，非当前状态）");expect(screen.queryByRole("region",{name:"手工原技能证明当前事实"})).toBeNull();expect(read).toHaveBeenCalledTimes(1);noDisable();
  expect(enable).not.toHaveBeenCalled();expect(install).not.toHaveBeenCalled();expect(desktop.setSkillEnabled).not.toHaveBeenCalled();expect(desktop.removeSkill).not.toHaveBeenCalled();expect(desktop.listSkills).not.toHaveBeenCalled();
 });
 it("原安装→明确启用之后不自动停用；必须另外原cold true及独立同意，原停用不重复也不自动再启用",async()=>{
  render(<WorkspaceSkillCandidateReviewPanel workspace={W(2)}/>);await beginInstall();noDisable();expect(read).not.toHaveBeenCalled();
  read.mockResolvedValueOnce({...present,enabled:false});await click("手动核对原安装证明的当前状态（只读）");noDisable();fireEvent.click(screen.getByRole("checkbox",{name:"明确允许启用当前已核停用且摘要完全相同的这一个原技能"}));await click("确认启用本次原技能");
  noDisable();expect(read).toHaveBeenCalledTimes(1);expect(disable).not.toHaveBeenCalled();await click("手动核对原安装证明的当前状态（只读）");expect(box()).not.toBeChecked();await consentAndDisable();expect(disable).toHaveBeenCalledWith(qDisable(W(2)));
  expect(screen.queryByRole("region",{name:"原候选安装当前核对结果"})).toBeNull();expect(read).toHaveBeenCalledTimes(2);expect(enable).toHaveBeenCalledTimes(1);
  read.mockResolvedValueOnce({...present,enabled:false});await click("手动核对原安装证明的当前状态（只读）");noDisable();expect(screen.queryByRole("button",{name:"确认启用本次原技能"})).toBeNull();expect(disable).toHaveBeenCalledTimes(1);
 });
 it("当前已停用、unknown、错scope和畸形观察不能停用；改原输入A→B→A清同意",async()=>{
  render(<WorkspaceSkillCandidateReviewPanel workspace={W(3)}/>);await manualInputs();
  for(const bad of [{...present,enabled:false},absent,{...present,workspace_hash:d("3")},{...present,name:other},{...present,package_files:0},{...present,enabled:"true"},{...present,source:"private"}]){read.mockResolvedValueOnce(bad as WorkspaceSkillCandidateInstallObservation);await manualRead();noDisable();expect(disable).not.toHaveBeenCalled();}
  await manualRead();fireEvent.click(box());fill("原回执完整包摘要",d("3"));fill("原回执完整包摘要",digest);noDisable();await manualRead();expect(box()).not.toBeChecked();expect(button()).toBeDisabled();expect(disable).not.toHaveBeenCalled();
 });
 it("unknown/坏回执跨workspace和卸载可手选原停用证明仅填三字段；冷读仍启用不解原未知",async()=>{
  disable.mockResolvedValueOnce(unknown);const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={W(4)}/>);await manualInputs();await manualRead();await consentAndDisable();expect(disableRegion()).toHaveTextContent("原停用回执尚未核实");
  ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={W(5)}/>);await openManual();expect(within(panel()).queryByRole("combobox",{name:"选择本应用会话原停用证明"})).toBeNull();
  ui.unmount();render(<WorkspaceSkillCandidateReviewPanel workspace={W(4)}/>);await openManual();const select=within(panel()).getByRole("combobox",{name:"选择本应用会话原停用证明"}) as HTMLSelectElement;expect(select.value).toBe("");const n=read.mock.calls.length;fireEvent.change(select,{target:{value:select.options[1].value}});expect(read).toHaveBeenCalledTimes(n);noDisable();await manualRead();noDisable();expect(disable).toHaveBeenCalledTimes(1);expect(disableRegion()).toHaveTextContent("不得重复停用");
 });
 it("迟到cold和停用A→B→A不中继成功，原unknown同步账防重派，工作区hash漂移不认同一回执",async()=>{
  render(<WorkspaceSkillCandidateReviewPanel workspace={W(6)}/>);await manualInputs();const p=deferred<WorkspaceSkillCandidateInstallObservation>();read.mockReturnValueOnce(p.promise);await manualRead();fill("原回执技能名称",other);fill("原回执技能名称",name);await act(async()=>p.resolve(present));noDisable();
  await manualRead();const a=deferred<NativeWorkspaceSkillCandidateDisableAck>();disable.mockReturnValueOnce(a.promise);await consentAndDisable();fill("原回执技能名称",other);fill("原回执技能名称",name);await act(async()=>a.resolve(ack));expect(disableRegion()).toHaveTextContent("原停用回执尚未核实");expect(disableRegion()).not.toHaveTextContent("原直接回执确认已停用");
  fill("原回执工作区摘要",d("3"));expect(disableRegion()).toHaveTextContent("输入的工作区摘要与原记录不同");noDisable();expect(disable).toHaveBeenCalledTimes(1);
 });
 it("畸形direct和传输异常仅保原证明，无自动冷读/旧toggle、卸载或重新启用",async()=>{
  for(const [i,bad] of [{...ack,name:other},{...ack,package_files:99},{...ack,error_code:"bad"},{...unknown,error_code:"other"},null].entries()){
   const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={W(10+i)}/>);await manualInputs();await manualRead();disable.mockResolvedValueOnce(bad as NativeWorkspaceSkillCandidateDisableAck);await consentAndDisable();expect(disableRegion()).toHaveTextContent("原停用回执尚未核实");noDisable();ui.unmount();
  }
  render(<WorkspaceSkillCandidateReviewPanel workspace={W(20)}/>);await manualInputs();await manualRead();disable.mockRejectedValueOnce(Error("private local path"));await consentAndDisable();expect(disableRegion()).toHaveTextContent("尚未核实");expect(screen.queryByText("private local path")).toBeNull();expect(disable).toHaveBeenCalledTimes(6);expect(read).toHaveBeenCalledTimes(6);expect(enable).not.toHaveBeenCalled();expect(desktop.setSkillEnabled).not.toHaveBeenCalled();expect(desktop.removeSkill).not.toHaveBeenCalled();
 });
 it("旧宿主或实际新能力不可用不显示停用，旧启用仍可；仅停用能力可用亦能独立原证明冷读",async()=>{
  guard.mockReturnValue(false);const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={W(30)}/>);await manualInputs();await manualRead();noDisable();expect(available).not.toHaveBeenCalled();
  guard.mockReturnValue(true);available.mockResolvedValue(false);ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={W(31)}/>);await manualInputs();await manualRead();noDisable();
  available.mockResolvedValue(true);vi.mocked(desktop.nativeWorkspaceSkillCandidateEnableAvailable).mockReturnValue(false);await act(async()=>{ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={W(32)}/>);});await manualInputs();await manualRead();await waitFor(()=>expect(button()).toBeDisabled());expect(screen.queryByRole("button",{name:"确认启用本次原技能"})).toBeNull();expect(disable).not.toHaveBeenCalled();
 });
});
