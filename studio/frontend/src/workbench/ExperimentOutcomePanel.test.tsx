import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import type { ComponentProps } from "react";
import { desktop } from "../desktop/client";
import type { DiscoveryReviewView, ExperimentOutcomeNativeView, ExperimentOutcomeReviewPreview, NativeDiscoveryOutcomeReviewRequest } from "../desktop/types";
import ExperimentOutcomePanel from "./ExperimentOutcomePanel";

vi.mock("../desktop/client", () => ({desktop: {readDiscoveryOutcomeNative: vi.fn(), previewDiscoveryOutcomeNative: vi.fn(), confirmDiscoveryOutcomeNative: vi.fn()}}));
const id = "study_" + "a".repeat(64), reportDigest = "sha256:" + "b".repeat(64), workspaceHash = "sha256:" + "c".repeat(64), confirmDigest = "sha256:" + "d".repeat(64);
const workspace = "/tmp/course", canonical = "/private/tmp/course", task = "task_1_" + "a".repeat(22);
const item = (letter: string) => "item_1_" + letter.repeat(22);
const refs = ["intent", "constraint", "case", "signal", "counterexample"].map((kind, i) => ({id: item("abcde"[i]), kind, text: "证据" + i, recorded_at: "2026-01-01T09:00:00Z"}));
const text = '虚构手工观察：未有明确 "试用" 意愿', source = "虚构复盘笔记 #A";
function report(): DiscoveryReviewView {
  const titles = ["纸面调查", "问卷"];
  return {id, phase:"adopted", choice_revision:0, report_digest:reportDigest, eligibility:"historical", can_dismiss:false, can_reopen:false,
    input:{trial:"course",evidence:refs}, options:titles.map(title => ({title,customer:"家长",claim:"需求",experiment:"手工核对",success:"明确意愿",stop:"没有意愿",case_id:refs[2].id,signal_id:refs[3].id})),
    reviews:titles.map((title,i)=>({title,verdict:i===0?"test":"hold",objection:"未经核实",gap:"缺少真实观察",counterexample_id:refs[4].id}))};
}
function status(): ExperimentOutcomeNativeView {return {study_id:id,pick:1,report_digest:reportDigest,workspace:canonical,workspace_hash:workspaceHash,task_id:task,task_revision:4,task_state:"active",report_state:"no_current_report",report_authority:"user_reported_unverified"};}
function prior(): ExperimentOutcomeNativeView {return {...status(), report_state:"reported",report:{id:item("f"),kind:"signal",text:"旧格式的用户陈述，不推断其中的去留",created_at:new Date(Date.now()-60_000).toISOString(),expires_at:new Date(Date.now()+2*60*60_000).toISOString()}};}
function entry(q: NativeDiscoveryOutcomeReviewRequest) {return `用户复盘（自述，未独立核实） ${q.decision} · ${q.minutes} 分钟 · 观察 ${JSON.stringify(q.text)} · 出处 ${JSON.stringify(q.source)}`;}
function preview(q: NativeDiscoveryOutcomeReviewRequest, r = status()): ExperimentOutcomeReviewPreview {return {...r,expected_report_id:q.expected_report_id,decision:q.decision,minutes:q.minutes,entry_kind:q.decision==="stop"?"counterexample":"signal",entry_text:entry(q),confirm_digest:confirmDigest};}
function saved(q: NativeDiscoveryOutcomeReviewRequest, r = status()): ExperimentOutcomeNativeView {return {...r,report_state:"reported",saved_record_id:item("g"),report:{id:item("g"),kind:q.decision==="stop"?"counterexample":"signal",text:entry(q),created_at:new Date().toISOString(),expires_at:r.report?.expires_at ?? new Date(Date.now()+2*60*60_000).toISOString()}};}
function request(r=status()): NativeDiscoveryOutcomeReviewRequest {return {id,workspace,report_digest:reportDigest,task_id:task,expected_task_revision:r.task_revision,expected_report_id:r.report?.id??"",decision:"stop",minutes:20,text,source};}
function makePanel(overrides:Partial<ComponentProps<typeof ExperimentOutcomePanel>>={}) {
  const props={report:report(),workspace,onSaving:vi.fn(),onChanged:vi.fn(),...overrides};
  const result=render(<ExperimentOutcomePanel {...props}/>); return {...result,props};
}
async function open() {fireEvent.click(screen.getByRole("button",{name:"核对原试验复盘"})); await screen.findByLabelText("复盘决定");}
function fill(d="stop", mins="20", observation=text, origin=source) {
  fireEvent.change(screen.getByLabelText("复盘决定"),{target:{value:d}});
  fireEvent.change(screen.getByLabelText("投入分钟"),{target:{value:mins}});
  fireEvent.change(screen.getByLabelText("实际观察"),{target:{value:observation}});
  fireEvent.change(screen.getByLabelText("观察出处"),{target:{value:origin}});
}
function prepare() {fireEvent.click(screen.getByRole("button",{name:"预览用户复盘"}));}
beforeEach(()=>{
  vi.resetAllMocks();
  vi.mocked(desktop.readDiscoveryOutcomeNative).mockImplementation(async()=>status());
  vi.mocked(desktop.previewDiscoveryOutcomeNative).mockImplementation(async q=>preview(q));
  vi.mocked(desktop.confirmDiscoveryOutcomeNative).mockImplementation(async q=>saved(q));
});

describe("原已立项实验的自述复盘",()=>{
  it("不自动冷读或默认字段，明确空原记录，精确候选与二次确认防双击", async()=>{
    let finish!:(v:ExperimentOutcomeNativeView)=>void;
    vi.mocked(desktop.confirmDiscoveryOutcomeNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    const {props}=makePanel();
    expect(desktop.readDiscoveryOutcomeNative).not.toHaveBeenCalled();
    expect(screen.queryByLabelText("复盘决定")).toBeNull();
    expect(desktop.previewDiscoveryOutcomeNative).not.toHaveBeenCalled();
    await open();
    expect(desktop.readDiscoveryOutcomeNative).toHaveBeenCalledWith({id,workspace});
    expect(screen.getByText(/可安排（不表示执行中）/)).toBeVisible();
    expect(screen.getByText(/当前没有有效用户复盘/)).toBeVisible();
    expect(screen.getByLabelText("复盘决定")).toHaveValue(""); expect(screen.getByLabelText("投入分钟")).toHaveValue(null);
    expect(screen.getByLabelText("实际观察")).toHaveValue(""); expect(screen.getByLabelText("观察出处")).toHaveValue("");
    fill(); prepare(); const button=await screen.findByRole("button",{name:"确认保存用户复盘"});
    const q=request(); expect(desktop.previewDiscoveryOutcomeNative).toHaveBeenCalledWith(q);
    expect(q).toHaveProperty("expected_report_id","");
    expect(screen.getByText(entry(q))).toBeVisible();
    fireEvent.click(button); fireEvent.click(button);
    expect(desktop.confirmDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
    expect(desktop.confirmDiscoveryOutcomeNative).toHaveBeenCalledWith({...q,confirm:confirmDigest});
    expect(screen.queryByRole("button",{name:"确认保存用户复盘"})).toBeNull();
    await act(async()=>finish(saved(q)));
    expect(screen.getByText(/已核对新复盘的本地记录回执/)).toBeVisible();
    expect(screen.getByText(item("g"))).toBeVisible();
    expect(props.onChanged).toHaveBeenLastCalledWith(expect.objectContaining({saved_record_id:item("g")}));
    expect(props.onSaving).toHaveBeenLastCalledWith(false);
    expect(screen.getByLabelText("复盘决定")).toHaveValue("");
  });
  it("已有旧自述不解析决定，明确替换旧记录并保留有效期",async()=>{
    const old=prior(); vi.mocked(desktop.readDiscoveryOutcomeNative).mockResolvedValueOnce(old);
    vi.mocked(desktop.previewDiscoveryOutcomeNative).mockImplementationOnce(async q=>preview(q,old));
    vi.mocked(desktop.confirmDiscoveryOutcomeNative).mockImplementationOnce(async q=>saved(q,old));
    const {props}=makePanel(); await open();
    expect(screen.getByText(old.report!.text)).toBeVisible(); expect(screen.getByLabelText("复盘决定")).toHaveValue("");
    fill(); prepare(); const confirm=await screen.findByRole("button",{name:"确认更正用户复盘"});
    expect(screen.getByText(/保留原有效期限，不延长/)).toBeVisible();
    expect(screen.getAllByText(old.report!.text).length).toBe(2); expect(screen.getByText(entry(request(old)))).toBeVisible();
    fireEvent.click(confirm); expect(await screen.findByText(/已核对新复盘/)).toBeVisible();
    expect(desktop.confirmDiscoveryOutcomeNative).toHaveBeenCalledWith({...request(old),confirm:confirmDigest});
    expect(props.onChanged).toHaveBeenLastCalledWith(expect.objectContaining({report:expect.objectContaining({expires_at:old.report!.expires_at,id:item("g")})}));
  });
  it("错误候选、改字段及迟到预览失效，旧任务修订不可确认",async()=>{
    let finish!:(v:ExperimentOutcomeReviewPreview)=>void;
    vi.mocked(desktop.previewDiscoveryOutcomeNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    makePanel(); await open(); fill(); prepare();
    fireEvent.change(screen.getByLabelText("实际观察"),{target:{value:"另一个观察"}});
    await act(async()=>finish(preview(request())));
    expect(screen.queryByRole("button",{name:"确认保存用户复盘"})).toBeNull();
    vi.mocked(desktop.previewDiscoveryOutcomeNative).mockImplementationOnce(async q=>({...preview(q), task_revision:5}));
    prepare(); expect(await screen.findByRole("alert")).toHaveTextContent("无法确认");
    expect(screen.queryByRole("button",{name:"确认保存用户复盘"})).toBeNull();
    vi.mocked(desktop.previewDiscoveryOutcomeNative).mockImplementationOnce(async q=>({...preview(q), entry_text:"被替换的自述"}));
    prepare(); expect(await screen.findByRole("alert")).toHaveTextContent("无法确认");
    expect(screen.queryByText("被替换的自述")).toBeNull();
    prepare(); await screen.findByRole("button",{name:"确认保存用户复盘"});
    fireEvent.change(screen.getByLabelText("观察出处"),{target:{value:"新出处"}});
    expect(screen.queryByRole("button",{name:"确认保存用户复盘"})).toBeNull();
    expect(desktop.confirmDiscoveryOutcomeNative).not.toHaveBeenCalled();
  });
  it("未知拒绝错工作区 hash，冷读看到与冻结候选一致仅报告当前事实",async()=>{
    vi.mocked(desktop.confirmDiscoveryOutcomeNative).mockRejectedValueOnce(new Error("private detail"));
    const actual={...saved(request()),saved_record_id:undefined,task_revision:5,task_state:"paused"};
    vi.mocked(desktop.readDiscoveryOutcomeNative).mockResolvedValueOnce(status()).mockResolvedValueOnce({...actual,workspace_hash:reportDigest}).mockResolvedValueOnce(actual);
    const {props}=makePanel(); await open(); fill(); prepare(); fireEvent.click(await screen.findByRole("button",{name:"确认保存用户复盘"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("不会自动重试"); expect(screen.queryByText("private detail")).toBeNull();
    expect(screen.queryByRole("button",{name:"预览用户复盘"})).toBeNull(); expect(desktop.readDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
    const read=screen.getByRole("button",{name:"重新核对原复盘"}); fireEvent.click(read); expect(await screen.findByRole("alert")).toHaveTextContent("目前无法核对");
    expect(props.onChanged).toHaveBeenCalledTimes(1);
    fireEvent.click(read); expect(await screen.findByText(/当前有效复盘与此前冻结候选一致/)).toHaveTextContent("不能据此判断写入者或实际效果");
    expect(screen.getByText(/修订 5 · 已暂停/)).toBeVisible(); expect(props.onChanged).toHaveBeenLastCalledWith(actual);
    expect(props.onChanged).not.toHaveBeenCalledWith(expect.objectContaining({saved_record_id:item("g")}));
    expect(desktop.confirmDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
    expect(vi.mocked(desktop.readDiscoveryOutcomeNative).mock.calls).toEqual([[{id,workspace}],[{id,workspace}],[{id,workspace}]]);
  });
  it("未知后原记录没变且任务修订更新，必须重新填写预览，不复用旧确认",async()=>{
    const old=prior(), latest={...old,task_revision:5,task_state:"paused"};
    vi.mocked(desktop.readDiscoveryOutcomeNative).mockResolvedValueOnce(old).mockResolvedValueOnce(latest);
    vi.mocked(desktop.previewDiscoveryOutcomeNative).mockImplementationOnce(async q=>preview(q,old)).mockImplementationOnce(async q=>preview(q,latest));
    vi.mocked(desktop.confirmDiscoveryOutcomeNative).mockRejectedValueOnce(new Error("fixture"));
    makePanel(); await open(); fill(); prepare(); fireEvent.click(await screen.findByRole("button",{name:"确认更正用户复盘"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确"); fireEvent.click(screen.getByRole("button",{name:"重新核对原复盘"}));
    expect(await screen.findByText(/未观察到此前候选的新记录/)).toBeVisible(); expect(screen.getByLabelText("复盘决定")).toHaveValue("");
    fill(); prepare(); await screen.findByRole("button",{name:"确认更正用户复盘"});
    expect(desktop.previewDiscoveryOutcomeNative).toHaveBeenLastCalledWith(request(latest));
    expect(desktop.confirmDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
  });
  it("旧复盘期限延长或错误 saved ID 不宣称成功；冷读真实不同记录不推断此前结果",async()=>{
    const old=prior(), actual={...old,report:{...old.report!,id:item("h"),text:"另一条自述"}};
    vi.mocked(desktop.readDiscoveryOutcomeNative).mockResolvedValueOnce(old).mockResolvedValueOnce(actual);
    vi.mocked(desktop.previewDiscoveryOutcomeNative).mockImplementationOnce(async q=>preview(q,old));
    vi.mocked(desktop.confirmDiscoveryOutcomeNative).mockImplementationOnce(async q=>{const v=saved(q,old);return {...v,report:{...v.report!,expires_at:new Date(Date.now()+24*60*60_000).toISOString()}};});
    const {props}=makePanel(); await open(); fill(); prepare(); fireEvent.click(await screen.findByRole("button",{name:"确认更正用户复盘"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确"); expect(props.onChanged).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button",{name:"重新核对原复盘"}));
    expect(await screen.findByText(/当前复盘与此前候选不同/)).toBeVisible(); expect(screen.getByText("另一条自述")).toBeVisible();
    expect(desktop.confirmDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
  });
  it("更正到期必须完全等于原期限；即使候选正文相同但期限缩短，也只报告当前状态不同", async()=>{
    const old=prior(), q=request(old), shortened={...saved(q,old),report:{...saved(q,old).report!,expires_at:new Date(Date.now()+30*60_000).toISOString()}};
    vi.mocked(desktop.readDiscoveryOutcomeNative).mockResolvedValueOnce(old).mockResolvedValueOnce({...shortened,saved_record_id:undefined});
    vi.mocked(desktop.previewDiscoveryOutcomeNative).mockImplementationOnce(async q=>preview(q,old));
    vi.mocked(desktop.confirmDiscoveryOutcomeNative).mockResolvedValueOnce(shortened);
    const {props}=makePanel(); await open(); fill(); prepare(); fireEvent.click(await screen.findByRole("button",{name:"确认更正用户复盘"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确"); expect(props.onChanged).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button",{name:"重新核对原复盘"}));
    expect(await screen.findByText(/当前复盘与此前候选不同/)).toBeVisible();
    expect(props.onChanged).toHaveBeenLastCalledWith({...shortened,saved_record_id:undefined});
    expect(desktop.confirmDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
  });
  it("同毫秒内的原记录时刻替换或新记录纳秒期限漂移也不能确认", async()=>{
    const old=prior(); old.report!.created_at=old.report!.created_at.replace(/Z$/,"000001Z"); old.report!.expires_at=old.report!.expires_at.replace(/Z$/,"000001Z");
    const q=request(old), badOld={...old,report:{...old.report!,created_at:old.report!.created_at.replace(/000001Z$/,"000002Z")}};
    vi.mocked(desktop.readDiscoveryOutcomeNative).mockResolvedValueOnce(old);
    vi.mocked(desktop.previewDiscoveryOutcomeNative).mockImplementationOnce(async q=>preview(q,badOld)).mockImplementationOnce(async q=>preview(q,old));
    const v=saved(q,old), drift={...v,report:{...v.report!,expires_at:v.report!.expires_at.replace(/000001Z$/,"000002Z")}};
    expect(Date.parse(drift.report.expires_at)).toBe(Date.parse(old.report!.expires_at));
    vi.mocked(desktop.confirmDiscoveryOutcomeNative).mockResolvedValueOnce(drift);
    const {props}=makePanel(); await open(); fill(); prepare(); expect(await screen.findByRole("alert")).toHaveTextContent("无法确认");
    expect(screen.queryByRole("button",{name:"确认更正用户复盘"})).toBeNull(); prepare(); fireEvent.click(await screen.findByRole("button",{name:"确认更正用户复盘"}));
    expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确"); expect(props.onChanged).toHaveBeenCalledTimes(1);
  });
  it("父共享 owner 同步拒绝时不冷读/提交，保留原预览和未知回执",async()=>{
    const lock=vi.fn().mockReturnValueOnce(false).mockReturnValueOnce(true).mockReturnValueOnce(true).mockReturnValueOnce(false).mockReturnValueOnce(true).mockReturnValueOnce(true).mockReturnValueOnce(false).mockReturnValue(true);
    vi.mocked(desktop.confirmDiscoveryOutcomeNative).mockRejectedValueOnce(new Error("fixture"));
    makePanel({onSaving:lock}); fireEvent.click(screen.getByRole("button",{name:"核对原试验复盘"})); expect(desktop.readDiscoveryOutcomeNative).not.toHaveBeenCalled();
    await open(); fill(); prepare(); const confirm=await screen.findByRole("button",{name:"确认保存用户复盘"});
    fireEvent.click(confirm); expect(desktop.confirmDiscoveryOutcomeNative).not.toHaveBeenCalled(); expect(confirm).toBeEnabled();
    fireEvent.click(confirm); expect(await screen.findByRole("alert")).toHaveTextContent("尚不明确");
    const read=screen.getByRole("button",{name:"重新核对原复盘"}); fireEvent.click(read); expect(desktop.readDiscoveryOutcomeNative).toHaveBeenCalledTimes(1);
    fireEvent.click(read); expect(await screen.findByText(/未观察到此前候选的新记录/)).toBeVisible();
    expect(desktop.confirmDiscoveryOutcomeNative).toHaveBeenCalledTimes(1); expect(desktop.readDiscoveryOutcomeNative).toHaveBeenCalledTimes(2);
  });
  it("切工作区丢弃迟到冷读和确认，不允许旧状态污染新项目",async()=>{
    let finish!:(v:ExperimentOutcomeNativeView)=>void;
    vi.mocked(desktop.readDiscoveryOutcomeNative).mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    const {props,rerender}=makePanel(); fireEvent.click(screen.getByRole("button",{name:"核对原试验复盘"}));
    rerender(<ExperimentOutcomePanel {...props} workspace="/tmp/new"/>); await act(async()=>finish(status()));
    expect(screen.queryByLabelText("复盘决定")).toBeNull(); expect(props.onChanged).not.toHaveBeenCalled();
    const next={...status(),workspace:"/tmp/new",workspace_hash:"sha256:"+"f".repeat(64)};
    vi.mocked(desktop.readDiscoveryOutcomeNative).mockResolvedValueOnce(next); await open();
    expect(desktop.readDiscoveryOutcomeNative).toHaveBeenLastCalledWith({id,workspace:"/tmp/new"});
    fill(); vi.mocked(desktop.previewDiscoveryOutcomeNative).mockImplementationOnce(async q=>preview(q,next)); prepare();
    let finishSave!:(v:ExperimentOutcomeNativeView)=>void; vi.mocked(desktop.confirmDiscoveryOutcomeNative).mockReturnValueOnce(new Promise(resolve=>{finishSave=resolve;}));
    fireEvent.click(await screen.findByRole("button",{name:"确认保存用户复盘"}));
    rerender(<ExperimentOutcomePanel {...props} workspace="/tmp/fresh"/>); await act(async()=>finishSave(saved({...request(next),workspace:"/tmp/new"},next)));
    expect(screen.queryByLabelText("复盘决定")).toBeNull(); expect(screen.queryByText(item("g"))).toBeNull(); expect(props.onChanged).toHaveBeenCalledTimes(1);
  });
  it("非已立项、空工作区或不可信冷读拒表单；超长/非整数不得预览",async()=>{
    const {props,rerender}=makePanel({workspace:""}); expect(screen.queryByRole("button",{name:"核对原试验复盘"})).toBeNull();
    rerender(<ExperimentOutcomePanel {...props} workspace={workspace} report={{...report(),phase:"adopting"}}/>); expect(screen.queryByRole("button",{name:"核对原试验复盘"})).toBeNull();
    rerender(<ExperimentOutcomePanel {...props} workspace={workspace} report={report()}/>);
    vi.mocked(desktop.readDiscoveryOutcomeNative).mockResolvedValueOnce({...status(),pick:2});
    fireEvent.click(screen.getByRole("button",{name:"核对原试验复盘"})); expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");
    expect(screen.queryByLabelText("复盘决定")).toBeNull();
    const futureRecord=prior(); futureRecord.report!.created_at=new Date(Date.now()+60_000).toISOString();
    vi.mocked(desktop.readDiscoveryOutcomeNative).mockResolvedValueOnce(futureRecord);
    fireEvent.click(screen.getByRole("button",{name:"核对原试验复盘"})); expect(await screen.findByRole("alert")).toHaveTextContent("无法核对");
    expect(screen.queryByLabelText("复盘决定")).toBeNull(); await open();
    fill("hold","1.5"); prepare(); expect(await screen.findByRole("alert")).toHaveTextContent("正整数分钟");
    fill("hold","20","过长".repeat(300)); prepare(); expect(await screen.findByRole("alert")).toHaveTextContent("1024 字节");
    expect(desktop.previewDiscoveryOutcomeNative).not.toHaveBeenCalled();
  });
});
