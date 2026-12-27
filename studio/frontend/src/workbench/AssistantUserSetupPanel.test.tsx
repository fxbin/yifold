import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";
import {act,cleanup,fireEvent,render,screen,waitFor,within} from "@testing-library/react";
import {desktop} from "../desktop/client";
import type {NativeAssistantUserSetupRequest,AssistantUserSetupPreview,AssistantUserSetupReceipt,AssistantUserSetupStatus,AssistantProbePlan} from "../desktop/types";
let AssistantAdmissionProbePanel:typeof import("./AssistantAdmissionProbePanel").default;
import ProviderSettings from "./ProviderSettings";

vi.mock("../desktop/client",()=>({desktop:Object.fromEntries([
  "nativeAssistantUserSetupAvailable","previewAssistantUserSetupNative","confirmAssistantUserSetupNative","readAssistantUserSetupStatusNative",
  "previewAssistantProbeNative","confirmAssistantProbeNative","readAssistantProbeStatusNative","previewAssistantAdmissionNative","confirmAssistantAdmissionNative",
  "listProviderPresets","listModelCatalog","runProviderSetup","probeProvider","saveProviderPreset","confirmProviderAdmission","useProviderPreset",
].map(n=>[n,vi.fn()]))}));
const digest=(c:string)=>"sha256:"+c.repeat(64);
const q:NativeAssistantUserSetupRequest={base_url:"https://Fixture.invalid:443/v1",model:"fixture-model",protocol:"openai-chat-completions",api_key_env:"YIFOLD_FIXTURE_KEY",max_input_tokens:32768,max_output_tokens:16384,max_wall_seconds:180,max_cost_usd:0,input_usd_per_million:0,output_usd_per_million:0};
const iso=(n:number)=>new Date(n).toISOString().replace(/(\.\d*?)0+Z$/,"$1Z").replace(".Z","Z");
let p:AssistantUserSetupPreview,r:AssistantUserSetupReceipt;
const btn=(name:string)=>screen.getByRole("button",{name});
const panel=()=>within(screen.getByRole("region",{name:"个人助手用户级连接"}));
const change=(name:string,value:string)=>fireEvent.change(panel().getByLabelText(name),{target:{value}});
const preview=()=>fireEvent.click(panel().getByRole("button",{name:"预览首份用户级连接配置（只读）"}));
const save=()=>panel().getByRole("button",{name:"确认仅保存本机用户级连接配置"});
const consent=()=>panel().getByRole("checkbox",{name:"同意仅保存首份本机用户级配置，不探测模型"});
const lookup=()=>panel().getByRole("button",{name:"核对原用户级配置摘要（只读）"});
const noModel=()=>{for(const f of [desktop.previewAssistantProbeNative,desktop.confirmAssistantProbeNative,desktop.readAssistantProbeStatusNative,desktop.previewAssistantAdmissionNative,desktop.confirmAssistantAdmissionNative,desktop.probeProvider,desktop.runProviderSetup])expect(f).not.toHaveBeenCalled();};
function fill(){
  change("服务 Base URL",q.base_url);change("模型 ID",q.model);change("用户级连接协议",q.protocol);change("API Key 环境变量名（不是密钥）",q.api_key_env);
}
function mount(){return render(<AssistantAdmissionProbePanel/>);}
function deferred<T>(){let resolve!:(v:T)=>void;return {promise:new Promise<T>(r=>{resolve=r;}),resolve};}
function currentPlan():Extract<AssistantUserSetupPreview,{status:"reviewable"}>{if(p.status!=="reviewable")throw Error();return p;}
beforeEach(async()=>{
  vi.resetModules();
  AssistantAdmissionProbePanel=(await import("./AssistantAdmissionProbePanel")).default;
  vi.resetAllMocks();const now=Date.now()-1000;
  p={status:"reviewable",config_digest:digest("a"),review_digest:digest("b"),reviewed_at:iso(now),valid_until:iso(now+300000),endpoint_origin:"https://Fixture.invalid:443"};
  r={status:"created",config_digest:digest("a")};
  vi.mocked(desktop.nativeAssistantUserSetupAvailable).mockReturnValue(true);vi.mocked(desktop.previewAssistantUserSetupNative).mockImplementation(async()=>p);
  vi.mocked(desktop.confirmAssistantUserSetupNative).mockImplementation(async()=>r);vi.mocked(desktop.readAssistantUserSetupStatusNative).mockResolvedValue({status:"matching",config_digest:digest("a")});
  vi.mocked(desktop.listProviderPresets).mockResolvedValue([]);
  vi.mocked(desktop.listModelCatalog).mockResolvedValue({providers:[],models:[],total_providers:0,total_models:0,from_stale_cache:false});
  vi.mocked(desktop.runProviderSetup).mockResolvedValue({config_path:"/synthetic/.agent/config.yaml",api_key_env:q.api_key_env,notes:[],catalog_matched:false,probe_ran:false});
});
afterEach(cleanup);

describe("独立首份用户级连接配置",()=>{
  it("无工作区无需自动read/目录/探测：明确q10预览，精确确认q15仅保存，后续探测须另行明确",async()=>{
    mount();expect(desktop.previewAssistantUserSetupNative).not.toHaveBeenCalled();expect(desktop.readAssistantUserSetupStatusNative).not.toHaveBeenCalled();noModel();fill();preview();
    await panel().findByText("请核对拟保存的本机用户级连接配置");expect(desktop.previewAssistantUserSetupNative).toHaveBeenCalledTimes(1);expect(desktop.previewAssistantUserSetupNative).toHaveBeenCalledWith(q);
    expect(panel().getByText("https://Fixture.invalid:443",{exact:false})).toBeVisible();expect(panel().getByText(/未配置美元上限（不代表免费）/)).toBeVisible();expect(consent()).not.toBeChecked();expect(save()).toBeDisabled();
    noModel();expect(desktop.confirmAssistantUserSetupNative).not.toHaveBeenCalled();fireEvent.click(consent());fireEvent.click(save());
    await panel().findByText(/已保存首份本机用户级连接配置/);
    const v=currentPlan();expect(desktop.confirmAssistantUserSetupNative).toHaveBeenCalledTimes(1);expect(desktop.confirmAssistantUserSetupNative).toHaveBeenCalledWith({...q,config_digest:v.config_digest,review_digest:v.review_digest,reviewed_at:v.reviewed_at,valid_until:v.valid_until,allow_local_setup:true});
    expect(desktop.readAssistantUserSetupStatusNative).not.toHaveBeenCalled();noModel();expect(btn("预览合成准入探测")).toBeEnabled();
    expect(panel().getByRole("button",{name:"预览首份用户级连接配置（只读）"})).toBeDisabled();
  });
  it.each(["endpoint credentials","endpoint query","endpoint public http","endpoint localhost http","endpoint dot segment","invalid key env","unknown protocol","input min","output max","wall max","negative cost","missing pricing","cost smaller than probe"] as const)("非法配置无法发预览 %s",mode=>{
    mount();fill();
    if(mode==="endpoint credentials")change("服务 Base URL","https://user:secret@fixture.invalid/v1");
    if(mode==="endpoint query")change("服务 Base URL","https://fixture.invalid/v1?token=secret");
    if(mode==="endpoint public http")change("服务 Base URL","http://fixture.invalid/v1");
    if(mode==="endpoint localhost http")change("服务 Base URL","http://localhost:8000/v1");
    if(mode==="endpoint dot segment")change("服务 Base URL","https://fixture.invalid/v1/../x");
    if(mode==="invalid key env")change("API Key 环境变量名（不是密钥）","sk-plaintext");
    if(mode==="unknown protocol")change("用户级连接协议","");
    if(mode==="input min")change("配置输入上限（Token）","1");
    if(mode==="output max")change("配置输出上限（Token）","1000001");
    if(mode==="wall max")change("配置时限（秒）","1801");
    if(mode==="negative cost")change("配置费用上限（USD）","-0");
    if(mode==="missing pricing")change("配置费用上限（USD）","1");
    if(mode==="cost smaller than probe"){change("配置费用上限（USD）","0.001");change("声明输入单价（USD / 百万 Token）","2");change("声明输出单价（USD / 百万 Token）","3");}
    expect(panel().getByRole("button",{name:"预览首份用户级连接配置（只读）"})).toBeDisabled();preview();expect(desktop.previewAssistantUserSetupNative).not.toHaveBeenCalled();noModel();
  });
  it("本机字面回环HTTP和明确正价格/固定探测可承受费用不拒绝",async()=>{
    mount();fill();change("服务 Base URL","http://127.0.0.1:18080/v1");change("配置费用上限（USD）","0.03");change("声明输入单价（USD / 百万 Token）","2");change("声明输出单价（USD / 百万 Token）","3");
    p={...currentPlan(),endpoint_origin:"http://127.0.0.1:18080"};preview();await panel().findByText("请核对拟保存的本机用户级连接配置");expect(desktop.previewAssistantUserSetupNative).toHaveBeenCalledWith({...q,base_url:"http://127.0.0.1:18080/v1",max_cost_usd:0.03,input_usd_per_million:2,output_usd_per_million:3});noModel();
  });
  it.each(["existing","invalid","unsupported"] as const)("阻断 %s 无确认和覆盖",async reason=>{
    p={status:"blocked",reason};mount();fill();preview();await panel().findByText(reason==="existing"?/当前已有用户级配置/:reason==="invalid"?/本次填写的连接配置无法核对/:/当前宿主不支持安全首次创建/);
    expect(panel().queryByRole("button",{name:"确认仅保存本机用户级连接配置"})).toBeNull();expect(desktop.confirmAssistantUserSetupNative).not.toHaveBeenCalled();noModel();
  });
  it.each(["wrong origin","same digest","zero digest","expired","bad times","extra raw","blocked proof"] as const)("异常预览拒绝 %s",async mode=>{
    const v=currentPlan();
    if(mode==="wrong origin")p={...v,endpoint_origin:"https://Fixture.invalid"};
    if(mode==="same digest")p={...v,review_digest:v.config_digest};
    if(mode==="zero digest")p={...v,config_digest:digest("0")};
    if(mode==="expired")p={...v,reviewed_at:iso(Date.now()-400000),valid_until:iso(Date.now()-100000)};
    if(mode==="bad times")p={...v,valid_until:iso(Date.parse(v.valid_until)+1)};
    if(mode==="extra raw")p={...v,secret:"不得显示"} as AssistantUserSetupPreview;
    if(mode==="blocked proof")p={status:"blocked",reason:"existing",config_digest:digest("a")} as AssistantUserSetupPreview;
    mount();fill();preview();expect(await panel().findByRole("alert")).toHaveTextContent(/预览无法核对/);expect(panel().queryByRole("button",{name:"确认仅保存本机用户级连接配置"})).toBeNull();expect(screen.queryByText("不得显示")).toBeNull();noModel();
  });
  it("编辑在途预览立即丢弃旧计划；重新编辑回原值也不能复活同意",async()=>{
    const pending=deferred<AssistantUserSetupPreview>();vi.mocked(desktop.previewAssistantUserSetupNative).mockReturnValueOnce(pending.promise);
    mount();fill();preview();expect(btn("预览合成准入探测")).toBeDisabled();change("模型 ID","another");change("模型 ID",q.model);
    await act(async()=>pending.resolve(p));expect(panel().queryByRole("button",{name:"确认仅保存本机用户级连接配置"})).toBeNull();expect(btn("预览合成准入探测")).toBeEnabled();
    preview();await panel().findByText("请核对拟保存的本机用户级连接配置");fireEvent.click(consent());change("模型 ID","another");change("模型 ID",q.model);
    expect(panel().queryByRole("button",{name:"确认仅保存本机用户级连接配置"})).toBeNull();expect(desktop.confirmAssistantUserSetupNative).not.toHaveBeenCalled();noModel();
  });
  it.each(["unknown","bad identity","extra field","transport"] as const)("保存结果不明仅原摘要冷读，不重派 %s",async mode=>{
    if(mode==="unknown")r={status:"unconfirmed",config_digest:digest("a")};
    if(mode==="bad identity")r={status:"created",config_digest:digest("c")};
    if(mode==="extra field")r={status:"created",config_digest:digest("a"),path:"不得显示路径"} as AssistantUserSetupReceipt;
    if(mode==="transport")vi.mocked(desktop.confirmAssistantUserSetupNative).mockRejectedValueOnce(Error("untrusted"));
    mount();fill();preview();await panel().findByText("请核对拟保存的本机用户级连接配置");fireEvent.click(consent());fireEvent.click(save());
    await panel().findByText(mode==="unknown"?/本次保存结果尚未明确/:/本次保存结果尚未明确，请只读核对/);
    expect(panel().queryByText("不得显示路径")).toBeNull();expect(panel().getByLabelText("原用户级配置摘要（只读核对）")).toHaveValue(digest("a"));expect(panel().getByLabelText("原用户级配置摘要（只读核对）")).toBeDisabled();
    expect(desktop.readAssistantUserSetupStatusNative).not.toHaveBeenCalled();
    for(const status of ["absent","other","unconfirmed","matching"] as const){
      vi.mocked(desktop.readAssistantUserSetupStatusNative).mockResolvedValueOnce({status,config_digest:digest("a")});fireEvent.click(lookup());
      await panel().findByText(status==="absent"?/本次未找到用户级配置/:status==="other"?/当前本机配置并非/:status==="unconfirmed"?/当前用户级配置状态仍不确定/:/当前本机配置与原摘要匹配/);
    }
    expect(desktop.readAssistantUserSetupStatusNative).toHaveBeenCalledTimes(4);expect(vi.mocked(desktop.readAssistantUserSetupStatusNative).mock.calls.every(c=>c[0]===digest("a"))).toBe(true);
    expect(panel().getByRole("button",{name:"预览首份用户级连接配置（只读）"})).toBeDisabled();expect(desktop.confirmAssistantUserSetupNative).toHaveBeenCalledTimes(1);noModel();
  });
  it("同一Studio路由重挂保留原未知摘要，other/matching/unknown阻新保存；显式absent后只能准备新证明",async()=>{
    r={status:"unconfirmed",config_digest:digest("a")};const old=mount();fill();preview();await panel().findByText("请核对拟保存的本机用户级连接配置");fireEvent.click(consent());fireEvent.click(save());
    await panel().findByText(/本次保存结果尚未明确/);old.unmount();mount();
    expect(panel().getByLabelText("原用户级配置摘要（只读核对）")).toHaveValue(digest("a"));expect(panel().getByRole("button",{name:"预览首份用户级连接配置（只读）"})).toBeDisabled();
    expect(desktop.readAssistantUserSetupStatusNative).not.toHaveBeenCalled();
    for(const status of ["other","matching","unconfirmed"] as const){
      vi.mocked(desktop.readAssistantUserSetupStatusNative).mockResolvedValueOnce({status,config_digest:digest("a")});fireEvent.click(lookup());
      await panel().findByText(status==="other"?/当前本机配置并非/:status==="matching"?/当前本机配置与原摘要匹配/:/当前用户级配置状态仍不确定/);
      expect(panel().queryByRole("button",{name:"重新准备新配置（需另行预览）"})).toBeNull();expect(panel().getByRole("button",{name:"预览首份用户级连接配置（只读）"})).toBeDisabled();
    }
    vi.mocked(desktop.readAssistantUserSetupStatusNative).mockResolvedValueOnce({status:"absent",config_digest:digest("a")});fireEvent.click(lookup());
    const fresh=await panel().findByRole("button",{name:"重新准备新配置（需另行预览）"});fireEvent.click(fresh);
    expect(panel().queryByRole("button",{name:"确认仅保存本机用户级连接配置"})).toBeNull();expect(desktop.previewAssistantUserSetupNative).toHaveBeenCalledTimes(1);expect(desktop.confirmAssistantUserSetupNative).toHaveBeenCalledTimes(1);
    fill();preview();expect(await panel().findByRole("alert")).toHaveTextContent(/预览无法核对/);expect(panel().queryByRole("button",{name:"确认仅保存本机用户级连接配置"})).toBeNull();
    p={...currentPlan(),review_digest:digest("f")};r={status:"created",config_digest:digest("a")};preview();
    await panel().findByText("请核对拟保存的本机用户级连接配置");expect(consent()).not.toBeChecked();expect(save()).toBeDisabled();
    fireEvent.click(consent());fireEvent.click(save());await panel().findByText(/已保存首份本机用户级连接配置/);
    expect(desktop.confirmAssistantUserSetupNative).toHaveBeenCalledTimes(2);expect(vi.mocked(desktop.confirmAssistantUserSetupNative).mock.calls[1][0].review_digest).toBe(digest("f"));noModel();
  });
  it("原confirm仍在途时重挂可明确cold但absent不能开新草稿，结算后须重新人为cold",async()=>{
    const pending=deferred<AssistantUserSetupReceipt>();vi.mocked(desktop.confirmAssistantUserSetupNative).mockReturnValueOnce(pending.promise);
    const old=mount();fill();preview();await panel().findByText("请核对拟保存的本机用户级连接配置");fireEvent.click(consent());fireEvent.click(save());old.unmount();mount();
    vi.mocked(desktop.readAssistantUserSetupStatusNative).mockResolvedValue({status:"absent",config_digest:digest("a")});fireEvent.click(lookup());
    await panel().findByText(/本次未找到用户级配置/);expect(panel().queryByRole("button",{name:"重新准备新配置（需另行预览）"})).toBeNull();
    await act(async()=>pending.resolve({status:"unconfirmed",config_digest:digest("a")}));
    expect(panel().queryByRole("button",{name:"重新准备新配置（需另行预览）"})).toBeNull();expect(desktop.readAssistantUserSetupStatusNative).toHaveBeenCalledTimes(1);expect(desktop.confirmAssistantUserSetupNative).toHaveBeenCalledTimes(1);
    fireEvent.click(lookup());await panel().findByRole("button",{name:"重新准备新配置（需另行预览）"});expect(desktop.confirmAssistantUserSetupNative).toHaveBeenCalledTimes(1);noModel();
  });
  it("重开只允许明确手填原摘要冷读，错误响应不作状态归因",async()=>{
    mount();change("原用户级配置摘要（只读核对）",digest("a"));expect(desktop.readAssistantUserSetupStatusNative).not.toHaveBeenCalled();
    vi.mocked(desktop.readAssistantUserSetupStatusNative).mockResolvedValueOnce({status:"matching",config_digest:digest("c")} as AssistantUserSetupStatus);
    fireEvent.click(lookup());expect(await panel().findByRole("alert")).toHaveTextContent(/无法核对原配置摘要/);expect(desktop.previewAssistantUserSetupNative).not.toHaveBeenCalled();expect(desktop.confirmAssistantUserSetupNative).not.toHaveBeenCalled();noModel();
  });
  it("原探测在途禁本机配置，反之本机保存未结算禁原探测",async()=>{
    const probe=deferred<AssistantProbePlan>();vi.mocked(desktop.previewAssistantProbeNative).mockReturnValueOnce(probe.promise);
    mount();fill();fireEvent.click(btn("预览合成准入探测"));expect(panel().getByRole("button",{name:"预览首份用户级连接配置（只读）"})).toBeDisabled();
    await act(async()=>probe.resolve({probe_id:"probe_"+"1".repeat(32),credential_status:"not_checked",status:"blocked",reason:"missing_connector",max_requests:0,per_request_max_input_tokens:0,total_max_input_tokens:0,per_request_max_output_tokens:0,total_max_output_tokens:0,max_wall_seconds:0,total_max_cost_usd:0}));
    await panel().getByRole("button",{name:"预览首份用户级连接配置（只读）"});preview();await panel().findByText("请核对拟保存的本机用户级连接配置");
    const pending=deferred<AssistantUserSetupReceipt>();vi.mocked(desktop.confirmAssistantUserSetupNative).mockReturnValueOnce(pending.promise);fireEvent.click(consent());fireEvent.click(save());
    expect(btn("预览合成准入探测")).toBeDisabled();expect(desktop.confirmAssistantProbeNative).not.toHaveBeenCalled();await act(async()=>pending.resolve(r));
    await panel().findByText(/已保存首份本机用户级连接配置/);expect(btn("预览合成准入探测")).toBeEnabled();expect(desktop.previewAssistantProbeNative).toHaveBeenCalledTimes(1);expect(desktop.confirmAssistantProbeNative).not.toHaveBeenCalled();
  });
  it("旧native无新能力时不挂载入口，旧探测仍手动可用",()=>{
    vi.mocked(desktop.nativeAssistantUserSetupAvailable).mockReturnValue(false);mount();expect(screen.queryByRole("region",{name:"个人助手用户级连接"})).toBeNull();expect(btn("预览合成准入探测")).toBeEnabled();noModel();
  });
});

function fillLegacy(){
  fireEvent.change(screen.getByRole("textbox",{name:"Provider Base URL"}),{target:{value:"http://127.0.0.1/v1"}});
  fireEvent.change(screen.getByRole("textbox",{name:"Provider 模型 ID"}),{target:{value:"legacy-model"}});
  fireEvent.change(screen.getByRole("textbox",{name:"API Key 环境变量名称"}),{target:{value:"LEGACY_KEY"}});
}
describe("首次用户级设置不隐式访问目录",()=>{
  it("新native且无工作区：挂载、选择供应商、切换筛选与搜索均不用目录，只有独立同步明确请求",async()=>{
    render(<ProviderSettings workspace="" notify={vi.fn()}/>);
    expect(desktop.listModelCatalog).not.toHaveBeenCalled();
    expect(screen.getByText("内置精选目录")).toBeVisible();
    fireEvent.click(screen.getByRole("option",{name:/DeepSeek/}));
    expect(desktop.listModelCatalog).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("checkbox",{name:"仅显示 Tool Call 模型"}));
    expect(desktop.listModelCatalog).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("option",{name:/自定义 OpenAI 兼容/}));
    fireEvent.change(screen.getByRole("searchbox",{name:"搜索供应商或模型"}),{target:{value:"qwen"}});
    await act(async()=>{await new Promise(r=>setTimeout(r,200));});
    expect(desktop.listModelCatalog).not.toHaveBeenCalled();noModel();
    fireEvent.click(btn("↻ 同步 models.dev"));
    await waitFor(()=>expect(desktop.listModelCatalog).toHaveBeenCalledTimes(1));
    expect(vi.mocked(desktop.listModelCatalog).mock.calls[0][0]).toMatchObject({refresh:true});noModel();
  });
  it("新native且无工作区：不读取空工作区预设，也不经旧预设入口意外创建首份用户级配置",()=>{
    render(<ProviderSettings workspace="" notify={vi.fn()}/>);fillLegacy();
    expect(desktop.listProviderPresets).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText("同时保存为命名预设"),{target:{value:"fixture-preset"}});
    fireEvent.click(btn("用户级配置"));expect(btn("仅保存为预设")).toBeDisabled();fireEvent.click(btn("仅保存为预设"));
    expect(desktop.saveProviderPreset).not.toHaveBeenCalled();expect(desktop.runProviderSetup).not.toHaveBeenCalled();
    expect(screen.getByText(/不经旧预设入口创建用户级配置/)).toBeVisible();noModel();
  });
  it.each(["workspace","old host"] as const)("原 %s 用户级保存预设操作不变",async mode=>{
    if(mode==="old host")vi.mocked(desktop.nativeAssistantUserSetupAvailable).mockReturnValue(false);
    render(<ProviderSettings workspace={mode==="workspace"?"/synthetic/workspace":""} notify={vi.fn()}/>);fillLegacy();
    await waitFor(()=>expect(desktop.listProviderPresets).toHaveBeenCalled());
    fireEvent.change(screen.getByLabelText("同时保存为命名预设"),{target:{value:"fixture-preset"}});
    fireEvent.click(btn("用户级配置"));expect(btn("仅保存为预设")).toBeEnabled();fireEvent.click(btn("仅保存为预设"));
    await waitFor(()=>expect(desktop.saveProviderPreset).toHaveBeenCalledTimes(1));
    expect(vi.mocked(desktop.saveProviderPreset).mock.calls[0][0]).toMatchObject({name:"fixture-preset",user_scope:true});noModel();
  });
  it.each(["workspace","old host"] as const)("原 %s 目录行为保留",async mode=>{
    if(mode==="old host")vi.mocked(desktop.nativeAssistantUserSetupAvailable).mockReturnValue(false);
    render(<ProviderSettings workspace={mode==="workspace"?"/synthetic/workspace":""} notify={vi.fn()}/>);
    await waitFor(()=>expect(desktop.listModelCatalog).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole("option",{name:/DeepSeek/}));
    await waitFor(()=>expect(desktop.listModelCatalog).toHaveBeenCalledTimes(2));
    expect(vi.mocked(desktop.listModelCatalog).mock.calls[1][0]).toMatchObject({provider:"deepseek"});noModel();
  });
});

describe("旧通用Provider范围隔离",()=>{
  it("新native能力下仅用户级通用生成禁用，原工作区仍明确生成",async()=>{
    render(<ProviderSettings workspace="/synthetic/workspace" notify={vi.fn()}/>);fillLegacy();
    expect(btn("生成配置")).toBeEnabled();fireEvent.click(btn("用户级配置"));expect(btn("生成配置")).toBeDisabled();
    expect(screen.getByText(/个人助手用户级首次连接请使用上方/)).toBeVisible();fireEvent.click(btn("生成配置"));expect(desktop.runProviderSetup).not.toHaveBeenCalled();
    fireEvent.click(btn("工作区配置"));expect(btn("生成配置")).toBeEnabled();fireEvent.click(btn("生成配置"));
    await waitFor(()=>expect(desktop.runProviderSetup).toHaveBeenCalledTimes(1));expect(vi.mocked(desktop.runProviderSetup).mock.calls[0][0]).toMatchObject({workspace:"/synthetic/workspace",user_scope:false});
    expect(desktop.previewAssistantUserSetupNative).not.toHaveBeenCalled();expect(desktop.confirmAssistantUserSetupNative).not.toHaveBeenCalled();
  });
  it("旧宿主无新能力，旧userScope入口原样不拦截",async()=>{
    vi.mocked(desktop.nativeAssistantUserSetupAvailable).mockReturnValue(false);render(<ProviderSettings workspace="/synthetic/workspace" notify={vi.fn()}/>);fillLegacy();fireEvent.click(btn("用户级配置"));
    expect(btn("生成配置")).toBeEnabled();fireEvent.click(btn("生成配置"));await waitFor(()=>expect(desktop.runProviderSetup).toHaveBeenCalledTimes(1));expect(vi.mocked(desktop.runProviderSetup).mock.calls[0][0]).toMatchObject({workspace:"/synthetic/workspace",user_scope:true});
  });
});
