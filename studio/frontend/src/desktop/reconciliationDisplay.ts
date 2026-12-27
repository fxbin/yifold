/**
 * [INPUT]: Journal 原 operation_reconciled 载荷（包括旧格式）。
 * [OUTPUT]: 对账事实的中性展示词，不推断机器成功、证据真伪或任务验收。
 * [POS]: 工具卡、实时状态和时间线共用；不发起任何操作。
 */
function payloadRecord(payload: unknown): Record<string, unknown> {
  if (typeof payload === "string") {
    try {
      const parsed: unknown = JSON.parse(payload);
      return parsed && typeof parsed === "object" && !Array.isArray(parsed)
        ? parsed as Record<string, unknown> : {};
    } catch {
      return {};
    }
  }
  return payload && typeof payload === "object" && !Array.isArray(payload)
    ? payload as Record<string, unknown> : {};
}

function verdictLabel(verdict: unknown): string {
  switch (verdict) {
    case "applied_success": return "已生效并成功";
    case "applied_failure": return "已生效但失败";
    case "not_applied": return "未生效";
    case "abort_run": return "终止运行";
    default: return "结论未核实";
  }
}

export interface ReconciliationDisplay {
  label: string;
  detail: string;
}

/** 证据字段只是引用已记录，不把引用内容、存在或人工判定当成独立验证。 */
export function reconciliationDisplay(payload: unknown): ReconciliationDisplay {
  const record = payloadRecord(payload);
  const human = record.actor === "human";
  const ref = payloadRecord(record.evidence_ref);
  const hasRef = record.evidence_ref !== undefined && record.evidence_ref !== null;
  const validRef = typeof ref.sha256 === "string" && /^sha256:[0-9a-f]{64}$/u.test(ref.sha256) &&
    ref.sha256.length === 71 && typeof ref.bytes === "number" && Number.isSafeInteger(ref.bytes) && ref.bytes >= 0 &&
    typeof ref.media_type === "string" && Boolean(ref.media_type.trim());
  const evidenceRecorded = (typeof record.evidence === "string" && Boolean(record.evidence.trim())) || validRef;
  const evidenceLabel = evidenceRecorded ? "证据引用已记录" : hasRef ? "证据引用格式未核实" : "未提供证据引用";
  return {
    label: human ? "人工对账" : "操作对账",
    detail: `${human ? "人工判定" : "对账来源未确认"}：${verdictLabel(record.verdict)} · ${evidenceLabel}（非机器执行结果或任务验收）`,
  };
}
