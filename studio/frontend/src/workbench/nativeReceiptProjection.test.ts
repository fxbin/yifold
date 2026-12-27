import {describe,expect,it,vi} from "vitest";
import {projectCalendarReceipt,projectTodoReceipt} from "./nativeReceiptProjection";
import type {NativeCalendarChangeReceipt,NativeCalendarItem,NativeCalendarList,NativeTodoChangeReceipt,NativeTodoItem,NativeTodoList} from "../desktop/types";

const d=(c:string)=>"sha256:"+c.repeat(64),id=(c:string)=>"item_1_"+c.repeat(22);
const t="2032-02-01T09:00:00Z", later="2032-02-01T10:00:00Z", end="2032-02-01T11:00:00Z";
function todo(c:string,due?:string,fields:Partial<NativeTodoItem>={}):NativeTodoItem{
  return {id:id(c),text:"Synthetic "+c,created_at:t,state:"open",displayable:true,can_complete:true,identity_digest:d("c"),...(due?{due_at:due}:{}),...fields};
}
function todolist(items:NativeTodoItem[]):NativeTodoList{return {base_digest:d("a"),status:"checked",items};}
function tdReceipt(record:NativeTodoItem,action:"add"|"complete"="add"):NativeTodoChangeReceipt{
  return {action,record_id:record.id,base_digest:d("a"),review_digest:d("b"),status:"applied",new_digest:d("d"),record};
}
function event(c:string,start:string,finish:string,conflicts:string[]=[],fields:Partial<NativeCalendarItem>={}):NativeCalendarItem{
  return {id:id(c),text:"Synthetic "+c,created_at:t,start_at:start,end_at:finish,state:"open",displayable:true,can_cancel:true,conflicts,...fields};
}
function calendar(items:NativeCalendarItem[]):NativeCalendarList{return {base_digest:d("a"),status:"checked",items};}
function calReceipt(record:NativeCalendarItem,action:"add"|"cancel"="add"):NativeCalendarChangeReceipt{
  return {action,record_id:record.id,base_digest:d("a"),review_digest:d("b"),status:"applied",new_digest:d("d"),record};
}

describe("confirmed local receipt snapshot projection",()=>{
  it("appends only the exact new Todo and preserves original metadata, sorting by absolute nanoseconds",()=>{
    vi.spyOn(Date,"now").mockReturnValue(Date.parse("2032-02-01T12:00:00Z"));
    try{
      const late=todo("a","2032-02-01T17:00:00.000000002+08:00");
      const undated=todo("b",undefined,{can_complete:false});
      const early=todo("c","2032-02-01T09:00:00.000000001Z");
      const before=todolist([late,undated]); const old=JSON.stringify(before);
      const got=projectTodoReceipt(before,tdReceipt(early));
      expect(got).toEqual({base_digest:d("d"),status:"checked",items:[early,late,undated]});
      expect(JSON.stringify(before)).toBe(old);
    }finally{vi.restoreAllMocks();}
  });
  it("closes the immutable original, or keeps an older opaque unverifiable list out of the projection",()=>{
    const original=todo("a",later);
    const closed={...original,state:"closed" as const,closed_at:end,can_complete:false};
    const b=todo("b");
    expect(projectTodoReceipt(todolist([original,b]),tdReceipt(closed,"complete"))?.items.map(v=>v.id)).toEqual([b.id,closed.id]);
    expect(projectTodoReceipt(todolist([original,b]),tdReceipt({...closed,identity_digest:d("e")},"complete"))).toBeUndefined();
    const opaque=todo("a",later,{displayable:false,text:undefined,identity_digest:undefined});
    expect(projectTodoReceipt(todolist([opaque]),tdReceipt({...opaque,state:"closed",closed_at:end,can_complete:false},"complete"))).toBeUndefined();
  });
  it("does not project unconfirmed, stale, duplicate or same-base receipts",()=>{
    const a=todo("a"),before=todolist([a]),r=tdReceipt(todo("b"));
    expect(projectTodoReceipt(before,{...r,status:"unconfirmed",new_digest:undefined,record:undefined})).toBeUndefined();
    expect(projectTodoReceipt(before,{...r,base_digest:d("e")})).toBeUndefined();
    expect(projectTodoReceipt(before,{...r,new_digest:r.base_digest})).toBeUndefined();
    expect(projectTodoReceipt(before,tdReceipt(a))).toBeUndefined();
  });
  it("applies an overlapping calendar event with reciprocal edges, not adjacent nanoseconds",()=>{
    vi.spyOn(Date,"now").mockReturnValue(Date.parse("2032-02-01T12:00:00Z"));
    try{
      const a=event("a",t,later), b=event("b",later,end);
      const c=event("c","2032-02-01T09:59:59.999999999Z",later,[a.id]);
      const before=calendar([a,b]),old=JSON.stringify(before);
      const got=projectCalendarReceipt(before,calReceipt(c));
      expect(got?.items.map(v=>[v.id,v.conflicts])).toEqual([[a.id,[c.id]],[c.id,[a.id]],[b.id,[]]]);
      expect(JSON.stringify(before)).toBe(old);
      expect(projectCalendarReceipt(before,calReceipt({...c,conflicts:[a.id,b.id]}))).toBeUndefined();
    }finally{vi.restoreAllMocks();}
  });
  it("removes reciprocal edges on exact cancel, leaves history and rejects pre-existing broken graph",()=>{
    vi.spyOn(Date,"now").mockReturnValue(Date.parse("2032-02-01T12:00:00Z"));
    try{
      const a=event("a",t,end,[id("b")]),b=event("b",later,end,[a.id]);
      const done={...b,state:"cancelled" as const,can_cancel:false,cancelled_at:end,conflicts:[]};
      const before=calendar([a,b]);
      expect(projectCalendarReceipt(before,calReceipt(done,"cancel"))?.items).toEqual([{...a,conflicts:[]},done]);
      expect(projectCalendarReceipt(calendar([{...a,conflicts:[]},b]),calReceipt(done,"cancel"))).toBeUndefined();
      expect(projectCalendarReceipt(before,calReceipt({...done,start_at:"2032-02-01T10:00:00.000000001Z"},"cancel"))).toBeUndefined();
    }finally{vi.restoreAllMocks();}
  });
  it("does not project an opaque calendar cancellation with drifted/missing original identity",()=>{
    const current=event("a",t,later,[],{displayable:false,text:undefined,identity_digest:d("c")});
    const done={...current,state:"cancelled" as const,can_cancel:false,cancelled_at:end,conflicts:[]};
    expect(projectCalendarReceipt(calendar([current]),calReceipt({...done,identity_digest:d("e")},"cancel"))).toBeUndefined();
    expect(projectCalendarReceipt(calendar([current]),calReceipt({...done,identity_digest:undefined},"cancel"))).toBeUndefined();
    const legacy={...current,identity_digest:undefined};
    expect(projectCalendarReceipt(calendar([legacy]),calReceipt({...done,identity_digest:undefined},"cancel"))).toBeUndefined();
    expect(projectCalendarReceipt(calendar([current]),calReceipt(done,"cancel"))?.items[0].identity_digest).toBe(d("c"));
  });
  it("never upgrades old capability flags as time moves and downgrades on earlier local clock",()=>{
    vi.spyOn(Date,"now").mockReturnValue(Date.parse("2032-02-01T09:00:00Z"));
    try{
      const a=todo("a",undefined,{can_complete:false}),future=todo("b",undefined,{created_at:later});
      const got=projectTodoReceipt(todolist([a,future]),tdReceipt(todo("c")));
      expect(got?.items.find(v=>v.id===a.id)?.can_complete).toBe(false);
      expect(got?.items.find(v=>v.id===future.id)?.can_complete).toBe(false);
      const cal=calendar([event("a",t,later,[],{can_cancel:false}),event("b",later,end,[],{created_at:later})]);
      const next=projectCalendarReceipt(cal,calReceipt(event("c",end,"2032-02-01T12:00:00Z")));
      expect(next?.items.find(v=>v.id===id("a"))?.can_cancel).toBe(false);
      expect(next?.items.find(v=>v.id===id("b"))?.can_cancel).toBe(false);
    }finally{vi.restoreAllMocks();}
  });
});
