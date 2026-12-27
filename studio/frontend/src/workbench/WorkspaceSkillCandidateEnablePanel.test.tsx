import {act,fireEvent,render,screen,waitFor,within} from "@testing-library/react";
import {beforeEach,describe,expect,it,vi} from "vitest";
import {desktop} from "../desktop/client";
import type {WorkspaceSkillCandidateReview,NativeWorkspaceSkillCandidateInstallAck,NativeWorkspaceSkillCandidateEnableAck,WorkspaceSkillCandidateInstallObservation} from "../desktop/types";
import WorkspaceSkillCandidateReviewPanel from "./WorkspaceSkillCandidateReviewPanel";

vi.mock("../desktop/client",()=>({desktop:{
 nativeWorkspaceSkillCandidateReviewAvailable:vi.fn(()=>true),workspaceSkillCandidateReviewAvailable:vi.fn(async()=>true),reviewWorkspaceSkillCandidateNative:vi.fn(),
 nativeWorkspaceSkillCandidateInstallAvailable:vi.fn(()=>true),workspaceSkillCandidateInstallAvailable:vi.fn(async()=>true),installWorkspaceSkillCandidateDisabledNative:vi.fn(),readWorkspaceSkillCandidateInstallNative:vi.fn(),
 nativeWorkspaceSkillCandidateEnableAvailable:vi.fn(()=>true),workspaceSkillCandidateEnableAvailable:vi.fn(async()=>true),enableWorkspaceSkillCandidateNative:vi.fn(),
 installSkill:vi.fn(),setSkillEnabled:vi.fn(),listSkills:vi.fn()
}}));
const d=(c:string)=>"sha256:"+c.repeat(64),hash=d("1"),digest=d("2"),name="candidate-query";
const proof:WorkspaceSkillCandidateReview={workspace_hash:hash,name,package_digest:digest,package_files:3,package_bytes:301,review_only:true};
const ackInstall:NativeWorkspaceSkillCandidateInstallAck={status:"installed_disabled",workspace_hash:hash,name,package_digest:digest,package_files:3,package_bytes:301};
const ack:NativeWorkspaceSkillCandidateEnableAck={...ackInstall,status:"enabled"};
const unknown:NativeWorkspaceSkillCandidateEnableAck={...ack,status:"unconfirmed",error_code:"workspace_skill_candidate_enable_unconfirmed"};
const present:WorkspaceSkillCandidateInstallObservation={...ackInstall,status:"present",enabled:false};
const absentProof:WorkspaceSkillCandidateInstallObservation={status:"unconfirmed",workspace_hash:hash,name,package_digest:digest};
const review=vi.mocked(desktop.reviewWorkspaceSkillCandidateNative),install=vi.mocked(desktop.installWorkspaceSkillCandidateDisabledNative),enable=vi.mocked(desktop.enableWorkspaceSkillCandidateNative),read=vi.mocked(desktop.readWorkspaceSkillCandidateInstallNative);
const guard=vi.mocked(desktop.nativeWorkspaceSkillCandidateEnableAvailable),available=vi.mocked(desktop.workspaceSkillCandidateEnableAvailable);
const W=(n:number)=>"/tmp/synthetic-b65-"+n;
const region=()=>screen.getByRole("region",{name:"单独明确启用已核技能"});
const enableLabel="确认启用本次原技能",consentLabel="明确允许启用当前已核停用且摘要完全相同的这一个原技能",manualLabel="手工输入原证明（重启恢复或另核）",manualReadLabel="明确冷读手工原证明（只读）";
const button=()=>within(region()).getByRole("button",{name:enableLabel}),box=()=>within(region()).getByRole("checkbox",{name:consentLabel});
const noEnable=()=>expect(screen.queryByRole("button",{name:enableLabel})).toBeNull();
const qRead=(workspace:string)=>({workspace,workspace_hash:hash,name,package_digest:digest});
const qEnable=(workspace:string)=>({...qRead(workspace),package_files:3,package_bytes:301,allow_enable:true});
function deferred<T>(){let resolve!:(r:T)=>void;const promise=new Promise<T>(r=>resolve=r);return {promise,resolve};}
async function click(label:string){await act(async()=>fireEvent.click(screen.getByRole("button",{name:label}))); }
async function beforeInstall(){fireEvent.change(await screen.findByLabelText("候选技能名称"),{target:{value:name}});await click("核对候选内容身份（只读）");await screen.findByRole("region",{name:"本次候选内容核对结果"});
 fireEvent.click(screen.getByRole("checkbox",{name:"明确允许将上面这一个原摘要候选安装到当前工作区且保持停用"}));await click("确认停用安装本次候选");}
async function openManual(){await screen.findByRole("button",{name:manualLabel});await click(manualLabel);}
function fill(label:string,value:string){fireEvent.change(within(region()).getByLabelText(label),{target:{value}});}
async function manualInputs(){await openManual();fill("原回执工作区摘要",hash);fill("原回执技能名称",name);fill("原回执完整包摘要",digest);}
async function manualRead(){await click(manualReadLabel);}
async function consentAndEnable(){fireEvent.click(box());await click(enableLabel);}
beforeEach(()=>{vi.resetAllMocks();vi.mocked(desktop.nativeWorkspaceSkillCandidateReviewAvailable).mockReturnValue(true);vi.mocked(desktop.workspaceSkillCandidateReviewAvailable).mockResolvedValue(true);
 vi.mocked(desktop.nativeWorkspaceSkillCandidateInstallAvailable).mockReturnValue(true);vi.mocked(desktop.workspaceSkillCandidateInstallAvailable).mockResolvedValue(true);
 guard.mockReturnValue(true);available.mockResolvedValue(true);review.mockResolvedValue(proof);install.mockResolvedValue(ackInstall);enable.mockResolvedValue(ack);read.mockResolvedValue(present);});
describe("独立明确启用原精确已停用包",()=>{
 it("原安装成功不自动读/启用，明确原cold确认停用才显示默认未同意的原7字段按钮，直接回执为历史并撤销旧当前观测",async()=>{
  render(<WorkspaceSkillCandidateReviewPanel workspace={W(1)}/>);await beforeInstall();noEnable();expect(read).not.toHaveBeenCalled();expect(enable).not.toHaveBeenCalled();
  await click("手动核对原安装证明的当前状态（只读）");expect(read).toHaveBeenCalledWith(qRead(W(1)));expect(box()).not.toBeChecked();expect(button()).toBeDisabled();
  fireEvent.click(box());expect(enable).not.toHaveBeenCalled();await click(enableLabel);expect(enable).toHaveBeenCalledTimes(1);expect(enable).toHaveBeenCalledWith(qEnable(W(1)));
  expect(region()).toHaveTextContent("原直接回执确认已启用（历史事实，非当前状态）");expect(screen.queryByRole("region",{name:"原候选安装当前核对结果"})).toBeNull();noEnable();
  expect(read).toHaveBeenCalledTimes(1);await click("手动核对原安装证明的当前状态（只读）");noEnable();expect(read).toHaveBeenCalledTimes(2);
  expect(desktop.setSkillEnabled).not.toHaveBeenCalled();expect(desktop.installSkill).not.toHaveBeenCalled();expect(desktop.listSkills).not.toHaveBeenCalled();
 });
 it("手工重启恢复不依赖候选或安装记录，三字段无默认值，明确cold仅原4字段，当前停用才能另行启用",async()=>{
  render(<WorkspaceSkillCandidateReviewPanel workspace={W(2)}/>);await openManual();
  expect(within(region()).getByLabelText("原回执工作区摘要")).toHaveValue("");expect(within(region()).getByLabelText("原回执技能名称")).toHaveValue("");expect(within(region()).getByLabelText("原回执完整包摘要")).toHaveValue("");
  fill("原回执工作区摘要",hash);fill("原回执技能名称","../escape");fill("原回执完整包摘要",digest);
  expect(within(region()).getByRole("button",{name:manualReadLabel})).toBeDisabled();fill("原回执技能名称",name);fill("原回执完整包摘要",d("0"));expect(within(region()).getByRole("button",{name:manualReadLabel})).toBeDisabled();
  fill("原回执完整包摘要",digest);expect(read).not.toHaveBeenCalled();await manualRead();expect(read).toHaveBeenCalledWith(qRead(W(2)));expect(box()).not.toBeChecked();
  await consentAndEnable();expect(enable).toHaveBeenCalledWith(qEnable(W(2)));expect(review).not.toHaveBeenCalled();expect(install).not.toHaveBeenCalled();expect(read).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole("region",{name:"手工原技能证明当前事实"})).toBeNull();expect(region()).toHaveTextContent("历史事实");
 });
 it("已启用、无法核对、畸形状态及错scope绝无启用许可",async()=>{
  render(<WorkspaceSkillCandidateReviewPanel workspace={W(3)}/>);await manualInputs();
  for(const bad of [{...present,enabled:true},absentProof,{...present,workspace_hash:d("3")},{...present,name:"different"},{...present,package_files:0},{...present,enabled:"false"},{...present,raw_path:"secret"},{...absentProof,package_files:3}]){
   read.mockResolvedValueOnce(bad as WorkspaceSkillCandidateInstallObservation);await manualRead();noEnable();expect(enable).not.toHaveBeenCalled();
  }
  await manualRead();expect(button()).toBeDisabled();fireEvent.click(box());fill("原回执完整包摘要",d("4"));fill("原回执完整包摘要",digest);noEnable();
  await manualRead();expect(box()).not.toBeChecked();expect(enable).not.toHaveBeenCalled();
 });
 it("启用unknown与畸形直接回执跨工作区/卸载保留原证据，选原证据只填三字段，无自动冷读，当前停用也不能重复派发",async()=>{
  enable.mockResolvedValueOnce(unknown);const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={W(4)}/>);await manualInputs();await manualRead();await consentAndEnable();expect(region()).toHaveTextContent("原启用回执尚未核实");
  ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={W(5)}/>);await openManual();expect(within(region()).queryByRole("combobox",{name:"选择本应用会话原启用证明"})).toBeNull();
  ui.unmount();render(<WorkspaceSkillCandidateReviewPanel workspace={W(4)}/>);await openManual();const picker=within(region()).getByRole("combobox",{name:"选择本应用会话原启用证明"}) as HTMLSelectElement;
  expect(picker.value).toBe("");const n=read.mock.calls.length;fireEvent.change(picker,{target:{value:picker.options[1].value}});expect(read).toHaveBeenCalledTimes(n);expect(region()).toHaveTextContent("不得重复启用");
  await manualRead();noEnable();expect(enable).toHaveBeenCalledTimes(1);expect(region()).toHaveTextContent("当前已停用");
 });
 it("同名原摘要的工作区hash漂移不认同一回执，迟到A→B→A cold/enable不显示且不重派",async()=>{
  const p=deferred<WorkspaceSkillCandidateInstallObservation>();read.mockReturnValueOnce(p.promise);
  render(<WorkspaceSkillCandidateReviewPanel workspace={W(6)}/>);await manualInputs();await manualRead();fill("原回执技能名称","other");fill("原回执技能名称",name);await act(async()=>p.resolve(present));noEnable();
  await manualRead();const e=deferred<NativeWorkspaceSkillCandidateEnableAck>();enable.mockReturnValueOnce(e.promise);await consentAndEnable();
  fill("原回执技能名称","other");fill("原回执技能名称",name);await act(async()=>e.resolve(ack));expect(region()).toHaveTextContent("尚未核实");expect(region()).not.toHaveTextContent("原直接回执确认已启用");
  fill("原回执工作区摘要",d("3"));expect(region()).toHaveTextContent("输入的工作区摘要与原记录不同");noEnable();expect(enable).toHaveBeenCalledTimes(1);
 });
 it("直接坏回执或异常只保原未知，不新读/不回退",async()=>{
  for(const [i,bad] of [{...ack,name:"wrong"},{...ack,package_files:99},{...ack,error_code:"unexpected"},{...unknown,error_code:"bad"},null].entries()){
   const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={W(10+i)}/>);await manualInputs();await manualRead();enable.mockResolvedValueOnce(bad as NativeWorkspaceSkillCandidateEnableAck);await consentAndEnable();expect(region()).toHaveTextContent("原启用回执尚未核实");noEnable();ui.unmount();
  }
  render(<WorkspaceSkillCandidateReviewPanel workspace={W(20)}/>);await manualInputs();await manualRead();enable.mockRejectedValueOnce(Error("secret path"));await consentAndEnable();expect(region()).toHaveTextContent("尚未核实");expect(screen.queryByText("secret path")).toBeNull();expect(enable).toHaveBeenCalledTimes(6);expect(read).toHaveBeenCalledTimes(6);
 });
 it("旧B64可用、实际启用能力不在时，旧冷读保持只读，绝不调用启用入口",async()=>{
  guard.mockReturnValue(false);const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={W(30)}/>);await beforeInstall();await click("手动核对原安装证明的当前状态（只读）");expect(screen.queryByRole("region",{name:"单独明确启用已核技能"})).toBeNull();
  guard.mockReturnValue(true);available.mockResolvedValue(false);await act(async()=>{ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={W(31)}/>);});await screen.findByLabelText("候选技能名称");await waitFor(()=>expect(available).toHaveBeenCalledTimes(1));expect(screen.queryByRole("region",{name:"单独明确启用已核技能"})).toBeNull();expect(enable).not.toHaveBeenCalled();
 });
});
