import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";
import type {GoalWorkerMemoryStartReview,NativeGoalWorkerMemoryStartConfirmRequest,NativeGoalWorkerMemoryStartAck} from "../desktop/types";

// 真实生成Wails ABI，只替换Call.ByID；合成审阅并非实际模型执行。
const byID=vi.hoisted(()=>vi.fn<(...args:unknown[])=>Promise<unknown>>());
vi.mock("@wailsio/runtime",()=>({Call:{ByID:byID},CancellablePromise:Promise}));
const host=window as unknown as {__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean;_wails?:unknown;wails?:unknown};
const path="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
function reset(){delete host.__YIFOLD_HOST__;delete host.__YIFOLD_BRIDGE__;delete host.__YIFOLD_FORCE_DEMO__;delete host._wails;delete host.wails;window.history.replaceState({},"","/");}
const native=()=>{host.__YIFOLD_HOST__="wails";};
const sha=(c:string)=>"sha256:"+c.repeat(64);
const id=(p:string,n:number,c:string)=>p+"_"+n+"_"+c.repeat(22);
const q={workspace:"/private/tmp/goal fixture",handoff:'{"current":1}',predecessor_handoff:'{"previous":1}',criterion_id:"shared-regression"};
const common={task_id:id("task",10,"a"),task_revision:4,review_run_id:id("run",11,"b"),review_sequence:12,review_event_hash:"c".repeat(64),
  acceptance_digest:sha("a"),evidence_sha256:sha("b")};
const preview:GoalWorkerMemoryStartReview={
  review_digest:sha("1"),review_only:true,workspace_hash:sha("2"),
  reference:{digest:sha("3"),lineage:{previous_sequence_digest:sha("4"),current_sequence_digest:sha("5"),accepted_prefix:1,
    predecessor:{...common,workflow_id:id("wf",12,"d")}},source:{...common,workspace_hash:sha("2"),criterion_id:q.criterion_id},
    candidate_id:"mem_"+"a".repeat(64),expires_at:"2027-01-26T13:19:13.426842Z",source_reference_digest:sha("6"),
    criterion_id:q.criterion_id,statement_sha256:sha("7"),target_task_id:id("task",14,"e"),target_prepared_revision:2,
    target_workflow_id:"wf_reviewed_limit_"+"f".repeat(64),target_plan:{task_revision:1,definition_revision:1,digest:sha("8")},
    target_definition_sha256:sha("9"),target_acceptance_digest:sha("c"),target_config_fingerprint:sha("d")},
  material_sha256:sha("e"),material_bytes:2786,guidance:{criterion_id:q.criterion_id,statement:"合成共享标准",required:true,check_ids:["all-test"]},
  max_model_requests:5,provider_origin:"http://127.0.0.1:12345",provider_model:"fixture-model",provider_protocol:"openai-chat-completions",
  provider_admission:"optional",provider_admission_status:"not_admitted",max_input_tokens:4096,max_output_tokens:1024,max_wall_time:"3m0s",
};
const owner={workspace_hash:preview.workspace_hash,task_id:preview.reference.target_task_id,prepared_revision:2,workflow_id:preview.reference.target_workflow_id,
  definition_revision:1,sequence_digest:preview.reference.lineage.current_sequence_digest,reference_digest:preview.reference.digest,
  material_sha256:preview.material_sha256,review_digest:preview.review_digest};
const confirm:NativeGoalWorkerMemoryStartConfirmRequest={...q,...owner,allow_memory_send:true,allow_model_send:true};
const ack:NativeGoalWorkerMemoryStartAck={...owner,status:"returned",error_code:"waiting_approval"};
const availableID=2926819100,previewID=1200041747,confirmID=3375654087;
function reply(value:unknown){byID.mockResolvedValueOnce(true);byID.mockResolvedValueOnce(value);}

describe("原生明确历史参考首启精确桥",()=>{
  beforeEach(()=>{reset();vi.resetModules();byID.mockReset();byID.mockRejectedValue(new Error("意外RPC"));});
  afterEach(()=>{reset();vi.doUnmock(path);});
  it("明确只读预览与另行单次确认，仅传真实生成方法和原字节",async()=>{
    native();const {desktop}=await import("../desktop/client");
    expect(desktop.nativeGoalWorkerMemoryStartAvailable()).toBe(true);expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);expect(await desktop.goalWorkerMemoryStartAvailable()).toBe(true);
    reply(preview);expect(await desktop.previewGoalWorkerMemoryStartNative(q)).toEqual(preview);
    reply(ack);expect(await desktop.confirmGoalWorkerMemoryStartNative(confirm)).toEqual(ack);
    expect(byID.mock.calls).toEqual([[availableID],[availableID],[previewID,q],[availableID],[confirmID,confirm]]);
  });
  it.each(["http","demo","cached"])("%s禁止专用首启、不回退",async(mode)=>{
    if(mode==="cached")native();
    const demo={NativeGoalWorkerMemoryStartAvailable:vi.fn(),PreviewGoalWorkerMemoryStartNative:vi.fn(),ConfirmGoalWorkerMemoryStartNative:vi.fn()};
    if(mode==="demo")host.__YIFOLD_BRIDGE__=demo;
    const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");delete host.__YIFOLD_HOST__;
    expect(desktop.nativeGoalWorkerMemoryStartAvailable()).toBe(false);expect(await desktop.goalWorkerMemoryStartAvailable()).toBe(false);
    await expect(desktop.previewGoalWorkerMemoryStartNative(q)).rejects.toThrow();await expect(desktop.confirmGoalWorkerMemoryStartNative(confirm)).rejects.toThrow();
    await expect(Bindings.PreviewGoalWorkerMemoryStartNative(q)).rejects.toThrow();await expect(Bindings.ConfirmGoalWorkerMemoryStartNative(confirm)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();expect(demo.PreviewGoalWorkerMemoryStartNative).not.toHaveBeenCalled();expect(demo.ConfirmGoalWorkerMemoryStartNative).not.toHaveBeenCalled();
  });
  it("未明示双许可、畸形交接、未知字段及错坐标不触及ABI",async()=>{
    native();const {desktop}=await import("../desktop/client");const {Bindings}=await import("../desktop/wails-api");
    const access=vi.fn();
    for(const value of [null,[],Object.create(q),Object.defineProperty({...q},"handoff",{get:access}),{...q,path:"/tmp/file"},{...q,state_dir:"/tmp/other"},
      {...q,handoff:"[]"}, {...q,handoff:"x".repeat(16385)},{...q,handoff:q.predecessor_handoff},{...q,criterion_id:"bad criterion"}]){
      await expect((desktop.previewGoalWorkerMemoryStartNative as (...args:unknown[])=>Promise<unknown>)(value)).rejects.toThrow();
    }
    for(const value of [null,[],Object.create(confirm),{...confirm,allow_model_send:false},{...confirm,allow_memory_send:false},{...confirm,allow_model_send:1},
      {...confirm,source_record:"hidden"},{...confirm,review_digest:"bad"},{...confirm,prepared_revision:1},{...confirm,workflow_id:"wf_wrong"},
      {...confirm,workspace_hash:sha("0")},{...confirm,predecessor_handoff:"{}"+String.fromCharCode(0xd800)},{...confirm,workspace:"/tmp/../path"}]){
      await expect((Bindings.ConfirmGoalWorkerMemoryStartNative as (...args:unknown[])=>Promise<unknown>)(value)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();expect(byID).not.toHaveBeenCalled();
  });
  it("错误原来源/目标/范围/准入或多余正文不产生可确认预览",async()=>{
    native();const {desktop}=await import("../desktop/client");
    const ref=preview.reference;
    for(const value of [null,{},Object.create(preview),{...preview,review_only:false},{...preview,raw_material:"hidden"},
      {...preview,provider_admission:"required"},{...preview,provider_origin:"https://u:p@example.org/path"},{...preview,provider_model:"a".repeat(257)},
      {...preview,provider_admission_status:"not_checked"},{...preview,max_model_requests:0},{...preview,max_wall_time:"0s"},
      {...preview,reference:{...ref,target_prepared_revision:3}},{...preview,reference:{...ref,target_task_id:ref.source.task_id}},
      {...preview,reference:{...ref,source:{...ref.source,workspace_hash:sha("9")}}},{...preview,reference:{...ref,lineage:{...ref.lineage,predecessor:{...ref.lineage.predecessor,task_revision:7}}}},
      {...preview,guidance:{...preview.guidance,criterion_id:"other"}},{...preview,guidance:{...preview.guidance,check_ids:["a","a"]}}]){
      reply(value);await expect(desktop.previewGoalWorkerMemoryStartNative(q)).rejects.toThrow();
    }
    expect(byID.mock.calls.every(call=>call[0]===availableID||call[0]===previewID)).toBe(true);
  });
  it("回执只认原冻结owner，未知不自动重试或普通启动",async()=>{
    native();const {desktop}=await import("../desktop/client");
    for(const value of [null,{}, {...ack,task_id:id("task",50,"z")},{...ack,review_digest:sha("f")},{...ack,status:"accepted"},
      {...ack,view:{state:"completed"}},{...ack,error_code:"raw private error"},{...ack,status:"unconfirmed",error_code:"waiting_approval"}]){
      reply(value);await expect(desktop.confirmGoalWorkerMemoryStartNative(confirm)).rejects.toThrow();
    }
    const unknown={...ack,status:"unconfirmed",error_code:"goal_worker_memory_first_dispatch_unconfirmed"};
    reply(unknown);expect(await desktop.confirmGoalWorkerMemoryStartNative(confirm)).toEqual(unknown);
    byID.mockResolvedValueOnce(true);byID.mockRejectedValueOnce(new Error("连接丢失"));
    await expect(desktop.confirmGoalWorkerMemoryStartNative(confirm)).rejects.toThrow("连接丢失");
    expect(byID.mock.calls.every(call=>call[0]===availableID||call[0]===confirmID)).toBe(true);
  });
  it("等待能力探测时冻结原手动选择，宿主变化拒绝发起",async()=>{
    native();const {desktop}=await import("../desktop/client");let resolve!:(value:unknown)=>void;
    byID.mockImplementationOnce(()=>new Promise(r=>{resolve=r;}));byID.mockResolvedValueOnce(ack);
    const q2={...confirm};const pending=desktop.confirmGoalWorkerMemoryStartNative(q2);q2.handoff='{"wrong":1}';q2.review_digest=sha("f");resolve(true);
    expect(await pending).toEqual(ack);expect(byID.mock.calls[1]).toEqual([confirmID,confirm]);
    byID.mockImplementationOnce(()=>new Promise(r=>{resolve=r;}));const stale=desktop.confirmGoalWorkerMemoryStartNative(confirm);delete host.__YIFOLD_HOST__;resolve(true);
    await expect(stale).rejects.toThrow();expect(byID).toHaveBeenCalledTimes(3);
  });
  it.each(["Health","NativeGoalWorkerMemoryStartAvailable","PreviewGoalWorkerMemoryStartNative","ConfirmGoalWorkerMemoryStartNative"])("旧绑定缺%s即关闭",async missing=>{
    native();vi.doMock(path,async()=>({...(await vi.importActual<Record<string,unknown>>(path)),[missing]:undefined}));
    const {desktop}=await import("../desktop/client");
    expect(desktop.nativeGoalWorkerMemoryStartAvailable()).toBe(false);expect(await desktop.goalWorkerMemoryStartAvailable()).toBe(false);
    await expect(desktop.confirmGoalWorkerMemoryStartNative(confirm)).rejects.toThrow();expect(byID).not.toHaveBeenCalled();
  });
});
