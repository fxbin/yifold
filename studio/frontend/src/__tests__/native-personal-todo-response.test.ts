import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

// Intentionally use the actual generated service, changing only the local
// transport. These responses are untrusted fixtures, not Go state.
const byID=vi.hoisted(()=>vi.fn<(...args:unknown[])=>Promise<unknown>>());
vi.mock("@wailsio/runtime",()=>({Call:{ByID:byID},CancellablePromise:Promise}));
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const host=window as unknown as Globals;
function reset(){delete host._wails;delete host.wails;delete host.__YIFOLD_HOST__;delete host.__YIFOLD_BRIDGE__;delete host.__YIFOLD_FORCE_DEMO__;}
const sha=(n:number)=>"sha256:"+n.toString(16).padStart(64,"0"),id="item_101_"+"a".repeat(22),other="item_102_"+"b".repeat(22);
const created="2027-01-03T00:00:00.123456789Z",limit="2027-01-03T00:05:00.123456789Z",due="2027-01-03T00:30:00.123456789Z";
const q={base_digest:sha(1),text:"社区义卖整理书单",due_at:"2027-01-03T08:30:00.123456789+08:00"};
const confirm={...q,record_id:id,created_at:created,valid_until:limit,review_digest:sha(2)};
const item={id,text:q.text,created_at:created,due_at:due,state:"open",displayable:true,can_complete:true,identity_digest:sha(3)};
const list={base_digest:q.base_digest,status:"checked",items:[item]};
const p={base_digest:q.base_digest,status:"reviewable",record_id:id,candidate:item,created_at:created,valid_until:limit,review_digest:confirm.review_digest};
const addResult={action:"add",record_id:id,base_digest:q.base_digest,review_digest:confirm.review_digest,status:"applied",new_digest:sha(4),record:item};
const completeQ={base_digest:addResult.new_digest,record_id:id};
const reviewed="2027-01-03T00:31:00.123456789Z",closeLimit="2027-01-03T00:36:00.123456789Z";
const complete={...completeQ,reviewed_at:reviewed,valid_until:closeLimit,review_digest:sha(5)};
const pc={base_digest:completeQ.base_digest,status:"reviewable",record:item,reviewed_at:reviewed,valid_until:closeLimit,review_digest:complete.review_digest};
const closed={...item,state:"closed",can_complete:false,closed_at:"2027-01-03T00:36:00.123456788Z"};
const finished={action:"complete",record_id:id,base_digest:completeQ.base_digest,review_digest:complete.review_digest,status:"applied",new_digest:sha(6),record:closed};
const found={record_id:id,status:"found",base_digest:sha(6),record:closed};
async function bad(method:number,args:unknown[],results:unknown[],call:()=>Promise<unknown>){
  for(const result of results){
    const count=byID.mock.calls.length;byID.mockResolvedValueOnce(result);
    await expect(call()).rejects.toThrow();
    expect(byID.mock.calls.slice(count)).toEqual([[method,...args]]);
  }
}
async function good(method:number,args:unknown[],result:unknown,call:()=>Promise<unknown>){
  const count=byID.mock.calls.length;byID.mockResolvedValueOnce(result);
  expect(await call()).toEqual(result);expect(byID.mock.calls.slice(count)).toEqual([[method,...args]]);
}
describe("待办六入口真实生成 ABI 回执闭锁",()=>{
  beforeEach(()=>{reset();host.__YIFOLD_HOST__="wails";vi.resetModules();byID.mockReset();byID.mockRejectedValue(new Error("unexpected RPC"));});afterEach(reset);
  it("列表必须是精确、有界、无重复数据字段；旧不透明原文仅 metadata",async()=>{
    const {desktop:d}=await import("../desktop/client");
    const getter=vi.fn(()=>item.text),access=Object.defineProperty({...item},"text",{get:getter});
    const noIdentity=Object.fromEntries(Object.entries(item).filter(([k])=>k!=="identity_digest"));
    const opaque={id,created_at:"2027-01-03T08:00:00.123456789+08:00",due_at:"2027-01-03T08:30:00.123456789+08:00",state:"open",displayable:false,can_complete:true,identity_digest:sha(9)};
    await good(1534428804,[],list,()=>d.listPersonalTodosNative());
    await good(1534428804,[],{...list,items:[noIdentity]},()=>d.listPersonalTodosNative());
    await good(1534428804,[],{...list,items:[opaque]},()=>d.listPersonalTodosNative());
    await bad(1534428804,[],[{...list,extra:"x"},{...list,status:"missing"},{...list,items:null},{...list,items:[item,item]},{...list,items:new Array(1)},{...list,items:Array.from({length:257},()=>item)},
      ...[{...item,identity_digest:"bad"},{...item,identity_digest:null},{...item,created_at:"2027-02-30T00:00:00Z"},{...item,due_at:"2027-01-03T00:30:00-00:00"},{...item,closed_at:created},{...opaque,text:"泄漏"},{...item,extra:"x"},access,{...closed,closed_at:"2026-12-31T23:59:59Z"}, {...closed,can_complete:true}].map(record=>({...list,items:[record]}))],()=>d.listPersonalTodosNative());
    expect(getter).not.toHaveBeenCalled();
  });
  it("同ID但不同原文/截止一纳秒/创建时间不同的新增候选或applied回执均拒绝",async()=>{
    const {desktop:d}=await import("../desktop/client");
    await good(459065666,[q],p,()=>d.previewPersonalTodoAddNative(q));
    await good(473623462,[confirm],addResult,()=>d.confirmPersonalTodoAddNative(confirm));
    const variants=[{...item,text:"替换原文"},{...item,due_at:"2027-01-03T00:30:00.123456788Z"},{...item,created_at:"2027-01-03T00:00:00.123456788Z"},{...item,id:other},{...item,can_complete:false}];
    await bad(459065666,[q],[...variants.map(candidate=>({...p,candidate})),{...p,review_digest:q.base_digest},{...p,valid_until:"2027-01-03T00:05:00.123456788Z"},{...p,record_id:other},{...p,existing:item}],()=>d.previewPersonalTodoAddNative(q));
    await bad(473623462,[confirm],[...variants.map(record=>({...addResult,record})),{...addResult,base_digest:sha(8)},{...addResult,new_digest:q.base_digest},{...addResult,new_digest:confirm.review_digest},{...addResult,review_digest:sha(7)},{...addResult,action:"complete"}],()=>d.confirmPersonalTodoAddNative(confirm));
  });
  it("已有记录不能携新授权；无截止及旧offset合法，不新增隐式字段",async()=>{
    const {desktop:d}=await import("../desktop/client");
    const existing={base_digest:q.base_digest,status:"existing",record_id:id,existing:{...item,created_at:"2027-01-03T08:00:00.123456789+08:00",due_at:q.due_at}};
    await good(459065666,[q],existing,()=>d.previewPersonalTodoAddNative(q));
    await bad(459065666,[q],[{...existing,review_digest:sha(2)},{...existing,candidate:item},{...existing,existing:{...item,due_at:"2027-01-03T00:30:00.123456788Z"}},{...existing,existing:{...item,can_complete:false}}],()=>d.previewPersonalTodoAddNative(q));
    const noDue={base_digest:q.base_digest,text:q.text};
    const {due_at:_due,...noDueItem}=item;
    await good(459065666,[noDue],{...p,candidate:noDueItem},()=>d.previewPersonalTodoAddNative(noDue));
    await bad(459065666,[noDue],[p],()=>d.previewPersonalTodoAddNative(noDue));
  });
  it("完成原ID和真实审核窗口纳秒边界，已有完成不携新证明",async()=>{
    const {desktop:d}=await import("../desktop/client");
    await good(750488618,[completeQ],pc,()=>d.previewPersonalTodoCompleteNative(completeQ));
    await good(1750568086,[complete],finished,()=>d.confirmPersonalTodoCompleteNative(complete));
    const existing={base_digest:completeQ.base_digest,status:"existing",record:closed};
    await good(750488618,[completeQ],existing,()=>d.previewPersonalTodoCompleteNative(completeQ));
    await bad(750488618,[completeQ],[{...pc,record:{...item,id:other}},{...pc,record:{...item,can_complete:false}},{...pc,record:{...item,created_at:"2027-01-03T00:31:00.12345679Z"}},{...pc,valid_until:"2027-01-03T00:36:00.123456788Z"},{...pc,record:closed},{...existing,reviewed_at:reviewed}],()=>d.previewPersonalTodoCompleteNative(completeQ));
    await bad(1750568086,[complete],[{...finished,record:item},{...finished,record:{...closed,id:other}},{...finished,record:{...closed,closed_at:"2027-01-03T00:31:00.123456788Z"}},{...finished,record:{...closed,closed_at:closeLimit}},{...finished,record:{...closed,can_complete:true}}],()=>d.confirmPersonalTodoCompleteNative(complete));
  });
  it("冷读与未知写入严格互斥，不能通过假base/record/新证据声称成功",async()=>{
    const {desktop:d}=await import("../desktop/client");
    await good(244689471,[id],found,()=>d.readPersonalTodoStatusNative(id));
    await good(244689471,[id],{record_id:id,status:"not_found",base_digest:sha(6)},()=>d.readPersonalTodoStatusNative(id));
    await good(244689471,[id],{record_id:id,status:"unconfirmed"},()=>d.readPersonalTodoStatusNative(id));
    await bad(244689471,[id],[{...found,record_id:other},{...found,record:{...closed,id:other}},{...found,base_digest:"bad"},{...found,status:"not_found"},{...found,status:"unconfirmed"},{record_id:id,status:"not_found"},{record_id:id,status:"unconfirmed",base_digest:sha(6)}],()=>d.readPersonalTodoStatusNative(id));
    const unknown={action:"add",record_id:id,base_digest:q.base_digest,review_digest:confirm.review_digest,status:"unconfirmed"};
    await good(473623462,[confirm],unknown,()=>d.confirmPersonalTodoAddNative(confirm));
    await bad(473623462,[confirm],[{...unknown,new_digest:sha(4)},{...unknown,record:item},{...unknown,explanation:"伪造"},{...unknown,record_id:other}],()=>d.confirmPersonalTodoAddNative(confirm));
  });
  it("不可能日期、无效offset及 5分钟纳秒差在传输前拒绝；不静默修正原用户时间",async()=>{
    const {desktop:d}=await import("../desktop/client");
    for(const due_at of ["2027-02-30T00:00:00Z","2027-01-03T00:30:00-00:00","2027-01-03T00:30:00+24:00"]){
      await expect(d.previewPersonalTodoAddNative({...q,due_at})).rejects.toThrow();
    }
    for(const valid_until of ["2027-01-03T00:05:00.123456788Z","2027-01-03T00:05:00.12345679Z"]){
      await expect(d.confirmPersonalTodoAddNative({...confirm,valid_until})).rejects.toThrow();
    }
    await expect(d.confirmPersonalTodoCompleteNative({...complete,valid_until:"2027-01-03T00:36:00.123456788Z"})).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
