import {act,fireEvent,render,screen,waitFor} from "@testing-library/react";
import {beforeEach,describe,expect,it,vi} from "vitest";
import {desktop} from "../desktop/client";
import type {GoalWorkerMemoryReceipt} from "../desktop/types";
import GoalWorkerMemoryReceiptPanel from "./GoalWorkerMemoryReceiptPanel";

vi.mock("../desktop/client",()=>({desktop:{
  nativeGoalWorkerMemoryReceiptAvailable:vi.fn(()=>true),goalWorkerMemoryReceiptAvailable:vi.fn(async()=>true),readGoalWorkerMemoryReceiptNative:vi.fn()
}}));
const native=vi.mocked(desktop.nativeGoalWorkerMemoryReceiptAvailable),availability=vi.mocked(desktop.goalWorkerMemoryReceiptAvailable),read=vi.mocked(desktop.readGoalWorkerMemoryReceiptNative);
const sha=(v:string)=>"sha256:"+v.repeat(64);
const prop={workspace:"/tmp/isolated-go",workspaceHash:sha("1"),runId:"run_1_"+"a".repeat(22),creationSeq:1 as const,creationEventHash:"2".repeat(64)};
const request={workspace:prop.workspace,workspace_hash:prop.workspaceHash,run_id:prop.runId,creation_seq:1,creation_event_hash:prop.creationEventHash};
const ref={source_task_id:"task_1_"+"a".repeat(22),source_task_revision:4,source_review_run_id:"run_2_"+"b".repeat(22),source_criterion_id:"regression",
  source_evidence_sha256:sha("3"),target_task_id:"task_2_"+"c".repeat(22),target_workflow_id:"wf_reviewed_limit_"+"d".repeat(64),target_prepared_revision:2,
  candidate_id:"mem_"+"e".repeat(64),expires_at:"2025-12-01T08:00:00.123456789Z",reference_digest:sha("4"),material_sha256:sha("5"),material_bytes:16*1024,
  previous_sequence_digest:sha("6"),current_sequence_digest:sha("7"),accepted_prefix:1,statement_sha256:sha("8"),wire_proof:"not_bound_to_material" as const};
const envelope={workspace_hash:prop.workspaceHash,run_id:prop.runId,creation_seq:1 as const,creation_event_hash:prop.creationEventHash};
const result={...envelope,status:"recorded" as const,reference:ref};
const notApplicable={...envelope,status:"not_applicable" as const};
const button="核对本次历史参考记录（只读）",region="已核对历史参考记录";
const getButton=()=>screen.findByRole("button",{name:button});
const click=async()=>{const b=await getButton();await act(async()=>fireEvent.click(b));};
const pending=()=>{let resolve!:(v:GoalWorkerMemoryReceipt)=>void;const promise=new Promise<GoalWorkerMemoryReceipt>(r=>{resolve=r;});return {promise,resolve};};
beforeEach(()=>{vi.resetAllMocks();native.mockReturnValue(true);availability.mockResolvedValue(true);read.mockResolvedValue(result);});

describe("原 Worker 历史参考只读回执",()=>{
  it("无隐式业务请求，显式原锚一次核对，仅显示摘要与历史元数据，不假称送达/收益/现有候选有效",async()=>{
    const p=pending();read.mockReturnValueOnce(p.promise);render(<GoalWorkerMemoryReceiptPanel {...prop}/>);
    await getButton();expect(read).not.toHaveBeenCalled();await click();await click();
    expect(read).toHaveBeenCalledTimes(1);expect(read).toHaveBeenCalledWith(request);expect(await getButton()).toBeDisabled();
    await act(async()=>p.resolve(result));
    const r=await screen.findByRole("region",{name:region});
    expect(r).toHaveTextContent("不证明模型收到、采用或产生收益，也不代表本任务已验收");
    expect(r).toHaveTextContent("当前候选有效性未核验，不能据此重新使用");
    for(const value of [ref.source_task_id,ref.source_review_run_id,ref.target_task_id,ref.target_workflow_id,ref.source_evidence_sha256,ref.reference_digest,
      ref.material_sha256,ref.statement_sha256,ref.previous_sequence_digest,ref.current_sequence_digest,ref.candidate_id,ref.expires_at])
      expect(r).toHaveTextContent(value);
    expect(r).toHaveTextContent("16384 字节");expect(r).toHaveTextContent("不显示正文");expect(read).toHaveBeenCalledTimes(1);
  });
  it("普通已有任务前情与本类明确历史参考区分，空结果不冒充历史材料或当前有效性",async()=>{
    read.mockResolvedValueOnce(notApplicable);render(<GoalWorkerMemoryReceiptPanel {...prop}/>);await click();
    expect(await screen.findByText(/不适用此类明确选用的历史参考/)).toHaveTextContent("不代表没有普通任务前情");
    expect(screen.queryByRole("region",{name:region})).toBeNull();expect(read).toHaveBeenCalledTimes(1);
  });
  it("拒绝响应错scope、额外原文、重复身份、坏指纹/过界元数据、未核实送达或未知状态，不显示任何错误内容",async()=>{
    render(<GoalWorkerMemoryReceiptPanel {...prop}/>);
    const badEnvelope=[{workspace_hash:sha("9")},{run_id:ref.source_review_run_id},{creation_seq:2},{creation_event_hash:"9".repeat(64)},
      {status:"unconfirmed"},{text:"should never display raw text"},{status:"not_applicable"},{reference:undefined}];
    const badRef=[{source_task_id:ref.target_task_id},{source_review_run_id:prop.runId},{target_workflow_id:"wf_special"},
      {source_task_revision:0},{target_prepared_revision:0},{target_prepared_revision:1},{source_criterion_id:"regression\n"},{statement_sha256:sha("0")},{source_evidence_sha256:sha("9")+"\n"},
      {candidate_id:ref.candidate_id+"\n"},{expires_at:"2025-02-30T00:00:00Z"},{expires_at:"2025-12-01T08:00:00.123456780Z"},{expires_at:"2025-12-01T08:00:00.123456789Z\n"},
      {previous_sequence_digest:ref.current_sequence_digest},{accepted_prefix:0},{accepted_prefix:32},{material_bytes:0},{material_bytes:16385},
      {wire_proof:"delivered"},{statement:"should never display raw text"},{current_status:"active"}];
    const invalid=[...badEnvelope.map(x=>({...result,...x})),...badRef.map(x=>({...result,reference:{...ref,...x}})),{...notApplicable,reference:ref}];
    for(const v of invalid){
      read.mockResolvedValueOnce(v as GoalWorkerMemoryReceipt);await click();expect(await screen.findByRole("alert")).toHaveTextContent("未确认结果");
      expect(screen.queryByRole("region",{name:region})).toBeNull();expect(screen.queryByText("should never display raw text")).toBeNull();
    }
    read.mockRejectedValueOnce(new Error("secret local path"));await click();expect(await screen.findByRole("alert")).toBeVisible();
    expect(screen.queryByText("secret local path")).toBeNull();expect(read).toHaveBeenCalledTimes(invalid.length+1);
    await click();expect(await screen.findByRole("region",{name:region})).toBeVisible();expect(read).toHaveBeenCalledTimes(invalid.length+2);
  });
  it("相同真实创建锚对象刷新不新增请求；原Run/工作区/创建锚变化同步作废旧回执",async()=>{
    const ui=render(<GoalWorkerMemoryReceiptPanel {...prop}/>);await click();expect(await screen.findByRole("region",{name:region})).toBeVisible();
    ui.rerender(<GoalWorkerMemoryReceiptPanel {...{...prop}}/>);expect(screen.getByRole("region",{name:region})).toBeVisible();
    const changed=[{runId:ref.source_review_run_id},{workspace:"/tmp/other"},{workspaceHash:sha("9")},{creationEventHash:"9".repeat(64)}];
    for(const x of changed){
      ui.rerender(<GoalWorkerMemoryReceiptPanel {...prop} {...x}/>);expect(screen.queryByRole("region",{name:region})).toBeNull();await getButton();
      ui.rerender(<GoalWorkerMemoryReceiptPanel {...prop}/>);expect(screen.queryByRole("region",{name:region})).toBeNull();await click();
      expect(await screen.findByRole("region",{name:region})).toBeVisible();
    }
    expect(read).toHaveBeenCalledTimes(1+changed.length);
  });
  it("迟回A→B→A以及卸载后回执不得进入新owner，不自动重读",async()=>{
    const p=pending();read.mockReturnValueOnce(p.promise);const ui=render(<GoalWorkerMemoryReceiptPanel {...prop}/>);await click();
    ui.rerender(<GoalWorkerMemoryReceiptPanel {...prop} runId={ref.source_review_run_id}/>);await getButton();
    ui.rerender(<GoalWorkerMemoryReceiptPanel {...prop}/>);await getButton();await act(async()=>p.resolve(result));
    expect(screen.queryByRole("region",{name:region})).toBeNull();expect(read).toHaveBeenCalledTimes(1);
    const next=pending();read.mockReturnValueOnce(next.promise);await click();ui.unmount();
    render(<GoalWorkerMemoryReceiptPanel {...prop}/>);await getButton();await act(async()=>next.resolve(result));
    expect(screen.queryByRole("region",{name:region})).toBeNull();expect(read).toHaveBeenCalledTimes(2);
    await click();expect(await screen.findByRole("region",{name:region})).toBeVisible();expect(read).toHaveBeenCalledTimes(3);
  });
  it("坏原锚、旧Web/Demo宿主、平台不可用均无入口无业务调用，旧异步能力迟回不显示已卸载组件",async()=>{
    native.mockReturnValue(false);const ui=render(<GoalWorkerMemoryReceiptPanel {...prop}/>);expect(availability).not.toHaveBeenCalled();
    native.mockReturnValue(true);availability.mockResolvedValue(false);ui.rerender(<GoalWorkerMemoryReceiptPanel {...prop}/>);
    await waitFor(()=>expect(availability).toHaveBeenCalledTimes(1));expect(screen.queryByRole("button",{name:button})).toBeNull();
    for(const patch of [{workspace:""},{runId:"bad"},{workspaceHash:sha("0")},{creationEventHash:"0".repeat(64)},{creationEventHash:prop.creationEventHash+"\n"},{creationSeq:2 as 1}]){
      ui.rerender(<GoalWorkerMemoryReceiptPanel {...prop} {...patch}/>);expect(screen.queryByRole("button",{name:button})).toBeNull();
    }
    let resolve!:(v:boolean)=>void;availability.mockReturnValueOnce(new Promise(r=>{resolve=r;}));
    ui.rerender(<GoalWorkerMemoryReceiptPanel {...prop}/>);await waitFor(()=>expect(availability).toHaveBeenCalledTimes(2));
    ui.rerender(<GoalWorkerMemoryReceiptPanel {...prop} runId="bad"/>);await act(async()=>resolve(true));
    expect(screen.queryByRole("button",{name:button})).toBeNull();expect(read).not.toHaveBeenCalled();
  });
});
