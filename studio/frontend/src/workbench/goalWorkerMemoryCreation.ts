import type { RunDetail } from "../desktop/types";

/** 真实当前 Run 创建事件的定位线索；不把制品引用本身当成历史参考证明。 */
export interface GoalWorkerMemoryCreation {
  runId: string;
  workspaceHash: string;
  creationSeq: 1;
  creationEventHash: string;
}
const record = (value: unknown): value is Record<string, unknown> => value !== null && typeof value === "object" && !Array.isArray(value);
const matches = (value: unknown, pattern: RegExp): value is string => typeof value === "string" && pattern.exec(value)?.[0] === value;
const hash = (value: unknown): value is string => matches(value, /^sha256:[0-9a-f]{64}$/) && value !== "sha256:" + "0".repeat(64);
const eventHash = (value: unknown): value is string => matches(value, /^[0-9a-f]{64}$/) && value !== "0".repeat(64);
const isRef = (value: unknown, mediaType: string): boolean => record(value) && value.media_type === mediaType && hash(value.sha256) && typeof value.bytes === "number" && Number.isSafeInteger(value.bytes) && value.bytes > 0 && value.bytes <= 16 * 1024;

export function goalWorkerMemoryCreationFor(detail: RunDetail | null | undefined, runId: string | null | undefined): GoalWorkerMemoryCreation | undefined {
  if (!detail || !matches(runId, /^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/) || detail.run_id !== runId || !Array.isArray(detail.events)) return;
  const created = detail.events.filter(event => event?.seq === 1);
  const event = created[0];
  if (created.length !== 1 || event.type !== "run_created" || event.run_id !== runId || !hash(event.workspace_hash) || !eventHash(event.event_hash) || !record(event.payload) ||
      !isRef(event.payload.task_ref, "application/vnd.yifold.workflow-run+json") || !isRef(event.payload.prior_context_ref, "text/plain")) return;
  return { runId, workspaceHash: event.workspace_hash, creationSeq: 1, creationEventHash: event.event_hash };
}
