import { describe, expect, it } from "vitest";
import type { DomainEvent, RunDetail } from "../desktop/types";
import { goalWorkerMemoryCreationFor } from "./goalWorkerMemoryCreation";

const runId = "run_123_" + "a".repeat(22), other = "run_456_" + "b".repeat(22);
const workspaceHash = "sha256:" + "a".repeat(64), creationEventHash = "b".repeat(64);
const ref = (media_type: string) => ({ media_type, sha256: "sha256:" + "c".repeat(64), bytes: 123 });
function fixture(): RunDetail {
  return { run_id: runId, state: "completed", summary: {}, events: [{ schema_version: 1, event_id: "event", run_id: runId, workspace_hash: workspaceHash, seq: 1, occurred_at: "2026-12-27T00:00:00Z", type: "run_created", prev_hash: "0".repeat(64), event_hash: creationEventHash,
    payload: { task_ref: ref("application/vnd.yifold.workflow-run+json"), prior_context_ref: ref("text/plain") } }] };
}
const change = (partial: Partial<DomainEvent>) => { const f = fixture(); f.events = [{ ...f.events![0], ...partial }]; return f; };
describe("当前实际创建记录只作核对定位", () => {
  it("只返回当次原 owner 和创建锚，不传任何任意ref或原内容", () => expect(goalWorkerMemoryCreationFor(fixture(), runId)).toEqual({runId, workspaceHash, creationSeq: 1, creationEventHash}));
  it.each([
    change({ run_id: other }), change({ seq: 2 }), change({ type: "run_started" }), change({ workspace_hash: "bad" }), change({ event_hash: creationEventHash + "\n" }),
    change({ payload: { task_ref: ref("application/vnd.yifold.workflow-script+json"), prior_context_ref: ref("text/plain") } }),
    change({ payload: { task_ref: ref("application/vnd.yifold.workflow-run+json") } }),
    change({ payload: { task_ref: ref("application/vnd.yifold.workflow-run+json"), prior_context_ref: { ...ref("text/plain"), bytes: 16385 } } }),
    { ...fixture(), events: [fixture().events![0], fixture().events![0]] },
  ])("缺/错创建锚、普通程序或缺引用不产生入口", value => expect(goalWorkerMemoryCreationFor(value, runId)).toBeUndefined());
  it("A迟到详情不可产生B定位", () => expect(goalWorkerMemoryCreationFor(fixture(), other)).toBeUndefined());
});
