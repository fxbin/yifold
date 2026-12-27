import {act,fireEvent,render,screen,waitFor} from "@testing-library/react";
import {beforeEach,describe,expect,it,vi} from "vitest";
import {desktop} from "../desktop/client";
import type {WorkspaceSkillCandidateReview,NativeWorkspaceSkillCandidateInstallAck,WorkspaceSkillCandidateInstallObservation} from "../desktop/types";
import WorkspaceSkillCandidateReviewPanel from "./WorkspaceSkillCandidateReviewPanel";

vi.mock("../desktop/client",()=>({desktop:{
  nativeWorkspaceSkillCandidateReviewAvailable:vi.fn(()=>true),workspaceSkillCandidateReviewAvailable:vi.fn(async()=>true),reviewWorkspaceSkillCandidateNative:vi.fn(),
  nativeWorkspaceSkillCandidateInstallAvailable:vi.fn(()=>true),workspaceSkillCandidateInstallAvailable:vi.fn(async()=>true),installWorkspaceSkillCandidateDisabledNative:vi.fn(),readWorkspaceSkillCandidateInstallNative:vi.fn(),
  installSkill:vi.fn(),setSkillEnabled:vi.fn(),listSkills:vi.fn()
}}));
const inspect=vi.mocked(desktop.reviewWorkspaceSkillCandidateNative),send=vi.mocked(desktop.installWorkspaceSkillCandidateDisabledNative),read=vi.mocked(desktop.readWorkspaceSkillCandidateInstallNative);
const guard=vi.mocked(desktop.nativeWorkspaceSkillCandidateInstallAvailable),available=vi.mocked(desktop.workspaceSkillCandidateInstallAvailable);
const d=(c:string)=>"sha256:"+c.repeat(64),name="independent-candidate",other="another-candidate",hash=d("1"),digest=d("2");
const proof:WorkspaceSkillCandidateReview={workspace_hash:hash,name,package_digest:digest,package_files:3,package_bytes:301,review_only:true};
const ack:NativeWorkspaceSkillCandidateInstallAck={status:"installed_disabled",workspace_hash:hash,name,package_digest:digest,package_files:3,package_bytes:301};
const unknown:NativeWorkspaceSkillCandidateInstallAck={...ack,status:"unconfirmed",error_code:"workspace_skill_candidate_install_unconfirmed"};
const present:WorkspaceSkillCandidateInstallObservation={...ack,status:"present",enabled:false};
const unconfirmed:WorkspaceSkillCandidateInstallObservation={status:"unconfirmed",workspace_hash:hash,name,package_digest:digest};
const W=(n:number)=>"/tmp/isolated-b64-"+n;
const installLabel="确认停用安装本次候选",consentLabel="明确允许将上面这一个原摘要候选安装到当前工作区且保持停用",coldLabel="手动核对原安装证明的当前状态（只读）",selectionLabel="选择原停用安装证明";
const box=()=>screen.getByRole("checkbox",{name:consentLabel}),button=()=>screen.getByRole("button",{name:installLabel}),cold=()=>screen.getByRole("button",{name:coldLabel});
const readRegion=()=>screen.queryByRole("region",{name:"原候选安装当前核对结果"});
function deferred<T>(){let resolve!:(value:T)=>void;const promise=new Promise<T>(r=>resolve=r);return {promise,resolve};}
async function type(v:string){fireEvent.change(await screen.findByLabelText("候选技能名称"),{target:{value:v}});}
async function review(v=name){await type(v);await act(async()=>fireEvent.click(screen.getByRole("button",{name:"核对候选内容身份（只读）"})));await screen.findByRole("region",{name:"本次候选内容核对结果"});}
async function allow(){fireEvent.click(box());}
async function submit(){await allow();await act(async()=>fireEvent.click(button()));}
function originalChoice(){const list=screen.getByRole("combobox",{name:selectionLabel}) as HTMLSelectElement;return {list,value:list.options[1].value};}
function selectOriginal(){const {list,value}=originalChoice();fireEvent.change(list,{target:{value}});}
function expectedInstall(workspace:string){return {workspace,workspace_hash:hash,name,package_digest:digest,package_files:3,package_bytes:301,allow_install_disabled:true};}
function expectedRead(workspace:string){return {workspace,workspace_hash:hash,name,package_digest:digest};}
beforeEach(()=>{vi.resetAllMocks();vi.mocked(desktop.nativeWorkspaceSkillCandidateReviewAvailable).mockReturnValue(true);vi.mocked(desktop.workspaceSkillCandidateReviewAvailable).mockResolvedValue(true);
 guard.mockReturnValue(true);available.mockResolvedValue(true);inspect.mockResolvedValue(proof);send.mockResolvedValue(ack);read.mockResolvedValue(present);});
describe("固定候选内容核对后只有明确停用安装且原证明冷读",()=>{
 it("预览、选择、同意本身均不写；一次精确7字段安装，成功回执非当前状态，后续只手点4字段冷读",async()=>{
   render(<WorkspaceSkillCandidateReviewPanel workspace={W(1)}/>);await screen.findByLabelText("候选技能名称");expect(screen.queryByRole("button",{name:installLabel})).toBeNull();
   expect(inspect).not.toHaveBeenCalled();expect(send).not.toHaveBeenCalled();expect(read).not.toHaveBeenCalled();
   await review();expect(box()).not.toBeChecked();expect(button()).toBeDisabled();await allow();expect(button()).toBeEnabled();expect(send).not.toHaveBeenCalled();
   const p=deferred<NativeWorkspaceSkillCandidateInstallAck>();send.mockReturnValueOnce(p.promise);
   await act(async()=>fireEvent.click(button()));expect(send).toHaveBeenCalledTimes(1);expect(send).toHaveBeenCalledWith(expectedInstall(W(1)));
   expect(screen.queryByRole("button",{name:installLabel})).toBeNull();expect(read).not.toHaveBeenCalled();expect(cold()).toBeDisabled();
   await act(async()=>p.resolve(ack));expect(screen.getByText(/停用安装已确认（历史事实/)).toBeVisible();expect(read).not.toHaveBeenCalled();
   await act(async()=>fireEvent.click(cold()));expect(read).toHaveBeenCalledTimes(1);expect(read).toHaveBeenCalledWith(expectedRead(W(1)));
   expect(readRegion()).toHaveTextContent("当前已停用");expect(readRegion()).toHaveTextContent("不证明由上次安装产生");
   expect(desktop.installSkill).not.toHaveBeenCalled();expect(desktop.setSkillEnabled).not.toHaveBeenCalled();expect(desktop.listSkills).not.toHaveBeenCalled();
 });
 it("改名、返回原名、重新核对同原proof清除许可且不自动安装；不同proof必须重新明确许可",async()=>{
   render(<WorkspaceSkillCandidateReviewPanel workspace={W(2)}/>);await review();await allow();await type(other);expect(screen.queryByRole("button",{name:installLabel})).toBeNull();
   await review(name);expect(box()).not.toBeChecked();expect(button()).toBeDisabled();await allow();
   await act(async()=>fireEvent.click(screen.getByRole("button",{name:"核对候选内容身份（只读）"})));await screen.findByRole("region",{name:"本次候选内容核对结果"});
   expect(box()).not.toBeChecked();expect(button()).toBeDisabled();expect(send).not.toHaveBeenCalled();expect(read).not.toHaveBeenCalled();
 });
 it("unknown跨工作区/卸载/分类会话保留，不须重读源，手选原证明仅手动冷读；已存在仍不可重复派发",async()=>{
   send.mockResolvedValueOnce(unknown);
   const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={W(3)}/>);await review();await submit();expect(screen.getByText(/原回执尚未核实/)).toBeVisible();
   ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={W(4)}/>);await screen.findByLabelText("候选技能名称");expect(screen.queryByRole("combobox",{name:selectionLabel})).toBeNull();
   ui.unmount();render(<WorkspaceSkillCandidateReviewPanel workspace={W(3)}/>);await screen.findByRole("combobox",{name:selectionLabel});
   expect(originalChoice().list.value).toBe("");expect(read).not.toHaveBeenCalled();selectOriginal();expect(read).not.toHaveBeenCalled();
   read.mockResolvedValueOnce({...present,enabled:true});await act(async()=>fireEvent.click(cold()));expect(readRegion()).toHaveTextContent("当前已启用");expect(readRegion()).toHaveTextContent("不证明由上次安装产生");
   await review();expect(screen.queryByRole("button",{name:installLabel})).toBeNull();expect(send).toHaveBeenCalledTimes(1);expect(read).toHaveBeenCalledTimes(1);
 });
 it("迟到安装回执不进入新的名称/工作区，原证明仍可选择冷读；A→B→A 冷读迟到不显示",async()=>{
   const p=deferred<NativeWorkspaceSkillCandidateInstallAck>();send.mockReturnValueOnce(p.promise);
   const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={W(5)}/>);await review();await allow();await act(async()=>fireEvent.click(button()));
   await type(other);await type(name);await act(async()=>p.resolve(ack));expect(screen.queryByText(/停用安装已确认（历史事实/)).toBeNull();
   await review();expect(screen.queryByRole("button",{name:installLabel})).toBeNull();selectOriginal();
   const c=deferred<WorkspaceSkillCandidateInstallObservation>();read.mockReturnValueOnce(c.promise);await act(async()=>fireEvent.click(cold()));
   const list=originalChoice();fireEvent.change(list.list,{target:{value:""}});selectOriginal();
   await act(async()=>c.resolve(present));expect(readRegion()).toBeNull();expect(read).toHaveBeenCalledTimes(1);
   await act(async()=>{ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={W(6)}/>);});expect(screen.queryByRole("region",{name:"原候选安装当前核对结果"})).toBeNull();
 });
 it("畸形回执、传输错误和当前不确定均保留原证明，不读取、不回退或盲重试；错count/name/extra拒绝当前事实",async()=>{
   for(const [i,bad] of [{...ack,name:other},{...ack,package_files:7},{...ack,error_code:"unexpected"},{...unknown,error_code:"other"},null].entries()){
     const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={W(10+i)}/>);send.mockResolvedValueOnce(bad as NativeWorkspaceSkillCandidateInstallAck);await review();await submit();
     expect(screen.getByText(/原回执尚未核实/)).toBeVisible();expect(send).toHaveBeenCalledTimes(i+1);expect(read).not.toHaveBeenCalled();ui.unmount();
   }
   render(<WorkspaceSkillCandidateReviewPanel workspace={W(20)}/>);send.mockRejectedValueOnce(Error("secret path"));await review();await submit();
   expect(screen.getByText(/原回执尚未核实/)).toBeVisible();expect(screen.queryByText("secret path")).toBeNull();
   for(const bad of [{...present,package_bytes:999},{...present,name:other},{...present,enabled:"false"},{...unconfirmed,enabled:false},{...present,attribution:"this install"}]){
     read.mockResolvedValueOnce(bad as WorkspaceSkillCandidateInstallObservation);await act(async()=>fireEvent.click(cold()));expect(screen.getByRole("alert")).toHaveTextContent("不证明缺失或未安装");expect(readRegion()).toBeNull();
   }
   read.mockResolvedValueOnce(unconfirmed);await act(async()=>fireEvent.click(cold()));expect(readRegion()).toHaveTextContent("不证明缺失或未安装");expect(send).toHaveBeenCalledTimes(6);
   expect(desktop.installSkill).not.toHaveBeenCalled();expect(desktop.setSkillEnabled).not.toHaveBeenCalled();
 });
 it("旧宿主仅只读核对或实际停用安装不可用，保留只读结果，无安装或cold入口",async()=>{
   guard.mockReturnValue(false);const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={W(30)}/>);await review();expect(screen.queryByRole("button",{name:installLabel})).toBeNull();expect(available).not.toHaveBeenCalled();
   guard.mockReturnValue(true);available.mockResolvedValue(false);ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={W(31)}/>);await review();await waitFor(()=>expect(available).toHaveBeenCalledTimes(1));expect(screen.queryByRole("button",{name:installLabel})).toBeNull();
   expect(send).not.toHaveBeenCalled();expect(read).not.toHaveBeenCalled();
 });
});
