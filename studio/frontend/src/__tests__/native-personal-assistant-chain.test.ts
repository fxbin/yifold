import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

// Transport-only fixture. The generated service, desktop client and Wails
// binding proxy are real; no Go state, external API, or actual model is used.
const byID=vi.hoisted(()=>vi.fn<(...args:unknown[])=>Promise<unknown>>());
vi.mock("@wailsio/runtime",()=>({Call:{ByID:byID},CancellablePromise:Promise}));

// Wails 3.2.0 service IDs are deliberately independent of the fixture's route
// names. Generated ABI drift or an accidental fallback must break this test.
const api={
  calendarList:823402267,calendarPreview:1426477792,calendarConfirm:1732543620,calendarStatus:3758059505,
  todoList:1534428804,todoPreview:459065666,todoConfirm:473623462,todoStatus:244689471,
  reminderPreview:2336417419,reminderConfirm:768575407,reminderStatus:3152111129,
  waitPreview:73798646,waitStart:2149108602,waitStatus:3062957980,
  ackStatus:2867441364,ackPreview:800523990,ackConfirm:17305922,
  completePreview:750488618,completeConfirm:1750568086,
  reminderHistory:71671011,waitHistory:3064721072,
  chatPreview:2265286939,chatConfirm:3648158863,chatHistory:69376467,chatConversation:1389759360,
  memoryPreview:249239136,memoryConfirm:1032620452,memoryList:2150739926,memoryDetail:1906815583,
  memoryChatPreview:838147928,memoryChatConfirm:3713421756,
} as const;
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const host=window as unknown as Globals;
function resetHost(){
  delete host._wails;delete host.wails;delete host.__YIFOLD_HOST__;delete host.__YIFOLD_BRIDGE__;delete host.__YIFOLD_FORCE_DEMO__;
  window.history.replaceState({},"","/");
}
const sha=(n:number)=>"sha256:"+n.toString(16).padStart(64,"0");
const id=(prefix:string,n:number,s:string)=>prefix+"_"+n+"_"+s.repeat(22);
const calendarID=id("item",100,"a"),todoID=id("item",101,"b"),mandateID=id("mandate",101,"b"),reminderID=id("item",102,"c"),waitID=id("wait",103,"d");
const created="2027-01-03T00:00:00.123456789Z",approvalEnd="2027-01-03T00:05:00.123456789Z";
const due="2027-01-03T00:30:00.123456789Z",until="2027-01-03T01:00:00.123456789Z";
const checkAt="2027-01-03T00:30:00.12345679Z",ackAt="2027-01-03T00:31:00.123456789Z",ackEnd="2027-01-03T00:36:00.123456789Z",ackClosed="2027-01-03T00:32:00.123456789Z";
const completeAt="2027-01-03T00:40:00.123456789Z",completeEnd="2027-01-03T00:45:00.123456789Z",completedAt="2027-01-03T00:41:00.123456789Z";
const calendarQ={base_digest:sha(1),text:"社区旧书义卖筹备",start_at:"2027-01-03T09:00:00+08:00",end_at:"2027-01-03T10:00:00+08:00"};
const calendar={id:calendarID,text:calendarQ.text,created_at:created,start_at:"2027-01-03T01:00:00Z",end_at:"2027-01-03T02:00:00Z",state:"open",displayable:true,can_cancel:true,conflicts:[]};
const calendarPlan={base_digest:calendarQ.base_digest,record_id:calendarID,status:"reviewable",candidate:calendar,created_at:created,valid_until:approvalEnd,review_digest:sha(2)};
const calendarConfirm={...calendarQ,record_id:calendarPlan.record_id,created_at:calendarPlan.created_at,valid_until:calendarPlan.valid_until,review_digest:calendarPlan.review_digest,allow_local_calendar:true as const};
const todoQ={base_digest:sha(4),text:"社区旧书义卖筹备：整理书单",due_at:due};
const todo={id:todoID,text:todoQ.text,created_at:created,due_at:due,state:"open",displayable:true,can_complete:true};
const todoPlan={base_digest:todoQ.base_digest,record_id:todoID,status:"reviewable",candidate:todo,created_at:created,valid_until:approvalEnd,review_digest:sha(5)};
const todoConfirm={...todoQ,record_id:todoPlan.record_id,created_at:todoPlan.created_at,valid_until:todoPlan.valid_until,review_digest:todoPlan.review_digest};
const grantQ={base_digest:sha(6),record_id:todoID,duration_hours:1};
const grantPlan={...grantQ,status:"reviewable",mandate_id:mandateID,reminder_id:reminderID,record_digest:sha(7),review_digest:sha(8),created_at:created,due_at:due,until,valid_until:approvalEnd,record:todo};
const grantConfirm={...grantQ,mandate_id:grantPlan.mandate_id,reminder_id:grantPlan.reminder_id,record_digest:grantPlan.record_digest,review_digest:grantPlan.review_digest,created_at:grantPlan.created_at,due_at:grantPlan.due_at,until:grantPlan.until,valid_until:grantPlan.valid_until,allow_local_reminder:true as const};
const armed={mandate_id:mandateID,record_id:todoID,reminder_id:reminderID,revision:1,status:"checked",state:"armed",phase:"waiting",created_at:created,due_at:due,until,updated_at:created};
const reminderCreated={...armed,revision:3,state:"created",phase:"created",updated_at:checkAt,reminder_created_at:checkAt,reminder_observation:"found"};
const waitQ={mandate_id:mandateID,revision:armed.revision,duration_minutes:60};
const waitPlan={...waitQ,status:"reviewable",wait_id:waitID,record_id:todoID,reminder_id:reminderID,review_digest:sha(9),due_at:due,mandate_until:until,created_at:created,until,valid_until:approvalEnd};
const startWait={...waitQ,wait_id:waitPlan.wait_id,review_digest:waitPlan.review_digest,created_at:waitPlan.created_at,until:waitPlan.until,valid_until:waitPlan.valid_until,allow_local_reminder:true as const};
const waitEnded={wait_id:waitID,mandate_id:mandateID,revision:1,record_id:todoID,reminder_id:reminderID,review_digest:waitPlan.review_digest,due_at:due,started_at:created,until,ended_at:checkAt,status:"ended",reason:"created",check_attempted:true,result:reminderCreated};
const ackQ={mandate_id:mandateID,reminder_id:reminderID};
const ackOpen={...ackQ,todo_id:todoID,base_digest:sha(10),status:"open",created_at:checkAt};
const ackPreviewQ={...ackQ,base_digest:ackOpen.base_digest};
const ackPlan={...ackPreviewQ,status:"reviewable",view:ackOpen,reviewed_at:ackAt,valid_until:ackEnd,review_digest:sha(11)};
const ackConfirm={...ackPreviewQ,reviewed_at:ackPlan.reviewed_at,valid_until:ackPlan.valid_until,review_digest:ackPlan.review_digest,allow_local_acknowledge:true as const};
const ackReceipt={...ackPreviewQ,review_digest:ackPlan.review_digest,status:"applied",new_digest:sha(12),closed_at:ackClosed};
const ackClosedView={...ackOpen,base_digest:ackReceipt.new_digest,status:"closed",closed_at:ackClosed};
const completeQ={base_digest:grantQ.base_digest,record_id:todoID};
const completePlan={base_digest:completeQ.base_digest,status:"reviewable",record:todo,reviewed_at:completeAt,valid_until:completeEnd,review_digest:sha(13)};
const completeConfirm={...completeQ,reviewed_at:completePlan.reviewed_at,valid_until:completePlan.valid_until,review_digest:completePlan.review_digest};
const completedTodo={...todo,state:"closed",can_complete:false,closed_at:completedAt};

// Every explicit operation must produce exactly one generated invocation, and
// the unexpected-call default rejects even a future added fallback/refresh.
async function step<T>(method:number,args:unknown[],response:unknown,invoke:()=>Promise<T>):Promise<T>{
  const before=byID.mock.calls.length;
  byID.mockResolvedValueOnce(response);
  const result=await invoke();
  expect(byID.mock.calls.slice(before)).toEqual([[method,...args]]);
  expect(result).toEqual(response);
  return result;
}
describe("真实生成 Wails ABI — 社区旧书义卖筹备联合桥",()=>{
  beforeEach(()=>{
    resetHost();vi.resetModules();byID.mockReset();byID.mockRejectedValue(new Error("Unexpected generated RPC"));
  });
  afterEach(()=>{resetHost();vi.useRealTimers();});
  it("日程、待办、单次提醒前台等待、已阅、完成及次日原号冷读：仅逐个用户明确调用",async()=>{
    host.__YIFOLD_HOST__="wails";
    const {desktop:d}=await import("../desktop/client");
    for(const guard of [d.nativePersonalCalendarAvailable,d.nativePersonalTodosAvailable,d.nativePersonalTodoReminderAvailable,d.nativePersonalTodoReminderWaitAvailable,d.nativePersonalTodoReminderAckAvailable,d.nativePersonalTodoReminderHistoryAvailable,d.nativePersonalTodoReminderWaitHistoryAvailable])expect(guard()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    await step(api.calendarList,[],{base_digest:calendarQ.base_digest,status:"missing",items:[]},()=>d.listPersonalCalendarNative());
    await step(api.calendarPreview,[calendarQ],calendarPlan,()=>d.previewPersonalCalendarAddNative(calendarQ));
    await step(api.calendarConfirm,[calendarConfirm],{action:"add",record_id:calendarID,base_digest:calendarQ.base_digest,review_digest:calendarPlan.review_digest,status:"applied",new_digest:sha(3),record:calendar},()=>d.confirmPersonalCalendarAddNative(calendarConfirm));
    await step(api.todoList,[],{base_digest:todoQ.base_digest,status:"missing",items:[]},()=>d.listPersonalTodosNative());
    const tp=await step(api.todoPreview,[todoQ],todoPlan,()=>d.previewPersonalTodoAddNative(todoQ));
    const tr=await step(api.todoConfirm,[todoConfirm],{action:"add",record_id:tp.record_id,base_digest:todoQ.base_digest,review_digest:todoPlan.review_digest,status:"applied",new_digest:grantQ.base_digest,record:todo},()=>d.confirmPersonalTodoAddNative(todoConfirm));
    const selected={base_digest:tr.new_digest!,record_id:tr.record_id,duration_hours:1};
    expect(selected).toEqual(grantQ);
    const gp=await step(api.reminderPreview,[selected],grantPlan,()=>d.previewPersonalTodoReminderNative(selected));
    const grant=await step(api.reminderConfirm,[grantConfirm],armed,()=>d.confirmPersonalTodoReminderNative(grantConfirm));
    expect(grant.mandate_id).toBe(gp.mandate_id);
    await step(api.reminderStatus,[grant.mandate_id],armed,()=>d.readPersonalTodoReminderStatusNative(grant.mandate_id));
    const wp=await step(api.waitPreview,[waitQ],waitPlan,()=>d.previewPersonalTodoReminderWaitNative(waitQ));
    const wr=await step(api.waitStart,[startWait],waitEnded,()=>d.startPersonalTodoReminderWaitNative(startWait));
    expect(wr.wait_id).toBe(wp.wait_id);expect(wr.check_attempted).toBe(true);expect(wr.result?.reminder_id).toBe(gp.reminder_id);
    await step(api.waitStatus,[wr.wait_id],waitEnded,()=>d.readPersonalTodoReminderWaitStatusNative(wr.wait_id));
    await step(api.reminderStatus,[grant.mandate_id],reminderCreated,()=>d.readPersonalTodoReminderStatusNative(grant.mandate_id));
    const ar=await step(api.ackStatus,[ackQ],ackOpen,()=>d.readPersonalTodoReminderAckStatusNative(ackQ));
    expect(ar.todo_id).toBe(tr.record_id);
    const ap=await step(api.ackPreview,[ackPreviewQ],ackPlan,()=>d.previewPersonalTodoReminderAckNative(ackPreviewQ));
    const ack=await step(api.ackConfirm,[ackConfirm],ackReceipt,()=>d.confirmPersonalTodoReminderAckNative(ackConfirm));
    expect(ack.review_digest).toBe(ap.review_digest);
    // The reminder category's digest is not the todo category's digest.
    const open=await step(api.todoList,[],{base_digest:grantQ.base_digest,status:"checked",items:[todo]},()=>d.listPersonalTodosNative());
    expect(open.items[0].state).toBe("open");expect(open.base_digest).not.toBe(ack.new_digest);
    await step(api.completePreview,[completeQ],completePlan,()=>d.previewPersonalTodoCompleteNative(completeQ));
    const closed=await step(api.completeConfirm,[completeConfirm],{action:"complete",record_id:todoID,base_digest:completeQ.base_digest,review_digest:completePlan.review_digest,status:"applied",new_digest:sha(14),record:completedTodo},()=>d.confirmPersonalTodoCompleteNative(completeConfirm));
    expect(closed.record?.id).toBe(tr.record_id);expect(closed.record?.text).toBe(todoQ.text);
    // Simulated next-day wall clock, new module instance, explicit recovery.
    vi.setSystemTime(new Date("2027-01-04T00:00:00Z"));vi.resetModules();
    const {desktop:next}=await import("../desktop/client");
    expect(byID).toHaveBeenCalledTimes(19);
    const savedCalendar=await step(api.calendarStatus,[calendarID],{record_id:calendarID,status:"found",base_digest:sha(3),record:calendar},()=>next.readPersonalCalendarStatusNative(calendarID));
    const savedTodo=await step(api.todoStatus,[todoID],{record_id:todoID,status:"found",base_digest:sha(14),record:completedTodo},()=>next.readPersonalTodoStatusNative(todoID));
    expect(savedCalendar.record?.state).toBe("open");expect(savedTodo.record?.state).toBe("closed");
    const grants=await step(api.reminderHistory,[],{coverage:"complete",items:[{mandate_id:mandateID,record_id:todoID,reminder_id:reminderID,created_at:created,due_at:due,until,status:"recorded"}],gaps:[]},()=>next.listPersonalTodoReminderHistoryNative());
    const waits=await step(api.waitHistory,[grants.items[0].mandate_id],{mandate_id:mandateID,coverage:"complete",items:[{wait_id:waitID,revision:1,started_at:created,until,status:"claimed"}],gaps:[]},()=>next.listPersonalTodoReminderWaitHistoryNative(grants.items[0].mandate_id));
    await step(api.waitStatus,[waits.items[0].wait_id],waitEnded,()=>next.readPersonalTodoReminderWaitStatusNative(waits.items[0].wait_id));
    await step(api.reminderStatus,[grants.items[0].mandate_id],reminderCreated,()=>next.readPersonalTodoReminderStatusNative(grants.items[0].mandate_id));
    await step(api.ackStatus,[ackQ],ackClosedView,()=>next.readPersonalTodoReminderAckStatusNative(ackQ));
    expect(byID.mock.calls.map(c=>c[0])).toEqual([
      api.calendarList,api.calendarPreview,api.calendarConfirm,api.todoList,api.todoPreview,api.todoConfirm,
      api.reminderPreview,api.reminderConfirm,api.reminderStatus,api.waitPreview,api.waitStart,api.waitStatus,api.reminderStatus,
      api.ackStatus,api.ackPreview,api.ackConfirm,api.todoList,api.completePreview,api.completeConfirm,
      api.calendarStatus,api.todoStatus,api.reminderHistory,api.waitHistory,api.waitStatus,api.reminderStatus,api.ackStatus,
    ]);
  });
  it("未知等待、CAS冲突与伪造跨记录已阅，均不隐式重发、自动补读或回退",async()=>{
    host.__YIFOLD_HOST__="wails";const {desktop:d}=await import("../desktop/client");
    await step(api.waitStart,[startWait],{wait_id:waitID,status:"unconfirmed"},()=>d.startPersonalTodoReminderWaitNative(startWait));
    byID.mockRejectedValueOnce(new Error("stale todo base"));
    await expect(d.confirmPersonalTodoCompleteNative(completeConfirm)).rejects.toThrow("stale todo base");
    expect(byID.mock.calls).toEqual([[api.waitStart,startWait],[api.completeConfirm,completeConfirm]]);
    // A validly shaped reply for a different reminder cannot be accepted.
    byID.mockResolvedValueOnce({...ackOpen,reminder_id:id("item",999,"x")});
    await expect(d.readPersonalTodoReminderAckStatusNative(ackQ)).rejects.toThrow();
    expect(byID.mock.calls).toEqual([[api.waitStart,startWait],[api.completeConfirm,completeConfirm],[api.ackStatus,ackQ]]);
  });
  it.each(["HTTP","demo","cached"] as const)("%s 非原生跨多域均拒绝且真实生成传输0调用",async(mode)=>{
    if(mode==="cached")host.__YIFOLD_HOST__="wails";
    if(mode==="demo")host.__YIFOLD_FORCE_DEMO__=true;
    const {desktop:d}=await import("../desktop/client");const {Bindings:b}=await import("../desktop/wails-api");
    const callbacks=[
      ()=>d.confirmPersonalCalendarAddNative(calendarConfirm),()=>d.confirmPersonalTodoAddNative(todoConfirm),()=>d.confirmPersonalTodoReminderNative(grantConfirm),
      ()=>d.startPersonalTodoReminderWaitNative(startWait),()=>d.confirmPersonalTodoReminderAckNative(ackConfirm),()=>d.confirmPersonalTodoCompleteNative(completeConfirm),
      ()=>d.listPersonalTodoReminderHistoryNative(),()=>d.readPersonalTodoReminderWaitStatusNative(waitID),
    ];
    const cached=[b.ConfirmPersonalCalendarAddNative,b.ConfirmPersonalTodoAddNative,b.ConfirmPersonalTodoReminderNative,b.StartPersonalTodoReminderWaitNative,b.ConfirmPersonalTodoReminderAckNative,b.ConfirmPersonalTodoCompleteNative,b.ListPersonalTodoReminderHistoryNative,b.ReadPersonalTodoReminderWaitStatusNative] as ((...args:unknown[])=>Promise<unknown>)[];
    const args=[[calendarConfirm],[todoConfirm],[grantConfirm],[startWait],[ackConfirm],[completeConfirm],[],[waitID]];
    delete host.__YIFOLD_HOST__;
    expect(d.nativePersonalCalendarAvailable()).toBe(false);expect(d.nativePersonalTodoReminderWaitAvailable()).toBe(false);
    for(const [i,cb] of callbacks.entries()){await expect(cb()).rejects.toThrow();await expect(cached[i](...args[i])).rejects.toThrow();}
    expect(byID).not.toHaveBeenCalled();
  });
  it("首轮原话→明确同角色记忆→独立新问题，不能跨角色/夹带历史或缺失双同意",async()=>{
    host.__YIFOLD_HOST__="wails";const {desktop:d}=await import("../desktop/client");
    const chatID=id("chat",200,"e"),runID=id("run",201,"f"),memoryID=id("item",202,"g"),nextChatID=id("chat",203,"h"),nextRunID=id("run",204,"i");
    const question="我喜欢按主题整理旧书。",role="organizer" as const,chatQ={role,question};
    const chatPlan={...chatQ,chat_id:chatID,run_id:runID,status:"reviewable",created_at:created,valid_until:approvalEnd,review_digest:sha(20),credential_status:"not_checked",max_requests:1,max_cost_usd:0};
    const chatConfirm={...chatQ,chat_id:chatID,run_id:runID,created_at:created,valid_until:approvalEnd,review_digest:chatPlan.review_digest,allow_model_send:true as const};
    const chatResult={...chatQ,chat_id:chatID,run_id:runID,status:"completed",review_digest:chatPlan.review_digest,answer:"合成答复",verification:"synthetic",usage:{prompt_tokens:8,completion_tokens:3,total_tokens:11}};
    await step(api.chatPreview,[chatQ],chatPlan,()=>d.previewPersonalChatNative(chatQ));
    await step(api.chatConfirm,[chatConfirm],chatResult,()=>d.confirmPersonalChatNative(chatConfirm));
    await step(api.chatHistory,[],{coverage:"complete",items:[{chat_id:chatID,role,first_run_id:runID,created_at:created,status:"claimed"}],gaps:[]},()=>d.listPersonalChatHistoryNative());
    const chain=await step(api.chatConversation,[chatID],{chat_id:chatID,status:"verified",role,tail_run_id:runID,history_digest:sha(21),turns:[chatResult]},()=>d.readPersonalChatConversationNative(chatID));
    const memoryQ={chat_id:chain.chat_id,run_id:chain.tail_run_id!,role,history_digest:chain.history_digest!};
    const candidate={kind:"preference",text:question,source:"合成用户原话",ttl_hours:720};
    const memoryPlan={...memoryQ,status:"reviewable",base_digest:sha(22),record_id:memoryID,reviewed_at:created,valid_until:approvalEnd,review_digest:sha(23),candidate};
    await step(api.memoryPreview,[memoryQ],memoryPlan,()=>d.previewPersonalChatMemoryNative(memoryQ));
    const memoryConfirm={...memoryQ,base_digest:memoryPlan.base_digest,record_id:memoryID,reviewed_at:created,valid_until:approvalEnd,review_digest:memoryPlan.review_digest,allow_memory_save:true as const};
    const expires="2027-02-02T00:00:00.123456789Z";
    const mr=await step(api.memoryConfirm,[memoryConfirm],{...memoryQ,base_digest:memoryPlan.base_digest,record_id:memoryID,review_digest:memoryPlan.review_digest,state:"applied",new_digest:sha(24),created_at:created,expires_at:expires},()=>d.confirmPersonalChatMemoryNative(memoryConfirm));
    const memory={id:mr.record_id,kind:candidate.kind,text:candidate.text,source:candidate.source,created_at:created,expires_at:expires};
    const list={role,base_digest:mr.new_digest!,add_kinds:["intent","constraint","preference"],items:[{id:memoryID,kind:candidate.kind,text_preview:question,truncated:false,created_at:created,expires_at:expires,state:"active",displayable:true}]};
    await step(api.memoryList,[role],list,()=>d.readPersonalMemoryListNative(role));
    const detail={role,base_digest:list.base_digest,id:memoryID};
    await step(api.memoryDetail,[detail],{role,base_digest:list.base_digest,record:{...memory,state:"active",displayable:true,can_correct:true}},()=>d.readPersonalMemoryDetailNative(detail));
    const nextQ={role,question:"怎样整理义卖书单？",memory_id:memoryID,base_digest:list.base_digest};
    // A syntactically valid but wrong role still reaches the authoritative App
    // once; its blocked response does not dispatch the old unscoped chat.
    const wrongRole={...nextQ,role:"explorer" as const};
    await step(api.memoryChatPreview,[wrongRole],{...wrongRole,status:"blocked",reason:"memory_unavailable",credential_status:"not_checked",max_cost_usd:0},()=>d.previewPersonalChatWithMemoryNative(wrongRole));
    const nextPlan={...nextQ,chat_id:nextChatID,run_id:nextRunID,status:"reviewable",created_at:created,valid_until:approvalEnd,review_digest:sha(25),memory_digest:sha(26),memory,memory_text:'已选记忆：{"kind":"preference","text":"我喜欢按主题整理旧书。"}',credential_status:"not_checked",max_requests:1,max_cost_usd:0};
    await step(api.memoryChatPreview,[nextQ],nextPlan,()=>d.previewPersonalChatWithMemoryNative(nextQ));
    const nextConfirm={...nextQ,chat_id:nextChatID,run_id:nextRunID,created_at:created,valid_until:approvalEnd,review_digest:nextPlan.review_digest,memory_digest:nextPlan.memory_digest,allow_model_send:true as const,allow_memory_send:true as const};
    const send=d.confirmPersonalChatWithMemoryNative as (q:unknown)=>Promise<unknown>;
    await expect(send({...nextConfirm,allow_history_send:true})).rejects.toThrow();
    await expect(send({...nextConfirm,allow_memory_send:false})).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(10);
    await step(api.memoryChatConfirm,[nextConfirm],{chat_id:nextChatID,run_id:nextRunID,role,question:nextQ.question,status:"unconfirmed",memory_id:memoryID,memory_digest:nextPlan.memory_digest},()=>d.confirmPersonalChatWithMemoryNative(nextConfirm));
    expect(byID.mock.calls.map(c=>c[0])).toEqual([api.chatPreview,api.chatConfirm,api.chatHistory,api.chatConversation,api.memoryPreview,api.memoryConfirm,api.memoryList,api.memoryDetail,api.memoryChatPreview,api.memoryChatPreview,api.memoryChatConfirm]);
  });
});
