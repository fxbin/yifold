import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

// Real generated Wails service and native guards. This fixture explicitly
// calls readAttention at the points where a separately tested UI callback
// may do so. The transport is synthetic; no Go state/check/model is executed.
const byID=vi.hoisted(()=>vi.fn<(...args:unknown[])=>Promise<unknown>>());
vi.mock("@wailsio/runtime",()=>({Call:{ByID:byID},CancellablePromise:Promise}));
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const host=window as unknown as Globals;
function reset(){delete host._wails;delete host.wails;delete host.__YIFOLD_HOST__;delete host.__YIFOLD_BRIDGE__;delete host.__YIFOLD_FORCE_DEMO__;}
const api={register:768575407,control:2001414306,check:2430865319,read:3152111129,
  waitPreview:73798646,waitStart:2149108602,waitRead:3062957980,waitStop:1635416707,
  ackRead:2867441364,ackPreview:800523990,ackConfirm:17305922,
  history:71671011,waitHistory:3064721072,attention:2293341864} as const;
const sha=(s:string)=>"sha256:"+s.repeat(64);
const created="2027-01-03T00:00:00.123456789Z",valid="2027-01-03T00:05:00.123456789Z";
const due="2027-01-03T00:30:00.123456789Z",reminderCreated="2027-01-03T00:30:00.12345679Z",until="2027-01-03T01:00:00.123456789Z";
const ackAt="2027-01-03T00:35:00.123456789Z",ackUntil="2027-01-03T00:40:00.123456789Z",closedAt="2027-01-03T00:36:00.123456789Z";
const at="2027-01-03T00:40:01Z";
function fixture(s:string,n:number){
  const record_id="item_"+n+"_"+s.repeat(22),mandate_id="mandate_"+n+"_"+s.repeat(22),reminder_id="item_"+(n+1)+"_"+s.repeat(22),wait_id="wait_"+(n+2)+"_"+s.repeat(22);
  const grant={base_digest:sha("1"),record_id,duration_hours:1,mandate_id,reminder_id,record_digest:sha("2"),review_digest:sha("3"),created_at:created,due_at:due,until,valid_until:valid,allow_local_reminder:true as const};
  const armed={mandate_id,record_id,reminder_id,revision:1,status:"checked",state:"armed",phase:"waiting",created_at:created,due_at:due,until,updated_at:created};
  const found={...armed,revision:3,state:"created",phase:"created",updated_at:reminderCreated,reminder_created_at:reminderCreated,reminder_observation:"found"};
  const check={mandate_id,revision:1,allow_local_reminder:true as const};
  const waitQ={mandate_id,revision:1,duration_minutes:60};
  const waitPlan={...waitQ,status:"reviewable",wait_id,record_id,reminder_id,review_digest:sha("4"),created_at:created,due_at:due,mandate_until:until,until,valid_until:valid};
  const start={...waitQ,wait_id,review_digest:waitPlan.review_digest,created_at:created,until,valid_until:valid,allow_local_reminder:true as const};
  const ended={wait_id,mandate_id,revision:1,record_id,reminder_id,review_digest:waitPlan.review_digest,due_at:due,started_at:created,until,ended_at:reminderCreated,status:"ended",reason:"created",check_attempted:true,result:found};
  return {grant,armed,found,check,waitQ,waitPlan,start,ended,record_id,mandate_id,reminder_id,wait_id};
}
const attention=(id:string,record:string)=>({at,agenda:[{id,title:"请核对逾期待办 "+record,detail:"提醒",status:"due"}],mandates:[],opportunities:[],issues:[],gaps:[]});
async function rpc<T>(method:number,args:unknown[],reply:unknown,call:()=>Promise<T>):Promise<T>{
  const before=byID.mock.calls.length;byID.mockResolvedValueOnce(reply);
  const result=await call();expect(result).toEqual(reply);expect(byID.mock.calls.slice(before)).toEqual([[method,...args]]);
  return result;
}
describe("本机提醒回执→明确的原生关注读取 ABI",()=>{
  beforeEach(()=>{reset();host.__YIFOLD_HOST__="wails";vi.resetModules();byID.mockReset();byID.mockRejectedValue(new Error("unexpected RPC"));});afterEach(reset);
  it("现场手动检查found与明确已阅applied，各自仅一个真实生成ReadAttention；授权/冷读不触发",async()=>{
    const {desktop:d}=await import("../desktop/client"),f=fixture("a",100);
    await rpc(api.register,[f.grant],f.armed,()=>d.confirmPersonalTodoReminderNative(f.grant));
    expect(byID).toHaveBeenCalledTimes(1);
    const armedDue={...f.armed,phase:"due"};
    await rpc(api.read,[f.mandate_id],armedDue,()=>d.readPersonalTodoReminderStatusNative(f.mandate_id));
    const createdResult=await rpc(api.check,[f.check],f.found,()=>d.checkPersonalTodoReminderNative(f.check));
    expect(createdResult).toMatchObject({mandate_id:f.mandate_id,record_id:f.record_id,reminder_id:f.reminder_id,status:"checked",state:"created",phase:"created",revision:f.check.revision+2,reminder_observation:"found"});
    expect(byID).toHaveBeenCalledTimes(3);
    await rpc(api.attention,[],attention(f.reminder_id,f.record_id),()=>d.readAttention());
    // Historical read is not another successful mutation.
    await rpc(api.read,[f.mandate_id],f.found,()=>d.readPersonalTodoReminderStatusNative(f.mandate_id));
    const ackQ={mandate_id:f.mandate_id,reminder_id:f.reminder_id};
    const open={...ackQ,todo_id:f.record_id,created_at:reminderCreated,status:"open",base_digest:sha("5")};
    const previewQ={...ackQ,base_digest:open.base_digest},plan={...previewQ,status:"reviewable",view:open,reviewed_at:ackAt,valid_until:ackUntil,review_digest:sha("6")};
    await rpc(api.ackRead,[ackQ],open,()=>d.readPersonalTodoReminderAckStatusNative(ackQ));
    await rpc(api.ackPreview,[previewQ],plan,()=>d.previewPersonalTodoReminderAckNative(previewQ));
    const ack={...previewQ,reviewed_at:ackAt,valid_until:ackUntil,review_digest:plan.review_digest,allow_local_acknowledge:true as const};
    const receipt={...previewQ,review_digest:plan.review_digest,status:"applied",new_digest:sha("7"),closed_at:closedAt};
    const accepted=await rpc(api.ackConfirm,[ack],receipt,()=>d.confirmPersonalTodoReminderAckNative(ack));
    expect(accepted).toMatchObject({status:"applied",mandate_id:f.mandate_id,reminder_id:f.reminder_id,base_digest:open.base_digest,review_digest:plan.review_digest,new_digest:receipt.new_digest,closed_at:closedAt});
    await rpc(api.attention,[],{...attention(f.reminder_id,f.record_id),agenda:[]},()=>d.readAttention());
    expect(byID.mock.calls.map(c=>c[0])).toEqual([api.register,api.read,api.check,api.attention,api.read,api.ackRead,api.ackPreview,api.ackConfirm,api.attention]);
  });
  it("前台Start实际ended/created+found归属原wait及原修订，结束后显式读取一次；历史cold不重复",async()=>{
    const {desktop:d}=await import("../desktop/client"),f=fixture("b",200);
    await rpc(api.waitPreview,[f.waitQ],f.waitPlan,()=>d.previewPersonalTodoReminderWaitNative(f.waitQ));
    let resolve!:(v:unknown)=>void;byID.mockImplementationOnce(()=>new Promise(r=>{resolve=r}));
    const running=d.startPersonalTodoReminderWaitNative(f.start);
    expect(byID.mock.calls).toEqual([[api.waitPreview,f.waitQ],[api.waitStart,f.start]]);
    // Live owner query has only its original proof, not a created receipt.
    await rpc(api.waitRead,[f.wait_id],{wait_id:f.wait_id,status:"running",review_digest:f.start.review_digest},()=>d.readPersonalTodoReminderWaitStatusNative(f.wait_id));
    resolve(f.ended);const result=await running;
    expect(result).toMatchObject({status:"ended",reason:"created",check_attempted:true,wait_id:f.wait_id,review_digest:f.start.review_digest,mandate_id:f.mandate_id,revision:f.start.revision,result:{status:"checked",state:"created",phase:"created",revision:f.start.revision+2,reminder_observation:"found",record_id:f.record_id,reminder_id:f.reminder_id}});
    expect(byID).toHaveBeenCalledTimes(3);
    await rpc(api.attention,[],attention(f.reminder_id,f.record_id),()=>d.readAttention());
    await rpc(api.waitRead,[f.wait_id],f.ended,()=>d.readPersonalTodoReminderWaitStatusNative(f.wait_id));
    expect(byID.mock.calls.map(c=>c[0])).toEqual([api.waitPreview,api.waitStart,api.waitRead,api.attention,api.waitRead]);
  });
  it("登记、控制、不执行/失效/未核/历史、Stop与缺现存提醒的合法回执没有暗含关注刷新或检查",async()=>{
    const {desktop:d}=await import("../desktop/client"),f=fixture("c",300);
    await rpc(api.register,[f.grant],f.armed,()=>d.confirmPersonalTodoReminderNative(f.grant));
    const ctl={mandate_id:f.mandate_id,revision:1,action:"pause" as const};
    await rpc(api.control,[ctl],{...f.armed,revision:2,state:"paused",phase:"paused",updated_at:reminderCreated},()=>d.controlPersonalTodoReminderNative(ctl));
    const invalidated={...f.armed,revision:2,state:"invalidated",phase:"invalidated",updated_at:reminderCreated};
    const pending={...f.found,revision:2,status:"unconfirmed",state:"pending",phase:"pending",reminder_observation:"found"};
    for(const result of [f.armed,invalidated,pending,{mandate_id:f.mandate_id,status:"unconfirmed"},{...f.found,reminder_observation:"not_found"},{...f.found,reminder_observation:"unconfirmed"}]){
      // Separate synthetic responses exercise the same ABI, not repeat live checks.
      await rpc(api.check,[f.check],result,()=>d.checkPersonalTodoReminderNative(f.check));
    }
    const {result:_result,...waitTerminal}=f.ended;
    for(const result of [{...waitTerminal,reason:"stopped",check_attempted:false},{...f.ended,reason:"invalidated",result:invalidated},{...f.ended,result:{...f.found,reminder_observation:"not_found"}},{...f.ended,result:{...f.found,reminder_observation:"unconfirmed"}},{wait_id:f.wait_id,status:"unconfirmed"}]){
      await rpc(api.waitStart,[f.start],result,()=>d.startPersonalTodoReminderWaitNative(f.start));
    }
    const stop={wait_id:f.wait_id,review_digest:f.start.review_digest};
    await rpc(api.waitStop,[stop],{...stop,status:"stopping"},()=>d.requestPersonalTodoReminderWaitStopNative(stop));
    const history={coverage:"complete",items:[{mandate_id:f.mandate_id,record_id:f.record_id,reminder_id:f.reminder_id,created_at:created,due_at:due,until,status:"recorded"}],gaps:[]};
    await rpc(api.history,[],history,()=>d.listPersonalTodoReminderHistoryNative());
    const waits={mandate_id:f.mandate_id,coverage:"complete",items:[{wait_id:f.wait_id,revision:1,started_at:created,until,status:"claimed"}],gaps:[]};
    await rpc(api.waitHistory,[f.mandate_id],waits,()=>d.listPersonalTodoReminderWaitHistoryNative(f.mandate_id));
    await rpc(api.waitRead,[f.wait_id],f.ended,()=>d.readPersonalTodoReminderWaitStatusNative(f.wait_id));
    await rpc(api.read,[f.mandate_id],f.found,()=>d.readPersonalTodoReminderStatusNative(f.mandate_id));
    const ackQ={mandate_id:f.mandate_id,reminder_id:f.reminder_id,base_digest:sha("5")};
    const ack={...ackQ,reviewed_at:ackAt,valid_until:ackUntil,review_digest:sha("6"),allow_local_acknowledge:true as const};
    await rpc(api.ackConfirm,[ack],{...ackQ,review_digest:ack.review_digest,status:"unconfirmed"},()=>d.confirmPersonalTodoReminderAckNative(ack));
    expect(byID.mock.calls.map(c=>c[0])).toEqual([api.register,api.control,...Array(6).fill(api.check),...Array(5).fill(api.waitStart),api.waitStop,api.history,api.waitHistory,api.waitRead,api.read,api.ackConfirm]);
    const count=byID.mock.calls.length;delete host.__YIFOLD_HOST__;
    await expect(d.readAttention()).rejects.toThrow();expect(byID).toHaveBeenCalledTimes(count);
  });
});
