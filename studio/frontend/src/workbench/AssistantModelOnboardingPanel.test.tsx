import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";
import {act,cleanup,fireEvent,render,screen,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {AssistantProbePlan,AssistantProbeReceipt,AssistantAdmissionPreview,AssistantAdmissionView,AssistantUserSetupPreview} from "../desktop/types";
import AssistantModelOnboardingPanel from "./AssistantModelOnboardingPanel";
import AssistantAdmissionDecisionPanel from "./AssistantAdmissionDecisionPanel";

vi.mock("../desktop/client",()=>({desktop:Object.fromEntries([
  "nativeAssistantProbeAvailable","nativeAssistantAdmissionAvailable","nativeAssistantUserSetupAvailable",
  "previewAssistantProbeNative","confirmAssistantProbeNative","readAssistantProbeStatusNative",
  "previewAssistantAdmissionNative","confirmAssistantAdmissionNative","readAssistantAdmissionStatusNative",
  "previewAssistantUserSetupNative","confirmAssistantUserSetupNative","readAssistantUserSetupStatusNative",
].map(n=>[n,vi.fn()]))}));
const id=(c="a")=>"probe_"+c.repeat(32),hash=(c:string)=>"sha256:"+c.repeat(64);
const target={provider_id:"synthetic",model:"fixture-model",protocol:"anthropic-messages",endpoint_origin:"https://fixture.invalid",endpoint_identity:hash("c")};
const plan=(probe_id=id()):AssistantProbePlan=>({probe_id,status:"reviewable",preview_digest:hash("b"),...target,credential_status:"not_checked",max_requests:2,per_request_max_output_tokens:1024,total_max_output_tokens:2048,per_request_max_input_tokens:4096,total_max_input_tokens:8192,max_wall_seconds:180,total_max_cost_usd:0});
const completed=(probe_id=id()):AssistantProbeReceipt=>({probe_id,preview_digest:hash("b"),state:"completed",reserved_legs:2,observation:{result:"pass",request_count:2,legs:[{request:1,input_tokens:115,output_tokens:22,total_tokens:137,usage_known:true},{request:2,input_tokens:140,output_tokens:9,total_tokens:149,usage_known:true}],evidence_fingerprint:hash("d")}});
const admission=(probe_id=id()):AssistantAdmissionPreview=>({probe_id,status:"reviewable",probe_preview_digest:hash("b"),evidence_fingerprint:hash("d"),...target,admission_mode:"required",current_decision:"none",review_digest:hash("e")});
const applied=(probe_id=id()):AssistantAdmissionView=>({probe_id,review_digest:hash("e"),state:"admitted",decision_fingerprint:hash("f"),head_fingerprint:hash("f"),head_decision:"admitted"});
const probe=()=>within(screen.getByRole("region",{name:"用户级助手合成准入探测"}));
const decision=()=>within(screen.getByRole("region",{name:"用户级模型准入决定"}));
const locator=()=>probe().getByRole("button",{name:"把此通过探测定位到准入"});
const field=()=>decision().getByLabelText("原探测回执编号");
const prepare=()=>decision().getByRole("button",{name:"预览模型准入"}),lookup=()=>decision().getByRole("button",{name:"查询原准入状态"});
const confirm=()=>decision().getByRole("button",{name:"确认首个模型准入"});
const previewProbe=()=>probe().getByRole("button",{name:"预览合成准入探测"});
const noAdmission=()=>{expect(desktop.previewAssistantAdmissionNative).not.toHaveBeenCalled();expect(desktop.confirmAssistantAdmissionNative).not.toHaveBeenCalled();expect(desktop.readAssistantAdmissionStatusNative).not.toHaveBeenCalled();};
const noProbeSend=()=>{expect(desktop.confirmAssistantProbeNative).not.toHaveBeenCalled();};
function edit(value:string){fireEvent.change(field(),{target:{value}});}
function deferred<T>(){let resolve!:(v:T)=>void;return {promise:new Promise<T>(r=>{resolve=r;}),resolve};}
async function pass(){
  fireEvent.click(previewProbe());await probe().findByText("合成探测计划");
  fireEvent.click(probe().getByRole("button",{name:"确认发送合成探测（最多两次请求）"}));await probe().findByText(/合成探测通过；此回执不等于准入决定/);
}
async function manualCold(i=id()){
  fireEvent.change(probe().getByLabelText("探测回执编号"),{target:{value:i}});
  fireEvent.click(probe().getByRole("button",{name:"查询指定回执"}));
  await probe().findByText("合成探测回执");
}
beforeEach(()=>{
  vi.resetAllMocks();
  vi.mocked(desktop.nativeAssistantProbeAvailable).mockReturnValue(true);vi.mocked(desktop.nativeAssistantAdmissionAvailable).mockReturnValue(true);vi.mocked(desktop.nativeAssistantUserSetupAvailable).mockReturnValue(false);
  vi.mocked(desktop.previewAssistantProbeNative).mockResolvedValue(plan());vi.mocked(desktop.confirmAssistantProbeNative).mockResolvedValue(completed());vi.mocked(desktop.readAssistantProbeStatusNative).mockImplementation(async i=>completed(i));
  vi.mocked(desktop.previewAssistantAdmissionNative).mockImplementation(async i=>admission(i));vi.mocked(desktop.confirmAssistantAdmissionNative).mockImplementation(async q=>applied(q.probe_id));vi.mocked(desktop.readAssistantAdmissionStatusNative).mockImplementation(async i=>applied(i));
});
afterEach(cleanup);

describe("个人助手原通过探测到独立准入定位",()=>{
  it("初始无调用；明确探测确认后仅定位ID与focus，之后另行人工预览及确认，绝不自动读准入或发送",async()=>{
    render(<AssistantModelOnboardingPanel/>);expect(field()).toHaveValue("");expect(probe().queryByRole("button",{name:"把此通过探测定位到准入"})).toBeNull();noAdmission();noProbeSend();expect(desktop.previewAssistantProbeNative).not.toHaveBeenCalled();
    await pass();expect(desktop.confirmAssistantProbeNative).toHaveBeenCalledWith({probe_id:id(),preview_digest:hash("b")});expect(field()).toHaveValue("");noAdmission();
    fireEvent.click(locator());expect(field()).toHaveValue(id());expect(field()).toHaveFocus();noAdmission();expect(desktop.readAssistantProbeStatusNative).not.toHaveBeenCalled();expect(prepare()).toBeEnabled();
    fireEvent.click(prepare());await decision().findByText("本机准入核对预览");expect(desktop.previewAssistantAdmissionNative).toHaveBeenCalledWith(id());expect(desktop.confirmAssistantAdmissionNative).not.toHaveBeenCalled();
    fireEvent.click(confirm());await decision().findByText("本机准入决定状态");expect(desktop.confirmAssistantAdmissionNative).toHaveBeenCalledWith({probe_id:id(),review_digest:hash("e")});expect(desktop.confirmAssistantProbeNative).toHaveBeenCalledTimes(1);
    expect(desktop.readAssistantAdmissionStatusNative).not.toHaveBeenCalled();expect(probe().getByText("合成探测通过；此回执不等于准入决定。")).toBeVisible();expect(probe().queryByText(/仍未进行准入决定/)).toBeNull();
  });
  it("重开明确手输旧探测ID并cold完整通过可定位，但不派新探测，也不自动准入",async()=>{
    render(<AssistantModelOnboardingPanel/>);await manualCold(id("b"));expect(field()).toHaveValue("");noAdmission();fireEvent.click(locator());expect(field()).toHaveValue(id("b"));expect(field()).toHaveFocus();noAdmission();
    expect(desktop.readAssistantProbeStatusNative).toHaveBeenCalledTimes(1);expect(desktop.readAssistantProbeStatusNative).toHaveBeenCalledWith(id("b"));noProbeSend();expect(desktop.previewAssistantProbeNative).not.toHaveBeenCalled();
  });
  it.each(["failed","unconfirmed","missing","wrong ID","wrong digest","missing evidence","zero evidence","zero usage","unknown usage","bad count","reverse legs","wrong totals"] as const)("不完整/伪造回执不提供定位 %s",async mode=>{
    const v=completed();let r:AssistantProbeReceipt=v;
    if(mode==="failed")r={...v,state:"failed",observation:{...v.observation!,result:"inconclusive"}};
    if(mode==="unconfirmed")r={probe_id:id(),preview_digest:hash("b"),state:"unconfirmed",reserved_legs:2};
    if(mode==="missing")r={probe_id:id(),preview_digest:"",state:"not_started",reserved_legs:0};
    if(mode==="wrong ID")r={...v,probe_id:id("b")};
    if(mode==="wrong digest")r={...v,preview_digest:hash("0")};
    if(mode==="missing evidence")r={...v,observation:{...v.observation!,evidence_fingerprint:undefined}};
    if(mode==="zero evidence")r={...v,observation:{...v.observation!,evidence_fingerprint:hash("0")}};
    if(mode==="zero usage")r={...v,observation:{...v.observation!,legs:[{...v.observation!.legs[0],output_tokens:0,total_tokens:115},v.observation!.legs[1]]}};
    if(mode==="unknown usage")r={...v,observation:{...v.observation!,legs:[{request:1,input_tokens:0,output_tokens:0,total_tokens:0,usage_known:false},v.observation!.legs[1]]}};
    if(mode==="bad count")r={...v,reserved_legs:1};
    if(mode==="reverse legs")r={...v,observation:{...v.observation!,legs:[...v.observation!.legs].reverse()}};
    if(mode==="wrong totals")r={...v,observation:{...v.observation!,legs:[{...v.observation!.legs[0],total_tokens:138},v.observation!.legs[1]]}};
    vi.mocked(desktop.readAssistantProbeStatusNative).mockResolvedValueOnce(r);render(<AssistantModelOnboardingPanel/>);
    fireEvent.change(probe().getByLabelText("探测回执编号"),{target:{value:id()}});fireEvent.click(probe().getByRole("button",{name:"查询指定回执"}));await act(async()=>{});
    expect(probe().queryByRole("button",{name:"把此通过探测定位到准入"})).toBeNull();expect(field()).toHaveValue("");noAdmission();noProbeSend();
  });
  it("定位清旧预览与旧已核回执，手输仍正常；已领取原号定位不能解锁再次确认",async()=>{
    render(<AssistantModelOnboardingPanel/>);await manualCold();
    edit(id("b"));fireEvent.click(prepare());await decision().findByText("本机准入核对预览");fireEvent.click(locator());expect(field()).toHaveValue(id());expect(decision().queryByText("本机准入核对预览")).toBeNull();expect(desktop.previewAssistantAdmissionNative).toHaveBeenCalledTimes(1);
    fireEvent.click(prepare());await decision().findByText("本机准入核对预览");fireEvent.click(confirm());await decision().findByText("本机准入决定状态");
    edit(id("b"));fireEvent.click(lookup());await decision().findByText("本机准入决定状态");fireEvent.click(locator());
    expect(field()).toHaveValue(id());expect(decision().queryByText("本机准入决定状态")).toBeNull();expect(prepare()).toBeDisabled();expect(lookup()).toBeEnabled();expect(desktop.confirmAssistantAdmissionNative).toHaveBeenCalledTimes(1);
    expect(desktop.readAssistantAdmissionStatusNative).toHaveBeenCalledTimes(1);noProbeSend();
  });
  it("未知准入原领取保留，手动换ID再定位原号只可cold，不重发",async()=>{
    vi.mocked(desktop.confirmAssistantAdmissionNative).mockRejectedValueOnce(Error("fixture"));render(<AssistantModelOnboardingPanel/>);await manualCold();fireEvent.click(locator());fireEvent.click(prepare());await decision().findByText("本机准入核对预览");fireEvent.click(confirm());await decision().findByRole("alert");
    edit(id("b"));fireEvent.click(locator());expect(field()).toHaveValue(id());expect(prepare()).toBeDisabled();expect(lookup()).toBeEnabled();expect(desktop.confirmAssistantAdmissionNative).toHaveBeenCalledTimes(1);expect(desktop.readAssistantAdmissionStatusNative).not.toHaveBeenCalled();
  });
  it("准入在途同时禁探测和定位，无排队；结算后须重新明确点击",async()=>{
    render(<AssistantModelOnboardingPanel/>);await manualCold();edit(id("b"));
    const pending=deferred<AssistantAdmissionPreview>();vi.mocked(desktop.previewAssistantAdmissionNative).mockReturnValueOnce(pending.promise);fireEvent.click(prepare());
    expect(locator()).toBeDisabled();expect(previewProbe()).toBeDisabled();fireEvent.click(locator());expect(field()).toHaveValue(id("b"));
    await act(async()=>pending.resolve(admission(id("b"))));expect(field()).toHaveValue(id("b"));expect(locator()).toBeEnabled();fireEvent.click(locator());expect(field()).toHaveValue(id());expect(decision().queryByText("本机准入核对预览")).toBeNull();expect(desktop.previewAssistantAdmissionNative).toHaveBeenCalledTimes(1);
  });
  it("探测在途禁另一侧预览/原冷查；原手工ID保留，结算不自动定位",async()=>{
    render(<AssistantModelOnboardingPanel/>);edit(id("b"));
    const pending=deferred<AssistantProbePlan>();vi.mocked(desktop.previewAssistantProbeNative).mockReturnValueOnce(pending.promise);fireEvent.click(previewProbe());expect(prepare()).toBeDisabled();expect(lookup()).toBeDisabled();fireEvent.click(prepare());fireEvent.click(lookup());noAdmission();
    await act(async()=>pending.resolve(plan()));expect(field()).toHaveValue(id("b"));expect(prepare()).toBeEnabled();expect(desktop.confirmAssistantProbeNative).not.toHaveBeenCalled();
  });
  it("手动编辑废弃在途准入预览，跨回原ID的迟到结果不能复活",async()=>{
    render(<AssistantModelOnboardingPanel/>);await manualCold();edit(id("b"));const pending=deferred<AssistantAdmissionPreview>();vi.mocked(desktop.previewAssistantAdmissionNative).mockReturnValueOnce(pending.promise);fireEvent.click(prepare());edit(id("c"));
    fireEvent.click(locator());expect(field()).toHaveValue(id());edit(id("b"));await act(async()=>pending.resolve(admission(id("b"))));expect(field()).toHaveValue(id("b"));expect(decision().queryByText("本机准入核对预览")).toBeNull();expect(desktop.confirmAssistantAdmissionNative).not.toHaveBeenCalled();
  });
  it("单独旧原生能力：无对端不显示定位，各既有操作仍在",async()=>{
    vi.mocked(desktop.nativeAssistantAdmissionAvailable).mockReturnValue(false);const mounted=render(<AssistantModelOnboardingPanel/>);await manualCold();expect(probe().queryByRole("button",{name:"把此通过探测定位到准入"})).toBeNull();expect(screen.queryByRole("region",{name:"用户级模型准入决定"})).toBeNull();mounted.unmount();
    vi.mocked(desktop.nativeAssistantProbeAvailable).mockReturnValue(false);vi.mocked(desktop.nativeAssistantAdmissionAvailable).mockReturnValue(true);render(<AssistantModelOnboardingPanel/>);expect(screen.queryByRole("region",{name:"用户级助手合成准入探测"})).toBeNull();edit(id());expect(prepare()).toBeEnabled();noAdmission();
  });
  it("嵌套首次用户级配置在途仍禁准入，准入 busy 时也禁本机预览",async()=>{
    vi.mocked(desktop.nativeAssistantUserSetupAvailable).mockReturnValue(true);render(<AssistantModelOnboardingPanel/>);edit(id("b"));
    const setup=within(screen.getByRole("region",{name:"个人助手用户级连接"}));
    for(const [label,value] of [["服务 Base URL","https://fixture.invalid/v1"],["模型 ID","fixture-model"],["用户级连接协议","anthropic-messages"],["API Key 环境变量名（不是密钥）","FIXTURE_KEY"]])fireEvent.change(setup.getByLabelText(label),{target:{value}});
    const setupPreview=setup.getByRole("button",{name:"预览首份用户级连接配置（只读）"}),admissionPending=deferred<AssistantAdmissionPreview>();vi.mocked(desktop.previewAssistantAdmissionNative).mockReturnValueOnce(admissionPending.promise);fireEvent.click(prepare());expect(setupPreview).toBeDisabled();
    await act(async()=>admissionPending.resolve(admission(id("b"))));expect(setupPreview).toBeEnabled();
    const pending=deferred<AssistantUserSetupPreview>();vi.mocked(desktop.previewAssistantUserSetupNative).mockReturnValueOnce(pending.promise);fireEvent.click(setupPreview);expect(prepare()).toBeDisabled();expect(lookup()).toBeDisabled();expect(confirm()).toBeDisabled();expect(previewProbe()).toBeDisabled();fireEvent.click(confirm());expect(desktop.confirmAssistantAdmissionNative).not.toHaveBeenCalled();
    await act(async()=>pending.resolve({status:"blocked",reason:"existing"}));expect(prepare()).toBeEnabled();expect(desktop.confirmAssistantUserSetupNative).not.toHaveBeenCalled();noProbeSend();
  });
  it("子组件收到在途locator serial只拒绝不排队，解锁后保持旧ID；新serial才定位",async()=>{
    const {rerender}=render(<AssistantAdmissionDecisionPanel/>);edit(id("b"));
    const pending=deferred<AssistantAdmissionPreview>();vi.mocked(desktop.previewAssistantAdmissionNative).mockReturnValueOnce(pending.promise);fireEvent.click(prepare());
    const blocked={probeId:id(),serial:1};rerender(<AssistantAdmissionDecisionPanel locator={blocked}/>);expect(field()).toHaveValue(id("b"));await act(async()=>pending.resolve(admission(id("b"))));rerender(<AssistantAdmissionDecisionPanel locator={blocked}/>);expect(field()).toHaveValue(id("b"));
    rerender(<AssistantAdmissionDecisionPanel locator={{probeId:id(),serial:2}}/>);expect(field()).toHaveValue(id());expect(decision().queryByText("本机准入核对预览")).toBeNull();expect(field()).toHaveFocus();expect(desktop.previewAssistantAdmissionNative).toHaveBeenCalledTimes(1);
  });
});
