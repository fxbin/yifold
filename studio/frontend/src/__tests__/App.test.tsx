import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

const mock = vi.hoisted(() => ({
  health: vi.fn(async () => ({ok:true})),
  listRecentProjects: vi.fn(),
  rememberProject: vi.fn(),
  observeWorkspace: vi.fn(),
  listRuns: vi.fn(),
  inspectRun: vi.fn(),
  pickDirectory: vi.fn(),
  startRun: vi.fn(),
  resumeRun: vi.fn(),
  resolveReconcile: vi.fn(),
  abortRun: vi.fn(),
  cancelRun: vi.fn(),
  submitQueue: vi.fn(),
  listQueue: vi.fn(),
  confirmQueue: vi.fn(),
  cancelQueue: vi.fn(),
  submitSteering: vi.fn(),
  renameSession: vi.fn(async () => ({ ok: true })),
  setSessionFlags: vi.fn(async (_sessionId: string, _pinned: boolean, _archived: boolean) => ({ ok: true })),
  listChanges: vi.fn(),
  diffFile: vi.fn(),
  evidence: vi.fn(),
  saveReviewNote: vi.fn(),
  listReviewNotes: vi.fn(async () => []),
  listProviderPresets: vi.fn(),
  nativeGoalWorkerMemoryReceiptAvailable: vi.fn(),
  goalWorkerMemoryReceiptAvailable: vi.fn(),
  readGoalWorkerMemoryReceiptNative: vi.fn(),
  nativeAssistantProbeAvailable: vi.fn(),
  previewAssistantProbeNative: vi.fn(),
  confirmAssistantProbeNative: vi.fn(),
  readAssistantProbeStatusNative: vi.fn(),
  nativeAssistantAdmissionAvailable: vi.fn(),
  previewAssistantAdmissionNative: vi.fn(),
  confirmAssistantAdmissionNative: vi.fn(),
  readAssistantAdmissionStatusNative: vi.fn(),
  nativePersonalRecordsAvailable:vi.fn(),
  nativePublicSourceAvailable: vi.fn(),
  nativeSignalMandateAvailable: vi.fn(),
  nativeSignalMandateControlAvailable: vi.fn(),
  nativePersonalChatAvailable:vi.fn(), previewPersonalChatNative:vi.fn(), confirmPersonalChatNative:vi.fn(), readPersonalChatStatusNative:vi.fn(), requestPersonalChatStopNative:vi.fn(),
  nativePersonalChatContinuationAvailable:vi.fn(), readPersonalChatConversationNative:vi.fn(), previewPersonalChatContinuationNative:vi.fn(), confirmPersonalChatContinuationNative:vi.fn(), readPersonalChatTurnStatusNative:vi.fn(), requestPersonalChatTurnStopNative:vi.fn(),
  nativeSignalWatchAvailable: vi.fn(),
  previewSignalWatchNative: vi.fn(),
  startSignalWatchNative: vi.fn(),
  requestSignalWatchStopNative: vi.fn(),
  readSignalWatchStatusNative: vi.fn(),
  tickSignalMandateNative: vi.fn(),
  controlSignalMandateNative: vi.fn(),
  previewPublicSourceNative: vi.fn(),
  confirmPublicSourceNative: vi.fn(),
  previewSignalMandateNative: vi.fn(),
  confirmSignalMandateNative: vi.fn(),
  readSignalMandateStatusNative: vi.fn(),
  readAttention:vi.fn(),
  readPersonalMemoryListNative:vi.fn(),
  readPersonalMemoryDetailNative:vi.fn(),
  previewPersonalMemoryChangeNative:vi.fn(),
  confirmPersonalMemoryChangeNative:vi.fn(),
  listWorkflows: vi.fn(),
  onStream: vi.fn((_handler?: (event: unknown) => void) => () => {}),
}));
vi.mock("../desktop/client", () => ({ desktop: mock }));
import App from "../App";
import { ReconciliationPanel } from "../workbench/RecoveryPanel";
import { QueuePanel } from "../workbench/QueuePanel";

const sampleRun = (state = "completed", reconcile = false) => ({
  run_id: "r1",
  session_id: "session1",
  task: "修复登陆",
  title: "修复登陆",
  state, phase: state,
  updated_at: "2026-11-02T00:00:00Z",
  created_at: "2026-11-02T00:00:00Z",
  waiting_approval: false,
  waiting_reconcile: reconcile,
  pinned: false, archived: false,
});

function setup() {
  mock.listRecentProjects.mockResolvedValue([{ path: "/tmp/yifold-a", name: "yifold-a", pinned: true, archived: false, last_used: "" }]);
  mock.rememberProject.mockResolvedValue({ ok: true });
  mock.observeWorkspace.mockResolvedValue({ path: "/tmp/yifold-a", exists: true, has_config: true, config_loaded: true, dirty: false });
  mock.listRuns.mockResolvedValue([sampleRun()]);
  mock.inspectRun.mockResolvedValue({ run_id: "r1", state: "completed", summary: {}, events: [] });
  mock.listChanges.mockResolvedValue({ root: "/tmp/yifold-a", entries: [{ relative: "README.md", status: "modified", agent_owned: true }], added: 0, deleted: 0, modified: 1, untracked: 0 });
  mock.diffFile.mockResolvedValue("diff --git a/README.md b/README.md\n@@ -1,1 +1,1 @@\n-old\n+new");
  mock.evidence.mockResolvedValue({ state: "completed", outcome: "ok", trusted: false, verification: { verification_ok: false }, metrics: { input_tokens: 123, output_tokens: 42, usage_estimated: true } });
  mock.listProviderPresets.mockResolvedValue([]);
  mock.nativeGoalWorkerMemoryReceiptAvailable.mockReturnValue(false);
  mock.goalWorkerMemoryReceiptAvailable.mockResolvedValue(false);
  mock.nativeAssistantProbeAvailable.mockReturnValue(false);
  mock.nativeAssistantAdmissionAvailable.mockReturnValue(false);
  mock.nativePersonalRecordsAvailable.mockReturnValue(false);
  mock.nativePublicSourceAvailable.mockReturnValue(false);
  mock.nativeSignalMandateAvailable.mockReturnValue(false);
  mock.nativeSignalMandateControlAvailable.mockReturnValue(false);
  mock.nativePersonalChatAvailable.mockReturnValue(false);
  mock.nativePersonalChatContinuationAvailable.mockReturnValue(false);
  mock.nativeSignalWatchAvailable.mockReturnValue(false);
  mock.readAttention.mockResolvedValue({at:new Date().toISOString(),issues:[],agenda:[],mandates:[],opportunities:[],gaps:[]});
  mock.listWorkflows.mockResolvedValue([]);
  mock.listQueue.mockResolvedValue([]);
  mock.saveReviewNote.mockResolvedValue({ ok: true });
  mock.onStream.mockReturnValue(() => {});
}

describe("YiFold — real bridge contracts", () => {
  beforeEach(() => { vi.clearAllMocks(); setup(); });

  it("displays composer-first home with real workspace and no fake runs", async () => {
    render(<App />);
    expect(screen.getByTestId("yifold-workbench-shell")).toBeInTheDocument();
    await waitFor(() => expect(mock.listRuns).toHaveBeenCalledWith({ workspace: "/tmp/yifold-a", include_archived: true }));
    expect(screen.getByRole("heading", { name: "今天想让 YiFold 做什么？" })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "描述任务" })).toBeInTheDocument();
  });

  it("preserves linked session ID when continuing a completed Run", async () => {
    mock.startRun.mockResolvedValue({ run_id: "r2", state: "starting" });
    render(<App />);
    await screen.findByRole("button", { name: /修复登陆/ });
    fireEvent.click(screen.getByRole("button", { name: /修复登陆/ }));
    fireEvent.change(screen.getByRole("textbox", { name: "描述任务" }), { target: { value: "写测试" } });
    fireEvent.click(screen.getByRole("button", { name: "提交任务" }));
    await waitFor(() => expect(mock.startRun).toHaveBeenCalledWith(expect.objectContaining({
      workspace: "/tmp/yifold-a", task: "写测试", session_id: "session1", prev_run_id: "r1", require_session_tail: true,
    })));
  });

  it("opens right-hand diff and saves a review note without executing it", async () => {
    render(<App />);
    await screen.findByRole("button", { name: /修复登陆/ });
    fireEvent.click(screen.getByRole("button", { name: /修复登陆/ }));
    fireEvent.click(screen.getByRole("button", { name: "检查变更" }));
    await waitFor(() => expect(mock.diffFile).toHaveBeenCalledWith("/tmp/yifold-a", "README.md"));
    const lineButton = (await screen.findAllByRole("button", { name: "为第 1 行添加意见" }))[0];
    fireEvent.click(lineButton);
    await userEvent.type(screen.getByRole("textbox", { name: "行级审查意见" }), "请核对变更");
    fireEvent.click(screen.getByRole("button", { name: "保存并带回会话" }));
    await waitFor(() => expect(mock.saveReviewNote).toHaveBeenCalledWith(expect.objectContaining({
      workspace: "/tmp/yifold-a", relative: "README.md", line: "1", body: "请核对变更",
    })));
    expect(mock.startRun).not.toHaveBeenCalled();
  });

  it("retains unknown and lost operations in attention while excluding a live command", async () => {
    const pending = sampleRun("running", true);
    mock.listRuns.mockResolvedValue([
      { ...pending, run_id: "unknown", session_id: "unknown", title: "未知命令", operation_liveness: "unknown" },
      { ...pending, run_id: "lost", session_id: "lost", title: "丢失命令", operation_liveness: "owner_lost" },
      { ...pending, waiting_reconcile: false, run_id: "live", session_id: "live", title: "正在执行的命令", operation_liveness: "in_flight", phase_label: "正在执行" },
    ]);
    render(<App />);
    expect(await screen.findByText("执行状况未知")).toBeInTheDocument();
    const attention = screen.getByRole("button", { name: /^需要我/ });
    expect(attention).toHaveTextContent(/需要我\s*2/);
    fireEvent.click(attention);
    expect(screen.getByRole("button", { name: /打开会话 未知命令/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /打开会话 丢失命令/ })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /打开会话 正在执行的命令/ })).toBeNull();
  });

  it("does not offer normal retry for a reconcile-required run", async () => {
    mock.listRuns.mockResolvedValue([sampleRun("waiting_reconcile", true)]);
    mock.inspectRun.mockResolvedValue({ run_id: "r1", state: "waiting_reconcile", events: [], summary: {} });
    render(<App />);
    await screen.findByRole("button", { name: /修复登陆/ });
    fireEvent.click(screen.getByRole("button", { name: /修复登陆/ }));
    expect(await screen.findByTestId("reconcile-panel")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "提交人工对账" })).toBeDisabled();
    expect(mock.resumeRun).not.toHaveBeenCalled();
  });
});

describe("独立用户级合成准入探测设置", () => {
  beforeEach(()=>{vi.clearAllMocks();setup();});
  async function openModels(){
    await screen.findByRole("heading",{name:"今天想让 YiFold 做什么？"});
    fireEvent.click(screen.getByRole("button",{name:"设置"}));
    fireEvent.click(await screen.findByRole("button",{name:"模型与供应商"}));
    await screen.findByTestId("provider-settings");
  }
  it("非原生桥不展示用户级探测，原有工作区模型设置保持",async()=>{
    render(<App/>);await openModels();
    expect(screen.getByTestId("provider-settings")).toBeVisible();
    expect(screen.queryByRole("region",{name:"用户级助手连接诊断"})).toBeNull();
    expect(mock.previewAssistantProbeNative).not.toHaveBeenCalled();expect(mock.confirmAssistantProbeNative).not.toHaveBeenCalled();expect(mock.readAssistantProbeStatusNative).not.toHaveBeenCalled();
    expect(screen.queryByRole("region",{name:"用户级助手人工准入"})).toBeNull();
    expect(mock.previewAssistantAdmissionNative).not.toHaveBeenCalled();expect(mock.confirmAssistantAdmissionNative).not.toHaveBeenCalled();expect(mock.readAssistantAdmissionStatusNative).not.toHaveBeenCalled();
  });
  it("原生用户级预览、明确确认后切页不重发，原编号可手输冷读，工作区设置仍独立",async()=>{
    mock.nativeAssistantProbeAvailable.mockReturnValue(true);
    const probe_id="probe_"+"a".repeat(32), preview_digest="sha256:"+"b".repeat(64);
    const plan={probe_id,status:"reviewable",preview_digest,provider_id:"minimax",model:"synthetic-model",protocol:"anthropic-messages",endpoint_origin:"https://provider.test",endpoint_identity:"sha256:"+"c".repeat(64),credential_status:"not_checked",max_requests:2,per_request_max_output_tokens:1024,total_max_output_tokens:2048,per_request_max_input_tokens:4096,total_max_input_tokens:8192,max_wall_seconds:180,total_max_cost_usd:0};
    const receipt={probe_id,preview_digest,state:"unconfirmed",reserved_legs:1};
    mock.previewAssistantProbeNative.mockResolvedValueOnce(plan);
    let finish!:(v:typeof receipt)=>void;
    mock.confirmAssistantProbeNative.mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    mock.readAssistantProbeStatusNative.mockResolvedValueOnce(receipt);
    render(<App/>);await openModels();
    expect(screen.getByRole("region",{name:"用户级助手连接诊断"})).toBeVisible();
    expect(screen.getByTestId("provider-settings")).toBeVisible();
    expect(screen.queryByRole("region",{name:"用户级助手人工准入"})).toBeNull();
    expect(mock.previewAssistantAdmissionNative).not.toHaveBeenCalled();expect(mock.confirmAssistantAdmissionNative).not.toHaveBeenCalled();expect(mock.readAssistantAdmissionStatusNative).not.toHaveBeenCalled();
    expect(mock.previewAssistantProbeNative).not.toHaveBeenCalled();expect(mock.confirmAssistantProbeNative).not.toHaveBeenCalled();expect(mock.readAssistantProbeStatusNative).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button",{name:"预览合成准入探测"}));
    const confirm=await screen.findByRole("button",{name:"确认发送合成探测（最多两次请求）"});
    expect(screen.getByText("计划编号："+probe_id)).toBeVisible();
    expect(mock.previewAssistantProbeNative.mock.calls).toEqual([[]]);
    expect(mock.confirmAssistantProbeNative).not.toHaveBeenCalled();
    fireEvent.click(confirm);
    expect(mock.confirmAssistantProbeNative).toHaveBeenCalledTimes(1);expect(mock.confirmAssistantProbeNative).toHaveBeenCalledWith({probe_id,preview_digest});
    fireEvent.click(screen.getByRole("button",{name:"常规"}));
    await act(async()=>finish(receipt));
    expect(screen.queryByRole("region",{name:"用户级助手连接诊断"})).toBeNull();
    fireEvent.click(screen.getByRole("button",{name:"模型与供应商"}));
    expect(await screen.findByRole("region",{name:"用户级助手连接诊断"})).toBeVisible();
    expect(screen.getByTestId("provider-settings")).toBeVisible();
    expect(mock.previewAssistantProbeNative).toHaveBeenCalledTimes(1);expect(mock.confirmAssistantProbeNative).toHaveBeenCalledTimes(1);expect(mock.readAssistantProbeStatusNative).not.toHaveBeenCalled();
    const field=screen.getByLabelText("探测回执编号");expect(field).toHaveValue("");
    fireEvent.change(field,{target:{value:probe_id}});
    fireEvent.click(screen.getByRole("button",{name:"查询指定回执"}));
    expect(mock.readAssistantProbeStatusNative).toHaveBeenCalledTimes(1);expect(mock.readAssistantProbeStatusNative).toHaveBeenCalledWith(probe_id);
    expect(await screen.findByText("回执编号："+probe_id)).toBeVisible();
    expect(screen.getByText(/本机探测结果尚未明确/)).toBeVisible();
    expect(mock.previewAssistantProbeNative).toHaveBeenCalledTimes(1);expect(mock.confirmAssistantProbeNative).toHaveBeenCalledTimes(1);
    expect(mock.startRun).not.toHaveBeenCalled();expect(mock.resumeRun).not.toHaveBeenCalled();
  });
  it("通过原探测不自动准入；独立明确原号核对、确认后切页，重进手动冷读决定不再发送",async()=>{
    mock.nativeAssistantProbeAvailable.mockReturnValue(true);mock.nativeAssistantAdmissionAvailable.mockReturnValue(true);
    const probe_id="probe_"+"e".repeat(32), hash=(c:string)=>"sha256:"+c.repeat(64);
    const preview_digest=hash("1"), evidence_fingerprint=hash("2"), endpoint_identity=hash("3"), review_digest=hash("4"), decision_fingerprint=hash("5");
    const target={provider_id:"synthetic",model:"synthetic-test",protocol:"anthropic-messages",endpoint_origin:"https://provider.test",endpoint_identity};
    mock.previewAssistantProbeNative.mockResolvedValueOnce({probe_id,status:"reviewable",preview_digest,...target,credential_status:"not_checked",max_requests:2,per_request_max_output_tokens:1024,total_max_output_tokens:2048,per_request_max_input_tokens:4096,total_max_input_tokens:8192,max_wall_seconds:180,total_max_cost_usd:0});
    mock.confirmAssistantProbeNative.mockResolvedValueOnce({probe_id,preview_digest,state:"completed",reserved_legs:2,observation:{result:"pass",request_count:2,legs:[1,2].map(request=>({request,input_tokens:50,output_tokens:25,total_tokens:75,usage_known:true})),evidence_fingerprint}});
    mock.previewAssistantAdmissionNative.mockResolvedValueOnce({probe_id,probe_preview_digest:preview_digest,evidence_fingerprint,status:"reviewable",...target,admission_mode:"required",current_decision:"none",review_digest});
    const applied={probe_id,review_digest,state:"admitted",decision_fingerprint,head_fingerprint:decision_fingerprint,head_decision:"admitted"};
    let finish!:(value:typeof applied)=>void;mock.confirmAssistantAdmissionNative.mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
    mock.readAssistantAdmissionStatusNative.mockResolvedValueOnce(applied);
    render(<App/>);await openModels();
    expect(screen.getByRole("region",{name:"用户级助手人工准入"})).toBeVisible();
    expect(mock.previewAssistantAdmissionNative).not.toHaveBeenCalled();expect(mock.confirmAssistantAdmissionNative).not.toHaveBeenCalled();expect(mock.readAssistantAdmissionStatusNative).not.toHaveBeenCalled();
    const admissionField=screen.getByLabelText("原探测回执编号");expect(admissionField).toHaveValue("");
    fireEvent.click(screen.getByRole("button",{name:"预览合成准入探测"}));
    fireEvent.click(await screen.findByRole("button",{name:"确认发送合成探测（最多两次请求）"}));
    expect(await screen.findByText("合成探测通过；此回执不等于准入决定。")).toBeVisible();
    expect(admissionField).toHaveValue("");
    expect(mock.previewAssistantAdmissionNative).not.toHaveBeenCalled();expect(mock.confirmAssistantAdmissionNative).not.toHaveBeenCalled();expect(mock.readAssistantAdmissionStatusNative).not.toHaveBeenCalled();
    expect(screen.getByRole("button",{name:"预览模型准入"})).toBeDisabled();
    fireEvent.change(admissionField,{target:{value:probe_id}});
    fireEvent.click(screen.getByRole("button",{name:"预览模型准入"}));
    const admit=await screen.findByRole("button",{name:"确认首个模型准入"});
    expect(mock.previewAssistantAdmissionNative.mock.calls).toEqual([[probe_id]]);expect(mock.confirmAssistantAdmissionNative).not.toHaveBeenCalled();
    fireEvent.click(admit);
    expect(mock.confirmAssistantAdmissionNative).toHaveBeenCalledTimes(1);expect(mock.confirmAssistantAdmissionNative).toHaveBeenCalledWith({probe_id,review_digest});
    fireEvent.click(screen.getByRole("button",{name:"常规"}));await act(async()=>finish(applied));
    expect(screen.queryByRole("region",{name:"用户级助手人工准入"})).toBeNull();
    fireEvent.click(screen.getByRole("button",{name:"模型与供应商"}));
    expect(await screen.findByRole("region",{name:"用户级助手人工准入"})).toBeVisible();
    const resumed=screen.getByLabelText("原探测回执编号");expect(resumed).toHaveValue("");
    expect(mock.previewAssistantAdmissionNative).toHaveBeenCalledTimes(1);expect(mock.confirmAssistantAdmissionNative).toHaveBeenCalledTimes(1);expect(mock.readAssistantAdmissionStatusNative).not.toHaveBeenCalled();
    fireEvent.change(resumed,{target:{value:probe_id}});fireEvent.click(screen.getByRole("button",{name:"查询原准入状态"}));
    expect(await screen.findByText("本机准入决定状态")).toBeVisible();
    expect(mock.readAssistantAdmissionStatusNative.mock.calls).toEqual([[probe_id]]);
    expect(mock.previewAssistantProbeNative).toHaveBeenCalledTimes(1);expect(mock.confirmAssistantProbeNative).toHaveBeenCalledTimes(1);expect(mock.readAssistantProbeStatusNative).not.toHaveBeenCalled();
    expect(mock.previewAssistantAdmissionNative).toHaveBeenCalledTimes(1);expect(mock.confirmAssistantAdmissionNative).toHaveBeenCalledTimes(1);
    expect(mock.startRun).not.toHaveBeenCalled();expect(mock.resumeRun).not.toHaveBeenCalled();
  });
});

describe("原生独立个人首轮对话",()=>{
  beforeEach(()=>{vi.clearAllMocks();setup();});
  function nativeHost(){
    const win=window as Window&{__YIFOLD_HOST__?:string};const previous=win.__YIFOLD_HOST__;win.__YIFOLD_HOST__="wails";
    return ()=>{if(previous===undefined)delete win.__YIFOLD_HOST__;else win.__YIFOLD_HOST__=previous;};
  }
  it("原生缺少全部能力时不展示个人发送入口",async()=>{
    const restore=nativeHost();try{render(<App/>);await screen.findByRole("heading",{name:"今日关注"});
    expect(screen.queryByRole("region",{name:"本机个人对话"})).toBeNull();expect(mock.previewPersonalChatNative).not.toHaveBeenCalled();expect(mock.confirmPersonalChatNative).not.toHaveBeenCalled();}finally{restore();}
  });
  it("仅原生续问能力可用时入口独立，进入今日关注不自动读取历史或填原号",async()=>{
    mock.nativePersonalChatContinuationAvailable.mockReturnValue(true);
    const restore=nativeHost();try{render(<App/>);await screen.findByRole("heading",{name:"今日关注"});
      const next=screen.getByRole("region",{name:"继续原个人对话"});
      expect(screen.queryByRole("region",{name:"本机个人对话"})).toBeNull();
      expect(within(next).getByLabelText("续问原对话编号")).toHaveValue("");
      expect(mock.readPersonalChatConversationNative).not.toHaveBeenCalled();expect(mock.previewPersonalChatContinuationNative).not.toHaveBeenCalled();expect(mock.confirmPersonalChatContinuationNative).not.toHaveBeenCalled();
    }finally{restore();}
  });
  it.each(["completed","transport-error"] as const)("个人对话保持原调用：%s，切页、异步工作区与旧总览不得隐藏",async status=>{
    mock.nativePersonalChatAvailable.mockReturnValue(true);
    mock.nativePersonalChatContinuationAvailable.mockReturnValue(true);
    mock.listRecentProjects.mockResolvedValue([{path:"/tmp/yifold-a",name:"yifold-a",pinned:false,archived:false,last_used:""},{path:"/tmp/yifold-b",name:"yifold-b",pinned:false,archived:false,last_used:""}]);
    mock.readAttention.mockRejectedValue(new Error("合成旧关注失败"));
    const chat_id="chat_123_"+"a".repeat(22),run_id="run_123_"+"b".repeat(22),review_digest="sha256:"+"c".repeat(64),endpoint_digest="sha256:"+"d".repeat(64);
    const created_at=new Date(Date.now()-1000).toISOString(),valid_until=new Date(Date.parse(created_at)+300000).toISOString(),role="organizer",question="合成首轮问题";
    const provider_id="demo-provider",model="fixture-model",protocol="openai-chat-completions";
    const q={role,question},plan={...q,chat_id,run_id,review_digest,created_at,valid_until,status:"reviewable",provider_id,model,protocol,endpoint_origin:"https://example.org",endpoint_digest,admission_mode:"required",admission_state:"admitted",credential_status:"not_checked",max_requests:1,max_input_tokens:24000,max_prompt_tokens:12000,max_output_tokens:2000,max_wall_seconds:180,max_cost_usd:1};
    mock.previewPersonalChatNative.mockResolvedValueOnce(plan);
    let finish!:(v:unknown)=>void,fail!:(error:Error)=>void;mock.confirmPersonalChatNative.mockReturnValueOnce(new Promise((resolve,reject)=>{finish=resolve;fail=reject;}));
    mock.requestPersonalChatStopNative.mockResolvedValueOnce({chat_id,review_digest,status:"stopping"});
    mock.readPersonalChatStatusNative.mockResolvedValueOnce({chat_id,review_digest,status:"stopping"}).mockResolvedValueOnce({chat_id,status:"unconfirmed",role,review_digest,run_id});
    const restore=nativeHost();
    try{
      render(<App/>);await screen.findByRole("heading",{name:"今日关注"});await screen.findByText(/个人清单读取失败/);
      const chat=screen.getByRole("region",{name:"本机个人对话"});
      const continuation=screen.getByRole("region",{name:"继续原个人对话"});
      expect(within(continuation).getByLabelText("续问原对话编号")).toHaveValue("");
      expect(mock.readPersonalChatConversationNative).not.toHaveBeenCalled();
      const sidebar=screen.getByRole("complementary",{name:"项目与会话"}),settings=within(sidebar).getByRole("button",{name:"设置"}),other=await within(sidebar).findByRole("button",{name:"yifold-b"});
      await waitFor(()=>expect(mock.observeWorkspace).toHaveBeenCalledWith("/tmp/yifold-a"));
      expect(mock.previewPersonalChatNative).not.toHaveBeenCalled();expect(mock.confirmPersonalChatNative).not.toHaveBeenCalled();
      fireEvent.change(within(chat).getByLabelText("个人助手角色"),{target:{value:role}});
      fireEvent.change(within(chat).getByLabelText("本次问题"),{target:{value:question}});
      fireEvent.click(within(chat).getByRole("button",{name:"预览个人对话发送计划"}));
      const consent=await within(chat).findByRole("checkbox",{name:"我同意仅发送本次问题给上述模型"});
      expect(mock.previewPersonalChatNative.mock.calls).toEqual([[q]]);
      const send=within(chat).getByRole("button",{name:"确认发送一次个人对话"});expect(send).toBeDisabled();
      fireEvent.click(consent);fireEvent.click(send);
      expect(mock.confirmPersonalChatNative.mock.calls).toEqual([[{...q,chat_id,run_id,created_at,valid_until,review_digest,allow_model_send:true}]]);
      expect(sidebar).toHaveAttribute("inert");expect(screen.getByText(/原个人对话调用仍在核对/)).toBeVisible();
      expect(within(continuation).getByLabelText("续问原对话编号")).toBeDisabled();
      fireEvent.click(settings);fireEvent.click(other);fireEvent.click(screen.getByTestId("new-session"));
      for(const key of ["Escape",",","k"])fireEvent.keyDown(window,{key,metaKey:true});
      expect(screen.getByRole("region",{name:"本机个人对话"})).toBe(chat);expect(mock.observeWorkspace).not.toHaveBeenCalledWith("/tmp/yifold-b");
      expect(screen.queryByRole("dialog",{name:"全局命令面板"})).toBeNull();
      if(status==="transport-error"){await act(async()=>fail(new Error("合成运输异常")));await within(chat).findByRole("alert");expect(sidebar).toHaveAttribute("inert");}
      const stop=within(chat).getByRole("button",{name:"请求停止原对话"});expect(stop).toBeEnabled();fireEvent.click(stop);
      await waitFor(()=>expect(mock.requestPersonalChatStopNative.mock.calls).toEqual([[{chat_id,review_digest}]]));expect(sidebar).toHaveAttribute("inert");
      const lookup=within(chat).getByRole("button",{name:"只读核对原对话状态"});
      if(status==="completed"){
        await act(async()=>finish({chat_id,run_id,role,review_digest,question,answer:"合成答复",provider_id,model,protocol,status:"completed",verification:"synthetic",usage:{prompt_tokens:10,completion_tokens:20,total_tokens:30}}));
        await within(chat).findByText("合成答复");
      }else{
        expect(within(chat).getByLabelText("原对话编号（只读核对）")).toBeDisabled();
        fireEvent.click(lookup);await waitFor(()=>expect(lookup).toBeEnabled());expect(sidebar).toHaveAttribute("inert");
        fireEvent.click(lookup);
      }
      await waitFor(()=>expect(sidebar).not.toHaveAttribute("inert"));
      expect(within(continuation).getByLabelText("续问原对话编号")).toBeEnabled();
      expect(within(continuation).getByLabelText("续问原对话编号")).toHaveValue("");
      expect(mock.readPersonalChatConversationNative).not.toHaveBeenCalled();expect(mock.previewPersonalChatContinuationNative).not.toHaveBeenCalled();
      expect(within(chat).getByLabelText("原对话编号（只读核对）")).toHaveValue(chat_id);
      expect(mock.confirmPersonalChatNative).toHaveBeenCalledTimes(1);expect(mock.requestPersonalChatStopNative).toHaveBeenCalledTimes(1);
      expect(mock.startRun).not.toHaveBeenCalled();expect(mock.readPersonalMemoryListNative).not.toHaveBeenCalled();expect(mock.previewSignalWatchNative).not.toHaveBeenCalled();
      fireEvent.click(settings);expect(screen.queryByRole("region",{name:"本机个人对话"})).toBeNull();
    }finally{restore();}
  });
  it("首次调用完成不得解除同时确认在途的另一原续问owner，仍可明确停止后同编号冷读解除",async()=>{
    mock.nativePersonalChatAvailable.mockReturnValue(true);mock.nativePersonalChatContinuationAvailable.mockReturnValue(true);
    const chat_id="chat_123_"+"a".repeat(22),run_id="run_123_"+"b".repeat(22),review_digest="sha256:"+"c".repeat(64),endpoint_digest="sha256:"+"d".repeat(64);
    const prior_chat="chat_456_"+"e".repeat(22),prior_run="run_456_"+"f".repeat(22),prior_proof="sha256:"+"a".repeat(64);
    const created_at=new Date(Date.now()-1000).toISOString(),valid_until=new Date(Date.parse(created_at)+300000).toISOString(),role="organizer",question="独立首轮";
    const provider_id="fixture-provider",model="fixture-model",protocol="openai-chat-completions",q={role,question};
    mock.previewPersonalChatNative.mockResolvedValueOnce({...q,chat_id,run_id,review_digest,created_at,valid_until,status:"reviewable",provider_id,model,protocol,endpoint_origin:"https://example.org",endpoint_digest,admission_mode:"required",admission_state:"admitted",credential_status:"not_checked",max_requests:1,max_input_tokens:24000,max_prompt_tokens:12000,max_output_tokens:2000,max_wall_seconds:180,max_cost_usd:1});
    let firstDone!:(v:unknown)=>void,coldDone!:(v:unknown)=>void;
    mock.confirmPersonalChatNative.mockReturnValueOnce(new Promise(resolve=>{firstDone=resolve;}));
    mock.readPersonalChatTurnStatusNative.mockReturnValueOnce(new Promise(resolve=>{coldDone=resolve;})).mockResolvedValueOnce({chat_id:prior_chat,run_id:prior_run,status:"not_found"});
    mock.requestPersonalChatTurnStopNative.mockResolvedValueOnce({chat_id:prior_chat,run_id:prior_run,review_digest:prior_proof,status:"stopping"});
    const restore=nativeHost();
    try{
      render(<App/>);await screen.findByRole("heading",{name:"今日关注"});await waitFor(()=>expect(mock.observeWorkspace).toHaveBeenCalledWith("/tmp/yifold-a"));
      const first=screen.getByRole("region",{name:"本机个人对话"}),next=screen.getByRole("region",{name:"继续原个人对话"}),sidebar=screen.getByRole("complementary",{name:"项目与会话"});
      fireEvent.change(within(next).getByLabelText("续问原对话编号（只读核对）"),{target:{value:prior_chat}});
      fireEvent.change(within(next).getByLabelText("原续问运行编号（只读核对）"),{target:{value:prior_run}});
      fireEvent.click(within(next).getByRole("button",{name:"只读核对原续问状态"}));
      expect(mock.readPersonalChatTurnStatusNative.mock.calls).toEqual([[{chat_id:prior_chat,run_id:prior_run}]]);
      fireEvent.change(within(first).getByLabelText("个人助手角色"),{target:{value:role}});
      fireEvent.change(within(first).getByLabelText("本次问题"),{target:{value:question}});
      fireEvent.click(within(first).getByRole("button",{name:"预览个人对话发送计划"}));
      fireEvent.click(await within(first).findByRole("checkbox",{name:"我同意仅发送本次问题给上述模型"}));
      fireEvent.click(within(first).getByRole("button",{name:"确认发送一次个人对话"}));
      expect(sidebar).toHaveAttribute("inert");
      await act(async()=>coldDone({chat_id:prior_chat,run_id:prior_run,review_digest:prior_proof,status:"running"}));
      const stop=await within(next).findByRole("button",{name:"请求停止原续问"});expect(stop).toBeEnabled();
      expect(within(first).getByRole("button",{name:"请求停止原对话"})).toBeEnabled();
      await act(async()=>firstDone({chat_id,run_id,role,review_digest,question,answer:"独立首轮答复",provider_id,model,protocol,status:"completed",verification:"synthetic",usage:{prompt_tokens:10,completion_tokens:20,total_tokens:30}}));
      await within(first).findByText("独立首轮答复");
      expect(sidebar).toHaveAttribute("inert");expect(within(first).getByLabelText("本次问题")).toBeDisabled();
      fireEvent.keyDown(window,{key:"Escape"});expect(screen.getByRole("region",{name:"继续原个人对话"})).toBe(next);
      fireEvent.click(stop);await waitFor(()=>expect(mock.requestPersonalChatTurnStopNative.mock.calls).toEqual([[{chat_id:prior_chat,run_id:prior_run,review_digest:prior_proof}]]));
      const lookup=within(next).getByRole("button",{name:"只读核对原续问状态"});await waitFor(()=>expect(lookup).toBeEnabled());fireEvent.click(lookup);
      await waitFor(()=>expect(sidebar).not.toHaveAttribute("inert"));
      expect(mock.readPersonalChatTurnStatusNative.mock.calls).toEqual([[{chat_id:prior_chat,run_id:prior_run}],[{chat_id:prior_chat,run_id:prior_run}]]);
      expect(mock.confirmPersonalChatNative).toHaveBeenCalledTimes(1);expect(mock.readPersonalChatConversationNative).not.toHaveBeenCalled();expect(mock.confirmPersonalChatContinuationNative).not.toHaveBeenCalled();expect(mock.startRun).not.toHaveBeenCalled();
    }finally{restore();}
  });
});

describe("原生独立个人资料库设置",()=>{
  beforeEach(()=>{vi.clearAllMocks();setup();});
  const openSettings=async()=>{await screen.findByRole("heading",{name:"今天想让 YiFold 做什么？"});fireEvent.click(screen.getByRole("button",{name:"设置"}));await screen.findByRole("navigation",{name:"设置分类"});};
  it("非原生不显示个人资料库导航，既有记忆与模型设置不受影响",async()=>{
    render(<App/>);await openSettings();
    expect(screen.queryByRole("button",{name:"个人资料库"})).toBeNull();
    expect(screen.getByRole("button",{name:"记忆"})).toBeVisible();expect(screen.getByRole("button",{name:"模型与供应商"})).toBeVisible();
    expect(mock.readPersonalMemoryListNative).not.toHaveBeenCalled();expect(mock.readPersonalMemoryDetailNative).not.toHaveBeenCalled();expect(mock.previewPersonalMemoryChangeNative).not.toHaveBeenCalled();expect(mock.confirmPersonalMemoryChangeNative).not.toHaveBeenCalled();
  });
  it.each([
    [true, false, false, false, false], [false, true, false, false, false], [false, false, true, false, false], [false, false, false, true, false], [false,false,false,false,true], [true,true,true,true,true],
  ])("原生能力分别决定资料/取材/跟踪/控制/值守入口：%s/%s/%s/%s/%s；打开和重进都不执行操作", async (memory, source, mandate, control, watch) => {
    mock.nativePersonalRecordsAvailable.mockReturnValue(memory);
    mock.nativePublicSourceAvailable.mockReturnValue(source);
    mock.nativeSignalMandateAvailable.mockReturnValue(mandate);
    mock.nativeSignalMandateControlAvailable.mockReturnValue(control);
    mock.nativeSignalWatchAvailable.mockReturnValue(watch);
    render(<App/>); await openSettings();
    const personal = screen.getByRole("button", {name:"个人资料库"});
    for (let visit = 0; visit < 2; visit++) {
      fireEvent.click(personal);
      expect(Boolean(screen.queryByLabelText("选择资料角色"))).toBe(memory);
      expect(Boolean(screen.queryByRole("region",{name:"采集公开来源"}))).toBe(source);
      expect(Boolean(screen.queryByRole("region",{name:"从已存信号建立跟踪"}))).toBe(mandate);
      const manager=screen.queryByRole("region",{name:"原委托检查与控制"});
      expect(Boolean(manager)).toBe(control);
      const watcher=screen.queryByRole("region",{name:"前台限时值守"});
      expect(Boolean(watcher)).toBe(watch);
      if(watcher){
        const original=within(watcher).getByLabelText("值守原委托编号");
        expect(original).toHaveValue("");
        expect(within(watcher).getByRole("button",{name:"读取值守原委托"})).toBeDisabled();
        fireEvent.change(original,{target:{value:"mandate_123_"+"b".repeat(22)}});
        expect(within(watcher).getByRole("button",{name:"读取值守原委托"})).toBeEnabled();
      }
      if (manager) {
        const original=within(manager).getByLabelText("原委托编号");
        expect(original).toHaveValue("");
        expect(within(manager).getByRole("button",{name:"读取原委托状态"})).toBeDisabled();
        fireEvent.change(original,{target:{value:"mandate_123_"+"a".repeat(22)}});
        expect(within(manager).getByRole("button",{name:"读取原委托状态"})).toBeEnabled();
      }
      if (memory) fireEvent.change(screen.getByLabelText("选择资料角色"),{target:{value:"organizer"}});
      if (source) expect(screen.getByRole("button",{name:"读取公开摘录（联网一次）"})).toBeDisabled();
      if (mandate) expect(screen.getByRole("button",{name:"读取探索助手的信号列表"})).toBeEnabled();
      fireEvent.click(screen.getByRole("button", {name:"常规"}));
      expect(screen.queryByRole("region",{name:"采集公开来源"})).toBeNull();
      expect(screen.queryByRole("region",{name:"从已存信号建立跟踪"})).toBeNull();
      expect(screen.queryByRole("region",{name:"原委托检查与控制"})).toBeNull();
      expect(screen.queryByRole("region",{name:"前台限时值守"})).toBeNull();
    }
    for (const fn of [mock.readPersonalMemoryListNative, mock.readPersonalMemoryDetailNative,
      mock.previewPublicSourceNative, mock.confirmPublicSourceNative, mock.previewSignalMandateNative,
      mock.confirmSignalMandateNative, mock.readSignalMandateStatusNative, mock.tickSignalMandateNative, mock.controlSignalMandateNative, mock.previewSignalWatchNative,mock.startSignalWatchNative,mock.requestSignalWatchStopNative,mock.readSignalWatchStatusNative,mock.startRun]) {
      expect(fn).not.toHaveBeenCalled();
    }
  });
  it.each(["ended","unconfirmed","transport-error"] as const)("前台值守保持原控件，Stop响应不释放导航锁，原Start结算或明确同号冷读非运行才释放：%s",async status=>{
    mock.nativeSignalWatchAvailable.mockReturnValue(true);
    mock.nativeSignalMandateControlAvailable.mockReturnValue(true);
    const id="mandate_123_"+"a".repeat(22),watch_id="watch_"+"b".repeat(64),review_digest="sha256:"+"c".repeat(64);
    const created_at=new Date(Date.now()-120000).toISOString(),mandate_until=new Date(Date.now()+7200000).toISOString(),next_at=new Date(Date.now()-60000).toISOString();
    const source_url="https://example.org/watch",record_id="item_123_"+"d".repeat(22),match="合成",interval_ns=900000000000;
    const s={mandate_id:id,status:"created",state:"active",phase:"due",revision:5,title:"合成前台值守",record_id,interval_ns,checks:8,checks_performed:0,created_at,until:mandate_until,next_at,source_url,match,tick_allowed:true};
    mock.readSignalMandateStatusNative.mockResolvedValueOnce(s);
    const now=new Date(),q={mandate_id:id,revision:5,duration_minutes:60,max_checks:3};
    const p={...q,status:"reviewable",watch_id,review_digest,record_id,source_url,match,checks:8,checks_performed:0,interval_ns,next_at,mandate_until,created_at:now.toISOString(),until:new Date(now.getTime()+3600000).toISOString(),valid_until:new Date(now.getTime()+300000).toISOString()};
    mock.previewSignalWatchNative.mockResolvedValueOnce(p);
    let finish!:(r:unknown)=>void,fail!:(reason:Error)=>void;mock.startSignalWatchNative.mockReturnValueOnce(new Promise((resolve,reject)=>{finish=resolve;fail=reject;}));
    mock.requestSignalWatchStopNative.mockResolvedValueOnce({watch_id,review_digest,status:"stopping"});
    const result={watch_id,review_digest,mandate_id:id,base_revision:5,last_revision:status==="ended"?7:6,started_at:p.created_at,until:p.until,max_checks:3,checks_attempted:2,checks_confirmed:status==="ended"?2:1,status:status==="ended"?"ended":"unconfirmed",reason:status==="ended"?"cancelled":"unknown",last_result:"same"};
    if(status==="transport-error")mock.readSignalWatchStatusNative.mockResolvedValueOnce({watch_id,review_digest,status:"stopping"});
    mock.readSignalWatchStatusNative.mockResolvedValueOnce(result);
    render(<App/>);await openSettings();fireEvent.click(screen.getByRole("button",{name:"个人资料库"}));
    const watcher=screen.getByRole("region",{name:"前台限时值守"});
    expect(mock.readSignalMandateStatusNative).not.toHaveBeenCalled();fireEvent.change(within(watcher).getByLabelText("值守原委托编号"),{target:{value:id}});
    fireEvent.click(within(watcher).getByRole("button",{name:"读取值守原委托"}));expect(mock.readSignalMandateStatusNative.mock.calls).toEqual([[id]]);
    fireEvent.change(await within(watcher).findByLabelText("本次最多检查次数"),{target:{value:"3"}});
    fireEvent.click(within(watcher).getByRole("button",{name:"预览前台值守"}));
    const start=await within(watcher).findByRole("button",{name:"确认启动前台值守（允许公开读取）"});
    expect(mock.previewSignalWatchNative.mock.calls).toEqual([[q]]);expect(mock.startSignalWatchNative).not.toHaveBeenCalled();
    fireEvent.click(start);
    expect(mock.startSignalWatchNative.mock.calls).toEqual([[{...q,watch_id,created_at:p.created_at,until:p.until,valid_until:p.valid_until,review_digest,allow_public_read:true}]]);
    const stop=within(watcher).getByRole("button",{name:"请求停止原值守"});
    for(const name of ["常规","关闭设置","← 返回工作区"])expect(screen.getByRole("button",{name:new RegExp("^"+name+"$")})).toBeDisabled();
    expect(within(screen.getByRole("region",{name:"原委托检查与控制"})).getByLabelText("原委托编号")).toBeDisabled();
    for(const key of ["Escape",",","k"])fireEvent.keyDown(window,{key,metaKey:true});
    expect(screen.getByRole("region",{name:"前台限时值守"})).toBe(watcher);
    expect(screen.queryByRole("dialog",{name:"全局命令面板"})).toBeNull();
    expect(stop).toBeEnabled();
    if(status==="transport-error"){
      await act(async()=>fail(new Error("合成RPC传输中断")));
      await within(watcher).findByRole("alert");
      expect(screen.getByRole("button",{name:"关闭设置"})).toBeDisabled();
      expect(within(watcher).getByLabelText("原值守编号（只读核对）")).toBeDisabled();
      expect(within(watcher).getByRole("button",{name:"只读核对原值守状态"})).toBeEnabled();
    }
    fireEvent.click(within(watcher).getByRole("button",{name:"请求停止原值守"}));
    expect(await within(watcher).findByText(/已核对本次停止请求/)).toBeVisible();expect(mock.requestSignalWatchStopNative.mock.calls).toEqual([[{watch_id,review_digest}]]);
    expect(screen.getByRole("button",{name:"关闭设置"})).toBeDisabled();
    expect(screen.getByRole("button",{name:"常规"})).toBeDisabled();
    expect(mock.readSignalWatchStatusNative).not.toHaveBeenCalled();
    if(status==="transport-error"){
      fireEvent.click(within(watcher).getByRole("button",{name:"只读核对原值守状态"}));
      await waitFor(()=>expect(watcher.querySelector("dl")).toHaveTextContent("停止请求处理中"));
      expect(screen.getByRole("button",{name:"关闭设置"})).toBeDisabled();
      expect(within(watcher).getByLabelText("原值守编号（只读核对）")).toBeDisabled();
      fireEvent.click(within(watcher).getByRole("button",{name:"只读核对原值守状态"}));
    }else await act(async()=>finish(result));
    await waitFor(()=>expect(screen.getByRole("button",{name:"关闭设置"})).toBeEnabled());
    expect(within(watcher).getByLabelText("原值守编号（只读核对）")).toHaveValue(watch_id);
    await waitFor(()=>expect(watcher.querySelector("dl")).toHaveTextContent(status==="ended"?"值守已结束":"值守结果尚未核对"));
    if(status==="transport-error")expect(mock.readSignalWatchStatusNative.mock.calls).toEqual([[watch_id],[watch_id]]);
    else{
      expect(mock.readSignalWatchStatusNative).not.toHaveBeenCalled();
      fireEvent.click(within(watcher).getByRole("button",{name:"只读核对原值守状态"}));
      await waitFor(()=>expect(mock.readSignalWatchStatusNative.mock.calls).toEqual([[watch_id]]));
    }
    expect(mock.startSignalWatchNative).toHaveBeenCalledTimes(1);expect(mock.requestSignalWatchStopNative).toHaveBeenCalledTimes(1);
    expect(mock.tickSignalMandateNative).not.toHaveBeenCalled();expect(mock.controlSignalMandateNative).not.toHaveBeenCalled();
    expect(mock.startRun).not.toHaveBeenCalled();
    await waitFor(()=>expect(within(watcher).getByRole("button",{name:"只读核对原值守状态"})).toBeEnabled());
    fireEvent.click(screen.getByRole("button",{name:"常规"}));expect(screen.queryByRole("region",{name:"前台限时值守"})).toBeNull();
  });
  it("重开后明确冷读到原值守仍在运行，保持同号导航锁；错摘要不解除，明确非运行才释放",async()=>{
    mock.nativeSignalWatchAvailable.mockReturnValue(true);
    const watch_id="watch_"+"a".repeat(64),review_digest="sha256:"+"b".repeat(64);
    mock.readSignalWatchStatusNative.mockResolvedValueOnce({watch_id,review_digest,status:"running"}).mockResolvedValueOnce({watch_id,review_digest:"sha256:"+"c".repeat(64),status:"stopping"}).mockResolvedValueOnce({watch_id,status:"unconfirmed"});
    mock.requestSignalWatchStopNative.mockResolvedValueOnce({watch_id,review_digest,status:"stopping"});
    render(<App/>);await openSettings();fireEvent.click(screen.getByRole("button",{name:"个人资料库"}));
    const watcher=screen.getByRole("region",{name:"前台限时值守"}),input=within(watcher).getByLabelText("原值守编号（只读核对）"),read=within(watcher).getByRole("button",{name:"只读核对原值守状态"});
    fireEvent.change(input,{target:{value:watch_id}});expect(mock.readSignalWatchStatusNative).not.toHaveBeenCalled();fireEvent.click(read);
    const stop=await within(watcher).findByRole("button",{name:"请求停止原值守"});
    expect(input).toBeDisabled();expect(screen.getByRole("button",{name:"常规"})).toBeDisabled();
    fireEvent.keyDown(window,{key:"Escape"});expect(screen.getByRole("region",{name:"前台限时值守"})).toBe(watcher);
    fireEvent.click(stop);await within(watcher).findByText(/已核对本次停止请求/);
    expect(mock.requestSignalWatchStopNative.mock.calls).toEqual([[{watch_id,review_digest}]]);
    fireEvent.click(read);await within(watcher).findByRole("alert");expect(screen.getByRole("button",{name:"关闭设置"})).toBeDisabled();
    expect(input).toBeDisabled();
    fireEvent.click(read);await waitFor(()=>expect(screen.getByRole("button",{name:"关闭设置"})).toBeEnabled());
    expect(mock.readSignalWatchStatusNative.mock.calls).toEqual([[watch_id],[watch_id],[watch_id]]);
    expect(mock.startSignalWatchNative).not.toHaveBeenCalled();expect(mock.previewSignalWatchNative).not.toHaveBeenCalled();expect(mock.tickSignalMandateNative).not.toHaveBeenCalled();
  });
  it("仅手动读原号后预览单次检查，切页时迟到回执不会渗入重开的管理块或重发",async()=>{
    mock.nativeSignalMandateControlAvailable.mockReturnValue(true);
    mock.nativeSignalMandateAvailable.mockReturnValue(true);
    const id="mandate_123_"+"a".repeat(22);
    const view={mandate_id:id,status:"created",state:"active",phase:"due",revision:5,title:"合成跟踪",record_id:"item_123_"+"b".repeat(22),interval_ns:900000000000,checks:3,checks_performed:0,
      created_at:new Date(Date.now()-120000).toISOString(),until:new Date(Date.now()+3600000).toISOString(),next_at:new Date(Date.now()-60000).toISOString(),source_url:"https://example.org/change",match:"合成",tick_allowed:true};
    let complete!:(v:unknown)=>void;
    mock.readSignalMandateStatusNative.mockResolvedValueOnce(view);
    mock.tickSignalMandateNative.mockReturnValueOnce(new Promise(resolve=>{complete=resolve;}));
    render(<App/>);await openSettings();
    fireEvent.click(screen.getByRole("button",{name:"个人资料库"}));
    const manager=screen.getByRole("region",{name:"原委托检查与控制"});
    fireEvent.change(within(manager).getByLabelText("原委托编号"),{target:{value:id}});
    expect(mock.readSignalMandateStatusNative).not.toHaveBeenCalled();
    fireEvent.click(within(manager).getByRole("button",{name:"读取原委托状态"}));
    expect(mock.readSignalMandateStatusNative.mock.calls).toEqual([[id]]);
    const preview=await within(manager).findByRole("button",{name:"预览单次公开检查"});
    fireEvent.click(preview);
    expect(mock.tickSignalMandateNative).not.toHaveBeenCalled();
    fireEvent.click(within(manager).getByRole("button",{name:"确认公开检查（联网一次）"}));
    expect(mock.tickSignalMandateNative.mock.calls).toEqual([[{mandate_id:id,revision:5,allow_public_read:true}]]);
    fireEvent.click(screen.getByRole("button",{name:"常规"}));fireEvent.click(screen.getByRole("button",{name:"个人资料库"}));
    const reopened=screen.getByRole("region",{name:"原委托检查与控制"});
    expect(within(reopened).getByLabelText("原委托编号")).toHaveValue("");
    await act(async()=>complete({mandate_id:id,status:"applied",action:"tick",base_revision:5,new_revision:6,view:{...view,revision:6,checks_performed:1,phase:"waiting",tick_allowed:false,last_check:{at:new Date().toISOString(),result:"same",digest:"sha256:"+"c".repeat(64)},next_at:new Date(Date.now()+900000).toISOString()}}));
    expect(within(reopened).queryByText("合成跟踪")).toBeNull();
    expect(mock.readSignalMandateStatusNative).toHaveBeenCalledTimes(1);
    expect(mock.tickSignalMandateNative).toHaveBeenCalledTimes(1);
    expect(mock.controlSignalMandateNative).not.toHaveBeenCalled();
    expect(mock.confirmSignalMandateNative).not.toHaveBeenCalled();
    expect(mock.startRun).not.toHaveBeenCalled();
  });
  it("在其他角色旁保存探索信号后，不把记录传入跟踪、不自动读列表或创建委托", async () => {
    mock.nativePersonalRecordsAvailable.mockReturnValue(true);
    mock.nativePublicSourceAvailable.mockReturnValue(true);
    mock.nativeSignalMandateAvailable.mockReturnValue(true);
    mock.nativeSignalMandateControlAvailable.mockReturnValue(true);
    const q = {url:"https://example.org/update",match:"合成更新",kind:"signal",allow_public_read:true};
    const proof = {base_digest:"sha256:"+"a".repeat(64),source_digest:"sha256:"+"b".repeat(64),review_digest:"sha256:"+"c".repeat(64)};
    const observed_at = new Date(Date.now()-1000).toISOString();
    const record_id = "item_123_"+ "y".repeat(22);
    mock.previewPublicSourceNative.mockResolvedValueOnce({...q,...proof,observed_at,status:"reviewable",excerpt:"合成更新：仅本机测试"});
    mock.confirmPublicSourceNative.mockResolvedValueOnce({...proof,record_id,kind:q.kind,url:q.url,new_digest:"sha256:"+"d".repeat(64),observed_at,expires_at:new Date(Date.now()+60_000).toISOString(),state:"applied"});
    render(<App/>); await openSettings();
    fireEvent.click(screen.getByRole("button",{name:"个人资料库"}));
    fireEvent.change(screen.getByLabelText("选择资料角色"),{target:{value:"organizer"}});
    fireEvent.change(screen.getByLabelText("公开网址"),{target:{value:q.url}});
    fireEvent.change(screen.getByLabelText("摘录定位词"),{target:{value:q.match}});
    fireEvent.change(screen.getByLabelText("摘录类型"),{target:{value:q.kind}});
    fireEvent.click(screen.getByRole("button",{name:"读取公开摘录（联网一次）"}));
    const save = await screen.findByRole("button",{name:"确认保存摘录（再次联网）"});
    expect(mock.previewPublicSourceNative.mock.calls).toEqual([[q]]);
    expect(mock.confirmPublicSourceNative).not.toHaveBeenCalled();
    fireEvent.click(save);
    expect(await screen.findByText(new RegExp("摘录已保存.*"+record_id))).toBeVisible();
    expect(mock.confirmPublicSourceNative.mock.calls).toEqual([[{...q,...proof}]]);
    const tracker = screen.getByRole("region",{name:"从已存信号建立跟踪"});
    expect(tracker).not.toHaveTextContent(record_id);
    expect(within(screen.getByRole("region",{name:"原委托检查与控制"})).getByLabelText("原委托编号")).toHaveValue("");
    expect(mock.tickSignalMandateNative).not.toHaveBeenCalled();expect(mock.controlSignalMandateNative).not.toHaveBeenCalled();
    expect(Array.from(tracker.querySelectorAll("input, select, textarea")).map(el=>(el as HTMLInputElement).value)).not.toContain(record_id);
    expect(mock.readPersonalMemoryListNative).not.toHaveBeenCalled();
    expect(mock.previewSignalMandateNative).not.toHaveBeenCalled();
    expect(mock.confirmSignalMandateNative).not.toHaveBeenCalled();
    expect(mock.readSignalMandateStatusNative).not.toHaveBeenCalled();
  });
  it("今日关注个人资料快入口只在明确点击后导航，不自动读取资料",async()=>{
    mock.nativePersonalRecordsAvailable.mockReturnValue(true);
    const win=window as Window&{__YIFOLD_HOST__?:string};const previous=win.__YIFOLD_HOST__;win.__YIFOLD_HOST__="wails";
    try{
      render(<App/>);
      const entry=await screen.findByRole("button",{name:"管理个人资料"});
      expect(mock.readPersonalMemoryListNative).not.toHaveBeenCalled();expect(screen.queryByLabelText("选择资料角色")).toBeNull();
      fireEvent.click(entry);expect(await screen.findByLabelText("选择资料角色")).toHaveValue("");
      expect(mock.readPersonalMemoryListNative).not.toHaveBeenCalled();expect(mock.readPersonalMemoryDetailNative).not.toHaveBeenCalled();expect(mock.previewPersonalMemoryChangeNative).not.toHaveBeenCalled();expect(mock.confirmPersonalMemoryChangeNative).not.toHaveBeenCalled();
    }finally{if(previous===undefined)delete win.__YIFOLD_HOST__;else win.__YIFOLD_HOST__=previous;}
  });
  it("原生明确手选角色后才读资料，跨角色迟到/切出重开清旧图，不传工作区",async()=>{
    mock.nativePersonalRecordsAvailable.mockReturnValue(true);
    const base_digest="sha256:"+"1".repeat(64),created_at=new Date(Date.now()-60_000).toISOString(),expires_at=new Date(Date.now()+60_000).toISOString();
    const item=(letter:string,kind:string,text_preview:string)=>({id:"item_123456789_"+letter.repeat(22),kind,text_preview,truncated:false,created_at,expires_at,state:"active",displayable:true});
    const older={role:"explorer",base_digest,add_kinds:["intent","constraint","case","counterexample","preference"],items:[item("a","case","上一角色合成案例")]};
    const current={role:"organizer",base_digest:"sha256:"+"2".repeat(64),add_kinds:["intent","constraint","case","counterexample","preference","background"],items:[item("b","preference","当前角色合成偏好")]};
    let finish!:(v:typeof older)=>void;mock.readPersonalMemoryListNative.mockReturnValueOnce(new Promise(resolve=>{finish=resolve;})).mockResolvedValueOnce(current);
    render(<App/>);await openSettings();fireEvent.click(screen.getByRole("button",{name:"个人资料库"}));
    const role=await screen.findByLabelText("选择资料角色");expect(role).toHaveValue("");
    expect(mock.readPersonalMemoryListNative).not.toHaveBeenCalled();expect(screen.getByRole("button",{name:"读取所选角色资料"})).toBeDisabled();
    fireEvent.change(role,{target:{value:"explorer"}});expect(mock.readPersonalMemoryListNative).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button",{name:"读取所选角色资料"}));expect(mock.readPersonalMemoryListNative.mock.calls).toEqual([["explorer"]]);
    fireEvent.change(role,{target:{value:"organizer"}});fireEvent.click(screen.getByRole("button",{name:"读取所选角色资料"}));
    expect(await screen.findByText(/当前角色合成偏好/)).toBeVisible();await act(async()=>finish(older));
    expect(screen.queryByText(/上一角色合成案例/)).toBeNull();expect(screen.getByText(/当前角色合成偏好/)).toBeVisible();
    expect(mock.readPersonalMemoryListNative.mock.calls).toEqual([["explorer"],["organizer"]]);
    expect(mock.readPersonalMemoryDetailNative).not.toHaveBeenCalled();
    const row=current.items[0];mock.readPersonalMemoryDetailNative.mockResolvedValueOnce({role:"organizer",base_digest:current.base_digest,record:{id:row.id,kind:row.kind,text:row.text_preview,source:"合成出处仅显式详情",created_at,expires_at,state:"active",displayable:true,can_correct:true}});
    fireEvent.click(screen.getByRole("button",{name:"查看资料详情"}));expect(await screen.findByText("合成出处仅显式详情")).toBeVisible();
    expect(mock.readPersonalMemoryDetailNative.mock.calls).toEqual([[{role:"organizer",base_digest:current.base_digest,id:row.id}]]);
    fireEvent.click(screen.getByRole("button",{name:"常规"}));fireEvent.click(screen.getByRole("button",{name:"个人资料库"}));
    expect(await screen.findByLabelText("选择资料角色")).toHaveValue("");expect(screen.queryByText(/当前角色合成偏好/)).toBeNull();
    expect(mock.readPersonalMemoryListNative).toHaveBeenCalledTimes(2);expect(mock.readPersonalMemoryDetailNative).toHaveBeenCalledTimes(1);expect(screen.queryByText("合成出处仅显式详情")).toBeNull();expect(mock.previewPersonalMemoryChangeNative).not.toHaveBeenCalled();expect(mock.confirmPersonalMemoryChangeNative).not.toHaveBeenCalled();
    expect(mock.startRun).not.toHaveBeenCalled();expect(mock.resumeRun).not.toHaveBeenCalled();
  });
});

describe("Workbench safety-first action panels", () => {
  beforeEach(() => { vi.clearAllMocks(); setup(); });

  it("requires operation, reason and evidence before recording a reconciliation", async () => {
    mock.resolveReconcile.mockResolvedValue({ state: "completed" });
    render(<ReconciliationPanel workspace="/tmp/yifold-a" runId="r1" events={[]} onDone={vi.fn()} onError={vi.fn()} />);
    const submit = screen.getByRole("button", { name: "提交人工对账" });
    expect(submit).toBeDisabled();
    fireEvent.change(screen.getByLabelText("操作 ID"), { target: { value: "op1" } });
    fireEvent.change(screen.getByRole("textbox", { name: "人工核查说明" }), { target: { value: "已检查本地文件" } });
    expect(submit).toBeDisabled();
    fireEvent.change(screen.getByRole("textbox", { name: "证据引用" }), { target: { value: "git:abcd" } });
    fireEvent.click(submit);
    await waitFor(() => expect(mock.resolveReconcile).toHaveBeenCalledWith({
      workspace: "/tmp/yifold-a", run_id: "r1", operation_id: "op1",
      verdict: "abort_run", note: "已检查本地文件", evidence: "git:abcd",
    }));
    expect(mock.resumeRun).not.toHaveBeenCalled();
  });

  it("only starts a pending queued task after explicit confirmation", async () => {
    mock.listQueue.mockResolvedValue([{ input_id: "q1", state: "pending", content_preview: "补测试" }]);
    mock.confirmQueue.mockResolvedValue({ run_id: "r3", state: "running" });
    const onRun = vi.fn();
    render(<QueuePanel workspace="/tmp/yifold-a" revision={0} onRun={onRun} onError={vi.fn()} />);
    await screen.findByText("补测试");
    expect(mock.confirmQueue).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "确认启动" }));
    await waitFor(() => expect(mock.confirmQueue).toHaveBeenCalledWith({ workspace: "/tmp/yifold-a", input_id: "q1" }));
    await waitFor(() => expect(onRun).toHaveBeenCalledWith("r3"));
  });
});


describe("Workbench interaction parity — single App entry", () => {
  beforeEach(() => {vi.clearAllMocks();setup();});
  const event=(runId:string,seq:number,type:string,payload:Record<string,unknown>={},operation_id?:string)=>({
    schema_version:1,event_id:runId+":"+seq,run_id:runId,workspace_hash:"w",seq,
    occurred_at:"2026-11-02T04:00:00Z",type,payload,operation_id,prev_hash:"",event_hash:"",
  });
  it("Ctrl+Enter queues exactly once and never invokes startRun",async()=>{
    mock.submitQueue.mockResolvedValue({input_id:"q",state:"pending"});
    render(<App/>);
    await screen.findByRole("heading",{name:"今天想让 YiFold 做什么？"});
    await waitFor(()=>expect(mock.listRuns).toHaveBeenCalled());
    const draft=screen.getByRole("textbox",{name:"描述任务"});
    fireEvent.change(draft,{target:{value:"排队执行测试"}});
    fireEvent.keyDown(draft,{key:"Enter",ctrlKey:true});
    await waitFor(()=>expect(mock.submitQueue).toHaveBeenCalledTimes(1));
    expect(mock.startRun).not.toHaveBeenCalled();
  });
  it("queue error restores submitted text and preserves new user input",async()=>{
    let reject!:(e:Error)=>void;
    mock.submitQueue.mockImplementation(()=>new Promise((_,r)=>{reject=r;}));
    render(<App/>);
    await waitFor(()=>expect(mock.listRuns).toHaveBeenCalled());
    const draft=screen.getByRole("textbox",{name:"描述任务"});
    fireEvent.change(draft,{target:{value:"original"}});
    fireEvent.keyDown(draft,{key:"Enter",ctrlKey:true});
    await waitFor(()=>expect(mock.submitQueue).toHaveBeenCalledTimes(1));
    fireEvent.change(draft,{target:{value:"new draft"}});
    await act(async()=>reject(new Error("queue transport failed")));
    expect(draft).toHaveValue("original\nnew draft");
    expect(screen.getByRole("alert")).toHaveTextContent("queue transport failed");
  });
  it("approval transport failure retains fingerprint and lets user retry",async()=>{
    mock.listRuns.mockResolvedValue([{...sampleRun("running"),waiting_approval:true}]);
    mock.inspectRun.mockResolvedValue({run_id:"r1",state:"running",summary:{},events:[
      event("r1",1,"run_created",{task:"修复登陆"}),
      event("r1",2,"approval_requested",{fingerprint:"fp-x",summary:"编辑文件"},"op-1")
    ]});
    mock.resumeRun.mockRejectedValueOnce(new Error("transport failed")).mockResolvedValue({run_id:"r1",state:"resuming"});
    render(<App/>);
    fireEvent.click(await screen.findByRole("button",{name:/打开会话 修复登陆/}));
    const allow=await screen.findByRole("button",{name:"允许并继续"});
    fireEvent.click(allow);
    await waitFor(()=>expect(screen.getByRole("alert")).toHaveTextContent("transport failed"));
    fireEvent.click(allow);
    await waitFor(()=>expect(mock.resumeRun).toHaveBeenCalledTimes(2));
    expect(mock.resumeRun.mock.calls[0][0]).toEqual(expect.objectContaining({run_id:"r1",fingerprint:"fp-x",approve:true}));
    expect(mock.resumeRun.mock.calls[0][0]).not.toHaveProperty("mode");
  });
  it("clears previous run's content before the next inspection resolves",async()=>{
    const run2={...sampleRun(),run_id:"r2",title:"第二个任务",task:"第二个任务"};
    mock.listRuns.mockResolvedValue([sampleRun(),run2]);
    mock.inspectRun.mockImplementation(({run_id}:{run_id:string})=>
      run_id==="r1" ? Promise.resolve({run_id,state:"completed",summary:{},events:[event("r1",1,"run_created",{task:"OLD_RUN_SECRET"})]}) : new Promise(()=>{}));
    render(<App/>);
    fireEvent.click(await screen.findByRole("button",{name:/打开会话 修复登陆/}));
    await screen.findByText("OLD_RUN_SECRET");
    fireEvent.click(screen.getByRole("button",{name:/打开会话 第二个任务/}));
    expect(document.querySelector(".wb-transcript")?.textContent||"").not.toContain("OLD_RUN_SECRET");
  });
  it("opens explicit fork from a run without silently continuing its original session",async()=>{
    mock.startRun.mockResolvedValue({run_id:"fork-r2",state:"starting"});
    render(<App/>);
    await screen.findByRole("button",{name:/打开会话 修复登陆/});
    fireEvent.click(screen.getByRole("button",{name:"管理会话 r1"}));
    fireEvent.click(screen.getByRole("button",{name:"从此 Run 创建分支"}));
    expect(screen.getByText(/从 Run r1 创建新分支/)).toBeInTheDocument();
    fireEvent.change(screen.getByRole("textbox",{name:"描述任务"}),{target:{value:"独立重构分支"}});
    fireEvent.click(screen.getByRole("button",{name:"提交任务"}));
    await waitFor(()=>expect(mock.startRun).toHaveBeenCalledWith(expect.objectContaining({fork_source_run_id:"r1",task:"独立重构分支"})));
    const req=mock.startRun.mock.calls[0][0];
    expect(req.session_id).toBeUndefined();
    expect(req.require_session_tail).toBe(false);
  });
  it("shows real dirty state, bridge health and server-supplied Git counts",async()=>{
    mock.observeWorkspace.mockResolvedValue({path:"/tmp/yifold-a",exists:true,has_config:true,dirty:true,config_loaded:true});
    mock.listChanges.mockResolvedValue({root:"/tmp/yifold-a",entries:[],added:7,modified:3,deleted:2,untracked:4});
    render(<App/>);
    await waitFor(()=>expect(screen.getByText("● 未提交")).toBeInTheDocument());
    expect(screen.getByText(/桥接已连接/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button",{name:/打开会话 修复登陆/}));
    fireEvent.click(screen.getByRole("button",{name:"工作台"}));
    expect(await screen.findByTestId("change-summary")).toHaveTextContent("新增 7");
    expect(screen.getByTestId("change-summary")).toHaveTextContent("未跟踪 4");
  });
});


describe("Workbench Journal and workspace isolation",()=>{
 beforeEach(()=>{vi.clearAllMocks();setup();});
 it("polls selected Journal run again so a late approval stop becomes visible",async()=>{
  let reads=0;
  mock.inspectRun.mockImplementation(async()=>{
    reads++;
    const events=reads<2 ? [] : [{
      schema_version:1,event_id:"approval-event",run_id:"r1",workspace_hash:"w",seq:2,
      occurred_at:"2026-11-02T04:01:00Z",type:"approval_requested",payload:{fingerprint:"fp-late",summary:"写入文件"},prev_hash:"",event_hash:"",
    }];
    return {run_id:"r1",state:"waiting_approval",summary:{},events};
  });
  render(<App/>);
  fireEvent.click(await screen.findByRole("button",{name:/打开会话 修复登陆/}));
  await waitFor(()=>expect(mock.inspectRun).toHaveBeenCalled());
  await new Promise(resolve=>setTimeout(resolve,2120));
  expect(mock.inspectRun.mock.calls.length).toBeGreaterThanOrEqual(2);
  expect(await screen.findByRole("button",{name:"允许并继续"})).toBeInTheDocument();
 },8500);
 it("drops stale A→B→A workspace data instead of overwriting the current project",async()=>{
  const a="/tmp/yifold-a",b="/tmp/yifold-b";
  mock.listRecentProjects.mockResolvedValue([
    {path:a,name:"yifold-a",pinned:false,archived:false,last_used:""},
    {path:b,name:"yifold-b",pinned:false,archived:false,last_used:""}
  ]);
  let oldA!: (value:unknown)=>void; let aCalls=0;
  mock.listRuns.mockImplementation(({workspace}:{workspace:string})=>{
    if(workspace===a&&++aCalls===1) return new Promise(resolve=>{oldA=resolve;});
    return Promise.resolve([{...sampleRun(),title:workspace===a?"CURRENT_A":"CURRENT_B",task:workspace===a?"CURRENT_A":"CURRENT_B"}]);
  });
  mock.observeWorkspace.mockImplementation(async(path:string)=>({path,has_config:true,exists:true,dirty:false,config_loaded:true}));
  let handler:((evt:unknown)=>void)|null=null;
  mock.onStream.mockImplementation((cb?: (evt:unknown)=>void)=>{handler=cb || null;return ()=>{};});
  render(<App/>);
  await waitFor(()=>expect(mock.listRuns).toHaveBeenCalledWith({workspace:a, include_archived: true}));
  fireEvent.click(screen.getByRole("button",{name:/yifold-b/}));
  await screen.findByRole("button",{name:/打开会话 CURRENT_B/});
  if(handler)await act(async()=>{handler!({kind:"run.event",workspace:a,run_id:"foreign",event:{run_id:"foreign",seq:1,event_id:"for",type:"assistant_message_appended",payload:{text:"FOREIGN_BODY"}}});});
  expect(document.querySelector(".wb-transcript")?.textContent||"").not.toContain("FOREIGN_BODY");
  fireEvent.click(screen.getByRole("button",{name:/yifold-a/}));
  await screen.findByRole("button",{name:/打开会话 CURRENT_A/});
  await act(async()=>oldA([{...sampleRun(),title:"STALE_A",task:"STALE_A"}]));
  expect(screen.queryByRole("button",{name:/打开会话 STALE_A/})).not.toBeInTheDocument();
 });
});

describe("Workbench read-only run boundary",()=>{
 beforeEach(()=>{vi.clearAllMocks();setup();});
 it("sends an explicit read-only mode with the new run rather than mutating a frozen run",async()=>{
  mock.startRun.mockResolvedValue({run_id:"readonly-r",state:"starting"});
  render(<App/>);
  await waitFor(()=>expect(mock.listRuns).toHaveBeenCalled());
  fireEvent.click(screen.getByRole("checkbox",{name:"只读"}));
  fireEvent.change(screen.getByRole("textbox",{name:"描述任务"}),{target:{value:"只分析，不写文件"}});
  fireEvent.click(screen.getByRole("button",{name:"提交任务"}));
  await waitFor(()=>expect(mock.startRun).toHaveBeenCalledWith(expect.objectContaining({mode:"read-only",task:"只分析，不写文件"})));
 });
});


describe("Workbench narrow window accessibility",()=>{
 beforeEach(()=>{vi.clearAllMocks();setup();});
 it("720px exposes projects and session list via a real drawer and keeps dirty status",async()=>{
   const previous=window.innerWidth;
   Object.defineProperty(window,"innerWidth",{configurable:true,value:720,writable:true});
   try {
     mock.observeWorkspace.mockResolvedValue({path:"/tmp/yifold-a",exists:true,has_config:true,config_loaded:true,dirty:true});
     const {unmount}=render(<App/>);
     await waitFor(()=>expect(mock.listRuns).toHaveBeenCalled());
     expect(screen.getByRole("button",{name:"显示或隐藏侧栏"})).toHaveAttribute("aria-expanded","false");
     expect(screen.queryByRole("button",{name:"关闭导航抽屉"})).not.toBeInTheDocument();
     fireEvent.click(screen.getByRole("button",{name:"显示或隐藏侧栏"}));
     expect(screen.getByRole("button",{name:"关闭导航抽屉"})).toBeInTheDocument();
     expect(screen.getByRole("button",{name:/打开会话 修复登陆/})).toBeInTheDocument();
     expect(screen.getAllByRole("button",{name:/yifold-a/}).length).toBeGreaterThan(0);
     expect(screen.getByText("● 未提交")).toBeInTheDocument();
     fireEvent.keyDown(window,{key:"Escape"});
     expect(screen.queryByRole("button",{name:"关闭导航抽屉"})).not.toBeInTheDocument();
     unmount();
   } finally {
     Object.defineProperty(window,"innerWidth",{configurable:true,value:previous,writable:true});
   }
 });
});

describe("Workbench live refresh after same-project reselection (R1 regression)",()=>{
 const liveRow=(state:string,waitingApproval:boolean)=>({...sampleRun(state),run_id:"r-live",session_id:"session-live",task:"创建 result.txt",title:"创建 result.txt",waiting_approval:waitingApproval});
 const liveEvent=(seq:number,type:string,payload:Record<string,unknown>={})=>({schema_version:1,event_id:`live-e${seq}`,run_id:"r-live",workspace_hash:"w",seq,type,occurred_at:`2026-11-03T00:00:${String(seq).padStart(2,"0")}Z`,payload,prev_hash:"",event_hash:""});
 const approvalEvents=[
   liveEvent(1,"run_created",{task:"创建 result.txt"}),
   liveEvent(2,"run_started"),
   liveEvent(3,"tool_call_proposed",{tool:"write_file",path:"result.txt",summary:"create result.txt"}),
   liveEvent(4,"approval_requested",{fingerprint:"sha256:r1regression",summary:"create result.txt"}),
 ];
 const grantedEvents=[...approvalEvents,liveEvent(5,"approval_granted"),liveEvent(6,"run_resumed"),liveEvent(7,"operation_succeeded"),liveEvent(8,"run_completed",{final_response:"done"})];
 beforeEach(()=>{vi.clearAllMocks();setup();vi.useFakeTimers();});
 // 先在假定时器下卸载组件清理轮询，再恢复真实时钟，避免定时器 ID 跨时钟域误清。
 afterEach(()=>{cleanup();vi.useRealTimers();});
 it("keeps polling alive after reselecting the current project: approval card appears after submit and timeline updates after decision",async()=>{
   mock.startRun.mockResolvedValue({run_id:"r-live",state:"starting"});
   mock.resumeRun.mockResolvedValue({run_id:"r-live",state:"resuming"});
   render(<App/>);
   await act(async()=>{await vi.advanceTimersByTimeAsync(100);});
   // 自动恢复已选中当前项目；再次点击同一项目只递增世代而不改变路径（R1 触发条件）。
   fireEvent.click(document.querySelector(".wb-project-list button") as HTMLElement);
   await act(async()=>{await vi.advanceTimersByTimeAsync(100);});
   mock.listRuns.mockResolvedValue([liveRow("active",false)]);
   fireEvent.change(screen.getByRole("textbox",{name:"描述任务"}),{target:{value:"创建 result.txt"}});
   await act(async()=>{fireEvent.click(screen.getByRole("button",{name:"提交任务"}));await vi.advanceTimersByTimeAsync(50);});
   expect(mock.startRun).toHaveBeenCalledWith(expect.objectContaining({task:"创建 result.txt"}));
   // 轮询必须把含审批请求的 Journal 投影渲染为授权卡，而不是冻结在提交前快照。
   mock.listRuns.mockResolvedValue([liveRow("waiting_approval",true)]);
   mock.inspectRun.mockResolvedValue({run_id:"r-live",state:"waiting_approval",summary:{},events:approvalEvents});
   await act(async()=>{await vi.advanceTimersByTimeAsync(2500);});
   expect(screen.getByText("等待你的授权")).toBeInTheDocument();
   expect(screen.getByText("sha256:r1regression")).toBeInTheDocument();
   fireEvent.click(screen.getByRole("button",{name:"允许并继续"}));
   await act(async()=>{await vi.advanceTimersByTimeAsync(50);});
   expect(mock.resumeRun).toHaveBeenCalledWith(expect.objectContaining({run_id:"r-live",fingerprint:"sha256:r1regression",approve:true}));
   // 决议落库后，轮询必须继续更新时间线：卡片转已授权并出现批准与完成状态。
   mock.listRuns.mockResolvedValue([liveRow("completed",false)]);
   mock.inspectRun.mockResolvedValue({run_id:"r-live",state:"completed",summary:{},events:grantedEvents});
   await act(async()=>{await vi.advanceTimersByTimeAsync(2500);});
   expect(screen.getByText("已授权")).toBeInTheDocument();
   expect(screen.getByText(/已批准操作/)).toBeInTheDocument();
   expect(screen.getByText(/运行完成/, { selector: ".wb-status" })).toBeInTheDocument();
   expect(screen.queryByRole("button",{name:"允许并继续"})).not.toBeInTheDocument();
 });
});

describe("Workbench workspace-switch submit state",()=>{
 beforeEach(()=>{vi.useRealTimers();vi.clearAllMocks();setup();});
 it("resets sending when switching workspace mid-submit so the new workspace can submit",async()=>{
  const a="/tmp/yifold-a",b="/tmp/yifold-b";
  mock.listRecentProjects.mockResolvedValue([
   {path:a,name:"yifold-a",pinned:false,archived:false,last_used:""},
   {path:b,name:"yifold-b",pinned:false,archived:false,last_used:""}
  ]);
  let resolveStart!:(value:{run_id:string;state:string})=>void;
  mock.startRun.mockReturnValue(new Promise(resolve=>{resolveStart=resolve;}));
  render(<App/>);
  await waitFor(()=>expect(mock.listRuns).toHaveBeenCalled());
  fireEvent.change(screen.getByRole("textbox",{name:"描述任务"}),{target:{value:"A 的任务"}});
  fireEvent.click(screen.getByRole("button",{name:"提交任务"}));
  await waitFor(()=>expect(mock.startRun).toHaveBeenCalled());
  fireEvent.click(screen.getByRole("button",{name:/yifold-b/}));
  await waitFor(()=>expect(mock.observeWorkspace).toHaveBeenCalledWith(b));
  await act(async()=>{resolveStart({run_id:"rA",state:"starting"});});
  fireEvent.change(screen.getByRole("textbox",{name:"描述任务"}),{target:{value:"B 的任务"}});
  expect(screen.getByRole("button",{name:"提交任务"})).not.toBeDisabled();
  expect(screen.queryByRole("button",{name:"停止"})).not.toBeInTheDocument();
 });
});

describe("Workbench archived selected run state",()=>{
 beforeEach(()=>{vi.useRealTimers();vi.clearAllMocks();setup();});
 it("keeps an archived selected run idle via Journal state and lists it in the archive view",async()=>{
  let runs=[{...sampleRun("completed"),run_id:"r1",session_id:"session1",archived:false}];
  mock.listRuns.mockImplementation((req:{workspace:string;include_archived?:boolean})=>
   Promise.resolve((req.include_archived?runs:runs.filter(r=>!r.archived)).map(r=>({...r}))));
  mock.setSessionFlags.mockImplementation(async(sid:string,_pinned:boolean,archived:boolean)=>{
   runs=runs.map(r=>r.session_id===sid?{...r,archived}:r);return{ok:true};
  });
  render(<App/>);
  fireEvent.click(await screen.findByRole("button",{name:/打开会话 修复登陆/}));
  await waitFor(()=>expect(mock.inspectRun).toHaveBeenCalled());
  fireEvent.click(screen.getByRole("button",{name:/管理会话 r1/}));
  fireEvent.click(screen.getByRole("button",{name:"归档会话"}));
  await waitFor(()=>expect(mock.setSessionFlags).toHaveBeenCalledWith("session1",false,true));
  await waitFor(()=>expect(mock.listRuns).toHaveBeenCalledWith(expect.objectContaining({include_archived:true})));
  await waitFor(()=>expect(screen.queryByRole("button",{name:"停止"})).not.toBeInTheDocument());
  expect(screen.getByRole("button",{name:"提交任务"})).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button",{name:"切换已归档会话"}));
  expect(await screen.findByRole("button",{name:/打开会话 修复登陆/})).toBeInTheDocument();
 });
});


describe("原Worker历史参考只读证据入口", () => {
  beforeEach(() => { vi.clearAllMocks(); setup(); });
  it("真实当前run_created已包含引用时，仅明确点击才按原创建锚读取", async () => {
    const run_id = "run_123_" + "a".repeat(22), workspace = "/tmp/yifold-a";
    const workspace_hash = "sha256:" + "b".repeat(64), creation_event_hash = "c".repeat(64);
    const ref = (ch: string, media_type: string) => ({ sha256: "sha256:" + ch.repeat(64), bytes: 32, media_type, truncated_preview: "" });
    mock.listRuns.mockResolvedValue([{ ...sampleRun(), run_id, session_id: "session-original" }]);
    mock.inspectRun.mockResolvedValue({ run_id, state: "completed", summary: { workspace_hash }, events: [{
      schema_version: 1, event_id: "event_original", run_id, workspace_hash, seq: 1, occurred_at: "2026-12-27T00:00:00Z",
      type: "run_created", prev_hash: "0".repeat(64), event_hash: creation_event_hash,
      payload: { task: "独立合成任务", workspace, task_ref: ref("d", "application/vnd.yifold.workflow-run+json"), prior_context_ref: ref("e", "text/plain") },
    }] });
    mock.nativeGoalWorkerMemoryReceiptAvailable.mockReturnValue(true);
    mock.goalWorkerMemoryReceiptAvailable.mockResolvedValue(true);
    mock.readGoalWorkerMemoryReceiptNative.mockResolvedValue({ status: "not_applicable", run_id, workspace_hash, creation_seq: 1, creation_event_hash });
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: /修复登陆/ }));
    await waitFor(() => expect(mock.inspectRun).toHaveBeenCalledWith({ workspace, run_id, include_events: true }));
    const evidenceButton = screen.getByRole("button", { name: "验证证据" });
    fireEvent.click(evidenceButton);
    await screen.findByRole("region", { name: "验证与证据" });
    expect(mock.readGoalWorkerMemoryReceiptNative).not.toHaveBeenCalled();
    fireEvent.click(await screen.findByRole("button", { name: "核对本次历史参考记录（只读）" }));
    await waitFor(() => expect(mock.readGoalWorkerMemoryReceiptNative).toHaveBeenCalledWith({ workspace, run_id, workspace_hash, creation_seq: 1, creation_event_hash }));
    expect(mock.readGoalWorkerMemoryReceiptNative).toHaveBeenCalledTimes(1);
    expect(mock.startRun).not.toHaveBeenCalled();
    expect(mock.resumeRun).not.toHaveBeenCalled();
  });
});
