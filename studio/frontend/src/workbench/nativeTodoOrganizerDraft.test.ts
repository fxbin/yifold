import {describe, expect, it} from "vitest";
import type {NativeTodoItem} from "../desktop/types";
import {nativeTodoOrganizerDraft} from "./nativeTodoOrganizerDraft";

const original: NativeTodoItem = {
  id: "item_1234567_privateidentifier00000",
  identity_digest: `sha256:${"a".repeat(64)}`,
  created_at: "2026-12-10T09:33:13.523Z",
  text: '准备 "社区旧书义卖" \\ 新海报 🧭，只看这条',
  due_at: "2027-01-03T09:00:01.123456789+08:00",
  displayable: true,
  can_complete: true,
  state: "open",
};
const draft = (patch: Partial<NativeTodoItem> = {}) => nativeTodoOrganizerDraft({...original, ...patch});

describe("nativeTodoOrganizerDraft", () => {
  it("losslessly quotes only the selected visible title and exact deadline", () => {
    const question = draft()!;
    expect(question).toContain("只给建议，不执行任务或修改事项");
    const [instruction, title, due] = question.split("\n");
    expect(instruction).toBeTruthy();
    expect(JSON.parse(title.slice("待办：".length))).toBe(original.text);
    expect(JSON.parse(due.slice("截止：".length))).toBe(original.due_at);
    expect(question.split("\n")).toHaveLength(3);
    expect(question).not.toContain(original.id);
    expect(question).not.toContain(original.identity_digest!);
    expect(question).not.toContain(original.created_at);
    const contaminated = {...original, other_rows: ["仅另一条待办"], base_digest: "other-digest"};
    expect(nativeTodoOrganizerDraft(contaminated)).toBe(question);
    expect(question).not.toContain("仅另一条待办");
    expect(question).not.toContain("other-digest");
  });

  it("keeps missing or historical due as data, without current-date inference", () => {
    expect(draft({due_at: undefined})).toMatch(/\n截止：未设置$/);
    const old = "2020-02-29T23:59:59.000000001-07:30";
    const question = draft({due_at: old})!;
    expect(question).toContain(JSON.stringify(old));
    expect(question).not.toMatch(/已过期|已逾期|今天|明天/);
    expect(draft({due_at: "2028-02-29T00:00:00Z"})).toContain('"2028-02-29T00:00:00Z"');
  });

  it.each([
    {state:"closed" as const, can_complete:false}, {closed_at:original.created_at}, {displayable:false},
    {can_complete:false}, {text:undefined}, {text:""}, {text:" 前置空白"}, {text:"尾随空白 "},
  ])("rejects a non-eligible row or unavailable title: %j", (patch) => {
    expect(draft(patch)).toBeUndefined();
  });

  it.each(["one\nsecond", "one\tsecond", "one\u0000", "one\u0085", "one\u061c", "one\u202e", "one\u2066", "one\ud800", "one\udfff"])("rejects prohibited title data %j", text => {
    expect(draft({text})).toBeUndefined();
  });

  it.each([
    "", "2027-01-03", "2027-01-03T09:00:01", "2027-01-03T09:00Z", "2027-02-29T00:00:00Z",
    "2027-01-32T00:00:00Z", "2027-01-03T24:00:00Z", "2027-01-03T00:00:60Z", "2027-01-03T00:00:00+24:00",
    "2027-01-03T00:00:00+08:60", "2027-01-03T00:00:00-00:00", "2027-01-03T00:00:00.1234567890Z",
    "2027-01-03T00:00:00Z\n", "2027-01-03T00:00:00Z\u202e", "0000-01-01T00:00:00Z", "0001-01-01T00:00:00+01:00",
    "0001-01-01T00:00:00Z", "9999-12-31T23:59:59-01:00",
  ])("rejects unsupported absolute due %j", due_at => {
    expect(draft({due_at})).toBeUndefined();
  });

  it("enforces UTF-8 title and full question bounds, never silently truncates", () => {
    const title = "汉".repeat(341) + "A";
    const question = draft({text:title})!;
    expect(JSON.parse(question.split("\n")[1].slice("待办：".length))).toBe(title);
    expect(new TextEncoder().encode(question).length).toBeLessThanOrEqual(8192);
    expect(draft({text:"汉".repeat(342)})).toBeUndefined();
    const escaped = '\\"'.repeat(512);
    const quoted = draft({text:escaped})!;
    expect(JSON.parse(quoted.split("\n")[1].slice("待办：".length))).toBe(escaped);
    expect(new TextEncoder().encode(quoted).length).toBeLessThanOrEqual(8192);
    expect(draft({text:"🧭".repeat(257)})).toBeUndefined();
  });
});
