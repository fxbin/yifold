import {act,fireEvent,render,screen,waitFor} from "@testing-library/react";
import {beforeEach,describe,expect,it,vi} from "vitest";
import {desktop} from "../desktop/client";
import type {WorkspaceSkillCandidateReview} from "../desktop/types";
import WorkspaceSkillCandidateReviewPanel from "./WorkspaceSkillCandidateReviewPanel";
import CapabilitySettings from "./CapabilitySettings";

vi.mock("../desktop/client",()=>({desktop:{
  nativeWorkspaceSkillCandidateReviewAvailable:vi.fn(()=>true),workspaceSkillCandidateReviewAvailable:vi.fn(async()=>true),reviewWorkspaceSkillCandidateNative:vi.fn(),
  listSkills:vi.fn(async()=>[]),listHooks:vi.fn(async()=>[]),listMemories:vi.fn(async()=>[]),listCommands:vi.fn(async()=>[]),
  listProjectInstructions:vi.fn(async()=>({documents:[]})),mcpStatus:vi.fn(async()=>[]),installSkill:vi.fn(),setSkillEnabled:vi.fn(),removeSkill:vi.fn()
}}));
const native=vi.mocked(desktop.nativeWorkspaceSkillCandidateReviewAvailable),available=vi.mocked(desktop.workspaceSkillCandidateReviewAvailable),
 review=vi.mocked(desktop.reviewWorkspaceSkillCandidateNative);
const workspace="/tmp/isolated-candidates",otherWorkspace="/tmp/second-workspace",name="example-query",other="example-second",sha=(c:string)=>"sha256:"+c.repeat(64);
const receipt:WorkspaceSkillCandidateReview={workspace_hash:sha("1"),name,package_digest:sha("2"),package_files:3,package_bytes:301,review_only:true};
const label="候选技能名称",button="核对候选内容身份（只读）",resultRegion="本次候选内容核对结果";
const input=async()=>screen.findByLabelText(label),click=()=>fireEvent.click(screen.getByRole("button",{name:button}));
async function setName(value:string){fireEvent.change(await input(),{target:{value}});}
async function submit(value=name){await setName(value);await act(async()=>click());}
function pending<T>(){let settle!:(value:T)=>void;const promise=new Promise<T>(res=>{settle=res;});return {promise,settle};}
beforeEach(()=>{vi.resetAllMocks();native.mockReturnValue(true);available.mockResolvedValue(true);review.mockResolvedValue(receipt);
 vi.mocked(desktop.listSkills).mockResolvedValue([]);vi.mocked(desktop.listHooks).mockResolvedValue([]);vi.mocked(desktop.listMemories).mockResolvedValue([]);
 vi.mocked(desktop.listCommands).mockResolvedValue([]);vi.mocked(desktop.listProjectInstructions).mockResolvedValue({documents:[]} as Awaited<ReturnType<typeof desktop.listProjectInstructions>>);
 vi.mocked(desktop.mcpStatus).mockResolvedValue([]);});

describe("本机固定目录候选技能仅核对",()=>{
  it("只有明确名称与单次点击才读取，不自动列表、扫描、安装或启用；显示完整包证据与独立效果边界",async()=>{
    render(<WorkspaceSkillCandidateReviewPanel workspace={workspace}/>);
    expect(await input()).toHaveValue("");expect(review).not.toHaveBeenCalled();expect(desktop.listSkills).not.toHaveBeenCalled();
    const btn=screen.getByRole("button",{name:button});
    for(const invalid of ["../escape","/tmp/skill","candidate-skill/a","a b","A","a--b","a-","-a"," a","a ","a".repeat(65)]){await setName(invalid);expect(btn).toBeDisabled();}
    await setName(name);expect(btn).toBeEnabled();expect(review).not.toHaveBeenCalled();
    expect(screen.getByText("candidate-skill/"+name+"/",{exact:true})).toBeVisible();
    const p=pending<WorkspaceSkillCandidateReview>();review.mockReturnValueOnce(p.promise);await act(async()=>click());click();expect(review).toHaveBeenCalledTimes(1);
    expect(review).toHaveBeenCalledWith({workspace,name});await act(async()=>p.settle(receipt));
    const shown=await screen.findByRole("region",{name:resultRegion});
    for(const expected of [name,receipt.package_digest,receipt.workspace_hash,"3 个文件 · 301 字节","仅是内容身份记录","不是实际效果、独立评估、安装或启用的证明","本次核对不安装、启用或运行"])expect(shown).toHaveTextContent(expected);
    expect(desktop.installSkill).not.toHaveBeenCalled();expect(desktop.setSkillEnabled).not.toHaveBeenCalled();expect(desktop.removeSkill).not.toHaveBeenCalled();
  });
  it("严格回执名/摘要/规模/只读标记及精确字段；失败不泄露错误文本或自动重试",async()=>{
    render(<WorkspaceSkillCandidateReviewPanel workspace={workspace}/>);
    const bad:unknown[]=[{...receipt,name:other},{...receipt,workspace_hash:"bad"},{...receipt,package_digest:sha("0")},{...receipt,package_digest:sha("2")+"\n"},
      {...receipt,package_files:0},{...receipt,package_files:513},{...receipt,package_files:1.5},{...receipt,package_bytes:0},{...receipt,package_bytes:8*1024*1024+1},
      {...receipt,review_only:false},{...receipt,review_only:undefined},{...receipt,source_path:"private"},{...receipt,disabled:false},null];
    const getter=vi.fn(()=>receipt.package_digest),accessor={...receipt};Object.defineProperty(accessor,"package_digest",{get:getter,enumerable:true});bad.push(accessor);
    for(const r of bad){review.mockResolvedValueOnce(r as WorkspaceSkillCandidateReview);await submit();expect(await screen.findByRole("alert")).toHaveTextContent("未能核对");expect(screen.queryByRole("region",{name:resultRegion})).toBeNull();}
    expect(getter).not.toHaveBeenCalled();review.mockRejectedValueOnce(Error("secret raw path"));await submit();expect(screen.getByRole("alert")).toHaveTextContent("手动重新核对");
    expect(screen.queryByText("secret raw path")).toBeNull();expect(review).toHaveBeenCalledTimes(bad.length+1);
    await submit();expect(await screen.findByRole("region",{name:resultRegion})).toBeVisible();expect(review).toHaveBeenCalledTimes(bad.length+2);
    review.mockResolvedValueOnce({...receipt,package_files:512,package_bytes:8*1024*1024});await submit();expect(await screen.findByRole("region",{name:resultRegion})).toHaveTextContent("512 个文件");
  });
  it("候选名 A→B→A 与工作区 A→B→A 迟到回执均失效，必须明确再次核对",async()=>{
    const p=pending<WorkspaceSkillCandidateReview>();review.mockReturnValueOnce(p.promise);const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={workspace}/>);
    await submit();await setName(other);await setName(name);await act(async()=>p.settle(receipt));expect(screen.queryByRole("region",{name:resultRegion})).toBeNull();
    expect(review).toHaveBeenCalledTimes(1);
    const q=pending<WorkspaceSkillCandidateReview>();review.mockReturnValueOnce(q.promise);await submit();ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={otherWorkspace}/>);
    expect(await input()).toHaveValue("");ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={workspace}/>);await act(async()=>q.settle(receipt));
    expect(await input()).toHaveValue("");expect(screen.queryByRole("region",{name:resultRegion})).toBeNull();expect(review).toHaveBeenCalledTimes(2);
    await submit();expect(await screen.findByRole("region",{name:resultRegion})).toBeVisible();await setName(other);expect(screen.queryByRole("region",{name:resultRegion})).toBeNull();
  });
  it("实际宿主能力缺失或原工作区非规范绝对路径，不调用业务入口",async()=>{
    native.mockReturnValue(false);const ui=render(<WorkspaceSkillCandidateReviewPanel workspace={workspace}/>);expect(available).not.toHaveBeenCalled();expect(screen.queryByLabelText(label)).toBeNull();
    native.mockReturnValue(true);available.mockResolvedValue(false);ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={workspace}/>);
    await waitFor(()=>expect(available).toHaveBeenCalledTimes(1));expect(screen.queryByLabelText(label)).toBeNull();
    available.mockResolvedValue(true);
    for(const path of ["", "relative", "/tmp/../other","/tmp//x","/tmp/x/"," /tmp/x"]){ui.rerender(<WorkspaceSkillCandidateReviewPanel workspace={path}/>);expect(screen.queryByLabelText(label)).toBeNull();}
    expect(review).not.toHaveBeenCalled();
  });
  it("仅原 Skills 分区挂载；既有安装与已安装列表存在，新核对不刷新或调用它们",async()=>{
    const notify=vi.fn(),ui=render(<CapabilitySettings workspace={workspace} notify={notify} section="skills"/>);
    expect(await input()).toHaveValue("");await waitFor(()=>expect(desktop.listSkills).toHaveBeenCalledTimes(1));
    expect(screen.getByRole("heading",{name:"安装技能"})).toBeVisible();expect(screen.getByRole("heading",{name:"已安装技能"})).toBeVisible();
    expect(screen.getByLabelText("技能来源")).toHaveValue("");
    await submit();expect(await screen.findByRole("region",{name:resultRegion})).toBeVisible();expect(desktop.listSkills).toHaveBeenCalledTimes(1);expect(notify).not.toHaveBeenCalled();
    expect(desktop.installSkill).not.toHaveBeenCalled();expect(desktop.setSkillEnabled).not.toHaveBeenCalled();
    ui.rerender(<CapabilitySettings workspace={workspace} notify={notify} section="mcp"/>);expect(screen.queryByLabelText(label)).toBeNull();
    ui.rerender(<CapabilitySettings workspace={workspace} notify={notify} section="skills"/>);expect(await input()).toHaveValue("");expect(screen.queryByRole("region",{name:resultRegion})).toBeNull();expect(review).toHaveBeenCalledTimes(1);
  });
});
