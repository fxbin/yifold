import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

// Real generated Wails binding and actual native proxy; only the transport is
// replaced. Fixture identity is evidence from the App, never re-hashed by UI.
const byID=vi.hoisted(()=>vi.fn<(...args:unknown[])=>Promise<unknown>>());
vi.mock("@wailsio/runtime",()=>({Call:{ByID:byID},CancellablePromise:Promise}));
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const host=window as unknown as Globals;
function reset(){delete host._wails;delete host.wails;delete host.__YIFOLD_HOST__;delete host.__YIFOLD_BRIDGE__;delete host.__YIFOLD_FORCE_DEMO__;}
const sha=(s:string)=>"sha256:"+s.repeat(64),id="item_123_"+"a".repeat(22);
const created="2027-01-03T00:00:00.123456789Z",valid="2027-01-03T00:05:00.123456789Z";
const reviewed="2027-01-03T00:31:00.123456789Z",cancelValid="2027-01-03T00:36:00.123456789Z";
const q={base_digest:sha("1"),text:"社区旧书义卖",start_at:"2027-01-03T09:00:00+08:00",end_at:"2027-01-03T10:00:00+08:00"};
const candidate={id,text:q.text,created_at:created,start_at:"2027-01-03T01:00:00Z",end_at:"2027-01-03T02:00:00Z",identity_digest:sha("2"),state:"open",displayable:true,can_cancel:true,conflicts:[]};
const add={...q,record_id:id,created_at:created,valid_until:valid,review_digest:sha("3"),allow_local_calendar:true as const};
const addPlan={base_digest:q.base_digest,status:"reviewable",record_id:id,created_at:created,valid_until:valid,review_digest:add.review_digest,candidate};
const appliedAdd={action:"add",record_id:id,base_digest:q.base_digest,review_digest:add.review_digest,status:"applied",new_digest:sha("4"),record:candidate};
const cancelQ={base_digest:appliedAdd.new_digest,record_id:id};
const cancel={...cancelQ,reviewed_at:reviewed,valid_until:cancelValid,review_digest:sha("5"),allow_local_calendar:true as const};
const cancelPlan={...cancelQ,status:"reviewable",record:candidate,reviewed_at:reviewed,valid_until:cancelValid,review_digest:cancel.review_digest};
const cancelled={...candidate,state:"cancelled",can_cancel:false,cancelled_at:"2027-01-03T00:32:00.123456789Z"};
const appliedCancel={action:"cancel",record_id:id,base_digest:cancelQ.base_digest,review_digest:cancel.review_digest,status:"applied",new_digest:sha("6"),record:cancelled};
const legacy={id,created_at:candidate.created_at,start_at:candidate.start_at,end_at:candidate.end_at,state:"open",displayable:false,can_cancel:true,conflicts:[]};
const opaque={...legacy,identity_digest:sha("7")};
const list=(record:unknown)=>({base_digest:q.base_digest,status:"checked",items:[record]});
const status=(record:unknown)=>({record_id:id,status:"found",base_digest:sha("6"),record});
async function good(method:number,args:unknown[],value:unknown,call:()=>Promise<unknown>){
  const n=byID.mock.calls.length;byID.mockResolvedValueOnce(value);expect(await call()).toEqual(value);expect(byID.mock.calls.slice(n)).toEqual([[method,...args]]);
}
async function bad(method:number,args:unknown[],value:unknown,call:()=>Promise<unknown>){
  const n=byID.mock.calls.length;byID.mockResolvedValueOnce(value);await expect(call()).rejects.toThrow();expect(byID.mock.calls.slice(n)).toEqual([[method,...args]]);
}
describe("日程原身份摘要原生生成ABI",()=>{
  beforeEach(()=>{reset();host.__YIFOLD_HOST__="wails";vi.resetModules();byID.mockReset();byID.mockRejectedValue(new Error("unexpected RPC"));});afterEach(reset);
  it("新原生全部六入口保留合法身份摘要，旧不透明原文仍不回传",async()=>{
    const {desktop:d}=await import("../desktop/client");
    await good(823402267,[],list(opaque),()=>d.listPersonalCalendarNative());
    await good(3758059505,[id],status({...opaque,state:"cancelled",can_cancel:false,cancelled_at:cancelled.cancelled_at}),()=>d.readPersonalCalendarStatusNative(id));
    await good(1426477792,[q],addPlan,()=>d.previewPersonalCalendarAddNative(q));
    await good(1732543620,[add],appliedAdd,()=>d.confirmPersonalCalendarAddNative(add));
    await good(1074354053,[cancelQ],cancelPlan,()=>d.previewPersonalCalendarCancelNative(cancelQ));
    await good(3033648553,[cancel],appliedCancel,()=>d.confirmPersonalCalendarCancelNative(cancel));
    expect(byID).toHaveBeenCalledTimes(6);
  });
  it("旧host可读缺摘要的日程元数据，原ID取消合法回执兼容；不猜补身份",async()=>{
    const {desktop:d}=await import("../desktop/client");
    const without=(item:Record<string,unknown>)=>Object.fromEntries(Object.entries(item).filter(([key])=>key!=="identity_digest"));
    await good(823402267,[],list(legacy),()=>d.listPersonalCalendarNative());
    await good(3758059505,[id],status(legacy),()=>d.readPersonalCalendarStatusNative(id));
    await good(1426477792,[q],{...addPlan,candidate:without(candidate)},()=>d.previewPersonalCalendarAddNative(q));
    await good(1732543620,[add],{...appliedAdd,record:without(candidate)},()=>d.confirmPersonalCalendarAddNative(add));
    await good(1074354053,[cancelQ],{...cancelPlan,record:legacy},()=>d.previewPersonalCalendarCancelNative(cancelQ));
    const closedLegacy={...legacy,state:"cancelled",can_cancel:false,cancelled_at:cancelled.cancelled_at};
    await good(3033648553,[cancel],{...appliedCancel,record:closedLegacy},()=>d.confirmPersonalCalendarCancelNative(cancel));
    expect(byID).toHaveBeenCalledTimes(6);
  });
  it("任一路返回的非法摘要、访问器、未知额外字段均闭锁且不回退",async()=>{
    const {desktop:d}=await import("../desktop/client");
    const get=vi.fn(()=>sha("2")),access=Object.defineProperty({...candidate},"identity_digest",{get});
    for(const invalid of ["sha256:bad","SHA256:"+"1".repeat(64),sha("A"),sha("a")+"\n",null,undefined,1]){
      const item={...candidate,identity_digest:invalid},closed={...cancelled,identity_digest:invalid};
      await bad(823402267,[],list(item),()=>d.listPersonalCalendarNative());
      await bad(3758059505,[id],status(item),()=>d.readPersonalCalendarStatusNative(id));
      await bad(1426477792,[q],{...addPlan,candidate:item},()=>d.previewPersonalCalendarAddNative(q));
      await bad(1732543620,[add],{...appliedAdd,record:item},()=>d.confirmPersonalCalendarAddNative(add));
      await bad(1074354053,[cancelQ],{...cancelPlan,record:item},()=>d.previewPersonalCalendarCancelNative(cancelQ));
      await bad(3033648553,[cancel],{...appliedCancel,record:closed},()=>d.confirmPersonalCalendarCancelNative(cancel));
    }
    await bad(823402267,[],list(access),()=>d.listPersonalCalendarNative());
    await bad(823402267,[],list({...opaque,text:"不可回传的旧正文"}),()=>d.listPersonalCalendarNative());
    await bad(3758059505,[id],status({...candidate,unrelated:"x"}),()=>d.readPersonalCalendarStatusNative(id));
    expect(get).not.toHaveBeenCalled();expect(byID).toHaveBeenCalledTimes(45);
  });
});
